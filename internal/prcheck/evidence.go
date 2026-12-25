package prcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
)

// PlaytestReportSchema identifies the report format check-pr accepts.
const PlaytestReportSchema = "agent-factory/playtest-report/v1"

const maxEvidenceBytes = 4 << 20

// PlaytestReport is what a repo-owned recorder writes after driving the game.
type PlaytestReport struct {
	Schema       string         `json:"schema"`
	Status       string         `json:"status"` // "completed" when the whole plan ran
	InitialState map[string]any `json:"initial_state,omitempty"`
	FinalState   map[string]any `json:"final_state"`
	Events       []string       `json:"events,omitempty"`
	Errors       []string       `json:"errors,omitempty"`
	Video        string         `json:"video,omitempty"`
}

// clearEvidence deletes a stale or committed report, so only the verify step that is
// about to run can supply it. os.Root stops a symlink in the PR from redirecting the
// delete outside the checkout.
func clearEvidence(dir string, e config.EvidenceConfig) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.FromSlash(e.Path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func readEvidence(dir string, e config.EvidenceConfig) (*PlaytestReport, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := filepath.FromSlash(e.Path)
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("verify step %q did not write %s", e.Verify, e.Path)
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read %s", e.Path)
	}
	// Opening a FIFO or device would block, and a link could point at a committed file.
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", e.Path)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s", e.Path)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxEvidenceBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s", e.Path)
	}
	if len(raw) > maxEvidenceBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", e.Path, maxEvidenceBytes)
	}
	var r PlaytestReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s is not a valid JSON playtest report", e.Path)
	}
	if r.Schema != PlaytestReportSchema {
		return nil, fmt.Errorf("%s must declare schema %q", e.Path, PlaytestReportSchema)
	}
	return &r, nil
}

// checkEvidence grades one freshly generated report. A failed assertion fails the PR;
// an assertion the report has no observation for needs a human, because it is unproven
// rather than disproven.
func checkEvidence(rep *Report, dir string, e config.EvidenceConfig) {
	check := "evidence: " + e.Name
	r, err := readEvidence(dir, e)
	if err != nil {
		rep.add(Fail, check, err.Error())
		return
	}
	if r.Status != "completed" {
		rep.add(Fail, check, "the playtest did not complete")
		return
	}
	if len(r.Errors) > 0 {
		rep.add(Fail, check, fmt.Sprintf("the playtest reported %d runtime error(s)", len(r.Errors)))
		return
	}
	var failed, unproven []string
	for _, a := range e.Assertions {
		level, got := evaluateAssertion(a, r)
		switch level {
		case Fail:
			failed = append(failed, a.Describe()+" ("+got+")")
		case NeedsReview:
			unproven = append(unproven, a.Describe()+" ("+got+")")
		}
	}
	if len(failed) > 0 {
		rep.add(Fail, check, "failed: "+strings.Join(failed, "; "))
	}
	if len(unproven) > 0 {
		rep.add(NeedsReview, check, "not proven: "+strings.Join(unproven, "; "))
	}
	if len(failed) == 0 && len(unproven) == 0 {
		rep.add(Pass, check, fmt.Sprintf("all %d assertion(s) hold", len(e.Assertions)))
	}
}

func evaluateAssertion(a config.EvidenceAssertion, r *PlaytestReport) (Level, string) {
	if a.Op == "event_occurred" {
		for _, e := range r.Events {
			if e == a.Event {
				return Pass, ""
			}
		}
		if r.Events == nil {
			return NeedsReview, "the report records no events"
		}
		return Fail, "event not observed"
	}

	got, ok := lookup(r.FinalState, a.Path)
	if !ok {
		return NeedsReview, "not in final_state"
	}
	want := jsonValue(a.Value)
	if a.Op == "equals" {
		return verdictOf(reflect.DeepEqual(got, want)), "got " + show(got)
	}

	n, ok := got.(float64)
	if !ok {
		return NeedsReview, "final value is not a number"
	}
	if a.Op == "delta" {
		before, ok := lookup(r.InitialState, a.Path)
		start, isNumber := before.(float64)
		if !ok || !isNumber {
			return NeedsReview, "no numeric value in initial_state"
		}
		n -= start
	}
	limit, _ := want.(float64)
	var holds bool
	switch a.Comparison {
	case "eq":
		holds = n == limit
	case "lt":
		holds = n < limit
	case "lte":
		holds = n <= limit
	case "gt":
		holds = n > limit
	case "gte":
		holds = n >= limit
	}
	return verdictOf(holds), "got " + show(n)
}

func verdictOf(holds bool) Level {
	if holds {
		return Pass
	}
	return Fail
}

func lookup(state map[string]any, path string) (any, bool) {
	var cur any = state
	for _, key := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[key]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// jsonValue converts a YAML value to the types encoding/json decodes, so 1 equals 1.0.
func jsonValue(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// show quotes an observed value. The PR controls it, so it is kept short and inside a
// code span rather than being interpreted as Markdown in the PR comment.
func show(v any) string {
	b, _ := json.Marshal(v)
	s := []rune(strings.ReplaceAll(string(b), "`", "'"))
	if len(s) > 80 {
		s = append(s[:80], '…')
	}
	return "`" + string(s) + "`"
}
