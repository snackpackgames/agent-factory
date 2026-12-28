package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var (
	placeholderRe = regexp.MustCompile(`\{\{([A-Z0-9_]+)\}\}`)
	nameRe        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	envVarNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// LoadOptions customizes how templates and remote refs are resolved.
type LoadOptions struct {
	// TemplateDirs maps template scheme names (e.g. "home") to local directories,
	// overriding URLs declared under factory.yaml's templates map.
	TemplateDirs map[string]string
	// HTTPClient optionally overrides the client used for fetching remote templates.
	HTTPClient *http.Client
}

// Load reads and validates a complete .agent-factory directory.
func Load(factoryDir string, opts LoadOptions) (*LoadedFactory, error) {
	absDir, err := filepath.Abs(factoryDir)
	if err != nil {
		return nil, fmt.Errorf("resolve factory dir: %w", err)
	}

	factoryPath := filepath.Join(absDir, "factory.yaml")
	factory, err := loadYAML[Factory](factoryPath)
	if err != nil {
		return nil, fmt.Errorf("load %s: %w", factoryPath, err)
	}
	providers, defaultProviders, err := validateFactory(factory)
	if err != nil {
		return nil, fmt.Errorf("invalid factory.yaml: %w", err)
	}

	standards, err := resolveStandards(factory.Standards)
	if err != nil {
		return nil, fmt.Errorf("invalid factory.yaml: %w", err)
	}

	declaredCreds := make(map[string]CredentialRef, len(factory.Credentials))
	for _, c := range factory.Credentials {
		if c.ID == "" {
			return nil, fmt.Errorf("invalid factory.yaml: credential entry missing id")
		}
		declaredCreds[c.ID] = c
	}

	needsSandbox := false
	for _, p := range providers {
		if caps, err := CapabilitiesFor(p.Type); err == nil && caps.RequiresSandbox {
			needsSandbox = true
			break
		}
	}

	envs, err := loadEnvironments(filepath.Join(absDir, "environments"), declaredCreds, needsSandbox)
	if err != nil {
		return nil, err
	}

	frozen := factory.Guardrails.FrozenPaths
	if frozen == nil {
		frozen = append([]string(nil), DefaultFrozenPaths...)
	}
	if standards != nil {
		// Tool permissions are only strict if the run they govern cannot edit them.
		frozen = appendMissing(frozen, ClaudeSettingsGlob)
	}
	branchRoot := DefaultBranchRoot
	if factory.Guardrails.BranchRoot != nil {
		branchRoot = strings.TrimSpace(*factory.Guardrails.BranchRoot)
	}

	rctx := resolveContext{
		factoryDir:       absDir,
		factory:          factory,
		providers:        providers,
		defaultProviders: defaultProviders,
		envs:             envs,
		opts:             opts,
		frozen:           frozen,
		branchRoot:       branchRoot,
		standards:        standards,
	}
	automations, err := loadAutomations(rctx)
	if err != nil {
		return nil, err
	}

	lf := &LoadedFactory{
		RootDir:          absDir,
		Factory:          factory,
		Providers:        providers,
		DefaultProviders: defaultProviders,
		Environments:     envs,
		Automations:      automations,
		FrozenPaths:      frozen,
		BranchRoot:       branchRoot,
		HiddenVerify:     factory.Guardrails.HiddenVerify,
		Standards:        standards,
	}
	if err := lintFactory(lf, factory.Guardrails.MaxDailyTokens); err != nil {
		return nil, fmt.Errorf("invalid factory.yaml: %w", err)
	}
	return lf, nil
}

func loadYAML[T any](path string) (T, error) {
	var out T
	raw, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	if err := rejectNullStandards(raw); err != nil {
		return out, err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}

func validateFactory(f Factory) (map[string]ProviderConfig, []string, error) {
	if f.APIVersion != APIVersion {
		return nil, nil, fmt.Errorf("unsupported apiVersion %q (expected %q)", f.APIVersion, APIVersion)
	}
	if f.Kind != "Factory" {
		return nil, nil, fmt.Errorf("unexpected kind %q (expected \"Factory\")", f.Kind)
	}
	if !nameRe.MatchString(f.Metadata.Name) {
		return nil, nil, fmt.Errorf("metadata.name %q must match %s", f.Metadata.Name, nameRe.String())
	}

	providers, err := normalizeProviders(f)
	if err != nil {
		return nil, nil, err
	}
	defaultProviders, err := resolveDefaultProviders(f.Defaults, providers)
	if err != nil {
		return nil, nil, err
	}
	if err := validateGuardrails(f.Guardrails); err != nil {
		return nil, nil, err
	}
	return providers, defaultProviders, nil
}

func normalizeProviders(f Factory) (map[string]ProviderConfig, error) {
	hasSingle := f.Provider != nil
	hasMulti := f.Providers != nil
	if hasSingle && hasMulti {
		return nil, fmt.Errorf("cannot specify both provider and providers (use providers for named entries)")
	}
	if !hasSingle && !hasMulti {
		return nil, fmt.Errorf("provider or providers is required")
	}

	out := make(map[string]ProviderConfig)
	if hasSingle {
		if err := validateProviderConfig("provider", *f.Provider); err != nil {
			return nil, err
		}
		out[DefaultProviderName] = *f.Provider
		return out, nil
	}

	if len(f.Providers) == 0 {
		return nil, fmt.Errorf("providers must define at least one entry")
	}

	keys := sortedProviderKeys(f.Providers)
	for _, name := range keys {
		if !nameRe.MatchString(name) {
			return nil, fmt.Errorf("providers.%s: provider name must match %s", name, nameRe.String())
		}
		cfg := f.Providers[name]
		if err := validateProviderConfig("providers."+name, cfg); err != nil {
			return nil, err
		}
		out[name] = cfg
	}
	return out, nil
}

func validateProviderConfig(field string, p ProviderConfig) error {
	if p.Type == "" {
		return fmt.Errorf("%s.type is required", field)
	}
	caps, err := CapabilitiesFor(p.Type)
	if err != nil {
		return fmt.Errorf("%s.type: %w", field, err)
	}
	agent := strings.TrimSpace(p.Agent)
	if caps.RequiresAgent && agent == "" {
		return fmt.Errorf("%s.agent is required for provider type %q (e.g. antigravity-preview-09-2026)", field, p.Type)
	}
	if !caps.RequiresAgent && agent != "" {
		return fmt.Errorf("%s.agent is not supported for provider type %q", field, p.Type)
	}
	if env := strings.TrimSpace(p.APIKeyEnv); env != "" {
		if !caps.SupportsAPIKeyEnv {
			return fmt.Errorf("%s.api_key_env is not supported for provider type %q", field, p.Type)
		}
		if !envVarNameRe.MatchString(env) {
			return fmt.Errorf("%s.api_key_env %q must be a valid environment variable name", field, env)
		}
	}
	if base := strings.TrimSpace(p.BaseURL); base != "" {
		if !caps.SupportsAPIKeyEnv {
			return fmt.Errorf("%s.base_url is not supported for provider type %q", field, p.Type)
		}
		if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
			return fmt.Errorf("%s.base_url %q must start with http:// or https://", field, base)
		}
	}
	if rd := strings.TrimSpace(p.RenderDir); rd != "" {
		if !caps.SupportsRenderDir {
			return fmt.Errorf("%s.render_dir is not supported for provider type %q", field, p.Type)
		}
		if filepath.IsAbs(rd) || strings.HasPrefix(rd, "/") || strings.HasPrefix(rd, `\`) {
			return fmt.Errorf("%s.render_dir %q must be a repo-relative path", field, rd)
		}
		cleaned := filepath.ToSlash(filepath.Clean(rd))
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return fmt.Errorf("%s.render_dir %q must stay within the repository root", field, rd)
		}
	}
	return nil
}

func resolveProviderSelection(prefix, single string, list []string, providers map[string]ProviderConfig) ([]string, error) {
	single = strings.TrimSpace(single)
	if single != "" && len(list) > 0 {
		if prefix != "" {
			return nil, fmt.Errorf("%s cannot specify both provider and providers", prefix)
		}
		return nil, fmt.Errorf("cannot specify both provider and providers on an automation")
	}
	singleField := "provider"
	listField := "providers"
	if prefix != "" {
		singleField = prefix + ".provider"
		listField = prefix + ".providers"
	}
	if single != "" {
		if _, ok := providers[single]; !ok {
			return nil, fmt.Errorf("%s %q not found in declared providers (%s)", singleField, single, strings.Join(sortedProviderKeys(providers), ", "))
		}
		return []string{single}, nil
	}
	if len(list) > 0 {
		return validateProviderRefList(listField, list, providers)
	}
	return nil, nil
}

func resolveDefaultProviders(d DefaultsConfig, providers map[string]ProviderConfig) ([]string, error) {
	selected, err := resolveProviderSelection("defaults", d.Provider, d.Providers, providers)
	if err != nil {
		return nil, err
	}
	if len(selected) > 0 {
		return selected, nil
	}
	if len(providers) == 1 {
		for name := range providers {
			return []string{name}, nil
		}
	}
	return nil, nil
}

func validateProviderRefList(field string, refs []string, providers map[string]ProviderConfig) ([]string, error) {
	seen := make(map[string]bool, len(refs))
	out := make([]string, 0, len(refs))
	for i, raw := range refs {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, fmt.Errorf("%s[%d] is empty", field, i)
		}
		if _, ok := providers[name]; !ok {
			return nil, fmt.Errorf("%s[%d] references unknown provider %q (declared: %s)", field, i, name, strings.Join(sortedProviderKeys(providers), ", "))
		}
		if seen[name] {
			return nil, fmt.Errorf("%s: duplicate provider %q", field, name)
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

func sortedProviderKeys(m map[string]ProviderConfig) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// SortedProviderNames returns all normalized provider names in deterministic sorted order.
func (lf *LoadedFactory) SortedProviderNames() []string {
	return sortedProviderKeys(lf.Providers)
}

func loadEnvironments(dir string, declaredCreds map[string]CredentialRef, required bool) (map[string]Environment, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !required && os.IsNotExist(err) {
			return map[string]Environment{}, nil
		}
		return nil, fmt.Errorf("read environments dir %s: %w", dir, err)
	}

	envs := make(map[string]Environment)
	for _, entry := range entries {
		if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml")) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		env, err := loadYAML[Environment](path)
		if err != nil {
			return nil, fmt.Errorf("load environment %s: %w", path, err)
		}
		if err := validateEnvironment(env, declaredCreds); err != nil {
			return nil, fmt.Errorf("invalid environment %s: %w", path, err)
		}
		if _, dup := envs[env.Metadata.Name]; dup {
			return nil, fmt.Errorf("duplicate environment name %q", env.Metadata.Name)
		}
		envs[env.Metadata.Name] = env
	}
	if len(envs) == 0 && required {
		return nil, fmt.Errorf("no environment YAML files found in %s", dir)
	}
	return envs, nil
}

func validateEnvironment(e Environment, declaredCreds map[string]CredentialRef) error {
	if e.APIVersion != APIVersion {
		return fmt.Errorf("unsupported apiVersion %q (expected %q)", e.APIVersion, APIVersion)
	}
	if e.Kind != "Environment" {
		return fmt.Errorf("unexpected kind %q (expected \"Environment\")", e.Kind)
	}
	if !nameRe.MatchString(e.Metadata.Name) {
		return fmt.Errorf("metadata.name %q must match %s", e.Metadata.Name, nameRe.String())
	}
	if e.Sandbox.Type == "" {
		return fmt.Errorf("sandbox.type is required (e.g. remote)")
	}
	for i, src := range e.Sandbox.Sources {
		if src.Target == "" || src.Target == "/" {
			return fmt.Errorf("sandbox.sources[%d].target must be a non-root path (got %q)", i, src.Target)
		}
		switch src.Type {
		case "repository", "gcs":
			if src.Source == "" {
				return fmt.Errorf("sandbox.sources[%d].source is required for type %q", i, src.Type)
			}
		case "inline":
			if src.Content == "" {
				return fmt.Errorf("sandbox.sources[%d].content is required for type \"inline\"", i)
			}
		default:
			return fmt.Errorf("sandbox.sources[%d].type %q unsupported (repository|gcs|inline)", i, src.Type)
		}
	}
	if e.Sandbox.Network != nil {
		for i, rule := range e.Sandbox.Network.Allowlist {
			if rule.Domain == "" {
				return fmt.Errorf("sandbox.network.allowlist[%d].domain is required", i)
			}
			if rule.Credential != "" {
				if _, ok := declaredCreds[rule.Credential]; !ok {
					return fmt.Errorf("sandbox.network.allowlist[%d] references undeclared credential %q (declare it in factory.yaml credentials)", i, rule.Credential)
				}
			}
		}
	}
	return nil
}

type resolveContext struct {
	factoryDir       string
	factory          Factory
	providers        map[string]ProviderConfig
	defaultProviders []string
	envs             map[string]Environment
	opts             LoadOptions
	frozen           []string
	branchRoot       string
	standards        *StandardsConfig
}

func loadAutomations(rctx resolveContext) ([]ResolvedAutomation, error) {
	dir := filepath.Join(rctx.factoryDir, "automations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read automations dir %s: %w", dir, err)
	}

	var resolved []ResolvedAutomation
	seen := make(map[string]bool)

	for _, entry := range entries {
		if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".yaml") && !strings.HasSuffix(entry.Name(), ".yml")) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		auto, err := loadYAML[Automation](path)
		if err != nil {
			return nil, fmt.Errorf("load automation %s: %w", path, err)
		}
		ra, err := resolveAutomation(rctx, path, auto)
		if err != nil {
			return nil, fmt.Errorf("invalid automation %s: %w", path, err)
		}
		if seen[ra.Name] {
			return nil, fmt.Errorf("duplicate automation name %q", ra.Name)
		}
		seen[ra.Name] = true
		resolved = append(resolved, ra)
	}

	if len(resolved) == 0 {
		return nil, fmt.Errorf("no automation YAML files found in %s", dir)
	}

	sort.Slice(resolved, func(i, j int) bool {
		return resolved[i].Name < resolved[j].Name
	})
	return resolved, nil
}

func resolveAutomation(rctx resolveContext, autoPath string, auto Automation) (ResolvedAutomation, error) {
	var zero ResolvedAutomation
	factory := rctx.factory
	providers := rctx.providers

	if auto.APIVersion != APIVersion {
		return zero, fmt.Errorf("unsupported apiVersion %q (expected %q)", auto.APIVersion, APIVersion)
	}
	if auto.Kind != "Automation" {
		return zero, fmt.Errorf("unexpected kind %q (expected \"Automation\")", auto.Kind)
	}
	if !nameRe.MatchString(auto.Metadata.Name) {
		return zero, fmt.Errorf("metadata.name %q must match %s", auto.Metadata.Name, nameRe.String())
	}
	runsPerDay, err := RunsPerDay(auto.Schedule)
	if err != nil {
		return zero, fmt.Errorf("invalid schedule %q: %w", auto.Schedule, err)
	}
	if err := validateObjective(auto.Objective); err != nil {
		return zero, err
	}
	if err := validateSteps("verify", auto.Verify); err != nil {
		return zero, err
	}
	if err := validateOutput(auto.Output, auto.Verify); err != nil {
		return zero, err
	}

	providerNames, err := resolveAutomationProviders(auto, rctx.defaultProviders, providers)
	if err != nil {
		return zero, err
	}

	var (
		anyReconcile    bool
		anySandbox      bool
		anyBudget       bool
		triggerBindings int
	)
	for _, pName := range providerNames {
		caps, err := CapabilitiesFor(providers[pName].Type)
		if err != nil {
			return zero, err
		}
		if caps.ReconcileTriggers {
			anyReconcile = true
			triggerBindings++
		}
		if caps.RequiresSandbox {
			anySandbox = true
		}
		if caps.RequiresBudget {
			anyBudget = true
		}
	}

	enabled := true
	if auto.Enabled != nil {
		enabled = *auto.Enabled
	}

	tz := firstNonEmpty(auto.TimeZone, factory.Defaults.TimeZone)
	if tz == "" {
		if anyReconcile || anyBudget {
			return zero, fmt.Errorf("time_zone is required (set on automation or factory defaults)")
		}
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return zero, fmt.Errorf("invalid IANA time_zone %q: %w", tz, err)
	}

	envName := firstNonEmpty(auto.Environment, factory.Defaults.Environment)
	var env Environment
	if anySandbox {
		if envName == "" {
			return zero, fmt.Errorf("environment is required (set on automation or factory defaults)")
		}
		var ok bool
		env, ok = rctx.envs[envName]
		if !ok {
			return zero, fmt.Errorf("environment %q not found in environments/", envName)
		}
	} else if envName != "" {
		if found, ok := rctx.envs[envName]; ok {
			env = found
		} else if strings.TrimSpace(auto.Environment) != "" {
			return zero, fmt.Errorf("environment %q not found in environments/", envName)
		} else {
			envName = ""
		}
	}

	maxTokens := auto.Runtime.MaxTotalTokens
	if maxTokens == 0 {
		maxTokens = factory.Defaults.MaxTotalTokens
	}
	if anyBudget && maxTokens <= 0 {
		return zero, fmt.Errorf("runtime.max_total_tokens must be > 0 (mandatory cost guardrail)")
	}
	if maxTokens < 0 {
		return zero, fmt.Errorf("runtime.max_total_tokens must be >= 0")
	}

	maxCumulative := auto.Runtime.MaxCumulativeTokens
	if maxCumulative == 0 {
		maxCumulative = factory.Defaults.MaxCumulativeTokens
	}
	if maxCumulative < 0 {
		return zero, fmt.Errorf("runtime.max_cumulative_tokens must be >= 0")
	}

	timeout := auto.Runtime.ExecutionTimeoutSeconds
	if timeout == 0 {
		timeout = factory.Defaults.ExecutionTimeoutSeconds
	}
	if timeout < 0 {
		return zero, fmt.Errorf("runtime.execution_timeout_seconds must be >= 0")
	}

	maxFailures := auto.Runtime.MaxConsecutiveFailures
	if maxFailures == 0 {
		maxFailures = factory.Defaults.MaxConsecutiveFailures
	}
	if anyBudget && maxFailures <= 0 {
		return zero, fmt.Errorf("runtime.max_consecutive_failures must be > 0")
	}
	if maxFailures < 0 {
		return zero, fmt.Errorf("runtime.max_consecutive_failures must be >= 0")
	}

	sourcePrompt, err := renderPrompt(rctx.factoryDir, filepath.Dir(autoPath), factory, auto.Prompt, rctx.opts)
	if err != nil {
		return zero, fmt.Errorf("prompt: %w", err)
	}
	sourceSum := sha256.Sum256([]byte(sourcePrompt))
	sourceSHA := hex.EncodeToString(sourceSum[:])

	baseDisplayName := fmt.Sprintf("%s/%s", factory.Metadata.Name, auto.Metadata.Name)
	ra := ResolvedAutomation{
		DisplayName:             baseDisplayName,
		Name:                    auto.Metadata.Name,
		Description:             auto.Metadata.Description,
		Enabled:                 enabled,
		Schedule:                strings.TrimSpace(auto.Schedule),
		TimeZone:                tz,
		ProviderNames:           providerNames,
		MaxTotalTokens:          maxTokens,
		MaxCumulativeTokens:     maxCumulative,
		ExecutionTimeoutSeconds: timeout,
		MaxConsecutiveFailures:  maxFailures,
		EnvironmentName:         envName,
		Environment:             env,
		SourcePromptSHA256:      sourceSHA,
		Objective:               auto.Objective,
		Verify:                  auto.Verify,
		RunsPerDay:              runsPerDay,
	}
	if rctx.branchRoot != "" {
		ra.BranchPrefix = rctx.branchRoot + auto.Metadata.Name + "/"
	}
	if auto.Output != nil {
		ra.OutputArtifacts = auto.Output.Artifacts
		ra.Evidence = auto.Output.Evidence
	}
	bound := make([]ProviderConfig, len(providerNames))
	for i, pName := range providerNames {
		bound[i] = providers[pName]
	}
	ra.Permissions, err = resolvePermissions(factory.Defaults.Permissions, auto.Permissions, rctx.standards, rctx.frozen, bound)
	if err != nil {
		return zero, err
	}

	// The contract is opt-in: automations without objective/verify/output get no contract,
	// even with standards on, because some update an existing PR instead of opening one.
	ra.HasContract = auto.Objective != nil || len(auto.Verify) > 0 || auto.Output != nil

	bindings := make([]ProviderBinding, 0, len(providerNames))
	for _, pName := range providerNames {
		pCfg := providers[pName]
		caps, err := CapabilitiesFor(pCfg.Type)
		if err != nil {
			return zero, err
		}
		model := firstNonEmpty(auto.Runtime.Model, pCfg.Model, factory.Defaults.Model)
		if caps.RequiresModel && model == "" {
			return zero, fmt.Errorf("runtime.model is required (set on automation, provider %q, or factory defaults)", pName)
		}
		if caps.MaxTimeoutSeconds > 0 {
			if timeout <= 0 || timeout > caps.MaxTimeoutSeconds {
				return zero, fmt.Errorf("runtime.execution_timeout_seconds must be between 1 and %d for provider %q (%s) (got %d)", caps.MaxTimeoutSeconds, pName, pCfg.Type, timeout)
			}
		}

		bindingDisplay := baseDisplayName
		if triggerBindings > 1 && caps.ReconcileTriggers {
			bindingDisplay = fmt.Sprintf("%s@%s", baseDisplayName, pName)
		}

		promptText := sourcePrompt
		if rctx.standards != nil {
			promptText += RenderStandards(*rctx.standards, firstNonEmpty(factory.Metadata.DefaultBranch, "main"))
		}
		if ra.HasContract {
			raForContract := ra
			raForContract.Model = model
			promptText += RenderContract(factory.Metadata.Name, raForContract, rctx.frozen)
		}
		sum := sha256.Sum256([]byte(promptText))
		toolFlags := ""
		if caps.SupportsToolFlags {
			toolFlags = claudeArgs(model, ra.Permissions)
		}

		bindings = append(bindings, ProviderBinding{
			ProviderName:   pName,
			Provider:       pCfg,
			DisplayName:    bindingDisplay,
			Agent:          pCfg.Agent,
			Model:          model,
			RenderedPrompt: promptText,
			PromptSHA256:   hex.EncodeToString(sum[:]),
			ClaudeArgs:     toolFlags,
		})
	}

	ra.Providers = bindings
	ra.ProviderName = bindings[0].ProviderName
	ra.Agent = bindings[0].Agent
	ra.Model = bindings[0].Model
	ra.RenderedPrompt = bindings[0].RenderedPrompt
	ra.PromptSHA256 = bindings[0].PromptSHA256
	return ra, nil
}

func resolveAutomationProviders(auto Automation, defaultProviders []string, providers map[string]ProviderConfig) ([]string, error) {
	selected, err := resolveProviderSelection("", auto.Provider, auto.Providers, providers)
	if err != nil {
		return nil, err
	}
	if len(selected) > 0 {
		return selected, nil
	}
	if len(defaultProviders) > 0 {
		return append([]string(nil), defaultProviders...), nil
	}
	return nil, fmt.Errorf("provider is required (set provider or providers on automation, or defaults.provider/defaults.providers in factory.yaml)")
}

func renderPrompt(
	factoryDir string,
	autoDir string,
	factory Factory,
	cfg PromptConfig,
	opts LoadOptions,
) (string, error) {
	sourcesSet := 0
	if cfg.Inline != "" {
		sourcesSet++
	}
	if cfg.File != "" {
		sourcesSet++
	}
	if cfg.Template != "" {
		sourcesSet++
	}
	if sourcesSet != 1 {
		return "", fmt.Errorf("specify exactly one of prompt.inline, prompt.file, or prompt.template")
	}

	var raw string
	switch {
	case cfg.Inline != "":
		raw = cfg.Inline
	case cfg.File != "":
		text, err := readLocalFile(cfg.File, autoDir, factoryDir)
		if err != nil {
			return "", err
		}
		raw = text
	case cfg.Template != "":
		text, err := resolveTemplate(cfg.Template, factoryDir, factory.Templates, opts)
		if err != nil {
			return "", err
		}
		raw = text
	}

	if len(cfg.Vars) > 0 || placeholderRe.MatchString(raw) {
		var missing []string
		rendered := placeholderRe.ReplaceAllStringFunc(raw, func(match string) string {
			sub := placeholderRe.FindStringSubmatch(match)
			key := sub[1]
			val, ok := cfg.Vars[key]
			if !ok {
				missing = append(missing, key)
				return match
			}
			return val
		})
		if len(missing) > 0 {
			sort.Strings(missing)
			return "", fmt.Errorf("missing prompt.vars for placeholders: %s", strings.Join(missing, ", "))
		}
		raw = rendered
	}

	if strings.TrimSpace(raw) == "" {
		return "", fmt.Errorf("rendered prompt is empty")
	}
	return raw, nil
}

func readLocalFile(ref string, dirs ...string) (string, error) {
	if filepath.IsAbs(ref) {
		b, err := os.ReadFile(ref)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", ref, err)
		}
		return string(b), nil
	}
	for _, d := range dirs {
		p := filepath.Join(d, ref)
		if b, err := os.ReadFile(p); err == nil {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("file %q not found under %v", ref, dirs)
}

func resolveTemplate(
	ref string,
	factoryDir string,
	registry map[string]string,
	opts LoadOptions,
) (string, error) {
	// Direct HTTPS URL
	if strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "http://") {
		return fetchURL(ref, opts.HTTPClient)
	}

	// Named scheme like "home://prompts/implement-routine.template.md"
	if idx := strings.Index(ref, "://"); idx > 0 {
		scheme := ref[:idx]
		rel := strings.TrimPrefix(ref[idx+3:], "/")
		if localBase, ok := opts.TemplateDirs[scheme]; ok && localBase != "" {
			full := filepath.Join(localBase, filepath.FromSlash(rel))
			b, err := os.ReadFile(full)
			if err != nil {
				return "", fmt.Errorf("read local template override %s: %w", full, err)
			}
			return string(b), nil
		}
		base, ok := registry[scheme]
		if !ok || base == "" {
			return "", fmt.Errorf("template scheme %q not configured in factory.yaml templates or --template-dir", scheme)
		}
		if strings.HasPrefix(base, "https://") || strings.HasPrefix(base, "http://") {
			url := strings.TrimRight(base, "/") + "/" + rel
			return fetchURL(url, opts.HTTPClient)
		}
		basePath := base
		if !filepath.IsAbs(basePath) {
			basePath = filepath.Join(factoryDir, basePath)
		}
		full := filepath.Join(basePath, filepath.FromSlash(rel))
		b, err := os.ReadFile(full)
		if err != nil {
			return "", fmt.Errorf("read template %s: %w", full, err)
		}
		return string(b), nil
	}

	// Plain relative/absolute file path
	return readLocalFile(ref, factoryDir)
}

func fetchURL(url string, client *http.Client) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("fetch template %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch template %s: HTTP %d", url, resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read template %s: %w", url, err)
	}
	return string(body), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
