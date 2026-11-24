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
