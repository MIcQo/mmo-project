#!/usr/bin/env bash
# Assert every generated rig has the same skeleton, which is what lets one
# animation set drive all eight characters.
#
#   tools/meshy/compare_rigs.sh            # every meshy_output/*/rigged.glb
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
FILES=("$@")
if [ ${#FILES[@]} -eq 0 ]; then
  FILES=("$ROOT"/meshy_output/*/rigged.glb)
fi
python3 "$ROOT/tools/analyze_glb_clips.py" --json "${FILES[@]}" | python3 -c "
import json, sys
reps = json.load(sys.stdin)
base = reps[0]
bad = 0
for r in reps:
    same = r['joints'] == base['joints']
    print('%-28s %2d joints  %s' % (r['file'], r['joint_count'],
                                    'same as %s' % base['file'] if same else 'DIFFERS'))
    if not same:
        bad += 1
        print('   only here :', sorted(set(r['joints']) - set(base['joints'])))
        print('   missing   :', sorted(set(base['joints']) - set(r['joints'])))
sys.exit(1 if bad else 0)
"
