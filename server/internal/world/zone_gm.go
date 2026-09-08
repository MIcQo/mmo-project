package world

import (
	"fmt"
	"strconv"
	"strings"

	"mmo/server/internal/gamedata"
	"mmo/server/internal/protocol"
)

type CmdGMCommand struct {
	ConnID     uint64
	TargetName string
	Command    string
	Args       string
	Reply      chan<- GMCommandResponse
}

func (CmdGMCommand) isCmd() {}

type GMCommandResponse struct {
	OK      bool
	Message string
}

func (z *Zone) replyGM(c CmdGMCommand, player *Entity, ok bool, msg string) {
	resp := GMCommandResponse{OK: ok, Message: msg}
	if c.Reply != nil {
		select {
		case c.Reply <- resp:
		default:
		}
	}
	if player != nil && player.conn != nil {
		player.conn.Send(&protocol.GMCommandResult{OK: ok, Message: msg})
	}
}

func (z *Zone) findPlayerByName(name string) *Entity {
	for _, id := range z.byChar {
		e := z.slab.Get(id)
		if e != nil && strings.EqualFold(e.Name, name) {
			return e
		}
	}
	return nil
}

func (z *Zone) onGMCommand(c CmdGMCommand) {
	var player *Entity
	if c.ConnID != 0 {
		player = z.playerByConn(c.ConnID)
	}
	if player == nil && c.TargetName != "" {
		player = z.findPlayerByName(c.TargetName)
	}

	if c.ConnID != 0 && (player == nil || !player.isGM) {
		z.replyGM(c, player, false, "permission denied: not a GM")
		return
	}
	if player == nil {
		z.replyGM(c, nil, false, "player not found in this zone")
		return
	}

	cmd := strings.TrimPrefix(strings.TrimSpace(c.Command), "/")
	argsStr := strings.TrimSpace(c.Args)
	if argsStr == "" && strings.Contains(cmd, " ") {
		parts := strings.SplitN(cmd, " ", 2)
		cmd = parts[0]
		argsStr = parts[1]
	}
	cmd = strings.ToLower(cmd)
	args := strings.Fields(argsStr)

	switch cmd {
	case "m", "mob":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /m <vnum> [count]")
			return
		}
		vnum, err := strconv.Atoi(args[0])
		if err != nil {
			z.replyGM(c, player, false, "invalid mob vnum")
			return
		}
		count := 1
		if len(args) >= 2 {
			if cnt, err := strconv.Atoi(args[1]); err == nil && cnt > 0 {
				count = cnt
			}
		}
		if count > 50 {
			count = 50
		}
		set := z.data.Current()
		proto := set.Mobs[vnum]
		if proto == nil {
			z.replyGM(c, player, false, fmt.Sprintf("unknown mob vnum %d", vnum))
			return
		}

		spawned := 0
		for i := 0; i < count; i++ {
			m := z.slab.Alloc()
			if m == nil {
				break
			}
			if proto.Rank == "metin" {
				m.Kind = KindMetin
			} else {
				m.Kind = KindMob
			}
			m.Vnum = proto.Vnum
			m.Name = proto.Name
			m.Weapon = ParseWeaponType(proto.WeaponType)
			m.HP, m.MaxHP = proto.MaxHP, proto.MaxHP
			m.level = proto.Level
			offset := float32(i) * 0.5
			m.X, m.Y = player.X+offset, player.Y+offset
			m.homeX, m.homeY = m.X, m.Y
			m.state = MobIdle
			m.cellIdx = z.grid.CellAt(m.X, m.Y)
			z.grid.Add(m.cellIdx, m.ID)
			z.broadcastAround(m, spawnPacketFor(m), 0)
			spawned++
		}
		z.replyGM(c, player, true, fmt.Sprintf("spawned %d of %s (%d)", spawned, proto.Name, vnum))

	case "item":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /item <vnum> [count]")
			return
		}
		vnum, err := strconv.Atoi(args[0])
		if err != nil {
			z.replyGM(c, player, false, "invalid item vnum")
			return
		}
		count := 1
		if len(args) >= 2 {
			if cnt, err := strconv.Atoi(args[1]); err == nil && cnt > 0 {
				count = cnt
			}
		}
		set := z.data.Current()
		proto := set.Items[vnum]
		if proto == nil {
			z.replyGM(c, player, false, fmt.Sprintf("unknown item vnum %d", vnum))
			return
		}
		slot, ok := player.FindFreeSlot(proto.Width, proto.Height)
		if !ok {
			z.replyGM(c, player, false, "inventory is full")
			return
		}
		z.wr.ShopBuy(player.charID, player.connID, vnum, count, 0, slot, z.replies)
		z.replyGM(c, player, true, fmt.Sprintf("created item %s (%d) x%d", proto.Name, vnum, count))

	case "gold":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /gold <amount>")
			return
		}
		amount, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil {
			z.replyGM(c, player, false, "invalid gold amount")
			return
		}
		player.gold += amount
		if player.gold < 0 {
			player.gold = 0
		}
		if player.conn != nil {
			player.conn.Send(&protocol.GoldUpdate{Gold: uint64(player.gold)})
		}
		z.saveProgress(player)
		z.replyGM(c, player, true, fmt.Sprintf("gold updated to %d", player.gold))

	case "level":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /level <target_level>")
			return
		}
		maxLvl := z.data.Current().MaxLevel()
		lvl, err := strconv.Atoi(args[0])
		if err != nil || lvl < 1 || lvl > maxLvl {
			z.replyGM(c, player, false, fmt.Sprintf("level must be 1..%d", maxLvl))
			return
		}
		player.level = lvl
		player.pearlsAwarded = 0
		z.recomputeStats(player)
		player.HP = player.MaxHP
		player.sp = player.maxSP
		z.broadcastAround(player, &protocol.LevelUp{ID: uint32(player.ID), Level: uint16(player.level)}, 0)
		z.broadcastAround(player, vitalsPacketFor(player), 0)
		z.sendStatus(player)
		z.saveProgressOpt(player, true)
		z.replyGM(c, player, true, fmt.Sprintf("level set to %d", player.level))

	case "sethorse":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /sethorse <level>")
			return
		}
		hlvl, err := strconv.Atoi(args[0])
		if err != nil || hlvl < 0 || hlvl > 40 {
			z.replyGM(c, player, false, "horse level must be 0..40")
			return
		}
		player.horseLevel = hlvl
		z.broadcastAround(player, &protocol.MountUpdate{
			EntityID:   uint32(player.ID),
			Mounted:    player.isMounted,
			HorseLevel: uint8(player.horseLevel),
		}, 0)
		z.saveProgress(player)
		z.replyGM(c, player, true, fmt.Sprintf("horse level set to %d", player.horseLevel))

	case "go":
		if len(args) < 2 {
			z.replyGM(c, player, false, "usage: /go <x> <y>")
			return
		}
		x, errX := strconv.ParseFloat(args[0], 32)
		y, errY := strconv.ParseFloat(args[1], 32)
		if errX != nil || errY != nil {
			z.replyGM(c, player, false, "invalid coordinates")
			return
		}
		player.X, player.Y = float32(x), float32(y)
		player.moveBudget = player.effectiveMoveSpeed() * MoveBudgetSeconds
		z.moveEntity(player, &protocol.EntityMove{ID: uint32(player.ID), X: player.X, Y: player.Y, Yaw: player.Yaw, Moving: false})
		if player.conn != nil {
			player.conn.Send(&protocol.MoveCorrect{Seq: player.lastMoveSeq + 1, X: player.X, Y: player.Y})
		}
		z.replyGM(c, player, true, fmt.Sprintf("teleported to (%.1f, %.1f)", player.X, player.Y))

	case "warp":
		if len(args) < 2 {
			z.replyGM(c, player, false, "usage: /warp <x> <y> OR /warp <map_id> <x> <y>")
			return
		}
		if len(args) == 2 {
			x, errX := strconv.ParseFloat(args[0], 32)
			y, errY := strconv.ParseFloat(args[1], 32)
			if errX != nil || errY != nil {
				z.replyGM(c, player, false, "invalid coordinates")
				return
			}
			player.X, player.Y = float32(x), float32(y)
			player.moveBudget = player.effectiveMoveSpeed() * MoveBudgetSeconds
			z.moveEntity(player, &protocol.EntityMove{ID: uint32(player.ID), X: player.X, Y: player.Y, Yaw: player.Yaw, Moving: false})
			if player.conn != nil {
				player.conn.Send(&protocol.MoveCorrect{Seq: player.lastMoveSeq + 1, X: player.X, Y: player.Y})
			}
			z.replyGM(c, player, true, fmt.Sprintf("warped to (%.1f, %.1f)", player.X, player.Y))
			return
		}
		mapID, errM := strconv.Atoi(args[0])
		x, errX := strconv.ParseFloat(args[1], 32)
		y, errY := strconv.ParseFloat(args[2], 32)
		if errM != nil || errX != nil || errY != nil {
			z.replyGM(c, player, false, "invalid warp parameters")
			return
		}
		if mapID == z.MapID {
			player.X, player.Y = float32(x), float32(y)
			player.moveBudget = player.effectiveMoveSpeed() * MoveBudgetSeconds
			z.moveEntity(player, &protocol.EntityMove{ID: uint32(player.ID), X: player.X, Y: player.Y, Yaw: player.Yaw, Moving: false})
			if player.conn != nil {
				player.conn.Send(&protocol.MoveCorrect{Seq: player.lastMoveSeq + 1, X: player.X, Y: player.Y})
			}
			z.replyGM(c, player, true, fmt.Sprintf("warped to (%.1f, %.1f)", player.X, player.Y))
			return
		}

		player.warping = true
		warp := gamedata.Warp{
			ID:        fmt.Sprintf("gm_warp_%d", mapID),
			TargetMap: mapID,
			TargetX:   float32(x),
			TargetY:   float32(y),
		}
		z.pendingWarps = append(z.pendingWarps, warpReq{
			entity:        player.ID,
			warp:          warp,
			targetZoneID:  mapID,
			targetChannel: z.ChannelID,
		})
		z.replyGM(c, player, true, fmt.Sprintf("warping to map %d at (%.1f, %.1f)", mapID, x, y))

	case "exp":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /exp <amount>")
			return
		}
		amount, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || amount <= 0 {
			z.replyGM(c, player, false, "invalid exp amount")
			return
		}
		z.awardExp(player, amount)
		z.saveProgressOpt(player, true)
		z.replyGM(c, player, true, fmt.Sprintf("awarded %d exp", amount))

	case "kill":
		player.HP = 0
		z.onPlayerDeath(player, nil)
		z.replyGM(c, player, true, "killed player")

	case "alignment":
		if len(args) < 1 {
			z.replyGM(c, player, false, "usage: /alignment <points>")
			return
		}
		val, err := strconv.Atoi(args[0])
		if err != nil || val < AlignmentMin || val > AlignmentMax {
			z.replyGM(c, player, false, fmt.Sprintf("alignment must be %d..%d", AlignmentMin, AlignmentMax))
			return
		}
		player.alignment = val
		z.sendStatus(player)
		z.saveProgressOpt(player, true)
		z.replyGM(c, player, true, fmt.Sprintf("alignment set to %d (%s)", player.alignment, RankTierName(player.alignment)))

	default:
		z.replyGM(c, player, false, fmt.Sprintf("unknown GM command: %s", c.Command))
	}
}
