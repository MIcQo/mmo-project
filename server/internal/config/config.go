// Package config holds the server's runtime configuration, sourced from the
// environment so that the e2e harness can start servers on isolated ports.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Config struct {
	ListenAddr string
	DBURL      string
	RedisAddr  string
	DataDir    string
	TickHz     int
	LogLevel   string
	// GroundItemTTL is how long a drop lies on the ground before it despawns.
	// Configurable because the e2e suite needs a lifetime short enough to watch
	// expire, while the restart-durability tests need one long enough that a
	// drop survives two SIGKILLs and a walk back to it.
	GroundItemTTL time.Duration

	// TLSCert and TLSKey point at the listener's keypair. Both empty means a
	// self-signed certificate is generated at boot, which is a development
	// convenience and never a deployment. There is no plaintext option.
	TLSCert string
	TLSKey  string

	// MetricsAddr serves counters over HTTP. Empty disables the endpoint, which
	// is what the e2e harness does so several servers can run without fighting
	// over a port. Bind it to loopback: it is unauthenticated.
	MetricsAddr string

	// AdminAddr serves the GM Web UI & API dashboard over HTTP.
	// Empty disables the endpoint (e.g. for tests).
	AdminAddr string
	AdminUser string
	AdminPass string

	// LoginMaxFailures and LoginFailureWindow bound how many failed credential
	// attempts one source IP may make. Only failures count, so a shared NAT is
	// not punished for its traffic, and the knobs exist because the e2e suite
	// needs to drive the limiter to its edge on purpose.
	LoginMaxFailures   int
	LoginFailureWindow time.Duration
}

func (c Config) TickInterval() time.Duration {
	return time.Second / time.Duration(c.TickHz)
}

func Load() (Config, error) {
	c := Config{
		ListenAddr: env("MMO_LISTEN_ADDR", ":7777"),
		DBURL:      env("MMO_DB_URL", "postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable"),
		RedisAddr:  env("MMO_REDIS_ADDR", "localhost:6380"),
		DataDir:    env("MMO_DATA_DIR", ""),
		TickHz:     envInt("MMO_TICK_HZ", 20),
		LogLevel:   env("MMO_LOG_LEVEL", "info"),

		GroundItemTTL: envDuration("MMO_GROUND_ITEM_TTL", 5*time.Minute),

		TLSCert:     env("MMO_TLS_CERT", ""),
		TLSKey:      env("MMO_TLS_KEY", ""),
		MetricsAddr: envAllowEmpty("MMO_METRICS_ADDR", "127.0.0.1:9095"),
		AdminAddr:   envAllowEmpty("MMO_ADMIN_ADDR", "127.0.0.1:8080"),
		AdminUser:   env("MMO_ADMIN_USER", "admin"),
		AdminPass:   env("MMO_ADMIN_PASS", "admin"),

		LoginMaxFailures:   envInt("MMO_LOGIN_MAX_FAILURES", 10),
		LoginFailureWindow: envDuration("MMO_LOGIN_FAILURE_WINDOW", 5*time.Minute),
	}
	if c.GroundItemTTL <= 0 {
		return Config{}, fmt.Errorf("MMO_GROUND_ITEM_TTL must be positive, got %s", c.GroundItemTTL)
	}
	if c.TickHz <= 0 || c.TickHz > 100 {
		return Config{}, fmt.Errorf("MMO_TICK_HZ must be in 1..100, got %d", c.TickHz)
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return Config{}, fmt.Errorf("MMO_TLS_CERT and MMO_TLS_KEY must be set together")
	}
	if c.LoginMaxFailures <= 0 {
		return Config{}, fmt.Errorf("MMO_LOGIN_MAX_FAILURES must be positive, got %d", c.LoginMaxFailures)
	}
	if c.LoginFailureWindow <= 0 {
		return Config{}, fmt.Errorf("MMO_LOGIN_FAILURE_WINDOW must be positive, got %s", c.LoginFailureWindow)
	}
	if c.DataDir == "" {
		c.DataDir = findDataDir()
	}
	return c, nil
}

// findDataDir walks up from the working directory looking for server/data.
// The Makefile invokes the binary both from the repo root (`make run`) and from
// server/ (`make migrate`), and the e2e harness runs it from a temp dir, so a
// single relative default cannot work for all three.
func findDataDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return "server/data"
	}
	for i := 0; i < 5; i++ {
		candidate := filepath.Join(dir, "server", "data")
		if st, err := os.Stat(candidate); err == nil && st.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "server/data"
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envAllowEmpty differs from env in treating an explicitly empty variable as a
// deliberate empty value rather than as "unset". MMO_METRICS_ADDR needs that:
// empty is how the e2e harness turns the endpoint off.
func envAllowEmpty(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
