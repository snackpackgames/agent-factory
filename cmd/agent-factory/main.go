package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
	"github.com/snackpackgames/agent-factory/internal/reconcile"
)

var version = "0.1.0-dev"

type kvFlags map[string]string

func (k kvFlags) String() string {
	var parts []string
	for key, val := range k {
		parts = append(parts, fmt.Sprintf("%s=%s", key, val))
	}
	return strings.Join(parts, ",")
}

func (k kvFlags) Set(s string) error {
	parts := strings.SplitN(s, "=", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return fmt.Errorf("expected name=path, got %q", s)
	}
	k[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	return nil
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "validate":
		err = runValidate(args)
	case "plan":
		err = runPlan(args)
	case "apply":
		err = runApply(args)
	case "run":
		err = runTriggerNow(args)
	case "exec":
		err = runExec(args)
	case "status":
		err = runStatus(args)
	case "doctor":
		err = runDoctor(args)
	case "delete-triggers":
		err = runDeleteTriggers(args)
	case "inspect":
		err = runInspect(args)
	case "env":
		err = runEnv(args)
	case "credentials":
		err = runCredentials(args)
	case "check-pr":
		err = runCheckPR(args)
	case "version", "-v", "--version":
		fmt.Printf("agent-factory %s\n", version)
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		var exitErr *exitCodeError
		if errors.As(err, &exitErr) {
			if exitErr.msg != "" {
				fmt.Fprintln(os.Stderr, exitErr.msg)
			}
			os.Exit(exitErr.code)
		}
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

type exitCodeError struct {
	code int
	msg  string
}

func (e *exitCodeError) Error() string { return e.msg }

func printUsage() {
	fmt.Print(`agent-factory — Declarative YAML runner & reconciler for Gemini Managed Agents

Usage:
  agent-factory <command> [flags]

Commands:
  validate         Validate .agent-factory/ YAML files and render templates offline
  plan             Diff .agent-factory/ YAML against live Gemini Triggers (no changes)
  apply            Reconcile live Gemini Triggers to match .agent-factory/ YAML
  run              Fire a live Gemini Trigger immediately by automation name
  exec             Execute an automation directly via Gemini Interactions API (background + poll)
  status           Show live status, next run, and recent executions for this factory
  doctor           Inspect stored credentials, raw trigger schema, and run minimal interaction probes
  delete-triggers  Delete all live Gemini Triggers owned by this factory
  credentials      Manage write-only Gemini API credentials (list, create, rotate, delete)
  check-pr         Check an agent PR against guardrails read from its base ref (offline)
  version          Print CLI version

Environment:
  GEMINI_API_KEY       Required for plan, apply, run, exec, status, doctor, delete-triggers, and credentials
  GEMINI_API_BASE_URL  Optional override for Gemini API base URL
`)
}

func newClientFromEnv() (*gemini.Client, error) {
	key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	if key == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY environment variable is required")
	}
	c := gemini.NewClient(key)
	if base := strings.TrimSpace(os.Getenv("GEMINI_API_BASE_URL")); base != "" {
		c.BaseURL = base
	}
	return c, nil
}

func runValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	asJSON := fs.Bool("json", false, "Print compiled trigger payloads as JSON")
	strict := fs.Bool("strict", false, "Treat warnings as errors (the agent-factory/v2 behavior)")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (repeatable: name=/abs/path)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	for _, w := range loaded.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}
	if *strict && len(loaded.Warnings) > 0 {
		return fmt.Errorf("%d warning(s) with --strict", len(loaded.Warnings))
	}

	if *asJSON {
		var triggers []gemini.Trigger
		for _, a := range loaded.Automations {
			triggers = append(triggers, reconcile.BuildDesiredTrigger(a))
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(triggers)
	}

	fmt.Printf("Valid factory: %s (%d environment(s), %d automation(s), %d credential ref(s))\n",
		loaded.Factory.Metadata.Name,
		len(loaded.Environments),
		len(loaded.Automations),
		len(loaded.Factory.Credentials),
	)
	for _, a := range loaded.Automations {
		state := "active"
		if !a.Enabled {
			state = "paused"
		}
		contract := "none"
		if a.HasContract {
			contract = "branch=" + a.BranchPrefix
			if a.BranchPrefix == "" {
				contract = "result-block-only"
			}
		}
		fmt.Printf("  - %-28s schedule=%q (%s) model=%s max_tokens=%d runs/day<=%d state=%s prompt_sha=%s contract=%s\n",
			a.DisplayName, a.Schedule, a.TimeZone, a.Model, a.MaxTotalTokens, a.RunsPerDay, state, a.PromptSHA256[:8], contract)
	}
	fmt.Printf("Worst-case spend: %d tokens/day across enabled automations", loaded.WorstCaseDailyTokens)
	if m := loaded.Factory.Guardrails.MaxDailyTokens; m > 0 {
		fmt.Printf(" (cap %d)", m)
	}
	fmt.Println()
	if len(loaded.FrozenPaths) > 0 {
		fmt.Printf("Frozen paths for agent PRs: %s\n", strings.Join(loaded.FrozenPaths, ", "))
	}
	return nil
}

func runPlan(args []string) error {
	fs := flag.NewFlagSet("plan", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	prune := fs.Bool("prune", false, "Plan deletion of orphaned triggers owned by this factory")
	markdown := fs.Bool("markdown", false, "Format plan output as GitHub-flavored Markdown")
	detailedExit := fs.Bool("detailed-exitcode", false, "Exit with code 2 when drift/changes are detected")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}

	ctx := context.Background()
	liveTriggers, err := client.ListTriggers(ctx)
	if err != nil {
		return fmt.Errorf("list triggers: %w", err)
	}
	liveCreds, err := client.ListCredentials(ctx)
	if err != nil {
		return fmt.Errorf("list credentials: %w", err)
	}

	plan := reconcile.ComputePlan(loaded, liveTriggers, liveCreds, *prune)
	if *markdown {
		fmt.Print(reconcile.FormatPlanMarkdown(plan))
	} else {
		fmt.Print(reconcile.FormatPlanText(plan))
	}

	if *detailedExit && (plan.HasChanges() || len(plan.MissingCredentials) > 0) {
		return &exitCodeError{code: 2}
	}
	return nil
}

func runApply(args []string) error {
	fs := flag.NewFlagSet("apply", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	prune := fs.Bool("prune", false, "Delete orphaned triggers owned by this factory")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}

	ctx := context.Background()
	liveTriggers, err := client.ListTriggers(ctx)
	if err != nil {
		return fmt.Errorf("list triggers: %w", err)
	}
	liveCreds, err := client.ListCredentials(ctx)
	if err != nil {
		return fmt.Errorf("list credentials: %w", err)
	}

	plan := reconcile.ComputePlan(loaded, liveTriggers, liveCreds, *prune)
	fmt.Print(reconcile.FormatPlanText(plan))

	if !plan.HasChanges() && len(plan.MissingCredentials) == 0 {
		fmt.Println("\nNo changes to apply.")
		return nil
	}

	lines, err := reconcile.Apply(ctx, client, plan)
	fmt.Println("\nApply results:")
	for _, line := range lines {
		fmt.Println(" ", line)
	}
	return err
}

func runTriggerNow(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agent-factory run [--dir .agent-factory] <automation-name>")
	}
	targetName := fs.Arg(0)

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}

	wantDisplayName := targetName
	if !strings.Contains(wantDisplayName, "/") {
		wantDisplayName = loaded.Factory.Metadata.Name + "/" + targetName
	}

	ctx := context.Background()
	liveTriggers, err := client.ListTriggers(ctx)
	if err != nil {
		return fmt.Errorf("list triggers: %w", err)
	}
	for _, t := range liveTriggers {
		if t.DisplayName == wantDisplayName {
			exec, err := client.RunTrigger(ctx, t.ID)
			if err != nil {
				return fmt.Errorf("run trigger %s (%s): %w", t.DisplayName, t.ID, err)
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(exec)
		}
	}
	return fmt.Errorf("live trigger %q not found (run `agent-factory apply` first)", wantDisplayName)
}

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}

	ctx := context.Background()
	liveTriggers, err := client.ListTriggers(ctx)
	if err != nil {
		return fmt.Errorf("list triggers: %w", err)
	}

	prefix := loaded.Factory.Metadata.Name + "/"
	found := 0
	for _, t := range liveTriggers {
		if !strings.HasPrefix(t.DisplayName, prefix) {
			continue
		}
		found++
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
	if found == 0 {
		fmt.Printf("No live triggers found for factory %q.\n", loaded.Factory.Metadata.Name)
	}
	return nil
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()

	fmt.Println("=== 1. Credentials ===")
	creds, err := client.ListCredentials(ctx)
	if err != nil {
		fmt.Printf("FAIL list credentials: %v\n", err)
	} else {
		for _, c := range creds {
			fmt.Printf("  - id=%s type=%s status=%s\n", c.ID, c.Type, c.Status)
		}
	}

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

	agent := loaded.Factory.Provider.Agent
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
		return nil
	}

	defEnv, hasDef := loaded.Environments[loaded.Factory.Defaults.Environment]
	if !hasDef {
		return nil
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
			return fmt.Errorf("doctor probe 3d failed: combined environment (sources + network credentials) rejected")
		}
	}
	return nil
}

func buildEnvSpec(sb config.SandboxConfig) map[string]any {
	envSpec := map[string]any{
		"type": sb.Type,
	}
	if len(sb.Sources) > 0 {
		envSpec["sources"] = sb.Sources
	}
	if len(sb.Env) > 0 {
		envSpec["env"] = sb.Env
	}
	if sb.Network != nil {
		envSpec["network"] = sb.Network
	}
	return envSpec
}

func writeEnvIDFile(path, envID string) {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(envID) == "" {
		return
	}
	if err := os.WriteFile(path, []byte(strings.TrimSpace(envID)+"\n"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "warning: could not write environment_id to %s: %v\n", path, err)
	}
}

func verifyDeclaredCredentials(ctx context.Context, client *gemini.Client, creds []config.CredentialRef) error {
	if len(creds) == 0 {
		return nil
	}
	liveCreds, err := client.ListCredentials(ctx)
	if err != nil {
		return fmt.Errorf("list credentials: %w", err)
	}
	credSet := make(map[string]bool, len(liveCreds))
	for _, c := range liveCreds {
		credSet[c.ID] = true
	}
	var missing []string
	for _, req := range creds {
		if !credSet[req.ID] {
			missing = append(missing, req.ID)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required Gemini credentials: %s", strings.Join(missing, ", "))
	}
	return nil
}

func warmEnvironment(
	ctx context.Context,
	client *gemini.Client,
	agent string,
	env config.Environment,
	pollInterval time.Duration,
) (string, error) {
	model := env.Sandbox.BootstrapModel
	if strings.TrimSpace(model) == "" {
		model = "gemini-3.5-flash-lite"
	}
	prompt := strings.TrimSpace(env.Sandbox.Bootstrap)
	if prompt == "" {
		prompt = "Verify the mounted workspace exists and reply with OK."
	}

	payload := map[string]any{
		"agent": agent,
		"agent_config": map[string]any{
			"type":             "antigravity",
			"model":            model,
			"max_total_tokens": "400000",
		},
		"input":       prompt,
		"background":  true,
		"store":       true,
		"environment": buildEnvSpec(env.Sandbox),
	}

	started := time.Now()
	fmt.Printf("Warming fresh sandbox environment %q (model=%s)...\n", env.Metadata.Name, model)
	inter, err := client.CreateInteraction(ctx, payload)
	if err != nil {
		return "", fmt.Errorf("warm environment %s: %w", env.Metadata.Name, err)
	}
	fmt.Printf("Bootstrap interaction started: id=%s status=%s env=%s\n", inter.ID, inter.Status, inter.EnvironmentID)

	deadline := started.Add(15 * time.Minute)
	lastLog := time.Now()
	for inter.Status == "" || inter.Status == "queued" || inter.Status == "in_progress" {
		if time.Now().After(deadline) {
			_ = client.CancelInteraction(ctx, inter.ID)
			return inter.EnvironmentID, fmt.Errorf("bootstrap interaction %s timed out after 15m", inter.ID)
		}
		time.Sleep(pollInterval)
		updated, perr := client.GetInteraction(ctx, inter.ID)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "bootstrap poll warning (%s): %v\n", inter.ID, perr)
			continue
		}
		inter = updated
		if time.Since(lastLog) >= 60*time.Second {
			fmt.Printf("  [bootstrap %s] status=%s env=%s\n", time.Since(started).Round(time.Second), inter.Status, inter.EnvironmentID)
			lastLog = time.Now()
		}
	}

	elapsed := time.Since(started).Round(time.Second)
	fmt.Printf("Bootstrap finished in %s: status=%s env=%s", elapsed, inter.Status, inter.EnvironmentID)
	if inter.Usage != nil {
		fmt.Printf(" tokens=%d", inter.Usage.TotalTokens)
	}
	fmt.Println()
	if inter.Status != "completed" {
		return inter.EnvironmentID, fmt.Errorf("bootstrap interaction %s finished with status %q", inter.ID, inter.Status)
	}
	return inter.EnvironmentID, nil
}

func runEnv(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: agent-factory env warm [--dir .agent-factory] [--write-environment-id <path>] <env-name>")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "warm":
		fs := flag.NewFlagSet("env warm", flag.ExitOnError)
		dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
		pollInterval := fs.Duration("poll-interval", 10*time.Second, "Polling interval")
		writeEnvID := fs.String("write-environment-id", "", "Write resulting environment_id to this file")
		tplDirs := kvFlags{}
		fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		envName := "default"
		if fs.NArg() >= 1 {
			envName = fs.Arg(0)
		}
		loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
		if err != nil {
			return err
		}
		env, ok := loaded.Environments[envName]
		if !ok {
			return fmt.Errorf("environment %q not found in %s", envName, *dir)
		}
		client, err := newClientFromEnv()
		if err != nil {
			return err
		}
		ctx := context.Background()
		if err := verifyDeclaredCredentials(ctx, client, loaded.Factory.Credentials); err != nil {
			return err
		}
		envID, err := warmEnvironment(ctx, client, loaded.Factory.Provider.Agent, env, *pollInterval)
		writeEnvIDFile(*writeEnvID, envID)
		if err != nil {
			return err
		}
		fmt.Printf("Warm environment ready: %s\n", envID)
		return nil
	default:
		return fmt.Errorf("unknown env subcommand %q (expected warm)", sub)
	}
}

func runExec(args []string) error {
	fs := flag.NewFlagSet("exec", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	respectEnabled := fs.Bool("respect-enabled", false, "Skip cleanly if automation has enabled: false")
	pollInterval := fs.Duration("poll-interval", 10*time.Second, "Polling interval for background interaction status")
	envIDFlag := fs.String("environment-id", "", "Reuse an existing warm sandbox environment_id (falls back to AGENT_FACTORY_ENVIRONMENT_ID)")
	freshEnv := fs.Bool("fresh-environment", false, "Ignore cached environment_id and provision a fresh sandbox")
	writeEnvID := fs.String("write-environment-id", "", "Write the active environment_id to this file for reuse across runs")
	maxCumOverride := fs.Int64("max-cumulative-tokens", 0, "Override hard client-side cumulative token cap (0 = use YAML config)")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agent-factory exec [--dir .agent-factory] [--respect-enabled] [--environment-id <id>] <automation-name>")
	}
	targetName := fs.Arg(0)

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}

	var chosen *config.ResolvedAutomation
	for i := range loaded.Automations {
		a := &loaded.Automations[i]
		if a.Name == targetName || a.DisplayName == targetName {
			chosen = a
			break
		}
	}
	if chosen == nil {
		return fmt.Errorf("automation %q not found in %s", targetName, *dir)
	}
	if *respectEnabled && !chosen.Enabled {
		fmt.Printf("Automation %s is paused (enabled: false); skipping.\n", chosen.DisplayName)
		return nil
	}

	client, err := newClientFromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()

	if err := verifyDeclaredCredentials(ctx, client, loaded.Factory.Credentials); err != nil {
		return err
	}

	maxCumulative := chosen.MaxCumulativeTokens
	if *maxCumOverride > 0 {
		maxCumulative = *maxCumOverride
	}

	cachedEnvID := strings.TrimSpace(*envIDFlag)
	if cachedEnvID == "" {
		cachedEnvID = strings.TrimSpace(os.Getenv("AGENT_FACTORY_ENVIRONMENT_ID"))
	}
	if *freshEnv {
		cachedEnvID = ""
	}

	newPayload := func(envField any) map[string]any {
		return map[string]any{
			"agent": chosen.Agent,
			"agent_config": map[string]any{
				"type":             "antigravity",
				"model":            chosen.Model,
				"max_total_tokens": strconv.FormatInt(chosen.MaxTotalTokens, 10),
			},
			"input":       chosen.RenderedPrompt,
			"background":  true,
			"store":       true,
			"environment": envField,
		}
	}

	started := time.Now()
	fmt.Printf("Starting %s (model=%s, max_tokens=%d, max_cumulative=%d, timeout=%ds)...\n",
		chosen.DisplayName, chosen.Model, chosen.MaxTotalTokens, maxCumulative, chosen.ExecutionTimeoutSeconds)

	var inter gemini.InteractionResponse
	reused := false
	if cachedEnvID != "" {
		fmt.Printf("Attempting to reuse warm environment %s...\n", cachedEnvID)
		inter, err = client.CreateInteraction(ctx, newPayload(cachedEnvID))
		if err == nil {
			reused = true
		} else {
			var apiErr *gemini.APIError
			if errors.As(err, &apiErr) && (apiErr.StatusCode == 400 || apiErr.StatusCode == 404) {
				fmt.Printf("Warm environment %s unavailable (HTTP %d); falling back to fresh sandbox.\n", cachedEnvID, apiErr.StatusCode)
			} else {
				return fmt.Errorf("create interaction for %s (env=%s): %w", chosen.DisplayName, cachedEnvID, err)
			}
		}
	}

	if !reused {
		var envField any = buildEnvSpec(chosen.Environment.Sandbox)
		if chosen.Environment.Sandbox.Persist && strings.TrimSpace(chosen.Environment.Sandbox.Bootstrap) != "" {
			warmedID, werr := warmEnvironment(ctx, client, chosen.Agent, chosen.Environment, *pollInterval)
			writeEnvIDFile(*writeEnvID, warmedID)
			if werr != nil {
				return fmt.Errorf("bootstrap persistent environment %s: %w", chosen.EnvironmentName, werr)
			}
			envField = warmedID
		}
		inter, err = client.CreateInteraction(ctx, newPayload(envField))
		if err != nil {
			return fmt.Errorf("create interaction for %s: %w", chosen.DisplayName, err)
		}
	}

	writeEnvIDFile(*writeEnvID, inter.EnvironmentID)
	fmt.Printf("Interaction started: id=%s status=%s env=%s (reused=%v)\n", inter.ID, inter.Status, inter.EnvironmentID, reused)

	deadline := started.Add(time.Duration(chosen.ExecutionTimeoutSeconds) * time.Second)
	lastStatus := inter.Status
	lastLog := time.Now()

	for isInteractionActive(inter.Status) {
		if time.Now().After(deadline) {
			fmt.Printf("Timeout reached (%ds); canceling interaction %s...\n", chosen.ExecutionTimeoutSeconds, inter.ID)
			_ = client.CancelInteraction(ctx, inter.ID)
			if raw, rerr := client.GetInteractionRaw(ctx, inter.ID); rerr == nil {
				printInteractionSummary(raw, 10)
			}
			return fmt.Errorf("interaction %s timed out after %ds", inter.ID, chosen.ExecutionTimeoutSeconds)
		}
		time.Sleep(*pollInterval)
		updated, perr := client.GetInteraction(ctx, inter.ID)
		if perr != nil {
			fmt.Fprintf(os.Stderr, "poll warning (%s): %v\n", inter.ID, perr)
			continue
		}
		inter = updated
		writeEnvIDFile(*writeEnvID, inter.EnvironmentID)

		if shouldCancelForTokenCap(inter, maxCumulative) {
			fmt.Printf("Cumulative token cap exceeded (%d > %d); canceling interaction %s...\n",
				inter.Usage.TotalTokens, maxCumulative, inter.ID)
			_ = client.CancelInteraction(ctx, inter.ID)
			if raw, rerr := client.GetInteractionRaw(ctx, inter.ID); rerr == nil {
				printInteractionSummary(raw, 10)
			}
			return fmt.Errorf("interaction %s exceeded max_cumulative_tokens (%d > %d)",
				inter.ID, inter.Usage.TotalTokens, maxCumulative)
		}

		if inter.Status != lastStatus || time.Since(lastLog) >= 60*time.Second {
			toks := int64(0)
			if inter.Usage != nil {
				toks = inter.Usage.TotalTokens
			}
			fmt.Printf("  [%s] status=%s env=%s steps=%d outputs=%d tokens=%d\n",
				time.Since(started).Round(time.Second), inter.Status, inter.EnvironmentID,
				len(inter.Steps), len(inter.Outputs), toks)
			lastStatus = inter.Status
			lastLog = time.Now()
		}
	}

	elapsed := time.Since(started).Round(time.Second)
	fmt.Printf("\nFinished %s in %s:\n", chosen.DisplayName, elapsed)
	fmt.Printf("  interaction_id: %s\n", inter.ID)
	fmt.Printf("  environment_id: %s\n", inter.EnvironmentID)
	fmt.Printf("  status:         %s\n", inter.Status)
	if inter.Usage != nil {
		fmt.Printf("  usage:          input=%d cached=%d output=%d thought=%d total=%d\n",
			inter.Usage.TotalInputTokens, inter.Usage.TotalCachedTokens,
			inter.Usage.TotalOutputTokens, inter.Usage.TotalThoughtTokens, inter.Usage.TotalTokens)
		if maxCumulative > 0 && inter.Usage.TotalTokens > maxCumulative {
			fmt.Printf("  warning:        total tokens %d exceeded max_cumulative_tokens %d (reported after completion)\n",
				inter.Usage.TotalTokens, maxCumulative)
		}
	}
	if inter.Error != nil {
		b, _ := json.Marshal(inter.Error)
		fmt.Printf("  error:          %s\n", string(b))
	}
	if len(inter.Errors) > 0 {
		b, _ := json.Marshal(inter.Errors)
		fmt.Printf("  errors:         %s\n", string(b))
	}
	if text := inter.ExtractText(); text != "" {
		fmt.Printf("\n--- Agent Output ---\n%s\n", text)
	}

	if inter.Status != "completed" {
		return fmt.Errorf("interaction %s finished with non-completed status %q", inter.ID, inter.Status)
	}
	return nil
}

func isInteractionActive(status string) bool {
	return status == "" || status == "queued" || status == "in_progress"
}

func shouldCancelForTokenCap(inter gemini.InteractionResponse, maxCumulative int64) bool {
	return isInteractionActive(inter.Status) &&
		maxCumulative > 0 &&
		inter.Usage != nil &&
		inter.Usage.TotalTokens > maxCumulative
}

func runInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ExitOnError)
	tail := fs.Int("tail", 30, "Maximum number of trailing outputs/steps to print (0 = all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: agent-factory inspect [--tail 30] <interaction-id>")
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}
	raw, err := client.GetInteractionRaw(context.Background(), fs.Arg(0))
	if err != nil {
		return err
	}
	printInteractionSummary(raw, *tail)
	return nil
}

func printInteractionSummary(raw map[string]any, tail int) {
	fmt.Printf("=== Interaction %v ===\n", raw["id"])
	fmt.Printf("  status:         %v\n", raw["status"])
	fmt.Printf("  environment_id: %v\n", raw["environment_id"])
	if u, ok := raw["usage"]; ok && u != nil {
		b, _ := json.Marshal(u)
		fmt.Printf("  usage:          %s\n", string(b))
	}
	if e, ok := raw["error"]; ok && e != nil {
		b, _ := json.Marshal(e)
		fmt.Printf("  error:          %s\n", string(b))
	}
	if es, ok := raw["errors"]; ok && es != nil {
		b, _ := json.Marshal(es)
		fmt.Printf("  errors:         %s\n", string(b))
	}
	for _, field := range []string{"outputs", "steps"} {
		items, ok := raw[field].([]any)
		if !ok || len(items) == 0 {
			continue
		}
		start := 0
		if tail > 0 && len(items) > tail {
			start = len(items) - tail
		}
		fmt.Printf("\n--- %s (%d total, showing %d..%d) ---\n", field, len(items), start+1, len(items))
		for i := start; i < len(items); i++ {
			b, _ := json.Marshal(items[i])
			s := string(b)
			if len(s) > 400 {
				s = s[:400] + "...[truncated]"
			}
			fmt.Printf("[%d] %s\n", i+1, s)
		}
	}
}

func runDeleteTriggers(args []string) error {
	fs := flag.NewFlagSet("delete-triggers", flag.ExitOnError)
	dir := fs.String("dir", ".agent-factory", "Path to .agent-factory directory")
	tplDirs := kvFlags{}
	fs.Var(tplDirs, "template-dir", "Override a template scheme with a local directory (name=path)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	loaded, err := config.Load(*dir, config.LoadOptions{TemplateDirs: tplDirs})
	if err != nil {
		return err
	}
	client, err := newClientFromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()

	liveTriggers, err := client.ListTriggers(ctx)
	if err != nil {
		return fmt.Errorf("list triggers: %w", err)
	}
	prefix := loaded.Factory.Metadata.Name + "/"
	deleted := 0
	for _, t := range liveTriggers {
		if !strings.HasPrefix(t.DisplayName, prefix) {
			continue
		}
		if err := client.DeleteTrigger(ctx, t.ID); err != nil {
			return fmt.Errorf("delete trigger %s (%s): %w", t.DisplayName, t.ID, err)
		}
		fmt.Printf("- deleted %s (id=%s)\n", t.DisplayName, t.ID)
		deleted++
	}
	if deleted == 0 {
		fmt.Printf("No live triggers found for factory %q.\n", loaded.Factory.Metadata.Name)
	} else {
		fmt.Printf("Deleted %d trigger(s) for factory %q.\n", deleted, loaded.Factory.Metadata.Name)
	}
	return nil
}

func runCredentials(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: agent-factory credentials <list|create|rotate|delete> [flags]")
	}
	sub := args[0]
	rest := args[1:]

	client, err := newClientFromEnv()
	if err != nil {
		return err
	}
	ctx := context.Background()

	switch sub {
	case "list":
		creds, err := client.ListCredentials(ctx)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(creds)

	case "create":
		fs := flag.NewFlagSet("credentials create", flag.ExitOnError)
		id := fs.String("id", "", "Credential ID (e.g. github-ansible-pat)")
		credType := fs.String("type", "bearer_token", "Credential type (bearer_token)")
		tokenEnv := fs.String("token-env", "GITHUB_TOKEN", "Env var holding the secret token")
		headerName := fs.String("header-name", "", "HTTP header name to inject (default: Authorization)")
		prefixVal := fs.String("prefix", "", "Header value prefix (default: Bearer; e.g. Basic or empty via --no-prefix)")
		noPrefix := fs.Bool("no-prefix", false, "Send header value with empty prefix (\"\")")
		basicUser := fs.String("basic-user", "", "If set, base64-encode <basic-user>:<token> and default prefix to Basic (e.g. x-oauth-basic for GitHub Git HTTPS)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" {
			return fmt.Errorf("--id is required")
		}
		token := strings.TrimSpace(os.Getenv(*tokenEnv))
		if token == "" {
			return fmt.Errorf("environment variable %s is empty", *tokenEnv)
		}
		var prefixPtr *string
		if *basicUser != "" {
			token = base64.StdEncoding.EncodeToString([]byte(*basicUser + ":" + token))
			p := "Basic"
			prefixPtr = &p
		}
		if *noPrefix {
			p := ""
			prefixPtr = &p
		} else if *prefixVal != "" {
			p := *prefixVal
			prefixPtr = &p
		}
		out, err := client.CreateCredential(ctx, gemini.Credential{
			ID:         *id,
			Type:       *credType,
			Token:      token,
			HeaderName: *headerName,
			Prefix:     prefixPtr,
		})
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)

	case "rotate":
		fs := flag.NewFlagSet("credentials rotate", flag.ExitOnError)
		id := fs.String("id", "", "Credential ID to rotate")
		credType := fs.String("type", "bearer_token", "Credential type")
		tokenEnv := fs.String("token-env", "GITHUB_TOKEN", "Env var holding the new secret token")
		basicUser := fs.String("basic-user", "", "If set, base64-encode <basic-user>:<token> before rotating")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" {
			return fmt.Errorf("--id is required")
		}
		token := strings.TrimSpace(os.Getenv(*tokenEnv))
		if token == "" {
			return fmt.Errorf("environment variable %s is empty", *tokenEnv)
		}
		if *basicUser != "" {
			token = base64.StdEncoding.EncodeToString([]byte(*basicUser + ":" + token))
		}
		out, err := client.RotateCredential(ctx, *id, *credType, token)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)

	case "delete":
		fs := flag.NewFlagSet("credentials delete", flag.ExitOnError)
		id := fs.String("id", "", "Credential ID to delete")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if *id == "" {
			return fmt.Errorf("--id is required")
		}
		if err := client.DeleteCredential(ctx, *id); err != nil {
			return err
		}
		fmt.Printf("Deleted credential %s\n", *id)
		return nil

	default:
		return fmt.Errorf("unknown credentials subcommand %q (expected list|create|rotate|delete)", sub)
	}
}
