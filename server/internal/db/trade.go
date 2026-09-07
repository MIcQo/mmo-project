package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrTradePartnerTooFar = errors.New("trade partner is too far")
	ErrTradeSelf          = errors.New("cannot trade with yourself")
	ErrTradeItemNotFound  = errors.New("trade item not found or changed")
)

type TradeItemOffer struct {
	TradeSlot uint8
	InvSlot   uint16
	Count     uint32
}

type TradeParticipant struct {
	CharID int64
	Gold   uint64
	Offers []TradeItemOffer
}

type TradeResult struct {
	Char1Items []InventoryItem
	Char1Gold  int64
	Char2Items []InventoryItem
	Char2Gold  int64
}

// ExecuteTrade atomically swaps gold and item instances between two characters.
// Follows Metin2 trade semantics and Invariant 9 (ACID zero-dupe).
func ExecuteTrade(ctx context.Context, pool *pgxpool.Pool, p1, p2 TradeParticipant) (*TradeResult, error) {
	if p1.CharID == p2.CharID {
		return nil, ErrTradeSelf
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	// Acquire locks in deterministic order by ID to prevent deadlocks.
	firstID, secondID := p1.CharID, p2.CharID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}

	var goldMap = make(map[int64]int64)
	var g1, g2 int64
	if err := tx.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1 FOR UPDATE`, firstID).Scan(&g1); err != nil {
		return nil, fmt.Errorf("lock character %d: %w", firstID, err)
	}
	if err := tx.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1 FOR UPDATE`, secondID).Scan(&g2); err != nil {
		return nil, fmt.Errorf("lock character %d: %w", secondID, err)
	}
	goldMap[firstID] = g1
	goldMap[secondID] = g2

	if goldMap[p1.CharID] < int64(p1.Gold) || goldMap[p2.CharID] < int64(p2.Gold) {
		return nil, ErrInsufficient
	}

	// Validate and lock items offered by p1
	type lockedItem struct {
		item  InventoryItem
		count uint32
	}
	var p1Items []lockedItem
	for _, off := range p1.Offers {
		row := tx.QueryRow(ctx, `
			SELECT `+itemInstanceColumns+`
			FROM item_instances
			WHERE owner_char_id = $1 AND "window" = 0 AND slot = $2
			FOR UPDATE`, p1.CharID, off.InvSlot)
		it, err := scanInventoryItem(row)
		if err != nil {
			return nil, fmt.Errorf("%w: p1 slot %d", ErrTradeItemNotFound, off.InvSlot)
		}
		if off.Count == 0 || uint32(it.Count) < off.Count {
			return nil, fmt.Errorf("%w: p1 count mismatch in slot %d", ErrTradeItemNotFound, off.InvSlot)
		}
		p1Items = append(p1Items, lockedItem{item: it, count: off.Count})
	}

	// Validate and lock items offered by p2
	var p2Items []lockedItem
	for _, off := range p2.Offers {
		row := tx.QueryRow(ctx, `
			SELECT `+itemInstanceColumns+`
			FROM item_instances
			WHERE owner_char_id = $1 AND "window" = 0 AND slot = $2
			FOR UPDATE`, p2.CharID, off.InvSlot)
		it, err := scanInventoryItem(row)
		if err != nil {
			return nil, fmt.Errorf("%w: p2 slot %d", ErrTradeItemNotFound, off.InvSlot)
		}
		if off.Count == 0 || uint32(it.Count) < off.Count {
			return nil, fmt.Errorf("%w: p2 count mismatch in slot %d", ErrTradeItemNotFound, off.InvSlot)
		}
		p2Items = append(p2Items, lockedItem{item: it, count: off.Count})
	}

	// Load occupied inventory slots for p1
	rows1, err := tx.Query(ctx, `SELECT slot FROM item_instances WHERE owner_char_id = $1 AND "window" = 0`, p1.CharID)
	if err != nil {
		return nil, err
	}
	occ1 := make(map[int]bool)
	for rows1.Next() {
		var s int
		if err := rows1.Scan(&s); err != nil {
			rows1.Close()
			return nil, err
		}
		occ1[s] = true
	}
	rows1.Close()

	// Load occupied inventory slots for p2
	rows2, err := tx.Query(ctx, `SELECT slot FROM item_instances WHERE owner_char_id = $1 AND "window" = 0`, p2.CharID)
	if err != nil {
		return nil, err
	}
	occ2 := make(map[int]bool)
	for rows2.Next() {
		var s int
		if err := rows2.Scan(&s); err != nil {
			rows2.Close()
			return nil, err
		}
		occ2[s] = true
	}
	rows2.Close()

	// Vacation of slots when full count is traded, and detach in DB to prevent slot conflict
	for _, li := range p1Items {
		if li.count == uint32(li.item.Count) {
			delete(occ1, li.item.Slot)
			if _, err := tx.Exec(ctx, `UPDATE item_instances SET owner_char_id = NULL, slot = NULL WHERE id = $1`, li.item.InstanceID); err != nil {
				return nil, err
			}
		}
	}
	for _, li := range p2Items {
		if li.count == uint32(li.item.Count) {
			delete(occ2, li.item.Slot)
			if _, err := tx.Exec(ctx, `UPDATE item_instances SET owner_char_id = NULL, slot = NULL WHERE id = $1`, li.item.InstanceID); err != nil {
				return nil, err
			}
		}
	}

	// Capacity check
	if TotalInventorySlots-len(occ1) < len(p2Items) || TotalInventorySlots-len(occ2) < len(p1Items) {
		return nil, ErrInventoryFull
	}

	// Transfer p1 items -> p2
	for _, li := range p1Items {
		destSlot := -1
		for s := 0; s < TotalInventorySlots; s++ {
			if !occ2[s] {
				destSlot = s
				occ2[s] = true
				break
			}
		}
		if destSlot == -1 {
			return nil, ErrInventoryFull
		}

		if li.count == uint32(li.item.Count) {
			_, err := tx.Exec(ctx, `
				UPDATE item_instances SET owner_char_id = $1, slot = $2, "window" = 0
				WHERE id = $3`, p2.CharID, destSlot, li.item.InstanceID)
			if err != nil {
				return nil, fmt.Errorf("transfer p1 item %d: %w", li.item.InstanceID, err)
			}
		} else {
			// Partial stack split
			_, err := tx.Exec(ctx, `UPDATE item_instances SET count = count - $1 WHERE id = $2`, li.count, li.item.InstanceID)
			if err != nil {
				return nil, err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO item_instances (
					vnum, count, owner_char_id, "window", slot, refine_level,
					socket0, socket1, socket2,
					attr_type0, attr_value0, attr_type1, attr_value1, attr_type2, attr_value2, attr_type3, attr_value3, attr_type4, attr_value4
				) VALUES (
					$1, $2, $3, 0, $4, $5,
					$6, $7, $8,
					$9, $10, $11, $12, $13, $14, $15, $16, $17, $18
				)`,
				li.item.Vnum, li.count, p2.CharID, destSlot, li.item.RefineLevel,
				li.item.Sockets[0], li.item.Sockets[1], li.item.Sockets[2],
				li.item.Attrs[0].Type, li.item.Attrs[0].Value,
				li.item.Attrs[1].Type, li.item.Attrs[1].Value,
				li.item.Attrs[2].Type, li.item.Attrs[2].Value,
				li.item.Attrs[3].Type, li.item.Attrs[3].Value,
				li.item.Attrs[4].Type, li.item.Attrs[4].Value,
			)
			if err != nil {
				return nil, fmt.Errorf("split p1 item %d: %w", li.item.InstanceID, err)
			}
		}
	}

	// Transfer p2 items -> p1
	for _, li := range p2Items {
		destSlot := -1
		for s := 0; s < TotalInventorySlots; s++ {
			if !occ1[s] {
				destSlot = s
				occ1[s] = true
				break
			}
		}
		if destSlot == -1 {
			return nil, ErrInventoryFull
		}

		if li.count == uint32(li.item.Count) {
			_, err := tx.Exec(ctx, `
				UPDATE item_instances SET owner_char_id = $1, slot = $2, "window" = 0
				WHERE id = $3`, p1.CharID, destSlot, li.item.InstanceID)
			if err != nil {
				return nil, fmt.Errorf("transfer p2 item %d: %w", li.item.InstanceID, err)
			}
		} else {
			// Partial stack split
			_, err := tx.Exec(ctx, `UPDATE item_instances SET count = count - $1 WHERE id = $2`, li.count, li.item.InstanceID)
			if err != nil {
				return nil, err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO item_instances (
					vnum, count, owner_char_id, "window", slot, refine_level,
					socket0, socket1, socket2,
					attr_type0, attr_value0, attr_type1, attr_value1, attr_type2, attr_value2, attr_type3, attr_value3, attr_type4, attr_value4
				) VALUES (
					$1, $2, $3, 0, $4, $5,
					$6, $7, $8,
					$9, $10, $11, $12, $13, $14, $15, $16, $17, $18
				)`,
				li.item.Vnum, li.count, p1.CharID, destSlot, li.item.RefineLevel,
				li.item.Sockets[0], li.item.Sockets[1], li.item.Sockets[2],
				li.item.Attrs[0].Type, li.item.Attrs[0].Value,
				li.item.Attrs[1].Type, li.item.Attrs[1].Value,
				li.item.Attrs[2].Type, li.item.Attrs[2].Value,
				li.item.Attrs[3].Type, li.item.Attrs[3].Value,
				li.item.Attrs[4].Type, li.item.Attrs[4].Value,
			)
			if err != nil {
				return nil, fmt.Errorf("split p2 item %d: %w", li.item.InstanceID, err)
			}
		}
	}

	// Transfer Gold
	newGold1 := goldMap[p1.CharID] - int64(p1.Gold) + int64(p2.Gold)
	newGold2 := goldMap[p2.CharID] - int64(p2.Gold) + int64(p1.Gold)

	if _, err := tx.Exec(ctx, `UPDATE characters SET gold = $2, last_played = now() WHERE id = $1`, p1.CharID, newGold1); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE characters SET gold = $2, last_played = now() WHERE id = $1`, p2.CharID, newGold2); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	// Reload updated inventories
	inv1, err := LoadInventory(ctx, pool, p1.CharID)
	if err != nil {
		return nil, err
	}
	inv2, err := LoadInventory(ctx, pool, p2.CharID)
	if err != nil {
		return nil, err
	}

	return &TradeResult{
		Char1Items: inv1,
		Char1Gold:  newGold1,
		Char2Items: inv2,
		Char2Gold:  newGold2,
	}, nil
}

// BuyPrivateShopItem transfers an item from a seller's shop to a buyer atomically for Yang.
func BuyPrivateShopItem(ctx context.Context, pool *pgxpool.Pool, buyerID, sellerID int64, sellerSlot int, price uint64) (*InventoryItem, int64, int64, error) {
	if buyerID == sellerID {
		return nil, 0, 0, errors.New("cannot buy from yourself")
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	defer tx.Rollback(ctx)

	firstID, secondID := buyerID, sellerID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}

	var goldMap = make(map[int64]int64)
	var g1, g2 int64
	if err := tx.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1 FOR UPDATE`, firstID).Scan(&g1); err != nil {
		return nil, 0, 0, fmt.Errorf("lock character %d: %w", firstID, err)
	}
	if err := tx.QueryRow(ctx, `SELECT gold FROM characters WHERE id = $1 FOR UPDATE`, secondID).Scan(&g2); err != nil {
		return nil, 0, 0, fmt.Errorf("lock character %d: %w", secondID, err)
	}
	goldMap[firstID] = g1
	goldMap[secondID] = g2

	if goldMap[buyerID] < int64(price) {
		return nil, 0, 0, ErrInsufficient
	}

	row := tx.QueryRow(ctx, `
		SELECT `+itemInstanceColumns+`
		FROM item_instances
		WHERE owner_char_id = $1 AND "window" = 0 AND slot = $2
		FOR UPDATE`, sellerID, sellerSlot)
	it, err := scanInventoryItem(row)
	if err != nil {
		return nil, 0, 0, ErrTradeItemNotFound
	}

	// Find free slot in buyer's inventory
	var buyerSlot int
	err = tx.QueryRow(ctx, `
		SELECT s.slot FROM generate_series(0, $2) AS s(slot)
		WHERE NOT EXISTS (
			SELECT 1 FROM item_instances
			WHERE owner_char_id = $1 AND "window" = 0 AND slot = s.slot
		)
		ORDER BY s.slot LIMIT 1`, buyerID, TotalInventorySlots-1).Scan(&buyerSlot)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, 0, ErrInventoryFull
	}
	if err != nil {
		return nil, 0, 0, err
	}

	// Transfer item to buyer
	row = tx.QueryRow(ctx, `
		UPDATE item_instances SET owner_char_id = $1, slot = $2, "window" = 0
		WHERE id = $3
		RETURNING `+itemInstanceColumns,
		buyerID, buyerSlot, it.InstanceID)
	boughtItem, err := scanInventoryItem(row)
	if err != nil {
		return nil, 0, 0, err
	}

	buyerNewGold := goldMap[buyerID] - int64(price)
	sellerNewGold := goldMap[sellerID] + int64(price)

	if _, err := tx.Exec(ctx, `UPDATE characters SET gold = $2, last_played = now() WHERE id = $1`, buyerID, buyerNewGold); err != nil {
		return nil, 0, 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE characters SET gold = $2, last_played = now() WHERE id = $1`, sellerID, sellerNewGold); err != nil {
		return nil, 0, 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, 0, 0, err
	}

	return &boughtItem, buyerNewGold, sellerNewGold, nil
}
