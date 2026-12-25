package config

import (
	"strings"
	"testing"
)

func TestValidateEvidence(t *testing.T) {
	steps := []VerifyStep{{Name: "playtest", Run: "./verify/playtest.sh"}}
	valid := func() EvidenceConfig {
		return EvidenceConfig{
			Name: "core-loop", Type: EvidencePlaytestReport, Verify: "playtest", Path: "out/report.json",
			Assertions: []EvidenceAssertion{
				{Op: "equals", Path: "player.jumps", Value: 1},
				{Op: "compare", Path: "score", Comparison: "gte", Value: 10},
				{Op: "delta", Path: "player.x", Comparison: "gt", Value: 0.5},
				{Op: "event_occurred", Event: "level_complete"},
			},
		}
	}
	if err := validateEvidence([]EvidenceConfig{valid()}, steps); err != nil {
		t.Fatalf("valid evidence rejected: %v", err)
	}

	assertion := func(a EvidenceAssertion) func(*EvidenceConfig) {
		return func(e *EvidenceConfig) { e.Assertions = []EvidenceAssertion{a} }
	}
	tests := []struct {
		name string
		edit func(*EvidenceConfig)
		want string
	}{
		{"name", func(e *EvidenceConfig) { e.Name = "Core Loop" }, "name"},
		{"type", func(e *EvidenceConfig) { e.Type = "video" }, "not supported"},
		{"unknown step", func(e *EvidenceConfig) { e.Verify = "nope" }, "verify steps"},
		{"no assertions", func(e *EvidenceConfig) { e.Assertions = nil }, "at least one"},
		{"empty path", func(e *EvidenceConfig) { e.Path = "" }, "clean relative path"},
		{"parent path", func(e *EvidenceConfig) { e.Path = "../x.json" }, "clean relative path"},
		{"absolute path", func(e *EvidenceConfig) { e.Path = "/tmp/x.json" }, "clean relative path"},
		{"unclean path", func(e *EvidenceConfig) { e.Path = "a/../x.json" }, "clean relative path"},
		{"backslash path", func(e *EvidenceConfig) { e.Path = `a\x.json` }, "clean relative path"},
		{"git path", func(e *EvidenceConfig) { e.Path = ".GIT/config" }, ".git"},
		{"unknown op", assertion(EvidenceAssertion{Op: "matches", Path: "x"}), "must be equals"},
		{"equals without value", assertion(EvidenceAssertion{Op: "equals", Path: "x"}), "requires value"},
		{"equals without path", assertion(EvidenceAssertion{Op: "equals", Value: 1}), "requires path"},
		{"bad comparison", assertion(EvidenceAssertion{Op: "delta", Path: "x", Comparison: ">", Value: 1}), "comparison"},
		{"non-numeric compare", assertion(EvidenceAssertion{Op: "compare", Path: "x", Comparison: "gt", Value: "1"}), "numeric"},
		{"event with path", assertion(EvidenceAssertion{Op: "event_occurred", Event: "e", Path: "x"}), "no other field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := valid()
			tt.edit(&e)
			err := validateEvidence([]EvidenceConfig{e}, steps)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want an error containing %q", err, tt.want)
			}
		})
	}

	other := valid()
	if err := validateEvidence([]EvidenceConfig{valid(), other}, steps); err == nil {
		t.Error("duplicate name accepted")
	}
	other.Name = "other"
	if err := validateEvidence([]EvidenceConfig{valid(), other}, steps); err == nil {
		t.Error("duplicate path accepted")
	}
}

func TestEvidenceContractIsOptIn(t *testing.T) {
	a := ResolvedAutomation{Name: "x", Verify: []VerifyStep{{Name: "playtest", Run: "run"}}}
	if strings.Contains(RenderContract("f", a, nil), "### Evidence") {
		t.Fatal("contract without evidence changed, which would replace live triggers on upgrade")
	}
	a.Evidence = []EvidenceConfig{{
		Name: "core-loop", Type: EvidencePlaytestReport, Verify: "playtest", Path: "out/r.json",
		Assertions: []EvidenceAssertion{{Op: "delta", Path: "x", Comparison: "gt", Value: 2}, {Op: "event_occurred", Event: "won"}},
	}}
	got := RenderContract("f", a, nil)
	for _, want := range []string{"### Evidence", "`playtest` writes `out/r.json`", "change in x gt 2", `event "won" occurred`} {
		if !strings.Contains(got, want) {
			t.Errorf("contract missing %q:\n%s", want, got)
		}
	}
}
