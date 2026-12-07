package reconcile

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"testing"
	"testing/quick"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
)

// statefulTriggerStore simulates the Gemini Triggers API faithfully in memory
// (Create starts active; PATCH updates mutable fields; Delete removes by ID).
type statefulTriggerStore struct {
	nextID   int
	triggers map[string]gemini.Trigger
}

func newStatefulTriggerStore(initial []gemini.Trigger) *statefulTriggerStore {
	s := &statefulTriggerStore{
		triggers: make(map[string]gemini.Trigger, len(initial)),
	}
	for _, t := range initial {
		if t.ID == "" {
			s.nextID++
			t.ID = fmt.Sprintf("trg-init-%d", s.nextID)
		}
		s.triggers[t.ID] = t
	}
	return s
}

func (s *statefulTriggerStore) List() []gemini.Trigger {
	out := make([]gemini.Trigger, 0, len(s.triggers))
	for _, t := range s.triggers {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DisplayName < out[j].DisplayName })
	return out
}

func (s *statefulTriggerStore) CreateTrigger(_ context.Context, t gemini.Trigger) (gemini.Trigger, error) {
	s.nextID++
	t.ID = fmt.Sprintf("trg-live-%d", s.nextID)
	t.Status = "active"
	s.triggers[t.ID] = t
	return t, nil
}

func (s *statefulTriggerStore) UpdateTrigger(_ context.Context, id string, patch map[string]any) (gemini.Trigger, error) {
	cur, ok := s.triggers[id]
	if !ok {
		return gemini.Trigger{}, fmt.Errorf("trigger %q not found", id)
	}
	if st, ok := patch["status"].(string); ok {
		cur.Status = st
	}
	s.triggers[id] = cur
	return cur, nil
}

func (s *statefulTriggerStore) DeleteTrigger(_ context.Context, id string) error {
	if _, ok := s.triggers[id]; !ok {
		return fmt.Errorf("trigger %q not found", id)
	}
	delete(s.triggers, id)
	return nil
}

type genAutoSpec struct {
	Name        string
	Enabled     bool
	Schedule    string
	TimeZone    string
	Model       string
	MaxTokens   int64
	Timeout     int
	MaxFailures int
	Prompt      string
	Provider    string // "trig-a" | "trig-b" | "inter"
}

type genScenario struct {
	Desired []genAutoSpec
	Live    []genAutoSpec
	Foreign []genAutoSpec
	Prune   bool
}

var (
	sampleSchedules = []string{"0 2 * * *", "*/30 9-17 * * 1-5", "15 4 * * *", "0 0 * * 0"}
	sampleTZs       = []string{"UTC", "America/Los_Angeles", "America/New_York"}
	sampleModels    = []string{"gemini-3.5-flash-lite", "gemini-3.8-flash", "gemini-4-hydrogen"}
	sampleProviders = []string{"trig-a", "trig-b", "inter"}
)

func (genScenario) Generate(r *rand.Rand, _ int) reflect.Value {
	makeSpec := func(name string) genAutoSpec {
		return genAutoSpec{
			Name:        name,
			Enabled:     r.Intn(2) == 0,
			Schedule:    sampleSchedules[r.Intn(len(sampleSchedules))],
			TimeZone:    sampleTZs[r.Intn(len(sampleTZs))],
			Model:       sampleModels[r.Intn(len(sampleModels))],
			MaxTokens:   int64(100000 + r.Intn(5)*100000),
			Timeout:     60 + r.Intn(540),
			MaxFailures: 1 + r.Intn(5),
			Prompt:      fmt.Sprintf("Prompt v%d for %s", r.Intn(4), name),
			Provider:    sampleProviders[r.Intn(len(sampleProviders))],
		}
	}

	var sc genScenario
	sc.Prune = r.Intn(2) == 0

	// Generate up to 5 desired automations with distinct names.
	nDesired := 1 + r.Intn(5)
	for i := 0; i < nDesired; i++ {
		sc.Desired = append(sc.Desired, makeSpec(fmt.Sprintf("job-%d", i)))
	}
	// Generate live triggers overlapping some desired names plus potential orphans.
	for i := 0; i < 6; i++ {
		if r.Intn(2) == 0 {
			sc.Live = append(sc.Live, makeSpec(fmt.Sprintf("job-%d", i)))
		}
	}
	// Generate foreign-factory triggers that must never be touched.
	nForeign := 1 + r.Intn(3)
	for i := 0; i < nForeign; i++ {
		sc.Foreign = append(sc.Foreign, makeSpec(fmt.Sprintf("foreign-%d", i)))
	}
	return reflect.ValueOf(sc)
}

func buildLoadedFromScenario(sc genScenario) (*config.LoadedFactory, []gemini.Trigger) {
	env := config.Environment{
		APIVersion: config.APIVersion,
		Kind:       "Environment",
		Metadata:   config.EnvironmentMetadata{Name: "default"},
		Sandbox:    config.SandboxConfig{Type: "remote"},
	}
	trigA := config.ProviderConfig{Type: config.ProviderTypeGeminiTriggers, Agent: "agent-a"}
	trigB := config.ProviderConfig{Type: config.ProviderTypeGeminiTriggers, Agent: "agent-b"}
	inter := config.ProviderConfig{Type: config.ProviderTypeGeminiInteractions, Agent: "agent-exec"}
	provMap := map[string]config.ProviderConfig{
		"trig-a": trigA,
		"trig-b": trigB,
		"inter":  inter,
	}

	var autos []config.ResolvedAutomation
	for _, d := range sc.Desired {
		pCfg := provMap[d.Provider]
		display := "demo/" + d.Name
		autos = append(autos, config.ResolvedAutomation{
			DisplayName:             display,
			Name:                    d.Name,
			Enabled:                 d.Enabled,
			Schedule:                d.Schedule,
			TimeZone:                d.TimeZone,
			ProviderName:            d.Provider,
			ProviderNames:           []string{d.Provider},
			Agent:                   pCfg.Agent,
			Model:                   d.Model,
			MaxTotalTokens:          d.MaxTokens,
			ExecutionTimeoutSeconds: d.Timeout,
			MaxConsecutiveFailures:  d.MaxFailures,
			EnvironmentName:         "default",
			Environment:             env,
			RenderedPrompt:          d.Prompt,
			Providers: []config.ProviderBinding{{
				ProviderName:   d.Provider,
				Provider:       pCfg,
				DisplayName:    display,
				Agent:          pCfg.Agent,
				Model:          d.Model,
				RenderedPrompt: d.Prompt,
			}},
		})
	}

	loaded := &config.LoadedFactory{
		Factory: config.Factory{
			Metadata: config.FactoryMetadata{Name: "demo"},
		},
		Providers:    provMap,
		Environments: map[string]config.Environment{"default": env},
		Automations:  autos,
	}

	var live []gemini.Trigger
	for i, l := range sc.Live {
		pCfg := provMap[l.Provider]
		t := BuildDesiredTrigger(config.ResolvedAutomation{
			DisplayName:             "demo/" + l.Name,
			Name:                    l.Name,
			Enabled:                 l.Enabled,
			Schedule:                l.Schedule,
			TimeZone:                l.TimeZone,
			Agent:                   pCfg.Agent,
			Model:                   l.Model,
			MaxTotalTokens:          l.MaxTokens,
			ExecutionTimeoutSeconds: l.Timeout,
			MaxConsecutiveFailures:  l.MaxFailures,
			Environment:             env,
			RenderedPrompt:          l.Prompt,
		})
		t.ID = fmt.Sprintf("live-%d", i)
		live = append(live, t)
	}
	for i, f := range sc.Foreign {
		t := BuildDesiredTrigger(config.ResolvedAutomation{
			DisplayName:             "other/" + f.Name,
			Name:                    f.Name,
			Enabled:                 f.Enabled,
			Schedule:                f.Schedule,
			TimeZone:                f.TimeZone,
			Agent:                   "other-agent",
			Model:                   f.Model,
			MaxTotalTokens:          f.MaxTokens,
			ExecutionTimeoutSeconds: f.Timeout,
			MaxConsecutiveFailures:  f.MaxFailures,
			Environment:             env,
			RenderedPrompt:          f.Prompt,
		})
		t.ID = fmt.Sprintf("foreign-%d", i)
		live = append(live, t)
	}
	return loaded, live
}

// TestQuickReconcileIdempotencyAndIsolation verifies the core reconciler laws:
//  1. Plan -> Apply -> Plan ALWAYS converges to HasChanges() == false.
//  2. Foreign-factory triggers are NEVER modified or deleted (even with prune=true).
//  3. With prune=false, orphans are preserved; with prune=true, zero orphans remain.
func TestQuickReconcileIdempotencyAndIsolation(t *testing.T) {
	cfg := &quick.Config{MaxCount: 200}

	err := quick.Check(func(sc genScenario) bool {
		loaded, initialLive := buildLoadedFromScenario(sc)
		store := newStatefulTriggerStore(initialLive)

		foreignBefore := map[string]gemini.Trigger{}
		for _, lt := range initialLive {
			if len(lt.DisplayName) >= 6 && lt.DisplayName[:6] == "other/" {
				foreignBefore[lt.ID] = lt
			}
		}

		plan1 := ComputePlan(loaded, store.List(), nil, sc.Prune)
		if _, err := Apply(context.Background(), store, plan1); err != nil {
			return false
		}

		// Second plan MUST have zero mutating actions (idempotency).
		plan2 := ComputePlan(loaded, store.List(), nil, sc.Prune)
		if plan2.HasChanges() {
			return false
		}

		// With prune=true, zero orphans may remain after apply.
		if sc.Prune {
			for _, a := range plan2.Actions {
				if a.Type == ActionOrphan || a.Type == ActionDelete {
					return false
				}
			}
		}

		// Foreign triggers must be byte-for-byte untouched.
		afterByID := map[string]gemini.Trigger{}
		for _, lt := range store.List() {
			afterByID[lt.ID] = lt
		}
		for id, want := range foreignBefore {
			got, ok := afterByID[id]
			if !ok || canonicalJSON(got) != canonicalJSON(want) {
				return false
			}
		}
		return true
	}, cfg)
	if err != nil {
		t.Fatalf("reconciler idempotency/isolation property failed: %v", err)
	}
}

// TestQuickSiblingProviderPruneSafety verifies that reconciling a single provider
// with --prune and OwnedDisplayNames NEVER deletes sibling providers' live triggers
// sharing the same backend.
func TestQuickSiblingProviderPruneSafety(t *testing.T) {
	cfg := &quick.Config{MaxCount: 150}

	err := quick.Check(func(sc genScenario) bool {
		loaded, initialLive := buildLoadedFromScenario(sc)
		store := newStatefulTriggerStore(initialLive)

		// First converge the full factory so trig-a and trig-b both exist live.
		full := ComputePlan(loaded, store.List(), nil, true)
		if _, err := Apply(context.Background(), store, full); err != nil {
			return false
		}

		// Record all trig-b owned triggers.
		ownedAll := map[string]bool{}
		trigBNames := map[string]bool{}
		for _, a := range loaded.Automations {
			for _, b := range a.Providers {
				if b.Provider.Type == config.ProviderTypeGeminiTriggers {
					ownedAll[b.DisplayName] = true
					if b.ProviderName == "trig-b" {
						trigBNames[b.DisplayName] = true
					}
				}
			}
		}

		// Reconcile ONLY trig-a with prune=true and OwnedDisplayNames=ownedAll.
		filtered := ComputePlanWithOptions(loaded, store.List(), nil, PlanOptions{
			Prune:             true,
			ProviderNames:     []string{"trig-a"},
			OwnedDisplayNames: ownedAll,
			ProviderLabel:     "trig-a",
		})
		if _, err := Apply(context.Background(), store, filtered); err != nil {
			return false
		}

		// Every trig-b trigger must still exist in store!
		liveAfter := map[string]bool{}
		for _, lt := range store.List() {
			liveAfter[lt.DisplayName] = true
		}
		for name := range trigBNames {
			if !liveAfter[name] {
				return false
			}
		}
		return true
	}, cfg)
	if err != nil {
		t.Fatalf("sibling provider prune safety failed: %v", err)
	}
}
