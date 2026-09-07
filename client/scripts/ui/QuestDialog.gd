# Quest interaction dialog presented when talking to quest NPCs.
# Displays NPC dialog, objectives, rewards, and Accept/Complete buttons.
extends GameWindow

@onready var _title_lbl: Label = $Body/Box/TitleLabel
@onready var _text_lbl: Label = $Body/Box/TextLabel
@onready var _rewards_box: VBoxContainer = $Body/Box/RewardsContainer
@onready var _rewards_lbl: Label = $Body/Box/RewardsContainer/RewardsText
@onready var _accept_btn: Button = $Body/Box/Buttons/AcceptBtn
@onready var _complete_btn: Button = $Body/Box/Buttons/CompleteBtn
@onready var _close_btn: Button = $Body/Box/Buttons/CloseBtn

var _quest_id: int = 0
var _state: int = 0
var _npc_id: int = 0


func _window_ready() -> void:
	_accept_btn.pressed.connect(_on_accept_pressed)
	_complete_btn.pressed.connect(_on_complete_pressed)
	_close_btn.pressed.connect(close)
	_accept_btn.focus_mode = Control.FOCUS_NONE
	_complete_btn.focus_mode = Control.FOCUS_NONE
	_close_btn.focus_mode = Control.FOCUS_NONE


func open_dialog(pkt) -> void:
	_npc_id = pkt.npc_id
	_quest_id = pkt.quest_id
	_state = pkt.state

	set_window_title(pkt.title if pkt.title != "" else "Quest")
	_title_lbl.text = pkt.title
	_text_lbl.text = pkt.text

	# Format rewards
	var reward_parts: Array[String] = []
	if pkt.reward_exp > 0:
		reward_parts.append("%d EXP" % pkt.reward_exp)
	if pkt.reward_gold > 0:
		reward_parts.append("%d Yang" % pkt.reward_gold)
	if pkt.reward_item_vnum > 0 and pkt.reward_item_count > 0:
		reward_parts.append("%s x%d" % [_item_name(pkt.reward_item_vnum), pkt.reward_item_count])
	if pkt.reward_horse_level > 0:
		reward_parts.append("Horse Level %d" % pkt.reward_horse_level)

	if reward_parts.is_empty():
		_rewards_box.visible = false
	else:
		_rewards_box.visible = true
		_rewards_lbl.text = ", ".join(reward_parts)

	# Configure buttons based on state
	if _quest_id == 0:
		# Generic info dialog
		_accept_btn.visible = false
		_complete_btn.visible = false
		_close_btn.visible = true
	elif _state == 0:
		# Available to accept
		_accept_btn.visible = true
		_complete_btn.visible = false
		_close_btn.visible = true
	elif _state == 1:
		# In progress or ready to complete
		_accept_btn.visible = false
		_complete_btn.visible = true
		_close_btn.visible = true
	else:
		_accept_btn.visible = false
		_complete_btn.visible = false
		_close_btn.visible = true

	open_at(Vector2(260, 160))


func _on_accept_pressed() -> void:
	if _quest_id > 0:
		Net.send_quest_action(_quest_id, Packets.QUEST_ACTION_TYPE_ACCEPT)
	close()


func _on_complete_pressed() -> void:
	if _quest_id > 0:
		Net.send_quest_action(_quest_id, Packets.QUEST_ACTION_TYPE_COMPLETE)
	close()


func _item_name(vnum: int) -> String:
	match vnum:
		101: return "Bone Fragment"
		102: return "Rusty Dagger"
		103: return "Health Potion"
		104: return "Iron Sword"
		50005: return "Horse Medal"
		50051: return "Horse Picture"
		50052: return "Armored Horse Book"
		70001: return "Blessing Scroll"
		_: return "Item %d" % vnum
