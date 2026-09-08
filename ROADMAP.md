# Roadmap: from the MVP spine to a Metin2-like game

The README describes what this project *is*. This file describes what it is
missing, in what order that gets built, and which parts of the current design
are load-bearing enough that they must not be rewritten on the way.

Two things are tracked separately throughout, because they fail differently:

- **Feels like Metin2** — the loop. Kill things, watch a number go up, break a
  metin stone, gamble an upgrade, lose the item, do it again. This is systems
  work, mostly server-side, and it is where the design risk lives.
- **Looks like Metin2** — terrain, UI chrome, damage numbers, the bottom bar,
  the orbit camera at the right height. This is client work, almost entirely
  decoupled from the server, and it is where the *asset* risk lives (see
  [Decisions needed](#decisions-needed)).

The current build has a correct spine and almost none of either.

---

## 1. Where the project stands

~12k lines. Login → character select → move with server-side collision → see
another player → hit a mob → mob drops → the drop survives `kill -9`. That is
exactly what the README claims, and the e2e suite proves it.

### 1.1 Load-bearing — these do not get rewritten

| Thing | Why it survives contact with everything below |
|---|---|
| **Zone actor** (`world/zone.go`) — one goroutine, 20 Hz ticker, mailbox | Every system added below is "more work on the tick" or "more command types". None of them need locks, because none of them touch entity state off the zone goroutine. |
| **Reply-into-mailbox persistence** (`persist/persist.go`) | The pattern that makes *any* durable system safe: do the transaction on a worker, post the result back into the zone's mailbox, apply it on a later tick. Yang transfers, equipment moves, upgrade attempts, storage, trade — all of them are this shape. It is already general; it just needs more `Result` types. |
| **Packet codegen** (`schema/packets.yaml` → `make gen`) | The two codecs cannot drift. Every phase below adds packets by editing the schema, never by hand-editing the generated files (a hook blocks that). |
| **`gamedata` atomic-pointer content set** | Content reload without locking readers, cross-references validated at boot. Skills, quests, NPCs, shops, metin stones and drop affixes are all "another YAML file loaded into `Set`". |
| **Entity slab + generation IDs** (`world/entity.go`) | Allocation-free tick path, and stale IDs resolve to `nil` instead of to a stranger. |
| **AoI grid** (`world/aoi.go`) | The kind-aware spawn/despawn diff already handles three kinds; a fourth and fifth cost nothing. |
| **Postgres as the only authority at rest** | The item-instance model (`owner_char_id` + `slot`, or a `ground_items` row, never both) extends to equipment and storage by widening what a "slot" means, not by changing the model. |

### 1.2 MVP placeholder — scheduled for removal

Load-bearing *today* and explicitly temporary. Each row names the phase that
removes it.

| Placeholder | Where | Replaced by |
|---|---|---|
| ~~`PlayerAttackMin/Max`, `PlayerDefense`, `PlayerMaxHP` as flat constants~~ | ~~`world/zone.go:39-42`~~ | **Done in Phase 1** — `world/stats.go` derives them from level, status points and the auto-equipped weapon; equipment *slots* still land in **Phase 4** |
| ~~`bestWeapon` auto-equip on every pickup~~ | ~~`world/weapon.go`~~ | **Done in Phase 4** — real equipment slots and an equip UI |
| ~~The `Damage` packet carrying a *negative* value to mean regen or resurrection~~ | ~~`world/zone_combat.go` (`tickRegen`, `onRespawnReq`)~~ | **Done in Phase 1** — `VitalsUpdate` carries HP/SP and both maxima; `Damage` is always a hit |
| ~~`RespawnReq.type` as a bare `u8` with `1 = town` in a comment~~ | ~~`schema/packets.yaml`~~ | **Done in Phase 1** — the schema has an `enums:` section and both codecs get named constants |
| ~~Code-built `Label` HUD, `_build_hud()`~~ | ~~`client/scripts/World.gd`~~ | **Done in Phase 3** — `scenes/ui/HUD.tscn` and friends, a `Theme`, orbs, minimap and a message log. The *grid* inventory is still a list and lands in **Phase 4**; chat is **Phase 7** |
| ~~`PlaneMesh` + grid shader for the ground~~ | ~~`client/scripts/World.gd`~~ | **Done in Phase 3** — heightmap terrain with 4-layer splatting. The grid shader survives as the F1 debug overlay, on purpose |
| ~~`PlayerAppearance` = FNV hash of the character name~~ | ~~`world/weapon.go`~~ | **Done in Phase 4/5** — class, gender, job, and weapon appearance |
| ~~Passwords sent in the clear over TCP~~ | ~~`game/game.go`, `net/conn.go`~~ | **Done in Phase 0** — the listener is TLS-only (`net/tls.go`) |

### 1.3 The one structural hole — **half filled**

**There was no zone lifecycle.** `zones map[int]*world.Zone` was built once at
boot in `cmd/gameserver/main.go` and never mutated. `world.Registry` replaced it
in Phase 6: maps come from content, warps hand players between them, and the
progress snapshot carries the map so a crash mid-crossing lands on exactly one.

What is still missing is the *dynamic* half — zones created and destroyed at
runtime — which is what instanced dungeons and channels need.

Everything in the back half of this roadmap sits on that one missing piece:

- ~~**Warps** between maps need handoff (leave zone A, flush state, enter zone B).~~
  **Done** — `world.Registry`, and a departure queued on the tick and performed
  by one goroutine off it.
- **Channels** need the same zone content instantiated more than once.
- **Instanced dungeons** need zones created on demand and destroyed when empty.
- **Guild land / boss instances** are the same thing again.

It was the only genuinely new *architecture* in this document. Everything else
is new systems inside an architecture that already fits them. The static half
landed early, out of order, because portals are what make a second map worth
having; the three remaining rows all need the same thing, which is zones with a
runtime lifetime.

---

## 2. What Metin2 is, as a system inventory

Written at the level of *mechanic shape*, which is what a roadmap needs. Where a
specific number or proper noun appears it is marked **[verify]** — those are
design-relevant enough to check against a live client or the wiki before they
become tuning constants, and they are not something to build a spec on from
recall.

| System | Shape | Notes |
|---|---|---|
| **Empires** | Three kingdoms; a character belongs to one; maps 1/2/3 are kingdom-locked, later maps shared; empire chat; PvP across empire lines on border maps | Decides the character-creation flow and every map's access rule. Cheap to add early as a column, expensive to retrofit into content. |
| **Classes** | 4 classes × 2 skill trees each: Warrior (body / mental), Ninja (blade / archery), Sura (weaponry / black magic), Shaman (dragon power / healing) **[verify tree names]** | Gender is tied to class in the original **[verify]**. Class gates weapon types — which this codebase already models as `WeaponType`. |
| **Levels & status points** | Level 1 → cap; status points spent into VIT / STR / DEX / INT; each level also grants flat HP/SP | Cap is 120 in the current Gameforge version; older and private servers cap at 99 or 105 **[verify against your target version]**. |
| **Skills** | Active + passive, per tree; skill points from levels; skill *levels* raised by books and by reading time; mastery ranks M/G/P gate the top levels **[verify thresholds]** | Cooldowns, SP costs, cast locks. Some skills are AoE — see the radius ceiling in [§5](#5-invariants-no-phase-may-break). |
| **Metin stones** | The namesake. A stationary destructible object in a field; hitting it spawns successive waves of monsters that immediately attack the attacker; breaking it yields a drop table. Wave size scales with how much HP the stone has lost — the early waves are one group, the last up to three **[verify exact schedule]** | Mechanically small, enormous for feel. Maps onto the existing slab + drop machinery almost directly. |
| **Combat** | Click-to-attack with hold-to-repeat; melee has an arc; damage from attack rating vs. defence, with critical / piercing / block / dodge rolls and type-and-element bonuses | This codebase already does the arc (`mobsInReach`); everything else is missing. |
| **Items** | Instance-level state: refine level +0..+9, up to 3 socketed spirit stones, up to 5 random bonus affixes | Instance state is *per physical item*, which is why row-per-instance was the right call. |
| **Refinement** | At an NPC blacksmith, upgrading costs Yang and materials, success chance falls with each grade, **and failure destroys the item permanently**. Upgrading with refinement scrolls instead cannot destroy it. Past +9 items evolve into "epic" variants | Verified. The destroy-on-failure asymmetry is the whole reason the system generates economy pressure, so it must be modelled, not softened. |
| **Yang** | Single currency, drops from mobs, held on the character and in the safebox; large denominations get names (Won/Jun/Dan) **[verify]** | |
| **Inventory** | A *grid*, not a slot list — items occupy 1×1, 1×2 or 1×3 cells; several pages; a separate equipment window; a warehouse/safebox with its own password | The grid is a real constraint, not decoration: it is why bag space is a resource. |
| **NPCs** | Shops, blacksmith, storage keeper, guild manager, stablemaster, teleporter, quest givers | Static entities with a click-to-open dialog. |
| **Quests** | Lua-scripted in the original; level quests every ~5 levels, collection quests, dailies | The scripting engine is a genuine sub-project. |
| **Party** | Up to 8 **[verify]**; shared EXP; leader-assigned roles that grant party-wide bonuses | |
| **Guild** | Creation at an NPC, guild levels and skills, guild war, guild land | |
| **PvP** | Duel, PK flag with protection below a low level **[verify]**, free PvP on border maps, guild war | |
| **Horse / mount** | Unlocked at a low level from the stable; faster movement; horse levels and horse-only skills; later replaced by mount items | |
| **Maps & channels** | Kingdom maps 1–3, shared field maps, dungeons (instanced and not), multiple channels per map | |
| **Look** | Asian-fantasy art direction, chunky stylised models, saturated palette, splatted heightmap terrain, water, day/night, fog | |
| **UI** | Bottom-centre bar with HP/SP orbs and quickslots, minimap top-right, chat bottom-left, target HP bar, ornate dark window chrome | The single most recognisable thing about the game, and pure client work. |

---

## Decisions needed

Three forks that change what gets built. They are here rather than inside a
phase because the answers reorder work.

### D1. Art direction — the largest single gap in "looks like"

The client ships KayKit CC0 models: cartoon medieval knights, barbarians, mages
and skeletons. They are good assets and completely wrong for Metin2's
Asian-fantasy look. Three options:

- **(a) Keep KayKit.** Build Metin2's *systems* with different art. Fastest, and
  everything in this roadmap still applies unchanged. The game will play like
  Metin2 and look like a KayKit demo.
- **(b) Source or commission stylised Asian-fantasy assets.** Characters with
  visible equipment tiers, metin stone models, NPCs, terrain texture sets, UI
  chrome. This is a budget and a schedule of its own, and it should start early
  because Phase 3 and Phase 4 both consume it.
- **(c) Hybrid.** Keep KayKit for mobs; replace player models and UI first,
  since those are what the player looks at continuously.

**Not an option:** shipping extracted Metin2 client assets. Original or licensed
only.

### D2. Target version

Systems, caps and rates differ substantially between the original, the current
Gameforge version, and typical private servers. Pick one as the reference before
tuning any number, or the **[verify]** markers above have nothing to resolve
against.

### D3. Scripting language for quests

Lua (`gopher-lua`) mirrors the original and gives content authors real control,
at the cost of embedding an interpreter and sandboxing it. Data-driven YAML
quests are far cheaper and hit a ceiling fast. The `gamedata` package is shaped
for the YAML answer today; the Lua answer is a new package. Decide before
Phase 9, not during it.

---

## 3. Phase plan

Ordered by **noticeable-Metin2-ness per unit of work**, not by system taxonomy.
Depth decreases with distance — the near phases name files and packets, the far
ones name shapes.

Every phase carries an acceptance criterion in this repo's idiom: an assertion
the e2e suite makes, ideally one that survives a `kill -9`.

---

### Phase 0 — Hardening before anyone else connects — **done**

Small, and it blocked any public or semi-public test.

| Item | Detail | Landed as |
|---|---|---|
| Wire encryption | Passwords were sent in the clear. bcrypt at rest was already correct; the wire was not. | TLS-only listener. `net/tls.go` builds the config and mints a self-signed certificate when no keypair is configured; `Listen` refuses a nil config, so there is no plaintext mode to regress into. All four clients (Godot, e2e harness, loadtest, unit tests) speak TLS. |
| Login rate limiting beyond `maxLoginFailures` | Per-IP, not just per-connection — the old counter cost an attacker one TCP handshake per five guesses. | `game/ratelimit.go`. Keyed on the host from `Conn.Remote`, counting failures only so a shared NAT is not punished for its successful traffic. Bounded map with a timer sweep. `CreateAccount` also gained a pre-hash duplicate check, so a repeated username no longer costs a bcrypt round. |
| Packet size and rate ceilings | Size was already bounded by the `uint16` frame header; the rate was not. | `maxPacketsPerWindow` (200/s) on the read goroutine in `net/conn.go`, set above the 160/s the zone itself will honour so a lag burst does not disconnect a real player. |
| Structured metrics | The `zone stats` log line was the only visibility. | `internal/metrics`, expvar at `/debug/vars` on `MMO_METRICS_ADDR` (loopback by default). Tick timings and entity counts are republished into atomics from `recordTick`, on the zone goroutine that owns them; queue depths are read straight off the channels. |

**Acceptance:** the loadtest runs against a TLS listener with no tick-time
regression. Pinned in the e2e suite by `TestListenerRefusesPlaintext`,
`TestLoginThrottleIsPerIPNotPerConnection` (spends its guesses across separate
connections, which a per-connection counter would survive) and
`TestPacketRateCeilingDropsAFlood`.

---

### Phase 1 — Progression: EXP, levels, status points, real stats — **done**

The cheapest real win in the document. `characters.level` existed, was set to 1
at creation and never updated after; `characters.exp` was read into the struct
and never used; `mobs.yaml` carried `exp:` and nothing read it. The wiring was
most of the work.

| Item | Detail | Landed as |
|---|---|---|
| Content | Per-level EXP requirement, and per-class starting points and coefficients. | `levels.yaml` (99 rows, classic-shaped curve, every number `[verify]`) and `classes.yaml` (four classes, id = `appearance / 2`, Metin2-shaped formulas, `[verify]`). Both validated at boot: contiguous levels, exactly four classes, positive bases. Training Dummy `exp` tuned so three kills reach level 2, pinned by `TestDummyExpReachesLevelTwoInThreeKills`. Mob attack rescaled ×8 against the new ~800 HP. |
| Migration `0004` | `characters` gains `st`, `ht`, `dx`, `iq`, `status_points`, `sp`, `max_sp` and `progress_version`. | Existing rows backfilled to their class base from `appearance / 2` (a snapshot of `classes.yaml`; the row is the authority once written). 0003 was already `appearance`. |
| `world/stats.go` | Derived combat stats. | `ComputeStats` (pure) from class, level, status points and the auto-equipped weapon's `attack_min/max`; `recomputeStats` caches them on the entity on enter, level-up, allocation and weapon change. `PlayerAttackMin/Max`, `PlayerDefense`, `PlayerMaxHP` deleted. Attack speed and move speed stay constants until DX and mounts. |
| `world/zone_combat.go` | EXP and level-up. | `onMobDeath` → `awardExp(killer, proto.Exp)` before the slab slot is freed; exp is within-level and one award can cross several levels; level-up restores HP/SP, grants points, broadcasts `LevelUp` + `VitalsUpdate`, and writes at once. `onAllocStatPoint` checks `points > 0` and the cap on the zone goroutine before decrementing; refusals are `ServerError` 20-22. |
| `persist` | Progression is not lossy. | `SaveCharacterProgress` on the **critical** queue, guarded by `progress_version` so two in-flight snapshots cannot land out of order. A snapshot that fails or is refused by the version comes back as a `ProgressResult` into the zone mailbox and is retried -- at once when the zone was merely behind the row, at the next checkpoint on a database error. The 30 s checkpoint stays lossy, never writes `level`, and level-guards hp/sp/exp (`exp` only ever grows within a level). Logout and shutdown write the full snapshot; a reconnect carries the evicted entity's live progression over rather than re-reading a row that may lag; the persistence workers outlive the signal context so the shutdown snapshots actually run. |
| Schema | Five packets and generated constants. | `ExpGain`, `LevelUp`, `VitalsUpdate` (replaces every negative `Damage`), `StatusUpdate`, `c2s AllocStatPoint`. `packetgen` gained an `enums:` section: `RespawnType` and `StatType` come out as `protocol.RespawnTypeTown` / `Packets.RESPAWN_TYPE_TOWN`, with `protocol.<Enum>Name` as the validity check for values off the wire. |
| Client | Temporary HUD. | Code-built status window on `C` with `+` buttons (kept out of the focus chain, or Space would press them), an EXP bar, an expanding level-up ring, and a synthesised chime via `AudioStreamGenerator` -- the client ships no audio assets. |

**Acceptance:** `TestLevelUpSurvivesKill9` kills training dummies until level 2,
asserts `LevelUp` and the new points, spends one, asserts the `characters` row
matches what the client was told, `kill -9`s, restarts, and finds the level,
the exp and the spent point still there.

---

### Phase 2 — Metin stones — **done**

The namesake mechanic, and the moment the game stops being a tech demo. Small
diff, disproportionate payoff, so it came before the UI work.

**Shape:** a stationary destructible entity standing in a field. Hitting it
spawns waves of monsters that immediately aggro the attacker. Waves get larger
as its HP falls. Breaking it rolls a drop table.

| Item | Detail | Landed as |
|---|---|---|
| Content | `rank: metin` in `mobs.yaml` plus a wave schedule. | A `waves:` list on the `Mob` proto — `at_hp_pct`, `mob_vnum`, `count` — and `RankMetin`. Two stones ship: 2001 Metin of Sorrow (1200 HP, four rungs at 80/55/30/10, its own `metin_sorrow` drop table) and 2099 Cracked Metin, the e2e fixture. `validate()` gained nine rules, the load-bearing one being that a wave mob must have `move_speed > 0 && chase_range > 0` — without it `tickMobBrain`'s passive early-out leaves the wave standing where it spawned, and a field of statues reads as an AI bug rather than as bad content. Spawns are fixed points (`min == max` regions): a stone is a landmark. |
| `world/entity.go` | `KindMetin = 4` on the wire. | A kind rather than a rank, because the client draws from `Spawn.kind` and because a stone has to stay out of `tickRegen` and the mob brain. `Entity` gained `nextWave` and `summons`. |
| `world/zone_combat.go` | Threshold crossing and summoning. | `queueMetinWaves` walks the schedule and can cross several rungs in one hit, the structural twin of `awardExp` crossing several levels. `tick` has an explicit **empty** `case KindMetin:`: a stone that regenerated 1.5% of its maximum every three seconds would be unbreakable at low levels, and `TestAMetinDoesNotRegenerate` fails if anyone folds that arm into `KindMob`. `mobsInReach` became `targetsInReach` and collects stones too; `respawnMob` became `spawnFromSlot` and picks the kind from the rank. |
| Deferred work | New. | Waves are **queued** in `applyDamage` and applied at the end of `tick()`, beside `expireGroundItems` and `tickRespawns`. `applyDamage` is reachable from inside `slab.Each` — a mob's own swing runs there — and `Slab.Each` forbids alloc and free from inside the walk. See [§5](#5-invariants-no-phase-may-break) 10. |
| `world/aoi.go` | Nothing, as predicted. | The grid is kind-agnostic by construction; even the packet builders needed no arm, since a metin falls through to the generic `Spawn`. |
| Schema | No new packet. | An `EntityKind` enum instead, so `Spawn.kind` stopped being a bare `u8` with a prose comment and the constants duplicated across `entity.go`, `EntityView.gd` and `World.gd` collapsed onto the generated ones. `TestMirroredConstantsAgree` pins the pair. No c2s packet and no new attacker-controlled field, so the phase needed **zone-actor-reviewer** but not **protocol-authority-reviewer**. |
| Client | Procedural, not an asset. | A tapered obelisk from primitives that pulses, flashes when hit and shatters into debris. `tools/check_assets.py` requires the generic idle clips in every `.glb` under `assets/models/mobs`, and a rock has no animations at all — shipping one would break `make check-assets` for nothing. `World.gd` targets stones as well as mobs, or the stone would be unclickable. |

**The summon rule, which the roadmap left open:** summons **despawn when the
stone breaks**. That is what bounds the live population — a stone never
regenerates and its schedule only descends, so one stone can never put more than
the sum of its counts on the field, and breaking it clears the board. No TTL and
no config knob. Phase 5's AoE work inherits this.

**The gotcha, and where it actually got fixed:** `Slab.Alloc` zeroed the entity,
so `spawnSlot` came back as **0**, not −1 — a valid index. A summoned mob would,
on death, claim `z.spawns[0]` and schedule a respawn for a mob it had never met.
The fix went into the `Slab.Alloc` composite literal beside `cellIdx: -1` rather
than into the summon path: the default belongs where no future caller can forget
it. `claimRespawnSlot` distinguishes "no slot" from "corrupt slot" and logs the
second. `TestSlabAllocHandsOutNoSpawnSlot` and
`TestKillingASummonDoesNotClaimTheFirstSpawnSlot` pin both halves.

**Two things the acceptance test found, both content:** the fixture stone first
stood two units off the corner of the cursed field, so the test arrived already
mauled by mobs that had nothing to do with it; and its HP was tuned against a
swing range that does not exist, because a level-1 character is unarmed and
unarmed means `attack_min == attack_max`. Its second wave rung exists because a
melee swing is an arc: the early summon is cut down by the same swings that
break the stone, so without a late rung there is nothing alive left to watch
despawn.

**Acceptance:** `TestBreakingAMetinSummonsAWaveAndDropsLoot` — the stone arrives
as `EntityKindMetin`; hitting it summons a Skeleton Minion; that minion closes in
and lands a `Damage` on the attacker; the break yields `GroundItemSpawn` (the
committed-transaction proof, not `Die`); a summon leaves the field with the stone
**without dying**; then `kill -9`, restart, and the drop is still there and still
lootable.

---

### Phase 3 — Client feel: input, camera, HUD, terrain — **done**

Everything a player perceives in the first ten seconds. The roadmap called this
"almost entirely client-side"; it was almost right. Click-to-move needs a
walkable path, the client had no collision data, and the schema had no way to
ship any — so the phase opened with a wire change, and earned an e2e assertion
for it.

| Item | Detail | Landed as |
|---|---|---|
| Wire | The schema had no `bytes` type. | `Writer.Blob` / `Reader.Blob` in `protocol/codec.go`, and `bytes` in both `packetgen` emitters. The codec method is **Blob**, not Bytes: `Writer.Bytes()` already means "the frame so far", so `goScalar{"bytes": {..., "Bytes"}}` would not have compiled. Three deliberate differences from `String`, all because these blobs are map data and a short read is a *wrong map*: `Blob` sets a sticky error instead of truncating, `EncodeFrame` refuses the frame, and `Reader.Blob` **copies** — `take` returns a view into the per-connection read buffer that the next packet overwrites. `packetgen` also gained a startup check that the Go and GDScript scalar tables cover the same types; only the Go table was consulted by `checkField` and only the Go output is parse-checked, so a type added to one and not the other produced a compiling server and a `.gd` file of empty substitutions read out of the nil map. |
| **3a** Input | Click-to-move, and the grid it needs. | `MapData` (opcode `0x0218`), sent **before** `EnterWorld` — the client reassembles it while still on character select, so the chunks carry their own `width`/`height` and the grid is state on the `Net` autoload rather than a signal payload, which would have fired into nothing. Built once in `NewZone` as finished frames, not packets: `Conn.Send` re-encodes on the *calling* goroutine, so pre-built packets would still have re-encoded 262 KB on the zone goroutine at every login. `AStarGrid2D` does the pathing with `DIAGONAL_MODE_AT_LEAST_ONE_WALKABLE` — see the gotcha below. WASD stays and always wins. |
| **3b** Camera | Metin2's framing, not a debug camera's. | Further back (11 at −32°), aiming at chest height, tilting to nearly overhead, near limit out to 4. Eased zoom. The camera pulls in when terrain would occlude it, sampling along the ray rather than raycasting — the heights are already on the CPU. |
| **3c** Terrain | Client-only, as predicted. | `cmd/mapgen` grows `-height-out`, a float32 field with the same magic-and-version header idiom as the `.grid`, generated from the **same landmark constants**: the rock cluster is a mound because it is blocked, the river a channel because it is water, the town flat because it is the safezone. A subdivided `PlaneMesh` displaced in the vertex shader; `Terrain.gd` samples the same floats for entity placement, so one source of truth for the ground. Four procedural splat layers keyed off slope, height and the collision grid. Procedural sky, distance fog, an eight-minute day/night cycle, a water plane, and a primitive town around the safezone. |
| **3d** HUD | `.tscn` scenes, a `Theme`, orbs. | `HUD.tscn` plus `StatusWindow` and `RespawnDialog`, a `theme.tres` of procedural chrome, HP/SP orbs as a shader, eight quickslots wired to nothing (skills are Phase 5), a minimap built from the collision grid, a target frame, a message log, pooled floating damage numbers, a `GPUParticles3D` spark on every landed hit, and `Sfx.gd` — hit, pickup, level-up and a low ambient bed, all synthesised, as the level-up chime already was. None of the effects get an `ANIM_*` constant: `check_assets.py` requires every one of those to exist in every GLB, and an impact burst is not something a GLB carries. |
| Acceptance | Two halves. | `TestTheCollisionGridArrivesBeforeEnterWorld` for the wire, and `make client-test` for everything Go cannot reach. |

**The compression pairing, which nothing in the repo could have told us.** Go's
`compress/flate` writes a *raw* deflate stream; Godot's `COMPRESSION_DEFLATE`
runs zlib at windowBits 15 and wants the header and the adler32. Handed a raw
stream it returns an empty array and no error the client can distinguish from an
empty map. Every Go test passed against a stream no client could read, because
`compress/flate` round-trips its own output perfectly. The server uses
`compress/zlib` now, `TestTheStreamIsZlibWrapped` checks the header bytes, and
the Godot smoke test is the only thing that proves the two inflaters agree.

**The gotcha this phase hit, which the roadmap did not predict.**
`AStarGrid2D`'s default diagonal mode cuts the corner between two solid tiles.
Both endpoints of that step are walkable so the path looks legal — but movement
is sent at 10 Hz in sub-tile increments, and an intermediate position lands
inside the wall. `MoveCorrect`, path cancelled, re-path into the same corner. It
is position-dependent and reads as lag rather than as a bug, which is
[§5](#5-invariants-no-phase-may-break) 3 in a new costume: a radius or a step
that is *usually* fine.

**Two things kept rather than replaced.** The tile-grid shader existed so a
`MoveCorrect` was "visibly explainable rather than mysterious", and terrain took
that away — so it moved onto the F1 overlay and now displaces with the same
heightmap. And WASD stays, because its debug value is real.

**Where `Attrs()` ended up.** `CollisionMap.Attrs()` returns a copy, so no
caller can edit the live map by accident. That does **not** make the grid
immutable: `SetAttr` after a zone has packed its chunks desynchronises every
connected client silently, and the symptom is a client walking into an invisible
wall. Nothing outside `cmd/mapgen` writes to a map today; anything that ever
needs to must rebuild `Zone.mapFrames` in the same change.

**Acceptance:** `TestTheCollisionGridArrivesBeforeEnterWorld` asserts the chunks
arrive ahead of `EnterWorld`, that the reassembled and inflated payload equals
`map01.grid` byte for byte, and that spawn, the rock cluster and the river are
what the client was told. `make client-test` boots the real client headless
against a live server and asserts the grid inflated on the Godot side, the
landmarks are where they should be, the terrain and HUD nodes exist, and the
level and HP orb are actually *populated* — an existence check would pass
against a HUD nothing ever reaches.

### Phase 4 — Economy: Yang, equipment, the item grid, NPCs, refinement — **done**

The largest single phase, and the one that turns loot into a game. Split into
shippable slices in this order.

**4a. Yang.** `characters.gold`, drops from mobs, a `GoldUpdate` packet. Its own
migration and its own transaction path — money moving is as durable as item
ownership, and it follows the same reply-into-mailbox rule.

**4b. Equipment slots.** `item_instances.slot` gains a companion `window`
discriminator (`0 = INVENTORY` / `1 = EQUIPMENT` / `2 = STORAGE`), and
`item_instances_owner_slot_uniq` is replaced by `item_instances_owner_window_slot_uniq`
over `(owner_char_id, "window", slot)`. Slots: weapon, body, helmet, shield,
earring, necklace, bracelet, shoes, two rings. Deletes `bestWeapon`.

**4c. The inventory grid.** Items occupy 1×1, 1×2 or 1×3 cells across pages.
Placement is application-validated on the zone goroutine before the transaction,
refusing overlaps and out-of-bounds moves server-side.

**4d. Item instance state.** Migration 0006: `refine_level` (+0..+9),
`socket0..2`, `attr_type0..4` and `attr_value0..4`. Affixes roll at drop time,
inside the same transaction that creates the instance.

**4e. NPCs and shops.** `npcs.yaml`, static entities (`KindNPC = 5`), click to
open dialog. Shop buy/sell with Yang, Weapon Dealer, Armor Dealer, General Store,
and Blacksmith.

**4f. Refinement.** At the blacksmith: Yang and materials, success chance falling
per grade, **failure destroys the item permanently**. Refinement scrolls provide
the non-destructive path. The destroy path uses atomic `DELETE ... RETURNING`.

**Acceptance (e2e):** `TestPhase4EconomyAcceptance` asserts buying an item;
equipping it; observing weapon changes for a second client; upgrade failure
permanently destroying the item row; `kill -9`; restart; Yang balance,
equipment, and destroyed item absence survive intact.

---

### Phase 5 — Skills and classes — **done**

**Adds:** class choice / specialization, two skill trees per class, active and
passive skills, SP as a real resource, chunky regeneration, cooldowns, skill
books and levelling, and AoE radius targeting capped at 8.0 per Invariant 3.

| Area | Work | Landed as |
|---|---|---|
| Migration | `characters.job`, `character_skills(char_id, skill_vnum, level, mastery, last_read_at)`. | Migration `0007_skills_phase5.sql` adds `job` and `skill_points` columns to `characters`, and the `character_skills` table with versioned progress saves. |
| Content | `skills.yaml`: 40 skills across 4 classes and 8 specialization trees. | Body & Mental Warrior, Blade & Archery Assassin, Weapon & Magic Sura, Dragon & Lightning Shaman. Costs, cooldowns, ranges, radiuses, damage formulas, and scaling. |
| Validator | Enforce Invariant 3. | `gamedata.MaxSkillRadius = 8.0` mirrors `world.GuaranteedVisionRadius = 8.0`, pinned in `TestMirroredConstantsAgree` and enforced across all skills at boot. |
| `world` | Cooldowns, SP chunky regen, AoE victim query. | Cooldown tracking per entity, SP consumption and 3-second chunky regen in `tickRegen`. `targetsInRadius` gathers victim IDs without mid-loop slab allocations per Invariant 10. Self buffs, targeted attacks, and healing supported. |
| Schema | Packets for skills and combat. | `SelectJob`, `AllocSkillPoint`, `SkillUse`, `SkillList`, `SkillUpdate`, `SkillEffect`, and `CooldownSet`. |
| Client | UI abilities tab & quickslots. | Character window "Abilities" tab with specialization picker at Lv 5, skill point allocation, and cast buttons. HUD quickslots 1–4 with cooldown overlays and hotkeys. |

**Acceptance (e2e):** `TestPhase5SkillsAcceptance` specializes into Body Warrior,
allocates Sword Spin (`vnum 2`) and Aura of the Sword (`vnum 4`), casts Sword Spin
dealing AoE damage inside radius, asserts cooldown refuses an immediate second cast,
casts Aura buff, performs `kill -9` restart, and asserts learned skills, job, and
points survive intact in memory and Postgres.

---

### Phase 6 — Zone lifecycle: warps, channels, dungeons — **done**

The structural piece. Everything after this depends on it.

**Done: the registry, handoffs, channels, teleporters, and dynamic dungeons.**
The fixed `zones map[int]*world.Zone`, built once in `main` and never mutated —
"the one structural hole" — is now `world.Registry`. The set of maps comes from
content: `LoadRegistry` reads every map id named in `spawns.yaml` and `warps.yaml`,
loads `mapNN.grid` for each, and checks both ends of every warp against the
collision maps. Adding a field map is a content change.

| Item | Detail | Landed as |
|---|---|---|
| Content | Two maps, and portals between them. | `cmd/mapgen` became data-driven (`maps.go`): one `mapDef` produces both the grid and the heightmap, so a blocked circle is a mound and a water band is a channel on *any* map. **map02, the highlands** — a mountain massif across the middle, a lake with a ford, a corner safezone. Its own mobs (Highland Revenant, Marauder, and a Metin of Stone whose waves are Revenants). `warps.yaml` is a pad, a radius and a destination, validated at boot. |
| Handoff | The zone decides, the session layer performs. | A warp is checked against the position the server *accepted*, never what the packet asked for. The departure is **queued and drained at the end of `tick()`** beside the other deferred work, because it frees a slab slot. By the time the request is posted the entity is gone from the origin zone, so there is no window where a character is on two maps. |
| Durability | The map travels with the position. | `db.CharacterProgress` gained `MapID`, written in the same `UPDATE` as x/y — they are one fact. The snapshot is taken **at the destination** before the entity leaves, and `removeEntity` skips its usual logout save for a warping entity: writing again would carry a newer version with the origin map's id and undo the crossing. A crash mid-warp therefore lands the character on exactly one map, at coordinates that belong to it. |
| Progression | Carried live, not re-read. | The row can lag the zone by a checkpoint interval, so a handoff that re-read it would roll back whatever was earned since — the same reason a reconnect carries the evicted entity's state over. Inventory *is* re-read, because items are owned by the character rather than by the map and the rows are authoritative. |
| Concurrency | One goroutine performs every transition. | `game.runWarps` drains a buffered channel every zone writes to. It is off the tick because arriving needs a database read, and it is single because that is what stops two zones holding one character. `session.mapID` and `session.zoneID` are atomics. |
| Channels | CH1, CH2 isolated world instances. | Configurable via `MMO_CHANNELS` (defaults to 2). Channel 1 Map 1 = Zone 1, Channel 2 Map 1 = Zone 1001 (`(channel-1)*1000 + mapID`). Separate entity slabs and AoI broadcast grids. `c2s ChangeChannel` and `s2c ChangeChannelResult`. |
| Teleporter NPCs | Clickable NPC dialog destinations. | NPC 9012 with `type: teleporter` in `npcs.yaml`. Interaction opens `TeleportDialog.tscn` showing destinations with Yang prices and min-level checks. `c2s TeleportSelect` validates prerequisites and deducts Yang before handoff. |
| Instanced Dungeons | Dynamic ephemeral zones on demand. | `dungeons.yaml` templates (10001 Demon Outpost). Created on demand via `CreateInstance` with dynamic zone IDs (10001+). Automatically populated with template spawns. Idle instance auto-teardown after players leave. |
| Safezone Self-Healing | Crash resilience for ephemeral instances. | If server restarts or crashes (`kill -9`) while a character is in an instance, `handleCharSelect` detects that the saved instance is gone, safely relocates the player to `DefaultMapID` safezone coordinates `(128, 128)`, and persists the fix to Postgres immediately. |
| Client | UI dialogs and channel indicator. | `TeleportDialog.gd` / `TeleportDialog.tscn`, HUD server display updated to `"CH%d map %d"`, and `NetClient` signals for channel changes and dungeon results. |

**Acceptance (e2e):**
1. `TestWalkingIntoAWarpCrossesToTheOtherMap`: Level gate refusal; valid crossing to Highlands; new entity ID; proper AoI isolation; durability across `kill -9`.
2. `TestMultiChannelIsolationAndSwitching`: Two players at `(128, 128)` on CH1 and CH2 cannot see each other; changing channel via `ChangeChannel` moves them seamlessly; once on the same channel, both see each other spawn; invalid channels rejected.
3. `TestTeleporterNPC`: Interacting with NPC 9012 opens teleporter dialog; level and Yang requirements verified; valid destination deducts 1000 Yang and warps player to Highlands.
4. `TestDynamicDungeonAndKill9Recovery`: Player enters private instance via `DungeonEnter`; instance ID persisted to Postgres; server terminated with `kill -9`; on reconnect, character safely self-heals to Map 1 safezone `(128, 128)` in database and world.
5. `make client-test`: Headless client traverses warps across maps with clean rendering, HUD, and navigation graphs.

### Phase 7 — Social: chat, party, guild, trade, private shops — **done**

Chat is small and enormously humanising — general, shout, whisper, party, guild,
notice, with a bubble above the speaker's head. Party (shared EXP, leader roles
granting party-wide bonuses) and guild (creation, levels, roster) follow.
Player-to-player trade and private vendor shops are item transactions and use
the same committed-then-announced rule as pickup — a trade window that shows
an item before the transaction commits is a duping bug waiting to be found.

| Item | Detail | Landed as |
|---|---|---|
| Migration `0008` | Guilds and memberships. | `server/migrations/0008_social_phase7.sql` adds `guilds` table, `guild_members` table (`char_id`, `guild_id`, `role`, `joined_at`), and `characters.guild_id` with foreign keys and indexes. |
| DB Layer | ACID atomic trade and guild management. | `server/internal/db/trade.go`: `ExecuteTrade` with deterministic `FOR UPDATE` lock order preventing deadlocks, detach-before-reassign preventing unique constraint collisions, and `BuyPrivateShopItem`. `server/internal/db/guild.go`: `CreateGuild`, `AddGuildMember`, `RemoveGuildMember`, `DisbandGuild`, `LoadGuild`. |
| Social Coordinator | Cross-zone and cross-channel routing. | `server/internal/game/social.go`: `SocialCoordinator` managing online players, chat routing (Normal AoI, Shout channel-wide, Whisper 1:1, Party, Guild, Notice) with rate limiting, party lifecycle (max 8 members, leader migration, auto-disband), trade state machine (request, distance check, offers, mutual lock/accept, commit, zone inventory rehydrate), and guild operations. |
| Zone / Combat | Party EXP sharing and safezone checks. | `server/internal/world/zone.go` & `zone_combat.go`: `awardExp` refactored for party EXP sharing (+12% bonus per additional member within `PartyShareDistance` = 35.0 units); `CmdTradeCheckDistance`, `CmdTradeApply`, `CmdOpenPrivateShop` (safezone check and move immobilization), `CmdClosePrivateShop`. |
| Schema | Social packets and enums. | `ChatType`, `TradeResultCode`, structs (`PartyMemberInfo`, `TradeSlotInfo`, `GuildMemberInfo`, `PrivateShopItem`), c2s packets (0x0118–0x012B), s2c packets (0x0223–0x0230). |
| Client UI | Chat, speech bubbles, party frame, trade window. | `ChatLog.gd` (input line enabled, Enter focus, channel tabs with colors, prefixes `!` shout, `/w` whisper, `#` party, `%` guild), `EntityView.gd` (3D overhead speech bubbles), `PartyFrame.tscn` (member list with leader star `★` and HP bars), `TradeDialog.tscn` (bilateral offers, mutual lock/accept, focus-mode safe for Space attack key). |

**Acceptance (e2e):** `TestPhase7SocialAcceptance` verifies:
1. Normal chat AoI broadcast between nearby players; direct 1:1 whisper delivery.
2. Party invite, acceptance, mutual `PartyUpdate` broadcast, and party chat isolation.
3. Bilateral trade request, accept, gold offer, mutual lock, mutual accept, atomic `ExecuteTrade` execution, and `TradeResult` success.
4. Guild creation (level 40 + Yang cost check), invite, acceptance, and `GuildInfo` synchronization.
5. Headless client smoke test (`make client-test`) passes cleanly across all maps with all UI components integrated.

---

### Phase 8 — PvP and empires — **done**

The hole is open: `targetsInReach` and `targetsInRadius` include eligible player
targets via `canAttackPvP`, respecting Invariant 1 (zone actor model) and Invariant 10
(zero heap allocations in `applyDamage`). Three empires (Shinsoo, Chunjo, Jinno),
beginner protection, consent-based duels, PK modes, and classic Metin2 alignment titles.

| Item | Detail | Landed as |
|---|---|---|
| Migration `0009` | Empire, alignment, and PK mode persistence. | `server/migrations/0009_pvp_empires_phase8.sql` adds `empire`, `alignment`, `pk_mode` to `characters` table with an index on `(empire)`. |
| DB Layer | Character creation and progress persistence. | `server/internal/db/characters.go`: `NewCharacter` and `CreateCharacter` default to Empire 1 (Shinsoo) if unspecified; `CharacterProgress` and `SaveCharacterProgress` persist alignment and PK mode across checkpoints and logouts. |
| Schema & Wire | Enums, packets, and codegen. | `schema/packets.yaml`: `EmpireType` (0 None, 1 Shinsoo, 2 Chunjo, 3 Jinno), `PKMode` (0 Peace, 1 Guild, 2 Free, 3 Revenge), `DuelResultCode`. Packets: c2s `SetPKMode` (0x012C), `DuelRequest` (0x012D), `DuelResponse` (0x012E); s2c `PKModeChanged` (0x0231), `DuelRequestNotice` (0x0232), `DuelStart` (0x0233), `DuelEnd` (0x0234), `PvPFlagUpdate` (0x0235). `EnterWorld`, `Spawn`, `StatusUpdate`, and `CharSummary` enriched with empire/alignment. `make gen` generated `packets_gen.go` and `Packets.gd`. |
| Combat Layer | PvP targeting, rules, and alignment. | `server/internal/world/zone_combat.go`: `canAttackPvP` enforcing safezone immunity (`z.coll.IsSafezone`), beginner protection (same empire players < level 15 immune), opposing empires freely attackable outside safezones, guild protection, PK modes, and active duels. `applyDamage` flags attackers aggressive for 30s (`PvPFlagUpdate`) and deducts alignment for friendly attacks. `onPlayerDeath` awards/deducts alignment and concludes duels with zero penalty. |
| 1v1 Duels | Consent-based dueling anywhere outside safezones. | `onDuelRequest` & `onDuelResponse` state machine: max distance 15 units, safezone check, 5-minute timeout, clean conclusion on player death/disconnect (`DuelEnd`), and zero alignment penalty for duel kills. |
| Client UI | Empire selection, alignment titles, and chat commands. | `CharSelect.gd` (empire dropdown for Shinsoo, Chunjo, Jinno; empire displayed in character list), `EntityView.gd` (empire name colors: Red, Yellow, Blue; alignment titles `[Noble]`, `[Cruel]`, `[Aggressive]`), `World.gd` (PvP targeting integration in `_cycle_target`, `_nearest_attackable`, and mouse click; duel notices and signals), `ChatLog.gd` (chat commands `/duel <name|accept|decline>` and `/pkmode <peace|guild|free|revenge>`). |

**Acceptance (e2e):** `TestPhase8PvPAcceptance` verifies:
1. Cross-empire PvP between opposing kingdom players outside safezone deals damage.
2. Beginner protection prevents damage between same-empire players below level 15.
3. Consent-based 1v1 duel lifecycle (`DuelRequest`, `DuelRequestNotice`, `DuelResponse`, `DuelStart`, damage allowed inside duel).
4. Absolute safezone immunity inside town (`coll.IsSafezone`) where attacks are refused and deal no damage.
5. Headless client smoke test (`make client-test`) passes cleanly with empire selection and PvP entity rendering.

---

### Phase 9 — Quests, horses, pets, the long tail — **done**

Data-driven quests (`quests.yaml`), NPC quest dialog interaction (Village Guard,
Biologist Chaegirab, Stable Boy), live objective tracking (kill counts, collection,
and item delivery), horse/mount progression (Beginner, Combat, Military), mount
toggling (`/mount` and Ctrl+G), movement speed bonuses (1.35× to 1.5×), and classic
combat restrictions (beginner horse cannot attack; combat horse attacks with mount bonus).

| Item | Detail | Landed as |
|---|---|---|
| Migration `0010` | Horse level and character quest persistence. | `server/migrations/0010_quests_horses_phase9.sql` adds `horse_level` to `characters` table, and creates `character_quests` (`char_id`, `quest_id`, `state`, `progress`, `updated_at`) with primary keys and index on `(char_id)`. |
| DB Layer | Character quest queries and atomic turn-in transaction. | `server/internal/db/characters.go`: `CharacterQuest`, `LoadCharacterQuests`, `SaveCharacterQuest`, `SetCharacterHorseLevel`, and atomic `CompleteQuest` consuming required items, awarding gold, horse level, and items in one transaction. `CharacterProgress` and `SaveCharacterProgress` persist horse level and riding state. |
| Content & Data | Declarative YAML quest definitions and new NPCs/items. | `server/data/protos/quests.yaml` (starter quests 1: Welcome to Realm, 2: Wild Dog Hunt, 3: Biologist Chaegirab Study, 4: Steed Trial). `npcs.yaml` (9006 Village Guard, 9007 Biologist, 9008 Stable Boy) and `spawns.yaml` in Map 1 safezone. `items.yaml` (50005 Horse Medal, 50051 Horse Picture, 50052 Armored Horse Book) and `drops.yaml` rare drop on skeletons. `gamedata.go` boot loader and validation. |
| Schema & Wire | Quest and mount packets and codegen. | `schema/packets.yaml`: `QuestState` (0 None, 1 Active, 2 Completed), `QuestActionType` (1 Accept, 2 Complete, 3 Abandon), `QuestEntry`. C2S `QuestAction` (0x012F), `MountToggle` (0x0130); S2C `QuestList` (0x0236), `QuestUpdate` (0x0237), `QuestDialog` (0x0238), `MountUpdate` (0x0239). `EnterWorld` and `Spawn` enriched with `is_mounted: bool`, `horse_level: u8`. `make gen` generated Go and GDScript packets. |
| Zone Actor & Combat | Quest tracking, mount toggling, combat restrictions. | `server/internal/world/zone_quests.go`: `CmdQuestAction`, `CmdMountToggle`, `onQuestAction`, `onMountToggle`, `updateQuestKillProgress`, and NPC quest dialog resolution. `zone_combat.go`: movement refill uses `effectiveMoveSpeed()`; `onAttack` blocks attacks for beginner horse (<11) and adds horse bonus for combat horse (>=11); `onMobDeath` tracks kill objectives. |
| Client UI & Visuals | Quest dialogs, quest log window, procedural steed. | `QuestDialog.tscn` (NPC dialog, reward summary, Accept/Complete buttons with focus safety), `QuestWindow.tscn` (quest log window opened with `N` hotkey), `ChatLog.gd` (`/mount` chat command), `EntityView.gd` (procedural 3D mount with coat and saddle colors for beginner/combat/military steeds, rider Y-offset), `World.gd` (mount speed prediction, Ctrl+G hotkey, quest/mount network signals). |

**Acceptance (e2e):**
1. `TestPhase9QuestsAndHorsesAcceptance`: Interacting with Village Guard (9006); accepting kill quest; hunting Wild Dogs; objective live tracking to 5/5; turning in for EXP, Yang, and dagger item reward. Interacting with Stable Boy (9008); turning in Horse Medal for Horse Level 1. Toggling mount (`MountUpdate`); movement speed bonus active; attack refusal on beginner horse. Durability across SIGKILL restart (`kill -9`) with quest completions, horse level, and mount state verified.
2. Full test suite: `make test` (unit tests), `make e2e` (all acceptance tests), `make client-test` (headless Godot client passes), `make check-assets fmt vet`.

---

### Phase 10 — Operations — **done**

GM commands and in-game slash dispatcher, an embedded GM web dashboard with REST API,
multi-process sharding with an auth/game server split via Redis session tickets,
anti-cheat telemetry engine tracking movement and teleport anomalies, atomic backup/restore
tools with SHA256 manifests, and production containerization deployments.

| Item | Detail | Landed as |
|---|---|---|
| Migration `0011` | GM permissions and ban persistence. | `server/migrations/0011_operations_phase10.sql` adds `is_gm`, `is_banned`, `ban_reason` to `accounts` table with indexes on `(is_gm)` and `(is_banned)`, and `is_gm` to `characters` table with index on `(is_gm)`. |
| DB Layer | Account and character GM/ban queries and updates. | `server/internal/db/accounts.go`: `Account` struct fields `IsGM`, `IsBanned`, `BanReason`, `SetAccountGM`, `SetAccountBanned`, `IsAccountBanned`. `server/internal/db/characters.go`: `Character` struct field `IsGM`, `SetCharacterGM`. |
| Schema & Wire | Operational packets and session token wire protocol. | `schema/packets.yaml`: c2s `TokenLogin` (0x0131), `GMCommand` (0x0132); s2c `GMCommandResult` (0x023A). `make gen` generated `packets_gen.go` and `Packets.gd`. |
| GM Engine & Actor | Comprehensive in-game GM commands. | `server/internal/world/zone_gm.go`: actor message `CmdGMCommand` executing `/m`, `/item`, `/gold`, `/level`, `/sethorse`, `/go`, `/warp`, `/kill` on zone actor goroutine with `isGM` permission checks. `server/internal/game/gm.go`: administrative dispatcher for `/notice`, `/kick`, `/ban`, `/unban`, `/who`, and programmatic admin methods. `social.go`: routes `/` chat commands to GM engine. |
| Anti-Cheat Telemetry | Rolling window anomaly detection & auto-kick. | `server/internal/anticheat/anticheat.go`: `Tracker` engine with ring buffer `RecentAlerts` (up to 500), expvar metrics, sliding window thresholds for speed, wall collision, and teleport hop violations (>25 tiles), configurable auto-kick. Hooked into `zone.go:onMove`. |
| Multi-Process Sharding | Auth server & game shard split. | `cmd/authserver`: standalone authentication server process. `cmd/gameserver`: `-mode=all\|auth\|game` flag support. Auth server validates credentials and issues Redis session token tickets; game shards authenticate clients via `TokenLogin` and ticket exchange. |
| Admin Dashboard & API | Modern web operations interface. | `server/internal/admin/server.go`: HTTP server with Basic Auth, REST API endpoints (`/api/status`, `/api/players`, `/api/player/kick`, `/api/player/ban`, `/api/player/unban`, `/api/player/item`, `/api/player/gold`, `/api/notice`, `/api/anticheat/alerts`, `/api/anticheat/stats`, `/api/anticheat/config`). `server/internal/admin/static/index.html`: modern dark-themed dashboard embedded via Go `embed.FS`. |
| Tools & Deployment | Backup/restore scripts and containerization. | `tools/backup.sh` (Postgres dump + Redis snapshot + metadata + SHA256 manifest), `tools/restore.sh` (manifest verification + database restore + migrations). Production configurations in `deploy/`: `Dockerfile.gameserver`, `Dockerfile.authserver`, `docker-compose.prod.yaml`, `env.production.example`, `mmo-gameserver.service`. |

**Acceptance (e2e):**
1. `TestGMCommandsInGame`: GM authorization verification; executing `/gold`, `/level`, `/item`, `/sethorse`, `/m`, `/notice`, `/warp`; rejection of non-GM command attempts.
2. `TestAntiCheatTelemetry`: Extreme teleport detection exceeding movement bounds; logging to anti-cheat tracker; ring buffer retrieval and statistics via Admin API.
3. `TestMultiProcessAuthGameSplit`: Auth server credentials validation; token generation in Redis; game shard connection via `TokenLogin`; seamless world entry and character selection.
4. `TestAdminWebAPI`: Unauthorized request rejection (401); Basic Auth authentication; status, player management, notice broadcast, anticheat alerts, and static dashboard serving.
5. `TestBackupAndRestoreScripts`: Atomic backup generation with SHA256 manifest; backup integrity verification; restore execution with database re-application.
6. Full regression suites: `make test`, `make e2e`, `make client-test`, `make check-assets fmt vet`.

---

## 4. Sequencing

```
Phase 0  Hardening ──────────────┐
Phase 1  Progression ────────────┼──> Phase 4  Economy ──> Phase 5  Skills ──┐
Phase 2  Metin stones (done) ────┤                                           │
Phase 3  Client feel (done) ─────┘                                           │
                                                                             │
Phase 6  Lifecycle (warps) ──> Phase 7  Social ──> Phase 8  PvP <───────────────┘
                        └──> Phase 9  Content ──> Phase 10  Ops
```

Phases 1, 2 and 3 are near-independent and can run concurrently — 3 is client, 1
and 2 are server, and they meet only at the packet schema. Phase 4 wants Phase
1's stat table. Phase 5 wants Phase 4's equipment. Phase 8 wants Phase 5's skills
and Phase 6's maps.

---

## 5. Invariants no phase may break

The things a future implementer is most likely to get silently wrong.

1. **All entity mutation happens on the zone goroutine.** New systems add command
   types and `persist.Result` types. They do not add mutexes, and they do not
   touch entity state from a worker.
2. **Nothing is announced to clients before its transaction commits.** Drops,
   trades, upgrades, Yang, storage. The e2e suite tests this with `kill -9`
   precisely because a graceful stop would pass against a broken design.
3. **AoI scans reach 3×3 cells, which guarantees `GuaranteedVisionRadius`.**
   `gamedata.MaxAggroRange = 8` mirrors it. Any *new* radius — AoE skills, metin
   wave spawns, shout chat range, party proximity — is subject to the same
   ceiling, or needs a widened scan. A radius above the guarantee produces
   position-dependent misses that read as lag.
4. **The two packet codecs are generated.** Edit `schema/packets.yaml` and run
   `make gen`. A hook blocks the alternative.
5. **Content is validated at boot, and a bad file leaves the running set
   untouched.** Every new content type joins that rule, with cross-references
   checked at load rather than at the moment something dies.
6. **The server is 2D.** Terrain height is a render-time client concern. If a
   phase proposes 3D collision on the server, that is a much larger change than
   it looks and needs its own justification.
7. **Slab entities come back zeroed, and a zero is not a "none".** `cellIdx` and
   `spawnSlot` both carry an explicit `-1` in the `Slab.Alloc` literal, because
   both zero values are valid indices. Any future field with that shape belongs
   in the same literal, not in each caller. `TestSlabAllocHandsOutNoSpawnSlot`
   pins it — the Phase 2 version of this rule said summons must set it
   themselves, which was the wrong place for it.
8. **Anything shared between the Go server and the Godot client that Go alone
   can round-trip is not proven by a Go test.** Compression is the worked
   example: `compress/flate` decoded its own output perfectly while no client
   could read a byte of it. A format both sides must agree on needs an assertion
   that runs *in Godot* — `make client-test` is where that goes.
9. **Every phase lands with an e2e assertion.** This repo's culture is
   verification-first, and the acceptance criteria above are the roadmap's actual
   definition of done.
10. **`applyDamage` may not allocate or free a slab slot.** It is reachable from
    inside `slab.Each` — a mob's own swing runs on the tick — and `Slab.Each`
    forbids both from inside the walk. Work that needs either is queued on the
    zone (`pendingWaves`, `pendingDespawns`) and drained at the end of `tick()`
    beside `expireGroundItems` and `tickRespawns`. Phase 5's AoE skills add a
    caller here and inherit the rule. Keeping `applyDamage` free of scratch
    buffers is the other half: `onAttack` iterates `z.idsBuf` while calling it,
    and anything that re-ran `targetsInReach` would overwrite entries the loop
    had not reached yet.

---

## 6. Numbers to verify before tuning

Not blocking, but each becomes a constant somewhere and none should be guessed:

| Value | Used by |
|---|---|
| Level cap and the EXP curve | Phase 1 |
| Status points per level, and the HP/SP formula per stat | Phase 1 |
| Metin stone wave schedule and its HP thresholds | Phase 2 — shipped as a guess (80/55/30/10, counts 2/3/3/4) and still unverified |
| Refine success rates per grade | Phase 4 |
| Skill mastery rank thresholds and book mechanics | Phase 5 |
| Party size cap and the leader-role bonus table | Phase 7 |
| PK protection level and PvP flag rules | Phase 8 |
| Class and skill-tree proper nouns | Phases 5, 9 |

The two already checked:
[Item Refinement](https://en-wiki.metin2.gameforge.com/index.php/Item_Refinement),
[Upgrade Items](https://en-wiki.metin2.gameforge.com/index.php/Upgrade_Items),
[Metinstone guide](https://gameforge.com/en-GB/games/metin2-text-of-darkness-metinstone-guide.html).
