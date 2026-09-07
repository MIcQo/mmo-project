# Character list and creation.
extends Control

var _list: ItemList
var _name_field: LineEdit
var _class_pick: OptionButton
var _gender_pick: OptionButton
var _empire_pick: OptionButton
var _status: Label
var _chars: Array = []

# Class order here * 2 + gender must equal the wire appearance index and the
# PLAYER_MODELS order in EntityView.gd / world.PlayerAppearanceCount.
const CLASSES := ["Warrior", "Assassin", "Sura", "Shaman"]
const GENDERS := ["Male", "Female"]
const EMPIRES := ["Shinsoo", "Chunjo", "Jinno"]

# The server pushes a character list on login *and* answers the CharListReq this
# screen sends, so char_list can fire twice. Without this guard the autologin
# path enters the world twice and the second CharSelect arrives after the
# session is already in-world.
var _entering := false


func _init() -> void:
	set_anchors_preset(Control.PRESET_FULL_RECT)


func _ready() -> void:
	var panel := PanelContainer.new()
	panel.set_anchors_preset(Control.PRESET_CENTER)
	panel.position = Vector2(-200, -180)
	panel.custom_minimum_size = Vector2(400, 360)
	add_child(panel)

	var box := VBoxContainer.new()
	box.add_theme_constant_override("separation", 8)
	panel.add_child(box)

	var title := Label.new()
	title.text = "Choose a character"
	title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	box.add_child(title)

	_list = ItemList.new()
	_list.custom_minimum_size = Vector2(380, 180)
	_list.item_activated.connect(func(_i): _on_enter_pressed())
	box.add_child(_list)

	var enter_btn := Button.new()
	enter_btn.text = "Enter world"
	enter_btn.pressed.connect(_on_enter_pressed)
	box.add_child(enter_btn)

	var look := HBoxContainer.new()
	box.add_child(look)
	_class_pick = OptionButton.new()
	for c in CLASSES:
		_class_pick.add_item(c)
	_class_pick.selected = 0
	look.add_child(_class_pick)
	_gender_pick = OptionButton.new()
	for g in GENDERS:
		_gender_pick.add_item(g)
	_gender_pick.selected = 0
	look.add_child(_gender_pick)
	_empire_pick = OptionButton.new()
	for e in EMPIRES:
		_empire_pick.add_item(e)
	_empire_pick.selected = 0
	look.add_child(_empire_pick)

	var row := HBoxContainer.new()
	box.add_child(row)
	_name_field = LineEdit.new()
	_name_field.placeholder_text = "New character name"
	_name_field.custom_minimum_size = Vector2(240, 0)
	_name_field.text_submitted.connect(func(_t): _on_create_pressed())
	row.add_child(_name_field)
	var create_btn := Button.new()
	create_btn.text = "Create"
	create_btn.pressed.connect(_on_create_pressed)
	row.add_child(create_btn)

	_status = Label.new()
	_status.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	box.add_child(_status)

	Net.char_list.connect(_on_char_list)
	Net.create_character_result.connect(_on_create_result)
	Net.server_error.connect(_on_server_error)

	# The list the server pushed at login was emitted before this screen
	# existed, so ask for it again rather than racing the signal.
	Net.send(Packets.CharListReq.new())


func _on_char_list(chars: Array) -> void:
	_chars = chars
	_list.clear()
	for c in chars:
		var emp_name := "Shinsoo"
		if c.empire == 2:
			emp_name = "Chunjo"
		elif c.empire == 3:
			emp_name = "Jinno"
		_list.add_item("%s   (Lv. %d %s)   %d/%d HP" % [c.name, c.level, emp_name, c.hp, c.max_hp])
	if not chars.is_empty():
		_list.select(0)
	else:
		_status.text = "No characters yet -- create one below."

	# Counterpart to the login autologin: pick or create a character without
	# manual input, so a headless smoke test reaches the world.
	var auto_char := OS.get_environment("MMO_AUTOLOGIN_CHAR")
	if auto_char == "" or _entering:
		return
	for i in chars.size():
		if chars[i].name == auto_char:
			_list.select(i)
			_on_enter_pressed()
			return
	_name_field.text = auto_char
	_on_create_pressed()


func _on_enter_pressed() -> void:
	if _entering:
		return
	var selected := _list.get_selected_items()
	if selected.is_empty() or _chars.is_empty():
		_status.text = "Select a character first."
		return
	_entering = true
	var pkt := Packets.CharSelect.new()
	pkt.char_id = _chars[selected[0]].id
	Net.send(pkt)
	_status.text = "Entering world..."


func _on_create_pressed() -> void:
	var wanted := _name_field.text.strip_edges()
	if wanted == "":
		_status.text = "Enter a name."
		return
	var pkt := Packets.CreateCharacter.new()
	pkt.name = wanted
	pkt.appearance = _class_pick.selected * GENDERS.size() + _gender_pick.selected
	pkt.empire = _empire_pick.selected + 1
	Net.send(pkt)
	_status.text = "Creating %s the %s %s (%s)..." % [
		wanted, GENDERS[_gender_pick.selected], CLASSES[_class_pick.selected], EMPIRES[_empire_pick.selected]]


func _on_create_result(ok: bool, reason: String) -> void:
	if ok:
		_name_field.text = ""
		_status.text = "Character created."
	else:
		_status.text = reason


func _on_server_error(_code: int, message: String) -> void:
	_status.text = message
