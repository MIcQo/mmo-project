package db

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// testPool connects to the development database. These tests exercise real
// transaction semantics -- particularly the pickup race -- which a fake cannot
// reproduce, so they are skipped rather than mocked when no database is up.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("MMO_DB_URL")
	if url == "" {
		url = "postgres://mmo:mmo@localhost:5433/mmo?sslmode=disable"
	}
	pool, err := Open(context.Background(), url)
	if err != nil {
		t.Skipf("no database at %s: %v", url, err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(context.Background(), pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

// newTestCharacter creates a throwaway account+character and removes them (and
// everything cascading from them) when the test ends.
func newTestCharacter(t *testing.T, pool *pgxpool.Pool, suffix string) Character {
	t.Helper()
	ctx := context.Background()
	accID, err := CreateAccount(ctx, pool, "test_"+suffix, "not-a-real-hash")
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1`, accID)
	})
	c, err := CreateCharacter(ctx, pool, accID, "Char"+suffix, 1, 10, 10, 100)
	if err != nil {
		t.Fatalf("create character: %v", err)
	}
	return c
}

func TestDropThenPickupTransfersOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "pickup")

	drop, err := CreateGroundDrop(ctx, pool, 1, 42.5, 17.25, 101, 3)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}

	// Before pickup the item must be visible to zone hydration.
	ground, err := LoadGroundItems(ctx, pool, 1)
	if err != nil {
		t.Fatalf("load ground items: %v", err)
	}
	if !containsGround(ground, drop.GroundID) {
		t.Fatal("freshly created drop is not visible to LoadGroundItems")
	}

	item, err := PickupGroundItem(ctx, pool, drop.GroundID, ch.ID)
	if err != nil {
		t.Fatalf("pickup: %v", err)
	}
	if item.Vnum != 101 || item.Count != 3 || item.InstanceID != drop.InstanceID {
		t.Fatalf("picked up %+v, want vnum 101 count 3 instance %d", item, drop.InstanceID)
	}

	inv, err := LoadInventory(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load inventory: %v", err)
	}
	if len(inv) != 1 || inv[0].InstanceID != drop.InstanceID {
		t.Fatalf("inventory = %+v, want the picked-up instance", inv)
	}

	ground, _ = LoadGroundItems(ctx, pool, 1)
	if containsGround(ground, drop.GroundID) {
		t.Fatal("ground item still present after pickup")
	}
}

// The headline durability property, at the storage layer: nothing in this test
// holds in-memory state, so a pass means the data really is in Postgres.
func TestPickedUpItemIsReadableByAFreshConnection(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "restart")

	drop, err := CreateGroundDrop(ctx, pool, 1, 5, 5, 202, 1)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	if _, err := PickupGroundItem(ctx, pool, drop.GroundID, ch.ID); err != nil {
		t.Fatalf("pickup: %v", err)
	}

	// A brand new pool stands in for a restarted process.
	fresh := testPool(t)
	inv, err := LoadInventory(ctx, fresh, ch.ID)
	if err != nil {
		t.Fatalf("load inventory on fresh pool: %v", err)
	}
	if len(inv) != 1 || inv[0].Vnum != 202 {
		t.Fatalf("inventory after reconnect = %+v, want one vnum 202", inv)
	}
}

// Two players clicking the same drop: exactly one wins, and the loser gets a
// clean ErrGroundItemGone rather than a duplicated item.
func TestConcurrentPickupHasExactlyOneWinner(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	a := newTestCharacter(t, pool, "racer_a")
	b := newTestCharacter(t, pool, "racer_b")

	drop, err := CreateGroundDrop(ctx, pool, 1, 1, 1, 303, 1)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}

	var wg sync.WaitGroup
	results := make([]error, 2)
	owners := []int64{a.ID, b.ID}
	start := make(chan struct{})
	for i := range owners {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, results[i] = PickupGroundItem(context.Background(), pool, drop.GroundID, owners[i])
		}(i)
	}
	close(start)
	wg.Wait()

	wins, gone := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrGroundItemGone):
			gone++
		default:
			t.Fatalf("unexpected pickup error: %v", err)
		}
	}
	if wins != 1 || gone != 1 {
		t.Fatalf("wins = %d, gone = %d; want exactly 1 of each", wins, gone)
	}

	var owned int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM item_instances WHERE id = $1 AND owner_char_id IS NOT NULL`,
		drop.InstanceID).Scan(&owned); err != nil {
		t.Fatalf("count owners: %v", err)
	}
	if owned != 1 {
		t.Fatalf("item has %d owning rows, want 1", owned)
	}
}

func TestPickupOfMissingGroundItemIsGone(t *testing.T) {
	pool := testPool(t)
	ch := newTestCharacter(t, pool, "missing")
	_, err := PickupGroundItem(context.Background(), pool, 999999999, ch.ID)
	if !errors.Is(err, ErrGroundItemGone) {
		t.Fatalf("err = %v, want ErrGroundItemGone", err)
	}
}

func TestDuplicateUsernameRejected(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	id, err := CreateAccount(ctx, pool, "test_dupe", "hash")
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1`, id) })

	if _, err := CreateAccount(ctx, pool, "test_dupe", "hash"); !errors.Is(err, ErrDuplicateUsername) {
		t.Fatalf("err = %v, want ErrDuplicateUsername", err)
	}
}

func containsGround(items []GroundItem, id int64) bool {
	for _, g := range items {
		if g.GroundID == id {
			return true
		}
	}
	return false
}
