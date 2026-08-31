# Metin2-style orbit camera: it circles the character at a fixed distance
# rather than sitting at a fixed offset behind it.
#
# Camera yaw and character facing are deliberately independent -- you can look
# at your character's side while walking forward, which is what makes an orbit
# camera feel like Metin2 rather than a rotating spectator. The character's
# movement input is interpreted in *this* camera's yaw frame; see World.gd.
extends Node3D

const ROTATE_SPEED := 2.4          # radians/second for Q and E
const MOUSE_SENSITIVITY := 0.006
const ZOOM_STEP := 1.5

const MIN_PITCH := deg_to_rad(-78.0)
const MAX_PITCH := deg_to_rad(-6.0)
const MIN_DISTANCE := 2.5
const MAX_DISTANCE := 26.0

# How high above the character's feet the camera aims.
const FOCUS_HEIGHT := 1.2

var yaw := 0.0
var pitch := deg_to_rad(-26.0)
var distance := 7.0

var _camera: Camera3D
var _dragging := false


func _ready() -> void:
	_camera = Camera3D.new()
	_camera.current = true
	_camera.far = 400.0
	add_child(_camera)


func camera() -> Camera3D:
	return _camera


func handle_input(event: InputEvent) -> bool:
	# Right-drag orbits; left click stays free for targeting.
	if event is InputEventMouseButton:
		var mb := event as InputEventMouseButton
		match mb.button_index:
			MOUSE_BUTTON_RIGHT:
				_dragging = mb.pressed
				Input.mouse_mode = Input.MOUSE_MODE_CAPTURED if mb.pressed else Input.MOUSE_MODE_VISIBLE
				return true
			MOUSE_BUTTON_WHEEL_UP:
				distance = clampf(distance - ZOOM_STEP, MIN_DISTANCE, MAX_DISTANCE)
				return true
			MOUSE_BUTTON_WHEEL_DOWN:
				distance = clampf(distance + ZOOM_STEP, MIN_DISTANCE, MAX_DISTANCE)
				return true
	elif event is InputEventMouseMotion and _dragging:
		var mm := event as InputEventMouseMotion
		yaw -= mm.relative.x * MOUSE_SENSITIVITY
		pitch = clampf(pitch - mm.relative.y * MOUSE_SENSITIVITY, MIN_PITCH, MAX_PITCH)
		return true
	elif event is InputEventPanGesture:
		var pan := event as InputEventPanGesture
		# Trackpad two-finger scroll
		distance = clampf(distance + pan.delta.y * ZOOM_STEP * 0.5, MIN_DISTANCE, MAX_DISTANCE)
		return true
	elif event is InputEventMagnifyGesture:
		var mag := event as InputEventMagnifyGesture
		# Trackpad pinch-to-zoom
		distance = clampf(distance / mag.factor, MIN_DISTANCE, MAX_DISTANCE)
		return true
	return false


# update orbits by keyboard and repositions around focus. Called every frame
# with the character's world position.
func update(delta: float, focus_position: Vector3) -> void:
	var turn := Input.get_action_strength("camera_left") - Input.get_action_strength("camera_right")
	if turn != 0.0:
		yaw += turn * ROTATE_SPEED * delta

	var focus := focus_position + Vector3(0.0, FOCUS_HEIGHT, 0.0)
	# Spherical offset from the focus. Pitch is negative (looking down), so the
	# vertical component is negated to place the camera above the character.
	var horizontal := cos(pitch)
	var offset := Vector3(sin(yaw) * horizontal, -sin(pitch), cos(yaw) * horizontal)

	_camera.position = focus + offset * distance
	_camera.look_at(focus, Vector3.UP)


# forward2d and right2d express the camera's horizontal basis in the server's
# 2D coordinate space (server x -> world X, server y -> world Z), which is what
# WASD input is projected onto.
func forward2d() -> Vector2:
	return Vector2(-sin(yaw), -cos(yaw))


func right2d() -> Vector2:
	return Vector2(cos(yaw), -sin(yaw))
