package net

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"sync/atomic"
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
	tlsCfg   *tls.Config
}

// ErrNoTLS is returned when Listen is called without a TLS configuration.
// Credentials cross this socket in the login exchange, so there is no
// plaintext mode to fall back to.
var ErrNoTLS = errors.New("net: a TLS configuration is required")

// Listen binds addr and serves TLS. Build tlsCfg with TLSConfig.
func Listen(addr string, h Handler, tlsCfg *tls.Config) (*Server, error) {
	if tlsCfg == nil {
		return nil, ErrNoTLS
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	return &Server{listener: l, handler: h, tlsCfg: tlsCfg}, nil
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
			// coalesce them into visible stutter. This has to happen before the
			// TLS wrap, because after it the socket is no longer a *net.TCPConn
			// and the type assertion would silently stop matching.
			_ = tcp.SetNoDelay(true)
		}
		// The handshake is deliberately left implicit. crypto/tls runs it on the
		// first Read, which happens on this connection's own read goroutine;
		// handshaking here instead would block Accept behind one slow client.
		sock = tls.Server(sock, s.tlsCfg)

		c := newConn(sock)
		accepted.Add(1)
		active.Add(1)
		slog.Debug("client connected", "conn", c.ID, "remote", c.Remote)
		s.handler.OnConnect(c)
		go c.writeLoop()
		go c.readLoop(s.handler)
	}
}

func (s *Server) Close() error { return s.listener.Close() }

// ---------------------------------------------------------------- metrics

var (
	accepted    atomic.Uint64
	active      atomic.Int64
	rateLimited atomic.Uint64
	oversize    atomic.Uint64
	queueFull   atomic.Uint64
	// badDirection counts clients that sent a server-to-client opcode. Nothing
	// legitimate does, so a non-zero value is somebody probing the protocol.
	badDirection atomic.Uint64
)

// Metrics is a snapshot of connection-level counters. Every field is an atomic
// read, so it is safe to gather from the metrics endpoint's goroutine.
type Metrics struct {
	Accepted     uint64 `json:"accepted"`
	Active       int64  `json:"active"`
	RateLimited  uint64 `json:"rate_limited"`
	Oversize     uint64 `json:"oversize_frames"`
	QueueFull    uint64 `json:"outbound_queue_full"`
	BadDirection uint64 `json:"wrong_direction_opcodes"`
}

func Snapshot() Metrics {
	return Metrics{
		Accepted:     accepted.Load(),
		Active:       active.Load(),
		RateLimited:  rateLimited.Load(),
		Oversize:     oversize.Load(),
		QueueFull:    queueFull.Load(),
		BadDirection: badDirection.Load(),
	}
}
