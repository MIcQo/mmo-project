package world

import (
	"math/rand/v2"
	"testing"
	"time"

	"mmo/server/internal/gamedata"
	"mmo/server/internal/persist"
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
	e.cellIdx = z.grid.CellAt(x, y)
	z.grid.Add(e.cellIdx, e.ID)
	return e
}

// A mob that is hit must fight back even when the player never entered its
// aggro radius: the starter mob has aggro_range 0 and is only ever provoked.
func TestHittingAMobMakesItChaseTheAttacker(t *testing.T) {
	z := newTestZone(t)
	mob := z.addEntity(KindMob, 1004, 20, 20, 45)
	player := z.addEntity(KindPlayer, 1, 21, 20, PlayerMaxHP)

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
	player := z.addEntity(KindPlayer, 1, 21, 20, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, mob.X+1, mob.Y, PlayerMaxHP)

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
	player := z.addEntity(KindPlayer, 1, 21, 20, PlayerMaxHP)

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
	player := z.addEntity(KindPlayer, 1, 23, 20, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 23, 20, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 21, 20, PlayerMaxHP)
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
	z.addEntity(KindPlayer, 1, 20.5, 20, PlayerMaxHP)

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
		player := z.addEntity(KindPlayer, 1, 20+proto.AggroRange-0.5, 20, PlayerMaxHP)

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
	z.addEntity(KindPlayer, 1, 20+proto.AggroRange+2, 20, PlayerMaxHP)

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
		player := z.addEntity(KindPlayer, 1, 21, 20, PlayerMaxHP)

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
}

// ---------------------------------------------------------------- stop packets

// EntityMove carries Moving as a flag, so a mob that stops without saying so
// leaves every client running its walk animation on the spot forever. The
// mirrored flag is what decides whether that stop packet goes out.
func TestMobAnnouncesItStoppedOnReachingMeleeRange(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	mob := z.addEntity(KindMob, 1001, 20, 20, proto.MaxHP)
	player := z.addEntity(KindPlayer, 1, 25, 20, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 25, 20, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 20, 21, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 20, 21, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 20, 20, PlayerMaxHP)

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
	player := z.addEntity(KindPlayer, 1, 20, 20, PlayerMaxHP)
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
	player := z.addEntity(KindPlayer, 1, 20, 20, PlayerMaxHP)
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
	attacker := z.addEntity(KindPlayer, 1, 20, 20, PlayerMaxHP)
	bystander := z.addEntity(KindPlayer, 1, 20.5, 20, PlayerMaxHP)
	z.addEntity(KindMob, 1001, 20.5, 20, z.data.Current().Mobs[1001].MaxHP)

	z.attackFrom(attacker)

	if bystander.HP != PlayerMaxHP {
		t.Fatalf("a bystanding player was hit by a melee sweep: %d HP", bystander.HP)
	}
}

// A mob inside a safezone stays unattackable, sweep or not.
func TestASweepSkipsMobsInASafezone(t *testing.T) {
	z := newTestZone(t)
	proto := z.data.Current().Mobs[1001]
	player := z.addEntity(KindPlayer, 1, 20, 20, PlayerMaxHP)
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
	return z.spawnGroundEntity(groundID, groundID*10, 101, 1, "Bone Fragment", x, y, expiresAt)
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
// can loot all of them without walking around.
func TestScatteredDropsStayWithinPickupRange(t *testing.T) {
	z := newTestZone(t)
	at := z.scatterDrops(20, 20, 6)
	for i, p := range at {
		d := dist2D(20, 20, p[0], p[1])
		if d > DropScatterRadius+0.001 {
			t.Errorf("stack %d landed %.3f from the body, past the %.2f scatter radius",
				i, d, DropScatterRadius)
		}
		if d >= PickupRange {
			t.Errorf("stack %d landed %.3f away, out of the %.1f pickup range", i, d, PickupRange)
		}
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
