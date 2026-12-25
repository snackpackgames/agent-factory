package config

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// EvidencePlaytestReport is a playtest report matching schemas/playtest-report.schema.json.
const EvidencePlaytestReport = "playtest_report"

var evidenceComparisons = map[string]bool{"eq": true, "lt": true, "lte": true, "gt": true, "gte": true}

func validateEvidence(items []EvidenceConfig, verify []VerifyStep) error {
	steps := map[string]bool{}
	for _, s := range verify {
		steps[s.Name] = true
	}
	names, paths := map[string]bool{}, map[string]bool{}
	for i, e := range items {
		field := fmt.Sprintf("output.evidence[%d]", i)
		if !stepNameRe.MatchString(e.Name) {
			return fmt.Errorf("%s.name %q must match %s", field, e.Name, stepNameRe.String())
		}
		if names[e.Name] {
			return fmt.Errorf("output.evidence: duplicate name %q", e.Name)
		}
		names[e.Name] = true
		if e.Type != EvidencePlaytestReport {
			return fmt.Errorf("%s.type %q is not supported (expected %q)", field, e.Type, EvidencePlaytestReport)
		}
		if !steps[e.Verify] {
			return fmt.Errorf("%s.verify %q must name one of this automation's verify steps", field, e.Verify)
		}
		if err := validateEvidencePath(e.Path); err != nil {
			return fmt.Errorf("%s.path %q %w", field, e.Path, err)
		}
		if key := strings.ToLower(e.Path); paths[key] {
			return fmt.Errorf("output.evidence: duplicate path %q", e.Path)
		} else {
			paths[key] = true
		}
		if len(e.Assertions) == 0 {
			return fmt.Errorf("%s.assertions needs at least one assertion; a report that asserts nothing proves nothing", field)
		}
		for j, a := range e.Assertions {
			if err := validateAssertion(a); err != nil {
				return fmt.Errorf("%s.assertions[%d]: %w", field, j, err)
			}
		}
	}
	return nil
}

// validateEvidencePath accepts only clean, slash-separated paths inside the repository:
// check-pr deletes this file before regenerating it.
func validateEvidencePath(p string) error {
	if p == "" || p == "." || strings.Contains(p, "\\") || path.Clean(p) != p || !filepath.IsLocal(filepath.FromSlash(p)) {
		return fmt.Errorf("must be a clean relative path inside the repository, using forward slashes")
	}
	if first, _, _ := strings.Cut(p, "/"); strings.EqualFold(first, ".git") {
		return fmt.Errorf("must not be inside .git")
	}
	return nil
}

func validateAssertion(a EvidenceAssertion) error {
	needsPath := func() error {
		if a.Path == "" || a.Event != "" {
			return fmt.Errorf("op %q requires path and does not accept event", a.Op)
		}
		return nil
	}
	switch a.Op {
	case "equals":
		if err := needsPath(); err != nil {
			return err
		}
		if a.Value == nil || a.Comparison != "" {
			return fmt.Errorf("op \"equals\" requires value and does not accept comparison")
		}
		if _, err := json.Marshal(a.Value); err != nil {
			return fmt.Errorf("value must be representable in JSON: %w", err)
		}
	case "compare", "delta":
		if err := needsPath(); err != nil {
			return err
		}
		if !evidenceComparisons[a.Comparison] {
			return fmt.Errorf("op %q requires comparison eq, lt, lte, gt or gte", a.Op)
		}
		b, err := json.Marshal(a.Value)
		var n float64
		if a.Value == nil || err != nil || json.Unmarshal(b, &n) != nil {
			return fmt.Errorf("op %q requires a numeric value", a.Op)
		}
	case "event_occurred":
		if a.Event == "" || a.Path != "" || a.Comparison != "" || a.Value != nil {
			return fmt.Errorf("op \"event_occurred\" requires event and accepts no other field")
		}
	default:
		return fmt.Errorf("op %q must be equals, compare, delta or event_occurred", a.Op)
	}
	return nil
}

// Describe renders the assertion for prompts and check-pr findings.
func (a EvidenceAssertion) Describe() string {
	value, _ := json.Marshal(a.Value)
	switch a.Op {
	case "equals":
		return fmt.Sprintf("%s equals %s", a.Path, value)
	case "compare":
		return fmt.Sprintf("%s %s %s", a.Path, a.Comparison, value)
	case "delta":
		return fmt.Sprintf("change in %s %s %s", a.Path, a.Comparison, value)
	default:
		return fmt.Sprintf("event %q occurred", a.Event)
	}
}

func writeEvidenceContract(b *strings.Builder, items []EvidenceConfig) {
	if len(items) == 0 {
		return
	}
	b.WriteString("\n### Evidence\n\n")
	b.WriteString("Each verify command named below writes a report. On your pull request the report is deleted, regenerated, and checked against these assertions, so do not commit or hand-edit it. ")
	b.WriteString("An assertion the report cannot prove sends the pull request to a human.\n\n")
	for _, e := range items {
		fmt.Fprintf(b, "- `%s` (`%s`): `%s` writes `%s`\n", e.Name, e.Type, e.Verify, e.Path)
		for _, a := range e.Assertions {
			fmt.Fprintf(b, "  - %s\n", a.Describe())
		}
	}
}
