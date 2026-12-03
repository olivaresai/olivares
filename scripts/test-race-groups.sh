#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
#
# Bench of scripts/race-groups.sh. Each case MUTATES the specification in a copy and
# demands that the control kill it. A coverage control that has never seen an
# uncovered package has not shown that it knows how to see one.
set -euo pipefail
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"
SUT="${ROOT}/scripts/race-groups.sh"
_tmp_base="${TMPDIR:-/workspace/.olivares-tmptest}"
mkdir -p "${_tmp_base}"
TMP="$(mktemp -d "${_tmp_base}/racegroups.XXXXXX")"
trap 'rm -rf "${TMP}"' EXIT
pass=0; fail=0
ok()  { printf 'ok   %s\n' "$1"; pass=$((pass + 1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail + 1)); }

SPEC="${TMP}/spec.json"
stage() { cp "${ROOT}/scripts/race-groups.json" "${SPEC}"; }
run() {   # $1 = subcommand(s); leaves rc in $TMP/rc and stderr in $TMP/err
  local rc=0
  OLIVARES_RACE_GROUPS="${SPEC}" bash "${SUT}" "$@" >"${TMP}/out" 2>"${TMP}/err" || rc=$?
  echo "${rc}" >"${TMP}/rc"
}
rc() { cat "${TMP}/rc"; }
errhas() { grep -qF "$1" "${TMP}/err"; }

# (a) the live split is complete — if this fails, everything else lies
stage; run check
if [ "$(rc)" = 0 ] && grep -q 'CLEAN' "${TMP}/out"; then ok "the live partition covers the entire workspace"
else bad "the live partition should be CLEAN (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (a2) the check mode reads variables it defines itself, and the script runs under `set -u`: a deleted
# assignment (for example the one that creates the package list) dies with «unbound variable» and the
# control never runs. Name that cause, and require the strict mode that makes it fatal.
if grep -q '^set -euo pipefail' "${SUT}"; then ok "race-groups.sh runs under set -euo pipefail"
else bad "race-groups.sh must run under set -euo pipefail, or an unset variable passes silently"; fi
if errhas "unbound variable"; then bad "the check mode read a variable it never defined: $(grep -F 'unbound variable' "${TMP}/err" | head -1)"
else ok "the check mode defines every variable it reads (no unbound variable under set -u)"; fi

# The public workflow reads the same spec, but runs on the export's file set.
# Use the curator's manifest, never a second list of private modules.
# export-closure: hub-only scripts/export-public.sh — the curator exists only in the development tree
if [ -f "${ROOT}/scripts/export-public.sh" ]; then
  bash "${ROOT}/scripts/export-public.sh" --manifest > "${TMP}/manifest"
  python3 - "${ROOT}" "${TMP}/public" "${TMP}/manifest" <<'PY'
import json, shutil, subprocess, sys
from pathlib import Path

root, public, manifest = map(Path, sys.argv[1:])
for name in manifest.read_text().splitlines():
    target = public / name
    target.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(root / name, target)
# The curator generates this marker after copying its manifest.
(public / ".olivares-public-export").touch()
# Like the export, retain only workspace members present in its file set.
# Let Go parse and edit its own format.
work = json.loads(subprocess.check_output(['go', 'work', 'edit', '-json'], cwd=public))
drop = ['-dropuse=' + item['DiskPath'] for item in work['Use']
        if not (public / item['DiskPath']).is_dir()]
if drop:
    subprocess.run(['go', 'work', 'edit', *drop], cwd=public, check=True)
PY
  public_rc=0
  OLIVARES_RACE_GROUPS="${TMP}/public/scripts/race-groups.json" \
    bash "${TMP}/public/scripts/race-groups.sh" check \
    > "${TMP}/public-out" 2> "${TMP}/public-err" || public_rc=$?
  if [ "${public_rc}" = 0 ] && grep -q 'CLEAN' "${TMP}/public-out"; then
    ok "the public export partition covers the curator's complete file set"
  else
    bad "public export partition (rc=${public_rc}: $(head -1 "${TMP}/public-err"))"
  fi
  # A group the export withholds whole (modules-finops: the curator ships none of modules/finops) owns nothing
  # there, so the exported matrix leaves it out, and every other group stays in it.
  withheld="$(sed -n 's/^race-groups: warning — group \([^ ]*\) is withheld whole.*/\1/p' "${TMP}/public-out" | sort)"
  if (cd "${TMP}/public" && OLIVARES_RACE_GROUPS="${TMP}/public/scripts/race-groups.json" bash scripts/race-groups.sh groups) \
       > "${TMP}/public-groups" 2> "${TMP}/public-groups-err" \
     && python3 - "${TMP}/public/scripts/race-groups.json" "${TMP}/public-groups" "${withheld}" <<'PY'
import json, sys
spec = json.load(open(sys.argv[1], encoding="utf-8"))
listed = {name.split("#")[0] for name in json.load(open(sys.argv[2], encoding="utf-8"))}
withheld = set(sys.argv[3].split())
sys.exit(0 if "modules-finops" in withheld and listed == {g["name"] for g in spec["groups"]} - withheld else 1)
PY
  then ok "the exported matrix leaves out exactly the groups the export withholds whole (modules-finops among them)"
  else bad "the exported matrix does not match its withheld groups (withheld: ${withheld:-none}; $(head -c 300 "${TMP}/public-groups" 2>/dev/null))"; fi
  # The allowance is the group's own declaration: without it, the same missing directory is a stale pattern.
  python3 - "${TMP}/public/scripts/race-groups.json" "${TMP}/public-undeclared.json" <<'PY'
import json, sys
spec = json.load(open(sys.argv[1], encoding="utf-8"))
for g in spec["groups"]:
    if g["name"] == "modules-finops":
        g.pop("absent_when_unpublished")
json.dump(spec, open(sys.argv[2], "w", encoding="utf-8"))
PY
  undeclared_rc=0
  OLIVARES_RACE_GROUPS="${TMP}/public-undeclared.json" bash "${TMP}/public/scripts/race-groups.sh" check \
    > /dev/null 2> "${TMP}/public-undeclared-err" || undeclared_rc=$?
  if [ "${undeclared_rc}" = 1 ] && grep -qF "pattern matching NO package (stale): github.com/olivaresai/olivares/modules/finops/..." "${TMP}/public-undeclared-err"; then
    ok "an undeclared withheld group is still a stale pattern in the export"
  else bad "the export accepted a withheld group nobody declared (rc=${undeclared_rc}: $(head -1 "${TMP}/public-undeclared-err"))"; fi
elif [ -f "${ROOT}/.olivares-public-export" ]; then
  echo "SKIP export comparison: curation tooling is absent from the public tree"
else
  bad "cannot compare the public partition: source curation tooling is missing"
fi

# The rule itself (scripts/lib/test_name_shard.py withheld_groups), on throwaway trees: only the exported snapshot
# withholds, only a group whose every pattern is declared and absent, and modules-compliance the day the export
# drops modules/compliance as it dropped modules/finops.
if python3 - "${ROOT}/scripts/lib/test_name_shard.py" "${TMP}/rule" <<'PY'
import importlib.util, os, sys
helper = importlib.util.spec_from_file_location("test_name_shard", sys.argv[1])
lib = importlib.util.module_from_spec(helper)
helper.loader.exec_module(lib)
tree = sys.argv[2]
P = "github.com/olivaresai/olivares/modules/"
spec = {"groups": [
    {"name": "modules-compliance", "patterns": [P + "compliance/..."], "absent_when_unpublished": [P + "compliance/..."]},
    {"name": "modules-finops", "patterns": [P + "finops/..."]},
    {"name": "modules-mid", "patterns": [P + "evals/...", P + "catalog/..."], "absent_when_unpublished": [P + "evals/..."]},
]}
os.makedirs(os.path.join(tree, "modules", "catalog"))
os.makedirs(os.path.join(tree, "scripts"))
cases = []
cases.append(("no marker: not the export", lib.withheld_groups(spec, tree) == set()))
open(os.path.join(tree, ".olivares-public-export"), "w").close()
cases.append(("declared, directory gone: withheld", lib.withheld_groups(spec, tree) == {"modules-compliance"}))
os.makedirs(os.path.join(tree, "modules", "compliance"))
cases.append(("declared, directory present: raced", lib.withheld_groups(spec, tree) == set()))
open(os.path.join(tree, "scripts", "export-public.sh"), "w").close()
os.rmdir(os.path.join(tree, "modules", "compliance"))
cases.append(("the development tree withholds nothing", lib.withheld_groups(spec, tree) == set()))
bad = [name for name, held in cases if not held]
print("withheld_groups: " + ("; ".join(bad) if bad else "%d cases hold" % len(cases)), file=sys.stderr if bad else sys.stdout)
sys.exit(1 if bad else 0)
PY
then ok "withheld_groups: only the export, only a group declared whole and gone (modules-compliance once withheld)"
else bad "withheld_groups misjudges a tree"; fi

# (b) ⛔ THE CASE THE ASSIGNMENT ASKS FOR: a package outside every group is red.
#     The whole connectors group is removed — 178 packages are left with no owner.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["groups"] = [g for g in d["groups"] if g["name"] != "connectors"]
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "belong to NO group"; then ok "mutant (an entire group removed → orphan packages) is killed"
else bad "orphan packages not detected (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (c) and with a SINGLE uncovered package, not 178: the control cannot need a
#     big hole to see it.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
for g in d["groups"]:
    if g["name"] == "sdk-and-tools":
        # sdk/plugin is a module of its own: without its pattern ONE package is left with no owner
        g["patterns"] = [x for x in g["patterns"] if x != "github.com/olivaresai/olivares/sdk/..."]
        g["patterns"] += ["github.com/olivaresai/olivares/sdk/event/...",
                          "github.com/olivaresai/olivares/sdk/model/...",
                          "github.com/olivaresai/olivares/sdk/netbind/...",
                          "github.com/olivaresai/olivares/sdk/siemwire/...",
                          "github.com/olivaresai/olivares/sdk/plugin/...",
                          "github.com/olivaresai/olivares/sdk/scaffold/..."]
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "belong to NO group"; then ok "mutant (ONE uncovered package) is killed"
else bad "a single orphan package went undetected (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (d) a pattern that no longer matches anything declares coverage that does not exist
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["groups"][0]["patterns"].append("github.com/olivaresai/olivares/core/no-longer-exists/...")
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "stale"; then ok "mutant (stale pattern) is killed"
else bad "stale pattern not detected (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# Even a declared export omission must still match in the development tree.
if [ -f "${ROOT}/scripts/export-public.sh" ]; then
  python3 - "${SPEC}" <<'PY'
import json, sys
from pathlib import Path

path = Path(sys.argv[1])
spec = json.loads(path.read_text())
group = spec["groups"][0]
group.setdefault("absent_when_unpublished", []).append(group["patterns"][-1])
path.write_text(json.dumps(spec))
PY
  run check
  if [ "$(rc)" = 1 ] && errhas "pattern matching NO package (stale)"; then
    ok "a public-only omission cannot mask a missing development package"
  else bad "the development tree accepted a missing package as an export omission"; fi
fi

# (e) and the SAME staleness in the EXCLUSIONS list: an exclusion that no longer
#     excludes anything is an excuse written for a problem that went away.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["excluded"].append({"pattern": "github.com/olivaresai/olivares/no/such/...", "reason": "test"})
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "stale"; then ok "mutant (stale exclusion) is killed"
else bad "stale exclusion not detected (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (f) the same pattern in two groups: the longest wins and the other lies
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["groups"][1]["patterns"].append(d["groups"][0]["patterns"][0])
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "two groups"; then ok "mutant (pattern duplicated across two groups) is killed"
else bad "duplicate not detected (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (f-bis) renaming a group CANNOT silently disable `task test:cloud`:
#     the workflow's `if:` compares with cloud_task_group, and an `if:` that does not match
#     is SKIPPED — and being skipped reads as green.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
for g in d["groups"]:
    if g["name"] == d["cloud_task_group"]:
        g["name"] = g["name"] + "-renombrado"
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "cloud_task_group"; then ok "mutant (renamed cloud group) is killed"
else bad "the rename would disable task test:cloud without a failure (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (g) an UNKNOWN group and an EMPTY group are different causes and have different messages
stage; run run no-such-group
if [ "$(rc)" = 1 ] && errhas "unknown group"; then ok "unknown group is reported as such"
else bad "unknown group incorrectly reported (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (h) without a specification no verdict is invented
stage; rm -f "${SPEC}"; run check
if [ "$(rc)" = 2 ] && errhas "COULD NOT LOOK"; then ok "missing specification reports COULD NOT LOOK, not a pass"
else bad "missing spec should return rc=2 (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (i) the assembly of the command: -race, -count=1 and the specification's -timeout
stage
OLIVARES_RACE_GROUPS="${SPEC}" OLIVARES_RACE_DRYRUN=1 bash "${SUT}" run heavy-stores >"${TMP}/dry" 2>&1 || true
if grep -q -- '-race' "${TMP}/dry" && grep -q -- '-count=1' "${TMP}/dry" && grep -qE -- '-timeout [0-9]+m' "${TMP}/dry"; then
  ok "the command includes -race, -count=1 and -timeout in minutes"
else bad "incomplete command assembly: $(tail -1 "${TMP}/dry" | cut -c1-90)"; fi

# (j) and Go's -timeout goes BELOW the step's ceiling, which is precisely what
#     killed race-root: its clock starts AFTER compiling with -race.
ceil="$(python3 -c 'import json;print(json.load(open("scripts/race-groups.json"))["step_ceiling_minutes"])')"
gto="$(python3 -c 'import json;print(json.load(open("scripts/race-groups.json"))["go_timeout_minutes"])')"
if [ "${gto}" -lt "${ceil}" ]; then ok "go_timeout (${gto}m) < step ceiling (${ceil}m): leaves time to compile"
else bad "go_timeout ${gto}m leaves no margin below ceiling ${ceil}m — this is the race-root defect"; fi

# (j2) A group sized from a measured race factor holds it: a shard's recorded non-race minutes
#      times the worst factor measured fits inside its Go timeout (a cut shard reports nothing
#      about its tests), and times the normal factor inside half of it. Every declared shard's
#      estimate fits inside its timeout too. heavy-stores and modules-governance carry the factors
#      of race-full 43276052259 (worst) and the hosted run 35136307725 (normal).
sizing="$(python3 - scripts/race-groups.json <<'PY'
import json, sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
problems, sized = [], []
for g in d["groups"]:
    timeout = g.get("go_timeout_minutes") or d["go_timeout_minutes"]
    for s in g.get("shards", []):
        if s.get("minutes_est", 0) >= timeout:
            problems.append("%s#%s estimated %s min, not inside its %s-minute timeout" % (g["name"], s["name"], s["minutes_est"], timeout))
    if "race_factor_worst" in g:
        sized.append(g["name"])
        for s in g["shards"]:
            nonrace = s.get("nonrace_minutes")
            if nonrace is None:
                problems.append("%s#%s has no nonrace_minutes to size it by" % (g["name"], s["name"]))
                continue
            if nonrace * g["race_factor_worst"] >= timeout:
                problems.append("%s#%s: %s x %s = %.1f min at the worst factor, not inside %s" % (g["name"], s["name"], nonrace, g["race_factor_worst"], nonrace * g["race_factor_worst"], timeout))
            if nonrace * g["race_factor_normal"] > timeout / 2:
                problems.append("%s#%s: %.1f min at the normal factor, over half the %s-minute timeout" % (g["name"], s["name"], nonrace * g["race_factor_normal"], timeout))
for name in ("heavy-stores", "modules-governance"):
    if name not in sized:
        problems.append("%s carries no measured race factor to size its shards by" % name)
print("; ".join(problems) if problems else "OK " + " ".join(sized))
PY
)"
case "${sizing}" in
  OK*) ok "the groups sized by a measured race factor fit their Go timeout at the worst factor (${sizing#OK })" ;;
  *) bad "race group sizing: ${sizing}" ;;
esac

# ── THE ROOT PACKAGE'S SPLIT (`-run`) ─────────────────────────────────────────────
# A `-run` that matches nothing EXITS 0. An empty generated shard would report success
# without running a test; scripts/test-generated-shards.sh proves that refusal and exact coverage.

# (n) the root's -timeout also goes BELOW its ceiling
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["root_go_timeout_minutes"] = d["root_step_ceiling_minutes"]
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "leaves no headroom"; then ok "mutant (Go timeout equal to the ceiling) is killed"
else bad "equal timeouts passed (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (o) With three generated shards, at least one must exceed the 30% share limit.
#     This keeps the balance guard itself under test after the hand-kept lists are gone.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["root_shards"] = d["root_shards"][:3]
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "an oversized shard"; then ok "mutant (three generated root shards) is killed by max_shard_share"
else bad "the oversized generated shard passed (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (p) and a stale exclusion WITHOUT the «absent from the published» mark is still red:
#     the mark cannot become the comfortable way to silence any staleness.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d["excluded"].append({"pattern": "github.com/olivaresai/olivares/no/such/...", "reason": "test"})
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "stale"; then ok "a stale exclusion WITHOUT the marker still fails"
else bad "the marker became a wildcard (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (q) a duration saved against a group that no longer exists is the figure with which the
#     next split would be rebalanced: tying it to a dead one is worse than not having it.
stage
python3 - "${SPEC}" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
d.setdefault("measured_run", {}).setdefault("minutes", {})["group-that-no-longer-exists"] = 12.3
json.dump(d, open(p, "w", encoding="utf-8"))
PY
run check
if [ "$(rc)" = 1 ] && errhas "no longer exists"; then ok "mutant (duration bound to a removed group) is killed"
else bad "the stale measurement passed (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (t) a group whose `go_timeout_minutes` exceeds the STEP's ceiling. Without the per-group guard the
#     field would be decoration: the step's clock kills the job before Go says why, and
#     the diagnosis is lost, which is the expensive part. Mirror of the case the root already covers.
stage
python3 - "${SPEC}" <<'PYT'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
ceiling = d.get("step_ceiling_minutes", 45)
for g in d["groups"]:
    if g.get("go_timeout_minutes") is not None:
        g["go_timeout_minutes"] = ceiling          # >= ceiling: zero margin
        json.dump(d, open(p, "w", encoding="utf-8"))
        sys.exit(0)
raise SystemExit("no group declares go_timeout_minutes: the case cannot construct its mutant")
PYT
run check
if [ "$(rc)" = 1 ] && errhas "no headroom below the step limit"; then ok "mutant (group timeout with no margin below the ceiling) is killed"
else bad "a group go_timeout without margin passed (rc=$(rc): $(head -1 "${TMP}/err"))"; fi

# (split) what race-full races a turn at a time: the root package and the packages of a group
#     with shards, never one of a group without them; a group that loses its shards leaves it.
stage; run split
if [ "$(rc)" = 0 ] && grep -qx 'github.com/olivaresai/olivares/cmd/olivares' "${TMP}/out" \
  && grep -qx 'github.com/olivaresai/olivares/core/auth' "${TMP}/out" \
  && ! grep -q '^github.com/olivaresai/olivares/modules/health' "${TMP}/out"; then
  ok "split names the root package and the packages of groups with shards"
else bad "split (rc=$(rc): $(head -1 "${TMP}/err"))"; fi
stage
python3 - "${SPEC}" <<'PYT'
import json, sys
p = sys.argv[1]
d = json.load(open(p, encoding="utf-8"))
for g in d["groups"]:
    if g["name"] == "core-hot":
        del g["shards"]
json.dump(d, open(p, "w", encoding="utf-8"))
PYT
run split
if [ "$(rc)" = 0 ] && ! grep -q '^github.com/olivaresai/olivares/core/auth$' "${TMP}/out"; then
  ok "mutant (core-hot without shards) leaves core/auth out of split"
else bad "split ignores a group's shards (rc=$(rc))"; fi

# (pr-ci) The union check must run on the pull request that adds a test. It ran only after the
#     merge until 2026-10-13, so tests added by two pull requests reached main in no shard and
#     the next public race-full failed. Removing the step has to turn this bench red.
# pr-ci runs the shared lint task; require both links to the union check.
rg_public="$(awk '/^  lint:public:$/{on=1;next} on && /^  [A-Za-z0-9_:-]+:$/{on=0} on' "${ROOT}/Taskfile.yml")"
if grep -qE '^[[:space:]]+run: (task lint:public|python3 -I scripts/run-all-checks\.py --task lint:public)$' "${ROOT}/.github/workflows/pr-ci.yml" \
   && grep -qE '^[[:space:]]+- task: lint:race-groups$' <<<"${rg_public}"; then
  ok "pr-ci runs the race-groups union check through lint:public on every pull request"
else bad "pr-ci's lint:public -> lint:race-groups wiring failed: a new test could reach main in no race shard"; fi

# pr-check is omitted from the public export. Development runs the union control through
# lint:pr-fast in the required check: pr-check's light-go-checks job, whose pr-lint-fast steps are
# named «pr-lint-fast / …» and which `check` needs. Keep this bench tied to that job and task.
# export-closure: hub-only .github/workflows/pr-check.yml — guarded by its presence below
# The task is the command of a pr-lint-fast step, as one line (`run: task lint:pr-fast` or
# `run: python3 -I scripts/run-all-checks.py --task lint:pr-fast`) or as a line of a multi-line block:
# the step computes the migration base first.
pr_check_runs_pr_fast() {   # $1 = a pr-check workflow file
  # A step name or a comment cannot stand in for the executable command.
  python3 - "$1" <<'PY'
import sys
from pathlib import Path
import yaml

jobs = yaml.safe_load(Path(sys.argv[1]).read_text())["jobs"]
accepted = (
    ["task lint:pr-fast"],
    ["python3 -I scripts/run-all-checks.py --task lint:pr-fast"],
    ['OLIVARES_MIGRATION_BASE="$(git merge-base HEAD "origin/$BASE_REF")"',
     "export OLIVARES_MIGRATION_BASE", "task lint:pr-fast"],
    ['OLIVARES_MIGRATION_BASE="$(git merge-base HEAD "origin/$BASE_REF")"',
     "export OLIVARES_MIGRATION_BASE", "python3 -I scripts/run-all-checks.py --task lint:pr-fast"],
)
needed = jobs.get("check", {}).get("needs", [])
active = []
for name, job in jobs.items():
    # A job the required check does not need, one that may fail, or one that skips pull requests proves nothing.
    if name not in needed or "continue-on-error" in job or "github.event_name == 'pull_request'" not in str(job.get("if", "")):
        continue
    for step in job.get("steps", []):
        if not str(step.get("name", "")).startswith("pr-lint-fast / ") or "continue-on-error" in step:
            continue
        # Each check step of the job runs whatever the one before it did, and nothing else decides it.
        if step.get("if", "${{ !cancelled() }}") != "${{ !cancelled() }}":
            continue
        if step.get("run", "").strip().splitlines() in accepted:
            active.append(name)
sys.exit(0 if len(active) == 1 else 1)
PY
}
if [ -f "${ROOT}/.github/workflows/pr-check.yml" ]; then
  rg_task="$(awk '/^  lint:pr-fast:$/{on=1;next} on && /^  [A-Za-z0-9_:-]+:$/{on=0} on' "${ROOT}/Taskfile.yml")"
  if pr_check_runs_pr_fast "${ROOT}/.github/workflows/pr-check.yml" \
     && grep -qE '^[[:space:]]+- task: lint:race-groups$' <<<"${rg_task}"; then
    ok "pr-check runs the race-groups union check on every development pull request"
  else bad "pr-check's race-groups wiring failed"; fi
  # The reader itself: the one-line form passes, and a pr-check without the task, or whose
  # check does not need the job, fails.
  sed -E 's#^([[:space:]]+)(task lint:pr-fast|python3 -I scripts/run-all-checks\.py --task lint:pr-fast)$#\1true#' "${ROOT}/.github/workflows/pr-check.yml" >"${TMP}/no-pr-fast.yml"
  cat >"${TMP}/one-line.yml" <<'YAML'
jobs:
  light-go-checks:
    if: x && github.event_name == 'pull_request'
    steps:
      - name: pr-lint-fast / fast lint
        if: ${{ !cancelled() }}
        run: task lint:pr-fast
  check:
    needs: [light-go-checks]
YAML
  sed -E 's#needs: \[light-go-checks\]#needs: []#' "${TMP}/one-line.yml" >"${TMP}/not-needed.yml"
  if pr_check_runs_pr_fast "${TMP}/one-line.yml" && ! pr_check_runs_pr_fast "${TMP}/no-pr-fast.yml" \
     && ! pr_check_runs_pr_fast "${TMP}/not-needed.yml"; then
    ok "mutants (pr-lint-fast without lint:pr-fast; a job check does not need) are red; the one-line form is green"
  else bad "the pr-check wiring reader misjudges a one-line step, a step without the task or a job check does not need"; fi
fi

echo "race-groups selftest: ${pass} passed, ${fail} failed"
[ "${fail}" -eq 0 ]
