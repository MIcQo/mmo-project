package world

import (
	"testing"

	"mmo/server/internal/gamedata"
)

func loadProtos(t *testing.T) *gamedata.Set {
	t.Helper()
	set, err := gamedata.Load("../../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	return set
}

// The level-1 numbers every other tuning decision (mob attack, regen, the
// dummy's HP) is made against. A change to classes.yaml that moves these is a
// rebalance, and this test is what makes it a deliberate one.
func TestComputeStatsMatchesTheClassBaselines(t *testing.T) {
	set := loadProtos(t)
	cases := []struct {
		appearance       int
		name             string
		hp, sp, att, def int
	}{
		{0, "Warrior", 796, 304, 7, 4},
		{2, "Assassin", 806, 304, 7, 3},
		{4, "Sura", 806, 344, 6, 3},
		{6, "Shaman", 896, 364, 7, 4},
	}
	for _, c := range cases {
		// Both genders of a class share a row.
		for _, appearance := range []int{c.appearance, c.appearance + 1} {
			cls, s := StarterStats(set, appearance)
			if cls.Name != c.name {
				t.Errorf("appearance %d resolved to %s, want %s", appearance, cls.Name, c.name)
			}
			if s.MaxHP != c.hp || s.MaxSP != c.sp || s.AttackMin != c.att || s.AttackMax != c.att || s.Defense != c.def {
				t.Errorf("%s (appearance %d): got hp %d sp %d att %d-%d def %d, want hp %d sp %d att %d def %d",
					c.name, appearance, s.MaxHP, s.MaxSP, s.AttackMin, s.AttackMax, s.Defense, c.hp, c.sp, c.att, c.def)
			}
		}
	}
}

// items.yaml attack values finally mean something: the equipped weapon's range
// sits on top of the derived attack.
func TestWeaponAddsItsAttackRangeToDerivedAttack(t *testing.T) {
	set := loadProtos(t)
	cls := set.ClassByID(int(ClassWarrior))
	axe := set.Items[105]
	if axe == nil || axe.Name != "Battle Axe" {
		t.Fatalf("item 105 is not the Battle Axe: %+v", axe)
	}
	bare := ComputeStats(cls, 1, cls.ST, cls.HT, cls.DX, cls.IQ, nil)
	armed := ComputeStats(cls, 1, cls.ST, cls.HT, cls.DX, cls.IQ, axe)
	if armed.AttackMin != bare.AttackMin+axe.AttackMin || armed.AttackMax != bare.AttackMax+axe.AttackMax {
		t.Fatalf("armed attack %d-%d, want %d-%d", armed.AttackMin, armed.AttackMax,
			bare.AttackMin+axe.AttackMin, bare.AttackMax+axe.AttackMax)
	}
	if armed.MaxHP != bare.MaxHP || armed.Defense != bare.Defense {
		t.Fatal("a weapon changed something other than attack")
	}
}

// Every appearance the client can send resolves to a class row, and anything
// outside that range degrades to Warrior instead of indexing past the table.
func TestClassOfCoversEveryAppearance(t *testing.T) {
	set := loadProtos(t)
	for a := 0; a < PlayerAppearanceCount; a++ {
		if set.ClassByID(int(ClassOf(a))) == nil {
			t.Errorf("appearance %d has no class row", a)
		}
	}
	if ClassOf(PlayerAppearanceCount) != ClassWarrior || ClassOf(-1) != ClassWarrior {
		t.Fatal("an out-of-range appearance did not fall back to Warrior")
	}
	if ClassOf(7) != ClassShaman || ClassOf(1) != ClassWarrior {
		t.Fatal("class-major model order is not being honoured")
	}
}

// Levels and points scale the numbers the way classes.yaml says they do.
func TestLevelAndPointsRaiseTheDerivedStats(t *testing.T) {
	set := loadProtos(t)
	cls := set.ClassByID(int(ClassWarrior))
	base := ComputeStats(cls, 1, cls.ST, cls.HT, cls.DX, cls.IQ, nil)
	up := ComputeStats(cls, 2, cls.ST, cls.HT, cls.DX, cls.IQ, nil)
	if up.MaxHP != base.MaxHP+cls.HPPerLevel || up.MaxSP != base.MaxSP+cls.SPPerLevel {
		t.Errorf("a level added hp %d sp %d, want %d %d", up.MaxHP-base.MaxHP, up.MaxSP-base.MaxSP, cls.HPPerLevel, cls.SPPerLevel)
	}
	if up.AttackMin != base.AttackMin+2 || up.Defense != base.Defense+1 {
		t.Errorf("a level added attack %d defense %d, want 2 and 1", up.AttackMin-base.AttackMin, up.Defense-base.Defense)
	}
	ht := ComputeStats(cls, 1, cls.ST, cls.HT+1, cls.DX, cls.IQ, nil)
	if ht.MaxHP != base.MaxHP+cls.HPPerHT {
		t.Errorf("one HT added %d hp, want %d", ht.MaxHP-base.MaxHP, cls.HPPerHT)
	}
	iq := ComputeStats(cls, 1, cls.ST, cls.HT, cls.DX, cls.IQ+1, nil)
	if iq.MaxSP != base.MaxSP+cls.SPPerIQ {
		t.Errorf("one IQ added %d sp, want %d", iq.MaxSP-base.MaxSP, cls.SPPerIQ)
	}
}
