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
# The radar's + and - step through these, the way Metin2's zoom does. Tiles
# across the window, so a smaller number is closer in.
const ZOOM_STEPS := [48, 72, 96, 144, 208]

const RadarShader := preload("res://shaders/radar.gdshader")


func _ready() -> void:
	# Round, the way Metin2's is. The crop underneath stays square; this masks
	# it and draws the rim.
	var mat := ShaderMaterial.new()
	mat.shader = RadarShader
	material = mat


var _full: Image = null
var _view := Image.new()
var _view_texture: ImageTexture = null
var _centre := Vector2.ZERO
var _zoom := 2   # index into ZOOM_STEPS, starting at VIEW_TILES
# entity id -> {pos: Vector2, kind: int}. Rebuilt by World each frame it moves,
# and drawn over the terrain image rather than into it.
var _blips := {}


# build renders the whole map once, through the shared renderer. The window this
# widget shows is a crop of it, so this is not redone per frame.
func build(attrs: PackedByteArray, width: int, height: int) -> void:
	_full = MapImage.render(attrs, width, height)


func has_map() -> bool:
	return _full != null


# update crops the window around the player and stamps the blips into it.
func update_view(centre: Vector2, blips: Dictionary) -> void:
	if _full == null:
		return
	_centre = centre
	_blips = blips

	var span: int = ZOOM_STEPS[_zoom]
	var half := span / 2
	var x0: int = clampi(int(centre.x) - half, 0, maxi(_full.get_width() - span, 0))
	var y0: int = clampi(int(centre.y) - half, 0, maxi(_full.get_height() - span, 0))
	var w: int = mini(span, _full.get_width())
	var h: int = mini(span, _full.get_height())

	_view = _full.get_region(Rect2i(x0, y0, w, h))
	for id in _blips:
		var blip = _blips[id]
		MapImage.stamp(_view, int(blip.pos.x) - x0, int(blip.pos.y) - y0, MapImage.blip_color(blip.kind))
	# The player last, so nothing can cover it.
	MapImage.stamp(_view, int(centre.x) - x0, int(centre.y) - y0, MapImage.BLIP_PLAYER, 2)

	if _view_texture == null:
		_view_texture = ImageTexture.create_from_image(_view)
		texture = _view_texture
	else:
		_view_texture.update(_view)


# zoom_by steps the radar in or out. The texture is recreated rather than
# updated when the span changes, because ImageTexture.update refuses a different
# size -- which is silent, and leaves the radar frozen at the old zoom.
func zoom_by(delta: int) -> void:
	var next: int = clampi(_zoom + delta, 0, ZOOM_STEPS.size() - 1)
	if next == _zoom:
		return
	_zoom = next
	_view_texture = null
