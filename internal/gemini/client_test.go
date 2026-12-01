package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

