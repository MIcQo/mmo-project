package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// TestPhase4EconomyAcceptance tests the complete Phase 4 lifecycle:
// 1. Buy an item from shop NPC with Yang.
// 2. Equip it into equipment slot; assert observed weapon changes for a second client via EntityWeapon.
// 3. Attempt an upgrade at Blacksmith that fails and assert row is deleted from item_instances.
// 4. Perform kill -9 restart on the server; assert Yang balance, equipment, and destroyed item's absence survive.
func TestPhase4EconomyAcceptance(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user1 := "eco1" + suffix
	char1Name := "EcoA" + suffix
	user2 := "eco2" + suffix
	char2Name := "EcoB" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'eco%'`)
	})

	// Client 1 connects, creates account and character
	c1 := Dial(t, srv.Addr)
	c1.Send(&protocol.CreateAccount{Username: user1, Password: "password123"})
	c1.AwaitOp(protocol.OpCreateAccountResult)
	c1.Send(&protocol.Login{Username: user1, Password: "password123"})
	c1.AwaitOp(protocol.OpLoginResult)
	c1.Send(&protocol.CreateCharacter{Name: char1Name})
	if r := c1.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char 1 creation failed: %s", r.Reason)
	}
	list1 := awaitPopulatedCharList(c1)
	char1ID := list1.Chars[0].ID

	// Seed gold in database before entering world so onEnter hydrates it
	startGold := int64(50000)
	if _, err := pool.Exec(ctx, `UPDATE characters SET gold = $1 WHERE id = $2`, startGold, char1ID); err != nil {
		t.Fatalf("seed gold: %v", err)
	}

	c1.Send(&protocol.CharSelect{CharID: char1ID})
	enter1 := c1.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	goldUp1 := c1.AwaitOp(protocol.OpGoldUpdate).(*protocol.GoldUpdate)
	if goldUp1.Gold != uint64(startGold) {
		t.Fatalf("initial gold %d, want %d", goldUp1.Gold, startGold)
	}
	c1.AwaitOp(protocol.OpInventory)

	// Client 2 connects, creates account and character
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.CreateAccount{Username: user2, Password: "password123"})
	c2.AwaitOp(protocol.OpCreateAccountResult)
	c2.Send(&protocol.Login{Username: user2, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	c2.Send(&protocol.CreateCharacter{Name: char2Name})
	if r := c2.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char 2 creation failed: %s", r.Reason)
	}
	list2 := awaitPopulatedCharList(c2)
	char2ID := list2.Chars[0].ID

	c2.Send(&protocol.CharSelect{CharID: char2ID})
	c2.AwaitOp(protocol.OpEnterWorld)
	c2.AwaitOp(protocol.OpGoldUpdate)
	c2.AwaitOp(protocol.OpInventory)

	// Client 2 sees Client 1 spawn
	c2.Await("Spawn of player 1", func(p protocol.Packet) bool {
		s, ok := p.(*protocol.Spawn)
		return ok && s.ID == enter1.SelfID
	})

	// Find the Weapon Dealer NPC (vnum 9001) and Blacksmith NPC (vnum 9004)
	var weaponDealerID uint32
	var blacksmithID uint32
	c1.Scan(func(p protocol.Packet) {
		if s, ok := p.(*protocol.Spawn); ok && s.Kind == protocol.EntityKindNpc {
			if s.Vnum == 9001 {
				weaponDealerID = s.ID
			} else if s.Vnum == 9004 {
				blacksmithID = s.ID
			}
		}
	})

	if weaponDealerID == 0 || blacksmithID == 0 {
		t.Fatalf("failed to locate NPCs: weapon dealer=%d blacksmith=%d", weaponDealerID, blacksmithID)
	}

	p1 := &avatar{c: c1, id: enter1.SelfID, x: enter1.X, y: enter1.Y}
	p1.walkTo(t, 125, 125)

	// 1. Buy Battle Axe (vnum 105, price 3000) from Weapon Dealer
	c1.Send(&protocol.NpcInteract{NpcID: weaponDealerID})
	dialog := c1.AwaitOp(protocol.OpNpcDialog).(*protocol.NpcDialog)
	if dialog.NpcID != weaponDealerID {
		t.Fatalf("dialog npc id %d, want %d", dialog.NpcID, weaponDealerID)
	}

	c1.Send(&protocol.ShopBuy{NpcID: weaponDealerID, Vnum: 105, Count: 1})
	goldAfterBuy := c1.AwaitOp(protocol.OpGoldUpdate).(*protocol.GoldUpdate)
	if goldAfterBuy.Gold != uint64(startGold-3000) {
		t.Fatalf("gold after buy %d, want %d", goldAfterBuy.Gold, startGold-3000)
	}

	axeItem := c1.Await("ItemAdd for Battle Axe", func(p protocol.Packet) bool {
		it, ok := p.(*protocol.ItemAdd)
		return ok && it.Vnum == 105
	}).(*protocol.ItemAdd)

	// 2. Equip Battle Axe into equipment slot 0 (EquipSlotWeapon)
	c1.Send(&protocol.MoveItem{
		SrcWindow: protocol.WindowTypeInventory,
		SrcSlot:   axeItem.Slot,
		DstWindow: protocol.WindowTypeEquipment,
		DstSlot:   world.EquipSlotWeapon,
	})

	// Client 2 observes Client 1's weapon changed via EntityWeapon
	c2.Await("EntityWeapon for player 1 changed to Axe", func(p protocol.Packet) bool {
		ew, ok := p.(*protocol.EntityWeapon)
		return ok && ew.ID == enter1.SelfID && ew.Weapon == uint8(world.WeaponAxe2H)
	})

	// Verify in DB that the item instance is in window 1 (equipment) slot 0
	var axeWindow, axeSlot int
	if err := pool.QueryRow(ctx, `SELECT "window", slot FROM item_instances WHERE id = $1`, axeItem.InstanceID).Scan(&axeWindow, &axeSlot); err != nil {
		t.Fatalf("query axe item instance: %v", err)
	}
	if axeWindow != 1 || axeSlot != world.EquipSlotWeapon {
		t.Fatalf("axe in window %d slot %d, want window 1 slot %d", axeWindow, axeSlot, world.EquipSlotWeapon)
	}

	// 3. Buy items to upgrade at Blacksmith until one fails and is destroyed
	var destroyedInstanceID int64
	var currentGold = int64(goldAfterBuy.Gold)

	// Move to (128, 128) in safezone where both Weapon Dealer (124, 124) and Blacksmith (132, 132) are in range
	p1.walkTo(t, 128, 128)

	for attempt := 0; attempt < 20; attempt++ {
		c1.Send(&protocol.ShopBuy{NpcID: weaponDealerID, Vnum: 102, Count: 1})
		gUp := c1.AwaitOp(protocol.OpGoldUpdate).(*protocol.GoldUpdate)
		currentGold = int64(gUp.Gold)
		dagger := c1.Await("ItemAdd for Rusty Dagger", func(p protocol.Packet) bool {
			it, ok := p.(*protocol.ItemAdd)
			return ok && it.Vnum == 102
		}).(*protocol.ItemAdd)

		// Interact with Blacksmith and refine the dagger
		c1.Send(&protocol.RefineItem{Slot: dagger.Slot, UseScroll: false})
		gUpRef := c1.AwaitOp(protocol.OpGoldUpdate).(*protocol.GoldUpdate)
		currentGold = int64(gUpRef.Gold)
		refRes := c1.AwaitOp(protocol.OpRefineResult).(*protocol.RefineResult)
		if refRes.Destroyed {
			destroyedInstanceID = int64(dagger.InstanceID)
			c1.Await("ItemRemove for destroyed dagger", func(p protocol.Packet) bool {
				ir, ok := p.(*protocol.ItemRemove)
				return ok && ir.Window == protocol.WindowTypeInventory && ir.Slot == dagger.Slot
			})
			break
		} else {
			// Succeeded: consume the ItemAdd packet for the level up
			c1.Await("ItemAdd for upgraded dagger", func(p protocol.Packet) bool {
				it, ok := p.(*protocol.ItemAdd)
				return ok && it.Vnum == 102
			})
		}
	}

	if destroyedInstanceID == 0 {
		t.Fatal("failed to destroy an item after 20 refine attempts")
	}

	// Assert row was deleted from item_instances in Postgres
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM item_instances WHERE id = $1`, destroyedInstanceID).Scan(&count); err != nil {
		t.Fatalf("query destroyed item instance: %v", err)
	}
	if count != 0 {
		t.Fatalf("destroyed item instance %d still exists in database (%d rows)", destroyedInstanceID, count)
	}

	// 4. Perform kill -9 restart on the server
	srv.Restart()

	// Assert Yang balance, equipment, and destroyed item's absence survive
	c1Restored := Dial(t, srv.Addr)
	c1Restored.Send(&protocol.Login{Username: user1, Password: "password123"})
	c1Restored.AwaitOp(protocol.OpLoginResult)
	c1Restored.AwaitOp(protocol.OpCharList)
	c1Restored.Send(&protocol.CharSelect{CharID: char1ID})
	c1Restored.AwaitOp(protocol.OpEnterWorld)

	// Yang balance check
	goldAfterRestart := c1Restored.AwaitOp(protocol.OpGoldUpdate).(*protocol.GoldUpdate)
	if int64(goldAfterRestart.Gold) != currentGold {
		t.Fatalf("gold after restart %d, want %d", goldAfterRestart.Gold, currentGold)
	}

	// Equipment check: Battle Axe must be in equipment slot 0
	invAfterRestart := c1Restored.AwaitOp(protocol.OpInventory).(*protocol.Inventory)
	equippedAxeFound := false
	for _, slot := range invAfterRestart.Slots {
		if slot.Window == protocol.WindowTypeEquipment && slot.Slot == uint16(world.EquipSlotWeapon) {
			if slot.Vnum == 105 && slot.InstanceID == axeItem.InstanceID {
				equippedAxeFound = true
			}
		}
		if slot.InstanceID == uint64(destroyedInstanceID) {
			t.Fatalf("destroyed item %d reappeared in inventory after restart!", destroyedInstanceID)
		}
	}

	if !equippedAxeFound {
		t.Fatalf("equipped Battle Axe (instance %d) missing from equipment slot 0 after restart", axeItem.InstanceID)
	}

	// Destroyed item's absence check in database
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM item_instances WHERE id = $1`, destroyedInstanceID).Scan(&count); err != nil {
		t.Fatalf("query destroyed item after restart: %v", err)
	}
	if count != 0 {
		t.Fatalf("destroyed item instance %d found in database after restart", destroyedInstanceID)
	}

	t.Logf("Phase 4 Acceptance Test Passed: gold=%d, equipped axe instance=%d, destroyed item=%d absent",
		goldAfterRestart.Gold, axeItem.InstanceID, destroyedInstanceID)
}
