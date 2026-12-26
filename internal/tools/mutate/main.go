// Command mutate checks that tests notice broken code. It flips operators on the Go
// lines a change touches, one at a time, and reports every mutant the tests miss.
// Source files are never modified: mutants are compiled through `go test -overlay`.
//
//	go run ./internal/tools/mutate -base origin/main
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var swaps = map[token.Token]string{
	token.EQL: "!=", token.NEQ: "==", token.LSS: "<=", token.LEQ: "<", token.GTR: ">=", token.GEQ: ">",
	token.ADD: "-", token.SUB: "+", token.MUL: "/", token.LAND: "||", token.LOR: "&&",
}

type mutant struct {
	file     string
	line     int
	from, to string
	src      []byte
}

// mutants returns one mutant per operator or boolean literal on the selected lines.
func mutants(file string, src []byte, selected func(line int) bool) ([]mutant, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, 0)
	if err != nil {
		return nil, err
	}
	var out []mutant
	add := func(pos token.Pos, from, to string) {
		p := fset.Position(pos)
		if !selected(p.Line) {
			return
		}
		m := append([]byte(nil), src[:p.Offset]...)
		m = append(append(m, to...), src[p.Offset+len(from):]...)
		out = append(out, mutant{file, p.Line, from, to, m})
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if to, ok := swaps[x.Op]; ok {
				add(x.OpPos, x.Op.String(), to)
			}
		case *ast.Ident:
			switch x.Name {
			case "true":
				add(x.Pos(), "true", "false")
			case "false":
				add(x.Pos(), "false", "true")
			}
		}
		return true
	})
	return out, nil
}

var hunkRe = regexp.MustCompile(`(?m)^@@ -\S+ \+(\d+)(?:,(\d+))? @@`)

// changedLines parses `git diff -U0` output for one file.
func changedLines(diff string) map[int]bool {
	lines := map[int]bool{}
	for _, m := range hunkRe.FindAllStringSubmatch(diff, -1) {
		start, _ := strconv.Atoi(m[1])
		n := 1
		if m[2] != "" {
			n, _ = strconv.Atoi(m[2])
		}
		for i := 0; i < n; i++ {
			lines[start+i] = true
		}
	}
	return lines
}

// sample keeps at most n mutants, spread evenly so every changed file is represented.
func sample(all []mutant, n int) []mutant {
	if len(all) <= n {
		return all
	}
	out := make([]mutant, n)
	for i := range out {
		out[i] = all[i*len(all)/n]
	}
	return out
}

func git(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(out), nil
}

// survives reports whether the tests still pass with m applied. The file's own package
// is tested first because it usually kills the mutant fastest.
func survives(m mutant, dir string, i int, timeout time.Duration) (bool, error) {
	mutated := filepath.Join(dir, fmt.Sprintf("m%d.go", i))
	overlay := filepath.Join(dir, fmt.Sprintf("m%d.json", i))
	abs, err := filepath.Abs(m.file)
	if err != nil {
		return false, err
	}
	spec, err := json.Marshal(map[string]map[string]string{"Replace": {abs: mutated}})
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(mutated, m.src, 0o600); err != nil {
		return false, err
	}
	if err := os.WriteFile(overlay, spec, 0o600); err != nil {
		return false, err
	}
	for _, pkg := range []string{"./" + filepath.ToSlash(filepath.Dir(m.file)), "./..."} {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		cmd := exec.CommandContext(ctx, "go", "test", "-failfast", "-vet=off", "-overlay", overlay, pkg)
		// A test binary can outlive a killed `go test` and hold its output pipe open.
		cmd.WaitDelay = time.Second
		err := cmd.Run()
		cancel()
		if err != nil {
			return false, nil // failed, timed out, or did not compile
		}
	}
	return true, nil
}

func run() (survived int, err error) {
	base := flag.String("base", "origin/main", "Git ref the change is compared against")
	limit := flag.Int("n", 40, "Maximum number of mutants to run")
	timeout := flag.Duration("timeout", time.Minute, "Timeout per mutant")
	flag.Parse()

	mergeBase, err := git("merge-base", *base, "HEAD")
	if err != nil {
		return 0, err
	}
	mergeBase = strings.TrimSpace(mergeBase)
	names, err := git("diff", "--name-only", "--diff-filter=d", "--no-renames", mergeBase, "--", "*.go")
	if err != nil {
		return 0, err
	}
	var all []mutant
	for _, f := range strings.Fields(names) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		diff, err := git("diff", "-U0", "--no-renames", mergeBase, "--", f)
		if err != nil {
			return 0, err
		}
		src, err := os.ReadFile(f)
		if err != nil {
			return 0, err
		}
		lines := changedLines(diff)
		ms, err := mutants(f, src, func(l int) bool { return lines[l] })
		if err != nil {
			return 0, err
		}
		all = append(all, ms...)
	}
	picked := sample(all, *limit)
	if len(picked) == 0 {
		fmt.Println("No mutable Go changes.")
		return 0, nil
	}
	if out, err := exec.Command("go", "test", "./...").CombinedOutput(); err != nil {
		return 0, fmt.Errorf("tests must pass before mutating: %w\n%s", err, bytes.TrimSpace(out))
	}

	dir, err := os.MkdirTemp("", "mutate-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	alive := make([]bool, len(picked))
	errs := make([]error, len(picked))
	slots := make(chan struct{}, max(1, runtime.NumCPU()/2))
	var wg sync.WaitGroup
	for i, m := range picked {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			alive[i], errs[i] = survives(m, dir, i, *timeout)
		}()
	}
	wg.Wait()
	for i, m := range picked {
		if errs[i] != nil {
			return 0, errs[i]
		}
		if alive[i] {
			survived++
			fmt.Printf("SURVIVED %s:%d  %s -> %s\n", m.file, m.line, m.from, m.to)
		}
	}
	fmt.Printf("%d of %d mutants caught (%d possible)\n", len(picked)-survived, len(picked), len(all))
	return survived, nil
}

func main() {
	survived, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mutate:", err)
		os.Exit(2)
	}
	if survived > 0 {
		os.Exit(1)
	}
}
