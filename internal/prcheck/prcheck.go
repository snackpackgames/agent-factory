// Package prcheck evaluates an agent-authored pull request against the factory's
// guardrails: frozen paths, the run-contract result block, and verify commands.
package prcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

// Level grades one finding.
type Level string

const (
	Pass Level = "pass"
	Warn Level = "warn"
	Fail Level = "fail"
	// NeedsReview marks a claim the available evidence neither proves nor disproves.
	NeedsReview Level = "needs_review"
)

// Skipped is the verdict for pull requests that are not agent-authored.
const Skipped Level = "skipped"

// ReportSchema identifies the machine-readable check-pr report.
const ReportSchema = "agent-factory/check-pr/v1"

// Finding is one check outcome.
type Finding struct {
	Level   Level  `json:"level"`
	Check   string `json:"check"`
	Message string `json:"message"`
	Detail  string `json:"detail,omitempty"` // optional preformatted detail (e.g. command output tail)
}

// Criterion is one done_when entry reported by the agent.
type Criterion struct {
	Criterion string `json:"criterion"`
	Met       bool   `json:"met"`
	Evidence  string `json:"evidence"`
}

// VerifyOutcome is one verify command result reported by the agent.
type VerifyOutcome struct {
	Name     string `json:"name"`
	ExitCode int    `json:"exit_code"`
}

// RunResult is the JSON result block agents append to PR descriptions.
type RunResult struct {
	Automation   string            `json:"automation"`
	PromptSHA256 string            `json:"prompt_sha256"`
	Model        string            `json:"model"`
	DoneWhen     []Criterion       `json:"done_when"`
	Verify       []VerifyOutcome   `json:"verify"`
	Artifacts    map[string]string `json:"artifacts"`
}

// ParseResultBlock extracts the last result block from a PR body.
// found is false when no block marker is present.
func ParseResultBlock(body string) (res *RunResult, found bool, err error) {
	idx := strings.LastIndex(body, config.ResultBlockMarker)
	if idx < 0 {
		return nil, false, nil
	}
	rest := body[idx+len(config.ResultBlockMarker):]
	end := strings.Index(rest, "-->")
	if end < 0 {
		return nil, true, fmt.Errorf("result block is not closed with -->")
	}
	var r RunResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(rest[:end])), &r); err != nil {
		return nil, true, fmt.Errorf("result block is not valid JSON: %w", err)
	}
	return &r, true, nil
}

// Input describes the PR under review. Loaded must come from the PR's base ref.
type Input struct {
	Loaded       *config.LoadedFactory
	Branch       string
	Body         string
	ChangedFiles []string
	// Automation, when set, is the caller's word for which automation opened the PR. The
	// result block is then ignored, so only what check-pr measures itself decides the verdict.
	Automation string
}

// Report is the full evaluation of one PR.
type Report struct {
	IsAgentPR  bool
	Automation *config.ResolvedAutomation
	Findings   []Finding
}

// Failed reports whether any finding failed.
func (r Report) Failed() bool {
	for _, f := range r.Findings {
		if f.Level == Fail {
			return true
		}
	}
	return false
}

// Verdict summarizes the report: any failure wins, then anything unproven.
func (r Report) Verdict() Level {
	if !r.IsAgentPR {
		return Skipped
	}
	return grade(r.Findings)
}

func grade(findings []Finding) Level {
	verdict := Pass
	for _, f := range findings {
		switch f.Level {
		case Fail:
			return Fail
		case NeedsReview:
			verdict = NeedsReview
		}
	}
	return verdict
}

// FormatJSON renders the report for repair routines and PR triage. Like the other
// formats, it names hidden checks but never includes their commands or output.
func FormatJSON(rep Report) ([]byte, error) {
	out := struct {
		Schema       string    `json:"schema"`
		Verdict      Level     `json:"verdict"`
		Automation   string    `json:"automation,omitempty"`
		PromptSHA256 string    `json:"prompt_sha256,omitempty"`
		Findings     []Finding `json:"findings"`
	}{Schema: ReportSchema, Verdict: rep.Verdict(), Findings: rep.Findings}
	if out.Findings == nil {
		out.Findings = []Finding{}
	}
	if rep.Automation != nil {
		out.Automation = rep.Automation.DisplayName
		out.PromptSHA256 = rep.Automation.SourcePromptSHA256
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func (r *Report) add(l Level, check, msg string) {
	r.Findings = append(r.Findings, Finding{Level: l, Check: check, Message: msg})
}

// Evaluate runs the static checks (everything except re-running verify commands).
func Evaluate(in Input) Report {
	lf := in.Loaded
	var rep Report

	if in.Automation != "" {
		rep.IsAgentPR = true
		rep.Automation = findAutomation(lf, in.Automation)
		if rep.Automation == nil {
			rep.add(Fail, "provenance", fmt.Sprintf("automation %q is not declared in the base config", in.Automation))
		}
		checkFrozen(&rep, lf.FrozenPaths, in.ChangedFiles)
		return rep
	}

	res, hasBlock, blockErr := ParseResultBlock(in.Body)
	// With branch_root disabled, only the result block marks a PR as agent-authored.
	onAgentBranch := lf.BranchRoot != "" && strings.HasPrefix(in.Branch, lf.BranchRoot)
	if !onAgentBranch && !hasBlock {
		return rep
	}
	rep.IsAgentPR = true

	// Identify the automation from the branch and/or the result block.
	var fromBranch, fromBlock string
	if onAgentBranch {
		fromBranch, _, _ = strings.Cut(strings.TrimPrefix(in.Branch, lf.BranchRoot), "/")
	}
	if res != nil {
		prefix := lf.Factory.Metadata.Name + "/"
		if strings.HasPrefix(res.Automation, prefix) {
			fromBlock = strings.TrimPrefix(res.Automation, prefix)
		} else if res.Automation != "" {
			rep.add(Fail, "provenance", fmt.Sprintf("result block names automation %q, which is not owned by factory %q", res.Automation, lf.Factory.Metadata.Name))
		}
	}
	name := fromBranch
	if name == "" {
		name = fromBlock
	}
	if fromBranch != "" && fromBlock != "" && fromBranch != fromBlock {
		rep.add(Fail, "provenance", fmt.Sprintf("branch says automation %q but result block says %q", fromBranch, fromBlock))
	}
	rep.Automation = findAutomation(lf, name)
	if rep.Automation == nil {
		rep.add(Fail, "provenance", fmt.Sprintf("could not match this PR to a declared automation (branch %q)", in.Branch))
	} else if p := rep.Automation.BranchPrefix; p != "" && !strings.HasPrefix(in.Branch, p) {
		rep.add(Warn, "branch", fmt.Sprintf("branch %q does not use the automation's prefix %q", in.Branch, p))
	}

	checkFrozen(&rep, lf.FrozenPaths, in.ChangedFiles)

	a := rep.Automation
	switch {
	case blockErr != nil:
		rep.add(Fail, "result block", blockErr.Error())
	case res == nil && a != nil && a.HasContract:
		rep.add(Fail, "result block", "missing: the automation's run contract requires a result block at the end of the PR description")
	case res == nil:
		rep.add(Warn, "result block", "missing: the automation declares no objective/verify/output, so there is no contract to check")
	default:
		checkResult(&rep, a, res)
	}
	return rep
}

func findAutomation(lf *config.LoadedFactory, name string) *config.ResolvedAutomation {
	for i := range lf.Automations {
		if lf.Automations[i].Name == name {
			return &lf.Automations[i]
		}
	}
	return nil
}

func checkFrozen(rep *Report, patterns, files []string) {
	if len(patterns) == 0 {
		return
	}
	var hits []string
	for _, p := range patterns {
		re, err := config.CompileGlob(p)
		if err != nil {
			rep.add(Fail, "frozen paths", fmt.Sprintf("invalid glob %q: %v", p, err))
			continue
		}
		for _, f := range files {
			if re.MatchString(f) {
				hits = append(hits, f)
			}
		}
	}
	hits = uniqueSorted(hits)
	if len(hits) > 0 {
		rep.add(Fail, "frozen paths", "modifies frozen paths: "+strings.Join(hits, ", "))
		return
	}
	rep.add(Pass, "frozen paths", fmt.Sprintf("%d changed file(s), none frozen", len(files)))
}

func checkResult(rep *Report, a *config.ResolvedAutomation, res *RunResult) {
	if a == nil {
		return
	}
	if res.PromptSHA256 != a.SourcePromptSHA256 {
		rep.add(Warn, "provenance", fmt.Sprintf("run used prompt sha256 %s, base config is now %s (prompt changed since this run, or the agent misreported it)", short(res.PromptSHA256), short(a.SourcePromptSHA256)))
	}
	if declared := a.UniqueModels(); len(declared) > 0 && res.Model != "" && !matchesDeclaredModel(declared, res.Model) {
		rep.add(Warn, "provenance", fmt.Sprintf("run reports model %q, base config declares %s", res.Model, formatDeclaredModels(declared)))
	}

	if a.Objective != nil {
		reported := map[string]Criterion{}
		for _, c := range res.DoneWhen {
			reported[strings.TrimSpace(c.Criterion)] = c
		}
		var missing, unmet []string
		for _, want := range a.Objective.DoneWhen {
			c, ok := reported[strings.TrimSpace(want)]
			switch {
			case !ok:
				missing = append(missing, want)
			case !c.Met:
				unmet = append(unmet, want)
			}
		}
		if len(missing) > 0 {
			rep.add(Fail, "done_when", "not reported: "+strings.Join(missing, "; "))
		}
		if len(unmet) > 0 {
			rep.add(Fail, "done_when", "reported as not met: "+strings.Join(unmet, "; "))
		}
		if len(missing) == 0 && len(unmet) == 0 {
			rep.add(Pass, "done_when", fmt.Sprintf("all %d criteria reported met (self-reported)", len(a.Objective.DoneWhen)))
		}
	}

	var selfFailed []string
	for _, v := range res.Verify {
		if v.ExitCode != 0 {
			selfFailed = append(selfFailed, fmt.Sprintf("%s (exit %d)", v.Name, v.ExitCode))
		}
	}
	if len(selfFailed) > 0 {
		rep.add(Fail, "verify (self-reported)", "agent reported failures: "+strings.Join(selfFailed, ", "))
	}

	if len(a.OutputArtifacts) > 0 {
		var missing []string
		for _, k := range a.OutputArtifacts {
			if strings.TrimSpace(res.Artifacts[k]) == "" {
				missing = append(missing, k)
			}
		}
		if len(missing) > 0 {
			rep.add(Fail, "artifacts", "missing or empty: "+strings.Join(missing, ", "))
		} else {
			rep.add(Pass, "artifacts", "all required artifacts reported: "+strings.Join(a.OutputArtifacts, ", "))
		}
	}
}

// Runner executes one shell command in dir and returns combined output and exit code.
type Runner func(ctx context.Context, dir, command string) (output string, exitCode int, err error)

// ShellRunner runs commands with `sh -c`.
func ShellRunner(ctx context.Context, dir, command string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return buf.String(), ee.ExitCode(), nil
		}
		return buf.String(), -1, err
	}
	return buf.String(), 0, nil
}

// RunVerify re-runs the automation's verify commands and the factory's hidden checks.
// Hidden check commands are never echoed, only their names and outcomes.
func RunVerify(ctx context.Context, rep *Report, hidden []config.VerifyStep, dir string, timeout time.Duration, run Runner) {
	if !rep.IsAgentPR {
		return
	}
	type step struct {
		config.VerifyStep
		hidden bool
	}
	var steps []step
	if rep.Automation != nil {
		for _, s := range rep.Automation.Verify {
			steps = append(steps, step{s, false})
		}
	}
	for _, s := range hidden {
		steps = append(steps, step{s, true})
	}
	for _, s := range steps {
		var evidence []config.EvidenceConfig
		if !s.hidden && rep.Automation != nil {
			for _, e := range rep.Automation.Evidence {
				if e.Verify != s.Name {
					continue
				}
				if err := clearEvidence(dir, e); err != nil {
					rep.add(Fail, "evidence: "+e.Name, fmt.Sprintf("could not clear %s before regenerating it", e.Path))
					continue
				}
				evidence = append(evidence, e)
			}
		}
		check := "verify: " + s.Name
		if s.hidden {
			check = "hidden check: " + s.Name
		}
		rep.Findings = append(rep.Findings, runStep(ctx, check, s.Run, s.hidden, dir, timeout, run))
		// Grade now, before a later step can overwrite the report.
		for _, e := range evidence {
			checkEvidence(rep, dir, e)
		}
	}
}

// MarkEvidenceUnchecked records declared evidence as unproven when verify is skipped.
func MarkEvidenceUnchecked(rep *Report) {
	if rep.Automation == nil {
		return
	}
	for _, e := range rep.Automation.Evidence {
		rep.add(NeedsReview, "evidence: "+e.Name, "not checked: verify commands were skipped")
	}
}

// runStep runs one command and grades it. Output is attached to failures unless hidden.
func runStep(ctx context.Context, check, command string, hidden bool, dir string, timeout time.Duration, run Runner) Finding {
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, code, err := run(sctx, dir, command)
	f := Finding{Check: check, Level: Pass, Message: "exit 0"}
	switch {
	case sctx.Err() == context.DeadlineExceeded:
		f.Level, f.Message = Fail, fmt.Sprintf("timed out after %s", timeout)
	case err != nil:
		f.Level, f.Message = Fail, "could not run: "+err.Error()
	case code != 0:
		f.Level, f.Message = Fail, fmt.Sprintf("exit %d", code)
	}
	if f.Level == Fail && !hidden {
		f.Detail = tail(out, 40)
	}
	return f
}

// FormatMarkdown renders the report as a PR comment.
func FormatMarkdown(rep Report) string {
	var b strings.Builder
	b.WriteString("### Agent Factory PR check\n\n")
	if !rep.IsAgentPR {
		b.WriteString("Not an agent PR (no agent branch prefix and no result block). Nothing to check.\n")
		return b.String()
	}
	if rep.Automation != nil {
		fmt.Fprintf(&b, "Automation: `%s` · model `%s` · prompt `sha256:%s`\n\n", rep.Automation.DisplayName, rep.Automation.Model, short(rep.Automation.SourcePromptSHA256))
	}
	verdict := "✅ All checks passed."
	switch rep.Verdict() {
	case Fail:
		verdict = "❌ Failed. Do not merge until the failures below are resolved."
	case NeedsReview:
		verdict = "🔎 Needs human review. Nothing failed, but the evidence does not prove every claim."
	}
	b.WriteString(verdict + "\n\n| Result | Check | Details |\n| :--- | :--- | :--- |\n")
	for _, f := range rep.Findings {
		icon := map[Level]string{Pass: "✅ pass", Warn: "⚠️ warn", Fail: "❌ fail", NeedsReview: "🔎 needs review"}[f.Level]
		fmt.Fprintf(&b, "| %s | %s | %s |\n", icon, f.Check, strings.ReplaceAll(f.Message, "|", `\|`))
	}
	for _, f := range rep.Findings {
		if f.Detail != "" {
			fmt.Fprintf(&b, "\n<details><summary>%s details</summary>\n\n```\n%s\n```\n</details>\n", f.Check, f.Detail)
		}
	}
	return b.String()
}

// FormatText renders the report for a terminal.
func FormatText(rep Report) string {
	var b strings.Builder
	if !rep.IsAgentPR {
		return "Not an agent PR (no agent branch prefix and no result block). Nothing to check.\n"
	}
	if rep.Automation != nil {
		fmt.Fprintf(&b, "Agent PR from %s\n", rep.Automation.DisplayName)
	}
	b.WriteString(FormatFindings(rep))
	return b.String()
}

// FormatFindings renders the findings and verdict without agent PR context.
func FormatFindings(rep Report) string {
	var b strings.Builder
	for _, f := range rep.Findings {
		fmt.Fprintf(&b, "[%s] %s: %s\n", f.Level, f.Check, f.Message)
		if f.Detail != "" {
			for _, line := range strings.Split(f.Detail, "\n") {
				fmt.Fprintf(&b, "    %s\n", line)
			}
		}
	}
	// Not Verdict: standards reports have no agent PR, which Verdict calls skipped.
	switch grade(rep.Findings) {
	case Fail:
		b.WriteString("\nResult: FAILED\n")
	case NeedsReview:
		b.WriteString("\nResult: NEEDS REVIEW\n")
	default:
		b.WriteString("\nResult: passed\n")
	}
	return b.String()
}

func short(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	if s == "" {
		return "(none)"
	}
	return s
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func matchesDeclaredModel(models []string, model string) bool {
	for _, m := range models {
		if m == model {
			return true
		}
	}
	return false
}

func formatDeclaredModels(models []string) string {
	if len(models) == 1 {
		return fmt.Sprintf("%q", models[0])
	}
	quoted := make([]string, len(models))
	for i, m := range models {
		quoted[i] = fmt.Sprintf("%q", m)
	}
	return strings.Join(quoted, " / ")
}
