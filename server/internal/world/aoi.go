package world

// CellTiles is the width of one area-of-interest cell in tiles. Broadcasts
// reach the 3x3 neighbourhood around an entity's cell, so this constant, not
// the map size, is what decides how many observers a moving player costs.
//
// It also bounds how large a safezone may be: an entity sitting at the edge of
// its cell only sees CellTiles worth of guaranteed radius, so a safezone bigger
// than that would make every mob a player can see unattackable. cmd/mapgen
// enforces that, so shrinking this constant fails the build of the map rather
// than silently producing an unplayable world.
const CellTiles = 8

// GuaranteedVisionRadius is the distance, in tiles, within which an entity is
// certain to be inside a viewer's 3x3 neighbourhood regardless of where in its
// cell each of them stands.
const GuaranteedVisionRadius = CellTiles

// ChatNormalRadius is the distance in tiles within which a player can hear
// local (normal) chat. Per Invariant 3, queries for this radius widen past the
// naive 3x3 neighbourhood so observers near cell boundaries receive messages
// reliably.
const ChatNormalRadius float32 = 16.0

// Grid buckets entities into uniform cells for area-of-interest queries.
type Grid struct {
	cols, rows int
	cellSize   float32
	cells      [][]EntityID
}

func NewGrid(mapWidthTiles, mapHeightTiles int, tileSize float32) *Grid {
	cols := (mapWidthTiles + CellTiles - 1) / CellTiles
	rows := (mapHeightTiles + CellTiles - 1) / CellTiles
	return &Grid{
		cols:     cols,
		rows:     rows,
		cellSize: tileSize * CellTiles,
		cells:    make([][]EntityID, cols*rows),
	}
}

func (g *Grid) Cols() int { return g.cols }
func (g *Grid) Rows() int { return g.rows }

// CellAt returns the cell index containing a world position, clamped to the
// grid so a position on the outer edge still resolves.
func (g *Grid) CellAt(x, y float32) int {
	cx := int(x / g.cellSize)
	cy := int(y / g.cellSize)
	if cx < 0 {
		cx = 0
	}
	if cy < 0 {
		cy = 0
	}
	if cx >= g.cols {
		cx = g.cols - 1
	}
	if cy >= g.rows {
		cy = g.rows - 1
	}
	return cy*g.cols + cx
}

func (g *Grid) Add(cell int, id EntityID) {
	if cell < 0 || cell >= len(g.cells) {
		return
	}
	g.cells[cell] = append(g.cells[cell], id)
}

func (g *Grid) Remove(cell int, id EntityID) {
	if cell < 0 || cell >= len(g.cells) {
		return
	}
	bucket := g.cells[cell]
	for i, v := range bucket {
		if v == id {
			// Order within a cell carries no meaning, so swap-remove is safe
			// and keeps this O(1) amortised.
			bucket[i] = bucket[len(bucket)-1]
			g.cells[cell] = bucket[:len(bucket)-1]
			return
		}
	}
}

// Neighbourhood appends the up-to-9 cell indices around cell to out and returns
// it. Passing a reused slice keeps the broadcast path allocation-free.
func (g *Grid) Neighbourhood(cell int, out []int) []int {
	out = out[:0]
	if cell < 0 || cell >= len(g.cells) {
		return out
	}
	cx := cell % g.cols
	cy := cell / g.cols
	for dy := -1; dy <= 1; dy++ {
		ny := cy + dy
		if ny < 0 || ny >= g.rows {
			continue
		}
		for dx := -1; dx <= 1; dx++ {
			nx := cx + dx
			if nx < 0 || nx >= g.cols {
				continue
			}
			out = append(out, ny*g.cols+nx)
		}
	}
	return out
}

// ForEach visits every entity in the given cells.
func (g *Grid) ForEach(cells []int, fn func(id EntityID)) {
	for _, c := range cells {
		if c < 0 || c >= len(g.cells) {
			continue
		}
		for _, id := range g.cells[c] {
			fn(id)
		}
	}
}

// Contains reports whether cell is one of the listed cells.
func Contains(cells []int, cell int) bool {
	for _, c := range cells {
		if c == cell {
			return true
		}
	}
	return false
}
