package config

// APIVersion is the supported declarative schema version.
const APIVersion = "agent-factory/v1"

// Factory represents .agent-factory/factory.yaml.
type Factory struct {
	APIVersion  string            `yaml:"apiVersion"`
	Kind        string            `yaml:"kind"`
	Metadata    FactoryMetadata   `yaml:"metadata"`
	Provider    ProviderConfig    `yaml:"provider"`
	Defaults    DefaultsConfig    `yaml:"defaults"`
	Templates   map[string]string `yaml:"templates,omitempty"`
	Credentials []CredentialRef   `yaml:"credentials,omitempty"`
}

type FactoryMetadata struct {
	Name          string `yaml:"name"`
	Repo          string `yaml:"repo"`
	DefaultBranch string `yaml:"default_branch"`
}

type ProviderConfig struct {
	Type  string `yaml:"type"`  // "gemini-triggers"
	Agent string `yaml:"agent"` // e.g. "antigravity-preview-09-2026"
}

type DefaultsConfig struct {
	TimeZone                string `yaml:"time_zone"`
	Model                   string `yaml:"model"`
	MaxTotalTokens          int64  `yaml:"max_total_tokens"`
	MaxCumulativeTokens     int64  `yaml:"max_cumulative_tokens,omitempty"`
	ExecutionTimeoutSeconds int    `yaml:"execution_timeout_seconds"`
	MaxConsecutiveFailures  int    `yaml:"max_consecutive_failures"`
	Environment             string `yaml:"environment"`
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
	Environment string             `yaml:"environment,omitempty"`
	Runtime     RuntimeConfig      `yaml:"runtime,omitempty"`
	Prompt      PromptConfig       `yaml:"prompt"`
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

// ResolvedAutomation is a fully validated, merged, and rendered automation ready for planning/applying.
type ResolvedAutomation struct {
	DisplayName             string
	Name                    string
	Description             string
	Enabled                 bool
	Schedule                string
	TimeZone                string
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
}

// LoadedFactory holds the full validated factory graph.
type LoadedFactory struct {
	RootDir      string
	Factory      Factory
	Environments map[string]Environment
	Automations  []ResolvedAutomation
}
