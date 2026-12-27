#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Functions of journey-lab.sh that run without root, so a test can run them with curl and olivares stubbed.
# Sourced, never run. The caller sets HERE (this directory), W (scratch, mode 700), O (output) and D (the data directory).

redact() { sed -E 's/(token=)[^&[:space:]"]+/\1<redacted>/g'; }

# fetch_url URL [curl options]: the URL carries the download token, so it goes to curl in a mode-600 config
# file (curl -K), never as an argument, which any local user could read from the process list.
fetch_url() {
  local url=$1 cfg rc; shift
  cfg=$(umask 077; mktemp "$W/url.XXXXXX") || return 1
  url=${url//\\/\\\\}; url=${url//\"/\\\"}
  printf 'url = "%s"\n' "$url" > "$cfg"
  curl -K "$cfg" "$@"; rc=$?
  rm -f "$cfg"; return $rc
}

# The installed credential file: the key the email attaches, where `license install` puts it.
lic_file() { if [ -f "$D/license.key" ]; then echo "$D/license.key"; elif [ -f "$D/license" ]; then echo "$D/license"; fi; }

# verify N: `license verify -o json` into $O/N-verify.json, and "issued_at lease_until epoch phase" into $W/N.cred.
# The credential goes in with --file, never as an argument (the CLI's own help says so).
verify() { olivares license verify --data-dir "$D" --file "$(lic_file)" -o json > "$O/$1-verify.json" 2> "$O/$1-verify.err"; local rc=$?
  python3 -I "$HERE/credential.py" "$O/$1-verify.json" > "$W/$1.cred" 2>/dev/null || echo "- - - -" > "$W/$1.cred"; return $rc; }

# Step 7c: stored data stays readable (GET/HEAD) while the license is lapsed, for both editions (the product owner's decision of
# 2026-11-15). read_verdict CODE_FILE BODY_FILE NAME prints PASS only for a 200 whose body holds what step 5 stored;
# a refusal is a FAIL for either edition. read_module PATH prints the module the read goes to (/v1/m/<module>/...).
read_verdict() { if [ "$(cat "$1")" = 200 ] && grep -q "$3" "$2"; then echo PASS; else echo FAIL; fi; }
read_module() { local p=${1#/v1/m/}; echo "${p%%/*}"; }

# Step 5: knowledge and finops are optional modules (off on a fresh node); module_selection_with MODULES_JSON MODULE
# prints the PUT /v1/console/modules body that adds MODULE to the node's selection, or nothing when MODULE already runs.
module_selection_with() { python3 -I -c '
import json, sys
mods = json.load(open(sys.argv[1], encoding="utf-8")).get("modules") or []
want = sys.argv[2]
if any(m.get("name") == want and m.get("running") for m in mods):
    sys.exit(0)
sel = sorted({m["name"] for m in mods if m.get("selected") and m.get("name")} | {want})
print(json.dumps({"selected": sel}, separators=(",", ":")))
' "$1" "$2"; }

# apply WHAT: tells the engine ($PID) to read the key again after WHAT, the way the email says ($APPLY: kill -HUP and a word
# that stands for the process ID).
apply() { case "$APPLY" in
  "kill -HUP "*) kill -HUP "$PID"; sleep 4; say "BUYER $APPLY after $1" ;;
  *) say "the email says no way to apply: nothing applied after $1" ;;
esac; }

# run_buyer NAME LINE: one line the email or the portal prints, run as printed. The raw output stays in $W (removed at exit);
# the copy saved under $O and the printed one are redacted.
run_buyer() { local n=$1 line=$2; ( cd "$PWD" && eval "$line" ) > "$W/$n.raw" 2>&1; local rc=$?
  redact < "$W/$n.raw" > "$O/$n.txt"; rm -f "$W/$n.raw"; sed 's/^/  | /' "$O/$n.txt" | head -30; return $rc; }
