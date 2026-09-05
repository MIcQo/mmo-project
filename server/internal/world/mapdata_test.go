package world

import (
	"bytes"
	"compress/flate"
	"io"
	"testing"

	"mmo/server/internal/protocol"
)

// gridForTest builds a map with every attribute bit represented, so a chunking
// or compression bug cannot hide behind a grid that is all zeroes.
func gridForTest(t *testing.T, w, h int) *CollisionMap {
	t.Helper()
	m := NewCollisionMap(1, w, h, 1.0, 2, 2)
	for ty := range h {
		for tx := range w {
			switch {
			case tx == 0 || ty == 0 || tx == w-1 || ty == h-1:
				m.SetAttr(tx, ty, AttrBlocked)
			case tx == w/2:
				m.SetAttr(tx, ty, AttrBlocked|AttrWater)
			case tx < 4 && ty < 4:
				m.SetAttr(tx, ty, AttrSafezone)
			}
		}
	}
	return m
}

// incompressibleGrid fills a map with pseudo-random attribute bytes, which
// defeat deflate and force a multi-chunk stream. map01 compresses to a single
// chunk, so without this the split the wire format exists for is never
// exercised.
func incompressibleGrid(w, h int, seed uint32) *CollisionMap {
	m := NewCollisionMap(1, w, h, 1.0, 0, 0)
	state := seed
	for ty := range h {
		for tx := range w {
			state = state*1664525 + 1013904223
			m.SetAttr(tx, ty, byte(state>>24))
		}
	}
	return m
}

// inflateChunks is the client's half of the contract, in Go: concatenate every
// chunk in order and inflate once.
func inflateChunks(t *testing.T, chunks []*protocol.MapData) []byte {
	t.Helper()
	var stream []byte
	for i, c := range chunks {
		if int(c.Chunk) != i {
			t.Fatalf("chunk %d says it is chunk %d", i, c.Chunk)
		}
		if int(c.ChunkCount) != len(chunks) {
			t.Fatalf("chunk %d says there are %d chunks, there are %d", i, c.ChunkCount, len(chunks))
		}
		stream = append(stream, c.Data...)
	}
	out, err := io.ReadAll(flate.NewReader(bytes.NewReader(stream)))
	if err != nil {
		t.Fatalf("inflate: %v", err)
	}
	return out
}

func TestMapChunksRoundTrip(t *testing.T) {
	m := gridForTest(t, 64, 48)
	chunks, err := BuildMapChunks(m)
	if err != nil {
		t.Fatalf("BuildMapChunks: %v", err)
	}
	if len(chunks) == 0 {
		t.Fatal("no chunks")
	}

	got := inflateChunks(t, chunks)
	if !bytes.Equal(got, m.Attrs()) {
		t.Fatalf("the inflated grid differs from the map: %d bytes out, %d in", len(got), len(m.Attrs()))
	}

	// total_len is what the client passes to its decompressor, so it has to be
	// the uncompressed length and not the stream's.
	if int(chunks[0].TotalLen) != m.Width*m.Height {
		t.Fatalf("total_len is %d, want width*height = %d", chunks[0].TotalLen, m.Width*m.Height)
	}
	if int(chunks[0].Width) != m.Width || int(chunks[0].Height) != m.Height {
		t.Fatalf("chunk dims %dx%d, map is %dx%d", chunks[0].Width, chunks[0].Height, m.Width, m.Height)
	}
}

// A grid larger than one chunk is the case the wire format exists for, and
// map01 does not currently exercise it -- it deflates to well under 4 KB. This
// builds one that cannot compress, so the split is real.
func TestAGridTooLargeForOneFrameIsChunked(t *testing.T) {
	m := incompressibleGrid(256, 256, 1)
	chunks, err := BuildMapChunks(m)
	if err != nil {
		t.Fatalf("BuildMapChunks: %v", err)
	}
	if len(chunks) < 2 {
		t.Fatalf("an incompressible 64 KB grid produced %d chunk(s); the split is not being exercised", len(chunks))
	}
	if !bytes.Equal(inflateChunks(t, chunks), m.Attrs()) {
		t.Fatal("a multi-chunk grid did not reassemble")
	}
}

// Every chunk has to fit in a frame, or the grid is unsendable and the failure
// only shows up as a refused frame at login.
func TestEveryMapChunkFitsInAFrame(t *testing.T) {
	m := incompressibleGrid(256, 256, 7)
	chunks, err := BuildMapChunks(m)
	if err != nil {
		t.Fatalf("BuildMapChunks: %v", err)
	}
	w := protocol.NewWriter(protocol.MaxFrameSize + protocol.HeaderSize)
	for i, c := range chunks {
		if _, err := protocol.EncodeFrame(w, c); err != nil {
			t.Fatalf("chunk %d does not fit in a frame: %v", i, err)
		}
	}
}

// The packed chunks are a snapshot. Editing the map afterwards must not reach
// through into frames that have already been built and, in a running zone,
// already been sent -- an aliased slice would rewrite history for clients that
// received the old bytes.
func TestPackedChunksDoNotAliasTheLiveMap(t *testing.T) {
	m := gridForTest(t, 32, 32)
	chunks, err := BuildMapChunks(m)
	if err != nil {
		t.Fatalf("BuildMapChunks: %v", err)
	}
	packed := inflateChunks(t, chunks)

	// A post-boot edit of the kind that would desynchronise a running zone.
	m.SetAttr(5, 5, AttrBlocked)

	if !bytes.Equal(inflateChunks(t, chunks), packed) {
		t.Fatal("editing the collision map changed chunks that were already packed")
	}
	if m.AttrAt(5, 5)&AttrBlocked == 0 {
		t.Fatal("SetAttr did not take effect, so this test proved nothing")
	}
}
