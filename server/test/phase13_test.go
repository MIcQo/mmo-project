package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// TestPhase13RankTiersAndThresholds verifies the 9 Metin2 alignment rank tiers
// and their exact boundary thresholds.
func TestPhase13RankTiersAndThresholds(t *testing.T) {
	cases := []struct {
		alignment int
		wantTier  world.RankTier
		wantName  string
	}{
		{20000, world.RankChivalric, "Chivalric"},
		{12000, world.RankChivalric, "Chivalric"},
		{11999, world.RankNoble, "Noble"},
		{8000, world.RankNoble, "Noble"},
		{7999, world.RankGood, "Good"},
		{4000, world.RankGood, "Good"},
		{3999, world.RankFriendly, "Friendly"},
		{1000, world.RankFriendly, "Friendly"},
		{999, world.RankNeutral, "Neutral"},
		{0, world.RankNeutral, "Neutral"},
		{-1, world.RankAggressive, "Aggressive"},
		{-2000, world.RankAggressive, "Aggressive"},
		{-3999, world.RankAggressive, "Aggressive"},
		{-4000, world.RankFraudulent, "Fraudulent"},
		{-7999, world.RankFraudulent, "Fraudulent"},
		{-8000, world.RankMalicious, "Malicious"},
		{-11999, world.RankMalicious, "Malicious"},
		{-12000, world.RankCruel, "Cruel"},
		{-20000, world.RankCruel, "Cruel"},
	}

	for _, tc := range cases {
		tier := world.RankTierOf(tc.alignment)
		if tier != tc.wantTier {
			t.Errorf("RankTierOf(%d) = %v, want %v", tc.alignment, tier, tc.wantTier)
		}
		name := world.RankTierName(tc.alignment)
		if name != tc.wantName {
			t.Errorf("RankTierName(%d) = %q, want %q", tc.alignment, name, tc.wantName)
		}
	}
}

// TestPhase13FruitOfLife verifies that consuming Fruit of Life (vnum 71107)
// grants +2,000 alignment capped at 20,000.
func TestPhase13FruitOfLife(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	username := "fruit" + suffix
	charName := "Fruit" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username = $1`, username)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0, Empire: 1})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Insert Fruit of Life (vnum 71107) directly into slot 0 of inventory
	_, err := pool.Exec(ctx, `
		INSERT INTO item_instances (vnum, count, owner_char_id, "window", slot)
		VALUES (71107, 1, $1, 0, 0)
	`, charID)
	if err != nil {
		t.Fatalf("insert Fruit of Life: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Consume Fruit of Life from slot 0
	c.Send(&protocol.UseItem{Window: 0, Slot: 0})

	// Must receive StatusUpdate with +2000 alignment and "Friendly" rank
	status := awaitStatus(c, func(s *protocol.StatusUpdate) bool {
		return s.Alignment == 2000 && s.RankName == "Friendly"
	})
	if status == nil {
		t.Fatalf("expected StatusUpdate with 2000 alignment and Friendly rank")
	}

	// Verify durability
	srv.Restart()
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: username, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	c2.Send(&protocol.CharSelect{CharID: charID})
	c2.AwaitOp(protocol.OpEnterWorld)
	status2 := awaitStatus(c2, func(s *protocol.StatusUpdate) bool {
		return s.Alignment == 2000 && s.RankName == "Friendly"
	})
	if status2 == nil {
		t.Fatalf("expected 2000 alignment after restart")
	}
}

// TestPhase13PositiveGainFromMonsters verifies positive alignment gain on mob kills within ±9 levels.
func TestPhase13PositiveGainFromMonsters(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	username := "mobalign" + suffix
	charName := "MobAlign" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username = $1`, username)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0, Empire: 1})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Mark character and account as GM, and place outside safezone (160, 160)
	_, err := pool.Exec(ctx, `UPDATE accounts SET is_gm = true WHERE username = $1`, username)
	if err != nil {
		t.Fatalf("set is_gm: %v", err)
	}
	_, err = pool.Exec(ctx, `UPDATE characters SET is_gm = true, x = 160.0, y = 160.0 WHERE id = $1`, charID)
	if err != nil {
		t.Fatalf("set char is_gm: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	awaitStatus(c, func(s *protocol.StatusUpdate) bool { return s.Level == 1 })

	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}
	dummy := p.approachDummyField(t)
	p.killDummiesUntil(t, 15*time.Second, func() bool {
		return p.sawDeathOf(dummy.ID)
	})

	// Check that alignment increased from 0 to 2 (level 1 mob >= level 1 player)
	st := awaitStatus(c, func(s *protocol.StatusUpdate) bool {
		return s.Alignment == 2 && s.RankName == "Neutral"
	})
	if st == nil {
		t.Fatalf("expected alignment 2 after killing equal level mob")
	}
}

// TestPhase13AcceptanceSameEmpireFreePvPKillMovesNeutralToAggressiveSurvivesKill9
// asserts the core acceptance criteria of Phase 13 from ROADMAP2.md:
// "one same-empire Free-PvP kill moves a Neutral character into Aggressive in a single event,
// and the tier name the client is told matches the threshold table; the value survives kill -9."
func TestPhase13AcceptanceSameEmpireFreePvPKillMovesNeutralToAggressiveSurvivesKill9(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	userKiller := "p13k" + suffix
	charKiller := "P13K" + suffix
	userVictim := "p13v" + suffix
	charVictim := "P13V" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'p13%'`)
	})

	// Killer (Shinsoo = 1)
	cK := Dial(t, srv.Addr)
	cK.Send(&protocol.CreateAccount{Username: userKiller, Password: "password123"})
	cK.AwaitOp(protocol.OpCreateAccountResult)
	cK.Send(&protocol.Login{Username: userKiller, Password: "password123"})
	cK.AwaitOp(protocol.OpLoginResult)
	cK.Send(&protocol.CreateCharacter{Name: charKiller, Appearance: 0, Empire: 1})
	cK.AwaitOp(protocol.OpCreateCharacterResult)
	listK := awaitPopulatedCharList(cK)
	killerCharID := listK.Chars[0].ID

	// Victim (Shinsoo = 1)
	cV := Dial(t, srv.Addr)
	cV.Send(&protocol.CreateAccount{Username: userVictim, Password: "password123"})
	cV.AwaitOp(protocol.OpCreateAccountResult)
	cV.Send(&protocol.Login{Username: userVictim, Password: "password123"})
	cV.AwaitOp(protocol.OpLoginResult)
	cV.Send(&protocol.CreateCharacter{Name: charVictim, Appearance: 0, Empire: 1})
	cV.AwaitOp(protocol.OpCreateCharacterResult)
	listV := awaitPopulatedCharList(cV)
	victimCharID := listV.Chars[0].ID

	// Set both to level 15 so beginner protection does not block attacks.
	// Place them outside safezone (160, 160) and give victim 10 HP so one swing kills them.
	_, err := pool.Exec(ctx, `UPDATE characters SET level = 15, x = 160.0, y = 160.0, max_hp = 1000, hp = 10 WHERE id = $1`, victimCharID)
	if err != nil {
		t.Fatalf("prep victim: %v", err)
	}
	_, err = pool.Exec(ctx, `UPDATE characters SET level = 15, x = 160.5, y = 160.0, alignment = 0 WHERE id = $1`, killerCharID)
	if err != nil {
		t.Fatalf("prep killer: %v", err)
	}

	// Login both
	cK.Send(&protocol.CharSelect{CharID: killerCharID})
	cK.AwaitOp(protocol.OpEnterWorld)
	cV.Send(&protocol.CharSelect{CharID: victimCharID})
	cV.AwaitOp(protocol.OpEnterWorld)

	// Wait for spawns
	victimSpawn := cK.Await("victim spawn", func(p protocol.Packet) bool {
		sp, ok := p.(*protocol.Spawn)
		return ok && sp.Name == charVictim
	}).(*protocol.Spawn)

	// Verify killer initial status is Neutral with 0 alignment
	stInit := awaitStatus(cK, func(s *protocol.StatusUpdate) bool {
		return s.Alignment == 0
	})
	if stInit.RankName != "Neutral" {
		t.Fatalf("initial rank name = %q, want Neutral", stInit.RankName)
	}

	// Killer turns on PK Mode: Free
	cK.Send(&protocol.SetPKMode{PkMode: uint8(protocol.PKModeFree)})
	cK.AwaitOp(protocol.OpPKModeChanged)

	// Killer attacks victim
	cK.Send(&protocol.Attack{TargetID: victimSpawn.ID})

	// Check that victim dies and killer receives single-kill -2,000 alignment penalty,
	// transitioning directly from Neutral (0) to Aggressive (-2000).
	stAfterKill := awaitStatus(cK, func(s *protocol.StatusUpdate) bool {
		return s.Alignment == -2000
	})
	if stAfterKill.RankName != "Aggressive" {
		t.Fatalf("rank name after kill = %q, want Aggressive", stAfterKill.RankName)
	}

	// Assert durability: survive hard kill -9 (srv.Restart())
	srv.Restart()

	// Killer reconnects
	cK2 := Dial(t, srv.Addr)
	cK2.Send(&protocol.Login{Username: userKiller, Password: "password123"})
	cK2.AwaitOp(protocol.OpLoginResult)
	cK2.Send(&protocol.CharSelect{CharID: killerCharID})
	cK2.AwaitOp(protocol.OpEnterWorld)

	stAfterRestart := awaitStatus(cK2, func(s *protocol.StatusUpdate) bool {
		return s.Alignment == -2000 && s.RankName == "Aggressive"
	})
	if stAfterRestart == nil {
		t.Fatalf("killer did not restore alignment -2000 and Aggressive rank after kill -9")
	}

	// Also verify directly in Postgres that characters.alignment is -2000
	var dbAlignment int
	err = pool.QueryRow(ctx, `SELECT alignment FROM characters WHERE id = $1`, killerCharID).Scan(&dbAlignment)
	if err != nil {
		t.Fatalf("query db alignment: %v", err)
	}
	if dbAlignment != -2000 {
		t.Fatalf("db alignment = %d, want -2000", dbAlignment)
	}
}
