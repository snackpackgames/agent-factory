package config

// APIVersion is the supported declarative schema version.
const APIVersion = "agent-factory/v1"

// Factory represents .agent-factory/factory.yaml.
type Factory struct {
	APIVersion  string                    `yaml:"apiVersion"`
	Kind        string                    `yaml:"kind"`
	Metadata    FactoryMetadata           `yaml:"metadata"`
	Provider    *ProviderConfig           `yaml:"provider,omitempty"`
	Providers   map[string]ProviderConfig `yaml:"providers,omitempty"`
	Defaults    DefaultsConfig            `yaml:"defaults"`
	Templates   map[string]string         `yaml:"templates,omitempty"`
	Credentials []CredentialRef           `yaml:"credentials,omitempty"`
	Guardrails  GuardrailsConfig          `yaml:"guardrails,omitempty"`
	Standards   *StandardsConfig          `yaml:"standards,omitempty"`
}

// StandardsConfig opts a factory into the engineering standards described in
// docs/standards.md. An empty mapping (`standards: {}`) enables every default.
// Like guardrails, standards are enforced from the PR's base ref.
type StandardsConfig struct {
	// Rules pair each written rule with the command that proves it holds.
	Rules []RuleConfig `yaml:"rules,omitempty"`
	// MaxInstructionLines caps each agent instruction file (default DefaultMaxInstructionLines).
	MaxInstructionLines int `yaml:"max_instruction_lines,omitempty"`
	// InstructionFiles are globs of instruction files (default DefaultInstructionFiles).
	InstructionFiles []string          `yaml:"instruction_files,omitempty"`
	Duplicates       *DuplicatesConfig `yaml:"duplicates,omitempty"`
	// Boundaries fence in the architecture by forbidding imports.
	Boundaries []BoundaryConfig `yaml:"boundaries,omitempty"`
	// MaxAttempts caps how often an agent may retry failing checks (default DefaultMaxAttempts).
	MaxAttempts int `yaml:"max_attempts,omitempty"`
}

// BoundaryConfig forbids files under Paths from importing anything matching DenyImports.
type BoundaryConfig struct {
	Paths       []string `yaml:"paths"`
	DenyImports []string `yaml:"deny_imports"`
	Reason      string   `yaml:"reason,omitempty"`
}

// RuleConfig is a repository rule and the check that enforces it. Run is mandatory:
// a rule nothing can check belongs in documentation, not here.
type RuleConfig struct {
	Name string `yaml:"name"`
	Rule string `yaml:"rule"`
	Run  string `yaml:"run"`
}

// DuplicatesConfig tunes near-duplicate detection on new code.
type DuplicatesConfig struct {
	// Threshold is the similarity in (0, 1] at which new code fails (default DefaultDuplicateThreshold).
	Threshold float64 `yaml:"threshold,omitempty"`
	// MinTokens skips declarations too small to be worth sharing (default DefaultDuplicateMinTokens).
	MinTokens int `yaml:"min_tokens,omitempty"`
	// Exclude adds globs to DefaultDuplicateExclude. Test files are always excluded.
	Exclude []string `yaml:"exclude,omitempty"`
}

// PermissionsConfig lists Claude Code permission rules, e.g. "Read" or "Bash(go test:*)".
type PermissionsConfig struct {
	Allow []string `yaml:"allow,omitempty"`
	Deny  []string `yaml:"deny,omitempty"`
}

// GuardrailsConfig holds factory-wide anchors that agent PRs are checked against.
// They are enforced by `agent-factory check-pr`, which always reads them from the
// PR's base ref so an agent cannot weaken them in the PR under review.
type GuardrailsConfig struct {
	// FrozenPaths are globs (supporting **) an agent PR must not modify.
	// nil means DefaultFrozenPaths; an explicit empty list disables the check.
	FrozenPaths []string `yaml:"frozen_paths,omitempty"`
	// HiddenVerify commands are re-run on every agent PR but never rendered into prompts.
	HiddenVerify []VerifyStep `yaml:"hidden_verify,omitempty"`
	// BranchRoot prefixes every agent branch; each automation gets <root><name>/.
	// nil means DefaultBranchRoot. An explicit "" disables branch prefixes for repos
	// with their own branch conventions; agent PRs are then identified by result block only.
	BranchRoot *string `yaml:"branch_root,omitempty"`
	// MaxDailyTokens optionally caps the factory-wide worst-case token spend per day.
	MaxDailyTokens int64 `yaml:"max_daily_tokens,omitempty"`
}

// VerifyStep is one named shell command that must exit 0.
type VerifyStep struct {
	Name string `yaml:"name" json:"name"`
	Run  string `yaml:"run" json:"run"`
}

type FactoryMetadata struct {
	Name          string `yaml:"name"`
	Repo          string `yaml:"repo"`
	DefaultBranch string `yaml:"default_branch"`
}

type ProviderConfig struct {
	Type      ProviderType `yaml:"type" json:"type"`                                   // "gemini-triggers" | "gemini-interactions" | "claude-code-schedule" | "claude-code-action"
	Agent     string       `yaml:"agent,omitempty" json:"agent,omitempty"`             // required for Gemini providers (e.g. "antigravity-preview-09-2026")
	Model     string       `yaml:"model,omitempty" json:"model,omitempty"`             // optional provider-level default model
	APIKeyEnv string       `yaml:"api_key_env,omitempty" json:"api_key_env,omitempty"` // optional env var name (Gemini default: GEMINI_API_KEY)
	BaseURL   string       `yaml:"base_url,omitempty" json:"base_url,omitempty"`       // optional API base URL override (Gemini)
	RenderDir string       `yaml:"render_dir,omitempty" json:"render_dir,omitempty"`   // optional repo-relative dir for checked-in rendered prompts (claude-code-schedule)
}

type DefaultsConfig struct {
	Provider                string   `yaml:"provider,omitempty"`
	Providers               []string `yaml:"providers,omitempty"`
	TimeZone                string   `yaml:"time_zone"`
	Model                   string   `yaml:"model"`
	MaxTotalTokens          int64    `yaml:"max_total_tokens"`
	MaxCumulativeTokens     int64    `yaml:"max_cumulative_tokens,omitempty"`
	ExecutionTimeoutSeconds int      `yaml:"execution_timeout_seconds"`
	MaxConsecutiveFailures  int      `yaml:"max_consecutive_failures"`
	Environment             string   `yaml:"environment"`
	// Permissions apply to every automation: an automation's allow list replaces
	// this one, and deny lists are combined.
	Permissions *PermissionsConfig `yaml:"permissions,omitempty"`
}

type CredentialRef struct {
	ID          string `yaml:"id"`
	Type        string `yaml:"type"` // "bearer_token" | "oauth2" | "environment_variable"
	Description string `yaml:"description,omitempty"`
}

// Environment represents .agent-factory/environments/<name>.yaml.
type Environment struct {
	APIVersion string              `yaml:"apiVersion"`
	Kind       string              `yaml:"kind"`
	Metadata   EnvironmentMetadata `yaml:"metadata"`
	Sandbox    SandboxConfig       `yaml:"sandbox"`
}

type EnvironmentMetadata struct {
	Name string `yaml:"name"`
}

type SandboxConfig struct {
	Type           string            `yaml:"type"` // "remote"
	Persist        bool              `yaml:"persist,omitempty"`
	Bootstrap      string            `yaml:"bootstrap,omitempty"`
	BootstrapModel string            `yaml:"bootstrap_model,omitempty"`
	Sources        []SourceMount     `yaml:"sources,omitempty"`
	Env            map[string]string `yaml:"env,omitempty"`
	Network        *NetworkConfig    `yaml:"network,omitempty"`
}

type SourceMount struct {
	Type    string `yaml:"type" json:"type"`                           // "repository" | "gcs" | "inline"
	Source  string `yaml:"source,omitempty" json:"source,omitempty"`   // repo URL or GCS URI
	Target  string `yaml:"target" json:"target"`                       // mount target dir/file inside sandbox
	Content string `yaml:"content,omitempty" json:"content,omitempty"` // inline content when type == "inline"
}

type NetworkConfig struct {
	Allowlist []AllowlistRule `yaml:"allowlist,omitempty" json:"allowlist,omitempty"`
}

type AllowlistRule struct {
	Domain     string            `yaml:"domain" json:"domain"`
	Credential string            `yaml:"credential,omitempty" json:"credential,omitempty"`
	Transform  map[string]string `yaml:"transform,omitempty" json:"transform,omitempty"`
}

// Automation represents .agent-factory/automations/<name>.yaml.
type Automation struct {
	APIVersion  string             `yaml:"apiVersion"`
	Kind        string             `yaml:"kind"`
	Metadata    AutomationMetadata `yaml:"metadata"`
	Enabled     *bool              `yaml:"enabled,omitempty"`
	Schedule    string             `yaml:"schedule"`
	TimeZone    string             `yaml:"time_zone,omitempty"`
	Provider    string             `yaml:"provider,omitempty"`
	Providers   []string           `yaml:"providers,omitempty"`
	Environment string             `yaml:"environment,omitempty"`
	Runtime     RuntimeConfig      `yaml:"runtime,omitempty"`
	Prompt      PromptConfig       `yaml:"prompt"`
	Objective   *ObjectiveConfig   `yaml:"objective,omitempty"`
	Verify      []VerifyStep       `yaml:"verify,omitempty"`
	Output      *OutputConfig      `yaml:"output,omitempty"`
	Permissions *PermissionsConfig `yaml:"permissions,omitempty"`
}

// ObjectiveConfig states what the automation is for and what "done" means.
type ObjectiveConfig struct {
	Goal       string   `yaml:"goal" json:"goal"`
	DoneWhen   []string `yaml:"done_when" json:"done_when"`
	OutOfScope []string `yaml:"out_of_scope,omitempty" json:"out_of_scope,omitempty"`
}

// OutputConfig declares what the agent must report in its PR result block.
type OutputConfig struct {
	// Artifacts are keys that must be present and non-empty in the result block's
	// "artifacts" object (e.g. build_url, playtest_video).
	Artifacts []string `yaml:"artifacts,omitempty" json:"artifacts,omitempty"`
	// Evidence is machine-checked: check-pr regenerates each report itself by running
	// the named verify step, then evaluates the assertions declared here.
	Evidence []EvidenceConfig `yaml:"evidence,omitempty" json:"evidence,omitempty"`
}

// EvidenceConfig declares one typed report and what it must prove.
type EvidenceConfig struct {
	Name       string              `yaml:"name" json:"name"`
	Type       string              `yaml:"type" json:"type"`     // "playtest_report"
	Verify     string              `yaml:"verify" json:"verify"` // verify step that writes the report
	Path       string              `yaml:"path" json:"path"`     // repo-relative report path
	Assertions []EvidenceAssertion `yaml:"assertions" json:"assertions"`
}

// EvidenceAssertion is one check against the state or events observed in a report.
type EvidenceAssertion struct {
	Op         string `yaml:"op" json:"op"`                                     // "equals" | "compare" | "delta" | "event_occurred"
	Path       string `yaml:"path,omitempty" json:"path,omitempty"`             // dot-separated state field
	Comparison string `yaml:"comparison,omitempty" json:"comparison,omitempty"` // "eq" | "lt" | "lte" | "gt" | "gte"
	Value      any    `yaml:"value,omitempty" json:"value,omitempty"`
	Event      string `yaml:"event,omitempty" json:"event,omitempty"`
}

type AutomationMetadata struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
}

type RuntimeConfig struct {
	Model                   string `yaml:"model,omitempty"`
	MaxTotalTokens          int64  `yaml:"max_total_tokens,omitempty"`
	MaxCumulativeTokens     int64  `yaml:"max_cumulative_tokens,omitempty"`
	ExecutionTimeoutSeconds int    `yaml:"execution_timeout_seconds,omitempty"`
	MaxConsecutiveFailures  int    `yaml:"max_consecutive_failures,omitempty"`
}

type PromptConfig struct {
	Inline   string            `yaml:"inline,omitempty"`
	File     string            `yaml:"file,omitempty"`
	Template string            `yaml:"template,omitempty"`
	Vars     map[string]string `yaml:"vars,omitempty"`
}

// ProviderBinding holds the fully resolved execution settings for one
// (automation, provider) pair when an automation runs on one or more named providers.
type ProviderBinding struct {
	ProviderName   string
	Provider       ProviderConfig
	DisplayName    string // "<factory>/<automation>" or "<factory>/<automation>@<provider>" on multi-trigger fan-out
	Agent          string
	Model          string
	RenderedPrompt string
	PromptSHA256   string
	// ClaudeArgs are CLI flags for anthropics/claude-code-action (model and tool
	// permissions). Empty for providers without SupportsToolFlags.
	ClaudeArgs string
}

// ResolvedAutomation is a fully validated, merged, and rendered automation ready for planning/applying.
type ResolvedAutomation struct {
	DisplayName             string
	Name                    string
	Description             string
	Enabled                 bool
	Schedule                string
	TimeZone                string
	ProviderName            string            // primary (first) bound provider name
	ProviderNames           []string          // all bound provider names in declared order
	Providers               []ProviderBinding // resolved per-provider bindings in declared order
	Agent                   string
	Model                   string
	MaxTotalTokens          int64
	MaxCumulativeTokens     int64
	ExecutionTimeoutSeconds int
	MaxConsecutiveFailures  int
	EnvironmentName         string
	Environment             Environment
	RenderedPrompt          string
	PromptSHA256            string

	// SourcePromptSHA256 hashes the prompt before the run contract is appended.
	// It is what agents echo back in their PR result block for provenance.
	SourcePromptSHA256 string
	Objective          *ObjectiveConfig
	Verify             []VerifyStep
	OutputArtifacts    []string
	Evidence           []EvidenceConfig
	// HasContract is true when objective, verify, or output is declared and the
	// run contract was appended to the prompt.
	HasContract bool
	// Permissions are the effective allow and deny lists.
	Permissions PermissionsConfig
	// BranchPrefix is the branch prefix this automation's PRs must use.
	BranchPrefix string
	// RunsPerDay is the worst-case number of scheduled runs on a matching day.
	RunsPerDay int
}

// HasProvider reports whether this automation is associated with the named provider.
func (a ResolvedAutomation) HasProvider(name string) bool {
	for _, p := range a.ProviderNames {
		if p == name {
			return true
		}
	}
	return false
}

// BindingByProvider looks up the resolved provider binding by provider name.
func (a ResolvedAutomation) BindingByProvider(name string) (ProviderBinding, bool) {
	for _, b := range a.Providers {
		if b.ProviderName == name {
			return b, true
		}
	}
	return ProviderBinding{}, false
}

// EffectiveBindings returns a.Providers, or synthesizes a single binding from
// top-level fields when a ResolvedAutomation was constructed directly in tests.
func (a ResolvedAutomation) EffectiveBindings() []ProviderBinding {
	if len(a.Providers) > 0 {
		return a.Providers
	}
	return []ProviderBinding{{
		ProviderName:   a.ProviderName,
		DisplayName:    a.DisplayName,
		Agent:          a.Agent,
		Model:          a.Model,
		RenderedPrompt: a.RenderedPrompt,
		PromptSHA256:   a.PromptSHA256,
	}}
}

// UniqueModels returns all distinct non-empty models declared across this automation's bindings.
func (a ResolvedAutomation) UniqueModels() []string {
	seen := make(map[string]bool)
	var models []string
	for _, b := range a.Providers {
		if b.Model != "" && !seen[b.Model] {
			seen[b.Model] = true
			models = append(models, b.Model)
		}
	}
	if len(models) == 0 && a.Model != "" {
		models = append(models, a.Model)
	}
	return models
}

// LoadedFactory holds the full validated factory graph.
type LoadedFactory struct {
	RootDir          string
	Factory          Factory
	Providers        map[string]ProviderConfig // normalized map of all providers (legacy singular provider -> "default")
	DefaultProviders []string                  // effective default provider name(s) for automations
	Environments     map[string]Environment
	Automations      []ResolvedAutomation

	// FrozenPaths, BranchRoot, and HiddenVerify are the effective guardrails.
	FrozenPaths  []string
	BranchRoot   string
	HiddenVerify []VerifyStep
	// Standards is nil unless factory.yaml declares standards; defaults are filled in.
	Standards *StandardsConfig
	// WorstCaseDailyTokens sums RunsPerDay * MaxTotalTokens across enabled automation provider bindings.
	WorstCaseDailyTokens int64
	// Warnings are non-fatal findings (fatal under `validate --strict`).
	Warnings []string
}
