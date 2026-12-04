package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/snackpackgames/agent-factory/internal/config"
	"github.com/snackpackgames/agent-factory/internal/gemini"
)

// ActionType represents a single planned reconciliation action.
type ActionType string

const (
	ActionCreate    ActionType = "create"
	ActionUpdate    ActionType = "update"
	ActionUnchanged ActionType = "unchanged"
	ActionOrphan    ActionType = "orphan"
	ActionDelete    ActionType = "delete"
)

// PlanAction describes the desired vs live state for one trigger.
type PlanAction struct {
	Type        ActionType
	DisplayName string
	TriggerID   string
	Desired     *gemini.Trigger
	Live        *gemini.Trigger
	Changes     []string
}

// Plan holds all actions and preflight findings for a factory.
type Plan struct {
	FactoryName        string
	Actions            []PlanAction
	MissingCredentials []string
	// Warnings are carried over from config loading (e.g. missing objective/verify).
	Warnings []string
	// WorstCaseDailyTokens and MaxDailyTokens summarise factory-wide spend.
	WorstCaseDailyTokens int64
	MaxDailyTokens       int64
}

// HasChanges returns true if any create, update, or delete would execute.
func (p Plan) HasChanges() bool {
	for _, a := range p.Actions {
		if a.Type == ActionCreate || a.Type == ActionUpdate || a.Type == ActionDelete {
			return true
		}
	}
	return false
}

// BuildDesiredTrigger converts a resolved YAML automation into a Gemini Trigger payload.
func BuildDesiredTrigger(a config.ResolvedAutomation) gemini.Trigger {
	status := "active"
	if !a.Enabled {
		status = "paused"
	}
	return gemini.Trigger{
		DisplayName:             a.DisplayName,
		Schedule:                a.Schedule,
		TimeZone:                a.TimeZone,
		Status:                  status,
		MaxConsecutiveFailures:  a.MaxConsecutiveFailures,
		ExecutionTimeoutSeconds: a.ExecutionTimeoutSeconds,
		Interaction: gemini.InteractionRequest{
			Agent: a.Agent,
			AgentConfig: gemini.AgentConfig{
				Type:           "antigravity",
				Model:          a.Model,
				MaxTotalTokens: strconv.FormatInt(a.MaxTotalTokens, 10),
			},
			Input: gemini.InputParts{
				{
					Type: "text",
					Text: a.RenderedPrompt,
				},
			},
			Environment: gemini.EnvironmentSpec{
				Type:    a.Environment.Sandbox.Type,
				Sources: a.Environment.Sandbox.Sources,
				Env:     gemini.EnvMap(a.Environment.Sandbox.Env),
				Network: a.Environment.Sandbox.Network,
			},
		},
	}
}

// ComputePlan diffs the desired YAML factory against live Gemini Triggers and Credentials.
// Only live triggers whose display_name begins with "<factory.name>/" are owned by this factory.
func ComputePlan(
	loaded *config.LoadedFactory,
	liveTriggers []gemini.Trigger,
	liveCreds []gemini.Credential,
	prune bool,
) Plan {
	plan := Plan{
		FactoryName:          loaded.Factory.Metadata.Name,
		Warnings:             loaded.Warnings,
		WorstCaseDailyTokens: loaded.WorstCaseDailyTokens,
		MaxDailyTokens:       loaded.Factory.Guardrails.MaxDailyTokens,
	}

	credSet := make(map[string]bool, len(liveCreds))
	for _, c := range liveCreds {
		credSet[c.ID] = true
	}
	for _, req := range loaded.Factory.Credentials {
		if !credSet[req.ID] {
			plan.MissingCredentials = append(plan.MissingCredentials, req.ID)
		}
	}
	sort.Strings(plan.MissingCredentials)

	prefix := loaded.Factory.Metadata.Name + "/"
	liveByName := make(map[string]gemini.Trigger)
	for _, lt := range liveTriggers {
		if strings.HasPrefix(lt.DisplayName, prefix) {
			liveByName[lt.DisplayName] = lt
		}
	}

	seen := make(map[string]bool)
	for _, auto := range loaded.Automations {
		desired := BuildDesiredTrigger(auto)
		seen[desired.DisplayName] = true

		live, exists := liveByName[desired.DisplayName]
		if !exists {
			d := desired
			plan.Actions = append(plan.Actions, PlanAction{
				Type:        ActionCreate,
				DisplayName: desired.DisplayName,
				Desired:     &d,
				Changes: []string{
					fmt.Sprintf("schedule=%q (%s)", desired.Schedule, desired.TimeZone),
					fmt.Sprintf("model=%s max_total_tokens=%s", desired.Interaction.AgentConfig.Model, desired.Interaction.AgentConfig.MaxTotalTokens),
					fmt.Sprintf("status=%s", desired.Status),
				},
			})
			continue
		}

		changes := diffTriggers(desired, live)
		d := desired
		l := live
		if len(changes) == 0 {
			plan.Actions = append(plan.Actions, PlanAction{
				Type:        ActionUnchanged,
				DisplayName: desired.DisplayName,
				TriggerID:   live.ID,
				Desired:     &d,
				Live:        &l,
			})
		} else {
			plan.Actions = append(plan.Actions, PlanAction{
				Type:        ActionUpdate,
				DisplayName: desired.DisplayName,
				TriggerID:   live.ID,
				Desired:     &d,
				Live:        &l,
				Changes:     changes,
			})
		}
	}

	var orphanNames []string
	for name := range liveByName {
		if !seen[name] {
			orphanNames = append(orphanNames, name)
		}
	}
	sort.Strings(orphanNames)

	for _, name := range orphanNames {
		live := liveByName[name]
		l := live
		actType := ActionOrphan
		changes := []string{"not declared in .agent-factory/automations/ (pass --prune to delete)"}
		if prune {
			actType = ActionDelete
			changes = []string{"removed from .agent-factory/automations/ (--prune enabled)"}
		}
		plan.Actions = append(plan.Actions, PlanAction{
			Type:        actType,
			DisplayName: name,
			TriggerID:   live.ID,
			Live:        &l,
			Changes:     changes,
		})
	}

	return plan
}

func diffTriggers(desired, live gemini.Trigger) []string {
	var changes []string
	if desired.Schedule != live.Schedule {
		changes = append(changes, fmt.Sprintf("schedule: %q -> %q", live.Schedule, desired.Schedule))
	}
	if desired.TimeZone != live.TimeZone {
		changes = append(changes, fmt.Sprintf("time_zone: %q -> %q", live.TimeZone, desired.TimeZone))
	}
	liveStatus := live.Status
	if liveStatus == "" {
		liveStatus = "active"
	}
	if desired.Status != liveStatus {
		changes = append(changes, fmt.Sprintf("status: %s -> %s", liveStatus, desired.Status))
	}
	if desired.MaxConsecutiveFailures != live.MaxConsecutiveFailures {
		changes = append(changes, fmt.Sprintf("max_consecutive_failures: %d -> %d", live.MaxConsecutiveFailures, desired.MaxConsecutiveFailures))
	}
	if desired.ExecutionTimeoutSeconds != live.ExecutionTimeoutSeconds {
		changes = append(changes, fmt.Sprintf("execution_timeout_seconds: %d -> %d", live.ExecutionTimeoutSeconds, desired.ExecutionTimeoutSeconds))
	}
	if desired.Interaction.Agent != live.Interaction.Agent {
		changes = append(changes, fmt.Sprintf("agent: %q -> %q", live.Interaction.Agent, desired.Interaction.Agent))
	}
	if desired.Interaction.AgentConfig != live.Interaction.AgentConfig {
		changes = append(changes, fmt.Sprintf(
			"agent_config: model=%s/tokens=%s -> model=%s/tokens=%s",
			live.Interaction.AgentConfig.Model, live.Interaction.AgentConfig.MaxTotalTokens,
			desired.Interaction.AgentConfig.Model, desired.Interaction.AgentConfig.MaxTotalTokens,
		))
	}

	desiredPrompt := firstPromptText(desired.Interaction.Input)
	livePrompt := firstPromptText(live.Interaction.Input)
	if desiredPrompt != livePrompt {
		changes = append(changes, fmt.Sprintf("prompt: sha256:%s -> sha256:%s", shortSHA(livePrompt), shortSHA(desiredPrompt)))
	}

	if canonicalJSON(desired.Interaction.Environment) != canonicalJSON(live.Interaction.Environment) {
		changes = append(changes, "environment: sandbox config changed")
	}

	return changes
}

func firstPromptText(parts []gemini.InputPart) string {
	for _, p := range parts {
		if p.Type == "text" {
			return p.Text
		}
	}
	return ""
}

func shortSHA(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:8]
}

func canonicalJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func isStatusOnlyChange(changes []string) bool {
	return len(changes) == 1 && strings.HasPrefix(changes[0], "status:")
}

// TriggerAPI abstracts the Gemini client methods needed by Apply for easy testing.
type TriggerAPI interface {
	CreateTrigger(ctx context.Context, t gemini.Trigger) (gemini.Trigger, error)
	UpdateTrigger(ctx context.Context, id string, patch map[string]any) (gemini.Trigger, error)
	DeleteTrigger(ctx context.Context, id string) error
}

// Apply executes all mutating actions in a Plan.
func Apply(ctx context.Context, api TriggerAPI, plan Plan) ([]string, error) {
	if len(plan.MissingCredentials) > 0 {
		return nil, fmt.Errorf(
			"missing required Gemini credentials: %s (provision them with `agent-factory credentials create --id <id>` first)",
			strings.Join(plan.MissingCredentials, ", "),
		)
	}

	var logLines []string
	for _, act := range plan.Actions {
		switch act.Type {
		case ActionCreate:
			// CreateTrigger always starts in active status; if desired is paused, pause immediately after create.
			req := *act.Desired
			wantPaused := req.Status == "paused"
			req.Status = ""
			created, err := api.CreateTrigger(ctx, req)
			if err != nil {
				return logLines, fmt.Errorf("create trigger %s: %w", act.DisplayName, err)
			}
			if wantPaused && created.ID != "" {
				if _, err := api.UpdateTrigger(ctx, created.ID, map[string]any{"status": "paused"}); err != nil {
					return logLines, fmt.Errorf("pause newly created trigger %s (%s): %w", act.DisplayName, created.ID, err)
				}
				logLines = append(logLines, fmt.Sprintf("+ created %s (id=%s, paused)", act.DisplayName, created.ID))
			} else {
				logLines = append(logLines, fmt.Sprintf("+ created %s (id=%s, active)", act.DisplayName, created.ID))
			}

		case ActionUpdate:
			if isStatusOnlyChange(act.Changes) {
				if _, err := api.UpdateTrigger(ctx, act.TriggerID, map[string]any{"status": act.Desired.Status}); err != nil {
					return logLines, fmt.Errorf("update trigger status %s (%s): %w", act.DisplayName, act.TriggerID, err)
				}
				logLines = append(logLines, fmt.Sprintf("~ updated %s (id=%s, status=%s)", act.DisplayName, act.TriggerID, act.Desired.Status))
				continue
			}

			// Gemini Triggers PATCH only supports mutable metadata (display_name, status).
			// Changes to schedule, model, prompt, timeout, or sandbox require replace (delete + create).
			if err := api.DeleteTrigger(ctx, act.TriggerID); err != nil {
				return logLines, fmt.Errorf("replace trigger %s (delete %s): %w", act.DisplayName, act.TriggerID, err)
			}
			req := *act.Desired
			wantPaused := req.Status == "paused"
			req.Status = ""
			created, err := api.CreateTrigger(ctx, req)
			if err != nil {
				return logLines, fmt.Errorf("replace trigger %s (recreate): %w", act.DisplayName, err)
			}
			if wantPaused && created.ID != "" {
				if _, err := api.UpdateTrigger(ctx, created.ID, map[string]any{"status": "paused"}); err != nil {
					return logLines, fmt.Errorf("pause replaced trigger %s (%s): %w", act.DisplayName, created.ID, err)
				}
				logLines = append(logLines, fmt.Sprintf("~ replaced %s (old=%s, new=%s, paused)", act.DisplayName, act.TriggerID, created.ID))
			} else {
				logLines = append(logLines, fmt.Sprintf("~ replaced %s (old=%s, new=%s, active)", act.DisplayName, act.TriggerID, created.ID))
			}

		case ActionDelete:
			if err := api.DeleteTrigger(ctx, act.TriggerID); err != nil {
				return logLines, fmt.Errorf("delete trigger %s (%s): %w", act.DisplayName, act.TriggerID, err)
			}
			logLines = append(logLines, fmt.Sprintf("- deleted %s (id=%s)", act.DisplayName, act.TriggerID))

		case ActionUnchanged:
			logLines = append(logLines, fmt.Sprintf("= unchanged %s (id=%s)", act.DisplayName, act.TriggerID))

		case ActionOrphan:
			logLines = append(logLines, fmt.Sprintf("! orphan %s (id=%s) — skipped (use --prune to delete)", act.DisplayName, act.TriggerID))
		}
	}
	return logLines, nil
}

// FormatPlanText formats a human-friendly terminal diff.
func FormatPlanText(plan Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Agent Factory Plan: %s\n", plan.FactoryName)
	fmt.Fprintf(&b, "%s\n", strings.Repeat("=", 40))

	if len(plan.MissingCredentials) > 0 {
		fmt.Fprintf(&b, "\n[!] Missing Gemini credentials (create before apply):\n")
		for _, id := range plan.MissingCredentials {
			fmt.Fprintf(&b, "    - %s  ->  agent-factory credentials create --id %s\n", id, id)
		}
	}

	counts := map[ActionType]int{}
	b.WriteString("\n")
	for _, act := range plan.Actions {
		counts[act.Type]++
		symbol := "="
		switch act.Type {
		case ActionCreate:
			symbol = "+"
		case ActionUpdate:
			symbol = "~"
		case ActionDelete:
			symbol = "-"
		case ActionOrphan:
			symbol = "!"
		}
		idNote := ""
		if act.TriggerID != "" {
			idNote = fmt.Sprintf(" [%s]", act.TriggerID)
		}
		fmt.Fprintf(&b, "%s %-9s %s%s\n", symbol, act.Type, act.DisplayName, idNote)
		for _, ch := range act.Changes {
			fmt.Fprintf(&b, "    %s\n", ch)
		}
	}

	fmt.Fprintf(&b, "\nPlan: %d to create, %d to update, %d to delete, %d unchanged, %d orphan.\n",
		counts[ActionCreate], counts[ActionUpdate], counts[ActionDelete], counts[ActionUnchanged], counts[ActionOrphan])
	fmt.Fprintf(&b, "Worst-case spend: %s\n", spendLine(plan))
	if len(plan.Warnings) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, w := range plan.Warnings {
			fmt.Fprintf(&b, "  - %s\n", w)
		}
	}
	return b.String()
}

// FormatPlanMarkdown formats a clean PR comment summary.
func FormatPlanMarkdown(plan Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### Agent Factory Plan (`%s`)\n\n", plan.FactoryName)

	if len(plan.MissingCredentials) > 0 {
		b.WriteString("> [!WARNING]\n> Missing Gemini credentials (must be provisioned before `apply`):\n")
		for _, id := range plan.MissingCredentials {
			fmt.Fprintf(&b, "> - `%s` (`agent-factory credentials create --id %s`)\n", id, id)
		}
		b.WriteString("\n")
	}

	b.WriteString("| Action | Trigger | Details |\n")
	b.WriteString("| :--- | :--- | :--- |\n")
	counts := map[ActionType]int{}
	for _, act := range plan.Actions {
		counts[act.Type]++
		badge := "`unchanged`"
		switch act.Type {
		case ActionCreate:
			badge = "`+ create`"
		case ActionUpdate:
			badge = "`~ update`"
		case ActionDelete:
			badge = "`- delete`"
		case ActionOrphan:
			badge = "`! orphan`"
		}
		details := "No changes"
		if len(act.Changes) > 0 {
			details = strings.Join(act.Changes, "<br>")
		}
		fmt.Fprintf(&b, "| %s | `%s` | %s |\n", badge, act.DisplayName, details)
	}

	fmt.Fprintf(&b, "\n**Summary:** %d to create, %d to update, %d to delete, %d unchanged, %d orphan.\n",
		counts[ActionCreate], counts[ActionUpdate], counts[ActionDelete], counts[ActionUnchanged], counts[ActionOrphan])
	fmt.Fprintf(&b, "\n**Worst-case spend:** %s\n", spendLine(plan))
	if len(plan.Warnings) > 0 {
		fmt.Fprintf(&b, "\n<details><summary>%d warning(s)</summary>\n\n", len(plan.Warnings))
		for _, w := range plan.Warnings {
			fmt.Fprintf(&b, "- %s\n", w)
		}
		b.WriteString("\n</details>\n")
	}
	return b.String()
}

func spendLine(plan Plan) string {
	line := fmt.Sprintf("%d tokens/day (runs/day x max_total_tokens over enabled automations, on a day every schedule fires)", plan.WorstCaseDailyTokens)
	if plan.MaxDailyTokens > 0 {
		line += fmt.Sprintf(", cap %d", plan.MaxDailyTokens)
	}
	return line
}
