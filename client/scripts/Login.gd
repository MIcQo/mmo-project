# Login and account creation.
extends Control

var _host: LineEdit
var _user: LineEdit
var _pass: LineEdit
var _status: Label
var _buttons: HBoxContainer


func _init() -> void:
	set_anchors_preset(Control.PRESET_FULL_RECT)


func _ready() -> void:
	var panel := PanelContainer.new()
	panel.set_anchors_preset(Control.PRESET_CENTER)
	panel.position = Vector2(-180, -140)
	panel.custom_minimum_size = Vector2(360, 280)
	add_child(panel)

	var box := VBoxContainer.new()
	box.add_theme_constant_override("separation", 8)
	panel.add_child(box)

	var title := Label.new()
	title.text = "MMO Client"
	title.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	box.add_child(title)

	_host = _labelled_field(box, "Server", "127.0.0.1:7777")
	_user = _labelled_field(box, "Username", "")
	_pass = _labelled_field(box, "Password", "")
	_pass.secret = true

	_buttons = HBoxContainer.new()
	_buttons.alignment = BoxContainer.ALIGNMENT_CENTER
	box.add_child(_buttons)

	var login_btn := Button.new()
	login_btn.text = "Log in"
	login_btn.pressed.connect(_on_login_pressed)
	_buttons.add_child(login_btn)

	var register_btn := Button.new()
	register_btn.text = "Create account"
	register_btn.pressed.connect(_on_register_pressed)
	_buttons.add_child(register_btn)

	_status = Label.new()
	_status.autowrap_mode = TextServer.AUTOWRAP_WORD_SMART
	_status.custom_minimum_size = Vector2(340, 40)
	_status.horizontal_alignment = HORIZONTAL_ALIGNMENT_CENTER
	box.add_child(_status)

	# Autologin exists so the client can be smoke-tested headlessly against a
	# real server, and so repeated manual testing does not mean retyping
	# credentials dozens of times.
	var auto_user := OS.get_environment("MMO_AUTOLOGIN_USER")
	var auto_pass := OS.get_environment("MMO_AUTOLOGIN_PASS")
	var auto_host := OS.get_environment("MMO_AUTOLOGIN_HOST")
	if auto_host != "":
		_host.text = auto_host
	if auto_user != "" and auto_pass != "":
		_user.text = auto_user
		_pass.text = auto_pass
		_autologin = OS.get_environment("MMO_AUTOLOGIN_REGISTER") == "1"
		call_deferred("_start_autologin")

	Net.connected.connect(_on_connected)
	Net.connection_failed.connect(_on_connection_failed)
	Net.login_result.connect(_on_login_result)
	Net.create_account_result.connect(_on_create_account_result)

	_user.grab_focus()


func _labelled_field(parent: VBoxContainer, label_text: String, value: String) -> LineEdit:
	var row := HBoxContainer.new()
	parent.add_child(row)
	var label := Label.new()
	label.text = label_text
	label.custom_minimum_size = Vector2(90, 0)
	row.add_child(label)
	var edit := LineEdit.new()
	edit.text = value
	edit.custom_minimum_size = Vector2(220, 0)
	edit.text_submitted.connect(func(_t): _on_login_pressed())
	row.add_child(edit)
	return edit


# _pending is what to do once the socket is up: connect and log in are separate
# steps, but the user pressed one button.
var _pending := ""

# _autologin means "create the account first, then sign in", for a fresh server.
var _autologin := false


func _start_autologin() -> void:
	if _autologin:
		_on_register_pressed()
	else:
		_on_login_pressed()


func _on_login_pressed() -> void:
	_pending = "login"
	_begin()


func _on_register_pressed() -> void:
	_pending = "register"
	_begin()


func _begin() -> void:
	if _user.text.strip_edges() == "" or _pass.text == "":
		_status.text = "Enter a username and password."
		return
	_set_busy(true)
	if Net.is_online():
		_send_pending()
		return
	var parts := _host.text.split(":")
	var host := parts[0]
	var port := Net.DEFAULT_PORT
	if parts.size() > 1:
		port = int(parts[1])
	_status.text = "Connecting to %s:%d..." % [host, port]
	Net.connect_to_server(host, port)


func _on_connected() -> void:
	_status.text = "Connected."
	_send_pending()


func _send_pending() -> void:
	if _pending == "register":
		var pkt := Packets.CreateAccount.new()
		pkt.username = _user.text.strip_edges()
		pkt.password = _pass.text
		Net.send(pkt)
		_status.text = "Creating account..."
	else:
		var pkt := Packets.Login.new()
		pkt.username = _user.text.strip_edges()
		pkt.password = _pass.text
		Net.send(pkt)
		_status.text = "Signing in..."


func _on_connection_failed(reason: String) -> void:
	_set_busy(false)
	_status.text = "Could not connect: %s" % reason


func _on_create_account_result(ok: bool, reason: String) -> void:
	_set_busy(false)
	if ok:
		_status.text = "Account created. Press Log in."
	else:
		_status.text = reason
	if _autologin:
		_autologin = false
		_on_login_pressed()


func _on_login_result(ok: bool, reason: String, _token: String) -> void:
	_set_busy(false)
	if not ok:
		_status.text = reason
		return
	# The server pushes the character list immediately after a successful login,
	# so CharSelect will already have it by the time it is listening.
	get_parent().show_char_select()


func _set_busy(busy: bool) -> void:
	for child in _buttons.get_children():
		(child as Button).disabled = busy
