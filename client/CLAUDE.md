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

## The UI is measured off the official reference

The layout comes from `User_Interface.png` on the Gameforge wiki (1680x1050, at
1:1 UI scale), read at 2-4x zoom. Its 32-pixel item slot is the anchor
everything else follows -- a 5-wide inventory grid is 160 plus chrome, which is
the 176-wide window the reference shows.

`ui/layout_spec.gd` holds that geometry: sizes, default positions, slot counts
and tab labels for every element. It is the spec **and** the test fixture, and
the headless smoke test walks it. A layout change that does not update the spec
fails; a spec entry with no node behind it fails too.

**The expected counts in the spec are literals on purpose.** Writing
`INVENTORY_COLUMNS * INVENTORY_ROWS` would make the spec derive from the same
constants the windows build from, so the two would always agree and the test
could never fail. That was the first version, and changing `INVENTORY_ROWS` to 8
did not turn the suite red -- which is how it was found.

### What is on screen, by the reference's numbering

| Region | Node | Wiki |
|---|---|---|
| HP / SP / stamina, three thin bars, bottom-left | `Root/Vitals` | 25/26/27 |
| Experience as **four round pearls**, beside them | `Root/ExpPearls` | 15 |
| Fast access field, one row of eight (`1-4`, `F1-F4`) and a page selector | `Root/Quickslots` | 28 |
| Round radar, side buttons, zoom, server line | `Root/Radar` | 10 |
| Window toggles, bottom-right | `Root/WindowButtons` | 16/29/38 |
| Frame counter, top-left | `Root/Fps` | - |
| Character, Inventory, Equipment, Chat-log, World Map | `Root/Windows` | 16, 29, 30, 4, 7 |

The character window follows a client screenshot rather than the wiki's
annotated one, because that is the layout that was asked for: portrait and name,
then Level with EXP and Necessary EXP beside it, a "Character Status" block
pairing each status point with what it bought, "Attributes", and four tabs along
the bottom. Its labels are the original's wording, which is not always what this
codebase calls things -- "Attack Rate" is attack speed, "Evading" is evasion,
"Magic Damage" is magic attack. The window says what the game says.

Only the Status tab has content. Abilities, Emotions and Missions open empty
with a line naming what they wait on.

`C`, `V`, `B` and `N` are the original's bindings and all route through
`Hud.open_character_tab()`: each opens the window straight onto its own tab.
Pressing a key for the tab already on screen closes the window, so every one is
a toggle; pressing one for a *different* tab switches and stays open, which is
what makes `C` reliably mean "show me my status" instead of "close whatever I
was reading". The tab bar is what the bottom of that
window looks like, and a window that grew a tab later would move everything
above it.

Experience is **pearls, not a bar**, and equipment is a **separate window** from
the inventory. Both were wrong in an earlier pass.

Only elements this game has data for are built. The reference documents 42;
roughly thirty are windows for systems that do not exist here (pets, alchemy,
guilds, groups, titles, relics, monster cards, auto-hunt, the premium set), and
they are **absent rather than present-and-empty**.

The frame counter redraws on a quarter-second timer, not per frame.
`Engine.get_frames_per_second()` is already averaged over a second, so reading
it every frame would re-lay-out the Label sixty times a second to show almost
the same number -- the counter would be part of what it was measuring. The F1
debug overlay sits below it rather than under it.

### Windows

Every window is a `GameWindow`: a title bar that drags, a close X, a body with a
tight stylebox. Fixed size, opened at the spec's position, not anchored to a
screen edge -- which is how the original behaves.

- **A window script must `extends GameWindow`, not `extends Control`.**
  `Hud._add_window` does `scene.instantiate() as GameWindow`, so a script that
  extends Control makes that cast return **null** -- the window is silently
  never added, every method call on it is a no-op, and `window_title` in the
  `.tscn` is an unknown property. All four Phase 18 windows shipped this way.
  The layout spec guard now catches it from both directions.
- **Subclasses must not define `_ready`.** `GameWindow` uses it to build the
  chrome; override `_window_ready()` instead. A subclass that defines `_ready`
  without calling `super()` silently gets no title bar.
- **A new `class_name` needs an import pass before `make client-test`.**
  Godot resolves them through `.godot/global_script_class_cache.cfg`, which the
  headless run does not rebuild: the symptom is `Could not find type "X" in the
  current scope` for a file that is plainly there. Run
  `godot --headless --import --path client` once. That is also what generates
  the `.gd.uid` file, which is tracked.
- **Dragging reads the position off the event**, not `get_global_mouse_position()`.
  The event is authoritative for what just happened, and it is what makes a drag
  testable at all -- a synthesised event carries its own coordinates.
- A window is clamped so its title bar stays reachable. Positions are not
  persisted, so one dragged fully off-screen would be gone until restart.

The reference stacks the equipment window above the inventory. At the 1280x720
the layout is authored against there is no room for both plus the radar, so
equipment opens to the inventory's left. Both drag.

### Scaling

`project.godot` sets `stretch/mode="canvas_items"` and `stretch/aspect="expand"`.
The UI is laid out once at 1280x720 and scaled by the engine.

**Do not change those two settings casually.** They are also what keeps
`Camera3D.unproject_position` and `Control` positions in the same coordinate
space, which the floating damage numbers and `_pick_entity` both depend on --
`viewport` stretch would silently put the two on different scales, and the
symptom is damage numbers drifting away from the mob they belong to.

### Rules that fail silently if broken

- **Every `Button` sets `focus_mode = Control.FOCUS_NONE`.** Space is attack, and
  a focused Button treats Space as a press. The smoke test walks every button on
  the HUD asserting this.
- **The UI shows dashes until the first `StatusUpdate`.** It never guesses a
  number the server has not sent. The vitals bars carry their figures in a
  tooltip, because a 7-pixel bar has nowhere to put text.
- **Damage numbers, hit effects and the level-up ring must not become `ANIM_*`
  constants** in `EntityView.gd`. `check_assets.py` requires every one of those
  to exist in every GLB.

The inventory and the safebox share `ItemGrid.gd`, and that is not tidiness.
`ItemGrid.covered_cells` restates `world.Entity.MarkGrid` -- an item anchored at
a slot owns the width-by-height rectangle with that slot as its top-left corner
-- and `first_free_slot` restates `FindFreeSlot`. A second copy would drift, and
the symptom is a cell the client draws free that the server refuses, which
nothing reports. `smoke_test._check_item_grid` asserts both against the same
literals `server/internal/world/phase18_grid_test.go` uses.

The client never decides a placement. It suggests a destination slot; the server
re-runs the same test and its answer wins.

Chat is `ChatLog.gd` with the reference's seven channel tabs. Only Info (what
the client says about itself) and Server (what the server refused) carry
traffic; the rest filter to nothing, which is honest. The input line is disabled
because there is no c2s chat packet -- Phase 7.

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

**There is no pathfinding, and adding some would be a regression.** The
reference client walks in a straight line at the destination and stops when
something is in the way; a [2025 client fix](https://metin2.dev/topic/33810-small-fix-to-movement/)
describes the unfixed behaviour as the character "walking into a wall or object
if the destination point was blocked… pushing endlessly against the obstacle",
which a client that routed around obstacles could never do. An `AStarGrid2D`
lived here once and was removed for that reason.

So movement is one destination (`_move_target`), and the grid is used for a
single lookup: refusing a click *onto* a wall, which is what that fix added.

Holding the left button on open ground sets `_mouse_steering`, and
`_steer_to_cursor` re-reads the ground under the mouse every frame — that is
what makes the character follow the cursor. Releasing stops the following and
leaves the destination, so a plain click still walks to where the button came
up.

`_move_direction` only *reports* a direction; the caller owns the step.
Consuming the frame's travel in both places moves the player at twice
`MOVE_SPEED` and rubber-bands against the server's speed budget.

A `MoveCorrect` clears the destination rather than retrying it. Walking at a
refused step again next frame is the pushing-into-obstacles behaviour above, and
it is not one to reproduce.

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

`LineEdit` is the same problem one layer up, and it cuts both ways. Every game
key is a bare letter, so `World._typing()` gates movement, the action keys and
the whole hotkey block whenever a `LineEdit` or `TextEdit` holds focus --
without it, typing a name into the community window walks the character and
opens four windows on the way. The corollary is that **any field that takes
Enter must `release_focus()`**, unconditionally, including on an empty line: a
field that keeps focus after submit leaves the player unable to move, attack or
loot, with nothing on screen to explain it. `GameWindow.close()` releases focus
held by its own subtree for the same reason. Keys routed through
`_unhandled_input` -- ESC, ALT+G, ALT+M -- need no guard, because a focused
LineEdit consumes the event first.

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
