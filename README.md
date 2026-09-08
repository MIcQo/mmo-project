# MMO Project

A Metin2-style MMO built to a deliberately narrow MVP:

> login → character select → move around a map with server-side collision →
> see another player move → hit a mob → mob drops item → **item survives restart**

Everything else — skills, quests, guilds, trade, party, chat, shops — is content
layered on this spine later.

**Stack:** Go server (authoritative), Godot 4.7 client (3D; CC0 KayKit mobs/weapons,
8 generated class-gender player bodies),
Postgres (the only thing authoritative at rest), Redis (cache only).

---

## Quick start

```bash
make up && make migrate && make seed && make run
```

In another terminal:

```bash
make client
```

Create an account, create a character, enter the world.

For two players side by side:

```bash
make client2
```

## Controls

Metin2 is a click-to-move game, so it is: click the ground to walk there, hold
to have the character follow the cursor, click a mob to attack it. WASD stays
because its debug value is real.

There is **no pathfinding**, deliberately. The reference client walks in a
straight line at the destination and stops when something is in the way — a
[client-side fix from 2025](https://metin2.dev/topic/33810-small-fix-to-movement/)
describes the unfixed behaviour as the character "walking into a wall or object
if the destination point was blocked… pushing endlessly against the obstacle",
which a client that routed around obstacles could never do. A click onto a wall
is refused outright, and a `MoveCorrect` stops the walk rather than retrying it.

| Input | Action |
|---|---|
| **Left click** | Walk to that point; on a mob or a metin stone, target and attack it; on a drop, loot it |
| **Hold left** | On the ground, the character follows the cursor until you let go; on a target, it keeps attacking |
| `W` `A` `S` `D` | Move — **relative to the camera**, so W always walks away from the viewpoint. Cancels a path |
| `Q` `E` | Rotate the camera |
| Right-drag | Free look |
| Wheel / pinch | Zoom |
| `Space` | Attack the target, or acquire the nearest one |
| `X` | Loot the nearest drop |
| `Tab` | Cycle targets |
| `C` | Character window, Status tab: level, EXP, status points and the `+` buttons that spend them |
| `V` | Character window, Skills tab |
| `B` | Character window, Emotions tab |
| `N` | Character window, Quests tab |
| `I` | Inventory |
| `U` | Equipment window |
| `M` | World map |
| `L` | Chat log |
| `H` | Keybind list |
| `F1` | Debug overlay, and the tile grid lined up with the server's collision map |
| `F2` | Save a screenshot to the Godot user data directory |

The UI is measured off the official reference screenshot
([wiki](https://en-wiki.metin2.gameforge.com/index.php/User_Interface)): three
thin HP/SP/stamina bars and four round experience pearls in the bottom-left
corner, the fast access field bottom-centre, a round radar top-right, and the
character, inventory, equipment, chat-log and world-map windows draggable by
their title bars. `ui/layout_spec.gd` holds that geometry and the headless test
asserts against it.

Only elements this game has data for are built. The reference documents 42;
about thirty are windows for systems that do not exist here — pets, alchemy,
guilds, groups, titles, the premium shop set — and those are absent rather than
present-and-empty.

It is laid out once against 1280×720 and scaled by the engine, so a bigger
window means a bigger UI rather than one stranded in a corner.

The camera orbits the character rather than sitting at a fixed offset behind it,
and camera yaw is independent of facing — you can circle round to look at your
character's face while still walking forward.

## Make targets

| Target | What it does |
|---|---|
| `make up` / `make down` | Postgres (`:5433`) and Redis (`:6380`) in Docker |
| `make reset` | Wipe the volumes and re-migrate from scratch |
| `make migrate` | Apply embedded SQL migrations |
| `make seed` | Generate `server/data/maps/map01.grid` |
| `make gen` | Regenerate both codecs from `schema/packets.yaml` |
| `make run` | Build and run the server |
| `make test` | Unit and integration tests |
| `make e2e` | The acceptance test (see below) |
| `make loadtest` | 150 bot clients random-walking one zone |
| `make check-assets` | Verify every animation the client asks for exists in every model |
| `make client-test` | Boot the client headless against a live server, three times: unarmed, armed, and across a warp |
| `make client` / `make client2` | Launch one or two Godot clients |

## Architecture

### One goroutine per zone

A zone is an actor: a single goroutine, a `time.Ticker` at 20 Hz, and a mailbox.
*All* entity mutation happens on that goroutine, so there are no mutexes on
entity state and no data races by construction.

Each connection gets one read goroutine and one write goroutine. The read
goroutine decodes a frame and pushes a command into the zone's mailbox; the
write goroutine drains an outbound queue. A client that falls too far behind is
disconnected rather than allowed to block a broadcast.

The zone never blocks — not on the database, not on a slow client, not on a
reply channel.

### Persistence: what "survives restart" means here

Postgres holds everything authoritative: accounts, characters, item instances,
inventory slots, and ground drops. Redis holds session tokens and presence, and
losing all of it costs players nothing but a re-login.

The rule that makes the headline criterion real: **an item is announced to
clients only after its transaction has committed.**

- **Mob death** → `INSERT item_instances` + `INSERT ground_items` in one
  transaction. Only then is `GroundItemSpawn` broadcast.
- **Pickup** → `DELETE FROM ground_items ... RETURNING item_instance_id`, then
  `UPDATE item_instances SET owner_char_id, slot`. The `DELETE ... RETURNING` is
  the race arbiter: when two players click the same drop, the second blocks on
  the row lock and then sees zero rows. Exactly one wins, with no application
  locking, correct even across multiple server processes.

Because the zone must not block on Postgres, these run on a worker pool and the
**result is posted back into the zone's own mailbox** to be applied on a later
tick. That is the one place the clean actor model needs an exception, and
posting into the mailbox — rather than waiting on a reply channel — is what
keeps a slow database from stalling every player in the zone.

Durable writes are only half of it. Two hydration paths read state back:

- **Zone boot** loads `ground_items` for the map into the entity slab and AoI
  grid, so a restored drop reaches clients through the ordinary spawn path.
- **Character select** loads `item_instances` before `ENTER_WORLD` is sent.

Character position and vitals are checkpointed every 30 seconds and are *allowed*
to be lossy. Item ownership never is, and neither is progression -- see below.

### Server authority on movement

Two independent checks, because either one alone is a hole:

1. The destination tile's attribute byte must not be `BLOCKED`. Collision alone
   would still let a client teleport across open ground.
2. Distance must fit inside a **movement budget** that refills at
   `PlayerMoveSpeed` and banks at most 0.5 s of travel. A per-packet
   elapsed-time check would wrongly reject the second and third moves in a
   batch, since a tick drains several at once.

Plus a monotonic sequence number, and a cap of `MaxMovesPerTick` (8) movement
packets per tick so a client cannot spend the whole banked budget in one burst
of tiny hops. A failure sends
`MoveCorrect`, and the client hard-snaps — smoothing a correction would hide
cheating and make walls feel spongy.

### Two maps, and a portal between them

`world.Registry` owns the zones. Which maps exist comes from content — every map
id named in `spawns.yaml` and `warps.yaml` gets a zone, and its grid is loaded
from `server/data/maps/mapNN.grid` — so adding a field map is a content change.

A warp is a pad on the ground with a radius, a destination and a level gate
(`warps.yaml`), which is how Metin2 joins its maps: you walk onto it. The
crossing is checked against the position the server *accepted*, so a move the
collision map or the speed budget refused cannot carry anyone through.

The handoff is split deliberately. The zone decides that a warp happens and gets
the player out of itself, on the tick, queued like every other thing that frees
a slab slot. One goroutine off the tick then performs the arrival, because it
needs a database read and a zone may not block on one — and because a single
performer is what stops two zones ever holding the same character.

**A crash mid-warp leaves the character on exactly one map.** `map_id` travels
with `x`/`y` in the same progress snapshot — they are one fact, not two — and
the snapshot is written at the destination before the entity leaves. The entity
id changes across a warp, because it is a new slab slot on a new zone, so the
client is sent a fresh `EnterWorld` and rebuilds its world around it.

### The client gets the collision map, and draws terrain from it

The server sends its collision grid — one attribute byte per tile, zlib'd and
chunked across `MapData` frames — immediately **before** `EnterWorld`. The
client needs a walkable path before it can honour a click-to-move, and it has no
business reading the server's data directory.

That one buffer pays for three things: `AStarGrid2D` pathfinding, the minimap,
and the terrain's splat control map. So the map a player reads, the map they can
walk on, and the ground they see are literally the same bytes.

Terrain is **client-only**. The server's world is 2D and stays 2D; `cmd/mapgen`
emits a heightmap beside the `.grid` as a client asset, generated from the same
landmark constants, so the rock cluster is a mound because it is blocked and the
river is a channel because it is water. What stops a player is something they
can see. The server would behave identically if none of it existed.

Handing the client the collision map tells a cheater where the walls are. That
changes nothing: the server has always been the only authority on movement and
still validates every `Move` against the collision byte and the speed budget.

### World representation

`server/data/maps/map01.grid` is one attribute byte per tile
(`BLOCKED`/`WATER`/`SAFEZONE`), 512×512, generated by `server/cmd/mapgen`.
Landmarks in that file — the rock cluster, the river, the safezone — are named
constants because the acceptance test walks into them.

Entities live in a preallocated slab. `EntityID` packs a slab index with a
generation counter, so an ID captured before a disconnect can never address the
different entity that later occupies the slot. Index 0 is never handed out:
`EntityID(0)` is the "no entity" sentinel.

Area of interest is a uniform grid of 8×8-tile cells; broadcasts reach the 3×3
neighbourhood. Moving between cells emits a spawn/despawn diff for the delta
only, and the diff is kind-aware — players and mobs get `Spawn`, ground items
get `GroundItemSpawn`.

### Animation, driven by what you are actually holding

Mobs and weapons are KayKit CC0 models (see `client/assets/models/ATTRIBUTION.md`);
the eight player bodies are generated meshes on a generated rig, built by
`tools/meshy/` from Meshy text-to-3D plus its animation library. Both are made
to share one set of clip names, so a single table in `EntityView.gd` covers all
of them:

| Weapon | Idle | Attack |
|---|---|---|
| unarmed | `Unarmed_Idle` | `Unarmed_Melee_Attack_Punch_A` |
| sword (1H) | `Idle` | `1H_Melee_Attack_Slice_Diagonal` |
| dagger | `Idle` | `1H_Melee_Attack_Stab` |
| axe (2H) | `2H_Melee_Idle` | `2H_Melee_Attack_Chop` |
| staff | `Idle` | `Spellcast_Shoot` |
| crossbow | `1H_Ranged_Aiming` | `1H_Ranged_Shoot` |

The weapon mesh is parented to the rig's `handslot.r` bone, which KayKit
provides for exactly this.

One gotcha the models bring with them: each character GLB ships **its own
props**, already parented to the rig and visible by default — Knight.glb carries
five shields and two swords, Mage.glb a staff, a wand and two spellbooks. Left
alone, a mage renders its built-in staff *beside* whatever the server says it is
holding. `EntityView` hides every mesh that is not a body part (body meshes are
named `<Model>_Body`, `<Model>_Head`, ...; props are not), and
`make check-assets` verifies that rule keeps a whole character in all eight
models.

Crucially, **the weapon type comes from the server**, in `Spawn` and in
`EntityWeapon` when it changes. Observers see a two-handed chop because the
wielder is really holding an axe, not because their client guessed. Mobs get
their weapon type from `mobs.yaml` the same way.

There is no equip UI at MVP: the server auto-equips the highest-damage weapon in
your inventory, on login and again after every pickup. Loot a Battle Axe over an
Iron Sword and your animation set changes for you and for everyone watching.
`make check-assets` guards the clip-name table against typos, which would
otherwise fail silently as a character that just stands there.

### Progression

Killing a mob credits its `exp:` from `mobs.yaml` to whoever landed the killing
blow. Exp is progress *within* the current level, Metin2 style: `levels.yaml`
says what each level needs, the requirement is subtracted on level-up, and one
large award can cross several levels at once. A level-up restores HP and SP,
grants status points, and is announced to everyone in range.

Combat numbers are derived, not stored. `classes.yaml` holds each class's
starting ST/HT/DX/IQ and the coefficients; `world/stats.go` turns level, status
points and the auto-equipped weapon into max HP, max SP, attack and defence.
Class is `appearance / 2` -- the eight player models are ordered class-major, a
contract the character-select screen shares. The equipped weapon's
`attack_min`/`attack_max` from `items.yaml` sit on top of the derived attack,
so looting a Battle Axe changes your numbers as well as your animation.

Progression has its own durability rule. A level-up or a spent point is applied
on the zone goroutine and written at once through the **critical** queue, as a
full snapshot guarded by a per-character `progress_version`: eight workers can
apply two snapshots in either order, and the version makes the older one a
no-op instead of a regression. The 30-second checkpoint stays lossy, never
writes `level`, and guards everything else on the level the zone believed the
character had, so a stale checkpoint can move a position and nothing more.

Regeneration and revival travel as `VitalsUpdate` (HP, SP and both maxima);
`Damage` is always a hit.

### Protocol

Length-prefixed binary over TCP: `uint16 payloadLen | uint16 opcode | payload`.

`schema/packets.yaml` is the single source of truth. `make gen` compiles it into
`server/internal/protocol/packets_gen.go` and `client/scripts/net/Packets.gd`,
so the two codecs cannot drift. Protobuf was rejected deliberately: its value is
polyglot schema evolution, which this does not need, and the GDScript protobuf
plugin is a real dependency risk.

Broadcasts encode once and share the frame across every observer's queue.

### Content pipeline

`server/data/protos/*.yaml` (items, mobs, drops, spawns, levels, classes) load into an immutable
set published behind an `atomic.Pointer`. `kill -HUP <pid>` swaps in a new set
with no locking; a parse error leaves the running set untouched. Cross-references
are validated at load time, so a mob with a dangling drop table fails at boot
rather than at the moment something dies.

Drops do not lie on the ground forever. `MMO_GROUND_ITEM_TTL` (default `5m`)
sets how long a drop lasts; the owning zone despawns its own entity on the tick
and has the row deleted, and anything that expired while the server was down is
cleared at boot before hydration, so an expired drop is never re-materialised.
A NULL `expires_at` still means "never expires" -- nothing creates such a row
any more, and `0002_ground_item_expiry.sql` backfilled the ones that predate the
feature.

Expiry deletes the `item_instances` row along with the `ground_items` row, since
the foreign key runs from ground to instance and nothing cascades back. It does
that with the same `DELETE ... RETURNING` the pickup path uses as its arbiter: a
pickup that already won has removed the ground row, so the sweep finds nothing
and the item stays in that player's bag.

Mob aggression is content, not code. A mob's `rank` decides who starts a fight:

| rank | behaviour |
| --- | --- |
| `normal` (the default, and what an omitted `rank:` means) | Passive. Ignores players until one hits it, then chases and fights back. |
| `cursed` | Attacks on sight, out to `aggro_range`. |
| `boss` | The same, with the stats to go with it. |

Every rank retaliates when hit, so `aggro_range` is unused on a normal mob
rather than contradictory. `aggro_range` may not exceed `gamedata.MaxAggroRange`
(8), which mirrors `world.GuaranteedVisionRadius`: proximity aggro scans the 3x3
area-of-interest neighbourhood, and a longer range would fire only from some
positions in a cell. Content that breaks any of this is refused at boot.

---

## Verification

### `make e2e`

A headless Go client that reuses `internal/protocol` — so the test exercises the
real codec — walks the whole spine. The harness owns the server as a child
process so it can **SIGKILL** it:

1. Account creation; duplicate username and wrong password both rejected.
2. Character creation and select.
3. A legal walk is accepted.
4. Walking into the rock cluster → `MoveCorrect` *(collision)*.
5. A 50-tile jump across walkable ground → `MoveCorrect` *(speed — a distinct
   check from 4)*.
6. A second client sees the first one spawn and move.
7. Kill a mob, wait for `GroundItemSpawn` — **not** `Die`, since only the spawn
   packet proves the transaction committed.
8. Assert the `ground_items` row is really in Postgres before anyone loots it.
9. **`kill -9`, restart** → the un-looted drop is still lying there.
10. Loot it; assert ownership moved and the ground row is gone.
11. **`kill -9`, restart** → the item is still in the inventory. ← *the headline*
12. Two clients loot the same drop simultaneously: exactly one `ItemAdd`, exactly
    one owned row.
13. Kill training dummies until level 2, spend a status point, assert the row
    matches what the client was told, **`kill -9`, restart** → the level, the
    exp and the spent point are all still there (`TestLevelUpSurvivesKill9`).

`kill -9` is used deliberately. A graceful stop would pass even against a broken
write-behind design.

### `make loadtest`

150 bots random-walking one zone. Each bot is given its own home scattered
around the spawn point, so the population spans many area-of-interest cells and
bots continuously cross cell boundaries — otherwise the run measures the
broadcast path but never the enter/leave diff, which is the part whose cost
scales with player count.

Watch the server's `zone stats` lines: tick time must stay inside the 50 ms
budget and RSS must stay flat, which is what catches accidental allocation in
the broadcast path.

Measured at 150 concurrent clients in a single zone on an M3 Max, spread across
roughly 100 cells: **0.16 ms average tick, 10.1 ms worst case against a 50 ms
budget, 41 MB RSS**, with ~1.45 M packets delivered over 45 s.

Re-measured after Phase 3 added the collision-grid handshake: **0.17–0.23 ms
average, 2.4 ms worst case, 47 MB RSS**, 920 k packets over 90 s, no failed
connections. The interesting window is the one where all 150 clients arrive at
once — it peaked at **0.56 ms**. The grid is deflated *and encoded into frames*
once at zone construction and sent with `SendRaw`, so a login costs a queue push
rather than a 262 KB re-encode on the zone goroutine; `Conn.Send` would have
done the latter.

---

## Layout

```
schema/packets.yaml          wire protocol, single source of truth
tools/packetgen/             schema -> Go + GDScript codecs
server/
  cmd/gameserver/            entry point
  cmd/mapgen/                generates the collision grid
  cmd/loadtest/              bot client swarm
  internal/protocol/         codec (packets_gen.go is generated)
  internal/net/              listener, framing, per-conn goroutines
  internal/world/            zone actor, entity slab, AoI grid, collision, derived stats
  internal/persist/          database workers, mailbox replies
  internal/game/             session layer: packets -> zone commands
  internal/db/               queries and the two item transactions
  internal/gamedata/         YAML content + SIGHUP reload
  migrations/                embedded SQL
  data/                      map grid and content protos (items, mobs, drops, spawns, levels, classes)
  test/                      the acceptance test
client/
  scripts/net/               NetClient autoload + generated codec
  scripts/OrbitCamera.gd     Metin2-style orbit camera
  scripts/EntityView.gd      model loading, weapon attachment, animation state
  scripts/World.gd           prediction, targeting, input, HUD
  assets/models/             CC0 KayKit models + ATTRIBUTION.md
tools/
  packetgen/                 schema -> Go + GDScript codecs
  check_assets.py            clip-name audit across every model
  analyze_glb_clips.py       clip durations + rig shape of a character .glb
  meshy/                     generate + rig + animate the 8 player bodies
```

## Environment

Copy `.env.example` if you need to override anything. Defaults assume the Docker
Compose services on `:5433` and `:6380`.

For headless client testing: `MMO_AUTOLOGIN_USER`, `MMO_AUTOLOGIN_PASS`,
`MMO_AUTOLOGIN_CHAR`, `MMO_AUTOLOGIN_REGISTER=1`.

### Transport

The listener is TLS-only — the login exchange carries a password, and there is
no plaintext mode to fall back to. With `MMO_TLS_CERT` and `MMO_TLS_KEY` unset
the server mints a self-signed certificate at boot and logs a warning; every
client in this repo (the Godot client, the e2e harness, the loadtest) skips
verification to match. Point those two variables at a real keypair, and flip
`TLS_SKIP_VERIFY` in `client/scripts/net/NetClient.gd`, before anything faces
the internet.

### Metrics

`MMO_METRICS_ADDR` (default `127.0.0.1:9095`, empty disables) serves expvar
counters at `/debug/vars`: connection totals, session throttles, zone tick
timings and mailbox depth, and the persistence queue depths. It is
unauthenticated, so keep it on loopback.

```bash
curl -s localhost:9095/debug/vars | jq '{net, zones, persist}'
```

## Deliberately out of scope

Skills, quests, guilds, trade, party, chat, NPC shops, equipment slots and an
equip UI (the auto-equipped weapon's attack already counts), Lua scripting, a
GM web UI, and multi-process sharding. The zone
actor, content pipeline, and packet codegen are shaped so these land as
additions rather than rewrites.

[`ROADMAP.md`](ROADMAP.md) picks that list up and schedules it.
