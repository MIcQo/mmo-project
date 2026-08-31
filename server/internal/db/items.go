package db

import (
	"context"
	"errors"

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
func LoadGroundItems(ctx context.Context, pool *pgxpool.Pool, mapID int) ([]GroundItem, error) {
	rows, err := pool.Query(ctx, `
		SELECT g.id, g.item_instance_id, i.vnum, i.count, g.map_id, g.x, g.y
		FROM ground_items g
		JOIN item_instances i ON i.id = g.item_instance_id
		WHERE g.map_id = $1
		ORDER BY g.id`, mapID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GroundItem
	for rows.Next() {
		var g GroundItem
		if err := rows.Scan(&g.GroundID, &g.InstanceID, &g.Vnum, &g.Count, &g.MapID, &g.X, &g.Y); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CreateGroundDrop writes the item instance and its ground placement in one
// transaction. The caller must not announce the drop to clients until this
// returns: a drop a player can see is a drop that is already durable, which is
// what makes the restart test meaningful rather than a race.
func CreateGroundDrop(ctx context.Context, pool *pgxpool.Pool, mapID int, x, y float32,
	vnum, count int) (GroundItem, error) {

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
	if err := tx.QueryRow(ctx,
		`INSERT INTO ground_items (item_instance_id, map_id, x, y) VALUES ($1, $2, $3, $4) RETURNING id`,
		g.InstanceID, mapID, x, y).Scan(&g.GroundID); err != nil {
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
func PickupGroundItem(ctx context.Context, pool *pgxpool.Pool, groundID, charID int64) (InventoryItem, error) {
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
