package e2e

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"mmo/server/internal/protocol"
)

// TestLevelUpSurvivesKill9 is Phase 1's acceptance criterion: kill training
// dummies until level 2, spend a status point, SIGKILL the server, and find
// the level, the exp and the spent point all still there.
//
// Like the spine's drop test, it checks the row before the kill: a level the
// client was told about is not a level until Postgres says so.
func TestLevelUpSurvivesKill9(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "lvl" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'lvl%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Lvl" + suffix})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	charID := awaitPopulatedCharList(c).Chars[0].ID
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}

	first := awaitStatus(c, func(s *protocol.StatusUpdate) bool { return s.Level == 1 })
	if first.Points != 0 || first.ExpNext != 300 {
		t.Fatalf("fresh character reports points %d, exp_next %d; want 0 and 300", first.Points, first.ExpNext)
	}
	t.Logf("entered at level 1 with st %d and %d exp to go", first.ST, first.ExpNext)

	p.approachDummyField(t)
	levelledUp := func() bool {
		return c.Seen(func(pk protocol.Packet) bool {
			l, ok := pk.(*protocol.LevelUp)
			return ok && l.ID == p.id
		})
	}
	p.killDummiesUntil(t, 90*time.Second, levelledUp)

	lv := c.Await("LevelUp for the killer", func(pk protocol.Packet) bool {
		l, ok := pk.(*protocol.LevelUp)
		return ok && l.ID == p.id
	}).(*protocol.LevelUp)
	if lv.Level != 2 {
		t.Fatalf("LevelUp announced level %d, want 2", lv.Level)
	}
	levelled := awaitStatus(c, func(s *protocol.StatusUpdate) bool { return s.Level == 2 })
	if levelled.Points != 3 || levelled.ST != first.ST {
		t.Fatalf("level 2 status: points %d st %d, want 3 and the unchanged %d", levelled.Points, levelled.ST, first.ST)
	}
	t.Logf("reached level 2 with %d status points", levelled.Points)

	// Spend one point. Packets from one connection are handled in order, so
	// every Attack sent before this has already awarded its exp: the exp in
	// the reply is the value the allocation's progress write carries.
	c.Send(&protocol.AllocStatPoint{Stat: protocol.StatTypeST})
	spent := awaitStatus(c, func(s *protocol.StatusUpdate) bool { return s.ST == first.ST+1 })
	if spent.Points != 2 || spent.Level != 2 {
		t.Fatalf("after spending: points %d level %d, want 2 and 2", spent.Points, spent.Level)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		var level, st, points int
		var exp int64
		err := pool.QueryRow(context.Background(),
			`SELECT level, exp, st, status_points FROM characters WHERE id = $1`, charID).
			Scan(&level, &exp, &st, &points)
		if err != nil {
			t.Fatalf("query character: %v", err)
		}
		if level == 2 && exp == int64(spent.Exp) && st == int(spent.ST) && points == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("level-up was announced but never committed: row has level %d exp %d st %d points %d; "+
				"the client was told level 2 exp %d st %d points 2", level, exp, st, points, spent.Exp, spent.ST)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Log("the characters row matched what the client was told")

	srv.Restart()

	c2 := Dial(t, srv.Addr)
	c2.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c2.AwaitOp(protocol.OpLoginResult)
	if list := awaitPopulatedCharList(c2); list.Chars[0].Level != 2 {
		t.Fatalf("character list shows level %d after the restart, want 2", list.Chars[0].Level)
	}
	c2.Send(&protocol.CharSelect{CharID: charID})
	c2.AwaitOp(protocol.OpEnterWorld)
	after := awaitStatus(c2, func(s *protocol.StatusUpdate) bool { return s.Level == 2 })
	if after.Exp != spent.Exp || after.ST != spent.ST || after.Points != 2 ||
		after.HT != spent.HT || after.DX != spent.DX || after.IQ != spent.IQ {
		t.Fatalf("after SIGKILL the status is %+v; want exp %d, st %d, points 2 and the other stats unchanged",
			after, spent.Exp, spent.ST)
	}
	t.Logf("level 2, %d exp and the spent point survived SIGKILL", after.Exp)
}

// awaitStatus waits for a StatusUpdate matching pred and claims it.
func awaitStatus(c *Client, pred func(*protocol.StatusUpdate) bool) *protocol.StatusUpdate {
	return c.Await("a matching StatusUpdate", func(pk protocol.Packet) bool {
		s, ok := pk.(*protocol.StatusUpdate)
		return ok && pred(s)
	}).(*protocol.StatusUpdate)
}

// liveDummies lists the Training Dummies this client currently believes are
// standing, nearest first. Packets are replayed in order, so a dummy that left
// and re-entered the area of interest counts as alive again.
func (a *avatar) liveDummies() []*protocol.Spawn {
	live := map[uint32]*protocol.Spawn{}
	a.c.Scan(func(pk protocol.Packet) {
		switch p := pk.(type) {
		case *protocol.Spawn:
			if p.Name == "Training Dummy" && p.HP > 0 {
				live[p.ID] = p
			} else {
				delete(live, p.ID)
			}
		case *protocol.Die:
			delete(live, p.ID)
		case *protocol.Despawn:
			delete(live, p.ID)
		}
	})
	out := make([]*protocol.Spawn, 0, len(live))
	for _, s := range live {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return dist(a.x, a.y, out[i].X, out[i].Y) < dist(a.x, a.y, out[j].X, out[j].Y)
	})
	return out
}

// killDummiesUntil kills Training Dummies one at a time until done reports
// true, walking to each and swinging every 200 ms the way the spine does. Four
// dummies stand at boot and respawn after 10 s, so three kills never wait; a
// sweep can drop more than one at once, which only shortens the run.
func (a *avatar) killDummiesUntil(t *testing.T, timeout time.Duration, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if done() {
			return
		}
		targets := a.liveDummies()
		if len(targets) == 0 {
			time.Sleep(300 * time.Millisecond)
			continue
		}
		d := targets[0]
		a.walkTo(t, d.X-1, d.Y)
		swingUntil := time.Now().Add(30 * time.Second)
		for time.Now().Before(swingUntil) && !a.sawDeathOf(d.ID) {
			a.c.Send(&protocol.Attack{TargetID: d.ID})
			time.Sleep(200 * time.Millisecond)
			if done() {
				return
			}
		}
	}
	t.Fatalf("did not level up within %s", timeout)
}

// A graceful stop has a failure mode SIGKILL cannot have: the zone's own
// shutdown enqueues a progression snapshot for everyone still in the world,
// and if the persistence workers stop on the same signal that started the
// shutdown, every one of those writes is refused with a cancelled context.
// Nothing else in this suite exercises it, because everything else kills.
//
// The exp banked *after* a level-up is what makes the assertion sharp: a
// level-up writes critically on the spot, but a remainder below the next
// threshold has had no critical write at all, and the 30-second checkpoint has
// not come round yet. Only the shutdown snapshot can save it.
func TestExpGainedSinceTheLastLevelUpSurvivesAGracefulStop(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "sigterm" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'sigterm%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Term" + suffix})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	charID := awaitPopulatedCharList(c).Chars[0].ID
	c.Send(&protocol.CharSelect{CharID: charID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	c.AwaitOp(protocol.OpInventory)
	p := &avatar{c: c, id: enter.SelfID, x: enter.X, y: enter.Y}

	// Level 2 first, so the next exp is a remainder rather than the thing that
	// crosses a threshold. A swing is an arc and can kill several dummies at
	// once, so how many kills that takes is not fixed.
	p.approachDummyField(t)
	p.killDummiesUntil(t, 90*time.Second, func() bool {
		return c.Seen(func(pk protocol.Packet) bool {
			l, ok := pk.(*protocol.LevelUp)
			return ok && l.ID == p.id
		})
	})
	atLevelTwo := latestStatus(t, c)
	if atLevelTwo.Level != 2 {
		t.Fatalf("expected level 2 before banking a remainder, got %d", atLevelTwo.Level)
	}

	// Bank more exp without levelling again: level 2 needs 800 and four
	// dummies in one sweep are 400, so this cannot reach level 3.
	p.killDummiesUntil(t, 90*time.Second, func() bool {
		s := latestStatusOrNil(c)
		return s != nil && s.Exp > atLevelTwo.Exp
	})
	banked := latestStatus(t, c)
	if banked.Level != 2 || banked.Exp <= atLevelTwo.Exp {
		t.Fatalf("wanted a remainder above %d at level 2, got level %d exp %d",
			atLevelTwo.Exp, banked.Level, banked.Exp)
	}
	t.Logf("holding %d exp at level 2, none of it written critically", banked.Exp)

	srv.StopGracefully(35 * time.Second)

	var level int
	var exp int64
	if err := pool.QueryRow(context.Background(),
		`SELECT level, exp FROM characters WHERE id = $1`, charID).Scan(&level, &exp); err != nil {
		t.Fatalf("query character: %v", err)
	}
	if level != int(banked.Level) || exp != int64(banked.Exp) {
		t.Fatalf("after SIGTERM the row has level %d exp %d; the client was told level %d exp %d",
			level, exp, banked.Level, banked.Exp)
	}
	t.Log("the shutdown snapshot committed before the workers stopped")
}

// latestStatus is the most recent StatusUpdate this client has received. Many
// arrive during a fight -- one per award -- and the last one is the only one
// the row can be compared against.
func latestStatus(t *testing.T, c *Client) *protocol.StatusUpdate {
	t.Helper()
	s := latestStatusOrNil(c)
	if s == nil {
		t.Fatal("no StatusUpdate has arrived")
	}
	return s
}

func latestStatusOrNil(c *Client) *protocol.StatusUpdate {
	var last *protocol.StatusUpdate
	c.Scan(func(pk protocol.Packet) {
		if s, ok := pk.(*protocol.StatusUpdate); ok {
			last = s
		}
	})
	return last
}

// A reconnect that races the old connection's cleanup evicts the old entity
// and builds a new one. The character row was read on the connection goroutine
// before any of that, so it can lag exp the old entity had already gained --
// and trusting it would hand the returning player a rollback. The live
// progression is carried across the eviction instead.
func TestAReconnectKeepsExpTheOldSessionHadNotCheckpointed(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "relog" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'relog%'`)
	})

	first := Dial(t, srv.Addr)
	first.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	first.AwaitOp(protocol.OpCreateAccountResult)
	first.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	first.AwaitOp(protocol.OpLoginResult)
	first.Send(&protocol.CreateCharacter{Name: "Relog" + suffix})
	first.AwaitOp(protocol.OpCreateCharacterResult)
	charID := awaitPopulatedCharList(first).Chars[0].ID
	first.Send(&protocol.CharSelect{CharID: charID})
	enter := first.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)
	first.AwaitOp(protocol.OpInventory)
	p := &avatar{c: first, id: enter.SelfID, x: enter.X, y: enter.Y}

	// Reach level 2 first, then bank a remainder on top of it. Only the
	// remainder is uncommitted: the level-up wrote its own snapshot, and a
	// sweep can level and bank in one award, so the two must be separated for
	// the assertion to discriminate.
	p.approachDummyField(t)
	p.killDummiesUntil(t, 90*time.Second, func() bool {
		return first.Seen(func(pk protocol.Packet) bool {
			l, ok := pk.(*protocol.LevelUp)
			return ok && l.ID == p.id
		})
	})
	atLevelTwo := latestStatus(t, first)
	p.killDummiesUntil(t, 90*time.Second, func() bool {
		s := latestStatusOrNil(first)
		return s != nil && s.Exp > atLevelTwo.Exp
	})
	before := latestStatus(t, first)
	if before.Exp <= atLevelTwo.Exp {
		t.Fatalf("no exp was banked after the level-up: %d then %d", atLevelTwo.Exp, before.Exp)
	}
	t.Logf("the first session holds %d exp at level %d, %d of it since the level-up",
		before.Exp, before.Level, before.Exp-atLevelTwo.Exp)

	// A second session for the same character, with the first still connected.
	second := Dial(t, srv.Addr)
	second.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	second.AwaitOp(protocol.OpLoginResult)
	awaitPopulatedCharList(second)
	second.Send(&protocol.CharSelect{CharID: charID})
	second.AwaitOp(protocol.OpEnterWorld)

	after := awaitStatus(second, func(s *protocol.StatusUpdate) bool { return true })
	if after.Exp != before.Exp || after.Level != before.Level {
		t.Fatalf("the reconnect entered at level %d exp %d; the evicted session had level %d exp %d",
			after.Level, after.Exp, before.Level, before.Exp)
	}
	t.Log("the reconnect kept the exp the row had not caught up with")
}
