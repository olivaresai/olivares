#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHECK="$ROOT/scripts/check-tier-card.sh"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/tier-card.XXXXXX")"

# ⛔ ${TMPDIR:-/tmp} MAY BE MOUNTED noexec —this container's /tmp is— and the subject of
# this battery checks `[ -x scripts/addon-sets.sh ]`. On a noexec mount that test consults
# access(X_OK), which returns EACCES EVEN IF THE BIT IS SET: the `chmod +x` below works,
# `ls -l` shows `-rwxr-xr-x`, and `[ -x ]` still comes out FALSE.
#
# The symptom is more misleading than its siblings': it does not fail on EXECUTING, it fails on ASKING, so the
# gate reports «addon-sets.sh missing» about a file that exists, is executable and gives CLEAN if you
# run it by hand. Measured on 2026-08-19: `lint:addon-sets-gate` RED on a clean `origin/main`, and because it
# lives in the fast lane it blocked the push of every machine with a noexec /tmp.
#
# It is the same class already documented by test-alias-image-digest.sh (2026-08-01) and
# test-publish-enterprise-artifacts.sh. The fallback name uses the prefix that
# `.gitignore` already covers (`/.tmpexec.*`), so a leftover never shows up untracked.
printf '#!/bin/sh\nexit 0\n' >"$TMP/.execprobe" && chmod +x "$TMP/.execprobe"
if ! [ -x "$TMP/.execprobe" ]; then
	rm -rf "$TMP"
	TMP="$(mktemp -d "$ROOT/.tmpexec.tier-card.XXXXXX")" || exit 2
fi
rm -f "$TMP/.execprobe"
MCBIN=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf "$TMP"; rm -rf -- "${MCBIN:-}"' EXIT
pass=0; fail=0
ok() { printf 'ok   %s\n' "$1"; pass=$((pass+1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail+1)); }

stage() {
  rm -rf "$TMP/tree"
  mkdir -p "$TMP/tree/design" "$TMP/tree/commercial" "$TMP/tree/scripts"
  cp "$ROOT/design/PRICING-CANON.md" "$TMP/tree/design/"
  cp "$ROOT/design/HOLD-AIRS-AR-CRITERIOS-2026-08-18.md" "$TMP/tree/design/"
  cp "$ROOT/commercial/module-slug-package.json" "$TMP/tree/commercial/"
  cp "$ROOT/scripts/addon-sets.sh" "$CHECK" "$TMP/tree/scripts/"
  # ⛔ AND THE DERIVER, because this gate now asks it. Without it the test tree returned 127 and the
  # gate —correctly— called it «could not look»: the cases measured the absence of the wrapper, not
  # the guard. It is built ONCE, outside the staging loop.
  cp "$ROOT/scripts/module-catalog-go.sh" "$TMP/tree/scripts/"
  mkdir -p "$TMP/tree/commercial/license-worker/src/catalog" "$TMP/tree/commercial/license-worker/contracts"
  cp "$ROOT/design/c13-02-package-view.json" "$TMP/tree/design/"
  cp "$ROOT/commercial/module-package-slugs.json" "$TMP/tree/commercial/"
  cp "$ROOT/commercial/license-worker/src/catalog/module-slug-package.json" \
    "$TMP/tree/commercial/license-worker/src/catalog/"
  cp -r "$ROOT/commercial/commerce-lint" "$TMP/tree/commercial/"
  chmod +x "$TMP/tree/scripts/"*.sh
}
export GOWORK=off
MCBIN="$(mktemp -u "${TMPDIR:-/workspace/.olivares-tmptest}/tc-bin.XXXXXX")"
( cd "$ROOT/commercial/commerce-lint" && go build -o "$MCBIN" . ) >/dev/null 2>&1 || {
  echo "test-tier-card: COULD NOT CHECK — the derivation tool does not build" >&2; exit 2; }
export OLIVARES_MODULE_CATALOG_BIN="$MCBIN"
run() { OLIVARES_ROOT="$TMP/tree" bash "$TMP/tree/scripts/check-tier-card.sh" >/dev/null 2>"$TMP/err"; }

stage
if run; then ok "live map + named HOLDs is CLEAN"; else bad "live tree should be CLEAN ($(cat "$TMP/err"))"; fi

stage
python3 - "$TMP/tree/commercial/module-slug-package.json" <<'PY'
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["entries"]=[e for e in d["entries"] if e["slug"]!="content-firewall"]
json.dump(d, open(p,"w"))
PY
if run; then bad "dropping a shipping slug stayed CLEAN"; else ok "sold map missing a shipping slug is a finding"; fi

# ⛔ THE CASE THAT USED TO BE HERE EMPTIED THE HOLD LIST AND EXPECTED RED, AND THAT STOPPED BEING A DEFECT
# ON 2026-09-03. The gate no longer pins the two names: it DERIVES the expected set as «slugs that the
# canon assigns and the sold map does not carry». With the map derived from the canon that set is empty,
# so an empty HOLD list is the CORRECT answer and demanding red on it was asking for a
# curated HOLD to stay written. The two cases that replace it test BOTH directions of the
# derivation, which is what the pin could not test.

stage
# Mutant A: a slug that the canon assigns disappears from the sold map and NOBODY declares it as a HOLD.
# It is the unexplained hole, and the gate has to name it.
python3 - "$TMP/tree/commercial/module-slug-package.json" <<'PY'
import json,sys
p=sys.argv[1]
d=json.load(open(p))
before=len(d["entries"])
d["entries"]=[e for e in d["entries"] if e["slug"]!="caeptransmit"]
assert len(d["entries"])==before-1, "mutation control: caeptransmit was absent from the map"
json.dump(d, open(p,"w"))
PY
# ⛔ AND NOW THE DERIVATION KILLS IT, NOT THE HOLD LOGIC — and that is the correct order, not a
# loss. Since this gate asks the deriver first, ANY map that is not the canon
# derivation dies there: the integrity of the map belongs to the deriver, and the honesty of the
# HOLD document belongs to this gate. Demanding the `caeptransmit` witness here would be asking the layer
# above to repeat the work of the one below, and incidentally it would hide that the map is wrong for a
# more serious reason than an undeclared HOLD.
if run; then bad "an undeclared hole stayed CLEAN"; else
  grep -qE 'canon derivation|derivación del canon' "$TMP/err" \
    && ok "mutant (map that is no longer the canon derivation) is killed BY THE DERIVATION, before the HOLD logic" \
    || bad "killed, but not by the derivation ($(head -2 "$TMP/err"))"
fi

stage
# Mutant B: the document declares as a packaging HOLD a slug that the map DOES carry. A HOLD
# whose condition is cured is theatre, and the gate has to say so.
python3 - "$TMP/tree/design/HOLD-AIRS-AR-CRITERIOS-2026-08-18.md" <<'PY'
import sys
p=sys.argv[1]
text=open(p,encoding="utf-8").read()
assert "\nhold-slug:" not in text, "mutation control: the doc already had a hold-slug"
open(p,"w",encoding="utf-8").write(text+"\nhold-slug: content-firewall\n")
PY
if run; then bad "a cured HOLD stayed CLEAN"; else
  grep -q 'content-firewall' "$TMP/err" \
    && ok "mutant (HOLD naming a slug the map carries) is killed BY NAME" \
    || bad "killed, but the message does not name content-firewall ($(cat "$TMP/err"))"
fi

stage
rm -f "$TMP/tree/commercial/module-slug-package.json"
if run; then bad "missing JSON stayed CLEAN"; else
  if grep -q 'COULD NOT LOOK' "$TMP/err"; then ok "missing JSON is COULD NOT LOOK"
  else bad "missing JSON should be exit 2 ($(cat "$TMP/err"))"; fi
fi

printf 'check-tier-card selftest: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
