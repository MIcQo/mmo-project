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
# Godot prints "1 ObjectDB instance was leaked at exit" on a headless run. It is
# the audio generator the ambient pad opens against a dummy driver that never
# produces a playback, it is one object at process teardown, and it does not
# reproduce under --verbose. It is not a defect in the game and not something
# this test is failing to clean up.
#
# The load-bearing assertion is the grid. The Go side already proves the server
# sends map01 byte for byte -- what it structurally cannot prove is that Godot's
# inflater agrees with Go's deflater, because that requires Godot. If the two
# compression halves ever disagree, this is the test that says so.
extends Node

const TIMEOUT := 60.0
const SETTLE := 1.0

# mapgen's landmarks, per map. The e2e suite walks into these by coordinate and
# so does this: if they move in server/cmd/mapgen/maps.go, they move here.
#
# Keyed by map id because a warp puts the client on a different one, and
# asserting map01's rock cluster while standing in the highlands is how this
# test would otherwise "fail" on a crossing that worked perfectly.
const LANDMARKS := {
	1: {"spawn": Vector2i(128, 128), "blocked": Vector2i(150, 128), "water": Vector2i(204, 100)},
	2: {"spawn": Vector2i(64, 64), "blocked": Vector2i(256, 240), "water": Vector2i(200, 392)},
}

var _elapsed := 0.0
# When the world scene first appeared. The settle window is measured from here
# rather than from process start: EnterWorld, StatusUpdate and VitalsUpdate
# arrive together, but how long the login before them takes is not fixed, and a
# window measured from start turns a slow handshake into a failed assertion
# about the HUD.
var _world_seen_at := -1.0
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

	# Crossing a warp replaces the world scene: the server sends a second
	# EnterWorld and Main builds a new one. When a map is expected, wait for
	# *that* world rather than asserting against the one we passed through.
	var want_map := OS.get_environment("MMO_SMOKE_EXPECT_MAP")
	if want_map != "" and world.enter_packet.map_id != int(want_map):
		if _elapsed >= TIMEOUT:
			_fail("still on map %d after %.0fs; the warp to map %s never arrived"
				% [world.enter_packet.map_id, TIMEOUT, want_map])
		# The settle window restarts with the new world.
		_world_seen_at = -1.0
		return

	if _world_seen_at < 0.0:
		_world_seen_at = _elapsed

	# A beat after World._ready, so deferred construction and the packets that
	# follow EnterWorld have both landed.
	if _elapsed - _world_seen_at < SETTLE:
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
		var marks = _landmarks(world)
		if marks == null:
			failures.append("no landmarks known for map %d: add them here when a map is added"
				% world.enter_packet.map_id)
		else:
			if Net.tile_blocked(marks.spawn.x, marks.spawn.y):
				failures.append("the spawn tile %v is blocked" % marks.spawn)
			if not Net.tile_blocked(marks.blocked.x, marks.blocked.y):
				failures.append("the blocked landmark at %v is walkable" % marks.blocked)
			if (Net.tile_attr(marks.spawn.x, marks.spawn.y) & Packets.TILE_ATTR_SAFEZONE) == 0:
				failures.append("the spawn tile %v is not a safezone" % marks.spawn)
			if (Net.tile_attr(marks.water.x, marks.water.y) & Packets.TILE_ATTR_WATER) == 0:
				failures.append("the water landmark at %v is not water" % marks.water)
		# Out of bounds reads as blocked, mirroring CollisionMap.AttrAt.
		if not Net.tile_blocked(-1, 0) or not Net.tile_blocked(Net.map_width, 0):
			failures.append("out-of-bounds tiles are not reported blocked")

	# ---- everything is for the map we are actually on ----------------------
	# A warp rebuilds the world from scratch. Anything still describing the map
	# we came from -- the grid, the terrain, the navigation graph -- means the
	# arrival reused state it should have dropped.
	var on_map: int = world.enter_packet.map_id
	if Net.map_id != on_map:
		failures.append("the collision grid is for map %d but we are on map %d"
			% [Net.map_id, on_map])
	var t = world.get("_terrain")
	if t != null and t.map_id_loaded != on_map:
		failures.append("the terrain is map %d's but we are on map %d"
			% [t.map_id_loaded, on_map])

	# ---- the rigs are actually animating ----------------------------------
	failures.append_array(await _check_animation(world))

	# ---- the client can use that grid to walk on --------------------------
	if not world.get("_grid_ready"):
		failures.append("the collision grid was rejected: click-to-move is off")
	else:
		failures.append_array(_check_movement(world))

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
		var marks2 = _landmarks(world)
		if marks2 != null:
			var town_h: float = terrain.height_at(float(marks2.spawn.x), float(marks2.spawn.y))
			if absf(town_h) > 0.05:
				failures.append("the spawn town is at height %.2f, want flat ground" % town_h)
			var water_h: float = terrain.height_at(float(marks2.water.x), float(marks2.water.y))
			if water_h >= terrain.water_level:
				failures.append("the water bed is at %.2f, the water plane is at %.2f"
					% [water_h, terrain.water_level])
		if world.get_node_or_null("Terrain/TerrainMesh") == null:
			failures.append("the terrain mesh node is missing")
		if world.get_node_or_null("Terrain/Water") == null:
			failures.append("the water plane node is missing")

	# ---- the HUD -----------------------------------------------------------
	# By scene path, because the HUD is a .tscn now and the paths are its
	# contract with World: a rename that silently emptied the tree is exactly
	# what this test exists to catch.
	var hud = world.get("_hud")
	if hud == null:
		failures.append("the HUD scene was never instantiated")
	else:
		failures.append_array(_check_layout_spec(hud))
		failures.append_array(_check_window_behaviour(hud))
	failures.append_array(_check_item_grid())
	if hud != null:
		failures.append_array(_check_typing_gate(world, hud))

	# ---- the HUD is not merely present, it is populated --------------------
	# Existence checks would pass against a HUD that never receives anything.
	# These follow the two packets every character gets on entering the world,
	# StatusUpdate and VitalsUpdate, all the way to the text on screen.
	if hud != null:
		# The bars carry their figures in a tooltip -- the reference has no room
		# for text on a 7-pixel bar -- so a dash there means a packet never
		# reached the HUD.
		var bars = hud.get("_bars")
		if bars == null:
			failures.append("the vitals bars were never built")
		elif String(bars["hp"].tooltip_text) == "-":
			failures.append("the HP bar still reads a dash: VitalsUpdate never reached the HUD")

		# A counter that never ticks is a label. By now the world has been up for
		# more than the counter's own quarter-second interval, so it should be
		# showing a number rather than its placeholder.
		var fps := String(hud.get_node("Root/Fps").text)
		if fps.contains("-") or not fps.ends_with("fps"):
			failures.append("the frame counter still reads '%s'" % fps)

		# The character window is where a stat point is spent, and a focused
		# Button would take Space -- the attack key -- as a click on itself.
		hud.toggle_character_window()
		var character = hud.window("character")
		if character == null or not character.visible:
			failures.append("the character window did not open")
		elif character.level_text() == "-":
			failures.append("the character window level still reads a dash: "
				+ "StatusUpdate never reached it")
		hud.toggle_character_window()

		# Every button on the HUD, for the same reason as the status ones.
		for button in _all_buttons(hud):
			if button.focus_mode != Control.FOCUS_NONE:
				failures.append("HUD button '%s' is in the focus chain: Space is the attack key"
					% button.text)
				break

	# The town is content: it belongs to the map, and every client must build it
	# in the same place. It was anchored on the player's own entry position once,
	# which put a different village on every screen.
	var town = world.get_node_or_null("Town")
	if town == null:
		failures.append("the town was not built around the safezone")
	else:
		var centre = world._safezone_centre()
		if centre == null:
			failures.append("a town was built with no safezone to anchor it to")
		elif town.get_child_count() > 0:
			# Every prop sits within the flattened safezone and its skirt,
			# wherever the player happened to enter the world...
			var sum := Vector2.ZERO
			var worst := 0.0
			for prop in town.get_children():
				var flat := Vector2(prop.position.x, prop.position.z)
				sum += flat
				worst = maxf(worst, flat.distance_to(centre))
			if worst > 20.0:
				failures.append("a town prop sits %.1f units from the safezone centre %v"
					% [worst, centre])
			# ...and the town as a whole is centred on the safezone rather than
			# on the player. The props ring the centre, so their average *is*
			# the centre -- a town built around whoever logged in would drag it
			# to wherever they entered.
			var town_centre: Vector2 = sum / float(town.get_child_count())
			if town_centre.distance_to(centre) > 3.0:
				failures.append("the town is centred on %v, but the map's safezone is at %v"
					% [town_centre, centre])

	# The ambient pad generates into an AudioStreamGeneratorPlayback held across
	# frames, and a tree torn down while it is alive makes Godot report a leaked
	# ObjectDB instance at exit. Stopping it here rather than relying on
	# _exit_tree, which runs after the check that prints the warning.
	var sfx = world.get("_sfx")
	if sfx != null:
		sfx.stop_ambient()

	if failures.is_empty():
		print("\nclient smoke test OK -- grid %dx%d, terrain, HUD and local player all present"
			% [Net.map_width, Net.map_height])
		get_tree().quit(0)
		return

	for f in failures:
		printerr("  FAIL  ", f)
	printerr("\nclient smoke test: %d failure(s)" % failures.size())
	get_tree().quit(1)


# A character standing in its bind pose -- arms straight out, the T-pose -- is
# the failure mode of every animation bug this client can have: a clip name that
# does not resolve, an AnimationPlayer that never started, a rig whose tracks
# stopped matching after an engine upgrade. None of them raise, and none of them
# are visible to a Go test.
#
# "Is it animating" is therefore asked as "is the skeleton off its rest pose",
# because that is what a T-pose literally is. Asking whether a clip is *playing*
# is not enough: a clip can play and drive nothing.
func _check_animation(world: Node) -> Array[String]:  # coroutine: awaits a frame gap
	var found: Array[String] = []

	var local = world.get("_local")
	if local == null:
		return found  # already reported as a missing local player
	found.append_array(_assert_posed(local, "the local player (weapon %d)" % local.weapon))
	found.append_array(await _assert_advancing(local, "the local player"))

	# The armed pass exists to exercise the per-weapon clips, and it only does
	# that if the character actually picked the weapon up. Without this check a
	# failed equip turns the armed pass into a second unarmed one, silently.
	if OS.get_environment("MMO_SMOKE_EXPECT_ARMED") == "1" and local.weapon == 0:
		found.append("the armed pass ran unarmed: the server did not equip a weapon, "
			+ "so none of the per-weapon animation clips were exercised")

	# And one mob, because mobs use a different rig entirely -- KayKit, where the
	# player bodies are the Metin2 exports -- and an import change can break one
	# without touching the other.
	for id in world.get("_entities"):
		var view = world.get("_entities")[id]
		if view.kind == Packets.ENTITY_KIND_MOB:
			found.append_array(_assert_posed(view, "mob '%s'" % view.entity_name))
			found.append_array(await _assert_advancing(view, "mob '%s'" % view.entity_name))
			break

	return found


func _assert_posed(view: Node, who: String) -> Array[String]:
	var found: Array[String] = []
	var anim = view.get("_anim")
	if anim == null:
		found.append("%s has no AnimationPlayer" % who)
		return found
	if not anim.is_playing():
		found.append("%s is not playing any animation" % who)
	if view.current_animation() == "":
		found.append("%s has no current animation clip" % who)

	var skeleton = _skeleton_of(view)
	if skeleton == null:
		found.append("%s has no Skeleton3D" % who)
		return found
	var off_rest := _bones_off_rest(skeleton)
	if off_rest == 0:
		var clip: String = view.current_animation()
		if clip == "":
			found.append("%s is in its bind pose (T-pose) with no clip playing at all" % who)
		else:
			found.append("%s is in its bind pose (T-pose): '%s' is playing but drives no bone"
				% [who, clip])

	# The bones can be perfectly animated while the *mesh* ignores them. A
	# skinned MeshInstance3D deforms only if its `skeleton` NodePath resolves to
	# a Skeleton3D; Godot 4.4 imported that as "..", 4.7 leaves it empty, and the
	# result is a character frozen in its bind pose with every other signal --
	# clip name, playing state, bone motion -- looking completely healthy.
	#
	# This is the assertion that would have caught it, and the reason the pose
	# checks above are not enough on their own.
	for mesh in _skinned_meshes(view):
		if not (mesh.get_node_or_null(mesh.skeleton) is Skeleton3D):
			found.append("%s: mesh '%s' has a skin but its skeleton path (%s) resolves to nothing, "
				% [who, mesh.name, "'" + str(mesh.skeleton) + "'"]
				+ "so the bones animate and the mesh does not follow")
	return found


func _skinned_meshes(node: Node) -> Array[MeshInstance3D]:
	var out: Array[MeshInstance3D] = []
	if node is MeshInstance3D and (node as MeshInstance3D).skin != null:
		out.append(node as MeshInstance3D)
	for child in node.get_children():
		out.append_array(_skinned_meshes(child))
	return out


# A pose applied once is not an animation. Sampling the same skeleton twice is
# what tells a running clip from one frozen on a single frame -- a distinction
# every other signal here is blind to.
func _assert_advancing(view: Node, who: String) -> Array[String]:
	var found: Array[String] = []
	var skeleton = _skeleton_of(view)
	var anim = view.get("_anim")
	if skeleton == null or anim == null:
		return found  # already reported
	var before := _pose_of(skeleton)
	var position_before: float = anim.current_animation_position
	await get_tree().create_timer(0.5).timeout
	var after := _pose_of(skeleton)

	var moved := 0
	for i in before.size():
		if before[i].angle_to(after[i]) > 0.001:
			moved += 1
	if moved == 0 and is_equal_approx(position_before, anim.current_animation_position):
		found.append("%s is frozen: '%s' did not advance over half a second"
			% [who, view.current_animation()])
	return found


func _pose_of(skeleton: Skeleton3D) -> Array:
	var out := []
	for b in skeleton.get_bone_count():
		out.append(skeleton.get_bone_pose(b).basis.get_rotation_quaternion())
	return out


func _bones_off_rest(skeleton: Skeleton3D) -> int:
	var off := 0
	for b in skeleton.get_bone_count():
		var rest := skeleton.get_bone_rest(b)
		var pose := skeleton.get_bone_pose(b)
		if rest.origin.distance_to(pose.origin) > 0.0005 \
				or rest.basis.get_rotation_quaternion().angle_to(pose.basis.get_rotation_quaternion()) > 0.002:
			off += 1
	return off


func _skeleton_of(node: Node) -> Skeleton3D:
	if node is Skeleton3D:
		return node
	for child in node.get_children():
		var found := _skeleton_of(child)
		if found != null:
			return found
	return null


# Click-to-move is the feature the whole wire change exists for, and asserting
# that a grid arrived says nothing about whether walking works.
#
# These drive the movement functions directly rather than synthesising a click:
# the click path is a camera raycast, which needs a rendered frame that
# --headless does not produce. What is testable without a renderer is everything
# downstream of "the player asked to go there".
#
# There is deliberately no pathfinding to test. The reference client walks in a
# straight line at the destination and stops when something is in the way; a
# blocked destination is refused outright rather than routed around.
func _check_movement(world: Node) -> Array[String]:
	var found: Array[String] = []
	if _landmarks(world) == null:
		return found  # already reported
	var start: Vector2 = world.get("_predicted")

	# 1. Open ground is accepted, exactly as given -- no waypoints, no
	#    approximation to a tile centre. Two units east, because the map the
	#    third pass lands on has its own walls in other directions.
	var open := start + Vector2(2.0, 0.0)
	world._set_move_target(open)
	var target = world.get("_move_target")
	if target == null:
		found.append("walking to open ground 10 units east was refused")
	elif not (target as Vector2).is_equal_approx(open):
		found.append("the destination is %v, but %v was asked for" % [target, open])

	# 2. The character stops on arrival rather than steering at a point it is
	#    already standing on forever.
	world._set_move_target(start + Vector2(0.02, 0.0))
	if world._move_direction(1.0) != Vector2.ZERO or world.get("_move_target") != null:
		found.append("a destination already underfoot did not clear itself")

	# 3. A destination inside a wall is refused, not approached. Walking at it
	#    would push into the obstacle forever, which is the bug the reference
	#    client had to fix.
	var blocked_tile: Vector2i = _landmarks(world).blocked
	world._set_move_target(Vector2(float(blocked_tile.x) + 0.5, float(blocked_tile.y) + 0.5))
	if world.get("_move_target") != null:
		found.append("a click inside the blocked landmark was accepted as a destination")

	# 4. The direction is toward the destination, and is a unit vector -- the
	#    caller multiplies it by the frame's travel, so a longer one would
	#    outrun the server's speed budget.
	#
	#    Kept short and checked first: a longer reach lands in the river on
	#    map01, and a refused destination would fail this as "not a unit vector"
	#    rather than saying the point was blocked.
	var reach := start + Vector2(3.0, 4.0)
	if Net.tile_blocked(int(reach.x), int(reach.y)):
		found.append("the movement test's own reference point %v is blocked" % reach)
	else:
		world._set_move_target(reach)
		var direction: Vector2 = world._move_direction(0.016)
		if absf(direction.length() - 1.0) > 0.001:
			found.append("the steering direction is %.3f long, not a unit vector"
				% direction.length())
		elif direction.dot(Vector2(0.6, 0.8)) < 0.999:
			found.append("the steering direction %v does not point at the destination" % direction)

	world._clear_move_target()
	return found


# _landmarks returns the table for the map the client is actually on, or null.
# _check_layout_spec walks ui/layout_spec.gd and asserts the UI matches it.
#
# The spec is the layout's definition, measured off the official reference, and
# this is what stops the two drifting: an element that moves, is resized,
# renamed or emptied fails here, and so does a spec entry with no node behind
# it. A layout is the one thing a Go test cannot see at all.
func _check_layout_spec(hud) -> Array[String]:
	var found: Array[String] = []

	for name in LayoutSpec.ELEMENTS:
		var spec: Dictionary = LayoutSpec.ELEMENTS[name]

		if spec.get("window", false):
			var window = hud.window(name)
			if window == null:
				found.append("spec: no window for '%s'" % name)
				continue
			if window.window_title != spec.title:
				found.append("spec: window '%s' is titled '%s', the reference says '%s'"
					% [name, window.window_title, spec.title])
			if not _size_matches(window.size, spec.size):
				found.append("spec: window '%s' is %v, the reference measures %v"
					% [name, window.size, spec.size])
			if window.title_bar() == null:
				found.append("spec: window '%s' has no title bar" % name)
			found.append_array(_check_counts(name, window, spec))
			continue

		var node = hud.get_node_or_null(spec.path)
		if node == null:
			found.append("spec: no node at %s for '%s'" % [spec.path, name])
			continue
		found.append_array(_check_counts(name, node, spec))

	# Reverse check: every GameWindow child of _windows must be in the spec.
	var spec_windows := {}
	for _n in LayoutSpec.ELEMENTS:
		if LayoutSpec.ELEMENTS[_n].get("window", false):
			spec_windows[_n] = true
	var windows_node: Node = hud.get_node_or_null("Root/Windows")
	# A missing container is a failure, not a skip. Every window in the HUD is
	# parented here by _add_window, so if this path ever moves, the reverse
	# check silently stops checking anything -- which is the one outcome a guard
	# against silent drift must not have.
	if windows_node == null:
		found.append("spec: no Root/Windows node -- the reverse window check cannot run")
		return found
	for child in windows_node.get_children():
		# _add_window casts to GameWindow, so a window whose script forgot to
		# extend it is added as null and never appears here at all. Count the
		# children instead: the cast failure shows up as a shortfall.
		if child is GameWindow:
			var wname: String = child.window_title
			# Match by title since GameWindow children don't store their spec key.
			var matched := false
			for _sn in spec_windows:
				if LayoutSpec.ELEMENTS[_sn].title == wname:
					matched = true
					break
			if not matched:
				found.append("spec: GameWindow titled '%s' exists in _windows but has no spec entry" % wname)

	# Forward direction of the same guard: a spec entry marked `window` must
	# have a real GameWindow behind it. Without this, deleting a window while
	# leaving its spec row -- or a script that fails the GameWindow cast, which
	# is how all four Phase 18 windows shipped -- passes clean.
	var live_titles := {}
	for child in windows_node.get_children():
		if child is GameWindow:
			live_titles[child.window_title] = true
	for _sn in spec_windows:
		var want: String = LayoutSpec.ELEMENTS[_sn].title
		if not live_titles.has(want):
			found.append("spec: '%s' is a window in the spec but no GameWindow titled '%s' is in _windows" % [_sn, want])

	return found


# _check_typing_gate asserts that a focused text line both suppresses the game
# keys and gives the keyboard back.
#
# Every game key is a bare letter, so World._typing() gates movement, the action
# keys and the hotkeys while a LineEdit has focus. That gate is only safe if the
# focus is always returned: a field that keeps it after Enter leaves the player
# unable to move, attack or loot, with nothing on screen to explain why -- a
# worse failure than the typing-walks-you bug the gate fixes.
#
# So this asserts both halves. The empty submission is deliberate: it is the
# path that returns early, and therefore the one where releasing focus is
# easiest to forget.
func _check_typing_gate(world, hud) -> Array[String]:
	var found: Array[String] = []
	var chat = hud.chat()
	if chat == null:
		found.append("typing: the HUD has no chat window")
		return found
	var input = chat.get("_input")
	if input == null:
		found.append("typing: the chat window has no _input line")
		return found

	if not world.has_method("_typing"):
		found.append("typing: World._typing() is gone -- the game keys are no longer gated while typing")
		return found

	chat.open_at(LayoutSpec.ELEMENTS["chat"].at)
	input.grab_focus()
	if get_viewport().gui_get_focus_owner() != input:
		found.append("typing: the chat line would not take focus, so the gate cannot be tested")
		return found
	if not world._typing():
		found.append("typing: World._typing() is false while the chat line has focus -- WASD would walk the character mid-sentence")

	# Enter on an empty line: the early-return path.
	input.text = ""
	input.text_submitted.emit("")
	if get_viewport().gui_get_focus_owner() == input:
		found.append("typing: the chat line kept focus after an empty Enter -- the player cannot move, attack or loot")
	if world._typing():
		found.append("typing: World._typing() is still true after Enter -- the game keys never come back")

	# Closing a window must also hand the keyboard back, for windows whose field
	# is dismissed rather than submitted.
	input.grab_focus()
	chat.close()
	if get_viewport().gui_get_focus_owner() == input:
		found.append("typing: closing a window left its focused line holding the keyboard")

	return found


# _check_item_grid asserts the client's copy of the inventory rectangle against
# the same cases world/phase18_grid_test.go asserts on the server.
#
# This is the shape of assertion CLAUDE.md reserves for client-test: the server
# and the client both compute which cells an item occupies, and Go can only
# prove its own half. If the two disagree the client draws a free cell the
# server will refuse, or hides one it would accept -- and nothing anywhere
# reports it. Compression was the worked example of this failure mode; the
# grid is the second.
#
# The expected values are literals lifted from the Go test, not recomputed from
# ItemGrid's own constants, so a change to the rectangle turns this red instead
# of quietly agreeing with itself.
func _check_item_grid() -> Array[String]:
	var found: Array[String] = []
	var rows: int = LayoutSpec.INVENTORY_ROWS   # 9
	var cols: int = LayoutSpec.INVENTORY_COLUMNS  # 5
	var page: int = cols * rows                 # 45

	# A 2x3 anchored at slot 0 owns rows 0..2, columns 0..1: six cells, of which
	# five are body cells. In slot numbers those are 1, 5, 6, 10, 11.
	var shield := {"slot": 0, "name": "Tower Shield", "width": 2, "height": 3}
	var covered := ItemGrid.covered_cells({0: shield}, 0, page, rows)
	var want_body := [1, 5, 6, 10, 11]
	for s in want_body:
		if not covered.has(s):
			found.append("grid: a 2x3 at slot 0 does not cover slot %d" % s)
	if covered.size() != want_body.size():
		found.append("grid: a 2x3 at slot 0 covers %d body cells, want %d"
			% [covered.size(), want_body.size()])
	# The anchor draws itself and must not appear as a body cell, or a click on
	# it would resolve through the covered map instead of the item map.
	if covered.has(0):
		found.append("grid: the anchor slot 0 was reported as a body cell")
	# Slot 2 is row 0, column 2 -- one column clear of the shield.
	if covered.has(2):
		found.append("grid: a 2-wide item at column 0 reaches column 2")

	# first_free_slot, against the Go test's third case. Row 0 full of 1x1s and
	# a blocker at slot 11 (row 2, column 1): a 2x3 cannot start at slot 5 or 6
	# because it would need cell (2,1), so the first fit is slot 7.
	var items := {}
	for i in cols:
		items[i] = {"slot": i, "name": "x", "width": 1, "height": 1}
	items[11] = {"slot": 11, "name": "blocker", "width": 1, "height": 1}
	var got_1x1 := ItemGrid.first_free_slot(items, 1, 1, page, rows)
	if got_1x1 != 5:
		found.append("grid: first free 1x1 is slot %d, want 5" % got_1x1)
	var got_2x3 := ItemGrid.first_free_slot(items, 2, 3, page, rows)
	if got_2x3 != 7:
		found.append("grid: first free 2x3 is slot %d, want 7" % got_2x3)

	# The horizontal edge, mirroring the Go test's case 2. With every cell but
	# column 4 taken, a 1-wide item fits at slot 4 and a 2-wide one fits nowhere
	# at all: column 4 + width 2 is 6, past the five columns. A client that
	# wrapped onto the next row instead of refusing would return a slot here.
	var only_last_col := {}
	for r in rows:
		for cc in cols - 1:
			var s: int = r * cols + cc
			only_last_col[s] = {"slot": s, "name": "f", "width": 1, "height": 1}
	var edge_1 := ItemGrid.first_free_slot(only_last_col, 1, 1, page, rows)
	if edge_1 != 4:
		found.append("grid: with only column 4 free, first free 1x1 is slot %d, want 4" % edge_1)
	var edge_2 := ItemGrid.first_free_slot(only_last_col, 2, 1, page, rows)
	if edge_2 != -1:
		found.append("grid: a 2-wide item was placed at slot %d in column 4" % edge_2)

	# The vertical edge, mirroring the Go test's case 3. With rows 0..6 taken,
	# a 2-tall item fits at row 7 and a 3-tall one does not: row 7 + 3 is 10,
	# past the nine rows.
	var last_two_rows := {}
	for r in rows - 2:
		for cc in cols:
			var s2: int = r * cols + cc
			last_two_rows[s2] = {"slot": s2, "name": "f", "width": 1, "height": 1}
	var tall_2 := ItemGrid.first_free_slot(last_two_rows, 1, 2, page, rows)
	if tall_2 != 35:
		found.append("grid: with rows 0-6 full, first free 1x2 is slot %d, want 35" % tall_2)
	var tall_3 := ItemGrid.first_free_slot(last_two_rows, 1, 3, page, rows)
	if tall_3 != -1:
		found.append("grid: a 3-tall item was placed at slot %d with two rows left" % tall_3)

	# A full page has nowhere to put anything, and must say so rather than
	# returning slot 0.
	var full := {}
	for i in page:
		full[i] = {"slot": i, "name": "f", "width": 1, "height": 1}
	if ItemGrid.first_free_slot(full, 1, 1, page, rows) != -1:
		found.append("grid: a full page reported a free slot")

	return found


# Sizes are compared loosely: a container that grew a pixel to fit its contents
# is not a layout regression, but one that is 40 pixels out is.
func _size_matches(actual: Vector2, wanted: Vector2) -> bool:
	return absf(actual.x - wanted.x) <= 8.0 and absf(actual.y - wanted.y) <= 8.0


func _check_counts(name: String, node: Node, spec: Dictionary) -> Array[String]:
	var found: Array[String] = []

	if spec.has("bars"):
		var vitals := node.get_child_count()
		if vitals != spec.bars:
			found.append("spec: '%s' has %d bars, the reference has %d (HP, SP, stamina)"
				% [name, vitals, spec.bars])
	if spec.has("pearls"):
		if node.get_child_count() != spec.pearls:
			found.append("spec: '%s' has %d experience pearls, the reference has %d"
				% [name, node.get_child_count(), spec.pearls])
	if spec.has("slots"):
		var slots := _count_named(node, "Slot")
		if name == "inventory" or name == "equipment" or spec.get("panel_slots", false):
			# Counted from the body, because GameWindow's title bar is itself a
			# Panel and would otherwise read as a forty-sixth slot.
			slots = _count_panels(node.get_node("Body"))
		if slots != spec.slots:
			found.append("spec: '%s' has %d slots, the reference has %d"
				% [name, slots, spec.slots])
	if spec.has("buttons"):
		if _count_buttons(node) != spec.buttons:
			found.append("spec: '%s' has %d buttons, the spec says %d"
				% [name, _count_buttons(node), spec.buttons])
	if spec.has("tabs"):
		# Addressed by node rather than by "every button in the body": the
		# character window also holds four + buttons, and a close button is
		# chrome. Counting loosely would let a missing tab hide behind them.
		var holder = node.get_node_or_null(spec.get("tabs_node", ""))
		if holder == null:
			found.append("spec: '%s' has no tab row at %s" % [name, spec.get("tabs_node", "?")])
		else:
			var labels := _tab_labels(holder)
			if labels != spec.tabs:
				found.append("spec: '%s' tabs are %s, the reference has %s"
					% [name, str(labels), str(spec.tabs)])
	return found


func _count_named(node: Node, prefix: String) -> int:
	var n := 0
	for child in node.get_children():
		if String(child.name).begins_with(prefix):
			n += 1
		n += _count_named(child, prefix)
	return n


# Inventory and equipment slots are Panels holding a caption; the silhouette in
# the equipment doll is a ColorRect and is deliberately not counted.
func _count_panels(node: Node) -> int:
	var n := 0
	for child in node.get_children():
		if child is Panel:
			n += 1
		n += _count_panels(child)
	return n


func _count_buttons(node: Node) -> int:
	var n := 0
	for child in node.get_children():
		if child is Button:
			n += 1
		n += _count_buttons(child)
	return n


func _tab_labels(holder: Node) -> Array:
	var out := []
	for button in _all_buttons(holder):
		out.append(button.text)
	return out


# _check_window_behaviour proves the windows behave like the reference's: they
# drag by the title bar, they close with the X, and they cannot be dragged
# somewhere they can never be dragged back from.
func _check_window_behaviour(hud) -> Array[String]:
	var found: Array[String] = []
	var window = hud.window("inventory")
	if window == null:
		return found  # already reported

	window.open_at(Vector2(400, 200))
	if not window.visible:
		failures_note(found, "open_at left the inventory hidden")
		return found

	# Moved *by the drag delta*, not merely moved: an offset computed wrongly
	# still moves the window, just to somewhere the cursor is not.
	var before: Vector2 = window.position
	var by := Vector2(60, 40)
	_drag(window, by)
	if not window.position.is_equal_approx(before + by):
		found.append("dragging the title bar by %v moved the window by %v"
			% [by, window.position - before])

	# Hard off the left edge: the title bar has to stay reachable, or the window
	# is gone for good -- positions are not persisted.
	_drag(window, Vector2(-5000, -5000))
	if window.position.x + window.size.x < GameWindow.MIN_VISIBLE:
		found.append("a window dragged off-screen left no title bar to drag back (x = %.0f)"
			% window.position.x)
	if window.position.y < 0.0:
		found.append("a window was dragged above the top of the screen (y = %.0f)"
			% window.position.y)

	window.title_bar().get_node("Close").pressed.emit()
	if window.visible:
		found.append("the close button did not hide the window")

	found.append_array(_check_tab_switching(hud))
	return found


# A tab bar that does not swap the page is four buttons and a lie. Only Status
# has content today; the point is that selecting Abilities shows the Abilities
# page rather than leaving Status on screen.
func _check_tab_switching(hud) -> Array[String]:
	var found: Array[String] = []
	var character = hud.window("character")
	if character == null:
		return found

	var pages = character.get_node_or_null("Body/Box/Pages")
	var tabs = character.get_node_or_null("Body/Box/Tabs")
	if pages == null or tabs == null:
		found.append("the character window has no tab bar or page area")
		return found

	for tab in tabs.get_children():
		if not (tab is Button):
			continue
		tab.pressed.emit()
		var page = pages.get_node_or_null(tab.text)
		if page == null:
			found.append("no page for the '%s' tab" % tab.text)
			continue
		if not page.visible:
			found.append("selecting '%s' did not show its page" % tab.text)
		for other in pages.get_children():
			if other != page and other.visible:
				found.append("selecting '%s' left '%s' on screen too" % [tab.text, other.name])
				break

	found.append_array(_check_tab_hotkeys(hud, character))

	# Leave it where it opens.
	hud.open_character_tab("Status")
	character.close()
	return found


# C, V, B and N each open the character window straight onto one of its tabs.
# The keys are the reason the tabs exist as one window rather than four, so the
# routing is worth pinning: a key that opens the window on the wrong tab is
# indistinguishable from a key that does nothing.
func _check_tab_hotkeys(hud, character) -> Array[String]:
	var found: Array[String] = []
	var routes := {"Status": "C", "Abilities": "V", "Emotions": "B", "Missions": "N"}

	for tab in routes:
		character.close()
		hud.open_character_tab(tab)
		if not character.visible:
			found.append("%s did not open the character window" % routes[tab])
			continue
		if character.current_tab() != tab:
			found.append("%s opened the character window on '%s', not '%s'"
				% [routes[tab], character.current_tab(), tab])

	# Reaching for a different tab switches to it and leaves the window open --
	# otherwise C would close whatever you were reading instead of showing you
	# your status.
	hud.open_character_tab("Missions")
	hud.open_character_tab("Status")
	if not character.visible:
		found.append("C closed the window instead of switching to Status")
	elif character.current_tab() != "Status":
		found.append("C left the window on '%s'" % character.current_tab())

	# Pressing the key for the tab already on screen closes it, as every one of
	# these is a toggle.
	hud.open_character_tab("Status")
	if character.visible:
		found.append("pressing C on the Status tab did not close the window")

	return found


# _drag synthesises a press, a move and a release on a window's title bar.
func _drag(window, by: Vector2) -> void:
	var bar = window.title_bar()
	var at: Vector2 = bar.global_position + Vector2(10, 8)

	var press := InputEventMouseButton.new()
	press.button_index = MOUSE_BUTTON_LEFT
	press.pressed = true
	press.position = Vector2(10, 8)
	press.global_position = at
	bar.gui_input.emit(press)

	var move := InputEventMouseMotion.new()
	move.position = Vector2(10, 8) + by
	move.global_position = at + by
	bar.gui_input.emit(move)

	var release := InputEventMouseButton.new()
	release.button_index = MOUSE_BUTTON_LEFT
	release.pressed = false
	release.position = move.position
	release.global_position = move.global_position
	bar.gui_input.emit(release)


func failures_note(found: Array[String], text: String) -> void:
	found.append(text)


func _all_buttons(node: Node) -> Array[Button]:
	var out: Array[Button] = []
	if node is Button:
		out.append(node)
	for child in node.get_children():
		out.append_array(_all_buttons(child))
	return out


func _landmarks(world: Node):
	return LANDMARKS.get(world.enter_packet.map_id)


func _fail(reason: String) -> void:
	_done = true
	printerr("client smoke test: ", reason)
	for r in _refusals:
		printerr("  the server said: ", r)
	get_tree().quit(1)
