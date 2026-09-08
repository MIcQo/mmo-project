package anticheat

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"mmo/server/internal/metrics"
)

type ViolationType string

const (
	ViolationSpeed    ViolationType = "speed"
	ViolationWall     ViolationType = "wall"
	ViolationTeleport ViolationType = "teleport"
	ViolationAttack   ViolationType = "attack"
)

type Severity string

const (
	SeverityWarning  Severity = "warning"
	SeverityAlert    Severity = "alert"
	SeverityCritical Severity = "critical"
)

type Alert struct {
	ID        int64         `json:"id"`
	Timestamp time.Time     `json:"timestamp"`
	CharID    int64         `json:"char_id"`
	Name      string        `json:"name"`
	Type      ViolationType `json:"type"`
	Severity  Severity      `json:"severity"`
	Details   string        `json:"details"`
	X         float32       `json:"x"`
	Y         float32       `json:"y"`
}

type playerHistory struct {
	lastViolation time.Time
	speedCount    int
	wallCount     int
	teleportCount int
	attackCount   int
	totalInWindow int
	windowStart   time.Time
}

type Tracker struct {
	mu          sync.RWMutex
	alerts      []Alert
	maxAlerts   int
	alertSeq    int64
	players     map[int64]*playerHistory
	windowSize  time.Duration
	alertThresh int
	kickThresh  int
	autoKick    bool

	// Telemetry counters
	totalSpeed    atomic.Uint64
	totalWall     atomic.Uint64
	totalTeleport atomic.Uint64
	totalAttack   atomic.Uint64
	totalAlerts   atomic.Uint64
	totalKicks    atomic.Uint64
}

var (
	globalTracker *Tracker
	once          sync.Once
)

// GlobalTracker returns the server-wide anti-cheat telemetry tracker.
func GlobalTracker() *Tracker {
	once.Do(func() {
		globalTracker = NewTracker(500, 5*time.Second, 5, 20, false)
		metrics.Publish("anticheat", func() any {
			return globalTracker.Stats()
		})
	})
	return globalTracker
}

func NewTracker(maxAlerts int, windowSize time.Duration, alertThresh, kickThresh int, autoKick bool) *Tracker {
	if maxAlerts <= 0 {
		maxAlerts = 500
	}
	if windowSize <= 0 {
		windowSize = 5 * time.Second
	}
	if alertThresh <= 0 {
		alertThresh = 5
	}
	if kickThresh <= 0 {
		kickThresh = 20
	}
	return &Tracker{
		maxAlerts:   maxAlerts,
		alerts:      make([]Alert, 0, maxAlerts),
		players:     make(map[int64]*playerHistory),
		windowSize:  windowSize,
		alertThresh: alertThresh,
		kickThresh:  kickThresh,
		autoKick:    autoKick,
	}
}

func (t *Tracker) SetAutoKick(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.autoKick = enabled
}

func (t *Tracker) SetThresholds(alertThresh, kickThresh int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.alertThresh = alertThresh
	t.kickThresh = kickThresh
}

func (t *Tracker) RecordSpeedViolation(charID int64, name string, x, y, dist, budget float32) bool {
	t.totalSpeed.Add(1)
	details := fmt.Sprintf("moved %.2f tiles against budget %.2f", dist, budget)
	return t.record(charID, name, ViolationSpeed, details, x, y)
}

func (t *Tracker) RecordWallViolation(charID int64, name string, x, y float32) bool {
	t.totalWall.Add(1)
	details := fmt.Sprintf("attempted move into non-walkable tile at (%.1f, %.1f)", x, y)
	return t.record(charID, name, ViolationWall, details, x, y)
}

func (t *Tracker) RecordTeleportViolation(charID int64, name string, fromX, fromY, toX, toY float32) bool {
	t.totalTeleport.Add(1)
	details := fmt.Sprintf("jumped from (%.1f, %.1f) to (%.1f, %.1f)", fromX, fromY, toX, toY)
	return t.record(charID, name, ViolationTeleport, details, toX, toY)
}

func (t *Tracker) RecordAttackViolation(charID int64, name string, reason string) bool {
	t.totalAttack.Add(1)
	return t.record(charID, name, ViolationAttack, reason, 0, 0)
}

func (t *Tracker) record(charID int64, name string, vtype ViolationType, details string, x, y float32) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	now := time.Now()
	h, ok := t.players[charID]
	if !ok {
		h = &playerHistory{windowStart: now}
		t.players[charID] = h
	}

	if now.Sub(h.windowStart) > t.windowSize {
		h.windowStart = now
		h.totalInWindow = 0
		h.speedCount = 0
		h.wallCount = 0
		h.teleportCount = 0
		h.attackCount = 0
	}

	h.totalInWindow++
	h.lastViolation = now
	switch vtype {
	case ViolationSpeed:
		h.speedCount++
	case ViolationWall:
		h.wallCount++
	case ViolationTeleport:
		h.teleportCount++
	case ViolationAttack:
		h.attackCount++
	}

	var kick bool
	if h.totalInWindow >= t.kickThresh {
		t.totalKicks.Add(1)
		t.addAlertLocked(charID, name, vtype, SeverityCritical, fmt.Sprintf("%s (total violations in window: %d)", details, h.totalInWindow), x, y, now)
		if t.autoKick {
			kick = true
		}
	} else if h.totalInWindow == t.alertThresh {
		t.totalAlerts.Add(1)
		t.addAlertLocked(charID, name, vtype, SeverityAlert, fmt.Sprintf("%s (violations in window: %d)", details, h.totalInWindow), x, y, now)
	} else if vtype == ViolationTeleport {
		// Teleports are automatically warning level on first occurrence
		t.addAlertLocked(charID, name, vtype, SeverityWarning, details, x, y, now)
	}

	return kick
}

func (t *Tracker) addAlertLocked(charID int64, name string, vtype ViolationType, sev Severity, details string, x, y float32, now time.Time) {
	t.alertSeq++
	alert := Alert{
		ID:        t.alertSeq,
		Timestamp: now,
		CharID:    charID,
		Name:      name,
		Type:      vtype,
		Severity:  sev,
		Details:   details,
		X:         x,
		Y:         y,
	}

	if len(t.alerts) >= t.maxAlerts {
		// Shift ring buffer
		copy(t.alerts, t.alerts[1:])
		t.alerts[len(t.alerts)-1] = alert
	} else {
		t.alerts = append(t.alerts, alert)
	}
}

// RecentAlerts returns the most recent alerts up to limit, newest first.
func (t *Tracker) RecentAlerts(limit int) []Alert {
	t.mu.RLock()
	defer t.mu.RUnlock()

	n := len(t.alerts)
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]Alert, limit)
	for i := 0; i < limit; i++ {
		out[i] = t.alerts[n-1-i]
	}
	return out
}

func (t *Tracker) ClearAlerts() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.alerts = t.alerts[:0]
}

func (t *Tracker) Stats() map[string]any {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return map[string]any{
		"speed_violations":    t.totalSpeed.Load(),
		"wall_violations":     t.totalWall.Load(),
		"teleport_violations": t.totalTeleport.Load(),
		"attack_violations":   t.totalAttack.Load(),
		"alerts_total":        t.totalAlerts.Load(),
		"kicks_total":         t.totalKicks.Load(),
		"active_tracked":      len(t.players),
		"recent_alerts_count": len(t.alerts),
		"auto_kick_enabled":   t.autoKick,
	}
}
