package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snackpackgames/agent-factory/internal/gemini"
)

func TestShouldCancelForTokenCap(t *testing.T) {
	tests := []struct {
		name          string
		status        string
		usage         *gemini.InteractionUsage
		maxCumulative int64
		want          bool
	}{
		{
			name:          "cancels in_progress interaction over cap",
			status:        "in_progress",
			usage:         &gemini.InteractionUsage{TotalTokens: 3_000_000},
			maxCumulative: 2_500_000,
			want:          true,
		},
		{
			name:          "does not cancel completed interaction over cap",
			status:        "completed",
			usage:         &gemini.InteractionUsage{TotalTokens: 7_478_822},
			maxCumulative: 2_500_000,
			want:          false,
		},
		{
			name:          "does not cancel failed interaction over cap",
			status:        "failed",
			usage:         &gemini.InteractionUsage{TotalTokens: 3_000_000},
			maxCumulative: 2_500_000,
			want:          false,
		},
		{
			name:          "does not cancel when under cap",
			status:        "in_progress",
			usage:         &gemini.InteractionUsage{TotalTokens: 2_500_000},
			maxCumulative: 2_500_000,
			want:          false,
		},
		{
			name:          "does not cancel when cap disabled",
			status:        "in_progress",
			usage:         &gemini.InteractionUsage{TotalTokens: 9_000_000},
			maxCumulative: 0,
			want:          false,
		},
		{
			name:          "does not cancel when usage is nil",
			status:        "in_progress",
			usage:         nil,
			maxCumulative: 2_500_000,
			want:          false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			inter := gemini.InteractionResponse{
				Status: tc.status,
				Usage:  tc.usage,
			}
			if got := shouldCancelForTokenCap(inter, tc.maxCumulative); got != tc.want {
				t.Fatalf("shouldCancelForTokenCap(%q, %+v, %d) = %v, want %v",
					tc.status, tc.usage, tc.maxCumulative, got, tc.want)
			}
		})
	}
}

func TestRunRenderModes(t *testing.T) {
	dir := t.TempDir()
	mustWriteFile := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWriteFile("factory.yaml", `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: fiber
  default_branch: main
providers:
  claude-schedule:
    type: claude-code-schedule
  claude-action:
    type: claude-code-action
    model: claude-sonnet-4-6
defaults:
  provider: claude-schedule
`)
	mustWriteFile("automations/issue-pickup.yaml", `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: issue-pickup
schedule: "12 2,8 * * *"
prompt:
  inline: "Pick up one issue."
objective:
  goal: Resolve one issue.
  done_when: ["Tests pass"]
verify:
  - name: test
    run: go test ./...
`)
	mustWriteFile("automations/pr-triage.yaml", `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: pr-triage
provider: claude-action
schedule: "30 2,17 * * *"
prompt:
  inline: "Triage PRs."
`)

	// 1. Render single prompt to file.
	outPrompt := filepath.Join(dir, "out", "issue-pickup.md")
	if err := runRender([]string{"--dir", dir, "--out", outPrompt, "issue-pickup"}); err != nil {
		t.Fatalf("runRender prompt: %v", err)
	}
	raw, err := os.ReadFile(outPrompt)
	if err != nil {
		t.Fatalf("read rendered prompt: %v", err)
	}
	if !strings.Contains(string(raw), "Pick up one issue.") || !strings.Contains(string(raw), "## Agent Factory run contract") {
		t.Errorf("unexpected rendered prompt:\n%s", string(raw))
	}

	// 2. Render JSON payload for claude-code-action.
	outJSON := filepath.Join(dir, "out", "pr-triage.json")
	if err := runRender([]string{"--dir", dir, "--format", "json", "--out", outJSON, "pr-triage"}); err != nil {
		t.Fatalf("runRender json: %v", err)
	}
	rawJSON, err := os.ReadFile(outJSON)
	if err != nil {
		t.Fatalf("read rendered json: %v", err)
	}
	var payload renderedPayload
	if err := json.Unmarshal(rawJSON, &payload); err != nil {
		t.Fatalf("unmarshal rendered json: %v", err)
	}
	if payload.Provider != "claude-action" || payload.ProviderType != "claude-code-action" || payload.Model != "claude-sonnet-4-6" || !payload.Enabled {
		t.Errorf("unexpected json payload: %+v", payload)
	}

	// 3. Render bootstrap snippet for /schedule.
	outBoot := filepath.Join(dir, "out", "bootstrap.txt")
	if err := runRender([]string{"--dir", dir, "--format", "bootstrap", "--out", outBoot, "issue-pickup"}); err != nil {
		t.Fatalf("runRender bootstrap: %v", err)
	}
	rawBoot, err := os.ReadFile(outBoot)
	if err != nil {
		t.Fatalf("read bootstrap: %v", err)
	}
	if !strings.Contains(string(rawBoot), "git fetch origin main") || !strings.Contains(string(rawBoot), "git show origin/main:") {
		t.Errorf("unexpected bootstrap text:\n%s", string(rawBoot))
	}

	// 4. Render all automations to a directory.
	outAll := filepath.Join(dir, "rendered-all")
	if err := runRender([]string{"--dir", dir, "--all", "--out-dir", outAll}); err != nil {
		t.Fatalf("runRender --all: %v", err)
	}
	for _, name := range []string{"issue-pickup.md", "pr-triage.md"} {
		if _, err := os.Stat(filepath.Join(outAll, name)); err != nil {
			t.Errorf("expected %s to be written: %v", name, err)
		}
	}
}

func TestRunRenderCheckAndRenderDir(t *testing.T) {
	repo := t.TempDir()
	factoryDir := filepath.Join(repo, ".agent-factory")
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".agent-factory/factory.yaml", `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: fiber
  default_branch: main
providers:
  claude-schedule:
    type: claude-code-schedule
    render_dir: documentation/agents
defaults:
  provider: claude-schedule
`)
	write(".agent-factory/automations/issue-pickup.yaml", `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: issue-pickup
schedule: "12 2,8 * * *"
prompt:
  inline: "Pick up one issue."
objective:
  goal: Resolve one issue.
  done_when: ["Tests pass"]
verify:
  - name: test
    run: go test ./...
`)

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. Bootstrap automatically points at provider.render_dir (documentation/agents/).
	bootOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", factoryDir, "--format", "bootstrap", "issue-pickup"})
	})
	if err != nil {
		t.Fatalf("render bootstrap: %v", err)
	}
	if !strings.Contains(bootOut, "git show origin/main:documentation/agents/issue-pickup.md") {
		t.Errorf("bootstrap did not use provider.render_dir:\n%s", bootOut)
	}

	// 2. --all --check fails with exit code 1 when rendered file is missing.
	missOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", factoryDir, "--provider", "claude-schedule", "--all", "--check"})
	})
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.code != 1 {
		t.Fatalf("expected exit code 1 for missing file, got: %v\n%s", err, missOut)
	}
	if !strings.Contains(missOut, "MISSING documentation/agents/issue-pickup.md") {
		t.Errorf("expected MISSING summary:\n%s", missOut)
	}

	// 3. --all writes directly into documentation/agents/ without passing --out-dir.
	if _, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", factoryDir, "--provider", "claude-schedule", "--all"})
	}); err != nil {
		t.Fatalf("render --all: %v", err)
	}
	renderedPath := filepath.Join(repo, "documentation", "agents", "issue-pickup.md")
	rawBytes, err := os.ReadFile(renderedPath)
	if err != nil {
		t.Fatalf("expected rendered file at %s: %v", renderedPath, err)
	}

	// 4. --all --check passes cleanly now.
	okOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", factoryDir, "--provider", "claude-schedule", "--all", "--check"})
	})
	if err != nil || !strings.Contains(okOut, "OK: 1 rendered prompt(s) up to date.") {
		t.Fatalf("expected up-to-date check pass, err=%v\n%s", err, okOut)
	}

	// 5. Single-automation --check passes (even with CRLF line endings on Windows).
	crlf := strings.ReplaceAll(string(rawBytes), "\n", "\r\n")
	if err := os.WriteFile(renderedPath, []byte(crlf), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", factoryDir, "--check", "issue-pickup"})
	}); err != nil {
		t.Fatalf("expected CRLF-normalized --check pass, got: %v", err)
	}

	// 6. Modifying the checked-in file causes --check to fail with a STALE diff summary.
	stale := strings.Replace(string(rawBytes), "Pick up one issue.", "Outdated prompt text.", 1)
	if err := os.WriteFile(renderedPath, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	staleOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", factoryDir, "--provider", "claude-schedule", "--all", "--check"})
	})
	if !errors.As(err, &exitErr) || exitErr.code != 1 {
		t.Fatalf("expected exit code 1 on stale file, got: %v\n%s", err, staleOut)
	}
	if !strings.Contains(staleOut, "STALE   documentation/agents/issue-pickup.md") ||
		!strings.Contains(staleOut, "first diff at line 1") ||
		!strings.Contains(staleOut, "Outdated prompt text.") {
		t.Errorf("unexpected stale diff summary:\n%s", staleOut)
	}
}
