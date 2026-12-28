# Agent Factory

Autonomous agent orchestration, the shared agent pipeline it distributes to **Adopter** repositories, and multi-repo operational observability across GitHub repositories and agent providers.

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

### Distribution

**Adopter**:
A repository that runs the shared agent pipeline, such as `fiber`, `Rubbley`, or `ansible`.
_Avoid_: Consumer, downstream, game repo (when meaning the pipeline relationship)

**Central Artifact**:
Pipeline logic that runs only inside a GitHub Actions job and that an Adopter calls by reference at a pinned version, never copies.
_Avoid_: Shared workflow, upstream script

**Rendered Artifact**:
A file produced from agent-factory's canonical source and checked into an Adopter because an agent must read it in a local checkout.
_Avoid_: Synced file, vendored file, generated file

**Repo-Owned Artifact**:
A file that belongs to one Adopter alone and that the pipeline only calls through a declared Extension Hook.
_Avoid_: Local override, customization

**Extension Hook**:
A declared point where an Adopter adds its own gate or check to the shared pipeline.
_Avoid_: Plugin, override

**Template Parameter**:
A per-Adopter value that the shared pipeline is written against, such as the base branch or the docs root.
_Avoid_: Setting, config var

### Standards

**OFS-Aligned**:
Adopting the Open Factory Spec's file formats for skills, scorers, and repositories without claiming conformance to the spec as a whole.
_Avoid_: OFS-conformant, OFS-compatible

**Engineering Standards**:
The opt-in `standards` block of a factory: rules, import boundaries, duplicate protection, permissions, and instruction budgets that every Routine is told about and the Validity Gate enforces.
_Avoid_: Guidelines, best practices, conventions

**Repository Rule**:
A one-sentence rule paired with the command that proves it holds, declared under `standards.rules`.
_Avoid_: Invariant (for unenforced prose), convention

**Instruction File**:
A file an agent loads into every run, such as `AGENTS.md` or `CLAUDE.md`, held to a line budget.
_Avoid_: Prompt, rules file, context file

### Pipeline

**Routine**:
An LLM-backed recurring workflow declared in an Adopter's factory configuration (`implement`, `wayfinding`, `fixup`, or `pr-triage`).
_Avoid_: Job, cron, scheduled task (when referring to an LLM automation)

**Pipeline Stage**:
A model-free GitHub Actions workflow (`agent-merge` or `factory-metrics`) shipped as a Central Artifact alongside Routines.
_Avoid_: Automation (for model-free stages)

**PR Triage**:
Merge-risk classification of a pull request into `merge:low-risk` or `merge:high-risk` to decide whether it may auto-merge or needs human review.
_Avoid_: Triage (bare; conflicts with OFS issue-intake triage), code review

**Validity Gate**:
Base-ref enforcement (`check-pr`) that an unattended agent pull request respects `frozen_paths`, its run contract, and verify commands, failing CI on violation.
_Avoid_: Risk triage, linter

**Evidence**:
A typed report that the Validity Gate regenerates itself and checks against assertions from the base ref.
_Avoid_: Artifact (agent-reported and only checked for presence), proof

**Needs Review**:
The Validity Gate verdict for a pull request where nothing failed but declared Evidence leaves a claim unproven.
_Avoid_: Soft fail, warning, inconclusive

**Scorer**:
An OFS-Aligned rubric file (`scorer.md`) used to classify pull request risk in live PR Triage and offline replay evals.
_Avoid_: Judge prompt (for the canonical artifact), metrics report

**Provenance Marker**:
The lightweight `agent-provenance v1` pull request footer identifying which Routine (or interactive session) authored a pull request.
_Avoid_: Result block, provenance header

**Result Block**:
The structured `agent-factory:result` JSON block at the end of an unattended agent pull request, proving the run satisfied its declared contract for the Validity Gate.
_Avoid_: Run Receipt (the CI-hosted usage summary), provenance header
