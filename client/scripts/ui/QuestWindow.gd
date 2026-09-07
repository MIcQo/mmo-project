# Quest log window showing active and completed quests with live objective tracking.
extends GameWindow

@onready var _active_list: VBoxContainer = $Body/Box/ActiveScroll/ActiveList
@onready var _completed_list: VBoxContainer = $Body/Box/CompletedScroll/CompletedList

# quest_id -> { "id": int, "state": int, "progress": int, "target_count": int }
var _quests: Dictionary = {}


func _window_ready() -> void:
	pass


func set_quests(quests: Array) -> void:
	_quests.clear()
	for q in quests:
		_quests[q.quest_id] = {
			"id": q.quest_id,
			"state": q.state,
			"progress": q.progress,
			"target_count": q.target_count,
		}
	_refresh()


func update_quest(quest_id: int, state: int, progress: int, target_count: int) -> void:
	if state == 0:
		_quests.erase(quest_id)
	else:
		_quests[quest_id] = {
			"id": quest_id,
			"state": state,
			"progress": progress,
			"target_count": target_count,
		}
	_refresh()


func _refresh() -> void:
	for c in _active_list.get_children():
		c.queue_free()
	for c in _completed_list.get_children():
		c.queue_free()

	var active_count := 0
	var completed_count := 0

	var ids := _quests.keys()
	ids.sort()

	for qid in ids:
		var q: Dictionary = _quests[qid]
		var title: String = _quest_title(qid)

		if q.state == 1: # Active
			active_count += 1
			var row := HBoxContainer.new()
			var lbl := Label.new()
			lbl.add_theme_font_size_override("font_size", 10)
			if q.target_count > 0:
				lbl.text = "%s: %d / %d" % [title, q.progress, q.target_count]
			else:
				lbl.text = title
			row.add_child(lbl)
			_active_list.add_child(row)
		elif q.state == 2: # Completed
			completed_count += 1
			var row := HBoxContainer.new()
			var lbl := Label.new()
			lbl.add_theme_font_size_override("font_size", 9)
			lbl.add_theme_color_override("font_color", Color(0.7, 0.7, 0.7, 1))
			lbl.text = "✓ %s" % title
			row.add_child(lbl)
			_completed_list.add_child(row)

	if active_count == 0:
		var lbl := Label.new()
		lbl.add_theme_font_size_override("font_size", 9)
		lbl.add_theme_color_override("font_color", Color(0.5, 0.5, 0.5, 1))
		lbl.text = "No active quests."
		_active_list.add_child(lbl)

	if completed_count == 0:
		var lbl := Label.new()
		lbl.add_theme_font_size_override("font_size", 9)
		lbl.add_theme_color_override("font_color", Color(0.5, 0.5, 0.5, 1))
		lbl.text = "No completed quests."
		_completed_list.add_child(lbl)


func _quest_title(quest_id: int) -> String:
	match quest_id:
		1: return "Welcome to the Realm"
		2: return "Wild Dog Hunt"
		3: return "Biologist Chaegirab's Study"
		4: return "The Steed Trial"
		_: return "Quest #%d" % quest_id
