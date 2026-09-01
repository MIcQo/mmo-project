package gamedata

import (
	"strings"
	"testing"
)

// baseMob is a valid normal-rank mob. Tests mutate a copy of it so each case
// isolates the one field it is about.
func baseMob() Mob {
	return Mob{
		Vnum: 9001, Name: "Test Mob", Rank: RankNormal, MaxHP: 10,
		MoveSpeed: 3, AttackRange: 1.5, ChaseRange: 10,
	}
}

func validateMob(m Mob) error {
	s := &Set{Items: map[int]*Item{}, Mobs: map[int]*Mob{m.Vnum: &m}, DropTables: map[string]*DropTable{}}
	return s.validate()
}

// The default rank is passive, and content that says nothing about rank must
// get that default rather than an empty string Aggressive has to special-case.
func TestOmittedRankLoadsAsNormalAndIsPassive(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	dummy, ok := set.Mobs[1099]
	if !ok {
		t.Fatal("the Training Dummy is missing from mobs.yaml")
	}
	if dummy.Rank != RankNormal {
		t.Fatalf("a mob with no rank: line loaded as %q, want %q", dummy.Rank, RankNormal)
	}
	if dummy.Aggressive() {
		t.Fatal("a normal-rank mob reports as aggressive")
	}
}

func TestCursedAndBossRanksAreAggressive(t *testing.T) {
	for _, rank := range []string{RankCursed, RankBoss} {
		m := Mob{Rank: rank}
		if !m.Aggressive() {
			t.Errorf("rank %q does not hunt", rank)
		}
	}
}

// A mob declared aggressive that cannot see, reach or chase anyone is content
// that silently does nothing, which is exactly what boot-time validation is for.
func TestAggressiveRankMustBeAbleToHunt(t *testing.T) {
	cases := map[string]func(*Mob){
		"no aggro range": func(m *Mob) { m.AggroRange = 0 },
		"no move speed":  func(m *Mob) { m.MoveSpeed = 0 },
		"no chase range": func(m *Mob) { m.ChaseRange = 0 },
	}
	for name, break_ := range cases {
		m := baseMob()
		m.Rank = RankCursed
		m.AggroRange = 8
		break_(&m)
		err := validateMob(m)
		if err == nil {
			t.Errorf("%s: a cursed mob that cannot hunt was accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "cannot hunt") {
			t.Errorf("%s: unhelpful error %v", name, err)
		}
	}
}

func TestUnknownRankIsRejected(t *testing.T) {
	m := baseMob()
	m.Rank = "elite"
	err := validateMob(m)
	if err == nil || !strings.Contains(err.Error(), "unknown rank") {
		t.Fatalf("an unknown rank was accepted or misreported: %v", err)
	}
}

// A normal mob is passive whatever aggro_range says, so the field is unused
// rather than contradictory and must not be grounds for refusing to boot.
func TestNormalRankIgnoresAggroRange(t *testing.T) {
	m := baseMob()
	m.AggroRange = 25
	if err := validateMob(m); err != nil {
		t.Fatalf("a normal mob with a stray aggro_range was rejected: %v", err)
	}
}

// Aggro beyond the guaranteed vision radius is worse than a long range: it is
// an intermittent one, firing only when the mob and the player happen to fall
// in adjacent area-of-interest cells.
func TestAggroRangeBeyondGuaranteedVisionIsRejected(t *testing.T) {
	m := baseMob()
	m.Rank = RankBoss
	m.AggroRange = MaxAggroRange + 1
	err := validateMob(m)
	if err == nil || !strings.Contains(err.Error(), "guaranteed to see") {
		t.Fatalf("an over-long aggro range was accepted or misreported: %v", err)
	}
}

// The shipped content has to obey the ceiling, not just be capable of it.
func TestShippedMobsRespectTheAggroCeiling(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	aggressive := 0
	for vnum, m := range set.Mobs {
		if !m.Aggressive() {
			continue
		}
		aggressive++
		if m.AggroRange > MaxAggroRange {
			t.Errorf("mob %d (%s) has aggro_range %v, over the %v ceiling", vnum, m.Name, m.AggroRange, MaxAggroRange)
		}
	}
	if aggressive == 0 {
		t.Fatal("no mob on the map hunts on its own; the aggressive ranks are unused content")
	}
}
