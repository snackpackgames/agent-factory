# Game work: what to read

Read this first, then open **only** the rows that match the issue. Replace the example paths
with your repo's own guides and delete rows you don't need.

| If the issue touches | Read | Before you call it done |
| :--- | :--- | :--- |
| Rules, input, win/lose states | `docs/mechanics.md` | The playtest report proves the changed behavior |
| Camera, timing, feedback | `docs/game-feel.md` | A human has reviewed a recording |
| Menus, HUD | `docs/ui.md` | Every new screen opens, closes, and shows live state |
| Meshes, textures, animation | `docs/assets.md` | You checked the asset in the running game (see below) |
| Engine or build settings | `docs/engine.md` | A clean checkout builds and launches |

## Check assets in the running game

A valid file can still look wrong. Check that:

- characters, weapons, vehicles, and projectiles face the way they move;
- held and attached parts sit on the right socket and follow the animation;
- scale is plausible next to the character, doors, and floor;
- nothing floats, sinks, or clips while moving, not only when idle;
- effects start on the right event and stop when they should.

Playtest assertions cannot judge these. Attach a recording and ask for human review.
