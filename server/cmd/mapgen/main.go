// Command mapgen writes the server's authoritative terrain attribute grids and,
// beside each, the heightmap the client renders. The client draws terrain from
// the heightmap but never decides what is walkable -- that is the server's copy,
// and this file is where it comes from.
//
// Both outputs come from the same map definition (maps.go), which is what makes
// the terrain an explanation of the collision rather than decoration near it.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"mmo/server/internal/world"
)

func main() {
	gridDir := flag.String("grid-dir", "server/data/maps", "directory for the .grid files")
	heightDir := flag.String("height-dir", "", "directory for the .height client assets (skipped when empty)")
	only := flag.Int("map", 0, "generate only this map id (0 generates all)")
	flag.Parse()

	generated := 0
	for i := range allMaps {
		d := &allMaps[i]
		if *only != 0 && d.ID != *only {
			continue
		}
		generate(d, *gridDir, *heightDir)
		generated++
	}
	if generated == 0 {
		fatal("no map with id %d", *only)
	}
}

func generate(d *mapDef, gridDir, heightDir string) {
	if d.SafezoneRadius > world.GuaranteedVisionRadius {
		fatal("%s: safezone radius %.0f exceeds the guaranteed vision radius %d: "+
			"every mob a player can see would be inside the safezone, and so unattackable",
			d.Name, d.SafezoneRadius, world.GuaranteedVisionRadius)
	}

	m := world.NewCollisionMap(d.ID, d.Width, d.Height, d.Tile,
		float32(d.SpawnX), float32(d.SpawnY))

	for ty := 0; ty < d.Height; ty++ {
		for tx := 0; tx < d.Width; tx++ {
			switch {
			case d.inBorder(tx, ty):
				m.SetAttr(tx, ty, world.AttrBlocked)
			case d.inRock(tx, ty):
				m.SetAttr(tx, ty, world.AttrBlocked)
			case d.inWater(tx, ty):
				m.SetAttr(tx, ty, world.AttrBlocked|world.AttrWater)
			}
			if d.inSafezone(tx, ty) {
				m.SetAttr(tx, ty, world.AttrSafezone)
			}
		}
	}

	if !m.Walkable(float32(d.SpawnX), float32(d.SpawnY)) {
		fatal("%s: spawn point (%.0f, %.0f) is blocked -- landmarks overlap",
			d.Name, d.SpawnX, d.SpawnY)
	}
	for _, r := range d.Rocks {
		if m.Walkable(float32(r.X), float32(r.Y)) {
			fatal("%s: rock centre (%.0f, %.0f) is walkable -- the collision test "+
				"would pass vacuously", d.Name, r.X, r.Y)
		}
	}

	gridPath := filepath.Join(gridDir, d.Name+".grid")
	if err := os.MkdirAll(gridDir, 0o755); err != nil {
		fatal("%s: create %s: %v", d.Name, gridDir, err)
	}
	if err := m.Save(gridPath); err != nil {
		fatal("%s: save: %v", d.Name, err)
	}

	blocked := 0
	for ty := 0; ty < d.Height; ty++ {
		for tx := 0; tx < d.Width; tx++ {
			if m.AttrAt(tx, ty)&world.AttrBlocked != 0 {
				blocked++
			}
		}
	}
	fmt.Printf("mapgen: wrote %s -- %dx%d tiles, %d blocked (%.1f%%), spawn (%.0f, %.0f)\n",
		gridPath, d.Width, d.Height, blocked,
		100*float64(blocked)/float64(d.Width*d.Height), d.SpawnX, d.SpawnY)

	// The heightmap is render data for the client and never reaches the
	// server's world: collision stays 2D. It is generated here because it has
	// to agree with the landmarks above -- a river the client draws somewhere
	// other than where the grid blocks it is worse than no river.
	if heightDir == "" {
		return
	}
	heightPath := filepath.Join(heightDir, d.Name+".height")
	minH, maxH, err := writeHeightmap(d, heightPath)
	if err != nil {
		fatal("%s: write heightmap: %v", d.Name, err)
	}
	fmt.Printf("mapgen: wrote %s -- %dx%d samples, height %.2f..%.2f, water at %.2f\n",
		heightPath, d.Width, d.Height, minH, maxH, WaterLevel)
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
