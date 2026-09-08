package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mmo/server/internal/gamedata"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

func TestPhase11MobLevelsEnforced(t *testing.T) {
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	if len(set.Mobs) == 0 {
		t.Fatal("expected mobs to be loaded")
	}

	// 1. All declared mobs must have positive level
	for vnum, m := range set.Mobs {
		if m.Level <= 0 {
			t.Fatalf("mob %d (%s) has level %d, want > 0", vnum, m.Name, m.Level)
		}
	}

	// 2. Validate rejects any mob with Level <= 0 when loaded from directory
	tmpDir := t.TempDir()
	entries, err := os.ReadDir("../data/protos")
	if err != nil {
		t.Fatalf("read protos dir: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join("../data/protos", entry.Name()))
		if err != nil {
			t.Fatalf("read proto %s: %v", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, entry.Name()), data, 0644); err != nil {
			t.Fatalf("write tmp proto %s: %v", entry.Name(), err)
		}
	}
	invalidMobYAML := `- vnum: 1001
  name: "Invalid Wolf"
  rank: wild
  level: 0
  max_hp: 100
  attack_min: 10
  attack_max: 20
  defense: 5
  move_speed: 3.0
  attack_range: 2.0
  attack_speed_ms: 1000
  weapon_type: sword
  exp: 50
  yang_min: 10
  yang_max: 20
`
	if err := os.WriteFile(filepath.Join(tmpDir, "mobs.yaml"), []byte(invalidMobYAML), 0644); err != nil {
		t.Fatalf("write invalid mobs.yaml: %v", err)
	}
	if _, err := gamedata.Load(tmpDir); err == nil {
		t.Fatal("expected gamedata.Load to fail when mob level is 0, got nil")
	}
}

func TestPhase11DungeonValidationAtBoot(t *testing.T) {
	if _, err := gamedata.Load("../data/protos"); err != nil {
		t.Fatalf("load protos: %v", err)
	}

	// 1. Gamedata dungeon validation requires positive duration
	tmpDir := t.TempDir()
	entries, err := os.ReadDir("../data/protos")
	if err != nil {
		t.Fatalf("read protos dir: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join("../data/protos", entry.Name()))
		if err != nil {
			t.Fatalf("read proto %s: %v", entry.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, entry.Name()), data, 0644); err != nil {
			t.Fatalf("write tmp proto %s: %v", entry.Name(), err)
		}
	}
	invalidDungeonYAML := `- vnum: 1
  name: "Demon Tower"
  duration_sec: 0
  template_map: 2
  fallback_map: 1
  fallback_x: 128.0
  fallback_y: 128.0
  entry_npc: 9001
`
	if err := os.WriteFile(filepath.Join(tmpDir, "dungeons.yaml"), []byte(invalidDungeonYAML), 0644); err != nil {
		t.Fatalf("write invalid dungeons.yaml: %v", err)
	}
	if _, err := gamedata.Load(tmpDir); err == nil {
		t.Fatal("expected gamedata.Load to fail when dungeon duration is 0, got nil")
	}
}

func TestPhase11MetinTenWaveSchedule(t *testing.T) {
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}

	// Check Metin 2001 (Metin of Sorrow) and 2002 (Metin of Combat)
	for _, vnum := range []int{2001, 2002} {
		m := set.Mobs[vnum]
		if m == nil {
			t.Fatalf("missing metin %d", vnum)
		}
		if len(m.Waves) != 10 {
			t.Fatalf("metin %d has %d waves, want 10", vnum, len(m.Waves))
		}

		wantThresholds := []int{90, 80, 70, 60, 50, 40, 30, 20, 10, 5}
		wantCounts := []int{1, 1, 2, 2, 2, 2, 3, 3, 3, 3}

		for i, w := range m.Waves {
			if w.AtHPPct != wantThresholds[i] {
				t.Errorf("metin %d wave %d: threshold = %d%%, want %d%%", vnum, i, w.AtHPPct, wantThresholds[i])
			}
			if w.Count != wantCounts[i] {
				t.Errorf("metin %d wave %d: count = %d, want %d", vnum, i, w.Count, wantCounts[i])
			}
		}
	}
}

func TestPhase11NinjaClassAndAppearance(t *testing.T) {
	// 1. ClassOf mapping: Ninja Male = 2, Ninja Female = 3
	if got := world.ClassOf(2); got != world.ClassNinja {
		t.Fatalf("ClassOf(2) = %d, want ClassNinja (%d)", got, world.ClassNinja)
	}
	if got := world.ClassOf(3); got != world.ClassNinja {
		t.Fatalf("ClassOf(3) = %d, want ClassNinja (%d)", got, world.ClassNinja)
	}
	if world.ClassNinja != world.ClassAssassin {
		t.Fatalf("ClassNinja (%d) != ClassAssassin (%d)", world.ClassNinja, world.ClassAssassin)
	}

	// 2. Class definition and skill trees
	set, err := gamedata.Load("../data/protos")
	if err != nil {
		t.Fatalf("load protos: %v", err)
	}
	ninjaClass := set.ClassByID(int(world.ClassNinja))
	if ninjaClass == nil {
		t.Fatal("missing Ninja class")
	}
	if ninjaClass.Name != "Ninja" {
		t.Fatalf("class name = %q, want Ninja", ninjaClass.Name)
	}
	if len(ninjaClass.Trees) != 2 {
		t.Fatalf("ninja has %d trees, want 2", len(ninjaClass.Trees))
	}
	if ninjaClass.Trees[0].Name != "Blade-Fight Force" {
		t.Errorf("tree 1 = %q, want Blade-Fight Force", ninjaClass.Trees[0].Name)
	}
	if ninjaClass.Trees[1].Name != "Archery Force" {
		t.Errorf("tree 2 = %q, want Archery Force", ninjaClass.Trees[1].Name)
	}

	// 3. E2E: Create Ninja character and log in
	srv := StartServer(t)
	pool := TestPool(t)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "ninja" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'ninja%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "password123"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Ninja" + suffix, Appearance: 2, Empire: 1})
	c.AwaitOp(protocol.OpCreateCharacterResult)

	chars := awaitPopulatedCharList(c)
	if len(chars.Chars) == 0 {
		t.Fatal("character list empty")
	}
	c.Send(&protocol.CharSelect{CharID: chars.Chars[0].ID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	if enter.Vnum != 2 {
		t.Fatalf("EnterWorld vnum = %d, want 2", enter.Vnum)
	}
}
