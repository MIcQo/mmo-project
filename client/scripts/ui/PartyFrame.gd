# The party frame shows member names and HP bars when the local player is in a
# party. It updates from NetClient.party_updated and hides itself when the party
# is empty or has only the local player.
extends PanelContainer

const MAX_PARTY := 8

@onready var _members: VBoxContainer = $Members

var _rows: Array = []


func _ready() -> void:
	for i in MAX_PARTY:
		var row := HBoxContainer.new()
		row.add_theme_constant_override("separation", 4)

		var label := Label.new()
		label.custom_minimum_size = Vector2(70, 0)
		label.add_theme_font_size_override("font_size", 10)
		label.clip_text = true
		row.add_child(label)

		var bar := ProgressBar.new()
		bar.custom_minimum_size = Vector2(60, 8)
		bar.max_value = 1.0
		bar.value = 1.0
		bar.show_percentage = false
		var fill := StyleBoxFlat.new()
		fill.bg_color = Color(0.74, 0.16, 0.14)
		bar.add_theme_stylebox_override("fill", fill)
		row.add_child(bar)

		row.visible = false
		_members.add_child(row)
		_rows.append({"row": row, "label": label, "bar": bar})

	visible = false


func update_party(leader_id: int, members: Array) -> void:
	if members.size() <= 1:
		visible = false
		for entry in _rows:
			entry.row.visible = false
		return

	visible = true
	for i in MAX_PARTY:
		var entry = _rows[i]
		if i < members.size():
			var m = members[i]
			var prefix := "★ " if m.id == leader_id else ""
			entry.label.text = prefix + m.name
			var ratio := 1.0 if m.max_hp <= 0 else float(m.hp) / float(m.max_hp)
			entry.bar.value = ratio
			entry.row.visible = true
		else:
			entry.row.visible = false
