// Package repolint holds repository rules written as tests. Each rule is listed in
// .agent-factory/factory.yaml under standards.rules, which tells agents about it.
package repolint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const root = "../.."

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func goFiles(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".go") {
				out = append(out, p)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(out) == 0 {
		t.Fatal("no Go files found")
	}
	return out
}

func TestDependencies(t *testing.T) {
	requireRe := regexp.MustCompile(`(?m)^(?:require\s+|\t)([\w.-]+\.[\w./-]+)\s+v`)
	matches := requireRe.FindAllStringSubmatch(read(t, filepath.Join(root, "go.mod")), -1)
	if len(matches) == 0 {
		t.Fatal("no requirements parsed from go.mod")
	}
	for _, m := range matches {
		if m[1] != "gopkg.in/yaml.v3" {
			t.Errorf("go.mod requires %s; use the standard library", m[1])
		}
	}
}

// providerComparisons returns the lines that branch on a ProviderType constant.
func providerComparisons(t *testing.T, name, src string) []int {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	isConst := func(e ast.Expr) bool {
		if sel, ok := e.(*ast.SelectorExpr); ok {
			e = sel.Sel
		}
		id, ok := e.(*ast.Ident)
		return ok && len(id.Name) > len("ProviderType") && strings.HasPrefix(id.Name, "ProviderType")
	}
	var lines []int
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BinaryExpr:
			if (x.Op == token.EQL || x.Op == token.NEQ) && (isConst(x.X) || isConst(x.Y)) {
				lines = append(lines, fset.Position(x.Pos()).Line)
			}
		case *ast.CaseClause:
			for _, e := range x.List {
				if isConst(e) {
					lines = append(lines, fset.Position(e.Pos()).Line)
				}
			}
		}
		return true
	})
	return lines
}

func TestProviderRouting(t *testing.T) {
	bad := "package p\nfunc f(t T) bool {\n\tswitch t {\n\tcase c.ProviderTypeA:\n\t}\n\treturn t == ProviderTypeB\n}\n"
	if got := providerComparisons(t, "bad.go", bad); len(got) != 2 {
		t.Fatalf("detector found lines %v, want 2 comparisons", got)
	}
	for _, p := range goFiles(t) {
		if strings.HasSuffix(p, "_test.go") || strings.HasSuffix(filepath.ToSlash(p), "internal/config/providers.go") {
			continue
		}
		for _, line := range providerComparisons(t, p, read(t, p)) {
			t.Errorf("%s:%d compares a ProviderType constant; add a capability in internal/config/providers.go", p, line)
		}
	}
}

func TestWorkflowPermissions(t *testing.T) {
	var files []string
	for _, dir := range []string{".github/workflows", "examples/workflows"} {
		m, err := filepath.Glob(filepath.Join(root, dir, "*.yml"))
		if err != nil || len(m) == 0 {
			t.Fatalf("no workflows in %s (err=%v)", dir, err)
		}
		files = append(files, m...)
	}
	for _, f := range files {
		var wf struct {
			Permissions yaml.Node `yaml:"permissions"`
		}
		if err := yaml.Unmarshal([]byte(read(t, f)), &wf); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		// A mapping names each scope; a scalar is read-all/write-all, and absence inherits repo defaults.
		if wf.Permissions.Kind != yaml.MappingNode {
			t.Errorf("%s must declare top-level permissions as a mapping of scopes", f)
		}
	}
}

func TestGitRepoHelper(t *testing.T) {
	initRe := regexp.MustCompile(`"init"\s*[,)]`)
	helpers := 0
	for _, p := range goFiles(t) {
		if !strings.HasSuffix(p, "_test.go") || !initRe.MatchString(read(t, p)) {
			continue
		}
		if filepath.Base(p) == "gitrepo_test.go" {
			helpers++
			continue
		}
		t.Errorf("%s runs git init directly; use newGitRepo", p)
	}
	if helpers != 1 {
		t.Errorf("found %d gitrepo_test.go helpers that run git init, want 1", helpers)
	}
}
