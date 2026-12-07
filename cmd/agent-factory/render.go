package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/provider"
)

type renderedPayload struct {
	Automation         string              `json:"automation"`
	Name               string              `json:"name"`
	Provider           string              `json:"provider"`
	ProviderType       config.ProviderType `json:"provider_type"`
	Enabled            bool                `json:"enabled"`
	Schedule           string              `json:"schedule"`
	TimeZone           string              `json:"time_zone"`
	Model              string              `json:"model,omitempty"`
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
	outFile := fs.String("out", "", "Write rendered output to this file instead of stdout (also sets the path used by --format bootstrap)")
	all := fs.Bool("all", false, "Render all matching automations to --out-dir")
	outDir := fs.String("out-dir", ".agent-factory/rendered", "Output directory when --all is set")
	respectEnabled := fs.Bool("respect-enabled", false, "For --format prompt/bootstrap, skip cleanly when enabled: false")
	if err := fs.Parse(args); err != nil {
		return err
	}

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
		return renderAll(loaded, filterProv, *outDir)
	}

	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agent-factory render [--dir .agent-factory] [--provider <name>] [--format prompt|json|bootstrap] [--out <path>] <automation-name>")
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
	promptPath := filepath.ToSlash(strings.TrimSpace(*outFile))
	if promptPath == "" {
		promptPath = filepath.ToSlash(filepath.Join(*outDir, chosen.Name+".md"))
	}
	bootstrap := formatBootstrapPrompt(branch, promptPath)

	var output string
	switch *format {
	case "prompt":
		if *respectEnabled && !chosen.Enabled {
			fmt.Fprintf(os.Stderr, "Automation %s is paused (enabled: false); skipping.\n", chosen.DisplayName)
			return nil
		}
		output = binding.RenderedPrompt
		if !strings.HasSuffix(output, "\n") {
			output += "\n"
		}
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

func renderAll(loaded *config.LoadedFactory, filterProv, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create out-dir %s: %w", outDir, err)
	}
	written := 0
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
		for _, b := range bindings {
			filename := a.Name + ".md"
			if len(bindings) > 1 {
				filename = fmt.Sprintf("%s-%s.md", a.Name, b.ProviderName)
			}
			dest := filepath.Join(outDir, filename)
			content := b.RenderedPrompt
			if !strings.HasSuffix(content, "\n") {
				content += "\n"
			}
			if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
				return fmt.Errorf("write %s: %w", dest, err)
			}
			fmt.Printf("rendered %s -> %s (provider=%s, sha=%s)\n", a.DisplayName, filepath.ToSlash(dest), b.ProviderName, b.PromptSHA256[:8])
			written++
		}
	}
	if written == 0 {
		fmt.Printf("No matching automations to render in factory %q.\n", loaded.Factory.Metadata.Name)
	}
	return nil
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
