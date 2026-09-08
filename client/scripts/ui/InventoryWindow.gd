# The inventory: element 29 on the official reference, opened with I.
#
# Five columns by nine rows of 32-pixel slots across four pages, with the
# currency line underneath -- the geometry the reference shows, and the reason
# the window is 176 wide.
#
# Items occupy a width-by-height rectangle anchored at their slot, and the
# placement is arbitrated server-side: this window draws what the server sent
# and asks it to move things, it never decides that a move will be accepted.
# The rectangle itself is ItemGrid's, shared with the safebox so there is one
# copy of the shape the server also computes.
extends GameWindow

# Gaya, Won and Yang, in the reference's order. All read zero until Phase 4a
# gives the server a currency to send.
const CURRENCIES := ["Gaya", "Won", "Yang"]

@onready var _pages: HBoxContainer = $Body/Box/Pages
@onready var _grid: ItemGrid = $Body/Box/Grid
@onready var _currency: VBoxContainer = $Body/Box/Currency

signal item_right_clicked(slot: int, item: Dictionary)
signal item_moved(src_slot: int, dst_slot: int)

var _page_buttons: Array[Button] = []
var _currency_values := {}


func _window_ready() -> void:
	for i in LayoutSpec.INVENTORY_TABS.size():
		var page := Button.new()
		page.text = LayoutSpec.INVENTORY_TABS[i]
		page.focus_mode = Control.FOCUS_NONE
		page.custom_minimum_size = Vector2(32, 0)
		page.pressed.connect(_show_page.bind(i))
		_pages.add_child(page)
		_page_buttons.append(page)

	_grid.build(LayoutSpec.INVENTORY_ROWS)
	_grid.slot_left_clicked.connect(_on_left_click)
	_grid.slot_right_clicked.connect(func(slot: int, it: Dictionary): item_right_clicked.emit(slot, it))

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


# A left click either picks an item up or puts the held one down. The source of
# a move is the selected item's *anchor* -- the server addresses an item by the
# slot it is anchored at -- while the destination is the literal cell that was
# clicked, which is where the player is asking to put it.
func _on_left_click(slot_num: int) -> void:
	var selected := _grid.selected()
	if selected >= 0 and selected != slot_num:
		item_moved.emit(selected, slot_num)
		_grid.set_selected(-1)
		return
	var it = _grid.item_at(slot_num)
	if it != null:
		_grid.set_selected(int(it.get("slot", slot_num)))
	else:
		_grid.set_selected(-1)


func _show_page(page: int) -> void:
	for i in _page_buttons.size():
		_page_buttons[i].disabled = i == page
	_grid.set_page(page)


# set_items takes the whole bag, keyed by the server's slot number.
func set_items(items: Dictionary) -> void:
	_grid.set_items(items)


func set_currency(name: String, amount: int) -> void:
	var value: Label = _currency_values.get(name)
	if value != null:
		value.text = str(amount)
