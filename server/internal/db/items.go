package db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Windows matching schema and protocol.
const (
	WindowInventory = 0
	WindowEquipment = 1
	WindowStorage   = 2
)

// Inventory geometry.
const (
	InventoryPages      = 4
	InventoryCols       = 5
	InventoryRows       = 9
	SlotsPerPage        = InventoryCols * InventoryRows // 45
	TotalInventorySlots = InventoryPages * SlotsPerPage // 180
	InventorySize       = SlotsPerPage                  // 45 for backward compat with single-page references
	EquipmentSlots      = 10
)

var (
	// ErrGroundItemGone means another player's pickup transaction won the race,
	// or the item was already removed. It is an ordinary outcome, not a fault.
	ErrGroundItemGone = errors.New("ground item is gone")
	ErrInventoryFull  = errors.New("inventory is full")
	ErrInsufficient   = errors.New("insufficient materials or gold")
)

type ItemAttr struct {
	Type  uint8
	Value int32
}

type InventoryItem struct {
	InstanceID  int64
	Vnum        int
	Count       int
	Window      int
	Slot        int
	RefineLevel int
	Sockets     [3]int
	Attrs       [5]ItemAttr
}

type GroundItem struct {
	GroundID    int64
	InstanceID  int64
	Vnum        int
	Count       int
	RefineLevel int
	IsGold      bool
	MapID       int
	X, Y        float32
	// ExpiresAt is when the drop despawns. The zero value means it never does,
	// matching a NULL expires_at column.
	ExpiresAt time.Time
}

const itemInstanceColumns = `id, vnum, count, "window", slot, refine_level,
	socket0, socket1, socket2,
	attr_type0, attr_value0, attr_type1, attr_value1, attr_type2, attr_value2, attr_type3, attr_value3, attr_type4, attr_value4`

const targetItemInstanceColumns = `target.id, target.vnum, target.count, target."window", target.slot, target.refine_level,
	target.socket0, target.socket1, target.socket2,
	target.attr_type0, target.attr_value0, target.attr_type1, target.attr_value1, target.attr_type2, target.attr_value2, target.attr_type3, target.attr_value3, target.attr_type4, target.attr_value4`

func scanInventoryItem(row pgx.Row) (InventoryItem, error) {
	var it InventoryItem
	var at0, at1, at2, at3, at4 int16
	var av0, av1, av2, av3, av4 int32
	err := row.Scan(
		&it.InstanceID, &it.Vnum, &it.Count, &it.Window, &it.Slot, &it.RefineLevel,
		&it.Sockets[0], &it.Sockets[1], &it.Sockets[2],
		&at0, &av0, &at1, &av1, &at2, &av2, &at3, &av3, &at4, &av4,
	)
	if err != nil {
		return InventoryItem{}, err
	}
	it.Attrs[0] = ItemAttr{Type: uint8(at0), Value: av0}
	it.Attrs[1] = ItemAttr{Type: uint8(at1), Value: av1}
	it.Attrs[2] = ItemAttr{Type: uint8(at2), Value: av2}
	it.Attrs[3] = ItemAttr{Type: uint8(at3), Value: av3}
	it.Attrs[4] = ItemAttr{Type: uint8(at4), Value: av4}
	return it, nil
}

// LoadInventory loads all items owned by a character across all windows.
func LoadInventory(ctx context.Context, pool *pgxpool.Pool, charID int64) ([]InventoryItem, error) {
	rows, err := pool.Query(ctx, `
		SELECT `+itemInstanceColumns+`
		FROM item_instances
		WHERE owner_char_id = $1 ORDER BY "window", slot`, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []InventoryItem
	for rows.Next() {
		it, err := scanInventoryItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// LoadGroundItems loads drops that are active and not expired on mapID.
func LoadGroundItems(ctx context.Context, pool *pgxpool.Pool, mapID int) ([]GroundItem, error) {
	rows, err := pool.Query(ctx, `
		SELECT g.id, g.item_instance_id, i.vnum, i.count, i.refine_level, g.map_id, g.x, g.y, g.expires_at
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
		if err := rows.Scan(&g.GroundID, &g.InstanceID, &g.Vnum, &g.Count, &g.RefineLevel,
			&g.MapID, &g.X, &g.Y, &expires); err != nil {
			return nil, err
		}
		if expires != nil {
			g.ExpiresAt = *expires
		}
		g.IsGold = (g.Vnum == 1)
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteExpiredGroundItems clears drops whose lifetime ran out while the server was down.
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
		return nil // already picked up or swept
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, instanceID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type GroundDropParams struct {
	MapID       int
	X, Y        float32
	Vnum        int
	Count       int
	RefineLevel int
	Attrs       [5]ItemAttr
	IsGold      bool
	TTL         time.Duration
}

// CreateGroundDrop writes the item instance and ground placement in one transaction.
func CreateGroundDrop(ctx context.Context, pool *pgxpool.Pool, p GroundDropParams) (GroundItem, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return GroundItem{}, err
	}
	defer tx.Rollback(ctx)

	g := GroundItem{
		Vnum:        p.Vnum,
		Count:       p.Count,
		RefineLevel: p.RefineLevel,
		IsGold:      p.IsGold || (p.Vnum == 1),
		MapID:       p.MapID,
		X:           p.X,
		Y:           p.Y,
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO item_instances (vnum, count, refine_level,
			attr_type0, attr_value0, attr_type1, attr_value1,
			attr_type2, attr_value2, attr_type3, attr_value3,
			attr_type4, attr_value4)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id`,
		p.Vnum, p.Count, p.RefineLevel,
		p.Attrs[0].Type, p.Attrs[0].Value,
		p.Attrs[1].Type, p.Attrs[1].Value,
		p.Attrs[2].Type, p.Attrs[2].Value,
		p.Attrs[3].Type, p.Attrs[3].Value,
		p.Attrs[4].Type, p.Attrs[4].Value,
	).Scan(&g.InstanceID)
	if err != nil {
		return GroundItem{}, err
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO ground_items (item_instance_id, map_id, x, y, expires_at)
		VALUES ($1, $2, $3, $4, now() + $5::interval) RETURNING id, expires_at`,
		g.InstanceID, p.MapID, p.X, p.Y, p.TTL.String()).Scan(&g.GroundID, &g.ExpiresAt)
	if err != nil {
		return GroundItem{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return GroundItem{}, err
	}
	return g, nil
}

type PickupResultInfo struct {
	Item    InventoryItem
	IsGold  bool
	NewGold int64
}

// PickupGroundItem moves a ground drop into character inventory or credits Yang atomically.
func PickupGroundItem(ctx context.Context, pool *pgxpool.Pool, groundID, charID int64,
	targetSlot int, stackable bool) (PickupResultInfo, error) {

	tx, err := pool.Begin(ctx)
	if err != nil {
		return PickupResultInfo{}, err
	}
	defer tx.Rollback(ctx)

	var instanceID int64
	err = tx.QueryRow(ctx,
		`DELETE FROM ground_items WHERE id = $1 RETURNING item_instance_id`, groundID).Scan(&instanceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return PickupResultInfo{}, ErrGroundItemGone
	}
	if err != nil {
		return PickupResultInfo{}, err
	}

	// Read instance details
	var vnum, count int
	err = tx.QueryRow(ctx, `SELECT vnum, count FROM item_instances WHERE id = $1`, instanceID).Scan(&vnum, &count)
	if err != nil {
		return PickupResultInfo{}, err
	}

	// If drop is Yang (vnum == 1)
	if vnum == 1 {
		if _, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, instanceID); err != nil {
			return PickupResultInfo{}, err
		}
		var newGold int64
		err = tx.QueryRow(ctx, `
			UPDATE characters SET gold = gold + $2, last_played = now()
			WHERE id = $1 RETURNING gold`, charID, count).Scan(&newGold)
		if err != nil {
			return PickupResultInfo{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return PickupResultInfo{}, err
		}
		return PickupResultInfo{
			Item:    InventoryItem{Vnum: 1, Count: count},
			IsGold:  true,
			NewGold: newGold,
		}, nil
	}

	if stackable {
		merged, err := mergeIntoStack(ctx, tx, charID, instanceID)
		if err != nil {
			return PickupResultInfo{}, err
		}
		if merged != nil {
			if err := tx.Commit(ctx); err != nil {
				return PickupResultInfo{}, err
			}
			return PickupResultInfo{Item: *merged}, nil
		}
	}

	slot := targetSlot
	if slot < 0 {
		err = tx.QueryRow(ctx, `
			SELECT s.slot FROM generate_series(0, $2) AS s(slot)
			WHERE NOT EXISTS (
				SELECT 1 FROM item_instances
				WHERE owner_char_id = $1 AND "window" = 0 AND slot = s.slot
			)
			ORDER BY s.slot LIMIT 1`, charID, TotalInventorySlots-1).Scan(&slot)
		if errors.Is(err, pgx.ErrNoRows) {
			return PickupResultInfo{}, ErrInventoryFull
		}
		if err != nil {
			return PickupResultInfo{}, err
		}
	}

	row := tx.QueryRow(ctx, `
		UPDATE item_instances SET owner_char_id = $1, "window" = 0, slot = $2
		WHERE id = $3
		RETURNING `+itemInstanceColumns,
		charID, slot, instanceID)
	it, err := scanInventoryItem(row)
	if err != nil {
		return PickupResultInfo{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return PickupResultInfo{}, err
	}
	return PickupResultInfo{Item: it}, nil
}

func mergeIntoStack(ctx context.Context, tx pgx.Tx, charID, instanceID int64) (*InventoryItem, error) {
	row := tx.QueryRow(ctx, `
		UPDATE item_instances AS target
		SET count = target.count + picked.count
		FROM (SELECT vnum, count FROM item_instances WHERE id = $2) AS picked
		WHERE target.id = (
			SELECT id FROM item_instances
			WHERE owner_char_id = $1 AND "window" = 0 AND vnum = picked.vnum
			ORDER BY slot LIMIT 1
		)
		RETURNING `+targetItemInstanceColumns,
		charID, instanceID)
	it, err := scanInventoryItem(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, instanceID); err != nil {
		return nil, err
	}
	return &it, nil
}

// MoveItem moves or swaps items between windows and slots atomically.
func MoveItem(ctx context.Context, pool *pgxpool.Pool, charID int64,
	srcWindow, srcSlot, dstWindow, dstSlot int) error {

	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var srcID int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM item_instances
		WHERE owner_char_id = $1 AND "window" = $2 AND slot = $3 FOR UPDATE`,
		charID, srcWindow, srcSlot).Scan(&srcID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	var dstID int64
	err = tx.QueryRow(ctx, `
		SELECT id FROM item_instances
		WHERE owner_char_id = $1 AND "window" = $2 AND slot = $3 FOR UPDATE`,
		charID, dstWindow, dstSlot).Scan(&dstID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if errors.Is(err, pgx.ErrNoRows) {
		// Target empty: move item
		_, err = tx.Exec(ctx, `
			UPDATE item_instances SET "window" = $1, slot = $2
			WHERE id = $3`, dstWindow, dstSlot, srcID)
		if err != nil {
			return err
		}
	} else {
		// Target occupied: swap items avoiding unique constraint collision
		_, err = tx.Exec(ctx, `UPDATE item_instances SET slot = -1 WHERE id = $1`, srcID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE item_instances SET "window" = $1, slot = $2 WHERE id = $3`,
			srcWindow, srcSlot, dstID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE item_instances SET "window" = $1, slot = $2 WHERE id = $3`,
			dstWindow, dstSlot, srcID)
		if err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// ShopBuyItem buys an item from an NPC shop for Yang atomically.
func ShopBuyItem(ctx context.Context, pool *pgxpool.Pool, charID int64,
	vnum, count, totalCost, targetSlot int) (InventoryItem, int64, error) {

	tx, err := pool.Begin(ctx)
	if err != nil {
		return InventoryItem{}, 0, err
	}
	defer tx.Rollback(ctx)

	var newGold int64
	err = tx.QueryRow(ctx, `
		UPDATE characters SET gold = gold - $2, last_played = now()
		WHERE id = $1 AND gold >= $2
		RETURNING gold`, charID, totalCost).Scan(&newGold)
	if errors.Is(err, pgx.ErrNoRows) {
		return InventoryItem{}, 0, ErrInsufficient
	}
	if err != nil {
		return InventoryItem{}, 0, err
	}

	row := tx.QueryRow(ctx, `
		INSERT INTO item_instances (owner_char_id, "window", slot, vnum, count)
		VALUES ($1, 0, $2, $3, $4)
		RETURNING `+itemInstanceColumns,
		charID, targetSlot, vnum, count)
	it, err := scanInventoryItem(row)
	if err != nil {
		return InventoryItem{}, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return InventoryItem{}, 0, err
	}
	return it, newGold, nil
}

// ShopSellItem sells items to an NPC shop for Yang atomically.
func ShopSellItem(ctx context.Context, pool *pgxpool.Pool, charID int64,
	window, slot, count, goldGained int) (int64, error) {

	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var itemID int64
	var currCount int
	err = tx.QueryRow(ctx, `
		SELECT id, count FROM item_instances
		WHERE owner_char_id = $1 AND "window" = $2 AND slot = $3 FOR UPDATE`,
		charID, window, slot).Scan(&itemID, &currCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if currCount < count {
		return 0, ErrInsufficient
	}

	if currCount == count {
		_, err = tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, itemID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE item_instances SET count = count - $2 WHERE id = $1`, itemID, count)
	}
	if err != nil {
		return 0, err
	}

	var newGold int64
	err = tx.QueryRow(ctx, `
		UPDATE characters SET gold = gold + $2, last_played = now()
		WHERE id = $1 RETURNING gold`, charID, goldGained).Scan(&newGold)
	if err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return newGold, nil
}

type RefineResultOutcome struct {
	Ok         bool
	Destroyed  bool
	NewLevel   int
	NewGold    int64
	InstanceID int64
	Vnum       int
}

// RefineItem performs Blacksmith upgrading with materials, Yang, and failure destruction.
func RefineItem(ctx context.Context, pool *pgxpool.Pool, charID int64, slot int,
	yangCost int, matVnums, matCounts []int, success, useScroll bool) (RefineResultOutcome, error) {

	tx, err := pool.Begin(ctx)
	if err != nil {
		return RefineResultOutcome{}, err
	}
	defer tx.Rollback(ctx)

	var newGold int64
	err = tx.QueryRow(ctx, `
		UPDATE characters SET gold = gold - $2, last_played = now()
		WHERE id = $1 AND gold >= $2
		RETURNING gold`, charID, yangCost).Scan(&newGold)
	if errors.Is(err, pgx.ErrNoRows) {
		return RefineResultOutcome{}, ErrInsufficient
	}
	if err != nil {
		return RefineResultOutcome{}, err
	}

	// Lock target item
	var itemID int64
	var vnum, refineLevel int
	err = tx.QueryRow(ctx, `
		SELECT id, vnum, refine_level FROM item_instances
		WHERE owner_char_id = $1 AND "window" = 0 AND slot = $2 FOR UPDATE`,
		charID, slot).Scan(&itemID, &vnum, &refineLevel)
	if errors.Is(err, pgx.ErrNoRows) {
		return RefineResultOutcome{}, ErrNotFound
	}
	if err != nil {
		return RefineResultOutcome{}, err
	}

	// Check and deduct materials
	for i := range matVnums {
		mVnum := matVnums[i]
		mNeeded := matCounts[i]
		rows, err := tx.Query(ctx, `
			SELECT id, count FROM item_instances
			WHERE owner_char_id = $1 AND "window" = 0 AND vnum = $2
			ORDER BY slot FOR UPDATE`, charID, mVnum)
		if err != nil {
			return RefineResultOutcome{}, err
		}
		type matStack struct {
			id    int64
			count int
		}
		var stacks []matStack
		totalHave := 0
		for rows.Next() {
			var s matStack
			if err := rows.Scan(&s.id, &s.count); err != nil {
				rows.Close()
				return RefineResultOutcome{}, err
			}
			stacks = append(stacks, s)
			totalHave += s.count
		}
		rows.Close()
		if totalHave < mNeeded {
			return RefineResultOutcome{}, ErrInsufficient
		}
		remaining := mNeeded
		for _, s := range stacks {
			if remaining <= 0 {
				break
			}
			deduct := s.count
			if deduct > remaining {
				deduct = remaining
			}
			if deduct == s.count {
				if _, err := tx.Exec(ctx, `DELETE FROM item_instances WHERE id = $1`, s.id); err != nil {
					return RefineResultOutcome{}, err
				}
			} else {
				if _, err := tx.Exec(ctx, `UPDATE item_instances SET count = count - $2 WHERE id = $1`, s.id, deduct); err != nil {
					return RefineResultOutcome{}, err
				}
			}
			remaining -= deduct
		}
	}

	res := RefineResultOutcome{
		InstanceID: itemID,
		Vnum:       vnum,
		NewGold:    newGold,
	}

	if success {
		res.Ok = true
		res.NewLevel = refineLevel + 1
		_, err = tx.Exec(ctx, `
			UPDATE item_instances SET refine_level = $2 WHERE id = $1`,
			itemID, res.NewLevel)
		if err != nil {
			return RefineResultOutcome{}, err
		}
	} else {
		res.Ok = false
		if useScroll {
			res.Destroyed = false
			res.NewLevel = refineLevel - 1
			if res.NewLevel < 0 {
				res.NewLevel = 0
			}
			_, err = tx.Exec(ctx, `
				UPDATE item_instances SET refine_level = $2 WHERE id = $1`,
				itemID, res.NewLevel)
			if err != nil {
				return RefineResultOutcome{}, err
			}
		} else {
			// Destroy item completely!
			res.Destroyed = true
			res.NewLevel = 0
			_, err = tx.Exec(ctx, `
				DELETE FROM item_instances WHERE id = $1 AND owner_char_id = $2`,
				itemID, charID)
			if err != nil {
				return RefineResultOutcome{}, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return RefineResultOutcome{}, err
	}
	return res, nil
}
