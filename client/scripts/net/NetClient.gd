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
signal item_removed(window: int, slot: int)
signal gold_updated(gold: int)
signal npc_dialog(pkt)
signal refine_result(pkt)
signal skill_list_received(job: int, skill_points: int, skills: Array)
signal skill_updated(skill_points: int, skill_vnum: int, level: int, mastery: int)
signal skill_effect_received(pkt)
signal cooldown_set(skill_vnum: int, cooldown_ms: int)
signal channel_changed(ok: bool, channel: int, reason: String)
signal dungeon_entered(ok: bool, instance_id: int, reason: String)

signal chat_received(type: int, sender_id: int, sender_name: String, message: String)
signal party_invite_received(inviter_id: int, inviter_name: String)
signal party_updated(leader_id: int, members: Array)
signal trade_request_received(requester_id: int, requester_name: String)
signal trade_started(partner_id: int, partner_name: String)
signal trade_updated(is_partner: bool, gold: int, items: Array)
signal trade_lock_notified(is_partner: bool)
signal trade_accept_notified(is_partner: bool)
signal trade_result_received(code: int, message: String)
signal guild_create_result_received(ok: bool, reason: String, guild_id: int, guild_name: String)
signal guild_invite_received(guild_id: int, guild_name: String, inviter_name: String)
signal guild_info_received(guild_id: int, name: String, level: int, master_id: int, members: Array)
signal open_private_shop_result(ok: bool, reason: String)
signal private_shop_dialog(stall_id: int, title: String, items: Array)

signal pk_mode_changed(char_id: int, pk_mode: int)
signal duel_request_received(requester_id: int, requester_name: String)
signal duel_started(partner_id: int, partner_name: String)
signal duel_ended(winner_id: int, loser_id: int)
signal pvp_flag_updated(id: int, pvp_flag: bool)

signal quest_list_received(quests: Array)
signal quest_updated(quest_id: int, state: int, progress: int, target_count: int)
signal quest_dialog_received(pkt)
signal mount_updated(entity_id: int, mounted: bool, horse_level: int)
signal friend_list_received(friends: Array)
signal block_list_received(blocks: Array)


# Emitted once the whole collision grid has arrived and inflated. Nothing has
# to listen: the grid is state on this singleton, not an event, because it
# arrives before the world scene that would consume it exists. The signal is
# for anything already alive that wants to react, such as a loading screen.
signal map_grid_ready(width: int, height: int)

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

# The zone's collision grid: one attribute byte per tile, row major, indexed
# `y * map_width + x`. Test a tile with the TILE_ATTR_* constants.
#
# This is deliberately state on the autoload rather than a signal payload. The
# server sends it immediately *before* EnterWorld, which is while the client is
# still on the character-select screen -- World.gd does not exist yet, and a
# signal emitted with no listener is thrown away silently. World reads it in
# _ready instead.
#
# Empty until the last chunk lands, and empty again after a disconnect: a stale
# grid from a previous session is worse than none, because pathing would look
# like it worked.
var map_attrs := PackedByteArray()
var map_width := 0
var map_height := 0
var map_id := 0

# Reassembly scratch. _map_stream accumulates the deflate stream across chunks;
# _map_next is the chunk index expected next, so an out-of-order or duplicated
# chunk is dropped rather than silently corrupting the grid.
var _map_stream := PackedByteArray()
var _map_next := 0
var _map_expected := 0
var _map_total_len := 0


func connect_to_server(host: String = DEFAULT_HOST, port: int = DEFAULT_PORT) -> void:
	_rx.clear()
	_clear_map()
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
	_clear_map()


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
		Packets.OP_MAP_DATA:
			_absorb_map_chunk(pkt)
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
		Packets.OP_ITEM_REMOVE:
			item_removed.emit(pkt.window, pkt.slot)
		Packets.OP_GOLD_UPDATE:
			gold_updated.emit(pkt.gold)
		Packets.OP_NPC_DIALOG:
			npc_dialog.emit(pkt)
		Packets.OP_REFINE_RESULT:
			refine_result.emit(pkt)
		Packets.OP_SKILL_LIST:
			skill_list_received.emit(pkt.job, pkt.skill_points, pkt.skills)
		Packets.OP_SKILL_UPDATE:
			skill_updated.emit(pkt.skill_points, pkt.skill_vnum, pkt.level, pkt.mastery)
		Packets.OP_SKILL_EFFECT:
			skill_effect_received.emit(pkt)
		Packets.OP_COOLDOWN_SET:
			cooldown_set.emit(pkt.skill_vnum, pkt.cooldown_ms)
		Packets.OP_CHANGE_CHANNEL_RESULT:
			channel_changed.emit(pkt.ok, pkt.channel, pkt.reason)
		Packets.OP_DUNGEON_ENTER_RESULT:
			dungeon_entered.emit(pkt.ok, pkt.instance_id, pkt.reason)
		Packets.OP_CHAT_BROADCAST:
			chat_received.emit(pkt.type, pkt.sender_id, pkt.sender_name, pkt.message)
		Packets.OP_PARTY_INVITE_REQ:
			party_invite_received.emit(pkt.inviter_id, pkt.inviter_name)
		Packets.OP_PARTY_UPDATE:
			party_updated.emit(pkt.leader_id, pkt.members)
		Packets.OP_TRADE_REQUEST_NOTICE:
			trade_request_received.emit(pkt.requester_id, pkt.requester_name)
		Packets.OP_TRADE_START:
			trade_started.emit(pkt.partner_id, pkt.partner_name)
		Packets.OP_TRADE_UPDATE:
			trade_updated.emit(pkt.is_partner, pkt.gold, pkt.items)
		Packets.OP_TRADE_LOCK_NOTICE:
			trade_lock_notified.emit(pkt.is_partner)
		Packets.OP_TRADE_ACCEPT_NOTICE:
			trade_accept_notified.emit(pkt.is_partner)
		Packets.OP_TRADE_RESULT:
			trade_result_received.emit(pkt.code, pkt.message)
		Packets.OP_GUILD_CREATE_RESULT:
			guild_create_result_received.emit(pkt.ok, pkt.reason, pkt.guild_id, pkt.guild_name)
		Packets.OP_GUILD_INVITE_NOTICE:
			guild_invite_received.emit(pkt.guild_id, pkt.guild_name, pkt.inviter_name)
		Packets.OP_GUILD_INFO:
			guild_info_received.emit(pkt.guild_id, pkt.name, pkt.level, pkt.master_id, pkt.members)
		Packets.OP_OPEN_PRIVATE_SHOP_RESULT:
			open_private_shop_result.emit(pkt.ok, pkt.reason)
		Packets.OP_PRIVATE_SHOP_DIALOG:
			private_shop_dialog.emit(pkt.stall_id, pkt.title, pkt.items)
		Packets.OP_P_K_MODE_CHANGED:
			pk_mode_changed.emit(pkt.char_id, pkt.pk_mode)
		Packets.OP_DUEL_REQUEST_NOTICE:
			duel_request_received.emit(pkt.requester_id, pkt.requester_name)
		Packets.OP_DUEL_START:
			duel_started.emit(pkt.partner_id, pkt.partner_name)
		Packets.OP_DUEL_END:
			duel_ended.emit(pkt.winner_id, pkt.loser_id)
		Packets.OP_PV_P_FLAG_UPDATE:
			pvp_flag_updated.emit(pkt.id, pkt.pvp_flag)
		Packets.OP_QUEST_LIST:
			quest_list_received.emit(pkt.quests)
		Packets.OP_QUEST_UPDATE:
			quest_updated.emit(pkt.quest_id, pkt.state, pkt.progress, pkt.target_count)
		Packets.OP_QUEST_DIALOG:
			quest_dialog_received.emit(pkt)
		Packets.OP_MOUNT_UPDATE:
			mount_updated.emit(pkt.entity_id, pkt.mounted, pkt.horse_level)
		Packets.OP_FRIEND_LIST:
			var names: Array = []
			for entry in pkt.friends:
				names.append(entry.name)
			friend_list_received.emit(names)
		Packets.OP_BLOCK_LIST:
			var names: Array = []
			for entry in pkt.blocks:
				names.append(entry.name)
			block_list_received.emit(names)
		Packets.OP_PONG:
			rtt_ms = Time.get_ticks_msec() - pkt.client_time
			latency_updated.emit(rtt_ms)
		Packets.OP_SERVER_ERROR:
			server_error.emit(pkt.code, pkt.message)



# ---------------------------------------------------------------- collision grid

func _clear_map() -> void:
	map_attrs = PackedByteArray()
	map_width = 0
	map_height = 0
	map_id = 0
	_map_stream = PackedByteArray()
	_map_next = 0
	_map_expected = 0
	_map_total_len = 0


# _absorb_map_chunk reassembles the deflate stream and inflates it once the last
# chunk lands. The chunks carry the map dimensions themselves rather than
# borrowing them from EnterWorld, which has not arrived yet.
func _absorb_map_chunk(pkt) -> void:
	if pkt.chunk == 0:
		# A first chunk always restarts reassembly. Anything half-received was
		# from a session that is not coming back.
		_map_stream = PackedByteArray()
		_map_next = 0
		_map_expected = pkt.chunk_count
		_map_total_len = pkt.total_len
		map_width = pkt.width
		map_height = pkt.height
		map_id = pkt.map_id
	elif pkt.chunk != _map_next or _map_expected == 0:
		push_warning("NetClient: map chunk %d arrived out of order (expected %d); discarding the grid"
			% [pkt.chunk, _map_next])
		_clear_map()
		return

	_map_stream.append_array(pkt.data)
	_map_next += 1
	if _map_next < _map_expected:
		return

	# COMPRESSION_DEFLATE is zlib at windowBits 15: it wants the zlib header and
	# the adler32 trailer, which is why the server uses Go's compress/zlib and
	# not compress/flate. Handed a raw deflate stream this returns an empty
	# array and no error, which is indistinguishable from an empty map -- hence
	# the size check below, and hence this being the assertion the headless
	# client test exists for.
	#
	# The uncompressed size has to be supplied, and it is total_len. That is the
	# only reason the field is on the wire.
	var inflated := _map_stream.decompress(_map_total_len, FileAccess.COMPRESSION_DEFLATE)
	_map_stream = PackedByteArray()
	if inflated.size() != map_width * map_height:
		push_warning("NetClient: the collision grid inflated to %d bytes, expected %d (%dx%d)"
			% [inflated.size(), map_width * map_height, map_width, map_height])
		_clear_map()
		return

	map_attrs = inflated
	map_grid_ready.emit(map_width, map_height)


# tile_attr returns the attribute byte for a tile, treating out of bounds and a
# missing grid as blocked. That mirrors CollisionMap.AttrAt on the server, and it
# is what lets callers skip the bounds check -- and what keeps a client with no
# grid from pathing anywhere at all rather than pathing through walls.
func tile_attr(tx: int, ty: int) -> int:
	if map_attrs.is_empty() or tx < 0 or ty < 0 or tx >= map_width or ty >= map_height:
		return Packets.TILE_ATTR_BLOCKED
	return map_attrs[ty * map_width + tx]


func tile_blocked(tx: int, ty: int) -> bool:
	return (tile_attr(tx, ty) & Packets.TILE_ATTR_BLOCKED) != 0


func has_map_grid() -> bool:
	return not map_attrs.is_empty()


func send_move_item(src_window: int, src_slot: int, dst_window: int, dst_slot: int) -> void:
	var pkt := Packets.MoveItem.new()
	pkt.src_window = src_window
	pkt.src_slot = src_slot
	pkt.dst_window = dst_window
	pkt.dst_slot = dst_slot
	send(pkt)


func send_use_item(window: int, slot: int) -> void:
	var pkt := Packets.UseItem.new()
	pkt.window = window
	pkt.slot = slot
	send(pkt)


func send_npc_interact(npc_id: int) -> void:
	var pkt := Packets.NpcInteract.new()
	pkt.npc_id = npc_id
	send(pkt)


func send_shop_buy(npc_id: int, vnum: int, count: int) -> void:
	var pkt := Packets.ShopBuy.new()
	pkt.npc_id = npc_id
	pkt.vnum = vnum
	pkt.count = count
	send(pkt)


func send_shop_sell(npc_id: int, window: int, slot: int, count: int) -> void:
	var pkt := Packets.ShopSell.new()
	pkt.npc_id = npc_id
	pkt.window = window
	pkt.slot = slot
	pkt.count = count
	send(pkt)


func send_refine_item(slot: int, use_scroll: bool, scroll_vnum: int = 0) -> void:
	var pkt := Packets.RefineItem.new()
	pkt.slot = slot
	pkt.use_scroll = use_scroll
	pkt.scroll_vnum = scroll_vnum
	send(pkt)


func send_select_job(job: int) -> void:
	var pkt := Packets.SelectJob.new()
	pkt.job = job
	send(pkt)


func send_alloc_skill_point(skill_vnum: int) -> void:
	var pkt := Packets.AllocSkillPoint.new()
	pkt.skill_vnum = skill_vnum
	send(pkt)


func send_skill_use(skill_vnum: int, target_id: int, x: float = 0.0, y: float = 0.0) -> void:
	var pkt := Packets.SkillUse.new()
	pkt.skill_vnum = skill_vnum
	pkt.target_id = target_id
	pkt.x = x
	pkt.y = y
	send(pkt)


func send_change_channel(channel: int) -> void:
	var pkt := Packets.ChangeChannel.new()
	pkt.channel = channel
	send(pkt)


func send_teleport_select(npc_id: int, destination_idx: int) -> void:
	var pkt := Packets.TeleportSelect.new()
	pkt.npc_id = npc_id
	pkt.destination_idx = destination_idx
	send(pkt)


func send_dungeon_enter(dungeon_vnum: int) -> void:
	var pkt := Packets.DungeonEnter.new()
	pkt.dungeon_vnum = dungeon_vnum
	send(pkt)


# ---------------------------------------------------------------- Phase 7: social

func send_chat_message(type: int, target_name: String, message: String) -> void:
	var pkt := Packets.ChatMessage.new()
	pkt.type = type
	pkt.target_name = target_name
	pkt.message = message
	send(pkt)


func send_party_invite(target_name: String) -> void:
	var pkt := Packets.PartyInvite.new()
	pkt.target_name = target_name
	send(pkt)


func send_party_invite_response(inviter_id: int, accept: bool) -> void:
	var pkt := Packets.PartyInviteResponse.new()
	pkt.inviter_id = inviter_id
	pkt.accept = accept
	send(pkt)


func send_party_leave() -> void:
	send(Packets.PartyLeave.new())


func send_party_kick(target_id: int) -> void:
	var pkt := Packets.PartyKick.new()
	pkt.target_id = target_id
	send(pkt)


func send_trade_request(target_id: int) -> void:
	var pkt := Packets.TradeRequest.new()
	pkt.target_id = target_id
	send(pkt)


func send_trade_response(requester_id: int, accept: bool) -> void:
	var pkt := Packets.TradeResponse.new()
	pkt.requester_id = requester_id
	pkt.accept = accept
	send(pkt)


func send_trade_offer_item(trade_slot: int, inv_slot: int, count: int) -> void:
	var pkt := Packets.TradeOfferItem.new()
	pkt.trade_slot = trade_slot
	pkt.inv_slot = inv_slot
	pkt.count = count
	send(pkt)


func send_trade_set_gold(gold: int) -> void:
	var pkt := Packets.TradeSetGold.new()
	pkt.gold = gold
	send(pkt)


func send_trade_lock() -> void:
	send(Packets.TradeLock.new())


func send_trade_accept() -> void:
	send(Packets.TradeAccept.new())


func send_trade_cancel() -> void:
	send(Packets.TradeCancel.new())


func send_guild_create(guild_name: String) -> void:
	var pkt := Packets.GuildCreate.new()
	pkt.name = guild_name
	send(pkt)


func send_guild_invite(target_name: String) -> void:
	var pkt := Packets.GuildInvite.new()
	pkt.target_name = target_name
	send(pkt)


func send_guild_invite_response(guild_id: int, accept: bool) -> void:
	var pkt := Packets.GuildInviteResponse.new()
	pkt.guild_id = guild_id
	pkt.accept = accept
	send(pkt)


func send_guild_leave() -> void:
	send(Packets.GuildLeave.new())


func send_guild_kick(target_id: int) -> void:
	var pkt := Packets.GuildKick.new()
	pkt.target_id = target_id
	send(pkt)


func send_open_private_shop(title: String, items: Array) -> void:
	var pkt := Packets.OpenPrivateShop.new()
	pkt.title = title
	pkt.items = items
	send(pkt)


func send_buy_private_shop_item(stall_id: int, slot: int) -> void:
	var pkt := Packets.BuyPrivateShopItem.new()
	pkt.stall_id = stall_id
	pkt.slot = slot
	send(pkt)


func send_close_private_shop() -> void:
	send(Packets.ClosePrivateShop.new())


func send_set_pk_mode(pk_mode: int) -> void:
	var pkt := Packets.SetPKMode.new()
	pkt.pk_mode = pk_mode
	send(pkt)


func send_duel_request(target_id: int) -> void:
	var pkt := Packets.DuelRequest.new()
	pkt.target_id = target_id
	send(pkt)


func send_duel_response(requester_id: int, accept: bool) -> void:
	var pkt := Packets.DuelResponse.new()
	pkt.requester_id = requester_id
	pkt.accept = accept
	send(pkt)


func send_quest_action(quest_id: int, action: int) -> void:
	var pkt := Packets.QuestAction.new()
	pkt.quest_id = quest_id
	pkt.action = action
	send(pkt)


func send_mount_toggle() -> void:
	send(Packets.MountToggle.new())


# ---------------------------------------------------------------- Phase 18: community

func send_friend_add(target_name: String) -> void:
	var pkt := Packets.FriendAdd.new()
	pkt.target_name = target_name
	send(pkt)


func send_friend_remove(target_name: String) -> void:
	var pkt := Packets.FriendRemove.new()
	pkt.target_name = target_name
	send(pkt)


func send_block_add(target_name: String) -> void:
	var pkt := Packets.BlockAdd.new()
	pkt.target_name = target_name
	send(pkt)


func send_block_remove(target_name: String) -> void:
	var pkt := Packets.BlockRemove.new()
	pkt.target_name = target_name
	send(pkt)


func send_guild_request_info() -> void:
	send(Packets.GuildRequestInfo.new())
