# A grid of item slots, and the one place the client decides which cells an
# item covers.
#
# The inventory and the safebox are the same grid: five columns of 32-pixel
# slots, nine rows deep, addressed by a flat slot number. They differ only in
# how many pages they have. Sharing the widget is not a tidiness argument --
# `covered_cells` mirrors `world.Entity.MarkGrid` on the server, and a second
# copy of that rectangle would eventually disagree with it. A client that draws
# a free cell the server refuses is the exact failure this avoids, and it is
# invisible until a player tries to drop a shield into it.
#
# The grid is presentation only. Every placement is still arbitrated
# server-side; this widget never decides that a move is legal, it only draws
# what the server has already told it.
class_name ItemGrid
extends GridContainer

# Emitted with the *anchor* slot of the item, never the body cell that was
# clicked, so a handler never has to work out which item it received.
signal slot_left_clicked(slot: int)
signal slot_right_clicked(slot: int, item: Dictionary)

var _cells: Array[Panel] = []
var _items := {}
var _page := 0
var _rows := 0
var _selected_slot := -1


# build creates rows*columns cells. Call once, from the owner's _window_ready.
func build(rows: int) -> void:
	_rows = rows
	columns = LayoutSpec.INVENTORY_COLUMNS
	for i in LayoutSpec.INVENTORY_COLUMNS * rows:
		var cell := Panel.new()
		cell.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
		add_child(cell)
		_cells.append(cell)

		var text := Label.new()
		text.name = "Text"
		text.add_theme_font_size_override("font_size", 8)
		text.set_anchors_preset(Control.PRESET_FULL_RECT)
		text.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
		text.mouse_filter = Control.MOUSE_FILTER_IGNORE
		cell.add_child(text)

		var cell_idx := i
		cell.gui_input.connect(func(event: InputEvent): _on_cell_input(event, cell_idx))


func cell_count() -> int:
	return _cells.size()


func set_page(page: int) -> void:
	_page = page
	refresh()


func set_items(items: Dictionary) -> void:
	_items = items
	refresh()


func set_selected(slot: int) -> void:
	_selected_slot = slot
	refresh()


func items() -> Dictionary:
	return _items


func selected() -> int:
	return _selected_slot


# item_at resolves a cell to the item that owns it, following a body cell back
# to its anchor. Returns null for an empty cell.
func item_at(slot_num: int):
	if _items.has(slot_num):
		return _items[slot_num]
	var page_start: int = (slot_num / _cells.size()) * _cells.size()
	return covered_cells(_items, page_start, _cells.size(), _rows).get(slot_num)


# covered_cells maps every *body* cell on a page -- every cell of an item
# except its anchor -- to the item that owns it.
#
# The server's grid is a bounding box: an item anchored at slot s with width w
# and height h owns the w-by-h rectangle whose top-left corner is s. This is
# `world.Entity.MarkGrid` restated, and it must stay that way.
static func covered_cells(items: Dictionary, first: int, count: int, rows: int) -> Dictionary:
	var covered := {}
	var cols := LayoutSpec.INVENTORY_COLUMNS
	for i in count:
		var it = items.get(first + i)
		if it == null:
			continue
		var w: int = maxi(1, int(it.get("width", 1)))
		var h: int = maxi(1, int(it.get("height", 1)))
		var col := i % cols
		var row: int = i / cols
		# Clamped rather than wrapped. The server refuses an item that would
		# hang off an edge, so a rectangle that leaves the page here means the
		# two have already disagreed; drawing it wrapped onto the next row
		# would hide that behind a plausible-looking grid.
		for r in range(row, mini(row + h, rows)):
			for c in range(col, mini(col + w, cols)):
				if r == row and c == col:
					continue   # the anchor draws itself
				covered[first + r * cols + c] = it
	return covered


# first_free_slot finds where a width-by-height item would fit, mirroring
# world.Entity.FindFreeSlot: scan slots in order, take the first whose whole
# rectangle is clear and inside the page.
#
# This is a *suggestion*, not a decision. The server re-runs the same test and
# refuses the move if it disagrees, which is what makes it safe for the client
# to compute at all. Returns -1 when nothing fits.
static func first_free_slot(items: Dictionary, w: int, h: int, slot_count: int, rows: int) -> int:
	w = maxi(1, w)
	h = maxi(1, h)
	var cols := LayoutSpec.INVENTORY_COLUMNS
	var pages: int = slot_count / (cols * rows)
	for page in maxi(1, pages):
		var first := page * cols * rows
		var covered := covered_cells(items, first, cols * rows, rows)
		for i in cols * rows:
			var col := i % cols
			var row: int = i / cols
			if col + w > cols or row + h > rows:
				continue
			var clear := true
			for r in range(row, row + h):
				for c in range(col, col + w):
					var s := first + r * cols + c
					if items.has(s) or covered.has(s):
						clear = false
						break
				if not clear:
					break
			if clear:
				return first + i
	return -1


func refresh() -> void:
	var first := _page * _cells.size()
	var occupied := covered_cells(_items, first, _cells.size(), _rows)

	for i in _cells.size():
		var slot_num := first + i
		var text := _cells[i].get_node("Text") as Label
		var it = _items.get(slot_num)
		if it != null:
			var caption := _caption(it)
			text.text = caption
			_cells[i].tooltip_text = caption
			_cells[i].modulate = _tint(_selected_slot == slot_num, false)
		elif occupied.has(slot_num):
			var head_it = occupied[slot_num]
			text.text = "·"
			_cells[i].tooltip_text = "%s (Part)" % head_it.name
			# A body cell lights with its anchor, so selecting a 2x3 shield
			# shows the six cells it will vacate, not just its corner.
			_cells[i].modulate = _tint(_selected_slot == int(head_it.get("slot", -1)), true)
		else:
			text.text = ""
			_cells[i].tooltip_text = ""
			_cells[i].modulate = _tint(_selected_slot == slot_num, false)


func _caption(it) -> String:
	var refine := ""
	if it.get("refine_level", 0) > 0:
		refine = " +%d" % it.refine_level
	var count_str := "\nx%d" % it.count if it.get("count", 1) > 1 else ""
	return "%s%s%s" % [it.name, refine, count_str]


func _tint(is_selected: bool, is_body: bool) -> Color:
	if is_selected:
		return Color(1.3, 1.3, 0.6)
	return Color(0.8, 0.8, 0.8) if is_body else Color.WHITE


func _on_cell_input(event: InputEvent, cell_idx: int) -> void:
	if not (event is InputEventMouseButton):
		return
	var mb := event as InputEventMouseButton
	if not mb.pressed:
		return
	var slot_num := _page * _cells.size() + cell_idx
	var it = item_at(slot_num)
	if mb.button_index == MOUSE_BUTTON_RIGHT:
		if it != null:
			# The anchor, not the cell: a right-click anywhere on a 2x3 shield
			# uses the shield.
			slot_right_clicked.emit(int(it.get("slot", slot_num)), it)
	elif mb.button_index == MOUSE_BUTTON_LEFT:
		slot_left_clicked.emit(slot_num)
