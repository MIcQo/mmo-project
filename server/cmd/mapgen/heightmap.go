package main

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
)

// The heightmap is a *client* asset, and generating it here is the only reason
// this file sits in a server command.
//
// The server's world is 2D and stays 2D: collision is one attribute byte per
// tile and nothing about terrain height changes that. What the client does with
// this file is choose a render Y, which is why it never travels over the wire
// and never reaches internal/world.
//
// It is generated from the same landmark constants that carve the collision
// grid, which is the whole point: the rock cluster is a mound because it is
// blocked, the river is a channel because it is water, and the town is flat
// because it is the safezone. A player who is stopped by something can see what
// stopped them.

// HeightFileMagic identifies a .height file, in the same shape as the .grid
// magic so a stale one fails loudly rather than rendering as noise.
var HeightFileMagic = [8]byte{'M', 'M', 'O', 'H', 'G', 'T', 0, 0}

const HeightFileVersion uint16 = 1

// HeightHeaderSize is magic(8) + version(2) + mapID(2) + w(2) + h(2) +
// tileSize(4) + minHeight(4) + maxHeight(4) + waterLevel(4).
const HeightHeaderSize = 32

const (
	// WaterLevel is the plane the client floats water at. Land is clamped to 0
	// and above, so the only water on the map is where the river was carved --
	// a stray dip in the noise cannot become a puddle in the middle of a field.
	WaterLevel = -0.75

	// RiverBed is the depth at the middle of the channel. Deep enough that the
	// water plane reads as water rather than as a wet stripe.
	RiverBed = -2.5

	// HillAmplitude is how far the rolling noise rises. Deliberately gentle:
	// the server has no idea about height, so anything steep enough to look
	// like it should block movement would be lying.
	HillAmplitude = 3.0

	// RockRise and BorderRise turn the two blocked landmarks into terrain that
	// explains itself -- a mound and a cliff wall.
	RockRise   = 7.0
	BorderRise = 14.0

	// How far past each landmark the height blends back to the surrounding
	// terrain. Without a skirt every landmark is a cylinder.
	FlatSkirt = 10.0
	RockSkirt = 7.0
)

// heightAt is the terrain function. Deterministic, and a pure function of the
// tile: regenerating the map twice gives the same world, and the client's CPU
// sampler and its vertex shader read the same bytes rather than each computing
// their own answer.
func heightAt(tx, ty int) float32 {
	x, y := float64(tx), float64(ty)

	// Rolling ground, clamped at zero so the noise cannot dig below the water
	// plane and flood a field that the server thinks is dry land.
	h := HillAmplitude * fbm(x*0.012, y*0.012)
	if h < 0 {
		h = 0
	}

	// The town: flat, with a skirt so it is a clearing rather than a plateau.
	h *= riseFrom(dist(x, y, SpawnX, SpawnY), SafezoneRadius, SafezoneRadius+FlatSkirt)

	// The rock cluster: a mound over the blocked circle.
	if d := dist(x, y, RockCenterX, RockCenterY); d < RockRadius+RockSkirt {
		h += RockRise * (1 - smoothstep(d, RockRadius*0.4, RockRadius+RockSkirt))
	}

	// The river: carved below the water plane, banks blended over a few tiles.
	// The bridge gap is *not* special-cased -- a bridge is a prop the client can
	// stand on the flat ground of, and carving it would drop the crossing into
	// the water.
	if y < BridgeMinY || y > BridgeMaxY {
		mid := float64(RiverMinX+RiverMaxX) / 2
		half := float64(RiverMaxX-RiverMinX)/2 + 3
		if d := math.Abs(x - mid); d < half {
			bed := RiverBed * (1 - smoothstep(d, 0, half))
			h = h*smoothstep(d, 0, half) + bed
		}
	}

	// The border: a cliff wall, so the edge of the world is a place rather than
	// an invisible refusal.
	edge := math.Min(math.Min(x, y), math.Min(Width-1-x, Height-1-y))
	if edge < BorderThickness+6 {
		h += BorderRise * (1 - smoothstep(edge, float64(BorderThickness), BorderThickness+6))
	}

	return float32(h)
}

// riseFrom is 0 inside the inner radius and 1 outside the outer one, used to
// fade a feature *out* rather than in.
func riseFrom(d, inner, outer float64) float64 { return smoothstep(d, inner, outer) }

func smoothstep(v, lo, hi float64) float64 {
	if hi <= lo {
		return 1
	}
	t := (v - lo) / (hi - lo)
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	return t * t * (3 - 2*t)
}

func dist(x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	return math.Sqrt(dx*dx + dy*dy)
}

// fbm is four octaves of value noise in roughly [-1, 1]. Value noise rather
// than a library: it is fifteen lines, it has no dependency, and the exact
// character of the hills does not matter as long as it is the same every run.
func fbm(x, y float64) float64 {
	sum, amp, norm := 0.0, 1.0, 0.0
	for range 4 {
		sum += amp * valueNoise(x, y)
		norm += amp
		amp *= 0.5
		x, y = x*2.03, y*2.03
	}
	return sum / norm
}

func valueNoise(x, y float64) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	xf, yf := x-xi, y-yi
	u := xf * xf * (3 - 2*xf)
	v := yf * yf * (3 - 2*yf)

	a := hash2(int(xi), int(yi))
	b := hash2(int(xi)+1, int(yi))
	c := hash2(int(xi), int(yi)+1)
	d := hash2(int(xi)+1, int(yi)+1)

	return (a*(1-u)+b*u)*(1-v) + (c*(1-u)+d*u)*v
}

// hash2 maps a lattice point to [-1, 1]. Fixed constants, no seed: the map is
// content, and content that changed between two `make seed` runs would put the
// client's terrain out of step with a teammate's.
func hash2(x, y int) float64 {
	h := uint32(x)*374761393 + uint32(y)*668265263
	h = (h ^ (h >> 13)) * 1274126177
	h ^= h >> 16
	return float64(h)/float64(math.MaxUint32)*2 - 1
}

// writeHeightmap generates the field and writes it, creating the client asset
// directory if it is not there yet.
func writeHeightmap(path string) (float32, float32, error) {
	heights := make([]float32, Width*Height)
	minH, maxH := float32(math.Inf(1)), float32(math.Inf(-1))
	for ty := range Height {
		for tx := range Width {
			h := heightAt(tx, ty)
			heights[ty*Width+tx] = h
			minH = min(minH, h)
			maxH = max(maxH, h)
		}
	}

	buf := make([]byte, HeightHeaderSize, HeightHeaderSize+4*len(heights))
	copy(buf[0:8], HeightFileMagic[:])
	binary.LittleEndian.PutUint16(buf[8:10], HeightFileVersion)
	binary.LittleEndian.PutUint16(buf[10:12], uint16(MapID))
	binary.LittleEndian.PutUint16(buf[12:14], uint16(Width))
	binary.LittleEndian.PutUint16(buf[14:16], uint16(Height))
	binary.LittleEndian.PutUint32(buf[16:20], math.Float32bits(Tile))
	binary.LittleEndian.PutUint32(buf[20:24], math.Float32bits(minH))
	binary.LittleEndian.PutUint32(buf[24:28], math.Float32bits(maxH))
	binary.LittleEndian.PutUint32(buf[28:32], math.Float32bits(WaterLevel))

	for _, h := range heights {
		buf = binary.LittleEndian.AppendUint32(buf, math.Float32bits(h))
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, 0, err
	}
	return minH, maxH, os.WriteFile(path, buf, 0o644)
}
