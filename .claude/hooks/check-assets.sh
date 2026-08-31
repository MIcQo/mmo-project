#!/usr/bin/env bash
# PostToolUse(Edit|Write|Bash): audit animation clip names after EntityView.gd changes.
#
# EntityView.gd picks animations by weapon type from a table of string names.
# A typo there fails silently at runtime -- the character just stands still --
# so run the clip-name audit against every character and mob GLB immediately.
set -uo pipefail

. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

hook_writes_path 'EntityView\.gd' || exit 0

root="${CLAUDE_PROJECT_DIR:-$(pwd)}"

if ! out=$(cd "$root" && python3 tools/check_assets.py 2>&1); then
  printf 'tools/check_assets.py failed after the write to EntityView.gd.\n\nAn animation name in the table is missing from at least one model, or the\nbody-part rule would hide part of a character. Neither raises at runtime -- the\naffected character simply never plays the clip, or renders incomplete.\n\n%s\n' "$out" >&2
  exit 2
fi
