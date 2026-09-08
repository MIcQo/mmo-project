# The safebox: window 32 on the official reference, opened by the Storage
# Keeper (npc vnum 9005).
#
# Forty-five slots, five wide and nine deep -- one inventory page. It shares
# ItemGrid with the inventory, so an item's footprint is computed in exactly
# one place on this side of the wire.
#
# Deposits and withdrawals are ordinary MoveItem packets between window 0 and
# window 2. The server refuses a move straight between the safebox and the
# equipment doll (error 35), so this window never offers one.
extends GameWindow

@onready var _grid: ItemGrid = $Body/Box/Grid

# Emitted with the slot the player right-clicked in the safebox. The listener
# decides where in the bag it lands.
signal withdraw_requested(storage_slot: int, item: Dictionary)
signal storage_moved(src_slot: int, dst_slot: int)


func _window_ready() -> void:
	_grid.build(LayoutSpec.INVENTORY_ROWS)
	_grid.slot_right_clicked.connect(func(slot: int, it: Dictionary): withdraw_requested.emit(slot, it))
	_grid.slot_left_clicked.connect(_on_left_click)


# Left click rearranges inside the safebox, exactly as it does in the bag: the
# source is the held item's anchor, the destination is the cell clicked.
func _on_left_click(slot_num: int) -> void:
	var selected := _grid.selected()
	if selected >= 0 and selected != slot_num:
		storage_moved.emit(selected, slot_num)
		_grid.set_selected(-1)
		return
	var it = _grid.item_at(slot_num)
	if it != null:
		_grid.set_selected(int(it.get("slot", slot_num)))
	else:
		_grid.set_selected(-1)


func set_items(items: Dictionary) -> void:
	_grid.set_items(items)


func items() -> Dictionary:
	return _grid.items()


func open_storage() -> void:
	open_at(LayoutSpec.ELEMENTS["safebox"].at)


func close_storage() -> void:
	close()
