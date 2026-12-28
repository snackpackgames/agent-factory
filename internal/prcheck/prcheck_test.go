package prcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func loadFixture(t *testing.T) *config.LoadedFactory {
	t.Helper()
	return loadFixtureWith(t, "")
}

// loadFixtureWith appends extraGuardrails (indented guardrails keys) to the factory YAML.
func loadFixtureWith(t *testing.T, extraGuardrails string) *config.LoadedFactory {
	t.Helper()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: game
provider:
  type: gemini-triggers
  agent: antigravity-preview-09-2026
defaults:
  time_zone: UTC
  model: gemini-3.8-flash
  max_total_tokens: 100000
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
guardrails:
  frozen_paths: [".agent-factory/**", "**/*_test.go"]
  hidden_verify:
    - name: secret-smoke
      run: ./hidden.sh
`+extraGuardrails)
	mustWrite(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	mustWrite(t, filepath.Join(dir, "automations/fixit.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: fixit
schedule: "0 3 * * *"
prompt:
  inline: "Fix one issue."
objective:
  goal: Fix it.
  done_when: ["Regression test added", "Bug no longer reproduces"]
verify:
  - name: test
    run: go test ./...
output:
  artifacts: [build_url]
`)
	mustWrite(t, filepath.Join(dir, "automations/legacy.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: legacy
schedule: "0 4 * * *"
prompt:
  inline: "Legacy."
`)
	lf, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return lf
}

func automation(lf *config.LoadedFactory, name string) config.ResolvedAutomation {
	for _, a := range lf.Automations {
		if a.Name == name {
			return a
		}
	}
	return config.ResolvedAutomation{}
}

func body(t *testing.T, r RunResult) string {
	t.Helper()
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return "Fixes #12.\n\n" + config.ResultBlockMarker + "\n" + string(b) + "\n-->\n"
}

func goodResult(lf *config.LoadedFactory) RunResult {
	a := automation(lf, "fixit")
	return RunResult{
		Automation:   "game/fixit",
		PromptSHA256: a.SourcePromptSHA256,
		Model:        a.Model,
		DoneWhen: []Criterion{
			{Criterion: "Regression test added", Met: true, Evidence: "x_test.go"},
			{Criterion: "Bug no longer reproduces", Met: true, Evidence: "manual repro"},
		},
		Verify:    []VerifyOutcome{{Name: "test", ExitCode: 0}},
		Artifacts: map[string]string{"build_url": "https://ci.example/build/1"},
	}
}

func levels(rep Report) map[string]Level {
	out := map[string]Level{}
	for _, f := range rep.Findings {
		// Keep the worst level per check.
		if cur, ok := out[f.Check]; !ok || cur != Fail {
			out[f.Check] = f.Level
		}
	}
	return out
}

func TestNotAgentPR(t *testing.T) {
	lf := loadFixture(t)
	rep := Evaluate(Input{Loaded: lf, Branch: "feature/human", Body: "hi", ChangedFiles: []string{".agent-factory/factory.yaml"}})
	if rep.IsAgentPR || rep.Failed() {
		t.Fatalf("human PR should be ignored: %+v", rep)
	}
	if !strings.Contains(FormatMarkdown(rep), "Not an agent PR") {
		t.Fatalf("markdown should say not an agent PR")
	}
}

func TestGoodAgentPRPasses(t *testing.T) {
	lf := loadFixture(t)
	rep := Evaluate(Input{Loaded: lf, Branch: "af/fixit/issue-12", Body: body(t, goodResult(lf)), ChangedFiles: []string{"src/a.go", "src/b.go"}})
	if !rep.IsAgentPR || rep.Automation == nil || rep.Automation.Name != "fixit" {
		t.Fatalf("expected agent PR for fixit: %+v", rep)
	}
	if rep.Failed() {
		t.Fatalf("expected pass, got %s", FormatText(rep))
	}
	for _, f := range rep.Findings {
		if f.Level == Warn {
			t.Errorf("unexpected warning: %+v", f)
		}
	}
}

func TestFailures(t *testing.T) {
	lf := loadFixture(t)
	cases := []struct {
		name    string
		branch  string
		mutate  func(*RunResult)
		files   []string
		rawBody string
		check   string
	}{
		{name: "frozen test file", branch: "af/fixit/x", files: []string{"pkg/a_test.go"}, check: "frozen paths"},
		{name: "frozen config", branch: "af/fixit/x", files: []string{".agent-factory/automations/fixit.yaml"}, check: "frozen paths"},
		{name: "missing block", branch: "af/fixit/x", rawBody: "no block here", check: "result block"},
		{name: "broken json", branch: "af/fixit/x", rawBody: config.ResultBlockMarker + "\n{not json\n-->", check: "result block"},
		{name: "unclosed block", branch: "af/fixit/x", rawBody: config.ResultBlockMarker + "\n{}", check: "result block"},
		{name: "unmet criterion", branch: "af/fixit/x", mutate: func(r *RunResult) { r.DoneWhen[1].Met = false }, check: "done_when"},
		{name: "missing criterion", branch: "af/fixit/x", mutate: func(r *RunResult) { r.DoneWhen = r.DoneWhen[:1] }, check: "done_when"},
		{name: "self-reported verify failure", branch: "af/fixit/x", mutate: func(r *RunResult) { r.Verify[0].ExitCode = 2 }, check: "verify (self-reported)"},
		{name: "missing artifact", branch: "af/fixit/x", mutate: func(r *RunResult) { r.Artifacts = nil }, check: "artifacts"},
		{name: "branch and block disagree", branch: "af/legacy/x", check: "provenance"},
		{name: "unknown automation", branch: "af/ghost/x", check: "provenance"},
		{name: "foreign factory", branch: "feature/x", mutate: func(r *RunResult) { r.Automation = "other/fixit" }, check: "provenance"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := goodResult(lf)
			if c.mutate != nil {
				c.mutate(&r)
			}
			b := body(t, r)
			if c.rawBody != "" {
				b = c.rawBody
			}
			files := c.files
			if files == nil {
				files = []string{"src/a.go"}
			}
			rep := Evaluate(Input{Loaded: lf, Branch: c.branch, Body: b, ChangedFiles: files})
			if got := levels(rep)[c.check]; got != Fail {
				t.Fatalf("check %q = %q, want fail\n%s", c.check, got, FormatText(rep))
			}
		})
	}
}

func TestProvenanceDriftWarns(t *testing.T) {
	lf := loadFixture(t)
	r := goodResult(lf)
	r.PromptSHA256 = "deadbeef"
	r.Model = "other-model"
	rep := Evaluate(Input{Loaded: lf, Branch: "af/fixit/x", Body: body(t, r), ChangedFiles: []string{"src/a.go"}})
	if rep.Failed() {
		t.Fatalf("drift should warn, not fail: %s", FormatText(rep))
	}
	if got := levels(rep)["provenance"]; got != Warn {
		t.Fatalf("provenance = %q, want warn", got)
	}
}

func TestLegacyAutomationWithoutContractWarns(t *testing.T) {
	lf := loadFixture(t)
	rep := Evaluate(Input{Loaded: lf, Branch: "af/legacy/x", Body: "", ChangedFiles: []string{"src/a.go"}})
	if rep.Failed() {
		t.Fatalf("legacy without contract should not fail: %s", FormatText(rep))
	}
	if got := levels(rep)["result block"]; got != Warn {
		t.Fatalf("result block = %q, want warn", got)
	}
}

func TestRunVerify(t *testing.T) {
	lf := loadFixture(t)
	rep := Evaluate(Input{Loaded: lf, Branch: "af/fixit/x", Body: body(t, goodResult(lf)), ChangedFiles: []string{"src/a.go"}})

	var ran []string
	runner := func(ctx context.Context, dir, command string) (string, int, error) {
		ran = append(ran, command)
		if command == "./hidden.sh" {
			return "SECRET hidden output", 1, nil
		}
		return "ok\nFAIL: TestThing\n", 1, nil
	}
	RunVerify(context.Background(), &rep, lf.HiddenVerify, t.TempDir(), time.Minute, runner)

	if fmt.Sprint(ran) != "[go test ./... ./hidden.sh]" {
		t.Fatalf("ran %v", ran)
	}
	lv := levels(rep)
	if lv["verify: test"] != Fail || lv["hidden check: secret-smoke"] != Fail {
		t.Fatalf("expected both to fail: %v", lv)
	}
	md := FormatMarkdown(rep)
	if !strings.Contains(md, "FAIL: TestThing") {
		t.Errorf("visible verify output should be shown:\n%s", md)
	}
	if strings.Contains(md, "SECRET") || strings.Contains(md, "./hidden.sh") {
		t.Errorf("hidden check command/output must not be shown:\n%s", md)
	}
}

func TestRunVerifySkipsNonAgentPR(t *testing.T) {
	lf := loadFixture(t)
	rep := Evaluate(Input{Loaded: lf, Branch: "main", Body: ""})
	called := false
	RunVerify(context.Background(), &rep, lf.HiddenVerify, t.TempDir(), time.Minute, func(context.Context, string, string) (string, int, error) {
		called = true
		return "", 0, nil
	})
	if called {
		t.Fatal("verify should not run for non-agent PRs")
	}
}

func TestBranchRootDisabledUsesResultBlockOnly(t *testing.T) {
	lf := loadFixtureWith(t, "  branch_root: \"\"\n")
	if lf.BranchRoot != "" {
		t.Fatalf("BranchRoot = %q, want disabled", lf.BranchRoot)
	}

	// Without a result block, no branch name makes a PR an agent PR.
	for _, br := range []string{"feature/12-fix", "af/fixit/x", "main"} {
		rep := Evaluate(Input{Loaded: lf, Branch: br, Body: "no block", ChangedFiles: []string{".agent-factory/factory.yaml"}})
		if rep.IsAgentPR {
			t.Errorf("branch %q without a result block should not be an agent PR", br)
		}
	}

	// A repo-convention branch with a valid block is checked and passes cleanly.
	rep := Evaluate(Input{Loaded: lf, Branch: "feature/12-fix", Body: body(t, goodResult(lf)), ChangedFiles: []string{"src/a.go"}})
	if !rep.IsAgentPR || rep.Automation == nil || rep.Automation.Name != "fixit" {
		t.Fatalf("expected agent PR for fixit: %s", FormatText(rep))
	}
	if rep.Failed() {
		t.Fatalf("expected pass: %s", FormatText(rep))
	}
	for _, f := range rep.Findings {
		if f.Check == "branch" {
			t.Errorf("no branch warning expected when prefixes are disabled: %+v", f)
		}
	}

	// Frozen paths still apply.
	rep = Evaluate(Input{Loaded: lf, Branch: "feature/12-fix", Body: body(t, goodResult(lf)), ChangedFiles: []string{"pkg/a_test.go"}})
	if levels(rep)["frozen paths"] != Fail {
		t.Fatalf("frozen paths should still fail: %s", FormatText(rep))
	}
}

func TestMultiProviderModelProvenance(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: game
providers:
  fast:
    type: gemini-triggers
    agent: antigravity-preview-09-2026
    model: gemini-3.5-flash-lite
  deep:
    type: gemini-interactions
    agent: antigravity-preview-09-2026
    model: gemini-4-hydrogen
defaults:
  time_zone: UTC
  model: gemini-3.8-flash
  max_total_tokens: 100000
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
`)
	mustWrite(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	mustWrite(t, filepath.Join(dir, "automations/fixit.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: fixit
providers: [fast, deep]
schedule: "0 3 * * *"
prompt:
  inline: "Fix one issue."
objective:
  goal: Fix it.
  done_when: ["Regression test added"]
verify:
  - name: test
    run: go test ./...
`)
	lf, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := automation(lf, "fixit")

	// Either bound provider's model should pass without provenance warning.
	for _, m := range []string{"gemini-3.5-flash-lite", "gemini-4-hydrogen"} {
		r := RunResult{
			Automation:   "game/fixit",
			PromptSHA256: a.SourcePromptSHA256,
			Model:        m,
			DoneWhen:     []Criterion{{Criterion: "Regression test added", Met: true, Evidence: "ok"}},
			Verify:       []VerifyOutcome{{Name: "test", ExitCode: 0}},
		}
		rep := Evaluate(Input{Loaded: lf, Branch: "af/fixit/x", Body: body(t, r), ChangedFiles: []string{"src/a.go"}})
		if rep.Failed() {
			t.Fatalf("model %q unexpectedly failed: %s", m, FormatText(rep))
		}
		if got := levels(rep)["provenance"]; got == Warn {
			t.Fatalf("model %q should not trigger provenance warn: %s", m, FormatText(rep))
		}
	}

	// An undeclared model still warns.
	r := RunResult{
		Automation:   "game/fixit",
		PromptSHA256: a.SourcePromptSHA256,
		Model:        "unknown-model",
		DoneWhen:     []Criterion{{Criterion: "Regression test added", Met: true, Evidence: "ok"}},
		Verify:       []VerifyOutcome{{Name: "test", ExitCode: 0}},
	}
	rep := Evaluate(Input{Loaded: lf, Branch: "af/fixit/x", Body: body(t, r), ChangedFiles: []string{"src/a.go"}})
	if got := levels(rep)["provenance"]; got != Warn {
		t.Fatalf("undeclared model provenance = %q, want warn", got)
	}
}

func TestClaudeScheduleUnpinnedModelDoesNotWarn(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: fiber
providers:
  claude-schedule:
    type: claude-code-schedule
`)
	mustWrite(t, filepath.Join(dir, "automations/pickup.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: pickup
schedule: "12 2 * * *"
prompt:
  inline: "Pick up one issue."
objective:
  goal: Fix one issue.
  done_when: ["Fixed"]
verify:
  - name: test
    run: go test ./...
`)
	lf, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := automation(lf, "pickup")
	r := RunResult{
		Automation:   "fiber/pickup",
		PromptSHA256: a.SourcePromptSHA256,
		Model:        "claude-sonnet-4-6",
		DoneWhen:     []Criterion{{Criterion: "Fixed", Met: true, Evidence: "ok"}},
		Verify:       []VerifyOutcome{{Name: "test", ExitCode: 0}},
	}
	rep := Evaluate(Input{Loaded: lf, Branch: "af/pickup/issue-1", Body: body(t, r), ChangedFiles: []string{"src/a.go"}})
	if rep.Failed() {
		t.Fatalf("expected pass: %s", FormatText(rep))
	}
	if got := levels(rep)["provenance"]; got == Warn {
		t.Fatalf("unpinned claude-schedule should not warn on model: %s", FormatText(rep))
	}
}

func TestRunVerifyTimeoutErrorAndFormattingEdges(t *testing.T) {
	lf := loadFixture(t)
	rep := Evaluate(Input{Loaded: lf, Branch: "feature/wrong-prefix", Body: body(t, goodResult(lf)), ChangedFiles: []string{"src/a.go"}})
	if got := levels(rep)["branch"]; got != Warn {
		t.Fatalf("expected branch prefix warning, got: %s", FormatText(rep))
	}

	// Simulate command timeout and tail truncation (>40 lines).
	var longOut strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&longOut, "line-%02d | pipe\n", i)
	}
	timeoutRunner := func(ctx context.Context, _, cmd string) (string, int, error) {
		if cmd == "go test ./..." {
			return longOut.String(), 1, nil
		}
		<-ctx.Done()
		return "", -1, ctx.Err()
	}
	RunVerify(context.Background(), &rep, lf.HiddenVerify, t.TempDir(), 20*time.Millisecond, timeoutRunner)

	md := FormatMarkdown(rep)
	if !strings.Contains(md, "timed out after") {
		t.Errorf("expected timeout message in markdown:\n%s", md)
	}
	if strings.Contains(md, "line-01") || !strings.Contains(md, "line-50") {
		t.Errorf("expected tail(40) to drop line-01 and keep line-50:\n%s", md)
	}
	txt := FormatText(rep)
	if !strings.Contains(txt, "Result: FAILED") {
		t.Errorf("expected FAILED text report:\n%s", txt)
	}
}

func TestEvaluateNamedAutomationIgnoresResultBlock(t *testing.T) {
	lf := loadFixture(t)
	unmet := goodResult(lf)
	unmet.DoneWhen[0].Met = false
	for name, tc := range map[string]struct {
		automation, branch, body, file string
		want                           Level
	}{
		"no block":            {"fixit", "feature/12-fix", "", "src/a.go", Pass},
		"unmet claim ignored": {"fixit", "feature/12-fix", body(t, unmet), "src/a.go", Pass},
		"broken block":        {"fixit", "feature/12-fix", config.ResultBlockMarker + " nope", "src/a.go", Pass},
		"frozen path":         {"fixit", "feature/12-fix", body(t, goodResult(lf)), ".agent-factory/factory.yaml", Fail},
		"unknown automation":  {"missing", "af/fixit/x", body(t, goodResult(lf)), "src/a.go", Fail},
	} {
		t.Run(name, func(t *testing.T) {
			rep := Evaluate(Input{Loaded: lf, Automation: tc.automation, Branch: tc.branch, Body: tc.body, ChangedFiles: []string{tc.file}})
			if !rep.IsAgentPR || rep.Verdict() != tc.want {
				t.Fatalf("agent PR %v, verdict %s, want %s: %+v", rep.IsAgentPR, rep.Verdict(), tc.want, rep.Findings)
			}
		})
	}
}
