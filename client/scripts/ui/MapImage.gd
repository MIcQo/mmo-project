# Turning the server's collision grid into a picture of the map.
#
# Shared by the radar and the big map, which draw the same world at different
# scales: the radar crops a window around the player, the big map shows the
# whole thing. Both read the grid the client already received for pathfinding,
# which is what makes the map a player reads and the map they can walk on
# literally the same bytes -- the river drawn here is the river that stops them.
class_name MapImage
extends RefCounted

const COLOR_OPEN := Color(0.24, 0.31, 0.20)
const COLOR_BLOCKED := Color(0.16, 0.14, 0.13)
const COLOR_WATER := Color(0.16, 0.30, 0.44)
const COLOR_SAFEZONE := Color(0.24, 0.40, 0.26)

const BLIP_PLAYER := Color(1.0, 0.92, 0.55)
const BLIP_MOB := Color(0.85, 0.28, 0.22)
const BLIP_METIN := Color(0.72, 0.35, 0.85)
const BLIP_GROUND := Color(0.95, 0.85, 0.30)
const BLIP_OTHER := Color(0.45, 0.75, 0.95)


# render draws the whole grid once. It is deliberately not called per frame:
# a 512x512 map is 262144 pixel writes, and both callers work from a crop or a
# stamped copy of this rather than redrawing it.
static func render(attrs: PackedByteArray, width: int, height: int) -> Image:
	if attrs.size() != width * height or width <= 0 or height <= 0:
		return null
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
	return Image.create_from_data(width, height, false, Image.FORMAT_RGB8, px)


static func blip_color(kind: int) -> Color:
	match kind:
		Packets.ENTITY_KIND_MOB:
			return BLIP_MOB
		Packets.ENTITY_KIND_METIN:
			return BLIP_METIN
		Packets.ENTITY_KIND_GROUND:
			return BLIP_GROUND
		_:
			return BLIP_OTHER


# stamp marks a position with a small square. Bounds-checked per pixel, because
# a blip near the edge of a crop is half outside it.
static func stamp(image: Image, cx: int, cy: int, color: Color, radius: int = 1) -> void:
	for dy in range(-radius, radius + 1):
		for dx in range(-radius, radius + 1):
			var x := cx + dx
			var y := cy + dy
			if x >= 0 and y >= 0 and x < image.get_width() and y < image.get_height():
				image.set_pixel(x, y, color)
