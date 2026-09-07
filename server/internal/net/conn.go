// Package net owns the TCP listener and the two goroutines each connection
// gets: one reading frames, one writing them. Game logic never touches a socket
// directly -- it calls Conn.Send, which is safe from any goroutine.
package net

import (
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"mmo/server/internal/protocol"
)

const (
	// outboundQueue is how far a client may fall behind before we consider it
	// unrecoverable. Dropping the connection is correct: blocking here would
	// stall whichever goroutine is broadcasting, which is usually a zone actor.
	outboundQueue = 512

	readTimeout  = 60 * time.Second
	writeTimeout = 10 * time.Second

	// maxPacketsPerWindow bounds how fast one connection may talk. The frame
	// header already bounds a single packet; nothing bounded their rate, so a
	// client could spin the decoder and the zone mailbox for the cost of one
	// socket.
	//
	// The ceiling is set well above anything legitimate: the client sends
	// movement at 10 Hz and the zone itself only honours MaxMovesPerTick (8) per
	// 20 Hz tick, i.e. 160/s. A slower limit would disconnect real players
	// whenever a lag spike delivered a backlog in one read.
	maxPacketsPerWindow = 200
	rateWindow          = time.Second
)

// writerPool keeps encode buffers off the heap in the broadcast path.
var writerPool = sync.Pool{
	New: func() any { return protocol.NewWriter(512) },
}

var nextConnID atomic.Uint64

// Conn is one client socket.
type Conn struct {
	ID     uint64
	Remote string

	sock net.Conn
	out  chan []byte

	closeOnce sync.Once
	closed    chan struct{}

	// Session is opaque state owned by the game layer. It is set and read only
	// by this connection's read goroutine, so it needs no lock.
	Session any
}

func newConn(sock net.Conn) *Conn {
	return &Conn{
		ID:     nextConnID.Add(1),
		Remote: sock.RemoteAddr().String(),
		sock:   sock,
		out:    make(chan []byte, outboundQueue),
		closed: make(chan struct{}),
	}
}

// NewTestConn creates a Conn for testing with its write loop started.
func NewTestConn(sock net.Conn) *Conn {
	c := newConn(sock)
	go c.writeLoop()
	return c
}

// EncodeShared encodes a packet into a freshly allocated frame that may be
// enqueued on many connections at once. Frames are immutable after encoding, so
// a broadcast costs one encode and one allocation for the whole neighbourhood
// rather than one per observer.
//
// The returned slice must not be mutated by the caller.
func EncodeShared(p protocol.Packet) ([]byte, error) {
	w := writerPool.Get().(*protocol.Writer)
	defer writerPool.Put(w)

	frame, err := protocol.EncodeFrame(w, p)
	if err != nil {
		return nil, err
	}
	// The pooled buffer is reused on the next call, so hand back a copy.
	buf := make([]byte, len(frame))
	copy(buf, frame)
	return buf, nil
}

// Send encodes and queues one packet for this connection. Use it for
// per-connection replies; use EncodeShared plus SendRaw to broadcast.
func (c *Conn) Send(p protocol.Packet) {
	frame, err := EncodeShared(p)
	if err != nil {
		slog.Error("encode packet", "op", protocol.OpcodeName[p.Op()], "err", err)
		return
	}
	c.SendRaw(frame)
}

// SendRaw queues an already-encoded frame. It never blocks: a client whose
// queue is full is disconnected instead, because blocking here would stall
// whichever zone actor is broadcasting.
//
// Safe to call from any goroutine. The frame must not be mutated afterwards.
func (c *Conn) SendRaw(frame []byte) {
	select {
	case c.out <- frame:
	default:
		queueFull.Add(1)
		slog.Warn("client outbound queue full, dropping connection", "conn", c.ID, "remote", c.Remote)
		c.Close()
	}
}

func (c *Conn) Close() {
	c.closeOnce.Do(func() {
		close(c.closed)
		_ = c.sock.Close()
	})
}

func (c *Conn) Closed() <-chan struct{} { return c.closed }

// writeLoop drains the outbound queue. It is the only goroutine that writes to
// the socket.
func (c *Conn) writeLoop() {
	defer c.Close()
	for {
		select {
		case <-c.closed:
			return
		case frame := <-c.out:
			if err := c.sock.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
				return
			}
			if _, err := c.sock.Write(frame); err != nil {
				return
			}
		}
	}
}

// readLoop decodes frames and hands each to the handler. It is the only
// goroutine that reads from the socket, so a handler may keep per-connection
// state in Conn.Session without synchronisation.
func (c *Conn) readLoop(h Handler) {
	defer func() {
		h.OnDisconnect(c)
		c.Close()
		active.Add(-1)
	}()

	header := make([]byte, protocol.HeaderSize)
	payload := make([]byte, protocol.MaxFrameSize)

	// Rate-limit state. This goroutine is the only reader of the socket, so
	// these are plain locals rather than anything synchronised.
	windowStart := time.Now()
	windowCount := 0

	for {
		if err := c.sock.SetReadDeadline(time.Now().Add(readTimeout)); err != nil {
			return
		}
		if _, err := io.ReadFull(c.sock, header); err != nil {
			if err != io.EOF && err != io.ErrUnexpectedEOF {
				slog.Debug("read header", "conn", c.ID, "err", err)
			}
			return
		}

		length := int(binary.LittleEndian.Uint16(header[0:2]))
		op := binary.LittleEndian.Uint16(header[2:4])

		if length > protocol.MaxFrameSize {
			oversize.Add(1)
			slog.Warn("oversize frame, dropping connection", "conn", c.ID, "len", length)
			return
		}

		// The window is reset rather than slid, so a client can spend its budget
		// twice across a window boundary. That is the point: a burst is
		// forgiven, a sustained flood is not.
		now := time.Now()
		if now.Sub(windowStart) >= rateWindow {
			windowStart, windowCount = now, 0
		}
		windowCount++
		if windowCount > maxPacketsPerWindow {
			rateLimited.Add(1)
			slog.Warn("packet rate ceiling exceeded, dropping connection",
				"conn", c.ID, "remote", c.Remote, "packets", windowCount, "window", rateWindow)
			return
		}
		// An s2c opcode arriving from a client is not a packet, it is a probe:
		// nothing legitimate sends one, and decoding it would allocate a
		// frame-sized buffer per attempt for a value the session layer would
		// then throw away with a warning. Refused before the body is even read,
		// and treated like any other malformed frame -- the connection goes.
		if !protocol.IsClientPacket(op) {
			badDirection.Add(1)
			slog.Warn("client sent a server-to-client opcode, dropping connection",
				"conn", c.ID, "remote", c.Remote, "op", protocol.OpcodeName[op], "opcode", op)
			return
		}

		body := payload[:length]
		if length > 0 {
			if _, err := io.ReadFull(c.sock, body); err != nil {
				return
			}
		}

		pkt, err := protocol.DecodePayload(op, body)
		if err != nil {
			slog.Warn("malformed packet, dropping connection",
				"conn", c.ID, "op", protocol.OpcodeName[op], "opcode", op, "err", err)
			return
		}
		h.OnPacket(c, pkt, time.Now())
	}
}
