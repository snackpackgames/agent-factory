// Package observability holds the zero-I/O observability/v1 contracts shared by
// the agent-factory CLI and the dashboard: the types locked to schemas/*.json,
// the secret redactor, and the pure Org Roll-Up fold.
package observability

// SchemaVersion identifies the contract revision carried by every document.
type SchemaVersion string

const Version SchemaVersion = "observability/v1"

// RunOutcome is the canonical state of a directly observed Run.
type RunOutcome string

const (
	OutcomeRunning     RunOutcome = "running"
	OutcomeSucceeded   RunOutcome = "succeeded"
	OutcomeIdleSkipped RunOutcome = "idle_skipped"
	OutcomeIncomplete  RunOutcome = "incomplete"
	OutcomeFailed      RunOutcome = "failed"
	OutcomeCancelled   RunOutcome = "cancelled"
)

// OutcomeReason is the bounded explanation for a Run Outcome.
type OutcomeReason string

const (
	ReasonCompleted           OutcomeReason = "completed"
	ReasonDisabledInConfig    OutcomeReason = "disabled_in_config"
	ReasonEmptyQueue          OutcomeReason = "empty_queue"
	ReasonMaxTotalTokens      OutcomeReason = "max_total_tokens"
	ReasonMaxCumulativeTokens OutcomeReason = "max_cumulative_tokens"
	ReasonMaxTurns            OutcomeReason = "max_turns"
	ReasonMaxBudgetUSD        OutcomeReason = "max_budget_usd"
	ReasonTimeout             OutcomeReason = "timeout"
	ReasonAPIError            OutcomeReason = "api_error"
	ReasonPermissionDenied    OutcomeReason = "permission_denied"
	ReasonExecutionError      OutcomeReason = "execution_error"
	ReasonCancelled           OutcomeReason = "cancelled"
)

// CapKind names the configured cap that stopped an Incomplete Run.
type CapKind string

const (
	CapMaxTotalTokens      CapKind = "max_total_tokens"
	CapMaxCumulativeTokens CapKind = "max_cumulative_tokens"
	CapMaxTurns            CapKind = "max_turns"
	CapMaxBudgetUSD        CapKind = "max_budget_usd"
	CapTimeout             CapKind = "timeout"
)

// RepoHealth is the operational pipeline status of a tracked repository.
type RepoHealth string

const (
	HealthBroken    RepoHealth = "broken"
	HealthDegraded  RepoHealth = "degraded"
	HealthHealthy   RepoHealth = "healthy"
	HealthAuxiliary RepoHealth = "auxiliary"
	HealthPaused    RepoHealth = "paused"
)

// RepoRole distinguishes agent-running repositories from Auxiliary Repos.
type RepoRole string

const (
	RepoRoleActive    RepoRole = "active"
	RepoRoleAuxiliary RepoRole = "auxiliary"
)

// Visibility is the GitHub repository visibility.
type Visibility string

const (
	VisibilityPublic  Visibility = "public"
	VisibilityPrivate Visibility = "private"
)

// CostBasis records how a USD amount was obtained.
type CostBasis string

const (
	CostBasisPriceTableEstimate CostBasis = "price_table_estimate"
	CostBasisSDKEstimate        CostBasis = "sdk_estimate"
	CostBasisSubscriptionNA     CostBasis = "subscription_na"
	CostBasisUnobserved         CostBasis = "unobserved"
)

// BillingMode records who is billed for a run.
type BillingMode string

const (
	BillingAPIPayg      BillingMode = "api_payg"
	BillingSubscription BillingMode = "subscription"
	BillingUnknown      BillingMode = "unknown"
)

// SyncSource is one upstream data source of a Repo Snapshot.
type SyncSource string

const (
	SourceGitHubActions    SyncSource = "github_actions"
	SourceGitHubQueues     SyncSource = "github_queues"
	SourceGitHubConfig     SyncSource = "github_config"
	SourceGeminiTriggers   SyncSource = "gemini_triggers"
	SourceReceiptArtifacts SyncSource = "receipt_artifacts"
)

// SyncStatus is the freshness of one Repo Snapshot source.
type SyncStatus string

const (
	SyncOK            SyncStatus = "ok"
	SyncStaleCache    SyncStatus = "stale_cache"
	SyncError         SyncStatus = "error"
	SyncNotConfigured SyncStatus = "not_configured"
)

// SyncErrorCode classifies a source sync failure.
type SyncErrorCode string

const (
	SyncErrorAccess      SyncErrorCode = "access_error"
	SyncErrorRateLimited SyncErrorCode = "rate_limited"
	SyncErrorUpstream    SyncErrorCode = "upstream_error"
)

// ProviderSyncState is the per-provider sync result in FactoryStatus.
type ProviderSyncState string

const (
	ProviderSyncOK      ProviderSyncState = "ok"
	ProviderSyncError   ProviderSyncState = "error"
	ProviderSyncOffline ProviderSyncState = "offline"
)

// RenderedStatus describes a checked-in rendered prompt.
type RenderedStatus string

const (
	RenderedOK            RenderedStatus = "ok"
	RenderedStale         RenderedStatus = "stale"
	RenderedMissing       RenderedStatus = "missing"
	RenderedNotApplicable RenderedStatus = "not_applicable"
)

// ObservabilityMode describes how an automation's activity is observed.
type ObservabilityMode string

const (
	ModeDirectAPI      ObservabilityMode = "direct_api"
	ModeCIReceipt      ObservabilityMode = "ci_receipt"
	ModeSideEffectOnly ObservabilityMode = "side_effect_only"
)

// AutomationState is the enablement state of an automation binding.
type AutomationState string

const (
	AutomationActive             AutomationState = "active"
	AutomationDisabledInConfig   AutomationState = "disabled_in_config"
	AutomationDisabledManually   AutomationState = "disabled_manually"
	AutomationDisabledInactivity AutomationState = "disabled_inactivity"
	AutomationAutoPaused         AutomationState = "auto_paused"
)

// SideEffectKind is the GitHub footprint of an Observed Side Effect.
type SideEffectKind string

const (
	EffectPROpened       SideEffectKind = "pr_opened"
	EffectPRFixupComment SideEffectKind = "pr_fixup_comment"
	EffectIssueComment   SideEffectKind = "issue_comment"
	EffectCommit         SideEffectKind = "commit"
)

// DetectionSource is the provenance matcher that classified agent-authored work.
type DetectionSource string

const (
	DetectedByResultBlock      DetectionSource = "result_block"
	DetectedByProvenanceMarker DetectionSource = "provenance_marker"
	DetectedByLabel            DetectionSource = "label"
	DetectedByBranchPattern    DetectionSource = "branch_pattern"
	DetectedByCommitAuthor     DetectionSource = "commit_author"
)

// Routine is the normalized agent-provenance routine.
type Routine string

const (
	RoutinePickup      Routine = "pickup"
	RoutineFixup       Routine = "fixup"
	RoutineWayfinding  Routine = "wayfinding"
	RoutinePRTriage    Routine = "pr-triage"
	RoutineInteractive Routine = "interactive"
)

// CorrelationConfidence states how a Run was linked to PRs and issues.
type CorrelationConfidence string

const (
	ConfidenceExact    CorrelationConfidence = "exact"
	ConfidenceInferred CorrelationConfidence = "inferred"
)

// TimelineKind tags the per-repo timeline union.
type TimelineKind string

const (
	TimelineRun        TimelineKind = "run"
	TimelineSideEffect TimelineKind = "observed_side_effect"
)

// MergeGateState is the queue position of an agent-authored pull request.
type MergeGateState string

const (
	GateNeedsHumanReview MergeGateState = "needs_human_review"
	GateFixupNeedsHuman  MergeGateState = "fixup_needs_human"
	GateFixupGaveUp      MergeGateState = "fixup_gave_up"
	GateUntriaged        MergeGateState = "untriaged"
	GateQueuedAutoMerge  MergeGateState = "queued_auto_merge"
)

// CheckState is the combined CI state of a pull request.
type CheckState string

const (
	CheckSuccess CheckState = "success"
	CheckFailure CheckState = "failure"
	CheckPending CheckState = "pending"
	CheckNone    CheckState = "none"
)

// ActionType is a Safe Action.
type ActionType string

const (
	ActionUnassignStuckIssue ActionType = "unassign_stuck_issue"
	ActionDispatchWorkflow   ActionType = "dispatch_workflow"
	ActionRerunFailedJobs    ActionType = "rerun_failed_jobs"
	ActionCancelRun          ActionType = "cancel_run"
	ActionEnableWorkflow     ActionType = "enable_workflow"
	ActionFireGeminiRun      ActionType = "fire_gemini_run"
	ActionCancelGeminiRun    ActionType = "cancel_gemini_run"
)

// ActionMode states whether an action is a link or an executable write.
type ActionMode string

const (
	ActionModeDeepLink   ActionMode = "deep_link"
	ActionModeExecutable ActionMode = "executable"
)

// AuditOutcome is the result of a Safe Action attempt.
type AuditOutcome string

const (
	AuditSucceeded AuditOutcome = "succeeded"
	AuditBlocked   AuditOutcome = "blocked"
	AuditFailed    AuditOutcome = "failed"
)

// AttentionTier is one of the three Needs Attention priority tiers.
type AttentionTier string

const (
	TierBroken      AttentionTier = "broken_budget_critical"
	TierDegraded    AttentionTier = "degraded"
	TierHumanReview AttentionTier = "needs_human_review"
)

// AttentionReason is the rule that produced a Needs Attention item.
type AttentionReason string

const (
	AttentionAccessError      AttentionReason = "access_error"
	AttentionAutoPaused       AttentionReason = "auto_paused"
	AttentionRunFailed        AttentionReason = "run_failed"
	AttentionBudgetCritical   AttentionReason = "actions_budget_critical"
	AttentionBudgetWarning    AttentionReason = "actions_budget_warning"
	AttentionRunIncomplete    AttentionReason = "run_incomplete"
	AttentionStuckIssue       AttentionReason = "stuck_issue"
	AttentionQuietUnobserved  AttentionReason = "quiet_unobserved"
	AttentionUntriagedPR      AttentionReason = "untriaged_pr"
	AttentionFixupNeedsHuman  AttentionReason = "fixup_needs_human"
	AttentionCronDelay        AttentionReason = "cron_delay"
	AttentionNeedsHumanReview AttentionReason = "needs_human_review"
)

// BudgetLevel is the private Actions minutes alarm level.
type BudgetLevel string

const (
	BudgetOK       BudgetLevel = "ok"
	BudgetWarning  BudgetLevel = "warning"
	BudgetCritical BudgetLevel = "critical"
)
