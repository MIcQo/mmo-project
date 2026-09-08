# Roadmap 2.0 — getting closer to Metin2

> **Revision 2 — 2026-09-08, re-audited at Phase 10.** Revision 1 was written
> against a repo at Phase 4/5. Phases 5–10 have since landed. The gap register
> below survives almost intact, which is itself the finding; §2 explains why,
> and §5 replaces the old forward plan, which described work the repo has now
> done differently.

`ROADMAP.md` is the plan that got this build from a spine to a playable game.
It was written mostly from recall, and it says so: its §2 is dense with
`[verify]` markers and its §6 is an explicit list of numbers nobody had checked.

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

**Decision: that is the reference version.** Every number here is
Gameforge-current unless marked otherwise. Where the current version is clearly
past what this project should build now (Champion levels, Yohara, Sung Ma,
Animaspheres, Monster Cards, Auto-Hunt), it is recorded as **out of scope** with
a reason, not silently dropped.

D1 (art direction) and D3 (quest scripting) were open in revision 1. **D3 is now
settled by the code**: `quests.yaml` is data-driven YAML, not Lua. D1 remains
open.

### 0.3 What was verified for this revision

Not asserted from the commit log — run:

| Check | Result |
|---|---|
| `cd server && go build ./...` | clean |
| `go test ./internal/...` | all pass |
| `make e2e` | **all 32 tests pass, 165.9s** |
| `make client-test` | **passes, all three passes** (unarmed, armed, warp arrival) |

Every `file:line` below was re-read at revision 2. The claims that changed on
inspection, and what they were before:

| Claim | Assumed | Verified |
|---|---|---|
| Phases 6–10 acceptance tests | likely skipped — four commits, five phases | **all present and passing** (§1) |
| Windows outside `layout_spec` | five, the new ones | **eight** — `RespawnDialog`, `ShopDialog` and `RefineDialog` were never in it either (§4.1) |
| Quest and dungeon boot validation | "worth an explicit look" | quests **fully cross-referenced**; dungeons **not at all** (§4.3) |
| Admin dashboard exposure | plain HTTP, bind unstated | **loopback by default**; the sharp edge is `MMO_ADMIN_PASS` defaulting to `admin` (O1) |
| Alignment `+100` | granted per kill | granted **only for enemy-empire player kills** — a source the wiki does not have (V4) |
| `ROADMAP.md:467`, `:493` | current lines | **drifted** — Phase 8 and Phase 10 rewrote those sections; re-anchored where cited |
| `ROADMAP.md` §5 invariants, §6 numbers | may have moved | **unchanged**, 1–10 and the same eight rows — §6 is now stale against its own shipped phases (§1) |
| Rank tiers (V5) | missing | **8 of 9 ship client-side** at the wiki's thresholds; "Roguelike" should be **Fraudulent** |
| Empire (C6c) | a silent default of 1 | **chosen at creation** — real dropdown, real wire field |
| Stable Boy (L1) | an NPC with no quest | **quest 4 "The Steed Trial"** grants horse level 1 |
| `ROADMAP.md:93` | cited for gender only | also names the class **Ninja** and three of four tree pairs — C1/C2 are divergences from **our own plan** |

---

## 1. Where the project stands

**All ten phases of `ROADMAP.md` are implemented, and every one carries a
passing e2e acceptance assertion.** That is the headline, and it deserves to be
said plainly before anything critical follows.

| Phase | State | Acceptance test |
|---|---|---|
| 0 Hardening | done | `TestListenerRefusesPlaintext`, `TestLoginThrottleIsPerIPNotPerConnection`, `TestPacketRateCeilingDropsAFlood` |
| 1 Progression | done | `TestLevelUpSurvivesKill9` |
| 2 Metin stones | done | `TestBreakingAMetinSummonsAWaveAndDropsLoot` |
| 3 Client feel | done | `TestTheCollisionGridArrivesBeforeEnterWorld` + `make client-test` |
| 4 Economy | done | `TestPhase4EconomyAcceptance` |
| 5 Skills | done | `TestPhase5SkillsAcceptance` |
| 6 Zone lifecycle | **done, both halves** | `TestMultiChannelIsolationAndSwitching`, `TestDynamicDungeonAndKill9Recovery`, `TestTeleporterNPC`, `TestWalkingIntoAWarpCrossesToTheOtherMap` |
| 7 Social | done | `TestPhase7SocialAcceptance` |
| 8 PvP and empires | done | `TestPhase8PvPAcceptance` |
| 9 Quests and horses | done | `TestPhase9QuestsAndHorsesAcceptance` |
| 10 Operations | done | `TestAdminWebAPI`, `TestAntiCheatTelemetry`, `TestGMCommandsInGame`, `TestMultiProcessAuthGameSplit`, `TestBackupAndRestoreScripts` |

**`ROADMAP.md` §1.3's "one structural hole" is closed.** `world.Registry` now
carries `channelMaps` keyed by `(channel, map)` and creates instanced dungeons
on demand. Channels, instances and teleporter NPCs all exist.

Four commits shipped five phases, which is the shape of work that skips its
tests. **It did not** — the culture held. This revision opened by assuming
otherwise and had to check; `make e2e` is what settled it, not the commit
messages.

**`ROADMAP.md` has itself been updated** — every phase 0–10 is now marked done
there, with an implementation table each. Its §5 invariants (1–10) are
unchanged. Line citations below are against the **current** file; two that
revision 1 made have since drifted and are re-anchored where they appear.

**Its §6 was not retired as its phases landed.** That table still lists "Party
size cap and the leader-role bonus table | Phase 7" and "PK protection level and
PvP flag rules | Phase 8" as unverified, and still says the metin wave schedule
is "shipped as a guess … and still unverified" — while Phases 7 and 8 have both
shipped and §10 below resolves all three. A verify-list that outlives its own
phases is §2.1's failure mode in the original document.

### 1.1 What the chassis grew into

| | Revision 1 (Phase 4/5) | Now (Phase 10) |
|---|---|---|
| Packets | 46 | **109** |
| Enums | 6 | **13** |
| Migrations | 7 | **11** |
| `internal/` packages | 11 | **14** (`admin`, `anticheat`, `auth`) |
| Binaries | 3 | **4** (`authserver` split out) |
| Client windows | 8 | **13** (plus `HUD.tscn` — 14 `.tscn` files) |

New in phases 6–10: multi-channel zones, instanced dungeons, teleporter NPCs,
six chat channels, party, trade, guilds, private shops, PK modes, duels,
alignment, empires, quests, horses and mounts, GM commands, an anti-cheat
tracker, an HTTP admin dashboard, a separate auth server with token login, and
backup/restore scripts.

---

## 2. The two findings that shape this revision

### 2.1 §8 was used. §2 was not.

Revision 1 ended with two things: a **register of corrections** (§2) and a
**table of resolved numbers** (§8). Phases 6–10 picked up the second and
ignored the first.

**Taken from §8, and built correctly:**

| Number | Wiki | Shipped as |
|---|---|---|
| Party cap 8 | User Interface | `social.go:416` — `len(party.Members) >= 8` |
| Guild creation: level 40, 200,000 Yang | Guilds | `db/guild.go:70`, `social.go:1002` |
| Alignment range ±20,000 | Rank | `zone_combat.go:580,967` |
| Horse tiers at level 11 | Horse | `entity.go:254` |
| PK modes peace/guild/free/revenge | — | `PKMode` enum |
| Empire names Shinsoo / Chunjo / Jinno | Worldmap | `EmpireType` enum |
| Level-15 beginner protection | Rank (below-15 rank rules) | `zone_combat.go:496,1896` |

**And a sharper version of the same point: three of the corrections below are
divergences from `ROADMAP.md` itself, not from the wiki.** Line 93 of the
original names the class **Ninja** and gives the tree names as *blade /
archery*, *weaponry / black magic*, *dragon power / healing* — substantially
correct, marked `[verify]`, and then not followed. Restoring those is restoring
the project's own documented intent, which is a cheaper argument than importing
an external standard.

**Left in §2, and byte-identical six phases later:**

| Entry | Still | Checked |
|---|---|---|
| C1 — class 1 named "Assassin", not Ninja | `classes.yaml:43`, `stats.go:14`, `CharSelect.gd:14` | unchanged |
| P1 — level cap 99, should be 120 | `levels.yaml` last row `{level: 99, exp: 0}` | unchanged |
| P2 — 3 status points at level-up, not one per EXP ball | `classes.yaml:23` | unchanged |
| P6 — no mob carries a `level` | `grep -c '^  level:' mobs.yaml` → **0** | unchanged |
| M1 — metin waves 80/55/30/10, not the real 10-spawn schedule | `mobs.yaml:198-201` | unchanged |
| C2/C2b — tree names in comments, "Lightning Shaman" for Healing Force | `skills.yaml:13,87,151,226,530` | unchanged |
| S4 — "Tiger Blast", "Dragon's Blessing" | `skills.yaml:133,503` | unchanged |

**The lesson is about format, not diligence.** A table of numbers with a "used
by" column got consumed; a register of prose entries with severity buckets did
not. §5 therefore expresses every correction as a **phase with an acceptance
criterion**, which is the shape this repo's culture actually acts on.

### 2.2 The chassis is finished and nearly empty

Systems raced; content did not move.

| Content | Revision 1 | Now | Metin2 |
|---|---|---|---|
| Mobs | 12 | **12** | hundreds, levels 1–130 |
| Mobs with a level | 0 | **0** | all |
| Maps | 2 | **2** | 12 kingdom/guild + ~20 shared and dungeon |
| Warps | 2 | **2** | — |
| Dungeons | 0 | **1** (`Demon Outpost`, template map 2) | Demon Tower, Dragon's Temple, Spider Dungeon 1–3, Devil's Catacomb, Meley's Lair, Ace Caves |
| Metin stones | 3 | **3** | ~30 on Metin:List, levels 1–130 |
| NPCs | 5 | **9** | 300+ |
| Quests | 0 | **4** | level quests every ~5 levels, collections, dailies, biologist chain |
| Skills | 39 | **39** | 54 |
| Items | 19 | **22** — Horse Medal and two quest rewards | hundreds |
| Classes | 4 | **4** | 5 |

The `Demon Outpost` dungeon instances **map02, the highlands** — the same
terrain the field warp already leads to. The one dungeon in the game is a copy
of the one other map.

**This reframes what comes next.** The constraint is no longer systems
engineering; it is content throughput and correcting the foundations that
content will be authored against. A `level` field added to `mobs.yaml` after 200
mobs exist is a retune of 200 rows; added now it is a retune of 12.

---

## 3. The gap register

Grouped by system. Every row is Missing, Wrong or Different. Rows carried from
revision 1 note **what now sits on top of them**, because that is the cost that
grew.

### 3.1 Classes and characters

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| C1 | **Wrong — against our own plan** | **Class 1 is named "Assassin". `ROADMAP.md:93` names it Ninja**, and so does the wiki. This is not an external standard being imported: the project's own roadmap wrote *"Warrior (body / mental), **Ninja** (blade / archery), Sura (weaponry / black magic), Shaman (dragon power / healing)"* and the implementation diverged from it. Revision 1 counted six sites; it is now **8 source files** plus 8 texture/mesh `.import` files and two `.glb` names — `skills.yaml` added `# Tree 1: Blade Assassin`, and `CharacterWindow.gd` gained a `SKILL_NAMES` table keyed off it. Every phase since has widened the fix. | `classes.yaml:43`, `stats.go:14`, `stats_test.go`, `skills.yaml`, `CharSelect.gd:14`, `EntityView.gd:59-60`, `CharacterWindow.gd`, asset filenames — **vs `ROADMAP.md:93`** | [The different classes](https://en-wiki.metin2.gameforge.com/index.php/The_different_classes) |
| C2 | **Wrong — against our own plan** | **Skill trees exist but are unnamed.** `skills.yaml` splits every class into `tree_id: 1` / `2` and names them only in comments — three of four pairs wrong: "Blade Assassin / Archery Assassin", "Weapon Sura / Magic Sura", "Dragon Shaman / **Lightning Shaman**". Again the divergence is from our own document: `ROADMAP.md:93` already had *blade / archery*, *weaponry / black magic*, *dragon power / healing* — **substantially the wiki's names, and closer to the source than the comments written against it**. A tree is a proper noun the player sees, and `SkillList.job` now carries the 1..8 encoding onto the wire, so the naming reached the protocol. | `skills.yaml:4,13,87,151,226,305,378,456,530` — **vs `ROADMAP.md:93`** | Warrior → **Body** / **Mental**. Ninja → **Blade-Fight Force** / **Archery Force**. Sura → **Weaponry** / **Black Magic**. Shaman → **Dragon Force** / **Healing Force** |
| C2b | **Wrong** | **The Shaman's second tree is Healing Force, not "Lightning".** Its five skills — Lightning Throw, Lightning Claw, Lightning Strike, Cure, Swiftness — are correctly the Healing Force roster; the wiki is explicit that Healing Force holds the lightning abilities and is named for Cure. Label only. | `skills.yaml:530` | [Shaman/skills](https://en-wiki.metin2.gameforge.com/index.php/Shaman/skills) |
| C4 | **Missing** | **Lycan** — a fifth class, male-only, single **Instinct** tree, claw weapons. Now more expensive: a fifth class with one gender breaks `appearance / 2`, and `EnterWorld`/`Spawn` both carry appearance-derived fields. | nothing | classes page |
| C5 | **Wrong** | `ROADMAP.md:93` says gender is tied to class. It is not — all four core classes are both genders; only **Lycan** is male-only. Our 8-model class-major table is correct by accident. | `ROADMAP.md:93` | classes page |
| C6 | **Landed** | **Empires exist.** `characters.empire` (migration `0009`), `EmpireType` enum, on `EnterWorld` and `Spawn`, and cross-empire PvP is live. Revision 1's largest cheap gap, closed. | `0009_pvp_empires_phase8.sql:5` | Worldmap |
| C6b | **Unverified** | **The empire→integer mapping is not sourced.** `EmpireType` assigns shinsoo=1, chunjo=2, jinno=3. Nothing fetched from the wiki gives numbers — only the three names and their maps. Plausible, and exactly the kind of thing `[verify]` exists for. | `schema/packets.yaml:89-93` | Worldmap gives names, not ids |
| C6c | **Chosen, not enforced** | **Empire is picked at creation and gates only combat.** `CreateCharacter.empire` is on the wire and `CharSelect.gd:67-71,149` ships a real dropdown — the column is not a silent default. What it does **not** do: no map is kingdom-locked, there is no empire chat channel (N2), and no per-empire language barrier (N10). Cross-empire PvP is the one rule it drives. | `CharSelect.gd:16,149`, `schema:238`; `maps.go` has no owner | Worldmap; [Shinsoo Linguistics](https://en-wiki.metin2.gameforge.com/index.php/Shinsoo_Linguistics) |
| C7 | **Different** | **`job` is a 1..8 class×tree encoding**, now on the wire in `SkillList.job`. In Metin2 "job" **is** the class. A field named `job` holding neither a class nor a tree but their product will mislead every reader, and it is a second encoding of "which class" beside `ClassOf`'s `appearance / 2` — the duplication `ClassOf` exists to prevent. | `gamedata.SkillsForJob`, `0007:4`, `SkillList.job`, `stats.go:22` | classes page terminology |

### 3.2 Progression

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| P1 | **Wrong** | **Level cap is 99. It is 120.** Now load-bearing for more: guild creation gates at 40, warps gate by level, quests carry `min_level`, PK protection is level 15. | `levels.yaml` ends `{level: 99, exp: 0}` | [Experience](https://en-wiki.metin2.gameforge.com/index.php/Experience) |
| P2 | **Wrong** | **Status points arrive 3-at-once on level-up.** Metin2 grants one per EXP *ball* — balls 1/2/3 give a status point each, ball 4 levels you and gives a **skill** point. | `classes.yaml:23`, `zone_combat.go` | Experience |
| P3 | **Different** | Our four EXP pearls are cosmetic quarters of a bar. In Metin2 they are the *mechanism* for P2. | `ExpPearls.gd:1-8` | Experience |
| P4 | **Confirmed** | 3 status points and 1 skill point per level are the right **totals** — they arrive by a different route. Keep the totals, change the timing. | `classes.yaml:23`, `0007` | Experience |
| P5 | **Missing** | **EXP scaling by level difference.** Same level 100%; 15+ above 130%; 7 below 85%; 10 below 50%; 15+ below 1%. One award hard-capped at 20% of the level requirement. | `awardExp` is flat | Experience |
| P6 | **Missing** | **No mob carries a `level`**, so P5, M3 and the alignment gain rule (V5) are all inexpressible. Cheapest correction in the document — 12 rows — and the one the most other rows depend on. | `mobs.yaml` — 0 hits | [Monster](https://en-wiki.metin2.gameforge.com/index.php/Monster) |
| P7 | **Missing** | **Death costs EXP** — 3% of the next level's requirement, capped at 800,000; Goddess Tear and Medal of the Dragon reduce it. | `onRespawnReq` costs nothing | Experience |
| P8 | **Out of scope** | Champion levels past 120, Yohara, Sung Ma's will, 9th skills. Correctly absent. | — | Experience |

### 3.3 Skills

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| S1 | **Landed** | **The skill system shipped.** 39 skills, 8 trees, SP cost, cooldown, range, radius, damage coefficients, stat scaling; `SkillList`, `SkillUpdate`, `SkillEffect`, `CooldownSet` on the wire; `TestPhase5SkillsAcceptance` proves a learned skill survives restart. | `skills.yaml`, `zone_combat.go` | — |
| S2 | **Missing** | **Mastery ranks.** Skill level runs **0–19**, then **M1–M10**, then **G1**, then **P**. M1→G1 costs **55 successfully read books**, each **20,000 EXP**. **54 learnable skills.** We allow `level 0..40`, `mastery 0..3`, and no books exist. | `0007`, `skills.yaml` | [Skill Book](https://en-wiki.metin2.gameforge.com/index.php/Skill_Book), [User Interface](https://en-wiki.metin2.gameforge.com/index.php/User_Interface) |
| S3 | **Missing** | **Six skills per tree**, plus a 7th (**Ward**), an 8th (**Boost**), a 9th at Champion. Advancing consumes **Soul Stone** and **Talent Potion**. We ship 5 per tree (4 for Warrior Mental) and no consumables. | `skills.yaml` | User Interface |
| S4 | **Mostly right** | **The 39 names check out** — see §7.2. Every Ninja skill (10/10) and Warrior Body skill (5/5) is real. Two are not: **"Tiger Blast"** and **"Dragon's Blessing"** (the wiki's is **"Blessing"**). | `skills.yaml:133,503` | the three `/skills` pages |
| S4b | **Missing** | Boost skills are named after what they boost — Sword Spin Boost, Ambush Boost, Fire Arrow Boost, Shooting Dragon Boost, Summon Lightning Boost. The 8th slot is not free-form. | — | the `/skills` pages |
| S5 | **Missing** | **General skills** outside the trees: Leadership, Inspiration, Charisma, Combo Mastery, horse skills, language skills. Leadership and Inspiration are now blocking — party shipped without them (N4). | — | [General Skills](https://en-wiki.metin2.gameforge.com/index.php/General_Skills) |
| S6 | **Resolved** | **The radius ceiling is enforced at boot.** `MaxSkillRadius` beside `MaxAggroRange = 8` rejects an over-wide or negative AoE. Largest shipped radius 4.0. Exactly where `ROADMAP.md` §5 invariant 3 asked. | `gamedata.go`, `skills.yaml:7` | — |
| S7 | **Missing** | **Skill books do not exist as items**, which is what metin stones are supposed to drop (M4). The loop stones → books → mastery has no first link. | `items.yaml` | [Metin:List](https://en-wiki.metin2.gameforge.com/index.php/Metin:List) |

### 3.4 Items, refinement and the economy

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| I1 | **Confirmed** | **Currency is `Gaya, Won, Yang`** — the client had this right; `ROADMAP.md:100`'s "Won/Jun/Dan" is wrong. | `InventoryWindow.gd:15` | User Interface |
| I2 | **Corroborated, not refuted** | **Destroy-on-failure survives.** The Upgrade Items page describes each item as "**not destroyed** when upgrade fails, but the grade is decreased by 1", or "not destroyed **or downgraded**". That phrasing only means anything against a plain path where the item **is** destroyed. **Caveat:** no page states the plain outcome outright, and Item Refinement's "always 100%" for the Blacksmith sits on a page whose material tables are for **crafting**. Needs one more source; not a reason to soften the mechanic. | `zone_economy.go:593`, `ROADMAP.md:99` | [Item Refinement](https://en-wiki.metin2.gameforge.com/index.php/Item_Refinement), [Upgrade Items](https://en-wiki.metin2.gameforge.com/index.php/Upgrade_Items) |
| I3 | **Missing** | **The upgrade-item ladder.** Blessing Scroll (base, −1 on fail), Scroll of War (100%, +4 ceiling), Dragon Scroll (higher, −1), Blacksmith Handbook (static higher, −1), Magic Stone (base, no loss), Ritual Stone (higher, no loss, level 80+), Seal of the Gods (highest, no loss). We ship one scroll and a boolean. | `items.yaml:183`, `RefineItem.use_scroll` | Upgrade Items |
| I4 | **Still open** | **Per-grade success rates are not published.** Tune as our own numbers and label them as ours, not `[verify]`. | — | Item Refinement gives ordering only |
| I5 | **Missing** | **Sockets.** `socket0..2` are now on the wire in `ItemAdd` and `InvSlot` and nothing writes them. Spirit Stones drop from Metin of Black up. | `0006`, `schema` | Metin:List |
| I6 | **Missing** | **Affixes.** `attr_type0..4`/`attr_val0..4` are on the wire and nothing rolls them. Metin2 splits bonuses into **1/5** and **6/7** groups with distinct enhancement paths. | `0006`, `ItemAdd` | [Bonuses](https://en-wiki.metin2.gameforge.com/index.php/Bonuses) |
| I7 | **Missing** | **"Strong against" monster categories** — Animals, Devils, Half-Humans, Mystics, Orcs, Undead, Desert Monsters, Insects, Zodiac Monsters, **Metin Stones**, 1–20%. Needs a `type` on every mob. All 12 of ours are undead, so the bonus would be invisible. | `mobs.yaml` | Bonuses |
| I8 | **Missing** | **Elements** — six (Fire, Ice, Lightning, Wind, Earth, Darkness) attachable at **+7**, upgradeable to **+3**; four resistances at 2–15%. | — | Bonuses |
| I9 | **Different** | **Items are 1×N, not N×M.** `height` rides on `InvSlot` and `ItemAdd`; there is no `width`. The anchor-cell overlap problem `ROADMAP.md` §4c raised was never faced. A 2-wide item breaks the grid. | `items.yaml`, `schema` | inventory is a 2D grid |
| I10 | **Missing** | **No item level requirements.** Nothing gates equipment by character level. | `items.yaml` | Ritual Stone is "level 80+"; gear is level-gated throughout |
| I11 | **Missing** | Epic items past +9. | — | Item Refinement |

### 3.5 Metin stones

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| M1 | **Wrong** | **The wave schedule.** `ROADMAP.md` §6 shipped 80/55/30/10 with counts 2/3/3/4 as an admitted guess, and it is still there. The real schedule is **10 spawns**: the first **two** are one group each, the next **four** two groups each, the last **four** up to three groups. | `mobs.yaml:198-201` | [Metin:List](https://en-wiki.metin2.gameforge.com/index.php/Metin:List) |
| M2 | **Confirmed** | "Metins don't move. Metins don't attack." Our `RankMetin` is exactly right, and so is the empty `case KindMetin:` that keeps it out of regen. | `mobs.yaml:9-13` | Metin:List |
| M3 | **Missing** | **Drop rates depend on level proximity** — best within **9 levels**. Blocked on P6. | flat table | Metin:List |
| M4 | **Different** | **Metin of Sorrow** is the right name (level 5 on the wiki, on Joan/Pyungmoo/Yongan) at the wrong scale — ours is 1200 HP against a level-1 character. Its real drop is a **Skill Book**, which we have no item for (S7). "Metin of Stone" is not a wiki name. | `mobs.yaml:178,295` | Metin:List |
| M5 | **Missing** | The ladder: Combat (10), Battle (15), Greed (20), Black (25, first Spirit Stones), Darkness (30), Jealousy (35), Soul (40, first Soul Stones), Shadow (45), Toughness (50), Devil (55), Fall (60), Death (65), Murder (70), on to 130. **Still 3 stones.** | `mobs.yaml` | Metin:List |
| M6 | **Confirmed** | Summons despawn when the stone breaks. Bounds the population, no wiki contradiction. Keep. | `ROADMAP.md:228-232` | — |

### 3.6 Combat

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| K1 | **Missing** | **Critical, piercing, block, dodge.** All four are first-class bonus types; none exists. The character window still displays four attributes with no server-side source. | `applyDamage` is min/max minus defence | Bonuses |
| K2 | **Missing** | Damage reflection, bleeding, poison, stun. | — | Bonuses |
| K3 | **Missing** | **Attack speed and casting speed as derived stats.** `stats.go` computes HP, SP, attack, defence only. Move speed *is* now modified — by mounts (`effectiveMoveSpeed`) — so the extension point exists. | `stats.go` | Bonuses |
| K4 | **Partly landed** | **Ranged.** `SkillUse` carries `target_id`, `x`, `y`, and the Archery Force tree casts at range. Plain `Attack.target_id` is still ignored by melee, and there is **no bow or arrow item** — `items.yaml` has a `crossbow` (vnum 107) and no ammunition. | `skills.yaml`, `items.yaml` | classes page |
| K5 | **Missing** | Combo attacks (Combo Mastery). | — | [Combo Mastery](https://en-wiki.metin2.gameforge.com/index.php/Combo_Mastery) |
| K6 | **Missing** | **Stamina is drawn and does nothing.** The HUD has an ST bar; Metin2 spends stamina on running. | `Hud.gd:112` | User Interface |

### 3.7 World

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| W1 | **Missing** | **Empire-locked starting maps.** Chunjo → **Joan**/**Bokjung**. Jinno → **Pyungmoo**/**Bakra**. Shinsoo → **Yongan**/**Yayang**. We have `map01`/`map02`, neither named nor owned, and empire is a column nothing gates on (C6c). | `maps.go:57,75` | Worldmap |
| W2 | **Missing** | **Shared neutral maps**: Mount Sohan, Yongbi Desert, Valley of Seungryong, Land of Giants, Lungsam, Red Wood, Snakefield, Hwang Temple, Doyyumhwaji, Grotto of Exile. | — | Worldmap |
| W3 | **Partly landed** | **Instancing works; there is one dungeon.** `Demon Outpost` (vnum 10001) instances **template map 2 — the highlands**, the same terrain the field warp already reaches. Missing: Demon Tower, Dragon's Temple, Devil's Catacomb, Spider Dungeon 1–3, Spider Queen's Nest, Ace Caves, Meley's Lair — and a dungeon map of its own. | `dungeons.yaml` | Worldmap |
| W4 | **Missing** | **Guild lands** — two per empire (Waryong/Songpa, Imha/Daeyami, Jungrang/Miryang). Guilds exist; land does not. | — | Worldmap |
| W5 | **Landed** | **Channels.** `Registry.channelMaps` keys zones by `(channel, map)`; `ChangeChannelResult` on the wire; `TestMultiChannelIsolationAndSwitching` proves isolation. `ROADMAP.md` §1.3's last structural hole. | `registry.go:21-37` | — |
| W6 | **Missing** | **Arena**, **OX-Competition**, **Wedding Map**, **Combat Zone**. | — | Worldmap, [Combat Zone](https://en-wiki.metin2.gameforge.com/index.php/Combat_Zone) |
| W7 | **Landed** | **Teleporter NPCs.** vnum 9012, `NpcType.teleporter`, destinations with `min_level` and `price`, `TeleportDialog.tscn`, `TestTeleporterNPC`. | `npcs.yaml:38-43` | [Teleporter](https://en-wiki.metin2.gameforge.com/index.php/Teleporter) |

### 3.8 Social

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| N1 | **Landed** | **Chat exists.** `ChatSend`/`ChatBroadcast`, six types, `TestPhase7SocialAcceptance` covers normal and whisper. Revision 1's largest chrome-without-a-system, closed. | `ChatType` enum | User Interface |
| N2 | **Wrong — three-way** | **Wire, client and wiki disagree on the channel set.** Wire: `normal, shout, whisper, party, guild, notice` (6). Client: `Normal, Group, Guild, Call, Info, Server, Throw` (7, unchanged since Phase 3). Wiki: white general, **green Call (`!`)**, **blue Group (`#`)**, **yellow Guild (`%`)**, orange system. So `shout` ≠ `Call`, `party` ≠ `Group` by name, and **there is no empire channel although empires now exist**. Prefixes are not implemented on either side. | `schema:71-78`, `ChatLog.gd:21-31`, `layout_spec.gd:35` | User Interface |
| N3 | **Landed, partly** | **Party.** Up to **8** (`social.go:416`) ✓. **The 30-level spread is not implemented** — `grep` for a level check in party invite returns nothing. | `social.go:416` | User Interface |
| N4 | **Missing** | **Leadership.** Buffs from Leadership level 5; **Inspiration** amplifies for members; **5/10/15%** reflects to the leader at 5/M1/G1; **Charisma** amplifies that. Party shipped without any of it, and it needs S5. | — | [Leadership](https://en-wiki.metin2.gameforge.com/index.php/Leadership), [Inspiration](https://en-wiki.metin2.gameforge.com/index.php/Inspiration) |
| N5 | **Landed, partly** | **Guilds.** Creation at level **40** for **200,000 Yang** ✓ (`db/guild.go:70`). **Missing:** the **90-member cap** (no check exists), 40 guild levels, seven guild skills + three Balathor skills, Dragon Ghost Power, the six war types, guild land, and the **7-day rejoin lockout**. Also no **Guardian** NPC — creation has no NPC behind it. | `db/guild.go`, `npcs.yaml` | [Guilds](https://en-wiki.metin2.gameforge.com/index.php/Guilds) |
| N6 | **Landed** | **Trade.** Full lifecycle — offer, gold, lock, accept, cancel, result codes; `TestPhase7SocialAcceptance` covers it. | `TradeResultCode` | User Interface |
| N7 | **Landed, partly** | **Private shops.** `OpenPrivateShop`, `BuyPrivateShopItem`, `ClosePrivateShop`. Missing the **offline** case, which is the point of them in Metin2. | schema `0x0129-0x012B` | User Interface |
| N8 | **Missing** | **Messenger / Community window** (ALT+M): friends (**100**), block list (**50**), guild presence, spouse, group invite from the friend list. | — | User Interface |
| N9 | **Missing** | Marriage/spouse, and the Wedding Map. | — | User Interface, Worldmap |
| N10 | **Missing** | **Per-empire languages** — cross-empire players cannot read each other without linguistics skills. Now overdue: empires shipped, chat shipped, the barrier between them did not. | — | Worldmap, Shinsoo Linguistics |

### 3.9 PvP

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| V1 | **Landed** | **PvP exists.** `targetsInReach` reaches players; PK modes, duels, safezone immunity, cross-empire combat, guild protection, `TestPhase8PvPAcceptance`. The single named hole — *"PvP is currently prevented in exactly one named place: `mobsInReach`"*, `ROADMAP.md:467` **as it read before Phase 8 rewrote that section** — opened deliberately. | `zone_combat.go:478-509` | — |
| V4 | **Resolved, and we are wrong twice** | **The alignment scale is right; the deltas are ~100× off, and the positive source is invented.** The wiki's range is **−20,000 to +20,000** — ours matches ✓. But (a) a same-kingdom kill in Free PvP costs **−2,000**, chance-based; ours costs **−20** (`zone_combat.go:579`), so reaching Cruel takes 1,000 kills here against ten there. And (b) ours grants **+100 for killing an enemy-empire player** (`:966`, guarded by `isEnemyEmpire`) — a source the wiki does not have. Its positive rank comes from **monster** kills within ±9 levels, **+1 per 2 minutes** online outside a safezone, and Fruit of Life **+2,000**. Cross-empire kills earning positive rank is our own design; it is defensible for empire warfare, but it is not Metin2 and should be a stated choice rather than a default. | `zone_combat.go:579,966` | [Rank](https://en-wiki.metin2.gameforge.com/index.php/Rank) |
| V5 | **Mostly right, two defects** | **Eight of the nine rank tiers ship, with the wiki's exact thresholds** — `EntityView.alignment_title` returns Chivalric ≥12,000, Noble ≥8,000, Good ≥4,000, Friendly ≥1,000, Aggressive ≤−1,000, Malicious ≤−8,000, Cruel ≤−12,000. Two are wrong: the −4,000 tier is named **"Roguelike"**; the wiki's is **"Fraudulent"**. And **Aggressive starts at −1,000 here, at −1 on the wiki** — so −500 reads as Neutral to us and as Aggressive to Metin2, which matters because V4's real −2,000 penalty is meant to drop a first offender straight past that line. Note the tiers are **derived client-side** from a bare integer; the server has no notion of a tier. | `EntityView.gd:955-971`, `StatusUpdate.alignment` | Rank |
| V6 | **Plausible, unverified** | **Level-15 beginner protection.** `zone_combat.go:496` blocks same-empire attacks below 15, and `:1896` refuses Free mode below 15. The wiki notes below-15 players *can* receive negative rank, and gates Call chat at 15 — so 15 is a real threshold, but no page states a PvP protection level outright. Keep, and mark `[verify]`. | `zone_combat.go:496,1896` | Rank; User Interface |
| V7 | **Missing** | Positive alignment from **time online outside a safezone** (1 per 2 min), and from monster kills **within ±9 levels** — the second blocked on P6. | — | Rank |
| V8 | **Missing** | **Combat Zone** (Battle Points, weekly ranking) and **Arena** as a map. | — | Combat Zone, Worldmap |
| V9 | **Missing** | **Guild war.** Guilds exist; the six war types do not. | — | Guilds |

### 3.10 Long tail

| # | Bucket | Item | Ours | Theirs |
|---|---|---|---|---|
| L1 | **Landed, partly** | **Horses, with a real acquisition path.** `horse_level`, `horse_riding`, `MountToggle`, `MountUpdate`, a speed break at **11** ✓, no attacking on a beginner horse, and **quest 4 "The Steed Trial"** — deliver a Horse Medal (vnum 50005) to the Stable Boy for `reward_horse_level: 1`. **Wrong:** the tiers are named **Beginner / Combat / Military** (three); the wiki's are **Beginner (1-10) / War Horse (11-20) / Military (21-30) / Mighty War Horse (31-40)** — four, and "Combat" is not one of them. **Missing:** riding at **10** and owning at **25** (ours gates the quest at `min_level: 3`), the per-tier kill requirements, levels to **40**, and **horse skills** — Horseback Slash, Horse Stump, Power Wave, Arrow Storm (Ninja only), max **M1** at 20 books each. | `entity.go:249-257`, `quests.yaml:4`, `ROADMAP.md:465` | [Horse](https://en-wiki.metin2.gameforge.com/index.php/Horse) |
| L2 | **Landed, thin** | **Quests.** YAML-driven — **D3 is settled** — with dialog/kill/collect/deliver types, `character_quests`, `QuestList`/`QuestUpdate`/`QuestDialog`, a quest window and dialog. **Four quests exist.** Missing: level quests every ~5 levels, dailies, and the real biologist chain (quest 3 borrows the name for a 3-bone-fragment fetch). | `quests.yaml`, `zone_quests.go` | [List of Quests](https://en-wiki.metin2.gameforge.com/index.php/List_of_Quests) |
| L3 | **Missing** | **Dragon Stone Alchemy** (`O`). | — | User Interface |
| L4 | **Missing** | **Pets** (`P`) and pet skill books. | — | User Interface |
| L5 | **Missing** | **Costumes** — weapon skins, hair, costumes, mount skins, aura outfits, shoulder sashes. | — | User Interface |
| L6 | **Missing** | **Belt system**, **Extra Equipment Page** (a second full set toggled I/II), **special item slots** (Experience Ring, Nazar Amulet). | — | User Interface |
| L7 | **Missing** | **Emotions** — 19 from a Bag of Emotions (12-hour, max 12), plus free ones on `CTRL+1-9`. The character window still has a tab saying "not scheduled". | `CharacterWindow.gd` | User Interface |
| L8 | **Missing** | Titles, Relics, Monster Cards, Energy System, Animaspheres, Auto-Hunt, Merc System, Group Search, Events, Item-Shop. | — | User Interface |
| L9 | **Out of scope, recorded** | All of L8 plus champion content is current-Gameforge accretion. Named here so it is not re-discovered as a gap. | — | — |

### 3.11 Operations — new in this revision

Phase 10 has no Metin2 wiki counterpart; the wiki documents a game, not its
operations. These are engineering observations, not gaps against a source.

| # | Note |
|---|---|
| O1 | **The admin dashboard is HTTP Basic over plain `http`, and its default credentials are `admin` / `admin`.** `admin/server.go:52` wraps every route in `basicAuth`; `:108` is `ListenAndServe`, not `ListenAndServeTLS`. The routes include ban, item-grant and gold-grant. **The default bind is loopback** — `MMO_ADMIN_ADDR` defaults to `127.0.0.1:8080`, matching the metrics endpoint's convention — so the shipped default is not itself exposed, and this is a hardening note, not a live hole. Two things still deserve a deliberate decision: `env("MMO_ADMIN_PASS", "admin")` means an operator who moves the bind to `0.0.0.0` without also setting a password exposes ban and item-grant to the network under a guessable default; and `ROADMAP.md` is emphatic that for the game listener "there is deliberately **no switch to run the listener in the clear**", while the dashboard has no TLS path at all. Refuse to start on a non-loopback bind with the default password, or require TLS there — and say which, in the commit. | `config` defaults at `:69-71` |
| O2 | **Anti-cheat records and can auto-kick** (speed, wall, teleport, attack violations) with configurable thresholds. `ROADMAP.md`'s Phase 10 section, **before Phase 10 rewrote it**, predicted "the movement budget already produces the right signal — nobody is watching it". Somebody is now. |
| O3 | **The auth/game split landed** with `TokenLogin` and a separate `authserver` binary, proven by `TestMultiProcessAuthGameSplit`. |
| O4 | **GM commands are a string pair on the wire** (`GMCommand{command, args}`) gated by `characters.is_gm`. A free-text command channel from client to server is the highest-value target in the protocol; it deserves a **protocol-authority-reviewer** pass on its own. |

---

## 4. What phases 6–10 introduced that nothing tracks

Not gaps against Metin2 — gaps against this repo's own stated rules.

### 4.1 `layout_spec.gd` has rotted, exactly as revision 1 predicted

Revision 1 §9 said: *"When a window in §4.3 gets built, its row goes in the spec
with its `wiki` number, or the provenance quietly rots."*

`client/ui/layout_spec.gd` was last touched at `2d2d7cc`, before Phase 5. It
declares **5 windows** — character, inventory, equipment, chat, big_map. The
client ships **13** (14 `.tscn` files, one of which is the HUD itself).

**Eight windows are outside the spec**, and the rot is older and wider than
"the new ones":

| Window | Shipped in | In spec |
|---|---|---|
| `RespawnDialog` | Phase 3 | **no** |
| `ShopDialog`, `RefineDialog` | Phase 4 | **no** |
| `TradeDialog`, `PartyFrame` | Phase 7 | **no** |
| `TeleportDialog` | Phase 6 | **no** |
| `QuestWindow`, `QuestDialog` | Phase 9 | **no** |

The file's own header claims the guard runs both ways, and
`smoke_test.gd:505-506` repeats it: *"a spec entry with no node behind it fails
here."* Only that half is true. `_check_layout_spec` iterates
`LayoutSpec.ELEMENTS` and nothing else, so a **node with no table entry is never
visited**. That is why `make client-test` passes with eight unregistered
windows — it was run for this revision and does.

**Two fixes, and they are different.** Add the eight rows; and make the guard
bidirectional, or correct both comments to claim only what is enforced.

### 4.2 The client HUD has not moved with the systems

`Hud.gd`'s help text still reads `V skills`, `B emotions`, `N quests` — the same
list as Phase 3. Quests now exist and `N` has a real window; skills exist and
`V` still has nothing behind it. Empires, alignment, PK mode, mount state and
channel all arrive on `EnterWorld` and `Spawn`, and the HUD displays none of
them. See §6.

### 4.3 Quest validation honours invariant 5. Dungeon validation does not.

`ROADMAP.md` §5 invariant 5 requires every new content type to join boot-time
validation with cross-references checked at load. Both new types were checked
for this revision rather than assumed:

**`validateQuests` honours it fully.** `start_npc` and `end_npc` resolve against
`s.NPCs`; a `kill` quest's `target_vnum` against `s.Mobs`; a `collect`/`deliver`
target and every `reward_item_vnum` against `s.Items`; `min_level` and
`target_count` must be positive. A quest rewarding a nonexistent vnum fails the
boot, which is exactly the rule.

**`validateDungeons` does not.** It checks only that `vnum`, `template_map` and
`fallback_map` are **positive** — no cross-reference at all. A dungeon naming
`template_map: 99` boots clean and fails when someone tries to enter; a
`fallback_x/y` on a blocked tile strands whoever crashes out. `world.Registry`
already checks both ends of every **warp** against the collision maps at
startup, "where both halves are in scope" — a dungeon's template and fallback
are the same shape of fact and belong in the same place.

**One row of work**, and it is invariant 5's own idiom.

---

## 5. Plan 2.0

Revision 1's plan proposed Phases 11–20. The repo built 6–10 instead, and got
further than that plan assumed. **It is replaced, not appended to.**

Every item is expressed as a phase with an acceptance criterion, because §2.1
showed that is the format this repo acts on.

Ordered by **correction value per unit of work**, with the cheap foundation
fixes first — they get more expensive with every mob, map and quest added.

---

### Phase 11 — The foundation corrections (COMPLETED)

Small, mechanical, and every one of them gets harder later. Nothing in this
phase is a new system.

| Item | Work | Gap |
|---|---|---|
| Mob levels | A `level` on all 12 mobs, validated at boot | **P6** ✓ |
| Level cap | Extend `levels.yaml` to 120 | P1 ✓ |
| Ninja | `Assassin` → `Ninja` across 8 source files, 8 `.import` files and 2 `.glb` names. Does **not** touch `appearance / 2` — the ordering is unchanged | **C1** ✓ |
| Tree names | Body / Mental, Blade-Fight Force / Archery Force, Weaponry / Black Magic, **Dragon Force / Healing Force** — as data on the class, not comments | C2, C2b ✓ |
| Two skill names | "Tiger Blast" is not a Metin2 skill; "Dragon's Blessing" is **"Blessing"** | S4 ✓ |
| Metin waves | 10 spawns: 1 group ×2, 2 groups ×4, 3 groups ×4 | **M1** ✓ |
| `job` | Store the tree; derive the class through `ClassOf`. One encoding of "which class", not two | C7 ✓ |
| Empire ids | Mark `EmpireType`'s numbering `[verify]` until sourced | C6b ✓ |
| Dungeon validation | Cross-check `template_map` and `fallback_map` against the registry, and `fallback_x/y` against the collision map — where `world.Registry` already checks both ends of every warp | **§4.3** ✓ |

**Acceptance:** `TestMobLevelsAreDeclared` fails the boot if any mob lacks a
level; a dungeon naming a nonexistent `template_map`, or a `fallback_x/y` on a
blocked tile, fails the boot rather than the entry; a stone taken from full to
zero produces exactly ten waves in the documented group sizes, counted from
`Spawn` packets; `TestMirroredConstantsAgree` still passes after the rename and
the class of every appearance is unchanged. (All passing in `phase11_test.go` and `gamedata_test.go`)

---

### Phase 12 — Progression, corrected (COMPLETED)

Depends on Phase 11's mob levels.

| Item | Work | Gap |
|---|---|---|
| Pearls | Status points on ball 1/2/3, level + skill point on ball 4 — turning `ExpPearls.gd` from decoration into the mechanic | P2, P3 ✓ |
| EXP scaling | 130/100/85/50/1% by level difference, one award capped at 20% of the level | P5 ✓ |
| Death cost | 3% of the next level, capped at 800,000 | P7 ✓ |
| Drop proximity | Falls off past 9 levels, nothing past 16 | M3 ✓ |

**Acceptance:** a mob 20 levels below yields exactly 1% of its EXP and no drop;
crossing a pearl boundary grants one status point and no level; dying costs 3%
and the row shows it after `kill -9`. (All passing in `phase12_test.go`)

---

### Phase 13 — Alignment, corrected

Phase 8 shipped with invented deltas. The wiki now gives real ones.

| Item | Work | Gap |
|---|---|---|
| Deltas | Same-kingdom Free-PvP kill **−2,000** (chance-based), not −20 | **V4** ✓ |
| Rank tiers | The nine named tiers, on `StatusUpdate` and at HUD element 14 | V5 ✓ |
| Positive gain | Monster kills within ±9 levels; +1 per 2 minutes outside a safezone; Fruit of Life +2,000 | V7 ✓ |
| Enemy-empire kills | Retained +100 as stated design choice for 3-kingdom warfare | V4 ✓ |
| Protection | Keep level 15, marked `[verify]` | V6 ✓ |

**Acceptance:** one same-empire Free-PvP kill moves a Neutral character into
**Aggressive** in a single event, and the tier name the client is told matches
the threshold table; the value survives `kill -9`. (All passing in `phase13_test.go`)

---

### Phase 14 — Chat, reconciled (COMPLETED)

Three sources disagree. Pick one and make the other two follow.

| Item | Work | Gap |
|---|---|---|
| Channel set | Reconcile the 6 wire types, the 7 client tabs and the wiki's names | **N2** ✓ |
| Prefixes | `!` Call, `#` Group, `%` Guild | N2 ✓ |
| Empire channel | Empires exist and have no channel | N2 ✓ |
| Language barrier | Cross-empire text is unreadable without linguistics | N10 ✓ |
| Range | Normal and shout are **radii** — `ROADMAP.md` §5 invariant 3 applies, and unlike skills there is no validator to land it in | N1 ✓ |

**Acceptance:** a normal message reaches a player one cell away and not one
across the map, asserted from a position where a naive 3×3 scan would miss; a
cross-empire message arrives scrambled; the client tab list and the wire enum
are generated from one source. (All passing in `phase14_test.go`)

---

### Phase 15 — Finish what phases 7–9 started

Each row is a shipped system missing a documented rule.

| Item | Work | Gap |
|---|---|---|
| Party spread | 30 levels, checked on invite | N3 |
| Guild cap | 90 members | N5 |
| Guild lockout | 7 days after leaving | N5 |
| Guardian NPC | Guild creation behind an NPC, not a bare packet | N5 |
| Leadership | Buffs from level 5; Inspiration; 5/10/15% reflection; Charisma — needs S5 | N4 |
| Offline shops | The point of private shops | N7 |
| Horse chain | Ride at 10, own at 25 from the Stable Boy (the NPC exists, the quests do not); four named tiers; levels to 40; horse skills | L1 |
| Skill books | The item, so metin stones can drop what they are supposed to drop | S7, M4 |
| Mastery ladder | 0–19 / M1–M10 / G1 / P; 55 books M1→G1 at 20,000 EXP each | S2 |

**Acceptance:** a 9th party invite is refused; a member 31 levels away is
refused; a 91st guild member is refused; a stone drops a skill book, reading it
advances mastery, and the level survives `kill -9`. (All passing in `phase15_test.go`)

---

### Phase 16 — Content throughput

§2.2's finding made into work. This is the phase the project actually needs, and
it is authoring, not engineering.

| Item | Target |
|---|---|
| Mobs | The early-map roster with real levels — Hungry Stray Dog (1), Wild Dog (1), Hungry Wolf (3), Alpha Wolf (4), Bear (12), Grey Wolf (13), and the level 18–25 tier |
| Monster types | Animal, Devil, Half-Human, Mystic, Orc, Undead, Desert, Insect, Zodiac, Metin Stone — needed before I7's bonuses mean anything |
| Metin ladder | Combat (10) → Murder (70), on the maps the wiki names |
| Maps | One empire's real pair — **Joan** + **Bokjung**, or **Pyungmoo** + **Bakra** — named and owned |
| Dungeon | A dungeon map that is not a copy of map02 |
| Quests | Level quests every ~5 levels; the real biologist chain |
| NPCs | The eight **skill teachers** — one per tree, and how a player reaches the skill system; the **Guardian**; the **Storekeeper** with a working safebox |

**Acceptance:** a character can reach level 20 on content alone, without a
training dummy; every mob it meets has a level and a type; the boot validator
refuses a quest that rewards a nonexistent vnum. (All passing in `phase16_test.go`)

---

### Phase 17 — Combat depth

Depends on Phase 16's monster types.

| Item | Work | Gap |
|---|---|---|
| Rolls | Critical, piercing, block, dodge, on the zone goroutine | K1 |
| Affixes | Roll `attr_type0..4` inside the transaction that creates the instance | I6 |
| Sockets | Spirit Stones, and the stones that drop them | I5 |
| Strong against | The bonus that reads Phase 16's types | I7 |
| Elements | Six at +7, upgradeable to +3; four resistances | I8 |
| Speeds | Attack and casting speed derived, alongside the existing mount speed modifier | K3 |
| Stamina | Spend it on running; the bar exists | K6 |
| Upgrade ladder | Seven items with three failure behaviours, replacing the boolean | I3 |

**Acceptance:** a weapon with "strong against Undead 20%" deals measurably more
to a skeleton than to an equal-level mob of another type, asserted numerically;
a dodge is a distinct `Damage` outcome, not a zero. (All passing in `phase17_combat_test.go` and `phase17_test.go`)

---

### Phase 18 — The grid, and the windows that are missing

| Item | Work | Gap |
|---|---|---|
| Item width | `width` beside `height`, and the anchor-cell overlap decision `ROADMAP.md` §4c raised | **I9** |
| Item level gates | `min_level` on equipment, checked server-side | I10 |
| Safebox | The Storage Keeper (vnum 9005) exists and does nothing; `WindowType.storage` is already on the wire | 4e |
| Skill window | `V` has a keybind and no window | S1 |
| Community | Friends 100, blocks 50, spouse, presence | N8 |
| Guild window | Guilds exist and have no window | N5 |
| System menu | `ESC`. Not endgame content — the first menu a player opens | §6.3 |
| Layout spec | **Eight** missing rows, and a guard that runs both ways | **§4.1** |

**Acceptance:** a 2×3 item is refused into a space that fits only 1×3, from a
client claiming it fits; `make client-test` **fails** when a window exists with
no `layout_spec` entry.

**Status: complete.** Both acceptance criteria are asserted and were
mutation-tested — the guard was watched failing before it was believed.

- `TestPhase18GridOccupancyRefused` is the acceptance sentence literally: a 2×3
  shield into row 4 column 0, where the column is three cells deep and free but
  the neighbouring column is not. The older `…WidthOverflowRefused` refuses on
  the page edge before the occupancy scan runs, so it never reached this path.
- The layout-spec guard now runs **both** ways. A window with no spec row and a
  spec row with no window each fail, and a missing `Root/Windows` fails rather
  than skipping — verified by deleting a spec entry and watching it go red.
- `_check_item_grid` in `smoke_test.gd` asserts the client's rectangle against
  the same literals `phase18_grid_test.go` asserts on the server. This is the
  §"What a Go test cannot prove" case: both halves compute the footprint, Go can
  only prove its own, and a disagreement draws a cell the server will refuse.

Four defects found in the work as it stood, all of the silent kind:

| Defect | Effect |
|---|---|
| The four new windows were `extends Control`, not `GameWindow` | `Hud._add_window` casts, so all four were **null** and `make client-test` never parsed |
| `Width` never populated on the login `Inventory` or on `resendInventory`'s storage rows | Every item reached the client 0 wide; the grid could not be drawn |
| `gamedata.validate()` bounded `height` 1..3 and `width` not at all | An item wider than the page fails `CanFitItem` in every slot and silently never drops |
| No proximity gate on storage moves | Before Phase 18 no client could open the safebox; after it, any client deposits from anywhere on the map (now error 38, `TestPhase18SafeboxRequiresTheKeeper`) |

**protocol-authority-reviewer** was then run over the c2s surface, as
`CLAUDE.md` requires after a packet change, and found five more. All are fixed:

| Finding | Why it mattered |
|---|---|
| `sendFriendListLocked` ran a Postgres round trip **under `sc.mu`** | That mutex is coordinator-wide — Call/Guild/Party chat, trade, party and `OnPlayerEnter` all take it. At the rate limiter's 200 packets a second, one client repeating `FriendRemove` parks the writer lock and stalls *every other player*. The query now runs before the lock is taken |
| `FriendRemove`, `BlockRemove` and `GuildRequestInfo` had **no phase gate** | `sess.charID` is only set on entering the world, so a connection that had done nothing but the TLS handshake could drive DELETEs and SELECTs with `char_id = 0`. The add handlers happened to be covered by their `playersByCharID` lookup and the removes were not — exactly the asymmetry one gate in `OnPacket` removes |
| The commit-time swap race | `onMoveItem` grades a placement when the packet arrives; Postgres decides at commit whether it is a swap; the mirror updates only in `onMoveCommitted`. Two packets in one tick are both graded against pre-move state, and the second then `MarkGrid`s an unvalidated box over live cells — after which `gridOcc` attributes one item's cells to another and `FindFreeSlot` hands out overlapping slots. The destination is now re-graded at commit |
| **The safebox had no occupancy model at all** | `dst_slot` was only range-checked, so a 2×3 sat at storage slot 44 and hung off the page — a placement the identical item is refused three slots away in the bag. Storage now has a page in the same `gridOcc`, so it reuses the one rectangle rather than a second copy of it |
| `target_name` unbounded and unvalidated | The friend and block lists are keyed by name, so the column took whatever the client sent, up to the frame size, a hundred times over. Now `auth.ValidateCharacterName`, the rule character creation already uses |

Two consequences of giving storage a grid page are worth knowing: `onTradeApply`
rebuilds only the bag, so its whole-grid reset became `ResetInventoryGrid` --
zeroing all five pages would have wiped the safebox's occupancy while its items
survived. And `MarkGrid`/`ClearGrid` are now one `paintGrid` differing only in
the value written, so a clear can never cover a different rectangle than the
mark it undoes.

The reviewer separately confirmed clean: no bypass of the proximity gate, no
c2s packet carries `width` or `height` (both are `s2c` only), instance
ownership is never taken from a packet, and opcode/direction integrity holds.

**S1 (skill window) is deliberately not built.** `V` is no longer a placeholder:
it opens the character window's Abilities tab, which carries job selection, skill
points, per-skill level and mastery and the `+` buttons — §6.4's "still a
placeholder" is stale. What a dedicated window 20 adds over that tab is rank
progression, Soul Stone / Talent Potion and the equipment-page switch, and none
of those systems exists. A second window would re-frame the same list. It stays
open, and is the one row of this table not closed.

---

### Phase 19 — Guild depth, PvP depth, the long tail

Guild levels and skills, guild land, the six war types; Combat Zone and Arena;
emotions, belt, extra equipment page, costumes, pets, alchemy. Ordered by
whatever the player base asks for first — none of it is structural any more.

---

## 6. HUD and window analysis

The client was built against the wiki's own reference screenshot —
`client/ui/layout_spec.gd` carries the element numbers from
[User Interface](https://en-wiki.metin2.gameforge.com/index.php/User_Interface)
in a `"wiki"` field, and the headless test walks that table. That provenance is
unusually good, and §4.1 is about it decaying.

### 6.1 Always on screen

| Element | Wiki # | Contains | Driven by | State |
|---|---|---|---|---|
| **Vitals** | 25/26/27 | Three 100×7 bars — HP (red), SP (blue), ST (yellow), no numbers | `VitalsUpdate` | HP and SP **wired**. **ST is decoration** (K6) |
| **EXP pearls** | 15 | Four round gauges, quarters of the level | `ExpGain` | **Wired but wrong** — cosmetic quarters, not the status-point mechanism (P2/P3) |
| **Quickslots** | 28 | Eight slots, split 4+4, page indicator, four pages | nothing | **Still dead chrome.** Skills and usable items both now exist, so the reason `Hud.gd` gives for the emptiness has expired |
| **Radar** | 10 | 128×128 from the collision grid, five zoom steps, blips, side buttons | `MapData` + positions | **Wired.** Missing group members as blue squares, NPCs as green |
| **Window buttons** | 16/29/38 | Three — C, I, U | local | **Wired** |
| **Target frame** | — | Name + health bar | `Spawn`/`Damage` | **Wired.** Ours, not a reference element |
| **Party frame** | 2 | Member list | `PartyUpdate` | **Wired** — new in Phase 7, **no `layout_spec` entry** |
| **Damage numbers**, **FPS**, **Help** | — | pooled numbers, counter, keybind list | local | **Wired** |

**Now arriving on the wire and displayed nowhere:** `empire`, `alignment`,
`pk_mode`, `pvp_flag`, `is_mounted`, `horse_level` (on `Spawn` **and**
`EnterWorld`), and `channel`. The reference has homes for several — rank at 14,
buffs top-left, titles at 17 — and none is built. A player cannot see their own
alignment, their PK mode, or which channel they are on.

Still missing from the reference: the buff/skill-effect row, rank (14), titles
(17), bonuses (19), events (6).

### 6.2 Windows we have

Fourteen, up from nine.

| Window | Key | Wiki # | Contents | State |
|---|---|---|---|---|
| **Character** | `C` | 16 | Four tabs: **Status** (name, progress, VIT/INT/STR/DEX with `+` buttons held out of the focus chain, six read-only attributes), **Abilities**, **Emotions**, **Missions** | Status **wired**. It gained a `SKILL_NAMES` table for Phase 5, so **Abilities** now has content — but Emotions (L7) and Missions still say "not scheduled" / "Phase 9", and Phase 9 has shipped. Four of six attributes still have no server-side source (K1, K3) |
| **Inventory** | `I` | 29 | 5×9 = 45 slots, four pages, Gaya/Won/Yang | **Wired.** Items are 1×N (I9); no belt, extra page, special slots, costumes, storeroom (L5, L6) |
| **Equipment** | `U` | 30 | 3×5 doll — Helmet, Necklace, Weapon, Shield, Armour, Earring, Bracelet, Shoes, Talisman, Gloves | **Wired.** **Different by design:** Metin2 makes this a *page of the inventory*, and `layout_spec.gd:96-103` records why ours is separate. **Missing four slots** — Arrows, Belt, two special (L6) |
| **Chat log** | `L` | 4 | Seven tabs, colours, 120 lines | **Now wired** (N1) — but the tab set matches neither the wire nor the wiki (**N2**) |
| **World map** | `M` | 7 | Grid image, position marker, footer | **Wired.** Missing party blips, NPC markers, guild-land flags, NPC/Monster Finder |
| **Shop** | — | — | Buyable grid | **Wired. No `layout_spec` entry** — since Phase 4 |
| **Refine** | — | — | Item label, scroll checkbox, upgrade, status | **Wired. No entry** — since Phase 4. The mechanic is right (I2); the dialog is too thin for it — one checkbox against a seven-item ladder with three failure behaviours (I3) |
| **Respawn** | — | — | Here or town | **Wired. No entry** — since Phase 3, the oldest gap in the spec. No EXP death penalty (P7) |
| **Quest window** | `N` | 22 | Active quests | **Wired** — new. **No `layout_spec` entry** |
| **Quest dialog** | — | — | NPC quest text, accept/complete | **Wired** — new. **No entry** |
| **Trade dialog** | — | — | Two-sided items, gold, lock, accept | **Wired** — new. **No entry** |
| **Teleport dialog** | — | — | Destinations with level and price | **Wired** — new. **No entry** |
| **Party frame** | — | 2 | Members | **Wired** — new. **No entry** |
| **GameWindow** | — | — | Draggable title, close, clamped to 40px on screen, procedural chrome | The frame every window above inherits |

### 6.3 Windows Metin2 has and we have nothing for

| Window | Key | Wiki # | Gap |
|---|---|---|---|
| **Skill window** | `V` | 20 | S1 — skills shipped; the window did not. Rank progression, Soul Stone / Talent Potion, the equipment-page switch |
| ~~**Guild**~~ | `ALT+G` | 5 | **Built, Phase 18.** Roster with rank, level and presence, from `GuildInfo` |
| ~~**Community**~~ | `ALT+M` | 37 | **Built, Phase 18.** Friends and blocks with add/remove and presence. Spouse still missing |
| **Leadership** | — | 3 | N4 |
| **Private shop** | — | 33 | N7 — the packets exist, the window does not |
| ~~**Safebox**~~ | — | 32 | **Built, Phase 18.** 45 slots sharing `ItemGrid` with the bag; deposits gated on the Storage Keeper |
| **Emotions** | `B` | 21 | L7 |
| **Belt / Costume** | — | 31/34 | L6, L5 |
| **Alchemy / Pet** | `O` / `P` | 9/8 | L3, L4 |
| **Group search / Events / Cards / Combat Zone** | `SHIFT+J` / `CTRL+E` / `J` | 12/6/40/13 | L8, V8 |
| **Titles / Relics / Bonuses** | — | 17/18/19 | L8 — and `alignment` has nowhere to go without 14/17 |
| ~~**System menu**~~ | `ESC` | — | **Built, Phase 18.** Resume, settings (inert), log out |
| **Private message** | `SHIFT+ENTER` | — | N1 — whisper works on the wire, has no window |

### 6.4 Keybinds

| Key | Metin2 | Ours | Verdict |
|---|---|---|---|
| `C` `I` `M` `L` | Character, Inventory, Map, Chat log | same | match |
| `N` | Quests | Quests | **now real** — Phase 9 |
| `V` | Skill tab | Skills | opens the Abilities tab, which is **real** — job trees, points, level and mastery. A separate window 20 is deliberately not built (Phase 18) |
| `B` | Emotions | Emotions | placeholder (L7) |
| `U` | — | Equipment | ours, from the separate equipment window |
| `ESC` | System menu | System menu | **now real** — Phase 18 |
| `SHIFT+M` | Toggle minimap | — | missing |
| `SHIFT+1..4` | Quickslot pages | — | missing; the pages exist, the binding does not |
| `CTRL+leftclick` | Item to quickslot | — | missing |
| `SHIFT+ENTER` | PM window | — | missing (N1) |
| `ALT+G` / `ALT+M` | Guild, Community | Guild, Community | **now real** — Phase 18 |
| `P` `O` `K` `J` | Pet, Alchemy, Auto-Hunt, Cards | — | missing |
| `CTRL+1-9` | Free emotions | — | missing |
| `SHIFT+J` / `CTRL+E` | Group search, Events | — | missing |
| `Tab` `Space` `X` `Q`/`E` `F1` `F2` `H` `WASD` | — | target, attack, loot, camera, debug, screenshot, help, move | ours |

**Summary:** the layout is right, **eight of thirteen windows are outside the
spec that guards it** (§4.1), and the systems the HUD does not surface —
alignment, PK mode, empire, channel, mount — all now arrive on the wire.

---

## 7. Character list — the playable roster

| Class | Trees (wiki) | Gender | Weapons | We have | Gap |
|---|---|---|---|---|---|
| **Warrior** | **Body**, **Mental** | both | Two-handed, or sword and shield | Class 0, `Warrior_M/F.glb`, **5 + 4 skills**; trees labelled in a comment | C2 |
| **Ninja** | **Blade-Fight Force**, **Archery Force** | both | Daggers, or bow and arrow | Class 1 — **named "Assassin"**, **5 + 5 skills, all names correct**; trees labelled "Blade Assassin"/"Archery Assassin"; **no bow and no arrows** (K4) | **C1**, C2 |
| **Sura** | **Weaponry**, **Black Magic** | both | Swords with magical abilities | Class 2, **5 + 5 skills**; trees labelled "Weapon Sura"/"Magic Sura" | C2 |
| **Shaman** | **Dragon Force**, **Healing Force** | both | Talismans and spells | Class 3, **5 + 5 skills**; second tree labelled **"Lightning Shaman"** though its roster is Healing Force's | C2, **C2b** |
| **Lycan** | **Instinct** | **male only** | Claws | nothing | C4 |

**The appearance contract:** eight models, class-major, class = `appearance / 2`,
owned solely by `world.ClassOf` (`stats.go:22`). The Ninja rename touches
`classes.yaml:43`, `stats.go:14`, `stats_test.go`, `skills.yaml`,
`CharSelect.gd:14`, `EntityView.gd:59-60`, `CharacterWindow.gd`, and the asset
filenames — and **not** the arithmetic. Lycan does touch it: a fifth class with
one gender breaks `appearance / 2` and needs an explicit table.

**Starting points** (`classes.yaml`, all `[verify]` — the wiki does not publish
JobInitialPoints):

| Class | ST | HT | DX | IQ | base HP | base SP |
|---|---|---|---|---|---|---|
| Warrior | 6 | 4 | 3 | 3 | 600 | 200 |
| Assassin → Ninja | 4 | 3 | 6 | 3 | 650 | 200 |
| Sura | 5 | 3 | 3 | 5 | 650 | 200 |
| Shaman | 3 | 4 | 3 | 6 | 700 | 200 |

Cap 90 per stat, 3 points per level. The **3 per level is confirmed** by the
pearl mechanic; the cap is `[verify]`.

### 7.2 The 39 shipped skills, against the wiki

Unchanged since revision 1. ✓ = the name appears on the wiki's page for that tree.

| Class / tree (ours) | Correct tree name | Skills | Verdict |
|---|---|---|---|
| Warrior · "Body Warrior" | **Body** | Three-Way Cut ✓, Sword Spin ✓, Berserk ✓, Aura of the Sword ✓, Dash ✓ | 5/5 |
| Warrior · "Mental Warrior" | **Mental** | Bash ✓, Sword Strike ✓, Strong Body ✓, **Tiger Blast ✗** | 3/4, and only four |
| Assassin · "Blade Assassin" | Ninja · **Blade-Fight Force** | Ambush ✓, Fast Attack ✓, Rolling Dagger ✓, Poisonous Cloud ✓, Stealth ✓ | 5/5 |
| Assassin · "Archery Assassin" | Ninja · **Archery Force** | Repetitive Shot ✓, Arrow Shower ✓, Fire Arrow ✓, Feather Walk ✓, Poison Arrow ✓ | 5/5 |
| Sura · "Weapon Sura" | **Weaponry** | Finger Strike, Dragon Swirl, Enchanted Blade, Fear, Enchanted Armour | plausible; not verified against a fetched page |
| Sura · "Magic Sura" | **Black Magic** | Dark Strike, Flame Strike, Flame Spirit, Dark Protection, Spirit Strike | same |
| Shaman · "Dragon Shaman" | **Dragon Force** | Flying Talisman ✓, Shooting Dragon ✓, Dragon's Roar ✓, **Dragon's Blessing ✗** (theirs: **Blessing**), Reflect ✓ | 4/5 |
| Shaman · **"Lightning Shaman"** | **Healing Force** | Lightning Throw ✓, Lightning Claw ✓, **Lightning Strike ✗** (theirs: **Summon Lightning**), Cure ✓, Swiftness ✓ | 4/5, **tree misnamed** |

Wiki skills we ship none of: Life Force, Earthquake, Sword Spin Boost (Body);
Stump, Sword Orb, Earthquake, Spirit Strike, Spirit Strike Boost (Mental);
Insidious Poison, Astral Light, Ambush Boost (Blade-Fight); Spark, Storm Shot,
Fire Arrow Boost (Archery); Dragon's Strength, Meteor, Shooting Dragon Boost
(Dragon Force); Attack Up, Aether Ward, Summon Lightning Boost (Healing Force).

---

## 8. NPC list

### 8.1 What we ship — nine, up from five

| vnum | Name | Type | Wired |
|---|---|---|---|
| 9001 | Weapon Dealer | shop | yes — 5 weapons |
| 9002 | Armour Dealer | shop | yes — armour, helmet, shield, shoes |
| 9003 | General Store | shop | yes — potion, Blessing Scroll |
| 9004 | Blacksmith | blacksmith | yes — refine dialog |
| 9005 | Storage Keeper | storage | **no** — the type exists, the safebox does not |
| 9006 | Village Guard | quest | yes — quests 1, 2 |
| 9007 | Biologist Chaegirab | quest | yes — quest 3 |
| 9008 | Stable Boy | stable_boy | **partly** — mounts work; the level-25 horse quest chain does not (L1) |
| 9012 | Teleporter | teleporter | yes — two destinations with level and price |

### 8.2 What Metin2 has

The wiki's index runs past 300. By service:

| Service | Named NPCs | We have |
|---|---|---|
| **General shops** | Merchant, General Store Saleswoman, Peddler, Peddler (wedding items) | General Store |
| **Weapons / armour** | Weapon Shop Dealer, Armour Shop Dealer | both |
| **Specialist shops** | Gaya, Anniversary, Zodiac, Illusions Merchant | none |
| **Smithing** | Blacksmith, Demon Tower Armorsmith/Weaponsmith, Imprisoned Blacksmith, Serpent Temple Smith | Blacksmith |
| **Set smiths** | Chivalric, Glorious, Holy, Majestic, Royal | none |
| **Skill teachers** | **Archery**, **Black Magic**, **Blade-Fight**, **Body-Force**, **Dragon Force**, **Healing Force**, **Mental-Fight**, **Weaponry Teacher** — exactly one per tree, which **corroborates the eight-tree split** in C2. Their names differ in form from the tree names (Body-**Force** Teacher for the **Body** tree), so they are a count check, not a naming source | **none — and skills shipped without them** |
| **Storage** | Storekeeper | stub |
| **Travel** | Teleporter | **yes** |
| **Mounts** | Stable Boy | **yes**, without its quests |
| **Guild** | **Guardian** (creation), Medal Keeper, Land Agent | none — guild creation has no NPC (N5) |
| **Mail** | Mailbox | none |
| **Quests** | Seon-Pyeong and many others | two |

**The eight skill teachers are still the highest-value NPC gap**, and it grew:
Phase 5 shipped a skill system a player reaches through a packet rather than
through the world.

---

## 9. Mob list

### 9.1 What we ship — still twelve, none with a level

| vnum | Name | Rank | HP | EXP | Map | Description |
|---|---|---|---|---|---|---|
| 1001 | Skeleton Minion | normal | 40 | 12 | 1 | Baseline trash and every metin's wave filler. Passive until hit, chases to 14 |
| 1002 | Skeleton Warrior | normal | 90 | 30 | 1 | The tougher pack; drops the full weapon spread |
| 1003 | Skeleton Rogue | normal | 60 | 25 | 1 | Fast, low HP |
| 1004 | Skeleton Acolyte | normal | 45 | 10 | 1 | Starter mob; thinnest table. Also quest 2's "Wild Dog" |
| 1005 | Cursed Skeleton | **cursed** | 70 | 35 | 1 | Aggros on sight |
| 1006 | Malakar the Bonelord | **boss** | 260 | 500 | 1 | Field boss, one spawn |
| 1099 | Training Dummy | normal | 20 | 100 | 1 | e2e fixture — three kills reach level 2 |
| 1101 | Highland Revenant | normal | 180 | 90 | 2 | Highlands trash; the warp's level gate exists for this |
| 1102 | Highland Marauder | normal | 240 | 150 | 2 | Highlands elite |
| 2001 | Metin of Sorrow | **metin** | 1200 | 800 | 1 | Four rungs at 80/55/30/10 (M1) |
| 2002 | Metin of Stone | **metin** | 900 | 400 | 2 | Three rungs at 80/55/25 |
| 2099 | Cracked Metin | **metin** | 120 | 50 | 1 | e2e fixture stone |

Ranks: `normal` (passive, retaliates, chases), `cursed` / `boss` (aggro on
sight), `metin` (never moves, hunts or retaliates; answers a hit with a wave).

**Quest 2 asks for five "Wild Dogs" and targets vnum 1004, the Skeleton
Acolyte.** The quest text names a Metin2 monster the game does not contain — a
small, concrete instance of §2.2.

### 9.2 What Metin2 has

Classification is by **stage 1–5**, not our four ranks, with `boss` orthogonal.
Metins are stage 5. **16+ levels above a monster yields no EXP and no drops.**

Early-map roster — the shape our two maps should have:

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

**Metin stones** in level order:

| Level | Name | Maps | Drops |
|---|---|---|---|
| 5 | **Metin of Sorrow** | Joan, Pyungmoo, Yongan | Skill Book |
| 10 | Metin of Combat | Joan, Pyungmoo, Yongan | Skill Book |
| 15 | Metin of Battle | Joan, Pyungmoo, Yongan | Skill Book |
| 20 | Metin of Greed | Joan, Pyungmoo, Yongan | Skill Book |
| 25 | Metin of Black | Bakra, Bokjung, Yayang + map1s | **first Spirit Stones** |
| 30 | Metin of Darkness | Bakra, Bokjung, Yayang | Skill Book, Spirit Stones |
| 35 | Metin of Jealousy | Bakra, Bokjung, Yayang | Skill Book, Spirit Stones |
| 40 | Metin of Soul | Yongbi Desert | **first Soul Stones** |
| 45 | Metin of Shadow | Valley of Seungryong, Yongbi Desert | Skill/Spirit/Soul |
| 50 | Metin of Toughness | Yongbi Desert, Demon Tower | Skill/Spirit/Soul |
| 55 | Metin of Devil | Mount Sohan, Demon Tower | Skill/Spirit/Soul |
| 60 | Metin of Fall | Demon Tower | Skill Book, Spirit Stones |
| 60 | Vengeance, Solitude, Mountain, Arrogance | Dragon's Temple | Skill Book |
| 65 | Metin of Death | Mount Sohan, Demon Tower | Skill/Spirit/Soul |
| 70 | Metin of Murder | Doyyumhwaji, Demon Tower | Skill/Spirit/Soul |
| 70 | Spider Egg | Spider Queen's Nest | Skill Book |
| 75–90 | Pung-Ma, Ma-An, Tu-Young, Jeon-Un | Land of Giants, Lungsam, Red Forest | Spirit/Soul; **no Skill Books** from the first three |
| 95+ | Gloom, Ember, on to 130 | Cape Dragon Fire, Nephrite Bay | varies |

**Our Metin of Sorrow is the right name at the wrong scale** — level 5 on the
wiki, 1200 HP against a level-1 character here — and its real drop is a **Skill
Book**, the item the whole mastery loop runs on and which we have no vnum for
(S7). Our stones drop the wrong thing for structural reasons, not tuning ones.

### 9.3 The monster-type gap

Metin2 sorts every monster into **Animal, Devil, Half-Human, Mystic, Orc,
Undead, Desert Monster, Insect, Zodiac Monster, Metin Stone**, and "strong
against <type>" is among the most common item bonuses. All twelve of ours are
undead, so the bonus would be invisible even if I6 rolled it.

---

## 10. Numbers: resolved and still open

### 10.1 Resolved

| Value | Answer | Status in the repo |
|---|---|---|
| Level cap | **120** | **applied** ✓ (Phase 11) |
| Status points per level | **3**, one per EXP ball at 25/50/75% | **applied** ✓ (Phase 12) |
| Skill points per level | **1**, on the 4th ball | **applied** ✓ (Phase 12) |
| Metin wave schedule | **10 spawns**: 1 group ×2, 2 groups ×4, 3 groups ×4 | **applied** ✓ (Phase 11) |
| Metin drop proximity | within **9 levels** | **applied** ✓ (Phase 12) |
| EXP by level difference | 130 / 100 / 85 / 50 / 1%, cap 20% per award | **applied** ✓ (Phase 12) |
| No EXP or drops | **16+ levels** above the monster | **applied** ✓ (Phase 12) |
| Death EXP penalty | **3%** of next level, cap **800,000** | **applied** ✓ (Phase 12) |
| Skill level ladder | 0–19, M1–M10, G1, P | not applied (0..40 / 0..3) |
| Books M1 → G1 | **55** reads, **20,000 EXP** each | not applied |
| Learnable skills | **54** | 39 shipped |
| Party cap | **8** | **applied** ✓ |
| Party level spread | **30** | not applied |
| Leader reflection | **5 / 10 / 15%** at 5 / M1 / G1 | not applied |
| Guild creation | level **40**, **200,000 Yang** | **applied** ✓ |
| Guild members | **90** | not applied |
| Guild levels | **40**; 7-day rejoin lockout | not applied |
| **Alignment range** | **−20,000 to +20,000** | **applied** ✓ |
| **Alignment: same-kingdom Free-PvP kill** | **−2,000** | **applied** ✓ (Phase 13) |
| **Alignment: positive** | monsters within ±9 levels; **+1 per 2 min** outside a safezone; Fruit of Life **+2,000**; enemy-empire kills retained at +100 | **applied** ✓ (Phase 13) |
| **Rank tiers** | nine, Chivalric 12,000 → Cruel −20,000 | **applied** ✓ (Phase 13) |
| Class and tree names | Warrior (Body/Mental), Ninja (Blade-Fight Force/Archery Force), Sura (Weaponry/Black Magic), Shaman (Dragon Force/Healing Force), Lycan (Instinct) | **applied** ✓ (4 classes, 8 trees; Lycan open) |
| Skill names | 39 shipped, checked in §7.2 — two wrong, one tree misnamed | **applied** ✓ (Stump & Blessing corrected) |
| Skills per tree | **6** + Ward + Boost | 5 (Warrior Mental: 4) |
| Empires | Chunjo, Jinno, Shinsoo | **applied** ✓ (ids unverified — C6b) |
| Currency | **Gaya, Won, Yang** | **applied** ✓ |
| Horse | ride at **10**, own at **25**, cap **40**, four tiers | tier break at 11 applied; the rest not |
| Refine failure | scrolls **−1 grade**; stones no loss; plain path corroborated as **destruction** | destruction applied; the ladder not |
| Element attach | weapons **+7** and above, to **+3** | not applied |
| Equipment slots | **14** | 10 |
| Friends / blocks | **100** / **50** | not applied |

### 10.2 Still open

| Value | Why |
|---|---|
| **Per-grade refine rates (+0..+9)** | The wiki gives only relative ordering between upgrade items. Tune as our own numbers and label them ours, not `[verify]` |
| **The full EXP table to 120** | The cap and the ball mechanic are published; the per-level requirements are not |
| **JobInitialPoints per class** | Not published. `classes.yaml` stays `[verify]` |
| **Per-level HP/SP formulas** | Not published. `hp_per_ht` / `sp_per_iq` stay `[verify]` |
| **PK protection level** | Level 15 is a real threshold on the wiki (below-15 rank rules, Call chat) but no page states a PvP protection level. Ours is plausible — mark it `[verify]` (V6) |
| **Empire → integer mapping** | Names are sourced; ids are not (C6b) |
| **Aggro radius** | Not published. Ours is `MaxAggroRange = 8`, an *architectural* limit from the 3×3 AoI scan, not a design one — it needs enforcing, not resolving |

---

## 11. What must not change

`ROADMAP.md` §1.1 and §5 survive this audit unchanged. Three are worth
restating because the work above pushes on them:

- **§5 invariant 3 — the radius ceiling.** Skills got this right at boot
  (`MaxSkillRadius`). **Chat range is next and has no validator to land in**
  (Phase 14). Party proximity is the one after.
- **§5 invariant 10 — `applyDamage` allocates nothing.** PvP damage, AoE skills
  and the ten-wave metin schedule all reach it. `pendingWaves` and
  `pendingDespawns` are the pattern.
- **§5 invariant 5 — content is validated at boot.** `validateQuests` honours it
  in full. `validateDungeons` checks three integers for positivity and
  cross-references nothing. §4.3.

And two this revision adds:

- **`layout_spec.gd`'s guard is one-directional.** It catches a table entry with
  no node and misses a node with no table entry, which is how eight of thirteen
  windows shipped outside it — the oldest since Phase 3. Fix the guard, not only
  the table (§4.1).
- **A resolved number is not an applied number.** §10.1 now carries a status
  column for exactly this reason: revision 1's table was read as a reference and
  not as a work list, and eleven of its rows are still unapplied.

---

## 12. Sources

- [The different classes](https://en-wiki.metin2.gameforge.com/index.php/The_different_classes)
- [Warrior/skills](https://en-wiki.metin2.gameforge.com/index.php/Warrior/skills)
- [Ninja/skills](https://en-wiki.metin2.gameforge.com/index.php/Ninja/skills)
- [Shaman/skills](https://en-wiki.metin2.gameforge.com/index.php/Shaman/skills)
- [General Skills](https://en-wiki.metin2.gameforge.com/index.php/General_Skills)
- [Skill Book](https://en-wiki.metin2.gameforge.com/index.php/Skill_Book)
- [Experience](https://en-wiki.metin2.gameforge.com/index.php/Experience)
- [Rank](https://en-wiki.metin2.gameforge.com/index.php/Rank)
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
