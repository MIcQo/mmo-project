package admin

import (
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime"
	"strconv"
	"time"

	"mmo/server/internal/anticheat"
	"mmo/server/internal/game"
)

//go:embed static/*
var staticFS embed.FS

type Server struct {
	ctx        context.Context
	gameServer *game.Server
	addr       string
	user       string
	pass       string
	startTime  time.Time
}

func NewServer(ctx context.Context, gameServer *game.Server, addr, user, pass string) *Server {
	if addr == "" {
		addr = ":8080"
	}
	if user == "" {
		user = "admin"
	}
	if pass == "" {
		pass = "admin"
	}
	return &Server{
		ctx:        ctx,
		gameServer: gameServer,
		addr:       addr,
		user:       user,
		pass:       pass,
		startTime:  time.Now(),
	}
}

func (s *Server) basicAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(u), []byte(s.user)) != 1 ||
			subtle.ConstantTimeCompare([]byte(p), []byte(s.pass)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="MMO Admin Dashboard"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) Start() (*http.Server, error) {
	mux := http.NewServeMux()

	// REST APIs (authenticated)
	mux.HandleFunc("/api/status", s.basicAuth(s.handleStatus))
	mux.HandleFunc("/api/players", s.basicAuth(s.handlePlayers))
	mux.HandleFunc("/api/player/kick", s.basicAuth(s.handlePlayerKick))
	mux.HandleFunc("/api/player/ban", s.basicAuth(s.handlePlayerBan))
	mux.HandleFunc("/api/player/unban", s.basicAuth(s.handlePlayerUnban))
	mux.HandleFunc("/api/player/item", s.basicAuth(s.handlePlayerItem))
	mux.HandleFunc("/api/player/gold", s.basicAuth(s.handlePlayerGold))
	mux.HandleFunc("/api/notice", s.basicAuth(s.handleNotice))
	mux.HandleFunc("/api/anticheat/alerts", s.basicAuth(s.handleAnticheatAlerts))
	mux.HandleFunc("/api/anticheat/stats", s.basicAuth(s.handleAnticheatStats))
	mux.HandleFunc("/api/anticheat/config", s.basicAuth(s.handleAnticheatConfig))

	// Static UI
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, fmt.Errorf("embedded static fs: %w", err)
	}
	fileServer := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.basicAuth(func(w http.ResponseWriter, r *http.Request) {
			fileServer.ServeHTTP(w, r)
		})(w, r)
	})

	srv := &http.Server{
		Addr:              s.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-s.ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	go func() {
		slog.Info("admin dashboard listening", "addr", s.addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Warn("admin dashboard stopped", "err", err)
		}
	}()

	return srv, nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	players := s.gameServer.ListOnlinePlayers()
	data := map[string]any{
		"online_players": len(players),
		"uptime_seconds": int(time.Since(s.startTime).Seconds()),
		"goroutines":     runtime.NumGoroutine(),
		"alloc_mb":       mem.Alloc / (1024 * 1024),
		"sys_mb":         mem.Sys / (1024 * 1024),
		"mode":           string(s.gameServer.Mode()),
		"anticheat":      anticheat.GlobalTracker().Stats(),
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

func (s *Server) handlePlayers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	players := s.gameServer.ListOnlinePlayers()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(players)
}

func (s *Server) handlePlayerKick(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CharName string `json:"char_name"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, msg := s.gameServer.AdminKickPlayer(req.CharName, req.Reason)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handlePlayerBan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CharName string `json:"char_name"`
		Reason   string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, msg := s.gameServer.AdminBanPlayer(req.CharName, req.Reason)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handlePlayerUnban(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Username string `json:"username"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, msg := s.gameServer.AdminUnbanUser(req.Username)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handlePlayerItem(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CharName string `json:"char_name"`
		Vnum     int    `json:"vnum"`
		Count    int    `json:"count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Count <= 0 {
		req.Count = 1
	}
	ok, msg := s.gameServer.AdminGiveItem(req.CharName, req.Vnum, req.Count)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handlePlayerGold(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		CharName string `json:"char_name"`
		Amount   int64  `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ok, msg := s.gameServer.AdminGiveGold(req.CharName, req.Amount)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handleNotice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Message string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.Message == "" {
		http.Error(w, "message required", http.StatusBadRequest)
		return
	}
	s.gameServer.BroadcastNotice(req.Message)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "message": "notice broadcasted"})
}

func (s *Server) handleAnticheatAlerts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 100
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if l, err := strconv.Atoi(lStr); err == nil && l > 0 {
			limit = l
		}
	}
	alerts := anticheat.GlobalTracker().RecentAlerts(limit)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(alerts)
}

func (s *Server) handleAnticheatStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(anticheat.GlobalTracker().Stats())
}

func (s *Server) handleAnticheatConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		AutoKick    *bool `json:"auto_kick"`
		AlertThresh *int  `json:"alert_thresh"`
		KickThresh  *int  `json:"kick_thresh"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.AutoKick != nil {
		anticheat.GlobalTracker().SetAutoKick(*req.AutoKick)
	}
	if req.AlertThresh != nil && req.KickThresh != nil {
		anticheat.GlobalTracker().SetThresholds(*req.AlertThresh, *req.KickThresh)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "stats": anticheat.GlobalTracker().Stats()})
}
