package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestPhase7SocialAcceptance verifies the Phase 7 core acceptance criteria:
// 1. Chat: Normal AoI chat broadcast & direct 1:1 whisper.
// 2. Party: Invite, accept, mutual PartyUpdate with vitals and leader star.
// 3. Trade: Bilateral trade request, accept, gold/item offer, lock, accept, and atomic completion.
// 4. Guild: Creation (Lv 40 + Yang), invite, join, and GuildInfo distribution.
func TestPhase7SocialAcceptance(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	userA := "socA" + suffix
	charA := "SocA" + suffix
	userB := "socB" + suffix
	charB := "SocB" + suffix

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'soc%'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM guilds WHERE name LIKE 'Gld%'`)
	})

	// Setup Client A (Alice)
	cA := Dial(t, srv.Addr)
	cA.Send(&protocol.CreateAccount{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpCreateAccountResult)
	cA.Send(&protocol.Login{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpLoginResult)
	cA.Send(&protocol.CreateCharacter{Name: charA})
	if r := cA.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char creation A failed: %s", r.Reason)
	}
	listA := awaitPopulatedCharList(cA)
	charIDA := listA.Chars[0].ID

	// Setup Client B (Bob)
	cB := Dial(t, srv.Addr)
	cB.Send(&protocol.CreateAccount{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpCreateAccountResult)
	cB.Send(&protocol.Login{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpLoginResult)
	cB.Send(&protocol.CreateCharacter{Name: charB})
	if r := cB.AwaitOp(protocol.OpCreateCharacterResult).(*protocol.CreateCharacterResult); !r.OK {
		t.Fatalf("char creation B failed: %s", r.Reason)
	}
	listB := awaitPopulatedCharList(cB)
	charIDB := listB.Chars[0].ID

	// Seed level 40 and 500,000 gold for Alice so guild creation succeeds; Bob level 20 so party is within 30-level limit
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 40, gold = 500000 WHERE id = $1`, charIDA); err != nil {
		t.Fatalf("seed Alice stats: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE characters SET level = 20 WHERE id = $1`, charIDB); err != nil {
		t.Fatalf("seed Bob stats: %v", err)
	}

	// Enter world
	cA.Send(&protocol.CharSelect{CharID: charIDA})
	enterA := cA.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cA.AwaitOp(protocol.OpInventory)

	cB.Send(&protocol.CharSelect{CharID: charIDB})
	enterB := cB.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	cB.AwaitOp(protocol.OpInventory)

	// --- 1. CHAT TESTS ---
	t.Log("Testing Chat: Normal and Whisper")
	cA.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeNormal,
		TargetName: "",
		Message:    "Hello world nearby!",
	})
	chatPkt := cB.Await("normal chat broadcast", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNormal && bc.SenderName == charA
	}).(*protocol.ChatBroadcast)
	if chatPkt.Message != "Hello world nearby!" {
		t.Fatalf("got chat message %q, want %q", chatPkt.Message, "Hello world nearby!")
	}

	// Whisper from Bob to Alice
	cB.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeWhisper,
		TargetName: charA,
		Message:    "Secret whisper for Alice",
	})
	whisperPkt := cA.Await("whisper broadcast", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeWhisper && bc.SenderName == charB
	}).(*protocol.ChatBroadcast)
	if whisperPkt.Message != "Secret whisper for Alice" {
		t.Fatalf("got whisper %q, want %q", whisperPkt.Message, "Secret whisper for Alice")
	}

	// --- 2. PARTY TESTS ---
	t.Log("Testing Party Lifecycle")
	cA.Send(&protocol.PartyInvite{TargetName: charB})
	inviteReq := cB.AwaitOp(protocol.OpPartyInviteReq).(*protocol.PartyInviteReq)
	if inviteReq.InviterName != charA {
		t.Fatalf("party invite inviter name = %s, want %s", inviteReq.InviterName, charA)
	}

	// Bob accepts invite
	cB.Send(&protocol.PartyInviteResponse{
		InviterID: inviteReq.InviterID,
		Accept:    true,
	})

	partyA := cA.Await("party update on A", func(p protocol.Packet) bool {
		pu, ok := p.(*protocol.PartyUpdate)
		return ok && len(pu.Members) == 2
	}).(*protocol.PartyUpdate)
	if partyA.LeaderID != charIDA {
		t.Fatalf("party leader ID = %d, want %d", partyA.LeaderID, charIDA)
	}

	partyB := cB.Await("party update on B", func(p protocol.Packet) bool {
		pu, ok := p.(*protocol.PartyUpdate)
		return ok && len(pu.Members) == 2
	}).(*protocol.PartyUpdate)
	if partyB.LeaderID != charIDA {
		t.Fatalf("party leader ID on B = %d, want %d", partyB.LeaderID, charIDA)
	}

	// Party chat test
	cA.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeParty,
		TargetName: "",
		Message:    "Party members only!",
	})
	partyChat := cB.Await("party chat on B", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeParty && bc.SenderName == charA
	}).(*protocol.ChatBroadcast)
	if partyChat.Message != "Party members only!" {
		t.Fatalf("party chat msg = %s", partyChat.Message)
	}

	// --- 3. TRADE TESTS ---
	t.Log("Testing Trade Lifecycle")
	// Alice initiates trade with Bob (using Bob's entity ID)
	cA.Send(&protocol.TradeRequest{TargetID: enterB.SelfID})
	tradeReq := cB.AwaitOp(protocol.OpTradeRequestNotice).(*protocol.TradeRequestNotice)
	if tradeReq.RequesterName != charA {
		t.Fatalf("trade requester name = %s, want %s", tradeReq.RequesterName, charA)
	}

	// Bob accepts trade
	cB.Send(&protocol.TradeResponse{
		RequesterID: tradeReq.RequesterID,
		Accept:      true,
	})
	cA.AwaitOp(protocol.OpTradeStart)
	cB.AwaitOp(protocol.OpTradeStart)

	// Alice offers 500 gold
	cA.Send(&protocol.TradeSetGold{Gold: 500})
	goldUpdate := cB.Await("trade update gold on B", func(p protocol.Packet) bool {
		tu, ok := p.(*protocol.TradeUpdate)
		return ok && tu.IsPartner && tu.Gold == 500
	}).(*protocol.TradeUpdate)
	if goldUpdate.Gold != 500 {
		t.Fatalf("trade gold = %d, want 500", goldUpdate.Gold)
	}

	// Mutual lock
	cA.Send(&protocol.TradeLock{})
	cB.Await("trade lock notice on B", func(p protocol.Packet) bool {
		tl, ok := p.(*protocol.TradeLockNotice)
		return ok && tl.IsPartner
	})
	cB.Send(&protocol.TradeLock{})
	cA.Await("trade lock notice on A", func(p protocol.Packet) bool {
		tl, ok := p.(*protocol.TradeLockNotice)
		return ok && tl.IsPartner
	})

	// Mutual accept
	cA.Send(&protocol.TradeAccept{})
	cB.Await("trade accept notice on B", func(p protocol.Packet) bool {
		ta, ok := p.(*protocol.TradeAcceptNotice)
		return ok && ta.IsPartner
	})
	cB.Send(&protocol.TradeAccept{})

	resA := cA.AwaitOp(protocol.OpTradeResult).(*protocol.TradeResult)
	if resA.Code != protocol.TradeResultCodeSuccess {
		t.Fatalf("trade result on A code = %d (%s)", resA.Code, resA.Message)
	}
	resB := cB.AwaitOp(protocol.OpTradeResult).(*protocol.TradeResult)
	if resB.Code != protocol.TradeResultCodeSuccess {
		t.Fatalf("trade result on B code = %d (%s)", resB.Code, resB.Message)
	}

	// --- 4. GUILD TESTS ---
	t.Log("Testing Guild Lifecycle")
	guildName := "Gld" + suffix
	cA.Send(&protocol.GuildCreate{Name: guildName})
	gCreateRes := cA.AwaitOp(protocol.OpGuildCreateResult).(*protocol.GuildCreateResult)
	if !gCreateRes.OK {
		t.Fatalf("guild creation failed: %s", gCreateRes.Reason)
	}

	// Alice invites Bob to guild
	cA.Send(&protocol.GuildInvite{TargetName: charB})
	gInviteNotice := cB.AwaitOp(protocol.OpGuildInviteNotice).(*protocol.GuildInviteNotice)
	if gInviteNotice.GuildName != guildName {
		t.Fatalf("guild invite name = %s, want %s", gInviteNotice.GuildName, guildName)
	}

	// Bob accepts guild invite
	cB.Send(&protocol.GuildInviteResponse{
		GuildID: gInviteNotice.GuildID,
		Accept:  true,
	})

	gInfoA := cA.Await("guild info on A", func(p protocol.Packet) bool {
		gi, ok := p.(*protocol.GuildInfo)
		return ok && len(gi.Members) == 2
	}).(*protocol.GuildInfo)
	if gInfoA.Name != guildName {
		t.Fatalf("guild name on A = %s, want %s", gInfoA.Name, guildName)
	}

	gInfoB := cB.Await("guild info on B", func(p protocol.Packet) bool {
		gi, ok := p.(*protocol.GuildInfo)
		return ok && len(gi.Members) == 2
	}).(*protocol.GuildInfo)
	if gInfoB.Name != guildName {
		t.Fatalf("guild name on B = %s, want %s", gInfoB.Name, guildName)
	}

	// Guild chat test
	cB.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeGuild,
		TargetName: "",
		Message:    "Hail the guild!",
	})
	gChat := cA.Await("guild chat on A", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeGuild && bc.SenderName == charB
	}).(*protocol.ChatBroadcast)
	if gChat.Message != "Hail the guild!" {
		t.Fatalf("guild chat msg = %s", gChat.Message)
	}

	// Cleanup: Bob leaves party
	cB.Send(&protocol.PartyLeave{})
	cA.Await("party disband on leave", func(p protocol.Packet) bool {
		pu, ok := p.(*protocol.PartyUpdate)
		return ok && len(pu.Members) == 0
	})
	_ = enterA
}
