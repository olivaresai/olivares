#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Steps 2-7 of the TEST purchase journey (the license lifecycle «Done when» run), after buy-test.sh (step 1), for the install kind
# «A binary you installed yourself». A buyer's journey: nothing runs that the license email and the portal do not
# print, except the lines marked TESTER (the sandbox signer's trust, the sandbox service endpoint, a fresh
# engine's first-admin setup, turning on the optional module step 5 calls, and the clock and network moves of steps 6-7).
#
# It installs a binary in /usr/local/bin, starts an engine, moves the wall clock and blocks the license service,
# so it runs as root on a THROWAWAY guest only (JOURNEY_THROWAWAY=yes), never on a shared host.
#
#   JOURNEY_EMAIL=email.txt JOURNEY_KEY=olivares-license.key JOURNEY_THROWAWAY=yes \
#     JOURNEY_TRUST_PUBKEY=<sandbox public key> JOURNEY_CONNECT_ENDPOINT=https://licenses-sandbox.olivares.ai \
#     bash scripts/purchase-journey/journey-lab.sh
#
# Inputs (environment and files only):
#   JOURNEY_EMAIL             the license email's text part, as received (holds the download token: mode 600)
#   JOURNEY_KEY               the attachment olivares-license.key (mode 600)
#   JOURNEY_PORTAL            the portal's Downloads page as the buyer's browser saved it (HTML; holds download tokens:
#                             mode 600). Its binary lines must equal the email's; its linux/<arch> link is the download
#                             when the email has none. Optional when the email carries the download link.
#   JOURNEY_EDITION           engineer (default) or business: which paid call step 5 makes
#   JOURNEY_TRUST_PUBKEY      TESTER: the sandbox signer's public key (TEST keys are not signed by production's)
#   JOURNEY_CONNECT_ENDPOINT  TESTER: appended as --endpoint to connect start and refresh (the sandbox service)
#   JOURNEY_APPROVE_HOOK      optional executable, run as HOOK <request id> <fingerprint> when connect start
#                             asks the purchase owner to approve; without it the owner approves in the portal
#   JOURNEY_APPROVE_WAIT      seconds to wait for that approval (default 1800)
#   JOURNEY_DATA_DIR          the engine's data directory (default /var/lib/olivares, the email's)
#   JOURNEY_OUT               output directory (default ./out-journey)
#   JOURNEY_PLAN_ONLY=1       print what would run, and check the inputs, then stop
# Output: JOURNEY STEPn PASS|FAIL lines on stdout, every answer under JOURNEY_OUT. The download token, the key,
# the session token and the admin password are never printed. Exit 0 = every step PASS, 1 = a FAIL, 2 = bad input.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
. "$HERE/lab-lib.sh"
say() { echo "JOURNEY $(date -u +%H:%M:%SZ) $*"; }
bad() { say "INPUT FAIL $*"; exit 2; }

[ -n "${JOURNEY_EMAIL:-}" ] && [ -r "${JOURNEY_EMAIL}" ] || bad "JOURNEY_EMAIL (the license email's text, a readable file) is required"
[ -n "${JOURNEY_KEY:-}" ] && [ -r "${JOURNEY_KEY}" ] || bad "JOURNEY_KEY (the attachment olivares-license.key, a readable file) is required"
EDITION=${JOURNEY_EDITION:-engineer}
case "$EDITION" in
  engineer) PAID=/v1/m/knowledge/kbs; READ=/v1/m/knowledge/kbs; EXPORT=/v1/m/knowledge/memory/export
            BODY='{"name":"done-when","classification":"public"}' ;;
  business) PAID=/v1/m/finops/budgets; READ=/v1/m/finops/budgets; EXPORT=""
            BODY='{"name":"done-when","dimension":"global","key":"","limit_micro_usd":1000,"enabled":true}' ;;
  *) bad "JOURNEY_EDITION must be engineer or business" ;;
esac
if [ "${JOURNEY_PLAN_ONLY:-}" != 1 ]; then
  [ "${JOURNEY_THROWAWAY:-}" = yes ] || bad "JOURNEY_THROWAWAY=yes is required: this moves the clock and installs a binary; run it on a throwaway guest only"
  [ "$(id -u)" = 0 ] || bad "run as root on the throwaway guest (clock, /etc/hosts, /usr/local/bin)"
fi
D=${JOURNEY_DATA_DIR:-/var/lib/olivares}
O=${JOURNEY_OUT:-$PWD/out-journey}; mkdir -p "$O"; chmod 700 "$O"
W=$(mktemp -d); trap 'rm -rf "$W"' EXIT

# What the email (and the portal) print.
python3 -I "$HERE/email-steps.py" --email "$JOURNEY_EMAIL" ${JOURNEY_PORTAL:+--portal "$JOURNEY_PORTAL"} > "$W/steps.json" 2> "$W/email-steps.err" \
  || { redact < "$W/email-steps.err" > "$O/email-steps.err"; bad "$(cat "$O/email-steps.err")"; }
redact < "$W/email-steps.err" > "$O/email-steps.err"
field() { python3 -I -c 'import json,sys; v=json.load(open(sys.argv[1])).get(sys.argv[2], ""); print("\n".join(v) if isinstance(v,list) else json.dumps(v) if isinstance(v,dict) else v)' "$W/steps.json" "$1"; }
ARCH=$(uname -m); case "$ARCH" in x86_64) ARCH=amd64 ;; aarch64) ARCH=arm64 ;; esac
mapfile -t CMD < <(field binary_commands)
URL=$(field download_url); APPLY=$(field apply_binary)
TESTER_EP=${JOURNEY_CONNECT_ENDPOINT:+ --endpoint $JOURNEY_CONNECT_ENDPOINT}
if [ -n "$URL" ]; then say "email: download link $(printf '%s' "$URL" | redact)"
else
  PLINK=$(python3 -I -c 'import json,sys; print(json.load(open(sys.argv[1])).get("portal_links", {}).get(sys.argv[2], ""))' "$W/steps.json" "linux/$ARCH")
  [ -n "$PLINK" ] || bad "the email has no download link and the portal page has no linux/$ARCH link"
  say "email: no download link; download from the portal's Downloads page: $(printf '%s' "$PLINK" | redact | cut -c1-90)…"
fi
say "email: ${#CMD[@]} binary lines; apply: ${APPLY:-not stated}"
for c in "${CMD[@]}"; do say "BUYER $c"; done
case "${CMD[*]}" in *"connect start"*) ;; *) say "NOTE the email prints no connect start line" ;; esac
[ -n "$TESTER_EP" ] && say "TESTER$TESTER_EP (appended to connect start and connect refresh)"
[ -n "${JOURNEY_TRUST_PUBKEY:-}" ] && say "TESTER license trust set (the sandbox signer)"
PORTAL_OK=PASS
if [ -n "${JOURNEY_PORTAL:-}" ]; then
  if [ "$(field portal_matches_email)" = True ]; then say "portal matches the email (binary lines)"; else PORTAL_OK=FAIL; say "portal DIFFERS from the email:"; field portal_binary_commands | sed 's/^/  portal| /'; fi
fi
[ "${JOURNEY_PLAN_ONLY:-}" = 1 ] && { say "PLAN ONLY: nothing run"; exit 0; }

declare -A R
mark() { R[$1]=$2; say "STEP$1 $2 ${*:3}"; }

# Step 2: download as the email says (its link lists the platforms), or from the portal's Downloads page.
if [ -n "$URL" ]; then
  c=$(fetch_url "$URL" -s -m 60 -o "$W/listing.txt" -w '%{http_code}')
  redact < "$W/listing.txt" > "$O/2-listing.txt"
  LINK=$(grep -E "^ *linux/$ARCH: " "$W/listing.txt" | awk '{print $2}' | head -1)
else
  c="portal"; LINK=$PLINK; echo "the portal's linux/$ARCH link" > "$O/2-listing.txt"
fi
ARCHIVE=""; s2=FAIL
if { [ "$c" = 200 ] || [ "$c" = portal ]; } && [ -n "$LINK" ]; then
  c2=$(fetch_url "$LINK" -s -m 600 -D "$W/artifact.headers" -o "$W/artifact.tgz" -w '%{http_code}')
  redact < "$W/artifact.headers" > "$O/2-artifact.headers"
  NAME=$(grep -i '^content-disposition:' "$W/artifact.headers" | sed -E 's/.*filename="([^"]+)".*/\1/' | tr -d '\r')
  WANT=$(grep -i '^olivares-artifact-sha256:' "$W/artifact.headers" | awk '{print $2}' | tr -d '\r')
  GOT=$(sha256sum "$W/artifact.tgz" | cut -c1-64)
  RELV=$(grep -i '^olivares-release-version:' "$W/artifact.headers" | awk '{print $2}' | tr -d '\r')  # the stable manifest's version, on the portal's link
  NAMED=no; [ -n "$NAME" ] && python3 -I "$HERE/checks.py" archive "$NAME" "$ARCH" "$RELV" && NAMED=yes
  [ "$c2" = 200 ] && [ "$NAMED" = yes ] && [ -n "$WANT" ] && [ "$GOT" = "$WANT" ] && { s2=PASS; ARCHIVE=$W/$NAME; mv "$W/artifact.tgz" "$ARCHIVE"; }
  mark 2 $s2 "listing $c; linux/$ARCH -> $c2 ${NAME:-no filename} (the manifest's name olivares_<version>_linux_$ARCH.tar.gz${RELV:+, version $RELV}: $NAMED); sha256 $GOT, manifest says ${WANT:-nothing}"
else
  mark 2 FAIL "listing $c; no linux/$ARCH link ($(head -c 300 "$O/2-listing.txt" | tr '\n' ' '))"
fi
[ -n "$ARCHIVE" ] || { say "RESULT FAIL: no archive, steps 3-7 not run"; exit 1; }

# The portal's "Unpack the archive", then the binary installed by hand.
mkdir -p "$W/x"; tar -xzf "$ARCHIVE" -C "$W/x" || { say "RESULT FAIL: the archive does not unpack"; exit 1; }
BIN=$(find "$W/x" -type f -name olivares -perm -u+x | head -1)
[ -n "$BIN" ] || { say "RESULT FAIL: no olivares binary in the archive"; exit 1; }
install -m 0755 "$BIN" /usr/local/bin/olivares
say "binary $(sha256sum /usr/local/bin/olivares | cut -c1-64) $(olivares version 2>&1 | head -1)"

# TESTER: a fresh engine (the buyer's is already running): trust, serve, first admin.
mkdir -p "$D"; cp "$JOURNEY_KEY" "$PWD/olivares-license.key" 2>/dev/null || :
[ -f "$PWD/olivares-license.key" ] || { say "RESULT FAIL: cannot place olivares-license.key in $PWD"; exit 1; }
if [ -n "${JOURNEY_TRUST_PUBKEY:-}" ]; then
  olivares license trust set --data-dir "$D" --public-key "$JOURNEY_TRUST_PUBKEY" --state current > "$O/0-trust.txt" 2>&1; say "TESTER trust set rc=$?"
fi
PORT=19400; PID=0
umask 077; ADMIN=journey-admin@lab.invalid
python3 -I -c 'import secrets; print(secrets.token_urlsafe(24))' > "$W/pw"
serve() { olivares serve --data-dir "$D" --insecure --listen 127.0.0.1:$PORT --grpc-listen 127.0.0.1:$((PORT+1)) >> "$O/serve.log" 2>&1 & PID=$!
  for _ in $(seq 1 180); do curl -sf -o /dev/null http://127.0.0.1:$PORT/v1/server-info && return 0; sleep 1; done; say "serve did not answer"; return 1; }
serve || { say "RESULT FAIL: the engine did not start"; exit 1; }
python3 -I - "$O/serve.log" "$ADMIN" "$W/pw" > "$W/setup.json" <<'PY'
import json, re, sys
tok = re.search(r"^\s*Token: (\S+)", open(sys.argv[1]).read(), re.M).group(1)
print(json.dumps({"token": tok, "email": sys.argv[2], "password": open(sys.argv[3]).read().strip(), "organization": "Journey Lab"}))
PY
ORG=$(curl -s -H 'Content-Type: application/json' --data @"$W/setup.json" http://127.0.0.1:$PORT/v1/setup | python3 -I -c 'import json,sys;print(json.load(sys.stdin)["organization"]["id"])' 2>/dev/null)
rm -f "$W/setup.json"; sed -i -E 's/^(\s*Token: ).*/\1<redacted>/' "$O/serve.log"
[ -n "$ORG" ] || { say "RESULT FAIL: first-admin setup failed"; exit 1; }
say "TESTER setup done (organization $ORG)"
login() { python3 -I -c 'import json,sys;print(json.dumps({"email":sys.argv[1],"password":open(sys.argv[2]).read().strip()}))' "$ADMIN" "$W/pw" > "$W/login.json"
  curl -s -H 'Content-Type: application/json' --data @"$W/login.json" http://127.0.0.1:$PORT/v1/auth/login \
    | python3 -I -c 'import json,sys;t=json.load(sys.stdin).get("token","");print("Authorization: Bearer "+t)' > "$W/auth.h"; rm -f "$W/login.json"; }
api() { local code; code=$(curl -s -o "$O/$1.json" -w '%{http_code}' -X "$2" -H @"$W/auth.h" -H "X-Olivares-Tenant: $ORG" \
    -H 'Content-Type: application/json' ${4:+--data "$4"} "http://127.0.0.1:$PORT$3"); echo "$code" > "$O/$1.code"
  say "  $2 $3 -> $code $(head -c 240 "$O/$1.json" | tr '\n' ' ')"; }
apply() { if [ "$APPLY" = "kill -HUP <pid>" ]; then kill -HUP $PID; sleep 4; say "BUYER kill -HUP <pid> after $1"; else say "the email says no way to apply: nothing applied after $1"; fi; }
valid() { grep -qiE '^[[:space:]]*"?status"?:[[:space:]]*"?valid' "$1"; }
body() { printf '%s' "${BODY/done-when/$1}"; }
status() { olivares license status --data-dir "$D" > "$O/$1-status.txt" 2>&1; local rc=$?; sed 's/^/  status| /' "$O/$1-status.txt" | head -20; return $rc; }

# Step 3: install as the email says, every binary line in order (connect start waits for the owner's approval).
s3=PASS
for i in "${!CMD[@]}"; do
  line=${CMD[$i]}
  case "$line" in *"connect start"*|*"connect refresh"*) line="$line$TESTER_EP" ;; esac
  run_buyer "3-line$((i+1))" "$line"; rc=$?
  if [ $rc != 0 ] && [[ "$line" == *"connect start"* ]]; then
    REQ=$(grep -o -m1 'req_[A-Za-z0-9_-]*' "$O/3-line$((i+1)).txt" | head -1)
    FP=$(grep -i -m1 'fingerprint' "$O/3-line$((i+1)).txt" | grep -o -E '([0-9a-f]{2}:){7}[0-9a-f]{2}' | head -1)
    say "APPROVE-ME ${REQ:-no-request-id} ${FP:-no-fingerprint}"
    [ -n "${JOURNEY_APPROVE_HOOK:-}" ] && [ -n "$REQ" ] && { "$JOURNEY_APPROVE_HOOK" "$REQ" "$FP" > "$O/3-approve-hook.txt" 2>&1; say "approve hook rc=$?"; }
    end=$(( $(date +%s) + ${JOURNEY_APPROVE_WAIT:-1800} ))
    while [ $rc != 0 ] && [ "$(date +%s)" -lt "$end" ]; do sleep 20; run_buyer "3-line$((i+1))-again" "$line" > /dev/null; rc=$?; done
    say "BUYER the same connect start again rc=$rc"
  fi
  say "BUYER line $((i+1)) rc=$rc"; [ $rc = 0 ] || s3=FAIL
  case "$line" in *"license install"*|*"connect start"*|*"connect refresh"*) apply "line $((i+1))" ;; esac
done
verify 3; vrc=$?; read -r ISSUED0 LEASE0 LEASE0_EPOCH PHASE0 < "$W/3.cred"
valid "$O/3-verify.json" || s3=FAIL
[ "$PORTAL_OK" = PASS ] || s3=FAIL
mark 3 $s3 "every line rc 0, verify status valid, portal equal: credential issued ${ISSUED0:-?} lease_until ${LEASE0:-?} phase ${PHASE0:-?} (verify rc $vrc)"

# Step 4: status, CLI and console.
status 4; src=$?; login; api 4-console-license GET /v1/console/license
s4=FAIL
if [ $src = 0 ] && valid "$O/4-status.txt" && grep -qi "$EDITION" "$O/4-status.txt" \
   && ! grep -qi 'not_activated' "$O/4-status.txt" "$O/4-console-license.json" \
   && grep -q '"status":"valid"' "$O/4-console-license.json" && grep -q "\"licensed_edition\":\"$EDITION\"" "$O/4-console-license.json"; then s4=PASS; fi
mark 4 $s4 "license status and /v1/console/license: valid, $EDITION, not not_activated"

# Step 5: the paid call. TESTER turns on the optional module (knowledge or finops, off on a fresh node) first.
MOD=$(read_module "$PAID")
api 5-modules GET /v1/console/modules
if [ "$(cat "$O/5-modules.code")" = 200 ]; then
  SEL=$(module_selection_with "$O/5-modules.json" "$MOD")
  if [ -n "$SEL" ]; then
    api 5-module-on PUT /v1/console/modules "$SEL"
    say "TESTER module $MOD on ($(cat "$O/5-module-on.code"))"
  fi
fi
api 5-paid POST "$PAID" "$(body done-when)"
[ "$(cat "$O/5-paid.code")" = 201 ] && mark 5 PASS "$PAID 201" || mark 5 FAIL "$PAID $(cat "$O/5-paid.code")"

# Step 6: past the first lease with nothing done: the clock to lease_until + 10 min, the engine left running.
s6=FAIL
if [ "${LEASE0_EPOCH:--}" != - ]; then
  timedatectl set-ntp false > /dev/null 2>&1 || :
  date -u -s "@$((LEASE0_EPOCH + 600))" > /dev/null; say "TESTER clock -> $(date -u +%FT%TZ)"; sleep 90
  status 6; src=$?; login; api 6-paid POST "$PAID" "$(body done-when-6)"
  verify 6; read -r ISSUED1 LEASE1 LEASE1_EPOCH PHASE1 < "$W/6.cred"
  newer=no; [ "${ISSUED0:--}" != - ] && [ "${ISSUED1:--}" != - ] && [ "$ISSUED1" \> "$ISSUED0" ] && newer=yes
  if [ "${PHASE1:-}" = term ]; then ENDS1=$(date -u -d "${LEASE1:-}" +%s 2>/dev/null || echo 0); else ENDS1=${LEASE1_EPOCH:-0}; fi  # a term credential has no lease: its expires_at stands in
  future=no; [ "$ENDS1" != - ] && [ "$ENDS1" -gt "$(date +%s)" ] && future=yes
  [ $src = 0 ] && valid "$O/6-status.txt" && [ "$(cat "$O/6-paid.code")" = 201 ] && [ $newer = yes ] && [ $future = yes ] && s6=PASS
  mark 6 $s6 "status rc $src $(grep -m1 -iE '^[[:space:]]*"?status"?:' "$O/6-status.txt" | tr -d ' ,'); paid $(cat "$O/6-paid.code"); credential issued ${ISSUED1:-?} (newer: $newer) lease_until ${LEASE1:-?} phase ${PHASE1:-?} (in the future: $future)"
else
  mark 6 FAIL "no lease_until read from the installed credential"
fi

# Step 7: the license service unreachable (network level), then the clock past the current lease.
HOST=$(printf '%s' "${JOURNEY_CONNECT_ENDPOINT:-https://licenses.olivares.ai}" | sed -E 's#^https?://([^/:]+).*#\1#')
for ip in $(getent ahosts "$HOST" | awk '{print $1}' | sort -u); do
  case "$ip" in *:*) ip6tables -I OUTPUT -d "$ip" -j REJECT 2>/dev/null ;; *) iptables -I OUTPUT -d "$ip" -j REJECT 2>/dev/null ;; esac
done
echo "127.0.0.9 $HOST" >> /etc/hosts; say "TESTER blocked $HOST (iptables REJECT and /etc/hosts)"
verify 7a; read -r _ LEASE2 LEASE2_EPOCH _ < "$W/7a.cred"
login; api 7a-paid-inside-lease POST "$PAID" "$(body done-when-7a)"
[ "${LEASE2_EPOCH:--}" = - ] && LEASE2_EPOCH=$(date +%s)
date -u -s "@$(( LEASE2_EPOCH + 600 ))" > /dev/null; say "TESTER clock -> $(date -u +%FT%TZ) (lease_until was ${LEASE2:-?})"; sleep 90
status 7; login; api 7-console-license GET /v1/console/license; api 7-paid POST "$PAID" "$(body done-when-7)"; api 7-read GET "$READ"
[ -n "$EXPORT" ] && api 7-export GET "$EXPORT"
# The cause and the next step in one sentence: the engine's own sentence for a lapsed renewal (checks.py).
cause() { python3 -I "$HERE/checks.py" cause "$1"; }
cause "$O/7-status.txt" && cause "$O/7-console-license.json" && s7a=PASS || s7a=FAIL
[ "$(cat "$O/7a-paid-inside-lease.code")" = 201 ] && s7b=PASS || s7b=FAIL
s7c=$(read_verdict "$O/7-read.code" "$O/7-read.json" done-when)
s7d=PASS; [ -n "$EXPORT" ] && { [ "$(cat "$O/7-export.code")" = 200 ] || s7d=FAIL; }
s7=FAIL; [ $s7a$s7b$s7c$s7d = PASSPASSPASSPASS ] && s7=PASS
mark 7 $s7 "cause+next step in status and console: $s7a; paid inside the lease while blocked: $s7b ($(cat "$O/7a-paid-inside-lease.code")); paid past it: $(cat "$O/7-paid.code"); stored data readable ($(read_module "$READ") module, GET $READ -> $(cat "$O/7-read.code")): $s7c; exportable: $s7d${EXPORT:+ ($EXPORT)}"

kill $PID 2>/dev/null; wait $PID 2>/dev/null
timedatectl set-ntp true > /dev/null 2>&1 || :
fails=""; for n in 2 3 4 5 6 7; do [ "${R[$n]:-FAIL}" = PASS ] || fails="$fails $n"; done
[ -z "$fails" ] && { say "RESULT PASS steps 2-7"; exit 0; }
say "RESULT FAIL steps:$fails"; exit 1
