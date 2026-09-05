# The heads-up display, laid out the way Metin2 lays one out.
#
# The reference is the element map on the Gameforge wiki, and the numbering in
# the comments below is that page's: vitals bottom-left (17/19/20), quickslots
# bottom-centre (23), window toggles bottom-right (26), the radar top-right
# (10-15), chat above the vitals (21), and the character (3) and inventory (2)
# windows as panels down the left and right edges.
#
# Where a system does not exist yet the control is drawn and disabled rather
# than omitted -- the quickslots, the equipment doll, the skills tab. A HUD that
# grows a new region every time a phase lands never settles; one that starts the
# right shape only gains contents.
#
# It is laid out once against 1280x720 and scaled by the engine
# (`canvas_items` stretch, `expand` aspect), so a bigger window means bigger
# HUD rather than a HUD stranded in the corner. Everything anchors to an edge,
# which is what keeps it in the right place when the aspect ratio changes.
extends CanvasLayer

const CharacterWindowScene := preload("res://scenes/ui/CharacterWindow.tscn")
const InventoryWindowScene := preload("res://scenes/ui/InventoryWindow.tscn")
const RespawnDialogScene := preload("res://scenes/ui/RespawnDialog.tscn")
const BigMapScene := preload("res://scenes/ui/BigMap.tscn")

# Metin2's quickslot bar is two rows of four (23a and 23b).
const QUICKSLOT_ROWS := 2
const QUICKSLOT_COLUMNS := 4
const CHAT_LINES := 7

# Emitted rather than wired straight to World, so the HUD stays a leaf: it knows
# what was clicked, not what that means.
signal stat_allocated(stat: int)
signal respawn_requested(type: int)
signal minimap_zoom(delta: int)

@onready var _root: Control = $Root
@onready var _damage_numbers: Control = $Root/DamageNumbers
@onready var _target_frame: PanelContainer = $Root/TargetFrame
@onready var _target_name: Label = $Root/TargetFrame/Rows/Name
@onready var _target_health: ProgressBar = $Root/TargetFrame/Rows/Health
@onready var _minimap: TextureRect = $Root/Radar/View
@onready var _coords: Label = $Root/Radar/Coords
@onready var _chat: VBoxContainer = $Root/Chat/Lines
@onready var _vitals: VBoxContainer = $Root/Vitals
@onready var _quickslots: VBoxContainer = $Root/Quickslots
@onready var _window_buttons: HBoxContainer = $Root/WindowButtons
@onready var _debug: Label = $Root/Debug
@onready var _help: PanelContainer = $Root/Help
@onready var _help_text: Label = $Root/Help/Text

var _character_window: Control = null
var _inventory_window: Control = null
var _big_map: Control = null
var _respawn_dialog: Control = null

# The three bars of element 19, plus the experience bar of element 20.
var _bars := {}
var _chat_lines: Array[String] = []

const HELP := """WASD           move, relative to the camera
Left click     walk there, or target and attack what you clicked
Hold left      keep attacking the target
Q / E          rotate the camera        Right-drag  free look
Wheel          zoom                     Tab         cycle target
Space          attack target            X           loot nearest drop
C              character window         I           inventory
M              world map                H           this help
F1             debug overlay and tile grid
F2             screenshot"""


func _ready() -> void:
	# 19a HP, 19b MP, 19c stamina, then 20 EXP. Horizontal bars stacked in the
	# bottom-left corner, which is where Metin2 puts them -- not orbs.
	_add_bar("hp", "HP", Color(0.72, 0.14, 0.12))
	_add_bar("sp", "MP", Color(0.16, 0.32, 0.74))
	_add_bar("stamina", "SP", Color(0.72, 0.60, 0.16))
	_add_bar("exp", "EXP", Color(0.30, 0.62, 0.26))

	for row in QUICKSLOT_ROWS:
		var bar := HBoxContainer.new()
		bar.add_theme_constant_override("separation", 4)
		bar.alignment = BoxContainer.ALIGNMENT_CENTER
		for column in QUICKSLOT_COLUMNS:
			bar.add_child(_make_quickslot(row * QUICKSLOT_COLUMNS + column))
		_quickslots.add_child(bar)

	_character_window = CharacterWindowScene.instantiate()
	_root.add_child(_character_window)
	_character_window.stat_allocated.connect(func(stat: int): stat_allocated.emit(stat))

	_inventory_window = InventoryWindowScene.instantiate()
	_root.add_child(_inventory_window)

	_big_map = BigMapScene.instantiate()
	_root.add_child(_big_map)

	_respawn_dialog = RespawnDialogScene.instantiate()
	_root.add_child(_respawn_dialog)
	_respawn_dialog.respawn_requested.connect(func(type: int): respawn_requested.emit(type))

	# 26a-e. Metin2's are icons; these are letters until there is art to put on
	# them, and the two with nothing behind them are disabled rather than absent.
	_add_window_button("C", "Character", toggle_character_window)
	_add_window_button("I", "Inventory", toggle_inventory)
	_add_window_button("A", "Friends", Callable(), "friends are Phase 7")
	_add_window_button("G", "Guild", Callable(), "guilds are Phase 7")
	_add_window_button("H", "Help", toggle_help)

	# Element 12 lives with the radar, not with the 26a-e group along the bottom.
	$Root/Radar/MapToggle.pressed.connect(toggle_big_map)
	$Root/Radar/ZoomIn.pressed.connect(func(): minimap_zoom.emit(-1))
	$Root/Radar/ZoomOut.pressed.connect(func(): minimap_zoom.emit(1))

	# Metin2's chat text floats over the world with no panel behind it, and an
	# empty dark box in the corner of a quiet field looks like a bug. The panel
	# is kept as the layout anchor and only its background is dropped.
	$Root/Chat.add_theme_stylebox_override("panel", StyleBoxEmpty.new())

	_help_text.text = HELP
	for i in CHAT_LINES:
		var line := Label.new()
		line.modulate = Color(1.0, 0.95, 0.78)
		line.mouse_filter = Control.MOUSE_FILTER_IGNORE
		_chat.add_child(line)
	_refresh_chat()


# ---------------------------------------------------------------- construction

func _add_bar(key: String, caption: String, fill: Color) -> void:
	var row := HBoxContainer.new()
	row.add_theme_constant_override("separation", 6)

	var label := Label.new()
	label.text = caption
	label.custom_minimum_size = Vector2(30, 0)
	row.add_child(label)

	var bar := ProgressBar.new()
	bar.custom_minimum_size = Vector2(0, 13)
	bar.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	bar.size_flags_vertical = Control.SIZE_SHRINK_CENTER
	bar.max_value = 1.0
	bar.value = 0.0
	bar.show_percentage = false
	var fill_style := StyleBoxFlat.new()
	fill_style.bg_color = fill
	bar.add_theme_stylebox_override("fill", fill_style)
	row.add_child(bar)

	# The numbers sit on the bar in Metin2. Here they follow it, which reads the
	# same at this size and does not need a font with an outline to stay legible.
	var value := Label.new()
	value.text = "-"
	value.custom_minimum_size = Vector2(74, 0)
	value.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
	row.add_child(value)

	_vitals.add_child(row)
	_bars[key] = {"bar": bar, "value": value}


# The quickslots are empty and wired to nothing: skills are Phase 5 and usable
# items are Phase 4. They exist because the bar is the shape of Metin2's bar,
# and reserving the space honestly beats inventing a mechanic to fill it.
func _make_quickslot(index: int) -> Control:
	var slot := Panel.new()
	slot.name = "Slot%d" % (index + 1)
	slot.custom_minimum_size = Vector2(40, 40)
	slot.mouse_filter = Control.MOUSE_FILTER_IGNORE

	var number := Label.new()
	number.text = str(index + 1)
	number.position = Vector2(4, 1)
	number.modulate = Color(1, 1, 1, 0.35)
	number.mouse_filter = Control.MOUSE_FILTER_IGNORE
	slot.add_child(number)
	return slot


func _add_window_button(text: String, tooltip: String, action: Callable,
		disabled_reason: String = "") -> void:
	var button := Button.new()
	button.text = text
	button.custom_minimum_size = Vector2(38, 34)
	# Space is attack, and a focused Button treats Space as a press.
	button.focus_mode = Control.FOCUS_NONE
	if disabled_reason != "":
		button.disabled = true
		button.tooltip_text = "%s -- %s" % [tooltip, disabled_reason]
	else:
		button.tooltip_text = tooltip
		button.pressed.connect(action)
	_window_buttons.add_child(button)


# ---------------------------------------------------------------- what World calls

func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_set_bar("hp", hp, max_hp)
	_set_bar("sp", sp, max_sp)
	# Stamina is not a server-side resource yet. Shown full rather than dashed,
	# because an empty bar in the corner reads as a bug and a missing one moves
	# everything below it once stamina lands.
	_set_bar("stamina", max_sp, max_sp)
	if _character_window != null:
		_character_window.set_vitals(hp, max_hp, sp, max_sp)


func _set_bar(key: String, value: int, maximum: int) -> void:
	var entry = _bars.get(key)
	if entry == null:
		return
	entry.bar.max_value = maxf(float(maximum), 1.0)
	entry.bar.value = float(value)
	# Dashes until the server has said something, never a guess.
	entry.value.text = "-" if maximum <= 0 else "%d / %d" % [value, maximum]


func set_status(pkt) -> void:
	if _character_window != null:
		_character_window.set_status(pkt)
	if pkt == null:
		return
	var entry = _bars["exp"]
	entry.bar.max_value = maxf(float(pkt.exp_next), 1.0)
	entry.bar.value = float(pkt.exp) if pkt.exp_next > 0 else entry.bar.max_value
	entry.value.text = "Lv %d" % pkt.level


func set_identity(character_name: String) -> void:
	if _character_window != null:
		_character_window.set_identity(character_name)


func set_target(entity_name: String, hp: int, max_hp: int) -> void:
	_target_frame.visible = true
	_target_name.text = entity_name
	_target_health.max_value = maxf(float(max_hp), 1.0)
	_target_health.value = float(hp)


func clear_target() -> void:
	_target_frame.visible = false


func set_inventory(items: Dictionary) -> void:
	if _inventory_window != null:
		_inventory_window.set_items(items)


func set_weapon(weapon_name: String) -> void:
	if _inventory_window != null:
		_inventory_window.set_weapon(weapon_name)


func set_debug(text: String) -> void:
	_debug.text = text


func set_debug_visible(visible_now: bool) -> void:
	_debug.visible = visible_now


func toggle_character_window() -> void:
	if _character_window != null:
		_character_window.visible = not _character_window.visible


func toggle_inventory() -> void:
	if _inventory_window != null:
		_inventory_window.visible = not _inventory_window.visible


func toggle_big_map() -> void:
	if _big_map != null:
		_big_map.visible = not _big_map.visible


func big_map() -> Control:
	return _big_map


func toggle_help() -> void:
	_help.visible = not _help.visible


func show_respawn() -> void:
	if _respawn_dialog != null:
		_respawn_dialog.visible = true


func hide_respawn() -> void:
	if _respawn_dialog != null:
		_respawn_dialog.visible = false


func log_line(line: String) -> void:
	_chat_lines.append(line)
	while _chat_lines.size() > CHAT_LINES:
		_chat_lines.pop_front()
	_refresh_chat()


func _refresh_chat() -> void:
	var children := _chat.get_children()
	# Oldest at the top, and the block sits bottom-aligned, so a quiet moment
	# leaves blank rows above rather than shifting everything.
	var offset := children.size() - _chat_lines.size()
	for i in children.size():
		var label := children[i] as Label
		label.text = "" if i < offset else _chat_lines[i - offset]


func minimap() -> TextureRect:
	return _minimap


func set_coords(x: float, y: float) -> void:
	_coords.text = "%d, %d" % [int(x), int(y)]


func set_server(text: String) -> void:
	$Root/Server.text = text


func damage_numbers() -> Control:
	return _damage_numbers
