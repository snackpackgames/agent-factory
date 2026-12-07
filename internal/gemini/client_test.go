package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientCRUD(t *testing.T) {
	var sawAPIKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAPIKey = r.Header.Get("x-goog-api-key")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/triggers":
			_ = json.NewEncoder(w).Encode(TriggerListResponse{
				Triggers: []Trigger{{ID: "t1", DisplayName: "ansible/wayfinding", Status: "active"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/triggers":
			var req Trigger
			_ = json.NewDecoder(r.Body).Decode(&req)
			req.ID = "t2"
			req.Status = "active"
			_ = json.NewEncoder(w).Encode(req)
		case r.Method == http.MethodPost && r.URL.Path == "/credentials":
			var req Credential
			_ = json.NewDecoder(r.Body).Decode(&req)
			req.Token = ""
			req.Status = "active"
			_ = json.NewEncoder(w).Encode(req)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient("test-key-123")
	c.BaseURL = srv.URL
	c.HTTPClient = srv.Client()

	ctx := context.Background()
	triggers, err := c.ListTriggers(ctx)
	if err != nil {
		t.Fatalf("ListTriggers: %v", err)
	}
	if sawAPIKey != "test-key-123" {
		t.Errorf("x-goog-api-key = %q, want test-key-123", sawAPIKey)
	}
	if len(triggers) != 1 || triggers[0].ID != "t1" {
		t.Fatalf("unexpected triggers: %+v", triggers)
	}

	created, err := c.CreateTrigger(ctx, Trigger{DisplayName: "ansible/implement", Schedule: "0 2 * * *", TimeZone: "UTC"})
	if err != nil || created.ID != "t2" {
		t.Fatalf("CreateTrigger: %+v, err=%v", created, err)
	}

	cred, err := c.CreateCredential(ctx, Credential{ID: "gh-pat", Type: "bearer_token", Token: "secret"})
	if err != nil || cred.ID != "gh-pat" || cred.Token != "" {
		t.Fatalf("CreateCredential: %+v, err=%v", cred, err)
	}
}

func TestTriggerWireDecoding(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantEnv   map[string]string
		wantInput string
	}{
		{
			name: "env as array of name/value objects and input as string",
			raw: `{
				"id": "trg-1",
				"display_name": "ansible/implement",
				"interaction": {
					"agent": "antigravity-preview-09-2026",
					"input": "hello world",
					"environment": {
						"type": "remote",
						"env": [
							{"name": "GIT_AUTHOR_NAME", "value": "Ansible Nightly Agent"},
							{"key": "GIT_AUTHOR_EMAIL", "value": "ansible@example.com"}
						]
					}
				}
			}`,
			wantEnv: map[string]string{
				"GIT_AUTHOR_NAME":  "Ansible Nightly Agent",
				"GIT_AUTHOR_EMAIL": "ansible@example.com",
			},
			wantInput: "hello world",
		},
		{
			name: "env as array of KEY=VAL strings",
			raw: `{
				"id": "trg-2",
				"interaction": {
					"input": [{"type": "text", "text": "prompt body"}],
					"environment": {
						"type": "remote",
						"env": ["FOO=bar=baz", "EMPTY="]
					}
				}
			}`,
			wantEnv: map[string]string{
				"FOO":   "bar=baz",
				"EMPTY": "",
			},
			wantInput: "prompt body",
		},
		{
			name: "env as object with string and EnvVar object values",
			raw: `{
				"id": "trg-3",
				"interaction": {
					"input": {"type": "text", "text": "single part"},
					"environment": {
						"type": "remote",
						"env": {
							"PLAIN": "123",
							"WRAPPED": {"value": "abc"}
						}
					}
				}
			}`,
			wantEnv: map[string]string{
				"PLAIN":   "123",
				"WRAPPED": "abc",
			},
			wantInput: "single part",
		},
		{
			name: "env as array of single-key EnvVar maps (live Gemini Triggers response)",
			raw: `{
				"id": "trg-4",
				"interaction": {
					"input": [{"type": "text", "text": "live trigger"}],
					"environment": {
						"type": "remote",
						"env": [
							{"GIT_AUTHOR_NAME": {"value": "Ansible Nightly Agent"}},
							{"GIT_AUTHOR_EMAIL": {"value": "ansible-agent@snackpackgames.local"}}
						]
					}
				}
			}`,
			wantEnv: map[string]string{
				"GIT_AUTHOR_NAME":  "Ansible Nightly Agent",
				"GIT_AUTHOR_EMAIL": "ansible-agent@snackpackgames.local",
			},
			wantInput: "live trigger",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got Trigger
			if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
				t.Fatalf("unmarshal failed: %v", err)
			}
			if len(got.Interaction.Input) != 1 || got.Interaction.Input[0].Text != tc.wantInput {
				t.Fatalf("input = %+v, want %q", got.Interaction.Input, tc.wantInput)
			}
			if len(got.Interaction.Environment.Env) != len(tc.wantEnv) {
				t.Fatalf("env = %+v, want %+v", got.Interaction.Environment.Env, tc.wantEnv)
			}
			for k, want := range tc.wantEnv {
				if got.Interaction.Environment.Env[k] != want {
					t.Errorf("env[%q] = %q, want %q", k, got.Interaction.Environment.Env[k], want)
				}
			}
		})
	}
}

func TestInteractionResponseExtractText(t *testing.T) {
	r1 := InteractionResponse{OutputText: "Direct output"}
	if got := r1.ExtractText(); got != "Direct output" {
		t.Errorf("OutputText = %q", got)
	}
	r2 := InteractionResponse{
		Steps: []InteractionStep{
			{Type: "code_execution_call"},
			{Type: "model_output", Content: []InputPart{{Type: "text", Text: "Step summary"}}},
		},
	}
	if got := r2.ExtractText(); got != "Step summary" {
		t.Errorf("Steps text = %q", got)
	}
}

func TestCredentialPrefixSerialization(t *testing.T) {
	cDefault := Credential{ID: "a", Type: "bearer_token", Token: "tok"}
	b, err := json.Marshal(cDefault)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["prefix"]; ok {
		t.Errorf("expected nil Prefix to be omitted, got %s", string(b))
	}

	basic := "Basic"
	cBasic := Credential{ID: "b", Type: "bearer_token", Token: "b64", Prefix: &basic}
	b, err = json.Marshal(cBasic)
	if err != nil {
		t.Fatal(err)
	}
	m = nil
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["prefix"] != "Basic" {
		t.Errorf("prefix = %v, want Basic", m["prefix"])
	}

	empty := ""
	cNone := Credential{ID: "c", Type: "bearer_token", Token: "raw", HeaderName: "x-api-key", Prefix: &empty}
	b, err = json.Marshal(cNone)
	if err != nil {
		t.Fatal(err)
	}
	m = nil
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	v, ok := m["prefix"]
	if !ok || v != "" {
		t.Errorf("expected explicit empty prefix, got %s", string(b))
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, v any) *http.Response {
	var body []byte
	if v != nil {
		body, _ = json.Marshal(v)
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(bytes.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}
}

func TestClientAllMethodsPaginationAndErrors(t *testing.T) {
	var calls []string
	c := NewClient("key-xyz")
	c.BaseURL = "https://mock.gemini.invalid/v1beta"
	c.HTTPClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("x-goog-api-key") != "key-xyz" {
				t.Errorf("unexpected api key header %q", r.Header.Get("x-goog-api-key"))
			}
			calls = append(calls, r.Method+" "+r.URL.RequestURI())
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1beta/triggers":
				if r.URL.Query().Get("page_token") == "p2" {
					return jsonResp(200, TriggerListResponse{Triggers: []Trigger{{ID: "t2", DisplayName: "f/b"}}}), nil
				}
				return jsonResp(200, TriggerListResponse{
					Triggers:      []Trigger{{ID: "t1", DisplayName: "f/a"}},
					NextPageToken: "p2",
				}), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v1beta/triggers/t1":
				return jsonResp(200, map[string]any{"id": "t1", "status": "active"}), nil
			case r.Method == http.MethodPatch && r.URL.Path == "/v1beta/triggers/t1":
				return jsonResp(200, Trigger{ID: "t1", Status: "paused"}), nil
			case r.Method == http.MethodDelete && r.URL.Path == "/v1beta/triggers/t1":
				return jsonResp(204, nil), nil
			case r.Method == http.MethodPost && r.URL.Path == "/v1beta/triggers/t1/executions":
				return jsonResp(200, TriggerExecution{ID: "ex-1", Status: "running"}), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v1beta/triggers/t1/executions":
				return jsonResp(200, TriggerExecutionListResponse{TriggerExecutions: []TriggerExecution{{ID: "ex-1", Status: "succeeded"}}}), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v1beta/triggers/t2/executions":
				return jsonResp(200, TriggerExecutionListResponse{Executions: []TriggerExecution{{ID: "ex-2", Status: "failed"}}}), nil
			case r.Method == http.MethodPost && r.URL.Path == "/v1beta/interactions":
				return jsonResp(200, InteractionResponse{ID: "int-1", Status: "queued", EnvironmentID: "env-1"}), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v1beta/interactions/int-1":
				return jsonResp(200, InteractionResponse{
					ID:      "int-1",
					Status:  "completed",
					Outputs: []InputPart{{Type: "text", Text: "Done from outputs"}},
					Usage:   &InteractionUsage{TotalTokens: 42},
				}), nil
			case r.Method == http.MethodPost && r.URL.Path == "/v1beta/interactions/int-1/cancel":
				return jsonResp(200, nil), nil
			case r.Method == http.MethodGet && r.URL.Path == "/v1beta/credentials":
				if r.URL.Query().Get("page_token") == "c2" {
					return jsonResp(200, CredentialListResponse{Credentials: []Credential{{ID: "cred-2"}}}), nil
				}
				return jsonResp(200, CredentialListResponse{Credentials: []Credential{{ID: "cred-1"}}, NextPageToken: "c2"}), nil
			case r.Method == http.MethodPatch && r.URL.Path == "/v1beta/credentials/cred-1":
				return jsonResp(200, Credential{ID: "cred-1", Status: "active"}), nil
			case r.Method == http.MethodDelete && r.URL.Path == "/v1beta/credentials/cred-1":
				return jsonResp(204, nil), nil
			default:
				return &http.Response{
					StatusCode: 404,
					Body:       io.NopCloser(strings.NewReader("missing resource")),
					Header:     make(http.Header),
				}, nil
			}
		}),
	}

	ctx := context.Background()

	trigs, err := c.ListTriggers(ctx)
	if err != nil || len(trigs) != 2 || trigs[0].ID != "t1" || trigs[1].ID != "t2" {
		t.Fatalf("ListTriggers pagination = %+v, err=%v", trigs, err)
	}
	if raw, err := c.GetTriggerRaw(ctx, "t1"); err != nil || raw["id"] != "t1" {
		t.Fatalf("GetTriggerRaw = %+v, err=%v", raw, err)
	}
	if upd, err := c.UpdateTrigger(ctx, "t1", map[string]any{"status": "paused"}); err != nil || upd.Status != "paused" {
		t.Fatalf("UpdateTrigger = %+v, err=%v", upd, err)
	}
	if err := c.DeleteTrigger(ctx, "t1"); err != nil {
		t.Fatalf("DeleteTrigger: %v", err)
	}
	if ex, err := c.RunTrigger(ctx, "t1"); err != nil || ex.ID != "ex-1" {
		t.Fatalf("RunTrigger = %+v, err=%v", ex, err)
	}
	if exs, err := c.ListTriggerExecutions(ctx, "t1"); err != nil || len(exs) != 1 || exs[0].ID != "ex-1" {
		t.Fatalf("ListTriggerExecutions(t1) = %+v, err=%v", exs, err)
	}
	if exs, err := c.ListTriggerExecutions(ctx, "t2"); err != nil || len(exs) != 1 || exs[0].ID != "ex-2" {
		t.Fatalf("ListTriggerExecutions(t2) = %+v, err=%v", exs, err)
	}
	if inter, err := c.CreateInteraction(ctx, map[string]any{"input": "hi"}); err != nil || inter.ID != "int-1" {
		t.Fatalf("CreateInteraction = %+v, err=%v", inter, err)
	}
	inter, err := c.GetInteraction(ctx, "int-1")
	if err != nil || inter.ExtractText() != "Done from outputs" {
		t.Fatalf("GetInteraction = %+v, err=%v", inter, err)
	}
	if raw, err := c.GetInteractionRaw(ctx, "int-1"); err != nil || raw["id"] != "int-1" {
		t.Fatalf("GetInteractionRaw = %+v, err=%v", raw, err)
	}
	if err := c.CancelInteraction(ctx, "int-1"); err != nil {
		t.Fatalf("CancelInteraction: %v", err)
	}
	creds, err := c.ListCredentials(ctx)
	if err != nil || len(creds) != 2 {
		t.Fatalf("ListCredentials pagination = %+v, err=%v", creds, err)
	}
	if rot, err := c.RotateCredential(ctx, "cred-1", "bearer_token", "newtok"); err != nil || rot.ID != "cred-1" {
		t.Fatalf("RotateCredential = %+v, err=%v", rot, err)
	}
	if err := c.DeleteCredential(ctx, "cred-1"); err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}

	// Non-2xx returns structured *APIError.
	_, err = c.GetInteraction(ctx, "unknown")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 404 || !strings.Contains(apiErr.Error(), "HTTP 404") {
		t.Fatalf("expected 404 *APIError, got: %v", err)
	}
}
