package prcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"testing/quick"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
)

type genSafeToken string

func (genSafeToken) Generate(r *rand.Rand, _ int) reflect.Value {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789_-"
	n := 3 + r.Intn(12)
	b := make([]byte, n)
	for i := range b {
		b[i] = chars[r.Intn(len(chars))]
	}
	return reflect.ValueOf(genSafeToken(b))
}

type genRunResult struct {
	Automation   string
	PromptSHA256 string
	Model        string
	Criteria     []Criterion
	Verify       []VerifyOutcome
	Artifacts    map[string]string
}

func (genRunResult) Generate(r *rand.Rand, _ int) reflect.Value {
	randStr := func(prefix string) string {
		return fmt.Sprintf("%s-%d", prefix, r.Intn(10000))
	}
	nc := 1 + r.Intn(3)
	crit := make([]Criterion, nc)
	for i := range crit {
		crit[i] = Criterion{
			Criterion: randStr("crit"),
			Met:       r.Intn(2) == 0,
			Evidence:  randStr("ev"),
		}
	}
	nv := 1 + r.Intn(3)
	ver := make([]VerifyOutcome, nv)
	for i := range ver {
		ver[i] = VerifyOutcome{
			Name:     randStr("step"),
			ExitCode: r.Intn(3),
		}
	}
	arts := map[string]string{
		"build_url": "https://ci.example/" + randStr("b"),
	}
	return reflect.ValueOf(genRunResult{
		Automation:   "game/fixit",
		PromptSHA256: fmt.Sprintf("%064x", r.Uint64()),
		Model:        "gemini-3.8-flash",
		Criteria:     crit,
		Verify:       ver,
		Artifacts:    arts,
	})
}

func TestQuickParseResultBlockRoundTripAndLastBlockWins(t *testing.T) {
	cfg := &quick.Config{MaxCount: 200}

	err := quick.Check(func(prefix, middle genSafeToken, stale, latest genRunResult) bool {
		staleJSON, err := json.Marshal(RunResult{
			Automation:   stale.Automation,
			PromptSHA256: stale.PromptSHA256,
			Model:        stale.Model,
			DoneWhen:     stale.Criteria,
			Verify:       stale.Verify,
			Artifacts:    stale.Artifacts,
		})
		if err != nil {
			return false
		}
		latestRes := RunResult{
			Automation:   latest.Automation,
			PromptSHA256: latest.PromptSHA256,
			Model:        latest.Model,
			DoneWhen:     latest.Criteria,
			Verify:       latest.Verify,
			Artifacts:    latest.Artifacts,
		}
		latestJSON, err := json.Marshal(latestRes)
		if err != nil {
			return false
		}

		// Embed an earlier stale block followed by the real block at the end.
		prBody := fmt.Sprintf("Prose %s\n%s\n%s\n-->\nMore %s\n%s\n%s\n-->\n",
			prefix, config.ResultBlockMarker, string(staleJSON),
			middle, config.ResultBlockMarker, string(latestJSON))

		got, found, err := ParseResultBlock(prBody)
		if err != nil || !found || got == nil {
			return false
		}
		return reflect.DeepEqual(*got, latestRes)
	}, cfg)
	if err != nil {
		t.Fatalf("ParseResultBlock round-trip/last-block-wins failed: %v", err)
	}
}

func TestQuickFrozenPathsAlwaysFailClosed(t *testing.T) {
	lf := loadFixture(t)
	cfg := &quick.Config{MaxCount: 200}

	// Property: Modifying ANY path under a frozen glob ALWAYS fails Evaluate,
	// regardless of how valid the PR result block is.
	err := quick.Check(func(seg1, seg2 genSafeToken, pickTestFile bool) bool {
		frozenHit := ".agent-factory/" + string(seg1) + "/" + string(seg2) + ".yaml"
		if pickTestFile {
			frozenHit = string(seg1) + "/" + string(seg2) + "_test.go"
		}
		files := []string{"src/" + string(seg1) + ".go", frozenHit}
		rep := Evaluate(Input{
			Loaded:       lf,
			Branch:       "af/fixit/" + string(seg1),
			Body:         body(t, goodResult(lf)),
			ChangedFiles: files,
		})
		return rep.IsAgentPR && rep.Failed() && levels(rep)["frozen paths"] == Fail
	}, cfg)
	if err != nil {
		t.Fatalf("frozen paths fail-closed property failed: %v", err)
	}
}

func TestQuickHiddenVerifyNeverLeaksSecrets(t *testing.T) {
	lf := loadFixture(t)
	cfg := &quick.Config{MaxCount: 150}

	// Property: Hidden verify command strings and their failing output NEVER appear
	// in FormatMarkdown or FormatText output.
	err := quick.Check(func(secretCmd, secretOut genSafeToken) bool {
		hiddenCmd := "./secret_" + string(secretCmd) + ".sh"
		hiddenOutput := "TOP_SECRET_VALUE_" + string(secretOut)
		hidden := []config.VerifyStep{{Name: "hidden-probe", Run: hiddenCmd}}

		rep := Evaluate(Input{
			Loaded:       lf,
			Branch:       "af/fixit/sec",
			Body:         body(t, goodResult(lf)),
			ChangedFiles: []string{"src/a.go"},
		})
		runner := func(_ context.Context, _, cmd string) (string, int, error) {
			if cmd == hiddenCmd {
				return hiddenOutput, 1, nil
			}
			return "ok", 0, nil
		}
		RunVerify(context.Background(), &rep, hidden, t.TempDir(), time.Second, runner)

		md := FormatMarkdown(rep)
		txt := FormatText(rep)
		if !rep.Failed() {
			return false
		}
		return !strings.Contains(md, hiddenCmd) &&
			!strings.Contains(md, hiddenOutput) &&
			!strings.Contains(txt, hiddenCmd) &&
			!strings.Contains(txt, hiddenOutput)
	}, cfg)
	if err != nil {
		t.Fatalf("hidden verify non-leakage property failed: %v", err)
	}
}

// TestQuickRenderContractToEvaluateRoundTrip ensures the exact example JSON result
// block generated by config.RenderContract ALWAYS parses and passes prcheck.Evaluate.
func TestQuickRenderContractToEvaluateRoundTrip(t *testing.T) {
	lf := loadFixture(t)
	a := automation(lf, "fixit")
	cfg := &quick.Config{MaxCount: 50}

	err := quick.Check(func(branchSuffix genSafeToken) bool {
		contract := config.RenderContract(lf.Factory.Metadata.Name, a, lf.FrozenPaths)
		// Extract the rendered example result block verbatim from the contract prompt.
		idx := strings.Index(contract, config.ResultBlockMarker)
		if idx < 0 {
			return false
		}
		end := strings.Index(contract[idx:], "-->")
		if end < 0 {
			return false
		}
		exampleBlock := contract[idx : idx+end+3]

		rep := Evaluate(Input{
			Loaded:       lf,
			Branch:       "af/fixit/" + string(branchSuffix),
			Body:         "PR summary\n\n" + exampleBlock + "\n",
			ChangedFiles: []string{"src/impl.go"},
		})
		if !rep.IsAgentPR || rep.Failed() {
			return false
		}
		for _, f := range rep.Findings {
			if f.Level == Warn {
				return false
			}
		}
		return true
	}, cfg)
	if err != nil {
		t.Fatalf("RenderContract -> prcheck.Evaluate round-trip failed: %v", err)
	}
}
