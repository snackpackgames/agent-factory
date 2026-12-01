package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

const DefaultBaseURL = "https://generativelanguage.googleapis.com/v1beta"

// Client talks to the Gemini Developer API v1beta Triggers and Credentials endpoints.
type Client struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

func NewClient(apiKey string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		APIKey:  apiKey,
		HTTPClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// Trigger mirrors the Gemini API v1beta Trigger resource.
type Trigger struct {
	ID                      string             `json:"id,omitempty"`
	DisplayName             string             `json:"display_name"`
	Schedule                string             `json:"schedule"`
	TimeZone                string             `json:"time_zone"`
	Status                  string             `json:"status,omitempty"` // "active" | "paused" | "disabled"
	NextRunTime             string             `json:"next_run_time,omitempty"`
	ConsecutiveFailureCount int                `json:"consecutive_failure_count,omitempty"`
	MaxConsecutiveFailures  int                `json:"max_consecutive_failures,omitempty"`
	ExecutionTimeoutSeconds int                `json:"execution_timeout_seconds,omitempty"`
	Interaction             InteractionRequest `json:"interaction"`
}

type InteractionRequest struct {
	Agent       string          `json:"agent"`
	AgentConfig AgentConfig     `json:"agent_config"`
	Input       InputParts      `json:"input"`
	Environment EnvironmentSpec `json:"environment"`
}

type AgentConfig struct {
	Type           string `json:"type"`
	Model          string `json:"model,omitempty"`
	MaxTotalTokens string `json:"max_total_tokens,omitempty"`
}

type InputPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// InputParts marshals as []InputPart and unmarshals from either []InputPart,
// a single InputPart object, or a plain JSON string.
type InputParts []InputPart

func (p InputParts) MarshalJSON() ([]byte, error) {
	return json.Marshal([]InputPart(p))
}

func (p *InputParts) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*p = nil
		return nil
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*p = InputParts{{Type: "text", Text: s}}
		return nil
	case '{':
		var one InputPart
		if err := json.Unmarshal(trimmed, &one); err != nil {
			return err
		}
		*p = InputParts{one}
		return nil
	default:
		var list []InputPart
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		*p = InputParts(list)
		return nil
	}
}

// EnvMap marshals as a plain JSON object (map[string]string) and unmarshals
// from any representation returned by Gemini API:
//   - {"KEY": "VAL"}
//   - {"KEY": {"value": "VAL"}} or {"KEY": {"credential": "ID"}}
//   - [{"name": "KEY", "value": "VAL"}] / [{"key": "KEY", "value": "VAL"}]
//   - ["KEY=VAL"]
type EnvMap map[string]string

func (m EnvMap) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string(m))
}

func (m *EnvMap) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*m = nil
		return nil
	}

	out := make(map[string]string)
	switch trimmed[0] {
	case '{':
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return err
		}
		for k, v := range raw {
			vt := bytes.TrimSpace(v)
			if len(vt) == 0 || bytes.Equal(vt, []byte("null")) {
				continue
			}
			if vt[0] == '"' {
				var s string
				if err := json.Unmarshal(vt, &s); err != nil {
					return err
				}
				out[k] = s
				continue
			}
			var obj struct {
				Value      string `json:"value"`
				Credential string `json:"credential"`
			}
			if err := json.Unmarshal(vt, &obj); err != nil {
				return err
			}
			if obj.Value != "" {
				out[k] = obj.Value
			} else if obj.Credential != "" {
				out[k] = obj.Credential
			}
		}
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return err
		}
		for _, item := range items {
			it := bytes.TrimSpace(item)
			if len(it) == 0 || bytes.Equal(it, []byte("null")) {
				continue
			}
			if it[0] == '"' {
				var s string
				if err := json.Unmarshal(it, &s); err != nil {
					return err
				}
				if k, v, ok := strings.Cut(s, "="); ok && k != "" {
					out[k] = v
				}
				continue
			}
			var kv struct {
				Name       string `json:"name"`
				Key        string `json:"key"`
				Value      string `json:"value"`
				Credential string `json:"credential"`
			}
			if err := json.Unmarshal(it, &kv); err != nil {
				return err
			}
			k := kv.Name
			if k == "" {
				k = kv.Key
			}
			if k != "" {
				if kv.Value != "" {
					out[k] = kv.Value
				} else if kv.Credential != "" {
					out[k] = kv.Credential
				} else {
					out[k] = ""
				}
				continue
			}
			// Fallback for Gemini's [{"VAR_NAME": {"value": "..."}}] array-of-maps format.
			var single map[string]json.RawMessage
			if err := json.Unmarshal(it, &single); err == nil {
				for sk, sv := range single {
					svt := bytes.TrimSpace(sv)
					if len(svt) == 0 || bytes.Equal(svt, []byte("null")) {
						continue
					}
					if svt[0] == '"' {
						var s string
						if err := json.Unmarshal(svt, &s); err == nil {
							out[sk] = s
						}
						continue
					}
					var obj struct {
						Value      string `json:"value"`
						Credential string `json:"credential"`
					}
					if err := json.Unmarshal(svt, &obj); err == nil {
						if obj.Value != "" {
							out[sk] = obj.Value
						} else if obj.Credential != "" {
							out[sk] = obj.Credential
						}
					}
				}
			}
		}
	default:
		return fmt.Errorf("unexpected JSON for env: %s", string(trimmed))
	}

	if len(out) == 0 {
		*m = nil
		return nil
	}
	*m = EnvMap(out)
	return nil
}

type EnvironmentSpec struct {
	Type    string                `json:"type"`
	Sources []config.SourceMount  `json:"sources,omitempty"`
	Env     EnvMap                `json:"env,omitempty"`
	Network *config.NetworkConfig `json:"network,omitempty"`
}

type TriggerListResponse struct {
	Triggers      []Trigger `json:"triggers"`
	NextPageToken string    `json:"next_page_token,omitempty"`
}

type TriggerExecution struct {
	ID            string `json:"id,omitempty"`
	Status        string `json:"status,omitempty"`
	InteractionID string `json:"interaction_id,omitempty"`
	EnvironmentID string `json:"environment_id,omitempty"`
	StartTime     string `json:"start_time,omitempty"`
	EndTime       string `json:"end_time,omitempty"`
	Error         string `json:"error,omitempty"`
}

type TriggerExecutionListResponse struct {
	TriggerExecutions []TriggerExecution `json:"trigger_executions,omitempty"`
	Executions        []TriggerExecution `json:"executions,omitempty"`
	NextPageToken     string             `json:"next_page_token,omitempty"`
}

// InteractionUsage mirrors token usage returned by GET /v1beta/interactions/{id}.
type InteractionUsage struct {
	TotalInputTokens   int64 `json:"total_input_tokens,omitempty"`
	TotalCachedTokens  int64 `json:"total_cached_tokens,omitempty"`
	TotalOutputTokens  int64 `json:"total_output_tokens,omitempty"`
	TotalThoughtTokens int64 `json:"total_thought_tokens,omitempty"`
	TotalTokens        int64 `json:"total_tokens,omitempty"`
}

// InteractionStep mirrors one step entry in GET /v1beta/interactions/{id}.
type InteractionStep struct {
	Type    string      `json:"type,omitempty"`
	Content []InputPart `json:"content,omitempty"`
}

// InteractionResponse is a projection of /v1beta/interactions responses.
type InteractionResponse struct {
	ID            string            `json:"id,omitempty"`
	Status        string            `json:"status,omitempty"`
	EnvironmentID string            `json:"environment_id,omitempty"`
	OutputText    string            `json:"output_text,omitempty"`
	Outputs       []InputPart       `json:"outputs,omitempty"`
	Steps         []InteractionStep `json:"steps,omitempty"`
	Error         any               `json:"error,omitempty"`
	Errors        []any             `json:"errors,omitempty"`
	Usage         *InteractionUsage `json:"usage,omitempty"`
}

// ExtractText returns the best available final text output from an InteractionResponse.
func (r InteractionResponse) ExtractText() string {
	if s := strings.TrimSpace(r.OutputText); s != "" {
		return s
	}
	var parts []string
	for _, o := range r.Outputs {
		if (o.Type == "text" || o.Type == "") && strings.TrimSpace(o.Text) != "" {
			parts = append(parts, o.Text)
		}
	}
	if len(parts) > 0 {
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	for _, st := range r.Steps {
		if st.Type == "model_output" {
			for _, item := range st.Content {
				if item.Type == "text" && strings.TrimSpace(item.Text) != "" {
					parts = append(parts, item.Text)
				}
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// Credential mirrors the Gemini API v1beta Credential resource.
type Credential struct {
	ID         string  `json:"id,omitempty"`
	Type       string  `json:"type"`
	Token      string  `json:"token,omitempty"`
	HeaderName string  `json:"header_name,omitempty"`
	Prefix     *string `json:"prefix,omitempty"`
	Status     string  `json:"status,omitempty"`
	CreateTime string  `json:"create_time,omitempty"`
	UpdateTime string  `json:"update_time,omitempty"`
}

type CredentialListResponse struct {
	Credentials   []Credential `json:"credentials"`
	NextPageToken string       `json:"next_page_token,omitempty"`
}

// APIError captures non-2xx responses from the Gemini API.
type APIError struct {
	StatusCode int
	Method     string
	URL        string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("gemini api %s %s returned HTTP %d: %s", e.Method, e.URL, e.StatusCode, e.Body)
}

func (c *Client) do(ctx context.Context, method, path string, reqBody any, respBody any) error {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	url := base + path

	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("x-goog-api-key", c.APIKey)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 90 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s: %w", method, url, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read response %s %s: %w", method, url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{
			StatusCode: resp.StatusCode,
			Method:     method,
			URL:        url,
			Body:       strings.TrimSpace(string(raw)),
		}
	}
	if respBody != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, respBody); err != nil {
			return fmt.Errorf("decode response %s %s: %w", method, url, err)
		}
	}
	return nil
}

func (c *Client) ListTriggers(ctx context.Context) ([]Trigger, error) {
	var all []Trigger
	pageToken := ""
	for {
		path := "/triggers?page_size=100"
		if pageToken != "" {
			path += "&page_token=" + pageToken
		}
		var page TriggerListResponse
		if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Triggers...)
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	return all, nil
}

func (c *Client) GetTriggerRaw(ctx context.Context, id string) (map[string]any, error) {
	var out map[string]any
	err := c.do(ctx, http.MethodGet, "/triggers/"+id, nil, &out)
	return out, err
}

func (c *Client) CreateTrigger(ctx context.Context, t Trigger) (Trigger, error) {
	var out Trigger
	err := c.do(ctx, http.MethodPost, "/triggers", t, &out)
	return out, err
}

func (c *Client) UpdateTrigger(ctx context.Context, id string, patch map[string]any) (Trigger, error) {
	var out Trigger
	err := c.do(ctx, http.MethodPatch, "/triggers/"+id, patch, &out)
	return out, err
}

func (c *Client) DeleteTrigger(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/triggers/"+id, nil, nil)
}

func (c *Client) RunTrigger(ctx context.Context, id string) (TriggerExecution, error) {
	var out TriggerExecution
	err := c.do(ctx, http.MethodPost, "/triggers/"+id+"/executions", nil, &out)
	return out, err
}

func (c *Client) ListTriggerExecutions(ctx context.Context, id string) ([]TriggerExecution, error) {
	var out TriggerExecutionListResponse
	err := c.do(ctx, http.MethodGet, "/triggers/"+id+"/executions", nil, &out)
	if len(out.TriggerExecutions) > 0 {
		return out.TriggerExecutions, err
	}
	return out.Executions, err
}

func (c *Client) CreateInteraction(ctx context.Context, payload map[string]any) (InteractionResponse, error) {
	var out InteractionResponse
	err := c.do(ctx, http.MethodPost, "/interactions", payload, &out)
	return out, err
}

func (c *Client) GetInteraction(ctx context.Context, id string) (InteractionResponse, error) {
	var out InteractionResponse
	err := c.do(ctx, http.MethodGet, "/interactions/"+id, nil, &out)
	return out, err
}

func (c *Client) GetInteractionRaw(ctx context.Context, id string) (map[string]any, error) {
	var out map[string]any
	err := c.do(ctx, http.MethodGet, "/interactions/"+id, nil, &out)
	return out, err
}

func (c *Client) CancelInteraction(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/interactions/"+id+"/cancel", nil, nil)
}

func (c *Client) ListCredentials(ctx context.Context) ([]Credential, error) {
	var all []Credential
	pageToken := ""
	for {
		path := "/credentials?page_size=100"
		if pageToken != "" {
			path += "&page_token=" + pageToken
		}
		var page CredentialListResponse
		if err := c.do(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Credentials...)
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	return all, nil
}

func (c *Client) CreateCredential(ctx context.Context, cred Credential) (Credential, error) {
	var out Credential
	err := c.do(ctx, http.MethodPost, "/credentials", cred, &out)
	return out, err
}

func (c *Client) RotateCredential(ctx context.Context, id, credType, token string) (Credential, error) {
	var out Credential
	patch := map[string]any{
		"type":  credType,
		"token": token,
	}
	err := c.do(ctx, http.MethodPatch, "/credentials/"+id, patch, &out)
	return out, err
}

func (c *Client) DeleteCredential(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/credentials/"+id, nil, nil)
}
