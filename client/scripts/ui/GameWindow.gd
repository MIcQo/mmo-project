# The frame every Metin2 window wears.
#
# On the reference screenshot the chat log, the character window, the equipment
# window, the inventory and the large map all share one chrome: a title bar with
# centred text that doubles as a drag handle, a square close button at its right,
# and a bevelled body under it. Building that once is the difference between a
# UI that looks designed and one that looks assembled.
#
# Windows are a fixed size and are moved by dragging, which is how the original
# behaves -- they are not anchored to screen edges. Their default positions come
# from LayoutSpec.
#
# **Subclasses must not define `_ready`.** This class uses it to build the
# chrome; override `_window_ready()` instead. A subclass that defines `_ready`
# without calling `super()` silently gets no title bar, which the layout spec
# test catches but which is easier not to write in the first place.
class_name GameWindow
extends Control

signal closed

const TITLE_HEIGHT := 20.0
const CLOSE_SIZE := 16.0
# How much of the title bar must stay on screen. A window dragged fully outside
# the viewport cannot be dragged back, and positions are not persisted, so the
# only way to recover one would be to restart.
const MIN_VISIBLE := 40.0

@export var window_title := "Window"

var _title_bar: Panel
var _title_label: Label
var _close_button: Button
var _dragging := false
var _drag_offset := Vector2.ZERO


func _ready() -> void:
	mouse_filter = Control.MOUSE_FILTER_PASS

	_title_bar = Panel.new()
	_title_bar.name = "TitleBar"
	_title_bar.position = Vector2.ZERO
	_title_bar.size = Vector2(size.x, TITLE_HEIGHT)
	_title_bar.gui_input.connect(_on_title_input)
	add_child(_title_bar)

	_title_label = Label.new()
	_title_label.name = "Title"
	_title_label.text = window_title
	_title_label.set_anchors_preset(Control.PRESET_FULL_RECT)
	_title_label.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	_title_label.vertical_alignment = VERTICAL_ALIGNMENT_CENTER
	_title_label.mouse_filter = Control.MOUSE_FILTER_IGNORE
	_title_bar.add_child(_title_label)

	_close_button = Button.new()
	_close_button.name = "Close"
	_close_button.text = "X"
	# Space is the attack key, and a focused Button treats Space as a press.
	_close_button.focus_mode = Control.FOCUS_NONE
	_close_button.size = Vector2(CLOSE_SIZE, CLOSE_SIZE)
	_close_button.position = Vector2(size.x - CLOSE_SIZE - 2.0, 2.0)
	_close_button.pressed.connect(close)
	_title_bar.add_child(_close_button)

	# The content lives in a Body node placed by each window's own scene, so its
	# paths stay stable and the layout spec can address them.
	var body := get_node_or_null("Body") as Control
	if body != null:
		body.position = Vector2(0.0, TITLE_HEIGHT)
		body.size = Vector2(size.x, size.y - TITLE_HEIGHT)
		# The theme's panel margins are sized for standalone dialogs and eat
		# most of a 176-wide inventory. Windows get a tighter one, applied here
		# so every window gets it rather than each scene overriding it.
		body.add_theme_stylebox_override("panel", _body_style())

	_window_ready()


# _window_ready is where a subclass does its own setup. Override this rather
# than _ready.
func _window_ready() -> void:
	pass


# Dragging reads the position off the *event* rather than off the live cursor.
# The event is the authoritative position for the thing that just happened, and
# it is also what makes a drag testable: a synthesised event carries its own
# coordinates, where get_global_mouse_position() would return wherever the real
# pointer happens to be.
func _body_style() -> StyleBoxFlat:
	var style := StyleBoxFlat.new()
	style.bg_color = Color(0.05, 0.045, 0.055, 0.94)
	style.border_color = Color(0.45, 0.35, 0.17)
	style.set_border_width_all(1)
	style.content_margin_left = 4.0
	style.content_margin_right = 4.0
	style.content_margin_top = 3.0
	style.content_margin_bottom = 3.0
	return style


func _on_title_input(event: InputEvent) -> void:
	if event is InputEventMouseButton:
		var mb := event as InputEventMouseButton
		if mb.button_index != MOUSE_BUTTON_LEFT:
			return
		_dragging = mb.pressed
		if mb.pressed:
			_drag_offset = mb.global_position - global_position
			# Clicking a window raises it, the way every window manager and the
			# original client both behave.
			move_to_front()
	elif event is InputEventMouseMotion and _dragging:
		position = _clamped((event as InputEventMouseMotion).global_position - _drag_offset)


# _clamped keeps enough of the title bar on screen to grab it again.
func _clamped(wanted: Vector2) -> Vector2:
	var view := get_viewport_rect().size
	return Vector2(
		clampf(wanted.x, MIN_VISIBLE - size.x, view.x - MIN_VISIBLE),
		clampf(wanted.y, 0.0, view.y - TITLE_HEIGHT))


func open_at(where: Vector2) -> void:
	position = _clamped(where)
	visible = true
	move_to_front()


func close() -> void:
	visible = false
	_dragging = false
	# A hidden node can still hold keyboard focus, and World.gd stops reading
	# movement and action keys while a text field has it. Closing a window with
	# a focused line -- chat, the community name box -- would otherwise leave
	# the player unable to move with nothing on screen explaining why.
	var focus := get_viewport().gui_get_focus_owner() if is_inside_tree() else null
	if focus != null and is_ancestor_of(focus):
		focus.release_focus()
	closed.emit()


func toggle_at(where: Vector2) -> void:
	if visible:
		close()
	else:
		open_at(where)


func title_bar() -> Control:
	return _title_bar


func set_window_title(new_title: String) -> void:
	window_title = new_title
	if _title_label != null:
		_title_label.text = new_title
