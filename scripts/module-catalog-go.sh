#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Thin wrapper: derive every projection of the module catalog with the TYPED parser in
# commercial/commerce-lint, and compare the tree against it.
#
#   module-catalog-go.sh check [--overlay DIR]
#   module-catalog-go.sh write [--overlay DIR]
#   module-catalog-go.sh pack-check|pack-write
#
# ⛔ THREE ANSWERS, AND THE EXIT CODE CARRIES THEM (canon rule 5):
#   0  CLEAN            every projection matches the derivation
#   1  FINDING          it could look and something differs
#   2  COULD NOT LOOK   the canon or the tool is unreadable, or -overlay points at a non-overlay
#
# ⛔ AND ONE ANSWER MORE THAT IS NOT A VERDICT: `NOT APPLICABLE`. This file is AGPL and lives in
# scripts/, which the PUBLIC EXPORT ships; the deriver it calls lives in commercial/, which that
# export curates out wholesale. In a public tree the tool is simply absent, and the honest answer is
# to say so and exit 0 — not to crash with a build error, and above all not to print nothing and
# exit 0, which is the silent green this repository has been bitten by before. The wording and the
# reasoning are lifted from scripts/addon-sets-go.sh on purpose: two wrappers over the same binary
# that disagree about what an absent binary means is how one of them ends up wrong.
set -eu
_tmpbin=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${_tmpbin:-}"' EXIT   # every exit, success or not

ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
MODE="${1:-check}"
shift || true

OVERLAY=""
while [ $# -gt 0 ]; do
  case "$1" in
    --overlay) OVERLAY="${2:-}"; shift 2 || { echo "module-catalog: --overlay needs a directory" >&2; exit 2; } ;;
    *) echo "module-catalog: unknown argument $1" >&2; exit 2 ;;
  esac
done

case "$MODE" in
  check|write|pack-check|pack-write) ;;
  *) echo "module-catalog: mode must be check, write, pack-check or pack-write, not $MODE" >&2; exit 2 ;;
esac

FLAG="-module-catalog=$MODE"
SOURCE="commercial/canon/PRICING-CANON.md"
case "$MODE" in
  pack-*)
    [ -z "$OVERLAY" ] || { echo "module-catalog: pack modes do not accept --overlay" >&2; exit 2; }
    FLAG="-pack-composition=${MODE#pack-}"
    SOURCE="commercial/pack-composition.json"
    ;;
esac

# ⛔ THE TOKEN GOES TO STDOUT AND IS MACHINE-READABLE, not just prose on stderr. A caller that receives
# 0 without being able to tell «matches» from «does not apply here» would write CLEAN over something that nobody
# compared — which is the third answer collapsed into the first, the most expensive defect of the canon
# (rule 5). The gates that call this wrapper read this line and downgrade their verdict to
# SCOPED.
if [ ! -d "$ROOT/commercial/commerce-lint" ]; then
  echo "MODULE-CATALOG-NOT-APPLICABLE"
  echo "module-catalog: NOT APPLICABLE — commercial/commerce-lint is not present in this tree" >&2
  exit 0
fi
if [ ! -r "$ROOT/$SOURCE" ]; then
  echo "module-catalog: COULD NOT LOOK — cannot read the canon at $ROOT/$SOURCE" >&2
  exit 2
fi

# `go build` + execute, not `go run`: go run does not propagate the exit code of the built program
# faithfully in every path, and a gate that cannot tell a refusal (2) from a finding (1) is not a
# gate. The staleness test names every source the binary depends on for THIS mode, so a fix to the
# generator cannot be shadowed by a binary built before it.
# ⛔ HERE `CLEAN` COULD BE ANNOUNCED WITHOUT THE GENERATOR PRODUCING A SINGLE BYTE. Three defects that the
# `sol max` contrast measured on 2026-09-03 (F05), and all three were in these twenty lines:
#
#  1. **The cache was a GLOBAL name with mtime-based validity.** `${TMPDIR}/olivares-module-catalog`
#     was bound neither to the content nor to the worktree. With a copy of `/bin/true` and a future
#     mtime at that spot, the wrapper did not rebuild and `check-c13-02-worker-map.sh` announced
#     `CLEAN`. And a decoy is not even needed: a checkout with old timestamps against a cache
#     left by ANOTHER worktree reproduces the same class.
#  2. **The injection route did `exec` after only checking the executable bit.** Without a handshake, any
#     binary passed for the deriver.
#  3. **An rc other than 0/1/2** —125 with an injected `timeout`, or 128+signal if it is killed— fell into the
#     «success» branch of four callers.
#
# The cache now carries the DIGEST of all the sources and the Go version in its name, so a
# source change cannot reuse an old binary either by mtime or by accident; and the binary
# —inherited or built— has to **identify itself** before anything it says is believed.
# ⛔⛔ AND THE CACHE IDENTITY OMITTED THE DEPENDENCY GRAPH, SO THE SAME CLASS CAME BACK IN
# THROUGH ANOTHER DOOR. The independent review (F1) raised it and this session reproduced it on
# a disposable copy of the delivered tree, without touching the shared cache:
#
#   1) module-catalog-go.sh check                      -> rc 0, warm cache, key 53cf27cb0feefb2c
#   2) ONLY go.mod is changed (gopkg.in/yaml.v3 v3.0.1 -> v9.9.9); no .go is touched
#      control: go build ./commercial/commerce-lint    -> rc 1, «version "v9.9.9" invalid»
#   3) module-catalog-go.sh check                      -> rc 0 «CLEAN — 4 views match»
#      check-c13-02-worker-map.sh                      -> rc 0 «CLEAN»
#      identical key and identical binary mtime: NOTHING was rebuilt
#
# `go.mod` and `go.sum` decide AGAINST WHICH `gopkg.in/yaml.v3` the deriver is linked, that is HOW the
# canon is parsed. Outside the key, a dependency bump that touches no `.go` is validated with
# the PREVIOUS parser in the SIX gates that read this wrapper, over a warm TMPDIR. The
# handshake does not see it: the reused binary IS the deriver, only built from
# another module graph.
#
# ⇒ The cache identity becomes the content of EVERYTHING that determines the binary: the Go
# sources (recursive, not just the first level), `go.mod` and `go.sum`, plus the compiler identity.
# `find` instead of `ls .../*.go` also covers a future subpackage, which `ls` would skip silently.
# The direction of failure stays on the safe side: a source that does not build can no longer reuse a
# green binary, because its key is different and the build is attempted again and fails with rc 2.
_sources() {
  # `-type f` and explicit names: the content of `testdata/` does not enter because the Go tool does not
  # compile it. `LC_ALL=C sort` because a locale-dependent order would make the same source
  # produce two different keys, and then the key would not be an identity.
  find "$ROOT/commercial/commerce-lint" -type f \
    \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) 2>/dev/null | LC_ALL=C sort
}
_digest() {
  # sha256 of the content of those sources + the Go version. If it cannot be computed, it is «could not
  # look»: a cache without identity is exactly the defect this closes.
  { _sources | while IFS= read -r f; do printf '%s\n' "$f"; cat "$f"; done; go version; } 2>/dev/null |
    sha256sum 2>/dev/null | cut -c1-16
}

# The HANDSHAKE: the binary is asked to identify itself with the flag that only it knows, and its
# answer has to carry the mark. A `/bin/true` exits 0 and prints nothing; a `timeout` exits
# 125. Both fail here, BEFORE their silence is read as agreement.
_identifies() {
  local b="$1" out
  out="$("$b" -module-catalog=identify 2>/dev/null)" || return 1
  case "$out" in *MODULE-CATALOG-DERIVER*) return 0 ;; esac
  return 1
}

if [ -n "${OLIVARES_MODULE_CATALOG_BIN:-}" ]; then
  [ -x "$OLIVARES_MODULE_CATALOG_BIN" ] || {
    echo "module-catalog: COULD NOT LOOK — OLIVARES_MODULE_CATALOG_BIN=$OLIVARES_MODULE_CATALOG_BIN is not executable" >&2
    exit 2
  }
  _identifies "$OLIVARES_MODULE_CATALOG_BIN" || {
    echo "module-catalog: COULD NOT LOOK — the binary supplied through OLIVARES_MODULE_CATALOG_BIN does not" >&2
    echo "  identify itself as the deriver (no response to -module-catalog=identify). A binary that does not" >&2
    echo "  identify itself will NOT run: its silence could be mistaken for matching views." >&2
    exit 2
  }
  set -- -root "$ROOT" "$FLAG"
  [ -n "$OVERLAY" ] && set -- "$@" -overlay-root "$OVERLAY"
  exec "$OLIVARES_MODULE_CATALOG_BIN" "$@"
fi

_d="$(_digest)"
[ -n "$_d" ] || { echo "module-catalog: COULD NOT LOOK — cannot calculate the source digest" >&2; exit 2; }
BIN="${TMPDIR:-/tmp}/olivares-module-catalog.$_d"
if [ ! -x "$BIN" ] || ! _identifies "$BIN"; then
  # Atomic publication: it is built into a temporary in the SAME directory and renamed, so that two
  # builds sharing TMPDIR do not find a half-written binary.
  _tmpbin="$(mktemp "${TMPDIR:-/tmp}/olivares-module-catalog.XXXXXX")" || {
    echo "module-catalog: COULD NOT LOOK — cannot create the temporary binary file" >&2; exit 2; }
  ( cd "$ROOT/commercial/commerce-lint" && env GOWORK=off go build -p 2 -o "$_tmpbin" . ) >&2 || {
    rm -f "$_tmpbin"
    echo "module-catalog: COULD NOT LOOK — the deriver did not build" >&2
    exit 2
  }
  chmod +x "$_tmpbin" && mv -f "$_tmpbin" "$BIN" || {
    rm -f "$_tmpbin"
    echo "module-catalog: COULD NOT LOOK — could not install the built binary" >&2; exit 2; }
  _identifies "$BIN" || {
    echo "module-catalog: COULD NOT LOOK — the newly built binary does not identify itself" >&2; exit 2; }
fi

set -- -root "$ROOT" "$FLAG"
if [ -n "$OVERLAY" ]; then
  set -- "$@" -overlay-root "$OVERLAY"
fi
"$BIN" "$@"
