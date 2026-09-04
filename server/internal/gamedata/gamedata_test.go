package gamedata

import (
	"fmt"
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

// baseLevels is the smallest valid level table: one reachable level and a cap.
func baseLevels() []Level {
	return []Level{{Level: 1, Exp: 300}, {Level: 2, Exp: 800}, {Level: 3, Exp: 0}}
}

// baseClasses is a minimal valid class table: ClassCount rows with ids in order.
func baseClasses() []*Class {
	out := make([]*Class, 0, ClassCount)
	for id := 0; id < ClassCount; id++ {
		out = append(out, &Class{
			ID: id, Name: fmt.Sprintf("Class%d", id),
			ST: 1, HT: 1, DX: 1, IQ: 1,
			BaseHP: 10, BaseSP: 10,
			Attack: StatWeights{ST: 1, Div: 1}, Defense: StatWeights{HT: 1, Div: 1},
		})
	}
	return out
}

// baseSet is a valid, empty-of-content Set the shape-checking tests mutate.
func baseSet() *Set {
	return &Set{
		Items: map[int]*Item{}, Mobs: map[int]*Mob{}, DropTables: map[string]*DropTable{},
		Levels: baseLevels(), Classes: baseClasses(),
		StatusPointsPerLevel: 3, MaxStatValue: 90,
	}
}

func validateMob(m Mob) error {
	s := baseSet()
	s.Mobs[m.Vnum] = &m
	return s.validate()
}

// validateSet applies one mutation to a valid set and reports what validate
// makes of it.
func validateSet(mutate func(*Set)) error {
	s := baseSet()
	mutate(s)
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

// ---------------------------------------------------------------- levels

// awardExp indexes the level table directly by level, so the rows must be
// contiguous from 1: a gap or a duplicate would silently shift every
// requirement above it.
func TestLevelsMustBeContiguousFromOne(t *testing.T) {
	cases := map[string]func(*Set){
		"starts at 2": func(s *Set) { s.Levels[0].Level = 2 },
		"gap":         func(s *Set) { s.Levels[1].Level = 5 },
		"duplicate":   func(s *Set) { s.Levels[1].Level = 1 },
		"single row":  func(s *Set) { s.Levels = s.Levels[:1] },
		"no rows":     func(s *Set) { s.Levels = nil },
	}
	for name, break_ := range cases {
		if err := validateSet(break_); err == nil {
			t.Errorf("%s: a malformed level table was accepted", name)
		}
	}
}

// A level below the cap that needs zero exp would be crossed on the next kill
// whatever it gave, or never at all if nothing reads it -- either way content
// that cannot mean what it says.
func TestLevelsBelowTheCapNeedPositiveExp(t *testing.T) {
	err := validateSet(func(s *Set) { s.Levels[0].Exp = 0 })
	if err == nil || !strings.Contains(err.Error(), "needs exp > 0") {
		t.Fatalf("a reachable level with zero exp was accepted or misreported: %v", err)
	}
}

func TestTheCapRowExpIsIgnored(t *testing.T) {
	if err := validateSet(func(s *Set) { s.Levels[2].Exp = 0 }); err != nil {
		t.Fatalf("the cap row with exp 0 was rejected: %v", err)
	}
	if err := validateSet(func(s *Set) { s.Levels[2].Exp = 12345 }); err != nil {
		t.Fatalf("the cap row with a stray exp was rejected: %v", err)
	}
	s := baseSet()
	if got := s.ExpToNext(s.MaxLevel()); got != 0 {
		t.Fatalf("ExpToNext at the cap = %d, want 0", got)
	}
	if got := s.ExpToNext(1); got != 300 {
		t.Fatalf("ExpToNext(1) = %d, want 300", got)
	}
	if got := s.ExpToNext(0); got != 0 {
		t.Fatalf("ExpToNext(0) = %d, want 0", got)
	}
}

// ---------------------------------------------------------------- classes

// The class index is computed from the appearance a client chose, so every id
// in 0..ClassCount-1 must resolve or a character fails at the moment it enters.
func TestExactlyFourClassesWithIdsZeroToThree(t *testing.T) {
	cases := map[string]func(*Set){
		"three classes":   func(s *Set) { s.Classes = s.Classes[:ClassCount-1] },
		"five classes":    func(s *Set) { s.Classes = append(s.Classes, &Class{ID: 4, Name: "Extra"}) },
		"duplicate id":    func(s *Set) { s.Classes[1].ID = 0 },
		"id out of range": func(s *Set) { s.Classes[1].ID = ClassCount },
		"unnamed":         func(s *Set) { s.Classes[2].Name = "" },
	}
	for name, break_ := range cases {
		if err := validateSet(break_); err == nil {
			t.Errorf("%s: a malformed class table was accepted", name)
		}
	}
	s := baseSet()
	for id := 0; id < ClassCount; id++ {
		if c := s.ClassByID(id); c == nil || c.ID != id {
			t.Errorf("ClassByID(%d) = %v", id, c)
		}
	}
	if s.ClassByID(ClassCount) != nil {
		t.Error("ClassByID past the end returned a class")
	}
}

func TestClassBasesMustBePositiveAndWeightsNonNegative(t *testing.T) {
	cases := map[string]func(*Set){
		"zero starting st":       func(s *Set) { s.Classes[0].ST = 0 },
		"starting ht over cap":   func(s *Set) { s.Classes[0].HT = s.MaxStatValue + 1 },
		"zero base_hp":           func(s *Set) { s.Classes[0].BaseHP = 0 },
		"negative base_sp":       func(s *Set) { s.Classes[0].BaseSP = -1 },
		"negative hp_per_level":  func(s *Set) { s.Classes[0].HPPerLevel = -1 },
		"negative attack weight": func(s *Set) { s.Classes[0].Attack.DX = -1 },
		"zero max_stat":          func(s *Set) { s.MaxStatValue = 0 },
		"negative points":        func(s *Set) { s.StatusPointsPerLevel = -1 },
	}
	for name, break_ := range cases {
		if err := validateSet(break_); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStatWeightDivisorMustBePositive(t *testing.T) {
	err := validateSet(func(s *Set) { s.Classes[3].Defense.Div = 0 })
	if err == nil || !strings.Contains(err.Error(), "div must be positive") {
		t.Fatalf("a zero divisor was accepted or misreported: %v", err)
	}
}

func TestNegativeMobExpIsRejected(t *testing.T) {
	m := baseMob()
	m.Exp = -1
	err := validateMob(m)
	if err == nil || !strings.Contains(err.Error(), "exp must not be negative") {
		t.Fatalf("a mob with negative exp was accepted or misreported: %v", err)
	}
}

// The shipped tables have to load, and their headline numbers are what the
// rest of the system is tuned against.
func TestShippedLevelsAndClassesLoad(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	if got := set.MaxLevel(); got != 99 {
		t.Errorf("level cap = %d, want 99", got)
	}
	if got := set.ExpToNext(1); got != 300 {
		t.Errorf("ExpToNext(1) = %d, want 300", got)
	}
	if got := set.ExpToNext(99); got != 0 {
		t.Errorf("ExpToNext(cap) = %d, want 0", got)
	}
	if c := set.ClassByID(3); c == nil || c.Name != "Shaman" {
		t.Errorf("class 3 = %v, want Shaman", c)
	}
	if set.StatusPointsPerLevel != 3 {
		t.Errorf("status points per level = %d, want 3", set.StatusPointsPerLevel)
	}
	for i := 1; i < set.MaxLevel(); i++ {
		if set.ExpToNext(i+1) != 0 && set.ExpToNext(i+1) < set.ExpToNext(i) {
			t.Errorf("exp requirement falls from level %d (%d) to %d (%d)", i, set.ExpToNext(i), i+1, set.ExpToNext(i+1))
		}
	}
}
