package protocol

import (
	"bytes"
	"errors"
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
		Alignment: 15000, RankName: "Chivalric", PkMode: PKModeFree,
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

func TestBlobRoundTrip(t *testing.T) {
	in := make([]byte, 1000)
	for i := range in {
		in[i] = byte(i * 7)
	}

	w := NewWriter(2048)
	w.Blob(in)
	if err := w.Err(); err != nil {
		t.Fatalf("write: %v", err)
	}
	r := NewReader(w.Bytes())
	out := r.Blob()
	if err := r.Err(); err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(out, in) {
		t.Fatalf("round trip mismatch: %d bytes out, %d in", len(out), len(in))
	}
}

// A Blob must not alias the reader's buffer. net.Conn allocates one read buffer
// per connection and reuses it for every frame, so a returned view would be
// silently overwritten by the next packet -- intermittently, which is worse
// than never working at all.
func TestBlobDoesNotAliasTheReadBuffer(t *testing.T) {
	buf := make([]byte, 0, 64)
	w := &Writer{buf: buf}
	w.Blob([]byte{1, 2, 3, 4})

	frame := w.Bytes()
	r := NewReader(frame)
	out := r.Blob()

	// Simulate the connection reusing its buffer for the next frame.
	for i := range frame {
		frame[i] = 0xFF
	}
	want := []byte{1, 2, 3, 4}
	if !bytes.Equal(out, want) {
		t.Fatalf("blob changed when the read buffer was reused: got %v, want %v", out, want)
	}
}

// An oversized blob is a caller bug, and truncating it the way String does
// would turn a map into a wrong map. It must refuse the frame instead.
func TestOversizedBlobRefusesTheFrame(t *testing.T) {
	w := NewWriter(64)
	w.Blob(make([]byte, MaxFrameSize+1))
	if !errors.Is(w.Err(), ErrBlobTooLong) {
		t.Fatalf("writer error = %v, want ErrBlobTooLong", w.Err())
	}
	if w.Len() != 0 {
		t.Fatalf("an oversized blob wrote %d bytes; it must write none", w.Len())
	}

	// And Reset clears it, so a reused Writer is not poisoned for good.
	w.Reset()
	if w.Err() != nil {
		t.Fatalf("Reset left the error set: %v", w.Err())
	}
}

// blobPacket is a packet whose Encode writes an oversized blob. EncodeFrame
// resets the writer before encoding, so the only error that can reach its check
// is one raised by this frame's own Encode -- which is exactly the case that
// matters: without the check the payload goes out short, and a short frame
// decodes into a plausible, wrong packet rather than failing.
type blobPacket struct{ data []byte }

func (p *blobPacket) Op() uint16             { return OpDespawn }
func (p *blobPacket) Encode(w *Writer)       { w.Blob(p.data) }
func (p *blobPacket) Decode(r *Reader) error { return r.Err() }

func TestEncodeFrameRefusesAPacketThatCouldNotBeWritten(t *testing.T) {
	w := NewWriter(64)
	if _, err := EncodeFrame(w, &blobPacket{data: make([]byte, MaxFrameSize+1)}); !errors.Is(err, ErrBlobTooLong) {
		t.Fatalf("EncodeFrame error = %v, want ErrBlobTooLong", err)
	}

	// The same writer still works for the next packet: Reset clears the error.
	if _, err := EncodeFrame(w, &blobPacket{data: []byte{1, 2, 3}}); err != nil {
		t.Fatalf("the writer stayed poisoned after Reset: %v", err)
	}
}

// Direction is declared in the schema and generated, so the server can refuse a
// packet only it is allowed to send before decoding one. A packet added to the
// schema in the wrong direction shows up here rather than as a probe that
// works.
func TestOpcodeDirectionsAreGenerated(t *testing.T) {
	for _, op := range []uint16{OpLogin, OpMove, OpAttack, OpPickup, OpRespawnReq, OpAllocStatPoint, OpPing} {
		if !IsClientPacket(op) {
			t.Errorf("%s is a c2s packet but IsClientPacket says otherwise", OpcodeName[op])
		}
	}
	for _, op := range []uint16{OpEnterWorld, OpSpawn, OpMapData, OpDamage, OpStatusUpdate} {
		if IsClientPacket(op) {
			t.Errorf("%s is s2c but IsClientPacket accepts it from a client", OpcodeName[op])
		}
	}
	if IsClientPacket(0xFFFF) {
		t.Error("an unknown opcode is accepted as a client packet")
	}
}
