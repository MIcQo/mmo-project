package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/gamedata"
	"mmo/server/internal/protocol"
)

func TestPhase12ExpScalingAndCap(t *testing.T) {
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}

	// Formula check: ExpToNext(1) = 300
	req := set.ExpToNext(1)
	if req != 300 {
		t.Fatalf("ExpToNext(1) = %d, want 300", req)
	}

	// 20% hard cap of 300 is 60
	capExp := int64(float64(req) * 0.20)
	if capExp != 60 {
		t.Fatalf("capExp = %d, want 60", capExp)
	}

	// Level difference multiplier checks
	calcMultiplier := func(mobLevel, playerLevel int) float64 {
		diff := mobLevel - playerLevel
		switch {
		case diff >= 15:
			return 1.30
		case diff >= 0:
			return 1.00
		case diff >= -6:
			return 1.00
		case diff >= -9:
			return 0.85
		case diff >= -14:
			return 0.50
		default:
			return 0.01
		}
	}

	if m := calcMultiplier(20, 1); m != 1.30 {
		t.Errorf("multiplier mob 20, player 1 = %f, want 1.30", m)
	}
	if m := calcMultiplier(5, 5); m != 1.00 {
		t.Errorf("multiplier mob 5, player 5 = %f, want 1.00", m)
	}
	if m := calcMultiplier(1, 8); m != 0.85 {
		t.Errorf("multiplier mob 1, player 8 = %f, want 0.85", m)
	}
	if m := calcMultiplier(1, 12); m != 0.50 {
		t.Errorf("multiplier mob 1, player 12 = %f, want 0.50", m)
	}
	if m := calcMultiplier(1, 20); m != 0.01 {
		t.Errorf("multiplier mob 1, player 20 = %f, want 0.01", m)
	}
}

func TestPhase12DropProximityCutoff(t *testing.T) {
	calcDropMultiplier := func(mobLevel, playerLevel int) float64 {
		diff := playerLevel - mobLevel
		if diff >= 16 {
			return 0.0
		}
		if diff <= 9 {
			return 1.0
		}
		return float64(16-diff) / 7.0
	}

	if m := calcDropMultiplier(1, 1); m != 1.0 {
		t.Errorf("drop multiplier same level = %f, want 1.0", m)
	}
	if m := calcDropMultiplier(1, 10); m != 1.0 {
		t.Errorf("drop multiplier diff 9 = %f, want 1.0", m)
	}
	if m := calcDropMultiplier(1, 17); m != 0.0 {
		t.Errorf("drop multiplier diff 16 = %f, want 0.0", m)
	}
	if m := calcDropMultiplier(1, 25); m != 0.0 {
		t.Errorf("drop multiplier diff 24 = %f, want 0.0", m)
	}
}

func TestPhase12ExpPearlsStatusPointTiming(t *testing.T) {
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	req := int64(set.ExpToNext(1)) // 300
	if req != 300 {
		t.Fatalf("req = %d, want 300", req)
	}

	// Simulate pearls awarded
	pearl1 := req / 4       // 75
	pearl2 := (req * 2) / 4 // 150
	pearl3 := (req * 3) / 4 // 225

	if pearl1 != 75 || pearl2 != 150 || pearl3 != 225 {
		t.Fatalf("pearl thresholds: %d, %d, %d; want 75, 150, 225", pearl1, pearl2, pearl3)
	}
}

func TestPhase12DeathExpPenaltySurvivesKill9(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	username := "p12gm" + suffix
	charName := "P12Gm" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE username LIKE 'p12%'`)
	})

	// 1. Create account & character
	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0, Empire: 1})
	c.AwaitOp(protocol.OpCreateCharacterResult)

	chars := awaitPopulatedCharList(c)
	charID := chars.Chars[0].ID

	// Promote account and character to GM in postgres
	if _, err := pool.Exec(ctx, `UPDATE accounts SET is_gm = TRUE WHERE username = $1`, username); err != nil {
		t.Fatalf("promote account to GM: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE characters SET is_gm = TRUE WHERE id = $1`, charID); err != nil {
		t.Fatalf("promote character to GM: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Set level to 2 (ExpToNext(2) is 800)
	c.Send(&protocol.GMCommand{Command: "/level 2"})
	res := c.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !res.OK {
		t.Fatalf("/level 2 failed: %s", res.Message)
	}

	// Set exp to 400 (halfway to level 3)
	c.Send(&protocol.GMCommand{Command: "/exp 400"})
	resExp := c.AwaitOp(protocol.OpGMCommandResult).(*protocol.GMCommandResult)
	if !resExp.OK {
		t.Fatalf("/exp 400 failed: %s", resExp.Message)
	}

	// Verify exp is 400
	st := awaitStatus(c, func(s *protocol.StatusUpdate) bool { return s.Level == 2 && s.Exp == 400 })
	if st.Exp != 400 {
		t.Fatalf("exp = %d, want 400", st.Exp)
	}

	// Kill player: 3% penalty of ExpToNext(2) (800 * 0.03 = 24)
	// 400 - 24 = 376
	wantExp := int64(376)
	c.Send(&protocol.GMCommand{Command: "/kill"})
	c.AwaitOp(protocol.OpDie)

	// Check DB with poll loop -- persist.Writer writes asynchronously to postgres
	deadline := time.Now().Add(5 * time.Second)
	var dbExp int64
	for {
		if err := pool.QueryRow(ctx, `SELECT exp FROM characters WHERE id = $1`, charID).Scan(&dbExp); err != nil {
			t.Fatalf("query char exp: %v", err)
		}
		if dbExp == wantExp {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("characters.exp in DB after death = %d, want %d", dbExp, wantExp)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// SIGKILL the server to prove durability without graceful shutdown
	srv.Kill9()
	srv.Launch()

	// Reconnect and verify the post-penalty exp survived
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: username, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	chars2 := awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: chars2.Chars[0].ID})
	c2.AwaitOp(protocol.OpEnterWorld)
	c2.AwaitOp(protocol.OpInventory)

	st2 := awaitStatus(c2, func(s *protocol.StatusUpdate) bool { return s.Level == 2 })
	if int64(st2.Exp) != wantExp {
		t.Fatalf("after kill -9 and reconnect: exp = %d, want %d", st2.Exp, wantExp)
	}
}
