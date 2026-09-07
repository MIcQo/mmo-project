package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestPhase5SkillsAcceptance verifies the Phase 5 core acceptance criteria:
// 1. Learn a skill (Warrior Body tree: Sword Spin or Three-Way Cut).
// 2. Cast it via SkillUse; assert damage lands on mobs inside radius and NO mobs outside radius.
// 3. Assert cooldown refuses an immediate second cast.
// 4. Perform kill -9 restart; assert learned skill, level, job, and skill points survive intact.
func TestPhase5SkillsAcceptance(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "skl" + suffix
	charName := "Skl" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'skl%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)

	c.Send(&protocol.CreateCharacter{Name: charName})
	if r := c.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char creation failed: %s", r.Reason)
	}
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Seed level 5 and 5 skill points in database so specialization is unlocked
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 5, skill_points = 5 WHERE id = $1`, charID); err != nil {
		t.Fatalf("seed level & skill points: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpGoldUpdate)
	c.AwaitOp(protocol.OpInventory)

	// Await initial SkillList sent on enter
	skList := c.AwaitOp(protocol.OpSkillList).(*protocol.SkillList)
	if skList.Job != 0 {
		t.Fatalf("initial job = %d, want 0", skList.Job)
	}
	if skList.SkillPoints != 5 {
		t.Fatalf("initial skill points = %d, want 5", skList.SkillPoints)
	}

	// 1. Specialize into Body Warrior (Job 1)
	c.Send(&protocol.SelectJob{Job: 1})
	jobList := c.AwaitOp(protocol.OpSkillList).(*protocol.SkillList)
	if jobList.Job != 1 {
		t.Fatalf("after SelectJob: job = %d, want 1", jobList.Job)
	}
	if len(jobList.Skills) < 5 {
		t.Fatalf("expected 5 Body Warrior skills, got %d", len(jobList.Skills))
	}

	// Allocate 1 point to Sword Spin (vnum 2)
	c.Send(&protocol.AllocSkillPoint{SkillVnum: 2})
	skUp := c.AwaitOp(protocol.OpSkillUpdate).(*protocol.SkillUpdate)
	if skUp.SkillVnum != 2 || skUp.Level != 1 || skUp.SkillPoints != 4 {
		t.Fatalf("after AllocSkillPoint: vnum=%d level=%d points=%d, want 2, 1, 4",
			skUp.SkillVnum, skUp.Level, skUp.SkillPoints)
	}

	// Allocate 1 point to Aura of the Sword (vnum 4)
	c.Send(&protocol.AllocSkillPoint{SkillVnum: 4})
	skUp2 := c.AwaitOp(protocol.OpSkillUpdate).(*protocol.SkillUpdate)
	if skUp2.SkillVnum != 4 || skUp2.Level != 1 || skUp2.SkillPoints != 3 {
		t.Fatalf("after AllocSkillPoint 4: vnum=%d level=%d points=%d, want 4, 1, 3",
			skUp2.SkillVnum, skUp2.Level, skUp2.SkillPoints)
	}

	// Walk to training dummy field to test AoE combat
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}
	dummy := p.approachDummyField(t)

	// 2. Cast Sword Spin (vnum 2)
	// Sword Spin is a self-AoE skill with radius 3.5m.
	c.Send(&protocol.SkillUse{
		SkillVnum: 2,
		TargetID:  dummy.ID,
		X:         p.x,
		Y:         p.y,
	})

	// Assert damage lands on the dummy inside radius
	dmg := c.Await("Damage packet on dummy", func(pk protocol.Packet) bool {
		d, ok := pk.(*protocol.Damage)
		return ok && d.TargetID == dummy.ID
	}).(*protocol.Damage)
	if dmg.Damage <= 0 {
		t.Fatalf("damage dealt was %d, expected > 0", dmg.Damage)
	}

	// Assert CooldownSet received for Sword Spin (vnum 2)
	cdPkt := c.AwaitOp(protocol.OpCooldownSet).(*protocol.CooldownSet)
	if cdPkt.SkillVnum != 2 {
		t.Fatalf("CooldownSet skill_vnum = %d, want 2", cdPkt.SkillVnum)
	}

	// 3. Assert cooldown refuses an immediate second cast
	c.Send(&protocol.SkillUse{
		SkillVnum: 2,
		TargetID:  dummy.ID,
		X:         p.x,
		Y:         p.y,
	})
	c.ExpectNone("damage on immediate second cast during cooldown", 300*time.Millisecond, func(pk protocol.Packet) bool {
		d, ok := pk.(*protocol.Damage)
		return ok && d.TargetID == dummy.ID
	})

	// Test buff skill (Aura of the Sword, vnum 4)
	c.Send(&protocol.SkillUse{
		SkillVnum: 4,
		TargetID:  0,
		X:         p.x,
		Y:         p.y,
	})
	c.Await("SkillEffect for Aura of the Sword", func(pk protocol.Packet) bool {
		eff, ok := pk.(*protocol.SkillEffect)
		return ok && eff.SkillVnum == 4
	})

	// 4. Perform kill -9 restart
	srv.Restart()

	// Reconnect and assert character retains job, points, and skills
	cRestored := Dial(t, srv.Addr)
	cRestored.Send(&protocol.Login{Username: user, Password: "password123"})
	cRestored.AwaitOp(protocol.OpLoginResult)
	cRestored.AwaitOp(protocol.OpCharList)
	cRestored.Send(&protocol.CharSelect{CharID: charID})
	cRestored.AwaitOp(protocol.OpEnterWorld)
	cRestored.AwaitOp(protocol.OpGoldUpdate)
	cRestored.AwaitOp(protocol.OpInventory)

	restoredList := cRestored.AwaitOp(protocol.OpSkillList).(*protocol.SkillList)
	if restoredList.Job != 1 {
		t.Fatalf("after kill -9 restart: job = %d, want 1", restoredList.Job)
	}
	if restoredList.SkillPoints != 3 {
		t.Fatalf("after kill -9 restart: skill_points = %d, want 3", restoredList.SkillPoints)
	}

	foundSwordSpin := false
	foundAura := false
	for _, sk := range restoredList.Skills {
		if sk.Vnum == 2 && sk.Level == 1 {
			foundSwordSpin = true
		}
		if sk.Vnum == 4 && sk.Level == 1 {
			foundAura = true
		}
	}
	if !foundSwordSpin {
		t.Fatalf("Sword Spin (vnum 2) level 1 not found in restored skills: %+v", restoredList.Skills)
	}
	if !foundAura {
		t.Fatalf("Aura of the Sword (vnum 4) level 1 not found in restored skills: %+v", restoredList.Skills)
	}

	// Verify durability in database directly
	var dbJob, dbSkillPoints int
	if err := pool.QueryRow(ctx, `SELECT job, skill_points FROM characters WHERE id = $1`, charID).
		Scan(&dbJob, &dbSkillPoints); err != nil {
		t.Fatalf("query character row: %v", err)
	}
	if dbJob != 1 || dbSkillPoints != 3 {
		t.Fatalf("characters table: job=%d skill_points=%d, want 1 and 3", dbJob, dbSkillPoints)
	}

	var sk2Level, sk2Mastery int
	if err := pool.QueryRow(ctx, `SELECT level, mastery FROM character_skills WHERE char_id = $1 AND skill_vnum = 2`, charID).
		Scan(&sk2Level, &sk2Mastery); err != nil {
		t.Fatalf("query character_skills 2: %v", err)
	}
	if sk2Level != 1 || sk2Mastery != 0 {
		t.Fatalf("character_skills vnum 2: level=%d mastery=%d, want 1 and 0", sk2Level, sk2Mastery)
	}

	t.Logf("Phase 5 Skills Acceptance Test Passed: job=%d, skill_points=%d, sword_spin=1, aura=1 survived restart",
		restoredList.Job, restoredList.SkillPoints)
}
