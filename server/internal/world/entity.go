package world

import (
	"fmt"
	"time"

	"mmo/server/internal/net"
)

// EntityKind discriminates the three things that occupy space in a zone.
// It travels on the wire in Spawn.Kind for players and mobs; ground items get
// their own packet.
type EntityKind uint8

const (
	KindPlayer EntityKind = 1
	KindMob    EntityKind = 2
	KindGround EntityKind = 3
)

// EntityID packs a slab index with a generation counter. Recycling a slot bumps
// its generation, so an ID captured before a disconnect can never be used to
// address the different entity that later occupies the same slot -- a class of
// bug that is otherwise very hard to reproduce.
type EntityID uint32

const (
	entityIndexBits = 20
	entityIndexMask = (1 << entityIndexBits) - 1

	// Generations occupy the remaining 12 bits, so they wrap every 4096
	// recycles of a slot. Aliasing therefore needs a reference held across
	// 4096 reuses of one specific slot, which no code path does.
	entityGenMask = (1 << (32 - entityIndexBits)) - 1

	// MaxEntities is the largest slab capacity the ID layout can address.
	MaxEntities = entityIndexMask
)

// makeEntityID masks both halves. Without the generation mask, a slot recycled
// more than 4096 times would overflow into the index bits and produce an ID
// that resolves to a *different* slot.
func makeEntityID(index int, gen uint16) EntityID {
	return EntityID(uint32(index)&entityIndexMask | (uint32(gen)&entityGenMask)<<entityIndexBits)
}

func (id EntityID) Index() int   { return int(uint32(id) & entityIndexMask) }
func (id EntityID) Gen() uint16  { return uint16(uint32(id) >> entityIndexBits) }
func (id EntityID) IsZero() bool { return id == 0 }

// MobState is the MVP mob brain: a fixed state machine, no scripting.
type MobState uint8

const (
	MobIdle MobState = iota
	MobChasing
	MobReturning
	MobDead
)

// Entity is one occupant of a zone. Fields for the three kinds share the struct
// so the slab stays a single contiguous allocation; a kind only ever touches
// its own fields.
type Entity struct {
	ID    EntityID
	Kind  EntityKind
	InUse bool

	Vnum         int
	Name         string
	X, Y         float32
	Yaw          float32
	HP           int
	MaxHP        int
	hpRegenAccum float32
	cellIdx      int // current AoI cell, or -1 when not in the grid

	// Weapon selects the attack animation the client plays for this entity.
	// Players derive it from inventory (auto-equip); mobs from their proto.
	Weapon WeaponType

	// --- player ---
	conn        *net.Conn
	connID      uint64
	charID      int64
	accountID   int64
	level       int
	lastMoveSeq uint32

	// --- player progression (see stats.go) ---
	st, ht, dx, iq int
	statusPoints   int
	exp            int64
	sp, maxSP      int
	// stats is the derived set; recomputeStats is its only writer.
	stats Stats
	// weaponVnum is the item behind Weapon, 0 when unarmed. Two weapons of one
	// type differ in damage, so auto-equip compares on this, not on Weapon.
	weaponVnum int
	// progressVersion guards the critical progress write; see
	// db.SaveCharacterProgress. It only ever goes up.
	progressVersion int64
	// progressDirty marks a progress write the queue refused. The next
	// checkpoint retries the full snapshot instead of the lossy write.
	progressDirty bool
	moveBudget    float32 // world units of movement banked, refilled per tick
	movesInTick   int
	// pendingPickups guards against a client spamming PICKUP on one drop while
	// the transaction for it is still in flight.
	pendingPickups map[int64]bool
	// inventory is the in-memory mirror used only to decide auto-equip. The
	// authoritative rows are in Postgres.
	inventory      []InventoryEntry
	lastSaveAt     time.Time
	invisibleUntil time.Time

	// --- mob ---
	spawnSlot    int
	homeX, homeY float32
	target       EntityID
	state        MobState
	// moving mirrors the Moving flag last broadcast for this mob, so the tick
	// can send exactly one stop packet when it comes to rest rather than one
	// every tick it stands still.
	moving       bool
	lastAttackAt time.Time
	respawnAt    time.Time

	// --- ground item ---
	groundID   int64
	instanceID int64
	count      int
	// claimed marks a drop whose pickup transaction is in flight, so a second
	// player is refused locally instead of racing to the database.
	claimed bool
	// expiresAt is when this drop despawns. The zero value means never, which is
	// what a row written before drops had a lifetime looks like.
	expiresAt time.Time
}

// progressState is the live progression an evicted entity hands to the entity
// that replaces it on a reconnect. See Zone.onEnter for why the row is not
// re-read instead.
type progressState struct {
	x, y                                float32
	level, st, ht, dx, iq, statusPoints int
	exp                                 int64
	hp, sp                              int
	version                             int64
}

func (e *Entity) progress() progressState {
	return progressState{
		x: e.X, y: e.Y, level: e.level, st: e.st, ht: e.ht, dx: e.dx, iq: e.iq,
		statusPoints: e.statusPoints, exp: e.exp, hp: e.HP, sp: e.sp,
		version: e.progressVersion,
	}
}

// invisible reports whether a restart-here grace period is still running. The
// zero time means no grace period at all, which is every entity almost all of
// the time, so the check is written to fail on that first.
func (e *Entity) invisible(now time.Time) bool {
	return !e.invisibleUntil.IsZero() && now.Before(e.invisibleUntil)
}

// Slab is a preallocated entity pool with a free list. Allocation in the tick
// path would otherwise be the server's main source of GC pressure.
type Slab struct {
	entities []Entity
	gens     []uint16
	free     []int
	live     int
}

// NewSlab panics on a capacity the ID layout cannot address, rather than
// silently handing out indices that wrap into the generation bits.
func NewSlab(capacity int) *Slab {
	if capacity < 2 {
		panic("world: slab capacity must be at least 2 (index 0 is reserved)")
	}
	if capacity > MaxEntities {
		panic(fmt.Sprintf("world: slab capacity %d exceeds the addressable maximum %d",
			capacity, MaxEntities))
	}
	s := &Slab{
		entities: make([]Entity, capacity),
		gens:     make([]uint16, capacity),
		free:     make([]int, 0, capacity),
	}
	// Index 0 is deliberately never handed out. EntityID zero is the "no
	// entity" sentinel -- used for an absent mob target and for "exclude
	// nobody" when broadcasting -- and slot 0 at generation 0 would otherwise
	// produce exactly that value for a real entity.
	//
	// Hand out low indices first so the live set stays dense.
	for i := capacity - 1; i >= 1; i-- {
		s.free = append(s.free, i)
	}
	return s
}

// Alloc claims a slot. It returns nil when the slab is exhausted; callers must
// treat that as "zone full" rather than growing, so memory stays bounded.
func (s *Slab) Alloc() *Entity {
	if len(s.free) == 0 {
		return nil
	}
	idx := s.free[len(s.free)-1]
	s.free = s.free[:len(s.free)-1]

	e := &s.entities[idx]
	*e = Entity{
		ID:      makeEntityID(idx, s.gens[idx]),
		InUse:   true,
		cellIdx: -1,
	}
	s.live++
	return e
}

func (s *Slab) Free(id EntityID) {
	e := s.Get(id)
	if e == nil {
		return
	}
	idx := id.Index()
	// Bump the generation so every outstanding reference to this slot stops
	// resolving. Wrapping is handled by the mask in makeEntityID.
	s.gens[idx] = (s.gens[idx] + 1) & entityGenMask
	*e = Entity{}
	s.free = append(s.free, idx)
	s.live--
}

// Get resolves an ID, returning nil if the slot has been recycled or freed.
func (s *Slab) Get(id EntityID) *Entity {
	idx := id.Index()
	if idx < 0 || idx >= len(s.entities) {
		return nil
	}
	if s.gens[idx]&entityGenMask != id.Gen() {
		return nil
	}
	e := &s.entities[idx]
	if !e.InUse {
		return nil
	}
	return e
}

func (s *Slab) Live() int { return s.live }

// Each iterates every live entity. The callback must not allocate or free slab
// entries; collect IDs and act after the loop instead.
func (s *Slab) Each(fn func(e *Entity)) {
	for i := range s.entities {
		if s.entities[i].InUse {
			fn(&s.entities[i])
		}
	}
}
