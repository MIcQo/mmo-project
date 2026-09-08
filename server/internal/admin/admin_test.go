package admin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mmo/server/internal/cache"
	"mmo/server/internal/db"
	"mmo/server/internal/game"
	"mmo/server/internal/gamedata"
)

func setupTestGameServer(t *testing.T) *game.Server {
	t.Helper()
	pool, err := db.Open(context.Background(), "postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable")
	if err != nil {
		t.Skipf("no database: %v", err)
	}
	t.Cleanup(pool.Close)

	c, _ := cache.Open(context.Background(), "localhost:6380")
	t.Cleanup(func() { _ = c.Close() })

	data, err := gamedata.NewStore("../../data/protos")
	if err != nil {
		t.Fatalf("gamedata: %v", err)
	}

	return game.NewServer(context.Background(), pool, c, data, nil, 1, 10, time.Minute)
}

func basicAuthHeader(user, pass string) string {
	cred := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
	return "Basic " + cred
}

func TestAdminAPIAuthentication(t *testing.T) {
	gs := setupTestGameServer(t)
	srv := NewServer(context.Background(), gs, ":0", "testadmin", "secretpass")

	// 1. Unauthorized request
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	w := httptest.NewRecorder()
	srv.basicAuth(srv.handleStatus)(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", w.Code)
	}

	// 2. Wrong credentials
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "wrong"))
	w = httptest.NewRecorder()
	srv.basicAuth(srv.handleStatus)(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for wrong pass, got %d", w.Code)
	}

	// 3. Authorized request
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "secretpass"))
	w = httptest.NewRecorder()
	srv.basicAuth(srv.handleStatus)(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", w.Code)
	}

	var data map[string]any
	if err := json.NewDecoder(w.Body).Decode(&data); err != nil {
		t.Fatalf("decode status json: %v", err)
	}
	if _, ok := data["uptime_seconds"]; !ok {
		t.Fatalf("missing uptime_seconds in status: %+v", data)
	}
}

func TestAdminAPINoticeAndAnticheat(t *testing.T) {
	gs := setupTestGameServer(t)
	srv := NewServer(context.Background(), gs, ":0", "testadmin", "secretpass")

	// 1. Post Notice
	body, _ := json.Marshal(map[string]string{"message": "Hello from Admin"})
	req := httptest.NewRequest(http.MethodPost, "/api/notice", bytes.NewReader(body))
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "secretpass"))
	w := httptest.NewRecorder()
	srv.basicAuth(srv.handleNotice)(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for notice, got %d", w.Code)
	}

	// 2. Get Anti-cheat alerts
	req = httptest.NewRequest(http.MethodGet, "/api/anticheat/alerts?limit=10", nil)
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "secretpass"))
	w = httptest.NewRecorder()
	srv.basicAuth(srv.handleAnticheatAlerts)(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for alerts, got %d", w.Code)
	}

	// 3. Configure Anti-cheat auto-kick
	autoKick := true
	cfgBody, _ := json.Marshal(map[string]any{"auto_kick": autoKick})
	req = httptest.NewRequest(http.MethodPost, "/api/anticheat/config", bytes.NewReader(cfgBody))
	req.Header.Set("Authorization", basicAuthHeader("testadmin", "secretpass"))
	w = httptest.NewRecorder()
	srv.basicAuth(srv.handleAnticheatConfig)(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for anticheat config, got %d", w.Code)
	}
}
