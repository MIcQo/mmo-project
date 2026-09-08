package game

import (
	"fmt"
	"strings"
	"time"

	"mmo/server/internal/db"
	inet "mmo/server/internal/net"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// handleGMCommand executes GM administrative commands.
func (s *Server) handleGMCommand(c *inet.Conn, sess *session, cmd, args string) {
	// 1. Verify GM authorization
	if !sess.isGM {
		// Verify account or character in database if not cached
		if sess.accountID != 0 {
			if banned, _, err := db.IsAccountBanned(s.ctx, s.pool, sess.accountID); err == nil && banned {
				c.Send(&protocol.ServerError{Code: 91, Message: "account is banned"})
				c.Close()
				return
			}
		}
	}
	if !sess.isGM {
		c.Send(&protocol.GMCommandResult{OK: false, Message: "permission denied: not a GM"})
		return
	}

	cmd = strings.TrimPrefix(strings.TrimSpace(cmd), "/")
	if args == "" && strings.Contains(cmd, " ") {
		parts := strings.SplitN(cmd, " ", 2)
		cmd = parts[0]
		args = parts[1]
	}
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	args = strings.TrimSpace(args)
	argList := strings.Fields(args)

	switch cmd {
	case "notice":
		if args == "" {
			c.Send(&protocol.GMCommandResult{OK: false, Message: "usage: /notice <message>"})
			return
		}
		s.BroadcastNotice(args)
		c.Send(&protocol.GMCommandResult{OK: true, Message: "notice broadcasted"})

	case "kick":
		if len(argList) < 1 {
			c.Send(&protocol.GMCommandResult{OK: false, Message: "usage: /kick <char_name>"})
			return
		}
		targetName := argList[0]
		targetConn := s.FindConnByCharName(targetName)
		if targetConn == nil {
			c.Send(&protocol.GMCommandResult{OK: false, Message: fmt.Sprintf("player %q not found or offline", targetName)})
			return
		}
		targetConn.Send(&protocol.ServerError{Code: 90, Message: "kicked by GM"})
		go func(conn *inet.Conn) {
			time.Sleep(50 * time.Millisecond)
			conn.Close()
		}(targetConn)
		c.Send(&protocol.GMCommandResult{OK: true, Message: fmt.Sprintf("kicked player %s", targetName)})

	case "ban":
		if len(argList) < 1 {
			c.Send(&protocol.GMCommandResult{OK: false, Message: "usage: /ban <char_name> [reason]"})
			return
		}
		targetName := argList[0]
		reason := "banned by GM"
		if len(argList) > 1 {
			reason = strings.Join(argList[1:], " ")
		}
		ch, err := db.GetCharacterByName(s.ctx, s.pool, targetName)
		if err != nil {
			c.Send(&protocol.GMCommandResult{OK: false, Message: fmt.Sprintf("character %q not found", targetName)})
			return
		}
		if err := db.SetAccountBanned(s.ctx, s.pool, ch.AccountID, true, reason); err != nil {
			c.Send(&protocol.GMCommandResult{OK: false, Message: fmt.Sprintf("failed to ban account: %v", err)})
			return
		}
		if targetConn := s.FindConnByCharName(targetName); targetConn != nil {
			targetConn.Send(&protocol.ServerError{Code: 91, Message: fmt.Sprintf("banned: %s", reason)})
			go func(conn *inet.Conn) {
				time.Sleep(50 * time.Millisecond)
				conn.Close()
			}(targetConn)
		}
		c.Send(&protocol.GMCommandResult{OK: true, Message: fmt.Sprintf("banned account for character %s", targetName)})

	case "unban":
		if len(argList) < 1 {
			c.Send(&protocol.GMCommandResult{OK: false, Message: "usage: /unban <username>"})
			return
		}
		targetUser := argList[0]
		acct, err := db.FindAccountByUsername(s.ctx, s.pool, targetUser)
		if err != nil {
			c.Send(&protocol.GMCommandResult{OK: false, Message: fmt.Sprintf("account %q not found", targetUser)})
			return
		}
		if err := db.SetAccountBanned(s.ctx, s.pool, acct.ID, false, ""); err != nil {
			c.Send(&protocol.GMCommandResult{OK: false, Message: fmt.Sprintf("failed to unban account: %v", err)})
			return
		}
		c.Send(&protocol.GMCommandResult{OK: true, Message: fmt.Sprintf("unbanned account %s", targetUser)})

	case "who":
		players := s.ListOnlinePlayers()
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("Online players (%d):\n", len(players)))
		for _, p := range players {
			sb.WriteString(fmt.Sprintf("- %s (ID:%d, Map:%d)\n", p.Name, p.CharID, p.MapID))
		}
		c.Send(&protocol.GMCommandResult{OK: true, Message: sb.String()})

	default:
		// Zone commands: m, item, gold, level, sethorse, go, warp, kill
		z := s.zones.Get(int(sess.mapID.Load()))
		if z == nil {
			c.Send(&protocol.GMCommandResult{OK: false, Message: "not in a valid zone"})
			return
		}
		z.Submit(world.CmdGMCommand{
			ConnID:  c.ID,
			Command: cmd,
			Args:    args,
		})
	}
}

// AdminKickPlayer disconnects an online player.
func (s *Server) AdminKickPlayer(charName, reason string) (bool, string) {
	conn := s.FindConnByCharName(charName)
	if conn == nil {
		return false, fmt.Sprintf("player %q is not online", charName)
	}
	if reason == "" {
		reason = "kicked by administrator"
	}
	conn.Send(&protocol.ServerError{Code: 90, Message: reason})
	go func(c *inet.Conn) {
		time.Sleep(50 * time.Millisecond)
		c.Close()
	}(conn)
	return true, fmt.Sprintf("kicked player %s", charName)
}

// AdminBanPlayer bans the account associated with the character and kicks the player.
func (s *Server) AdminBanPlayer(charName, reason string) (bool, string) {
	if reason == "" {
		reason = "banned by administrator"
	}
	ch, err := db.GetCharacterByName(s.ctx, s.pool, charName)
	if err != nil {
		return false, fmt.Sprintf("character %q not found", charName)
	}
	if err := db.SetAccountBanned(s.ctx, s.pool, ch.AccountID, true, reason); err != nil {
		return false, fmt.Sprintf("failed to ban account: %v", err)
	}
	if conn := s.FindConnByCharName(charName); conn != nil {
		conn.Send(&protocol.ServerError{Code: 91, Message: fmt.Sprintf("banned: %s", reason)})
		go func(c *inet.Conn) {
			time.Sleep(50 * time.Millisecond)
			c.Close()
		}(conn)
	}
	return true, fmt.Sprintf("banned account for %s", charName)
}

// AdminUnbanUser unbans an account by username.
func (s *Server) AdminUnbanUser(username string) (bool, string) {
	acct, err := db.FindAccountByUsername(s.ctx, s.pool, username)
	if err != nil {
		return false, fmt.Sprintf("account %q not found", username)
	}
	if err := db.SetAccountBanned(s.ctx, s.pool, acct.ID, false, ""); err != nil {
		return false, fmt.Sprintf("failed to unban account: %v", err)
	}
	return true, fmt.Sprintf("unbanned account %s", username)
}

// AdminGiveItem queues giving an item to an online player in their current zone.
func (s *Server) AdminGiveItem(charName string, vnum, count int) (bool, string) {
	conn := s.FindConnByCharName(charName)
	if conn == nil {
		return false, fmt.Sprintf("player %q is not online", charName)
	}
	reply := make(chan world.GMCommandResponse, 1)
	s.forwardToPlayerZone(charName, world.CmdGMCommand{
		TargetName: charName,
		Command:    "item",
		Args:       fmt.Sprintf("%d %d", vnum, count),
		Reply:      reply,
	})
	select {
	case res := <-reply:
		return res.OK, res.Message
	case <-time.After(2 * time.Second):
		return false, "timeout waiting for zone response"
	}
}

// AdminGiveGold queues giving gold to an online player in their current zone.
func (s *Server) AdminGiveGold(charName string, amount int64) (bool, string) {
	conn := s.FindConnByCharName(charName)
	if conn == nil {
		return false, fmt.Sprintf("player %q is not online", charName)
	}
	reply := make(chan world.GMCommandResponse, 1)
	s.forwardToPlayerZone(charName, world.CmdGMCommand{
		TargetName: charName,
		Command:    "gold",
		Args:       fmt.Sprintf("%d", amount),
		Reply:      reply,
	})
	select {
	case res := <-reply:
		return res.OK, res.Message
	case <-time.After(2 * time.Second):
		return false, "timeout waiting for zone response"
	}
}

func (s *Server) forwardToPlayerZone(charName string, cmd world.Cmd) {
	if s.social == nil {
		return
	}
	s.social.mu.RLock()
	defer s.social.mu.RUnlock()
	for _, p := range s.social.playersByCharID {
		if strings.EqualFold(p.CharName, charName) && p.Session != nil {
			z := s.zones.Get(int(p.Session.mapID.Load()))
			if z != nil {
				z.Submit(cmd)
			}
			return
		}
	}
}
