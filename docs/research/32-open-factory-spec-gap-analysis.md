Researched 2026-12-10 for [[Research] Open Factory Spec (v0.1) deep dive and gap analysis against agent-factory and our 3-repo pipeline](https://github.com/snackpackgames/agent-factory/issues/32).

# Open Factory Spec (v0.1) Deep Dive & Gap Analysis

> **Primary sources audited:**
> - [`warpdotdev/open-factory-spec`](https://github.com/warpdotdev/open-factory-spec) @ `a2e08ab586c0c962b19a74cec89781c8bd6f88fa` (`SPEC.md`, all 9 JSON Schemas under `schemas/`, all 9 guides under `docs/`)
> - [`warpdotdev/warp-factory-examples`](https://github.com/warpdotdev/warp-factory-examples) @ `bcf817ab410f8e418128fdf4bc7ba1213c4ab6a2` (all 21 example factories, `scripts/validate_factory_files.py`, `scripts/check_conventions.py`)
> - [`snackpackgames/agent-factory`](https://github.com/snackpackgames/agent-factory) (`internal/config/types.go`, `providers.go`, `loader.go`, `contract.go`, `schema_test.go`, `internal/prcheck/prcheck.go`, `schemas/*.json`, `action.yml`, `go.mod`, `README.md`)
> - Live 3-repo pipeline: [`snackpackgames/ansible`](https://github.com/snackpackgames/ansible) (`.agent-factory/*`, `scripts/check_factory_queue.py`, `scripts/pr_triage_rules.py`, `scripts/pr_triage_judge.py`, `scripts/agent-merge.sh`), `snackpackgames/fiber` (`documentation/agents/afk-pipeline.md`, `cloud-routines.md`, `scripts/pr_triage_rules.py`, `scripts/agent-merge.sh`, `scripts/factory_metrics.py`, `scripts/eval_pr_triage.py`), and [`snackpackgames/Rubbley`](https://github.com/snackpackgames/Rubbley) (`docs/agents/afk-pipeline.md`, `cloud-routines.md`, `scripts/pr_triage_rules.py`)

---

## 1. Executive Summary & Compatibility Verdict

1. **OFS `v0.1` is a clean, strict-core declarative spec for stateful, multi-agent software factories—not a drop-in replacement for `agent-factory/v1` or `v2`.**
   - OFS models an **event-driven, long-lived runtime**: a live **Foreman** worker orchestrating specialist workers, persistent sessions, child runs, natural-language stage transitions, and interactive human gates—with human merging assumed throughout (`warp-factory-examples` blueprints explicitly forbid agents from merging PRs).
   - `snackpackgames/agent-factory` + our 3-repo pipeline (`fiber`, `Rubbley`, `ansible`) models a **stateless, GitOps, cron-driven, single-shot autonomous pipeline** with **hard cost/timeout caps**, **base-ref deterministic PR verification (`check-pr`)**, **zero-cost pre-flight queue skipping (`check_factory_queue.py`)**, and **automated low-risk merging (`pr_triage_rules.py` + LLM judge + `agent-merge.sh`)**.
2. **Critical ecosystem reality check: `warp-factory-examples` does NOT currently conform to OFS `v0.1`.**
   - Every one of the 21 examples in `warpdotdev/warp-factory-examples@bcf817a` uses Warp's proprietary **`schemaVersion: v1alpha1`** format validated server-side against `https://app.warp.dev/api/v1/factory-files/validate` (`scripts/validate_factory_files.py#L46-L47`), containing unprefixed Warp-only keys (`alias`, `credentialStrategy`, `selfImprovement`), uppercase `workerRole` values (`FOREMAN`, `IMPLEMENT`, `REVIEW`), `harness.type: claude` (vs. OFS `claude-code`), and `harness.auth.source: managedSecret` (vs. OFS `secret`).
   - Treat `warpdotdev/open-factory-spec/SPEC.md` + `schemas/*.json` as the **sole normative reference**; treat `warp-factory-examples` as a design/idiom reference for Warp's live blueprints.
3. **Recommended posture for `agent-factory`:**
   - **Do NOT replace `agent-factory`'s native DSL with OFS `v0.1`.** OFS lacks first-class primitives for 10+ load-bearing features we already enforce in production (multi-provider fan-out, IANA timezones, token/timeout/failure guardrails, `objective`/`verify`/`hidden_verify`/`frozen_paths`/`output.artifacts`, remote prompt template registries with `{{VAR}}` interpolation, persistent sandbox warm caches, pre-flight skip hooks, and deterministic auto-merge).
   - **DO align selectively on high-leverage portable seams:** adopt the open **`SKILL.md`** packaging format (`skills/<name>/SKILL.md`), preserve clean **namespaced `x-agent-factory:`** mapping if we ever build an OFS exporter/importer adapter, and consider borrowing OFS's **`scorers/<slug>/scorer.md`** rubric+classification pattern for unifying `pr-triage` LLM judging and offline evals (`eval_pr_triage.py`).

---

## 2. Normative OFS `v0.1` Structure, Schemas, Inheritance & Extensibility

### 2.1 Directory Layout & Resource Identity

A Factory tree is rooted at the directory containing `factory.yaml`. Parsers **SHOULD NOT follow symlinks** (`SPEC.md` §2, lines 18–38), **MUST reject duplicate YAML mapping keys** (`SPEC.md` §3, line 44), and **SHOULD normalize `CRLF`/`CR` → `LF`** (`SPEC.md` §3, line 62).

| Path (relative to root) | Required? | Format & Schema | Identity Rule |
| :--- | :--- | :--- | :--- |
| `factory.yaml` | **Required** (exactly 1) | Pure YAML (`schemas/factory.schema.json`) | `name` field (`schemaVersion: "0.1"` required) |
| `workers/<name>/worker.md` | **Required** (≥ 1; exactly 1 with `workerRole: foreman`) | Markdown + YAML frontmatter (`schemas/worker.schema.json`) | **Path-derived** (`<name>` dir); body = worker system prompt |
| `stages/<name>.md` | Optional | Raw Markdown (referenced by `blueprint.stages.*.prompt.file`) | Referenced by relative path from Factory root (`SPEC.md` §5.3) |
| `skills/<skill>/SKILL.md` | Optional | [Agent Skills (`SKILL.md`)](https://github.com/agentskills/agentskills) (`docs/skills.md`) | Shared across all workers |
| `workers/<name>/skills/<skill>/SKILL.md` | Optional | Agent Skills (`SKILL.md`) (`SPEC.md` §4) | Worker-scoped; **wins on name collision** over `skills/**` |
| `automations/<name>/automation.md` | Optional | Markdown + YAML frontmatter (`schemas/automation.schema.json`) | **Path-derived** (`<name>` dir); optional `displayName`; body = run prompt |
| `runners/<name>.yaml` | Optional | Pure YAML (`schemas/runner.schema.json`) | **Path-derived** (`<name>` file stem) |
| `webhooks/<name>.yaml` | Optional | Pure YAML (`schemas/webhook.schema.json`) | **Path-derived** (`<name>` file stem) |
| `scorers/<slug>/scorer.md` | Optional | Markdown + YAML frontmatter (`schemas/scorer.schema.json`) | **Field-derived** (`name` unique in Factory); `<slug>` = stable dir; body = **required** non-empty rubric |
| `benchmarks/<suite-slug>/suite.yaml` | Optional | Pure YAML (`schemas/benchmark-suite.schema.json`) | **Field-derived** (`name` unique in Factory); `<suite-slug>` = stable dir |
| `benchmarks/<suite-slug>/tasks/<task-slug>.yaml` | Optional (1:1 with `suite.yaml` `tasks[]`) | Pure YAML (`schemas/benchmark-task.schema.json`) | `<task-slug>` = stable key in `suite.yaml`; separate display `title` |

### 2.2 YAML & Markdown Frontmatter Syntax

- **Pure YAML files** (`factory.yaml`, `runners/*.yaml`, `webhooks/*.yaml`, `benchmarks/*/suite.yaml`, `benchmarks/*/tasks/*.yaml`): UTF-8 single mapping document; duplicate mapping keys MUST be rejected (`SPEC.md` §3, line 44).
- **Frontmatter Markdown files** (`worker.md`, `automation.md`, `scorer.md`): MUST begin with an opening `---` line and contain a matching closing `---` line (`SPEC.md` §3, lines 46–62).
  - An empty frontmatter block (`---\n---`) is valid and parses as `{}`.
  - The body after the closing `---` is **raw text** (not parsed as a Markdown AST).
  - For `scorer.md`, the body is **normatively required to be non-empty** (`SPEC.md` §5.7, line 151).

### 2.3 Core Resource Schemas & Cross-File Invariants (`SPEC.md` §5)

1. **`factory.yaml`** (`schemas/factory.schema.json`):
   - **Required:** `schemaVersion` (const `"0.1"`), `name`, `repositories` (array of `{owner, name, codeForge?, deferred?}`), `workerDefaults` (must declare **exactly one** of `model` or `harness`).
   - **Optional:** `description`, `codeForges` (e.g. `github`, `gitlab`, `azure-devops`, `bitbucket`), `secrets` (unique logical names only—never values), `mcpServers` (keyed map; each entry is XOR `command` (+ optional `args`, `env`) vs. `url` (+ optional `headers`)), `networkPolicy` (`{allowedHosts?, deniedHosts?}`; `{}` denies all non-platform egress), `cloudProviders` (`gcp` WIF / `aws` `roleArn`), `integrations` (`[{type}]` e.g. `slack`, `linear`, `jira`, `microsoft-teams`), `scorerDefaults` (`model`, `runner`, `secrets`, `mcpServers`), `blueprint`.
   - **Cross-file invariants:** If `codeForges` has >1 entry, every `repositories[]` item MUST declare `codeForge`. Every `requiredRepos` entry on a worker/automation MUST match a repository declared in `factory.yaml` (`SPEC.md` §5.1).
2. **`workers/<name>/worker.md`** (`schemas/worker.schema.json`):
   - All frontmatter keys are optional (`description`, `workerRole`, `spawnableBy`, `model`, `harness`, `runner`, `secrets`, `mcpServers`, `requiredRepos`, `networkPolicy`), with `model` XOR `harness`.
   - Exactly **one** worker in the tree MUST declare `workerRole: foreman`; omitted/`null` resolves to `custom` (`SPEC.md` §5.2).
   - `spawnableBy`: omitted → only `foreman` may spawn it; `[]` → none; non-empty → exact allowlist of existing worker directory names. **Forbidden** whenever `factory.yaml` declares `blueprint` (the graph owns spawning).
   - `runner` (if non-null) MUST resolve to `runners/<runner>.yaml`.
3. **`blueprint` inside `factory.yaml`** (`schemas/factory.schema.json#/$defs/blueprint`, `SPEC.md` §5.3):
   - Required: `worker` (MUST be the `foreman` worker), `start: {to}`, `stages: {<name>: ...}`.
   - Each stage requires `worker` and `to` (either a single sibling stage / `"end"`, or an ordered list of `{stage, when}` natural-language conditions), plus **XOR** either `prompt` (inline string or `{file: "<rel-path>"}` for a leaf stage) **or** `start` + `stages` (nested scope). Optional: `displayName`, `description`, `inputs` (prose), `outputs` (prose), `gates` (ordered human-approval pause points `{when?, prompt, outputs}`).
   - Execution semantics: same `worker` as enclosing scope runs **inline** in one session; different `worker` dispatches a **child run**. Worker containment across nested scopes MUST be acyclic; `foreman` MUST NOT be staffed in a nested scope; `end` MUST be reachable from `start` in every scope (disconnected stages are allowed for direct automation/benchmark entry).
4. **`automations/<name>/automation.md`** (`schemas/automation.schema.json`, `SPEC.md` §5.4):
   - Required: `triggers` (`minItems: 1`, each `{provider, event, filter?, schedule?}`). Optional: `displayName`, `enabled` (default `true`), `worker` (defaults to `foreman`) **XOR** `stage`, plus per-run overrides (`model`, `harness`, `runner`, `secrets`, `mcpServers`, `requiredRepos`).
   - Targeting `stage` requires `blueprint` and **forbids** `worker` and all per-run overrides (`model`, `harness`, `runner`, `secrets`, `mcpServers`, `requiredRepos`).
   - Scheduled triggers (`provider: schedule`, `event: cron_fired`) MUST declare `schedule: {cron, name?}` where `cron` is a **UTC** 5-field expression or `@daily`/`@hourly`/`@every ...`; non-schedule triggers MUST NOT declare `schedule`. Filter predicates combine with logical AND; absent keys are wildcards.
5. **`runners/<name>.yaml`** (`schemas/runner.schema.json`, `SPEC.md` §5.5):
   - Optional: `description`, `setupCommands[]`, `instanceShape: {vcpus, memoryGb}`, `capabilities: {computerUse}`, `platform: {os?, arch?, linux?, mac?}`.
   - `platform.os` defaults to `linux`. Linux runners (explicit or defaulted) **MUST** declare `platform.linux.dockerImage` (optional `registryCredentialSecretName`) and MUST NOT declare `platform.mac`; macOS forbids `platform.linux`; Windows forbids both `linux` and `mac`.
6. **`webhooks/<name>.yaml`** (`schemas/webhook.schema.json`, `SPEC.md` §5.6):
   - Required: `secretName`. Optional: `authMode` (`token` default | `url-token` | `signature`), `signatureScheme` (required iff `authMode == signature`), `deliveryIdHeader` (must not be `Authorization`/`Cookie`), `enabled` (default `true`).
7. **`scorers/<slug>/scorer.md`** (`schemas/scorer.schema.json`, `SPEC.md` §5.7):
   - Required: `name` (unique across Factory), `labels` (≥ 2 entries `{value, score ∈ [0,1], description?}`, unique `value`s, at least one `>= passingScore` and one `< passingScore`), `passingScore ∈ [0,1]`, and **exactly one** target scope: `workers[]`, `stages[]` (requires `blueprint`), or `scopeMode: "task"`.
   - Optional: `description`, `output` (`"classification"` only in v0.1), `samplingRate ∈ [0,100]` (default `100`; `0` disables auto-scoring), `model`, `runner`, `secrets`, `mcpServers`.
8. **`benchmarks/<suite-slug>/suite.yaml` & `tasks/<task-slug>.yaml`** (`SPEC.md` §5.8):
   - Suite: required `name` + XOR target (`worker` | `stage` | `scopeMode: "task"`); optional `correctnessScorer`, `configurations[]` (worker model/harness comparison matrix), `tasks[]` (exact 1:1 bijection with `tasks/*.yaml`).
   - Task: required `title`, `prompt`, `successCriteria`; optional `tags[]`, `startingRepoRefs[]` pinned to full **40-hex-character commit SHAs** (`<host>:<owner>/<repo>@<40-hex>` or `{codeForge, owner, repo, ref}`).

### 2.4 Inheritance & Override Rules (`SPEC.md` §4)

OFS defines **two completely independent inheritance chains**:
1. **Workers & Automations:** `factory.yaml` (`workerDefaults`) → `workers/<name>/worker.md` → `automations/<name>/automation.md`
2. **Scorers:** `factory.yaml` (`scorerDefaults`) → `scorers/<slug>/scorer.md` (scorers NEVER inherit `model` from `workerDefaults`)

| Field / Category | Omitted | Explicit `null` | Empty value (`""` / `[]` / `{}`) | Non-empty value |
| :--- | :--- | :--- | :--- | :--- |
| `model`, `runner`, `networkPolicy`, `harness.type` | Inherit | **Inherit** (`nullableNonEmptyString`) | Invalid (`networkPolicy: {}` = deny all egress) | Override |
| `harness.model` | Inherit | **Inherit** (`common.schema.json#L310-L312`) | `""` defers to harness environment default | Override |
| `harness.reasoningLevel`, `harness.auth` | Inherit | **Explicitly clears** inherited value (`SPEC.md` §4, line 78) | `""` on `reasoningLevel` clears | Override |
| `secrets`, `mcpServers` | Inherit | Invalid | `[]` / `{}` **clears** inherited list/map | **Replaces** completely (does NOT merge) |
| `requiredRepos` | None | Invalid | `[]` (no extra repos) | **Additive**: automation's `requiredRepos` added on top of worker's |
| `model` vs. `harness` | Allowed on worker/automation; forbidden on `workerDefaults` | N/A | N/A | **Mutually exclusive** everywhere (`modelXorHarness*`) |
| `skills/**` | N/A | N/A | N/A | Merged catalog; `workers/<name>/skills/**` **overrides** `skills/**` on name collision |

### 2.5 Strict Core, `x-*` Extensions, and Live Drift vs. `warp-factory-examples`

- **Normative extensibility (`SPEC.md` §1, line 12):** Every object across all 9 JSON Schemas sets `"additionalProperties": false` paired with `"patternProperties": { "^x-": {} }`. Runtimes SHOULD namespace platform extensions (e.g., `x-warp: { ... }`, `x-agent-factory: { ... }`) rather than introducing unprefixed keys.
- **Documented primary-source drift between OFS `v0.1` (`open-factory-spec@a2e08ab`) and Warp's live examples (`warp-factory-examples@bcf817a`):**

| Area | Normative OFS `v0.1` (`open-factory-spec`) | `warp-factory-examples` (`v1alpha1`) | Source Citation |
| :--- | :--- | :--- | :--- |
| `schemaVersion` | `"0.1"` (const) | `v1alpha1` | `schemas/factory.schema.json#L17-L20` vs. `examples/multi-harness/factory.yaml#L1` |
| Unprefixed Warp keys | Rejected (`additionalProperties: false`, use `x-*`) | `alias`, `credentialStrategy`, `selfImprovement` at top level | `examples/sdlc-issue-to-pr/factory.yaml#L8-L9`, `examples/warp-default-blueprint/scorers/Code Quality/scorer.md#L19` |
| `workerRole` casing | Lowercase (`foreman`, `triage`, `spec`, `implement`, `review`, `verify`, `custom`) | UPPERCASE (`FOREMAN`, `IMPLEMENT`, `REVIEW`; also `MAIN` alias) | `schemas/common.schema.json#L57-L66` vs. `examples/multi-harness/workers/implementer/worker.md#L3`, `scripts/check_conventions.py#L209` |
| `harness.type` | Examples: `oz`, `claude-code`, `codex`, `gemini`, `pi` | Uses `claude` instead of `claude-code` | `schemas/common.schema.json#L300-L306` vs. `examples/multi-harness/workers/implementer/worker.md#L6` |
| `harness.auth.source` | Enum: `"secret"`, `"environment"` | Uses `managedSecret` | `schemas/common.schema.json#L232-L235` vs. `examples/multi-harness/workers/implementer/worker.md#L9` |
| Scorer `name` & paths | `name` required in frontmatter | `sdlc-issue-to-pr/scorers/review-quality/scorer.md` omits `name`; `warp-default-blueprint` uses spaces in dir slugs (`Code Quality`) | `schemas/scorer.schema.json#L6-L10` vs. `examples/sdlc-issue-to-pr/scorers/review-quality/scorer.md#L1-L18` |
| Legacy paths | `workers/<name>/worker.md`, `automations/<name>/automation.md` only | `validate_factory_files.py` still accepts `agents/<name>/agent.md`, flat `automations/<name>.md`, `skills/*.yaml` | `SPEC.md` §2 vs. `scripts/validate_factory_files.py#L116-L141` |
| Validation model | Static JSON Schema 2020-12 + `SPEC.md` invariants | Remote HTTP POST to `https://app.warp.dev/api/v1/factory-files/validate` (explicitly no local parser) | `scripts/validate_factory_files.py#L14-L23,L46-L47` |

---

## 3. Naming & Stage Conventions (Normative vs. Conventional)

### 3.1 Normatively Reserved Identifiers in OFS `v0.1`

OFS `v0.1` reserves **only two closed identifier sets**:
1. **Blueprint stage names** (`schemas/factory.schema.json#L221-L233`, `SPEC.md` §5.3): MUST NOT be `start`, `end`, or `foreman`, MUST NOT contain `/`, and MUST be globally unique across all nested scopes in the blueprint.
2. **`workerRole` enum** (`schemas/common.schema.json#L52-L68`): `foreman` (required on exactly one worker), `triage`, `spec`, `implement`, `review`, `verify`, `custom`, or `null` (resolves to `custom`).
   - **Important:** Worker *directory names* (`workers/<name>/`) and automation *directory names* (`automations/<name>/`) are **NOT** reserved. Single-worker factories like `code-review-only` (`workers/reviewer/`), `common-automations` (`workers/maintainer/`), and `ui-verification` (`workers/verifier/`) assign `workerRole: foreman` to their sole worker without naming the directory `foreman`.

### 3.2 Empirical Survey Across All 21 `warp-factory-examples` & Mapping to Our Pipeline Stages

| Pipeline Concept | OFS `v0.1` Normative Role / Status | Conventional Names in `warp-factory-examples` (21 factories) | Semantic Match vs. Our 3-Repo Pipeline (`fiber`, `Rubbley`, `ansible`) |
| :--- | :--- | :--- | :--- |
| **`implement`** | `workerRole: implement` (optional enum value) | Stage `implement` (6/11 blueprints: `warp-default-blueprint`, `sdlc-issue-to-pr`, `multi-harness`, `monorepo-product`, `product-change-implementation`, `related-services`); worker `implementer` (12/21) or `task-worker` (`warp-default-blueprint`); also `remediate`/`remediator` (`cve-remediation`) | **Strong match.** Aligns with `ansible` `implement` (`automations/implement.yaml`) and `fiber`/`Rubbley` `pickup` (`scheduled-routine-prompt.md` / `pickup-routine-prompt.md`). Key difference: OFS `implement` delivers a **draft PR** for review/human handoff; ours opens a ready PR with `Closes #<n>` and provenance/result markers. |
| **`wayfinding` / `spec`** | `workerRole: spec` (no `wayfinding` role) | Stage `spec` (`warp-default-blueprint`, `sdlc-issue-to-pr`, `product-change-implementation`), `research` (`warp-default-blueprint`), `plan` (`pqc-migration`); workers `spec`, `researcher`, `planner` | **Partial match.** OFS splits our single `wayfinding` stage into three distinct concepts: `research` (read-only lookup), `triage` (repro/issue filing), and `spec` (interactive human interview + committed spec on draft PR + `approval` gate). Our `wayfinding` (`ansible/automations/wayfinding.yaml`, `fiber/documentation/agents/wayfinding-routine-prompt.md`) advances asynchronous `wayfinder:research` / `grilling` / `prototype` tickets on GitHub maps before `/wayfinder-handoff` merges plans to `main` and emits `ready-for-agent` issues. |
| **`triage`** | `workerRole: triage` | Stage `triage` (`warp-default-blueprint`, `sdlc-issue-to-pr`), `intake`/`scope`/`assess` (other blueprints); worker `triage` (`sdlc-issue-to-pr`) | **⚠️ Terminology collision!** In OFS, `triage` is **issue intake triage** (investigating/reproducing/scoping an incoming bug or request). In `fiber`/`Rubbley`/`ansible`, `pr-triage` is **PR merge-risk classification** (deterministic rules `H1`–`H12` + LLM checks `J1`–`J5` emitting `merge:low-risk` / `merge:high-risk`). Avoid conflating the two names. |
| **`review`** | `workerRole: review` | Stage `review` (7/11 blueprints); worker `reviewer` (8/21) or `task-worker` (`warp-default-blueprint`) | **Partial match.** OFS `review` is adversarial code review (often on a second model/harness, e.g., Codex reviewing Claude in `multi-harness`), **explicitly advisory** ("Never approve or merge"). Our `pr-triage` combines deterministic hard rules (`scripts/pr_triage_rules.py`) + zero-tool/LLM judgment (`scripts/pr_triage_judge.py` / `pr-triage-routine-prompt.md`) and directly gates automated merging (`scripts/agent-merge.sh`). |
| **`fixup`** | **None** (no role or reserved name) | No `fixup` worker or stage in any of the 21 examples. Revisions loop back to `implement` via cyclic `to:` edges (`review → implement`, `handoff → work → implement`), or use a `correct` stage (`related-services`) | **Structural divergence.** OFS relies on persistent worker sessions re-entered via blueprint transitions (`warp-default-blueprint/factory.yaml#L427-L435`). Our `fiber`/`Rubbley` `fixup` routine (`fixup-routine-prompt.md`) is an independent scheduled single-shot Claude Code Cloud run that polls open PRs for CI failures / review comments and emits `<!-- pr-fixup v1 ... -->` markers. |

---

## 4. Primitive-by-Primitive Mapping: OFS `v0.1` ↔ `agent-factory/v1` ↔ 3-Repo Pipeline

| Dimension | Open Factory Spec (`v0.1`) | `snackpackgames/agent-factory/v1` | Live 3-Repo Pipeline (`fiber`, `Rubbley`, `ansible`) | Alignment & Delta |
| :--- | :--- | :--- | :--- | :--- |
| **Execution Backends / Providers** | `workerDefaults` / `worker` / `automation` declares `model` (runtime default harness) **XOR** `harness: {type, model, reasoningLevel?, auth?: {source: secret\|environment, secretName?}}`. Examples: `oz`, `claude-code`, `codex`, `gemini`, `pi` (`common.schema.json#L291-L321`). **One** harness per worker/automation. | Named `providers:` map in `factory.yaml` (`types.go#L48-L55`) with 4 concrete backend types routed via `CapabilitiesFor` (`providers.go#L12-L87`): `gemini-triggers`, `gemini-interactions`, `claude-code-schedule`, `claude-code-action`. Supports `agent`, `api_key_env`, `base_url`, `render_dir`, and **multi-provider fan-out** (`providers: [...]`) per automation. | `ansible`: `gemini-interactions` via GH Actions (`agent-factory exec`). `fiber` & `Rubbley`: `claude-code-schedule` (`/schedule` bootstrap) for pickup/wayfinding/fixup + `claude-code-action` (or Gemini API in `ansible`) for `pr-triage`. | **Gap in OFS:** `harness.type` names an *agent CLI*, not a *hosting/scheduling transport* (cannot distinguish `claude-code-schedule` vs. `claude-code-action`, nor `gemini-triggers` vs. `gemini-interactions`), lacks `agent`, `base_url`, `render_dir`, and cannot fan one automation out to multiple providers. |
| **Sandboxes / Environments** | `runners/<name>.yaml` (`platform.os/arch`, `linux.dockerImage` + `registryCredentialSecretName`, `mac.version`, `instanceShape: {vcpus, memoryGb}`, `setupCommands[]`, `capabilities.computerUse`) + separate `factory.yaml`/`worker.md` `networkPolicy: {allowedHosts, deniedHosts}` & `secrets[]` & `repositories[]` (`SPEC.md` §5.1, §5.5). | `environments/<name>.yaml` (`types.go#L76-L112`): `sandbox.type: remote`, `persist: bool` (7-day TTL warm cache), `bootstrap` (LLM prompt) + `bootstrap_model`, `sources[]` (`repository` \| `gcs` \| `inline` → `target`), literal `env` map, `network.allowlist[]` (`domain` + write-only `credential` ref + HTTP `transform` headers). Optional for Claude providers (`RequiresSandbox: false`). | `ansible/.agent-factory/environments/default.yaml`: persistent Gemini sandbox (`persist: true`, `bootstrap` pre-warms Rust/WASM/Go caches, mounts repo at `/workspace/repo`, attaches write-only `github-ansible-pat` & `github-ansible-git` to `api.github.com`/`github.com`). `fiber`/`Rubbley`: cloud-managed Claude environments (no `environments/`). | **Complementary models:** OFS excels at multi-OS/arch container specs (`dockerImage`, `vcpus`, `memoryGb`, `macos`, `computerUse`), while `agent-factory` owns Gemini-specific warm-sandbox persistence (`persist`, `bootstrap_model`), `gcs`/`inline` mounts, non-secret `env`, and **per-domain credential proxy injection** (`network.allowlist[].credential` + `transform`). |
| **Prompts, Templates & Skills** | Raw Markdown bodies in `worker.md`, `automation.md`, `stages/<name>.md` (referenced via `prompt: {file}`), plus on-demand `skills/<name>/SKILL.md` & `workers/<name>/skills/<name>/SKILL.md` (`SPEC.md` §3–§4). **No template registry or variable interpolation.** | `factory.yaml` `templates:` scheme map (`home: https://...` or local dir) + automation `prompt: {inline \| file \| template, vars: {KEY: VAL}}` with strict `{{VAR}}` substitution (`loader.go#L672-L798`) + automatic contract suffix (`RenderContract`) + `--template-dir` local override. **No `SKILL.md` loader.** | `ansible`: `home://prompts/{implement,wayfinding}-routine.template.md` with 7 `vars` (`PROJECT_NAME`, `REPO`, `DEFAULT_BRANCH`, `WORKSPACE_DIR`, `CONTEXT_FILE`, `TEST_CMD`, `EXTRA_RULES`). `fiber`/`Rubbley`: repo-local `*-routine-prompt.md` files (with `## The prompt` fenced `text` blocks) + `.claude/skills/**`. | **Bidirectional gap:** OFS has standardized `SKILL.md` discovery & precedence; `agent-factory` has cross-repo parameterized prompt templates (`home://...` + `{{VAR}}`), which is essential for sharing routines across `fiber`, `Rubbley`, and `ansible` without copy-paste drift. |
| **Run Contracts, Budgets & PR Guardrails** | Stage `inputs`/`outputs` are **free-form prose only** (`factory.schema.json#L371-L378`). No `verify` command re-execution, no `frozen_paths`, no token/cost/timeout/failure caps, no base-ref PR verifier. | Automation `objective` (`goal`, `done_when`, `out_of_scope`), `verify[]` (`{name, run}`), `output.artifacts[]`; Factory `guardrails` (`frozen_paths` defaulting to `.agent-factory/**` & `.github/workflows/**`, `hidden_verify[]`, `branch_root`, `max_daily_tokens`); `defaults`/`runtime` (`max_total_tokens`, `max_cumulative_tokens`, `execution_timeout_seconds`, `max_consecutive_failures`). Enforced by **`agent-factory check-pr`** reading base ref in a temp git worktree (`prcheck.go`, `contract.go`). | `ansible` sets `max_total_tokens` (400k), `max_cumulative_tokens` (600k–2.5M), `execution_timeout_seconds` (1200–1800s), `max_consecutive_failures` (3); `fiber`/`Rubbley` enforce frozen policy paths via `pr_triage_rules.py` rule `H1` and provenance via `<!-- agent-provenance v1 ... -->`. | **Major OFS gap.** OFS relies on prompt-level instructions and post-hoc LLM scorers; `agent-factory` enforces **fail-closed static budget caps** at `validate` time and **tamper-resistant base-ref execution checks** at PR time. |
| **Schedules, Triggers & Pre-Flight Queue Skip** | `automations/<name>/automation.md` supports `github`, `gitlab`, `linear`, `jira`, `slack`, `webhook`, and `schedule` (`cron_fired` in **UTC only**) with static AND `filter` predicates (`automation.schema.json#L135-L207`). **No pre-flight script/queue gate.** | Automations require 5-field `schedule` + IANA `time_zone` (e.g., `America/Los_Angeles`). Event-driven triggers live in GitHub Actions workflows (`examples/workflows/*.yml`). | `ansible`: `.github/workflows/agent-factory.yml` runs `scripts/check_factory_queue.py` (`$0 skip` when no open, unassigned, unblocked `ready-for-agent` / `wayfinder:*` issue without an open PR exists). `fiber`/`Rubbley`: Claude `/schedule` routines poll GitHub on Eastern-time crons. | **Bidirectional gap:** OFS has rich event/webhook trigger declarations (`github`, `linear`, `slack`, custom `webhooks/*.yaml`), while `agent-factory` supports IANA timezones (`America/Los_Angeles`) and our Actions wrapper supports zero-cost dynamic pre-flight queue gating (`check_factory_queue.py`). |
| **PR Triage & Auto-Merge** | Blueprint `review` stage is advisory; `gates` pause for human decisions; examples explicitly state *"Never approve or merge. A human merges"* (`multi-harness/factory.yaml#L55,L70`, `sdlc-issue-to-pr/factory.yaml#L141`). **No deterministic rule gate or auto-merge primitive.** | `check-pr` enforces contract & `verify`/`hidden_verify` pass/fail on PRs, but does not label risk or merge. | Three-stage deterministic+LLM gate across all 3 repos: (1) `pr_triage_rules.py` hard rules `H1`–`H12` (policy paths, diff size, CI checks, test-disabling regex, prompt-injection regex, closing links), (2) LLM judge (`pr_triage_judge.py` zero-tool Gemini JSON schema in `ansible`; `claude-code-action` in `fiber`/`Rubbley`) evaluating `J1`–`J5` (can only escalate `PASS` → `merge:high-risk`, fails closed `E0`), (3) `agent-merge.sh` (model-free, re-runs `H1`–`H12`, verifies SHA-pinned `pr-triage` commit status & zero base-branch file overlap, merges via batch test or branch-protected API). | **Fundamental philosophical divergence.** OFS assumes human-in-the-loop merge; our AFK pipeline intentionally automates low-risk merges behind a fail-closed deterministic + zero-tool-LLM defense-in-depth boundary. |
| **Evaluation, Offline Evals & Metrics** | `scorers/<slug>/scorer.md` (LLM-as-a-judge rubric returning classification `labels[]` with `score ∈ [0,1]`, `passingScore`, `samplingRate`, scoped to `workers`/`stages`/`task`, independent `scorerDefaults`) + `benchmarks/<suite>/suite.yaml` & `tasks/*.yaml` (40-hex SHA-pinned repo replay + `configurations[]` model/harness comparison matrix) (`SPEC.md` §5.7–§5.8). | None in `agent-factory/v1` DSL (run dashboard signals researched in [#22](./22-run-signals-apis-and-limits.md)). | `fiber/scripts/eval_pr_triage.py` replays snapshotted past PRs (`pr.md`, `issue.md`, `diff.patch`, merge-base tree) against `pr-triage-routine-prompt.md` (`tuning` + `holdout` sets, `--repeats`, `--model`). `fiber/scripts/factory_metrics.py` is **model-free** weekly GitHub REST telemetry (PR throughput, triage verdicts, fixup outcomes, `human-fix` regressions, queue depth, Actions minutes budget) filed as a closed issue with embedded JSON. | **Strong conceptual overlap on evals!** OFS `scorers/` + `benchmarks/` directly parallel `pr-triage` LLM judging (`J1`–`J5`) + `eval_pr_triage.py` replay suites, while OFS has **no** equivalent to `factory_metrics.py`'s model-free operational telemetry (throughput, Actions minutes, `human-fix` defect tracking). |

---

## 5. Gap, Compatibility & Engineering Constraints Analysis

### 5.1 Spec Gaps: What OFS `v0.1` Cannot Express Today (Without `x-agent-factory` Extensions)

To represent `agent-factory/v1` and our 3-repo pipeline in an OFS `v0.1` tree, **10 concrete capabilities** would have to be stuffed into `x-agent-factory:` extension blocks:

1. **Hosting/scheduling provider binding & multi-provider fan-out:** Distinguishing `claude-code-schedule` vs. `claude-code-action` vs. `gemini-triggers` vs. `gemini-interactions`, `agent` name, `api_key_env`, `base_url`, `render_dir`, and binding one automation to `providers: [...]`.
2. **Hard cost, token, timeout, and failure guardrails:** `max_total_tokens`, `max_cumulative_tokens`, `max_daily_tokens`, `execution_timeout_seconds`, `max_consecutive_failures`.
3. **Deterministic PR run contracts & base-ref verification:** `objective` (`goal`, `done_when`, `out_of_scope`), executable `verify[]`, secret `hidden_verify[]`, `frozen_paths[]`, `branch_root`, `output.artifacts[]`, and `<!-- agent-factory:result {...} -->` provenance blocks.
4. **IANA timezone scheduling:** OFS `schedule.cron` is UTC-only (`SPEC.md` §5.4, line 136); our factories schedule in `America/Los_Angeles` and `America/New_York` (handling DST shifts across `fiber`/`Rubbley` shared Claude subscription windows).
5. **Cross-repo parameterized prompt templates:** `templates:` scheme registries (`home://...`), `{{VAR}}` interpolation, and `--template-dir` local overrides (`loader.go#L711-L798`).
6. **Persistent warm sandboxes & proxy credential transforms:** `sandbox.persist`, `bootstrap` / `bootstrap_model`, `sources[]` (`gcs`/`inline`), literal `env` vars, and `network.allowlist[].credential` + HTTP header `transform` rules.
7. **Dynamic pre-flight skip hooks:** Running `check_factory_queue.py` (checking GitHub native `blocked_by` dependencies and linked open PRs) to skip idle runs at `$0`.
8. **Fail-closed deterministic PR risk rules + zero-tool judge + automated merge:** `H1`–`H12` rules, zero-tool structured JSON judge (`J1`–`J5`), and SHA-pinned auto-merge (`agent-merge.sh`).
9. **Model-free operational metrics & human-fix feedback markers:** `factory_metrics.py`, `<!-- human-fix v1 ... -->`, `<!-- regression-source v1 ... -->`.
10. **Non-coding / repo-less single-automation factories without a Foreman:** OFS strictly requires `workers/<name>/worker.md` with exactly one `workerRole: foreman` (`SPEC.md` §5.2), even for a simple single-cron repo factory.

### 5.2 What OFS `v0.1` Has That `agent-factory/v1` Lacks

Conversely, OFS `v0.1` defines mature declarative primitives that `agent-factory/v1` currently omits or leaves to ad-hoc workflow YAML:
- **Multi-repository factory scope** (`repositories[]` with `deferred: true` and per-worker/automation additive `requiredRepos`) — directly relevant to `fiber` + `fiber-ideas` cross-repo wayfinding (`fiber/documentation/agents/cloud-routines.md#L39`).
- **Event & custom webhook trigger declarations** (`github`, `linear`, `slack`, `webhooks/<name>.yaml`) — currently hardcoded in `.github/workflows/*.yml`.
- **Standardized `SKILL.md` packaging & precedence** (`skills/**` vs. `workers/<name>/skills/**`).
- **First-class LLM `scorers/` and SHA-pinned `benchmarks/`** (declarative equivalent of `pr-triage` judging rubrics + `eval_pr_triage.py`).
- **Declarative `mcpServers` & `cloudProviders` (GCP WIF / AWS IAM role) & multi-OS `runners/`** (Linux/macOS/Windows, `vcpus`/`memoryGb`, `computerUse`).
- **Multi-stage `blueprint` workflow graphs** with semantic transitions and explicit human `gates`.

### 5.3 Breaking Structural Differences vs. `agent-factory/v1`

| Axis | `agent-factory/v1` | OFS `v0.1` | Compatibility Impact |
| :--- | :--- | :--- | :--- |
| **Envelope & versioning** | Kubernetes-style `apiVersion: agent-factory/v1`, `kind: Factory\|Environment\|Automation`, `metadata.name` (`^[a-z0-9][a-z0-9-]*$`) | `schemaVersion: "0.1"` in `factory.yaml` only; no `kind`/`metadata`; path-derived identity for workers/automations/runners/webhooks | **100% disjoint root schema**; files cannot be dual-parsed as the same document format without a version/format discriminator. |
| **File layout & naming** | `.agent-factory/{factory.yaml, environments/<name>.yaml, automations/<name>.yaml}` (pure YAML, lowercase kebab-case regex) | `{factory.yaml, workers/<name>/worker.md, automations/<name>/automation.md, runners/<name>.yaml, ...}` (mixed YAML + Markdown frontmatter; spaces allowed in slugs) | Different directory structure and file extensions (`automations/<name>.yaml` vs. `automations/<name>/automation.md`). |
| **Unknown field handling** | Strict `yaml.Decoder.KnownFields(true)` (`loader.go#L120`); all schemas `"additionalProperties": false` with **no** `x-*` escape hatch | Strict core + open `^x-` `patternProperties` on every schema object | `agent-factory` currently rejects any `x-*` field; OFS rejects any unprefixed `agent-factory` field. |
| **Naming convention** | `snake_case` (`default_branch`, `time_zone`, `max_total_tokens`, `frozen_paths`) | `camelCase` (`schemaVersion`, `workerDefaults`, `networkPolicy`, `passingScore`) | Every shared field has a different casing. |

### 5.4 `agent-factory` Engineering Constraints

Any move toward OFS compatibility or importing OFS patterns into `snackpackgames/agent-factory` must satisfy four hard repository invariants (`AGENTS.md`):

1. **Zero extra Go dependencies (`go.mod` = Go `1.24.3` stdlib + `gopkg.in/yaml.v3` only):**
   - **No third-party JSON Schema validator library** (e.g. `santhosh-tekuri/jsonschema`) may be added. Validation must stay in hand-written Go validators over typed structs or `yaml.Node` trees.
   - **Markdown + YAML frontmatter parsing** is cheap and clean in pure stdlib + `gopkg.in/yaml.v3` (~50–80 LOC: normalize `\r\n`/`\r` → `\n`, split `---` fences, decode frontmatter).
   - **Duplicate YAML mapping key rejection** (required by OFS `SPEC.md` §3): `gopkg.in/yaml.v3` already rejects duplicate keys when unmarshaling into a Go `struct` or `map`, and can also be verified explicitly via `yaml.Node` traversal.
   - **`^x-` extension fields vs. `dec.KnownFields(true)` (`loader.go#L120`):** `yaml.Decoder.KnownFields(true)` rejects unknown fields including `x-*`. Supporting `x-*` while still rejecting typos on core keys requires either decoding into a `yaml.Node` first (validating that every unknown key matches `^x-`, then decoding core fields) or using an `,inline` `map[string]any` with explicit key-prefix validation.
   - **Symlink refusal** (`SPEC.md` §2): enforceable cleanly with stdlib `os.Lstat` + `filepath.EvalSymlinks` (or Go 1.24's new **`os.Root`** safe directory-traversal API!).
2. **Exact JSON Schema lockstep (`TestJSONSchemasMatchGoDSLTypes` in `internal/config/schema_test.go#L72-L130`):**
   - `schema_test.go` asserts **exact bijective equality** between `reflect.TypeOf(T)`'s `yaml` struct tags and `schemas/*.json`'s `properties` keys across all 19 Go config structs, plus `SupportedProviderTypes()` == `providerConfig.type.enum`.
   - Adding any field to `internal/config/types.go` requires adding the exact same property to `schemas/*.json` (and vice versa). If we ever add an OFS importer/exporter or `x-*` support, either:
     - keep it in a **separate package** (e.g., `internal/ofs/`) with its own OFS-derived schemas so `agent-factory/v1` (and future `v2`) lockstep tests stay airtight, or
     - update `schemaPropKeys` in `schema_test.go` to explicitly account for `patternProperties: { "^x-": {} }` without weakening bijection checks on core properties.
3. **Capability-driven provider routing (`internal/config/providers.go#L25-L96`):**
   - Any new execution mode (e.g., an OFS/Warp runtime provider or scorer execution mode) MUST be registered once in `providerCapabilities` and routed via `CapabilitiesFor`, never via ad-hoc `switch provider.Type` statements.
4. **CI & Cross-OS gates (`.github/workflows/ci.yml`):**
   - `gofmt -l .`, `go vet ./...`, `go mod tidy`, `go test -race -count=1 ./...` with **≥ 75% statement coverage**, 5s `testing.F` fuzzing, live composite `action.yml` check, and Windows temp-repo writability cleanup. Note that OFS's allowing arbitrary directory names (including spaces like `scorers/Code Quality/`) requires careful path handling and cross-OS fuzz coverage on Windows (`windows-latest` CI).

---

## 6. Concrete Takeaways for Wayfinder Map #1 (`Portable Agent Pipeline Templates`)

1. **Keep `agent-factory/v1` → `v2` as our canonical execution & guardrail DSL.** Do **not** rewrite `.agent-factory/` into OFS `v0.1`: our single-shot cron pipeline, multi-provider fan-out (`claude-code-*` + `gemini-*`), hard token/timeout caps, `templates:` + `{{VAR}}` parameterization, and base-ref `check-pr` guardrails are load-bearing and have no native home in OFS `v0.1`.
2. **Adopt OFS's `SKILL.md` standard (already aligned with Claude Code / Antigravity skills) for shared procedural knowledge** across `fiber`, `Rubbley`, and `ansible`, keeping parameterized routine prompts in `agent-factory` templates (`templates:` + `vars:`).
3. **Watch the `triage` naming trap across our 3 repos:** Keep our PR risk gate explicitly named **`pr-triage`** (never bare `triage`), because OFS `v0.1` uses `triage` (`workerRole: triage`) strictly for issue-intake triage. Our existing routine names (`pickup`/`implement`, `wayfinding`, `fixup`, `pr-triage`) are unambiguous and map cleanly onto `agent-factory` automations.
4. **Steal the best OFS `v0.1` design ideas selectively for `agent-factory/v2`:**
   - **Multi-repo references (`repositories[]` / `requiredRepos`)** to express cross-repo routines like `fiber` ↔ `fiber-ideas` wayfinding declaratively.
   - **Declarative `scorers/` (Markdown rubric + classification labels + `passingScore`)** as a clean portable format for unifying `pr-triage`'s LLM judgment prompt (`J1`–`J5`) and offline replay evals (`eval_pr_triage.py`) across `fiber`, `Rubbley`, and `ansible`.
   - **Optional `x-*` extension namespace** (if we ever want third-party metadata or an `agent-factory export --format ofs` bridge emitting a valid OFS `v0.1` tree with `x-agent-factory:` carrying guardrails, budgets, and provider bindings).
5. **Do not target `warp-factory-examples`'s `v1alpha1` schema:** Wait until Warp's own validator and examples converge onto `schemaVersion: "0.1"` before investing in any bidirectional OFS tooling.
