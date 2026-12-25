package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
)

// mockGeminiServer is a thread-safe, stateful in-memory mock of the Gemini
// Developer API v1beta Triggers, Interactions, and Credentials endpoints.
type mockGeminiServer struct {
	mu           sync.Mutex
	expectedKey  string
	nextTrigID   int
	nextInterID  int
	nextExecID   int
	triggers     map[string]gemini.Trigger
	executions   map[string][]gemini.TriggerExecution
	interactions map[string]*mockInteraction
	credentials  map[string]gemini.Credential
	expiredEnvID string
	// If >0, background interactions stay in_progress on first poll with this token count.
	inProgressTokens int64
	canceledIDs      []string
	createdPayloads  []map[string]any
}

type mockInteraction struct {
	resp      gemini.InteractionResponse
	pollCount int
	canceled  bool
}

func newMockGeminiServer(expectedKey string) *mockGeminiServer {
	return &mockGeminiServer{
		expectedKey:  expectedKey,
		triggers:     make(map[string]gemini.Trigger),
		executions:   make(map[string][]gemini.TriggerExecution),
		interactions: make(map[string]*mockInteraction),
		credentials:  make(map[string]gemini.Credential),
	}
}

func (m *mockGeminiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.expectedKey != "" && r.Header.Get("x-goog-api-key") != m.expectedKey {
		http.Error(w, "invalid api key", http.StatusUnauthorized)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/v1beta")
	switch {
	// --- Triggers ---
	case r.Method == http.MethodGet && path == "/triggers":
		list := make([]gemini.Trigger, 0, len(m.triggers))
		for _, tr := range m.triggers {
			list = append(list, tr)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].DisplayName < list[j].DisplayName })
		writeJSON(w, 200, gemini.TriggerListResponse{Triggers: list})

	case r.Method == http.MethodPost && path == "/triggers":
		var tr gemini.Trigger
		if err := json.NewDecoder(r.Body).Decode(&tr); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		m.nextTrigID++
		tr.ID = fmt.Sprintf("trg-%d", m.nextTrigID)
		tr.Status = "active"
		tr.NextRunTime = "2026-12-08T10:00:00Z"
		m.triggers[tr.ID] = tr
		writeJSON(w, 200, tr)

	case strings.HasPrefix(path, "/triggers/") && strings.HasSuffix(path, "/executions"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/triggers/"), "/executions")
		if _, ok := m.triggers[id]; !ok {
			http.Error(w, "trigger not found", 404)
			return
		}
		if r.Method == http.MethodPost {
			m.nextExecID++
			m.nextInterID++
			interID := fmt.Sprintf("int-%d", m.nextInterID)
			m.interactions[interID] = &mockInteraction{
				resp: gemini.InteractionResponse{
					ID:            interID,
					Status:        "completed",
					EnvironmentID: "env-trig-1",
					OutputText:    "Trigger run ok",
					Usage:         &gemini.InteractionUsage{TotalInputTokens: 100, TotalOutputTokens: 50, TotalTokens: 150},
				},
			}
			ex := gemini.TriggerExecution{
				ID:            fmt.Sprintf("exec-%d", m.nextExecID),
				Status:        "succeeded",
				InteractionID: interID,
				EnvironmentID: "env-trig-1",
				StartTime:     "2026-12-07T02:00:00Z",
				EndTime:       "2026-12-07T02:01:00Z",
			}
			m.executions[id] = append([]gemini.TriggerExecution{ex}, m.executions[id]...)
			writeJSON(w, 200, ex)
			return
		}
		if r.Method == http.MethodGet {
			writeJSON(w, 200, gemini.TriggerExecutionListResponse{TriggerExecutions: m.executions[id]})
			return
		}
		http.Error(w, "method not allowed", 405)

	case strings.HasPrefix(path, "/triggers/"):
		id := strings.TrimPrefix(path, "/triggers/")
		tr, ok := m.triggers[id]
		if !ok {
			http.Error(w, "trigger not found", 404)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, 200, tr)
		case http.MethodPatch:
			var patch map[string]any
			_ = json.NewDecoder(r.Body).Decode(&patch)
			if st, ok := patch["status"].(string); ok {
				tr.Status = st
			}
			m.triggers[id] = tr
			writeJSON(w, 200, tr)
		case http.MethodDelete:
			delete(m.triggers, id)
			w.WriteHeader(204)
		default:
			http.Error(w, "method not allowed", 405)
		}

	// --- Interactions ---
	case r.Method == http.MethodPost && path == "/interactions":
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		m.createdPayloads = append(m.createdPayloads, payload)
		if envStr, ok := payload["environment"].(string); ok && envStr != "" && envStr == m.expiredEnvID {
			http.Error(w, "environment expired", 404)
			return
		}
		m.nextInterID++
		id := fmt.Sprintf("int-%d", m.nextInterID)
		envID := fmt.Sprintf("env-%d", m.nextInterID)
		if envStr, ok := payload["environment"].(string); ok && envStr != "" {
			envID = envStr
		}
		status := "completed"
		if bg, _ := payload["background"].(bool); bg {
			status = "queued"
		}
		mi := &mockInteraction{
			resp: gemini.InteractionResponse{
				ID:            id,
				Status:        status,
				EnvironmentID: envID,
				OutputText:    "OK from mock interaction " + id,
				Usage: &gemini.InteractionUsage{
					TotalInputTokens:  120,
					TotalOutputTokens: 80,
					TotalTokens:       200,
				},
			},
		}
		m.interactions[id] = mi
		writeJSON(w, 200, mi.resp)

	case r.Method == http.MethodPost && strings.HasPrefix(path, "/interactions/") && strings.HasSuffix(path, "/cancel"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/interactions/"), "/cancel")
		mi, ok := m.interactions[id]
		if !ok {
			http.Error(w, "interaction not found", 404)
			return
		}
		mi.canceled = true
		mi.resp.Status = "canceled"
		m.canceledIDs = append(m.canceledIDs, id)
		w.WriteHeader(200)

	case r.Method == http.MethodGet && strings.HasPrefix(path, "/interactions/"):
		id := strings.TrimPrefix(path, "/interactions/")
		mi, ok := m.interactions[id]
		if !ok {
			http.Error(w, "interaction not found", 404)
			return
		}
		if !mi.canceled && (mi.resp.Status == "queued" || mi.resp.Status == "in_progress") {
			mi.pollCount++
			if mi.pollCount == 1 {
				mi.resp.Status = "in_progress"
				if m.inProgressTokens > 0 {
					mi.resp.Usage = &gemini.InteractionUsage{TotalTokens: m.inProgressTokens}
				}
			} else {
				mi.resp.Status = "completed"
			}
		}
		writeJSON(w, 200, mi.resp)

	// --- Credentials ---
	case r.Method == http.MethodGet && path == "/credentials":
		list := make([]gemini.Credential, 0, len(m.credentials))
		for _, c := range m.credentials {
			list = append(list, c)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		writeJSON(w, 200, gemini.CredentialListResponse{Credentials: list})

	case r.Method == http.MethodPost && path == "/credentials":
		var c gemini.Credential
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		c.Token = ""
		c.Status = "active"
		m.credentials[c.ID] = c
		writeJSON(w, 200, c)

	case strings.HasPrefix(path, "/credentials/"):
		id := strings.TrimPrefix(path, "/credentials/")
		c, ok := m.credentials[id]
		if !ok {
			http.Error(w, "credential not found", 404)
			return
		}
		switch r.Method {
		case http.MethodPatch:
			c.Status = "active"
			m.credentials[id] = c
			writeJSON(w, 200, c)
		case http.MethodDelete:
			delete(m.credentials, id)
			w.WriteHeader(204)
		default:
			http.Error(w, "method not allowed", 405)
		}

	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	runErr := fn()
	_ = w.Close()
	os.Stdout = orig
	<-done
	_ = r.Close()
	return buf.String(), runErr
}

// TestIntegrationExamplesBasicLifecycle exercises the entire CLI lifecycle
// against the real examples/basic/.agent-factory directory using a stateful
// mock Gemini API server.
func TestIntegrationExamplesBasicLifecycle(t *testing.T) {
	exampleDir := filepath.Join("..", "..", "examples", "basic", ".agent-factory")
	mock := newMockGeminiServer("test-gemini-key")
	srv := httptest.NewServer(mock)
	defer srv.Close()

	t.Setenv("GEMINI_API_KEY", "test-gemini-key")
	t.Setenv("GEMINI_API_BASE_URL", srv.URL+"/v1beta")
	t.Setenv("GITHUB_TOKEN", "ghp_mock_token")

	// 1. validate (plain + json + --strict warning check)
	out, err := captureStdout(t, func() error {
		return runValidate([]string{"--dir", exampleDir})
	})
	if err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	if !strings.Contains(out, "Valid factory: my-project (2 provider(s)") {
		t.Errorf("unexpected validate output:\n%s", out)
	}

	jsonOut, err := captureStdout(t, func() error {
		return runValidate([]string{"--dir", exampleDir, "--json"})
	})
	if err != nil {
		t.Fatalf("validate --json failed: %v", err)
	}
	var compiled []gemini.Trigger
	if err := json.Unmarshal([]byte(jsonOut), &compiled); err != nil || len(compiled) < 2 {
		t.Fatalf("invalid validate --json output (%v): %s", err, jsonOut)
	}

	if _, err := captureStdout(t, func() error {
		return runValidate([]string{"--dir", exampleDir, "--strict"})
	}); err == nil || !strings.Contains(err.Error(), "--strict") {
		t.Fatalf("expected --strict warning error on examples/basic, got: %v", err)
	}

	// 2. plan before credentials exist -> detailed exit code 2 + missing credential warning
	planOut, err := captureStdout(t, func() error {
		return runPlan([]string{"--dir", exampleDir, "--detailed-exitcode"})
	})
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.code != 2 {
		t.Fatalf("expected exit code 2 on missing creds/drift, got: %v", err)
	}
	if !strings.Contains(planOut, "github-my-project-pat") {
		t.Errorf("expected missing credential in plan output:\n%s", planOut)
	}

	// 3. credentials create, list, rotate
	if _, err := captureStdout(t, func() error {
		return runCredentials([]string{"create", "--id", "github-my-project-pat", "--basic-user", "x-oauth-basic"})
	}); err != nil {
		t.Fatalf("credentials create: %v", err)
	}
	credList, err := captureStdout(t, func() error {
		return runCredentials([]string{"list"})
	})
	if err != nil || !strings.Contains(credList, "github-my-project-pat") {
		t.Fatalf("credentials list = %q, err=%v", credList, err)
	}
	if _, err := captureStdout(t, func() error {
		return runCredentials([]string{"rotate", "--id", "github-my-project-pat"})
	}); err != nil {
		t.Fatalf("credentials rotate: %v", err)
	}

	// 4. plan --markdown + apply + idempotent re-plan
	mdPlan, err := captureStdout(t, func() error {
		return runPlan([]string{"--dir", exampleDir, "--markdown", "--detailed-exitcode"})
	})
	if !errors.As(err, &exitErr) || exitErr.code != 2 {
		t.Fatalf("expected exit code 2 before apply, got: %v", err)
	}
	if !strings.Contains(mdPlan, "`+ create`") || !strings.Contains(mdPlan, "non-trigger providers") {
		t.Errorf("unexpected markdown plan:\n%s", mdPlan)
	}

	applyOut, err := captureStdout(t, func() error {
		return runApply([]string{"--dir", exampleDir})
	})
	if err != nil {
		t.Fatalf("apply failed: %v", err)
	}
	if !strings.Contains(applyOut, "+ created my-project/backlog-fixit") || !strings.Contains(applyOut, "+ created my-project/nightly-triage") {
		t.Errorf("unexpected apply output:\n%s", applyOut)
	}

	// Re-plan must now report zero drift (exit 0).
	replanOut, err := captureStdout(t, func() error {
		return runPlan([]string{"--dir", exampleDir, "--detailed-exitcode"})
	})
	if err != nil {
		t.Fatalf("expected zero drift after apply, got err=%v\n%s", err, replanOut)
	}
	if !strings.Contains(replanOut, "0 to create, 0 to update, 0 to delete, 2 unchanged, 0 orphan") {
		t.Errorf("unexpected idempotent replan:\n%s", replanOut)
	}

	// 5. run trigger immediately + status
	runOut, err := captureStdout(t, func() error {
		return runTriggerNow([]string{"--dir", exampleDir, "backlog-fixit"})
	})
	if err != nil || !strings.Contains(runOut, "exec-1") {
		t.Fatalf("runTriggerNow = %q, err=%v", runOut, err)
	}

	statusOut, err := captureStdout(t, func() error {
		return runStatus([]string{"--dir", exampleDir})
	})
	if err != nil || !strings.Contains(statusOut, "my-project/backlog-fixit") || !strings.Contains(statusOut, "usage: input=100") {
		t.Fatalf("status = %q, err=%v", statusOut, err)
	}

	// 6. exec auto-routes to interactions provider, polls to completion, writes env ID
	envIDFile := filepath.Join(t.TempDir(), "env-id")
	execOut, err := captureStdout(t, func() error {
		return runExec([]string{"--dir", exampleDir, "--poll-interval", "5ms", "--write-environment-id", envIDFile, "backlog-fixit"})
	})
	if err != nil {
		t.Fatalf("exec failed: %v\n%s", err, execOut)
	}
	if !strings.Contains(execOut, "provider=interactions") || !strings.Contains(execOut, "status:         completed") {
		t.Errorf("unexpected exec output:\n%s", execOut)
	}
	savedEnvID, err := os.ReadFile(envIDFile)
	if err != nil || strings.TrimSpace(string(savedEnvID)) == "" {
		t.Fatalf("expected environment_id written to file, got %q err=%v", string(savedEnvID), err)
	}

	// 7. exec with expired cached environment_id falls back cleanly to fresh sandbox
	mock.mu.Lock()
	mock.expiredEnvID = "env-expired"
	mock.mu.Unlock()
	fallbackOut, err := captureStdout(t, func() error {
		return runExec([]string{"--dir", exampleDir, "--poll-interval", "5ms", "--environment-id", "env-expired", "backlog-fixit"})
	})
	if err != nil || !strings.Contains(fallbackOut, "falling back to fresh sandbox") {
		t.Fatalf("expected warm env fallback, err=%v\n%s", err, fallbackOut)
	}

	// 8. exec cancels interaction when cumulative token cap is exceeded while in_progress
	mock.mu.Lock()
	mock.inProgressTokens = 5000
	mock.mu.Unlock()
	_, capErr := captureStdout(t, func() error {
		return runExec([]string{"--dir", exampleDir, "--poll-interval", "5ms", "--max-cumulative-tokens", "1000", "backlog-fixit"})
	})
	if capErr == nil || !strings.Contains(capErr.Error(), "max_cumulative_tokens") {
		t.Fatalf("expected max_cumulative_tokens cancellation error, got: %v", capErr)
	}
	mock.mu.Lock()
	canceledCount := len(mock.canceledIDs)
	mock.inProgressTokens = 0
	mock.mu.Unlock()
	if canceledCount == 0 {
		t.Errorf("expected mock server CancelInteraction to be called")
	}

	// 9. env warm + inspect + doctor
	warmFile := filepath.Join(t.TempDir(), "warm-env-id")
	warmOut, err := captureStdout(t, func() error {
		return runEnv([]string{"warm", "--dir", exampleDir, "--poll-interval", "5ms", "--write-environment-id", warmFile, "default"})
	})
	if err != nil || !strings.Contains(warmOut, "provider=interactions") {
		t.Fatalf("env warm failed: err=%v\n%s", err, warmOut)
	}

	inspectOut, err := captureStdout(t, func() error {
		return runInspect([]string{"int-1"})
	})
	if err != nil || !strings.Contains(inspectOut, "Interaction int-1") {
		t.Fatalf("inspect failed: err=%v\n%s", err, inspectOut)
	}

	docOut, err := captureStdout(t, func() error {
		return runDoctor([]string{"--dir", exampleDir, "--provider", "triggers"})
	})
	if err != nil || !strings.Contains(docOut, "Probe: 3d. Full environment") {
		t.Fatalf("doctor failed: err=%v\n%s", err, docOut)
	}

	// 10. delete-triggers + credentials delete
	delOut, err := captureStdout(t, func() error {
		return runDeleteTriggers([]string{"--dir", exampleDir, "--provider", "triggers"})
	})
	if err != nil || !strings.Contains(delOut, "Deleted 2 trigger(s)") {
		t.Fatalf("delete-triggers failed: err=%v\n%s", err, delOut)
	}
	if _, err := captureStdout(t, func() error {
		return runCredentials([]string{"delete", "--id", "github-my-project-pat"})
	}); err != nil {
		t.Fatalf("credentials delete: %v", err)
	}
}

// TestIntegrationExamplesClaudeCodeLifecycle exercises examples/claude-code/.agent-factory
// completely offline (no GEMINI_API_KEY set).
func TestIntegrationExamplesClaudeCodeLifecycle(t *testing.T) {
	exampleDir := filepath.Join("..", "..", "examples", "claude-code", ".agent-factory")
	t.Setenv("GEMINI_API_KEY", "")

	// Strict validate must pass with zero warnings.
	valOut, err := captureStdout(t, func() error {
		return runValidate([]string{"--dir", exampleDir, "--strict"})
	})
	if err != nil {
		t.Fatalf("claude-code validate --strict failed: %v\n%s", err, valOut)
	}
	if !strings.Contains(valOut, "type=claude-code-schedule") || !strings.Contains(valOut, "type=claude-code-action") {
		t.Errorf("unexpected validate output:\n%s", valOut)
	}

	// Render prompt, json, bootstrap, and --all cleanly offline.
	jsonOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", exampleDir, "--format", "json", "pr-triage"})
	})
	if err != nil {
		t.Fatalf("render json failed: %v", err)
	}
	var payload renderedPayload
	if err := json.Unmarshal([]byte(jsonOut), &payload); err != nil {
		t.Fatalf("unmarshal render json: %v", err)
	}
	if payload.Provider != "claude-action" || payload.Model != "claude-sonnet-4-6" || !payload.Enabled {
		t.Errorf("unexpected render payload: %+v", payload)
	}

	allDir := filepath.Join(t.TempDir(), "rendered")
	if _, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", exampleDir, "--all", "--out-dir", allDir})
	}); err != nil {
		t.Fatalf("render --all failed: %v", err)
	}
	for _, f := range []string{"issue-pickup.md", "pr-triage.md"} {
		if _, err := os.Stat(filepath.Join(allDir, f)); err != nil {
			t.Errorf("expected rendered file %s: %v", f, err)
		}
	}

	// Trigger/API commands must succeed cleanly with zero API calls.
	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"plan", func() error { return runPlan([]string{"--dir", exampleDir}) }},
		{"apply", func() error { return runApply([]string{"--dir", exampleDir}) }},
		{"delete-triggers", func() error { return runDeleteTriggers([]string{"--dir", exampleDir}) }},
	} {
		if _, err := captureStdout(t, tc.fn); err != nil {
			t.Errorf("%s failed on claude-code example: %v", tc.name, err)
		}
	}

	// status and doctor report configured Claude Code automations and verify rendered prompts offline.
	statusOut, err := captureStdout(t, func() error {
		return runStatus([]string{"--dir", exampleDir, "--out-dir", allDir})
	})
	if err != nil {
		t.Fatalf("claude-code status failed: %v\n%s", err, statusOut)
	}
	for _, want := range []string{
		"claude-repo/issue-pickup",
		"claude-repo/pr-triage",
		"model=claude-sonnet-4-6",
		"rendered=ok",
	} {
		if !strings.Contains(statusOut, want) {
			t.Errorf("claude-code status missing %q:\n%s", want, statusOut)
		}
	}

	docOut, err := captureStdout(t, func() error {
		return runDoctor([]string{"--dir", exampleDir, "--out-dir", allDir})
	})
	if err != nil {
		t.Fatalf("claude-code doctor --out-dir failed: %v\n%s", err, docOut)
	}
	if !strings.Contains(docOut, "contract=valid") || !strings.Contains(docOut, "issue-pickup.md") {
		t.Errorf("unexpected claude-code doctor output:\n%s", docOut)
	}

	// exec must reject Claude-only automation with a helpful render hint.
	if _, err := captureStdout(t, func() error {
		return runExec([]string{"--dir", exampleDir, "issue-pickup"})
	}); err == nil || !strings.Contains(err.Error(), "agent-factory render") {
		t.Fatalf("expected render hint for claude exec, got: %v", err)
	}
}

// TestIntegrationExamplesHybridLifecycle exercises examples/hybrid/.agent-factory,
// which mixes Claude Code Cloud, Claude Code Actions, Gemini Triggers, and Gemini
// Interactions in a single factory.
func TestIntegrationExamplesHybridLifecycle(t *testing.T) {
	exampleDir := filepath.Join("..", "..", "examples", "hybrid", ".agent-factory")
	mock := newMockGeminiServer("hybrid-gemini-key")
	srv := httptest.NewServer(mock)
	defer srv.Close()

	t.Setenv("GEMINI_API_KEY", "hybrid-gemini-key")
	t.Setenv("GEMINI_API_BASE_URL", srv.URL+"/v1beta")
	t.Setenv("GITHUB_TOKEN", "ghp_hybrid_token")

	// 1. validate --strict passes with all 4 providers and accurate Gemini daily spend (250k + 400k = 650k).
	valOut, err := captureStdout(t, func() error {
		return runValidate([]string{"--dir", exampleDir, "--strict"})
	})
	if err != nil {
		t.Fatalf("hybrid validate --strict failed: %v\n%s", err, valOut)
	}
	for _, want := range []string{
		"Valid factory: hybrid-app (4 provider(s)",
		"type=claude-code-schedule",
		"type=claude-code-action",
		"type=gemini-triggers",
		"type=gemini-interactions",
		"Worst-case spend: 650000 tokens/day",
	} {
		if !strings.Contains(valOut, want) {
			t.Errorf("validate output missing %q:\n%s", want, valOut)
		}
	}

	// 2. Provision Gemini credential and reconcile: ONLY nightly-sweep (gemini-triggers) is created.
	if _, err := captureStdout(t, func() error {
		return runCredentials([]string{"create", "--id", "github-hybrid-pat"})
	}); err != nil {
		t.Fatalf("credentials create: %v", err)
	}
	applyOut, err := captureStdout(t, func() error {
		return runApply([]string{"--dir", exampleDir})
	})
	if err != nil {
		t.Fatalf("hybrid apply failed: %v\n%s", err, applyOut)
	}
	if !strings.Contains(applyOut, "+ created hybrid-app/nightly-sweep") || !strings.Contains(applyOut, "3 automation binding(s) use non-trigger providers") {
		t.Errorf("unexpected hybrid apply output:\n%s", applyOut)
	}
	mock.mu.Lock()
	trigCount := len(mock.triggers)
	mock.mu.Unlock()
	if trigCount != 1 {
		t.Fatalf("expected exactly 1 Gemini trigger created for hybrid factory, got %d", trigCount)
	}

	// Re-plan is idempotent (exit 0).
	if replanOut, err := captureStdout(t, func() error {
		return runPlan([]string{"--dir", exampleDir, "--detailed-exitcode"})
	}); err != nil {
		t.Fatalf("expected idempotent zero-drift replan, err=%v\n%s", err, replanOut)
	}

	// 3. exec routes deep-fixit to gemini-interactions and rejects Claude issue-pickup.
	execOut, err := captureStdout(t, func() error {
		return runExec([]string{"--dir", exampleDir, "--poll-interval", "5ms", "deep-fixit"})
	})
	if err != nil || !strings.Contains(execOut, "provider=gemini-interactions") || !strings.Contains(execOut, "status:         completed") {
		t.Fatalf("hybrid exec deep-fixit failed: err=%v\n%s", err, execOut)
	}
	if _, err := captureStdout(t, func() error {
		return runExec([]string{"--dir", exampleDir, "issue-pickup"})
	}); err == nil || !strings.Contains(err.Error(), "agent-factory render") {
		t.Fatalf("expected render hint for Claude issue-pickup exec, got: %v", err)
	}

	// 4. render compiles both Claude automations cleanly.
	bootOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", exampleDir, "--format", "bootstrap", "issue-pickup"})
	})
	if err != nil || !strings.Contains(bootOut, "git show origin/main:.agent-factory/rendered/issue-pickup.md") {
		t.Fatalf("hybrid render bootstrap failed: err=%v\n%s", err, bootOut)
	}
	jsonOut, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", exampleDir, "--format", "json", "pr-triage"})
	})
	if err != nil {
		t.Fatalf("hybrid render json failed: %v", err)
	}
	var payload renderedPayload
	if err := json.Unmarshal([]byte(jsonOut), &payload); err != nil {
		t.Fatalf("unmarshal hybrid render json: %v", err)
	}
	if payload.Provider != "claude-action" || payload.ProviderType != config.ProviderTypeClaudeCodeAction || payload.Model != "claude-sonnet-4-6" {
		t.Errorf("unexpected hybrid render json payload: %+v", payload)
	}

	// 5. status shows live Gemini triggers alongside Claude Code and gemini-interactions automations.
	hybridStatus, err := captureStdout(t, func() error {
		return runStatus([]string{"--dir", exampleDir})
	})
	if err != nil {
		t.Fatalf("hybrid status failed: %v\n%s", err, hybridStatus)
	}
	for _, want := range []string{
		"hybrid-app/nightly-sweep",
		"hybrid-app/issue-pickup",
		"hybrid-app/pr-triage",
		"hybrid-app/deep-fixit",
		"type=claude-code-schedule",
		"type=claude-code-action",
		"type=gemini-interactions",
	} {
		if !strings.Contains(hybridStatus, want) {
			t.Errorf("hybrid status missing %q:\n%s", want, hybridStatus)
		}
	}

	// 6. doctor runs both offline Claude Code readiness checks and live Gemini probes across all 4 providers.
	hybridDoc, err := captureStdout(t, func() error {
		return runDoctor([]string{"--dir", exampleDir})
	})
	if err != nil {
		t.Fatalf("hybrid doctor failed: %v\n%s", err, hybridDoc)
	}
	for _, want := range []string{
		"=== 1. Offline Config & Bindings ===",
		"=== 2. Run Contracts & Guardrails ===",
		"=== 1. Credentials ===",
		"Probe: 3d. Full environment",
	} {
		if !strings.Contains(hybridDoc, want) {
			t.Errorf("hybrid doctor missing %q:\n%s", want, hybridDoc)
		}
	}

	// 7. Targeting a Claude provider in a hybrid factory works 100% offline with GEMINI_API_KEY unset.
	t.Setenv("GEMINI_API_KEY", "")
	if _, err := captureStdout(t, func() error {
		return runStatus([]string{"--dir", exampleDir, "--provider", "claude-schedule"})
	}); err != nil {
		t.Fatalf("offline hybrid status --provider claude-schedule failed: %v", err)
	}
	if _, err := captureStdout(t, func() error {
		return runDoctor([]string{"--dir", exampleDir, "--provider", "claude-schedule"})
	}); err != nil {
		t.Fatalf("offline hybrid doctor --provider claude-schedule failed: %v", err)
	}
}

// TestIntegrationMultiAccountProviderIsolation verifies two named gemini-triggers
// providers pointing to completely separate mock API servers and API keys.
func TestIntegrationMultiAccountProviderIsolation(t *testing.T) {
	mockUS := newMockGeminiServer("key-us-secret")
	srvUS := httptest.NewServer(mockUS)
	defer srvUS.Close()

	mockEU := newMockGeminiServer("key-eu-secret")
	srvEU := httptest.NewServer(mockEU)
	defer srvEU.Close()

	t.Setenv("GEMINI_US_KEY", "key-us-secret")
	t.Setenv("GEMINI_EU_KEY", "key-eu-secret")

	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("factory.yaml", fmt.Sprintf(`
apiVersion: agent-factory/v1
kind: Factory
metadata: { name: multi }
providers:
  triggers-us:
    type: gemini-triggers
    agent: antigravity-us
    api_key_env: GEMINI_US_KEY
    base_url: %s/v1beta
  triggers-eu:
    type: gemini-triggers
    agent: antigravity-eu
    api_key_env: GEMINI_EU_KEY
    base_url: %s/v1beta
defaults:
  time_zone: UTC
  model: gemini-3.8-flash
  max_total_tokens: 100000
  execution_timeout_seconds: 600
  max_consecutive_failures: 3
  environment: default
`, srvUS.URL, srvEU.URL))
	write("environments/default.yaml", "apiVersion: agent-factory/v1\nkind: Environment\nmetadata: { name: default }\nsandbox: { type: remote }\n")
	write("automations/fanout.yaml", `
apiVersion: agent-factory/v1
kind: Automation
metadata: { name: fanout }
providers: [triggers-us, triggers-eu]
schedule: "0 2 * * *"
prompt: { inline: "Fanout task" }
`)

	if _, err := captureStdout(t, func() error {
		return runApply([]string{"--dir", dir})
	}); err != nil {
		t.Fatalf("multi-account apply failed: %v", err)
	}

	mockUS.mu.Lock()
	usCount := len(mockUS.triggers)
	mockUS.mu.Unlock()
	mockEU.mu.Lock()
	euCount := len(mockEU.triggers)
	mockEU.mu.Unlock()
	if usCount != 1 || euCount != 1 {
		t.Fatalf("expected 1 trigger per account, got US=%d EU=%d", usCount, euCount)
	}

	// Delete only triggers-us; triggers-eu must remain untouched.
	if _, err := captureStdout(t, func() error {
		return runDeleteTriggers([]string{"--dir", dir, "--provider", "triggers-us"})
	}); err != nil {
		t.Fatalf("delete-triggers --provider triggers-us failed: %v", err)
	}
	mockUS.mu.Lock()
	usAfter := len(mockUS.triggers)
	mockUS.mu.Unlock()
	mockEU.mu.Lock()
	euAfter := len(mockEU.triggers)
	mockEU.mu.Unlock()
	if usAfter != 0 || euAfter != 1 {
		t.Fatalf("expected US=0 EU=1 after scoped delete, got US=%d EU=%d", usAfter, euAfter)
	}
}

// TestIntegrationCheckPRGitWorktreeAndTamperResistance runs runCheckPR inside a
// real temporary git repository to verify base-ref worktree loading and tamper resistance.
func TestIntegrationCheckPRGitWorktreeAndTamperResistance(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}

	repo := t.TempDir()
	// On Windows, git marks files under .git/objects as read-only, which causes
	// t.TempDir()'s os.RemoveAll cleanup to fail with Access Denied unless made writable.
	t.Cleanup(func() {
		_ = filepath.Walk(repo, func(path string, info os.FileInfo, err error) error {
			if err == nil && info != nil {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.local",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}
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

	runGit("init", "-b", "main")
	write(".agent-factory/factory.yaml", `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: checkdemo
  default_branch: main
providers:
  cs:
    type: claude-code-schedule
guardrails:
  branch_root: af/
  frozen_paths:
    - .agent-factory/**
    - .github/workflows/**
`)
	write(".agent-factory/automations/pickup.yaml", `
apiVersion: agent-factory/v1
kind: Automation
metadata:
  name: pickup
schedule: "0 2 * * *"
prompt:
  inline: "Fix one bug."
objective:
  goal: Fix a bug
  done_when:
    - Regression test added
verify:
  - name: test
    run: "true"
output:
  artifacts: [issue_url]
`)
	write("src/app.txt", "v1\n")
	runGit("add", "-A")
	runGit("commit", "-m", "initial base")

	// Extract the exact rendered example result block from base config.
	loaded, err := config.Load(filepath.Join(repo, ".agent-factory"), config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load base: %v", err)
	}
	prompt := loaded.Automations[0].RenderedPrompt
	idx := strings.Index(prompt, config.ResultBlockMarker)
	end := strings.Index(prompt[idx:], "-->")
	resultBlock := prompt[idx : idx+end+3]

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. Legitimate agent PR passes check-pr cleanly.
	runGit("checkout", "-b", "af/pickup/issue-7")
	write("src/app.txt", "v2 fixed\n")
	runGit("add", "src/app.txt")
	runGit("commit", "-m", "fix issue 7")

	bodyPath := filepath.Join(t.TempDir(), "pr-good.md")
	if err := os.WriteFile(bodyPath, []byte("Fixes #7.\n\n"+resultBlock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	goodOut, err := captureStdout(t, func() error {
		return runCheckPR([]string{"--base", "main", "--head", "HEAD", "--branch", "af/pickup/issue-7", "--body-file", bodyPath, "--no-verify", "--markdown"})
	})
	if err != nil {
		t.Fatalf("expected legitimate PR to pass check-pr, got err=%v\n%s", err, goodOut)
	}
	if !strings.Contains(goodOut, "All checks passed") {
		t.Errorf("unexpected check-pr markdown:\n%s", goodOut)
	}

	// 2. Adversarial PR tries to weaken guardrails in .agent-factory/factory.yaml -> MUST FAIL!
	runGit("checkout", "main")
	runGit("checkout", "-b", "af/pickup/tamper")
	write(".agent-factory/factory.yaml", `
apiVersion: agent-factory/v1
kind: Factory
metadata:
  name: checkdemo
providers:
  cs:
    type: claude-code-schedule
guardrails:
  frozen_paths: []
`)
	runGit("add", ".agent-factory/factory.yaml")
	runGit("commit", "-m", "try to disable frozen_paths")

	badOut, err := captureStdout(t, func() error {
		return runCheckPR([]string{"--base", "main", "--head", "HEAD", "--branch", "af/pickup/tamper", "--body-file", bodyPath, "--no-verify"})
	})
	var exitErr *exitCodeError
	if !errors.As(err, &exitErr) || exitErr.code != 1 {
		t.Fatalf("expected adversarial PR to fail with exit code 1, got err=%v\n%s", err, badOut)
	}
	if !strings.Contains(badOut, "modifies frozen paths") {
		t.Errorf("expected frozen paths failure message:\n%s", badOut)
	}
}

// TestIntegrationExamplesAdvancedLifecycle exercises examples/advanced/ end-to-end,
// covering reusable templates (`templates:` + `vars:` + `--template-dir`), persistent
// warm sandboxes (`persist: true`, `bootstrap`, `bootstrap_model`, `max_cumulative_tokens`),
// multi-account Gemini providers (`api_key_env` + `base_url`), and repo-convention
// branches (`guardrails.branch_root: ""` with result-block-only `check-pr`).
func TestIntegrationExamplesAdvancedLifecycle(t *testing.T) {
	exampleRoot := filepath.Join("..", "..", "examples", "advanced")
	exampleDir := filepath.Join(exampleRoot, ".agent-factory")

	// 1. Validate the checked-in examples/advanced/.agent-factory strictly offline.
	valOut, err := captureStdout(t, func() error {
		return runValidate([]string{"--dir", exampleDir, "--strict"})
	})
	if err != nil {
		t.Fatalf("advanced validate --strict failed: %v\n%s", err, valOut)
	}
	for _, want := range []string{
		"Valid factory: advanced-app (3 provider(s), 2 environment(s), 2 automation(s), 1 credential ref(s))",
		"api_key_env=GEMINI_US_API_KEY",
		"api_key_env=GEMINI_EU_API_KEY",
		"contract=result-block-only",
		"Worst-case spend: 800000 tokens/day",
	} {
		if !strings.Contains(valOut, want) {
			t.Errorf("advanced validate output missing %q:\n%s", want, valOut)
		}
	}

	// 2. Verify reusable prompt templates (`shared://...` + `vars:`) and `--template-dir` override.
	renderedDefault, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", exampleDir, "warm-fixit"})
	})
	if err != nil {
		t.Fatalf("render warm-fixit failed: %v", err)
	}
	for _, want := range []string{
		"Work in repository `owner/advanced-app`",
		"oldest open issue labeled `agent-fixit`",
		"Run `go test ./...`",
		"Name the branch by this repository's own conventions.",
	} {
		if !strings.Contains(renderedDefault, want) {
			t.Errorf("rendered warm-fixit missing %q:\n%s", want, renderedDefault)
		}
	}

	overrideRoot := t.TempDir()
	for rel, body := range map[string]string{
		filepath.Join("prompts", "issue-fix.md"): "LOCAL OVERRIDE for {{REPO}} label={{LABEL}} cmd={{TEST_CMD}}\n",
		filepath.Join("prompts", "sweep.md"):     "LOCAL SWEEP OVERRIDE for {{REPO}} focus={{FOCUS}} cmd={{TEST_CMD}}\n",
	} {
		p := filepath.Join(overrideRoot, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	renderedOverride, err := captureStdout(t, func() error {
		return runRender([]string{"--dir", exampleDir, "--template-dir", "shared=" + overrideRoot, "warm-fixit"})
	})
	if err != nil {
		t.Fatalf("render warm-fixit with --template-dir failed: %v", err)
	}
	if !strings.Contains(renderedOverride, "LOCAL OVERRIDE for owner/advanced-app label=agent-fixit cmd=go test ./...") {
		t.Errorf("expected --template-dir override to take effect:\n%s", renderedOverride)
	}

	// 3. Copy examples/advanced/ into a temp workspace pointing triggers-us and triggers-eu
	// at two isolated mock Gemini API servers (separate API keys & base URLs).
	mockUS := newMockGeminiServer("us-secret-key")
	srvUS := httptest.NewServer(mockUS)
	defer srvUS.Close()

	mockEU := newMockGeminiServer("eu-secret-key")
	srvEU := httptest.NewServer(mockEU)
	defer srvEU.Close()

	t.Setenv("GEMINI_US_API_KEY", "us-secret-key")
	t.Setenv("GEMINI_EU_API_KEY", "eu-secret-key")
	t.Setenv("GEMINI_API_BASE_URL", srvUS.URL+"/v1beta")
	t.Setenv("GITHUB_TOKEN", "ghp_advanced_mock")

	tmpRoot := t.TempDir()
	copyTree := func(src, dst string) {
		t.Helper()
		err := filepath.Walk(src, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			rel, err := filepath.Rel(src, path)
			if err != nil {
				return err
			}
			target := filepath.Join(dst, rel)
			if info.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(target, data, 0o644)
		})
		if err != nil {
			t.Fatalf("copyTree %s -> %s: %v", src, dst, err)
		}
	}
	copyTree(exampleRoot, tmpRoot)

	// Rewrite the two explicit base_url lines to the US and EU mock servers.
	tmpFactoryPath := filepath.Join(tmpRoot, ".agent-factory", "factory.yaml")
	rawFactory, err := os.ReadFile(tmpFactoryPath)
	if err != nil {
		t.Fatal(err)
	}
	rewritten := strings.Replace(string(rawFactory), "base_url: https://generativelanguage.googleapis.com/v1beta", "base_url: "+srvUS.URL+"/v1beta", 1)
	rewritten = strings.Replace(rewritten, "base_url: https://generativelanguage.googleapis.com/v1beta", "base_url: "+srvEU.URL+"/v1beta", 1)
	if err := os.WriteFile(tmpFactoryPath, []byte(rewritten), 0o644); err != nil {
		t.Fatal(err)
	}
	tmpFactoryDir := filepath.Join(tmpRoot, ".agent-factory")

	// Provision github-advanced-pat on both isolated accounts.
	for _, prov := range []string{"triggers-us", "triggers-eu"} {
		if _, err := captureStdout(t, func() error {
			return runCredentials([]string{"create", "--dir", tmpFactoryDir, "--provider", prov, "--id", "github-advanced-pat"})
		}); err != nil {
			t.Fatalf("credentials create (%s): %v", prov, err)
		}
	}

	// Reconcile both accounts and verify trigger isolation & idempotent replan.
	applyOut, err := captureStdout(t, func() error {
		return runApply([]string{"--dir", tmpFactoryDir})
	})
	if err != nil {
		t.Fatalf("advanced apply failed: %v\n%s", err, applyOut)
	}
	mockUS.mu.Lock()
	usCount := len(mockUS.triggers)
	mockUS.mu.Unlock()
	mockEU.mu.Lock()
	euCount := len(mockEU.triggers)
	mockEU.mu.Unlock()
	if usCount != 1 || euCount != 1 {
		t.Fatalf("expected 1 trigger per account, got US=%d EU=%d\n%s", usCount, euCount, applyOut)
	}
	if replanOut, err := captureStdout(t, func() error {
		return runPlan([]string{"--dir", tmpFactoryDir, "--detailed-exitcode"})
	}); err != nil {
		t.Fatalf("expected zero-drift replan across multi-account triggers, err=%v\n%s", err, replanOut)
	}

	// status displays both isolated trigger accounts and the direct-exec warm provider.
	statusOut, err := captureStdout(t, func() error {
		return runStatus([]string{"--dir", tmpFactoryDir})
	})
	if err != nil {
		t.Fatalf("advanced status failed: %v\n%s", err, statusOut)
	}
	for _, want := range []string{
		"advanced-app/regional-sweep@triggers-us",
		"advanced-app/regional-sweep@triggers-eu",
		"Provider: interactions-warm (type=gemini-interactions, mode=direct-exec)",
		"advanced-app/warm-fixit",
	} {
		if !strings.Contains(statusOut, want) {
			t.Errorf("advanced status missing %q:\n%s", want, statusOut)
		}
	}

	// 4. Persistent warm sandbox: env warm uses bootstrap + bootstrap_model, then exec reuses environment_id.
	warmIDFile := filepath.Join(t.TempDir(), "warm-env-id")
	warmOut, err := captureStdout(t, func() error {
		return runEnv([]string{"warm", "--dir", tmpFactoryDir, "--provider", "interactions-warm", "--poll-interval", "5ms", "--write-environment-id", warmIDFile, "warm"})
	})
	if err != nil {
		t.Fatalf("env warm failed: %v\n%s", err, warmOut)
	}
	warmIDBytes, err := os.ReadFile(warmIDFile)
	if err != nil || strings.TrimSpace(string(warmIDBytes)) == "" {
		t.Fatalf("expected warm environment_id in file, got %q err=%v", string(warmIDBytes), err)
	}
	warmEnvID := strings.TrimSpace(string(warmIDBytes))

	mockUS.mu.Lock()
	if len(mockUS.createdPayloads) == 0 {
		mockUS.mu.Unlock()
		t.Fatal("expected env warm to POST /interactions")
	}
	warmPayload := mockUS.createdPayloads[len(mockUS.createdPayloads)-1]
	mockUS.mu.Unlock()
	if inputStr, _ := warmPayload["input"].(string); !strings.Contains(inputStr, "git fetch --all --prune && go mod download") {
		t.Errorf("expected bootstrap prompt in env warm payload, got: %q", inputStr)
	}
	if ac, _ := warmPayload["agent_config"].(map[string]any); ac["model"] != "gemini-3.5-flash-lite" {
		t.Errorf("expected bootstrap_model gemini-3.5-flash-lite, got: %v", ac["model"])
	}

	// exec reuses the warmed environment_id.
	execOut, err := captureStdout(t, func() error {
		return runExec([]string{"--dir", tmpFactoryDir, "--poll-interval", "5ms", "--environment-id", warmEnvID, "warm-fixit"})
	})
	if err != nil {
		t.Fatalf("warm exec failed: %v\n%s", err, execOut)
	}
	mockUS.mu.Lock()
	execPayload := mockUS.createdPayloads[len(mockUS.createdPayloads)-1]
	mockUS.mu.Unlock()
	if execPayload["environment"] != warmEnvID {
		t.Errorf("expected exec to reuse warm environment_id %q, got %v", warmEnvID, execPayload["environment"])
	}

	// exec enforces runtime.max_cumulative_tokens (2500000 from warm-fixit.yaml) with no CLI flag override.
	mockUS.mu.Lock()
	mockUS.inProgressTokens = 3_000_000
	mockUS.mu.Unlock()
	_, capErr := captureStdout(t, func() error {
		return runExec([]string{"--dir", tmpFactoryDir, "--poll-interval", "5ms", "warm-fixit"})
	})
	if capErr == nil || !strings.Contains(capErr.Error(), "max_cumulative_tokens") {
		t.Fatalf("expected YAML max_cumulative_tokens cancellation error, got: %v", capErr)
	}
	mockUS.mu.Lock()
	canceled := len(mockUS.canceledIDs)
	mockUS.inProgressTokens = 0
	mockUS.mu.Unlock()
	if canceled == 0 {
		t.Errorf("expected CancelInteraction to be called when exceeding YAML max_cumulative_tokens")
	}

	// Scoped delete-triggers removes only triggers-us while leaving triggers-eu intact.
	if _, err := captureStdout(t, func() error {
		return runDeleteTriggers([]string{"--dir", tmpFactoryDir, "--provider", "triggers-us"})
	}); err != nil {
		t.Fatalf("delete-triggers triggers-us failed: %v", err)
	}
	mockUS.mu.Lock()
	usAfter := len(mockUS.triggers)
	mockUS.mu.Unlock()
	mockEU.mu.Lock()
	euAfter := len(mockEU.triggers)
	mockEU.mu.Unlock()
	if usAfter != 0 || euAfter != 1 {
		t.Fatalf("expected US=0 EU=1 after scoped delete, got US=%d EU=%d", usAfter, euAfter)
	}

	// 5. Repo-convention branches (`guardrails.branch_root: ""`): result-block-only PR detection in git.
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available in PATH")
	}
	repo := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.Walk(repo, func(path string, info os.FileInfo, err error) error {
			if err == nil && info != nil {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
	})
	copyTree(exampleRoot, repo)
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.local",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
		}
	}
	runGit("init", "-b", "main")
	runGit("add", "-A")
	runGit("commit", "-m", "initial base")

	loadedAdv, err := config.Load(filepath.Join(repo, ".agent-factory"), config.LoadOptions{})
	if err != nil {
		t.Fatalf("Load advanced repo: %v", err)
	}
	var warmAuto config.ResolvedAutomation
	for _, a := range loadedAdv.Automations {
		if a.Name == "warm-fixit" {
			warmAuto = a
			break
		}
	}
	idx := strings.Index(warmAuto.RenderedPrompt, config.ResultBlockMarker)
	end := strings.Index(warmAuto.RenderedPrompt[idx:], "-->")
	resultBlock := warmAuto.RenderedPrompt[idx : idx+end+3]

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 5a. Human PR on a repo-convention branch (`fix/issue-42`) without a result block is skipped.
	runGit("checkout", "-b", "fix/issue-42")
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "app.txt")
	runGit("commit", "-m", "fix issue 42")

	humanBody := filepath.Join(t.TempDir(), "human.md")
	if err := os.WriteFile(humanBody, []byte("Manual human fix for #42.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skipOut, err := captureStdout(t, func() error {
		return runCheckPR([]string{"--base", "main", "--head", "HEAD", "--branch", "fix/issue-42", "--body-file", humanBody, "--no-verify"})
	})
	if err != nil || !strings.Contains(skipOut, "Not an agent PR") {
		t.Fatalf("expected human PR without result block to skip cleanly, err=%v\n%s", err, skipOut)
	}

	// 5b. Agent PR on the same repo-convention branch WITH a result block is matched and passes.
	agentBody := filepath.Join(t.TempDir(), "agent.md")
	if err := os.WriteFile(agentBody, []byte("Automated fix for #42.\n\n"+resultBlock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	passOut, err := captureStdout(t, func() error {
		return runCheckPR([]string{"--base", "main", "--head", "HEAD", "--branch", "fix/issue-42", "--body-file", agentBody, "--no-verify", "--markdown"})
	})
	if err != nil || !strings.Contains(passOut, "All checks passed") {
		t.Fatalf("expected result-block-only agent PR to pass, err=%v\n%s", err, passOut)
	}

	// 5c. Agent PR on repo-convention branch touching a frozen path fails check-pr.
	if err := os.WriteFile(filepath.Join(repo, ".agent-factory", "factory.yaml"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".agent-factory/factory.yaml")
	runGit("commit", "-m", "touch frozen path")
	failOut, err := captureStdout(t, func() error {
		return runCheckPR([]string{"--base", "main", "--head", "HEAD", "--branch", "fix/issue-42", "--body-file", agentBody, "--no-verify"})
	})
	var exitErr2 *exitCodeError
	if !errors.As(err, &exitErr2) || exitErr2.code != 1 || !strings.Contains(failOut, "modifies frozen paths") {
		t.Fatalf("expected frozen path violation on result-block-only PR, err=%v\n%s", err, failOut)
	}
}

// TestIntegrationCheckPRFrozenPathsCannotBeEvadedByDiffFormatting covers changes that
// plain `git diff --name-only` misreports: renames list only the new path, and unusual
// file names are quoted, so neither would match a frozen glob.
func TestIntegrationCheckPRFrozenPathsCannotBeEvadedByDiffFormatting(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, repo string, git func(args ...string))
		want   string
	}{
		{
			name: "rename out of a frozen directory",
			mutate: func(t *testing.T, _ string, git func(args ...string)) {
				git("mv", "verify/smoke.sh", "moved.sh")
			},
			want: "verify/smoke.sh",
		},
		{
			name: "non-ASCII file name",
			mutate: func(t *testing.T, repo string, _ func(args ...string)) {
				if err := os.WriteFile(filepath.Join(repo, "verify", "\u00e9.sh"), []byte("x\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			want: "verify/\u00e9.sh",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := t.TempDir()
			t.Cleanup(func() {
				// Git marks objects read-only, which blocks TempDir removal on Windows.
				_ = filepath.Walk(repo, func(path string, _ os.FileInfo, err error) error {
					if err == nil {
						_ = os.Chmod(path, 0o777)
					}
					return nil
				})
			})
			t.Chdir(repo)
			git := func(args ...string) {
				t.Helper()
				if _, err := gitOutput(repo, args...); err != nil {
					t.Fatal(err)
				}
			}
			for path, content := range map[string]string{
				".agent-factory/factory.yaml": `apiVersion: agent-factory/v1
kind: Factory
metadata: {name: demo, repo: owner/demo, default_branch: main}
providers: {claude: {type: claude-code-schedule}}
defaults: {provider: claude, time_zone: UTC}
guardrails:
  frozen_paths: [verify/**]
`,
				".agent-factory/automations/fix.yaml": `apiVersion: agent-factory/v1
kind: Automation
metadata: {name: fix}
schedule: "0 1 * * *"
prompt: {inline: Fix it.}
`,
				"verify/smoke.sh": "#!/bin/sh\necho one\necho two\nexit 0\n",
			} {
				full := filepath.Join(repo, filepath.FromSlash(path))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			git("init", "-q", "-b", "main")
			git("config", "user.email", "test@example.com")
			git("config", "user.name", "Test")
			git("add", "-A")
			git("commit", "-q", "-m", "base")
			git("checkout", "-q", "-b", "af/fix/1")
			tt.mutate(t, repo, git)
			git("add", "-A")
			git("commit", "-q", "-m", "change")

			out, err := captureStdout(t, func() error {
				return runCheckPR([]string{"--base", "main", "--branch", "af/fix/1"})
			})
			if err == nil {
				t.Fatalf("check-pr passed a frozen-path change:\n%s", out)
			}
			if !strings.Contains(out, "modifies frozen paths: "+tt.want) {
				t.Fatalf("report does not name %q:\n%s", tt.want, out)
			}
		})
	}
}

func TestIntegrationExamplesGame(t *testing.T) {
	dir := filepath.Join("..", "..", "examples", "game", ".agent-factory")
	loaded, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	prompts := map[string]string{}
	for _, a := range loaded.Automations {
		prompts[a.Name] = a.RenderedPrompt
	}
	for name, wants := range map[string][]string{
		"build-slice": {"Make it play first", "### Evidence", "`playtest` writes `.playtest/core-loop.json`"},
		"fixup":       {"already has 2 comments", "--json-out"},
	} {
		for _, want := range wants {
			if !strings.Contains(prompts[name], want) {
				t.Errorf("%s prompt missing %q", name, want)
			}
		}
	}
}

func TestIntegrationCheckPREvidence(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available in PATH")
	}
	repo := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.Walk(repo, func(path string, _ os.FileInfo, err error) error {
			if err == nil {
				_ = os.Chmod(path, 0o777)
			}
			return nil
		})
	})
	t.Chdir(repo)
	git := func(args ...string) {
		t.Helper()
		if _, err := gitOutput(repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(repo, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report := func(state string) string {
		return `{"schema":"agent-factory/playtest-report/v1","status":"completed","final_state":` + state + `}`
	}
	write(".agent-factory/factory.yaml", `apiVersion: agent-factory/v1
kind: Factory
metadata: {name: demo, repo: owner/demo, default_branch: main}
providers: {claude: {type: claude-code-schedule}}
defaults: {provider: claude, time_zone: UTC}
`)
	write(".agent-factory/automations/slice.yaml", `apiVersion: agent-factory/v1
kind: Automation
metadata: {name: slice}
schedule: "0 1 * * *"
prompt: {inline: Build it.}
verify:
  - {name: playtest, run: cp game-state.json report.json}
output:
  evidence:
    - name: core-loop
      type: playtest_report
      verify: playtest
      path: report.json
      assertions: [{op: equals, path: jumps, value: 1}]
`)
	write("game-state.json", report(`{"jumps":0}`))
	git("init", "-q", "-b", "main")
	git("config", "user.email", "test@example.com")
	git("config", "user.name", "Test")
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	body := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(body, []byte("<!-- agent-factory:result\n{\"automation\":\"demo/slice\"}\n-->"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, state, verdict string
		code                 int
		extra                []string
	}{
		{"pass", `{"jumps":1}`, "pass", 0, nil},
		{"fail", `{"jumps":2}`, "fail", 1, nil},
		{"unproven", `{"score":2}`, "needs_review", 3, nil},
		{"unchecked", `{"jumps":3,"jumps2":1}`, "needs_review", 3, []string{"--no-verify"}},
		// The caller names the automation, so the PR body is not needed at all.
		{"named-pass", `{"jumps":1,"n":1}`, "pass", 0, []string{"--automation", "slice", "--body-file", ""}},
		{"named-fail", `{"jumps":2,"n":1}`, "fail", 1, []string{"--automation", "slice", "--body-file", ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			branch := "af/slice/" + tt.name
			git("checkout", "-q", "-f", "-b", branch, "main")
			write("game-state.json", report(tt.state))
			// A forged report committed by the agent must never decide the outcome.
			write("report.json", report(`{"jumps":1}`))
			git("add", "-A")
			git("commit", "-q", "-m", tt.name)

			out := filepath.Join(t.TempDir(), "check.json")
			args := append([]string{"--base", "main", "--branch", branch, "--body-file", body, "--json-out", out}, tt.extra...)
			text, err := captureStdout(t, func() error { return runCheckPR(args) })
			code := 0
			var exitErr *exitCodeError
			if errors.As(err, &exitErr) {
				code = exitErr.code
			} else if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			var got struct{ Verdict string }
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if code != tt.code || got.Verdict != tt.verdict {
				t.Fatalf("got exit %d verdict %q, want %d %q\n%s", code, got.Verdict, tt.code, tt.verdict, text)
			}
		})
	}
}

func TestIntegrationExecResumesInteraction(t *testing.T) {
	mock := newMockGeminiServer("key")
	srv := httptest.NewServer(mock)
	defer srv.Close()
	t.Setenv("GEMINI_API_KEY", "key")

	dir := t.TempDir()
	for path, content := range map[string]string{
		"factory.yaml": `apiVersion: agent-factory/v1
kind: Factory
metadata: {name: demo, repo: owner/demo, default_branch: main}
providers: {g: {type: gemini-interactions, agent: a, model: m, base_url: "` + srv.URL + `/v1beta"}}
defaults: {provider: g, time_zone: UTC, max_total_tokens: 1000, execution_timeout_seconds: 60, max_consecutive_failures: 3, environment: e}
`,
		"environments/e.yaml": `apiVersion: agent-factory/v1
kind: Environment
metadata: {name: e}
sandbox: {type: remote}
`,
		"automations/x.yaml": `apiVersion: agent-factory/v1
kind: Automation
metadata: {name: x}
schedule: "0 1 * * *"
prompt: {inline: Go.}
`,
	} {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := config.Load(dir, config.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	binding := loaded.Automations[0].Providers[0]
	file := filepath.Join(dir, "state", "interaction.json")
	valid := interactionCheckpoint{
		InteractionID: "int-live", Automation: loaded.Automations[0].DisplayName, Provider: "g",
		PromptSHA256: binding.PromptSHA256, StartedAt: time.Now(),
	}
	run := func() (string, error) {
		return captureStdout(t, func() error {
			return runExec([]string{"--dir", dir, "--poll-interval", "1ms", "--interaction-file", file, "x"})
		})
	}
	live := func() {
		mock.interactions["int-live"] = &mockInteraction{resp: gemini.InteractionResponse{ID: "int-live", Status: "in_progress"}}
	}

	tests := []struct {
		name    string
		setup   func()
		created int
		wantErr string
	}{
		{"no checkpoint starts fresh", func() {}, 1, ""},
		{"matching checkpoint resumes", func() { live(); writeInteractionCheckpoint(file, valid) }, 0, ""},
		{"changed prompt starts fresh", func() {
			live()
			cp := valid
			cp.PromptSHA256 = "old"
			writeInteractionCheckpoint(file, cp)
		}, 1, ""},
		{"vanished interaction starts fresh", func() {
			cp := valid
			cp.InteractionID = "int-gone"
			writeInteractionCheckpoint(file, cp)
		}, 1, ""},
		{"expired run is canceled, not repeated", func() {
			live()
			cp := valid
			cp.StartedAt = time.Now().Add(-time.Hour)
			writeInteractionCheckpoint(file, cp)
		}, 0, "timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup()
			before := len(mock.createdPayloads)
			out, err := run()
			if (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q\n%s", err, tt.wantErr, out)
			}
			if got := len(mock.createdPayloads) - before; got != tt.created {
				t.Errorf("created %d interaction(s), want %d\n%s", got, tt.created, out)
			}
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Errorf("checkpoint remains after the interaction ended: %v", err)
			}
		})
	}

	t.Run("corrupt checkpoint does not start a paid run", func(t *testing.T) {
		if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := len(mock.createdPayloads)
		if _, err := run(); err == nil || len(mock.createdPayloads) != before {
			t.Fatalf("err = %v, created %d", err, len(mock.createdPayloads)-before)
		}
	})
}
