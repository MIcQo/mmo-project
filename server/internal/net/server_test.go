package net

import (
	"context"
	"encoding/binary"
	"io"
	stdnet "net"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

type echoHandler struct{ connected chan *Conn }

func (h *echoHandler) OnConnect(c *Conn)  { h.connected <- c }
func (h *echoHandler) OnDisconnect(*Conn) {}
func (h *echoHandler) OnPacket(c *Conn, p protocol.Packet, _ time.Time) {
	if ping, ok := p.(*protocol.Ping); ok {
		c.Send(&protocol.Pong{ClientTime: ping.ClientTime, ServerTime: 7})
	}
}

func TestListenAndRoundTripOverTCP(t *testing.T) {
	h := &echoHandler{connected: make(chan *Conn, 1)}
	srv, err := Listen("127.0.0.1:0", h)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx)

	conn, err := stdnet.Dial("tcp", srv.Addr())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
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
	srv, _ := Listen("127.0.0.1:0", h)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.Serve(ctx)

	conn, err := stdnet.Dial("tcp", srv.Addr())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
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
