# Agent Factory

Autonomous agent orchestration and multi-repo operational observability across GitHub repositories and agent providers.

## Language

### Run Observability

**Run Outcome**:
The canonical terminal or active state of an agent run across all providers: `Running`, `Succeeded`, `Idle Skipped`, `Incomplete`, `Failed`, or `Cancelled`.
_Avoid_: Run conclusion, exit status, raw job status

**Idle Skip**:
A scheduled automation run that exited cleanly at pre-flight without invoking an LLM because there was no eligible work in the queue (`Idle Skipped`).
_Avoid_: No-op success, empty run, skipped failure

**Incomplete Run**:
An agent run that stopped before finishing its objective due to a configured token, turn, spend, or wall-time cap (`Incomplete`), distinct from an execution crash.
_Avoid_: Soft failure, budget crash

**Cron Delay**:
The elapsed time between a scheduled run's declared cron tick and when execution actually began, tracked orthogonally to Run Outcome.
_Avoid_: Schedule failure, missed run

**Side-Effect-Only Automation**:
An automation whose provider exposes no run-history read API, so its activity can only be inferred from resulting repository artifacts such as pull requests, comments, or commits.
_Avoid_: Unmonitored automation, opaque job

**Quiet (Unobserved)**:
The warning state for a Side-Effect-Only Automation when unblocked eligible work has sat past its expected cadence with no observed repository activity.
_Avoid_: Silent failure, offline routine

**Run Receipt**:
A small, sanitized structured summary emitted by a CI-hosted agent run capturing execution outcome, token usage, estimated cost, and cap/error diagnostics without exposing raw logs.
_Avoid_: Execution dump, scraped log

**On-Demand Diagnostic**:
A read-only provider detail fetch triggered interactively by a maintainer to inspect a specific run's steps or errors without modifying state.
_Avoid_: Live write action, log scrape

**Observed Side Effect**:
An inferred repository footprint—such as an agent-authored pull request, comment, or commit—produced by a Side-Effect-Only Automation and tracked without a Run Outcome so it never inflates direct run tallies.
_Avoid_: Synthetic run, fake run, inferred run

### Health & Work Queues

**Repo Health**:
The operational pipeline status of a tracked repository (`Broken`, `Degraded`, `Healthy`, or `Auxiliary`/`Paused`), measuring automation reliability and budget safety rather than normal human review volume.
_Avoid_: Repo status, overall score

**Stuck Issue**:
An open `ready-for-agent` issue that has at least one assignee, no linked open pull request, and no activity beyond the configured staleness window.
_Avoid_: Abandoned issue, stale ticket

**Merge Gate**:
The set of open agent-authored pull requests awaiting triage, automated merge, fix-up resolution, or human review.
_Avoid_: PR backlog, review list

**Ready Queue**:
The set of open `ready-for-agent` issues partitioned into unblocked-and-unclaimed work, blocked work (including cross-repo dependencies), and claimed or stuck work.
_Avoid_: Issue backlog, todo list

### Repository Roles

**Auxiliary Repo**:
A tracked repository that supplies cross-repo context (such as ideation maps or cross-repo blockers) rather than running autonomous agents itself, excluded from missing-run alarms.
_Avoid_: Inactive repo, ignored repo

### Multi-Repo Aggregation

**Dashboard Registry**:
The central declaration of tracked repositories, their active or Auxiliary Repo roles, manual workflow or routine mappings for unmigrated repositories, and Safe Action allowlists, overlaid with live `.agent-factory/` discovery.
_Avoid_: Repo list, global config, polling manifest

**Repo Snapshot**:
The self-contained, point-in-time operational state assembled for a single tracked repository—combining Repo Health, automation statuses, Merge Gate, Ready Queue, runs, Observed Side Effects, and source sync status.
_Avoid_: Repo payload, cached dashboard, repo summary

**Org Roll-Up**:
The multi-repository operational overview derived purely by folding tracked Repo Snapshots into prioritized Needs Attention tiers, per-repository health rows, and aggregate usage totals.
_Avoid_: Global dashboard, cross-repo cache, master view

### Safe Actions & Access

**Safe Action**:
A bounded, reversible operational remediation invoked through the dashboard's write seam that repairs queue or run state without editing repository code, pull requests, or factory configuration.
_Avoid_: Control plane edit, admin command, arbitrary dispatch

**Action Audit Entry**:
An append-only record of a Safe Action attempt—whether succeeded, blocked by guardrails, or failed—capturing who initiated it, the target, the verified preconditions, and the outcome.
_Avoid_: Action log, click history

**Viewer**:
An authenticated dashboard role permitted to inspect operational observability data and trigger On-Demand Diagnostics, without permission to invoke Safe Actions.
_Avoid_: Guest, anonymous user

**Operator**:
An authenticated dashboard role permitted both to inspect observability data and to invoke guarded Safe Actions when write execution is enabled.
_Avoid_: Superuser, repo admin
