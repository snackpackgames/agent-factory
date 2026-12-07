// Package provider handles client resolution, backend grouping, and
// capability-based routing across named providers declared in factory.yaml.
package provider

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
)

// DefaultGeminiAPIKeyEnv is the default environment variable for Gemini API keys.
const DefaultGeminiAPIKeyEnv = "GEMINI_API_KEY"

// DefaultGeminiBaseURLEnv is the optional environment variable overriding the Gemini API base URL.
const DefaultGeminiBaseURLEnv = "GEMINI_API_BASE_URL"

// BackendKey uniquely identifies a remote provider endpoint and credential source.
// Named providers sharing a BackendKey share the same live trigger/credential namespace.
type BackendKey struct {
	Type      config.ProviderType
	APIKeyEnv string
	BaseURL   string
}

// NamedProvider pairs a provider's declared name with its configuration.
type NamedProvider struct {
	Name   string
	Config config.ProviderConfig
}

// ResolveAPIKeyEnv returns the effective API key env var name for a provider config.
func ResolveAPIKeyEnv(cfg config.ProviderConfig) string {
	if v := strings.TrimSpace(cfg.APIKeyEnv); v != "" {
		return v
	}
	if caps, err := config.CapabilitiesFor(cfg.Type); err == nil && caps.DefaultAPIKeyEnv != "" {
		return caps.DefaultAPIKeyEnv
	}
	return DefaultGeminiAPIKeyEnv
}

// ResolveBaseURL returns the effective API base URL for a Gemini provider config.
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

// HasMultipleBackends reports whether bindings target more than one remote account/endpoint.
func HasMultipleBackends(bindings []config.ProviderBinding) bool {
	if len(bindings) <= 1 {
		return false
	}
	first := ResolveBackendKey(bindings[0].Provider)
	for _, b := range bindings[1:] {
		if ResolveBackendKey(b.Provider) != first {
			return true
		}
	}
	return false
}

// NewGeminiClient constructs a *gemini.Client using a provider's configured API key env and base URL.
func NewGeminiClient(providerName string, cfg config.ProviderConfig) (*gemini.Client, error) {
	if cfg.Type != "" && !cfg.Type.IsGemini() {
		return nil, fmt.Errorf("provider %q has type %q, which does not use the Gemini API", providerName, cfg.Type)
	}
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
		caps, err := config.CapabilitiesFor(cfg.Type)
		if err != nil {
			return nil, err
		}
		if !caps.ReconcileTriggers {
			return nil, fmt.Errorf("provider %q has type %q, which does not use Gemini Triggers (%s)", filter, cfg.Type, nonTriggerHint(cfg.Type))
		}
	}

	byBackend := make(map[BackendKey]*TriggerBackendGroup)
	var order []BackendKey
	for _, name := range loaded.SortedProviderNames() {
		cfg := loaded.Providers[name]
		caps, err := config.CapabilitiesFor(cfg.Type)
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
// When filterProvider is empty, exec automatically selects DirectExec (gemini-interactions) bindings,
// falling back to a single gemini-triggers binding for backwards compatibility.
func SelectExecTargets(auto config.ResolvedAutomation, filterProvider string) ([]config.ProviderBinding, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		b, ok := auto.BindingByProvider(filter)
		if !ok {
			return nil, fmt.Errorf("automation %q is not associated with provider %q (bound providers: %s)",
				auto.Name, filter, strings.Join(auto.ProviderNames, ", "))
		}
		caps, err := config.CapabilitiesFor(b.Provider.Type)
		if err != nil {
			return nil, err
		}
		if !caps.DirectExec && !b.Provider.Type.IsGemini() {
			return nil, fmt.Errorf("provider %q (%s) on automation %q does not support `exec`; use `agent-factory render --provider %s %s`",
				filter, b.Provider.Type, auto.Name, filter, auto.Name)
		}
		return []config.ProviderBinding{b}, nil
	}

	var direct, triggers []config.ProviderBinding
	for _, b := range auto.Providers {
		caps, err := config.CapabilitiesFor(b.Provider.Type)
		if err != nil {
			continue
		}
		if caps.DirectExec {
			direct = append(direct, b)
		} else if caps.ReconcileTriggers {
			triggers = append(triggers, b)
		}
	}
	if len(direct) > 0 {
		return direct, nil
	}
	if len(triggers) == 1 && len(auto.Providers) == 1 {
		return triggers, nil
	}
	if len(triggers) > 0 {
		return nil, fmt.Errorf("automation %q has no direct-exec (gemini-interactions) provider (bound: %s); pass --provider <name> to run a trigger provider directly via Interactions API",
			auto.Name, strings.Join(auto.ProviderNames, ", "))
	}
	return nil, fmt.Errorf("automation %q has no provider that supports `exec` (bound: %s); use `agent-factory render %s` instead",
		auto.Name, strings.Join(auto.ProviderNames, ", "), auto.Name)
}

// SelectRunTargets chooses which trigger-capable provider binding(s) `agent-factory run` should invoke.
func SelectRunTargets(auto config.ResolvedAutomation, filterProvider string) ([]config.ProviderBinding, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		b, ok := auto.BindingByProvider(filter)
		if !ok {
			return nil, fmt.Errorf("automation %q is not associated with provider %q (bound providers: %s)",
				auto.Name, filter, strings.Join(auto.ProviderNames, ", "))
		}
		caps, err := config.CapabilitiesFor(b.Provider.Type)
		if err != nil {
			return nil, err
		}
		if !caps.ReconcileTriggers {
			return nil, fmt.Errorf("provider %q (%s) on automation %q does not support `run` (%s)",
				filter, b.Provider.Type, auto.Name, nonTriggerHint(b.Provider.Type))
		}
		return []config.ProviderBinding{b}, nil
	}

	var targets []config.ProviderBinding
	for _, b := range auto.Providers {
		if caps, err := config.CapabilitiesFor(b.Provider.Type); err == nil && caps.ReconcileTriggers {
			targets = append(targets, b)
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("automation %q has no trigger-capable provider (bound: %s)",
			auto.Name, strings.Join(auto.ProviderNames, ", "))
	}
	return targets, nil
}

// SelectRenderTarget chooses a single provider binding for `agent-factory render <automation>`.
func SelectRenderTarget(auto config.ResolvedAutomation, filterProvider string) (config.ProviderBinding, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		b, ok := auto.BindingByProvider(filter)
		if !ok {
			return config.ProviderBinding{}, fmt.Errorf("automation %q is not associated with provider %q (bound providers: %s)",
				auto.Name, filter, strings.Join(auto.ProviderNames, ", "))
		}
		return b, nil
	}
	if len(auto.Providers) == 1 {
		return auto.Providers[0], nil
	}
	// If all bindings resolve to the same model and prompt, pick the first cleanly;
	// otherwise ask the user to disambiguate with --provider.
	first := auto.Providers[0]
	for _, b := range auto.Providers[1:] {
		if b.Model != first.Model || b.RenderedPrompt != first.RenderedPrompt {
			return config.ProviderBinding{}, fmt.Errorf("automation %q binds to multiple providers with different models/prompts (%s); pass --provider <name>",
				auto.Name, strings.Join(auto.ProviderNames, ", "))
		}
	}
	return first, nil
}

// SelectEnvProvider resolves which named sandbox-capable provider should be used for `env warm`.
// Returns an error rather than guessing when multiple candidate providers exist.
func SelectEnvProvider(loaded *config.LoadedFactory, envName, filterProvider string) (NamedProvider, error) {
	filter := strings.TrimSpace(filterProvider)
	if filter != "" {
		cfg, ok := loaded.Providers[filter]
		if !ok {
			return NamedProvider{}, fmt.Errorf("unknown provider %q (declared: %s)", filter, strings.Join(loaded.SortedProviderNames(), ", "))
		}
		caps, err := config.CapabilitiesFor(cfg.Type)
		if err != nil {
			return NamedProvider{}, err
		}
		if !caps.RequiresSandbox {
			return NamedProvider{}, fmt.Errorf("provider %q (%s) does not use warmable Gemini sandboxes", filter, cfg.Type)
		}
		return NamedProvider{Name: filter, Config: cfg}, nil
	}

	directForEnv := map[string]bool{}
	sandboxForEnv := map[string]bool{}
	for _, a := range loaded.Automations {
		if a.EnvironmentName != envName {
			continue
		}
		for _, b := range a.Providers {
			caps, err := config.CapabilitiesFor(b.Provider.Type)
			if err != nil || !caps.RequiresSandbox {
				continue
			}
			sandboxForEnv[b.ProviderName] = true
			if caps.DirectExec {
				directForEnv[b.ProviderName] = true
			}
		}
	}

	if np, done, err := pickUniqueOrAmbiguous(loaded, directForEnv, envName); done {
		return np, err
	}
	if np, done, err := pickUniqueOrAmbiguous(loaded, sandboxForEnv, envName); done {
		return np, err
	}

	directAll := map[string]bool{}
	sandboxAll := map[string]bool{}
	for _, name := range loaded.SortedProviderNames() {
		caps, err := config.CapabilitiesFor(loaded.Providers[name].Type)
		if err != nil || !caps.RequiresSandbox {
			continue
		}
		sandboxAll[name] = true
		if caps.DirectExec {
			directAll[name] = true
		}
	}
	if np, done, err := pickUniqueOrAmbiguous(loaded, directAll, envName); done {
		return np, err
	}
	if np, done, err := pickUniqueOrAmbiguous(loaded, sandboxAll, envName); done {
		return np, err
	}

	return NamedProvider{}, fmt.Errorf("factory %q has no provider that supports `env warm`", loaded.Factory.Metadata.Name)
}

func pickUniqueOrAmbiguous(loaded *config.LoadedFactory, candidates map[string]bool, envName string) (NamedProvider, bool, error) {
	if len(candidates) == 0 {
		return NamedProvider{}, false, nil
	}
	names := make([]string, 0, len(candidates))
	for n := range candidates {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 1 {
		return NamedProvider{Name: names[0], Config: loaded.Providers[names[0]]}, true, nil
	}
	return NamedProvider{}, true, fmt.Errorf("multiple providers can warm environment %q (%s); pass --provider <name>",
		envName, strings.Join(names, ", "))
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
			if caps, err := config.CapabilitiesFor(b.Provider.Type); err == nil && caps.ReconcileTriggers && allowed[b.ProviderName] {
				owned[b.DisplayName] = true
			}
		}
	}
	return owned
}

func nonTriggerHint(t config.ProviderType) string {
	switch t {
	case config.ProviderTypeGeminiInteractions:
		return "use `agent-factory exec`"
	case config.ProviderTypeClaudeCodeSchedule, config.ProviderTypeClaudeCodeAction:
		return "use `agent-factory render`"
	default:
		return "not trigger-managed"
	}
}
