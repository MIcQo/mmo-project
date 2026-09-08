package world

import (
	"testing"
)

func TestZoneGMCommands(t *testing.T) {
	z := newTestZone(t)
	p := z.addPlayer(10, 10)
	p.Name = "TestPlayer"

	reply := make(chan GMCommandResponse, 1)

	// 1. Non-GM permission denied
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "gold",
		Args:    "1000",
		Reply:   reply,
	})
	res := <-reply
	if res.OK {
		t.Fatalf("expected failure for non-GM, got OK")
	}

	// Make GM
	p.SetGM(true)

	// 2. /gold
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "gold",
		Args:    "50000",
		Reply:   reply,
	})
	res = <-reply
	if !res.OK || p.gold != 50000 {
		t.Fatalf("expected gold 50000, got ok=%v, gold=%d, msg=%s", res.OK, p.gold, res.Message)
	}

	// 3. /level
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "level",
		Args:    "30",
		Reply:   reply,
	})
	res = <-reply
	if !res.OK || p.level != 30 {
		t.Fatalf("expected level 30, got ok=%v, level=%d, msg=%s", res.OK, p.level, res.Message)
	}

	// 4. /sethorse
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "sethorse",
		Args:    "11",
		Reply:   reply,
	})
	res = <-reply
	if !res.OK || p.horseLevel != 11 {
		t.Fatalf("expected horse level 11, got ok=%v, horseLevel=%d, msg=%s", res.OK, p.horseLevel, res.Message)
	}

	// 5. /go
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "go",
		Args:    "25.5 35.5",
		Reply:   reply,
	})
	res = <-reply
	if !res.OK || p.X != 25.5 || p.Y != 35.5 {
		t.Fatalf("expected (25.5, 35.5), got ok=%v, (%f, %f), msg=%s", res.OK, p.X, p.Y, res.Message)
	}

	// 6. /m (spawn mob)
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "m",
		Args:    "1001 3",
		Reply:   reply,
	})
	res = <-reply
	if !res.OK {
		t.Fatalf("expected mob spawn OK, got err=%s", res.Message)
	}

	// 7. /kill
	z.onGMCommand(CmdGMCommand{
		ConnID:  p.connID,
		Command: "kill",
		Reply:   reply,
	})
	res = <-reply
	if !res.OK || p.HP != 0 {
		t.Fatalf("expected killed entity, got ok=%v, HP=%d", res.OK, p.HP)
	}
}
