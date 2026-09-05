# Headless smoke test: boot the real client against a live server and assert
# that the world it reaches is the world it should be.
#
#   make client-test
#
# It runs as a node attached by Main when MMO_SMOKE_TEST=1, rather than as a
# standalone --script, so it exercises the actual screen flow: the login
# handshake, character select, the collision grid arriving, and World building
# its scene. A test that constructed World by hand would pass while the real
# path was broken.
#
# What it can and cannot check. --headless uses a dummy renderer, so nothing
# about the terrain mesh, the shaders or the lighting is observable here; those
# are for MMO_SCREENSHOT and for a person. What is observable, and what this
# asserts, is the scene tree and the state the network layer holds.
#
# The load-bearing assertion is the grid. The Go side already proves the server
# sends map01 byte for byte -- what it structurally cannot prove is that Godot's
# inflater agrees with Go's deflater, because that requires Godot. If the two
# compression halves ever disagree, this is the test that says so.
extends Node

const TIMEOUT := 60.0

# mapgen's landmark constants. The e2e suite walks into these by coordinate and
# so does this: if they move in server/cmd/mapgen/main.go, they move here.
const SPAWN_TILE := Vector2i(128, 128)
const ROCK_TILE := Vector2i(150, 128)
const RIVER_TILE := Vector2i(204, 100)

var _elapsed := 0.0
var _done := false
# Anything the server refused on the way in. Without this a rejected name or a
# duplicate account is indistinguishable from a hung connection: both are just
# "never reached the world", which says nothing about what to fix.
var _refusals: Array[String] = []


func _ready() -> void:
	Net.server_error.connect(func(code: int, message: String):
		_refusals.append("ServerError %d: %s" % [code, message]))
	Net.connection_failed.connect(func(reason: String):
		_refusals.append("connection failed: %s" % reason))
	Net.create_account_result.connect(func(ok: bool, reason: String):
		if not ok:
			_refusals.append("account creation refused: %s" % reason))
	Net.login_result.connect(func(ok: bool, reason: String, _token: String):
		if not ok:
			_refusals.append("login refused: %s" % reason))
	Net.create_character_result.connect(func(ok: bool, reason: String):
		if not ok:
			_refusals.append("character creation refused: %s" % reason))


func _process(delta: float) -> void:
	if _done:
		return
	_elapsed += delta

	var world := _find_world()
	if world == null:
		if _elapsed >= TIMEOUT:
			_fail("never reached the world in %.0fs (login or character select stalled)" % TIMEOUT)
		return

	# One extra beat after World._ready so deferred construction has settled.
	if _elapsed < 0.5:
		return

	_done = true
	_run(world)


func _find_world() -> Node:
	for child in get_parent().get_children():
		if child.get_script() != null and child.has_method("_build_navigation"):
			return child
	return null


func _run(world: Node) -> void:
	var failures: Array[String] = []

	# ---- the collision grid, inflated by Godot from Go's deflate stream ----
	if not Net.has_map_grid():
		failures.append("no collision grid: click-to-move would be dead")
	else:
		var want := Net.map_width * Net.map_height
		if Net.map_attrs.size() != want:
			failures.append("grid is %d bytes, want %d (%dx%d)"
				% [Net.map_attrs.size(), want, Net.map_width, Net.map_height])
		if Net.tile_blocked(SPAWN_TILE.x, SPAWN_TILE.y):
			failures.append("the spawn tile %v is blocked" % SPAWN_TILE)
		if not Net.tile_blocked(ROCK_TILE.x, ROCK_TILE.y):
			failures.append("the rock cluster at %v is walkable" % ROCK_TILE)
		if (Net.tile_attr(SPAWN_TILE.x, SPAWN_TILE.y) & Packets.TILE_ATTR_SAFEZONE) == 0:
			failures.append("the spawn tile %v is not a safezone" % SPAWN_TILE)
		if (Net.tile_attr(RIVER_TILE.x, RIVER_TILE.y) & Packets.TILE_ATTR_WATER) == 0:
			failures.append("the river tile %v is not water" % RIVER_TILE)
		# Out of bounds reads as blocked, mirroring CollisionMap.AttrAt.
		if not Net.tile_blocked(-1, 0) or not Net.tile_blocked(Net.map_width, 0):
			failures.append("out-of-bounds tiles are not reported blocked")

	# ---- the client turned that grid into something it can path on --------
	if world.get("_astar") == null:
		failures.append("no AStarGrid2D was built from the grid")

	# ---- the local player exists -------------------------------------------
	if world.get("_local") == null:
		failures.append("the local player entity was never created")
	if Net.self_entity_id == 0:
		failures.append("EnterWorld did not set self_entity_id")

	# ---- terrain -----------------------------------------------------------
	var terrain = world.get("_terrain")
	if terrain == null:
		failures.append("no terrain was built (is client/assets/maps/map01.height missing? run `make seed`)")
	else:
		if terrain.width != Net.map_width or terrain.height != Net.map_height:
			failures.append("terrain is %dx%d, the grid is %dx%d"
				% [terrain.width, terrain.height, Net.map_width, Net.map_height])
		# mapgen flattens the safezone, and it carves the river below the water
		# plane. Both are what make collision visible, so both are asserted.
		var town_h: float = terrain.height_at(float(SPAWN_TILE.x), float(SPAWN_TILE.y))
		if absf(town_h) > 0.05:
			failures.append("the spawn town is at height %.2f, want flat ground" % town_h)
		var river_h: float = terrain.height_at(float(RIVER_TILE.x), float(RIVER_TILE.y))
		if river_h >= terrain.water_level:
			failures.append("the river bed is at %.2f, the water plane is at %.2f"
				% [river_h, terrain.water_level])
		if world.get_node_or_null("Terrain/TerrainMesh") == null:
			failures.append("the terrain mesh node is missing")
		if world.get_node_or_null("Terrain/Water") == null:
			failures.append("the water plane node is missing")

	# ---- the HUD -----------------------------------------------------------
	# By node reference rather than by path: the HUD is built into a CanvasLayer
	# and what matters is that the pieces exist and are wired, not where they sit.
	for field in ["_inventory_label", "_target_label", "_debug_label", "_log_label",
			"_status_panel", "_exp_bar", "_level_label", "_respawn_panel"]:
		if world.get(field) == null:
			failures.append("HUD element %s is missing" % field)

	if world.get_node_or_null("Town") == null:
		failures.append("the town was not built around the safezone")

	if failures.is_empty():
		print("\nclient smoke test OK -- grid %dx%d, terrain, HUD and local player all present"
			% [Net.map_width, Net.map_height])
		get_tree().quit(0)
		return

	for f in failures:
		printerr("  FAIL  ", f)
	printerr("\nclient smoke test: %d failure(s)" % failures.size())
	get_tree().quit(1)


func _fail(reason: String) -> void:
	_done = true
	printerr("client smoke test: ", reason)
	for r in _refusals:
		printerr("  the server said: ", r)
	get_tree().quit(1)
