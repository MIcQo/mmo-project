# The bilateral trade window. Shows both players' offered items and gold with
# lock, accept and cancel buttons. Opens when a trade is started and closes on
# completion or cancellation.
extends GameWindow

@onready var _header: Label = $Body/Box/Header
@onready var _my_items: VBoxContainer = $Body/Box/Columns/MyOffer/MyItems
@onready var _their_items: VBoxContainer = $Body/Box/Columns/TheirOffer/TheirItems
@onready var _my_gold: Label = $Body/Box/Columns/MyOffer/MyGold
@onready var _their_gold: Label = $Body/Box/Columns/TheirOffer/TheirGold
@onready var _lock_btn: Button = $Body/Box/Buttons/Lock
@onready var _accept_btn: Button = $Body/Box/Buttons/Accept
@onready var _cancel_btn: Button = $Body/Box/Buttons/Cancel

const MAX_TRADE_SLOTS := 8

var partner_name := ""
var _my_locked := false
var _their_locked := false


func _window_ready() -> void:
	_lock_btn.pressed.connect(func(): Net.send_trade_lock())
	_accept_btn.pressed.connect(func(): Net.send_trade_accept())
	_cancel_btn.pressed.connect(func(): Net.send_trade_cancel())
	_accept_btn.disabled = true


func start_trade(p_partner_name: String) -> void:
	partner_name = p_partner_name
	_header.text = "Trading with %s" % partner_name
	_my_locked = false
	_their_locked = false
	_lock_btn.disabled = false
	_accept_btn.disabled = true
	_clear_items(_my_items)
	_clear_items(_their_items)
	_my_gold.text = "Gold: 0"
	_their_gold.text = "Gold: 0"
	open_at(Vector2(200, 150))


func update_offer(is_partner: bool, gold: int, items: Array) -> void:
	var container := _their_items if is_partner else _my_items
	var gold_label := _their_gold if is_partner else _my_gold
	_clear_items(container)
	for item in items:
		var label := Label.new()
		label.add_theme_font_size_override("font_size", 10)
		label.text = "%s x%d" % [item.get("name", "Item"), item.get("count", 1)]
		container.add_child(label)
	gold_label.text = "Gold: %d" % gold


func on_lock(is_partner: bool) -> void:
	if is_partner:
		_their_locked = true
	else:
		_my_locked = true
		_lock_btn.disabled = true
	if _my_locked and _their_locked:
		_accept_btn.disabled = false


func on_accept(is_partner: bool) -> void:
	if is_partner:
		_header.text = "Trading with %s (accepted)" % partner_name


func on_result(code: int, message: String) -> void:
	close()


func _clear_items(container: VBoxContainer) -> void:
	for child in container.get_children():
		child.queue_free()
