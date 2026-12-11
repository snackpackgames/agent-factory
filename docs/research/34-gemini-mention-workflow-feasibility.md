Researched 2026-12-10 for [[Research] @gemini mention workflow feasibility, official Actions, and security parity with @claude](https://github.com/snackpackgames/agent-factory/issues/34).

# Research: `@gemini` Mention Workflow Feasibility, Official Actions, and Security Parity with `@claude`

## 1. Executive Summary & Feasibility Verdict

**Verdict: Viable with custom workflow hardening — NOT drop-in security or capability parity out of the box.**

An interactive `@gemini` mention workflow on GitHub issues and pull requests is **technically feasible today** via Google's official [`google-github-actions/run-gemini-cli`](https://github.com/google-github-actions/run-gemini-cli) action, **provided** Snack Pack Games builds a hardened single-workflow wrapper rather than adopting Google's stock `gemini-dispatch.yml` / `gemini-invoke.yml` templates.

Compared against [`anthropics/claude-code-action@v1`](https://github.com/anthropics/claude-code-action) (`v1.0.296`, deployed in `snackpackgames/fiber` and planned for public `snackpackgames/Rubbley` in [`Rubbley#203`](https://github.com/snackpackgames/Rubbley/issues/203)), `run-gemini-cli` has **six material gaps** that prevent turnkey parity on public repositories (`Rubbley`, `ansible`, `agent-factory`):

1. **No built-in actor write-permission or fork-PR checks inside the action:** `claude-code-action` enforces `admin`/`write` repository permission checks (`getCollaboratorPermissionLevel`), denies bots by default, refuses fork PRs (including comments on fork PRs), and restricts untrusted PR authors **inside its compiled entrypoint before checkout**. `run-gemini-cli/action.yml` performs **none** of these checks; its example `gemini-dispatch.yml` relies on workflow `if:` expressions that allow read/triage `COLLABORATOR`s and **fail to block `issue_comment` triggers on fork PRs**.
2. **Hardcoded `--yolo` with no untrusted-checkout hardening:** `run-gemini-cli/action.yml` hardcodes `gemini --yolo` (`action.yml#L335,L342`) with no input to change approval mode, no base-branch config restoration (`.gemini/`, `GEMINI.md`, `package.json`), no session-file restoration (`GITHUB_ENV`, `GITHUB_PATH`, `.git/config`), and no pinned-branch git push wrappers.
3. **Stock assistant workflows cannot run local tests or push to PR branches:** Google's example `gemini-invoke.yml` and `gemini-plan-execute.yml` disable all local tools (`"tools": { "core": [] }`) and enforce a two-step `@gemini-cli` → `@gemini-cli /approve <comment-url>` flow using Dockerized GitHub MCP (`create_or_update_file` only; `delete_file` pruned). They cannot run repo scripts (`scripts/check.sh`, `scripts/test.sh`, Godot) or commit directly onto an open PR branch without replacing the workflow with local `tools.core` allowlists and custom git plumbing.
4. **Public-repo log and output hygiene gaps:** `run-gemini-cli/action.yml` writes raw `PROMPT`, `RESPONSE`, and failure `STDERR` directly to `$GITHUB_STEP_SUMMARY` with no secret-redaction filter (unlike `claude-code-action`'s `redactSecrets()`), uses a static `<<EOF` heredoc delimiter on `$GITHUB_OUTPUT` (susceptible to output truncation/injection), and lacks prompt-injection input sanitization.
5. **Release-tag drift (`@v0` is 7+ months behind `main`):** The latest release tag [`v0.1.22`](https://github.com/google-github-actions/run-gemini-cli/releases/tag/v0.1.22) (and floating `@v0` at `f77273f`) dates from **2026-04-24**, leaving **10 commits on `main`** unreleased—including `GEMINI_CLI_TRUST_WORKSPACE` updates and the November 19, 2026 security fix [`c8bfcfc`](https://github.com/google-github-actions/run-gemini-cli/commit/c8bfcfc) binding `/approve` to a verified bot plan comment.
6. **No flat-rate subscription OAuth in CI:** `claude-code-action` supports `CLAUDE_CODE_OAUTH_TOKEN` billed against a maintainer's Claude subscription (zero marginal API cost in `fiber` and `Rubbley`). Neither `run-gemini-cli` nor headless `@google/gemini-cli` supports personal Google OAuth / Google AI Pro or Ultra subscriptions in GitHub Actions; CI runs **must** use pay-as-you-go `GEMINI_API_KEY` (unpaid AI Studio free tier is capped at 250 req/day, Flash only) or Google Cloud Vertex AI / enterprise Gemini Code Assist via Workload Identity Federation.

**Alternative options ruled out for interactive `@gemini` parity today:**
- **Gemini Code Assist for GitHub** (`/gemini` GitHub App) is PR-review/comment-only—it cannot work on issues, edit files, run tests, or push commits.
- **`agent-factory exec` (`gemini-interactions`)** runs in Google's remote Antigravity cloud sandbox without a runtime prompt/event injection input, local Godot/runner toolchain inheritance, or interactive PR/comment UX.

---

## 2. Official GitHub Actions & Runtime Options

### 2.1 `google-github-actions/run-gemini-cli` (Official Gemini CLI GitHub Action)

**Primary sources:**
- Repository: [`google-github-actions/run-gemini-cli`](https://github.com/google-github-actions/run-gemini-cli) (Apache-2.0, 2,154 stars, 89 open issues, last commit `07d4f8d` on `2026-11-29`).
- Predecessor [`google-gemini/gemini-cli-action`](https://github.com/google-gemini/gemini-cli-action) is **archived** (`pushed_at: 2025-08-06`).
- Runtime CLI: [`google-gemini/gemini-cli`](https://github.com/google-gemini/gemini-cli) (latest release [`v0.73.0`](https://github.com/google-gemini/gemini-cli/releases/tag/v0.73.0) on `2026-12-08`, installed at runtime from npm `@google/gemini-cli`).

**Version & maintenance status (critical release-tag drift):**
- Latest tagged release: [`v0.1.22`](https://github.com/google-github-actions/run-gemini-cli/releases/tag/v0.1.22) (`f77273f4c914e4bf38440cf36a0369cb64a37489`, published `2026-04-24`). Floating tag `v0` points to the exact same commit `f77273f`.
- `main` is **10 commits ahead** of `v0.1.22` ([compare `v0.1.22...main`](https://github.com/google-github-actions/run-gemini-cli/compare/v0.1.22...main)), including:
  - `f8ccaba` (`2026-04-24`): Modernize example workflows for trust and security (#505)
  - `306fe62` (`2026-04-27`): Use `GEMINI_CLI_TRUST_WORKSPACE` in example workflows (#507)
  - `3ca2577` (`2026-04-27`): Use `@{...}` file injection in example workflows (#511)
  - `c8bfcfc` (`2026-11-19`): `fix(security): bind /approve plan execution to verified comment and prune excess MCP tools` (#541) — adds `scripts/resolve-approved-plan.mjs` and edits `action.yml`
  - `07d4f8d` (`2026-11-29`): `fix: install extensions with non-interactive consent` (#542)
- **Operational implication:** Pinning `@v0` or `@v0.1.22` omits all post-April 2026 security fixes. Any adoption today must pin to an explicit commit SHA on `main` (e.g., `07d4f8d...`) until Google cuts `v0.1.23+`.

**How `action.yml` works ([`action.yml`](https://github.com/google-github-actions/run-gemini-cli/blob/main/action.yml)):**
It is a **composite Bash action** (not a compiled TypeScript/Bun orchestrator like `claude-code-action`) that executes 9 steps:
1. `Validate Inputs` (warnings only—does not fail the step on missing/conflicting auth!).
2. `Sanitize workflow name` (for telemetry).
3. `Configure Gemini CLI` — writes `inputs.settings` verbatim to `.gemini/settings.json` in the workspace (`action.yml#L201-L209`).
4. `Install Custom Commands` — copies `.github/commands/*.toml` from the action into `.gemini/commands/` and updates `.geminiignore` (`action.yml#L211-L221`).
5. `Verify approved plan` — runs `scripts/resolve-approved-plan.mjs --verify` only when `workflow_name == 'gemini-plan-execute'` or prompt starts with `/gemini-plan-execute` (`action.yml#L223-L241`).
6. `Authenticate to Google Cloud` — runs `google-github-actions/auth@v3` when `gcp_workload_identity_provider` is set (`action.yml#L243-L253`).
7. `Install Gemini CLI` — installs `@google/gemini-cli@${GEMINI_CLI_VERSION:-latest}` globally via `npm` (or `pnpm` if `use_pnpm: true`) and optionally installs `inputs.extensions` (`action.yml#L262-L310`).
8. `Run Gemini CLI` — executes `gemini --yolo --prompt "${PROMPT}" --output-format json` (adding `--debug` if `gemini_debug: true`), captures stdout/stderr, writes `GITHUB_OUTPUT` and `GITHUB_STEP_SUMMARY` (`action.yml#L312-L456`).
9. Optional `actions/upload-artifact@v6` (`upload_artifacts: true`) and Dockerized OpenTelemetry collector upload to GCP when WIF is configured (`action.yml#L458-L535`).

**Key inputs & outputs ([`action.yml#L18-L113`](https://github.com/google-github-actions/run-gemini-cli/blob/main/action.yml#L18-L113)):**

| Category | Inputs / Outputs | Notes |
| :--- | :--- | :--- |
| **Auth (Google)** | `gemini_api_key`, `google_api_key`, `use_vertex_ai`, `use_gemini_code_assist`, `gcp_workload_identity_provider`, `gcp_project_id`, `gcp_location`, `gcp_service_account`, `gcp_token_format`, `gcp_access_token_scopes` | Only API key or GCP WIF/Vertex/Enterprise Code Assist; no personal Google OAuth input. |
| **Execution** | `prompt` (default `'You are a helpful assistant.'`), `settings` (JSON written to `.gemini/settings.json`), `gemini_model`, `gemini_cli_version` (default `'latest'`), `extensions`, `use_pnpm` | No `trigger_phrase`, `allowed_bots`, `allow_fork_prs`, `approval_mode`, or `github_token` inputs—GitHub auth must be injected via step `env: GITHUB_TOKEN`. |
| **Telemetry / Debug** | `gemini_debug` (default `false`), `upload_artifacts` (default `false`), `workflow_name`, `github_pr_number`, `github_issue_number` | `gemini_debug: true` streams full stdout/stderr to public logs. |
| **Outputs** | `summary` (`.response` from JSON stdout or raw stdout fallback), `error` (`.error` JSON or raw stderr) | Written via static `<<EOF` delimiter (`action.yml#L379-L394`). |

**Supported models ([`gemini-cli/docs/cli/model.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/model.md), [`docs/get-started/gemini-3.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/get-started/gemini-3.md), [`docs/cli/cli-reference.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/cli-reference.md)):**
- Passed via `gemini_model` input → `GEMINI_MODEL` env var (equivalent to `gemini -m`).
- **Aliases:** `auto` (default; routes complex prompts to Pro and simple prompts to Flash), `pro` (`gemini-2.5-pro` or `gemini-3-pro-preview`), `flash` (`gemini-2.5-flash`), `flash-lite` (`gemini-2.5-flash-lite`).
- **Concrete Gemini 3 / 2.5 model IDs:** `gemini-3.1-pro-preview` (rolling out), `gemini-3-pro-preview`, `gemini-3-flash-preview`, `gemini-2.5-pro`, `gemini-2.5-flash`, `gemini-2.5-flash-lite`. Note that `--model` / `GEMINI_MODEL` does **not** override sub-agent models (`docs/cli/model.md`).

### 2.2 Gemini Code Assist for GitHub (Managed GitHub App)

**Primary sources:** [Google Developers — Review GitHub Code / Gemini Code Assist on GitHub](https://developers.google.com/gemini-code-assist/docs/review-github-code) & [Quotas for Gemini Code Assist](https://developers.google.com/gemini-code-assist/resources/quotas).

- Supports `/gemini`, `/gemini review`, `/gemini summary`, and `/gemini help` commands in **PR comments** (plus automatic review on PR open).
- Baseline quota of ≥100 PR reviews/day per installation, tracked independently from IDE quotas.
- **Why it does not provide `@claude` parity:** It is strictly a **PR review and Q&A comment bot**. It cannot run on GitHub issues, cannot edit repository files, cannot execute build/test scripts (like `scripts/check.sh` or Godot tests), cannot read CI job logs, and cannot push commits or open branches.

### 2.3 Alternative Path: `agent-factory exec` (`gemini-interactions`) from `issue_comment`

**Primary sources:** [`action.yml`](../../action.yml), [`cmd/agent-factory/main.go#L720-L907`](../../cmd/agent-factory/main.go#L720-L907), [`internal/config/providers.go`](../../internal/config/providers.go), [`docs/research/22-run-signals-apis-and-limits.md`](22-run-signals-apis-and-limits.md), and live deployment in `snackpackgames/ansible` (`.agent-factory/factory.yaml` & `.github/workflows/agent-factory.yml`).

- `agent-factory exec` invokes Google's Gemini Interactions API (`POST /v1beta/interactions` with `agent: antigravity-preview-09-2026`, `background: true`, `store: true`, timeout up to `3600s`) inside a **Google-managed cloud sandbox** with stored server-side credentials (`github-*-pat` / `github-*-git`), hard `max_total_tokens` caps, and client-side `max_cumulative_tokens` cancellation.
- **Why it is NOT a drop-in `@gemini` mention workflow today:**
  1. **No runtime prompt or event context injection:** `agent-factory exec <automation>` renders a static automation prompt from `.agent-factory/automations/*.yaml` (`cmd/agent-factory/main.go:784`); neither the CLI nor `action.yml` accepts dynamic issue/PR/comment text or runtime template variables.
  2. **Remote cloud sandbox ≠ GitHub Actions runner:** In `fiber` and `Rubbley`, `@claude` inherits the runner's pre-installed Godot 4.7.2 + `godot-import` workspace (`fiber/.github/workflows/claude.yml`). `gemini-interactions` executes remotely on Google's sandbox, so it cannot run runner-provisioned toolchains unless those toolchains are installed inside the managed sandbox bootstrap.
  3. **No interactive GitHub mention UX:** No built-in mention parser, no live tracking comment creation/updates, no fork-PR / collaborator-permission gate, and no PR-branch checkout/push guardrails (though its remote credential boundary *would* isolate secrets from untrusted checkout code if extended later).

---

## 3. Feature Parity Comparison vs. `anthropics/claude-code-action@v1`

**Primary sources:**
- `anthropics/claude-code-action` [`v1.0.296`](https://github.com/anthropics/claude-code-action/releases/tag/v1.0.296) (`2026-12-05`): [`action.yml`](https://github.com/anthropics/claude-code-action/blob/main/action.yml), [`src/entrypoints/run.ts`](https://github.com/anthropics/claude-code-action/blob/main/src/entrypoints/run.ts), [`src/modes/tag/index.ts`](https://github.com/anthropics/claude-code-action/blob/main/src/modes/tag/index.ts), [`src/github/validation/trigger.ts`](https://github.com/anthropics/claude-code-action/blob/main/src/github/validation/trigger.ts), [`docs/capabilities-and-limitations.md`](https://github.com/anthropics/claude-code-action/blob/main/docs/capabilities-and-limitations.md).
- `snackpackgames/fiber` [`.github/workflows/claude.yml`](https://github.com/snackpackgames/fiber/blob/main/.github/workflows/claude.yml) & `snackpackgames/Rubbley` [`#178`](https://github.com/snackpackgames/Rubbley/issues/178), [`#203`](https://github.com/snackpackgames/Rubbley/issues/203).
- `google-github-actions/run-gemini-cli`: [`gemini-dispatch.yml`](https://github.com/google-github-actions/run-gemini-cli/blob/main/examples/workflows/gemini-dispatch/gemini-dispatch.yml), [`gemini-invoke.yml`](https://github.com/google-github-actions/run-gemini-cli/blob/main/examples/workflows/gemini-assistant/gemini-invoke.yml), [`gemini-invoke.toml`](https://github.com/google-github-actions/run-gemini-cli/blob/main/examples/workflows/gemini-assistant/gemini-invoke.toml), [`gemini-plan-execute.yml`](https://github.com/google-github-actions/run-gemini-cli/blob/main/examples/workflows/gemini-assistant/gemini-plan-execute.yml), [`gemini-review.yml`](https://github.com/google-github-actions/run-gemini-cli/blob/main/examples/workflows/pr-review/gemini-review.yml).

| Capability | `anthropics/claude-code-action@v1` (Tag Mode) | `google-github-actions/run-gemini-cli` (Stock Example Workflows) | `run-gemini-cli` (Custom Hardened Workflow) | `agent-factory exec` (`gemini-interactions`) |
| :--- | :--- | :--- | :--- | :--- |
| **Workflow footprint** | **1 file** (`claude.yml`) | **4–5 files** (`gemini-dispatch.yml` + `gemini-invoke.yml`, `gemini-plan-execute.yml`, `gemini-review.yml`, `gemini-triage.yml`) | **1 file** (`gemini.yml`) + optional `.gemini/commands/*.toml` | 1 workflow + `.agent-factory/` YAML (currently static prompts only) |
| **Event triggers** | `issue_comment`, `pull_request_review_comment`, `pull_request_review`, `issues` (`opened`/`assigned`/`labeled`), `pull_request` | `issue_comment`, `pull_request_review_comment`, `pull_request_review`, `issues` (`opened`/`reopened`), `pull_request` (`opened`) | Any GitHub Actions trigger (same 4 events as `fiber/claude.yml`) | Any GitHub Actions trigger (currently `schedule`/`workflow_dispatch` in `ansible`) |
| **Mention parsing** | Built-in word-boundary, case-insensitive regex `(^|\s)@claude([\s.,!?;:]|$)` anywhere in comment, review, issue title/body (`trigger.ts`); configurable via `trigger_phrase` | Workflow-level `startsWith(..., '@gemini-cli')` **must be at char 0** (`gemini-dispatch.yml#L57`); cannot match mid-sentence mentions or `@gemini` unless edited | Full parity if implemented in a pre-flight `actions/github-script` step with word-boundary regex for `@gemini` | Not built in (requires custom workflow parsing + new CLI prompt-injection feature) |
| **Context gathering (PR diffs, review threads)** | Automatic upfront GraphQL fetch of PR/issue, comments, diff, and screenshots (`src/github/data/fetcher.ts`) | Manual `.gemini/context.json` + Dockerized `ghcr.io/github/github-mcp-server:v0.27.0` (`issue_read`, `pull_request_read`, `get_file_contents`). **Bug in `gemini-invoke.yml#L57`:** `IS_PULL_REQUEST: '${{ !!github.event.pull_request }}'` is always `false` on `issue_comment` on a PR (fixed in `gemini-plan-execute.yml#L58`, missed in `gemini-invoke.yml`) | Parity achievable via pre-flight GraphQL/`gh` context fetch or GitHub MCP with fixed `IS_PULL_REQUEST` expression | Remote sandbox calls `api.github.com` directly using stored PAT credential |
| **Reading CI logs / check runs** | Built-in `mcp__github_ci` (`get_ci_status`, `get_workflow_run_details`, `download_job_log`) enabled via `additional_permissions: actions: read` (`fiber/claude.yml`) | **Not configured** (`actions: read` omitted from permissions and `includeTools` in `gemini-invoke.yml` / `gemini-review.yml`) | Parity achievable by granting `actions: read` + allowlisting `run_shell_command(gh run view)` / `run_shell_command(gh pr checks)` or GitHub Actions MCP tools | Remote sandbox can call GitHub Actions REST API if PAT has `actions: read` |
| **Progress & response comments** | **Single live-updated tracking comment** created immediately and edited with status, branch link, and prefilled PR link (`create-initial.ts`, `update-comment-link.ts`) | **Multi-comment chatter:** `gemini-dispatch.yml` posts ack comment → `gemini-invoke` posts plan comment → `gemini-plan-execute` posts completion comment → `fallthrough` posts failure comment | Can replicate single editable tracking comment with pre/post `actions/github-script` steps | Manual via agent `gh` calls inside sandbox |
| **Local build/test execution (Godot, `scripts/check.sh`)** | **Native** in runner workspace via `--allowed-tools "Bash(bash scripts/check.sh:*),..."` (`fiber/claude.yml`, `Rubbley#203`) | **Disabled by default** (`"tools": { "core": [] }` in `gemini-invoke.yml`, `gemini-plan-execute.yml`, `gemini-review.yml`) | **Supported** by configuring `tools.core` (`read_file`, `replace`, `write_file`, `run_shell_command(bash scripts/check.sh)`) + `~/.gemini/policies/` | **Not local** (runs in Google remote Linux sandbox; cannot reuse runner Godot setup without re-bootstrapping) |
| **Pushing commits / branches / PRs** | Automatic branch creation (`claude/issue-N-*`) or direct push to open PR branch via hardened `scripts/git-*.sh` pinned to `sessionBranch` (`pinPushBranch`); posts prefilled PR creation link rather than auto-opening PRs | 2-step flow: `@gemini-cli` proposes plan → maintainer replies `@gemini-cli /approve <url-or-id>` → `gemini-plan-execute` creates new branch via GitHub MCP `create_branch` + single-file `create_or_update_file` + auto-opens PR via `create_pull_request` (no `delete_file`, no direct push to existing PR branch) | Requires custom branch setup + hardened `git-push` wrapper script + allowlisted `run_shell_command(...)` | Remote sandbox pushes branches and opens PRs via stored git/API PATs |
| **Structured outputs & execution receipt** | Native `--json-schema` → `structured_output` output + rich `$RUNNER_TEMP/claude-execution-output.json` (`total_cost_usd`, `usage`, `modelUsage`, `permission_denials`) | `summary` / `error` outputs only; token stats exist in raw JSON stdout (`TEMP_STDOUT`) but are discarded by `action.yml#L363` unless `upload_artifacts: true` | Must parse or wrap `gemini --output-format json` (or enable OTel) to emit a structured receipt | Prints `interaction_id`, `status`, `usage` to stdout; needs receipt enhancement per [#22](22-run-signals-apis-and-limits.md) |

---

## 4. Public-Repository Security & Trust Boundaries

This section evaluates each option directly against Snack Pack Games' public-repo requirements from [`Rubbley#178`](https://github.com/snackpackgames/Rubbley/issues/178) (*"Only users with write access can trigger it; never set `allowed_non_write_users`; don't run on comments on fork PRs"*) and [`Rubbley#203`](https://github.com/snackpackgames/Rubbley/issues/203).

### 4.1 Actor Write-Permission Enforcement

- **`anthropics/claude-code-action@v1` (Reference Standard):**
  - Enforced **inside the action entrypoint** (`src/entrypoints/run.ts#L290-L302`) via [`checkWritePermissions`](https://github.com/anthropics/claude-code-action/blob/main/src/github/validation/permissions.ts#L81-L103), which calls `octokit.repos.getCollaboratorPermissionLevel` and requires `permission === "admin" || permission === "write"`.
  - Rejects all bots/GitHub Apps by default (`allowed_bots: ""` checked in `checkHumanActor`), verifies the PR author's write access whenever an allowed bot acts on a PR (`checkBotActorPullRequestAuthor`), and ignores edits/deletions by moderators on someone else's comment (`isTextFromActor` in `trigger.ts#L17-L37`).
- **`google-github-actions/run-gemini-cli`:**
  - **`action.yml` has zero actor or permission validation.** Any protection exists solely in the caller's workflow YAML.
  - **Gap 1 in `gemini-dispatch.yml#L56-L58`:** It checks `contains(fromJSON('["OWNER", "MEMBER", "COLLABORATOR"]'), ...author_association)`. On GitHub, `author_association == "COLLABORATOR"` is true for collaborators with **Read** or **Triage** roles—not exclusively `write`/`admin`. To match `claude-code-action` and `Rubbley#178`, a workflow MUST call `GET /repos/{owner}/{repo}/collaborators/{actor}/permission` and require `admin` or `write`.
  - **Gap 2 in `gemini-dispatch.yml#L53-L55`:** The stock dispatch triggers `gemini-triage.yml` on **every** `issues.opened` / `reopened` event from arbitrary public users without an author check. While `gemini-triage.yml#L78` clears `GITHUB_TOKEN: ''`, public spam still consumes paid `GEMINI_API_KEY` quota.

### 4.2 Fork PR Safety & Untrusted Checkout Isolation

- **`anthropics/claude-code-action@v1`:**
  - `allow_fork_prs` defaults to `"false"` ([`action.yml`](https://github.com/anthropics/claude-code-action/blob/main/action.yml), [`src/github/validation/fork-pr.ts`](https://github.com/anthropics/claude-code-action/blob/main/src/github/validation/fork-pr.ts)).
  - On `pull_request` / `pull_request_review` / `pull_request_review_comment` events, `isRefusedForkEvent` compares `head.repo.id === base.repo.id` synchronously before checkout.
  - Crucially, on **`issue_comment` on a PR** (where GitHub's payload omits `head.repo` AND runs with base-repo secrets!), [`isCommentOnRefusedForkPr`](https://github.com/anthropics/claude-code-action/blob/main/src/github/validation/fork-pr.ts#L42-L76) calls `octokit.pulls.get` **after verifying the commenter's write permission and before checking out any code**, refusing the run if `head.repo.id !== base.repo.id` (and failing closed if the API lookup fails).
  - Even on non-fork PRs whose author lacks write access (e.g., bot PRs), `restrict_untrusted_prs: "true"` ([`src/github/validation/untrusted-pr.ts`](https://github.com/anthropics/claude-code-action/blob/main/src/github/validation/untrusted-pr.ts)) automatically restores `.claude/`, `.mcp.json`, `CLAUDE.md`, `AGENTS.md`, `.husky/`, `.npmrc`, `bunfig.toml`, and `package.json` bins from the default branch and denies 40+ package managers, test runners, interpreters, and shells (`npm`, `go`, `python`, `bash`, `sh`, `git config`, `git -c`, etc.).
- **`google-github-actions/run-gemini-cli`:**
  - **`action.yml` has zero fork-PR checks, zero base-branch config restoration, and zero untrusted-PR command denials.**
  - **Critical gap in `gemini-dispatch.yml#L49-L51`:** `github.event.pull_request.head.repo.fork == false` only guards `pull_request.opened`. It does **NOT** guard `issue_comment`, `pull_request_review_comment`, or `pull_request_review` on a fork PR! Because `issue_comment` runs in the base repository's context with full access to `secrets.GEMINI_API_KEY` and `secrets.APP_PRIVATE_KEY`, a maintainer commenting `@gemini-cli` on a fork PR executes the workflow with secrets.
  - Stock `gemini-invoke.yml` mitigates RCE only because it checks out the default branch (`actions/checkout` without PR head ref) and sets `"tools": { "core": [] }`. **The moment a custom workflow checks out the PR head and enables local build/test scripts (for `fiber`/`Rubbley` parity), an explicit fork-PR API check (`head.repo.id == base.repo.id`) before checkout is mandatory**—otherwise a maintainer mentioning `@gemini` on an external fork PR creates a classic "pwn request" secret exfiltration vector.
  - **Workspace trust (`GEMINI_CLI_TRUST_WORKSPACE=true`):** Starting in Gemini CLI `0.39.1` ([`run-gemini-cli/docs/trust-guidance.md`](https://github.com/google-github-actions/run-gemini-cli/blob/main/docs/trust-guidance.md), [`gemini-cli/docs/cli/trusted-folders.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/trusted-folders.md)), headless runs require `GEMINI_CLI_TRUST_WORKSPACE=true` (or `--skip-trust`) to load `.gemini/settings.json`, MCP servers, and custom commands. Setting `GEMINI_CLI_TRUST_WORKSPACE=true` on a checked-out untrusted PR head causes Gemini CLI to trust `.gemini/`, `GEMINI.md`, hooks, skills, and `.env` files inside the checkout unless the workflow explicitly restores or removes them from the base branch first!

### 4.3 Tool & Bash Command Allowlisting Parity (`--allowed-tools`)

- **`anthropics/claude-code-action@v1`:**
  - Accepts `--allowed-tools "Bash(bash scripts/check.sh:*),Bash(bash scripts/test.sh:*),..."` in `claude_args` (`fiber/claude.yml`, `Rubbley#203`).
  - Note an important nuance in recent `claude-code-action` versions ([`docs/security.md#L179-L181`](https://github.com/anthropics/claude-code-action/blob/main/docs/security.md)): default permission mode is now `auto` (an LLM safety classifier reviews unlisted calls); for a **strict allowlist boundary** matching `Rubbley#203`, workflows should pass `--permission-mode acceptEdits` alongside `--allowed-tools`.
  - Git mutations go through action-owned wrapper scripts (`scripts/git-add.sh`, `scripts/git-commit.sh`, `scripts/git-push.sh`, `scripts/git-rm.sh`) that strip `GIT_SSH_COMMAND`/`GIT_ASKPASS`/`GIT_CONFIG_*` and enforce `pinPushBranch(sessionBranch)` (`src/modes/tag/index.ts#L162-L197`).
  - `session-guard.ts` snapshots and restores `GITHUB_ENV`, `GITHUB_PATH`, `GITHUB_OUTPUT`, and git config after the session (`docs/security.md#L138-L148`).
- **`google-github-actions/run-gemini-cli`:**
  - **Hardcodes `--yolo`** (`action.yml#L335,L342`—which Gemini CLI itself now marks deprecated in favor of `--approval-mode=yolo` per [`docs/cli/cli-reference.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/cli-reference.md)). Under `--yolo`, every tool exposed to the model executes without confirmation.
  - **Mechanism 1: `settings` → `tools.core` allowlist** ([`gemini-cli/docs/tools/shell.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/shell.md)):
    - Setting `"tools": { "core": ["read_file", "replace", "write_file", "glob", "grep_search", "run_shell_command(bash scripts/check.sh)", "run_shell_command(bash scripts/test.sh)"] }` restricts both built-in tools and shell prefixes.
    - Per `docs/tools/shell.md`, `run_shell_command(...)` splits chained commands (`&&`, `||`, `;`) and validates each segment via prefix matching.
  - **Mechanism 2: Gemini CLI Policy Engine (`~/.gemini/policies/*.toml`)** ([`gemini-cli/docs/reference/policy-engine.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/reference/policy-engine.md)):
    - Supports RE2 `commandRegex`, `commandPrefix`, `allowCommandSubstitution = false` (blocks `$()`, backticks, `<()`, `>()`), MCP-specific `mcpName` rules, and `deny` rules that remove tools from the model's schema.
    - **Critical gotcha:** Workspace-level `.gemini/policies/*.toml` is **currently disabled / non-functional** ([`policy-engine.md#L165-L169`](https://github.com/google-gemini/gemini-cli/blob/main/docs/reference/policy-engine.md), `google-gemini/gemini-cli#18186`). Policies in GitHub Actions must be written by a pre-step to the **User** tier (`~/.gemini/policies/*.toml`, base priority 4) or **Admin** tier (`/etc/gemini-cli/policies`, base priority 5, root-owned) to override default/yolo rules!
  - **Remaining parity gaps even with `tools.core` + Policy Engine:**
    - `run-gemini-cli` has **no pinned-branch git push wrapper** (granting `run_shell_command(git push)` allows pushing to any unprotected branch unless wrapped in a repo-owned script like `scripts/gemini-push.sh`).
    - `run-gemini-cli` has **no `session-guard` cleanup**: if the agent has `write_file` or shell access, mutations to `.git/config`, `GITHUB_ENV`, or `GITHUB_PATH` are not automatically reverted before subsequent steps run.
    - Note that `run-gemini-cli`'s November 2026 security fix (`c8bfcfc`, `scripts/resolve-approved-plan.mjs`) hardened the 2-step `/approve` flow against TOCTOU plan substitution by requiring a specific comment URL/ID authored by `EXPECTED_PLAN_AUTHOR` and pruning `push_files`, `delete_file`, `merge_pull_request`, and `issue_read`—confirming that Google's official security posture for `run-gemini-cli` assumes **zero local shell/file tools** in public repos.

### 4.4 Secret & Public Actions Log Leakage Protection

| Protection | `anthropics/claude-code-action@v1` | `google-github-actions/run-gemini-cli` |
| :--- | :--- | :--- |
| **Default quiet logging** | `show_full_output: false` by default (`docs/security.md#L282-L308`); warns against enabling on public repos | `gemini_debug: false` by default (`action.yml#L332`); warns when `gemini_debug: true` streams stdout/stderr |
| **Active secret redaction** | Built-in [`redactSecrets()`](https://github.com/anthropics/claude-code-action/blob/main/src/github/utils/sanitizer.ts#L67-L133) strips GitHub (`ghp_`/`gho_`/`ghs_`/`github_pat_`), Anthropic (`sk-ant-`), AWS (`AKIA`/`ASIA`), Slack, and JWT tokens from error messages and step summaries | **None** in `action.yml`; relies solely on GitHub Actions' automatic masking of registered `secrets.*` |
| **Step summary / stderr exposure** | Formats sanitized turns; redacts raw fallback JSON (`src/entrypoints/run.ts#L181`) | Unconditionally writes `${PROMPT}`, `${RESPONSE}`, and raw `${TEMP_STDERR}` on failure to `$GITHUB_STEP_SUMMARY` and prints raw `${TEMP_STDERR}` to stdout (`action.yml#L397-L441`) |
| **`GITHUB_OUTPUT` delimiter safety** | Uses `@actions/core` `core.setOutput()` (randomized delimiter) | **Static `<<EOF` delimiter** (`action.yml#L379-L394`) — model output containing a literal `EOF` line can truncate/inject outputs |
| **Prompt-injection sanitization** | [`sanitizeContent()`](https://github.com/anthropics/claude-code-action/blob/main/src/github/utils/sanitizer.ts#L50-L59) strips HTML comments, zero-width/bidi chars, image alt text, link titles, hidden HTML attributes, and HTML entities | **None** in code; relies purely on prompt text instructions (`gemini-invoke.toml`) |
| **Token revocation** | Explicit `always()` step deletes GitHub App installation token (`action.yml` final step) | Handled only if caller uses `actions/create-github-app-token@v2` (which revokes in its own post step by default) |
| **Artifacts** | `execution_file` stays in `$RUNNER_TEMP` unless workflow explicitly uploads it | `upload_artifacts` defaults to `false`; if set `true`, uploads raw `stdout.log`, `stderr.log`, `telemetry.log` as public artifacts — **must stay `false` on public repos** |

---

## 5. Authentication, Quotas, Rate Limits, Concurrency & Operational Ergonomics

### 5.1 Authentication & Cost Model Across `snackpackgames` Repos

**Primary sources:** [`run-gemini-cli/docs/authentication.md`](https://github.com/google-github-actions/run-gemini-cli/blob/main/docs/authentication.md), [`gemini-cli/docs/get-started/authentication.mdx`](https://github.com/google-gemini/gemini-cli/blob/main/docs/get-started/authentication.mdx), [`gemini-cli/docs/resources/quota-and-pricing.md`](https://github.com/google-gemini/gemini-cli/blob/main/docs/resources/quota-and-pricing.md), [`docs/research/22-run-signals-apis-and-limits.md`](22-run-signals-apis-and-limits.md).

| Auth Method | Works in GitHub Actions? | Billing / Quota | Fit for `snackpackgames` |
| :--- | :--- | :--- | :--- |
| **Google AI Studio `GEMINI_API_KEY` (Paid tier)** | **Yes** (`gemini_api_key`) | Pay-as-you-go per token. Rate limits enforced **per GCP/AI Studio project** (RPM, input TPM where cached tokens count 1:1, RPD resetting midnight Pacific, plus rolling 10-minute spend limit returning `429 RESOURCE_EXHAUSTED`). | **Best fit today.** Already provisioned for `snackpackgames/ansible` (`agent-factory exec`). Single org secret or per-repo secret, zero GCP WIF setup. |
| **Google AI Studio `GEMINI_API_KEY` (Unpaid Free tier)** | **Yes**, but severely limited | **250 requests/day, Flash model only** (`quota-and-pricing.md`). | **Insufficient** for interactive Pro coding sessions across 4 repos; each multi-turn mention can burn 15–25 model requests. |
| **Vertex AI via GCP Workload Identity Federation (OIDC)** | **Yes** (`gcp_workload_identity_provider` + `use_vertex_ai: true`) | Pay-as-you-go Vertex AI pricing; Dynamic Shared Quota or Provisioned Throughput; enables GCP OTel observability. | **Most secure** (keyless OIDC, no static API key), but requires GCP project, IAM WIF pool/provider per repo, and billing setup. Overkill unless org standardizes on GCP. |
| **Vertex AI Express Mode (`GOOGLE_API_KEY`)** | **Yes** (`google_api_key` + `use_vertex_ai: true`) | Free for 90 days before billing required; variable quotas. | Trial-only; not durable. |
| **Personal Google Account OAuth (AI Pro / AI Ultra / Free Individual)** | **No** | Interactive browser OAuth only (`authentication.mdx#L211-L218`: headless mode without cached login requires `GEMINI_API_KEY` or Vertex AI). `run-gemini-cli/action.yml` has no OAuth token input. | **Major economic gap vs. `@claude`**: `fiber` and `Rubbley` run `@claude` on flat-rate subscription OAuth (`CLAUDE_CODE_OAUTH_TOKEN`), whereas `@gemini` in CI must be pay-as-you-go API-billed (or GCP enterprise Code Assist seat via WIF). |
| **Enterprise Gemini Code Assist (`use_gemini_code_assist: true`)** | **Yes** (with GCP WIF + Workspace/GCP license) | 1,500 req/day (Standard) or 2,000 req/day (Enterprise) per seat. | Requires paid GCP/Workspace Code Assist licensing + WIF. |

**GitHub authentication (`GITHUB_TOKEN` vs. Custom GitHub App):**
- Default `GITHUB_TOKEN` works out of the box for commenting, pushing branches, and reading PRs/Actions—**with the standard GitHub Actions caveat** that commits/PRs created with `GITHUB_TOKEN` do **not** trigger downstream `pull_request` / `push` CI workflows (preventing recursive runs, but also meaning CI won't automatically run on a PR opened by the bot until a human pushes or closes/reopens).
- `claude-code-action` solves this automatically via Anthropic's hosted [Claude GitHub App](https://github.com/apps/claude) (minting short-lived installation tokens via OIDC token exchange unless `github_token` is overridden).
- `run-gemini-cli` has **no hosted Google GitHub App**; to trigger CI on bot pushes or show a distinct bot identity instead of `github-actions[bot]`, Snack Pack Games must create and maintain its own custom GitHub App (`APP_ID` + `APP_PRIVATE_KEY`) via `actions/create-github-app-token@v2` (`docs/authentication.md`).

### 5.2 Concurrency, Queueing & Runner Ergonomics

- **Concurrency bugs in stock `run-gemini-cli` workflows:**
  - `gemini-dispatch.yml` defines **no top-level `concurrency:` block**.
  - Child workflows define `group: '${{ github.workflow }}-invoke-${{ github.event_name }}-${{ github.event.pull_request.number || github.event.issue.number }}'` (`gemini-invoke.yml#L12`, `cancel-in-progress: false`; `gemini-plan-execute.yml#L12`, `cancel-in-progress: true`).
  - Including `github.event_name` in the concurrency group means an `issue_comment` and a `pull_request_review_comment` on the **same PR** will run concurrently and race on commits/comments.
  - By contrast, `snackpackgames/fiber`'s `claude.yml` keys cleanly on the entity alone: `group: claude-${{ github.event.pull_request.number || github.event.issue.number }}` with `cancel-in-progress: false`. Any `@gemini` workflow should mirror this (`group: gemini-${{ github.event.pull_request.number || github.event.issue.number }}`, `cancel-in-progress: false`).
- **Runner startup & billing ergonomics across `snackpackgames` repos:**
  - **Public repos (`Rubbley`, `ansible`, `agent-factory`):** Standard `ubuntu-latest` GitHub-hosted runners are **free**. `run-gemini-cli` adds ~15–30s startup overhead per run to `npm install -g @google/gemini-cli@latest` (and pulls `ghcr.io/github/github-mcp-server:v0.27.0` if Docker MCP is used). Pinning `gemini_cli_version` (e.g. `0.73.0`) avoids unexpected breaking changes from `@latest`.
  - **Private repo (`fiber`):** Consumes the account's 2,000 free GitHub Actions minutes/month alongside Godot 4.7.2 setup + `godot-import`. Avoiding Docker MCP pull (using `gh` CLI via allowlisted `run_shell_command` or pre-fetched context) keeps runner time lean.
  - **Shared project rate-limit contention:** Because `GEMINI_API_KEY` rate limits (RPM, TPM, 10-min rolling spend) are enforced **per GCP/AI Studio project** ([`docs/research/22-run-signals-apis-and-limits.md`](22-run-signals-apis-and-limits.md)), sharing one AI Studio project key between scheduled `ansible` `agent-factory exec` jobs and interactive `@gemini` mentions across `Rubbley`/`agent-factory`/`fiber` means a heavy interactive session can `429` a scheduled automation (or vice versa). Use separate AI Studio projects (or set conservative `model.maxSessionTurns` e.g. `25` and `timeout-minutes: 15`) if both run concurrently.

---

## 6. Recommendation & Blueprint for Snack Pack Games

### 6.1 Strategic Recommendation

1. **Keep `@claude` (`anthropics/claude-code-action@v1`) as the primary interactive mention workflow** on `fiber` and `Rubbley` (`Rubbley#203`): it already delivers turnkey public-repo security (`checkWritePermissions`, `allow_fork_prs: false`, `restrict_untrusted_prs: true`, `redactSecrets`, `session-guard`, pinned push wrappers), single-file portability, hosted GitHub App identity, and zero incremental API cost via `CLAUDE_CODE_OAUTH_TOKEN`.
2. **Adopt `@gemini` via a hardened, single-file `gemini.yml` wrapper around `google-github-actions/run-gemini-cli` ONLY when multi-provider interactive parity is needed** (e.g., Gemini-first repos like `ansible`/`agent-factory`, or as a portable second-provider template under Milestone 2). **Do NOT copy `gemini-dispatch.yml` / `gemini-invoke.yml` wholesale.**
3. **Do NOT use `Gemini Code Assist for GitHub` or `agent-factory exec` (`gemini-interactions`) for `@gemini` interactive mentions today:** the former cannot edit code or run on issues, and the latter lacks runtime prompt injection and local runner toolchains.

### 6.2 Mandatory Hardening Checklist for a Public-Repo `@gemini` Workflow

Before enabling `@gemini` on any public repository (`Rubbley`, `ansible`, `agent-factory`), the workflow **must** close every gap identified in Section 4:

| # | Control | Required Implementation |
| :--- | :--- | :--- |
| 1 | **Pin action & CLI versions** | Pin `google-github-actions/run-gemini-cli@<commit-sha>` on `main` (≥ `07d4f8d`, or `v0.1.23+` once released) and pin `gemini_cli_version` (do not float `@v0` or `@latest`). |
| 2 | **Strict mention + moderation gate** | Only listen on `issue_comment: [created]`, `pull_request_review_comment: [created]`, `pull_request_review: [submitted]`, `issues: [opened]` (never `edited`/`deleted`). Match `@gemini` via word-boundary regex in a pre-flight `actions/github-script` step (not raw `${{ ... }}` shell interpolation). |
| 3 | **Write-permission API check (not `author_association`)** | In the pre-flight step, require `context.payload.sender.type === 'User'` and call `github.rest.repos.getCollaboratorPermissionLevel({ owner, repo, username: actor })`, proceeding **only** if `permission === 'admin' || permission === 'write'`. |
| 4 | **Fork-PR refusal before checkout** | In the same pre-flight step, if `pull_request` or `issue.pull_request` is present, verify `head.repo.id === base.repo.id` (calling `github.rest.pulls.get` for `issue_comment`), and **skip/fail closed before `actions/checkout`** on any fork PR. Also verify the PR author has `admin`/`write` before enabling local build/test scripts. |
| 5 | **Tool allowlist + User-tier Policy Engine** | Pass explicit `"tools": { "core": [...] }` in `settings` (e.g., `read_file`, `replace`, `write_file`, `glob`, `grep_search`, plus narrow `run_shell_command(...)` prefixes matching `claude.yml`'s `--allowed-tools` and a repo-owned `git-push` wrapper pinned to the target branch). Write a `~/.gemini/policies/ci.toml` file (User tier, since Workspace `.gemini/policies/` is disabled) setting `allowCommandSubstitution = false` and denying `rm -rf`, `git config`, `git -c`, `curl`, etc. |
| 6 | **Base-branch config protection** | Before setting `GEMINI_CLI_TRUST_WORKSPACE=true` on a PR checkout, restore `.gemini/`, `GEMINI.md`, and any workflow-invoked scripts from the default branch (or disallow PR-head execution for non-write authors). |
| 7 | **Public log & output hygiene** | Keep `gemini_debug: false` and `upload_artifacts: false`. Never pass static PATs; use `GITHUB_TOKEN` (least-privilege job permissions) or a repo-scoped GitHub App minted via `actions/create-github-app-token@v2` (auto-revoked in post step). Do not trust `steps.*.outputs.summary` for downstream shell/branch control flow due to `action.yml`'s static `<<EOF` delimiter. |
| 8 | **Paid API key + budget guard** | Use a pay-as-you-go `GEMINI_API_KEY` (ideally in an AI Studio project separate from scheduled `agent-factory` runs), set `"model": { "maxSessionTurns": 25 }`, `timeout-minutes: 15`, and per-entity concurrency `group: gemini-${{ github.event.pull_request.number || github.event.issue.number }}` (`cancel-in-progress: false`). |

---

## 7. Primary Sources Consulted

- [`google-github-actions/run-gemini-cli`](https://github.com/google-github-actions/run-gemini-cli): `action.yml`, `README.md`, `docs/trust-guidance.md`, `docs/authentication.md`, `docs/best-practices.md`, `examples/workflows/CONFIGURATION.md`, `examples/workflows/gemini-dispatch/gemini-dispatch.yml`, `examples/workflows/gemini-assistant/{README.md,gemini-invoke.yml,gemini-invoke.toml,gemini-plan-execute.yml}`, `.github/commands/gemini-plan-execute.toml`, `examples/workflows/pr-review/{gemini-review.yml,gemini-review.toml}`, `examples/workflows/issue-triage/gemini-triage.yml`, `scripts/resolve-approved-plan.mjs`, releases (`v0.1.22`), and `compare/v0.1.22...main`.
- [`google-gemini/gemini-cli`](https://github.com/google-gemini/gemini-cli): `docs/get-started/authentication.mdx`, `docs/resources/quota-and-pricing.md`, `docs/reference/policy-engine.md`, `docs/tools/shell.md`, `docs/cli/trusted-folders.md`, `docs/cli/headless.md`, `docs/cli/cli-reference.md`, `docs/cli/model.md`, `docs/get-started/gemini-3.md`, `docs/issue-and-pr-automation.md`, latest release `v0.73.0`.
- [`google-gemini/gemini-cli-action`](https://github.com/google-gemini/gemini-cli-action) (verified archived).
- [Google Developers — Gemini Code Assist on GitHub](https://developers.google.com/gemini-code-assist/docs/review-github-code) & [Quotas](https://developers.google.com/gemini-code-assist/resources/quotas).
- [`anthropics/claude-code-action`](https://github.com/anthropics/claude-code-action) (`v1.0.296`): `action.yml`, `docs/security.md`, `docs/capabilities-and-limitations.md`, `docs/usage.md`, `src/entrypoints/run.ts`, `src/modes/tag/index.ts`, `src/github/validation/{permissions.ts,fork-pr.ts,untrusted-pr.ts,trigger.ts}`, `src/github/utils/sanitizer.ts`.
- Snack Pack Games repositories: `snackpackgames/fiber` (`.github/workflows/claude.yml`), `snackpackgames/Rubbley` ([`#178`](https://github.com/snackpackgames/Rubbley/issues/178), [`#203`](https://github.com/snackpackgames/Rubbley/issues/203)), `snackpackgames/ansible` (`.agent-factory/factory.yaml`, `.github/workflows/agent-factory.yml`), `snackpackgames/agent-factory` ([`action.yml`](../../action.yml), [`cmd/agent-factory/main.go`](../../cmd/agent-factory/main.go), [`internal/config/providers.go`](../../internal/config/providers.go), [`docs/research/22-run-signals-apis-and-limits.md`](22-run-signals-apis-and-limits.md)).
