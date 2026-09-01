# Headless: turn one Metin2 class-gender .blend into one game-ready .glb.
#
#   Blender --background --factory-startup <in.blend> \
#       --python export_metin2.py -- <out.glb>
#
# What it does:
#   * keeps only the armature + the "novice" starter body + face + one hair,
#     drops the ~100 costume meshes and ~45 spare hairs
#   * renames kept meshes so their names end in a body-part suffix the client's
#     EntityView._hide_builtin_props keeps (_Body / _Head / _Hair)
#   * renames the right-hand equip bone to `handslot.r` (client WEAPON_BONE)
#   * rebuilds the animation set as NLA tracks named with KayKit clip names, so
#     the same EntityView animation tables drive Metin2 and KayKit rigs alike
#   * exports +Y up GLB with embedded textures (the .blend packs them)
#
# Scale and facing are deliberately NOT baked here -- they are tuned live from
# the client via PLAYER_MODEL_SCALE / PLAYER_MODEL_YAW in EntityView.gd.

import bpy
import json
import re
import struct
import sys
import mathutils

# general <action>  ->  one or more KayKit clip names the client asks for.
# Several weapon styles reuse the same Metin2 clip; that is fine as a first
# pass and can be swapped for real per-weapon motions later.
CLIP_MAP = {
    "wait": ["Idle", "Unarmed_Idle", "2H_Melee_Idle", "1H_Ranged_Aiming"],
    "walk": ["Walking_A"],
    "run": ["Running_A"],
    "attack": [
        "1H_Melee_Attack_Slice_Diagonal",
        "1H_Melee_Attack_Stab",
        "Unarmed_Melee_Attack_Punch_A",
        "Spellcast_Shoot",
        "1H_Ranged_Shoot",
    ],
    "attack_1": ["2H_Melee_Attack_Chop"],
    "damage": ["Hit_A"],
    "dead": ["Death_A"],
    "pick_up": ["PickUp"],
}
# If general attack_1 is missing, fall 2H chop back onto general attack.
CLIP_FALLBACK = {"2H_Melee_Attack_Chop": "attack"}

KEEP_SUFFIX = "_Body"   # novice body pieces
FACE_SUFFIX = "_Head"   # face
HAIR_SUFFIX = "_Hair"   # single hair


def die(msg):
    print("EXPORT-ERROR:", msg)
    sys.exit(1)


def patch_glb_alpha(path, name_substrings):
    # The Blender 5.x glTF exporter only ever emits OPAQUE or BLEND once
    # blend_method is gone; there is no knob for MASK. Rewrite the JSON chunk
    # so hair materials use alphaMode MASK + a 0.5 cutoff (crisp, sort-free).
    with open(path, "rb") as f:
        blob = f.read()
    magic, ver, total = struct.unpack("<III", blob[:12])
    assert magic == 0x46546C67, "not a glb"
    off = 12
    chunks = []
    while off < total:
        clen, ctype = struct.unpack("<II", blob[off:off + 8])
        data = blob[off + 8:off + 8 + clen]
        chunks.append([ctype, data])
        off += 8 + clen
    changed = 0
    for c in chunks:
        if c[0] != 0x4E4F534A:  # 'JSON'
            continue
        j = json.loads(c[1])
        for m in j.get("materials", []):
            nm = (m.get("name") or "").lower()
            if any(s in nm for s in name_substrings):
                if m.get("alphaMode") != "MASK":
                    m["alphaMode"] = "MASK"
                    m["alphaCutoff"] = 0.5
                    changed += 1
        nb = json.dumps(j, separators=(",", ":")).encode("utf-8")
        nb += b" " * ((4 - len(nb) % 4) % 4)
        c[1] = nb
    if not changed:
        return
    body = b""
    for ctype, data in chunks:
        body += struct.pack("<II", len(data), ctype) + data
    out = struct.pack("<III", magic, ver, 12 + len(body)) + body
    with open(path, "wb") as f:
        f.write(out)
    print("  alpha-patched materials:", changed)


def out_path():
    argv = sys.argv
    if "--" not in argv:
        die("no -- <out.glb> argument")
    return argv[argv.index("--") + 1:][0]


def the_armature():
    arms = [o for o in bpy.data.objects if o.type == "ARMATURE"]
    if len(arms) != 1:
        die("expected exactly one armature, got %d" % len(arms))
    return arms[0]


def visible_mesh(pred):
    for o in bpy.data.objects:
        if o.type == "MESH" and not o.hide_get() and pred(o.name):
            return o
    return None


def mesh_prefix():
    # every blend has exactly one visible "<prefix>_face"
    f = visible_mesh(lambda n: n.lower().endswith("_face") or "_face." in n.lower())
    if f is None:
        die("no visible *_face mesh")
    return f.name.lower().split("_face")[0], f


def pick_hair():
    for exact in ("hair_1_1", "hair_1_1.001", "hair_1_2", "hair_2_1"):
        o = bpy.data.objects.get(exact)
        if o:
            return o
    o = visible_mesh(lambda n: n.lower().startswith("hair"))
    if o:
        return o
    for o in bpy.data.objects:
        if o.type == "MESH" and o.name.lower().startswith("hair"):
            return o
    return None


def main():
    dst = out_path()
    arm = the_armature()
    prefix, face = mesh_prefix()

    novice_re = re.compile(r"^%s_novice_" % re.escape(prefix), re.I)
    body = [o for o in bpy.data.objects
            if o.type == "MESH" and novice_re.match(o.name)]
    if not body:
        die("no %s_novice_* mesh" % prefix)
    hair = pick_hair()

    keep = {arm, face}
    keep.update(body)
    if hair:
        keep.add(hair)

    # --- prune scene to the keep set -------------------------------------
    for o in list(bpy.data.objects):
        if o in keep:
            o.hide_set(False)
            o.hide_viewport = False
            o.hide_render = False
        else:
            bpy.data.objects.remove(o, do_unlink=True)

    # --- rename kept meshes to client-recognised suffixes --------------
    face.name = "Metin2%s" % FACE_SUFFIX
    for i, o in enumerate(sorted(body, key=lambda m: m.name)):
        o.name = "Metin2_%d%s" % (i, KEEP_SUFFIX)
    if hair:
        hair.name = "Metin2%s" % HAIR_SUFFIX

    # --- rename the right-hand equip bone to handslot.r ----------------
    bpy.context.view_layer.objects.active = arm
    bpy.ops.object.mode_set(mode="EDIT")
    ebones = arm.data.edit_bones
    equip = None
    for cand in ("equip_right_hand", "equip_right"):
        if cand in ebones:
            equip = ebones[cand]
            break
    if equip is not None:
        equip.name = "handslot.r"
    else:
        rhand = ebones.get("Bip01 R Hand")
        if rhand is None:
            bpy.ops.object.mode_set(mode="OBJECT")
            die("no equip_right* and no 'Bip01 R Hand' bone")
        nb = ebones.new("handslot.r")
        nb.head = rhand.tail
        nb.tail = rhand.tail + mathutils.Vector((0.0, 0.10, 0.0))
        nb.parent = rhand
    bpy.ops.object.mode_set(mode="OBJECT")

    # --- rebuild animations as KayKit-named NLA tracks ----------------
    actions = {a.name: a for a in bpy.data.actions}

    def find_action(base):
        for key in ("general %s" % base, base):
            if key in actions:
                return actions[key]
        return None

    ad = arm.animation_data_create()
    ad.action = None
    for tr in list(ad.nla_tracks):
        ad.nla_tracks.remove(tr)

    made, missing = [], []
    for base, clip_names in CLIP_MAP.items():
        src = find_action(base)
        for clip in clip_names:
            use = src
            if use is None and clip in CLIP_FALLBACK:
                use = find_action(CLIP_FALLBACK[clip])
            if use is None:
                missing.append(clip)
                continue
            tr = ad.nla_tracks.new()
            tr.name = clip
            st = tr.strips.new(clip, int(use.frame_range[0]), use)
            st.name = clip
            st.mute = False
            made.append(clip)
    for tr in ad.nla_tracks:
        tr.mute = False

    # --- alpha: Metin2 hair cards rely on alpha-test. The importer left the
    # Principled "Alpha" socket unconnected, so glTF export comes out OPAQUE
    # and the ponytail renders as solid blocks. Wire image alpha -> Principled
    # alpha and set CLIP (=> glTF alphaMode MASK) for hair only. Body/face are
    # left opaque on purpose: their texture alpha channel is not guaranteed to
    # be a transparency mask.
    def wire_alpha_clip(mat):
        if mat is None or not mat.node_tree:
            return
        nt = mat.node_tree
        bsdf = next((n for n in nt.nodes if n.type == "BSDF_PRINCIPLED"), None)
        if bsdf is None:
            return
        bc = bsdf.inputs.get("Base Color")
        tex = None
        if bc and bc.links:
            src = bc.links[0].from_node
            if src.type == "TEX_IMAGE":
                tex = src
        if tex is None:
            tex = next((n for n in nt.nodes if n.type == "TEX_IMAGE"), None)
        if tex is None:
            return
        a_in = bsdf.inputs.get("Alpha")
        if a_in is not None and not a_in.links:
            nt.links.new(tex.outputs["Alpha"], a_in)
        # DITHERED + a driven alpha => glTF alphaMode MASK (crisp hair edges,
        # no transparency sort artifacts). Do not touch legacy blend_method:
        # in Blender 5.x its compat shim flips render_method to BLENDED.
        try:
            mat.surface_render_method = "DITHERED"
        except Exception:
            pass

    if hair is not None:
        for ms in hair.material_slots:
            wire_alpha_clip(ms.material)

    # --- select keep set and export ---------------------------------
    bpy.ops.object.select_all(action="DESELECT")
    for o in bpy.data.objects:
        o.select_set(True)
    bpy.context.view_layer.objects.active = arm

    bpy.ops.export_scene.gltf(
        filepath=dst,
        export_format="GLB",
        use_selection=True,
        export_yup=True,
        export_apply=True,
        export_materials="EXPORT",
        export_image_format="AUTO",
        export_animations=True,
        export_animation_mode="NLA_TRACKS",
        export_nla_strips=True,
        export_bake_animation=True,
        export_force_sampling=True,
        export_optimize_animation_size=False,
    )

    patch_glb_alpha(dst, ("hair",))

    print("EXPORT-OK", dst)
    print("  prefix   :", prefix)
    print("  body     :", [o.name for o in body])
    print("  hair     :", hair.name if hair else None)
    print("  clips    :", sorted(set(made)))
    if missing:
        print("  MISSING  :", sorted(set(missing)))


main()
