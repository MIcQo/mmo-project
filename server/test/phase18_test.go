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

// TestPhase18GridOccupancyRefused is the phase's acceptance criterion: a 2x3
// item is refused into a space that fits only 1x3.
//
// This is the case TestPhase18GridWidthOverflowRefused does not reach. That
// test moves the shield to column 4, where `col+width > InventoryCols` refuses
// it on the page edge and the occupancy scan in CanFitItem never runs. Here the
// destination is column 0 of row 4, which is comfortably inside the page: rows
// 4-6 of column 0 are free, so a 1-wide-by-3-tall item would fit. The shield is
// two wide and column 1 of row 4 holds a potion, so only the gridOcc scan can
// refuse it.
func TestPhase18GridOccupancyRefused(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18occ" + suffix
	charName := "P18Occ" + suffix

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

	// Tower Shield (vnum 1201, 2 wide, 3 tall) anchored at slot 0: rows 0-2,
	// columns 0-1.
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 1201, 1, 0, 0)`, charID)
	// One potion at slot 21 -- row 4, column 1. It is the only thing standing
	// between the shield and its destination.
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 103, 1, 0, 21)`, charID)

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	inv := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)

	// The client cannot draw a footprint the server never sent. Phase 18 added
	// `width` to InvSlot and the login path did not populate it, so assert it
	// arrives rather than trusting that it does.
	var shieldWidth, shieldHeight uint8
	for _, s := range inv.Slots {
		if s.Vnum == 1201 {
			shieldWidth, shieldHeight = s.Width, s.Height
		}
	}
	if shieldWidth != 2 || shieldHeight != 3 {
		t.Fatalf("Tower Shield arrived as %dx%d on login, want 2x3", shieldWidth, shieldHeight)
	}

	// Slot 20 is row 4, column 0. Column 0 + width 2 = 2, well inside the five
	// columns, so the edge check cannot be what refuses this.
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowInventory),
		DstSlot:   20,
	})

	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 40 {
		t.Fatalf("expected error code 40 (occupied cell refused), got %d", errPkt.Code)
	}
}

// TestPhase18SafeboxContentsReachTheClient pins the safebox's one wire
// requirement: rows stored in window 2 arrive in the login Inventory packet.
//
// The zone splits c.Inv into the bag and the safebox on the way in, and sends
// the same slice back out. Nothing else reports it if window-2 rows are ever
// filtered out of that send -- the safebox window simply renders empty, which
// is indistinguishable from an empty safebox.
func TestPhase18SafeboxContentsReachTheClient(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18sbx" + suffix
	charName := "P18Sbx" + suffix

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

	// Same slot number in two different windows, which is the case that would
	// collapse if either side keyed items by slot alone.
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 103, 5, 0, 7)`, charID)
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 1201, 1, 2, 7)`, charID)

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	inv := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)

	var inBag, inSafebox *protocol.InvSlot
	for i := range inv.Slots {
		s := &inv.Slots[i]
		if s.Slot != 7 {
			continue
		}
		switch s.Window {
		case uint8(db.WindowInventory):
			inBag = s
		case uint8(db.WindowStorage):
			inSafebox = s
		}
	}
	if inBag == nil {
		t.Fatal("the bag's slot 7 did not arrive")
	}
	if inSafebox == nil {
		t.Fatal("the safebox's slot 7 did not arrive; window-2 rows are not reaching the client")
	}
	if inBag.Vnum != 103 || inSafebox.Vnum != 1201 {
		t.Fatalf("slot 7 came back as bag=%d safebox=%d, want bag=103 safebox=1201",
			inBag.Vnum, inSafebox.Vnum)
	}
	if inSafebox.Width != 2 || inSafebox.Height != 3 {
		t.Fatalf("the safebox's Tower Shield arrived as %dx%d, want 2x3",
			inSafebox.Width, inSafebox.Height)
	}
}

// TestPhase18SafeboxRequiresTheKeeper is the server-authority half of the
// safebox. Phase 18 gave the client a window that can send storage moves, and
// the window being shut is not what stops one -- so the range is enforced in
// the zone.
//
// The Storage Keeper stands at (128, 122) on map 1 and NpcInteractionRange is
// 10. Two characters send the identical deposit: one parked at (128, 160),
// well out of reach, and one standing at (128, 124). The second half is what
// stops this passing for the wrong reason -- a gate that refused everyone would
// satisfy the first assertion on its own.
func TestPhase18SafeboxRequiresTheKeeper(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	deposit := &protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowStorage),
		DstSlot:   0,
	}

	// enter creates an account and a character holding one potion, places it,
	// and takes it into the world.
	enter := func(tag string, x, y float64) *Client {
		suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
		user := tag + suffix
		charName := "P18" + tag + suffix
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

		_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 103, 1, 0, 0)`, charID)
		if _, err := pool.Exec(ctx,
			`UPDATE characters SET x = $2, y = $3, map_id = 1 WHERE id = $1`, charID, x, y); err != nil {
			t.Fatalf("%s: placing the character: %v", tag, err)
		}

		c.Send(&protocol.CharSelect{CharID: charID})
		c.AwaitOp(protocol.OpEnterWorld)
		c.AwaitOp(protocol.OpInventory)
		return c
	}

	far := enter("far", 128.0, 160.0)
	far.Send(deposit)
	errPkt := far.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 38 {
		t.Fatalf("away from the keeper: expected error 38, got %d: %s", errPkt.Code, errPkt.Message)
	}

	near := enter("near", 128.0, 124.0)
	near.Send(deposit)
	got := near.AwaitOp(protocol.OpInventory).(*protocol.Inventory)
	found := false
	for _, s := range got.Slots {
		if s.Window == uint8(db.WindowStorage) && s.Slot == 0 && s.Vnum == 103 {
			found = true
		}
	}
	if !found {
		t.Fatal("at the keeper: the deposit did not land in the safebox")
	}
}

// TestPhase18CommunityRefusesMalformedNames pins the validation on the friend
// and block lists.
//
// Those lists are keyed by name rather than by char_id, so the column stores
// whatever the client sends. Without a rule a client writes frame-sized junk
// a hundred times over, and every entry is then echoed back in FriendList on
// each mutation. The rule is the one character creation already uses, so a
// list entry has the same shape as a real name.
func TestPhase18CommunityRefusesMalformedNames(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18nm" + suffix
	charName := "P18Nm" + suffix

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

	// None of these can name a character: too short, too long, punctuation,
	// whitespace, and an injection-shaped string that must be stored as data if
	// it is stored at all.
	for _, bad := range []string{
		"x",
		"ThisNameIsFarTooLongToBeACharacter",
		"bad name",
		"drop-table",
		"'; DELETE FROM character_friends; --",
		"日本語のなまえ",
	} {
		c.Send(&protocol.FriendAdd{TargetName: bad})
		c.Send(&protocol.BlockAdd{TargetName: bad})
	}

	// One well-formed name, sent last, is the sequencing device: when it lands
	// in the table every earlier packet has been processed, so a still-empty
	// count is proof the bad ones were refused rather than merely slower.
	good := "Valid" + suffix
	c.Send(&protocol.FriendAdd{TargetName: good})

	deadline := time.Now().Add(5 * time.Second)
	var friends int
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM character_friends WHERE char_id = $1`, charID).Scan(&friends); err != nil {
			t.Fatalf("counting friends: %v", err)
		}
		if friends > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if friends != 1 {
		t.Fatalf("character_friends holds %d rows, want exactly the 1 well-formed name", friends)
	}

	var blocks int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM character_blocks WHERE char_id = $1`, charID).Scan(&blocks); err != nil {
		t.Fatalf("counting blocks: %v", err)
	}
	if blocks != 0 {
		t.Fatalf("character_blocks holds %d rows, want 0 -- every name sent was malformed", blocks)
	}

	var stored string
	if err := pool.QueryRow(ctx,
		`SELECT friend_name FROM character_friends WHERE char_id = $1`, charID).Scan(&stored); err != nil {
		t.Fatalf("reading the stored friend: %v", err)
	}
	if stored != good {
		t.Fatalf("stored friend is %q, want %q", stored, good)
	}
}

// TestPhase18SafeboxIsAGridNotAListOfPigeonholes pins that the safebox grades
// a placement by the same rectangle the inventory does.
//
// Before this, the storage destination was only range-checked (0..44), so a 2x3
// Tower Shield was accepted at storage slot 44 -- the last cell of the last row
// -- a placement the identical item is refused three slots away in the bag. The
// safebox had no occupancy model at all, which also meant two items could be
// stacked into overlapping cells.
func TestPhase18SafeboxIsAGridNotAListOfPigeonholes(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p18sgrid" + suffix
	charName := "P18SG" + suffix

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

	// A 2x3 Tower Shield in the bag, and the character standing at the keeper.
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 1201, 1, 0, 0)`, charID)
	if _, err := pool.Exec(ctx,
		`UPDATE characters SET x = 128.0, y = 124.0, map_id = 1 WHERE id = $1`, charID); err != nil {
		t.Fatalf("placing the character at the keeper: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Storage slot 44 is row 8, column 4: two columns short and three rows
	// short of what a 2x3 needs.
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowStorage),
		DstSlot:   44,
	})
	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 40 {
		t.Fatalf("2x3 at the safebox's last cell: expected error 40, got %d: %s", errPkt.Code, errPkt.Message)
	}

	// Slot 0 is row 0, column 0, where it fits. Proves the refusal above is the
	// rectangle and not a blanket refusal of the safebox.
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowStorage),
		DstSlot:   0,
	})
	got := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)
	found := false
	for _, s := range got.Slots {
		if s.Window == uint8(db.WindowStorage) && s.Slot == 0 && s.Vnum == 1201 {
			found = true
		}
	}
	if !found {
		t.Fatal("the shield did not land at safebox slot 0, where it fits")
	}
}
