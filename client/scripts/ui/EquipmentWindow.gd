# The equipment window: element 30 on the official reference.
extends GameWindow

signal unequip_requested(slot_index: int)

const SLOT_MAP := {
	"Weapon": 0,
	"Helmet": 1,
	"Armour": 2,
	"Bracelet": 3,
	"Shield": 4,
	"Necklace": 5,
	"Earring": 6,
	"Shoes": 7,
	"Talisman": 8,
	"Gloves": 9,
}

@onready var _pages: HBoxContainer = $Body/Box/Pages
@onready var _doll: GridContainer = $Body/Box/Doll

var _slots := {}
var _page_buttons: Array[Button] = []
var _equipped := {}


func _window_ready() -> void:
	for i in LayoutSpec.EQUIPMENT_TABS.size():
		var page := Button.new()
		page.text = LayoutSpec.EQUIPMENT_TABS[i]
		page.focus_mode = Control.FOCUS_NONE
		page.custom_minimum_size = Vector2(24, 0)
		page.disabled = i > 0
		if i > 0:
			page.tooltip_text = "Page II"
		_pages.add_child(page)
		_page_buttons.append(page)

	for name in LayoutSpec.EQUIPMENT_SLOTS:
		if name == "":
			var figure := ColorRect.new()
			figure.color = Color(0.26, 0.24, 0.28)
			figure.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
			figure.mouse_filter = Control.MOUSE_FILTER_IGNORE
			_doll.add_child(figure)
			continue

		var slot := Panel.new()
		slot.name = name
		slot.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
		slot.tooltip_text = name
		_doll.add_child(slot)
		_slots[name] = slot

		var slot_name: String = str(name)
		slot.gui_input.connect(func(event: InputEvent):
			if not (event is InputEventMouseButton):
				return
			var mb := event as InputEventMouseButton
			if mb.pressed and mb.button_index == MOUSE_BUTTON_RIGHT:
				var idx = SLOT_MAP.get(slot_name, -1)
				if idx >= 0 and _equipped.has(idx):
					unequip_requested.emit(idx)
		)

		var caption := Label.new()
		caption.name = "Caption"
		caption.text = ""
		caption.add_theme_font_size_override("font_size", 8)
		caption.set_anchors_preset(Control.PRESET_FULL_RECT)
		caption.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
		caption.mouse_filter = Control.MOUSE_FILTER_IGNORE
		slot.add_child(caption)


func set_equipment(equipment: Dictionary) -> void:
	_equipped = equipment
	for name in SLOT_MAP:
		var idx: int = SLOT_MAP[name]
		var slot: Panel = _slots.get(name)
		if slot == null:
			continue
		var caption := slot.get_node("Caption") as Label
		var it = _equipped.get(idx)
		if it == null:
			caption.text = ""
			slot.tooltip_text = name
		else:
			var refine := ""
			if it.get("refine_level", 0) > 0:
				refine = " +%d" % it.refine_level
			caption.text = "%s%s" % [it.name, refine]
			slot.tooltip_text = "%s: %s%s (Right-click to unequip)" % [name, it.name, refine]


func set_weapon(weapon_name: String) -> void:
	var slot: Panel = _slots.get("Weapon")
	if slot == null:
		return
	var caption := slot.get_node("Caption") as Label
	caption.text = weapon_name
	slot.tooltip_text = "Weapon: %s" % weapon_name if weapon_name != "" else "Weapon"

