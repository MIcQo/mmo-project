package world

import (
	"fmt"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/net"
	"mmo/server/internal/protocol"
)

// EntityKind discriminates the four things that occupy space in a zone.
// It travels on the wire in Spawn.Kind for players, mobs and metin stones;
// ground items get their own packet.
//
// The same enumeration is declared in schema/packets.yaml, which generates
// protocol.EntityKind*. These constants are its mirror, and
// TestMirroredConstantsAgree pins the pair.
type EntityKind uint8

const (
	KindPlayer EntityKind = 1
	KindMob    EntityKind = 2
	KindGround EntityKind = 3

	// KindMetin is a metin stone: stationary, destructible, and the source of
	// its own waves of attackers. It is a kind rather than a mob rank because
	// the client picks what to draw from Spawn.kind, and because a stone has to
	// stay out of tickRegen and the mob brain -- a rank check at every one of
	// those sites is how that gets forgotten.
	KindMetin EntityKind = 4

	// KindNPC is a stationary non-combat entity (shopkeeper, blacksmith, storage).
	KindNPC EntityKind = 5
)

// noSpawnSlot marks an entity that no spawn slot owns, which today means a metin
// stone's wave summon. Slab.Alloc hands it out by default, so a slot is only
// ever claimed by something spawnFromSlot placed.
const noSpawnSlot = -1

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

	// StorageSlots is the 45-slot capacity of the account safebox.
	StorageSlots = 45
)

// gamedata bounds an item's width at load time so that an unplaceable item is
// a boot failure rather than a drop that silently never lands. It cannot import
// db for the real column count, so it carries its own copy; this package
// imports both, and this array index is 0 only while they agree. If they ever
// diverge, world stops compiling rather than shipping a bound that is a guess.
var _ = [1]struct{}{}[db.InventoryCols-gamedata.MaxItemWidth]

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
	pearlsAwarded  int

	// warping is set the moment a departure is queued and is never cleared: the
	// entity is freed at the end of the tick. It exists so a player standing on
	// a pad, sending ten movement packets a second, queues exactly one warp.
	warping bool
	// warpRefusedFor remembers which pad already told this player they are too
	// low, so the refusal is sent once instead of ten times a second.
	warpRefusedFor string
	// warpSaved is set once the departure has written its snapshot against the
	// destination map. removeEntity keys its "skip the logout save" on *this*,
	// not on warping: a disconnect between queueing a warp and draining it must
	// still save, at the origin, because the crossing never happened.
	warpSaved bool
	exp       int64
	sp, maxSP int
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
	gold           int64
	equipment      [10]*InventoryEntry
	inventory      []InventoryEntry
	storage        []InventoryEntry
	// Four inventory pages plus one for the safebox, which is the same 9x5
	// shape. Giving storage a page rather than its own array is what lets
	// CanFitItem, MarkGrid and ClearGrid be the single implementation of the
	// rectangle for both windows -- a second copy is how the safebox would
	// drift back into accepting placements the bag refuses.
	gridOcc        [5][9][5]int64
	lastSaveAt     time.Time
	invisibleUntil time.Time

	// --- skills (Phase 5) ---
	job          int
	skillPoints  int
	skills       map[int]*SkillEntry
	cooldowns    map[int]time.Time
	activeBuffs  map[string]ActiveBuff
	spRegenAccum float32

	// --- social (Phase 7) ---
	partyID       uint64
	partyLeaderID int64
	guildID       int64
	guildName     string
	isPrivateShop bool
	shopTitle     string
	shopItems     []protocol.PrivateShopItem

	// --- PvP & empires (Phase 8) ---
	empire            int
	alignment         int
	pkMode            int
	pvpFlagUntil      time.Time
	duelPartnerID     EntityID
	duelExpireAt      time.Time
	lastAlignmentTick time.Time

	// --- quests & horses (Phase 9) ---
	horseLevel int
	isMounted  bool
	quests     map[int]*QuestProgress

	// --- operations (Phase 10) ---
	isGM bool

	// --- stamina & combat depth (Phase 17) ---
	stamina    int
	maxStamina int

	// --- community (Phase 18) ---
	friends map[string]bool
	blocks  map[string]bool

	// --- mob ---
	spawnSlot    int
	homeX, homeY float32
	target       EntityID
	state        MobState
	mobType      string
	// moving mirrors the Moving flag last broadcast for this mob, so the tick
	// can send exactly one stop packet when it comes to rest rather than one
	// every tick it stands still.
	moving       bool
	lastAttackAt time.Time
	respawnAt    time.Time

	// --- metin stone ---
	// nextWave is the index of the next unfired rung of the stone's schedule.
	// A stone never regenerates and the schedule is validated in descending
	// order, so this only ever advances -- and one large hit can advance it
	// several rungs at once.
	nextWave int
	// summons are the wave mobs this stone has put on the field and has not yet
	// outlived. Breaking the stone takes them with it, which is what bounds the
	// live summon population at the sum of the schedule's counts. Stale IDs cost
	// nothing: a recycled slot bumps its generation, so Slab.Get returns nil.
	summons []EntityID

	// --- ground item ---
	groundID   int64
	instanceID int64
	count      int
	isGold     bool
	// claimed marks a drop whose pickup transaction is in flight, so a second
	// player is refused locally instead of racing to the database.
	claimed bool
	// expiresAt is when this drop despawns. The zero value means never, which is
	// what a row written before drops had a lifetime looks like.
	expiresAt time.Time

	// --- npc ---
	npcID   int
	npcType int
}

// SkillEntry tracks a character's mastery and level for a single skill.
type SkillEntry struct {
	Vnum       int
	Level      int
	Mastery    int
	BooksRead  int
	LastReadAt *time.Time
}

// ActiveBuff tracks a temporary attribute or effect bonus applied by a skill.
type ActiveBuff struct {
	SkillVnum int
	Stat      string
	Value     int
	ExpiresAt time.Time
}

// QuestProgress tracks a character's state and objective progress for a quest.
type QuestProgress struct {
	QuestID  int
	State    int // 0: none, 1: active, 2: completed
	Progress int
}

type HorseTier int

const (
	HorseTierNone      HorseTier = iota
	HorseTierBeginner            // Levels 1-10: Beginner Horse
	HorseTierCombat              // Levels 11-20: War Horse
	HorseTierMilitary            // Levels 21-30: Military Horse
	HorseTierMightyWar           // Levels 31-40: Mighty War Horse
)

func GetHorseTier(level int) HorseTier {
	switch {
	case level <= 0:
		return HorseTierNone
	case level <= 10:
		return HorseTierBeginner
	case level <= 20:
		return HorseTierCombat
	case level <= 30:
		return HorseTierMilitary
	default:
		return HorseTierMightyWar
	}
}

func HorseTierName(level int) string {
	switch GetHorseTier(level) {
	case HorseTierBeginner:
		return "Beginner Horse"
	case HorseTierCombat:
		return "War Horse"
	case HorseTierMilitary:
		return "Military Horse"
	case HorseTierMightyWar:
		return "Mighty War Horse"
	default:
		return "None"
	}
}

// effectiveAttackCooldown scales base attack cooldown by AttackSpeed rating.
func (e *Entity) effectiveAttackCooldown() time.Duration {
	speed := e.stats.AttackSpeed
	if speed <= 0 {
		speed = 100
	}
	return time.Duration(int64(PlayerAttackCooldown) * 100 / int64(speed))
}

// gatherBonuses aggregates bonus stats from equipment protos, socketed spirit stones, and affixes.
func (e *Entity) gatherBonuses(set *gamedata.Set) map[uint8]int {
	bonuses := make(map[uint8]int)
	if set == nil {
		return bonuses
	}
	for _, eq := range e.equipment {
		if eq == nil {
			continue
		}
		proto := set.Items[eq.Vnum]
		if proto != nil {
			for _, b := range proto.Bonuses {
				bonuses[b.Type] += b.Value
			}
		}
		for _, sockVnum := range eq.Sockets {
			if sockVnum > 0 {
				stoneProto := set.Items[sockVnum]
				if stoneProto != nil {
					for _, b := range stoneProto.Bonuses {
						bonuses[b.Type] += b.Value
					}
				}
			}
		}
		for _, attr := range eq.Attrs {
			if attr.Type > 0 && attr.Value != 0 {
				bonuses[attr.Type] += int(attr.Value)
			}
		}
	}
	return bonuses
}

// effectiveMoveSpeed returns the movement speed considering stats, stamina, and mount bonuses.
func (e *Entity) effectiveMoveSpeed() float32 {
	var base float32 = PlayerMoveSpeed
	if e.stats.MovingSpeed > 0 {
		base = PlayerMoveSpeed * (float32(e.stats.MovingSpeed) / 100.0)
	}
	if e.stamina <= 0 && e.maxStamina > 0 {
		base *= 0.6 // walking speed when stamina is exhausted
	}
	if !e.isMounted || e.horseLevel <= 0 {
		return base
	}
	switch GetHorseTier(e.horseLevel) {
	case HorseTierBeginner:
		return base * 1.35
	case HorseTierCombat:
		return base * 1.50
	case HorseTierMilitary:
		return base * 1.60
	case HorseTierMightyWar:
		return base * 1.70
	default:
		return base
	}
}

func (e *Entity) skillInfos() []protocol.SkillInfo {
	if len(e.skills) == 0 {
		return nil
	}
	out := make([]protocol.SkillInfo, 0, len(e.skills))
	for _, sk := range e.skills {
		out = append(out, protocol.SkillInfo{
			Vnum:    uint32(sk.Vnum),
			Level:   uint8(sk.Level),
			Mastery: uint8(sk.Mastery),
		})
	}
	return out
}

// progressState is the live progression an evicted entity hands to the entity
// that replaces it on a reconnect. See Zone.onEnter for why the row is not
// re-read instead.
type progressState struct {
	x, y                                float32
	level, st, ht, dx, iq, statusPoints int
	pearlsAwarded                       int
	exp                                 int64
	hp, sp                              int
	version                             int64
	job                                 int
	skillPoints                         int
	skills                              map[int]*SkillEntry
}

func (e *Entity) progress() progressState {
	skCopy := make(map[int]*SkillEntry, len(e.skills))
	for k, v := range e.skills {
		entry := *v
		skCopy[k] = &entry
	}
	return progressState{
		x: e.X, y: e.Y, level: e.level, st: e.st, ht: e.ht, dx: e.dx, iq: e.iq,
		statusPoints: e.statusPoints, pearlsAwarded: e.pearlsAwarded, exp: e.exp, hp: e.HP, sp: e.sp,
		version: e.progressVersion, job: e.job, skillPoints: e.skillPoints,
		skills: skCopy,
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
	// cellIdx and spawnSlot both need an explicit "none": their zero values are
	// valid indices. A zeroed spawnSlot would let an entity that never came from
	// a spawn slot claim z.spawns[0] on death and schedule a respawn for a mob it
	// has nothing to do with. The default lives here rather than in each caller
	// because this is the version of it nobody can forget.
	*e = Entity{
		ID:        makeEntityID(idx, s.gens[idx]),
		InUse:     true,
		cellIdx:   -1,
		spawnSlot: noSpawnSlot,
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

// SlotToPageRowCol decomposes a linear inventory slot index (0..179)
// into page (0..3), row (0..8), and column (0..4).
func SlotToPageRowCol(slot int) (page, row, col int) {
	page = slot / db.SlotsPerPage
	rem := slot % db.SlotsPerPage
	row = rem / db.InventoryCols
	col = rem % db.InventoryCols
	return
}

// PageRowColToSlot composes page, row, and column into a linear slot index.
func PageRowColToSlot(page, row, col int) int {
	return page*db.SlotsPerPage + row*db.InventoryCols + col
}

// storagePage is the gridOcc page the safebox occupies, immediately after the
// four inventory pages.
const storagePage = db.InventoryPages

// gridPageFor maps a wire window and slot to a page in gridOcc and the slot's
// offset within it, or reports false for a window that has no grid. Equipment
// is a paper doll with named slots and no geometry, so it has none.
func gridPageFor(window, slot int) (page, local int, ok bool) {
	switch window {
	case db.WindowInventory:
		if slot < 0 || slot >= db.TotalInventorySlots {
			return 0, 0, false
		}
		return slot / db.SlotsPerPage, slot % db.SlotsPerPage, true
	case db.WindowStorage:
		if slot < 0 || slot >= StorageSlots {
			return 0, 0, false
		}
		return storagePage, slot, true
	}
	return 0, 0, false
}

// CanFitItem returns true if an item of the given width and height can be placed
// starting at slot in the inventory.
func (e *Entity) CanFitItem(slot int, width int, height int, ignoreInstID int64) bool {
	return e.CanFitItemIn(db.WindowInventory, slot, width, height, ignoreInstID)
}

// CanFitItemIn is CanFitItem against a named window. The safebox is graded by
// the same rectangle as the bag: without this a 2x3 item sits at storage slot
// 44 and hangs off the page, a placement the identical item is refused three
// slots away in the inventory.
func (e *Entity) CanFitItemIn(window int, slot int, width int, height int, ignoreInstID int64) bool {
	page, local, ok := gridPageFor(window, slot)
	if !ok {
		return false
	}
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	row, col := local/db.InventoryCols, local%db.InventoryCols
	if col+width > db.InventoryCols {
		return false // Hangs off the right edge of the page
	}
	if row+height > db.InventoryRows {
		return false // Hangs off the bottom of the page
	}
	for r := row; r < row+height; r++ {
		for c := col; c < col+width; c++ {
			occ := e.gridOcc[page][r][c]
			if occ != 0 && occ != ignoreInstID {
				return false
			}
		}
	}
	return true
}

// FindFreeSlot finds the first linear slot index in the inventory that can fit
// an item of given width and height.
func (e *Entity) FindFreeSlot(width int, height int) (int, bool) {
	return e.FindFreeSlotIn(db.WindowInventory, width, height)
}

// FindFreeSlotIn is FindFreeSlot against a named window.
func (e *Entity) FindFreeSlotIn(window int, width int, height int) (int, bool) {
	limit := db.TotalInventorySlots
	if window == db.WindowStorage {
		limit = StorageSlots
	}
	for slot := 0; slot < limit; slot++ {
		if e.CanFitItemIn(window, slot, width, height, 0) {
			return slot, true
		}
	}
	return -1, false
}

// MarkGrid fills gridOcc for an inventory item with the given instance ID
// across its 2D bounding box.
func (e *Entity) MarkGrid(slot int, width int, height int, instID int64) {
	e.MarkGridIn(db.WindowInventory, slot, width, height, instID)
}

// MarkGridIn is MarkGrid against a named window.
func (e *Entity) MarkGridIn(window int, slot int, width int, height int, instID int64) {
	e.paintGrid(window, slot, width, height, instID)
}

// ClearGrid frees the 2D grid cells occupied by an inventory item at slot.
func (e *Entity) ClearGrid(slot int, width int, height int) {
	e.ClearGridIn(db.WindowInventory, slot, width, height)
}

// ClearGridIn is ClearGrid against a named window.
func (e *Entity) ClearGridIn(window int, slot int, width int, height int) {
	e.paintGrid(window, slot, width, height, 0)
}

// ResetInventoryGrid zeroes the four inventory pages and leaves the safebox
// page alone. A caller that rebuilds only the bag -- onTradeApply is the one --
// must not take the safebox's occupancy with it: the storage entries survive
// the rebuild, so their cells have to as well, or the next deposit is graded
// against a grid that believes the safebox is empty.
func (e *Entity) ResetInventoryGrid() {
	for page := 0; page < db.InventoryPages; page++ {
		e.gridOcc[page] = [9][5]int64{}
	}
}

// paintGrid writes one value across an item's rectangle. Marking and clearing
// differ only in that value, and writing them as one function is what keeps a
// clear from ever covering a different set of cells than the mark it undoes.
func (e *Entity) paintGrid(window int, slot int, width int, height int, value int64) {
	page, local, ok := gridPageFor(window, slot)
	if !ok {
		return
	}
	if width <= 0 {
		width = 1
	}
	if height <= 0 {
		height = 1
	}
	row, col := local/db.InventoryCols, local%db.InventoryCols
	for r := row; r < row+height && r < db.InventoryRows; r++ {
		for c := col; c < col+width && c < db.InventoryCols; c++ {
			e.gridOcc[page][r][c] = value
		}
	}
}

func (e *Entity) IsGM() bool {
	return e != nil && e.isGM
}

func (e *Entity) SetGM(isGM bool) {
	if e != nil {
		e.isGM = isGM
	}
}

func (e *Entity) MobType() string {
	if e == nil {
		return ""
	}
	return e.mobType
}

func (e *Entity) Storage() []InventoryEntry {
	if e == nil {
		return nil
	}
	return e.storage
}
