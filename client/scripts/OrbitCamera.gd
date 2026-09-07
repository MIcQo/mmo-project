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
const ZOOM_STEP := 2.0

# How fast the view settles onto a new zoom level. A wheel notch used to move
# the camera instantly, which reads as a jump cut; easing it is most of what
# separates a debug camera from a game one.
const ZOOM_LERP := 12.0

# Metin2 frames the character from further back and higher up than a debug
# camera wants to, and it lets you go nearly overhead -- that is how a player
# reads a field of mobs before walking into it. The near limit is deliberately
# not intimate: closer than this the character fills the screen and the game
# stops being playable, so there is no reason to allow it.
const MIN_PITCH := deg_to_rad(-82.0)
const MAX_PITCH := deg_to_rad(-8.0)
const MIN_DISTANCE := 4.0
const MAX_DISTANCE := 30.0

# How high above the character's feet the camera aims. Roughly chest height on
# the 1.63 m player bodies, so the character sits in the lower middle of the
# frame with the ground ahead visible rather than centred on the horizon.
const FOCUS_HEIGHT := 1.55

var yaw := 0.0
var pitch := deg_to_rad(-32.0)
var distance := 11.0

# Where the zoom is heading. `distance` chases it, so the wheel sets a target
# rather than teleporting the camera.
var _target_distance := 11.0

# The terrain, when there is any. Set by World after it builds. Without it the
# camera has no idea a hill is there and simply orbits into it.
var terrain: Node3D = null

# How far above the ground the camera refuses to go. Sitting exactly on the
# terrain puts the near plane inside it and the view fills with grass.
const GROUND_CLEARANCE := 0.8

var _camera: Camera3D
var _dragging := false


func _ready() -> void:
	_camera = Camera3D.new()
	_camera.current = true
	_camera.far = 400.0
	add_child(_camera)


func camera() -> Camera3D:
	return _camera


func _zoom_by(amount: float) -> void:
	_target_distance = clampf(_target_distance + amount, MIN_DISTANCE, MAX_DISTANCE)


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
				_zoom_by(-ZOOM_STEP)
				return true
			MOUSE_BUTTON_WHEEL_DOWN:
				_zoom_by(ZOOM_STEP)
				return true
	elif event is InputEventMouseMotion and _dragging:
		var mm := event as InputEventMouseMotion
		yaw -= mm.relative.x * MOUSE_SENSITIVITY
		pitch = clampf(pitch - mm.relative.y * MOUSE_SENSITIVITY, MIN_PITCH, MAX_PITCH)
		return true
	elif event is InputEventPanGesture:
		var pan := event as InputEventPanGesture
		# Trackpad two-finger scroll
		_zoom_by(pan.delta.y * ZOOM_STEP * 0.5)
		return true
	elif event is InputEventMagnifyGesture:
		var mag := event as InputEventMagnifyGesture
		# Trackpad pinch-to-zoom. Pinch is continuous, so it drives the camera
		# directly -- easing a gesture that is already smooth just adds lag.
		_target_distance = clampf(_target_distance / mag.factor, MIN_DISTANCE, MAX_DISTANCE)
		distance = _target_distance
		return true
	return false


# update orbits by keyboard and repositions around focus. Called every frame
# with the character's world position.
func update(delta: float, focus_position: Vector3) -> void:
	var turn := Input.get_action_strength("camera_left") - Input.get_action_strength("camera_right")
	if turn != 0.0:
		yaw += turn * ROTATE_SPEED * delta

	distance = lerpf(distance, _target_distance, clampf(ZOOM_LERP * delta, 0.0, 1.0))

	var focus := focus_position + Vector3(0.0, FOCUS_HEIGHT, 0.0)
	# Spherical offset from the focus. Pitch is negative (looking down), so the
	# vertical component is negated to place the camera above the character.
	var horizontal := cos(pitch)
	var offset := Vector3(sin(yaw) * horizontal, -sin(pitch), cos(yaw) * horizontal)

	var wanted := focus + offset * distance
	_camera.position = _unblocked(focus, wanted)
	_camera.look_at(focus, Vector3.UP)


# _unblocked pulls the camera in until it is clear of the terrain, and then
# lifts it clear of the ground beneath wherever it ended up.
#
# Sampling along the ray rather than raycasting: the heights are already on the
# CPU, and a physics shape for a 512x512 field would exist only to answer this
# one question. Sixteen samples is well inside a tile at these distances.
func _unblocked(focus: Vector3, wanted: Vector3) -> Vector3:
	if terrain == null:
		return wanted

	var out := wanted
	const SAMPLES := 16
	for i in range(SAMPLES, 0, -1):
		var t := float(i) / float(SAMPLES)
		var p: Vector3 = focus.lerp(wanted, t)
		if p.y >= terrain.height_at(p.x, p.z) + GROUND_CLEARANCE:
			out = p
			break
		# Every sample was underground, including the one nearest the focus:
		# stand the camera just above the character instead of inside the hill.
		if i == 1:
			out = focus

	var floor_y: float = terrain.height_at(out.x, out.z) + GROUND_CLEARANCE
	out.y = maxf(out.y, floor_y)
	return out


# forward2d and right2d express the camera's horizontal basis in the server's
# 2D coordinate space (server x -> world X, server y -> world Z), which is what
# WASD input is projected onto.
func forward2d() -> Vector2:
	return Vector2(-sin(yaw), -cos(yaw))


func right2d() -> Vector2:
	return Vector2(cos(yaw), -sin(yaw))
