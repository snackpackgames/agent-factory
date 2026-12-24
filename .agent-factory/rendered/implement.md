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
   - Uphold all `AGENTS.md` invariants: zero extra `go.mod` dependencies beyond Go stdlib + `gopkg.in/yaml.v3`, exact bijective `schemas/*.json` lockstep, `CapabilitiesFor` provider routing, Windows-safe `t.Cleanup` for temp git repos/files, and zero private org repo names, personal emails, or secrets in public files.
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

## Agent Factory run contract

Automation: `agent-factory/implement`

### Goal

Implement one unblocked ready-for-agent issue cleanly with minimal diff, full tests, and green CI gates.

### Done when

- Every deliverable and acceptance criterion in the claimed issue is implemented and verified.
- go.mod stays limited to the Go standard library plus gopkg.in/yaml.v3.
- All schemas/*.json files are valid JSON and remain in bijective lockstep with Go struct tags and enums.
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
- Do not modify these paths; changes there fail review automatically: `.agent-factory/**`, `.github/workflows/agent-pr-check.yml`, `.github/workflows/claude-schedule-sync.yml`.
- End the pull request description with this block, filled in truthfully and kept as valid JSON. Set `met` to false for any criterion you did not meet, and report real exit codes; an honest failure is better than a false pass.

```
<!-- agent-factory:result
{
  "automation": "agent-factory/implement",
  "prompt_sha256": "238491a90e1457ffa7414e1999db7172ff19f97ec4edf26ffed4bece8e0e17c3",
  "model": "<model used>",
  "done_when": [
    {"criterion": "Every deliverable and acceptance criterion in the claimed issue is implemented and verified.", "met": true, "evidence": "<how you know>"},
    {"criterion": "go.mod stays limited to the Go standard library plus gopkg.in/yaml.v3.", "met": true, "evidence": "<how you know>"},
    {"criterion": "All schemas/*.json files are valid JSON and remain in bijective lockstep with Go struct tags and enums.", "met": true, "evidence": "<how you know>"},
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
