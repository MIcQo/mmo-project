package world

import (
	"errors"
	"math/rand/v2"
	"testing"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/persist"
	"mmo/server/internal/protocol"
)

func TestSlabRecyclingInvalidatesOldIDs(t *testing.T) {
	s := NewSlab(4)
	a := s.Alloc()
	if a == nil {
		t.Fatal("Alloc returned nil on an empty slab")
	}
	oldID := a.ID

	s.Free(oldID)
	if s.Get(oldID) != nil {
		t.Fatal("freed entity is still resolvable")
	}

	b := s.Alloc()
	if b.ID == oldID {
		t.Fatal("recycled slot reused the same EntityID; a stale reference would alias it")
	}
	if b.ID.Index() != oldID.Index() {
		t.Fatalf("expected the same slab index to be reused, got %d then %d", oldID.Index(), b.ID.Index())
	}
	if s.Get(oldID) != nil {
		t.Fatal("stale ID resolves to the entity now occupying the slot")
	}
	if s.Get(b.ID) == nil {
		t.Fatal("fresh ID does not resolve")
	}
}

// EntityID zero doubles as the "no entity" sentinel, so no live entity may ever
// carry it.
func TestSlabNeverIssuesTheZeroID(t *testing.T) {
	s := NewSlab(4)
	for i := 0; i < 3; i++ {
		e := s.Alloc()
		if e == nil {
			t.Fatalf("Alloc %d returned nil", i)
		}
		if e.ID == 0 {
			t.Fatal("slab handed out EntityID 0, which aliases the no-entity sentinel")
		}
	}
}

func TestSlabExhaustionReturnsNil(t *testing.T) {
	s := NewSlab(3)
	if s.Alloc() == nil || s.Alloc() == nil {
		t.Fatal("slab refused to fill to capacity")
	}
	if s.Alloc() != nil {
		t.Fatal("slab grew past its capacity instead of reporting full")
	}
	if s.Live() != 2 {
		t.Fatalf("live = %d, want 2", s.Live())
	}
}

// Generations occupy 12 bits and must wrap cleanly. Without masking, the 4097th
// recycle of a slot overflows into the index bits and the ID starts resolving
// to a different slot entirely.
func TestSlabSurvivesGenerationWraparound(t *testing.T) {
	s := NewSlab(2) // index 0 is reserved, so every Alloc reuses index 1
	for i := 0; i < 5000; i++ {
		e := s.Alloc()
		if e == nil {
			t.Fatalf("Alloc failed on iteration %d", i)
		}
		if e.ID == 0 {
			t.Fatalf("iteration %d produced the zero EntityID", i)
		}
		if e.ID.Index() != 1 {
			t.Fatalf("iteration %d: index drifted to %d, want 1 -- generation overflowed into the index bits",
				i, e.ID.Index())
		}
		if s.Get(e.ID) == nil {
			t.Fatalf("iteration %d: freshly allocated ID does not resolve", i)
		}
		s.Free(e.ID)
	}
}

func TestSlabRejectsUnaddressableCapacity(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewSlab accepted a capacity larger than the ID layout can address")
		}
	}()
	NewSlab(MaxEntities + 1)
}

func TestGridNeighbourhoodClampsAtEdges(t *testing.T) {
	g := NewGrid(64, 64, 1.0) // 8x8 cells
	corner := g.CellAt(0, 0)
	if got := len(g.Neighbourhood(corner, nil)); got != 4 {
		t.Fatalf("corner neighbourhood has %d cells, want 4", got)
	}
	middle := g.CellAt(32, 32)
	if got := len(g.Neighbourhood(middle, nil)); got != 9 {
		t.Fatalf("interior neighbourhood has %d cells, want 9", got)
	}
}

func TestGridAddRemoveAndVisit(t *testing.T) {
	g := NewGrid(64, 64, 1.0)
	cell := g.CellAt(10, 10)
	ids := []EntityID{makeEntityID(1, 0), makeEntityID(2, 0), makeEntityID(3, 0)}
	for _, id := range ids {
		g.Add(cell, id)
	}
	g.Remove(cell, ids[1])

	var seen []EntityID
	g.ForEach([]int{cell}, func(id EntityID) { seen = append(seen, id) })
	if len(seen) != 2 {
		t.Fatalf("cell holds %d entities after one removal, want 2", len(seen))
	}
	for _, id := range seen {
		if id == ids[1] {
			t.Fatal("removed entity is still in the cell")
		}
	}
}

func TestCollisionMapTreatsOutOfBoundsAsBlocked(t *testing.T) {
	m := NewCollisionMap(1, 16, 16, 1.0, 8, 8)
	if m.Walkable(-1, 8) || m.Walkable(8, 100) {
		t.Fatal("positions outside the map are walkable")
	}
	if !m.Walkable(8, 8) {
		t.Fatal("an unmarked interior tile is not walkable")
	}
	m.SetAttr(8, 8, AttrBlocked)
	if m.Walkable(8.5, 8.5) {
		t.Fatal("a blocked tile is still walkable")
	}
}

// ---------------------------------------------------------------- mob AI

// testGroundTTL is short enough that a test can step over it without sleeping.
const testGroundTTL = time.Minute

// newTestZone builds a zone with no database behind it. The pool is nil because
// nothing on the tick path queries it, and the writer is real but unstarted: its
// queues are buffered channels with no workers draining them, so enqueuing a job
// is safe and the job never runs.
func newTestZone(t *testing.T) *Zone {
	t.Helper()
	store, err := gamedata.NewStore("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	coll := NewCollisionMap(1, 64, 64, 1.0, 32, 32)
	return NewZone(1, coll, store, persist.New(nil), nil, 100*time.Millisecond, 32, testGroundTTL)
}

// addEntity places an entity in the slab and the AoI grid, the way the real
// spawn paths do.
func (z *Zone) addEntity(kind EntityKind, vnum int, x, y float32, hp int) *Entity {
	e := z.slab.Alloc()
	e.Kind = kind
	e.Vnum = vnum
	e.X, e.Y = x, y
	e.homeX, e.homeY = x, y
	e.HP, e.MaxHP = hp, hp
	if proto := z.data.Current().Mobs[vnum]; proto != nil {
		e.level = proto.Level
	}
	e.cellIdx = z.grid.CellAt(x, y)
	z.grid.Add(e.cellIdx, e.ID)
	return e
}

// addPlayer places a level-1 Warrior with real derived stats, the way onEnter
// does, so the damage math in tests runs on the numbers the game uses.
func (z *Zone) addPlayer(x, y float32) *Entity {
	e := z.slab.Alloc()
	e.Kind = KindPlayer
	e.Vnum = 0
	e.X, e.Y = x, y
	cls := z.data.Current().ClassByID(int(ClassWarrior))
	e.level = 1
	e.st, e.ht, e.dx, e.iq = cls.ST, cls.HT, cls.DX, cls.IQ
	e.skills = make(map[int]*SkillEntry)
	e.cooldowns = make(map[int]time.Time)
	e.activeBuffs = make(map[string]ActiveBuff)
	e.quests = make(map[int]*QuestProgress)
	e.connID = uint64(e.ID)
	z.byConn[e.connID] = e.ID
	z.recomputeStats(e)
	e.HP, e.sp = e.MaxHP, e.maxSP
	e.cellIdx = z.grid.CellAt(x, y)
	z.grid.Add(e.cellIdx, e.ID)
	return e
}

// A mob that is hit must fight back even when the player never entered its
// aggro radius: the starter mob has aggro_range 0 and is only ever provoked.
func TestHittingAMobMakesItChaseTheAttacker(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1004, 20, 20, 45)
	player := z.addPlayer(21, 20)

	if got := z.nearestPlayerWithin(mob, z.data.Current().Mobs[1004].AggroRange); !got.IsZero() {
		t.Fatal("the starter mob acquired a target by proximity; it is supposed to be provoked only")
	}

	z.applyDamage(player, mob, 1)

	if mob.state != MobChasing {
		t.Fatalf("mob state is %d after being hit, want MobChasing (%d)", mob.state, MobChasing)
	}
	if mob.target != player.ID {
		t.Fatalf("mob targets %d after being hit, want the attacker %d", mob.target, player.ID)
	}
}

// A mob walking home after a broken leash used to ignore hits entirely, so a
// player could kill it while it strolled away.
func TestHittingAReturningMobPullsItBack(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1001, 20, 20, 40)
	player := z.addPlayer(21, 20)
	mob.state = MobReturning

	z.applyDamage(player, mob, 1)

	if mob.state != MobChasing || mob.target != player.ID {
		t.Fatalf("returning mob ignored a hit: state %d, target %d", mob.state, mob.target)
	}
}

// The leash is re-checked on retaliation. Without it a mob dragged past its
// chase range flips to chasing on every hit and back to returning on every
// tick, advancing one step per hit and never getting home.
func TestRetaliationRespectsTheChaseLeash(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1001, 20, 20, 40)
	chase := z.data.Current().Mobs[1001].ChaseRange
	mob.X = mob.homeX + chase + 5
	mob.state = MobReturning
	player := z.addPlayer(mob.X+1, mob.Y)

	z.applyDamage(player, mob, 1)

	if mob.state != MobReturning {
		t.Fatalf("mob beyond its chase range re-aggroed: state %d, want MobReturning", mob.state)
	}
}

// The training dummy is the acceptance test's fixture: it must stay inert under
// fire, or the e2e run stops being a test of drops and starts being a fight.
func TestPassiveMobDoesNotRetaliate(t *testing.T) {
	z := newTestZone(t)
	dummy := z.addEntity(KindMob, 1099, 20, 20, 20)
	player := z.addPlayer(21, 20)

	z.applyDamage(player, dummy, 1)

	if dummy.state != MobIdle || !dummy.target.IsZero() {
		t.Fatalf("the training dummy fought back: state %d, target %d", dummy.state, dummy.target)
	}
}

// Every mob that is meant to fight back needs a non-zero chase range, or
// aggroMob refuses it. Content is the easy place to get this wrong.
func TestAggressiveMobsHaveANonZeroChaseRange(t *testing.T) {
	store, err := gamedata.NewStore("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	for vnum, m := range store.Current().Mobs {
		if m.MoveSpeed <= 0 {
			continue // stationary by design
		}
		if m.ChaseRange <= 0 {
			t.Errorf("mob %d (%s) can move but has chase_range %v, so it can never aggro",
				vnum, m.Name, m.ChaseRange)
		}
	}
}

// Drops are meant to be a roll, not a guarantee. Only the fixture table is
// allowed to be certain.
func TestDropTablesAreNotGuaranteed(t *testing.T) {
	store, err := gamedata.NewStore("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for id := range store.Current().DropTables {
		if id == "always_drops" {
			continue
		}
		empty := 0
		const rolls = 2000
		for i := 0; i < rolls; i++ {
			if len(store.Current().RollDrops(id, rng)) == 0 {
				empty++
			}
		}
		if empty == 0 {
			t.Errorf("drop table %q dropped something on all %d rolls; it is effectively guaranteed", id, rolls)
		}
	}
}

// A mob must stop chasing a target that reaches a safezone. Without this it
// follows its victim into town and beats on them there, where onAttack refuses
// to let them hit back.
func TestChasingMobDropsATargetThatReachesASafezone(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1001, 20, 20, 40)
	player := z.addPlayer(23, 20)
	mob.target, mob.state = player.ID, MobChasing

	// One tick of ordinary chasing first, so a later MobReturning cannot be
	// mistaken for a state machine that was never running.
	z.tickMob(mob, time.Now(), 0.1)
	if mob.state != MobChasing {
		t.Fatalf("mob stopped chasing an ordinary target: state %d", mob.state)
	}

	z.coll.SetAttr(int(player.X), int(player.Y), AttrSafezone)
	z.tickMob(mob, time.Now(), 0.1)

	if mob.state != MobReturning || !mob.target.IsZero() {
		t.Fatalf("mob followed its target into a safezone: state %d, target %d", mob.state, mob.target)
	}
}

// Invisibility after a respawn-in-place has to break an existing chase, not
// only stop a new one from starting.
func TestChasingMobDropsAnInvisibleTarget(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1001, 20, 20, 40)
	player := z.addPlayer(23, 20)
	mob.target, mob.state = player.ID, MobChasing

	player.invisibleUntil = time.Now().Add(5 * time.Second)
	z.tickMob(mob, time.Now(), 0.1)

	if mob.state != MobReturning || !mob.target.IsZero() {
		t.Fatalf("mob kept chasing an invisible target: state %d, target %d", mob.state, mob.target)
	}
}

// Retaliation and proximity acquisition must apply the same safezone rule, or a
// hit from inside a safezone starts a chase the next tick has to abandon.
func TestMobDoesNotRetaliateAgainstAPlayerInASafezone(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1001, 20, 20, 40)
	player := z.addPlayer(21, 20)
	z.coll.SetAttr(int(player.X), int(player.Y), AttrSafezone)

	z.applyDamage(player, mob, 1)

	if mob.state != MobIdle || !mob.target.IsZero() {
		t.Fatalf("mob aggroed a player standing in a safezone: state %d, target %d", mob.state, mob.target)
	}
}

// ---------------------------------------------------------------- mob ranks

// The default. A normal-rank mob standing next to a player must not start
// anything: retaliation is its only way into a fight.
func TestNormalRankMobIgnoresANearbyPlayer(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1001, 20, 20, 40)
	z.addPlayer(20.5, 20)

	for i := 0; i < 5; i++ {
		z.tickMob(mob, time.Now(), 0.1)
	}

	if mob.state != MobIdle || !mob.target.IsZero() {
		t.Fatalf("a normal-rank mob aggroed on its own: state %d, target %d", mob.state, mob.target)
	}
}

// Cursed and boss ranks are the opposite contract: walking into aggro range is
// enough, with no provocation at all.
func TestAggressiveRanksAggroOnProximity(t *testing.T) {
	for _, vnum := range []int{1005, 1006} {
		z := newTestZone(t)
		proto := z.data.Current().Mobs[vnum]
		if !proto.Aggressive() {
			t.Fatalf("mob %d (%s) is rank %q, which does not hunt", vnum, proto.Name, proto.Rank)
		}

		mob := z.addEntity(KindMob, vnum, 20, 20, proto.MaxHP)
		// Just inside aggro range, so the test fails if the radius is ignored
		// rather than passing on a mob that would aggro from anywhere.
		player := z.addPlayer(20+proto.AggroRange-0.5, 20)

		z.tickMob(mob, time.Now(), 0.1)

		if mob.state != MobChasing || mob.target != player.ID {
			t.Errorf("mob %d (%s) ignored a player %.1f away, inside its %.1f aggro range: state %d, target %d",
				vnum, proto.Name, proto.AggroRange-0.5, proto.AggroRange, mob.state, mob.target)
		}
	}
}

// The radius has to mean something, or "aggressive" degenerates into "hostile
// to the whole map".
func TestAggressiveMobIgnoresAPlayerBeyondAggroRange(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1005]
	mob := z.addEntity(KindMob, 1005, 20, 20, proto.MaxHP)
	z.addPlayer(20+proto.AggroRange+2, 20)

	z.tickMob(mob, time.Now(), 0.1)

	if mob.state != MobIdle || !mob.target.IsZero() {
		t.Fatalf("a cursed mob aggroed past its range: state %d, target %d", mob.state, mob.target)
	}
}

// Rank governs who starts a fight, not who finishes one: an aggressive mob must
// still retaliate, and a passive one must still be provokable.
func TestEveryRankStillRetaliates(t *testing.T) {
	for _, vnum := range []int{1001, 1004, 1005, 1006} {
		z := newTestZone(t)
		proto := z.data.Current().Mobs[vnum]
		mob := z.addEntity(KindMob, vnum, 20, 20, proto.MaxHP)
		player := z.addPlayer(21, 20)

		z.applyDamage(player, mob, 1)

		if mob.state != MobChasing || mob.target != player.ID {
			t.Errorf("mob %d (%s, rank %s) did not fight back: state %d, target %d",
				vnum, proto.Name, proto.Rank, mob.state, mob.target)
		}
	}
}

// gamedata.MaxAggroRange is a hand-copied mirror of GuaranteedVisionRadius,
// because world imports gamedata and not the other way round. This is what
// stops the copy drifting from the original.
func TestMirroredConstantsAgree(t *testing.T) {
	if gamedata.MaxAggroRange != float32(GuaranteedVisionRadius) {
		t.Fatalf("gamedata.MaxAggroRange is %v but GuaranteedVisionRadius is %d; "+
			"proximity aggro would be unreliable at the difference",
			gamedata.MaxAggroRange, GuaranteedVisionRadius)
	}
	if gamedata.MaxSkillRadius != float32(GuaranteedVisionRadius) {
		t.Fatalf("gamedata.MaxSkillRadius is %v but GuaranteedVisionRadius is %d; "+
			"AoE skills would be unreliable at the difference",
			gamedata.MaxSkillRadius, GuaranteedVisionRadius)
	}
	// A class is appearance / 2, so the model count must be exactly twice the
	// class count or some appearance resolves to a class that has no row.
	if PlayerAppearanceCount != 2*gamedata.ClassCount {
		t.Fatalf("PlayerAppearanceCount is %d but gamedata.ClassCount is %d; "+
			"class = appearance / 2 needs the first to be exactly twice the second",
			PlayerAppearanceCount, gamedata.ClassCount)
	}
	// EntityKind is declared twice: here, and in schema/packets.yaml, which
	// generates protocol.EntityKind*. The value rides in Spawn.kind and decides
	// what the client draws, so a stone that disagreed with the server would be
	// rendered as a skeleton.
	kinds := []struct {
		name  string
		world EntityKind
		wire  uint8
	}{
		{"player", KindPlayer, protocol.EntityKindPlayer},
		{"mob", KindMob, protocol.EntityKindMob},
		{"ground", KindGround, protocol.EntityKindGround},
		{"metin", KindMetin, protocol.EntityKindMetin},
		{"npc", KindNPC, protocol.EntityKindNpc},
	}
	for _, k := range kinds {
		if uint8(k.world) != k.wire {
			t.Errorf("EntityKind %q is %d in world and %d on the wire",
				k.name, k.world, k.wire)
		}
	}
	// A kind added to the schema and forgotten here would resolve to zero,
	// which is no kind at all.
	if len(protocol.EntityKindName) != len(kinds) {
		t.Fatalf("schema/packets.yaml declares %d entity kinds and this test knows %d",
			len(protocol.EntityKindName), len(kinds))
	}
	// The tile attribute bits are declared twice for the same reason: the client
	// now receives the grid itself and reads these bits out of it, so a value
	// that disagreed would make it path through a wall or refuse open ground.
	attrs := []struct {
		name  string
		world byte
		wire  uint8
	}{
		{"blocked", AttrBlocked, protocol.TileAttrBlocked},
		{"water", AttrWater, protocol.TileAttrWater},
		{"safezone", AttrSafezone, protocol.TileAttrSafezone},
	}
	for _, a := range attrs {
		if a.world != a.wire {
			t.Errorf("tile attribute %q is %d in world and %d on the wire",
				a.name, a.world, a.wire)
		}
	}
	if len(protocol.TileAttrName) != len(attrs) {
		t.Fatalf("schema/packets.yaml declares %d tile attributes and this test knows %d",
			len(protocol.TileAttrName), len(attrs))
	}
}

// ---------------------------------------------------------------- stop packets

// EntityMove carries Moving as a flag, so a mob that stops without saying so
// leaves every client running its walk animation on the spot forever. The
// mirrored flag is what decides whether that stop packet goes out.
func TestMobAnnouncesItStoppedOnReachingMeleeRange(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	mob := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	player := z.addPlayer(25, 20)
	mob.target, mob.state = player.ID, MobChasing

	z.tickMob(mob, time.Now(), 0.1)
	if !mob.moving {
		t.Fatal("a chasing mob five units from its target is not marked as moving")
	}

	// Long enough to close the gap at move_speed, not so long that a mob which
	// never stops could pass by standing still at the end.
	for i := 0; i < 40 && mob.moving; i++ {
		z.tickMob(mob, time.Now(), 0.1)
	}
	if mob.moving {
		t.Fatalf("mob never stopped: it is %.2f from its target, attack range %.2f",
			dist2D(mob.X, mob.Y, player.X, player.Y), proto.AttackRange)
	}
	if dist2D(mob.X, mob.Y, player.X, player.Y) > proto.AttackRange {
		t.Fatal("mob stopped before it was in range")
	}

	// Standing still must stay a single announcement, not one packet per tick.
	for i := 0; i < 5; i++ {
		z.tickMob(mob, time.Now(), 0.1)
		if mob.moving {
			t.Fatal("a mob standing in melee range flipped back to moving")
		}
	}
}

// The same applies at the end of a walk home: a mob that arrives silently is
// left jogging in place on top of its spawn point.
func TestMobAnnouncesItStoppedOnGettingHome(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	mob := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	mob.X = mob.homeX + 4
	mob.state = MobReturning

	z.tickMob(mob, time.Now(), 0.1)
	if !mob.moving {
		t.Fatal("a mob walking home is not marked as moving")
	}

	for i := 0; i < 40 && mob.moving; i++ {
		z.tickMob(mob, time.Now(), 0.1)
	}
	if mob.moving {
		t.Fatalf("mob never announced arriving home; it is %.2f away",
			dist2D(mob.X, mob.Y, mob.homeX, mob.homeY))
	}
	if mob.state != MobIdle {
		t.Fatalf("mob reached home but is in state %d, want MobIdle", mob.state)
	}
}

// A mob wedged against terrain is standing still as far as an observer is
// concerned, whatever the state machine thinks it is doing.
func TestWedgedMobIsNotLeftRunningOnTheSpot(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	mob := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	player := z.addPlayer(25, 20)
	mob.target, mob.state = player.ID, MobChasing

	z.tickMob(mob, time.Now(), 0.1)
	if !mob.moving {
		t.Fatal("the mob did not start moving, so the wedge is not being tested")
	}

	// Wall the mob in on every side it could step toward. It still has room to
	// cross the rest of its own tile first, so give it ticks enough to run out
	// of that room and press up against the blocked tile.
	for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		z.coll.SetAttr(int(mob.X)+d[0], int(mob.Y)+d[1], AttrBlocked)
	}
	for i := 0; i < 20; i++ {
		z.tickMob(mob, time.Now(), 0.1)
	}

	if dist2D(mob.X, mob.Y, player.X, player.Y) <= proto.AttackRange {
		t.Fatal("the mob reached its target, so the wall is not blocking it")
	}
	if mob.moving {
		t.Fatal("a mob that could not move anywhere is still broadcast as moving")
	}
}

// ---------------------------------------------------------------- facing

// A mob that stops to fight broadcasts its heading only while it is walking, so
// without an explicit turn it keeps swinging at wherever the player used to be.
// e.Yaw is assigned only alongside that broadcast, so it doubles as "the last
// heading observers were told about".
func TestMobTurnsToFaceAPlayerWhoMovesAroundIt(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	mob := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	player := z.addPlayer(20, 21)
	mob.target, mob.state = player.ID, MobChasing

	z.tickMob(mob, time.Now(), 0.1)
	north := mob.Yaw
	if absF(yawDelta(north, yawTo(mob.X, mob.Y, player.X, player.Y))) > yawEpsilon {
		t.Fatalf("mob is not facing the player it is attacking: yaw %.2f", north)
	}

	// Around to the other side, still inside the mob's reach so it never steps.
	player.Y = 19
	z.tickMob(mob, time.Now(), 0.1)

	if absF(yawDelta(mob.Yaw, north)) < 1.0 {
		t.Fatalf("mob did not turn: yaw %.2f before, %.2f after", north, mob.Yaw)
	}
	if absF(yawDelta(mob.Yaw, yawTo(mob.X, mob.Y, player.X, player.Y))) > yawEpsilon {
		t.Fatalf("mob turned to %.2f, which is not toward the player", mob.Yaw)
	}
	if mob.moving {
		t.Fatal("turning on the spot was broadcast as movement")
	}
}

// Turning is a packet, and a mob trading blows would otherwise send one every
// tick for a heading nobody can see change.
func TestMobDoesNotBroadcastANegligibleTurn(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	mob := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	player := z.addPlayer(20, 21)
	mob.target, mob.state = player.ID, MobChasing

	z.tickMob(mob, time.Now(), 0.1)
	settled := mob.Yaw

	player.X += 0.001
	z.tickMob(mob, time.Now(), 0.1)

	if mob.Yaw != settled {
		t.Fatalf("a sub-degree drift was rebroadcast: yaw %.6f became %.6f", settled, mob.Yaw)
	}
}

// Headings wrap at +/-pi, so the turn from just under it to just over it is a
// few degrees, not most of a circle.
func TestYawDeltaTakesTheShortWayRound(t *testing.T) {
	if got := yawDelta(3.1, -3.1); absF(got) > 0.1 {
		t.Fatalf("yawDelta across the wrap is %.3f, want a small turn", got)
	}
	if got := yawDelta(0.2, 0.1); absF(got-0.1) > 1e-6 {
		t.Fatalf("yawDelta(0.2, 0.1) = %.6f, want 0.1", got)
	}
}

// A mob that can hit from further than a player can reach cannot be fought,
// only endured: it lands free blows during every approach and every retreat.
func TestNoMobOutreachesThePlayer(t *testing.T) {
	store, err := gamedata.NewStore("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	for vnum, m := range store.Current().Mobs {
		if m.AttackRange > PlayerAttackRange {
			t.Errorf("mob %d (%s) reaches %.1f against the player's %.1f, so it cannot be fought back",
				vnum, m.Name, m.AttackRange, PlayerAttackRange)
		}
	}
}

// ---------------------------------------------------------------- melee sweep

// attackFrom drives one swing the way a client command would, without needing a
// connection behind the player.
func (z *Zone) attackFrom(p *Entity) {
	z.byConn[p.connID] = p.ID
	z.onAttack(CmdAttack{ConnID: p.connID})
}

// Entities do not collide with each other, so mobs routinely stand on the same
// spot. A swing that picks one of them leaves the player hitting a pile and
// watching only one health bar move.
func TestOneSwingHitsEveryMobInReach(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	player := z.addPlayer(20, 20)

	// One overlapping the player, one beside them, one just out of reach.
	stacked := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	beside := z.addEntity(KindMob, 1001, 21, 20, proto.MaxHP)
	distant := z.addEntity(KindMob, 1001, 20+PlayerAttackRange+1, 20, proto.MaxHP)

	z.attackFrom(player)

	if stacked.HP >= proto.MaxHP {
		t.Error("the mob standing on the player took no damage")
	}
	if beside.HP >= proto.MaxHP {
		t.Error("the mob beside the player took no damage")
	}
	if distant.HP != proto.MaxHP {
		t.Errorf("a mob %.1f away was hit by a swing that reaches %.1f",
			PlayerAttackRange+1, PlayerAttackRange)
	}
}

// Everything the swing lands on fights back, not just whichever one the client
// had selected.
func TestASweepAggrosEveryMobItHits(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	player := z.addPlayer(20, 20)
	first := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	second := z.addEntity(KindMob, 1001, 21, 20, proto.MaxHP)

	z.attackFrom(player)

	for _, m := range []*Entity{first, second} {
		if m.state != MobChasing || m.target != player.ID {
			t.Errorf("mob %d did not retaliate: state %d, target %d", m.ID, m.state, m.target)
		}
	}
}

// A swing with nothing to hit has to say so. Failing silently is what left a
// player swinging at a mob they had targeted from too far away.
func TestASwingAtNothingIsRefusedOutLoud(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	player := z.addPlayer(20, 20)
	far := z.addEntity(KindMob, 1001, 40, 40, proto.MaxHP)

	z.attackFrom(player)

	if far.HP != proto.MaxHP {
		t.Fatal("a mob far outside reach was damaged")
	}
	// A refused swing must not start the cooldown, or a miss would cost the
	// player the next real swing too.
	if !player.lastAttackAt.IsZero() {
		t.Fatal("a swing that hit nothing consumed the attack cooldown")
	}
}

// Players are never swept up: there is no PvP, and a melee arc is exactly where
// that would leak in by accident.
func TestASweepNeverHitsAnotherPlayer(t *testing.T) {
	z := newTestZone(t)
	attacker := z.addPlayer(20, 20)
	bystander := z.addPlayer(20.5, 20)
	z.addEntity(KindMob, 1001, 20.5, 20, z.data.Current().Mobs[1001].MaxHP)

	z.attackFrom(attacker)

	if bystander.HP != bystander.MaxHP {
		t.Fatalf("a bystanding player was hit by a melee sweep: %d HP", bystander.HP)
	}
}

// A mob inside a safezone stays unattackable, sweep or not.
func TestASweepSkipsMobsInASafezone(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	player := z.addPlayer(20, 20)
	sheltered := z.addEntity(KindMob, 1001, 21, 20, proto.MaxHP)
	z.coll.SetAttr(21, 20, AttrSafezone)

	z.attackFrom(player)

	if sheltered.HP != proto.MaxHP {
		t.Fatal("a mob standing in a safezone was hit")
	}
}

// ---------------------------------------------------------------- drop expiry

// spawnTestDrop puts a ground item in the world the way onDropCommitted does.
func (z *Zone) spawnTestDrop(groundID int64, x, y float32, expiresAt time.Time) *Entity {
	return z.spawnGroundEntity(groundID, groundID*10, 101, 1, "Bone Fragment", x, y, expiresAt, false)
}

// Un-looted drops used to lie on the ground forever, so a field the server had
// been killing things in slowly filled with them.
func TestTickDespawnsADropPastItsDeadline(t *testing.T) {
	z := newTestZone(t)
	stale := z.spawnTestDrop(1, 20, 20, time.Now().Add(-time.Second))
	fresh := z.spawnTestDrop(2, 21, 20, time.Now().Add(testGroundTTL))
	staleID, freshID := stale.ID, fresh.ID

	z.tick()

	if z.slab.Get(staleID) != nil {
		t.Error("a drop past its deadline is still on the ground")
	}
	if z.slab.Get(freshID) == nil {
		t.Error("a drop with time left was despawned")
	}
}

// A drop written before expiry existed has no deadline at all, and must not be
// swept on the strength of a zero timestamp reading as long ago.
func TestTickLeavesDropsWithNoDeadlineAlone(t *testing.T) {
	z := newTestZone(t)
	forever := z.spawnTestDrop(3, 20, 20, time.Time{})
	id := forever.ID

	z.tick()

	if z.slab.Get(id) == nil {
		t.Fatal("a drop with no deadline was despawned")
	}
}

// A pickup already in flight owns the outcome; the database arbitrates it. The
// zone must not yank the entity out from under it.
func TestTickLeavesADropWithAPickupInFlight(t *testing.T) {
	z := newTestZone(t)
	drop := z.spawnTestDrop(4, 20, 20, time.Now().Add(-time.Second))
	drop.claimed = true
	id := drop.ID

	z.tick()

	if z.slab.Get(id) == nil {
		t.Fatal("a drop with a pickup transaction in flight was despawned underneath it")
	}
}

// The AoI grid is what decides who is told about a drop, so a despawned entity
// that stayed in its cell would keep being sent to arriving players.
func TestExpiredDropLeavesTheAoIGrid(t *testing.T) {
	z := newTestZone(t)
	drop := z.spawnTestDrop(5, 20, 20, time.Now().Add(-time.Second))
	cell, id := drop.cellIdx, drop.ID

	z.tick()

	var stillListed bool
	z.grid.ForEach([]int{cell}, func(got EntityID) {
		if got == id {
			stillListed = true
		}
	})
	if stillListed {
		t.Fatal("an expired drop is still in its area-of-interest cell")
	}
}

// ---------------------------------------------------------------- drop scatter

// Every stack from one kill used to be written at the body's exact position, so
// two or three of them piled up into one indistinguishable heap. Picking one up
// looked like an item that refused to despawn while the inventory kept filling,
// because there was another underneath it.
func TestScatteredDropsNeverShareAPosition(t *testing.T) {
	z := newTestZone(t)
	for n := 2; n <= 6; n++ {
		at := z.scatterDrops(20, 20, n)
		if len(at) != n {
			t.Fatalf("n=%d: got %d positions", n, len(at))
		}
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				d := dist2D(at[i][0], at[i][1], at[j][0], at[j][1])
				if d < 0.5 {
					t.Errorf("n=%d: stacks %d and %d are %.3f apart, close enough to look like one item",
						n, i, j, d)
				}
			}
		}
	}
}

// Scattered stacks have to stay close enough that the player who made the kill
// can loot all of them without walking around -- and the distance that decides
// that is from the player, not from the corpse. Measuring from the body is what
// let a pile scatter out of its own killer's reach: every stack was inside the
// scatter radius and this test passed, while the player stood a full attack
// range away and could not collect the far half of it.
func TestScatteredDropsStayWithinPickupRange(t *testing.T) {
	z := newTestZone(t)
	const bodyX, bodyY = float32(20), float32(20)
	// The worst case a kill can produce: the killing blow landed at the very
	// edge of reach, so the far side of the pile is as far from the player as
	// the geometry allows.
	playerX, playerY := bodyX-PlayerAttackRange, bodyY

	at := z.scatterDrops(bodyX, bodyY, 6)
	for i, p := range at {
		if d := dist2D(bodyX, bodyY, p[0], p[1]); d > DropScatterRadius+0.001 {
			t.Errorf("stack %d landed %.3f from the body, past the %.2f scatter radius",
				i, d, DropScatterRadius)
		}
		if d := dist2D(playerX, playerY, p[0], p[1]); d > PickupRange {
			t.Errorf("stack %d landed %.3f from where the killing blow was struck, "+
				"past the %.1f a player can reach", i, d, PickupRange)
		}
	}
}

// The same rule as a statement about the constants, so a retune of any of the
// three is caught even if the scatter geometry changes underneath it. The
// margin matters: the client picks what to loot with a strict "closer than
// PICKUP_RANGE" test, so a stack sitting exactly at the limit is one nothing
// can collect.
func TestAKillNeverScattersLootOutOfItsKillersReach(t *testing.T) {
	if PlayerAttackRange+DropScatterRadius >= PickupRange {
		t.Fatalf("a kill struck at %.1f can scatter loot %.1f further, which is %.1f away "+
			"against a pickup reach of %.1f: part of every pile would be uncollectable",
			PlayerAttackRange, DropScatterRadius, PlayerAttackRange+DropScatterRadius, PickupRange)
	}
}

// A single stack is still scattered, because two mobs standing on the same spot
// -- which they can, nothing makes them collide -- produce the same heap when one
// swing kills both.
func TestASingleDropIsStillMovedOffTheBody(t *testing.T) {
	z := newTestZone(t)
	first := z.scatterDrops(20, 20, 1)
	second := z.scatterDrops(20, 20, 1)
	if dist2D(first[0][0], first[0][1], second[0][0], second[0][1]) < 0.001 {
		t.Fatal("two kills on the same spot dropped to the same point")
	}
}

// A stack must never land inside terrain, where nothing could reach it. A mob
// killed with its back to a wall gets its drops pulled in toward the body, which
// is walkable by construction.
func TestScatteredDropsNeverLandInsideTerrain(t *testing.T) {
	z := newTestZone(t)
	// Wall in everything around the body except the tile it stands on.
	for dx := -2; dx <= 2; dx++ {
		for dy := -2; dy <= 2; dy++ {
			if dx == 0 && dy == 0 {
				continue
			}
			z.coll.SetAttr(20+dx, 20+dy, AttrBlocked)
		}
	}
	for _, p := range z.scatterDrops(20.5, 20.5, 5) {
		if !z.coll.Walkable(p[0], p[1]) {
			t.Fatalf("a stack landed at (%.2f, %.2f), inside blocked terrain", p[0], p[1])
		}
	}
}

// ---------------------------------------------------------------- progression content

// The acceptance test levels up on training dummies, and the content is tuned
// so that takes three kills: two is too few and three is enough. A retune of
// either levels.yaml or the dummy's exp shows up here before it shows up as a
// 90-second e2e timeout.
func TestDummyExpReachesLevelTwoInThreeKills(t *testing.T) {
	set := loadProtos(t)
	exp := int64(set.Mobs[1099].Exp)
	need := set.ExpToNext(1)
	if 2*exp >= need {
		t.Fatalf("two dummy kills (%d exp) already reach level 2 (%d)", 2*exp, need)
	}
	if 3*exp < need {
		t.Fatalf("three dummy kills (%d exp) do not reach level 2 (%d)", 3*exp, need)
	}
}

// ---------------------------------------------------------------- progression

// allocFrom spends one point the way a client command would.
func (z *Zone) allocFrom(p *Entity, stat uint8) {
	z.byConn[p.connID] = p.ID
	z.onAllocStatPoint(CmdAllocStatPoint{ConnID: p.connID, Stat: stat})
}

// The whole point of exp: killing something credits its proto's exp to the
// player who landed the killing blow, and nothing else changes at that size.
func TestKillingAMobAwardsItsExpToTheKiller(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1099]
	dummy := z.addEntity(KindMob, 1099, 20, 20, 1)
	player := z.addPlayer(21, 20)

	z.applyDamage(player, dummy, 1)

	// In Phase 12, a single kill award is capped at 20% of the level requirement (300 * 0.20 = 60).
	wantExp := int64(proto.Exp)
	if capExp := int64(float64(z.data.Current().ExpToNext(player.level)) * 0.20); wantExp > capExp {
		wantExp = capExp
	}
	if player.exp != wantExp {
		t.Fatalf("killer has %d exp after the kill, want %d", player.exp, wantExp)
	}
	if player.level != 1 || player.statusPoints != 0 {
		t.Fatalf("one dummy kill changed level %d / points %d", player.level, player.statusPoints)
	}
	if player.progressVersion != 0 {
		t.Fatal("exp without a level-up issued a critical progress write")
	}
}

func TestReachingTheThresholdLevelsUpRestoresVitalsAndGrantsPoints(t *testing.T) {
	z := newTestZone(t)
	set := z.data.Current()
	player := z.addPlayer(20, 20)
	before := player.MaxHP
	player.HP, player.sp = 1, 0

	z.awardExp(player, set.ExpToNext(1))

	if player.level != 2 || player.exp != 0 {
		t.Fatalf("level %d exp %d after exactly the threshold, want 2 and 0", player.level, player.exp)
	}
	if player.statusPoints != set.StatusPointsPerLevel {
		t.Fatalf("level-up granted %d points, want %d", player.statusPoints, set.StatusPointsPerLevel)
	}
	if player.MaxHP <= before {
		t.Fatalf("max HP %d did not rise from %d on level-up", player.MaxHP, before)
	}
	if player.HP != player.MaxHP || player.sp != player.maxSP {
		t.Fatalf("level-up left HP %d/%d SP %d/%d, want full", player.HP, player.MaxHP, player.sp, player.maxSP)
	}
	if player.progressVersion != 1 || player.progressDirty {
		t.Fatalf("level-up was not written critically: version %d dirty %v", player.progressVersion, player.progressDirty)
	}
}

func TestOneLargeExpAwardCrossesSeveralLevels(t *testing.T) {
	z := newTestZone(t)
	set := z.data.Current()
	player := z.addPlayer(20, 20)

	z.awardExp(player, set.ExpToNext(1)+set.ExpToNext(2)+5)

	if player.level != 3 || player.exp != 5 {
		t.Fatalf("level %d exp %d, want 3 and a remainder of 5", player.level, player.exp)
	}
	if player.statusPoints != 2*set.StatusPointsPerLevel {
		t.Fatalf("two levels granted %d points, want %d", player.statusPoints, 2*set.StatusPointsPerLevel)
	}
	if player.progressVersion != 1 {
		t.Fatalf("crossing two levels in one award issued %d progress writes, want 1", player.progressVersion)
	}
}

func TestExpAtTheLevelCapIsDiscarded(t *testing.T) {
	z := newTestZone(t)
	set := z.data.Current()
	capped := z.addPlayer(20, 20)
	capped.level = set.MaxLevel()
	z.recomputeStats(capped)

	z.awardExp(capped, 1_000_000)

	if capped.exp != 0 || capped.level != set.MaxLevel() || capped.statusPoints != 0 {
		t.Fatalf("exp at the cap changed something: level %d exp %d points %d", capped.level, capped.exp, capped.statusPoints)
	}

	// Crossing into the cap zeroes the remainder rather than banking it.
	almost := z.addPlayer(22, 20)
	almost.level = set.MaxLevel() - 1
	z.recomputeStats(almost)
	z.awardExp(almost, set.ExpToNext(set.MaxLevel()-1)+123)
	if almost.level != set.MaxLevel() || almost.exp != 0 {
		t.Fatalf("reaching the cap left level %d exp %d", almost.level, almost.exp)
	}
}

func TestAllocRefusedWithNoPoints(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	st := player.st

	z.allocFrom(player, protocol.StatTypeST)

	if player.st != st || player.statusPoints != 0 || player.progressVersion != 0 {
		t.Fatalf("an allocation with no points changed st %d->%d, points %d, version %d",
			st, player.st, player.statusPoints, player.progressVersion)
	}
}

func TestAllocSpendsAPointAndRaisesMaxHP(t *testing.T) {
	z := newTestZone(t)
	cls := z.data.Current().ClassByID(int(ClassWarrior))
	player := z.addPlayer(20, 20)
	player.statusPoints = 2
	before, hp := player.MaxHP, player.HP

	z.allocFrom(player, protocol.StatTypeHT)

	if player.ht != cls.HT+1 || player.statusPoints != 1 {
		t.Fatalf("ht %d points %d after one allocation, want %d and 1", player.ht, player.statusPoints, cls.HT+1)
	}
	if player.MaxHP != before+cls.HPPerHT {
		t.Fatalf("one HT raised max HP by %d, want %d", player.MaxHP-before, cls.HPPerHT)
	}
	if player.HP != hp {
		t.Fatal("an allocation healed the player; it should only raise the ceiling")
	}
	if player.progressVersion != 1 || player.progressDirty {
		t.Fatalf("allocation was not written critically: version %d dirty %v", player.progressVersion, player.progressDirty)
	}
}

func TestAllocRefusedAtTheStatCap(t *testing.T) {
	z := newTestZone(t)
	set := z.data.Current()
	player := z.addPlayer(20, 20)
	player.statusPoints = 1
	player.st = set.MaxStatValue

	z.allocFrom(player, protocol.StatTypeST)

	if player.st != set.MaxStatValue || player.statusPoints != 1 {
		t.Fatalf("a capped stat was raised to %d, points %d", player.st, player.statusPoints)
	}
}

// A stat index the schema does not name is refused; it must not map onto a
// real stat by accident and must not consume the point.
func TestInvalidStatIndexChangesNothing(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.statusPoints = 1
	st, ht, dx, iq := player.st, player.ht, player.dx, player.iq

	z.allocFrom(player, 9)

	if player.st != st || player.ht != ht || player.dx != dx || player.iq != iq || player.statusPoints != 1 {
		t.Fatal("an invalid stat index changed a stat or spent the point")
	}
	if player.progressVersion != 0 {
		t.Fatal("a refused allocation issued a progress write")
	}
}

// Looting a better weapon changes the numbers as well as the animation.
func TestStatsRecomputeOnWeaponChange(t *testing.T) {
	z := newTestZone(t)
	set := z.data.Current()
	axe := set.Items[105]
	player := z.addPlayer(20, 20)
	base := player.stats.AttackMin

	player.equipment[EquipSlotWeapon] = &InventoryEntry{InstanceID: 1, Vnum: 105, Count: 1, Window: db.WindowEquipment, Slot: EquipSlotWeapon}
	z.refreshWeapon(player)

	if player.Weapon != WeaponAxe2H || player.weaponVnum != 105 {
		t.Fatalf("auto-equip picked weapon %d vnum %d, want the Battle Axe", player.Weapon, player.weaponVnum)
	}
	if player.stats.AttackMin != base+axe.AttackMin || player.stats.AttackMax != base+axe.AttackMax {
		t.Fatalf("attack %d-%d after equipping, want %d-%d",
			player.stats.AttackMin, player.stats.AttackMax, base+axe.AttackMin, base+axe.AttackMax)
	}
}

func TestProgressVersionAdvancesPerWrite(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.statusPoints = 2

	z.allocFrom(player, protocol.StatTypeST)
	z.allocFrom(player, protocol.StatTypeDX)

	if player.progressVersion != 2 || player.progressDirty {
		t.Fatalf("two allocations left version %d dirty %v, want 2 and clean", player.progressVersion, player.progressDirty)
	}
}

// Regeneration and the revive no longer travel as negative damage; a dead
// player's HP is restored on the entity and the timer that drives regen
// resets on death so a revived character regenerates on a fresh cadence.
func TestRespawnRestoresHalfVitalsAndRefusesAnUnknownType(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.HP, player.sp = 0, 0
	z.byConn[player.connID] = player.ID

	z.onRespawnReq(CmdRespawnReq{ConnID: player.connID, Type: 7})
	if player.HP != 0 {
		t.Fatal("an unknown respawn type revived the player")
	}

	z.onRespawnReq(CmdRespawnReq{ConnID: player.connID, Type: protocol.RespawnTypeHere})
	if player.HP != player.MaxHP/2 || player.sp != player.maxSP/2 {
		t.Fatalf("respawn left HP %d/%d SP %d/%d, want half of each", player.HP, player.MaxHP, player.sp, player.maxSP)
	}
}

// A snapshot refused by the version guard is not the zone's change being
// wrong, it is the zone being behind: a relog that read the row before the
// previous session's last write landed. The retry climbs past the row's
// version and goes out at once.
func TestRefusedProgressWriteIsRetriedPastTheRowVersion(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	z.byChar[player.charID] = player.ID
	player.statusPoints = 1
	z.allocFrom(player, protocol.StatTypeST)
	if player.progressVersion != 1 {
		t.Fatalf("setup: version %d, want 1", player.progressVersion)
	}

	z.handleReply(persist.ProgressResult{CharID: player.charID, Version: 1, RowVersion: 5})

	if player.progressVersion != 6 || player.progressDirty {
		t.Fatalf("after a version refusal: version %d dirty %v, want 6 and a clean re-issue", player.progressVersion, player.progressDirty)
	}

	// A report about an older snapshot is stale: the newer one carries everything.
	z.handleReply(persist.ProgressResult{CharID: player.charID, Version: 1, RowVersion: 9})
	if player.progressVersion != 6 {
		t.Fatalf("a stale refusal moved the version to %d", player.progressVersion)
	}
}

// A database error is retried at the next checkpoint, not immediately: a
// database that is down must not be hammered from the zone goroutine.
func TestFailedProgressWriteIsRetriedAtTheNextCheckpoint(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	z.byChar[player.charID] = player.ID
	player.statusPoints = 1
	z.allocFrom(player, protocol.StatTypeST)

	z.handleReply(persist.ProgressResult{CharID: player.charID, Version: 1, Err: errors.New("connection refused")})

	if !player.progressDirty || player.progressVersion != 1 {
		t.Fatalf("after a failed write: dirty %v version %d, want dirty at version 1", player.progressDirty, player.progressVersion)
	}
	z.checkpoint(player)
	if player.progressDirty || player.progressVersion != 2 {
		t.Fatalf("the checkpoint did not re-issue the snapshot: dirty %v version %d", player.progressDirty, player.progressVersion)
	}
}

// ---------------------------------------------------------------- metin stones

// The e2e stone and the field stone. Named here so a retune in mobs.yaml that
// breaks these tests points at the row it broke.
const (
	testMetinVnum  = 2099 // 250 HP, one wave at 88%, summons 1001
	fieldMetinVnum = 2001 // 1200 HP, four waves at 80/55/30/10
	summonVnum     = 1001 // Skeleton Minion: the mob both stones summon
)

// addMetin places a stone with its real proto HP and a chosen current HP, so a
// test can start it part-way down its schedule without swinging at it first.
func (z *Zone) addMetin(t *testing.T, vnum int, x, y float32, hp int) *Entity {
	t.Helper()
	proto, ok := z.data.Current().Mobs[vnum]
	if !ok {
		t.Fatalf("mobs.yaml has no metin %d", vnum)
	}
	if proto.Rank != gamedata.RankMetin {
		t.Fatalf("mob %d (%s) is rank %q, not a metin", vnum, proto.Name, proto.Rank)
	}
	e := z.addEntity(KindMetin, vnum, x, y, proto.MaxHP)
	e.Name = proto.Name
	e.HP = hp
	return e
}

// liveSummons collects the wave mobs of one stone's schedule that are actually
// standing on the field, rather than trusting the stone's own list.
//
// It matches on the schedule's vnums rather than on spawnSlot deliberately: the
// spawn-slot rule is what several of these tests assert, and a collector that
// filtered on it would quietly agree with whatever the code did.
func (z *Zone) liveSummons(proto *gamedata.Mob) []*Entity {
	wanted := map[int]bool{}
	for _, w := range proto.Waves {
		wanted[w.MobVnum] = true
	}
	var out []*Entity
	z.slab.Each(func(e *Entity) {
		if e.Kind == KindMob && wanted[e.Vnum] {
			out = append(out, e)
		}
	})
	return out
}

// A zeroed spawnSlot is a valid index into z.spawns, so an entity that never
// came from a slot would claim z.spawns[0] on death and schedule a respawn for
// a mob it had never met. The default belongs in Alloc, where no caller can
// forget it -- see ROADMAP invariant 7.
func TestSlabAllocHandsOutNoSpawnSlot(t *testing.T) {
	s := NewSlab(4)
	e := s.Alloc()
	if e == nil {
		t.Fatal("a fresh slab handed out nothing")
	}
	if e.spawnSlot != noSpawnSlot {
		t.Fatalf("Alloc returned spawnSlot %d, want %d", e.spawnSlot, noSpawnSlot)
	}
}

// The stone's whole difficulty curve assumes its HP only falls. tickRegen heals
// 15 + 1.5% of maximum every three seconds, which at low levels outpaces a
// player's swings outright: a stone that regenerated could never be broken.
//
// This guards one specific refactor -- folding the empty KindMetin arm in tick
// into the KindMob arm, which looks like a simplification and is not.
func TestAMetinDoesNotRegenerate(t *testing.T) {
	z := newTestZone(t)
	metin := z.addMetin(t, testMetinVnum, 20, 20, 100)
	before := metin.HP

	// The zone ticks at 100ms, and tickRegen fires every 3.0s of accumulated
	// dt, so 31 ticks is comfortably past one regen interval. A KindMob-shaped
	// arm would have healed by now.
	for i := 0; i < 31; i++ {
		z.tick()
	}

	if metin.HP != before {
		t.Fatalf("a metin at %d/%d healed to %d over 3.1 seconds",
			before, metin.MaxHP, metin.HP)
	}
}

// A swing is an arc, and a stone standing among the mobs it summoned is part of
// what the arc covers. Collecting only mobs would leave a player unable to hit
// the thing they came for while surrounded by its wave.
func TestOneSwingHitsAMetinAndAMobTogether(t *testing.T) {
	z := newTestZone(t)
	mobProto := z.data.Current().Mobs[summonVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, 250)
	mob := z.addEntity(KindMob, summonVnum, 20, 21, mobProto.MaxHP)

	z.attackFrom(player)

	if metin.HP >= 250 {
		t.Error("the stone one unit away took no damage from the swing")
	}
	if mob.HP >= mobProto.MaxHP {
		t.Errorf("the mob beside the stone took no damage")
	}
}

// The safezone rule is what stops a stone spawned inside a town from being
// farmed there, and it has to apply to stones for the same reason it applies to
// mobs.
func TestASweepSkipsAMetinInASafezone(t *testing.T) {
	z := newTestZone(t)
	z.coll.SetAttr(21, 20, AttrSafezone)
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, 250)

	z.idsBuf = z.targetsInReach(player, z.idsBuf)
	for _, id := range z.idsBuf {
		if id == metin.ID {
			t.Fatal("a swing reached a metin standing in a safezone")
		}
	}
}

// A rung fires on the hit that crosses it and never again. Without the index the
// stone would summon on every subsequent swing, because its HP stays below the
// threshold for the rest of the fight.
func TestCrossingAWaveThresholdSummonsExactlyOnce(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	want := proto.Waves[0].Count

	player := z.addPlayer(20, 20)
	// One point above the first threshold, so the next hit crosses it.
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)

	z.applyDamage(player, metin, proto.MaxHP*(100-proto.Waves[0].AtHPPct)/100+1)
	z.tick()

	if got := len(z.liveSummons(proto)); got != want {
		t.Fatalf("crossing the first threshold summoned %d, want %d", got, want)
	}

	// A second hit inside the same band must summon nothing.
	z.applyDamage(player, metin, 1)
	z.tick()

	if got := len(z.liveSummons(proto)); got != want {
		t.Fatalf("a second hit inside the same band brought the field to %d, want %d", got, want)
	}
}

// One award can cross several levels in awardExp, and one hit can cross several
// rungs here for the same reason: the loop walks the schedule rather than
// stepping it once. The HP values land exactly on the thresholds so the
// `pct <= at_hp_pct` boundary is pinned rather than incidentally satisfied.
func TestOneHitCanCrossSeveralWaveThresholds(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[fieldMetinVnum]
	if len(proto.Waves) < 2 {
		t.Skipf("metin %d ships with %d wave(s); this test needs at least two",
			fieldMetinVnum, len(proto.Waves))
	}
	last := proto.Waves[len(proto.Waves)-1]

	want := 0
	for _, w := range proto.Waves {
		want += w.Count
	}

	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, fieldMetinVnum, 21, 20, proto.MaxHP)

	// Exactly onto the last threshold: pct == at_hp_pct must still cross.
	target := proto.MaxHP * last.AtHPPct / 100
	z.applyDamage(player, metin, proto.MaxHP-target)
	if metin.HP*100/metin.MaxHP != last.AtHPPct {
		t.Fatalf("test setup left the stone at %d%%, want exactly %d%%",
			metin.HP*100/metin.MaxHP, last.AtHPPct)
	}
	z.tick()

	if got := len(z.liveSummons(proto)); got != want {
		t.Fatalf("one hit to the last threshold summoned %d, want every rung's %d", got, want)
	}
}

// Summons attack the moment they land: that is the entire point of them. They
// get the target injected rather than acquiring it, which is why they need no
// aggro rank of their own.
func TestASummonChasesTheAttacker(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)

	z.applyDamage(player, metin, proto.MaxHP*(100-proto.Waves[0].AtHPPct)/100+1)
	z.tick()

	summons := z.liveSummons(proto)
	if len(summons) == 0 {
		t.Fatal("the first threshold summoned nothing")
	}
	for _, s := range summons {
		if s.state != MobChasing {
			t.Errorf("summon %d is in state %v, want MobChasing", s.ID, s.state)
		}
		if s.target != player.ID {
			t.Errorf("summon %d targets %d, want the attacker %d", s.ID, s.target, player.ID)
		}
		// Home is the stone, so chase_range means "how far from the stone this
		// fight can be dragged" rather than "how far from where it happened to
		// stand".
		if s.homeX != metin.X || s.homeY != metin.Y {
			t.Errorf("summon %d is homed at (%.1f, %.1f), want the stone's (%.1f, %.1f)",
				s.ID, s.homeX, s.homeY, metin.X, metin.Y)
		}
	}
}

// The gotcha this phase was warned about. A summon owns no spawn slot, and a
// summon that claimed z.spawns[0] on death would schedule a respawn for a mob
// somewhere else on the map -- silently, and only under load.
func TestKillingASummonDoesNotClaimTheFirstSpawnSlot(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]

	// A real spawn slot for the summon's death to wrongly claim.
	z.spawns = append(z.spawns, spawnSlot{
		spawn: gamedata.Spawn{MapID: 1, MobVnum: summonVnum, Count: 1, RespawnSec: 15},
	})

	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)
	z.applyDamage(player, metin, proto.MaxHP*(100-proto.Waves[0].AtHPPct)/100+1)
	z.tick()

	summons := z.liveSummons(proto)
	if len(summons) == 0 {
		t.Fatal("the first threshold summoned nothing")
	}
	for _, s := range summons {
		if s.spawnSlot != noSpawnSlot {
			t.Fatalf("summon %d carries spawn slot %d, want %d", s.ID, s.spawnSlot, noSpawnSlot)
		}
	}

	z.onMobDeath(summons[0], player)

	if z.spawns[0].pending {
		t.Fatal("a dead summon claimed z.spawns[0] and scheduled a respawn that is not its own")
	}
}

// ROADMAP invariant 3: any new radius is subject to the vision guarantee. A
// summon outside it would be spawned for some observers and not others, which
// reads as lag rather than as a bug.
func TestSummonsLandInsideGuaranteedVision(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[fieldMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, fieldMetinVnum, 21, 20, proto.MaxHP)

	z.applyDamage(player, metin, proto.MaxHP)
	// applyDamage above kills it, so drive the ring directly instead: the
	// placement rule is what is under test, not the crossing.
	for _, at := range z.summonRing(metin.X, metin.Y, gamedata.MaxWaveCount) {
		d := dist2D(metin.X, metin.Y, at[0], at[1])
		if d > float32(GuaranteedVisionRadius) {
			t.Errorf("a summon landed %.2f from the stone, past the %d it is guaranteed to be seen at",
				d, GuaranteedVisionRadius)
		}
		if !z.coll.Walkable(at[0], at[1]) {
			t.Errorf("a summon landed on a blocked tile at (%.2f, %.2f)", at[0], at[1])
		}
		if z.coll.IsSafezone(at[0], at[1]) {
			t.Errorf("a summon landed in a safezone at (%.2f, %.2f), where it could never be killed",
				at[0], at[1])
		}
	}
}

// The wave goes with the stone. This is what bounds the live summon population:
// a stone never regenerates and its schedule only descends, so it can never put
// more than the sum of its counts on the field, and breaking it clears them.
func TestBreakingAMetinDespawnsItsSummons(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)

	z.applyDamage(player, metin, proto.MaxHP*(100-proto.Waves[0].AtHPPct)/100+1)
	z.tick()

	summons := z.liveSummons(proto)
	if len(summons) == 0 {
		t.Fatal("the first threshold summoned nothing")
	}
	ids := make([]EntityID, 0, len(summons))
	for _, s := range summons {
		ids = append(ids, s.ID)
	}

	z.applyDamage(player, metin, metin.HP)
	z.tick()

	for _, id := range ids {
		if z.slab.Get(id) != nil {
			t.Errorf("summon %d outlived the stone that called it", id)
		}
	}
}

// A rung crossed by the blow that also breaks the stone is queued and then
// dropped, because the drain re-resolves the stone and finds it gone. Summoning
// a wave and despawning it in the same tick would be pure churn.
func TestAWaveIsDroppedWhenTheStoneDiesBeforeItSpawns(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)

	// Cross a rung, then break the stone before the tick that would drain it.
	z.applyDamage(player, metin, proto.MaxHP*(100-proto.Waves[0].AtHPPct)/100+1)
	if len(z.pendingWaves) == 0 {
		t.Fatal("crossing a threshold queued no wave")
	}
	z.applyDamage(player, metin, metin.HP)

	z.tick()

	if got := len(z.liveSummons(proto)); got != 0 {
		t.Fatalf("%d summons arrived for a stone that was already broken", got)
	}
}

// The blow that breaks a stone never even queues a wave: queueMetinWaves is only
// reached while the stone still lives.
func TestAKillingBlowQueuesNoWave(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)

	z.applyDamage(player, metin, proto.MaxHP)

	if len(z.pendingWaves) != 0 {
		t.Fatalf("a killing blow queued %d wave(s)", len(z.pendingWaves))
	}
}

// A stone answers a hit with a wave, not by fighting back. Leaving it out of
// aggroMob is what keeps it from acquiring a target it has no way to reach.
func TestAMetinDoesNotRetaliate(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)

	z.applyDamage(player, metin, 1)
	z.aggroMob(metin, player)

	if !metin.target.IsZero() {
		t.Errorf("a hit stone acquired target %d", metin.target)
	}
	if metin.state != MobIdle {
		t.Errorf("a hit stone is in state %v, want MobIdle", metin.state)
	}
}

// Breaking a stone is a kill: it pays exp like any other, to whoever landed the
// last blow.
func TestBreakingAMetinAwardsItsExp(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[testMetinVnum]
	player := z.addPlayer(20, 20)
	metin := z.addMetin(t, testMetinVnum, 21, 20, proto.MaxHP)
	before := player.exp

	z.applyDamage(player, metin, proto.MaxHP)

	if player.exp != before+int64(proto.Exp) {
		t.Fatalf("breaking a %d-exp stone moved exp from %d to %d",
			proto.Exp, before, player.exp)
	}
}

func TestSkillRadiusHitsInsideOnly(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.job = 1                                    // Body Warrior
	player.skills[2] = &SkillEntry{Vnum: 2, Level: 1} // Sword Spin (self_aoe, radius 3.5m)
	player.sp = 50
	player.maxSP = 50

	// Mob A at (22, 20) -> distance 2.0 (inside 3.5m)
	mobA := z.addEntity(KindMob, 1001, 22, 20, 1000)
	// Mob B at (25, 20) -> distance 5.0 (outside 3.5m)
	mobB := z.addEntity(KindMob, 1001, 25, 20, 1000)

	z.onSkillUse(CmdSkillUse{
		ConnID:    player.connID,
		SkillVnum: 2,
	})

	if mobA.HP >= 1000 {
		t.Fatalf("mob A inside radius did not take damage: HP=%d", mobA.HP)
	}
	if mobB.HP != 1000 {
		t.Fatalf("mob B outside radius took damage: HP=%d", mobB.HP)
	}
}

func TestSkillCooldownRefusesImmediateRecast(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.job = 1
	player.skills[2] = &SkillEntry{Vnum: 2, Level: 1}
	player.sp = 100
	player.maxSP = 100

	mob := z.addEntity(KindMob, 1001, 22, 20, 1000)

	z.onSkillUse(CmdSkillUse{
		ConnID:    player.connID,
		SkillVnum: 2,
	})
	hpAfterFirst := mob.HP
	if hpAfterFirst >= 1000 {
		t.Fatalf("first cast did not deal damage: HP=%d", mob.HP)
	}

	// Immediate second cast must be refused by cooldown
	z.onSkillUse(CmdSkillUse{
		ConnID:    player.connID,
		SkillVnum: 2,
	})
	if mob.HP != hpAfterFirst {
		t.Fatalf("second cast during cooldown dealt damage: HP changed from %d to %d", hpAfterFirst, mob.HP)
	}
}

func TestSkillSPConsumptionAndChunkyRegen(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.job = 1
	player.skills[2] = &SkillEntry{Vnum: 2, Level: 1}
	player.sp = 100
	player.maxSP = 100

	z.onSkillUse(CmdSkillUse{
		ConnID:    player.connID,
		SkillVnum: 2,
	})
	if player.sp >= 100 {
		t.Fatalf("skill use did not consume SP: sp=%d", player.sp)
	}
	spAfterCast := player.sp

	// Insufficient SP refuses cast
	player.sp = 0
	delete(player.cooldowns, 2)
	mob := z.addEntity(KindMob, 1001, 22, 20, 1000)
	z.onSkillUse(CmdSkillUse{
		ConnID:    player.connID,
		SkillVnum: 2,
	})
	if mob.HP != 1000 {
		t.Fatalf("skill cast with 0 SP dealt damage")
	}

	// Chunky regen after 3s
	player.sp = spAfterCast
	z.tickRegen(player, 3.0)
	if player.sp <= spAfterCast {
		t.Fatalf("SP did not regenerate after 3s: before=%d after=%d", spAfterCast, player.sp)
	}
}

func TestSelfBuffSkillIncreasesStats(t *testing.T) {
	z := newTestZone(t)
	player := z.addPlayer(20, 20)
	player.job = 1
	player.skills[4] = &SkillEntry{Vnum: 4, Level: 1} // Aura of the Sword (buff, att_grade)
	player.sp = 100
	player.maxSP = 100
	baseAtk := player.stats.AttackMax

	z.onSkillUse(CmdSkillUse{
		ConnID:    player.connID,
		SkillVnum: 4,
	})
	if player.stats.AttackMax <= baseAtk {
		t.Fatalf("Aura of the Sword did not increase Attack Damage: base=%d withBuff=%d", baseAtk, player.stats.AttackMax)
	}
}
