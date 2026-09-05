// Command mapgen writes map01.grid: the server's authoritative terrain
// attribute grid. The client renders a matching grid but never decides what is
// walkable -- that is the server's copy, and this file is where it comes from.
package main

import (
	"flag"
	"fmt"
	"os"

	"mmo/server/internal/world"
)

// Landmarks are named constants because the e2e test walks into them by
// coordinate. If these move, the movement tests must move with them.
const (
	MapID  = 1
	Width  = 512
	Height = 512
	Tile   = 1.0

	SpawnX = 128.0
	SpawnY = 128.0

	// Must not exceed world.GuaranteedVisionRadius: combat is refused inside a
	// safezone, so a safezone larger than the area a player is guaranteed to
	// see would make every visible mob unattackable. Checked below.
	SafezoneRadius = 8.0

	// A blocked rock cluster due east of spawn: close enough to walk into
	// within the max-speed budget, far enough not to touch the safezone.
	RockCenterX = 150.0
	RockCenterY = 128.0
	RockRadius  = 8.0

	// A north-south river with a bridge gap, so the far side stays reachable.
	RiverMinX       = 200
	RiverMaxX       = 208
	BridgeMinY      = 250
	BridgeMaxY      = 260
	BorderThickness = 2
)

func main() {
	out := flag.String("out", "server/data/maps/map01.grid", "output .grid path")
	heightOut := flag.String("height-out", "", "output .height path (a client render asset; skipped when empty)")
	flag.Parse()

	if SafezoneRadius > world.GuaranteedVisionRadius {
		fatal("SafezoneRadius %.0f exceeds the guaranteed vision radius %d: "+
			"every mob a player can see would be inside the safezone, and so unattackable",
			SafezoneRadius, world.GuaranteedVisionRadius)
	}

	m := world.NewCollisionMap(MapID, Width, Height, Tile, SpawnX, SpawnY)

	for ty := 0; ty < Height; ty++ {
		for tx := 0; tx < Width; tx++ {
			switch {
			case tx < BorderThickness || ty < BorderThickness ||
				tx >= Width-BorderThickness || ty >= Height-BorderThickness:
				m.SetAttr(tx, ty, world.AttrBlocked)

			case withinCircle(tx, ty, RockCenterX, RockCenterY, RockRadius):
				m.SetAttr(tx, ty, world.AttrBlocked)

			case tx >= RiverMinX && tx <= RiverMaxX && (ty < BridgeMinY || ty > BridgeMaxY):
				m.SetAttr(tx, ty, world.AttrBlocked|world.AttrWater)
			}

			if withinCircle(tx, ty, SpawnX, SpawnY, SafezoneRadius) {
				m.SetAttr(tx, ty, world.AttrSafezone)
			}
		}
	}

	if !m.Walkable(SpawnX, SpawnY) {
		fatal("spawn point (%.0f, %.0f) is blocked -- landmark constants overlap", SpawnX, SpawnY)
	}
	if m.Walkable(RockCenterX, RockCenterY) {
		fatal("rock cluster centre is walkable -- the collision test would pass vacuously")
	}

	if err := m.Save(*out); err != nil {
		fatal("save: %v", err)
	}

	blocked := 0
	for ty := 0; ty < Height; ty++ {
		for tx := 0; tx < Width; tx++ {
			if m.AttrAt(tx, ty)&world.AttrBlocked != 0 {
				blocked++
			}
		}
	}
	fmt.Printf("mapgen: wrote %s -- %dx%d tiles, %d blocked (%.1f%%), spawn (%.0f, %.0f)\n",
		*out, Width, Height, blocked, 100*float64(blocked)/float64(Width*Height), SpawnX, SpawnY)

	// The heightmap is render data for the client and never reaches the server's
	// world: collision stays 2D. It is generated here because it has to agree
	// with the landmarks above -- a river the client draws somewhere other than
	// where the grid blocks it is worse than no river.
	if *heightOut != "" {
		minH, maxH, err := writeHeightmap(*heightOut)
		if err != nil {
			fatal("write heightmap: %v", err)
		}
		fmt.Printf("mapgen: wrote %s -- %dx%d samples, height %.2f..%.2f, water at %.2f\n",
			*heightOut, Width, Height, minH, maxH, WaterLevel)
	}
}

func withinCircle(tx, ty int, cx, cy, r float64) bool {
	dx := float64(tx) - cx
	dy := float64(ty) - cy
	return dx*dx+dy*dy <= r*r
}

func fatal(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "mapgen: "+f+"\n", a...)
	os.Exit(1)
}
