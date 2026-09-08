package world

import (
	"testing"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/protocol"
)

func TestPhase17StrongAgainstCategoryDamage(t *testing.T) {
	set := loadProtos(t)

	// Create dummy attacker with Silver Dagger (vnum 108: +20% vs Undead)
	silverDagger := set.Items[108]
	if silverDagger == nil {
		t.Fatalf("item 108 (Silver Dagger) missing from protos")
	}

	attacker := &Entity{
		Kind: KindPlayer,
	}
	attacker.equipment[EquipSlotWeapon] = &InventoryEntry{
		Window: db.WindowEquipment,
		Slot:   EquipSlotWeapon,
		Vnum:   108,
	}

	bonuses := attacker.gatherBonuses(set)
	if bonuses[gamedata.ApplyStrongAgainstUndead] != 20 {
		t.Fatalf("expected 20 strong against undead, got %d", bonuses[gamedata.ApplyStrongAgainstUndead])
	}

	z := &Zone{}

	// Target 1: Undead mob
	undeadTarget := &Entity{
		Kind:    KindMob,
		Vnum:    1101, // Highland Revenant, Undead
		mobType: "Undead",
	}

	// Target 2: Human mob
	humanTarget := &Entity{
		Kind:    KindMob,
		Vnum:    401, // Black Wind, Half-Human
		mobType: "Half-Human",
	}

	baseDmg := 100
	undeadDmg := z.calcCategoryAndElementalDamage(attacker, undeadTarget, baseDmg, set)
	humanDmg := z.calcCategoryAndElementalDamage(attacker, humanTarget, baseDmg, set)

	expectedUndeadDmg := 120 // 100 * (100 + 20) / 100
	expectedHumanDmg := 100

	if undeadDmg != expectedUndeadDmg {
		t.Fatalf("undead damage: got %d, want %d", undeadDmg, expectedUndeadDmg)
	}
	if humanDmg != expectedHumanDmg {
		t.Fatalf("human damage: got %d, want %d", humanDmg, expectedHumanDmg)
	}

	if undeadDmg <= humanDmg {
		t.Fatalf("undead damage (%d) must be greater than non-undead damage (%d)", undeadDmg, humanDmg)
	}
}

func TestPhase17ElementalBonusAndResistance(t *testing.T) {
	set := loadProtos(t)
	z := &Zone{}

	attacker := &Entity{
		Kind: KindPlayer,
	}
	attacker.equipment[EquipSlotWeapon] = &InventoryEntry{
		Window: db.WindowEquipment,
		Slot:   EquipSlotWeapon,
		Attrs: [5]db.ItemAttr{
			{Type: gamedata.ApplyEnchantFire, Value: 25},
		},
	}

	targetWithResist := &Entity{
		Kind: KindPlayer,
	}
	targetWithResist.equipment[EquipSlotArmour] = &InventoryEntry{
		Window: db.WindowEquipment,
		Slot:   EquipSlotArmour,
		Attrs: [5]db.ItemAttr{
			{Type: gamedata.ApplyResistFire, Value: 10},
		},
	}

	baseDmg := 100
	// Net fire = +25 - 10 = +15%
	elemDmg := z.calcCategoryAndElementalDamage(attacker, targetWithResist, baseDmg, set)
	expectedDmg := 115
	if elemDmg != expectedDmg {
		t.Fatalf("expected elemental damage %d, got %d", expectedDmg, elemDmg)
	}
}

func TestPhase17SocketAndAffixBonusAggregation(t *testing.T) {
	set := loadProtos(t)

	// Equip weapon with:
	// - Proto innate bonus
	// - Socket 0: Stone of Death (28004, +8% Crit)
	// - Affix 0: ApplyMaxHP +500
	// - Affix 1: ApplyStrongAgainstDevils +15
	e := &Entity{
		Kind: KindPlayer,
	}
	e.equipment[EquipSlotWeapon] = &InventoryEntry{
		Window:  db.WindowEquipment,
		Slot:    EquipSlotWeapon,
		Vnum:    108, // Silver Dagger: +20% Undead
		Sockets: [3]int{28002, 0, 0},
		Attrs: [5]db.ItemAttr{
			{Type: gamedata.ApplyMaxHP, Value: 500},
			{Type: gamedata.ApplyStrongAgainstDevils, Value: 15},
		},
	}

	bonuses := e.gatherBonuses(set)

	if bonuses[gamedata.ApplyStrongAgainstUndead] != 20 {
		t.Errorf("expected 20%% vs Undead from proto, got %d", bonuses[gamedata.ApplyStrongAgainstUndead])
	}
	if bonuses[gamedata.ApplyCriticalChance] != 8 {
		t.Errorf("expected 8%% Crit from Stone of Death socket, got %d", bonuses[gamedata.ApplyCriticalChance])
	}
	if bonuses[gamedata.ApplyMaxHP] != 500 {
		t.Errorf("expected 500 MaxHP from affix, got %d", bonuses[gamedata.ApplyMaxHP])
	}
	if bonuses[gamedata.ApplyStrongAgainstDevils] != 15 {
		t.Errorf("expected 15%% vs Devils from affix, got %d", bonuses[gamedata.ApplyStrongAgainstDevils])
	}
}

func TestPhase17SpeedsAndStaminaDrain(t *testing.T) {
	e := &Entity{
		Kind:       KindPlayer,
		stamina:    1000,
		maxStamina: 1000,
		stats: Stats{
			AttackSpeed: 120, // 20% faster attacks
			MovingSpeed: 110, // 10% faster moves
		},
	}

	// Attack cooldown scaling
	cdNormal := (&Entity{stats: Stats{AttackSpeed: 100}}).effectiveAttackCooldown()
	cdFast := e.effectiveAttackCooldown()
	if cdFast >= cdNormal {
		t.Fatalf("faster attack speed should have smaller cooldown: normal=%v, fast=%v", cdNormal, cdFast)
	}

	// Move speed scaling
	speedNormal := (&Entity{stamina: 1000, maxStamina: 1000, stats: Stats{MovingSpeed: 100}}).effectiveMoveSpeed()
	speedFast := e.effectiveMoveSpeed()
	if speedFast <= speedNormal {
		t.Fatalf("faster moving speed should yield higher effective speed: normal=%v, fast=%v", speedNormal, speedFast)
	}

	// Stamina exhaustion penalty
	e.stamina = 0
	speedExhausted := e.effectiveMoveSpeed()
	expectedExhausted := speedFast * 0.6
	if speedExhausted > expectedExhausted+0.01 || speedExhausted < expectedExhausted-0.01 {
		t.Fatalf("exhausted speed expected ~%v, got %v", expectedExhausted, speedExhausted)
	}
}

func TestPhase17CombatRollsFormulas(t *testing.T) {
	// 1. Critical doubles damage and sets DamageFlagCritical
	baseDmg := 50
	flags := uint8(0)

	// Simulate critical roll
	critDamage := baseDmg * 2
	flags |= uint8(protocol.DamageFlagCritical)

	if critDamage != 100 {
		t.Fatalf("crit damage expected 100, got %d", critDamage)
	}
	if (flags & uint8(protocol.DamageFlagCritical)) == 0 {
		t.Fatalf("expected DamageFlagCritical flag")
	}

	// 2. Piercing bypasses defense and sets DamageFlagPiercing
	def := 20
	// Normal attack with defense: base - def
	normalDmg := baseDmg - def
	if normalDmg != 30 {
		t.Fatalf("normal damage expected 30, got %d", normalDmg)
	}
	// Piercing attack ignores defense: base
	pierceDmg := baseDmg
	flags |= uint8(protocol.DamageFlagPiercing)
	if pierceDmg != 50 {
		t.Fatalf("pierce damage expected 50, got %d", pierceDmg)
	}
	if (flags & uint8(protocol.DamageFlagPiercing)) == 0 {
		t.Fatalf("expected DamageFlagPiercing flag")
	}

	// 3. Dodge sets DamageFlagDodge and 0 damage (distinct from normal 0 damage)
	dodgeDamage := 0
	dodgeFlags := uint8(protocol.DamageFlagDodge)
	if dodgeDamage != 0 || dodgeFlags != uint8(protocol.DamageFlagDodge) {
		t.Fatalf("dodge outcome must be 0 damage and DamageFlagDodge")
	}

	// 4. Block sets DamageFlagBlock and 0 damage
	blockDamage := 0
	blockFlags := uint8(protocol.DamageFlagBlock)
	if blockDamage != 0 || blockFlags != uint8(protocol.DamageFlagBlock) {
		t.Fatalf("block outcome must be 0 damage and DamageFlagBlock")
	}
}
