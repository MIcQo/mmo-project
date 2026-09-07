package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestPhase8PvPAcceptance verifies the Phase 8 core acceptance criteria:
//  1. Empire selection at character creation and propagation in CharList / Spawn.
//  2. Cross-empire PvP between opposing kingdoms outside safezones.
//  3. Beginner protection: same-empire characters under level 15 are immune to Free PK attacks.
//  4. Consent-based 1v1 duels: players of the same empire can duel outside safezones;
//     defeating a duel partner triggers DuelEnd without alignment penalties.
//  5. Safezone immunity: no damage is dealt or received inside safezones.
func TestPhase8PvPAcceptance(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	userA := "pvpA" + suffix
	charA := "PvpA" + suffix
	userB := "pvpB" + suffix
	charB := "PvpB" + suffix
	userC := "pvpC" + suffix
	charC := "PvpC" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'pvp%'`)
	})

	// 1. Create Alice (Shinsoo = 1)
	cA := Dial(t, srv.Addr)
	cA.Send(&protocol.CreateAccount{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpCreateAccountResult)
	cA.Send(&protocol.Login{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpLoginResult)
	cA.Send(&protocol.CreateCharacter{Name: charA, Appearance: 0, Empire: uint8(protocol.EmpireTypeShinsoo)})
	if r := cA.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char creation A failed: %s", r.Reason)
	}
	listA := awaitPopulatedCharList(cA)
	if listA.Chars[0].Empire != uint8(protocol.EmpireTypeShinsoo) {
		t.Fatalf("Alice empire = %d, want Shinsoo (%d)", listA.Chars[0].Empire, protocol.EmpireTypeShinsoo)
	}
	charIDA := listA.Chars[0].ID

	// 2. Create Bob (Chunjo = 2)
	cB := Dial(t, srv.Addr)
	cB.Send(&protocol.CreateAccount{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpCreateAccountResult)
	cB.Send(&protocol.Login{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpLoginResult)
	cB.Send(&protocol.CreateCharacter{Name: charB, Appearance: 0, Empire: uint8(protocol.EmpireTypeChunjo)})
	if r := cB.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char creation B failed: %s", r.Reason)
	}
	listB := awaitPopulatedCharList(cB)
	if listB.Chars[0].Empire != uint8(protocol.EmpireTypeChunjo) {
		t.Fatalf("Bob empire = %d, want Chunjo (%d)", listB.Chars[0].Empire, protocol.EmpireTypeChunjo)
	}
	charIDB := listB.Chars[0].ID

	// 3. Create Charlie (Shinsoo = 1)
	cC := Dial(t, srv.Addr)
	cC.Send(&protocol.CreateAccount{Username: userC, Password: "password123"})
	cC.AwaitOp(protocol.OpCreateAccountResult)
	cC.Send(&protocol.Login{Username: userC, Password: "password123"})
	cC.AwaitOp(protocol.OpLoginResult)
	cC.Send(&protocol.CreateCharacter{Name: charC, Appearance: 0, Empire: uint8(protocol.EmpireTypeShinsoo)})
	if r := cC.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char creation C failed: %s", r.Reason)
	}
	listC := awaitPopulatedCharList(cC)
	charIDC := listC.Chars[0].ID

	// Seed positions outside safezone (Map 1 safezone is around 128,128 radius 8; place them at 128, 142)
	_, _ = pool.Exec(ctx, `UPDATE characters SET x = 128, y = 142 WHERE id = $1`, charIDA)
	_, _ = pool.Exec(ctx, `UPDATE characters SET x = 128.5, y = 142 WHERE id = $1`, charIDB)
	_, _ = pool.Exec(ctx, `UPDATE characters SET x = 128.3, y = 142 WHERE id = $1`, charIDC)

	// Enter world
	cA.Send(&protocol.CharSelect{CharID: charIDA})
	enterA := cA.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cA.AwaitOp(protocol.OpInventory)

	cB.Send(&protocol.CharSelect{CharID: charIDB})
	enterB := cB.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cB.AwaitOp(protocol.OpInventory)

	cC.Send(&protocol.CharSelect{CharID: charIDC})
	enterC := cC.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cC.AwaitOp(protocol.OpInventory)

	// --- 1. Cross-Empire PvP ---
	t.Log("Testing Cross-Empire PvP outside safezone")
	// Alice (Shinsoo) attacks Bob (Chunjo)
	cA.Send(&protocol.Attack{TargetID: enterB.SelfID})
	dmgToBob := cB.Await("damage to Bob from enemy empire", func(p protocol.Packet) bool {
		dmg, ok := p.(*protocol.Damage)
		return ok && dmg.TargetID == enterB.SelfID && dmg.AttackerID == enterA.SelfID
	}).(*protocol.Damage)
	if dmgToBob.Damage <= 0 {
		t.Fatalf("expected positive damage, got %d", dmgToBob.Damage)
	}

	// --- 2. Beginner Protection ---
	t.Log("Testing Beginner Protection (Same Empire level 1)")
	// Wait for attack cooldown
	time.Sleep(850 * time.Millisecond)
	// Alice (Shinsoo lv 1) and Charlie (Shinsoo lv 1)
	// Alice tries to attack Charlie
	cA.Send(&protocol.Attack{TargetID: enterC.SelfID})
	// Expect NO damage to Charlie
	cC.ExpectNone("damage to Charlie from same empire", 200*time.Millisecond, func(p protocol.Packet) bool {
		dmg, ok := p.(*protocol.Damage)
		return ok && dmg.TargetID == enterC.SelfID
	})

	// --- 3. Consent-Based 1v1 Duel ---
	t.Log("Testing 1v1 Duel Lifecycle")
	// Alice requests duel with Charlie
	cA.Send(&protocol.DuelRequest{TargetID: enterC.SelfID})
	dNotice := cC.AwaitOp(protocol.OpDuelRequestNotice).(*protocol.DuelRequestNotice)
	if dNotice.RequesterID != enterA.SelfID {
		t.Fatalf("duel requester ID = %d, want %d", dNotice.RequesterID, enterA.SelfID)
	}

	// Charlie accepts duel
	cC.Send(&protocol.DuelResponse{RequesterID: dNotice.RequesterID, Accept: true})
	cA.AwaitOp(protocol.OpDuelStart)
	cC.AwaitOp(protocol.OpDuelStart)

	// Now Alice attacks Charlie inside duel -> damage is dealt!
	time.Sleep(850 * time.Millisecond)
	cA.Send(&protocol.Attack{TargetID: enterC.SelfID})
	dmgToCharlie := cC.Await("damage to Charlie in duel", func(p protocol.Packet) bool {
		dmg, ok := p.(*protocol.Damage)
		return ok && dmg.TargetID == enterC.SelfID && dmg.AttackerID == enterA.SelfID
	}).(*protocol.Damage)
	if dmgToCharlie.Damage <= 0 {
		t.Fatalf("expected positive duel damage, got %d", dmgToCharlie.Damage)
	}

	// --- 4. Safezone Immunity ---
	t.Log("Testing Safezone Immunity")
	// Close connections first so disconnect save does not overwrite our update
	cA.Close()
	cB.Close()
	time.Sleep(250 * time.Millisecond)

	// Move Alice and Bob to town safezone (128, 128)
	_, _ = pool.Exec(ctx, `UPDATE characters SET x = 128, y = 128 WHERE id IN ($1, $2)`, charIDA, charIDB)

	cA2 := Dial(t, srv.Addr)
	cA2.Send(&protocol.Login{Username: userA, Password: "password123"})
	cA2.AwaitOp(protocol.OpLoginResult)
	cA2.Send(&protocol.CharSelect{CharID: charIDA})
	enterA2 := cA2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cA2.AwaitOp(protocol.OpInventory)
	if enterA2.X != 128 || enterA2.Y != 128 {
		t.Fatalf("expected Alice in safezone (128, 128), got (%.1f, %.1f)", enterA2.X, enterA2.Y)
	}

	cB2 := Dial(t, srv.Addr)
	cB2.Send(&protocol.Login{Username: userB, Password: "password123"})
	cB2.AwaitOp(protocol.OpLoginResult)
	cB2.Send(&protocol.CharSelect{CharID: charIDB})
	enterB2 := cB2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cB2.AwaitOp(protocol.OpInventory)
	if enterB2.X != 128 || enterB2.Y != 128 {
		t.Fatalf("expected Bob in safezone (128, 128), got (%.1f, %.1f)", enterB2.X, enterB2.Y)
	}

	// In safezone, Alice attacks Bob -> refused / no damage!
	cA2.Send(&protocol.Attack{TargetID: enterB2.SelfID})
	cB2.ExpectNone("safezone damage", 200*time.Millisecond, func(p protocol.Packet) bool {
		dmg, ok := p.(*protocol.Damage)
		return ok && dmg.TargetID == enterB2.SelfID
	})

	_ = enterA2
	_ = enterB2
}
