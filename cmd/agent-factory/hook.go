package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/codeindex"
	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/prcheck"
)

// hookEvent is the part of Claude Code's hook input that the standards need.
type hookEvent struct {
	SessionID string `json:"session_id"`
	Event     string `json:"hook_event_name"`
	ToolInput struct {
		FilePath string `json:"file_path"`
	} `json:"tool_input"`
}

// runHook applies the standards from a Claude Code hook, so they run whether or not the
// agent chooses to. After an edit it checks that file; on Stop it checks the whole change
// and keeps the agent working until it passes or runs out of attempts.
func runHook(args []string) error {
	fs := flag.NewFlagSet("hook", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory, relative to the repository root")
	base := fs.String("base", "", "Git ref the change is compared against (default origin/<metadata.default_branch>)")
	timeout := fs.Duration("timeout", 5*time.Minute, "Timeout per rule command")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var ev hookEvent
	if err := json.NewDecoder(os.Stdin).Decode(&ev); err != nil {
		return fmt.Errorf("read hook event from stdin: %w", err)
	}
	repoRoot, err := gitRoot()
	if err != nil {
		return err
	}
	loaded, err := config.Load(filepath.Join(repoRoot, *dir), config.LoadOptions{})
	if err != nil {
		return err
	}
	if loaded.Standards == nil {
		return nil
	}

	switch ev.Event {
	case "PostToolUse":
		file := repoRelative(repoRoot, ev.ToolInput.FilePath)
		if file == "" {
			return nil
		}
		rep, _, err := checkWorkingTree(repoRoot, loaded, *base, file)
		if err != nil || !rep.Failed() {
			return err
		}
		return blockHook(os.Stdout, "This edit breaks the engineering standards. Fix it before continuing.\n"+formatFailures(rep))
	case "Stop":
		rep, changed, err := checkWorkingTree(repoRoot, loaded, *base, "")
		if err != nil {
			return err
		}
		attempts := filepath.Join(repoRoot, *dir, ".cache", "attempts-"+shortID(ev.SessionID))
		if len(changed) > 0 {
			prcheck.RunRules(context.Background(), &rep, loaded.Standards.Rules, repoRoot, *timeout, prcheck.ShellRunner)
		}
		if !rep.Failed() {
			_ = os.Remove(attempts)
			return nil
		}
		used := readCount(attempts)
		limit := loaded.Standards.MaxAttempts
		if used >= limit {
			// Let the agent stop: more retries would only spend tokens. check-pr still
			// blocks the pull request. A later prompt starts a fresh set of attempts.
			_ = os.Remove(attempts)
			fmt.Fprintf(os.Stderr, "Standards still fail after %d attempts; a person needs to look.\n%s", limit, formatFailures(rep))
			return nil
		}
		if err := writeCount(attempts, used+1); err != nil {
			return err // without a count the loop would be unbounded, so do not block
		}
		return blockHook(os.Stdout, fmt.Sprintf("Engineering standards fail (attempt %d of %d). Fix these, or explain what blocks you if this is the last attempt.\n%s", used+1, limit, formatFailures(rep)))
	}
	return nil
}

// blockHook reports through JSON because Claude Code ignores exit code 2 when a Stop
// hook's stderr happens to look like a missing script.
func blockHook(w io.Writer, reason string) error {
	return json.NewEncoder(w).Encode(map[string]string{"decision": "block", "reason": reason})
}

func formatFailures(rep prcheck.Report) string {
	var failed prcheck.Report
	for _, f := range rep.Findings {
		if f.Level == prcheck.Fail {
			failed.Findings = append(failed.Findings, f)
		}
	}
	return prcheck.FormatFindings(failed)
}

// repoRelative converts a tool's file path to a slash-separated repository path, or ""
// when it is outside the repository.
func repoRelative(root, file string) string {
	if file == "" {
		return ""
	}
	if !filepath.IsAbs(file) {
		abs, err := filepath.Abs(file)
		if err != nil {
			return ""
		}
		file = abs
	}
	// Resolve links on both sides: git reports the real root (e.g. /private/tmp on macOS).
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if d, err := filepath.EvalSymlinks(filepath.Dir(file)); err == nil {
		file = filepath.Join(d, filepath.Base(file))
	}
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func shortID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func readCount(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func writeCount(path string, n int) error {
	if err := codeindex.EnsureCacheDir(filepath.Dir(path)); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.Itoa(n)), 0o644)
}
