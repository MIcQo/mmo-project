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
	}
	if c.TickHz <= 0 || c.TickHz > 100 {
		return Config{}, fmt.Errorf("MMO_TICK_HZ must be in 1..100, got %d", c.TickHz)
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
