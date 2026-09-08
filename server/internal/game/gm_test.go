package game

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/protocol"
)

func TestGMNoticeAndPermissions(t *testing.T) {
	s := setupTestServer(t)

	c1, sock1 := newTestClient(t)
	sess1 := &session{phase: phaseInWorld, charID: 2001, accountID: 1001, isGM: false}
	s.social.OnPlayerEnter(db.Character{ID: 2001, Name: "MortalUser"}, c1, sess1)

	c2, sock2 := newTestClient(t)
	sess2 := &session{phase: phaseInWorld, charID: 2002, accountID: 1002, isGM: true}
	s.social.OnPlayerEnter(db.Character{ID: 2002, Name: "AdminUser", IsGM: true}, c2, sess2)

	// 1. Non-GM tries /notice
	s.handleGMCommand(c1, sess1, "notice", "Imposter announcement")
	pkt1, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("readPacket sock1: %v", err)
	}
	res1, ok := pkt1.(*protocol.GMCommandResult)
	if !ok || res1.OK {
		t.Fatalf("expected non-GM refusal, got: %+v", pkt1)
	}

	// 2. GM broadcasts /notice
	s.handleGMCommand(c2, sess2, "notice", "Server maintenance in 10 minutes")

	// c2 receives broadcast first, then GMCommandResult
	pktBcast2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("readPacket sock2 bcast: %v", err)
	}
	if bcast, ok := pktBcast2.(*protocol.ChatBroadcast); !ok || bcast.Type != protocol.ChatTypeNotice {
		t.Fatalf("expected ChatBroadcast notice on c2, got: %+v", pktBcast2)
	}

	pkt2, err := readPacket(sock2)
	if err != nil {
		t.Fatalf("readPacket sock2: %v", err)
	}
	res2, ok := pkt2.(*protocol.GMCommandResult)
	if !ok || !res2.OK {
		t.Fatalf("expected GM OK result, got: %+v", pkt2)
	}

	// c1 receives ChatBroadcast notice
	bcast1, err := readPacket(sock1)
	if err != nil {
		t.Fatalf("readPacket bcast1: %v", err)
	}
	chatBcast, ok := bcast1.(*protocol.ChatBroadcast)
	if !ok || chatBcast.Type != protocol.ChatTypeNotice || chatBcast.Message != "Server maintenance in 10 minutes" {
		t.Fatalf("expected broadcast notice on c1, got: %+v", bcast1)
	}
}

func TestGMKickAndBan(t *testing.T) {
	s := setupTestServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	uname := fmt.Sprintf("baduser_%d", time.Now().UnixNano()%1_000_000_000)
	acctID, err := db.CreateAccount(ctx, s.pool, uname, "hash")
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	charName := fmt.Sprintf("BadChar%d", time.Now().UnixNano()%1_000_000_000)
	ch, err := db.CreateCharacter(ctx, s.pool, db.NewCharacter{
		AccountID: acctID,
		Name:      charName,
		MapID:     1,
		X:         100,
		Y:         100,
		MaxHP:     500,
		MaxSP:     100,
	})
	if err != nil {
		t.Fatalf("CreateCharacter: %v", err)
	}

	cTarget, sockTarget := newTestClient(t)
	sessTarget := &session{phase: phaseInWorld, charID: ch.ID, accountID: acctID, isGM: false}
	s.social.OnPlayerEnter(ch, cTarget, sessTarget)

	cGM, sockGM := newTestClient(t)
	sessGM := &session{phase: phaseInWorld, charID: 9999, accountID: 9999, isGM: true}

	// 1. Kick target
	s.handleGMCommand(cGM, sessGM, "kick", charName)
	pktGM, err := readPacket(sockGM)
	if err != nil {
		t.Fatalf("readPacket sockGM: %v", err)
	}
	resGM, ok := pktGM.(*protocol.GMCommandResult)
	if !ok || !resGM.OK {
		t.Fatalf("expected GM kick success, got: %+v", pktGM)
	}

	// Target receives kick error
	pktTarget, err := readPacket(sockTarget)
	if err != nil {
		t.Fatalf("readPacket sockTarget: %v", err)
	}
	serverErr, ok := pktTarget.(*protocol.ServerError)
	if !ok || serverErr.Code != 90 {
		t.Fatalf("expected ServerError 90 for kick, got: %+v", pktTarget)
	}

	// 2. Ban target account
	s.handleGMCommand(cGM, sessGM, "ban", charName+" cheating")
	pktGM, _ = readPacket(sockGM)
	resGM, ok = pktGM.(*protocol.GMCommandResult)
	if !ok || !resGM.OK {
		t.Fatalf("expected GM ban success, got: %+v", pktGM)
	}

	banned, reason, err := db.IsAccountBanned(ctx, s.pool, acctID)
	if err != nil || !banned || reason != "cheating" {
		t.Fatalf("expected account banned with reason 'cheating', got banned=%v, reason=%q, err=%v", banned, reason, err)
	}

	// 3. Unban target account
	s.handleGMCommand(cGM, sessGM, "unban", uname)
	pktGM, _ = readPacket(sockGM)
	resGM, ok = pktGM.(*protocol.GMCommandResult)
	if !ok || !resGM.OK {
		t.Fatalf("expected GM unban success, got: %+v", pktGM)
	}

	banned, _, err = db.IsAccountBanned(ctx, s.pool, acctID)
	if err != nil || banned {
		t.Fatalf("expected account unbanned, got banned=%v, err=%v", banned, err)
	}
}

func TestTokenLogin(t *testing.T) {
	s := setupTestServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	uname := fmt.Sprintf("tokenuser_%d", time.Now().UnixNano())
	acctID, err := db.CreateAccount(ctx, s.pool, uname, "hash")
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}

	token := fmt.Sprintf("test_token_%d", time.Now().UnixNano())
	if err := s.cache.PutSession(ctx, token, acctID); err != nil {
		t.Fatalf("PutSession: %v", err)
	}

	c, sock := newTestClient(t)
	sess := &session{phase: phaseAnonymous}

	s.handleTokenLogin(c, sess, &protocol.TokenLogin{Token: token})

	pkt, err := readPacket(sock)
	if err != nil {
		t.Fatalf("readPacket: %v", err)
	}
	res, ok := pkt.(*protocol.LoginResult)
	if !ok || !res.OK {
		t.Fatalf("expected LoginResult OK, got: %+v", pkt)
	}
	if sess.phase != phaseAuthenticated || sess.accountID != acctID {
		t.Fatalf("expected session authenticated with accountID %d, got %+v", acctID, sess)
	}
}
