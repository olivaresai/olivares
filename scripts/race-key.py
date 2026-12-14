#!/usr/bin/env python3
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
"""Identify the input key of every workspace group and root shard of a commit.

race-input-v2: a group's key binds what its race job compiles, embeds, loads and runs, and nothing else:

- the committed files of every local package its tests reach (`go list -deps -test`), each package owning its
  directory down to the next package or module, so testdata, fixtures and embedded files count;
- for a group that reaches the embedded console, what the race workflow's console build reads: every committed file
  under web/ (Tailwind scans the whole directory for class names, Vite imports web/scripts, pnpm applies web/patches),
  the files outside it the build opens, the scripts that build and capture it and the `build:web` definition with the
  Taskfile's top-level settings (the bundle is generated, never committed);
- go.work, go.work.sum and the go.mod and go.sum of every module the group reaches;
- the module every package outside the repository that the group's tests reach builds from, as the build resolves
  it (path, version, replacement and checksum): in a workspace Go selects one version of each module for every
  module (the highest any workspace go.mod requires), so a requirement raised in a go.mod the group never reaches
  still changes what the group compiles, and it changes this key;
- the race harness: race-full.yml, race-groups.json, the scripts that pick and run the tests, the SQL that provisions
  the PostgreSQL roles they run as and the pinned go-task installer;
- the runtime inputs race-groups.json declares for the group: the repository files outside its package directories
  that product code loads or acts on while its tests run (confinement profiles, service units, fixtures fed to the
  product, programs tests run against it). An input may name the file whose presence makes a test read it (`with`:
  the test file, or the script a test skips without): it is then an input exactly where that file is in the tree, so a
  tree that withholds both (the Community export) still plans;
- a committed symbolic link by its target as well as its text: a test that opens the link reads the target;
- the root's measured test seconds (root_seconds), which decide the tests of each root shard;
- the Go toolchain and the environment that changes what it compiles (GOFIPS140 selects the cryptographic module)
  or how the race runtime and the standard library behave (GODEBUG, GORACE).

scripts/test-race-key.py traces the commands race-full.yml runs, and what they open, and fails on any repository file
they read that no key binds.

Every path the key names must be in the tree: one that is not (a file moved without its declaration) ends the
plan with «COULD NOT LOOK» and exit 2, naming it, since a key computed without it would bind nothing there. Only the
Community export may lack what race-groups.sh lets it lack there: the root seconds and the cloud control plane, and an
input whose reader (`with`) it withholds too.

A commit that changes none of them (README, CHANGELOG, docs, release and check scripts, other workflows) changes no
key, so the race ledger's verified rows still cover it; a change to any of them changes the key of every group that
reaches it, and only of those.
"""

import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys


ROOT = Path(__file__).resolve().parent.parent
SCHEMA = "race-input-v2"
GO_ENV = ("GOVERSION", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "CGO_ENABLED", "GOFLAGS",
          "GOEXPERIMENT", "CGO_CFLAGS", "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS", "CC", "CXX",
          "GOFIPS140", "GODEBUG")
# Read by the race test binaries when they run, not by `go env`: the race detector's options.
RUN_ENV = ("GORACE",)
# What decides which tests a race job runs, how, and how its key is computed: every key binds these.
HARNESS = (".github/workflows/race-full.yml", "scripts/race-key.py", "scripts/race-groups.json",
           "scripts/race-groups.sh", "scripts/lib/test_name_shard.py", "scripts/pr-suite-shards.sh",
           "scripts/with-pg-env.sh", "scripts/cpu-quota.sh", "scripts/pg-test-env.sh", "scripts/ci-engine-binary.sh",
           "scripts/ci-session-boundary.sh", "deploy/postgres/01-app-role.sql", ".node-version",
           ".github/actions/olivares-tool-cache/action.yml", ".github/actions/olivares-tool-cache/install.sh")
WORKSPACE = ("go.work", "go.work.sum")
# The package whose embed is generated: the race jobs embed the console built from these inputs
# (scripts/build-web.sh, digested by scripts/web-bundle-source-digest.sh), never the committed placeholder.
CONSOLE_PACKAGE_DIR = "core/internal/webui"
CONSOLE_TOOLCHAIN = ("scripts/build-web.sh", "scripts/web-bundle-source-digest.sh",
                     "scripts/check-web-bundle-freshness.sh", "scripts/lib/git-env.sh",
                     "scripts/capture-web-generation.py")
# Root files the build reads when they exist: pnpm reads the root's package files once a pnpm-workspace.yaml makes the
# root a workspace, task reads .taskrc.yml, and Tailwind skips the files .gitignore names when it scans for classes.
CONSOLE_OPTIONAL = (".npmrc", ".taskrc.yml", "package.json", "pnpm-lock.yaml", "pnpm-workspace.yaml", ".gitignore")
# The console build's own directory, whole. The source digest selects the bundle's sources, but the build reads more:
# Tailwind scans every file under web/ for class names (tests, end-to-end specs and docs included; web/src/index.css
# names the one directory it excludes), vite.config.ts imports web/scripts and pnpm applies web/patches.
CONSOLE_TREES = ("web",)
# capture-web-generation.py builds the console with `task build:web`.
CONSOLE_TASKS = ("build:web",)
# The marker race-groups.sh reads: only the exported snapshot carries it, and only there may the root seconds be absent.
EXPORT_MARKER = ".olivares-public-export"
# export-closure: absent-by-design .github/ci/race-groups-private.json — development-only cloud runtime inputs; withheld from the Community export
PRIVATE_SPEC = ".github/ci/race-groups-private.json"


def load_spec(root=ROOT):
    spec = json.loads((root / "scripts/race-groups.json").read_text())
    private_path = root / PRIVATE_SPEC
    if private_path.is_file():
        extra = json.loads(private_path.read_text())
        cloud_inputs = list(spec.get("cloud_runtime_inputs", []))
        for item in extra.get("cloud_runtime_inputs", []):
            if item not in cloud_inputs:
                cloud_inputs.append(item)
        spec["cloud_runtime_inputs"] = cloud_inputs
    elif not (root / EXPORT_MARKER).is_file():
        cloud_dir = spec.get("cloud_module_dir")
        if cloud_dir and (root / cloud_dir / "go.mod").is_file():
            raise CouldNotLook(f"private race spec {PRIVATE_SPEC} is missing in the development tree")
    return spec


class CouldNotLook(ValueError):
    """A path the key declares is not in the tree: the key would bind nothing there, so there is no key."""


# A command line that runs go-task itself (`task lint`, `cd web && task x`): another task's inputs.
SHELL_TASK = re.compile(r"(?:^|[\s;&|(`'\"])task(?:\s+-\S+)*\s+['\"]?[\w:-]")


def taskfile_tasks(text, names):
    """The digest of the Taskfile's top-level settings (every line outside `tasks:`: version, vars, env, includes,
    dotenv, which apply to every task) and of each named task's definition. The rest of the Taskfile is not an input:
    it changes daily and the race jobs run none of it. A named task that runs another task (`task:`, `deps:`) or
    takes a YAML anchor's content would bring inputs this digest does not see, so the plan fails instead."""
    lines = text.splitlines(keepends=True)
    if "tasks:\n" not in lines:
        raise ValueError("Taskfile.yml has no top-level tasks:")
    start = lines.index("tasks:\n")
    end = next((i for i in range(start + 1, len(lines)) if lines[i][:1] not in ("", " ", "\n", "#")), len(lines))
    parts = ["".join(lines[:start] + lines[end:])]
    for name in names:
        head = f"  {name}:\n"
        if head not in lines[start:end]:
            raise ValueError(f"Taskfile.yml defines no task {name}")
        first = lines.index(head, start)
        stop = next((i for i in range(first + 1, end)
                     if lines[i].startswith("  ") and lines[i][2:3] not in (" ", "#", "\n")), end)
        block = "".join(lines[first:stop])
        if any(line.lstrip().startswith(("task:", "- task:", "deps:", "<<:")) or " *" in line.split("#", 1)[0]
               or SHELL_TASK.search(line.split("#", 1)[0]) for line in block.splitlines()):
            raise ValueError(f"Taskfile.yml task {name} runs other tasks or YAML anchors: hash them")
        parts.append(block)
    return digest(parts)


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


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def plan(inputs, spec, toolchain):
    """The key of every group and root shard from its input digest (`inputs`: group name, or the root package for
    the root shards, to the digest `group_inputs` computed)."""
    if not spec["groups"] or not spec["root_shards"]:
        raise ValueError("empty race matrix")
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
                source = inputs.get(spec["root_package"] if root else group)
                if not source:
                    raise ValueError(f"no input digest for race group {name}")
                payload = [SCHEMA, source, toolchain, root, name]
                keys[name] = {"key": digest(payload), "root": root,
                              "cloud": not root and group == spec["cloud_task_group"],
                              "minutes": (shard or entry).get("minutes_est", spec["step_ceiling_minutes"])}
    return keys


def match(pattern, package):
    if pattern.endswith("/..."):
        base = pattern[:-4]
        return package == base or package.startswith(base + "/")
    return package == pattern


def weight(pattern):
    return len(pattern[:-4] if pattern.endswith("/...") else pattern)


def owner_group(spec, package):
    """The group race-groups.sh assigns a package to: the longest matching pattern wins."""
    best, best_weight = None, -1
    for group in spec["groups"]:
        for pattern in group.get("patterns", []):
            if match(pattern, package) and weight(pattern) > best_weight:
                best, best_weight = group["name"], weight(pattern)
    return best


def base_path(package_id):
    """`p [q.test]` -> `p`: a test variant reads the same directory as its package."""
    return package_id.split(" [", 1)[0]


def relative(path):
    """`path` relative to the repository, or None outside it (the module cache, GOROOT)."""
    if not path:
        return None
    try:
        rel = Path(path).resolve().relative_to(ROOT)
    except ValueError:
        return None
    return "" if str(rel) == "." else rel.as_posix()


def subtree(tree, path):
    """The committed entries at or below `path`, as one digest; None when there is none."""
    prefix = path.rstrip("/") + "/"
    rows = sorted(f"{entry} {p}" for p, entry in tree.items() if p == path or p.startswith(prefix))
    return digest(rows) if rows else None


def resolved_modules(records):
    """Import path -> the module version it builds from, for every package outside the repository and GOROOT.

    `go list` resolves each package as the build does, after minimum version selection over the whole workspace and
    every replace, so this is the version the race job compiles, whichever go.mod asked for it. A package that builds
    from a directory outside the repository without a module version (a replace to a local path elsewhere) has
    contents no key can bind, so the plan fails instead."""
    out = {}
    for record in records:
        if record.get("Standard") or relative(record.get("Dir")) is not None:
            continue
        module = record.get("Module") or {}
        replace = module.get("Replace")
        source = replace or module
        if not module.get("Path") or not source.get("Version"):
            raise ValueError(f"{record['ImportPath']} builds from outside the repository without a module version")
        identity = [module["Path"], module.get("Version", "")]
        if replace:
            identity += ["=>", replace.get("Path", ""), replace["Version"]]
        out[base_path(record["ImportPath"])] = " ".join(identity + [source.get("Sum", "")]).rstrip()
    return out


def group_inputs(spec, packages, tree, *, console=None, cloud_packages=(), tasks=None, seconds_optional=False):
    """The input digest of every group and of the root package.

    `packages`: the records of `go list -deps -test -json` over every workspace module (`cloud_packages`: the same
    over the cloud control plane, which `task test:cloud` races outside the workspace in the cloud group);
    `tree`: committed path -> "mode sha"; `console`: the console bundle's source digest; `tasks`: the
    `taskfile_tasks` digest of CONSOLE_TASKS; `seconds_optional`: the tree is the exported snapshot, where
    race-groups.sh plans without the root seconds.
    """
    records = list(packages) + list(cloud_packages)
    where = {}
    for record in records:
        if record.get("Standard"):
            continue
        directory = relative(record.get("Dir"))
        if directory is None:
            continue
        module = (record.get("Module") or {}).get("GoMod")
        where.setdefault(base_path(record["ImportPath"]), (directory, relative(module)))
    # A package owns the committed files of its directory down to the next package or module. Go ignores a module
    # under testdata or a directory named _x or .x, so such a fixture module stays its package's input.
    boundaries = {d for d, _ in where.values()}
    boundaries |= {str(PurePosixPath(p).parent) if "/" in p else "" for p in tree
                   if PurePosixPath(p).name == "go.mod"
                   and not any(part == "testdata" or part[:1] in "._" for part in PurePosixPath(p).parts[:-1])}
    owned = {}
    for path, entry in tree.items():
        parent = str(PurePosixPath(path).parent) if "/" in path else ""
        while parent not in boundaries and parent:
            parent = str(PurePosixPath(parent).parent) if "/" in parent else ""
        if parent in boundaries:
            owned.setdefault(parent, []).append(f"{entry} {path}")
    owned = {d: digest(sorted(rows)) for d, rows in owned.items()}

    # The workspace and the cloud control plane (outside the workspace) resolve module versions separately.
    workspace_versions, cloud_versions = resolved_modules(packages), resolved_modules(cloud_packages)
    tests = {}
    for record in records:
        if record["ImportPath"].endswith(".test") and not record.get("ForTest"):
            tests[record["ImportPath"][:-5]] = record

    def reach(package, versions=workspace_versions):
        """The import paths a package's test binary compiles, and the module versions of those outside the
        repository."""
        main = tests.get(package)
        if main is None:
            raise ValueError(f"go list gave no test binary for {package}")
        imports = {base_path(dep) for dep in main.get("Deps", [])} | {package}
        return imports, {versions[p] for p in imports if p in versions}

    excluded = [e["pattern"] for e in spec.get("excluded", [])]
    root_package = spec["root_package"]
    reached = {group["name"]: set() for group in spec["groups"]}
    versions = {group["name"]: set() for group in spec["groups"]}
    reached[root_package], versions[root_package] = reach(root_package)
    cloud = spec["cloud_task_group"]
    # The cloud control plane's own packages, not what they import from the workspace.
    cloud_module = spec.get("cloud_module_dir")
    cloud_paths = {r["ImportPath"] for r in cloud_packages
                   if relative((r.get("Module") or {}).get("Dir")) == cloud_module}
    seen = set()
    for record in records:
        package = record["ImportPath"]
        if (package in seen or " [" in package or package.endswith(".test") or record.get("Standard")
                or not (record.get("TestGoFiles") or record.get("XTestGoFiles"))
                or relative(record.get("Dir")) is None):
            continue
        seen.add(package)
        if package in cloud_paths:
            group, resolution = cloud, cloud_versions
        elif any(match(p, package) for p in excluded):
            continue
        else:
            group, resolution = owner_group(spec, package), workspace_versions
        if group in reached:
            imports, modules = reach(package, resolution)
            reached[group] |= imports
            versions[group] |= modules

    def committed(path, required=True):
        if path in tree:
            return [path, tree[path]]
        if required:
            raise CouldNotLook(f"race input {path} is not committed")
        return None

    harness = [committed(p) for p in HARNESS]
    if PRIVATE_SPEC in tree:
        harness.append(committed(PRIVATE_SPEC))
    common = {"workspace": [committed(p) for p in WORKSPACE], "harness": harness}
    root_seconds = spec.get("root_seconds")
    out = {}
    for name, imports in reached.items():
        is_root = name == root_package
        entry = {} if is_root else next(g for g in spec["groups"] if g["name"] == name)
        local = sorted({where[p] for p in imports if p in where})
        dirs = sorted({d for d, _ in local})
        modules = sorted({m for _, m in local if m})
        sums = [str(PurePosixPath(m).with_name("go.sum")) for m in modules]
        declared = spec.get("root_runtime_inputs", []) if is_root else entry.get("runtime_inputs", [])
        if not is_root and name == cloud:
            declared = list(declared) + (spec.get("cloud_runtime_inputs", []) if cloud_packages else [])
        runtime = []
        for item in declared:
            path, reader = (item, None) if isinstance(item, str) else (item["path"], item["with"])
            if reader is not None and subtree(tree, reader) is None:
                continue
            value = subtree(tree, path)
            if value is None:
                raise CouldNotLook(f"declared runtime input {path} of {name} is not in the tree")
            runtime.append([path, value])
        payload = dict(common, packages=[[d, owned.get(d)] for d in dirs],
                       modules=[committed(m) for m in modules] + [r for r in (committed(s, False) for s in sums) if r],
                       dependencies=sorted(versions[name]), runtime=runtime)
        if is_root and root_seconds:
            payload["seconds"] = committed(root_seconds, not seconds_optional)
        if CONSOLE_PACKAGE_DIR in dirs:
            if not console:
                raise ValueError(f"{name} embeds the console but its source digest is unknown")
            if not tasks:
                raise ValueError(f"{name} embeds the console but the Taskfile's build:web is unknown")
            trees = [[p, subtree(tree, p)] for p in CONSOLE_TREES]
            missing = [p for p, value in trees if value is None]
            if missing:
                raise CouldNotLook(f"console build input {missing[0]} is not committed")
            payload["console"] = [console, [committed(p) for p in CONSOLE_TOOLCHAIN],
                                  [r for r in (committed(p, False) for p in CONSOLE_OPTIONAL) if r], trees, tasks]
        out[name] = digest(payload)
    return out


def with_link_targets(tree, links):
    """`tree` with each symbolic link's entry followed by what it points at in the tree (`links`: link path -> its
    text). Its blob is only the text, so an edit of the target would otherwise move no key while a test that opens
    the link reads the new bytes. A target is resolved from the link's directory through further links (eight at
    most); a file adds its entry, a directory the digest of its entries; a target outside the tree or absent adds
    nothing, as the link reads nothing committed there. A directory's entries are taken with their own links already
    followed, again until nothing changes (eight rounds at most), so a link inside a linked directory counts by its
    target too."""
    targets = {}
    for path in links:
        target, hops = path, 0
        while target in links and hops < 8:
            parent = str(PurePosixPath(target).parent) if "/" in target else ""
            target, hops = os.path.normpath(os.path.join(parent, links[target])), hops + 1
        if not (target.startswith(("../", "/")) or target in ("..", ".") or target in links):
            targets[path] = target
    out = dict(tree)
    for _ in range(8):
        followed = dict(tree)
        for path, target in targets.items():
            if target in tree:
                followed[path] = f"{tree[path]} -> {tree[target]}"
            elif (value := subtree(out, target)) is not None:
                followed[path] = f"{tree[path]} -> {value}"
        if followed == out:
            break
        out = followed
    return out


def committed_tree():
    raw = subprocess.check_output(["git", "ls-tree", "-r", "-z", "--full-tree", "HEAD"], cwd=ROOT)
    tree, links = {}, {}
    for row in raw.split(b"\0"):
        if not row:
            continue
        meta, path = row.split(b"\t", 1)
        mode, _kind, sha = meta.decode().split()
        tree[path.decode("utf-8", "surrogateescape")] = f"{mode} {sha}"
        if mode == "120000":
            links[path.decode("utf-8", "surrogateescape")] = sha
    if links:
        order = list(links)
        out = subprocess.run(["git", "cat-file", "--batch"], cwd=ROOT, check=True, capture_output=True,
                             input="".join(links[p] + "\n" for p in order).encode()).stdout
        at = 0
        for path in order:
            header_end = out.index(b"\n", at)
            size = int(out[at:header_end].split()[2])
            links[path] = out[header_end + 1:header_end + 1 + size].decode("utf-8", "surrogateescape")
            at = header_end + 1 + size + 1
    return with_link_targets(tree, links)


FIELDS = "ImportPath,Dir,Standard,Module,Deps,ForTest,TestGoFiles,XTestGoFiles"


def go_list(directory, env=None):
    """`go list -deps -test` with the race job's build constraints, as records. No -e: a package Go cannot load is
    not an input this key could bound, so the plan fails instead."""
    out = subprocess.check_output(["go", "list", "-race", "-deps", "-test", "-json=" + FIELDS, "./..."],
                                  cwd=directory, env=env)
    decoder, text, at, records = json.JSONDecoder(), out.decode(), 0, []
    while True:
        while at < len(text) and text[at].isspace():
            at += 1
        if at == len(text):
            return records
        record, at = decoder.raw_decode(text, at)
        records.append(record)


def workspace_modules():
    work = json.loads(subprocess.check_output(["go", "work", "edit", "-json"], cwd=ROOT))
    return [ROOT / use["DiskPath"] for use in work.get("Use") or []]


def current():
    # The runner installs the bundle authenticated by setup under this path.
    # Outside it the race command must see the committed source tree.
    changed = subprocess.check_output(["git", "status", "--porcelain", "--untracked-files=all",
                                       "--", ".", ":(exclude)core/internal/webui/dist"], cwd=ROOT)
    if changed:
        # Named, so a red setup says which step left which file behind.
        raise ValueError("race input checkout contains changes outside the captured console:\n"
                         + changed.decode(errors="replace").rstrip())
    spec = load_spec(ROOT)
    # A group the Community export withholds whole has no job there: the same rule as race-groups.sh `groups`.
    # Loaded without writing its bytecode: this checkout is the input the key hashes, and a tree without a
    # .gitignore for __pycache__ would read as changed on the next call.
    sys.dont_write_bytecode = True
    helper = importlib.util.spec_from_file_location("test_name_shard", ROOT / "scripts/lib/test_name_shard.py")
    shard_lib = importlib.util.module_from_spec(helper)
    helper.loader.exec_module(shard_lib)
    gone = shard_lib.withheld_groups(spec, ROOT)
    spec["groups"] = [group for group in spec["groups"] if group["name"] not in gone]
    tree = committed_tree()
    cloud_dir = spec.get("cloud_module_dir")
    modules = [m for m in workspace_modules() if not cloud_dir or m != ROOT / cloud_dir]
    packages = [record for module in modules for record in go_list(module)]
    cloud = []
    if cloud_dir and (ROOT / cloud_dir / "go.mod").is_file():
        # As `task test:cloud` races it: outside the workspace.
        cloud = go_list(ROOT / cloud_dir, dict(os.environ, GOWORK="off"))
    elif cloud_dir and not shard_lib.published_export(ROOT):
        # Only the exported snapshot withholds the cloud control plane (race-groups.sh lets its pattern match nothing
        # there alone).
        raise CouldNotLook(f"the cloud module {cloud_dir}/go.mod is not in the tree")
    console = tasks = None
    if any(relative(r.get("Dir")) == CONSOLE_PACKAGE_DIR for r in packages):
        console = subprocess.check_output(["bash", "scripts/web-bundle-source-digest.sh", "HEAD"],
                                          cwd=ROOT, text=True).strip()
        taskfile = subprocess.check_output(["git", "show", "HEAD:Taskfile.yml"], cwd=ROOT, text=True)
        tasks = taskfile_tasks(taskfile, CONSOLE_TASKS)
    inputs = group_inputs(spec, packages, tree, console=console, cloud_packages=cloud, tasks=tasks,
                          seconds_optional=(ROOT / EXPORT_MARKER).is_file())
    go = json.loads(subprocess.check_output(["go", "env", "-json", *GO_ENV], cwd=ROOT))
    go.update({name: os.environ.get(name, "") for name in RUN_ENV})
    return plan(inputs, spec, go)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--verify-group")
    args = parser.parse_args()
    try:
        keys = current()
    except CouldNotLook as error:
        print(f"race-key: COULD NOT LOOK — {error}", file=sys.stderr)
        raise SystemExit(2)
    if args.verify_group:
        if keys[args.verify_group]["key"] != os.environ["EXPECTED_RACE_KEY"]:
            raise SystemExit("group's checkout or Go inputs differ from setup")
    else:
        print(json.dumps(keys, sort_keys=True))
