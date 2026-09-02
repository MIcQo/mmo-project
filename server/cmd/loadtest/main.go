// Command loadtest drives many headless clients at one zone.
//
// It is a sanity check, not a benchmark: the question it answers is whether the
// zone's tick stays inside its budget and whether memory is flat, which is what
// catches accidental allocation in the broadcast path. Watch the server's
// "zone stats" log lines while this runs.
package main

import (
	"crypto/tls"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"mmo/server/internal/protocol"
)

const (
	// homeSpread scatters bots over roughly 10 area-of-interest cells in each
	// direction (cells are 8 tiles wide).
	homeSpread = 40.0

	// leashRadius keeps a bot wandering near its home rather than drifting.
	leashRadius = 12.0
)

var (
	sent     atomic.Uint64
	received atomic.Uint64
	failed   atomic.Uint64
)

func main() {
	addr := flag.String("addr", "127.0.0.1:7777", "server address")
	clients := flag.Int("clients", 200, "number of simulated clients")
	duration := flag.Duration("duration", 5*time.Minute, "how long to run")
	prefix := flag.String("prefix", "bot", "account name prefix")
	flag.Parse()

	log.Printf("loadtest: %d clients against %s for %s", *clients, *addr, *duration)
	deadline := time.Now().Add(*duration)

	var wg sync.WaitGroup
	for i := 0; i < *clients; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := runBot(*addr, fmt.Sprintf("%s%d", *prefix, i), deadline); err != nil {
				failed.Add(1)
				log.Printf("bot %d: %v", i, err)
			}
		}(i)
		// Stagger connections so the accept path is not the thing under test.
		time.Sleep(10 * time.Millisecond)
	}

	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				log.Printf("sent=%d received=%d failed=%d",
					sent.Load(), received.Load(), failed.Load())
			}
		}
	}()

	wg.Wait()
	close(done)
	log.Printf("loadtest finished: sent=%d received=%d failed=%d",
		sent.Load(), received.Load(), failed.Load())
	if failed.Load() > 0 {
		os.Exit(1)
	}
}

func runBot(addr, name string, deadline time.Time) error {
	// The listener is TLS-only. A development server mints its own certificate,
	// so verification is skipped -- what is being measured here is the cost of
	// the handshake and the record layer, not the trust chain.
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()
	if tcp, ok := conn.NetConn().(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}

	inbox := make(chan protocol.Packet, 256)
	go readLoop(conn, inbox)

	send(conn, &protocol.CreateAccount{Username: name, Password: "loadtestpw"})
	send(conn, &protocol.Login{Username: name, Password: "loadtestpw"})

	// Wait for a character list, creating a character the first time round.
	var charID uint64
	created := false
	for charID == 0 {
		select {
		case p := <-inbox:
			if list, ok := p.(*protocol.CharList); ok {
				if len(list.Chars) > 0 {
					charID = list.Chars[0].ID
				} else if !created {
					created = true
					send(conn, &protocol.CreateCharacter{Name: "B" + name})
				}
			}
		case <-time.After(20 * time.Second):
			return fmt.Errorf("timed out waiting for a character list")
		}
	}

	send(conn, &protocol.CharSelect{CharID: charID})

	var x, y float32
	for {
		select {
		case p := <-inbox:
			if e, ok := p.(*protocol.EnterWorld); ok {
				x, y = e.X, e.Y
			}
		case <-time.After(20 * time.Second):
			return fmt.Errorf("timed out entering the world")
		}
		if x != 0 || y != 0 {
			break
		}
	}

	// Each bot gets its own home somewhere around the spawn point. Without this
	// every bot stays in one area-of-interest cell, which measures the
	// broadcast path but never the enter/leave diff that runs when an entity
	// crosses a cell boundary -- the part whose cost actually scales with
	// player count.
	rng := rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), uint64(len(name))))
	homeX := x + (rng.Float32()*2-1)*homeSpread
	homeY := y + (rng.Float32()*2-1)*homeSpread

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var seq uint32
	angle := rng.Float64() * 2 * math.Pi
	for time.Now().Before(deadline) {
		select {
		case <-ticker.C:
			// Steer back when the walk strays far from home, so bots stay
			// spread out instead of diffusing into one clump.
			dx, dy := float64(homeX-x), float64(homeY-y)
			if math.Hypot(dx, dy) > leashRadius {
				angle = math.Atan2(dy, dx)
			} else if rng.IntN(20) == 0 {
				angle = rng.Float64() * 2 * math.Pi
			}
			step := float32(0.4)
			nx := x + float32(math.Cos(angle))*step
			ny := y + float32(math.Sin(angle))*step
			seq++
			send(conn, &protocol.Move{Seq: seq, X: nx, Y: ny,
				Yaw: float32(angle), Moving: true})
			x, y = nx, ny
		case p := <-inbox:
			// A correction means the bot walked into terrain; follow the
			// server's authoritative position rather than fighting it.
			if mc, ok := p.(*protocol.MoveCorrect); ok {
				x, y = mc.X, mc.Y
				angle = rng.Float64() * 2 * math.Pi
			}
		}
	}
	return nil
}

func send(conn net.Conn, p protocol.Packet) {
	w := protocol.NewWriter(256)
	frame, err := protocol.EncodeFrame(w, p)
	if err != nil {
		return
	}
	if _, err := conn.Write(frame); err == nil {
		sent.Add(1)
	}
}

func readLoop(conn net.Conn, inbox chan<- protocol.Packet) {
	header := make([]byte, protocol.HeaderSize)
	body := make([]byte, protocol.MaxFrameSize)
	for {
		if _, err := io.ReadFull(conn, header); err != nil {
			close(inbox)
			return
		}
		length := int(binary.LittleEndian.Uint16(header[0:2]))
		op := binary.LittleEndian.Uint16(header[2:4])
		if length > 0 {
			if _, err := io.ReadFull(conn, body[:length]); err != nil {
				close(inbox)
				return
			}
		}
		received.Add(1)
		pkt, err := protocol.DecodePayload(op, body[:length])
		if err != nil {
			continue
		}
		select {
		case inbox <- pkt:
		default:
			// The bot only reacts to a few packet types; dropping the rest
			// keeps it from becoming the bottleneck.
		}
	}
}
