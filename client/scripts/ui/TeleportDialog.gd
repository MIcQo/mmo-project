extends GameWindow

signal teleport_requested(npc_id: int, destination_index: int)

@onready var _grid: GridContainer = $Body/Box/Grid

var npc_id: int = 0
var _destinations: Array = []


func _window_ready() -> void:
	pass


func open_teleport(id: int, dialog_name: String, destinations: Array) -> void:
	npc_id = id
	set_window_title(dialog_name if dialog_name != "" else "Teleporter")
	_destinations = destinations
	_refresh()
	open_at(Vector2(300, 120))


func _refresh() -> void:
	for child in _grid.get_children():
		child.queue_free()

	for i in range(_destinations.size()):
		var dest = _destinations[i]
		var btn := Button.new()
		btn.custom_minimum_size = Vector2(200, 28)
		var dest_name: String = dest.name
		var min_lvl: int = dest.min_level
		var price: int = dest.price
		var text: String = "%s (Lv %d) - %d Yang" % [dest_name, min_lvl, price]
		btn.text = text
		btn.tooltip_text = "Teleport to %s (Min Lv: %d, Cost: %d Yang)" % [dest_name, min_lvl, price]
		btn.focus_mode = Control.FOCUS_NONE
		btn.add_theme_font_size_override("font_size", 9)
		var idx := i
		btn.pressed.connect(func():
			teleport_requested.emit(npc_id, idx)
			close()
		)
		_grid.add_child(btn)
