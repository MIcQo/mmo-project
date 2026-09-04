package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// InventorySize is the number of inventory slots, indexed 0..InventorySize-1.
const InventorySize = 45

var (
	// ErrGroundItemGone means another player's pickup transaction won the race,
	// or the item was already removed. It is an ordinary outcome, not a fault.
	ErrGroundItemGone = errors.New("ground item is gone")
	ErrInventoryFull  = errors.New("inventory is full")
)

type InventoryItem struct {
	InstanceID int64
	Vnum       int
	Count      int
	Slot       int
}

type GroundItem struct {
	GroundID   int64
	InstanceID int64
	Vnum       int
	Count      int
	MapID      int
	X, Y       float32
	// ExpiresAt is when the drop despawns. The zero value means it never does,
	// matching a NULL expires_at column.
	ExpiresAt time.Time
}

// LoadInventory is one half of hydration: without it, items committed before a
// restart would sit in Postgres unreferenced and the player would see an empty
// bag. Called during character select, before ENTER_WORLD is sent.
func LoadInventory(ctx context.Context, pool *pgxpool.Pool, charID int64) ([]InventoryItem, error) {
	rows, err := pool.Query(ctx, `
		SELECT id, vnum, count, slot FROM item_instances
		WHERE owner_char_id = $1 ORDER BY slot`, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []InventoryItem
	for rows.Next() {
		var it InventoryItem
		if err := rows.Scan(&it.InstanceID, &it.Vnum, &it.Count, &it.Slot); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// LoadGroundItems is the other half of hydration: a zone calls this at boot and
// re-materialises every un-looted drop into its entity slab and AoI grid.
//
// Drops that expired while the server was down are left behind. A NULL
// expires_at means the drop never expires, and this filter has to agree with
// the one in DeleteExpiredGroundItems or a row would be either resurrected or
// deleted out from under a live entity.
func LoadGroundItems(ctx context.Context, pool *pgxpool.Pool, mapID int) ([]GroundItem, error) {
	rows, err := pool.Query(ctx, `
		SELECT g.id, g.item_instance_id, i.vnum, i.count, g.map_id, g.x, g.y, g.expires_at
		FROM ground_items g
		JOIN item_instances i ON i.id = g.item_instance_id
		WHERE g.map_id = $1 AND (g.expires_at IS NULL OR g.expires_at > now())
		ORDER BY g.id`, mapID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GroundItem
	for rows.Next() {
		var g GroundItem
		var expires *time.Time
		if err := rows.Scan(&g.GroundID, &g.InstanceID, &g.Vnum, &g.Count,
			&g.MapID, &g.X, &g.Y, &expires); err != nil {
			return nil, err
		}
		if expires != nil {
			g.ExpiresAt = *expires
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteExpiredGroundItems clears drops whose lifetime ran out while nothing was
// simulating them -- while the server was down, in practice. A live zone expires
// its own entities on the tick and calls DeleteGroundItem for each; this is the
// boot-time catch-up, and it runs before hydration so an expired row is never
// materialised in the first place.
//
// It reports how many rows went, because a number that never falls to zero is
// how a leak in the tick sweep would show itself.
func DeleteExpiredGroundItems(ctx context.Context, pool *pgxpool.Pool, mapID int) (int, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		DELETE FROM ground_items
		WHERE map_id = $1 AND expires_at IS NOT NULL AND expires_at <= now()
		RETURNING item_instance_id`, mapID)
	if err != nil {
		return 0, err
	}
	var instanceIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		instanceIDs = append(instanceIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(instanceIDs) == 0 {
		return 0, tx.Commit(ctx)
	}

	// Deleting the ground row alone would orphan the item instance: the foreign
	// key runs the other way, so nothing cascades back.
	if _, err := tx.Exec(ctx,
		`DELETE FROM item_instances WHERE id = ANY($1)`, instanceIDs); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(instanceIDs), nil
}

// DeleteGroundItem destroys one expired drop and the item behind it.
//
// The delete is the arbiter, exactly as it is for pickup. A pickup that already
// won the race has removed the ground_items row and set an owner on the item, so
// this deletes nothing and the item stays in that player's bag -- which is the
// difference between a drop expiring and an item being destroyed out of someone's
// inventory.
func DeleteGroundItem(ctx context.Context, pool *pgxpool.Pool, groundID int64) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var instanceID int64
	err = tx.QueryRow(ctx,
		`DELETE FROM ground_items WHERE id = $1 RETURNING item_instance_id`, groundID).Scan(&instanceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // already picked up, or already swept
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, instanceID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CreateGroundDrop writes the item instance and its ground placement in one
// transaction. The caller must not announce the drop to clients until this
// returns: a drop a player can see is a drop that is already durable, which is
// what makes the restart test meaningful rather than a race.
func CreateGroundDrop(ctx context.Context, pool *pgxpool.Pool, mapID int, x, y float32,
	vnum, count int, ttl time.Duration) (GroundItem, error) {

	tx, err := pool.Begin(ctx)
	if err != nil {
		return GroundItem{}, err
	}
	defer tx.Rollback(ctx)

	g := GroundItem{Vnum: vnum, Count: count, MapID: mapID, X: x, Y: y}
	if err := tx.QueryRow(ctx,
		`INSERT INTO item_instances (vnum, count) VALUES ($1, $2) RETURNING id`,
		vnum, count).Scan(&g.InstanceID); err != nil {
		return GroundItem{}, err
	}
	// The deadline is computed by the database, not the server, so a drop's
	// lifetime does not depend on how far the two clocks have drifted apart.
	if err := tx.QueryRow(ctx,
		`INSERT INTO ground_items (item_instance_id, map_id, x, y, expires_at)
		 VALUES ($1, $2, $3, $4, now() + $5::interval) RETURNING id, expires_at`,
		g.InstanceID, mapID, x, y, ttl.String()).Scan(&g.GroundID, &g.ExpiresAt); err != nil {
		return GroundItem{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return GroundItem{}, err
	}
	return g, nil
}

// PickupGroundItem moves a ground drop into a character's inventory atomically.
//
// The `DELETE ... RETURNING` is the race arbiter: when two players click the
// same drop, both transactions attempt the delete, the second blocks on the
// row lock, and after the first commits the second sees zero rows and gets
// ErrGroundItemGone. No application-level locking is involved, and the outcome
// is correct even across multiple server processes.
//
// A stackable item merges into a slot the character already holds of the same
// vnum rather than taking a new one, and the picked-up row is consumed by the
// merge. Without that, forty-five Bone Fragments fill forty-five slots and a
// character's bag is full of one material. Whether a vnum stacks is content, so
// the caller passes it: this package does not read items.yaml.
func PickupGroundItem(ctx context.Context, pool *pgxpool.Pool, groundID, charID int64, stackable bool) (InventoryItem, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return InventoryItem{}, err
	}
	defer tx.Rollback(ctx)

	var instanceID int64
	err = tx.QueryRow(ctx,
		`DELETE FROM ground_items WHERE id = $1 RETURNING item_instance_id`, groundID).Scan(&instanceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return InventoryItem{}, ErrGroundItemGone
	}
	if err != nil {
		return InventoryItem{}, err
	}

	if stackable {
		merged, err := mergeIntoStack(ctx, tx, charID, instanceID)
		if err != nil {
			return InventoryItem{}, err
		}
		if merged != nil {
			if err := tx.Commit(ctx); err != nil {
				return InventoryItem{}, err
			}
			return *merged, nil
		}
		// Nothing of this vnum in the bag yet: take a slot like anything else.
	}

	// Lowest free slot, computed inside the transaction so a concurrent pickup
	// by the same character cannot pick the same slot. The partial unique index
	// on (owner_char_id, slot) is the backstop if it ever does.
	var slot int
	err = tx.QueryRow(ctx, `
		SELECT s.slot FROM generate_series(0, $2) AS s(slot)
		WHERE NOT EXISTS (
			SELECT 1 FROM item_instances
			WHERE owner_char_id = $1 AND slot = s.slot
		)
		ORDER BY s.slot LIMIT 1`, charID, InventorySize-1).Scan(&slot)
	if errors.Is(err, pgx.ErrNoRows) {
		return InventoryItem{}, ErrInventoryFull
	}
	if err != nil {
		return InventoryItem{}, err
	}

	it := InventoryItem{InstanceID: instanceID, Slot: slot}
	if err := tx.QueryRow(ctx, `
		UPDATE item_instances SET owner_char_id = $1, slot = $2
		WHERE id = $3 RETURNING vnum, count`,
		charID, slot, instanceID).Scan(&it.Vnum, &it.Count); err != nil {
		return InventoryItem{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return InventoryItem{}, err
	}
	return it, nil
}

// mergeIntoStack adds a picked-up instance to a stack the character already
// holds, and reports nil when they hold none. It runs inside the pickup
// transaction: the UPDATE takes the target row's lock, so two pickups of the
// same material by one character serialise and both counts land.
//
// A merge needs no free slot, which is what lets a character with a full bag
// keep collecting a material they are already carrying.
func mergeIntoStack(ctx context.Context, tx pgx.Tx, charID, instanceID int64) (*InventoryItem, error) {
	var merged InventoryItem
	err := tx.QueryRow(ctx, `
		UPDATE item_instances AS target
		SET count = target.count + picked.count
		FROM (SELECT vnum, count FROM item_instances WHERE id = $2) AS picked
		WHERE target.id = (
			SELECT id FROM item_instances
			WHERE owner_char_id = $1 AND vnum = picked.vnum
			ORDER BY slot LIMIT 1
		)
		RETURNING target.id, target.slot, target.vnum, target.count`,
		charID, instanceID).Scan(&merged.InstanceID, &merged.Slot, &merged.Vnum, &merged.Count)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The picked-up row has been absorbed into the stack. Leaving it would
	// strand an ownerless instance that nothing can ever reach.
	if _, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, instanceID); err != nil {
		return nil, err
	}
	return &merged, nil
}
