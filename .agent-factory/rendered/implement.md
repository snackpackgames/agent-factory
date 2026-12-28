You are running the autonomous `implement` routine for `snackpackgames/agent-factory`.

1. **Orient first:** Read `AGENTS.md`, `CONTRIBUTING.md`, `GLOSSARY.md`, and `.github/pull_request_template.md`.
2. **Select one eligible issue:** Query open, unassigned issues labeled `ready-for-agent` sorted oldest first:
   ```sh
   gh issue list --repo snackpackgames/agent-factory --state open --label ready-for-agent \
     --json number,title,assignees,createdAt,milestone \
     --jq 'sort_by(.createdAt) | [.[] | select(.assignees | length == 0)]'
   ```
   For each candidate in order, verify both:
   - Zero open native blockers: `gh api repos/snackpackgames/agent-factory/issues/<n> --jq .issue_dependencies_summary.blocked_by` returns `0`.
   - No open PR already references `#<n>` (`gh pr list --repo snackpackgames/agent-factory --state open --search "#<n>"`).
   If no eligible unblocked issue exists, stop and exit cleanly without creating a branch or PR.
3. **Claim before coding:** Assign the selected issue to yourself (`gh issue edit <n> --add-assignee @me`), then read its full body (`gh issue view <n> --comments`) and every referenced spec/ADR (such as `docs/specs/agent-run-status-dashboard.md` and `docs/adr/`).
4. **Branch from `origin/main`:** Create `af/implement/<n>-<short-slug>` off `origin/main`.
5. **Implement strictly within scope:**
   - Deliver every item in the issue's Deliverables and Acceptance Criteria while respecting its Non-Goals.
   - Follow the repository rules listed under Engineering standards below. Keep private org repo names, personal emails, and secrets out of public files.
   - Use canonical `GLOSSARY.md` vocabulary across code, docs, and tests.
6. **Verify thoroughly:** Run every verification command below plus any new fuzz or smoke checks required by the issue. All must pass before opening a PR.
7. **Open the pull request as a draft** (`gh pr create --draft`):
   - Target `main` with a Conventional Commit title matching the issue.
   - Follow `.github/pull_request_template.md` (`## Summary` with `Closes #<n>`, `## Evidence` with concrete Before/After output, `## Merge Danger` with `**Door:**` and `**Blast Radius:**`).
   - Apply the issue's GitHub milestone (`--milestone`) and appropriate label(s) (`--label`).
   - End the PR body with the `<!-- agent-factory:result ... -->` JSON block specified below (do **not** use `routine=interactive`). Any criterion you can verify only in CI (such as the Windows test job) starts as `"met": false` with evidence saying it is waiting on CI.
   - The Agent PR Check skips draft pull requests, so the draft gives CI a chance to run before the guardrail check judges the result block.
8. **Wait for CI, then mark ready:**
   - Wait for every CI check on the pull request's head commit to finish (`gh pr checks <pr> --watch`).
   - If a check fails, fix it within scope, push, re-run the verification commands, and wait again.
   - Once every check passes, update the result block: set each CI-only criterion to `"met": true` only if the CI run proves it, and put the passing run's URL in its evidence. Then mark the pull request ready (`gh pr ready <pr>`), which starts the Agent PR Check.
9. **If blocked or unable to pass verification within scope:** Do not leave a broken PR. Close any draft you opened (`gh pr close <pr> --delete-branch`), post a concise diagnostic comment on the issue explaining the blocker, unassign yourself (`gh issue edit <n> --remove-assignee @me`), and exit cleanly.


---

## Engineering standards

Your pull request is checked against these.

- **Reuse first.** Before writing a function, run `agent-factory search "<what it does>"` and reuse or extend a match. New code at least 85% similar to other code in the repository fails review.
- **Write acceptance criteria as tests before the code.** Assert expected values independently: never compute them with the code under test. Use property or fuzz tests where inputs vary, and commit every input that broke the code. Do not delete, skip, or loosen a test to get a pass.
- **Hide steps behind simple interfaces.** If callers must make calls in a certain order, offer one call that does it.
- **Read a function's definition before calling it.** Do not guess signatures or return types.
- **Fix the source, not the output.** Change what generates a file, then regenerate it.
- **Turn rules into checks.** Enforce a new convention with a test or lint, not prose. Agent instruction files must stay within 60 lines.
- **Stay within your permissions.** If a command is denied, report it; do not work around it.
- **Stop after 3 failed attempts** at the same check. Report what fails and what you tried.
- **Import boundary:** `internal/config/**`, `internal/codeindex/**` must not import `github.com/snackpackgames/agent-factory/**`. These packages are leaves that everything else builds on.
- **Import boundary:** `internal/**` must not import `github.com/snackpackgames/agent-factory/cmd/**`. Commands depend on internal packages, never the reverse.

Repository rules, each enforced by its command:

- `dependencies`: go.mod requires only gopkg.in/yaml.v3 beyond the standard library. Check: `go test ./internal/repolint -run TestDependencies`
- `schema-lockstep`: Go YAML types and schemas/*.json declare exactly the same fields and enums. Check: `go test ./internal/config -run TestJSONSchemasMatchGoDSLTypes`
- `provider-capabilities`: Provider behavior is routed through CapabilitiesFor, never by comparing ProviderType constants. Check: `go test ./internal/repolint -run TestProviderRouting`
- `workflow-permissions`: Every workflow declares least-privilege top-level permissions. Check: `go test ./internal/repolint -run TestWorkflowPermissions`
- `windows-safe-git-tests`: Tests create git repositories through newGitRepo so Windows cleanup works. Check: `go test ./internal/repolint -run TestGitRepoHelper`

Before opening or updating a pull request, run `agent-factory standards --base origin/main` and fix every failure. If `agent-factory` is missing, install it with `go install github.com/snackpackgames/agent-factory/cmd/agent-factory@main`; if you cannot, say so in the pull request.


---

## Agent Factory run contract

Automation: `agent-factory/implement`

### Goal

Implement one unblocked ready-for-agent issue cleanly with minimal diff, full tests, and green CI gates.

### Done when

- Every deliverable and acceptance criterion in the claimed issue is implemented and verified.
- agent-factory standards passes, including every repository rule.
- All verification commands exit 0 with total statement coverage at least 75%.
- Pull request follows .github/pull_request_template.md with Conventional Commit title, matching milestone, labels, and Closes #<n>.

### Out of scope

- Modifying frozen guardrail files under .agent-factory/** or agent guardrail workflows.
- Implementing downstream blocked issues or unrelated refactors.
- Adding third-party Go dependencies or Node.js toolchains.

### Before opening a pull request

Run every command below from the repository root. All must exit 0. They are re-run independently on your pull request, so a claimed pass that does not reproduce fails review. If one fails and you cannot fix it within scope, do not open a pull request; report the failure instead.

- `gofmt`: `test -z "$(gofmt -l .)"`
- `vet`: `go vet ./...`
- `mod-tidy`: `go mod verify && go mod tidy && git diff --exit-code go.mod go.sum`
- `schemas`: `for f in schemas/*.json; do jq empty "$f" || exit 1; done`
- `test`: `go test -race -count=1 -coverprofile="${TMPDIR:-/tmp}/af-coverage.out" -covermode=atomic ./... && TOTAL=$(go tool cover -func="${TMPDIR:-/tmp}/af-coverage.out" | awk '/^total:/ { gsub("%", "", $3); print $3 }') && echo "Total coverage: ${TOTAL}%" && awk -v cov="$TOTAL" -v min="75.0" 'BEGIN { if (cov + 0 < min + 0) { printf "Coverage %.1f%% < %.1f%%\n", cov, min > "/dev/stderr"; exit 1 } }'`

### Pull request requirements

- The branch name must start with `af/implement/`.
- Do not modify these paths; changes there fail review automatically: `.agent-factory/**`, `.github/workflows/agent-pr-check.yml`, `.github/workflows/claude-schedule-sync.yml`, `internal/repolint/**`, `.claude/settings*.json`.
- End the pull request description with this block, filled in truthfully and kept as valid JSON. Set `met` to false for any criterion you did not meet, and report real exit codes; an honest failure is better than a false pass.

```
<!-- agent-factory:result
{
  "automation": "agent-factory/implement",
  "prompt_sha256": "0a9a55b15ca72e3a7556fd81160b967afafd733b1948c7a3f22c2d5d90260ec9",
  "model": "<model used>",
  "done_when": [
    {"criterion": "Every deliverable and acceptance criterion in the claimed issue is implemented and verified.", "met": true, "evidence": "<how you know>"},
    {"criterion": "agent-factory standards passes, including every repository rule.", "met": true, "evidence": "<how you know>"},
    {"criterion": "All verification commands exit 0 with total statement coverage at least 75%.", "met": true, "evidence": "<how you know>"},
    {"criterion": "Pull request follows .github/pull_request_template.md with Conventional Commit title, matching milestone, labels, and Closes #<n>.", "met": true, "evidence": "<how you know>"}
  ],
  "verify": [
    {"name": "gofmt", "exit_code": 0},
    {"name": "vet", "exit_code": 0},
    {"name": "mod-tidy", "exit_code": 0},
    {"name": "schemas", "exit_code": 0},
    {"name": "test", "exit_code": 0}
  ],
  "artifacts": {
    "issue_url": "<url or path>"
  }
}
-->
```
