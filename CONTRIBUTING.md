# Contributing to `agent-factory`

## Development Setup

- Go `1.24+` (see `go.mod`). Keep runtime and test code free of additional third-party dependencies beyond `gopkg.in/yaml.v3`.
- Before opening a PR, run the same checks CI enforces (`.github/workflows/ci.yml`):

```bash
make check     # gofmt, vet, rendered prompts, race tests, standards, security scan, fuzzing
make mutate    # optional: operator changes on your lines that no test notices
```

- Total statement coverage must stay at or above 75%.
- When fuzzing finds a failing input, commit the file Go writes under `testdata/fuzz/` with the fix.
- Repository rules live in `.agent-factory/factory.yaml` under `standards.rules`, each with a test (mostly in `internal/repolint`). To add a rule, add its check first. See [`docs/standards.md`](docs/standards.md).

- When editing Go YAML types in `internal/config/types.go` or `internal/config/providers.go`, update `schemas/*.json` in the same PR. `TestJSONSchemasMatchGoDSLTypes` fails closed on any struct-to-schema or provider-enum drift.
- When adding or modifying provider capabilities or DSL features, update the corresponding example under `examples/` and its mock integration test in `cmd/agent-factory/integration_test.go`.

## Pull Request Template

All PRs follow [`.github/pull_request_template.md`](.github/pull_request_template.md):

1. **`## Summary`** — Concise visual overview (diagram, diff sketch, or shallow file tree) plus issue link (`Closes #<n>` or `Refs #<n>`).
2. **`## Evidence`** — Concrete Before/After execution proof (`go test`, CLI output, coverage delta).
3. **`## Merge Danger`** — Classify rollback risk (`**Door:** one-way | two-way`) and scope (`**Blast Radius:** minimal | low | medium | high`).

## Default PR Metadata

Apply these metadata fields to every PR when opening it (e.g., via `gh pr create`):

| Field | Convention |
| :--- | :--- |
| **Title** | Conventional Commit format: `feat(scope): ...`, `fix(scope): ...`, `test(scope): ...`, `docs(scope): ...`, `refactor(scope): ...`, `chore(scope): ...` |
| **Milestone** | Assign the matching GitHub milestone (`Claude Code and Gemini Parity`, `Portable Agent Pipeline Templates`, or `agent-factory/v2 Guardrails & Contracts`) |
| **Labels** | Add at least one relevant label (`enhancement`, `bug`, `documentation`, etc.) |
| **Issue link** | Reference the originating issue (`Closes #<n>` or `Refs #<n>`) in `## Summary` |

### Agent-Authored PR Metadata

- **Interactive coding agents** (e.g., Claude Code, Gemini CLI, Codex): include the `agent-provenance v1` HTML comment at the end of the PR description:

  ```html
  <!-- agent-provenance v1 routine=interactive -->
  ```

  Canonical routine values (matching issue #10): `pickup`, `fixup`, `wayfinding`, `pr-triage`, `interactive`.

- **Scheduled `agent-factory` automations**:
  - Open branches under `<guardrails.branch_root><automation>/...` (default `af/<automation>/...`, unless `branch_root: ""` is configured).
  - End the PR description with the `<!-- agent-factory:result ... -->` JSON block emitted by the automation's run contract. `agent-factory check-pr` evaluates frozen paths, criteria, artifacts, and `verify`/`hidden_verify` commands from the PR's base ref.

## Roadmap & Milestones

Track roadmap work through GitHub Issues and Milestones on `snackpackgames/agent-factory`:

- **Claude Code and Gemini Parity** — End-to-end parity and validated examples across `claude-code-schedule`, `claude-code-action`, `gemini-triggers`, and `gemini-interactions`.
- **Portable Agent Pipeline Templates** — Shared cross-repo pipeline templates and sync workflow (`#1`, `#10`).
- **agent-factory/v2 Guardrails & Contracts** — Mandatory `objective`/`verify` in v2, unified provenance markers, and release hardening.
