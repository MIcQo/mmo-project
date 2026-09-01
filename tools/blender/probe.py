import bpy, sys, json
out={}
# image packing
imgs=[]
for i in bpy.data.images:
    imgs.append({"name":i.name,"packed":bool(i.packed_file),"filepath":i.filepath,
                 "exists": bpy.path.abspath(i.filepath) and __import__("os").path.exists(bpy.path.abspath(i.filepath)) if i.filepath else False,
                 "size":list(i.size)})
out["images"]=imgs[:100]
out["n_packed"]=sum(1 for i in bpy.data.images if i.packed_file)
out["n_images"]=len(bpy.data.images)

# armature world matrix + a visible body mesh bbox in world space
import mathutils
def world_bbox(objs):
    mn=[1e9]*3; mx=[-1e9]*3
    for o in objs:
        for v in o.bound_box:
            wv=o.matrix_world @ mathutils.Vector(v)
            for k in range(3):
                mn[k]=min(mn[k],wv[k]); mx[k]=max(mx[k],wv[k])
    return mn,mx
vis=[o for o in bpy.context.scene.objects if o.type=='MESH' and not o.hide_get()]
mn,mx=world_bbox(vis)
out["visible_mesh_world_bbox"]={"min":mn,"max":mx,"size":[mx[i]-mn[i] for i in range(3)]}
arm=[o for o in bpy.data.objects if o.type=='ARMATURE'][0]
out["armature_name"]=arm.name
out["armature_matrix_world"]=[list(r) for r in arm.matrix_world]
out["armature_scale"]=list(arm.scale)
out["armature_rotation_euler"]=list(arm.rotation_euler)
out["unit_scale"]=bpy.context.scene.unit_settings.scale_length
# head/pelvis bone head positions to infer up-axis
amt=arm.data
for bn in ["Bip01","Bip01 Head","Bip01 Pelvis","Bip01 HeadNub","Bip01 R Hand"]:
    b=amt.bones.get(bn)
    if b:
        hw=arm.matrix_world @ b.head_local
        out[f"bone_{bn}"]=list(hw)
with open(sys.argv[-1],"w") as f: json.dump(out,f,indent=1)
print("ok")
