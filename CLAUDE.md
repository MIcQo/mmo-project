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

## Where commands run from

The Makefile is the reference. Go commands run from `server/`, not the repo
root (`cd server && go test ./internal/... ./cmd/...`). `tools/packetgen` is a
separate module directory with its own `go fmt` target. The server binary
resolves its data directory by walking up looking for `server/data`, because
`make run`, `make migrate` and the e2e harness each invoke it from a different
working directory.

Prefer the make targets over hand-rolled equivalents: `make test`, `make e2e`,
`make loadtest`, `make gen`, `make check-assets`.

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

## Subagents

`.claude/agents/` holds two project-specific reviewers. Invoke them explicitly
after substantive changes:

- **zone-actor-reviewer** — concurrency and allocation invariants. Use after any
  change under `server/internal/{world,game,persist,net}`.
- **protocol-authority-reviewer** — untrusted client input. Use after adding or
  changing a c2s packet or its validation.

## Skills

- `/add-packet` — add a packet to the schema and wire both sides.
- `/add-content` — add or change items, mobs, drop tables and spawns.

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
