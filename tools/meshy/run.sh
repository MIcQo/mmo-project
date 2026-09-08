#!/usr/bin/env bash
# Thin wrapper around the meshy-3d-generation skill's CLI.
#
# The skill's script needs `requests`, which the system python refuses to
# install into (PEP 668). MESHY_PY points at a venv that has it; the default
# below matches the one `make meshy-venv` creates.
#
#   tools/meshy/run.sh <meshy_task.py subcommand and args...>
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
: "${MESHY_PY:=$ROOT/.venv-meshy/bin/python}"
CLI="$ROOT/.claude/skills/meshy-3d-generation/scripts/meshy_task.py"

if [ ! -x "$MESHY_PY" ]; then
  echo "meshy: no python at $MESHY_PY -- run 'make meshy-venv' or set MESHY_PY" >&2
  exit 1
fi
if [ -f "$ROOT/.env" ]; then
  set -a; . "$ROOT/.env"; set +a
fi
exec "$MESHY_PY" "$CLI" "$@"
