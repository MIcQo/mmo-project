package db

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// testTTL is long enough that nothing in these tests expires mid-run; the tests
// that care about expiry set their own deadline directly.
const testTTL = time.Hour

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
	c, err := CreateCharacter(ctx, pool, NewCharacter{
		AccountID: accID, Name: "Char" + suffix, MapID: 1, X: 10, Y: 10,
		ST: 6, HT: 4, DX: 3, IQ: 3, MaxHP: 796, MaxSP: 304,
	})
	if err != nil {
		t.Fatalf("create character: %v", err)
	}
	return c
}

func TestDropThenPickupTransfersOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "pickup")

	drop, err := CreateGroundDrop(ctx, pool, 1, 42.5, 17.25, 101, 3, testTTL)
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

	item, err := PickupGroundItem(ctx, pool, drop.GroundID, ch.ID, false)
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

	drop, err := CreateGroundDrop(ctx, pool, 1, 5, 5, 202, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	if _, err := PickupGroundItem(ctx, pool, drop.GroundID, ch.ID, false); err != nil {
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

	drop, err := CreateGroundDrop(ctx, pool, 1, 1, 1, 303, 1, testTTL)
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
			_, results[i] = PickupGroundItem(context.Background(), pool, drop.GroundID, owners[i], false)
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
	_, err := PickupGroundItem(context.Background(), pool, 999999999, ch.ID, false)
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

// ---------------------------------------------------------------- expiry

// expireNow backdates a drop's deadline so a test can watch it expire without
// waiting for one.
func expireNow(t *testing.T, pool *pgxpool.Pool, groundID int64) {
	t.Helper()
	if _, err := pool.Exec(context.Background(),
		`UPDATE ground_items SET expires_at = now() - INTERVAL '1 second' WHERE id = $1`,
		groundID); err != nil {
		t.Fatalf("backdate drop: %v", err)
	}
}

func itemExists(t *testing.T, pool *pgxpool.Pool, instanceID int64) bool {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(),
		`SELECT count(*) FROM item_instances WHERE id = $1`, instanceID).Scan(&n); err != nil {
		t.Fatalf("count item instances: %v", err)
	}
	return n > 0
}

// The defect this guards against is silent and unrecoverable: expiry firing on a
// drop somebody already picked up would delete the item out of their bag. The
// delete, not a lock, is what stops it -- the pickup transaction has already
// removed the ground row, so the sweep finds nothing to act on.
func TestExpiringAPickedUpDropLeavesTheItemInTheBag(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "expire_race")

	drop, err := CreateGroundDrop(ctx, pool, 1, 3, 3, 101, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	if _, err := PickupGroundItem(ctx, pool, drop.GroundID, ch.ID, false); err != nil {
		t.Fatalf("pickup: %v", err)
	}

	// The sweep arrives late, still holding the ground id it saw.
	if err := DeleteGroundItem(ctx, pool, drop.GroundID); err != nil {
		t.Fatalf("expire an already-looted drop: %v", err)
	}

	inv, err := LoadInventory(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load inventory: %v", err)
	}
	if len(inv) != 1 || inv[0].InstanceID != drop.InstanceID {
		t.Fatalf("expiry destroyed an item that was already in a player's bag: inventory = %+v", inv)
	}
}

// The ordinary case: nobody picked it up, so both rows go. The item_instances
// row matters -- the foreign key runs from ground_items to item_instances, so
// deleting the drop alone would orphan the item forever.
func TestExpiringAnUnclaimedDropRemovesBothRows(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	drop, err := CreateGroundDrop(ctx, pool, 1, 4, 4, 101, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	if err := DeleteGroundItem(ctx, pool, drop.GroundID); err != nil {
		t.Fatalf("expire drop: %v", err)
	}

	ground, _ := LoadGroundItems(ctx, pool, 1)
	if containsGround(ground, drop.GroundID) {
		t.Fatal("expired drop is still on the ground")
	}
	if itemExists(t, pool, drop.InstanceID) {
		t.Fatal("expiry left an orphaned item_instances row behind")
	}
}

// Hydration must not resurrect a drop whose lifetime ran out while the server
// was down, even for the moment before the sweep catches up.
func TestHydrationSkipsExpiredDrops(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	drop, err := CreateGroundDrop(ctx, pool, 1, 6, 6, 101, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	t.Cleanup(func() { _ = DeleteGroundItem(context.Background(), pool, drop.GroundID) })

	ground, _ := LoadGroundItems(ctx, pool, 1)
	if !containsGround(ground, drop.GroundID) {
		t.Fatal("a live drop is not visible to hydration")
	}

	expireNow(t, pool, drop.GroundID)

	ground, _ = LoadGroundItems(ctx, pool, 1)
	if containsGround(ground, drop.GroundID) {
		t.Fatal("hydration resurrected an expired drop")
	}
}

// The boot sweep is what stops rows accumulating across restarts, and it has to
// agree with the hydration filter about which rows are dead.
func TestBootSweepClearsWhatHydrationSkips(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	expired, err := CreateGroundDrop(ctx, pool, 1, 7, 7, 101, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	live, err := CreateGroundDrop(ctx, pool, 1, 8, 8, 101, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	t.Cleanup(func() { _ = DeleteGroundItem(context.Background(), pool, live.GroundID) })

	expireNow(t, pool, expired.GroundID)

	swept, err := DeleteExpiredGroundItems(ctx, pool, 1)
	if err != nil {
		t.Fatalf("boot sweep: %v", err)
	}
	if swept < 1 {
		t.Fatalf("sweep removed %d rows, want at least the one that expired", swept)
	}
	if itemExists(t, pool, expired.InstanceID) {
		t.Fatal("boot sweep left the expired item behind")
	}
	if !itemExists(t, pool, live.InstanceID) {
		t.Fatal("boot sweep destroyed a drop that had not expired")
	}

	// Running twice must be a no-op, or a restart loop would keep finding work.
	if again, err := DeleteExpiredGroundItems(ctx, pool, 1); err != nil || again != 0 {
		t.Fatalf("second sweep removed %d rows (err %v), want 0", again, err)
	}
}

// The lifetime handed to CreateGroundDrop is what ends up on the row, and the
// deadline is the database's clock rather than the server's.
func TestCreateGroundDropStampsTheLifetime(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	drop, err := CreateGroundDrop(ctx, pool, 1, 9, 9, 101, 1, 90*time.Second)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	t.Cleanup(func() { _ = DeleteGroundItem(context.Background(), pool, drop.GroundID) })

	if drop.ExpiresAt.IsZero() {
		t.Fatal("a drop was created with no deadline, so it would lie there forever")
	}
	remaining := time.Until(drop.ExpiresAt)
	if remaining < 60*time.Second || remaining > 120*time.Second {
		t.Fatalf("drop expires in %s, want roughly the 90s lifetime it was given", remaining)
	}
}

// ---------------------------------------------------------------- stacking

// dropAndPick is one drop looted by one character, the way a kill and a click
// arrive at the database.
func dropAndPick(t *testing.T, pool *pgxpool.Pool, charID int64, vnum, count int, stackable bool) InventoryItem {
	t.Helper()
	ctx := context.Background()
	drop, err := CreateGroundDrop(ctx, pool, 1, 10, 10, vnum, count, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	item, err := PickupGroundItem(ctx, pool, drop.GroundID, charID, stackable)
	if err != nil {
		t.Fatalf("pickup vnum %d: %v", vnum, err)
	}
	return item
}

// items.yaml marks Bone Fragment stackable, and until this was honoured every
// fragment took its own slot: thirty-five of them filled thirty slots and the
// bag was full of one material.
func TestStackableItemsMergeIntoOneSlot(t *testing.T) {
	pool := testPool(t)
	ch := newTestCharacter(t, pool, "stackmerge")

	ctx := context.Background()
	first := dropAndPick(t, pool, ch.ID, 101, 3, true)

	absorbed, err := CreateGroundDrop(ctx, pool, 1, 10, 10, 101, 2, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	second, err := PickupGroundItem(ctx, pool, absorbed.GroundID, ch.ID, true)
	if err != nil {
		t.Fatalf("pickup: %v", err)
	}

	if second.Slot != first.Slot || second.InstanceID != first.InstanceID {
		t.Fatalf("second pickup landed in slot %d instance %d, want the first's slot %d instance %d",
			second.Slot, second.InstanceID, first.Slot, first.InstanceID)
	}
	if second.Count != 5 {
		t.Fatalf("merged stack holds %d, want 3 + 2", second.Count)
	}

	inv, err := LoadInventory(ctx, pool, ch.ID)
	if err != nil {
		t.Fatalf("load inventory: %v", err)
	}
	if len(inv) != 1 {
		t.Fatalf("bag holds %d slots after two stackable pickups, want 1: %+v", len(inv), inv)
	}
	if inv[0].Count != 5 {
		t.Fatalf("stored stack holds %d, want 5", inv[0].Count)
	}
	// The absorbed row must not linger: an ownerless instance is one nothing
	// can ever reach again.
	var left int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM item_instances WHERE id = $1`, absorbed.InstanceID).Scan(&left); err != nil {
		t.Fatalf("count absorbed: %v", err)
	}
	if left != 0 {
		t.Errorf("the absorbed instance %d is still there", absorbed.InstanceID)
	}
}

// Weapons are not stackable: two of them are two items, in two slots, however
// alike they are.
func TestNonStackableItemsTakeSeparateSlots(t *testing.T) {
	pool := testPool(t)
	ch := newTestCharacter(t, pool, "stacksep")

	first := dropAndPick(t, pool, ch.ID, 104, 1, false)
	second := dropAndPick(t, pool, ch.ID, 104, 1, false)

	if second.Slot == first.Slot {
		t.Fatalf("two swords share slot %d", first.Slot)
	}
	inv, err := LoadInventory(context.Background(), pool, ch.ID)
	if err != nil {
		t.Fatalf("load inventory: %v", err)
	}
	if len(inv) != 2 {
		t.Fatalf("bag holds %d slots after two swords, want 2", len(inv))
	}
}

// The case that stranded a real character: every slot taken, and the thing on
// the ground is a material already in the bag. A merge needs no free slot, so
// this has to succeed -- otherwise a full bag is a dead end, since there is no
// way to drop or use anything yet.
func TestAFullBagStillAcceptsAMaterialItAlreadyHolds(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "fullbag")

	// Slot 0 is the material; the rest are junk that cannot be merged into.
	if _, err := pool.Exec(ctx,
		`INSERT INTO item_instances (vnum, count, owner_char_id, slot) VALUES (101, 1, $1, 0)`, ch.ID); err != nil {
		t.Fatalf("seed material: %v", err)
	}
	for slot := 1; slot < InventorySize; slot++ {
		if _, err := pool.Exec(ctx,
			`INSERT INTO item_instances (vnum, count, owner_char_id, slot) VALUES (104, 1, $1, $2)`,
			ch.ID, slot); err != nil {
			t.Fatalf("fill slot %d: %v", slot, err)
		}
	}

	got := dropAndPick(t, pool, ch.ID, 101, 2, true)
	if got.Slot != 0 || got.Count != 3 {
		t.Fatalf("merged into slot %d with count %d, want slot 0 and 1 + 2", got.Slot, got.Count)
	}

	// A vnum the bag does not already hold still has nowhere to go.
	drop, err := CreateGroundDrop(ctx, pool, 1, 10, 10, 201, 1, testTTL)
	if err != nil {
		t.Fatalf("create drop: %v", err)
	}
	if _, err := PickupGroundItem(ctx, pool, drop.GroundID, ch.ID, true); !errors.Is(err, ErrInventoryFull) {
		t.Fatalf("picking up a new vnum with a full bag returned %v, want ErrInventoryFull", err)
	}
}
