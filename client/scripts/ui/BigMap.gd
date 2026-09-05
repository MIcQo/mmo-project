# The big map: element 7 in Metin2's HUD, opened with M.
#
# The whole world at once, where the radar shows a window around the player.
# Both draw the same thing from the same bytes -- the collision grid the server
# sent for pathfinding -- through MapImage, so the big map cannot disagree with
# the radar about where the river is.
#
# The reference's map is scrollable and carries NPC, group-member and guild-land
# markers, and a teleport function. This one fits the map in the window and
# marks the player: there are no NPCs yet (Phase 4e), no group (Phase 7), and a
# 512x512 map fits at one pixel per tile with room to spare.
#
# The window frame, its title bar and its close button come from GameWindow.
extends GameWindow

@onready var _view: TextureRect = $Body/Box/View
@onready var _footer: Label = $Body/Box/Footer

var _full: Image = null
var _marked: Image = null
var _texture: ImageTexture = null
var _width := 0
var _height := 0


func build(attrs: PackedByteArray, width: int, height: int) -> void:
	_full = MapImage.render(attrs, width, height)
	_width = width
	_height = height
	_texture = null


func has_map() -> bool:
	return _full != null


# mark redraws the player's position onto a copy of the rendered map.
#
# A copy, because stamping into _full would leave a trail of every position the
# player has ever occupied -- the map is rendered once and would accumulate
# marks forever.
func mark(position: Vector2, map_label: String) -> void:
	if _full == null:
		return
	_marked = _full.duplicate()
	# Three pixels at map scale, so the player is findable on a 512-wide image
	# without covering the ground they are standing on.
	MapImage.stamp(_marked, int(position.x), int(position.y), MapImage.BLIP_PLAYER, 2)

	if _texture == null:
		_texture = ImageTexture.create_from_image(_marked)
		_view.texture = _texture
	else:
		_texture.update(_marked)

	_footer.text = "%s   %d, %d" % [map_label, int(position.x), int(position.y)]
