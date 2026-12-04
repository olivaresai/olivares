#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md.
#
# check-docsite-versions.sh — cross-checks `VERSIONS` of docs-site/src/site-locales.mjs against the
# snapshot directories found in docs-site/src/content/docs/. In BOTH directions.
#
# ⛔ WHY IT EXISTS, and it is measured with a mutant, not argued. On 2026-08-24 an invented slug was added to
#    `VERSIONS` —`{ slug: '2099-99', label: 'NONEXISTENT MUTANT' }`— without creating
#    its directory, and the three documentation gates stayed GREEN:
#
#      lint:docs-parity    rc=0    105 fixtures passed
#      lint:i18n-anchors   rc=0    7595 anchors resolved
#      lint:adr-sync       rc=0    59 fixtures passed   (gate retired on 2026-08-25 with the
#                                                          ADR section; the measurement stays as it was taken)
#
#    `check-docs-parity.mjs:212-229` validates that `ARCHIVED_SLUGS` agrees with `VERSIONS` —
#    INTERNAL consistency of the manifest— and never checks that a slug HAS content. And
#    `ARCHIVED_SLUGS`, exported in site-locales.mjs:54, is consumed by nobody else in the tree.
#
# WHAT BREAKS IF NOBODY LOOKS: `starlight-versions` publishes a selector with a version that does not
# exist (404 on every link), or the other way around, an archived snapshot is left out of the selector and
# becomes unreachable while still taking up space. It matters NOW because the T3 version cut
# is exactly the operation that adds an entry to that list.
#
# STATE AT 1.0: no snapshot is published and VERSIONS is empty. The check stays so that the day a snapshot
# is cut again, a slug without a directory (or a directory without a slug) still fails here.
#
# Three answers, never two: 0 CLEAN · 1 DIRTY · 2 COULD NOT LOOK.
# Usage: check-docsite-versions.sh [--self-test]
set -uo pipefail
tmp=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${tmp:-}"' EXIT   # every exit, success or not

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)" || {
	echo "check-docsite-versions: COULD NOT CHECK — cannot resolve the root" >&2; exit 2; }
cd "$ROOT" || exit 2

MANIFEST="${OLIVARES_DOCSITE_MANIFEST:-docs-site/src/site-locales.mjs}"
CONTENT_DIR="${OLIVARES_DOCSITE_CONTENT:-docs-site/src/content/docs}"

cannot_read() { echo "check-docsite-versions: COULD NOT CHECK — $1" >&2; exit 2; }

# The slugs are DERIVED from the manifest. They are not typed: a typed list skips whatever it does not name.
# The `slug: '...'` form is read inside the VERSIONS array, bounded by its brackets, because the
# file exports more than one array and matching a bare `slug:` would pick up the neighbor's.
declared_slugs() {
	local f="$1"
	[ -f "$f" ] || return 2
	awk '
		/export const VERSIONS/ { dentro = 1 }
		dentro { print }
		dentro && /\]/ { exit }
	' "$f" | { grep -oE "slug: *'[^']+'" || true; } | sed "s/.*'\([^']*\)'.*/\1/"
}

# A snapshot directory has the shape of a version: YYYY-MM. The language folders (de, es,
# fr, ja, ru, zh) and loose pages do not, so no exclusion list is needed.
snapshot_dirs() {
	local d="$1"
	[ -d "$d" ] || return 2
	find "$d" -maxdepth 1 -mindepth 1 -type d -printf '%f\n' 2>/dev/null | { grep -E '^[0-9]{4}-[0-9]{2}$' || true; } | sort
}

check_versions() {
	local man="$1" cont="$2" decl dirs s gaps=0 n_decl=0 n_dir=0
	decl="$(declared_slugs "$man")" || cannot_read "cannot read $man"
	grep -q 'export const VERSIONS' "$man" || cannot_read "$man has no VERSIONS export; its format changed or this probe cannot measure it"
	dirs="$(snapshot_dirs "$cont")" || cannot_read "cannot read $cont"

	while IFS= read -r s; do
		[ -n "$s" ] || continue
		n_decl=$((n_decl + 1))
		if [ ! -d "$cont/$s" ]; then
			echo "  ⛔ DECLARED WITHOUT CONTENT: VERSIONS includes '$s', but $cont/$s is missing"
			gaps=$((gaps + 1))
		elif [ -z "$(find "$cont/$s" -type f -name '*.md*' -print -quit 2>/dev/null)" ]; then
			echo "  ⛔ DECLARED AND EMPTY: $cont/$s exists but contains no pages"
			gaps=$((gaps + 1))
		else
			echo "  ok '$s' declared and populated ($(find "$cont/$s" -type f -name '*.md*' 2>/dev/null | grep -c .) page(s))"
		fi
	done <<<"$decl"

	while IFS= read -r s; do
		[ -n "$s" ] || continue
		n_dir=$((n_dir + 1))
		if ! grep -qxF "$s" <<<"$decl"; then
			echo "  ⛔ UNDECLARED CONTENT: $cont/$s exists, but VERSIONS does not name it; inaccessible from the selector"
			gaps=$((gaps + 1))
		fi
	done <<<"$dirs"

	if [ "$gaps" -gt 0 ]; then
		echo "check-docsite-versions: FAIL — $gaps mismatch(es) between VERSIONS ($n_decl) and snapshots on disk ($n_dir)."
		return 1
	fi
	echo "check-docsite-versions: CLEAN — $n_decl declared version(s) and $n_dir snapshots match exactly."
	return 0
}

if [ "${1:-}" = "--self-test" ]; then
	failures=0
	ok() { printf '  ok    %-52s %s\n' "$1" "$2"; }
	fail() { printf '  FAIL  %-52s %s\n' "$1" "$2"; failures=$((failures + 1)); }

	# A fixture tree with one declared snapshot, so the derivation is proven on a non-empty list.
	tmp="$(mktemp -d "${TMPDIR:-/tmp}/cdv.XXXXXX")" || cannot_read "could not create a temporary directory"
	printf "export const VERSIONS = [{ slug: '2098-02', label: 'fixture' }]\n" > "$tmp/fixture.mjs"
	mkdir -p "$tmp/fixture_content/2098-02" && : > "$tmp/fixture_content/2098-02/x.md"

	if grep -qx '2098-02' <<<"$(declared_slugs "$tmp/fixture.mjs")"; then
		ok "slugs are derived from the manifest" "found 2098-02"
	else fail "slugs are derived from the manifest" "the known slug was not found"; fi

	if grep -qx '2098-02' <<<"$(snapshot_dirs "$tmp/fixture_content")"; then
		ok "snapshots are derived from disk" "found 2098-02"
	else fail "snapshots are derived from disk" "the known directory was not found"; fi

	if grep -qxE 'de|es|fr|ja|ru|zh' <<<"$(snapshot_dirs "$CONTENT_DIR")"; then
		fail "a language directory is not a snapshot" "a language directory was included"
	else ok "a language directory is not a snapshot" "the YYYY-MM pattern excludes it"; fi

	rc=0; check_versions "$MANIFEST" "$CONTENT_DIR" >/dev/null 2>&1 || rc=$?
	if [ "$rc" -eq 0 ]; then ok "the current tree is CLEAN" "rc=0"
	else fail "the current tree is CLEAN" "rc=$rc"; fi

	# MUTANT A — the one no gate caught: a slug declared without a directory.
	sed "s#export const VERSIONS = \[#export const VERSIONS = [{ slug: '2099-99', label: 'MUTANT' },#" \
		"$MANIFEST" > "$tmp/m.mjs"
	if grep -q '2099-99' "$tmp/m.mjs"; then
		rc=0; output="$(check_versions "$tmp/m.mjs" "$CONTENT_DIR" 2>&1)" || rc=$?
		if [ "$rc" -eq 1 ] && grep -q 'DECLARED WITHOUT CONTENT' <<<"$output"; then
			ok "MUTANT slug without directory fails" "rc=1 and names it"
		else fail "MUTANT slug without directory fails" "rc=$rc — this is the previously undetected case"; fi
	else fail "mutant A was injected" "sed made no changes"; fi

	# MUTANT B — the opposite direction: content on disk that nobody declares.
	mkdir -p "$tmp/content_dir/2098-01" && : > "$tmp/content_dir/2098-01/x.md"
	rc=0; output="$(check_versions "$MANIFEST" "$tmp/content_dir" 2>&1)" || rc=$?
	if [ "$rc" -eq 1 ] && grep -q 'UNDECLARED CONTENT' <<<"$output"; then
		ok "MUTANT undeclared snapshot fails" "rc=1 and names it"
	else fail "MUTANT undeclared snapshot fails" "rc=$rc"; fi
	rm -rf "$tmp"

	# In a SUBSHELL: `cannot_read` does `exit 2` and without the subshell it takes the self-test down with it —
	# measured, case 7 killed the previous ones without printing anything.
	rc=0; ( check_versions "/no/such.mjs" "$CONTENT_DIR" >/dev/null 2>&1 ) || rc=$?
	if [ "$rc" -eq 2 ]; then ok "an unreadable manifest returns 'could not check'" "rc=2"
	else fail "an unreadable manifest returns 'could not check'" "rc=$rc"; fi

	echo "check-docsite-versions --self-test: $((7 - failures)) passed, $failures failed"
	[ "$failures" -eq 0 ] || exit 1
	exit 0
fi

check_versions "$MANIFEST" "$CONTENT_DIR"
