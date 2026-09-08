package game

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"mmo/server/internal/cache"
	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	inet "mmo/server/internal/net"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

func newTestClient(t *testing.T) (*inet.Conn, net.Conn) {
	serverSock, clientSock := net.Pipe()
	c := inet.NewTestConn(serverSock)
	t.Cleanup(func() {
		c.Close()
		_ = clientSock.Close()
	})
	return c, clientSock
}

func readPacket(clientSock net.Conn) (protocol.Packet, error) {
	_ = clientSock.SetReadDeadline(time.Now().Add(2 * time.Second))
	var hdr [4]byte
	if _, err := io.ReadFull(clientSock, hdr[:]); err != nil {
		return nil, err
	}
	payloadLen := binary.LittleEndian.Uint16(hdr[0:2])
	op := binary.LittleEndian.Uint16(hdr[2:4])
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(clientSock, payload); err != nil {
		return nil, err
	}
	return protocol.DecodePayload(op, payload)
}

func setupTestServer(t *testing.T) *Server {
	t.Helper()
	pool, err := db.Open(context.Background(), "postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable")
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(pool.Close)

	c, _ := cache.Open(context.Background(), "localhost:6380")
	t.Cleanup(func() { _ = c.Close() })

	data, err := gamedata.NewStore("../../data/protos")
	if err != nil {
		t.Fatalf("gamedata: %v", err)
	}

	s := &Server{
		ctx:          context.Background(),
		pool:         pool,
		cache:        c,
		data:         data,
		zones:        nil,
		warps:        make(chan world.WarpRequest, 16),
		logins:       newLoginLimiter(5, time.Minute),
		DefaultMapID: 1,
	}
	s.social = NewSocialCoordinator(s)
	return s
}

func TestSocialChatAndRateLimit(t *testing.T) {
	s := setupTestServer(t)
	sc := s.social

	c1, sock1 := newTestClient(t)
	sess1 := &session{charID: 101, phase: phaseInWorld}
	sess1.channel.Store(1)
	c1.Session = sess1
	sc.OnPlayerEnter(db.Character{ID: 101, Name: "Alice", Level: 15, Empire: 1}, c1, sess1)

	c2, sock2 := newTestClient(t)
	sess2 := &session{charID: 102, phase: phaseInWorld}
	sess2.channel.Store(1)
	c2.Session = sess2
	sc.OnPlayerEnter(db.Character{ID: 102, Name: "Bob", Level: 15, Empire: 1}, c2, sess2)

	// Test Shout
	sc.HandleChatMessage(c1, sess1, &protocol.ChatMessage{
		Type:    protocol.ChatTypeShout,
		Message: "Hello channel!",
	})

	pkt2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read shout on client 2: %v", err)
	}
	shout, ok := pkt2.(*protocol.ChatBroadcast)
	if !ok || shout.Type != protocol.ChatTypeShout || shout.SenderName != "Alice" || shout.Message != "Hello channel!" {
		t.Fatalf("expected shout broadcast, got %+v", pkt2)
	}

	// Alice also receives her own shout
	pktAliceShout, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("read shout on client 1: %v", err)
	}
	if aShout, ok := pktAliceShout.(*protocol.ChatBroadcast); !ok || aShout.Type != protocol.ChatTypeShout {
		t.Fatalf("expected shout on client 1, got %+v", pktAliceShout)
	}

	// Test Shout flood rate limit
	sc.HandleChatMessage(c1, sess1, &protocol.ChatMessage{
		Type:    protocol.ChatTypeShout,
		Message: "Spam shout!",
	})
	pkt1, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("read notice on client 1: %v", err)
	}
	notice, ok := pkt1.(*protocol.ChatBroadcast)
	if !ok || notice.Type != protocol.ChatTypeNotice {
		t.Fatalf("expected rate limit notice, got %+v", pkt1)
	}

	// Test Whisper
	sc.HandleChatMessage(c1, sess1, &protocol.ChatMessage{
		Type:       protocol.ChatTypeWhisper,
		TargetName: "Bob",
		Message:    "Secret message",
	})

	pktW2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read whisper on client 2: %v", err)
	}
	w2, ok := pktW2.(*protocol.ChatBroadcast)
	if !ok || w2.Type != protocol.ChatTypeWhisper || w2.SenderName != "Alice" || w2.Message != "Secret message" {
		t.Fatalf("expected whisper to Bob, got %+v", pktW2)
	}

	pktEcho, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("read whisper echo on client 1: %v", err)
	}
	wEcho, ok := pktEcho.(*protocol.ChatBroadcast)
	if !ok || wEcho.Type != protocol.ChatTypeWhisper || wEcho.SenderName != "-> Bob" || wEcho.Message != "Secret message" {
		t.Fatalf("expected whisper echo to Alice, got %+v", pktEcho)
	}

	// --- 3. Low-level Call chat refusal (level < 15) ---
	cLow, sockLow := newTestClient(t)
	sessLow := &session{charID: 103, phase: phaseInWorld}
	sessLow.channel.Store(1)
	cLow.Session = sessLow
	sc.OnPlayerEnter(db.Character{ID: 103, Name: "LowLvl", Level: 10, Empire: 1}, cLow, sessLow)

	sc.HandleChatMessage(cLow, sessLow, &protocol.ChatMessage{
		Type:    protocol.ChatTypeCall,
		Message: "I want to call!",
	})
	pktLowNotice, err := readPacket(sockLow)
	if err != nil {
		t.Fatalf("read notice on low level: %v", err)
	}
	lowNotice, ok := pktLowNotice.(*protocol.ChatBroadcast)
	if !ok || lowNotice.Type != protocol.ChatTypeNotice || lowNotice.Message != "You must be level 15 to use Call chat." {
		t.Fatalf("expected level 15 notice, got %+v", pktLowNotice)
	}

	// --- 4. Empire Chat Channel Isolation ---
	c3, sock3 := newTestClient(t)
	sess3 := &session{charID: 104, phase: phaseInWorld}
	sess3.channel.Store(1)
	c3.Session = sess3
	sc.OnPlayerEnter(db.Character{ID: 104, Name: "Charlie", Level: 20, Empire: 2}, c3, sess3) // Chunjo (Empire 2)

	sc.HandleChatMessage(c1, sess1, &protocol.ChatMessage{
		Type:    protocol.ChatTypeEmpire,
		Message: "Hail Shinsoo!",
	})
	// Bob (Empire 1) receives Empire chat
	pktEmpireBob, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read empire chat on Bob: %v", err)
	}
	empBob, ok := pktEmpireBob.(*protocol.ChatBroadcast)
	if !ok || empBob.Type != protocol.ChatTypeEmpire || empBob.Message != "Hail Shinsoo!" {
		t.Fatalf("expected empire message on Bob, got %+v", pktEmpireBob)
	}

	// Drain Alice's copy if sent
	_, _ = readPacket(sock1)

	// Charlie (Empire 2) must NOT receive Shinsoo empire chat
	// Verify socket 3 has no pending empire chat by doing a short whisper
	// Wait for whisper cooldown
	time.Sleep(250 * time.Millisecond)

	// Whisper from Alice (Empire 1) to Charlie (Empire 2) should arrive SCRAMBLED
	sc.HandleChatMessage(c1, sess1, &protocol.ChatMessage{
		Type:       protocol.ChatTypeWhisper,
		TargetName: "Charlie",
		Message:    "Foreign secrets",
	})
	pktWCharlie, err := readPacket(sock3)
	if err != nil {
		t.Fatalf("read whisper on Charlie: %v", err)
	}
	wCharlie, ok := pktWCharlie.(*protocol.ChatBroadcast)
	if !ok || wCharlie.Type != protocol.ChatTypeWhisper {
		t.Fatalf("expected whisper on Charlie, got %+v", pktWCharlie)
	}
	expectedScrambled := world.ScrambleMessage("Foreign secrets", 1)
	if wCharlie.Message != expectedScrambled {
		t.Fatalf("cross-empire whisper expected %q, got %q", expectedScrambled, wCharlie.Message)
	}
}

func TestSocialPartyLifecycle(t *testing.T) {
	s := setupTestServer(t)
	sc := s.social

	c1, sock1 := newTestClient(t)
	sess1 := &session{charID: 201, phase: phaseInWorld}
	c1.Session = sess1
	sc.OnPlayerEnter(db.Character{ID: 201, Name: "LeaderA"}, c1, sess1)

	c2, sock2 := newTestClient(t)
	sess2 := &session{charID: 202, phase: phaseInWorld}
	c2.Session = sess2
	sc.OnPlayerEnter(db.Character{ID: 202, Name: "MemberB"}, c2, sess2)

	// Invite MemberB
	sc.HandlePartyInvite(c1, sess1, &protocol.PartyInvite{TargetName: "MemberB"})

	pktInv, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read party invite on client 2: %v", err)
	}
	req, ok := pktInv.(*protocol.PartyInviteReq)
	if !ok || req.InviterID != 201 || req.InviterName != "LeaderA" {
		t.Fatalf("expected party invite req, got %+v", pktInv)
	}

	// Accept invite
	sc.HandlePartyInviteResponse(c2, sess2, &protocol.PartyInviteResponse{
		InviterID: 201,
		Accept:    true,
	})

	// Both receive PartyUpdate
	pktP1, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("read party update on client 1: %v", err)
	}
	pu1, ok := pktP1.(*protocol.PartyUpdate)
	if !ok || len(pu1.Members) != 2 || pu1.LeaderID != 201 {
		t.Fatalf("expected party update for leader, got %+v", pktP1)
	}

	pktP2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read party update on client 2: %v", err)
	}
	pu2, ok := pktP2.(*protocol.PartyUpdate)
	if !ok || len(pu2.Members) != 2 || pu2.LeaderID != 201 {
		t.Fatalf("expected party update for member, got %+v", pktP2)
	}

	// Member leaves
	sc.HandlePartyLeave(c2, sess2)

	// c2 receives empty party update
	pktLeave2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read leave update on client 2: %v", err)
	}
	puLeave2, ok := pktLeave2.(*protocol.PartyUpdate)
	if !ok || len(puLeave2.Members) != 0 {
		t.Fatalf("expected empty party for leaver, got %+v", pktLeave2)
	}

	// c1 receives disbanded / empty update
	pktLeave1, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("read disbanded update on client 1: %v", err)
	}
	puLeave1, ok := pktLeave1.(*protocol.PartyUpdate)
	if !ok || len(puLeave1.Members) != 0 {
		t.Fatalf("expected disbanded party for leader, got %+v", pktLeave1)
	}
}

func TestSocialTradeLifecycle(t *testing.T) {
	s := setupTestServer(t)
	sc := s.social

	c1, sock1 := newTestClient(t)
	sess1 := &session{charID: 301, phase: phaseInWorld}
	c1.Session = sess1
	sc.OnPlayerEnter(db.Character{ID: 301, Name: "TraderAlice"}, c1, sess1)

	c2, sock2 := newTestClient(t)
	sess2 := &session{charID: 302, phase: phaseInWorld}
	c2.Session = sess2
	sc.OnPlayerEnter(db.Character{ID: 302, Name: "TraderBob"}, c2, sess2)

	// Simulate trade request notice
	sc.mu.Lock()
	sc.pendingTrades[302] = 301
	sc.mu.Unlock()
	c2.Send(&protocol.TradeRequestNotice{RequesterID: 1, RequesterName: "TraderAlice"})

	pktReq, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read trade request on client 2: %v", err)
	}
	if tr, ok := pktReq.(*protocol.TradeRequestNotice); !ok || tr.RequesterName != "TraderAlice" {
		t.Fatalf("expected TradeRequestNotice, got %+v", pktReq)
	}

	// Bob accepts trade
	sc.HandleTradeResponse(c2, sess2, &protocol.TradeResponse{
		RequesterID: 1,
		Accept:      true,
	})

	// Both receive TradeStart
	pktS1, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("read trade start on client 1: %v", err)
	}
	ts1, ok := pktS1.(*protocol.TradeStart)
	if !ok || ts1.PartnerName != "TraderBob" {
		t.Fatalf("expected TradeStart on client 1, got %+v", pktS1)
	}

	pktS2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("read trade start on client 2: %v", err)
	}
	ts2, ok := pktS2.(*protocol.TradeStart)
	if !ok || ts2.PartnerName != "TraderAlice" {
		t.Fatalf("expected TradeStart on client 2, got %+v", pktS2)
	}

	// Alice sets gold
	sc.HandleTradeSetGold(c1, sess1, &protocol.TradeSetGold{Gold: 500})

	pktU1, _ := readPacket(sock1)
	tu1, ok := pktU1.(*protocol.TradeUpdate)
	if !ok || tu1.IsPartner || tu1.Gold != 500 {
		t.Fatalf("expected TradeUpdate on client 1, got %+v", pktU1)
	}

	pktU2, _ := readPacket(sock2)
	tu2, ok := pktU2.(*protocol.TradeUpdate)
	if !ok || !tu2.IsPartner || tu2.Gold != 500 {
		t.Fatalf("expected TradeUpdate on client 2, got %+v", pktU2)
	}

	// Alice locks
	sc.HandleTradeLock(c1, sess1)
	pktL1, _ := readPacket(sock1)
	tl1, ok := pktL1.(*protocol.TradeLockNotice)
	if !ok || tl1.IsPartner {
		t.Fatalf("expected TradeLockNotice on client 1, got %+v", pktL1)
	}

	pktL2, _ := readPacket(sock2)
	tl2, ok := pktL2.(*protocol.TradeLockNotice)
	if !ok || !tl2.IsPartner {
		t.Fatalf("expected TradeLockNotice on client 2, got %+v", pktL2)
	}

	// Alice cancels trade
	sc.HandleTradeCancel(c1, sess1)

	pktC1, _ := readPacket(sock1)
	tc1, ok := pktC1.(*protocol.TradeResult)
	if !ok || tc1.Code != protocol.TradeResultCodeCancelled {
		t.Fatalf("expected TradeResult cancelled on client 1, got %+v", pktC1)
	}

	pktC2, _ := readPacket(sock2)
	tc2, ok := pktC2.(*protocol.TradeResult)
	if !ok || tc2.Code != protocol.TradeResultCodeCancelled {
		t.Fatalf("expected TradeResult cancelled on client 2, got %+v", pktC2)
	}
}
