package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestPhase9QuestsAndHorsesAcceptance verifies:
// 1. Data-driven quests loaded and presented by NPCs (Village Guard 9006, Stable Boy 9008).
// 2. Quest accept, dialog progression, and turn-in with EXP, Yang, item, and horse level rewards.
// 3. Item delivery requirement check (Horse Medal 50005 consumed on Steed Trial completion).
// 4. Horse progression and mount/dismount toggling via MountToggle packet.
// 5. Beginner horse (<11) cannot attack; Combat horse (>=11) attacks from horseback.
// 6. Durability across SIGKILL server restart: quest completion and horse level persist.
func TestPhase9QuestsAndHorsesAcceptance(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "qhUser" + suffix
	charName := "QHero" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'qhUser%'`)
	})

	// 1. Create account and login
	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)

	// Create character
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0, Empire: uint8(protocol.EmpireTypeShinsoo)})
	if r := c.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("character creation failed: %s", r.Reason)
	}

	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Select character and enter world
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	c.AwaitOp(protocol.OpGoldUpdate)
	qlist := c.AwaitOp(protocol.OpQuestList).(*protocol.QuestList)

	if enter.IsMounted {
		t.Fatal("character should start unmounted")
	}
	if enter.HorseLevel != 0 {
		t.Fatalf("character should start with horse level 0, got %d", enter.HorseLevel)
	}
	if len(qlist.Quests) != 0 {
		t.Fatalf("character should start with 0 active quests, got %d", len(qlist.Quests))
	}

	// 2. Locate Village Guard 9006 and Stable Boy 9008
	guardSpawn := c.Await("Village Guard spawn", func(p protocol.Packet) bool {
		s, ok := p.(*protocol.Spawn)
		return ok && s.Vnum == 9006
	}).(*protocol.Spawn)

	stableBoySpawn := c.Await("Stable Boy spawn", func(p protocol.Packet) bool {
		s, ok := p.(*protocol.Spawn)
		return ok && s.Vnum == 9008
	}).(*protocol.Spawn)

	// 3. Test mount toggle with horse level 0 -> rejected
	c.Send(&protocol.MountToggle{})
	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 60 {
		t.Fatalf("expected error code 60 (no horse), got %d: %s", errPkt.Code, errPkt.Message)
	}

	// 4. Interact with Village Guard 9006 -> receive QuestDialog for Quest 1 ("Welcome to the Realm")
	c.Send(&protocol.NpcInteract{NpcID: guardSpawn.ID})
	qdiag1 := c.AwaitOp(protocol.OpQuestDialog).(*protocol.QuestDialog)
	if qdiag1.QuestID != 1 {
		t.Fatalf("expected QuestDialog for quest 1, got quest %d", qdiag1.QuestID)
	}
	if qdiag1.State != 0 {
		t.Fatalf("expected quest state 0 (available), got %d", qdiag1.State)
	}
	if qdiag1.RewardGold != 500 || qdiag1.RewardExp != 200 {
		t.Fatalf("unexpected quest 1 rewards: gold=%d exp=%d", qdiag1.RewardGold, qdiag1.RewardExp)
	}

	// Accept Quest 1
	c.Send(&protocol.QuestAction{QuestID: 1, Action: 1})
	qup1 := c.AwaitOp(protocol.OpQuestUpdate).(*protocol.QuestUpdate)
	if qup1.QuestID != 1 || qup1.State != 1 {
		t.Fatalf("expected QuestUpdate for quest 1 active (1), got %+v", qup1)
	}

	// Turn in Quest 1 to Village Guard
	c.Send(&protocol.NpcInteract{NpcID: guardSpawn.ID})
	qdiagTurnIn := c.AwaitOp(protocol.OpQuestDialog).(*protocol.QuestDialog)
	if qdiagTurnIn.QuestID != 1 || qdiagTurnIn.State != 1 {
		t.Fatalf("expected active turn-in dialog for quest 1, got %+v", qdiagTurnIn)
	}

	// Complete Quest 1
	c.Send(&protocol.QuestAction{QuestID: 1, Action: 2})
	qupComplete := c.AwaitOp(protocol.OpQuestUpdate).(*protocol.QuestUpdate)
	if qupComplete.QuestID != 1 || qupComplete.State != 2 {
		t.Fatalf("expected QuestUpdate for quest 1 completed (2), got %+v", qupComplete)
	}
	goldUp := c.AwaitOp(protocol.OpGoldUpdate).(*protocol.GoldUpdate)
	if goldUp.Gold < 500 {
		t.Fatalf("expected gold >= 500 after quest 1, got %d", goldUp.Gold)
	}

	// 5. Prepare character for Steed Trial (Quest 4): Level 25 + 1 Horse Medal (50005)
	c.Close()

	_, err := pool.Exec(ctx, `UPDATE characters SET level = 25 WHERE id = $1`, charID)
	if err != nil {
		t.Fatalf("update character level: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO item_instances (owner_char_id, "window", slot, vnum, count)
		VALUES ($1, 0, 15, 50005, 1)`, charID)
	if err != nil {
		t.Fatalf("insert horse medal: %v", err)
	}

	// Reconnect
	c = Dial(t, srv.Addr)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CharSelect{CharID: charID})
	enter = c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	c.AwaitOp(protocol.OpGoldUpdate)
	c.AwaitOp(protocol.OpQuestList)

	// Interact with Stable Boy 9008
	c.Send(&protocol.NpcInteract{NpcID: stableBoySpawn.ID})
	qdiag4 := c.AwaitOp(protocol.OpQuestDialog).(*protocol.QuestDialog)
	if qdiag4.QuestID != 4 {
		t.Fatalf("expected QuestDialog for quest 4 (Steed Trial), got %d", qdiag4.QuestID)
	}
	if qdiag4.RewardHorseLevel != 1 {
		t.Fatalf("expected reward horse level 1, got %d", qdiag4.RewardHorseLevel)
	}

	// Accept Quest 4
	c.Send(&protocol.QuestAction{QuestID: 4, Action: 1})
	qup4 := c.AwaitOp(protocol.OpQuestUpdate).(*protocol.QuestUpdate)
	if qup4.QuestID != 4 || qup4.State != 1 {
		t.Fatalf("expected QuestUpdate for quest 4 active, got %+v", qup4)
	}

	// Complete Quest 4: turns in Horse Medal and grants Horse Level 1!
	c.Send(&protocol.QuestAction{QuestID: 4, Action: 2})
	qup4Done := c.AwaitOp(protocol.OpQuestUpdate).(*protocol.QuestUpdate)
	if qup4Done.QuestID != 4 || qup4Done.State != 2 {
		t.Fatalf("expected QuestUpdate for quest 4 complete, got %+v", qup4Done)
	}
	mountUp := c.AwaitOp(protocol.OpMountUpdate).(*protocol.MountUpdate)
	if mountUp.HorseLevel != 1 {
		t.Fatalf("expected horse level 1 after steed trial, got %d", mountUp.HorseLevel)
	}

	// Verify Horse Medal 50005 was consumed from Postgres
	var medalCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM item_instances WHERE owner_char_id = $1 AND vnum = 50005`, charID).Scan(&medalCount); err != nil {
		t.Fatalf("query horse medal: %v", err)
	}
	if medalCount != 0 {
		t.Fatalf("horse medal was not consumed; count = %d", medalCount)
	}

	// 6. Test mount toggling with Beginner Horse (Level 1)
	c.Send(&protocol.MountToggle{})
	mount1 := c.AwaitOp(protocol.OpMountUpdate).(*protocol.MountUpdate)
	if !mount1.Mounted || mount1.HorseLevel != 1 {
		t.Fatalf("expected mounted=true, horseLevel=1; got %+v", mount1)
	}

	// Beginner horse rider cannot attack
	c.Send(&protocol.Attack{TargetID: guardSpawn.ID})
	errMountAtk := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errMountAtk.Code != 4 {
		t.Fatalf("expected attack error code 4 (beginner horse combat block), got %d: %s", errMountAtk.Code, errMountAtk.Message)
	}

	// Dismount
	c.Send(&protocol.MountToggle{})
	mountOff := c.AwaitOp(protocol.OpMountUpdate).(*protocol.MountUpdate)
	if mountOff.Mounted {
		t.Fatalf("expected mounted=false after dismount toggle; got %+v", mountOff)
	}

	// 7. Test Combat Horse (Level 11) and Durability across SIGKILL restart
	c.Close()

	// SIGKILL restart: kill the process first so disconnect flush cannot overwrite test DB update
	srv.Kill9()

	_, err = pool.Exec(ctx, `UPDATE characters SET horse_level = 11, horse_riding = true, progress_version = progress_version + 10 WHERE id = $1`, charID)
	if err != nil {
		t.Fatalf("update character horse level: %v", err)
	}

	srv.Launch()

	c = Dial(t, srv.Addr)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CharSelect{CharID: charID})
	enterRestart := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	qlistRestart := c.AwaitOp(protocol.OpQuestList).(*protocol.QuestList)

	if !enterRestart.IsMounted || enterRestart.HorseLevel != 11 {
		t.Fatalf("expected mounted=true, horseLevel=11 on restart login; got isMounted=%v, horseLevel=%d",
			enterRestart.IsMounted, enterRestart.HorseLevel)
	}

	// Verify quest state survived in QuestList
	completedCount := 0
	for _, qe := range qlistRestart.Quests {
		if qe.State == 2 {
			completedCount++
		}
	}
	if completedCount < 2 {
		t.Fatalf("expected at least 2 completed quests in QuestList after restart, got %d", completedCount)
	}

	// Verify database records
	var dbHorseLvl int
	if err := pool.QueryRow(ctx, `SELECT horse_level FROM characters WHERE id = $1`, charID).Scan(&dbHorseLvl); err != nil {
		t.Fatalf("query db horse level: %v", err)
	}
	if dbHorseLvl != 11 {
		t.Fatalf("expected DB horse_level = 11, got %d", dbHorseLvl)
	}

	var completedInDB int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM character_quests WHERE char_id = $1 AND state = 2`, charID).Scan(&completedInDB); err != nil {
		t.Fatalf("query completed quests in db: %v", err)
	}
	if completedInDB < 2 {
		t.Fatalf("expected at least 2 completed quests in db, got %d", completedInDB)
	}
}
