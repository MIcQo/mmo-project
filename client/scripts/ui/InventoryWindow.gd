# The inventory: element 29 on the official reference, opened with I.
#
# Five columns by nine rows of 32-pixel slots across four pages, with the
# currency line underneath -- the geometry the reference shows, and the reason
# the window is 176 wide.
#
# The *grid* is the shape only. Real grid mechanics -- items occupying 1x2 or
# 1x3 cells, placement arbitrated server-side -- are Phase 4c, and the server
# still speaks in flat slot numbers. So a slot is one cell here, and the pages
# divide the slots the server already sends.
extends GameWindow

# Gaya, Won and Yang, in the reference's order. All read zero until Phase 4a
# gives the server a currency to send.
const CURRENCIES := ["Gaya", "Won", "Yang"]

@onready var _pages: HBoxContainer = $Body/Box/Pages
@onready var _grid: GridContainer = $Body/Box/Grid
@onready var _currency: VBoxContainer = $Body/Box/Currency

signal item_right_clicked(slot: int, item: Dictionary)
signal item_moved(src_slot: int, dst_slot: int)

var _cells: Array[Panel] = []
var _page_buttons: Array[Button] = []
var _currency_values := {}
var _page := 0
var _items := {}   # server slot number -> item dict
var _selected_slot: int = -1


func _window_ready() -> void:
	for i in LayoutSpec.INVENTORY_TABS.size():
		var page := Button.new()
		page.text = LayoutSpec.INVENTORY_TABS[i]
		page.focus_mode = Control.FOCUS_NONE
		page.custom_minimum_size = Vector2(32, 0)
		page.pressed.connect(_show_page.bind(i))
		_pages.add_child(page)
		_page_buttons.append(page)

	for i in LayoutSpec.INVENTORY_COLUMNS * LayoutSpec.INVENTORY_ROWS:
		var cell := Panel.new()
		cell.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
		_grid.add_child(cell)
		_cells.append(cell)

		var text := Label.new()
		text.name = "Text"
		text.add_theme_font_size_override("font_size", 8)
		text.set_anchors_preset(Control.PRESET_FULL_RECT)
		text.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
		text.mouse_filter = Control.MOUSE_FILTER_IGNORE
		cell.add_child(text)

		var cell_idx := i
		cell.gui_input.connect(func(event: InputEvent):
			if not (event is InputEventMouseButton):
				return
			var mb := event as InputEventMouseButton
			if not mb.pressed:
				return
			var slot_num := _page * _cells.size() + cell_idx
			if mb.button_index == MOUSE_BUTTON_RIGHT:
				var it = _get_item_at(slot_num)
				if it != null:
					item_right_clicked.emit(slot_num, it)
			elif mb.button_index == MOUSE_BUTTON_LEFT:
				if _selected_slot >= 0 and _selected_slot != slot_num:
					item_moved.emit(_selected_slot, slot_num)
					_selected_slot = -1
					_refresh()
				elif _get_item_at(slot_num) != null:
					_selected_slot = slot_num
					_refresh()
				else:
					_selected_slot = -1
					_refresh()
		)

	for name in CURRENCIES:
		var row := HBoxContainer.new()
		var caption := Label.new()
		caption.text = name
		caption.custom_minimum_size = Vector2(38, 0)
		caption.add_theme_font_size_override("font_size", 9)
		row.add_child(caption)
		var value := Label.new()
		value.text = "0"
		value.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		value.horizontal_alignment = HORIZONTAL_ALIGNMENT_RIGHT
		value.add_theme_font_size_override("font_size", 9)
		row.add_child(value)
		_currency.add_child(row)
		_currency_values[name] = value

	_show_page(0)


func _show_page(page: int) -> void:
	_page = page
	for i in _page_buttons.size():
		_page_buttons[i].disabled = i == page
	_refresh()


# set_items takes the whole bag, keyed by the server's slot number.
func set_items(items: Dictionary) -> void:
	_items = items
	_refresh()


func set_currency(name: String, amount: int) -> void:
	var value: Label = _currency_values.get(name)
	if value != null:
		value.text = str(amount)


func _get_item_at(slot_num: int):
	if _items.has(slot_num):
		return _items[slot_num]
	var page_start := (slot_num / 45) * 45
	var in_page := slot_num % 45
	var col := in_page % LayoutSpec.INVENTORY_COLUMNS
	var row := in_page / LayoutSpec.INVENTORY_COLUMNS
	for r in range(1, 3):
		if row - r >= 0:
			var above_slot := page_start + (row - r) * LayoutSpec.INVENTORY_COLUMNS + col
			var it = _items.get(above_slot)
			if it != null and it.get("height", 1) > r:
				return it
	return null


func _refresh() -> void:
	var first := _page * _cells.size()
	var occupied := {}
	for i in _cells.size():
		var s := first + i
		var it = _items.get(s)
		if it != null:
			var h: int = it.get("height", 1)
			for step in range(1, h):
				occupied[s + step * LayoutSpec.INVENTORY_COLUMNS] = it

	for i in _cells.size():
		var slot_num := first + i
		var text := _cells[i].get_node("Text") as Label
		var it = _items.get(slot_num)
		if it != null:
			var refine := ""
			if it.get("refine_level", 0) > 0:
				refine = " +%d" % it.refine_level
			var count_str := "\nx%d" % it.count if it.get("count", 1) > 1 else ""
			text.text = "%s%s%s" % [it.name, refine, count_str]
			_cells[i].tooltip_text = "%s%s%s" % [it.name, refine, count_str]
			if _selected_slot == slot_num:
				_cells[i].modulate = Color(1.3, 1.3, 0.6)
			else:
				_cells[i].modulate = Color.WHITE
		elif occupied.has(slot_num):
			var head_it = occupied[slot_num]
			text.text = "│"
			_cells[i].tooltip_text = "%s (Part)" % head_it.name
			_cells[i].modulate = Color(0.8, 0.8, 0.8)
		else:
			text.text = ""
			_cells[i].tooltip_text = ""
			if _selected_slot == slot_num:
				_cells[i].modulate = Color(1.3, 1.3, 0.6)
			else:
				_cells[i].modulate = Color.WHITE

