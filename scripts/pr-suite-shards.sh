#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# pr-suite-shards.sh — READ the declared partition of the pull-request functional suite,
# and run one shard of it.
#
# The partition itself lives in .github/ci/pr-suite-shards.txt and nowhere else. This script is
# the only reader: the workflow, the Taskfile leg and the gate all go through it, so
# there is one parser to be right rather than three to agree.
#
# Subcommands:
#   shards                  the shard names, one per line, in the order they are declared
#   matrix                  the same names as a JSON array
#   packages <shard>        the import paths that shard owns, one per line
#   legs <shard>            the Taskfile legs that shard runs after its packages
#   groups <shard>          the name groups that shard runs, as `<package> <group>` lines
#   partitioned             the packages that `group` records split, one per line
#   tests <package>         the top-level Test/Fuzz/Example functions of that package
#   run-expr <pkg> <group>  the `-run` expression that group resolves to
#   number <key>            a declared clock: go-timeout-minutes | step-ceiling-minutes |
#                           job-ceiling-minutes
#   run [shard]             `go test` over that shard's packages, then its name groups,
#                           then its legs. The shard may come from OLIVARES_TEST_SHARD
#                           instead of the argument. Every `go test` is given the declared
#                           go-timeout-minutes, times OLIVARES_SHARD_CLOCK_FACTOR (a positive
#                           whole number, default 1: only the scheduled batteries set it), or
#                           what is left of the step ceiling times the factor, whichever is less.
#
# A NAME GROUP splits ONE package across shards by generated test NAME, for the case no
# package-level split reaches: a single package longer than the job that carries it. The
# declared groups share one deterministic SHA-256 assignment, emitted as fully anchored exact
# names. Adding a test needs no spec edit and moves no existing test. `-run` selects fuzz
# targets and examples too, so they are in the same universe.
#
# THE PACKAGE UNIVERSE is enumerated module by module, because `go test ./...` in a
# workspace only covers the CURRENT module (golang/go#50745) — the same reason
# scripts/go-work-each.sh exists. Only packages WITH tests are listed: a package without
# tests contributes no coverage and only lengthens the command line.
#
# OLIVARES_PR_SUITE_SHARDS overrides the spec path, OLIVARES_PR_SUITE_PACKAGES overrides
# the universe with a file of import paths, and OLIVARES_PR_SUITE_TESTS overrides the test
# universe with a file of `<import path> <function>` lines. The three exist for the mutation
# battery, which must be able to build a tree with a package in two shards, or a test in
# none, without creating either. `run` PRINTS which universe it used: an override that
# stayed quiet is an override nobody notices.
#
# `partition <package>` prints the shards that split one package by name, in declaration
# order, so a caller builds a matrix from this file instead of typing the shard names a
# second time. OLIVARES_SHARD_JSON=1 makes `run` pass -json to every `go test` and send its
# own progress to stderr, so its stdout is exactly the event stream a scheduled report reads.
set -uo pipefail
# Every test is built with the test-only tag olivares_testabi, which no release build sets: with it a test
# may cap the Landlock ABI (OLIVARES_TEST_LANDLOCK_ABI), so the paths of ABI 1 and 2 run on the runner's
# newer kernel instead of skipping (and CI's skip policy refuses that skip).
TAG_ARGS=(-tags olivares_testabi)

SCRIPT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT="${OLIVARES_ROOT:-$SCRIPT_ROOT}"
cd "$ROOT" || { echo "pr-suite-shards: COULD NOT LOOK — cannot enter $ROOT" >&2; exit 2; }

SPEC="${OLIVARES_PR_SUITE_SHARDS:-.github/ci/pr-suite-shards.txt}"
SHARDER="$SCRIPT_ROOT/scripts/lib/test_name_shard.py"
SPEC_TESTS="${OLIVARES_PR_SUITE_TESTS:-}"
# ⛔ ONE ARGUMENT, NOT ONE COMMAND LINE. Linux caps a SINGLE argv entry at MAX_ARG_STRLEN —
# 32 pages, 131072 bytes — independently of ARG_MAX, and a generated exact-name expression is
# the one that grows with the tree. The limit is checked where it can still be read as a
# partition problem; over it, `exec` fails with a message about the argument list and never
# about the tests.
RUN_EXPR_LIMIT=100000
# Where `go list` writes its diagnosis, so that the refusal can carry it. One file for the
# whole run, removed by the EXIT trap below.
GOLIST_ERR=""
fail()   { printf 'pr-suite-shards: FAIL — %s\n' "$*" >&2; exit 1; }
cannot() { printf 'pr-suite-shards: COULD NOT LOOK — %s\n' "$*" >&2; exit 2; }
[ -r "$SHARDER" ] || cannot "cannot read $SHARDER"
export SHARDER
# In JSON mode the caller's stdout is the report's event stream, so progress goes to stderr:
# one prose line there is one artifact error in the development suite's report.
say() {
  if [ "${OLIVARES_SHARD_JSON:-0}" = 1 ]; then
    printf '%s\n' "$*" >&2
  else
    printf '%s\n' "$*"
  fi
}

[ -r "$SPEC" ] || cannot "cannot read $SPEC"
command -v python3 >/dev/null 2>&1 || cannot "python3 is not on PATH"

# ── The universe ──────────────────────────────────────────────────────────────────────
# A file given by the caller, or `go list` module by module. The two are never mixed.
universe() {
  if [ -n "${OLIVARES_PR_SUITE_PACKAGES:-}" ]; then
    [ -r "$OLIVARES_PR_SUITE_PACKAGES" ] ||
      cannot "OLIVARES_PR_SUITE_PACKAGES=$OLIVARES_PR_SUITE_PACKAGES is not readable"
    grep -v '^[[:space:]]*$' "$OLIVARES_PR_SUITE_PACKAGES" | LC_ALL=C sort -u
    return
  fi
  [ -f go.work ] || cannot "go.work is not at $ROOT and no package file was given"
  command -v go >/dev/null 2>&1 || cannot "no Go toolchain: the packages cannot be enumerated"
  local m mods raw rc=0
  mods="$(go work edit -json | sed -n 's/.*"DiskPath": "\(.*\)".*/\1/p')" ||
    cannot "go work edit could not say which modules this workspace has"
  [ -n "$mods" ] || cannot "go.work names no module: there is no universe to enumerate"
  raw="$(mktemp "${TMPDIR:-/tmp}/pr-suite-walk.XXXXXX")" ||
    cannot "cannot create a scratch file for the module walk"
  # ⛔ THE WALK IS NOT THE LEFT SIDE OF A PIPELINE. It used to be, and a `cannot` inside it
  # exited only the subshell: the module that failed and every module after it vanished, the
  # PARTIAL universe reached the caller, and a partition of what could be read certified
  # itself as a partition of the suite.
  while IFS= read -r m; do
    [ -n "$m" ] || continue
    ( cd "$m" && go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./... ) >> "$raw" ||
      { rm -f "$raw"; cannot "go list failed in $m: the universe cannot be finished, so none of it can be certified"; }
  done <<< "$mods"
  # ⛔ THE WRITE IS NOT THE LAST COMMAND. `rm` used to return 0 and swallow a failed sort:
  # some packages reached the caller, the shard ran them and said success. rc 1 is grep's
  # "no lines", which the empty check below reports as its own refusal.
  grep -v '^[[:space:]]*$' "$raw" | LC_ALL=C sort -u || rc=$?
  rm -f "$raw"
  [ "$rc" -le 1 ] ||
    cannot "writing the universe failed (the pipeline exited $rc): a partial universe cannot be certified"
}

universe_source() {
  if [ -n "${OLIVARES_PR_SUITE_PACKAGES:-}" ]; then
    printf 'the file %s\n' "$OLIVARES_PR_SUITE_PACKAGES"
  else
    printf 'go list over the go.work modules\n'
  fi
}

# ── The tests of one package ──────────────────────────────────────────────────────────
# What `-run` can select: the top-level Test, Fuzz and Example functions. Read from the
# SOURCE and never from `go test -list`, which LINKS the test binary — minutes for the two
# packages this exists for. `go list` applies the same build constraints as `go test`, so a
# file behind a build tag is out of the universe here exactly as it is out of the run, and it
# compiles nothing.
#
# ⛔ THE NAME IS READ TO ITS END, NEVER TO THE END OF A CHARACTER CLASS. `[A-Za-z0-9_]*`
# stops at the first rune it does not cover, so `func TestUeberSync` with a non-ASCII letter
# collapsed to the bare name `Test`: one name invented, one real test dropped, and the gate
# certifying the loss because it shares this enumerator. Worse, WHICH runes a class covers
# depends on the locale and on the `grep` the machine has — the same package enumerated one
# way on a laptop and another on a runner. The parse below has neither property, and a `func
# Test…` line it cannot read whole is a refusal with its file and its line, not a guess.
#
# TestMain is not a test but the binary's entry point: `-run` never selects it and it always
# runs, so counting it would inflate every group by one. Go's own rule for the rest is that
# the rune after Test, Fuzz or Example is not a lower-case letter, so TestifyHelper is a
# helper and not a test.
#
# An EMPTY answer is a fact about the package — it has no test — and the caller decides
# whether that is a finding. An INABILITY is never that answer: every way this function can
# fail to look ends in COULD NOT LOOK with the reason.
# ⛔ GO'S OWN LAST LINE, APPENDED TO THE REFUSAL. "no space left on device" and "is not in
# std" are two different things to do next, and discarding go's stderr made them the same
# sentence. Nothing here can decide which one it is; the message must carry it instead.
golist_reason() {
  local last
  { [ -n "$GOLIST_ERR" ] && [ -s "$GOLIST_ERR" ]; } || return 0
  # The last line, with its leading indentation removed: go indents the continuation of a
  # multi-line diagnosis, and a tab in the middle of a refusal reads as a broken message.
  last="$(tail -1 "$GOLIST_ERR" | sed 's/^[[:space:]]*//')"
  [ -n "$last" ] || return 0
  printf ' — go said: %s' "$last"
}

package_tests() {
  local pkg="$1" dir files out cannots bads grc
  if [ -n "$SPEC_TESTS" ]; then
    [ -r "$SPEC_TESTS" ] || cannot "OLIVARES_PR_SUITE_TESTS=$SPEC_TESTS is not readable"
    awk -v p="$pkg" '$1 == p && $2 != "TestMain" { print $2 }' "$SPEC_TESTS" | LC_ALL=C sort -u ||
      cannot "cannot read OLIVARES_PR_SUITE_TESTS=$SPEC_TESTS for $pkg"
    return 0
  fi
  command -v go >/dev/null 2>&1 ||
    cannot "no Go toolchain: the tests of $pkg cannot be enumerated"
  if [ -z "$GOLIST_ERR" ]; then
    GOLIST_ERR="$(mktemp "${TMPDIR:-/tmp}/pr-suite-golist.XXXXXX")" ||
      cannot "cannot create a scratch file for go list's diagnosis"
  fi
  dir="$(go list -f '{{.Dir}}' "$pkg" 2>"$GOLIST_ERR")" ||
    cannot "go list could not locate $pkg: a group names a package this tree cannot resolve$(golist_reason)"
  { [ -n "$dir" ] && [ -d "$dir" ]; } ||
    cannot "go list could not locate $pkg: it named no directory that exists"
  files="$(go list -f '{{range .TestGoFiles}}{{.}}
{{end}}{{range .XTestGoFiles}}{{.}}
{{end}}' "$pkg" 2>"$GOLIST_ERR")" ||
    cannot "go list could not read the test files of $pkg$(golist_reason)"
  # grep says 1 for "every line was blank" and 2 or more for "could not look". The second
  # used to be folded into the first and then into `return 0`: a failed read was reported
  # as a package with no tests.
  grc=0
  files="$(printf '%s\n' "$files" | grep -v '^[[:space:]]*$')" || grc=$?
  case "$grc" in
    0) ;;
    1) files="" ;;
    *) cannot "cannot filter the test files of $pkg: grep exited $grc, so a failed read would call the package testless" ;;
  esac
  [ -n "$files" ] || return 0

  out="$(PKG_DIR="$dir" PKG_FILES="$files" python3 - <<'PY'
import os, re, sys

directory = os.environ["PKG_DIR"]
files = [f for f in os.environ["PKG_FILES"].split("\n") if f.strip()]

# A declaration this reader will account for: `func`, space or tab, the whole name, then the
# parameter list. The name runs to the first character that cannot be part of one, and the
# class is written as an exclusion so that no alphabet is left out of it.
HEAD = re.compile(r"^func[ \t]+(Test|Fuzz|Example)")
DECL = re.compile(r"^func[ \t]+([^\s(\[{]+)[ \t]*\(")

names, bad = set(), []
for name in files:
    try:
        with open(os.path.join(directory, name), encoding="utf-8") as fh:
            lines = fh.readlines()
    except (OSError, UnicodeDecodeError) as exc:
        print("CANNOT %s cannot be read as UTF-8 Go source: %s" % (name, exc))
        continue
    for n, line in enumerate(lines, 1):
        head = HEAD.match(line)
        if not head:
            continue
        decl = DECL.match(line)
        if not decl:
            bad.append("%s:%d: %s" % (name, n, line.rstrip()))
            continue
        ident = decl.group(1)
        rest = ident[len(head.group(1)):]
        if rest and rest[0].islower():
            continue          # TestifyHelper is a helper; Go does not run it either
        if ident == "TestMain":
            continue          # the binary's entry point, which -run never selects
        names.add(ident)

for b in bad:
    print("BAD " + b)
for nm in sorted(names):
    print("NAME " + nm)
PY
  )" || cannot "the test enumerator failed to run over $pkg"

  cannots="$(printf '%s\n' "$out" | sed -n 's/^CANNOT //p')" ||
    cannot "cannot inspect the test enumeration of $pkg: a failed read would call an unreadable file clean"
  [ -z "$cannots" ] || cannot "$(printf '%s\n' "$cannots" | head -1)"
  bads="$(printf '%s\n' "$out" | sed -n 's/^BAD //p')" ||
    cannot "cannot inspect the test enumeration of $pkg for refused names: a failed read would call a refused name absent"
  if [ -n "$bads" ]; then
    printf 'pr-suite-shards: FAIL — %s declares a test this reader will not guess at:\n' "$pkg" >&2
    printf '%s\n' "$bads" | sed 's/^/  · /' >&2
    printf '%s\n' "  A name read to the end of a character class is a name no test has, and a" \
                  "  declaration this reader skips is a test no shard runs. Write it as" \
                  "  \`func TestName(t *testing.T)\` so the partition can account for it." >&2
    exit 1
  fi
  printf '%s\n' "$out" | sed -n 's/^NAME //p'
}

tests_source() {
  if [ -n "$SPEC_TESTS" ]; then
    printf 'the file %s\n' "$SPEC_TESTS"
  else
    printf 'go list over the source of each partitioned package\n'
  fi
}

# ── The spec ──────────────────────────────────────────────────────────────────────────
# One python reader, used by every subcommand. It prints records the shell can consume:
#   SHARD <name> · PKG <shard> <pattern> · LEG <shard> <task> · OPTIONAL <pattern>
#   GROUP <shard> <package> <name> · NUM <key> <value> · BAD <reason>
# A line it cannot classify is a BAD record, never a skipped one: a directive with a typo
# would otherwise remove packages from the partition without removing them from the tree.
spec_records() {
  SPEC="$SPEC" python3 - <<'PY'
import os, re

path = os.environ["SPEC"]
shards, out, bad = [], [], []
NUM_KEYS = {"go-timeout-minutes", "step-ceiling-minutes", "job-ceiling-minutes"}
nums = {}
with open(path, encoding="utf-8") as fh:
    for n, raw in enumerate(fh, 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        f = line.split()
        kind = f[0]
        if kind == "shard" and len(f) == 2:
            # A name is not just a label: it becomes a job matrix value, an artifact path
            # and a sed pattern. A slash or a sed command would leave the file's meaning.
            if not re.fullmatch(r"[A-Za-z0-9_-]+", f[1]):
                bad.append(f"line {n}: shard name {f[1]!r} is not a plain name: it reaches a job matrix, an artifact path and a sed program")
            elif f[1] in shards:
                bad.append(f"line {n}: shard {f[1]!r} is declared twice")
            else:
                shards.append(f[1])
                out.append(f"SHARD {f[1]}")
        elif kind in ("pkg", "leg") and len(f) == 3:
            out.append(f"{kind.upper()} {f[1]} {f[2]}")
        elif kind == "optional" and len(f) == 2:
            out.append(f"OPTIONAL {f[1]}")
        elif kind == "group" and len(f) == 4:
            out.append(f"GROUP {f[1]} {f[2]} {f[3]}")
        elif kind in NUM_KEYS and len(f) == 2:
            if not re.fullmatch(r"[0-9]+", f[1]) or int(f[1]) <= 0:
                bad.append(f"line {n}: {kind} is {f[1]!r}, not a positive whole number of minutes")
            elif kind in nums:
                bad.append(f"line {n}: {kind} is declared twice")
            else:
                nums[kind] = f[1]
                out.append(f"NUM {kind} {f[1]}")
        else:
            bad.append(f"line {n}: {line!r} is not a record this reader knows")

# A shard name used by a pkg/leg record before it is declared is a typo with a silent
# cost: the packages it names would belong to nothing and the shard would not exist.
for rec in out:
    f = rec.split()
    if f[0] in ("PKG", "LEG", "GROUP") and f[1] not in shards:
        bad.append(f"{f[0].lower()} names shard {f[1]!r}, which is never declared")

# Two groups of one package under the same name are two different `-run` expressions with
# one name: the log would say which group failed and nobody could tell which one it was.
seen_groups = set()
for rec in out:
    f = rec.split()
    if f[0] != "GROUP":
        continue
    key = (f[2], f[3])
    if key in seen_groups:
        bad.append(f"the package {f[2]} declares two groups called {f[3]!r}")
    seen_groups.add(key)
if not shards:
    bad.append("no shard is declared")
for k in sorted(NUM_KEYS - set(nums)):
    bad.append(f"{k} is not declared")

for b in bad:
    print("BAD " + b)
for o in out:
    print(o)
PY
}

RECORDS="$(spec_records)" || cannot "the spec reader failed to run"
# The findings are themselves a read: if it fails, an empty list would call a bad spec clean.
BADS="$(printf '%s\n' "$RECORDS" | sed -n 's/^BAD //p')" ||
  cannot "cannot inspect the spec records for findings, so a bad record would read as a clean spec"
if [ -n "$BADS" ]; then
  printf 'pr-suite-shards: FAIL — %s cannot be read as a partition:\n' "$SPEC" >&2
  printf '%s\n' "$BADS" | sed 's/^/  · /' >&2
  exit 1
fi

shard_names() { printf '%s\n' "$RECORDS" | sed -n 's/^SHARD //p'; }

# The packages a `group` record splits. They are owned by their groups and by nothing else:
# the pattern assignment below skips them, so `packages <shard>` never hands one whole to a
# shard that a group already runs by name.
partitioned_packages() {
  printf '%s\n' "$RECORDS" | awk '$1 == "GROUP" { print $3 }' | LC_ALL=C sort -u
}
shard_groups() {
  printf '%s\n' "$RECORDS" | awk -v s="$1" '$1 == "GROUP" && $2 == s { print $3, $4 }'
}
known_shard() {
  local s names
  names="$(shard_names)" ||
    cannot "cannot read the shard names from $SPEC, so the shard '$1' cannot be checked"
  while IFS= read -r s; do [ "$s" = "$1" ] && return 0; done <<< "$names"
  return 1
}

# ── The assignment ────────────────────────────────────────────────────────────────────
# Longest matching pattern wins. A tie between two DIFFERENT shards is not resolved here:
# it is the "package in two shards" finding, and the gate is what reports it. This reader
# refuses to invent an owner, because a runner that picks one arbitrarily would run the
# package twice or not at all depending on which side it picked.
assign() {
  RECORDS="$RECORDS" WANT="${1:-}" python3 - "$2" <<'PY'
import os, sys

want = os.environ["WANT"]
pairs, split = [], set()
for rec in os.environ["RECORDS"].splitlines():
    f = rec.split()
    if f and f[0] == "PKG":
        pairs.append((f[1], f[2]))
    elif f and f[0] == "GROUP":
        split.add(f[2])

def match(pat, pkg):
    if pat.endswith("/..."):
        base = pat[:-4]
        return pkg == base or pkg.startswith(base + "/")
    return pkg == pat

def weight(pat):
    return len(pat[:-4] if pat.endswith("/...") else pat)

for line in open(sys.argv[1], encoding="utf-8"):
    pkg = line.strip()
    if not pkg:
        continue
    # A package split by test name has no owner HERE: its groups own it, one shard each.
    if pkg in split:
        continue
    best, bw = set(), -1
    for name, pat in pairs:
        if not match(pat, pkg):
            continue
        w = weight(pat)
        if w > bw:
            best, bw = {name}, w
        elif w == bw:
            best.add(name)
    if len(best) > 1:
        print("pr-suite-shards: FAIL — %s is claimed by %s with patterns of the same length: "
              "it has no owner, so it would run twice or not at all"
              % (pkg, " and ".join(sorted(best))), file=sys.stderr)
        sys.exit(1)
    if not best:
        print("pr-suite-shards: FAIL — %s belongs to no shard: nothing would run it and "
              "nothing would say so" % pkg, file=sys.stderr)
        sys.exit(1)
    owner = next(iter(best))
    if want in ("", owner):
        print("%s\t%s" % (owner, pkg))
PY
}


# ── A group becomes a generated exact-name `-run` expression ───────────────────────
# The group names and their order stay declared. SHA-256 assigns every Test/Fuzz/Example
# exactly once across those groups, so adding a name needs no spec edit and moves no other
# name. Exact anchors also make prefix overlap impossible. With no `/`, every selected test
# keeps all of its subtests, as before.
run_expression() {
  local pkg="$1" g="$2" groups tests found_rc
  groups="$(printf '%s\n' "$RECORDS" | awk -v pkg="$pkg" '$1 == "GROUP" && $3 == pkg { print $4 }')" ||
    cannot "cannot read the groups of $pkg"
  [ -n "$groups" ] || fail "the package $pkg declares no group called $g"
  found_rc=0
  printf '%s\n' "$groups" | awk -v g="$g" '$0 == g { found = 1 } END { exit !found }' || found_rc=$?
  case "$found_rc" in
    0) ;;
    1) fail "the package $pkg declares no group called $g" ;;
    *) cannot "cannot check group $g of $pkg (awk exited $found_rc)" ;;
  esac
  tests="$(package_tests "$pkg")" || exit $?
  printf '%s\n' "$tests" | SHARD_GROUPS="$groups" WANT="$g" DOMAIN="pr-suite:$pkg" python3 -c '
import importlib.util
import os
import sys

helper_spec = importlib.util.spec_from_file_location("test_name_shard", os.environ["SHARDER"])
sharder = importlib.util.module_from_spec(helper_spec)
helper_spec.loader.exec_module(sharder)
groups = os.environ["SHARD_GROUPS"].split()
tests = sys.stdin.read().split()
try:
    assigned = sharder.assign(os.environ["DOMAIN"], groups, tests)
    print(sharder.expression(assigned[os.environ["WANT"]]))
except ValueError as exc:
    print("pr-suite-shards: FAIL — " + str(exc), file=sys.stderr)
    sys.exit(1)
'
}

UNIVERSE_FILE=""
# The engine folder of the egress proofs (set by `run`). bash keeps ONE EXIT handler: a second `trap` anywhere in this
# script replaces this one, so everything the run creates is removed here.
ENGINE_DIR=""
cleanup() {
  rm -rf -- "${raw:-}"
  [ -n "$UNIVERSE_FILE" ] && rm -f "$UNIVERSE_FILE"
  [ -n "$GOLIST_ERR" ] && rm -f "$GOLIST_ERR"
  [ -n "$ENGINE_DIR" ] && rm -rf -- "$ENGINE_DIR"
  return 0
}
raw=   # local to the function that makes it; the trap can run here, after it returned: then raw is this script's, empty
trap cleanup EXIT

need_universe() {
  [ -n "$UNIVERSE_FILE" ] && return 0
  UNIVERSE_FILE="$(mktemp "${TMPDIR:-/tmp}/pr-suite-universe.XXXXXX")" ||
    cannot "cannot create a scratch file for the package universe"
  universe > "$UNIVERSE_FILE" || exit $?
  [ -s "$UNIVERSE_FILE" ] ||
    cannot "the package universe came back empty — refusing to shard nothing"
}

# ⛔ A NAME GROUP RUNS FROM A TEST BINARY BUILT ONCE. Every root shard used to compile and link the
# same cmd/olivares test binary (about 270 s before the first test, a peak above 6 GiB). `build-tests <dir>` builds each package
# that has name groups once (`go test -c`) and writes MANIFEST (package, file, directory); a shard that finds
# OLIVARES_SHARD_TEST_BINARIES runs its group from the binary, in the package's directory as `go test` does, with the same
# clock and expression, through test2json so the stream is the one the skip reader already reads. Without the variable,
# without JSON (the plain log needs go test's own `ok` lines), or for a package the manifest does not name, it is
# `go test` as before; a manifest that names a binary that is not there refuses the shard.
run_group() { # <package> <-run expression> <clock>
  local pkg="$1" re="$2" clock="$3" row="" file dir status
  if [ -n "${OLIVARES_SHARD_TEST_BINARIES:-}" ] && [ "${#JSON_ARGS[@]}" -gt 0 ] && [ -f "$OLIVARES_SHARD_TEST_BINARIES/MANIFEST" ]; then
    row="$(awk -F'\t' -v p="$pkg" '$1 == p { print; exit }' "$OLIVARES_SHARD_TEST_BINARIES/MANIFEST")"
  fi
  if [ -z "$row" ]; then
    bash scripts/with-pg-env.sh go test -count=1 "${JSON_ARGS[@]}" "${TAG_ARGS[@]}" -timeout "$clock" -run "$re" "$pkg"
    return $?
  fi
  IFS=$'\t' read -r _ file dir <<< "$row"
  [ -x "$OLIVARES_SHARD_TEST_BINARIES/$file" ] ||
    cannot "the manifest of $OLIVARES_SHARD_TEST_BINARIES names $file for $pkg and it is not an executable there"
  say "pr-suite-shards: running $pkg from $file (built once, not compiled by this shard)"
  (
    cd "$ROOT/$dir" || exit 2
    bash "$ROOT/scripts/with-pg-env.sh" "$OLIVARES_SHARD_TEST_BINARIES/$file" -test.count=1 "-test.timeout=$clock" "-test.run=$re" \
      -test.v=test2json -test.paniconexit0 2>&1
  ) | go tool test2json -t -p "$pkg"
  # Both sides of the pipe, read at once: a converter that dies after the binary passed leaves the skip reader a
  # missing or cut stream, and earlier groups' results would hide it. The binary's own failure keeps its status.
  local -a statuses=("${PIPESTATUS[@]}")
  status="${statuses[0]}"
  [ "$status" -eq 0 ] || return "$status"
  return "${statuses[1]}"
}

build_test_binaries() { # <dir> [pkg ...]
  local dir="$1"; shift
  local all_pkgs pkg file pkgdir
  all_pkgs="$(partitioned_packages)"
  local -a targets=()
  if [ "$#" -gt 0 ]; then
    for pkg in "$@"; do
      if ! grep -Fxq "$pkg" <<<"$all_pkgs"; then
        cannot "$pkg is not a partitioned package in ${SPEC:-the shard spec}"
      fi
      targets+=("$pkg")
    done
  else
    while read -r pkg; do
      [ -n "$pkg" ] || continue
      targets+=("$pkg")
    done <<< "$all_pkgs"
  fi
  mkdir -p "$dir" || cannot "cannot create $dir"
  : > "$dir/MANIFEST.partial"
  for pkg in "${targets[@]}"; do
    file="$(printf '%s' "$pkg" | tr '/' '_').test"
    go test -c "${TAG_ARGS[@]}" -o "$dir/$file" "$pkg" || { rm -f "$dir/MANIFEST.partial"; cannot "go test -c failed for $pkg: no binary, no manifest row"; }
    pkgdir="$(go list -f '{{.Dir}}' "$pkg")" || cannot "cannot find the directory of $pkg"
    printf '%s\t%s\t%s\n' "$pkg" "$file" "${pkgdir#"$ROOT"/}" >> "$dir/MANIFEST.partial"
  done
  mv "$dir/MANIFEST.partial" "$dir/MANIFEST"
}

case "${1:-}" in
  shards)
    shard_names
    ;;

  matrix)
    # The shard names as a JSON array, for a caller that builds a matrix from this file
    # instead of typing the names a second time. NO WORKFLOW CALLS IT TODAY, and that is a
    # decision rather than an omission: deriving the matrix needs a setup job, a job costs a
    # runner on every pull request, and the property it would buy is already pinned —
    # check-pr-suite-shards.sh compares the workflow's matrix with this list INCLUDING ORDER
    # and refuses on any difference. This subcommand is a convenience for a person reading
    # the partition; the gate is the guarantee.
    shard_names | python3 -c 'import json,sys;print(json.dumps([l.strip() for l in sys.stdin if l.strip()]))'
    ;;

  partition)
    # The shards that split ONE package by test name, in shard declaration order. The
    # scheduled workflow derives its matrix from this instead of naming the groups a second
    # time, and a package no group splits has no partition to derive: that is a refusal,
    # not an empty matrix that would start no job and report success.
    P="${2:-}"; [ -n "$P" ] || cannot "usage: $0 partition <package>"
    ALL_SHARDS="$(shard_names)" || cannot "cannot read the shard names from $SPEC"
    # A shard whose groups cannot be read is NOT a shard that does not split the package:
    # omitting it would derive a smaller matrix that starts no job for its tests and still
    # exits 0. Only an awk status of 1 (no match) is a legitimate no.
    OWNERS="$(while IFS= read -r s; do
      [ -n "$s" ] || continue
      ROWS="$(shard_groups "$s")" ||
        cannot "cannot read the name groups of shard $s, so its ownership of $P cannot be decided"
      match=0
      printf '%s\n' "$ROWS" | awk -v p="$P" '$1 == p { found = 1 } END { exit !found }' ||
        match=$?
      case "$match" in
        0) printf '%s\n' "$s" ;;
        1) ;;
        *) cannot "counting the name groups of shard $s for $P failed (awk exited $match)" ;;
      esac
    done <<< "$ALL_SHARDS")" || exit $?
    [ -n "$OWNERS" ] || fail "$P is split by no name group: there is no partition to derive"
    printf '%s\n' "$OWNERS"
    ;;

  packages)
    S="${2:-}"; [ -n "$S" ] || cannot "usage: $0 packages <shard>"
    known_shard "$S" || fail "unknown shard: $S (declared: $(shard_names | paste -sd, -))"
    need_universe
    assign "$S" "$UNIVERSE_FILE" | cut -f2 || exit 1
    ;;

  groups)
    S="${2:-}"; [ -n "$S" ] || cannot "usage: $0 groups <shard>"
    known_shard "$S" || fail "unknown shard: $S (declared: $(shard_names | paste -sd, -))"
    shard_groups "$S"
    ;;

  partitioned)
    partitioned_packages
    ;;

  build-tests)
    # The test binaries of the packages that are split by test name, built once for the shards of a run.
    D="${2:-}"; [ -n "$D" ] || cannot "usage: $0 build-tests <dir> [package ...]"
    shift 2
    build_test_binaries "$D" "$@"
    ;;

  tests)
    P="${2:-}"; [ -n "$P" ] || cannot "usage: $0 tests <package>"
    package_tests "$P"
    ;;

  run-expr)
    P="${2:-}"; G="${3:-}"
    { [ -n "$P" ] && [ -n "$G" ]; } || cannot "usage: $0 run-expr <package> <group>"
    RE="$(run_expression "$P" "$G")" || exit $?
    # A generated group with no assigned names has no expression. Printing nothing rather than
    # `^()$` lets the caller distinguish it: the runner refuses the shard and the gate reports
    # a finding, because a group that selects nothing is a job that reports success having run
    # none of its tests. Exit 0 here says "there is no expression", not "there is nothing wrong".
    [ -n "$RE" ] || exit 0
    # Bytes, not characters: the kernel's limit is on bytes and a name outside ASCII costs
    # more than one, so ${#RE} would under-count exactly the expressions that are at risk.
    RE_BYTES="$(printf '%s' "$RE" | wc -c)"
    [ "$RE_BYTES" -le "$RUN_EXPR_LIMIT" ] ||
      fail "the -run expression of group ${G} of ${P} is ${RE_BYTES} bytes, over the ${RUN_EXPR_LIMIT}-byte limit this reader declares (the kernel refuses a single argument over MAX_ARG_STRLEN, 131072 bytes): the shard would die on exec with a message about the argument list and never about the tests. Declare more shards for this package so each generated expression stays below the limit."
    printf '%s\n' "$RE"
    ;;

  legs)
    S="${2:-}"; [ -n "$S" ] || cannot "usage: $0 legs <shard>"
    known_shard "$S" || fail "unknown shard: $S (declared: $(shard_names | paste -sd, -))"
    printf '%s\n' "$RECORDS" | sed -n "s/^LEG $S //p"
    ;;

  number)
    K="${2:-}"; [ -n "$K" ] || cannot "usage: $0 number <key>"
    V="$(printf '%s\n' "$RECORDS" | sed -n "s/^NUM $K //p")"
    [ -n "$V" ] || cannot "no declared number called $K"
    printf '%s\n' "$V"
    ;;

  run)
    # The shard comes from the argument or from OLIVARES_TEST_SHARD, so a workflow can set
    # it from its matrix without the Taskfile leg having to pass it through go-task's
    # templating — one less place for the name to be rewritten on the way.
    S="${2:-${OLIVARES_TEST_SHARD:-}}"
    [ -n "$S" ] || cannot "no shard given: pass one as an argument or set OLIVARES_TEST_SHARD"
    known_shard "$S" || fail "unknown shard: $S (declared: $(shard_names | paste -sd, -))"
    # ⛔ A RUNNER THAT LOST LANDLOCK MUST TURN THE SHARD RED. The confinement tests skip when the host cannot
    # confine, and a skip is a pass: with this set (confine.RequireLandlock) the same tests fail instead.
    export OLIVARES_TEST_REQUIRE_CONFINEMENT=1
    export OLIVARES_TEST_EGRESS_ENFORCE="${OLIVARES_TEST_EGRESS_ENFORCE:-1}"
    # ⛔ A DISK THAT IS DYING REPORTS AS FAILING TESTS — the worst red there is, because the
    # failing lines name tests and never the disk, and the failure goes to the code's owner.
    # Measured on a main run (2026-10-25): seven cmd/olivares tests red across
    # two shards — postgres could not extend a data file, sqlite answered "database or
    # disk is full", TempDir's mkdir failed — and every one of them is green on the same
    # tree with free disk. Below the floor this refuses to LOOK, so the step's failure
    # report carries the cause instead of a test list.
    #
    # THE FLOOR IS A DEATH CERTIFICATE, NOT A CAPACITY MODEL: half of the smallest free
    # space a green shard was measured STARTING with (18187 MiB on the sweep's runner,
    # a measured run), rounded down. It catches a disk that is already dying; it does
    # not certify one that is merely small. TMPDIR is NOT measured: the workflow places
    # it on this same work disk, and refusing on a divergent small /tmp would red healthy
    # machines the suite runs on today. A df that cannot answer is refused too, with the
    # digits check measured on release.yml's floor: a df that succeeds and prints no
    # digits passed that guard. A shard that cannot look at its disk must not start.
    MIN_FREE_MIB=8192
    low_disk=""
    for probe in "$PWD" ${HOME:+"$HOME"} ${GOCACHE:+"$GOCACHE"} ${GOMODCACHE:+"$GOMODCACHE"}; do
      # The cache directories may not exist before the build; measure the nearest
      # ancestor that does.
      while [ ! -e "$probe" ]; do
        parent="${probe%/*}"
        if [ -z "$parent" ] || [ "$parent" = "$probe" ]; then probe="/"; break; fi
        probe="$parent"
      done
      avail_kib="$(df -Pk "$probe" 2>/dev/null | awk 'NR==2{print $4}')"
      case "$avail_kib" in
        ''|*[!0-9]*) cannot "cannot measure the free space of $probe: a shard that cannot look at its disk must not start" ;;
      esac
      if [ "$((avail_kib / 1024))" -lt "$MIN_FREE_MIB" ]; then
        low_disk="$low_disk $probe=$((avail_kib / 1024))MiB"
      fi
    done
    [ -z "$low_disk" ] ||
      cannot "free space below the shard floor of ${MIN_FREE_MIB} MiB:$low_disk — a disk below the floor reports as failing TESTS, never as itself (a main run red-flagged seven cmd/olivares tests, all ENOSPC, all green with disk). Free the runner's work disk or move the job; no test verdict exists below the floor."
    JSON_ARGS=()
    case "${OLIVARES_SHARD_JSON:-0}" in
      1) JSON_ARGS=(-json) ;;
      0) ;;
      *) cannot "OLIVARES_SHARD_JSON=${OLIVARES_SHARD_JSON} is not 0 or 1" ;;
    esac
    LEG_OUT=1
    [ "${#JSON_ARGS[@]}" -eq 0 ] || LEG_OUT=2
    need_universe
    PKGS="$(assign "$S" "$UNIVERSE_FILE" | cut -f2)" || exit 1
    # ⛔ THE SESSION-ISOLATION PROOFS RUN THE PRODUCT BINARY, AND NOTHING USED TO BUILD IT. TestArtifactBoundSessionNetwork,
    # TestArtifactBoundSessionForwardsOnlyItsKey and TestArtifactPrivilegedLoopbackStartsOrNamesCause (modules/sessions/egress)
    # skip unless OLIVARES_TEST_ENGINE_BIN names the engine, and .github/ci/test-skips.json no longer allows that skip. The shard that
    # runs the package builds the engine here, before its first go test, through the script the development suite's go-changed leg calls
    # too; a failed build refuses the shard, and a skip of those tests is refused by scripts/ci-test-skips.py.
    ENGINE_DIR="$(mktemp -d)" || cannot "no scratch directory for the engine binary of the egress proofs"
    ENGINE_BIN="$(printf '%s\n' "$PKGS" | bash "$SCRIPT_ROOT/scripts/ci-engine-binary.sh" "$ENGINE_DIR")" ||
      cannot "the engine binary that modules/sessions/egress's isolation proofs run did not build"
    if [ -n "$ENGINE_BIN" ]; then
      export OLIVARES_TEST_ENGINE_BIN="$ENGINE_BIN"
    fi
    TO="$(printf '%s\n' "$RECORDS" | sed -n 's/^NUM go-timeout-minutes //p')"
    STEPC="$(printf '%s\n' "$RECORDS" | sed -n 's/^NUM step-ceiling-minutes //p')"
    # ⛔ THE BATTERIES' CLOCKS ARE A MULTIPLE OF THE DECLARED ONES, NEVER A SECOND SET. The
    # batteries run off the merge path (the development merge gate), where a clock is a hang detector and
    # not a speed gate, and the same shards swung 2x with host load. The workflow
    # that wants more time sets this factor and a step ceiling that is the declared one times
    # it; a pull request's own run sets nothing and keeps the declared clocks.
    # 1 to 99: a longer number wraps the arithmetic below into a clock nobody declared. The spec
    # reader accepts `045`, which bash would read as octal, so both numbers are read as decimal.
    FACTOR="${OLIVARES_SHARD_CLOCK_FACTOR:-1}"
    case "$FACTOR" in *[!0-9]*) FACTOR=0 ;; esac
    [ "${#FACTOR}" -le 2 ] || FACTOR=0
    FACTOR=$((10#$FACTOR))
    [ "$FACTOR" -gt 0 ] ||
      cannot "OLIVARES_SHARD_CLOCK_FACTOR=${OLIVARES_SHARD_CLOCK_FACTOR} is not a whole number from 1 to 99"
    TO=$((10#$TO)); STEPC=$((10#$STEPC))
    # ⛔ A go test IS GIVEN THE LESS OF ITS CLOCK AND WHAT THE STEP HAS LEFT. Go's timeout is the
    # one that dumps the goroutines and names the test that hung; the step ceiling only cancels.
    # A shard that runs its whole packages and then a name group gave the group a fresh clock, so
    # 19 minutes of packages and 45 of group outlived the 55-minute step and the cut named
    # nothing (root-a, 2026-10-17). The grace leaves the step its own start and the witness.
    # A run far from the limit is given exactly the declared clock; one that would have finished
    # inside the grace before the ceiling now panics at the grace line, with the test named.
    #
    # ponytail: Go starts `-timeout` per test BINARY, when that binary starts. This bounds the
    # first binary of an invocation and every single-binary name group, which is where the cut
    # was measured; a binary that starts late in an invocation of many packages still gets a
    # whole clock. Upgrade trigger: a step cut with no panic on a shard of many packages.
    STEP_GRACE_SECONDS=120
    clock() {
      local own=$((TO * FACTOR * 60)) left=$((STEPC * FACTOR * 60 - STEP_GRACE_SECONDS - SECONDS))
      if [ "$left" -ge "$own" ]; then printf '%sm' $((TO * FACTOR)); return; fi
      [ "$left" -ge 60 ] || left=60
      printf '%ss' "$left"
    }
    # ⛔ A FAILED READ IS NOT AN EMPTY LIST. `mapfile < <(...)` discards the producer's exit
    # status, so a shard that owns whole packages would silently skip its name group and
    # still exit 0. Capture first, refuse on failure, and only then fill the arrays.
    LEGS_TXT="$(printf '%s\n' "$RECORDS" | sed -n "s/^LEG $S //p")" ||
      cannot "cannot read the legs of shard $S"
    LEGS=()
    [ -z "$LEGS_TXT" ] || mapfile -t LEGS <<< "$LEGS_TXT"
    # ⛔ NOT `GROUPS`. That name is a special variable of the shell — the caller's Unix group
    # ids — and bash IGNORES an assignment to it, so `mapfile -t GROUPS` left the group ids in
    # place and every shard ran its name groups over numbers instead of over its groups.
    GROUPS_TXT="$(shard_groups "$S")" || cannot "cannot read the name groups of shard $S"
    SHARD_GROUP_LIST=()
    [ -z "$GROUPS_TXT" ] || mapfile -t SHARD_GROUP_LIST <<< "$GROUPS_TXT"
    rc=0
    say "pr-suite-shards: shard ${S} — universe from $(universe_source)"
    [ "$FACTOR" -eq 1 ] ||
      say "pr-suite-shards: shard ${S} — clock factor ${FACTOR}: every go test is given ${FACTOR} times the declared clock"
    [ "${#SHARD_GROUP_LIST[@]}" -eq 0 ] ||
      say "pr-suite-shards: shard ${S} — ${#SHARD_GROUP_LIST[@]} name group(s), tests from $(tests_source)"
    if [ -z "$PKGS" ]; then
      # A shard with no packages is not a fast shard: it is a job that starts a database
      # to run nothing and reports success. It is only acceptable when the shard has legs
      # or name groups to run instead, and even then it says so out loud.
      { [ "${#LEGS[@]}" -gt 0 ] || [ "${#SHARD_GROUP_LIST[@]}" -gt 0 ]; } ||
        fail "shard ${S} owns no package in this tree and declares no group and no leg: it would exit 0 having run nothing"
      say "pr-suite-shards: shard ${S} owns no whole package in THIS tree"
    else
      mapfile -t PKG_ARGS <<< "$PKGS"
      CLOCK="$(clock)"
      say "pr-suite-shards: shard ${S} — ${#PKG_ARGS[@]} package(s), go test -timeout ${CLOCK}"
      # ⛔ A RED HERE DOES NOT CANCEL THE REST OF THE SHARD. It used to `exit 1`, so one red
      # package took the shard's name groups and legs with it and they published nothing —
      # the very shape `fail-fast: false` exists to avoid one level up, where a red shard
      # must not cancel its siblings. The author of the change needs the whole shard's
      # report at that moment, not the first thing that broke.
      bash scripts/with-pg-env.sh go test -count=1 "${JSON_ARGS[@]}" "${TAG_ARGS[@]}" -timeout "${CLOCK}" "${PKG_ARGS[@]}" || rc=1
    fi
    # ⛔ ONE `go test` PER GROUP, AFTER the whole packages and never beside them. `-run` is an
    # option of the COMMAND and not of a package, so a group cannot share an invocation with
    # packages that must run entire. The cost is that the two do not overlap; the return is
    # that the test binary this split exists for no longer runs beside another one, which is
    # the arithmetic the 84.9 % memory peak of the single shard came from.
    for entry in "${SHARD_GROUP_LIST[@]}"; do
      [ -n "$entry" ] || continue
      GPKG="${entry%% *}"; GNAME="${entry##* }"
      RE="$("$0" run-expr "$GPKG" "$GNAME")" || exit $?
      # ⛔ COUNT WHAT IT SELECTS, BEFORE RUNNING IT. `go test -run` over an expression that
      # matches no test prints ok and EXITS 0, so an empty generated group would report a
      # success having run none of the package's tests, and the required check would be green
      # over a suite that did not run. Counting first is the guard that still stands when the
      # gate was never run at all.
      GTESTS="$("$0" tests "$GPKG")" || exit $?
      # `wc` cannot fail the way `grep -c` can, and this number only goes in the message.
      GTOTAL="$(printf '%s\n' "$GTESTS" | sed '/^[[:space:]]*$/d' | wc -l)"
      GSEL=0
      if [ -n "$RE" ]; then
        # ⛔ `grep -c` SAYS TWO DIFFERENT THINGS WITH A NON-ZERO STATUS. 1 is a count of zero;
        # 2 or more is that it could not look at all. `|| true` read the second as the first,
        # so an inability arrived as "this group selects no test" — a red naming a partition
        # defect that is not there, on a partition that is correct. The count that decides
        # whether this shard runs anything has to be a count, or it is a refusal.
        GREP_RC=0
        GSEL="$(printf '%s\n' "$GTESTS" | grep -cE "$RE")" || GREP_RC=$?
        case "$GREP_RC" in
          0|1) [ -n "$GSEL" ] || GSEL=0 ;;
          *)   cannot "grep exited ${GREP_RC} counting what group ${GNAME} of ${GPKG} selects: the count that decides whether this shard runs anything could not be made, so nothing about it can be certified" ;;
        esac
      fi
      [ "$GSEL" -gt 0 ] ||
        fail "shard ${S}: group ${GNAME} of ${GPKG} selects no test of the ${GTOTAL} this tree has for that package. \`go test -run\` over an expression that matches nothing exits 0, so this shard would report success having run none of them."
      RE_BYTES="$(printf '%s' "$RE" | wc -c)"
      CLOCK="$(clock)"
      say "pr-suite-shards: shard ${S} — group ${GNAME} of ${GPKG}: ${GSEL} of ${GTOTAL} test(s), go test -timeout ${CLOCK} -run (${RE_BYTES} bytes)"
      run_group "$GPKG" "$RE" "$CLOCK" || rc=1
    done
    for leg in "${LEGS[@]}"; do
      [ -n "$leg" ] || continue
      say "pr-suite-shards: shard ${S} — leg ${leg}"
      # A leg's task output is not a Go test event; in JSON mode it goes where the rest of
      # the progress went.
      task "${leg}" >&"$LEG_OUT" || rc=1
    done
    exit "$rc"
    ;;

  *)
    cannot "usage: $0 {shards|matrix|partition <package>|packages <shard>|groups <shard>|partitioned|build-tests <dir>|tests <package>|run-expr <package> <group>|legs <shard>|number <key>|run <shard>}"
    ;;
esac
