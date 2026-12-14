---
status: accepted
---

# Hybrid Central Collector and Normalized Observability Model

We assemble multi-repo agent observability through a **hybrid central collector**—polling GitHub via an org-installed GitHub App (with `ETag` conditional requests) and Gemini APIs, while ingesting optional CI-emitted **Run Receipt** artifacts—to build one self-contained **Repo Snapshot** per repository and fold them purely into an **Org Roll-Up**. Within that schema (`schema_version: "observability/v1"`, locked in `schemas/`), `Run` is strictly reserved for directly observed executions (carrying a non-null 6-state `Run Outcome` and attempt-scoped composite ID), whereas `claude-code-schedule` footprints are modeled separately as `ObservedSideEffect` records with no `Run Outcome`.

## Considered Options

- **Per-repo CI-pushed JSON snapshots:** Rejected because scheduled self-polling workflows burn GitHub's 2,000 min/month Free Actions quota on private repositories (`fiber`), cannot resolve cross-repo `blocked_by` edges (`fiber` ↔ `fiber-ideas`) using a repo-scoped `GITHUB_TOKEN`, introduce cron lag, and block progressive visibility until every repo is instrumented.
- **Pure live request-time fan-out:** Rejected because fetching job steps, artifact ZIPs, and Gemini interactions on page load causes high latency, risks secondary rate limits, and breaks under transient upstream errors or Gemini Free-tier 1-day interaction expiry.
- **Single flat `Run` type with nullable `outcome` for `Side-Effect-Only Automation`s:** Rejected because nullable outcomes leak into roll-up aggregations and risk inflating run counts or fabricating synthetic `Succeeded` runs for `claude-code-schedule`, which exposes no public read/history API.

## Consequences

- Each `Repo Snapshot` is standalone—lazily embedding resolved cross-repo `blockers[]`, per-source `SourceSyncState` (stale-while-revalidate on transient errors; explicit `Broken` on private-repo `404`/App coverage gaps), and private-repo billed Actions minutes across **all** workflows (`agent` vs. `other_ci`)—so `BuildOrgRollup([]RepoSnapshot, now)` stays a pure, deterministic, unit-testable function.
- A thin vendor-agnostic persistence boundary (`SnapshotStore` / `RunCache`, concrete backend chosen separately) caches immutable terminal attempt-scoped `Run` records (`gh:<owner>/<repo>:<run_id>:<run_attempt>`), parsed `Run Receipt`s, `ETag`s, and latest `Repo Snapshot`s within the 30-day v1 retention window.
- A central **Dashboard Registry** overlaid with default-branch `.agent-factory/` auto-discovery gives unmigrated repositories (`fiber`, `Rubbley`, `cosmicparade`, `fiber-ideas`) immediate observability and supplies the server-side allowlists required by the post-v1 `Safe Action` seam.
