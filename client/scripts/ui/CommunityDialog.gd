# Community: element 37 on the official reference, opened with ALT+M.
#
# Two lists -- friends (100 max) and blocked players (50 max) -- both held by
# the server and pushed as FriendList and BlockList on login and after every
# change. This window never edits its own copy: it asks, and redraws when the
# server answers. That is what keeps it honest about a name the server refused,
# a cap that was already reached, or a change made from another session.
extends GameWindow

signal friend_add_requested(name: String)
signal friend_remove_requested(name: String)
signal block_add_requested(name: String)
signal block_remove_requested(name: String)

# The server's caps, shown so a refusal is predictable rather than mysterious.
const MAX_FRIENDS := 100
const MAX_BLOCKS := 50

@onready var _friends: VBoxContainer = $Body/Box/FriendScroll/FriendList
@onready var _blocks: VBoxContainer = $Body/Box/BlockScroll/BlockList
@onready var _friends_header: Label = $Body/Box/FriendsHeader
@onready var _blocks_header: Label = $Body/Box/BlockedHeader
@onready var _entry: LineEdit = $Body/Box/Entry


func _window_ready() -> void:
	for btn in [$Body/Box/Buttons/AddFriend, $Body/Box/Buttons/Block]:
		btn.focus_mode = Control.FOCUS_NONE
	$Body/Box/Buttons/AddFriend.pressed.connect(func(): _submit(friend_add_requested))
	$Body/Box/Buttons/Block.pressed.connect(func(): _submit(block_add_requested))
	_entry.text_submitted.connect(func(_t: String): _submit(friend_add_requested))
	set_friends([])
	set_blocks([])


func _submit(sig: Signal) -> void:
	var name := _entry.text.strip_edges()
	# Released unconditionally, for the same reason as the chat line: World.gd
	# stops reading the keyboard while a LineEdit has focus, so a field that
	# holds it after Enter leaves the player frozen.
	_entry.release_focus()
	if name.is_empty():
		return
	sig.emit(name)
	_entry.text = ""


# Friends arrive as FriendEntry: a name and whether they are logged in. Blocks
# arrive as BlockEntry, which is a name alone -- there is nothing to be present
# about when you have chosen not to hear from someone.
func set_friends(entries: Array) -> void:
	_friends_header.text = "Friends  %d/%d" % [entries.size(), MAX_FRIENDS]
	_fill(_friends, entries, friend_remove_requested, true)


func set_blocks(entries: Array) -> void:
	_blocks_header.text = "Blocked  %d/%d" % [entries.size(), MAX_BLOCKS]
	_fill(_blocks, entries, block_remove_requested, false)


# _fill rebuilds a list from scratch rather than diffing it. These lists are at
# most a hundred short rows and are redrawn only when the server sends a new
# one, so the simple version is the right one.
func _fill(holder: VBoxContainer, entries: Array, remove: Signal, with_presence: bool) -> void:
	for child in holder.get_children():
		child.queue_free()
	if entries.is_empty():
		var empty := Label.new()
		empty.add_theme_font_size_override("font_size", 9)
		empty.modulate = Color(0.6, 0.6, 0.6)
		empty.text = "(none)"
		holder.add_child(empty)
		return
	for e in entries:
		var who := _name_of(e)
		var online: bool = with_presence and "online" in e and e.online
		var row := HBoxContainer.new()
		var label := Label.new()
		label.text = who
		label.add_theme_font_size_override("font_size", 9)
		label.size_flags_horizontal = Control.SIZE_EXPAND_FILL
		# Offline friends dim rather than disappear -- the list is who you know,
		# not who is on right now.
		if with_presence and not online:
			label.modulate = Color(0.6, 0.6, 0.6)
		row.add_child(label)
		if with_presence:
			var dot := Label.new()
			dot.text = "on" if online else "off"
			dot.add_theme_font_size_override("font_size", 8)
			dot.modulate = Color(0.5, 0.9, 0.5) if online else Color(0.5, 0.5, 0.5)
			row.add_child(dot)
		var drop := Button.new()
		drop.text = "x"
		# Space is attack; a focused Button would spend it on this instead.
		drop.focus_mode = Control.FOCUS_NONE
		drop.custom_minimum_size = Vector2(16, 0)
		drop.pressed.connect(func(): remove.emit(who))
		row.add_child(drop)
		holder.add_child(row)


# The list entries are generated packet objects, but a plain array of strings
# is what a test or a future caller most naturally passes. Accept both.
func _name_of(entry) -> String:
	if entry is String:
		return entry
	if "name" in entry:
		return str(entry.name)
	return str(entry)


func open_community() -> void:
	open_at(LayoutSpec.ELEMENTS["community"].at)
