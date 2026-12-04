#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for check-test-timeout-headroom.sh. Hermetic: synthetic logs, no network and no CI.
#
# What this battery exists to prevent is a probe that answers the SAME thing for any
# input. That is why every answer has its control on both sides: the positive demands that it NAME
# the package (not that it return 1 — an `exit 1` can come from a failure of the script itself), and the
# negative demands CLEAN on a log that differs from the previous one only in the NUMBER.

set -uo pipefail
cd "$(dirname "$0")/.."
GATE="scripts/check-test-timeout-headroom.sh"

passed=0; failed=0
TMP=$(mktemp -d "${TMPDIR:-/tmp}/headroom-bat-XXXXXX")
trap 'rm -rf "$TMP"' EXIT

# log <file> <job> <cap> <pkg:seconds>...
log() {
  local f="$1" job="$2" cap="$3"; shift 3
  printf '%s\tstep\t2026-08-19T00:00:00.0Z go test -race -count=1 -timeout %s ./...\n' "$job" "$cap" > "$f"
  local p
  for p in "$@"; do
    printf '%s\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/%s\t%ss\n' \
      "$job" "${p%%:*}" "${p##*:}" >> "$f"
  done
}

check_case() { # <label> <file> <expected rc> [text that MUST appear]
  local label="$1" f="$2" want="$3" needle="${4:-}"
  local output rc
  output=$(bash "$GATE" "$f" 2>&1); rc=$?
  if [ "$rc" -ne "$want" ]; then
    echo "  ✖ $label — rc=$rc, expected $want"; echo "$output" | head -3 | sed 's|^|      |'
    failed=$((failed+1)); return
  fi
  if [ -n "$needle" ] && ! grep -qF "$needle" <<<"$output"; then
    echo "  ✖ $label — correct rc but does NOT name «$needle»"; echo "$output" | head -4 | sed 's|^|      |'
    failed=$((failed+1)); return
  fi
  passed=$((passed+1))
}

# ── 1. POSITIVE: a package at 90% is named ──────────────────────────────────────────────────
log "$TMP/pos" race-modules 45m "modules/slow:2430" "modules/fast:60"
check_case "positive · 90% is named" "$TMP/pos" 1 "modules/slow"

# ── 2. NEGATIVE: the SAME log with another number comes out CLEAN ───────────────────────────
#    Only the duration changes: if this did not come out green, the positive above would prove nothing.
log "$TMP/neg" race-modules 45m "modules/slow:270" "modules/fast:60"
check_case "negative · same log at 10% is CLEAN" "$TMP/neg" 0 "CLEAN"

# ── 3. BOUNDARY: exactly at the threshold CROSSES (>=, not >) ────────────────────────────────
log "$TMP/edge" race-modules 45m "modules/exact:2025"   # 2025s = 75.0% de 2700s
check_case "boundary · exactly 75.0% crosses" "$TMP/edge" 1 "modules/exact"
log "$TMP/edge2" race-modules 45m "modules/almost:2024"
check_case "boundary · one second below does NOT cross" "$TMP/edge2" 0 "CLEAN"

# ── 4. NO DURATIONS: it is not green, it is that I did not look ────────────────────────────
: > "$TMP/empty"
check_case "empty · NO_HE_PODIDO_MIRAR" "$TMP/empty" 2 "NO_HE_PODIDO_MIRAR"
printf 'race\tstep\t2026-08-19T00:00:00.0Z go test -timeout 45m ./...\n' > "$TMP/caponly"
check_case "cap without durations · NO_HE_PODIDO_MIRAR" "$TMP/caponly" 2 "no package durations"

# ── 5. DURATIONS WITHOUT A CAP: the case that a lazy gate would skip in silence ─────────────
printf 'race\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/modules/x\t100s\n' > "$TMP/nocap"
check_case "durations without a cap · NO_HE_PODIDO_MIRAR, names the job" "$TMP/nocap" 2 "job: race"

# ── 6. UNITS of the cap: s, m and h must be understood alike ────────────────────────────────
log "$TMP/secs" race 2700s "modules/slow:2430"
check_case "cap in seconds · 2700s == 45m" "$TMP/secs" 1 "modules/slow"
log "$TMP/hour" race 1h0m0s "modules/slow:3240"     # 90% de 3600s
check_case "cap in 1h0m0s" "$TMP/hour" 1 "modules/slow"
log "$TMP/hh" race 1h "modules/comfy:1800"          # 50% de 3600s
check_case "cap in 1h · 50% is CLEAN" "$TMP/hh" 0 "CLEAN"

# ── 7. TWO JOBS, TWO CAPS: each package against ITS OWN ─────────────────────────────────────
#    The same time is comfortable under one cap and deadly under the other. A global cap would not see this.
log "$TMP/a" race-modules 45m "modules/eventing:2160"      # 80% de 45m → cruza
log "$TMP/b" race-rest 90m "core/api:2160"                 # 40% de 90m → no cruza
cat "$TMP/a" "$TMP/b" > "$TMP/two"
output=$(bash "$GATE" "$TMP/two" 2>&1); rc=$?
if [ "$rc" -eq 1 ] && grep -qF "modules/eventing" <<<"$output" && ! grep -qF "core/api" <<<"$output"; then
  passed=$((passed+1))
else
  echo "  ✖ two jobs · each against its own cap — rc=$rc"; echo "$output" | head -4 | sed 's|^|      |'
  failed=$((failed+1))
fi

# ── 8. THE STRICTEST CAP OF THE JOB RULES ──────────────────────────────────────────────────
{ printf 'race\tstep\t2026-08-19T00:00:00.0Z go test -timeout 90m ./...\n'
  printf 'race\tstep\t2026-08-19T00:00:00.0Z go test -timeout 20m ./...\n'
  printf 'race\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/modules/y\t1000s\n'
} > "$TMP/strict"                                   # 1000s: 18% de 90m, pero 83% de 20m
check_case "two caps in one job · the stricter one applies" "$TMP/strict" 1 "modules/y"

# ── 9. 'cached' carries no duration: it cannot be counted as headroom ───────────────────────
{ printf 'race\tstep\t2026-08-19T00:00:00.0Z go test -timeout 45m ./...\n'
  printf 'race\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/modules/z\t(cached)\n'
} > "$TMP/cache"
check_case "all cached · NO_HE_PODIDO_MIRAR, not CLEAN" "$TMP/cache" 2 "no package durations"

# ── 10. A FAIL with a duration counts the same as an ok ─────────────────────────────────────
{ printf 'race\tstep\t2026-08-19T00:00:00.0Z go test -timeout 45m ./...\n'
  printf 'race\tstep\t2026-08-19T00:00:01.0Z FAIL\tgithub.com/olivaresai/olivares/modules/w\t2700.704s\n'
} > "$TMP/fail"
check_case "FAIL at the cap · named at 100%" "$TMP/fail" 1 "modules/w"

# ── 11. 'FAIL pkg [build failed]' has no duration and none must be invented ────────────────
{ printf 'race\tstep\t2026-08-19T00:00:00.0Z go test -timeout 45m ./...\n'
  printf 'race\tstep\t2026-08-19T00:00:01.0Z FAIL\tgithub.com/olivaresai/olivares/modules/v [build failed]\n'
} > "$TMP/build"
check_case "build failed · no duration, NO_HE_PODIDO_MIRAR" "$TMP/build" 2 "no package durations"

# ── 12. UNREADABLE FILE: does not exist ≠ is clean ─────────────────────────────────────────
check_case "missing file · NO_HE_PODIDO_MIRAR" "$TMP/never-exists" 2 "cannot read"

# ── 13. THRESHOLD is configurable, and it is truly honored ──────────────────────────────────
log "$TMP/threshold" race 45m "modules/medium:1350"       # 50%
output=$(OLIVARES_HEADROOM_PCT=40 bash "$GATE" "$TMP/threshold" 2>&1); rc=$?
if [ "$rc" -eq 1 ] && grep -qF "modules/medium" <<<"$output"; then passed=$((passed+1)); else
  echo "  ✖ threshold 40 · 50% should cross — rc=$rc"; failed=$((failed+1)); fi
output=$(OLIVARES_HEADROOM_PCT=90 bash "$GATE" "$TMP/threshold" 2>&1); rc=$?
if [ "$rc" -eq 0 ]; then passed=$((passed+1)); else
  echo "  ✖ threshold 90 · 50% should NOT cross — rc=$rc"; failed=$((failed+1)); fi

# ── 14. NO ARGUMENTS: it is not passed over ────────────────────────────────────────────────
output=$(bash "$GATE" 2>&1); rc=$?
if [ "$rc" -eq 2 ]; then passed=$((passed+1)); else
  echo "  ✖ no arguments · expected rc=2, got $rc"; failed=$((failed+1)); fi

# ── 15. DERIVED CAP: `go test` WITHOUT -timeout is not an unknown cap ───────────────────────
#    It is Go's documented default, 600s. Before, this answered NO_HE_PODIDO_MIRAR and left the
#    gate unable to rule on any real run: `examples` runs a bare `go test ./...`.
#    Measured on 2026-08-19 on run 32233087960.
{
  printf 'examples\tstep\t2026-08-19T00:00:00.0Z go test ./... && ./scripts/check-boundary.sh\n'
  printf 'examples\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/x/slow\t570s\n'
} > "$TMP/derived"
check_case "derived · without -timeout, the Go default applies" "$TMP/derived" 1 "Go default"
check_case "derived · 95% of 10m CROSSES" "$TMP/derived" 1 "x/slow"

# ── 16. and the SAME log with a short duration comes out CLEAN ─────────────────────────────
#    Without this negative, case 15 would pass even if the derived cap were any other number.
{
  printf 'examples\tstep\t2026-08-19T00:00:00.0Z go test ./...\n'
  printf 'examples\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/x/fast\t60s\n'
} > "$TMP/derived-clean"
check_case "derived · 60s of 600s is CLEAN" "$TMP/derived-clean" 0 "CLEAN"

# ── 17. PER INVOCATION, not per job: a job that MIXES is measured whole ────────────────────
#    `control-plane` brings commands WITH and WITHOUT -timeout. With one cap per JOB its 252 packages were
#    unmeasurable. The log is sequential, so each package is measured against the command that
#    produced it: `old` goes under 45m (270s = 10%, clean) and `new` under the default (570s = 95%).
{
  printf 'control-plane\tstep\t2026-08-19T00:00:00.0Z go test -count=1 -timeout 45m ./...\n'
  printf 'control-plane\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/cp/old\t270s\n'
  printf 'control-plane\tstep\t2026-08-19T00:00:02.0Z go test ./cloud/...\n'
  printf 'control-plane\tstep\t2026-08-19T00:00:03.0Z ok\tgithub.com/olivaresai/olivares/cp/new\t570s\n'
} > "$TMP/mixed"
check_case "per invocation · package in the section WITHOUT -timeout crosses" "$TMP/mixed" 1 "cp/new"
output=$(bash "$GATE" "$TMP/mixed" 2>&1)
if grep -qF "cp/old" <<<"$output"; then
  echo "  x per invocation - cp/old must NOT cross: under 45m, 270s = 10%"; failed=$((failed+1))
else passed=$((passed+1)); fi
if grep -qF "NO_HE_PODIDO_MIRAR" <<<"$output"; then
  echo "  x per invocation - a mixed job is NO LONGER unmeasurable"; failed=$((failed+1))
else passed=$((passed+1)); fi

# ── 17b. THE CASE THAT DISTINGUISHES «per invocation» from «minimum of the job» ───────────
#    Case 17 did NOT distinguish them and it was verified by mutation: with the durations of that fixture the
#    two readings give the same verdict, so it passed with the good code AND with the bad. Here
#    the WIDE section goes AFTER the narrow one: `late` is 2000s under 45m = 74% (CLEAN), but
#    under the minimum of the job (600s, from the earlier bare `go test`) it would be 333% and would cross. A
#    case that cannot fail both ways does not prove which of the two rules.
{
  printf 'cp2\tstep\t2026-08-19T00:00:00.0Z go test ./first/...\n'
  printf 'cp2\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/cp2/early\t100s\n'
  printf 'cp2\tstep\t2026-08-19T00:00:02.0Z go test -count=1 -timeout 45m ./second/...\n'
  printf 'cp2\tstep\t2026-08-19T00:00:03.0Z ok\tgithub.com/olivaresai/olivares/cp2/late\t2000s\n'
} > "$TMP/sections"
check_case "sections · wider cap comes AFTER and its package does NOT cross" "$TMP/sections" 0 "CLEAN"

# ── 17c. PROSE IS NOT AN INVOCATION ────────────────────────────────────────────────────────
#    It was published backwards for one commit. The `examples` job prints
#    «next: cd …/.examples-tmp/… && go test ./... && ./scripts/check-boundary.sh» as an
#    INSTRUCTION TO THE READER, and the gate derived from it a cap of 600s and presented it as data.
#    An invented cap is worse than none, because none is declared and this one was believed.
{
  printf 'examples\tstep\t2026-08-19T00:00:00.0Z next: cd /tmp/x && go test ./... && ./scripts/check-boundary.sh\n'
  printf 'examples\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/z/prose\t570s\n'
} > "$TMP/prose"
check_case "prose · a QUOTED command does not set a cap" "$TMP/prose" 2 "examples"
output=$(bash "$GATE" "$TMP/prose" 2>&1)
if grep -qF "Go default" <<<"$output"; then
  echo "  x prose - CANNOT declare a cap derived from a quoted line"; failed=$((failed+1))
else passed=$((passed+1)); fi

# ── 17d. and the SAME line, actually executed, DOES set a cap ──────────────────────────────
#    Without this pair, 17c would pass with a gate that simply never derived anything.
{
  printf 'examples\tstep\t2026-08-19T00:00:00.0Z go test ./...\n'
  printf 'examples\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/z/real\t570s\n'
} > "$TMP/prose-no"
check_case "prose · the same EXECUTED command does set a cap" "$TMP/prose-no" 1 "Go default"

# ── 17e. ENVIRONMENT PREFIX: `GOWORK=off go test` is an invocation ─────────────────────────
#    It is the form used by examples/bring-your-own-protocol/smoke.sh and build-a-connector/smoke.sh.
#    Requiring that the line START with `go test` without stripping the prefix left their packages blind.
{
  printf 'examples\tstep\t2026-08-19T00:00:00.0Z     GOWORK=off go test ./...\n'
  printf 'examples\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/e/env\t570s\n'
} > "$TMP/envprefix"
check_case "environment prefix · GOWORK=off go test DOES set a cap" "$TMP/envprefix" 1 "Go default"

# ── 17f. and the prefix does NOT open the door to prose ────────────────────────────────────
#    The quoted line of `examples` carries the same `go test` after text. Stripping environment
#    prefixes cannot turn «next: cd X && …» into an invocation.
{
  printf 'examples\tstep\t2026-08-19T00:00:00.0Z next: cd /tmp/x && GOWORK=off go test ./...\n'
  printf 'examples\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/e/quoted\t570s\n'
} > "$TMP/envprose"
check_case "environment prefix · QUOTED command still does not set a cap" "$TMP/envprose" 2 "examples"

# ── 18. REAL BLINDNESS: duration BEFORE any visible command ─────────────────────────────────
#    It is not filled in with a plausible number. `fuzz` was like this until scripts/fuzz-smoke.sh
#    started printing its command.
{
  printf 'fuzz\tstep\t2026-08-19T00:00:01.0Z ok\tgithub.com/olivaresai/olivares/y/blind\t100s\n'
} > "$TMP/blind"
check_case "unavailable evidence · without a visible command, returns 2" "$TMP/blind" 2 "fuzz"


# ── --raw MODE: the log that a job leaves with `tee`, WITHOUT the gh prefix ────────────────
# Added on 2026-08-26. The defect is real and was measured: on a raw `race-rest` log with
# three packages at 100 % of their cap, the positional mode answers «COULD NOT LOOK: the log
# carries NO duration». Cause: it splits off the `<job>\t<step>\t` prefix by SEARCHING for tabs, and in a
# raw log the FIRST tab is Go's (`FAIL\tpackage\t7284.106s`), so it swallows the marker.

# raw_log <file> <cap> <pkg:seconds>...   — without job/step columns, with Go's tabs
raw_log() {
  local f="$1" cap="$2"; shift 2
  printf '2026-08-26T00:00:00.0Z go test -race -count=1 -timeout %s ./...\n' "$cap" > "$f"
  local p
  for p in "$@"; do
    printf '2026-08-26T00:00:01.0Z FAIL\tgithub.com/olivaresai/olivares/%s\t%ss\n' \
      "${p%%:*}" "${p##*:}" >> "$f"
  done
}

check_raw_case() { # <label> <job> <file> <expected rc> [text]
  local label="$1" job="$2" f="$3" want="$4" needle="${5:-}"
  local output rc
  output=$(bash "$GATE" --raw "$job" "$f" 2>&1); rc=$?
  if [ "$rc" -ne "$want" ]; then
    echo "  ✖ $label — rc=$rc, expected $want"; echo "$output" | head -3 | sed 's|^|      |'
    failed=$((failed+1)); return
  fi
  if [ -n "$needle" ] && ! grep -qF "$needle" <<<"$output"; then
    echo "  ✖ $label — correct rc but does NOT name «$needle»"; echo "$output" | head -4 | sed 's|^|      |'
    failed=$((failed+1)); return
  fi
  passed=$((passed+1))
}

raw_log "$TMP/raw_log" 45m core/api:2700.5 core/auth:2700.3 core/other:600
check_raw_case "raw · --raw finds durations missed by positional mode" \
  race-rest "$TMP/raw_log" 1 "core/api"

# ⛔ MUTATION CONTROL: the SAME file WITHOUT --raw must stay blind. Without this case, the
# previous one does not prove that it is the mode that changes — it could be the file.
check_case "raw WITHOUT --raw remains unmeasurable (mutation control)" "$TMP/raw_log" 2 "no package durations"

# The job is NAMED, not deduced: with --raw the name comes from the command.
check_raw_case "raw · verdict names the supplied job" race-rest "$TMP/raw_log" 1 "45 min"

# A raw log with plenty of headroom comes out clean, and the count says so.
raw_log "$TMP/raw_ok" 45m core/api:600 core/auth:300
check_raw_case "raw with ample headroom is CLEAN" race-rest "$TMP/raw_ok" 0 ""

# A file that does not exist: 2, not 0.
check_raw_case "--raw on a missing file means CANNOT INSPECT" race-rest "$TMP/missing" 2 ""

# Without enough arguments: 2 and it says so.
output=$(bash "$GATE" --raw 2>&1); rc=$?
if [ "$rc" -eq 2 ]; then passed=$((passed+1)); else echo "  ✖ --raw without arguments — rc=$rc, expected 2"; failed=$((failed+1)); fi

# ── LOCALE: the verdict does not depend on the language of the box ─────────────────────────
# Measured on 2026-09-05: with an inherited LC_ALL=es_ES.UTF-8, `printf %.1f` rejected the «10.0» that the
# awk (already in C) handed it, and seven cases above came out 1 with CLEAN written. The gate is exercised
# under an installed locale with a decimal COMMA (it is checked, not assumed: a locale that is not
# installed falls back to C in silence and the case would measure nothing). If there is none, it is SAID and it does not count
# as passed.
skipped=0
LOC_COMMA=""
while IFS= read -r cand; do
  [ -n "$cand" ] || continue
  # `printf %.1f 1` writes «1,0» only if the locale is installed AND uses a comma: a missing locale
  # falls back to C and writes «1.0», and then the case would measure nothing.
  if [ "$(LC_ALL="$cand" bash -c 'printf "%.1f" 1' 2>/dev/null)" = "1,0" ]; then LOC_COMMA="$cand"; break; fi
done < <(locale -a 2>/dev/null | grep -iE '^(es_ES|de_DE|fr_FR|it_IT|pt_BR|ru_RU)\.(utf8|UTF-8)$' || true)
if [ -n "$LOC_COMMA" ]; then
  output=$(LC_ALL="$LOC_COMMA" bash "$GATE" "$TMP/neg" 2>&1); rc=$?
  if [ "$rc" -eq 0 ] && grep -qF "CLEAN" <<<"$output" && grep -qF "10.0%" <<<"$output" \
     && ! grep -qF "invalid number" <<<"$output"; then
    passed=$((passed+1))
  else
    echo "  ✖ locale · under LC_ALL=$LOC_COMMA, CLEAN at 10% must exit 0 with a decimal point — rc=$rc"
    echo "$output" | head -3 | sed 's|^|      |'; failed=$((failed+1))
  fi
  # and the positive still names the package under that locale: the cure has not loosened the red
  output=$(LC_ALL="$LOC_COMMA" bash "$GATE" "$TMP/pos" 2>&1); rc=$?
  if [ "$rc" -eq 1 ] && grep -qF "modules/slow" <<<"$output"; then passed=$((passed+1)); else
    echo "  ✖ locale · under LC_ALL=$LOC_COMMA, 90% is still named — rc=$rc"; failed=$((failed+1)); fi
else
  skipped=1
  echo "  SKIP locale · no decimal-comma locale installed: locale case was NOT exercised"
fi

echo
if [ "$skipped" -eq 1 ]; then echo "$passed passed, $failed failed, 1 skipped (locale)"; else echo "$passed passed, $failed failed"; fi
[ "$failed" -eq 0 ]
