package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snackpackgames/agent-factory/internal/config"
)

const helperSource = `package app

import "fmt"

// SumPositive adds up the positive entries.
func SumPositive(values []int, limit int) (int, error) {
	total := 0
	for i, v := range values {
		if i >= limit {
			return 0, fmt.Errorf("too many values: %d of %d", len(values), limit)
		}
		if v > 0 {
			total += v
		}
	}
	return total, nil
}
`

// standardsRepo commits a factory with standards on and one helper function to main.
func standardsRepo(t *testing.T) gitRepo {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available in PATH")
	}
	r := newGitRepo(t)
	r.write(".agent-factory/factory.yaml", `apiVersion: agent-factory/v1
kind: Factory
metadata: {name: std, default_branch: main}
providers:
  cs: {type: claude-code-schedule}
standards:
  max_instruction_lines: 5
  max_attempts: 2
  boundaries:
    - {paths: [app/domain/**], deny_imports: ["**/infra/**"], reason: Dependencies point inward.}
  rules:
    - {name: no-todo, rule: TODO files are not committed., run: test ! -e app/TODO}
`)
	r.write(".agent-factory/automations/pickup.yaml", `apiVersion: agent-factory/v1
kind: Automation
metadata: {name: pickup}
schedule: "0 2 * * *"
prompt: {inline: Fix one bug.}
`)
	r.write("AGENTS.md", "one\ntwo\n")
	r.write("app/sum.go", helperSource)
	r.write("app/sum_test.go", "package app\n")
	r.commit("base")
	r.chdir()
	return r
}

func standards(t *testing.T) (string, error) {
	t.Helper()
	return captureStdout(t, func() error { return runStandards([]string{"--base", "main"}) })
}

func TestRunStandards(t *testing.T) {
	duplicate := strings.NewReplacer("SumPositive", "AddPositive", "adds up", "totals").Replace(helperSource)
	cases := []struct {
		name   string
		change func(r gitRepo)
		fails  bool
		want   string
	}{
		{"clean tree", func(gitRepo) {}, false, "[pass] rule: no-todo"},
		{"untracked copy", func(r gitRepo) { r.write("app/copy.go", duplicate) }, true, "similar to app/sum.go:6"},
		{"exact copy", func(r gitRepo) { r.write("other/sum.go", helperSource) }, true, "100% similar"},
		{"copy in a test file", func(r gitRepo) { r.write("app/copy_test.go", duplicate) }, false, "[pass] duplicate code"},
		{"moved file", func(r gitRepo) { r.git("mv", "app/sum.go", "app/total.go") }, false, "[pass] duplicate code"},
		{"edit in place", func(r gitRepo) {
			r.write("app/sum.go", strings.Replace(helperSource, "v > 0", "v >= 0", 1))
		}, false, "changed without a test change"},
		{"deleted test", func(r gitRepo) { r.git("rm", "-q", "app/sum_test.go") }, false, "[warn] tests: deletes test files: app/sum_test.go"},
		{"instruction bloat", func(r gitRepo) { r.write("AGENTS.md", strings.Repeat("x\n", 6)) }, true, "AGENTS.md has 6 lines (limit 5)"},
		{"forbidden import", func(r gitRepo) {
			r.write("app/domain/d.go", "package domain\n\nimport _ \"m.io/app/infra\"\n")
		}, true, "app/domain/d.go imports m.io/app/infra (Dependencies point inward.)"},
		{"import outside the fence", func(r gitRepo) {
			r.write("app/other/d.go", "package other\n\nimport _ \"m.io/app/infra\"\n")
		}, false, "[pass] boundaries"},
		{"secret", func(r gitRepo) { r.write("app/k.txt", "a\nkey=AKIA"+strings.Repeat("Q", 16)+"\n") }, true, "app/k.txt:2 AWS access key"},
		{"broken rule", func(r gitRepo) { r.write("app/TODO", "later\n") }, true, "TODO files are not committed. (exit 1)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := standardsRepo(t)
			c.change(r)
			out, err := standards(t)
			if (err != nil) != c.fails {
				t.Errorf("err = %v, want failure %v\n%s", err, c.fails, out)
			}
			if !strings.Contains(out, c.want) {
				t.Errorf("output is missing %q:\n%s", c.want, out)
			}
		})
	}
}

func TestRunStandardsAllowsShrinkingAnOversizedFile(t *testing.T) {
	r := standardsRepo(t)
	r.write("AGENTS.md", strings.Repeat("x\n", 9))
	r.commit("already oversized")
	r.write("AGENTS.md", strings.Repeat("x\n", 7))
	out, err := standards(t)
	if err != nil || !strings.Contains(out, "[warn] instruction files") {
		t.Errorf("err = %v\n%s", err, out)
	}
}

func TestRunStandardsRequiresOptIn(t *testing.T) {
	r := standardsRepo(t)
	b, err := os.ReadFile(filepath.Join(r.dir, ".agent-factory/factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(b), "standards:")
	r.write(".agent-factory/factory.yaml", head)
	if _, err := standards(t); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckPREnforcesBaseStandards(t *testing.T) {
	r := standardsRepo(t)
	loaded, err := config.Load(filepath.Join(r.dir, ".agent-factory"), config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	prompt := loaded.Automations[0].RenderedPrompt
	body := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(body, []byte(prompt[strings.Index(prompt, config.ResultBlockMarker):]), 0o644); err != nil {
		t.Fatal(err)
	}
	check := func() (string, error) {
		return captureStdout(t, func() error {
			return runCheckPR([]string{"--base", "main", "--branch", "af/pickup/x", "--body-file", body})
		})
	}

	r.git("checkout", "-q", "-b", "af/pickup/x")
	r.write("app/sum.go", strings.Replace(helperSource, "v > 0", "v >= 0", 1))
	r.write("app/sum_test.go", "package app // covers zero\n")
	r.commit("legitimate change")
	if out, err := check(); err != nil {
		t.Fatalf("legitimate PR failed: %v\n%s", err, out)
	}

	r.write("app/sum.go", helperSource)
	r.write("app/TODO", "later\n")
	r.write("app/copy.go", helperSource)
	r.git("mv", ".agent-factory/factory.yaml", "factory.yaml")
	r.commit("copy code and move the config away")
	out, err := check()
	if err == nil {
		t.Fatalf("expected failure:\n%s", out)
	}
	for _, want := range []string{"[fail] duplicate code", "[fail] rule: no-todo", "modifies frozen paths: .agent-factory/factory.yaml"} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
}

func TestRunSearch(t *testing.T) {
	r := standardsRepo(t)
	search := func(args ...string) string {
		out, err := captureStdout(t, func() error { return runSearch(args) })
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := search("--limit", "1", "sum positive numbers"); !strings.Contains(out, "app/sum.go:6") {
		t.Errorf("unexpected result: %s", out)
	}
	if out := search("zebra"); !strings.Contains(out, "No similar code") {
		t.Errorf("unexpected result: %s", out)
	}
	if err := runSearch(nil); err == nil {
		t.Error("expected a usage error without a query")
	}
	// The cache must not show up as a change.
	if files, err := gitPaths(r.dir, "ls-files", "--others", "--exclude-standard"); err != nil || len(files) != 0 {
		t.Errorf("search left untracked files %v (err=%v)", files, err)
	}
}

func TestPreexistingProblemsOnlyWarn(t *testing.T) {
	r := standardsRepo(t)
	token := "ghp_" + strings.Repeat("a", 36)
	r.write("app/domain/d.go", "package domain\n\nimport _ \"m.io/app/infra\"\n")
	r.write("app/k.txt", token+"\n")
	r.commit("existing problems")
	r.write("app/k.txt", token+"\nmore\n")
	out, err := standards(t)
	if err != nil || !strings.Contains(out, "[warn] boundaries: existing violations") || !strings.Contains(out, "[pass] secrets") {
		t.Errorf("err = %v\n%s", err, out)
	}
	if strings.Contains(out, token) {
		t.Error("output leaks the credential")
	}
}

// hook sends one event to runHook and returns the reason it blocked with, if any.
func hook(t *testing.T, event map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(in, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	orig := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = orig }()
	out, err := captureStdout(t, func() error { return runHook([]string{"--base", "main"}) })
	if err != nil {
		t.Fatal(err)
	}
	if out == "" {
		return ""
	}
	var d struct{ Decision, Reason string }
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.Decision != "block" {
		t.Fatalf("unexpected hook output %q (err=%v)", out, err)
	}
	return d.Reason
}

func TestHookChecksOnlyTheEditedFile(t *testing.T) {
	r := standardsRepo(t)
	r.write("app/copy.go", strings.ReplaceAll(helperSource, "SumPositive", "AddPositive"))
	r.write("app/ok.go", "package app\n")
	edit := func(path string) string {
		return hook(t, map[string]any{"hook_event_name": "PostToolUse", "tool_input": map[string]any{"file_path": path}})
	}
	if got := edit(filepath.Join(r.dir, "app/copy.go")); !strings.Contains(got, "similar to app/sum.go") {
		t.Errorf("duplicate not reported: %q", got)
	}
	for _, clean := range []string{filepath.Join(r.dir, "app/ok.go"), filepath.Join(t.TempDir(), "x.go"), ""} {
		if got := edit(clean); got != "" {
			t.Errorf("edit of %q blocked: %s", clean, got)
		}
	}
}

func TestHookStopCapsAttempts(t *testing.T) {
	r := standardsRepo(t)
	stop := func(session string) string {
		return hook(t, map[string]any{"hook_event_name": "Stop", "session_id": session})
	}
	if got := stop("a"); got != "" {
		t.Fatalf("clean tree blocked: %s", got)
	}
	r.write("app/TODO", "later\n")
	for _, want := range []string{"attempt 1 of 2", "attempt 2 of 2"} {
		if got := stop("a"); !strings.Contains(got, want) || !strings.Contains(got, "TODO files are not committed.") {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if got := stop("b"); !strings.Contains(got, "attempt 1 of 2") {
		t.Errorf("sessions must count separately: %q", got)
	}
	if got := stop("a"); got != "" {
		t.Errorf("still blocking after the cap: %s", got)
	}
	if got := stop("a"); !strings.Contains(got, "attempt 1 of 2") {
		t.Errorf("the next prompt should get fresh attempts: %q", got)
	}
	if err := os.Remove(filepath.Join(r.dir, "app/TODO")); err != nil {
		t.Fatal(err)
	}
	if got := stop("a"); got != "" {
		t.Errorf("fixed tree blocked: %s", got)
	}
}

func TestDuplicateThresholdOfOneStillCatchesExactCopies(t *testing.T) {
	r := standardsRepo(t)
	b, err := os.ReadFile(filepath.Join(r.dir, ".agent-factory/factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	r.write(".agent-factory/factory.yaml", string(b)+"  duplicates: {threshold: 1, exclude: [legacy/**]}\n")
	r.write("legacy/sum.go", helperSource)
	if out, err := standards(t); err != nil {
		t.Errorf("excluded path was compared: %v\n%s", err, out)
	}
	if out, err := captureStdout(t, func() error { return runSearch([]string{"sum positive"}) }); err != nil || strings.Contains(out, "legacy/") {
		t.Errorf("search ignored the exclude list: %v\n%s", err, out)
	}
	r.write("app/copy.go", helperSource)
	if out, err := standards(t); err == nil {
		t.Errorf("exact copy passed at threshold 1:\n%s", out)
	}
}

func TestDoctorReportsMissingDenyRules(t *testing.T) {
	r := standardsRepo(t)
	doctor := func() string {
		out, err := captureStdout(t, func() error { return runDoctor(nil) })
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := doctor(); !strings.Contains(out, "does not deny: "+strings.Join(config.BaselineDeny, ", ")) || !strings.Contains(out, "standards=on") {
		t.Errorf("missing settings not reported:\n%s", out)
	}
	deny, err := json.Marshal(map[string]any{"permissions": map[string]any{"deny": config.BaselineDeny}})
	if err != nil {
		t.Fatal(err)
	}
	r.write(".claude/settings.json", string(deny))
	if out := doctor(); strings.Contains(out, "settings.json") {
		t.Errorf("complete settings still reported:\n%s", out)
	}
	r.write(".claude/settings.json", "{")
	if out := doctor(); !strings.Contains(out, "WARN .claude/settings.json") {
		t.Errorf("broken settings not reported:\n%s", out)
	}
}
