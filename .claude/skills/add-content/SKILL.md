---
name: add-content
description: Add or change game content — items, mobs, drop tables, spawns, the level table and the class table — in server/data/protos/*.yaml, with the cross-reference rules that are validated at boot. Use when adding a weapon, a monster, a loot table, a spawn region, or retuning experience or class stats.
---

# Adding content

Content lives in `server/data/protos/`: `items.yaml`, `mobs.yaml`,
`drops.yaml`, `spawns.yaml`, `warps.yaml`, `levels.yaml`, `classes.yaml`. They
load into an immutable `gamedata.Set` published behind an `atomic.Pointer`.

**Which maps exist is content too.** `world.LoadRegistry` builds a zone for
every map id named in `spawns.yaml` or `warps.yaml`, and loads
`server/data/maps/mapNN.grid` for it. A new map therefore needs three things in
one change: a `mapDef` in `server/cmd/mapgen/maps.go` (which produces both the
collision grid and the client's heightmap), spawns for it, and a warp to reach
it. `make seed` regenerates the grids and heightmaps.

Everything here is validated at **load time** by `gamedata.Set.validate()`. A
dangling reference fails at boot, not at the moment something dies. That is the
design — when you add a field, add its rule to `validate()` in the same change
rather than checking at the point of use.

## Items

```yaml
- vnum: 108
  name: Steel Longsword
  type: weapon
  weapon_type: sword_1h
  stackable: false
  attack_min: 8
  attack_max: 14
```

- `vnum` must be unique across `items.yaml`. Existing items sit in a `1xx` block
  (materials and every weapon) and a `2xx` block; follow the neighbours rather
  than starting a new range.
- `weapon_type` must be one of `unarmed`, `sword_1h`, `dagger`, `axe_2h`,
  `staff`, `crossbow`, or empty. It selects the client's animation set, so a
  typo would otherwise render every attack as a punch — `KnownWeaponTypes` in
  `gamedata` mirrors the `WeaponType` constants in
  `server/internal/world/weapon.go` and rejects it at boot instead. Adding a
  new weapon type means touching all three: the constant, that mirror map, and
  the `ANIMATIONS` table in `client/scripts/EntityView.gd`.
- An item with `type: weapon` **must** have a non-empty `weapon_type`.
- `stackable: true` means a pickup merges into a slot the character already
  holds of that vnum instead of taking a new one. It is read at pickup time and
  passed into the transaction (`db.PickupGroundItem`), because the database has
  no notion of content. A material left non-stackable fills a bag forty-five
  rows deep; there is no stack size cap yet.
- There is no equip UI. The server auto-equips the highest-damage weapon in the
  inventory on login and after every pickup, so a new weapon changes animations
  for the wielder and every observer as soon as it is looted.

## Drop tables

```yaml
- id: skeleton_captain
  entries:
    - {vnum: 101, chance: 35, min: 1, max: 2}
    - {vnum: 108, chance: 5, min: 1, max: 1}
```

- `id` unique — existing tables are named after the mob that uses them. Every
  `vnum` must exist in `items.yaml`.
- `chance` is a percentage, 0–100. Each entry rolls independently, so one kill
  can yield several stacks.
- `min >= 1` and `max >= min`.

## Mobs

```yaml
- vnum: 1007
  name: Skeleton Captain
  max_hp: 60
  attack_min: 4
  attack_max: 8
  defense: 2
  move_speed: 3.0
  attack_range: 1.8
  attack_speed_ms: 1200
  aggro_range: 0.0
  chase_range: 14.0
  respawn_sec: 30
  exp: 12
  weapon_type: sword_1h
  drop_table: skeleton_captain
```

- `vnum` unique, in the `1xxx` block used by mobs; `max_hp` positive;
  `weapon_type` from the same list as items.
- `drop_table` may be empty, but if set it must exist in `drops.yaml`.
- `rank` is `normal` (the default when omitted), `cursed`, `boss` or `metin`.
- `exp` is what the killing blow credits to the player; it must not be
  negative. The Training Dummy's `exp` is tuned so three kills leave level 1
  (`world.TestDummyExpReachesLevelTwoInThreeKills`), because the acceptance
  test levels up on it.
- Scale: a level-1 player has ~800 HP, ~9 HP/s regeneration, unarmed attack 7
  and defence 3-4; a starter weapon adds 3-15. Tune `attack_min/max` and
  `max_hp` against that, not against the old 100-HP MVP numbers.

**Rank decides proximity aggro only.** Every rank retaliates when hit; only
`cursed` and `boss` pick their own fights. A mob declared aggressive must be
able to act on it, so for those two ranks `aggro_range`, `move_speed` and
`chase_range` must all be positive — otherwise it would be nominally dangerous
forever and never move.

`aggro_range` must be **≤ 8** (`gamedata.MaxAggroRange`). Proximity aggro scans
the 3×3 area-of-interest neighbourhood, which is only guaranteed to contain
entities within `world.GuaranteedVisionRadius`. A larger range would aggro or
not depending on where in its cell the mob happened to stand.
`world.TestMirroredConstantsAgree` pins the two constants together.

## Metin stones

A stone is a mob row with `rank: metin` and a wave schedule. Its HP, defence,
`exp` and `drop_table` mean exactly what a mob's do; only its behaviour differs.

```yaml
- vnum: 2001
  name: Metin of Sorrow
  rank: metin
  max_hp: 1200
  attack_min: 0
  attack_max: 0
  defense: 5
  move_speed: 0.0
  attack_range: 0.0
  attack_speed_ms: 100000
  aggro_range: 0.0
  chase_range: 0.0
  respawn_sec: 300
  exp: 800
  weapon_type: unarmed
  drop_table: metin_sorrow
  waves:
    - {at_hp_pct: 80, mob_vnum: 1001, count: 2}
    - {at_hp_pct: 55, mob_vnum: 1001, count: 3}
    - {at_hp_pct: 30, mob_vnum: 1002, count: 3}
```

- `vnum` in the `2xxx` block, to keep stones apart from walkers at a glance.
- `move_speed`, `aggro_range` and `chase_range` must all be **zero**. A stone
  never moves, never hunts and never retaliates; it answers a hit with a wave.
- `waves` is required, and only a metin may carry one.
- `at_hp_pct` is 1..99 and must **strictly descend**. The crossing loop walks the
  schedule once, advancing an index, which is what lets one large hit cross
  several rungs at a time.
- `count` is 1..`gamedata.MaxWaveCount` (8).
- `mob_vnum` must exist, must not itself be a metin, and **must have
  `move_speed > 0` and `chase_range > 0`**. A summon that cannot chase is left
  standing by `tickMobBrain`'s passive early-out, and a wave of statues reads as
  an AI bug rather than as bad content.
- Wave mobs want ordinary `rank: normal`. Summons get their target injected
  directly, so `Aggressive()` never matters, and normal rank stops them also
  hunting passers-by.

Summons **despawn when the stone breaks**. That is what bounds them: a stone
never regenerates and its schedule only descends, so one stone can never put more
than the sum of its counts on the field.

Place a stone with a **fixed point** — a `min == max` region in `spawns.yaml` —
because a stone is a landmark and one that moved every restart would not be one.
Leave `SummonRingRadius` (3) of walkable, non-safezone ground around it, and keep
it well clear of any `cursed` or `boss` field: a player fighting a stone inside
someone else's aggro range is fighting two things at once.

## Spawns

```yaml
- map_id: 1
  mob_vnum: 1007
  count: 8
  respawn_sec: 30
  region: {min_x: 100, min_y: 100, max_x: 160, max_y: 160}
```

- `mob_vnum` must exist in `mobs.yaml`; `count` positive; the region must not be
  inverted (`max >= min` on both axes).
- Spawn regions must sit on walkable ground and **clear of a safezone** —
  combat is refused inside one, so a mob standing there is unkillable.
  `server/data/maps/map01.grid` is generated by `make seed`, and its landmarks —
  the rock cluster, the river, the safezone — are named constants in
  `server/cmd/mapgen` because the acceptance test walks into them. Do not place
  a spawn region over one without checking `make e2e` still passes.
- Mob instances are never persisted. They are recreated from this file on every
  boot, which is why a restart repopulates the world.

## Warps

A warp is a pad you walk onto: a circle on one map and a fixed point on another.

```yaml
- id: field_to_highlands
  map_id: 1
  x: 176.0
  y: 176.0
  radius: 2.5
  target_map: 2
  target_x: 80.0
  target_y: 64.0
  min_level: 3
```

Validated in two places, because neither half can see the other:

- `gamedata.validateWarps` checks the shape — a unique id, a radius that is
  positive and no wider than `MaxAggroRange`, a destination that is a different
  map and one with spawns.
- `world.Registry.validateWarps` checks it against the **collision maps**: both
  the pad and the landing point must be walkable, and a warp may not land inside
  another pad, which would bounce the player straight back.

Write both legs. A one-way warp loads and is almost never what anyone meant.

Two things worth knowing when placing one:

- The landing point wants to be **outside the ring of huts** the client draws
  around a safezone (radius ~16), or the player arrives inside a building.
- Mobs near the landing point should be a short walk away rather than in aggro
  range of it. Arriving inside a pack that aggros on sight gives a player no
  moment to work out where they are.

## Levels and classes

`levels.yaml` is the experience table: one row per level, the `exp` a character
at that level needs to reach the next. Rows must be contiguous from 1; the last
row is the cap and its `exp` is ignored (keep it 0); every row below the cap
needs `exp > 0`. A character's exp is progress *within* its level and is
reduced by the row's value on level-up, so raising a row makes that level
longer and nothing else.

`classes.yaml` holds `status_points_per_level`, `max_stat` (the per-stat cap)
and exactly four classes with ids 0..3 — class is `appearance / 2`, the
class-major model order the character-select screen and the server share. Each
class has starting `st ht dx iq` (each ≥ 1 and ≤ `max_stat`), `base_hp` (> 0),
`base_sp`, `hp_per_ht`, `sp_per_iq`, `hp_per_level`, `sp_per_level` (≥ 0), and
integer stat weights for `attack` and `defense` with a positive `div`. The
formulas are in the file header and in `server/internal/world/stats.go`; the
level-1 baselines are pinned by `world.TestComputeStatsMatchesTheClassBaselines`,
so a retune fails that test first and the migration's backfill snapshot second.
Numbers marked `[verify]` were transcribed from memory and are meant to be
checked against the target version before they are relied on.

A live character is not recomputed on SIGHUP; its next kill, allocation, pickup
or relog picks the new numbers up.

## Applying the change

Validate by loading. The cheapest check is to start the server, or run the unit
tests:

```bash
cd server && go test ./internal/gamedata/...
```

A running server reloads content on **SIGHUP**, with no restart and no locking:

```bash
kill -HUP $(pgrep -f bin/gameserver)
```

A parse or validation error leaves the running set completely untouched — the
swap only happens if every file was valid. Check the server log to confirm the
reload was accepted rather than assuming it was.

Ask before signalling a server the user is actually playing on.

## Verify

```bash
make test
```

Add `make e2e` if you changed the mob, drop table or spawn the acceptance test
depends on for its kill → drop → loot → restart sequence.

## Checklist

- [ ] `vnum` / `id` unique within its file
- [ ] Every cross-reference resolves: drop entries → items, mob → drop table,
      spawn → mob
- [ ] `weapon_type` is a known name; `type: weapon` implies one is set
- [ ] `cursed`/`boss` have positive `aggro_range`, `move_speed`, `chase_range`
- [ ] `aggro_range` ≤ 8
- [ ] Spawn region non-inverted and on walkable ground
- [ ] Warps written in pairs; both pad and landing walkable; landing not inside
      another pad, and outside the town ring at a safezone
- [ ] New map? `mapDef` in `cmd/mapgen/maps.go`, spawns, a warp to reach it, and
      `make seed` rerun
- [ ] Levels contiguous from 1, cap row last, `exp > 0` below the cap
- [ ] Exactly four classes, ids 0..3, positive bases, positive `div`
- [ ] New field? Its rule added to `gamedata.Set.validate()`
- [ ] Loaded cleanly (test, boot, or accepted SIGHUP)
