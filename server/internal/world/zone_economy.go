package world

import (
	"fmt"
	"log/slog"
	"time"

	"mmo/server/internal/db"
	"mmo/server/internal/persist"
	"mmo/server/internal/protocol"
)

const NpcInteractionRange = 10.0

// onMoveItem handles inventory item movement and equipment changes.
func (z *Zone) onMoveItem(c CmdMoveItem) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	// Validate window bounds
	if c.SrcWindow < 0 || c.SrcWindow > 2 || c.DstWindow < 0 || c.DstWindow > 2 {
		z.refuse(player, 30, "invalid window")
		return
	}

	// Validate slot bounds
	if c.SrcWindow == db.WindowEquipment && (c.SrcSlot < 0 || c.SrcSlot >= db.EquipmentSlots) {
		z.refuse(player, 31, "invalid equipment slot")
		return
	}
	if c.DstWindow == db.WindowEquipment && (c.DstSlot < 0 || c.DstSlot >= db.EquipmentSlots) {
		z.refuse(player, 32, "invalid equipment slot")
		return
	}
	if c.SrcWindow == db.WindowInventory && (c.SrcSlot < 0 || c.SrcSlot >= db.TotalInventorySlots) {
		z.refuse(player, 33, "invalid inventory slot")
		return
	}
	if c.DstWindow == db.WindowInventory && (c.DstSlot < 0 || c.DstSlot >= db.TotalInventorySlots) {
		z.refuse(player, 34, "invalid inventory slot")
		return
	}
	if c.SrcWindow == db.WindowStorage && (c.SrcSlot < 0 || c.SrcSlot >= StorageSlots) {
		z.refuse(player, 33, "invalid storage slot")
		return
	}
	if c.DstWindow == db.WindowStorage && (c.DstSlot < 0 || c.DstSlot >= StorageSlots) {
		z.refuse(player, 34, "invalid storage slot")
		return
	}
	if (c.SrcWindow == db.WindowStorage && c.DstWindow == db.WindowEquipment) ||
		(c.SrcWindow == db.WindowEquipment && c.DstWindow == db.WindowStorage) {
		z.refuse(player, 35, "cannot move directly between storage and equipment")
		return
	}

	set := z.data.Current()

	// The safebox is a place, not a permission. Every other NPC service checks
	// that the player is standing at the NPC that provides it; until Phase 18
	// nothing could open this window, so the touching move went unguarded. A
	// client is not a security boundary, so the range is enforced here rather
	// than by the window being shut.
	//
	// The scan reads the slab and neither allocates nor frees, which is what
	// Slab.Each requires. It mirrors the blacksmith's check below.
	if c.SrcWindow == db.WindowStorage || c.DstWindow == db.WindowStorage {
		nearKeeper := false
		z.slab.Each(func(e *Entity) {
			if nearKeeper || e.Kind != KindNPC {
				return
			}
			if npcProto := set.NPCs[e.Vnum]; npcProto != nil && npcProto.Type == "storage" {
				if dist2D(player.X, player.Y, e.X, e.Y) <= NpcInteractionRange {
					nearKeeper = true
				}
			}
		})
		if !nearKeeper {
			z.refuse(player, 38, "must be near the Storage Keeper to use the safebox")
			return
		}
	}

	// Locate source item
	var srcItem *InventoryEntry
	if c.SrcWindow == db.WindowEquipment {
		srcItem = player.equipment[c.SrcSlot]
	} else if c.SrcWindow == db.WindowInventory {
		for i := range player.inventory {
			if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == c.SrcSlot {
				srcItem = &player.inventory[i]
				break
			}
		}
	} else if c.SrcWindow == db.WindowStorage {
		for i := range player.storage {
			if player.storage[i].Window == db.WindowStorage && player.storage[i].Slot == c.SrcSlot {
				srcItem = &player.storage[i]
				break
			}
		}
	}
	if srcItem == nil {
		z.refuse(player, 35, "item not found")
		return
	}

	srcProto := set.Items[srcItem.Vnum]
	if srcProto == nil {
		z.refuse(player, 36, "unknown item proto")
		return
	}

	// If moving to equipment
	if c.DstWindow == db.WindowEquipment {
		expectedSlot := EquipSlotNameToIndex(srcProto.EquipSlot)
		if expectedSlot < 0 || expectedSlot != c.DstSlot {
			z.refuse(player, 37, "item cannot be equipped in that slot")
			return
		}
		if srcProto.MinLevel > 0 && player.level < srcProto.MinLevel {
			z.refuse(player, 42, fmt.Sprintf("requires level %d", srcProto.MinLevel))
			return
		}
		// If destination already has an item, check if it can fit into srcSlot
		if player.equipment[c.DstSlot] != nil && c.SrcWindow == db.WindowInventory {
			dstEq := player.equipment[c.DstSlot]
			dstProto := set.Items[dstEq.Vnum]
			dstWidth := 1
			if dstProto != nil && dstProto.Width > 0 {
				dstWidth = dstProto.Width
			}
			dstHeight := 1
			if dstProto != nil && dstProto.Height > 0 {
				dstHeight = dstProto.Height
			}
			if !player.CanFitItem(c.SrcSlot, dstWidth, dstHeight, srcItem.InstanceID) {
				z.refuse(player, 39, "swapped item does not fit in inventory")
				return
			}
		}
	} else if c.DstWindow == db.WindowInventory {
		// Moving into inventory
		if c.SrcWindow == db.WindowInventory && c.SrcSlot == c.DstSlot {
			return // no-op
		}
		// If dragging a spirit stone onto an equipment item, socket it
		if srcProto.Type == "spirit_stone" && c.SrcWindow == db.WindowInventory {
			var dstItem *InventoryEntry
			for i := range player.inventory {
				if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == c.DstSlot {
					dstItem = &player.inventory[i]
					break
				}
			}
			if dstItem != nil {
				dstProto := set.Items[dstItem.Vnum]
				if dstProto != nil && (dstProto.EquipSlot == "weapon" || dstProto.EquipSlot == "armor") {
					z.onSocketItem(CmdSocketItem{
						ConnID:     c.ConnID,
						StoneSlot:  c.SrcSlot,
						TargetSlot: c.DstSlot,
					})
					return
				}
			}
		}
		// Check fit
		ignoredID := int64(0)
		if c.SrcWindow == db.WindowInventory {
			ignoredID = srcItem.InstanceID
		}
		if !player.CanFitItem(c.DstSlot, srcItem.Width, srcItem.Height, ignoredID) {
			z.refuse(player, 40, "item does not fit in that slot")
			return
		}
	} else if c.DstWindow == db.WindowStorage {
		if c.SrcWindow == db.WindowStorage && c.SrcSlot == c.DstSlot {
			return // no-op
		}
		// The safebox is a grid, not a list of 45 pigeonholes. Without this the
		// destination slot is only range-checked, so a 2x3 item lands at storage
		// slot 44 and hangs off the page -- a placement the identical item is
		// refused three slots away in the bag.
		ignoredID := int64(0)
		if c.SrcWindow == db.WindowStorage {
			ignoredID = srcItem.InstanceID
		}
		if !player.CanFitItemIn(db.WindowStorage, c.DstSlot, srcItem.Width, srcItem.Height, ignoredID) {
			z.refuse(player, 40, "item does not fit in that safebox slot")
			return
		}
		// If swapping with an existing item in storage back into inventory:
		if c.SrcWindow == db.WindowInventory {
			var dstStorageItem *InventoryEntry
			for i := range player.storage {
				if player.storage[i].Window == db.WindowStorage && player.storage[i].Slot == c.DstSlot {
					dstStorageItem = &player.storage[i]
					break
				}
			}
			if dstStorageItem != nil {
				if !player.CanFitItem(c.SrcSlot, dstStorageItem.Width, dstStorageItem.Height, srcItem.InstanceID) {
					z.refuse(player, 40, "swapped storage item does not fit in inventory")
					return
				}
			}
		}
	}

	// Validated: persist the move
	z.wr.MoveItem(player.charID, player.connID, c.SrcWindow, c.SrcSlot, c.DstWindow, c.DstSlot, z.replies)
}

func (z *Zone) onMoveCommitted(r persist.MoveResult) {
	playerID, playerOnline := z.byConn[r.ConnID]
	if !playerOnline {
		return
	}
	player := z.slab.Get(playerID)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	if r.Err != nil {
		slog.Warn("zone: move item failed", "char", player.charID, "err", r.Err)
		z.refuse(player, 41, "move failed")
		z.resendInventory(player)
		return
	}

	set := z.data.Current()

	// Locate source item
	var srcItem *InventoryEntry
	srcIdx := -1
	if r.SrcWindow == db.WindowEquipment {
		srcItem = player.equipment[r.SrcSlot]
	} else if r.SrcWindow == db.WindowInventory {
		for i := range player.inventory {
			if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == r.SrcSlot {
				srcItem = &player.inventory[i]
				srcIdx = i
				break
			}
		}
	} else if r.SrcWindow == db.WindowStorage {
		for i := range player.storage {
			if player.storage[i].Window == db.WindowStorage && player.storage[i].Slot == r.SrcSlot {
				srcItem = &player.storage[i]
				srcIdx = i
				break
			}
		}
	}

	// Locate dest item (if swap)
	var dstItem *InventoryEntry
	dstIdx := -1
	if r.DstWindow == db.WindowEquipment {
		dstItem = player.equipment[r.DstSlot]
	} else if r.DstWindow == db.WindowInventory {
		for i := range player.inventory {
			if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == r.DstSlot {
				dstItem = &player.inventory[i]
				dstIdx = i
				break
			}
		}
	} else if r.DstWindow == db.WindowStorage {
		for i := range player.storage {
			if player.storage[i].Window == db.WindowStorage && player.storage[i].Slot == r.DstSlot {
				dstItem = &player.storage[i]
				dstIdx = i
				break
			}
		}
	}

	if srcItem == nil {
		z.resendInventory(player)
		return
	}

	// Re-validate the destination against the grid as it stands *now*.
	//
	// onMoveItem graded this placement when the packet arrived, but Postgres
	// decides at commit time whether the move is a plain move or a swap, and the
	// in-memory grid is not updated until here. Two MoveItem packets sent back
	// to back are drained in the same tick, so both are graded against identical
	// pre-move state: the first commits and moves an item into the cell the
	// second was told was free. Applying the second anyway MarkGrids an
	// unvalidated box over live cells, after which gridOcc attributes one item's
	// cells to another, a later ClearGrid frees cells that are still occupied,
	// and FindFreeSlot starts handing out slots that overlap.
	//
	// The item's own cells are ignored -- it is about to vacate them.
	if r.DstWindow == db.WindowInventory || r.DstWindow == db.WindowStorage {
		if !player.CanFitItemIn(r.DstWindow, r.DstSlot, srcItem.Width, srcItem.Height, srcItem.InstanceID) {
			// The row has already moved in Postgres, so the mirror is what is
			// wrong: refuse the client's view and resend the truth rather than
			// letting the two drift apart.
			slog.Warn("zone: move committed into a cell that is no longer free",
				"char", player.charID, "dst_window", r.DstWindow, "dst_slot", r.DstSlot)
			z.refuse(player, 40, "item does not fit in that slot")
			z.resendInventory(player)
			return
		}
	}

	// Clear old grid cells. The safebox has its own page in the same grid, so
	// both windows are freed here -- a storage cell left marked is a slot the
	// player can never use again.
	if r.SrcWindow == db.WindowInventory || r.SrcWindow == db.WindowStorage {
		player.ClearGridIn(r.SrcWindow, r.SrcSlot, srcItem.Width, srcItem.Height)
	}
	if (r.DstWindow == db.WindowInventory || r.DstWindow == db.WindowStorage) && dstItem != nil {
		player.ClearGridIn(r.DstWindow, r.DstSlot, dstItem.Width, dstItem.Height)
	}

	// Apply swap / move
	if r.SrcWindow == db.WindowEquipment && r.DstWindow == db.WindowInventory {
		player.equipment[r.SrcSlot] = nil
		entryCopy := *srcItem
		entryCopy.Window = db.WindowInventory
		entryCopy.Slot = r.DstSlot
		player.inventory = append(player.inventory, entryCopy)
		player.MarkGrid(r.DstSlot, entryCopy.Width, entryCopy.Height, entryCopy.InstanceID)
	} else if r.SrcWindow == db.WindowInventory && r.DstWindow == db.WindowEquipment {
		entryCopy := *srcItem
		if srcIdx >= 0 {
			player.inventory = append(player.inventory[:srcIdx], player.inventory[srcIdx+1:]...)
		}
		entryCopy.Window = db.WindowEquipment
		entryCopy.Slot = r.DstSlot
		if dstItem != nil {
			dstCopy := *dstItem
			dstCopy.Window = db.WindowInventory
			dstCopy.Slot = r.SrcSlot
			player.inventory = append(player.inventory, dstCopy)
			player.MarkGrid(r.SrcSlot, dstCopy.Width, dstCopy.Height, dstCopy.InstanceID)
		}
		player.equipment[r.DstSlot] = &entryCopy
	} else if r.SrcWindow == db.WindowInventory && r.DstWindow == db.WindowInventory {
		srcItem.Slot = r.DstSlot
		player.MarkGrid(r.DstSlot, srcItem.Width, srcItem.Height, srcItem.InstanceID)
		if dstItem != nil {
			dstItem.Slot = r.SrcSlot
			player.MarkGrid(r.SrcSlot, dstItem.Width, dstItem.Height, dstItem.InstanceID)
		}
	} else if r.SrcWindow == db.WindowInventory && r.DstWindow == db.WindowStorage {
		entryCopy := *srcItem
		if srcIdx >= 0 {
			player.inventory = append(player.inventory[:srcIdx], player.inventory[srcIdx+1:]...)
		}
		entryCopy.Window = db.WindowStorage
		entryCopy.Slot = r.DstSlot
		if dstItem != nil {
			dstCopy := *dstItem
			dstCopy.Window = db.WindowInventory
			dstCopy.Slot = r.SrcSlot
			if dstIdx >= 0 {
				player.storage = append(player.storage[:dstIdx], player.storage[dstIdx+1:]...)
			}
			player.inventory = append(player.inventory, dstCopy)
			player.MarkGrid(r.SrcSlot, dstCopy.Width, dstCopy.Height, dstCopy.InstanceID)
		}
		player.storage = append(player.storage, entryCopy)
		player.MarkGridIn(db.WindowStorage, r.DstSlot, entryCopy.Width, entryCopy.Height, entryCopy.InstanceID)
	} else if r.SrcWindow == db.WindowStorage && r.DstWindow == db.WindowInventory {
		entryCopy := *srcItem
		if srcIdx >= 0 {
			player.storage = append(player.storage[:srcIdx], player.storage[srcIdx+1:]...)
		}
		entryCopy.Window = db.WindowInventory
		entryCopy.Slot = r.DstSlot
		if dstItem != nil {
			dstCopy := *dstItem
			dstCopy.Window = db.WindowStorage
			dstCopy.Slot = r.SrcSlot
			if dstIdx >= 0 {
				player.inventory = append(player.inventory[:dstIdx], player.inventory[dstIdx+1:]...)
			}
			player.storage = append(player.storage, dstCopy)
			player.MarkGridIn(db.WindowStorage, r.SrcSlot, dstCopy.Width, dstCopy.Height, dstCopy.InstanceID)
		}
		player.inventory = append(player.inventory, entryCopy)
		player.MarkGrid(r.DstSlot, entryCopy.Width, entryCopy.Height, entryCopy.InstanceID)
	} else if r.SrcWindow == db.WindowStorage && r.DstWindow == db.WindowStorage {
		srcItem.Slot = r.DstSlot
		player.MarkGridIn(db.WindowStorage, r.DstSlot, srcItem.Width, srcItem.Height, srcItem.InstanceID)
		if dstItem != nil {
			dstItem.Slot = r.SrcSlot
			player.MarkGridIn(db.WindowStorage, r.SrcSlot, dstItem.Width, dstItem.Height, dstItem.InstanceID)
		}
	}

	if r.SrcWindow == db.WindowEquipment || r.DstWindow == db.WindowEquipment {
		z.refreshWeapon(player)
		z.recomputeStats(player)
		z.sendStatus(player)
	}

	// Refresh inventory packets to ensure client synchronization
	z.resendInventory(player)
	_ = set
}

func (z *Zone) resendInventory(player *Entity) {
	if player.conn == nil {
		return
	}
	set := z.data.Current()
	slots := make([]protocol.InvSlot, 0, len(player.inventory)+len(player.equipment))
	for _, it := range player.inventory {
		slots = append(slots, protocol.InvSlot{
			Window:      uint8(it.Window),
			Slot:        uint16(it.Slot),
			InstanceID:  uint64(it.InstanceID),
			Vnum:        uint32(it.Vnum),
			Count:       uint32(it.Count),
			Name:        itemName(set, it.Vnum),
			RefineLevel: uint8(it.RefineLevel),
			Width:       uint8(it.Width),
			Height:      uint8(it.Height),
			Socket0:     uint32(it.Sockets[0]),
			Socket1:     uint32(it.Sockets[1]),
			Socket2:     uint32(it.Sockets[2]),
			AttrType0:   it.Attrs[0].Type,
			AttrVal0:    it.Attrs[0].Value,
			AttrType1:   it.Attrs[1].Type,
			AttrVal1:    it.Attrs[1].Value,
			AttrType2:   it.Attrs[2].Type,
			AttrVal2:    it.Attrs[2].Value,
			AttrType3:   it.Attrs[3].Type,
			AttrVal3:    it.Attrs[3].Value,
			AttrType4:   it.Attrs[4].Type,
			AttrVal4:    it.Attrs[4].Value,
		})
	}
	for _, eq := range player.equipment {
		if eq == nil {
			continue
		}
		slots = append(slots, protocol.InvSlot{
			Window:      uint8(eq.Window),
			Slot:        uint16(eq.Slot),
			InstanceID:  uint64(eq.InstanceID),
			Vnum:        uint32(eq.Vnum),
			Count:       uint32(eq.Count),
			Name:        itemName(set, eq.Vnum),
			RefineLevel: uint8(eq.RefineLevel),
			Width:       uint8(eq.Width),
			Height:      uint8(eq.Height),
			Socket0:     uint32(eq.Sockets[0]),
			Socket1:     uint32(eq.Sockets[1]),
			Socket2:     uint32(eq.Sockets[2]),
			AttrType0:   eq.Attrs[0].Type,
			AttrVal0:    eq.Attrs[0].Value,
			AttrType1:   eq.Attrs[1].Type,
			AttrVal1:    eq.Attrs[1].Value,
			AttrType2:   eq.Attrs[2].Type,
			AttrVal2:    eq.Attrs[2].Value,
			AttrType3:   eq.Attrs[3].Type,
			AttrVal3:    eq.Attrs[3].Value,
			AttrType4:   eq.Attrs[4].Type,
			AttrVal4:    eq.Attrs[4].Value,
		})
	}
	for _, st := range player.storage {
		slots = append(slots, protocol.InvSlot{
			Window:      uint8(st.Window),
			Slot:        uint16(st.Slot),
			InstanceID:  uint64(st.InstanceID),
			Vnum:        uint32(st.Vnum),
			Count:       uint32(st.Count),
			Name:        itemName(set, st.Vnum),
			RefineLevel: uint8(st.RefineLevel),
			Width:       uint8(st.Width),
			Height:      uint8(st.Height),
			Socket0:     uint32(st.Sockets[0]),
			Socket1:     uint32(st.Sockets[1]),
			Socket2:     uint32(st.Sockets[2]),
			AttrType0:   st.Attrs[0].Type,
			AttrVal0:    st.Attrs[0].Value,
			AttrType1:   st.Attrs[1].Type,
			AttrVal1:    st.Attrs[1].Value,
			AttrType2:   st.Attrs[2].Type,
			AttrVal2:    st.Attrs[2].Value,
			AttrType3:   st.Attrs[3].Type,
			AttrVal3:    st.Attrs[3].Value,
			AttrType4:   st.Attrs[4].Type,
			AttrVal4:    st.Attrs[4].Value,
		})
	}
	player.conn.Send(&protocol.Inventory{Slots: slots})
}

// onUseItem handles consumable usage like healing potions.
func (z *Zone) onUseItem(c CmdUseItem) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer || player.HP <= 0 {
		return
	}

	set := z.data.Current()
	var it *InventoryEntry
	var itIdx int = -1
	for i := range player.inventory {
		if player.inventory[i].Window == c.Window && player.inventory[i].Slot == c.Slot {
			it = &player.inventory[i]
			itIdx = i
			break
		}
	}
	if it == nil {
		return
	}

	proto := set.Items[it.Vnum]
	if proto == nil {
		return
	}

	if proto.Type == "skill_book" || it.Vnum == 50300 {
		const expCost = 20000
		if player.exp < expCost {
			if player.conn != nil {
				player.conn.Send(&protocol.ChatBroadcast{
					Type:       protocol.ChatTypeNotice,
					SenderID:   0,
					SenderName: "System",
					Message:    "You need 20,000 EXP to read a skill book.",
				})
			}
			return
		}

		// Find an active Master skill (Mastery == 1)
		var targetSkill *SkillEntry
		for _, sk := range player.skills {
			if sk.Mastery == 1 && sk.Level >= 1 && sk.Level <= 10 {
				targetSkill = sk
				break
			}
		}
		if targetSkill == nil {
			if player.conn != nil {
				player.conn.Send(&protocol.ChatBroadcast{
					Type:       protocol.ChatTypeNotice,
					SenderID:   0,
					SenderName: "System",
					Message:    "You do not have any Master skills to train with this book.",
				})
			}
			return
		}

		// Deduct 20,000 EXP
		player.exp -= expCost
		z.sendStatus(player)

		// Advance mastery books
		targetSkill.BooksRead++
		neededBooks := targetSkill.Level // M1 needs 1, M2 needs 2, ..., M10 needs 10
		if targetSkill.BooksRead >= neededBooks {
			targetSkill.BooksRead = 0
			targetSkill.Level++
			if targetSkill.Level > 10 {
				targetSkill.Mastery = 2 // G1 Grand Master
				targetSkill.Level = 1
			}
		}
		now := time.Now()
		targetSkill.LastReadAt = &now

		z.wr.SaveSkill(player.charID, player.connID, targetSkill.Vnum, targetSkill.Level, targetSkill.Mastery, targetSkill.BooksRead, z.replies)
		z.saveProgress(player)

		if player.conn != nil {
			player.conn.Send(&protocol.SkillUpdate{
				SkillPoints: uint16(player.skillPoints),
				SkillVnum:   uint32(targetSkill.Vnum),
				Level:       uint8(targetSkill.Level),
				Mastery:     uint8(targetSkill.Mastery),
			})
			player.conn.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    fmt.Sprintf("Skill mastery advanced! Level is now %d (Mastery %d).", targetSkill.Level, targetSkill.Mastery),
			})
		}
	} else if proto.Type == "potion" {
		if proto.Heal > 0 {
			player.HP += proto.Heal
			if player.HP > player.MaxHP {
				player.HP = player.MaxHP
			}
			z.broadcastAround(player, vitalsPacketFor(player), 0)
		}

		if proto.AlignmentGain > 0 {
			player.alignment += proto.AlignmentGain
			if player.alignment > AlignmentMax {
				player.alignment = AlignmentMax
			}
			z.sendStatus(player)
			z.saveProgressOpt(player, true)
		}
	} else {
		return
	}

	// Consume 1 count
	if it.Count > 1 {
		it.Count--
		z.wr.ShopSell(player.charID, player.connID, c.Window, c.Slot, 1, 0, z.replies)
		if player.conn != nil {
			player.conn.Send(&protocol.ItemAdd{
				Window:     uint8(c.Window),
				Slot:       uint16(c.Slot),
				InstanceID: uint64(it.InstanceID),
				Vnum:       uint32(it.Vnum),
				Count:      uint32(it.Count),
				Name:       proto.Name,
				Width:      uint8(it.Width),
				Height:     uint8(it.Height),
			})
		}
	} else {
		player.ClearGrid(c.Slot, it.Width, it.Height)
		if itIdx >= 0 {
			player.inventory = append(player.inventory[:itIdx], player.inventory[itIdx+1:]...)
		}
		z.wr.ShopSell(player.charID, player.connID, c.Window, c.Slot, 1, 0, z.replies)
		if player.conn != nil {
			player.conn.Send(&protocol.ItemRemove{
				Window: uint8(c.Window),
				Slot:   uint16(c.Slot),
			})
		}
	}
}

// onNpcInteract opens shop or interaction dialogs.
func (z *Zone) onNpcInteract(c CmdNpcInteract) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	target := z.slab.Get(EntityID(c.NpcEntityID))
	if target != nil && target.Kind == KindPlayer && target.isPrivateShop {
		if dist2D(player.X, player.Y, target.X, target.Y) > NpcInteractionRange {
			z.refuse(player, 51, "too far away from shop")
			return
		}
		if player.conn != nil {
			player.conn.Send(&protocol.PrivateShopDialog{
				StallID: uint32(target.ID),
				Title:   target.shopTitle,
				Items:   target.shopItems,
			})
		}
		return
	}

	npc := target
	if npc == nil || npc.Kind != KindNPC {
		z.refuse(player, 50, "npc not found")
		return
	}

	if dist2D(player.X, player.Y, npc.X, npc.Y) > NpcInteractionRange {
		z.refuse(player, 51, "too far away from NPC")
		return
	}

	set := z.data.Current()
	proto := set.NPCs[npc.Vnum]
	if proto == nil {
		z.refuse(player, 52, "unknown npc")
		return
	}

	if z.checkQuestNpcInteraction(player, npc, proto) {
		return
	}

	dialogType := protocol.NpcTypeShop
	switch proto.Type {
	case "shop":
		dialogType = protocol.NpcTypeShop
	case "blacksmith":
		dialogType = protocol.NpcTypeBlacksmith
	case "storage":
		dialogType = protocol.NpcTypeStorage
	case "teleporter":
		dialogType = protocol.NpcTypeTeleporter
	}

	var shopItems []protocol.ShopItem
	if dialogType == protocol.NpcTypeShop {
		for _, si := range proto.ShopItems {
			shopItems = append(shopItems, protocol.ShopItem{
				Vnum:  uint32(si.Vnum),
				Price: uint32(si.Price),
			})
		}
	}

	var teleportDests []protocol.TeleportDestination
	if dialogType == protocol.NpcTypeTeleporter {
		for _, d := range proto.Destinations {
			teleportDests = append(teleportDests, protocol.TeleportDestination{
				Name:      d.Name,
				TargetMap: uint16(d.TargetMap),
				TargetX:   d.TargetX,
				TargetY:   d.TargetY,
				MinLevel:  uint16(d.MinLevel),
				Price:     uint32(d.Price),
			})
		}
	}

	if player.conn != nil {
		player.conn.Send(&protocol.NpcDialog{
			NpcID:                uint32(npc.ID),
			Name:                 proto.Name,
			DialogType:           uint8(dialogType),
			ShopItems:            shopItems,
			TeleportDestinations: teleportDests,
		})
		if dialogType == protocol.NpcTypeStorage {
			z.resendInventory(player)
		}
	}
}

// onShopBuy purchases an item from an NPC shop.
func (z *Zone) onShopBuy(c CmdShopBuy) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	npc := z.slab.Get(EntityID(c.NpcEntityID))
	if npc == nil || npc.Kind != KindNPC {
		z.refuse(player, 60, "npc not found")
		return
	}
	if dist2D(player.X, player.Y, npc.X, npc.Y) > NpcInteractionRange {
		z.refuse(player, 61, "too far away from NPC")
		return
	}

	if c.Count <= 0 {
		c.Count = 1
	}

	set := z.data.Current()
	proto := set.Items[c.ItemVnum]
	if proto == nil || proto.BuyPrice <= 0 {
		z.refuse(player, 62, "item cannot be bought")
		return
	}

	totalCost := int64(proto.BuyPrice) * int64(c.Count)
	if player.gold < totalCost {
		z.refuse(player, 63, "not enough Yang")
		return
	}

	width := 1
	if proto.Width > 0 {
		width = proto.Width
	}
	height := 1
	if proto.Height > 0 {
		height = proto.Height
	}

	targetSlot, fit := player.FindFreeSlot(width, height)
	if !fit {
		z.refuse(player, 64, "inventory is full")
		return
	}

	z.wr.ShopBuy(player.charID, player.connID, c.ItemVnum, c.Count, totalCost, targetSlot, z.replies)
}

func (z *Zone) onShopBuyCommitted(r persist.ShopBuyResult) {
	playerID, playerOnline := z.byConn[r.ConnID]
	if !playerOnline {
		return
	}
	player := z.slab.Get(playerID)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	if r.Err != nil {
		slog.Warn("zone: shop buy failed", "char", player.charID, "err", r.Err)
		z.refuse(player, 65, "purchase failed")
		return
	}

	player.gold = r.RemainGold
	set := z.data.Current()
	proto := set.Items[r.Item.Vnum]
	width := 1
	if proto != nil && proto.Width > 0 {
		width = proto.Width
	}
	height := 1
	if proto != nil && proto.Height > 0 {
		height = proto.Height
	}

	entry := InventoryEntry{
		InstanceID:  r.Item.InstanceID,
		Vnum:        r.Item.Vnum,
		Count:       r.Item.Count,
		Window:      r.Item.Window,
		Slot:        r.Item.Slot,
		RefineLevel: r.Item.RefineLevel,
		Width:       width,
		Height:      height,
	}
	player.inventory = append(player.inventory, entry)
	player.MarkGrid(r.Item.Slot, width, height, r.Item.InstanceID)

	if player.conn != nil {
		player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
		player.conn.Send(&protocol.ItemAdd{
			Window:      uint8(r.Item.Window),
			Slot:        uint16(r.Item.Slot),
			InstanceID:  uint64(r.Item.InstanceID),
			Vnum:        uint32(r.Item.Vnum),
			Count:       uint32(r.Item.Count),
			Name:        itemName(set, r.Item.Vnum),
			RefineLevel: uint8(r.Item.RefineLevel),
			Width:       uint8(width),
			Height:      uint8(height),
		})
	}
}

// onShopSell sells an item to an NPC shop.
func (z *Zone) onShopSell(c CmdShopSell) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	npc := z.slab.Get(EntityID(c.NpcEntityID))
	if npc == nil || npc.Kind != KindNPC {
		z.refuse(player, 70, "npc not found")
		return
	}
	if dist2D(player.X, player.Y, npc.X, npc.Y) > NpcInteractionRange {
		z.refuse(player, 71, "too far away from NPC")
		return
	}

	set := z.data.Current()
	var it *InventoryEntry
	for i := range player.inventory {
		if player.inventory[i].Window == c.Window && player.inventory[i].Slot == c.Slot {
			it = &player.inventory[i]
			break
		}
	}
	if it == nil {
		z.refuse(player, 72, "item not found")
		return
	}

	proto := set.Items[it.Vnum]
	if proto == nil || proto.SellPrice <= 0 {
		z.refuse(player, 73, "item cannot be sold")
		return
	}

	if c.Count <= 0 || c.Count > it.Count {
		c.Count = it.Count
	}

	goldGained := int64(proto.SellPrice) * int64(c.Count)
	z.wr.ShopSell(player.charID, player.connID, c.Window, c.Slot, c.Count, goldGained, z.replies)
}

func (z *Zone) onShopSellCommitted(r persist.ShopSellResult) {
	playerID, playerOnline := z.byConn[r.ConnID]
	if !playerOnline {
		return
	}
	player := z.slab.Get(playerID)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	if r.Err != nil {
		slog.Warn("zone: shop sell failed", "char", player.charID, "err", r.Err)
		z.refuse(player, 74, "sale failed")
		return
	}

	player.gold = r.NewGold

	// Update inventory mirror
	for i := range player.inventory {
		if player.inventory[i].Window == r.Window && player.inventory[i].Slot == r.Slot {
			if player.inventory[i].Count > r.Count {
				player.inventory[i].Count -= r.Count
			} else {
				player.ClearGrid(r.Slot, player.inventory[i].Width, player.inventory[i].Height)
				player.inventory = append(player.inventory[:i], player.inventory[i+1:]...)
			}
			break
		}
	}

	if player.conn != nil {
		player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
		player.conn.Send(&protocol.ItemRemove{
			Window: uint8(r.Window),
			Slot:   uint16(r.Slot),
		})
	}
}

// onRefineItem attempts to upgrade an item at the Blacksmith.
func (z *Zone) onRefineItem(c CmdRefineItem) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	set := z.data.Current()

	// Verify player is near Blacksmith
	nearBlacksmith := false
	z.slab.Each(func(e *Entity) {
		if e.Kind == KindNPC {
			if npcProto := set.NPCs[e.Vnum]; npcProto != nil && npcProto.Type == "blacksmith" {
				if dist2D(player.X, player.Y, e.X, e.Y) <= NpcInteractionRange {
					nearBlacksmith = true
				}
			}
		}
	})
	if !nearBlacksmith {
		z.refuse(player, 85, "must be near Blacksmith to upgrade")
		return
	}

	// Locate item
	var it *InventoryEntry
	for i := range player.inventory {
		if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == c.Slot {
			it = &player.inventory[i]
			break
		}
	}
	if it == nil {
		z.refuse(player, 80, "item not found")
		return
	}

	if it.RefineLevel >= 9 {
		z.refuse(player, 81, "item cannot be upgraded further")
		return
	}

	yangCost := 1000 * (it.RefineLevel + 1)
	if player.gold < int64(yangCost) {
		z.refuse(player, 82, "insufficient Yang for upgrade")
		return
	}

	var matVnums, matCounts []int
	successRate := 100
	switch it.RefineLevel {
	case 0:
		successRate = 80
	case 1:
		successRate = 70
	case 2:
		successRate = 60
	case 3:
		successRate = 50
	case 4:
		successRate = 40
	case 5:
		successRate = 30
	case 6:
		matVnums = []int{101}
		matCounts = []int{1}
		successRate = 25
	case 7:
		matVnums = []int{101, 201}
		matCounts = []int{2, 1}
		successRate = 20
	case 8:
		matVnums = []int{101, 201}
		matCounts = []int{3, 2}
		successRate = 15
	}

	// Verify materials
	for idx, mv := range matVnums {
		cnt := matCounts[idx]
		have := 0
		for _, invIt := range player.inventory {
			if invIt.Window == db.WindowInventory && invIt.Vnum == mv {
				have += invIt.Count
			}
		}
		if have < cnt {
			z.refuse(player, 83, "insufficient upgrade materials")
			return
		}
	}

	useScroll := c.UseScroll
	scrollVnum := int(c.ScrollVnum)
	if scrollVnum == 0 && useScroll {
		scrollVnum = 70001
	}

	bonusRate := 0
	failMode := db.FailModeDestroy

	if scrollVnum > 0 {
		hasScroll := false
		for _, invIt := range player.inventory {
			if invIt.Window == db.WindowInventory && invIt.Vnum == scrollVnum && invIt.Count > 0 {
				hasScroll = true
				break
			}
		}
		if !hasScroll {
			z.refuse(player, 83, "scroll not found in inventory")
			return
		}

		switch scrollVnum {
		case 70001: // Blessing Scroll
			failMode = db.FailModeDowngrade
			bonusRate = 0
		case 70002: // Scroll of War
			if it.RefineLevel >= 4 {
				z.refuse(player, 86, "scroll of war cannot be used on items +4 or higher")
				return
			}
			failMode = db.FailModeDowngrade
			bonusRate = 100
		case 70003: // Dragon Scroll (+10%)
			failMode = db.FailModeDowngrade
			bonusRate = 10
		case 70004: // Blacksmith Handbook (+20%)
			failMode = db.FailModeDowngrade
			bonusRate = 20
		case 70005: // Magic Stone (no loss)
			failMode = db.FailModePreserve
			bonusRate = 0
		case 70006: // Ritual Stone (+10%, lvl 80+)
			if player.level < 80 {
				z.refuse(player, 87, "ritual stone requires character level 80+")
				return
			}
			failMode = db.FailModePreserve
			bonusRate = 10
		case 70007: // Seal of the Gods (+30%, no loss)
			failMode = db.FailModePreserve
			bonusRate = 30
		default:
			z.refuse(player, 88, "unknown upgrade scroll")
			return
		}

		matVnums = append(matVnums, scrollVnum)
		matCounts = append(matCounts, 1)
	}

	finalRate := successRate + bonusRate
	if finalRate > 100 {
		finalRate = 100
	}
	success := z.rng.IntN(100) < finalRate
	z.wr.RefineItem(player.charID, player.connID, c.Slot, yangCost, matVnums, matCounts, success, failMode, z.replies)
}

func (z *Zone) onRefineCommitted(r persist.RefineResult) {
	playerID, playerOnline := z.byConn[r.ConnID]
	if !playerOnline {
		return
	}
	player := z.slab.Get(playerID)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	if r.Err != nil {
		slog.Warn("zone: refine failed", "char", player.charID, "err", r.Err)
		if player.conn != nil {
			player.conn.Send(&protocol.ServerError{Code: 84, Message: "refine failed: " + r.Err.Error()})
		}
		return
	}

	player.gold = r.Outcome.NewGold
	if player.conn != nil {
		player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
	}

	set := z.data.Current()

	if r.Outcome.Destroyed {
		// Remove from inventory mirror
		for i := range player.inventory {
			if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == r.Slot {
				player.ClearGrid(r.Slot, player.inventory[i].Width, player.inventory[i].Height)
				player.inventory = append(player.inventory[:i], player.inventory[i+1:]...)
				break
			}
		}
		if player.conn != nil {
			player.conn.Send(&protocol.ItemRemove{
				Window: uint8(db.WindowInventory),
				Slot:   uint16(r.Slot),
			})
			player.conn.Send(&protocol.RefineResult{
				OK:        false,
				Destroyed: true,
				NewLevel:  0,
			})
		}
	} else {
		for i := range player.inventory {
			if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == r.Slot {
				player.inventory[i].RefineLevel = r.Outcome.NewLevel
				if player.conn != nil {
					player.conn.Send(&protocol.ItemAdd{
						Window:      uint8(db.WindowInventory),
						Slot:        uint16(r.Slot),
						InstanceID:  uint64(player.inventory[i].InstanceID),
						Vnum:        uint32(player.inventory[i].Vnum),
						Count:       uint32(player.inventory[i].Count),
						Name:        itemName(set, player.inventory[i].Vnum),
						RefineLevel: uint8(r.Outcome.NewLevel),
						Width:       uint8(player.inventory[i].Width),
						Height:      uint8(player.inventory[i].Height),
					})
					player.conn.Send(&protocol.RefineResult{
						OK:        r.Outcome.Ok,
						Destroyed: false,
						NewLevel:  uint8(r.Outcome.NewLevel),
					})
				}
				break
			}
		}
	}

	// Always sync inventory materials that were deducted
	z.resendInventory(player)
}

func (z *Zone) onSocketItem(c CmdSocketItem) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	set := z.data.Current()

	// Locate stone
	var stoneItem *InventoryEntry
	for i := range player.inventory {
		if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == c.StoneSlot {
			stoneItem = &player.inventory[i]
			break
		}
	}
	if stoneItem == nil {
		z.refuse(player, 90, "spirit stone not found")
		return
	}
	stoneProto := set.Items[stoneItem.Vnum]
	if stoneProto == nil || stoneProto.Type != "spirit_stone" {
		z.refuse(player, 91, "item is not a spirit stone")
		return
	}

	// Locate target equipment
	var targetItem *InventoryEntry
	for i := range player.inventory {
		if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == c.TargetSlot {
			targetItem = &player.inventory[i]
			break
		}
	}
	if targetItem == nil {
		z.refuse(player, 92, "target equipment not found")
		return
	}
	targetProto := set.Items[targetItem.Vnum]
	if targetProto == nil || (targetProto.EquipSlot != "weapon" && targetProto.EquipSlot != "armor") {
		z.refuse(player, 93, "spirit stones can only be socketed into weapons or armor")
		return
	}

	// Check if target has an empty socket
	hasEmptySocket := false
	for _, s := range targetItem.Sockets {
		if s == 0 {
			hasEmptySocket = true
			break
		}
	}
	if !hasEmptySocket {
		z.refuse(player, 94, "target item has no empty sockets")
		return
	}

	z.wr.SocketSpiritStone(player.charID, player.connID, c.StoneSlot, c.TargetSlot, z.replies)
}

func (z *Zone) onSocketCommitted(r persist.SocketResult) {
	playerID, playerOnline := z.byConn[r.ConnID]
	if !playerOnline {
		return
	}
	player := z.slab.Get(playerID)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	if r.Err != nil {
		z.refuse(player, 95, "socketing failed: "+r.Err.Error())
		return
	}

	// Update memory: target item sockets
	for i := range player.inventory {
		if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == r.TargetSlot {
			player.inventory[i].Sockets = r.Outcome.Sockets
			break
		}
	}

	// Deduct stone from memory
	for i := range player.inventory {
		if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Slot == r.StoneSlot {
			if player.inventory[i].Count <= 1 {
				player.ClearGrid(r.StoneSlot, player.inventory[i].Width, player.inventory[i].Height)
				player.inventory = append(player.inventory[:i], player.inventory[i+1:]...)
			} else {
				player.inventory[i].Count--
			}
			break
		}
	}

	z.recomputeStats(player)
	z.resendInventory(player)
	z.sendStatus(player)
}
