# The minimap, drawn from the collision grid the server already sent.
#
# The grid arrived for pathfinding; this is the second thing it pays for. It
# means the map a player reads and the map they can walk on are literally the
# same bytes, so the river on the minimap is the river that stops them.
extends TextureRect

# How much of the map is visible around the player, in tiles. Metin2's minimap
# is a local window, not the whole world -- at 512x512 the whole world would put
# the player inside a single pixel.
const VIEW_TILES := 96

const COLOR_OPEN := Color(0.24, 0.31, 0.20)
const COLOR_BLOCKED := Color(0.16, 0.14, 0.13)
const COLOR_WATER := Color(0.16, 0.30, 0.44)
const COLOR_SAFEZONE := Color(0.24, 0.40, 0.26)

const BLIP_PLAYER := Color(1.0, 0.92, 0.55)
const BLIP_MOB := Color(0.85, 0.28, 0.22)
const BLIP_METIN := Color(0.72, 0.35, 0.85)
const BLIP_GROUND := Color(0.95, 0.85, 0.30)
const BLIP_OTHER := Color(0.45, 0.75, 0.95)

var _full: Image = null
var _view := Image.new()
var _view_texture: ImageTexture = null
var _centre := Vector2.ZERO
# entity id -> {pos: Vector2, kind: int}. Rebuilt by World each frame it moves,
# and drawn over the terrain image rather than into it.
var _blips := {}


# build renders the whole map into an Image once. Rebuilding it per frame would
# be 262144 pixel writes at 60 Hz; the window is a crop of this.
func build(attrs: PackedByteArray, width: int, height: int) -> void:
	if attrs.size() != width * height or width <= 0 or height <= 0:
		return
	var px := PackedByteArray()
	px.resize(width * height * 3)
	for i in attrs.size():
		var a := attrs[i]
		var c := COLOR_OPEN
		if a & Packets.TILE_ATTR_SAFEZONE:
			c = COLOR_SAFEZONE
		if a & Packets.TILE_ATTR_WATER:
			c = COLOR_WATER
		if a & Packets.TILE_ATTR_BLOCKED:
			c = COLOR_BLOCKED
		px[i * 3] = int(c.r * 255.0)
		px[i * 3 + 1] = int(c.g * 255.0)
		px[i * 3 + 2] = int(c.b * 255.0)
	_full = Image.create_from_data(width, height, false, Image.FORMAT_RGB8, px)


func has_map() -> bool:
	return _full != null


# update crops the window around the player and stamps the blips into it.
func update_view(centre: Vector2, blips: Dictionary) -> void:
	if _full == null:
		return
	_centre = centre
	_blips = blips

	var half := VIEW_TILES / 2
	var x0: int = clampi(int(centre.x) - half, 0, maxi(_full.get_width() - VIEW_TILES, 0))
	var y0: int = clampi(int(centre.y) - half, 0, maxi(_full.get_height() - VIEW_TILES, 0))
	var w: int = mini(VIEW_TILES, _full.get_width())
	var h: int = mini(VIEW_TILES, _full.get_height())

	_view = _full.get_region(Rect2i(x0, y0, w, h))
	for id in _blips:
		var blip = _blips[id]
		_stamp(int(blip.pos.x) - x0, int(blip.pos.y) - y0, _blip_color(blip.kind), w, h)
	# The player last, so nothing can cover it.
	_stamp(int(centre.x) - x0, int(centre.y) - y0, BLIP_PLAYER, w, h, 2)

	if _view_texture == null:
		_view_texture = ImageTexture.create_from_image(_view)
		texture = _view_texture
	else:
		_view_texture.update(_view)


func _blip_color(kind: int) -> Color:
	match kind:
		Packets.ENTITY_KIND_MOB:
			return BLIP_MOB
		Packets.ENTITY_KIND_METIN:
			return BLIP_METIN
		Packets.ENTITY_KIND_GROUND:
			return BLIP_GROUND
		_:
			return BLIP_OTHER


func _stamp(cx: int, cy: int, color: Color, w: int, h: int, radius: int = 1) -> void:
	for dy in range(-radius, radius + 1):
		for dx in range(-radius, radius + 1):
			var x := cx + dx
			var y := cy + dy
			if x >= 0 and y >= 0 and x < w and y < h:
				_view.set_pixel(x, y, color)
