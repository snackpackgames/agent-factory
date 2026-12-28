package observability

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Defaults for RollupOptions and Thresholds.
const (
	DefaultActionsAllowanceMinutes = 2000
	DefaultWindow                  = 24 * time.Hour

	budgetWarnProjected   = 75.0
	budgetCritProjected   = 90.0
	budgetCritActual      = 85.0
	projectionQuietPeriod = 48 * time.Hour
	microUSD              = 1e6
)

var defaultThresholds = Thresholds{
	StuckIssueHours:          4,
	CronDelayWarnMinutes:     15,
	CronDelayDegradedMinutes: 60,
	UntriagedPRHours:         24,
	QuietMissedIntervals:     2,
	QuietUndeclaredHours:     24,
}

// RollupOptions configures BuildOrgRollup. Zero values select the defaults.
type RollupOptions struct {
	Window                  time.Duration
	ActionsAllowanceMinutes int64
	Thresholds              Thresholds
}

// merge returns base with every positive field of over applied.
func (base Thresholds) merge(over *Thresholds) Thresholds {
	if over == nil {
		return base
	}
	for _, p := range []struct {
		dst *int
		v   int
	}{
		{&base.StuckIssueHours, over.StuckIssueHours},
		{&base.CronDelayWarnMinutes, over.CronDelayWarnMinutes},
		{&base.CronDelayDegradedMinutes, over.CronDelayDegradedMinutes},
		{&base.UntriagedPRHours, over.UntriagedPRHours},
		{&base.QuietMissedIntervals, over.QuietMissedIntervals},
		{&base.QuietUndeclaredHours, over.QuietUndeclaredHours},
	} {
		if p.v > 0 {
			*p.dst = p.v
		}
	}
	return base
}

// IsStuck reports whether an issue is a Stuck Issue.
func IsStuck(i ReadyIssue, now time.Time, threshold time.Duration) bool {
	return len(i.Assignees) > 0 && len(i.LinkedOpenPRs) == 0 && now.Sub(i.UpdatedAt) > threshold
}

// BuildOrgRollup folds Repo Snapshots into the Org Roll-Up. It performs no I/O,
// does not modify its input, and does not depend on input order.
// Snapshots must name distinct repositories.
func BuildOrgRollup(snapshots []RepoSnapshot, now time.Time, opts RollupOptions) OrgRollup {
	now = now.UTC()
	if opts.Window <= 0 {
		opts.Window = DefaultWindow
	}
	if opts.ActionsAllowanceMinutes <= 0 {
		opts.ActionsAllowanceMinutes = DefaultActionsAllowanceMinutes
	}
	base := defaultThresholds.merge(&opts.Thresholds)

	sorted := slices.Clone(snapshots)
	slices.SortStableFunc(sorted, func(a, b RepoSnapshot) int { return strings.Compare(a.Repo, b.Repo) })

	out := OrgRollup{
		SchemaVersion: Version,
		GeneratedAt:   now,
		WindowSeconds: int64(opts.Window / time.Second),
		WorstHealth:   HealthHealthy,
		ActionsBudget: budget(sorted, now, opts.ActionsAllowanceMinutes),
	}
	switch out.ActionsBudget.Level {
	case BudgetCritical:
		out.NeedsAttention = append(out.NeedsAttention, AttentionItem{Tier: TierBroken, Reason: AttentionBudgetCritical})
		out.WorstHealth = HealthBroken
	case BudgetWarning:
		out.NeedsAttention = append(out.NeedsAttention, AttentionItem{Tier: TierDegraded, Reason: AttentionBudgetWarning})
		out.WorstHealth = HealthDegraded
	}

	var total money
	for _, s := range sorted {
		items := attention(s, now, base.merge(s.Thresholds))
		row := RepoRollup{Repo: s.Repo, Role: s.Role, Visibility: s.Visibility}

		var spent money
		seen := map[string]bool{}
		for _, r := range s.Runs {
			if seen[r.ID] || r.StartedAt.After(now) || now.Sub(r.StartedAt) > opts.Window {
				continue
			}
			seen[r.ID] = true
			for _, t := range []*RunTally{&row.Runs, &out.Runs} {
				t.add(r.Outcome)
			}
			spent.add(r)
			total.add(r)
		}
		row.Spend = spent.spend()

		effects := map[string]bool{}
		for _, e := range s.ObservedSideEffects {
			if !e.ObservedAt.After(now) && now.Sub(e.ObservedAt) <= opts.Window {
				effects[e.ID] = true
			}
		}
		row.ObservedSideEffects = len(effects)

		for _, i := range s.Queue.ReadyQueue {
			if i.BlockedBy == 0 && len(i.Assignees) == 0 {
				row.ReadyUnblocked++
			}
		}
		if m := currentMinutes(s, now); m != nil {
			row.ActionsMinutes = m.AgentWorkflowMinutes + m.OtherCIMinutes
		}

		// The allowance is org-wide, so it applies to every repo consuming it.
		row.Health = health(s, items)
		if row.ActionsMinutes > 0 {
			switch out.ActionsBudget.Level {
			case BudgetCritical:
				row.Health = HealthBroken
			case BudgetWarning:
				if row.Health != HealthBroken {
					row.Health = HealthDegraded
				}
			}
		}
		for _, it := range items {
			if it.Reason == AttentionNeedsHumanReview {
				row.NeedsHumanReview++
			}
		}
		if severity(row.Health) > severity(out.WorstHealth) {
			out.WorstHealth = row.Health
		}
		out.Repos = append(out.Repos, row)
		out.NeedsAttention = append(out.NeedsAttention, items...)
	}
	out.Spend = total.spend()
	for i := range out.Repos {
		out.Repos[i].Runs.rate()
	}
	out.Runs.rate()

	slices.SortFunc(out.NeedsAttention, func(a, b AttentionItem) int {
		if d := tierRank(a.Tier) - tierRank(b.Tier); d != 0 {
			return d
		}
		for _, p := range [][2]string{
			{a.Repo, b.Repo},
			{string(a.Reason), string(b.Reason)},
			{a.Subject, b.Subject},
			{a.URL, b.URL},
		} {
			if d := strings.Compare(p[0], p[1]); d != 0 {
				return d
			}
		}
		return 0
	})
	return out
}

func tierRank(t AttentionTier) int {
	switch t {
	case TierBroken:
		return 0
	case TierDegraded:
		return 1
	default:
		return 2
	}
}

func severity(h RepoHealth) int {
	switch h {
	case HealthBroken:
		return 3
	case HealthDegraded:
		return 2
	case HealthHealthy:
		return 1
	default:
		return 0
	}
}

func health(s RepoSnapshot, items []AttentionItem) RepoHealth {
	degraded := false
	for _, it := range items {
		switch it.Tier {
		case TierBroken:
			return HealthBroken
		case TierDegraded:
			degraded = true
		}
	}
	if degraded {
		return HealthDegraded
	}
	if s.Role == RepoRoleAuxiliary {
		return HealthAuxiliary
	}
	if len(s.Automations) > 0 && !slices.ContainsFunc(s.Automations, func(a AutomationStatus) bool { return !disabledOnPurpose(a.State) }) {
		return HealthPaused
	}
	return HealthHealthy
}

func disabledOnPurpose(s AutomationState) bool {
	return s == AutomationDisabledInConfig || s == AutomationDisabledManually
}

type automationKey struct{ automation, provider string }

// latestRuns returns, per automation binding, the newest run accepted by keep.
func latestRuns(runs []Run, now time.Time, keep func(Run) bool) map[automationKey]Run {
	out := map[automationKey]Run{}
	for _, r := range runs {
		if r.StartedAt.After(now) || !keep(r) {
			continue
		}
		k := automationKey{r.AutomationName, r.ProviderName}
		cur, ok := out[k]
		// A re-run keeps its start time on some providers, so the ID breaks ties.
		if !ok || r.StartedAt.After(cur.StartedAt) || (r.StartedAt.Equal(cur.StartedAt) && newerID(r.ID, cur.ID)) {
			out[k] = r
		}
	}
	return out
}

// newerID orders IDs by their trailing attempt number, then lexically.
func newerID(a, b string) bool {
	ai, aerr := strconv.Atoi(a[strings.LastIndexByte(a, ':')+1:])
	bi, berr := strconv.Atoi(b[strings.LastIndexByte(b, ':')+1:])
	if aerr == nil && berr == nil && ai != bi {
		return ai > bi
	}
	return a > b
}

// attention evaluates every health rule of one repository.
func attention(s RepoSnapshot, now time.Time, th Thresholds) []AttentionItem {
	var items []AttentionItem
	add := func(tier AttentionTier, reason AttentionReason, subject, url string) {
		items = append(items, AttentionItem{Tier: tier, Reason: reason, Repo: s.Repo, Subject: subject, URL: url})
	}

	for _, st := range s.SyncStates {
		if st.ErrorCode == SyncErrorAccess {
			add(TierBroken, AttentionAccessError, string(st.Source), "")
		}
	}

	silenced := map[automationKey]bool{}
	for _, a := range s.Automations {
		if disabledOnPurpose(a.State) {
			silenced[automationKey{a.AutomationName, a.ProviderName}] = true
			continue
		}
		if a.State == AutomationAutoPaused || a.State == AutomationDisabledInactivity ||
			(a.MaxConsecutiveFailures > 0 && a.ConsecutiveFailureCount >= a.MaxConsecutiveFailures) {
			add(TierBroken, AttentionAutoPaused, a.AutomationName+"@"+a.ProviderName, a.URL)
		}
		if s.Role != RepoRoleAuxiliary && a.Mode == ModeSideEffectOnly && a.State == AutomationActive && quiet(s, a, now, th) {
			add(TierDegraded, AttentionQuietUnobserved, a.AutomationName+"@"+a.ProviderName, a.URL)
		}
	}

	finished := latestRuns(s.Runs, now, func(r Run) bool {
		return r.Outcome != OutcomeIdleSkipped && r.Outcome != OutcomeRunning
	})
	for k, r := range finished {
		switch {
		case silenced[k]:
		case r.Outcome == OutcomeFailed:
			add(TierBroken, AttentionRunFailed, k.automation+"@"+k.provider, r.URL)
		case r.Outcome == OutcomeIncomplete:
			add(TierDegraded, AttentionRunIncomplete, k.automation+"@"+k.provider, r.URL)
		}
	}
	limit := int64(th.CronDelayDegradedMinutes) * 60
	for k, r := range latestRuns(s.Runs, now, func(r Run) bool { return r.CronDelaySeconds != nil }) {
		if !silenced[k] && *r.CronDelaySeconds > limit {
			add(TierDegraded, AttentionCronDelay, k.automation+"@"+k.provider, r.URL)
		}
	}

	for _, i := range s.Queue.ReadyQueue {
		if IsStuck(i, now, time.Duration(th.StuckIssueHours)*time.Hour) {
			add(TierDegraded, AttentionStuckIssue, "#"+strconv.Itoa(i.Number), i.URL)
		}
	}
	for _, pr := range s.Queue.MergeGate {
		if pr.Routine == RoutineInteractive {
			continue
		}
		subject := "#" + strconv.Itoa(pr.Number)
		switch pr.State {
		case GateNeedsHumanReview:
			add(TierHumanReview, AttentionNeedsHumanReview, subject, pr.URL)
		case GateFixupNeedsHuman, GateFixupGaveUp:
			add(TierDegraded, AttentionFixupNeedsHuman, subject, pr.URL)
		case GateUntriaged:
			if now.Sub(pr.CreatedAt) > time.Duration(th.UntriagedPRHours)*time.Hour {
				add(TierDegraded, AttentionUntriagedPR, subject, pr.URL)
			}
		}
	}
	return items
}

// quiet reports whether unblocked work has waited past the automation's cadence
// with no observed activity since.
func quiet(s RepoSnapshot, a AutomationStatus, now time.Time, th Thresholds) bool {
	var waiting time.Time
	for _, i := range s.Queue.ReadyQueue {
		if i.BlockedBy > 0 || len(i.Assignees) > 0 || len(i.LinkedOpenPRs) > 0 {
			continue
		}
		since := i.UpdatedAt
		if i.ReadySince != nil {
			since = *i.ReadySince
		}
		if waiting.IsZero() || since.Before(waiting) {
			waiting = since
		}
	}
	if waiting.IsZero() {
		return false
	}
	if a.LastActivityAt != nil && a.LastActivityAt.After(waiting) {
		waiting = *a.LastActivityAt
	}
	for _, e := range s.ObservedSideEffects {
		if e.AutomationName == a.AutomationName && e.ProviderName == a.ProviderName && e.ObservedAt.After(waiting) {
			waiting = e.ObservedAt
		}
	}
	limit := time.Duration(th.QuietUndeclaredHours) * time.Hour
	if a.ExpectedIntervalSeconds > 0 {
		limit = time.Duration(a.ExpectedIntervalSeconds) * time.Second * time.Duration(th.QuietMissedIntervals)
		return now.Sub(waiting) >= limit
	}
	return now.Sub(waiting) > limit
}

// currentMinutes returns the snapshot's minutes if they count against this month.
func currentMinutes(s RepoSnapshot, now time.Time) *ActionsMinutes {
	if s.Visibility != VisibilityPrivate || s.ActionsMinutes == nil || s.ActionsMinutes.Month != now.Format("2006-01") {
		return nil
	}
	return s.ActionsMinutes
}

func budget(snapshots []RepoSnapshot, now time.Time, allowance int64) ActionsBudget {
	b := ActionsBudget{Month: now.Format("2006-01"), AllowanceMinutes: allowance, Level: BudgetOK}
	for _, s := range snapshots {
		if m := currentMinutes(s, now); m != nil {
			b.AgentWorkflowMinutes += m.AgentWorkflowMinutes
			b.OtherCIMinutes += m.OtherCIMinutes
		}
	}
	b.UsedMinutes = b.AgentWorkflowMinutes + b.OtherCIMinutes

	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	elapsed := now.Sub(start)
	b.ActualPercent = 100 * float64(b.UsedMinutes) / float64(allowance)
	b.ProjectionSuppressed = elapsed < projectionQuietPeriod
	b.ProjectedMinutes = b.UsedMinutes
	if elapsed > 0 {
		month := start.AddDate(0, 1, 0).Sub(start)
		b.ProjectedMinutes = int64(math.Round(float64(b.UsedMinutes) * float64(month) / float64(elapsed)))
	}
	b.ProjectedPercent = 100 * float64(b.ProjectedMinutes) / float64(allowance)

	projected := b.ProjectedPercent
	if b.ProjectionSuppressed {
		projected = 0
	}
	switch {
	case b.ActualPercent >= budgetCritActual || projected >= budgetCritProjected:
		b.Level = BudgetCritical
	case b.ActualPercent >= budgetWarnProjected || projected >= budgetWarnProjected:
		b.Level = BudgetWarning
	}
	return b
}

func (t *RunTally) add(o RunOutcome) {
	switch o {
	case OutcomeIdleSkipped:
		t.IdleSkipped++
		return
	case OutcomeRunning:
		t.Running++
	case OutcomeSucceeded:
		t.Succeeded++
	case OutcomeIncomplete:
		t.Incomplete++
	case OutcomeFailed:
		t.Failed++
	case OutcomeCancelled:
		t.Cancelled++
	}
	t.Total++
}

func (t *RunTally) rate() {
	if n := t.Succeeded + t.Incomplete + t.Failed; n > 0 {
		t.FailureRate = float64(t.Failed) / float64(n)
	}
}

// money sums in integer micro-dollars so totals never depend on addition order.
type money struct {
	tokens                     int64
	api, subscription, unknown int64
	unmeasured                 int
}

func (m *money) add(r Run) {
	if r.Outcome == OutcomeIdleSkipped {
		return
	}
	if r.Usage != nil {
		m.tokens += r.Usage.TotalTokens
	}
	if r.Usage == nil || r.Usage.CostUSD == nil || r.Usage.CostUSD.Amount == nil ||
		r.Usage.CostUSD.Basis == CostBasisUnobserved || r.Usage.CostUSD.Basis == CostBasisSubscriptionNA {
		if r.Outcome != OutcomeRunning {
			m.unmeasured++
		}
		return
	}
	v := int64(math.Round(*r.Usage.CostUSD.Amount * microUSD))
	switch r.Usage.CostUSD.BillingMode {
	case BillingAPIPayg:
		m.api += v
	case BillingSubscription:
		m.subscription += v
	default:
		m.unknown += v
	}
}

func (m money) spend() Spend {
	return Spend{
		TotalTokens:                    m.tokens,
		EstimatedAPIUSD:                float64(m.api) / microUSD,
		EstimatedSubscriptionEquivUSD:  float64(m.subscription) / microUSD,
		EstimatedUnknownBillingModeUSD: float64(m.unknown) / microUSD,
		UnmeasuredRuns:                 m.unmeasured,
	}
}
