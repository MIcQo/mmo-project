package world

import "mmo/server/internal/gamedata"

// Class is the wire-level class index. It is derived from the appearance a
// character chose at creation rather than stored: the eight player models are
// ordered class-major (Warrior M/F, Ninja M/F, Sura M/F, Shaman M/F), a
// contract shared with CharSelect.gd and EntityView.PLAYER_MODELS, so
// class = appearance / 2. ClassOf is the only place that division lives.
type Class uint8

const (
	ClassWarrior Class = iota
	ClassNinja
	ClassSura
	ClassShaman

	ClassAssassin = ClassNinja // legacy alias
)

// ClassOf derives the class from an appearance index. An appearance outside
// the model range cannot pass CreateCharacter's validation; it falls back to
// Warrior rather than indexing past the class table.
func ClassOf(appearance int) Class {
	if appearance < 0 || appearance >= PlayerAppearanceCount {
		return ClassWarrior
	}
	return Class(appearance / 2)
}

// Stats is everything derived from level, status points and the equipped
// weapon. Attack speed and move speed are still the constants in zone.go; DX
// and mounts get to move them in later phases.
type Stats struct {
	MaxHP, MaxSP         int
	AttackMin, AttackMax int
	Defense              int
	AttackSpeed          int // base 100
	MovingSpeed          int // base 100
	CastingSpeed         int // base 100
	CritChance           int // base 0%
	PierceChance         int // base 0%
	BlockChance          int // base 0%
	DodgeChance          int // base 0%
}

// ComputeStats is pure: the same inputs always give the same numbers, and the
// coefficients come from classes.yaml so tuning never touches Go. weapon may be
// nil, meaning unarmed, in which case AttackMin == AttackMax.
//
//	max_hp  = base_hp + ht*hp_per_ht + level*hp_per_level
//	max_sp  = base_sp + iq*sp_per_iq + level*sp_per_level
//	attack  = level*2 + weighted(attack) + weapon attack_min..attack_max
//	defense = level   + weighted(defense)
func ComputeStats(cls *gamedata.Class, level, st, ht, dx, iq int, weapon *gamedata.Item) Stats {
	att := level*2 + weightedSum(cls.Attack, st, ht, dx, iq)
	s := Stats{
		MaxHP:        cls.BaseHP + ht*cls.HPPerHT + level*cls.HPPerLevel,
		MaxSP:        cls.BaseSP + iq*cls.SPPerIQ + level*cls.SPPerLevel,
		AttackMin:    att,
		AttackMax:    att,
		Defense:      level + weightedSum(cls.Defense, st, ht, dx, iq),
		AttackSpeed:  100 + dx/10,
		MovingSpeed:  100,
		CastingSpeed: 100 + iq/10,
		CritChance:   0,
		PierceChance: 0,
		BlockChance:  0,
		DodgeChance:  dx / 15,
	}
	if weapon != nil {
		s.AttackMin += weapon.AttackMin
		s.AttackMax += weapon.AttackMax
	}
	// Content is validated at load, so these only guard against a weapon whose
	// attack_max is below its attack_min, which validate does not refuse.
	if s.AttackMax < s.AttackMin {
		s.AttackMax = s.AttackMin
	}
	if s.MaxHP < 1 {
		s.MaxHP = 1
	}
	if s.MaxSP < 0 {
		s.MaxSP = 0
	}
	return s
}

// StarterStats is what CreateCharacter stores for a fresh character: the class
// base at level 1, unarmed. gamedata.validate guarantees every class exists.
func StarterStats(set *gamedata.Set, appearance int) (*gamedata.Class, Stats) {
	cls := set.ClassByID(int(ClassOf(appearance)))
	if cls == nil {
		cls = set.ClassByID(int(ClassWarrior))
	}
	return cls, ComputeStats(cls, 1, cls.ST, cls.HT, cls.DX, cls.IQ, nil)
}

// weightedSum is the integer-weighted stat sum a class's attack and defence
// coefficients describe. validate refuses a zero divisor; the check here only
// keeps a hand-built Set in a test from dividing by zero.
func weightedSum(w gamedata.StatWeights, st, ht, dx, iq int) int {
	if w.Div <= 0 {
		return 0
	}
	return (w.ST*st + w.HT*ht + w.DX*dx + w.IQ*iq) / w.Div
}
