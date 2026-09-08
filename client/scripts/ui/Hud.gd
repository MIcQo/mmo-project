# The heads-up display, laid out to the official reference.
#
# The geometry is measured off `User_Interface.png` on the Gameforge wiki and
# lives in `ui/layout_spec.gd`, which the headless test asserts against -- so a
# layout change that does not update the spec fails, and a spec entry with no
# node behind it fails too.
#
# Only the elements this game has data for are built. The reference documents
# 42; roughly thirty of them are windows for systems that do not exist here
# (pets, alchemy, guilds, groups, titles, relics, monster cards, auto-hunt,
# the premium shop set), and they are absent rather than present-and-empty.
#
# What is here, with the reference's numbering:
#
#   25/26/27  HP / SP / stamina, three thin bars in the bottom-left corner
#   15        experience, four round pearls beside them -- not a bar
#   28        the fast access field, one row of eight with a page selector
#   10        the round radar, its side buttons and its zoom
#   16/29/38  the window toggles, bottom-right
#   4, 7, 16, 29, 30   the chat log, world map, character, inventory and
#                      equipment windows, all draggable
extends CanvasLayer

const CharacterWindowScene := preload("res://scenes/ui/CharacterWindow.tscn")
const CharacterWindowScript := preload("res://scripts/ui/CharacterWindow.gd")
const InventoryWindowScene := preload("res://scenes/ui/InventoryWindow.tscn")
const EquipmentWindowScene := preload("res://scenes/ui/EquipmentWindow.tscn")
const RespawnDialogScene := preload("res://scenes/ui/RespawnDialog.tscn")
const BigMapScene := preload("res://scenes/ui/BigMap.tscn")
const ChatLogScene := preload("res://scenes/ui/ChatLog.tscn")
const ShopDialogScene := preload("res://scenes/ui/ShopDialog.tscn")
const RefineDialogScene := preload("res://scenes/ui/RefineDialog.tscn")
const TeleportDialogScene := preload("res://scenes/ui/TeleportDialog.tscn")
const TradeDialogScene := preload("res://scenes/ui/TradeDialog.tscn")
const PartyFrameScene := preload("res://scenes/ui/PartyFrame.tscn")
const QuestDialogScene := preload("res://scenes/ui/QuestDialog.tscn")
const QuestWindowScene := preload("res://scenes/ui/QuestWindow.tscn")
const StorageDialogScene := preload("res://scenes/ui/StorageDialog.tscn")
const GuildWindowScene := preload("res://scenes/ui/GuildWindow.tscn")
const CommunityDialogScene := preload("res://scenes/ui/CommunityDialog.tscn")
const SystemMenuScene := preload("res://scenes/ui/SystemMenu.tscn")

signal stat_allocated(stat: int)
signal respawn_requested(type: int)
signal minimap_zoom(delta: int)
signal shop_buy_requested(npc_id: int, vnum: int, count: int)
signal shop_sell_requested(npc_id: int, window: int, slot: int, count: int)
signal refine_requested(slot: int, use_scroll: bool)
signal teleport_requested(npc_id: int, destination_index: int)
signal unequip_requested(slot_index: int)
signal equip_requested(slot_index: int)
signal use_item_requested(slot_index: int)
signal move_item_requested(src_slot: int, dst_slot: int)
signal skill_allocated(vnum: int)
signal job_selected(job: int)
signal skill_use_requested(vnum: int)
# Phase 18. The safebox moves items between window 0 and window 2; the two
# signals are separate because a withdrawal has to find a free bag slot and a
# rearrangement inside the safebox does not.
signal storage_withdraw_requested(storage_slot: int, item: Dictionary)
signal storage_move_requested(src_slot: int, dst_slot: int)
signal storage_deposit_requested(inventory_slot: int, item: Dictionary)
signal guild_leave_requested()
signal guild_info_requested()
signal friend_add_requested(name: String)
signal friend_remove_requested(name: String)
signal block_add_requested(name: String)
signal block_remove_requested(name: String)
signal logout_requested()

@onready var _root: Control = $Root
@onready var _windows: Control = $Root/Windows
@onready var _damage_numbers: Control = $Root/DamageNumbers
@onready var _target_frame: PanelContainer = $Root/TargetFrame
@onready var _target_name: Label = $Root/TargetFrame/Rows/Name
@onready var _target_health: ProgressBar = $Root/TargetFrame/Rows/Health
@onready var _minimap: TextureRect = $Root/Radar/View
@onready var _radar_side: VBoxContainer = $Root/Radar/SideButtons
@onready var _radar_zoom: VBoxContainer = $Root/Radar/Zoom
@onready var _server: Label = $Root/Server
@onready var _vitals: VBoxContainer = $Root/Vitals
@onready var _exp_pearls: HBoxContainer = $Root/ExpPearls
@onready var _quickslots: HBoxContainer = $Root/Quickslots
@onready var _window_buttons: HBoxContainer = $Root/WindowButtons
@onready var _fps: Label = $Root/Fps
@onready var _debug: Label = $Root/Debug
@onready var _help: PanelContainer = $Root/Help
@onready var _help_text: Label = $Root/Help/Text

var _character_window: GameWindow = null
var _inventory_window: GameWindow = null
var _equipment_window: GameWindow = null
var _shop_dialog: GameWindow = null
var _refine_dialog: GameWindow = null
var _teleport_dialog: GameWindow = null
var _trade_dialog: GameWindow = null
var _quest_dialog: GameWindow = null
var _quest_window: GameWindow = null
var _party_frame: Control = null
var _big_map: GameWindow = null
var _chat: GameWindow = null
var _respawn_dialog: Control = null
var _storage_dialog: GameWindow = null
var _guild_window: GameWindow = null
var _community_dialog: GameWindow = null
var _system_menu: GameWindow = null

var _bars := {}
var _quickslot_buttons: Array = []
var _quickslot_skills: Array = [0, 0, 0, 0, 0, 0, 0, 0]
var _quickslot_cooldowns: Dictionary = {}

const HELP := """WASD           move, relative to the camera
Left click     walk there, or target and attack what you clicked
Hold left      on ground, follow the cursor; on a target, keep attacking
Q / E          rotate the camera        Right-drag  free look
Wheel          zoom                     Tab         cycle target
Space          attack target            X           loot nearest drop
C              character status         V           skills
B              emotions                 N           quests
I              inventory                U           equipment
M              world map                L           chat log
H              this help
F1             debug overlay and tile grid          F2  screenshot"""


func _ready() -> void:
	# 25 HP, 26 SP, 27 stamina. Three thin bars tight in the corner, no numbers
	# on them -- the reference shows the figures on hover, and at 7 pixels tall
	# there is nowhere to put them.
	_add_bar("hp", "HP", Color(0.74, 0.16, 0.14))
	_add_bar("sp", "SP", Color(0.18, 0.34, 0.76))
	_add_bar("stamina", "ST", Color(0.78, 0.66, 0.18))

	# 28: one row of eight -- 1-4, then F1-F4 -- with the page selector at its
	# right. Four pages, switched with SHIFT+1..4 in the original.
	for i in LayoutSpec.QUICKSLOTS:
		if i == LayoutSpec.QUICKSLOTS / 2:
			var divider := ColorRect.new()
			divider.name = "Divider"
			divider.color = Color(0.45, 0.35, 0.17, 0.8)
			divider.custom_minimum_size = Vector2(2, LayoutSpec.SLOT)
			divider.mouse_filter = Control.MOUSE_FILTER_IGNORE
			_quickslots.add_child(divider)
		_quickslots.add_child(_make_quickslot(i))
	_quickslots.add_child(_make_page_indicator())

	# 10: the reference stacks buttons down the radar's left edge and puts zoom
	# on its right. Only the map button has anything behind it here.
	_add_radar_button(_radar_side, "M", "World map", toggle_big_map)
	_add_radar_button(_radar_zoom, "+", "Zoom in", func(): minimap_zoom.emit(-1))
	_add_radar_button(_radar_zoom, "-", "Zoom out", func(): minimap_zoom.emit(1))

	_character_window = _add_window(CharacterWindowScene)
	_character_window.stat_allocated.connect(func(stat: int): stat_allocated.emit(stat))
	_character_window.skill_allocated.connect(func(vnum: int): skill_allocated.emit(vnum))
	_character_window.job_selected.connect(func(job: int): job_selected.emit(job))
	_character_window.skill_use_requested.connect(func(vnum: int): skill_use_requested.emit(vnum))
	_inventory_window = _add_window(InventoryWindowScene)
	_inventory_window.item_right_clicked.connect(_on_inventory_item_right_clicked)
	_inventory_window.item_moved.connect(func(src: int, dst: int): move_item_requested.emit(src, dst))
	_equipment_window = _add_window(EquipmentWindowScene)
	_equipment_window.unequip_requested.connect(func(slot: int): unequip_requested.emit(slot))
	_shop_dialog = _add_window(ShopDialogScene)
	_shop_dialog.buy_requested.connect(func(npc_id: int, vnum: int, count: int):
		shop_buy_requested.emit(npc_id, vnum, count)
	)
	_refine_dialog = _add_window(RefineDialogScene)
	_refine_dialog.refine_requested.connect(func(slot: int, use_scroll: bool):
		refine_requested.emit(slot, use_scroll)
	)
	_teleport_dialog = _add_window(TeleportDialogScene)
	_teleport_dialog.teleport_requested.connect(func(npc_id: int, destination_index: int):
		teleport_requested.emit(npc_id, destination_index)
	)
	_trade_dialog = _add_window(TradeDialogScene)
	_quest_dialog = _add_window(QuestDialogScene)
	_quest_window = _add_window(QuestWindowScene)
	_party_frame = PartyFrameScene.instantiate()
	_root.add_child(_party_frame)
	_big_map = _add_window(BigMapScene)
	_chat = _add_window(ChatLogScene)
	# Chat is the one window the reference leaves open by default.
	_chat.open_at(LayoutSpec.ELEMENTS["chat"].at)

	_respawn_dialog = RespawnDialogScene.instantiate()
	_root.add_child(_respawn_dialog)
	_respawn_dialog.respawn_requested.connect(func(type: int): respawn_requested.emit(type))

	_storage_dialog = _add_window(StorageDialogScene)
	_storage_dialog.withdraw_requested.connect(func(slot: int, it: Dictionary):
		storage_withdraw_requested.emit(slot, it)
	)
	_storage_dialog.storage_moved.connect(func(src: int, dst: int):
		storage_move_requested.emit(src, dst)
	)
	_guild_window = _add_window(GuildWindowScene)
	_guild_window.guild_leave_requested.connect(func(): guild_leave_requested.emit())
	_guild_window.guild_info_requested.connect(func(): guild_info_requested.emit())
	_community_dialog = _add_window(CommunityDialogScene)
	_community_dialog.friend_add_requested.connect(func(n: String): friend_add_requested.emit(n))
	_community_dialog.friend_remove_requested.connect(func(n: String): friend_remove_requested.emit(n))
	_community_dialog.block_add_requested.connect(func(n: String): block_add_requested.emit(n))
	_community_dialog.block_remove_requested.connect(func(n: String): block_remove_requested.emit(n))
	_system_menu = _add_window(SystemMenuScene)
	_system_menu.logout_requested.connect(func(): logout_requested.emit())

	# 16, 29, 38 of the reference's bottom-right cluster. The other two it shows
	# there -- currency and community -- have no system behind them.
	_add_window_button("C", "Character", toggle_character_window)
	_add_window_button("I", "Inventory", toggle_inventory)
	_add_window_button("U", "Equipment", toggle_equipment)

	_help_text.text = HELP


# How often the frame counter redraws. Engine.get_frames_per_second() is already
# averaged over a second, so reading it every frame would only make the Label
# re-lay-out sixty times a second to show almost the same number -- the counter
# itself would be part of what it was measuring.
const FPS_INTERVAL := 0.25
var _fps_accum := 0.0


func _process(delta: float) -> void:
	_update_quickslot_cooldowns()
	_fps_accum += delta
	if _fps_accum < FPS_INTERVAL:
		return
	_fps_accum = 0.0
	_fps.text = "%d fps" % Engine.get_frames_per_second()


# ---------------------------------------------------------------- construction

func _add_window(scene: PackedScene) -> GameWindow:
	var window := scene.instantiate() as GameWindow
	_windows.add_child(window)
	return window


func _add_bar(key: String, caption: String, fill: Color) -> void:
	var row := HBoxContainer.new()
	row.add_theme_constant_override("separation", 3)

	var label := Label.new()
	label.text = caption
	label.custom_minimum_size = Vector2(18, 0)
	label.add_theme_font_size_override("font_size", 9)
	row.add_child(label)

	var bar := ProgressBar.new()
	bar.custom_minimum_size = Vector2(82, 7)
	bar.size_flags_horizontal = Control.SIZE_EXPAND_FILL
	bar.size_flags_vertical = Control.SIZE_SHRINK_CENTER
	bar.max_value = 1.0
	bar.value = 0.0
	bar.show_percentage = false
	var fill_style := StyleBoxFlat.new()
	fill_style.bg_color = fill
	bar.add_theme_stylebox_override("fill", fill_style)
	row.add_child(bar)

	_vitals.add_child(row)
	_bars[key] = bar


# The quickslots are empty and wired to nothing: skills are Phase 5 and usable
# items are Phase 4. They exist because the bar is always on screen in the
# original and is most of what the bottom centre looks like.
func _make_quickslot(index: int) -> Control:
	var slot := Panel.new()
	slot.name = "Slot%d" % (index + 1)
	slot.custom_minimum_size = Vector2(LayoutSpec.SLOT, LayoutSpec.SLOT)
	slot.mouse_filter = Control.MOUSE_FILTER_PASS

	var number := Label.new()
	number.name = "Num"
	# 1-4 then F1-F4, the reference's own labelling.
	number.text = str(index + 1) if index < 4 else "F%d" % (index - 3)
	number.position = Vector2(2, 0)
	number.add_theme_font_size_override("font_size", 8)
	number.modulate = Color(1, 1, 1, 0.4)
	number.mouse_filter = Control.MOUSE_FILTER_IGNORE
	slot.add_child(number)

	var btn := Button.new()
	btn.name = "Btn"
	btn.set_anchors_preset(Control.PRESET_FULL_RECT)
	btn.flat = true
	btn.focus_mode = Control.FOCUS_NONE
	btn.add_theme_font_size_override("font_size", 8)
	btn.tooltip_text = "quickslot %d" % (index + 1)
	btn.pressed.connect(func(): trigger_quickslot(index))
	slot.add_child(btn)

	var cd_label := Label.new()
	cd_label.name = "Cd"
	cd_label.set_anchors_preset(Control.PRESET_FULL_RECT)
	cd_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	cd_label.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
	cd_label.add_theme_font_size_override("font_size", 9)
	cd_label.add_theme_color_override("font_color", Color(1, 0.3, 0.3))
	cd_label.mouse_filter = Control.MOUSE_FILTER_IGNORE
	cd_label.visible = false
	slot.add_child(cd_label)

	_quickslot_buttons.append({"panel": slot, "btn": btn, "cd": cd_label, "number": number})
	return slot


func trigger_quickslot(index: int) -> void:
	if index < 0 or index >= _quickslot_skills.size():
		return
	var vnum: int = _quickslot_skills[index]
	if vnum > 0:
		skill_use_requested.emit(vnum)


func bind_skill_to_slot(index: int, vnum: int) -> void:
	if index < 0 or index >= _quickslot_skills.size():
		return
	_quickslot_skills[index] = vnum
	_update_quickslot_visual(index)


func _update_quickslot_visual(index: int) -> void:
	if index < 0 or index >= _quickslot_buttons.size():
		return
	var entry = _quickslot_buttons[index]
	var vnum: int = _quickslot_skills[index]
	if vnum <= 0:
		entry.btn.text = ""
		entry.btn.tooltip_text = "quickslot %d" % (index + 1)
		return
	var skill_name: String = CharacterWindowScript.SKILL_NAMES.get(vnum, "Skill %d" % vnum)
	entry.btn.text = skill_name.substr(0, 4)
	entry.btn.tooltip_text = "%s (%d)" % [skill_name, vnum]


func set_skill_cooldown(vnum: int, duration_ms: int) -> void:
	_quickslot_cooldowns[vnum] = Time.get_ticks_msec() + duration_ms


func _update_quickslot_cooldowns() -> void:
	var now := Time.get_ticks_msec()
	for i in range(_quickslot_buttons.size()):
		var entry = _quickslot_buttons[i]
		var vnum: int = _quickslot_skills[i]
		if vnum <= 0:
			entry.cd.visible = false
			continue
		var expiry: int = _quickslot_cooldowns.get(vnum, 0)
		if expiry > now:
			var remaining_sec: float = float(expiry - now) / 1000.0
			entry.cd.visible = true
			entry.cd.text = "%.1f" % remaining_sec
			entry.btn.modulate = Color(0.5, 0.5, 0.5, 0.8)
		else:
			entry.cd.visible = false
			entry.btn.modulate = Color(1, 1, 1, 1)


func _make_page_indicator() -> Control:
	var page := Panel.new()
	page.name = "PageIndicator"
	page.custom_minimum_size = Vector2(16, LayoutSpec.SLOT)
	page.tooltip_text = "quickslot page 1 of %d" % LayoutSpec.INVENTORY_PAGES
	var label := Label.new()
	label.text = "1"
	label.set_anchors_preset(Control.PRESET_FULL_RECT)
	label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	label.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
	label.add_theme_font_size_override("font_size", 9)
	label.mouse_filter = Control.MOUSE_FILTER_IGNORE
	page.add_child(label)
	return page


func _add_radar_button(into: Container, text: String, tooltip: String, action: Callable) -> void:
	var button := Button.new()
	button.text = text
	button.tooltip_text = tooltip
	button.custom_minimum_size = Vector2(18, 18)
	button.focus_mode = Control.FOCUS_NONE
	button.add_theme_font_size_override("font_size", 10)
	button.pressed.connect(action)
	into.add_child(button)


func _add_window_button(text: String, tooltip: String, action: Callable) -> void:
	var button := Button.new()
	button.text = text
	button.tooltip_text = tooltip
	button.custom_minimum_size = Vector2(32, 24)
	# Space is attack, and a focused Button treats Space as a press.
	button.focus_mode = Control.FOCUS_NONE
	button.pressed.connect(action)
	_window_buttons.add_child(button)


# ---------------------------------------------------------------- what World calls

func set_vitals(hp: int, max_hp: int, sp: int, max_sp: int) -> void:
	_set_bar("hp", hp, max_hp)
	_set_bar("sp", sp, max_sp)
	if _character_window != null:
		_character_window.set_vitals(hp, max_hp, sp, max_sp)


func set_stamina(stamina: int, max_stamina: int) -> void:
	_set_bar("stamina", stamina, max_stamina)


func _set_bar(key: String, value: int, maximum: int) -> void:
	var bar: ProgressBar = _bars.get(key)
	if bar == null:
		return
	bar.max_value = maxf(float(maximum), 1.0)
	bar.value = float(value)
	bar.tooltip_text = "-" if maximum <= 0 else "%d / %d" % [value, maximum]


func set_status(pkt) -> void:
	if _character_window != null:
		_character_window.set_status(pkt)
	if pkt == null:
		return
	if pkt.exp_next > 0:
		_exp_pearls.set_progress(pkt.exp, pkt.exp_next)
	else:
		_exp_pearls.set_capped()


func set_identity(character_name: String) -> void:
	if _character_window != null:
		_character_window.set_identity(character_name)


func set_target(entity_name: String, hp: int, max_hp: int) -> void:
	_target_frame.visible = true
	_target_name.text = entity_name
	_target_health.max_value = maxf(float(max_hp), 1.0)
	_target_health.value = float(hp)


func clear_target() -> void:
	_target_frame.visible = false


func set_inventory(items: Dictionary) -> void:
	if _inventory_window != null:
		_inventory_window.set_items(items)


func set_storage(items: Dictionary) -> void:
	if _storage_dialog != null:
		_storage_dialog.set_items(items)


func storage_items() -> Dictionary:
	return _storage_dialog.items() if _storage_dialog != null else {}


func set_guild_info(guild_id: int, guild_name: String, level: int, master_id: int, members: Array) -> void:
	if _guild_window != null:
		_guild_window.set_info(guild_id, guild_name, level, master_id, members)


func set_weapon(weapon_name: String) -> void:
	if _equipment_window != null:
		_equipment_window.set_weapon(weapon_name)


func set_equipment(equipment: Dictionary) -> void:
	if _equipment_window != null:
		_equipment_window.set_equipment(equipment)


func set_gold(gold: int) -> void:
	if _inventory_window != null:
		_inventory_window.set_currency("Yang", gold)


func open_shop(id: int, shop_name: String, items: Array) -> void:
	if _shop_dialog != null:
		_shop_dialog.open_shop(id, shop_name, items)


func open_refine() -> void:
	if _refine_dialog != null:
		_refine_dialog.open_refine()


func on_refine_result(ok: bool, destroyed: bool, new_level: int) -> void:
	if _refine_dialog != null:
		_refine_dialog.on_refine_result(ok, destroyed, new_level)


func open_teleport(id: int, npc_name: String, destinations: Array) -> void:
	if _teleport_dialog != null:
		_teleport_dialog.open_teleport(id, npc_name, destinations)


func start_trade(partner_name: String) -> void:
	if _trade_dialog != null:
		_trade_dialog.start_trade(partner_name)


func update_trade_offer(is_partner: bool, gold: int, items: Array) -> void:
	if _trade_dialog != null:
		_trade_dialog.update_offer(is_partner, gold, items)


func on_trade_lock(is_partner: bool) -> void:
	if _trade_dialog != null:
		_trade_dialog.on_lock(is_partner)


func on_trade_accept(is_partner: bool) -> void:
	if _trade_dialog != null:
		_trade_dialog.on_accept(is_partner)


func on_trade_result(code: int, message: String) -> void:
	if _trade_dialog != null:
		_trade_dialog.on_result(code, message)


func update_party(leader_id: int, members: Array) -> void:
	if _party_frame != null:
		_party_frame.update_party(leader_id, members)


func focus_chat() -> void:
	if _chat != null:
		if not _chat.visible:
			_chat.visible = true
		_chat.focus_input()


func set_skills(job: int, skill_points: int, skills: Array, player_level: int, player_class: int) -> void:
	if _character_window != null:
		_character_window.set_skills(job, skill_points, skills, player_level, player_class)
	var slot_idx := 0
	for sk in skills:
		if sk.level > 0 or sk.mastery > 0:
			if slot_idx < _quickslot_skills.size() and _quickslot_skills[slot_idx] == 0:
				bind_skill_to_slot(slot_idx, sk.vnum)
				slot_idx += 1


func update_skill(skill_points: int, skill_vnum: int, level: int, mastery: int) -> void:
	if _character_window != null:
		_character_window.update_skill(skill_points, skill_vnum, level, mastery)
	if level > 0 or mastery > 0:
		var found := false
		for s in _quickslot_skills:
			if s == skill_vnum:
				found = true
				break
		if not found:
			for i in range(_quickslot_skills.size()):
				if _quickslot_skills[i] == 0:
					bind_skill_to_slot(i, skill_vnum)
					break


func _on_inventory_item_right_clicked(slot: int, item: Dictionary) -> void:
	if _refine_dialog != null and _refine_dialog.visible:
		_refine_dialog.select_item_to_refine(slot, item)
		return
	if _shop_dialog != null and _shop_dialog.visible:
		shop_sell_requested.emit(_shop_dialog.npc_id, 0, slot, item.get("count", 1))
		return
	# With the safebox open, a right-click deposits rather than equips. It is
	# checked after the shop and the blacksmith because those are opened by
	# standing at one specific NPC, and the safebox is another.
	if _storage_dialog != null and _storage_dialog.visible:
		storage_deposit_requested.emit(slot, item)
		return
	var vnum: int = item.get("vnum", 0)
	if vnum == 103:
		use_item_requested.emit(slot)
		return
	equip_requested.emit(slot)


func set_debug(text: String) -> void:
	_debug.text = text


func set_debug_visible(visible_now: bool) -> void:
	_debug.visible = visible_now


# open_character_tab is what C, V, B and N all go through.
#
# Pressing a key for the tab you are already looking at closes the window --
# every one of them is a toggle, as the original's are. Pressing it for a
# *different* tab switches to that tab and leaves the window open, which is what
# makes C reliably mean "show me my status" rather than "close whatever I was
# reading".
func open_character_tab(tab: String) -> void:
	if _character_window.visible and _character_window.current_tab() == tab:
		_character_window.close()
		return
	_character_window.show_tab(tab)
	if not _character_window.visible:
		_character_window.open_at(LayoutSpec.ELEMENTS["character"].at)


func toggle_character_window() -> void:
	open_character_tab("Status")


func toggle_inventory() -> void:
	_inventory_window.toggle_at(LayoutSpec.ELEMENTS["inventory"].at)


func toggle_equipment() -> void:
	_equipment_window.toggle_at(LayoutSpec.ELEMENTS["equipment"].at)


func toggle_big_map() -> void:
	_big_map.toggle_at(LayoutSpec.ELEMENTS["big_map"].at)


func toggle_chat() -> void:
	_chat.toggle_at(LayoutSpec.ELEMENTS["chat"].at)


func toggle_help() -> void:
	_help.visible = not _help.visible


func toggle_quest_window() -> void:
	if _quest_window != null:
		_quest_window.toggle_at(Vector2(200, 100))


func open_quest_dialog(pkt) -> void:
	if _quest_dialog != null:
		_quest_dialog.open_dialog(pkt)


func update_quest_list(quests: Array) -> void:
	if _quest_window != null:
		_quest_window.set_quests(quests)


func update_quest(quest_id: int, state: int, progress: int, target_count: int) -> void:
	if _quest_window != null:
		_quest_window.update_quest(quest_id, state, progress, target_count)


func show_respawn() -> void:
	if _respawn_dialog != null:
		_respawn_dialog.visible = true


func hide_respawn() -> void:
	if _respawn_dialog != null:
		_respawn_dialog.visible = false


func log_line(line: String, channel: String = "Info") -> void:
	if _chat != null:
		_chat.log_line(line, channel)


func minimap() -> TextureRect:
	return _minimap


func big_map() -> GameWindow:
	return _big_map


func chat() -> GameWindow:
	return _chat


func window(name: String) -> GameWindow:
	match name:
		"character": return _character_window
		"inventory": return _inventory_window
		"equipment": return _equipment_window
		"big_map": return _big_map
		"chat": return _chat
		"trade": return _trade_dialog
		"quest": return _quest_window
		"quest_dialog": return _quest_dialog
		"shop": return _shop_dialog
		"refine": return _refine_dialog
		"teleport": return _teleport_dialog
		"safebox": return _storage_dialog
		"guild": return _guild_window
		"community": return _community_dialog
		"system_menu": return _system_menu
	return null


func set_coords(x: float, y: float) -> void:
	# The reference puts the coordinates under the radar, beside the server and
	# channel; this game has one channel, so the map id stands in for it.
	_server.text = "%s   %d, %d" % [_server_label, int(x), int(y)]


var _server_label := "-"


func set_server(text: String) -> void:
	_server_label = text
	_server.text = text


func damage_numbers() -> Control:
	return _damage_numbers


func open_storage() -> void:
	if _storage_dialog != null:
		_storage_dialog.open_at(LayoutSpec.ELEMENTS["safebox"].at)


func open_guild() -> void:
	if _guild_window != null:
		# The window's own opener, not open_at: opening is what asks the server
		# for a fresh roster.
		_guild_window.open_guild()


func open_community() -> void:
	if _community_dialog != null:
		_community_dialog.open_community()


func toggle_system_menu() -> void:
	if _system_menu != null:
		if _system_menu.visible:
			_system_menu.close()
		else:
			_system_menu.open_at(LayoutSpec.ELEMENTS["system_menu"].at)


func set_friend_list(names: Array) -> void:
	if _community_dialog != null:
		_community_dialog.set_friends(names)


func set_block_list(names: Array) -> void:
	if _community_dialog != null:
		_community_dialog.set_blocks(names)
