package db

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestExecuteTradeSuccess(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	now := time.Now().UnixNano()
	c1 := newTestCharacter(t, pool, fmt.Sprintf("tr1_%d", now))
	c2 := newTestCharacter(t, pool, fmt.Sprintf("tr2_%d", now))

	// Setup initial gold: c1 has 500, c2 has 1000
	_, err := pool.Exec(ctx, `UPDATE characters SET gold = 500 WHERE id = $1`, c1.ID)
	if err != nil {
		t.Fatalf("set c1 gold: %v", err)
	}
	_, err = pool.Exec(ctx, `UPDATE characters SET gold = 1000 WHERE id = $1`, c2.ID)
	if err != nil {
		t.Fatalf("set c2 gold: %v", err)
	}

	// Insert items: c1 has sword (vnum 10) in slot 0, c2 has potion (vnum 27001) in slot 0
	_, err = pool.Exec(ctx, `
		INSERT INTO item_instances (vnum, count, owner_char_id, "window", slot)
		VALUES (10, 1, $1, 0, 0)`, c1.ID)
	if err != nil {
		t.Fatalf("insert c1 item: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO item_instances (vnum, count, owner_char_id, "window", slot)
		VALUES (27001, 5, $1, 0, 0)`, c2.ID)
	if err != nil {
		t.Fatalf("insert c2 item: %v", err)
	}

	p1 := TradeParticipant{
		CharID: c1.ID,
		Gold:   100,
		Offers: []TradeItemOffer{{TradeSlot: 0, InvSlot: 0, Count: 1}},
	}
	p2 := TradeParticipant{
		CharID: c2.ID,
		Gold:   200,
		Offers: []TradeItemOffer{{TradeSlot: 0, InvSlot: 0, Count: 5}},
	}

	res, err := ExecuteTrade(ctx, pool, p1, p2)
	if err != nil {
		t.Fatalf("execute trade: %v", err)
	}

	// c1: 500 - 100 + 200 = 600
	if res.Char1Gold != 600 {
		t.Errorf("expected c1 gold 600, got %d", res.Char1Gold)
	}
	// c2: 1000 - 200 + 100 = 900
	if res.Char2Gold != 900 {
		t.Errorf("expected c2 gold 900, got %d", res.Char2Gold)
	}

	// Check c1 now owns potion
	var c1Vnum int
	err = pool.QueryRow(ctx, `SELECT vnum FROM item_instances WHERE owner_char_id = $1 AND "window" = 0`, c1.ID).Scan(&c1Vnum)
	if err != nil {
		t.Fatalf("query c1 items: %v", err)
	}
	if c1Vnum != 27001 {
		t.Errorf("expected c1 to own potion (27001), got %d", c1Vnum)
	}

	// Check c2 now owns sword
	var c2Vnum int
	err = pool.QueryRow(ctx, `SELECT vnum FROM item_instances WHERE owner_char_id = $1 AND "window" = 0`, c2.ID).Scan(&c2Vnum)
	if err != nil {
		t.Fatalf("query c2 items: %v", err)
	}
	if c2Vnum != 10 {
		t.Errorf("expected c2 to own sword (10), got %d", c2Vnum)
	}
}

func TestExecuteTradeRollbackOnInsufficientGold(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	now := time.Now().UnixNano()
	c1 := newTestCharacter(t, pool, fmt.Sprintf("trf1_%d", now))
	c2 := newTestCharacter(t, pool, fmt.Sprintf("trf2_%d", now))

	_, _ = pool.Exec(ctx, `UPDATE characters SET gold = 50 WHERE id = $1`, c1.ID)
	_, _ = pool.Exec(ctx, `UPDATE characters SET gold = 100 WHERE id = $1`, c2.ID)

	p1 := TradeParticipant{CharID: c1.ID, Gold: 500, Offers: nil}
	p2 := TradeParticipant{CharID: c2.ID, Gold: 50, Offers: nil}

	_, err := ExecuteTrade(ctx, pool, p1, p2)
	if err == nil {
		t.Fatal("expected error on insufficient gold, got nil")
	}

	// Verify gold is completely untouched
	var g1, g2 int64
	_ = pool.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1`, c1.ID).Scan(&g1)
	_ = pool.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1`, c2.ID).Scan(&g2)
	if g1 != 50 || g2 != 100 {
		t.Errorf("gold modified despite rollback: g1=%d, g2=%d", g1, g2)
	}
}

func TestBuyPrivateShopItem(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	now := time.Now().UnixNano()
	seller := newTestCharacter(t, pool, fmt.Sprintf("sel_%d", now))
	buyer := newTestCharacter(t, pool, fmt.Sprintf("buy_%d", now))

	_, _ = pool.Exec(ctx, `UPDATE characters SET gold = 0 WHERE id = $1`, seller.ID)
	_, _ = pool.Exec(ctx, `UPDATE characters SET gold = 1000 WHERE id = $1`, buyer.ID)

	_, err := pool.Exec(ctx, `
		INSERT INTO item_instances (vnum, count, owner_char_id, "window", slot)
		VALUES (10, 1, $1, 0, 5)`, seller.ID)
	if err != nil {
		t.Fatalf("insert seller item: %v", err)
	}

	boughtItem, buyerGold, sellerGold, err := BuyPrivateShopItem(ctx, pool, buyer.ID, seller.ID, 5, 350)
	if err != nil {
		t.Fatalf("buy private shop item: %v", err)
	}

	if boughtItem.Vnum != 10 {
		t.Errorf("expected vnum 10, got %d", boughtItem.Vnum)
	}
	if buyerGold != 650 {
		t.Errorf("expected buyer gold 650, got %d", buyerGold)
	}
	if sellerGold != 350 {
		t.Errorf("expected seller gold 350, got %d", sellerGold)
	}

	// Check owner transferred in DB
	var ownerID int64
	err = pool.QueryRow(ctx, `SELECT owner_char_id FROM item_instances WHERE id = $1`, boughtItem.InstanceID).Scan(&ownerID)
	if err != nil || ownerID != buyer.ID {
		t.Errorf("expected owner %d, got %d (err: %v)", buyer.ID, ownerID, err)
	}
}
