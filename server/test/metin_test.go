package e2e

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// The Cracked Metin's fixed point, mirroring the 2099 entry in spawns.yaml.
// Move one and this must move with it.
const (
	metinFieldX = 139.0
	metinFieldY = 145.0

	// mobs.yaml, vnum 2099 and the mob its single wave summons. The test
	// matches on these names, so renaming either row means editing this file.
	metinName  = "Cracked Metin"
	summonName = "Skeleton Minion"
)

// approachMetin walks to the stone's fixed point, waits for it to come into
// area-of-interest range, and closes to melee distance.
//
// The Spawn's Kind is asserted here rather than left implicit: a stone that
// arrived as EntityKindMob would still be hittable and would still drop, and
// every other assertion in this test would pass while the client drew a
// skeleton.
func (a *avatar) approachMetin(t *testing.T) *protocol.Spawn {
	t.Helper()
	// Straight out from spawn. The line never crosses the cursed field, which is
	// the only aggressive content on the map that could interrupt this test.
	a.walkTo(t, metinFieldX, metinFieldY)
	stone := a.c.Await("Spawn of a "+metinName, func(p protocol.Packet) bool {
		s, ok := p.(*protocol.Spawn)
		return ok && s.Name == metinName && s.HP > 0
	}).(*protocol.Spawn)

	if stone.Kind != protocol.EntityKindMetin {
		t.Fatalf("%s arrived with kind %d, want EntityKindMetin (%d)",
			metinName, stone.Kind, protocol.EntityKindMetin)
	}
	a.walkTo(t, stone.X-1, stone.Y)
	return stone
}

// swingAt sends one attack every 200 ms until done reports true, the way
// killDummiesUntil does. It reports whether done ever came true.
//
// A dead player cannot swing, so onAttack refuses silently and the loop would
// spin out its whole timeout with nothing to show for it. Failing on the death
// instead says what actually went wrong.
func (a *avatar) swingAt(t *testing.T, id uint32, timeout time.Duration, done func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if done() {
			return true
		}
		if a.sawDeathOf(a.id) {
			t.Fatal("the player was killed before it could finish: the stone's wave " +
				"outdamages a level-1 character faster than the stone breaks")
		}
		a.c.Send(&protocol.Attack{TargetID: id})
		time.Sleep(200 * time.Millisecond)
	}
	return done()
}

// TestBreakingAMetinSummonsAWaveAndDropsLoot is Phase 2's acceptance test.
//
// The order of the assertions is the phase in miniature: the stone is a stone on
// the wire, hitting it puts monsters on the field that come for the attacker,
// breaking it commits loot, and the wave goes with it. The SIGKILL at the end is
// what proves the loot was committed rather than merely announced -- a design
// that broadcast the drop before the transaction landed would pass everything
// above this line and fail below it.
func TestBreakingAMetinSummonsAWaveAndDropsLoot(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "metin" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'metin%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Met" + suffix})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	charID := list.Chars[0].ID
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}

	// ---- 1. the stone is on the wire as a stone ----------------------------
	stone := p.approachMetin(t)
	preexisting := groundIDsSeen(c)
	known := spawnedIDs(c)

	// ---- 2. hitting it summons a wave --------------------------------------
	// The stone's first wave threshold is 88% of 120 HP, and a level-1 unarmed
	// swing takes 7 off, so the second swing crosses it.
	var summon *protocol.Spawn
	swung := p.swingAt(t, stone.ID, 30*time.Second, func() bool {
		summon = firstSpawnOf(c, summonName, known)
		return summon != nil
	})
	if !swung || summon == nil {
		t.Fatalf("no %s appeared after 30s of hitting the stone", summonName)
	}
	t.Logf("hitting the stone summoned %s (entity %d) at (%.1f, %.1f)",
		summon.Name, summon.ID, summon.X, summon.Y)

	// ---- 3. the wave comes for whoever swung -------------------------------
	// Regeneration travels as VitalsUpdate, never as Damage, so a Damage aimed
	// at the player is a hit from a real entity.
	hit := c.Await("the summon to reach the attacker and hit them", func(pk protocol.Packet) bool {
		d, ok := pk.(*protocol.Damage)
		return ok && d.TargetID == p.id && d.AttackerID == summon.ID && d.Damage > 0
	}).(*protocol.Damage)
	t.Logf("the summon closed in and hit for %d, player on %d HP", hit.Damage, hit.TargetHP)

	// ---- 4. breaking it commits loot ---------------------------------------
	// Only now: breaking the stone despawns the summon, so doing this before the
	// hit above would race the two.
	if !p.swingAt(t, stone.ID, 60*time.Second, func() bool { return p.sawDeathOf(stone.ID) }) {
		t.Fatal("the stone did not break within 60s")
	}

	// GroundItemSpawn is the proof of commit, not Die: the drop is announced
	// only once its Postgres transaction has landed.
	drop := c.Await("a fresh GroundItemSpawn from the broken stone", func(pk protocol.Packet) bool {
		g, ok := pk.(*protocol.GroundItemSpawn)
		return ok && !preexisting[g.GroundID] && !g.IsGold
	}).(*protocol.GroundItemSpawn)
	t.Logf("the stone dropped %s (ground %d) at (%.1f, %.1f)",
		drop.Name, drop.GroundID, drop.X, drop.Y)

	// ---- 5. the wave goes with the stone -----------------------------------
	// Any summon the stone put on the field, not the first one specifically: a
	// swing is an arc, so the wave that arrives early is cut down by the same
	// swings that break the stone. The stone's late rung is what guarantees one
	// is still standing here.
	wave := summonIDs(c, known)
	gone := c.Await("a summon to despawn with the stone that called it", func(pk protocol.Packet) bool {
		d, ok := pk.(*protocol.Despawn)
		return ok && wave[d.ID]
	}).(*protocol.Despawn)

	// Despawned, not killed. Without this the assertion above would also pass
	// for a summon the player happened to cut down, which is the ordinary path
	// and proves nothing about the rule.
	if p.sawDeathOf(gone.ID) {
		t.Fatalf("summon %d was killed rather than despawned with the stone", gone.ID)
	}
	t.Logf("summon %d left the field with the stone, without dying", gone.ID)

	// ---- 6. the loot survives a SIGKILL ------------------------------------
	srv.Restart()

	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c2.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(c2)
	c2.Send(&protocol.CharSelect{CharID: charID})
	enter2 := c2.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c2.AwaitOp(protocol.OpInventory)
	p2 := &avatar{c: c2, id: enter2.SelfID, x: enter2.X, y: enter2.Y}

	p2.walkTo(t, drop.X, drop.Y)
	hydrated := c2.Await("the drop to be hydrated after the restart", func(pk protocol.Packet) bool {
		g, ok := pk.(*protocol.GroundItemSpawn)
		return ok && g.Vnum == drop.Vnum &&
			absF(g.X-drop.X) < 0.01 && absF(g.Y-drop.Y) < 0.01
	}).(*protocol.GroundItemSpawn)

	c2.Send(&protocol.Pickup{GroundID: hydrated.GroundID})
	if !p2.sawItemAdd(5 * time.Second) {
		t.Fatal("the stone's drop survived the kill but could not be picked up")
	}
	t.Log("the drop outlived a SIGKILL and was still lootable")
}

// spawnedIDs is the set of entities this client has already been told about, so
// a wave can be told apart from the field it spawned into. The minion field is
// far from the stone, but a previous run's summon may still be standing.
func spawnedIDs(c *Client) map[uint32]bool {
	seen := map[uint32]bool{}
	c.Scan(func(pk protocol.Packet) {
		if s, ok := pk.(*protocol.Spawn); ok {
			seen[s.ID] = true
		}
	})
	return seen
}

// summonIDs is every wave mob the stone has put on the field so far: Spawns of
// the summon that were not in the set already known before the fight started.
func summonIDs(c *Client, known map[uint32]bool) map[uint32]bool {
	out := map[uint32]bool{}
	c.Scan(func(pk protocol.Packet) {
		s, ok := pk.(*protocol.Spawn)
		if ok && s.Name == summonName && !known[s.ID] {
			out[s.ID] = true
		}
	})
	return out
}

// firstSpawnOf returns the first Spawn of the named mob that was not already
// known, or nil. It claims nothing, so the packet stays visible to later Awaits.
func firstSpawnOf(c *Client, name string, known map[uint32]bool) *protocol.Spawn {
	var found *protocol.Spawn
	c.Scan(func(pk protocol.Packet) {
		if found != nil {
			return
		}
		s, ok := pk.(*protocol.Spawn)
		if ok && s.Name == name && s.HP > 0 && !known[s.ID] {
			found = s
		}
	})
	return found
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
