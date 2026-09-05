# The 3D world view.
#
# Server coordinates are 2D (x, y); this scene maps them to Vector3(x, 0, y).
# The client predicts the local player's movement and hard-snaps whenever the
# server sends a MoveCorrect -- the server's collision map and speed budget are
# the only authority on where anyone actually is.
extends Node3D

const EntityView := preload("res://scripts/EntityView.gd")
const OrbitCamera := preload("res://scripts/OrbitCamera.gd")
const Terrain := preload("res://scripts/Terrain.gd")

# Must match world.PlayerMoveSpeed on the server. Predicting faster than the
# server allows produces constant rubber-banding.
const MOVE_SPEED := 5.0
const MOVE_SEND_HZ := 10.0

# Entity kinds, generated from schema/packets.yaml. world.EntityKind on the
# server is the same enumeration.
const KIND_PLAYER := Packets.ENTITY_KIND_PLAYER
const KIND_MOB := Packets.ENTITY_KIND_MOB
const KIND_GROUND := Packets.ENTITY_KIND_GROUND
const KIND_METIN := Packets.ENTITY_KIND_METIN

const PICK_RADIUS_PX := 70.0
# Mirrors world.PickupRange and world.PlayerAttackRange on the server. Used only
# to choose what X and Space act on; the server still validates every request.
# This one must not be smaller than the server's: X finds nothing to loot at a
# distance the server would have accepted, and the drop looks stuck.
const PICKUP_RANGE := 3.5
# Mirrors world.PlayerAttackRange. The server is still the authority -- it
# refuses an out-of-reach swing and says why -- but the client checks first so a
# hopeless attack does not cost an animation and a cooldown.
const ATTACK_RANGE := 2.5
# Prediction drifts a little from the server's copy of your position, so the
# client's own check is slightly the more generous of the two. A swing inside
# this margin is sent and let the server decide.
const ATTACK_RANGE_TOLERANCE := 0.25

var enter_packet = null

var _entities := {}           # entity_id -> EntityView
var _local: Node3D = null
var _local_id := 0
var _predicted := Vector2.ZERO
# The server does not echo an accepted move back to the mover -- that would
# double movement traffic for no gain -- so there is no live "server position"
# to compare against. What is observable is the last rejection, which is the
# thing worth watching anyway.
var _last_correction := Vector2.ZERO
var _corrections := 0
var _yaw := 0.0
var _seq := 0
var _send_accum := 0.0
var _target_id := 0
var _next_attack_time := 0.0

# Click-to-move. Metin2 is a click-to-move game; WASD stays because its debug
# value is real, and because a path is the one thing that cannot be steered
# around an obstacle the server knows about and the path did not.
#
# _astar is null when the server sent no usable grid -- an old server, or a
# grid that disagreed with EnterWorld. Everything here checks for that and the
# client falls back to keyboard movement rather than refusing to play.
# The heightmap terrain, or null when the asset is missing or disagrees with
# the map. Null is a supported state: the world falls back to a flat plane and
# everything still plays.
var _terrain: Node3D = null
var _sun: DirectionalLight3D = null
var _environment: Environment = null
var _sky_material: ProceduralSkyMaterial = null
# Starts mid-morning: the first thing a new player sees should be daylight.
var _time_of_day := 0.16
# The tile grid the ground used to be drawn with. It explained a MoveCorrect --
# you could see the tile you were refused -- and terrain takes that away, so it
# survives as a debug overlay on F1 rather than being deleted.
var _tile_overlay: MeshInstance3D = null

var _astar: AStarGrid2D = null
var _path: PackedVector2Array = PackedVector2Array()
var _path_index := 0
# Held left mouse repeats the attack, which is the other half of the Metin2
# idiom. It is set when the press lands on something attackable, not on any
# press, so holding the button while walking does not swing at nothing.
var _mouse_attacking := false
var _tile_size := 1.0

var _rig: Node3D
var _camera: Camera3D
var _inventory_label: Label
var _debug_label: Label
var _log_label: Label
var _target_label: Label
var _inventory := {}          # slot -> {name, count}
# The debug overlay starts hidden. It was on by default when the world was a
# grey plane and a few labels; over terrain and a real HUD it is chrome in front
# of the game. F1 still brings it back, tile grid and all.
var _debug_visible := false
var _log_lines: Array[String] = []

var _respawn_panel: Panel

# Progression HUD: a code-built status window, an EXP bar and a procedural
# level-up chime. Temporary, ahead of Phase 3's .tscn UI, and built the same
# way as the rest of _build_hud so it goes when that goes.
var _status_panel: Panel
var _status_labels := {}        # key -> Label
var _stat_buttons := {}         # stat type -> Button
var _exp_bar: ProgressBar
var _level_label: Label
var _status = null              # the last StatusUpdate, or null before the first
var _sp := 0
var _max_sp := 0
var _chime: AudioStreamPlayer

# The chime is synthesised: the client ships no audio assets, and an
# AudioStreamGenerator needs none. Three rising notes, a short decay each.
const CHIME_MIX_RATE := 22050.0
const CHIME_NOTES := [523.25, 659.25, 783.99]
const CHIME_NOTE_SECONDS := 0.15


func _ready() -> void:
	_local_id = enter_packet.self_id
	_predicted = Vector2(enter_packet.x, enter_packet.y)
	_last_correction = _predicted

	_tile_size = enter_packet.tile_size
	_build_terrain()
	_build_ground(enter_packet.map_w, enter_packet.map_h, enter_packet.tile_size)
	_build_town()
	_build_lighting()
	_build_navigation()

	_rig = OrbitCamera.new() as Node3D
	add_child(_rig)
	_camera = _rig.camera()
	# The camera orbits into hills without this, and the view fills with grass.
	_rig.terrain = _terrain

	_build_hud()

	_local = _make_entity(_local_id, KIND_PLAYER, "You", enter_packet.hp, enter_packet.max_hp, _predicted, 0.0, true)
	_local.set_appearance(enter_packet.vnum, enter_packet.weapon)
	if enter_packet.hp <= 0:
		_local.play_death()
		_show_respawn_ui()

	Net.entity_spawned.connect(_on_entity_spawned)
	Net.entity_despawned.connect(_on_entity_despawned)
	Net.entity_moved.connect(_on_entity_moved)
	Net.move_corrected.connect(_on_move_corrected)
	Net.entity_weapon_changed.connect(_on_entity_weapon_changed)
	Net.entity_damaged.connect(_on_entity_damaged)
	Net.entity_died.connect(_on_entity_died)
	Net.entity_invisible.connect(_on_entity_invisible)
	Net.ground_item_spawned.connect(_on_ground_item_spawned)
	Net.ground_item_removed.connect(_on_ground_item_removed)
	Net.inventory_received.connect(_on_inventory)
	Net.item_added.connect(_on_item_added)
	Net.server_error.connect(_on_server_error)
	Net.exp_gained.connect(_on_exp_gained)
	Net.level_up.connect(_on_level_up)
	Net.entity_vitals.connect(_on_entity_vitals)
	Net.status_updated.connect(_on_status_updated)


# ---------------------------------------------------------------- scene setup

# _build_ground draws the flat plane when there is no terrain, and in either
# case a tile grid lined up with the server's collision map.
#
# The grid used to be the ground. It is kept because it is what makes a
# MoveCorrect explainable -- you can see the tile you were refused -- which
# terrain otherwise takes away. It is off by default now and rides on F1 with
# the rest of the debug overlay.
func _build_ground(map_w: int, map_h: int, tile_size: float) -> void:
	var width := map_w * tile_size
	var depth := map_h * tile_size

	if _terrain == null:
		var flat := PlaneMesh.new()
		flat.size = Vector2(width, depth)
		var ground := MeshInstance3D.new()
		ground.name = "FlatGround"
		ground.mesh = flat
		# PlaneMesh is centred on the origin; the server's grid starts at (0, 0).
		ground.position = Vector3(width * 0.5, 0.0, depth * 0.5)
		var flat_mat := StandardMaterial3D.new()
		flat_mat.albedo_color = Color(0.17, 0.21, 0.16)
		flat_mat.roughness = 1.0
		ground.material_override = flat_mat
		add_child(ground)

	var plane := PlaneMesh.new()
	plane.size = Vector2(width, depth)

	var overlay := MeshInstance3D.new()
	overlay.name = "TileOverlay"
	overlay.mesh = plane
	overlay.position = Vector3(width * 0.5, 0.0, depth * 0.5)
	overlay.visible = _debug_visible
	overlay.cast_shadow = GeometryInstance3D.SHADOW_CASTING_SETTING_OFF

	# The lines are drawn just above whatever ground is beneath them, sampled
	# from the same heightmap the terrain shader displaces with, so the overlay
	# lies on the hills instead of slicing through them.
	var shader := Shader.new()
	shader.code = """
shader_type spatial;
render_mode unshaded, blend_mix, depth_draw_never, cull_disabled;
uniform float tile_size = 1.0;
uniform sampler2D height_tex : filter_linear, repeat_disable;
uniform bool has_height = false;
uniform vec2 map_extent = vec2(512.0, 512.0);
uniform vec3 line_color : source_color = vec3(0.45, 0.85, 0.55);

varying vec3 v_world;

void vertex() {
	if (has_height) {
		vec2 uv = VERTEX.xz / map_extent + 0.5;
		VERTEX.y = texture(height_tex, uv).r;
	}
	VERTEX.y += 0.02;
	v_world = (MODEL_MATRIX * vec4(VERTEX, 1.0)).xyz;
}

void fragment() {
	vec2 cell = fract(v_world.xz / tile_size);
	float line = step(cell.x, 0.03) + step(cell.y, 0.03);
	ALPHA = clamp(line, 0.0, 1.0) * 0.65;
	ALBEDO = line_color;
}
"""
	var mat := ShaderMaterial.new()
	mat.shader = shader
	mat.set_shader_parameter("tile_size", tile_size)
	mat.set_shader_parameter("map_extent", Vector2(width, depth))
	if _terrain != null:
		# One quad per tile, so the overlay can follow the ground at all.
		plane.subdivide_width = mini(map_w - 1, 511)
		plane.subdivide_depth = mini(map_h - 1, 511)
		mat.set_shader_parameter("has_height", true)
		mat.set_shader_parameter("height_tex", _terrain.height_texture())
	overlay.material_override = mat
	add_child(overlay)
	_tile_overlay = overlay


# _build_terrain loads the heightmap and, if it matches this map, builds the
# terrain and water. The server never sends height: the world is 2D there, and
# this is a render decision the client makes alone, from an asset mapgen
# generated out of the same landmarks that carve the collision grid.
#
# A missing or mismatched asset is not an error the player should suffer for.
# The world falls back to a flat plane, says so in the log, and still plays.
func _build_terrain() -> void:
	var t := Terrain.new() as Node3D
	if not t.load_for(enter_packet.map_id, enter_packet.map_w, enter_packet.map_h, enter_packet.tile_size):
		t.queue_free()
		_log("No terrain for this map: the ground is flat.")
		return
	# Named, because the headless client test finds the mesh and the water plane
	# by path. An auto-named node makes that test assert about nothing.
	t.name = "Terrain"
	add_child(t)
	t.build(Net.map_attrs)
	_terrain = t


# _ground_height is the single place the third dimension enters this client. The
# server's world is two-dimensional; this turns a server position into a place
# to stand.
func _ground_height(x: float, y: float) -> float:
	return 0.0 if _terrain == null else _terrain.height_at(x, y)


# _build_navigation turns the collision grid the server sent into a path graph.
#
# The grid arrived before EnterWorld and was reassembled onto the Net singleton,
# so it is already here by the time this scene exists. It is checked against
# EnterWorld rather than trusted: a grid for another map, or of another size,
# would produce paths that look plausible and walk into walls, and a silent
# wrong answer is worse than no click-to-move at all.
func _build_navigation() -> void:
	if not Net.has_map_grid():
		_log("No collision grid received: click-to-move is off, use WASD.")
		return
	if Net.map_id != enter_packet.map_id \
			or Net.map_width != enter_packet.map_w \
			or Net.map_height != enter_packet.map_h:
		push_warning("World: the collision grid is for map %d at %dx%d but EnterWorld says map %d at %dx%d"
			% [Net.map_id, Net.map_width, Net.map_height,
				enter_packet.map_id, enter_packet.map_w, enter_packet.map_h])
		_log("The collision grid does not match this map: click-to-move is off.")
		return

	var grid := AStarGrid2D.new()
	grid.region = Rect2i(0, 0, Net.map_width, Net.map_height)
	grid.cell_size = Vector2(_tile_size, _tile_size)
	# Waypoints should be tile centres, not corners: a path along the corners
	# hugs the walls it is meant to clear.
	grid.offset = Vector2(_tile_size * 0.5, _tile_size * 0.5)
	# The default diagonal mode will cut the corner between two solid tiles.
	# Both endpoints of that step are walkable, so the path looks legal -- but
	# movement is sent ten times a second in sub-tile increments, and an
	# intermediate position lands inside the wall. The server answers with a
	# MoveCorrect, the correction cancels the path, and the player re-paths into
	# the same corner. It reads as lag rather than as a bug.
	grid.diagonal_mode = AStarGrid2D.DIAGONAL_MODE_AT_LEAST_ONE_WALKABLE
	grid.update()

	# Indexed straight into the byte array: this runs over every tile on the map
	# once, and a helper call per tile is the difference between a hitch and a
	# stall on a 512x512 grid.
	var attrs := Net.map_attrs
	var blocked := Packets.TILE_ATTR_BLOCKED
	var i := 0
	var solid := 0
	for ty in Net.map_height:
		for tx in Net.map_width:
			if attrs[i] & blocked:
				grid.set_point_solid(Vector2i(tx, ty))
				solid += 1
			i += 1

	_astar = grid
	print("World: navigation ready, %dx%d tiles, %d blocked" % [Net.map_width, Net.map_height, solid])


# _tile_of converts a server position to its tile coordinate, the same floor the
# server's CollisionMap.TileOf does.
func _tile_of(p: Vector2) -> Vector2i:
	return Vector2i(int(floor(p.x / _tile_size)), int(floor(p.y / _tile_size)))


# _walk_to plots a path to a point and starts following it. A destination inside
# a wall is refused rather than approximated -- walking "towards" an unreachable
# click and stopping short looks like the click was ignored anyway, and this way
# the log says why.
func _walk_to(dest: Vector2) -> void:
	_clear_path()
	if _astar == null or _local == null or _local.hp <= 0:
		return
	var from := _tile_of(_predicted)
	var to := _tile_of(dest)
	if not _astar.is_in_boundsv(to) or _astar.is_point_solid(to):
		return
	if not _astar.is_in_boundsv(from):
		return
	# Standing inside a solid tile is possible for one frame after a map change
	# or a correction; AStarGrid2D refuses to path from one.
	if _astar.is_point_solid(from):
		return

	var points := _astar.get_point_path(from, to)
	if points.size() < 2:
		return
	_path = PackedVector2Array()
	# Skip the first waypoint: it is the centre of the tile already occupied, and
	# stepping to it first makes every path start with a small backwards shuffle.
	for idx in range(1, points.size()):
		_path.append(Vector2(points[idx].x, points[idx].y))
	# Finish on the point actually clicked rather than on the last tile centre.
	_path[_path.size() - 1] = dest
	_path_index = 0


func _clear_path() -> void:
	_path = PackedVector2Array()
	_path_index = 0


# _ground_point projects a screen position onto the ground and returns it in the
# server's 2D coordinates, or null when the ray points at the sky.
func _ground_point(screen_pos: Vector2):
	var origin := _camera.project_ray_origin(screen_pos)
	var dir := _camera.project_ray_normal(screen_pos)
	if _terrain != null:
		return _terrain.raycast_ground(origin, dir)
	if absf(dir.y) < 0.0001:
		return null
	var t := -origin.y / dir.y
	if t <= 0.0:
		return null
	var hit := origin + dir * t
	return Vector2(hit.x, hit.z)


# _build_town puts a settlement around the spawn safezone.
#
# It is primitives and the same procedural materials the terrain uses, for the
# reason the metin stone is primitives: the client ships no environment assets,
# and an empty clearing where the game says "you are safe here" reads as an
# unfinished map rather than as a town. Props are placed on a fixed ring by
# index, not at random -- two clients standing in the same town must see the
# same town.
#
# Nothing here is collidable. The safezone is a grid attribute the server
# enforces; these are scenery standing inside it, and a hut that blocked
# movement the server allowed would be a lie.
const TOWN_HUTS := 7
const TOWN_TORCHES := 10

func _build_town() -> void:
	var centre := Vector2(enter_packet.x, enter_packet.y)
	# The spawn point is the safezone centre, and mapgen flattens a radius of 8
	# there. Huts sit just inside the flat, torches on the rim.
	var town := Node3D.new()
	town.name = "Town"
	add_child(town)

	var wood := StandardMaterial3D.new()
	wood.albedo_color = Color(0.32, 0.22, 0.14)
	wood.roughness = 0.95
	var thatch := StandardMaterial3D.new()
	thatch.albedo_color = Color(0.45, 0.36, 0.18)
	thatch.roughness = 1.0
	var stone := StandardMaterial3D.new()
	stone.albedo_color = Color(0.38, 0.37, 0.35)
	stone.roughness = 0.9

	for i in TOWN_HUTS:
		var angle := TAU * float(i) / float(TOWN_HUTS)
		# Alternating radii, so the ring is a village rather than a fairy circle.
		var radius := 11.0 if i % 2 == 0 else 12.6
		var at := centre + Vector2(cos(angle), sin(angle)) * radius
		town.add_child(_make_hut(at, angle, wood, thatch))

	for i in TOWN_TORCHES:
		var angle := TAU * float(i) / float(TOWN_TORCHES) + 0.31
		var at := centre + Vector2(cos(angle), sin(angle)) * 15.5
		town.add_child(_make_torch(at, stone))

	# A well at the middle, offset off the exact spawn tile so a character does
	# not arrive standing inside it.
	town.add_child(_make_well(centre + Vector2(3.4, 2.2), stone))


func _make_hut(at: Vector2, facing: float, wood: Material, thatch: Material) -> Node3D:
	var hut := Node3D.new()
	hut.position = _world_pos(at)
	hut.rotation.y = -facing

	var walls := MeshInstance3D.new()
	var body := BoxMesh.new()
	body.size = Vector3(2.4, 1.9, 2.8)
	walls.mesh = body
	walls.material_override = wood
	walls.position.y = 0.95
	hut.add_child(walls)

	var roof := MeshInstance3D.new()
	var cone := CylinderMesh.new()
	cone.top_radius = 0.0
	cone.bottom_radius = 2.15
	cone.height = 1.25
	cone.radial_segments = 4
	roof.mesh = cone
	roof.material_override = thatch
	roof.position.y = 2.5
	roof.rotation.y = PI * 0.25
	hut.add_child(roof)
	return hut


func _make_torch(at: Vector2, stone: Material) -> Node3D:
	var torch := Node3D.new()
	torch.position = _world_pos(at)

	var post := MeshInstance3D.new()
	var shaft := CylinderMesh.new()
	shaft.top_radius = 0.09
	shaft.bottom_radius = 0.14
	shaft.height = 1.9
	post.mesh = shaft
	post.material_override = stone
	post.position.y = 0.95
	torch.add_child(post)

	var flame_mat := StandardMaterial3D.new()
	flame_mat.albedo_color = Color(1.0, 0.62, 0.22)
	flame_mat.emission_enabled = true
	flame_mat.emission = Color(1.0, 0.55, 0.15)
	flame_mat.emission_energy_multiplier = 3.0

	var flame := MeshInstance3D.new()
	var bulb := SphereMesh.new()
	bulb.radius = 0.22
	bulb.height = 0.5
	flame.mesh = bulb
	flame.material_override = flame_mat
	flame.position.y = 2.0
	torch.add_child(flame)

	# One small light each. They are the only thing that makes the town worth
	# standing in once the day/night cycle reaches midnight.
	var light := OmniLight3D.new()
	light.light_color = Color(1.0, 0.68, 0.35)
	light.light_energy = 2.2
	light.omni_range = 7.0
	light.position.y = 2.0
	light.shadow_enabled = false
	torch.add_child(light)
	return torch


func _make_well(at: Vector2, stone: Material) -> Node3D:
	var well := Node3D.new()
	well.position = _world_pos(at)

	var rim := MeshInstance3D.new()
	var ring := CylinderMesh.new()
	ring.top_radius = 1.05
	ring.bottom_radius = 1.15
	ring.height = 0.9
	ring.radial_segments = 10
	rim.mesh = ring
	rim.material_override = stone
	rim.position.y = 0.45
	well.add_child(rim)
	return well


func _build_lighting() -> void:
	_sun = DirectionalLight3D.new()
	_sun.rotation_degrees = Vector3(-55, -35, 0)
	_sun.light_energy = 1.1
	_sun.shadow_enabled = true
	# Terrain is one enormous mesh, so the default shadow split puts almost no
	# resolution near the player. Pulling the far distance in is what stops the
	# character's own shadow from turning into a smear.
	_sun.directional_shadow_max_distance = 90.0
	add_child(_sun)

	var env := WorldEnvironment.new()
	var e := Environment.new()
	# A sky rather than a flat colour: the camera tilts to eight degrees above
	# the horizon, so the horizon is on screen most of the time.
	var sky_mat := ProceduralSkyMaterial.new()
	sky_mat.sky_horizon_color = Color(0.62, 0.68, 0.74)
	sky_mat.ground_horizon_color = Color(0.42, 0.44, 0.42)
	var sky := Sky.new()
	sky.sky_material = sky_mat
	e.background_mode = Environment.BG_SKY
	e.sky = sky
	e.ambient_light_source = Environment.AMBIENT_SOURCE_SKY
	e.ambient_light_energy = 0.9
	e.tonemap_mode = Environment.TONE_MAPPER_FILMIC
	# Distance fog hides the far edge of a 512-unit map, which is the cheapest
	# way to stop the world ending in mid-air.
	e.fog_enabled = true
	e.fog_light_color = Color(0.62, 0.66, 0.70)
	e.fog_density = 0.0028
	e.fog_sky_affect = 0.35
	_sky_material = sky_mat
	_environment = e
	env.environment = e
	add_child(env)
	_apply_time_of_day()


# The day/night cycle is one slow rotation of the sun with the sky and fog
# following it. DAY_SECONDS is long enough that a session sees a change without
# the light strobing, and F3 skips ahead for anyone who wants to look at dusk
# without waiting eight minutes for it.
const DAY_SECONDS := 480.0

func _tick_time_of_day(delta: float) -> void:
	_time_of_day = fposmod(_time_of_day + delta / DAY_SECONDS, 1.0)
	_apply_time_of_day()


func _apply_time_of_day() -> void:
	if _sun == null:
		return
	# 0.0 is dawn, 0.25 noon, 0.5 dusk, 0.75 midnight.
	var elevation := sin(_time_of_day * TAU) * 70.0 - 8.0
	_sun.rotation_degrees = Vector3(-clampf(elevation, -12.0, 78.0), -35.0 + _time_of_day * 60.0, 0.0)

	var daylight := clampf(sin(_time_of_day * TAU) * 1.4 + 0.25, 0.0, 1.0)
	var warm := Color(1.0, 0.72, 0.48)
	var white := Color(1.0, 0.97, 0.92)
	_sun.light_color = warm.lerp(white, daylight)
	_sun.light_energy = lerpf(0.12, 1.15, daylight)

	if _environment != null:
		var night := Color(0.05, 0.07, 0.13)
		var day := Color(0.62, 0.66, 0.70)
		_environment.fog_light_color = night.lerp(day, daylight)
		_environment.ambient_light_energy = lerpf(0.18, 0.9, daylight)
	if _sky_material != null:
		_sky_material.sky_top_color = Color(0.02, 0.03, 0.08).lerp(Color(0.30, 0.47, 0.72), daylight)
		_sky_material.sky_horizon_color = Color(0.08, 0.09, 0.16).lerp(Color(0.62, 0.68, 0.74), daylight)


func _build_hud() -> void:
	var layer := CanvasLayer.new()
	add_child(layer)

	_inventory_label = Label.new()
	_inventory_label.position = Vector2(16, 16)
	layer.add_child(_inventory_label)

	_target_label = Label.new()
	_target_label.position = Vector2(16, 190)
	_target_label.modulate = Color(1.0, 0.6, 0.6)
	layer.add_child(_target_label)

	_debug_label = Label.new()
	_debug_label.position = Vector2(16, 230)
	_debug_label.modulate = Color(0.7, 0.9, 1.0)
	_debug_label.visible = _debug_visible
	layer.add_child(_debug_label)

	_log_label = Label.new()
	_log_label.position = Vector2(16, 390)
	_log_label.modulate = Color(1.0, 0.95, 0.7)
	# Anything logged during scene construction has been waiting for this.
	_log_label.text = "\n".join(_log_lines)
	layer.add_child(_log_label)

	var help := Label.new()
	help.position = Vector2(16, 520)
	help.modulate = Color(0.62, 0.62, 0.62)
	help.text = "WASD move (camera-relative)   Q/E rotate camera   right-drag look   wheel zoom\n" \
		+ "Space attack target   X loot nearest drop   Tab cycle target   click to target   C status   F1 debug"
	layer.add_child(help)

	_build_status_window(layer)
	_build_exp_bar(layer)
	_build_chime()

	_respawn_panel = Panel.new()
	_respawn_panel.visible = false
	_respawn_panel.set_anchors_preset(Control.PRESET_CENTER)
	# Center it on the screen manually if anchors aren't enough
	_respawn_panel.custom_minimum_size = Vector2(300, 150)
	_respawn_panel.position = Vector2(490, 285) # approximate center for 1280x720

	var vbox := VBoxContainer.new()
	vbox.set_anchors_preset(Control.PRESET_FULL_RECT)
	vbox.alignment = BoxContainer.ALIGNMENT_CENTER
	_respawn_panel.add_child(vbox)
	
	var lbl := Label.new()
	lbl.text = "You have died."
	lbl.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	vbox.add_child(lbl)
	
	# A focused Button treats Space as a press, and Space is attack: every HUD
	# button stays out of the focus chain.
	var btn_here := Button.new()
	btn_here.text = "Restart Here"
	btn_here.focus_mode = Control.FOCUS_NONE
	btn_here.pressed.connect(_on_respawn_here)
	vbox.add_child(btn_here)

	var btn_town := Button.new()
	btn_town.text = "Restart in Town"
	btn_town.focus_mode = Control.FOCUS_NONE
	btn_town.pressed.connect(_on_respawn_town)
	vbox.add_child(btn_town)

	layer.add_child(_respawn_panel)


func _build_status_window(layer: CanvasLayer) -> void:
	_status_panel = Panel.new()
	_status_panel.visible = false
	_status_panel.position = Vector2(960, 16)
	_status_panel.custom_minimum_size = Vector2(300, 330)
	layer.add_child(_status_panel)

	var vbox := VBoxContainer.new()
	vbox.set_anchors_preset(Control.PRESET_FULL_RECT)
	vbox.offset_left = 12
	vbox.offset_top = 8
	vbox.offset_right = -12
	vbox.offset_bottom = -8
	_status_panel.add_child(vbox)

	var title := Label.new()
	title.text = "Character"
	vbox.add_child(title)

	for key in ["level", "exp", "hp", "sp"]:
		var l := Label.new()
		vbox.add_child(l)
		_status_labels[key] = l

	var grid := GridContainer.new()
	grid.columns = 3
	vbox.add_child(grid)
	var rows := [["ST", Packets.STAT_TYPE_ST], ["HT", Packets.STAT_TYPE_HT],
		["DX", Packets.STAT_TYPE_DX], ["IQ", Packets.STAT_TYPE_IQ]]
	for row in rows:
		var stat_name := Label.new()
		stat_name.text = row[0]
		stat_name.custom_minimum_size = Vector2(60, 0)
		grid.add_child(stat_name)
		var value := Label.new()
		value.text = "-"
		value.custom_minimum_size = Vector2(60, 0)
		grid.add_child(value)
		_status_labels["stat_%d" % row[1]] = value
		var plus := Button.new()
		plus.text = "+"
		plus.disabled = true
		plus.focus_mode = Control.FOCUS_NONE
		plus.pressed.connect(_send_alloc.bind(row[1]))
		grid.add_child(plus)
		_stat_buttons[row[1]] = plus

	for key in ["points", "attack", "defense"]:
		var l := Label.new()
		vbox.add_child(l)
		_status_labels[key] = l
	_refresh_status()


func _build_exp_bar(layer: CanvasLayer) -> void:
	_level_label = Label.new()
	_level_label.position = Vector2(290, 688)
	_level_label.text = "Lv -"
	layer.add_child(_level_label)

	_exp_bar = ProgressBar.new()
	_exp_bar.position = Vector2(340, 692)
	_exp_bar.size = Vector2(600, 14)
	_exp_bar.min_value = 0
	_exp_bar.max_value = 1
	_exp_bar.value = 0
	_exp_bar.show_percentage = false
	layer.add_child(_exp_bar)


func _build_chime() -> void:
	_chime = AudioStreamPlayer.new()
	var gen := AudioStreamGenerator.new()
	gen.mix_rate = CHIME_MIX_RATE
	gen.buffer_length = 0.6
	_chime.stream = gen
	add_child(_chime)


# ---------------------------------------------------------------- input

func _process(delta: float) -> void:
	_predict_local_movement(delta)
	if _local != null:
		_rig.update(delta, _local.position)
	_handle_action_keys()
	_update_target_label()
	_update_debug()

	_tick_time_of_day(delta)

	if Input.is_action_just_pressed("toggle_debug"):
		_debug_visible = not _debug_visible
		_debug_label.visible = _debug_visible
		if _tile_overlay != null:
			_tile_overlay.visible = _debug_visible
	if Input.is_action_just_pressed("toggle_status"):
		_status_panel.visible = not _status_panel.visible


func _predict_local_movement(delta: float) -> void:
	if _local == null or _local.hp <= 0:
		return

	# Input is interpreted in the camera's yaw frame, not world axes: pressing W
	# walks away from the camera whichever way it is facing. This is the part
	# that makes the orbit camera feel right.
	var strafe := Input.get_action_strength("move_right") - Input.get_action_strength("move_left")
	var advance := Input.get_action_strength("move_forward") - Input.get_action_strength("move_back")

	var direction: Vector2 = _rig.right2d() * strafe + _rig.forward2d() * advance
	if direction.length_squared() > 0.0:
		# The keyboard always wins. A player who reaches for WASD has stopped
		# agreeing with wherever the path was going.
		_clear_path()
	else:
		direction = _path_direction(delta)

	var moving: bool = direction.length_squared() > 0.0
	if moving:
		direction = direction.normalized()
		_predicted += direction * MOVE_SPEED * delta
		_yaw = atan2(direction.y, direction.x)
		_local.position = _world_pos(_predicted)
		# The character faces where it walks; camera yaw stays independent.
		_local.rotation.y = -_yaw + PI * 0.5

	if _local != null:
		_local.set_moving(moving)

	_send_accum += delta
	if _send_accum < 1.0 / MOVE_SEND_HZ:
		return
	_send_accum = 0.0
	# Keep sending while stationary too, so the server sees the final resting
	# position and other clients stop the walk animation.
	_seq += 1
	var pkt := Packets.Move.new()
	pkt.seq = _seq
	pkt.x = _predicted.x
	pkt.y = _predicted.y
	pkt.yaw = _yaw
	pkt.moving = moving
	Net.send(pkt)


# _path_direction returns the unit direction to steer in, or a zero vector when
# the path is finished. It only ever *reports* a direction: the caller owns the
# step, and moving the predicted position here as well would spend this frame's
# travel twice and outrun the server's speed budget, which comes straight back
# as a MoveCorrect.
#
# Waypoints already within one frame's reach are skipped rather than steered to,
# so a run of short segments around a corner does not cost one frame each.
func _path_direction(delta: float) -> Vector2:
	if _path.is_empty():
		return Vector2.ZERO
	var reach := maxf(MOVE_SPEED * delta, 0.05)
	while _path_index < _path.size():
		var to_target: Vector2 = _path[_path_index] - _predicted
		if to_target.length() > reach:
			return to_target.normalized()
		_path_index += 1
	_clear_path()
	return Vector2.ZERO


func _handle_action_keys() -> void:
	if Input.is_action_pressed("attack"):
		_attack_current_target(Input.is_action_just_pressed("attack"))
	elif _mouse_attacking:
		# Holding the left button on something attackable keeps swinging at it,
		# which is how Metin2 plays. The press itself already reported whether
		# the target was in reach, so this half stays quiet.
		_attack_current_target(false)
	if Input.is_action_just_pressed("pickup"):
		_loot_nearest()
	if Input.is_action_just_pressed("target_next"):
		_cycle_target()


func _attack_current_target(just_pressed: bool) -> void:
	if _local == null or _local.hp <= 0:
		return

	# A melee swing lands on every mob in reach, so the target only decides where
	# the ring is drawn. What matters for the swing is whether anything at all is
	# close enough.
	var in_reach := _nearest_attackable(ATTACK_RANGE + ATTACK_RANGE_TOLERANCE)
	if in_reach == 0:
		# Acquisition still reaches further than a swing does, so one key can
		# both pick a target and walk you to it.
		if _entities.get(_target_id) == null:
			_set_target(_nearest_attackable(ATTACK_RANGE + 4.0))
		if just_pressed:
			_log("Too far away - get closer." if _target_id != 0 else "No target in range.")
		return

	# Move the ring onto something reachable. A target acquired earlier and since
	# walked away from used to gate the swing, so a mob standing on top of the
	# player took no damage and there was nothing on screen to explain it.
	if not _within_reach(_target_id):
		_set_target(in_reach)

	var now := Time.get_ticks_msec() * 0.001
	if now < _next_attack_time:
		return


	var pkt := Packets.Attack.new()
	pkt.target_id = _target_id
	Net.send(pkt)
	if _local != null:
		_local.play_attack()
	_next_attack_time = now + 0.85


func _loot_nearest() -> void:
	if _local == null or _local.hp <= 0:
		return

	var id := _nearest_of_kind(KIND_GROUND, PICKUP_RANGE)
	if id == 0:
		_log("Nothing to pick up nearby.")
		return
	var pkt := Packets.Pickup.new()
	pkt.ground_id = id
	Net.send(pkt)
	if _local != null:
		_local.play_pickup()


func _cycle_target() -> void:
	var mobs: Array[int] = []
	for id in _entities:
		var view = _entities[id]
		if _is_attackable_kind(view.kind) and view.visible:
			mobs.append(id)
	if mobs.is_empty():
		_target_id = 0
		return
	mobs.sort()
	var index := mobs.find(_target_id)
	_set_target(mobs[(index + 1) % mobs.size()])


# _within_reach reports whether a live entity is close enough for a swing to
# reach it. A missing entity is not reachable, which is what makes it safe to
# call with a stale or zero target id.
func _within_reach(id: int) -> bool:
	var view = _entities.get(id)
	if view == null:
		return false
	var gap := _predicted.distance_to(Vector2(view.position.x, view.position.z))
	return gap <= ATTACK_RANGE + ATTACK_RANGE_TOLERANCE


func _nearest_of_kind(wanted_kind: int, max_range: float) -> int:
	var best_id := 0
	var best := max_range
	for id in _entities:
		var view = _entities[id]
		if view.kind != wanted_kind or not view.visible:
			continue
		if _is_attackable_kind(wanted_kind) and view.hp <= 0:
			continue
		var d := _predicted.distance_to(Vector2(view.position.x, view.position.z))
		if d < best:
			best = d
			best_id = id
	return best_id


# _is_attackable_kind mirrors world.targetsInReach on the server: a swing lands
# on mobs and on metin stones, and on nothing else. Players are excluded there
# too, which is what keeps the MVP free of PvP.
func _is_attackable_kind(k: int) -> bool:
	return k == KIND_MOB or k == KIND_METIN


# _nearest_attackable is _nearest_of_kind over both attackable kinds. A stone
# that could not be picked as a target would be unhittable with the keyboard,
# because the swing is gated on having something in reach.
func _nearest_attackable(max_range: float) -> int:
	var mob := _nearest_of_kind(KIND_MOB, max_range)
	var metin := _nearest_of_kind(KIND_METIN, max_range)
	if mob == 0:
		return metin
	if metin == 0:
		return mob
	var mob_view = _entities[mob]
	var metin_view = _entities[metin]
	var mob_gap := _predicted.distance_to(Vector2(mob_view.position.x, mob_view.position.z))
	var metin_gap := _predicted.distance_to(Vector2(metin_view.position.x, metin_view.position.z))
	return mob if mob_gap <= metin_gap else metin


func _unhandled_input(event: InputEvent) -> void:
	if _rig.handle_input(event):
		return
	if not (event is InputEventMouseButton):
		return
	var mb := event as InputEventMouseButton
	if mb.button_index != MOUSE_BUTTON_LEFT:
		return
	if not mb.pressed:
		_mouse_attacking = false
		return

	# Three outcomes, in the order Metin2 resolves them: a click on something
	# attackable targets it and starts swinging, a click on a drop loots it, and
	# a click on open ground walks there.
	var picked := _pick_entity(mb.position)
	if picked != null and picked.kind == KIND_GROUND:
		var pickup := Packets.Pickup.new()
		pickup.ground_id = picked.entity_id
		Net.send(pickup)
		if _local != null:
			_local.play_pickup()
		return
	if picked != null and picked.entity_id != _local_id:
		_set_target(picked.entity_id)
		_mouse_attacking = _is_attackable_kind(picked.kind)
		if _mouse_attacking:
			_clear_path()
			_attack_current_target(true)
		return

	# Nothing under the cursor: walk there.
	_set_target(0)
	var dest = _ground_point(mb.position)
	if dest != null:
		_walk_to(dest)


func _set_target(id: int) -> void:
	var previous = _entities.get(_target_id)
	if previous != null:
		previous.set_targeted(false)
	_target_id = id
	var current = _entities.get(id)
	if current != null:
		current.set_targeted(true)


# _pick_entity projects every visible entity to the screen and returns the one
# nearest the cursor. This avoids giving every entity a collision shape purely
# so a raycast can find it.
func _pick_entity(screen_pos: Vector2) -> Node3D:
	var best: Node3D = null
	var best_distance := PICK_RADIUS_PX
	for view in _entities.values():
		if view.entity_id == _local_id or not view.visible:
			continue
		var world: Vector3 = view.position + Vector3(0, 1.0, 0)
		if _camera.is_position_behind(world):
			continue
		var d := _camera.unproject_position(world).distance_to(screen_pos)
		if d < best_distance:
			best_distance = d
			best = view
	return best


# ---------------------------------------------------------------- net events

func _on_entity_spawned(pkt) -> void:
	if pkt.id == _local_id:
		return
	var view := _make_entity(pkt.id, pkt.kind, pkt.name, pkt.hp, pkt.max_hp,
		Vector2(pkt.x, pkt.y), pkt.yaw, false)
	view.set_appearance(pkt.vnum, pkt.weapon)
	# Someone who was already invisible when they came into range: the
	# SetInvisible that started their grace period went out before this client
	# could see them, so Spawn carries the state instead.
	if pkt.invisible:
		view.set_invisible(true)
	if pkt.hp <= 0:
		view.play_death()


func _on_entity_despawned(id: int) -> void:
	if id == _target_id:
		_target_id = 0
	_remove_entity(id)


func _on_entity_moved(pkt) -> void:
	if pkt.id == _local_id:
		return
	var view = _entities.get(pkt.id)
	if view == null:
		return
	view.target_position = _world_pos(Vector2(pkt.x, pkt.y))
	view.target_yaw = -pkt.yaw + PI * 0.5
	view.set_moving(pkt.moving)


func _on_move_corrected(pkt) -> void:
	# The server rejected a move: blocked terrain, or faster than the speed
	# budget allows. Snap, do not smooth -- smoothing would hide cheating and
	# make collisions feel spongy.
	_predicted = Vector2(pkt.x, pkt.y)
	_last_correction = _predicted
	_corrections += 1
	# The path led somewhere the server would not allow. Following the rest of it
	# would walk straight back into the same refusal.
	_clear_path()
	if _local != null:
		_local.position = _world_pos(_predicted)


func _on_entity_weapon_changed(id: int, weapon: int) -> void:
	var view = _entities.get(id)
	if view != null:
		view.set_weapon(weapon)
		if id == _local_id:
			_log("Equipped a new weapon.")


func _on_entity_damaged(pkt) -> void:
	# Damage is always a hit; regeneration and the revive arrive as
	# VitalsUpdate. The attacker's swing is shown for everyone but the local
	# player, whose own swing played when the key went down.
	var attacker = _entities.get(pkt.attacker_id)
	if attacker != null and pkt.attacker_id != _local_id:
		attacker.play_attack()
	var view = _entities.get(pkt.target_id)
	if view == null:
		return
	view.set_health(pkt.target_hp, view.max_hp)
	view.play_hit()
	if pkt.target_id == _local_id:
		_refresh_status()


func _on_entity_vitals(pkt) -> void:
	var view = _entities.get(pkt.id)
	if view != null:
		view.set_health(pkt.hp, pkt.max_hp)
	if pkt.id == _local_id:
		_sp = pkt.sp
		_max_sp = pkt.max_sp
		_refresh_status()


func _on_status_updated(pkt) -> void:
	_status = pkt
	_refresh_status()


func _on_exp_gained(amount: int, _total: int) -> void:
	_log("+%d EXP" % amount)


func _on_level_up(id: int, level: int) -> void:
	var view = _entities.get(id)
	if view != null:
		view.play_level_up()
	if id == _local_id:
		_log("Level %d!" % level)
		_play_level_chime()


func _on_entity_died(id: int) -> void:
	if id == _target_id:
		_target_id = 0
	var view = _entities.get(id)
	if view == null:
		return
	
	if view.kind == KIND_PLAYER:
		# The server leaves the player dead until they request a respawn.
		view.set_health(0, view.max_hp)
		view.play_death()
		if id == _local_id:
			_refresh_status()
			_show_respawn_ui()
		return

	# The server has already freed its slab slot and a respawn will arrive with
	# a *new* entity id, so the corpse can finish its animation without ever
	# colliding with the replacement. Free this specific node, not `_entities[id]`.
	_entities.erase(id)
	view.play_death_then_free()

func _on_entity_invisible(id: int, invisible: bool) -> void:
	var view = _entities.get(id)
	if view != null:
		view.set_invisible(invisible)

func _on_ground_item_spawned(pkt) -> void:
	var label: String = "%s x%d" % [pkt.name, pkt.count] if pkt.count > 1 else pkt.name
	_make_entity(pkt.ground_id, KIND_GROUND, label, 0, 0, Vector2(pkt.x, pkt.y), 0.0, false)


func _on_ground_item_removed(ground_id: int) -> void:
	_remove_entity(ground_id)


func _on_inventory(slots: Array) -> void:
	_inventory.clear()
	for s in slots:
		_inventory[s.slot] = {"name": s.name, "count": s.count}
	_refresh_inventory()


func _on_item_added(pkt) -> void:
	_inventory[pkt.slot] = {"name": pkt.name, "count": pkt.count}
	_refresh_inventory()
	_log("Picked up %s x%d" % [pkt.name, pkt.count])


func _on_server_error(_code: int, message: String) -> void:
	_log(message)


# ---------------------------------------------------------------- helpers

func _make_entity(id: int, kind: int, entity_name: String, hp: int, max_hp: int,
		pos: Vector2, yaw: float, is_local: bool) -> Node3D:
	_remove_entity(id)

	var view := EntityView.new()
	view.terrain = _terrain
	view.entity_id = id
	view.kind = kind
	view.entity_name = entity_name
	view.hp = hp
	view.max_hp = max_hp
	view.is_local = is_local
	view.position = _world_pos(pos)
	view.target_position = view.position
	view.target_yaw = -yaw + PI * 0.5
	view.rotation.y = view.target_yaw

	add_child(view)
	_entities[id] = view
	return view


func _remove_entity(id: int) -> void:
	var view = _entities.get(id)
	if view == null:
		return
	_entities.erase(id)
	view.queue_free()


func _world_pos(p: Vector2) -> Vector3:
	return Vector3(p.x, _ground_height(p.x, p.y), p.y)


func _refresh_inventory() -> void:
	var lines: Array[String] = ["Inventory (%d)" % _inventory.size()]
	var slots := _inventory.keys()
	slots.sort()
	for slot in slots:
		var it = _inventory[slot]
		lines.append("  %2d  %s x%d" % [slot, it.name, it.count])
	_inventory_label.text = "\n".join(lines)


func _update_target_label() -> void:
	var view = _entities.get(_target_id)
	if view == null:
		_target_label.text = ""
		return
	_target_label.text = "Target: %s  %d/%d" % [view.entity_name, view.hp, view.max_hp]


func _update_debug() -> void:
	if not _debug_visible:
		return
	_debug_label.text = "\n".join([
		"position   %.2f, %.2f" % [_predicted.x, _predicted.y],
		"last snap  %.2f, %.2f" % [_last_correction.x, _last_correction.y],
		"snaps      %d" % _corrections,
		"rtt        %d ms" % Net.rtt_ms,
		"entities   %d" % _entities.size(),
		"cam yaw    %.0f deg  dist %.1f" % [rad_to_deg(_rig.yaw), _rig.distance],
		"anim       %s" % (_local.current_animation() if _local != null else "-"),
		"weapon     %d" % (_local.weapon if _local != null else 0),
		"nearest mob %s" % _nearest_mob_animation(),
	])


# Reports what the closest mob is playing. Useful on its own, and the cheapest
# way to watch a remote entity's locomotion clip switch as it closes on you.
func _nearest_mob_animation() -> String:
	var id := _nearest_of_kind(KIND_MOB, 60.0)
	var view = _entities.get(id)
	if view == null:
		return "-"
	return "%s %s" % [view.entity_name, view.current_animation()]


# _log tolerates being called before the HUD exists. The terrain and navigation
# builders run first and both report their fallbacks through here, so the one
# path that most needs to say what happened was also the one that would have
# crashed on a null label.
func _log(line: String) -> void:
	_log_lines.append(line)
	if _log_lines.size() > 6:
		_log_lines.pop_front()
	if _log_label != null:
		_log_label.text = "\n".join(_log_lines)

func _show_respawn_ui() -> void:
	if _respawn_panel != null:
		_respawn_panel.visible = true
		Input.mouse_mode = Input.MOUSE_MODE_VISIBLE

func _on_respawn_here() -> void:
	if _respawn_panel != null:
		_respawn_panel.visible = false
	var pkt := Packets.RespawnReq.new()
	pkt.type = Packets.RESPAWN_TYPE_HERE
	Net.send(pkt)

func _on_respawn_town() -> void:
	if _respawn_panel != null:
		_respawn_panel.visible = false
	var pkt := Packets.RespawnReq.new()
	pkt.type = Packets.RESPAWN_TYPE_TOWN
	Net.send(pkt)


# ---------------------------------------------------------------- progression HUD

func _send_alloc(stat: int) -> void:
	# One point per click. The server checks the point count and the cap; a
	# refusal comes back as a ServerError and lands in the log.
	var pkt := Packets.AllocStatPoint.new()
	pkt.stat = stat
	Net.send(pkt)


func _refresh_status() -> void:
	if _status_panel == null:
		return
	var hp := 0
	var max_hp := 0
	if _local != null:
		hp = _local.hp
		max_hp = _local.max_hp
	_status_labels["hp"].text = "HP  %d / %d" % [hp, max_hp]
	_status_labels["sp"].text = "SP  %d / %d" % [_sp, _max_sp]
	if _status == null:
		# Nothing received yet: dashes, never a guess.
		_status_labels["level"].text = "Level  -"
		_status_labels["exp"].text = "EXP  -"
		_status_labels["points"].text = "Points  -"
		_status_labels["attack"].text = "Attack  -"
		_status_labels["defense"].text = "Defense  -"
		return
	var s = _status
	_status_labels["level"].text = "Level  %d" % s.level
	if s.exp_next > 0:
		_status_labels["exp"].text = "EXP  %d / %d" % [s.exp, s.exp_next]
	else:
		_status_labels["exp"].text = "EXP  max level"
	_status_labels["stat_%d" % Packets.STAT_TYPE_ST].text = str(s.st)
	_status_labels["stat_%d" % Packets.STAT_TYPE_HT].text = str(s.ht)
	_status_labels["stat_%d" % Packets.STAT_TYPE_DX].text = str(s.dx)
	_status_labels["stat_%d" % Packets.STAT_TYPE_IQ].text = str(s.iq)
	_status_labels["points"].text = "Points  %d" % s.points
	_status_labels["attack"].text = "Attack  %d - %d" % [s.attack_min, s.attack_max]
	_status_labels["defense"].text = "Defense  %d" % s.defense
	for button in _stat_buttons.values():
		button.disabled = s.points <= 0
	_level_label.text = "Lv %d" % s.level
	_exp_bar.max_value = max(s.exp_next, 1)
	_exp_bar.value = s.exp if s.exp_next > 0 else _exp_bar.max_value


func _play_level_chime() -> void:
	if _chime == null:
		return
	_chime.play()
	var playback := _chime.get_stream_playback() as AudioStreamGeneratorPlayback
	if playback == null:
		return # headless, or no output device: the ring still plays
	var frames_per_note := int(CHIME_MIX_RATE * CHIME_NOTE_SECONDS)
	if not playback.can_push_buffer(frames_per_note * CHIME_NOTES.size()):
		return
	var phase := 0.0
	for note in CHIME_NOTES:
		var step: float = TAU * note / CHIME_MIX_RATE
		for i in range(frames_per_note):
			var envelope := 1.0 - float(i) / float(frames_per_note)
			var sample := sin(phase) * 0.25 * envelope
			playback.push_frame(Vector2(sample, sample))
			phase += step
