# Headless sanity check for the generated player models.
#
#   godot --headless --path client --script res://tools/verify_models.gd
#
# Mirrors what EntityView.gd does at spawn: load each PLAYER_MODEL, run the
# body-part hide pass, then assert the rig has the weapon bone, every animation
# the client asks for exists and has length, and Idle actually moves a bone.
extends SceneTree

const EV := preload("res://scripts/EntityView.gd")

const NEEDED := [
	"Idle", "Unarmed_Idle", "2H_Melee_Idle", "1H_Ranged_Aiming",
	"Walking_A", "Running_A", "Hit_A", "Death_A", "PickUp",
	"1H_Melee_Attack_Slice_Diagonal", "1H_Melee_Attack_Stab",
	"2H_Melee_Attack_Chop", "Unarmed_Melee_Attack_Punch_A",
	"Spellcast_Shoot", "1H_Ranged_Shoot",
	# per-weapon idle + run, Metin2 players only
	"1H_Melee_Idle", "1H_Melee_Run",
	"Dual_Melee_Idle", "Dual_Melee_Run",
	"2H_Melee_Run",
	"Spellcast_Idle", "Spellcast_Run",
	"1H_Ranged_Run",
]
const WEAPON_BONE := "handslot.r"


func _init() -> void:
	# Facing: the toe bone is anterior to the ankle, so (toe - ankle).z tells
	# which way the model looks. Negative Z = faces Godot-forward (-Z), same as
	# KayKit; positive Z = turned 180, needs a yaw offset in EntityView.
	# Facing: compare each model's toe-behind-ankle Z sign to a KayKit model
	# that already renders correctly. Same sign => same facing => no yaw offset.
	print("facing probe (toe - ankle, global Z):")
	var base_dz: float = _facing("res://assets/models/characters/Knight.glb", 0.0)
	print("  ^ KayKit baseline")
	for path in EV.PLAYER_MODELS:
		_facing(path, base_dz)
	print("")

	var fails := 0
	for path in EV.PLAYER_MODELS:
		fails += _check(path)
	if fails > 0:
		push_error("%d model(s) failed" % fails)
		quit(1)
	else:
		print("\nall %d player models OK" % EV.PLAYER_MODELS.size())
		quit(0)


func _bone_pos(skel: Skeleton3D, name: String) -> Variant:
	var i := skel.find_bone(name)
	if i == -1:
		return null
	return (skel.global_transform * skel.get_bone_global_pose(i)).origin


func _facing(path: String, base_dz: float) -> float:
	var packed: PackedScene = load(path)
	if packed == null:
		print("    %-16s cannot load" % path.get_file())
		return 0.0
	var root: Node = packed.instantiate()
	get_root().add_child(root)
	var skel := _find(root, "Skeleton3D") as Skeleton3D
	# Three rig conventions land here: KayKit (toes.l/foot.l), the retired
	# Metin2 export (Bip01 L Toe0/Foot) and the Meshy auto-rig
	# (LeftToeBase/LeftFoot, tools/meshy/).
	var toe = null
	var ankle = null
	if skel != null:
		for n in ["LeftToeBase", "Bip01 L Toe0", "toes.l", "toe.l"]:
			toe = _bone_pos(skel, n)
			if toe != null:
				break
		for n in ["LeftFoot", "Bip01 L Foot", "foot.l"]:
			ankle = _bone_pos(skel, n)
			if ankle != null:
				break
	if toe == null or ankle == null:
		print("    %-16s no toe/foot bone" % path.get_file())
		return 0.0
	var dz: float = toe.z - ankle.z
	var tag := ""
	if base_dz != 0.0:
		tag = "matches baseline" if (dz * base_dz > 0.0) else "OPPOSITE baseline -> needs PI yaw"
	print("    %-16s toe-ankle dZ=%+.3f  %s" % [path.get_file(), dz, tag])
	root.queue_free()
	return dz


func _find(node: Node, type_name: String) -> Node:
	if node.get_class() == type_name:
		return node
	for c in node.get_children():
		var r := _find(c, type_name)
		if r != null:
			return r
	return null


func _hide_props(node: Node) -> void:
	if node is MeshInstance3D:
		var keep := false
		for s in EV.BODY_PART_SUFFIXES:
			if node.name.ends_with(s):
				keep = true
		node.visible = keep
	for c in node.get_children():
		_hide_props(c)


func _check(path: String) -> int:
	var base := path.get_file()
	var packed: PackedScene = load(path)
	if packed == null:
		print("  FAIL %-16s cannot load" % base)
		return 1
	var root: Node = packed.instantiate()
	get_root().add_child(root)

	var problems: Array = []

	_hide_props(root)
	var vis := 0
	for mi in root.find_children("*", "MeshInstance3D", true, false):
		if mi.visible:
			vis += 1
	if vis < 1:
		problems.append("body-part pass hid every mesh")

	var skel := _find(root, "Skeleton3D") as Skeleton3D
	if skel == null:
		problems.append("no Skeleton3D")
	elif skel.find_bone(WEAPON_BONE) == -1:
		problems.append("no %s bone" % WEAPON_BONE)

	var ap := _find(root, "AnimationPlayer") as AnimationPlayer
	if ap == null:
		problems.append("no AnimationPlayer")
	else:
		var lib_missing: Array = []
		for n in NEEDED:
			if not ap.has_animation(n):
				lib_missing.append(n)
			elif ap.get_animation(n).length <= 0.0:
				problems.append("%s has zero length" % n)
		if not lib_missing.is_empty():
			problems.append("missing clips: %s" % ", ".join(lib_missing))

		# Each needed clip must carry tracks, and a locomotion clip must move
		# some bone between t=0 and t=mid (guards against an empty NLA strip).
		for n in ["Idle", "Walking_A"]:
			if not ap.has_animation(n):
				continue
			var clip := ap.get_animation(n)
			if clip.get_track_count() == 0:
				problems.append("%s has no tracks" % n)
				continue
			if skel == null:
				continue
			ap.play(n)
			ap.seek(0.0, true)
			var p0: Array = []
			for i in skel.get_bone_count():
				p0.append(skel.get_bone_pose_position(i))
			ap.seek(clip.length * 0.5, true)
			var moved := false
			for i in skel.get_bone_count():
				if p0[i].distance_to(skel.get_bone_pose_position(i)) > 0.00001:
					moved = true
					break
			if not moved:
				problems.append("%s moves no bone" % n)

	root.queue_free()

	if problems.is_empty():
		print("  ok   %-16s %d visible meshes" % [base, vis])
		return 0
	print("  FAIL %-16s %s" % [base, "; ".join(problems)])
	return 1
