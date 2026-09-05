package main

import (
	"math"
	"testing"
)

// The heightmap exists so that what stops a player is visible. These assertions
// are the terrain half of that contract: every landmark the collision grid
// carves has to be somewhere a player can see it.
func TestTheHeightmapAgreesWithTheLandmarks(t *testing.T) {
	if h := heightAt(int(SpawnX), int(SpawnY)); math.Abs(float64(h)) > 0.01 {
		t.Errorf("the spawn town is at height %.2f, want flat ground at 0", h)
	}
	if h := heightAt(int(RockCenterX), int(RockCenterY)); h < RockRise*0.8 {
		t.Errorf("the rock cluster rises to %.2f, want at least %.2f -- a blocked "+
			"circle on flat ground reads as an invisible wall", h, RockRise*0.8)
	}

	// The river bed has to be under the water plane, or the client draws water
	// over dry ground and the crossing looks passable where it is not.
	riverX := (RiverMinX + RiverMaxX) / 2
	if h := heightAt(riverX, 100); h >= WaterLevel {
		t.Errorf("the river bed at x=%d is at %.2f, water sits at %.2f", riverX, h, WaterLevel)
	}
	// ...and the bridge gap must not be, or the one crossing is underwater.
	if h := heightAt(riverX, (BridgeMinY+BridgeMaxY)/2); h < WaterLevel {
		t.Errorf("the bridge gap is at %.2f, below the water plane at %.2f", h, WaterLevel)
	}

	if h := heightAt(0, 0); h < BorderRise*0.8 {
		t.Errorf("the map border is at %.2f, want a cliff of at least %.2f", h, BorderRise*0.8)
	}
}

// Land outside the river must stay above the water plane. Without the clamp in
// heightAt, a dip in the noise becomes a lake in the middle of a field the
// server considers perfectly walkable.
func TestOnlyTheRiverIsUnderWater(t *testing.T) {
	for ty := BorderThickness; ty < Height-BorderThickness; ty += 7 {
		for tx := BorderThickness; tx < Width-BorderThickness; tx += 7 {
			inRiver := tx >= RiverMinX-4 && tx <= RiverMaxX+4
			if inRiver {
				continue
			}
			if h := heightAt(tx, ty); h < WaterLevel {
				t.Fatalf("tile (%d, %d) is at %.2f, under the water plane at %.2f, "+
					"but it is not part of the river", tx, ty, h, WaterLevel)
			}
		}
	}
}

// The generator is a pure function of the tile. Two `make seed` runs that
// disagreed would put one player's terrain out of step with another's.
func TestTheHeightmapIsDeterministic(t *testing.T) {
	for _, p := range [][2]int{{3, 3}, {128, 128}, {150, 128}, {204, 77}, {400, 411}} {
		a := heightAt(p[0], p[1])
		b := heightAt(p[0], p[1])
		if a != b {
			t.Fatalf("heightAt(%d, %d) returned %.6f then %.6f", p[0], p[1], a, b)
		}
	}
}
