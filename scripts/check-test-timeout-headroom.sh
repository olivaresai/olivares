#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-test-timeout-headroom.sh — warn before a per-binary time limit becomes a cliff.
#
# CENSUS-SUBJECT: external
# Its subject is a CI RUN (a log), not the tree. Passing over an empty repository would be correct;
# passing without a log would not, so missing durations return COULD NOT CHECK.
#
# WHY THIS EXISTS, measured on 2026-08-19 with two precedents for the SAME failure.
#
# `go test -timeout N` kills the package binary when it reaches N. Its panic names the
# test IN FLIGHT, which is rarely responsible: on 2026-08-19, run 32233087960 killed
# modules/compliance at 45m00, naming a test that had run for **22 s**, and modules/governance
# naming one at **3 s**. Neither was stuck. The PACKAGE BUDGET had run out.
#
# THE FAILURE STARTS WITH THE PREVIOUS DAY'S SUCCESS. A package at 44 of 45 minutes passes
# SILENTLY. There is no signal between comfortable and dead. Measured in that night's
# race-modules job: 54,0 → 64,4 → 57,9 → 58,5 → 66,3 → **79,0 min**, passing until the last run.
#
# This repository already documented the problem. The Taskfile comment for
# `test:race-hot:modules` says, from 2026-07-25:
#
#     modules/governance measured 1120s (18m41s) […] i.e. 93% of a 20m per-binary cap, so the
#     cap was one slow runner away from failing a passing suite.
#
# Someone calculated that margin MANUALLY and wrote it in PROSE, but nobody checked it again.
# Twenty-five days later the same package exceeded 45 minutes — 2,4× — and the limit had risen
# from 20m to 45m that morning after three packages died at exactly 1200,4 s. Raising the limit
# had already been tried: it bought hours. A number in prose ages silently; this one aged 2,4×.
#
# The missing piece was an instrument to monitor the MARGIN.
#
# READ THE LIMIT FROM THE LOG. It comes from the same `go test … -timeout 45m …` line
# that produced the durations, per JOB. This keeps the gate aligned with what it measures.
# When the limit rises again, the threshold follows automatically. A manually written cap
# here would have become stale in exactly the same way as the prose this file corrects.
#
# THE THREE ANSWERS
#   CLEAN (0)           all packages below the headroom threshold
#   BROKEN (1)          at least one crosses it — NAMED, with its percentage
#   COULD NOT CHECK (2) no log, no durations, or a job with durations but no readable cap
#
# The third case deliberately includes a job whose cap cannot be read. Skipping it would
# report success without covering that job. A gate's coverage is limited by what it can
# DISCOVER, even when the checks it performs are correct.
#
# USAGE
#   scripts/check-test-timeout-headroom.sh <log-file>        # offline, deterministic (used by the suite)
#   scripts/check-test-timeout-headroom.sh --fetch [run-id] # download the latest mainline-ci log
#
# THRESHOLD: OLIVARES_HEADROOM_PCT (default 75). With a 45m cap this is 33m45s. On the
# 2026-08-19 data it would have named eventing (36,1 min = 80%) BEFORE it timed out;
# on the 2026-07-25 data it would have named governance at 93%.

set -euo pipefail
# FIX THE LOCALE. The measuring awk already uses LC_ALL=C and emits «10.0», but bash's
# `printf %.1f` in the verdict and the listing's awk inherited the user's locale. Under
# es_ES.UTF-8, bash rejects «10.0» with «printf: 10.0: invalid number», expecting a comma,
# and the instrument exits 1 after printing CLEAN. Measured on 2026-09-05 in preflight
# with inherited LC_ALL=es_ES.UTF-8: 31/7 in the suite; with C, 38/0. A numeric instrument
# fixes its locale instead of inheriting the caller's language. Limits and thresholds stay
# the same. test-check-test-timeout-headroom.sh exercises a decimal-comma locale.
export LC_ALL=C

THRESHOLD="${OLIVARES_HEADROOM_PCT:-75}"

case "${1:-}" in
  --raw)
    # PREFIX-FREE MODE: the normal parser cannot read a raw log. It separates the
    # `<job>\t<step>\t` prefix by finding tabs, but in a log saved by a job with `tee`,
    # the FIRST tab belongs to Go (`FAIL\tpackage\t7284.106s`). It consumes the marker
    # and reports «COULD NOT CHECK: the log contains NO durations» for a log full of them.
    # Measured on 2026-08-26 against a real `race-rest` log: rc=2 with three durations present.
    #
    # With `--raw`, the job is NAMED in the command instead of inferred, and no prefix is removed.
    # The census can therefore run INSIDE the job, where it is useful. `--fetch` requires
    # `gh run view --log`, which needs the ENTIRE run finished and cannot measure its own run.
    [ $# -ge 3 ] || { echo "usage: $0 --raw <job-name> <log-file>" >&2; exit 2; }
    FIXED_JOB="$2"
    LOG="$3"
    [ -r "$LOG" ] || { echo "NO_HE_PODIDO_MIRAR — cannot read $LOG" >&2; exit 2; }
    ;;
  --fetch)
    run="${2:-}"
    if [ -z "$run" ]; then
      run=$(gh run list --workflow mainline-ci.yml --limit 1 --json databaseId -q '.[0].databaseId' 2>/dev/null || true)
    fi
    if [ -z "$run" ]; then
      echo "NO_HE_PODIDO_MIRAR — no mainline-ci run available to read"
      exit 2
    fi
    LOG=$(mktemp "${TMPDIR:-/tmp}/headroom-XXXXXX")
    trap 'rm -f "$LOG"' EXIT
    if ! gh run view "$run" --log > "$LOG" 2>/dev/null; then
      echo "NO_HE_PODIDO_MIRAR — could not download the log for run $run"
      exit 2
    fi
    echo "run $run"
    ;;
  "")
    echo "NO_HE_PODIDO_MIRAR — missing log file (or --fetch)"
    exit 2
    ;;
  *)
    LOG="$1"
    if [ ! -r "$LOG" ]; then
      echo "NO_HE_PODIDO_MIRAR — cannot read '$LOG'"
      exit 2
    fi
    ;;
esac

# One pass: per-job caps, per-job durations, and the verdict.
# `gh run view --log` yields <job>\t<step>\t<timestamp> <content>, and the CONTENT
# contains its own tabs (`ok\tpackage\t1.2s`). Split the prefix by position and treat
# the rest as text: splitting everything on \t would mix the two layers.
output=$(LC_ALL=C awk -v threshold="$THRESHOLD" -v fixed_job="${FIXED_JOB:-}" '
  function to_seconds(txt,   n, u) {
    # 45m | 2700s | 1h30m0s → seconds. Returns -1 if unrecognized.
    if (txt ~ /^[0-9]+h[0-9]+m[0-9.]+s$/) { split(txt, p, /[hms]/); return p[1]*3600 + p[2]*60 + p[3] }
    if (txt ~ /^[0-9.]+h$/) { n = txt; sub(/h$/, "", n); return n * 3600 }
    if (txt ~ /^[0-9.]+m$/) { n = txt; sub(/m$/, "", n); return n * 60 }
    if (txt ~ /^[0-9.]+s$/) { n = txt; sub(/s$/, "", n); return n + 0 }
    return -1
  }
  {
    line = $0
    job = ""
    # With `--raw` there is NO PREFIX TO REMOVE: the job is named and the tabs belong to Go.
    # Removing them here is exactly the defect `--raw` prevents.
    if (fixed_job != "") {
      job = fixed_job
      rest = line
    } else
    # Prefix: two tab-separated fields before the content.
    if (match(line, /\t/)) {
      job = substr(line, 1, RSTART - 1)
      rest = substr(line, RSTART + 1)
      if (match(rest, /\t/)) rest = substr(rest, RSTART + 1)
    } else {
      rest = line
    }
    if (job == "") job = "(no job)"

    # 0) go test INVOCATIONS distinguish a missing cap from one we cannot see.
    # `go test` without -timeout uses the DOCUMENTED DEFAULT of Go, 10m.
    # Measured on 2026-08-19 in run 32233087960: `examples` runs
    # `go test ./... && ./scripts/check-boundary.sh` and produces 3 durations, so its cap
    # is inferable as 600s. `control-plane` MIXES invocations with and without a cap, so one
    # number per job is unjustified. `fuzz` has durations and NO command in its log: a real blind spot.
    # These three situations previously received the same answer.
    # REQUIRE THE START OF `go test`, not merely its presence. Measured on 2026-08-19:
    # `examples` prints
    # «next: cd …/.examples-tmp/bring-your-own-… && go test ./... && ./scripts/check-boundary.sh».
    # That is an INSTRUCTION TO THE READER, not an executed command. Matching presence alone
    # made the gate infer a 600s cap from PROSE and present it as data. An invented cap is
    # worse than none: the absence of a cap is reported.
    content = rest
    # NO repetition braces: the awk on this machine does not apply interval expressions, so `{4}`
    # silently had no effect. Normalization did nothing and the suite fell to 22/5 without
    # the pattern looking responsible. Measured on 2026-08-19.
    sub(/^[0-9-]+T[0-9:.]+Z[ \t]*/, "", content)                      # runner timestamp
    sub(/^##\[group\]Run[ \t]+/, "", content)                        # command echo from Actions
    sub(/^\+[ \t]+/, "", content)                                    # `set -x`
    sub(/^[ \t]+/, "", content)
    # Environment prefix: `GOWORK=off go test ./...` is an invocation, not prose. The examples
    # smokes use exactly this form. Repeatedly remove NAME=value pairs and an initial `env`,
    # because there may be several. Use `sub` without `{n}` for the reason above.
    while (content ~ /^env[ \t]/ || content ~ /^[A-Za-z_][A-Za-z_0-9]*=[^ \t]*[ \t]/) {
      sub(/^env[ \t]+/, "", content)
      sub(/^[A-Za-z_][A-Za-z_0-9]*=[^ \t]*[ \t]+/, "", content)
    }
    if (content ~ /^go test([ \t]|$)/ && content !~ /-timeout[ =]/) {
      # Start a SEGMENT with the documented default cap of Go. Per INVOCATION, not per job:
      # `control-plane` mixes commands with and without -timeout. One number for the job
      # would invent headroom for half its packages or false alarms for the other half.
      cap_actual[job] = 600
      derived_current[job] = 1
      derived_jobs[job] = 1
    }

    # 1) The cap, from the command line that produced the durations.
    if (match(rest, /-timeout[ =][0-9hms.]+/)) {
      t = substr(rest, RSTART, RLENGTH)
      sub(/^-timeout[ =]/, "", t)
      s = to_seconds(t)
      if (s > 0) {
        # Start a NEW segment. Subsequent packages in this job are measured against
        # THIS cap, not the minimum across the entire job.
        cap_actual[job] = s
        derived_current[job] = 0
      }
      next
    }

    # 2) Per-package durations.
    if (match(rest, /(^|[^A-Za-z])(ok|FAIL)[ \t]+[^ \t]+[ \t]+[0-9.]+s([ \t]|$)/)) {
      chunk = substr(rest, RSTART, RLENGTH)
      nf = split(chunk, c, /[ \t]+/)
      # c[] may start with garbage if the match began at the separator.
      for (i = 1; i <= nf; i++) if (c[i] == "ok" || c[i] == "FAIL") break
      if (i + 2 > nf) next
      state = c[i]; package = c[i+1]; dur = c[i+2]
      if (package !~ /\//) next
      sub(/s$/, "", dur)
      key = job "|" package
      if (!(key in seen) || dur + 0 > elapsed[key]) {
        seen[key] = 1; elapsed[key] = dur + 0; state_of[key] = state; job_of[key] = job
        # The cap IN EFFECT when this duration was printed, captured here rather than in END.
        if (job in cap_actual) { cap_of[key] = cap_actual[job]; derived_of[key] = derived_current[job] }
        else if (key in cap_of) { delete cap_of[key] }
      }
    }
  }
  END {
    total = 0; no_cap = 0; worst = 0
    for (key in seen) {
      total++
      j = job_of[key]
      # MIXED: the job has an explicit -timeout AND an invocation without it. Caps are per
      # INVOCATION and durations per PACKAGE, so assigning either cap to the whole job would
      # invent headroom or a false alarm. Report the ambiguity instead of guessing.
      # Without a current segment, there is nothing to infer: the duration preceded every
      # visible command. Report that blind spot instead of substituting a plausible number.
      if (!(key in cap_of)) { no_cap++; no_cap_jobs[j] = 1; continue }
      cap_j = cap_of[key]; derived = derived_of[key]
      pct = elapsed[key] * 100.0 / cap_j
      if (pct > worst) worst = pct
      if (pct >= threshold + 0) {
        split(key, k, "|")
        printf "CROSSES\t%.1f\t%s\t%.1f\t%.1f\t%s\n", pct, k[2], elapsed[key] / 60, cap_j / 60, (derived ? state_of[key] " · limit = Go default 10m" : state_of[key])
      }
    }
    printf "SUMMARY\t%d\t%d\t%.1f\n", total, no_cap, worst
    for (j in no_cap_jobs) printf "NOCAP\t%s\n", j
    for (j in derived_jobs) printf "DERIVED\t%s\n", j
  }
' "$LOG")

summary=$(printf '%s\n' "$output" | grep '^SUMMARY' | head -1)
total=$(printf '%s' "$summary" | cut -f2)
no_cap=$(printf '%s' "$summary" | cut -f3)
worst=$(printf '%s' "$summary" | cut -f4)

if [ "${total:-0}" -eq 0 ]; then
  echo "NO_HE_PODIDO_MIRAR — log contains no package durations ('ok'/'FAIL' plus time)."
  echo "  Without durations, there is no headroom to measure; zero cannot be read as spare capacity."
  exit 2
fi

# `grep` with no matches returns 1, and under `set -e` that kills the ENTIRE assignment:
# the script exited 1 without printing a line. `|| true` distinguishes «none found»
# from «failed». Measured on 2026-08-19 when these three were added.
derived_list=$(printf '%s\n' "$output" | grep '^DERIVED' | cut -f2 | sort || true)
if [ -n "$derived_list" ]; then
  echo "LIMIT DERIVED from the documented Go default (10m), not read from the command, in:"
  printf '%s\n' "$derived_list" | sed 's|^|    job: |'
  echo "  A 'go test' without -timeout uses 600s; its limit is not unknown. This distinguishes"
  echo "  derived values from observed values; both are valid but must be identified."
fi

if [ "${no_cap:-0}" -gt 0 ]; then
  echo "NO_HE_PODIDO_MIRAR — $no_cap package(s) have durations printed before any visible test"
  echo "  command in their job, so no command segment provides a limit:"
  # `grep` with no matches returns 1; under `set -e` that kills the ENTIRE assignment.
  # The script exited 1 without printing a line. `|| true` distinguishes «none found» from «failed».
  blind=$(printf '%s\n' "$output" | grep '^NOCAP' | cut -f2 | sort || true)
  if [ -n "$blind" ]; then printf '%s\n' "$blind" | sed 's|^|      job: |'; fi
  echo "  Skipping them would leave the pass incomplete. A check must state what it discovered."
  exit 2
fi

crossing=$(printf '%s\n' "$output" | grep -c '^CROSSES' || true)
if [ "${crossing:-0}" -gt 0 ]; then
  echo "FAIL — $crossing of $total package(s) exceed ${THRESHOLD}% of their per-binary limit:"
  printf '%s\n' "$output" | grep '^CROSSES' | sort -t$'\t' -k2 -rn \
    | awk -F'\t' '{printf "    %5.1f%%  %-58s %5.1f of %.0f min  (%s)\n", $2, $3, $4, $5, $6}'
  echo "  The timeout kills the package binary; the panic names the active test, which may not be the cause."
  exit 1
fi

printf 'CLEAN — %d package(s) measured; worst at %.1f%% of its limit (threshold %s%%).\n' \
  "$total" "$worst" "$THRESHOLD"
