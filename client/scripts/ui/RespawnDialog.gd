# Shown when the local player dies. The server leaves a character dead until it
# asks to come back, so this is the only way out.
extends PanelContainer

signal respawn_requested(type: int)


func _ready() -> void:
	# focus_mode is set in the scene as well; asserting it here too because the
	# consequence of losing it is silent and strange -- Space is attack, and a
	# focused button would take every swing as a click on itself.
	for button in [$Box/Here, $Box/Town]:
		button.focus_mode = Control.FOCUS_NONE
	$Box/Here.pressed.connect(func():
		visible = false
		respawn_requested.emit(Packets.RESPAWN_TYPE_HERE))
	$Box/Town.pressed.connect(func():
		visible = false
		respawn_requested.emit(Packets.RESPAWN_TYPE_TOWN))
