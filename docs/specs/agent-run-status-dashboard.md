# Agent Run Status Dashboard — Build-Ready Specification (v1)

> **Status:** Build-ready (Wayfinder map [#21](https://github.com/snackpackgames/agent-factory/issues/21) resolved)  
> **Schema Version:** `observability/v1`  
> **Milestone:** [Agent Run Status Dashboard v1](https://github.com/snackpackgames/agent-factory/milestone/4)

## 1. Purpose, Scope & References

This specification defines the v1 **private maintainer web dashboard** and supporting CLI/`action.yml` telemetry contracts inside `snackpackgames/agent-factory`. It provides an **Org Roll-Up** and **Per-Repo Views** of autonomous agent runs across all 4 `agent-factory` providers (`gemini-triggers`, `gemini-interactions`, `claude-code-schedule`, `claude-code-action`) plus GitHub Actions, **Merge Gate**, **Ready Queue**, and private-repo Actions budget signals.

### v1 Focus & Out-of-Scope Boundary

- **v1 primary job:** 10-second daily operational triage (*did scheduled runs succeed, is anything broken/stuck/awaiting review, and are we approaching token or private Actions caps?*) behind private maintainer authentication, shipping read-only observability + live read-only **On-Demand Diagnostic**s + contextual GitHub deep links, with an authenticated write seam (`ACTIONS_ENABLED=false`) ready for post-v1 **Safe Action**s.
- **Explicitly out of scope for v1:**
  - Browser editing of `.agent-factory/*.yaml`, prompts, cron schedules, or `enabled` flags (Git remains the single source of truth).
  - In-dashboard PR review, diffing, or merging (auto-merge stays in repo workflows).
  - Public/unauthenticated status pages.
  - Raw streaming terminal log viewers (show structured diagnostics + `inspect` drawer and deep-link to native logs).
  - Weekly retrospective/quality analytics (`factory-metrics` replacement — v1 links to existing metrics issues where present).
  - Proactive outbound alerting (Slack/Discord/issue notifications — v1 is pull-only).
  - Historical retention beyond GitHub Actions (90d) / Gemini (55d Paid) native windows (v1 caches up to 30d).

### Canonical Companion Documents

- **Domain vocabulary:** [`GLOSSARY.md`](../../GLOSSARY.md) — all code identifiers, docs, and UI labels must align with canonical terms.
- **Architectural Decision Records (rationale):**
  - [ADR 0001 — Hybrid Central Collector and Normalized Observability Model](../adr/0001-hybrid-collector-and-normalized-observability-model.md)
  - [ADR 0002 — Dashboard Runtime, Auth, and Credential Boundary](../adr/0002-dashboard-runtime-auth-and-credential-boundary.md)
  - [ADR 0003 — Dashboard Packaging, Zero-Node Embedded UI, and Container Volume Ownership](../adr/0003-dashboard-packaging-and-zero-node-embedded-ui.md) *(PR [#45](https://github.com/snackpackgames/agent-factory/pull/45))*
- **Upstream API research:** [`docs/research/22-run-signals-apis-and-limits.md`](../research/22-run-signals-apis-and-limits.md)
- **Validated interactive UI prototype:** branch [`prototype/27-dashboard-ui-mockup`](https://github.com/snackpackgames/agent-factory/tree/prototype/27-dashboard-ui-mockup/prototypes/27-dashboard-ui-mockup)

---

## 2. Go Module, Package Boundary & Schema Lockstep

All implementation must preserve `AGENTS.md` invariants:

- **Zero extra Go dependencies:** `go.mod` remains strictly Go 1.24 stdlib + `gopkg.in/yaml.v3`. RS256 JWT signing/verification, HMAC-SHA256 cookies, JWKS verification, `archive/zip` receipt parsing, and atomic filesystem storage are implemented in pure stdlib.
- **Strict CLI vs. Dashboard package split:**
  - `internal/observability/` — lean shared contracts (`observability/v1` structs, enum constants, secret/token/PEM/URL-userinfo redactor, `error_summary` sanitizer, Gemini `inspect` sanitizer, and pure `BuildOrgRollup` fold). Imported by both `cmd/agent-factory` and `cmd/agent-factory-dashboard`.
  - `internal/dashboard/{registry,store,collector,auth,server,ui}` — dashboard-only packages imported solely by `cmd/agent-factory-dashboard`.
  - A dedicated Go boundary test verifies `cmd/agent-factory` **never** transitively imports `internal/dashboard/...`, keeping `action.yml` source builds fast and lean.
- **4 new bijectively lockstepped JSON Schemas under `schemas/`** (checked by `jq empty` in CI and Go reflection tests modeled on `TestJSONSchemasMatchGoDSLTypes`):
  1. `schemas/observability-v1.schema.json` — consolidates `RepoSnapshot`, `OrgRollup`, `Run`, `ObservedSideEffect`, `AutomationStatus`, `QueueState`, `SourceSyncState`, `UsageTelemetry`, `ActionDescriptor`, and `ActionAuditEntry` via `$defs`.
  2. `schemas/run-receipt.schema.json` — allowlist-only CI **Run Receipt**.
  3. `schemas/factory-status.schema.json` — `agent-factory status --json` `FactoryStatus`.
  4. `schemas/dashboard-registry.schema.json` — `dashboard.yaml` (**Dashboard Registry**).

---

## 3. Normalized Data Model (`observability/v1`) & Health Rules

### 3.1 Canonical Enums & Entity Boundaries

- **Canonical 6-state `Run Outcome`:** `running`, `succeeded`, `idle_skipped`, `incomplete`, `failed`, `cancelled`.
- **Orthogonal `Cron Delay`:** Recorded as elapsed delay past the declared cron tick (flagged inline at `> 15m`; contributes to `Degraded` at `> 60m`), never overloaded as a failure outcome.
- **Strict `Run` vs. `ObservedSideEffect` separation:**
  - **`Run`** models *only* directly observed executions (`gemini-triggers`, `gemini-interactions`, `claude-code-action`), always carrying a non-null `Run Outcome` and an immutable attempt-scoped composite ID:
    - GitHub Actions: `gh:<owner>/<repo>:<run_id>:<run_attempt>` (with optional `previous_attempt_id`; `AutomationStatus` health evaluates the latest attempt while preserving earlier attempts in the timeline).
    - Gemini Triggers: `gemini-trigger:<trigger_id>:<execution_id>`.
  - **`ObservedSideEffect`** (`id: gh-effect:<owner>/<repo>:<kind>:<subject_id>`, kinds: `pr_opened`, `pr_fixup_comment`, `issue_comment`, `commit`) models inferred GitHub footprints of **Side-Effect-Only Automation**s (`claude-code-schedule`) with **no `Run Outcome`**. Side effects never inflate run tallies, interleave into the per-repo timeline via a tagged union, and are suppressed when already correlated to a direct `Run`.
- **`AutomationStatus` identity:** Keyed 1:1 by `(repo, automation_name, provider_name)` matching `ProviderBinding` fan-out.
- **Billing-aware `UsageTelemetry`:**
  - `{ input_tokens, cached_tokens, output_tokens, thought_tokens, total_tokens, per_model? }`
  - `cost_usd: { amount, basis: "price_table_estimate" | "sdk_estimate" | "subscription_na" | "unobserved", billing_mode: "api_payg" | "subscription" | "unknown" }`
  - `OrgRollup` keeps `estimated_api_usd` strictly separate from `estimated_subscription_equiv_usd` and surfaces `unmeasured_runs` so missing receipts never render as `$0.00`.

### 3.2 `Repo Health`, Thresholds & Pure `Org Roll-Up` Fold

`BuildOrgRollup(snapshots []RepoSnapshot, now time.Time, opts RollupOptions) OrgRollup` is a pure, deterministic, zero-I/O function.

- **`Repo Health` precedence:**
  1. **`broken` (Red):** Any automation auto-paused (`consecutive_failure_count` or GitHub `disabled_inactivity`), latest non-skipped run `failed`, private-repo Actions minutes `>= 90%` projected or `>= 85%` actual MTD, or GitHub App access/`404` error (`access_error`).
  2. **`degraded` (Amber):** Latest non-skipped run `incomplete`, any **Stuck Issue**, any **Side-Effect-Only Automation** in **Quiet (Unobserved)**, agent PR untriaged `> 24h`, `pr-fixup` `gave-up`/`needs-human`, or severe `Cron Delay` (`> 60m`) on the latest scheduled run.
  3. **`healthy` (Green):** Active runs `succeeded` or cleanly `idle_skipped`, no broken/degraded conditions, budget healthy.
  4. **`auxiliary` / `paused` (Neutral):** Tracked repo declared `role: auxiliary` (**Auxiliary Repo**, excluded from missing-run alarms) or all automations intentionally disabled.
- **Key operational thresholds (configurable overrides in `Dashboard Registry`):**
  - **Stuck Issue:** Open `ready-for-agent` issue with `>= 1` assignee, `0` linked open PRs, and `> 4h` since last update.
  - **Cron Delay:** Inline warning `> 15m`; `Degraded` `> 60m`.
  - **Quiet (Unobserved):** Unblocked `ready-for-agent` work sitting `>= 2` missed expected cron intervals (or `> 24h` when cadence is undeclared) with zero observed GitHub activity.
  - **Private Actions budget:** Summed across **all** completed workflows (`agent_workflow_minutes` + `other_ci_minutes`) on tracked private repos in the current UTC month against org allowance (default `2,000` min/mo). Amber at `75%` projected; Red at `90%` projected or `85%` actual MTD. **Projected-pace alarms are suppressed during the first 48 hours of each UTC month** (actual MTD `%` thresholds still apply).
- **Needs Attention 3-tier ordering:** (1) `Broken / Budget Critical`, (2) `Degraded / Stuck / Quiet / Incomplete`, (3) `Needs Human Review` (normal open `merge:high-risk` PRs surface here without turning `Repo Health` Amber).

---

## 4. CLI & `action.yml` Contracts

### 4.1 `Run Receipt` Emission

- **`agent-factory exec --write-receipt <path>` (`gemini-interactions`):**
  - Atomically writes a schema-valid, redacted `Run Receipt` (`<= 64 KB`) on **every** terminal exit path (`succeeded`, `idle_skipped`, `incomplete`, `failed`, `cancelled`) **before** returning any error.
  - Enforces the 1:1 `--provider` guard when an automation fans out across multiple `gemini-interactions` bindings.
  - On `--respect-enabled` when `enabled: false`: emits `outcome: "idle_skipped"`, `outcome_reason: "disabled_in_config"`, omitting `usage` and `cost_usd`.
  - Traps `SIGINT`/`SIGTERM` (`signal.NotifyContext`), issues a bounded 5s `CancelInteraction`, and atomically writes `outcome: "cancelled"`, `outcome_reason: "cancelled"` before exiting non-zero.
- **Standalone `agent-factory receipt` (works with or without `.agent-factory/` on disk):**
  - `agent-factory receipt from-claude-action --execution-file <path> --out <path>` accepting `--automation`, `--provider`, `--model`, `--prompt-sha`, `--step-outcome <success|failure|cancelled|skipped>`, `--billing-mode <subscription|api_payg|unknown>`, `--branch-name`, repeatable `--pr`, and repeatable `--issue`.
  - **Missing/corrupt `execution_file` fallback:** Emits a valid degraded `Run Receipt` derived from `--step-outcome` (`skipped` → `idle_skipped`, `cancelled` → `cancelled`, `failure` → `failed` with `outcome_reason: "execution_error"`, `cost_usd.basis: "unobserved"`, redacted `error_summary`).
  - `agent-factory receipt write --outcome <...> --outcome-reason <...> --out <path>` for workflows emitting explicit `idle_skipped` receipts.
  - Auto-populates `github` context from `GITHUB_*` and extracts local zero-API `linked_prs`/`linked_issues` from `GITHUB_EVENT_PATH` (`pull_request`, `pull_request_target`, `issues`, `issue_comment`).
- **Allowlist-only public-repo redaction boundary:**
  - Included: `schema_version`, `automation`, `provider`, `provider_type`, `model`, `prompt_sha256`, `github` context, `outcome`, bounded `outcome_reason` (`completed`, `disabled_in_config`, `empty_queue`, `max_total_tokens`, `max_cumulative_tokens`, `max_turns`, `max_budget_usd`, `timeout`, `api_error`, `permission_denied`, `execution_error`, `cancelled`), timestamps/durations, turn/step counts, safe provider IDs, `usage`/`cost_usd` (omitted on `idle_skipped`), `cap_hit` (`{kind, limit, observed}`), `permission_denials` (`[{tool, count}]` only — never raw arguments), `correlation`, and `error_summary` (capped at 512 UTF-8 chars, scrubbed by the shared redactor).
  - Strictly excluded: raw prompts, transcripts/messages, tool inputs/outputs, file diffs, env vars, and raw upstream API error bodies.
- **`action.yml` integration:**
  - Reuses `${RUNNER_TEMP}/agent-factory` when already built for the current action ref.
  - `command: exec` passes `--write-receipt` and uploads with `actions/upload-artifact@v4` using `if: always()` and `continue-on-error: true` (opt-out `upload_receipt: "false"`, `receipt_retention_days` default `30`).
  - Adds `command: receipt` (`from-claude-action` and `write`).
  - Artifact naming: `agent-factory-receipt-<automation>[-<provider>][-<job_slug>]` (sanitized `[a-z0-9_-]`) containing a single file `run-receipt.json`.
  - Exports scalar step outputs `receipt_path`, `run_outcome`, and `interaction_id`.

### 4.2 `agent-factory status --json` & `inspect --json`

- `agent-factory status` remains **GitHub-API-free**; adds `--json`, `--executions <N>` (default `1`), and `--offline`.
- Emits `FactoryStatus` (`schemas/factory-status.schema.json`). On partial provider failure (e.g., Gemini API error), still writes valid JSON to stdout with per-provider `sync_state` (`ok | error | offline`) and redacted `error_summary`, exiting non-zero afterward unless `--offline`.
- `agent-factory inspect --json` uses the exact same `internal/observability` redacting sanitizer as the dashboard's `/api/v1/diagnostics/gemini/...` endpoint.

---

## 5. Hybrid Central Collector & Atomic `DATA_DIR` Persistence

### 5.1 `Dashboard Registry` & `.agent-factory/` Overlay

- Loaded from `DASHBOARD_CONFIG_PATH`, validated fail-closed (`KnownFields(true)`) against `schemas/dashboard-registry.schema.json`.
- Declares tracked repos (`active` vs. `auxiliary`), threshold overrides, named `gemini_key_ref` env var references (never literal API keys in YAML), workflow/routine bindings for unmigrated repos (`agent_step_name`/`agent_job_name`, `agent_branch_patterns`, optional commit-author opt-in), fixed `Safe Action` allowlists, and `Viewer`/`Operator` RBAC allowlists.
- When `.agent-factory/` exists on a tracked repo's default branch, discovered automations, schedules, providers, and guardrails merge with registry metadata.

### 5.2 Polling, Ingestion, Correlation & Freshness

- **GitHub App client (pure stdlib):** RS256 App JWT signing + installation token minting. `readClient` requests explicitly read-only `permissions` (`metadata`, `actions`, `contents`, `issues`, `pull_requests`, `checks`, `statuses` = `read`). `writeClient` is instantiated *only* when `ACTIONS_ENABLED=true` (single-repo, single-permission downscoping). Uses `If-None-Match` `ETag` caching via `RunCache`.
- **ZIP `Run Receipt` ingestion:** Discovers artifacts strictly via prefix `agent-factory-receipt-`; enforces single-entry `run-receipt.json`, path-traversal rejection, **128 KB uncompressed zip-bomb cap**, and allowlist-only JSON decoding.
- **Outcome fallback without receipts:** GitHub Actions `conclusion == "skipped"` → `idle_skipped`, or registry `agent_step_name`/`agent_job_name` step/job `conclusion == "skipped"` on a succeeded workflow → `idle_skipped`. `incomplete` comes strictly from receipts or Gemini status.
- **`Merge Gate` provenance matcher (ordered):** (1) `<!-- agent-factory:result {...} -->`, (2) `<!-- agent-provenance v1 ... -->` (normalizing `routine=scheduled` → `pickup`; excluding `routine=interactive` from autonomous alarms), (3) `agent-authored`/`merge:low-risk`/`merge:high-risk` labels, (4) `guardrails.branch_root` or `agent_branch_patterns`, (5) opt-in commit-author fallback.
- **Run-to-PR/Issue correlation:** Exact-first (`Run Receipt`, Actions event target, `(automation, prompt_sha256)`), falling back to `[run.started_at, run.completed_at + 5m]` branch/automation matching (`correlation_confidence: "inferred"`). Unmatched agent footprints emit as `ObservedSideEffect`s (falling back to `unattributed` rather than dropping).
- **Cross-repo `Ready Queue` blockers:** Lazily calls `dependencies/blocked_by` only when `issue_dependencies_summary.blocked_by > 0`, embedding resolved `blockers[]` (`repo`, `number`, `title`, `state`, `url`, `is_cross_repo`, `is_tracked_repo`) inside `RepoSnapshot`.
- **Gemini `GET`-only transport guard:** Named `gemini_key_ref` clients wrap a custom `http.RoundTripper` rejecting any non-`GET` HTTP method whenever `ACTIONS_ENABLED=false`.
- **Freshness & partial failures:** 5-minute background sweep, 15-minute stale threshold, 1-per-repo-per-30s manual refresh cap. Per-source `SourceSyncState` (`github_actions`, `github_queues`, `github_config`, `gemini_triggers`, `receipt_artifacts` → `ok | stale_cache | error | not_configured`) serves `stale_cache` on transient errors and marks `Repo Health = broken (access_error)` on `404` or missing repo in `/installation/repositories`.

### 5.3 Atomic `DATA_DIR` Store (`internal/dashboard/store/`)

- Narrow interfaces: `SnapshotStore`, `RunCache` (30-day pruning of terminal runs, parsed receipts, job billed minutes, `ETag`s), and `ActionAuditStore` (append-only monthly `audit/actions-YYYY-MM.ndjson`).
- Pure-stdlib atomic writes (`tmp` → `Write` → `Sync` → `Close` → `os.Rename`) with per-key mutexes and Windows-safe overwrite/cleanup semantics.

---

## 6. Dashboard Binary, Auth, HTTP API & Read-Only v1 Seam

### 6.1 `cmd/agent-factory-dashboard` CLI & Lifecycle

- Subcommands:
  - `serve`: `--config` / `DASHBOARD_CONFIG_PATH`, `--listen` / `DASHBOARD_LISTEN_ADDR` (default `:8080`), `--data-dir` / `DATA_DIR`, `--ui-dir`, `--dev-auth-user` / `DEV_AUTH_USER`, `--offline` (disables live polling for local fixture UAT).
  - `validate [--check-env]`: fail-closed schema validation + required env var check without printing secret values.
  - `version`: prints `agent-factory-dashboard <version>`.
- Loads cached `RepoSnapshot`s from `DATA_DIR` on startup and starts initial sync asynchronously so `GET /healthz` (`200 {"status":"ok"}`, zero metadata) is immediately ready. `SIGINT`/`SIGTERM` drains HTTP + collector for up to 15s; structured JSON logs go to `stderr` via stdlib `log/slog` with secret redaction.

### 6.2 Pluggable `Authenticator` & RBAC

Every authenticated request resolves to `Principal{Subject, GitHubLogin, Role}` (`viewer` | `operator`):

- **`github_oauth` (portable default):** Identity-only GitHub OAuth (zero repo scopes), `/auth/github/login`, `/auth/github/callback`, `/auth/logout`, 12-hour max-lifetime HMAC-SHA256 `HttpOnly; Secure; SameSite=Lax` cookie, re-checking the `@github_login → role` allowlist on every request for immediate revocation.
- **`cloudflare_access`:** Pure-stdlib RS256 verification of `Cf-Access-Jwt-Assertion` against cached Cloudflare JWKS, configured `aud`, `iss`, and `exp`, mapping `email → {github_login, role}` on every request (failing closed against direct origin hits).
- **Loopback dev bypass:** `--dev-auth-user` refuses to start unless `DEV_AUTH_ALLOW=true` **and** bind address is loopback (`127.0.0.1`, `localhost`, `::1`); surfaces `auth_mode: "dev_bypass"` in `/api/v1/me`.

### 6.3 HTTP Endpoints, Security Headers & Read-Only Write Seam

- `GET /healthz` — unauthenticated, strictly `{"status":"ok"}`.
- `GET /api/v1/me` — authenticated principal, `role`, `auth_mode`, `actions_enabled`.
- `GET /api/v1/rollup?window=24h|7d` — `OrgRollup`.
- `GET /api/v1/repos/{owner}/{repo}?window=24h|7d|14d|30d` — `RepoSnapshot`.
- `POST /api/v1/repos/{owner}/{repo}/refresh` — rate-limited 1/repo/30s (`429` + `Retry-After`).
- `GET /api/v1/diagnostics/gemini/{owner}/{repo}/{interaction_id}` — read-only `On-Demand Diagnostic` (`Viewer` + `Operator`).
- **Headers on all `/api/*`:** `Cache-Control: private, no-store`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, strict CSP (`default-src 'self'; script-src 'self'; style-src 'self'`).
- **CSRF on all non-`GET` `/api/*`:** Same-origin `Origin`/`Sec-Fetch-Site` + `X-Requested-With: agent-factory-dashboard`.
- **Read-only v1 `actions[]` seam:** Actionable items attach `actions[]` with `mode: "deep_link"` whenever `ACTIONS_ENABLED=false`. Write execution endpoints hard-fail `403` unless `ACTIONS_ENABLED=true` and `RequireOperator` passes; post-v1 `Safe Action` contracts (manifest allowlist, fixed default-branch dispatch inputs, live preconditions, `409` concurrency/cooldown, `Idempotency-Key`, Red-budget override, `Action Audit Entry`) remain strictly modeled in types/middleware.

---

## 7. Zero-Node Embedded UI (`A+C Minimal`) & Local UAT Fixture

- **Assets (`internal/dashboard/ui/assets/`):** Modular vanilla ES modules (`*.js`), CSS (`*.css`), and `index.html` embedded via `//go:embed assets/*` with optional `--ui-dir` runtime override. Served under `/assets/*` with startup-computed `ETag` + `Cache-Control: no-cache` (`304 Not Modified`), SPA fallback to `index.html` for `/` and `/repos/*`, and **zero** inline `<script>`, `<style>`, or `on*=` attributes.
- **Validated `A+C Minimal` hierarchy:**
  1. **Sticky top bar:** Clickable repo jump pills with `Repo Health` dots, inline Private Actions MTD/projected progress meter (`actual/limit` + `%p`, breakdown tooltip on hover), `24h`/`7d` toggle, refresh control, and visible `DEV AUTH BYPASS` banner when `auth_mode == "dev_bypass"`.
  2. **`Org Roll-Up`:** Single unified 3-tier **Needs Attention** card (capped at 5 rows/tier with `+N more`) above a single-line **Per-Repo Health Table** (`Repository`, `Health`, `Runs`, `Ready Queue`, `Merge Gate`, `Burn`).
  3. **Per-Repo View (vertical `Stack`):** Compact header strip → single-row **Automations table** → 2-column **Live Work Queues** (`Merge Gate` | `Ready Queue` with short rule codes, CI dots, age, `Stuck Issue` badge, cross-repo blocker pills) → interleaved **Runs & Observed Side Effects** timeline (`Idle Skipped` hidden by default behind toggle; `24h`/`7d`/`14d`/`30d`; expandable diagnostics) + slide-over **On-Demand Diagnostic** drawer.
  4. **Copy discipline:** Zero explanatory subtitles, glossary lectures, or disabled "coming soon" buttons.
- **Sanitized local UAT fixture (`examples/dashboard/demo-data/`):** Generic `acme/*` dataset (`acme/api-service`, `acme/game-client`, `acme/design-ideas` as `Auxiliary Repo`) exercising all 4 providers, health states, caps, blockers, and canned `inspect` response; runnable locally with zero API keys via `DEV_AUTH_ALLOW=true go run ./cmd/agent-factory-dashboard serve --config examples/dashboard/dashboard.example.yaml --data-dir examples/dashboard/demo-data --dev-auth-user demo --ui-dir internal/dashboard/ui/assets --offline`.

---

## 8. Container Packaging, Releases & Self-Hosting Templates

- **Root multi-stage `Dockerfile`:** Go 1.24 builder (`CGO_ENABLED=0`) → minimal `alpine` runtime (`ca-certificates`, `tzdata`, `su-exec`, UID/GID `65532:65532`) with a ~10-line entrypoint that fixes `DATA_DIR` ownership *only* when started as UID `0` and drops privileges via `exec su-exec 65532:65532 /usr/local/bin/agent-factory-dashboard "$@"`.
- **`.github/workflows/release.yml` (`v*` tags, `packages: write`):** Publishes multi-arch (`linux/amd64`, `linux/arm64`) GHCR images (`ghcr.io/snackpackgames/agent-factory-dashboard:vX.Y.Z`, `:vX.Y`, `:vX`, `:latest` — no `:main` tag) plus cross-platform standalone binaries and `checksums.txt`.
- **Generic self-hosting templates (`examples/dashboard/` + `docs/dashboard-self-hosting.md`):** `dashboard.example.yaml`, `docker-compose.yml`, `.env.example`, `fly.toml.example`, v1 read-only GitHub App permission checklist, copy-pasteable GitHub App Manifest JSON, and `validate --check-env` guide. Real deployment configs for private orgs stay in a separate private ops repository (never in public `agent-factory`).

---

## 9. Verification Strategy & Mandatory CI Gates

All checks run with zero extra `go.mod` dependencies and must preserve `.github/workflows/ci.yml`'s `>= 75%` Linux statement coverage gate across Linux, macOS, and Windows:

| Layer | Mandatory Verification Gate |
| :--- | :--- |
| **Schema lockstep** | `jq empty schemas/*.json` + Go reflection bijective lockstep tests for all 4 new schemas + `cmd/agent-factory` zero-import boundary test |
| **Fuzzing (5s in CI)** | `FuzzRedactSecrets`, `FuzzParseRunReceiptZIP` (zip-bomb `>128KB`, path traversal, multi-entry, corrupt JSON), `FuzzVerifyAuthTokens` (tampered/truncated JWTs & cookies) |
| **Property tests (`testing/quick`)** | `BuildOrgRollup` invariants (determinism, worst-health monotonicity, `ObservedSideEffect` isolation, 48h projection guard, `Idle Skip` exclusion) + atomic `DATA_DIR` write/reload round-trips |
| **Integration (`httptest`)** | Full 4-provider harness (fake GitHub App/REST/GraphQL + fake Gemini + fake Cloudflare JWKS + temp `DATA_DIR`) covering auth, RBAC, CSRF, `GET`-only Gemini guard, `ETag` `304`, ZIP receipts, cross-repo blockers, private Actions MTD, stale-while-revalidate, `404` → `Broken`, and Windows-safe atomic rename/cleanup |
| **Embedded UI (Go-only)** | `embed.FS` completeness, strict-CSP static scan (zero inline `<script>`/`<style>`/`on*=`), relative ES-module `import` graph check, `/assets/*` `ETag`/`304` + SPA fallback, and `examples/dashboard/demo-data/` schema validation |
| **`action.yml` & `Dockerfile`** | CI exercises `action.yml` `command: receipt` (`from-claude-action` valid + missing-file fallback, `write` `idle_skipped`) and runs `docker build` + non-root `65532:65532` root-volume `/healthz` smoke probe |

---

## 10. Implementation Handoff & Dependency Graph

All v1 work is tracked under milestone **[Agent Run Status Dashboard v1](https://github.com/snackpackgames/agent-factory/milestone/4)**:

| Slice | Issue | Label | Blocked By | Scope |
| :--- | :--- | :--- | :--- | :--- |
| **Slice 1** | [#47](https://github.com/snackpackgames/agent-factory/issues/47) | `ready-for-agent` | *(unblocked)* | 4 lockstep `schemas/*.json`, `internal/observability/`, redactor + `FuzzRedactSecrets`, pure `BuildOrgRollup`, import-boundary test |
| **Slice 2** | [#48](https://github.com/snackpackgames/agent-factory/issues/48) | `ready-for-agent` | `#47` | `exec --write-receipt`, `agent-factory receipt`, `action.yml` upload & `${RUNNER_TEMP}` reuse, `status --json`, `inspect --json`, CI action checks |
| **Slice 3a** | [#49](https://github.com/snackpackgames/agent-factory/issues/49) | `ready-for-agent` | `#47` | `Dashboard Registry` fail-closed loader + pure-stdlib atomic `DATA_DIR` `SnapshotStore`/`RunCache`/`ActionAuditStore` |
| **Slice 3b** | [#50](https://github.com/snackpackgames/agent-factory/issues/50) | `ready-for-agent` | `#49` | Hybrid central collector (GitHub App/REST/GraphQL, ZIP `Run Receipt` + `FuzzParseRunReceiptZIP`, `GET`-only Gemini, 4-provider `httptest` suite) |
| **Slice 4** | [#51](https://github.com/snackpackgames/agent-factory/issues/51) | `ready-for-agent` | `#50` | `cmd/agent-factory-dashboard`, pluggable `Authenticator` + `FuzzVerifyAuthTokens`, `/api/v1/*`, CSRF/`no-store`, read-only `actions[]` seam |
| **Slice 5** | [#52](https://github.com/snackpackgames/agent-factory/issues/52) | `ready-for-agent` | `#51` | Zero-Node embedded `A+C Minimal` UI (`embed.FS`, `ETag`, strict CSP tests) + `examples/dashboard/demo-data/` UAT fixture |
| **Slice 6** | [#53](https://github.com/snackpackgames/agent-factory/issues/53) | `ready-for-agent` | `#51`, `#52` | Root `Dockerfile` (`alpine` + `su-exec`), `release.yml` GHCR/binaries, CI container smoke probe, `examples/dashboard/*`, `docs/dashboard-self-hosting.md` |
| **Ops 1** | [#54](https://github.com/snackpackgames/agent-factory/issues/54) | `ready-for-human` | *(unblocked)* | Provision org read-only GitHub App, Cloudflare Access, and Fly.io app + volume + secrets |
| **Ops 2** | [#55](https://github.com/snackpackgames/agent-factory/issues/55) | `ready-for-human` | `#53`, `#54` | Pre-release local visual UAT, first `v*` release, bootstrap private ops repo, live production UAT |

```mermaid
flowchart LR
  S1["#47 Schemas & observability/v1"] --> S2["#48 CLI/Action Run Receipts & status --json"]
  S1 --> S3a["#49 Registry & DATA_DIR Store"]
  S3a --> S3b["#50 Hybrid Central Collector"]
  S3b --> S4["#51 Dashboard Server, Auth & CLI"]
  S4 --> S5["#52 Zero-Node Embedded UI & Demo Fixture"]
  S4 --> S6["#53 Dockerfile, Releases, CI & Docs"]
  S5 --> S6
  S6 --> H2["#55 Ops Repo, v* Release & Live UAT"]
  H1["#54 Provision GitHub App, CF Access & Fly"] --> H2
```
