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

**The exception, and why it exists.** `MapData` breaks step 3 on purpose: it
arrives *before* `EnterWorld`, while the client is still on the character-select
screen, so `World.gd` does not exist to listen. It is reassembled inside
`_dispatch` into state on the singleton — `Net.map_attrs`, `Net.map_width`,
`Net.map_height`, `Net.map_id`, cleared on connect and on disconnect — and
`World._ready` reads it. Any future packet that has to land before the world
scene does needs the same shape.

`Net.tile_attr(tx, ty)` / `Net.tile_blocked(tx, ty)` read that grid and report
**blocked** for out of bounds and for a missing grid, mirroring
`CollisionMap.AttrAt` on the server. A client with no grid therefore paths
nowhere rather than pathing through walls.

For c2s, build the packet and call `Net.send(pkt)`; framing is handled there.

## The grid is zlib, not raw deflate

`PackedByteArray.decompress(size, FileAccess.COMPRESSION_DEFLATE)` is zlib at
windowBits 15: it wants the two-byte header and the adler32 trailer. The server
therefore uses Go's `compress/zlib` and **not** `compress/flate`. Handed a raw
deflate stream this returns an empty array and no error — indistinguishable from
an empty map — which is why `_absorb_map_chunk` checks the inflated size and why
`make client-test` exists at all. No Go test can catch a regression here;
`compress/flate` round-trips its own output perfectly.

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

## The HUD follows Metin2's layout, and scales

`_build_hud()` is gone. `scenes/ui/HUD.tscn` is instantiated by
`World._build_hud`, and everything that crosses between them is a method call or
a signal -- the character window emits `stat_allocated`, the death dialog emits
`respawn_requested`, and neither builds a packet. World owns the game; the HUD
owns the chrome.

The layout is the element map on the Gameforge wiki, and the numbering in the
comments is that page's:

| Region | Node | Wiki |
|---|---|---|
| HP / MP / stamina / EXP bars, bottom-left | `Root/Vitals` | 17, 19a-c, 20 |
| Quickslots, two rows of four, bottom-centre | `Root/Quickslots` | 23a-b |
| Window toggles, bottom-right | `Root/WindowButtons` | 26a-e |
| Round radar, zoom, map toggle, top-right | `Root/Radar` | 10-15 |
| Chat, above the vitals | `Root/Chat/Lines` | 21 |
| Character window (`C`) | `CharacterWindow.tscn` | 3, 4-6 |
| Inventory (`I`) | `InventoryWindow.tscn` | 2a-c |
| World map (`M`) | `BigMap.tscn` | 7 |

Vitals are **horizontal bars, not orbs** -- Metin2 has bars stacked in the
corner, and the orbs an earlier pass used were the wrong game.

`Minimap.gd` and `BigMap.gd` both render through `MapImage`, so the radar and
the world map cannot disagree about where the river is. Both read
`Net.map_attrs`, the same grid the pathfinder walks.

### Scaling

`project.godot` sets `stretch/mode="canvas_items"` and `stretch/aspect="expand"`.
The HUD is laid out once against 1280x720 and scaled by the engine, so a bigger
window means a bigger HUD rather than one stranded in the corner. Everything
anchors to an edge, which is what keeps it in place when the aspect changes.

**Do not change those two settings casually.** They are also what keeps
`Camera3D.unproject_position` and `Control` positions in the same coordinate
space, which the floating damage numbers and `_pick_entity` both depend on --
`viewport` stretch or a different aspect would silently put the two on different
scales, and the symptom is damage numbers drifting away from the mob they belong
to.

### Rules that fail silently if broken

- **Every `Button` sets `focus_mode = Control.FOCUS_NONE`.** Space is attack, and
  a focused Button treats Space as a press -- the character window's `+` would
  spend a status point on every swing. The smoke test walks every button on the
  HUD asserting this.
- **The HUD shows dashes until the first `StatusUpdate`.** It never guesses a
  number the server has not sent.
- **Damage numbers, hit effects and the level-up ring must not become `ANIM_*`
  constants** in `EntityView.gd`. `check_assets.py` requires every one of those
  to exist in every GLB.

### Controls with nothing behind them yet

The quickslots, the equipment doll, the Skills/Emotes/Quests tabs, the currency
line and the Friends and Guild buttons are drawn and disabled rather than
omitted. A HUD that grows a new region every time a phase lands never settles;
one that starts the right shape only gains contents. Anything disabled carries a
tooltip saying which phase it waits on.

All chrome comes from `ui/theme.tres`. Nothing in the scenes or the scripts names
a colour, so replacing it with real art is a resource swap.

Sound is synthesised in `Sfx.gd` (`AudioStreamGenerator`), because the client
ships no audio. In a headless run `get_stream_playback()` returns null and every
call is a no-op -- callers do not check.

## Terrain is render-only

`Terrain.gd` loads `assets/maps/map01.height`, which `make seed` generates and
`.gitignore` excludes: it is derived data, like `map01.grid`. A missing or
mismatched asset is not fatal — the world falls back to a flat plane, logs why,
and still plays.

The GPU displaces vertices from a height texture and `Terrain.height_at()`
samples the same floats, so entity placement and what is drawn cannot disagree.
`World._world_pos()` is the single seam the third dimension enters through.

Two things that are easy to get wrong and were:

- The terrain mesh needs an explicit `custom_aabb`. Godot computes bounds from
  the *undisplaced* (flat) mesh and will frustum-cull the whole world away.
- `NORMAL` is computed in `vertex()`. Reconstructing it in `fragment()` lands in
  view space and inverts the lighting.

## World.gd

Owns prediction, targeting, input and the terrain. Local movement is predicted
at `MOVE_SPEED` and sent at `MOVE_SEND_HZ` (10) with a monotonic `_seq`, whether
it came from WASD or from a path.

`AStarGrid2D`'s `diagonal_mode` is `DIAGONAL_MODE_AT_LEAST_ONE_WALKABLE` and
must stay that way. The default cuts the corner between two solid tiles: both
endpoints are walkable so the path looks legal, but movement is sent in sub-tile
increments and an intermediate position lands in the wall. The result is a
`MoveCorrect`, a cancelled path, and a re-path into the same corner — which
reads as lag, not as a bug.

`_path_direction` only *reports* a direction; the caller owns the step.
Consuming the frame's travel in both places moves the player at twice
`MOVE_SPEED` and rubber-bands against the server's speed budget.

On `MoveCorrect` the client **hard-snaps**. Do not smooth a correction — it
would hide cheating and make walls feel spongy.

Entity kinds are `KIND_PLAYER` / `KIND_MOB` / `KIND_GROUND` / `KIND_METIN`
(1/2/3/4), matching the server's kind-aware AoI diff.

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
`make client-test` boots the client headless against a server it starts itself
and asserts the world it reaches: the grid inflated, the landmarks in the right
place, the terrain and HUD nodes present and *populated*. `--headless` is a dummy
renderer, so nothing about the mesh, the shaders or the lighting is observable
there — for those, `MMO_SCREENSHOT=<path> MMO_SCREENSHOT_DELAY=<seconds>` with a
real window, and a person.

Headless testing uses `MMO_AUTOLOGIN_USER`, `MMO_AUTOLOGIN_PASS`,
`MMO_AUTOLOGIN_HOST` (`host:port`), `MMO_AUTOLOGIN_CHAR`,
`MMO_AUTOLOGIN_REGISTER=1`. Character names are 2–16 characters — a longer
generated one fails as an unexplained stall at character select.
