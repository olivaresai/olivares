#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# E2E verification of the work kernel's ORCHESTRATION against a REAL engine.
#
# It is not a unit test: it starts against a live `olivares serve` and walks the complete
# cycle of a work objective -- create, mark ready, take the lease, HANDOFF by
# takeover, deliver -- through the same three-phase command plane (validate/plan/apply)
# that the console uses and that the CLIs are going to use.
#
# Three answers, never two:  0 clean · 1 finding · 2 could not look.
set -u -o pipefail

# ⛔ NOT WITH `${VAR:?}`, AND IT IS NOT STYLE: `:?` EXITS 1, WHICH HERE MEANS FINDING.
# A harness that was given no configuration has not looked at anything, so it accused the
# product of a defect for the sole reason that it was missing a variable -- the
# exact confusion that the three answers exist to prevent, on the FIRST line of the
# file. Missing configuration is COULD NOT LOOK, and ALL the missing ones are named
# at once instead of one per run.
missing_inputs=
for v in OLIVARES_E2E_BASE OLIVARES_E2E_TOKEN OLIVARES_E2E_TENANT OLIVARES_E2E_WORKSPACE OLIVARES_E2E_USER; do
  eval "val=\${$v-}"
  [ -z "$val" ] && missing_inputs="$missing_inputs $v"
done
if [ -n "$missing_inputs" ]; then
  printf '⚠ COULD NOT LOOK: nothing was exercised without configuration.\n' >&2
  printf '  missing:%s\n' "$missing_inputs" >&2
  printf '  this harness talks to a LIVE engine; so does `--selftest`, whose cases A and C\n' >&2
  printf '  send real requests. Start one and export all five variables.\n' >&2
  exit 2
fi
B=$OLIVARES_E2E_BASE
TOK=$OLIVARES_E2E_TOKEN
TEN=$OLIVARES_E2E_TENANT
WS=$OLIVARES_E2E_WORKSPACE
USERID=$OLIVARES_E2E_USER
# A NEW directory per run: the evidence of one run cannot contaminate the
# next, and a file planted by somebody else cannot pass itself off as our result.
OUT=${OLIVARES_E2E_OUT:-}
if [ -z "$OUT" ]; then
  OUT=$(mktemp -d "${TMPDIR:-/tmp}/olivares-e2e-work-kernel.XXXXXX") || exit 2  # mktemp-keep: OUT the run's evidence, kept and printed at the end for the operator
else
  mkdir -p "$OUT" || exit 2
  rm -f "$OUT"/*.result.json "$OUT"/*.validate.json "$OUT"/*.plan.json 2>/dev/null || true
fi

failures=0; blinds=0
stage() { printf '\n\033[1m### %s\033[0m\n' "$*"; }
ok()    { printf '  ok    %s\n' "$*"; }
bad()   { printf '  ⛔ FAIL  %s\n' "$*"; failures=$((failures+1)); }
blind() { printf '  ⚠ COULD NOT LOOK %s\n' "$*"; blinds=$((blinds+1)); }

api() { # api <method> <path> <body-file|-> [extra headers...]
  api_as "$TOK" "$@"
}
# api_as talks with ANOTHER credential. It exists because the REAL handoff cannot be measured with a
# single one: each session has to act with its own, which is exactly the guarantee being checked.
api_as() { # api_as <token> <method> <path> <body-file|-> [headers...]
  local tok=$1 m=$2 p=$3 body=$4; shift 4
  local args=(-s -X "$m" "$B$p"
    -H "X-Olivares-Tenant: $TEN"
    -H 'Content-Type: application/json' "$@")
  [ "$body" != "-" ] && args+=(-d @"$body")
  printf 'Authorization: Bearer %s\n' "$tok" | curl -H @- "${args[@]}"
}
jq_() { python3 -c "import json,sys
try: d=json.load(sys.stdin)
except Exception as e: print('__PARSE_ERROR__'); sys.exit(0)
cur=d
for k in sys.argv[1].split('.'):
    if k=='': continue
    if isinstance(cur,list):
        try: cur=cur[int(k)]
        except Exception: print('__MISSING__'); sys.exit(0)
    elif isinstance(cur,dict) and k in cur: cur=cur[k]
    else: print('__MISSING__'); sys.exit(0)
print(cur if not isinstance(cur,(dict,list)) else json.dumps(cur))" "$1"; }

# is_unreadable tells «the engine said something I do not understand» from «the engine said no».
# The two sentinels of `jq_` mean the same thing for a verdict: there is no observation.
is_unreadable() { case "$1" in __PARSE_ERROR__|__MISSING__) return 0 ;; *) return 1 ;; esac; }

# --- a three-phase command, with its plan hash bound -----------------------------------
# The value of this function is the BINDING: the hash that `plan` returns is the one that travels in
# `apply`. If the plan changes between the two phases, the engine rejects -- and that is what
# turns "I looked" into "I looked at THIS".
run_plan() { # run_plan <path> <file> <label> [headers...]   (RUN_PLAN_TOK: credential)
  local path=$1 body=$2 label=$3; shift 3
  local tok=${RUN_PLAN_TOK:-$TOK}
  local idem; idem=$(python3 -c 'import uuid;print(uuid.uuid4())')
  local v p a
  v=$(api_as "$tok" POST "$path?mode=validate" "$body" -H "Idempotency-Key: $idem" "$@")
  local vv; vv=$(printf '%s' "$v" | jq_ verdict)
  if [ "$vv" != "LIMPIO" ]; then
    printf '%s\n' "$v" > "$OUT/$label.validate.json"
    local cc; cc=$(printf '%s' "$v" | jq_ code)
    # ⛔ AN UNREADABLE RESPONSE IS «COULD NOT LOOK», AND THIS SCRIPT CALLED IT A FINDING.
    #
    # A downed engine, an HTML 502 from a proxy or a dropped connection leave `curl` with
    # EMPTY stdout, `jq_` returns `__PARSE_ERROR__` —which is not `NO_HE_PODIDO_MIRAR`— and the
    # flow fell into `bad`: the harness exited 1 saying it had found something. **It is the
    # one confusion that a three-answer gate exists to prevent**, and it was held by the
    # script that preaches it in its header. A code review on my diff caught it.
    if is_unreadable "$vv" || is_unreadable "$cc"; then
      blind "$label: UNREADABLE engine response (empty or non-JSON) — unverified, not a finding"
      return 2
    fi
    if [ "$vv" = "NO_HE_PODIDO_MIRAR" ]; then blind "$label validate: $cc"; return 2; fi
    # ⛔ A code that the caller declares EXPECTED is not labeled FAIL either here or in the
    # count. The first version printed «⛔ FAIL» and then subtracted one from the counter:
    # the headline came out right and the body of the report said the opposite, which is the form of
    # error that costs the most when someone skims.
    case " ${RUN_PLAN_TOLERATES:-} " in
      *" $cc "*) printf '  ·     %s: %s (expected with this credential, not a finding)\n' "$label" "$cc"; return 3 ;;
    esac
    bad "$label validate = $vv ($cc)"; return 1
  fi
  p=$(api_as "$tok" POST "$path?mode=plan" "$body" -H "Idempotency-Key: $idem" "$@")
  printf '%s\n' "$p" > "$OUT/$label.plan.json"
  local ph; ph=$(printf '%s' "$p" | jq_ plan_hash)
  if [ -z "$ph" ] || is_unreadable "$ph"; then
    blind "$label plan: no readable plan_hash"; return 2
  fi
  a=$(api_as "$tok" POST "$path?mode=apply" "$body" -H "Idempotency-Key: $idem" -H "If-Plan-Hash: $ph" "$@")
  printf '%s\n' "$a" > "$OUT/$label.apply.json"
  local av; av=$(printf '%s' "$a" | jq_ verdict)
  if [ "$av" != "LIMPIO" ]; then
    if is_unreadable "$av"; then
      blind "$label apply: UNREADABLE engine response — could not look"; return 2
    fi
    if [ "$av" = "NO_HE_PODIDO_MIRAR" ]; then blind "$label apply: $(printf '%s' "$a" | jq_ code)"; return 2; fi
    bad "$label apply = $av ($(printf '%s' "$a" | jq_ code))"; return 1
  fi
  ok "$label  plan_hash=${ph:0:12}…  $(printf '%s' "$a" | jq_ code)"
  printf '%s' "$a" > "$OUT/$label.result.json"
  return 0
}

# ── --selftest ────────────────────────────────────────────────────────────────────────
# A harness without a positive control is not a harness: if it cannot be turned RED, a green from it
# says nothing. This checks that it knows how to give ITS THREE ANSWERS, against the same engine.
if [ "${1:-}" = "--selftest" ]; then
  st_failures=0
  st() { # st <expected> <label> <observed-rc>
    if [ "$1" = "$3" ]; then printf '  ok    %s -> rc=%s\n' "$2" "$3"
    else printf '  ⛔ %s -> rc=%s, expected %s\n' "$2" "$3" "$1"; st_failures=$((st_failures+1)); fi
  }
  OUT="$OUT/selftest"; mkdir -p "$OUT" || exit 2

  # A · FINDING: a workspace that does not exist. The engine rejects it and the harness must say 1.
  printf '{"work_kind":"implementation","workspace_id":"00000000-0000-7000-8000-000000000000",\n "title":"selftest","brief_md":"selftest","context_refs":[],"priority":"p1",\n "owner_kind":"user","owner_ref":"%s","provenance_kind":"human","provenance_ref":"selftest"}\n' \
    "$USERID" > "$OUT/a.json"
  run_plan /v1/m/sessions/work-items "$OUT/a.json" st_a >/dev/null 2>&1
  st 1 "A · nonexistent workspace = FINDING" "$?"

  # B · COULD NOT LOOK: a port where nobody is listening.
  # ⛔ THIS CASE ACCEPTED «1 or 2» AND THAT IS WHY IT WAS WORTHLESS.
  # With that tolerance it passed over the very confusion that the harness exists not to
  # commit —a downed engine reported as FINDING— so `--selftest` claimed
  # «all three answers are possible» without ANY case proving the third. A review
  # on my diff caught it, and it was right: A proves 1, C proves the
  # tolerance, and nobody proved 2. Here EXACTLY 2 is required.
  ( B="http://127.0.0.1:1"; run_plan /v1/m/sessions/work-items "$OUT/a.json" st_b >/dev/null 2>&1 )
  rc=$?
  if [ "$rc" = 2 ]; then printf '  ok    B · unreachable engine -> rc=2 (COULD NOT LOOK)\n'
  else printf '  ⛔ B · unreachable engine -> rc=%s, expected 2: an unavailable engine is not a finding\n' "$rc"; st_failures=$((st_failures+1)); fi

  # C · TOLERANCE: the SAME command as in A, but declaring as expected the code that A
  # actually returned. It is read from the file, not typed: a hand-typed code is the
  # way for this control to pass by chance -- and in fact the first version of C
  # tolerated `owner_ineligible` on a route that returns ANOTHER code, so the control
  # failed by construction. The selftest itself caught it, which is what it exists for.
  code_a=$(jq_ code < "$OUT/st_a.validate.json" 2>/dev/null)
  before=$failures
  RUN_PLAN_TOLERATES="$code_a" run_plan /v1/m/sessions/work-items "$OUT/a.json" st_c >/dev/null 2>&1
  rc=$?
  if [ "$failures" = "$before" ] && [ "$rc" = 3 ]; then
    printf '  ok    C · tolerated code %s exits rc=3 without increasing failures\n' "$code_a"
  else
    printf '  ⛔ C · tolerating %s: rc=%s, failures %s -> %s (expected rc=3 without an increase)\n' \
      "$code_a" "$rc" "$before" "$failures"; st_failures=$((st_failures+1))
  fi

  printf '\ne2e-work-kernel selftest: %s\n' "$([ "$st_failures" = 0 ] && echo 'all three responses are possible' || echo "$st_failures FAILURE(S)")"
  exit $([ "$st_failures" = 0 ] && echo 0 || echo 1)
fi

# ── MODE ────────────────────────────────────────────────────────────────────────────
# With TWO managed-session credentials the handoff is REALLY measured. Without them everything
# else is measured and the handoff steps say COULD NOT LOOK — never an empty green.
#
# How they are obtained: launch two runs (`POST /v1/m/sessions/runs`) and read the triple that the engine
# puts in the environment of each child (`OLIVARES_WORK_SESSION_ID` and `OLIVARES_WORK_TOKEN`).
SID_A=${OLIVARES_E2E_SID_A:-}; TOKEN_A=${OLIVARES_E2E_TOKEN_A:-}
SID_B=${OLIVARES_E2E_SID_B:-}; TOKEN_B=${OLIVARES_E2E_TOKEN_B:-}
SESSION_MODE=0
if [ -n "$SID_A" ] && [ -n "$TOKEN_A" ] && [ -n "$SID_B" ] && [ -n "$TOKEN_B" ]; then
  SESSION_MODE=1
  printf '\033[1mmode:\033[0m two managed sessions — handoff is MEASURED\n'
else
  printf '\033[1mmode:\033[0m no session credentials — handoff remains UNMEASURED\n'
  printf '        (set OLIVARES_E2E_SID_A/TOKEN_A and _B to measure it)\n'
fi

stage "1 · CREATE the work objective"
# ⛔ THE OWNER DECIDES WHETHER THE HANDOFF CAN BE MEASURED, and it is not a detail of form.
# A lease is held BY THE SESSION THAT OWNS THE ITEM: with `owner_kind:"user"` no session
# can take it (`owner_ineligible`, and the engine is right). So when there are session credentials
# the item is born in A's name; without them it is born in the operator's name and the handoff
# steps are declared UNMEASURED, which is the honest thing.
if [ "$SESSION_MODE" = 1 ]; then
  OWNER_KIND=session; OWNER_REF=$SID_A
else
  OWNER_KIND=user;    OWNER_REF=$USERID
fi
cat > "$OUT/create.json" <<EOF
{"work_kind":"implementation","workspace_id":"$WS",
 "title":"B1 e2e: work kernel orchestration","brief_md":"End-to-end walkthrough of the work kernel.",
 "context_refs":[],"priority":"p1","owner_kind":"$OWNER_KIND","owner_ref":"$OWNER_REF",
 "provenance_kind":"human","provenance_ref":"hub-kernel:B1-e2e",
 "acceptance":[{"criterion_key":"handoff","ordinal":0,"statement":"The fence advances and the holder changes","required":true}]}
EOF
# ⛔ THE ID COMES FROM THIS RUN, NOT FROM A FILE THAT MAY BELONG TO ANOTHER.
# `$OUT` is not cleaned and `run_plan` only writes `*.result.json` when it SUCCEEDS, so if
# the creation failed the script read the item of the PREVIOUS run and walked steps
# 2-5 against a work item that it had not created — possibly giving GREEN on it. And with `$OUT`
# under a fixed `/tmp`, on a shared box somebody else can plant that file.
# Reproduced by a review on my diff. Now the directory is new per run.
run_plan /v1/m/sessions/work-items "$OUT/create.json" create || true
ITEM=""
[ -r "$OUT/create.result.json" ] && ITEM=$(jq_ result_id < "$OUT/create.result.json")
if [ -z "$ITEM" ] || is_unreadable "$ITEM"; then
  blind "no item from THIS run: the remaining walkthrough has no subject"; exit 2
fi
ok "item = $ITEM"

stage "2 · TRANSITION draft -> ready"
printf '{"command":"item.ready"}\n' > "$OUT/ready.json"
V=$(api GET "/v1/m/sessions/work-items/$ITEM" - | jq_ item.version)
# The ETag of this plane is "v<version>", not "<version>": with the bare format the engine
# answers invalid_command, and the first walkthrough of this battery ate it whole.
# The check itself says so: evidence_ref = "\"v1\"".
run_plan "/v1/m/sessions/work-items/$ITEM/transitions" "$OUT/ready.json" ready -H "If-Match: \"v$V\"" || true
STATUS=$(api GET "/v1/m/sessions/work-items/$ITEM" - | jq_ item.status)
[ "$STATUS" = "ready" ] && ok "state = ready" || bad "state = $STATUS, expected ready"

stage "3 · LEASE: session A acquires its OWN lease with its OWN credential"
# `holder_sid` is EXECUTION authority, not routing metadata: `leasePrincipalMatches`
# requires that the AUTHENTICATED SessionID be exactly the holder, so that no credential
# can take the work of somebody else's session. That is why this step goes with A's token, not
# the operator's — and why without session credentials it cannot be measured.
if [ "$SESSION_MODE" != 1 ]; then
  blind "lease: TWO managed sessions are required; the engine refuses an operator token (owner_ineligible, as guaranteed)"
  blind "handoff: unmeasured (no lease to transfer)"
  NO_LEASE=1
else
  V=$(api GET "/v1/m/sessions/work-items/$ITEM" - | jq_ item.version)
  cat > "$OUT/acquire.json" <<EOF
{"holder_sid":"$SID_A","ttl_seconds":600}
EOF
  RUN_PLAN_TOK="$TOKEN_A" run_plan "/v1/m/sessions/work-items/$ITEM/lease/acquire" "$OUT/acquire.json" acquire \
    -H "If-Match: \"v$V\"" || true
  L=$(api GET "/v1/m/sessions/work-items/$ITEM/lease" -)
  printf '%s\n' "$L" > "$OUT/lease-A.json"
  H1=$(printf '%s' "$L" | jq_ holder_sid); F1=$(printf '%s' "$L" | jq_ fence)
  E1=$(printf '%s' "$L" | jq_ state)
  if [ "$H1" = "$SID_A" ]; then ok "holder A = ${H1:0:20}… (fence $F1, $E1)"
  else bad "holder = $H1, expected $SID_A"; NO_LEASE=1; fi
fi

stage "4 · HANDOFF: transfer OWNERSHIP to B, then B acquires the lease"
# ⛔ THE HANDOFF IS OF OWNERSHIP FIRST, NOT OF THE LEASE, and this version of the script exists because
# the previous one had it the wrong way round. A direct `lease.takeover` from A to B is REJECTED
# `owner_ineligible`: a session cannot hold the lease of an item that is not its own.
# Moving the owner REVOKES the old holder's lease and ADVANCES the fence in the same act, and
# only then can the new owner acquire. `takeover` has another place: it requires
# `principal.Admin` and the current fence — an operator withdrawing a lease from whoever is STILL
# the owner. The rule also lives in modules/sessions/work_lease.go.
if [ "${NO_LEASE:-0}" = 1 ]; then
  blind "handoff: unmeasured"
else
  V=$(api GET "/v1/m/sessions/work-items/$ITEM" - | jq_ item.version)
  printf '{"owner_kind":"session","owner_ref":"%s"}\n' "$SID_B" > "$OUT/assign.json"
  run_plan "/v1/m/sessions/work-items/$ITEM/assignments" "$OUT/assign.json" assign -H "If-Match: \"v$V\"" || true
  LR=$(api GET "/v1/m/sessions/work-items/$ITEM/lease" -)
  printf '%s\n' "$LR" > "$OUT/lease-revoked.json"
  ER=$(printf '%s' "$LR" | jq_ state); FR=$(printf '%s' "$LR" | jq_ fence)
  # THE GUARANTEE: moving the owner has to CUT OFF the old holder, not just relabel.
  if [ "$ER" = "revoked" ]; then ok "transferring ownership REVOKES the lease held by A (fence $F1 -> $FR)"
  else bad "after transferring ownership, the lease state is '$ER', expected 'revoked': the old holder is NOT fenced out"; fi

  V=$(api GET "/v1/m/sessions/work-items/$ITEM" - | jq_ item.version)
  printf '{"holder_sid":"%s","ttl_seconds":600}\n' "$SID_B" > "$OUT/acquire-b.json"
  RUN_PLAN_TOK="$TOKEN_B" run_plan "/v1/m/sessions/work-items/$ITEM/lease/acquire" "$OUT/acquire-b.json" acquire-b \
    -H "If-Match: \"v$V\"" || true
  L2=$(api GET "/v1/m/sessions/work-items/$ITEM/lease" -)
  printf '%s\n' "$L2" > "$OUT/lease-B.json"
  H2=$(printf '%s' "$L2" | jq_ holder_sid); F2=$(printf '%s' "$L2" | jq_ fence)
  if [ "$H2" = "$SID_B" ]; then ok "holder B = ${H2:0:20}… (fence $F2)"
  else bad "holder = $H2, expected $SID_B"; fi
  # THE MONOTONIC FENCE IS THE WHOLE PROPERTY: without it, the old holder could keep
  # writing with its credential, which is what a lease with a fence exists to cut off.
  if is_unreadable "$F1" || is_unreadable "$F2"; then
    # Without this, an UNREADABLE body fell into the `else` and published «the old holder is not
    # cut off» — a SECURITY finding fabricated from a read failure.
    blind "cannot read the fence on both sides of the handoff (unreadable response)"
  elif [ "$F2" -gt "$F1" ] 2>/dev/null; then
    ok "the fence ADVANCES during handoff: $F1 -> $F2"
  else
    bad "the fence does NOT advance during handoff: $F1 -> $F2 (the old holder is not fenced out)"
  fi
fi

stage "5 · The event chain makes orchestration auditable"
EV=$(api GET "/v1/m/sessions/work-items/$ITEM/events" -)
printf '%s\n' "$EV" > "$OUT/events.json"
# ⛔ THIS STEP PASSED BY FINDING NOTHING. With the empty list, `sorted([]) == []`, the
# `if` was false and the script printed «monotonic sequence»: it certified GREEN exactly the
# failure it exists to catch. A review on my diff caught it, and it is the same class that
# my own CSP test avoids — the NO-firing direction. Now it requires a FLOOR and the
# types that the walkthrough had to produce.
MIN_EV=2; [ "${NO_LEASE:-0}" = 1 ] || MIN_EV=5
python3 - "$OUT/events.json" "$MIN_EV" "${NO_LEASE:-0}" <<'PY'
import json,sys
try:
    d=json.load(open(sys.argv[1]))
except Exception as e:
    print(f"  unreadable response: {e}"); sys.exit(2)
minimum=int(sys.argv[2]); no_lease=sys.argv[3]=='1'
it=d.get('items')
if it is None:
    print("  the response contains no 'items'"); sys.exit(2)
print(f"  events: {len(it)} (expected minimum {minimum})")
for e in it:
    print(f"    seq={str(e.get('seq')):<3} {str(e.get('event_type')):<28} actor={e.get('actor_kind')}")
if len(it) < minimum:
    print(f"  the chain contains {len(it)} events, but the walkthrough produced at least {minimum}"); sys.exit(1)
seqs=[e.get('seq') for e in it]
if seqs != sorted(seqs) or len(set(seqs))!=len(seqs):
    print("  the sequence is not monotonic and gap-free"); sys.exit(1)
required={'work.item.created','work.item.transitioned'}
if not no_lease:
    required |= {'work.lease.acquired','work.owner.changed'}
missing_items=required - {e.get('event_type') for e in it}
if missing_items:
    print(f"  the chain does not record {sorted(missing_items)}: the walkthrough produced them"); sys.exit(1)
PY
rc_ev=$?
case $rc_ev in
  0) ok "event chain: monotonic, meeting the minimum and containing the walkthrough event types" ;;
  2) blind "unreadable event chain" ;;
  *) bad "event chain" ;;
esac

printf '\n\033[1m=== VERDICT ===\033[0m\n'
printf '  failures: %d   unverified: %d\n' "$failures" "$blinds"
printf '  evidence at: %s\n' "$OUT"
[ "$failures" -gt 0 ] && exit 1
[ "$blinds" -gt 0 ] && exit 2
exit 0
