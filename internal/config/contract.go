package config

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DefaultFrozenPaths apply when factory.yaml does not set guardrails.frozen_paths.
var DefaultFrozenPaths = []string{".agent-factory/**", ".github/workflows/**"}

// DefaultBranchRoot is the branch prefix root used when guardrails.branch_root is unset.
const DefaultBranchRoot = "af/"

// ResultBlockMarker opens the machine-readable result block agents append to PR bodies.
const ResultBlockMarker = "<!-- agent-factory:result"

var (
	stepNameRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	artifactKeyRe  = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	branchRootRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]+/$`)
	globSpecialsRe = regexp.MustCompile(`[.+()|\[\]{}^$\\]`)
)

// CompileGlob converts a path glob into an anchored regexp.
// Supports `**` (any depth, including zero directories), `*` (within one segment) and `?`.
func CompileGlob(pattern string) (*regexp.Regexp, error) {
	p := strings.TrimPrefix(strings.TrimSpace(pattern), "./")
	if p == "" {
		return nil, fmt.Errorf("empty glob")
	}
	var b strings.Builder
	b.WriteString("(?s)^") // (?s): git paths may contain newlines
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '*' && i+1 < len(p) && p[i+1] == '*':
			i++
			if i+1 < len(p) && p[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			s := string(c)
			if globSpecialsRe.MatchString(s) {
				s = `\` + s
			}
			b.WriteString(s)
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func validateGuardrails(g GuardrailsConfig) error {
	for i, fp := range g.FrozenPaths {
		if _, err := CompileGlob(fp); err != nil {
			return fmt.Errorf("guardrails.frozen_paths[%d] %q: %w", i, fp, err)
		}
	}
	if err := validateSteps("guardrails.hidden_verify", g.HiddenVerify); err != nil {
		return err
	}
	if g.BranchRoot != nil {
		if r := strings.TrimSpace(*g.BranchRoot); r != "" && !branchRootRe.MatchString(r) {
			return fmt.Errorf("guardrails.branch_root %q must be a branch-safe prefix ending in \"/\" (e.g. af/), or \"\" to disable branch prefixes", r)
		}
	}
	if g.MaxDailyTokens < 0 {
		return fmt.Errorf("guardrails.max_daily_tokens must be >= 0")
	}
	return nil
}

func validateSteps(field string, steps []VerifyStep) error {
	seen := map[string]bool{}
	for i, s := range steps {
		if !stepNameRe.MatchString(s.Name) {
			return fmt.Errorf("%s[%d].name %q must match %s", field, i, s.Name, stepNameRe.String())
		}
		if seen[s.Name] {
			return fmt.Errorf("%s: duplicate step name %q", field, s.Name)
		}
		seen[s.Name] = true
		if strings.TrimSpace(s.Run) == "" {
			return fmt.Errorf("%s[%d].run is required", field, i)
		}
	}
	return nil
}

func validateObjective(o *ObjectiveConfig) error {
	if o == nil {
		return nil
	}
	if strings.TrimSpace(o.Goal) == "" {
		return fmt.Errorf("objective.goal is required when objective is set")
	}
	if len(o.DoneWhen) == 0 {
		return fmt.Errorf("objective.done_when needs at least one criterion")
	}
	for i, c := range o.DoneWhen {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("objective.done_when[%d] is empty", i)
		}
	}
	return nil
}

func validateOutput(o *OutputConfig, verify []VerifyStep) error {
	if o == nil {
		return nil
	}
	seen := map[string]bool{}
	for i, k := range o.Artifacts {
		if !artifactKeyRe.MatchString(k) {
			return fmt.Errorf("output.artifacts[%d] %q must match %s", i, k, artifactKeyRe.String())
		}
		if seen[k] {
			return fmt.Errorf("output.artifacts: duplicate key %q", k)
		}
		seen[k] = true
	}
	return validateEvidence(o.Evidence, verify)
}

// RunsPerDay returns the worst-case number of runs a 5-field cron schedule fires on a
// day its day-of-month/month/day-of-week fields match (minute values x hour values).
func RunsPerDay(schedule string) (int, error) {
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return 0, fmt.Errorf("expected 5-field cron expression, got %d fields", len(fields))
	}
	mins, err := cronFieldCount(fields[0], 0, 59)
	if err != nil {
		return 0, fmt.Errorf("minute field: %w", err)
	}
	hours, err := cronFieldCount(fields[1], 0, 23)
	if err != nil {
		return 0, fmt.Errorf("hour field: %w", err)
	}
	return mins * hours, nil
}

func cronFieldCount(field string, lo, hi int) (int, error) {
	set := map[int]bool{}
	for _, item := range strings.Split(field, ",") {
		rng, stepStr, hasStep := strings.Cut(item, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return 0, fmt.Errorf("invalid step in %q", item)
			}
			step = n
		}
		start, end := lo, hi
		switch {
		case rng == "*":
		case strings.Contains(rng, "-"):
			a, b, _ := strings.Cut(rng, "-")
			x, err1 := strconv.Atoi(a)
			y, err2 := strconv.Atoi(b)
			if err1 != nil || err2 != nil || x > y {
				return 0, fmt.Errorf("invalid range %q", rng)
			}
			start, end = x, y
		default:
			x, err := strconv.Atoi(rng)
			if err != nil {
				return 0, fmt.Errorf("invalid value %q", rng)
			}
			start = x
			if !hasStep {
				end = x
			}
		}
		if start < lo || end > hi {
			return 0, fmt.Errorf("value out of range %d-%d in %q", lo, hi, item)
		}
		for v := start; v <= end; v += step {
			set[v] = true
		}
	}
	return len(set), nil
}

// RenderContract builds the run-contract section appended to an automation's prompt.
func RenderContract(factoryName string, a ResolvedAutomation, frozen []string) string {
	var b strings.Builder
	b.WriteString("\n\n---\n\n## Agent Factory run contract\n\n")
	fmt.Fprintf(&b, "Automation: `%s/%s`\n", factoryName, a.Name)

	if a.Objective != nil {
		b.WriteString("\n### Goal\n\n")
		b.WriteString(strings.TrimSpace(a.Objective.Goal))
		b.WriteString("\n\n### Done when\n\n")
		for _, c := range a.Objective.DoneWhen {
			fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(c))
		}
		if len(a.Objective.OutOfScope) > 0 {
			b.WriteString("\n### Out of scope\n\n")
			for _, c := range a.Objective.OutOfScope {
				fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(c))
			}
		}
	}

	if len(a.Verify) > 0 {
		b.WriteString("\n### Before opening a pull request\n\n")
		b.WriteString("Run every command below from the repository root. All must exit 0. ")
		b.WriteString("They are re-run independently on your pull request, so a claimed pass that does not reproduce fails review. ")
		b.WriteString("If one fails and you cannot fix it within scope, do not open a pull request; report the failure instead.\n\n")
		for _, s := range a.Verify {
			fmt.Fprintf(&b, "- `%s`: `%s`\n", s.Name, strings.TrimSpace(s.Run))
		}
	}

	writeEvidenceContract(&b, a.Evidence)

	b.WriteString("\n### Pull request requirements\n\n")
	if a.BranchPrefix != "" {
		fmt.Fprintf(&b, "- The branch name must start with `%s`.\n", a.BranchPrefix)
	} else {
		b.WriteString("- Name the branch by this repository's own conventions. The result block below is how this pull request is matched to the automation, so it is required.\n")
	}
	if len(frozen) > 0 {
		quoted := make([]string, len(frozen))
		for i, f := range frozen {
			quoted[i] = "`" + f + "`"
		}
		fmt.Fprintf(&b, "- Do not modify these paths; changes there fail review automatically: %s.\n", strings.Join(quoted, ", "))
	}
	b.WriteString("- End the pull request description with this block, filled in truthfully and kept as valid JSON. ")
	b.WriteString("Set `met` to false for any criterion you did not meet, and report real exit codes; an honest failure is better than a false pass.\n\n")
	b.WriteString("```\n")
	b.WriteString(exampleResultBlock(factoryName, a))
	b.WriteString("```\n")
	return b.String()
}

func exampleResultBlock(factoryName string, a ResolvedAutomation) string {
	var criteria []string
	if a.Objective != nil {
		for _, c := range a.Objective.DoneWhen {
			criteria = append(criteria, fmt.Sprintf(`    {"criterion": %s, "met": true, "evidence": "<how you know>"}`, strconv.Quote(strings.TrimSpace(c))))
		}
	}
	var verify []string
	for _, s := range a.Verify {
		verify = append(verify, fmt.Sprintf(`    {"name": %s, "exit_code": 0}`, strconv.Quote(s.Name)))
	}
	keys := append([]string(nil), a.OutputArtifacts...)
	sort.Strings(keys)
	var arts []string
	for _, k := range keys {
		arts = append(arts, fmt.Sprintf(`    %s: "<url or path>"`, strconv.Quote(k)))
	}
	list := func(items []string, open, close string) string {
		if len(items) == 0 {
			return open + close
		}
		return open + "\n" + strings.Join(items, ",\n") + "\n  " + close
	}

	var b strings.Builder
	b.WriteString(ResultBlockMarker + "\n{\n")
	fmt.Fprintf(&b, "  \"automation\": %s,\n", strconv.Quote(factoryName+"/"+a.Name))
	fmt.Fprintf(&b, "  \"prompt_sha256\": %s,\n", strconv.Quote(a.SourcePromptSHA256))
	modelVal := a.Model
	if modelVal == "" {
		modelVal = "<model used>"
	}
	fmt.Fprintf(&b, "  \"model\": %s,\n", strconv.Quote(modelVal))
	fmt.Fprintf(&b, "  \"done_when\": %s,\n", list(criteria, "[", "]"))
	fmt.Fprintf(&b, "  \"verify\": %s,\n", list(verify, "[", "]"))
	fmt.Fprintf(&b, "  \"artifacts\": %s\n", list(arts, "{", "}"))
	b.WriteString("}\n-->\n")
	return b.String()
}

// lintFactory computes factory-wide warnings and the worst-case daily token spend.
func lintFactory(lf *LoadedFactory, maxDaily int64) error {
	var total int64
	persistUsers := map[string][]string{}
	for _, a := range lf.Automations {
		if a.Objective == nil {
			lf.Warnings = append(lf.Warnings, fmt.Sprintf("%s: no objective (goal + done_when) declared; required in agent-factory/v2", a.Name))
		}
		if len(a.Verify) == 0 {
			lf.Warnings = append(lf.Warnings, fmt.Sprintf("%s: no verify commands declared; required in agent-factory/v2", a.Name))
		}
		if !a.Enabled {
			continue
		}
		if a.MaxTotalTokens > 0 {
			total += int64(a.RunsPerDay) * a.MaxTotalTokens * int64(dailyTokenMultiplier(a))
		}
		if a.EnvironmentName != "" && a.Environment.Sandbox.Persist {
			persistUsers[a.EnvironmentName] = append(persistUsers[a.EnvironmentName], a.Name)
		}
	}
	envNames := make([]string, 0, len(persistUsers))
	for n := range persistUsers {
		envNames = append(envNames, n)
	}
	sort.Strings(envNames)
	for _, n := range envNames {
		if users := persistUsers[n]; len(users) > 1 {
			lf.Warnings = append(lf.Warnings, fmt.Sprintf(
				"environment %q is persistent and shared by %d enabled automations (%s): runs can see each other's files and caches; give each its own environment or confirm their schedules never overlap",
				n, len(users), strings.Join(users, ", ")))
		}
	}
	lf.Warnings = append(lf.Warnings, lintStandards(lf)...)
	lf.WorstCaseDailyTokens = total
	if maxDaily > 0 && total > maxDaily {
		return fmt.Errorf("worst-case daily spend %d tokens exceeds guardrails.max_daily_tokens %d (sum of runs/day x max_total_tokens over enabled automations)", total, maxDaily)
	}
	return nil
}

// dailyTokenMultiplier returns how many scheduled token-capped bindings an
// automation fans out to. Trigger bindings count when present (so pairing a
// scheduled trigger with an on-demand interactions binding does not double-count
// daily spend); otherwise direct-exec bindings (e.g. cron-driven interactions) count.
func dailyTokenMultiplier(a ResolvedAutomation) int {
	bindings := a.EffectiveBindings()
	triggerCount, execCount, legacyCount := 0, 0, 0
	for _, b := range bindings {
		if b.Provider.Type == "" {
			legacyCount++
			continue
		}
		caps, err := CapabilitiesFor(b.Provider.Type)
		if err != nil || !caps.CountsInDailyCap {
			continue
		}
		if caps.ReconcileTriggers {
			triggerCount++
		} else if caps.DirectExec {
			execCount++
		}
	}
	if triggerCount > 0 {
		return triggerCount
	}
	if execCount > 0 {
		return execCount
	}
	return legacyCount
}
