# Autoloaded singleton owning the connection to the game server.
#
# Frames are length-prefixed (see schema/packets.yaml); this script reassembles
# them from the stream and emits one signal per packet type. Packets.gd is
# generated from the same schema as the server's codec, so the two cannot drift.
#
# The transport is TLS over TCP, and the server has no plaintext mode -- the
# login exchange carries a password. That makes the connection a two-stage
# affair: the TCP peer connects, then a StreamPeerTLS is layered over it and
# handshakes. Everything after the wrap reads and writes the TLS peer; touching
# the TCP peer directly would bypass encryption and would not frame correctly.
extends Node

signal connected
signal connection_failed(reason: String)
signal disconnected

signal create_account_result(ok: bool, reason: String)
signal login_result(ok: bool, reason: String, token: String)
signal char_list(chars: Array)
signal create_character_result(ok: bool, reason: String)

signal entered_world(pkt)
signal entity_spawned(pkt)
signal entity_despawned(id: int)
signal entity_moved(pkt)
signal move_corrected(pkt)
signal entity_weapon_changed(id: int, weapon: int)
signal entity_damaged(pkt)
signal entity_died(id: int)
signal entity_invisible(id: int, invisible: bool)
signal exp_gained(amount: int, total: int)
signal level_up(id: int, level: int)
signal entity_vitals(pkt)
signal status_updated(pkt)

signal ground_item_spawned(pkt)
signal ground_item_removed(ground_id: int)
signal inventory_received(slots: Array)
signal item_added(pkt)

signal server_error(code: int, message: String)
signal latency_updated(rtt_ms: int)

const DEFAULT_HOST := "127.0.0.1"
const DEFAULT_PORT := 7777

const HEADER_SIZE := 4
const MAX_FRAME_SIZE := 8192

# A development server mints its own certificate at boot, so there is no chain
# to validate it against. Point MMO_TLS_CERT at a real keypair and set this
# false before anything faces the internet.
const TLS_SKIP_VERIFY := true

# The server drops connections idle for 60s. A standing player sends nothing, so
# a heartbeat well inside that window is what keeps them online -- and it gives
# us round-trip time for free.
const PING_INTERVAL := 10.0

var _tcp := StreamPeerTCP.new()
var _tls := StreamPeerTLS.new()
var _host := DEFAULT_HOST
# _wrapped tracks whether the TLS layer has been attached to the TCP peer yet.
# Until it is, the TCP status is the only thing worth polling.
var _wrapped := false
# _was_connected distinguishes "the handshake never completed" from "the server
# hung up on an established session". Both arrive as STATUS_ERROR, and the UI
# needs to tell a login failure apart from a dropped connection.
var _was_connected := false
var _rx := PackedByteArray()
var _tls_status := StreamPeerTLS.STATUS_DISCONNECTED
var _ping_accum := 0.0

var rtt_ms := 0
var self_entity_id := 0


func connect_to_server(host: String = DEFAULT_HOST, port: int = DEFAULT_PORT) -> void:
	_rx.clear()
	_wrapped = false
	_was_connected = false
	_tls_status = StreamPeerTLS.STATUS_DISCONNECTED
	_host = host
	_tcp = StreamPeerTCP.new()
	_tls = StreamPeerTLS.new()
	var err := _tcp.connect_to_host(host, port)
	if err != OK:
		connection_failed.emit("could not reach %s:%d" % [host, port])
		return
	_tcp.set_no_delay(true)


func disconnect_from_server() -> void:
	if _wrapped:
		_tls.disconnect_from_stream()
	if _tcp.get_status() != StreamPeerTCP.STATUS_NONE:
		_tcp.disconnect_from_host()
	_wrapped = false
	_was_connected = false
	_tls_status = StreamPeerTLS.STATUS_DISCONNECTED
	self_entity_id = 0


func is_online() -> bool:
	return _wrapped and _tls.get_status() == StreamPeerTLS.STATUS_CONNECTED


func send(pkt) -> void:
	if not is_online():
		return
	var body := StreamPeerBuffer.new()
	body.big_endian = false
	pkt.encode(body)
	var payload := body.data_array

	if payload.size() > MAX_FRAME_SIZE:
		push_error("NetClient: refusing to send an oversize packet (%d bytes)" % payload.size())
		return

	var frame := StreamPeerBuffer.new()
	frame.big_endian = false
	frame.put_u16(payload.size())
	frame.put_u16(pkt.opcode())
	if payload.size() > 0:
		frame.put_data(payload)
	_tls.put_data(frame.data_array)


func _process(delta: float) -> void:
	if not _wrapped:
		_poll_tcp()
		if not _wrapped:
			return

	# poll() is what advances the handshake and moves bytes; without it the TLS
	# peer never leaves STATUS_HANDSHAKING.
	_tls.poll()
	var status := _tls.get_status()

	if status != _tls_status:
		_tls_status = status
		match status:
			StreamPeerTLS.STATUS_CONNECTED:
				_ping_accum = 0.0
				_was_connected = true
				connected.emit()
			StreamPeerTLS.STATUS_ERROR:
				if _was_connected:
					disconnected.emit()
				else:
					connection_failed.emit("TLS handshake failed")
			StreamPeerTLS.STATUS_ERROR_HOSTNAME_MISMATCH:
				connection_failed.emit("TLS certificate does not match %s" % _host)
			StreamPeerTLS.STATUS_DISCONNECTED:
				if _was_connected:
					disconnected.emit()

	if status != StreamPeerTLS.STATUS_CONNECTED:
		return

	_read_available()
	_drain_frames()

	_ping_accum += delta
	if _ping_accum >= PING_INTERVAL:
		_ping_accum = 0.0
		var ping := Packets.Ping.new()
		ping.client_time = Time.get_ticks_msec()
		send(ping)


# _poll_tcp drives the TCP half and wraps it in TLS the moment it connects.
func _poll_tcp() -> void:
	_tcp.poll()
	match _tcp.get_status():
		StreamPeerTCP.STATUS_CONNECTED:
			var options := TLSOptions.client_unsafe() if TLS_SKIP_VERIFY else TLSOptions.client()
			if _tls.connect_to_stream(_tcp, _host, options) != OK:
				connection_failed.emit("could not start the TLS handshake")
				_tcp.disconnect_from_host()
				return
			_wrapped = true
		StreamPeerTCP.STATUS_ERROR:
			connection_failed.emit("connection error")
		StreamPeerTCP.STATUS_NONE:
			# Only meaningful once a connection attempt was under way; a fresh
			# peer sits here and connect_to_server has already reported failure.
			pass


func _read_available() -> void:
	var available := _tls.get_available_bytes()
	if available <= 0:
		return
	var res := _tls.get_data(available)
	if res[0] != OK:
		return
	_rx.append_array(res[1])


# _drain_frames pulls every complete frame out of the receive buffer. A partial
# frame is left in place for the next poll.
func _drain_frames() -> void:
	while _rx.size() >= HEADER_SIZE:
		var length := _rx.decode_u16(0)
		var op := _rx.decode_u16(2)

		if length > MAX_FRAME_SIZE:
			push_error("NetClient: server sent an oversize frame (%d); disconnecting" % length)
			disconnect_from_server()
			return
		if _rx.size() < HEADER_SIZE + length:
			return

		var payload := _rx.slice(HEADER_SIZE, HEADER_SIZE + length)
		_rx = _rx.slice(HEADER_SIZE + length)
		_dispatch(op, payload)


func _dispatch(op: int, payload: PackedByteArray) -> void:
	var pkt = Packets.new_by_opcode(op)
	if pkt == null:
		push_warning("NetClient: unknown opcode 0x%04X" % op)
		return

	var r := StreamPeerBuffer.new()
	r.big_endian = false
	r.data_array = payload
	pkt.decode(r)

	match op:
		Packets.OP_CREATE_ACCOUNT_RESULT:
			create_account_result.emit(pkt.ok, pkt.reason)
		Packets.OP_LOGIN_RESULT:
			login_result.emit(pkt.ok, pkt.reason, pkt.token)
		Packets.OP_CHAR_LIST:
			char_list.emit(pkt.chars)
		Packets.OP_CREATE_CHARACTER_RESULT:
			create_character_result.emit(pkt.ok, pkt.reason)
		Packets.OP_ENTER_WORLD:
			self_entity_id = pkt.self_id
			entered_world.emit(pkt)
		Packets.OP_SPAWN:
			entity_spawned.emit(pkt)
		Packets.OP_DESPAWN:
			entity_despawned.emit(pkt.id)
		Packets.OP_ENTITY_MOVE:
			entity_moved.emit(pkt)
		Packets.OP_MOVE_CORRECT:
			move_corrected.emit(pkt)
		Packets.OP_ENTITY_WEAPON:
			entity_weapon_changed.emit(pkt.id, pkt.weapon)
		Packets.OP_DAMAGE:
			entity_damaged.emit(pkt)
		Packets.OP_DIE:
			entity_died.emit(pkt.id)
		Packets.OP_SET_INVISIBLE:
			entity_invisible.emit(pkt.id, pkt.invisible)
		Packets.OP_EXP_GAIN:
			exp_gained.emit(pkt.amount, pkt.total)
		Packets.OP_LEVEL_UP:
			level_up.emit(pkt.id, pkt.level)
		Packets.OP_VITALS_UPDATE:
			entity_vitals.emit(pkt)
		Packets.OP_STATUS_UPDATE:
			status_updated.emit(pkt)
		Packets.OP_GROUND_ITEM_SPAWN:
			ground_item_spawned.emit(pkt)
		Packets.OP_GROUND_ITEM_REMOVE:
			ground_item_removed.emit(pkt.ground_id)
		Packets.OP_INVENTORY:
			inventory_received.emit(pkt.slots)
		Packets.OP_ITEM_ADD:
			item_added.emit(pkt)
		Packets.OP_PONG:
			rtt_ms = Time.get_ticks_msec() - pkt.client_time
			latency_updated.emit(rtt_ms)
		Packets.OP_SERVER_ERROR:
			server_error.emit(pkt.code, pkt.message)
