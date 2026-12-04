#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# smoke.sh — runs the EXACT commands this example's README documents against the
# real single binary and asserts that a vendor-neutral OpenTelemetry GenAI span
# (gen_ai.*) sent over OTLP/HTTP materializes as attributed cost in FinOps. It is
# the example's reproducibility contract: if the OTel GenAI ingest path
# breaks — the receiver, the dual-name parsing, the cost pipeline — this fails.
#
# What it proves, end to end, against `olivares serve` with the Claude/OTEL
# source wired (semconv_opt_in=gen_ai_latest_experimental):
#   1. an OTLP/HTTP JSON trace export with one gen_ai.* span is accepted;
#   2. on a Business binary, its token usage surfaces in /v1/m/finops/spend/summary
#      (samples + tokens);
#   3. on a Business binary, the provider is attributed (openai), proving it is
#      parsed, not faked;
#   4. on a Community binary (the default build), that route answers the documented
#      403 edition_required refusal (or the FinOps handler's 501 refusal); any other status fails.
#
# Surface: connectors/claude (OTLP receiver + gen_ai profile), modules/finops.
#
# Usage:  examples/otel-genai-ingest/smoke.sh
# Requires: go-task (to build with the embedded source plugin if ./bin/olivares
#           is absent), curl, python3.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
HERE="$(cd "$(dirname "$0")" && pwd)"
BIN="${OLIVARES_BIN:-$ROOT/bin/olivares}"
# SMOKE_PORT pins the trio (PORT, PORT+1, OTLP) when you need determinism. The old
# fixed defaults (8961/8962/4328) are a latent collision on shared CI hosts — three
# runner installs share one box, so two concurrent examples jobs would fight for the
# same port and the loser reads as "engine never became healthy". Default to asking
# the kernel for three free ports instead (held open together so they cannot repeat).
OTLP_PORT_PIN="${OTLP_PORT:-}"   # an explicit OTLP_PORT wins over either branch
if [ -n "${SMOKE_PORT:-}" ]; then
  PORT="$SMOKE_PORT"
  GRPC_PORT="$((PORT + 1))"
  OTLP_PORT="$((PORT + 2))"
else
  read -r PORT GRPC_PORT OTLP_PORT < <(python3 - <<'PY'
import socket
socks = [socket.socket() for _ in range(3)]
for s in socks:
    s.bind(("127.0.0.1", 0))
print(*[s.getsockname()[1] for s in socks])
for s in socks:
    s.close()
PY
)
fi
if [ -n "$OTLP_PORT_PIN" ]; then OTLP_PORT="$OTLP_PORT_PIN"; fi
# The engine fork/execs the embedded Claude/OTEL source plugin from $TMPDIR, so it
# must be exec-capable. The dev container's /tmp is tmpfs+noexec; default to a
# repo-local scratch dir on the workspace disk. On a normal host (CI, a laptop)
# /tmp is fine — set OLIVARES_SMOKE_TMPDIR=/tmp to use it.
TMPBASE="${OLIVARES_SMOKE_TMPDIR:-$ROOT/.examples-tmp}"
mkdir -p "$TMPBASE"
WORK="$(mktemp -d "$TMPBASE/otel.XXXXXX")"
# mktemp -d crea 0700. El motor bajo prueba, si corre como root, lanza cada plugin de
# conector bajo un uid DEDICADO no-root, y ese hijo tiene que atravesar TODA la cadena
# hasta su binario. Un solo eslabon en 0700 lo para con EACCES, que se lee como noexec.
chmod 711 "$WORK"
export TMPDIR="$WORK"
BASE="http://127.0.0.1:$PORT"
OTLP="http://127.0.0.1:$OTLP_PORT"
PID=""

cleanup() {
  [ -n "$PID" ] && kill "$PID" 2>/dev/null || true
  [ -n "$PID" ] && wait "$PID" 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }
note() { echo "==> $*"; }

assert_eq() {
  if [ "$2" != "$3" ]; then fail "$1: got '$2', want '$3'"; fi
  echo "    ok: $1 = $2"
}

wait_health() {
  # 120s, not 20s: this asserts "the engine becomes healthy", not "the engine boots
  # fast on an idle box". Measured on the shared CI host (run 30645091384, job
  # 91204480202): the sibling govern-claude-code smoke needed 59s to reach the same
  # point in that very job, while this one gave up at 20s with a healthy engine
  # seconds away — cold boot (key generation + migrations) under concurrent Go test
  # jobs simply costs more than the old budget allowed.
  for _ in $(seq 1 240); do
    curl -sf "$BASE/healthz" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  return 1
}

api_get() { printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf --max-time 2 "$BASE$1" -H @- -H "X-Olivares-Tenant: $TENANT"; }

# The Claude/OTEL source ships embedded as an out-of-process plugin binary, so the
# binary must be built with `task build:bin` (which runs build:connectors). A plain
# `go build` of cmd/olivares would omit the plugin.
if [ ! -x "$BIN" ]; then
  note "building $BIN with embedded connectors (task build:bin)"
  ( cd "$ROOT" && task build:bin )
fi

# ---------------------------------------------------------------------------
# Step 1 — fresh install: setup, login, use the setup organization the source feeds.
# ---------------------------------------------------------------------------
note "fresh install: serve, one-time setup, login, use the setup organization"
"$BIN" serve --insecure \
  --listen "127.0.0.1:$PORT" --grpc-listen "127.0.0.1:$GRPC_PORT" \
  --data-dir "$WORK/data" >"$WORK/boot1.log" 2>&1 &
PID=$!
wait_health || { cat "$WORK/boot1.log" >&2; fail "engine never became healthy"; }

SETUP_TOKEN="$(grep -oE 'olst_[A-Z0-9]+' "$WORK/boot1.log" | head -1)"
[ -n "$SETUP_TOKEN" ] || fail "no one-time setup token on stdout"
curl -sf -X POST "$BASE/v1/setup" -H 'Content-Type: application/json' \
  -d "{\"token\":\"$SETUP_TOKEN\",\"email\":\"admin@local\",\"password\":\"correct-horse-battery-staple\"}" >/dev/null \
  || fail "setup failed"
TOKEN="$(python3 -c 'import sys,json;print(json.load(sys.stdin)["token"])' <<<"$(curl -sf -X POST "$BASE/v1/auth/login" -H 'Content-Type: application/json' \
  -d '{"email":"admin@local","password":"correct-horse-battery-staple"}')")"
[ -n "$TOKEN" ] || fail "login returned no token"
TENANT="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sf "$BASE/v1/auth/whoami" -H @- \
  | python3 -c 'import sys,json;print(json.load(sys.stdin)["grants"][0]["tenant"])')"
[ -n "$TENANT" ] || fail "could not resolve the setup organization"
note "tenant: $TENANT"

# Fresh installations leave optional modules off. Keep the administrator's
# selection and enable FinOps through the same API the console uses.
note "enable FinOps and wait for the module-selection restart"
api_get '/v1/console/modules' | python3 -c '
import json,sys
modules=json.load(sys.stdin)["modules"]
selected=[m["name"] for m in modules if m["selected"]]
if "finops" not in selected: selected.append("finops")
json.dump({"selected":selected},sys.stdout)' > "$WORK/modules.json"
MODULES_BODY="$WORK/modules-response.json"
MODULES_STATUS="$(printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -sS --max-time 10 \
  -o "$MODULES_BODY" -w '%{http_code}' -X PUT "$BASE/v1/console/modules" \
  -H @- -H 'Content-Type: application/json' --data-binary @"$WORK/modules.json")" \
  || fail "could not request the FinOps module selection"
# A fresh Community installation cannot activate Business modules. Verify the
# precise refusal, then still prove the edition-independent OTLP receiver below.
assert_finops_edition_refusal() {
  python3 -c '
import json,sys
error=json.load(open(sys.argv[1])).get("error", {})
sys.exit(not (error.get("code")=="edition_required" and
              error.get("capability")=="finops" and error.get("edition")=="business"))' "$1" \
    || fail "unexpected FinOps refusal: $(cat "$1")"
}
case "$MODULES_STATUS" in
  200)
    FINOPS_RUNNING=""
    for _ in $(seq 1 240); do
      if api_get '/v1/console/modules' 2>/dev/null | python3 -c '
import json,sys
sys.exit(not any(m["name"]=="finops" and m["running"]
                 for m in json.load(sys.stdin)["modules"]))' 2>/dev/null; then
        FINOPS_RUNNING=1; break
      fi
      sleep 0.5
    done
    [ -n "$FINOPS_RUNNING" ] || fail "FinOps never became running after restart"
    ;;
  403)
    assert_finops_edition_refusal "$MODULES_BODY"
    note "FinOps activation correctly refused below Business; continue with OTLP ingest"
    ;;
  *) fail "FinOps selection answered HTTP $MODULES_STATUS: $(cat "$MODULES_BODY")" ;;
esac

kill "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; PID=""

# ---------------------------------------------------------------------------
# Step 2 — restart with the Claude/OTEL source wired and the GenAI profile ON.
# The profile is opt-in (the gen_ai.* conventions are Development status): set
# semconv_opt_in to enable the vendor-neutral ingest for ANY OTel agent.
# ---------------------------------------------------------------------------
note "restart with the gen_ai OTLP source (OLIVARES_SOURCES_CONFIG)"
cat >"$WORK/sources.json" <<JSON
{"sources":[{"name":"genai-otlp","kind":"claude","tenant":"$TENANT","config":{
  "semconv_opt_in":"gen_ai_latest_experimental",
  "enable_grpc":"false",
  "enable_http":"true",
  "http_addr":"127.0.0.1:$OTLP_PORT"
}}]}
JSON

OLIVARES_SOURCES_CONFIG="$WORK/sources.json" "$BIN" serve --insecure \
  --listen "127.0.0.1:$PORT" --grpc-listen "127.0.0.1:$GRPC_PORT" \
  --data-dir "$WORK/data" >"$WORK/boot2.log" 2>&1 &
PID=$!
wait_health || { cat "$WORK/boot2.log" >&2; fail "engine never came back after restart"; }
grep -q "wired source" "$WORK/boot2.log" || { cat "$WORK/boot2.log" >&2; fail "the gen_ai source was not wired"; }

# ---------------------------------------------------------------------------
# Step 3 — POST one gen_ai.* span as OTLP/HTTP JSON (what any OTel SDK exports).
# ---------------------------------------------------------------------------
note "POST the gen_ai span to the OTLP/HTTP receiver ($OTLP/v1/traces)"
OK=""
# 60s: the receiver lives in the out-of-process source plugin, which the engine
# fork/execs AFTER /healthz answers — on a loaded runner that gap is not 10s.
for _ in $(seq 1 120); do
  if curl -sf -X POST "$OTLP/v1/traces" \
      -H 'Content-Type: application/json' \
      --data-binary @"$HERE/span.json" >/dev/null 2>&1; then
    OK=1; break
  fi
  sleep 0.25
done
[ -n "$OK" ] || { cat "$WORK/boot2.log" >&2; fail "OTLP receiver never accepted the span (is $OTLP up?)"; }

# ---------------------------------------------------------------------------
# Step 4 — read the span back from FinOps spend. FinOps analysis is a Business
# feature: a Business binary answers 200 and must show the attributed cost; a
# Community binary answers 403 edition_required (or the handler's 501) and that edition
# refusal is the documented answer there. Any other status is a failure that
# names itself (never read as "no samples").
# ---------------------------------------------------------------------------
SUMMARY_BODY="$WORK/summary.json"
# summary_status prints the HTTP status of /v1/m/finops/spend/summary (000 if
# unreachable) and leaves the body in $SUMMARY_BODY.
summary_status() {
  : >"$SUMMARY_BODY"   # a failed request must not leave an earlier iteration's body behind
  printf 'Authorization: Bearer %s\n' "$TOKEN" | curl -s --max-time 2 -o "$SUMMARY_BODY" -w '%{http_code}' \
    "$BASE/v1/m/finops/spend/summary" -H @- -H "X-Olivares-Tenant: $TENANT" || true
}

# summary_fields prints "<samples> <input_tokens> <output_tokens> <provider>"
# from the 200 body (provider is "openai" when present, else NONE).
summary_fields() {
  python3 -c '
import sys,json
try:
    d=json.load(open(sys.argv[1]))
except Exception:
    print("0 0 0 NONE"); sys.exit()
prov="NONE"
for b in d.get("by_provider",[]):
    if b.get("key")=="openai": prov="openai"
print(d.get("samples",0), d.get("input_tokens",0), d.get("output_tokens",0), prov)' "$SUMMARY_BODY" 2>/dev/null || echo "0 0 0 NONE"
}

note "read the GenAI usage back from /v1/m/finops/spend/summary"
STATUS=000; SAMPLES=0; IN=0; OUT=0; PROV=NONE
# 60s for the same reason as the receiver wait: ingest crosses the source plugin and
# the cost pipeline, and a busy host stretches that far past the old 10s budget.
# A 403/501 is final (its body must prove the edition refusal); other statuses may be the module
# still starting after the restart, so they are retried and named if they persist.
for _ in $(seq 1 120); do
  STATUS="$(summary_status)"
  { [ "$STATUS" = "501" ] || [ "$STATUS" = "403" ]; } && break
  if [ "$STATUS" = "200" ]; then
    read -r SAMPLES IN OUT PROV <<<"$(summary_fields)"
    [ "${SAMPLES:-0}" != "0" ] && break
  fi
  sleep 0.25
done

case "$STATUS" in
  200)
    assert_eq "finops samples"        "$SAMPLES" "1"
    assert_eq "finops input_tokens"   "$IN"      "1200"
    assert_eq "finops output_tokens"  "$OUT"     "350"
    assert_eq "finops provider"       "$PROV"    "openai"
    RESULT="PASS — a vendor-neutral OpenTelemetry GenAI span became attributed cost on the real binary:
  1 sample · 1200 in / 350 out tokens · provider=openai (genuinely parsed, not seeded)."
    ;;
  403)
    assert_finops_edition_refusal "$SUMMARY_BODY"
    RESULT="PASS — the OTLP receiver accepted the gen_ai span; FinOps analysis returned
  HTTP 403 edition_required for Business. Run with a licensed Business binary to assert cost."
    ;;
  501)
    grep -q "FinOps is a Business feature" "$SUMMARY_BODY" \
      || fail "GET /v1/m/finops/spend/summary answered 501 without the edition refusal: $(cat "$SUMMARY_BODY")"
    echo "    ok: finops spend summary = 501 (Community: FinOps analysis is a Business feature)"
    RESULT="PASS — the OTLP receiver accepted the gen_ai span; spend analysis answered the Community
  edition refusal (501, FinOps is a Business feature). Run this smoke with OLIVARES_BIN set to a
  Business binary to assert the attributed cost."
    ;;
  *)
    fail "GET /v1/m/finops/spend/summary answered HTTP $STATUS (want 200 on a Business binary or a verified 403/501 edition refusal below Business): $(cat "$SUMMARY_BODY" 2>/dev/null)"
    ;;
esac

kill "$PID" 2>/dev/null || true; wait "$PID" 2>/dev/null || true; PID=""

echo
echo "$RESULT"
