package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/prcheck"
)

// needsReviewExitCode is distinct from failure (1) and usage errors (2). It is non-zero
// so a caller that only looks at the exit status cannot auto-merge unproven work.
const needsReviewExitCode = 3

// runCheckPR evaluates an agent PR against guardrails loaded from the PR's base ref,
// so the PR under review cannot weaken the checks applied to it.
func runCheckPR(args []string) error {
	fs := flag.NewFlagSet("check-pr", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory, relative to the repository root")
	base := fs.String("base", "", "Base git ref or SHA of the PR (guardrails are read from here) [required]")
	head := fs.String("head", "HEAD", "Head git ref or SHA of the PR")
	branch := fs.String("branch", "", "PR head branch name [required]")
	bodyFile := fs.String("body-file", "", "File containing the PR description ('-' for stdin)")
	automation := fs.String("automation", "", "Check the PR as this automation's and ignore any result block, so nothing the agent reports affects the verdict")
	markdown := fs.Bool("markdown", false, "Format output as GitHub-flavored Markdown")
	jsonOut := fs.String("json-out", "", "Also write the report as JSON to this file")
	noVerify := fs.Bool("no-verify", false, "Skip re-running verify, hidden_verify, and standards.rules commands")
	verifyTimeout := fs.Duration("verify-timeout", 20*time.Minute, "Timeout per verify command")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *base == "" || *branch == "" {
		return fmt.Errorf("--base and --branch are required")
	}

	body := ""
	switch *bodyFile {
	case "":
	case "-":
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read PR body from stdin: %w", err)
		}
		body = string(b)
	default:
		b, err := os.ReadFile(*bodyFile)
		if err != nil {
			return fmt.Errorf("read PR body: %w", err)
		}
		body = string(b)
	}

	repoRoot, err := gitRoot()
	if err != nil {
		return err
	}
	baseTree, cleanup, err := checkoutBase(repoRoot, *base)
	if err != nil {
		return err
	}
	defer cleanup()

	loaded, err := config.Load(filepath.Join(baseTree, *dir), config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return fmt.Errorf("load guardrails from base ref %s: %w", *base, err)
	}

	// --no-renames lists both sides of a move, so moving a file out of a frozen path is caught.
	changed, err := gitPaths(repoRoot, "diff", "--name-only", "--no-renames", *base+"..."+*head)
	if err != nil {
		return fmt.Errorf("list changed files: %w", err)
	}

	rep := prcheck.Evaluate(prcheck.Input{Loaded: loaded, Branch: *branch, Body: body, ChangedFiles: changed, Automation: *automation})
	if rep.IsAgentPR && loaded.Standards != nil {
		if err := checkStandards(&rep, loaded.Standards, baseTree, repoRoot, changed); err != nil {
			return err
		}
	}
	if *noVerify {
		prcheck.MarkEvidenceUnchecked(&rep)
	} else {
		prcheck.RunVerify(context.Background(), &rep, loaded.HiddenVerify, repoRoot, *verifyTimeout, prcheck.ShellRunner)
		if rep.IsAgentPR && loaded.Standards != nil {
			prcheck.RunRules(context.Background(), &rep, loaded.Standards.Rules, repoRoot, *verifyTimeout, prcheck.ShellRunner)
		}
	}

	if *jsonOut != "" {
		b, err := prcheck.FormatJSON(rep)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*jsonOut, b, 0o644); err != nil {
			return fmt.Errorf("write JSON report: %w", err)
		}
	}
	if *markdown {
		fmt.Print(prcheck.FormatMarkdown(rep))
	} else {
		fmt.Print(prcheck.FormatText(rep))
	}
	switch rep.Verdict() {
	case prcheck.Fail:
		return &exitCodeError{code: 1}
	case prcheck.NeedsReview:
		return &exitCodeError{code: needsReviewExitCode}
	}
	return nil
}

// gitOutput returns git's stdout only, so warnings on stderr cannot corrupt parsed output.
func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
