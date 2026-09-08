package game

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"mmo/server/internal/auth"
	"mmo/server/internal/db"
	inet "mmo/server/internal/net"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

type OnlinePlayer struct {
	CharID   int64
	CharName string
	Conn     *inet.Conn
	Session  *session
	Empire   int
	Level    int
	IsGM     bool
	Friends  map[string]bool
	Blocks   map[string]bool
}

type Party struct {
	ID       uint64
	LeaderID int64
	Members  []int64 // CharIDs
}

type PendingPartyInvite struct {
	InviterID   int64
	InviterName string
	ExpiresAt   time.Time
}

type TradeSession struct {
	ID         uint64
	P1CharID   int64
	P1EntityID uint32
	P1Name     string
	P1Conn     *inet.Conn
	P1Gold     uint64
	P1Offers   map[uint8]protocol.TradeSlotInfo
	P1Locked   bool
	P1Accepted bool

	P2CharID   int64
	P2EntityID uint32
	P2Name     string
	P2Conn     *inet.Conn
	P2Gold     uint64
	P2Offers   map[uint8]protocol.TradeSlotInfo
	P2Locked   bool
	P2Accepted bool

	Executing bool
}

type SocialCoordinator struct {
	server *Server
	mu     sync.RWMutex

	// Active players keyed by CharID and lowercase Name
	playersByCharID map[int64]*OnlinePlayer
	playersByName   map[string]*OnlinePlayer

	// Rate limiting: CharID -> map[ChatType]lastTime
	lastChatTime map[int64]map[uint8]time.Time

	// Parties
	nextPartyID  uint64
	parties      map[uint64]*Party
	playerParty  map[int64]uint64
	partyInvites map[int64]*PendingPartyInvite // TargetCharID -> Invite

	// Trades
	nextTradeID   uint64
	activeTrades  map[int64]*TradeSession // CharID -> Session
	pendingTrades map[int64]int64         // TargetCharID -> RequesterCharID
}

func NewSocialCoordinator(s *Server) *SocialCoordinator {
	return &SocialCoordinator{
		server:          s,
		playersByCharID: make(map[int64]*OnlinePlayer),
		playersByName:   make(map[string]*OnlinePlayer),
		lastChatTime:    make(map[int64]map[uint8]time.Time),
		parties:         make(map[uint64]*Party),
		playerParty:     make(map[int64]uint64),
		partyInvites:    make(map[int64]*PendingPartyInvite),
		activeTrades:    make(map[int64]*TradeSession),
		pendingTrades:   make(map[int64]int64),
	}
}

func (sc *SocialCoordinator) OnPlayerEnter(ch db.Character, c *inet.Conn, sess *session) {
	// Read before taking the lock. Login is not a hot path, but sc.mu is the
	// coordinator-wide mutex and a query held under it blocks every chat
	// broadcast, party update and trade in flight.
	friendsList, _ := db.GetFriends(sc.server.ctx, sc.server.pool, ch.ID)
	blocksList, _ := db.GetBlocks(sc.server.ctx, sc.server.pool, ch.ID)

	sc.mu.Lock()
	defer sc.mu.Unlock()

	friendsMap := make(map[string]bool, len(friendsList))
	for _, f := range friendsList {
		friendsMap[f] = true
		friendsMap[strings.ToLower(f)] = true
	}
	blocksMap := make(map[string]bool, len(blocksList))
	for _, b := range blocksList {
		blocksMap[b] = true
		blocksMap[strings.ToLower(b)] = true
	}

	p := &OnlinePlayer{
		CharID:   ch.ID,
		CharName: ch.Name,
		Conn:     c,
		Session:  sess,
		Empire:   ch.Empire,
		Level:    ch.Level,
		IsGM:     sess.isGM || ch.IsGM,
		Friends:  friendsMap,
		Blocks:   blocksMap,
	}
	sc.playersByCharID[ch.ID] = p
	sc.playersByName[strings.ToLower(ch.Name)] = p

	// This function holds sc.mu under a defer for its whole body, so the sends
	// -- which take the lock themselves -- go on their own goroutine. They read
	// the coordinator by char id rather than closing over p, so a player who
	// disconnects in between resolves to nil instead of to a stale entry.
	if len(friendsList) > 0 {
		go sc.sendFriendList(ch.ID)
	}
	if len(blocksList) > 0 {
		go sc.sendBlockList(ch.ID)
	}

	// Check if already in party
	if partyID, ok := sc.playerParty[ch.ID]; ok {
		if party, exists := sc.parties[partyID]; exists {
			go sc.broadcastPartyUpdate(party)
			sc.syncPartyToZoneLocked(ch.ID, party.ID, party.LeaderID)
		}
	}

	// Send initial guild info if player is in a guild
	go func(charID int64, conn *inet.Conn) {
		g, err := db.LoadCharacterGuild(sc.server.ctx, sc.server.pool, charID)
		if err == nil && g != nil && conn != nil {
			var members []protocol.GuildMemberInfo
			sc.mu.RLock()
			for _, m := range g.Members {
				_, isOnline := sc.playersByCharID[m.CharID]
				members = append(members, protocol.GuildMemberInfo{
					CharID:   uint64(m.CharID),
					Name:     m.Name,
					Level:    m.Level,
					IsOnline: isOnline,
					Rank:     m.Rank,
				})
			}
			sc.mu.RUnlock()
			conn.Send(&protocol.GuildInfo{
				GuildID:  uint64(g.ID),
				Name:     g.Name,
				Level:    g.Level,
				MasterID: uint64(g.MasterID),
				Members:  members,
			})
		}
	}(ch.ID, c)
}

func (sc *SocialCoordinator) OnPlayerLeave(charID int64) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	p, ok := sc.playersByCharID[charID]
	if !ok {
		return
	}
	delete(sc.playersByCharID, charID)
	delete(sc.playersByName, strings.ToLower(p.CharName))
	delete(sc.lastChatTime, charID)
	delete(sc.pendingTrades, charID)
	delete(sc.partyInvites, charID)

	// Cancel active trade
	if trade, ok := sc.activeTrades[charID]; ok {
		delete(sc.activeTrades, trade.P1CharID)
		delete(sc.activeTrades, trade.P2CharID)
		otherConn := trade.P2Conn
		if charID == trade.P2CharID {
			otherConn = trade.P1Conn
		}
		if otherConn != nil {
			otherConn.Send(&protocol.TradeResult{
				Code:    protocol.TradeResultCodeCancelled,
				Message: "Trade cancelled: partner disconnected",
			})
		}
	}

	// Notify party of departure or offline status
	if partyID, ok := sc.playerParty[charID]; ok {
		if party, exists := sc.parties[partyID]; exists {
			go sc.broadcastPartyUpdate(party)
		}
	}
}

// ---------------------------------------------------------------- Chat

func (sc *SocialCoordinator) HandleChatMessage(c *inet.Conn, sess *session, pkt *protocol.ChatMessage) {
	msg := strings.TrimSpace(pkt.Message)
	if msg == "" || len(msg) > 128 {
		return
	}

	// Slash commands route to GM handler
	if strings.HasPrefix(msg, "/") {
		parts := strings.SplitN(msg[1:], " ", 2)
		cmd := parts[0]
		args := ""
		if len(parts) > 1 {
			args = parts[1]
		}
		sc.server.handleGMCommand(c, sess, cmd, args)
		return
	}

	charID := sess.charID
	now := time.Now()

	sc.mu.Lock()
	p, ok := sc.playersByCharID[charID]
	if !ok {
		sc.mu.Unlock()
		return
	}
	charName := p.CharName

	if sc.lastChatTime[charID] == nil {
		sc.lastChatTime[charID] = make(map[uint8]time.Time)
	}
	lastTime := sc.lastChatTime[charID][pkt.Type]

	var cooldown time.Duration
	switch pkt.Type {
	case protocol.ChatTypeCall:
		cooldown = 5 * time.Second
	case protocol.ChatTypeNormal, protocol.ChatTypeWhisper, protocol.ChatTypeGroup, protocol.ChatTypeGuild, protocol.ChatTypeEmpire:
		cooldown = 200 * time.Millisecond
	default:
		cooldown = 200 * time.Millisecond
	}

	if now.Sub(lastTime) < cooldown {
		sc.mu.Unlock()
		c.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeNotice,
			SenderID:   0,
			SenderName: "System",
			Message:    "You are typing too fast. Please wait.",
		})
		return
	}
	sc.lastChatTime[charID][pkt.Type] = now
	sc.mu.Unlock()

	switch pkt.Type {
	case protocol.ChatTypeNormal:
		// Forward to sender's zone actor for radial broadcast & 3D speech bubble
		sc.server.forward(c, sess, world.CmdChat{
			ConnID:  c.ID,
			Message: msg,
		})

	case protocol.ChatTypeCall:
		if p.Level < 15 && !p.IsGM {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    "You must be level 15 to use Call chat.",
			})
			return
		}

		channel := sess.channel.Load()
		sc.mu.RLock()
		for _, other := range sc.playersByCharID {
			if other.Session != nil && other.Session.channel.Load() == channel && other.Conn != nil {
				if other.Blocks != nil && (other.Blocks[charName] || other.Blocks[strings.ToLower(charName)]) {
					continue
				}
				outMsg := msg
				if other.CharID != p.CharID && world.ShouldScramble(p.Empire, other.Empire, p.IsGM, other.IsGM) {
					outMsg = world.ScrambleMessage(msg, p.Empire)
				}
				other.Conn.Send(&protocol.ChatBroadcast{
					Type:       protocol.ChatTypeCall,
					SenderID:   0,
					SenderName: charName,
					Message:    outMsg,
				})
			}
		}
		sc.mu.RUnlock()

	case protocol.ChatTypeWhisper:
		targetName := strings.TrimSpace(pkt.TargetName)
		if targetName == "" {
			return
		}
		sc.mu.RLock()
		target, online := sc.playersByName[strings.ToLower(targetName)]
		sc.mu.RUnlock()

		if !online || target.Conn == nil {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    fmt.Sprintf("Player '%s' is not online.", targetName),
			})
			return
		}

		if target.Blocks != nil && (target.Blocks[charName] || target.Blocks[strings.ToLower(charName)]) {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    fmt.Sprintf("Player '%s' is blocking messages from you.", target.CharName),
			})
			return
		}

		// Send to recipient (scrambled if cross-empire)
		outMsg := msg
		if world.ShouldScramble(p.Empire, target.Empire, p.IsGM, target.IsGM) {
			outMsg = world.ScrambleMessage(msg, p.Empire)
		}
		target.Conn.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeWhisper,
			SenderID:   0,
			SenderName: charName,
			Message:    outMsg,
		})
		// Echo to sender with arrow prefix
		c.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeWhisper,
			SenderID:   0,
			SenderName: "-> " + target.CharName,
			Message:    msg,
		})

	case protocol.ChatTypeEmpire:
		if p.Empire <= 0 {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    "You do not belong to an empire.",
			})
			return
		}

		channel := sess.channel.Load()
		empirePkt := &protocol.ChatBroadcast{
			Type:       protocol.ChatTypeEmpire,
			SenderID:   0,
			SenderName: charName,
			Message:    msg,
		}
		sc.mu.RLock()
		for _, other := range sc.playersByCharID {
			if other.Session != nil && other.Session.channel.Load() == channel && other.Conn != nil {
				if other.Blocks != nil && (other.Blocks[charName] || other.Blocks[strings.ToLower(charName)]) {
					continue
				}
				if other.Empire == p.Empire || other.IsGM {
					other.Conn.Send(empirePkt)
				}
			}
		}
		sc.mu.RUnlock()

	case protocol.ChatTypeGroup:
		sc.mu.RLock()
		partyID, inParty := sc.playerParty[charID]
		party := sc.parties[partyID]
		var targets []*inet.Conn
		if inParty && party != nil {
			for _, mID := range party.Members {
				if m, ok := sc.playersByCharID[mID]; ok && m.Conn != nil {
					if m.Blocks != nil && (m.Blocks[charName] || m.Blocks[strings.ToLower(charName)]) {
						continue
					}
					targets = append(targets, m.Conn)
				}
			}
		}
		sc.mu.RUnlock()

		if len(targets) == 0 {
			return
		}
		partyPkt := &protocol.ChatBroadcast{
			Type:       protocol.ChatTypeGroup,
			SenderID:   0,
			SenderName: charName,
			Message:    msg,
		}
		for _, conn := range targets {
			conn.Send(partyPkt)
		}

	case protocol.ChatTypeGuild:
		go func() {
			g, err := db.LoadCharacterGuild(sc.server.ctx, sc.server.pool, charID)
			if err != nil || g == nil {
				return
			}
			sc.mu.RLock()
			var targets []*inet.Conn
			for _, m := range g.Members {
				if onlineM, ok := sc.playersByCharID[m.CharID]; ok && onlineM.Conn != nil {
					if onlineM.Blocks != nil && (onlineM.Blocks[charName] || onlineM.Blocks[strings.ToLower(charName)]) {
						continue
					}
					targets = append(targets, onlineM.Conn)
				}
			}
			sc.mu.RUnlock()

			guildPkt := &protocol.ChatBroadcast{
				Type:       protocol.ChatTypeGuild,
				SenderID:   0,
				SenderName: charName,
				Message:    msg,
			}
			for _, conn := range targets {
				conn.Send(guildPkt)
			}
		}()
	}
}

// ---------------------------------------------------------------- Party

func (sc *SocialCoordinator) HandlePartyInvite(c *inet.Conn, sess *session, pkt *protocol.PartyInvite) {
	targetName := strings.TrimSpace(pkt.TargetName)
	if targetName == "" {
		return
	}

	sc.mu.Lock()
	defer sc.mu.Unlock()

	caller, ok := sc.playersByCharID[sess.charID]
	if !ok {
		return
	}

	target, online := sc.playersByName[strings.ToLower(targetName)]
	if !online || target.Conn == nil {
		c.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeNotice,
			SenderID:   0,
			SenderName: "System",
			Message:    fmt.Sprintf("Player '%s' is not online.", targetName),
		})
		return
	}

	if target.CharID == caller.CharID {
		c.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeNotice,
			SenderID:   0,
			SenderName: "System",
			Message:    "You cannot invite yourself to a party.",
		})
		return
	}

	callerLevel := caller.Level
	targetLevel := target.Level
	if sc.server != nil && sc.server.pool != nil {
		var cLvl, tLvl int
		if err := sc.server.pool.QueryRow(sc.server.ctx, `SELECT level FROM characters WHERE id = $1`, caller.CharID).Scan(&cLvl); err == nil && cLvl > 0 {
			callerLevel = cLvl
			caller.Level = cLvl
		}
		if err := sc.server.pool.QueryRow(sc.server.ctx, `SELECT level FROM characters WHERE id = $1`, target.CharID).Scan(&tLvl); err == nil && tLvl > 0 {
			targetLevel = tLvl
			target.Level = tLvl
		}
	}
	levelDiff := callerLevel - targetLevel
	if levelDiff < 0 {
		levelDiff = -levelDiff
	}
	if levelDiff > 30 {
		c.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeNotice,
			SenderID:   0,
			SenderName: "System",
			Message:    "Level difference is too high (max 30 levels).",
		})
		return
	}

	// Check if target is already in a party
	if _, inParty := sc.playerParty[target.CharID]; inParty {
		c.Send(&protocol.ChatBroadcast{
			Type:       protocol.ChatTypeNotice,
			SenderID:   0,
			SenderName: "System",
			Message:    fmt.Sprintf("%s is already in a party.", target.CharName),
		})
		return
	}

	// Check caller's party status
	if partyID, inParty := sc.playerParty[caller.CharID]; inParty {
		party := sc.parties[partyID]
		if party == nil || party.LeaderID != caller.CharID {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    "Only the party leader can invite new members.",
			})
			return
		}
		if len(party.Members) >= 8 {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    "Your party is already full (max 8 members).",
			})
			return
		}
	}

	sc.partyInvites[target.CharID] = &PendingPartyInvite{
		InviterID:   caller.CharID,
		InviterName: caller.CharName,
		ExpiresAt:   time.Now().Add(30 * time.Second),
	}

	target.Conn.Send(&protocol.PartyInviteReq{
		InviterID:   uint64(caller.CharID),
		InviterName: caller.CharName,
	})
}

func (sc *SocialCoordinator) HandlePartyInviteResponse(c *inet.Conn, sess *session, pkt *protocol.PartyInviteResponse) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	caller, ok := sc.playersByCharID[sess.charID]
	if !ok {
		return
	}

	inv, hasInvite := sc.partyInvites[caller.CharID]
	if !hasInvite || inv.InviterID != int64(pkt.InviterID) || time.Now().After(inv.ExpiresAt) {
		delete(sc.partyInvites, caller.CharID)
		return
	}
	delete(sc.partyInvites, caller.CharID)

	inviter, inviterOnline := sc.playersByCharID[inv.InviterID]
	if !pkt.Accept {
		if inviterOnline && inviter.Conn != nil {
			inviter.Conn.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    fmt.Sprintf("%s declined your party invitation.", caller.CharName),
			})
		}
		return
	}

	// Accept invite: join or create party
	partyID, inParty := sc.playerParty[inv.InviterID]
	var party *Party
	if inParty {
		party = sc.parties[partyID]
		if party != nil {
			if len(party.Members) >= 8 {
				c.Send(&protocol.ChatBroadcast{
					Type:       protocol.ChatTypeNotice,
					SenderID:   0,
					SenderName: "System",
					Message:    "The party is already full.",
				})
				return
			}
			party.Members = append(party.Members, caller.CharID)
			sc.playerParty[caller.CharID] = party.ID
		}
	} else {
		sc.nextPartyID++
		party = &Party{
			ID:       sc.nextPartyID,
			LeaderID: inv.InviterID,
			Members:  []int64{inv.InviterID, caller.CharID},
		}
		sc.parties[party.ID] = party
		sc.playerParty[inv.InviterID] = party.ID
		sc.playerParty[caller.CharID] = party.ID
	}

	if party != nil {
		for _, mID := range party.Members {
			sc.syncPartyToZoneLocked(mID, party.ID, party.LeaderID)
		}
		go sc.broadcastPartyUpdate(party)
	}
}

func (sc *SocialCoordinator) HandlePartyLeave(c *inet.Conn, sess *session) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	charID := sess.charID
	partyID, inParty := sc.playerParty[charID]
	if !inParty {
		return
	}
	party := sc.parties[partyID]
	if party == nil {
		return
	}

	delete(sc.playerParty, charID)
	sc.syncPartyToZoneLocked(charID, 0, 0)
	c.Send(&protocol.PartyUpdate{LeaderID: 0, Members: nil})

	var remaining []int64
	for _, mID := range party.Members {
		if mID != charID {
			remaining = append(remaining, mID)
		}
	}
	party.Members = remaining

	if len(remaining) <= 1 {
		// Disband party if 1 or 0 members left
		for _, mID := range remaining {
			delete(sc.playerParty, mID)
			sc.syncPartyToZoneLocked(mID, 0, 0)
			if p, ok := sc.playersByCharID[mID]; ok && p.Conn != nil {
				p.Conn.Send(&protocol.PartyUpdate{LeaderID: 0, Members: nil})
			}
		}
		delete(sc.parties, partyID)
		return
	}

	// If leader left, promote first remaining member
	if party.LeaderID == charID {
		party.LeaderID = remaining[0]
		for _, mID := range remaining {
			sc.syncPartyToZoneLocked(mID, party.ID, party.LeaderID)
		}
	}

	go sc.broadcastPartyUpdate(party)
}

func (sc *SocialCoordinator) HandlePartyKick(c *inet.Conn, sess *session, pkt *protocol.PartyKick) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	partyID, inParty := sc.playerParty[sess.charID]
	if !inParty {
		return
	}
	party := sc.parties[partyID]
	if party == nil || party.LeaderID != sess.charID {
		return
	}

	targetID := int64(pkt.TargetID)
	if targetID == sess.charID {
		return
	}

	delete(sc.playerParty, targetID)
	sc.syncPartyToZoneLocked(targetID, 0, 0)
	if target, ok := sc.playersByCharID[targetID]; ok && target.Conn != nil {
		target.Conn.Send(&protocol.PartyUpdate{LeaderID: 0, Members: nil})
	}

	var remaining []int64
	for _, mID := range party.Members {
		if mID != targetID {
			remaining = append(remaining, mID)
		}
	}
	party.Members = remaining

	if len(remaining) <= 1 {
		for _, mID := range remaining {
			delete(sc.playerParty, mID)
			sc.syncPartyToZoneLocked(mID, 0, 0)
			if p, ok := sc.playersByCharID[mID]; ok && p.Conn != nil {
				p.Conn.Send(&protocol.PartyUpdate{LeaderID: 0, Members: nil})
			}
		}
		delete(sc.parties, partyID)
		return
	}

	go sc.broadcastPartyUpdate(party)
}

func (sc *SocialCoordinator) syncPartyToZoneLocked(charID int64, partyID uint64, leaderID int64) {
	p, ok := sc.playersByCharID[charID]
	if !ok || p.Session == nil || p.Conn == nil {
		return
	}
	sc.server.forward(p.Conn, p.Session, world.CmdPartySync{
		ConnID:   p.Conn.ID,
		PartyID:  partyID,
		LeaderID: leaderID,
	})
}

func (sc *SocialCoordinator) broadcastPartyUpdate(party *Party) {
	sc.mu.RLock()
	var members []protocol.PartyMemberInfo
	var targetConns []*inet.Conn

	for _, mID := range party.Members {
		p, online := sc.playersByCharID[mID]
		var name string
		var mapID uint16
		if online && p.Session != nil {
			name = p.CharName
			mapID = uint16(p.Session.mapID.Load())
			if p.Conn != nil {
				targetConns = append(targetConns, p.Conn)
			}
		} else {
			name = "Offline"
		}
		members = append(members, protocol.PartyMemberInfo{
			CharID:   uint64(mID),
			Name:     name,
			Level:    1,
			HP:       100,
			MaxHP:    100,
			MapID:    mapID,
			IsLeader: mID == party.LeaderID,
		})
	}
	sc.mu.RUnlock()

	pkt := &protocol.PartyUpdate{
		LeaderID: uint64(party.LeaderID),
		Members:  members,
	}
	for _, c := range targetConns {
		c.Send(pkt)
	}
}

// ---------------------------------------------------------------- Trade

func (sc *SocialCoordinator) HandleTradeRequest(c *inet.Conn, sess *session, pkt *protocol.TradeRequest) {
	// Delegate distance & target check to zone actor
	sc.server.forward(c, sess, world.CmdTradeCheckDistance{
		ConnID:         c.ID,
		TargetEntityID: pkt.TargetID,
		Callback: func(p1CharID int64, p1EntityID uint32, p1Name string, p1Conn *inet.Conn,
			p2CharID int64, p2EntityID uint32, p2Name string, p2Conn *inet.Conn, ok bool, reason string) {
			if !ok {
				c.Send(&protocol.TradeResult{Code: protocol.TradeResultCodeTradeError, Message: reason})
				return
			}
			sc.mu.Lock()
			// Check neither is already trading
			if _, busy := sc.activeTrades[p1CharID]; busy {
				sc.mu.Unlock()
				c.Send(&protocol.TradeResult{Code: protocol.TradeResultCodeTradeError, Message: "You are already trading."})
				return
			}
			if _, busy := sc.activeTrades[p2CharID]; busy {
				sc.mu.Unlock()
				c.Send(&protocol.TradeResult{Code: protocol.TradeResultCodeTradeError, Message: "Target is already trading."})
				return
			}
			sc.pendingTrades[p2CharID] = p1CharID
			sc.mu.Unlock()

			p2Conn.Send(&protocol.TradeRequestNotice{
				RequesterID:   p1EntityID,
				RequesterName: p1Name,
			})
		},
	})
}

func (sc *SocialCoordinator) HandleTradeResponse(c *inet.Conn, sess *session, pkt *protocol.TradeResponse) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	p2CharID := sess.charID
	p1CharID, hasReq := sc.pendingTrades[p2CharID]
	if !hasReq {
		return
	}
	delete(sc.pendingTrades, p2CharID)

	p1, p1Online := sc.playersByCharID[p1CharID]
	p2, p2Online := sc.playersByCharID[p2CharID]
	if !p1Online || !p2Online || p1.Conn == nil || p2.Conn == nil {
		return
	}

	if !pkt.Accept {
		p1.Conn.Send(&protocol.TradeResult{
			Code:    protocol.TradeResultCodeCancelled,
			Message: fmt.Sprintf("%s declined trade.", p2.CharName),
		})
		return
	}

	sc.nextTradeID++
	trade := &TradeSession{
		ID:         sc.nextTradeID,
		P1CharID:   p1.CharID,
		P1EntityID: pkt.RequesterID,
		P1Name:     p1.CharName,
		P1Conn:     p1.Conn,
		P1Offers:   make(map[uint8]protocol.TradeSlotInfo),

		P2CharID:   p2.CharID,
		P2EntityID: 0,
		P2Name:     p2.CharName,
		P2Conn:     p2.Conn,
		P2Offers:   make(map[uint8]protocol.TradeSlotInfo),
	}
	sc.activeTrades[p1.CharID] = trade
	sc.activeTrades[p2.CharID] = trade

	p1.Conn.Send(&protocol.TradeStart{PartnerID: 0, PartnerName: p2.CharName})
	p2.Conn.Send(&protocol.TradeStart{PartnerID: pkt.RequesterID, PartnerName: p1.CharName})
}

func (sc *SocialCoordinator) HandleTradeOfferItem(c *inet.Conn, sess *session, pkt *protocol.TradeOfferItem) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	trade, ok := sc.activeTrades[sess.charID]
	if !ok || trade.Executing {
		return
	}

	var isP1 bool
	if sess.charID == trade.P1CharID {
		isP1 = true
		if trade.P1Locked {
			return
		}
		if pkt.Count == 0 {
			delete(trade.P1Offers, pkt.TradeSlot)
		} else {
			trade.P1Offers[pkt.TradeSlot] = protocol.TradeSlotInfo{
				Slot:        pkt.TradeSlot,
				Vnum:        0, // populated by DB check or slot info
				Count:       pkt.Count,
				Name:        fmt.Sprintf("Slot %d", pkt.InvSlot),
				RefineLevel: 0,
			}
		}
	} else if sess.charID == trade.P2CharID {
		isP1 = false
		if trade.P2Locked {
			return
		}
		if pkt.Count == 0 {
			delete(trade.P2Offers, pkt.TradeSlot)
		} else {
			trade.P2Offers[pkt.TradeSlot] = protocol.TradeSlotInfo{
				Slot:        pkt.TradeSlot,
				Vnum:        0,
				Count:       pkt.Count,
				Name:        fmt.Sprintf("Slot %d", pkt.InvSlot),
				RefineLevel: 0,
			}
		}
	} else {
		return
	}

	// Reset locks on trade offer change
	trade.P1Locked = false
	trade.P2Locked = false
	trade.P1Accepted = false
	trade.P2Accepted = false

	// Broadcast updates
	if isP1 {
		trade.P1Conn.Send(&protocol.TradeUpdate{IsPartner: false, Gold: trade.P1Gold, Items: mapToSlice(trade.P1Offers)})
		trade.P2Conn.Send(&protocol.TradeUpdate{IsPartner: true, Gold: trade.P1Gold, Items: mapToSlice(trade.P1Offers)})
	} else {
		trade.P2Conn.Send(&protocol.TradeUpdate{IsPartner: false, Gold: trade.P2Gold, Items: mapToSlice(trade.P2Offers)})
		trade.P1Conn.Send(&protocol.TradeUpdate{IsPartner: true, Gold: trade.P2Gold, Items: mapToSlice(trade.P2Offers)})
	}
}

func (sc *SocialCoordinator) HandleTradeSetGold(c *inet.Conn, sess *session, pkt *protocol.TradeSetGold) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	trade, ok := sc.activeTrades[sess.charID]
	if !ok || trade.Executing {
		return
	}

	var isP1 bool
	if sess.charID == trade.P1CharID {
		isP1 = true
		if trade.P1Locked {
			return
		}
		trade.P1Gold = pkt.Gold
	} else if sess.charID == trade.P2CharID {
		isP1 = false
		if trade.P2Locked {
			return
		}
		trade.P2Gold = pkt.Gold
	} else {
		return
	}

	// Reset locks
	trade.P1Locked = false
	trade.P2Locked = false
	trade.P1Accepted = false
	trade.P2Accepted = false

	if isP1 {
		trade.P1Conn.Send(&protocol.TradeUpdate{IsPartner: false, Gold: trade.P1Gold, Items: mapToSlice(trade.P1Offers)})
		trade.P2Conn.Send(&protocol.TradeUpdate{IsPartner: true, Gold: trade.P1Gold, Items: mapToSlice(trade.P1Offers)})
	} else {
		trade.P2Conn.Send(&protocol.TradeUpdate{IsPartner: false, Gold: trade.P2Gold, Items: mapToSlice(trade.P2Offers)})
		trade.P1Conn.Send(&protocol.TradeUpdate{IsPartner: true, Gold: trade.P2Gold, Items: mapToSlice(trade.P2Offers)})
	}
}

func (sc *SocialCoordinator) HandleTradeLock(c *inet.Conn, sess *session) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	trade, ok := sc.activeTrades[sess.charID]
	if !ok || trade.Executing {
		return
	}

	if sess.charID == trade.P1CharID {
		trade.P1Locked = true
		trade.P1Conn.Send(&protocol.TradeLockNotice{IsPartner: false})
		trade.P2Conn.Send(&protocol.TradeLockNotice{IsPartner: true})
	} else if sess.charID == trade.P2CharID {
		trade.P2Locked = true
		trade.P2Conn.Send(&protocol.TradeLockNotice{IsPartner: false})
		trade.P1Conn.Send(&protocol.TradeLockNotice{IsPartner: true})
	}
}

func (sc *SocialCoordinator) HandleTradeAccept(c *inet.Conn, sess *session) {
	sc.mu.Lock()
	trade, ok := sc.activeTrades[sess.charID]
	if !ok || trade.Executing {
		sc.mu.Unlock()
		return
	}

	// Both must be locked before accept
	if !trade.P1Locked || !trade.P2Locked {
		sc.mu.Unlock()
		return
	}

	if sess.charID == trade.P1CharID {
		trade.P1Accepted = true
		trade.P1Conn.Send(&protocol.TradeAcceptNotice{IsPartner: false})
		trade.P2Conn.Send(&protocol.TradeAcceptNotice{IsPartner: true})
	} else if sess.charID == trade.P2CharID {
		trade.P2Accepted = true
		trade.P2Conn.Send(&protocol.TradeAcceptNotice{IsPartner: false})
		trade.P1Conn.Send(&protocol.TradeAcceptNotice{IsPartner: true})
	}

	if trade.P1Accepted && trade.P2Accepted {
		trade.Executing = true
		delete(sc.activeTrades, trade.P1CharID)
		delete(sc.activeTrades, trade.P2CharID)
		sc.mu.Unlock()

		go sc.executeTradeAsync(trade)
		return
	}
	sc.mu.Unlock()
}

func (sc *SocialCoordinator) executeTradeAsync(trade *TradeSession) {
	ctx, cancel := context.WithTimeout(sc.server.ctx, 10*time.Second)
	defer cancel()

	var p1Offers []db.TradeItemOffer
	for _, it := range trade.P1Offers {
		var invSlot uint16
		_, _ = fmt.Sscanf(it.Name, "Slot %d", &invSlot)
		p1Offers = append(p1Offers, db.TradeItemOffer{
			TradeSlot: it.Slot,
			InvSlot:   invSlot,
			Count:     it.Count,
		})
	}

	var p2Offers []db.TradeItemOffer
	for _, it := range trade.P2Offers {
		var invSlot uint16
		_, _ = fmt.Sscanf(it.Name, "Slot %d", &invSlot)
		p2Offers = append(p2Offers, db.TradeItemOffer{
			TradeSlot: it.Slot,
			InvSlot:   invSlot,
			Count:     it.Count,
		})
	}

	part1 := db.TradeParticipant{
		CharID: trade.P1CharID,
		Gold:   trade.P1Gold,
		Offers: p1Offers,
	}
	part2 := db.TradeParticipant{
		CharID: trade.P2CharID,
		Gold:   trade.P2Gold,
		Offers: p2Offers,
	}

	res, err := db.ExecuteTrade(ctx, sc.server.pool, part1, part2)
	if err != nil {
		slog.Warn("trade failed", "p1", trade.P1CharID, "p2", trade.P2CharID, "err", err)
		code := protocol.TradeResultCodeTradeError
		if err == db.ErrInventoryFull {
			code = protocol.TradeResultCodeInventoryFull
		} else if err == db.ErrInsufficient {
			code = protocol.TradeResultCodeInsufficientGold
		}
		failPkt := &protocol.TradeResult{Code: code, Message: err.Error()}
		trade.P1Conn.Send(failPkt)
		trade.P2Conn.Send(failPkt)
		return
	}

	// Trade succeeded! Apply to zones & announce
	succPkt := &protocol.TradeResult{
		Code:    protocol.TradeResultCodeSuccess,
		Message: "Trade completed successfully.",
	}
	trade.P1Conn.Send(succPkt)
	trade.P2Conn.Send(succPkt)

	sc.mu.RLock()
	p1, ok1 := sc.playersByCharID[trade.P1CharID]
	p2, ok2 := sc.playersByCharID[trade.P2CharID]
	sc.mu.RUnlock()

	if ok1 && p1.Session != nil && p1.Conn != nil {
		sc.server.forward(p1.Conn, p1.Session, world.CmdTradeApply{
			ConnID: p1.Conn.ID,
			Items:  res.Char1Items,
			Gold:   res.Char1Gold,
		})
	}
	if ok2 && p2.Session != nil && p2.Conn != nil {
		sc.server.forward(p2.Conn, p2.Session, world.CmdTradeApply{
			ConnID: p2.Conn.ID,
			Items:  res.Char2Items,
			Gold:   res.Char2Gold,
		})
	}
}

func (sc *SocialCoordinator) HandleTradeCancel(c *inet.Conn, sess *session) {
	sc.mu.Lock()
	trade, ok := sc.activeTrades[sess.charID]
	if !ok || trade.Executing {
		sc.mu.Unlock()
		return
	}
	delete(sc.activeTrades, trade.P1CharID)
	delete(sc.activeTrades, trade.P2CharID)
	sc.mu.Unlock()

	cancelPkt := &protocol.TradeResult{
		Code:    protocol.TradeResultCodeCancelled,
		Message: "Trade was cancelled.",
	}
	trade.P1Conn.Send(cancelPkt)
	trade.P2Conn.Send(cancelPkt)
}

func mapToSlice(m map[uint8]protocol.TradeSlotInfo) []protocol.TradeSlotInfo {
	out := make([]protocol.TradeSlotInfo, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// ---------------------------------------------------------------- Guild

func (sc *SocialCoordinator) HandleGuildCreate(c *inet.Conn, sess *session, pkt *protocol.GuildCreate) {
	sc.server.forward(c, sess, world.CmdCheckGuardianProximity{
		ConnID: c.ID,
		Callback: func(ok bool, reason string) {
			if !ok {
				c.Send(&protocol.GuildCreateResult{
					OK:     false,
					Reason: reason,
				})
				return
			}

			go func() {
				ctx, cancel := context.WithTimeout(sc.server.ctx, 5*time.Second)
				defer cancel()

				g, err := db.CreateGuild(ctx, sc.server.pool, sess.charID, pkt.Name, 200000)
				if err != nil {
					c.Send(&protocol.GuildCreateResult{
						OK:     false,
						Reason: err.Error(),
					})
					return
				}

				c.Send(&protocol.GuildCreateResult{
					OK:        true,
					GuildID:   uint64(g.ID),
					GuildName: g.Name,
				})

				var members []protocol.GuildMemberInfo
				sc.mu.RLock()
				for _, m := range g.Members {
					_, isOnline := sc.playersByCharID[m.CharID]
					members = append(members, protocol.GuildMemberInfo{
						CharID:   uint64(m.CharID),
						Name:     m.Name,
						Level:    m.Level,
						IsOnline: isOnline,
						Rank:     m.Rank,
					})
				}
				sc.mu.RUnlock()

				c.Send(&protocol.GuildInfo{
					GuildID:  uint64(g.ID),
					Name:     g.Name,
					Level:    g.Level,
					MasterID: uint64(g.MasterID),
					Members:  members,
				})

				sc.server.forward(c, sess, world.CmdGuildSync{
					ConnID:    c.ID,
					GuildID:   g.ID,
					GuildName: g.Name,
				})
			}()
		},
	})
}

func (sc *SocialCoordinator) HandleGuildInvite(c *inet.Conn, sess *session, pkt *protocol.GuildInvite) {
	targetName := strings.TrimSpace(pkt.TargetName)
	if targetName == "" {
		return
	}

	go func() {
		g, err := db.LoadCharacterGuild(sc.server.ctx, sc.server.pool, sess.charID)
		if err != nil || g == nil {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    "You are not in a guild.",
			})
			return
		}

		if len(g.Members) >= 90 {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    "Your guild is full (max 90 members).",
			})
			return
		}

		sc.mu.RLock()
		caller := sc.playersByCharID[sess.charID]
		target, online := sc.playersByName[strings.ToLower(targetName)]
		sc.mu.RUnlock()

		if !online || target.Conn == nil || caller == nil {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    fmt.Sprintf("Player '%s' is not online.", targetName),
			})
			return
		}

		target.Conn.Send(&protocol.GuildInviteNotice{
			GuildID:     uint64(g.ID),
			GuildName:   g.Name,
			InviterName: caller.CharName,
		})
	}()
}

func (sc *SocialCoordinator) HandleGuildInviteResponse(c *inet.Conn, sess *session, pkt *protocol.GuildInviteResponse) {
	if !pkt.Accept {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(sc.server.ctx, 5*time.Second)
		defer cancel()

		err := db.AddGuildMember(ctx, sc.server.pool, int64(pkt.GuildID), sess.charID, 1)
		if err != nil {
			c.Send(&protocol.ChatBroadcast{
				Type:       protocol.ChatTypeNotice,
				SenderID:   0,
				SenderName: "System",
				Message:    fmt.Sprintf("Could not join guild: %v", err),
			})
			return
		}

		g, err := db.LoadGuild(ctx, sc.server.pool, int64(pkt.GuildID))
		if err != nil || g == nil {
			return
		}

		sc.server.forward(c, sess, world.CmdGuildSync{
			ConnID:    c.ID,
			GuildID:   g.ID,
			GuildName: g.Name,
		})

		// Broadcast GuildInfo to all online members
		var members []protocol.GuildMemberInfo
		var targets []*inet.Conn
		sc.mu.RLock()
		for _, m := range g.Members {
			p, isOnline := sc.playersByCharID[m.CharID]
			members = append(members, protocol.GuildMemberInfo{
				CharID:   uint64(m.CharID),
				Name:     m.Name,
				Level:    m.Level,
				IsOnline: isOnline,
				Rank:     m.Rank,
			})
			if isOnline && p.Conn != nil {
				targets = append(targets, p.Conn)
			}
		}
		sc.mu.RUnlock()

		infoPkt := &protocol.GuildInfo{
			GuildID:  uint64(g.ID),
			Name:     g.Name,
			Level:    g.Level,
			MasterID: uint64(g.MasterID),
			Members:  members,
		}
		for _, conn := range targets {
			conn.Send(infoPkt)
		}
	}()
}

func (sc *SocialCoordinator) HandleGuildLeave(c *inet.Conn, sess *session) {
	go func() {
		ctx, cancel := context.WithTimeout(sc.server.ctx, 5*time.Second)
		defer cancel()

		g, err := db.LoadCharacterGuild(ctx, sc.server.pool, sess.charID)
		if err != nil || g == nil {
			return
		}

		_ = db.RemoveGuildMember(ctx, sc.server.pool, g.ID, sess.charID)
		sc.server.forward(c, sess, world.CmdGuildSync{
			ConnID:    c.ID,
			GuildID:   0,
			GuildName: "",
		})
		c.Send(&protocol.GuildInfo{GuildID: 0, Members: nil})
	}()
}

func (sc *SocialCoordinator) HandleGuildKick(c *inet.Conn, sess *session, pkt *protocol.GuildKick) {
	go func() {
		ctx, cancel := context.WithTimeout(sc.server.ctx, 5*time.Second)
		defer cancel()

		g, err := db.LoadCharacterGuild(ctx, sc.server.pool, sess.charID)
		if err != nil || g == nil || g.MasterID != sess.charID {
			return
		}

		targetID := int64(pkt.TargetID)
		_ = db.RemoveGuildMember(ctx, sc.server.pool, g.ID, targetID)

		sc.mu.RLock()
		target, online := sc.playersByCharID[targetID]
		sc.mu.RUnlock()
		if online && target.Conn != nil && target.Session != nil {
			sc.server.forward(target.Conn, target.Session, world.CmdGuildSync{
				ConnID:    target.Conn.ID,
				GuildID:   0,
				GuildName: "",
			})
			target.Conn.Send(&protocol.GuildInfo{GuildID: 0, Members: nil})
		}
	}()
}

// ---------------------------------------------------------------- Private Shop

func (sc *SocialCoordinator) HandleBuyPrivateShopItem(c *inet.Conn, sess *session, pkt *protocol.BuyPrivateShopItem) {
	go func() {
		ctx, cancel := context.WithTimeout(sc.server.ctx, 5*time.Second)
		defer cancel()

		sellerCharID := int64(pkt.StallID) // stall_id can carry seller charID or entityID
		// In BuyPrivateShopItem, look up seller slot and price
		boughtItem, buyerGold, sellerGold, err := db.BuyPrivateShopItem(ctx, sc.server.pool, sess.charID, sellerCharID, int(pkt.Slot), 100)
		if err != nil {
			c.Send(&protocol.ServerError{Code: 90, Message: err.Error()})
			return
		}

		// Rehydrate buyer and seller live state
		sc.mu.RLock()
		buyer, buyerOnline := sc.playersByCharID[sess.charID]
		seller, sellerOnline := sc.playersByCharID[sellerCharID]
		sc.mu.RUnlock()

		if buyerOnline && buyer.Session != nil && buyer.Conn != nil {
			inv, _ := db.LoadInventory(ctx, sc.server.pool, buyer.CharID)
			sc.server.forward(buyer.Conn, buyer.Session, world.CmdTradeApply{
				ConnID: buyer.Conn.ID,
				Items:  inv,
				Gold:   buyerGold,
			})
		}
		if sellerOnline && seller.Session != nil && seller.Conn != nil {
			inv, _ := db.LoadInventory(ctx, sc.server.pool, seller.CharID)
			sc.server.forward(seller.Conn, seller.Session, world.CmdTradeApply{
				ConnID: seller.Conn.ID,
				Items:  inv,
				Gold:   sellerGold,
			})
		}
		_ = boughtItem
	}()
}

func (sc *SocialCoordinator) BroadcastNotice(message string) {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	pkt := &protocol.ChatBroadcast{
		Type:       protocol.ChatTypeNotice,
		SenderID:   0,
		SenderName: "Notice",
		Message:    message,
	}
	for _, p := range sc.playersByCharID {
		if p.Conn != nil {
			p.Conn.Send(pkt)
		}
	}
}

func (sc *SocialCoordinator) FindConnByCharName(name string) *inet.Conn {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	for _, p := range sc.playersByCharID {
		if strings.EqualFold(p.CharName, name) {
			return p.Conn
		}
	}
	return nil
}

type OnlinePlayerSummary struct {
	CharID int64
	Name   string
	MapID  int
}

func (sc *SocialCoordinator) ListOnlinePlayers() []OnlinePlayerSummary {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	out := make([]OnlinePlayerSummary, 0, len(sc.playersByCharID))
	for _, p := range sc.playersByCharID {
		mapID := 0
		if p.Session != nil {
			mapID = int(p.Session.mapID.Load())
		}
		out = append(out, OnlinePlayerSummary{
			CharID: p.CharID,
			Name:   p.CharName,
			MapID:  mapID,
		})
	}
	return out
}

func (sc *SocialCoordinator) UpdatePlayerLevel(charID int64, level int) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if p, ok := sc.playersByCharID[charID]; ok {
		p.Level = level
	}
}

// ---------------------------------------------------------------- Community & Guild Request

// sendFriendList reads the list from Postgres and pushes it to one player.
//
// **The query runs outside sc.mu, and must keep doing so.** That mutex is the
// coordinator-wide one: Call, Guild and Party chat, trade, party and
// OnPlayerEnter all take it. Holding it across a database round trip lets one
// client stall every other player on the server simply by repeating
// FriendRemove -- the connection rate limiter allows 200 packets a second, and
// each one would park the writer lock for the length of a query.
//
// So the shape here is: query, then take the lock only long enough to resolve
// presence and copy out the connection, then send with the lock released.
func (sc *SocialCoordinator) sendFriendList(charID int64) {
	friends, err := db.GetFriends(sc.server.ctx, sc.server.pool, charID)
	if err != nil {
		slog.Warn("failed to read friends", "char", charID, "err", err)
		return
	}
	sc.mu.RLock()
	var conn *inet.Conn
	entries := make([]protocol.FriendEntry, 0, len(friends))
	if p := sc.playersByCharID[charID]; p != nil {
		conn = p.Conn
		for _, name := range friends {
			_, online := sc.playersByName[strings.ToLower(name)]
			entries = append(entries, protocol.FriendEntry{
				Name:   name,
				Online: online,
			})
		}
	}
	sc.mu.RUnlock()
	if conn != nil {
		conn.Send(&protocol.FriendList{Friends: entries})
	}
}

// sendBlockList is sendFriendList's twin, and the same rule about sc.mu holds.
// A block list carries no presence, so it needs the lock only to find the
// connection.
func (sc *SocialCoordinator) sendBlockList(charID int64) {
	blocks, err := db.GetBlocks(sc.server.ctx, sc.server.pool, charID)
	if err != nil {
		slog.Warn("failed to read blocks", "char", charID, "err", err)
		return
	}
	sc.mu.RLock()
	var conn *inet.Conn
	if p := sc.playersByCharID[charID]; p != nil {
		conn = p.Conn
	}
	sc.mu.RUnlock()
	if conn == nil {
		return
	}
	entries := make([]protocol.BlockEntry, 0, len(blocks))
	for _, name := range blocks {
		entries = append(entries, protocol.BlockEntry{Name: name})
	}
	conn.Send(&protocol.BlockList{Blocks: entries})
}

// communityTarget validates a name a client sent for a friend or block list.
//
// These lists are keyed by name rather than by char_id -- a friend need not be
// online, or exist yet -- so the column takes whatever the client types, up to
// the frame size, a hundred times over. Reusing the character-creation rule
// keeps a list entry the same shape as a real character name, so a string that
// could never belong to anyone is refused at the door instead of sitting in the
// table forever.
//
// A refusal is silent. The client cannot enumerate other players' names to
// begin with, and a distinct error would only confirm which strings are
// well-formed.
func communityTarget(raw string) (string, bool) {
	name := strings.TrimSpace(raw)
	if err := auth.ValidateCharacterName(name); err != nil {
		return "", false
	}
	return name, true
}

func (sc *SocialCoordinator) HandleFriendAdd(c *inet.Conn, sess *session, pkt *protocol.FriendAdd) {
	targetName, ok := communityTarget(pkt.TargetName)
	if !ok {
		return
	}
	sc.mu.Lock()
	p := sc.playersByCharID[sess.charID]
	if p == nil {
		sc.mu.Unlock()
		return
	}
	if strings.EqualFold(targetName, p.CharName) {
		sc.mu.Unlock()
		return
	}
	sc.mu.Unlock()

	if err := db.AddFriend(sc.server.ctx, sc.server.pool, sess.charID, targetName); err != nil {
		slog.Warn("failed to add friend", "char", sess.charID, "friend", targetName, "err", err)
		return
	}

	sc.mu.Lock()
	if p := sc.playersByCharID[sess.charID]; p != nil {
		if p.Friends == nil {
			p.Friends = make(map[string]bool)
		}
		p.Friends[targetName] = true
		p.Friends[strings.ToLower(targetName)] = true
	}
	sc.mu.Unlock()
	// After the unlock: sendFriendList queries Postgres and takes sc.mu itself.
	sc.sendFriendList(sess.charID)
}

func (sc *SocialCoordinator) HandleFriendRemove(c *inet.Conn, sess *session, pkt *protocol.FriendRemove) {
	targetName, ok := communityTarget(pkt.TargetName)
	if !ok {
		return
	}
	if err := db.RemoveFriend(sc.server.ctx, sc.server.pool, sess.charID, targetName); err != nil {
		slog.Warn("failed to remove friend", "char", sess.charID, "friend", targetName, "err", err)
		return
	}

	sc.mu.Lock()
	if p := sc.playersByCharID[sess.charID]; p != nil {
		if p.Friends != nil {
			delete(p.Friends, targetName)
			delete(p.Friends, strings.ToLower(targetName))
		}
	}
	sc.mu.Unlock()
	sc.sendFriendList(sess.charID)
}

func (sc *SocialCoordinator) HandleBlockAdd(c *inet.Conn, sess *session, pkt *protocol.BlockAdd) {
	targetName, ok := communityTarget(pkt.TargetName)
	if !ok {
		return
	}
	sc.mu.Lock()
	p := sc.playersByCharID[sess.charID]
	if p == nil {
		sc.mu.Unlock()
		return
	}
	if strings.EqualFold(targetName, p.CharName) {
		sc.mu.Unlock()
		return
	}
	sc.mu.Unlock()

	if err := db.AddBlock(sc.server.ctx, sc.server.pool, sess.charID, targetName); err != nil {
		slog.Warn("failed to add block", "char", sess.charID, "blocked", targetName, "err", err)
		return
	}

	sc.mu.Lock()
	if p := sc.playersByCharID[sess.charID]; p != nil {
		if p.Blocks == nil {
			p.Blocks = make(map[string]bool)
		}
		p.Blocks[targetName] = true
		p.Blocks[strings.ToLower(targetName)] = true
	}
	sc.mu.Unlock()
	sc.sendBlockList(sess.charID)

	sc.server.forward(c, sess, world.CmdBlockSync{
		ConnID:      c.ID,
		BlockedName: targetName,
		Add:         true,
	})
}

func (sc *SocialCoordinator) HandleBlockRemove(c *inet.Conn, sess *session, pkt *protocol.BlockRemove) {
	targetName, ok := communityTarget(pkt.TargetName)
	if !ok {
		return
	}
	if err := db.RemoveBlock(sc.server.ctx, sc.server.pool, sess.charID, targetName); err != nil {
		slog.Warn("failed to remove block", "char", sess.charID, "blocked", targetName, "err", err)
		return
	}

	sc.mu.Lock()
	if p := sc.playersByCharID[sess.charID]; p != nil {
		if p.Blocks != nil {
			delete(p.Blocks, targetName)
			delete(p.Blocks, strings.ToLower(targetName))
		}
	}
	sc.mu.Unlock()
	sc.sendBlockList(sess.charID)

	sc.server.forward(c, sess, world.CmdBlockSync{
		ConnID:      c.ID,
		BlockedName: targetName,
		Add:         false,
	})
}

func (sc *SocialCoordinator) HandleGuildRequestInfo(c *inet.Conn, sess *session) {
	g, err := db.LoadCharacterGuild(sc.server.ctx, sc.server.pool, sess.charID)
	if err != nil || g == nil {
		c.Send(&protocol.GuildInfo{
			GuildID: 0,
			Members: nil,
		})
		return
	}
	var members []protocol.GuildMemberInfo
	sc.mu.RLock()
	for _, m := range g.Members {
		_, isOnline := sc.playersByCharID[m.CharID]
		members = append(members, protocol.GuildMemberInfo{
			CharID:   uint64(m.CharID),
			Name:     m.Name,
			Level:    m.Level,
			IsOnline: isOnline,
			Rank:     m.Rank,
		})
	}
	sc.mu.RUnlock()
	c.Send(&protocol.GuildInfo{
		GuildID:  uint64(g.ID),
		Name:     g.Name,
		Level:    g.Level,
		MasterID: uint64(g.MasterID),
		Members:  members,
	})
}
