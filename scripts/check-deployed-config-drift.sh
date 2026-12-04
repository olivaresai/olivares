#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-deployed-config-drift.sh — is what the repository DECLARES what the DEPLOYED worker has?
#
# ⛔ WHY IT EXISTS, measured on 2026-08-17, not assumed. `wrangler.jsonc` declares for the sandbox
# environment `ENTERPRISE_VERSION = 26.8.0`. The **deployed** worker answers `0.0.0`. Nobody compared the
# two, so the drift had been alive for an unknown length of time.
#
# WHAT THAT COST, and it is concrete: that same day I published the first artifact in history to the
# sandbox bucket under `enterprise/26.8.0/`, reading the version **from the repository**. For the live
# worker those bytes are **invisible**, because it serves `0.0.0` — the exact value that
# `commercial/license-worker/src/release-version.ts` exists to reject. The delivery chain did not
# fail: it delivered nothing, silently.
#
# IT IS THE SAME FAMILY THAT ALREADY BIT US with secrets set from the Cloudflare dashboard, which
# create a VERSION that nobody deploys and that `wrangler secret list` reports as set. The rule that comes
# out of the two: **a configuration in the repository is not a deployed configuration, and only the
# second one answers requests.**
#
# ⛔ ITS CALLER IS A PERSON OR CI, NOT THE FAST LANE: it queries the Cloudflare API, so it
# needs network and a credential. Without `CLOUDFLARE_API_TOKEN` it exits **2**, never 0: not being able to look is not being
# clean.
#
# THREE ANSWERS: 0 no drift · 1 drift found, with the table · 2 could not look.
set -uo pipefail

# ⛔ THE GIT ENVIRONMENT IS SANITIZED BEFORE ANYTHING ELSE. `lint:git-env` caught it on 2026-08-18 on this
# very script, freshly written: it pairs `mktemp -d` with git commands and did NOT load this library, so
# an inherited `GIT_DIR` —git exports it to its hooks, but ONLY from a LINKED worktree, which is
# how parallel work is done here— would make its git calls point at the wrong repository.
# The ratchet examines 40 members of the class; this one came in red the day it was born.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: cannot load $_olivares_git_env" >&2
	exit 2
}
unset _olivares_git_env

ENV_NAME="${1:-sandbox}"
case "$ENV_NAME" in
sandbox) SCRIPT=olivares-license-worker-sandbox; ENVKEY=sandbox ;;
production) SCRIPT=olivares-license-worker-production; ENVKEY=production ;;
*)
	echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: unknown environment '$ENV_NAME' (sandbox|production)." >&2
	exit 2
	;;
esac

ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || echo .)}"
CFG="$ROOT/commercial/license-worker/wrangler.jsonc"
[ -f "$CFG" ] || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: cannot find $CFG." >&2; exit 2; }
[ -n "${CLOUDFLARE_API_TOKEN:-}" ] || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: CLOUDFLARE_API_TOKEN is not set." >&2; exit 2; }
command -v curl >/dev/null 2>&1 || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: cannot find curl." >&2; exit 2; }
command -v python3 >/dev/null 2>&1 || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: cannot find python3." >&2; exit 2; }

API=https://api.cloudflare.com/client/v4
ACCOUNT_ID="${CLOUDFLARE_ACCOUNT_ID:-}"
if [ -z "$ACCOUNT_ID" ]; then
	ACCOUNT_ID="$(printf 'Authorization: Bearer %s\n' "$CLOUDFLARE_API_TOKEN" | curl -sS --max-time 30 -H @- "$API/accounts" 2>/dev/null | python3 -c '
import json,sys
try: d=json.load(sys.stdin)
except Exception: sys.exit(0)
r=d.get("result") if d.get("success") else None
if isinstance(r,list) and len(r)==1: print(r[0].get("id",""))
' 2>/dev/null)"
fi
[ -n "$ACCOUNT_ID" ] || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: could not resolve exactly one account." >&2; exit 2; }

# ⛔ THE ANSWER TRAVELS BY FILE, NOT BY STDIN, and it is not a style choice. The first version did
# `printf … | python3 - "$CFG" <<'PY'`: the heredoc OCCUPIES stdin with the program itself, so
# `json.load(sys.stdin)` did not read the API response but the rest of the script, and the gate answered
# «unreadable response» on a perfectly readable response. The script and its data fighting over
# the same channel is a false «could not look», which is the most expensive verdict to fabricate: it looks
# like prudence and is a defect.
TMPD="$(mktemp -d "${TMPDIR:-/tmp}/drift.XXXXXX" 2>/dev/null)" || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: no temporary directory." >&2; exit 2; }
trap 'rm -rf "$TMPD"' EXIT
printf 'Authorization: Bearer %s\n' "$CLOUDFLARE_API_TOKEN" | curl -sS --max-time 45 -H @- \
	"$API/accounts/$ACCOUNT_ID/workers/scripts/$SCRIPT/settings" >"$TMPD/settings.json" 2>/dev/null

output="$(python3 - "$CFG" "$ENVKEY" "$TMPD/settings.json" <<'PY' 2>/dev/null
import json,sys,re

cfg_path, envkey, settings_path = sys.argv[1], sys.argv[2], sys.argv[3]

# The file is JSONC: line comments are stripped before parsing, respecting strings.
raw = open(cfg_path, encoding="utf-8", errors="replace").read()
out, i, n, in_str, esc = [], 0, len(raw), False, False
while i < n:
    c = raw[i]
    if in_str:
        out.append(c)
        if esc: esc = False
        elif c == "\\": esc = True
        elif c == '"': in_str = False
        i += 1; continue
    if c == '"': in_str = True; out.append(c); i += 1; continue
    if c == "/" and i+1 < n and raw[i+1] == "/":
        while i < n and raw[i] != "\n": i += 1
        continue
    if c == "/" and i+1 < n and raw[i+1] == "*":
        i += 2
        while i+1 < n and not (raw[i] == "*" and raw[i+1] == "/"): i += 1
        i += 2; continue
    out.append(c); i += 1
try:
    cfg = json.loads("".join(out))
except Exception as e:
    print("CANNOT|could not parse wrangler.jsonc: %s" % str(e)[:70]); sys.exit(0)

declared = ((cfg.get("env") or {}).get(envkey) or {}).get("vars") or {}
if not declared:
    print("CANNOT|environment '%s' declares no vars in wrangler.jsonc: nothing to compare, so no verdict" % envkey); sys.exit(0)

try:
    d = json.load(open(settings_path, encoding="utf-8"))
except Exception:
    print("CANNOT|unreadable settings API response"); sys.exit(0)
if not d.get("success"):
    print("CANNOT|API rejected the request: %s" % ([e.get("message") for e in d.get("errors",[])][:1])); sys.exit(0)

b = (d.get("result") or {}).get("bindings") or []
live = {x.get("name"): x.get("text") for x in b if x.get("type") == "plain_text"}

# POSITIVE CONTROL. Zero variables read would come out as "no drift" by vacuity, which is the costly
# false green: it would mean we did not read the configuration, not that it matches.
if len(live) < 5:
    print("CANNOT|only %d readable worker variable(s): the configuration could not be read completely" % len(live)); sys.exit(0)

drift = []
for k, v in sorted(declared.items()):
    if not isinstance(v, str):   # only strings are compared: a non-text binding does not live in plain_text
        continue
    if k not in live:
        drift.append((k, v, "<MISSING from deployment>"))
    elif live[k] != v:
        drift.append((k, v, live[k]))

print("DATA|%d|%d|%s" % (len(declared), len(live), json.dumps(drift)))
PY
)"

[ -n "$output" ] || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: comparator produced no verdict." >&2; exit 2; }

case "$output" in
CANNOT\|*)
	echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: ${output#CANNOT|}" >&2
	exit 2
	;;
esac

n_dec="$(printf '%s' "$output" | cut -d'|' -f2)"
n_live="$(printf '%s' "$output" | cut -d'|' -f3)"
drift_json="$(printf '%s' "$output" | cut -d'|' -f4-)"

n_der="$(printf '%s' "$drift_json" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))' 2>/dev/null || echo "")"
[ -n "$n_der" ] || { echo "check-deployed-config-drift: ⛔ COULD NOT CHECK: could not count drift." >&2; exit 2; }

echo "check-deployed-config-drift: $ENV_NAME · declared in wrangler.jsonc=$n_dec · readable in deployment=$n_live · DRIFT=$n_der"

if [ "$n_der" -eq 0 ]; then
	echo "check-deployed-config-drift: OK — deployed configuration matches the declaration."
	exit 0
fi

printf '%s' "$drift_json" | python3 -c '
import json,sys
for k,dec,live_val in json.load(sys.stdin):
    print("  ⛔ %-26s repository=%-14r deployed=%r" % (k, dec, live_val))
' 2>/dev/null
echo "check-deployed-config-drift: ⛔ DRIFT — the configuration serving requests differs from the repository." >&2
echo "  Only the deployed configuration serves traffic. Publishing decisions use the repository's" >&2
echo "  configuration, so a correct artifact can become unavailable when the two differ," >&2
echo "  without any deployment step reporting a failure." >&2
echo "  fix: deploy the environment, or correct wrangler.jsonc if the live value is right." >&2
exit 1
