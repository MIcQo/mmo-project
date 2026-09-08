// Package e2e drives a real server process over a real socket. It exists to
// prove the one property that unit tests cannot: that game state survives the
// server being killed outright.
package e2e

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mmo/server/internal/protocol"
)

const (
	defaultDBURL    = "postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable"
	defaultRedis    = "localhost:6380"
	packetTimeout   = 8 * time.Second
	bootTimeout     = 20 * time.Second
	serverBinaryEnv = "MMO_TEST_BINARY"
)

// ---------------------------------------------------------------- server

// Server is a gameserver child process. The test owns the process so it can
// SIGKILL it: a graceful shutdown would pass even against a broken write-behind
// design, so the durability assertions deliberately use the hard kill.
type Server struct {
	t         *testing.T
	binary    string
	dataDir   string
	readyPath string
	cmd       *exec.Cmd
	Addr      string

	// groundTTL, when set, overrides the server's drop lifetime. It lives on the
	// struct rather than being passed to Launch because Restart calls Launch
	// again, and a restarted server that quietly reverted to the default would
	// make an expiry test pass for the wrong reason.
	groundTTL time.Duration

	// loginMaxFailures, when set, overrides the per-IP credential limit. Same
	// reasoning as groundTTL: the production default is deliberately too large
	// to drive to its edge inside a test.
	loginMaxFailures int

	mode     string
	extraEnv []string
}

// StartServer builds the server once per test binary and launches it on an
// ephemeral port.
func StartServer(t *testing.T) *Server {
	t.Helper()
	return startServer(t, 0, 0)
}

// StartServerWithGroundTTL launches a server whose drops expire after ttl. The
// default lifetime is minutes long, which is right for the game and useless for
// a test that has to watch one expire.
func StartServerWithGroundTTL(t *testing.T, ttl time.Duration) *Server {
	t.Helper()
	return startServer(t, ttl, 0)
}

// StartServerWithLoginLimit launches a server that throttles a source IP after
// max failed credential attempts.
func StartServerWithLoginLimit(t *testing.T, max int) *Server {
	t.Helper()
	return startServer(t, 0, max)
}

// StartServerWithMode launches a server with a specific mode flag (-mode=auth, -mode=game, etc).
func StartServerWithMode(t *testing.T, mode string) *Server {
	t.Helper()
	s := &Server{
		t:         t,
		binary:    buildServer(t),
		dataDir:   dataDir(t),
		readyPath: filepath.Join(t.TempDir(), "ready"),
		mode:      mode,
	}
	s.Launch()
	t.Cleanup(s.Stop)
	return s
}

// StartServerWithEnv launches a server with extra environment overrides.
func StartServerWithEnv(t *testing.T, extraEnv ...string) *Server {
	t.Helper()
	s := &Server{
		t:         t,
		binary:    buildServer(t),
		dataDir:   dataDir(t),
		readyPath: filepath.Join(t.TempDir(), "ready"),
		extraEnv:  extraEnv,
	}
	s.Launch()
	t.Cleanup(s.Stop)
	return s
}

func startServer(t *testing.T, groundTTL time.Duration, loginMaxFailures int) *Server {
	t.Helper()

	s := &Server{
		t:                t,
		binary:           buildServer(t),
		dataDir:          dataDir(t),
		readyPath:        filepath.Join(t.TempDir(), "ready"),
		groundTTL:        groundTTL,
		loginMaxFailures: loginMaxFailures,
	}
	s.Launch()
	t.Cleanup(s.Stop)
	return s
}

// Launch starts the process and blocks until it is accepting connections.
func (s *Server) Launch() {
	s.t.Helper()
	_ = os.Remove(s.readyPath)

	args := []string{"-ready-file", s.readyPath}
	if s.mode != "" {
		args = append(args, "-mode="+s.mode)
	}
	cmd := exec.Command(s.binary, args...)
	cmd.Env = append(os.Environ(),
		"MMO_LISTEN_ADDR=127.0.0.1:0",
		"MMO_DB_URL="+dbURL(),
		"MMO_REDIS_ADDR="+redisAddr(),
		"MMO_DATA_DIR="+s.dataDir,
		"MMO_LOG_LEVEL=warn",
		// Off, so several servers in one `go test` run do not fight over a port.
		"MMO_METRICS_ADDR=",
		"MMO_ADMIN_ADDR=",
		// The suite creates accounts and mistypes passwords on purpose, all from
		// 127.0.0.1. The production default would be reached by the suite itself
		// rather than by the test that means to reach it.
		"MMO_LOGIN_MAX_FAILURES=1000",
	)
	if s.groundTTL > 0 {
		cmd.Env = append(cmd.Env, "MMO_GROUND_ITEM_TTL="+s.groundTTL.String())
	}
	if s.loginMaxFailures > 0 {
		cmd.Env = append(cmd.Env,
			fmt.Sprintf("MMO_LOGIN_MAX_FAILURES=%d", s.loginMaxFailures))
	}
	if len(s.extraEnv) > 0 {
		cmd.Env = append(cmd.Env, s.extraEnv...)
	}
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		s.t.Fatalf("start server: %v", err)
	}
	s.cmd = cmd

	deadline := time.Now().Add(bootTimeout)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(s.readyPath); err == nil && len(raw) > 0 {
			s.Addr = string(raw)
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	s.t.Fatalf("server did not become ready within %s", bootTimeout)
}

// Kill9 terminates the process with SIGKILL: no graceful shutdown, no flush, no
// deferred writes. Anything that survives this was already committed.
func (s *Server) Kill9() {
	s.t.Helper()
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	if err := s.cmd.Process.Kill(); err != nil {
		s.t.Fatalf("kill server: %v", err)
	}
	_, _ = s.cmd.Process.Wait()
	s.cmd = nil
	s.Addr = ""
}

// Restart is a hard kill followed by a fresh process, which is what the
// durability assertions actually mean by "survives a restart".
func (s *Server) Restart() {
	s.t.Helper()
	s.Kill9()
	s.Launch()
}

func (s *Server) Stop() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		_, _ = s.cmd.Process.Wait()
		s.cmd = nil
	}
}

// StopGracefully sends SIGTERM and waits for the process to exit on its own.
// The durability tests use Kill9 deliberately, but the graceful path has its
// own failure mode -- work the shutdown itself enqueues, onto workers the same
// signal could have stopped -- and only this exercises it.
func (s *Server) StopGracefully(timeout time.Duration) {
	s.t.Helper()
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		s.t.Fatalf("signal server: %v", err)
	}
	done := make(chan struct{})
	go func() {
		_, _ = s.cmd.Process.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		_ = s.cmd.Process.Kill()
		<-done
		s.t.Fatalf("server did not stop within %s of SIGTERM", timeout)
	}
	s.cmd = nil
	s.Addr = ""
}

var (
	buildOnce   sync.Once
	builtBinary string
	buildErr    error
)

func buildServer(t *testing.T) string {
	t.Helper()
	if env := os.Getenv(serverBinaryEnv); env != "" {
		return env
	}
	buildOnce.Do(func() {
		out := filepath.Join(os.TempDir(), fmt.Sprintf("mmo-gameserver-e2e-%d", os.Getpid()))
		cmd := exec.Command("go", "build", "-o", out, "./cmd/gameserver")
		cmd.Dir = serverRoot(t)
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			buildErr = err
			return
		}
		builtBinary = out
	})
	if buildErr != nil {
		t.Fatalf("build server: %v", buildErr)
	}
	return builtBinary
}

// serverRoot returns the server/ directory, walking up from the test's cwd.
func serverRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for i := 0; i < 5; i++ {
		if _, err := os.Stat(filepath.Join(dir, "cmd", "gameserver")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("could not locate the server directory")
	return ""
}

func dataDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(serverRoot(t), "data")
	if _, err := os.Stat(filepath.Join(dir, "maps", "map01.grid")); err != nil {
		t.Fatalf("map01.grid is missing -- run `make seed` first: %v", err)
	}
	return dir
}

func dbURL() string {
	if v := os.Getenv("MMO_DB_URL"); v != "" {
		return v
	}
	return defaultDBURL
}

func redisAddr() string {
	if v := os.Getenv("MMO_REDIS_ADDR"); v != "" {
		return v
	}
	return defaultRedis
}

// TestPool opens a pool for asserting directly against Postgres, which is how
// the test distinguishes "the client was told about an item" from "the item is
// really on disk".
func TestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), dbURL())
	if err != nil {
		t.Fatalf("open test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// ---------------------------------------------------------------- client

// Client is a headless game client. It reuses internal/protocol, so the test
// exercises the same codec the real client will.
type Client struct {
	t    *testing.T
	conn net.Conn

	mu       sync.Mutex
	received []protocol.Packet
	// matched records which packets an Await has already claimed. Awaits do not
	// consume the packets they skip past: a Spawn delivered on entering the
	// world must still be findable after several unrelated assertions.
	matched map[int]bool
	closed  bool
}

// Dial opens a TLS connection. The server mints its own certificate at boot, so
// there is nothing to verify it against -- the point of the handshake here is
// that the listener has no plaintext mode at all.
func Dial(t *testing.T, addr string) *Client {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	c := &Client{t: t, conn: conn, matched: map[int]bool{}}
	go c.readLoop()
	t.Cleanup(c.Close)
	return c
}

func (c *Client) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	_ = c.conn.Close()
}

func (c *Client) readLoop() {
	header := make([]byte, protocol.HeaderSize)
	for {
		if _, err := io.ReadFull(c.conn, header); err != nil {
			return
		}
		length := binary.LittleEndian.Uint16(header[0:2])
		op := binary.LittleEndian.Uint16(header[2:4])
		body := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(c.conn, body); err != nil {
				return
			}
		}
		pkt, err := protocol.DecodePayload(op, body)
		if err != nil {
			return
		}
		c.mu.Lock()
		c.received = append(c.received, pkt)
		c.mu.Unlock()
	}
}

func (c *Client) Send(p protocol.Packet) {
	c.t.Helper()
	w := protocol.NewWriter(256)
	frame, err := protocol.EncodeFrame(w, p)
	if err != nil {
		c.t.Fatalf("encode %T: %v", p, err)
	}
	if _, err := c.conn.Write(frame); err != nil {
		c.t.Fatalf("write %T: %v", p, err)
	}
}

// Await waits for a packet matching pred and claims it, so a later Await for
// the same shape does not return the same packet twice. Non-matching packets
// are left untouched and remain visible to other assertions.
func (c *Client) Await(what string, pred func(protocol.Packet) bool) protocol.Packet {
	c.t.Helper()
	deadline := time.Now().Add(packetTimeout)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for i, p := range c.received {
			if c.matched[i] || !pred(p) {
				continue
			}
			c.matched[i] = true
			c.mu.Unlock()
			return p
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	c.t.Fatalf("timed out after %s waiting for %s", packetTimeout, what)
	return nil
}

// AwaitOp is the common case: wait for any packet of a given opcode.
func (c *Client) AwaitOp(op uint16) protocol.Packet {
	c.t.Helper()
	return c.Await(protocol.OpcodeName[op], func(p protocol.Packet) bool { return p.Op() == op })
}

// ExpectNone asserts that no unclaimed packet matching pred arrives within d.
func (c *Client) ExpectNone(what string, d time.Duration, pred func(protocol.Packet) bool) {
	c.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		for i, p := range c.received {
			if c.matched[i] {
				continue
			}
			if pred(p) {
				c.mu.Unlock()
				c.t.Fatalf("received %s but expected none", what)
			}
		}
		c.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
}

// ClaimAll marks every already-received packet matching pred as consumed, so
// a following Await sees only what arrives from now on. It reports how many it
// claimed. Regeneration, for instance, produces VitalsUpdates for as long as a
// character is hurt, and a wait for the revive has to look past all of them.
func (c *Client) ClaimAll(pred func(protocol.Packet) bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for i, p := range c.received {
		if !c.matched[i] && pred(p) {
			c.matched[i] = true
			n++
		}
	}
	return n
}

// Scan visits every packet received so far, in arrival order. Unlike Await it
// claims nothing, so an assertion that has to accumulate across many packets can
// run repeatedly without consuming what it counts.
func (c *Client) Scan(visit func(protocol.Packet)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.received {
		visit(p)
	}
}

// Seen reports whether any received packet matches pred, without claiming it.
func (c *Client) Seen(pred func(protocol.Packet) bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.received {
		if pred(p) {
			return true
		}
	}
	return false
}
