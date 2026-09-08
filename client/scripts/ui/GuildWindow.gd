# Guild window: element 5 on the official reference, opened with ALT+G.
#
# Everything shown here comes from a GuildInfo packet, which the server answers
# a GuildRequestInfo with. A character in no guild gets guild_id 0 and an empty
# member list rather than a refusal, so this window has a state for "you are not
# in a guild" and never has to guess.
extends GameWindow

signal guild_leave_requested()
signal guild_info_requested()

@onready var _info: Label = $Body/Box/Info
@onready var _members: VBoxContainer = $Body/Box/MembersScroll/Members
@onready var _leave: Button = $Body/Box/Leave

var _guild_id := 0


func _window_ready() -> void:
	for btn in [$Body/Box/Leave, $Body/Box/Request]:
		btn.focus_mode = Control.FOCUS_NONE
	_leave.pressed.connect(func(): guild_leave_requested.emit())
	$Body/Box/Request.pressed.connect(func(): guild_info_requested.emit())
	_set_guildless()


func set_info(guild_id: int, guild_name: String, level: int, master_id: int, members: Array) -> void:
	_guild_id = guild_id
	for child in _members.get_children():
		child.queue_free()
	if guild_id == 0:
		_set_guildless()
		return
	_leave.disabled = false
	_info.text = "%s   (level %d)\n%d member%s" % [
		guild_name, level, members.size(), "" if members.size() == 1 else "s",
	]
	for m in members:
		var row := Label.new()
		row.add_theme_font_size_override("font_size", 9)
		# The master is marked rather than sorted to the top: the server sends
		# the roster in its own order and reordering it here would make the
		# window disagree with every other view of the same list.
		var mark := "*" if int(m.char_id) == master_id else " "
		var presence := "online" if m.is_online else "offline"
		row.text = "%s%s  %d  %s" % [mark, m.name, m.level, presence]
		if not m.is_online:
			row.modulate = Color(0.6, 0.6, 0.6)
		_members.add_child(row)


func _set_guildless() -> void:
	_info.text = "You are not in a guild."
	_leave.disabled = true


func open_guild() -> void:
	open_at(LayoutSpec.ELEMENTS["guild"].at)
	# Opening is the request. Guild membership changes while the window is shut,
	# so showing the last answer without asking for a new one is how this window
	# would quietly go stale.
	guild_info_requested.emit()
