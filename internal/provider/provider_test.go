package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snackpackgames/agent-factory/internal/config"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func loadMultiProviderFactory(t *testing.T) *config.LoadedFactory {
	t.Helper()
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: studio
providers:
  triggers-us:
    type: gemini-triggers
    agent: antigravity-preview-09-2026
    model: gemini-3.5-flash-lite
  triggers-alt:
    type: gemini-triggers
    agent: antigravity-preview-09-2026
    model: gemini-3.8-flash
  triggers-eu:
    type: gemini-triggers
    agent: antigravity-preview-09-2026
    api_key_env: GEMINI_EU_API_KEY
    base_url: https://eu.example.invalid/v1beta
  interactions-main:
    type: gemini-interactions
    agent: antigravity-preview-09-2026
  interactions-heavy:
    type: gemini-interactions
    agent: antigravity-preview-09-2026
    model: gemini-4-hydrogen
defaults:
  provider: triggers-us
  time_zone: UTC
  model: gemini-3.8-flash
  max_total_tokens: 200000
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
`)
	writeTestFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`)
	writeTestFile(t, filepath.Join(dir, "automations/hybrid.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: hybrid
schedule: "0 2 * * *"
providers: [triggers-us, interactions-main]
prompt:
  inline: "Hybrid job"
`)
	writeTestFile(t, filepath.Join(dir, "automations/fanout-triggers.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: fanout-triggers
schedule: "0 3 * * *"
providers: [triggers-us, triggers-alt]
prompt:
  inline: "Trigger fanout"
`)
	writeTestFile(t, filepath.Join(dir, "automations/fanout-exec.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: fanout-exec
schedule: "0 4 * * *"
providers: [interactions-main, interactions-heavy]
runtime:
  execution_timeout_seconds: 1800
prompt:
  inline: "Exec fanout"
`)
	lf, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return lf
}

func findAuto(t *testing.T, lf *config.LoadedFactory, name string) config.ResolvedAutomation {
	t.Helper()
	for _, a := range lf.Automations {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("automation %q not found", name)
	return config.ResolvedAutomation{}
}

func TestSelectTriggerBackendsGroupingAndFiltering(t *testing.T) {
	lf := loadMultiProviderFactory(t)

	groups, err := SelectTriggerBackends(lf, "")
	if err != nil {
		t.Fatalf("SelectTriggerBackends: %v", err)
	}
	// triggers-alt + triggers-us share default backend; triggers-eu has its own backend.
	if len(groups) != 2 {
		t.Fatalf("got %d backend groups, want 2: %+v", len(groups), groups)
	}
	if strings.Join(groups[0].ProviderNames, ",") != "triggers-alt,triggers-us" {
		t.Errorf("group[0].ProviderNames = %v, want [triggers-alt triggers-us]", groups[0].ProviderNames)
	}
	if strings.Join(groups[1].ProviderNames, ",") != "triggers-eu" {
		t.Errorf("group[1].ProviderNames = %v, want [triggers-eu]", groups[1].ProviderNames)
	}

	// Filtering to triggers-us keeps AllProviderNames for orphan protection on the shared backend.
	filtered, err := SelectTriggerBackends(lf, "triggers-us")
	if err != nil {
		t.Fatalf("SelectTriggerBackends(triggers-us): %v", err)
	}
	if len(filtered) != 1 {
		t.Fatalf("got %d filtered groups, want 1", len(filtered))
	}
	if strings.Join(filtered[0].ProviderNames, ",") != "triggers-us" {
		t.Errorf("ProviderNames = %v, want [triggers-us]", filtered[0].ProviderNames)
	}
	if strings.Join(filtered[0].AllProviderNames, ",") != "triggers-alt,triggers-us" {
		t.Errorf("AllProviderNames = %v, want [triggers-alt triggers-us]", filtered[0].AllProviderNames)
	}

	// Filtering to a gemini-interactions provider fails with a helpful message.
	if _, err := SelectTriggerBackends(lf, "interactions-main"); err == nil || !strings.Contains(err.Error(), "does not use Gemini Triggers") {
		t.Fatalf("expected non-trigger error, got: %v", err)
	}
	// Filtering to an unknown provider fails.
	if _, err := SelectTriggerBackends(lf, "nope"); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("expected unknown provider error, got: %v", err)
	}
}

func TestSelectExecAndRunTargets(t *testing.T) {
	lf := loadMultiProviderFactory(t)

	// Hybrid automation auto-routes exec -> interactions-main, run -> triggers-us.
	hybrid := findAuto(t, lf, "hybrid")
	execTargets, err := SelectExecTargets(hybrid, "")
	if err != nil {
		t.Fatalf("SelectExecTargets(hybrid): %v", err)
	}
	if len(execTargets) != 1 || execTargets[0].ProviderName != "interactions-main" {
		t.Fatalf("execTargets = %+v, want [interactions-main]", execTargets)
	}

	runTargets, err := SelectRunTargets(hybrid, "")
	if err != nil {
		t.Fatalf("SelectRunTargets(hybrid): %v", err)
	}
	if len(runTargets) != 1 || runTargets[0].ProviderName != "triggers-us" {
		t.Fatalf("runTargets = %+v, want [triggers-us]", runTargets)
	}

	// Explicit --provider on exec can target triggers-us if bound.
	execExplicit, err := SelectExecTargets(hybrid, "triggers-us")
	if err != nil || len(execExplicit) != 1 || execExplicit[0].ProviderName != "triggers-us" {
		t.Fatalf("SelectExecTargets(hybrid, triggers-us) = %+v, %v", execExplicit, err)
	}

	// Explicit --provider not bound to automation fails.
	if _, err := SelectExecTargets(hybrid, "triggers-eu"); err == nil || !strings.Contains(err.Error(), "not associated") {
		t.Fatalf("expected unbound provider error, got: %v", err)
	}

	// Multi-interactions fan-out runs all interactions bindings.
	fanExec := findAuto(t, lf, "fanout-exec")
	allExec, err := SelectExecTargets(fanExec, "")
	if err != nil {
		t.Fatalf("SelectExecTargets(fanout-exec): %v", err)
	}
	if len(allExec) != 2 || allExec[0].ProviderName != "interactions-main" || allExec[1].ProviderName != "interactions-heavy" {
		t.Fatalf("allExec = %+v", allExec)
	}
	if _, err := SelectRunTargets(fanExec, ""); err == nil || !strings.Contains(err.Error(), "no trigger-capable provider") {
		t.Fatalf("expected no trigger-capable provider error, got: %v", err)
	}

	// Multi-triggers fan-out returns both trigger bindings with disambiguated DisplayNames.
	fanTrig := findAuto(t, lf, "fanout-triggers")
	allRun, err := SelectRunTargets(fanTrig, "")
	if err != nil {
		t.Fatalf("SelectRunTargets(fanout-triggers): %v", err)
	}
	if len(allRun) != 2 || allRun[0].DisplayName != "studio/fanout-triggers@triggers-us" || allRun[1].DisplayName != "studio/fanout-triggers@triggers-alt" {
		t.Fatalf("allRun = %+v", allRun)
	}
}

func TestNewGeminiClientCustomEnvAndBaseURL(t *testing.T) {
	t.Setenv("CUSTOM_GEMINI_KEY", "secret-123")
	cfg := config.ProviderConfig{
		Type:      config.ProviderTypeGeminiInteractions,
		Agent:     "antigravity-preview-09-2026",
		APIKeyEnv: "CUSTOM_GEMINI_KEY",
		BaseURL:   "https://custom.api.local/v1beta/",
	}
	c, err := NewGeminiClient("custom", cfg)
	if err != nil {
		t.Fatalf("NewGeminiClient: %v", err)
	}
	if c.APIKey != "secret-123" {
		t.Errorf("APIKey = %q, want secret-123", c.APIKey)
	}
	if c.BaseURL != "https://custom.api.local/v1beta" {
		t.Errorf("BaseURL = %q", c.BaseURL)
	}

	// Missing custom env var reports provider name and env var.
	cfg.APIKeyEnv = "UNSET_CUSTOM_KEY_FOR_TEST"
	_, err = NewGeminiClient("custom", cfg)
	if err == nil || !strings.Contains(err.Error(), "UNSET_CUSTOM_KEY_FOR_TEST") || !strings.Contains(err.Error(), "custom") {
		t.Fatalf("expected missing env var error, got: %v", err)
	}
}

func TestSelectEnvProvider(t *testing.T) {
	lf := loadMultiProviderFactory(t)

	// Explicit --provider always wins.
	np, err := SelectEnvProvider(lf, "default", "interactions-heavy")
	if err != nil || np.Name != "interactions-heavy" {
		t.Fatalf("SelectEnvProvider explicit = %+v, %v", np, err)
	}
	// Multiple interactions providers bound to default env, falls back to defaults.provider (triggers-us).
	np, err = SelectEnvProvider(lf, "default", "")
	if err != nil || np.Name != "triggers-us" {
		t.Fatalf("SelectEnvProvider default fallback = %+v, %v", np, err)
	}
}
