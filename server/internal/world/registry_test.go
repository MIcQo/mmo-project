package world

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mmo/server/internal/gamedata"
)

func createTestRegistry(t *testing.T) *Registry {
	t.Helper()
	os.Setenv("MMO_CHANNELS", "2")
	defer os.Unsetenv("MMO_CHANNELS")

	dir := filepath.Join("..", "..", "data")
	store, err := gamedata.NewStore(filepath.Join(dir, "protos"))
	if err != nil {
		t.Fatalf("load store: %v", err)
	}

	reg, err := LoadRegistry(dir, store, nil, nil, 50*time.Millisecond, 256, 30*time.Second)
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	return reg
}

func TestRegistryChannels(t *testing.T) {
	reg := createTestRegistry(t)

	if reg.ChannelCount() != 2 {
		t.Fatalf("expected 2 channels, got %d", reg.ChannelCount())
	}

	// CH1 Map 1 should have ID 1, CH2 Map 1 should have ID 1001
	z1 := reg.GetChannelMap(1, 1)
	if z1 == nil {
		t.Fatal("CH1 Map 1 not found")
	}
	if z1.ID != 1 || z1.ChannelID != 1 || z1.MapID != 1 {
		t.Fatalf("z1 unexpected fields: ID=%d Channel=%d MapID=%d", z1.ID, z1.ChannelID, z1.MapID)
	}

	z2 := reg.GetChannelMap(2, 1)
	if z2 == nil {
		t.Fatal("CH2 Map 1 not found")
	}
	if z2.ID != 1001 || z2.ChannelID != 2 || z2.MapID != 1 {
		t.Fatalf("z2 unexpected fields: ID=%d Channel=%d MapID=%d", z2.ID, z2.ChannelID, z2.MapID)
	}

	// Both zones must be distinct actors
	if z1 == z2 {
		t.Fatal("CH1 and CH2 shared the same zone pointer!")
	}

	// Get(1) vs Get(1001)
	if reg.Get(1) != z1 {
		t.Fatal("reg.Get(1) != z1")
	}
	if reg.Get(1001) != z2 {
		t.Fatal("reg.Get(1001) != z2")
	}
}

func TestRegistryDynamicInstanceLifecycle(t *testing.T) {
	reg := createTestRegistry(t)

	inst, err := reg.CreateInstance(2, 1, 42, 1, 128, 128)
	if err != nil {
		t.Fatalf("create instance: %v", err)
	}

	if !inst.IsInstance {
		t.Fatal("expected IsInstance to be true")
	}
	if inst.ID < 10000 {
		t.Fatalf("expected instance ID >= 10000, got %d", inst.ID)
	}
	if inst.OwnerID != 42 {
		t.Fatalf("expected OwnerID 42, got %d", inst.OwnerID)
	}
	if inst.FallbackMap != 1 || inst.FallbackX != 128 || inst.FallbackY != 128 {
		t.Fatalf("fallback coordinates mismatch")
	}

	if !reg.Has(inst.ID) {
		t.Fatal("registry does not have instance")
	}

	// Auto-teardown when empty: simulate empty for > 5 seconds
	inst.emptySince = time.Now().Add(-6 * time.Second)
	inst.tick()
	if !inst.teardownRequested {
		t.Fatal("expected teardownRequested after 6 seconds of being empty")
	}

	// Destroy instance
	if err := reg.DestroyInstance(inst.ID); err != nil {
		t.Fatalf("destroy instance: %v", err)
	}
	if reg.Has(inst.ID) {
		t.Fatal("registry still has destroyed instance")
	}
}

func TestTeleportSelectValidation(t *testing.T) {
	reg := createTestRegistry(t)
	z := reg.GetChannelMap(1, 1)

	// Add NPC 9012 (Teleporter) to zone slab
	npc := z.slab.Alloc()
	npc.Kind = KindNPC
	npc.Vnum = 9012
	npc.Name = "Teleporter"
	npc.X, npc.Y = 126, 126

	// Add player close to NPC
	player := z.slab.Alloc()
	player.Kind = KindPlayer
	player.charID = 100
	player.connID = 55
	player.level = 1
	player.gold = 500
	player.HP = 100
	player.MaxHP = 100
	player.X, player.Y = 126, 127
	z.byConn[player.connID] = player.ID

	// 1. Teleport to Highlands requires level 3 and 1000 Yang (player is lvl 1, 500 Yang)
	z.onTeleportSelect(CmdTeleportSelect{
		ConnID:         player.connID,
		NpcEntityID:    uint32(npc.ID),
		DestinationIdx: 0, // Highlands
	})

	if player.warping {
		t.Fatal("player level 1 warped despite min_level 3 requirement")
	}

	// Level up player to 5, but still not enough Yang (500 < 1000)
	player.level = 5
	z.onTeleportSelect(CmdTeleportSelect{
		ConnID:         player.connID,
		NpcEntityID:    uint32(npc.ID),
		DestinationIdx: 0,
	})

	if player.warping {
		t.Fatal("player warped despite having only 500 Yang when 1000 required")
	}

	// Give enough Yang (1500 Yang)
	player.gold = 1500
	z.onTeleportSelect(CmdTeleportSelect{
		ConnID:         player.connID,
		NpcEntityID:    uint32(npc.ID),
		DestinationIdx: 0,
	})

	if !player.warping {
		t.Fatal("player failed to warp with sufficient level and Yang")
	}
	if player.gold != 500 {
		t.Fatalf("expected player gold 500 after 1000 Yang fare, got %d", player.gold)
	}
	if len(z.pendingWarps) != 1 {
		t.Fatalf("expected 1 pending warp, got %d", len(z.pendingWarps))
	}
	warp := z.pendingWarps[0]
	if warp.warp.TargetMap != 2 || warp.warp.TargetX != 80 || warp.warp.TargetY != 64 {
		t.Fatalf("warp destination mismatch: target_map=%d (%.1f, %.1f)", warp.warp.TargetMap, warp.warp.TargetX, warp.warp.TargetY)
	}
}

func TestChangeChannelCommand(t *testing.T) {
	reg := createTestRegistry(t)
	z := reg.GetChannelMap(1, 1)

	player := z.slab.Alloc()
	player.Kind = KindPlayer
	player.charID = 101
	player.connID = 66
	player.level = 5
	player.HP = 100
	player.MaxHP = 100
	player.X, player.Y = 120, 120
	z.byConn[player.connID] = player.ID

	// Same channel -> ignored / rejected
	z.onChangeChannel(CmdChangeChannel{
		ConnID:        player.connID,
		TargetChannel: 1,
	})
	if player.warping || len(z.pendingWarps) > 0 {
		t.Fatal("changing to same channel should not queue a warp")
	}

	// Change to CH2 -> queues warp to same coordinates on channel 2
	z.onChangeChannel(CmdChangeChannel{
		ConnID:        player.connID,
		TargetChannel: 2,
	})
	if !player.warping {
		t.Fatal("changing to CH2 should mark player as warping")
	}
	if len(z.pendingWarps) != 1 {
		t.Fatalf("expected 1 pending warp, got %d", len(z.pendingWarps))
	}
	if z.pendingWarps[0].targetChannel != 2 {
		t.Fatalf("expected targetChannel 2, got %d", z.pendingWarps[0].targetChannel)
	}
}
