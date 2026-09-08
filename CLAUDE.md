# CLAUDE.md

README.md covers the architecture, make targets, controls and acceptance test.
Read it once; this file only records what the README does not, and what a fresh
session tends to get wrong.

## Generated code

`schema/packets.yaml` is the single source of truth for the wire protocol. Two
files are compiled from it and both are committed:

- `server/internal/protocol/packets_gen.go`
- `client/scripts/net/Packets.gd`

**Never edit either file.** Edit the schema and run `make gen`. An edit to a
generated file is silently reverted the next time anything regenerates, and it
desynchronises the two codecs.

The drift check in `make test` only prints a note — it never fails the build —
so nothing downstream will catch a schema edit that was never compiled.

`packetgen` must learn a new scalar type **before** the schema uses it: the
`regen-packets.sh` hook reruns `make gen` on any write to `schema/packets.yaml`
and blocks on failure. A startup check now enforces that the Go and GDScript
scalar tables cover the same set of types, because only the Go table was
consulted by `checkField` and only the Go output is parse-checked — a type added
to one and not the other used to produce a compiling server and a `.gd` file of
empty substitutions read out of the nil map.

## Hooks are active

`.claude/settings.json` wires three hooks that fire on Edit, Write **and** Bash
(files here are often written with heredocs and `sed -i`, which a file-path-only
matcher would miss):

| Hook | Fires on | Effect |
|---|---|---|
| `block-generated-edit.sh` | write to either generated file | refuses the write, exit 2 |
| `regen-packets.sh` | write to `schema/packets.yaml` | reruns `make gen` |
| `check-assets.sh` | write to `client/scripts/EntityView.gd` | runs `tools/check_assets.py` (~2s) |

Reads of the generated files are allowed. A command that names a generated file
*and* contains a redirect is blocked even when it only reads — accepted false
positive. Work around it with the Write tool, or by assembling the path from
fragments.

## Player models are generated, not extracted

The eight player bodies (`client/assets/models/characters/{Warrior,Ninja,Sura,Shaman}_{M,F}.glb`,
appearance 0..7) are generated meshes on a generated rig, built by `tools/meshy/`
from Meshy text-to-3D plus its animation library. They replaced eight bodies
exported from Metin2 `.blend` files, which were Webzen/Ymir copyright.

`tools/blender/export_metin2.py` still exists and still works. **Do not run it
to put those assets back.** Nothing in the tree consumes its output any more,
and the extracted Metin2 diffuse maps that used to sit beside the `.glb` are
gone (they are still reachable in git history).

What a replacement model has to satisfy is written down in
`tools/meshy/README.md` -- every item on that list fails silently at runtime,
which is why `tools/check_assets.py` and `client/tools/verify_models.gd` both
exist. The rig is a fixed 24-bone humanoid, identical across all eight
characters, which is what lets one set of 23 animation clips drive all of them;
`tools/meshy/compare_rigs.sh` is the assertion that this stays true.

Clip *duration* is part of the contract, not decoration: `EntityView._play_once`
blocks locomotion for a one-shot's own length, so a replacement attack that is
half as long cuts the swing in half. `tools/analyze_glb_clips.py` prints what
any character `.glb` actually ships.

## Where commands run from

The Makefile is the reference. Go commands run from `server/`, not the repo
root (`cd server && go test ./internal/... ./cmd/...`). `tools/packetgen` is a
`package main` in the **same** module — there is one `go.mod`, at the repo root
— but it is run from its own directory and has its own `go fmt` target. The
server binary resolves its data directory by walking up looking for
`server/data`, because `make run`, `make migrate` and the e2e harness each
invoke it from a different working directory.

Prefer the make targets over hand-rolled equivalents: `make test`, `make e2e`,
`make loadtest`, `make gen`, `make check-assets`, `make client-test`.

`make seed` writes a `.grid` and a `.height` **per map** — `-grid-dir` and
`-height-dir`, not per-file flags. Maps are defined in `server/cmd/mapgen/maps.go`
and everything about one comes from that single struct, which is what keeps the
terrain an explanation of the collision rather than decoration near it. All of it
is gitignored derived data. A client with no heightmap falls back to flat ground;
a server with no grid will not boot, and the e2e harness says so.

Which maps *exist* comes from content, not from a list in `main`:
`world.LoadRegistry` builds a zone for every map id named in `spawns.yaml` and
`warps.yaml`. Adding a field map means adding spawns and a warp to reach it.

## Deferred work on the tick

`applyDamage` must not allocate or free a slab slot, and must not touch a
scratch buffer. It is reachable from inside `slab.Each` -- a mob's own swing
runs on the tick -- and `Slab.Each` forbids alloc and free from inside the walk;
`onAttack` iterates `z.idsBuf` while calling it, so re-running `targetsInReach`
there would overwrite entries the loop had not reached yet.

Work that needs either is queued on the zone and drained at the end of `tick()`,
beside `expireGroundItems` and `tickRespawns`. `pendingWaves` and
`pendingDespawns` (metin stones) are the pattern; both are reused with `[:0]`,
so a settled zone allocates nothing. Phase 5's AoE skills add a caller here.

## What a Go test cannot prove

Anything the Go server and the Godot client must agree on, where Go can
round-trip it alone, is not covered by a Go test. Compression was the worked
example: the server wrote raw deflate with `compress/flate`, every Go test
passed, and the client inflated it to zero bytes because Godot's
`COMPRESSION_DEFLATE` is zlib at windowBits 15. The server uses `compress/zlib`
now.

`make client-test` is where assertions of that shape go. It boots the real
client headless against a server it starts itself, so it exercises login,
character select and the world scene rather than constructing one by hand.

## Subagents

`.claude/agents/` holds two project-specific reviewers. Invoke them explicitly
after substantive changes:

- **zone-actor-reviewer** — concurrency and allocation invariants. Use after any
  change under `server/internal/{world,game,persist,net}`.
- **protocol-authority-reviewer** — untrusted client input. Use after adding or
  changing a c2s packet or its validation.

## Skills

- `/add-packet` — add a packet to the schema and wire both sides.
- `/add-content` — items, warps, maps, the level table and the class table.
- `/add-mob` — monsters, metin stones, drop tables, mob spawns.
- `/add-npc` — shops, teleporters, quest givers, skill teachers, NPC spawns.

The three content skills partition `server/data/protos/` between them on
purpose: a rule written down in two of them drifts, and `/add-content` had
already fallen behind the mob schema once. `quests.yaml`, `skills.yaml` and
`dungeons.yaml` are not covered by any of them yet — read
`gamedata.Set.validate()` first.

## The inventory grid has two halves

`schema/packets.yaml` carries `width` beside `height` on `InvSlot` and
`ItemAdd`, and both sides compute the rectangle an item occupies: the server in
`world.Entity.MarkGrid` / `CanFitItem`, the client in `ItemGrid.covered_cells`
(`client/scripts/ui/ItemGrid.gd`, shared by the bag and the safebox). A Go test
proves only the server's half. `smoke_test._check_item_grid` asserts the
client's against the same literals, because a disagreement draws a free cell the
server refuses and nothing anywhere reports it.

Three `InvSlot` senders exist — the login `Inventory`, `resendInventory`, and
the per-item `ItemAdd` sites. Two of them shipped without setting `Width`. When
adding a field to `InvSlot`, grep for **every** `protocol.InvSlot{` literal; the
compiler will not tell you, because a missing field is the zero value.

## Scope

Skills, quests, guilds, trade, party, chat, NPC shops, an equip UI, Lua
scripting, a GM web UI and multi-process sharding are deliberately out of scope.
Do not add them speculatively. The zone actor, content pipeline and packet
codegen are shaped so they land as additions later rather than rewrites.

README.md still lists TLS here, but the transport is no longer plaintext:
`server/internal/net/tls.go` builds the listener's TLS config, falling back to
an in-memory self-signed certificate so `make run` and the e2e harness need no
fixtures. There is deliberately **no switch to run the listener in the clear** —
passwords cross this socket, and a disable flag is how that regresses quietly.
