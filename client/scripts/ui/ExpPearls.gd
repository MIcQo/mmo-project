# Experience, element 15 on the official reference.
#
# Not a bar. The reference shows a row of round gauges beside the vitals that
# fill left to right as the level progresses -- in the screenshot two are gold
# and two are dark, a character about half way. Each pearl is a quarter of the
# level.
#
# The level number is not on them; it lives in the character window, which is
# where the reference puts it.
extends HBoxContainer

const PearlShader := preload("res://shaders/pearl.gdshader")
const PEARL_SIZE := 26.0

var _pearls: Array[ShaderMaterial] = []


func _ready() -> void:
	add_theme_constant_override("separation", 2)
	for i in LayoutSpec.EXP_PEARLS:
		var mat := ShaderMaterial.new()
		mat.shader = PearlShader
		mat.set_shader_parameter("fill", 0.0)

		var pearl := ColorRect.new()
		pearl.name = "Pearl%d" % (i + 1)
		pearl.custom_minimum_size = Vector2(PEARL_SIZE, PEARL_SIZE)
		pearl.material = mat
		pearl.mouse_filter = Control.MOUSE_FILTER_IGNORE
		add_child(pearl)
		_pearls.append(mat)


# set_progress spreads a fraction of the level across the row: full pearls to
# the left, one partially lit, the rest dark.
func set_progress(exp_now: int, exp_next: int) -> void:
	var fraction := 0.0 if exp_next <= 0 else clampf(float(exp_now) / float(exp_next), 0.0, 1.0)
	var per_pearl := 1.0 / float(_pearls.size())
	for i in _pearls.size():
		var lower := float(i) * per_pearl
		_pearls[i].set_shader_parameter("fill", clampf((fraction - lower) / per_pearl, 0.0, 1.0))


# At the level cap there is no next level to progress towards, and an empty row
# would read as "no experience" rather than "done".
func set_capped() -> void:
	for mat in _pearls:
		mat.set_shader_parameter("fill", 1.0)
