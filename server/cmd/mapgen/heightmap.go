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
	// and above, so the only water on a map is where a band was carved -- a
	// stray dip in the noise cannot become a puddle in the middle of a field.
	WaterLevel = -0.75

	// HillAmplitude is how far the rolling noise rises. Deliberately gentle:
	// the server has no idea about height, so anything steep enough to look
	// like it should block movement would be lying.
	HillAmplitude = 3.0

	// BorderRise turns the map edge into a cliff wall, so the end of the world
	// is a place rather than an invisible refusal.
	BorderRise = 14.0

	// How far past each landmark the height blends back to the surrounding
	// terrain. Without a skirt every landmark is a cylinder.
	FlatSkirt = 10.0
	RockSkirt = 7.0
)

// heightAt is the terrain function. Deterministic, and a pure function of the
// map and the tile: regenerating twice gives the same world, and the client's
// CPU sampler and its vertex shader read the same bytes rather than each
// computing their own answer.
func heightAt(d *mapDef, tx, ty int) float32 {
	x, y := float64(tx), float64(ty)

	// Rolling ground, clamped at zero so the noise cannot dig below the water
	// plane and flood a field the server thinks is dry land.
	h := HillAmplitude * fbm(x*0.012+float64(d.ID)*97.0, y*0.012+float64(d.ID)*53.0)
	if h < 0 {
		h = 0
	}

	// The town: flat, with a skirt so it is a clearing rather than a plateau.
	h *= smoothstep(dist(x, y, d.SpawnX, d.SpawnY), d.SafezoneRadius, d.SafezoneRadius+FlatSkirt)

	// Rock clusters: a mound over each blocked circle.
	for _, r := range d.Rocks {
		if dd := dist(x, y, r.X, r.Y); dd < r.R+RockSkirt {
			h += r.Rise * (1 - smoothstep(dd, r.R*0.4, r.R+RockSkirt))
		}
	}

	// Water bands: carved below the water plane, banks blended over a few
	// tiles. The crossing gap is *not* carved -- a ford is ground you walk on,
	// and carving it would drop the crossing into the water.
	for _, w := range d.Waters {
		across, along := x, y
		if !w.Vertical {
			across, along = y, x
		}
		if along >= float64(w.GapMin) && along <= float64(w.GapMax) {
			continue
		}
		mid := float64(w.Min+w.Max) / 2
		half := float64(w.Max-w.Min)/2 + w.BankBlendPad
		if dd := math.Abs(across - mid); dd < half {
			bed := w.BedDepth * (1 - smoothstep(dd, 0, half))
			h = h*smoothstep(dd, 0, half) + bed
		}
	}

	// The border cliff.
	edge := math.Min(math.Min(x, y), math.Min(float64(d.Width-1)-x, float64(d.Height-1)-y))
	if edge < float64(d.BorderThickness)+6 {
		h += BorderRise * (1 - smoothstep(edge, float64(d.BorderThickness), float64(d.BorderThickness)+6))
	}

	return float32(h)
}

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
func writeHeightmap(d *mapDef, path string) (float32, float32, error) {
	heights := make([]float32, d.Width*d.Height)
	minH, maxH := float32(math.Inf(1)), float32(math.Inf(-1))
	for ty := range d.Height {
		for tx := range d.Width {
			h := heightAt(d, tx, ty)
			heights[ty*d.Width+tx] = h
			minH = min(minH, h)
			maxH = max(maxH, h)
		}
	}

	buf := make([]byte, HeightHeaderSize, HeightHeaderSize+4*len(heights))
	copy(buf[0:8], HeightFileMagic[:])
	binary.LittleEndian.PutUint16(buf[8:10], HeightFileVersion)
	binary.LittleEndian.PutUint16(buf[10:12], uint16(d.ID))
	binary.LittleEndian.PutUint16(buf[12:14], uint16(d.Width))
	binary.LittleEndian.PutUint16(buf[14:16], uint16(d.Height))
	binary.LittleEndian.PutUint32(buf[16:20], math.Float32bits(d.Tile))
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
