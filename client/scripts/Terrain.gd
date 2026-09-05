# Heightmap terrain, water and the procedural ground textures.
#
# The server's world is 2D and stays 2D. Everything here is render-only: height
# never travels over the wire, never reaches a collision check, and the server
# would behave identically if this file did not exist. What it buys is that the
# map explains itself -- the rock cluster is a mound, the river is a channel,
# the safezone is a clearing -- because `cmd/mapgen` generates the heights from
# the same landmark constants that carve the collision grid.
#
# One source of truth for the ground: the GPU displaces vertices from the height
# texture and height_at() samples the same float array, so a character stands on
# exactly the surface that is drawn.
extends Node3D

# One asset per map, named the way mapgen writes them. A warp loads a different
# one, so the path cannot be a constant.
const HEIGHT_DIR := "res://assets/maps"

static func height_path(map_id: int) -> String:
	return "%s/map%02d.height" % [HEIGHT_DIR, map_id]

# Mirrors HeightFileMagic / HeightFileVersion in server/cmd/mapgen/heightmap.go.
# A stale asset must fail loudly: silently rendering the wrong terrain would put
# every entity at the wrong height with nothing on screen to say why.
const HEIGHT_MAGIC := "MMOHGT"
const HEIGHT_VERSION := 1
const HEIGHT_HEADER_SIZE := 32

# How far the terrain mesh subdivides. One quad per tile would be 512x512 for
# map01; the mesh is static and drawn in one call, so this is cheap, but it is a
# constant rather than the map size so an enormous map cannot melt the client.
const MAX_SUBDIVISIONS := 511

# Which map this terrain was loaded for. A warp builds a new Terrain; this is
# what lets a test prove the old one was dropped rather than reused.
var map_id_loaded := 0
var width := 0
var height := 0
var tile_size := 1.0
var water_level := -0.75
var min_height := 0.0
var max_height := 0.0

# The raw samples, row major, `y * width + x`. Kept on the CPU because entity
# placement, the camera and click-to-move all need to ask about a point without
# reading back from the GPU.
var _heights := PackedFloat32Array()
var _height_tex: ImageTexture = null
var _ready_ok := false


# load_for returns true when a heightmap was found that matches the map the
# server put us on. A false return is not fatal: World falls back to flat ground
# and everything still plays, which is the right trade for a missing asset.
func load_for(map_id: int, map_w: int, map_h: int, tile: float) -> bool:
	var path := height_path(map_id)
	var f := FileAccess.open(path, FileAccess.READ)
	if f == null:
		push_warning("Terrain: %s is missing -- run `make seed`. Falling back to flat ground." % path)
		return false

	var raw := f.get_buffer(f.get_length())
	f.close()
	if raw.size() < HEIGHT_HEADER_SIZE:
		push_warning("Terrain: %s is truncated (%d bytes)" % [path, raw.size()])
		return false
	if raw.slice(0, 6).get_string_from_ascii() != HEIGHT_MAGIC:
		push_warning("Terrain: %s has the wrong magic" % path)
		return false

	var head := StreamPeerBuffer.new()
	head.big_endian = false
	head.data_array = raw.slice(8, HEIGHT_HEADER_SIZE)
	var version := head.get_u16()
	if version != HEIGHT_VERSION:
		push_warning("Terrain: %s is version %d, this client expects %d -- run `make seed`"
			% [path, version, HEIGHT_VERSION])
		return false
	var file_map_id := head.get_u16()
	map_id_loaded = file_map_id
	width = head.get_u16()
	height = head.get_u16()
	tile_size = head.get_float()
	min_height = head.get_float()
	max_height = head.get_float()
	water_level = head.get_float()

	# The heightmap is a shipped asset and the map is the server's; they can
	# drift. Drawing terrain for the wrong map is worse than drawing none.
	if file_map_id != map_id or width != map_w or height != map_h:
		push_warning("Terrain: %s is map %d at %dx%d but the server put us on map %d at %dx%d"
			% [path, file_map_id, width, height, map_id, map_w, map_h])
		return false
	if not is_equal_approx(tile_size, tile):
		push_warning("Terrain: %s has tile size %f, the server says %f" % [path, tile_size, tile])
		return false

	var want := width * height * 4
	if raw.size() - HEIGHT_HEADER_SIZE != want:
		push_warning("Terrain: %s has %d sample bytes for a %dx%d map, want %d"
			% [path, raw.size() - HEIGHT_HEADER_SIZE, width, height, want])
		return false

	_heights = raw.slice(HEIGHT_HEADER_SIZE).to_float32_array()
	_ready_ok = true
	return true


func is_ready() -> bool:
	return _ready_ok


# height_at samples the terrain at a world position, bilinearly, in the server's
# 2D coordinates. Out of bounds clamps rather than failing: an entity a fraction
# past the edge should sit on the edge, not fall through the world.
func height_at(x: float, y: float) -> float:
	if not _ready_ok:
		return 0.0
	var fx: float = clampf(x / tile_size - 0.5, 0.0, float(width - 1))
	var fy: float = clampf(y / tile_size - 0.5, 0.0, float(height - 1))
	var x0 := int(fx)
	var y0 := int(fy)
	var x1: int = mini(x0 + 1, width - 1)
	var y1: int = mini(y0 + 1, height - 1)
	var tx := fx - float(x0)
	var ty := fy - float(y0)

	var h00 := _heights[y0 * width + x0]
	var h10 := _heights[y0 * width + x1]
	var h01 := _heights[y1 * width + x0]
	var h11 := _heights[y1 * width + x1]
	return lerpf(lerpf(h00, h10, tx), lerpf(h01, h11, tx), ty)


# raycast_ground marches a ray until it crosses the terrain, and returns the 2D
# world position of the crossing or null when it never does.
#
# A physics HeightMapShape3D would be the obvious alternative; it would mean a
# 262k-vertex collision shape existing only so the mouse can be projected onto
# ground the CPU can already sample directly.
func raycast_ground(origin: Vector3, dir: Vector3, max_distance: float = 400.0):
	if not _ready_ok:
		# Flat ground: solve for the plane analytically.
		if absf(dir.y) < 0.0001:
			return null
		var t := -origin.y / dir.y
		if t <= 0.0:
			return null
		var flat := origin + dir * t
		return Vector2(flat.x, flat.z)

	var step: float = maxf(tile_size * 0.5, 0.25)
	var travelled := step
	var prev := origin
	var prev_above := origin.y - height_at(origin.x, origin.z)
	while travelled < max_distance:
		var p := origin + dir * travelled
		var above := p.y - height_at(p.x, p.z)
		if above <= 0.0:
			# Crossed. One linear interpolation between the last two samples is
			# accurate to well inside a tile, which is all a click needs.
			var f: float = 0.0 if is_equal_approx(prev_above, above) else prev_above / (prev_above - above)
			var hit: Vector3 = prev.lerp(p, clampf(f, 0.0, 1.0))
			return Vector2(hit.x, hit.z)
		prev = p
		prev_above = above
		travelled += step
	return null


# build creates the mesh, the water plane and the materials. Split from load_for
# so a caller can validate the asset before committing to any scene nodes.
func build(attrs: PackedByteArray) -> void:
	if not _ready_ok:
		return
	_height_tex = _make_height_texture()
	_build_mesh(_height_tex, _make_splat_texture(attrs))
	_build_water()


# height_texture is shared with the debug tile overlay, so the grid lines are
# displaced by exactly the same samples the terrain is and lie on the hills
# instead of slicing through them.
func height_texture() -> ImageTexture:
	return _height_tex


func _make_height_texture() -> ImageTexture:
	# FORMAT_RF is a single 32-bit float per texel, which is exactly the file's
	# layout -- no repacking, and no precision lost to an 8-bit intermediate.
	var img := Image.create_from_data(width, height, false, Image.FORMAT_RF, _heights.to_byte_array())
	return ImageTexture.create_from_image(img)


# _make_splat_texture turns the collision grid into a control map: R blocked,
# G water, B safezone. The same buffer the pathfinder uses, so what the terrain
# draws and what the client will walk through cannot disagree.
func _make_splat_texture(attrs: PackedByteArray) -> ImageTexture:
	var px := PackedByteArray()
	px.resize(width * height * 3)
	if attrs.size() == width * height:
		for i in attrs.size():
			var a := attrs[i]
			px[i * 3] = 255 if (a & Packets.TILE_ATTR_BLOCKED) else 0
			px[i * 3 + 1] = 255 if (a & Packets.TILE_ATTR_WATER) else 0
			px[i * 3 + 2] = 255 if (a & Packets.TILE_ATTR_SAFEZONE) else 0
	var img := Image.create_from_data(width, height, false, Image.FORMAT_RGB8, px)
	return ImageTexture.create_from_image(img)


func _build_mesh(height_tex: ImageTexture, splat_tex: ImageTexture) -> void:
	var extent := Vector2(width * tile_size, height * tile_size)

	var plane := PlaneMesh.new()
	plane.size = extent
	plane.subdivide_width = mini(width - 1, MAX_SUBDIVISIONS)
	plane.subdivide_depth = mini(height - 1, MAX_SUBDIVISIONS)

	var mat := ShaderMaterial.new()
	mat.shader = load("res://shaders/terrain.gdshader")
	mat.set_shader_parameter("height_tex", height_tex)
	mat.set_shader_parameter("splat_tex", splat_tex)
	# The two stops of each ramp are far apart on purpose. A narrow range reads
	# as a flat vertex colour from the orbit camera's height -- the noise is
	# there, but nothing about the image says so.
	mat.set_shader_parameter("grass_tex", _ground_texture(Color(0.13, 0.22, 0.08), Color(0.41, 0.55, 0.22), 0.045))
	mat.set_shader_parameter("dirt_tex", _ground_texture(Color(0.19, 0.14, 0.08), Color(0.52, 0.40, 0.25), 0.06))
	mat.set_shader_parameter("rock_tex", _ground_texture(Color(0.19, 0.19, 0.20), Color(0.56, 0.55, 0.53), 0.10))
	mat.set_shader_parameter("sand_tex", _ground_texture(Color(0.42, 0.36, 0.23), Color(0.76, 0.70, 0.51), 0.05))
	mat.set_shader_parameter("map_extent", extent)
	mat.set_shader_parameter("tile_size", tile_size)
	mat.set_shader_parameter("texel", Vector2(1.0 / float(width), 1.0 / float(height)))
	mat.set_shader_parameter("water_level", water_level)

	var mi := MeshInstance3D.new()
	mi.name = "TerrainMesh"
	mi.mesh = plane
	mi.material_override = mat
	# PlaneMesh is centred on its origin; the server's grid starts at (0, 0).
	mi.position = Vector3(extent.x * 0.5, 0.0, extent.y * 0.5)
	# The AABB is computed from the *undisplaced* mesh, which is flat. Without
	# this the whole terrain is frustum-culled out of existence the moment the
	# camera looks along it.
	mi.custom_aabb = AABB(
		Vector3(-extent.x * 0.5, min_height - 1.0, -extent.y * 0.5),
		Vector3(extent.x, (max_height - min_height) + 2.0, extent.y))
	mi.cast_shadow = GeometryInstance3D.SHADOW_CASTING_SETTING_ON
	add_child(mi)


func _build_water() -> void:
	var extent := Vector2(width * tile_size, height * tile_size)
	var plane := PlaneMesh.new()
	plane.size = extent

	var mat := ShaderMaterial.new()
	mat.shader = load("res://shaders/water.gdshader")
	mat.set_shader_parameter("wave_tex", _noise_texture(0.9, 4, 1337))

	var mi := MeshInstance3D.new()
	mi.name = "Water"
	mi.mesh = plane
	mi.material_override = mat
	mi.position = Vector3(extent.x * 0.5, water_level, extent.y * 0.5)
	mi.cast_shadow = GeometryInstance3D.SHADOW_CASTING_SETTING_OFF
	add_child(mi)


# _ground_texture builds one splat layer from noise and a two-stop gradient.
# The client ships no textures -- see the metin stone and the level-up chime for
# the same decision -- so the ground is generated at load rather than authored.
func _ground_texture(low: Color, high: Color, frequency: float) -> NoiseTexture2D:
	var ramp := Gradient.new()
	ramp.set_color(0, low)
	ramp.set_color(1, high)

	var tex := _noise_texture(frequency, 4, 0)
	tex.color_ramp = ramp
	return tex


func _noise_texture(frequency: float, octaves: int, seed_value: int) -> NoiseTexture2D:
	var noise := FastNoiseLite.new()
	noise.noise_type = FastNoiseLite.TYPE_SIMPLEX_SMOOTH
	noise.frequency = frequency
	noise.fractal_octaves = octaves
	noise.seed = seed_value

	var tex := NoiseTexture2D.new()
	tex.width = 256
	tex.height = 256
	# Seamless, because these tile across the whole map: a visible seam every
	# 256 texels would draw a grid on the ground.
	tex.seamless = true
	tex.noise = noise
	return tex
