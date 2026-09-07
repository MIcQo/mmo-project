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

var _cells: Array[Panel] = []
var _page_buttons: Array[Button] = []
var _currency_values := {}
var _page := 0
var _items := {}   # server slot number -> {name, count}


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


func _refresh() -> void:
	var first := _page * _cells.size()
	for i in _cells.size():
		var text := _cells[i].get_node("Text") as Label
		var it = _items.get(first + i)
		if it == null:
			text.text = ""
			_cells[i].tooltip_text = ""
			continue
		text.text = "%s\nx%d" % [it.name, it.count] if it.count > 1 else str(it.name)
		_cells[i].tooltip_text = "%s x%d" % [it.name, it.count]
