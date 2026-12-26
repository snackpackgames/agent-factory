package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/codeindex"
	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/prcheck"
)

// runStandards checks the working tree, including uncommitted files, against the
// factory's engineering standards. It is the local preflight for what check-pr enforces.
func runStandards(args []string) error {
	fs := flag.NewFlagSet("standards", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory, relative to the repository root")
	base := fs.String("base", "", "Git ref the change is compared against (default origin/<metadata.default_branch>)")
	noRules := fs.Bool("no-rules", false, "Skip running standards.rules commands")
	timeout := fs.Duration("timeout", 20*time.Minute, "Timeout per rule command")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	repoRoot, err := gitRoot()
	if err != nil {
		return err
	}
	loaded, err := config.Load(filepath.Join(repoRoot, *dir), config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	if loaded.Standards == nil {
		return fmt.Errorf("standards are not enabled; add `standards: {}` to %s/factory.yaml", *dir)
	}
	rep, _, err := checkWorkingTree(repoRoot, loaded, *base, "")
	if err != nil {
		return err
	}
	if !*noRules {
		prcheck.RunRules(context.Background(), &rep, loaded.Standards.Rules, repoRoot, *timeout, prcheck.ShellRunner)
	}
	fmt.Print(prcheck.FormatFindings(rep))
	if rep.Failed() {
		return &exitCodeError{code: 1}
	}
	return nil
}

// checkWorkingTree runs the static standards checks on everything that differs from the
// merge base with ref, or on a single changed file when only is set. It also returns the
// files it checked.
func checkWorkingTree(repoRoot string, loaded *config.LoadedFactory, ref, only string) (prcheck.Report, []string, error) {
	var rep prcheck.Report
	if ref == "" {
		ref = "origin/main"
		if b := loaded.Factory.Metadata.DefaultBranch; b != "" {
			ref = "origin/" + b
		}
	}
	mergeBase, err := gitOutput(repoRoot, "merge-base", ref, "HEAD")
	if err != nil {
		return rep, nil, fmt.Errorf("find merge base with %s (fetch full history first): %w", ref, err)
	}
	mergeBase = strings.TrimSpace(mergeBase)
	changed, err := gitPaths(repoRoot, "diff", "--name-only", "--no-renames", mergeBase)
	if err != nil {
		return rep, nil, err
	}
	untracked, err := gitPaths(repoRoot, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return rep, nil, err
	}
	changed = append(changed, untracked...)
	if only != "" {
		var kept []string
		for _, f := range changed {
			if f == only {
				kept = append(kept, f)
			}
		}
		changed = kept
	}
	if len(changed) == 0 && only != "" {
		return rep, nil, nil
	}
	baseTree, cleanup, err := checkoutBase(repoRoot, mergeBase)
	if err != nil {
		return rep, nil, err
	}
	defer cleanup()
	return rep, changed, checkStandards(&rep, loaded.Standards, baseTree, repoRoot, changed)
}

func checkStandards(rep *prcheck.Report, s *config.StandardsConfig, baseTree, headDir string, changed []string) error {
	baseFiles, err := workingFiles(baseTree)
	if err != nil {
		return err
	}
	headFiles, err := workingFiles(headDir)
	if err != nil {
		return err
	}
	prcheck.CheckStandards(rep, prcheck.StandardsInput{
		Standards: s, BaseDir: baseTree, HeadDir: headDir,
		BaseFiles: baseFiles, HeadFiles: headFiles, ChangedFiles: changed,
	})
	return nil
}

// runSearch finds existing code similar to a description, so it can be reused.
func runSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory, relative to the repository root")
	limit := fs.Int("limit", 5, "Maximum number of results")
	if err := fs.Parse(args); err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" || *limit < 1 {
		return fmt.Errorf("usage: agent-factory search [--limit n] \"<what the code should do>\"")
	}
	repoRoot, err := gitRoot()
	if err != nil {
		return err
	}
	files, err := workingFiles(repoRoot)
	if err != nil {
		return err
	}
	factoryDir := filepath.Join(repoRoot, *dir)
	exclude := config.DefaultDuplicateExclude
	// Search stays useful while the factory config is missing or being edited.
	if loaded, err := config.Load(factoryDir, config.LoadOptions{}); err == nil && loaded.Standards != nil {
		exclude = loaded.Standards.Duplicates.Exclude
	}
	cache := ""
	if info, err := os.Stat(factoryDir); err == nil && info.IsDir() {
		cache = filepath.Join(factoryDir, ".cache", "index.gob")
	}
	ix, err := codeindex.Build(repoRoot, prcheck.IndexableFiles(files, exclude), cache)
	if err != nil {
		return err
	}
	matches := ix.Search(query, *limit)
	if len(matches) == 0 {
		fmt.Println("No similar code found.")
		return nil
	}
	for _, m := range matches {
		fmt.Printf("%.2f  %s:%d  %s\n", m.Score, m.Chunk.Path, m.Chunk.Line, m.Chunk.Decl)
	}
	return nil
}

func gitRoot() (string, error) {
	root, err := gitOutput("", "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("must run inside a git checkout: %w", err)
	}
	return strings.TrimSpace(root), nil
}

// workingFiles lists tracked and untracked, non-ignored files that exist on disk.
func workingFiles(root string) ([]string, error) {
	listed, err := gitPaths(root, "ls-files", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range listed {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f))); err == nil {
			out = append(out, f)
		}
	}
	return out, nil
}

// gitPaths runs a path-listing git command NUL-delimited, so unusual file names are not
// quoted into strings that no longer match a glob.
func gitPaths(dir string, args ...string) ([]string, error) {
	cmd := exec.Command("git", append(args, "-z")...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// checkoutBase materializes ref in a temporary worktree.
func checkoutBase(repoRoot, ref string) (dir string, cleanup func(), err error) {
	dir, err = os.MkdirTemp("", "agent-factory-base-")
	if err != nil {
		return "", nil, err
	}
	if _, err := gitOutput(repoRoot, "worktree", "add", "--detach", dir, ref); err != nil {
		os.RemoveAll(dir)
		return "", nil, fmt.Errorf("check out base ref %s (fetch full history, e.g. actions/checkout fetch-depth: 0): %w", ref, err)
	}
	return dir, func() {
		_, _ = gitOutput(repoRoot, "worktree", "remove", "--force", dir)
		os.RemoveAll(dir)
	}, nil
}
