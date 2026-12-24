package observability

import (
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

// Slices and maps are always omitempty so documents never carry JSON null.

// TokenUsage is a provider-normalized token count.
type TokenUsage struct {
	InputTokens   int64        `json:"input_tokens"`
	CachedTokens  int64        `json:"cached_tokens"`
	OutputTokens  int64        `json:"output_tokens"`
	ThoughtTokens int64        `json:"thought_tokens"`
	TotalTokens   int64        `json:"total_tokens"`
	PerModel      []ModelUsage `json:"per_model,omitempty"`
}

// ModelUsage is the token count attributed to one model.
type ModelUsage struct {
	Model         string   `json:"model"`
	InputTokens   int64    `json:"input_tokens"`
	CachedTokens  int64    `json:"cached_tokens"`
	OutputTokens  int64    `json:"output_tokens"`
	ThoughtTokens int64    `json:"thought_tokens"`
	TotalTokens   int64    `json:"total_tokens"`
	CostUSD       *CostUSD `json:"cost_usd,omitempty"`
}

// CostUSD is a billing-aware cost. A nil Amount means unmeasured, never $0.00.
type CostUSD struct {
	Amount      *float64    `json:"amount,omitempty"`
	Basis       CostBasis   `json:"basis"`
	BillingMode BillingMode `json:"billing_mode"`
}

// UsageTelemetry is the token usage and cost of one run.
type UsageTelemetry struct {
	TokenUsage
	CostUSD *CostUSD `json:"cost_usd,omitempty"`
}

// CapHit records the cap that stopped a run.
type CapHit struct {
	Kind     CapKind `json:"kind"`
	Limit    float64 `json:"limit"`
	Observed float64 `json:"observed"`
}

// PermissionDenial counts blocked tool calls. It never carries arguments.
type PermissionDenial struct {
	Tool  string `json:"tool"`
	Count int    `json:"count"`
}

// Correlation links a run to its branch, pull requests, and issues.
type Correlation struct {
	BranchName   string `json:"branch_name,omitempty"`
	LinkedPRs    []int  `json:"linked_prs,omitempty"`
	LinkedIssues []int  `json:"linked_issues,omitempty"`
}

// Run is a directly observed execution and always carries a Run Outcome.
type Run struct {
	ID                    string                `json:"id"`
	PreviousAttemptID     string                `json:"previous_attempt_id,omitempty"`
	Repo                  string                `json:"repo"`
	AutomationName        string                `json:"automation_name"`
	ProviderName          string                `json:"provider_name"`
	ProviderType          config.ProviderType   `json:"provider_type"`
	Model                 string                `json:"model,omitempty"`
	Outcome               RunOutcome            `json:"outcome"`
	OutcomeReason         OutcomeReason         `json:"outcome_reason,omitempty"`
	StartedAt             time.Time             `json:"started_at"`
	CompletedAt           *time.Time            `json:"completed_at,omitempty"`
	DurationMS            int64                 `json:"duration_ms,omitempty"`
	CronDelaySeconds      *int64                `json:"cron_delay_seconds,omitempty"` // set only on scheduled runs
	Usage                 *UsageTelemetry       `json:"usage,omitempty"`
	CapHit                *CapHit               `json:"cap_hit,omitempty"`
	PermissionDenials     []PermissionDenial    `json:"permission_denials,omitempty"`
	ErrorSummary          string                `json:"error_summary,omitempty"`
	FailedStep            string                `json:"failed_step,omitempty"`
	Correlation           *Correlation          `json:"correlation,omitempty"`
	CorrelationConfidence CorrelationConfidence `json:"correlation_confidence,omitempty"`
	URL                   string                `json:"url,omitempty"`
	Actions               []ActionDescriptor    `json:"actions,omitempty"`
}

// ObservedSideEffect is an inferred repository footprint. It has no Run Outcome.
type ObservedSideEffect struct {
	ID              string              `json:"id"`
	Repo            string              `json:"repo"`
	Kind            SideEffectKind      `json:"kind"`
	SubjectID       string              `json:"subject_id"`
	AutomationName  string              `json:"automation_name,omitempty"` // empty means unattributed
	ProviderName    string              `json:"provider_name,omitempty"`
	ProviderType    config.ProviderType `json:"provider_type,omitempty"`
	Routine         Routine             `json:"routine,omitempty"`
	DetectionSource DetectionSource     `json:"detection_source"`
	ObservedAt      time.Time           `json:"observed_at"`
	Title           string              `json:"title,omitempty"`
	URL             string              `json:"url,omitempty"`
}

// TimelineEntry is the tagged union of the per-repo timeline.
type TimelineEntry struct {
	Kind       TimelineKind        `json:"kind"`
	At         time.Time           `json:"at"`
	Run        *Run                `json:"run,omitempty"`
	SideEffect *ObservedSideEffect `json:"side_effect,omitempty"`
}

// AutomationStatus is keyed by (repo, automation_name, provider_name).
type AutomationStatus struct {
	Repo                    string              `json:"repo"`
	AutomationName          string              `json:"automation_name"`
	ProviderName            string              `json:"provider_name"`
	ProviderType            config.ProviderType `json:"provider_type"`
	Mode                    ObservabilityMode   `json:"mode"`
	State                   AutomationState     `json:"state"`
	Schedule                string              `json:"schedule,omitempty"`
	TimeZone                string              `json:"time_zone,omitempty"`
	ExpectedIntervalSeconds int64               `json:"expected_interval_seconds,omitempty"`
	NextRunAt               *time.Time          `json:"next_run_at,omitempty"`
	LastActivityAt          *time.Time          `json:"last_activity_at,omitempty"`
	ConsecutiveFailureCount int                 `json:"consecutive_failure_count,omitempty"`
	MaxConsecutiveFailures  int                 `json:"max_consecutive_failures,omitempty"`
	URL                     string              `json:"url,omitempty"`
	Actions                 []ActionDescriptor  `json:"actions,omitempty"`
}

// Blocker is a resolved, possibly cross-repo, issue dependency.
type Blocker struct {
	Repo          string `json:"repo"`
	Number        int    `json:"number"`
	Title         string `json:"title"`
	State         string `json:"state"`
	URL           string `json:"url"`
	IsCrossRepo   bool   `json:"is_cross_repo"`
	IsTrackedRepo bool   `json:"is_tracked_repo"`
}

// ReadyIssue is one open ready-for-agent issue.
type ReadyIssue struct {
	Number        int                `json:"number"`
	Title         string             `json:"title"`
	URL           string             `json:"url,omitempty"`
	Assignees     []string           `json:"assignees,omitempty"`
	LinkedOpenPRs []int              `json:"linked_open_prs,omitempty"`
	BlockedBy     int                `json:"blocked_by,omitempty"`
	Blockers      []Blocker          `json:"blockers,omitempty"`
	CreatedAt     time.Time          `json:"created_at"`
	UpdatedAt     time.Time          `json:"updated_at"`
	ReadySince    *time.Time         `json:"ready_since,omitempty"`
	Actions       []ActionDescriptor `json:"actions,omitempty"`
}

// MergeGateItem is one open agent-authored pull request.
type MergeGateItem struct {
	Number          int                `json:"number"`
	Title           string             `json:"title"`
	URL             string             `json:"url,omitempty"`
	State           MergeGateState     `json:"state"`
	DetectionSource DetectionSource    `json:"detection_source"`
	Routine         Routine            `json:"routine,omitempty"`
	TriageRule      string             `json:"triage_rule,omitempty"`
	CheckState      CheckState         `json:"check_state,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	UpdatedAt       time.Time          `json:"updated_at"`
	Actions         []ActionDescriptor `json:"actions,omitempty"`
}

// QueueState holds the Merge Gate and Ready Queue of a repository.
type QueueState struct {
	MergeGate  []MergeGateItem `json:"merge_gate,omitempty"`
	ReadyQueue []ReadyIssue    `json:"ready_queue,omitempty"`
}

// SourceSyncState is the freshness of one upstream source.
type SourceSyncState struct {
	Source        SyncSource    `json:"source"`
	Status        SyncStatus    `json:"status"`
	LastAttemptAt *time.Time    `json:"last_attempt_at,omitempty"`
	LastSuccessAt *time.Time    `json:"last_success_at,omitempty"`
	ErrorCode     SyncErrorCode `json:"error_code,omitempty"`
	ErrorSummary  string        `json:"error_summary,omitempty"`
}

// ActionsMinutes is the month-to-date billed Actions minutes of a private repo.
type ActionsMinutes struct {
	Month                string `json:"month"` // UTC "YYYY-MM"
	AgentWorkflowMinutes int64  `json:"agent_workflow_minutes"`
	OtherCIMinutes       int64  `json:"other_ci_minutes"`
}

// Thresholds override the default operational thresholds. Zero means default.
type Thresholds struct {
	StuckIssueHours          int `json:"stuck_issue_hours,omitempty" yaml:"stuck_issue_hours,omitempty"`
	CronDelayWarnMinutes     int `json:"cron_delay_warn_minutes,omitempty" yaml:"cron_delay_warn_minutes,omitempty"`
	CronDelayDegradedMinutes int `json:"cron_delay_degraded_minutes,omitempty" yaml:"cron_delay_degraded_minutes,omitempty"`
	UntriagedPRHours         int `json:"untriaged_pr_hours,omitempty" yaml:"untriaged_pr_hours,omitempty"`
	QuietMissedIntervals     int `json:"quiet_missed_intervals,omitempty" yaml:"quiet_missed_intervals,omitempty"`
	QuietUndeclaredHours     int `json:"quiet_undeclared_hours,omitempty" yaml:"quiet_undeclared_hours,omitempty"`
}

// RepoSnapshot is the self-contained state of one tracked repository.
type RepoSnapshot struct {
	SchemaVersion       SchemaVersion        `json:"schema_version"`
	Repo                string               `json:"repo"`
	Role                RepoRole             `json:"role"`
	Visibility          Visibility           `json:"visibility"`
	CapturedAt          time.Time            `json:"captured_at"`
	Health              RepoHealth           `json:"health,omitempty"`
	HasAgentFactory     bool                 `json:"has_agent_factory"`
	HasRunReceipts      bool                 `json:"has_run_receipts"`
	Thresholds          *Thresholds          `json:"thresholds,omitempty"`
	Automations         []AutomationStatus   `json:"automations,omitempty"`
	Runs                []Run                `json:"runs,omitempty"`
	ObservedSideEffects []ObservedSideEffect `json:"observed_side_effects,omitempty"`
	Queue               QueueState           `json:"queue"`
	ActionsMinutes      *ActionsMinutes      `json:"actions_minutes,omitempty"`
	SyncStates          []SourceSyncState    `json:"sync_states,omitempty"`
}

// ActionDescriptor is one contextual action on an item.
type ActionDescriptor struct {
	Type   ActionType `json:"type"`
	Mode   ActionMode `json:"mode"`
	Label  string     `json:"label"`
	Target string     `json:"target,omitempty"`
	URL    string     `json:"url,omitempty"`
}

// ActionAuditEntry is the append-only record of one Safe Action attempt.
type ActionAuditEntry struct {
	Timestamp            time.Time         `json:"timestamp"`
	Actor                string            `json:"actor"`
	Repo                 string            `json:"repo"`
	ActionType           ActionType        `json:"action_type"`
	Target               string            `json:"target"`
	PreconditionSnapshot map[string]string `json:"precondition_snapshot,omitempty"`
	Outcome              AuditOutcome      `json:"outcome"`
	UpstreamRef          string            `json:"upstream_ref,omitempty"`
}

// RunTally counts Runs by outcome. Total excludes idle skips.
type RunTally struct {
	Total       int     `json:"total"`
	Running     int     `json:"running"`
	Succeeded   int     `json:"succeeded"`
	Incomplete  int     `json:"incomplete"`
	Failed      int     `json:"failed"`
	Cancelled   int     `json:"cancelled"`
	IdleSkipped int     `json:"idle_skipped"`
	FailureRate float64 `json:"failure_rate"` // failed / (succeeded + incomplete + failed)
}

// Spend keeps API spend apart from subscription-equivalent spend.
type Spend struct {
	TotalTokens                    int64   `json:"total_tokens"`
	EstimatedAPIUSD                float64 `json:"estimated_api_usd"`
	EstimatedSubscriptionEquivUSD  float64 `json:"estimated_subscription_equiv_usd"`
	EstimatedUnknownBillingModeUSD float64 `json:"estimated_unknown_billing_usd"`
	UnmeasuredRuns                 int     `json:"unmeasured_runs"`
}

// ActionsBudget is the org-wide private Actions minutes position.
type ActionsBudget struct {
	Month                string      `json:"month"`
	AllowanceMinutes     int64       `json:"allowance_minutes"`
	UsedMinutes          int64       `json:"used_minutes"`
	AgentWorkflowMinutes int64       `json:"agent_workflow_minutes"`
	OtherCIMinutes       int64       `json:"other_ci_minutes"`
	ActualPercent        float64     `json:"actual_percent"`
	ProjectedMinutes     int64       `json:"projected_minutes"`
	ProjectedPercent     float64     `json:"projected_percent"`
	ProjectionSuppressed bool        `json:"projection_suppressed"`
	Level                BudgetLevel `json:"level"`
}

// AttentionItem is one row of the Needs Attention list.
type AttentionItem struct {
	Tier    AttentionTier   `json:"tier"`
	Reason  AttentionReason `json:"reason"`
	Repo    string          `json:"repo,omitempty"` // empty for org-wide items
	Subject string          `json:"subject,omitempty"`
	URL     string          `json:"url,omitempty"`
}

// RepoRollup is one row of the per-repository health table.
type RepoRollup struct {
	Repo                string     `json:"repo"`
	Role                RepoRole   `json:"role"`
	Visibility          Visibility `json:"visibility"`
	Health              RepoHealth `json:"health"`
	Runs                RunTally   `json:"runs"`
	Spend               Spend      `json:"spend"`
	ReadyUnblocked      int        `json:"ready_unblocked"`
	NeedsHumanReview    int        `json:"needs_human_review"`
	ObservedSideEffects int        `json:"observed_side_effects"`
	ActionsMinutes      int64      `json:"actions_minutes"`
}

// OrgRollup is the multi-repository overview folded from Repo Snapshots.
type OrgRollup struct {
	SchemaVersion  SchemaVersion   `json:"schema_version"`
	GeneratedAt    time.Time       `json:"generated_at"`
	WindowSeconds  int64           `json:"window_seconds"`
	WorstHealth    RepoHealth      `json:"worst_health"`
	NeedsAttention []AttentionItem `json:"needs_attention,omitempty"`
	Repos          []RepoRollup    `json:"repos,omitempty"`
	Runs           RunTally        `json:"runs"`
	Spend          Spend           `json:"spend"`
	ActionsBudget  ActionsBudget   `json:"actions_budget"`
}

// GitHubContext is the Actions context of a Run Receipt.
type GitHubContext struct {
	Repository string `json:"repository"`
	RunID      int64  `json:"run_id"`
	RunAttempt int    `json:"run_attempt"`
	Workflow   string `json:"workflow,omitempty"`
	Job        string `json:"job,omitempty"`
	Event      string `json:"event,omitempty"`
	Ref        string `json:"ref,omitempty"`
	SHA        string `json:"sha,omitempty"`
}

// RunReceipt is the allowlist-only summary emitted by a CI-hosted agent run.
type RunReceipt struct {
	SchemaVersion     SchemaVersion       `json:"schema_version"`
	Automation        string              `json:"automation,omitempty"`
	Provider          string              `json:"provider,omitempty"`
	ProviderType      config.ProviderType `json:"provider_type,omitempty"`
	Model             string              `json:"model,omitempty"`
	PromptSHA256      string              `json:"prompt_sha256,omitempty"`
	GitHub            GitHubContext       `json:"github"`
	Outcome           RunOutcome          `json:"outcome"`
	OutcomeReason     OutcomeReason       `json:"outcome_reason"`
	StartedAt         time.Time           `json:"started_at"`
	CompletedAt       *time.Time          `json:"completed_at,omitempty"`
	DurationMS        int64               `json:"duration_ms,omitempty"`
	DurationAPIMS     int64               `json:"duration_api_ms,omitempty"`
	NumTurns          int                 `json:"num_turns,omitempty"`
	NumSteps          int                 `json:"num_steps,omitempty"`
	InteractionID     string              `json:"interaction_id,omitempty"`
	EnvironmentID     string              `json:"environment_id,omitempty"`
	ReusedEnvironment bool                `json:"reused_environment,omitempty"`
	ClaudeSessionID   string              `json:"claude_session_id,omitempty"`
	APIErrorStatus    int                 `json:"api_error_status,omitempty"`
	Usage             *TokenUsage         `json:"usage,omitempty"`
	CostUSD           *CostUSD            `json:"cost_usd,omitempty"`
	CapHit            *CapHit             `json:"cap_hit,omitempty"`
	PermissionDenials []PermissionDenial  `json:"permission_denials,omitempty"`
	Correlation       *Correlation        `json:"correlation,omitempty"`
	ErrorSummary      string              `json:"error_summary,omitempty"`
}

// ProviderStatus is the sync result of one named provider.
type ProviderStatus struct {
	Name         string              `json:"name"`
	Type         config.ProviderType `json:"type"`
	SyncState    ProviderSyncState   `json:"sync_state"`
	ErrorSummary string              `json:"error_summary,omitempty"`
}

// TriggerStatus is the live state of a Gemini trigger.
type TriggerStatus struct {
	ID                      string     `json:"id"`
	Status                  string     `json:"status"`
	NextRunAt               *time.Time `json:"next_run_at,omitempty"`
	ConsecutiveFailureCount int        `json:"consecutive_failure_count,omitempty"`
	MaxConsecutiveFailures  int        `json:"max_consecutive_failures,omitempty"`
}

// ExecutionStatus is one recent execution in FactoryStatus.
type ExecutionStatus struct {
	ID            string          `json:"id"`
	Outcome       RunOutcome      `json:"outcome"`
	StartedAt     *time.Time      `json:"started_at,omitempty"`
	CompletedAt   *time.Time      `json:"completed_at,omitempty"`
	InteractionID string          `json:"interaction_id,omitempty"`
	Usage         *UsageTelemetry `json:"usage,omitempty"`
	ErrorSummary  string          `json:"error_summary,omitempty"`
}

// FactoryAutomation is one automation and provider binding in FactoryStatus.
type FactoryAutomation struct {
	Name         string              `json:"name"`
	Provider     string              `json:"provider"`
	ProviderType config.ProviderType `json:"provider_type"`
	DisplayName  string              `json:"display_name"`
	Enabled      bool                `json:"enabled"`
	Schedule     string              `json:"schedule"`
	TimeZone     string              `json:"time_zone,omitempty"`
	Model        string              `json:"model,omitempty"`
	PromptSHA256 string              `json:"prompt_sha256"`
	Rendered     RenderedStatus      `json:"rendered,omitempty"`
	Trigger      *TriggerStatus      `json:"trigger,omitempty"`
	Executions   []ExecutionStatus   `json:"executions,omitempty"`
}

// FactoryStatus is the `agent-factory status --json` document.
type FactoryStatus struct {
	SchemaVersion SchemaVersion       `json:"schema_version"`
	Factory       string              `json:"factory"`
	Repo          string              `json:"repo,omitempty"`
	GeneratedAt   time.Time           `json:"generated_at"`
	Offline       bool                `json:"offline"`
	Providers     []ProviderStatus    `json:"providers,omitempty"`
	Automations   []FactoryAutomation `json:"automations,omitempty"`
}
