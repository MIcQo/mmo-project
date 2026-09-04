---
name: add-packet
description: Add a packet to schema/packets.yaml and wire both sides — regenerate the codecs, add the Go handler and zone command, add the client signal and dispatch arm. Use when adding or changing anything on the wire protocol between the Go server and the Godot client.
---

# Adding a packet

`make gen` writes the codecs. It does **not** write handlers. Everything that
makes a packet actually do something is manual, and every missed step fails
silently rather than failing to build.

## 1. Schema

Add the packet to `schema/packets.yaml`. Pick an unused opcode; the existing
grouping is `0x01xx` account/character, then in-world ranges — follow the
neighbours rather than appending at the end.

```yaml
  - {name: MyPacket, opcode: 0x0nnn, dir: c2s, fields: [
      {name: some_id, type: u32},
      {name: flag, type: bool}]}
```

Scalars: `u8 u16 u32 u64 i16 i32 i64 f32 bool string`. `array: <StructName>` is
a u16-length-prefixed list of a struct declared under `structs:`. Nested arrays
are rejected by the generator.

Do not hand-check for opcode collisions or a bad `dir` — `packetgen.validate()`
already fails the build on both.

### Enums

A `u8` field whose values have names gets an enum, declared once at the top of
the schema and referenced from the field:

```yaml
enums:
  - {name: RespawnType, values: [{name: here, value: 0}, {name: town, value: 1}]}

  - {name: RespawnReq, opcode: 0x010A, dir: c2s, fields: [
      {name: type, type: u8, enum: RespawnType}]}
```

Nothing changes on the wire. Go gets `protocol.RespawnTypeHere` /
`protocol.RespawnTypeTown` and a `protocol.RespawnTypeName` map whose
membership is the validity check for a value that arrived off the wire;
GDScript gets `Packets.RESPAWN_TYPE_HERE` / `Packets.RESPAWN_TYPE_TOWN`. Enum
names are CamelCase, value names snake_case; the generator refuses duplicates,
an `enum:` on a non-`u8` field, and a reference to an undeclared enum.

## 2. Regenerate

A PostToolUse hook runs `make gen` automatically when the schema is written.
If you need it by hand:

```bash
make gen
```

Both `server/internal/protocol/packets_gen.go` and
`client/scripts/net/Packets.gd` are regenerated. Re-read them if you need to see
the emitted names; never edit them (a hook refuses the write).

Generated names: Go gets `protocol.MyPacket` with fields in Go casing and
initialisms capitalised (`ground_id` → `GroundID`, `some_id` → `SomeID`).
GDScript gets `class MyPacket extends RefCounted` with the field names
unchanged (`pkt.some_id`), plus the opcode constant `Packets.OP_MY_PACKET`.

## 3. Server side

**For a c2s packet**, add a case to the type switch in `Server.OnPacket`
(`server/internal/game/game.go`):

- If it is handled *before* the player is in the world (account, character
  select), write a `handleX` method. Gate it on `sess.phase` first — every
  existing handler does, and a handler that assumes an account or a selected
  character must reject the case where there is none.
- If it is an **in-world** packet, do not touch world state here. Define a
  command type in `server/internal/world/zone.go`:

  ```go
  type CmdMyThing struct {
      ConnID uint64
      SomeID uint32
  }
  ```

  add a case for it in `Zone.handleCmd`, and route the packet through
  `forward()`:

  ```go
  case *protocol.MyPacket:
      s.forward(c, sess, world.CmdMyThing{ConnID: c.ID, SomeID: pkt.SomeID})
  ```

  `forward()` enforces `phase == phaseInWorld` and closes the connection when
  the mailbox is full. Do not reach into `s.zones` directly.

**For an s2c packet**, send it with `c.Send(&protocol.MyPacket{...})` from the
session layer, or from the zone via the existing broadcast helpers
(`broadcastAround`, `broadcastToCells`, `sendVisible`). Broadcasts encode once
and share the frame — do not encode per observer.

Treat every c2s field as attacker-controlled. Bound it, or recompute it from
server state. An id that names player-owned data must be looked up with the
owning account or character id in the query, the way `db.LoadCharacter` does.
A field that carries an enum is validated with `_, ok := protocol.XName[v]`
(or a `switch` with a refusing `default`) before it selects anything — see
`onAllocStatPoint` and `onRespawnReq` in `server/internal/world/zone_combat.go`.

## 4. Client side

Three edits in `client/scripts/net/NetClient.gd` and the consuming scene. Miss
any one and nothing reports it:

1. Declare the signal:
   ```gdscript
   signal my_thing_happened(pkt)
   ```
2. Emit it from `_dispatch`:
   ```gdscript
   Packets.OP_MY_PACKET:
       my_thing_happened.emit(pkt)
   ```
3. Connect it, normally in `World.gd._ready`:
   ```gdscript
   Net.my_thing_happened.connect(_on_my_thing_happened)
   ```

For a c2s packet, build and send:

```gdscript
var pkt := Packets.MyPacket.new()
pkt.some_id = target_id
Net.send(pkt)
```

`Net` is the autoload singleton; `Net.send` handles framing. Frames over
`MAX_FRAME_SIZE` (8192) are refused on both ends.

## 5. Verify

```bash
make test
```

Then `make e2e` if the packet touches the login → move → kill → loot → restart
spine. The e2e harness reuses `internal/protocol`, so it exercises the real
codec.

Run the **protocol-authority-reviewer** subagent on any new c2s packet before
calling it done.

## Checklist

- [ ] Schema entry, opcode in the right range, correct `dir`
- [ ] `make gen` ran; generated files not hand-edited
- [ ] c2s: case in `OnPacket`; in-world ones go through `forward()` with a `Cmd`
- [ ] c2s: `Cmd` type plus a case in `Zone.handleCmd`
- [ ] c2s: every field bounded or recomputed; ownership checked in the query
- [ ] c2s: an enum field is checked against `protocol.<Enum>Name` before use
- [ ] s2c: signal declared, `_dispatch` arm added, `connect` wired
- [ ] `make test` passes
- [ ] protocol-authority-reviewer run
