#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
#
# commerce-core-leg.sh — the commerce suite, with the THIRD answer it was missing.
#
# ⛔ WHY IT EXISTS. The Taskfile travels to the export VERBATIM and `test:commerce-core` carried
# `dir: commercial/commerce`. The export CURATES `commercial/` out (scripts/export-public.sh),
# so in the published tree `task` failed before running a single command, with the error
# of a directory that does not exist: the same failure shape that hub-leg.sh exists to cut:
# a leg that dies for being in the wrong tree, not for what it measures.
#
# Three distinguishable answers, as in check-overlay-pin-no-regress.sh:37 and check-gate-parity.sh:346:
#
#   1. the module is there               -> runs the suite and propagates ITS exact code
#   2. missing + the tree classifies public -> SCOPED, says so with its reason, and exits 0
#   3. missing + anything else           -> exits 2: «could not look», never a green
#
# The classifier is hub-leg.sh's (the generator's signature PLUS the absence of any hub-only
# path), not a loose marker file: a bare marker is a password that
# any copy types.
#
# Uso: commerce-core-leg.sh [--race]
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)

# export-closure: hub-only commercial/commerce/go.mod — the commercial module does not travel in the
# published tree; this script checks its ABSENCE to classify, and never imports it.
# ⛔ The FILE is declared and not the directory: the closure verifier resolves the declared
# path against the development tree and a directory gives it «no such path exists»: measured, rc=1.
MOD="$ROOT/commercial/commerce"

if [ ! -d "$MOD" ]; then
	if [ "$(bash "$ROOT/scripts/hub-leg.sh" --classify --root "$ROOT" 2>/dev/null)" = "public" ]; then
		printf '%s\n' "commerce-core: SCOPED — public export; commercial/commerce is curated out."
		printf '%s\n' "  The commercial module is excluded, so this suite does not apply to this checkout."
		exit 0
	fi
	printf '%s\n' "commerce-core: COULD NOT LOOK — $MOD is missing and this tree is NOT a stamped export." >&2
	printf '%s\n' "  A missing module outside the export indicates a broken tree; it cannot be reported as passing." >&2
	exit 2
fi

RACE=""
[ "${1:-}" = "--race" ] && RACE="-race"
cd "$MOD" || exit 2
# GOWORK=off: el modulo comercial no esta en el go.work publico.
GOWORK=off exec bash "$ROOT/scripts/with-pg-env.sh" go test ${RACE} -count=1 -timeout 10m ./...
