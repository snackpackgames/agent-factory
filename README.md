# agent-factory

**Declarative YAML-as-code infrastructure (`validate` / `plan` / `apply`) and reusable GitHub Action for autonomous coding agents on Google's Gemini API Antigravity Triggers.**

Think of it as a lightweight, stateless "Terraform for agents": declare your scheduled routines, sandboxes, egress allowlists, credential references, and cost guardrails in `.agent-factory/*.yaml`, review `plan` diffs on Pull Requests, and auto-reconcile on merge to `main`.

---

## Why `agent-factory`?

- **YAML in Git is the single source of truth** — no manual dashboard copy/paste drift.
- **Stateless reconciliation (no `.tfstate`)** — live triggers are matched deterministically by `<factory.name>/<automation.name>`.
- **Zero secrets in Git or sandboxes** — YAML only references logical credential IDs stored via Gemini's write-only Credentials API and injected on the wire by the sandbox egress proxy.
- **Mandatory cost & safety guardrails** — `validate` fails closed if `max_total_tokens`, `execution_timeout_seconds`, or `max_consecutive_failures` is missing.
- **Reusable templates** — prompts can be inline Markdown, local files, or shared remote/local templates (`home://prompts/...`) with `{{VAR}}` substitution.
- **Drop-in GitHub Action** — `uses: snackpackgames/agent-factory@main` posts Markdown `plan` diffs on PRs and runs `apply` on merge.

---

## Directory Layout (Per Repo)

```text
.agent-factory/
├── factory.yaml                 # Factory name, provider, defaults, template registries, credential refs
├── environments/
│   └── default.yaml             # Remote Linux sandbox sources, env vars, egress allowlist
└── automations/
    └── nightly-triage.yaml      # Cron schedule, enabled flag, model/token budget, prompt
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

## GitHub Actions GitOps

Copy [`examples/workflows/agent-factory.yml`](examples/workflows/agent-factory.yml) into `.github/workflows/agent-factory.yml` and add `GEMINI_API_KEY` to your repository secrets:

- **PR touching `.agent-factory/**`:** runs `validate` and posts a live `plan` diff table as a PR comment.
- **Push to `main` touching `.agent-factory/**`:** runs `apply` automatically.
- **Manual dispatch:** run `validate`, `plan`, `apply`, `status`, or `run <automation>` on demand.

---

## CLI Reference

| Command | Description |
| :--- | :--- |
| `agent-factory validate` | Offline YAML schema validation, budget-cap check, and template rendering (`--json` dumps compiled payloads) |
| `agent-factory plan` | Diffs `.agent-factory/` against live Gemini Triggers and verifies declared credentials exist (`--markdown`, `--detailed-exitcode`, `--prune`) |
| `agent-factory apply` | Reconciles live triggers (`POST` / `PATCH`, pauses `enabled: false`, optionally `--prune` orphans) |
| `agent-factory run <name>` | Fires a live trigger immediately (`POST /v1beta/triggers/{id}/executions`) |
| `agent-factory status` | Displays live trigger states, next run timestamps, failure counts, and latest execution |
| `agent-factory credentials <list\|create\|rotate\|delete>` | Manages server-side write-only credentials used by the sandbox egress proxy |

---

## License

MIT
