package observability

import "github.com/snackpackgames/agent-factory/internal/config"

// DashboardRegistry is dashboard.yaml. Loading and validation live with the dashboard.
type DashboardRegistry struct {
	SchemaVersion           SchemaVersion    `json:"schema_version" yaml:"schema_version"`
	ActionsAllowanceMinutes int64            `json:"actions_allowance_minutes,omitempty" yaml:"actions_allowance_minutes,omitempty"`
	Thresholds              *Thresholds      `json:"thresholds,omitempty" yaml:"thresholds,omitempty"`
	Repos                   []RegistryRepo   `json:"repos" yaml:"repos"`
	Access                  *RegistryRBACSet `json:"access,omitempty" yaml:"access,omitempty"`
}

// RegistryRepo declares one tracked repository.
type RegistryRepo struct {
	Repo                string              `json:"repo" yaml:"repo"`
	Role                RepoRole            `json:"role" yaml:"role"`
	Thresholds          *Thresholds         `json:"thresholds,omitempty" yaml:"thresholds,omitempty"`
	GeminiKeyRef        string              `json:"gemini_key_ref,omitempty" yaml:"gemini_key_ref,omitempty"` // env var name, never a key
	Workflows           []RegistryWorkflow  `json:"workflows,omitempty" yaml:"workflows,omitempty"`
	Routines            []RegistryRoutine   `json:"routines,omitempty" yaml:"routines,omitempty"`
	AgentBranchPatterns []string            `json:"agent_branch_patterns,omitempty" yaml:"agent_branch_patterns,omitempty"`
	CommitAuthorMatch   bool                `json:"commit_author_match,omitempty" yaml:"commit_author_match,omitempty"`
	SafeActions         []RegistrySafeGrant `json:"safe_actions,omitempty" yaml:"safe_actions,omitempty"`
}

// RegistryWorkflow maps a GitHub Actions workflow of an unmigrated repository.
type RegistryWorkflow struct {
	Workflow      string              `json:"workflow" yaml:"workflow"`
	Automation    string              `json:"automation" yaml:"automation"`
	ProviderType  config.ProviderType `json:"provider_type" yaml:"provider_type"`
	AgentStepName string              `json:"agent_step_name,omitempty" yaml:"agent_step_name,omitempty"`
	AgentJobName  string              `json:"agent_job_name,omitempty" yaml:"agent_job_name,omitempty"`
}

// RegistryRoutine maps a Side-Effect-Only Automation.
type RegistryRoutine struct {
	Automation              string `json:"automation" yaml:"automation"`
	Schedule                string `json:"schedule,omitempty" yaml:"schedule,omitempty"`
	ExpectedIntervalSeconds int64  `json:"expected_interval_seconds,omitempty" yaml:"expected_interval_seconds,omitempty"`
}

// RegistrySafeGrant allowlists one Safe Action with fixed inputs.
type RegistrySafeGrant struct {
	Type           ActionType        `json:"type" yaml:"type"`
	Workflow       string            `json:"workflow,omitempty" yaml:"workflow,omitempty"`
	Inputs         map[string]string `json:"inputs,omitempty" yaml:"inputs,omitempty"`
	OptionalInputs []string          `json:"optional_inputs,omitempty" yaml:"optional_inputs,omitempty"`
}

// RegistryRBACSet holds the Viewer and Operator allowlists.
type RegistryRBACSet struct {
	Viewers   []RegistryPrincipal `json:"viewers,omitempty" yaml:"viewers,omitempty"`
	Operators []RegistryPrincipal `json:"operators,omitempty" yaml:"operators,omitempty"`
}

// RegistryPrincipal identifies one maintainer.
type RegistryPrincipal struct {
	GitHubLogin string `json:"github_login" yaml:"github_login"`
	Email       string `json:"email,omitempty" yaml:"email,omitempty"`
}
