# Third-party assets

All 3D models in this directory are **CC0** (Creative Commons Zero, public
domain). They may be used in personal, educational and commercial projects.
Crediting is not required by the licence; it is done here anyway.

## KayKit Character Pack: Adventurers (1.0)

Created and distributed by **Kay Lousberg** — https://www.kaylousberg.com
Source: https://github.com/KayKit-Game-Assets/KayKit-Character-Pack-Adventures-1.0
Licence: CC0 — see `KayKit-LICENSE.txt`

- `characters/Knight.glb`, `Rogue.glb`, `Mage.glb`, `Barbarian.glb` — the four
  player appearances, each rigged with the full ~76-clip animation set.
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
