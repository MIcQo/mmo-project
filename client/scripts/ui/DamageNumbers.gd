# Floating damage numbers.
#
# They are Labels on a Control that follow the unprojected world position of
# whatever was hit, then drift up and fade. Deliberately not an animation clip:
# tools/check_assets.py requires every ANIM_* name in EntityView to exist in
# every character and mob GLB, and a number over a skeleton's head is not
# something a GLB can carry.
extends Control

const RISE := 46.0
const LIFETIME := 0.9
# Pooled, because a pack of six mobs swinging at 20 Hz would otherwise allocate
# a Label per hit and leave the GC to notice.
const POOL_SIZE := 32

const COLOR_TAKEN := Color(0.95, 0.32, 0.28)
const COLOR_DEALT := Color(1.0, 0.88, 0.55)
const COLOR_CRIT := Color(1.0, 0.3, 0.0)
const COLOR_BLOCK := Color(0.3, 0.6, 1.0)
const COLOR_DODGE := Color(0.8, 0.8, 0.8)

var _pool: Array[Label] = []
var _live: Array[Dictionary] = []


func _ready() -> void:
	for i in POOL_SIZE:
		var label := Label.new()
		label.visible = false
		label.mouse_filter = Control.MOUSE_FILTER_IGNORE
		label.add_theme_font_size_override("font_size", 18)
		add_child(label)
		_pool.append(label)


# show_damage takes the world position of the target; the camera turns it into a
# screen position every frame, so a number stays over its victim as the victim
# walks and the camera orbits.
func show_damage(amount: int, world_position: Vector3, taken_by_local: bool, flags: int = 0) -> void:
	if _pool.is_empty():
		return
	var label: Label = _pool.pop_back()
	if (flags & Packets.DAMAGE_FLAG_DODGE) != 0:
		label.text = "MISS"
		label.modulate = COLOR_DODGE
	elif (flags & Packets.DAMAGE_FLAG_BLOCK) != 0:
		label.text = "BLOCK"
		label.modulate = COLOR_BLOCK
	elif (flags & Packets.DAMAGE_FLAG_CRITICAL) != 0:
		label.text = "%d!" % amount
		label.modulate = COLOR_CRIT
	else:
		label.text = str(amount)
		label.modulate = COLOR_TAKEN if taken_by_local else COLOR_DEALT

	label.visible = true
	_live.append({
		"label": label,
		"world": world_position,
		"age": 0.0,
		# A small horizontal spread, so two hits in the same tick do not stack
		# into one illegible number.
		"drift": randf_range(-18.0, 18.0),
	})


func tick(delta: float, camera: Camera3D) -> void:
	if camera == null:
		return
	var still_live: Array[Dictionary] = []
	for entry in _live:
		entry.age += delta
		if entry.age >= LIFETIME:
			entry.label.visible = false
			_pool.append(entry.label)
			continue
		var t: float = entry.age / LIFETIME
		var world: Vector3 = entry.world + Vector3(0.0, 1.9, 0.0)
		if camera.is_position_behind(world):
			entry.label.visible = false
		else:
			entry.label.visible = true
			var screen := camera.unproject_position(world)
			entry.label.position = screen + Vector2(entry.drift - 12.0, -RISE * t)
			entry.label.modulate.a = 1.0 - t * t
		still_live.append(entry)
	_live = still_live
