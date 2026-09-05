# The equipment window: element 30 on the official reference.
#
# A *separate* window from the inventory, sitting above it -- which is what the
# reference shows and what an earlier pass got wrong by embedding the doll in
# the inventory. It is a 3x5 paper-doll with the character silhouette down the
# middle column and the slots either side of it.
#
# Only the weapon slot is live: the server auto-equips the best weapon in the
# bag and has no equipment slots of its own until Phase 4b. The rest are drawn
# because the doll is the shape it will keep, and each says what it is waiting
# for on hover.
extends GameWindow

@onready var _pages: HBoxContainer = $Body/Box/Pages
@onready var _doll: GridContainer = $Body/Box/Doll

var _slots := {}
var _page_buttons: Array[Button] = []


func _window_ready() -> void:
	for i in LayoutSpec.EQUIPMENT_TABS.size():
		var page := Button.new()
		page.text = LayoutSpec.EQUIPMENT_TABS[i]
		page.focus_mode = Control.FOCUS_NONE
		page.custom_minimum_size = Vector2(24, 0)
		# The second equipment page is Phase 4b, with the slots themselves.
		page.disabled = i > 0
		if i > 0:
			page.tooltip_text = "a second equipment set needs equipment slots -- Phase 4b"
		_pages.add_child(page)
		_page_buttons.append(page)

	for name in LayoutSpec.EQUIPMENT_SLOTS:
		if name == "":
			# The middle column is the character silhouette, not a slot.
			var figure := ColorRect.new()
			figure.color = Color(0.26, 0.24, 0.28)
			figure.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
			figure.mouse_filter = Control.MOUSE_FILTER_IGNORE
			_doll.add_child(figure)
			continue

		var slot := Panel.new()
		slot.name = name
		slot.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
		slot.tooltip_text = name if name == "Weapon" else "%s -- equipment slots are Phase 4b" % name
		_doll.add_child(slot)
		_slots[name] = slot

		var caption := Label.new()
		caption.name = "Caption"
		caption.text = ""
		caption.add_theme_font_size_override("font_size", 8)
		caption.set_anchors_preset(Control.PRESET_FULL_RECT)
		caption.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
		caption.mouse_filter = Control.MOUSE_FILTER_IGNORE
		slot.add_child(caption)


func set_weapon(weapon_name: String) -> void:
	var slot: Panel = _slots.get("Weapon")
	if slot == null:
		return
	var caption := slot.get_node("Caption") as Label
	caption.text = weapon_name
	slot.tooltip_text = "Weapon: %s" % weapon_name if weapon_name != "" else "Weapon"
