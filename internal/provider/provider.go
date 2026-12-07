// Package provider defines the extensible provider abstraction, capability
// registry, client instantiation, and multi-provider routing helpers.
package provider

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
)

// DefaultGeminiAPIKeyEnv is the default environment variable for Gemini API keys.
const DefaultGeminiAPIKeyEnv = "GEMINI_API_KEY"

// DefaultGeminiBaseURLEnv is the optional environment variable overriding the Gemini API base URL.
const DefaultGeminiBaseURLEnv = "GEMINI_API_BASE_URL"

// Capabilities describes what operations a provider type supports.
type Capabilities struct {
	ReconcileTriggers bool // supports plan/apply/run/status/delete-triggers
	DirectExec        bool // supports exec/env-warm/inspect
	MaxTimeoutSeconds int
	RequiresAgent     bool
}

var registry = map[string]Capabilities{
	config.ProviderTypeGeminiTriggers: {
		ReconcileTriggers: true,
		DirectExec:        true,
		MaxTimeoutSeconds: 600,
		RequiresAgent:     true,
	},
	config.ProviderTypeGeminiInteractions: {
		ReconcileTriggers: false,
		DirectExec:        true,
		MaxTimeoutSeconds: 3600,
		RequiresAgent:     true,
	},
}

// CapabilitiesFor returns the capability descriptor for a provider type.
func CapabilitiesFor(providerType string) (Capabilities, error) {
	caps, ok := registry[providerType]
	if !ok {
		return Capabilities{}, fmt.Errorf("unsupported provider type %q", providerType)
	}
	return caps, nil
}

// BackendKey uniquely identifies a remote provider endpoint and credential source.
// Named providers sharing a BackendKey share the same live trigger/credential namespace.
type BackendKey struct {
	Type      string
	APIKeyEnv string
	BaseURL   string
}

// NamedProvider pairs a provider's declared name with its configuration.
type NamedProvider struct {
	Name   string
	Config config.ProviderConfig
}

// TriggerProvider abstracts trigger reconciliation and invocation backends.
type TriggerProvider interface {
	Name() string
	Config() config.ProviderConfig
	BackendKey() BackendKey
	ListTriggers(ctx context.Context) ([]gemini.Trigger, error)
	GetTriggerRaw(ctx context.Context, id string) (map[string]any, error)
	CreateTrigger(ctx context.Context, t gemini.Trigger) (gemini.Trigger, error)
	UpdateTrigger(ctx context.Context, id string, patch map[string]any) (gemini.Trigger, error)
	DeleteTrigger(ctx context.Context, id string) error
	RunTrigger(ctx context.Context, id string) (gemini.TriggerExecution, error)
	ListTriggerExecutions(ctx context.Context, id string) ([]gemini.TriggerExecution, error)
	ListCredentials(ctx context.Context) ([]gemini.Credential, error)
	GetInteraction(ctx context.Context, id string) (gemini.InteractionResponse, error)
}

// InteractionProvider abstracts direct background interaction execution backends.
type InteractionProvider interface {
	Name() string
	Config() config.ProviderConfig
	BackendKey() BackendKey
	CreateInteraction(ctx context.Context, payload map[string]any) (gemini.InteractionResponse, error)
	GetInteraction(ctx context.Context, id string) (gemini.InteractionResponse, error)
	GetInteractionRaw(ctx context.Context, id string) (map[string]any, error)
	CancelInteraction(ctx context.Context, id string) error
	ListCredentials(ctx context.Context) ([]gemini.Credential, error)
}

// GeminiProvider adapts *gemini.Client to TriggerProvider and InteractionProvider.
type GeminiProvider struct {
	*gemini.Client
	name   string
	cfg    config.ProviderConfig
	key    BackendKey
}

func (g *GeminiProvider) Name() string                  { return g.name }
func (g *GeminiProvider) Config() config.ProviderConfig { return g.cfg }
func (g *GeminiProvider) BackendKey() BackendKey        { return g.key }

// ResolveAPIKeyEnv returns the effective API key env var name for a provider config.
func ResolveAPIKeyEnv(cfg config.ProviderConfig) string {
	if v := strings.TrimSpace(cfg.APIKeyEnv); v != "" {
		return v
	}
	return DefaultGeminiAPIKeyEnv
}

// ResolveBaseURL returns the effective API base URL for a provider config.
func ResolveBaseURL(cfg config.ProviderConfig) string {
	if v := strings.TrimSpace(cfg.BaseURL); v != "" {
		return strings.TrimRight(v, "/")
	}
	if v := strings.TrimSpace(os.Getenv(DefaultGeminiBaseURLEnv)); v != "" {
		return strings.TrimRight(v, "/")
	}
	return strings.TrimRight(gemini.DefaultBaseURL, "/")
}

// ResolveBackendKey computes the deduplication key for a provider's remote account/endpoint.
func ResolveBackendKey(cfg config.ProviderConfig) BackendKey {
	return BackendKey{
		Type:      cfg.Type,
		APIKeyEnv: ResolveAPIKeyEnv(cfg),
		BaseURL:   ResolveBaseURL(cfg),
	}
}

// NewGeminiClient constructs a *gemini.Client using a provider's configured API key env and base URL.
func NewGeminiClient(providerName string, cfg config.ProviderConfig) (*gemini.Client, error) {
	envName := ResolveAPIKeyEnv(cfg)
	key := strings.TrimSpace(os.Getenv(envName))
	if key == "" {
		if providerName != "" {
			return nil, fmt.Errorf("provider %q requires environment variable %s to be set", providerName, envName)
		}
		return nil, fmt.Errorf("%s environment variable is required", envName)
	}
	c := gemini.NewClient(key)
	c.BaseURL = ResolveBaseURL(cfg)
	return c, nil
}

// NewGeminiProvider builds a named GeminiProvider implementing TriggerProvider and InteractionProvider.
func NewGeminiProvider(name string, cfg config.ProviderConfig) (*GeminiProvider, error) {
	client, err := NewGeminiClient(name, cfg)
	if err != nil {
		return nil, err
	}
	return &GeminiProvider{
		Client: client,
		name:   name,
		cfg:    cfg,
		key:    ResolveBackendKey(cfg),
	}, nil
}

// TriggerBackendGroup groups trigger-capable named providers that share the same
// remote backend (API key env + base URL) so reconciliation and orphan detection
// see the full set of factory-owned triggers on that account.
type TriggerBackendGroup struct {
	Backend          BackendKey
	ProviderNames    []string // providers to reconcile in this pass (narrowed by --provider)
	AllProviderNames []string // all trigger providers sharing this backend (for orphan safety)
	PrimaryProvider  string
	PrimaryConfig    config.ProviderConfig
}

// SelectTriggerBackends returns the deduplicated list of trigger-capable backends
// for a factory, optionally filtered to a single named provider.
func SelectTriggerBackends(loaded *config.LoadedFactory, filterProvider string) ([]TriggerBackendGroup, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		cfg, ok := loaded.Providers[filter]
		if !ok {
			return nil, fmt.Errorf("unknown provider %q (declared: %s)", filter, strings.Join(loaded.SortedProviderNames(), ", "))
		}
		caps, err := CapabilitiesFor(cfg.Type)
		if err != nil {
			return nil, err
		}
		if !caps.ReconcileTriggers {
			return nil, fmt.Errorf("provider %q has type %q, which does not use Gemini Triggers (use `agent-factory exec` for %s)", filter, cfg.Type, cfg.Type)
		}
	}

	byBackend := make(map[BackendKey]*TriggerBackendGroup)
	var order []BackendKey
	for _, name := range loaded.SortedProviderNames() {
		cfg := loaded.Providers[name]
		caps, err := CapabilitiesFor(cfg.Type)
		if err != nil || !caps.ReconcileTriggers {
			continue
		}
		bk := ResolveBackendKey(cfg)
		grp, exists := byBackend[bk]
		if !exists {
			grp = &TriggerBackendGroup{
				Backend:         bk,
				PrimaryProvider: name,
				PrimaryConfig:   cfg,
			}
			byBackend[bk] = grp
			order = append(order, bk)
		}
		grp.AllProviderNames = append(grp.AllProviderNames, name)
		if filter == "" || filter == name {
			grp.ProviderNames = append(grp.ProviderNames, name)
		}
	}

	var out []TriggerBackendGroup
	for _, bk := range order {
		grp := byBackend[bk]
		if len(grp.ProviderNames) == 0 {
			continue
		}
		if filter != "" {
			grp.PrimaryProvider = filter
			grp.PrimaryConfig = loaded.Providers[filter]
		}
		out = append(out, *grp)
	}
	return out, nil
}

// SelectExecTargets chooses which provider binding(s) `agent-factory exec` should run for an automation.
// When filterProvider is empty and the automation binds to both trigger and interactions providers,
// exec automatically routes to the gemini-interactions binding(s).
func SelectExecTargets(auto config.ResolvedAutomation, filterProvider string) ([]config.ProviderBinding, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		for _, b := range auto.Providers {
			if b.ProviderName == filter {
				return []config.ProviderBinding{b}, nil
			}
		}
		return nil, fmt.Errorf("automation %q is not associated with provider %q (bound providers: %s)",
			auto.Name, filter, strings.Join(auto.ProviderNames, ", "))
	}

	if len(auto.Providers) <= 1 {
		return auto.Providers, nil
	}

	var interactions []config.ProviderBinding
	for _, b := range auto.Providers {
		if b.Provider.Type == config.ProviderTypeGeminiInteractions {
			interactions = append(interactions, b)
		}
	}
	if len(interactions) > 0 {
		return interactions, nil
	}
	return auto.Providers, nil
}

// SelectRunTargets chooses which trigger-capable provider binding(s) `agent-factory run` should invoke.
func SelectRunTargets(auto config.ResolvedAutomation, filterProvider string) ([]config.ProviderBinding, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		for _, b := range auto.Providers {
			if b.ProviderName == filter {
				caps, err := CapabilitiesFor(b.Provider.Type)
				if err != nil {
					return nil, err
				}
				if !caps.ReconcileTriggers {
					return nil, fmt.Errorf("provider %q (%s) on automation %q does not support `run`; use `agent-factory exec --provider %s %s`",
						filter, b.Provider.Type, auto.Name, filter, auto.Name)
				}
				return []config.ProviderBinding{b}, nil
			}
		}
		return nil, fmt.Errorf("automation %q is not associated with provider %q (bound providers: %s)",
			auto.Name, filter, strings.Join(auto.ProviderNames, ", "))
	}

	var targets []config.ProviderBinding
	for _, b := range auto.Providers {
		if caps, err := CapabilitiesFor(b.Provider.Type); err == nil && caps.ReconcileTriggers {
			targets = append(targets, b)
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("automation %q has no trigger-capable provider (bound: %s); use `agent-factory exec %s` instead",
			auto.Name, strings.Join(auto.ProviderNames, ", "), auto.Name)
	}
	return targets, nil
}

// SelectEnvProvider resolves which named provider should be used for `env warm`.
func SelectEnvProvider(loaded *config.LoadedFactory, envName, filterProvider string) (NamedProvider, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		cfg, ok := loaded.Providers[filter]
		if !ok {
			return NamedProvider{}, fmt.Errorf("unknown provider %q (declared: %s)", filter, strings.Join(loaded.SortedProviderNames(), ", "))
		}
		return NamedProvider{Name: filter, Config: cfg}, nil
	}

	names := loaded.SortedProviderNames()
	if len(names) == 1 {
		return NamedProvider{Name: names[0], Config: loaded.Providers[names[0]]}, nil
	}

	// Prefer a unique gemini-interactions provider bound to automations using this environment.
	interForEnv := make(map[string]bool)
	anyForEnv := make(map[string]bool)
	for _, a := range loaded.Automations {
		if a.EnvironmentName != envName {
			continue
		}
		for _, b := range a.Providers {
			anyForEnv[b.ProviderName] = true
			if b.Provider.Type == config.ProviderTypeGeminiInteractions {
				interForEnv[b.ProviderName] = true
			}
		}
	}
	if len(interForEnv) == 1 {
		for n := range interForEnv {
			return NamedProvider{Name: n, Config: loaded.Providers[n]}, nil
		}
	}
	if len(anyForEnv) == 1 {
		for n := range anyForEnv {
			return NamedProvider{Name: n, Config: loaded.Providers[n]}, nil
		}
	}

	// Next, check if there is a single gemini-interactions provider in the factory.
	var interAll []string
	for _, n := range names {
		if loaded.Providers[n].Type == config.ProviderTypeGeminiInteractions {
			interAll = append(interAll, n)
		}
	}
	if len(interAll) == 1 {
		return NamedProvider{Name: interAll[0], Config: loaded.Providers[interAll[0]]}, nil
	}

	// Next, check if factory defaults name a single provider.
	if len(loaded.DefaultProviders) == 1 {
		n := loaded.DefaultProviders[0]
		return NamedProvider{Name: n, Config: loaded.Providers[n]}, nil
	}

	return NamedProvider{}, fmt.Errorf("multiple providers declared (%s); pass --provider <name> to select which provider to warm environment %q with",
		strings.Join(names, ", "), envName)
}

// SelectProviders returns either the single filtered provider or all declared providers in sorted order.
func SelectProviders(loaded *config.LoadedFactory, filterProvider string) ([]NamedProvider, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		cfg, ok := loaded.Providers[filter]
		if !ok {
			return nil, fmt.Errorf("unknown provider %q (declared: %s)", filter, strings.Join(loaded.SortedProviderNames(), ", "))
		}
		return []NamedProvider{{Name: filter, Config: cfg}}, nil
	}
	names := loaded.SortedProviderNames()
	out := make([]NamedProvider, 0, len(names))
	for _, n := range names {
		out = append(out, NamedProvider{Name: n, Config: loaded.Providers[n]})
	}
	return out, nil
}

// CollectOwnedTriggerNames returns all trigger DisplayNames belonging to the given provider names.
func CollectOwnedTriggerNames(loaded *config.LoadedFactory, providerNames []string) map[string]bool {
	allowed := make(map[string]bool, len(providerNames))
	for _, n := range providerNames {
		allowed[n] = true
	}
	owned := make(map[string]bool)
	for _, a := range loaded.Automations {
		for _, b := range a.Providers {
			if b.Provider.Type == config.ProviderTypeGeminiTriggers && allowed[b.ProviderName] {
				owned[b.DisplayName] = true
			}
		}
	}
	return owned
}
