#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CHECK="$ROOT/scripts/check-license-grants-edition-port.sh"
_tmp_base="${TMPDIR:-/workspace/.olivares-tmptest}"
mkdir -p "$_tmp_base"
TMP="$(mktemp -d "$_tmp_base/c03-grants.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT
pass=0; fail=0
ok() { printf 'ok   %s\n' "$1"; pass=$((pass+1)); }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=$((fail+1)); }

stage() {
  rm -rf "$TMP/tree"
  mkdir -p "$TMP/tree/scripts" "$TMP/tree/cmd/olivares"
  cp "$CHECK" "$TMP/tree/scripts/"
  chmod +x "$TMP/tree/scripts/check-license-grants-edition-port.sh"
  cp "$ROOT/cmd/olivares/license_holder.go" \
     "$ROOT/cmd/olivares/boot.go" \
     "$ROOT/cmd/olivares/wire_noenterprise.go" \
     "$ROOT/cmd/olivares/edition_ports.go" \
     "$ROOT/cmd/olivares/seatcapwire.go" \
     "$TMP/tree/cmd/olivares/"
}
run() {
  local rc=0
  OLIVARES_ROOT="$TMP/tree" bash "$TMP/tree/scripts/check-license-grants-edition-port.sh" \
    >/dev/null 2>"$TMP/err" || rc=$?
  echo "$rc" >"$TMP/rc"
  return "$rc"
}

stage
if run; then ok "live seam is CLEAN"
else bad "live should be CLEAN ($(cat "$TMP/err"))"; fi

stage
sed -i '/func (h \*licenseHolder) grants()/d' "$TMP/tree/cmd/olivares/license_holder.go"
if run; then bad "grants() dropped stayed CLEAN"
else ok "mutant (drop grants) is killed"; fi

stage
sed -i 's/thisEdition\.seatPolicy(b\.licHolder, crl)/thisEdition.seatPolicy(nil, crl)/' \
  "$TMP/tree/cmd/olivares/boot.go"
if run; then bad "boot unbound stayed CLEAN"
else ok "mutant (boot does not bind the holder) is killed"; fi

for replacement in 'otherHolder, crl' 'b.licHolder, nil'; do
  stage
  sed -i "s/thisEdition\\.seatPolicy(b\\.licHolder, crl)/thisEdition.seatPolicy($replacement)/" \
    "$TMP/tree/cmd/olivares/boot.go"
  if run; then bad "wrong holder/CRL binding stayed CLEAN: $replacement"
  else ok "mutant (wrong holder/CRL binding) is killed: $replacement"; fi
done

stage
sed -i 's/crl := crlViewFromDataDir(b\.cfg\.DataDir)/crl := crlViewFromDataDir(otherDir)/' \
  "$TMP/tree/cmd/olivares/boot.go"
if run; then bad "CRL view of another directory stayed CLEAN"
else ok "mutant (CRL view of another directory) is killed"; fi

for replacement in 'nil, crl' 'b.licHolder, nil'; do
  stage
  sed -i "s/b\\.scope\\.publish(b\\.licHolder, crl)/b.scope.publish($replacement)/" \
    "$TMP/tree/cmd/olivares/boot.go"
  if run; then bad "scope without the engine's license stayed CLEAN: $replacement"
  else ok "mutant (scope without the engine's license) is killed: $replacement"; fi
done

stage
sed -i 's/thisEdition\.scopedSeatPolicy(b\.scope)/thisEdition.scopedSeatPolicy(new(editionScope))/' \
  "$TMP/tree/cmd/olivares/boot.go"
if run; then bad "scoped port without the engine's scope stayed CLEAN"
else ok "mutant (scoped port without the engine's scope) is killed"; fi

stage
sed -i '/scopedSeatPolicy func(\*editionScope) auth.SeatPolicy/d' \
  "$TMP/tree/cmd/olivares/edition_ports.go"
if run; then bad "scoped port removed stayed CLEAN"
else ok "mutant (scoped port removed) is killed"; fi

stage
sed -i 's/seatPolicy func(\*licenseHolder, crlViewFunc)/seatPolicy func(licenseClaimsFunc, crlViewFunc)/' \
  "$TMP/tree/cmd/olivares/edition_ports.go"
if run; then bad "legacy claims-only port stayed CLEAN"
else ok "mutant (claims-only port) is killed"; fi

stage
sed -i '/seatPolicy func/a\	bindEntitlement func(licenseGrantsFunc, *licenseHolder)' \
  "$TMP/tree/cmd/olivares/edition_ports.go"
if run; then bad "second license port stayed CLEAN"
else ok "mutant (second license port) is killed"; fi

stage
sed -i 's/seatPolicy: func(\*licenseHolder, crlViewFunc) auth.SeatPolicy {/seatPolicy: func(h *licenseHolder, _ crlViewFunc) auth.SeatPolicy {\n\t\t\th.grants()/' \
  "$TMP/tree/cmd/olivares/wire_noenterprise.go"
if run; then bad "AGPL consulting the holder stayed CLEAN"
else ok "mutant (AGPL reads the holder) is killed"; fi

stage
sed -i 's/return auth.NewCommunitySeatPolicy()/_, _, _ = (*editionScope)(nil).license()\n\t\t\treturn auth.NewCommunitySeatPolicy()/' \
  "$TMP/tree/cmd/olivares/wire_noenterprise.go"
if run; then bad "AGPL reading the scope stayed CLEAN"
else ok "mutant (AGPL reads the scope) is killed"; fi

stage
sed -i 's/seatPolicy: func(\*licenseHolder, crlViewFunc) auth.SeatPolicy {/scopedSeatPolicy: func(*editionScope) auth.SeatPolicy { return nil },\n\t\tseatPolicy: func(*licenseHolder, crlViewFunc) auth.SeatPolicy {/' \
  "$TMP/tree/cmd/olivares/wire_noenterprise.go"
if run; then bad "AGPL binding per engine stayed CLEAN"
else ok "mutant (AGPL binds per engine) is killed"; fi

stage
if ! run; then bad "no-fire: live seam should stay CLEAN ($(cat "$TMP/err"))"
else ok "no-fire: live AGPL seam stays CLEAN"; fi

stage
rm -f "$TMP/tree/cmd/olivares/boot.go"
if run; then bad "missing boot.go stayed CLEAN"
else
  if grep -q 'COULD NOT LOOK' "$TMP/err"; then ok "missing boot.go is COULD NOT LOOK"
  else bad "missing boot.go should be exit 2 ($(cat "$TMP/err"))"; fi
fi

printf 'check-license-grants-edition-port selftest: %d passed, %d failed\n' "$pass" "$fail"
[ "$fail" -eq 0 ]
