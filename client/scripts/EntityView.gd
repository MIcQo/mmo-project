# One visible entity: an animated KayKit character for players and mobs, a small
# glowing box for ground items, a procedural obelisk for metin stones.
#
# The stone is built from primitives rather than loaded from a model on purpose.
# tools/check_assets.py requires every .glb under assets/models/mobs to carry the
# generic idle clips, and a rock has no animations at all -- shipping one as an
# asset would break `make check-assets` for no gain.
#
# Animations are chosen by weapon type, which the server sends in Spawn and
# updates with EntityWeapon. That means an observer sees a two-handed axe swing
# because the wielder is actually holding an axe, not because the client
# guessed. Assets are CC0 by Kay Lousberg -- see assets/models/KayKit-LICENSE.txt.
extends Node3D

const INTERP_SPEED := 12.0

# Entity kinds, generated from schema/packets.yaml. world.EntityKind on the
# server is the same enumeration.
const KIND_PLAYER := Packets.ENTITY_KIND_PLAYER
const KIND_MOB := Packets.ENTITY_KIND_MOB
const KIND_GROUND := Packets.ENTITY_KIND_GROUND
const KIND_METIN := Packets.ENTITY_KIND_METIN
const KIND_NPC := Packets.ENTITY_KIND_NPC

# Weapon type values, mirroring world.WeaponType on the server.
const WEAPON_UNARMED := 0
const WEAPON_SWORD_1H := 1
const WEAPON_DAGGER := 2
const WEAPON_AXE_2H := 3
const WEAPON_STAFF := 4
const WEAPON_CROSSBOW := 5

# KayKit rigs expose a `handslot.r` bone specifically for parenting a weapon.
const WEAPON_BONE := "handslot.r"

# KayKit character models ship their own props already parented to the rig --
# Knight.glb carries five shields and two swords, Mage.glb a staff, a wand and
# two spellbooks. All of them are visible by default, so without this the model
# renders its built-in staff *next to* whatever the server says you are holding.
#
# Body meshes are named `<Model>_Body`, `<Model>_Head` and so on; props are not.
# Matching on the body-part suffix keeps every part of the character and hides
# everything else. KayKit mob rigs use the anatomical suffixes; the exported
# Metin2 player bodies (tools/blender/export_metin2.py) use `_Body` / `_Head` /
# `_Hair`.
const BODY_PART_SUFFIXES := [
	"_Body", "_Head", "_Hair", "_Skull", "_Jaw", "_Eyes",
	"_Hat", "_Helmet", "_Hood", "_Cape", "_Cloak",
	"_ArmLeft", "_ArmRight", "_LegLeft", "_LegRight",
]

# Indexed by CreateCharacter.appearance (0..7), which the server stores and
# echoes back as the player entity's vnum. Order is the wire contract -- it
# must match the class/gender picker in CharSelect.gd and
# world.PlayerAppearanceCount on the server.
const PLAYER_MODELS := [
	"res://assets/models/characters/Warrior_M.glb",
	"res://assets/models/characters/Warrior_F.glb",
	"res://assets/models/characters/Ninja_M.glb",
	"res://assets/models/characters/Ninja_F.glb",
	"res://assets/models/characters/Sura_M.glb",
	"res://assets/models/characters/Sura_F.glb",
	"res://assets/models/characters/Shaman_M.glb",
	"res://assets/models/characters/Shaman_F.glb",
]

# Mob proto vnum -> model. Unlisted vnums fall back to the minion.
const MOB_MODELS := {
	101: "res://assets/models/mobs/Skeleton_Minion.glb",
	171: "res://assets/models/mobs/Skeleton_Minion.glb",
	173: "res://assets/models/mobs/Skeleton_Rogue.glb",
	104: "res://assets/models/mobs/Skeleton_Rogue.glb",
	106: "res://assets/models/mobs/Skeleton_Rogue.glb",
	110: "res://assets/models/mobs/Skeleton_Warrior.glb",
	111: "res://assets/models/mobs/Skeleton_Warrior.glb",
	301: "res://assets/models/mobs/Skeleton_Warrior.glb",
	302: "res://assets/models/mobs/Skeleton_Mage.glb",
	303: "res://assets/models/mobs/Skeleton_Warrior.glb",
	401: "res://assets/models/mobs/Skeleton_Rogue.glb",
	402: "res://assets/models/mobs/Skeleton_Warrior.glb",
	1001: "res://assets/models/mobs/Skeleton_Minion.glb",
	1002: "res://assets/models/mobs/Skeleton_Warrior.glb",
	1003: "res://assets/models/mobs/Skeleton_Rogue.glb",
	1004: "res://assets/models/mobs/Skeleton_Mage.glb",
	1005: "res://assets/models/mobs/Skeleton_Warrior.glb",
	1006: "res://assets/models/mobs/Skeleton_Warrior.glb",
	1099: "res://assets/models/mobs/Skeleton_Minion.glb",
	# map02, the highlands. Same KayKit rigs at a larger scale -- the art
	# direction question the roadmap parks at D1 is not settled by adding a map.
	1101: "res://assets/models/mobs/Skeleton_Warrior.glb",
	1102: "res://assets/models/mobs/Skeleton_Warrior.glb",
}

const NPC_MODELS := {
	9001: "res://assets/models/characters/Rogue.glb",
	9002: "res://assets/models/characters/Knight.glb",
	9003: "res://assets/models/characters/Mage.glb",
	9004: "res://assets/models/characters/Barbarian.glb",
	9005: "res://assets/models/characters/Warrior_M.glb",
	9006: "res://assets/models/characters/Knight.glb",
	9007: "res://assets/models/characters/Mage.glb",
	9008: "res://assets/models/characters/Rogue.glb",
	9012: "res://assets/models/characters/Mage.glb",
	9013: "res://assets/models/characters/Warrior_M.glb",
	9014: "res://assets/models/characters/Warrior_F.glb",
	9015: "res://assets/models/characters/Ninja_M.glb",
	9016: "res://assets/models/characters/Ninja_F.glb",
	9017: "res://assets/models/characters/Sura_M.glb",
	9018: "res://assets/models/characters/Sura_F.glb",
	9019: "res://assets/models/characters/Shaman_M.glb",
	9020: "res://assets/models/characters/Shaman_F.glb",
}
const NPC_FALLBACK_MODEL := "res://assets/models/characters/Barbarian.glb"
const MOB_FALLBACK_MODEL := "res://assets/models/mobs/Skeleton_Minion.glb"

# Mob proto vnum -> body scale. Aggressive mobs attack on sight, so a player has
# to be able to tell one apart before walking into its aggro range. The boss
# shares the warrior model with the cursed skeletons and is told apart by size.
const MOB_SCALES := {
	101: 0.8,
	171: 0.75,
	173: 0.85,
	104: 1.0,
	106: 1.1,
	110: 1.3,
	111: 1.35,
	301: 1.0,
	302: 1.0,
	303: 1.25,
	401: 1.15,
	402: 1.25,
	1101: 1.25,
	1102: 1.5,
	1006: 1.6,
}
const MOB_DEFAULT_SCALE := 1.0

const WEAPON_MODELS := {
	WEAPON_SWORD_1H: "res://assets/models/weapons/sword_1handed.gltf",
	WEAPON_DAGGER: "res://assets/models/weapons/dagger.gltf",
	WEAPON_AXE_2H: "res://assets/models/weapons/axe_2handed.gltf",
	WEAPON_STAFF: "res://assets/models/weapons/staff.gltf",
	WEAPON_CROSSBOW: "res://assets/models/weapons/crossbow_1handed.gltf",
}

# Animation set per weapon type: idle, attack, and run. The attack names and the
# unarmed/2H/ranged idles ship on every KayKit and Metin2 model (check_assets
# enforces it). The per-weapon run and the sword/dagger/staff idles exist only
# on the Metin2 player bodies -- KayKit and mob rigs fall back to Running_A /
# Idle via _locomotion_clip. No "walk" key: players always run.
const ANIMATIONS := {
	WEAPON_UNARMED: {"idle": "Unarmed_Idle", "attack": "Unarmed_Melee_Attack_Punch_A"},
	WEAPON_SWORD_1H: {
		"idle": "1H_Melee_Idle", "attack": "1H_Melee_Attack_Slice_Diagonal",
		"run": "1H_Melee_Run"},
	WEAPON_DAGGER: {
		"idle": "Dual_Melee_Idle", "attack": "1H_Melee_Attack_Stab",
		"run": "Dual_Melee_Run"},
	WEAPON_AXE_2H: {
		"idle": "2H_Melee_Idle", "attack": "2H_Melee_Attack_Chop",
		"run": "2H_Melee_Run"},
	WEAPON_STAFF: {
		"idle": "Spellcast_Idle", "attack": "Spellcast_Shoot",
		"run": "Spellcast_Run"},
	WEAPON_CROSSBOW: {
		"idle": "1H_Ranged_Aiming", "attack": "1H_Ranged_Shoot",
		"run": "1H_Ranged_Run"},
}

const ANIM_WALK := "Walking_A"
const ANIM_RUN := "Running_A"
const ANIM_HIT := "Hit_A"
const ANIM_DEATH := "Death_A"
const ANIM_PICKUP := "PickUp"

const DEATH_LINGER := 1.6
const SPEECH_DURATION := 5.0

# Metin stone dimensions and colour. The shatter is a tween over the same mesh
# plus a handful of debris cubes -- a stone has no rig, so ANIM_DEATH means
# nothing to it.
const METIN_HEIGHT := 3.2
const METIN_GLOW := Color(0.55, 0.18, 0.65)
const METIN_SHATTER_TIME := 0.45
const METIN_DEBRIS := 7

var entity_id := 0
var kind := 0
var entity_name := ""
var hp := 0
var max_hp := 0
var is_local := false
var weapon := WEAPON_UNARMED
var appearance := 0
var empire := 0
var alignment := 0
var pk_mode := 0
var pvp_flag := false
var is_mounted: bool = false
var horse_level: int = 0
var _steed_node: Node3D = null
var _steed_coat_mat: StandardMaterial3D = null
var _steed_saddle_mat: StandardMaterial3D = null

var target_position := Vector3.ZERO
var target_yaw := 0.0

# The terrain, set by World at construction, or null when the map is flat. It is
# passed in rather than looked up globally so this scene stays constructible on
# its own. Remote entities resample their ground height every frame: the server
# is 2D and sends no Y at all, and interpolating between two waypoints in a
# straight line would sink a character through a hill on the way.
var terrain: Node3D = null

var _label: Label3D
var _model: Node3D
var _anim: AnimationPlayer
var _weapon_holder: BoneAttachment3D
var _weapon_node: Node3D
var _target_ring: MeshInstance3D
var _speech_label: Label3D

var _moving := false
var _dying := false
# _busy_until keeps a one-shot animation (attack, hit, pickup) on screen instead
# of being overwritten by the locomotion state on the very next frame.
var _busy_until := 0.0
var _metin_mesh: MeshInstance3D = null
var _metin_material: StandardMaterial3D = null


func _ready() -> void:
	match kind:
		KIND_GROUND:
			_build_ground_item()
		KIND_METIN:
			_build_metin()
		_:
			_build_character()

	_label = Label3D.new()
	_label.billboard = BaseMaterial3D.BILLBOARD_ENABLED
	_label.no_depth_test = true
	_label.font_size = 32
	_label.pixel_size = 0.0042
	_label.outline_size = 12
	_label.position.y = _label_height()
	add_child(_label)

	target_position = position
	_refresh_label()


# ---------------------------------------------------------------- construction

func _build_ground_item() -> void:
	var mesh := MeshInstance3D.new()
	var box := BoxMesh.new()
	box.size = Vector3(0.35, 0.35, 0.35)
	mesh.mesh = box
	mesh.position.y = 0.25
	var material := StandardMaterial3D.new()
	material.albedo_color = Color(1.0, 0.84, 0.2)
	material.emission_enabled = true
	material.emission = Color(0.7, 0.55, 0.1)
	material.emission_energy_multiplier = 1.4
	mesh.material_override = material
	add_child(mesh)

	# A slow spin so loot reads as interactive at a glance.
	var tween := create_tween().set_loops()
	tween.tween_property(mesh, "rotation:y", TAU, 2.5).from(0.0)


func _label_height() -> float:
	var base := 2.3
	match kind:
		KIND_GROUND:
			return 0.8
		KIND_METIN:
			return METIN_HEIGHT + 0.6
		_:
			base = 2.3
	if is_mounted:
		base += 0.85
	return base


func _build_character() -> void:
	_load_model()
	_build_target_ring()


# A metin stone: a dark tapered obelisk with a glow that reads at distance. It
# is deliberately taller and wider than a character, because it is the thing a
# player is looking for when they cross a field.
func _build_metin() -> void:
	var mesh := MeshInstance3D.new()
	var body := CylinderMesh.new()
	body.top_radius = 0.22
	body.bottom_radius = 0.85
	body.height = METIN_HEIGHT
	body.radial_segments = 7  # faceted rather than smooth: it should read as stone
	mesh.mesh = body
	mesh.position.y = METIN_HEIGHT * 0.5

	_metin_material = StandardMaterial3D.new()
	_metin_material.albedo_color = Color(0.16, 0.14, 0.22)
	_metin_material.roughness = 0.85
	_metin_material.emission_enabled = true
	_metin_material.emission = METIN_GLOW
	_metin_material.emission_energy_multiplier = 1.1
	mesh.material_override = _metin_material
	add_child(mesh)
	_metin_mesh = mesh

	_build_target_ring()

	# A slow pulse, so a stone standing in a field reads as alive rather than as
	# scenery the player can walk past.
	var tween := create_tween().set_loops()
	tween.tween_property(_metin_material, "emission_energy_multiplier", 2.2, 1.6)
	tween.tween_property(_metin_material, "emission_energy_multiplier", 1.1, 1.6)


func _load_model() -> void:
	var path := _model_path()
	var packed: PackedScene = load(path)
	if packed == null:
		push_error("EntityView: could not load %s" % path)
		return

	if _model != null:
		_model.queue_free()
		# _weapon_holder is parented to the old model's Skeleton3D and is freed
		# along with it, so it must not be carried over to the new rig.
		_weapon_holder = null
		_weapon_node = null
	_model = packed.instantiate()
	# Every mob model imports with a Node3D root, but the cast keeps a content
	# change that does not from taking the whole entity down at spawn time.
	var body := _model as Node3D
	if body != null:
		body.scale = Vector3.ONE * _model_scale()
		if is_mounted:
			body.position.y = 0.85
	add_child(_model)
	# Must run before the weapon is attached, so the scan cannot see it.
	_hide_builtin_props(_model)
	_bind_skins(_model)

	_anim = _find_animation_player(_model)
	if _anim == null:
		push_warning("EntityView: %s has no AnimationPlayer" % path)
		return
	# Godot 4 imports glTF animations onto the model's own AnimationPlayer;
	# looping is a per-animation property the importer leaves off.
	_configure_loops()
	_attach_weapon()
	_play_locomotion()


# _bind_skins points every skinned mesh at the Skeleton3D it lives under.
#
# Godot 4.4 imported a skinned glTF mesh with `skeleton = NodePath("..")`, its
# default. Godot 4.7 leaves that path empty, so the mesh has a Skin with all its
# bind poses, sits as a child of the Skeleton3D, and is deformed by nothing at
# all: the bones animate and the mesh stays frozen in its bind pose. On the
# Metin2 rigs that reads as a character standing oddly still; on the KayKit mobs,
# whose bind pose is arms-out, it reads as a T-pose.
#
# It fails completely silently -- the clip plays, the AnimationPlayer reports the
# right name, every bone moves -- which is why the smoke test now checks the
# binding itself and not just whether something is animating.
#
# Setting it here rather than relying on the importer means the client does not
# depend on which default a given engine version happens to write.
func _bind_skins(node: Node) -> void:
	var skeleton := _find_skeleton(node)
	if skeleton == null:
		return
	for mesh in _skinned_meshes(node):
		if mesh.get_node_or_null(mesh.skeleton) is Skeleton3D:
			continue
		mesh.skeleton = mesh.get_path_to(skeleton)


func _find_skeleton(node: Node) -> Skeleton3D:
	if node is Skeleton3D:
		return node
	for child in node.get_children():
		var found := _find_skeleton(child)
		if found != null:
			return found
	return null


func _skinned_meshes(node: Node) -> Array[MeshInstance3D]:
	var out: Array[MeshInstance3D] = []
	if node is MeshInstance3D and (node as MeshInstance3D).skin != null:
		out.append(node as MeshInstance3D)
	for child in node.get_children():
		out.append_array(_skinned_meshes(child))
	return out


func _hide_builtin_props(node: Node) -> void:
	if node is MeshInstance3D:
		var keep := false
		for suffix in BODY_PART_SUFFIXES:
			if node.name.ends_with(suffix):
				keep = true
				break
		if not keep:
			(node as MeshInstance3D).visible = false
	for child in node.get_children():
		_hide_builtin_props(child)


func _model_scale() -> float:
	if kind == KIND_MOB:
		return MOB_SCALES.get(appearance, MOB_DEFAULT_SCALE)
	return MOB_DEFAULT_SCALE


func _model_path() -> String:
	if kind == KIND_MOB:
		return MOB_MODELS.get(appearance, MOB_FALLBACK_MODEL)
	if kind == KIND_NPC:
		return NPC_MODELS.get(appearance, NPC_FALLBACK_MODEL)
	return PLAYER_MODELS[appearance % PLAYER_MODELS.size()]


func _find_animation_player(node: Node) -> AnimationPlayer:
	if node is AnimationPlayer:
		return node
	for child in node.get_children():
		var found := _find_animation_player(child)
		if found != null:
			return found
	return null


# _configure_loops marks the looping clips as looping. One-shot clips (attacks,
# hits, death) are deliberately left alone so they end and hand control back.
# The looping set is every idle/walk/run the ANIMATIONS table can ask for, plus
# the generic fallbacks, so a new weapon entry needs no change here.
func _configure_loops() -> void:
	var looping := {"Idle": true, ANIM_WALK: true, ANIM_RUN: true}
	for aset in ANIMATIONS.values():
		for role in ["idle", "walk", "run"]:
			if aset.has(role):
				looping[aset[role]] = true
	for name in looping:
		if not _anim.has_animation(name):
			continue
		var clip := _anim.get_animation(name)
		clip.loop_mode = Animation.LOOP_LINEAR


func _find_bone_skeleton(node: Node) -> Skeleton3D:
	if node is Skeleton3D:
		return node
	for child in node.get_children():
		var found := _find_bone_skeleton(child)
		if found != null:
			return found
	return null


func _attach_weapon() -> void:
	if _weapon_node != null:
		_weapon_node.queue_free()
		_weapon_node = null

	var path = WEAPON_MODELS.get(weapon, "")
	if path == "":
		return

	if _weapon_holder == null:
		var skeleton := _find_bone_skeleton(_model)
		if skeleton == null:
			return
		var bone := skeleton.find_bone(WEAPON_BONE)
		if bone == -1:
			push_warning("EntityView: rig has no %s bone" % WEAPON_BONE)
			return
		_weapon_holder = BoneAttachment3D.new()
		_weapon_holder.bone_idx = bone
		skeleton.add_child(_weapon_holder)

	var packed: PackedScene = load(path)
	if packed == null:
		return
	_weapon_node = packed.instantiate()
	_weapon_holder.add_child(_weapon_node)


func _build_target_ring() -> void:
	var ring := MeshInstance3D.new()
	var torus := TorusMesh.new()
	# The ring tracks the body scale; a boss with a minion-sized ring reads as a
	# rendering bug rather than as a big skeleton.
	var scale_factor := _model_scale()
	torus.inner_radius = 0.55 * scale_factor
	torus.outer_radius = 0.7 * scale_factor
	ring.mesh = torus
	ring.position.y = 0.05
	var material := StandardMaterial3D.new()
	material.albedo_color = Color(1.0, 0.35, 0.3)
	material.emission_enabled = true
	material.emission = Color(0.8, 0.15, 0.1)
	material.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	ring.material_override = material
	ring.visible = false
	add_child(ring)
	_target_ring = ring


# ---------------------------------------------------------------- public API

# set_appearance applies the model and weapon the server reported. It is called
# after construction because Spawn carries both and _ready runs first.
func set_appearance(model_id: int, weapon_type: int) -> void:
	# Neither a ground item nor a stone has a rig to swap or a hand to fill.
	if kind == KIND_GROUND or kind == KIND_METIN:
		return
	var reload := model_id != appearance
	appearance = model_id
	weapon = weapon_type
	if reload:
		_load_model()
	else:
		_attach_weapon()
		_play_locomotion()


func set_weapon(weapon_type: int) -> void:
	if weapon == weapon_type or kind == KIND_GROUND or kind == KIND_METIN:
		return
	weapon = weapon_type
	_attach_weapon()
	_play_locomotion()


func set_moving(moving: bool) -> void:
	if _moving == moving:
		return
	_moving = moving
	_play_locomotion()


func set_targeted(on: bool) -> void:
	if _target_ring != null:
		_target_ring.visible = on


func set_health(current: int, maximum: int) -> void:
	hp = current
	max_hp = maximum
	_refresh_label()
	if hp > 0 and _dying:
		_dying = false
		_play_locomotion()

func set_invisible(invisible: bool) -> void:
	# For simplicity, we just toggle visibility of the entire node.
	# The server will clear this state when the timer expires or the player moves/attacks.
	self.visible = not invisible


func set_mounted(mounted: bool, p_horse_level: int) -> void:
	if kind != KIND_PLAYER:
		return
	is_mounted = mounted
	horse_level = p_horse_level
	if is_mounted:
		if _steed_node == null:
			_steed_node = _build_steed()
			add_child(_steed_node)
		_update_steed_visuals()
		_steed_node.visible = true
		if _model != null:
			_model.position.y = 0.85
	else:
		if _steed_node != null:
			_steed_node.visible = false
		if _model != null:
			_model.position.y = 0.0
	if _label != null:
		_label.position.y = _label_height()
	if _speech_label != null:
		_speech_label.position.y = _label_height() + 0.35


func _build_steed() -> Node3D:
	var steed := Node3D.new()
	steed.name = "Steed"

	_steed_coat_mat = StandardMaterial3D.new()
	_steed_saddle_mat = StandardMaterial3D.new()

	var dark_mat := StandardMaterial3D.new()
	dark_mat.albedo_color = Color(0.12, 0.12, 0.12)
	dark_mat.roughness = 0.9

	# Body
	var body_mesh := MeshInstance3D.new()
	var body_box := BoxMesh.new()
	body_box.size = Vector3(0.55, 0.55, 1.25)
	body_mesh.mesh = body_box
	body_mesh.position = Vector3(0.0, 0.72, 0.0)
	body_mesh.material_override = _steed_coat_mat
	steed.add_child(body_mesh)

	# Neck
	var neck_mesh := MeshInstance3D.new()
	var neck_box := BoxMesh.new()
	neck_box.size = Vector3(0.28, 0.45, 0.35)
	neck_mesh.mesh = neck_box
	neck_mesh.position = Vector3(0.0, 1.05, -0.5)
	neck_mesh.rotation.x = deg_to_rad(25.0)
	neck_mesh.material_override = _steed_coat_mat
	steed.add_child(neck_mesh)

	# Head
	var head_mesh := MeshInstance3D.new()
	var head_box := BoxMesh.new()
	head_box.size = Vector3(0.24, 0.28, 0.45)
	head_mesh.mesh = head_box
	head_mesh.position = Vector3(0.0, 1.25, -0.72)
	head_mesh.material_override = _steed_coat_mat
	steed.add_child(head_mesh)

	# Ears
	for x_offset in [-0.08, 0.08]:
		var ear := MeshInstance3D.new()
		var ear_box := BoxMesh.new()
		ear_box.size = Vector3(0.06, 0.14, 0.06)
		ear.mesh = ear_box
		ear.position = Vector3(x_offset, 1.45, -0.6)
		ear.material_override = _steed_coat_mat
		steed.add_child(ear)

	# 4 Legs
	var leg_positions := [
		Vector3(-0.2, 0.35, -0.42),
		Vector3(0.2, 0.35, -0.42),
		Vector3(-0.2, 0.35, 0.42),
		Vector3(0.2, 0.35, 0.42),
	]
	for pos in leg_positions:
		var leg := MeshInstance3D.new()
		var leg_box := BoxMesh.new()
		leg_box.size = Vector3(0.12, 0.7, 0.12)
		leg.mesh = leg_box
		leg.position = pos
		leg.material_override = _steed_coat_mat
		steed.add_child(leg)

		# Hoof
		var hoof := MeshInstance3D.new()
		var hoof_box := BoxMesh.new()
		hoof_box.size = Vector3(0.14, 0.1, 0.14)
		hoof.mesh = hoof_box
		hoof.position = Vector3(pos.x, 0.05, pos.z)
		hoof.material_override = dark_mat
		steed.add_child(hoof)

	# Saddle
	var saddle := MeshInstance3D.new()
	var saddle_box := BoxMesh.new()
	saddle_box.size = Vector3(0.60, 0.12, 0.55)
	saddle.mesh = saddle_box
	saddle.position = Vector3(0.0, 1.01, -0.05)
	saddle.material_override = _steed_saddle_mat
	steed.add_child(saddle)

	return steed


func _update_steed_visuals() -> void:
	if _steed_coat_mat == null or _steed_saddle_mat == null:
		return
	if horse_level >= 31:
		_steed_coat_mat.albedo_color = Color(0.20, 0.05, 0.05)
		_steed_coat_mat.roughness = 0.4
		_steed_saddle_mat.albedo_color = Color(0.95, 0.85, 0.30)
		_steed_saddle_mat.metallic = 0.9
		_steed_saddle_mat.roughness = 0.2
	elif horse_level >= 21:
		_steed_coat_mat.albedo_color = Color(0.12, 0.12, 0.15)
		_steed_coat_mat.roughness = 0.5
		_steed_saddle_mat.albedo_color = Color(0.88, 0.75, 0.22)
		_steed_saddle_mat.metallic = 0.8
		_steed_saddle_mat.roughness = 0.25
	elif horse_level >= 11:
		_steed_coat_mat.albedo_color = Color(0.85, 0.85, 0.88)
		_steed_coat_mat.roughness = 0.7
		_steed_saddle_mat.albedo_color = Color(0.65, 0.68, 0.72)
		_steed_saddle_mat.metallic = 0.6
		_steed_saddle_mat.roughness = 0.3
	else:
		_steed_coat_mat.albedo_color = Color(0.45, 0.25, 0.12)
		_steed_coat_mat.roughness = 0.85
		_steed_saddle_mat.albedo_color = Color(0.25, 0.15, 0.08)
		_steed_saddle_mat.metallic = 0.0
		_steed_saddle_mat.roughness = 0.9


func show_speech_bubble(text: String) -> void:
	if kind == KIND_GROUND or kind == KIND_METIN:
		return
	var display := text.substr(0, 60) + ("..." if text.length() > 60 else "")
	if _speech_label == null:
		_speech_label = Label3D.new()
		_speech_label.billboard = BaseMaterial3D.BILLBOARD_ENABLED
		_speech_label.no_depth_test = true
		_speech_label.font_size = 28
		_speech_label.pixel_size = 0.004
		_speech_label.outline_size = 10
		_speech_label.position.y = _label_height() + 0.35
		_speech_label.modulate = Color(1.0, 1.0, 1.0)
		add_child(_speech_label)
	_speech_label.text = display
	_speech_label.visible = true
	if not is_inside_tree():
		return
	var timer := get_tree().create_timer(SPEECH_DURATION)
	timer.timeout.connect(func():
		if is_instance_valid(_speech_label):
			_speech_label.visible = false)


func play_attack() -> void:
	# Hold for the clip's own length: Metin2 swing clips run 1.0-1.7s and differ
	# per weapon, so a fixed hold would cut a swing off mid-arc. Back-to-back
	# swings still restart it (server cooldown is world.PlayerAttackCooldown).
	_play_once(_anim_for("attack"), 0.0)


func play_hit() -> void:
	_spark()
	# A stone cannot flinch, so it flashes instead. Without this a player
	# swinging at a metin gets no feedback at all that the hit landed.
	if kind == KIND_METIN:
		_flash_metin()
		return
	# A hit reaction would fight with the attacker's own swing on a fast trade,
	# so it is capped short and never interrupts a death.
	_play_once(ANIM_HIT, 0.4)


# _spark is the impact effect: a one-shot burst of particles at chest height.
#
# Deliberately NOT an animation clip and deliberately without an ANIM_ constant.
# tools/check_assets.py collects every `const ANIM_*` out of this file and
# requires the name to exist in every character and mob GLB; an impact effect is
# not something a GLB carries, and giving it a constant would break
# `make check-assets` for nothing. Same reasoning as the metin stone's flash and
# the level-up ring.
func _spark() -> void:
	if _dying or not is_inside_tree():
		return
	var burst := GPUParticles3D.new()
	burst.amount = 14
	burst.lifetime = 0.35
	burst.one_shot = true
	burst.explosiveness = 1.0
	burst.position.y = _label_height() * 0.45
	burst.draw_pass_1 = _spark_mesh()
	burst.process_material = _spark_material()
	add_child(burst)
	burst.emitting = true
	# Freed by its own timer rather than left to accumulate: a mob under attack
	# takes a hit every few hundred milliseconds for as long as the fight lasts.
	var timer := get_tree().create_timer(burst.lifetime + 0.2)
	timer.timeout.connect(func():
		if is_instance_valid(burst):
			burst.queue_free())


func _spark_mesh() -> Mesh:
	var quad := QuadMesh.new()
	quad.size = Vector2(0.09, 0.09)
	var mat := StandardMaterial3D.new()
	mat.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	mat.transparency = BaseMaterial3D.TRANSPARENCY_ALPHA
	mat.billboard_mode = BaseMaterial3D.BILLBOARD_ENABLED
	mat.vertex_color_use_as_albedo = true
	mat.albedo_color = Color(1.0, 0.82, 0.42)
	mat.emission_enabled = true
	mat.emission = Color(1.0, 0.65, 0.25)
	mat.emission_energy_multiplier = 2.5
	quad.material = mat
	return quad


func _spark_material() -> ParticleProcessMaterial:
	var mat := ParticleProcessMaterial.new()
	mat.direction = Vector3(0, 1, 0)
	mat.spread = 75.0
	mat.initial_velocity_min = 1.4
	mat.initial_velocity_max = 3.2
	mat.gravity = Vector3(0, -6.5, 0)
	mat.scale_min = 0.5
	mat.scale_max = 1.2
	var fade := Gradient.new()
	fade.set_color(0, Color(1.0, 0.88, 0.55, 1.0))
	fade.set_color(1, Color(0.9, 0.35, 0.12, 0.0))
	var ramp := GradientTexture1D.new()
	ramp.gradient = fade
	mat.color_ramp = ramp
	return mat


func _flash_metin() -> void:
	if _metin_material == null or not is_inside_tree():
		return
	var tween := create_tween()
	tween.tween_property(_metin_material, "albedo_color", Color(0.75, 0.6, 0.85), 0.06)
	tween.tween_property(_metin_material, "albedo_color", Color(0.16, 0.14, 0.22), 0.22)


func play_pickup() -> void:
	_play_once(ANIM_PICKUP, 0.0)


func play_death() -> void:
	_dying = true
	set_targeted(false)
	if kind == KIND_METIN:
		_shatter()
		return
	if _anim != null and _anim.has_animation(ANIM_DEATH):
		_anim.play(ANIM_DEATH, 0.15)


# _shatter is the stone's death: it collapses into itself while a ring of debris
# is thrown outward. Everything is primitives and tweens, so it needs no clip
# and no asset.
func _shatter() -> void:
	if not is_inside_tree():
		return
	if _metin_mesh != null:
		var collapse := create_tween()
		collapse.set_parallel(true)
		collapse.tween_property(_metin_mesh, "scale", Vector3(1.35, 0.05, 1.35), METIN_SHATTER_TIME)
		if _metin_material != null:
			collapse.tween_property(_metin_material, "emission_energy_multiplier", 6.0, METIN_SHATTER_TIME * 0.4)

	for i in METIN_DEBRIS:
		var shard := MeshInstance3D.new()
		var box := BoxMesh.new()
		box.size = Vector3(0.28, 0.28, 0.28)
		shard.mesh = box
		var material := StandardMaterial3D.new()
		material.albedo_color = Color(0.20, 0.17, 0.26)
		material.emission_enabled = true
		material.emission = METIN_GLOW
		shard.material_override = material
		shard.position = Vector3(0.0, METIN_HEIGHT * 0.5, 0.0)
		add_child(shard)

		var angle := TAU * float(i) / float(METIN_DEBRIS)
		var away := Vector3(cos(angle) * 1.9, 0.1, sin(angle) * 1.9)
		var fling := create_tween()
		fling.set_parallel(true)
		fling.tween_property(shard, "position", shard.position + away, DEATH_LINGER)
		fling.tween_property(shard, "rotation", Vector3(angle, angle * 2.0, 0.0), DEATH_LINGER)
		fling.tween_property(material, "albedo_color:a", 0.0, DEATH_LINGER)

# play_death_then_free lets the corpse finish falling over before it disappears.
# The caller has already dropped this node from its entity map, so a respawn
# arriving in the meantime cannot be affected by the delayed free.
func play_death_then_free() -> void:
	play_death()
	var timer := get_tree().create_timer(DEATH_LINGER)
	timer.timeout.connect(queue_free)


# Level-up rings expand from the feet and fade. This is a mesh and a tween, not
# an animation clip, so it needs no ANIM_ constant -- check_assets.py requires
# every clip name in every model, and no model ships a level-up clip.
const LEVEL_UP_RING_DURATION := 0.9

func play_level_up() -> void:
	if kind == KIND_GROUND or kind == KIND_METIN:
		return
	_spawn_level_ring()
	get_tree().create_timer(0.2).timeout.connect(_spawn_level_ring)


func _spawn_level_ring() -> void:
	if not is_inside_tree():
		return
	var ring := MeshInstance3D.new()
	var torus := TorusMesh.new()
	var scale_factor := _model_scale()
	torus.inner_radius = 0.5 * scale_factor
	torus.outer_radius = 0.65 * scale_factor
	ring.mesh = torus
	ring.position.y = 0.05
	var material := StandardMaterial3D.new()
	material.albedo_color = Color(1.0, 0.85, 0.3, 1.0)
	material.emission_enabled = true
	material.emission = Color(1.0, 0.7, 0.2)
	material.shading_mode = BaseMaterial3D.SHADING_MODE_UNSHADED
	material.transparency = BaseMaterial3D.TRANSPARENCY_ALPHA
	ring.material_override = material
	ring.scale = Vector3(0.2, 1.0, 0.2)
	add_child(ring)
	var tween := create_tween().set_parallel(true)
	tween.tween_property(ring, "scale", Vector3(3.5, 1.0, 3.5), LEVEL_UP_RING_DURATION)
	tween.tween_property(material, "albedo_color:a", 0.0, LEVEL_UP_RING_DURATION)
	tween.chain().tween_callback(ring.queue_free)


# ---------------------------------------------------------------- animation

func _anim_for(role: String) -> String:
	var set = ANIMATIONS.get(weapon, ANIMATIONS[WEAPON_UNARMED])
	return set.get(role, "")


# _locomotion_clip is the clip the entity should be playing right now given its
# weapon and whether it is moving. It prefers the weapon-specific walk/run/idle
# and falls back to the generic Running_A / Walking_A / Idle that every rig
# ships, so KayKit players and mobs keep working unchanged.
func _locomotion_clip() -> String:
	if _anim == null:
		return "Idle"
	if _moving:
		var role := "run" if _run_speed() else "walk"
		var c := _anim_for(role)
		if c != "" and _anim.has_animation(c):
			return c
		return ANIM_RUN if _run_speed() else ANIM_WALK
	var idle := _anim_for("idle")
	return idle if (idle != "" and _anim.has_animation(idle)) else "Idle"


func _play_locomotion() -> void:
	if _anim == null or _dying:
		return
	if Time.get_ticks_msec() * 0.001 < _busy_until:
		return
	var wanted := _locomotion_clip()
	if not _anim.has_animation(wanted):
		wanted = "Idle"
	if _anim.current_animation != wanted:
		_anim.play(wanted, 0.2)


# Players move at world.PlayerMoveSpeed (5 units/second) against a character
# roughly 1.4 units tall, which reads as a run. Mobs move at 2.6-3.6 from their
# protos, which reads as a walk. The client does not know a mob's exact speed,
# and this split is close enough that nothing looks like it is skating.
func _run_speed() -> bool:
	return kind == KIND_PLAYER


# _play_once plays a one-shot clip and blocks locomotion from overriding it.
# duration <= 0 means "hold for the clip's whole length"; a positive duration is
# a ceiling, for reactions that must stay shorter than the clip.
func _play_once(name: String, duration: float) -> void:
	if _anim == null or _dying or name == "" or not _anim.has_animation(name):
		return
	var hold := duration if duration > 0.0 else _anim.get_animation(name).length
	_busy_until = Time.get_ticks_msec() * 0.001 + hold
	_anim.play(name, 0.1)


func _process(delta: float) -> void:
	if _anim != null and not _dying and Time.get_ticks_msec() * 0.001 >= _busy_until:
		# Fall back to locomotion once a one-shot clip has had its moment.
		if _anim.current_animation != _locomotion_clip():
			_play_locomotion()

	if is_local or _dying:
		return
	# A stone never moves and never turns, so interpolating toward its own
	# position every frame would be pure work.
	if kind != KIND_GROUND and kind != KIND_METIN:
		position = position.lerp(target_position, minf(1.0, delta * INTERP_SPEED))
		rotation.y = lerp_angle(rotation.y, target_yaw, minf(1.0, delta * INTERP_SPEED))
		if terrain != null:
			position.y = terrain.height_at(position.x, position.z)


# current_animation is exposed for the debug overlay: "is it animating?" should
# be answerable from the screen, not from a log.
func current_animation() -> String:
	return "" if _anim == null else _anim.current_animation


static func alignment_title(val: int) -> String:
	if val >= 12000:
		return "[Chivalric] "
	elif val >= 8000:
		return "[Noble] "
	elif val >= 4000:
		return "[Good] "
	elif val >= 1000:
		return "[Friendly] "
	elif val <= -12000:
		return "[Cruel] "
	elif val <= -8000:
		return "[Malicious] "
	elif val <= -4000:
		return "[Fraudulent] "
	elif val <= -1:
		return "[Aggressive] "
	return ""


static func alignment_tier_name(val: int) -> String:
	if val >= 12000:
		return "Chivalric"
	elif val >= 8000:
		return "Noble"
	elif val >= 4000:
		return "Good"
	elif val >= 1000:
		return "Friendly"
	elif val >= 0:
		return "Neutral"
	elif val >= -3999:
		return "Aggressive"
	elif val >= -7999:
		return "Fraudulent"
	elif val >= -11999:
		return "Malicious"
	else:
		return "Cruel"


func _refresh_label() -> void:
	if _label == null:
		return
	if kind == KIND_GROUND:
		_label.text = entity_name
		_label.modulate = Color(1.0, 0.9, 0.4)
		return
	if kind == KIND_NPC:
		_label.text = entity_name
		_label.modulate = Color(0.3, 0.85, 1.0)
		return
	if kind == KIND_PLAYER:
		var title := alignment_title(alignment)
		var prefix := "[Aggressive] " if (pvp_flag and title != "[Aggressive] ") else ""
		_label.text = "%s%s%s\n%d/%d" % [prefix, title, entity_name, hp, max_hp]
		var col := Color(1.0, 1.0, 1.0)
		if pvp_flag or alignment < 0:
			col = Color(1.0, 0.25, 0.25)
		elif empire == 1:
			col = Color(1.0, 0.45, 0.45) # Shinsoo (Red)
		elif empire == 2:
			col = Color(1.0, 0.95, 0.35) # Chunjo (Yellow)
		elif empire == 3:
			col = Color(0.45, 0.75, 1.0) # Jinno (Blue)
		_label.modulate = col
		return

	_label.text = "%s\n%d/%d" % [entity_name, hp, max_hp]
	var ratio := 0.0 if max_hp <= 0 else float(hp) / float(max_hp)
	_label.modulate = Color(1.0, 0.35 + 0.65 * ratio, 0.35 + 0.65 * ratio)
