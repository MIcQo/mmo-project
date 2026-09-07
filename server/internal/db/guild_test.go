package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestGuildLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	now := time.Now().UnixNano()
	master := newTestCharacter(t, pool, fmt.Sprintf("gm_%d", now))
	member := newTestCharacter(t, pool, fmt.Sprintf("mb_%d", now))

	guildName := fmt.Sprintf("Gld_%d", now%1000000000)

	// Attempt create when master level < 40 -> should fail
	_, err := CreateGuild(ctx, pool, master.ID, guildName, 200000)
	if err != ErrGuildLevelTooLow {
		t.Fatalf("expected ErrGuildLevelTooLow, got %v", err)
	}

	// Set level 40 and 500,000 gold
	_, err = pool.Exec(ctx, `UPDATE characters SET level = 40, gold = 500000 WHERE id = $1`, master.ID)
	if err != nil {
		t.Fatalf("set master level/gold: %v", err)
	}

	// Create guild successfully
	g, err := CreateGuild(ctx, pool, master.ID, guildName, 200000)
	if err != nil {
		t.Fatalf("create guild: %v", err)
	}
	if g.Name != guildName {
		t.Errorf("expected guild name %s, got %s", guildName, g.Name)
	}
	if g.MasterID != master.ID {
		t.Errorf("expected master id %d, got %d", master.ID, g.MasterID)
	}
	if len(g.Members) != 1 || g.Members[0].CharID != master.ID {
		t.Errorf("expected master as member, got %+v", g.Members)
	}

	// Check master gold deducted: 500000 - 200000 = 300000
	var masterGold int64
	_ = pool.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1`, master.ID).Scan(&masterGold)
	if masterGold != 300000 {
		t.Errorf("expected master gold 300000, got %d", masterGold)
	}

	// Add member
	err = AddGuildMember(ctx, pool, g.ID, member.ID, 1)
	if err != nil {
		t.Fatalf("add guild member: %v", err)
	}

	// Verify cannot add again
	err = AddGuildMember(ctx, pool, g.ID, member.ID, 1)
	if err != ErrAlreadyInGuild {
		t.Fatalf("expected ErrAlreadyInGuild, got %v", err)
	}

	// Load member's guild
	mg, err := LoadCharacterGuild(ctx, pool, member.ID)
	if err != nil {
		t.Fatalf("load character guild: %v", err)
	}
	if mg == nil || mg.ID != g.ID {
		t.Fatalf("expected member guild id %d, got %+v", g.ID, mg)
	}
	if len(mg.Members) != 2 {
		t.Errorf("expected 2 members, got %d", len(mg.Members))
	}

	// Remove member
	err = RemoveGuildMember(ctx, pool, g.ID, member.ID)
	if err != nil {
		t.Fatalf("remove member: %v", err)
	}

	mgAfter, err := LoadCharacterGuild(ctx, pool, member.ID)
	if err != nil {
		t.Fatalf("load member guild after remove: %v", err)
	}
	if mgAfter != nil {
		t.Errorf("expected nil guild after remove, got %+v", mgAfter)
	}
}
