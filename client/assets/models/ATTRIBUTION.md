# Asset provenance

Two sources. The **KayKit** packs below are CC0 (Creative Commons Zero, public
domain) and may be used in personal, educational and commercial projects;
crediting is not required by the licence, it is done here anyway. The eight
player bodies are **generated**, not third-party, and are covered separately at
the end.

## KayKit Character Pack: Adventurers (1.0)

Created and distributed by **Kay Lousberg** — https://www.kaylousberg.com
Source: https://github.com/KayKit-Game-Assets/KayKit-Character-Pack-Adventures-1.0
Licence: CC0 — see `KayKit-LICENSE.txt`

- `characters/Knight.glb`, `Rogue.glb`, `Mage.glb`, `Barbarian.glb` — used as
  NPCs (`EntityView.NPC_MODELS`), each rigged with the full ~76-clip animation
  set. They were the four player appearances before the eight class-gender
  bodies below replaced them.
- `characters/*_texture.png` — their atlases.
- `weapons/sword_1handed`, `axe_2handed`, `dagger`, `staff`, `crossbow_1handed`
  (`.gltf` + `.bin`) — attached to the rig's `handslot.r` bone.
- `weapons/*_texture.png` — copies of the character atlases, which the weapon
  glTFs reference by relative path.

## KayKit Character Pack: Skeletons (1.0)

Created and distributed by **Kay Lousberg** — https://www.kaylousberg.com
Source: https://github.com/KayKit-Game-Assets/KayKit-Character-Pack-Skeletons-1.0
Licence: CC0 — see `KayKit-Skeletons-LICENSE.txt`

- `mobs/Skeleton_Minion.glb`, `Skeleton_Warrior.glb`, `Skeleton_Rogue.glb`,
  `Skeleton_Mage.glb` — the mob models, sharing the same rig and animation
  names as the adventurers.
- `mobs/skeleton_texture.png` — their atlas.

## Why these packs

Both packs ship a **weapon-typed animation set** on a shared rig:
`1H_Melee_Attack_Slice_Diagonal`, `2H_Melee_Attack_Chop`, `1H_Ranged_Shoot`,
`Spellcast_Shoot`, `Unarmed_Melee_Attack_Punch_A`, and so on. That is exactly
the feature the client needs, and because every model uses the same clip names,
one lookup table in `EntityView.gd` drives players and mobs alike.

`make check-assets` verifies that every animation name the client asks for is
actually present in every model.

## Generated player bodies

`characters/{Warrior,Ninja,Sura,Shaman}_{M,F}.glb` and their `*_texture_0.jpg`
sidecars are **not third-party assets**. Mesh and texture come from Meshy
text-to-3D, the rig from Meshy's auto-rigger, and all 23 animation clips from
Meshy's animation library; `tools/meshy/` holds the prompts, the clip mapping
and the assembler that produces them, and `tools/meshy/README.md` explains how
to rebuild any of them. Licensing follows Meshy's terms for generated content
under the account that produced them, not CC0.

They replaced eight bodies exported from Metin2 `.blend` files, which were
Webzen/Ymir copyright and never shippable. Nothing of those originals survives
here: not a mesh, not a texture, not a motion curve — only the clip names the
client asks for, the animation roles, and the measured durations.
