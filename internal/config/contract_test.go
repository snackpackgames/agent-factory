package config

import (
	"path/filepath"
	"strings"
	"testing"
)

const contractFactoryYAML = `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: game
  repo: owner/game
  default_branch: main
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
`

const contractEnvYAML = `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`

const legacyAutomationYAML = `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: legacy
schedule: "0 2 * * *"
prompt:
  inline: "Do the legacy thing."
`

const contractAutomationYAML = `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: fixit
schedule: "*/30 9-17 * * 1-5"
prompt:
  inline: "Fix one issue."
objective:
  goal: Fix one labeled issue.
  done_when:
    - Regression test added
    - Issue no longer reproduces
  out_of_scope:
    - Dependency upgrades
verify:
  - name: test
    run: go test ./...
output:
  artifacts: [build_url, playtest_video]
`

func writeFactory(t *testing.T, factoryYAML string, automations map[string]string, envs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), factoryYAML)
	if envs == nil {
		envs = map[string]string{"default": contractEnvYAML}
	}
	for name, body := range envs {
		writeFile(t, filepath.Join(dir, "environments", name+".yaml"), body)
	}
	for name, body := range automations {
		writeFile(t, filepath.Join(dir, "automations", name+".yaml"), body)
	}
	return dir
}

func findAutomation(t *testing.T, lf *LoadedFactory, name string) ResolvedAutomation {
	t.Helper()
	for _, a := range lf.Automations {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("automation %q not loaded", name)
	return ResolvedAutomation{}
}

func TestContractIsOptIn(t *testing.T) {
	dir := writeFactory(t, contractFactoryYAML, map[string]string{"legacy": legacyAutomationYAML, "fixit": contractAutomationYAML}, nil)
	lf, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	legacy := findAutomation(t, lf, "legacy")
	if legacy.HasContract || legacy.RenderedPrompt != "Do the legacy thing." {
		t.Fatalf("legacy prompt must be untouched, got contract=%v prompt=%q", legacy.HasContract, legacy.RenderedPrompt)
	}
	if legacy.PromptSHA256 != legacy.SourcePromptSHA256 {
		t.Fatalf("legacy prompt hashes should match")
	}

	fixit := findAutomation(t, lf, "fixit")
	if !fixit.HasContract {
		t.Fatalf("fixit should have a contract")
	}
	if fixit.BranchPrefix != "af/fixit/" {
		t.Fatalf("branch prefix = %q", fixit.BranchPrefix)
	}
	if fixit.PromptSHA256 == fixit.SourcePromptSHA256 {
		t.Fatalf("contract should change the rendered prompt hash")
	}
	for _, want := range []string{
		"Fix one issue.",
		"## Agent Factory run contract",
		"Automation: `game/fixit`",
		"- Regression test added",
		"- Dependency upgrades",
		"- `test`: `go test ./...`",
		"must start with `af/fixit/`",
		"`.agent-factory/**`",
		ResultBlockMarker,
		`"prompt_sha256": "` + fixit.SourcePromptSHA256 + `"`,
		`"build_url": "<url or path>"`,
		`"playtest_video": "<url or path>"`,
	} {
		if !strings.Contains(fixit.RenderedPrompt, want) {
			t.Errorf("rendered prompt missing %q\n%s", want, fixit.RenderedPrompt)
		}
	}
}

func TestWarningsAndSpend(t *testing.T) {
	dir := writeFactory(t, contractFactoryYAML, map[string]string{"legacy": legacyAutomationYAML, "fixit": contractAutomationYAML}, nil)
	lf, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(lf.Warnings) != 2 {
		t.Fatalf("want 2 warnings for legacy (objective, verify), got %v", lf.Warnings)
	}
	for _, w := range lf.Warnings {
		if !strings.HasPrefix(w, "legacy:") {
			t.Errorf("unexpected warning %q", w)
		}
	}
	// legacy: 1 run/day; fixit: 2 per hour x 9 hours = 18 runs/day.
	if want := int64(19 * 100000); lf.WorstCaseDailyTokens != want {
		t.Fatalf("WorstCaseDailyTokens = %d, want %d", lf.WorstCaseDailyTokens, want)
	}
}

func TestMaxDailyTokensFailsClosed(t *testing.T) {
	f := contractFactoryYAML + "guardrails:\n  max_daily_tokens: 1000000\n"
	dir := writeFactory(t, f, map[string]string{"fixit": contractAutomationYAML}, nil)
	_, err := Load(dir, LoadOptions{})
	if err == nil || !strings.Contains(err.Error(), "max_daily_tokens") {
		t.Fatalf("expected max_daily_tokens error, got %v", err)
	}
}

func TestSharedPersistentEnvironmentWarns(t *testing.T) {
	persistEnv := contractEnvYAML + "  persist: true\n"
	a := strings.Replace(legacyAutomationYAML, "name: legacy", "name: other", 1)
	dir := writeFactory(t, contractFactoryYAML, map[string]string{"legacy": legacyAutomationYAML, "other": a}, map[string]string{"default": persistEnv})
	lf, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := false
	for _, w := range lf.Warnings {
		if strings.Contains(w, `environment "default" is persistent and shared by 2`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected shared persistent environment warning, got %v", lf.Warnings)
	}
}

func TestGuardrailsOverridesAndValidation(t *testing.T) {
	f := contractFactoryYAML + "guardrails:\n  branch_root: bots/\n  frozen_paths: []\n"
	dir := writeFactory(t, f, map[string]string{"fixit": contractAutomationYAML}, nil)
	lf, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(lf.FrozenPaths) != 0 {
		t.Fatalf("explicit empty frozen_paths should disable defaults, got %v", lf.FrozenPaths)
	}
	if got := findAutomation(t, lf, "fixit").BranchPrefix; got != "bots/fixit/" {
		t.Fatalf("branch prefix = %q", got)
	}

	cases := map[string]string{
		"bad branch root": contractFactoryYAML + "guardrails:\n  branch_root: \"no slash\"\n",
		"bad hidden step": contractFactoryYAML + "guardrails:\n  hidden_verify:\n    - name: Bad Name\n      run: true\n",
	}
	for name, fy := range cases {
		dir := writeFactory(t, fy, map[string]string{"fixit": contractAutomationYAML}, nil)
		if _, err := Load(dir, LoadOptions{}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	badAutos := map[string]string{
		"objective without done_when": strings.Replace(contractAutomationYAML, "  done_when:\n    - Regression test added\n    - Issue no longer reproduces\n", "", 1),
		"duplicate verify":            contractAutomationYAML + "  - name: test\n    run: echo again\n",
		"bad artifact key":            strings.Replace(contractAutomationYAML, "build_url", "Build-URL", 1),
		"bad cron hour":               strings.Replace(contractAutomationYAML, "9-17", "9-30", 1),
	}
	for name, ay := range badAutos {
		dir := writeFactory(t, contractFactoryYAML, map[string]string{"fixit": ay}, nil)
		if _, err := Load(dir, LoadOptions{}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestRunsPerDay(t *testing.T) {
	cases := map[string]int{
		"0 2 * * *":       1,
		"*/15 * * * *":    96,
		"0,30 9-17 * * *": 18,
		"5/20 */6 * * *":  12, // minutes 5,25,45 x hours 0,6,12,18
		"* * * * *":       1440,
		"0 0 1 * *":       1,
	}
	for expr, want := range cases {
		got, err := RunsPerDay(expr)
		if err != nil || got != want {
			t.Errorf("RunsPerDay(%q) = %d, %v; want %d", expr, got, err, want)
		}
	}
	for _, bad := range []string{"60 * * * *", "* 24 * * *", "*/0 * * * *", "a * * * *", "* * * *"} {
		if _, err := RunsPerDay(bad); err == nil {
			t.Errorf("RunsPerDay(%q) should fail", bad)
		}
	}
}

func TestCompileGlob(t *testing.T) {
	cases := []struct {
		glob, path string
		want       bool
	}{
		{".agent-factory/**", ".agent-factory/factory.yaml", true},
		{".agent-factory/**", ".agent-factory/automations/a.yaml", true},
		{".agent-factory/**", "src/.agent-factory/x", false},
		{"**/*_test.go", "a_test.go", true},
		{"**/*_test.go", "pkg/sub/a_test.go", true},
		{"**/*_test.go", "pkg/a.go", false},
		{"*.md", "README.md", true},
		{"*.md", "docs/README.md", false},
		{"./verify/**", "verify/run.sh", true},
		{"file?.txt", "file1.txt", true},
		{"a+b.txt", "a+b.txt", true},
	}
	for _, c := range cases {
		re, err := CompileGlob(c.glob)
		if err != nil {
			t.Fatalf("CompileGlob(%q): %v", c.glob, err)
		}
		if got := re.MatchString(c.path); got != c.want {
			t.Errorf("glob %q vs %q = %v, want %v", c.glob, c.path, got, c.want)
		}
	}
}

func TestBranchRootDisabled(t *testing.T) {
	f := contractFactoryYAML + "guardrails:\n  branch_root: \"\"\n"
	dir := writeFactory(t, f, map[string]string{"fixit": contractAutomationYAML}, nil)
	lf, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := findAutomation(t, lf, "fixit")
	if lf.BranchRoot != "" || a.BranchPrefix != "" {
		t.Fatalf("want prefixes disabled, got root=%q prefix=%q", lf.BranchRoot, a.BranchPrefix)
	}
	if strings.Contains(a.RenderedPrompt, "must start with") {
		t.Errorf("contract should not demand a branch prefix:\n%s", a.RenderedPrompt)
	}
	if !strings.Contains(a.RenderedPrompt, "repository's own conventions") || !strings.Contains(a.RenderedPrompt, ResultBlockMarker) {
		t.Errorf("contract should defer to repo conventions and still require the result block:\n%s", a.RenderedPrompt)
	}

	// Unset still means the default.
	dir = writeFactory(t, contractFactoryYAML, map[string]string{"fixit": contractAutomationYAML}, nil)
	lf, err = Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if lf.BranchRoot != DefaultBranchRoot {
		t.Fatalf("unset branch_root = %q, want %q", lf.BranchRoot, DefaultBranchRoot)
	}
}

func TestCompileGlobMatchesNewlinesInFileNames(t *testing.T) {
	for _, pattern := range []string{"verify/**", "**/smoke\n.sh", "verify/*"} {
		re, err := CompileGlob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if !re.MatchString("verify/smoke\n.sh") {
			t.Errorf("%q does not match a file name containing a newline", pattern)
		}
	}
}
