# The chat log: element 4 on the official reference, opened with L.
#
# The reference's window is a title bar, a row of channel filter tabs -- Normal,
# Group, Guild, Call, Info, Server, Throw -- a colour-coded message area and an
# input line. All seven tabs are here because the tab row is what the window
# looks like, and because they are exactly where Phase 7's chat lands.
#
# Only Info and Server carry traffic in this game: Info is everything the client
# says about itself ("Picked up X", "There is no way through there") and Server
# is what the server refuses. The other five filter to nothing, which is honest
# -- selecting Guild in a game with no guilds should show an empty log, not
# somebody else's messages.
#
# The input line is disabled for the same reason: there is no c2s chat packet to
# send, and a text box that swallows what you type would be worse than one that
# says why it cannot.
extends GameWindow

# Wiki colours: white normal, blue group, yellow guild and server, green call,
# red info.
const CHANNEL_COLOURS := {
	"Normal": Color(0.92, 0.92, 0.90),
	"Group": Color(0.45, 0.65, 0.95),
	"Guild": Color(0.95, 0.88, 0.45),
	"Call": Color(0.45, 0.85, 0.50),
	"Info": Color(1.00, 0.95, 0.78),
	"Server": Color(0.95, 0.80, 0.35),
	"Throw": Color(0.80, 0.80, 0.85),
}

const MAX_LINES := 120
# Six, not eight: the window is 180 tall in the spec, and nine lines plus the
# tab row and the input line overflow it and creep over the vitals bars.
const VISIBLE_LINES := 6

@onready var _channels: HBoxContainer = $Body/Box/Channels
@onready var _lines: VBoxContainer = $Body/Box/Lines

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
