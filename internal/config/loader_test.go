package config

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLoadValidFactoryWithRemoteTemplate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prompts/implement.md" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("Run routine for {{PROJECT_NAME}} on {{REPO}}"))
	}))
	defer srv.Close()

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: ansible
  repo: snackpackgames/ansible
  default_branch: main
provider:
  type: gemini-triggers
  agent: antigravity-preview-09-2026
defaults:
  time_zone: America/Los_Angeles
  model: gemini-3.8-flash
  max_total_tokens: 500000
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
templates:
  home: `+srv.URL+`
credentials:
  - id: github-ansible-pat
    type: bearer_token
`)

	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
  sources:
    - type: repository
      source: https://github.com/snackpackgames/ansible
      target: /workspace/repo
  network:
    allowlist:
      - domain: api.github.com
        credential: github-ansible-pat
      - domain: "*"
`)

	writeFile(t, filepath.Join(dir, "automations/implement.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: implement
  description: Nightly implementation
enabled: true
schedule: "0 2 * * *"
prompt:
  template: home://prompts/implement.md
  vars:
    PROJECT_NAME: Ansible
    REPO: snackpackgames/ansible
`)

	loaded, err := Load(dir, LoadOptions{HTTPClient: srv.Client()})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(loaded.Automations) != 1 {
		t.Fatalf("expected 1 automation, got %d", len(loaded.Automations))
	}
	a := loaded.Automations[0]
	if a.DisplayName != "ansible/implement" {
		t.Errorf("DisplayName = %q, want ansible/implement", a.DisplayName)
	}
	if a.RenderedPrompt != "Run routine for Ansible on snackpackgames/ansible" {
		t.Errorf("RenderedPrompt = %q", a.RenderedPrompt)
	}
	if a.MaxTotalTokens != 500000 {
		t.Errorf("MaxTotalTokens = %d, want 500000", a.MaxTotalTokens)
	}
}

func TestLoadRejectsMissingBudgetCap(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
  repo: owner/demo
  default_branch: main
provider:
  type: gemini-triggers
  agent: antigravity-preview-09-2026
defaults:
  time_zone: UTC
  model: gemini-3.8-flash
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	writeFile(t, filepath.Join(dir, "automations/a.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: nightly
schedule: "0 2 * * *"
prompt:
  inline: "Check issues"
`)

	_, err := Load(dir, LoadOptions{})
	if err == nil || !strings.Contains(err.Error(), "max_total_tokens") {
		t.Fatalf("expected max_total_tokens error, got: %v", err)
	}
}

func TestLoadRejectsUndeclaredCredential(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
  repo: owner/demo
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
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
  network:
    allowlist:
      - domain: api.github.com
        credential: missing-cred
`)

	_, err := Load(dir, LoadOptions{})
	if err == nil || !strings.Contains(err.Error(), "undeclared credential") {
		t.Fatalf("expected undeclared credential error, got: %v", err)
	}
}

func TestLoadRejectsMissingTemplatePlaceholder(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
  repo: owner/demo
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
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	writeFile(t, filepath.Join(dir, "automations/a.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: nightly
schedule: "0 2 * * *"
prompt:
  inline: "Hello {{MISSING_VAR}}"
`)

	_, err := Load(dir, LoadOptions{})
	if err == nil || !strings.Contains(err.Error(), "MISSING_VAR") {
		t.Fatalf("expected missing placeholder error, got: %v", err)
	}
}

func TestLoadRejectsTimeoutOver600(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
  repo: owner/demo
  default_branch: main
provider:
  type: gemini-triggers
  agent: antigravity-preview-09-2026
defaults:
  time_zone: UTC
  model: gemini-3.8-flash
  max_total_tokens: 100000
  execution_timeout_seconds: 1200
  max_consecutive_failures: 3
  environment: default
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	writeFile(t, filepath.Join(dir, "automations/a.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: nightly
schedule: "0 2 * * *"
prompt:
  inline: "Check issues"
`)

	_, err := Load(dir, LoadOptions{})
	if err == nil || !strings.Contains(err.Error(), "between 1 and 600") {
		t.Fatalf("expected 600s timeout cap error, got: %v", err)
	}
}

func TestLoadGeminiInteractionsAllowsLongTimeout(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
  repo: owner/demo
  default_branch: master
provider:
  type: gemini-interactions
  agent: antigravity-preview-09-2026
defaults:
  time_zone: America/Los_Angeles
  model: gemini-3.8-flash
  max_total_tokens: 500000
  execution_timeout_seconds: 1800
  max_consecutive_failures: 3
  environment: default
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	writeFile(t, filepath.Join(dir, "automations/a.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: nightly
schedule: "0 2 * * *"
prompt:
  inline: "Check issues"
`)

	loaded, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("expected gemini-interactions 1800s timeout to succeed, got: %v", err)
	}
	if loaded.Automations[0].ExecutionTimeoutSeconds != 1800 {
		t.Errorf("timeout = %d, want 1800", loaded.Automations[0].ExecutionTimeoutSeconds)
	}
}

func TestLoadPersistentEnvAndCumulativeTokenCap(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
  repo: owner/demo
  default_branch: master
provider:
  type: gemini-interactions
  agent: antigravity-preview-09-2026
defaults:
  time_zone: America/Los_Angeles
  model: gemini-3.5-flash-lite
  max_total_tokens: 400000
  max_cumulative_tokens: 2000000
  execution_timeout_seconds: 1800
  max_consecutive_failures: 3
  environment: default
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
  persist: true
  bootstrap_model: gemini-3.5-flash-lite
  bootstrap: "Install rustup and go."
`)
	writeFile(t, filepath.Join(dir, "automations/a.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: default-cap
schedule: "17 9 * * *"
prompt:
  inline: "Check issues"
`)
	writeFile(t, filepath.Join(dir, "automations/b.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: override-cap
schedule: "17 10 * * *"
runtime:
  max_cumulative_tokens: 3000000
prompt:
  inline: "Implement issue"
`)

	loaded, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	env := loaded.Environments["default"]
	if !env.Sandbox.Persist || env.Sandbox.Bootstrap == "" || env.Sandbox.BootstrapModel != "gemini-3.5-flash-lite" {
		t.Fatalf("unexpected sandbox config: %+v", env.Sandbox)
	}
	if loaded.Automations[0].MaxCumulativeTokens != 2000000 {
		t.Errorf("default MaxCumulativeTokens = %d, want 2000000", loaded.Automations[0].MaxCumulativeTokens)
	}
	if loaded.Automations[1].MaxCumulativeTokens != 3000000 {
		t.Errorf("override MaxCumulativeTokens = %d, want 3000000", loaded.Automations[1].MaxCumulativeTokens)
	}
}

func TestLoadMultipleNamedProvidersAndFanOut(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: studio
  repo: owner/studio
  default_branch: main
providers:
  triggers-fast:
    type: gemini-triggers
    agent: antigravity-fast
    model: gemini-3.5-flash-lite
  triggers-deep:
    type: gemini-triggers
    agent: antigravity-deep
    model: gemini-4-hydrogen
    api_key_env: GEMINI_DEEP_API_KEY
    base_url: https://deep.example.invalid/v1beta
  interactions:
    type: gemini-interactions
    agent: antigravity-exec
defaults:
  provider: triggers-fast
  time_zone: UTC
  model: gemini-3.8-flash
  max_total_tokens: 100000
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
`)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	// Inherits defaults.provider (triggers-fast) and provider-level model default (gemini-3.5-flash-lite).
	writeFile(t, filepath.Join(dir, "automations/defaulted.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: defaulted
schedule: "0 1 * * *"
prompt:
  inline: "Triage issues"
`)
	// Targets interactions only, so 1800s timeout is permitted even though triggers providers exist.
	writeFile(t, filepath.Join(dir, "automations/long-exec.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: long-exec
provider: interactions
schedule: "0 2 * * *"
runtime:
  execution_timeout_seconds: 1800
prompt:
  inline: "Long job"
`)
	// Fans out to two trigger providers with distinct provider-level models + contract.
	writeFile(t, filepath.Join(dir, "automations/fanout.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: fanout
providers: [triggers-fast, triggers-deep]
schedule: "0 3 * * *"
prompt:
  inline: "Fix bug"
objective:
  goal: Fix bug
  done_when:
    - Fixed
verify:
  - name: test
    run: go test ./...
`)
	// Fans out to one triggers provider and one interactions provider -> no @provider suffix needed on trigger DisplayName.
	writeFile(t, filepath.Join(dir, "automations/hybrid.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: hybrid
providers: [triggers-fast, interactions]
schedule: "0 4 * * *"
runtime:
  model: gemini-3.8-flash
prompt:
  inline: "Hybrid job"
`)

	loaded, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(loaded.Providers) != 3 {
		t.Fatalf("expected 3 providers, got %d", len(loaded.Providers))
	}

	byName := map[string]ResolvedAutomation{}
	for _, a := range loaded.Automations {
		byName[a.Name] = a
	}

	def := byName["defaulted"]
	if def.ProviderName != "triggers-fast" || def.Model != "gemini-3.5-flash-lite" || def.Agent != "antigravity-fast" {
		t.Errorf("defaulted resolved unexpectedly: provider=%q model=%q agent=%q", def.ProviderName, def.Model, def.Agent)
	}
	if def.Providers[0].DisplayName != "studio/defaulted" {
		t.Errorf("defaulted DisplayName = %q, want studio/defaulted", def.Providers[0].DisplayName)
	}

	longExec := byName["long-exec"]
	if longExec.ProviderName != "interactions" || longExec.ExecutionTimeoutSeconds != 1800 || longExec.Model != "gemini-3.8-flash" {
		t.Errorf("long-exec resolved unexpectedly: %+v", longExec)
	}

	fanout := byName["fanout"]
	if len(fanout.Providers) != 2 {
		t.Fatalf("fanout bindings = %d, want 2", len(fanout.Providers))
	}
	if fanout.Providers[0].DisplayName != "studio/fanout@triggers-fast" || fanout.Providers[0].Model != "gemini-3.5-flash-lite" {
		t.Errorf("fanout[0] = %+v", fanout.Providers[0])
	}
	if fanout.Providers[1].DisplayName != "studio/fanout@triggers-deep" || fanout.Providers[1].Model != "gemini-4-hydrogen" {
		t.Errorf("fanout[1] = %+v", fanout.Providers[1])
	}
	if !strings.Contains(fanout.Providers[0].RenderedPrompt, `"model": "gemini-3.5-flash-lite"`) {
		t.Errorf("fanout[0] contract missing provider model")
	}
	if !strings.Contains(fanout.Providers[1].RenderedPrompt, `"model": "gemini-4-hydrogen"`) {
		t.Errorf("fanout[1] contract missing provider model")
	}

	hybrid := byName["hybrid"]
	if len(hybrid.Providers) != 2 {
		t.Fatalf("hybrid bindings = %d, want 2", len(hybrid.Providers))
	}
	// Only 1 trigger-type provider on hybrid, so trigger DisplayName keeps studio/hybrid.
	if hybrid.Providers[0].DisplayName != "studio/hybrid" {
		t.Errorf("hybrid[0].DisplayName = %q, want studio/hybrid", hybrid.Providers[0].DisplayName)
	}
	// Explicit runtime.model overrides provider-level default model.
	if hybrid.Providers[0].Model != "gemini-3.8-flash" || hybrid.Providers[1].Model != "gemini-3.8-flash" {
		t.Errorf("hybrid runtime.model override failed: %+v", hybrid.Providers)
	}

	// Worst-case daily spend: defaulted(1) + long-exec(1) + fanout(2) + hybrid(1 trigger, interactions not double-counted) = 5 * 100k = 500k.
	if loaded.WorstCaseDailyTokens != 500000 {
		t.Errorf("WorstCaseDailyTokens = %d, want 500000", loaded.WorstCaseDailyTokens)
	}
}

func TestLoadClaudeCodeOnlyFactoryWithoutEnvironmentsOrGeminiBudget(t *testing.T) {
	dir := t.TempDir()
	// Mirror fiber: no environments/ dir, no agent, no Gemini token/timeout caps.
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: fiber
  repo: snackpackgames/fiber
  default_branch: main
providers:
  claude-schedule:
    type: claude-code-schedule
    render_dir: documentation/agents
  claude-action:
    type: claude-code-action
    model: claude-sonnet-4-6
defaults:
  provider: claude-schedule
`)
	writeFile(t, filepath.Join(dir, "automations/issue-pickup.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: issue-pickup
schedule: "12 2,8 * * *"
prompt:
  inline: "Pick up one issue."
objective:
  goal: Resolve one issue.
  done_when:
    - Tests pass
verify:
  - name: test
    run: go test ./...
`)
	writeFile(t, filepath.Join(dir, "automations/pr-triage.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: pr-triage
provider: claude-action
schedule: "30 2,17 * * *"
prompt:
  inline: "Triage open PRs."
`)

	loaded, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load claude-only factory failed: %v", err)
	}
	if len(loaded.Environments) != 0 {
		t.Errorf("expected 0 environments, got %d", len(loaded.Environments))
	}
	if loaded.Providers["claude-schedule"].RenderDir != "documentation/agents" {
		t.Errorf("RenderDir = %q, want documentation/agents", loaded.Providers["claude-schedule"].RenderDir)
	}
	if loaded.WorstCaseDailyTokens != 0 {
		t.Errorf("WorstCaseDailyTokens = %d, want 0 for claude-only factory", loaded.WorstCaseDailyTokens)
	}

	byName := map[string]ResolvedAutomation{}
	for _, a := range loaded.Automations {
		byName[a.Name] = a
	}

	pickup := byName["issue-pickup"]
	if pickup.ProviderName != "claude-schedule" || pickup.Model != "" || pickup.TimeZone != "UTC" {
		t.Errorf("issue-pickup = provider:%q model:%q tz:%q", pickup.ProviderName, pickup.Model, pickup.TimeZone)
	}
	if !strings.Contains(pickup.RenderedPrompt, `"model": "<model used>"`) {
		t.Errorf("unpinned claude-schedule contract should use placeholder model:\n%s", pickup.RenderedPrompt)
	}

	triage := byName["pr-triage"]
	if triage.ProviderName != "claude-action" || triage.Model != "claude-sonnet-4-6" {
		t.Errorf("pr-triage = provider:%q model:%q", triage.ProviderName, triage.Model)
	}
}

func TestLoadMultiProviderValidationErrors(t *testing.T) {
	baseEnv := `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`
	baseAuto := `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: job
schedule: "0 2 * * *"
prompt:
  inline: "Run"
`
	cases := []struct {
		name        string
		factoryYAML string
		autoYAML    string
		wantErr     string
	}{
		{
			name: "both provider and providers",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
provider: { type: gemini-triggers, agent: a }
providers:
  p1: { type: gemini-triggers, agent: a }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "cannot specify both provider and providers",
		},
		{
			name: "provider alongside empty providers map",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
provider: { type: gemini-triggers, agent: a }
providers: {}
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "cannot specify both provider and providers",
		},
		{
			name: "claude provider rejects gemini-only agent",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  cs: { type: claude-code-schedule, agent: antigravity }
`,
			autoYAML: baseAuto,
			wantErr:  "agent is not supported",
		},
		{
			name: "claude provider rejects api_key_env",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  ca: { type: claude-code-action, api_key_env: ANTHROPIC_API_KEY }
`,
			autoYAML: baseAuto,
			wantErr:  "api_key_env is not supported",
		},
		{
			name: "claude-code-action rejects render_dir",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  ca: { type: claude-code-action, render_dir: docs/agents }
`,
			autoYAML: baseAuto,
			wantErr:  "render_dir is not supported",
		},
		{
			name: "gemini-triggers rejects render_dir",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  gt: { type: gemini-triggers, agent: ag, render_dir: docs/agents }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "render_dir is not supported",
		},
		{
			name: "render_dir rejects absolute path",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  cs: { type: claude-code-schedule, render_dir: /etc/prompts }
`,
			autoYAML: baseAuto,
			wantErr:  "repo-relative path",
		},
		{
			name: "render_dir rejects parent traversal",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  cs: { type: claude-code-schedule, render_dir: ../escape }
`,
			autoYAML: baseAuto,
			wantErr:  "within the repository root",
		},
		{
			name: "neither provider nor providers",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "provider or providers is required",
		},
		{
			name: "unknown defaults.provider",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: a }
defaults: { provider: missing, time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  `defaults.provider "missing" not found`,
		},
		{
			name: "multiple providers without default and automation omits provider",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: a }
  p2: { type: gemini-interactions, agent: a }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "provider is required",
		},
		{
			name: "automation sets both provider and providers",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: a }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto + "provider: p1\nproviders: [p1]\n",
			wantErr:  "cannot specify both provider and providers",
		},
		{
			name: "automation duplicate in providers",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: a }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto + "providers: [p1, p1]\n",
			wantErr:  `duplicate provider "p1"`,
		},
		{
			name: "timeout exceeds triggers cap on hybrid fanout",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  trig: { type: gemini-triggers, agent: a }
  inter: { type: gemini-interactions, agent: a }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 1200, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto + "providers: [trig, inter]\n",
			wantErr:  "between 1 and 600",
		},
		{
			name: "invalid api_key_env",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: a, api_key_env: "BAD-ENV" }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "api_key_env",
		},
		{
			name: "invalid base_url",
			factoryYAML: `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: a, base_url: "ftp://bad" }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`,
			autoYAML: baseAuto,
			wantErr:  "base_url",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "factory.yaml"), tc.factoryYAML)
			writeFile(t, filepath.Join(dir, "environments/default.yaml"), baseEnv)
			writeFile(t, filepath.Join(dir, "automations/job.yaml"), tc.autoYAML)
			_, err := Load(dir, LoadOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got: %v", tc.wantErr, err)
			}
		})
	}
}
