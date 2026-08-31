# Metin2-Style 3D Asset Research

To achieve the mid-2000s Korean MMORPG aesthetic (similar to Metin2, Lineage II, or early WoW), the game needs low-to-mid poly 3D models with hand-painted or photo-sourced textures, distinct fantasy armor, and slightly oversized, ornate weapons.

The current MVP uses KayKit CC0 models, which are heavily stylized and cartoon-like. To transition to a Metin2 feel, here is a compilation of free resources, search strategies, and integration advice.

## Free 3D Model Resources

### 1. Sketchfab (CC0 & CC-BY)
Sketchfab is one of the best places to find downloadable, retro-styled 3D assets. You can filter by "Downloadable" to find free models (usually under CC Attribution or CC0).
*   **Search Tags:** `metin2`, `psx`, `ps2`, `low-poly-fantasy`, `retro-rpg`, `hand-painted`
*   **What you'll find:** Many artists create homage pieces to PS1/PS2 era games and old MMOs. You can find characters, swords, glaives, and shields with baked lighting or low-res textures that perfectly match the aesthetic.
*   *Note:* Ensure you check the specific Creative Commons license before using, as most require attribution (CC-BY).

### 2. Itch.io Game Assets
Itch.io has a thriving community of creators making retro/PSX style assets, many of which are free or "pay what you want."
*   **Search Terms:** "PSX 3D character", "Retro 3D weapons", "Low poly fantasy"
*   **Recommended Creators / Keywords:** Look for asset packs mimicking the "retro 3D" or 32-bit era. These often come with blocky meshes and pixelated, low-color textures.

### 3. OpenGameArt.org
A repository specifically for free, open-source game assets. While its 3D section is smaller than its 2D section, it has hidden gems.
*   **Search Terms:** "3D weapon", "low poly knight", "RPG models"
*   **Licenses:** Mostly CC0, CC-BY, and GPL.
*   **What you'll find:** Individual weapons (swords, axes, staves) and basic humanoid models. You may need to do some texture work to unify the art style.

### 4. Quaternius
Quaternius offers large, free, public domain (CC0) 3D asset packs.
*   **Relevant Packs:** "Modular Medieval Knights", "RPG Weapons", "Fantasy Characters".
*   **Aesthetic Note:** Out of the box, these are flat-shaded or use basic palettes. To get a "Metin2" feel, you would need to unwrap them and apply gritty, photo-sourced, or hand-painted textures instead of the default flat colors.

### 5. Mixamo (Adobe)
While Mixamo is primarily an animation tool, it includes a variety of free base characters (e.g., Paladin, Ninja, Vanguard) that have a semi-realistic mid-poly style.
*   **Aesthetic:** More detailed than classic Metin2, but you can downscale the textures and decimate the meshes in Blender to achieve an older look.
*   **Animations:** Mixamo is the best free resource for acquiring MMO-style animations (idles, runs, sword slashes, spell casting).

## Texturing for the Metin2 Aesthetic

The geometry in older MMOs is quite simple; the "look" is almost entirely driven by the textures.
*   **Technique:** Mid-2000s games often used photo-sourcing (taking pictures of real metal, cloth, and skin) mixed with hand-painting, and scaled down to low resolutions (e.g., 256x256 or 512x512) without modern PBR (Physically Based Rendering) materials.
*   **Godot Setup:** In Godot 4, use a `StandardMaterial3D`. Turn **off** roughness and metallic (or set them to basic constant values), and plug the texture directly into the Albedo. For a true retro feel, set the texture filter to `Nearest` or `Nearest Mipmap` to make the pixels sharp.

## Integration & Animation Strategy

The current codebase (e.g., `EntityView.gd`) relies on **a single shared rig** and a shared set of animation clip names across all KayKit models.

If you replace the KayKit models with Metin2-style models, you have two paths:

### Path A: Animation Retargeting (Godot 4)
If you find disparate character models from Sketchfab or Itch, they will all have different rigs.
1.  Use **Godot 4's Skeleton Retargeting** system (BoneMap).
2.  Map the custom model's bones to Godot's standard humanoid profile.
3.  Source a single set of shared animations (e.g., from Mixamo).
4.  Retarget all models to use this one set of Mixamo animations, maintaining the elegant single-table approach in `EntityView.gd`.

### Path B: Re-rigging in Blender (The "KayKit" Approach)
1.  Create or find a base humanoid rig (the "Metin2 Master Rig").
2.  Take all new armor sets, characters, and mobs, and parent/weight-paint them to this exact same rig in Blender.
3.  Export all models with the same bone names and structure.
4.  This perfectly matches the current architecture but requires significant 3D modeling skills.

### Weapon Attachment
In the current project, weapons are attached to the `handslot.r` bone.
When finding free weapons (swords, glaives, fans), simply import them as `.gltf`/`.glb` files without any rig, and attach them via a `BoneAttachment3D` node to your character's right hand bone, just as the current MVP does.
