---
name: add-mob
description: Add or change a monster, a metin stone, a drop table, or where they spawn — server/data/protos/mobs.yaml, drops.yaml and the mob rows of spawns.yaml, plus the client model and scale tables. Use when adding a mob, retuning a monster's HP or damage, making one aggressive, building a stone's summon waves, writing loot, or placing a spawn region.
---

# Adding a mob

A mob is three files, and it is not finished until all three agree:

| File | What it decides |
|---|---|
| `server/data/protos/mobs.yaml` | what it is — stats, rank, loot reference |
| `server/data/protos/spawns.yaml` | whether it exists in the world at all |
| `client/scripts/EntityView.gd` | what it looks like |

Everything in the first two is validated at **load time** by
`gamedata.Set.validate()`. A dangling reference fails at boot, not at the moment
something dies. When you add a field, add its rule to `validate()` in the same
change rather than checking at the point of use. The third file is validated by
nothing at all — see [The client half](#the-client-half).

## Mobs

```yaml
- vnum: 101
  name: Wild Dog
  level: 1
  type: Animal
  max_hp: 35
  attack_min: 15
  attack_max: 25
  defense: 1
  move_speed: 3.5
  attack_range: 1.5
  attack_speed_ms: 1200
  aggro_range: 0.0
  chase_range: 12.0
  respawn_sec: 15
  exp: 15
  weapon_type: unarmed
  drop_table: wild_dog
  yang_min: 5
  yang_max: 20
```

Refused at boot unless:

- `vnum` unique and positive; `level` positive.
- `type` is one of `Animal`, `Devil`, `Half-Human`, `Mystic`, `Orc`, `Undead`,
  `Desert`, `Insect`, `Zodiac`, `Metin Stone` (`gamedata.KnownMobTypes`, the
  canonical Metin2 monster families). There is no default — an omitted `type`
  fails.
- `max_hp` positive, `exp` not negative.
- `yang_min >= 0` and `yang_max >= yang_min`. This is the coin drop, separate
  from `drop_table`.
- `weapon_type` is one of `unarmed`, `sword_1h`, `dagger`, `axe_2h`, `staff`,
  `crossbow`, `bow`, or empty (`gamedata.KnownWeaponTypes`). It selects the
  client's attack animation, so a typo would otherwise render every swing as a
  punch. Adding a new one means touching three places: the `WeaponType`
  constants in `server/internal/world/weapon.go`, that mirror map, and
  `ANIMATIONS` in `client/scripts/EntityView.gd`.
- `drop_table` may be empty, but if set it must exist in `drops.yaml`.

### Vnum blocks

Follow the neighbours; do not start a new range.

- `1xx`–`4xx` — the field mobs, on their authentic Metin2 vnums (101 Wild Dog,
  171 Hungry Stray Dog, 301, 401 …). New field content goes here, beside the
  mobs it belongs with.
- `1xxx` — the original hand-written skeletons, still used by the acceptance
  test and the highlands.
- `2xxx` — metin stones only, so a stone is distinguishable from a walker at a
  glance.

### `respawn_sec` on a mob is dead data

Nothing reads `Mob.RespawnSec`. Respawn timing comes from the **spawn row**
(`Spawn.RespawnSec`, in `claimRespawnSlot`), which falls back to 15 seconds when
it is zero or absent. The field is still in the struct and still parsed, so
setting it looks like it works. Set the value on the spawn row.

### Scale

A level-1 player has ~800 HP, ~9 HP/s regeneration, unarmed attack 7 and
defence 3–4; a starter weapon adds 3–15. Tune `attack_min`/`max` and `max_hp`
against that, not against the old 100-HP MVP numbers. Mob HP is tuned so an
unarmed player needs a handful of swings and an armed one about half.

The Training Dummy's `exp` is pinned by
`world.TestDummyExpReachesLevelTwoInThreeKills` — three kills must leave level
1, because the acceptance test levels up on it.

## Rank decides who starts fights

`rank` is `normal` (the default when omitted), `cursed`, `boss` or `metin`.

**Every rank retaliates when hit.** Rank decides *proximity* aggro only, so
`aggro_range` on a normal mob is unused rather than wrong.

- `cursed` and `boss` aggro on sight. Both need `aggro_range`, `move_speed` and
  `chase_range` **all positive** — a mob declared aggressive that cannot see,
  reach or chase would be nominally dangerous forever and never move, so boot
  refuses it.
- `aggro_range` must be **≤ 8** (`gamedata.MaxAggroRange`). Proximity aggro
  scans the 3×3 area-of-interest neighbourhood, which is only guaranteed to
  contain entities within `world.GuaranteedVisionRadius`. A larger range would
  aggro or not depending on where in its cell the mob happened to stand.
  `world.TestMirroredConstantsAgree` pins the two constants together.

## Metin stones

A stone is a mob row with `rank: metin` and a wave schedule. Its HP, defence,
`exp`, `yang_*` and `drop_table` mean exactly what a mob's do; only its
behaviour differs.

```yaml
- vnum: 2001
  name: Metin of Sorrow
  level: 10
  type: Metin Stone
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

- `move_speed`, `aggro_range` and `chase_range` must all be **zero**. A stone
  never moves, never hunts and never retaliates; it answers a hit with a wave.
  Boot refuses non-zero rather than ignoring it, so nobody believes a stone
  chases.
- `waves` is required on a metin, and **only** a metin may carry one. A schedule
  on any other rank is refused — it would be a content author expecting
  behaviour that will never happen.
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

Summons **despawn when the stone breaks**, and a summon holds no spawn slot, so
nothing brings it back. That is what bounds them: a stone never regenerates and
its schedule only descends, so one stone can never put more than the sum of its
counts on the field.

Place a stone with a **fixed point** — a `min == max` region in `spawns.yaml` —
because a stone is a landmark and one that moved every restart would not be one.
Leave `SummonRingRadius` (3) of walkable, non-safezone ground around it, and keep
it clear of any `cursed` or `boss` field: a player fighting a stone inside
someone else's aggro range is fighting two things at once.

## Drop tables

```yaml
- id: skeleton_captain
  entries:
    - {vnum: 101, chance: 35, min: 1, max: 2}
    - {vnum: 108, chance: 5, min: 1, max: 1}
```

- `id` unique. Existing tables are named after the mob that uses them.
- Every `vnum` must exist in `items.yaml` (see `/add-content` for items).
- `chance` is a percentage, 0–100. Each entry rolls **independently**, so one
  kill can yield several stacks.
- `min >= 1` and `max >= min`.

Coins are not a drop entry — they are `yang_min`/`yang_max` on the mob.

## Spawns

A mob with no spawn row does not exist in the world.

```yaml
- map_id: 1
  mob_vnum: 101
  count: 8
  respawn_sec: 30
  region: {min_x: 100, min_y: 100, max_x: 160, max_y: 160}
```

- `mob_vnum` must resolve to a mob **or an NPC** — the two share this file. For
  NPC rows see `/add-npc`.
- `count` positive; the region must not be inverted (`max >= min` on both axes).
- `respawn_sec` is the one that actually runs; ≤ 0 means 15 seconds.
- Regions must sit on walkable ground and **clear of a safezone** — combat is
  refused inside one, so a mob standing there is unkillable.
  `server/data/maps/mapNN.grid` is generated by `make seed`, and its landmarks
  are named constants in `server/cmd/mapgen` because the acceptance test walks
  into them. Do not place a region over one without checking `make e2e`.
- Mob instances are never persisted. They are recreated from this file on every
  boot, which is why a restart repopulates the world.

## The client half

`client/scripts/EntityView.gd` maps a mob's vnum to its model and body scale:

```gdscript
const MOB_MODELS := { 101: "res://assets/models/mobs/Skeleton_Minion.glb", ... }
const MOB_SCALES := { 101: 0.8, ... }
```

**Nothing validates these.** `tools/check_assets.py` checks that every animation
name the client asks for exists in every model; it does not check that every mob
vnum has a model. A mob with no entry silently renders as `MOB_FALLBACK_MODEL`
(`Skeleton_Minion.glb`) at `MOB_DEFAULT_SCALE`, which looks like a placeholder
that someone meant to fill in — because it is.

Scale is how a player tells an aggressive mob apart before walking into its
aggro range. The boss shares the warrior model with the cursed skeletons and is
told apart by size alone, so give anything `cursed` or `boss` a distinct scale.

## Applying and verifying

Validate by loading — the cheapest check:

```bash
cd server && go test ./internal/gamedata/...
```

A running server reloads content on **SIGHUP**, with no restart and no locking.
A parse or validation error leaves the running set completely untouched; the
swap only happens if every file was valid, so check the log rather than assuming
the reload was accepted.

```bash
kill -HUP $(pgrep -f bin/gameserver)
```

Ask before signalling a server the user is actually playing on.

```bash
make test
```

Add `make e2e` if you changed the mob, drop table or spawn the acceptance test
depends on for its kill → drop → loot → restart sequence.

## Checklist

- [ ] `vnum` unique, in the right block; `level` and `type` set
- [ ] `type` is a known family; `weapon_type` is a known name
- [ ] `max_hp > 0`, `exp >= 0`, `yang_max >= yang_min >= 0`
- [ ] `drop_table` resolves; every drop entry `vnum` exists in `items.yaml`
- [ ] `cursed`/`boss` have positive `aggro_range`, `move_speed`, `chase_range`
- [ ] `aggro_range` ≤ 8
- [ ] `metin` has zero move/aggro/chase, a descending wave schedule, and summons
      that can chase
- [ ] Spawn row exists; region non-inverted, walkable, clear of a safezone
- [ ] `respawn_sec` set on the **spawn**, not the mob
- [ ] `MOB_MODELS` and `MOB_SCALES` entries added in `EntityView.gd`
- [ ] New field? Its rule added to `gamedata.Set.validate()`
- [ ] Loaded cleanly (test, boot, or accepted SIGHUP)
