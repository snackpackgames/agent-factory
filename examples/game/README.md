# Game repo example

Shows how a game repo can prove that an agent's change **plays**, not only that it compiles.

| File | Purpose |
| :--- | :--- |
| `.agent-factory/automations/build-slice.yaml` | Builds a playable slice and declares playtest evidence |
| `.agent-factory/automations/fixup.yaml` | Repairs failing agent PRs from the `check-pr` JSON report, with an attempt limit |
| `templates/prompts/` | The two prompts: placeholders before final assets, and bounded repair |
| `docs/agents/game-work.md` | Routes the agent to only the guides an issue needs |

## What you supply

`verify/playtest.sh` is **not included**, because it depends on your engine. It must launch the
game, send a fixed set of inputs, and write `.playtest/core-loop.json`:

```json
{
  "schema": "agent-factory/playtest-report/v1",
  "status": "completed",
  "initial_state": { "player": { "x": 0, "health": 3 } },
  "final_state": { "player": { "x": 12.5, "health": 2 } },
  "events": ["level_complete"],
  "errors": []
}
```

The full format is in [`schemas/playtest-report.schema.json`](../../schemas/playtest-report.schema.json).
Add `.playtest/` to `.gitignore`, and keep the recorder and its input plan under a frozen path.
