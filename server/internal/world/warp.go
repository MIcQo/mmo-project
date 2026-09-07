package world

import (
	"fmt"
	"log/slog"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	inet "mmo/server/internal/net"
)

// WarpRequest is a player leaving this zone for another one.
//
// The zone decides *that* a warp happens -- it owns the entity and the
// collision map -- and the session layer performs it, because the transition
// needs a database read and a second zone, neither of which a tick may block
// on. By the time this is posted the entity is already gone from this zone, so
// there is no window in which the character exists on two maps.
//
// Char carries the player's live progression rather than a character id to
// re-read. The row can lag the zone by up to a checkpoint interval, and a warp
// that re-read it would roll back whatever was earned since -- the same reason
// a reconnect carries the evicted entity's state over.
type WarpRequest struct {
	Conn          *inet.Conn
	Char          db.Character
	TargetZoneID  int
	TargetChannel int
	TargetMap     int
	WarpID        string
}

// ErrWarpLevelTooLow continues the ServerError codes the zone already uses
// (20-22 are the status-point refusals).
const ErrWarpLevelTooLow = 30

// warpsFor returns the warps whose pad is on this map.
func warpsFor(set *gamedata.Set, mapID int) []gamedata.Warp {
	var out []gamedata.Warp
	for _, w := range set.Warps {
		if w.MapID == mapID {
			out = append(out, w)
		}
	}
	return out
}

// warpAt returns the warp a position stands on, or nil.
//
// Checked against the *accepted* position, so a player cannot trigger a warp
// from a move the collision map or the speed budget refused.
func (z *Zone) warpAt(x, y float32) *gamedata.Warp {
	for i := range z.warps {
		w := &z.warps[i]
		if dist2D(x, y, w.X, w.Y) <= w.Radius {
			return w
		}
	}
	return nil
}

// queueWarp is called from the movement handler when a player steps onto a pad.
//
// Queued rather than performed on the spot, for the reason every other deferred
// thing on the tick is: it frees a slab slot, and the drain runs at the end of
// tick() where that is safe. The level gate is checked here, on the zone
// goroutine, against the level the zone believes -- never against anything the
// client said.
func (z *Zone) queueWarp(e *Entity, w *gamedata.Warp) {
	if e.warping {
		return
	}
	// A corpse does not travel. onMove already refuses a dead player, but
	// onEnter does not: a character who died on a pad and logged back in would
	// otherwise cross while dead and arrive somewhere with no way to respawn
	// that the far map knows about.
	if e.HP <= 0 {
		return
	}
	if e.level < w.MinLevel {
		// Refused, and it says why: a pad that silently does nothing is
		// indistinguishable from a broken one. Sent once rather than on every
		// movement packet for as long as they stand on it.
		if e.warpRefusedFor != w.ID {
			e.warpRefusedFor = w.ID
			z.refuse(e, ErrWarpLevelTooLow,
				fmt.Sprintf("you must be level %d to go there", w.MinLevel))
		}
		return
	}
	e.warping = true
	z.pendingWarps = append(z.pendingWarps, warpReq{
		entity:        e.ID,
		warp:          *w,
		targetChannel: z.ChannelID,
	})
}

// drainWarps performs the queued departures. It runs at the end of the tick,
// beside the other deferred work.
func (z *Zone) drainWarps() {
	if len(z.pendingWarps) == 0 {
		return
	}
	for _, req := range z.pendingWarps {
		// Re-resolved rather than held as a pointer: a slot freed earlier in
		// the same tick would otherwise come back as a stranger.
		e := z.slab.Get(req.entity)
		if e == nil || e.Kind != KindPlayer || e.conn == nil {
			continue
		}
		w := req.warp

		// The snapshot is taken at the destination, not here: the character's
		// authoritative position from this moment on is where they are arriving,
		// and a crash between the write and the arrival must not leave them
		// standing on the pad about to warp again.
		e.X, e.Y = w.TargetX, w.TargetY
		targetMap := w.TargetMap
		if req.targetZoneID != 0 {
			targetMap = req.targetZoneID
		}
		snapshot := z.characterSnapshot(e, targetMap)
		z.saveProgressTo(e, targetMap)
		e.warpSaved = true

		conn := e.conn
		// Leaves the zone completely before anything else happens. The progress
		// write above is the durable half; this is the visible one.
		z.removeEntity(e.ID, false)

		slog.Info("player warped out", "map", z.MapID, "char", snapshot.Name,
			"warp", w.ID, "to_map", w.TargetMap, "to_zone", req.targetZoneID, "to_ch", req.targetChannel)

		if z.warpOut == nil {
			slog.Error("zone has no warp channel; the player is now nowhere",
				"map", z.MapID, "char_id", snapshot.ID)
			conn.Close()
			continue
		}
		select {
		case z.warpOut <- WarpRequest{
			Conn:          conn,
			Char:          snapshot,
			TargetZoneID:  req.targetZoneID,
			TargetChannel: req.targetChannel,
			TargetMap:     w.TargetMap,
			WarpID:        w.ID,
		}:
		default:
			// The handoff queue is full. Dropping the request would leave a
			// connected client with no entity on any map, which is worse than a
			// disconnect they can act on.
			slog.Error("warp queue full, dropping client",
				"map", z.MapID, "char_id", snapshot.ID, "warp", w.ID)
			conn.Close()
		}
	}
	z.pendingWarps = z.pendingWarps[:0]
}

// characterSnapshot renders a live entity back into the row shape CmdEnter
// takes, so the destination zone hydrates from the same struct a character
// select produces.
func (z *Zone) characterSnapshot(e *Entity, mapID int) db.Character {
	return db.Character{
		ID:              e.charID,
		AccountID:       e.accountID,
		Name:            e.Name,
		MapID:           mapID,
		X:               e.X,
		Y:               e.Y,
		Level:           e.level,
		HP:              e.HP,
		MaxHP:           e.MaxHP,
		Exp:             e.exp,
		Appearance:      int(e.Vnum),
		ST:              e.st,
		HT:              e.ht,
		DX:              e.dx,
		IQ:              e.iq,
		StatusPoints:    e.statusPoints,
		SP:              e.sp,
		MaxSP:           e.maxSP,
		Job:             e.job,
		SkillPoints:     e.skillPoints,
		Gold:            e.gold,
		ProgressVersion: e.progressVersion,
	}
}
