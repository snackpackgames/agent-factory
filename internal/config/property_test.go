package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/quick"
)

// genCronExpr generates random valid 5-field cron expressions using lists, ranges, steps, and wildcards.
type genCronExpr struct {
	Minute string
	Hour   string
	DOM    string
	Month  string
	DOW    string
}

func (genCronExpr) Generate(r *rand.Rand, _ int) reflect.Value {
	return reflect.ValueOf(genCronExpr{
		Minute: randCronField(r, 0, 59),
		Hour:   randCronField(r, 0, 23),
		DOM:    randCronField(r, 1, 28),
		Month:  randCronField(r, 1, 12),
		DOW:    randCronField(r, 0, 6),
	})
}

func (c genCronExpr) String() string {
	return fmt.Sprintf("%s %s %s %s %s", c.Minute, c.Hour, c.DOM, c.Month, c.DOW)
}

func randCronField(r *rand.Rand, lo, hi int) string {
	items := 1 + r.Intn(3)
	parts := make([]string, 0, items)
	for i := 0; i < items; i++ {
		switch r.Intn(5) {
		case 0:
			parts = append(parts, "*")
		case 1:
			parts = append(parts, fmt.Sprintf("*/%d", 1+r.Intn(hi-lo+1)))
		case 2:
			v := lo + r.Intn(hi-lo+1)
			parts = append(parts, fmt.Sprintf("%d", v))
		case 3:
			a := lo + r.Intn(hi-lo+1)
			b := a + r.Intn(hi-a+1)
			parts = append(parts, fmt.Sprintf("%d-%d", a, b))
		default:
			a := lo + r.Intn(hi-lo+1)
			b := a + r.Intn(hi-a+1)
			step := 1 + r.Intn(maxInt(1, b-a+1))
			parts = append(parts, fmt.Sprintf("%d-%d/%d", a, b, step))
		}
	}
	return strings.Join(parts, ",")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// genSafeSeg generates a safe path segment containing no glob wildcards or slashes.
type genSafeSeg string

func (genSafeSeg) Generate(r *rand.Rand, _ int) reflect.Value {
	const head = "abcdefghijklmnopqrstuvwxyz0123456789"
	const tail = "abcdefghijklmnopqrstuvwxyz0123456789-_."
	n := 1 + r.Intn(10)
	b := make([]byte, n)
	b[0] = head[r.Intn(len(head))]
	for i := 1; i < n; i++ {
		b[i] = tail[r.Intn(len(tail))]
	}
	return reflect.ValueOf(genSafeSeg(b))
}

// genMetaSeg generates a path segment that includes regex metacharacters (not glob wildcards).
type genMetaSeg string

func (genMetaSeg) Generate(r *rand.Rand, _ int) reflect.Value {
	const alphabet = "abc123.+-()[]{}$^"
	n := 1 + r.Intn(8)
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return reflect.ValueOf(genMetaSeg(b))
}

// genVarKey generates a valid template placeholder key matching [A-Z0-9_]+.
type genVarKey string

func (genVarKey) Generate(r *rand.Rand, _ int) reflect.Value {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_"
	n := 2 + r.Intn(8)
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return reflect.ValueOf(genVarKey(b))
}

func TestQuickRunsPerDayBoundsAndInvariance(t *testing.T) {
	cfg := &quick.Config{MaxCount: 300}

	// Property 1: Every valid generated 5-field cron yields 1 <= RunsPerDay <= 1440
	// and is invariant to DOM/Month/DOW changes.
	err := quick.Check(func(c genCronExpr, otherDOM, otherMonth, otherDOW uint8) bool {
		n1, err := RunsPerDay(c.String())
		if err != nil || n1 < 1 || n1 > 1440 {
			return false
		}
		c2 := c
		c2.DOM = fmt.Sprintf("%d", 1+int(otherDOM%28))
		c2.Month = fmt.Sprintf("%d", 1+int(otherMonth%12))
		c2.DOW = fmt.Sprintf("%d", int(otherDOW%7))
		n2, err := RunsPerDay(c2.String())
		return err == nil && n1 == n2
	}, cfg)
	if err != nil {
		t.Fatalf("RunsPerDay bounds/invariance failed: %v", err)
	}

	// Property 2: Comma union of two valid minute specs is monotonic and subadditive.
	err = quick.Check(func(c1, c2 genCronExpr) bool {
		a, err1 := RunsPerDay(c1.Minute + " 0 * * *")
		b, err2 := RunsPerDay(c2.Minute + " 0 * * *")
		u, err3 := RunsPerDay(c1.Minute + "," + c2.Minute + " 0 * * *")
		if err1 != nil || err2 != nil || err3 != nil {
			return false
		}
		return u >= a && u >= b && u <= a+b && u <= 60
	}, cfg)
	if err != nil {
		t.Fatalf("RunsPerDay union monotonicity failed: %v", err)
	}

	// Property 3: Out-of-range minutes (>=60), hours (>=24), or zero step always error.
	err = quick.Check(func(extra uint8) bool {
		badMin := fmt.Sprintf("%d 0 * * *", 60+int(extra%100))
		badHr := fmt.Sprintf("0 %d * * *", 24+int(extra%100))
		badStep := "*/0 * * * *"
		_, e1 := RunsPerDay(badMin)
		_, e2 := RunsPerDay(badHr)
		_, e3 := RunsPerDay(badStep)
		return e1 != nil && e2 != nil && e3 != nil
	}, cfg)
	if err != nil {
		t.Fatalf("RunsPerDay invalid rejection failed: %v", err)
	}
}

func TestQuickCompileGlobProperties(t *testing.T) {
	cfg := &quick.Config{MaxCount: 300}

	// Property 1: Literal path (including regex metacharacters) matches itself,
	// never fails to compile, and ./ prefix normalization is equivalent.
	err := quick.Check(func(dir genSafeSeg, file genMetaSeg) bool {
		path := string(dir) + "/" + string(file)
		re1, err1 := CompileGlob(path)
		re2, err2 := CompileGlob("./" + path)
		if err1 != nil || err2 != nil {
			return false
		}
		if !re1.MatchString(path) || !re2.MatchString(path) {
			return false
		}
		// Must not match with an extra segment appended.
		return !re1.MatchString(path + "/extra")
	}, cfg)
	if err != nil {
		t.Fatalf("CompileGlob literal/escaping property failed: %v", err)
	}

	// Property 2: Single '*' never crosses '/'.
	err = quick.Check(func(prefix, a, b genSafeSeg) bool {
		re, err := CompileGlob(string(prefix) + "/*")
		if err != nil {
			return false
		}
		single := string(prefix) + "/" + string(a)
		nested := string(prefix) + "/" + string(a) + "/" + string(b)
		return re.MatchString(single) && !re.MatchString(nested)
	}, cfg)
	if err != nil {
		t.Fatalf("CompileGlob single-star boundary property failed: %v", err)
	}

	// Property 3: '**/leaf' matches at depth 0, 1, and 2.
	err = quick.Check(func(d1, d2, leaf genSafeSeg) bool {
		re, err := CompileGlob("**/" + string(leaf))
		if err != nil {
			return false
		}
		p0 := string(leaf)
		p1 := string(d1) + "/" + string(leaf)
		p2 := string(d1) + "/" + string(d2) + "/" + string(leaf)
		return re.MatchString(p0) && re.MatchString(p1) && re.MatchString(p2)
	}, cfg)
	if err != nil {
		t.Fatalf("CompileGlob doublestar property failed: %v", err)
	}
}

func TestQuickPromptTemplateSubstitutionAndProvenance(t *testing.T) {
	cfg := &quick.Config{MaxCount: 150}

	// Property: All declared placeholders are substituted cleanly; omitting any fails closed.
	err := quick.Check(func(k1, k2 genVarKey, v1, v2 genSafeSeg) bool {
		if k1 == k2 {
			k2 = k1 + "_2"
		}
		body := fmt.Sprintf("Task {{%s}} on {{%s}}.", k1, k2)
		vars := map[string]string{
			string(k1): string(v1),
			string(k2): string(v2),
		}
		rendered, err := renderPrompt("", "", Factory{}, PromptConfig{Inline: body, Vars: vars}, LoadOptions{})
		if err != nil {
			return false
		}
		want := fmt.Sprintf("Task %s on %s.", v1, v2)
		if rendered != want {
			return false
		}
		// Dropping k2 must fail closed and mention k2.
		_, errMissing := renderPrompt("", "", Factory{}, PromptConfig{
			Inline: body,
			Vars:   map[string]string{string(k1): string(v1)},
		}, LoadOptions{})
		return errMissing != nil && strings.Contains(errMissing.Error(), string(k2))
	}, cfg)
	if err != nil {
		t.Fatalf("renderPrompt substitution property failed: %v", err)
	}
}

func TestQuickModelPrecedenceAndContractDeterminism(t *testing.T) {
	cfg := &quick.Config{MaxCount: 80}

	// Property: Model precedence is always runtime.model > provider.model > defaults.model,
	// and SourcePromptSHA256 always equals sha256 of the raw prompt regardless of contract.
	err := quick.Check(func(autoHasModel, provHasModel, withContract bool, body genSafeSeg) bool {
		dir := t.TempDir()
		provModel := ""
		if provHasModel {
			provModel = "prov-model"
		}
		autoModel := ""
		if autoHasModel {
			autoModel = "auto-model"
		}

		var factoryYAML strings.Builder
		factoryYAML.WriteString("apiVersion: agent-factory/v1\nkind: Factory\nmetadata:\n  name: prop\nproviders:\n  p1:\n    type: gemini-triggers\n    agent: test-agent\n")
		if provModel != "" {
			fmt.Fprintf(&factoryYAML, "    model: %s\n", provModel)
		}
		factoryYAML.WriteString("defaults:\n  time_zone: UTC\n  model: default-model\n  max_total_tokens: 10000\n  execution_timeout_seconds: 60\n  max_consecutive_failures: 1\n  environment: default\n")

		writeFile(t, filepath.Join(dir, "factory.yaml"), factoryYAML.String())
		writeFile(t, filepath.Join(dir, "environments/default.yaml"), "apiVersion: agent-factory/v1\nkind: Environment\nmetadata:\n  name: default\nsandbox:\n  type: remote\n")

		promptBody := "Do " + string(body)
		var autoYAML strings.Builder
		autoYAML.WriteString("apiVersion: agent-factory/v1\nkind: Automation\nmetadata:\n  name: job\nschedule: \"0 2 * * *\"\n")
		if autoModel != "" {
			fmt.Fprintf(&autoYAML, "runtime:\n  model: %s\n", autoModel)
		}
		fmt.Fprintf(&autoYAML, "prompt:\n  inline: %q\n", promptBody)
		if withContract {
			autoYAML.WriteString("objective:\n  goal: Finish\n  done_when:\n    - Done\nverify:\n  - name: test\n    run: true\n")
		}
		writeFile(t, filepath.Join(dir, "automations/job.yaml"), autoYAML.String())

		lf1, err := Load(dir, LoadOptions{})
		if err != nil {
			return false
		}
		lf2, err := Load(dir, LoadOptions{})
		if err != nil {
			return false
		}

		a1 := lf1.Automations[0]
		a2 := lf2.Automations[0]
		if a1.PromptSHA256 != a2.PromptSHA256 || a1.SourcePromptSHA256 != a2.SourcePromptSHA256 {
			return false
		}

		wantModel := "default-model"
		if provHasModel {
			wantModel = "prov-model"
		}
		if autoHasModel {
			wantModel = "auto-model"
		}
		if a1.Model != wantModel {
			return false
		}

		sum := sha256.Sum256([]byte(promptBody))
		if a1.SourcePromptSHA256 != hex.EncodeToString(sum[:]) {
			return false
		}
		if withContract {
			return a1.HasContract && a1.PromptSHA256 != a1.SourcePromptSHA256 && strings.Contains(a1.RenderedPrompt, a1.SourcePromptSHA256)
		}
		return !a1.HasContract && a1.PromptSHA256 == a1.SourcePromptSHA256 && a1.RenderedPrompt == promptBody
	}, cfg)
	if err != nil {
		t.Fatalf("model precedence / contract determinism property failed: %v", err)
	}
}
