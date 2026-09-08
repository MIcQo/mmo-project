package world

import (
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

func TestAlignmentRankTiers(t *testing.T) {
	tests := []struct {
		pts      int
		wantTier RankTier
		wantName string
	}{
		{20000, RankChivalric, "Chivalric"},
		{12000, RankChivalric, "Chivalric"},
		{11999, RankNoble, "Noble"},
		{8000, RankNoble, "Noble"},
		{7999, RankGood, "Good"},
		{4000, RankGood, "Good"},
		{3999, RankFriendly, "Friendly"},
		{1000, RankFriendly, "Friendly"},
		{999, RankNeutral, "Neutral"},
		{0, RankNeutral, "Neutral"},
		{-1, RankAggressive, "Aggressive"},
		{-2000, RankAggressive, "Aggressive"},
		{-3999, RankAggressive, "Aggressive"},
		{-4000, RankFraudulent, "Fraudulent"},
		{-7999, RankFraudulent, "Fraudulent"},
		{-8000, RankMalicious, "Malicious"},
		{-11999, RankMalicious, "Malicious"},
		{-12000, RankCruel, "Cruel"},
		{-20000, RankCruel, "Cruel"},
	}

	for _, tc := range tests {
		if got := RankTierOf(tc.pts); got != tc.wantTier {
			t.Errorf("RankTierOf(%d) = %v, want %v", tc.pts, got, tc.wantTier)
		}
		if got := RankTierName(tc.pts); got != tc.wantName {
			t.Errorf("RankTierName(%d) = %q, want %q", tc.pts, got, tc.wantName)
		}
	}
}

func TestAwardMobAlignment(t *testing.T) {
	z := newTestZone(t)

	player := &Entity{
		Kind:      KindPlayer,
		level:     10,
		alignment: 0,
	}

	// 1. Equal level mob (level 10 vs player 10) -> +2
	z.awardMobAlignment(player, 10)
	if player.alignment != 2 {
		t.Errorf("equal level mob: alignment = %d, want 2", player.alignment)
	}

	// 2. Higher level mob within 9 levels (level 15 vs player 10) -> +2
	z.awardMobAlignment(player, 15)
	if player.alignment != 4 {
		t.Errorf("higher level mob: alignment = %d, want 4", player.alignment)
	}

	// 3. Lower level mob within 9 levels (level 5 vs player 10) -> +1
	z.awardMobAlignment(player, 5)
	if player.alignment != 5 {
		t.Errorf("lower level mob within 9: alignment = %d, want 5", player.alignment)
	}

	// 4. Lower level mob beyond 9 levels (level 0 or diff > 9, e.g. level 0) -> no gain
	z.awardMobAlignment(player, 0)
	if player.alignment != 5 {
		t.Errorf("level 0 mob: alignment = %d, want 5", player.alignment)
	}

	// 5. Higher level mob beyond 9 levels (level 25 vs player 10) -> no gain
	z.awardMobAlignment(player, 25)
	if player.alignment != 5 {
		t.Errorf("level 25 mob (diff +15): alignment = %d, want 5", player.alignment)
	}

	// 6. Capped at AlignmentMax
	player.alignment = 19999
	z.awardMobAlignment(player, 15)
	if player.alignment != AlignmentMax {
		t.Errorf("alignment cap: got %d, want %d", player.alignment, AlignmentMax)
	}
}

func TestPassiveAlignmentGainInTick(t *testing.T) {
	z := newTestZone(t)

	// Create player outside safezone (at 160, 160)
	p := z.addPlayer(160, 160)
	p.Name = "AlignPlayer"
	p.alignment = 100
	p.lastAlignmentTick = time.Now().Add(-3 * time.Minute) // 3 minutes ago

	z.tick()

	if p.alignment != 101 {
		t.Errorf("player outside safezone alignment = %d, want 101", p.alignment)
	}

	// Now place player inside safezone (10, 10)
	z.coll.SetAttr(10, 10, AttrSafezone)
	p.X = 10
	p.Y = 10
	p.lastAlignmentTick = time.Now().Add(-3 * time.Minute)

	z.tick()

	if p.alignment != 101 {
		t.Errorf("player inside safezone should not gain alignment: got %d, want 101", p.alignment)
	}
}

func TestFreePKAttackDoesNotDeductAlignmentOnHit(t *testing.T) {
	z := newTestZone(t)

	attacker := z.addPlayer(160, 160)
	attacker.Name = "Attacker"
	attacker.level = 15
	attacker.pkMode = int(protocol.PKModeFree)
	attacker.alignment = 0

	victim := z.addPlayer(160.5, 160)
	victim.Name = "Victim"
	victim.level = 15
	victim.HP = 500
	victim.MaxHP = 500

	z.applyDamage(attacker, victim, 20)

	if attacker.alignment != 0 {
		t.Errorf("attacker alignment on hit = %d, want 0 (no hit deduction)", attacker.alignment)
	}
	if attacker.pvpFlagUntil.IsZero() {
		t.Errorf("attacker should receive pvpFlagUntil on Free attack hit")
	}
}
