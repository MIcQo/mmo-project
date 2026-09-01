import bpy, sys, json, collections

out = {}
out["blend"] = bpy.data.filepath

# Scenes / collections
out["scenes"] = [s.name for s in bpy.data.scenes]
out["collections"] = [c.name for c in bpy.data.collections]

# Objects by type
by_type = collections.Counter(o.type for o in bpy.data.objects)
out["object_type_counts"] = dict(by_type)
out["object_count_total"] = len(bpy.data.objects)

# Armatures
arms = []
for o in bpy.data.objects:
    if o.type != 'ARMATURE':
        continue
    a = o.data
    bones = [b.name for b in a.bones]
    hand_like = [b for b in bones if any(k in b.lower() for k in ("hand","weapon","equip","grip","r_wrist","wrist"))]
    arms.append({
        "object": o.name,
        "armature_data": a.name,
        "bone_count": len(bones),
        "root_bones": [b.name for b in a.bones if b.parent is None],
        "hand_like_bones": hand_like,
        "sample_bones": bones[:40],
    })
out["armatures"] = arms

# Actions (Blender 5.x: layered actions, no act.fcurves)
def action_curve_count(act):
    n = 0
    try:
        for lay in act.layers:
            for st in lay.strips:
                for cb in getattr(st, "channelbags", []):
                    n += len(cb.fcurves)
    except Exception:
        pass
    try:
        n += len(act.fcurves)  # legacy
    except Exception:
        pass
    return n

acts = []
for act in bpy.data.actions:
    try:
        fr = list(act.frame_range)
        fr = [round(fr[0], 1), round(fr[1], 1)]
    except Exception:
        fr = None
    slots = []
    try:
        slots = [s.name_display for s in act.slots]
    except Exception:
        pass
    acts.append({"name": act.name, "frame_range": fr,
                 "curves": action_curve_count(act), "users": act.users,
                 "slots": slots})
out["action_count"] = len(acts)
out["actions"] = acts

# Mesh objects
meshes = []
for o in bpy.data.objects:
    if o.type != 'MESH':
        continue
    me = o.data
    mods = [m.type for m in o.modifiers]
    meshes.append({
        "object": o.name,
        "mesh_data": me.name,
        "verts": len(me.vertices),
        "materials": [ms.material.name if ms.material else None for ms in o.material_slots],
        "vertex_groups": len(o.vertex_groups),
        "modifiers": mods,
        "parent": o.parent.name if o.parent else None,
        "hide_viewport": o.hide_viewport,
        "hide_render": o.hide_render,
        "visible": (not o.hide_get()),
        "in_scene": o.name in bpy.context.scene.objects,
    })
out["mesh_count"] = len(meshes)
out["meshes"] = meshes

# Materials summary
mats = []
for m in bpy.data.materials:
    mats.append({"name": m.name, "blend_method": getattr(m, "blend_method", None),
                 "use_nodes": m.use_nodes, "users": m.users})
out["material_count"] = len(mats)
out["materials"] = mats[:80]

# Images
imgs = [{"name": i.name, "filepath": i.filepath, "size": list(i.size)} for i in bpy.data.images]
out["image_count"] = len(imgs)

path = sys.argv[-1]
with open(path, "w") as f:
    json.dump(out, f, indent=1)
print("WROTE", path)
