package e2e

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestListenerRefusesPlaintext is the assertion behind "passwords are no longer
// sent in the clear". Every other test in this suite dials TLS, so all of them
// would still pass against a listener that accepted both.
func TestListenerRefusesPlaintext(t *testing.T) {
	srv := StartServer(t)

	conn, err := net.Dial("tcp", srv.Addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// A login frame in the clear. The bytes are not a ClientHello, so the
	// handshake fails and the credentials never reach a handler.
	w := protocol.NewWriter(256)
	frame, err := protocol.EncodeFrame(w, &protocol.Login{Username: "someone", Password: "hunter2pw"})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if _, err := conn.Write(frame); err != nil {
		return // already hung up: the right answer
	}

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return // EOF or reset, as required
	}
	if n >= protocol.HeaderSize {
		op := uint16(buf[2]) | uint16(buf[3])<<8
		if op == protocol.OpLoginResult {
			t.Fatal("the server answered a plaintext login")
		}
	}
}

// TestLoginThrottleIsPerIPNotPerConnection is the assertion that discriminates
// this change from what was already there. maxLoginFailures closes a connection
// after five bad passwords, and an attacker simply reconnects; a per-connection
// counter passes any single-connection test. So this one spends its guesses
// across *separate* connections and then asserts the source IP is locked out --
// including for the correct password, which is what proves the limiter is
// keyed on the host and not on the socket.
func TestLoginThrottleIsPerIPNotPerConnection(t *testing.T) {
	const maxFailures = 4
	srv := StartServerWithLoginLimit(t, maxFailures)

	// Short enough for the 20-character username rule, unique enough to survive
	// a database that outlives the test run.
	user := fmt.Sprintf("thr%d", time.Now().UnixNano()%1e12)

	setup := Dial(t, srv.Addr)
	setup.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	if r := setup.AwaitOp(protocol.OpCreateAccountResult).(*protocol.CreateAccountResult); !r.OK {
		t.Fatalf("create account: %s", r.Reason)
	}
	setup.Close()

	// One bad password per connection, so nothing here is explained by the
	// per-connection counter.
	for i := 0; i < maxFailures; i++ {
		c := Dial(t, srv.Addr)
		c.Send(&protocol.Login{Username: user, Password: "wrong-password"})
		r := c.AwaitOp(protocol.OpLoginResult).(*protocol.LoginResult)
		if r.OK {
			t.Fatalf("attempt %d: a wrong password was accepted", i+1)
		}
		if strings.Contains(r.Reason, "too many") {
			t.Fatalf("attempt %d of %d was throttled early: %s", i+1, maxFailures, r.Reason)
		}
		c.Close()
	}

	// A fresh connection from the same host, and the correct password. It must
	// still be refused: the lockout follows the IP, not the socket.
	blocked := Dial(t, srv.Addr)
	blocked.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	r := blocked.AwaitOp(protocol.OpLoginResult).(*protocol.LoginResult)
	if r.OK {
		t.Fatal("a new connection from a throttled IP logged in with the right password")
	}
	if !strings.Contains(r.Reason, "too many") {
		t.Fatalf("expected a throttle refusal, got %q", r.Reason)
	}
}

// TestPacketRateCeilingDropsAFlood pins the other half of the ceiling. The
// frame header already bounds one packet's size; nothing bounded how many
// arrive, so a single socket could spin the decoder for free.
//
// The flood is Move packets rather than Ping deliberately. A Ping is answered,
// and 5000 unread answers would overflow the outbound queue and drop the
// connection for a different reason entirely -- the test would pass without the
// rate ceiling existing. A Move from a connection that is not in the world is
// discarded silently, so the only thing that can close this socket is the
// ceiling.
func TestPacketRateCeilingDropsAFlood(t *testing.T) {
	srv := StartServer(t)

	conn, err := tls.Dial("tcp", srv.Addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	w := protocol.NewWriter(64)
	frame, err := protocol.EncodeFrame(w, &protocol.Move{Seq: 1, X: 1, Y: 1})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	// Copied, because the writer's buffer is reused on the next encode.
	move := append([]byte(nil), frame...)

	// Well past the 200-per-second ceiling, as fast as the socket takes them.
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	for i := 0; i < 5000; i++ {
		if _, err := conn.Write(move); err != nil {
			return // the server hung up mid-flood, which is the point
		}
	}

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 4096)
	for {
		_, err := conn.Read(buf)
		if err == nil {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("the connection survived a 5000-packet flood")
		}
		return // closed, as required
	}
}

// A client has no business sending a server-to-client opcode. Before the
// direction table existed, one decoded normally and was thrown away with a log
// line in the session layer's default case -- which meant a probe could reach
// the decoder and make it allocate a frame-sized buffer, up to the packet rate
// ceiling, on nothing but a two-byte opcode.
//
// MapData is the sharpest example, because it is the packet that carries a
// bytes field: decoding one allocates and copies its blob. The refusal happens
// before the body is read at all now, and costs the prober its connection.
func TestAServerToClientOpcodeDropsTheConnection(t *testing.T) {
	srv := StartServer(t)

	conn, err := tls.Dial("tcp", srv.Addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()

	// Hand-framed rather than encoded, because the point is a frame no client
	// codec would ever produce: an s2c opcode with a plausible payload.
	payload := make([]byte, 64)
	frame := make([]byte, 0, protocol.HeaderSize+len(payload))
	frame = binary.LittleEndian.AppendUint16(frame, uint16(len(payload)))
	frame = binary.LittleEndian.AppendUint16(frame, protocol.OpMapData)
	frame = append(frame, payload...)

	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(frame); err != nil {
		return // hung up before the write completed, which is also a refusal
	}

	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf := make([]byte, 1024)
	for {
		_, err := conn.Read(buf)
		if err == nil {
			continue
		}
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("the connection survived a server-to-client opcode")
		}
		return // closed, as required
	}
}
