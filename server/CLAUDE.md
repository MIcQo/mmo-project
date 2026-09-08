# server/CLAUDE.md

Rules that hold across this module. The README explains *why* the design is
shaped this way; this file is the enforcement list.

## Two goroutine worlds, and the line between them

**Session layer (`internal/game`)** — every callback for a connection runs on
that connection's own read goroutine. A blocking database call or a bcrypt hash
stalls only the client that asked for it. `session` is therefore touched by
exactly one goroutine and needs no synchronisation; do not add a mutex to it.

**Zone actor (`internal/world`)** — one goroutine per zone, a ticker at 20 Hz,
and a mailbox. *All* entity mutation happens there. No mutexes on entity state.

Once a player is `phaseInWorld`, packets stop being handled in the session layer
and are forwarded to the zone. Nothing in `internal/game` may mutate world state
directly.

### The zone never blocks

Not on the database, not on a slow client, not on a reply channel. Inside the
tick path, none of these are acceptable: a `pgx` or Redis call, an unbuffered
channel send, a channel receive, `WaitGroup.Wait`, `time.Sleep`, or a blocking
send to a client's outbound queue.

Database work runs on the `internal/persist` worker pool and posts its **result
back into the zone's own mailbox**, applied on a later tick. Do not add a reply
channel the zone waits on — that reintroduces exactly the stall this avoids.

A client that falls behind is disconnected, never allowed to block a broadcast.
`forward()` closes the connection when the zone mailbox is full, for the same
reason.

## Adding a c2s packet

1. Schema entry in `schema/packets.yaml`, then `make gen` (a hook does this).
2. A `world.Cmd` type in `internal/world/zone.go` and a case in `handleCmd`.
3. A case in `Server.OnPacket`'s type switch in `internal/game/game.go`.
4. For in-world packets, route through `forward()` — it enforces
   `phase == phaseInWorld` and handles the full-mailbox case. Do not reach into
   `s.zones` directly.

`/add-packet` walks this. Run **protocol-authority-reviewer** afterwards.

## Every c2s field is attacker-controlled

The Godot client is not a security boundary. Recompute from server state or
bound the value; never trust the packet.

- **`phase` gates every handler.** A handler that assumes an account or a
  selected character must reject the case where there is none.
- **`db.LoadCharacter` takes `accountID` deliberately** — it is in the lookup so
  a forged `char_id` cannot select another account's character. Any new
  by-id load of player-owned data needs the same shape.
- **Movement is the reference standard**: collision byte, plus a budget that
  refills at `PlayerMoveSpeed` and banks `MoveBudgetSeconds` (0.5 s), plus a
  strictly increasing `seq`, plus `MaxMovesPerTick` (8). Collision and speed are
  independent — collision alone still permits a teleport across open ground.
  Replacing the budget with a per-packet elapsed-time check is a regression: a
  tick drains several moves at once and would wrongly reject all but the first.
- Login returns the **same message** for an unknown user and a wrong password,
  so responses cannot enumerate accounts. `maxLoginFailures` then closes the
  connection so an attacker pays a new handshake per few guesses.

## Persistence

An item is announced to clients **only after its transaction has committed**.
`GroundItemSpawn` is the proof of commit, not `Die`.

`DELETE FROM ground_items ... RETURNING` is the pickup race arbiter. Do not add
application-level locking or a `SELECT` before the `DELETE` — the row lock
already settles the double-loot race correctly, including across processes.

A stackable item merges into a slot its owner already holds, inside that same
transaction, and the picked-up row is deleted. Stackability is content, so the
zone reads it from `gamedata` and passes it down; `internal/db` never reads
content itself. A merge needs no free slot, which is what keeps a full bag from
being a dead end for a material the character is already carrying.

Character position and vitals checkpoint every 30 s and are allowed to be lossy.
Item ownership never is, and neither is progression: a level-up, a spent status
point, a logout and a shutdown write the full snapshot (`db.CharacterProgress`)
on the **critical** queue, guarded by a per-character `progress_version` so two
in-flight snapshots cannot land out of order. The lossy checkpoint never writes
`level`, and guards hp/sp/exp on the level the zone believed the character had
(`db.SaveCharacterState`); `exp` can only grow within a level. A snapshot the
queue refuses, or that fails in Postgres, sets `progressDirty` and the next
checkpoint retries it; one the version guard refuses comes back as a
`persist.ProgressResult` and is climbed past and re-issued at once. A reconnect
carries the evicted entity's live progression over (`Entity.progress`) instead
of trusting a row that may lag an in-flight write. The persistence workers run
on their own context in `cmd/gameserver` so the zone's shutdown snapshots
execute after the signal that stopped everything else. Do not route a new
progression field through the lossy path.

### Deferred work on the tick

`applyDamage` may not allocate or free a slab slot, and may not touch a scratch
buffer. It is reachable from inside `slab.Each` (a mob's swing runs on the tick)
and `Slab.Each` forbids both from inside the walk; separately, `onAttack`
iterates `z.idsBuf` while calling it, so anything that re-ran `targetsInReach`
would overwrite entries the loop had not visited.

Queue it on the zone and drain it at the end of `tick()`, beside
`expireGroundItems` and `tickRespawns`. `Zone.pendingWaves` and
`Zone.pendingDespawns` are the pattern to copy: both reused with `[:0]`, so a
settled zone allocates nothing, and both re-resolve their `EntityID`s rather
than holding pointers across the gap -- a slot freed in between comes back as
`nil` instead of as a stranger.

## Warps, and the two goroutines that share a session

`world.Registry` owns the zones; `s.zones` is not a map any more. Look a zone up
with `Get(mapID)`, which returns nil rather than a comma-ok pair.

A warp is the one place a player crosses between zones, and it is split in two
on purpose:

- **The zone decides.** `warpAt` is checked against the position `onMove` just
  *accepted* — never against the packet — and against the level the zone
  believes. The departure is queued and drained at the end of `tick()` beside
  the waves and the despawns, because `removeEntity` frees a slab slot.
- **One goroutine performs.** `game.runWarps` drains a buffered channel every
  zone writes to. It is off the tick because arriving reads inventory from
  Postgres, and it is *single* because that is what stops two zones holding one
  character.

Three rules that are easy to break:

1. **`map_id` travels with `x`/`y`.** They are one fact. `saveProgressTo` writes
   the snapshot against the **destination** map before the entity leaves, and
   `removeEntity` skips its usual logout save when `e.warping` — writing again
   would carry a newer version with the origin map's id and silently undo the
   crossing.
2. **`session.mapID` is atomic.** It is the only field in `session` a second
   goroutine touches; everything else belongs to that connection's read
   goroutine and needs no synchronisation. Do not add a second shared field
   without deciding how it is synchronised.
3. **A warp is queued once.** `e.warping` gates it, because a player standing on
   a pad sends ten movement packets a second. The level refusal is gated
   separately by `e.warpRefusedFor`, for the same reason.

Warps are checked on `onEnter` as well as on movement: a character whose stored
position is on a pad has to cross on arrival, or logging out on one strands them.

## Entity identity

`EntityID` packs a slab index with a generation counter, so an ID captured
before a disconnect cannot address the entity that later occupies the slot.
Never treat an `EntityID` as a bare index. `EntityID(0)` is the "no entity"
sentinel and index 0 is never handed out.

## Content validation belongs in gamedata

Cross-references and range rules are checked in `gamedata.Set.validate()`, at
load time — not at the point of use. A mob with a dangling drop table must fail
at boot, not when something dies. When you add a field to `Item`, `Mob`,
`DropTable`, `Spawn`, `Level` or `Class`, add its rule to `validate()` in the
same change.

Item `width` and `height` are both bounded there now. For a while only `height`
was, which is the shape of omission to look for: a field added beside an
existing one, and its neighbour's rule not copied.

The loaded `Set` is immutable behind an `atomic.Pointer`. Never mutate a loaded
proto. `Reload()` swaps only if every file parsed, so a typo leaves the running
set untouched.

## Mirrored constants

`gamedata.MaxAggroRange` (8) mirrors `world.GuaranteedVisionRadius`, which is
`CellTiles`. Proximity aggro scans the 3×3 AoI neighbourhood, which only
guarantees entities within that radius; a larger `aggro_range` would fire
depending on where in its cell the mob stood. `gamedata.ClassCount` (4) mirrors
`world.PlayerAppearanceCount / 2`: class is `appearance / 2` (`world.ClassOf`),
so the model count must be exactly twice the class count.
`world.EntityKind` mirrors the `EntityKind` enum in `schema/packets.yaml`, which
generates `protocol.EntityKind*`. The value rides in `Spawn.kind` and decides
what the client draws, so a kind added to one and not the other renders a stone
as a skeleton.

`world.TestMirroredConstantsAgree` pins all three — if you change one, that test
tells you about the others.

`gamedata.MaxItemWidth` (5) mirrors `db.InventoryCols`. It is duplicated rather
than imported because `gamedata` loads YAML and has no business importing the
database layer, so `world/entity.go` carries a compile-time assertion instead —
an array index that is 0 only while the two agree. Change one and `world` stops
compiling. The bound matters because an item wider than a page can never satisfy
`CanFitItem`'s `col+width > InventoryCols` test: `FindFreeSlot` then refuses
every slot and the item silently fails to drop, forever, with nothing logged.

## Config

`internal/config` reads everything from the environment so the e2e harness can
start servers on isolated ports. Add new knobs there with a validated default,
and document them in `.env.example`. `GroundItemTTL` is the pattern to copy: it
exists as a knob because the e2e suite needs a lifetime short enough to watch
expire while the durability tests need one long enough to survive two SIGKILLs.

## Tests

`cd server && go test ./internal/... ./cmd/...` for unit and integration.
`make e2e` is the acceptance test and owns the server as a child process so it
can SIGKILL it — a graceful stop would pass against a broken write-behind
design. `make loadtest` is where accidental allocation in the broadcast path
shows up, as rising RSS or tick time against the 50 ms budget.
