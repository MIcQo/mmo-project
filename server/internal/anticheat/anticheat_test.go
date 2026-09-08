package anticheat

import (
	"testing"
	"time"
)

func TestAnticheatTrackerAlertsAndThresholds(t *testing.T) {
	tracker := NewTracker(10, 1*time.Second, 3, 5, true)

	// Below threshold
	if tracker.RecordSpeedViolation(101, "Cheater1", 10, 20, 15.0, 5.0) {
		t.Fatalf("unexpected kick below threshold")
	}
	if tracker.RecordSpeedViolation(101, "Cheater1", 11, 20, 15.0, 5.0) {
		t.Fatalf("unexpected kick below threshold")
	}

	alerts := tracker.RecentAlerts(10)
	if len(alerts) != 0 {
		t.Fatalf("expected 0 alerts before threshold, got %d", len(alerts))
	}

	// Hit alert threshold (3)
	if tracker.RecordSpeedViolation(101, "Cheater1", 12, 20, 15.0, 5.0) {
		t.Fatalf("unexpected kick at alert threshold")
	}
	alerts = tracker.RecentAlerts(10)
	if len(alerts) != 1 {
		t.Fatalf("expected 1 alert, got %d", len(alerts))
	}
	if alerts[0].Severity != SeverityAlert {
		t.Fatalf("expected SeverityAlert, got %s", alerts[0].Severity)
	}

	// 4th violation
	tracker.RecordWallViolation(101, "Cheater1", 12, 21)

	// Hit kick threshold (5)
	shouldKick := tracker.RecordSpeedViolation(101, "Cheater1", 13, 20, 15.0, 5.0)
	if !shouldKick {
		t.Fatalf("expected shouldKick=true at kick threshold")
	}

	alerts = tracker.RecentAlerts(10)
	if len(alerts) != 2 {
		t.Fatalf("expected 2 alerts, got %d", len(alerts))
	}
	if alerts[0].Severity != SeverityCritical {
		t.Fatalf("expected newest alert to be SeverityCritical, got %s", alerts[0].Severity)
	}

	stats := tracker.Stats()
	if stats["speed_violations"].(uint64) != 4 {
		t.Fatalf("expected 4 speed violations, got %v", stats["speed_violations"])
	}
	if stats["wall_violations"].(uint64) != 1 {
		t.Fatalf("expected 1 wall violation, got %v", stats["wall_violations"])
	}
	if stats["kicks_total"].(uint64) != 1 {
		t.Fatalf("expected 1 kick, got %v", stats["kicks_total"])
	}
}

func TestAnticheatTeleportViolation(t *testing.T) {
	tracker := NewTracker(10, 1*time.Second, 5, 10, false)

	// Teleport creates warning immediately
	tracker.RecordTeleportViolation(102, "Teleporter", 10, 10, 50, 50)
	alerts := tracker.RecentAlerts(10)
	if len(alerts) != 1 {
		t.Fatalf("expected 1 alert, got %d", len(alerts))
	}
	if alerts[0].Severity != SeverityWarning || alerts[0].Type != ViolationTeleport {
		t.Fatalf("expected warning teleport alert, got %+v", alerts[0])
	}
}
