package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/protocol"
)

// TestPhase18MinLevelGate verifies that equipping an item whose min_level
// exceeds the player's level is refused with error code 42.
// Oak Staff (vnum 106) requires level 15; a fresh character is level 1.
func TestPhase18MinLevelGate(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18mlg" + suffix
	charName := "P18MLG" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, user)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Seed Oak Staff (vnum 106, min_level 15) in inventory slot 0.
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 106, 1, 0, 0)`, charID)

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Try to equip: move from inventory slot 0 to equipment slot 0 (weapon).
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowEquipment),
		DstSlot:   0,
	})

	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 42 {
		t.Fatalf("expected error code 42 (min level gate), got %d", errPkt.Code)
	}
}

// TestPhase18CommunityFriendsPersistence verifies that adding and removing
// friends persists to the database and is reflected in FriendList packets.
func TestPhase18CommunityFriendsPersistence(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18frnd" + suffix
	charName := "P18Frnd" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, user)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)

	// Add a friend named "HeroFriend".
	c.Send(&protocol.FriendAdd{TargetName: "HeroFriend"})

	// Server should respond with a FriendList containing "HeroFriend".
	flPkt := c.AwaitOp(protocol.OpFriendList).(*protocol.FriendList)
	found := false
	for _, f := range flPkt.Friends {
		if f.Name == "HeroFriend" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected FriendList to contain 'HeroFriend', got %+v", flPkt.Friends)
	}

	// Verify persisted in DB.
	friends, err := db.GetFriends(ctx, pool, int64(charID))
	if err != nil {
		t.Fatalf("GetFriends: %v", err)
	}
	if len(friends) == 0 {
		t.Fatal("expected at least one friend in DB after FriendAdd")
	}

	// Remove the friend.
	c.Send(&protocol.FriendRemove{TargetName: "HeroFriend"})
	flPkt2 := c.AwaitOp(protocol.OpFriendList).(*protocol.FriendList)
	for _, f := range flPkt2.Friends {
		if f.Name == "HeroFriend" {
			t.Fatalf("expected 'HeroFriend' removed from FriendList, but still present")
		}
	}

	// Verify removed from DB.
	friends2, _ := db.GetFriends(ctx, pool, int64(charID))
	for _, name := range friends2 {
		if name == "HeroFriend" {
			t.Fatal("expected 'HeroFriend' removed from DB after FriendRemove")
		}
	}
}

// TestPhase18CommunityBlocksChatSuppression verifies that a blocked sender's
// whisper is not delivered to the blocker, and a ServerError is returned to the
// sender.
func TestPhase18CommunityBlocksChatSuppression(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	userA := "p18blkA" + suffix
	userB := "p18blkB" + suffix
	charA := "P18BlkA" + suffix
	charB := "P18BlkB" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, userA)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, userB)
	})

	// Connect client A.
	cA := Dial(t, srv.Addr)
	cA.Send(&protocol.CreateAccount{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpCreateAccountResult)
	cA.Send(&protocol.Login{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpLoginResult)
	cA.Send(&protocol.CreateCharacter{Name: charA, Appearance: 0})
	cA.AwaitOp(protocol.OpCreateCharacterResult)
	listA := awaitPopulatedCharList(cA)
	charAID := listA.Chars[0].ID

	cA.Send(&protocol.CharSelect{CharID: charAID})
	cA.AwaitOp(protocol.OpEnterWorld)

	// Connect client B.
	cB := Dial(t, srv.Addr)
	cB.Send(&protocol.CreateAccount{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpCreateAccountResult)
	cB.Send(&protocol.Login{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpLoginResult)
	cB.Send(&protocol.CreateCharacter{Name: charB, Appearance: 0})
	cB.AwaitOp(protocol.OpCreateCharacterResult)
	listB := awaitPopulatedCharList(cB)
	charBID := listB.Chars[0].ID
	_ = charBID

	cB.Send(&protocol.CharSelect{CharID: charBID})
	cB.AwaitOp(protocol.OpEnterWorld)

	// A blocks B.
	cA.Send(&protocol.BlockAdd{TargetName: charB})
	cA.AwaitOp(protocol.OpBlockList)

	// B whispers to A.
	cB.Send(&protocol.ChatMessage{
		Type:       uint8(protocol.ChatTypeWhisper),
		TargetName: charA,
		Message:    "hello blocked",
	})

	// B should receive a ChatBroadcast Notice informing the whisper was blocked.
	cB.Await("ChatBroadcast (blocked notice)", func(p protocol.Packet) bool {
		if chat, ok := p.(*protocol.ChatBroadcast); ok {
			return chat.Type == uint8(protocol.ChatTypeNotice) && chat.SenderName == "System"
		}
		return false
	})

	// A must NOT receive the whisper.
	cA.ExpectNone("whisper from blocked sender", 300*time.Millisecond, func(p protocol.Packet) bool {
		if chat, ok := p.(*protocol.ChatBroadcast); ok {
			return chat.SenderName == charB && chat.Message == "hello blocked"
		}
		return false
	})
}

// TestPhase18GridWidthOverflowRefused verifies that placing a 2×1-wide item
// into a column that would overflow the 5-column inventory grid is refused
// with error code 40 (invalid placement).
// Tower Shield (vnum 1201, width=2, height=3) in column 4 (0-indexed) would
// require columns 4 and 5, overflowing the 5-column grid.
func TestPhase18GridWidthOverflowRefused(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18grid" + suffix
	charName := "P18Grid" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, user)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Seed Tower Shield (vnum 1201, width=2, height=3) in slot 0 (page 0, row 0, col 0).
	// Then place a dummy item in slot 3 (col 3).
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 1201, 1, 0, 0)`, charID)
	// Also seed a single-wide item in slot 4 (page 0, row 0, col 4) as the move target.
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 103, 10, 0, 9)`, charID)

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Try to move Tower Shield from slot 0 to slot 4 (col 4).
	// A 2-wide item at col 4 would need cols 4+5 which overflows (grid is 5 cols: 0-4).
	// Slot 4 on page 0 = row 0, col 4.
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowInventory),
		DstSlot:   4,
	})

	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 40 {
		t.Fatalf("expected error code 40 (grid overflow refused), got %d", errPkt.Code)
	}
}
