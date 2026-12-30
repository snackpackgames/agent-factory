package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// loadStandardsFactory loads a factory with an action and a schedule provider.
func loadStandardsFactory(t *testing.T, factoryExtra, provider, autoExtra string) (*LoadedFactory, error) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"factory.yaml": `apiVersion: agent-factory/v1
kind: Factory
metadata: {name: demo, default_branch: trunk}
providers:
  action: {type: claude-code-action, model: m1}
  schedule: {type: claude-code-schedule}
` + factoryExtra,
		"automations/a.yaml": `apiVersion: agent-factory/v1
kind: Automation
metadata: {name: a}
schedule: "0 1 * * *"
prompt: {inline: Do it.}
provider: ` + provider + "\n" + autoExtra,
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Load(dir, LoadOptions{})
}

func TestStandardsAreOptIn(t *testing.T) {
	lf, err := loadStandardsFactory(t, "", "action", "")
	if err != nil {
		t.Fatal(err)
	}
	a := lf.Automations[0]
	if lf.Standards != nil || a.HasContract || a.RenderedPrompt != "Do it." || len(a.Permissions.Deny) != 0 {
		t.Errorf("factory without standards changed: %+v", a)
	}
	if got := a.Providers[0].ClaudeArgs; got != "--model m1" {
		t.Errorf("ClaudeArgs = %q", got)
	}
}

func TestStandardsDefaultsReachEveryPrompt(t *testing.T) {
	lf, err := loadStandardsFactory(t, "standards: {}\n", "schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	if s := lf.Standards; s.MaxInstructionLines != DefaultMaxInstructionLines || s.Duplicates.Threshold != DefaultDuplicateThreshold || s.Duplicates.MinTokens != DefaultDuplicateMinTokens {
		t.Errorf("defaults not applied: %+v", s)
	}
	prompt := lf.Automations[0].RenderedPrompt
	for _, want := range []string{"## Engineering standards", "agent-factory search", "at least 85% similar", "--base origin/trunk"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
	if lf.Automations[0].HasContract || strings.Contains(prompt, ResultBlockMarker) {
		t.Error("standards must not force a run contract on an automation that declares none")
	}
	if !MatchAny(lf.FrozenPaths, ".claude/settings.local.json") {
		t.Errorf("Claude settings are not frozen: %v", lf.FrozenPaths)
	}
}

func TestStandardsRulesAreRenderedWithTheirCheck(t *testing.T) {
	lf, err := loadStandardsFactory(t, "standards:\n  rules:\n    - {name: fmt, rule: Code is formatted., run: make fmt}\n", "schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "- `fmt`: Code is formatted. Check: `make fmt`"; !strings.Contains(lf.Automations[0].RenderedPrompt, want) {
		t.Errorf("prompt is missing %q", want)
	}
}

func TestPermissionsMergeIntoClaudeArgs(t *testing.T) {
	lf, err := loadStandardsFactory(t,
		"standards: {}\ndefaults:\n  permissions: {allow: [Read], deny: [WebFetch]}\n", "action",
		"permissions: {allow: [\"Bash(go test:*)\", Edit], deny: [WebFetch, WebSearch]}\n")
	if err != nil {
		t.Fatal(err)
	}
	args := lf.Automations[0].Providers[0].ClaudeArgs
	if want := `--model m1 --allowedTools "Bash(go test:*),Edit" --disallowedTools "WebFetch,WebSearch,Bash(gh pr merge:*)`; !strings.HasPrefix(args, want) {
		t.Errorf("ClaudeArgs = %q\nwant prefix %q", args, want)
	}
}

func TestStandardsFailClosed(t *testing.T) {
	allow := func(rule string) string { return "permissions: {allow: ['" + rule + "']}\n" }
	cases := []struct{ name, factory, provider, auto, want string }{
		{"null standards", "standards:\n", "schedule", "", "standards is empty"},
		{"rule without check", "standards:\n  rules: [{name: x, rule: Be nice.}]\n", "schedule", "", "run is required"},
		{"check without rule", "standards:\n  rules: [{name: x, run: 'true'}]\n", "schedule", "", "rule is required"},
		{"negative budget", "standards: {max_instruction_lines: -1}\n", "schedule", "", "max_instruction_lines"},
		{"threshold above one", "standards: {duplicates: {threshold: 1.5}}\n", "schedule", "", "threshold"},
		{"negative tokens", "standards: {duplicates: {min_tokens: -1}}\n", "schedule", "", "min_tokens"},
		{"empty glob", "standards: {instruction_files: ['']}\n", "schedule", "", "instruction_files"},
		{"boundary without imports", "standards: {boundaries: [{paths: [a/**]}]}\n", "schedule", "", "needs paths and deny_imports"},
		{"boundary without paths", "standards: {boundaries: [{deny_imports: [a/**]}]}\n", "schedule", "", "needs paths and deny_imports"},
		{"negative attempts", "standards: {max_attempts: -1}\n", "schedule", "", "max_attempts"},
		{"action without allow", "standards: {}\n", "action", "", "require permissions.allow"},
		{"unenforceable allow", "", "schedule", allow("Read"), "only enforced for"},
		{"bare Bash", "", "action", allow("Bash"), "too broad"},
		{"Bash star", "", "action", allow("Bash(*)"), "too broad"},
		{"Bash colon star", "", "action", allow("Bash(:*)"), "too broad"},
		{"shell interpreter", "", "action", allow("Bash(bash:*)"), "too broad"},
		{"all MCP", "", "action", allow("mcp__*"), "too broad"},
		{"flag injection", "", "action", allow(`Read" --dangerously-skip-permissions "`), "not a valid rule"},
		{"command substitution", "", "action", allow("Bash(echo $HOME)"), "not a valid rule"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := loadStandardsFactory(t, c.factory, c.provider, c.auto)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
	if _, err := loadStandardsFactory(t, "", "action", allow("mcp__github__*")); err != nil {
		t.Errorf("one server's MCP tools should be allowed: %v", err)
	}
}

func TestFrozenPathsBlockEditsForToolFlagProviders(t *testing.T) {
	extra := "standards: {}\ndefaults:\n  permissions: {allow: [Read]}\n"
	lf, err := loadStandardsFactory(t, extra, "action", "")
	if err != nil {
		t.Fatal(err)
	}
	if args := lf.Automations[0].Providers[0].ClaudeArgs; !strings.Contains(args, "Edit(./.github/workflows/**)") || !strings.Contains(args, "Edit(./.claude/settings*.json)") {
		t.Errorf("frozen paths are editable: %s", args)
	}
	lf, err = loadStandardsFactory(t, extra, "schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	if deny := strings.Join(lf.Automations[0].Permissions.Deny, " "); strings.Contains(deny, "Edit(") {
		t.Errorf("shared settings should not be asked to block edits: %s", deny)
	}
}

func TestStandardsPromptStatesBoundariesAndCap(t *testing.T) {
	lf, err := loadStandardsFactory(t, "standards:\n  max_attempts: 4\n  boundaries:\n    - {paths: [domain/**], deny_imports: [infra/**], reason: Point inward.}\n", "schedule", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Stop after 4 failed attempts", "`domain/**` must not import `infra/**`. Point inward."} {
		if !strings.Contains(lf.Automations[0].RenderedPrompt, want) {
			t.Errorf("prompt is missing %q", want)
		}
	}
}

func TestLintStandardsNetwork(t *testing.T) {
	envWith := func(n *NetworkConfig) *LoadedFactory {
		return &LoadedFactory{Standards: &StandardsConfig{}, Automations: []ResolvedAutomation{
			{EnvironmentName: "e", Environment: Environment{Sandbox: SandboxConfig{Network: n}}},
			{EnvironmentName: "e", Environment: Environment{Sandbox: SandboxConfig{Network: n}}},
		}}
	}
	if w := lintStandards(envWith(nil)); len(w) != 1 || !strings.Contains(w[0], "no network.allowlist") {
		t.Errorf("missing allowlist: %v", w)
	}
	if w := lintStandards(envWith(&NetworkConfig{Allowlist: []AllowlistRule{{Domain: "*"}}})); len(w) != 1 || !strings.Contains(w[0], "every domain") {
		t.Errorf("wildcard: %v", w)
	}
	if w := lintStandards(envWith(&NetworkConfig{Allowlist: []AllowlistRule{{Domain: "github.com"}}})); len(w) != 0 {
		t.Errorf("explicit allowlist: %v", w)
	}
}
