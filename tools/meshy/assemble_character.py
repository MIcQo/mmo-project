# Headless: turn one Meshy rig + a directory of per-clip animation GLBs into one
# game-ready player .glb that satisfies the client contract in tools/meshy/README.md.
#
#   Blender --background --factory-startup --python assemble_character.py -- \
#       --rigged rigged.glb --anim-dir anim/ --map clip_map.json \
#       --name Warrior_M --out Warrior_M.glb
#
# What it does:
#   * imports the rigged character, renames its mesh `<name>_Body` so the client's
#     EntityView._hide_builtin_props keeps it instead of hiding the whole character
#   * renames the `RightHand` bone to `handslot.r` (client WEAPON_BONE), patching
#     every action's fcurve data paths to match
#   * pulls one action out of each `<Clip>.glb`, time-scales it to the duration
#     the original Metin2 clip had (EntityView._play_once holds an attack for the
#     clip's own length, so duration is gameplay, not decoration)
#   * removes forward travel from looping locomotion -- Meshy library clips move
#     through the world, the game drives position itself
#   * emits one NLA track per clip, named exactly what EntityView asks for
#
# Scale and facing are deliberately NOT baked -- same call as export_metin2.py.

import bpy
import json
import os
import sys

FPS = 30

# The Meshy auto-rig is a fixed 24-bone humanoid; this is the bone a weapon
# hangs off. Renaming (rather than adding a child) keeps it a deform bone, so
# it stays in the glTF skin's joint list where Skeleton3D.find_bone can see it.
MESHY_HAND_BONE = "RightHand"
WEAPON_BONE = "handslot.r"

# Root of the Meshy rig. Its location curves carry both the vertical bob we want
# to keep and the forward travel we do not.
ROOT_BONE = "Hips"


def fcurves(action):
    """Blender 5 moved fcurves into an action's layer/strip channelbags.

    Every action here comes straight from a glTF import, so it has exactly one
    layer, one keyframe strip and one slot -- but read them all rather than
    index [0], because an empty channelbag is not an error worth dying on.
    """
    if hasattr(action, "fcurves"):        # pre-4.4 flat actions
        return list(action.fcurves)
    out = []
    for layer in action.layers:
        for strip in layer.strips:
            for cb in strip.channelbags:
                out.extend(cb.fcurves)
    return out


def bind_slot(strip, action):
    """Point an NLA strip at the action's slot.

    A slotted action carries its channels under a slot named for the object it
    was authored on (here `OBArmature`, from the Meshy export). Assigning the
    action to a differently-named armature leaves the strip unbound, and an
    unbound strip animates nothing -- silently.
    """
    slots = getattr(action, "slots", None)
    if not slots:
        return
    try:
        strip.action_slot = slots[0]
    except (AttributeError, TypeError):
        pass


def die(msg):
    print("ASSEMBLE-ERROR:", msg)
    sys.exit(1)


def parse_args():
    argv = sys.argv
    if "--" not in argv:
        die("no -- <args> separator")
    rest = argv[argv.index("--") + 1:]
    out = {}
    key = None
    for tok in rest:
        if tok.startswith("--"):
            key = tok[2:]
            out[key] = True
        elif key:
            out[key] = tok
            key = None
    for req in ("rigged", "anim-dir", "map", "name", "out"):
        if req not in out or out[req] is True:
            die("missing --%s" % req)
    return out


def clear_scene():
    bpy.ops.wm.read_factory_settings(use_empty=True)
    bpy.context.scene.render.fps = FPS
    bpy.context.scene.render.fps_base = 1.0


def import_glb(path):
    """Import one glb and return (armature, [meshes]) of just what it added."""
    before = set(bpy.data.objects)
    bpy.ops.import_scene.gltf(filepath=path)
    added = [o for o in bpy.data.objects if o not in before]
    arms = [o for o in added if o.type == "ARMATURE"]
    if len(arms) != 1:
        die("%s: expected 1 armature, got %d" % (path, len(arms)))
    return arms[0], [o for o in added if o.type == "MESH"], added


def sole_action(arm, path):
    ad = arm.animation_data
    if ad is None:
        die("%s: armature has no animation data" % path)
    acts = []
    if ad.action:
        acts.append(ad.action)
    for tr in ad.nla_tracks:
        for st in tr.strips:
            if st.action and st.action not in acts:
                acts.append(st.action)
    if not acts:
        die("%s: no action on the armature" % path)
    # A Meshy animation glb carries exactly one clip; if it ever carries more,
    # the longest is the one that is not a one-frame bind pose.
    return max(acts, key=lambda a: a.frame_range[1] - a.frame_range[0])


def action_span(action):
    fcs = [fc for fc in fcurves(action) if fc.keyframe_points]
    if not fcs:
        die("action %s has no keyframes" % action.name)
    lo = min(fc.keyframe_points[0].co.x for fc in fcs)
    hi = max(fc.keyframe_points[-1].co.x for fc in fcs)
    return lo, hi


def trim(action, window):
    """Cut the action down to [start, end] as fractions of its own length.

    Several library clips finish the motion in the first half and then stand
    idle -- `Male Bend Over Pick Up` picks the item up by 45% and spends the
    rest standing. Retiming that whole thing to a one-second PickUp would run
    the useful part at a seventh speed; cutting the dead tail first keeps the
    retime gentle.
    """
    lo, hi = action_span(action)
    span = hi - lo
    if span <= 0:
        return
    a = lo + span * float(window[0])
    b = lo + span * float(window[1])
    for fc in fcurves(action):
        kps = fc.keyframe_points
        # Walk backwards so removal does not shift the indices still to check,
        # and keep the keys bracketing the window so the ends stay interpolated.
        for i in range(len(kps) - 1, -1, -1):
            x = kps[i].co.x
            if x < a - 1e-6 or x > b + 1e-6:
                kps.remove(kps[i])
        fc.update()


def time_scale(action, target_seconds):
    """Rescale the action in time so it lasts exactly target_seconds."""
    lo, hi = action_span(action)
    span = hi - lo
    if span <= 0:
        return 1.0
    want = target_seconds * FPS
    k = want / span
    for fc in fcurves(action):
        for kp in fc.keyframe_points:
            kp.co.x = lo + (kp.co.x - lo) * k
            kp.handle_left.x = lo + (kp.handle_left.x - lo) * k
            kp.handle_right.x = lo + (kp.handle_right.x - lo) * k
        fc.update()
    return k


def deloop_travel(action):
    """Remove the linear drift from the root's horizontal location curves.

    Meshy library walk/run cycles travel forward; the server owns the entity's
    position, so a travelling loop makes the model slide away from where the
    game thinks it is. Subtracting the straight line from first to last key
    leaves the sway and bob and takes out only the net displacement.

    All three axes are treated the same. `location` here is in the bone's own
    rest space, not world space -- a bone's local +Y runs along the bone, so
    for an upright Hips the "horizontal" pair is not a fixed pair of indices.
    A cycle should not net-translate on any axis, and an axis with no drift is
    skipped by the guard below, so widening this costs nothing and removes the
    chance of zeroing the wrong two.
    """
    path = 'pose.bones["%s"].location' % ROOT_BONE
    touched = 0
    for fc in fcurves(action):
        if fc.data_path != path:
            continue
        kps = fc.keyframe_points
        if len(kps) < 2:
            continue
        x0, y0 = kps[0].co
        x1, y1 = kps[-1].co
        span = x1 - x0
        if span <= 0 or abs(y1 - y0) < 1e-6:
            continue
        for kp in kps:
            t = (kp.co.x - x0) / span
            drift = (y1 - y0) * t
            kp.co.y -= drift
            kp.handle_left.y -= drift
            kp.handle_right.y -= drift
        fc.update()
        touched += 1
    return touched


def scale_translation(action, ratio):
    """Rescale every bone's location curves for a rig at a different scale.

    Bone rotations are proportion-independent, so one set of library clips
    drives every character. Translation is not: a pose-bone `location` is an
    offset from rest in Blender units, so a clip authored on a rig of another
    size lifts the target off the ground. This covers two cases at once -- the
    metre-vs-centimetre unit gap opened by normalise_scale below, and genuine
    hip-height differences between two characters.
    """
    if abs(ratio - 1.0) < 1e-4:
        return 0
    touched = 0
    for fc in fcurves(action):
        if not fc.data_path.endswith(".location"):
            continue
        for kp in fc.keyframe_points:
            kp.co.y *= ratio
            kp.handle_left.y *= ratio
            kp.handle_right.y *= ratio
        fc.update()
        touched += 1
    return touched


def normalise_scale(arm, meshes):
    """Bake the rig's import scale away so the exported file is in metres.

    Meshy delivers the character with its bones in centimetres and a 0.01
    scale on the armature object. Godot honours that scale on the Skeleton3D,
    which means a BoneAttachment3D under it -- how EntityView hangs a weapon
    off `handslot.r` -- renders the weapon at one percent size. Applying the
    scale here leaves bone rest positions in metres and the object at unit
    scale, matching every other character model in the project.
    """
    if abs(arm.scale.x - 1.0) < 1e-6:
        return 1.0
    factor = arm.scale.x
    bpy.ops.object.select_all(action="DESELECT")
    arm.select_set(True)
    for m in meshes:
        m.select_set(True)
    bpy.context.view_layer.objects.active = arm
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    return factor


def hip_height(arm):
    b = arm.data.bones.get(ROOT_BONE)
    if b is None:
        die("rig has no %s bone (bones: %s)"
            % (ROOT_BONE, [x.name for x in arm.data.bones]))
    return b.head_local.z


def rename_hand_bone(arm):
    bpy.context.view_layer.objects.active = arm
    bpy.ops.object.mode_set(mode="EDIT")
    eb = arm.data.edit_bones
    if WEAPON_BONE in eb:
        bpy.ops.object.mode_set(mode="OBJECT")
        return
    if MESHY_HAND_BONE not in eb:
        bpy.ops.object.mode_set(mode="OBJECT")
        die("rig has no %s bone to rename (bones: %s)"
            % (MESHY_HAND_BONE, [b.name for b in eb]))
    eb[MESHY_HAND_BONE].name = WEAPON_BONE
    bpy.ops.object.mode_set(mode="OBJECT")


def patch_paths(action):
    """Point an action's fcurves at the renamed weapon bone.

    Blender only rewrites data paths for actions it can see assigned to the
    armature at rename time; these actions are imported afterwards, so they
    still address the Meshy name and would silently animate nothing.
    """
    old = 'pose.bones["%s"]' % MESHY_HAND_BONE
    new = 'pose.bones["%s"]' % WEAPON_BONE
    for fc in fcurves(action):
        if old in fc.data_path:
            fc.data_path = fc.data_path.replace(old, new)


def main():
    args = parse_args()
    clip_map = json.load(open(args["map"]))["clips"]

    clear_scene()
    arm, meshes, _ = import_glb(args["rigged"])
    if not meshes:
        die("rigged glb has no mesh")
    arm.name = "%s_Rig" % args["name"]

    # A Meshy rigging result ships the character plus a stray unskinned helper
    # (an `Icosphere`). Keep only what is actually bound to the armature --
    # exporting the helper would put a floating blob on every player.
    body = [m for m in meshes
            if any(mod.type == "ARMATURE" and mod.object == arm
                   for mod in m.modifiers)]
    if not body:
        body = [max(meshes, key=lambda m: len(m.data.vertices))]
    for m in meshes:
        if m not in body:
            bpy.data.objects.remove(m, do_unlink=True)
    for i, m in enumerate(sorted(body, key=lambda o: o.name)):
        m.name = "%s_%d_Body" % (args["name"], i) if len(body) > 1 \
            else "%s_Body" % args["name"]

    scale_factor = normalise_scale(arm, body)

    # The rigged glb ships a one-frame bind clip; it is not one of ours.
    if arm.animation_data:
        arm.animation_data_clear()
    for a in list(bpy.data.actions):
        bpy.data.actions.remove(a)

    rename_hand_bone(arm)

    ad = arm.animation_data_create()
    ad.action = None

    made, notes = [], []
    for entry in clip_map:
        clip = entry["name"]
        src_path = os.path.join(args["anim-dir"], clip + ".glb")
        if not os.path.exists(src_path):
            notes.append("%s: MISSING %s" % (clip, os.path.basename(src_path)))
            continue

        tmp_arm, _tmp_meshes, added = import_glb(src_path)
        action = sole_action(tmp_arm, src_path)
        ratio = hip_height(arm) / (hip_height(tmp_arm) or 1.0)
        action.use_fake_user = True
        action.name = clip
        # Detach before deleting the temp objects, or removing the armature
        # takes the action's user count to zero and Blender frees it.
        tmp_arm.animation_data_clear()
        for o in added:
            bpy.data.objects.remove(o, do_unlink=True)

        patch_paths(action)
        scale_translation(action, ratio)
        before = action_span(action)
        if entry.get("trim"):
            trim(action, entry["trim"])
        if entry.get("native"):
            k = 1.0
        else:
            k = time_scale(action, entry["target"])
        if entry.get("loop"):
            deloop_travel(action)

        lo, hi = action_span(action)
        tr = ad.nla_tracks.new()
        tr.name = clip
        st = tr.strips.new(clip, int(lo), action)
        st.name = clip
        bind_slot(st, action)
        st.mute = False
        made.append(clip)
        tags = []
        if entry.get("trim"):
            tags.append("trim %g-%g" % tuple(entry["trim"]))
        if entry.get("native"):
            tags.append("native")
        if entry.get("loop"):
            tags.append("loop")
        notes.append("%-34s %5.2fs -> %5.2fs (time x%.2f, root x%.3g) %s"
                     % (clip, (before[1] - before[0]) / FPS, (hi - lo) / FPS,
                        k, ratio, " ".join(tags)))

    for tr in ad.nla_tracks:
        tr.mute = False

    bpy.ops.object.select_all(action="DESELECT")
    for o in bpy.data.objects:
        o.select_set(True)
    bpy.context.view_layer.objects.active = arm

    bpy.ops.export_scene.gltf(
        filepath=args["out"],
        export_format="GLB",
        use_selection=True,
        export_yup=True,
        export_apply=False,
        export_materials="EXPORT",
        # Meshy ships a single opaque JPEG base-colour map. AUTO re-encodes it
        # as PNG, which triples the file (6.4MB of a 9.9MB export) for a
        # lossily-compressed source that gains nothing from being lossless.
        # Nothing here needs an alpha channel: unlike the Metin2 bodies there
        # are no alpha-tested hair cards, so the whole character is one opaque
        # material.
        export_image_format="JPEG",
        export_jpeg_quality=90,
        export_animations=True,
        export_animation_mode="NLA_TRACKS",
        export_nla_strips=True,
        export_bake_animation=True,
        export_force_sampling=True,
        export_optimize_animation_size=False,
    )

    print("ASSEMBLE-OK", args["out"])
    print("  meshes :", [o.name for o in bpy.data.objects if o.type == "MESH"])
    print("  scale  : baked x%.4g, hips now %.3fm" % (scale_factor, hip_height(arm)))
    print("  clips  :", len(made))
    for n in notes:
        print("  ", n)


main()
