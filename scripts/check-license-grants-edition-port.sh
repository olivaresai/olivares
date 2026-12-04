#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-license-grants-edition-port.sh — C03. The live holder crosses one edition port per engine:
# the engine's scope through scopedSeatPolicy when the build fills it, else the holder through
# seatPolicy. Its grants remain available; Community does not consult it. Three answers.

set -euo pipefail
say() { printf '%s\n' "$*"; }
fail() { say "check-license-grants-edition-port: FAIL — $*" >&2; exit 1; }
cannot() { say "check-license-grants-edition-port: COULD NOT LOOK — $*" >&2; exit 2; }

ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
cd "$ROOT" || cannot "cannot enter $ROOT"

HOLD=cmd/olivares/license_holder.go
BOOT=cmd/olivares/boot.go
NOENT=cmd/olivares/wire_noenterprise.go
PORTS=cmd/olivares/edition_ports.go
WIRE=cmd/olivares/seatcapwire.go
[ -r "$HOLD" ] || cannot "missing $HOLD"
[ -r "$BOOT" ] || cannot "missing $BOOT"
[ -r "$NOENT" ] || cannot "missing $NOENT"
[ -r "$PORTS" ] || cannot "missing $PORTS"
[ -r "$WIRE" ] || cannot "missing $WIRE"

grep -Fq 'func (h *licenseHolder) grants() ([]license.Grant, bool)' "$HOLD" \
  || fail "licenseHolder lost grants()"
# Boot reads the engine's CRL view from its data directory, publishes it with the live holder to the engine's
# scope, and binds the license through the scoped port (the scope) or the holder port (that holder and view).
grep -Fq 'crl := crlViewFromDataDir(b.cfg.DataDir)' "$BOOT" \
  || fail "boot.go does not read the engine's CRL view from its data directory"
grep -Fq 'b.scope.publish(b.licHolder, crl)' "$BOOT" \
  || fail "boot.go does not publish the live holder and its CRL to the engine's scope"
grep -Fq 'thisEdition.scopedSeatPolicy(b.scope)' "$BOOT" \
  || fail "boot.go does not hand the engine's scope to the scoped license port"
grep -Fq 'thisEdition.seatPolicy(b.licHolder, crl)' "$BOOT" \
  || fail "boot.go does not bind the live holder and its CRL through the license port"
grep -Fq 'seatPolicy func(*licenseHolder, crlViewFunc) auth.SeatPolicy' "$PORTS" \
  || fail "the holder license port disappeared"
grep -Fq 'scopedSeatPolicy func(*editionScope) auth.SeatPolicy' "$PORTS" \
  || fail "the scoped license port disappeared"
if grep -q 'bindEntitlement' "$PORTS"; then
  fail "a second license port remains"
fi
# Community returns an unlimited policy, never reads the holder or the scope, and binds nothing per engine.
grep -q '^func editionPortsForBuild()' "$NOENT" \
  || fail "the Community edition initializer disappeared"
if grep -Eq '\.(claims|grants|live|license)\(' "$NOENT"; then
  fail "AGPL consults the license holder"
fi
if grep -q 'scopedSeatPolicy' "$NOENT"; then
  fail "AGPL binds the license per engine"
fi
grep -Fq 'return auth.NewCommunitySeatPolicy()' "$NOENT" \
  || fail "AGPL lost its unlimited policy"
grep -q 'type licenseGrantsFunc' "$WIRE" \
  || fail "licenseGrantsFunc adapter disappeared"

# Doctrine: this build must not import the closed gate.
# Capture and decide, without a final `| grep -q`: under pipefail that form returns 141 ON SUCCESS when
# the consumer closes before the producer finishes.
_leaks="$(grep -n 'enterprise/addongate' cmd/olivares/*.go 2>/dev/null | grep -v '_enterprise.go' || true)"
if [ -n "$_leaks" ]; then
  fail "AGPL cmd/olivares imports enterprise/addongate"
fi

# The comment next to the no-op must keep the three off-limits.
grep -q 'does not gate reads, export, or deny-closed evaluation' "$PORTS" \
  || fail "AGPL binder lost the addongate doctrine"

say "check-license-grants-edition-port: CLEAN — one license port per engine; AGPL does not consult the holder; no addongate import."
exit 0
