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
