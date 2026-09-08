# Guild information and management window.
extends Control

signal guild_leave_requested()
signal guild_info_requested()


func _ready() -> void:
	$Body/Box/Leave.focus_mode = Control.FOCUS_NONE
	$Body/Box/Request.focus_mode = Control.FOCUS_NONE
	$Body/Box/Leave.pressed.connect(func(): guild_leave_requested.emit())
	$Body/Box/Request.pressed.connect(func(): guild_info_requested.emit())


func open_guild() -> void:
	open_at(LayoutSpec.ELEMENTS["guild"].at)
