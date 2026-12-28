# agent-factory

**Declarative YAML-as-code infrastructure (`validate` / `render` / `plan` / `apply` / `exec` / `check-pr`) and reusable GitHub Action for autonomous coding agents across Claude Code and Gemini.**

Declare your scheduled routines, named providers, prompt templates, run contracts, and PR guardrails in `.agent-factory/*.yaml`, run each job on the provider that fits it best—Claude Code Cloud (`/schedule`), Claude Code in GitHub Actions (`anthropics/claude-code-action@v1`), Gemini Triggers, or Gemini Interactions—and verify every agent PR against guardrails read from the base branch.

---

## Why `agent-factory`?

- **YAML in Git is the single source of truth** — define prompts, schedules, models, and guardrails once instead of drifting across dashboards and workflow files.
- **Multi-provider by design** — declare named providers under `providers:` in `factory.yaml` and route each automation to one provider or fan out across multiple providers (including hybrid Claude Code + Gemini factories).
- **Provider-agnostic run contracts & PR checks** — every automation can declare an `objective`, `verify` commands, and required `output.artifacts`. `agent-factory check-pr` enforces `frozen_paths`, result blocks, and re-runs `verify`/`hidden_verify` from the base branch on PRs opened by *any* provider.
- **Engineering standards by default** — one line (`standards: {}`) holds every agent to rules written as tests, local duplicate detection, strict permissions, and lean instruction files. See [`docs/standards.md`](docs/standards.md).
- **Reusable prompt templates** — prompts can be inline Markdown, local files, or shared remote/local templates (`home://prompts/...`) with `{{VAR}}` substitution.
- **Stateless Gemini reconciliation & safety caps** — for Gemini API providers, live triggers match deterministically by `<factory>/<automation>`, secrets stay write-only in Gemini Credentials (never in Git), and `validate` fails closed if cost/timeout guardrails are missing.
- **Drop-in GitHub Action** — `uses: snackpackgames/agent-factory@main` validates configs, renders prompts/models for `anthropics/claude-code-action@v1`, posts Markdown `plan` diffs on PRs, reconciles Gemini triggers on merge, and runs `check-pr` on agent PRs.

---

## Supported Providers

| Provider `type` | Where it runs | What `agent-factory` does | Required provider/factory config |
| :--- | :--- | :--- | :--- |
| `claude-code-schedule` | Anthropic Claude Code Cloud (`/schedule`) | `validate`, `render` (compiled prompt + `/schedule` bootstrap + `--check`), `status`, `doctor`, `check-pr` | `type` only (optional `model`, `render_dir`; no `environments/` or Gemini budget caps required) |
| `claude-code-action` | GitHub Actions (`anthropics/claude-code-action@v1`) | `validate`, `render` (CLI / Action outputs: `prompt`, `model`, `enabled`), `status`, `doctor`, `check-pr` | `type`, optional `model` (no `environments/` or Gemini budget caps required) |
| `gemini-triggers` | Google Gemini API Scheduled Triggers | `validate`, `plan`, `apply`, `run`, `status`, `delete-triggers`, `check-pr` | `type`, `agent`, `environments/*.yaml`, token/timeout/failure guardrails |
| `gemini-interactions` | Google Gemini Interactions API (background + poll) | `validate`, `exec`, `env warm`, `inspect`, `doctor`, `check-pr` | `type`, `agent`, `environments/*.yaml`, token/timeout/failure guardrails |

---

## Examples

| Example | Providers | Highlights |
| :--- | :--- | :--- |
| [`examples/claude-code/`](examples/claude-code/.agent-factory/) | `claude-code-schedule`, `claude-code-action` | Minimal Claude-only factory (no `environments/` or Gemini secrets), passes `validate --strict` |
| [`examples/basic/`](examples/basic/.agent-factory/) | `gemini-triggers`, `gemini-interactions` | Gemini Triggers + Interactions fan-out, remote sandbox, egress credentials, run contract |
| [`examples/hybrid/`](examples/hybrid/.agent-factory/) | All 4 provider types | Runs issue pickup & PR triage on Claude Code Cloud/Actions and sweeps/deep-fixit on Gemini API in one factory |
| [`examples/advanced/`](examples/advanced/.agent-factory/) | Multi-account Gemini Triggers + Interactions | Reusable `templates:` + `vars:`, persistent warm sandbox (`persist`, `bootstrap`, `max_cumulative_tokens`), multi-account `api_key_env`/`base_url`, and `branch_root: ""` |
| [`examples/game/`](examples/game/) | `claude-code-schedule` | Playtest evidence, bounded `fixup` from the `check-pr` JSON report, and task-based guide routing |
| [`examples/workflows/`](examples/workflows/) | GitHub Actions | Drop-in workflows for Claude Code Action, `/schedule` prompt sync, Gemini GitOps, and `check-pr` |

---

## Directory Layout (Per Repo)

```text
.agent-factory/
├── factory.yaml                 # Factory name, named providers, defaults, template registries, guardrails
├── environments/                # Gemini remote sandbox specs (optional for Claude-only factories)
│   └── default.yaml
└── automations/
    └── issue-pickup.yaml        # Schedule, provider(s), enabled flag, prompt, objective, verify, output
```

JSON Schemas for editor autocomplete live in [`schemas/`](schemas/):
- [`schemas/factory.schema.json`](schemas/factory.schema.json)
- [`schemas/environment.schema.json`](schemas/environment.schema.json)
- [`schemas/automation.schema.json`](schemas/automation.schema.json)
- [`schemas/playtest-report.schema.json`](schemas/playtest-report.schema.json) (written by your playtest recorder)

---

## Installation

```bash
go install github.com/snackpackgames/agent-factory/cmd/agent-factory@latest
```

Or build from source:

```bash
git clone https://github.com/snackpackgames/agent-factory.git
cd agent-factory
go build -o agent-factory ./cmd/agent-factory
```

---

## Quickstart

### Path A: Claude Code (`claude-code-schedule` & `claude-code-action`)

No Gemini API key or `environments/` directory is needed. See [`examples/claude-code/`](examples/claude-code/.agent-factory/).

```bash
# Offline schema, template, and run-contract validation
agent-factory validate --dir .agent-factory --strict

# Render compiled prompts (with run contracts) to check into main for Claude Code /schedule
# (writes to provider.render_dir, defaulting to .agent-factory/rendered)
agent-factory render --dir .agent-factory --provider claude-schedule --all

# Fail closed in CI if checked-in rendered prompts are missing or out of date
agent-factory render --dir .agent-factory --provider claude-schedule --all --check

# Inspect configured Claude automations and verify offline readiness (contracts, guardrails, rendered prompts)
agent-factory status --dir .agent-factory
agent-factory doctor --dir .agent-factory --provider claude-schedule --out-dir .agent-factory/rendered

# Print the one-line bootstrap prompt to paste into Claude Code /schedule
agent-factory render --dir .agent-factory --format bootstrap issue-pickup

# Render machine-readable JSON (prompt, model, enabled) for CI / claude-code-action
agent-factory render --dir .agent-factory --format json pr-triage
```

### Path B: Gemini API (`gemini-triggers` & `gemini-interactions`)

See [`examples/basic/`](examples/basic/.agent-factory/).

1. Store a write-only GitHub PAT in Gemini Credentials (fine-grained PAT scoped to `Contents`, `Issues`, `Pull requests` R/W):

```bash
export GEMINI_API_KEY="your-ai-studio-api-key"
export GITHUB_TOKEN="github_pat_..."

agent-factory credentials create --id github-my-project-pat

# Rotate later without touching any YAML or trigger:
agent-factory credentials rotate --id github-my-project-pat
```

2. Validate, plan, reconcile, and run:

```bash
# Offline schema, budget-cap, and template check
agent-factory validate --dir .agent-factory

# Preview exact create/update/pause/orphan diff against Gemini Triggers
agent-factory plan --dir .agent-factory

# Reconcile live triggers to match Git (pass --prune to delete removed triggers)
agent-factory apply --dir .agent-factory

# Fire a live trigger immediately or execute directly via Gemini Interactions
agent-factory run nightly-triage --dir .agent-factory
agent-factory exec backlog-fixit --dir .agent-factory
agent-factory status --dir .agent-factory
```

### Path C: Hybrid Factory (Claude Code + Gemini API Together)

Declare both ecosystems under `providers:` in one `factory.yaml` (see [`examples/hybrid/`](examples/hybrid/.agent-factory/)):

```yaml
# .agent-factory/factory.yaml
providers:
  claude-schedule:
    type: claude-code-schedule
  claude-action:
    type: claude-code-action
    model: claude-sonnet-4-6
  gemini-triggers:
    type: gemini-triggers
    agent: antigravity-preview-09-2026
    model: gemini-3.5-flash-lite
  gemini-interactions:
    type: gemini-interactions
    agent: antigravity-preview-09-2026
    model: gemini-3.8-flash
    # api_key_env: GEMINI_ALT_API_KEY   # optional per-provider env var override
    # base_url: https://...             # optional per-provider API base URL override

defaults:
  provider: gemini-triggers             # or providers: [gemini-triggers, gemini-interactions]
```

Bind each automation to a single `provider:` or fan out across `providers: [...]`:

```yaml
# automations/issue-pickup.yaml
provider: claude-schedule               # rendered via `render`, verified by `check-pr`

# automations/deep-fixit.yaml
provider: gemini-interactions           # executed via `exec` (up to 3600s timeout)

# automations/backlog-fixit.yaml
providers: [gemini-triggers, gemini-interactions]
```

CLI commands route automatically (`plan`/`apply`/`run`/`status`/`delete-triggers` act on `gemini-triggers` providers and skip non-trigger bindings; `exec` targets `gemini-interactions`; `render` compiles prompts for Claude Code or inspection), and accept `--provider <name>` to filter or select a specific provider. Legacy singular `provider:` remains backwards-compatible in `agent-factory/v1` as an implicit `default` provider.

Override a remote template registry with a local directory while developing templates:

```bash
agent-factory validate --dir .agent-factory --template-dir home=../home/templates/antigravity-triggers
```

---

## GitHub Actions GitOps

Drop-in workflows live in [`examples/workflows/`](examples/workflows/):

- **Claude Code Action** ([`claude-code-action.yml`](examples/workflows/claude-code-action.yml)): uses `command: render` to compile the prompt, model, and `enabled` flag, then passes them directly into `anthropics/claude-code-action@v1`:

  ```yaml
  - id: af
    uses: snackpackgames/agent-factory@main
    with:
      command: render
      automation: pr-triage
      provider: claude-action
  - if: steps.af.outputs.enabled == 'true'
    uses: anthropics/claude-code-action@v1
    with:
      claude_code_oauth_token: ${{ secrets.CLAUDE_CODE_OAUTH_TOKEN }}
      prompt: ${{ steps.af.outputs.prompt }}
      claude_args: ${{ steps.af.outputs.claude_args }}   # model + tool permissions
  ```

- **Claude `/schedule` Prompt Sync** ([`claude-schedule-sync.yml`](examples/workflows/claude-schedule-sync.yml)): validates `.agent-factory/` strictly on PRs and verifies checked-in rendered prompts under `.agent-factory/rendered/` match the compiled output.
- **Gemini Triggers GitOps** ([`agent-factory.yml`](examples/workflows/agent-factory.yml)): posts Markdown `plan` diffs on PRs, runs `apply` on merge to `main`, and supports manual dispatch (`validate`, `plan`, `apply`, `status`, `run`).
- **Agent PR Guardrails** ([`agent-pr-check.yml`](examples/workflows/agent-pr-check.yml)): provider-agnostic—runs `check-pr` on `af/*` PRs opened by Claude Code or Gemini and comments the verdict on the PR.

---

## Run Contracts & Agent PR Checks

Agents can produce plausible-looking work that misses a constraint, so agent PRs need checks they can't argue with. Contracts are opt-in per automation and work identically across Claude Code and Gemini providers.

### Declaring what "done" means

```yaml
# automations/backlog-fixit.yaml
objective:
  goal: Resolve one `agent-fixit` issue with the smallest change that fixes it.
  done_when:
    - The issue's reproduction steps no longer reproduce the problem.
    - A regression test that fails before the fix and passes after it is included.
  out_of_scope:
    - Dependency upgrades.
verify:                      # must exit 0 before the agent opens a PR; re-run by check-pr
  - name: test
    run: go test ./...
output:
  artifacts: [issue_url]     # reported by the agent; check-pr only checks they are present
```

When an automation declares `objective`, `verify`, or `output`, `validate` and `render` append a **run contract** to its prompt containing:
- the goal and done criteria;
- the commands to run before opening a PR;
- the branch prefix (`af/<automation>/`) and frozen paths;
- a JSON **result block** that the PR description must end with:

```
<!-- agent-factory:result
{"automation": "my-project/backlog-fixit", "prompt_sha256": "…", "model": "…",
 "done_when": [{"criterion": "…", "met": true, "evidence": "…"}],
 "verify": [{"name": "test", "exit_code": 0}],
 "artifacts": {"issue_url": "…"}}
-->
```

The block records which automation, prompt version, and model produced the PR. Automations that don't declare these fields keep their prompts unchanged, so upgrading doesn't cause `apply` to replace live triggers.

In `agent-factory/v1`, a missing `objective` or `verify` is a **warning**. `validate --strict` (or the Action's `strict: "true"`) treats warnings as errors, and v2 will require both fields.

### Factory guardrails

```yaml
# factory.yaml
guardrails:
  branch_root: af/
  frozen_paths: [.agent-factory/**, .github/workflows/**, verify/**]   # default: the first two
  hidden_verify:                    # re-run on every agent PR, left out of the prompt
    - name: smoke
      run: ./verify/smoke.sh
  max_daily_tokens: 2000000         # validate fails if worst-case Gemini daily spend exceeds this
```

If the repo has its own branch conventions (e.g. `feature/` or `fix/`), set `branch_root: ""`. The contract then defers to repo conventions, and `check-pr` identifies agent PRs by their result block alone. Drop the example workflow's `startsWith(github.head_ref, 'af/')` filter in that case.

`validate` and `plan` also report:
- the **worst-case daily token spend** across enabled Gemini automations;
- a warning when two enabled automations share a **persistent** sandbox environment.

### Evidence that a change works

`output.artifacts` are links the agent reports. `output.evidence` is checked: `check-pr` deletes the report, regenerates it by running your `verify` step, and tests it against assertions from the base branch.

```yaml
verify:
  - name: playtest
    run: ./verify/playtest.sh           # your recorder; keep it under frozen_paths
output:
  evidence:
    - name: core-loop
      type: playtest_report             # schemas/playtest-report.schema.json
      verify: playtest                  # the step above that writes the report
      path: .playtest/core-loop.json    # deleted before each check; add it to .gitignore
      assertions:
        - { op: equals, path: player.jumps, value: 1 }
        - { op: delta, path: player.x, comparison: gt, value: 1 }
        - { op: event_occurred, event: level_complete }
```

An assertion that is false **fails** the PR. One the report has no data for makes the verdict `needs_review`, because the claim is unproven rather than wrong. See [`examples/game/`](examples/game/).

> The report comes from the PR's own game code, which could misreport its state. Evidence catches broken or unfinished work; it does not replace review of code you don't trust.

### `agent-factory check-pr`

```bash
agent-factory check-pr --base origin/main --branch af/backlog-fixit/issue-7 --body-file pr.md
```

`check-pr` loads `.agent-factory/` from the **base** ref in a temporary git worktree, so a PR that edits its own `verify` commands or guardrails is still judged by the base branch's version. It fails when the PR:
- touches a frozen path;
- has a missing or invalid result block, when the automation declares a contract;
- has a `done_when` criterion that is unreported or not met;
- is missing a required artifact;
- has a `verify` or `hidden_verify` command that exits non-zero, including ones the agent self-reported as failing;
- has declared evidence that is missing, invalid, or contradicts an assertion.

#### Checking without the agent's word

The criteria and artifacts in the result block are the agent's own claims. To decide only from what `check-pr` measures, name the automation yourself:

```bash
agent-factory check-pr --automation backlog-fixit --base origin/main --branch fix/7-crash
```

`check-pr` then treats the PR as that automation's, ignores any result block, and grades only frozen paths, `verify`, `hidden_verify`, and evidence. The agent doesn't need to write a block. In the Action, set the `automation` input. Your workflow decides which PRs to check, so its filter must catch every agent PR.

| Verdict | Exit code | Meaning |
| :--- | :--- | :--- |
| `pass`, `skipped` | 0 | Every check passed, or it isn't an agent PR |
| `fail` | 1 | At least one check failed |
| `needs_review` | 3 | Nothing failed, but declared evidence is unproven (always the case with `--no-verify`) |

`--json-out <file>` also writes the findings as JSON for repair and triage steps. The Action exposes them as the `check_verdict` and `check_json` outputs. It fails on `needs_review` unless you set `fail_on_needs_review: "false"`; do that only if a later step reads `check_verdict` and routes the PR to a human.

A prompt hash or model that differs from the base config is a warning (skipped when `model` is unpinned, as in `claude-code-schedule`). PRs that aren't on an agent branch and have no result block are skipped.

> `hidden_verify` commands run from the PR's checkout. Keep any scripts they call under `frozen_paths`, as `verify/**` is above, or the PR could edit the script.
>
> "Hidden" means the commands and their output stay out of prompts and PR comments. They are still in `factory.yaml`, so an agent that reads the repo can find them. Don't rely on them being secret.

---

## Engineering Standards

Turn on the standards in `factory.yaml` and every automation is told about them in its prompt and held to them by `check-pr`:

```yaml
standards: {}
```

- **Rules are tests:** each `standards.rules` entry pairs a rule with the command that enforces it.
- **No duplicate code:** a local vector index fails new code that nearly copies existing code, and `agent-factory search` finds code to reuse.
- **Fenced architecture:** `standards.boundaries` blocks imports that cross a layer, and new credentials are blocked too.
- **Hooks, not reminders:** `agent-factory hook` checks each Claude Code edit and caps failed retries.
- **Strict permissions:** `permissions.allow` / `deny` per automation, with broad grants rejected.
- **Lean instructions:** `AGENTS.md`, `CLAUDE.md`, and similar files have a line budget.

Standards are opt-in because they change every compiled prompt. New factories should start with them on, as all the [examples](examples/) do. [`docs/standards.md`](docs/standards.md) covers setup, tuning, and limits.

---

## CLI Reference

### Provider-agnostic commands

| Command | Description |
| :--- | :--- |
| `agent-factory validate` | Offline YAML schema validation, capability & budget-cap checks, and template rendering (`--json`, `--strict`, `--provider`) |
| `agent-factory render` | Renders compiled prompt + run contract (`--format prompt\|json\|bootstrap`, `--out`, `--all --out-dir`, `--check`, `--provider`, `--respect-enabled`) |
| `agent-factory status` | Shows live Gemini Trigger status alongside configured Claude Code and `gemini-interactions` automations (`--provider`, `--out-dir`) |
| `agent-factory doctor` | Verifies offline readiness for Claude Code providers (bindings, contracts, guardrails, rendered prompts via `--out-dir`) and runs live Gemini API probes (`--provider`) |
| `agent-factory check-pr` | Checks an agent PR against guardrails read from its base ref: frozen paths, result block, and re-run `verify`/`hidden_verify`, plus [standards](docs/standards.md) when enabled (`--base`, `--branch`, `--body-file`, `--automation`, `--markdown`, `--json-out`, `--no-verify`) |
| `agent-factory standards` | Checks your working tree against the factory's engineering standards (`--base`, `--no-rules`) |
| `agent-factory search "<description>"` | Finds existing code to reuse, using a local vector index (`--limit`) |
| `agent-factory hook` | Runs the standards as a Claude Code PostToolUse or Stop hook (reads the event on stdin) |

### Gemini API commands

| Command | Description |
| :--- | :--- |
| `agent-factory plan` | Diffs `gemini-triggers` bindings against live Gemini Triggers and verifies declared credentials (`--markdown`, `--detailed-exitcode`, `--prune`, `--provider`) |
| `agent-factory apply` | Reconciles live Gemini Triggers (`POST` / `PATCH` / replace, `--prune`, `--provider`) |
| `agent-factory run <name>` | Fires a live Gemini Trigger immediately (`--provider`) |
| `agent-factory exec <name>` | Executes an automation directly via Gemini Interactions API (`--provider`, `--respect-enabled`, `--environment-id`, `--fresh-environment`, `--interaction-file` to rejoin an interrupted run instead of paying for a new one) |
| `agent-factory env warm <env>` | Pre-warms a persistent Gemini sandbox environment (`--provider`, `--write-environment-id`) |
| `agent-factory inspect <id>` | Inspects a Gemini Interaction by ID (`--dir`, `--provider`, `--tail`) |
| `agent-factory delete-triggers` | Deletes live Gemini Triggers owned by this factory (`--provider`) |
| `agent-factory credentials <list\|create\|rotate\|delete>` | Manages write-only Gemini credentials used by the sandbox egress proxy (`--dir`, `--provider`) |

---

## Contributing

See [`CONTRIBUTING.md`](CONTRIBUTING.md) for development setup, CI gates, PR template, and default PR metadata conventions.

## License

MIT
