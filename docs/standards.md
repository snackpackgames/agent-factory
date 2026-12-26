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
| Fenced architecture | Each import boundary and its reason | A new forbidden import blocks the PR |
| The spec is tests | Write acceptance criteria as tests first | `verify` commands; a warning when source changes without tests, or tests are deleted |
| Strict permissions | Report a denied command, don't work around it | Allow and deny lists, frozen paths, network allowlists |
| No secrets | | A new credential in a known format blocks the PR |
| Capped retries | Stop after 3 failed attempts and report | The Stop hook lets go once the attempts are used |
| Lean instructions | Turn new conventions into checks, not prose | Growing an instruction file past its line budget blocks the PR |

## Set up a repository

1. Add `standards: {}` to `.agent-factory/factory.yaml`.
2. Run `agent-factory validate --strict` and fix what it reports. Expect to add `permissions.allow` to `claude-code-action` automations and to replace `domain: "*"` in environments.
3. Go through `AGENTS.md` or `CLAUDE.md`. Move each rule a command can check into `standards.rules`, then delete the prose.
4. Run `agent-factory render --all` if you check in rendered prompts, or `agent-factory plan` for Gemini Triggers. Turning standards on changes every prompt.
5. Run `agent-factory doctor`, which lists deny rules missing from `.claude/settings.json`.
6. Copy the hooks from [`examples/claude-code/.claude/settings.json`](../examples/claude-code/.claude/settings.json) so that Claude Code checks its work as it goes. See [Hooks](#hooks).
7. Give the repository one command that runs every check, such as `make check`, and use it in `verify`. Include type checking or a build, tests, fuzzing, and a security scanner for your language. The built-in secret scan does not find injection bugs.
8. Add the check to CI so that PRs from people and interactive agents are covered too. `check-pr` only looks at automation PRs.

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

## Import boundaries

Agents ignore architecture they cannot see. Declare which way dependencies point:

```yaml
standards:
  boundaries:
    - paths: [app/domain/**]
      deny_imports: ["**/infra/**", "**/web/**"]
      reason: Dependencies point inward.
```

Imports are matched as slash-separated paths, so Python's `app.infra.db` is `app/infra/db`. Relative imports are resolved first. Violations that were already there only warn, so you can declare a boundary before cleaning up.

## Hooks

A prompt asks an agent to run checks. A hook runs them regardless. `agent-factory hook` handles two Claude Code events:

- **After each edit**, it checks the edited file for duplicates, forbidden imports, secrets, and size. The agent sees the failure and fixes it on the spot.
- **When the agent tries to stop**, it checks the whole change and runs every rule. Failures send the agent back to work, up to `max_attempts` times (3 by default). After that it may stop, so a stuck agent cannot burn your budget. `check-pr` still blocks the PR.

Hooks need `agent-factory` on the `PATH`. If it is missing, Claude Code reports a hook error and carries on, so CI and `check-pr` remain the enforcement. Gemini providers do not run these hooks.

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

Standards also deny merging PRs, deleting repositories, force-pushing, and reading `.env` or `secrets/`. They freeze `.claude/settings*.json` so an agent PR cannot loosen its own permissions. For `claude-code-action`, every frozen path also becomes an `Edit` deny rule, so the edit is refused as it happens.

How this is enforced depends on the provider:

| Provider | Enforcement |
| :--- | :--- |
| `claude-code-action` | Pass the action's `claude_args` output to `anthropics/claude-code-action@v1`. `permissions.allow` is required. |
| `claude-code-schedule` | Commit the deny rules to `.claude/settings.json`. Claude Code reads that file in cloud sessions with a single repository, not in sessions with several. |
| `gemini-*` | `network.allowlist` in the environment. Tool permissions do not apply. |

Deny rules match command prefixes, so treat them as a backstop. Also protect the default branch, give tokens the narrowest scopes, and declare `permissions:` in every workflow.

## Tests you can trust

Reading every generated line does not scale, so the tests have to carry the weight.

- **Write the spec as tests.** Critical requirements, such as "a retried charge is not charged twice", belong in a test before the code exists. Put acceptance tests under `frozen_paths` if the agent must not change them.
- **Test properties, not just examples.** State what must always hold ("line items sum to the total") and let a fuzzer look for counterexamples. Commit each failing input so the bug cannot return.
- **Test the tests.** An agent may reuse the code's own helper to compute the expected value, and then both are wrong together. A mutation tester breaks the code on purpose and lists the changes no test noticed. This repository's is `make mutate`; other languages have Stryker, mutmut, or cargo-mutants.

## Working alongside an agent

These habits cannot be checked for you:

- **Commit your own work before prompting.** On a clean tree, you can discard everything the agent did without losing yours.
- **Do not hand-patch generated code.** Fix the prompt, spec, or test and regenerate. A manual patch disappears the next time.
- **Design deep interfaces.** Put multi-step sequences behind one call. Agents, like people, call steps in the wrong order or skip one.
- **Prefer typed languages**, or run a type checker in `verify`. A guessed signature then fails the build instead of production.

## Lean instruction files

Agents load `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, and `.claude/rules/` on every run. Long files cost tokens and are followed less reliably. Keep what an agent cannot discover or be blocked on; link to the rest.

The budget is 200 lines per file. Set `max_instruction_lines` lower if you can, and `instruction_files` if yours live elsewhere. A file already over budget only warns until someone makes it longer.

## Commands

| Command | Use |
| :--- | :--- |
| `agent-factory search "<description>"` | Find code to reuse |
| `agent-factory standards [--base <ref>] [--no-rules]` | Check your working tree, including uncommitted files |
| `agent-factory hook` | Run the standards from a Claude Code hook |
| `agent-factory check-pr` | Enforce everything on an agent PR |
