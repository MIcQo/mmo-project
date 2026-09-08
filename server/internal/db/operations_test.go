package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAccountAndCharacterGMAndBan(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool := testPool(t)
	uname := fmt.Sprintf("gmuser_%d", time.Now().UnixNano())
	acctID, err := CreateAccount(ctx, pool, uname, "hash")
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1`, acctID)
	})

	acct, err := FindAccountByUsername(ctx, pool, uname)
	if err != nil {
		t.Fatalf("FindAccountByUsername: %v", err)
	}
	if acct.IsGM || acct.IsBanned {
		t.Fatalf("new account should not be GM or banned: %+v", acct)
	}

	// Make GM
	if err := SetAccountGM(ctx, pool, acctID, true); err != nil {
		t.Fatalf("SetAccountGM: %v", err)
	}
	acct, err = FindAccountByUsername(ctx, pool, uname)
	if err != nil || !acct.IsGM {
		t.Fatalf("expected IsGM=true, got err=%v, acct=%+v", err, acct)
	}

	// Ban account
	if err := SetAccountBanned(ctx, pool, acctID, true, "speedhack"); err != nil {
		t.Fatalf("SetAccountBanned: %v", err)
	}
	banned, reason, err := IsAccountBanned(ctx, pool, acctID)
	if err != nil || !banned || reason != "speedhack" {
		t.Fatalf("expected banned=true, reason=speedhack, got banned=%v, reason=%q, err=%v", banned, reason, err)
	}

	// Create character and test SetCharacterGM
	charName := fmt.Sprintf("GMChar_%d", time.Now().UnixNano())
	c, err := CreateCharacter(ctx, pool, NewCharacter{
		AccountID: acctID,
		Name:      charName,
		MapID:     1,
		X:         100,
		Y:         100,
		MaxHP:     500,
		MaxSP:     100,
	})
	if err != nil {
		t.Fatalf("CreateCharacter: %v", err)
	}
	if c.IsGM {
		t.Fatalf("fresh character should have IsGM=false")
	}

	if err := SetCharacterGM(ctx, pool, c.ID, true); err != nil {
		t.Fatalf("SetCharacterGM: %v", err)
	}
	loaded, err := LoadCharacter(ctx, pool, acctID, c.ID)
	if err != nil || !loaded.IsGM {
		t.Fatalf("expected loaded IsGM=true, got %v, err=%v", loaded.IsGM, err)
	}
}
