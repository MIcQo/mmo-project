package main

import (
	"math"
	"testing"
)

// The heightmap exists so that what stops a player is visible. These assertions
// are the terrain half of that contract, and they run over *every* map: a
// landmark added to one definition and not reflected in its terrain is the
// failure this catches.
func TestEveryMapsHeightmapAgreesWithItsLandmarks(t *testing.T) {
	for i := range allMaps {
		d := &allMaps[i]
		t.Run(d.Name, func(t *testing.T) {
			if h := heightAt(d, int(d.SpawnX), int(d.SpawnY)); math.Abs(float64(h)) > 0.01 {
				t.Errorf("the spawn town is at height %.2f, want flat ground at 0", h)
			}
			for _, r := range d.Rocks {
				if h := heightAt(d, int(r.X), int(r.Y)); float64(h) < r.Rise*0.8 {
					t.Errorf("the rock at (%.0f, %.0f) rises to %.2f, want at least %.2f -- "+
						"a blocked circle on flat ground reads as an invisible wall",
						r.X, r.Y, h, r.Rise*0.8)
				}
			}
			for _, w := range d.Waters {
				mid := (w.Min + w.Max) / 2
				// A tile in the band and outside the crossing must be under water...
				wetX, wetY := mid, w.GapMin-20
				if !w.Vertical {
					wetX, wetY = w.GapMin-20, mid
				}
				if h := heightAt(d, wetX, wetY); float64(h) >= WaterLevel {
					t.Errorf("the water bed at (%d, %d) is at %.2f, water sits at %.2f",
						wetX, wetY, h, WaterLevel)
				}
				// ...and the crossing must not be, or the one ford is drowned.
				dryX, dryY := mid, (w.GapMin+w.GapMax)/2
				if !w.Vertical {
					dryX, dryY = (w.GapMin+w.GapMax)/2, mid
				}
				if h := heightAt(d, dryX, dryY); float64(h) < WaterLevel {
					t.Errorf("the crossing at (%d, %d) is at %.2f, below the water plane at %.2f",
						dryX, dryY, h, WaterLevel)
				}
			}
			if h := heightAt(d, 0, 0); h < BorderRise*0.8 {
				t.Errorf("the map border is at %.2f, want a cliff of at least %.2f", h, BorderRise*0.8)
			}
		})
	}
}

// Land outside a water band must stay above the water plane. Without the clamp
// in heightAt, a dip in the noise becomes a lake in the middle of a field the
// server considers perfectly walkable.
func TestOnlyWaterBandsAreUnderWater(t *testing.T) {
	for i := range allMaps {
		d := &allMaps[i]
		t.Run(d.Name, func(t *testing.T) {
			for ty := d.BorderThickness; ty < d.Height-d.BorderThickness; ty += 7 {
				for tx := d.BorderThickness; tx < d.Width-d.BorderThickness; tx += 7 {
					if nearWater(d, tx, ty) {
						continue
					}
					if h := heightAt(d, tx, ty); float64(h) < WaterLevel {
						t.Fatalf("tile (%d, %d) is at %.2f, under the water plane at %.2f, "+
							"but it is not part of a water band", tx, ty, h, WaterLevel)
					}
				}
			}
		})
	}
}

// nearWater is deliberately generous: the bank blend reaches past the blocked
// tiles, and terrain a little below the plane there is the bank, not a bug.
func nearWater(d *mapDef, tx, ty int) bool {
	for _, w := range d.Waters {
		across := tx
		if !w.Vertical {
			across = ty
		}
		pad := int(w.BankBlendPad) + 2
		if across >= w.Min-pad && across <= w.Max+pad {
			return true
		}
	}
	return false
}

// The generator is a pure function of the map and the tile. Two `make seed`
// runs that disagreed would put one player's terrain out of step with another's.
func TestTheHeightmapIsDeterministic(t *testing.T) {
	for i := range allMaps {
		d := &allMaps[i]
		for _, p := range [][2]int{{3, 3}, {64, 64}, {128, 128}, {256, 240}, {400, 411}} {
			if a, b := heightAt(d, p[0], p[1]), heightAt(d, p[0], p[1]); a != b {
				t.Fatalf("%s: heightAt(%d, %d) returned %.6f then %.6f", d.Name, p[0], p[1], a, b)
			}
		}
	}
}

// Two maps that generated identical terrain would make the warp pointless. The
// definitions differ, and the noise is offset per map id so the rolling ground
// differs too.
func TestMapsAreDistinct(t *testing.T) {
	if len(allMaps) < 2 {
		t.Skip("only one map defined")
	}
	same := 0
	total := 0
	for ty := 40; ty < 400; ty += 17 {
		for tx := 40; tx < 400; tx += 17 {
			total++
			if heightAt(&allMaps[0], tx, ty) == heightAt(&allMaps[1], tx, ty) {
				same++
			}
		}
	}
	if same*2 > total {
		t.Fatalf("%d of %d sampled tiles have identical height on both maps", same, total)
	}
}
