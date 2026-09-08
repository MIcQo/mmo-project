# Friends and blocked-players window.
# Populated by FriendList and BlockList packets from the server on login.
extends Control


func set_friends(names: Array) -> void:
	$Body/Box/FriendList.text = "\n".join(names) if names.size() > 0 else "(none)"


func set_blocks(names: Array) -> void:
	$Body/Box/BlockList.text = "\n".join(names) if names.size() > 0 else "(none)"


func open_community() -> void:
	open_at(LayoutSpec.ELEMENTS["community"].at)
