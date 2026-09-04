package game

import (
	stdnet "net"
	"sync"
	"time"
)

// maxTrackedIPs bounds the limiter's memory. Rotating source addresses would
// otherwise grow the map without limit, which turns a login-throttle into a
// memory exhaustion vector.
const maxTrackedIPs = 65536

// loginLimiter throttles failed credential attempts per source IP.
//
// The per-connection maxLoginFailures counter is not enough on its own: it
// costs an attacker one TCP handshake per few guesses and nothing else. This
// counts across connections from the same host.
//
// Only *failures* are counted. A shared NAT sending thousands of successful
// logins is not an attack, and charging it would lock out a whole office.
//
// This holds a mutex, which the zone actor never does. That is not a violation
// of the "no locks on entity state" rule: this is session-layer state, reached
// from many connection read goroutines at once, and it never touches the world.
type loginLimiter struct {
	max    int
	window time.Duration

	mu   sync.Mutex
	fail map[string]*ipFailures
}

type ipFailures struct {
	count   int
	expires time.Time
}

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	return &loginLimiter{max: max, window: window, fail: make(map[string]*ipFailures)}
}

// clientIP strips the ephemeral port from a Conn.Remote. Keying on the full
// host:port would make the limiter a no-op, because every reconnect arrives
// from a fresh port -- which is exactly the hole this closes.
func clientIP(remote string) string {
	host, _, err := stdnet.SplitHostPort(remote)
	if err != nil {
		return remote
	}
	return host
}

// allow reports whether this IP may make another credential attempt.
func (l *loginLimiter) allow(ip string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.fail[ip]
	if !ok {
		return true
	}
	if now.After(e.expires) {
		delete(l.fail, ip)
		return true
	}
	return e.count < l.max
}

// charge records one failed attempt against this IP and extends its window, so
// an attacker who keeps guessing keeps the lockout alive.
func (l *loginLimiter) charge(ip string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	e, ok := l.fail[ip]
	if !ok || now.After(e.expires) {
		if len(l.fail) >= maxTrackedIPs {
			l.evictLocked(now)
		}
		l.fail[ip] = &ipFailures{count: 1, expires: now.Add(l.window)}
		return
	}
	e.count++
	e.expires = now.Add(l.window)
}

// clear forgets an IP's failures. A correct password is the evidence that the
// host on the other end is a player who fumbled, not someone guessing.
func (l *loginLimiter) clear(ip string) {
	l.mu.Lock()
	delete(l.fail, ip)
	l.mu.Unlock()
}

// sweep drops expired entries. Called on a timer so a burst of one-off
// attackers does not leave their counters resident until the map fills.
func (l *loginLimiter) sweep() {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for ip, e := range l.fail {
		if now.After(e.expires) {
			delete(l.fail, ip)
		}
	}
}

// runSweeper prunes expired entries until ctx is done.
func (l *loginLimiter) runSweeper(done <-chan struct{}) {
	t := time.NewTicker(l.window)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			l.sweep()
		}
	}
}

// evictLocked makes room when the map is at its cap. It drops every expired
// entry, and if that was not enough, samples a handful of live ones and evicts
// the closest to expiry. Losing a counter costs an attacker's progress being
// forgotten; refusing to track would cost real players their logins, which is
// the worse failure.
func (l *loginLimiter) evictLocked(now time.Time) {
	for ip, e := range l.fail {
		if now.After(e.expires) {
			delete(l.fail, ip)
		}
	}
	if len(l.fail) < maxTrackedIPs {
		return
	}
	const sample = 8
	var victim string
	var soonest time.Time
	seen := 0
	for ip, e := range l.fail {
		if victim == "" || e.expires.Before(soonest) {
			victim, soonest = ip, e.expires
		}
		if seen++; seen >= sample {
			break
		}
	}
	delete(l.fail, victim)
}

// tracked reports how many IPs currently carry failures, for the metrics
// endpoint.
func (l *loginLimiter) tracked() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fail)
}
