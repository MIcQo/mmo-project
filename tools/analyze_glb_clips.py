#!/usr/bin/env python3
"""Dump the animation contract of a character .glb: clip timings and rig shape.

The client picks clips by name (EntityView.ANIMATIONS) but *depends on their
duration*: `_play_once` holds an attack for the clip's own length, so a
replacement clip that is half as long cuts the swing in half. Any rebuild of
these models therefore has to match names AND timing, and this script is what
says what the timing currently is.

Reads only the glTF JSON chunk -- no Blender, no mesh data.

    python3 tools/analyze_glb_clips.py                  # every character glb
    python3 tools/analyze_glb_clips.py path/to/x.glb    # one file
    python3 tools/analyze_glb_clips.py --json           # machine-readable
"""
import glob
import json
import os
import struct
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DEFAULT_GLOB = os.path.join(ROOT, "client", "assets", "models", "characters", "*.glb")


def gltf_json(path):
    with open(path, "rb") as f:
        magic, _version, _length = struct.unpack("<III", f.read(12))
        if magic != 0x46546C67:
            raise ValueError(f"{path} is not a binary glTF")
        chunk_len, _chunk_type = struct.unpack("<II", f.read(8))
        return json.loads(f.read(chunk_len))


def clip_table(doc):
    """clip name -> {duration, keys, channels, translated}.

    Duration comes from the input accessor's `max` -- glTF requires min/max on
    animation sampler inputs, so this needs no buffer read. `translated` flags
    a clip that animates a node's translation, i.e. one that moves the rig in
    space rather than only rotating bones.
    """
    accessors = doc.get("accessors", [])
    out = {}
    for anim in doc.get("animations", []):
        samplers = anim.get("samplers", [])
        dur = 0.0
        keys = 0
        for s in samplers:
            acc = accessors[s["input"]]
            mx = acc.get("max")
            if mx:
                dur = max(dur, float(mx[0]))
            keys = max(keys, int(acc.get("count", 0)))
        paths = {c["target"].get("path") for c in anim.get("channels", [])}
        out[anim.get("name", "?")] = {
            "duration": round(dur, 3),
            "keys": keys,
            "channels": len(anim.get("channels", [])),
            "paths": sorted(paths),
        }
    return out


def rig_summary(doc):
    nodes = doc.get("nodes", [])
    skins = doc.get("skins", [])
    joints = []
    for sk in skins:
        joints = [nodes[j].get("name", "?") for j in sk.get("joints", [])]
        break
    meshes = [n.get("name", "") for n in nodes if "mesh" in n]
    return {"joints": joints, "joint_count": len(joints), "mesh_nodes": meshes}


def analyze(path):
    doc = gltf_json(path)
    # Two-component label: every character's rig is `<slot>/rigged.glb`, so a
    # basename alone would print the same name for all eight.
    parent = os.path.basename(os.path.dirname(path))
    d = {"file": os.path.join(parent, os.path.basename(path)) if parent
         else os.path.basename(path)}
    d.update(rig_summary(doc))
    d["clips"] = clip_table(doc)
    return d


def main(argv):
    as_json = "--json" in argv
    args = [a for a in argv if not a.startswith("--")]
    paths = args or sorted(glob.glob(DEFAULT_GLOB))
    reports = [analyze(p) for p in paths]

    if as_json:
        json.dump(reports, sys.stdout, indent=2)
        print()
        return 0

    for r in reports:
        print(f"== {r['file']}  {r['joint_count']} joints, "
              f"{len(r['clips'])} clips")
        print(f"   meshes: {', '.join(r['mesh_nodes']) or '(none)'}")
        for name in sorted(r["clips"]):
            c = r["clips"][name]
            moves = "+T" if "translation" in c["paths"] else "  "
            print(f"   {name:<34} {c['duration']:>6.3f}s "
                  f"{c['keys']:>4} keys {c['channels']:>4} ch {moves}")
        print()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
