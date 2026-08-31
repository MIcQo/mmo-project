package net

import (
	"context"
	"log/slog"
	"net"
	"time"

	"mmo/server/internal/protocol"
)

// Handler receives connection lifecycle events and decoded packets. Every
// callback for a given connection runs on that connection's read goroutine, in
// order, so implementations need no per-connection locking.
type Handler interface {
	OnConnect(c *Conn)
	// recvAt is when the frame arrived, stamped on the read goroutine. Movement
	// validation must use this rather than the zone tick's clock: a tick drains
	// several queued moves at once, and against a batched clock the later ones
	// would look like zero-elapsed teleports and be wrongly rejected.
	OnPacket(c *Conn, p protocol.Packet, recvAt time.Time)
	OnDisconnect(c *Conn)
}

type Server struct {
	listener net.Listener
	handler  Handler
}

func Listen(addr string, h Handler) (*Server, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return &Server{listener: l, handler: h}, nil
}

// Addr reports the bound address, which matters when the caller asked for :0.
func (s *Server) Addr() string { return s.listener.Addr().String() }

// Serve accepts connections until ctx is cancelled.
func (s *Server) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		_ = s.listener.Close()
	}()

	for {
		sock, err := s.listener.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
				return err
			}
		}
		if tcp, ok := sock.(*net.TCPConn); ok {
			// Movement packets are small and latency-sensitive; Nagle would
			// coalesce them into visible stutter.
			_ = tcp.SetNoDelay(true)
		}
		c := newConn(sock)
		slog.Debug("client connected", "conn", c.ID, "remote", c.Remote)
		s.handler.OnConnect(c)
		go c.writeLoop()
		go c.readLoop(s.handler)
	}
}

func (s *Server) Close() error { return s.listener.Close() }
