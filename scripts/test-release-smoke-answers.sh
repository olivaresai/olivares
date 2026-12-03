#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Tests for the THREE ANSWERS of release-smoke.sh.
#
# Previously the script could only exit with 1: «no artifact to inspect» and «the
# artifact is wrong» returned the SAME code. Inability to check is not a finding.
# Reporting it as one blocks a release for an unrelated reason: a machine without
# a toolchain, a noexec mount, or an incorrect path.
#
# The last case matters most: if the REFERENCE used to compare the command tree cannot be
# built, `set -e` previously exited with the `go build` status and the run was read as
# «the tree diverges». An invented finding.
#
# 0 clean · 1 finding · 2 could not check.
set -uo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SUT="${OLIVARES_SMOKE_UNDER_TEST:-$ROOT/scripts/release-smoke.sh}"
pass=0; fail=0
ok()  { printf 'ok    %-52s %s\n' "$1" "${2:-}"; pass=$((pass+1)); }
bad() { printf 'FAIL  %-52s %s\n' "$1" "${2:-}"; fail=$((fail+1)); }

W="$(mktemp -d "${TMPDIR:-/var/tmp}/rsa.XXXXXX")" || { echo "no scratch directory"; exit 2; }
trap 'rm -rf "$W"' EXIT
# The scratch directory must allow EXECUTION: on this machine /tmp is mounted noexec, so
# the executable bit is misleading. If execution fails, refuse with 2 instead of a false finding.
printf '#!/bin/sh\nexit 0\n' > "$W/probe"; chmod +x "$W/probe"
"$W/probe" 2>/dev/null || { echo "test-release-smoke-answers: COULD NOT LOOK — $W cannot execute binaries (noexec)" >&2; exit 2; }

# An artifact that PASSES the first two checks, so the cases reach the third.
cat > "$W/olivares" <<'ART'
#!/bin/sh
case "$1" in
  version)   echo "olivares 1.0.0 (commit 1b10cff1095b, built 2026-08-31T06:26:58Z)" ;;
  --version) echo "olivares version 1.0.0" ;;
  firstparty-bins) exit 0 ;;
  commands)  printf 'olivares\nolivares version\nolivares quickstart\n' ;;
esac
ART
cp "$W/olivares" "$W/ref-igual"
sed 's|olivares quickstart|olivares quickstart\\nolivares mandato-de-mas|' "$W/olivares" > "$W/ref-distinta"
chmod +x "$W"/olivares "$W"/ref-igual "$W"/ref-distinta

# Stub `go`: copies the reference named by REF_SRC. This exercises check 3 WITHOUT requiring
# this machine to build the actual tree (currently unavailable: -tags release requires embedded
# connector binaries, and without them the build fails for an unrelated reason).
# Both stubs answer `go version -m` as Go does for these shell-script artifacts, which carry no
# build info (debug/buildinfo: «not a Go executable»), so the cases reach the checks they are for;
# GOSTAMP answers with a release build's stamp (GOSTAMP_TAGS names the tags) for the tag leg.
NOGOEXE='if [ "$1" = version ] && [ "$2" = -m ]; then printf "%s: could not read Go build info from %s: not a Go executable\n" "$3" "$3" >&2; exit 1; fi'
STAMP='if [ "${1:-}" = version ] && [ "${2:-}" = -m ]; then printf "%s: go1.26.11\n\tpath\tgithub.com/olivaresai/olivares/cmd/olivares\n\tbuild\t-tags=%s\n" "$3" "${GOSTAMP_TAGS:-}"; exit 0; fi'
GOOK="$W/gook"; mkdir -p "$GOOK"; cat > "$GOOK/go" <<G
#!/bin/sh
$NOGOEXE
G
cat >> "$GOOK/go" <<'G'
dest=""; while [ $# -gt 0 ]; do case "$1" in -o) dest="$2"; shift 2 ;; *) shift ;; esac; done
[ -n "$dest" ] || exit 9
[ -n "${REF_SRC:-}" ] || exit 9
cp "$REF_SRC" "$dest" || exit 9
exit 0
G
GOBAD="$W/gobad"; mkdir -p "$GOBAD"; printf '#!/bin/sh\n%s\nexit 3\n' "$NOGOEXE" > "$GOBAD/go"
GOSTAMP="$W/gostamp"; mkdir -p "$GOSTAMP"; printf '#!/bin/sh\n%s\nexit 9\n' "$STAMP" > "$GOSTAMP/go"
# A build-stamp reader that fails for another reason (here, a file it cannot open).
GOUNREAD="$W/gounread"; mkdir -p "$GOUNREAD"
printf '#!/bin/sh\necho "could not read Go build info: open $3: permission denied" >&2\nexit 1\n' > "$GOUNREAD/go"
chmod +x "$GOOK/go" "$GOBAD/go" "$GOSTAMP/go" "$GOUNREAD/go"

corre() { ( cd "$ROOT" && "$@" bash "$SUT" ${RUTA:+"$RUTA"} >"$W/out" 2>&1 ); echo $?; }

# 1 · NON-FIRING control for answer 0: IDENTICAL reference -> clean. Without this case,
#     a script that ALWAYS refused would pass all the failure cases below.
RUTA="$W/olivares"; rc=$(REF_SRC="$W/ref-igual" PATH="$GOOK:$PATH" corre env)
[ "$rc" = 0 ] && ok "no-fire: identical reference -> clean" "rc=$rc" \
              || { bad "no-fire: expected 0" "rc=$rc"; tail -3 "$W/out" | sed 's/^/       /'; }

# 2 · FINDING: the reference differs -> 1, with an explanation
rc=$(REF_SRC="$W/ref-distinta" PATH="$GOOK:$PATH" corre env)
if [ "$rc" = 1 ] && grep -q "command tree diverges" "$W/out"; then
  ok "divergent tree -> finding (1)" "rc=$rc"
else bad "divergent tree: expected 1 naming the divergence" "rc=$rc"; tail -3 "$W/out" | sed 's/^/       /'; fi

# 3 · THE CASE THIS SUITE EXISTS TO PIN: the reference cannot be BUILT.
#     Same input as case 2; only toolchain availability changes. Previously returned 1.
rc=$(PATH="$GOBAD:$PATH" corre env)
if [ "$rc" = 2 ] && grep -q "COULD NOT LOOK" "$W/out"; then
  ok "unbuildable reference -> 2, not a false 'diverges'" "rc=$rc"
else bad "unbuildable reference: expected 2" "rc=$rc"; tail -3 "$W/out" | sed 's/^/       /'; fi

# 4..6 · the other three paths to answer 2
RUTA="/no/existe/olivares"; rc=$(corre env)
[ "$rc" = 2 ] && ok "nonexistent path -> 2" "rc=$rc" || bad "nonexistent path: expected 2" "rc=$rc"
RUTA="/etc"; rc=$(corre env)
[ "$rc" = 2 ] && ok "not a regular file -> 2" "rc=$rc" || bad "directory: expected 2" "rc=$rc"
printf 'no soy un binario\n' > "$W/texto"; chmod +x "$W/texto"
RUTA="$W/texto"; rc=$(PATH="$GOSTAMP:$PATH" corre env)
if [ "$rc" = 2 ] && grep -q "will not execute" "$W/out"; then
  ok "not executable on this host (126/127) -> 2" "rc=$rc"
else bad "nonexecutable file: expected 2" "rc=$rc"; tail -2 "$W/out" | sed 's/^/       /'; fi

# 6b · A file that is not a Go executable goes on to the checks below, but a build-stamp reader
#      that fails for any other reason is still «could not check», never a pass of the tag check.
RUTA="$W/olivares"; rc=$(REF_SRC="$W/ref-igual" PATH="$GOUNREAD:$PATH" corre env)
if [ "$rc" = 2 ] && grep -q "could not read the build stamp" "$W/out"; then
  ok "unreadable build stamp -> 2" "rc=$rc"
else bad "unreadable build stamp: expected 2" "rc=$rc"; tail -2 "$W/out" | sed 's/^/       /'; fi

# 7 · NEGATIVE CONTROL for the SUT itself: an artifact that runs but lacks a stamp is
#     a FINDING (1), not «could not check». Answer 2 cannot swallow failures.
RUTA="/bin/true"; rc=$(PATH="$GOSTAMP:$PATH" corre env)
if [ "$rc" = 1 ] && grep -q "commit not stamped" "$W/out"; then
  ok "unstamped binary remains a finding (1), not 2" "rc=$rc"
else bad "unstamped binary: expected 1" "rc=$rc"; tail -2 "$W/out" | sed 's/^/       /'; fi

# The stamp's own leg: an artifact built with the test-only tag is a finding, before it is run.
RUTA="$W/olivares"; rc=$(GOSTAMP_TAGS=olivares_testabi PATH="$GOSTAMP:$PATH" corre env)
if [ "$rc" = 1 ] && grep -q "test-only build tag olivares_testabi" "$W/out"; then
  ok "a stamp naming olivares_testabi -> finding (1)" "rc=$rc"
else bad "test-only tag: expected 1 naming it" "rc=$rc"; tail -3 "$W/out" | sed 's/^/       /'; fi

printf '\ntest-release-smoke-answers: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
