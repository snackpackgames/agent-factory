package prcheck

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

const reportPath = "out/report.json"

func evidenceReport(assertions ...config.EvidenceAssertion) Report {
	return Report{IsAgentPR: true, Automation: &config.ResolvedAutomation{
		DisplayName: "game/slice", SourcePromptSHA256: "abc",
		Verify: []config.VerifyStep{{Name: "playtest", Run: "record"}, {Name: "later", Run: "later"}},
		Evidence: []config.EvidenceConfig{{
			Name: "core-loop", Type: config.EvidencePlaytestReport, Verify: "playtest", Path: reportPath, Assertions: assertions,
		}},
	}}
}

// runEvidence runs verify with a recorder that writes report ("" writes nothing).
func runEvidence(t *testing.T, rep *Report, dir, report string) Finding {
	t.Helper()
	run := func(_ context.Context, dir, command string) (string, int, error) {
		if command == "record" && report != "" {
			mustWrite(t, filepath.Join(dir, filepath.FromSlash(reportPath)), report)
		}
		if command == "later" {
			mustWrite(t, filepath.Join(dir, filepath.FromSlash(reportPath)), "overwritten")
		}
		return "", 0, nil
	}
	RunVerify(context.Background(), rep, nil, dir, time.Minute, run)
	for _, f := range rep.Findings {
		if f.Check == "evidence: core-loop" {
			return f
		}
	}
	t.Fatalf("no evidence finding in %+v", rep.Findings)
	return Finding{}
}

func TestEvidenceVerdicts(t *testing.T) {
	const good = `{"schema":"agent-factory/playtest-report/v1","status":"completed",
		"initial_state":{"player":{"x":1}},
		"final_state":{"player":{"x":4,"name":"a` + "`" + `b"},"jumps":1},"events":["jumped"]}`
	eq := func(path string, v any) config.EvidenceAssertion {
		return config.EvidenceAssertion{Op: "equals", Path: path, Value: v}
	}
	num := func(op, path, cmp string, v any) config.EvidenceAssertion {
		return config.EvidenceAssertion{Op: op, Path: path, Comparison: cmp, Value: v}
	}
	event := func(e string) config.EvidenceAssertion {
		return config.EvidenceAssertion{Op: "event_occurred", Event: e}
	}
	tests := []struct {
		name   string
		report string
		assert []config.EvidenceAssertion
		want   Level
		text   string
	}{
		{"all hold", good, []config.EvidenceAssertion{eq("jumps", 1), num("delta", "player.x", "eq", 3), num("compare", "player.x", "gte", 4), num("compare", "player.x", "lt", 5), event("jumped")}, Pass, "all 5"},
		{"equals fails", good, []config.EvidenceAssertion{eq("jumps", 2)}, Fail, "got `1`"},
		{"compare fails", good, []config.EvidenceAssertion{num("compare", "jumps", "gt", 1)}, Fail, "jumps gt 1"},
		{"delta fails", good, []config.EvidenceAssertion{num("delta", "player.x", "lte", 2)}, Fail, "got `3`"},
		{"event missing", good, []config.EvidenceAssertion{event("won")}, Fail, "not observed"},
		{"observed value cannot break out of its code span", good, []config.EvidenceAssertion{eq("player.name", "z")}, Fail, "a'b"},
		{"unobserved state", good, []config.EvidenceAssertion{eq("jumps", 1), eq("lives", 3)}, NeedsReview, "not in final_state"},
		{"non-numeric state", good, []config.EvidenceAssertion{num("compare", "player.name", "gt", 1)}, NeedsReview, "not a number"},
		{"delta without a start", good, []config.EvidenceAssertion{num("delta", "jumps", "gt", 0)}, NeedsReview, "initial_state"},
		{"events not recorded", `{"schema":"agent-factory/playtest-report/v1","status":"completed","final_state":{}}`, []config.EvidenceAssertion{event("won")}, NeedsReview, "no events"},
		{"not written", "", []config.EvidenceAssertion{eq("jumps", 1)}, Fail, "did not write"},
		{"not JSON", "nope", []config.EvidenceAssertion{eq("jumps", 1)}, Fail, "not a valid JSON"},
		{"wrong schema", `{"status":"completed"}`, []config.EvidenceAssertion{eq("jumps", 1)}, Fail, "must declare schema"},
		{"incomplete", `{"schema":"agent-factory/playtest-report/v1","status":"failed"}`, []config.EvidenceAssertion{eq("jumps", 1)}, Fail, "did not complete"},
		{"runtime errors", `{"schema":"agent-factory/playtest-report/v1","status":"completed","errors":["boom"]}`, []config.EvidenceAssertion{eq("jumps", 1)}, Fail, "1 runtime error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := evidenceReport(tt.assert...)
			f := runEvidence(t, &rep, t.TempDir(), tt.report)
			if f.Level != tt.want || !strings.Contains(f.Message, tt.text) {
				t.Fatalf("got %s %q, want %s containing %q", f.Level, f.Message, tt.want, tt.text)
			}
			if rep.Verdict() != tt.want {
				t.Fatalf("verdict = %s, want %s", rep.Verdict(), tt.want)
			}
		})
	}
}

func TestCommittedEvidenceIsNotTrusted(t *testing.T) {
	forged := `{"schema":"agent-factory/playtest-report/v1","status":"completed","final_state":{"jumps":1}}`
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, filepath.FromSlash(reportPath)), forged)
	rep := evidenceReport(config.EvidenceAssertion{Op: "equals", Path: "jumps", Value: 1})
	if f := runEvidence(t, &rep, dir, ""); f.Level != Fail || !strings.Contains(f.Message, "did not write") {
		t.Fatalf("committed report was accepted: %+v", f)
	}
}

func TestEvidenceSymlinkCannotEscapeCheckout(t *testing.T) {
	outside, dir := t.TempDir(), t.TempDir()
	victim := filepath.Join(outside, "report.json")
	mustWrite(t, victim, "keep me")
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	rep := evidenceReport(config.EvidenceAssertion{Op: "equals", Path: "jumps", Value: 1})
	ran := func(context.Context, string, string) (string, int, error) { return "", 0, nil }
	RunVerify(context.Background(), &rep, nil, dir, time.Minute, ran)
	if rep.Verdict() != Fail {
		t.Fatalf("verdict = %s, want fail", rep.Verdict())
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "keep me" {
		t.Fatalf("file outside the checkout was touched: %q, %v", b, err)
	}
}

func TestSkippedVerifyLeavesEvidenceUnproven(t *testing.T) {
	rep := evidenceReport(config.EvidenceAssertion{Op: "equals", Path: "jumps", Value: 1})
	MarkEvidenceUnchecked(&rep)
	if rep.Verdict() != NeedsReview {
		t.Fatalf("verdict = %s, want needs_review", rep.Verdict())
	}
	if md := FormatMarkdown(rep); !strings.Contains(md, "Needs human review") || strings.Contains(md, "All checks passed") {
		t.Errorf("markdown hides the verdict:\n%s", md)
	}
	if txt := FormatText(rep); !strings.Contains(txt, "NEEDS REVIEW") {
		t.Errorf("text hides the verdict:\n%s", txt)
	}
	rep.add(Fail, "x", "y")
	if rep.Verdict() != Fail {
		t.Error("a failure must outrank needs_review")
	}
}

func TestFormatJSON(t *testing.T) {
	rep := evidenceReport()
	hidden := []config.VerifyStep{{Name: "smoke", Run: "secret-command"}}
	fail := func(context.Context, string, string) (string, int, error) { return "secret-output", 1, nil }
	rep.Automation.Verify, rep.Automation.Evidence = nil, nil
	RunVerify(context.Background(), &rep, hidden, t.TempDir(), time.Minute, fail)
	b, err := FormatJSON(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "secret") {
		t.Fatalf("hidden check leaked:\n%s", b)
	}
	var got struct {
		Schema, Verdict, Automation string
		Findings                    []Finding
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Schema != ReportSchema || got.Verdict != "fail" || got.Automation != "game/slice" || len(got.Findings) != 1 {
		t.Fatalf("unexpected report: %+v", got)
	}
	b, _ = FormatJSON(Report{})
	if !strings.Contains(string(b), `"verdict": "skipped"`) || !strings.Contains(string(b), `"findings": []`) {
		t.Fatalf("unexpected non-agent report:\n%s", b)
	}
}

func TestPlaytestReportSchemaMatchesGoType(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "schemas", "playtest-report.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]struct {
			Const string `json:"const"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	var fromSchema, fromGo []string
	for k := range schema.Properties {
		fromSchema = append(fromSchema, k)
	}
	typ := reflect.TypeOf(PlaytestReport{})
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		fromGo = append(fromGo, name)
	}
	sort.Strings(fromSchema)
	sort.Strings(fromGo)
	if !reflect.DeepEqual(fromSchema, fromGo) || schema.Properties["schema"].Const != PlaytestReportSchema {
		t.Fatalf("schema drift: schema=%v go=%v", fromSchema, fromGo)
	}
}
