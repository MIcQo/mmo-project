# The chat log: element 4 on the official reference, opened with L.
#
# Channels reconciled with schema/packets.yaml and the wiki:
# Normal, Call, Group, Guild, Empire, Whisper, Notice.
#
# Chat prefixes for sending:
#   (none) -> normal chat (radial broadcast)
#   !      -> call (channel-wide, level 15+)
#   /w Name msg -> whisper to Name
#   #      -> group / party chat
#   %      -> guild chat
#   @ / /e -> empire chat
#   /pkmode <peace|guild|free|revenge> -> PK mode
#   /duel <name|accept|decline> -> duel request / response
extends GameWindow

signal command_entered(command: String, args: String)

# Wiki colours: white normal, green call, blue group, yellow guild,
# purple empire, pink whisper, orange notice.
const CHANNEL_COLOURS := {
	"Normal": Color(0.92, 0.92, 0.90),
	"Call": Color(0.45, 0.85, 0.50),
	"Group": Color(0.45, 0.65, 0.95),
	"Guild": Color(0.95, 0.88, 0.45),
	"Empire": Color(0.85, 0.55, 0.95),
	"Whisper": Color(0.95, 0.65, 0.80),
	"Notice": Color(0.95, 0.80, 0.35),
}

const MAX_LINES := 120
# Six, not eight: the window is 180 tall in the spec, and nine lines plus the
# tab row and the input line overflow it and creep over the vitals bars.
const VISIBLE_LINES := 6

@onready var _channels: HBoxContainer = $Body/Box/Channels
@onready var _lines: VBoxContainer = $Body/Box/Lines
@onready var _input: LineEdit = $Body/Box/Input

# Every line ever logged, as {channel, text}. Filtering is a redraw over this
# rather than seven separate buffers, so switching tabs shows history rather
# than only what arrives next.
var _history: Array[Dictionary] = []
var _channel := ""   # empty means "all", which is what Normal shows
var _buttons := {}


func _window_ready() -> void:
	for name in LayoutSpec.CHAT_CHANNELS:
		var tab := Button.new()
		tab.text = name
		tab.focus_mode = Control.FOCUS_NONE
		tab.custom_minimum_size = Vector2(52, 0)
		tab.pressed.connect(_select.bind(name))
		_channels.add_child(tab)
		_buttons[name] = tab

	for i in VISIBLE_LINES:
		var label := Label.new()
		label.add_theme_font_size_override("font_size", 10)
		label.mouse_filter = Control.MOUSE_FILTER_IGNORE
		_lines.add_child(label)

	_input.editable = true
	_input.placeholder_text = "Enter message..."
	_input.text_submitted.connect(_on_input_submitted)

	_select("Normal")


# Normal is the reference's default and shows everything; the rest filter.
func _select(name: String) -> void:
	_channel = "" if name == "Normal" else name
	for key in _buttons:
		_buttons[key].disabled = key == name
	_refresh()


func log_line(text: String, channel: String = "Info") -> void:
	_history.append({"channel": channel, "text": text})
	while _history.size() > MAX_LINES:
		_history.pop_front()
	_refresh()


func _refresh() -> void:
	var shown: Array[Dictionary] = []
	for entry in _history:
		if _channel == "" or entry.channel == _channel:
			shown.append(entry)
	if shown.size() > VISIBLE_LINES:
		shown = shown.slice(shown.size() - VISIBLE_LINES)

	var children := _lines.get_children()
	# Oldest at the top, bottom-aligned, so a quiet moment leaves blank rows
	# above rather than shifting everything.
	var offset := children.size() - shown.size()
	for i in children.size():
		var label := children[i] as Label
		if i < offset:
			label.text = ""
			continue
		var entry: Dictionary = shown[i - offset]
		label.text = entry.text
		label.modulate = CHANNEL_COLOURS.get(entry.channel, Color.WHITE)


# ---------------------------------------------------------------- chat input

func _on_input_submitted(text: String) -> void:
	text = text.strip_edges()
	# Focus is released whatever the line said, including an empty one. World.gd
	# stops reading the keyboard while a LineEdit holds focus -- otherwise
	# typing "was" would walk the character -- so a field that keeps focus after
	# Enter leaves the player unable to move, attack or loot.
	_input.release_focus()
	if text.is_empty():
		return
	_input.clear()

	if text.begins_with("!"):
		var msg := text.substr(1).strip_edges()
		if not msg.is_empty():
			Net.send_chat_message(Packets.CHAT_TYPE_CALL, "", msg)
	elif text.begins_with("/w ") or text.begins_with("/W "):
		var rest := text.substr(3).strip_edges()
		var space := rest.find(" ")
		if space > 0:
			var target := rest.substr(0, space)
			var msg := rest.substr(space + 1).strip_edges()
			if not msg.is_empty():
				Net.send_chat_message(Packets.CHAT_TYPE_WHISPER, target, msg)
		else:
			log_line("Usage: /w <name> <message>", "Notice")
	elif text.begins_with("#"):
		var msg := text.substr(1).strip_edges()
		if not msg.is_empty():
			Net.send_chat_message(Packets.CHAT_TYPE_GROUP, "", msg)
	elif text.begins_with("%"):
		var msg := text.substr(1).strip_edges()
		if not msg.is_empty():
			Net.send_chat_message(Packets.CHAT_TYPE_GUILD, "", msg)
	elif text.begins_with("@"):
		var msg := text.substr(1).strip_edges()
		if not msg.is_empty():
			Net.send_chat_message(Packets.CHAT_TYPE_EMPIRE, "", msg)
	elif text.begins_with("/e ") or text.begins_with("/E "):
		var msg := text.substr(3).strip_edges()
		if not msg.is_empty():
			Net.send_chat_message(Packets.CHAT_TYPE_EMPIRE, "", msg)
	elif text.begins_with("/pkmode ") or text == "/pkmode":
		var mode_str := text.substr(7).strip_edges().to_lower()
		var mode := -1
		match mode_str:
			"peace": mode = 0
			"guild": mode = 1
			"free": mode = 2
			"revenge": mode = 3
			_:
				log_line("Usage: /pkmode <peace|guild|free|revenge>", "Notice")
		if mode >= 0:
			Net.send_set_pk_mode(mode)
	elif text.begins_with("/duel ") or text == "/duel":
		var args := text.substr(5).strip_edges()
		command_entered.emit("duel", args)
	elif text == "/mount" or text.begins_with("/mount "):
		Net.send_mount_toggle()
	else:
		Net.send_chat_message(Packets.CHAT_TYPE_NORMAL, "", text)


func on_chat_received(type: int, sender_id: int, sender_name: String, message: String) -> void:
	var channel := "Normal"
	var formatted := ""
	match type:
		Packets.CHAT_TYPE_NORMAL:
			channel = "Normal"
			formatted = "%s: %s" % [sender_name, message]
		Packets.CHAT_TYPE_CALL:
			channel = "Call"
			formatted = "[Call] %s: %s" % [sender_name, message]
		Packets.CHAT_TYPE_GROUP:
			channel = "Group"
			formatted = "[Group] %s: %s" % [sender_name, message]
		Packets.CHAT_TYPE_GUILD:
			channel = "Guild"
			formatted = "[Guild] %s: %s" % [sender_name, message]
		Packets.CHAT_TYPE_EMPIRE:
			channel = "Empire"
			formatted = "[Empire] %s: %s" % [sender_name, message]
		Packets.CHAT_TYPE_WHISPER:
			channel = "Whisper"
			if sender_name.begins_with("-> "):
				formatted = "[To %s]: %s" % [sender_name.substr(3), message]
			else:
				formatted = "[From %s]: %s" % [sender_name, message]
		Packets.CHAT_TYPE_NOTICE:
			channel = "Notice"
			formatted = "[Notice] %s" % message
		_:
			formatted = "%s: %s" % [sender_name, message]
	log_line(formatted, channel)


func focus_input() -> void:
	_input.grab_focus()
