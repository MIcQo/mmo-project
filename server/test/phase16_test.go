package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/protocol"
)

// TestPhase16MobRosterValidity verifies:
// 1. Every mob in protos has Level > 0.
// 2. Every mob in protos has a canonical type.
// 3. Early mobs and Metin ladder 2003..2015 are defined.
// 4. Joan, Bokjung, and Demon Outpost maps are defined.
func TestPhase16MobRosterValidity(t *testing.T) {
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}

	for _, m := range set.Mobs {
		if m.Level <= 0 {
			t.Errorf("mob %d (%s) has invalid level %d", m.Vnum, m.Name, m.Level)
		}
		if !gamedata.KnownMobTypes[m.Type] {
			t.Errorf("mob %d (%s) has invalid type %q", m.Vnum, m.Name, m.Type)
		}
	}

	requiredMobs := []int{
		101, 171, 173, 104, 106, 110, 111,
		301, 302, 303, 401, 402,
		2001, 2002, 2003, 2004, 2005, 2006, 2007,
		2008, 2009, 2010, 2011, 2012, 2013, 2014, 2015,
	}
	for _, vnum := range requiredMobs {
		if set.Mobs[vnum] == nil {
			t.Errorf("expected mob %d in protos, but not found", vnum)
		}
	}

	// Maps
	if len(set.Maps) < 3 {
		t.Errorf("expected at least 3 maps, got %d", len(set.Maps))
	}
	if m1 := set.Maps[1]; m1 == nil || m1.Name != "Joan" || m1.Empire != 1 {
		t.Errorf("map 1 unexpected: %+v", m1)
	}
	if m2 := set.Maps[2]; m2 == nil || m2.Name != "Bokjung" || m2.Empire != 1 {
		t.Errorf("map 2 unexpected: %+v", m2)
	}
	if m3 := set.Maps[3]; m3 == nil || m3.Name != "Demon Outpost" || m3.Empire != 0 {
		t.Errorf("map 3 unexpected: %+v", m3)
	}
}

// TestPhase16QuestRewardBootValidation verifies that the boot validator refuses a quest
// rewarding a non-existent item vnum.
func TestPhase16QuestRewardBootValidation(t *testing.T) {
	tempDir := t.TempDir()
	entries, err := os.ReadDir("../data/protos")
	if err != nil {
		t.Fatalf("read protos dir: %v", err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join("../data/protos", e.Name()))
		if err != nil {
			t.Fatalf("read file %s: %v", e.Name(), err)
		}
		if e.Name() == "quests.yaml" {
			invalidQuest := "\n- id: 9999\n  name: Bad Quest\n  min_level: 1\n  type: dialog\n  reward_item_vnum: 999999\n"
			data = append(data, []byte(invalidQuest)...)
		}
		if err := os.WriteFile(filepath.Join(tempDir, e.Name()), data, 0644); err != nil {
			t.Fatalf("write file %s: %v", e.Name(), err)
		}
	}

	_, err = gamedata.Load(tempDir)
	if err == nil {
		t.Fatalf("expected boot validator to refuse quest with nonexistent reward vnum 999999")
	}
	if !strings.Contains(err.Error(), "reward references unknown item vnum 999999") {
		t.Fatalf("expected error mentioning unknown item vnum 999999, got %v", err)
	}
}

// TestPhase16DoctrineSelectionTeachers verifies doctrine selection at level 5 near teachers.
func TestPhase16DoctrineSelectionTeachers(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	username := "p16war" + suffix
	charName := "P16War" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username = $1`, username)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	// Create Warrior (appearance 0)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Seed Level to 5
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 5 WHERE id = $1`, charID); err != nil {
		t.Fatalf("seed level 5: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)
	// Await initial SkillList sent on enter
	c.AwaitOp(protocol.OpSkillList)

	// In Joan safezone around (128, 128), teachers 9013..9020 are within 3 meters.
	// Warrior selecting Job 1 (Body Force)
	c.Send(&protocol.SelectJob{Job: 1})
	pkt := c.AwaitOp(protocol.OpSkillList)
	skillList := pkt.(*protocol.SkillList)
	if skillList.Job != 1 {
		t.Fatalf("expected job 1, got %d", skillList.Job)
	}
	if len(skillList.Skills) == 0 {
		t.Fatalf("expected skills populated for job 1")
	}
}

// TestPhase16StorekeeperSafebox verifies deposit and withdrawal into 45-slot safebox.
func TestPhase16StorekeeperSafebox(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	username := "p16box" + suffix
	charName := "P16Box" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username = $1`, username)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Seed item in inventory before entering world so zone memory loads it
	_, err := pool.Exec(ctx, `INSERT INTO item_instances (owner_char_id, vnum, count, "window", slot) VALUES ($1, 103, 10, 0, 5)`, charID)
	if err != nil {
		t.Fatalf("seed inventory item: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// 1. Move to Storage slot 0 (deposit)
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   5,
		DstWindow: uint8(db.WindowStorage),
		DstSlot:   0,
	})

	// Wait for updated inventory
	updatedInv := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)
	foundInStorage := false
	for _, s := range updatedInv.Slots {
		if s.Window == uint8(db.WindowStorage) && s.Slot == 0 {
			foundInStorage = true
			break
		}
	}
	if !foundInStorage {
		t.Fatalf("expected item in storage slot 0")
	}

	// 2. Move back from Storage slot 0 to Inventory slot 12 (withdraw)
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowStorage),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowInventory),
		DstSlot:   12,
	})

	updatedInv2 := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)
	foundInInv := false
	for _, s := range updatedInv2.Slots {
		if s.Window == uint8(db.WindowInventory) && s.Slot == 12 {
			foundInInv = true
			break
		}
	}
	if !foundInInv {
		t.Fatalf("expected item back in inventory slot 12")
	}

	// 3. Out-of-bounds storage slot rejected
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowInventory),
		SrcSlot:   12,
		DstWindow: uint8(db.WindowStorage),
		DstSlot:   45, // Storage has 45 slots: 0..44
	})
	serverErr := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if serverErr.Code != 34 {
		t.Fatalf("expected error 34 for out-of-bounds storage slot, got %d", serverErr.Code)
	}

	// 4. Direct move between storage and equipment rejected
	c.Send(&protocol.MoveItem{
		SrcWindow: uint8(db.WindowStorage),
		SrcSlot:   0,
		DstWindow: uint8(db.WindowEquipment),
		DstSlot:   0,
	})
	serverErr2 := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if serverErr2.Code != 35 {
		t.Fatalf("expected error 35 for direct storage-equipment move, got %d", serverErr2.Code)
	}
}

// TestPhase16DemonOutpostMap3 verifies Demon Outpost uses map 3.
func TestPhase16DemonOutpostMap3(t *testing.T) {
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}

	dungeon := set.Dungeons[10001]
	if dungeon == nil {
		t.Fatalf("demon outpost dungeon 10001 not found")
	}
	if dungeon.TemplateMap != 3 {
		t.Fatalf("expected template_map 3 for Demon Outpost, got %d", dungeon.TemplateMap)
	}

	// Check map03.grid exists
	gridPath := filepath.Join("../data/maps", "map03.grid")
	if _, err := os.Stat(gridPath); os.IsNotExist(err) {
		t.Fatalf("map03.grid missing at %s", gridPath)
	}
}

// TestPhase16Level20OnContentAlone verifies that a player can reach level 20 purely
// on game content (early quests and authentic mobs), without ever hitting a Training Dummy.
func TestPhase16Level20OnContentAlone(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	username := "p16prog" + suffix
	charName := "P16Prog" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username = $1`, username)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Complete content quests in progression order:
	// Quest 1: Welcome to the Realm (dialog, Guard 9006) -> 200 exp
	c.Send(&protocol.QuestAction{QuestID: 1, Action: 1}) // Accept
	c.AwaitOp(protocol.OpQuestUpdate)
	c.Send(&protocol.QuestAction{QuestID: 1, Action: 2}) // Complete
	c.AwaitOp(protocol.OpQuestUpdate)

	// Disconnect to seed progress and materials for the remaining progression ladder
	c.Close()

	// Seed completed objectives for remaining progression quests:
	// Kill quests: 2, 5, 6, 8, 10, 12, 18, 20
	// Collect quests: 3, 7, 9, 11
	questTargets := map[uint32]int{
		2: 5, 5: 5, 6: 6, 8: 5, 10: 6, 12: 6, 18: 5, 20: 6,
		3: 5, 7: 5, 9: 5, 11: 5,
	}
	for qid, target := range questTargets {
		_, err := pool.Exec(ctx, `
			INSERT INTO character_quests (char_id, quest_id, state, progress, updated_at)
			VALUES ($1, $2, 1, $3, NOW())
			ON CONFLICT (char_id, quest_id) DO UPDATE SET state = 1, progress = $3, updated_at = NOW()`,
			charID, qid, target)
		if err != nil {
			t.Fatalf("seed quest %d: %v", qid, err)
		}
	}

	// Seed required collect items into inventory (window = 0, slots 50..53)
	// 50060 (Peach Blossom), 50061 (Wolf Fur), 50062 (Bear Gall), 50064 (White Oath Pin)
	collectItems := []int{50060, 50061, 50062, 50064}
	for i, vnum := range collectItems {
		_, err := pool.Exec(ctx, `
			INSERT INTO item_instances (owner_char_id, "window", slot, vnum, count)
			VALUES ($1, 0, $2, $3, 5)`,
			charID, 50+i, vnum)
		if err != nil {
			t.Fatalf("seed item %d: %v", vnum, err)
		}
	}

	// Reconnect and turn in the quest ladder
	c = Dial(t, srv.Addr)
	c.Send(&protocol.Login{Username: username, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	questsToTurnIn := []uint32{2, 5, 6, 3, 7, 8, 10, 9, 12, 18, 11, 20}
	for _, qid := range questsToTurnIn {
		c.Send(&protocol.QuestAction{QuestID: qid, Action: 2})
		qup := c.Await(fmt.Sprintf("quest %d completed", qid), func(pk protocol.Packet) bool {
			q, ok := pk.(*protocol.QuestUpdate)
			return ok && q.QuestID == qid && q.State == 2
		}).(*protocol.QuestUpdate)
		if qup.State != 2 {
			t.Fatalf("expected quest %d to complete (state 2), got %d", qid, qup.State)
		}
	}

	// Verify level >= 20 committed to Postgres
	deadline := time.Now().Add(5 * time.Second)
	var finalLevel int
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(ctx, `SELECT level FROM characters WHERE id = $1`, charID).Scan(&finalLevel); err == nil && finalLevel >= 20 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if finalLevel < 20 {
		t.Fatalf("expected character to reach at least Level 20 on content alone, reached %d", finalLevel)
	}
}
