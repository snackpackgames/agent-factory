# AGENTS.md

Repository guidance for coding agents working in `snackpackgames/agent-factory`.

## Before You Write Code

- Run `go run ./cmd/agent-factory search "<what you need>"` and reuse or extend a match.
- Repository rules are tests, listed with their commands under `standards.rules` in [`.agent-factory/factory.yaml`](.agent-factory/factory.yaml). Add a new rule there with a check, not here as prose ([why](docs/standards.md)).
- Before opening a PR, run `go run ./cmd/agent-factory standards` plus the checks in [`CONTRIBUTING.md`](CONTRIBUTING.md#development-setup).

## Opening or Updating a Pull Request

Read [`CONTRIBUTING.md`](CONTRIBUTING.md) and [`.github/pull_request_template.md`](.github/pull_request_template.md) before creating or editing any PR. Apply every required metadata item by default:

1. **Template:** Use `## Summary`, `## Evidence` (Before/After), and `## Merge Danger` (`**Door:**`, `**Blast Radius:**`).
2. **GitHub metadata:** Set a Conventional Commit title, assign the matching milestone (`--milestone`), apply label(s) (`--label`), and link the issue (`Closes #<n>` / `Refs #<n>`).
3. **Interactive agent provenance:** End the PR body with `<!-- agent-provenance v1 routine=interactive -->`.
4. **Scheduled automation PRs:** Use branch prefix `<branch_root><automation>/` (default `af/<automation>/`) and end with the `<!-- agent-factory:result ... -->` JSON block required by `check-pr`.

## Reference

- **Issue tracker:** GitHub Issues and Milestones via `gh`; map-level roadmap tickets carry `wayfinder:map`. See `docs/agents/issue-tracker.md`.
- **Triage labels:** `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.
- **Domain docs:** `GLOSSARY.md` and `docs/adr/`. See `docs/agents/domain.md`.
