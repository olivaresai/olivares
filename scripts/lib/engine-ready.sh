# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# engine-ready.sh — source this. The live browser runners boot a fresh, demo-seeded engine and wait for
# it to answer before they sign in. The wait is a readiness wait, never a fixed deadline: it ends when
# /healthz answers, at once when the engine process exits, or at a bound.
#
# THE BOUND IS MEASURED, NOT GUESSED. A fixed 20 s stopped runs whose engine was still starting
# (the development suite / console-first-use, a measured run: 20 s from boot to the error). Five fresh demo-seeded
# boots on a CI host at load1 ~11 on 8 threads took 10.7, 11.8, 11.8, 11.5 and 20.2 s to answer, and a
# loaded GitHub runner once took 100 s. ENGINE_READY_BOUND_S defaults to 180 s, nearly twice the slowest
# boot ever seen; a run that needs more is a host to look at, and the error says so.

ENGINE_READY_BOUND_S="${ENGINE_READY_BOUND_S:-180}"

# wait_engine_ready PID URL LOG — rc 0 once URL answers (HTTP 2xx) while PID runs, and one line on stdout
# with the seconds it took. rc 1 when PID exits first (its exit status and LOG on stderr, at once), or
# when ENGINE_READY_BOUND_S passes (the address, the seconds waited, that the process still runs, and LOG).
wait_engine_ready() {
  local pid=$1 url=$2 log=$3 start=$SECONDS status
  while :; do
    if ! kill -0 "$pid" 2>/dev/null; then
      wait "$pid" 2>/dev/null
      status=$?
      echo "ERROR: the engine exited with status $status after $((SECONDS - start)) s, before it answered $url" >&2
      cat "$log" >&2
      return 1
    fi
    if curl -sf --max-time 5 "$url" >/dev/null 2>&1 && kill -0 "$pid" 2>/dev/null; then
      echo "==> The engine answered $url after $((SECONDS - start)) s"
      return 0
    fi
    if ((SECONDS - start >= ENGINE_READY_BOUND_S)); then
      echo "ERROR: the engine (pid $pid, still running) did not answer $url within ${ENGINE_READY_BOUND_S} s; its log:" >&2
      cat "$log" >&2
      return 1
    fi
    sleep 0.5
  done
}
