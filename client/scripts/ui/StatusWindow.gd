# The character window: level, EXP, vitals, the four status points and the
# buttons that spend them.
extends PanelContainer

signal stat_allocated(stat: int)

const STATS := [["ST", Packets.STAT_TYPE_ST], ["HT", Packets.STAT_TYPE_HT],
	["DX", Packets.STAT_TYPE_DX], ["IQ", Packets.STAT_TYPE_IQ]]

@onready var _level: Label = $Box/Level
@onready var _exp: Label = $Box/Exp
@onready var _hp: Label = $Box/HP
@onready var _sp: Label = $Box/SP
@onready var _grid: GridContainer = $Box/Stats
@onready var _points: Label = $Box/Points
@onready var _attack: Label = $Box/Attack
@onready var _defense: Label = $Box/Defense

var _values := {}
var _buttons := {}


func _ready() -> void:
	for row in STATS:
		var name_label := Label.new()
		name_label.text = row[0]
		name_label.custom_minimum_size = Vector2(46, 0)
		_grid.add_child(name_label)

		var value := Label.new()
		value.text = "-"
		value.custom_minimum_size = Vector2(52, 0)
		_grid.add_child(value)
		_values[row[1]] = value

		var plus := Button.new()
		plus.text = "+"
		plus.disabled = true
		# Space is the attack key, and a focused Button treats Space as a press:
		# every swing would spend a status point.
		plus.focus_mode = Control.FOCUS_NONE
		plus.pressed.connect(func(): stat_allocated.emit(row[1]))
		_grid.add_child(plus)
		_buttons[row[1]] = plus


func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_hp.text = "HP  %d / %d" % [hp, max_hp]
	_sp.text = "SP  %d / %d" % [sp, max_sp]


# set_status takes the last StatusUpdate, or null before the first one has
# arrived. Dashes until then: the window never guesses a number the server has
# not sent.
func set_status(pkt) -> void:
	if pkt == null:
		_level.text = "Level  -"
		_exp.text = "EXP  -"
		_points.text = "Points  -"
		_attack.text = "Attack  -"
		_defense.text = "Defense  -"
		return

	_level.text = "Level  %d" % pkt.level
	_exp.text = "EXP  %d / %d" % [pkt.exp, pkt.exp_next] if pkt.exp_next > 0 else "EXP  max level"
	_values[Packets.STAT_TYPE_ST].text = str(pkt.st)
	_values[Packets.STAT_TYPE_HT].text = str(pkt.ht)
	_values[Packets.STAT_TYPE_DX].text = str(pkt.dx)
	_values[Packets.STAT_TYPE_IQ].text = str(pkt.iq)
	_points.text = "Points  %d" % pkt.points
	_attack.text = "Attack  %d - %d" % [pkt.attack_min, pkt.attack_max]
	_defense.text = "Defense  %d" % pkt.defense
	for button in _buttons.values():
		button.disabled = pkt.points <= 0
