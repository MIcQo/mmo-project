package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// The warp pad on map01 and where it lands, mirroring warps.yaml. The e2e suite
// walks into these by coordinate, so moving one means moving this.
const (
	warpPadX = 176.0
	warpPadY = 176.0

	highlandsMapID  = 2
	highlandsLandX  = 80.0
	highlandsLandY  = 64.0
	warpMinLevel    = 3
	highlandsMobStr = "Highland"
)

// Phase 6's first half: a player walks onto a pad on one map and arrives on
// another. The roadmap calls the zone lifecycle "the one structural hole", and
// this is the assertion that it is filled.
//
// The order matters. The gate is checked before the crossing, because a warp
// that lets a level-1 character into a field of things that hit for 55 is not a
// warp, it is a death; and the SIGKILL is last, because what makes a handoff
// correct is not that it works but that a crash in the middle of it leaves the
// character on exactly one map.
func TestWalkingIntoAWarpCrossesToTheOtherMap(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "warp" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'warp%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Wrp" + suffix})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := int64(list.Chars[0].ID)

	// ---- 1. the gate refuses a character below the level -------------------
	c.Send(&protocol.CharSelect{CharID: uint64(charID)})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if int(enter.MapID) != 1 {
		t.Fatalf("a new character started on map %d, want the starter field", enter.MapID)
	}
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}
	p.walkTo(t, warpPadX, warpPadY)

	c.Await("a refusal explaining the level gate", func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.ServerError)
		return ok && e.Code == 30
	})
	// Refused means refused: no crossing.
	c.ExpectNone("an EnterWorld for the highlands", 1500*time.Millisecond, func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.EnterWorld)
		return ok && int(e.MapID) == highlandsMapID
	})

	// ---- 2. levelled up, the same pad works --------------------------------
	// Disconnect first, so the logout snapshot is the last write in flight...
	c.Close()
	time.Sleep(500 * time.Millisecond)

	// ...and then climb past it. The level is set up through the database
	// rather than by killing several hundred mobs -- what is under test is the
	// handoff, not the experience curve, and the gate's own refusal is already
	// proved above.
	//
	// progress_version is bumped with it: a logout snapshot still on the
	// critical queue carries the old level, and SaveCharacterProgress applies
	// whichever version is newer. Without this the write races the test.
	if _, err := pool.Exec(context.Background(),
		`UPDATE characters SET level = $2, progress_version = progress_version + 100 WHERE id = $1`,
		charID, warpMinLevel+2); err != nil {
		t.Fatalf("raise level: %v", err)
	}

	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c2.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: uint64(charID)})
	enter2 := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	p2 := &avatar{c: c2, id: enter2.SelfID, x: enter2.X, y: enter2.Y}

	p2.walkTo(t, warpPadX, warpPadY)

	arrival := c2.Await("EnterWorld for the highlands", func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.EnterWorld)
		return ok && int(e.MapID) == highlandsMapID
	}).(*protocol.EnterWorld)

	// The entity id changes across a handoff: it is a new slab slot on a new
	// zone, and a client that kept the old one would follow the wrong entity.
	if arrival.SelfID == enter2.SelfID {
		t.Errorf("the entity id survived the warp (%d); a new zone means a new slot", arrival.SelfID)
	}
	if dist(arrival.X, arrival.Y, highlandsLandX, highlandsLandY) > 1.0 {
		t.Errorf("arrived at (%.1f, %.1f), the warp lands at (%.1f, %.1f)",
			arrival.X, arrival.Y, highlandsLandX, highlandsLandY)
	}

	// ---- 3. the new map is a different world -------------------------------
	// Its own collision grid, sent before EnterWorld exactly as at login.
	c2.Await("MapData for the highlands", func(pk protocol.Packet) bool {
		m, ok := pk.(*protocol.MapData)
		return ok && int(m.MapID) == highlandsMapID
	})

	// And its own mobs, which the starter field does not have. They are a walk
	// from the landing point on purpose -- arriving inside a field of things
	// that aggro on sight gives a player no moment to work out where they are --
	// so reaching them also proves movement works on the new map.
	p2.x, p2.y = arrival.X, arrival.Y
	p2.walkTo(t, 124, 112)
	c2.Await("a Highland mob", func(pk protocol.Packet) bool {
		s, ok := pk.(*protocol.Spawn)
		return ok && s.Kind == protocol.EntityKindMob && strings.HasPrefix(s.Name, highlandsMobStr)
	})

	// Nothing from the starter field followed us across. Everything up to here
	// is claimed first, so this watches strictly what arrives afterwards.
	c2.ClaimAll(func(protocol.Packet) bool { return true })
	c2.ExpectNone("a starter-field mob on the highlands", 2*time.Second, func(pk protocol.Packet) bool {
		s, ok := pk.(*protocol.Spawn)
		if !ok || s.Kind != protocol.EntityKindMob {
			return false
		}
		return s.Name == "Training Dummy" || strings.HasPrefix(s.Name, "Skeleton") ||
			s.Name == "Cursed Skeleton" || s.Name == "Malakar the Bonelord"
	})

	// ---- 4. the crossing is durable ----------------------------------------
	var rowMap int
	if err := pool.QueryRow(context.Background(),
		`SELECT map_id FROM characters WHERE id = $1`, charID).Scan(&rowMap); err != nil {
		t.Fatalf("read map_id: %v", err)
	}
	if rowMap != highlandsMapID {
		t.Fatalf("the row still says map %d after the warp; a crash now would put the "+
			"character back on the starter field at highland coordinates", rowMap)
	}

	// ---- 5. and it survives a kill -9 --------------------------------------
	srv.Restart()

	c3 := Dial(t, srv.Addr)
	c3.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c3.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c3)
	c3.Send(&protocol.CharSelect{CharID: uint64(charID)})
	back := c3.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if int(back.MapID) != highlandsMapID {
		t.Fatalf("after the restart the character is on map %d, not the map they warped to",
			back.MapID)
	}
	if dist(back.X, back.Y, highlandsLandX, highlandsLandY) > 2.0 {
		t.Errorf("after the restart the character is at (%.1f, %.1f), not where they arrived",
			back.X, back.Y)
	}

	// Exactly one map: the character is a single row, so there is nothing to
	// duplicate, and this is the assertion that says so out loud.
	var rows int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM characters WHERE id = $1`, charID).Scan(&rows); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	if rows != 1 {
		t.Fatalf("the character exists %d times after a warp and a restart", rows)
	}
}
