package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// DefaultMaxInstructionLines follows Claude Code's guidance for CLAUDE.md size.
	DefaultMaxInstructionLines = 200
	// DefaultDuplicateThreshold flags copies with light edits while leaving merely
	// similar code (parallel formatters, sibling validators) alone.
	DefaultDuplicateThreshold = 0.85
	// DefaultDuplicateMinTokens skips one-line wrappers and accessors.
	DefaultDuplicateMinTokens = 60
	// DefaultMaxAttempts stops a failing fix loop before it burns the budget.
	DefaultMaxAttempts = 3
	// ClaudeSettingsGlob is always frozen when standards are enabled.
	ClaudeSettingsGlob = ".claude/settings*.json"
)

// DefaultInstructionFiles are the files coding agents load into every run.
var DefaultInstructionFiles = []string{"**/AGENTS.md", "**/CLAUDE.md", "**/GEMINI.md", ".claude/rules/**/*.md"}

// DefaultDuplicateExclude skips code the repository does not author.
var DefaultDuplicateExclude = []string{"**/vendor/**", "**/node_modules/**", "**/third_party/**", "**/dist/**", "**/generated/**", "**/*.pb.go", "**/*.min.js"}

// BaselineDeny is added to every automation's deny list when standards are enabled.
// Prefix rules are a backstop, not a sandbox: branch protection and token scopes must
// also prevent these actions.
var BaselineDeny = []string{
	"Bash(gh pr merge:*)",
	"Bash(gh repo delete:*)",
	"Bash(git push --force:*)",
	"Bash(git push -f:*)",
	"Read(./.env)",
	"Read(./secrets/**)",
}

var (
	// permissionRe excludes characters that would break out of a quoted, comma-separated CLI flag.
	permissionRe = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_-]*\\*?(\\([^\"'`$\\\\,\\r\\n]+\\))?$")
	// broadAllowRe matches allow rules that grant a whole shell (directly or through an interpreter) or every MCP server.
	broadAllowRe = regexp.MustCompile(`^(Bash(\((sudo|sh|bash|zsh|eval|env)?[\s:*]*\))?|mcp__\*|[A-Za-z]*\*)$`)
)

// rejectNullStandards catches a bare `standards:` key, which YAML decodes as "absent"
// and would silently leave the standards off.
func rejectNullStandards(raw []byte) error {
	var top map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &top); err != nil {
		return nil // reported by the strict decoder
	}
	if n, ok := top["standards"]; ok && n.Tag == "!!null" {
		return fmt.Errorf("standards is empty; use `standards: {}` to enable the defaults or remove the key")
	}
	return nil
}

// resolveStandards validates s and returns a copy with defaults filled in, or nil when unset.
func resolveStandards(s *StandardsConfig) (*StandardsConfig, error) {
	if s == nil {
		return nil, nil
	}
	out := *s
	steps := make([]VerifyStep, len(out.Rules))
	for i, r := range out.Rules {
		if strings.TrimSpace(r.Rule) == "" {
			return nil, fmt.Errorf("standards.rules[%d].rule is required", i)
		}
		steps[i] = VerifyStep{Name: r.Name, Run: r.Run}
	}
	if err := validateSteps("standards.rules", steps); err != nil {
		return nil, err
	}
	if out.MaxInstructionLines < 0 {
		return nil, fmt.Errorf("standards.max_instruction_lines must be > 0")
	}
	if out.MaxInstructionLines == 0 {
		out.MaxInstructionLines = DefaultMaxInstructionLines
	}
	if len(out.InstructionFiles) == 0 {
		out.InstructionFiles = append([]string(nil), DefaultInstructionFiles...)
	}
	if err := validateGlobs("standards.instruction_files", out.InstructionFiles); err != nil {
		return nil, err
	}

	for i, b := range out.Boundaries {
		field := fmt.Sprintf("standards.boundaries[%d]", i)
		if len(b.Paths) == 0 || len(b.DenyImports) == 0 {
			return nil, fmt.Errorf("%s needs paths and deny_imports", field)
		}
		if err := validateGlobs(field+".paths", b.Paths); err != nil {
			return nil, err
		}
		if err := validateGlobs(field+".deny_imports", b.DenyImports); err != nil {
			return nil, err
		}
	}
	if out.MaxAttempts < 0 {
		return nil, fmt.Errorf("standards.max_attempts must be > 0")
	}
	if out.MaxAttempts == 0 {
		out.MaxAttempts = DefaultMaxAttempts
	}

	d := DuplicatesConfig{}
	if s.Duplicates != nil {
		d = *s.Duplicates
	}
	if d.Threshold < 0 || d.Threshold > 1 {
		return nil, fmt.Errorf("standards.duplicates.threshold must be in (0, 1]")
	}
	if d.Threshold == 0 {
		d.Threshold = DefaultDuplicateThreshold
	}
	if d.MinTokens < 0 {
		return nil, fmt.Errorf("standards.duplicates.min_tokens must be > 0")
	}
	if d.MinTokens == 0 {
		d.MinTokens = DefaultDuplicateMinTokens
	}
	if err := validateGlobs("standards.duplicates.exclude", d.Exclude); err != nil {
		return nil, err
	}
	d.Exclude = append(append([]string(nil), DefaultDuplicateExclude...), d.Exclude...)
	out.Duplicates = &d
	return &out, nil
}

func validateGlobs(field string, globs []string) error {
	for i, g := range globs {
		if _, err := CompileGlob(g); err != nil {
			return fmt.Errorf("%s[%d] %q: %w", field, i, g, err)
		}
	}
	return nil
}

// MatchAny reports whether a slash-separated path matches any glob.
func MatchAny(globs []string, p string) bool {
	for _, g := range globs {
		if re, err := CompileGlob(g); err == nil && re.MatchString(p) {
			return true
		}
	}
	return false
}

// resolvePermissions merges defaults with the automation's own lists and fails closed on
// rules that are malformed, too broad, or that no bound provider could enforce.
func resolvePermissions(defaults, own *PermissionsConfig, standards *StandardsConfig, frozen []string, bound []ProviderConfig) (PermissionsConfig, error) {
	var out PermissionsConfig
	if defaults != nil {
		out.Allow = append(out.Allow, defaults.Allow...)
		out.Deny = append(out.Deny, defaults.Deny...)
	}
	if own != nil {
		if len(own.Allow) > 0 {
			out.Allow = append([]string(nil), own.Allow...)
		}
		out.Deny = appendMissing(out.Deny, own.Deny...)
	}
	enforceable := false
	for _, p := range bound {
		if caps, err := CapabilitiesFor(p.Type); err == nil && caps.SupportsToolFlags {
			enforceable = true
		}
	}
	if standards != nil {
		out.Deny = appendMissing(out.Deny, BaselineDeny...)
		if enforceable {
			// Block edits to frozen paths as they happen, not just at review. Providers
			// without per-run flags would need these in shared settings, where they
			// would also block people.
			for _, f := range frozen {
				out.Deny = appendMissing(out.Deny, "Edit(./"+strings.TrimPrefix(strings.TrimSpace(f), "./")+")")
			}
		}
	}
	for _, r := range append(append([]string(nil), out.Allow...), out.Deny...) {
		if !permissionRe.MatchString(r) {
			return out, fmt.Errorf("permissions: %q is not a valid rule (want Tool or Tool(specifier), without quotes, commas, $ or backslashes)", r)
		}
	}
	for _, r := range out.Allow {
		if broadAllowRe.MatchString(r) {
			return out, fmt.Errorf("permissions.allow: %q is too broad; name the commands, e.g. \"Bash(go test:*)\"", r)
		}
	}

	if own != nil && len(own.Allow) > 0 && !enforceable {
		return out, fmt.Errorf("permissions.allow is only enforced for %s; for other providers use .claude/settings.json or the environment's network.allowlist", ProviderTypeClaudeCodeAction)
	}
	if standards != nil && enforceable && len(out.Allow) == 0 {
		return out, fmt.Errorf("standards require permissions.allow for %s automations (set it on the automation or in defaults.permissions)", ProviderTypeClaudeCodeAction)
	}
	return out, nil
}

// claudeArgs builds the claude_args value for anthropics/claude-code-action.
func claudeArgs(model string, p PermissionsConfig) string {
	var args []string
	if model != "" {
		args = append(args, "--model "+model)
	}
	if len(p.Allow) > 0 {
		args = append(args, `--allowedTools "`+strings.Join(p.Allow, ",")+`"`)
	}
	if len(p.Deny) > 0 {
		args = append(args, `--disallowedTools "`+strings.Join(p.Deny, ",")+`"`)
	}
	return strings.Join(args, " ")
}

func appendMissing(list []string, items ...string) []string {
	out := append([]string(nil), list...)
	for _, it := range items {
		found := false
		for _, have := range out {
			found = found || have == it
		}
		if !found {
			out = append(out, it)
		}
	}
	return out
}

// RenderStandards builds the prompt section that tells an agent which standards its
// pull request is held to. Keep it short: every automation pays for it on every run.
func RenderStandards(s StandardsConfig, defaultBranch string) string {
	var b strings.Builder
	b.WriteString("\n\n---\n\n## Engineering standards\n\n")
	b.WriteString("Your pull request is checked against these.\n\n")
	b.WriteString("- **Reuse first.** Before writing a function, run `agent-factory search \"<what it does>\"` and reuse or extend a match. ")
	fmt.Fprintf(&b, "New code at least %s%% similar to other code in the repository fails review.\n", strconv.FormatFloat(s.Duplicates.Threshold*100, 'f', -1, 64))
	b.WriteString("- **Write acceptance criteria as tests before the code.** Assert expected values independently: never compute them with the code under test. ")
	b.WriteString("Use property or fuzz tests where inputs vary, and commit every input that broke the code. Do not delete, skip, or loosen a test to get a pass.\n")
	b.WriteString("- **Hide steps behind simple interfaces.** If callers must make calls in a certain order, offer one call that does it.\n")
	b.WriteString("- **Read a function's definition before calling it.** Do not guess signatures or return types.\n")
	b.WriteString("- **Fix the source, not the output.** Change what generates a file, then regenerate it.\n")
	fmt.Fprintf(&b, "- **Turn rules into checks.** Enforce a new convention with a test or lint, not prose. Agent instruction files must stay within %d lines.\n", s.MaxInstructionLines)
	b.WriteString("- **Stay within your permissions.** If a command is denied, report it; do not work around it.\n")
	fmt.Fprintf(&b, "- **Stop after %d failed attempts** at the same check. Report what fails and what you tried.\n", s.MaxAttempts)
	for _, bd := range s.Boundaries {
		fmt.Fprintf(&b, "- **Import boundary:** `%s` must not import `%s`.", strings.Join(bd.Paths, "`, `"), strings.Join(bd.DenyImports, "`, `"))
		if r := strings.TrimSpace(bd.Reason); r != "" {
			b.WriteString(" " + r)
		}
		b.WriteString("\n")
	}
	if len(s.Rules) > 0 {
		b.WriteString("\nRepository rules, each enforced by its command:\n\n")
		for _, r := range s.Rules {
			fmt.Fprintf(&b, "- `%s`: %s Check: `%s`\n", r.Name, strings.TrimSpace(r.Rule), strings.TrimSpace(r.Run))
		}
	}
	fmt.Fprintf(&b, "\nBefore opening or updating a pull request, run `agent-factory standards --base origin/%s` and fix every failure. ", defaultBranch)
	b.WriteString("If `agent-factory` is missing, install it with `go install github.com/snackpackgames/agent-factory/cmd/agent-factory@main`; if you cannot, say so in the pull request.\n")
	return b.String()
}

// lintStandards returns permission warnings that only apply when standards are enabled.
func lintStandards(lf *LoadedFactory) []string {
	if lf.Standards == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, a := range lf.Automations {
		if a.EnvironmentName == "" || seen[a.EnvironmentName] {
			continue
		}
		seen[a.EnvironmentName] = true
		net := a.Environment.Sandbox.Network
		if net == nil || len(net.Allowlist) == 0 {
			out = append(out, fmt.Sprintf("environment %q declares no network.allowlist; list the domains its automations need", a.EnvironmentName))
			continue
		}
		for _, r := range net.Allowlist {
			if strings.TrimSpace(r.Domain) == "*" {
				out = append(out, fmt.Sprintf("environment %q allows every domain (\"*\"); list the domains its automations need", a.EnvironmentName))
			}
		}
	}
	return out
}
