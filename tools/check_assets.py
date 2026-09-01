#!/usr/bin/env python3
"""Verify every animation name the client asks for exists in every model.

The client picks animations by weapon type from a table of string names. A typo
there fails silently at runtime -- the character just keeps standing there --
so this check reads the names straight out of EntityView.gd and confirms each
one is present in every character and mob GLB.

Run via `make check-assets`.
"""
import glob
import json
import os
import re
import struct
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
VIEW = os.path.join(ROOT, "client", "scripts", "EntityView.gd")
MODEL_GLOBS = [
    os.path.join(ROOT, "client", "assets", "models", "characters", "*.glb"),
    os.path.join(ROOT, "client", "assets", "models", "mobs", "*.glb"),
]


def glb_animation_names(path):
    """Read just the JSON chunk of a .glb and return its animation names."""
    with open(path, "rb") as f:
        magic, _version, _length = struct.unpack("<III", f.read(12))
        if magic != 0x46546C67:
            raise ValueError(f"{path} is not a binary glTF")
        chunk_len, _chunk_type = struct.unpack("<II", f.read(8))
        doc = json.loads(f.read(chunk_len))
    return {a.get("name") for a in doc.get("animations", [])}


def body_part_suffixes(source):
    block = re.search(r"const BODY_PART_SUFFIXES := \[(.*?)\]", source, re.S)
    if not block:
        raise SystemExit("check_assets: BODY_PART_SUFFIXES not found in EntityView.gd")
    return re.findall(r'"([^"]+)"', block.group(1))


def glb_mesh_node_names(path):
    with open(path, "rb") as f:
        struct.unpack("<III", f.read(12))
        chunk_len, _ = struct.unpack("<II", f.read(8))
        doc = json.loads(f.read(chunk_len))
    return [n.get("name", "") for n in doc.get("nodes", []) if "mesh" in n]


def referenced_names(source):
    """Collect animation names from EntityView.gd.

    Two shapes matter: the per-weapon ANIMATIONS table, and the ANIM_* string
    constants. The `looping` list holds constant *references*, not literals, so
    it is resolved through the constants rather than scraped for quotes.
    """
    constants = dict(re.findall(r'^const (ANIM_\w+) := "([^"]+)"', source, re.M))
    names = set(constants.values())
    names |= set(re.findall(r'"(?:idle|attack)":\s*"([^"]+)"', source))

    looping = re.search(r"var looping := \[([^\]]+)\]", source)
    if looping:
        for token in looping.group(1).split(","):
            token = token.strip()
            if token.startswith('"'):
                names.add(token.strip('"'))
            elif token in constants:
                names.add(constants[token])
            elif token:
                raise SystemExit(f"check_animations: unresolved token {token!r} in `looping`")
    return {n for n in names if n}


def main():
    names = referenced_names(open(VIEW).read())
    models = sorted(p for pattern in MODEL_GLOBS for p in glob.glob(pattern))
    if not models:
        raise SystemExit("check_animations: no models found -- were the assets downloaded?")

    print(f"checking {len(names)} animation names against {len(models)} models")
    failures = 0
    for path in models:
        missing = sorted(n for n in names if n not in glb_animation_names(path))
        if missing:
            failures += 1
            print(f"  FAIL {os.path.basename(path):24} missing: {', '.join(missing)}")
        else:
            print(f"  ok   {os.path.basename(path)}")

    if failures:
        print(f"\n{failures} model(s) are missing animations the client asks for")
        return 1
    print("all referenced animations are present in every model")

    # The client hides every mesh that is not a body part, so that a model's
    # built-in staff or shield cannot render alongside the server-chosen weapon.
    # KayKit rigs carry such props and split the body into ~8 parts; the
    # exported Metin2 bodies carry no props and are 3-4 parts. So: if a model
    # has props to hide, the suffix list must still keep a full body (>= 6
    # parts); if it hides nothing, the character renders whole regardless and
    # only needs at least one kept mesh.
    suffixes = body_part_suffixes(open(VIEW).read())
    print(f"\nchecking the body-part rule ({len(suffixes)} suffixes)")
    for path in models:
        meshes = glb_mesh_node_names(path)
        kept = [m for m in meshes if any(m.endswith(s) for s in suffixes)]
        hidden = [m for m in meshes if m not in kept]
        floor = 6 if hidden else 1
        if len(kept) < floor:
            failures += 1
            print(f"  FAIL {os.path.basename(path):24} only {len(kept)} body meshes kept: {kept}")
        else:
            note = f"hides {len(hidden)}" if hidden else "no props"
            print(f"  ok   {os.path.basename(path):24} keeps {len(kept)} body meshes, {note}")

    if failures:
        print("\nthe body-part rule would hide part of a character")
        return 1
    print("\nassets are consistent with what the client expects")
    return 0


if __name__ == "__main__":
    sys.exit(main())
