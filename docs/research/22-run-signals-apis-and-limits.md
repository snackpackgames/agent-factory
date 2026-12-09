# Research: Available Run Signals, APIs, Retention, and Rate Limits

> **Researched:** 2026-12-08 for [#22](https://github.com/snackpackgames/agent-factory/issues/22) (part of [Map: Agent Run Status Dashboard](https://github.com/snackpackgames/agent-factory/issues/21))
> **Scope:** Primary-source audit of observable run metadata, APIs, artifacts, retention windows, rate limits, and auth boundaries across all 4 `agent-factory` providers (`gemini-triggers`, `gemini-interactions`, `claude-code-schedule`, `claude-code-action`), GitHub Actions/PRs/Issues, and current Snack Pack Games repos (`ansible`, `Rubbley`, `cosmicparade`, `agent-factory`, `fiber`, `fiber-ideas`).

---

## 1. Executive Summary & Architectural Reality Check

Four findings reshape the dashboard data model ([#25](https://github.com/snackpackgames/agent-factory/issues/25)) and CLI/Action contract before any UI or backend is designed:

1. **`claude-code-schedule` (Anthropic Cloud Scheduled Tasks / formerly Routines) has NO public read/history API.** The only public HTTP endpoint is write-only (`POST /v1/claude_code/routines/{id}/fire`), whose per-routine bearer token explicitly grants no read access. Run history, errors, and subscription usage live only in the owner's `claude.ai/code/routines` UI or interactive `/schedule` CLI (Enterprise Compliance/Analytics APIs exclude `claude.ai` Pro/Max/Team plans). For a multi-repo dashboard, `claude-code-schedule` runs are **only observable via GitHub side-effects** (PRs, provenance markers, commits, issue updates) unless a future opt-in telemetry hook is added.
2. **`gemini-interactions` (`agent-factory exec`) and `claude-code-action` currently drop their richest metadata on the floor.**
   - Gemini Interactions API has **no `list` endpoint** (`GET /v1beta/interactions/{id}` only), and `agent-factory exec` prints `interaction_id`, `status` (including `incomplete`), and token `usage` only to Actions stdout (`cmd/agent-factory/main.go:1043,1093-1104`); `action.yml` exports only `environment_id`.
   - `anthropics/claude-code-action@v1` writes rich JSON (`total_cost_usd`, `usage`, `modelUsage`, `num_turns`, `duration_ms`, `subtype`, `stop_reason`, `permission_denials`) to `$RUNNER_TEMP/claude-execution-output.json` (`execution_file`), which vanishes when the job finishes unless a workflow step uploads it as an artifact or emits a redacted receipt.
   - Emitting a lightweight, provider-agnostic **run receipt artifact** (or JSON step summary) from `agent-factory` / workflows turns both CI-hosted providers from log-scraping targets into first-class structured data sources.
3. **GitHub Actions retention tightened on October 1, 2026.** Retention policies now delete **workflow runs, checks, and commit statuses**—not just logs and artifacts—after **90 days** by default (configurable 1–90 days on public repos, 1–400 days on private repos). Additionally, Gemini background interactions expire after **55 days** (Paid tier) or **1 day** (Free tier). Any history beyond 55–90 days requires dashboard-side persistence.
4. **Provenance & contract markers are currently fragmented across Snack Pack Games repos.** `agent-factory` expects `<!-- agent-factory:result {...} -->`, while `fiber` and `Rubbley` emit `<!-- agent-provenance v1 routine=... prompt_sha=... -->` plus `pr-triage`/`pr-fixup`/`human-fix` comment markers, `ansible` emits `pr-triage v1` only, and `cosmicparade` emits none. The dashboard ingestion layer must parse **both** `agent-factory:result` and `agent-provenance v1` (aliasing legacy `routine=scheduled` → `pickup` per [#10](https://github.com/snackpackgames/agent-factory/issues/10)) and gracefully fall back to labels/commits/Actions runs.

---

## 2. Cross-Provider Signal Availability Matrix

Legend: **Direct API** = first-party JSON endpoint; **Runner Artifact** = available only if workflow uploads/exports it; **Indirect (GH)** = inferred from PRs/issues/commits/Actions; **Not Available** = cannot be read programmatically today.

| Signal | `gemini-triggers` | `gemini-interactions` (via GH Actions) | `claude-code-schedule` (Cloud `/schedule`) | `claude-code-action` (via GH Actions) | GitHub Actions / PRs / Issues |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Run status / outcome** | Direct API (`TriggerExecution.status` + `Interaction.status`) | Direct API (GH Actions `status`/`conclusion`); Gemini `status` only in logs unless receipt emitted | **Indirect (GH)** only (PR/comment created); no-ops & silent failures invisible | Direct API (GH Actions `status`/`conclusion` + `execution_file` `subtype`/`is_error`) | Direct API (`workflow_runs`, `jobs`, `check_runs`) |
| **Timestamps & duration** | Direct API (`start_time`, `end_time`, `next_run_time`) | Direct API (GH Actions `created_at`, `run_started_at`, `updated_at`; job `started_at`/`completed_at`) | **Indirect (GH)** (PR/commit timestamps only) | Direct API (GH Actions + `execution_file` `duration_ms` & `duration_api_ms`) | Direct API (`created_at`, `run_started_at`, `updated_at`, job times) |
| **Cron delay** | Partial (`start_time` vs declared YAML cron; `next_run_time` exposed) | Computable (`created_at` vs workflow YAML `on.schedule[].cron`; no `scheduled_at` field) | **Not Available** (no run start timestamp API) | Computable (`created_at` vs workflow YAML `on.schedule[].cron`) | Computable from workflow YAML + `created_at` (`event == "schedule"`) |
| **Token usage** | Direct API (`GET /v1beta/interactions/{id}` → `usage.*`) | **Runner Artifact / logs** (needs `interaction_id` exported to call `GET /v1beta/interactions/{id}`) | **Not Available** (subscription-billed; Enterprise Analytics API excludes Pro/Max/Team) | **Runner Artifact** (`execution_file` → `usage` & per-model `modelUsage`) | Actions billed minutes computable from job durations (not LLM tokens) |
| **USD cost** | Derived (token counts × model price table; sandbox compute currently free in preview) | Derived (same as `gemini-triggers` once `interaction_id` or usage is captured) | **Not Available** (covered by `claude.ai` subscription / usage credits) | **Runner Artifact** (`execution_file` `total_cost_usd` & `modelUsage.*.costUSD` — SDK estimate, not official billing) | Private-repo Actions minutes vs 2,000 min/mo Free budget (public repos free on standard runners) |
| **Error / `incomplete` reason** | Direct API (`TriggerExecution.error`; `Interaction.status == "incomplete"` + `error`/`errors` + `steps`) | **Runner Artifact / logs** (`status: incomplete`, `max_cumulative_tokens` cancel, timeout printed to stdout) | **Not Available** (warnings like `"This didn't run"` are web-UI only) | **Runner Artifact** (`execution_file` `subtype`, `stop_reason`, `api_error_status`, `errors`, `permission_denials`) | Direct API (job/step `conclusion`, failed step name; error text in logs) |
| **Linked issue / PR** | **Indirect (GH)** (match branch/PR markers or parse `Interaction.outputs`) | **Indirect (GH)** (branch `feat/<n>-*`, PR closing keywords, `result` block) | **Indirect (GH)** (PR body `agent-provenance v1`, closing keywords, `Claude` commit author) | Direct for event-triggered runs (`pull_request`/`issue_comment`); **Indirect (GH)** for cron runs | Direct API (PR `head.ref`, body `Closes #N`, GraphQL `closingIssuesReferences`) |
| **Provenance & contract markers** | PR body (`agent-factory:result`, `agent-provenance v1`) + `check-pr` comment | PR body (`agent-factory:result`, `agent-provenance v1`) + `check-pr` comment | PR body (`agent-provenance v1`, `agent-factory:result`) + `pr-fixup v1` comments | PR/issue comments (`pr-triage v1`) + PR body (`agent-provenance v1`, `agent-factory:result`) | Direct API (`pulls`, `issues/comments`, `check-pr` comment) |
| **Ready-queue / pre-flight state** | **Indirect (GH)** (`ready-for-agent` + native `blocked_by`) | Direct (pre-flight job step e.g. `ansible` `$0 skip`) + GH Issues API | **Indirect (GH)** (`ready-for-agent` + native `blocked_by` + `wayfinder:*`) | **Indirect (GH)** (open PRs awaiting `pr-triage` / `merge:low-risk`) | Direct API (`issues`, `dependencies/blocked_by`, `issue_dependencies_summary`) |
| **Deep link** | None (no public AI Studio per-interaction permalink; link to GitHub PR/repo) | Direct API (`workflow_run.html_url`) | Only if fired via API (`claude_code_session_url`); otherwise static `https://claude.ai/code/routines` | Direct API (`workflow_run.html_url`) | Direct API (`html_url` on runs, jobs, PRs, issues) |

---

## 3. Provider-by-Provider API & Signal Details

### 3.1 `gemini-triggers` — Google Gemini Developer API (`v1beta` Triggers + Interactions)

**Primary sources:**
- [Antigravity agent — Gemini API docs](https://aistudio.google.com/docs/antigravity-agent)
- [Background execution — Gemini API docs](https://aistudio.google.com/docs/background-execution)
- [Gemini Triggers API reference](https://aistudio.google.com/api-reference/triggers) & [List trigger executions](https://aistudio.google.com/api-reference/triggers/list-trigger-executions)
- [Long decode / token counting — Gemini API docs](https://aistudio.google.com/docs/long-decode)
- [Gemini API Rate limits](https://aistudio.google.com/docs/rate-limits)
- Existing Go client: [`internal/gemini/client.go`](../../internal/gemini/client.go) & [`cmd/agent-factory/main.go`](../../cmd/agent-factory/main.go)

**Endpoints & exact fields:**
- `GET /v1beta/triggers?page_size=100` → paginated `triggers[]`:
  - `id`, `display_name` (convention: `<factory>/<automation>` or `<factory>/<automation>@<provider>`), `schedule` (cron), `time_zone` (IANA), `status` (`active` | `paused` | `disabled`), `next_run_time` (ISO 8601), `consecutive_failure_count`, `max_consecutive_failures` (default 5; auto-pauses when reached), `execution_timeout_seconds` (default/max 600s for triggers per `internal/config/providers.go:47`), and embedded `interaction` config.
- `GET /v1beta/triggers/{id}/executions` → `trigger_executions[]` (or `executions[]`) + `next_page_token`:
  - `id`, `status` (`in_progress` | `completed` | `failed` | `skipped` | `timed_out`), `interaction_id`, `environment_id`, `start_time`, `end_time`, `error`.
  - *Codebase note:* `Client.ListTriggerExecutions` ([`internal/gemini/client.go:458-465`](../../internal/gemini/client.go#L458-L465)) does not yet loop on `next_page_token`, and `agent-factory status` ([`cmd/agent-factory/main.go:559-574`](../../cmd/agent-factory/main.go#L559-L574)) inspects only `execs[0]`.
- `GET /v1beta/interactions/{interaction_id}` → full interaction details:
  - `id`, `status` (`in_progress` | `requires_action` | `completed` | `failed` | `cancelled` | `incomplete` | `requires_continuation`), `environment_id`, `created` / `updated` timestamps (ISO 8601), `outputs`, `steps`, `error`, `errors`.
  - `usage`: `total_input_tokens`, `total_cached_tokens`, `total_output_tokens`, `total_thought_tokens`, `total_tokens`.
  - **Budget & `incomplete` semantics:** `agent_config.max_total_tokens` caps `input + output + thinking` (**cached tokens do not count** toward this cap). When hit, the interaction stops cleanly with `status: "incomplete"` (checked between model steps, so actual tokens can overshoot by up to one full step). Furthermore, `total_input_tokens` is cumulative across all agentic tool-use hops (50–70% typically cached), not context window size.
- Write seam (future): `POST /v1beta/triggers/{id}/executions` runs a trigger immediately (even if paused); `POST /v1beta/interactions/{id}/cancel` cancels an in-progress interaction.

**Retention, rate limits & auth:**
- **Retention:** Background interactions (`background: true` requires `store: true`) are retained for **55 days** on Paid tier (configurable to 7, 14, 28, or 55 days in Google AI Studio) and **1 day** on Free tier. Deleting a trigger does **not** delete past trigger execution history.
- **Rate limits:** Enforced **per GCP/AI Studio project** (not per API key) across RPM, input TPM (cached tokens count 1:1 toward TPM), RPD (resets midnight Pacific), and a **rolling 10-minute spend-based rate limit** (cached tokens count at discounted rate; breaches return `429 RESOURCE_EXHAUSTED`).
- **Auth:** `x-goog-api-key: <GEMINI_API_KEY>` (per-provider `api_key_env` supported in `factory.yaml`). Keys are project-wide with no read-only sub-scoping—they can create/delete triggers and credentials as well as read them, so they **must remain strictly server-side**.

---

### 3.2 `gemini-interactions` — Direct `agent-factory exec` (Hosted in GitHub Actions)

**Primary sources:**
- [Gemini Interactions API methods (`create`, `get`, `cancel`, `delete`)](https://aistudio.google.com/api-reference/interactions-api/delete-interaction)
- [`cmd/agent-factory/main.go:898-1132`](../../cmd/agent-factory/main.go#L898-L1132) (`runExec`, `execBinding`) & [`action.yml:298-358`](../../action.yml#L298-L358)
- Live adoption: `snackpackgames/ansible` (`.agent-factory/factory.yaml`, `.github/workflows/agent-factory.yml`, `scripts/check_factory_queue.py`)

**What is observable today vs. what is missing:**
- Because `gemini-interactions` calls `POST /v1beta/interactions` directly from GitHub Actions (up to 3,600s timeout vs. 600s on Triggers), **there is no Gemini Trigger resource and no `GET /v1beta/interactions` list endpoint**.
- GitHub Actions gives run status, conclusion, duration, workflow name, event (`schedule` / `workflow_dispatch`), and job steps—including `ansible`'s `"Pre-flight queue check ($0 skip when idle)"` step, which lets a dashboard distinguish a **skipped-idle run** (step 4 `Run snackpackgames/agent-factory@main` has `conclusion: "skipped"`) from an **executed run** (`conclusion: "success"`).
- **Current blind spot:** `agent-factory exec` prints `interaction_id`, `environment_id`, `status` (including `incomplete`), `usage` (`input`/`cached`/`output`/`thought`/`total`), client-side `max_cumulative_tokens` cancellation, and `error`/`errors` **only to stdout** (`cmd/agent-factory/main.go:1043,1067-1112`). `action.yml` exports only `environment_id` as a step output (`action.yml:92-94`) and uploads no artifact.
- **Implication:** Without a small enhancement to `agent-factory exec` / `action.yml` (emitting a tiny JSON run-summary artifact or output containing `interaction_id`, `status`, `usage`, `automation`, `model`, `prompt_sha256`, `reused_environment`), a dashboard cannot read Gemini token usage or `incomplete` reasons for `gemini-interactions` runs without downloading and parsing raw GitHub Actions job logs.

---

### 3.3 `claude-code-schedule` — Anthropic Claude Code Cloud Scheduled Tasks (formerly Routines)

**Primary sources:**
- [Automate work with scheduled tasks — Claude Code Docs](https://code.claude.com/docs/en/routines) (updated Dec 4, 2026)
- [Trigger a routine through the API — Claude Platform Docs](https://platform.claude.com/docs/en/api/claude-code/routines-fire)
- [Usage and Cost Analytics API — Claude Platform Docs](https://platform.claude.com/docs/en/manage-claude/usage-cost-analytics-api) & [Compliance API Remote Sessions](https://platform.claude.com/docs/en/api/compliance/apps/sessions)
- Live adoption: `fiber/documentation/agents/cloud-routines.md`, `Rubbley/docs/agents/cloud-routines.md`, `cosmicparade/documentation/agents/scheduled-routine-prompt.md`

**API surface & strict observability limits:**
- **No public read/list/history API exists.** Scheduled tasks belong to an **individual `claude.ai` account** (not shared with teammates) and bill against that account's Pro/Max/Ultra/Team/Enterprise subscription.
- **Only public HTTP endpoint:** `POST https://api.anthropic.com/v1/claude_code/routines/{routine_id}/fire` (experimental; `routine_id` is prefixed `trig_`; header `Authorization: Bearer sk-ant-oat01-...` + `anthropic-version`).
  - Returns `200 OK` with `{ "type": "routine_fire", "claude_code_session_id": "session_...", "claude_code_session_url": "https://claude.ai/code/session_..." }` immediately upon session creation (no streaming, no wait, no idempotency key).
  - Explicitly documented: *"The bearer token is scoped to a single routine... it grants no read access, no access to other routines, and no access to account data. There is no public API for token management."*
- **History & warnings are UI/CLI-only:**
  - The web UI (`claude.ai/code/routines`) shows per-run outcomes (`Succeeded`, `Failed`, `Cancelled`—note archiving a succeeded session flips it to `Cancelled`) and top-level History warnings (`"This didn't run"` concurrency cap, unavailable environment, blocked org/GitHub access, usage limit reached, `"The last run failed"`).
  - CLI `/schedule list` and `/schedule why did...` (Claude Code v2.1.227+) require an interactive `claude.ai` subscription login (fails with `ANTHROPIC_API_KEY` or inside cloud sessions).
  - Anthropic's Analytics/Usage Report APIs (`GET /v1/organizations/analytics/usage`, `GET /v1/organizations/usage_report/claude_code`) and Compliance remote-session transcript API are **restricted to Claude Console organizations or Claude Enterprise plans**—explicitly unavailable on `claude.ai` Pro/Max/Team subscriptions.
- **Rate limits & scheduling quirks:**
  - Account-wide: **100 scheduled runs/hr** (excess waits); **100 `Run now`/hr**; **100 API fires/hr** (separate bucket; returns `429 rate_limit_error` + `Retry-After`).
  - Per-task: **30 manual/API fires/hr** (shared across API fires, `Run now`, and one-off re-arms).
  - Cron minimum interval: **1 hour**; runs scheduled on `:00` can start several minutes late.
  - Missing/expired GitHub auth skips runs for up to **72 hours**, then turns the task off.
- **Cloud sandbox GitHub behavior (verified in `fiber` & `cosmicparade`):**
  - Cloud sessions block GitHub GraphQL and GitHub App token minting (routines must use REST `gh api`).
  - PRs open under the **installing maintainer's GitHub login** (no distinct bot login), while git commits carry `Claude <noreply@anthropic.com>`—making `agent-provenance v1` / `agent-factory:result` / `agent-authored` essential to distinguish scheduled agent PRs from human PRs!

**What a dashboard CAN observe for `claude-code-schedule`:**
1. **Static configuration** from `.agent-factory/` (or `cloud-routines.md` / `.agent-factory/rendered/`): declared schedule, model, enabled state, prompt SHA-256 (matching [#16](https://github.com/snackpackgames/agent-factory/issues/16)).
2. **GitHub side-effect runs:** PRs carrying `<!-- agent-provenance v1 routine=<pickup|scheduled|fixup|wayfinding> prompt_sha=... -->` or `<!-- agent-factory:result ... -->`, `agent-authored` label, `<!-- pr-fixup v1 ... -->` comments, issue assignments/comments, and wayfinder map updates.
3. **API-fired runs (if the dashboard/CI triggers via `/fire`):** the returned `claude_code_session_id` and `claude_code_session_url` deep link, persisted by the caller.
4. **Known blind spot (must be explicit in UI):** Idle no-op runs (empty queue) and silent cloud failures that never pushed/commented to GitHub cannot be distinguished from "schedule didn't fire" without an external heartbeat or future Anthropic read API.

---

### 3.4 `claude-code-action` — `anthropics/claude-code-action@v1` in GitHub Actions

**Primary sources:**
- [Claude Code Base Action README](https://github.com/anthropics/claude-code-action/blob/main/base-action/README.md) & [`action.yml`](https://github.com/anthropics/claude-code-action/blob/main/action.yml) & [`CLAUDE.md`](https://github.com/anthropics/claude-code-action/blob/main/CLAUDE.md)
- [How the agent loop works — Claude Code Docs](https://code.claude.com/docs/en/agent-sdk/agent-loop)
- Upstream diagnostic issues: [`anthropics/claude-code-action#1226`](https://github.com/anthropics/claude-code-action/issues/1226), [`#1720`](https://github.com/anthropics/claude-code-action/issues/1720), [`#1883`](https://github.com/anthropics/claude-code-action/issues/1883)
- Live adoption: `fiber/.github/workflows/pr-triage.yml`, `fiber/.github/workflows/claude.yml`, `cosmicparade/.github/workflows/claude.yml`, `examples/workflows/claude-code-action.yml`

**Step outputs & `execution_file` schema:**
- Step outputs exposed by `anthropics/claude-code-action@v1`:
  - `conclusion` (`success` | `failure`)
  - `execution_file` (path on runner: `$RUNNER_TEMP/claude-execution-output.json`)
  - `structured_output` (JSON string when `--json-schema` is passed in `claude_args`)
  - `session_id` (UUID for `--resume`)
  - `branch_name`
- Inside `execution_file` (Claude Agent SDK message stream ending in `ResultMessage`):
  - `subtype`: `"success"`, `"error_max_turns"`, `"error_max_budget_usd"`, etc.
  - `is_error`: boolean; `errors[]` array and `api_error_status` (e.g., `429`) on error paths
  - `stop_reason`: `"end_turn"` | `"max_tokens"` | `"refusal"` | `null` (on session crash)
  - `num_turns`, `duration_ms`, `duration_api_ms` (wall time vs. model API time)
  - `total_cost_usd` (client-side SDK price-table estimate, not official billing; `0` is diagnostic of turn-1 rejection/rate-limit per `#1720`)
  - `usage` (main loop token counts) and `modelUsage` (per-model token + `costUSD` breakdown including subagents and compaction)
  - `permission_denials` (authoritative list of blocked tool calls)

**Operational gotchas for dashboard ingestion:**
1. **Ephemeral by default:** `$RUNNER_TEMP/claude-execution-output.json` is discarded when the runner shuts down unless a subsequent workflow step (`if: always()`) extracts a redacted summary and uploads it as a GitHub Actions artifact. None of `fiber`'s or `cosmicparade`'s workflows upload it today.
2. **Do NOT scrape full logs or enable `show_full_output: true` on public repos:** `action.yml` explicitly warns that `show_full_output: true` prints all tool execution outputs (potentially containing secrets) into GitHub Actions logs. (`fiber` enables it on `pr-triage.yml` only because `fiber` is private.)
3. **Failure-path edge cases:** On SDK throw paths (`is_error`, `error_max_turns`, missing `structured_output`), `session_id` output may be empty even when `execution_file` is rescued (`#1720`); and `structured_output` passed as a GitHub job output can be silently dropped by GitHub's secret masker on false positives (`#1883`). Extracting a small sanitized JSON receipt directly from `execution_file` in an `if: always()` step avoids both pitfalls.
4. **Subscription vs. API key billing:** Snack Pack Games workflows authenticate via `secrets.CLAUDE_CODE_OAUTH_TOKEN` (subscription), so Anthropic's Console Usage/Cost API cannot see these runs; `execution_file` is the **only** source of per-run token/cost telemetry.

---

## 4. GitHub Actions, PRs, Issues, and Ready-Queue Signals

**Primary sources:**
- [REST API endpoints for workflow runs](https://docs.github.com/en/rest/actions/workflow-runs), [workflow jobs](https://docs.github.com/en/rest/actions/workflow-jobs), [artifacts](https://docs.github.com/rest/actions/artifacts), [workflows](https://docs.github.com/rest/actions/workflows)
- [REST API endpoints for issue dependencies](https://docs.github.com/en/rest/issues/issue-dependencies)
- [Managing GitHub Actions settings (retention policy)](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/enabling-features-for-your-repository/managing-github-actions-settings-for-a-repository)
- [Troubleshooting workflows (cron schedule delays)](https://docs.github.com/en/actions/how-tos/troubleshoot-workflows)
- Live implementation reference: `fiber/scripts/factory_metrics.py`, `ansible/scripts/check_factory_queue.py`, `internal/prcheck/prcheck.go`

### 4.1 Workflow Runs, Jobs, Cron Delay, and Billed Minutes
- **Endpoints:**
  - `GET /repos/{owner}/{repo}/actions/workflows` → workflow `id`, `name`, `path`, `state` (`active` | `disabled_manually` | `disabled_inactivity` — note GitHub auto-disables scheduled workflows after 60 days of repo inactivity).
  - `GET /repos/{owner}/{repo}/actions/runs` (or `/workflows/{id}/runs`) → `id`, `workflow_id`, `name`, `display_title`, `event`, `status` (`queued` | `in_progress` | `completed` | `waiting` | `requested` | `pending`), `conclusion` (`success` | `failure` | `cancelled` | `skipped` | `timed_out` | `action_required` | `neutral` | `stale`), `run_attempt`, `created_at`, `run_started_at`, `updated_at`, `head_branch`, `head_sha`, `actor.login`, `triggering_actor.login`, `html_url`.
  - **1,000-result cap:** Filtered searches (`actor`, `branch`, `created`, `event`, `head_sha`, `status`) return **at most 1,000 results** per query. High-volume repos (like `fiber`, with many skipped `@claude` runs) must filter by `workflow_id` or slice by `created=YYYY-MM-DD` (as `fiber/scripts/factory_metrics.py:150-156` does).
  - `GET /repos/{owner}/{repo}/actions/runs/{id}/jobs` → per-job `name`, `status`, `conclusion`, `started_at`, `completed_at`, `labels[]` (runner OS), and `steps[]` (`number`, `name`, `status`, `conclusion`, `started_at`, `completed_at`).
- **Cron delay detection:** GitHub Actions does **not** expose a `scheduled_at` timestamp; `schedule` events are routinely delayed during high load (especially at `:00`—e.g. live `ansible` `Agent Factory` runs scheduled at `17 9/10 * * *` showed `created_at` drifted 6–40+ minutes) and may be dropped outright under extreme load. Computing `cron_delay_seconds` requires parsing the workflow YAML's `on.schedule[].cron` and subtracting the nearest preceding scheduled tick from `created_at` (for `event == "schedule"`).
- **Billed Actions minutes (`timing` endpoint deprecated):** `GET /repos/{owner}/{repo}/actions/runs/{id}/timing` ("Get workflow run usage") is officially marked *"in the process of closing down"* and already returns zeros in practice (`fiber/scripts/factory_metrics.py:148-149`). Compute billed minutes from job `ceil((completed_at - started_at) / 60s) * multiplier` (`ubuntu`=1×, `windows`=2×, `macos`=10×) for **private** repos (`fiber`, against the 2,000 min/month Free allowance). Standard Linux minutes on **public** repos (`ansible`, `Rubbley`, `cosmicparade`, `agent-factory`) are free.
- **Artifacts & logs:** `GET /actions/runs/{id}/artifacts` lists `{id, name, size_in_bytes, expired, created_at, expires_at}`; downloading an artifact (`.../artifacts/{id}/zip`) or job/step logs returns a `302` redirect URL valid for **1 minute**.

### 4.2 Retention Constraints (Major Oct 2026 Policy Change)
- **GitHub Actions (effective October 1, 2026):** GitHub's retention setting now governs **checks, workflow runs, and commit statuses** in addition to **artifacts and logs** (previously runs persisted 400+ days).
  - **Default:** 90 days across all repositories.
  - **Public repos** (`ansible`, `Rubbley`, `cosmicparade`, `agent-factory`): configurable **1–90 days** (hard ceiling: 90 days).
  - **Private repos** (`fiber`, `fiber-ideas`): configurable **1–400 days**.
  - Individual workflows may set shorter `retention-days` on `actions/upload-artifact` (e.g., `fiber` `agent-merge-batch` = 3 days; `ansible` `sim-core-wasm` = 7 days).
- **Gemini Interactions API:** Paid tier = **55 days** (configurable 7/14/28/55 days); Free tier = **1 day**.
- **GitHub PRs, Issues, and Comments:** Retained indefinitely (until explicitly deleted)—making PR/issue markers and closed metrics issues the only long-lived GitHub-native history beyond 90 days.

### 4.3 PR Provenance, Result Blocks, and Quality Markers Across Snack Pack Games Repos

Audit of all 5 active game/tool repos plus `agent-factory`:

| Repo | Visibility | `.agent-factory/` | PR Provenance / Result Marker | Triage / Merge / Quality Markers | Ready-Queue Conventions |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **`agent-factory`** | Public | Examples only | `<!-- agent-factory:result {...} -->` (contract) & `<!-- agent-provenance v1 routine=interactive -->` | `<!-- agent-factory-check -->` & `<!-- agent-factory-plan -->` comments | 5 canonical labels + `wayfinder:*` |
| **`ansible`** | Public | **Yes** (`gemini-interactions`) | *None in PR bodies yet* (branches `feat/<n>-*`) | `<!-- pr-triage v1 sha=... verdict=... rule=... -->`, `merge:low-risk`/`high-risk` | `ready-for-agent` + `wayfinder:research\|task` + native `blocked_by` (`check_factory_queue.py`) |
| **`fiber`** | **Private** | No | `<!-- agent-provenance v1 routine=<scheduled\|fixup\|wayfinding\|pr-triage\|interactive> prompt_sha=<sha> -->` + `agent-authored` label | `pr-triage v1`, `pr-fixup v1`, `human-fix v1`, `regression-source v1`, `agent-merge batch-suspect/failed`, `factory-metrics v1` | `ready-for-agent` + native `blocked_by` + `wayfinder:*` (split across `fiber` + private `fiber-ideas`) |
| **`fiber-ideas`** | **Private** | No | None (ideation repo) | None | `wayfinder:map`, `wayfinder:parked` (cross-repo `blocked_by` edges into `fiber`) |
| **`Rubbley`** | Public | No (porting from `fiber`, ref `#1`) | `<!-- agent-provenance v1 routine=<pickup\|fixup\|wayfinding\|pr-triage\|interactive> prompt_sha=<sha> -->` + `agent-authored` label | `human-fix v1` (adds `feel-miss`), `regression-source v1`; `pr-triage`/`agent-merge`/`factory-metrics` planned | `ready-for-agent` + `needs-human-validation` + `wayfinder:*` + native `blocked_by` |
| **`cosmicparade`** | Public | No | *None yet* (only `Claude <noreply@anthropic.com>` commit author) | None | `ready-for-agent` + `wayfinder:*` |

**Exact marker schemas to support:**
- `<!-- agent-factory:result <JSON> -->` (`internal/prcheck/prcheck.go:48-75`): `{automation, prompt_sha256, model, done_when: [{criterion, met, evidence}], verify: [{name, exit_code}], artifacts: {key: val}}`.
- `<!-- agent-provenance v1 routine=<val> [prompt_sha=<sha>] -->` (`fiber/scripts/human_fix.py:27,71-85`, `Rubbley/docs/agents/human-fix.md:59-70`, [`agent-factory#10`](https://github.com/snackpackgames/agent-factory/issues/10)): normalize legacy `routine=scheduled` → `pickup`; canonical enum `{pickup, fixup, wayfinding, pr-triage, interactive}`.
- `<!-- pr-triage v1 sha=<sha> verdict=<low-risk|high-risk> rule=<ID|PASS> -->` (posted by `snackpack-triage[bot]` on `fiber`/`Rubbley` or `github-actions[bot]` on `ansible`).
- `<!-- pr-fixup v1 from=<sha> [to=<sha>] [prompt_sha=<sha>] rule=<RULE> outcome=<pushed|gave-up|needs-human> -->`.
- `<!-- human-fix v1 kind=<kind> severity=<nit|would-ship-bug|blocked-merge> [via=#<pr>] [sha=<sha>] -->`.

### 4.4 Ready-Queue & Blocker State
- `GET /repos/{owner}/{repo}/issues?state=open&labels=ready-for-agent` (filter out items with `"pull_request"` key): returns `number`, `title`, `assignees[]`, `labels[]`, `created_at`, `updated_at`, and `issue_dependencies_summary.blocked_by` (integer count of **open** blockers—`0` means unblocked/startable!).
- For blocker details or cross-repo blockers (`fiber` ↔ `fiber-ideas`), call `GET /repos/{owner}/{repo}/issues/{n}/dependencies/blocked_by`.
- Detecting **"stuck" issues**: an open `ready-for-agent` issue with `assignees.length > 0`, no linked open PR, and `updated_at` older than a threshold (e.g., 2–6 hours)—which directly informs the safe-action seam ("unassign stuck issue").

---

## 5. Rate Limits & Polling Budget for Multi-Repo Aggregation

**Primary sources:**
- [Rate limits for the REST API — GitHub Docs](https://docs.github.com/rest/using-the-rest-api/rate-limits-for-the-rest-api)
- [Rate limits and query limits for the GraphQL API — GitHub Docs](https://docs.github.com/en/graphql/overview/rate-limits-and-query-limits-for-the-graphql-api)
- [Best practices for using the REST API (ETags / conditional requests) — GitHub Docs](https://docs.github.com/rest/guides/best-practices-for-using-the-rest-api)
- [REST API endpoints for search — GitHub Docs](https://docs.github.com/rest/search/search)

### 5.1 GitHub API Quotas

| Auth Mechanism | Primary REST Limit | Primary GraphQL Limit | Cross-Repo (Public + Private)? | Notes |
| :--- | :--- | :--- | :--- | :--- |
| **GitHub App Installation Token** (org-installed) | **5,000 req/hr** base (+50/repo >20 repos, +50/user >20 org users; cap **12,500**; **15,000** on GHEC) | **5,000 pts/hr** base (scales to **12,500**; **10,000** on GHEC) | **Yes** — single installation covers selected/all org public + private repos | Dedicated quota isolated from any maintainer's personal PATs; 1-hour short-lived tokens |
| **Fine-Grained PAT** | **5,000 req/hr** (shared across all PATs & user-to-server apps for that user) | **5,000 pts/hr** (shared with user) | **Yes** — within a single resource owner (org) | Tied to one human account; shares quota with local `gh` CLI and other user tokens |
| **`GITHUB_TOKEN` (Actions)** | **1,000 req/hr per repo** | **1,000 pts/hr per repo** | **No** — strictly current repository only | Cannot aggregate across `fiber` + `fiber-ideas` + `ansible` + `Rubbley` (seen in `fiber/scripts/factory_metrics.py:100-102`) |

**Shared secondary rate limits (REST + GraphQL combined):**
- Max **100 concurrent requests** across REST and GraphQL.
- Max **900 REST points/min** (`GET`/`HEAD`/`OPTIONS` = 1 pt; `POST`/`PATCH`/`PUT`/`DELETE` = 5 pts) and **2,000 GraphQL points/min**.
- Max **90s CPU time per 60s** real time (max 60s for GraphQL).
- Max **80 content-creating requests/min** and **500/hr** (relevant to safe write actions).
- **Search API (separate bucket):** **30 req/min** (issues/PRs/commits), **10 req/min** (code search), max 1,000 results, 256-char query limit, max 5 boolean operators. Avoid Search API for routine polling.

### 5.2 Budget Reality Check (6–10 Repos)
- **Conditional requests (`ETag` / `If-None-Match`):** Authenticated `GET` requests returning `304 Not Modified` do **not** consume primary rate limit. Keep query parameters and sort orders stable (avoid `sort=updated` on paginated lists) to maximize 304 hit rates.
- **Estimated steady-state cost (6 repos: `agent-factory`, `ansible`, `Rubbley`, `cosmicparade`, `fiber`, `fiber-ideas`):**
  - Per-repo poll (workflow runs page 1, open PRs, open `ready-for-agent` issues, open `wayfinder:map` issues): ~4–5 REST calls/repo = **24–30 calls per sweep**.
  - Even polling every 5 minutes without webhooks = 288–360 calls/hr worst case (typically <50 counted calls/hr with `ETag` caching)—under **8%** of a single GitHub App installation's 5,000 req/hr budget.
  - **What blows up the budget (avoid!):** Naively fetching `/jobs` and `/issues/{n}/comments` for every historical run/PR on every refresh (as `fiber`'s weekly `factory_metrics.py` does: ~1,000 calls per monthly sweep). Completed workflow runs, merged PRs, and completed Gemini interactions are **immutable**—fetch their jobs/artifacts/usage once and cache them.
  - **Webhooks (`workflow_run`, `pull_request`, `issues`, `issue_comment`):** Eliminates polling lag for live status updates and further cuts REST usage if the dashboard has a server/worker backend.

---

## 6. Auth & Permission Boundaries (Public + Private Repos + Provider Secrets)

**Primary sources:**
- [Permissions required for fine-grained PATs](https://docs.github.com/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)
- [REST API Best Practices (404 vs 403 on private repos)](https://docs.github.com/rest/guides/best-practices-for-using-the-rest-api)
- [Workflow dispatch permissions](https://docs.github.com/rest/actions/workflows) & [Artifact download permissions](https://docs.github.com/rest/actions/artifacts)

### 6.1 Least-Privilege GitHub App Permission Matrix

| Capability | GitHub App Repository Permission | Endpoints Covered | Needed in v1 (Read-Only)? |
| :--- | :--- | :--- | :--- |
| Repo metadata & visibility | `Metadata: read` (mandatory) | `GET /repos/{owner}/{repo}` | **Yes** |
| Actions runs, jobs, artifacts, logs | `Actions: read` | `GET /actions/workflows`, `/actions/runs`, `/jobs`, `/artifacts`, `/logs` | **Yes** |
| Read `.agent-factory/` & workflow YAML | `Contents: read` | `GET /contents/.agent-factory/...`, `/.github/workflows/...` | **Yes** |
| Ready-queue, dependencies, PR/issue comments | `Issues: read` | `GET /issues`, `/dependencies/blocked_by`, `/issues/{n}/comments` | **Yes** |
| Agent PRs, reviews, provenance/result blocks | `Pull requests: read` | `GET /pulls`, `/pulls/{n}/reviews` | **Yes** |
| CI & `pr-triage` commit status | `Checks: read`, `Commit statuses: read` | `GET /commits/{ref}/check-runs`, `/commits/{ref}/status` | **Yes** |
| Manual workflow dispatch / cancel / rerun | `Actions: write` | `POST /actions/workflows/{id}/dispatches`, `/runs/{id}/cancel`, `/rerun` | **No** (v2 write seam) |
| Unassign stuck issues / edit triage labels | `Issues: write` | `DELETE /issues/{n}/assignees`, `POST/DELETE /issues/{n}/labels` | **No** (v2 write seam) |
| Code push / PR merge | `Contents: write`, `Pull requests: write` | *(Out of scope for dashboard)* | **Never** |

### 6.2 Mixed Public + Private Visibility & Secret Isolation Constraints
1. **Never query GitHub or Gemini directly from the browser:** Private repo data (`fiber`, `fiber-ideas`), GitHub App private keys, and project-wide `GEMINI_API_KEY` credentials must stay behind a server-side/worker boundary (or pre-built private snapshot pipeline) gated by maintainer authentication (e.g., GitHub OAuth checked against `snackpackgames` org membership or allowlist).
2. **Watch for silent `404`s on private repos:** GitHub returns `404 Not Found` (not `403`) for private repos or missing permissions—and Search API silently omits inaccessible repos without error. The dashboard collector must explicitly verify installation repo coverage (`GET /installation/repositories`) and flag partial visibility instead of silently showing "0 runs" for `fiber`.
3. **Provider key scoping:** Gemini API keys are project-scoped (not read-only), and Claude routine `/fire` tokens are single-routine write-only (`sk-ant-oat01-...`). Keeping read-only v1 strictly separated from write credentials—or gating write actions behind an explicit authenticated maintainer session + CSRF/audit log—prevents credential blast radius.

---

## 7. Concrete Takeaways for Downstream Map Tickets

- **For [#25] (Normalized Run & Repo Status Data Model):**
  - Model two distinct run provenance tiers: **Directly Observed Runs** (`gemini-triggers`, `gemini-interactions`, `claude-code-action`) vs. **Side-Effect-Inferred Runs** (`claude-code-schedule`, observed only via PRs/comments/commits unless API-fired).
  - Plan a small, provider-agnostic **`agent-factory` run receipt JSON** (uploaded as a GitHub Actions artifact or emitted via `action.yml`) for `gemini-interactions` and `claude-code-action` so `interaction_id`, `status`/`subtype`, token `usage`, `total_cost_usd`, `automation`, and `prompt_sha256` are machine-readable without log scraping.
  - Normalize both `<!-- agent-factory:result ... -->` and `<!-- agent-provenance v1 ... -->` (aliasing `scheduled` → `pickup`) plus `pr-triage v1` / `pr-fixup v1` / `human-fix v1`.
- **For [#26] (Private Hosting, Auth & Token Boundary):**
  - Favor an **org-installed GitHub App** (read-only permissions in v1; separate write elevation or second App for v2 safe actions) over a personal PAT so `fiber`, `fiber-ideas`, `ansible`, `Rubbley`, `cosmicparade`, and `agent-factory` aggregate cleanly under a dedicated 5,000+ req/hr quota.
  - Because GitHub Actions runs expire after 90 days (Oct 2026 policy) and Gemini interactions expire after 55 days (Paid) / 1 day (Free), decide in [#25]/[#26] whether a small persistent store (or immutable snapshot cache) is needed to preserve history and avoid re-fetching job/comment details.
- **For [#27] (Interactive UI Prototype):**
  - Represent `claude-code-schedule` honestly (config + last observed GitHub activity + deep link to `claude.ai/code/routines`, explicitly distinguishing "no GitHub output" from "confirmed failure").
  - Surface pre-flight idle skips (like `ansible`'s `$0 skip`) separately from real agent runs so success rates and run counts aren't inflated by empty-queue skips.
