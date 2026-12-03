#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Battery for check-branch-protection.sh. Hermetic: the API response is INJECTED by file,
# so it does not touch the network nor depend on anybody's live configuration.
#
# Two of its cases reproduce defects that this gate HAD, and that is why they are written as tests and
# not as comments: jq's `//` turning a correct `false` into «missing», and the extraction
# of contexts reading the wrong profile.

set -uo pipefail
cd "$(dirname "$0")/.."
GATE="scripts/check-branch-protection.sh"

passed=0; failed=0
TMP=$(mktemp -d "${TMPDIR:-/tmp}/bp-XXXXXX")
trap 'rm -rf "$TMP"' EXIT

live() { # live <file> <strict> <force> <deletions> <context...>
  local f="$1" st="$2" fp="$3" del="$4"; shift 4
  local ctx="" c
  for c in "$@"; do ctx="${ctx:+$ctx,}\"$c\""; done
  cat > "$f" <<JSON
{ "required_status_checks": { "strict": $st, "contexts": [$ctx] },
  "allow_force_pushes": { "enabled": $fp },
  "allow_deletions": { "enabled": $del },
  "enforce_admins": { "enabled": false } }
JSON
}

check_case() { # <name> <file> <expected rc> [text that MUST appear]
  local label="$1" f="$2" want="$3" needle="${4:-}" output rc
  output=$(OLIVARES_PROTECTION_JSON="$f" bash "$GATE" 2>&1); rc=$?
  if [ "$rc" -ne "$want" ]; then
    echo "  ✖ $label — rc=$rc, expected $want"; echo "$output" | head -3 | sed 's|^|      |'
    failed=$((failed+1)); return
  fi
  if [ -n "$needle" ] && ! grep -qF "$needle" <<<"$output"; then
    echo "  ✖ $label — correct rc but does NOT report «$needle»"; echo "$output" | head -3 | sed 's|^|      |'
    failed=$((failed+1)); return
  fi
  passed=$((passed+1))
}

# ── 1. The CORRECT configuration passes ──────────────────────────────────────────────────
# ⛔ AND IT IS THE CASE THAT MATTERS MOST: the three fields are truly `false`/`true`, and the first
#    version of the gate read them with `x // "missing"` — in jq, `//` returns the alternative when the
#    left side is null OR FALSE, so it accused a flawless protection of being broken.
live "$TMP/ok" true false false classify control-plane race-hot web
check_case "correct · passes (and false is NOT 'missing')" "$TMP/ok" 0 "OK"

# ── 2. Cada control apagado, uno a uno, y NOMBRADO ───────────────────────────────────────────
live "$TMP/fp" true true false classify control-plane race-hot web
check_case "force-push allowed · BROKEN and named" "$TMP/fp" 1 "allow_force_pushes"
live "$TMP/del" true false true classify control-plane race-hot web
check_case "deletions allowed · BROKEN and named" "$TMP/del" 1 "allow_deletions"
live "$TMP/st" false false false classify control-plane race-hot web
check_case "strict disabled · BROKEN and named" "$TMP/st" 1 "strict"

# ── 3. A missing context is NAMED (not a counter) ────────────────────────────────────────────
live "$TMP/ctx" true false false classify control-plane web
check_case "missing context · names it" "$TMP/ctx" 1 "race-hot"

# ── 4. TRULY missing (the key is not there) is still BROKEN ─────────────────────────────────
#    Different from case 1: here the field does NOT exist, and that cannot be read as 'false'.
cat > "$TMP/nokey" <<'JSON'
{ "required_status_checks": { "strict": true, "contexts": ["classify","control-plane","race-hot","web"] } }
JSON
check_case "MISSING field · BROKEN, not a false pass" "$TMP/nokey" 1 "missing"

# ── 5. The three answers: the unreadable is not the clean ────────────────────────────────────
echo 'this is not json' > "$TMP/garbage"
check_case "non-JSON response · COULD NOT LOOK" "$TMP/garbage" 2 "COULD NOT CHECK"
: > "$TMP/empty"
check_case "empty response · COULD NOT LOOK" "$TMP/empty" 2 "EMPTY"
check_case "nonexistent file · COULD NOT LOOK" "$TMP/does-not-exist" 2 "cannot read"

# ── 6. The source of the contexts: wrong profile and unreadable source ───────────────────────
# ⛔ The first version took the FIRST `CONTEXTS=` of the file, which is the PUBLIC profile's and is worth
#    a variable. This case pins that the `hub)` block is read and no other.
cat > "$TMP/apply-two-profiles.sh" <<'SH'
case "$PROFILE" in
  public)
    CONTEXTS="${CONTEXTS:-$DEFAULT_PUBLIC_CONTEXTS}"
    ;;
  hub)
    CONTEXTS="${CONTEXTS:-classify,control-plane,race-hot,web}"
    ;;
esac
SH
output=$(OLIVARES_PROTECTION_JSON="$TMP/ok" OLIVARES_PROTECTION_SOURCE="$TMP/apply-two-profiles.sh" \
  bash "$GATE" 2>&1); rc=$?
if [ "$rc" -eq 0 ] && grep -qF "classify,control-plane,race-hot,web" <<<"$output"; then
  passed=$((passed+1))
else
  echo "  ✖ two profiles · must read the repository-specific block — rc=$rc"; echo "$output" | head -3 | sed 's|^|      |'
  failed=$((failed+1))
fi

echo 'no contexts here' > "$TMP/apply-without.sh"
output=$(OLIVARES_PROTECTION_JSON="$TMP/ok" OLIVARES_PROTECTION_SOURCE="$TMP/apply-without.sh" \
  bash "$GATE" 2>&1); rc=$?
if [ "$rc" -eq 2 ]; then passed=$((passed+1)); else
  echo "  ✖ source without contexts · expected rc=2, got $rc"; failed=$((failed+1)); fi

output=$(OLIVARES_PROTECTION_JSON="$TMP/ok" OLIVARES_PROTECTION_SOURCE="$TMP/does-not-exist.sh" \
  bash "$GATE" 2>&1); rc=$?
if [ "$rc" -eq 2 ]; then passed=$((passed+1)); else
  echo "  ✖ unreadable source · expected rc=2, got $rc"; failed=$((failed+1)); fi

echo
echo "$passed passed, $failed failed"
[ "$failed" -eq 0 ]
