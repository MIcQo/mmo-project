// Package gamedata loads item, mob, drop and spawn definitions from YAML.
//
// The loaded set is immutable and published behind an atomic pointer, so a
// SIGHUP reload swaps in a whole new set without locking any reader. A zone
// actor reading definitions during a tick can never observe a half-applied
// reload.
package gamedata

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync/atomic"

	"gopkg.in/yaml.v3"
)

type Item struct {
	Vnum      int    `yaml:"vnum"`
	Name      string `yaml:"name"`
	Type      string `yaml:"type"`
	Stackable bool   `yaml:"stackable"`
	AttackMin int    `yaml:"attack_min"`
	AttackMax int    `yaml:"attack_max"`
	Heal      int    `yaml:"heal"`
	// WeaponType selects the client's attack animation set. Validated at load
	// time against the known names.
	WeaponType string `yaml:"weapon_type"`
}

type DropEntry struct {
	Vnum   int `yaml:"vnum"`
	Chance int `yaml:"chance"`
	Min    int `yaml:"min"`
	Max    int `yaml:"max"`
}

type DropTable struct {
	ID      string      `yaml:"id"`
	Entries []DropEntry `yaml:"entries"`
}

type Mob struct {
	Vnum          int     `yaml:"vnum"`
	Name          string  `yaml:"name"`
	MaxHP         int     `yaml:"max_hp"`
	AttackMin     int     `yaml:"attack_min"`
	AttackMax     int     `yaml:"attack_max"`
	Defense       int     `yaml:"defense"`
	MoveSpeed     float32 `yaml:"move_speed"`
	AttackRange   float32 `yaml:"attack_range"`
	AttackSpeedMs int     `yaml:"attack_speed_ms"`
	AggroRange    float32 `yaml:"aggro_range"`
	ChaseRange    float32 `yaml:"chase_range"`
	RespawnSec    int     `yaml:"respawn_sec"`
	Exp           int     `yaml:"exp"`
	WeaponType    string  `yaml:"weapon_type"`
	DropTable     string  `yaml:"drop_table"`
}

type Region struct {
	MinX float32 `yaml:"min_x"`
	MinY float32 `yaml:"min_y"`
	MaxX float32 `yaml:"max_x"`
	MaxY float32 `yaml:"max_y"`
}

type Spawn struct {
	MapID      int    `yaml:"map_id"`
	MobVnum    int    `yaml:"mob_vnum"`
	Count      int    `yaml:"count"`
	RespawnSec int    `yaml:"respawn_sec"`
	Region     Region `yaml:"region"`
}

// Set is one immutable snapshot of all game content.
type Set struct {
	Items      map[int]*Item
	Mobs       map[int]*Mob
	DropTables map[string]*DropTable
	Spawns     []Spawn
}

// Store publishes the current Set. Readers call Current with no locking.
type Store struct {
	dir string
	cur atomic.Pointer[Set]
}

func NewStore(dir string) (*Store, error) {
	s := &Store{dir: dir}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Current() *Set { return s.cur.Load() }

// Reload parses every proto file and swaps the result in only if all of them
// are valid, so a typo in one file can never leave the server running on a
// partially-loaded content set.
func (s *Store) Reload() error {
	set, err := Load(s.dir)
	if err != nil {
		return err
	}
	s.cur.Store(set)
	return nil
}

func Load(dir string) (*Set, error) {
	var items []Item
	if err := readYAML(filepath.Join(dir, "items.yaml"), &items); err != nil {
		return nil, err
	}
	var mobs []Mob
	if err := readYAML(filepath.Join(dir, "mobs.yaml"), &mobs); err != nil {
		return nil, err
	}
	var tables []DropTable
	if err := readYAML(filepath.Join(dir, "drops.yaml"), &tables); err != nil {
		return nil, err
	}
	var spawns []Spawn
	if err := readYAML(filepath.Join(dir, "spawns.yaml"), &spawns); err != nil {
		return nil, err
	}

	set := &Set{
		Items:      make(map[int]*Item, len(items)),
		Mobs:       make(map[int]*Mob, len(mobs)),
		DropTables: make(map[string]*DropTable, len(tables)),
		Spawns:     spawns,
	}
	for i := range items {
		if _, dup := set.Items[items[i].Vnum]; dup {
			return nil, fmt.Errorf("items.yaml: duplicate vnum %d", items[i].Vnum)
		}
		set.Items[items[i].Vnum] = &items[i]
	}
	for i := range tables {
		if _, dup := set.DropTables[tables[i].ID]; dup {
			return nil, fmt.Errorf("drops.yaml: duplicate table id %q", tables[i].ID)
		}
		set.DropTables[tables[i].ID] = &tables[i]
	}
	for i := range mobs {
		if _, dup := set.Mobs[mobs[i].Vnum]; dup {
			return nil, fmt.Errorf("mobs.yaml: duplicate vnum %d", mobs[i].Vnum)
		}
		set.Mobs[mobs[i].Vnum] = &mobs[i]
	}

	if err := set.validate(); err != nil {
		return nil, err
	}
	return set, nil
}

// KnownWeaponTypes mirrors the WeaponType constants in the world package. It
// lives here so a typo in content fails at boot rather than silently rendering
// every attack as a punch.
var KnownWeaponTypes = map[string]bool{
	"": true, "unarmed": true, "sword_1h": true, "dagger": true,
	"axe_2h": true, "staff": true, "crossbow": true,
}

// validate catches dangling cross-references at load time rather than at the
// moment a mob dies with an unknown drop table.
func (s *Set) validate() error {
	for _, it := range s.Items {
		if !KnownWeaponTypes[it.WeaponType] {
			return fmt.Errorf("item %d (%s): unknown weapon_type %q", it.Vnum, it.Name, it.WeaponType)
		}
		if it.Type == "weapon" && it.WeaponType == "" {
			return fmt.Errorf("item %d (%s) is a weapon but has no weapon_type", it.Vnum, it.Name)
		}
	}
	for _, t := range s.DropTables {
		for _, e := range t.Entries {
			if _, ok := s.Items[e.Vnum]; !ok {
				return fmt.Errorf("drop table %q references unknown item vnum %d", t.ID, e.Vnum)
			}
			if e.Chance < 0 || e.Chance > 100 {
				return fmt.Errorf("drop table %q: chance %d is not a percentage", t.ID, e.Chance)
			}
			if e.Min < 1 || e.Max < e.Min {
				return fmt.Errorf("drop table %q: bad count range %d..%d", t.ID, e.Min, e.Max)
			}
		}
	}
	for _, m := range s.Mobs {
		if !KnownWeaponTypes[m.WeaponType] {
			return fmt.Errorf("mob %d (%s): unknown weapon_type %q", m.Vnum, m.Name, m.WeaponType)
		}
		if m.MaxHP <= 0 {
			return fmt.Errorf("mob %d (%s): max_hp must be positive", m.Vnum, m.Name)
		}
		if m.DropTable == "" {
			continue
		}
		if _, ok := s.DropTables[m.DropTable]; !ok {
			return fmt.Errorf("mob %d (%s) references unknown drop table %q", m.Vnum, m.Name, m.DropTable)
		}
	}
	for i, sp := range s.Spawns {
		if _, ok := s.Mobs[sp.MobVnum]; !ok {
			return fmt.Errorf("spawns.yaml entry %d references unknown mob vnum %d", i, sp.MobVnum)
		}
		if sp.Count <= 0 {
			return fmt.Errorf("spawns.yaml entry %d: count must be positive", i)
		}
		if sp.Region.MaxX < sp.Region.MinX || sp.Region.MaxY < sp.Region.MinY {
			return fmt.Errorf("spawns.yaml entry %d: inverted region", i)
		}
	}
	return nil
}

// RolledDrop is one concrete stack produced by a drop roll.
type RolledDrop struct {
	Vnum  int
	Count int
}

// RollDrops evaluates a drop table. Each entry is an independent roll, so one
// kill may yield several stacks.
func (s *Set) RollDrops(tableID string, rng *rand.Rand) []RolledDrop {
	t, ok := s.DropTables[tableID]
	if !ok {
		return nil
	}
	var out []RolledDrop
	for _, e := range t.Entries {
		if rng.IntN(100) >= e.Chance {
			continue
		}
		count := e.Min
		if e.Max > e.Min {
			count += rng.IntN(e.Max - e.Min + 1)
		}
		out = append(out, RolledDrop{Vnum: e.Vnum, Count: count})
	}
	return out
}

func readYAML(path string, out any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if err := yaml.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return nil
}
