package config

import (
	"fmt"
	"sort"
	"strings"
)

// ProviderType identifies a supported execution or scheduling backend.
type ProviderType string

const (
	ProviderTypeGeminiTriggers     ProviderType = "gemini-triggers"
	ProviderTypeGeminiInteractions ProviderType = "gemini-interactions"
	ProviderTypeClaudeCodeSchedule ProviderType = "claude-code-schedule"
	ProviderTypeClaudeCodeAction   ProviderType = "claude-code-action"
)

// DefaultProviderName is the implicit provider key used when factory.yaml uses
// the legacy singular `provider:` field instead of `providers:`.
const DefaultProviderName = "default"

// ProviderCapabilities describes what a provider type requires in YAML and
// which CLI operations it participates in.
type ProviderCapabilities struct {
	ReconcileTriggers bool   // participates in plan/apply/run/status/delete-triggers
	DirectExec        bool   // participates in exec/env-warm/inspect via direct API
	RequiresAgent     bool   // provider.agent is required
	RequiresSandbox   bool   // automation.environment + environments/*.yaml required
	RequiresBudget    bool   // max_total_tokens, execution_timeout_seconds, max_consecutive_failures required
	RequiresModel     bool   // resolved model is required (automation, provider, or defaults)
	MaxTimeoutSeconds int    // max execution_timeout_seconds when set (0 = no provider-specific cap)
	CountsInDailyCap  bool   // counts toward WorstCaseDailyTokens when max_total_tokens > 0
	SupportsAPIKeyEnv bool   // supports provider.api_key_env and provider.base_url
	SupportsRenderDir bool   // supports provider.render_dir for checked-in rendered prompts
	SupportsToolFlags bool   // permissions are enforced per run through CLI flags
	DefaultAPIKeyEnv  string // default API key environment variable name
}

var providerCapabilities = map[ProviderType]ProviderCapabilities{
	ProviderTypeGeminiTriggers: {
		ReconcileTriggers: true,
		DirectExec:        false,
		RequiresAgent:     true,
		RequiresSandbox:   true,
		RequiresBudget:    true,
		RequiresModel:     true,
		MaxTimeoutSeconds: 600,
		CountsInDailyCap:  true,
		SupportsAPIKeyEnv: true,
		DefaultAPIKeyEnv:  "GEMINI_API_KEY",
	},
	ProviderTypeGeminiInteractions: {
		ReconcileTriggers: false,
		DirectExec:        true,
		RequiresAgent:     true,
		RequiresSandbox:   true,
		RequiresBudget:    true,
		RequiresModel:     true,
		MaxTimeoutSeconds: 3600,
		CountsInDailyCap:  true,
		SupportsAPIKeyEnv: true,
		DefaultAPIKeyEnv:  "GEMINI_API_KEY",
	},
	ProviderTypeClaudeCodeSchedule: {
		ReconcileTriggers: false,
		DirectExec:        false,
		RequiresAgent:     false,
		RequiresSandbox:   false,
		RequiresBudget:    false,
		RequiresModel:     false,
		MaxTimeoutSeconds: 0,
		CountsInDailyCap:  false,
		SupportsAPIKeyEnv: false,
		SupportsRenderDir: true,
	},
	ProviderTypeClaudeCodeAction: {
		ReconcileTriggers: false,
		DirectExec:        false,
		RequiresAgent:     false,
		RequiresSandbox:   false,
		RequiresBudget:    false,
		RequiresModel:     false,
		MaxTimeoutSeconds: 0,
		CountsInDailyCap:  false,
		SupportsAPIKeyEnv: false,
		SupportsToolFlags: true,
	},
}

// CapabilitiesFor returns the capability descriptor for a provider type.
func CapabilitiesFor(t ProviderType) (ProviderCapabilities, error) {
	caps, ok := providerCapabilities[t]
	if !ok {
		return ProviderCapabilities{}, fmt.Errorf("unsupported provider type %q (supported: %s)", t, strings.Join(SupportedProviderTypes(), ", "))
	}
	return caps, nil
}

// SupportedProviderTypes returns all registered provider type names in sorted order.
func SupportedProviderTypes() []string {
	out := make([]string, 0, len(providerCapabilities))
	for t := range providerCapabilities {
		out = append(out, string(t))
	}
	sort.Strings(out)
	return out
}

// IsGeminiProvider reports whether the provider type uses the Gemini Developer API.
func (t ProviderType) IsGemini() bool {
	return t == ProviderTypeGeminiTriggers || t == ProviderTypeGeminiInteractions
}
