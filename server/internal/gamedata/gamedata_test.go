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
		Vnum: 9001, Name: "Test Mob", Level: 1, Type: "Animal", Rank: RankNormal, MaxHP: 10,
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
			Trees: []SkillTree{
				{ID: 1, Name: "Tree 1"},
				{ID: 2, Name: "Tree 2"},
			},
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
		Skills: map[int]*Skill{},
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
	if got := set.MaxLevel(); got != 120 {
		t.Errorf("level cap = %d, want 120", got)
	}
	if got := set.ExpToNext(1); got != 300 {
		t.Errorf("ExpToNext(1) = %d, want 300", got)
	}
	if got := set.ExpToNext(120); got != 0 {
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

// ---------------------------------------------------------------- metin stones

// baseMetin is a valid stone: inert, one descending wave, summoning a mob that
// can actually chase. Tests mutate a copy so each case isolates one rule.
func baseMetin() Mob {
	return Mob{
		Vnum: 9500, Name: "Test Metin", Level: 1, Type: "Metin Stone", Rank: RankMetin, MaxHP: 100,
		Waves: []MetinWave{{AtHPPct: 80, MobVnum: 9001, Count: 2}},
	}
}

// validateMetin puts a stone and the ordinary mob its waves summon into one set.
// A stone alone would fail on the dangling wave reference rather than on the
// rule under test.
func validateMetin(m Mob) error {
	s := baseSet()
	summon := baseMob()
	s.Mobs[summon.Vnum] = &summon
	s.Mobs[m.Vnum] = &m
	return s.validate()
}

func TestAValidMetinLoads(t *testing.T) {
	if err := validateMetin(baseMetin()); err != nil {
		t.Fatalf("a well-formed metin was refused: %v", err)
	}
}

// A stone is not aggressive: it never picks a fight, it answers one. Waves are
// injected with a target directly, so Aggressive() must stay false or every
// stone would also start proximity-scanning for players it can never reach.
func TestAMetinIsNotAggressive(t *testing.T) {
	m := baseMetin()
	if m.Aggressive() {
		t.Fatal("rank metin reports as aggressive")
	}
}

// Silently ignoring a move_speed on a stone would leave a content author
// believing they had written a mob that walks.
func TestAMetinCannotMoveHuntOrLeash(t *testing.T) {
	cases := []struct {
		field  string
		mutate func(*Mob)
	}{
		{"move_speed", func(m *Mob) { m.MoveSpeed = 3 }},
		{"aggro_range", func(m *Mob) { m.AggroRange = 5 }},
		{"chase_range", func(m *Mob) { m.ChaseRange = 12 }},
	}
	for _, c := range cases {
		m := baseMetin()
		c.mutate(&m)
		err := validateMetin(m)
		if err == nil {
			t.Errorf("a metin with a non-zero %s was accepted", c.field)
			continue
		}
		if !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: error does not name the offending field: %v", c.field, err)
		}
	}
}

func TestAMetinWithoutWavesIsRefused(t *testing.T) {
	m := baseMetin()
	m.Waves = nil
	if err := validateMetin(m); err == nil {
		t.Fatal("a metin that summons nothing was accepted")
	}
}

// The crossing loop in world walks the schedule once, advancing an index. That
// is what lets one large hit cross several rungs, and it only works because the
// rungs descend.
func TestMetinWaveThresholdsMustDescend(t *testing.T) {
	m := baseMetin()
	m.Waves = []MetinWave{
		{AtHPPct: 50, MobVnum: 9001, Count: 1},
		{AtHPPct: 80, MobVnum: 9001, Count: 1},
	}
	if err := validateMetin(m); err == nil {
		t.Fatal("an ascending wave schedule was accepted")
	}

	m.Waves = []MetinWave{
		{AtHPPct: 50, MobVnum: 9001, Count: 1},
		{AtHPPct: 50, MobVnum: 9001, Count: 1},
	}
	if err := validateMetin(m); err == nil {
		t.Fatal("two waves at the same threshold were accepted")
	}
}

// 100 would fire on the first scratch and 0 could never be reached; neither is
// a threshold anyone meant to write.
func TestMetinWaveThresholdMustBeBetweenOneAndNinetyNine(t *testing.T) {
	for _, pct := range []int{-1, 0, 100, 101} {
		m := baseMetin()
		m.Waves = []MetinWave{{AtHPPct: pct, MobVnum: 9001, Count: 1}}
		if err := validateMetin(m); err == nil {
			t.Errorf("at_hp_pct %d was accepted", pct)
		}
	}
}

func TestMetinWaveCountMustBePositiveAndBounded(t *testing.T) {
	for _, count := range []int{0, -1, MaxWaveCount + 1} {
		m := baseMetin()
		m.Waves = []MetinWave{{AtHPPct: 80, MobVnum: 9001, Count: count}}
		if err := validateMetin(m); err == nil {
			t.Errorf("wave count %d was accepted", count)
		}
	}
	m := baseMetin()
	m.Waves = []MetinWave{{AtHPPct: 80, MobVnum: 9001, Count: MaxWaveCount}}
	if err := validateMetin(m); err != nil {
		t.Fatalf("wave count %d is the documented ceiling and was refused: %v", MaxWaveCount, err)
	}
}

func TestMetinWaveMobMustExist(t *testing.T) {
	m := baseMetin()
	m.Waves = []MetinWave{{AtHPPct: 80, MobVnum: 424242, Count: 1}}
	if err := validateMetin(m); err == nil {
		t.Fatal("a wave referencing an unknown mob vnum was accepted")
	}
}

// This is the rule that matters most. tickMobBrain's passive early-out leaves a
// mob with no move speed standing where it spawned, so a wave of them reads as
// an AI bug rather than as bad content.
func TestMetinWaveMobMustBeAbleToChase(t *testing.T) {
	cases := []struct {
		field  string
		mutate func(*Mob)
	}{
		{"move_speed", func(m *Mob) { m.MoveSpeed = 0 }},
		{"chase_range", func(m *Mob) { m.ChaseRange = 0 }},
	}
	for _, c := range cases {
		s := baseSet()
		summon := baseMob()
		c.mutate(&summon)
		s.Mobs[summon.Vnum] = &summon
		metin := baseMetin()
		s.Mobs[metin.Vnum] = &metin

		err := s.validate()
		if err == nil {
			t.Errorf("a wave summoning a mob with no %s was accepted", c.field)
			continue
		}
		if !strings.Contains(err.Error(), "cannot chase") {
			t.Errorf("%s: error does not explain the problem: %v", c.field, err)
		}
	}
}

func TestAMetinCannotSummonAnotherMetin(t *testing.T) {
	s := baseSet()
	summon := baseMob()
	s.Mobs[summon.Vnum] = &summon

	inner := baseMetin()
	inner.Vnum, inner.Name = 9501, "Inner Metin"
	s.Mobs[inner.Vnum] = &inner

	outer := baseMetin()
	outer.Waves = []MetinWave{{AtHPPct: 80, MobVnum: inner.Vnum, Count: 1}}
	s.Mobs[outer.Vnum] = &outer

	if err := s.validate(); err == nil {
		t.Fatal("a stone summoning another stone was accepted")
	}
}

// A schedule on a skeleton is a content author expecting behaviour that will
// never happen: only KindMetin ever reaches the crossing check.
func TestOnlyAMetinMayCarryWaves(t *testing.T) {
	for _, rank := range []string{RankNormal, RankCursed, RankBoss} {
		m := baseMob()
		m.Vnum, m.Rank = 9600, rank
		m.AggroRange = 5 // cursed and boss need this to pass their own rule
		m.Waves = []MetinWave{{AtHPPct: 80, MobVnum: 9001, Count: 1}}
		if err := validateMob(m); err == nil {
			t.Errorf("rank %q was allowed to carry a wave schedule", rank)
		}
	}
}

// The shipped stones are the ones the game and the acceptance test actually use,
// so their cross-references are worth asserting against the real files.
func TestShippedMetinsValidate(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	stones := 0
	for _, m := range set.Mobs {
		if m.Rank != RankMetin {
			continue
		}
		stones++
		if len(m.Waves) == 0 {
			t.Errorf("metin %d (%s) ships with no waves", m.Vnum, m.Name)
		}
		for i, w := range m.Waves {
			summon, ok := set.Mobs[w.MobVnum]
			if !ok {
				t.Errorf("metin %d (%s) wave %d summons unknown mob %d", m.Vnum, m.Name, i, w.MobVnum)
				continue
			}
			if summon.MoveSpeed <= 0 || summon.ChaseRange <= 0 {
				t.Errorf("metin %d (%s) wave %d summons %d (%s), which cannot chase",
					m.Vnum, m.Name, i, summon.Vnum, summon.Name)
			}
		}
	}
	if stones == 0 {
		t.Fatal("no metin stone ships in mobs.yaml")
	}
}

// ---------------------------------------------------------------- warps

// validateWarp runs one warp through the loader's rules. Spawns for map 2 come
// with it, because a warp to a map nothing spawns on is itself rejected.
func validateWarp(w Warp) error {
	s := baseSet()
	s.Mobs[1] = &Mob{Vnum: 1, Name: "M", Level: 1, Type: "Animal", Rank: RankNormal, MaxHP: 1, MoveSpeed: 1, ChaseRange: 1, RespawnSec: 1}
	s.Spawns = []Spawn{
		{MapID: 1, MobVnum: 1, Count: 1, RespawnSec: 1, Region: Region{MaxX: 1, MaxY: 1}},
		{MapID: 2, MobVnum: 1, Count: 1, RespawnSec: 1, Region: Region{MaxX: 1, MaxY: 1}},
	}
	s.Warps = []Warp{w}
	return s.validate()
}

func goodWarp() Warp {
	return Warp{ID: "a_to_b", MapID: 1, X: 10, Y: 10, Radius: 2, TargetMap: 2, TargetX: 20, TargetY: 20}
}

func TestAWellFormedWarpLoads(t *testing.T) {
	if err := validateWarp(goodWarp()); err != nil {
		t.Fatalf("a valid warp was rejected: %v", err)
	}
}

// Each of these is content that reads fine in the file and fails at runtime --
// which is the class of bug this package exists to turn into a boot failure.
func TestBadWarpsAreRejectedAtLoad(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Warp)
	}{
		{"no id", func(w *Warp) { w.ID = "" }},
		{"zero radius, so it can never be stepped on", func(w *Warp) { w.Radius = 0 }},
		{"negative radius", func(w *Warp) { w.Radius = -1 }},
		{"radius past the guaranteed vision radius", func(w *Warp) { w.Radius = MaxAggroRange + 1 }},
		{"leads to its own map", func(w *Warp) { w.TargetMap = w.MapID }},
		{"targets a map nothing spawns on", func(w *Warp) { w.TargetMap = 99 }},
		{"negative min_level", func(w *Warp) { w.MinLevel = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := goodWarp()
			tc.edit(&w)
			if err := validateWarp(w); err == nil {
				t.Fatalf("a warp that %s was accepted", tc.name)
			}
		})
	}
}

func TestDuplicateWarpIDsAreRejected(t *testing.T) {
	s := baseSet()
	s.Mobs[1] = &Mob{Vnum: 1, Name: "M", Level: 1, Rank: RankNormal, MaxHP: 1, MoveSpeed: 1, ChaseRange: 1, RespawnSec: 1}
	s.Spawns = []Spawn{
		{MapID: 1, MobVnum: 1, Count: 1, RespawnSec: 1, Region: Region{MaxX: 1, MaxY: 1}},
		{MapID: 2, MobVnum: 1, Count: 1, RespawnSec: 1, Region: Region{MaxX: 1, MaxY: 1}},
	}
	a, b := goodWarp(), goodWarp()
	b.MapID, b.TargetMap = 2, 1
	s.Warps = []Warp{a, b}
	if err := s.validate(); err == nil {
		t.Fatal("two warps sharing an id were accepted")
	}
}

// The shipped warps are the ones players actually walk onto, and they come in
// pairs: a one-way portal loads cleanly and is almost never what was meant.
func TestShippedWarpsAreReciprocal(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	if len(set.Warps) == 0 {
		t.Skip("no warps shipped")
	}
	for _, w := range set.Warps {
		found := false
		for _, back := range set.Warps {
			if back.MapID == w.TargetMap && back.TargetMap == w.MapID {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("warp %s goes from map %d to map %d with no way back",
				w.ID, w.MapID, w.TargetMap)
		}
	}
}

func TestSkillsValidation(t *testing.T) {
	goodSkill := func() Skill {
		return Skill{
			Vnum: 1, Name: "Sword Spin", ClassID: 0, TreeID: 1,
			Type: "self_aoe", Radius: 4.0, Range: 0, CooldownMs: 15000,
			BaseSP: 25, BaseDamage: 40, StatScaling: "st",
		}
	}

	tests := []struct {
		name      string
		mutate    func(*Skill)
		wantError string
	}{
		{
			name: "radius exceeds ceiling",
			mutate: func(s *Skill) {
				s.Radius = MaxSkillRadius + 0.1
			},
			wantError: "exceeds maximum AoE radius",
		},
		{
			name: "negative radius",
			mutate: func(s *Skill) {
				s.Radius = -1.0
			},
			wantError: "cannot be negative",
		},
		{
			name: "invalid class_id",
			mutate: func(s *Skill) {
				s.ClassID = 99
			},
			wantError: "invalid class_id",
		},
		{
			name: "invalid tree_id",
			mutate: func(s *Skill) {
				s.TreeID = 3
			},
			wantError: "tree_id 3 must be 1 or 2",
		},
		{
			name: "unknown type",
			mutate: func(s *Skill) {
				s.Type = "laser_beam"
			},
			wantError: "unknown type",
		},
		{
			name: "unknown stat scaling",
			mutate: func(s *Skill) {
				s.StatScaling = "luck"
			},
			wantError: "unknown stat_scaling",
		},
		{
			name: "negative cooldown",
			mutate: func(s *Skill) {
				s.CooldownMs = -10
			},
			wantError: "cooldown -10 cannot be negative",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := baseSet()
			sk := goodSkill()
			tt.mutate(&sk)
			s.Skills[sk.Vnum] = &sk
			err := s.validate()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantError)
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("expected error containing %q, got %q", tt.wantError, err.Error())
			}
		})
	}
}

func TestShippedSkillsLoadedAndValid(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	if len(set.Skills) == 0 {
		t.Fatal("no skills loaded from protos")
	}

	for job := 1; job <= ClassCount*2; job++ {
		skills := set.SkillsForJob(job)
		if len(skills) == 0 {
			t.Errorf("job %d has 0 skills loaded", job)
		}
	}
}

func TestMobLevelsAreDeclared(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	if len(set.Mobs) < 12 {
		t.Errorf("expected at least 12 mobs, got %d", len(set.Mobs))
	}
	for _, m := range set.Mobs {
		if m.Level <= 0 {
			t.Errorf("mob %d (%s) has invalid level %d", m.Vnum, m.Name, m.Level)
		}
		if !KnownMobTypes[m.Type] {
			t.Errorf("mob %d (%s) has invalid type %q", m.Vnum, m.Name, m.Type)
		}
	}

	s := baseSet()
	mobWithoutLevel := baseMob()
	mobWithoutLevel.Level = 0
	s.Mobs[mobWithoutLevel.Vnum] = &mobWithoutLevel
	if err := s.validate(); err == nil || !strings.Contains(err.Error(), "level must be positive") {
		t.Fatalf("expected level error, got %v", err)
	}
}

func TestClassTreesAreDeclared(t *testing.T) {
	set, err := Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	expectedTrees := map[string][]string{
		"Warrior": {"Body", "Mental"},
		"Ninja":   {"Blade-Fight Force", "Archery Force"},
		"Sura":    {"Weaponry", "Black Magic"},
		"Shaman":  {"Dragon Force", "Healing Force"},
	}
	for _, c := range set.Classes {
		exp, ok := expectedTrees[c.Name]
		if !ok {
			t.Errorf("unexpected class name %s", c.Name)
			continue
		}
		if len(c.Trees) != 2 {
			t.Errorf("class %s has %d trees, want 2", c.Name, len(c.Trees))
			continue
		}
		if c.Trees[0].Name != exp[0] || c.Trees[1].Name != exp[1] {
			t.Errorf("class %s trees = [%s, %s], want [%s, %s]", c.Name, c.Trees[0].Name, c.Trees[1].Name, exp[0], exp[1])
		}
	}
}
