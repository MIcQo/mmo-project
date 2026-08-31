#!/usr/bin/env bash
# PostToolUse(Edit|Write|Bash): recompile both packet codecs when the schema changes.
#
# schema/packets.yaml is the single source of truth for
#   server/internal/protocol/packets_gen.go   (Go)
#   client/scripts/net/Packets.gd             (GDScript)
# Both generated files are committed. The drift check in `make test` only prints
# a note -- it never fails the build -- so without this hook a schema edit can
# reach the tests with the codecs still describing the old wire format.
set -uo pipefail

. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

hook_writes_path 'schema/packets\.yaml' || exit 0

root="${CLAUDE_PROJECT_DIR:-$(pwd)}"

if ! out=$(cd "$root" && make gen 2>&1); then
  printf 'make gen failed after the write to schema/packets.yaml:\n\n%s\n' "$out" >&2
  exit 2
fi

jq -n '{
  hookSpecificOutput: {
    hookEventName: "PostToolUse",
    additionalContext: "make gen was rerun automatically. server/internal/protocol/packets_gen.go and client/scripts/net/Packets.gd are now regenerated from schema/packets.yaml -- re-read either file before relying on its contents. A new packet still needs its Go handler in server/internal/game and its client call site wired by hand."
  }
}'
