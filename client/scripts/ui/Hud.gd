# The heads-up display.
#
# Replaces World._build_hud, which assembled bare Labels at hardcoded 1280x720
# pixel offsets. Main.gd's header says each screen builds its UI in code "so
# there are no scene files to drift"; this reverses that for the HUD
# deliberately. The reason the old rule held is that code is diffable and a
# .tscn is not; the reason it stops holding here is that an anchored, themed
# bottom bar with orbs and a minimap is layout work, and expressing layout as a
# sequence of assignments is how a HUD ends up only correct at one resolution.
#
# World owns the game; this owns the chrome. Everything World needs is a method
# on this node, so the two do not reach into each other's trees.
extends CanvasLayer

const StatusWindowScene := preload("res://scenes/ui/StatusWindow.tscn")
const RespawnDialogScene := preload("res://scenes/ui/RespawnDialog.tscn")
const OrbShader := preload("res://shaders/orb.gdshader")

const QUICKSLOTS := 8
const LOG_LINES := 7

# Emitted rather than wired straight to World, so the HUD stays a leaf: it knows
# what was clicked, not what that means.
signal stat_allocated(stat: int)
signal respawn_requested(type: int)

@onready var _root: Control = $Root
@onready var _damage_numbers: Control = $Root/DamageNumbers
@onready var _target_frame: PanelContainer = $Root/TargetFrame
@onready var _target_name: Label = $Root/TargetFrame/Rows/Name
@onready var _target_health: ProgressBar = $Root/TargetFrame/Rows/Health
@onready var _minimap: TextureRect = $Root/Minimap/Box/View
@onready var _coords: Label = $Root/Minimap/Box/Coords
@onready var _message_log: VBoxContainer = $Root/MessageLog
@onready var _debug: Label = $Root/Debug
@onready var _quickslots: HBoxContainer = $Root/BottomBar/Columns/Middle/Quickslots
@onready var _level: Label = $Root/BottomBar/Columns/Middle/ExpRow/Level
@onready var _exp: ProgressBar = $Root/BottomBar/Columns/Middle/ExpRow/Exp
@onready var _hp_orb: Control = $Root/BottomBar/Columns/HPOrb
@onready var _sp_orb: Control = $Root/BottomBar/Columns/SPOrb
@onready var _inventory_panel: PanelContainer = $Root/Inventory
@onready var _inventory_items: Label = $Root/Inventory/Box/Items
@onready var _help: PanelContainer = $Root/Help
@onready var _help_text: Label = $Root/Help/Text

var _status_window: Control = null
var _respawn_dialog: Control = null
var _hp_material: ShaderMaterial = null
var _sp_material: ShaderMaterial = null
var _log_lines: Array[String] = []

const HELP := """WASD           move, relative to the camera
Left click     walk there, or target and attack what you clicked
Hold left      keep attacking the target
Q / E          rotate the camera        Right-drag  free look
Wheel          zoom                     Tab         cycle target
Space          attack target            X           loot nearest drop
C              character window         I           inventory
H              this help                F1          debug overlay and tile grid
F2             screenshot"""


func _ready() -> void:
	_hp_material = _make_orb(_hp_orb, Color(0.72, 0.12, 0.12))
	_sp_material = _make_orb(_sp_orb, Color(0.16, 0.34, 0.72))

	for i in QUICKSLOTS:
		_quickslots.add_child(_make_quickslot(i))

	_status_window = StatusWindowScene.instantiate()
	_root.add_child(_status_window)
	_status_window.stat_allocated.connect(func(stat: int): stat_allocated.emit(stat))

	_respawn_dialog = RespawnDialogScene.instantiate()
	_root.add_child(_respawn_dialog)
	_respawn_dialog.respawn_requested.connect(func(type: int): respawn_requested.emit(type))

	_help_text.text = HELP
	for i in LOG_LINES:
		var line := Label.new()
		line.modulate = Color(1.0, 0.95, 0.78)
		line.mouse_filter = Control.MOUSE_FILTER_IGNORE
		_message_log.add_child(line)
	_refresh_log()


# ---------------------------------------------------------------- the bottom bar

func _make_orb(host: Control, liquid: Color) -> ShaderMaterial:
	var mat := ShaderMaterial.new()
	mat.shader = OrbShader
	mat.set_shader_parameter("liquid", liquid)
	mat.set_shader_parameter("fill", 1.0)

	var face := ColorRect.new()
	face.name = "Face"
	face.set_anchors_preset(Control.PRESET_FULL_RECT)
	face.material = mat
	face.mouse_filter = Control.MOUSE_FILTER_IGNORE
	host.add_child(face)

	var label := Label.new()
	label.name = "Value"
	label.set_anchors_preset(Control.PRESET_FULL_RECT)
	label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	label.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
	label.mouse_filter = Control.MOUSE_FILTER_IGNORE
	label.text = "-"
	host.add_child(label)
	return mat


# The quickslots are empty and wired to nothing: skills are Phase 5 and items
# are Phase 4. They exist because the bar is the shape of Metin2's bar, and
# reserving the space honestly beats inventing a mechanic to fill it.
func _make_quickslot(index: int) -> Control:
	var slot := Panel.new()
	slot.name = "Slot%d" % (index + 1)
	slot.custom_minimum_size = Vector2(42, 42)
	slot.mouse_filter = Control.MOUSE_FILTER_IGNORE

	var number := Label.new()
	number.text = str(index + 1)
	number.position = Vector2(4, 1)
	number.modulate = Color(1, 1, 1, 0.35)
	number.mouse_filter = Control.MOUSE_FILTER_IGNORE
	slot.add_child(number)
	return slot


# ---------------------------------------------------------------- what World calls

func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_set_orb(_hp_orb, _hp_material, hp, max_hp)
	_set_orb(_sp_orb, _sp_material, sp, max_sp)
	if _status_window != null:
		_status_window.set_vitals(hp, max_hp, sp, max_sp)


func _set_orb(host: Control, mat: ShaderMaterial, value: int, maximum: int) -> void:
	var fill := 0.0 if maximum <= 0 else clampf(float(value) / float(maximum), 0.0, 1.0)
	mat.set_shader_parameter("fill", fill)
	var label := host.get_node_or_null("Value") as Label
	if label != null:
		# Dashes until the server has said something, never a guess.
		label.text = "-" if maximum <= 0 else "%d" % value


func set_status(pkt) -> void:
	if _status_window != null:
		_status_window.set_status(pkt)
	if pkt == null:
		return
	_level.text = "Lv %d" % pkt.level
	_exp.max_value = maxf(float(pkt.exp_next), 1.0)
	_exp.value = float(pkt.exp) if pkt.exp_next > 0 else _exp.max_value


func set_target(entity_name: String, hp: int, max_hp: int) -> void:
	_target_frame.visible = true
	_target_name.text = entity_name
	_target_health.max_value = maxf(float(max_hp), 1.0)
	_target_health.value = float(hp)


func clear_target() -> void:
	_target_frame.visible = false


func set_inventory(lines: Array[String]) -> void:
	_inventory_items.text = "(empty)" if lines.is_empty() else "\n".join(lines)


func set_debug(text: String) -> void:
	_debug.text = text


func set_debug_visible(visible_now: bool) -> void:
	_debug.visible = visible_now


func toggle_status_window() -> void:
	if _status_window != null:
		_status_window.visible = not _status_window.visible


func toggle_inventory() -> void:
	_inventory_panel.visible = not _inventory_panel.visible


func toggle_help() -> void:
	_help.visible = not _help.visible


func show_respawn() -> void:
	if _respawn_dialog != null:
		_respawn_dialog.visible = true


func hide_respawn() -> void:
	if _respawn_dialog != null:
		_respawn_dialog.visible = false


func log_line(line: String) -> void:
	_log_lines.append(line)
	while _log_lines.size() > LOG_LINES:
		_log_lines.pop_front()
	_refresh_log()


func _refresh_log() -> void:
	var children := _message_log.get_children()
	# Oldest at the top, and the block sits bottom-aligned, so a quiet moment
	# leaves blank rows above rather than shifting everything.
	var offset := children.size() - _log_lines.size()
	for i in children.size():
		var label := children[i] as Label
		label.text = "" if i < offset else _log_lines[i - offset]


func minimap() -> TextureRect:
	return _minimap


func set_coords(x: float, y: float) -> void:
	_coords.text = "%d, %d" % [int(x), int(y)]


func damage_numbers() -> Control:
	return _damage_numbers
