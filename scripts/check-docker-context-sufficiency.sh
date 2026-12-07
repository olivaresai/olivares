#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Can every `dockers:` entry actually BUILD in the context GoReleaser gives it?
#
# ⛔ WHY THIS EXISTS, and it is not hypothetical. On 2026-09-01 the release for v26.8.0 became the
# first in this project's history to REACH the docker build, and died there:
#
#     Dockerfile.fips:57  COPY core/internal/webui/dist/index.html ...
#     ERROR: failed to compute cache key ... not available in the build context
#     context dir listed: DISCLAIMER.md, Dockerfile, LICENSE, <licence texts>, NOTICE, olivares-fips
#
# GoReleaser does not hand a Dockerfile the repository. It builds a temp dir holding the binaries of
# the referenced `ids:` plus `extra_files`, and NOTHING else. Dockerfile.fips and Dockerfile.stig
# were source builds (`COPY . .`, go.work, web/) and could therefore NEVER have built that way. Two
# of the four images were unbuildable from the day they were wired, and nothing said so, because
# NOT ONE check in this repository asserted anything about the `dockers:` entries. The defect did
# not slip past a gate; it walked through a gap where no gate was.
#
# WHAT IT CHECKS, and it is one question per entry: for the stages BuildKit will actually reach,
# is every path COPYed FROM THE CONTEXT satisfied by `extra_files` or by a binary of `ids:`?
#
# Reachability matters and is not a detail: BuildKit prunes the stages the target does not reach,
# which is exactly what lets a dual-mode Dockerfile serve both a plain `docker build .` (whole repo
# as context) and GoReleaser (synthetic context). So the census must be computed PER ENTRY, with
# that entry's own `--build-arg`s applied — the same file answers differently for different args.
#
# DERIVED, NEVER A TYPED LIST (REL-38 shape). Entries, dockerfiles, args and extra_files all come
# from .goreleaser.yaml; the stage graph comes from the Dockerfile. A new `dockers:` entry is in
# scope the day it is added, and a Dockerfile that grows a new COPY is caught by the next run.
#
# Scripted CI builds of the same Dockerfiles (qualification, first-hour) assemble their own context
# with assemble-runtime-context.sh. Every script or workflow that copies a Dockerfile into a context
# must call it, and its real output must satisfy the same reached COPYs, binaries aside: a COPY
# source added for GoReleaser alone broke those builds once (.license-notices, 2026-10-05).
#
# Three answers: 0 CLEAN · 1 an entry cannot build · 2 could not look (missing file, unparseable).
# "Could not look" is never spent as a pass: a config this cannot read is a refusal.
set -uo pipefail

# The ambient git environment wins over `cd`: with an inherited `GIT_DIR` —and git exports it to every
# `pre-push` hook, which is where this gate runs— `--show-toplevel` can answer for ANOTHER repository,
# and then this would read another tree's .goreleaser.yaml and issue its verdict about mine.
# It only reads, so it cannot corrupt anything; but a verdict about the wrong subject is
# exactly what this file exists to prevent at another layer.
# Fail-closed: not being able to isolate is «could not look», never «it was not needed».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "check-docker-context-sufficiency: 2 · cannot load $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="$(git rev-parse --show-toplevel 2>/dev/null)" || {
	echo "check-docker-context-sufficiency: 2 · not a git work tree, so there is no corpus to derive" >&2
	exit 2
}
cd "$ROOT" || exit 2

CFG="${OLIVARES_GORELEASER_CONFIG:-.goreleaser.yaml}"
[ -f "$CFG" ] || { echo "check-docker-context-sufficiency: 2 · no $CFG" >&2; exit 2; }

python3 - "$CFG" <<'PY'
import re, sys, os, glob, subprocess, tempfile

try:
    import yaml
except Exception as e:                                   # pragma: no cover - environment
    print(f"check-docker-context-sufficiency: 2 · cannot import yaml ({e})", file=sys.stderr)
    sys.exit(2)

cfg_path = sys.argv[1]
try:
    cfg = yaml.safe_load(open(cfg_path, encoding='utf-8'))
except Exception as e:
    print(f"check-docker-context-sufficiency: 2 · {cfg_path} cannot be parsed ({e})", file=sys.stderr)
    sys.exit(2)

binaries = {b.get('id'): (b.get('binary') or b.get('id')) for b in (cfg.get('builds') or [])}
entries  = cfg.get('dockers') or []
if not entries:
    print("check-docker-context-sufficiency: 2 · no `dockers:` entries; cannot report an unchecked tree as clean", file=sys.stderr)
    sys.exit(2)


def parse_dockerfile(path):
    """(stages in order, edges stage->dependencies, context COPY per stage)."""
    stages, edges, ctx = [], {}, {}
    cur, anon = None, 0
    cont, buf = False, ''
    for raw in open(path, encoding='utf-8'):
        line = raw.rstrip('\n')
        if cont:
            buf += ' ' + line.strip()
        else:
            buf = line.strip()
        cont = buf.endswith('\\')
        if cont:
            buf = buf[:-1]
            continue
        s = buf
        if not s or s.startswith('#'):
            continue
        m = re.match(r'^FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+(\S+))?', s, re.I)
        if m:
            base, name = m.group(1), m.group(2)
            if not name:
                name = f'<anon{anon}>'
                anon += 1
            cur = name
            stages.append(name)
            edges.setdefault(cur, set()).add(base)
            ctx.setdefault(cur, [])
            continue
        m = re.match(r'^COPY\s+(.*)$', s, re.I)
        if m and cur:
            parts = m.group(1).split()
            flags = [p for p in parts if p.startswith('--')]
            paths = [p for p in parts if not p.startswith('--')]
            frm = next((f.split('=', 1)[1] for f in flags if f.lower().startswith('--from=')), None)
            if frm:
                edges.setdefault(cur, set()).add(frm)
            elif len(paths) >= 2:
                ctx.setdefault(cur, []).extend(paths[:-1])   # the last one is the destination
    return stages, edges, ctx


def reachable(stages, edges, args):
    def subst(x):
        for k, v in args.items():
            x = re.sub(r'\$\{?' + re.escape(k) + r'\}?', v, x)
        return x
    names, target = set(stages), stages[-1]
    seen, stack, unresolved = set(), [target], []
    while stack:
        n = stack.pop()
        if n in seen:
            continue
        seen.add(n)
        for d in edges.get(n, ()):
            d2 = subst(d)
            if '$' in d2 or (d != d2 and d2 not in names):
                unresolved.append((n, d, d2))
            if d2 in names and d2 not in seen:
                stack.append(d2)
    return seen, unresolved


def covered(path, allowed_files, allowed_dirs):
    if path in allowed_files:
        return True
    p = path.rstrip('/')
    return any(p == d or p.startswith(d.rstrip('/') + '/') for d in allowed_dirs)


rc, checked, reached = 0, 0, []
for e in entries:
    eid  = e.get('id') or '<no id>'
    dfp  = e.get('dockerfile')
    if not dfp:
        print(f"check-docker-context-sufficiency: 2 · entry {eid} does not name a dockerfile", file=sys.stderr)
        sys.exit(2)
    if not os.path.isfile(dfp):
        print(f"check-docker-context-sufficiency: 2 · {eid} points to missing {dfp}", file=sys.stderr)
        sys.exit(2)

    args = {}
    if e.get('goos'):
        args['TARGETOS'] = str(e['goos'])
    if e.get('goarch'):
        args['TARGETARCH'] = str(e['goarch'])
    if e.get('goos') and e.get('goarch'):
        args['TARGETPLATFORM'] = f"{e['goos']}/{e['goarch']}"
    for f in (e.get('build_flag_templates') or []):
        flag = f.strip('"')
        pm = re.match(r'^--platform=([^/\s]+)/([^/\s]+)(?:/\S+)?$', flag)
        if pm:
            args.setdefault('TARGETOS', pm.group(1))
            args.setdefault('TARGETARCH', pm.group(2))
            args.setdefault('TARGETPLATFORM', f"{pm.group(1)}/{pm.group(2)}")
        m = re.match(r'^--build-arg=([A-Za-z_][A-Za-z0-9_]*)=(.*)$', flag)
        if m:
            args[m.group(1)] = m.group(2)

    extra = e.get('extra_files') or []
    allowed_files = set(extra)
    allowed_dirs  = set(extra)                       # an entry may be a directory
    for bid in (e.get('ids') or []):
        allowed_files.add(binaries.get(bid, bid))    # the binary that GoReleaser deposits

    stages, edges, ctx = parse_dockerfile(dfp)
    if not stages:
        print(f"check-docker-context-sufficiency: 2 · {dfp} has no FROM instruction", file=sys.stderr)
        sys.exit(2)
    seen, unresolved = reachable(stages, edges, args)

    for st, dep, dep2 in unresolved:
        print(f"check-docker-context-sufficiency: UNRESOLVED — {eid} ({dfp})")
        print(f"    stage `{st}` depends on `{dep}` which resolves to `{dep2}`, and no stage has that")
        print(f"    name. BuildKit would look for an IMAGE by that name. build-args seen: {args or '{}'}")
        rc = 1

    missing = []
    for st in sorted(seen):
        for p in ctx.get(st, []):
            reached.append((eid, dfp, st, p, allowed_files - set(extra)))
            if not covered(p, allowed_files, allowed_dirs):
                missing.append((st, p))
    checked += 1
    if missing:
        rc = 1
        print(f"check-docker-context-sufficiency: CANNOT BUILD — {eid} ({dfp})")
        print(f"    GoReleaser's context holds only: {', '.join(sorted(allowed_files)) or '(nothing)'}")
        print(f"    build-args applied: {args or '{}'}")
        for st, p in missing:
            print(f"    stage `{st}` COPYs `{p}` from the context, and nothing puts it there.")
        print("    repair: either add the path to `extra_files`, or keep the stage that needs it OUT")
        print("            of the graph for this entry (a build-arg selecting a prebuilt-binary")
        print("            stage, as Dockerfile.fips does). A source-build stage cannot be fixed")
        print("            with extra_files: it needs the whole repository.")

HELPER = 'scripts/assemble-runtime-context.sh'
callers = [f for f in sorted(glob.glob('scripts/*.sh') + glob.glob('.github/workflows/*.yml'))
           if not os.path.basename(f).startswith('test-')
           and re.search(r'cp\s+"?(?:packaging/container/)?Dockerfile\.', open(f, encoding='utf-8').read())]
for f in callers:
    if HELPER not in open(f, encoding='utf-8').read():
        rc = 1
        print(f"check-docker-context-sufficiency: HAND-BUILT CONTEXT — {f}")
        print(f"    copies a Dockerfile into its own context without {HELPER}")
if callers:
    with tempfile.TemporaryDirectory() as tmp:
        built = subprocess.run(['bash', HELPER, tmp, 'NOTICE'], capture_output=True, text=True)
        if built.returncode:
            print(f"check-docker-context-sufficiency: 2 · {HELPER} failed: {built.stderr.strip()}", file=sys.stderr)
            sys.exit(2)
        for eid, dfp, st, p, binaries_here in reached:
            if p not in binaries_here and not os.path.exists(os.path.join(tmp, p)):
                rc = 1
                print(f"check-docker-context-sufficiency: SCRIPTED CONTEXT CANNOT BUILD — {eid} ({dfp})")
                print(f"    stage `{st}` COPYs `{p}`, and {HELPER} does not provide it")
                print(f"    to {', '.join(callers)}")

if rc == 0:
    print(f"check-docker-context-sufficiency: CLEAN — {checked} dockers entr{'y' if checked==1 else 'ies'}, every context COPY is satisfied.")
sys.exit(rc)
PY
