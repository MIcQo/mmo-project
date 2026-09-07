extends GameWindow

signal refine_requested(slot: int, use_scroll: bool)

@onready var _item_label: Label = $Body/Box/ItemLabel
@onready var _scroll_check: CheckBox = $Body/Box/ScrollCheck
@onready var _upgrade_button: Button = $Body/Box/UpgradeButton
@onready var _status_label: Label = $Body/Box/StatusLabel

var selected_slot: int = -1
var selected_item = null


func _window_ready() -> void:
	_upgrade_button.pressed.connect(_on_upgrade_pressed)
	_upgrade_button.disabled = true


func open_refine() -> void:
	selected_slot = -1
	selected_item = null
	_status_label.text = "Right-click an item in inventory to refine"
	_item_label.text = "No item selected"
	_upgrade_button.disabled = true
	open_at(Vector2(260, 140))


func select_item_to_refine(slot: int, item: Dictionary) -> void:
	selected_slot = slot
	selected_item = item
	var lvl: int = item.get("refine_level", 0)
	_item_label.text = "%s (+%d)" % [item.name, lvl]
	_upgrade_button.disabled = false
	_status_label.text = "Upgrade to +%d (50%% chance)" % (lvl + 1)


func on_refine_result(ok: bool, destroyed: bool, new_level: int) -> void:
	if ok:
		_status_label.text = "Refinement succeeded! (+%d)" % new_level
		if selected_item != null:
			selected_item["refine_level"] = new_level
			_item_label.text = "%s (+%d)" % [selected_item.name, new_level]
	elif destroyed:
		_status_label.text = "Refinement failed! The item was destroyed."
		selected_slot = -1
		selected_item = null
		_item_label.text = "No item selected"
		_upgrade_button.disabled = true
	else:
		_status_label.text = "Refinement failed, but item was preserved."


func _on_upgrade_pressed() -> void:
	if selected_slot < 0:
		return
	refine_requested.emit(selected_slot, _scroll_check.button_pressed)
