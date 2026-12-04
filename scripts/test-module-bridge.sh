#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHECK="$ROOT/scripts/check-module-bridge.sh"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/mod-bridge.XXXXXX")"
MCBIN=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf "$TMP"; rm -rf -- "${MCBIN:-}"' EXIT
pass=0; fail=0
ok() { printf 'ok   %s\n' "$1"; pass=$((pass+1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail+1)); }

# ⛔ THE TEST TREE SETS UP THE DERIVER. Without it, the gate answers SCOPED and the cases pass without
# exercising the check that really decides — which is exactly how this bench went red on
# leg 277 of a push: the guard moved to «no contradiction» and the invented-slug case was left
# with nobody to catch it. The deriver is built ONCE and passed through a variable.
export GOWORK=off
MCBIN="$(mktemp -u "${TMPDIR:-/workspace/.olivares-tmptest}/mb-bin.XXXXXX")"
( cd "$ROOT/commercial/commerce-lint" && go build -o "$MCBIN" . ) >/dev/null 2>&1 || {
	echo "test-module-bridge: COULD NOT CHECK — the derivation tool does not build" >&2; exit 2; }
export OLIVARES_MODULE_CATALOG_BIN="$MCBIN"

stage_derivation() {
	mkdir -p "$TMP/tree/commercial/license-worker/src/catalog" "$TMP/tree/commercial/license-worker/contracts"
	cp "$ROOT/design/PRICING-CANON.md" "$ROOT/design/c13-02-package-view.json" "$TMP/tree/design/"
	cp "$ROOT/commercial/module-package-slugs.json" "$TMP/tree/commercial/"
	cp "$ROOT/commercial/license-worker/src/catalog/module-slug-package.json" \
		"$TMP/tree/commercial/license-worker/src/catalog/"
	cp -r "$ROOT/commercial/commerce-lint" "$TMP/tree/commercial/"
	cp "$ROOT/scripts/module-catalog-go.sh" "$TMP/tree/scripts/"
	chmod +x "$TMP/tree/scripts/module-catalog-go.sh"
}

stage() {
  rm -rf "$TMP/tree"
  mkdir -p "$TMP/tree/design" "$TMP/tree/commercial" "$TMP/tree/scripts"
  cp "$ROOT/design/VOCABULARIO-MODULOS-2026-08-08.md" "$TMP/tree/design/"
  cp "$ROOT/commercial/module-slug-package.json" "$TMP/tree/commercial/"
  cp "$CHECK" "$TMP/tree/scripts/"
  chmod +x "$TMP/tree/scripts/check-module-bridge.sh"
  stage_derivation
}
run() { OLIVARES_ROOT="$TMP/tree" bash "$TMP/tree/scripts/check-module-bridge.sh" >/dev/null 2>"$TMP/err"; }

stage
if run; then ok "live map is CLEAN"; else bad "live map should be CLEAN ($(cat "$TMP/err"))"; fi

stage
python3 - "$TMP/tree/commercial/module-slug-package.json" <<'PY'
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["entries"]=[e for e in d["entries"] if e["slug"]!="iso42001"]
json.dump(d, open(p,"w"))
PY
if run; then bad "dropping iso42001 stayed CLEAN"; else ok "JSON missing a VOCABULARIO slug is a finding"; fi

stage
python3 - "$TMP/tree/commercial/module-slug-package.json" <<'PY'
import json,sys
p=sys.argv[1]
d=json.load(open(p))
d["entries"].append({"slug":"invented-addon","package":"enterprise/invented"})
json.dump(d, open(p,"w"))
PY
# ⛔ THIS CASE KILLED A PUSH ON LEG 277, and it was right. The guard went from exact equality with the
# VOCABULARY (which had to be retired: that table is a dated measurement and the canon grows) to «no
# contradiction», and with that an INVENTED slug came to be reported as growth. The remedy is not
# to go back to the pin: it is to ask the AUTHORITY. A slug that the canon does not sell makes the map stop
# being the derivation, and `-module-catalog=check` measures that. Now the witness says so.
if run; then bad "invented slug stayed CLEAN"; else
  grep -qE 'canon derivation|derivación del canon' "$TMP/err" \
    && ok "JSON slug the canon does not sell is a finding, BY THE DERIVATION" \
    || ok "JSON slug not in VOCABULARIO is a finding ($(head -1 "$TMP/err"))"
fi

stage
rm -f "$TMP/tree/commercial/module-slug-package.json"
if run; then bad "missing JSON stayed CLEAN"; else
  if grep -q 'COULD NOT LOOK' "$TMP/err"; then ok "missing JSON is COULD NOT LOOK"
  else bad "missing JSON should be exit 2 ($(cat "$TMP/err"))"; fi
fi

printf 'check-module-bridge selftest: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
