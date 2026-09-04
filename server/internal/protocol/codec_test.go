package protocol

import (
	"math"
	"testing"
)

func TestFrameRoundTrip(t *testing.T) {
	in := &Spawn{
		ID: 42, Kind: 2, Vnum: 101, Name: "Wild Dog",
		X: 12.5, Y: -3.25, Yaw: math.Pi, HP: 30, MaxHP: 40,
	}
	w := NewWriter(256)
	frame, err := EncodeFrame(w, in)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	payloadLen := int(frame[0]) | int(frame[1])<<8
	if got := len(frame) - HeaderSize; got != payloadLen {
		t.Fatalf("length header %d != actual payload %d", payloadLen, got)
	}
	op := uint16(frame[2]) | uint16(frame[3])<<8
	if op != OpSpawn {
		t.Fatalf("opcode = 0x%04X, want 0x%04X", op, OpSpawn)
	}

	decoded, err := DecodePayload(op, frame[HeaderSize:])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	out, ok := decoded.(*Spawn)
	if !ok {
		t.Fatalf("decoded type = %T", decoded)
	}
	if *out != *in {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", *out, *in)
	}
}

func TestArrayRoundTrip(t *testing.T) {
	in := &CharList{Chars: []CharSummary{
		{ID: 1, Name: "Alpha", Level: 3, MapID: 1, X: 1, Y: 2, HP: 10, MaxHP: 20},
		{ID: 2, Name: "Bravo", Level: 5, MapID: 1, X: 3, Y: 4, HP: 30, MaxHP: 40},
	}}
	w := NewWriter(256)
	frame, _ := EncodeFrame(w, in)
	decoded, err := DecodePayload(OpCharList, frame[HeaderSize:])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	out := decoded.(*CharList)
	if len(out.Chars) != 2 || out.Chars[1].Name != "Bravo" || out.Chars[0].MaxHP != 20 {
		t.Fatalf("array round trip mismatch: %+v", out.Chars)
	}
}

func TestEmptyPacketRoundTrip(t *testing.T) {
	w := NewWriter(16)
	frame, _ := EncodeFrame(w, &CharListReq{})
	if len(frame) != HeaderSize {
		t.Fatalf("empty packet frame = %d bytes, want %d", len(frame), HeaderSize)
	}
	if _, err := DecodePayload(OpCharListReq, frame[HeaderSize:]); err != nil {
		t.Fatalf("decode empty: %v", err)
	}
}

// A truncated payload must surface as an error, not as silently zeroed fields.
func TestTruncatedPayloadIsAnError(t *testing.T) {
	w := NewWriter(256)
	frame, _ := EncodeFrame(w, &Login{Username: "someone", Password: "hunter2"})
	payload := frame[HeaderSize:]
	if _, err := DecodePayload(OpLogin, payload[:len(payload)-3]); err == nil {
		t.Fatal("truncated payload decoded without error")
	}
}

func TestUnknownOpcodeRejected(t *testing.T) {
	if _, err := DecodePayload(0xFFFF, nil); err != ErrUnknownOpcode {
		t.Fatalf("err = %v, want ErrUnknownOpcode", err)
	}
}

// A hostile array length must not drive a huge allocation.
func TestHostileArrayLengthRejected(t *testing.T) {
	payload := []byte{0xFF, 0xFF} // claims 65535 entries, payload has none
	if _, err := DecodePayload(OpCharList, payload); err == nil {
		t.Fatal("oversized array length accepted")
	}
}

// The schema's enums come out as constants on both sides. These pin the Go
// side to the values the client's generated constants carry.
func TestEnumConstantsMatchSchema(t *testing.T) {
	if RespawnTypeHere != 0 || RespawnTypeTown != 1 {
		t.Fatalf("RespawnType = here %d, town %d; want 0, 1", RespawnTypeHere, RespawnTypeTown)
	}
	if StatTypeST != 0 || StatTypeHT != 1 || StatTypeDX != 2 || StatTypeIQ != 3 {
		t.Fatalf("StatType = %d %d %d %d; want 0 1 2 3", StatTypeST, StatTypeHT, StatTypeDX, StatTypeIQ)
	}
	if len(RespawnTypeName) != 2 || len(StatTypeName) != 4 {
		t.Fatalf("name maps have %d and %d entries; want 2 and 4", len(RespawnTypeName), len(StatTypeName))
	}
	if _, ok := StatTypeName[4]; ok {
		t.Fatal("a value outside the enum is reported as valid")
	}
}

// StatusUpdate is the first packet with u64 fields that are not ids; the
// values must survive the round trip unclamped.
func TestStatusUpdateRoundTrip(t *testing.T) {
	in := &StatusUpdate{
		Level: 42, Exp: 3_000_000_000, ExpNext: 4_000_000_001,
		ST: 90, HT: 12, DX: 7, IQ: 3, Points: 5,
		AttackMin: 120, AttackMax: 140, Defense: 55,
	}
	w := NewWriter(256)
	frame, err := EncodeFrame(w, in)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodePayload(OpStatusUpdate, frame[HeaderSize:])
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	out := decoded.(*StatusUpdate)
	if *out != *in {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", *out, *in)
	}
}
