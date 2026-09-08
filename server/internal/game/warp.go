package game

import (
	"log/slog"

	"mmo/server/internal/db"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// runWarps performs the departures the zones queue.
//
// The zone decides that a warp happens and gets the player out of itself; this
// finishes the journey. It is a goroutine of its own for one reason: arriving
// needs the character's inventory, that is a database read, and a zone may not
// block on one. Running it here also serialises every transition on the server,
// which is what keeps two zones from ever holding the same character.
//
// By the time a request arrives the entity is gone from the origin zone and its
// progress snapshot -- carrying the destination map and coordinates -- is
// already on the critical queue. So the failure modes are honest: if this
// goroutine drops the request the player is nowhere and is disconnected, and
// their next login puts them on the far side, which is where the durable record
// says they are.
func (s *Server) runWarps() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case req := <-s.warps:
			s.performWarp(req)
		}
	}
}

func (s *Server) performWarp(req world.WarpRequest) {
	sess, ok := req.Conn.Session.(*session)
	if !ok {
		return
	}

	var target *world.Zone
	if req.TargetZoneID != 0 {
		target = s.zones.Get(req.TargetZoneID)
	} else if req.TargetChannel != 0 {
		target = s.zones.GetChannelMap(req.TargetChannel, req.TargetMap)
	} else {
		ch := int(sess.channel.Load())
		if ch == 0 {
			ch = 1
		}
		target = s.zones.GetChannelMap(ch, req.TargetMap)
		if target == nil {
			target = s.zones.Get(req.TargetMap)
		}
	}

	if target == nil {
		// validateWarps makes this unreachable at boot; a content reload that
		// removed a map could still get here.
		slog.Error("warp target map is not running", "warp", req.WarpID,
			"map", req.TargetMap, "char", req.Char.Name)
		req.Conn.Send(&protocol.ServerError{Code: 14, Message: "that map is not running"})
		req.Conn.Close()
		return
	}

	// Items are owned by the character, not by the map, so the row set is
	// authoritative and re-reading it here is correct -- unlike progression,
	// which the origin zone hands over live because the row may lag it.
	inv, err := db.LoadInventory(s.ctx, s.pool, req.Char.ID)
	if err != nil {
		slog.Error("warp: load inventory", "char", req.Char.ID, "err", err)
		req.Conn.Send(&protocol.ServerError{Code: 15, Message: "server error"})
		req.Conn.Close()
		return
	}

	skills, err := db.LoadCharacterSkills(s.ctx, s.pool, req.Char.ID)
	if err != nil {
		slog.Error("warp: load skills", "char", req.Char.ID, "err", err)
		req.Conn.Send(&protocol.ServerError{Code: 15, Message: "server error"})
		req.Conn.Close()
		return
	}

	if req.TargetChannel != 0 && req.TargetChannel != int(sess.channel.Load()) {
		req.Conn.Send(&protocol.ChangeChannelResult{OK: true, Channel: uint8(target.ChannelID)})
	}
	if req.TargetZoneID != 0 {
		req.Conn.Send(&protocol.DungeonEnterResult{OK: true, InstanceID: uint32(target.ID)})
	}

	// Published before the entry is submitted. A movement packet that arrives
	// in the gap is looked up in the destination zone, finds no entity for this
	// connection and is ignored -- whereas one looked up in the origin zone
	// after the entity left would be ignored too. Either way nothing moves a
	// character that is between maps.
	sess.mapID.Store(int64(target.MapID))
	sess.zoneID.Store(int64(target.ID))
	sess.channel.Store(int64(target.ChannelID))

	friends, _ := db.GetFriends(s.ctx, s.pool, req.Char.ID)
	blocks, _ := db.GetBlocks(s.ctx, s.pool, req.Char.ID)

	if !target.Submit(world.CmdEnter{Conn: req.Conn, Char: req.Char, Inv: inv, Skills: skills, Friends: friends, Blocks: blocks}) {
		slog.Error("warp: destination mailbox full", "warp", req.WarpID,
			"map", req.TargetMap, "char", req.Char.Name)
		req.Conn.Send(&protocol.ServerError{Code: 16, Message: "server is busy"})
		req.Conn.Close()
		return
	}
	slog.Info("player warped in", "map", target.MapID, "zone", target.ID, "ch", target.ChannelID, "char", req.Char.Name, "warp", req.WarpID)
}
