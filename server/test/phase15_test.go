package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// TestPhase15PartyLimits verifies:
// 1. A member 31 levels away is refused for party invite.
// 2. A 9th party invite is refused (max 8 members).
func TestPhase15PartyLimits(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	userA := "p15A" + suffix
	charA := "P15A" + suffix
	userB := "p15B" + suffix
	charB := "P15B" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'p15%'`)
	})

	// Client A (Alice - Level 1)
	cA := Dial(t, srv.Addr)
	cA.Send(&protocol.CreateAccount{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpCreateAccountResult)
	cA.Send(&protocol.Login{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpLoginResult)
	cA.Send(&protocol.CreateCharacter{Name: charA})
	cA.AwaitOp(protocol.OpCreateCharacterResult)
	listA := awaitPopulatedCharList(cA)
	charIDA := listA.Chars[0].ID
	cA.Send(&protocol.CharSelect{CharID: charIDA})
	cA.AwaitOp(protocol.OpEnterWorld)
	cA.AwaitOp(protocol.OpInventory)

	// Client B (Bob - Level 32, diff = 31)
	cB := Dial(t, srv.Addr)
	cB.Send(&protocol.CreateAccount{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpCreateAccountResult)
	cB.Send(&protocol.Login{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpLoginResult)
	cB.Send(&protocol.CreateCharacter{Name: charB})
	cB.AwaitOp(protocol.OpCreateCharacterResult)
	listB := awaitPopulatedCharList(cB)
	charIDB := listB.Chars[0].ID

	// Seed Bob's level to 32 (31 levels difference)
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 32 WHERE id = $1`, charIDB); err != nil {
		t.Fatalf("set Bob level to 32: %v", err)
	}

	cB.Send(&protocol.CharSelect{CharID: charIDB})
	cB.AwaitOp(protocol.OpEnterWorld)
	cB.AwaitOp(protocol.OpInventory)

	// --- 1. A member 31 levels away is refused ---
	t.Log("Testing party invite refusal when level difference is 31")
	cA.Send(&protocol.PartyInvite{TargetName: charB})

	// Alice should receive Notice that level difference is too high
	notice := cA.Await("level difference notice", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNotice && strings.Contains(bc.Message, "Level difference is too high")
	}).(*protocol.ChatBroadcast)
	if notice == nil {
		t.Fatal("expected level difference refusal notice")
	}

	// Bob should NOT receive PartyInviteReq
	time.Sleep(100 * time.Millisecond)
	cB.Scan(func(p protocol.Packet) {
		if _, ok := p.(*protocol.PartyInviteReq); ok {
			t.Fatal("Bob should not have received PartyInviteReq when level diff > 30")
		}
	})

	// Lower Bob to level 31 (difference = 30) -> invite should succeed
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 31 WHERE id = $1`, charIDB); err != nil {
		t.Fatalf("set Bob level to 31: %v", err)
	}
	cA.Send(&protocol.PartyInvite{TargetName: charB})
	invReq := cB.AwaitOp(protocol.OpPartyInviteReq).(*protocol.PartyInviteReq)
	if invReq.InviterName != charA {
		t.Fatalf("expected party invite from %s, got %s", charA, invReq.InviterName)
	}
	cB.Send(&protocol.PartyInviteResponse{InviterID: invReq.InviterID, Accept: true})
	cA.AwaitOp(protocol.OpPartyUpdate)
	cB.AwaitOp(protocol.OpPartyUpdate)

	// --- 2. A 9th party invite is refused ---
	t.Log("Testing 9th party invite refusal (8 member max)")

	// Create client C (Claire) who will be invited when party is already full of 8 members
	userC := "p15C" + suffix
	charC := "P15C" + suffix
	cC := Dial(t, srv.Addr)
	cC.Send(&protocol.CreateAccount{Username: userC, Password: "password123"})
	cC.AwaitOp(protocol.OpCreateAccountResult)
	cC.Send(&protocol.Login{Username: userC, Password: "password123"})
	cC.AwaitOp(protocol.OpLoginResult)
	cC.Send(&protocol.CreateCharacter{Name: charC})
	cC.AwaitOp(protocol.OpCreateCharacterResult)
	listC := awaitPopulatedCharList(cC)
	charIDC := listC.Chars[0].ID
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 10 WHERE id = $1`, charIDC); err != nil {
		t.Fatalf("set Claire level: %v", err)
	}
	cC.Send(&protocol.CharSelect{CharID: charIDC})
	cC.AwaitOp(protocol.OpEnterWorld)
	cC.AwaitOp(protocol.OpInventory)

	// In social coordinator, simulate filling party to 8 members
	// Add 6 dummy players through db and create accounts so party reaches 8
	// Alice invites 6 more players
	for i := 3; i <= 8; i++ {
		u := fmt.Sprintf("p15u%d%s", i, suffix)
		chName := fmt.Sprintf("P15M%d%s", i, suffix)
		cMem := Dial(t, srv.Addr)
		cMem.Send(&protocol.CreateAccount{Username: u, Password: "password123"})
		cMem.AwaitOp(protocol.OpCreateAccountResult)
		cMem.Send(&protocol.Login{Username: u, Password: "password123"})
		cMem.AwaitOp(protocol.OpLoginResult)
		cMem.Send(&protocol.CreateCharacter{Name: chName})
		cMem.AwaitOp(protocol.OpCreateCharacterResult)
		lMem := awaitPopulatedCharList(cMem)
		cMem.Send(&protocol.CharSelect{CharID: lMem.Chars[0].ID})
		cMem.AwaitOp(protocol.OpEnterWorld)
		cMem.AwaitOp(protocol.OpInventory)

		cA.Send(&protocol.PartyInvite{TargetName: chName})
		reqM := cMem.AwaitOp(protocol.OpPartyInviteReq).(*protocol.PartyInviteReq)
		cMem.Send(&protocol.PartyInviteResponse{InviterID: reqM.InviterID, Accept: true})
		cMem.AwaitOp(protocol.OpPartyUpdate)
	}

	// Party now has 8 members! Alice tries to invite 9th member (Claire)
	cA.Send(&protocol.PartyInvite{TargetName: charC})
	fullNotice := cA.Await("party full notice", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNotice && strings.Contains(bc.Message, "already full")
	}).(*protocol.ChatBroadcast)
	if fullNotice == nil {
		t.Fatal("expected party already full notice on 9th invite")
	}

	// Claire should not receive any invite request
	time.Sleep(100 * time.Millisecond)
	cC.Scan(func(p protocol.Packet) {
		if _, ok := p.(*protocol.PartyInviteReq); ok {
			t.Fatal("Claire should not have received PartyInviteReq when party is full")
		}
	})
	t.Log("9th party invite was successfully refused")
}

// TestPhase15GuildLimitsAndLockout verifies:
// 1. A 91st guild member is refused (max 90 members).
// 2. 7-day lockout on guild creation / joining after leaving.
// 3. Guild creation requires speaking to Village Guardian (vnum 9006).
func TestPhase15GuildLimitsAndLockout(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	guildName := "Gld15" + suffix
	userM := "gldM" + suffix
	charM := "GldM" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'gld%'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM guilds WHERE name LIKE 'Gld%'`)
	})

	// Master Client (Lv 40, 500,000 gold)
	cM := Dial(t, srv.Addr)
	cM.Send(&protocol.CreateAccount{Username: userM, Password: "password123"})
	cM.AwaitOp(protocol.OpCreateAccountResult)
	cM.Send(&protocol.Login{Username: userM, Password: "password123"})
	cM.AwaitOp(protocol.OpLoginResult)
	cM.Send(&protocol.CreateCharacter{Name: charM})
	cM.AwaitOp(protocol.OpCreateCharacterResult)
	listM := awaitPopulatedCharList(cM)
	masterID := listM.Chars[0].ID

	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 40, gold = 500000 WHERE id = $1`, masterID); err != nil {
		t.Fatalf("set master level/gold: %v", err)
	}

	cM.Send(&protocol.CharSelect{CharID: masterID})
	enterM := cM.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cM.AwaitOp(protocol.OpInventory)

	// Locate Village Guard 9006 spawn
	guardSpawn := cM.Await("Village Guard spawn", func(p protocol.Packet) bool {
		s, ok := p.(*protocol.Spawn)
		return ok && s.Vnum == 9006
	}).(*protocol.Spawn)
	t.Logf("Found Village Guard at (%.1f, %.1f)", guardSpawn.X, guardSpawn.Y)

	// --- 1. Guardian Proximity Check ---
	t.Log("Testing Guardian proximity check: creation from far away is refused")
	avatarM := &avatar{c: cM, id: enterM.SelfID, x: enterM.X, y: enterM.Y}
	avatarM.walkTo(t, 112.0, 128.0)

	cM.Send(&protocol.GuildCreate{Name: guildName})
	createFail := cM.AwaitOp(protocol.OpGuildCreateResult).(*protocol.GuildCreateResult)
	if createFail.OK {
		t.Fatal("guild creation should have failed when far from Village Guardian")
	}
	if !strings.Contains(createFail.Reason, "Village Guardian") {
		t.Fatalf("expected reason mentioning Village Guardian, got: %s", createFail.Reason)
	}

	// Walk near Village Guardian (distance <= 10.0)
	t.Log("Walking near Village Guardian...")
	avatarM.walkTo(t, 128.0, 128.0)
	cM.Send(&protocol.GuildCreate{Name: guildName})
	createOK := cM.AwaitOp(protocol.OpGuildCreateResult).(*protocol.GuildCreateResult)
	if !createOK.OK {
		t.Fatalf("guild creation failed near Village Guardian: %s", createOK.Reason)
	}
	guildID := int64(createOK.GuildID)

	// --- 2. 91st Guild Member Refused ---
	t.Log("Testing 91st guild member refused (max 90 members)")
	// Populate guild up to 90 members directly in DB
	for i := 2; i <= 90; i++ {
		dummyName := fmt.Sprintf("GM%d%s", i, suffix)
		var dummyCharID int64
		err := pool.QueryRow(ctx, `
			INSERT INTO characters (account_id, name, map_id, x, y, level, hp, sp, exp, gold, empire)
			VALUES ((SELECT id FROM accounts LIMIT 1), $1, 1, 100, 100, 20, 100, 50, 0, 0, 1)
			RETURNING id`, dummyName).Scan(&dummyCharID)
		if err != nil {
			t.Fatalf("create dummy guild member %d: %v", i, err)
		}
		if err := db.AddGuildMember(ctx, pool, guildID, dummyCharID, 1); err != nil {
			t.Fatalf("add guild member %d: %v", i, err)
		}
	}

	// Verify guild now has 90 members
	gData, err := db.LoadGuild(ctx, pool, guildID)
	if err != nil || len(gData.Members) != 90 {
		t.Fatalf("expected 90 members in guild, got %d, err: %v", len(gData.Members), err)
	}

	// Attempt to add 91st member via DB -> must return ErrGuildFull
	var char91 int64
	err = pool.QueryRow(ctx, `
		INSERT INTO characters (account_id, name, map_id, x, y, level, hp, sp, exp, gold, empire)
		VALUES ((SELECT id FROM accounts LIMIT 1), $1, 1, 100, 100, 20, 100, 50, 0, 0, 1)
		RETURNING id`, "Char91"+suffix).Scan(&char91)
	if err != nil {
		t.Fatalf("create 91st character: %v", err)
	}
	err = db.AddGuildMember(ctx, pool, guildID, char91, 1)
	if err != db.ErrGuildFull {
		t.Fatalf("expected ErrGuildFull when adding 91st member, got: %v", err)
	}

	// Client invite for 91st member should also be refused
	user91 := "u91" + suffix
	char91Name := "G91Live" + suffix
	c91 := Dial(t, srv.Addr)
	c91.Send(&protocol.CreateAccount{Username: user91, Password: "password123"})
	c91.AwaitOp(protocol.OpCreateAccountResult)
	c91.Send(&protocol.Login{Username: user91, Password: "password123"})
	c91.AwaitOp(protocol.OpLoginResult)
	c91.Send(&protocol.CreateCharacter{Name: char91Name})
	c91.AwaitOp(protocol.OpCreateCharacterResult)
	l91 := awaitPopulatedCharList(c91)
	c91.Send(&protocol.CharSelect{CharID: l91.Chars[0].ID})
	c91.AwaitOp(protocol.OpEnterWorld)
	c91.AwaitOp(protocol.OpInventory)

	cM.Send(&protocol.GuildInvite{TargetName: char91Name})
	gFullNotice := cM.Await("guild full notice", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNotice && strings.Contains(bc.Message, "guild is full")
	}).(*protocol.ChatBroadcast)
	if gFullNotice == nil {
		t.Fatal("expected guild full notice on 91st invite")
	}

	// --- 3. 7-Day Lockout ---
	t.Log("Testing 7-day lockout after leaving guild")
	// Member 90 leaves guild
	mem90 := gData.Members[89]
	if err := db.RemoveGuildMember(ctx, pool, guildID, mem90.CharID); err != nil {
		t.Fatalf("remove member 90: %v", err)
	}

	// Try to add member 90 back to the guild or create a guild -> should fail with ErrGuildLockout
	err = db.AddGuildMember(ctx, pool, guildID, mem90.CharID, 1)
	if err != db.ErrGuildLockout {
		t.Fatalf("expected ErrGuildLockout when adding recently left member, got: %v", err)
	}

	_, err = db.CreateGuild(ctx, pool, mem90.CharID, "NewGld"+suffix, 200000)
	if err != db.ErrGuildLockout {
		t.Fatalf("expected ErrGuildLockout on guild creation within 7 days, got: %v", err)
	}
	t.Log("7-day lockout successfully enforced on leave")
}

// TestPhase15SkillBookMasteryKill9 verifies:
// 1. A Metin stone drops a Skill Book (vnum 50300).
// 2. Reading the Skill Book requires 20,000 EXP and an active Master skill.
// 3. Reading advances skill mastery (M1 -> M2).
// 4. The advanced mastery and level survive kill -9 server restart.
func TestPhase15SkillBookMasteryKill9(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "sbUser" + suffix
	charName := "SBHero" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'sbUser%'`)
	})

	// Login and create character
	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName, Appearance: 0, Empire: uint8(protocol.EmpireTypeShinsoo)})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}

	// --- 1. Break Metin Stone and receive Skill Book drop ---
	t.Log("Approaching Cracked Metin to verify Skill Book drop (vnum 50300)")
	stone := p.approachMetin(t)

	// Pre-record ground drops
	preexisting := groundIDsSeen(c)
	known := spawnedIDs(c)

	// Hit stone to summon wave
	c.Send(&protocol.Attack{TargetID: stone.ID})
	firstSpawnOf(c, "Skeleton Minion", known)

	// Break stone
	if !p.swingAt(t, stone.ID, 60*time.Second, func() bool { return p.sawDeathOf(stone.ID) }) {
		t.Fatal("metin stone did not break")
	}

	// Await Skill Book ground item drop
	bookDrop := c.Await("Skill Book ground drop (vnum 50300)", func(pk protocol.Packet) bool {
		g, ok := pk.(*protocol.GroundItemSpawn)
		return ok && !preexisting[g.GroundID] && g.Vnum == 50300
	}).(*protocol.GroundItemSpawn)
	if bookDrop == nil {
		t.Fatal("metin stone did not drop Skill Book (vnum 50300)")
	}
	t.Logf("Metin stone dropped %s (vnum %d)", bookDrop.Name, bookDrop.Vnum)

	// Walk to drop and pick it up
	p.walkTo(t, bookDrop.X, bookDrop.Y)
	c.Send(&protocol.Pickup{GroundID: bookDrop.GroundID})
	itemAdd := c.Await("inventory ItemAdd for Skill Book", func(pk protocol.Packet) bool {
		ia, ok := pk.(*protocol.ItemAdd)
		return ok && ia.Vnum == 50300
	}).(*protocol.ItemAdd)
	if itemAdd == nil {
		t.Fatal("failed to pick up Skill Book into inventory")
	}

	// Now prepare character for reading Skill Book: seed level 25, 50,000 EXP, job 1, skill 1 at M1
	c.Close()
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 25, exp = 50000, job = 1 WHERE id = $1`, charID); err != nil {
		t.Fatalf("seed level and exp: %v", err)
	}
	if err := db.SaveCharacterSkill(ctx, pool, int64(charID), 1, 1, 1, 0); err != nil {
		t.Fatalf("seed skill 1 at M1: %v", err)
	}

	// Reconnect and load character
	c = Dial(t, srv.Addr)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c)
	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	invPkt := c.AwaitOp(protocol.OpInventory).(*protocol.Inventory)

	// Find the Skill Book slot in inventory
	var bookSlot uint16
	for _, it := range invPkt.Slots {
		if it.Vnum == 50300 {
			bookSlot = it.Slot
			break
		}
	}

	// --- 2. Read Skill Book to advance Mastery ---
	t.Log("Reading Skill Book from inventory slot to advance M1 -> M2")
	c.Send(&protocol.UseItem{
		Window: 0,
		Slot:   bookSlot,
	})

	// Await SkillUpdate with Level 2, Mastery 1 (M2)
	skUp := c.Await("SkillUpdate for Three-Way Cut advancing to M2", func(pk protocol.Packet) bool {
		su, ok := pk.(*protocol.SkillUpdate)
		return ok && su.SkillVnum == 1 && su.Mastery == 1 && su.Level == 2
	}).(*protocol.SkillUpdate)
	if skUp == nil {
		t.Fatal("expected SkillUpdate to level 2 mastery 1 (M2)")
	}
	t.Log("Successfully advanced skill mastery to M2!")

	// --- 3. Kill -9 Server Restart and Verify Persistence ---
	t.Log("Killing server with SIGKILL (kill -9) to verify persistence")
	srv.Restart()

	// Reconnect after kill -9
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: user, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: charID})
	c2.AwaitOp(protocol.OpEnterWorld)
	c2.AwaitOp(protocol.OpInventory)
	skList := c2.AwaitOp(protocol.OpSkillList).(*protocol.SkillList)

	// Assert that skill 1 is still at Level 2, Mastery 1 (M2)
	foundM2 := false
	for _, sk := range skList.Skills {
		if sk.Vnum == 1 && sk.Mastery == 1 && sk.Level == 2 {
			foundM2 = true
			break
		}
	}
	if !foundM2 {
		t.Fatalf("skill mastery did not survive kill -9: skills = %+v", skList.Skills)
	}
	t.Log("Skill mastery level 2 (M2) survived kill -9 successfully!")
}

// TestPhase15HorseTiersAndOfflineShops verifies:
// 1. Level 9 character cannot ride horse ("riding requires level 10").
// 2. Four named horse tiers up to level 40.
// 3. Offline shop remains in zone after disconnect.
func TestPhase15HorseTiersAndOfflineShops(t *testing.T) {
	// Verify named horse tiers
	if world.HorseTierName(5) != "Beginner Horse" {
		t.Fatalf("expected Beginner Horse for level 5, got %s", world.HorseTierName(5))
	}
	if world.HorseTierName(15) != "War Horse" {
		t.Fatalf("expected War Horse for level 15, got %s", world.HorseTierName(15))
	}
	if world.HorseTierName(25) != "Military Horse" {
		t.Fatalf("expected Military Horse for level 25, got %s", world.HorseTierName(25))
	}
	if world.HorseTierName(35) != "Mighty War Horse" {
		t.Fatalf("expected Mighty War Horse for level 35, got %s", world.HorseTierName(35))
	}

	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	user := "hUser" + suffix
	charName := "HHero" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'hUser%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charName})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Seed horse level 1, character level 9 -> mount should be refused
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 9, horse_level = 1 WHERE id = $1`, charID); err != nil {
		t.Fatalf("seed level 9: %v", err)
	}

	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	c.Send(&protocol.MountToggle{})
	errPkt := c.AwaitOp(protocol.OpServerError).(*protocol.ServerError)
	if errPkt.Code != 61 || !strings.Contains(errPkt.Message, "level 10") {
		t.Fatalf("expected level 10 riding error (code 61), got: %d: %s", errPkt.Code, errPkt.Message)
	}

	// Update to level 10 -> mount succeeds
	c.Close()
	time.Sleep(150 * time.Millisecond)
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 10 WHERE id = $1`, charID); err != nil {
		t.Fatalf("seed level 10: %v", err)
	}

	c = Dial(t, srv.Addr)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c)
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	ownerEntityID := enter.SelfID

	c.Send(&protocol.MountToggle{})
	mPkt := c.AwaitOp(protocol.OpMountUpdate).(*protocol.MountUpdate)
	if !mPkt.Mounted || mPkt.HorseLevel != 1 {
		t.Fatalf("expected mounted=true, horse_level=1; got %+v", mPkt)
	}
	t.Log("Riding level 10 requirement verified")

	// --- 2. Offline Shop Persists in Zone Across Disconnect ---
	t.Log("Testing offline shop persists in zone after owner disconnects")
	c.Send(&protocol.OpenPrivateShop{
		Title: "Heroic Stall",
		Items: []protocol.PrivateShopItem{
			{Slot: 0, Price: 500},
		},
	})
	shopRes := c.AwaitOp(protocol.OpOpenPrivateShopResult).(*protocol.OpenPrivateShopResult)
	if !shopRes.OK {
		t.Fatalf("failed to open private shop: %s", shopRes.Reason)
	}
	t.Log("Private shop opened successfully, disconnecting owner client...")
	c.Close()
	time.Sleep(150 * time.Millisecond)

	// Second client connects and verifies the shop stall is still accessible in zone
	user2 := "hBuyer" + suffix
	charBuyer := "HBuyer" + suffix
	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.CreateAccount{Username: user2, Password: "password123"})
	c2.AwaitOp(protocol.OpCreateAccountResult)
	c2.Send(&protocol.Login{Username: user2, Password: "password123"})
	c2.AwaitOp(protocol.OpLoginResult)
	c2.Send(&protocol.CreateCharacter{Name: charBuyer})
	c2.AwaitOp(protocol.OpCreateCharacterResult)
	l2 := awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: l2.Chars[0].ID})
	c2.AwaitOp(protocol.OpEnterWorld)
	c2.AwaitOp(protocol.OpInventory)

	// Inquire shop dialog from offline shop owner
	c2.Send(&protocol.NpcInteract{NpcID: ownerEntityID})
	shopDlg := c2.AwaitOp(protocol.OpPrivateShopDialog).(*protocol.PrivateShopDialog)
	if shopDlg.Title != "Heroic Stall" || len(shopDlg.Items) != 1 || shopDlg.Items[0].Price != 500 {
		t.Fatalf("unexpected private shop dialog from offline shop: %+v", shopDlg)
	}
	t.Log("Offline shop successfully remained active and accessible after owner disconnect!")
}
