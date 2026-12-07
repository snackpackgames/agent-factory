package reconcile

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
)

type fakeAPI struct {
	created []gemini.Trigger
	updated map[string]map[string]any
	deleted []string
}

func (f *fakeAPI) CreateTrigger(_ context.Context, t gemini.Trigger) (gemini.Trigger, error) {
	t.ID = "trg-new-1"
	f.created = append(f.created, t)
	return t, nil
}

func (f *fakeAPI) UpdateTrigger(_ context.Context, id string, patch map[string]any) (gemini.Trigger, error) {
	if f.updated == nil {
		f.updated = make(map[string]map[string]any)
	}
	f.updated[id] = patch
	return gemini.Trigger{ID: id}, nil
}

func (f *fakeAPI) DeleteTrigger(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

func sampleFactory() *config.LoadedFactory {
	env := config.Environment{
		APIVersion: config.APIVersion,
		Kind:       "Environment",
		Metadata:   config.EnvironmentMetadata{Name: "default"},
		Sandbox:    config.SandboxConfig{Type: "remote"},
	}
	return &config.LoadedFactory{
		Factory: config.Factory{
			Metadata:    config.FactoryMetadata{Name: "ansible"},
			Credentials: []config.CredentialRef{{ID: "github-ansible-pat", Type: "bearer_token"}},
		},
		Environments: map[string]config.Environment{"default": env},
		Automations: []config.ResolvedAutomation{
			{
				DisplayName:             "ansible/implement",
				Name:                    "implement",
				Enabled:                 false,
				Schedule:                "0 2 * * *",
				TimeZone:                "America/Los_Angeles",
				Agent:                   "antigravity-preview-09-2026",
				Model:                   "gemini-3.8-flash",
				MaxTotalTokens:          500000,
				ExecutionTimeoutSeconds: 1800,
				MaxConsecutiveFailures:  3,
				EnvironmentName:         "default",
				Environment:             env,
				RenderedPrompt:          "Implement prompt v2",
			},
			{
				DisplayName:             "ansible/wayfinding",
				Name:                    "wayfinding",
				Enabled:                 true,
				Schedule:                "0 1 * * *",
				TimeZone:                "America/Los_Angeles",
				Agent:                   "antigravity-preview-09-2026",
				Model:                   "gemini-3.5-flash-lite",
				MaxTotalTokens:          400000,
				ExecutionTimeoutSeconds: 1200,
				MaxConsecutiveFailures:  3,
				EnvironmentName:         "default",
				Environment:             env,
				RenderedPrompt:          "Wayfinding prompt v1",
			},
		},
	}
}

func TestComputePlanAndApply(t *testing.T) {
	loaded := sampleFactory()

	existingWayfinding := BuildDesiredTrigger(loaded.Automations[1])
	existingWayfinding.ID = "trg-wf-1"

	// Simulate:
	// - ansible/implement does not exist yet (and wants enabled: false -> create + pause)
	// - ansible/wayfinding exists and matches exactly (unchanged)
	// - ansible/legacy exists live but is not in YAML (orphan)
	// - other-factory/nightly belongs to a different factory (must be ignored!)
	liveTriggers := []gemini.Trigger{
		existingWayfinding,
		{ID: "trg-legacy", DisplayName: "ansible/legacy", Schedule: "0 3 * * *", TimeZone: "UTC", Status: "active"},
		{ID: "trg-other", DisplayName: "other-factory/nightly", Schedule: "0 4 * * *", TimeZone: "UTC", Status: "active"},
	}
	liveCreds := []gemini.Credential{{ID: "github-ansible-pat", Type: "bearer_token"}}

	plan := ComputePlan(loaded, liveTriggers, liveCreds, false)
	if len(plan.MissingCredentials) != 0 {
		t.Fatalf("unexpected missing credentials: %v", plan.MissingCredentials)
	}
	if len(plan.Actions) != 3 {
		t.Fatalf("expected 3 actions (create, unchanged, orphan), got %d: %+v", len(plan.Actions), plan.Actions)
	}
	if plan.Actions[0].Type != ActionCreate || plan.Actions[0].DisplayName != "ansible/implement" {
		t.Errorf("action[0] = %+v, want create ansible/implement", plan.Actions[0])
	}
	if plan.Actions[1].Type != ActionUnchanged || plan.Actions[1].DisplayName != "ansible/wayfinding" {
		t.Errorf("action[1] = %+v, want unchanged ansible/wayfinding", plan.Actions[1])
	}
	if plan.Actions[2].Type != ActionOrphan || plan.Actions[2].DisplayName != "ansible/legacy" {
		t.Errorf("action[2] = %+v, want orphan ansible/legacy", plan.Actions[2])
	}

	api := &fakeAPI{}
	logs, err := Apply(context.Background(), api, plan)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if len(api.created) != 1 {
		t.Fatalf("expected 1 created trigger, got %d", len(api.created))
	}
	if api.updated["trg-new-1"]["status"] != "paused" {
		t.Errorf("expected newly created disabled trigger to be paused, got patch: %+v", api.updated["trg-new-1"])
	}
	if len(api.deleted) != 0 {
		t.Errorf("orphan must not be deleted without --prune, got deleted: %v", api.deleted)
	}
	md := FormatPlanMarkdown(plan)
	if !strings.Contains(md, "`+ create`") || !strings.Contains(md, "`! orphan`") {
		t.Errorf("unexpected markdown plan:\n%s", md)
	}
	_ = logs

	// Now test --prune deletes orphan
	prunePlan := ComputePlan(loaded, liveTriggers, liveCreds, true)
	if prunePlan.Actions[2].Type != ActionDelete {
		t.Fatalf("expected delete with prune=true, got %s", prunePlan.Actions[2].Type)
	}
	api2 := &fakeAPI{}
	if _, err := Apply(context.Background(), api2, prunePlan); err != nil {
		t.Fatalf("Apply with prune failed: %v", err)
	}
	if len(api2.deleted) != 1 || api2.deleted[0] != "trg-legacy" {
		t.Errorf("expected trg-legacy deleted, got %v", api2.deleted)
	}
}

func TestApplyBlocksWhenCredentialMissing(t *testing.T) {
	loaded := sampleFactory()
	plan := ComputePlan(loaded, nil, nil, false)
	if len(plan.MissingCredentials) != 1 || plan.MissingCredentials[0] != "github-ansible-pat" {
		t.Fatalf("expected github-ansible-pat missing, got %v", plan.MissingCredentials)
	}
	_, err := Apply(context.Background(), &fakeAPI{}, plan)
	if err == nil || !strings.Contains(err.Error(), "missing required Gemini credentials") {
		t.Fatalf("expected missing credential error, got: %v", err)
	}
}

func TestApplyStatusOnlyPatchVsImmutableReplace(t *testing.T) {
	loaded := sampleFactory()

	// 1. ansible/implement exists live as active, but YAML wants paused -> status-only PATCH, no delete/create.
	liveImpl := BuildDesiredTrigger(loaded.Automations[0])
	liveImpl.ID = "trg-impl-1"
	liveImpl.Status = "active"

	// 2. ansible/wayfinding exists live with an old schedule -> immutable change -> delete + recreate.
	liveWF := BuildDesiredTrigger(loaded.Automations[1])
	liveWF.ID = "trg-wf-1"
	liveWF.Schedule = "0 0 * * *"

	plan := ComputePlan(loaded, []gemini.Trigger{liveImpl, liveWF}, []gemini.Credential{{ID: "github-ansible-pat"}}, false)
	api := &fakeAPI{}
	if _, err := Apply(context.Background(), api, plan); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}

	if patch := api.updated["trg-impl-1"]; len(patch) != 1 || patch["status"] != "paused" {
		t.Errorf("expected status-only PATCH for trg-impl-1, got %+v", patch)
	}
	if len(api.deleted) != 1 || api.deleted[0] != "trg-wf-1" {
		t.Errorf("expected immutable change on trg-wf-1 to delete old trigger, got deleted=%v", api.deleted)
	}
	if len(api.created) != 1 || api.created[0].DisplayName != "ansible/wayfinding" {
		t.Errorf("expected immutable change on trg-wf-1 to recreate trigger, got created=%+v", api.created)
	}
}

func TestComputePlanMultiProviderSkipsInteractionsAndProtectsSiblingOrphans(t *testing.T) {
	env := config.Environment{
		APIVersion: config.APIVersion,
		Kind:       "Environment",
		Metadata:   config.EnvironmentMetadata{Name: "default"},
		Sandbox:    config.SandboxConfig{Type: "remote"},
	}
	trigFast := config.ProviderConfig{Type: config.ProviderTypeGeminiTriggers, Agent: "agent-fast", Model: "gemini-3.5-flash-lite"}
	trigDeep := config.ProviderConfig{Type: config.ProviderTypeGeminiTriggers, Agent: "agent-deep", Model: "gemini-4-hydrogen"}
	interCfg := config.ProviderConfig{Type: config.ProviderTypeGeminiInteractions, Agent: "agent-exec"}

	loaded := &config.LoadedFactory{
		Factory: config.Factory{
			Metadata: config.FactoryMetadata{Name: "studio"},
		},
		Providers: map[string]config.ProviderConfig{
			"triggers-fast": trigFast,
			"triggers-deep": trigDeep,
			"interactions":  interCfg,
		},
		Environments: map[string]config.Environment{"default": env},
		Automations: []config.ResolvedAutomation{
			{
				DisplayName:             "studio/triage",
				Name:                    "triage",
				Enabled:                 true,
				Schedule:                "0 2 * * *",
				TimeZone:                "UTC",
				ProviderName:            "triggers-fast",
				ProviderNames:           []string{"triggers-fast", "interactions"},
				MaxTotalTokens:          100000,
				ExecutionTimeoutSeconds: 600,
				MaxConsecutiveFailures:  3,
				EnvironmentName:         "default",
				Environment:             env,
				Providers: []config.ProviderBinding{
					{ProviderName: "triggers-fast", Provider: trigFast, DisplayName: "studio/triage", Agent: trigFast.Agent, Model: trigFast.Model, RenderedPrompt: "triage"},
					{ProviderName: "interactions", Provider: interCfg, DisplayName: "studio/triage", Agent: interCfg.Agent, Model: "gemini-3.8-flash", RenderedPrompt: "triage"},
				},
			},
			{
				DisplayName:             "studio/fixit",
				Name:                    "fixit",
				Enabled:                 true,
				Schedule:                "0 3 * * *",
				TimeZone:                "UTC",
				ProviderName:            "triggers-deep",
				ProviderNames:           []string{"triggers-deep"},
				MaxTotalTokens:          200000,
				ExecutionTimeoutSeconds: 600,
				MaxConsecutiveFailures:  3,
				EnvironmentName:         "default",
				Environment:             env,
				Providers: []config.ProviderBinding{
					{ProviderName: "triggers-deep", Provider: trigDeep, DisplayName: "studio/fixit", Agent: trigDeep.Agent, Model: trigDeep.Model, RenderedPrompt: "fixit"},
				},
			},
		},
	}

	liveFixit := BuildDesiredTriggerForBinding(loaded.Automations[1], loaded.Automations[1].Providers[0])
	liveFixit.ID = "trg-fixit-1"

	// Full plan: creates studio/triage (triggers-fast), leaves studio/fixit unchanged, skips interactions binding.
	fullPlan := ComputePlan(loaded, []gemini.Trigger{liveFixit}, nil, false)
	if fullPlan.SkippedNonTriggerBindings != 1 {
		t.Fatalf("SkippedNonTriggerBindings = %d, want 1", fullPlan.SkippedNonTriggerBindings)
	}
	if len(fullPlan.Actions) != 2 {
		t.Fatalf("got %d actions, want 2: %+v", len(fullPlan.Actions), fullPlan.Actions)
	}
	if fullPlan.Actions[0].Type != ActionCreate || fullPlan.Actions[0].DisplayName != "studio/triage" || fullPlan.Actions[0].ProviderName != "triggers-fast" {
		t.Errorf("action[0] = %+v", fullPlan.Actions[0])
	}
	if fullPlan.Actions[1].Type != ActionUnchanged || fullPlan.Actions[1].DisplayName != "studio/fixit" {
		t.Errorf("action[1] = %+v", fullPlan.Actions[1])
	}

	// Filtered plan for triggers-fast with OwnedDisplayNames containing sibling triggers-deep's studio/fixit:
	// studio/fixit MUST NOT be marked as an orphan/delete!
	filtered := ComputePlanWithOptions(loaded, []gemini.Trigger{liveFixit}, nil, PlanOptions{
		Prune:         true,
		ProviderNames: []string{"triggers-fast"},
		OwnedDisplayNames: map[string]bool{
			"studio/triage": true,
			"studio/fixit":  true,
		},
		ProviderLabel: "triggers-fast",
	})
	if len(filtered.Actions) != 1 || filtered.Actions[0].DisplayName != "studio/triage" {
		t.Fatalf("filtered plan should only act on studio/triage and not orphan studio/fixit: %+v", filtered.Actions)
	}
	txt := FormatPlanText(filtered)
	if !strings.Contains(txt, "provider: triggers-fast") || !strings.Contains(txt, "non-trigger providers") {
		t.Errorf("unexpected plan text:\n%s", txt)
	}
	md := FormatPlanMarkdown(filtered)
	if !strings.Contains(md, "provider `triggers-fast`") || !strings.Contains(md, "non-trigger providers") {
		t.Errorf("unexpected plan markdown:\n%s", md)
	}
}

func TestDiffTriggersDetectsEveryFieldAndApplyPropagatesErrors(t *testing.T) {
	base := BuildDesiredTrigger(sampleFactory().Automations[1])
	base.Status = "active"

	mutations := []struct {
		name   string
		mutate func(*gemini.Trigger)
		want   string
	}{
		{"schedule", func(tr *gemini.Trigger) { tr.Schedule = "0 9 * * *" }, "schedule:"},
		{"time_zone", func(tr *gemini.Trigger) { tr.TimeZone = "UTC" }, "time_zone:"},
		{"status", func(tr *gemini.Trigger) { tr.Status = "paused" }, "status:"},
		{"max_consecutive_failures", func(tr *gemini.Trigger) { tr.MaxConsecutiveFailures = 9 }, "max_consecutive_failures:"},
		{"execution_timeout_seconds", func(tr *gemini.Trigger) { tr.ExecutionTimeoutSeconds = 300 }, "execution_timeout_seconds:"},
		{"agent", func(tr *gemini.Trigger) { tr.Interaction.Agent = "old-agent" }, "agent:"},
		{"agent_config", func(tr *gemini.Trigger) { tr.Interaction.AgentConfig.Model = "old-model" }, "agent_config:"},
		{"prompt", func(tr *gemini.Trigger) { tr.Interaction.Input = gemini.InputParts{{Type: "text", Text: "old"}} }, "prompt:"},
		{"environment", func(tr *gemini.Trigger) { tr.Interaction.Environment.Env = gemini.EnvMap{"A": "1"} }, "environment:"},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			live := base
			live.Interaction = base.Interaction
			tc.mutate(&live)
			changes := diffTriggers(base, live)
			if len(changes) != 1 || !strings.Contains(changes[0], tc.want) {
				t.Fatalf("diffTriggers(%s) = %v, want substring %q", tc.name, changes, tc.want)
			}
		})
	}

	// Verify Apply propagates API failures cleanly.
	errBoom := errors.New("boom")
	failingCreate := &errAPI{createErr: errBoom}
	planCreate := Plan{Actions: []PlanAction{{Type: ActionCreate, DisplayName: "f/a", Desired: &base}}}
	if _, err := Apply(context.Background(), failingCreate, planCreate); !errors.Is(err, errBoom) {
		t.Errorf("expected create error, got: %v", err)
	}
	failingDel := &errAPI{deleteErr: errBoom}
	planDel := Plan{Actions: []PlanAction{{Type: ActionDelete, DisplayName: "f/a", TriggerID: "t1"}}}
	if _, err := Apply(context.Background(), failingDel, planDel); !errors.Is(err, errBoom) {
		t.Errorf("expected delete error, got: %v", err)
	}
	failingUpd := &errAPI{updateErr: errBoom}
	planPatch := Plan{Actions: []PlanAction{{Type: ActionUpdate, DisplayName: "f/a", TriggerID: "t1", Desired: &base, Changes: []string{"status: paused -> active"}}}}
	if _, err := Apply(context.Background(), failingUpd, planPatch); !errors.Is(err, errBoom) {
		t.Errorf("expected status patch error, got: %v", err)
	}
}

type errAPI struct {
	createErr error
	updateErr error
	deleteErr error
}

func (e *errAPI) CreateTrigger(_ context.Context, t gemini.Trigger) (gemini.Trigger, error) {
	return t, e.createErr
}
func (e *errAPI) UpdateTrigger(_ context.Context, id string, _ map[string]any) (gemini.Trigger, error) {
	return gemini.Trigger{ID: id}, e.updateErr
}
func (e *errAPI) DeleteTrigger(_ context.Context, _ string) error {
	return e.deleteErr
}
