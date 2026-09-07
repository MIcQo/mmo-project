package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestMultiChannelIsolationAndSwitching tests:
//  1. Two players on different channels (CH1 and CH2) on the same map and coordinates
//     cannot see or interact with each other (channel isolation).
//  2. Changing channels via ChangeChannel moves the player seamlessly between channels.
//  3. Once both players are on the same channel, they see each other spawn.
//  4. Invalid channel requests are safely rejected without disconnection.
func TestMultiChannelIsolationAndSwitching(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user1 := "chuser1_" + suffix
	user2 := "chuser2_" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'chuser%'`)
	})

	// Setup client 1
	c1 := Dial(t, srv.Addr)
	c1.Send(&protocol.CreateAccount{Username: user1, Password: "password123"})
	c1.AwaitOp(protocol.OpCreateAccountResult)
	c1.Send(&protocol.Login{Username: user1, Password: "password123"})
	c1.AwaitOp(protocol.OpLoginResult)
	c1.Send(&protocol.CreateCharacter{Name: "ChA" + suffix[:5]})
	c1.AwaitOp(protocol.OpCreateCharacterResult)
	list1 := awaitPopulatedCharList(c1)
	c1.Send(&protocol.CharSelect{CharID: list1.Chars[0].ID})
	enter1 := c1.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter1.Channel != 1 {
		t.Fatalf("client 1 initial channel = %d, want 1", enter1.Channel)
	}

	// Setup client 2
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.CreateAccount{Username: user2, Password: "password123"})
	c2.AwaitOp(protocol.OpCreateAccountResult)
	c2.Send(&protocol.Login{Username: user2, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	c2.Send(&protocol.CreateCharacter{Name: "ChB" + suffix[:5]})
	c2.AwaitOp(protocol.OpCreateCharacterResult)
	list2 := awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: list2.Chars[0].ID})
	enter2 := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter2.Channel != 1 {
		t.Fatalf("client 2 initial channel = %d, want 1", enter2.Channel)
	}

	// Test invalid channel request
	c2.Send(&protocol.ChangeChannel{Channel: 99})
	chResInvalid := c2.AwaitOp(protocol.OpChangeChannelResult).(*protocol.ChangeChannelResult)
	if chResInvalid.OK {
		t.Fatalf("channel change to 99 succeeded, want failure")
	}

	// Move client 2 to Channel 2
	c2.Send(&protocol.ChangeChannel{Channel: 2})
	chResOk := c2.AwaitOp(protocol.OpChangeChannelResult).(*protocol.ChangeChannelResult)
	if !chResOk.OK || chResOk.Channel != 2 {
		t.Fatalf("channel change to 2 failed: ok=%v, ch=%d, reason=%s", chResOk.OK, chResOk.Channel, chResOk.Reason)
	}

	enter2Ch2 := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter2Ch2.Channel != 2 {
		t.Fatalf("client 2 EnterWorld channel = %d, want 2", enter2Ch2.Channel)
	}

	// Position both players at the safezone (128, 128)
	p1 := &avatar{c: c1, id: enter1.SelfID, x: enter1.X, y: enter1.Y}
	p1.walkTo(t, 128, 128)

	p2 := &avatar{c: c2, id: enter2Ch2.SelfID, x: enter2Ch2.X, y: enter2Ch2.Y}
	p2.walkTo(t, 128, 128)

	// User 1 should NOT see User 2 (different channel)
	c1.ClaimAll(func(protocol.Packet) bool { return true })
	c1.ExpectNone("User 2 on different channel", 1500*time.Millisecond, func(pk protocol.Packet) bool {
		s, ok := pk.(*protocol.Spawn)
		return ok && s.Kind == protocol.EntityKindPlayer && s.Name == "ChB"+suffix[:5]
	})

	// User 2 switches back to Channel 1
	c2.Send(&protocol.ChangeChannel{Channel: 1})
	c2.AwaitOp(protocol.OpChangeChannelResult)
	enter2Ch1 := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter2Ch1.Channel != 1 {
		t.Fatalf("client 2 return to channel 1 failed, got channel %d", enter2Ch1.Channel)
	}

	// Now User 1 should see User 2
	c1.Await("User 2 spawn on Channel 1", func(pk protocol.Packet) bool {
		s, ok := pk.(*protocol.Spawn)
		return ok && s.Kind == protocol.EntityKindPlayer && s.Name == "ChB"+suffix[:5]
	})

	// And User 2 should see User 1
	c2.Await("User 1 spawn on Channel 1", func(pk protocol.Packet) bool {
		s, ok := pk.(*protocol.Spawn)
		return ok && s.Kind == protocol.EntityKindPlayer && s.Name == "ChA"+suffix[:5]
	})
}

// TestTeleporterNPC tests:
// 1. Interacting with Teleporter NPC (9012) returns NpcDialog with teleport destinations.
// 2. Level and Yang requirements are validated.
// 3. Selecting a valid destination deducts Yang and warps the player to the target map and coordinates.
func TestTeleporterNPC(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "tport_" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'tport_%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Tp" + suffix[:6]})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)

	// Teleporter is at (126, 126) on map 1
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}
	p.walkTo(t, 126, 126)

	// Find the teleporter NPC entity id
	var teleporterID uint32
	c.Scan(func(pk protocol.Packet) {
		if s, ok := pk.(*protocol.Spawn); ok && s.Kind == protocol.EntityKindNpc && s.Vnum == 9012 {
			teleporterID = s.ID
		}
	})

	if teleporterID == 0 {
		t.Fatalf("teleporter NPC 9012 not found in spawns")
	}

	// Interacting without enough Yang should refuse teleport
	c.Send(&protocol.NpcInteract{NpcID: teleporterID})
	dialog := c.AwaitOp(protocol.OpNpcDialog).(*protocol.NpcDialog)
	if dialog.DialogType != protocol.NpcTypeTeleporter {
		t.Fatalf("dialog type = %d, want NpcTypeTeleporter (%d)", dialog.DialogType, protocol.NpcTypeTeleporter)
	}
	if len(dialog.TeleportDestinations) == 0 {
		t.Fatalf("no teleport destinations returned")
	}

	// Try teleporting to Highlands (index 0, requires level 3) at level 1 -> level refusal
	c.Send(&protocol.TeleportSelect{NpcID: teleporterID, DestinationIdx: 0})
	c.Await("rejection for level too low", func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.ServerError)
		return ok && e.Code == 30
	})

	// Try teleporting to Village (index 1, min_level 0, price 1000) without Yang -> Yang refusal
	c.Send(&protocol.TeleportSelect{NpcID: teleporterID, DestinationIdx: 1})
	c.Await("rejection for insufficient Yang", func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.ServerError)
		return ok && (e.Code == 55 || e.Message == "not enough Yang")
	})

	// Disconnect, grant level 3 and Yang in DB, and re-login
	c.Close()
	time.Sleep(500 * time.Millisecond)

	const startingYang = 5000
	if _, err := pool.Exec(context.Background(),
		`UPDATE characters SET level = 3, gold = $2, progress_version = progress_version + 100 WHERE id = $1`,
		charID, startingYang); err != nil {
		t.Fatalf("grant level and gold: %v", err)
	}

	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: user, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: charID})
	enter2 := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)

	p2 := &avatar{c: c2, id: enter2.SelfID, x: enter2.X, y: enter2.Y}
	p2.walkTo(t, 126, 126)

	var teleporterID2 uint32
	c2.Scan(func(pk protocol.Packet) {
		if s, ok := pk.(*protocol.Spawn); ok && s.Kind == protocol.EntityKindNpc && s.Vnum == 9012 {
			teleporterID2 = s.ID
		}
	})

	if teleporterID2 == 0 {
		t.Fatalf("teleporter NPC 9012 not found on re-login")
	}

	// Send TeleportSelect for Highlands (index 0: Map 2, cost 1000)
	c2.Send(&protocol.TeleportSelect{NpcID: teleporterID2, DestinationIdx: 0})

	// Verify arrival on Map 2
	arrival := c2.Await("EnterWorld on Map 2", func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.EnterWorld)
		return ok && e.MapID == 2
	}).(*protocol.EnterWorld)

	if dist(arrival.X, arrival.Y, 80.0, 64.0) > 2.0 {
		t.Fatalf("arrival at (%.1f, %.1f), want (80.0, 64.0)", arrival.X, arrival.Y)
	}

	// Verify Yang deduction (5000 - 1000 = 4000)
	var remainingGold int64
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(context.Background(),
			`SELECT gold FROM characters WHERE id = $1`, charID).Scan(&remainingGold); err == nil && remainingGold == 4000 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if remainingGold != 4000 {
		t.Fatalf("remaining gold = %d, want 4000", remainingGold)
	}
}

// TestDynamicDungeonAndKill9Recovery tests:
//  1. Client enters an instanced dungeon (10001) via DungeonEnter.
//  2. Server creates a dynamic instance, populates it, and warps the player into it.
//  3. The character's map_id in Postgres reflects the dynamic instance ID.
//  4. When the server is abruptly terminated (kill -9) and restarted, the ephemeral
//     instance is gone.
//  5. On reconnect, the server's self-healing detects that the saved instance is nonexistent,
//     safely relocates the character to the safezone on map 1, persists the fix to Postgres,
//     and allows the player to enter world cleanly.
func TestDynamicDungeonAndKill9Recovery(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "dng_" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'dng_%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Dng" + suffix[:6]})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter.MapID != 1 {
		t.Fatalf("initial map = %d, want 1", enter.MapID)
	}

	// Request dungeon entrance for dungeon 10001 (Demon Outpost, template map 2, min level 1)
	c.Send(&protocol.DungeonEnter{DungeonVnum: 10001})

	dngRes := c.AwaitOp(protocol.OpDungeonEnterResult).(*protocol.DungeonEnterResult)
	if !dngRes.OK {
		t.Fatalf("dungeon enter failed: %s", dngRes.Reason)
	}
	if dngRes.InstanceID < 10001 {
		t.Fatalf("instance id = %d, want >= 10001", dngRes.InstanceID)
	}

	// Await arrival inside instance (template map 2)
	arrival := c.Await("EnterWorld for dungeon instance", func(pk protocol.Packet) bool {
		e, ok := pk.(*protocol.EnterWorld)
		return ok && e.MapID == 2
	}).(*protocol.EnterWorld)

	if arrival.Channel != 1 {
		t.Fatalf("dungeon channel = %d, want 1", arrival.Channel)
	}

	// Verify character map_id in Postgres is the dynamic instance ID
	var dbMapID int64
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(context.Background(),
			`SELECT map_id FROM characters WHERE id = $1`, charID).Scan(&dbMapID); err == nil && dbMapID == int64(dngRes.InstanceID) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if dbMapID != int64(dngRes.InstanceID) {
		t.Fatalf("characters.map_id = %d, want instance %d", dbMapID, dngRes.InstanceID)
	}

	// Simulate sudden server crash (kill -9) and reboot
	srv.Restart()

	// Reconnect after crash
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: user, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: charID})

	// Server should self-heal character back to safezone on map 1
	recovered := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if recovered.MapID != 1 {
		t.Fatalf("recovered map = %d, want fallback map 1", recovered.MapID)
	}
	if dist(recovered.X, recovered.Y, 128.0, 128.0) > 2.0 {
		t.Fatalf("recovered coordinates (%.1f, %.1f), want (128.0, 128.0)", recovered.X, recovered.Y)
	}

	// Verify Postgres map_id is repaired to map 1
	if err := pool.QueryRow(context.Background(),
		`SELECT map_id FROM characters WHERE id = $1`, charID).Scan(&dbMapID); err != nil {
		t.Fatalf("query map_id after recovery: %v", err)
	}
	if dbMapID != 1 {
		t.Fatalf("characters.map_id after recovery = %d, want 1", dbMapID)
	}
}
