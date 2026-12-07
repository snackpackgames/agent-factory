# agent-factory

**Declarative YAML-as-code infrastructure (`validate` / `plan` / `apply`) and reusable GitHub Action for autonomous coding agents on Google's Gemini API Antigravity Triggers.**

Think of it as a lightweight, stateless "Terraform for agents": declare your scheduled routines, sandboxes, egress allowlists, credential references, and cost guardrails in `.agent-factory/*.yaml`, review `plan` diffs on Pull Requests, and auto-reconcile on merge to `main`.

---

## Why `agent-factory`?

- **YAML in Git is the single source of truth** — no manual dashboard copy/paste drift.
- **Stateless reconciliation (no `.tfstate`)** — live triggers are matched deterministically by `<factory.name>/<automation.name>`.
- **Zero secrets in Git or sandboxes** — YAML only references logical credential IDs stored via Gemini's write-only Credentials API and injected on the wire by the sandbox egress proxy.
- **Mandatory cost & safety guardrails** — `validate` fails closed if `max_total_tokens`, `execution_timeout_seconds`, or `max_consecutive_failures` is missing.
- **Checkable agent PRs** — each automation can declare an objective, `verify` commands, and required artifacts. `check-pr` then enforces frozen paths and re-runs the checks on every agent PR, using guardrails read from the base branch.
- **Reusable templates** — prompts can be inline Markdown, local files, or shared remote/local templates (`home://prompts/...`) with `{{VAR}}` substitution.
- **Drop-in GitHub Action** — `uses: snackpackgames/agent-factory@main` posts Markdown `plan` diffs on PRs and runs `apply` on merge.

---

## Directory Layout (Per Repo)

```text
.agent-factory/
├── factory.yaml                 # Factory name, named providers, defaults, template registries, credential refs
├── environments/
│   └── default.yaml             # Remote Linux sandbox sources, env vars, egress allowlist
└── automations/
    └── nightly-triage.yaml      # Cron schedule, provider(s), enabled flag, model/token budget, prompt
```

JSON Schemas for editor autocomplete live in [`schemas/`](schemas/):
- [`schemas/factory.schema.json`](schemas/factory.schema.json)
- [`schemas/environment.schema.json`](schemas/environment.schema.json)
- [`schemas/automation.schema.json`](schemas/automation.schema.json)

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

### 1. Store a write-only GitHub PAT in Gemini Credentials

Create a fine-grained GitHub PAT scoped to your repository (`Contents`, `Issues`, `Pull requests` read/write), then store it once:

```bash
export GEMINI_API_KEY="your-ai-studio-api-key"
export GITHUB_TOKEN="github_pat_..."

agent-factory credentials create --id github-my-project-pat
```

To rotate later without touching any YAML or trigger:
```bash
export GITHUB_TOKEN="github_pat_new..."
agent-factory credentials rotate --id github-my-project-pat
```

### 2. Validate, Plan, and Apply

```bash
# Offline schema, budget-cap, and template check
agent-factory validate --dir .agent-factory

# Preview exact create/update/pause/orphan diff against Gemini API
agent-factory plan --dir .agent-factory

# Reconcile live triggers to match Git (pass --prune to delete removed triggers)
agent-factory apply --dir .agent-factory

# Smoke-test a single automation immediately & inspect live status
agent-factory run nightly-triage --dir .agent-factory
agent-factory status --dir .agent-factory
```

Override a remote template registry with a local directory while developing templates:
```bash
agent-factory validate --dir .agent-factory --template-dir home=../home/templates/antigravity-triggers
```

---

## Multiple Named Providers

`factory.yaml` supports multiple named providers under `providers:` (keyed by name), and each automation can bind to a single `provider:` or fan out across `providers: [...]` (inheriting `defaults.provider` or `defaults.providers` when omitted). The legacy singular `provider:` block remains supported in `agent-factory/v1` as an implicit `default` provider.

Supported provider types:
- `gemini-triggers`: Declarative scheduled triggers on Gemini API (`plan`, `apply`, `run`, `status`, `delete-triggers`).
- `gemini-interactions`: Direct background Gemini Interactions runner (`exec`, `env warm`, `inspect`).
- `claude-code-schedule`: Externally scheduled Claude Code `/schedule` cloud tasks (no remote API; use `render` for checked-in prompts + bootstrap snippet, and `check-pr` to verify PRs).
- `claude-code-action`: GitHub Actions workflows using `anthropics/claude-code-action@v1` (use `render` / Action `command: render` for compiled prompt, model, and `enabled` outputs, and `check-pr` to verify PRs).

```yaml
# factory.yaml
providers:
  triggers:
    type: gemini-triggers
    agent: antigravity-preview-09-2026
    model: gemini-3.5-flash-lite        # optional per-provider default model
  interactions:
    type: gemini-interactions
    agent: antigravity-preview-09-2026
    api_key_env: GEMINI_API_KEY         # optional env var override (default: GEMINI_API_KEY)
    # base_url: https://...             # optional API base URL override
  claude-schedule:
    type: claude-code-schedule          # no agent, environments/, or Gemini token caps required
  claude-action:
    type: claude-code-action
    model: claude-sonnet-4-6

defaults:
  provider: triggers                    # or providers: [triggers, interactions]
```

Bind individual automations to one or more providers:

```yaml
# automations/backlog-fixit.yaml
providers: [triggers, interactions]     # or provider: claude-schedule
```

CLI commands route automatically to each automation's bound provider(s) (`plan`, `apply`, `run`, `status`, and `delete-triggers` operate on `gemini-triggers`; `exec` operates on `gemini-interactions`; `render` compiles prompts + run contracts for Claude Code or local inspection), and accept `--provider <name>` to filter or target a specific provider.

For `claude-code-action` workflows in GitHub Actions:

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
    claude_args: --model ${{ steps.af.outputs.model }}
```

---

## GitHub Actions GitOps

Copy [`examples/workflows/agent-factory.yml`](examples/workflows/agent-factory.yml) into `.github/workflows/agent-factory.yml` and add `GEMINI_API_KEY` to your repository secrets:

- **PR touching `.agent-factory/**`:** runs `validate` and posts a live `plan` diff table as a PR comment.
- **Push to `main` touching `.agent-factory/**`:** runs `apply` automatically.
- **Manual dispatch:** run `validate`, `plan`, `apply`, `status`, or `run <automation>` on demand.

To check the PRs your agents open, also copy [`examples/workflows/agent-pr-check.yml`](examples/workflows/agent-pr-check.yml). It runs `check-pr` on `af/*` branches and comments the result on the PR (see below).

---

## Run Contracts & Agent PR Checks

Agents can produce a lot of plausible-looking work, so an agent PR needs checks it can't argue with. These checks are opt-in per automation.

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
  artifacts: [issue_url]     # e.g. build_url, playtest_video for game builds
```

When an automation declares `objective`, `verify`, or `output`, `validate` appends a **run contract** to its prompt. The contract contains:
- the goal and the done criteria;
- the commands to run before opening a PR;
- the branch prefix (`af/<automation>/`) and the frozen paths;
- a JSON **result block** that the PR description must end with:

```
<!-- agent-factory:result
{"automation": "my-project/backlog-fixit", "prompt_sha256": "…", "model": "…",
 "done_when": [{"criterion": "…", "met": true, "evidence": "…"}],
 "verify": [{"name": "test", "exit_code": 0}],
 "artifacts": {"issue_url": "…"}}
-->
```

The block records which automation, prompt version, and model produced the PR. Automations that don't declare these fields keep their prompts unchanged, so upgrading doesn't cause `apply` to replace any live triggers.

In `agent-factory/v1`, a missing `objective` or `verify` is a **warning**. `validate --strict` (or the Action's `strict: "true"`) treats warnings as errors, and v2 will require both fields.

### Factory guardrails

```yaml
# factory.yaml
guardrails:
  branch_root: af/
  frozen_paths: [.agent-factory/**, .github/workflows/**, verify/**]   # default: the first two
  hidden_verify:                    # re-run on every agent PR, never shown to the agent
    - name: smoke
      run: ./verify/smoke.sh
  max_daily_tokens: 2000000         # validate fails if worst-case daily spend exceeds this
```

If the repo has its own branch conventions (e.g. `feature/` or `fix/`), set `branch_root: ""`. The contract then tells the agent to follow those conventions, and `check-pr` identifies agent PRs by their result block alone, so a PR without one is never treated as an agent PR. Drop the example workflow's `startsWith(github.head_ref, 'af/')` filter in that case.

`validate` and `plan` also report:
- the **worst-case daily token spend**: runs/day × `max_total_tokens` over enabled automations;
- a warning when two enabled automations share a **persistent** environment, since they can see each other's files and caches.

### `agent-factory check-pr`

```bash
agent-factory check-pr --base origin/main --branch af/backlog-fixit/issue-7 --body-file pr.md
```

`check-pr` loads `.agent-factory/` from the **base** ref, in a temporary git worktree, so a PR that edits its own `verify` commands or guardrails is still judged by the base branch's version. It fails when the PR:
- touches a frozen path;
- has a missing or invalid result block, when the automation declares a contract;
- has a `done_when` criterion that is unreported or not met;
- is missing a required artifact;
- has a `verify` or `hidden_verify` command that exits non-zero, including ones the agent self-reported as failing.

A prompt hash or model that differs from the base config is a warning, since the prompt may have changed since the run. PRs that aren't on an agent branch and have no result block are skipped.

> `hidden_verify` commands run from the PR's checkout. Keep any scripts they call under `frozen_paths`, as `verify/**` is above, or the PR could edit the script.

---

## CLI Reference

| Command | Description |
| :--- | :--- |
| `agent-factory validate` | Offline YAML schema validation, budget-cap check, and template rendering (`--json`, `--strict`, `--provider`) |
| `agent-factory render` | Renders compiled prompt + run contract (`--format prompt\|json\|bootstrap`, `--out`, `--all --out-dir`, `--provider`, `--respect-enabled`) |
| `agent-factory check-pr` | Checks an agent PR against guardrails read from its base ref: frozen paths, result block, and re-run `verify`/`hidden_verify` (`--base`, `--branch`, `--body-file`, `--markdown`, `--no-verify`) |
| `agent-factory plan` | Diffs `.agent-factory/` against live Gemini Triggers and verifies declared credentials exist (`--markdown`, `--detailed-exitcode`, `--prune`, `--provider`) |
| `agent-factory apply` | Reconciles live triggers (`POST` / `PATCH`, pauses `enabled: false`, optionally `--prune` orphans, `--provider`) |
| `agent-factory run <name>` | Fires a live trigger immediately (`POST /v1beta/triggers/{id}/executions`, `--provider`) |
| `agent-factory exec <name>` | Executes an automation directly via Gemini Interactions API (`--provider`, `--respect-enabled`, `--environment-id`) |
| `agent-factory status` | Displays live trigger states, next run timestamps, failure counts, and latest execution (`--provider`) |
| `agent-factory credentials <list\|create\|rotate\|delete>` | Manages server-side write-only credentials used by the sandbox egress proxy (`--dir`, `--provider`) |

---

## License

MIT
