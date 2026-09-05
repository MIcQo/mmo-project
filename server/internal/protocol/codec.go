// Package protocol implements the binary wire format. codec.go is hand-written
// and stable; packets_gen.go is generated from schema/packets.yaml by
// tools/packetgen and must not be edited.
package protocol

import (
	"encoding/binary"
	"errors"
	"math"
)

// MaxFrameSize caps a single payload. Anything larger is a malformed or hostile
// peer and the connection is dropped rather than allocated for.
const MaxFrameSize = 8192

// HeaderSize is uint16 payloadLen + uint16 opcode.
const HeaderSize = 4

var (
	ErrShortRead     = errors.New("protocol: truncated packet")
	ErrStringTooLong = errors.New("protocol: string exceeds frame limit")
	ErrTooManyItems  = errors.New("protocol: array length exceeds frame limit")
	ErrBlobTooLong   = errors.New("protocol: blob exceeds frame limit")
	ErrUnknownOpcode = errors.New("protocol: unknown opcode")
)

// Packet is implemented by every generated packet type.
type Packet interface {
	Op() uint16
	Encode(w *Writer)
	Decode(r *Reader) error
}

// ---------------------------------------------------------------- Writer

// Writer appends little-endian values to a byte slice. Callers reuse the
// backing array via Reset so the tick path does not allocate per packet.
//
// Like Reader, it carries a sticky error. Only Blob sets one: a value too large
// to frame is a bug in the caller rather than a hostile peer, and the
// alternative -- String's silent truncation -- turns a map into a *wrong* map.
// Reset clears it, so a reused Writer is not poisoned for the life of a
// connection by one oversized value.
type Writer struct {
	buf []byte
	err error
}

func NewWriter(capacity int) *Writer { return &Writer{buf: make([]byte, 0, capacity)} }

func (w *Writer) Reset()        { w.buf, w.err = w.buf[:0], nil }
func (w *Writer) Err() error    { return w.err }
func (w *Writer) Bytes() []byte { return w.buf }
func (w *Writer) Len() int      { return len(w.buf) }

func (w *Writer) U8(v uint8) { w.buf = append(w.buf, v) }
func (w *Writer) Bool(v bool) {
	if v {
		w.buf = append(w.buf, 1)
	} else {
		w.buf = append(w.buf, 0)
	}
}
func (w *Writer) U16(v uint16)  { w.buf = binary.LittleEndian.AppendUint16(w.buf, v) }
func (w *Writer) U32(v uint32)  { w.buf = binary.LittleEndian.AppendUint32(w.buf, v) }
func (w *Writer) U64(v uint64)  { w.buf = binary.LittleEndian.AppendUint64(w.buf, v) }
func (w *Writer) I16(v int16)   { w.U16(uint16(v)) }
func (w *Writer) I32(v int32)   { w.U32(uint32(v)) }
func (w *Writer) I64(v int64)   { w.U64(uint64(v)) }
func (w *Writer) F32(v float32) { w.U32(math.Float32bits(v)) }

func (w *Writer) String(s string) {
	if len(s) > MaxFrameSize {
		s = s[:MaxFrameSize]
	}
	w.U16(uint16(len(s)))
	w.buf = append(w.buf, s...)
}

// Blob writes a u16-length-prefixed byte slice. It deliberately does not
// truncate the way String does: the blobs that travel this way are map data,
// and a short map is a wrong map rather than a clipped label. An oversized one
// sets the sticky error and writes nothing, which EncodeFrame turns into a
// refused frame.
func (w *Writer) Blob(b []byte) {
	if len(b) > MaxFrameSize {
		if w.err == nil {
			w.err = ErrBlobTooLong
		}
		return
	}
	w.U16(uint16(len(b)))
	w.buf = append(w.buf, b...)
}

// ---------------------------------------------------------------- Reader

// Reader decodes little-endian values with a sticky error: once a read runs off
// the end of the buffer every later read is a no-op and Err reports the failure.
// Generated Decode methods therefore need no per-field error checks.
type Reader struct {
	b   []byte
	i   int
	err error
}

func NewReader(b []byte) *Reader { return &Reader{b: b} }

func (r *Reader) Reset(b []byte) { r.b, r.i, r.err = b, 0, nil }
func (r *Reader) Err() error     { return r.err }

func (r *Reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if r.i+n > len(r.b) {
		r.err = ErrShortRead
		return nil
	}
	s := r.b[r.i : r.i+n]
	r.i += n
	return s
}

func (r *Reader) U8() uint8 {
	s := r.take(1)
	if s == nil {
		return 0
	}
	return s[0]
}

func (r *Reader) Bool() bool { return r.U8() != 0 }

func (r *Reader) U16() uint16 {
	s := r.take(2)
	if s == nil {
		return 0
	}
	return binary.LittleEndian.Uint16(s)
}

func (r *Reader) U32() uint32 {
	s := r.take(4)
	if s == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(s)
}

func (r *Reader) U64() uint64 {
	s := r.take(8)
	if s == nil {
		return 0
	}
	return binary.LittleEndian.Uint64(s)
}

func (r *Reader) I16() int16   { return int16(r.U16()) }
func (r *Reader) I32() int32   { return int32(r.U32()) }
func (r *Reader) I64() int64   { return int64(r.U64()) }
func (r *Reader) F32() float32 { return math.Float32frombits(r.U32()) }

func (r *Reader) String() string {
	n := int(r.U16())
	if r.err != nil {
		return ""
	}
	if n > MaxFrameSize {
		r.err = ErrStringTooLong
		return ""
	}
	s := r.take(n)
	if s == nil {
		return ""
	}
	return string(s)
}

// Blob reads a u16-length-prefixed byte slice. It copies, where String gets a
// copy for free from the string conversion: take returns a view into the read
// buffer, and net.Conn allocates that buffer once per connection and reuses it
// for every frame, so a returned view would be overwritten by the next packet.
func (r *Reader) Blob() []byte {
	n := int(r.U16())
	if r.err != nil {
		return nil
	}
	if n > MaxFrameSize {
		r.err = ErrBlobTooLong
		return nil
	}
	s := r.take(n)
	if s == nil {
		return nil
	}
	return append([]byte(nil), s...)
}

// Count reads a u16 array length and rejects values that could not possibly fit
// in a frame, so a hostile length cannot drive a huge allocation.
func (r *Reader) Count() int {
	n := int(r.U16())
	if r.err != nil {
		return 0
	}
	if n > MaxFrameSize {
		r.err = ErrTooManyItems
		return 0
	}
	return n
}

// ---------------------------------------------------------------- framing

// EncodeFrame writes a complete on-the-wire frame (header + payload) into w and
// returns the bytes. The length header is patched in after the payload is
// encoded, so no size pre-calculation is needed per packet type.
func EncodeFrame(w *Writer, p Packet) ([]byte, error) {
	w.Reset()
	w.U16(0) // payload length placeholder
	w.U16(p.Op())
	p.Encode(w)

	if err := w.Err(); err != nil {
		return nil, err
	}
	n := w.Len() - HeaderSize
	if n > MaxFrameSize {
		return nil, ErrStringTooLong
	}
	binary.LittleEndian.PutUint16(w.buf[0:2], uint16(n))
	return w.buf, nil
}

// DecodePayload builds the packet for op and decodes payload into it.
func DecodePayload(op uint16, payload []byte) (Packet, error) {
	p := NewByOpcode(op)
	if p == nil {
		return nil, ErrUnknownOpcode
	}
	r := NewReader(payload)
	if err := p.Decode(r); err != nil {
		return nil, err
	}
	return p, nil
}
