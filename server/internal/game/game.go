// Package game is the session layer: it turns decoded packets into database
// work and zone commands.
//
// Every callback for a connection runs on that connection's own read goroutine,
// so a blocking database call (or bcrypt) stalls only the client that asked for
// it. Once a player is in the world, packets stop being handled here and are
// forwarded to the zone actor instead.
package game

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"mmo/server/internal/auth"
	"mmo/server/internal/cache"
	"mmo/server/internal/db"
	"mmo/server/internal/gamedata"
	inet "mmo/server/internal/net"
	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// maxLoginFailures closes a connection after repeated bad credentials, so an
// attacker pays a new TCP handshake for every few guesses. loginLimiter is what
// makes those handshakes stop being free.
const maxLoginFailures = 5

// throttledLogins counts credential attempts refused by the per-IP limiter.
var throttledLogins atomic.Uint64

type phase uint8

const (
	phaseAnonymous phase = iota
	phaseAuthenticated
	phaseInWorld
)

// session is per-connection state. It is only ever touched by that
// connection's read goroutine, so it needs no synchronisation.
type session struct {
	phase     phase
	accountID int64
	token     string
	charID    int64
	failures  int
	isGM      bool

	// mapID, channel, and zoneID are touched by both the connection read
	// goroutine and the warp handoff goroutine.
	mapID   atomic.Int64
	channel atomic.Int64
	zoneID  atomic.Int64
}

type ServerMode string

const (
	ModeAll  ServerMode = "all"
	ModeAuth ServerMode = "auth"
	ModeGame ServerMode = "game"
)

type Server struct {
	ctx   context.Context
	pool  *pgxpool.Pool
	cache *cache.Cache
	data  *gamedata.Store
	zones *world.Registry
	mode  ServerMode

	// warps carries departures from every zone. One goroutine drains it, which
	// is what serialises the transitions and keeps the zones from having to
	// know about each other.
	warps chan world.WarpRequest

	// logins throttles failed credential attempts per source IP. It is the only
	// piece of shared, locked state in this layer -- see the type's comment.
	logins *loginLimiter

	// DefaultMapID is where new characters are created.
	DefaultMapID int

	social *SocialCoordinator
}

// warpQueue is how many departures may be in flight across the whole server.
// Generous: a warp is rare per player, and the cost of overflowing it is a
// dropped connection.
const warpQueue = 256

func NewServer(ctx context.Context, pool *pgxpool.Pool, c *cache.Cache,
	data *gamedata.Store, zones *world.Registry, defaultMap int,
	loginMaxFailures int, loginFailureWindow time.Duration) *Server {

	s := &Server{
		ctx: ctx, pool: pool, cache: c, data: data, zones: zones,
		warps:        make(chan world.WarpRequest, warpQueue),
		logins:       newLoginLimiter(loginMaxFailures, loginFailureWindow),
		DefaultMapID: defaultMap,
	}
	s.social = NewSocialCoordinator(s)
	// Every zone hands its departures to the same queue, and one goroutine
	// performs them. It runs off the tick, so the database read a handoff needs
	// cannot stall a zone.
	if zones != nil {
		zones.SetWarpChannel(s.warps)
		go s.runWarps()
	}
	go s.logins.runSweeper(ctx.Done())
	return s
}

func (s *Server) SetMode(m ServerMode) {
	s.mode = m
}

func (s *Server) Mode() ServerMode {
	if s.mode == "" {
		return ModeAll
	}
	return s.mode
}

// Metrics is a snapshot of session-layer counters.
type Metrics struct {
	ThrottledLogins uint64 `json:"throttled_logins"`
	TrackedIPs      int    `json:"rate_limited_ips"`
}

func (s *Server) Metrics() Metrics {
	return Metrics{ThrottledLogins: throttledLogins.Load(), TrackedIPs: s.logins.tracked()}
}

func (s *Server) OnConnect(c *inet.Conn) {
	sess := &session{}
	sess.channel.Store(1)
	c.Session = sess
}

func (s *Server) OnDisconnect(c *inet.Conn) {
	sess, ok := c.Session.(*session)
	if !ok {
		return
	}
	if sess.phase == phaseInWorld {
		if s.social != nil {
			s.social.OnPlayerLeave(sess.charID)
		}
		if z := s.zones.Get(int(sess.mapID.Load())); z != nil {
			z.Submit(world.CmdLeave{ConnID: c.ID})
		}
		_ = s.cache.MarkOffline(s.ctx, sess.charID)
	}
	if sess.token != "" && s.mode != ModeAuth {
		_ = s.cache.DropSession(s.ctx, sess.token)
	}
	slog.Debug("client disconnected", "conn", c.ID, "char", sess.charID)
}

func (s *Server) OnPacket(c *inet.Conn, p protocol.Packet, recvAt time.Time) {
	sess, ok := c.Session.(*session)
	if !ok {
		c.Close()
		return
	}

	switch pkt := p.(type) {
	case *protocol.Ping:
		c.Send(&protocol.Pong{ClientTime: pkt.ClientTime, ServerTime: uint64(time.Now().UnixMilli())})

	case *protocol.CreateAccount:
		s.handleCreateAccount(c, sess, pkt)
	case *protocol.Login:
		s.handleLogin(c, sess, pkt)
	case *protocol.CharListReq:
		s.handleCharList(c, sess)
	case *protocol.CreateCharacter:
		s.handleCreateCharacter(c, sess, pkt)
	case *protocol.CharSelect:
		s.handleCharSelect(c, sess, pkt)

	// In-world packets are forwarded to the zone actor, which owns all entity
	// state. Nothing here mutates the world.
	case *protocol.Move:
		s.forward(c, sess, world.CmdMove{
			ConnID: c.ID, Seq: pkt.Seq, X: pkt.X, Y: pkt.Y,
			Yaw: pkt.Yaw, Moving: pkt.Moving, RecvAt: recvAt,
		})
	case *protocol.Attack:
		s.forward(c, sess, world.CmdAttack{ConnID: c.ID, TargetID: pkt.TargetID})
	case *protocol.Pickup:
		s.forward(c, sess, world.CmdPickup{ConnID: c.ID, GroundID: pkt.GroundID})
	case *protocol.RespawnReq:
		s.forward(c, sess, world.CmdRespawnReq{ConnID: c.ID, Type: pkt.Type})
	case *protocol.AllocStatPoint:
		s.forward(c, sess, world.CmdAllocStatPoint{ConnID: c.ID, Stat: pkt.Stat})
	case *protocol.MoveItem:
		s.forward(c, sess, world.CmdMoveItem{
			ConnID:    c.ID,
			SrcWindow: int(pkt.SrcWindow),
			SrcSlot:   int(pkt.SrcSlot),
			DstWindow: int(pkt.DstWindow),
			DstSlot:   int(pkt.DstSlot),
		})
	case *protocol.UseItem:
		s.forward(c, sess, world.CmdUseItem{
			ConnID: c.ID,
			Window: int(pkt.Window),
			Slot:   int(pkt.Slot),
		})
	case *protocol.NpcInteract:
		s.forward(c, sess, world.CmdNpcInteract{
			ConnID:      c.ID,
			NpcEntityID: pkt.NpcID,
		})
	case *protocol.ShopBuy:
		s.forward(c, sess, world.CmdShopBuy{
			ConnID:      c.ID,
			NpcEntityID: pkt.NpcID,
			ItemVnum:    int(pkt.Vnum),
			Count:       int(pkt.Count),
		})
	case *protocol.ShopSell:
		s.forward(c, sess, world.CmdShopSell{
			ConnID:      c.ID,
			NpcEntityID: pkt.NpcID,
			Window:      int(pkt.Window),
			Slot:        int(pkt.Slot),
			Count:       int(pkt.Count),
		})
	case *protocol.RefineItem:
		s.forward(c, sess, world.CmdRefineItem{
			ConnID:     c.ID,
			Slot:       int(pkt.Slot),
			UseScroll:  pkt.UseScroll,
			ScrollVnum: pkt.ScrollVnum,
		})
	case *protocol.SelectJob:
		s.forward(c, sess, world.CmdSelectJob{
			ConnID: c.ID,
			Job:    pkt.Job,
		})
	case *protocol.AllocSkillPoint:
		s.forward(c, sess, world.CmdAllocSkillPoint{
			ConnID:    c.ID,
			SkillVnum: pkt.SkillVnum,
		})
	case *protocol.SkillUse:
		s.forward(c, sess, world.CmdSkillUse{
			ConnID:    c.ID,
			SkillVnum: pkt.SkillVnum,
			TargetID:  pkt.TargetID,
			X:         pkt.X,
			Y:         pkt.Y,
		})
	case *protocol.ChangeChannel:
		s.handleChangeChannel(c, sess, pkt)
	case *protocol.TeleportSelect:
		s.forward(c, sess, world.CmdTeleportSelect{
			ConnID:         c.ID,
			NpcEntityID:    pkt.NpcID,
			DestinationIdx: pkt.DestinationIdx,
		})
	case *protocol.DungeonEnter:
		s.handleDungeonEnter(c, sess, pkt)

	// Phase 7: Social
	case *protocol.ChatMessage:
		s.social.HandleChatMessage(c, sess, pkt)
	case *protocol.PartyInvite:
		s.social.HandlePartyInvite(c, sess, pkt)
	case *protocol.PartyInviteResponse:
		s.social.HandlePartyInviteResponse(c, sess, pkt)
	case *protocol.PartyLeave:
		s.social.HandlePartyLeave(c, sess)
	case *protocol.PartyKick:
		s.social.HandlePartyKick(c, sess, pkt)
	case *protocol.TradeRequest:
		s.social.HandleTradeRequest(c, sess, pkt)
	case *protocol.TradeResponse:
		s.social.HandleTradeResponse(c, sess, pkt)
	case *protocol.TradeOfferItem:
		s.social.HandleTradeOfferItem(c, sess, pkt)
	case *protocol.TradeSetGold:
		s.social.HandleTradeSetGold(c, sess, pkt)
	case *protocol.TradeLock:
		s.social.HandleTradeLock(c, sess)
	case *protocol.TradeAccept:
		s.social.HandleTradeAccept(c, sess)
	case *protocol.TradeCancel:
		s.social.HandleTradeCancel(c, sess)
	case *protocol.GuildCreate:
		s.social.HandleGuildCreate(c, sess, pkt)
	case *protocol.GuildInvite:
		s.social.HandleGuildInvite(c, sess, pkt)
	case *protocol.GuildInviteResponse:
		s.social.HandleGuildInviteResponse(c, sess, pkt)
	case *protocol.GuildLeave:
		s.social.HandleGuildLeave(c, sess)
	case *protocol.GuildKick:
		s.social.HandleGuildKick(c, sess, pkt)
	case *protocol.OpenPrivateShop:
		s.forward(c, sess, world.CmdOpenPrivateShop{
			ConnID: c.ID,
			Title:  pkt.Title,
			Items:  pkt.Items,
		})
	case *protocol.BuyPrivateShopItem:
		s.social.HandleBuyPrivateShopItem(c, sess, pkt)
	case *protocol.ClosePrivateShop:
		s.forward(c, sess, world.CmdClosePrivateShop{ConnID: c.ID})

	// Phase 18: Community & Guild Request.
	//
	// Gated here rather than in each handler because every one of them reaches
	// Postgres with sess.charID, and sess.charID is only set on entering the
	// world. Without the gate a connection that has done nothing but complete
	// the TLS handshake can drive the rate limiter's 200 packets a second of
	// DELETEs and SELECTs against the shared pool with char_id = 0 -- no
	// player's rows are at risk, but the database is. The add handlers happened
	// to be covered by their playersByCharID lookup and the remove handlers
	// were not, which is exactly the asymmetry one place fixes.
	case *protocol.FriendAdd, *protocol.FriendRemove, *protocol.BlockAdd,
		*protocol.BlockRemove, *protocol.GuildRequestInfo:
		// Dropped in silence, as forward() drops an in-world command from a
		// session that is not in the world. A reply would tell an unauthenticated
		// prober which opcodes exist.
		if sess.phase != phaseInWorld || sess.charID == 0 {
			return
		}
		switch pkt := pkt.(type) {
		case *protocol.FriendAdd:
			s.social.HandleFriendAdd(c, sess, pkt)
		case *protocol.FriendRemove:
			s.social.HandleFriendRemove(c, sess, pkt)
		case *protocol.BlockAdd:
			s.social.HandleBlockAdd(c, sess, pkt)
		case *protocol.BlockRemove:
			s.social.HandleBlockRemove(c, sess, pkt)
		case *protocol.GuildRequestInfo:
			s.social.HandleGuildRequestInfo(c, sess)
		}

	// Phase 8: PvP & Empires
	case *protocol.SetPKMode:
		s.forward(c, sess, world.CmdSetPKMode{
			ConnID: c.ID,
			PKMode: pkt.PkMode,
		})
	case *protocol.DuelRequest:
		s.forward(c, sess, world.CmdDuelRequest{
			ConnID:   c.ID,
			TargetID: pkt.TargetID,
		})
	case *protocol.DuelResponse:
		s.forward(c, sess, world.CmdDuelResponse{
			ConnID:      c.ID,
			RequesterID: pkt.RequesterID,
			Accept:      pkt.Accept,
		})

	// Phase 9: Quests & Horses
	case *protocol.QuestAction:
		s.forward(c, sess, world.CmdQuestAction{
			ConnID:  c.ID,
			QuestID: pkt.QuestID,
			Action:  pkt.Action,
		})
	case *protocol.MountToggle:
		s.forward(c, sess, world.CmdMountToggle{
			ConnID: c.ID,
		})

	// Phase 10: Operations
	case *protocol.TokenLogin:
		s.handleTokenLogin(c, sess, pkt)
	case *protocol.GMCommand:
		s.handleGMCommand(c, sess, pkt.Command, pkt.Args)

	default:
		slog.Warn("unexpected packet", "conn", c.ID, "op", protocol.OpcodeName[p.Op()])
	}
}

// forward hands an in-world command to the zone. A full mailbox costs the
// client its connection rather than stalling the zone for everyone else.
func (s *Server) forward(c *inet.Conn, sess *session, cmd world.Cmd) {
	if sess.phase != phaseInWorld || s.zones == nil {
		return
	}
	zoneID := int(sess.zoneID.Load())
	var z *world.Zone
	if zoneID != 0 {
		z = s.zones.Get(zoneID)
	} else {
		mapID := int(sess.mapID.Load())
		ch := int(sess.channel.Load())
		if ch == 0 {
			ch = 1
		}
		z = s.zones.GetChannelMap(ch, mapID)
		if z == nil {
			z = s.zones.Get(mapID)
		}
	}
	if z == nil {
		return
	}
	if !z.Submit(cmd) {
		slog.Warn("zone mailbox full, dropping client", "conn", c.ID, "zone", z.ID)
		c.Close()
	}
}

// ---------------------------------------------------------------- account

func (s *Server) handleCreateAccount(c *inet.Conn, sess *session, pkt *protocol.CreateAccount) {
	if sess.phase != phaseAnonymous {
		c.Send(&protocol.CreateAccountResult{Reason: "already signed in"})
		return
	}
	if err := auth.ValidateUsername(pkt.Username); err != nil {
		c.Send(&protocol.CreateAccountResult{Reason: err.Error()})
		return
	}
	if err := auth.ValidatePassword(pkt.Password); err != nil {
		c.Send(&protocol.CreateAccountResult{Reason: err.Error()})
		return
	}

	// An indexed lookup before the hash. The unique index below is still the
	// arbiter -- two clients can race past this check -- but it keeps the common
	// duplicate from costing a bcrypt round, which is the expensive half of this
	// handler and the one an unauthenticated caller could otherwise spin.
	if _, err := db.FindAccountByUsername(s.ctx, s.pool, pkt.Username); err == nil {
		c.Send(&protocol.CreateAccountResult{Reason: "that username is taken"})
		return
	}

	hash, err := auth.HashPassword(pkt.Password)
	if err != nil {
		slog.Error("hash password", "err", err)
		c.Send(&protocol.CreateAccountResult{Reason: "server error"})
		return
	}
	if _, err := db.CreateAccount(s.ctx, s.pool, pkt.Username, hash); err != nil {
		if errors.Is(err, db.ErrDuplicateUsername) {
			c.Send(&protocol.CreateAccountResult{Reason: "that username is taken"})
			return
		}
		slog.Error("create account", "err", err)
		c.Send(&protocol.CreateAccountResult{Reason: "server error"})
		return
	}
	c.Send(&protocol.CreateAccountResult{OK: true})
	slog.Info("account created", "username", pkt.Username)
}

func (s *Server) handleLogin(c *inet.Conn, sess *session, pkt *protocol.Login) {
	if sess.phase != phaseAnonymous {
		c.Send(&protocol.LoginResult{Reason: "already signed in"})
		return
	}

	// Checked before the database lookup and the bcrypt compare, so a throttled
	// attacker gets neither timing information nor CPU time.
	ip := clientIP(c.Remote)
	if !s.logins.allow(ip) {
		throttledLogins.Add(1)
		slog.Warn("login throttled", "conn", c.ID, "remote", c.Remote)
		// The connection is refused, not closed. Closing would race the reply out
		// of the outbound queue, and a refusal this cheap does not need the socket
		// to go with it -- the packet rate ceiling already bounds the retries.
		c.Send(&protocol.LoginResult{Reason: "too many failed attempts, try again later"})
		return
	}

	acct, err := db.FindAccountByUsername(s.ctx, s.pool, pkt.Username)
	if err == nil {
		err = auth.VerifyPassword(acct.PasswordHash, pkt.Password)
	}
	if err != nil {
		sess.failures++
		s.logins.charge(ip)
		// The same message for an unknown user and a wrong password, so the
		// response cannot be used to enumerate accounts.
		c.Send(&protocol.LoginResult{Reason: "invalid username or password"})
		if sess.failures >= maxLoginFailures {
			slog.Warn("too many failed logins, closing connection", "conn", c.ID, "remote", c.Remote)
			c.Close()
		}
		return
	}

	if acct.IsBanned {
		reason := acct.BanReason
		if reason == "" {
			reason = "account is banned"
		}
		c.Send(&protocol.LoginResult{Reason: reason})
		return
	}
	sess.isGM = acct.IsGM

	token, err := auth.NewSessionToken()
	if err != nil {
		slog.Error("session token", "err", err)
		c.Send(&protocol.LoginResult{Reason: "server error"})
		return
	}
	if err := s.cache.PutSession(s.ctx, token, acct.ID); err != nil {
		slog.Error("store session", "err", err)
		c.Send(&protocol.LoginResult{Reason: "server error"})
		return
	}

	// A correct password clears the IP: whoever is on the other end is a player
	// who mistyped, not someone guessing.
	s.logins.clear(ip)

	sess.phase = phaseAuthenticated
	sess.accountID = acct.ID
	sess.token = token
	c.Send(&protocol.LoginResult{OK: true, Token: token})
	s.sendCharList(c, sess)
	slog.Info("login", "username", acct.Username, "account", acct.ID)
}

// ---------------------------------------------------------------- characters

func (s *Server) handleCharList(c *inet.Conn, sess *session) {
	if sess.phase == phaseAnonymous {
		c.Send(&protocol.ServerError{Code: 10, Message: "not signed in"})
		return
	}
	s.sendCharList(c, sess)
}

func (s *Server) sendCharList(c *inet.Conn, sess *session) {
	chars, err := db.ListCharacters(s.ctx, s.pool, sess.accountID)
	if err != nil {
		slog.Error("list characters", "err", err)
		c.Send(&protocol.ServerError{Code: 11, Message: "server error"})
		return
	}
	out := make([]protocol.CharSummary, 0, len(chars))
	for _, ch := range chars {
		out = append(out, protocol.CharSummary{
			ID: uint64(ch.ID), Name: ch.Name, Level: uint16(ch.Level), MapID: uint16(ch.MapID),
			X: ch.X, Y: ch.Y, HP: int32(ch.HP), MaxHP: int32(ch.MaxHP),
			Empire: uint8(ch.Empire), Alignment: int32(ch.Alignment),
		})
	}
	c.Send(&protocol.CharList{Chars: out})
}

func (s *Server) handleCreateCharacter(c *inet.Conn, sess *session, pkt *protocol.CreateCharacter) {
	if sess.phase != phaseAuthenticated {
		c.Send(&protocol.CreateCharacterResult{Reason: "not signed in"})
		return
	}
	if err := auth.ValidateCharacterName(pkt.Name); err != nil {
		c.Send(&protocol.CreateCharacterResult{Reason: err.Error()})
		return
	}
	if int(pkt.Appearance) >= world.PlayerAppearanceCount {
		c.Send(&protocol.CreateCharacterResult{Reason: "invalid appearance"})
		return
	}

	z := s.zones.Get(s.DefaultMapID)
	if z == nil {
		c.Send(&protocol.CreateCharacterResult{Reason: "server error"})
		return
	}
	spawnX, spawnY := z.SpawnPoint()

	emp := int(pkt.Empire)
	if emp <= 0 {
		emp = 1
	}

	// A fresh character is its class base at level 1: the starting status
	// points from classes.yaml and the maxima derived from them. The row is the
	// authority from here on; a later tuning change does not rewrite it.
	cls, stats := world.StarterStats(s.data.Current(), int(pkt.Appearance))
	_, err := db.CreateCharacter(s.ctx, s.pool, db.NewCharacter{
		AccountID: sess.accountID, Name: pkt.Name, MapID: s.DefaultMapID,
		X: spawnX, Y: spawnY, Appearance: int(pkt.Appearance), Empire: emp,
		ST: cls.ST, HT: cls.HT, DX: cls.DX, IQ: cls.IQ,
		MaxHP: stats.MaxHP, MaxSP: stats.MaxSP,
	})
	if err != nil {
		if errors.Is(err, db.ErrDuplicateCharName) {
			c.Send(&protocol.CreateCharacterResult{Reason: "that name is taken"})
			return
		}
		c.Send(&protocol.CreateCharacterResult{Reason: err.Error()})
		return
	}
	c.Send(&protocol.CreateCharacterResult{OK: true})
	s.sendCharList(c, sess)
	slog.Info("character created", "name", pkt.Name, "account", sess.accountID)
}

func (s *Server) handleCharSelect(c *inet.Conn, sess *session, pkt *protocol.CharSelect) {
	if sess.phase != phaseAuthenticated {
		c.Send(&protocol.ServerError{Code: 12, Message: "not signed in"})
		return
	}

	// The account id is part of the lookup, so a forged char_id cannot select
	// another account's character.
	ch, err := db.LoadCharacter(s.ctx, s.pool, sess.accountID, int64(pkt.CharID))
	if err != nil {
		c.Send(&protocol.ServerError{Code: 13, Message: "no such character"})
		return
	}
	sess.isGM = sess.isGM || ch.IsGM
	ch.IsGM = sess.isGM

	channel := int(sess.channel.Load())
	if channel == 0 {
		channel = 1
	}
	z := s.zones.GetChannelMap(channel, ch.MapID)
	if z == nil {
		z = s.zones.Get(ch.MapID)
	}
	if z == nil {
		// Resilience & kill -9 Recovery:
		// If character was inside an ephemeral instance or non-existent map,
		// recover to DefaultMapID safezone coordinates!
		slog.Warn("character on invalid or destroyed map, recovering to default map",
			"char", ch.Name, "map", ch.MapID)
		ch.MapID = s.DefaultMapID
		defaultZone := s.zones.GetChannelMap(channel, s.DefaultMapID)
		if defaultZone == nil {
			defaultZone = s.zones.Get(s.DefaultMapID)
		}
		if defaultZone != nil {
			ch.X, ch.Y = defaultZone.SpawnPoint()
			z = defaultZone
			// Persist the reset in Postgres immediately to self-heal
			_, _, _ = db.SaveCharacterProgress(s.ctx, s.pool, db.CharacterProgress{
				CharID:       ch.ID,
				Version:      ch.ProgressVersion + 1,
				X:            ch.X,
				Y:            ch.Y,
				Level:        ch.Level,
				Exp:          ch.Exp,
				ST:           ch.ST,
				HT:           ch.HT,
				DX:           ch.DX,
				IQ:           ch.IQ,
				StatusPoints: ch.StatusPoints,
				MaxHP:        ch.MaxHP,
				MaxSP:        ch.MaxSP,
				HP:           ch.HP,
				SP:           ch.SP,
				MapID:        ch.MapID,
				Gold:         ch.Gold,
				Job:          ch.Job,
				SkillPoints:  ch.SkillPoints,
			})
		}
	}
	if z == nil {
		c.Send(&protocol.ServerError{Code: 14, Message: "that map is not running"})
		return
	}

	// The other half of hydration: inventory rows are read before the world is
	// entered, so items committed before a restart are in the bag on arrival.
	inv, err := db.LoadInventory(s.ctx, s.pool, ch.ID)
	if err != nil {
		slog.Error("load inventory", "char", ch.ID, "err", err)
		c.Send(&protocol.ServerError{Code: 15, Message: "server error"})
		return
	}

	skills, err := db.LoadCharacterSkills(s.ctx, s.pool, ch.ID)
	if err != nil {
		slog.Error("load skills", "char", ch.ID, "err", err)
		c.Send(&protocol.ServerError{Code: 15, Message: "server error"})
		return
	}

	quests, err := db.LoadCharacterQuests(s.ctx, s.pool, ch.ID)
	if err != nil {
		slog.Error("load quests", "char", ch.ID, "err", err)
		c.Send(&protocol.ServerError{Code: 15, Message: "server error"})
		return
	}

	friends, err := db.GetFriends(s.ctx, s.pool, ch.ID)
	if err != nil {
		slog.Error("load friends", "char", ch.ID, "err", err)
		friends = nil
	}

	blocks, err := db.GetBlocks(s.ctx, s.pool, ch.ID)
	if err != nil {
		slog.Error("load blocks", "char", ch.ID, "err", err)
		blocks = nil
	}

	sess.phase = phaseInWorld
	sess.charID = ch.ID
	sess.mapID.Store(int64(z.MapID))
	sess.zoneID.Store(int64(z.ID))
	sess.channel.Store(int64(z.ChannelID))
	_ = s.cache.MarkOnline(s.ctx, ch.ID)

	if !z.Submit(world.CmdEnter{Conn: c, Char: ch, Inv: inv, Skills: skills, Quests: quests, Friends: friends, Blocks: blocks}) {
		sess.phase = phaseAuthenticated
		c.Send(&protocol.ServerError{Code: 16, Message: "server is busy"})
	} else if s.social != nil {
		s.social.OnPlayerEnter(ch, c, sess)
	}
}

func (s *Server) handleChangeChannel(c *inet.Conn, sess *session, pkt *protocol.ChangeChannel) {
	if sess.phase != phaseInWorld {
		c.Send(&protocol.ChangeChannelResult{OK: false, Channel: uint8(sess.channel.Load()), Reason: "not in world"})
		return
	}
	targetCh := int(pkt.Channel)
	if targetCh < 1 || targetCh > s.zones.ChannelCount() {
		c.Send(&protocol.ChangeChannelResult{OK: false, Channel: uint8(sess.channel.Load()), Reason: "invalid channel"})
		return
	}
	currentCh := int(sess.channel.Load())
	if targetCh == currentCh {
		c.Send(&protocol.ChangeChannelResult{OK: false, Channel: uint8(currentCh), Reason: "already on this channel"})
		return
	}
	zoneID := int(sess.zoneID.Load())
	z := s.zones.Get(zoneID)
	if z == nil {
		c.Send(&protocol.ChangeChannelResult{OK: false, Channel: uint8(currentCh), Reason: "zone not found"})
		return
	}
	if z.IsInstance {
		c.Send(&protocol.ChangeChannelResult{OK: false, Channel: uint8(currentCh), Reason: "cannot change channel in dungeon"})
		return
	}

	s.forward(c, sess, world.CmdChangeChannel{
		ConnID:        c.ID,
		TargetChannel: targetCh,
	})
}

func (s *Server) handleDungeonEnter(c *inet.Conn, sess *session, pkt *protocol.DungeonEnter) {
	if sess.phase != phaseInWorld {
		c.Send(&protocol.DungeonEnterResult{OK: false, Reason: "not in world"})
		return
	}
	set := s.data.Current()
	d := set.Dungeon(int(pkt.DungeonVnum))
	if d == nil {
		c.Send(&protocol.DungeonEnterResult{OK: false, Reason: "dungeon not found"})
		return
	}

	channel := int(sess.channel.Load())
	if channel == 0 {
		channel = 1
	}

	inst, err := s.zones.CreateInstance(d.TemplateMap, channel, sess.charID, d.FallbackMap, d.FallbackX, d.FallbackY)
	if err != nil {
		slog.Error("create dungeon instance", "vnum", pkt.DungeonVnum, "err", err)
		c.Send(&protocol.DungeonEnterResult{OK: false, Reason: "failed to create instance"})
		return
	}

	spawnX, spawnY := inst.SpawnCoordinates()
	s.forward(c, sess, world.CmdEnterInstance{
		ConnID:       c.ID,
		TargetZoneID: inst.ID,
		SpawnX:       spawnX,
		SpawnY:       spawnY,
		MinLevel:     d.MinLevel,
	})
}

func (s *Server) handleTokenLogin(c *inet.Conn, sess *session, pkt *protocol.TokenLogin) {
	if sess.phase != phaseAnonymous {
		c.Send(&protocol.LoginResult{Reason: "already logged in"})
		return
	}
	accountID, ok, err := s.cache.LookupSession(s.ctx, pkt.Token)
	if err != nil || !ok || accountID == 0 {
		c.Send(&protocol.LoginResult{Reason: "invalid session token"})
		return
	}

	banned, reason, err := db.IsAccountBanned(s.ctx, s.pool, accountID)
	if err == nil && banned {
		if reason == "" {
			reason = "account is banned"
		}
		c.Send(&protocol.LoginResult{Reason: reason})
		return
	}

	sess.accountID = accountID
	sess.token = pkt.Token
	sess.phase = phaseAuthenticated
	c.Send(&protocol.LoginResult{OK: true, Token: pkt.Token})
	s.sendCharList(c, sess)
}

func (s *Server) BroadcastNotice(message string) {
	if s.social != nil {
		s.social.BroadcastNotice(message)
	}
}

func (s *Server) FindConnByCharName(name string) *inet.Conn {
	if s.social != nil {
		return s.social.FindConnByCharName(name)
	}
	return nil
}

func (s *Server) ListOnlinePlayers() []OnlinePlayerSummary {
	if s.social != nil {
		return s.social.ListOnlinePlayers()
	}
	return nil
}
