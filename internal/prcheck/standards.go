package prcheck

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/codeindex"
	"github.com/snackpackgames/agent-factory/internal/config"
)

// StandardsInput describes one change to check. Paths are slash-separated and relative
// to HeadDir (the change) and BaseDir (a checkout of the ref it is compared against).
type StandardsInput struct {
	Standards    *config.StandardsConfig
	BaseDir      string
	HeadDir      string
	BaseFiles    []string
	HeadFiles    []string
	ChangedFiles []string
}

// CheckStandards runs the static standards checks: instruction budgets, test changes,
// near-duplicate code, import boundaries, and secrets. It never reads an embedding cache, which a pull request
// could have tampered with.
func CheckStandards(rep *Report, in StandardsInput) {
	if in.Standards == nil {
		return
	}
	checkInstructions(rep, in)
	checkTests(rep, in)
	checkDuplicates(rep, in)
	checkBoundaries(rep, in)
	checkSecrets(rep, in)
}

func checkInstructions(rep *Report, in StandardsInput) {
	limit := in.Standards.MaxInstructionLines
	changed := toSet(in.ChangedFiles)
	total, over := 0, 0
	for _, f := range in.HeadFiles {
		if !config.MatchAny(in.Standards.InstructionFiles, f) {
			continue
		}
		total++
		lines := countLines(in.HeadDir, f)
		if lines <= limit {
			continue
		}
		over++
		msg := fmt.Sprintf("%s has %d lines (limit %d); move detail to docs or turn rules into checks", f, lines, limit)
		// An already oversized file may shrink or stay put without blocking unrelated work.
		if changed[f] && lines > countLines(in.BaseDir, f) {
			rep.add(Fail, "instruction files", msg)
		} else {
			rep.add(Warn, "instruction files", msg)
		}
	}
	if over == 0 {
		rep.add(Pass, "instruction files", fmt.Sprintf("%d file(s) within %d lines", total, limit))
	}
}

func checkTests(rep *Report, in StandardsInput) {
	head := toSet(in.HeadFiles)
	var source, tests int
	var deleted []string
	for _, f := range in.ChangedFiles {
		switch {
		case !codeindex.IsSource(f):
		case !codeindex.IsTest(f):
			source++
		case head[f]:
			tests++
		default:
			deleted = append(deleted, f)
		}
	}
	// Both are warnings: refactors and removals are legitimate, but a reviewer should look.
	if len(deleted) > 0 {
		rep.add(Warn, "tests", "deletes test files: "+strings.Join(uniqueSorted(deleted), ", "))
	}
	if source > 0 && tests == 0 {
		rep.add(Warn, "tests", fmt.Sprintf("%d source file(s) changed without a test change", source))
	} else if len(deleted) == 0 {
		rep.add(Pass, "tests", fmt.Sprintf("%d source and %d test file(s) changed", source, tests))
	}
}

func checkDuplicates(rep *Report, in StandardsInput) {
	const check = "duplicate code"
	cfg := in.Standards.Duplicates
	head, err := codeindex.Build(in.HeadDir, IndexableFiles(in.HeadFiles, cfg.Exclude), "")
	if err != nil {
		rep.add(Fail, check, "could not index the change: "+err.Error())
		return
	}
	base, err := codeindex.Build(in.BaseDir, IndexableFiles(in.BaseFiles, cfg.Exclude), "")
	if err != nil {
		rep.add(Fail, check, "could not index the base: "+err.Error())
		return
	}

	// New code is a declaration that did not exist at this path and whose content now
	// occurs more often than before. Moves, renames, and edits in place are not new.
	existed := map[string]bool{}
	surplus := map[string]int{}
	for _, c := range base.Chunks {
		existed[c.Path+"\x00"+c.Decl] = true
		surplus[c.Hash]--
	}
	for _, c := range head.Chunks {
		surplus[c.Hash]++
	}
	changed := toSet(in.ChangedFiles)
	compared := 0
	var hits []string
	for i, c := range head.Chunks {
		if !changed[c.Path] || c.Tokens < cfg.MinTokens || existed[c.Path+"\x00"+c.Decl] || surplus[c.Hash] <= 0 {
			continue
		}
		compared++
		j, score := head.Nearest(i, cfg.MinTokens)
		// The epsilon keeps exact copies above a threshold of 1 despite float rounding.
		if j >= 0 && score+1e-6 >= cfg.Threshold {
			m := head.Chunks[j]
			hits = append(hits, fmt.Sprintf("%s:%d is %.0f%% similar to %s:%d (%s)", c.Path, c.Line, score*100, m.Path, m.Line, m.Decl))
		}
	}
	if len(hits) == 0 {
		rep.add(Pass, check, fmt.Sprintf("%d new declaration(s) compared, none at or above %.0f%% similarity", compared, cfg.Threshold*100))
		return
	}
	rep.Findings = append(rep.Findings, Finding{
		Level: Fail, Check: check,
		Message: fmt.Sprintf("%d new declaration(s) nearly duplicate other code; reuse or extend it", len(hits)),
		Detail:  tail(strings.Join(hits, "\n"), 40),
	})
}

// IndexableFiles keeps non-test source files that no exclude glob matches.
func IndexableFiles(files, exclude []string) []string {
	var out []string
	for _, f := range files {
		if codeindex.IsSource(f) && !codeindex.IsTest(f) && !config.MatchAny(exclude, f) {
			out = append(out, f)
		}
	}
	return out
}

// RunRules runs the command behind each repository rule.
func RunRules(ctx context.Context, rep *Report, rules []config.RuleConfig, dir string, timeout time.Duration, run Runner) {
	for _, r := range rules {
		f := runStep(ctx, "rule: "+r.Name, r.Run, false, dir, timeout, run)
		if f.Level == Fail {
			f.Message = strings.TrimSpace(r.Rule) + " (" + f.Message + ")"
		}
		rep.Findings = append(rep.Findings, f)
	}
}

func countLines(dir, f string) int {
	raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
	if err != nil || len(raw) == 0 {
		return 0
	}
	return bytes.Count(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n")) + 1
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}
