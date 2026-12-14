#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
#
# race-groups.sh — split the race-full workspace sweep into groups that fit a job.
#
# WHY: `race-workspace` raced every workspace module in ONE step and died on the
# step ceiling at 75 min with 14 packages green and finops/governance never
# started. A sweep that cannot finish is not evidence of anything, and the
# release preflight requires a green race-full on the tagged SHA or identical tree.
#
# ⛔ THE GROUPS LIVE IN ONE PLACE — scripts/race-groups.json — and the workflow
# matrix is BUILT from it (`groups`). Writing the names in the YAML too is the
# defect this repository keeps paying for: a fact typed twice drifts in silence.
#
# Subcommands:
#   groups              JSON array of group names (for the workflow matrix)
#   packages <group>    the import paths that group owns, one per line
#   split               the import paths raced by test name, a turn at a time
#   check               the union control: every test-bearing package is owned
#                       by exactly one group, no pattern is stale, no duplicates
#   run <group>         go test -race over that group's packages
#
# Assignment rule: LONGEST MATCHING PATTERN WINS. `core/...` and `core/auth/...`
# both match core/auth; the second is longer, so core/auth belongs to whoever
# declared it. That is what lets a broad group exist beside a surgical one
# without either of them listing the other's packages.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

SPEC="${OLIVARES_RACE_GROUPS:-scripts/race-groups.json}"
SHARDER="${ROOT}/scripts/lib/test_name_shard.py"
RUN_EXPR_LIMIT=100000
say() { printf 'race-groups: %s\n' "$*"; }
fail()   { printf 'race-groups: FAIL — %s\n' "$*" >&2; exit 1; }
cannot() { printf 'race-groups: COULD NOT LOOK — %s\n' "$*" >&2; exit 2; }
check_run_expression_size() {
  local owner="$1" expression="$2" bytes
  bytes="$(printf '%s' "$expression" | wc -c)"
  [ "$bytes" -le "$RUN_EXPR_LIMIT" ] && return 0
  fail "the -run expression of ${owner} is ${bytes} bytes, over the ${RUN_EXPR_LIMIT}-byte limit this reader declares (the kernel refuses a single argument over MAX_ARG_STRLEN, 131072 bytes). Declare more shards for this package."
}
[ -r "${SHARDER}" ] || cannot "cannot read ${SHARDER}"
export SHARDER

[ -f "${SPEC}" ] || cannot "cannot find ${SPEC}"
[ -f go.work ]   || cannot "go.work is absent from ${ROOT}"
command -v go >/dev/null 2>&1 || cannot "no Go toolchain: cannot enumerate packages"

# Inventory the same build constraints as go test -race, including in the name reader.
export GOFLAGS="${GOFLAGS:+$GOFLAGS }-race"

# ── Enumeration: ONE single function, the same for `check` and for `run` ──────────
# A `go test ./...` in a workspace covers only the CURRENT module (golang/go#50745),
# so modules are enumerated one by one. Only the packages WITH tests are listed: a
# package without tests adds no race coverage and lengthens the command line.
enumerate() {
  local m
  while IFS= read -r m; do
    [ -n "${m}" ] || continue
    ( cd "${m}" && go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./... ) \
      || cannot "go list failed in ${m}"
  done < <(go work edit -json | sed -n 's/.*"DiskPath": "\(.*\)".*/\1/p')
}

CACHE="$(mktemp "${TMPDIR:-/tmp}/race-groups-pkgs.XXXXXX")" || cannot "cannot create the package inventory"
TESTS_CACHE= LIST= TLIST=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -f "${CACHE}" "${LIST:-}" "${TESTS_CACHE:-}" "${TLIST:-}"' EXIT
pkgs() {
  [ -s "${CACHE}" ] || enumerate | grep -v '^$' | sort -u > "${CACHE}"
  cat "${CACHE}"
}

# ── Test names come through the one source enumerator ─────────────────────────────
# `go list` applies the build constraints, and pr-suite-shards.sh reads complete Test/Fuzz/
# Example declarations without compiling. The race sweep keeps its existing Test* universe.
TESTS_CACHE="$(mktemp "${TMPDIR:-/tmp}/race-root-tests.XXXXXX")" || cannot "cannot create the root test inventory"
root_tests() {
  local pkg
  pkg="$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1],encoding="utf-8"))["root_package"])' "${SPEC}")"
  if [ ! -s "${TESTS_CACHE}" ]; then
    bash "${ROOT}/scripts/pr-suite-shards.sh" tests "${pkg}" | sed -n '/^Test/p' > "${TESTS_CACHE}" \
      || cannot "cannot enumerate the tests of ${pkg}"
  fi
  cat "${TESTS_CACHE}"
}

group_tests() {
  local group="$1" packages pkg tests
  packages="$("$0" packages "${group}")" || return $?
  tests="$(
    while IFS= read -r pkg; do
      [ -n "${pkg}" ] || continue
      bash "${ROOT}/scripts/pr-suite-shards.sh" tests "${pkg}" || exit $?
    done <<< "${packages}"
  )" || return $?
  printf '%s\n' "${tests}" | sed '/^$/d' | sort -u
}

case "${1:-}" in
  groups)
    # Un grupo con `shards` se EXPANDE a «grupo#turno»: la matriz saca un job por turno y el
    # nombre del grupo nunca se teclea en el YAML. Sin shards, sale tal cual.
    python3 -c 'import importlib.util,json,sys
d=json.load(open(sys.argv[1],encoding="utf-8"))
h=importlib.util.spec_from_file_location("test_name_shard",sys.argv[2]);m=importlib.util.module_from_spec(h);h.loader.exec_module(m)
gone=m.withheld_groups(d,".")
out=[]
for g in d["groups"]:
    if g["name"] in gone:
        continue
    sh=g.get("shards")
    out.extend(["%s#%s" % (g["name"], s["name"]) for s in sh] if sh else [g["name"]])
print(json.dumps(out))' "${SPEC}" "${SHARDER}"
    ;;

  packages|split)
    # split: the import paths race-full races a turn at a time, by test name: the root package
    # and every package a group with shards owns. One `go test -race` run does not finish them.
    if [ "$1" = split ]; then
      G=""
    else
      G="${2:?usage: $0 packages <group>}"
      python3 -c 'import json,sys;n=[g["name"] for g in json.load(open(sys.argv[1],encoding="utf-8"))["groups"]];sys.exit(0 if sys.argv[2] in n else 3)' "${SPEC}" "${G}" \
        || fail "unknown group: ${G}"
    fi
    LIST="$(mktemp "${TMPDIR:-/tmp}/race-groups-list.XXXXXX")" || cannot "cannot create the package list"
    pkgs > "${LIST}"
    python3 - "${SPEC}" "${LIST}" "${G}" <<'PY'
import json, sys
spec = json.load(open(sys.argv[1], encoding="utf-8"))
want = sys.argv[3]
split = {g["name"] for g in spec["groups"] if g.get("shards")}
if not want:
    print(spec["root_package"])

def match(pat, pkg):
    if pat.endswith("/..."):
        base = pat[:-4]
        return pkg == base or pkg.startswith(base + "/")
    return pkg == pat

def weight(pat):
    return len(pat[:-4] if pat.endswith("/...") else pat)

excl = [e["pattern"] for e in spec.get("excluded", [])]
pairs = [(g["name"], p) for g in spec["groups"] for p in g["patterns"]]
for line in open(sys.argv[2], encoding="utf-8"):
    pkg = line.strip()
    if not pkg or any(match(p, pkg) for p in excl):
        continue
    best, bw = None, -1
    for name, pat in pairs:
        if match(pat, pkg) and weight(pat) > bw:
            best, bw = name, weight(pat)
    if best == want or (not want and best in split):
        print(pkg)
PY
    ;;

  check)
    # ⛔ ALL THE CONTROL IN A SINGLE PYTHON PASS, and it is not style: the first
    # version chained `awk | python3` with an early exit, the reader closed
    # the pipe while the writer was still going, and the control died with rc=141 (SIGPIPE)
    # WITHOUT PRINTING ANYTHING. A control that dies mute reads as a control that passed.
    # ⛔ AND THE LIST TRAVELS BY FILE, NOT BY PIPE: a `<<'PY'` ALREADY occupies stdin
    # with the PROGRAM, so `pkgs | python3 - <<'PY'` leaves python reading its
    # own code as if it were data and the list arrives EMPTY.
    LIST="$(mktemp "${TMPDIR:-/tmp}/race-groups-list.XXXXXX")" || cannot "cannot create the package list"
    TLIST="$(mktemp "${TMPDIR:-/tmp}/race-groups-tests.XXXXXX")" || cannot "cannot create the root test list"
    pkgs > "${LIST}"
    root_tests > "${TLIST}"
    python3 - "${SPEC}" "${LIST}" "${TLIST}" <<'PY'
import json, sys
from pathlib import Path

spec = json.load(open(sys.argv[1], encoding="utf-8"))
pkgs = [l.strip() for l in open(sys.argv[2], encoding="utf-8") if l.strip()]

def match(pat, pkg):
    if pat.endswith("/..."):
        base = pat[:-4]
        return pkg == base or pkg.startswith(base + "/")
    return pkg == pat

def weight(pat):
    return len(pat[:-4] if pat.endswith("/...") else pat)

def fail(msg, extra=()):
    print("race-groups: FAIL — " + msg, file=sys.stderr)
    for e in list(extra)[:20]:
        print("    " + e, file=sys.stderr)
    sys.exit(1)

if not pkgs:
    print("race-groups: COULD NOT LOOK — enumeration returned no packages", file=sys.stderr)
    sys.exit(2)

import importlib.util as _importlib
import os as _os

_helper_spec = _importlib.spec_from_file_location("test_name_shard", _os.environ["SHARDER"])
_sharder = _importlib.module_from_spec(_helper_spec)
_helper_spec.loader.exec_module(_sharder)
# The groups the Community export withholds whole (every pattern declared absent and its directory gone): in the
# exported snapshot they own nothing, and `groups` leaves them out of the matrix. Elsewhere this set is empty.
gone = _sharder.withheld_groups(spec, ".")

excl = [e["pattern"] for e in spec.get("excluded", [])]
pairs = [(g["name"], p) for g in spec["groups"] for p in g["patterns"]]

# (1) a pattern declared in TWO groups has no owner: the longest wins and the other
#     lies silently.
seen = {}
for name, pat in pairs:
    if pat in seen:
        fail("pattern declared in two groups (%s and %s): %s" % (seen[pat], name, pat))
    seen[pat] = name

# (2) el reparto
owner, orphans = {}, []
for pkg in pkgs:
    if any(match(p, pkg) for p in excl):
        owner[pkg] = "!"
        continue
    best, bw = None, -1
    for name, pat in pairs:
        if match(pat, pkg) and weight(pat) > bw:
            best, bw = name, weight(pat)
    if best is None:
        orphans.append(pkg)
    owner[pkg] = best or "-"

if orphans:
    fail("%d package(s) with tests belong to NO group — that code is not tested "
         "under -race, without any warning" % len(orphans), orphans)

# (3) a pattern that no longer matches ANYTHING is a lie that survives its refactor:
#     it declares coverage over something that does not exist. It is the same defect as a list
#     of slots that stayed at six when the module had eight.
absent_ok = {e["pattern"] for e in spec.get("excluded", []) if e.get("absent_when_unpublished")}
# A group names the paid packages the Community export withholds the same way.
absent_ok |= {p for g in spec["groups"] for p in g.get("absent_when_unpublished", [])}
# Only the curator's exported snapshot may omit a declared paid package.
# export-closure: absent-by-design scripts/export-public.sh — a sentinel: its absence marks the exported snapshot; never run here
# The path is passed in two parts: cmd/olivares/tools/checkpgwiring reads this heredoc as shell,
# and a quoted "<dir>/<name>.sh" after `(` reads to it as a command that runs the exporter.
public = Path(".olivares-public-export").is_file() and not Path("scripts", "export-public.sh").is_file()
avisos = []
for pat in [p for _, p in pairs] + excl:
    if not any(match(pat, k) for k in pkgs):
        if public and pat in absent_ok:
            # ⛔ THIS PATH EXISTS BECAUSE OF A MEASUREMENT, not for convenience: the export REMOVES
            # `./cloud/control-plane` from go.work («the module does not travel in the published
            # tree»), so its exclusion matches nothing THERE and the control would die
            # on the exported tree, which is exactly where it has to run, because the
            # race-full matrix is built from there. It is allowed, but it is SAID: an
            # exemption that stays silent is an exemption that nobody reviews.
            avisos.append(pat)
            continue
        fail("pattern matching NO package (stale): " + pat)

# (3-bis) `cloud_task_group` nombra el grupo cuyo job corre `task test:cloud`. Si
#     alguien renombra ese grupo, el `if:` del workflow deja de casar y la pata
#     del control-plane DESAPARECE sin que nada se ponga rojo. Un `if:` que no
#     casa no falla: se salta, y saltarse se lee como verde.
ctg = spec.get("cloud_task_group")
names = [g["name"] for g in spec["groups"]]
if ctg is None:
    fail("missing cloud_task_group: the workflow uses it to decide where to run `task test:cloud`")
if ctg not in names:
    fail("cloud_task_group names a nonexistent group (%s); the workflow "
         "would SILENTLY skip `task test:cloud`. Groups: %s" % (ctg, ", ".join(names)))

# (4) un grupo sin paquetes es un job que arranca un Postgres para no correr nada
counts = {}
for k, v in owner.items():
    counts[v] = counts.get(v, 0) + 1
for g in spec["groups"]:
    if counts.get(g["name"], 0) == 0 and g["name"] not in gone:
        fail("group %s has no packages: it is unnecessary, or its patterns are stale" % g["name"])

# (5) GENERATED ASSIGNMENT. Shard names and clocks stay declared; every test is assigned
# exactly once by the shared SHA-256 implementation. Empty selections remain findings because
# `go test -run` over an empty selection exits 0.
import subprocess as _subprocess

def assign(domain, shards, tests):
    try:
        return _sharder.assign(domain, [s["name"] for s in shards], sorted(tests))
    except ValueError as exc:
        fail(str(exc))

tests = set(l.strip() for l in open(sys.argv[3], encoding="utf-8") if l.strip())
if not tests:
    print("race-groups: COULD NOT LOOK — the root test inventory was empty", file=sys.stderr)
    sys.exit(2)

for _g in spec.get("groups", []):
    _to = _g.get("go_timeout_minutes")
    if _to is None:
        continue
    _techo = _g.get("step_ceiling_minutes", spec.get("step_ceiling_minutes", 45))
    if _to >= _techo:
        fail("group %s requests go_timeout %dm with no headroom below the step limit (%dm): "
             "the STEP timer would stop the job before Go could explain why"
             % (_g["name"], _to, _techo))

shards = spec["root_shards"]
if spec["root_go_timeout_minutes"] >= spec["root_step_ceiling_minutes"]:
    fail("root_go_timeout (%dm) leaves no headroom below the limit (%dm): this is the defect that stopped "
         "race-root; the Go timer starts AFTER compilation with -race"
         % (spec["root_go_timeout_minutes"], spec["root_step_ceiling_minutes"]))

# The Community export withholds the measurement (it names tests the export withholds): there every root
# test goes by its name. In this tree a missing measurement is a tree that cannot be judged.
_tree = _os.path.dirname(_os.path.dirname(_os.path.dirname(_os.path.abspath(_os.environ["SHARDER"]))))
try:
    root_seconds = _sharder.read_seconds(_os.path.join(_tree, spec["root_seconds"]),
                                         _os.path.exists(_os.path.join(_tree, ".olivares-public-export")))
except (OSError, ValueError) as exc:
    print("race-groups: COULD NOT LOOK — the root seconds: %s" % exc, file=sys.stderr)
    sys.exit(2)
try:
    assigned = _sharder.assign_by_seconds("race:" + spec["root_package"], [s["name"] for s in shards],
                                          sorted(tests), root_seconds)
except ValueError as exc:
    fail(str(exc))
for s in shards:
    if not assigned[s["name"]]:
        fail("shard %s selects no test: its generated -run would exit 0 without executing anything" % s["name"])
unmeasured = len([t for t in tests if t not in root_seconds])
print("race-groups: root — %d test(s) packed by %s and %d by name"
      % (len(tests) - unmeasured, spec["root_seconds"], unmeasured))

# Measurements may inform future shard-count changes, but they cannot name a removed group.
mr = spec.get("measured_run") or {}
nombres_g = {g["name"] for g in spec["groups"]}
for k in (mr.get("minutes") or {}):
    if k not in nombres_g:
        fail("measured_run references group %s, which no longer exists: the measurement used for "
             "rebalancing would be tied to a removed group" % k)

share = spec.get("max_shard_share", 0.30)
for s in shards:
    frac = len(assigned[s["name"]]) / float(len(tests))
    if frac > share:
        fail("shard %s contains %.1f%% of the tests (limit %.1f%%): an oversized shard is "
             "a step that cannot fit within the job limit" % (s["name"], frac * 100, share * 100))
# A shard whose measured tests alone pass Go's -timeout is cut every night: pack again with more shards
# (scripts/race-root-seconds.py shards <minutes>). A single test longer than that is a test to fix.
for s in shards:
    measured = sum(max(root_seconds[t], _sharder.FLOOR_SECONDS) for t in assigned[s["name"]] if t in root_seconds)
    if measured / 60 >= spec["root_go_timeout_minutes"]:
        fail("shard %s holds %.0f measured minutes of tests, beyond the root's go timeout of %dm"
             % (s["name"], measured / 60, spec["root_go_timeout_minutes"]))

# (6) Group shards use the same generated assignment and the same source enumerator as the
# runner. A package read failure is COULD NOT LOOK, never an empty test inventory.
for g in spec["groups"]:
    sh = g.get("shards")
    if not sh or g["name"] in gone:
        continue
    pkgs_g = [k for k, v in owner.items() if v == g["name"]]
    tg = set()
    for pkg in pkgs_g:
        out = _subprocess.run(["bash", "scripts/pr-suite-shards.sh", "tests", pkg],
                              capture_output=True, text=True)
        if out.returncode != 0:
            print("race-groups: COULD NOT LOOK — cannot enumerate the tests of %s: %s"
                  % (pkg, out.stderr.strip().splitlines()[-1] if out.stderr.strip() else "no reason given"),
                  file=sys.stderr)
            sys.exit(2)
        tg.update(out.stdout.splitlines())
    if not tg:
        fail("group %s declares shards, but its tests could not be found" % g["name"])
    assigned_g = assign("race-group:" + g["name"], sh, tg)
    for s in sh:
        if not assigned_g[s["name"]]:
            fail("shard %s of %s selects no test: its generated -run would exit 0 without running anything"
                 % (s["name"], g["name"]))
    print("race-groups: group %s — %d test(s) in %d shard(s), 0 orphans, 0 duplicates"
          % (g["name"], len(tg), len(sh)))

root_reparto = " ".join("%s=%d" % (s["name"], len(assigned[s["name"]])) for s in shards)

reparto = " ".join("%s=%d" % (g["name"], counts.get(g["name"], 0)) for g in spec["groups"])
print("race-groups: CLEAN — %d package(s) with tests, 0 orphans, 0 stale patterns, "
      "%d excluded with documented reasons. Distribution: %s"
      % (len(pkgs), counts.get("!", 0), reparto))
for a in avisos:
    print("race-groups: warning — exclusion %s matches nothing in THIS tree (declared "
          "absent from the published tree)" % a)
for name in sorted(gone):
    print("race-groups: warning — group %s is withheld whole from this published tree (every pattern "
          "declared absent, its directory gone): the matrix leaves it out" % name)
print("race-groups: root — %d top-level test(s) in %d shard(s), 0 orphans, "
      "0 duplicates. Distribution: %s" % (len(tests), len(shards), root_reparto))
PY
    ;;

  run)
    G="${2:?usage: $0 run <group>}"
    # «group#shift»: the shift contributes its `-run`; the group, its packages. The union is checked by
    # `check`, as at the root: no test without a shift and none in two.
    SHARD=""
    case "${G}" in *"#"*) SHARD="${G#*#}"; G="${G%%#*}" ;; esac
    # ⛔ `-timeout` POR GRUPO, con el mismo patron de override que `parallel` doce lineas mas
    # abajo. Existe porque el reparto en turnos reparte el TRABAJO y no el RELOJ: `modules-sessions`
    # se estimo en ~17 min por mitad a 4 plazas, pero a 2 plazas son ~39 — y con el global de 35m
    # el `go test` se corta EL SOLO antes de terminar, matando el turno por la variable que los
    # turnos existian para eliminar. Las plazas del runner publico son el dato que NADIE ha medido,
    # asi que el timeout se pone donde cubre los dos mundos en vez de apostar por uno.
    TO="$(python3 -c 'import json,sys
d=json.load(open(sys.argv[1],encoding="utf-8"))
g=[x for x in d["groups"] if x["name"]==sys.argv[2]]
print((g[0].get("go_timeout_minutes") if g else None) or d.get("go_timeout_minutes",35))' "${SPEC}" "${G}")"
    # ⛔ `-parallel` PER GROUP. It inherits from GOMAXPROCS if not passed, and GOMAXPROCS now comes from the
    # cgroup QUOTA (Go 1.25+), not from the visible CPUs: a «4 vCPU» runner with quota 2 runs
    # TWO tests at a time however many are waiting. For a suite that waits on timers and I/O,
    # oversubscribing is correct and cheap. 0 = do not pass the flag (behavior as always).
    PAR="$(python3 -c 'import json,sys
d=json.load(open(sys.argv[1],encoding="utf-8"))
g=[x for x in d["groups"] if x["name"]==sys.argv[2]]
print((g[0].get("parallel") if g else None) or d.get("default_parallel",0))' "${SPEC}" "${G}")"
    PFLAG=""
    [ "${PAR}" -gt 0 ] 2>/dev/null && PFLAG="-parallel ${PAR}"
    # ⛔ The name is validated HERE and not inside the process substitution: the failure of
    # `$0 packages` inside `< <(...)` does NOT propagate, so a NONEXISTENT group
    # arrived with an empty list and was reported as «group without packages». Two different
    # causes with the same message is a cause nobody will find.
    python3 -c 'import json,sys;n=[g["name"] for g in json.load(open(sys.argv[1],encoding="utf-8"))["groups"]];sys.exit(0 if sys.argv[2] in n else 3)' "${SPEC}" "${G}" \
      || fail "unknown group: ${G} (declared groups: $("$0" groups))"
    mapfile -t LIST < <("$0" packages "${G}")
    [ "${#LIST[@]}" -gt 0 ] || fail "group ${G} is declared but matches no package with tests: its patterns are stale"
    say "group ${G}: ${#LIST[@]} package(s), go test -timeout ${TO}m"
    # ⛔ Go's -timeout BELOW the step ceiling, and with margin to compile:
    # the `-timeout` clock starts AFTER compiling with -race, so a
    # -timeout equal to the step ceiling guarantees that the ceiling wins and the dump of
    JS=""
    [ "${3:-}" = "--json" ] && JS="-json"
    RFLAG=""
    if [ -n "${SHARD}" ]; then
      TLIST="$(mktemp "${TMPDIR:-/tmp}/race-group-tests.XXXXXX")" || cannot "cannot create the group test list"
      group_tests "${G}" > "${TLIST}" || exit $?
      RE_RAW="$(python3 - "${SPEC}" "${G}" "${SHARD}" "${TLIST}" <<'PY'
import importlib.util
import json
import os
import sys

spec = json.load(open(sys.argv[1], encoding="utf-8"))
group_name, want = sys.argv[2:4]
group = [g for g in spec["groups"] if g["name"] == group_name][0]
shards = group.get("shards", [])
if want not in [s["name"] for s in shards]:
    print(0)
    sys.exit(0)
helper_spec = importlib.util.spec_from_file_location("test_name_shard", os.environ["SHARDER"])
sharder = importlib.util.module_from_spec(helper_spec)
helper_spec.loader.exec_module(sharder)
tests = [line.strip() for line in open(sys.argv[4], encoding="utf-8") if line.strip()]
try:
    assigned = sharder.assign("race-group:" + group_name, [s["name"] for s in shards], tests)
    print(1)
    print(sharder.expression(assigned[want]))
except ValueError as exc:
    print("race-groups: FAIL — " + str(exc), file=sys.stderr)
    sys.exit(1)
PY
      )" || exit $?
      mapfile -t RE_META <<< "${RE_RAW}"
      KNOWN="${RE_META[0]}"
      RE="${RE_META[1]:-}"
      [ "${KNOWN}" = 1 ] || fail "unknown shard in ${G}: ${SHARD}"
      [ -n "${RE}" ] || fail "shard ${SHARD} of group ${G} selects no test"
      check_run_expression_size "shard ${SHARD} of group ${G}" "${RE}"
      RFLAG="-run ${RE}"
      say "shard ${SHARD} of group ${G}" >&2
    fi
    # goroutines (the only thing that says WHERE it hung) never gets printed.
    # OLIVARES_RACE_DRYRUN=1 prints the command instead of running it: it is what lets
    # the bench check the ASSEMBLY without paying for a -race compile.
    if [ -n "${OLIVARES_RACE_DRYRUN:-}" ]; then
      printf 'go test -race -count=1 %s%s -timeout %sm' "${PFLAG}" "${RFLAG:+ $RFLAG}" "${TO}"
      printf ' %s' "${LIST[@]}"
      printf '\n'
      exit 0
    fi
    # shellcheck disable=SC2086 — PFLAG es "" o «-parallel N»: dos palabras a proposito.
    # --json: el workflow lo canaliza a un artefacto por grupo. Sin el, un rojo de grupo solo
    # deja el volcado del panic, y de un volcado se lee de mas (medido: acuse a dos tests sanos).
    # shellcheck disable=SC2086 — los tres flags son "" o varias palabras a proposito.
    go test -race -count=1 ${JS} ${PFLAG} ${RFLAG} -timeout "${TO}m" "${LIST[@]}"
    ;;

  root-shards)
    python3 -c 'import json,sys;print(json.dumps([s["name"] for s in json.load(open(sys.argv[1],encoding="utf-8"))["root_shards"]]))' "${SPEC}"
    ;;

  root-run)
    S="${2:?usage: $0 root-run <shard>}"
    TLIST="$(mktemp "${TMPDIR:-/tmp}/race-root-tests-list.XXXXXX")" || cannot "cannot create the root test list"
    root_tests > "${TLIST}"
    RE_RAW="$(python3 - "${SPEC}" "${S}" "${TLIST}" <<'PY'
import importlib.util
import json
import os
import sys

spec = json.load(open(sys.argv[1], encoding="utf-8"))
want = sys.argv[2]
shards = spec["root_shards"]
if want not in [s["name"] for s in shards]:
    print(0)
    sys.exit(0)
helper_spec = importlib.util.spec_from_file_location("test_name_shard", os.environ["SHARDER"])
sharder = importlib.util.module_from_spec(helper_spec)
helper_spec.loader.exec_module(sharder)
tests = [line.strip() for line in open(sys.argv[3], encoding="utf-8") if line.strip()]
root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(os.environ["SHARDER"]))))
try:
    seconds = sharder.read_seconds(os.path.join(root, spec["root_seconds"]),
                                   os.path.exists(os.path.join(root, ".olivares-public-export")))
    assigned = sharder.assign_by_seconds("race:" + spec["root_package"], [s["name"] for s in shards], tests, seconds)
    print(1)
    print(sharder.expression(assigned[want]))
    print(spec["root_go_timeout_minutes"])
    print(spec["root_step_ceiling_minutes"])
except OSError as exc:
    print("race-groups: COULD NOT LOOK — the root seconds: " + str(exc), file=sys.stderr)
    sys.exit(2)
except ValueError as exc:
    print("race-groups: FAIL — " + str(exc), file=sys.stderr)
    sys.exit(1)
PY
    )" || exit $?
    mapfile -t RE_META <<< "${RE_RAW}"
    KNOWN="${RE_META[0]}"
    RE="${RE_META[1]:-}"
    TO="${RE_META[2]:-}"
    CEIL="${RE_META[3]:-}"
    [ "${KNOWN}" = 1 ] || fail "unknown shard: ${S} (declared shards: $("$0" root-shards))"
    [ -n "${RE}" ] || fail "shard ${S} selects no test"
    check_run_expression_size "root shard ${S}" "${RE}"
    # ⛔ UN `-run` QUE NO CASA CON NADA SALE 0 Y PARECE VERDE. Se cuenta ANTES.
    GREP_RC=0
    n="$(grep -cE "${RE}" "${TLIST}")" || GREP_RC=$?
    case "${GREP_RC}" in
      0|1) ;;
      *) cannot "grep exited ${GREP_RC} counting the tests selected by root shard ${S}" ;;
    esac
    [ "${n}" -gt 0 ] || fail "shard ${S} selects no test"
    # ⛔ TO STDERR ON PURPOSE: in the workflow this output goes THROUGH A PIPE to the `tee` that
    # writes the .jsonl and to the progress awk. On stdout, this line would dirty the .jsonl
    # with text that is not JSON (the file the split is later recalibrated with) and
    # would also disappear from the log, because the awk only prints what matches. On stderr
    # it survives intact, which is where it has to be: it is the proof that the shift matched
    # tests and did not run empty.
    say "shard ${S}: ${n} top-level test(s), go test -timeout ${TO}m (step limit ${CEIL}m)" >&2
    if [ -n "${OLIVARES_RACE_DRYRUN:-}" ]; then
      printf 'cd cmd/olivares && go test -json -race -count=1 -timeout %sm -run %s .\n' "${TO}" "${RE}"
      exit 0
    fi
    cd cmd/olivares && go test -json -race -count=1 -timeout "${TO}m" -run "${RE}" .
    ;;

  *)
    cannot "usage: $0 {groups|packages <group>|check|run <group>|root-shards|root-run <shard>}"
    ;;
esac
