package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/provider"
)

const defaultRenderDir = ".agent-factory/rendered"

type renderedPayload struct {
	Automation         string              `json:"automation"`
	Name               string              `json:"name"`
	Provider           string              `json:"provider"`
	ProviderType       config.ProviderType `json:"provider_type"`
	Enabled            bool                `json:"enabled"`
	Schedule           string              `json:"schedule"`
	TimeZone           string              `json:"time_zone"`
	Model              string              `json:"model,omitempty"`
	ClaudeArgs         string              `json:"claude_args,omitempty"`
	SourcePromptSHA256 string              `json:"source_prompt_sha256"`
	PromptSHA256       string              `json:"prompt_sha256"`
	Prompt             string              `json:"prompt"`
	Bootstrap          string              `json:"bootstrap,omitempty"`
}

// runRender compiles one or all automations' prompts + run contracts for
// externally scheduled or workflow-driven runners (such as Claude Code /schedule
// and anthropics/claude-code-action@v1).
func runRender(args []string) error {
	fs := flag.NewFlagSet("render", flag.ExitOnError)
	pf := addProviderFlags(fs, "Path to .agent-factory directory", "Named provider binding to render")
	format := fs.String("format", "prompt", "Output format: prompt | json | bootstrap")
	outFile := fs.String("out", "", "Write (or --check) rendered output at this file path instead of stdout (also sets the path used by --format bootstrap)")
	all := fs.Bool("all", false, "Render (or --check) all matching automations under --out-dir / provider.render_dir")
	outDir := fs.String("out-dir", defaultRenderDir, "Output directory when --all is set (overrides provider.render_dir)")
	check := fs.Bool("check", false, "Compare freshly compiled prompts against checked-in files on disk and exit non-zero on drift")
	respectEnabled := fs.Bool("respect-enabled", false, "For --format prompt/bootstrap, skip cleanly when enabled: false")
	if err := fs.Parse(args); err != nil {
		return err
	}

	explicitOutDir := flagWasSet(fs, "out-dir")

	loaded, err := config.Load(*pf.dir, config.LoadOptions{TemplateDirs: pf.tplDirs})
	if err != nil {
		return err
	}

	filterProv := strings.TrimSpace(*pf.providerName)
	if filterProv != "" {
		if _, ok := loaded.Providers[filterProv]; !ok {
			return fmt.Errorf("unknown provider %q (declared: %s)", filterProv, strings.Join(loaded.SortedProviderNames(), ", "))
		}
	}

	if *all {
		if *format != "prompt" {
			return fmt.Errorf("--all only supports --format prompt (got %q)", *format)
		}
		return renderAll(loaded, filterProv, *outDir, explicitOutDir, *check)
	}

	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agent-factory render [--dir .agent-factory] [--provider <name>] [--format prompt|json|bootstrap] [--out <path>] [--check] <automation-name>")
	}
	chosen, err := findAutomationByName(loaded, fs.Arg(0), *pf.dir)
	if err != nil {
		return err
	}
	binding, err := provider.SelectRenderTarget(*chosen, filterProv)
	if err != nil {
		return err
	}

	branch := strings.TrimSpace(loaded.Factory.Metadata.DefaultBranch)
	if branch == "" {
		branch = "main"
	}
	effectiveDir := resolveRenderDir(explicitOutDir, *outDir, binding.Provider)
	promptPath := filepath.ToSlash(strings.TrimSpace(*outFile))
	if promptPath == "" {
		promptPath = filepath.ToSlash(filepath.Join(effectiveDir, chosen.Name+".md"))
	}
	bootstrap := formatBootstrapPrompt(branch, promptPath)

	var output string
	switch *format {
	case "prompt":
		if *respectEnabled && !chosen.Enabled {
			fmt.Fprintf(os.Stderr, "Automation %s is paused (enabled: false); skipping.\n", chosen.DisplayName)
			return nil
		}
		output = ensureTrailingNewline(binding.RenderedPrompt)
	case "bootstrap":
		if *respectEnabled && !chosen.Enabled {
			fmt.Fprintf(os.Stderr, "Automation %s is paused (enabled: false); skipping.\n", chosen.DisplayName)
			return nil
		}
		output = bootstrap + "\n"
	case "json":
		payload := renderedPayload{
			Automation:         chosen.DisplayName,
			Name:               chosen.Name,
			Provider:           binding.ProviderName,
			ProviderType:       binding.Provider.Type,
			Enabled:            chosen.Enabled,
			Schedule:           chosen.Schedule,
			TimeZone:           chosen.TimeZone,
			Model:              binding.Model,
			ClaudeArgs:         binding.ClaudeArgs,
			SourcePromptSHA256: chosen.SourcePromptSHA256,
			PromptSHA256:       binding.PromptSHA256,
			Prompt:             binding.RenderedPrompt,
			Bootstrap:          bootstrap,
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		output = string(b) + "\n"
	default:
		return fmt.Errorf("unsupported --format %q (expected prompt, json, or bootstrap)", *format)
	}

	if *check {
		dest := strings.TrimSpace(*outFile)
		if dest == "" {
			dest = filepath.Join(effectiveDir, chosen.Name+".md")
		}
		drift, err := checkRenderedFile(dest, output)
		if err != nil {
			return err
		}
		if drift != "" {
			fmt.Print(drift)
			fmt.Printf("Drift detected for %s. Re-run `agent-factory render` without --check to update.\n", filepath.ToSlash(dest))
			return &exitCodeError{code: 1}
		}
		fmt.Printf("OK: %s is up to date (sha256:%s).\n", filepath.ToSlash(dest), shortContentSHA(output))
		return nil
	}

	if strings.TrimSpace(*outFile) != "" {
		if err := os.MkdirAll(filepath.Dir(*outFile), 0o755); err != nil {
			return fmt.Errorf("create parent dir for %s: %w", *outFile, err)
		}
		if err := os.WriteFile(*outFile, []byte(output), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", *outFile, err)
		}
		return nil
	}
	_, err = os.Stdout.WriteString(output)
	return err
}

func renderAll(loaded *config.LoadedFactory, filterProv, flagOutDir string, explicitOutDir, check bool) error {
	type target struct {
		auto    config.ResolvedAutomation
		binding config.ProviderBinding
		dest    string
	}
	var targets []target
	for _, a := range loaded.Automations {
		if filterProv != "" && !a.HasProvider(filterProv) {
			continue
		}
		var bindings []config.ProviderBinding
		if filterProv != "" {
			if b, ok := a.BindingByProvider(filterProv); ok {
				bindings = []config.ProviderBinding{b}
			}
		} else {
			bindings = distinctPromptBindings(a.Providers)
		}

		// Count how many bindings share each target directory so we only suffix
		// filenames when two distinct prompts target the same directory.
		dirCounts := map[string]int{}
		for _, b := range bindings {
			dirCounts[resolveRenderDir(explicitOutDir, flagOutDir, b.Provider)]++
		}
		for _, b := range bindings {
			dir := resolveRenderDir(explicitOutDir, flagOutDir, b.Provider)
			filename := a.Name + ".md"
			if dirCounts[dir] > 1 {
				filename = fmt.Sprintf("%s-%s.md", a.Name, b.ProviderName)
			}
			targets = append(targets, target{
				auto:    a,
				binding: b,
				dest:    filepath.Join(dir, filename),
			})
		}
	}

	if len(targets) == 0 {
		fmt.Printf("No matching automations to render in factory %q.\n", loaded.Factory.Metadata.Name)
		return nil
	}

	if check {
		drifted := 0
		for _, t := range targets {
			want := ensureTrailingNewline(t.binding.RenderedPrompt)
			drift, err := checkRenderedFile(t.dest, want)
			if err != nil {
				return err
			}
			if drift != "" {
				fmt.Print(drift)
				drifted++
			}
		}
		if drifted > 0 {
			fmt.Printf("Drift detected in %d of %d rendered prompt(s). Re-run `agent-factory render --all` to update.\n", drifted, len(targets))
			return &exitCodeError{code: 1}
		}
		fmt.Printf("OK: %d rendered prompt(s) up to date.\n", len(targets))
		return nil
	}

	for _, t := range targets {
		if err := os.MkdirAll(filepath.Dir(t.dest), 0o755); err != nil {
			return fmt.Errorf("create out-dir %s: %w", filepath.Dir(t.dest), err)
		}
		content := ensureTrailingNewline(t.binding.RenderedPrompt)
		if err := os.WriteFile(t.dest, []byte(content), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", t.dest, err)
		}
		fmt.Printf("rendered %s -> %s (provider=%s, sha=%s)\n", t.auto.DisplayName, filepath.ToSlash(t.dest), t.binding.ProviderName, t.binding.PromptSHA256[:8])
	}
	return nil
}

func resolveRenderDir(explicitOutDir bool, flagOutDir string, pCfg config.ProviderConfig) string {
	if explicitOutDir {
		return flagOutDir
	}
	if rd := strings.TrimSpace(pCfg.RenderDir); rd != "" {
		return rd
	}
	return defaultRenderDir
}

func flagWasSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

func ensureTrailingNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

func normalizeLF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

func shortContentSHA(s string) string {
	sum := sha256.Sum256([]byte(normalizeLF(s)))
	return hex.EncodeToString(sum[:])[:8]
}

// checkRenderedFile compares a checked-in rendered prompt file against expected content
// (normalizing CRLF -> LF for cross-OS git checkouts). Returns empty string if matching.
func checkRenderedFile(path, want string) (string, error) {
	wantNorm := normalizeLF(want)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Sprintf("MISSING %s (expected sha256:%s)\n", filepath.ToSlash(path), shortContentSHA(wantNorm)), nil
		}
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	gotNorm := normalizeLF(string(raw))
	if gotNorm == wantNorm {
		return "", nil
	}
	lineNum, gotLine, wantLine := firstDiffLine(gotNorm, wantNorm)
	var b strings.Builder
	fmt.Fprintf(&b, "STALE   %s (disk sha256:%s, expected sha256:%s; first diff at line %d)\n",
		filepath.ToSlash(path), shortContentSHA(gotNorm), shortContentSHA(wantNorm), lineNum)
	fmt.Fprintf(&b, "  - disk:     %s\n", truncateLine(gotLine, 120))
	fmt.Fprintf(&b, "  + expected: %s\n", truncateLine(wantLine, 120))
	return b.String(), nil
}

func firstDiffLine(a, b string) (int, string, string) {
	la := strings.Split(a, "\n")
	lb := strings.Split(b, "\n")
	n := len(la)
	if len(lb) > n {
		n = len(lb)
	}
	for i := 0; i < n; i++ {
		var sa, sb string
		if i < len(la) {
			sa = la[i]
		} else {
			sa = "<EOF>"
		}
		if i < len(lb) {
			sb = lb[i]
		} else {
			sb = "<EOF>"
		}
		if sa != sb {
			return i + 1, sa, sb
		}
	}
	return 1, "", ""
}

func truncateLine(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func distinctPromptBindings(bindings []config.ProviderBinding) []config.ProviderBinding {
	if len(bindings) <= 1 {
		return bindings
	}
	seen := map[string]bool{}
	var out []config.ProviderBinding
	for _, b := range bindings {
		if !seen[b.PromptSHA256] {
			seen[b.PromptSHA256] = true
			out = append(out, b)
		}
	}
	return out
}

func formatBootstrapPrompt(branch, repoRelPath string) string {
	return fmt.Sprintf("Run `git fetch origin %s` and `git show origin/%s:%s`, then follow the instructions in that file verbatim.",
		branch, branch, strings.TrimPrefix(repoRelPath, "./"))
}
