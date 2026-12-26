# Engineering standards

Agents write code faster than people can review it, so quality has to come from checks an agent cannot argue with. Turn the standards on with one line in `factory.yaml`:

```yaml
standards: {}
```

Every automation's prompt then states the standards, and `check-pr` enforces them on every agent PR, reading its settings from the base branch. Agents need no extra instructions.

| Principle | What an agent is told | What enforces it |
| :--- | :--- | :--- |
| Rules are tests | Each rule, with its command | `check-pr` re-runs the command; failure blocks the PR |
| No duplicate code | Search before writing | New code too similar to existing code blocks the PR |
| Behavior is tested | Add a test that fails without the change | Warning when source changes without tests, or tests are deleted |
| Strict permissions | Report a denied command, don't work around it | Allow and deny lists, frozen settings, network allowlists |
| Lean instructions | Turn new conventions into checks, not prose | Growing an instruction file past its line budget blocks the PR |

## Set up a repository

1. Add `standards: {}` to `.agent-factory/factory.yaml`.
2. Run `agent-factory validate --strict` and fix what it reports. Expect to add `permissions.allow` to `claude-code-action` automations and to replace `domain: "*"` in environments.
3. Go through `AGENTS.md` or `CLAUDE.md`. Move each rule a command can check into `standards.rules`, then delete the prose.
4. Run `agent-factory render --all` if you check in rendered prompts, or `agent-factory plan` for Gemini Triggers. Turning standards on changes every prompt.
5. Run `agent-factory doctor`, which lists deny rules missing from `.claude/settings.json`.
6. Add the check to CI so that PRs from people and interactive agents are covered too. `check-pr` only looks at automation PRs.

```yaml
# .github/workflows/ci.yml
standards:
  if: github.event_name == 'pull_request'
  runs-on: ubuntu-latest
  steps:
    - uses: actions/checkout@v4
      with:
        fetch-depth: 0
    - uses: snackpackgames/agent-factory@main
      with:
        command: standards
```

## Rules as tests

An instruction can be ignored; a failing command cannot. A rule therefore needs a `run` command, and validation rejects one without it.

```yaml
standards:
  rules:
    - name: no-direct-sql
      rule: Database access goes through internal/store.
      run: "! grep -rn 'database/sql' --include='*.go' . | grep -v '^./internal/store/'"
```

Prefer a real test when a rule needs more than a search. This repository keeps its own in [`internal/repolint`](../internal/repolint/repolint_test.go).

Scripts that a rule calls should be under `guardrails.frozen_paths`. Otherwise a PR can edit the script that judges it. Use `hidden_verify` for checks the agent should not see.

## Duplicate protection

`agent-factory` builds a vector index of the repository's functions and classes. It runs locally, with no model, service, or API key.

```bash
agent-factory search "convert a glob to a regexp"   # before writing: does this exist?
agent-factory standards                             # before the PR: did I copy something?
```

`search` caches its index in `.agent-factory/.cache/`, which ignores itself in git. The checks rebuild the index each time, so a PR cannot tamper with it.

Only new declarations are compared. Moves, renames, and edits in place pass, and test files are skipped. To tune it:

```yaml
standards:
  duplicates:
    threshold: 0.85            # similarity from 0 to 1 that fails
    min_tokens: 60             # ignore anything smaller
    exclude: [migrations/**]   # added to vendored and generated code
```

The vectors capture names and code structure, not meaning. Copies with light edits are caught. The same behavior written independently usually is not, so `search` and review still matter.

## Strict permissions

```yaml
# automations/pr-triage.yaml, or defaults.permissions in factory.yaml
permissions:
  allow: [Read, Grep, Glob, "Bash(gh pr view:*)", "Bash(gh pr comment:*)"]
  deny: [WebFetch]
```

An automation's `allow` replaces the default list. `deny` lists are combined, and deny always wins. `Bash`, `Bash(*)`, and `mcp__*` are rejected as too broad.

Standards also deny merging PRs, deleting repositories, force-pushing, and reading `.env` or `secrets/`. They freeze `.claude/settings*.json` so an agent PR cannot loosen its own permissions.

How this is enforced depends on the provider:

| Provider | Enforcement |
| :--- | :--- |
| `claude-code-action` | Pass the action's `claude_args` output to `anthropics/claude-code-action@v1`. `permissions.allow` is required. |
| `claude-code-schedule` | Commit the deny rules to `.claude/settings.json`. Claude Code reads that file in cloud sessions with a single repository, not in sessions with several. |
| `gemini-*` | `network.allowlist` in the environment. Tool permissions do not apply. |

Deny rules match command prefixes, so treat them as a backstop. Also protect the default branch, give tokens the narrowest scopes, and declare `permissions:` in every workflow.

## Lean instruction files

Agents load `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, and `.claude/rules/` on every run. Long files cost tokens and are followed less reliably. Keep what an agent cannot discover or be blocked on; link to the rest.

The budget is 200 lines per file. Set `max_instruction_lines` lower if you can, and `instruction_files` if yours live elsewhere. A file already over budget only warns until someone makes it longer.

## Commands

| Command | Use |
| :--- | :--- |
| `agent-factory search "<description>"` | Find code to reuse |
| `agent-factory standards [--base <ref>] [--no-rules]` | Check your working tree, including uncommitted files |
| `agent-factory check-pr` | Enforce everything on an agent PR |
