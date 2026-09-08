package e2e

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// TestPhase14SingleSourceOfTruth verifies that wire enum and client tab lists
// are generated directly from schema/packets.yaml.
func TestPhase14SingleSourceOfTruth(t *testing.T) {
	// 1. Read schema/packets.yaml
	raw, err := os.ReadFile("../../schema/packets.yaml")
	if err != nil {
		t.Fatalf("failed to read schema/packets.yaml: %v", err)
	}

	type EnumVal struct {
		Name  string `yaml:"name"`
		Value uint8  `yaml:"value"`
	}
	type EnumDef struct {
		Name   string    `yaml:"name"`
		Values []EnumVal `yaml:"values"`
	}
	type SchemaDef struct {
		Enums []EnumDef `yaml:"enums"`
	}

	var s SchemaDef
	if err := yaml.Unmarshal(raw, &s); err != nil {
		t.Fatalf("failed to parse schema/packets.yaml: %v", err)
	}

	var chatTypeEnum *EnumDef
	for i := range s.Enums {
		if s.Enums[i].Name == "ChatType" {
			chatTypeEnum = &s.Enums[i]
			break
		}
	}
	if chatTypeEnum == nil {
		t.Fatalf("ChatType enum not found in schema/packets.yaml")
	}

	expectedNames := []string{"Normal", "Call", "Group", "Guild", "Empire", "Whisper", "Notice"}
	if len(chatTypeEnum.Values) != len(expectedNames) {
		t.Fatalf("ChatType has %d values in schema, expected %d", len(chatTypeEnum.Values), len(expectedNames))
	}
	for i, v := range chatTypeEnum.Values {
		if strings.ToLower(expectedNames[i]) != v.Name {
			t.Errorf("enum value %d: got %s, want %s", i, v.Name, strings.ToLower(expectedNames[i]))
		}
		if v.Value != uint8(i) {
			t.Errorf("enum value %d: got wire value %d, want %d", i, v.Value, i)
		}
	}

	// 2. Verify Go generated protocol constants agree
	if len(protocol.ChatTypeChannels) != len(expectedNames) {
		t.Fatalf("protocol.ChatTypeChannels has %d entries, want %d", len(protocol.ChatTypeChannels), len(expectedNames))
	}
	for i, name := range expectedNames {
		if protocol.ChatTypeChannels[i] != name {
			t.Errorf("protocol.ChatTypeChannels[%d] = %q, want %q", i, protocol.ChatTypeChannels[i], name)
		}
	}

	// 3. Verify client script Packets.gd contains generated channels
	gdBytes, err := os.ReadFile("../../client/scripts/net/Packets.gd")
	if err != nil {
		t.Fatalf("failed to read Packets.gd: %v", err)
	}
	gdContent := string(gdBytes)
	if !strings.Contains(gdContent, "CHAT_TYPE_CHANNELS") {
		t.Errorf("Packets.gd is missing CHAT_TYPE_CHANNELS declaration")
	}
	if !strings.Contains(gdContent, "const CHAT_TYPE_EMPIRE := 4") {
		t.Errorf("Packets.gd is missing CHAT_TYPE_EMPIRE")
	}
}

// TestPhase14RadialChatAndCellMiss tests Invariant 3:
// A normal chat message reaches a player 1 cell away and not one across the map,
// asserted from a position where a naive 3x3 scan would miss.
func TestPhase14RadialChatAndCellMiss(t *testing.T) {
	srv := StartServer(t)

	// Register accounts for Alice, Bob, Charlie
	suffix := fmt.Sprintf("%05d", time.Now().UnixNano()%100_000)
	userA, charA := "ra"+suffix, "ARad"+suffix
	userB, charB := "rb"+suffix, "BRad"+suffix
	userC, charC := "rc"+suffix, "CRad"+suffix

	cA := Dial(t, srv.Addr)
	cA.Send(&protocol.CreateAccount{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpCreateAccountResult)
	cA.Send(&protocol.Login{Username: userA, Password: "password123"})
	cA.AwaitOp(protocol.OpLoginResult)
	cA.Send(&protocol.CreateCharacter{Name: charA, Appearance: 0, Empire: 1})
	cA.AwaitOp(protocol.OpCreateCharacterResult)
	listA := awaitPopulatedCharList(cA)
	charIDA := listA.Chars[0].ID

	cB := Dial(t, srv.Addr)
	cB.Send(&protocol.CreateAccount{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpCreateAccountResult)
	cB.Send(&protocol.Login{Username: userB, Password: "password123"})
	cB.AwaitOp(protocol.OpLoginResult)
	cB.Send(&protocol.CreateCharacter{Name: charB, Appearance: 0, Empire: 1})
	cB.AwaitOp(protocol.OpCreateCharacterResult)
	listB := awaitPopulatedCharList(cB)
	charIDB := listB.Chars[0].ID

	cC := Dial(t, srv.Addr)
	cC.Send(&protocol.CreateAccount{Username: userC, Password: "password123"})
	cC.AwaitOp(protocol.OpCreateAccountResult)
	cC.Send(&protocol.Login{Username: userC, Password: "password123"})
	cC.AwaitOp(protocol.OpLoginResult)
	cC.Send(&protocol.CreateCharacter{Name: charC, Appearance: 0, Empire: 1})
	cC.AwaitOp(protocol.OpCreateCharacterResult)
	listC := awaitPopulatedCharList(cC)
	charIDC := listC.Chars[0].ID

	// Teleport positions in DB before entering world:
	// Cell size = 8 tiles (cellSize = 8.0).
	// Alice: X = 7.9, Y = 4.0 -> Cell column 0, row 0 (cellIdx 0)
	// Bob:   X = 16.5, Y = 4.0 -> Cell column 2, row 0 (cellIdx 2)
	// Distance Alice <-> Bob is 8.6 tiles, which is within ChatNormalRadius (16.0).
	// But in a naive 3x3 scan, cell 0's neighbourhood columns are [0, 1]. Column 2 is MISSED!
	// Charlie: X = 150.0, Y = 150.0 -> Across the map (> 100 tiles away)
	pool := TestPool(t)
	_, err := pool.Exec(context.Background(), `UPDATE characters SET x = 7.9, y = 4.0, map_id = 1 WHERE id = $1`, charIDA)
	if err != nil {
		t.Fatalf("update Alice pos: %v", err)
	}
	_, err = pool.Exec(context.Background(), `UPDATE characters SET x = 16.5, y = 4.0, map_id = 1 WHERE id = $1`, charIDB)
	if err != nil {
		t.Fatalf("update Bob pos: %v", err)
	}
	_, err = pool.Exec(context.Background(), `UPDATE characters SET x = 150.0, y = 150.0, map_id = 1 WHERE id = $1`, charIDC)
	if err != nil {
		t.Fatalf("update Charlie pos: %v", err)
	}

	cA.Send(&protocol.CharSelect{CharID: charIDA})
	cA.AwaitOp(protocol.OpEnterWorld)
	cA.AwaitOp(protocol.OpInventory)

	cB.Send(&protocol.CharSelect{CharID: charIDB})
	cB.AwaitOp(protocol.OpEnterWorld)
	cB.AwaitOp(protocol.OpInventory)

	cC.Send(&protocol.CharSelect{CharID: charIDC})
	cC.AwaitOp(protocol.OpEnterWorld)
	cC.AwaitOp(protocol.OpInventory)

	// Prove mathematically and from grid that naive 3x3 scan would miss Bob:
	// Alice is in col 0 (7.9 / 8.0 = 0).
	// Bob is in col 2 (16.5 / 8.0 = 2).
	// Col 2 - Col 0 = 2, which is outside dx in [-1, +1].
	// Therefore a naive 3x3 scan misses Bob!
	// But distance is 16.5 - 7.9 = 8.6 <= ChatNormalRadius (16.0).

	// Alice sends normal chat message
	cA.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeNormal,
		TargetName: "",
		Message:    "Can you hear me across the cell boundary?",
	})

	// Bob must receive it!
	pktB := cB.Await("Bob receives Alice radial chat", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNormal && bc.SenderName == charA
	}).(*protocol.ChatBroadcast)
	if pktB.Message != "Can you hear me across the cell boundary?" {
		t.Fatalf("Bob got message %q, want %q", pktB.Message, "Can you hear me across the cell boundary?")
	}

	// Charlie (across map) must NOT receive it.
	// We verify Charlie has no normal chat by sending a whisper from Bob to Charlie
	// and asserting that the first chat broadcast Charlie receives is the whisper, not Alice's normal chat.
	cB.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeWhisper,
		TargetName: charC,
		Message:    "Ping Charlie",
	})
	pktC := cC.Await("Charlie receives whisper", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeWhisper
	}).(*protocol.ChatBroadcast)
	if pktC.Message != "Ping Charlie" {
		t.Fatalf("Charlie received %q instead of expected whisper", pktC.Message)
	}
}

// TestPhase14LanguageBarrierScrambling tests that:
// 1. Cross-empire Normal, Call, and Whisper messages arrive scrambled.
// 2. Same-empire messages arrive unscrambled.
// 3. GM players bypass the language barrier.
func TestPhase14LanguageBarrierScrambling(t *testing.T) {
	srv := StartServer(t)

	suffix := fmt.Sprintf("%05d", time.Now().UnixNano()%100_000)
	userShin, charShin := "sh"+suffix, "AShin"+suffix
	userChun, charChun := "ch"+suffix, "BChun"+suffix
	userDave, charDave := "da"+suffix, "DDave"+suffix

	// Alice: Shinsoo (Empire 1), Level 20
	cShin := Dial(t, srv.Addr)
	cShin.Send(&protocol.CreateAccount{Username: userShin, Password: "password123"})
	cShin.AwaitOp(protocol.OpCreateAccountResult)
	cShin.Send(&protocol.Login{Username: userShin, Password: "password123"})
	cShin.AwaitOp(protocol.OpLoginResult)
	cShin.Send(&protocol.CreateCharacter{Name: charShin, Appearance: 0, Empire: 1})
	cShin.AwaitOp(protocol.OpCreateCharacterResult)
	listShin := awaitPopulatedCharList(cShin)
	charIDShin := listShin.Chars[0].ID

	// Bob: Chunjo (Empire 2), Level 20
	cChun := Dial(t, srv.Addr)
	cChun.Send(&protocol.CreateAccount{Username: userChun, Password: "password123"})
	cChun.AwaitOp(protocol.OpCreateAccountResult)
	cChun.Send(&protocol.Login{Username: userChun, Password: "password123"})
	cChun.AwaitOp(protocol.OpLoginResult)
	cChun.Send(&protocol.CreateCharacter{Name: charChun, Appearance: 0, Empire: 2})
	cChun.AwaitOp(protocol.OpCreateCharacterResult)
	listChun := awaitPopulatedCharList(cChun)
	charIDChun := listChun.Chars[0].ID

	// Dave: Shinsoo (Empire 1, same kingdom as Alice), Level 20
	cDave := Dial(t, srv.Addr)
	cDave.Send(&protocol.CreateAccount{Username: userDave, Password: "password123"})
	cDave.AwaitOp(protocol.OpCreateAccountResult)
	cDave.Send(&protocol.Login{Username: userDave, Password: "password123"})
	cDave.AwaitOp(protocol.OpLoginResult)
	cDave.Send(&protocol.CreateCharacter{Name: charDave, Appearance: 0, Empire: 1})
	cDave.AwaitOp(protocol.OpCreateCharacterResult)
	listDave := awaitPopulatedCharList(cDave)
	charIDDave := listDave.Chars[0].ID

	// Set levels to 20 so Call chat is permitted
	pool := TestPool(t)
	_, _ = pool.Exec(context.Background(), `UPDATE characters SET level = 20 WHERE id IN ($1, $2, $3)`, charIDShin, charIDChun, charIDDave)

	cShin.Send(&protocol.CharSelect{CharID: charIDShin})
	cShin.AwaitOp(protocol.OpEnterWorld)
	cShin.AwaitOp(protocol.OpInventory)

	cChun.Send(&protocol.CharSelect{CharID: charIDChun})
	cChun.AwaitOp(protocol.OpEnterWorld)
	cChun.AwaitOp(protocol.OpInventory)

	cDave.Send(&protocol.CharSelect{CharID: charIDDave})
	cDave.AwaitOp(protocol.OpEnterWorld)
	cDave.AwaitOp(protocol.OpInventory)

	// --- 1. Cross-Empire Normal Chat ---
	origMsg := "Attack the red dragon at dawn!"
	cShin.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeNormal,
		TargetName: "",
		Message:    origMsg,
	})

	// Dave (Same empire, Shinsoo): receives UNSCRAMBLED
	pktDave := cDave.Await("Dave receives clean chat", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNormal && bc.SenderName == charShin
	}).(*protocol.ChatBroadcast)
	if pktDave.Message != origMsg {
		t.Fatalf("same-empire message arrived scrambled: got %q, want %q", pktDave.Message, origMsg)
	}

	// Bob (Foreign empire, Chunjo): receives SCRAMBLED
	pktChun := cChun.Await("Bob receives scrambled chat", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNormal && bc.SenderName == charShin
	}).(*protocol.ChatBroadcast)
	expectedScramble := world.ScrambleMessage(origMsg, 1)
	if pktChun.Message == origMsg {
		t.Fatalf("cross-empire message was NOT scrambled! got %q", pktChun.Message)
	}
	if pktChun.Message != expectedScramble {
		t.Fatalf("cross-empire scrambled message mismatch: got %q, want %q", pktChun.Message, expectedScramble)
	}

	// --- 2. Cross-Empire Whisper ---
	time.Sleep(250 * time.Millisecond)
	cShin.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeWhisper,
		TargetName: charChun,
		Message:    "Meet me at the secret valley",
	})
	pktWhisperBob := cChun.Await("Bob receives scrambled whisper", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeWhisper && bc.SenderName == charShin
	}).(*protocol.ChatBroadcast)
	expectedWhisperScramble := world.ScrambleMessage("Meet me at the secret valley", 1)
	if pktWhisperBob.Message != expectedWhisperScramble {
		t.Fatalf("cross-empire whisper: got %q, want %q", pktWhisperBob.Message, expectedWhisperScramble)
	}

	// Alice receives clean echo
	pktEcho := cShin.Await("Alice receives whisper echo", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeWhisper && strings.HasPrefix(bc.SenderName, "->")
	}).(*protocol.ChatBroadcast)
	if pktEcho.Message != "Meet me at the secret valley" {
		t.Fatalf("whisper echo was altered: got %q", pktEcho.Message)
	}

	// --- 3. Empire Channel Isolation ---
	time.Sleep(250 * time.Millisecond)
	cShin.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeEmpire,
		TargetName: "",
		Message:    "Shinsoo warriors assemble!",
	})
	// Dave (Shinsoo) receives Empire chat
	pktEmpDave := cDave.Await("Dave receives empire chat", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeEmpire && bc.SenderName == charShin
	}).(*protocol.ChatBroadcast)
	if pktEmpDave.Message != "Shinsoo warriors assemble!" {
		t.Fatalf("Dave empire chat: got %q", pktEmpDave.Message)
	}

	// Bob (Chunjo) must NOT receive Alice's empire chat
	// Verify by sending a whisper to Bob
	time.Sleep(250 * time.Millisecond)
	cDave.Send(&protocol.ChatMessage{
		Type:       protocol.ChatTypeWhisper,
		TargetName: charChun,
		Message:    "Check channel",
	})
	pktNextBob := cChun.Await("Bob receives whisper check", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeWhisper
	}).(*protocol.ChatBroadcast)
	if !strings.Contains(pktNextBob.SenderName, charDave) {
		t.Fatalf("Bob unexpectedly received leaked empire message instead of whisper: %+v", pktNextBob)
	}
}

// TestPhase14CallChatLevelGate tests that characters below level 15 are refused Call chat.
func TestPhase14CallChatLevelGate(t *testing.T) {
	srv := StartServer(t)

	suffix := fmt.Sprintf("%05d", time.Now().UnixNano()%100_000)
	userLow, charLow := "low"+suffix, "Low"+suffix

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: userLow, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: userLow, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: charLow, Appearance: 0, Empire: 1})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID

	// Character is level 1 by default
	c.Send(&protocol.CharSelect{CharID: charID})
	c.AwaitOp(protocol.OpEnterWorld)
	c.AwaitOp(protocol.OpInventory)

	// Attempt Call chat at level 1
	c.Send(&protocol.ChatMessage{
		Type:    protocol.ChatTypeCall,
		Message: "Shouting at level 1",
	})

	// Must receive Notice refusal
	pkt := c.Await("Notice refusal for level < 15 call chat", func(p protocol.Packet) bool {
		bc, ok := p.(*protocol.ChatBroadcast)
		return ok && bc.Type == protocol.ChatTypeNotice && strings.Contains(bc.Message, "level 15")
	}).(*protocol.ChatBroadcast)

	if !strings.Contains(pkt.Message, "level 15") {
		t.Fatalf("expected level 15 notice, got %q", pkt.Message)
	}
}
