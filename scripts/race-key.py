#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Identify the input key of every workspace group and root shard of a commit."""

import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys


ROOT = Path(__file__).resolve().parent.parent
GO_ENV = ("GOVERSION", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "CGO_ENABLED", "GOFLAGS",
          "GOEXPERIMENT", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS", "CC", "CXX")


def without_build_parallelism(goflags):
    """GOFLAGS without -p: how many packages go builds at once changes no output, and the runners' thread share sets
    it per runner, so setup and a leg on another runner would otherwise never agree on a key."""
    words, out, skip = (goflags or "").split(), [], False
    for w in words:
        if skip:
            skip = False
        elif w == "-p":
            skip = True
        elif not w.startswith("-p="):
            out.append(w)
    return " ".join(out)


def plan(tree, spec, toolchain):
    """All groups read the full tree until an executable audit bounds their runtime reads."""
    if not tree or not spec["groups"] or not spec["root_shards"]:
        raise ValueError("empty tree or race matrix")
    if "GOFLAGS" in toolchain:
        toolchain = dict(toolchain, GOFLAGS=without_build_parallelism(toolchain["GOFLAGS"]))
    keys = {}
    for root, entries in ((False, spec["groups"]), (True, spec["root_shards"])):
        for entry in entries:
            for shard in (entry.get("shards") or [None]):
                group = entry["name"]
                name = group + ("#" + shard["name"] if shard is not None else "")
                if name in keys:
                    raise ValueError(f"duplicate race group {name}")
                # Paths, modes and bytes of all source, deployment scripts, runtime
                # fixtures and console-generation inputs are bound by the Git tree.
                payload = ["race-input-v1", tree, toolchain, root, name]
                encoded = json.dumps(payload, sort_keys=True, separators=(",", ":")).encode()
                keys[name] = {"key": hashlib.sha256(encoded).hexdigest(), "root": root,
                              "cloud": not root and group == spec["cloud_task_group"],
                              "minutes": (shard or entry).get("minutes_est", spec["step_ceiling_minutes"])}
    return keys


def current():
    # The runner installs the bundle authenticated by setup under this path.
    # Outside it the race command must see the committed source tree.
    changed = subprocess.check_output(["git", "status", "--porcelain", "--untracked-files=all",
                                       "--", ".", ":(exclude)core/internal/webui/dist"], cwd=ROOT)
    if changed:
        # Named, so a red setup says which step left which file behind.
        raise ValueError("race input checkout contains changes outside the captured console:\n"
                         + changed.decode(errors="replace").rstrip())
    tree = subprocess.check_output(["git", "rev-parse", "HEAD^{tree}"], cwd=ROOT, text=True).strip()
    spec = json.loads((ROOT / "scripts/race-groups.json").read_text())
    # A group the Community export withholds whole has no job there: the same rule as race-groups.sh `groups`.
    # Loaded without writing its bytecode: this checkout is the input the key hashes, and a tree without a
    # .gitignore for __pycache__ would read as changed on the next call.
    sys.dont_write_bytecode = True
    helper = importlib.util.spec_from_file_location("test_name_shard", ROOT / "scripts/lib/test_name_shard.py")
    shard_lib = importlib.util.module_from_spec(helper)
    helper.loader.exec_module(shard_lib)
    gone = shard_lib.withheld_groups(spec, ROOT)
    spec["groups"] = [group for group in spec["groups"] if group["name"] not in gone]
    go = json.loads(subprocess.check_output(["go", "env", "-json", *GO_ENV], cwd=ROOT))
    return plan(tree, spec, go)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--verify-group")
    args = parser.parse_args()
    keys = current()
    if args.verify_group:
        if keys[args.verify_group]["key"] != os.environ["EXPECTED_RACE_KEY"]:
            raise SystemExit("group's checkout or Go inputs differ from setup")
    else:
        print(json.dumps(keys, sort_keys=True))
