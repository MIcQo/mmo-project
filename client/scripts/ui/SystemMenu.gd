# ESC / system menu: return to game, settings, log out.
extends GameWindow

signal resume_requested()
signal logout_requested()


func _window_ready() -> void:
	for btn in [$Body/Box/Resume, $Body/Box/Settings, $Body/Box/Logout]:
		btn.focus_mode = Control.FOCUS_NONE
	$Body/Box/Resume.pressed.connect(func():
		close()
		resume_requested.emit())
	$Body/Box/Settings.pressed.connect(func(): pass)  # future
	$Body/Box/Logout.pressed.connect(func(): logout_requested.emit())


func toggle_system_menu() -> void:
	if visible:
		close()
	else:
		open_at(LayoutSpec.ELEMENTS["system_menu"].at)
