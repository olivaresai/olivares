#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-prep-gate-impact.sh — which PREPARATION gates would a branch turn red when it lands?
#
# WHY THIS IS A SCRIPT AND NOT A LIST. On 2026-08-21 the maintainer measured that 32 of the 56
# open PRs redden a prep gate — the real bottleneck of the queue, ahead of merge conflicts — and
# closed the message with the only instruction that survives: «re-derive this list against the
# main of the day before each landing, NEVER against this message, which also expires». A list
# of PR numbers is stale the moment a lot lands. The measurement is not.
#
# THE METHOD IS EXECUTION, NOT PATTERN MATCHING, and the difference is the whole point: of the
# 33 PRs that TOUCH a watched file, 32 actually fire the assertion. Touching is not tripping.
# Publishing 33 would have inflated the problem with a method that cannot tell the two apart.
#
# AND EVERY VERDICT CARRIES ITS BASELINE. For each gate we first run it against pristine
# origin/main. Without that, "your branch reddens 4 gates" could just mean "4 gates are broken
# today". A gate already red on main is reported as its OWN problem, not the branch's.
#
# THREE ANSWERS: 0 nothing trips / 1 at least one gate trips / 2 CANNOT LOOK. Never two: a
# derivation that found nothing is not "clean".
set -uo pipefail
export LC_ALL=C

# ⛔ GIT ENVIRONMENT ISOLATION, AND IT IS NOT CEREMONY: this script pairs `mktemp -d` with `git`.
# An inherited `GIT_DIR` OVERRIDES THE DIRECTORY, so a poisoned environment would make the
# mirror and its `git checkout`/`git clean` land in the wrong repository — the caller's own,
# with their work inside. `lint:git-env` flagged it on the first push of this file, which
# is exactly what that ratchet exists for.
#
# Fail-closed: a sanitizer that cannot be loaded is «could not isolate», never «it was not needed».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "check-prep-gate-impact: FATAL: cannot load $_olivares_git_env (Git environment isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
REF="${1:-HEAD}"
BASE_REF="${OLIVARES_PREP_BASE:-origin/main}"
# Floors. A derivation that silently returns nothing would report "clean" over every branch,
# which is the false green this script exists to prevent. Both are deliberately below today's
# counts (54 gates, ~170 paths) so growth does not trip them and shrinkage does.
MIN_GATES="${OLIVARES_PREP_MIN_GATES:-20}"
MIN_PATHS="${OLIVARES_PREP_MIN_PATHS:-50}"

cannot_look() { printf 'check-prep-gate-impact: CANNOT LOOK — %s\n' "$*" >&2; exit 2; }

command -v git >/dev/null 2>&1 || cannot_look "git is not on PATH."
cd "$ROOT" || cannot_look "cannot enter the repository root $ROOT."

git rev-parse --verify -q "$REF" >/dev/null || cannot_look "the ref $REF does not resolve."
git rev-parse --verify -q "$BASE_REF" >/dev/null || cannot_look "the base $BASE_REF does not resolve (fetch first)."
BASE="$(git merge-base "$BASE_REF" "$REF" 2>/dev/null)" || cannot_look "no merge base between $BASE_REF and $REF."
[ -n "$BASE" ] || cannot_look "the merge base came back empty."

CHANGED="$(git diff --name-only "$BASE".."$REF" 2>/dev/null)" || cannot_look "cannot diff $BASE..$REF."

# ── THE GUARDIANS AND WHAT THEY WATCH ──────────────────────────────────────────────────
# They all declare their paths with the SAME form, `VAR="${ENV:-path}"`, and that is where the first
# derivation of the fleet fell short: it used `[A-Z]*` for the name of the environment variable
# and several carry DIGITS (`OLIVARES_ALC01S3_WIRE`), so 14 of 15 was not a count, it was a
# floor. Here the name admits `[A-Za-z0-9_]`.
#
# The value that starts with `$(` is discarded: that is `ROOT`, the repo root, not a watched
# file.
GATES="$(ls scripts/check-*-prep.sh 2>/dev/null)"
NGATES="$(printf '%s\n' "$GATES" | grep -c . || true)"
[ "${NGATES:-0}" -ge "$MIN_GATES" ] ||
	cannot_look "only ${NGATES:-0} prep gates found under scripts/ (floor is $MIN_GATES)."

TMP="$(mktemp -d "${TMPDIR:-/tmp}/prepimpact.XXXXXX")" || cannot_look "cannot create a scratch directory."
MIRROR="$TMP/mirror"
cleanup() {
	[ -n "${MIRROR:-}" ] && [ -d "$MIRROR" ] && git worktree remove --force "$MIRROR" >/dev/null 2>&1
	[ -n "${TMP:-}" ] && rm -rf -- "$TMP"
}
trap cleanup EXIT INT TERM

PATHS_TOTAL=0
: > "$TMP/pairs"   # <gate>\t<path>
while IFS= read -r g; do
	[ -n "$g" ] || continue
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		case "$path" in '$('*) continue ;; esac
		PATHS_TOTAL=$((PATHS_TOTAL + 1))
		printf '%s\t%s\n' "$g" "$path" >> "$TMP/pairs"
	done <<-EOF
		$(sed -nE 's/^[A-Z][A-Z0-9_]*="\$\{[A-Za-z0-9_]+:-(.*)\}"[[:space:]]*$/\1/p' "$g")
	EOF
done <<EOF
$GATES
EOF

[ "$PATHS_TOTAL" -ge "$MIN_PATHS" ] ||
	cannot_look "derived only $PATHS_TOTAL watched paths from $NGATES gates (floor is $MIN_PATHS): the intersection would match nothing."

# ── THE INTERSECTION ───────────────────────────────────────────────────────────────────────────
printf '%s\n' "$CHANGED" | sort -u > "$TMP/changed"
: > "$TMP/affected"
while IFS="$(printf '\t')" read -r g path; do
	grep -qxF "$path" "$TMP/changed" && printf '%s\t%s\n' "$g" "$path" >> "$TMP/affected"
done < "$TMP/pairs"

if [ ! -s "$TMP/affected" ]; then
	printf 'check-prep-gate-impact: CLEAN — %s touches none of the %d paths watched by %d prep gates.\n' \
		"$REF" "$PATHS_TOTAL" "$NGATES"
	exit 0
fi

# ── EXECUTE, IN A MIRROR, NEVER IN THE CALLER'S TREE ──────────────────────────────────────
# The mirror is created at `origin/main` and DETACHED on purpose: creating a branch in a clone that
# several worktrees share took down a 45-minute push of another one because of the row `host repo
# untouched`, and this tool cannot pay that toll every time someone runs it.
git worktree add --detach "$MIRROR" "$BASE_REF" >/dev/null 2>&1 ||
	cannot_look "cannot create the scratch worktree at $MIRROR."

TRIPS=0; TOUCHES=0; BROKEN=0
GATES_SEEN="$(cut -f1 "$TMP/affected" | sort -u)"
while IFS= read -r g; do
	[ -n "$g" ] || continue
	gate_name="$(basename "$g" .sh)"
	paths="$(awk -F'\t' -v G="$g" '$1==G{print $2}' "$TMP/affected")"

	( cd "$MIRROR" && bash "$g" ) >/dev/null 2>&1; base_rc=$?
	if [ "$base_rc" -ne 0 ]; then
		printf 'stale %-46s already rc=%s on %s — its own problem, not %s\n' "$gate_name" "$base_rc" "$BASE_REF" "$REF"
		BROKEN=$((BROKEN + 1))
		continue
	fi

	failed=0
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		mkdir -p "$MIRROR/$(dirname "$path")" 2>/dev/null
		if git show "$REF:$path" > "$MIRROR/$path" 2>/dev/null; then :; else failed=1; fi
	done <<-EOF
		$paths
	EOF
	[ "$failed" -eq 0 ] || cannot_look "cannot read a blob of $REF for $gate_name."

	( cd "$MIRROR" && bash "$g" ) >"$TMP/out" 2>&1; my_rc=$?

	# ⛔ RESTORING IS NOT `git checkout -- .`, AND THIS DEFECT ALMOST PUBLISHED A FALSE FINDING.
	# A blob of the branch can CREATE a file that `main` does not have; `checkout` restores the
	# tracked ones and leaves the new one there. With the mirror contaminated, the BASELINE of the next
	# guardian comes out red and this script declares it «already red on main» — that is, it blames the tree
	# for the dirt that it itself left. Measured: two guardians came out «stale» and, run in
	# a clean mirror, gave CLEAN.
	( cd "$MIRROR" && git checkout -q -- . && git clean -fdq ) 2>/dev/null
	dirty="$( cd "$MIRROR" && git status --porcelain 2>/dev/null | grep -c . || true )"
	[ "${dirty:-1}" -eq 0 ] ||
		cannot_look "the mirror is still dirty after restoring $gate_name ($dirty entries): every later baseline would be measured against contamination."

	if [ "$my_rc" -ne 0 ]; then
		printf 'TRIP  %-46s rc=%s  %s\n' "$gate_name" "$my_rc" "$(printf '%s' "$paths" | tr '\n' ' ')"
		sed -n '1,3p' "$TMP/out" | sed 's/^/        /'
		TRIPS=$((TRIPS + 1))
	else
		printf 'touch %-46s green with your blobs in place\n' "$gate_name"
		TOUCHES=$((TOUCHES + 1))
	fi
done <<EOF
$GATES_SEEN
EOF

printf '\ncheck-prep-gate-impact: %s vs %s — %d would TRIP, %d touch-only, %d already red on %s\n' \
	"$REF" "$BASE_REF" "$TRIPS" "$TOUCHES" "$BROKEN" "$BASE_REF"
[ "$TRIPS" -eq 0 ] || exit 1
exit 0
