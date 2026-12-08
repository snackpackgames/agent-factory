# AGENTS.md

Repository guidance for coding agents working in `snackpackgames/agent-factory`.

## Issue Tracker & Roadmap

- **Tracker:** GitHub Issues and Milestones on `snackpackgames/agent-factory` via `gh` CLI.
- **Active milestones:** `Claude Code and Gemini Parity`, `Portable Agent Pipeline Templates`, `agent-factory/v2 Guardrails & Contracts`.
- Map-level roadmap tickets carry the `wayfinder:map` label.

## Unwritten Repo Invariants

- **Zero extra dependencies:** Keep `go.mod` limited to the Go standard library plus `gopkg.in/yaml.v3` (use `testing/quick`, `testing.F`, and `httptest` for tests).
- **Schema lockstep:** Any edit to YAML struct tags in `internal/config/types.go` or `ProviderType` in `internal/config/providers.go` requires a matching edit in `schemas/*.json` (`TestJSONSchemasMatchGoDSLTypes` enforces exact bijective equality).
- **Provider capabilities:** Register new provider types once in `internal/config/providers.go`; route CLI behavior through `CapabilitiesFor` rather than ad-hoc type switches.
- **CI gates (`.github/workflows/ci.yml`):** `gofmt -l .` clean, `go vet ./...`, `go mod tidy` clean, `go test -race -count=1 ./...` with >=75% total statement coverage, 5s fuzz checks, and live composite `action.yml` verification.
- **Cross-OS tests:** Git marks `.git/objects/*` read-only on Windows; make temp git repos writable in `t.Cleanup` so `windows-latest` CI passes.

## Opening or Updating a Pull Request

Read [`CONTRIBUTING.md`](CONTRIBUTING.md) and [`.github/pull_request_template.md`](.github/pull_request_template.md) before creating or editing any PR. Apply every required metadata item by default:

1. **Template:** Use `## Summary`, `## Evidence` (Before/After), and `## Merge Danger` (`**Door:**`, `**Blast Radius:**`).
2. **GitHub metadata:** Set a Conventional Commit title, assign the matching milestone (`--milestone`), apply label(s) (`--label`), and link the issue (`Closes #<n>` / `Refs #<n>`).
3. **Interactive agent provenance:** End the PR body with `<!-- agent-provenance v1 routine=interactive -->`.
4. **Scheduled automation PRs:** Use branch prefix `<branch_root><automation>/` (default `af/<automation>/`) and end with the `<!-- agent-factory:result ... -->` JSON block required by `check-pr`.

## Agent skills

### Issue tracker

GitHub Issues on `snackpackgames/agent-factory` via `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-role vocabulary (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context (`GLOSSARY.md` and `docs/adr/` at repo root, created lazily). See `docs/agents/domain.md`.
