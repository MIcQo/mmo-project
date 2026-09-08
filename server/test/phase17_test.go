package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/protocol"
)

// TestPhase17DBUpgradeLadderFailureModes tests db.RefineItem directly for all failure modes.
func TestPhase17DBUpgradeLadderFailureModes(t *testing.T) {
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p17db" + suffix
	charName := "P17DB" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, user)
	})

	var accID int64
	err := pool.QueryRow(ctx, `INSERT INTO accounts (username, password_hash) VALUES ($1, 'hash') RETURNING id`, user).Scan(&accID)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}

	var charID int64
	err = pool.QueryRow(ctx, `INSERT INTO characters (account_id, name, level, gold, x, y) VALUES ($1, $2, 1, 1000000, 128, 128) RETURNING id`, accID, charName).Scan(&charID)
	if err != nil {
		t.Fatalf("create character: %v", err)
	}

	// 1. Success mode (+0 -> +1)
	var item1ID int64
	err = pool.QueryRow(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot, refine_level) VALUES ($1, 108, 1, 0, 0, 0) RETURNING id`, charID).Scan(&item1ID)
	if err != nil {
		t.Fatalf("insert item 1: %v", err)
	}
	out1, err := db.RefineItem(ctx, pool, charID, 0, 1000, nil, nil, true, db.FailModeDestroy)
	if err != nil {
		t.Fatalf("refine success: %v", err)
	}
	if !out1.Ok || out1.NewLevel != 1 {
		t.Fatalf("expected success with newLevel 1, got %+v", out1)
	}

	// 2. FailModePreserve (Magic Stone failure: level remains +1)
	out2, err := db.RefineItem(ctx, pool, charID, 0, 1000, nil, nil, false, db.FailModePreserve)
	if err != nil {
		t.Fatalf("refine preserve fail: %v", err)
	}
	if out2.Ok || out2.Destroyed || out2.NewLevel != 1 {
		t.Fatalf("expected failure preserved at level 1, got %+v", out2)
	}
	var lvl int
	_ = pool.QueryRow(ctx, `SELECT refine_level FROM item_instances WHERE id = $1`, item1ID).Scan(&lvl)
	if lvl != 1 {
		t.Fatalf("db refine_level expected 1, got %d", lvl)
	}

	// 3. FailModeDowngrade (Blessing Scroll failure: level 1 -> 0)
	out3, err := db.RefineItem(ctx, pool, charID, 0, 1000, nil, nil, false, db.FailModeDowngrade)
	if err != nil {
		t.Fatalf("refine downgrade fail: %v", err)
	}
	if out3.Ok || out3.Destroyed || out3.NewLevel != 0 {
		t.Fatalf("expected failure downgraded to level 0, got %+v", out3)
	}
	_ = pool.QueryRow(ctx, `SELECT refine_level FROM item_instances WHERE id = $1`, item1ID).Scan(&lvl)
	if lvl != 0 {
		t.Fatalf("db refine_level expected 0, got %d", lvl)
	}

	// 4. FailModeDestroy (Plain blacksmith failure: destroyed)
	out4, err := db.RefineItem(ctx, pool, charID, 0, 1000, nil, nil, false, db.FailModeDestroy)
	if err != nil {
		t.Fatalf("refine destroy fail: %v", err)
	}
	if out4.Ok || !out4.Destroyed {
		t.Fatalf("expected failure destroyed, got %+v", out4)
	}
	var cnt int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM item_instances WHERE id = $1`, item1ID).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("expected item instance deleted from db, count is %d", cnt)
	}
}

// TestPhase17DBSpiritStoneSocketing tests socketing a spirit stone into an item.
func TestPhase17DBSpiritStoneSocketing(t *testing.T) {
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p17sock" + suffix
	charName := "P17Sock" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username = $1`, user)
	})

	var accID int64
	_ = pool.QueryRow(ctx, `INSERT INTO accounts (username, password_hash) VALUES ($1, 'hash') RETURNING id`, user).Scan(&accID)
	var charID int64
	_ = pool.QueryRow(ctx, `INSERT INTO characters (account_id, name, level, gold, x, y) VALUES ($1, $2, 1, 1000000, 128, 128) RETURNING id`, accID, charName).Scan(&charID)

	// Weapon in slot 0, Stone in slot 1
	var wepID, stoneID int64
	_ = pool.QueryRow(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 108, 1, 0, 0) RETURNING id`, charID).Scan(&wepID)
	_ = pool.QueryRow(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 28002, 1, 0, 1) RETURNING id`, charID).Scan(&stoneID)

	// Socket stone into weapon
	res, err := db.SocketSpiritStone(ctx, pool, charID, 1, 0)
	if err != nil {
		t.Fatalf("SocketSpiritStone: %v", err)
	}

	if res.StoneVnum != 28002 || res.SocketIdx != 0 {
		t.Fatalf("unexpected socket result: %+v", res)
	}

	// Verify stone item instance is deleted
	var stoneCnt int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM item_instances WHERE id = $1`, stoneID).Scan(&stoneCnt)
	if stoneCnt != 0 {
		t.Fatalf("expected spirit stone instance deleted after socketing")
	}

	// Verify weapon has socket0 = 28002
	var s0 int
	_ = pool.QueryRow(ctx, `SELECT socket0 FROM item_instances WHERE id = $1`, wepID).Scan(&s0)
	if s0 != 28002 {
		t.Fatalf("expected weapon socket0 to be 28002, got %d", s0)
	}
}

// TestPhase17DBAffixRolls tests ground drop affix generation.
func TestPhase17DBAffixRolls(t *testing.T) {
	pool := TestPool(t)
	ctx := context.Background()

	drop, err := db.CreateGroundDrop(ctx, pool, db.GroundDropParams{
		MapID:       1,
		X:           100.0,
		Y:           100.0,
		Vnum:        108, // Silver Dagger (equipable)
		Count:       1,
		RollAffixes: true,
	})
	if err != nil {
		t.Fatalf("CreateGroundDrop: %v", err)
	}

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM ground_items WHERE id = $1`, drop.GroundID)
		_, _ = pool.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, drop.InstanceID)
	})

	var attrType0, attrVal0 int
	err = pool.QueryRow(ctx, `SELECT attr_type0, attr_value0 FROM item_instances WHERE id = $1`, drop.InstanceID).Scan(&attrType0, &attrVal0)
	if err != nil {
		t.Fatalf("query item instance affixes: %v", err)
	}

	if attrType0 == 0 || attrVal0 == 0 {
		t.Fatalf("expected non-zero affix on dropped weapon, got type=%d val=%d", attrType0, attrVal0)
	}
}

// TestPhase17LiveStatusUpdateSpeeds verifies that StatusUpdate includes speeds.
func TestPhase17LiveStatusUpdateSpeeds(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p17spd" + suffix
	charName := "P17Spd" + suffix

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

	statusPkt := c.AwaitOp(protocol.OpStatusUpdate).(*protocol.StatusUpdate)
	if statusPkt.AttackSpeed == 0 {
		t.Errorf("expected non-zero AttackSpeed in StatusUpdate, got %d", statusPkt.AttackSpeed)
	}
	if statusPkt.MovingSpeed == 0 {
		t.Errorf("expected non-zero MovingSpeed in StatusUpdate, got %d", statusPkt.MovingSpeed)
	}
	if statusPkt.CastingSpeed == 0 {
		t.Errorf("expected non-zero CastingSpeed in StatusUpdate, got %d", statusPkt.CastingSpeed)
	}
}

// TestPhase17LiveUpgradeScrollsLadder verifies upgrade scroll mechanics in live server.
func TestPhase17LiveUpgradeScrollsLadder(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p17upg" + suffix
	charName := "P17Upg" + suffix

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

	// Seed gold and items:
	// - slot 0: Rusty Dagger (vnum 102, refine_level 0)
	// - slot 1: Scroll of War (vnum 70002)
	// - slot 2: Ritual Stone (vnum 70006)
	_, _ = pool.Exec(ctx, `UPDATE characters SET gold = 1000000 WHERE id = $1`, charID)
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot, refine_level) VALUES ($1, 102, 1, 0, 0, 0)`, charID)
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 70002, 1, 0, 1)`, charID)
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 70006, 1, 0, 2)`, charID)

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Move player near Blacksmith in Joan (128, 128)
	c.Send(&protocol.Move{X: 128.0, Y: 128.0, Moving: false})

	// 1. Ritual Stone on level 1 item (< 80) should fail with ServerError
	c.Send(&protocol.RefineItem{
		Slot:       0,
		UseScroll:  true,
		ScrollVnum: 70006,
	})
	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 87 {
		t.Fatalf("expected error 87 for ritual stone on < lvl 80 item, got %d", errPkt.Code)
	}

	// 2. Scroll of War on +0 item has 100% success rate to +1
	c.Send(&protocol.RefineItem{
		Slot:       0,
		UseScroll:  true,
		ScrollVnum: 70002,
	})
	c.AwaitOp(protocol.OpGoldUpdate)
	refRes := c.AwaitOp(protocol.OpRefineResult).(*protocol.RefineResult)
	if !refRes.OK || refRes.NewLevel != 1 {
		t.Fatalf("expected Scroll of War 100%% success to +1, got %+v", refRes)
	}

	// ItemAdd reflects level 1
	itemAdd := c.AwaitOp(protocol.OpItemAdd).(*protocol.ItemAdd)
	if itemAdd.RefineLevel != 1 {
		t.Fatalf("expected ItemAdd RefineLevel 1, got %d", itemAdd.RefineLevel)
	}
}

// TestPhase17LiveSpiritStoneSocketing verifies dragging a spirit stone onto an item sockets it.
func TestPhase17LiveSpiritStoneSocketing(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "p17lsock" + suffix
	charName := "P17LSock" + suffix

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

	// Seed items:
	// - slot 0: Silver Dagger (vnum 108, weapon)
	// - slot 1: Stone of Death (vnum 28002, spirit_stone)
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 108, 1, 0, 0)`, charID)
	_, _ = pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 28002, 1, 0, 1)`, charID)

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Drag stone (slot 1) onto weapon (slot 0)
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   1,
		DstWindow: uint8(db.WindowInventory),
		DstSlot:   0,
	})

	// Server should update the inventory reflecting socketed stone
	invPkt := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)
	foundSlot0 := false
	for _, s := range invPkt.Slots {
		if s.Window == uint8(db.WindowInventory) && s.Slot == 0 {
			foundSlot0 = true
			if s.Socket0 != 28002 {
				t.Fatalf("expected wire socket0 to be 28002, got %d", s.Socket0)
			}
		}
		if s.Window == uint8(db.WindowInventory) && s.Slot == 1 {
			t.Fatalf("expected spirit stone in slot 1 to be removed, but still present")
		}
	}
	if !foundSlot0 {
		t.Fatalf("expected weapon in slot 0 in inventory packet")
	}

	// Verify weapon in DB now has socket0 = 28002
	var s0 int
	err := pool.QueryRow(ctx, `SELECT socket0 FROM item_instances WHERE owner_char_id = $1 AND slot = 0`, charID).Scan(&s0)
	if err != nil {
		t.Fatalf("query socket0: %v", err)
	}
	if s0 != 28002 {
		t.Fatalf("expected socket0 = 28002, got %d", s0)
	}
}
