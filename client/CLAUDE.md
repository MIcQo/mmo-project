# client/CLAUDE.md

Godot 4.7, Forward+. Main scene `res://scenes/Main.tscn`.

## Net is an autoload singleton

`project.godot` registers `scripts/net/NetClient.gd` as the autoload `Net`.
Reference it as `Net.` from anywhere; do not instance it.

`Packets.gd` beside it is **generated** from `schema/packets.yaml` — never edit
it. A write to it is refused by a hook. Change the schema instead.

## Wiring a new s2c packet takes three edits, and missing one fails silently

1. A `signal` declaration in `NetClient.gd`.
2. A match arm in `NetClient._dispatch` that emits it.
3. A `Net.<signal>.connect(...)` in `World.gd._ready` (or the relevant scene).

Skip step 2 and the packet decodes and is thrown away. Skip step 3 and the
signal fires into nothing. Neither raises. `Packets.new_by_opcode` returning
`null` pushes a warning for a genuinely unknown opcode — that is the only case
that reports itself.

For c2s, build the packet and call `Net.send(pkt)`; framing is handled there.

## Animation table lives in EntityView.gd

The server sends the weapon type in `Spawn` and in `EntityWeapon`. Observers see
a two-handed chop because the wielder really holds an axe — the client never
guesses. Current table:

| Weapon | Idle | Attack | Run |
|---|---|---|---|
| unarmed | `Unarmed_Idle` | `Unarmed_Melee_Attack_Punch_A` | — |
| sword (1H) | `1H_Melee_Idle` | `1H_Melee_Attack_Slice_Diagonal` | `1H_Melee_Run` |
| dagger | `Dual_Melee_Idle` | `1H_Melee_Attack_Stab` | `Dual_Melee_Run` |
| axe (2H) | `2H_Melee_Idle` | `2H_Melee_Attack_Chop` | `2H_Melee_Run` |
| staff | `Spellcast_Idle` | `Spellcast_Shoot` | `Spellcast_Run` |
| crossbow | `1H_Ranged_Aiming` | `1H_Ranged_Shoot` | `1H_Ranged_Run` |

> The table in README.md has drifted from this one — it lists `Idle` for sword,
> dagger and staff, and omits the `run` role entirely. `EntityView.gd` is the
> truth.

A clip name that does not exist in a model fails **silently** at runtime: the
character simply stands there. `tools/check_assets.py` audits every name against
every character and mob GLB, and a hook runs it automatically whenever
`EntityView.gd` is written (~2 s). `_configure_loops` derives its looping set
from the table, so a new weapon row needs no change there.

An effect that is not a clip — the level-up ring is a mesh and a tween — must
not be given an `ANIM_*` constant: the audit requires every one of those in
every model, and no model ships a level-up clip.

The weapon mesh parents to the rig's `handslot.r` bone. The client also hides
every mesh that is not a body part, so a model's built-in staff or shield cannot
render alongside the server-chosen weapon — `check_assets.py` enforces that rule
too, requiring at least 6 body meshes to survive.

## World.gd

Owns prediction, targeting, input and the HUD. Local movement is predicted at
`MOVE_SPEED` and sent at `MOVE_SEND_HZ` (10) with a monotonic `_seq`.

On `MoveCorrect` the client **hard-snaps**. Do not smooth a correction — it
would hide cheating and make walls feel spongy.

Entity kinds are `KIND_PLAYER` / `KIND_MOB` / `KIND_GROUND` (1/2/3), matching
the server's kind-aware AoI diff.

Client-side range constants (`ATTACK_RANGE`, `PICKUP_RANGE`) exist to avoid
sending doomed packets. They are not authority — the server checks range itself
and its answer wins. `ATTACK_RANGE_TOLERANCE` covers the gap between predicted
and server position; widening it to make attacks "feel better" just moves
rejections server-side.

The error is not symmetric, though. A client constant *larger* than the
server's costs a refused packet and a line in the log. One that is *smaller*
means the client never sends at all, and the action becomes impossible with
nothing on screen to explain it — `_nearest_of_kind` simply finds nothing and
X reports "Nothing to pick up nearby." Keep these at or above their server
counterparts.

Every HUD `Button` sets `focus_mode = Control.FOCUS_NONE`. A focused Button
treats Space as a press, and Space is attack; the status window's `+` buttons
would otherwise spend a status point on every swing.

The status window shows dashes until the first `StatusUpdate` arrives. It never
guesses a number the server has not sent.

## .gd.uid files are tracked, not caches

Godot 4.4+ uses `*.gd.uid` to resolve script references. `.gitignore` ignores
`client/.godot/` and `client/.import/` but deliberately keeps the `.uid` files.
Do not delete them as build artefacts.

`client/assets/models/` is likewise tracked on purpose: ~33 MB of CC0 KayKit
models are part of the deliverable, and re-downloading them is a broken-link
risk. See `client/assets/models/ATTRIBUTION.md`.

## Running

`make client` from the repo root, or `make client2` for two side by side.
Headless testing uses `MMO_AUTOLOGIN_USER`, `MMO_AUTOLOGIN_PASS`,
`MMO_AUTOLOGIN_CHAR`, `MMO_AUTOLOGIN_REGISTER=1`.
