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


# Idles that every rig ships (KayKit + Metin2). Every other idle, and every
# per-weapon walk/run, is a Metin2-player-only clip that the client falls back
# out of, so it is only required where it appears at all.
GENERIC_IDLES = {"Idle", "Unarmed_Idle", "2H_Melee_Idle", "1H_Ranged_Aiming"}


def referenced_names(source):
    """Split the animation names EntityView.gd asks for into two tiers.

    `always` -- must be in every model: the ANIM_* constants, every attack, and
    the idles shared by all rigs. `weapon` -- the per-weapon walk/run and the
    sword/dagger/staff idles that only the Metin2 bodies carry; a model that has
    any of them must have all of them, a model with none is fine.
    """
    constants = dict(re.findall(r'^const (ANIM_\w+) := "([^"]+)"', source, re.M))
    always = set(constants.values())
    always |= set(re.findall(r'"attack":\s*"([^"]+)"', source))
    # _locomotion_clip / _play_locomotion fall back to "Idle" by name for every
    # rig, so it is required even though it is no longer an ANIMATIONS value.
    always.add("Idle")

    weapon = set()
    for role in ("idle", "walk", "run"):
        for name in re.findall(r'"%s":\s*"([^"]+)"' % role, source):
            if role == "idle" and name in GENERIC_IDLES:
                always.add(name)
            else:
                weapon.add(name)
    return {n for n in always if n}, {n for n in weapon if n}


def main():
    always, weapon = referenced_names(open(VIEW).read())
    models = sorted(p for pattern in MODEL_GLOBS for p in glob.glob(pattern))
    if not models:
        raise SystemExit("check_animations: no models found -- were the assets downloaded?")

    print(f"checking {len(always)} always + {len(weapon)} per-weapon animation "
          f"names against {len(models)} models")
    failures = 0
    for path in models:
        have = glb_animation_names(path)
        missing = sorted(n for n in always if n not in have)
        present_weapon = weapon & have
        partial = sorted(weapon - have) if present_weapon and present_weapon != weapon else []
        if missing or partial:
            failures += 1
            bits = []
            if missing:
                bits.append("missing: " + ", ".join(missing))
            if partial:
                bits.append("incomplete weapon set, missing: " + ", ".join(partial))
            print(f"  FAIL {os.path.basename(path):24} {'; '.join(bits)}")
        else:
            tag = "full weapon set" if present_weapon else "generic only"
            print(f"  ok   {os.path.basename(path):24} {tag}")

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
