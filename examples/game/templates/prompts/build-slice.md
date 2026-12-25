Build the next playable slice from the oldest unassigned open issue labeled `{{LABEL}}`.

1. Read the issue, then read `docs/agents/game-work.md` and open only the guides it routes
   this issue to.
2. **Make it play first.** Connect scenes, input, rules, and win/lose states using simple
   geometry and placeholder feedback. Give each placeholder a stable asset ID.
3. Run the playtest and fix the loop until it passes. Do not start on assets before then.
4. **Then refine.** Replace placeholders without changing their asset IDs or the gameplay
   contracts that use them. Re-run the playtest after each replacement.
5. Fix a problem where it starts. For example, correct a mesh that faces the wrong way in
   its import settings, not with a rotation in gameplay code.
6. In the pull request, list the placeholders that remain and anything you could not check.

"It compiles" and "it launches" are not evidence that the slice is playable.
