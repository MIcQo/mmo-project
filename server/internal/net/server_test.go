package net

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	stdnet "net"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// listenTLS starts a server on a self-signed certificate. Every test here
// speaks TLS because the listener has no other mode.
func listenTLS(t *testing.T, h Handler) *Server {
	t.Helper()
	cfg, selfSigned, err := TLSConfig("", "")
	if err != nil {
		t.Fatalf("tls config: %v", err)
	}
	if !selfSigned {
		t.Fatal("expected a generated certificate when no keypair is configured")
	}
	srv, err := Listen("127.0.0.1:0", h, cfg)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	return srv
}

// dialTLS is the client half. The certificate is minted in-process and signs
// only itself, so there is nothing for a client to verify it against.
func dialTLS(t *testing.T, addr string) stdnet.Conn {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	return conn
}

type echoHandler struct{ connected chan *Conn }

func (h *echoHandler) OnConnect(c *Conn)  { h.connected <- c }
func (h *echoHandler) OnDisconnect(*Conn) {}
func (h *echoHandler) OnPacket(c *Conn, p protocol.Packet, _ time.Time) {
	if ping, ok := p.(*protocol.Ping); ok {
		c.Send(&protocol.Pong{ClientTime: ping.ClientTime, ServerTime: 7})
	}
}

func TestListenAndRoundTripOverTLS(t *testing.T) {
	h := &echoHandler{connected: make(chan *Conn, 1)}
	srv := listenTLS(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx)

	conn := dialTLS(t, srv.Addr())
	defer conn.Close()

	select {
	case <-h.connected:
	case <-time.After(2 * time.Second):
		t.Fatal("server never reported the connection")
	}

	w := protocol.NewWriter(64)
	frame, _ := protocol.EncodeFrame(w, &protocol.Ping{ClientTime: 1234})
	if _, err := conn.Write(frame); err != nil {
		t.Fatalf("write: %v", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	header := make([]byte, protocol.HeaderSize)
	if _, err := io.ReadFull(conn, header); err != nil {
		t.Fatalf("read header: %v", err)
	}
	body := make([]byte, binary.LittleEndian.Uint16(header[0:2]))
	if _, err := io.ReadFull(conn, body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	pkt, err := protocol.DecodePayload(binary.LittleEndian.Uint16(header[2:4]), body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	pong, ok := pkt.(*protocol.Pong)
	if !ok {
		t.Fatalf("got %T, want *protocol.Pong", pkt)
	}
	if pong.ClientTime != 1234 || pong.ServerTime != 7 {
		t.Fatalf("pong = %+v", pong)
	}
}

// An oversize length header must cost the connection, not memory.
func TestOversizeFrameDropsConnection(t *testing.T) {
	h := &echoHandler{connected: make(chan *Conn, 1)}
	srv := listenTLS(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx)

	conn := dialTLS(t, srv.Addr())
	defer conn.Close()
	<-h.connected

	header := make([]byte, protocol.HeaderSize)
	binary.LittleEndian.PutUint16(header[0:2], 60000)
	binary.LittleEndian.PutUint16(header[2:4], protocol.OpPing)
	_, _ = conn.Write(header)

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection stayed open after an oversize frame header")
	}
}

// Listen must refuse to bind without a certificate. The listener has no
// plaintext mode, and a nil config silently falling back to one is exactly the
// regression this guards.
func TestListenRequiresTLS(t *testing.T) {
	h := &echoHandler{connected: make(chan *Conn, 1)}
	if _, err := Listen("127.0.0.1:0", h, nil); err != ErrNoTLS {
		t.Fatalf("Listen without TLS returned %v, want ErrNoTLS", err)
	}
}

// A plaintext client must get nothing back. This is what "passwords are no
// longer sent in the clear" actually rests on: a listener that quietly served
// both would pass every other test in this file.
func TestPlaintextClientGetsNoReply(t *testing.T) {
	h := &echoHandler{connected: make(chan *Conn, 1)}
	srv := listenTLS(t, h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx)

	conn, err := stdnet.Dial("tcp", srv.Addr())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// A bare frame is not a ClientHello. The handshake fails, so the packet
	// never reaches the handler.
	w := protocol.NewWriter(64)
	frame, _ := protocol.EncodeFrame(w, &protocol.Ping{ClientTime: 1234})
	if _, err := conn.Write(frame); err != nil {
		return // the server already hung up, which is the right answer
	}

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return // EOF or reset: no reply, as required
	}
	// Anything that arrives is a TLS alert record, which starts with the alert
	// content type (21). A Pong frame would start with its little-endian
	// payload length instead.
	if n >= protocol.HeaderSize && binary.LittleEndian.Uint16(buf[2:4]) == protocol.OpPong {
		t.Fatal("the server answered a plaintext client")
	}
}
