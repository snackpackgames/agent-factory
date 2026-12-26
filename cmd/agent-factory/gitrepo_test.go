package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitRepo is a throwaway git repository for command tests.
type gitRepo struct {
	t   *testing.T
	dir string
}

// newGitRepo creates an empty repository on branch main, removed when the test ends.
func newGitRepo(t *testing.T) gitRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
	r := gitRepo{t, t.TempDir()}
	// On Windows, git marks files under .git/objects read-only, so t.TempDir's
	// cleanup fails with Access Denied unless they are made writable first.
	t.Cleanup(func() {
		_ = filepath.Walk(r.dir, func(path string, info os.FileInfo, err error) error {
			if err == nil && info != nil {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	r.git("init", "-b", "main")
	return r
}

func (r gitRepo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.local",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.local",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
}

func (r gitRepo) write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r gitRepo) commit(msg string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-m", msg)
}

// chdir enters the repository until the test ends.
func (r gitRepo) chdir() {
	r.t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chdir(r.dir); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = os.Chdir(orig) })
}
