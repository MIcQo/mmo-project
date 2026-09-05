package world

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"slices"
)

// Attribute bits, one byte per tile. The server keeps its own copy of terrain
// attributes so collision never depends on anything the client sends.
const (
	AttrBlocked  byte = 1 << 0
	AttrWater    byte = 1 << 1
	AttrSafezone byte = 1 << 2
)

// MapFileMagic identifies a .grid file. Version is bumped whenever the header
// layout changes so a stale generated map fails loudly instead of subtly.
var MapFileMagic = [8]byte{'M', 'M', 'O', 'M', 'A', 'P', 0, 0}

const MapFileVersion uint16 = 1

// MapHeaderSize is magic(8) + version(2) + mapID(2) + w(2) + h(2) + tileSize(4)
// + spawnX(4) + spawnY(4).
const MapHeaderSize = 28

// CollisionMap is a uniform attribute grid. Lookup is a bounds check plus one
// byte index, which is what makes per-tick movement validation free.
type CollisionMap struct {
	MapID    int
	Width    int
	Height   int
	TileSize float32
	SpawnX   float32
	SpawnY   float32

	attrs []byte
}

func NewCollisionMap(mapID, w, h int, tileSize, spawnX, spawnY float32) *CollisionMap {
	return &CollisionMap{
		MapID: mapID, Width: w, Height: h, TileSize: tileSize,
		SpawnX: spawnX, SpawnY: spawnY,
		attrs: make([]byte, w*h),
	}
}

func (m *CollisionMap) index(tx, ty int) int { return ty*m.Width + tx }

func (m *CollisionMap) SetAttr(tx, ty int, bits byte) {
	if tx < 0 || ty < 0 || tx >= m.Width || ty >= m.Height {
		return
	}
	m.attrs[m.index(tx, ty)] |= bits
}

// AttrAt returns the attribute byte for a tile, treating out-of-bounds as
// blocked so the edge of the world needs no special case at the call site.
func (m *CollisionMap) AttrAt(tx, ty int) byte {
	if tx < 0 || ty < 0 || tx >= m.Width || ty >= m.Height {
		return AttrBlocked
	}
	return m.attrs[m.index(tx, ty)]
}

// TileOf converts world coordinates to tile coordinates.
func (m *CollisionMap) TileOf(x, y float32) (int, int) {
	return int(math.Floor(float64(x / m.TileSize))), int(math.Floor(float64(y / m.TileSize)))
}

// Walkable reports whether a world position may be occupied.
func (m *CollisionMap) Walkable(x, y float32) bool {
	tx, ty := m.TileOf(x, y)
	return m.AttrAt(tx, ty)&AttrBlocked == 0
}

func (m *CollisionMap) IsSafezone(x, y float32) bool {
	tx, ty := m.TileOf(x, y)
	return m.AttrAt(tx, ty)&AttrSafezone != 0
}

// Attrs returns a copy of the attribute bytes, row-major, one per tile.
//
// A copy rather than the live slice. The only caller packs these bytes for the
// client once at zone construction, and handing out the map's own storage would
// make every such caller a way to edit the live collision map by accident.
//
// It does not make the grid immutable: SetAttr still exists, and a call to it
// after a zone has packed its chunks leaves connected clients pathing against a
// grid the server has stopped using, with no error anywhere and a symptom --
// walking into an invisible wall -- that reads as a server bug. Nothing outside
// cmd/mapgen writes to a map today. If something ever needs to, it has to
// rebuild Zone.mapFrames and re-send them in the same change.
func (m *CollisionMap) Attrs() []byte { return slices.Clone(m.attrs) }

// WorldWidth and WorldHeight give the extent in world units.
func (m *CollisionMap) WorldWidth() float32  { return float32(m.Width) * m.TileSize }
func (m *CollisionMap) WorldHeight() float32 { return float32(m.Height) * m.TileSize }

func (m *CollisionMap) Save(path string) error {
	buf := make([]byte, MapHeaderSize, MapHeaderSize+len(m.attrs))
	copy(buf[0:8], MapFileMagic[:])
	binary.LittleEndian.PutUint16(buf[8:10], MapFileVersion)
	binary.LittleEndian.PutUint16(buf[10:12], uint16(m.MapID))
	binary.LittleEndian.PutUint16(buf[12:14], uint16(m.Width))
	binary.LittleEndian.PutUint16(buf[14:16], uint16(m.Height))
	binary.LittleEndian.PutUint32(buf[16:20], math.Float32bits(m.TileSize))
	binary.LittleEndian.PutUint32(buf[20:24], math.Float32bits(m.SpawnX))
	binary.LittleEndian.PutUint32(buf[24:28], math.Float32bits(m.SpawnY))
	buf = append(buf, m.attrs...)
	return os.WriteFile(path, buf, 0o644)
}

func LoadCollisionMap(path string) (*CollisionMap, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read map: %w", err)
	}
	if len(raw) < MapHeaderSize {
		return nil, fmt.Errorf("map %s is truncated (%d bytes)", path, len(raw))
	}
	if [8]byte(raw[0:8]) != MapFileMagic {
		return nil, fmt.Errorf("map %s: bad magic", path)
	}
	if v := binary.LittleEndian.Uint16(raw[8:10]); v != MapFileVersion {
		return nil, fmt.Errorf("map %s: version %d, this build expects %d (regenerate with `make seed`)",
			path, v, MapFileVersion)
	}

	m := &CollisionMap{
		MapID:    int(binary.LittleEndian.Uint16(raw[10:12])),
		Width:    int(binary.LittleEndian.Uint16(raw[12:14])),
		Height:   int(binary.LittleEndian.Uint16(raw[14:16])),
		TileSize: math.Float32frombits(binary.LittleEndian.Uint32(raw[16:20])),
		SpawnX:   math.Float32frombits(binary.LittleEndian.Uint32(raw[20:24])),
		SpawnY:   math.Float32frombits(binary.LittleEndian.Uint32(raw[24:28])),
	}
	want := m.Width * m.Height
	if got := len(raw) - MapHeaderSize; got != want {
		return nil, fmt.Errorf("map %s: %d attribute bytes for a %dx%d grid, want %d",
			path, got, m.Width, m.Height, want)
	}
	m.attrs = raw[MapHeaderSize:]
	return m, nil
}
