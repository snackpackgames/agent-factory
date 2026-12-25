---
status: accepted
---

# Regenerated Evidence and the Needs Review Verdict

`verify` proves that commands exit 0, and `output.artifacts` proves only that the agent wrote something down. Neither shows that a game plays. We add opt-in `output.evidence`: a typed report that `check-pr` **deletes, regenerates by running a base-ref `verify` step, and checks against base-ref assertions**. A claim the report cannot prove gets a new `needs_review` verdict instead of a pass or a failure.

The assertion operators and the three-way verdict are adapted from the playtest contract in [OpenDCAI/GameFactory-3A](https://github.com/OpenDCAI/GameFactory-3A) (reviewed at `2199f13`). No code was copied.

## Considered Options

- **Validate a report the agent commits or links:** Rejected because the agent under review could write the report by hand.
- **Give each `output.artifacts` entry a type:** Rejected because those keys are agent-reported by design. Mixing them with checked reports would blur which ones can be trusted.
- **Ship engine recorders here:** Rejected because recorders depend on the engine and project. Adopters own them and only the report format is shared.
- **Treat unproven claims as failures:** Rejected because `fixup` would then try to repair work that needs a human decision.
- **Exit 0 on `needs_review`:** Rejected because callers that only read the exit status would auto-merge unproven work.

## Consequences

- `check-pr` exits `3` on `needs_review`. The Action fails too unless `fail_on_needs_review: "false"`, which is only safe when PR Triage reads `check_verdict`.
- `--json-out` gives `fixup` structured findings. Hidden checks appear by name only.
- Automations without `output.evidence` keep their prompts byte-for-byte, so upgrading replaces no live triggers.
- The PR's game code produces the observed state and could misreport it. Evidence catches broken or unfinished work, not a hostile author. Recorders and input plans must be under `frozen_paths`.
- `done_when` is still self-reported. Whether v2 should require evidence for some criteria is open.
- A `fixup` automation cannot declare its own run contract, because the contract requires an `af/fixup/` branch. v2, which plans to require `objective` and `verify`, needs an answer for that.
