# The character window, laid out from the client screenshot.
#
# Reading down: portrait and name, then Level with EXP and Necessary EXP beside
# it, then a "Character Status" block pairing each status point with what it
# bought, then "Attributes", then the four tabs along the bottom.
#
# The labels are the original's own wording, which is not always what this
# codebase calls things internally -- "Attack Rate" is the attack speed the
# server sends, "Evading" is evasion, "Magic Damage" is magic attack. The window
# says what the game says.
#
# Only Status has anything behind it. Abilities, Emotions and Missions are the
# tabs' real names and open empty: skills are Phase 5, quests Phase 9, and
# emotions are not scheduled. They exist because the tab bar is what the bottom
# of this window looks like, and because a window that grows a tab later would
# move everything above it.
extends GameWindow

signal stat_allocated(stat: int)
signal skill_allocated(vnum: int)
signal job_selected(job: int)
signal skill_use_requested(vnum: int)

# Left column of the status block: the four status points, in the original's
# order. Right column: what each one bought.
const STATS := [
	{"name": "VIT", "type": Packets.STAT_TYPE_HT, "paired": "HP"},
	{"name": "INT", "type": Packets.STAT_TYPE_IQ, "paired": "SP"},
	{"name": "STR", "type": Packets.STAT_TYPE_ST, "paired": "Attack Damage"},
	{"name": "DEX", "type": Packets.STAT_TYPE_DX, "paired": "Defence"},
]

const ATTRIBUTES := [
	["Moving Speed", "Magic Damage"],
	["Attack Rate", "Magic Defence"],
	["Casting Speed", "Evading"],
]

const TABS := ["Status", "Abilities", "Emotions", "Missions"]

const JOB_NAMES := {
	1: "Body",
	2: "Mental",
	3: "Blade-Fight Force",
	4: "Archery Force",
	5: "Weaponry",
	6: "Black Magic",
	7: "Dragon Force",
	8: "Healing Force",
}

const SKILL_NAMES := {
	1: "Three-Way Cut", 2: "Sword Spin", 3: "Berserk", 4: "Aura of the Sword", 5: "Dash",
	16: "Bash", 17: "Sword Strike", 18: "Strong Body", 19: "Stump", 20: "Tiger Mountain",
	31: "Ambush", 32: "Fast Attack", 33: "Rolling Dagger", 34: "Stealth", 35: "Poisonous Cloud",
	46: "Repetitive Shot", 47: "Arrow Shower", 48: "Fire Arrow", 49: "Feather Walk", 50: "Poison Arrow",
	61: "Finger Strike", 62: "Dragon Swirl", 63: "Enchanted Blade", 64: "Fear", 65: "Enchanted Armor",
	76: "Dark Strike", 77: "Flame Strike", 78: "Flame Ghost", 79: "Dark Protection", 80: "Spirit Strike",
	91: "Flying Talisman", 92: "Shooting Dragon", 93: "Dragon's Roar", 94: "Blessing", 95: "Reflect",
	106: "Lightning Throw", 107: "Lightning Claw", 108: "Lightning Shot", 109: "Cure", 110: "Swiftness",
}

# What each empty tab is waiting for. Shown faintly rather than left blank, so
# an empty tab reads as unbuilt rather than as broken.
const TAB_NOTES := {
	"Emotions": "Emotions are not scheduled.",
	"Missions": "Quests are Phase 9.",
}

const LABEL_LEVEL := Color(0.95, 0.72, 0.28)
const LABEL_EXP := Color(0.86, 0.30, 0.24)

@onready var _name: Label = $Body/Box/Head/Name
@onready var _progress: GridContainer = $Body/Box/Progress
@onready var _pages: Control = $Body/Box/Pages
@onready var _stats: GridContainer = $Body/Box/Pages/Status/Stats
@onready var _attributes: GridContainer = $Body/Box/Pages/Status/Attributes
@onready var _abilities: VBoxContainer = $Body/Box/Pages/Abilities
@onready var _tabs: HBoxContainer = $Body/Box/Tabs

var _progress_values := {}
var _stat_values := {}
var _stat_buttons := {}
var _paired := {}
var _attribute_values := {}
var _tab_buttons := {}
var _current_tab := "Status"

var _job := 0
var _skill_points := 0
var _skills: Array = []
var _player_level := 1
var _player_class := 0
var _character_name := ""
var _last_status = null


func _window_ready() -> void:
	# Level, EXP and Necessary EXP: captions on one line, values under them.
	for caption in ["Level", "EXP", "Necessary EXP"]:
		var label := Label.new()
		label.text = caption
		label.add_theme_font_size_override("font_size", 9)
		label.add_theme_color_override("font_color",
			LABEL_LEVEL if caption == "Level" else LABEL_EXP)
		label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		label.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		_progress.add_child(label)
	for caption in ["Level", "EXP", "Necessary EXP"]:
		var value := Label.new()
		value.text = "-"
		value.add_theme_font_size_override("font_size", 10)
		value.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		value.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		_progress.add_child(value)
		_progress_values[caption] = value

	# Five columns: the stat's name, its value, the + that spends a point, then
	# the paired figure's name and value.
	for row in STATS:
		_stats.add_child(_caption(row.name, 26))
		var value := _boxed("-", 24)
		_stats.add_child(value)
		_stat_values[row.type] = value

		var plus := Button.new()
		plus.text = "+"
		plus.disabled = true
		# Space is the attack key, and a focused Button treats Space as a press:
		# every swing would spend a status point.
		plus.focus_mode = Control.FOCUS_NONE
		plus.custom_minimum_size = Vector2(14, 13)
		plus.add_theme_font_size_override("font_size", 8)
		plus.pressed.connect(func(): stat_allocated.emit(row.type))
		_stats.add_child(plus)
		_stat_buttons[row.type] = plus

		_stats.add_child(_caption(row.paired, 62))
		var paired := _boxed("-", 56)
		paired.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		_stats.add_child(paired)
		_paired[row.paired] = paired

	for pair in ATTRIBUTES:
		for name in pair:
			_attributes.add_child(_caption(name, 60))
			var value := _boxed("-", 26)
			_attributes.add_child(value)
			_attribute_values[name] = value

	for name in TABS:
		var page := _pages.get_node(name) as Control
		if TAB_NOTES.has(name):
			var note := Label.new()
			note.text = TAB_NOTES[name]
			note.add_theme_font_size_override("font_size", 9)
			note.modulate = Color(1, 1, 1, 0.45)
			note.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
			note.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
			note.size_flags_vertical = Control.SIZE_EXPAND_FILL
			page.add_child(note)

		var tab := Button.new()
		tab.text = name
		tab.focus_mode = Control.FOCUS_NONE
		tab.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		tab.add_theme_font_size_override("font_size", 9)
		tab.pressed.connect(_show_tab.bind(name))
		_tabs.add_child(tab)
		_tab_buttons[name] = tab

	_show_tab("Status")


func _caption(text: String, width: float) -> Label:
	var label := Label.new()
	label.text = text
	label.custom_minimum_size = Vector2(width, 0)
	label.add_theme_font_size_override("font_size", 9)
	return label


func _boxed(text: String, width: float) -> Label:
	var value := Label.new()
	value.text = text
	value.custom_minimum_size = Vector2(width, 13)
	value.add_theme_font_size_override("font_size", 9)
	value.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
	# The original draws every value in a sunken box; without art, a darker
	# inset panel behind the number reads the same way.
	var box := StyleBoxFlat.new()
	box.bg_color = Color(0.03, 0.03, 0.035, 0.9)
	box.border_color = Color(0.30, 0.24, 0.12)
	box.set_border_width_all(1)
	box.content_margin_left = 3.0
	box.content_margin_right = 3.0
	value.add_theme_stylebox_override("normal", box)
	return value


# show_tab is the public way in: C, V, B and N each open this window straight
# onto one of its tabs, the way the original binds them.
func show_tab(name: String) -> void:
	_show_tab(name)


func current_tab() -> String:
	return _current_tab


func _show_tab(name: String) -> void:
	_current_tab = name
	for tab in TABS:
		(_pages.get_node(tab) as Control).visible = tab == name
		_tab_buttons[tab].disabled = tab == name


# level_text is what the window is currently showing for the level. Exposed for
# the smoke test, which needs to prove StatusUpdate reached the window and
# should not have to know where in the grid the value sits.
func level_text() -> String:
	return _progress_values["Level"].text


func set_identity(character_name: String) -> void:
	_character_name = character_name
	_update_name_display()


func _update_name_display() -> void:
	var rname := ""
	var align := 0
	if _last_status != null:
		if "rank_name" in _last_status:
			rname = str(_last_status.rank_name)
		if "alignment" in _last_status:
			align = int(_last_status.alignment)
	if rname != "" and rname != "Neutral":
		_name.text = "[%s] %s" % [rname, _character_name]
	else:
		_name.text = _character_name
	if _last_status != null:
		if rname == "":
			rname = "Neutral"
		_name.tooltip_text = "Alignment: %d (%s)" % [align, rname]
	else:
		_name.tooltip_text = ""


func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_paired["HP"].text = "%d/%d" % [hp, max_hp]
	_paired["SP"].text = "%d/%d" % [sp, max_sp]


# set_status takes the last StatusUpdate, or null before the first has arrived.
# Dashes until then: the window never guesses a number the server has not sent.
func set_status(pkt) -> void:
	_last_status = pkt
	_update_name_display()
	if pkt == null:
		for key in _progress_values:
			_progress_values[key].text = "-"
		return

	_progress_values["Level"].text = str(pkt.level)
	_progress_values["EXP"].text = str(pkt.exp)
	_progress_values["Necessary EXP"].text = str(pkt.exp_next) if pkt.exp_next > 0 else "-"

	_stat_values[Packets.STAT_TYPE_HT].text = str(pkt.ht)
	_stat_values[Packets.STAT_TYPE_IQ].text = str(pkt.iq)
	_stat_values[Packets.STAT_TYPE_ST].text = str(pkt.st)
	_stat_values[Packets.STAT_TYPE_DX].text = str(pkt.dx)
	_paired["Attack Damage"].text = "%d-%d" % [pkt.attack_min, pkt.attack_max]
	_paired["Defence"].text = str(pkt.defense)

	# The + buttons appear only when there is something to spend, which is how
	# the original behaves and what makes an unspent point noticeable.
	for button in _stat_buttons.values():
		button.disabled = pkt.points <= 0

	# Moving speed, attack rate, and casting speed from server StatusUpdate
	if pkt.moving_speed > 0:
		_attribute_values["Moving Speed"].text = str(pkt.moving_speed)
	else:
		_attribute_values["Moving Speed"].text = "100"

	if pkt.attack_speed > 0:
		_attribute_values["Attack Rate"].text = str(pkt.attack_speed)
	else:
		_attribute_values["Attack Rate"].text = "100"

	if pkt.casting_speed > 0:
		_attribute_values["Casting Speed"].text = str(pkt.casting_speed)
	else:
		_attribute_values["Casting Speed"].text = "100"

	_attribute_values["Magic Damage"].text = "-"
	_attribute_values["Magic Defence"].text = "-"
	_attribute_values["Evading"].text = "-"


func set_skills(job: int, skill_points: int, skills: Array, player_level: int, player_class: int) -> void:
	_job = job
	_skill_points = skill_points
	_skills = skills
	_player_level = player_level
	_player_class = player_class
	_render_abilities()


func update_skill(skill_points: int, skill_vnum: int, level: int, mastery: int) -> void:
	_skill_points = skill_points
	for sk in _skills:
		if sk.vnum == skill_vnum:
			sk.level = level
			sk.mastery = mastery
			break
	_render_abilities()


func _render_abilities() -> void:
	if _abilities == null:
		return
	for child in _abilities.get_children():
		child.queue_free()

	if _job == 0:
		var title := Label.new()
		title.add_theme_font_size_override("font_size", 10)
		title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
		_abilities.add_child(title)

		if _player_level < 5:
			title.text = "Specialization unlocks at Lv 5"
			title.modulate = Color(1, 1, 1, 0.5)
		else:
			title.text = "Select Class Tree:"
			var job1 := _player_class * 2 + 1
			var job2 := _player_class * 2 + 2

			var b1 := Button.new()
			b1.text = JOB_NAMES.get(job1, "Tree 1")
			b1.focus_mode = Control.FOCUS_NONE
			b1.pressed.connect(func(): job_selected.emit(job1))
			_abilities.add_child(b1)

			var b2 := Button.new()
			b2.text = JOB_NAMES.get(job2, "Tree 2")
			b2.focus_mode = Control.FOCUS_NONE
			b2.pressed.connect(func(): job_selected.emit(job2))
			_abilities.add_child(b2)
		return

	# Header: Job Name and Points
	var head := HBoxContainer.new()
	var job_label := Label.new()
	var job_key := _job
	if _job >= 1 and _job <= 2:
		job_key = _player_class * 2 + _job
	job_label.text = JOB_NAMES.get(job_key, "Specialist")
	job_label.add_theme_font_size_override("font_size", 9)
	job_label.add_theme_color_override("font_color", LABEL_LEVEL)
	job_label.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	head.add_child(job_label)

	var pts_label := Label.new()
	pts_label.text = "Pts: %d" % _skill_points
	pts_label.add_theme_font_size_override("font_size", 9)
	head.add_child(pts_label)
	_abilities.add_child(head)

	# Skill List
	var scroll := ScrollContainer.new()
	scroll.size_flags_vertical = Control.SIZE_EXPAND_FILL
	scroll.horizontal_scroll_mode = ScrollContainer.SCROLL_MODE_DISABLED
	var list := VBoxContainer.new()
	list.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	list.add_theme_constant_override("separation", 2)
	scroll.add_child(list)
	_abilities.add_child(scroll)

	for sk in _skills:
		var row := HBoxContainer.new()
		row.add_theme_constant_override("separation", 2)

		var name_label := Label.new()
		name_label.text = SKILL_NAMES.get(sk.vnum, "Skill %d" % sk.vnum)
		name_label.add_theme_font_size_override("font_size", 8)
		name_label.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		row.add_child(name_label)

		var lvl_str := ""
		if sk.mastery > 0:
			lvl_str = "M%d" % sk.level
		else:
			lvl_str = "%d" % sk.level
		var lvl_box := _boxed(lvl_str, 20)
		row.add_child(lvl_box)

		var plus := Button.new()
		plus.text = "+"
		plus.disabled = _skill_points <= 0 or sk.mastery > 0 or sk.level >= 20
		plus.focus_mode = Control.FOCUS_NONE
		plus.custom_minimum_size = Vector2(14, 13)
		plus.add_theme_font_size_override("font_size", 8)
		plus.pressed.connect(func(): skill_allocated.emit(sk.vnum))
		row.add_child(plus)

		var use_btn := Button.new()
		use_btn.text = ">"
		use_btn.tooltip_text = "Cast skill"
		use_btn.disabled = sk.level == 0 and sk.mastery == 0
		use_btn.focus_mode = Control.FOCUS_NONE
		use_btn.custom_minimum_size = Vector2(14, 13)
		use_btn.add_theme_font_size_override("font_size", 8)
		use_btn.pressed.connect(func(): skill_use_requested.emit(sk.vnum))
		row.add_child(use_btn)

		list.add_child(row)
