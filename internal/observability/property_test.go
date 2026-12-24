package observability

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"testing/quick"
	"time"
)

func pick[T any](r *rand.Rand, v ...T) T { return v[r.Intn(len(v))] }

func randomSnapshots(seed int64) []RepoSnapshot {
	r := rand.New(rand.NewSource(seed))
	age := func() time.Time { return testNow.Add(-time.Duration(r.Intn(72)) * time.Hour) }
	out := make([]RepoSnapshot, 1+r.Intn(4))
	for i := range out {
		s := RepoSnapshot{
			Repo:       fmt.Sprintf("acme/r%d", i),
			Role:       pick(r, RepoRoleActive, RepoRoleAuxiliary),
			Visibility: pick(r, VisibilityPublic, VisibilityPrivate),
			ActionsMinutes: &ActionsMinutes{Month: "2026-12",
				AgentWorkflowMinutes: int64(r.Intn(400)), OtherCIMinutes: int64(r.Intn(200))},
		}
		for j := range r.Intn(8) {
			run := Run{
				ID: GitHubRunID(s.Repo, int64(j), 1), AutomationName: pick(r, "a", "b"), StartedAt: age(),
				Outcome: pick(r, OutcomeRunning, OutcomeSucceeded, OutcomeIdleSkipped, OutcomeIncomplete, OutcomeFailed, OutcomeCancelled),
			}
			if r.Intn(2) == 0 {
				amount := r.Float64()
				run.Usage = &UsageTelemetry{CostUSD: &CostUSD{Amount: &amount, Basis: CostBasisSDKEstimate,
					BillingMode: pick(r, BillingAPIPayg, BillingSubscription, BillingUnknown)}}
			}
			s.Runs = append(s.Runs, run)
		}
		for j := range r.Intn(4) {
			s.Queue.ReadyQueue = append(s.Queue.ReadyQueue, ReadyIssue{Number: j, UpdatedAt: age(),
				Assignees: pick(r, nil, []string{"dev"})})
		}
		for range r.Intn(3) {
			s.Automations = append(s.Automations, AutomationStatus{AutomationName: pick(r, "a", "b"),
				Mode:  pick(r, ModeDirectAPI, ModeSideEffectOnly),
				State: pick(r, AutomationActive, AutomationDisabledInConfig)})
		}
		out[i] = s
	}
	return out
}

func check(t *testing.T, f any) {
	t.Helper()
	if err := quick.Check(f, &quick.Config{MaxCount: 300}); err != nil {
		t.Error(err)
	}
}

func TestPropertyDeterministicOrderIndependentAndPure(t *testing.T) {
	check(t, func(seed int64) bool {
		in := randomSnapshots(seed)
		first := BuildOrgRollup(in, testNow, RollupOptions{})
		if !reflect.DeepEqual(in, randomSnapshots(seed)) {
			return false // input was mutated
		}
		slices.Reverse(in)
		for i := range in {
			slices.Reverse(in[i].Runs)
			slices.Reverse(in[i].Queue.ReadyQueue)
		}
		return reflect.DeepEqual(first, BuildOrgRollup(in, testNow, RollupOptions{}))
	})
}

func TestPropertyWorstHealthMonotonic(t *testing.T) {
	check(t, func(seed int64) bool {
		in := randomSnapshots(seed)
		before := BuildOrgRollup(in, testNow, RollupOptions{})
		for _, row := range before.Repos {
			if severity(row.Health) > severity(before.WorstHealth) {
				return false
			}
		}
		in[0].SyncStates = []SourceSyncState{{Source: SourceGitHubActions, ErrorCode: SyncErrorAccess}}
		after := BuildOrgRollup(in, testNow, RollupOptions{})
		return after.WorstHealth == HealthBroken && after.Repos[0].Health == HealthBroken &&
			len(after.NeedsAttention) == len(before.NeedsAttention)+1
	})
}

func TestPropertySideEffectsNeverCountAsRuns(t *testing.T) {
	check(t, func(seed int64, n uint8) bool {
		in := randomSnapshots(seed)
		before := BuildOrgRollup(in, testNow, RollupOptions{})
		for i := range int(n % 20) {
			in[0].ObservedSideEffects = append(in[0].ObservedSideEffects,
				ObservedSideEffect{ID: fmt.Sprint(i), ObservedAt: testNow.Add(-time.Hour)})
		}
		after := BuildOrgRollup(in, testNow, RollupOptions{})
		return after.Runs == before.Runs && after.Spend == before.Spend &&
			after.Repos[0].ObservedSideEffects == int(n%20)
	})
}

func TestPropertyIdleSkipsExcludedFromFailureRate(t *testing.T) {
	check(t, func(seed int64, n uint8) bool {
		in := randomSnapshots(seed)
		before := BuildOrgRollup(in, testNow, RollupOptions{})
		for i := range int(n % 20) {
			in[0].Runs = append(in[0].Runs, Run{ID: fmt.Sprintf("skip-%d", i), Outcome: OutcomeIdleSkipped, StartedAt: testNow})
		}
		after := BuildOrgRollup(in, testNow, RollupOptions{})
		return after.Runs.FailureRate == before.Runs.FailureRate && after.Runs.Total == before.Runs.Total &&
			after.Runs.IdleSkipped == before.Runs.IdleSkipped+int(n%20) && after.Spend == before.Spend
	})
}

func TestPropertyEarlyMonthProjectionSuppressed(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	check(t, func(used uint16, offset uint32) bool {
		now := start.Add(time.Duration(offset%(48*3600)) * time.Second)
		s := RepoSnapshot{Repo: "acme/a", Visibility: VisibilityPrivate,
			ActionsMinutes: &ActionsMinutes{Month: "2026-12", OtherCIMinutes: int64(used % 1500)}}
		// Below 75% actual MTD nothing may alarm, whatever the pace. The
		// non-UTC zone checks that the window is measured in UTC.
		b := BuildOrgRollup([]RepoSnapshot{s}, now.In(time.FixedZone("x", -8*3600)), RollupOptions{}).ActionsBudget
		return b.ProjectionSuppressed && b.Level == BudgetOK
	})
}
