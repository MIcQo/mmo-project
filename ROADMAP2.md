# Roadmap 2.0 — getting closer to Metin2

`ROADMAP.md` is the plan that got this build from a spine to a playable loop. It
was written mostly from recall, and it says so: §2 is dense with `[verify]`
markers and §6 is an explicit list of numbers nobody had checked.

This document is the audit that resolves them. It compares what the repo
**actually contains today** against the Gameforge wiki, and turns the difference
into work.

It does not restate `ROADMAP.md`. Its §1.1 load-bearing table and §5 invariants
still hold and are still binding — everything below lands *inside* that
architecture. Where this document contradicts `ROADMAP.md`, this one is newer
and cites a source.

---

## 0. How to read this

### 0.1 Three buckets, and why they are different claims

| Bucket | Means | Costs |
|---|---|---|
| **Missing** | Metin2 has it, we have nothing | New work, sized normally |
| **Wrong** | We have it, and it disagrees with the source | A fix, plus everything downstream that copied the mistake |
| **Different** | We have it, it works, and it is deliberately or accidentally not Metin2's shape | A decision — keep the divergence or converge |

Every entry cites **both sides**: ours as `file:line`, theirs as a wiki page.
An entry with only one side is an opinion and does not belong here.

### 0.2 D2 is resolved: the reference version is Gameforge current

`ROADMAP.md`'s "Decisions needed" left the target version open, which is why
its `[verify]` markers had nothing to resolve against. The task named the wiki,
and `en-wiki.metin2.gameforge.com` documents the **current Gameforge client**.

**Decision: that is the reference version.** Every number in this document is
Gameforge-current unless marked otherwise. Where the current version is clearly
past what this project should build now (Champion levels, Yohara, Sung Ma,
Animaspheres, Monster Cards, Auto-Hunt), it is recorded as **out of scope** with
a reason, not silently dropped — because a future reader will otherwise
re-discover it and wonder why it is absent.

D1 (art direction) and D3 (quest scripting) stay open. Nothing in this audit
moves them.

### 0.3 Acceptance criteria are mandatory

`ROADMAP.md` invariant 9 makes an e2e assertion the definition of done, and
every landed phase carries one. Every phase in §3 below does too. A phase
without one is not planned, it is only described.

---

## 1. Where the project actually stands

`ROADMAP.md` is stale about its own progress. Read from the repo rather than
from its done-markers:

| Phase | `ROADMAP.md` says | Repo says |
|---|---|---|
| 0 Hardening | done | done — `net/tls.go`, `game/ratelimit.go`, `internal/metrics` |
| 1 Progression | done | done — `world/stats.go`, `levels.yaml`, `classes.yaml`, migration `0004` |
| 2 Metin stones | done | done — `RankMetin`, `KindMetin`, wave schedules on 3 stones |
| 3 Client feel | done | done — heightmap terrain, `HUD.tscn`, `layout_spec.gd` |
| **4 Economy** | **unstarted** | **largely landed** — migration `0006`, `world/zone_economy.go`, `npcs.yaml`, 6 new packets, 4 new windows. Last commit is `e688295 add economy logic` |
| **5 Skills** | unstarted | **in flight, uncommitted, and moving** — branch `phase5-skills`. `skills.yaml` (39 skills, 8 trees), `gamedata` skill loading and validation, three c2s packets (`SelectJob`, `AllocSkillPoint`, `SkillUse`), `db/skills.go`, migration `0007`. It advanced *during* this audit; §2.3 below is written against the state at the time of writing and says where it moved |
| 6 Lifecycle | half done | half done — `world/Registry`, `warps.yaml`, map02; no channels, no instances |
| 7–10 | unstarted | unstarted |

### 1.1 Phase 4, slice by slice — what actually landed

| Slice | State | Evidence |
|---|---|---|
| **4a Yang** | landed | `characters.gold` (`0006`), `GoldUpdate` packet `0x0219`, `yang_min/max` on every mob |
| **4b Equipment slots** | landed | `item_instances."window"` discriminator + `item_instances_owner_window_slot_uniq` over `(owner_char_id, window, slot)`; `WindowType` enum; 10 `equip_slot` values in `items.yaml` |
| **4c Inventory grid** | **partial** | `items.yaml` carries `height` only — no `width`. The grid is 1×N, not N×M. `layout_spec.gd:26-28` fixes 5 columns × 9 rows × 4 pages |
| **4d Item instance state** | schema only | `0006` adds `refine_level`, `socket0..2`, `attr_type0..4`/`attr_value0..4`. Nothing rolls affixes at drop time; nothing reads sockets |
| **4e NPCs and shops** | landed, thin | `npcs.yaml` (5 NPCs), `KindNPC = 5`, `NpcInteract`/`ShopBuy`/`ShopSell`/`NpcDialog`. **No storage keeper implementation** — vnum 9005 exists, `WindowType.storage` exists, no safebox packet |
| **4f Refinement** | landed | `onRefineItem`/`onRefineCommitted` in `zone_economy.go:593-750`, `RefineItem`/`RefineResult` packets, `RefineDialog.tscn` |

So the honest statement is: **Phase 4 is ~80% done, Phase 5 is started, and
`ROADMAP.md` never got updated.** The gap register below assumes that baseline.

---

## 2. The gap register

Grouped by system. Every row is Missing, Wrong or Different.

### 2.1 Classes and characters

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| C1 | **Wrong** | **Class 1 is named "Assassin". Metin2's is "Ninja".** | `classes.yaml:43`, `world/stats.go:14` (`ClassAssassin`), `CharSelect.gd:13`, `EntityView.gd:59-60` (`Assassin_M.glb` / `Assassin_F.glb`) | [The different classes](https://en-wiki.metin2.gameforge.com/index.php/The_different_classes) — Warrior, **Ninja**, Sura, Shaman, Lycan |
| C2 | **Wrong** (was Missing) | **Skill trees exist but are unnamed.** `skills.yaml` splits every class into `tree_id: 1` and `tree_id: 2` and names them only in comments — and three of the four comment pairs are wrong: "Blade Assassin / Archery Assassin", "Weapon Sura / Magic Sura", "Dragon Shaman / **Lightning Shaman**". A tree is a proper noun a player sees; a number plus a wrong comment is not it. | `skills.yaml:4,13,87,151,226,305,378,456,530`; `classes.yaml` has no tree field | Warrior → **Body** / **Mental**. Ninja → **Blade-Fight Force** / **Archery Force**. Sura → **Weaponry** / **Black Magic**. Shaman → **Dragon Force** / **Healing Force** |
| C2b | **Wrong** | **The Shaman's second tree is Healing Force, not "Lightning".** The five skills in it — Lightning Throw, Lightning Claw, Lightning Strike, Cure, Swiftness — are correctly the **Healing Force** roster; the wiki is explicit that Healing Force is the tree that holds the lightning abilities and takes its name from Cure. Only the label is wrong, which makes it the easiest correction here and the one most likely to be missed. | `skills.yaml:530` | [Shaman/skills](https://en-wiki.metin2.gameforge.com/index.php/Shaman/skills) |
| C3 | **Wrong** | `ROADMAP.md:93` guesses Shaman's trees as "dragon power / healing" and marks them `[verify]`. They are **Dragon** and **Healing**; the Sura tree is **Black Magic Sura**. | `ROADMAP.md:93` | same page |
| C4 | **Missing** | **Lycan**, a fifth class, male-only, single **Instinct** tree, claw weapons. | nothing | same page |
| C5 | **Wrong** | `ROADMAP.md:93` says "Gender is tied to class in the original `[verify]`". It is not — all four core classes are both genders. Only **Lycan** is gender-locked (male). Our 8-model class-major appearance table is correct by accident. | `ROADMAP.md:93` | same page |
| C6 | **Missing** | **Empires / kingdoms.** No `characters.empire` column in any of the seven migrations, no reference anywhere in `server/`, `client/` or `schema/`. | `grep -r empire` → 0 hits | [Worldmap](https://en-wiki.metin2.gameforge.com/index.php/Worldmap) — **Chunjo**, **Jinno**, **Shinsoo**; each has its own language, so cross-empire players cannot read each other |
| C7 | **Different** | **`job` is now a 1..8 class×tree encoding.** `SkillsForJob` derives `classID = (job-1)/2` and `treeID = ((job-1)%2)+1`. In Metin2 "job" **is** the class, so a column named `job` that holds neither a class nor a tree but their product will mislead every future reader — and it duplicates the `appearance / 2` class derivation that `world.ClassOf` is documented as the sole owner of. Two independent encodings of "which class" is the drift `ClassOf` exists to prevent. | `gamedata.go` `SkillsForJob`, `0007_skills_phase5.sql:4`, `world/stats.go:22` | terminology on the classes page |

> **C7 is live, uncommitted work on `phase5-skills`. Do not fix it here.** It is
> recorded so the naming is a decision rather than a default.

### 2.2 Progression

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| P1 | **Wrong** | **Level cap is 99. It is 120.** | `levels.yaml` ends at `{level: 99, exp: 0}` | [Experience](https://en-wiki.metin2.gameforge.com/index.php/Experience) — "maximum level you can reach is 120" |
| P2 | **Wrong** | **Status points are granted 3-at-once on level-up. Metin2 grants them one per EXP *ball*.** Filling ball 1, 2 and 3 each grants a status point; ball 4 levels you and grants a **skill** point. | `classes.yaml:24` `status_points_per_level: 3`; `zone_combat.go` grants on level-up | Experience page |
| P3 | **Different** | Our four EXP pearls are **cosmetic quarters of a bar**. In Metin2 they are the *mechanism* for P2 — a pearl filling is an event. | `ExpPearls.gd:1-8` ("Not a bar… Each pearl is a quarter of the level") | Experience page |
| P4 | **Confirmed** | 3 status points per level total, and 1 skill point per level, are **right** — they arrive by a different route. Keep the totals, change the timing. | `classes.yaml:24`, `0007` `skill_points` | Experience page |
| P5 | **Missing** | **EXP scaling by level difference.** A same-level kill is 100%; 15+ levels above you is 130%; 7 below is 85%; 10 below is 50%; 15+ below is 1%. A single award is hard-capped at 20% of the level's requirement. | `awardExp(killer, proto.Exp)` is flat | Experience page |
| P6 | **Missing** | **Mobs have no `level` field at all**, so P5 is not expressible. | `mobs.yaml` — `grep 'level:'` → 0 hits | [Monster](https://en-wiki.metin2.gameforge.com/index.php/Monster) — every monster has a level; 16+ levels above a monster yields no EXP and no drops |
| P7 | **Missing** | **Death costs EXP.** 3% of the next level's requirement, capped at 800,000. Items (Goddess Tear, Medal of the Dragon) reduce or prevent it. | `onRespawnReq` costs nothing | Experience page |
| P8 | **Out of scope** | Champion levels past 120, Yohara continent, Sung Ma's will points, 9th skills. Correctly absent — this is endgame content layered on a game that must exist first. | — | Experience page |

### 2.3 Skills

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| S1 | **Landing now** | **The skill system arrived mid-audit.** `skills.yaml` ships **39 skills across 8 trees** with SP cost, cooldown, range, radius, damage coefficients and stat scaling; `gamedata` loads and validates them; `SelectJob` (`0x0112`), `AllocSkillPoint` (`0x0113`) and `SkillUse` (`0x0114`) are on the wire. What is **still missing** is the zone-side half: cooldown tracking per entity, SP consumption, the AoE target query, and the s2c side (`SkillEffect`, `CooldownSet`, `SkillList`). | `skills.yaml`, `gamedata.go`, `schema/packets.yaml` | [Category:Skills](https://en-wiki.metin2.gameforge.com/index.php/Category:Skills) |
| S2 | **Missing** | **Mastery ranks and their real shape.** Skill level runs **0–19**, then **M1–M10**, then **G1**, then **P** (Perfect). Advancing M1→G1 needs **55 successfully read skill books** for that skill; each read costs **20,000 EXP**. There are **54 learnable skills**. | `0007` allows `level 0..40`, `mastery 0..3` | [Skill Book](https://en-wiki.metin2.gameforge.com/index.php/Skill_Book), [User Interface](https://en-wiki.metin2.gameforge.com/index.php/User_Interface) |
| S3 | **Missing** | **Six skills per tree**, plus a 7th (**Ward**), an 8th (**Boost**), and a 9th at Champion level. Advancing past certain ranks consumes **Soul Stone** and **Talent Potion**. | — | User Interface, skill tab |
| S4 | **Mostly right** | **The 39 shipped skill names check out against the wiki** — see §5.2 for the full comparison. Every Ninja skill (10/10) and every Warrior Body skill (5/5) is a real Metin2 name. Two are not: **"Tiger Blast"** (Warrior Mental) and **"Dragon's Blessing"** (the wiki's Dragon Force skill is just **"Blessing"**). Wrong for a good reason — nobody had checked. | `skills.yaml` | [Warrior/skills](https://en-wiki.metin2.gameforge.com/index.php/Warrior/skills), [Ninja/skills](https://en-wiki.metin2.gameforge.com/index.php/Ninja/skills), [Shaman/skills](https://en-wiki.metin2.gameforge.com/index.php/Shaman/skills) |
| S4b | **Missing** | **Five skills per tree; Metin2 has six, plus Ward (7th) and Boost (8th).** The Boost skills are named after the skill they boost — Sword Spin Boost, Ambush Boost, Fire Arrow Boost, Shooting Dragon Boost, Summon Lightning Boost — so the 8th slot is not free-form content. | `skills.yaml` — 5 per tree | the three `/skills` pages |
| S5 | **Missing** | **General skills** outside the class trees: Leadership, Inspiration, Charisma, Combo Mastery, horse skills, language skills. | — | [General Skills](https://en-wiki.metin2.gameforge.com/index.php/General_Skills) |
| S6 | **Resolved** | **The radius ceiling is enforced.** `gamedata` gained `MaxSkillRadius` beside `MaxAggroRange = 8` and rejects a skill whose radius exceeds it — or is negative — at boot, which is exactly where `ROADMAP.md` §5 invariant 3 asked for it. The largest shipped radius is 4.0. This is the risk `ROADMAP.md:388-396` named, closed correctly. | `gamedata.go`, `skills.yaml:7` | — |

### 2.4 Items, refinement and the economy

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| I1 | **Confirmed** | **Currency names are `Gaya, Won, Yang`** — the client already has this right; `ROADMAP.md:100` guesses "Won/Jun/Dan" and is wrong. | `InventoryWindow.gd:15` correct, `ROADMAP.md:100` wrong | User Interface, "Shows Yang, Won and Gaya amounts" |
| I2 | **Corroborated, not refuted** | **Destroy-on-failure survives.** `ROADMAP.md:99` marks it *Verified* and this audit did not overturn it. The Upgrade Items page describes each item as "**not destroyed** when upgrade fails, but the grade is decreased by 1" (Blessing Scroll, Dragon Scroll, Blacksmith Handbook) or "not destroyed **or downgraded**" (Magic Stone, Ritual Stone, Seal of the Gods). That phrasing only means anything against a plain path where the item **is** destroyed — the whole page is a ladder of items you buy to escape it. **Caveat:** no page surveyed states the plain no-item outcome outright, and Item Refinement's "chance of successful refinement is always 100%" for the Blacksmith sits on a page whose material tables are for **crafting**, not upgrading. Needs one more source before anyone tunes against it; it is **not** a reason to soften the mechanic. | `zone_economy.go:593` `onRefineItem`, `ROADMAP.md:99` | [Item Refinement](https://en-wiki.metin2.gameforge.com/index.php/Item_Refinement), [Upgrade Items](https://en-wiki.metin2.gameforge.com/index.php/Upgrade_Items) |
| I3 | **Missing** | **The upgrade-item ladder.** Blessing Scroll (base rate, −1 grade on fail), Scroll of War (100%, +4 ceiling), Dragon Scroll (higher, −1 on fail), Blacksmith Handbook (static higher, −1 on fail), Magic Stone (base rate, no loss), Ritual Stone (higher, no loss, level 80+ only), Seal of the Gods (highest, no loss). We ship one `Blessing Scroll` (vnum 70001) and a boolean `use_scroll`. | `items.yaml:183`, `RefineItem.use_scroll` | Upgrade Items |
| I4 | **Still open** | **Per-grade success percentages are not published on the wiki.** `ROADMAP.md` §6 lists them as a number to verify; they remain unverified from this source. Tune them as our own numbers and say so. | — | Item Refinement gives only relative ordering |
| I5 | **Missing** | **Sockets.** `socket0..2` columns exist and nothing writes them. Spirit Stones drop from Metin of Black and above. | `0006` | [Metin:List](https://en-wiki.metin2.gameforge.com/index.php/Metin:List) |
| I6 | **Missing** | **The bonus/affix system.** `attr_type0..4` exist and nothing rolls them. Metin2 splits bonuses into **1/5** and **6/7** groups, with distinct enhancement paths. Types include attack value, magical attack value, skill damage %, average damage %, casting speed, attack speed, HP/SP regen, critical, piercing, block, dodge, movement speed, damage reflection, and per-weapon-type defence. | `0006` | [Bonuses](https://en-wiki.metin2.gameforge.com/index.php/Bonuses) |
| I7 | **Missing** | **"Strong against" monster categories**, which is the reason mobs need a *type*: Animals, Devils, Half-Humans, Mystics, Orcs, Undead, Desert Monsters, Insects, Zodiac Monsters, **Metin Stones**. 1–20%. Our mobs have a `rank` but no type. | `mobs.yaml` | Bonuses |
| I8 | **Missing** | **Elements.** Weapons at **+7 or higher** can carry an element (Fire, Ice, Lightning, Wind, Earth, Darkness), upgradeable to **+3**. Resistances (Fire, Lightning, Wind, Magic) are 2–15%. | — | Bonuses |
| I9 | **Different** | **Items are 1×N, not N×M.** `items.yaml` has `height` and no `width`, so `ROADMAP.md` §4c's "1×1, 1×2 or 1×3" is satisfied but the anchor-cell overlap problem it worried about was never faced. A 2-wide item would break the grid today. | `items.yaml` | Inventory is a genuine 2D grid |
| I10 | **Missing** | **Item level requirements.** Nothing in `items.yaml` gates equipment by character level. | `items.yaml` | Ritual Stone is "items level 80+"; equipment tiers are level-gated throughout |
| I11 | **Missing** | Epic items past +9. `ROADMAP.md:99` names them; nothing models them. | — | Item Refinement — "it is called an *epic item*" |

### 2.5 Metin stones

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| M1 | **Wrong — and now verifiable** | **The wave schedule.** `ROADMAP.md` §6 shipped 80/55/30/10 with counts 2/3/3/4 as an explicit guess. The real schedule is **10 spawns**: the first **two** are one group each, the next **four** are two groups each, the last **four** are up to three groups. | `mobs.yaml:198-201` (Metin of Sorrow) | [Metin:List](https://en-wiki.metin2.gameforge.com/index.php/Metin:List) |
| M2 | **Confirmed** | "Metins don't move. Metins don't attack." Our `RankMetin` — never moves, never hunts, never retaliates, answers a hit with a wave — is exactly right, and the empty `case KindMetin:` that keeps it out of regen is right too. | `mobs.yaml:9-13`, `zone_combat.go` | Metin:List |
| M3 | **Missing** | **Drop rates depend on level proximity** — best drops when the stone is within **9 levels** of you. Needs P6 (mob levels). | flat drop table | Metin:List |
| M4 | **Different** | Our stones are **Metin of Sorrow** (correct name, level 5 on the wiki, found on Joan/Pyungmoo/Yongan), **Metin of Stone** (not a wiki name) and **Cracked Metin** (a test fixture). Sorrow's real drop is a **Skill Book**. | `mobs.yaml:177,294,216` | Metin:List |
| M5 | **Missing** | The stone ladder as content: Combat (10), Battle (15), Greed (20), Black (25, first Spirit Stones), Darkness (30), Jealousy (35), Soul (40, first Soul Stones), Shadow (45), Toughness (50), Devil (55), Fall (60), Death (65), Murder (70) and up to 130. | 3 stones | Metin:List |
| M6 | **Confirmed** | Our summon rule — summons despawn when the stone breaks — bounds the live population and has no wiki contradiction. Keep it. | `ROADMAP.md:228-232` | — |

### 2.6 Combat

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| K1 | **Missing** | **Critical hits, piercing hits, block, dodge.** All four are first-class bonus types and none exists. | `applyDamage` is min/max minus defence | Bonuses |
| K2 | **Missing** | **Damage reflection, bleeding, poison, and stun**, all bonus-driven. | — | Bonuses |
| K3 | **Missing** | **Attack speed and casting speed as stats.** `world/stats.go` computes HP, SP, attack and defence only; attack speed is a constant. | `stats.go` — no attack/move speed derivation | Bonuses; `ROADMAP.md:196` admits this |
| K4 | **Missing** | **Ranged combat.** `Attack.target_id` is on the wire and deliberately ignored by melee. Ninja Archery and Sura Black Magic both need it. | `game.go` `CmdAttack{TargetID}` | classes page |
| K5 | **Missing** | **Combo attacks** (Combo Mastery). | — | [Combo Mastery](https://en-wiki.metin2.gameforge.com/index.php/Combo_Mastery) |
| K6 | **Missing** | **Stamina is drawn but does nothing.** The HUD has an ST bar; Metin2 spends stamina on movement (running). | `Hud.gd:94` | User Interface — "Stamina (ST) for movement" |

### 2.7 World

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| W1 | **Missing** | **Empire-locked starting maps.** Chunjo → **Joan** (Map1), **Bokjung** (Map2). Jinno → **Pyungmoo** (Map1), **Bakra** (Map2). Shinsoo → **Yongan** (Map1), **Yayang** (Map2). We have `map01` (starter field) and `map02` (highlands), neither named nor owned. | `cmd/mapgen/maps.go`, `warps.yaml` | Worldmap |
| W2 | **Missing** | **Shared neutral maps**: Mount Sohan, Yongbi Desert, Valley of Seungryong, Land of Giants, Lungsam, Red Wood, Snakefield, Hwang Temple, Doyyumhwaji, Grotto of Exile. | — | Worldmap |
| W3 | **Missing** | **Dungeons**: Demon Tower, Dragon's Temple, Devil's Catacomb, Spider Dungeon 1–3, Spider Queen's Nest, Ace Caves (Hasun/Jungsun/Sangsun Dong), Meley's Lair. These are `ROADMAP.md`'s missing dynamic-zone half. | — | Worldmap |
| W4 | **Missing** | **Guild lands** — two per empire (Waryong/Songpa, Imha/Daeyami, Jungrang/Miryang). | — | Worldmap |
| W5 | **Missing** | **Channels** — the same map instantiated more than once. Named in `ROADMAP.md` §1.3 as the structural hole; still open. | `world.Registry` is one zone per map id | — |
| W6 | **Missing** | Special maps: **Arena**, **OX-Competition**, **Wedding Map**, **Combat Zone**. | — | Worldmap, [Combat Zone](https://en-wiki.metin2.gameforge.com/index.php/Combat_Zone) |
| W7 | **Different** | Our warps are pads underfoot. Metin2 also has **Teleporter NPCs** and a **World Map** you click. `ROADMAP.md:433` already flags this. | `warps.yaml` | [Teleporter](https://en-wiki.metin2.gameforge.com/index.php/Teleporter) |

### 2.8 Social

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| N1 | **Missing** | **Chat has a full client window and no wire protocol at all.** `ChatLog.gd` ships seven channel tabs with colours; `grep -i chat schema/packets.yaml` → 0 hits. This is the largest chrome-with-no-system gap in the repo. | `ChatLog.gd:21-31`, `layout_spec.gd:34` | User Interface |
| N2 | **Wrong** | Our channel list is `Normal, Group, Guild, Call, Info, Server, Throw`, taken off the reference screenshot. The wiki gives the **prefixes and colours**: white general, **green Call (`!`)**, **blue Group (`#`)**, **yellow Guild (`%`)**, orange system announcements. Our colours are unverified against that. | `ChatLog.gd:21-31` | User Interface |
| N3 | **Missing** | **Party/group.** Up to **8 players**, within **30 levels** of each other, shared EXP within range of the leader. | — | User Interface |
| N4 | **Missing** | **Leadership.** The leader assigns buffs from **Leadership level 5**; higher leadership grants more and larger buffs; members amplify them with **Inspiration**; **5/10/15%** of the buff reflects back to the leader at level 5 / M1 / G1, amplified by **Charisma**. This is the correct answer to `ROADMAP.md` §6's "leader-role bonus table". | — | [Leadership](https://en-wiki.metin2.gameforge.com/index.php/Leadership), [Inspiration](https://en-wiki.metin2.gameforge.com/index.php/Inspiration) |
| N5 | **Missing** | **Guilds.** Created at the **Guardian** NPC for **level 40 + 200,000 Yang**. **40 guild levels**; level 2 unlocks war declaration, level 3 a logo, level 10 guild land. **90 members** maximum. Seven guild skills (max level 7) plus three Balathor skills (max 10), powered by **Dragon Ghost Power**. Six war types: Field Battle, Arena Battle, Capture the Flag, Annihilation, Time Attack, Shield Battle — both guilds level 2+ with 8+ members. Guild land costs **400,000 Yang** (1 billion for Dong Gwang Plain), leased daily at 5–100 million. A player cannot rejoin a guild within **7 days** of leaving one. | — | [Guilds](https://en-wiki.metin2.gameforge.com/index.php/Guilds) |
| N6 | **Missing** | **Player trade / exchange window.** | — | User Interface |
| N7 | **Missing** | **Private shops**, including offline personal premium shops. | — | User Interface, position 33 |
| N8 | **Missing** | **Messenger / Community window** (ALT+M): friends (max **100**), block list (max **50**), guild presence, spouse, group invites from the friend list. | — | User Interface, position 37 |
| N9 | **Missing** | **Marriage/spouse**, and the Wedding Map. | — | User Interface, Worldmap |
| N10 | **Missing** | **Per-empire languages** — players of different empires cannot read each other's chat without linguistics skills. A chat feature, not a content one. | — | Worldmap; [Shinsoo Linguistics](https://en-wiki.metin2.gameforge.com/index.php/Shinsoo_Linguistics) |

### 2.9 PvP

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| V1 | **Missing** | **All of it.** `ROADMAP.md:467` is still exactly right: PvP is prevented in one named place, `targetsInReach` collecting only `KindMob` and `KindMetin`. | `world/zone_combat.go` | — |
| V2 | **Missing** | **Combat Zone** — a daily PvP activity with Battle Points and a weekly ranking. | — | [Combat Zone](https://en-wiki.metin2.gameforge.com/index.php/Combat_Zone) |
| V3 | **Missing** | **Arena** as a map. | — | Worldmap |
| V4 | **Still open** | **PK protection level and flag rules** are not on the pages surveyed. `ROADMAP.md` §6 lists this; it stays unresolved. | — | — |

### 2.10 Long tail

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| L1 | **Missing** | **Horses.** Riding at **level 10** (10-minute ticket or 7-day Appaloosa seal); permanent horse at **level 25** from the **Stable Boy**. Max horse level **40**, in four tiers: Beginner (1–10, kill 20 Savage Archers in 30 min), War Horse (11–20, 100 Scorpion/Snake Archers), Military Horse (21–30, 300 Demon Archers), Mighty War Horse (31–40, champion + 100 gnolls). Horse skills from level 21 via Horse Skill Books; active skills Horseback Slash, Horse Stump, Power Wave, Arrow Storm (Ninja only), max rank **M1** at **20 books each**. | — | [Horse](https://en-wiki.metin2.gameforge.com/index.php/Horse) |
| L2 | **Missing** | **Quests.** Level quests, collection quests, dailies, the biologist chain. Lua in the original — `ROADMAP.md`'s D3 is still open. | — | [List of Quests](https://en-wiki.metin2.gameforge.com/index.php/List_of_Quests) |
| L3 | **Missing** | **Dragon Stone Alchemy** (`O`). | — | User Interface, position 9 |
| L4 | **Missing** | **Pets** (`P`) and pet skill books. | — | User Interface, position 8 |
| L5 | **Missing** | **Costumes** — weapon skins, hair styles, costumes, mount skins, aura outfits, shoulder sashes. | — | User Interface, position 34 |
| L6 | **Missing** | **Belt system**, **Extra Equipment Page** (a second full equipment set toggled I/II), **special item slots** (Experience Ring, Nazar Amulet). | — | User Interface, positions 30/31 |
| L7 | **Missing** | **Emotions** — 19 from a Bag of Emotions (12-hour, max 12 at once) plus free ones on `CTRL+1-9`. Our character window already has an Emotions tab that says "not scheduled". | `CharacterWindow.gd:43` | User Interface, position 21 |
| L8 | **Missing** | **Titles**, **Relics**, **Monster Cards**, **Energy System**, **Animaspheres**, **Auto-Hunt**, **Merc System**, **Group Search**, **Events**, **Item-Shop**. | — | User Interface |
| L9 | **Out of scope, recorded** | The whole of L8 plus champion content is current-Gameforge accretion. Naming it here is what stops it being re-discovered as a gap. | — | — |

---

## 3. Phase plan 2.0

Ordered, as `ROADMAP.md` was, by **noticeable-Metin2-ness per unit of work**.
Phases 11 onward continue that document's numbering so the two do not collide.

Each carries an acceptance criterion in this repo's idiom.

---

### Phase 4′ — Finish the economy (small, and it closes a live phase)

| Item | Work | Gap |
|---|---|---|
| Grid width | Add `width` beside `height` in `items.yaml`, and face the anchor-cell overlap question `ROADMAP.md` §4c raised and the 1×N shape dodged | I9 |
| Affix rolling | Roll `attr_type0..4` inside the transaction that creates the instance, per `ROADMAP.md` §4d | I6 |
| Safebox | The storage keeper (vnum 9005) exists and does nothing. `WindowType.storage` is already on the wire | 4e |
| Item level gates | `min_level` on equipment, checked server-side | I10 |

**Acceptance:** a 2×3 item is refused into a space that only fits 1×3, from a
client that claims it fits; a dropped weapon arrives with a rolled bonus that is
in the database before `GroundItemSpawn` is sent; `kill -9`; the bonus and the
grid layout both survive.

---

### Phase 5′ — Skills, corrected before it lands

The branch is live and moved during this audit. Content, validation and the c2s
wire are in. These are corrections and the remaining half, not a new phase.

| Item | Work | Gap | State |
|---|---|---|---|
| Radius ceiling | `MaxSkillRadius` rejects an over-wide AoE at boot | S6 | **done** |
| Content | 39 skills, cost / cooldown / range / radius / damage / scaling | S1 | **done** |
| c2s wire | `SelectJob`, `AllocSkillPoint`, `SkillUse` | S1 | **done** |
| Zone half | Cooldowns per entity, SP consumption and regen beside `tickRegen`, the AoE target query — and it reaches `applyDamage`, so it inherits §5 invariant 10 and queues on the zone | S1 | to do |
| s2c wire | `SkillEffect`, `CooldownSet`, `SkillList` | S1 | to do |
| **Tree names** | Body / Mental, **Blade-Fight Force** / **Archery Force**, Weaponry / Black Magic, **Dragon Force** / **Healing Force** — as data, not as comments | C2, C2b | to do |
| **Two skill names** | "Tiger Blast" is not a Metin2 skill; "Dragon's Blessing" is **"Blessing"** | S4 | to do |
| **`job` encoding** | 1..8 is class×tree and duplicates `ClassOf`'s `appearance / 2`. Store the tree, derive the class | C7 | to do |
| Rank ladder | `level 0..19`, then M1–M10, then G1, then P — not `0..40` with `mastery 0..3` | S2 | to do |
| 6 + Ward + Boost | Six per tree, plus a 7th and an 8th named after what it boosts | S3, S4b | to do |
| Books | 55 reads M1→G1, 20,000 EXP per read | S2 | to do |
| Ranged | `Attack.target_id` finally used — Archery Force needs it | K4 | to do |

**Acceptance:** a skill with `radius: 9` fails content validation at boot and
leaves the running set untouched; a cast lands damage on every mob inside the
radius and none outside; the cooldown refuses a second cast; `kill -9`, restart,
the skill is still learned at the level it was.

---

### Phase 11 — Empires

Cheap now, expensive later. `ROADMAP.md:475` says to add the column in Phase 1
and it was not added. It gets harder every phase.

| Item | Work | Gap |
|---|---|---|
| Column | `characters.empire`, chosen at creation, never changed | C6 |
| Naming | Chunjo, Jinno, Shinsoo | C6 |
| Map ownership | `maps.go` gains an owning empire; the two maps become **Joan** and **Bokjung**, or **Pyungmoo** and **Bakra** — pick one empire's pair and build the other two later | W1 |
| Access rule | Empire-locked maps checked on the zone goroutine, beside the existing level gate on warps | W1 |

**Acceptance:** a character of the wrong empire is refused at a kingdom-locked
warp pad, once rather than every tick, with a reason; the column survives
`kill -9`; a second character created on a different empire lands on a different
map1.

---

### Phase 12 — Progression, corrected

| Item | Work | Gap |
|---|---|---|
| Cap | Extend `levels.yaml` to 120 | P1 |
| Pearls | Status points on ball 1/2/3, level and a skill point on ball 4. This turns `ExpPearls.gd` from decoration into the mechanic | P2, P3 |
| Mob levels | A `level` field on every mob, validated at boot | P6 |
| EXP scaling | 130/100/85/50/1% by level difference, capped at 20% of the level requirement per award | P5 |
| Death cost | 3% of the next level's requirement, capped at 800,000 | P7 |
| Drop proximity | Drops fall off past 9 levels, nothing past 16 | M3, P6 |

**Acceptance:** killing a mob 20 levels below the character yields exactly 1% of
its EXP and no drop; crossing a pearl boundary grants exactly one status point
and no level; dying costs 3% and the row shows it after `kill -9`.

---

### Phase 13 — Combat depth

| Item | Work | Gap |
|---|---|---|
| Rolls | Critical, piercing, block, dodge, resolved on the zone goroutine | K1 |
| Bonus types | The 1/5 group first; 6/7 later | I6 |
| Monster types | Animal, Devil, Half-Human, Mystic, Orc, Undead, Desert, Insect, Zodiac, **Metin Stone** — a `type` on every mob, and the "strong against" bonus that reads it | I7 |
| Elements | Six elements attachable at +7, upgradeable to +3; four resistances | I8 |
| Speeds | Attack speed and casting speed derived rather than constant | K3 |
| Stamina | Spend it on running; the bar already exists | K6 |

**Acceptance:** a weapon with "strong against Undead 20%" deals measurably more
to a skeleton than to a mob of another type, asserted numerically; a dodge is
observable as a distinct `Damage` outcome rather than as a zero.

---

### Phase 14 — Chat (the cheapest humanising win left)

The client window is already built. This is a wire protocol and a router.

| Item | Work | Gap |
|---|---|---|
| Packets | `c2s ChatSend{channel, text}`, `s2c ChatMessage{channel, sender, text}` | N1 |
| Channels | Normal, Call (`!`), Group (`#`), Guild (`%`), Whisper, Empire, system | N2 |
| Colours | White / green / blue / yellow / orange, corrected against the wiki | N2 |
| Range | Shout and normal are **radii**, so `ROADMAP.md` §5 invariant 3 applies to both | N1 |
| Bubbles | Above the speaker's head | — |

**Acceptance:** a normal-channel message reaches a player one cell away and not
one across the map; a whisper reaches exactly one recipient; the radius obeys
`GuaranteedVisionRadius`, asserted from a position where a naive 3×3 scan would
miss.

---

### Phase 15 — Party and guild

| Item | Work | Gap |
|---|---|---|
| Party | 8 members, 30-level spread, shared EXP in range of the leader | N3 |
| Leadership | Buffs from Leadership 5; Inspiration amplifies; 5/10/15% reflects at 5/M1/G1; Charisma amplifies that | N4 |
| Guild | Guardian NPC, level 40 + 200,000 Yang, 40 guild levels, 90 members, 7-day rejoin lockout | N5 |
| Guild skills | Seven at max 7, three Balathor at max 10, on Dragon Ghost Power | N5 |
| Community | Friends 100, blocks 50, spouse, presence | N8 |

**Acceptance:** a 9th invite is refused; a member 31 levels away is refused;
EXP splits across a party and stops splitting when a member walks out of range;
`kill -9` and the guild, its level and its roster are all still there.

---

### Phase 16 — Trade, private shops, safebox

Every one of these is an item transaction and inherits `ROADMAP.md` §5
invariant 2 unchanged.

| Item | Work | Gap |
|---|---|---|
| Exchange | Two-sided confirm, committed then announced | N6 |
| Private shops | Including the offline case | N7 |
| Safebox | Its own password | 4e |

**Acceptance:** a trade window that has shown an item to both sides is still
refused if the transaction loses; `kill -9` mid-trade and exactly one side owns
each item.

---

### Phase 17 — Zone lifecycle, the dynamic half

`ROADMAP.md` §1.3's remaining hole. Channels, instanced dungeons, guild land.

| Item | Work | Gap |
|---|---|---|
| Channels | The same map content instantiated more than once | W5 |
| Instances | Zones created on demand per party, destroyed when empty | W3 |
| Dungeons | Demon Tower, Dragon's Temple, Spider Dungeon, Devil's Catacomb | W3 |
| Guild land | Two zones per empire | W4 |
| Teleporters | The warp table read from an NPC dialog, and from the world map | W7 |

**Acceptance:** two players on different channels of one map cannot see each
other and can whisper each other; an instance created for a party is destroyed
when the last member leaves and its entities are gone from the registry;
`kill -9` mid-instance and nobody is stranded on a map that no longer exists.

---

### Phase 18 — PvP

Unchanged from `ROADMAP.md` §8 except that empires now exist to hang it on.

| Item | Work | Gap |
|---|---|---|
| The hole | `targetsInReach` collects players | V1 |
| Flags | PK mode, duel invitations, protection below a level (**still unverified** — V4) | V1, V4 |
| Empire PvP | Free on border and shared maps, blocked on kingdom maps | C6, W1 |
| Combat Zone | Battle Points, weekly ranking | V2 |
| Arena | A map | V3 |

**Acceptance:** two players of one empire cannot damage each other on a kingdom
map and can in the Combat Zone; the safezone flag holds in both.

---

### Phase 19 — Metin stones, the real ladder

| Item | Work | Gap |
|---|---|---|
| Wave schedule | 10 spawns — 1 group ×2, 2 groups ×4, 3 groups ×4 | M1 |
| The stones | Combat, Battle, Greed, Black, Darkness, Jealousy, Soul, Shadow, Toughness, Devil, Fall, Death, Murder — with their real levels and maps | M5 |
| Drops | Skill Books from every stone; Spirit Stones from Metin of Black up; Soul Stones from Metin of Soul up | I5, M4 |

**Acceptance:** a stone taken from full to zero produces exactly ten waves in
the documented group sizes, asserted by counting `Spawn` packets; the summons
still leave with the stone.

---

### Phase 20 — Quests, horses, the long tail

D3 first (Lua or YAML), then quests, then horses per L1, then pets, costumes,
alchemy. This is `ROADMAP.md` §9 with the numbers filled in.

---

## 4. HUD and window analysis

The client was built against the wiki's own reference screenshot —
`client/ui/layout_spec.gd` carries the element numbers from
[User Interface](https://en-wiki.metin2.gameforge.com/index.php/User_Interface)
in a `"wiki"` field, and the headless smoke test walks that table. That is
unusually good provenance, and it means the gaps below are gaps in *systems*,
not in fidelity.

### 4.1 Always on screen

| Element | Wiki # | Contains | Driven by | State |
|---|---|---|---|---|
| **Vitals** | 25/26/27 | Three 100×7 bars — HP (red), SP (blue), ST (yellow). No numbers; the reference shows them on hover | `VitalsUpdate` | HP and SP **wired**. **ST is decoration** — nothing spends stamina (K6) |
| **EXP pearls** | 15 | Four round gauges, each a quarter of the level, filling left to right | `ExpGain` | **Wired but wrong** — cosmetic quarters; in Metin2 each is a status point (P2/P3) |
| **Quickslots** | 28 | Eight slots in one row, split 4+4 by a divider, with a page indicator. Four pages | nothing | **Dead chrome.** `Hud.gd:198` says so. Metin2 switches pages `SHIFT+1..4` and adds by `CTRL+leftclick` |
| **Radar / minimap** | 10 | 128×128 view built from the collision grid, five zoom steps (48–208 tiles), entity blips, buttons down the left, zoom on the right | `MapData` + entity positions | **Wired.** Only the map button of the side stack does anything. Missing: group members as blue squares, NPCs as green |
| **Window buttons** | 16/29/38 | Three buttons — C, I, U | local | **Wired.** The reference's currency and community buttons have no system behind them (N8) |
| **Target frame** | — | Name plus a health bar | `Spawn`/`Damage` | **Wired.** Not a numbered reference element — ours |
| **FPS** | — | Top-left counter, redrawn 4×/s | local | **Wired** |
| **Damage numbers** | — | Pooled floating numbers | `Damage` | **Wired** |
| **Help overlay** | — | `H`, a keybind list | local | **Wired** |

Missing HUD furniture, all from the reference: the **buff/skill-effect row**
(top-left), the **rank display** (14), **titles** (17), **bonuses** (19),
**events** (6), and the **level number**, which the reference puts in the
character window rather than on the pearls — and which we match.

### 4.2 Windows we have

#### Character window — `C` — wiki 16

Four tabs: **Status, Abilities, Emotions, Missions**.

- **Status** — the character name; a progress grid; four status rows in the
  reference's order **VIT / INT / STR / DEX**, each paired with what it buys
  (HP / SP / Attack Damage / Defence), each with a `+` button held out of the
  focus chain so Space does not press it; and six read-only attributes —
  Moving Speed, Magic Damage, Attack Rate, Magic Defence, Casting Speed,
  Evading. **Wired** via `StatusUpdate` and `AllocStatPoint`. Of the six
  attributes, only the ones `stats.go` computes are real; **Magic Damage,
  Magic Defence, Casting Speed and Evading have no server-side source** (K1, K3).
- **Abilities** — empty, labelled "Skills are Phase 5." (S1)
- **Emotions** — empty, labelled "Emotions are not scheduled." (L7)
- **Missions** — empty, labelled "Quests are Phase 9." (L2)

Three of four tabs are placeholders that say so, which is the right way to ship
an unbuilt tab. In Metin2 the skill tab is its own window on `V`, not a tab —
see §4.3.

#### Inventory window — `I` — wiki 29

5 columns × 9 rows = **45 slots**, four pages (I–IV), plus a currency block
reading **Gaya / Won / Yang**. Right-click to use or equip, drag to move.
**Wired** — `Inventory`, `ItemAdd`, `ItemRemove`, `MoveItem`, `UseItem`,
`GoldUpdate`.

Divergences: items are 1×N (I9); no belt inventory, no extra equipment page, no
special-item slots, no costume window, no item-shop storeroom (L6, L5).

#### Equipment window — `U` — wiki 30

A 3×5 paper-doll grid with a silhouette down the middle column: **Helmet,
Necklace, Weapon, Shield, Armour, Earring, Bracelet, Shoes, Talisman, Gloves** —
ten slots, two page tabs. **Wired** via `MoveItem` with `WindowType.equipment`.

- **Different:** in Metin2 the doll is a **page of the inventory window**, not a
  window of its own, and `layout_spec.gd:96-103` records exactly why ours is
  separate — at the 1280×720 base viewport the radar owns the top-right and both
  do not fit. A deliberate divergence, documented in the right place.
- **Missing four slots:** Metin2 has **14** — ours lacks **Arrows**, **Belt**,
  and the **two special-item slots** (Experience Ring, Nazar Amulet). L6.

#### Chat log — `L` — wiki 4

Seven channel tabs — Normal, Group, Guild, Call, Info, Server, Throw — with
per-channel colours, 120 lines of history, 6 visible. Open by default, as the
reference has it.

**Only Info and Server carry traffic**, and `layout_spec.gd:32-34` says so.
There is **no chat packet in the protocol at all** (N1). This is the biggest
chrome-without-a-system in the repo: a complete, correct, empty window.

#### World map — `M` — wiki 7

Full collision grid as an image, with a position marker and a footer label.
**Wired** off `MapData`.

Missing: group members as blue squares, NPCs as green (flashing when they have a
quest), guild-land flags, and the NPC Finder / Monster Finder upgrades.

#### Shop dialog — wiki has no number (part of NPC interaction)

A grid of buyable items with names and prices. **Wired** — `NpcInteract`,
`NpcDialog`, `ShopBuy`, `ShopSell`.

Missing: buy quantity beyond the packet's `count`, a sell confirmation, and the
special merchant types (Gaya Merchant, Zodiac, Illusions).

#### Refine dialog

An item label, a scroll checkbox, an upgrade button, a status line. **Wired** —
`RefineItem`, `RefineResult`.

The mechanic is right — destroy-on-failure stands (I2). **The dialog is too
thin for it:** Metin2's scroll ladder is seven items with three distinct failure
behaviours (destroy / downgrade one grade / no loss), and ours is one checkbox
over one scroll (I3). A boolean cannot express the choice the economy is built
on.

#### Respawn dialog

Here or in town. **Wired** — `RespawnReq` with the `RespawnType` enum.
Missing: the EXP death penalty (P7).

#### GameWindow (the frame itself)

Draggable title bar, close button, clamped so at least 40px stays on screen,
procedural chrome from `theme.tres`. Every window above inherits it. Sound.

### 4.3 Windows Metin2 has and we have nothing for

| Window | Key | Wiki # | What it holds | Gap |
|---|---|---|---|---|
| **Skill window** | `V` | 20 | Skills by subclass; 6 + Ward + Boost + 9th; rank progression 0–19 / M1–M10 / G1 / P; Soul Stone and Talent Potion consumption; the equipment-page switch button | S1–S3 |
| **Quest window** | `N` | 22 | Active quests | L2 |
| **Community** | `ALT+M` | 37 | Friends (100), blocks (50), guild presence, spouse, group invite | N8 |
| **Guild** | `ALT+G` | 5 | Levels, skills, war, land, roster | N5 |
| **Group** | — | 2 | Up to 8 members, HP bars | N3 |
| **Leadership** | — | 3 | Leader-assigned buffs | N4 |
| **Exchange / trade** | — | — | Two-sided item and Yang trade | N6 |
| **Private shop** | — | 33 | Player vendor, including offline | N7 |
| **Safebox / storeroom** | — | 32 | Warehouse behind its own password | 4e |
| **Emotions** | `B` | 21 | 19 emotions, masks, `CTRL+1-9` free set | L7 |
| **Belt inventory** | — | 31 | Expandable belt | L6 |
| **Costume window** | — | 34 | Skins, hair, mounts, auras, sashes | L5 |
| **Dragon Stone Alchemy** | `O` | 9 | Alchemy | L3 |
| **Pet UI** | `P` | 8 | Pets | L4 |
| **Group search** | `SHIFT+J` | 12 | Group finder | L8 |
| **Combat Zone** | — | 13 | Daily PvP | V2 |
| **Events** | `CTRL+E` | 6 | Current events | L8 |
| **Monster cards** | `J` | 40 | Card collection | L8 |
| **Titles / Relics / Bonuses** | — | 17/18/19 | Displays | L8 |
| **System menu** | `ESC` | — | Options, video, audio, controls, logout | **Missing, and it is not endgame content — it is the menu every player opens first** |
| **Private message** | `SHIFT+ENTER` | — | Whisper window, block, report | N1 |

### 4.4 Keybind comparison

Ours (`Hud.gd:74-85`) against the wiki's table:

| Key | Metin2 | Ours | Verdict |
|---|---|---|---|
| `C` | Character | Character status | match |
| `I` | Inventory | Inventory | match |
| `V` | Skill tab | Skills — **no window behind it** | placeholder |
| `B` | Emotions | Emotions — **no window** | placeholder |
| `N` | Quests | Quests — **no window** | placeholder |
| `M` | Large map | World map | match |
| `L` | Chat log | Chat log | match |
| `SHIFT+M` | Toggle minimap | — | missing |
| `U` | — | Equipment | **ours** — follows from the separate equipment window |
| `ESC` | System menu | — | **missing** |
| `P`, `O`, `K`, `J` | Pet, Alchemy, Auto-Hunt, Monster Cards | — | missing (L3, L4, L8) |
| `ALT+G`, `ALT+M` | Guild, Community | — | missing (N5, N8) |
| `SHIFT+1..4` | Quickslot pages | — | missing — the pages exist, the binding does not |
| `CTRL+leftclick` | Item to quickslot | — | missing |
| `CTRL+1-9` | Free emotions | — | missing (L7) |
| `SHIFT+ENTER` | PM window | — | missing (N1) |
| `SHIFT+J` | Group search | — | missing (L8) |
| `CTRL+E` | Events | — | missing (L8) |
| `Tab`, `Space`, `X`, `Q`/`E`, `F1`, `F2`, `H`, `WASD` | — | target cycle, attack, loot, camera, debug, screenshot, help, move | **ours** — debug and convenience bindings with no Metin2 equivalent |

The honest summary: **the layout is right and the systems behind it are not.**
Six of our nine windows are fully wired; the chat window is complete chrome over
an absent protocol; the character window's three empty tabs are honest
placeholders; and roughly twenty Metin2 windows have no counterpart at all.

---

## 5. Character list — the playable roster

Grouped as target roster × what we have, so the table is directly actionable.

| Class | Trees (wiki) | Gender | Weapons | We have | Gap |
|---|---|---|---|---|---|
| **Warrior** | **Body**, **Mental** | both | Two-handed, or sword and shield | Class id 0, `Warrior_M/F.glb`, stats, **5 + 4 skills**; trees labelled "Body Warrior" / "Mental Warrior" in a comment | C2 |
| **Ninja** | **Blade-Fight Force**, **Archery Force** | both | Daggers, or bow and arrow | Class id 1 — **named "Assassin"**, `Assassin_M/F.glb`, **5 + 5 skills, all names correct**; trees labelled "Blade Assassin" / "Archery Assassin"; no bow item, no ranged combat | **C1**, C2, K4 |
| **Sura** | **Weaponry**, **Black Magic** | both | Swords with magical abilities | Class id 2, `Sura_M/F.glb`, stats, **5 + 5 skills**; trees labelled "Weapon Sura" / "Magic Sura" | C2 |
| **Shaman** | **Dragon Force**, **Healing Force** | both | Talismans and spells | Class id 3, `Shaman_M/F.glb`, stats, **5 + 5 skills**; second tree labelled **"Lightning Shaman"** though its roster is Healing Force's; `Talisman of Fire` (vnum 308) exists as an item | C2, **C2b** |
| **Lycan** | **Instinct** (one tree) | **male only** | Claws | nothing | C4 |

### 5.2 The 39 shipped skills, against the wiki

Five per tree. ✓ = the name appears on the wiki's page for that tree.

| Class / tree (ours) | Correct tree name | Skills | Verdict |
|---|---|---|---|
| Warrior · "Body Warrior" | **Body** | Three-Way Cut ✓, Sword Spin ✓, Berserk ✓, Aura of the Sword ✓, Dash ✓ | 5/5 |
| Warrior · "Mental Warrior" | **Mental** | Bash ✓, Sword Strike ✓, Strong Body ✓, **Tiger Blast ✗** | 3/4 — and only four skills, not five |
| Assassin · "Blade Assassin" | Ninja · **Blade-Fight Force** | Ambush ✓, Fast Attack ✓, Rolling Dagger ✓, Poisonous Cloud ✓, Stealth ✓ | 5/5 |
| Assassin · "Archery Assassin" | Ninja · **Archery Force** | Repetitive Shot ✓, Arrow Shower ✓, Fire Arrow ✓, Feather Walk ✓, Poison Arrow ✓ | 5/5 |
| Sura · "Weapon Sura" | **Weaponry** | Finger Strike, Dragon Swirl, Enchanted Blade, Fear, Enchanted Armour | all plausible Weaponry names; not verified against a fetched page |
| Sura · "Magic Sura" | **Black Magic** | Dark Strike, Flame Strike, Flame Spirit, Dark Protection, Spirit Strike | same |
| Shaman · "Dragon Shaman" | **Dragon Force** | Flying Talisman ✓, Shooting Dragon ✓, Dragon's Roar ✓, **Dragon's Blessing ✗** (the wiki's is **Blessing**), Reflect ✓ | 4/5 |
| Shaman · **"Lightning Shaman"** | **Healing Force** | Lightning Throw ✓, Lightning Claw ✓, **Lightning Strike ✗** (the wiki's is **Summon Lightning**), Cure ✓, Swiftness ✓ | 4/5, **and the tree is misnamed** |

Wiki skills we ship none of, per tree: Life Force, Earthquake, Sword Spin Boost
(Body); Stump, Sword Orb, Earthquake, Spirit Strike, Spirit Strike Boost
(Mental); Insidious Poison, Astral Light, Ambush Boost (Blade-Fight); Spark,
Storm Shot, Fire Arrow Boost (Archery); Dragon's Strength, Meteor, Shooting
Dragon Boost (Dragon Force); Attack Up, Aether Ward, Summon Lightning Boost
(Healing Force).

**Our appearance contract:** eight models, class-major
(`Warrior_M, Warrior_F, Assassin_M, Assassin_F, Sura_M, Sura_F, Shaman_M, Shaman_F`),
class = `appearance / 2`, which `world.ClassOf` is the sole owner of
(`stats.go:22`). Renaming Assassin → Ninja touches `classes.yaml:43`,
`stats.go:14`, `CharSelect.gd:13`, `EntityView.gd:59-60`, `stats_test.go:29` and
the two `.glb` filenames — and **not** the appearance arithmetic, because the
ordering is unchanged. Adding Lycan does touch it: a fifth class with one gender
breaks `appearance / 2` and needs an explicit table.

**Per-class starting points** (`classes.yaml`, every number `[verify]` and still
unresolved — the wiki does not publish the JobInitialPoints table):

| Class | ST | HT | DX | IQ | base HP | base SP |
|---|---|---|---|---|---|---|
| Warrior | 6 | 4 | 3 | 3 | 600 | 200 |
| Assassin → Ninja | 4 | 3 | 6 | 3 | 650 | 200 |
| Sura | 5 | 3 | 3 | 5 | 650 | 200 |
| Shaman | 3 | 4 | 3 | 6 | 700 | 200 |

Status point cap 90 per stat, 3 per level. The cap and the per-level count are
`[verify]`; the **3 per level is now confirmed** by the pearl mechanic (P4).

---

## 6. NPC list

### 6.1 What we ship

| vnum | Name | Type | Wired |
|---|---|---|---|
| 9001 | Weapon Dealer | shop | yes — 5 weapons |
| 9002 | Armour Dealer | shop | yes — armour, helmet, shield, shoes |
| 9003 | General Store | shop | yes — potion, Blessing Scroll |
| 9004 | Blacksmith | blacksmith | yes — opens the refine dialog |
| 9005 | Storage Keeper | storage | **no** — the type exists, the safebox does not |

Static entities, `KindNPC = 5`, click to open a dialog. `NpcType` is a
three-value enum.

### 6.2 What Metin2 has

The wiki's NPC index runs past 300 entries. By service:

| Service | Named NPCs | We have |
|---|---|---|
| **General shops** | Merchant, General Store Saleswoman, Peddler, Peddler (wedding items) | General Store |
| **Weapons** | Weapon Shop Dealer | Weapon Dealer |
| **Armour** | Armour Shop Dealer | Armour Dealer |
| **Specialist shops** | Gaya Merchant, Anniversary Merchant, Zodiac Merchant, Illusions Merchant | none |
| **Smithing** | Blacksmith, Demon Tower Armorsmith, Demon Tower Weaponsmith, Imprisoned Blacksmith, Serpent Temple Smith | Blacksmith |
| **Set smiths** | Chivalric, Glorious, Holy, Majestic, Royal Setsmith | none |
| **Skill teachers** | **Archery**, **Black Magic**, **Blade-Fight**, **Body-Force**, **Dragon Force**, **Healing Force**, **Mental-Fight**, **Weaponry Teacher** — exactly one per tree, which **corroborates the eight-tree split** in C2. The teacher names differ in form from the tree names (Body-**Force** Teacher for the **Body** tree, Mental-**Fight** Teacher for **Mental**), so they are a count check, not a naming source. §2.1 keeps the tree names from the class pages | none |
| **Storage** | Storekeeper | Storage Keeper (stub) |
| **Travel** | Teleporter | none — warps are pads (W7) |
| **Mounts** | Stable Boy | none (L1) |
| **Guild** | Guardian (creation), Medal Keeper, Land Agent | none (N5) |
| **Mail** | Mailbox | none |
| **Quests** | Seon-Pyeong and many others | none (L2) |

**The eight skill teachers are the highest-value NPC gap**, because they are how
a player *reaches* the skill system — and their names are the tree names, so
they and C2 land together.

---

## 7. Mob list

### 7.1 What we ship

Eleven entries across two maps. No mob carries a `level` (P6).

| vnum | Name | Rank | HP | Attack | EXP | Map | Description |
|---|---|---|---|---|---|---|---|
| 1001 | Skeleton Minion | normal | 40 | 24–48 | 12 | 1 | The baseline trash mob and every metin's wave filler. Passive until hit, then chases to 14 |
| 1002 | Skeleton Warrior | normal | 90 | — | 30 | 1 | The tougher pack; drops the full weapon spread |
| 1003 | Skeleton Rogue | normal | 60 | — | 25 | 1 | Fast, low HP |
| 1004 | Skeleton Acolyte | normal | 45 | — | 10 | 1 | The starter mob — thinnest drop table |
| 1005 | Cursed Skeleton | **cursed** | 70 | — | 35 | 1 | Aggros on sight out to `aggro_range` |
| 1006 | Malakar the Bonelord | **boss** | 260 | — | 500 | 1 | The field boss; one spawn; aggros on sight |
| 1099 | Training Dummy | normal | 20 | — | 100 | 1 | The e2e fixture — EXP tuned so three kills reach level 2, pinned by `TestDummyExpReachesLevelTwoInThreeKills` |
| 1101 | Highland Revenant | normal | 180 | — | 90 | 2 | Highlands trash; the level gate on the warp exists for this |
| 1102 | Highland Marauder | normal | 240 | — | 150 | 2 | Highlands elite |
| 2001 | Metin of Sorrow | **metin** | 1200 | — | 800 | 1 | Four wave rungs at 80/55/30/10 → Minions ×2, ×3, Warriors ×3, ×4 |
| 2002 | Metin of Stone | **metin** | 900 | — | 400 | 2 | Three rungs at 80/55/25, Revenants then a Marauder |
| 2099 | Cracked Metin | **metin** | 120 | — | 50 | 1 | The e2e fixture stone — two rungs, one minion each |

Our ranks: `normal` (passive, retaliates, chases), `cursed` (aggro on sight),
`boss` (aggro on sight), `metin` (never moves, never hunts, never retaliates,
answers a hit with a wave).

### 7.2 What Metin2 has

**Classification is by stage 1–5**, not by our four-rank scheme, with `boss`
orthogonal to it. Metins are **stage 5**. Aggression is a per-mob property, and
level difference gates everything: 16+ levels above a monster and you get no EXP
and no drops.

Early-map monsters, which is the roster our two maps should be shaped like:

| Level | Name | EXP |
|---|---|---|
| 1 | Hungry Stray Dog | 11 |
| 1 | Wild Dog | 15 |
| 3 | Hungry Wolf | 27 |
| 4 | Alpha Wolf | 51 |
| 12 | Bear | 147 |
| 13 | Grey Wolf | 159 |
| 18–25 | White Oath Soldier variants, Tigers, Bears | — |
| — | Rock Ape (boss) | 23,104 |
| — | Demon King (boss) | 12,040 |
| — | Spider Baron (stage 5) | 356,400 |

**Metin stones** in level order — the ladder M5 asks for:

| Level | Name | Maps | Drops |
|---|---|---|---|
| 5 | **Metin of Sorrow** | Joan, Pyungmoo, Yongan | Skill Book |
| 10 | Metin of Combat | Joan, Pyungmoo, Yongan | Skill Book |
| 15 | Metin of Battle | Joan, Pyungmoo, Yongan | Skill Book |
| 20 | Metin of Greed | Joan, Pyungmoo, Yongan | Skill Book |
| 25 | Metin of Black | Bakra, Bokjung, Yayang + map1s | Skill Book, **first Spirit Stones** |
| 30 | Metin of Darkness | Bakra, Bokjung, Yayang | Skill Book, Spirit Stones |
| 35 | Metin of Jealousy | Bakra, Bokjung, Yayang | Skill Book, Spirit Stones |
| 40 | Metin of Soul | Yongbi Desert | + **first Soul Stones** |
| 45 | Metin of Shadow | Valley of Seungryong, Yongbi Desert | Skill/Spirit/Soul |
| 50 | Metin of Toughness | Yongbi Desert, Demon Tower | Skill/Spirit/Soul |
| 55 | Metin of Devil | Mount Sohan, Demon Tower | Skill/Spirit/Soul |
| 60 | Metin of Fall | Demon Tower | Skill Book, Spirit Stones |
| 60 | Vengeance, Solitude, Mountain, Arrogance | Dragon's Temple | Skill Book |
| 65 | Metin of Death | Mount Sohan, Demon Tower | Skill/Spirit/Soul |
| 70 | Metin of Murder | Doyyumhwaji, Demon Tower | Skill/Spirit/Soul |
| 70 | Spider Egg | Spider Queen's Nest | Skill Book |
| 75–90 | Pung-Ma, Ma-An, Tu-Young, Jeon-Un | Land of Giants, Lungsam, Red Forest | Spirit/Soul; **no Skill Books from Pung-Ma, Ma-An, Tu-Young** |
| 95+ | Gloom, Ember, and on to 130 | Cape Dragon Fire, Nephrite Bay | varies |

**Our Metin of Sorrow is the right name at the wrong scale**: level 5, and our
version has 1200 HP against a level-1 character. Its real drop is a Skill Book,
which is the loop the whole skill system runs on — stones drop books, books
raise mastery. **We have no skill books, so our metin stones currently drop the
wrong thing for structural reasons, not tuning ones.**

### 7.3 The monster-type gap

`ROADMAP.md` never mentions it and it blocks a whole bonus family (I7). Metin2
sorts every monster into **Animal, Devil, Half-Human, Mystic, Orc, Undead,
Desert Monster, Insect, Zodiac Monster, Metin Stone**, and "strong against
<type>" is one of the most common item bonuses. Our eleven mobs are all
undead — which makes the field consistent and makes the bonus invisible until
there is a second type on a map.

---

## 8. Numbers: resolved and still open

### 8.1 Resolved by this audit

| Value | Answer | `ROADMAP.md` §6 row |
|---|---|---|
| Level cap | **120** | "Level cap and the EXP curve" |
| Status points per level | **3**, one per EXP ball at 25/50/75% | "Status points per level" |
| Skill points per level | **1**, on the 4th ball | — |
| Metin wave schedule | **10 spawns**: 1 group ×2, 2 groups ×4, 3 groups ×4 | "Metin stone wave schedule" — was an explicit guess |
| Metin drop proximity | within **9 levels** | — |
| EXP by level difference | 130 / 100 / 85 / 50 / 1%, cap 20% of the level per award | — |
| No EXP or drops | **16+ levels** above the monster | — |
| Death EXP penalty | **3%** of next level, cap **800,000** | — |
| Skill level ladder | 0–19, M1–M10, G1, P | "Skill mastery rank thresholds" |
| Books M1 → G1 | **55** successful reads, **20,000 EXP** each | "book mechanics" |
| Learnable skills | **54** | — |
| Party cap | **8**, within **30 levels** | "Party size cap" |
| Leader reflection | **5 / 10 / 15%** at level 5 / M1 / G1 | "leader-role bonus table" |
| Guild creation | level **40**, **200,000 Yang**, Guardian NPC | — |
| Guild members | **90**; **40** guild levels | — |
| Class and tree names | Warrior (**Body**/**Mental**), Ninja (**Blade-Fight Force**/**Archery Force**), Sura (**Weaponry**/**Black Magic**), Shaman (**Dragon Force**/**Healing Force**), Lycan (**Instinct**) | "Class and skill-tree proper nouns" |
| Skill names | 39 shipped, checked in §5.2 — two wrong, one tree misnamed | "Class and skill-tree proper nouns" |
| Skills per tree | **6** + Ward (7th) + Boost (8th); Boost is named after the skill it boosts | — |
| Empires | Chunjo, Jinno, Shinsoo | — |
| Currency | **Gaya, Won, Yang** | `ROADMAP.md:100`'s "Won/Jun/Dan" was wrong |
| Horse | ride at **10**, own at **25**, cap **40**, four tiers | — |
| Refine failure | Scrolls **downgrade one grade**; stones do **nothing**; the plain path is corroborated as **destruction** (I2) | "Refine success rates" (partly) |
| Element attach | weapons **+7** and above, upgradeable to **+3** | — |

### 8.2 Still open

| Value | Why it is still open |
|---|---|
| **Per-grade refine success rates (+0..+9)** | The wiki gives only relative ordering between upgrade items. Tune as our own numbers and label them as ours, not as `[verify]` |
| **The full EXP table to 120** | The wiki states the cap and the ball mechanic, not the per-level requirements |
| **JobInitialPoints per class** | Not published. `classes.yaml`'s four rows stay `[verify]` |
| **PK protection level and flag rules** | Not on the pages surveyed |
| **Per-level HP/SP formulas** | Not published; our `hp_per_ht` / `sp_per_iq` coefficients stay `[verify]` |
| **Aggro radius** | Metin2 does not publish one. Ours is `MaxAggroRange = 8`, and it is an *architectural* limit here (the 3×3 AoI scan), not a game-design one — so it does not need resolving, it needs enforcing |

---

## 9. What must not change

Everything in `ROADMAP.md` §1.1 and §5 survives this audit unchanged. Two are
worth restating because the work above pushes directly on them:

- **§5 invariant 3 — the radius ceiling.** Skills got this right at boot
  (`MaxSkillRadius`, S6). **Chat range (Phase 14) and party proximity (Phase 15)
  are the two that have not been written yet**, and neither has a validator to
  land in. The skill validator is the pattern to copy, not to admire.
- **§5 invariant 10 — `applyDamage` allocates nothing.** AoE skills, PvP damage
  and the ten-wave metin schedule all reach it. `pendingWaves` and
  `pendingDespawns` are the pattern; everything new joins them.

And one thing this audit adds:

- **The client's `layout_spec.gd` is a wiki citation, not a guess.** Every entry
  carries the reference element number and the smoke test walks the table. When
  a window in §4.3 gets built, its row goes in the spec with its `"wiki"` number,
  or the provenance quietly rots.

---

## 10. Sources

- [The different classes](https://en-wiki.metin2.gameforge.com/index.php/The_different_classes)
- [Warrior/skills](https://en-wiki.metin2.gameforge.com/index.php/Warrior/skills)
- [Ninja/skills](https://en-wiki.metin2.gameforge.com/index.php/Ninja/skills)
- [Shaman/skills](https://en-wiki.metin2.gameforge.com/index.php/Shaman/skills)
- [General Skills](https://en-wiki.metin2.gameforge.com/index.php/General_Skills)
- [Skill Book](https://en-wiki.metin2.gameforge.com/index.php/Skill_Book)
- [Experience](https://en-wiki.metin2.gameforge.com/index.php/Experience)
- [User Interface](https://en-wiki.metin2.gameforge.com/index.php/User_Interface)
- [Worldmap](https://en-wiki.metin2.gameforge.com/index.php/Worldmap)
- [Metin:List](https://en-wiki.metin2.gameforge.com/index.php/Metin:List)
- [Monster](https://en-wiki.metin2.gameforge.com/index.php/Monster)
- [NPC](https://en-wiki.metin2.gameforge.com/index.php/NPC)
- [Bonuses](https://en-wiki.metin2.gameforge.com/index.php/Bonuses)
- [Item Refinement](https://en-wiki.metin2.gameforge.com/index.php/Item_Refinement)
- [Upgrade Items](https://en-wiki.metin2.gameforge.com/index.php/Upgrade_Items)
- [Guilds](https://en-wiki.metin2.gameforge.com/index.php/Guilds)
- [Leadership](https://en-wiki.metin2.gameforge.com/index.php/Leadership)
- [Inspiration](https://en-wiki.metin2.gameforge.com/index.php/Inspiration)
- [Horse](https://en-wiki.metin2.gameforge.com/index.php/Horse)
- [Combat Zone](https://en-wiki.metin2.gameforge.com/index.php/Combat_Zone)
