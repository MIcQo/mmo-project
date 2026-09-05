package e2e

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"mmo/server/internal/protocol"
	"mmo/server/internal/world"
)

// Phase 3 ships the server's collision grid to the client, because click-to-move
// needs a walkable path and the client has no business reading the server's data
// directory. That makes a client-feel phase into a wire change, so it gets a
// wire assertion.
//
// Two properties matter and neither is visible from the client side alone:
//
//  1. The chunks arrive BEFORE EnterWorld. The client reassembles them while it
//     is still on the character-select screen; the world scene that would
//     otherwise listen for them does not exist yet, and a signal fired with no
//     listener fails silently in Godot.
//  2. What arrives is the map, byte for byte. A grid that is subtly wrong does
//     not fail -- it produces paths through walls, which read as a server bug.
func TestTheCollisionGridArrivesBeforeEnterWorld(t *testing.T) {
	srv := StartServer(t)
	pool := TestPool(t)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1_000_000_000)
	user := "grid" + suffix
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE username LIKE 'grid%'`)
	})

	c := Dial(t, srv.Addr)
	c.Send(&protocol.CreateAccount{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpCreateAccountResult)
	c.Send(&protocol.Login{Username: user, Password: "hunter2pw"})
	c.AwaitOp(protocol.OpLoginResult)
	c.Send(&protocol.CreateCharacter{Name: "Grid" + suffix})
	c.AwaitOp(protocol.OpCreateCharacterResult)
	list := awaitPopulatedCharList(c)
	c.Send(&protocol.CharSelect{CharID: list.Chars[0].ID})
	enter := c.AwaitOp(protocol.OpEnterWorld).(*protocol.EnterWorld)

	// ---- 1. ordering -------------------------------------------------------
	// Scan preserves arrival order and claims nothing, so this can assert about
	// the whole session without disturbing the assertions below.
	var chunks []*protocol.MapData
	sawEnter := false
	c.Scan(func(p protocol.Packet) {
		switch v := p.(type) {
		case *protocol.MapData:
			if sawEnter {
				t.Errorf("MapData chunk %d arrived after EnterWorld; the client "+
					"reassembles the grid before the world scene exists", v.Chunk)
			}
			chunks = append(chunks, v)
		case *protocol.EnterWorld:
			sawEnter = true
		}
	})
	if len(chunks) == 0 {
		t.Fatal("no MapData arrived: the client has no collision grid and cannot path")
	}

	// ---- 2. the chunk protocol ---------------------------------------------
	first := chunks[0]
	if int(first.ChunkCount) != len(chunks) {
		t.Fatalf("MapData announced %d chunks and %d arrived", first.ChunkCount, len(chunks))
	}
	for i, ch := range chunks {
		if int(ch.Chunk) != i {
			t.Fatalf("chunk %d arrived in position %d; the client concatenates in order", ch.Chunk, i)
		}
		if ch.MapID != first.MapID || ch.Width != first.Width || ch.Height != first.Height ||
			ch.TotalLen != first.TotalLen || ch.ChunkCount != first.ChunkCount {
			t.Fatalf("chunk %d disagrees with chunk 0 about the map it belongs to", i)
		}
	}
	if first.MapID != enter.MapID || first.Width != enter.MapW || first.Height != enter.MapH {
		t.Fatalf("MapData describes map %d at %dx%d, EnterWorld says map %d at %dx%d",
			first.MapID, first.Width, first.Height, enter.MapID, enter.MapW, enter.MapH)
	}
	// total_len is what the client hands its decompressor, so it must be the
	// uncompressed size rather than the stream's.
	if want := uint32(first.Width) * uint32(first.Height); first.TotalLen != want {
		t.Fatalf("total_len is %d, want width*height = %d", first.TotalLen, want)
	}

	// ---- 3. it is the map, byte for byte -----------------------------------
	var stream []byte
	for _, ch := range chunks {
		stream = append(stream, ch.Data...)
	}
	got, err := io.ReadAll(mustZlibReader(t, stream))
	if err != nil {
		t.Fatalf("inflate the reassembled grid: %v", err)
	}
	if len(got) != int(first.TotalLen) {
		t.Fatalf("inflated %d bytes, total_len promised %d", len(got), first.TotalLen)
	}

	want := loadServerGrid(t)
	if !bytes.Equal(got, want.Attrs()) {
		t.Fatalf("the grid the client received is not the grid the server is using "+
			"(%d bytes each, first difference at %d)", len(got), firstDiff(got, want.Attrs()))
	}

	// ---- 4. the landmarks the rest of the suite walks into ------------------
	// Byte equality already implies these. They are spelled out because they are
	// what the client's own smoke test asserts, and because a failure here names
	// the symptom -- "spawn is blocked" -- rather than an offset.
	at := func(tx, ty int) byte { return got[ty*int(first.Width)+tx] }
	if at(128, 128)&protocol.TileAttrBlocked != 0 {
		t.Error("the spawn point is blocked in the grid the client received")
	}
	if at(150, 128)&protocol.TileAttrBlocked == 0 {
		t.Error("the rock cluster is walkable in the grid the client received")
	}
	if at(128, 128)&protocol.TileAttrSafezone == 0 {
		t.Error("the spawn point is not marked safezone in the grid the client received")
	}
	if at(204, 100)&protocol.TileAttrWater == 0 {
		t.Error("the river is not marked water in the grid the client received")
	}
}

func mustZlibReader(t *testing.T, stream []byte) io.Reader {
	t.Helper()
	r, err := zlib.NewReader(bytes.NewReader(stream))
	if err != nil {
		t.Fatalf("open the compressed stream: %v", err)
	}
	return r
}

// loadServerGrid reads the same file the server booted from, so the comparison
// is against the map on disk rather than against a second copy of the
// generating logic.
func loadServerGrid(t *testing.T) *world.CollisionMap {
	t.Helper()
	path := filepath.Join(dataDir(t), "maps", "map01.grid")
	m, err := world.LoadCollisionMap(path)
	if err != nil {
		t.Fatalf("load %s: %v", path, err)
	}
	return m
}

func firstDiff(a, b []byte) int {
	for i := range a {
		if i >= len(b) || a[i] != b[i] {
			return i
		}
	}
	return len(a)
}
