package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestCommunityFriendsAndBlocks(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100_000_000)
	uname := "p18comm" + suffix
	charName := "P18Comm" + suffix

	var accID int64
	err := pool.QueryRow(ctx, `INSERT INTO accounts (username, password_hash) VALUES ($1, 'hash') RETURNING id`, uname).Scan(&accID)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1`, accID)
	})

	var charID int64
	err = pool.QueryRow(ctx, `INSERT INTO characters (account_id, name, level, x, y) VALUES ($1, $2, 1, 128, 128) RETURNING id`, accID, charName).Scan(&charID)
	if err != nil {
		t.Fatalf("create char: %v", err)
	}

	// Add 3 friends
	if err := AddFriend(ctx, pool, charID, "Alice"); err != nil {
		t.Fatalf("AddFriend Alice: %v", err)
	}
	if err := AddFriend(ctx, pool, charID, "Bob"); err != nil {
		t.Fatalf("AddFriend Bob: %v", err)
	}
	if err := AddFriend(ctx, pool, charID, "Charlie"); err != nil {
		t.Fatalf("AddFriend Charlie: %v", err)
	}

	friends, err := GetFriends(ctx, pool, charID)
	if err != nil {
		t.Fatalf("GetFriends: %v", err)
	}
	if len(friends) != 3 {
		t.Fatalf("expected 3 friends, got %d", len(friends))
	}

	// Remove friend
	if err := RemoveFriend(ctx, pool, charID, "Bob"); err != nil {
		t.Fatalf("RemoveFriend Bob: %v", err)
	}
	friendsAfter, _ := GetFriends(ctx, pool, charID)
	if len(friendsAfter) != 2 || friendsAfter[0] != "Alice" || friendsAfter[1] != "Charlie" {
		t.Fatalf("expected Alice and Charlie, got %v", friendsAfter)
	}

	// Blocks
	if err := AddBlock(ctx, pool, charID, "Griefer1"); err != nil {
		t.Fatalf("AddBlock Griefer1: %v", err)
	}
	blocks, err := GetBlocks(ctx, pool, charID)
	if err != nil {
		t.Fatalf("GetBlocks: %v", err)
	}
	if len(blocks) != 1 || blocks[0] != "Griefer1" {
		t.Fatalf("expected Griefer1, got %v", blocks)
	}
	if err := RemoveBlock(ctx, pool, charID, "Griefer1"); err != nil {
		t.Fatalf("RemoveBlock: %v", err)
	}
	blocksAfter, _ := GetBlocks(ctx, pool, charID)
	if len(blocksAfter) != 0 {
		t.Fatalf("expected 0 blocks, got %d", len(blocksAfter))
	}
}
