package world

import (
	"fmt"
	"log/slog"
	"sort"

	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	"mmo/server/internal/persist"
	"mmo/server/internal/protocol"
)

// onQuestAction handles client quest accept, complete, and abandon requests.
func (z *Zone) onQuestAction(c CmdQuestAction) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer || player.HP <= 0 || player.warping {
		return
	}

	set := z.data.Current()
	quest, ok := set.Quests[int(c.QuestID)]
	if !ok {
		z.refuse(player, 70, "quest not found")
		return
	}

	switch c.Action {
	case 1: // Accept
		if player.level < quest.MinLevel {
			z.refuse(player, 71, fmt.Sprintf("you must be level %d to accept this quest", quest.MinLevel))
			return
		}
		if q, exists := player.quests[quest.ID]; exists && q.State != 0 {
			z.refuse(player, 72, "quest already accepted or completed")
			return
		}
		progress := 0
		if quest.Type == "collect" || quest.Type == "deliver" {
			count := 0
			for _, it := range player.inventory {
				if it.Window == db.WindowInventory && it.Vnum == quest.TargetVnum {
					count += it.Count
				}
			}
			if count > quest.TargetCount {
				count = quest.TargetCount
			}
			progress = count
		}
		player.quests[quest.ID] = &QuestProgress{
			QuestID:  quest.ID,
			State:    1,
			Progress: progress,
		}
		if player.conn != nil {
			player.conn.Send(&protocol.QuestUpdate{
				QuestID:     uint32(quest.ID),
				State:       1,
				Progress:    uint32(progress),
				TargetCount: uint32(quest.TargetCount),
			})
		}
		z.wr.SaveCharacterQuest(player.charID, quest.ID, 1, progress)

	case 2: // Complete
		q, exists := player.quests[quest.ID]
		if !exists || q.State != 1 {
			z.refuse(player, 73, "quest is not active")
			return
		}

		// Verify objectives
		consumeVnum := 0
		consumeCount := 0
		switch quest.Type {
		case "kill":
			if q.Progress < quest.TargetCount {
				z.refuse(player, 74, "quest objective not yet complete")
				return
			}
		case "collect", "deliver":
			count := 0
			for _, it := range player.inventory {
				if it.Window == db.WindowInventory && it.Vnum == quest.TargetVnum {
					count += it.Count
				}
			}
			if count < quest.TargetCount {
				z.refuse(player, 75, "missing required quest items")
				return
			}
			consumeVnum = quest.TargetVnum
			consumeCount = quest.TargetCount
		case "dialog":
			// Dialog quests complete immediately upon turn-in
		}

		// If quest awards an item, verify inventory space
		targetSlot := 0
		if quest.RewardItemVnum > 0 && quest.RewardItemCount > 0 {
			width := 1
			height := 1
			if p := set.Items[quest.RewardItemVnum]; p != nil {
				if p.Width > 0 {
					width = p.Width
				}
				if p.Height > 0 {
					height = p.Height
				}
			}
			slot, canFit := player.FindFreeSlot(width, height)
			if !canFit {
				z.refuse(player, 76, "inventory is full")
				return
			}
			targetSlot = slot
		}

		// Complete in database atomically
		z.wr.CompleteQuest(player.connID, player.charID, quest.ID,
			consumeVnum, consumeCount,
			quest.RewardExp, quest.RewardGold,
			quest.RewardHorseLevel,
			quest.RewardItemVnum, quest.RewardItemCount, targetSlot,
			z.replies)

	case 3: // Abandon
		q, exists := player.quests[quest.ID]
		if !exists || q.State != 1 {
			z.refuse(player, 77, "quest is not active")
			return
		}
		delete(player.quests, quest.ID)
		if player.conn != nil {
			player.conn.Send(&protocol.QuestUpdate{
				QuestID:     uint32(quest.ID),
				State:       0,
				Progress:    0,
				TargetCount: uint32(quest.TargetCount),
			})
		}
		z.wr.SaveCharacterQuest(player.charID, quest.ID, 0, 0)
	}
}

// onCompleteQuestCommitted applies committed quest completion rewards and inventory updates.
func (z *Zone) onCompleteQuestCommitted(r persist.CompleteQuestResult) {
	playerID, playerOnline := z.byConn[r.ConnID]
	if !playerOnline {
		return
	}
	player := z.slab.Get(playerID)
	if player == nil || player.Kind != KindPlayer {
		return
	}

	if r.Err != nil {
		slog.Warn("zone: quest complete failed", "char", player.charID, "quest", r.QuestID, "err", r.Err)
		z.refuse(player, 78, "quest completion failed: "+r.Err.Error())
		return
	}

	set := z.data.Current()
	quest := set.Quests[r.QuestID]

	// Mark completed in entity memory
	targetCount := 0
	if quest != nil {
		targetCount = quest.TargetCount
	}
	player.quests[r.QuestID] = &QuestProgress{
		QuestID:  r.QuestID,
		State:    2,
		Progress: targetCount,
	}

	// Remove consumed items from inventory
	if r.ConsumVnum > 0 && r.ConsumeCount > 0 {
		remaining := r.ConsumeCount
		for i := 0; i < len(player.inventory); {
			if player.inventory[i].Window == db.WindowInventory && player.inventory[i].Vnum == r.ConsumVnum {
				if player.inventory[i].Count <= remaining {
					remaining -= player.inventory[i].Count
					player.ClearGrid(player.inventory[i].Slot, player.inventory[i].Width, player.inventory[i].Height)
					player.inventory = append(player.inventory[:i], player.inventory[i+1:]...)
					continue
				} else {
					player.inventory[i].Count -= remaining
					remaining = 0
					i++
				}
			} else {
				i++
			}
			if remaining <= 0 {
				break
			}
		}
	}

	// Update gold
	player.gold = r.NewGold
	if player.conn != nil {
		player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
	}

	// Update horse level
	horseLevelChanged := r.NewHorseLevel > player.horseLevel
	player.horseLevel = r.NewHorseLevel
	if horseLevelChanged {
		z.broadcastAround(player, &protocol.MountUpdate{
			EntityID:   uint32(player.ID),
			Mounted:    player.isMounted,
			HorseLevel: uint8(player.horseLevel),
		}, 0)
	}

	// Add reward item to memory mirror and mark grid
	if r.RewardItem != nil {
		width := 1
		height := 1
		if p := set.Items[r.RewardItem.Vnum]; p != nil {
			if p.Width > 0 {
				width = p.Width
			}
			if p.Height > 0 {
				height = p.Height
			}
		}
		player.inventory = append(player.inventory, InventoryEntry{
			InstanceID:  r.RewardItem.InstanceID,
			Vnum:        r.RewardItem.Vnum,
			Count:       r.RewardItem.Count,
			Window:      r.RewardItem.Window,
			Slot:        r.RewardItem.Slot,
			RefineLevel: r.RewardItem.RefineLevel,
			Sockets:     r.RewardItem.Sockets,
			Attrs:       r.RewardItem.Attrs,
			Width:       width,
			Height:      height,
		})
		player.MarkGrid(r.RewardItem.Slot, width, height, r.RewardItem.InstanceID)
	}

	// Resend inventory and quest update
	z.resendInventory(player)
	if player.conn != nil {
		player.conn.Send(&protocol.QuestUpdate{
			QuestID:     uint32(r.QuestID),
			State:       2,
			Progress:    uint32(targetCount),
			TargetCount: uint32(targetCount),
		})
	}

	// Award EXP (handles level-up, status points, and progress save)
	if r.RewardExp > 0 {
		z.awardExp(player, r.RewardExp)
	}
}

// onMountToggle toggles mounting and dismounting the player's horse.
func (z *Zone) onMountToggle(c CmdMountToggle) {
	id, ok := z.byConn[c.ConnID]
	if !ok {
		return
	}
	player := z.slab.Get(id)
	if player == nil || player.Kind != KindPlayer || player.HP <= 0 || player.warping {
		return
	}

	if player.horseLevel <= 0 {
		z.refuse(player, 60, "you do not have a horse")
		return
	}
	if player.level < 10 {
		z.refuse(player, 61, "riding requires level 10")
		return
	}

	player.isMounted = !player.isMounted
	player.moveBudget = player.effectiveMoveSpeed() * MoveBudgetSeconds
	z.saveProgress(player)

	z.broadcastAround(player, &protocol.MountUpdate{
		EntityID:   uint32(player.ID),
		Mounted:    player.isMounted,
		HorseLevel: uint8(player.horseLevel),
	}, 0)
}

// updateQuestKillProgress increments progress on kill quests for the killer and party members.
func (z *Zone) updateQuestKillProgress(killer *Entity, mobVnum int) {
	if killer == nil || killer.Kind != KindPlayer {
		return
	}

	set := z.data.Current()

	// Helper to check and increment kill count for one player
	checkPlayer := func(p *Entity) {
		if p == nil || p.Kind != KindPlayer {
			return
		}
		for _, q := range p.quests {
			if q.State != 1 {
				continue
			}
			questProto := set.Quests[q.QuestID]
			if questProto == nil || questProto.Type != "kill" || questProto.TargetVnum != mobVnum {
				continue
			}
			if q.Progress < questProto.TargetCount {
				q.Progress++
				if p.conn != nil {
					p.conn.Send(&protocol.QuestUpdate{
						QuestID:     uint32(q.QuestID),
						State:       1,
						Progress:    uint32(q.Progress),
						TargetCount: uint32(questProto.TargetCount),
					})
				}
				z.wr.SaveCharacterQuest(p.charID, q.QuestID, 1, q.Progress)
			}
		}
	}

	checkPlayer(killer)

	// If killer is in a party, also credit nearby party members
	if killer.partyID != 0 {
		z.slab.Each(func(other *Entity) {
			if other != killer && other.Kind == KindPlayer && other.partyID == killer.partyID {
				if dist2D(killer.X, killer.Y, other.X, other.Y) <= 30.0 {
					checkPlayer(other)
				}
			}
		})
	}
}

// checkQuestNpcInteraction checks if the clicked NPC has any relevant quest dialogs for the player.
// Returns true if a quest dialog was sent and handled.
func (z *Zone) checkQuestNpcInteraction(player *Entity, npc *Entity, proto *gamedata.NPC) bool {
	if player.conn == nil {
		return false
	}
	set := z.data.Current()

	// 1. Check if the player has an active quest with this NPC as EndNPC (or StartNPC)
	for _, q := range player.quests {
		if q.State != 1 {
			continue
		}
		questProto := set.Quests[q.QuestID]
		if questProto == nil {
			continue
		}
		endNPC := questProto.EndNPC
		if endNPC == 0 {
			endNPC = questProto.StartNPC
		}
		if endNPC == npc.Vnum {
			// Found active quest for this NPC!
			ready := false
			switch questProto.Type {
			case "kill":
				ready = q.Progress >= questProto.TargetCount
			case "collect", "deliver":
				count := 0
				for _, it := range player.inventory {
					if it.Window == db.WindowInventory && it.Vnum == questProto.TargetVnum {
						count += it.Count
					}
				}
				ready = count >= questProto.TargetCount
				// Update live progress display if count changed
				if count > questProto.TargetCount {
					count = questProto.TargetCount
				}
				if q.Progress != count {
					q.Progress = count
					player.conn.Send(&protocol.QuestUpdate{
						QuestID:     uint32(q.QuestID),
						State:       1,
						Progress:    uint32(q.Progress),
						TargetCount: uint32(questProto.TargetCount),
					})
					z.wr.SaveCharacterQuest(player.charID, q.QuestID, 1, q.Progress)
				}
			case "dialog":
				ready = true
			}

			dialogText := questProto.DialogProgress
			if ready {
				dialogText = questProto.DialogComplete
			}

			player.conn.Send(&protocol.QuestDialog{
				NpcID:            uint32(npc.ID),
				QuestID:          uint32(questProto.ID),
				Title:            questProto.Title,
				Text:             dialogText,
				State:            1, // active
				RewardExp:        uint64(questProto.RewardExp),
				RewardGold:       uint64(questProto.RewardGold),
				RewardItemVnum:   uint32(questProto.RewardItemVnum),
				RewardItemCount:  uint32(questProto.RewardItemCount),
				RewardHorseLevel: uint8(questProto.RewardHorseLevel),
			})
			return true
		}
	}

	// 2. Check if there is an available quest to start at this NPC
	var availableQuests []*gamedata.Quest
	for _, qp := range set.Quests {
		if qp.StartNPC == npc.Vnum {
			availableQuests = append(availableQuests, qp)
		}
	}
	sort.Slice(availableQuests, func(i, j int) bool {
		return availableQuests[i].ID < availableQuests[j].ID
	})

	for _, questProto := range availableQuests {
		q := player.quests[questProto.ID]
		if (q == nil || q.State == 0) && player.level >= questProto.MinLevel {
			player.conn.Send(&protocol.QuestDialog{
				NpcID:            uint32(npc.ID),
				QuestID:          uint32(questProto.ID),
				Title:            questProto.Title,
				Text:             questProto.DialogStart,
				State:            0, // available to accept
				RewardExp:        uint64(questProto.RewardExp),
				RewardGold:       uint64(questProto.RewardGold),
				RewardItemVnum:   uint32(questProto.RewardItemVnum),
				RewardItemCount:  uint32(questProto.RewardItemCount),
				RewardHorseLevel: uint8(questProto.RewardHorseLevel),
			})
			return true
		}
	}

	// 3. If NPC type is "quest" or "stable_boy" and no quests are available, send informational dialog
	if proto.Type == "quest" || proto.Type == "stable_boy" {
		player.conn.Send(&protocol.QuestDialog{
			NpcID:   uint32(npc.ID),
			QuestID: 0,
			Title:   proto.Name,
			Text:    "Greetings, traveler. I have no tasks for you right now.",
			State:   2, // nothing to accept/turn-in
		})
		return true
	}

	return false
}
