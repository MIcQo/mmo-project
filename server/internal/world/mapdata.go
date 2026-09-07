package world

import (
	"bytes"
	"compress/zlib"
	"fmt"

	"mmo/server/internal/protocol"
)

// MapChunkBytes is how much of the deflate stream rides in one MapData frame.
// The packet's fixed fields cost 12 bytes and the blob's own length prefix 2,
// so this leaves generous headroom under protocol.MaxFrameSize rather than
// sitting right against it -- the margin is what stops a later field added to
// MapData from silently pushing frames over the limit.
const MapChunkBytes = 4096

// MaxMapChunks bounds how many frames one grid may become. The connection's
// outbound queue holds 512 packets and the newcomer's Spawn burst shares it, so
// a grid that needed hundreds of frames would be a design problem to solve --
// a coarser grid, or a smarter encoding -- rather than something to discover as
// a disconnect under load. map01 deflates to a single chunk.
const MaxMapChunks = 64

// BuildMapChunks compresses a collision map's attribute bytes and splits them
// into ready-to-send packets.
//
// It is called once per zone, at construction, never per login: the grid is
// 262 KB for a 512x512 map and deflating it for each of 150 arriving clients
// would put a quarter-second of CPU on the zone goroutine for no gain. The
// packets it returns are immutable afterwards, which is what makes it safe for
// every connection to be handed the same pointers.
func BuildMapChunks(m *CollisionMap) ([]*protocol.MapData, error) {
	attrs := m.Attrs()
	if len(attrs) != m.Width*m.Height {
		return nil, fmt.Errorf("map %d: %d attribute bytes for a %dx%d grid",
			m.MapID, len(attrs), m.Width, m.Height)
	}

	// zlib, not raw deflate. Godot's PackedByteArray.decompress with
	// COMPRESSION_DEFLATE runs zlib at windowBits 15, which means it wants the
	// two-byte zlib header and the trailing adler32 -- handed a raw stream from
	// compress/flate it returns an empty array and no error the client can act
	// on. Nothing in Go notices the difference, so TestTheStreamIsZlibWrapped
	// and the Godot smoke test are what hold this decision in place.
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("map %d: compress: %w", m.MapID, err)
	}
	if _, err := zw.Write(attrs); err != nil {
		return nil, fmt.Errorf("map %d: compress: %w", m.MapID, err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("map %d: compress: %w", m.MapID, err)
	}
	compressed := buf.Bytes()

	// A zero-length grid would otherwise produce no packets at all, and a client
	// waiting for chunk_count frames would wait forever.
	count := (len(compressed) + MapChunkBytes - 1) / MapChunkBytes
	if count == 0 {
		count = 1
	}
	if count > MaxMapChunks {
		return nil, fmt.Errorf("map %d: grid needs %d chunks, the ceiling is %d",
			m.MapID, count, MaxMapChunks)
	}

	chunks := make([]*protocol.MapData, 0, count)
	for i := 0; i < count; i++ {
		lo := i * MapChunkBytes
		hi := min(lo+MapChunkBytes, len(compressed))
		chunks = append(chunks, &protocol.MapData{
			MapID:      uint16(m.MapID),
			Width:      uint16(m.Width),
			Height:     uint16(m.Height),
			Chunk:      uint16(i),
			ChunkCount: uint16(count),
			TotalLen:   uint32(len(attrs)),
			Data:       compressed[lo:hi],
		})
	}
	return chunks, nil
}
