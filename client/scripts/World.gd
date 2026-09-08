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
const HudScene := preload("res://scenes/ui/HUD.tscn")
const Sfx := preload("res://scripts/Sfx.gd")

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
const KIND_NPC := Packets.ENTITY_KIND_NPC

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
var _duel_partner_id := 0
var _pending_duel_requester_id := 0

# Click-to-move, the way the reference client does it: a single destination,
# walked at in a straight line. WASD stays because its debug value is real.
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

# Where the character is walking to, or null when it is not.
var _move_target = null
# True while the left button is held on open ground. The destination is re-read
# from under the cursor every frame until release, which is what makes the
# character follow the mouse.
var _mouse_steering := false
# Whether the collision grid is usable. Without it a click cannot be checked
# against a wall before it is taken, so click-to-move is refused entirely.
var _grid_ready := false
# Held left mouse repeats the attack, which is the other half of the Metin2
# idiom. It is set when the press lands on something attackable, not on any
# press, so holding the button while walking does not swing at nothing.
var _mouse_attacking := false
var _tile_size := 1.0

var _rig: Node3D
var _camera: Camera3D
# The HUD scene. World owns the game and the HUD owns the chrome; everything
# that crosses between them is a method call or a signal, so neither reaches
# into the other's tree.
var _hud: CanvasLayer = null
var _sfx: Node = null
var _inventory := {}          # slot -> item dict
var _equipment := {}          # slot -> item dict
# The safebox. Its slots are numbered from 0 like the inventory's, so keeping
# them in the same dictionary would have storage slot 3 silently evict bag slot
# 3. They are separate windows on the wire and separate dictionaries here.
var _storage := {}            # slot -> item dict

# db.TotalInventorySlots (4 pages of 45) and world.StorageSlots (one page).
# Used only to bound a search for a free destination slot; the server checks
# the real bounds and refuses anything past them.
const INVENTORY_SLOTS := 180
const STORAGE_SLOTS := 45
var _gold: int = 0
# The debug overlay starts hidden. It was on by default when the world was a
# grey plane and a few labels; over terrain and a real HUD it is chrome in front
# of the game. F1 still brings it back, tile grid and all.
var _debug_visible := false
var _log_lines: Array[String] = []

# The last StatusUpdate, or null before the first has arrived. The HUD shows
# dashes until then; it never guesses a number the server has not sent.
var _status = null
var _sp := 0
var _max_sp := 0
var _job := 0
var _skill_points := 0
var _skills: Array = []
var _stamina: float = 1000.0
var _max_stamina: float = 1000.0

# How often the minimap redraws. It crops and stamps an Image, which is cheap
# but not free, and a minimap that updates at 12 Hz is indistinguishable from
# one that updates at 60.
const MINIMAP_HZ := 12.0
var _minimap_accum := 0.0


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
	_local.empire = enter_packet.empire
	_local.alignment = enter_packet.alignment
	_local.pk_mode = enter_packet.pk_mode
	_local.pvp_flag = false
	if "is_mounted" in enter_packet:
		_local.set_mounted(enter_packet.is_mounted, enter_packet.horse_level)
	_local._refresh_label()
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
	Net.item_removed.connect(_on_item_removed)
	Net.gold_updated.connect(_on_gold_updated)
	Net.npc_dialog.connect(_on_npc_dialog)
	Net.refine_result.connect(_on_refine_result)
	Net.server_error.connect(_on_server_error)
	Net.exp_gained.connect(_on_exp_gained)
	Net.level_up.connect(_on_level_up)
	Net.entity_vitals.connect(_on_entity_vitals)
	Net.status_updated.connect(_on_status_updated)
	Net.skill_list_received.connect(_on_skill_list)
	Net.skill_updated.connect(_on_skill_updated)
	Net.skill_effect_received.connect(_on_skill_effect)
	Net.cooldown_set.connect(_on_cooldown_set)
	Net.channel_changed.connect(_on_channel_changed)
	Net.dungeon_entered.connect(_on_dungeon_entered)
	Net.chat_received.connect(_on_chat_received)
	Net.party_invite_received.connect(_on_party_invite_received)
	Net.party_updated.connect(_on_party_updated)
	Net.trade_request_received.connect(_on_trade_request_received)
	Net.trade_started.connect(_on_trade_started)
	Net.trade_updated.connect(_on_trade_updated)
	Net.trade_lock_notified.connect(_on_trade_lock_notified)
	Net.trade_accept_notified.connect(_on_trade_accept_notified)
	Net.trade_result_received.connect(_on_trade_result)
	Net.guild_create_result_received.connect(_on_guild_create_result)
	Net.guild_invite_received.connect(_on_guild_invite_received)
	Net.guild_info_received.connect(_on_guild_info_received)
	Net.open_private_shop_result.connect(_on_open_private_shop_result)
	Net.private_shop_dialog.connect(_on_private_shop_dialog)
	Net.pk_mode_changed.connect(_on_pk_mode_changed)
	Net.duel_request_received.connect(_on_duel_request_received)
	Net.duel_started.connect(_on_duel_started)
	Net.duel_ended.connect(_on_duel_ended)
	Net.pvp_flag_updated.connect(_on_pvp_flag_updated)
	Net.quest_list_received.connect(_on_quest_list_received)
	Net.quest_updated.connect(_on_quest_updated)
	Net.quest_dialog_received.connect(_on_quest_dialog_received)
	Net.mount_updated.connect(_on_mount_updated)
	Net.friend_list_received.connect(_on_friend_list_received)
	Net.block_list_received.connect(_on_block_list_received)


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


# _build_navigation checks the collision grid is the one for this map.
#
# There is no path graph to build. The reference client does not pathfind: a
# click walks the character in a straight line at the destination, and an
# obstacle in the way stops them rather than being routed around. A 2025
# client-side fix on metin2.dev describes the unfixed behaviour as "the
# character would keep walking into a wall or object if the destination point
# was blocked" -- a client that pathfound would route around such a point and
# could never push into it.
#
# What the grid is still for is refusing a click *onto* a wall, which is what
# that fix added. That is one lookup, not a graph.
#
# It is checked against EnterWorld rather than trusted: a grid for another map,
# or of another size, would refuse open ground and accept walls.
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

	_grid_ready = true


# _tile_of converts a server position to its tile coordinate, the same floor the
# server's CollisionMap.TileOf does.
func _tile_of(p: Vector2) -> Vector2i:
	return Vector2i(int(floor(p.x / _tile_size)), int(floor(p.y / _tile_size)))


# _set_move_target points the character at somewhere to walk.
#
# One point, walked at in a straight line. A destination inside a wall is
# refused rather than approximated: walking at it would push into the obstacle
# forever, which is the exact behaviour the reference client had to fix.
func _set_move_target(dest: Vector2) -> void:
	if not _grid_ready or _local == null or _local.hp <= 0:
		return
	var tile := _tile_of(dest)
	if Net.tile_blocked(tile.x, tile.y):
		# Said out loud. A click that silently does nothing is
		# indistinguishable from a broken one -- the same reasoning as X
		# reporting "Nothing to pick up nearby."
		_move_target = null
		_log("There is no way through there.")
		return
	_move_target = dest


func _clear_move_target() -> void:
	_move_target = null
	_mouse_steering = false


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
	# The town belongs to the *map*, not to whoever is looking at it. It used to
	# be centred on enter_packet.x/y -- the player's own position -- which built
	# a fresh village wherever anyone happened to log in, and put a different
	# town on every client's screen. A map is the same place for everybody.
	#
	# The centre comes from the safezone in the collision grid: static content
	# the server generated, that every client receives identically, and that
	# mapgen already flattens the terrain under. No town where there is no
	# safezone.
	var centre_or_null = _safezone_centre()
	if centre_or_null == null:
		return
	var centre: Vector2 = centre_or_null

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


# _safezone_centre averages the tiles the server marked safe, in world units, or
# returns null when the grid has none (or has not arrived). That is the town's
# anchor: content, identical on every client, and unrelated to where anyone
# entered the world.
func _safezone_centre():
	if not Net.has_map_grid():
		return null
	var attrs := Net.map_attrs
	var safe := Packets.TILE_ATTR_SAFEZONE
	var sum_x := 0.0
	var sum_y := 0.0
	var count := 0
	var i := 0
	for ty in Net.map_height:
		for tx in Net.map_width:
			if attrs[i] & safe:
				sum_x += float(tx)
				sum_y += float(ty)
				count += 1
			i += 1
	if count == 0:
		return null
	# Tile centres, matching how the pathfinder and the terrain read the grid.
	return Vector2((sum_x / count + 0.5) * _tile_size, (sum_y / count + 0.5) * _tile_size)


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


# ---------------------------------------------------------------- input

func _process(delta: float) -> void:
	_predict_local_movement(delta)
	if _local != null:
		_rig.update(delta, _local.position)
	_handle_action_keys()
	_update_target_label()
	_update_debug()

	_tick_time_of_day(delta)
	_tick_minimap(delta)
	if _hud != null:
		_hud.damage_numbers().tick(delta, _camera)

	# Every window hotkey is a bare letter, so none of them may fire while a
	# text field has the keyboard. Only the polled keys need this guard: ESC,
	# ALT+G and ALT+M go through _unhandled_input, which a focused LineEdit
	# already shields by consuming the event first.
	if _typing():
		return

	if Input.is_action_just_pressed("toggle_debug"):
		_debug_visible = not _debug_visible
		if _hud != null:
			_hud.set_debug_visible(_debug_visible)
		if _tile_overlay != null:
			_tile_overlay.visible = _debug_visible
	# Hotkeys follow the reference: C character, I inventory, M map, L chat.
	if _hud != null:
		# C, V, B and N are the original's bindings: each opens the character
		# window straight onto one of its tabs.
		if Input.is_action_just_pressed("toggle_status"):
			_hud.open_character_tab("Status")
		if Input.is_action_just_pressed("toggle_skills"):
			_hud.open_character_tab("Abilities")
		if Input.is_action_just_pressed("toggle_emotions"):
			_hud.open_character_tab("Emotions")
		if Input.is_action_just_pressed("toggle_quests"):
			_hud.toggle_quest_window()
		if Input.is_action_just_pressed("toggle_inventory"):
			_hud.toggle_inventory()
		if Input.is_action_just_pressed("toggle_equipment"):
			_hud.toggle_equipment()
		if Input.is_action_just_pressed("toggle_map"):
			_hud.toggle_big_map()
		if Input.is_action_just_pressed("toggle_chat"):
			_hud.toggle_chat()
		if Input.is_action_just_pressed("toggle_help"):
			_hud.toggle_help()


func _effective_move_speed() -> float:
	var base := MOVE_SPEED
	if _status != null and _status.moving_speed > 0:
		base = MOVE_SPEED * (float(_status.moving_speed) / 100.0)
	if _stamina <= 0.0:
		base *= 0.6
	if _local != null and _local.is_mounted:
		if _local.horse_level >= 11:
			return base * 1.50
		return base * 1.35
	return base


# _typing reports whether a text field owns the keyboard.
#
# Every game key is a plain letter -- WASD walks, X loots, I opens the bag --
# so without this, typing a friend's name into the community window walks the
# character across the map and opens four windows on the way. `Input.is_action`
# reads the raw device and knows nothing about focus, which is why the check has
# to be here rather than in the input map.
#
# It gates movement, action keys and hotkeys alike. Chat has had the same hole
# since its input line was enabled.
func _typing() -> bool:
	var focus := get_viewport().gui_get_focus_owner()
	return focus is LineEdit or focus is TextEdit


func _predict_local_movement(delta: float) -> void:
	if _local == null or _local.hp <= 0:
		return
	# Input is interpreted in the camera's yaw frame, not world axes: pressing W
	# walks away from the camera whichever way it is facing. This is the part
	# that makes the orbit camera feel right.
	#
	# While a text field has focus the keyboard reads as neutral, which drops
	# through to the else branch below: a click-to-walk already in flight keeps
	# running, so opening a chat line does not stop the character mid-stride.
	var strafe := 0.0
	var advance := 0.0
	if not _typing():
		strafe = Input.get_action_strength("move_right") - Input.get_action_strength("move_left")
		advance = Input.get_action_strength("move_forward") - Input.get_action_strength("move_back")

	var direction: Vector2 = _rig.right2d() * strafe + _rig.forward2d() * advance
	if direction.length_squared() > 0.0:
		# The keyboard always wins. A player who reaches for WASD has stopped
		# agreeing with wherever the path was going.
		_clear_move_target()
	else:
		_steer_to_cursor()
		direction = _move_direction(delta)

	var moving: bool = direction.length_squared() > 0.0
	if moving:
		_stamina = maxf(0.0, _stamina - delta * 50.0)
		direction = direction.normalized()
		_predicted += direction * _effective_move_speed() * delta
		_yaw = atan2(direction.y, direction.x)
		_local.position = _world_pos(_predicted)
		# The character faces where it walks; camera yaw stays independent.
		_local.rotation.y = -_yaw + PI * 0.5
	else:
		_stamina = minf(_max_stamina, _stamina + delta * 100.0)

	if _hud != null:
		_hud.set_stamina(int(_stamina), int(_max_stamina))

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


# _move_direction is the unit direction to walk in, or zero when there is
# nowhere to be. It only ever *reports* a direction: the caller owns the step,
# and moving the predicted position here as well would spend this frame's travel
# twice and outrun the server's speed budget.
func _move_direction(delta: float) -> Vector2:
	if _move_target == null:
		return Vector2.ZERO
	var to_target: Vector2 = _move_target - _predicted
	# Arrived. The threshold is one frame's travel, so the character stops on
	# the spot rather than jittering across it.
	if to_target.length() <= maxf(_effective_move_speed() * delta, 0.05):
		_move_target = null
		return Vector2.ZERO
	return to_target.normalized()


# _steer_to_cursor re-reads the ground under the mouse while the button is held.
#
# This is what makes the character follow the cursor rather than walk to wherever
# it was first pressed: the destination is simply updated every frame, so
# holding the button and moving the mouse drags the character along behind it.
func _steer_to_cursor() -> void:
	if not _mouse_steering:
		return
	var dest = _ground_point(get_viewport().get_mouse_position())
	if dest == null:
		return
	# Silently, unlike a click: sweeping the cursor over a wall while held would
	# otherwise fill the chat log with refusals.
	var tile := _tile_of(dest)
	if not Net.tile_blocked(tile.x, tile.y):
		_move_target = dest


func _handle_action_keys() -> void:
	# Space is attack and X is loot; both are characters a player may be typing.
	if _typing():
		return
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
	var targets: Array[int] = []
	for id in _entities:
		var view = _entities[id]
		if _is_attackable_entity(view) and view.visible:
			targets.append(id)
	if targets.is_empty():
		_target_id = 0
		return
	targets.sort()
	var index := targets.find(_target_id)
	_set_target(targets[(index + 1) % targets.size()])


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


func _is_attackable_entity(view) -> bool:
	if view == null:
		return false
	if view.kind == KIND_MOB or view.kind == KIND_METIN:
		return true
	if view.kind == KIND_PLAYER:
		if view.entity_id == _local_id:
			return false
		if _duel_partner_id != 0 and _duel_partner_id == view.entity_id:
			return true
		if _local != null and _local.empire != 0 and view.empire != 0 and _local.empire != view.empire:
			return true
		if _local != null and _local.pk_mode == 2: # Free
			return true
		if view.pvp_flag or view.alignment < 0:
			return true
	return false


# _is_attackable_kind mirrors world.targetsInReach on the server: a swing lands
# on mobs and on metin stones.
func _is_attackable_kind(k: int) -> bool:
	return k == KIND_MOB or k == KIND_METIN


# _nearest_attackable finds nearest mob, metin stone, or PvP enemy in range.
func _nearest_attackable(max_range: float) -> int:
	var best_id := 0
	var best := max_range
	for id in _entities:
		var view = _entities[id]
		if not _is_attackable_entity(view) or not view.visible or view.hp <= 0:
			continue
		var d := _predicted.distance_to(Vector2(view.position.x, view.position.z))
		if d < best:
			best = d
			best_id = id
	return best_id


func _unhandled_input(event: InputEvent) -> void:
	if _rig.handle_input(event):
		return
	if event is InputEventKey and event.pressed and not event.echo:
		var ek := event as InputEventKey
		if ek.keycode == KEY_ENTER or ek.keycode == KEY_KP_ENTER:
			if _hud != null:
				_hud.focus_chat()
				get_viewport().set_input_as_handled()
				return
		if ek.keycode >= KEY_1 and ek.keycode <= KEY_4:
			if _hud != null:
				_hud.trigger_quickslot(ek.keycode - KEY_1)
			return
		if ek.keycode == KEY_G and (ek.ctrl_pressed or ek.meta_pressed):
			Net.send_mount_toggle()
			get_viewport().set_input_as_handled()
			return
		if ek.keycode == KEY_ESCAPE:
			if _hud != null:
				_hud.toggle_system_menu()
			get_viewport().set_input_as_handled()
			return
		if ek.keycode == KEY_G and ek.alt_pressed:
			if _hud != null:
				_hud.open_guild()
			get_viewport().set_input_as_handled()
			return
		if ek.keycode == KEY_M and ek.alt_pressed:
			if _hud != null:
				_hud.open_community()
			get_viewport().set_input_as_handled()
			return
	if not (event is InputEventMouseButton):
		return
	var mb := event as InputEventMouseButton
	if mb.button_index != MOUSE_BUTTON_LEFT:
		return
	if not mb.pressed:
		_mouse_attacking = false
		# The destination survives the release: the character keeps walking to
		# where the button came up, which is what a single click means.
		_mouse_steering = false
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
	if picked != null and picked.kind == KIND_NPC:
		_set_target(picked.entity_id)
		Net.send_npc_interact(picked.entity_id)
		return
	if picked != null and picked.entity_id != _local_id:
		_set_target(picked.entity_id)
		_mouse_attacking = _is_attackable_entity(picked)
		if _mouse_attacking:
			_clear_move_target()
			_attack_current_target(true)
		return

	# Nothing under the cursor: walk there, and keep following the cursor for as
	# long as the button is down. Releasing stops the following but leaves the
	# destination, so a plain click still walks to where it landed.
	_set_target(0)
	var dest = _ground_point(mb.position)
	if dest != null:
		_mouse_steering = true
		_set_move_target(dest)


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
	view.empire = pkt.empire
	view.alignment = pkt.alignment
	view.pk_mode = pkt.pk_mode
	view.pvp_flag = pkt.pvp_flag
	if "is_mounted" in pkt:
		view.set_mounted(pkt.is_mounted, pkt.horse_level)
	view._refresh_label()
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
	# The server refused the step: something is in the way. Stop, rather than
	# walk at it again next frame -- pushing endlessly into an obstacle is the
	# behaviour the reference client had to fix, not one to reproduce.
	_clear_move_target()
	if _local != null:
		_local.position = _world_pos(_predicted)


func _on_entity_weapon_changed(id: int, weapon: int) -> void:
	var view = _entities.get(id)
	if view != null:
		view.set_weapon(weapon)
		if id == _local_id:
			_log("Equipped a new weapon.")


func _on_entity_damaged(pkt) -> void:
	# Damage arrives with flags (dodge, block, crit, pierce). The attacker's
	# swing is shown for everyone but the local player, whose own swing played
	# when the key went down.
	var attacker = _entities.get(pkt.attacker_id)
	if attacker != null and pkt.attacker_id != _local_id:
		attacker.play_attack()
	var view = _entities.get(pkt.target_id)
	if view == null:
		return
	view.set_health(pkt.target_hp, view.max_hp)
	if (pkt.flags & (Packets.DAMAGE_FLAG_DODGE | Packets.DAMAGE_FLAG_BLOCK)) == 0:
		view.play_hit()
	if _hud != null:
		# Red for damage the local player took, gold for damage anyone dealt --
		# the distinction that actually matters mid-fight.
		_hud.damage_numbers().show_damage(pkt.damage, view.position, pkt.target_id == _local_id, pkt.flags)
	if _sfx != null and (pkt.attacker_id == _local_id or pkt.target_id == _local_id) and (pkt.flags & Packets.DAMAGE_FLAG_DODGE) == 0:
		_sfx.play_hit()
	if pkt.target_id == _local_id:
		_refresh_status()


func _on_entity_vitals(pkt) -> void:
	var view = _entities.get(pkt.id)
	if view != null:
		view.set_health(pkt.hp, pkt.max_hp)
	if pkt.id == _local_id:
		_sp = pkt.sp
		_max_sp = pkt.max_sp
		# A revive is what actually dismisses the death dialog. Hiding it when
		# the button was pressed would leave it gone if the server refused.
		if pkt.hp > 0 and _hud != null:
			_hud.hide_respawn()
		_refresh_status()


func _on_status_updated(pkt) -> void:
	_status = pkt
	if _local != null:
		_local.alignment = pkt.alignment
		_local.pk_mode = pkt.pk_mode
		_local._refresh_label()
	_refresh_status()


func _on_exp_gained(amount: int, _total: int) -> void:
	_log("+%d EXP" % amount)


func _on_level_up(id: int, level: int) -> void:
	var view = _entities.get(id)
	if view != null:
		view.play_level_up()
	if id == _local_id:
		_log("Level %d!" % level)
		if _sfx != null:
			_sfx.play_level_up()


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
	_equipment.clear()
	_storage.clear()
	for s in slots:
		var item_data := {
			"instance_id": s.instance_id,
			"vnum": s.vnum,
			"name": s.name,
			"count": s.count,
			"refine_level": s.refine_level,
			"width": s.width,
			"height": s.height,
			"window": s.window,
			"slot": s.slot,
		}
		_bag_for(s.window)[s.slot] = item_data
	_refresh_inventory()


# _bag_for maps a wire window id to the dictionary that holds it. Equipment,
# inventory and safebox all number their slots from zero, so the window is the
# only thing that tells them apart.
func _bag_for(window: int) -> Dictionary:
	match window:
		Packets.WINDOW_TYPE_EQUIPMENT: return _equipment
		Packets.WINDOW_TYPE_STORAGE: return _storage
	return _inventory


func _on_item_added(pkt) -> void:
	# width and height ride on ItemAdd. Defaulting them to 1 here would draw a
	# 2x3 shield as a single cell until something else resent the whole bag.
	var item_data := {
		"instance_id": pkt.instance_id,
		"vnum": pkt.vnum,
		"name": pkt.name,
		"count": pkt.count,
		"refine_level": pkt.refine_level if "refine_level" in pkt else 0,
		"width": pkt.width if "width" in pkt else 1,
		"height": pkt.height if "height" in pkt else 1,
		"window": pkt.window if "window" in pkt else 0,
		"slot": pkt.slot,
	}
	_bag_for(item_data["window"])[pkt.slot] = item_data
	_refresh_inventory()
	if _sfx != null:
		_sfx.play_pickup()
	_log("Picked up %s x%d" % [pkt.name, pkt.count])


func _on_item_removed(window: int, slot: int) -> void:
	_bag_for(window).erase(slot)
	_refresh_inventory()


func _on_gold_updated(gold: int) -> void:
	_gold = gold
	if _hud != null:
		_hud.set_gold(gold)


func _on_npc_dialog(pkt) -> void:
	if _hud == null:
		return
	if pkt.dialog_type == Packets.NPC_TYPE_SHOP:
		_hud.open_shop(pkt.npc_id, pkt.name, pkt.shop_items)
	elif pkt.dialog_type == Packets.NPC_TYPE_BLACKSMITH:
		_hud.open_refine()
	elif pkt.dialog_type == Packets.NPC_TYPE_TELEPORTER:
		_hud.open_teleport(pkt.npc_id, pkt.name, pkt.teleport_destinations)
	elif pkt.dialog_type == Packets.NPC_TYPE_STORAGE:
		_hud.open_storage()


func _on_refine_result(pkt) -> void:
	if _hud != null:
		_hud.on_refine_result(pkt.ok, pkt.destroyed, pkt.new_level)


func _target_equip_slot(vnum: int) -> int:
	if vnum in [101, 102, 104, 105, 106, 107]:
		return 0 # Weapon
	if vnum == 302:
		return 1 # Helmet
	if vnum == 301:
		return 2 # Armour
	if vnum == 305:
		return 3 # Bracelet
	if vnum == 303:
		return 4 # Shield
	if vnum == 306:
		return 5 # Necklace
	if vnum == 307:
		return 6 # Earring
	if vnum == 304:
		return 7 # Shoes
	if vnum == 308:
		return 8 # Talisman
	if vnum == 309:
		return 9 # Gloves
	return -1


func _find_free_inventory_slot() -> int:
	for slot in range(180):
		if not _inventory.has(slot):
			return slot
	return -1


func _on_equip_requested(slot: int) -> void:
	var it = _inventory.get(slot)
	if it == null:
		return
	var target_slot := _target_equip_slot(it.get("vnum", 0))
	if target_slot >= 0:
		Net.send_move_item(Packets.WINDOW_TYPE_INVENTORY, slot, Packets.WINDOW_TYPE_EQUIPMENT, target_slot)


func _on_unequip_requested(equip_slot: int) -> void:
	var free_slot := _find_free_inventory_slot()
	if free_slot >= 0:
		Net.send_move_item(Packets.WINDOW_TYPE_EQUIPMENT, equip_slot, Packets.WINDOW_TYPE_INVENTORY, free_slot)



func _on_server_error(_code: int, message: String) -> void:
	_log(message, "Server")


func _on_channel_changed(ok: bool, channel: int, reason: String) -> void:
	if not ok:
		_log("Channel change failed: " + reason, "Server")
	else:
		_log("Switched to Channel %d" % channel, "Info")


func _on_dungeon_entered(ok: bool, instance_id: int, reason: String) -> void:
	if not ok:
		_log("Dungeon enter failed: " + reason, "Server")
	else:
		_log("Entered dungeon instance #%d" % instance_id, "Info")


# ---------------------------------------------------------------- Phase 7: social events

func _on_chat_received(type: int, sender_id: int, sender_name: String, message: String) -> void:
	if _hud != null and _hud.chat() != null:
		_hud.chat().on_chat_received(type, sender_id, sender_name, message)
	if type == Packets.CHAT_TYPE_NORMAL:
		var target_view = _entities.get(sender_id)
		if sender_id == _local_id and _local != null:
			target_view = _local
		if target_view != null and target_view.has_method("show_speech_bubble"):
			target_view.show_speech_bubble(message)


func _on_party_invite_received(inviter_id: int, inviter_name: String) -> void:
	_log("Party invite from %s." % inviter_name, "Info")
	Net.send_party_invite_response(inviter_id, true)


func _on_party_updated(leader_id: int, members: Array) -> void:
	if _hud != null:
		_hud.update_party(leader_id, members)


func _on_trade_request_received(requester_id: int, requester_name: String) -> void:
	_log("Trade request from %s." % requester_name, "Info")
	Net.send_trade_response(requester_id, true)


func _on_trade_started(_partner_id: int, partner_name: String) -> void:
	if _hud != null:
		_hud.start_trade(partner_name)


func _on_trade_updated(is_partner: bool, gold: int, items: Array) -> void:
	if _hud != null:
		_hud.update_trade_offer(is_partner, gold, items)


func _on_trade_lock_notified(is_partner: bool) -> void:
	if _hud != null:
		_hud.on_trade_lock(is_partner)


func _on_trade_accept_notified(is_partner: bool) -> void:
	if _hud != null:
		_hud.on_trade_accept(is_partner)


func _on_trade_result(_code: int, message: String) -> void:
	if _hud != null:
		_hud.on_trade_result(_code, message)
	if not message.is_empty():
		_log("Trade: " + message, "Info")


func _on_guild_create_result(ok: bool, reason: String, _guild_id: int, guild_name: String) -> void:
	if ok:
		_log("Guild '%s' created!" % guild_name, "Info")
	else:
		_log("Guild create failed: " + reason, "Server")


func _on_guild_invite_received(guild_id: int, guild_name: String, inviter_name: String) -> void:
	_log("%s invited you to guild '%s'." % [inviter_name, guild_name], "Info")
	Net.send_guild_invite_response(guild_id, true)


func _on_guild_info_received(guild_id: int, guild_name: String, level: int, master_id: int, members: Array) -> void:
	if _hud != null:
		_hud.set_guild_info(guild_id, guild_name, level, master_id, members)
	if guild_id != 0:
		_log("Guild '%s' (Lv %d): %d members" % [guild_name, level, members.size()], "Guild")


func _on_open_private_shop_result(ok: bool, reason: String) -> void:
	if ok:
		_log("Private shop opened.", "Info")
	else:
		_log("Private shop error: " + reason, "Server")


func _on_private_shop_dialog(stall_id: int, title: String, items: Array) -> void:
	_log("Private shop: %s (%d items)" % [title, items.size()], "Info")
	if _hud != null:
		_hud.open_shop(stall_id, title, items)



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


func _update_debug() -> void:
	if not _debug_visible or _hud == null:
		return
	_hud.set_debug("\n".join([
		"position   %.2f, %.2f" % [_predicted.x, _predicted.y],
		"last snap  %.2f, %.2f" % [_last_correction.x, _last_correction.y],
		"snaps      %d" % _corrections,
		"rtt        %d ms" % Net.rtt_ms,
		"entities   %d" % _entities.size(),
		"cam yaw    %.0f deg  dist %.1f" % [rad_to_deg(_rig.yaw), _rig.distance],
		"anim       %s" % (_local.current_animation() if _local != null else "-"),
		"weapon     %d" % (_local.weapon if _local != null else 0),
		"nearest mob %s" % _nearest_mob_animation(),
		"time of day %.2f" % _time_of_day,
	]))


# Reports what the closest mob is playing. Useful on its own, and the cheapest
# way to watch a remote entity's locomotion clip switch as it closes on you.
func _nearest_mob_animation() -> String:
	var id := _nearest_of_kind(KIND_MOB, 60.0)
	var view = _entities.get(id)
	if view == null:
		return "-"
	return "%s %s" % [view.entity_name, view.current_animation()]


# ---------------------------------------------------------------- the HUD

# _build_hud instantiates the HUD scene and wires it up. It is a scene rather
# than a pile of constructors now; see scripts/ui/Hud.gd for why that reverses
# the rule stated in Main.gd.
func _build_hud() -> void:
	_sfx = Sfx.new()
	add_child(_sfx)
	_sfx.start_ambient()

	_hud = HudScene.instantiate()
	add_child(_hud)
	_hud.set_stamina(int(_stamina), int(_max_stamina))
	_hud.stat_allocated.connect(_send_alloc)
	_hud.respawn_requested.connect(_send_respawn)
	_hud.minimap_zoom.connect(_on_minimap_zoom)
	_hud.shop_buy_requested.connect(func(npc_id: int, vnum: int, count: int):
		Net.send_shop_buy(npc_id, vnum, count)
	)
	_hud.shop_sell_requested.connect(func(npc_id: int, window: int, slot: int, count: int):
		Net.send_shop_sell(npc_id, window, slot, count)
	)
	_hud.refine_requested.connect(func(slot: int, use_scroll: bool):
		Net.send_refine_item(slot, use_scroll)
	)
	_hud.teleport_requested.connect(func(npc_id: int, destination_index: int):
		Net.send_teleport_select(npc_id, destination_index)
	)
	_hud.unequip_requested.connect(_on_unequip_requested)
	_hud.equip_requested.connect(_on_equip_requested)
	_hud.use_item_requested.connect(func(slot: int):
		Net.send_use_item(Packets.WINDOW_TYPE_INVENTORY, slot)
	)
	_hud.move_item_requested.connect(func(src: int, dst: int):
		Net.send_move_item(Packets.WINDOW_TYPE_INVENTORY, src, Packets.WINDOW_TYPE_INVENTORY, dst)
	)
	_hud.skill_allocated.connect(func(vnum: int):
		Net.send_alloc_skill_point(vnum)
	)
	_hud.job_selected.connect(func(job: int):
		Net.send_select_job(job)
	)
	_hud.skill_use_requested.connect(_on_hud_skill_use_requested)
	_hud.storage_deposit_requested.connect(_on_storage_deposit_requested)
	_hud.storage_withdraw_requested.connect(_on_storage_withdraw_requested)
	_hud.storage_move_requested.connect(func(src: int, dst: int):
		Net.send_move_item(Packets.WINDOW_TYPE_STORAGE, src, Packets.WINDOW_TYPE_STORAGE, dst)
	)
	_hud.guild_info_requested.connect(func(): Net.send_guild_request_info())
	_hud.guild_leave_requested.connect(func(): Net.send_guild_leave())
	_hud.friend_add_requested.connect(func(n: String): Net.send_friend_add(n))
	_hud.friend_remove_requested.connect(func(n: String): Net.send_friend_remove(n))
	_hud.block_add_requested.connect(func(n: String): Net.send_block_add(n))
	_hud.block_remove_requested.connect(func(n: String): Net.send_block_remove(n))
	_hud.logout_requested.connect(func():
		Net.disconnect_from_server()
		get_tree().change_scene_to_file("res://scenes/Main.tscn")
	)
	_hud.set_debug_visible(_debug_visible)
	var ch: int = int(enter_packet.channel) if enter_packet.channel != 0 else 1
	_hud.set_server("CH%d map %d" % [ch, enter_packet.map_id])
	_hud.set_identity("You")

	# The minimap is the third thing the collision grid pays for, after
	# pathfinding and the terrain splat map: the map a player reads and the map
	# they can walk on are the same bytes.
	if Net.has_map_grid():
		_hud.minimap().build(Net.map_attrs, Net.map_width, Net.map_height)
		_hud.big_map().build(Net.map_attrs, Net.map_width, Net.map_height)

	# Anything logged while the world was being built has been waiting for this.
	for line in _log_lines:
		_hud.log_line(line)
	_log_lines.clear()
	if _hud.chat() != null and _hud.chat().has_signal("command_entered"):
		_hud.chat().command_entered.connect(_on_chat_command)
	_refresh_status()


# _log tolerates being called before the HUD exists. The terrain and navigation
# builders run first and both report their fallbacks through here, so the one
# path that most needs to say what happened was also the one that would have
# crashed on a null HUD.
#
# The channel is the reference's: Info is what the client says about itself,
# Server is what the server refused.
func _log(line: String, channel: String = "Info") -> void:
	if _hud == null:
		_log_lines.append(line)
		return
	_hud.log_line(line, channel)


func _refresh_inventory() -> void:
	if _hud != null:
		_hud.set_inventory(_inventory)
		_hud.set_equipment(_equipment)
		_hud.set_storage(_storage)


func _update_target_label() -> void:
	if _hud == null:
		return
	var view = _entities.get(_target_id)
	if view == null:
		_hud.clear_target()
		return
	_hud.set_target(view.entity_name, view.hp, view.max_hp)


func _refresh_status() -> void:
	if _hud == null:
		return
	var hp := 0
	var max_hp := 0
	if _local != null:
		hp = _local.hp
		max_hp = _local.max_hp
	_hud.set_vitals(hp, max_hp, _sp, _max_sp)
	_hud.set_status(_status)
	_update_hud_skills()


func _on_skill_list(job: int, skill_points: int, skills: Array) -> void:
	_job = job
	_skill_points = skill_points
	_skills = skills
	_update_hud_skills()


func _on_skill_updated(skill_points: int, skill_vnum: int, level: int, mastery: int) -> void:
	_skill_points = skill_points
	for sk in _skills:
		if sk.vnum == skill_vnum:
			sk.level = level
			sk.mastery = mastery
			break
	if _hud != null:
		_hud.update_skill(skill_points, skill_vnum, level, mastery)


func _on_skill_effect(pkt) -> void:
	var attacker = _entities.get(pkt.attacker_id)
	if pkt.attacker_id == _local_id:
		attacker = _local
	if attacker != null:
		attacker.play_attack()
	if _sfx != null:
		_sfx.play_hit()


func _on_cooldown_set(skill_vnum: int, duration_ms: int) -> void:
	if _hud != null:
		_hud.set_skill_cooldown(skill_vnum, duration_ms)


func _update_hud_skills() -> void:
	if _hud == null:
		return
	var player_level := 1
	if _status != null:
		player_level = _status.level
	var player_class := 0
	if enter_packet != null:
		player_class = int(enter_packet.vnum) / 2
	_hud.set_skills(_job, _skill_points, _skills, player_level, player_class)


func _on_hud_skill_use_requested(vnum: int) -> void:
	var target_x := _predicted.x
	var target_y := _predicted.y
	if _target_id != 0 and _entities.has(_target_id):
		var target_ent = _entities[_target_id]
		target_x = target_ent.position.x
		target_y = target_ent.position.z
	Net.send_skill_use(vnum, _target_id, target_x, target_y)
	if _local != null:
		_local.play_attack()


func _show_respawn_ui() -> void:
	if _hud != null:
		_hud.show_respawn()
	Input.mouse_mode = Input.MOUSE_MODE_VISIBLE


func _send_alloc(stat: int) -> void:
	# One point per click. The server checks the point count and the cap; a
	# refusal comes back as a ServerError and lands in the log.
	var pkt := Packets.AllocStatPoint.new()
	pkt.stat = stat
	Net.send(pkt)


func _send_respawn(type: int) -> void:
	var pkt := Packets.RespawnReq.new()
	pkt.type = type
	Net.send(pkt)


# _tick_minimap keeps the blip set small: only what is on screen matters, and
# rebuilding the dictionary is cheaper than keeping one in sync with spawns and
# despawns.
func _on_minimap_zoom(delta: int) -> void:
	if _hud != null:
		_hud.minimap().zoom_by(delta)
		_minimap_accum = 1.0  # redraw on the next frame rather than at the next tick


func _tick_minimap(delta: float) -> void:
	if _hud == null or not _hud.minimap().has_map():
		return
	_minimap_accum += delta
	if _minimap_accum < 1.0 / MINIMAP_HZ:
		return
	_minimap_accum = 0.0

	var blips := {}
	for id in _entities:
		var view = _entities[id]
		if id == _local_id or not view.visible:
			continue
		blips[id] = {"pos": Vector2(view.position.x, view.position.z), "kind": view.kind}
	_hud.minimap().update_view(_predicted, blips)
	_hud.set_coords(_predicted.x, _predicted.y)
	var big = _hud.big_map()
	if big.visible and big.has_map():
		big.mark(_predicted, "Map %d" % enter_packet.map_id)


func _on_chat_command(cmd: String, args: String) -> void:
	if cmd == "duel":
		if args == "accept":
			if _pending_duel_requester_id != 0:
				Net.send_duel_response(_pending_duel_requester_id, true)
				_pending_duel_requester_id = 0
			else:
				_log("[PvP] No pending duel request to accept", "Server")
		elif args == "decline":
			if _pending_duel_requester_id != 0:
				Net.send_duel_response(_pending_duel_requester_id, false)
				_pending_duel_requester_id = 0
			else:
				_log("[PvP] No pending duel request to decline", "Server")
		elif args != "":
			var target_id := 0
			for id in _entities:
				var view = _entities[id]
				if view.kind == KIND_PLAYER and view.entity_name.to_lower() == args.to_lower():
					target_id = id
					break
			if target_id != 0:
				Net.send_duel_request(target_id)
				_log("[PvP] Sent duel request to %s" % args)
			else:
				_log("[PvP] Player '%s' not found nearby" % args, "Server")
		else:
			if _target_id != 0 and _entities.has(_target_id) and _entities[_target_id].kind == KIND_PLAYER:
				Net.send_duel_request(_target_id)
				_log("[PvP] Sent duel request to %s" % _entities[_target_id].entity_name)
			else:
				_log("Usage: /duel <name|accept|decline>", "Server")


func _on_pk_mode_changed(char_id: int, mode: int) -> void:
	var mode_name := "Peace"
	match mode:
		0: mode_name = "Peace"
		1: mode_name = "Guild"
		2: mode_name = "Free"
		3: mode_name = "Revenge"
	_log("[PvP] PK Mode is now: %s" % mode_name)
	if _local != null:
		_local.pk_mode = mode


func _on_duel_request_received(requester_id: int, requester_name: String) -> void:
	_pending_duel_requester_id = requester_id
	_log("[PvP] %s challenged you to a duel! Type /duel accept or /duel decline" % requester_name)


func _on_duel_started(partner_id: int, partner_name: String) -> void:
	_duel_partner_id = partner_id
	_log("[PvP] Duel started against %s!" % partner_name)


func _on_duel_ended(winner_id: int, _loser_id: int) -> void:
	var winner_name := "Opponent"
	if winner_id == _local_id:
		winner_name = "You"
	elif _entities.has(winner_id):
		winner_name = _entities[winner_id].entity_name
	_log("[PvP] Duel ended! Winner: %s" % winner_name)
	_duel_partner_id = 0


func _on_pvp_flag_updated(id: int, pvp_flag: bool) -> void:
	if id == _local_id:
		if _local != null:
			_local.pvp_flag = pvp_flag
			_local._refresh_label()
		_log("[PvP] You are aggressive!" if pvp_flag else "[PvP] Aggressive flag cleared.")
	elif _entities.has(id):
		_entities[id].pvp_flag = pvp_flag
		_entities[id]._refresh_label()


func _on_quest_list_received(quests: Array) -> void:
	if _hud != null:
		_hud.update_quest_list(quests)


func _on_quest_updated(quest_id: int, state: int, progress: int, target_count: int) -> void:
	if _hud != null:
		_hud.update_quest(quest_id, state, progress, target_count)
	if state == 1:
		if target_count > 0:
			_log("Quest progress: %d/%d" % [progress, target_count], "Info")
		else:
			_log("Quest updated.", "Info")
	elif state == 2:
		_log("Quest completed!", "Info")


func _on_quest_dialog_received(pkt) -> void:
	if _hud != null:
		_hud.open_quest_dialog(pkt)


func _on_mount_updated(entity_id: int, mounted: bool, horse_level: int) -> void:
	var view: Node3D = null
	if entity_id == _local_id:
		view = _local
		if mounted:
			_log("Mounted steed (Horse Lv %d)." % horse_level, "Info")
		else:
			_log("Dismounted.", "Info")
	else:
		view = _entities.get(entity_id)
	if view != null and view.has_method("set_mounted"):
		view.set_mounted(mounted, horse_level)


# Deposit and withdraw are ordinary MoveItem packets across windows 0 and 2.
# The destination slot has to be named, so the client picks the first one the
# item fits in, using ItemGrid.first_free_slot -- the same scan the server's
# FindFreeSlot does. When the two disagree the server refuses and says so;
# nothing here is authority.
func _on_storage_deposit_requested(inventory_slot: int, item: Dictionary) -> void:
	var dst := ItemGrid.first_free_slot(
		_storage,
		int(item.get("width", 1)), int(item.get("height", 1)),
		STORAGE_SLOTS, LayoutSpec.INVENTORY_ROWS)
	if dst < 0:
		_log("The safebox has no room for that.", "Info")
		return
	Net.send_move_item(Packets.WINDOW_TYPE_INVENTORY, inventory_slot,
		Packets.WINDOW_TYPE_STORAGE, dst)


func _on_storage_withdraw_requested(storage_slot: int, item: Dictionary) -> void:
	var dst := ItemGrid.first_free_slot(
		_inventory,
		int(item.get("width", 1)), int(item.get("height", 1)),
		INVENTORY_SLOTS, LayoutSpec.INVENTORY_ROWS)
	if dst < 0:
		_log("Your inventory has no room for that.", "Info")
		return
	Net.send_move_item(Packets.WINDOW_TYPE_STORAGE, storage_slot,
		Packets.WINDOW_TYPE_INVENTORY, dst)


func _on_friend_list_received(friends: Array) -> void:
	if _hud != null:
		_hud.set_friend_list(friends)


func _on_block_list_received(blocks: Array) -> void:
	if _hud != null:
		_hud.set_block_list(blocks)
