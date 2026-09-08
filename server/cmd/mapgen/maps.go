package main

// The map definitions.
//
// Landmarks are named fields rather than magic numbers because the e2e suite
// and the client's smoke test both walk into them by coordinate. Moving one
// means moving the tests with it.
//
// The same struct drives both outputs: the collision grid the server enforces
// and the heightmap the client renders. That is deliberate and it is the whole
// reason terrain reads as an explanation -- a blocked circle becomes a mound, a
// water strip becomes a channel, a safezone becomes a flat clearing -- rather
// than as scenery that happens to sit near a wall.
type mapDef struct {
	ID     int
	Name   string
	Width  int
	Height int
	Tile   float32

	SpawnX float64
	SpawnY float64
	// SafezoneRadius must not exceed world.GuaranteedVisionRadius: combat is
	// refused inside a safezone, so a larger one would make every mob a player
	// can see unattackable. Checked at generation.
	SafezoneRadius float64

	// Blocked circles. Each becomes a raised mound, so what stops a player is
	// something they can see.
	Rocks []circle
	// Blocked-and-water rectangles, carved below the water plane. A gap in the
	// span keeps the far side reachable.
	Waters []waterBand

	BorderThickness int
}

type circle struct {
	X, Y, R float64
	// Rise is how far the mound stands above the surrounding ground.
	Rise float64
}

// waterBand is an axis-aligned strip of water. Vertical spans a range of x and
// runs north-south; otherwise it spans y and runs east-west. GapMin..GapMax is
// a crossing left dry, and an empty gap (GapMin >= GapMax) means no crossing.
type waterBand struct {
	Vertical               bool
	Min, Max               int
	GapMin, GapMax         int
	BedDepth, BankBlendPad float64
}

// map01: the starter field. Spawn town, a rock cluster due east close enough to
// walk into inside the speed budget, and a north-south river with one bridge.
var map01 = mapDef{
	ID: 1, Name: "map01", Width: 512, Height: 512, Tile: 1.0,
	SpawnX: 128, SpawnY: 128, SafezoneRadius: 8,
	Rocks: []circle{{X: 150, Y: 128, R: 8, Rise: 7}},
	Waters: []waterBand{
		{Vertical: true, Min: 200, Max: 208, GapMin: 250, GapMax: 260,
			BedDepth: -2.5, BankBlendPad: 3},
	},
	BorderThickness: 2,
}

// map02: the field beyond the warp, and the reason a second map exists at all.
//
// Harder ground, and shaped so it reads differently the moment you arrive: a
// small safezone in the north-west corner where the warp lands, a mountain
// massif across the middle that has to be walked around, and a lake in the
// south-east. The massif is what makes it feel like somewhere else rather than
// like map01 with different mobs.
var map02 = mapDef{
	ID: 2, Name: "map02", Width: 512, Height: 512, Tile: 1.0,
	SpawnX: 64, SpawnY: 64, SafezoneRadius: 8,
	Rocks: []circle{
		{X: 256, Y: 240, R: 46, Rise: 22},
		{X: 190, Y: 300, R: 22, Rise: 13},
		{X: 330, Y: 170, R: 18, Rise: 11},
	},
	Waters: []waterBand{
		// An east-west lake shore with a ford, so the south stays reachable.
		{Vertical: false, Min: 380, Max: 404, GapMin: 120, GapMax: 132,
			BedDepth: -3.0, BankBlendPad: 5},
	},
	BorderThickness: 2,
}

// map03: Demon Outpost. Instanced dungeon map.
var map03 = mapDef{
	ID: 3, Name: "map03", Width: 256, Height: 256, Tile: 1.0,
	SpawnX: 128, SpawnY: 128, SafezoneRadius: 6,
	Rocks: []circle{
		{X: 96, Y: 96, R: 12, Rise: 10},
		{X: 160, Y: 96, R: 12, Rise: 10},
		{X: 96, Y: 160, R: 12, Rise: 10},
		{X: 160, Y: 160, R: 12, Rise: 10},
	},
	BorderThickness: 4,
}

var allMaps = []mapDef{map01, map02, map03}

func mapByID(id int) *mapDef {
	for i := range allMaps {
		if allMaps[i].ID == id {
			return &allMaps[i]
		}
	}
	return nil
}

// blockedAt reports the attribute bits a tile carries from the definition
// alone. The grid writer and the heightmap generator both go through this, so
// the two cannot disagree about where anything is.
func (d *mapDef) inBorder(tx, ty int) bool {
	return tx < d.BorderThickness || ty < d.BorderThickness ||
		tx >= d.Width-d.BorderThickness || ty >= d.Height-d.BorderThickness
}

func (d *mapDef) inRock(tx, ty int) bool {
	for _, r := range d.Rocks {
		if withinCircle(tx, ty, r.X, r.Y, r.R) {
			return true
		}
	}
	return false
}

// inWater reports whether a tile is inside a water band and outside its
// crossing.
func (d *mapDef) inWater(tx, ty int) bool {
	for _, w := range d.Waters {
		across, along := tx, ty
		if !w.Vertical {
			across, along = ty, tx
		}
		if across >= w.Min && across <= w.Max && (along < w.GapMin || along > w.GapMax) {
			return true
		}
	}
	return false
}

func (d *mapDef) inSafezone(tx, ty int) bool {
	return withinCircle(tx, ty, d.SpawnX, d.SpawnY, d.SafezoneRadius)
}
