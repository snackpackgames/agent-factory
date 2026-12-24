package observability

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return testNow.Add(-d) }

func ptr[T any](v T) *T { return &v }

func run(id, automation string, outcome RunOutcome, age time.Duration) Run {
	return Run{ID: id, Repo: "acme/api", AutomationName: automation, ProviderName: "p", Outcome: outcome, StartedAt: ago(age)}
}

func automation(name string, mode ObservabilityMode, state AutomationState) AutomationStatus {
	return AutomationStatus{Repo: "acme/api", AutomationName: name, ProviderName: "p", Mode: mode, State: state}
}

func snapshot() RepoSnapshot {
	return RepoSnapshot{SchemaVersion: Version, Repo: "acme/api", Role: RepoRoleActive, Visibility: VisibilityPublic}
}

func reasons(r OrgRollup) []AttentionReason {
	var out []AttentionReason
	for _, i := range r.NeedsAttention {
		out = append(out, i.Reason)
	}
	return out
}

func TestRollupHealthRules(t *testing.T) {
	issue := func(age time.Duration, assignees ...string) ReadyIssue {
		return ReadyIssue{Number: 1, Assignees: assignees, CreatedAt: ago(age), UpdatedAt: ago(age)}
	}
	pr := func(state MergeGateState, age time.Duration, routine Routine) MergeGateItem {
		return MergeGateItem{Number: 2, State: state, Routine: routine, CreatedAt: ago(age)}
	}
	delayed := func(secs int64) Run {
		r := run("a", "x", OutcomeSucceeded, time.Hour)
		r.CronDelaySeconds = &secs
		return r
	}
	side := automation("s", ModeSideEffectOnly, AutomationActive)
	sideHourly := side
	sideHourly.ExpectedIntervalSeconds = 3600

	tests := []struct {
		name   string
		mutate func(*RepoSnapshot)
		health RepoHealth
		reason []AttentionReason
	}{
		{"empty", func(*RepoSnapshot) {}, HealthHealthy, nil},
		{"access error", func(s *RepoSnapshot) {
			s.SyncStates = []SourceSyncState{{Source: SourceGitHubQueues, Status: SyncError, ErrorCode: SyncErrorAccess}}
		}, HealthBroken, []AttentionReason{AttentionAccessError}},
		{"transient sync error", func(s *RepoSnapshot) {
			s.SyncStates = []SourceSyncState{{Source: SourceGitHubQueues, Status: SyncStaleCache, ErrorCode: SyncErrorUpstream}}
		}, HealthHealthy, nil},
		{"failed run", func(s *RepoSnapshot) { s.Runs = []Run{run("a", "x", OutcomeFailed, time.Hour)} },
			HealthBroken, []AttentionReason{AttentionRunFailed}},
		{"idle skip and running do not mask failure", func(s *RepoSnapshot) {
			s.Runs = []Run{run("a", "x", OutcomeFailed, 3*time.Hour), run("b", "x", OutcomeIdleSkipped, 2*time.Hour), run("c", "x", OutcomeRunning, time.Hour)}
		}, HealthBroken, []AttentionReason{AttentionRunFailed}},
		{"later attempt wins", func(s *RepoSnapshot) {
			s.Runs = []Run{run("gh:acme/api:1:10", "x", OutcomeSucceeded, time.Hour), run("gh:acme/api:1:9", "x", OutcomeFailed, time.Hour)}
		}, HealthHealthy, nil},
		{"incomplete run", func(s *RepoSnapshot) { s.Runs = []Run{run("a", "x", OutcomeIncomplete, time.Hour)} },
			HealthDegraded, []AttentionReason{AttentionRunIncomplete}},
		{"auto paused", func(s *RepoSnapshot) {
			a := automation("x", ModeDirectAPI, AutomationActive)
			a.ConsecutiveFailureCount, a.MaxConsecutiveFailures = 5, 5
			s.Automations = []AutomationStatus{a}
		}, HealthBroken, []AttentionReason{AttentionAutoPaused}},
		{"inactivity disabled", func(s *RepoSnapshot) {
			s.Automations = []AutomationStatus{automation("x", ModeDirectAPI, AutomationDisabledInactivity)}
		}, HealthBroken, []AttentionReason{AttentionAutoPaused}},
		{"paused", func(s *RepoSnapshot) {
			s.Automations = []AutomationStatus{automation("x", ModeDirectAPI, AutomationDisabledInConfig)}
			s.Runs = []Run{run("a", "x", OutcomeFailed, time.Hour)}
		}, HealthPaused, nil},
		{"auxiliary", func(s *RepoSnapshot) {
			s.Role = RepoRoleAuxiliary
			s.Automations = []AutomationStatus{side}
			s.Queue.ReadyQueue = []ReadyIssue{issue(100 * time.Hour)}
		}, HealthAuxiliary, nil},
		{"stuck", func(s *RepoSnapshot) { s.Queue.ReadyQueue = []ReadyIssue{issue(5*time.Hour, "dev")} },
			HealthDegraded, []AttentionReason{AttentionStuckIssue}},
		{"stuck override", func(s *RepoSnapshot) {
			s.Thresholds = &Thresholds{StuckIssueHours: 6}
			s.Queue.ReadyQueue = []ReadyIssue{issue(5*time.Hour, "dev")}
		}, HealthHealthy, nil},
		{"cron delay", func(s *RepoSnapshot) { s.Runs = []Run{delayed(3601)} },
			HealthDegraded, []AttentionReason{AttentionCronDelay}},
		{"small cron delay", func(s *RepoSnapshot) { s.Runs = []Run{delayed(1000)} }, HealthHealthy, nil},
		{"high risk PR stays green", func(s *RepoSnapshot) {
			s.Queue.MergeGate = []MergeGateItem{pr(GateNeedsHumanReview, 100*time.Hour, RoutinePickup)}
		}, HealthHealthy, []AttentionReason{AttentionNeedsHumanReview}},
		{"interactive PR ignored", func(s *RepoSnapshot) {
			s.Queue.MergeGate = []MergeGateItem{pr(GateUntriaged, 100*time.Hour, RoutineInteractive)}
		}, HealthHealthy, nil},
		{"untriaged PR", func(s *RepoSnapshot) {
			s.Queue.MergeGate = []MergeGateItem{pr(GateUntriaged, 25*time.Hour, RoutinePickup)}
		}, HealthDegraded, []AttentionReason{AttentionUntriagedPR}},
		{"fixup gave up", func(s *RepoSnapshot) {
			s.Queue.MergeGate = []MergeGateItem{pr(GateFixupGaveUp, time.Hour, RoutineFixup)}
		}, HealthDegraded, []AttentionReason{AttentionFixupNeedsHuman}},
		{"quiet undeclared", func(s *RepoSnapshot) {
			s.Automations = []AutomationStatus{side}
			s.Queue.ReadyQueue = []ReadyIssue{issue(25 * time.Hour)}
		}, HealthDegraded, []AttentionReason{AttentionQuietUnobserved}},
		{"quiet two missed intervals", func(s *RepoSnapshot) {
			s.Automations = []AutomationStatus{sideHourly}
			s.Queue.ReadyQueue = []ReadyIssue{issue(2 * time.Hour)}
		}, HealthDegraded, []AttentionReason{AttentionQuietUnobserved}},
		{"side effect breaks quiet", func(s *RepoSnapshot) {
			s.Automations = []AutomationStatus{side}
			s.Queue.ReadyQueue = []ReadyIssue{issue(25 * time.Hour)}
			s.ObservedSideEffects = []ObservedSideEffect{{ID: "e", AutomationName: "s", ProviderName: "p", ObservedAt: ago(time.Hour)}}
		}, HealthHealthy, nil},
		{"recent activity breaks quiet", func(s *RepoSnapshot) {
			a := side
			a.LastActivityAt = ptr(ago(time.Hour))
			s.Automations = []AutomationStatus{a}
			i := issue(100 * time.Hour)
			i.ReadySince = ptr(ago(50 * time.Hour))
			s.Queue.ReadyQueue = []ReadyIssue{i}
		}, HealthHealthy, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := snapshot()
			tt.mutate(&s)
			got := BuildOrgRollup([]RepoSnapshot{s}, testNow, RollupOptions{})
			if got.Repos[0].Health != tt.health || got.WorstHealth == "" {
				t.Errorf("health = %s, want %s", got.Repos[0].Health, tt.health)
			}
			if !slices.Equal(reasons(got), tt.reason) {
				t.Errorf("reasons = %v, want %v", reasons(got), tt.reason)
			}
		})
	}
}

func TestRollupTiersSpendAndTallies(t *testing.T) {
	cost := func(amount float64, mode BillingMode) *UsageTelemetry {
		return &UsageTelemetry{TokenUsage: TokenUsage{TotalTokens: 10}, CostUSD: &CostUSD{Amount: &amount, Basis: CostBasisSDKEstimate, BillingMode: mode}}
	}
	a, b, c := run("a", "x", OutcomeSucceeded, time.Hour), run("b", "x", OutcomeSucceeded, 2*time.Hour), run("c", "x", OutcomeSucceeded, 3*time.Hour)
	a.Usage, b.Usage, c.Usage = cost(0.1, BillingAPIPayg), cost(0.2, BillingSubscription), cost(0.3, BillingUnknown)
	s := snapshot()
	s.Runs = []Run{a, b, c, a, // duplicate ID counted once
		run("d", "y", OutcomeFailed, 4*time.Hour),
		run("e", "x", OutcomeIdleSkipped, time.Hour),
		run("f", "x", OutcomeRunning, time.Minute),
		run("g", "x", OutcomeCancelled, 5*time.Hour),
		run("old", "x", OutcomeSucceeded, 25*time.Hour),
		run("future", "x", OutcomeSucceeded, -time.Hour),
	}
	s.Queue.MergeGate = []MergeGateItem{{Number: 9, State: GateNeedsHumanReview}}
	s.Queue.ReadyQueue = []ReadyIssue{
		{Number: 3, UpdatedAt: ago(time.Hour)},
		{Number: 4, Assignees: []string{"dev"}, UpdatedAt: ago(9 * time.Hour)},
		{Number: 5, BlockedBy: 1, UpdatedAt: ago(time.Hour)},
	}
	got := BuildOrgRollup([]RepoSnapshot{s}, testNow, RollupOptions{})

	wantTally := RunTally{Total: 6, Running: 1, Succeeded: 3, Failed: 1, Cancelled: 1, IdleSkipped: 1, FailureRate: 0.25}
	if got.Runs != wantTally || got.Repos[0].Runs != wantTally {
		t.Errorf("tally = %+v", got.Runs)
	}
	wantSpend := Spend{TotalTokens: 30, EstimatedAPIUSD: 0.1, EstimatedSubscriptionEquivUSD: 0.2, EstimatedUnknownBillingModeUSD: 0.3, UnmeasuredRuns: 2}
	if got.Spend != wantSpend {
		t.Errorf("spend = %+v", got.Spend)
	}
	want := []AttentionReason{AttentionRunFailed, AttentionStuckIssue, AttentionNeedsHumanReview}
	if !slices.Equal(reasons(got), want) {
		t.Errorf("tiers out of order: %v", reasons(got))
	}
	if got.Repos[0].ReadyUnblocked != 1 || got.Repos[0].NeedsHumanReview != 1 {
		t.Errorf("row = %+v", got.Repos[0])
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
}

func TestRollupActionsBudget(t *testing.T) {
	private := func(repo string, agent, other int64, month string) RepoSnapshot {
		return RepoSnapshot{Repo: repo, Role: RepoRoleActive, Visibility: VisibilityPrivate,
			ActionsMinutes: &ActionsMinutes{Month: month, AgentWorkflowMinutes: agent, OtherCIMinutes: other}}
	}
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	tests := []struct {
		name  string
		used  int64
		now   time.Time
		level BudgetLevel
		want  RepoHealth
	}{
		{"ok", 100, day(16), BudgetOK, HealthHealthy},
		{"projected warning", 750, day(16), BudgetWarning, HealthDegraded},
		{"projected critical", 900, day(16), BudgetCritical, HealthBroken},
		{"actual critical early", 1700, day(2), BudgetCritical, HealthBroken},
		{"actual warning early", 1500, day(2), BudgetWarning, HealthDegraded},
		{"projection suppressed", 500, day(2), BudgetOK, HealthHealthy},
		{"month start", 1, day(1), BudgetOK, HealthHealthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			public := private("acme/public", 9999, 0, "2026-12")
			public.Visibility = VisibilityPublic
			got := BuildOrgRollup([]RepoSnapshot{
				private("acme/a", tt.used-1, 1, "2026-12"),
				private("acme/stale", 9999, 0, "2026-11"),
				public,
			}, tt.now, RollupOptions{})
			b := got.ActionsBudget
			if b.Level != tt.level || b.UsedMinutes != tt.used || b.OtherCIMinutes != 1 {
				t.Fatalf("budget = %+v", b)
			}
			if got.Repos[0].Health != tt.want || got.WorstHealth != tt.want {
				t.Errorf("health = %s / %s, want %s", got.Repos[0].Health, got.WorstHealth, tt.want)
			}
			if got.Repos[1].Health != HealthHealthy {
				t.Errorf("public repo health = %s", got.Repos[1].Health)
			}
		})
	}
}

func TestTimelineAndIDs(t *testing.T) {
	s := snapshot()
	s.Runs = []Run{run(GitHubRunID("acme/api", 1, 2), "x", OutcomeSucceeded, 2*time.Hour), run(GeminiRunID("t", "e"), "x", OutcomeSucceeded, time.Hour)}
	s.ObservedSideEffects = []ObservedSideEffect{{ID: SideEffectID("acme/api", EffectCommit, "abc"), ObservedAt: ago(time.Hour)}}
	var got []string
	for _, e := range Timeline(s) {
		if e.Run != nil {
			got = append(got, string(e.Kind)+" "+e.Run.ID)
		} else {
			got = append(got, string(e.Kind)+" "+e.SideEffect.ID)
		}
	}
	want := []string{
		"run gemini-trigger:t:e",
		"observed_side_effect gh-effect:acme/api:commit:abc",
		"run gh:acme/api:1:2",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("timeline = %v", got)
	}
}
