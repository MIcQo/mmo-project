# The character window: element 3 in Metin2's HUD, opened with C.
#
# The layout follows the original -- portrait, name and guild, level, EXP and
# EXP-to-next, then the four status points and everything derived from them --
# because that grouping is the thing a returning player recognises. What each
# row *contains* is this game's own stat table from Phase 1. The labels are in
# English, unlike the Italian wiki this was read off: the rest of the client is.
#
# The tabs are the original's four (Status, Skills, Emotes, Quests). Only
# the first has anything behind it; skills are Phase 5 and quests are Phase 9.
# They are drawn and disabled rather than omitted, so the window is the shape it
# will keep instead of moving every time a system lands.
extends PanelContainer

signal stat_allocated(stat: int)

const STATS := [
	["VIT", Packets.STAT_TYPE_HT],
	["INT", Packets.STAT_TYPE_IQ],
	["STR", Packets.STAT_TYPE_ST],
	["DEX", Packets.STAT_TYPE_DX],
]

# The right-hand column of the status block, which in Metin2 shows what those
# points bought: HP against VIT, SP against INT, attack against STR, defence.
const DERIVED := ["HP", "SP", "Attack", "Defence"]

const ATTRS := [
	"Move Speed", "Magic Attack",
	"Attack Speed", "Magic Defence",
	"Cast Speed", "Evasion",
]

const TABS := ["Status", "Skills", "Emotes", "Quests"]

@onready var _name: Label = $Box/Head/Naming/Name
@onready var _guild: Label = $Box/Head/Naming/Guild
@onready var _level: Label = $Box/Head/Naming/Level
@onready var _exp: Label = $Box/ExpRow/Exp
@onready var _needed: Label = $Box/NeededRow/Needed
@onready var _tabs: HBoxContainer = $Box/Tabs
@onready var _points: Label = $Box/Points
@onready var _stats: GridContainer = $Box/Stats
@onready var _attrs: GridContainer = $Box/Attrs

var _values := {}      # stat type -> Label
var _buttons := {}     # stat type -> Button
var _derived := {}     # name -> Label
var _attr_values := {} # name -> Label


func _ready() -> void:
	for i in TABS.size():
		var tab := Button.new()
		tab.text = TABS[i]
		tab.focus_mode = Control.FOCUS_NONE
		tab.disabled = i > 0
		tab.tooltip_text = "" if i == 0 else "not built yet"
		_tabs.add_child(tab)

	# Four columns: name, value, the + that spends a point, and what the points
	# bought. One row per status point, exactly as the original reads.
	for i in STATS.size():
		var row: Array = STATS[i]
		var label := Label.new()
		label.text = row[0]
		label.custom_minimum_size = Vector2(34, 0)
		_stats.add_child(label)

		var value := Label.new()
		value.text = "-"
		value.custom_minimum_size = Vector2(30, 0)
		_stats.add_child(value)
		_values[row[1]] = value

		var plus := Button.new()
		plus.text = "+"
		plus.disabled = true
		# Space is the attack key, and a focused Button treats Space as a press:
		# every swing would spend a status point.
		plus.focus_mode = Control.FOCUS_NONE
		plus.pressed.connect(func(): stat_allocated.emit(row[1]))
		_stats.add_child(plus)
		_buttons[row[1]] = plus

		var derived := Label.new()
		derived.text = "%s  -" % DERIVED[i]
		derived.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		_stats.add_child(derived)
		_derived[DERIVED[i]] = derived

	for i in ATTRS.size():
		var label := Label.new()
		label.text = ATTRS[i]
		label.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		_attrs.add_child(label)
		var value := Label.new()
		value.text = "-"
		value.custom_minimum_size = Vector2(38, 0)
		value.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
		_attrs.add_child(value)
		_attr_values[ATTRS[i]] = value


func set_identity(character_name: String) -> void:
	_name.text = character_name


func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_derived["HP"].text = "HP  %d/%d" % [hp, max_hp]
	_derived["SP"].text = "SP  %d/%d" % [sp, max_sp]


# set_status takes the last StatusUpdate, or null before the first has arrived.
# Dashes until then: the window never guesses a number the server has not sent.
func set_status(pkt) -> void:
	if pkt == null:
		_level.text = "Lv. -"
		_exp.text = "-"
		_needed.text = "-"
		return

	_level.text = "Lv. %d" % pkt.level
	_exp.text = str(pkt.exp)
	_needed.text = str(pkt.exp_next) if pkt.exp_next > 0 else "max"
	_values[Packets.STAT_TYPE_ST].text = str(pkt.st)
	_values[Packets.STAT_TYPE_HT].text = str(pkt.ht)
	_values[Packets.STAT_TYPE_DX].text = str(pkt.dx)
	_values[Packets.STAT_TYPE_IQ].text = str(pkt.iq)
	_derived["Attack"].text = "Att  %d-%d" % [pkt.attack_min, pkt.attack_max]
	_derived["Defence"].text = "Def  %d" % pkt.defense
	for button in _buttons.values():
		button.disabled = pkt.points <= 0
	# Guilds are Phase 7; the line is kept because the window is the shape it
	# will keep, and it says so rather than borrowing the row for something else.
	_guild.text = "no guild"
	_points.text = "Points  %d" % pkt.points

	# Movement and attack speed are still constants on the server (they wait on
	# DEX and mounts), and magic does not exist yet. Shown because the window is
	# the shape it will keep, and dashed rather than faked.
	_attr_values["Move Speed"].text = "155"
	_attr_values["Attack Speed"].text = "129"
	_attr_values["Cast Speed"].text = "-"
	_attr_values["Magic Attack"].text = "-"
	_attr_values["Magic Defence"].text = "-"
	_attr_values["Evasion"].text = "-"
