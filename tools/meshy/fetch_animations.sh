#!/usr/bin/env bash
# Generate the client's 23 animation clips from the Meshy animation library.
#
#   tools/meshy/fetch_animations.sh Warrior_M
#
# Runs one animation task per entry in clip_map.json against that character's
# rig, and saves each result as meshy_output/<slot>/anim/<ClipName>.glb --
# the layout assemble_character.py expects.
#
# This only has to run for ONE character. The Meshy auto-rig is a fixed 24-bone
# humanoid with identical bone names and ordering across characters (verified
# by compare_rigs.sh), so every other slot is assembled from this same anim
# directory, with assemble_character.py rescaling root translation for the
# target's hip height.
#
# Already-downloaded clips are skipped, so a re-run after a failure costs
# nothing.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
RUN="$ROOT/tools/meshy/run.sh"
NAME="${1:?usage: fetch_animations.sh <slot name>}"
DIR="$ROOT/meshy_output/$NAME"
[ -f "$DIR/ids.env" ] || { echo "no $DIR/ids.env -- run generate_character.sh first" >&2; exit 1; }
# shellcheck disable=SC1090
. "$DIR/ids.env"
: "${RIG_ID:?no RIG_ID in $DIR/ids.env}"
mkdir -p "$DIR/anim"

python3 -c "
import json
for c in json.load(open('$ROOT/tools/meshy/clip_map.json'))['clips']:
    print(c['name'], c['action_id'])
" | while read -r CLIP ACTION; do
  OUT="$DIR/anim/$CLIP.glb"
  if [ -s "$OUT" ]; then echo "have $CLIP"; continue; fi
  echo "=== $CLIP (action $ACTION)"
  ID=$("$RUN" create --endpoint /openapi/v1/animations \
        --payload "{\"rig_task_id\":\"$RIG_ID\",\"action_id\":$ACTION}" | tail -1)
  "$RUN" poll --endpoint /openapi/v1/animations --task-id "$ID" --project-dir "$DIR/anim" --timeout 900
  URL=$(python3 -c "import json;print(json.load(open('$DIR/anim/task_$ID.json'))['result']['animation_glb_url'])")
  "$RUN" download --url "$URL" --output "$OUT"
done

echo "ANIMATIONS $NAME: $(ls "$DIR/anim"/*.glb | wc -l | tr -d ' ') clips in $DIR/anim"
