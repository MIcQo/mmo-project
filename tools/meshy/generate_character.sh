#!/usr/bin/env bash
# Generate + texture + rig one player character with Meshy.
#
#   tools/meshy/generate_character.sh Warrior_M
#
# Reads the prompt for that slot from prompts.json, then runs
# text-to-3d preview -> refine -> rigging, leaving
#   meshy_output/<slot>/{refined.glb,rigged.glb,ids.env}
# `ids.env` records the task ids so a later animation run can reuse the rig
# without re-deriving anything. Re-running skips any stage already recorded.
#
# Animations are NOT generated here: the Meshy auto-rig is a fixed 24-bone
# humanoid, so one shared set of clips drives every character (see
# fetch_animations.sh, and README.md for the check that this stays true).
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
RUN="$ROOT/tools/meshy/run.sh"
NAME="${1:?usage: generate_character.sh <slot name, e.g. Warrior_M>}"
DIR="$ROOT/meshy_output/$NAME"
mkdir -p "$DIR"
ENV_FILE="$DIR/ids.env"
touch "$ENV_FILE"
# shellcheck disable=SC1090
. "$ENV_FILE"

prompt() {
  python3 - "$NAME" <<'PY'
import json, sys
d = json.load(open("tools/meshy/prompts.json"))
c = next(x for x in d["characters"] if x["file"] == sys.argv[1])
print(c["prompt"] + ", " + d["shared_suffix"])
PY
}

# Texturing guidance for the refine pass. The shared default deliberately names
# no colour family: an earlier version said "warm desaturated palette" and every
# character came back some shade of orange regardless of what its own prompt
# asked for. Colour belongs to the character, so a slot that needs holding to a
# specific one carries its own `texture_prompt`.
texture_prompt() {
  python3 - "$NAME" <<'PY'
import json, sys
d = json.load(open("tools/meshy/prompts.json"))
c = next(x for x in d["characters"] if x["file"] == sys.argv[1])
print(c.get("texture_prompt") or d["shared_texture_prompt"])
PY
}

record() { echo "$1=$2" >> "$ENV_FILE"; }

result() { python3 -c "import json,sys;print(json.load(open(sys.argv[1]))['result'][sys.argv[2]])" "$1" "$2"; }

if [ -z "${PREVIEW_ID:-}" ]; then
  P="$(cd "$ROOT" && prompt)"
  # /openapi/v2/text-to-3d answers an over-long prompt with a bare
  # `400 Bad Request` naming no field, so say it here instead. The documented
  # limit is 600 but the endpoint accepted 729 and rejected 870, so this guards
  # the observed ceiling rather than the documented one -- the prompts that
  # produced the shipped models are 596-729 and must keep working. What counts
  # is prompt + shared_suffix, so a slot can go over by its own text growing.
  if [ "${#P}" -gt 800 ]; then
    echo "meshy: $NAME prompt is ${#P} chars -- shorten prompts.json" >&2
    exit 1
  fi
  PAYLOAD=$(python3 -c "import json,sys;print(json.dumps({'mode':'preview','prompt':sys.argv[1],'ai_model':'latest','pose_mode':'t-pose','topology':'triangle','target_polycount':30000,'should_remesh':True}))" "$P")
  PREVIEW_ID=$("$RUN" create --endpoint /openapi/v2/text-to-3d --payload "$PAYLOAD" | tail -1)
  record PREVIEW_ID "$PREVIEW_ID"
  "$RUN" poll --endpoint /openapi/v2/text-to-3d --task-id "$PREVIEW_ID" --project-dir "$DIR" --timeout 900
fi

if [ -z "${REFINE_ID:-}" ]; then
  TP="$(cd "$ROOT" && texture_prompt)"
  PAYLOAD=$(python3 -c "import json,sys;print(json.dumps({'mode':'refine','preview_task_id':sys.argv[1],'ai_model':'latest','enable_pbr':False,'texture_resolution':'2k','remove_lighting':True,'texture_prompt':sys.argv[2]}))" "$PREVIEW_ID" "$TP")
  REFINE_ID=$("$RUN" create --endpoint /openapi/v2/text-to-3d --payload "$PAYLOAD" | tail -1)
  record REFINE_ID "$REFINE_ID"
  "$RUN" poll --endpoint /openapi/v2/text-to-3d --task-id "$REFINE_ID" --project-dir "$DIR" --timeout 900
  "$RUN" download --task-json "$DIR/task_$REFINE_ID.json" --format glb --output "$DIR/refined.glb"
fi

if [ -z "${RIG_ID:-}" ]; then
  RIG_ID=$("$RUN" create --endpoint /openapi/v1/rigging \
    --payload "{\"input_task_id\":\"$REFINE_ID\",\"character_height\":1.7}" | tail -1)
  record RIG_ID "$RIG_ID"
  "$RUN" poll --endpoint /openapi/v1/rigging --task-id "$RIG_ID" --project-dir "$DIR" --timeout 900
  "$RUN" download --url "$(result "$DIR/task_$RIG_ID.json" rigged_character_glb_url)" \
    --output "$DIR/rigged.glb"
fi

echo "GENERATED $NAME -> $DIR/rigged.glb"
