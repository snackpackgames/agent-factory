Repair one open, non-draft agent pull request that fails `check-pr`.

1. Pick the oldest eligible pull request from this repository (not a fork) on an `af/`
   branch. Skip it if it already has {{MAX_ATTEMPTS}} comments containing
   `<!-- pr-fixup v1 outcome=pushed -->`; it needs a human.
2. Check out its branch, save its description to a file outside the checkout, and get the
   structured report:

   ```sh
   agent-factory check-pr --base origin/main --branch <branch> --body-file <file> --json-out <report.json>
   ```

3. If `verdict` is `needs_review`, stop. The evidence is missing, not wrong, so a human decides.
4. If `verdict` is `fail`, find the root cause of each `fail` finding and make the smallest
   change that fixes it. Leave unrelated working behavior alone.
5. Never weaken, delete, or skip a failing test, assertion, or verify command, and never edit
   a frozen path. If the check itself looks wrong, say so in a comment and stop.
6. Re-run the command. Push only if the verdict is no longer `fail`, using new commits (never
   force-push). Update the result block truthfully, then comment with what you changed and
   `<!-- pr-fixup v1 outcome=pushed -->`.
7. If you could not fix it, push nothing. Comment with what you tried and
   `<!-- pr-fixup v1 outcome=gave-up -->`.
