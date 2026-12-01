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

