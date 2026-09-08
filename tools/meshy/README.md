# Rebuilding the player characters without Metin2 assets

The eight player bodies in `client/assets/models/characters/` were exported from
Metin2 `.blend` files (see `tools/blender/export_metin2.py`). Those meshes,
textures and motion curves are Webzen/Ymir copyright — fine for local dev, not
shippable. This directory replaces them with generated meshes and
animation-library motion, keeping the **client contract** byte-identical so
nothing in `EntityView.gd`, the server, or the wire protocol changes.

## The contract a replacement model must satisfy

Silent-failure list — every one of these fails without an error at runtime:

| Requirement | Enforced by | Failure if wrong |
|---|---|---|
| filenames `Warrior_M/F`, `Ninja_M/F`, `Sura_M/F`, `Shaman_M/F`.glb | `EntityView.PLAYER_MODELS` | model never loads |
| mesh node names end in `_Body` / `_Head` / `_Hair` | `EntityView._hide_builtin_props` | whole character hidden |
| a bone named `handslot.r` | `EntityView.WEAPON_BONE` | weapon unparented (`push_warning` only) |
| all 23 clip names, or the generic 15 and none of the 8 per-weapon ones | `tools/check_assets.py` | character stands still |
| `Death_A` ends on the settled prone pose | nothing | corpse snaps upright |
| feet at origin, +Y up, faces the KayKit baseline direction | `client/tools/verify_models.gd` | model sunk or backwards |

The class order `[Warrior, Assassin, Sura, Shaman] x [Male, Female]` is the wire
contract for `CreateCharacter.appearance` (0..7). It does not change here — this
is a pure asset swap, no server or schema work.

## What the originals do (measured, not guessed)

`tools/analyze_glb_clips.py` reads the glTF JSON chunk of each `.glb` and prints
every clip with its duration. Duration is load-bearing: `EntityView._play_once`
holds an attack for the clip's own length, so a replacement that is half as long
cuts the swing in half. These are the numbers a rebuild has to hit.

| clip | Warrior_M | Warrior_F | Ninja_M | Ninja_F | Sura_M | Sura_F | Shaman_M | Shaman_F | target |
|---|---|---|---|---|---|---|---|---|---|
| `Idle` | 2.70 | 2.70 | 1.37 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.70** |
| `Unarmed_Idle` | 2.70 | 2.70 | 1.37 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.70** |
| `Walking_A` | 0.83 | 1.03 | 0.97 | 1.03 | 0.83 | 1.03 | 0.83 | 1.03 | **1.00** |
| `Running_A` | 0.70 | 0.77 | 0.70 | 0.63 | 0.70 | 0.70 | 0.70 | 0.70 | **0.70** |
| `Hit_A` | 0.57 | 0.57 | 0.57 | 0.57 | 0.57 | 0.57 | 0.53 | 0.57 | **0.57** |
| `Death_A` | 2.93 | 2.63 | 1.80 | 2.33 | 3.30 | 3.30 | 2.20 | 1.53 | **2.50** |
| `PickUp` | 1.03 | 1.03 | 1.37 | 1.37 | 1.03 | 1.03 | 1.03 | 1.37 | **1.03** |
| `Unarmed_Melee_Attack_Punch_A` | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | **1.03** |
| `1H_Melee_Idle` | 2.03 | 2.70 | 1.53 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.37** |
| `1H_Melee_Run` | 0.70 | 0.77 | 0.57 | 0.63 | 0.70 | 0.70 | 0.70 | 0.70 | **0.70** |
| `1H_Melee_Attack_Slice_Diagonal` | 1.70 | 1.37 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | **1.20** |
| `Dual_Melee_Idle` | 2.03 | 2.70 | 2.03 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.37** |
| `Dual_Melee_Run` | 0.70 | 0.77 | 0.57 | 0.63 | 0.70 | 0.70 | 0.70 | 0.70 | **0.70** |
| `1H_Melee_Attack_Stab` | 1.70 | 1.37 | 1.20 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | **1.10** |
| `2H_Melee_Idle` | 2.70 | 2.70 | 1.53 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.70** |
| `2H_Melee_Run` | 0.70 | 0.77 | 0.57 | 0.63 | 0.70 | 0.70 | 0.70 | 0.70 | **0.70** |
| `2H_Melee_Attack_Chop` | 1.70 | 1.70 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | **1.20** |
| `Spellcast_Idle` | 2.03 | 2.70 | 1.53 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.37** |
| `Spellcast_Run` | 0.70 | 0.77 | 0.57 | 0.63 | 0.70 | 0.70 | 0.70 | 0.70 | **0.70** |
| `Spellcast_Shoot` | 1.70 | 1.37 | 1.03 | 1.03 | 1.03 | 1.03 | 1.37 | 1.37 | **1.20** |
| `1H_Ranged_Aiming` | 2.03 | 2.70 | 1.37 | 1.37 | 2.70 | 2.70 | 2.70 | 1.37 | **2.37** |
| `1H_Ranged_Run` | 0.70 | 0.77 | 0.57 | 0.63 | 0.70 | 0.70 | 0.70 | 0.70 | **0.70** |
| `1H_Ranged_Shoot` | 1.70 | 1.37 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | 1.03 | **1.20** |

Shape of the motion, read off the same dump:

- Every clip animates **rotation and translation** on the root. Locomotion is
  in-place (the game drives position); the translation curves are the pelvis
  bob, not forward travel. Meshy library clips travel — the assembler must zero
  the root's horizontal translation on looping locomotion or characters will
  slide away from their server position.
- Run cycles are uniformly **0.70s**; the per-weapon runs are the same cycle in
  a different upper-body pose. Idles are long (2.0-2.7s) and slow.
- Attacks are 1.0-1.7s. This is why `_play_once` holds for the clip's own
  length rather than a fixed 0.85s.
- The originals carry 76-102 joints, most of them cloth/ponytail chains
  (`Bone_left_*`, `bone_front_*`, `Bip01 Ponytail*`) that nothing in the client
  addresses. A generated rig with a plain humanoid skeleton loses nothing the
  game reads.

## Clip -> Meshy animation-library mapping

The originals' *curves* are not reused — only their role and duration. Each
output clip is a Meshy library action, time-scaled to the target above.
`action_id`s come from the public catalog
(`https://api.meshy.ai/web/public/animations/resources`); they are not a 1..N
range, so they are pinned in `clip_map.json` and never guessed.

## Pipeline

1. `text-to-3d` preview + refine, `pose_mode: "t-pose"`, textured (15 credits/character)
2. `rigging` on the refined task (5 credits/character)
3. `animations` per clip (3 credits each) — generated **once** on the first
   character and copied onto the rest if the auto-rig emits the same joint
   names, which `compare_rigs.py` checks before any fan-out
4. `assemble_character.py` (Blender, headless): merges the per-clip GLBs into
   one file with NLA tracks under the client's clip names, renames meshes to
   `*_Body`/`*_Head`/`*_Hair`, renames the right-hand bone to `handslot.r`,
   time-scales each clip, zeroes locomotion root travel, trims `Death_A`

Verify with `python3 tools/check_assets.py` and
`godot --headless --path client --script res://tools/verify_models.gd`.
