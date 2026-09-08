package world

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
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

	z.deadBuf = z.deadBuf[:0]

	z.slab.Each(func(e *Entity) {
		switch e.Kind {
		case KindPlayer:
			// Refill the movement allowance. Banking up to MoveBudgetSeconds of
			// travel absorbs network jitter without permitting sustained speed
			// beyond effective movement speed.
			speed := e.effectiveMoveSpeed()
			e.moveBudget += speed * dt
			maxB := speed * MoveBudgetSeconds
			if e.moveBudget > maxB {
				e.moveBudget = maxB
			}
			e.movesInTick = 0

			if !e.invisibleUntil.IsZero() && now.After(e.invisibleUntil) {
				e.invisibleUntil = time.Time{}
				z.broadcastAround(e, &protocol.SetInvisible{ID: uint32(e.ID), Invisible: false}, 0)
			}

			if len(e.activeBuffs) > 0 {
				buffExpired := false
				for k, b := range e.activeBuffs {
					if !b.ExpiresAt.IsZero() && now.After(b.ExpiresAt) {
						delete(e.activeBuffs, k)
						buffExpired = true
					}
				}
				if buffExpired {
					z.recomputeStats(e)
				}
			}

			z.tickRegen(e, dt)

			if e.lastAlignmentTick.IsZero() {
				e.lastAlignmentTick = now
			} else if now.Sub(e.lastAlignmentTick) >= 2*time.Minute {
				e.lastAlignmentTick = now
				if !z.coll.IsSafezone(e.X, e.Y) && e.alignment < AlignmentMax {
					e.alignment++
					z.sendStatus(e)
					z.saveProgress(e)
				}
			}

			if now.Sub(e.lastSaveAt) >= CheckpointInterval {
				e.lastSaveAt = now
				z.checkpoint(e)
			}

		case KindMob:
			z.tickMob(e, now, dt)
			z.tickRegen(e, dt)

		case KindMetin:
			// Deliberately nothing. A stone does not act, does not move and --
			// this is the part worth keeping -- does not regenerate. Folding this
			// into the KindMob arm would heal it by 1.5% of its maximum every
			// three seconds, which at low levels outpaces a player's swings and
			// makes it unbreakable. TestAMetinDoesNotRegenerate pins that.

		case KindGround:
			// A drop with a pickup transaction in flight is left alone. The
			// database decides that race, and expiring the entity underneath it
			// would only make the outcome harder to follow.
			if e.claimed || e.expiresAt.IsZero() || now.Before(e.expiresAt) {
				return
			}
			// Collected, not removed: Slab.Each forbids freeing a slot from
			// inside the walk.
			z.deadBuf = append(z.deadBuf, e.ID)
		}
	})

	z.expireGroundItems()
	z.tickRespawns(now)
	z.spawnPendingWaves()
	z.despawnPendingSummons()
	z.drainWarps()

	if z.IsInstance {
		if len(z.byConn) == 0 {
			if z.emptySince.IsZero() {
				z.emptySince = now
			} else if now.Sub(z.emptySince) >= 5*time.Second {
				z.teardownRequested = true
			}
		} else {
			z.emptySince = time.Time{}
		}
	}
}

func (z *Zone) tickRegen(e *Entity, dt float32) {
	if e.HP <= 0 {
		e.hpRegenAccum = 0
		e.spRegenAccum = 0
		return
	}

	hpChanged := false
	spChanged := false

	if e.HP < e.MaxHP {
		e.hpRegenAccum += dt
		if e.hpRegenAccum >= 3.0 {
			e.hpRegenAccum -= 3.0
			amount := 15 + int(float32(e.MaxHP)*0.015)
			e.HP += amount
			if e.HP > e.MaxHP {
				e.HP = e.MaxHP
			}
			hpChanged = true
		}
	} else {
		e.hpRegenAccum = 0
	}

	if e.Kind == KindPlayer {
		if e.sp < e.maxSP {
			e.spRegenAccum += dt
			if e.spRegenAccum >= 3.0 {
				e.spRegenAccum -= 3.0
				amount := 15 + int(float32(e.maxSP)*0.02)
				e.sp += amount
				if e.sp > e.maxSP {
					e.sp = e.maxSP
				}
				spChanged = true
			}
		} else {
			e.spRegenAccum = 0
		}
		if e.stamina < e.maxStamina {
			e.stamina += int(dt * 100)
			if e.stamina > e.maxStamina {
				e.stamina = e.maxStamina
			}
		}
	}

	if hpChanged || spChanged {
		z.broadcastAround(e, vitalsPacketFor(e), 0)
	}
}

// ---------------------------------------------------------------- mob AI

// tickMob runs the brain and then makes sure the client is told when the mob
// stopped. EntityMove carries Moving as a flag rather than a velocity, so a mob
// that simply stops sending movement leaves every observer playing its walk
// animation forever -- on the spot, which is what a mob standing in melee range
// does most of the time.
func (z *Zone) tickMob(e *Entity, now time.Time, dt float32) {
	if !z.tickMobBrain(e, now, dt) {
		z.haltMob(e)
	}
}

// haltMob emits the single EntityMove that ends a mob's walk animation. It is a
// no-op for a mob that was already standing still, so an idle field costs no
// packets.
func (z *Zone) haltMob(e *Entity) {
	if !e.moving {
		return
	}
	e.moving = false
	z.moveEntity(e, &protocol.EntityMove{
		ID: uint32(e.ID), X: e.X, Y: e.Y, Yaw: e.Yaw, Moving: false,
	})
}

// tickMobBrain is the MVP brain: idle until a player comes close, chase, melee,
// and walk home if dragged too far. Scripted AI is out of scope. It reports
// whether the mob actually moved this tick.
func (z *Zone) tickMobBrain(e *Entity, now time.Time, dt float32) bool {
	set := z.data.Current()
	proto, ok := set.Mobs[e.Vnum]
	if !ok || proto.MoveSpeed == 0 && proto.AggroRange == 0 {
		return false // passive dummy: nothing to simulate
	}

	switch e.state {
	case MobIdle:
		// Rank alone decides who hunts. An ordinary mob waits to be provoked,
		// and aggroMob is its only way out of idle; cursed and boss mobs go
		// looking. Skipping the scan also keeps the common case off the AoI
		// grid entirely, which is most of the mobs on the map.
		if !proto.Aggressive() {
			return false
		}
		if target := z.nearestPlayerWithin(e, proto.AggroRange); !target.IsZero() {
			e.target = target
			e.state = MobChasing
		}
		return false

	case MobChasing:
		target := z.slab.Get(e.target)
		if target == nil || target.Kind != KindPlayer || target.HP <= 0 {
			e.target = 0
			e.state = MobReturning
			return false
		}
		// The conditions that stop a mob acquiring a target also stop it
		// keeping one. Without this a mob follows its victim into a safezone
		// and beats on them there, where onAttack refuses to let them hit back.
		if z.coll.IsSafezone(target.X, target.Y) || target.invisible(now) {
			e.target = 0
			e.state = MobReturning
			return false
		}
		if dist2D(e.homeX, e.homeY, e.X, e.Y) > proto.ChaseRange {
			e.target = 0
			e.state = MobReturning
			return false
		}
		gap := dist2D(e.X, e.Y, target.X, target.Y)
		if gap <= proto.AttackRange {
			// Standing in melee range is the state a mob spends most of a fight
			// in, and it is not movement. Facing still has to be maintained --
			// see faceTarget.
			z.faceTarget(e, target.X, target.Y)
			z.mobAttack(e, target, proto, now)
			return false
		}
		return z.stepToward(e, target.X, target.Y, proto.MoveSpeed*dt)

	case MobReturning:
		if dist2D(e.X, e.Y, e.homeX, e.homeY) < 0.5 {
			e.state = MobIdle
			return false
		}
		return z.stepToward(e, e.homeX, e.homeY, proto.MoveSpeed*dt)
	}
	return false
}

// yawEpsilon is how far a stationary mob's facing may drift before it is worth
// a packet. Roughly three degrees: below that the client's own interpolation
// covers the difference and the turn is not visible.
const yawEpsilon = 0.05

// faceTarget turns a mob toward its victim and tells everyone watching. The yaw
// a mob broadcasts while chasing is its direction of travel, and once it stops
// to swing, nothing updates that again -- so a player who walks around a mob
// mid-fight sees it hitting the empty air where they used to be.
//
// e.Yaw is only ever assigned here alongside the broadcast, which makes it the
// last heading observers were actually told about, not just an internal one.
func (z *Zone) faceTarget(e *Entity, tx, ty float32) {
	yaw := yawTo(e.X, e.Y, tx, ty)
	if absF(yawDelta(yaw, e.Yaw)) < yawEpsilon {
		return
	}
	e.Yaw = yaw
	// The turn is broadcast as a stationary move, which doubles as the stop
	// packet a mob owes on the tick it stops walking, so haltMob has nothing
	// left to send.
	e.moving = false
	z.moveEntity(e, &protocol.EntityMove{
		ID: uint32(e.ID), X: e.X, Y: e.Y, Yaw: e.Yaw, Moving: false,
	})
}

func absF(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// stepToward moves an entity up to `step` units toward a target, refusing to
// enter blocked tiles. Mobs obey the same collision map as players. It reports
// whether the entity actually went anywhere: a mob wedged against a wall is
// standing still as far as an observer is concerned, and must not be left
// running on the spot.
func (z *Zone) stepToward(e *Entity, tx, ty, step float32) bool {
	d := dist2D(e.X, e.Y, tx, ty)
	if d < 0.001 || step <= 0 {
		return false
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
			return false
		}
	}
	// Sliding can resolve to the position the mob already occupies -- pressed
	// straight into a wall, the only free axis is the one it is not trying to
	// travel along. That is standing still, however the state machine reads it.
	if nx == e.X && ny == e.Y {
		return false
	}
	e.X, e.Y = nx, ny
	e.Yaw = yawTo(e.X, e.Y, tx, ty)
	e.moving = true
	z.moveEntity(e, &protocol.EntityMove{ID: uint32(e.ID), X: e.X, Y: e.Y, Yaw: e.Yaw, Moving: true})
	return true
}

func (z *Zone) nearestPlayerWithin(e *Entity, radius float32) EntityID {
	var best EntityID
	bestDist := radius
	now := time.Now()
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
		if other.invisible(now) {
			return // inside a respawn grace period
		}
		if d := dist2D(e.X, e.Y, other.X, other.Y); d <= bestDist {
			bestDist = d
			best = id
		}
	})
	return best
}

// aggroMob points a mob at whoever just hit it. Proximity aggro alone is not
// enough: a mob standing outside its aggro range, or one already walking home
// after a broken leash, would otherwise absorb hits without ever fighting back.
//
// The leash is re-checked here rather than left to the next tick. A mob dragged
// past its chase range would otherwise flip to MobChasing on every hit and back
// to MobReturning on every tick, taking one step per hit and never arriving.
func (z *Zone) aggroMob(mob, attacker *Entity) {
	if mob.Kind != KindMob || mob.HP <= 0 {
		return
	}
	if attacker.Kind != KindPlayer || attacker.HP <= 0 {
		return
	}
	// Acquisition ignores players standing in a safezone and retaliation has to
	// agree, or a mob aggros a target the very next tick is required to drop --
	// wiggling one step homeward per hit instead of either fighting or leaving.
	if z.coll.IsSafezone(attacker.X, attacker.Y) {
		return
	}
	proto, ok := z.data.Current().Mobs[mob.Vnum]
	if !ok {
		return
	}
	// A mob with no move speed or no leash budget cannot chase anyone. Leaving
	// it in its current state keeps the training dummy inert under fire, which
	// is what the acceptance test relies on.
	if proto.MoveSpeed <= 0 || proto.ChaseRange <= 0 {
		return
	}
	if dist2D(mob.homeX, mob.homeY, mob.X, mob.Y) > proto.ChaseRange {
		return
	}
	// Retargeting on every hit means the mob follows whoever hit it last,
	// rather than staying locked on the player who happened to be nearest when
	// it first woke up.
	mob.target = attacker.ID
	mob.state = MobChasing
}

// ---------------------------------------------------------------- combat

// onAttack resolves one swing. A melee swing is an arc, not a spear: it lands on
// every mob within PlayerAttackRange, not on whichever one the client had
// selected. Entities do not collide with each other, so two mobs can stand on
// the same spot; single-target melee left a player hitting one of them with no
// way to say why the other never took damage.
//
// Attack.TargetID stays on the wire -- a bow needs to name its victim -- but
// melee ignores it.
func (z *Zone) calcCategoryAndElementalDamage(attacker, target *Entity, damage int, set *gamedata.Set) int {
	if attacker == nil || target == nil || damage <= 0 {
		return damage
	}
	attackerBonuses := attacker.gatherBonuses(set)
	if len(attackerBonuses) == 0 {
		return damage
	}

	var targetType string
	if target.Kind == KindPlayer {
		targetType = "Half-Human"
	} else if target.Kind == KindMetin {
		targetType = "Metin Stone"
	} else if target.Kind == KindMob {
		if target.mobType != "" {
			targetType = target.mobType
		} else if proto, ok := set.Mobs[target.Vnum]; ok {
			targetType = proto.Type
		}
	}

	catBonus := 0
	switch targetType {
	case "Animal":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstAnimals]
	case "Undead":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstUndead]
	case "Half-Human":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstHalfHumans]
	case "Orc":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstOrcs]
	case "Mystic":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstMystics]
	case "Devil":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstDevils]
	case "Desert":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstDesert]
	case "Insect":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstInsects]
	case "Zodiac":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstZodiac]
	case "Metin Stone":
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstMetin]
	}

	if target.Kind == KindMob {
		catBonus += attackerBonuses[gamedata.ApplyStrongAgainstMonsters]
	}

	if catBonus > 0 {
		damage = (damage * (100 + catBonus)) / 100
	}

	// Elemental bonus & resistance
	targetBonuses := target.gatherBonuses(set)
	netElem := 0
	netElem += attackerBonuses[gamedata.ApplyEnchantFire] - targetBonuses[gamedata.ApplyResistFire]
	netElem += attackerBonuses[gamedata.ApplyEnchantIce] - targetBonuses[gamedata.ApplyResistIce]
	netElem += attackerBonuses[gamedata.ApplyEnchantLightning] - targetBonuses[gamedata.ApplyResistLightning]
	netElem += attackerBonuses[gamedata.ApplyEnchantWind] - targetBonuses[gamedata.ApplyResistWind]
	netElem += attackerBonuses[gamedata.ApplyEnchantEarth] - targetBonuses[gamedata.ApplyResistEarth]
	netElem += attackerBonuses[gamedata.ApplyEnchantDarkness] - targetBonuses[gamedata.ApplyResistDarkness]

	if netElem != 0 {
		damage = (damage * (100 + netElem)) / 100
		if damage < 1 {
			damage = 1
		}
	}

	return damage
}

// onAttack swings the player's weapon at whatever is inside reach.
func (z *Zone) onAttack(c CmdAttack) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	attacker := z.slab.Get(id)
	if attacker == nil || attacker.Kind != KindPlayer || attacker.HP <= 0 {
		return
	}

	if attacker.isMounted && attacker.horseLevel < 11 {
		if attacker.conn != nil {
			attacker.conn.Send(&protocol.ServerError{Code: 4, Message: "cannot attack while riding a beginner horse"})
		}
		return
	}

	now := time.Now()
	if now.Sub(attacker.lastAttackAt) < attacker.effectiveAttackCooldown() {
		return
	}

	// Collect the victims before hitting any of them. applyDamage can kill a
	// mob, and that frees its slab slot and removes it from the very cell list
	// this walks -- the same rule Slab.Each documents.
	z.idsBuf = z.targetsInReach(attacker, z.idsBuf)
	if len(z.idsBuf) == 0 {
		// Silence here is why attacking felt broken: the client acquires a
		// target from further away than a swing reaches, plays the animation and
		// starts its own cooldown, and nothing happens. Say so instead.
		if attacker.conn != nil {
			attacker.conn.Send(&protocol.ServerError{Code: 3, Message: "nothing in reach"})
		}
		return
	}
	attacker.lastAttackAt = now

	if !attacker.invisibleUntil.IsZero() {
		attacker.invisibleUntil = time.Time{}
		z.broadcastAround(attacker, &protocol.SetInvisible{ID: uint32(attacker.ID), Invisible: false}, 0)
	}

	set := z.data.Current()
	for _, tid := range z.idsBuf {
		target := z.slab.Get(tid)
		if target == nil || target.HP <= 0 {
			continue // already killed earlier in this same swing
		}

		// Dodge check: target dodges the entire attack
		if target.stats.DodgeChance > 0 && z.rng.IntN(100) < target.stats.DodgeChance {
			z.broadcastAround(target, &protocol.Damage{
				AttackerID: uint32(attacker.ID),
				TargetID:   uint32(target.ID),
				Damage:     0,
				TargetHP:   int32(target.HP),
				Flags:      uint8(protocol.DamageFlagDodge),
			}, 0)
			if target.Kind == KindMob {
				z.aggroMob(target, attacker)
			}
			continue
		}

		// Block check: target blocks melee attack
		if target.stats.BlockChance > 0 && z.rng.IntN(100) < target.stats.BlockChance {
			z.broadcastAround(target, &protocol.Damage{
				AttackerID: uint32(attacker.ID),
				TargetID:   uint32(target.ID),
				Damage:     0,
				TargetHP:   int32(target.HP),
				Flags:      uint8(protocol.DamageFlagBlock),
			}, 0)
			if target.Kind == KindMob {
				z.aggroMob(target, attacker)
			}
			continue
		}

		def := 0
		if proto, ok := set.Mobs[target.Vnum]; ok {
			def = proto.Defense
		} else if target.Kind == KindPlayer {
			def = target.stats.Defense
		}

		// Rolled per victim. Defenses differ, and one roll shared across a pack
		// would turn a swing into a single lucky or unlucky event.
		spread := attacker.stats.AttackMax - attacker.stats.AttackMin
		base := z.rng.IntN(spread+1) + attacker.stats.AttackMin
		if attacker.isMounted && attacker.horseLevel >= 11 {
			bonusPct := 20
			if attacker.horseLevel >= 21 {
				bonusPct = 30
			}
			base += (base * bonusPct) / 100
		}

		var flags uint8
		piercing := attacker.stats.PierceChance > 0 && z.rng.IntN(100) < attacker.stats.PierceChance
		critical := attacker.stats.CritChance > 0 && z.rng.IntN(100) < attacker.stats.CritChance

		damage := 0
		if piercing {
			flags |= uint8(protocol.DamageFlagPiercing)
			damage = base
		} else {
			damage = base - def
		}
		if damage < 1 {
			damage = 1
		}
		if critical {
			flags |= uint8(protocol.DamageFlagCritical)
			damage *= 2
		}

		damage = z.calcCategoryAndElementalDamage(attacker, target, damage, set)
		z.applyDamage(attacker, target, damage, flags)
	}
}

// canAttackPvP reports whether attacker is permitted to deal damage to target in PvP.
func (z *Zone) canAttackPvP(attacker, target *Entity) bool {
	if attacker == nil || target == nil || attacker.ID == target.ID {
		return false
	}
	if attacker.Kind != KindPlayer || target.Kind != KindPlayer {
		return false
	}
	if attacker.HP <= 0 || target.HP <= 0 {
		return false
	}
	// Safezones offer absolute protection
	if z.coll.IsSafezone(attacker.X, attacker.Y) || z.coll.IsSafezone(target.X, target.Y) {
		return false
	}
	now := time.Now()
	// 1. Active mutual duel
	if attacker.duelPartnerID == target.ID && target.duelPartnerID == attacker.ID && now.Before(attacker.duelExpireAt) {
		return true
	}
	// 2. Party members cannot damage each other
	if attacker.partyID != 0 && attacker.partyID == target.partyID {
		return false
	}
	// 3. Opposing empires: combat allowed on all shared/border maps and invasions
	if attacker.empire > 0 && target.empire > 0 && attacker.empire != target.empire {
		return true
	}
	// 4. Same empire: beginner protection (level < 15) [verify: ROADMAP2.md V6]
	if attacker.level < 15 || target.level < 15 {
		return false
	}
	// 5. Guild protection (cannot attack guild mates unless in free mode)
	if attacker.guildID != 0 && attacker.guildID == target.guildID && attacker.pkMode != int(protocol.PKModeFree) {
		return false
	}
	// 6. Free PK mode: attack anyone >= 15 outside safezone
	if attacker.pkMode == int(protocol.PKModeFree) {
		return true
	}
	// 7. Revenge PK mode: attack hostile or aggressive players
	if attacker.pkMode == int(protocol.PKModeRevenge) {
		return target.alignment < 0 || now.Before(target.pvpFlagUntil)
	}
	return false
}

// targetsInReach appends everything a swing would land on: mobs, metin
// stones, and eligible PvP targets.
func (z *Zone) targetsInReach(attacker *Entity, out []EntityID) []EntityID {
	out = out[:0]
	z.cellsA = z.grid.Neighbourhood(attacker.cellIdx, z.cellsA)
	z.grid.ForEach(z.cellsA, func(id EntityID) {
		e := z.slab.Get(id)
		if e == nil || e.HP <= 0 {
			return
		}
		if z.coll.IsSafezone(e.X, e.Y) {
			return
		}
		if dist2D(attacker.X, attacker.Y, e.X, e.Y) > PlayerAttackRange {
			return
		}
		if e.Kind == KindMob || e.Kind == KindMetin {
			out = append(out, id)
			return
		}
		if e.Kind == KindPlayer && z.canAttackPvP(attacker, e) {
			out = append(out, id)
			return
		}
	})
	return out
}

func (z *Zone) mobAttack(mob, target *Entity, proto *gamedata.Mob, now time.Time) {
	if now.Sub(mob.lastAttackAt) < time.Duration(proto.AttackSpeedMs)*time.Millisecond {
		return
	}
	mob.lastAttackAt = now

	// Dodge check
	if target.stats.DodgeChance > 0 && z.rng.IntN(100) < target.stats.DodgeChance {
		z.broadcastAround(target, &protocol.Damage{
			AttackerID: uint32(mob.ID),
			TargetID:   uint32(target.ID),
			Damage:     0,
			TargetHP:   int32(target.HP),
			Flags:      uint8(protocol.DamageFlagDodge),
		}, 0)
		return
	}

	// Block check
	if target.stats.BlockChance > 0 && z.rng.IntN(100) < target.stats.BlockChance {
		z.broadcastAround(target, &protocol.Damage{
			AttackerID: uint32(mob.ID),
			TargetID:   uint32(target.ID),
			Damage:     0,
			TargetHP:   int32(target.HP),
			Flags:      uint8(protocol.DamageFlagBlock),
		}, 0)
		return
	}

	damage := proto.AttackMin
	if proto.AttackMax > proto.AttackMin {
		damage += z.rng.IntN(proto.AttackMax - proto.AttackMin + 1)
	}
	damage -= target.stats.Defense
	if damage < 1 {
		damage = 1
	}
	z.applyDamage(mob, target, damage)
}

func (z *Zone) applyDamage(attacker, target *Entity, damage int, flags ...uint8) {
	var flag uint8
	if len(flags) > 0 {
		flag = flags[0]
	}
	target.HP -= damage
	if target.HP < 0 {
		target.HP = 0
	}
	z.broadcastAround(target, &protocol.Damage{
		AttackerID: uint32(attacker.ID),
		TargetID:   uint32(target.ID),
		Damage:     int32(damage),
		TargetHP:   int32(target.HP),
		Flags:      flag,
	}, 0)

	if target.HP > 0 {
		if attacker != nil && attacker.Kind == KindPlayer && target.Kind == KindPlayer {
			now := time.Now()
			isDuel := attacker.duelPartnerID == target.ID && target.duelPartnerID == attacker.ID && now.Before(attacker.duelExpireAt)
			isEnemyEmpire := attacker.empire > 0 && target.empire > 0 && attacker.empire != target.empire
			if !isDuel && !isEnemyEmpire && attacker.pkMode == int(protocol.PKModeFree) {
				attacker.pvpFlagUntil = now.Add(30 * time.Second)
				z.broadcastAround(attacker, &protocol.PvPFlagUpdate{ID: uint32(attacker.ID), PvpFlag: true}, 0)
			}
		}
		switch target.Kind {
		case KindMob:
			// Being hit is itself an aggro trigger, so a player cannot whittle a
			// mob down from outside its aggro range or while it walks home.
			z.aggroMob(target, attacker)
		case KindMetin:
			// A stone answers a hit with a wave rather than by fighting back.
			z.queueMetinWaves(target, attacker)
		}
		return
	}
	switch target.Kind {
	case KindMob:
		z.onMobDeath(target, attacker)
	case KindMetin:
		z.onMetinDeath(target, attacker)
	case KindPlayer:
		z.onPlayerDeath(target, attacker)
	}
}

// queueMetinWaves crosses every schedule rung this hit passed. A stone never
// regenerates and its waves are validated in descending order, so nextWave only
// advances -- and one large hit can cross several rungs at once, the same way
// one kill can cross several levels in awardExp.
//
// The waves are queued rather than summoned: see Zone.pendingWaves for why
// applyDamage must not allocate. That deferral also settles the case where a
// single blow crosses a rung and breaks the stone -- this is only reached while
// the stone still lives, and a rung crossed by the killing blow is never queued
// at all.
func (z *Zone) queueMetinWaves(metin, attacker *Entity) {
	proto, ok := z.data.Current().Mobs[metin.Vnum]
	if !ok {
		return
	}
	pct := metin.HP * 100 / metin.MaxHP
	for metin.nextWave < len(proto.Waves) && pct <= proto.Waves[metin.nextWave].AtHPPct {
		z.pendingWaves = append(z.pendingWaves, waveReq{
			metin:    metin.ID,
			attacker: attacker.ID,
			wave:     proto.Waves[metin.nextWave],
		})
		metin.nextWave++
	}
}

// DropScatterRadius is how far from the body a stack lands. Several stacks
// written at one point pile up into a single indistinguishable heap: picking one
// up looks like an item that refuses to despawn while the inventory keeps
// filling, because there is another underneath it. A melee swing that kills two
// mobs standing on the same spot produces the same heap.
//
// The radius is bounded by PickupRange rather than chosen freely: the killer
// stands up to PlayerAttackRange from the body, so the far side of a pile is
// PlayerAttackRange + DropScatterRadius from them and must still be inside
// their reach. Widening this without widening PickupRange scatters loot the
// killer cannot pick up.
const DropScatterRadius = 0.9

// dropScatterSteps is how far in the radius is pulled when a spot is blocked. The
// angle is kept and the stack is drawn toward the body, which always terminates
// somewhere sensible: the mob was standing on a walkable tile.
const dropScatterSteps = 4

// scatterDrops returns one position per stack, spread evenly around a body.
//
// All n share a single random phase, which is the point: independent random
// angles put two of three stacks on top of each other often enough to reproduce
// the very heap this avoids. Even spacing guarantees they are 2*R*sin(pi/n)
// apart. The phase itself is random so repeated kills on one spot do not all
// produce the same rosette.
func (z *Zone) scatterDrops(x, y float32, n int) [][2]float32 {
	if n <= 0 {
		return nil
	}
	out := make([][2]float32, 0, n)
	phase := z.rng.Float64() * 2 * math.Pi
	step := 2 * math.Pi / float64(n)
	for i := 0; i < n; i++ {
		angle := phase + step*float64(i)
		cos := float32(math.Cos(angle))
		sin := float32(math.Sin(angle))
		placed := [2]float32{x, y}
		for s := 0; s < dropScatterSteps; s++ {
			r := DropScatterRadius * (1 - float32(s)/dropScatterSteps)
			nx, ny := x+r*cos, y+r*sin
			if z.coll.Walkable(nx, ny) {
				placed = [2]float32{nx, ny}
				break
			}
		}
		out = append(out, placed)
	}
	return out
}

// SummonRingRadius is how far from a stone its wave lands. It is well inside
// GuaranteedVisionRadius, so every summon is certain to fall in the 3x3
// neighbourhood the stone broadcasts to. A wider ring would put mobs on the
// field that some observers were never told about, which reads as lag rather
// than as a bug.
const SummonRingRadius = 3.0

// summonRingSteps is how far in the radius is pulled when a spot is unusable.
// The angle is kept and the summon is drawn toward the stone, which terminates
// somewhere sensible: the stone itself stands on walkable ground.
const summonRingSteps = 4

// summonRing returns one position per summon, spread evenly around a stone.
//
// It is scatterDrops' shape rather than scatterDrops itself because the
// constraints differ in both directions: a drop only has to be walkable and is
// bounded by PickupRange, while a summon must also be outside a safezone -- one
// spawned inside a town could never be killed -- and is bounded by the vision
// radius instead.
func (z *Zone) summonRing(x, y float32, n int) [][2]float32 {
	if n <= 0 {
		return nil
	}
	out := make([][2]float32, 0, n)
	phase := z.rng.Float64() * 2 * math.Pi
	step := 2 * math.Pi / float64(n)
	for i := 0; i < n; i++ {
		angle := phase + step*float64(i)
		cos := float32(math.Cos(angle))
		sin := float32(math.Sin(angle))
		placed := [2]float32{x, y}
		for st := 0; st < summonRingSteps; st++ {
			r := SummonRingRadius * (1 - float32(st)/summonRingSteps)
			nx, ny := x+r*cos, y+r*sin
			if z.coll.Walkable(nx, ny) && !z.coll.IsSafezone(nx, ny) {
				placed = [2]float32{nx, ny}
				break
			}
		}
		out = append(out, placed)
	}
	return out
}

// spawnPendingWaves puts every wave crossed this tick on the field. It runs at
// the end of the tick, outside slab.Each, which is the whole reason the waves
// were queued rather than summoned where the hit landed.
func (z *Zone) spawnPendingWaves() {
	if len(z.pendingWaves) == 0 {
		return
	}
	set := z.data.Current()
	for _, req := range z.pendingWaves {
		// A rung crossed by a blow that also broke the stone resolves to nothing
		// here, which is the answer to "does a killing blow still summon": no,
		// and it costs no special case to say so.
		metin := z.slab.Get(req.metin)
		if metin == nil || metin.Kind != KindMetin || metin.HP <= 0 {
			continue
		}
		proto, ok := set.Mobs[req.wave.MobVnum]
		if !ok {
			slog.Error("zone: wave references unknown mob", "vnum", req.wave.MobVnum)
			continue
		}

		// The attacker may have died, logged out or been recycled between the
		// hit and this drain. The wave still arrives -- the stone reacted -- but
		// with nothing to chase. A summon left idle is harmless: its rank is
		// ordinary, so it never picks a fight on its own, and it still vanishes
		// when the stone breaks.
		target := z.slab.Get(req.attacker)
		if target != nil && (target.Kind != KindPlayer || target.HP <= 0) {
			target = nil
		}

		at := z.summonRing(metin.X, metin.Y, req.wave.Count)
		for i := range at {
			e := z.slab.Alloc()
			if e == nil {
				slog.Warn("zone: slab full, cannot summon wave", "map", z.MapID)
				break
			}
			e.Kind = KindMob
			e.Vnum = proto.Vnum
			e.Name = proto.Name
			e.Weapon = ParseWeaponType(proto.WeaponType)
			e.HP, e.MaxHP = proto.MaxHP, proto.MaxHP
			e.level = proto.Level
			e.mobType = proto.Type
			e.X, e.Y = at[i][0], at[i][1]
			// Home is the stone, not where the summon happens to stand. That
			// makes chase_range mean "how far from the stone this fight can be
			// dragged", which is the readable version of the leash.
			e.homeX, e.homeY = metin.X, metin.Y
			// spawnSlot stays at the noSpawnSlot that Slab.Alloc handed out: no
			// slot owns a summon, and claiming one on death would respawn a mob
			// somewhere else on the map.
			if target != nil {
				// Summons attack the moment they land. Injecting the target
				// directly is why they need no aggro rank of their own -- and
				// ordinary rank is what stops them also hunting passers-by.
				e.target = target.ID
				e.state = MobChasing
			} else {
				e.state = MobIdle
			}
			e.cellIdx = z.grid.CellAt(e.X, e.Y)
			z.grid.Add(e.cellIdx, e.ID)

			metin.summons = append(metin.summons, e.ID)
			z.broadcastAround(e, spawnPacketFor(e), 0)
		}
	}
	z.pendingWaves = z.pendingWaves[:0]
}

// despawnPendingSummons clears the wave of a stone that has just broken. A
// summon killed the ordinary way is already gone by the time this runs; its
// slot's generation has moved on, so Slab.Get returns nil rather than a
// stranger, and no bookkeeping is needed to take it off the list.
func (z *Zone) despawnPendingSummons() {
	if len(z.pendingDespawns) == 0 {
		return
	}
	for _, id := range z.pendingDespawns {
		e := z.slab.Get(id)
		if e == nil || e.Kind != KindMob {
			continue
		}
		// Broadcast before the grid removal: broadcastAround reads e.cellIdx to
		// find who can see it.
		z.broadcastAround(e, despawnPacketFor(e), 0)
		z.grid.Remove(e.cellIdx, e.ID)
		z.slab.Free(e.ID)
	}
	z.pendingDespawns = z.pendingDespawns[:0]
}

func (z *Zone) onMobDeath(mob, killer *Entity) {
	z.broadcastAround(mob, &protocol.Die{ID: uint32(mob.ID)}, 0)

	set := z.data.Current()
	proto, known := set.Mobs[mob.Vnum]
	if known {
		z.rollAndPersistDrops(mob, set, proto, killer)

		// EXP goes to whoever landed the killing blow. It has to happen before
		// the slab slot is freed underneath the mob, and before the respawn slot
		// is touched, because a level-up broadcasts around the killer and reuses
		// the same scratch cells.
		z.awardMobExp(killer, mob, proto)
		z.updateQuestKillProgress(killer, mob.Vnum)

		mobLevel := proto.Level
		if mob.level > 0 {
			mobLevel = mob.level
		}
		z.awardMobAlignment(killer, mobLevel)
	}

	z.claimRespawnSlot(mob)
	z.grid.Remove(mob.cellIdx, mob.ID)
	z.slab.Free(mob.ID)
}

// onMetinDeath breaks a stone. It is onMobDeath's shape -- drops committed
// before anything is announced, exp before the slot is freed -- plus the one
// rule that is the stone's own: the wave goes with it.
func (z *Zone) onMetinDeath(metin, killer *Entity) {
	z.broadcastAround(metin, &protocol.Die{ID: uint32(metin.ID)}, 0)

	set := z.data.Current()
	proto, known := set.Mobs[metin.Vnum]
	if known {
		z.rollAndPersistDrops(metin, set, proto, killer)
		z.awardMobExp(killer, metin, proto)

		mobLevel := proto.Level
		if metin.level > 0 {
			mobLevel = metin.level
		}
		z.awardMobAlignment(killer, mobLevel)
	}

	// Summons do not outlive the stone that called them. That is what bounds the
	// live summon population: a stone never regenerates and its schedule only
	// descends, so one stone can never put more than the sum of its counts on the
	// field, and breaking it clears the board. They are queued rather than freed
	// here so the rule holds no matter which path reached applyDamage -- see
	// Zone.pendingDespawns.
	z.pendingDespawns = append(z.pendingDespawns, metin.summons...)

	z.claimRespawnSlot(metin)
	z.grid.Remove(metin.cellIdx, metin.ID)
	z.slab.Free(metin.ID)
}

// rollAndPersistDrops writes a kill's loot to Postgres. Nothing is announced
// here: onDropCommitted does that when the transaction commits, so a crash
// between the broadcast and the commit cannot show players an item that does
// not exist.
func (z *Zone) rollAndPersistDrops(e *Entity, set *gamedata.Set, proto *gamedata.Mob, killer *Entity) {
	// Drop proximity falloff (M3):
	// No drops if player is 16+ levels above mob. Scales down past 9 levels difference.
	dropMult := 1.0
	mobLevel := proto.Level
	if e != nil && e.level > 0 {
		mobLevel = e.level
	}
	if killer != nil && killer.Kind == KindPlayer && mobLevel > 0 {
		diff := killer.level - mobLevel
		if diff >= 16 {
			return
		} else if diff > 9 {
			dropMult = 1.0 - float64(diff-9)/7.0
			if dropMult <= 0 {
				return
			}
		}
	}

	type dropEntry struct {
		vnum   int
		count  int
		isGold bool
	}
	var toDrop []dropEntry

	// Roll Yang
	if proto.YangMax > 0 {
		diff := proto.YangMax - proto.YangMin
		yang := proto.YangMin
		if diff > 0 {
			yang += z.rng.IntN(diff + 1)
		}
		if dropMult < 1.0 {
			yang = int(float64(yang) * dropMult)
		}
		if yang > 0 {
			toDrop = append(toDrop, dropEntry{vnum: 1, count: yang, isGold: true})
		}
	}

	// Roll item drops
	if proto.DropTable != "" {
		rolled := set.RollDrops(proto.DropTable, z.rng)
		for _, d := range rolled {
			if dropMult < 1.0 && z.rng.Float64() >= dropMult {
				continue
			}
			toDrop = append(toDrop, dropEntry{vnum: d.Vnum, count: d.Count, isGold: d.Vnum == 1})
		}
	}

	if len(toDrop) == 0 {
		return
	}

	at := z.scatterDrops(e.X, e.Y, len(toDrop))
	for i, d := range toDrop {
		name := "Yang"
		isEquip := false
		if !d.isGold {
			name = itemName(set, d.vnum)
			if it := set.Items[d.vnum]; it != nil && it.EquipSlot != "" {
				isEquip = true
			}
		}
		z.wr.CreateDrop(db.GroundDropParams{
			MapID:       z.MapID,
			X:           at[i][0],
			Y:           at[i][1],
			Vnum:        d.vnum,
			Count:       d.count,
			IsGold:      d.isGold,
			TTL:         z.groundTTL,
			RollAffixes: isEquip,
		}, name, uint64(e.Vnum), z.replies)
	}
}

// claimRespawnSlot hands an entity's spawn slot back so tickRespawns can refill
// it. A wave summon owns no slot and must claim none: before Slab.Alloc handed
// out noSpawnSlot by default, a summon's zeroed spawnSlot made it claim
// z.spawns[0] on death and schedule a respawn for a mob it had never met.
func (z *Zone) claimRespawnSlot(e *Entity) {
	switch {
	case e.spawnSlot == noSpawnSlot:
		// Summoned, not spawned. Nothing brings it back.
	case e.spawnSlot >= 0 && e.spawnSlot < len(z.spawns):
		respawn := z.spawns[e.spawnSlot].spawn.RespawnSec
		if respawn <= 0 {
			respawn = 15
		}
		z.spawns[e.spawnSlot].mob = 0
		z.spawns[e.spawnSlot].pending = true
		z.spawns[e.spawnSlot].respawnAt = time.Now().Add(time.Duration(respawn) * time.Second)
	default:
		// Not reachable through any path that exists, and silently indexing
		// would corrupt an unrelated spawn slot rather than say so.
		slog.Error("zone: entity died holding a spawn slot that does not exist",
			"map", z.MapID, "vnum", e.Vnum, "slot", e.spawnSlot, "slots", len(z.spawns))
	}
}

// awardMobAlignment applies Metin2's alignment gain for killing monsters within ±9 levels:
// +2 if mob level >= killer level, +1 if below, capped at AlignmentMax (20,000).
func (z *Zone) awardMobAlignment(killer *Entity, mobLevel int) {
	if killer == nil || killer.Kind != KindPlayer || mobLevel <= 0 {
		return
	}
	diff := mobLevel - killer.level
	if diff >= -9 && diff <= 9 {
		gain := 1
		if mobLevel >= killer.level {
			gain = 2
		}
		if killer.alignment < AlignmentMax {
			killer.alignment += gain
			if killer.alignment > AlignmentMax {
				killer.alignment = AlignmentMax
			}
			z.sendStatus(killer)
		}
	}
}

func (z *Zone) onPlayerDeath(p *Entity, killer *Entity) {
	now := time.Now()
	isDuel := false
	if killer != nil && killer.Kind == KindPlayer {
		isDuel = killer.duelPartnerID == p.ID && p.duelPartnerID == killer.ID && now.Before(killer.duelExpireAt)
		if isDuel {
			z.broadcastAround(p, &protocol.DuelEnd{WinnerID: uint32(killer.ID), LoserID: uint32(p.ID)}, 0)
			killer.duelPartnerID = 0
			killer.duelExpireAt = time.Time{}
			p.duelPartnerID = 0
			p.duelExpireAt = time.Time{}
			z.broadcastAround(p, &protocol.ChatBroadcast{
				Type:       uint8(protocol.ChatTypeNotice),
				SenderName: "System",
				Message:    fmt.Sprintf("%s has defeated %s in a duel!", killer.Name, p.Name),
			}, 0)
		} else {
			// Enemy-empire kill: +100 alignment retained as a design choice for 3-kingdom empire warfare.
			isEnemyEmpire := killer.empire > 0 && p.empire > 0 && killer.empire != p.empire
			if isEnemyEmpire {
				killer.alignment += 100
				if killer.alignment > 20000 {
					killer.alignment = 20000
				}
				z.sendStatus(killer)
			} else if killer.pkMode == int(protocol.PKModeFree) {
				killer.alignment -= 2000
				if killer.alignment < -20000 {
					killer.alignment = -20000
				}
				z.sendStatus(killer)
			}
		}
	}

	// Metin2 progression rule (P7): Death costs 3% of the next level's requirement, capped at 800,000.
	// Duels are exempt.
	if !isDuel && p.level < z.data.Current().MaxLevel() {
		req := int64(z.data.Current().ExpToNext(p.level))
		if req > 0 {
			penalty := int64(float64(req) * 0.03)
			if penalty > 800000 {
				penalty = 800000
			}
			p.exp -= penalty
			if p.exp < 0 {
				p.exp = 0
			}
			p.pearlsAwarded = int((p.exp * 4) / req)
			if p.pearlsAwarded > 3 {
				p.pearlsAwarded = 3
			}
			z.sendStatus(p)
		}
	}

	z.broadcastAround(p, &protocol.Die{ID: uint32(p.ID)}, 0)
	z.saveProgressOpt(p, true)
	if killer != nil && killer.Kind == KindPlayer {
		z.saveProgressOpt(killer, true)
	}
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

	// The type is attacker-controlled; a value the schema does not name is
	// refused outright rather than treated as "here".
	if _, ok := protocol.RespawnTypeName[c.Type]; !ok {
		return
	}

	p.HP = p.MaxHP / 2
	if p.HP < 1 {
		p.HP = 1
	}
	p.sp = p.maxSP / 2

	if c.Type == protocol.RespawnTypeTown {
		p.X, p.Y = z.coll.SpawnX, z.coll.SpawnY
	} else {
		// Restart Here: 5 seconds of invisibility
		p.invisibleUntil = time.Now().Add(5 * time.Second)
	}

	p.moveBudget = PlayerMoveSpeed * MoveBudgetSeconds
	z.checkpoint(p)

	// Send MoveCorrect before broadcast to snap the client to the right place immediately
	if p.conn != nil {
		p.conn.Send(&protocol.MoveCorrect{Seq: p.lastMoveSeq, X: p.X, Y: p.Y})
	}
	// Broadcast movement so everyone sees them at the new location
	z.moveEntity(p, &protocol.EntityMove{ID: uint32(p.ID), X: p.X, Y: p.Y, Yaw: p.Yaw})

	// The revive itself: HP back above zero, to the player and to observers,
	// whose copy of this entity is still lying on the ground.
	z.broadcastAround(p, vitalsPacketFor(p), 0)

	if !p.invisibleUntil.IsZero() {
		// Exclude the player themselves. The grace period is meant to hide them
		// from everyone else; a client whose own character vanishes on respawn
		// and only comes back when they walk reads as a broken revive, not as
		// protection. Clearing invisibility still reaches them, harmlessly.
		z.broadcastAround(p, &protocol.SetInvisible{ID: uint32(p.ID), Invisible: true}, p.ID)
	}
}

// ---------------------------------------------------------------- progression

// awardExp credits a kill to whoever landed the killing blow and applies any
// level-up on the spot. Exp is progress within the current level, Metin2
// style, so one large award can cross several rows. A level-up restores HP and
// SP to full, grants status points and is written through the critical queue
// at once -- position may be lossy, a level may not.
const PartyShareDistance = 35.0

func (z *Zone) awardMobExp(killer *Entity, mob *Entity, proto *gamedata.Mob) {
	if killer == nil || killer.Kind != KindPlayer || proto.Exp <= 0 {
		return
	}
	baseExp := int64(proto.Exp)
	amount := baseExp
	mobLevel := proto.Level
	if mob != nil && mob.level > 0 {
		mobLevel = mob.level
	}
	if mobLevel > 0 {
		if killer.level > mobLevel {
			diff := killer.level - mobLevel
			switch {
			case diff >= 15:
				amount = int64(float64(baseExp) * 0.01)
			case diff >= 10:
				amount = int64(float64(baseExp) * 0.50)
			case diff >= 7:
				amount = int64(float64(baseExp) * 0.85)
			default:
				amount = baseExp
			}
		} else if mobLevel > killer.level {
			diff := mobLevel - killer.level
			if diff >= 15 {
				amount = int64(float64(baseExp) * 1.30)
			} else {
				amount = baseExp
			}
		}
		if baseExp > 0 && amount <= 0 {
			amount = 1
		}
		// Cap single kill award at 20% of level requirement
		set := z.data.Current()
		req := set.ExpToNext(killer.level)
		if req > 0 {
			cap20 := int64(float64(req) * 0.20)
			if cap20 > 0 && amount > cap20 {
				amount = cap20
			}
		}
	}
	z.awardExp(killer, amount)
}

func (z *Zone) awardExp(killer *Entity, amount int64) {
	if killer == nil || killer.Kind != KindPlayer || amount <= 0 {
		return
	}
	if killer.partyID == 0 {
		z.applyExp(killer, amount)
		return
	}

	var members []*Entity
	for _, id := range z.byConn {
		other := z.slab.Get(id)
		if other != nil && other.Kind == KindPlayer && other.partyID == killer.partyID && other.HP > 0 {
			if dist2D(killer.X, killer.Y, other.X, other.Y) <= PartyShareDistance {
				members = append(members, other)
			}
		}
	}
	if len(members) <= 1 {
		z.applyExp(killer, amount)
		return
	}

	// Metin2 party EXP bonus: +12% per additional member
	bonus := 1.0 + float64(len(members)-1)*0.12
	totalExp := int64(float64(amount) * bonus)
	share := totalExp / int64(len(members))
	if share <= 0 {
		share = 1
	}
	for _, m := range members {
		z.applyExp(m, share)
	}
}

func (z *Zone) applyExp(p *Entity, amount int64) {
	if p == nil || p.Kind != KindPlayer || amount <= 0 {
		return
	}
	set := z.data.Current()
	if p.level >= set.MaxLevel() {
		return // exp at the cap is discarded, and stays 0
	}
	p.exp += amount
	if p.conn != nil {
		p.conn.Send(&protocol.ExpGain{Amount: uint32(amount), Total: uint64(p.exp)})
	}

	levelled := false
	for p.level < set.MaxLevel() {
		req := set.ExpToNext(p.level)
		if req <= 0 {
			break
		}

		// Pearls timing: status points on ball 1/2/3, level + skill point on ball 4
		currentBalls := int((p.exp * 4) / req)
		if currentBalls > 3 {
			currentBalls = 3
		}
		if currentBalls > p.pearlsAwarded {
			pts := currentBalls - p.pearlsAwarded
			p.statusPoints += pts
			p.pearlsAwarded = currentBalls
		}

		if p.exp < req {
			break
		}

		p.exp -= req
		p.level++
		p.pearlsAwarded = 0
		if p.level >= 5 {
			p.skillPoints++
		}
		levelled = true
	}

	if levelled {
		if p.level >= set.MaxLevel() {
			p.exp = 0
			p.pearlsAwarded = 0
		} else {
			req := set.ExpToNext(p.level)
			if req > 0 {
				currentBalls := int((p.exp * 4) / req)
				if currentBalls > 3 {
					currentBalls = 3
				}
				if currentBalls > p.pearlsAwarded {
					pts := currentBalls - p.pearlsAwarded
					p.statusPoints += pts
					p.pearlsAwarded = currentBalls
				}
			}
		}
		z.recomputeStats(p)
		p.HP, p.sp = p.MaxHP, p.maxSP
		// One packet with the final level: observers play one effect however
		// many rows a single kill crossed.
		z.broadcastAround(p, &protocol.LevelUp{ID: uint32(p.ID), Level: uint16(p.level)}, 0)
		z.broadcastAround(p, vitalsPacketFor(p), 0)
		if p.conn != nil {
			p.conn.Send(&protocol.SkillList{
				Job:         uint8(p.job),
				SkillPoints: uint16(p.skillPoints),
				Skills:      p.skillInfos(),
			})
		}
		z.saveProgress(p)
		slog.Info("level up", "map", z.MapID, "char", p.Name, "level", p.level)
	}
	z.sendStatus(p)
}

// onAllocStatPoint spends one status point. This is the first packet that
// mutates a persistent character attribute from a client request while in the
// world, and the whole guard is that statusPoints > 0 is checked here, on the
// zone goroutine, before it is decremented: a client that sends twice spends
// twice, which is what it asked for. Allocating while dead is allowed -- it
// raises a ceiling, not the HP under it.
func (z *Zone) onAllocStatPoint(c CmdAllocStatPoint) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	p := z.slab.Get(id)
	if p == nil || p.Kind != KindPlayer {
		return
	}
	var stat *int
	switch c.Stat {
	case protocol.StatTypeST:
		stat = &p.st
	case protocol.StatTypeHT:
		stat = &p.ht
	case protocol.StatTypeDX:
		stat = &p.dx
	case protocol.StatTypeIQ:
		stat = &p.iq
	default:
		// The value is attacker-controlled; anything the schema does not name
		// is refused rather than mapped onto something.
		z.refuse(p, 20, "no such stat")
		return
	}
	if p.statusPoints <= 0 {
		z.refuse(p, 21, "no status points to spend")
		return
	}
	if *stat >= z.data.Current().MaxStatValue {
		z.refuse(p, 22, "that stat is at its cap")
		return
	}
	p.statusPoints--
	*stat++
	z.recomputeStats(p)
	z.saveProgress(p)
	z.sendStatus(p)
	// HT and IQ move a maximum everyone can see on the health bar.
	if c.Stat == protocol.StatTypeHT || c.Stat == protocol.StatTypeIQ {
		z.broadcastAround(p, vitalsPacketFor(p), 0)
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

	set := z.data.Current()
	proto := set.Items[drop.Vnum]
	width := 1
	height := 1
	stackable := false
	if proto != nil {
		if proto.Width > 0 {
			width = proto.Width
		}
		if proto.Height > 0 {
			height = proto.Height
		}
		stackable = proto.Stackable
	}

	targetSlot := -1
	if drop.Vnum != 1 && !drop.isGold {
		alreadyHolding := false
		if stackable {
			for _, it := range player.inventory {
				if it.Window == db.WindowInventory && it.Vnum == drop.Vnum {
					alreadyHolding = true
					break
				}
			}
		}
		if !alreadyHolding {
			var fit bool
			targetSlot, fit = player.FindFreeSlot(width, height)
			if !fit {
				player.conn.Send(&protocol.ServerError{Code: 4, Message: "inventory is full"})
				return
			}
		}
	}

	drop.claimed = true
	player.pendingPickups[drop.groundID] = true

	z.wr.Pickup(drop.groundID, player.charID, player.connID, uint32(drop.ID), drop.Name,
		targetSlot, stackable, z.replies)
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
	case persist.ProgressResult:
		z.onProgressRefused(r)
	case persist.MoveResult:
		z.onMoveCommitted(r)
	case persist.ShopBuyResult:
		z.onShopBuyCommitted(r)
	case persist.ShopSellResult:
		z.onShopSellCommitted(r)
	case persist.RefineResult:
		z.onRefineCommitted(r)
	case persist.SocketResult:
		z.onSocketCommitted(r)
	case persist.AllocSkillPointResult:
		if r.Err != nil {
			slog.Warn("zone: alloc skill point persist failed", "char_id", r.CharID, "err", r.Err)
		}
	case persist.SetJobResult:
		if r.Err != nil {
			slog.Warn("zone: set job persist failed", "char_id", r.CharID, "err", r.Err)
		}
	case persist.SaveSkillResult:
		if r.Err != nil {
			slog.Warn("zone: save skill persist failed", "char_id", r.CharID, "err", r.Err)
		}
	case persist.CompleteQuestResult:
		z.onCompleteQuestCommitted(r)
	}
}

func (z *Zone) onDropCommitted(r persist.DropResult) {
	if r.Err != nil {
		slog.Error("zone: drop transaction failed", "map", z.MapID, "err", r.Err)
		return
	}
	e := z.spawnGroundEntity(r.Ground.GroundID, r.Ground.InstanceID, r.Ground.Vnum,
		r.Ground.Count, r.Name, r.Ground.X, r.Ground.Y, r.Ground.ExpiresAt, r.Ground.IsGold)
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

	if r.IsGold {
		player.gold = r.NewGold
		if player.conn != nil {
			player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
		}
		return
	}

	set := z.data.Current()
	proto := set.Items[r.Item.Vnum]
	width := 1
	if proto != nil && proto.Width > 0 {
		width = proto.Width
	}
	height := 1
	if proto != nil && proto.Height > 0 {
		height = proto.Height
	}

	// A stackable pickup comes back as the stack it merged into, which is
	// already in the mirror: update it rather than listing the same instance
	// twice.
	merged := false
	for i := range player.inventory {
		if player.inventory[i].InstanceID == r.Item.InstanceID {
			player.inventory[i].Count = r.Item.Count
			player.inventory[i].Slot = r.Item.Slot
			merged = true
			break
		}
	}
	if !merged {
		entry := InventoryEntry{
			InstanceID:  r.Item.InstanceID,
			Vnum:        r.Item.Vnum,
			Count:       r.Item.Count,
			Window:      r.Item.Window,
			Slot:        r.Item.Slot,
			RefineLevel: r.Item.RefineLevel,
			Sockets:     r.Item.Sockets,
			Attrs:       r.Item.Attrs,
			Width:       width,
			Height:      height,
		}
		player.inventory = append(player.inventory, entry)
		player.MarkGrid(r.Item.Slot, width, height, r.Item.InstanceID)
	}
	if player.conn != nil {
		player.conn.Send(&protocol.ItemAdd{
			Window:      uint8(r.Item.Window),
			Slot:        uint16(r.Item.Slot),
			InstanceID:  uint64(r.Item.InstanceID),
			Vnum:        uint32(r.Item.Vnum),
			Count:       uint32(r.Item.Count),
			Name:        r.Name,
			RefineLevel: uint8(r.Item.RefineLevel),
			Width:       uint8(width),
			Height:      uint8(height),
			Socket0:     uint32(r.Item.Sockets[0]),
			Socket1:     uint32(r.Item.Sockets[1]),
			Socket2:     uint32(r.Item.Sockets[2]),
			AttrType0:   r.Item.Attrs[0].Type,
			AttrVal0:    r.Item.Attrs[0].Value,
			AttrType1:   r.Item.Attrs[1].Type,
			AttrVal1:    r.Item.Attrs[1].Value,
			AttrType2:   r.Item.Attrs[2].Type,
			AttrVal2:    r.Item.Attrs[2].Value,
			AttrType3:   r.Item.Attrs[3].Type,
			AttrVal3:    r.Item.Attrs[3].Value,
			AttrType4:   r.Item.Attrs[4].Type,
			AttrVal4:    r.Item.Attrs[4].Value,
		})
	}
}

// refreshWeapon re-derives the attack numbers and tells everyone who can see this
// player so their attack animation switches without a respawn.
func (z *Zone) refreshWeapon(player *Entity) {
	set := z.data.Current()
	vnum, next := 0, WeaponUnarmed
	if player.equipment[EquipSlotWeapon] != nil {
		if item := set.Items[player.equipment[EquipSlotWeapon].Vnum]; item != nil {
			vnum, next = item.Vnum, ParseWeaponType(item.WeaponType)
		}
	}
	if vnum == player.weaponVnum {
		return
	}
	typeChanged := next != player.Weapon
	player.weaponVnum, player.Weapon = vnum, next
	z.recomputeStats(player)
	z.sendStatus(player)
	if !typeChanged {
		return
	}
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

// expireGroundItems despawns the drops collected during the tick walk and has
// the rows deleted. The entity goes first: the despawn is what a player sees,
// and it must not wait on a database round trip.
func (z *Zone) expireGroundItems() {
	for _, id := range z.deadBuf {
		e := z.slab.Get(id)
		if e == nil || e.Kind != KindGround {
			continue
		}
		groundID := e.groundID
		z.removeGroundEntity(e)
		z.wr.RemoveGroundItem(groundID)
	}
}

func (z *Zone) removeGroundEntity(e *Entity) {
	z.broadcastAround(e, despawnPacketFor(e), 0)
	z.grid.Remove(e.cellIdx, e.ID)
	z.slab.Free(e.ID)
}

// ---------------------------------------------------------------- spawning

func (z *Zone) spawnGroundEntity(groundID, instanceID int64, vnum, count int,
	name string, x, y float32, expiresAt time.Time, isGold bool) *Entity {

	e := z.slab.Alloc()
	if e == nil {
		return nil
	}
	// A hydrated drop keeps the deadline it was created with rather than getting
	// a fresh lease, or a restart would be a way to keep items alive forever.
	e.expiresAt = expiresAt
	e.Kind = KindGround
	e.Vnum = vnum
	e.Name = name
	e.count = count
	e.groundID = groundID
	e.instanceID = instanceID
	e.isGold = isGold || (vnum == 1)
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
		z.spawnFromSlot(i)
	}
}

// spawnFromSlot places one spawn slot's entity at a random walkable point inside
// its region. Rejecting blocked positions matters: content authors will
// eventually draw a region across the river, and a mob embedded in terrain is
// hard to diagnose. A metin stone is placed by a zero-area region, so the same
// loop simply succeeds or fails on its first try.
func (z *Zone) spawnFromSlot(slotIdx int) {
	slot := &z.spawns[slotIdx]
	set := z.data.Current()

	// If this spawn refers to an NPC
	if npc, okNPC := set.NPCs[slot.spawn.MobVnum]; okNPC {
		r := slot.spawn.Region
		x := (r.MinX + r.MaxX) / 2
		y := (r.MinY + r.MaxY) / 2
		if !z.coll.Walkable(x, y) {
			for try := 0; try < maxSpawnPlacementTries; try++ {
				rx := r.MinX + z.rng.Float32()*(r.MaxX-r.MinX)
				ry := r.MinY + z.rng.Float32()*(r.MaxY-r.MinY)
				if z.coll.Walkable(rx, ry) {
					x, y = rx, ry
					break
				}
			}
		}
		e := z.slab.Alloc()
		if e == nil {
			slog.Warn("zone: slab full, cannot spawn npc", "map", z.MapID)
			return
		}
		e.Kind = KindNPC
		e.Vnum = npc.Vnum
		e.Name = npc.Name
		e.npcID = npc.Vnum
		e.HP, e.MaxHP = 1, 1
		e.X, e.Y = x, y
		e.homeX, e.homeY = x, y
		e.spawnSlot = slotIdx
		e.cellIdx = z.grid.CellAt(x, y)
		z.grid.Add(e.cellIdx, e.ID)
		slot.mob = e.ID
		z.broadcastAround(e, spawnPacketFor(e), 0)
		return
	}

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
	// A stone and a mob differ on the wire only by this byte, which is what the
	// client draws from. Everything else about them is the same proto.
	e.Kind = KindMob
	if proto.Rank == gamedata.RankMetin {
		e.Kind = KindMetin
	}
	e.Vnum = proto.Vnum
	e.Name = proto.Name
	e.Weapon = ParseWeaponType(proto.WeaponType)
	e.HP, e.MaxHP = proto.MaxHP, proto.MaxHP
	e.level = proto.Level
	e.mobType = proto.Type
	e.X, e.Y = x, y
	e.homeX, e.homeY = x, y
	e.state = MobIdle
	e.spawnSlot = slotIdx
	e.cellIdx = z.grid.CellAt(x, y)
	z.grid.Add(e.cellIdx, e.ID)
	slot.mob = e.ID

	z.broadcastAround(e, spawnPacketFor(e), 0)
}

// ---------------------------------------------------------------- skills (Phase 5)

// targetsInRadius finds all damageable entities within radius of (cx, cy).
// GuaranteedVisionRadius (8.0) bounds this query per Invariant 3.
func (z *Zone) targetsInRadius(cx, cy, radius float32, exclude EntityID) []EntityID {
	if radius > gamedata.MaxSkillRadius {
		radius = gamedata.MaxSkillRadius
	}
	cell := z.grid.CellAt(cx, cy)
	z.cellsA = z.grid.Neighbourhood(cell, z.cellsA)
	r2 := radius * radius

	var victims []EntityID
	attacker := z.slab.Get(exclude)
	z.grid.ForEach(z.cellsA, func(id EntityID) {
		if id == exclude {
			return
		}
		target := z.slab.Get(id)
		if target == nil || target.HP <= 0 {
			return
		}
		if z.coll.IsSafezone(target.X, target.Y) {
			return
		}
		dx := target.X - cx
		dy := target.Y - cy
		if dx*dx+dy*dy > r2 {
			return
		}
		if target.Kind == KindMob || target.Kind == KindMetin {
			victims = append(victims, id)
			return
		}
		if target.Kind == KindPlayer && attacker != nil && z.canAttackPvP(attacker, target) {
			victims = append(victims, id)
			return
		}
	})
	return victims
}

func (z *Zone) applySkillDamageToVictims(attacker *Entity, victims []EntityID, proto *gamedata.Skill, skillLevel, statVal int) {
	set := z.data.Current()
	skillBaseDmg := proto.CalcDamage(skillLevel, statVal)
	for _, vid := range victims {
		target := z.slab.Get(vid)
		if target == nil || target.HP <= 0 {
			continue
		}
		def := 0
		if mobProto, ok := set.Mobs[target.Vnum]; ok {
			def = mobProto.Defense
		} else if target.Kind == KindPlayer {
			def = target.stats.Defense
		}
		spread := attacker.stats.AttackMax - attacker.stats.AttackMin
		bonus := 0
		if spread > 0 {
			bonus = z.rng.IntN(spread + 1)
		}

		var flags uint8
		piercing := attacker.stats.PierceChance > 0 && z.rng.IntN(100) < attacker.stats.PierceChance
		critical := attacker.stats.CritChance > 0 && z.rng.IntN(100) < attacker.stats.CritChance

		raw := skillBaseDmg + attacker.stats.AttackMin + bonus
		dmg := 0
		if piercing {
			flags |= uint8(protocol.DamageFlagPiercing)
			dmg = raw
		} else {
			dmg = raw - def
		}
		if dmg < 1 {
			dmg = 1
		}
		if critical {
			flags |= uint8(protocol.DamageFlagCritical)
			dmg *= 2
		}

		dmg = z.calcCategoryAndElementalDamage(attacker, target, dmg, set)
		z.applyDamage(attacker, target, dmg, flags)
	}
}

func (z *Zone) onSelectJob(c CmdSelectJob) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	p := z.slab.Get(id)
	if p == nil || p.Kind != KindPlayer {
		return
	}
	if p.level < 5 || p.job != 0 {
		return
	}
	playerClass := int(ClassOf(p.Vnum))
	rawJob := int(c.Job)
	var tree int
	if rawJob >= 1 && rawJob <= 2 {
		tree = rawJob
	} else if rawJob >= 1 && rawJob <= gamedata.ClassCount*2 && (rawJob-1)/2 == playerClass {
		tree = ((rawJob - 1) % 2) + 1
	} else {
		return
	}

	// Check proximity to skill teacher if any teachers exist on the zone.
	hasTeachers := false
	teacherInRange := false
	set := z.data.Current()
	z.slab.Each(func(ent *Entity) {
		if ent.Kind == KindNPC {
			if npcProto := set.NPCs[ent.Vnum]; npcProto != nil && npcProto.Type == "skill_teacher" {
				hasTeachers = true
				if npcProto.TeachingClass == playerClass+1 && npcProto.TeachingSubJob == tree {
					if dist2D(p.X, p.Y, ent.X, ent.Y) <= 10.0 {
						teacherInRange = true
					}
				}
			}
		}
	})
	if hasTeachers && !teacherInRange {
		z.refuse(p, 48, "too far away from skill teacher")
		return
	}

	p.job = tree
	skills := set.SkillsForClassTree(playerClass, tree)
	var vnums []int
	for _, sk := range skills {
		vnums = append(vnums, sk.Vnum)
		if _, exists := p.skills[sk.Vnum]; !exists {
			p.skills[sk.Vnum] = &SkillEntry{Vnum: sk.Vnum, Level: 0, Mastery: 0}
		}
	}

	z.wr.SetCharacterJob(p.charID, p.connID, p.job, vnums, z.replies)
	if p.conn != nil {
		p.conn.Send(&protocol.SkillList{
			Job:         uint8(p.job),
			SkillPoints: uint16(p.skillPoints),
			Skills:      p.skillInfos(),
		})
	}
}

func (z *Zone) onAllocSkillPoint(c CmdAllocSkillPoint) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	p := z.slab.Get(id)
	if p == nil || p.Kind != KindPlayer {
		return
	}
	if p.skillPoints <= 0 {
		return
	}
	sk, ok := p.skills[int(c.SkillVnum)]
	if !ok {
		return
	}
	if sk.Mastery > 0 || sk.Level >= 20 {
		return
	}

	p.skillPoints--
	newLevel := sk.Level + 1
	newMastery := sk.Mastery
	if newLevel >= 20 {
		newMastery = 1
		newLevel = 1
	}
	sk.Level = newLevel
	sk.Mastery = newMastery

	z.wr.AllocSkillPoint(p.charID, p.connID, int(c.SkillVnum), newLevel, newMastery, z.replies)
	if p.conn != nil {
		p.conn.Send(&protocol.SkillUpdate{
			SkillPoints: uint16(p.skillPoints),
			SkillVnum:   c.SkillVnum,
			Level:       uint8(newLevel),
			Mastery:     uint8(newMastery),
		})
	}
}

func (z *Zone) onSkillUse(c CmdSkillUse) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	p := z.slab.Get(id)
	if p == nil || p.Kind != KindPlayer || p.HP <= 0 {
		return
	}
	if z.coll.IsSafezone(p.X, p.Y) {
		return
	}

	skEntry, ok := p.skills[int(c.SkillVnum)]
	if !ok || (skEntry.Level == 0 && skEntry.Mastery == 0) {
		return
	}
	proto := z.data.Current().Skill(int(c.SkillVnum))
	if proto == nil {
		return
	}

	now := time.Now()
	if exp, onCD := p.cooldowns[int(c.SkillVnum)]; onCD && now.Before(exp) {
		return
	}

	spCost := proto.SPCost(skEntry.Level)
	if p.sp < spCost {
		return
	}

	p.sp -= spCost
	z.broadcastAround(p, vitalsPacketFor(p), 0)

	cdMs := proto.CooldownMs
	if p.stats.CastingSpeed > 0 {
		cdMs = cdMs * 100 / p.stats.CastingSpeed
	}
	p.cooldowns[int(c.SkillVnum)] = now.Add(time.Duration(cdMs) * time.Millisecond)
	if p.conn != nil {
		p.conn.Send(&protocol.CooldownSet{
			SkillVnum:  c.SkillVnum,
			CooldownMs: uint32(cdMs),
		})
	}

	if !p.invisibleUntil.IsZero() {
		p.invisibleUntil = time.Time{}
		z.broadcastAround(p, &protocol.SetInvisible{ID: uint32(p.ID), Invisible: false}, 0)
	}

	statVal := p.st
	switch proto.StatScaling {
	case "ht":
		statVal = p.ht
	case "dx":
		statVal = p.dx
	case "iq":
		statVal = p.iq
	}

	switch proto.Type {
	case "buff":
		val := proto.BuffValue + skEntry.Level*2
		if proto.BuffStat == "heal" {
			p.HP += val
			if p.HP > p.MaxHP {
				p.HP = p.MaxHP
			}
			z.broadcastAround(p, vitalsPacketFor(p), 0)
		} else {
			p.activeBuffs[proto.BuffStat] = ActiveBuff{
				SkillVnum: proto.Vnum,
				Stat:      proto.BuffStat,
				Value:     val,
				ExpiresAt: now.Add(time.Duration(proto.BuffDurationSec) * time.Second),
			}
			z.recomputeStats(p)
		}
		z.broadcastAround(p, &protocol.SkillEffect{
			AttackerID: uint32(p.ID),
			SkillVnum:  c.SkillVnum,
			TargetID:   uint32(p.ID),
			X:          p.X,
			Y:          p.Y,
		}, 0)

	case "self_aoe":
		radius := proto.Radius
		victims := z.targetsInRadius(p.X, p.Y, radius, p.ID)
		z.broadcastAround(p, &protocol.SkillEffect{
			AttackerID: uint32(p.ID),
			SkillVnum:  c.SkillVnum,
			TargetID:   0,
			X:          p.X,
			Y:          p.Y,
		}, 0)
		z.applySkillDamageToVictims(p, victims, proto, skEntry.Level, statVal)

	case "target":
		target := z.slab.Get(EntityID(c.TargetID))
		if target == nil || target.HP <= 0 {
			return
		}
		if dist2D(p.X, p.Y, target.X, target.Y) > proto.Range {
			return
		}
		if z.coll.IsSafezone(target.X, target.Y) {
			return
		}
		z.broadcastAround(p, &protocol.SkillEffect{
			AttackerID: uint32(p.ID),
			SkillVnum:  c.SkillVnum,
			TargetID:   c.TargetID,
			X:          target.X,
			Y:          target.Y,
		}, 0)
		if proto.Radius > 0 {
			victims := z.targetsInRadius(target.X, target.Y, proto.Radius, p.ID)
			z.applySkillDamageToVictims(p, victims, proto, skEntry.Level, statVal)
		} else {
			z.applySkillDamageToVictims(p, []EntityID{target.ID}, proto, skEntry.Level, statVal)
		}

	case "aoe":
		if dist2D(p.X, p.Y, c.X, c.Y) > proto.Range {
			return
		}
		radius := proto.Radius
		victims := z.targetsInRadius(c.X, c.Y, radius, p.ID)
		z.broadcastAround(p, &protocol.SkillEffect{
			AttackerID: uint32(p.ID),
			SkillVnum:  c.SkillVnum,
			TargetID:   0,
			X:          c.X,
			Y:          c.Y,
		}, 0)
		z.applySkillDamageToVictims(p, victims, proto, skEntry.Level, statVal)
	}
}

// ---------------------------------------------------------------- Phase 8: PvP & Empires

func (z *Zone) onSetPKMode(c CmdSetPKMode) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	p := z.slab.Get(id)
	if p == nil || p.Kind != KindPlayer || p.HP <= 0 {
		return
	}
	if c.PKMode > uint8(protocol.PKModeRevenge) {
		return
	}
	if c.PKMode == uint8(protocol.PKModeFree) && p.level < 15 {
		z.refuse(p, 41, "Beginner protection: Free PK mode requires level 15")
		return
	}
	p.pkMode = int(c.PKMode)
	z.broadcastAround(p, &protocol.PKModeChanged{CharID: uint64(p.charID), PkMode: c.PKMode}, 0)
	z.sendStatus(p)
}

func (z *Zone) onDuelRequest(c CmdDuelRequest) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	requester := z.slab.Get(id)
	if requester == nil || requester.Kind != KindPlayer || requester.HP <= 0 {
		return
	}
	target := z.slab.Get(EntityID(c.TargetID))
	if target == nil || target.Kind != KindPlayer || target.HP <= 0 || target.ID == requester.ID {
		z.refuse(requester, 42, "invalid duel target")
		return
	}
	if z.coll.IsSafezone(requester.X, requester.Y) || z.coll.IsSafezone(target.X, target.Y) {
		z.refuse(requester, 43, "cannot duel inside a safezone")
		return
	}
	if dist2D(requester.X, requester.Y, target.X, target.Y) > 15.0 {
		z.refuse(requester, 44, "target is too far away")
		return
	}
	now := time.Now()
	if requester.duelPartnerID != 0 && now.Before(requester.duelExpireAt) {
		z.refuse(requester, 45, "you are already in a duel")
		return
	}
	if target.duelPartnerID != 0 && now.Before(target.duelExpireAt) {
		z.refuse(requester, 46, "target is already in a duel")
		return
	}
	if target.conn != nil {
		target.conn.Send(&protocol.DuelRequestNotice{
			RequesterID:   uint32(requester.ID),
			RequesterName: requester.Name,
		})
	}
}

func (z *Zone) onDuelResponse(c CmdDuelResponse) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	responder := z.slab.Get(id)
	if responder == nil || responder.Kind != KindPlayer || responder.HP <= 0 {
		return
	}
	requester := z.slab.Get(EntityID(c.RequesterID))
	if requester == nil || requester.Kind != KindPlayer || requester.HP <= 0 {
		z.refuse(responder, 47, "duel requester no longer available")
		return
	}
	if !c.Accept {
		z.refuse(requester, 48, responder.Name+" declined the duel")
		return
	}
	if z.coll.IsSafezone(responder.X, responder.Y) || z.coll.IsSafezone(requester.X, requester.Y) {
		z.refuse(responder, 43, "cannot duel inside a safezone")
		return
	}
	if dist2D(responder.X, responder.Y, requester.X, requester.Y) > 15.0 {
		z.refuse(responder, 44, "target is too far away")
		return
	}
	expire := time.Now().Add(5 * time.Minute)
	requester.duelPartnerID = responder.ID
	requester.duelExpireAt = expire
	responder.duelPartnerID = requester.ID
	responder.duelExpireAt = expire

	if requester.conn != nil {
		requester.conn.Send(&protocol.DuelStart{PartnerID: uint32(responder.ID), PartnerName: responder.Name})
	}
	if responder.conn != nil {
		responder.conn.Send(&protocol.DuelStart{PartnerID: uint32(requester.ID), PartnerName: requester.Name})
	}
	z.broadcastAround(responder, &protocol.ChatBroadcast{
		Type:       uint8(protocol.ChatTypeNotice),
		SenderName: "System",
		Message:    fmt.Sprintf("Duel between %s and %s has begun!", requester.Name, responder.Name),
	}, 0)
}
