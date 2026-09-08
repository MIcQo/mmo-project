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

The originals' *curves* are not reused, only their role and duration. Each
output clip is a Meshy library action, retimed toward the target above.
`action_id`s come from the public catalog
(`https://api.meshy.ai/web/public/animations/resources`); they are not a 1..N
range, so they are pinned in `clip_map.json` and never guessed. The catalog's
negative ids (`-1` Running, `-2` Walking) are UI defaults that the animation
endpoint rejects with a 400.

**Picking by duration, for free.** A library action retimed by 7x looks wrong
however well its name matches, so each action was chosen for its role *and* for
a native length close to the original's. The catalog's `previewUrl` GIFs are
public, and a GIF's total frame delay matches the real clip length to within 6%
(checked against 23 already-downloaded clips), so the whole library can be
measured with `magick identify -format %T` before a single credit is spent.

| client clip | Meshy action | id | native | shipped | note |
|---|---|---|---|---|---|
| `Idle` | Idle | 0 | 4.03s | 4.03s | native, in-place loop |
| `Unarmed_Idle` | Idle 1 | 11 | 2.37s | 2.37s | native, in-place loop |
| `Walking_A` | Walking Woman | 1 | 1.00s | 1.00s | in-place loop |
| `Running_A` | Run 2 | 14 | 0.77s | 0.70s | in-place loop |
| `Hit_A` | Hit Reaction | 178 | 1.67s | 0.57s | retimed |
| `Death_A` | Dying Backwards | 189 | 2.27s | 2.50s | retimed |
| `PickUp` | Male Bend Over Pick Up | 276 | 7.23s | 1.03s | trim 0-0.45 |
| `Unarmed_Melee_Attack_Punch_A` | Left Hook from Guard | 193 | 1.03s | 1.03s | retimed |
| `1H_Melee_Idle` | Combat Idel | 89 | 1.70s | 1.70s | native, in-place loop |
| `1H_Melee_Run` | Standard Forward Charge | 510 | 0.67s | 0.70s | in-place loop |
| `1H_Melee_Attack_Slice_Diagonal` | Right-hand Sword Slash | 219 | 1.53s | 1.20s | retimed |
| `Dual_Melee_Idle` | Block1 | 138 | 3.50s | 3.50s | native, in-place loop |
| `Dual_Melee_Run` | Run Fast 4 | 532 | 0.70s | 0.70s | in-place loop |
| `1H_Melee_Attack_Stab` | Thrust Slash | 240 | 3.03s | 1.70s | retimed |
| `2H_Melee_Idle` | Idle 10 | 250 | 3.70s | 3.70s | native, in-place loop |
| `2H_Melee_Run` | Run Fast 3 | 530 | 0.80s | 0.70s | in-place loop |
| `2H_Melee_Attack_Chop` | Heavy Hammer Swing | 128 | 1.87s | 1.20s | retimed |
| `Spellcast_Idle` | Idle 6 | 246 | 7.43s | 7.43s | native, in-place loop |
| `Spellcast_Run` | Lean Forward Sprint | 509 | 0.63s | 0.70s | in-place loop |
| `Spellcast_Shoot` | Mage Soell Cast 8 | 137 | 1.40s | 1.20s | retimed |
| `1H_Ranged_Aiming` | Archery Aim with Lateral Scan | 231 | 5.03s | 5.03s | native, in-place loop |
| `1H_Ranged_Run` | Female Bow Charge Left Hand | 514 | 0.53s | 0.70s | in-place loop |
| `1H_Ranged_Shoot` | Archery Shot 1 | 225 | 1.07s | 1.20s | retimed |

Two knobs keep the retime honest. `native` (the idles) keeps the library
duration: an idle loops forever, so its length is pacing rather than contract,
and a calm 4s idle beats the same motion crushed into 2.7s. `trim` cuts a source
to its active window first: `Male Bend Over Pick Up` has the item in hand by 45%
and stands idle for the rest, so trimming turns a 7x speed-up into a 3x one.

One-shots and locomotion cycles are always retimed. `_play_once` blocks
locomotion for a one-shot's whole length, and a run cycle that does not match
movement speed slides the feet.

## Pipeline

```bash
tools/meshy/generate_character.sh Warrior_M     # preview -> refine -> rig (35 credits)
tools/meshy/fetch_animations.sh   Warrior_M     # the 23 clips (3 credits each)
tools/meshy/compare_rigs.sh                     # every rig must be the same skeleton
/Applications/Blender.app/Contents/MacOS/Blender --background --factory-startup \
  --python tools/meshy/assemble_character.py -- \
  --rigged meshy_output/Warrior_M/rigged.glb --anim-dir meshy_output/Warrior_M/anim \
  --map tools/meshy/clip_map.json --name Warrior_M \
  --out client/assets/models/characters/Warrior_M.glb
```

`fetch_animations.sh` only has to run for **one** character. The Meshy auto-rig
is a fixed 24-bone humanoid (`Hips`, `Spine`, `LeftArm` ... `RightHand`) with
identical names *and ordering* for every character, so the same anim directory
assembles all eight; `assemble_character.py` rescales root translation by the
target's hip height. `compare_rigs.sh` is the assertion that this holds. If it
ever fails, the shared clip set is invalid and each character needs its own.

`assemble_character.py` also:

- keeps only the mesh actually bound to the armature (a Meshy rigging result
  ships a stray unskinned `Icosphere` helper) and renames it `<slot>_Body`
- renames `RightHand` to `handslot.r`, patching each action's fcurve data paths
  by hand: Blender only rewrites paths for actions assigned at rename time, and
  these are imported afterwards
- bakes away the 0.01 import scale. Meshy delivers bones in centimetres with a
  0.01 scale on the armature object; Godot honours that on the Skeleton3D, so a
  `BoneAttachment3D` under it would render the weapon at one percent size
- removes net root translation from looping cycles, so a walk animates in place
- exports the base-colour map as JPEG. Meshy's source map is already a JPEG and
  the exporter's AUTO setting re-encodes it as PNG, tripling the file for no
  gain; nothing here needs alpha, unlike the Metin2 bodies' hair cards

Verify with `python3 tools/check_assets.py`,
`godot --headless --path client --script res://tools/verify_models.gd` and
`make client-test`. Facing needs no correction: the generated rigs' toe-vs-ankle
Z sign matches the KayKit baseline.
