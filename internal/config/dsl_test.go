package config

import (
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockHTTPClient(routes map[string]string) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body, ok := routes[req.URL.String()]
			if !ok {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("not found")),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}
}

func TestDSLStrictUnknownFieldsRejected(t *testing.T) {
	validFactory := `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: demo
providers:
  p1:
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
	validEnv := `
apiVersion: agent-factory/v1
kind: Environment
metadata:
  name: default
sandbox:
  type: remote
`
	validAuto := `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: nightly
schedule: "0 2 * * *"
prompt:
  inline: "Check"
`
	cases := []struct {
		name    string
		factory string
		env     string
		auto    string
	}{
		{name: "unknown factory key", factory: validFactory + "bogus_key: true\n", env: validEnv, auto: validAuto},
		{name: "unknown env key", factory: validFactory, env: validEnv + "extra_field: 1\n", auto: validAuto},
		{name: "unknown automation key", factory: validFactory, env: validEnv, auto: validAuto + "not_a_field: x\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "factory.yaml"), tc.factory)
			writeFile(t, filepath.Join(dir, "environments/default.yaml"), tc.env)
			writeFile(t, filepath.Join(dir, "automations/nightly.yaml"), tc.auto)
			if _, err := Load(dir, LoadOptions{}); err == nil {
				t.Fatalf("expected strict YAML unknown field error")
			}
		})
	}
}

func TestDSLHeadersAndKindValidation(t *testing.T) {
	baseEnv := "apiVersion: agent-factory/v1\nkind: Environment\nmetadata:\n  name: default\nsandbox:\n  type: remote\n"
	baseAuto := "apiVersion: agent-factory/v1\nkind: Automation\nmetadata:\n  name: job\nschedule: \"0 2 * * *\"\nprompt:\n  inline: hi\n"
	baseFactory := `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: ag }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`
	cases := []struct {
		name, f, e, a, want string
	}{
		{"factory bad apiVersion", strings.Replace(baseFactory, "agent-factory/v1", "agent-factory/v99", 1), baseEnv, baseAuto, "unsupported apiVersion"},
		{"factory bad kind", strings.Replace(baseFactory, "kind: Factory", "kind: Other", 1), baseEnv, baseAuto, "unexpected kind"},
		{"factory bad name", strings.Replace(baseFactory, "name: demo", "name: Bad_Name", 1), baseEnv, baseAuto, "metadata.name"},
		{"factory credential missing id", baseFactory + "credentials:\n  - type: bearer_token\n", baseEnv, baseAuto, "credential entry missing id"},
		{"env bad apiVersion", baseFactory, strings.Replace(baseEnv, "agent-factory/v1", "v0", 1), baseAuto, "unsupported apiVersion"},
		{"env bad kind", baseFactory, strings.Replace(baseEnv, "kind: Environment", "kind: Factory", 1), baseAuto, "unexpected kind"},
		{"env bad name", baseFactory, strings.Replace(baseEnv, "name: default", "name: BAD", 1), baseAuto, "metadata.name"},
		{"env missing sandbox.type", baseFactory, "apiVersion: agent-factory/v1\nkind: Environment\nmetadata:\n  name: default\nsandbox: {}\n", baseAuto, "sandbox.type is required"},
		{"auto bad apiVersion", baseFactory, baseEnv, strings.Replace(baseAuto, "agent-factory/v1", "v2", 1), "unsupported apiVersion"},
		{"auto bad kind", baseFactory, baseEnv, strings.Replace(baseAuto, "kind: Automation", "kind: Job", 1), "unexpected kind"},
		{"auto bad name", baseFactory, baseEnv, strings.Replace(baseAuto, "name: job", "name: _bad", 1), "metadata.name"},
		{"auto bad timezone", baseFactory, baseEnv, baseAuto + "time_zone: Mars/Olympus\n", "invalid IANA time_zone"},
		{"auto missing env", baseFactory, baseEnv, baseAuto + "environment: ghost\n", `environment "ghost" not found`},
		{"auto negative cumulative tokens", baseFactory, baseEnv, baseAuto + "runtime:\n  max_cumulative_tokens: -1\n", "max_cumulative_tokens"},
		{"auto zero failures", strings.Replace(baseFactory, "max_consecutive_failures: 1", "max_consecutive_failures: 0", 1), baseEnv, baseAuto, "max_consecutive_failures"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "factory.yaml"), tc.f)
			writeFile(t, filepath.Join(dir, "environments/default.yaml"), tc.e)
			writeFile(t, filepath.Join(dir, "automations/job.yaml"), tc.a)
			_, err := Load(dir, LoadOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got: %v", tc.want, err)
			}
		})
	}
}

func TestDSLPromptSourcesAndTemplateResolution(t *testing.T) {
	dir := t.TempDir()
	overrideDir := t.TempDir()
	absPromptFile := filepath.Join(t.TempDir(), "abs-prompt.md")
	writeFile(t, absPromptFile, "Absolute prompt for {{TARGET}}")
	writeFile(t, filepath.Join(overrideDir, "over.md"), "Overridden {{X}}")
	writeFile(t, filepath.Join(dir, "local-tpls/rel.md"), "Local template {{X}}")
	writeFile(t, filepath.Join(dir, "automations/sibling.md"), "Sibling file {{X}}")
	writeFile(t, filepath.Join(dir, "shared.md"), "Factory root file {{X}}")

	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: tpl-demo
providers:
  cs:
    type: claude-code-schedule
templates:
  local: ./local-tpls
  remote: https://templates.example.invalid/base
  overridden: https://should-not-be-fetched.invalid
`)
	writeFile(t, filepath.Join(dir, "automations/a-sibling.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: a-sibling }
schedule: "0 1 * * *"
prompt:
  file: sibling.md
  vars: { X: "1" }
`)
	writeFile(t, filepath.Join(dir, "automations/b-root.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: b-root }
schedule: "0 2 * * *"
prompt:
  file: shared.md
  vars: { X: "2" }
`)
	writeFile(t, filepath.Join(dir, "automations/c-abs.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: c-abs }
schedule: "0 3 * * *"
prompt:
  file: "`+filepath.ToSlash(absPromptFile)+`"
  vars: { TARGET: "abs" }
`)
	writeFile(t, filepath.Join(dir, "automations/d-local-scheme.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: d-local-scheme }
schedule: "0 4 * * *"
prompt:
  template: local://rel.md
  vars: { X: "4" }
`)
	writeFile(t, filepath.Join(dir, "automations/e-override.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: e-override }
schedule: "0 5 * * *"
prompt:
  template: overridden://over.md
  vars: { X: "5" }
`)
	writeFile(t, filepath.Join(dir, "automations/f-remote-scheme.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: f-remote-scheme }
schedule: "0 6 * * *"
prompt:
  template: remote://p/item.md
  vars: { X: "6" }
`)
	writeFile(t, filepath.Join(dir, "automations/g-direct-url.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: g-direct-url }
schedule: "0 7 * * *"
prompt:
  template: https://direct.example.invalid/p.md
  vars: { X: "7" }
`)
	writeFile(t, filepath.Join(dir, "automations/h-plain-template.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: h-plain-template }
schedule: "0 8 * * *"
prompt:
  template: shared.md
  vars: { X: "8" }
`)

	client := mockHTTPClient(map[string]string{
		"https://templates.example.invalid/base/p/item.md": "Remote scheme {{X}}",
		"https://direct.example.invalid/p.md":              "Direct URL {{X}}",
	})
	lf, err := Load(dir, LoadOptions{
		TemplateDirs: map[string]string{"overridden": overrideDir},
		HTTPClient:   client,
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	wants := map[string]string{
		"a-sibling":        "Sibling file 1",
		"b-root":           "Factory root file 2",
		"c-abs":            "Absolute prompt for abs",
		"d-local-scheme":   "Local template 4",
		"e-override":       "Overridden 5",
		"f-remote-scheme":  "Remote scheme 6",
		"g-direct-url":     "Direct URL 7",
		"h-plain-template": "Factory root file 8",
	}
	for _, a := range lf.Automations {
		if got, want := a.RenderedPrompt, wants[a.Name]; got != want {
			t.Errorf("%s prompt = %q, want %q", a.Name, got, want)
		}
	}

	// Error cases in renderPrompt.
	if _, err := renderPrompt(dir, dir, Factory{}, PromptConfig{}, LoadOptions{}); err == nil {
		t.Error("expected error when no prompt source specified")
	}
	if _, err := renderPrompt(dir, dir, Factory{}, PromptConfig{Inline: "a", File: "b"}, LoadOptions{}); err == nil {
		t.Error("expected error when multiple prompt sources specified")
	}
	if _, err := renderPrompt(dir, dir, Factory{}, PromptConfig{Inline: "   \n  "}, LoadOptions{}); err == nil {
		t.Error("expected error on whitespace-only prompt")
	}
	if _, err := renderPrompt(dir, dir, Factory{}, PromptConfig{Template: "unknown://x.md"}, LoadOptions{}); err == nil {
		t.Error("expected error on unconfigured template scheme")
	}
	if _, err := renderPrompt(dir, dir, Factory{}, PromptConfig{Template: "https://missing.invalid/404"}, LoadOptions{HTTPClient: client}); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Errorf("expected HTTP 404 error, got: %v", err)
	}
}

func TestDSLEnvironmentSourcesAndDuplicates(t *testing.T) {
	baseFactory := `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: gemini-triggers, agent: ag }
defaults: { time_zone: UTC, model: m, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 1, environment: default }
`
	baseAuto := "apiVersion: agent-factory/v1\nkind: Automation\nmetadata:\n  name: job\nschedule: \"0 2 * * *\"\nprompt:\n  inline: ok\n"

	// Valid environment with all 3 source types (repository, gcs, inline).
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), baseFactory)
	writeFile(t, filepath.Join(dir, "environments/default.yaml"), `
apiVersion: agent-factory/v1
kind: Environment
metadata: { name: default }
sandbox:
  type: remote
  sources:
    - type: repository
      source: https://github.com/owner/repo
      target: /workspace/repo
    - type: gcs
      source: gs://bucket/assets
      target: /workspace/assets
    - type: inline
      target: /workspace/README.txt
      content: "hello"
`)
	writeFile(t, filepath.Join(dir, "automations/job.yaml"), baseAuto)
	if _, err := Load(dir, LoadOptions{}); err != nil {
		t.Fatalf("expected valid multi-source environment, got: %v", err)
	}

	// Invalid environment cases.
	badEnvs := []struct {
		name, yaml, want string
	}{
		{"root target", "sandbox:\n  type: remote\n  sources:\n    - type: inline\n      target: /\n      content: x\n", "non-root path"},
		{"repo missing source", "sandbox:\n  type: remote\n  sources:\n    - type: repository\n      target: /w\n", "source is required"},
		{"gcs missing source", "sandbox:\n  type: remote\n  sources:\n    - type: gcs\n      target: /w\n", "source is required"},
		{"inline missing content", "sandbox:\n  type: remote\n  sources:\n    - type: inline\n      target: /w\n", "content is required"},
		{"unsupported source type", "sandbox:\n  type: remote\n  sources:\n    - type: s3\n      target: /w\n", "unsupported"},
		{"allowlist missing domain", "sandbox:\n  type: remote\n  network:\n    allowlist:\n      - credential: x\n", "domain is required"},
	}
	for _, tc := range badEnvs {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			writeFile(t, filepath.Join(d, "factory.yaml"), baseFactory)
			writeFile(t, filepath.Join(d, "environments/default.yaml"), "apiVersion: agent-factory/v1\nkind: Environment\nmetadata: { name: default }\n"+tc.yaml)
			writeFile(t, filepath.Join(d, "automations/job.yaml"), baseAuto)
			_, err := Load(d, LoadOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}

	// Duplicate environment names across two files.
	dupEnvDir := t.TempDir()
	writeFile(t, filepath.Join(dupEnvDir, "factory.yaml"), baseFactory)
	writeFile(t, filepath.Join(dupEnvDir, "environments/a.yaml"), "apiVersion: agent-factory/v1\nkind: Environment\nmetadata: { name: default }\nsandbox: { type: remote }\n")
	writeFile(t, filepath.Join(dupEnvDir, "environments/b.yaml"), "apiVersion: agent-factory/v1\nkind: Environment\nmetadata: { name: default }\nsandbox: { type: remote }\n")
	writeFile(t, filepath.Join(dupEnvDir, "automations/job.yaml"), baseAuto)
	if _, err := Load(dupEnvDir, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "duplicate environment") {
		t.Fatalf("expected duplicate environment error, got %v", err)
	}

	// Duplicate automation names across two files.
	dupAutoDir := t.TempDir()
	writeFile(t, filepath.Join(dupAutoDir, "factory.yaml"), baseFactory)
	writeFile(t, filepath.Join(dupAutoDir, "environments/default.yaml"), "apiVersion: agent-factory/v1\nkind: Environment\nmetadata: { name: default }\nsandbox: { type: remote }\n")
	writeFile(t, filepath.Join(dupAutoDir, "automations/a.yaml"), baseAuto)
	writeFile(t, filepath.Join(dupAutoDir, "automations/b.yaml"), baseAuto)
	if _, err := Load(dupAutoDir, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "duplicate automation") {
		t.Fatalf("expected duplicate automation error, got %v", err)
	}
}

func TestDSLDefaultsProvidersListAndResolvedHelpers(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "factory.yaml"), `
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: demo }
providers:
  p1: { type: claude-code-schedule, model: claude-sonnet-4-6 }
  p2: { type: claude-code-action, model: claude-opus-4-6 }
defaults:
  providers: [p1, p2]
`)
	writeFile(t, filepath.Join(dir, "automations/job.yaml"), `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: job }
enabled: false
schedule: "0 2 * * *"
prompt:
  inline: "Work"
`)
	lf, err := Load(dir, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := lf.Automations[0]
	if a.Enabled {
		t.Errorf("expected enabled=false")
	}
	if !a.HasProvider("p1") || !a.HasProvider("p2") || a.HasProvider("p3") {
		t.Errorf("HasProvider mismatch: %v", a.ProviderNames)
	}
	if b, ok := a.BindingByProvider("p2"); !ok || b.Model != "claude-opus-4-6" {
		t.Errorf("BindingByProvider(p2) = %+v, %v", b, ok)
	}
	if got := a.UniqueModels(); !reflect.DeepEqual(got, []string{"claude-sonnet-4-6", "claude-opus-4-6"}) {
		t.Errorf("UniqueModels = %v", got)
	}
	if len(a.EffectiveBindings()) != 2 {
		t.Errorf("EffectiveBindings len = %d", len(a.EffectiveBindings()))
	}

	// EffectiveBindings fallback on struct literal without Providers.
	lit := ResolvedAutomation{DisplayName: "f/x", Model: "m1"}
	if got := lit.EffectiveBindings(); len(got) != 1 || got[0].DisplayName != "f/x" || got[0].Model != "m1" {
		t.Errorf("literal EffectiveBindings = %+v", got)
	}
	if got := lit.UniqueModels(); !reflect.DeepEqual(got, []string{"m1"}) {
		t.Errorf("literal UniqueModels = %v", got)
	}

	// Capabilities & SupportedProviderTypes checks.
	if types := SupportedProviderTypes(); len(types) != 4 {
		t.Errorf("SupportedProviderTypes = %v, want 4", types)
	}
	if !ProviderTypeGeminiTriggers.IsGemini() || !ProviderTypeGeminiInteractions.IsGemini() ||
		ProviderTypeClaudeCodeSchedule.IsGemini() || ProviderTypeClaudeCodeAction.IsGemini() {
		t.Errorf("IsGemini returned unexpected result")
	}
	if _, err := CapabilitiesFor("nonexistent"); err == nil {
		t.Error("expected error for unknown ProviderType")
	}
}
