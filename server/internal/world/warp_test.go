package world

import (
	"testing"

	"mmo/server/internal/gamedata"
)

func testWarps() []gamedata.Warp {
	return []gamedata.Warp{
		{ID: "out", MapID: 1, X: 50, Y: 50, Radius: 2.5, TargetMap: 2, TargetX: 10, TargetY: 10, MinLevel: 3},
	}
}

func TestWarpAtFindsOnlyThePad(t *testing.T) {
	z := &Zone{warps: testWarps()}
	if w := z.warpAt(50, 50); w == nil || w.ID != "out" {
		t.Fatal("standing on the pad found no warp")
	}
	// The rim counts; a pad you can stand on the edge of and not cross is a pad
	// that works intermittently.
	if w := z.warpAt(52.4, 50); w == nil {
		t.Fatal("the edge of the pad did not register")
	}
	if w := z.warpAt(53, 50); w != nil {
		t.Fatalf("a position outside the radius matched warp %s", w.ID)
	}
	if w := z.warpAt(200, 200); w != nil {
		t.Fatalf("a position across the map matched warp %s", w.ID)
	}
}

// A player standing on a pad sends ten movement packets a second. Queueing a
// departure for each would free the same slab slot repeatedly.
func TestAWarpIsQueuedOnlyOnce(t *testing.T) {
	z := &Zone{warps: testWarps()}
	e := &Entity{Kind: KindPlayer, level: 5, HP: 100}
	w := &z.warps[0]

	z.queueWarp(e, w)
	z.queueWarp(e, w)
	z.queueWarp(e, w)
	if len(z.pendingWarps) != 1 {
		t.Fatalf("three movement packets on one pad queued %d departures", len(z.pendingWarps))
	}
	if !e.warping {
		t.Fatal("the entity was not marked as warping")
	}
}

// The gate is checked on the zone goroutine against the level the zone
// believes, and a refusal must not mark the player as departing -- they are
// still standing on the map they were on.
func TestTheLevelGateRefusesWithoutQueueing(t *testing.T) {
	z := &Zone{warps: testWarps()}
	e := &Entity{Kind: KindPlayer, level: 1, HP: 100}

	z.queueWarp(e, &z.warps[0])
	if len(z.pendingWarps) != 0 {
		t.Fatal("a character below the gate was queued for departure anyway")
	}
	if e.warping {
		t.Fatal("a refused warp marked the entity as warping")
	}
	if e.warpRefusedFor != "out" {
		t.Fatalf("the refusal was not recorded (got %q), so it would repeat every packet",
			e.warpRefusedFor)
	}
}

// warpSaved, not warping, is what tells removeEntity the snapshot is already
// written. A player who steps onto a pad and disconnects before the tick drains
// it has not crossed, and must still have their progress saved -- at the origin.
func TestQueueingAWarpDoesNotMarkTheSnapshotWritten(t *testing.T) {
	z := &Zone{warps: testWarps()}
	e := &Entity{Kind: KindPlayer, level: 5, HP: 100}

	z.queueWarp(e, &z.warps[0])
	if e.warpSaved {
		t.Fatal("queueing a warp claimed the destination snapshot was written; " +
			"a disconnect before the drain would lose everything since the last checkpoint")
	}
}

// onMove refuses a dead player before it ever looks at warps, but onEnter does
// not: a character who died standing on a pad and logged back in would cross as
// a corpse.
func TestADeadPlayerDoesNotWarp(t *testing.T) {
	z := &Zone{warps: testWarps()}
	e := &Entity{Kind: KindPlayer, level: 5, HP: 0}

	z.queueWarp(e, &z.warps[0])
	if len(z.pendingWarps) != 0 || e.warping {
		t.Fatal("a dead character was queued for departure")
	}
}
