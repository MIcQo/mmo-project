# The inventory window: element 2 in Metin2's HUD, opened with I.
#
# Three parts, in the original's order: the equipment doll (2a), the item grid
# with its four pages (2b), and the currency line (2c).
#
# The *grid* is the shape only. Real grid mechanics -- items occupying 1x2 or
# 1x3 cells, placement arbitrated server-side -- are Phase 4c, and the server
# still speaks in flat slot numbers. So a slot is one cell here, and the pages
# divide the slots the server already sends. Drawing the grid now costs nothing
# and means Phase 4c changes what a cell *contains* rather than where the window
# lives.
#
# The equipment doll is likewise honest: the server auto-equips one weapon and
# has no equipment slots yet (Phase 4b), so the weapon slot fills and the rest
# stay empty rather than being hidden.
extends PanelContainer

const COLUMNS := 5
# Five wide, as Metin2 is. Seven deep rather than nine: the window has to end
# above the bottom-right window toggles, and 5x7 across four pages is already
# far more slots than the server's bag holds.
const ROWS := 7
const PAGES := 4
const PAGE_NAMES := ["I", "II", "III", "IV"]

# The doll, in the original's arrangement. Only the weapon is fed by anything
# the server sends today.
const EQUIP_SLOTS := [
	"", "Helmet", "", "Earring", "",
	"Weapon", "Body", "Shield", "Necklace", "Bracelet",
	"", "Shoes", "", "Ring", "Ring",
]

@onready var _equipment: GridContainer = $Box/Equipment
@onready var _pages: HBoxContainer = $Box/Pages
@onready var _grid: GridContainer = $Box/Grid
@onready var _yang: Label = $Box/Yang

var _cells: Array[Panel] = []
var _page_buttons: Array[Button] = []
var _equip_cells := {}
var _page := 0
var _items := {}   # slot -> {name, count}


func _ready() -> void:
	for label in EQUIP_SLOTS:
		var cell := _make_cell(26)
		if label == "":
			cell.modulate = Color(1, 1, 1, 0.12)
		else:
			cell.tooltip_text = label
			_equip_cells[label] = cell
		_equipment.add_child(cell)

	for i in PAGES:
		var page := Button.new()
		page.text = PAGE_NAMES[i]
		page.focus_mode = Control.FOCUS_NONE
		page.custom_minimum_size = Vector2(34, 0)
		page.pressed.connect(_show_page.bind(i))
		_pages.add_child(page)
		_page_buttons.append(page)

	for i in COLUMNS * ROWS:
		var cell := _make_cell(26)
		_grid.add_child(cell)
		_cells.append(cell)
		var text := Label.new()
		text.name = "Text"
		text.add_theme_font_size_override("font_size", 9)
		text.mouse_filter = Control.MOUSE_FILTER_IGNORE
		text.set_anchors_preset(Control.PRESET_FULL_RECT)
		text.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
		cell.add_child(text)

	_show_page(0)


func _make_cell(size: int) -> Panel:
	var cell := Panel.new()
	cell.custom_minimum_size = Vector2(size, size)
	cell.mouse_filter = Control.MOUSE_FILTER_PASS
	return cell


func _show_page(page: int) -> void:
	_page = page
	for i in _page_buttons.size():
		_page_buttons[i].disabled = i == page
	_refresh()


# set_items takes the whole bag, keyed by the server's slot number.
func set_items(items: Dictionary) -> void:
	_items = items
	_refresh()


func set_weapon(weapon_name: String) -> void:
	var cell: Panel = _equip_cells.get("Weapon")
	if cell == null:
		return
	cell.tooltip_text = "Weapon: %s" % weapon_name if weapon_name != "" else "Weapon"


func set_yang(amount: int) -> void:
	_yang.text = str(amount)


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
