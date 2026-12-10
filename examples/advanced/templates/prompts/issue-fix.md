Work in repository `{{REPO}}` mounted at `/workspace/repo`.

1. Pick the oldest open issue labeled `{{LABEL}}` without a linked PR.
2. Reproduce the bug, implement the smallest clean fix, and add a regression test.
3. Run `{{TEST_CMD}}` until everything passes.
4. Open a pull request following the repository's branch naming convention (e.g. `fix/issue-<number>`).
