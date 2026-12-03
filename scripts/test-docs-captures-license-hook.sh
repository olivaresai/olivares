#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Selftest for the capture license hooks of scripts/docs-captures.sh: OLIVARES_CAPTURE_LICENSE_TRUST_PUB trusts a license
# key in every engine's data directory, OLIVARES_CAPTURE_BEFORE_START_HOOK runs on the main store before its first boot,
# and a 403 license_not_activated is named as such. It runs the REAL text, cut out of the script, with a stand-in
# binary and a stand-in curl: no engine and no network.
set -u -o pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
S="$ROOT/scripts/docs-captures.sh"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
ok=0
fail=0
pass() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
bad() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

# block_of <first line> <last line>: the script's text from that line to the next line equal to <last line>.
block_of() { awk -v a="$1" -v b="$2" '$0 == a { on = 1 } on { print } on && $0 == b { exit }' "$S"; }
block_of 'trust_capture_license() {' '}' >"$T/trust.sh"
block_of 'if [ -n "${OLIVARES_CAPTURE_BEFORE_START_HOOK:-}" ]; then' 'fi' >"$T/hook.sh"
block_of 'capability_status() {' '}' >"$T/status.sh"
for f in trust hook status; do
  [ -s "$T/$f.sh" ] || { bad "the $f block was not found in docs-captures.sh: the test would pass on nothing"; }
done

# A stand-in engine binary that records its argv, one argument per line, and exits with $FAKE_RC.
cat >"$T/olivares" <<'EOF'
#!/bin/sh
printf '%s\n' "$@" >"$FAKE_LOG"
exit "${FAKE_RC:-0}"
EOF
chmod 0755 "$T/olivares"
mkdir "$T/data"

# trust: unset changes nothing; set runs exactly `license trust set` on the named directory; a failure stops the run.
out="$(BIN="$T/olivares" FAKE_LOG="$T/argv" bash -c '. "$1"; trust_capture_license "$2"; echo done' _ "$T/trust.sh" "$T/data" 2>&1)"
if [ "$out" = done ] && [ ! -e "$T/argv" ]; then pass "trust: unset runs nothing"; else bad "trust: unset ran something ($out)"; fi
OLIVARES_CAPTURE_LICENSE_TRUST_PUB="$T/key.pub" BIN="$T/olivares" FAKE_LOG="$T/argv" \
  bash -c '. "$1"; trust_capture_license "$2"' _ "$T/trust.sh" "$T/data"
want="$(printf '%s\n' license trust set --data-dir "$T/data" --public-key "@$T/key.pub" --state current)"
if [ "$(cat "$T/argv" 2>/dev/null)" = "$want" ]; then pass "trust: runs license trust set --data-dir --public-key @file --state current"; else bad "trust: wrong command: $(tr '\n' ' ' <"$T/argv" 2>/dev/null)"; fi
OLIVARES_CAPTURE_LICENSE_TRUST_PUB="$T/key.pub" BIN="$T/olivares" FAKE_LOG="$T/argv" FAKE_RC=1 \
  bash -c '. "$1"; trust_capture_license "$2"; echo continued' _ "$T/trust.sh" "$T/data" >"$T/out" 2>&1
rc=$?
if [ "$rc" = 2 ] && ! grep -q continued "$T/out" && grep -q 'could not trust' "$T/out"; then pass "trust: a refused key stops the run (exit 2)"; else bad "trust: a refused key did not stop the run (rc $rc)"; fi

# hook: unset changes nothing; set gets <binary> <data-dir>; a failing hook stops the run.
rm -f "$T/argv"
out="$(BIN="$T/olivares" DATA="$T/data" bash -c '. "$1"; echo done' _ "$T/hook.sh" 2>&1)"
if [ "$out" = done ]; then pass "hook: unset runs nothing"; else bad "hook: unset printed $out"; fi
OLIVARES_CAPTURE_BEFORE_START_HOOK="$T/olivares" BIN=/opt/bin/olivares DATA="$T/data" FAKE_LOG="$T/argv" \
  bash -c '. "$1"' _ "$T/hook.sh" >/dev/null
if [ "$(cat "$T/argv" 2>/dev/null)" = "$(printf '%s\n' /opt/bin/olivares "$T/data")" ]; then pass "hook: called as <hook> <binary> <data-dir>"; else bad "hook: wrong arguments"; fi
OLIVARES_CAPTURE_BEFORE_START_HOOK="$T/olivares" BIN=/opt/bin/olivares DATA="$T/data" FAKE_LOG="$T/argv" FAKE_RC=3 \
  bash -c '. "$1"; echo continued' _ "$T/hook.sh" >"$T/out" 2>&1
rc=$?
if [ "$rc" = 2 ] && ! grep -q continued "$T/out" && grep -q 'hook failed (exit 3)' "$T/out"; then pass "hook: a failing hook stops the run (exit 2)"; else bad "hook: a failing hook did not stop the run (rc $rc)"; fi

# Order: the main store trusts the key and runs the hook before the main engine's first boot, and every other engine
# the run boots trusts it in its own data directory before its serve.
first_boot="$(grep -n -x 'start_engine' "$S" | head -1 | cut -d: -f1)"
trust_main="$(grep -n -x 'trust_capture_license "$DATA"' "$S" | cut -d: -f1)"
hook_main="$(grep -n -x 'if \[ -n "${OLIVARES_CAPTURE_BEFORE_START_HOOK:-}" \]; then' "$S" | cut -d: -f1)"
if [ -n "$first_boot" ] && [ -n "$trust_main" ] && [ -n "$hook_main" ] && [ "$trust_main" -lt "$hook_main" ] && [ "$hook_main" -lt "$first_boot" ]; then
  pass "order: trust, then the hook, then the main engine's first boot"
else
  bad "order: trust ($trust_main), hook ($hook_main) and first boot ($first_boot) are not in that order"
fi
for d in SETUP_DATA gallery_data fd; do
  t="$(grep -n "trust_capture_license \"\$$d\"" "$S" | head -1 | cut -d: -f1)"
  b="$(grep -n -E -- "--data-dir \"\\\$$d\"|DATA=\\\$$d start_engine" "$S" | head -1 | cut -d: -f1)"
  if [ -n "$t" ] && [ -n "$b" ] && [ "$t" -lt "$b" ]; then pass "order: \$$d trusts the key before its engine boots"; else bad "order: \$$d boots without trusting the key first ($t/$b)"; fi
done

# capability_status: 200, 501 and 403 edition_required describe a capability; 403 license_not_activated is named.
status_case() { # status_case <http status> <error code or ""> → prints "<rc>|<stdout>|<stderr>"
  mkdir -p "$T/cap"
  STATUS=$1 CODE=$2 DATA="$T/cap" PORT=1 TOKEN=t TENANT=n bash -c '
    curl() { local o=""; while [ $# -gt 0 ]; do [ "$1" = -o ] && o=$2; shift; done
      [ -n "$CODE" ] && printf "{\"error\":{\"code\":\"%s\"}}" "$CODE" >"$o" || printf "{}" >"$o"; printf "%s" "$STATUS"; }
    . "$1"; capability_status /v1/m/accessmap/graph' _ "$T/status.sh" >"$T/so" 2>"$T/se"
  printf '%s|%s|%s' "$?" "$(cat "$T/so")" "$(cat "$T/se")"
}
for c in "200||0|200|" "501||0|501|" "403|edition_required|0|403|" \
  "403|license_not_activated|1||ERROR: /v1/m/accessmap/graph returned HTTP 403 license_not_activated — activate the Business license on this data dir before capturing" \
  "403|forbidden|1||ERROR: /v1/m/accessmap/graph returned HTTP 403 without edition_required" \
  "500||1||ERROR: /v1/m/accessmap/graph returned HTTP 500; expected 200, 501 or 403 edition_required"; do
  IFS='|' read -r st code want_rc want_out want_err <<<"$c"
  got="$(status_case "$st" "$code")"
  if [ "$got" = "$want_rc|$want_out|$want_err" ]; then pass "capability_status: $st ${code:-no code}"; else bad "capability_status: $st ${code:-no code} gave $got"; fi
done

printf '%s ok, %s failed\n' "$ok" "$fail"
[ "$fail" = 0 ]
