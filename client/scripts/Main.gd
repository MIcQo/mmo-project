# Root of the client. Owns the screen flow: Login -> CharSelect -> World.
#
# Each screen builds its own UI in code rather than living in a .tscn, so the
# whole client is readable as source and there are no scene files to drift.
extends Node

const LoginScreen := preload("res://scripts/Login.gd")
const CharSelectScreen := preload("res://scripts/CharSelect.gd")
const WorldScreen := preload("res://scripts/World.gd")

var _current: Node = null

# Screenshot support. F2 saves the viewport into the user data directory;
# setting MMO_SCREENSHOT=<path> plus MMO_SCREENSHOT_DELAY=<seconds> captures
# once unattended and quits, which is how the client gets verified without a
# human watching it.
var _shot_path := ""
var _shot_delay := 8.0
var _elapsed := 0.0
var _shot_taken := false


func _ready() -> void:
	Net.disconnected.connect(_on_disconnected)
	# EnterWorld is handled here rather than on the character-select screen,
	# because it arrives more than once: a warp to another map ends with a fresh
	# one, and by then the screen that used to listen has been freed. Every
	# EnterWorld builds a world; the first is a login, the rest are arrivals.
	Net.entered_world.connect(show_world)
	# The headless smoke test rides along with the real screen flow rather than
	# constructing World itself, so what it checks is the path a player takes.
	if OS.get_environment("MMO_SMOKE_TEST") == "1":
		add_child(load("res://tools/smoke_test.gd").new())
	# An unattended screenshot is worth more with the windows open: they are the
	# half of the HUD a player toggles, and a capture of the resting state says
	# nothing about them.
	if OS.get_environment("MMO_SCREENSHOT_WINDOWS") != "":
		Net.entered_world.connect(func(_p): call_deferred("_open_windows_for_shot"))
	_shot_path = OS.get_environment("MMO_SCREENSHOT")
	var delay := OS.get_environment("MMO_SCREENSHOT_DELAY")
	if delay != "":
		_shot_delay = float(delay)
	show_login()


func _process(delta: float) -> void:
	if Input.is_key_pressed(KEY_F2) and not _shot_taken:
		_shot_taken = true
		_capture("user://screenshot.png", false)
		return
	if _shot_path == "" or _shot_taken:
		return
	_elapsed += delta
	if _elapsed >= _shot_delay:
		_shot_taken = true
		_capture(_shot_path, true)


func _capture(path: String, quit_after: bool) -> void:
	# The viewport texture is only valid after a frame has actually been drawn.
	await RenderingServer.frame_post_draw
	var image := get_viewport().get_texture().get_image()
	var err := image.save_png(path)
	if err != OK:
		push_error("screenshot failed: %d" % err)
	else:
		print("screenshot saved to ", path)
	if quit_after:
		get_tree().quit()


func show_login() -> void:
	_swap(LoginScreen.new())


func show_char_select() -> void:
	_swap(CharSelectScreen.new())


# show_world replaces whatever is on screen with a world for the map in the
# packet. Called on login and again on every warp -- the old world is freed by
# _swap, which is what drops the previous map's entities, terrain and navigation
# grid rather than leaving them behind on the new map.
func show_world(enter_packet) -> void:
	var world := WorldScreen.new()
	world.enter_packet = enter_packet
	_swap(world)


func _swap(screen: Node) -> void:
	if _current != null:
		_current.queue_free()
	_current = screen
	add_child(screen)


func _on_disconnected() -> void:
	# Any drop returns to the login screen rather than leaving a dead world on
	# screen with entities frozen mid-step.
	if _current is WorldScreen or _current is CharSelectScreen:
		show_login()


func _open_windows_for_shot() -> void:
	if _current == null or not (_current is WorldScreen):
		return
	var hud = _current.get("_hud")
	if hud == null:
		return
	hud.toggle_character_window()
	hud.toggle_inventory()
	hud.toggle_equipment()
	if OS.get_environment("MMO_SCREENSHOT_WINDOWS") == "map":
		hud.toggle_big_map()
