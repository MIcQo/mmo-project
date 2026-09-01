package world

import (
	"errors"
	"log/slog"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/persist"
	"mmo/server/internal/protocol"
)

// ---------------------------------------------------------------- tick

// tick advances simulation. Client commands are handled as they arrive, so the
// tick is only responsible for time-driven work.
func (z *Zone) tick() {
	now := time.Now()
	dt := float32(z.tickDur.Seconds())
	maxBudget := float32(PlayerMoveSpeed * MoveBudgetSeconds)

	z.deadBuf = z.deadBuf[:0]

	z.slab.Each(func(e *Entity) {
		switch e.Kind {
		case KindPlayer:
			// Refill the movement allowance. Banking up to MoveBudgetSeconds of
			// travel absorbs network jitter without permitting sustained speed
			// beyond PlayerMoveSpeed.
			e.moveBudget += PlayerMoveSpeed * dt
			if e.moveBudget > maxBudget {
				e.moveBudget = maxBudget
			}
			e.movesInTick = 0

			if !e.invisibleUntil.IsZero() && now.After(e.invisibleUntil) {
				e.invisibleUntil = time.Time{}
				z.broadcastAround(e, &protocol.SetInvisible{ID: uint32(e.ID), Invisible: false}, 0)
			}

			z.tickRegen(e, dt)

			if now.Sub(e.lastSaveAt) >= CheckpointInterval {
				e.lastSaveAt = now
				z.wr.SaveCharacter(e.charID, e.X, e.Y, e.HP)
			}

		case KindMob:
			z.tickMob(e, now, dt)
			z.tickRegen(e, dt)
		}
	})

	z.tickRespawns(now)
}

func (z *Zone) tickRegen(e *Entity, dt float32) {
	if e.HP <= 0 || e.HP >= e.MaxHP {
		e.hpRegenAccum = 0 // reset timer when full or dead
		return
	}

	// Metin2 style: chunky regeneration every 3 seconds
	e.hpRegenAccum += dt
	if e.hpRegenAccum >= 3.0 {
		e.hpRegenAccum -= 3.0

		// Restore roughly 1.5% of Max HP + a flat 15 base
		amount := 15 + int(float32(e.MaxHP)*0.015)

		e.HP += amount
		if e.HP > e.MaxHP {
			e.HP = e.MaxHP
		}

		z.broadcastAround(e, &protocol.Damage{
			AttackerID: 0,
			TargetID:   uint32(e.ID),
			Damage:     -int32(amount),
			TargetHP:   int32(e.HP),
		}, 0)
	}
}

// ---------------------------------------------------------------- mob AI

// tickMob is the MVP brain: idle until a player comes close, chase, melee, and
// walk home if dragged too far. Scripted AI is out of scope.
func (z *Zone) tickMob(e *Entity, now time.Time, dt float32) {
	set := z.data.Current()
	proto, ok := set.Mobs[e.Vnum]
	if !ok || proto.MoveSpeed == 0 && proto.AggroRange == 0 {
		return // passive dummy: nothing to simulate
	}

	switch e.state {
	case MobIdle:
		if target := z.nearestPlayerWithin(e, proto.AggroRange); !target.IsZero() {
			e.target = target
			e.state = MobChasing
		}

	case MobChasing:
		target := z.slab.Get(e.target)
		if target == nil || target.Kind != KindPlayer || target.HP <= 0 {
			e.target = 0
			e.state = MobReturning
			return
		}
		if dist2D(e.homeX, e.homeY, e.X, e.Y) > proto.ChaseRange {
			e.target = 0
			e.state = MobReturning
			return
		}
		gap := dist2D(e.X, e.Y, target.X, target.Y)
		if gap <= proto.AttackRange {
			z.mobAttack(e, target, proto, now)
			return
		}
		z.stepToward(e, target.X, target.Y, proto.MoveSpeed*dt)

	case MobReturning:
		if dist2D(e.X, e.Y, e.homeX, e.homeY) < 0.5 {
			e.state = MobIdle
			return
		}
		z.stepToward(e, e.homeX, e.homeY, proto.MoveSpeed*dt)
	}
}

// stepToward moves an entity up to `step` units toward a target, refusing to
// enter blocked tiles. Mobs obey the same collision map as players.
func (z *Zone) stepToward(e *Entity, tx, ty, step float32) {
	d := dist2D(e.X, e.Y, tx, ty)
	if d < 0.001 || step <= 0 {
		return
	}
	if step > d {
		step = d
	}
	nx := e.X + (tx-e.X)/d*step
	ny := e.Y + (ty-e.Y)/d*step
	if !z.coll.Walkable(nx, ny) {
		// Try sliding along one axis so mobs do not wedge on corners.
		if z.coll.Walkable(nx, e.Y) {
			ny = e.Y
		} else if z.coll.Walkable(e.X, ny) {
			nx = e.X
		} else {
			return
		}
	}
	e.X, e.Y = nx, ny
	e.Yaw = yawTo(e.X, e.Y, tx, ty)
	z.moveEntity(e, &protocol.EntityMove{ID: uint32(e.ID), X: e.X, Y: e.Y, Yaw: e.Yaw, Moving: true})
}

func (z *Zone) nearestPlayerWithin(e *Entity, radius float32) EntityID {
	var best EntityID
	bestDist := radius
	z.cellsA = z.grid.Neighbourhood(e.cellIdx, z.cellsA)
	z.grid.ForEach(z.cellsA, func(id EntityID) {
		other := z.slab.Get(id)
		if other == nil || other.Kind != KindPlayer || other.HP <= 0 {
			return
		}
		// Players standing in a safezone are not valid aggro targets.
		if z.coll.IsSafezone(other.X, other.Y) {
			return
		}
		if !other.invisibleUntil.IsZero() && time.Now().Before(other.invisibleUntil) {
			return // Invisible
		}
		if d := dist2D(e.X, e.Y, other.X, other.Y); d <= bestDist {
			bestDist = d
			best = id
		}
	})
	return best
}

// ---------------------------------------------------------------- combat

func (z *Zone) onAttack(c CmdAttack) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	attacker := z.slab.Get(id)
	if attacker == nil || attacker.Kind != KindPlayer || attacker.HP <= 0 {
		return
	}

	target := z.slab.Get(EntityID(c.TargetID))
	if target == nil {
		return
	}
	// No PvP at MVP. Without this check two players could kill each other and
	// the safezone flag would mean nothing.
	if target.Kind != KindMob || target.HP <= 0 {
		return
	}
	if z.coll.IsSafezone(target.X, target.Y) {
		return
	}

	now := time.Now()
	if now.Sub(attacker.lastAttackAt) < PlayerAttackCooldown {
		return
	}
	if dist2D(attacker.X, attacker.Y, target.X, target.Y) > PlayerAttackRange {
		return
	}
	attacker.lastAttackAt = now

	if !attacker.invisibleUntil.IsZero() {
		attacker.invisibleUntil = time.Time{}
		z.broadcastAround(attacker, &protocol.SetInvisible{ID: uint32(attacker.ID), Invisible: false}, 0)
	}

	set := z.data.Current()
	def := 0
	if proto, ok := set.Mobs[target.Vnum]; ok {
		def = proto.Defense
	}
	damage := z.rng.IntN(PlayerAttackMax-PlayerAttackMin+1) + PlayerAttackMin - def
	if damage < 1 {
		damage = 1
	}
	z.applyDamage(attacker, target, damage)
}

func (z *Zone) mobAttack(mob, target *Entity, proto *gamedata.Mob, now time.Time) {
	if now.Sub(mob.lastAttackAt) < time.Duration(proto.AttackSpeedMs)*time.Millisecond {
		return
	}
	mob.lastAttackAt = now
	mob.Yaw = yawTo(mob.X, mob.Y, target.X, target.Y)

	damage := proto.AttackMin
	if proto.AttackMax > proto.AttackMin {
		damage += z.rng.IntN(proto.AttackMax - proto.AttackMin + 1)
	}
	damage -= PlayerDefense
	if damage < 1 {
		damage = 1
	}
	z.applyDamage(mob, target, damage)
}

func (z *Zone) applyDamage(attacker, target *Entity, damage int) {
	target.HP -= damage
	if target.HP < 0 {
		target.HP = 0
	}
	z.broadcastAround(target, &protocol.Damage{
		AttackerID: uint32(attacker.ID),
		TargetID:   uint32(target.ID),
		Damage:     int32(damage),
		TargetHP:   int32(target.HP),
	}, 0)

	if target.HP > 0 {
		return
	}
	switch target.Kind {
	case KindMob:
		z.onMobDeath(target, attacker)
	case KindPlayer:
		z.onPlayerDeath(target)
	}
}

func (z *Zone) onMobDeath(mob, killer *Entity) {
	z.broadcastAround(mob, &protocol.Die{ID: uint32(mob.ID)}, 0)

	set := z.data.Current()
	if proto, ok := set.Mobs[mob.Vnum]; ok && proto.DropTable != "" {
		// The drop is written to Postgres first and announced only when the
		// transaction commits (see handleReply). Announcing here would let a
		// crash between broadcast and commit show players an item that does
		// not exist.
		for _, d := range set.RollDrops(proto.DropTable, z.rng) {
			z.wr.CreateDrop(z.MapID, mob.X, mob.Y, d.Vnum, d.Count,
				itemName(set, d.Vnum), uint64(mob.Vnum), z.replies)
		}
	}

	slot := mob.spawnSlot
	if slot >= 0 && slot < len(z.spawns) {
		respawn := z.spawns[slot].spawn.RespawnSec
		if respawn <= 0 {
			respawn = 15
		}
		z.spawns[slot].mob = 0
		z.spawns[slot].pending = true
		z.spawns[slot].respawnAt = time.Now().Add(time.Duration(respawn) * time.Second)
	}

	z.grid.Remove(mob.cellIdx, mob.ID)
	z.slab.Free(mob.ID)
}

func (z *Zone) onPlayerDeath(p *Entity) {
	z.broadcastAround(p, &protocol.Die{ID: uint32(p.ID)}, 0)
	z.wr.SaveCharacter(p.charID, p.X, p.Y, p.HP)
}

func (z *Zone) onRespawnReq(c CmdRespawnReq) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	p := z.slab.Get(id)
	if p == nil || p.Kind != KindPlayer || p.HP > 0 {
		return
	}

	p.HP = p.MaxHP / 2
	if p.HP < 1 {
		p.HP = 1
	}

	if c.Type == 1 { // 1 = Town, 0 = Here
		p.X, p.Y = z.coll.SpawnX, z.coll.SpawnY
	} else {
		// Restart Here: 5 seconds of invisibility
		p.invisibleUntil = time.Now().Add(5 * time.Second)
	}
	
	p.moveBudget = PlayerMoveSpeed * MoveBudgetSeconds
	z.wr.SaveCharacter(p.charID, p.X, p.Y, p.HP)

	// Send MoveCorrect before broadcast to snap the client to the right place immediately
	if p.conn != nil {
		p.conn.Send(&protocol.MoveCorrect{Seq: p.lastMoveSeq, X: p.X, Y: p.Y})
	}
	// Broadcast movement so everyone sees them at the new location
	z.moveEntity(p, &protocol.EntityMove{ID: uint32(p.ID), X: p.X, Y: p.Y, Yaw: p.Yaw})

	// Broadcast negative damage (healing) to signal resurrection to the client and observers
	z.broadcastAround(p, &protocol.Damage{
		AttackerID: 0,
		TargetID:   uint32(p.ID),
		Damage:     -int32(p.HP),
		TargetHP:   int32(p.HP),
	}, 0)

	if !p.invisibleUntil.IsZero() {
		z.broadcastAround(p, &protocol.SetInvisible{ID: uint32(p.ID), Invisible: true}, 0)
	}
}

// ---------------------------------------------------------------- pickup

func (z *Zone) onPickup(c CmdPickup) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	drop := z.slab.Get(EntityID(c.GroundID))
	if drop == nil || drop.Kind != KindGround {
		player.conn.Send(&protocol.ServerError{Code: 2, Message: "that item is gone"})
		return
	}
	if dist2D(player.X, player.Y, drop.X, drop.Y) > PickupRange {
		player.conn.Send(&protocol.ServerError{Code: 3, Message: "too far away"})
		return
	}
	// A drop with a transaction already in flight is refused locally. The
	// database is still the real arbiter across processes; this only avoids
	// pointless work when one client spams the button.
	if drop.claimed {
		player.conn.Send(&protocol.ServerError{Code: 2, Message: "that item is gone"})
		return
	}
	drop.claimed = true
	player.pendingPickups[drop.groundID] = true

	z.wr.Pickup(drop.groundID, player.charID, player.connID, uint32(drop.ID), drop.Name, z.replies)
}

// ---------------------------------------------------------------- replies

// handleReply applies a committed database outcome. This runs on the zone
// goroutine like everything else, which is why the persistence layer posts
// results back into the mailbox instead of the zone blocking on a reply.
func (z *Zone) handleReply(res persist.Result) {
	switch r := res.(type) {
	case persist.DropResult:
		z.onDropCommitted(r)
	case persist.PickupResult:
		z.onPickupCommitted(r)
	}
}

func (z *Zone) onDropCommitted(r persist.DropResult) {
	if r.Err != nil {
		slog.Error("zone: drop transaction failed", "map", z.MapID, "err", r.Err)
		return
	}
	e := z.spawnGroundEntity(r.Ground.GroundID, r.Ground.InstanceID, r.Ground.Vnum,
		r.Ground.Count, r.Name, r.Ground.X, r.Ground.Y)
	if e == nil {
		// The row is durable but the zone has no room to show it. It will
		// reappear at the next restart via Boot's hydration.
		slog.Warn("zone: slab full, drop is durable but not visible", "ground_id", r.Ground.GroundID)
		return
	}
	z.broadcastAround(e, spawnPacketFor(e), 0)
}

func (z *Zone) onPickupCommitted(r persist.PickupResult) {
	drop := z.slab.Get(EntityID(r.GroundEntity))
	playerID, playerOnline := z.byConn[r.ConnID]
	var player *Entity
	if playerOnline {
		player = z.slab.Get(playerID)
	}
	if player != nil {
		delete(player.pendingPickups, r.GroundID)
	}

	if r.Err != nil {
		// Losing the race is an ordinary outcome; the winner's own reply
		// removes the entity, so only unclaim on a genuine failure.
		if drop != nil && !errors.Is(r.Err, db.ErrGroundItemGone) {
			drop.claimed = false
		}
		if player != nil && player.conn != nil {
			player.conn.Send(&protocol.ServerError{Code: 2, Message: pickupErrorMessage(r.Err)})
		}
		if errors.Is(r.Err, db.ErrGroundItemGone) && drop != nil {
			z.removeGroundEntity(drop)
		}
		return
	}

	if drop != nil {
		z.removeGroundEntity(drop)
	}
	// The item is committed to this character even if they logged out in the
	// meantime -- it is in their inventory and will load on next character
	// select. Only the notification is skipped.
	if player == nil {
		return
	}
	player.inventory = append(player.inventory, InventoryEntry{
		InstanceID: r.Item.InstanceID, Vnum: r.Item.Vnum,
		Count: r.Item.Count, Slot: r.Item.Slot,
	})
	if player.conn != nil {
		player.conn.Send(&protocol.ItemAdd{
			Slot:       uint16(r.Item.Slot),
			InstanceID: uint64(r.Item.InstanceID),
			Vnum:       uint32(r.Item.Vnum),
			Count:      uint32(r.Item.Count),
			Name:       r.Name,
		})
	}
	z.refreshWeapon(player)
}

// refreshWeapon re-runs auto-equip and, if the result changed, tells everyone
// who can see this player so their attack animation switches without a respawn.
func (z *Zone) refreshWeapon(player *Entity) {
	next := bestWeapon(z.data.Current(), player.inventory)
	if next == player.Weapon {
		return
	}
	player.Weapon = next
	// exclude 0 means "exclude nobody", so this reaches the wielder too and
	// their own animation set switches along with everyone else's view of it.
	z.broadcastAround(player, &protocol.EntityWeapon{
		ID: uint32(player.ID), Weapon: uint8(next),
	}, 0)
}

func pickupErrorMessage(err error) string {
	switch {
	case errors.Is(err, db.ErrGroundItemGone):
		return "that item is gone"
	case errors.Is(err, db.ErrInventoryFull):
		return "your inventory is full"
	default:
		return "could not pick that up"
	}
}

func (z *Zone) removeGroundEntity(e *Entity) {
	z.broadcastAround(e, despawnPacketFor(e), 0)
	z.grid.Remove(e.cellIdx, e.ID)
	z.slab.Free(e.ID)
}

// ---------------------------------------------------------------- spawning

func (z *Zone) spawnGroundEntity(groundID, instanceID int64, vnum, count int,
	name string, x, y float32) *Entity {

	e := z.slab.Alloc()
	if e == nil {
		return nil
	}
	e.Kind = KindGround
	e.Vnum = vnum
	e.Name = name
	e.count = count
	e.groundID = groundID
	e.instanceID = instanceID
	e.X, e.Y = x, y
	e.cellIdx = z.grid.CellAt(x, y)
	z.grid.Add(e.cellIdx, e.ID)
	return e
}

func (z *Zone) tickRespawns(now time.Time) {
	for i := range z.spawns {
		if !z.spawns[i].pending || now.Before(z.spawns[i].respawnAt) {
			continue
		}
		z.spawns[i].pending = false
		z.respawnMob(i)
	}
}

// respawnMob places a mob at a random walkable point inside its spawn region.
// Rejecting blocked positions matters: content authors will eventually draw a
// region across the river, and a mob embedded in terrain is hard to diagnose.
func (z *Zone) respawnMob(slotIdx int) {
	slot := &z.spawns[slotIdx]
	set := z.data.Current()
	proto, ok := set.Mobs[slot.spawn.MobVnum]
	if !ok {
		slog.Error("zone: spawn references unknown mob", "vnum", slot.spawn.MobVnum)
		return
	}

	var x, y float32
	placed := false
	for try := 0; try < maxSpawnPlacementTries; try++ {
		r := slot.spawn.Region
		x = r.MinX + z.rng.Float32()*(r.MaxX-r.MinX)
		y = r.MinY + z.rng.Float32()*(r.MaxY-r.MinY)
		// Safezone tiles are rejected as well as blocked ones: combat is
		// refused inside a safezone, so a mob spawned there could never be
		// killed and would silently wedge its respawn slot forever.
		if z.coll.Walkable(x, y) && !z.coll.IsSafezone(x, y) {
			placed = true
			break
		}
	}
	if !placed {
		slog.Warn("zone: spawn region has no tile that is both walkable and outside a safezone",
			"map", z.MapID, "vnum", slot.spawn.MobVnum, "region", slot.spawn.Region)
		return
	}

	e := z.slab.Alloc()
	if e == nil {
		slog.Warn("zone: slab full, cannot spawn mob", "map", z.MapID)
		return
	}
	e.Kind = KindMob
	e.Vnum = proto.Vnum
	e.Name = proto.Name
	e.Weapon = ParseWeaponType(proto.WeaponType)
	e.HP, e.MaxHP = proto.MaxHP, proto.MaxHP
	e.X, e.Y = x, y
	e.homeX, e.homeY = x, y
	e.state = MobIdle
	e.spawnSlot = slotIdx
	e.cellIdx = z.grid.CellAt(x, y)
	z.grid.Add(e.cellIdx, e.ID)
	slot.mob = e.ID

	z.broadcastAround(e, spawnPacketFor(e), 0)
}
