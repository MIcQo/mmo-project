---
name: add-npc
description: Add or change a non-player character — shops, blacksmith, storage, teleporter, quest givers, stable boy and skill teachers — in server/data/protos/npcs.yaml, its spawn row, and the client model table. Use when adding a town NPC, changing what a shop sells, adding a teleport destination, or wiring an NPC to a quest.
---

# Adding an NPC

An NPC is a stationary entity in town. Three files, and it is not finished until
all three agree:

| File | What it decides |
|---|---|
| `server/data/protos/npcs.yaml` | what it is and what clicking it does |
| `server/data/protos/spawns.yaml` | whether it exists in the world at all |
| `client/scripts/EntityView.gd` | what it looks like |

`npcs.yaml` and the spawn row are validated at **load time** by
`gamedata.Set.validate()`. The client table is validated by nothing — see
[The client half](#the-client-half).

NPC vnums live in the `9xxx` block. Currently 9001–9008 and 9012–9020; follow
the neighbours.

## The seven types

`type` is required and checked at boot. An unknown one is refused.

```yaml
- vnum: 9001
  name: Weapon Dealer
  type: shop
  shop_items:
    - {vnum: 102, price: 1000}  # Rusty Dagger
    - {vnum: 104, price: 2000}  # Iron Sword
```

| `type` | Extra fields | What a click does |
|---|---|---|
| `shop` | `shop_items` | opens the buy/sell dialog |
| `blacksmith` | — | opens the refine dialog (`_hud.open_refine()`) |
| `storage` | — | server answers and resends the inventory — **the client shows nothing**, see below |
| `teleporter` | `destinations` | opens the destination list |
| `quest` | — | quest dialog, or a "no tasks right now" line |
| `stable_boy` | — | same as `quest` |
| `skill_teacher` | `teaching_class`, `teaching_sub_job` | **see the trap below** |

Per-type rules `validate()` enforces:

- `shop` — every `shop_items[].vnum` must exist in `items.yaml`, and `price`
  must not be negative. An empty `shop_items` list is allowed and gives an empty
  shop.
- `teleporter` — at least one destination; each needs a positive `target_map`
  and a non-negative `price`. Nothing checks that `target_map` is a map that
  exists or that the landing point is walkable, unlike a warp pad (`/add-content`
  covers warps, which *are* checked against the collision maps).
- `skill_teacher` — `teaching_class` and `teaching_sub_job` must both be
  positive.
- `blacksmith`, `storage`, `quest`, `stable_boy` — no extra fields.

```yaml
- vnum: 9012
  name: Teleporter
  type: teleporter
  destinations:
    - {name: Highlands, target_map: 2, target_x: 80.0, target_y: 64.0, min_level: 3, price: 1000}
    - {name: Village,   target_map: 1, target_x: 128.0, target_y: 128.0, min_level: 0, price: 1000}
```

## `teaching_class` is 1-based

Everywhere else in the tree a class id is `0..3` (`appearance / 2`). Here it is
not: `zone_combat.go` compares `npcProto.TeachingClass == playerClass+1`, so a
teacher for class 0 is written `teaching_class: 1`.

`teaching_sub_job` is the skill tree, `1` or `2`, matching `tree_id` in
`skills.yaml`. The eight teachers 9013–9020 are the four classes × two trees, in
order.

A teacher is enforced by **proximity, not by clicking**: learning a skill checks
that a teacher for that class and tree is within 10 m, but only if any
`skill_teacher` exists in the zone at all. Delete every teacher and skill
learning stops being gated rather than becoming impossible.

## The trap: clicking a `skill_teacher` opens an empty shop

Seven YAML types map onto a **four-value wire enum**
(`NpcTypeShop`/`Blacksmith`/`Storage`/`Teleporter`). In `onNpcInteract`:

- `quest` and `stable_boy` never reach the mapping — `checkQuestNpcInteraction`
  intercepts them and always answers, with a quest dialog or a "no tasks" line.
- `skill_teacher` is **not** intercepted, and has no `case` in the mapping. It
  falls through to the `dialogType` default, which is `NpcTypeShop`, so clicking
  one opens a shop dialog with no items in it.

A new YAML `type` added without a `case` in `onNpcInteract` does exactly the
same thing. `validate()` will accept the new type happily once you add it to the
switch there; the client will show an empty shop. If a new type needs its own
dialog, it needs all four of: the `case` in `validate()`, the `case` in
`onNpcInteract`, an `NpcType*` value in the schema (`/add-packet`), and an arm
in `World.gd`'s dialog handler.

**`storage` is missing that last one today.** `_on_npc_dialog` in `World.gd`
has arms for `NPC_TYPE_SHOP`, `NPC_TYPE_BLACKSMITH` and `NPC_TYPE_TELEPORTER`
only. The server answers a storage click correctly and resends the inventory,
and the client silently drops the dialog — so NPC 9005 looks broken from the
outside while both halves believe they did their job. Adding a storage UI is a
client change, not a content one; adding more `type: storage` NPCs will not
make it appear.

## Quests reference NPCs by vnum

`quests.yaml` points at NPCs from both ends:

```yaml
- id: 1
  start_npc: 9006
  end_npc: 9006
```

`validateQuests` refuses a quest whose `start_npc` or `end_npc` is not in
`npcs.yaml`, so **renumbering or deleting an NPC breaks every quest that names
it** — at boot, which is the good case. A `quest`-type NPC with no quest
pointing at it is legal and just says it has no tasks.

Quest dialog beats every other interaction: `checkQuestNpcInteraction` runs
first for *all* types, so a shop NPC that is also a quest giver shows the quest
and never opens its shop while one is pending.

## Spawns

An NPC with no spawn row does not exist in the world. NPCs share `spawns.yaml`
with mobs — the field is called `mob_vnum` either way.

```yaml
- map_id: 1
  mob_vnum: 9012
  count: 1
  respawn_sec: 1
  region: {min_x: 126, min_y: 126, max_x: 126, max_y: 126}
```

- `count` **must be 1** for an NPC; boot refuses anything else.
- Use a **fixed point** — `min == max` on both axes. An NPC that moved every
  restart would send players hunting for the shop.
- Interaction range is 10 m (`world.NpcInteractionRange`). Place NPCs far enough
  apart that clicking one cannot be confused for the other, and inside the town
  safezone where nothing can attack the player standing at the counter.
- Put a teleporter on **both** maps it connects, or players can leave and not
  come back.

## The client half

`client/scripts/EntityView.gd` maps an NPC's vnum to its model:

```gdscript
const NPC_MODELS := { 9001: "res://assets/models/characters/Rogue.glb", ... }
```

**Nothing validates this.** `tools/check_assets.py` checks animation names
against models; it does not check that every NPC vnum has one. An NPC with no
entry silently renders as `NPC_FALLBACK_MODEL` (`Barbarian.glb`), so a town of
new NPCs becomes a town of identical barbarians with no error anywhere.

NPCs reuse the player and KayKit character models. There is no NPC scale table —
`MOB_SCALES` is mobs only.

## Applying and verifying

```bash
cd server && go test ./internal/gamedata/...
```

A running server reloads content on **SIGHUP**. A parse or validation error
leaves the running set completely untouched, so check the log rather than
assuming the reload was accepted.

```bash
kill -HUP $(pgrep -f bin/gameserver)
```

Ask before signalling a server the user is actually playing on.

```bash
make test
```

`server/test/economy_test.go` locates the weapon dealer and blacksmith by vnum
and `lifecycle_test.go` locates teleporter 9012, so renumbering those three
breaks tests that will tell you exactly what happened.

## Checklist

- [ ] `vnum` unique and positive, in the `9xxx` block
- [ ] `type` is one of the seven known values
- [ ] `shop` — every `shop_items[].vnum` exists in `items.yaml`, prices ≥ 0
- [ ] `teleporter` — at least one destination, `target_map` positive, and the
      destination map is one that actually exists
- [ ] `skill_teacher` — `teaching_class` is **1-based**, `teaching_sub_job` is
      1 or 2
- [ ] New type? `case` in `validate()`, `case` in `onNpcInteract`, wire enum
      value, and a `World.gd` arm — or it silently opens an empty shop
- [ ] Spawn row exists, `count: 1`, fixed point, inside the safezone
- [ ] Teleporters placed on both ends
- [ ] `NPC_MODELS` entry added in `EntityView.gd`
- [ ] Quests referencing this vnum still resolve
- [ ] Loaded cleanly (test, boot, or accepted SIGHUP)
