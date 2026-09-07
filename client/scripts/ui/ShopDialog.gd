extends GameWindow

signal buy_requested(npc_id: int, vnum: int, count: int)

@onready var _grid: GridContainer = $Body/Box/Grid

var npc_id: int = 0
var _items: Array = []


func _window_ready() -> void:
	pass


func open_shop(id: int, shop_name: String, items: Array) -> void:
	npc_id = id
	set_window_title(shop_name)
	_items = items
	_refresh()
	open_at(Vector2(300, 120))


func _refresh() -> void:
	for child in _grid.get_children():
		child.queue_free()

	for item in _items:
		var btn := Button.new()
		btn.custom_minimum_size = Vector2(180, 28)
		var name_str := _item_name(item.vnum)
		btn.text = "%s - %d Yang" % [name_str, item.price]
		btn.tooltip_text = "Buy %s for %d Yang" % [name_str, item.price]
		btn.focus_mode = Control.FOCUS_NONE
		btn.add_theme_font_size_override("font_size", 9)
		btn.pressed.connect(func():
			buy_requested.emit(npc_id, item.vnum, 1)
		)
		_grid.add_child(btn)


func _item_name(vnum: int) -> String:
	match vnum:
		102: return "Rusty Dagger"
		103: return "Health Potion"
		104: return "Iron Sword"
		105: return "Battle Axe"
		106: return "Oak Staff"
		107: return "Crossbow"
		301: return "Leather Armor"
		302: return "Helmet"
		303: return "Shield"
		304: return "Shoes"
		70001: return "Blessing Scroll"
		_: return "Item %d" % vnum
