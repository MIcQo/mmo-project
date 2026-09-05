# The character window: element 16 on the official reference, opened with C.
#
# The reference lays the stats out as two columns of icon-and-boxed-value, split
# by a horizontal rule: four warm rows on top pairing each status point with
# what it bought, then three cool rows for the derived speeds and magic values.
# That grouping is the thing a returning player recognises, so the layout copies
# it even though the numbers behind it are this game's own from Phase 1.
#
# Icons are coloured squares rather than art: the client ships no UI textures,
# and colour is enough to tell the four rows apart at a glance.
extends GameWindow

signal stat_allocated(stat: int)

# Left column, upper block: the four status points. Right column: what each one
# bought, in the same order the reference shows them.
const PRIMARY := [
	{"stat": "STR", "type": Packets.STAT_TYPE_ST, "tint": Color(0.72, 0.26, 0.18), "derived": "HP"},
	{"stat": "VIT", "type": Packets.STAT_TYPE_HT, "tint": Color(0.74, 0.44, 0.16), "derived": "SP"},
	{"stat": "INT", "type": Packets.STAT_TYPE_IQ, "tint": Color(0.62, 0.30, 0.52), "derived": "Attack"},
	{"stat": "DEX", "type": Packets.STAT_TYPE_DX, "tint": Color(0.66, 0.54, 0.20), "derived": "Defence"},
]

# Lower block, cool icons. Left column is the speeds, right is magic and evasion.
const SECONDARY := [
	{"left": "Move Speed", "right": "Magic Attack"},
	{"left": "Attack Speed", "right": "Magic Defence"},
	{"left": "Cast Speed", "right": "Evasion"},
]

const COOL_TINT := Color(0.24, 0.42, 0.68)

@onready var _guild: Label = $Body/Box/Names/Guild
@onready var _player: Label = $Body/Box/Names/Player
@onready var _level: Label = $Body/Box/LevelRow/Level
@onready var _exp: Label = $Body/Box/LevelRow/Exp
@onready var _points: Label = $Body/Box/Points
@onready var _primary: GridContainer = $Body/Box/Primary
@onready var _secondary: GridContainer = $Body/Box/Secondary

var _stat_values := {}
var _stat_buttons := {}
var _derived := {}
var _secondary_values := {}


func _window_ready() -> void:
	# Four columns per row: icon, value, the + that spends a point, and the
	# derived figure that point feeds.
	for row in PRIMARY:
		_primary.add_child(_icon(row.tint, row.stat))

		var value := Label.new()
		value.text = "-"
		value.custom_minimum_size = Vector2(28, 0)
		value.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
		_primary.add_child(value)
		_stat_values[row.type] = value

		var plus := Button.new()
		plus.text = "+"
		plus.disabled = true
		# Space is the attack key, and a focused Button treats Space as a press:
		# every swing would spend a status point.
		plus.focus_mode = Control.FOCUS_NONE
		plus.custom_minimum_size = Vector2(18, 16)
		plus.pressed.connect(func(): stat_allocated.emit(row.type))
		_primary.add_child(plus)
		_stat_buttons[row.type] = plus

		var derived := Label.new()
		derived.text = "%s -" % row.derived
		derived.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		_primary.add_child(derived)
		_derived[row.derived] = derived

	for row in SECONDARY:
		for side in ["left", "right"]:
			_secondary.add_child(_icon(COOL_TINT, row[side]))
			var value := Label.new()
			value.text = "-"
			value.custom_minimum_size = Vector2(46, 0)
			value.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
			value.tooltip_text = row[side]
			_secondary.add_child(value)
			_secondary_values[row[side]] = value


func _icon(tint: Color, tooltip: String) -> ColorRect:
	var icon := ColorRect.new()
	icon.color = tint
	icon.custom_minimum_size = Vector2(14, 14)
	icon.tooltip_text = tooltip
	icon.mouse_filter = Control.MOUSE_FILTER_PASS
	return icon


func set_identity(character_name: String) -> void:
	_player.text = character_name


func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_derived["HP"].text = "HP %d/%d" % [hp, max_hp]
	_derived["SP"].text = "SP %d/%d" % [sp, max_sp]


# set_status takes the last StatusUpdate, or null before the first has arrived.
# Dashes until then: the window never guesses a number the server has not sent.
func set_status(pkt) -> void:
	if pkt == null:
		_level.text = "-"
		_exp.text = "-"
		_points.text = "Points  -"
		return

	_level.text = str(pkt.level)
	_exp.text = "%d / %d" % [pkt.exp, pkt.exp_next] if pkt.exp_next > 0 else "max"
	_points.text = "Points  %d" % pkt.points
	_stat_values[Packets.STAT_TYPE_ST].text = str(pkt.st)
	_stat_values[Packets.STAT_TYPE_HT].text = str(pkt.ht)
	_stat_values[Packets.STAT_TYPE_DX].text = str(pkt.dx)
	_stat_values[Packets.STAT_TYPE_IQ].text = str(pkt.iq)
	_derived["Attack"].text = "Att %d-%d" % [pkt.attack_min, pkt.attack_max]
	_derived["Defence"].text = "Def %d" % pkt.defense
	for button in _stat_buttons.values():
		button.disabled = pkt.points <= 0

	# Guilds are Phase 7. The field is kept because the reference has it and the
	# window is the shape it will keep; it says what it is rather than borrowing
	# the row for something else.
	_guild.text = "no guild"

	# Move and attack speed are still constants on the server -- they wait on DEX
	# and mounts -- and magic does not exist. Dashed rather than faked.
	_secondary_values["Move Speed"].text = "155"
	_secondary_values["Attack Speed"].text = "129"
	_secondary_values["Cast Speed"].text = "-"
	_secondary_values["Magic Attack"].text = "-"
	_secondary_values["Magic Defence"].text = "-"
	_secondary_values["Evasion"].text = "-"
