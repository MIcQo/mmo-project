package world

import (
	"testing"

	"mmo/server/internal/protocol"
)

// TestPvPBetweenOpposingEmpires verifies that players of opposing empires outside
// a safezone can damage each other.
func TestPvPBetweenOpposingEmpires(t *testing.T) {
	z := newTestZone(t)
	// Place two players outside safezone: Shinsoo (1) and Chunjo (2)
	p1 := z.addPlayer(20, 20)
	p1.empire = int(protocol.EmpireTypeShinsoo)
	p1.level = 20

	p2 := z.addPlayer(20.5, 20)
	p2.empire = int(protocol.EmpireTypeChunjo)
	p2.level = 20

	if !z.canAttackPvP(p1, p2) {
		t.Fatal("opposing empires outside safezone should be attackable")
	}

	startHP := p2.HP
	z.attackFrom(p1)

	if p2.HP >= startHP {
		t.Fatalf("p2 was not damaged by enemy empire: start %d, current %d", startHP, p2.HP)
	}
}

// TestPvPInSafezoneBlocked verifies that even opposing empire players or Free PK mode
// players cannot attack or be damaged in a safezone.
func TestPvPInSafezoneBlocked(t *testing.T) {
	z := newTestZone(t)
	z.coll.SetAttr(20, 20, AttrSafezone)
	z.coll.SetAttr(21, 20, AttrSafezone)

	p1 := z.addPlayer(20, 20)
	p1.empire = int(protocol.EmpireTypeShinsoo)
	p1.pkMode = int(protocol.PKModeFree)
	p1.level = 30

	p2 := z.addPlayer(20.5, 20)
	p2.empire = int(protocol.EmpireTypeChunjo)
	p2.level = 30

	if z.canAttackPvP(p1, p2) {
		t.Fatal("players in safezone must not be attackable")
	}

	startHP := p2.HP
	z.attackFrom(p1)

	if p2.HP != startHP {
		t.Fatalf("p2 took damage inside a safezone: %d -> %d", startHP, p2.HP)
	}
}

// TestPvPBeginnerProtection verifies that same-empire characters under level 15
// cannot be attacked in Free PK mode, and setting Free PK mode under 15 is refused.
func TestPvPBeginnerProtection(t *testing.T) {
	z := newTestZone(t)
	p1 := z.addPlayer(20, 20)
	p1.empire = int(protocol.EmpireTypeShinsoo)
	p1.level = 10
	p1.pkMode = int(protocol.PKModeFree) // even if somehow set

	p2 := z.addPlayer(20.5, 20)
	p2.empire = int(protocol.EmpireTypeShinsoo)
	p2.level = 10

	if z.canAttackPvP(p1, p2) {
		t.Fatal("beginner protection must block same-empire PvP under level 15")
	}

	// Verify setting PK mode to Free is refused under level 15
	p1.pkMode = int(protocol.PKModePeace)
	z.onSetPKMode(CmdSetPKMode{ConnID: p1.connID, PKMode: uint8(protocol.PKModeFree)})
	if p1.pkMode == int(protocol.PKModeFree) {
		t.Fatal("onSetPKMode should refuse Free PK mode for level < 15")
	}
}

// TestPvPFreeModeLevel15 verifies that players >= level 15 can engage in Free PK mode,
// which flags the attacker aggressive and deducts alignment.
func TestPvPFreeModeLevel15(t *testing.T) {
	z := newTestZone(t)
	p1 := z.addPlayer(20, 20)
	p1.empire = int(protocol.EmpireTypeShinsoo)
	p1.level = 15
	p1.alignment = 1000

	p2 := z.addPlayer(20.5, 20)
	p2.empire = int(protocol.EmpireTypeShinsoo)
	p2.level = 15

	z.onSetPKMode(CmdSetPKMode{ConnID: p1.connID, PKMode: uint8(protocol.PKModeFree)})
	if p1.pkMode != int(protocol.PKModeFree) {
		t.Fatal("level 15 player should be allowed to set Free PK mode")
	}

	if !z.canAttackPvP(p1, p2) {
		t.Fatal("same empire >= 15 in Free mode should be attackable")
	}

	startHP := p2.HP
	z.attackFrom(p1)

	if p2.HP >= startHP {
		t.Fatalf("p2 took no damage from Free PK mode: %d -> %d", startHP, p2.HP)
	}
	if p1.alignment != 1000 {
		t.Fatalf("p1 alignment should not decrease on hit (only on kill), got %d", p1.alignment)
	}
	if p1.pvpFlagUntil.IsZero() {
		t.Fatal("p1 should have aggressive PvP flag set after attacking friendly player")
	}

	// Now kill p2: alignment drops by -2000 in a single event
	z.onPlayerDeath(p2, p1)
	if p1.alignment != -1000 {
		t.Fatalf("p1 alignment after kill = %d, want -1000", p1.alignment)
	}
}

// TestPvPDuelLifecycle verifies mutual duel consent, damage dealing, and victory resolution.
func TestPvPDuelLifecycle(t *testing.T) {
	z := newTestZone(t)
	p1 := z.addPlayer(20, 20)
	p1.empire = int(protocol.EmpireTypeShinsoo)
	p1.level = 5 // Duels allowed regardless of beginner protection

	p2 := z.addPlayer(20.5, 20)
	p2.empire = int(protocol.EmpireTypeShinsoo)
	p2.level = 5

	// Before duel: cannot attack (same empire, Peace mode, level 5)
	if z.canAttackPvP(p1, p2) {
		t.Fatal("should not be attackable before duel")
	}

	// p1 requests duel
	z.onDuelRequest(CmdDuelRequest{ConnID: p1.connID, TargetID: uint32(p2.ID)})
	// p2 accepts duel
	z.onDuelResponse(CmdDuelResponse{ConnID: p2.connID, RequesterID: uint32(p1.ID), Accept: true})

	if p1.duelPartnerID != p2.ID || p2.duelPartnerID != p1.ID {
		t.Fatalf("duel partners not set: p1=%d, p2=%d", p1.duelPartnerID, p2.duelPartnerID)
	}

	if !z.canAttackPvP(p1, p2) {
		t.Fatal("duel partners must be attackable")
	}

	startAlign := p1.alignment
	p2.HP = 1 // set to 1 so next hit defeats p2

	z.attackFrom(p1)

	if p2.HP != 0 {
		t.Fatalf("p2 should be defeated, HP = %d", p2.HP)
	}
	// Duel ends upon defeat
	if p1.duelPartnerID != 0 || p2.duelPartnerID != 0 {
		t.Fatalf("duel state should be cleared after defeat: p1=%d, p2=%d", p1.duelPartnerID, p2.duelPartnerID)
	}
	// No alignment penalty in duel
	if p1.alignment != startAlign {
		t.Fatalf("duel kill should not change alignment: start %d, now %d", startAlign, p1.alignment)
	}
}
