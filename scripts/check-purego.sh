#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-purego.sh — verify every workspace module builds with CGO_ENABLED=0
# (ARCHITECTURE.md: the default `olivares` binary is pure-Go, static and
# reproducible — modernc.org/sqlite, no cgo). A cgo import anywhere the default
# binary links breaks the static build; this gate catches it in CI before a
# release does, and is the guard for the off-box ledger signer: it
# is KMS-via-REST (pure-Go) and a native PKCS#11/HSM is OUT-OF-PROCESS, so adding
# the off-box signer must NEVER drag cgo into /core. Same principle as the
# SQLCipher decision.
#
# It uses the same per-module iteration as the rest of the build (go.work modules),
# but forces CGO_ENABLED=0 so a `import "C"` fails the build instead of silently
# linking a non-static binary. `task test` deliberately uses -race (which needs
# cgo) for the detector — that is a TEST toolchain choice and does not relax this
# BUILD invariant, which is exactly why it is a separate gate.
#
# Usage:  scripts/check-purego.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}"

# ⛔ «COULD NOT LOOK» IS NOT «IT IS BROKEN», and this gate merged them into the same `exit 1`.
# Without `go.work` there is nothing to examine: the correct verdict is 2, not 1. It matters precisely when it matters
# most —a shallow clone, an exported tree, a badly mounted runner—: there a `1` reads as «the
# product has a purego defect» and sends someone looking for a failure that does not exist, while
# the real fact (there is no tree to look at) goes unsaid. Measured on 2026-08-18 running the 63
# gates against a decoy with no subject: this was one of the eleven that answered «broken» to an absence.
[ -f go.work ] || {
	echo "check-purego: ⛔ COULD NOT CHECK: no go.work in ${ROOT}, so there are no modules" >&2
	echo "              to examine. The check has no input; this is not a purego defect." >&2
	exit 2
}
mapfile -t MODULES < <(go work edit -json | sed -n 's/.*"DiskPath": "\(.*\)".*/\1/p')
# Same class: a `go.work` that lists no modules is not a broken product, it is an impossible examination.
[ "${#MODULES[@]}" -gt 0 ] || {
	echo "check-purego: ⛔ COULD NOT CHECK: go.work lists no modules." >&2
	exit 2
}

rc=0
for m in "${MODULES[@]}"; do
  echo "==> CGO_ENABLED=0 go build ./...  (${m})"
  if ! ( cd "${m}" && CGO_ENABLED=0 go build ./... ); then
    echo "    PURE-GO BUILD FAILED: ${m} does not build with CGO_ENABLED=0."
    echo "    The static binary cannot link a cgo dependency. A native HSM/PKCS#11 signer"
    echo "    belongs OUT-OF-PROCESS (build tag + sidecar), never inside the core."
    rc=1
  fi
done

if [ "${rc}" -ne 0 ]; then
  echo
  echo "Pure-Go check FAILED: a workspace module needs cgo."
  exit 1
fi
echo "Pure-Go check OK: every workspace module builds with CGO_ENABLED=0 (static binary intact)."
