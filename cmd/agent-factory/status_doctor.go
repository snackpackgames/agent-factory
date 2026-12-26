package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/provider"
)

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	pf := addProviderFlags(fs, "Path to .agent-factory directory", "Show status for a specific named provider")
	outDir := fs.String("out-dir", "", "Directory containing checked-in rendered prompts (overrides provider.render_dir)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	explicitOutDir := flagWasSet(fs, "out-dir") && strings.TrimSpace(*outDir) != ""

	loaded, err := config.Load(*pf.dir, config.LoadOptions{TemplateDirs: pf.tplDirs})
	if err != nil {
		return err
	}
	selected, err := provider.SelectProviders(loaded, *pf.providerName)
	if err != nil {
		return err
	}

	var hasTriggerProviders bool
	var nonTriggerProviders []provider.NamedProvider
	for _, np := range selected {
		caps, cerr := config.CapabilitiesFor(np.Config.Type)
		if cerr != nil {
			return cerr
		}
		if caps.ReconcileTriggers {
			hasTriggerProviders = true
		} else {
			nonTriggerProviders = append(nonTriggerProviders, np)
		}
	}

	printedSection := false

	if hasTriggerProviders {
		backends, err := provider.SelectTriggerBackends(loaded, *pf.providerName)
		if err != nil {
			return err
		}
		ctx := context.Background()
		prefix := loaded.Factory.Metadata.Name + "/"
		totalFound := 0

		for _, grp := range backends {
			client, err := provider.NewGeminiClient(grp.PrimaryProvider, grp.PrimaryConfig)
			if err != nil {
				return err
			}
			liveTriggers, err := client.ListTriggers(ctx)
			if err != nil {
				return fmt.Errorf("list triggers (provider %s): %w", grp.PrimaryProvider, err)
			}

			var filterNames map[string]bool
			if strings.TrimSpace(*pf.providerName) != "" {
				filterNames = provider.CollectOwnedTriggerNames(loaded, grp.ProviderNames)
			}
			if len(backends) > 1 || len(nonTriggerProviders) > 0 {
				if printedSection {
					fmt.Println()
				}
				fmt.Printf("=== Provider(s): %s (type=%s) ===\n", strings.Join(grp.ProviderNames, ", "), grp.PrimaryConfig.Type)
				printedSection = true
			}
			for _, t := range liveTriggers {
				if !strings.HasPrefix(t.DisplayName, prefix) {
					continue
				}
				if filterNames != nil && !filterNames[t.DisplayName] {
					continue
				}
				totalFound++
				printedSection = true
				fmt.Printf("%s  id=%s  status=%s  schedule=%q (%s)  next=%s  failures=%d\n",
					t.DisplayName, t.ID, t.Status, t.Schedule, t.TimeZone, t.NextRunTime, t.ConsecutiveFailureCount)
				execs, err := client.ListTriggerExecutions(ctx, t.ID)
				if err == nil && len(execs) > 0 {
					last := execs[0]
					fmt.Printf("  latest execution: id=%s status=%s start=%s end=%s interaction=%s env=%s\n",
						last.ID, last.Status, last.StartTime, last.EndTime, last.InteractionID, last.EnvironmentID)
					if last.Error != "" {
						fmt.Printf("  error: %s\n", last.Error)
					}
					if last.InteractionID != "" {
						if inter, ierr := client.GetInteraction(ctx, last.InteractionID); ierr == nil && inter.Usage != nil {
							fmt.Printf("  usage: input=%d cached=%d output=%d thought=%d total=%d\n",
								inter.Usage.TotalInputTokens, inter.Usage.TotalCachedTokens,
								inter.Usage.TotalOutputTokens, inter.Usage.TotalThoughtTokens, inter.Usage.TotalTokens)
						}
					}
				}
			}
		}
		if totalFound == 0 {
			fmt.Printf("No live triggers found for factory %q.\n", loaded.Factory.Metadata.Name)
			printedSection = true
		}
	}

	for _, np := range nonTriggerProviders {
		caps, _ := config.CapabilitiesFor(np.Config.Type)
		if printedSection {
			fmt.Println()
		}
		printedSection = true

		switch {
		case caps.SupportsRenderDir || explicitOutDir:
			dir := resolveRenderDir(explicitOutDir, *outDir, np.Config)
			fmt.Printf("=== Provider: %s (type=%s, render_dir=%s) ===\n", np.Name, np.Config.Type, filepath.ToSlash(dir))
		case caps.DirectExec:
			fmt.Printf("=== Provider: %s (type=%s, mode=direct-exec) ===\n", np.Name, np.Config.Type)
		default:
			fmt.Printf("=== Provider: %s (type=%s) ===\n", np.Name, np.Config.Type)
		}

		bound := automationsForProvider(loaded, np.Name)
		if len(bound) == 0 {
			fmt.Println("  (no automations bound)")
			continue
		}
		for _, item := range bound {
			state := "active"
			if !item.auto.Enabled {
				state = "paused"
			}
			model := item.binding.Model
			if model == "" {
				model = "(unpinned)"
			}
			extras := ""
			if caps.SupportsRenderDir || explicitOutDir {
				dest := filepath.Join(resolveRenderDir(explicitOutDir, *outDir, np.Config), item.auto.Name+".md")
				st := renderedFileStatus(dest, ensureTrailingNewline(item.binding.RenderedPrompt))
				extras += fmt.Sprintf("  rendered=%s (%s)", st, filepath.ToSlash(dest))
			} else if item.auto.HasContract {
				contract := "branch=" + item.auto.BranchPrefix
				if item.auto.BranchPrefix == "" {
					contract = "result-block-only"
				}
				extras += fmt.Sprintf("  contract=%s", contract)
			}
			fmt.Printf("  %s  state=%s  schedule=%q (%s)  model=%s  prompt_sha=%s%s\n",
				item.binding.DisplayName, state, item.auto.Schedule, item.auto.TimeZone, model, item.binding.PromptSHA256[:8], extras)
		}
	}
	return nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	pf := addProviderFlags(fs, "Path to .agent-factory directory", "Run diagnostics for a specific named provider")
	outDir := fs.String("out-dir", "", "Directory containing checked-in rendered prompts to verify for offline providers")
	if err := fs.Parse(args); err != nil {
		return err
	}
	explicitOutDir := flagWasSet(fs, "out-dir") && strings.TrimSpace(*outDir) != ""

	loaded, err := config.Load(*pf.dir, config.LoadOptions{TemplateDirs: pf.tplDirs})
	if err != nil {
		return err
	}
	selected, err := provider.SelectProviders(loaded, *pf.providerName)
	if err != nil {
		return err
	}
	ctx := context.Background()
	var failures []string

	for idx, np := range selected {
		if len(selected) > 1 {
			if idx > 0 {
				fmt.Println()
			}
			fmt.Printf("========== Provider: %s (type=%s) ==========\n", np.Name, np.Config.Type)
		}
		if !np.Config.Type.IsGemini() {
			if err := runOfflineDoctor(loaded, np, *outDir, explicitOutDir); err != nil {
				failures = append(failures, err.Error())
			}
			continue
		}
		client, err := provider.NewGeminiClient(np.Name, np.Config)
		if err != nil {
			return err
		}

		fmt.Println("=== 1. Credentials ===")
		creds, err := client.ListCredentials(ctx)
		if err != nil {
			fmt.Printf("FAIL list credentials: %v\n", err)
		} else {
			for _, c := range creds {
				fmt.Printf("  - id=%s type=%s status=%s\n", c.ID, c.Type, c.Status)
			}
		}

		if caps, cerr := config.CapabilitiesFor(np.Config.Type); cerr == nil && caps.ReconcileTriggers {
			fmt.Println("\n=== 2. Stored Trigger Schema (GET /v1beta/triggers/{id}) ===")
			liveTriggers, err := client.ListTriggers(ctx)
			if err != nil {
				fmt.Printf("FAIL list triggers: %v\n", err)
			} else {
				prefix := loaded.Factory.Metadata.Name + "/"
				for _, t := range liveTriggers {
					if !strings.HasPrefix(t.DisplayName, prefix) {
						continue
					}
					raw, gerr := client.GetTriggerRaw(ctx, t.ID)
					if gerr != nil {
						fmt.Printf("FAIL get trigger %s: %v\n", t.DisplayName, gerr)
						continue
					}
					// Truncate long prompt strings for readable logs
					if inter, ok := raw["interaction"].(map[string]any); ok {
						if inp, ok := inter["input"].(string); ok && len(inp) > 120 {
							inter["input"] = fmt.Sprintf("<string len=%d>", len(inp))
						} else if parts, ok := inter["input"].([]any); ok {
							inter["input"] = fmt.Sprintf("<array len=%d>", len(parts))
						}
					}
					b, _ := json.MarshalIndent(raw, "", "  ")
					fmt.Printf("Trigger %s:\n%s\n", t.DisplayName, string(b))
					break
				}
			}
		}

		agent := np.Config.Agent
		model := "gemini-3.5-flash-lite"

		runProbe := func(label string, env map[string]any) bool {
			fmt.Printf("\n=== Probe: %s ===\n", label)
			payload := map[string]any{
				"agent": agent,
				"agent_config": map[string]any{
					"type":             "antigravity",
					"model":            model,
					"max_total_tokens": "20000",
				},
				"input":       "Reply with exactly OK.",
				"environment": env,
			}
			resp, perr := client.CreateInteraction(ctx, payload)
			if perr != nil {
				fmt.Printf("FAIL: %v\n", perr)
				return false
			}
			b, _ := json.MarshalIndent(resp, "", "  ")
			fmt.Printf("OK:\n%s\n", string(b))
			return true
		}

		okBare := runProbe("3a. Bare remote sandbox (no sources, no credentials)", map[string]any{
			"type": "remote",
		})
		if !okBare {
			continue
		}

		defEnv, hasDef := loaded.Environments[loaded.Factory.Defaults.Environment]
		if !hasDef {
			continue
		}
		if defEnv.Sandbox.Network != nil {
			runProbe("3b. Remote sandbox + network allowlist/credential only", map[string]any{
				"type":    "remote",
				"network": defEnv.Sandbox.Network,
			})
		}
		if len(defEnv.Sandbox.Sources) > 0 {
			runProbe("3c. Remote sandbox + repository sources only", map[string]any{
				"type":    "remote",
				"sources": defEnv.Sandbox.Sources,
			})
		}
		if defEnv.Sandbox.Network != nil && len(defEnv.Sandbox.Sources) > 0 {
			fullEnv := map[string]any{
				"type":    "remote",
				"sources": defEnv.Sandbox.Sources,
				"network": defEnv.Sandbox.Network,
			}
			if len(defEnv.Sandbox.Env) > 0 {
				fullEnv["env"] = defEnv.Sandbox.Env
			}
			if !runProbe("3d. Full environment (sources + network credentials + env)", fullEnv) {
				return fmt.Errorf("doctor probe 3d failed on provider %s: combined environment (sources + network credentials) rejected", np.Name)
			}
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "; "))
	}
	return nil
}

type providerAutomation struct {
	auto    config.ResolvedAutomation
	binding config.ProviderBinding
}

func automationsForProvider(loaded *config.LoadedFactory, providerName string) []providerAutomation {
	var out []providerAutomation
	for _, a := range loaded.Automations {
		if b, ok := a.BindingByProvider(providerName); ok {
			out = append(out, providerAutomation{auto: a, binding: b})
		}
	}
	return out
}

func renderedFileStatus(path, want string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "missing"
		}
		return "error"
	}
	if normalizeLF(string(raw)) == normalizeLF(want) {
		return "ok"
	}
	return "stale"
}

// reportSettingsDeny warns about deny rules that this provider can only pick up from the
// repository's .claude/settings.json, because it takes no per-run tool flags.
func reportSettingsDeny(path string, bound []providerAutomation) {
	var settings struct {
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(raw, &settings)
	}
	if err != nil && !os.IsNotExist(err) {
		fmt.Printf("  WARN .claude/settings.json: %v\n", err)
		return
	}
	have := map[string]bool{}
	for _, r := range settings.Permissions.Deny {
		have[r] = true
	}
	var missing []string
	for _, item := range bound {
		for _, r := range item.auto.Permissions.Deny {
			if !have[r] {
				have[r] = true
				missing = append(missing, r)
			}
		}
	}
	if len(missing) > 0 {
		fmt.Printf("  WARN .claude/settings.json does not deny: %s\n", strings.Join(missing, ", "))
	}
}

func runOfflineDoctor(loaded *config.LoadedFactory, np provider.NamedProvider, flagOutDir string, explicitOutDir bool) error {
	caps, err := config.CapabilitiesFor(np.Config.Type)
	if err != nil {
		return err
	}
	bound := automationsForProvider(loaded, np.Name)
	failedChecks := 0

	// 1. Offline config & automation bindings.
	fmt.Println("=== 1. Offline Config & Bindings ===")
	active, paused := 0, 0
	boundNames := make(map[string]bool, len(bound))
	for _, item := range bound {
		boundNames[item.auto.Name] = true
		if item.auto.Enabled {
			active++
		} else {
			paused++
		}
	}
	fmt.Printf("  OK   provider=%s type=%s automations=%d (active=%d, paused=%d)\n",
		np.Name, np.Config.Type, len(bound), active, paused)
	if len(bound) == 0 {
		fmt.Printf("  WARN no automations bound to provider %q\n", np.Name)
	}
	for _, item := range bound {
		state := "active"
		if !item.auto.Enabled {
			state = "paused"
		}
		model := item.binding.Model
		if model == "" {
			model = "(unpinned)"
		}
		fmt.Printf("  - %s  state=%s  schedule=%q (%s)  model=%s  prompt_sha=%s\n",
			item.binding.DisplayName, state, item.auto.Schedule, item.auto.TimeZone, model, item.binding.PromptSHA256[:8])
	}
	for _, w := range loaded.Warnings {
		prefix, _, _ := strings.Cut(w, ":")
		if boundNames[strings.TrimSpace(prefix)] {
			fmt.Printf("  WARN %s\n", w)
		}
	}

	// 2. Run contracts & guardrails.
	fmt.Println("\n=== 2. Run Contracts & Guardrails ===")
	if loaded.BranchRoot != "" {
		fmt.Printf("  OK   guardrails.branch_root=%q\n", loaded.BranchRoot)
	} else {
		fmt.Println(`  OK   guardrails.branch_root="" (result-block-only PR detection)`)
	}
	if len(loaded.FrozenPaths) > 0 {
		fmt.Printf("  OK   guardrails.frozen_paths=[%s]\n", strings.Join(loaded.FrozenPaths, ", "))
	} else {
		fmt.Println("  WARN guardrails.frozen_paths is empty; agent PRs can modify factory config or workflows")
	}
	if len(loaded.HiddenVerify) > 0 {
		fmt.Printf("  OK   guardrails.hidden_verify=%d step(s)\n", len(loaded.HiddenVerify))
	}
	if loaded.Standards == nil {
		fmt.Println("  WARN standards are off; add `standards: {}` to factory.yaml (see docs/standards.md)")
	} else {
		fmt.Printf("  OK   standards=on rules=%d max_instruction_lines=%d duplicate_threshold=%g\n",
			len(loaded.Standards.Rules), loaded.Standards.MaxInstructionLines, loaded.Standards.Duplicates.Threshold)
	}
	if !caps.SupportsToolFlags && len(bound) > 0 {
		reportSettingsDeny(filepath.Join(filepath.Dir(loaded.RootDir), ".claude", "settings.json"), bound)
	}
	for _, item := range bound {
		if !item.auto.HasContract {
			fmt.Printf("  WARN %s: no run contract (objective/verify/output); check-pr will skip contract checks\n", item.binding.DisplayName)
			continue
		}
		if !strings.Contains(item.binding.RenderedPrompt, "## Agent Factory run contract") ||
			!strings.Contains(item.binding.RenderedPrompt, config.ResultBlockMarker) {
			fmt.Printf("  FAIL %s: compiled prompt is missing run contract or result block marker\n", item.binding.DisplayName)
			failedChecks++
			continue
		}
		branchInfo := "branch=" + item.auto.BranchPrefix
		if item.auto.BranchPrefix == "" {
			branchInfo = "result-block-only"
		}
		fmt.Printf("  OK   %s: contract=valid %s verify=%d artifacts=%d\n",
			item.binding.DisplayName, branchInfo, len(item.auto.Verify), len(item.auto.OutputArtifacts))
	}

	// 3. Rendered prompt readiness.
	fmt.Println("\n=== 3. Rendered Prompt Readiness ===")
	if explicitOutDir || caps.SupportsRenderDir {
		dir := resolveRenderDir(explicitOutDir, flagOutDir, np.Config)
		if len(bound) == 0 {
			fmt.Printf("  OK   no rendered prompts required for provider %q (render_dir=%s)\n", np.Name, filepath.ToSlash(dir))
		}
		for _, item := range bound {
			dest := filepath.Join(dir, item.auto.Name+".md")
			want := ensureTrailingNewline(item.binding.RenderedPrompt)
			drift, err := checkRenderedFile(dest, want)
			if err != nil {
				return err
			}
			if drift == "" {
				fmt.Printf("  OK   %s (sha256:%s)\n", filepath.ToSlash(dest), shortContentSHA(want))
				continue
			}
			if strings.HasPrefix(drift, "MISSING ") && !explicitOutDir {
				fmt.Printf("  WARN %s", drift)
				fmt.Printf("       hint: run `agent-factory render --provider %s --all` (or pass `--out-dir` to enforce)\n", np.Name)
				continue
			}
			indented := strings.ReplaceAll(strings.TrimRight(drift, "\n"), "\n", "\n       ")
			fmt.Printf("  FAIL %s\n", indented)
			failedChecks++
		}
	} else {
		fmt.Printf("  OK   workflow-driven render mode (use `agent-factory render --provider %s --format json <automation>`; pass `--out-dir` to verify files on disk)\n", np.Name)
	}

	if failedChecks > 0 {
		return fmt.Errorf("offline doctor failed for provider %q: %d check(s) failed", np.Name, failedChecks)
	}
	return nil
}
