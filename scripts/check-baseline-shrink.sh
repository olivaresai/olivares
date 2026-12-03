#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-baseline-shrink.sh — if a push REMOVES entries from a ratchet baseline, it must also touch something of
# what it removes. A commit that ONLY deletes lines is indistinguishable from silencing the gate.
#
# ⛔ WHY IT EXISTS, measured on 2026-08-18 and paid for with a red `main` for every contributor.
# `docs/translation-drift-baseline.txt` landed with 75 entries. A branch later committed
# «tighten the drift baseline from 75 to 35»: **ONE single file, 40 lines fewer, ZERO translations
# touched**. On integration, `main` lost 40 accepted entries and `lint:translation-drift` went red
# **on files nobody had touched**. Verified: all 40 were still drifting that same day.
#
# WHAT MAKES THIS FAILURE ESPECIALLY EXPENSIVE is WHEN it is noticed: on the branch, the gate is green — the
# baseline and the tree agree there —. It goes red **on landing**, when it already blocks everyone, and whoever
# touched it last is not the one who pays. That is why it is checked at the push and not afterwards.
#
# WHAT IT DOES NOT DO, on purpose: it does not judge whether the entry DESERVED to leave — that requires reading the subject of each
# ratchet and belongs to whoever owns it. It only requires that the commit that removes it **has touched something of what
# it removes**, which is the mechanical difference between doing the work and deleting the line.
#
# THREE ANSWERS: 0 no suspicious shrinkage · 1 lines removed without touching their subject · 2 could not look.
set -uo pipefail
LC_ALL=C
export LC_ALL

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || { echo "check-baseline-shrink: ⛔ COULD NOT CHECK: cannot load $_olivares_git_env" >&2; exit 2; }
unset _olivares_git_env

command -v git >/dev/null 2>&1 || { echo "check-baseline-shrink: ⛔ COULD NOT CHECK: git is not installed." >&2; exit 2; }
ROOT="$(git rev-parse --show-toplevel 2>/dev/null || true)"
[ -n "$ROOT" ] || { echo "check-baseline-shrink: ⛔ COULD NOT CHECK: outside a Git tree." >&2; exit 2; }
cd "$ROOT" || exit 2

TRUNK="${OLIVARES_BASELINE_TRUNK:-origin/main}"
git rev-parse --verify --quiet "$TRUNK" >/dev/null 2>&1 \
	|| { echo "check-baseline-shrink: ⛔ COULD NOT CHECK: no '$TRUNK' to compare against." >&2; exit 2; }
BASE="$(git merge-base "$TRUNK" HEAD 2>/dev/null || true)"
[ -n "$BASE" ] || { echo "check-baseline-shrink: ⛔ COULD NOT CHECK: no merge-base with $TRUNK." >&2; exit 2; }

# The WATCHED baselines are lists of paths, one per line. Listed on purpose: a new file
# is added here deliberately, and a broad `find` would drag in YAML allowlists whose format is not this one.
BASELINES="${OLIVARES_BASELINES:-docs/translation-drift-baseline.txt web/format-ratchet-baseline.txt docs/phone-home-claims-baseline.txt docs/sigpipe-booleans-baseline.txt docs/list-truncation-baseline.txt}"
# export-closure: absent-by-design docs/phone-home-claims-baseline.txt — a default watched baseline; the loop below skips one the tree does not carry, and the export withholds it
# export-closure: absent-by-design docs/sigpipe-booleans-baseline.txt — the same: skipped by the loop where absent, withheld by the export
# export-closure: absent-by-design docs/list-truncation-baseline.txt — the same: skipped by the loop where absent, withheld by the export
# export-closure: hub-only web/dto-census-baseline.txt — the console DTO census and its baseline name paid routes and types, so the export withholds both
if [ -f web/dto-census-baseline.txt ] && [ -z "${OLIVARES_BASELINES:-}" ]; then BASELINES="$BASELINES web/dto-census-baseline.txt"; fi

seen=0
findings=0
for b in $BASELINES; do
	git cat-file -e "$BASE:$b" 2>/dev/null || continue   # did not exist at the base: nothing to compare
	[ -f "$b" ] || continue
	seen=$((seen + 1))
	before="$(git show "$BASE:$b" 2>/dev/null | grep -v '^\s*#' | grep -c . || true)"
	now="$(grep -v '^\s*#' <"$b" | grep -c . || true)"
	[ "${now:-0}" -lt "${before:-0}" ] || continue

	removed="$(comm -23 \
		<(git show "$BASE:$b" 2>/dev/null | grep -v '^\s*#' | grep . | LC_ALL=C sort -u) \
		<(grep -v '^\s*#' <"$b" | grep . | LC_ALL=C sort -u) 2>/dev/null)"
	n_quit="$(printf '%s\n' "$removed" | grep -c . || true)"
	[ "${n_quit:-0}" -gt 0 ] || continue

	# Does the push touch ANYTHING of what it removes? Entries are paths relative to some root, so
	# the comparison is by SUFFIX: `de/index.mdx` matches `docs-site/src/content/docs/de/index.mdx`.
	touched="$(git diff --name-only "$BASE"...HEAD 2>/dev/null || true)"
	with_work=0
	without_work=""
	while IFS= read -r q; do
		[ -n "$q" ] || continue
		# ⛔ NO PIPE, and it is not style: `printf … | grep -q` exits **141 WHEN IT MATCHES** under
		# `pipefail` —`grep -q` closes on the first match and sends SIGPIPE to `printf`—.
		# Here that 141 took down the fast lane of ALL FIVE lanes for two hours,
		# and `lint:sigpipe-booleans` caught it, which exists for exactly this. I wrote the defect that
		# my own memory has noted down as a rule. A here-string uses the same bytes and does not create a
		# second process to signal.
		# ⛔ THE PATH, NOT THE LINE. A baseline line is not always a list of bare paths:
		# docs/sigpipe-booleans-baseline.txt carries `<count><TAB><path>`, and using the whole
		# line produced the regex `(^|/)3\tscripts/check-disk-headroom\.sh$`, which CANNOT
		# match any output of `git diff --name-only`. Consequence measured on
		# 2026-08-19: the two ratchets became MUTUALLY UNSATISFIABLE —
		# `lint:sigpipe-booleans` demands «lower the baseline in the same commit» and this gate
		# always rejected that commit, whatever it touched. And it was never seen, because
		# while nobody removes an entry `n_quit` is 0 and this block does not even run: the
		# defect only shows up at the one moment the gate is needed.
		_path="${q##*$'\t'}"
		_re="(^|/)$(printf '%s' "$_path" | sed 's/[][\.*^$+?(){}|\/]/\\&/g')$"
		_touches=0
		if grep -qE "$_re" <<<"$touched"; then
			_touches=1
		else
			# ⛔ FOURTH FORM OF THE UNSATISFIABILITY, and it is closed BEFORE it bites because the
			# header already teaches that this defect only shows up the day the gate is needed.
			# A baseline does not always list PATHS: `docs/list-truncation-baseline.txt` lists
			# FEATURE NAMES (`compliance`, `knowledge`), because its census is per feature. With
			# the suffix matching above, `(^|/)compliance$` CANNOT match
			# `web/src/features/compliance/api.ts` — no output of `git diff --name-only`
			# ends in the name of a directory. Without this branch, removing an entry would be
			# ALWAYS «no work behind it» and this gate would reject the legitimate withdrawal whatever it touched
			# , which is exactly what happened to `sigpipe-booleans` twice.
			#
			# The question the gate asks is «does the push touch anything of what it removes?», and for a
			# feature name the honest answer is: touching something INSIDE its directory. It does not
			# loosen anything — it still demands work on the withdrawn subject; it only knows how to read the
			# entry. The directory is required to EXIST so that an invented name is not accepted.
			# ⛔ SCOPED TO THE BASELINE THAT NEEDS IT, and it is not zeal: the loop walks FIVE
			# baselines and without this `case "$b"` any bare entry of another one acquired
			# feature semantics merely by carrying no slash. Today there is no collision,
			# but the parser accepted the dangerous state. The `sol max` cross-check
			# of 2026-08-27 named it (finding E).
			#
			# And the CLOSED GRAMMAR for the same reason: the escaping above already covers the ERE
			# syntax, but a name that does not match this is not one of our feature directories
			# and has no business building a pattern. Two layers, the cheap one first.
			#
			# ⛔ IN A SEPARATE VARIABLE, and this slip almost got in: `_path` is REUSED further
			# down to name the entry in `without_work`. Emptying it here would have left the
			# report of the other four baselines with a blank line where the
			# name goes — an invisible permissiveness, which is exactly what this header fights.
			# web/dto-census-baseline.txt names a FEATURE in its second field (`decl<TAB><feature><TAB><type>`,
			# `call<TAB><feature><TAB>...`); its last field is a type name, never a path (review of PR 6205).
			_name=""
			case "$b" in
			*list-truncation-baseline.txt) _name="$_path" ;;
			*dto-census-baseline.txt) _name="$(cut -f2 <<<"$q")" ;;
			esac
			case "$_name" in
			'' | */* | *[!a-z0-9-]* | -*) ;;
			*)
				# A census entry outside a feature names its top directory of web/src (`lib`, `app`).
				_dir=""
				if [ -d "web/src/features/$_name" ]; then
					_dir="web/src/features/$_name"
				elif [ -d "web/src/$_name" ] && case "$b" in *dto-census-baseline.txt) true ;; *) false ;; esac; then
					_dir="web/src/$_name"
				fi
				if [ -n "$_dir" ]; then
					_dir_re="(^|/)$(printf '%s' "$_dir" | sed 's/[][\.*^$+?(){}|\/]/\\&/g')/"
					# Here-string, not a pipe: `grep -q` exits 141 WHEN IT MATCHES behind a pipe.
					if grep -qE "$_dir_re" <<<"$touched"; then _touches=1; fi
				fi
				;;
			esac
		fi
		if [ "$_touches" = "1" ]; then
			with_work=$((with_work + 1))
		else
			without_work="${without_work}${_path}
"
		fi
	done <<EOF_Q
$removed
EOF_Q

	echo "check-baseline-shrink: $b · before=$before now=$now · removed=$n_quit · related changes in push=$with_work"
	# The verdict does NOT change: this gate demands, by the design declared in its header, that the
	# commit touch SOMETHING of what it removes, not everything. But until today the entries WITHOUT work
	# behind them were not named, so a commit with a legitimate withdrawal could drag along
	# others without anyone seeing it. A chosen permissiveness can be defended; an invisible one
	# is suffered. They are named; whoever reads decides.
	if [ -n "$without_work" ] && [ "$with_work" -gt 0 ]; then
		echo "  note: $b loses entry/entries whose subjects this push does not change (allowed, but reported):"
		printf '%s' "$without_work" | sed 's/^/    /'
	fi
	# ── THIRD FORM of the unsatisfiability, measured on 2026-08-20 ───────────────
	# An entry also disappears when the DETECTOR that produced it is fixed, and
	# then the push does NOT touch the listed path: it touches the checker. Real case: the pattern of
	# `check-sigpipe-booleans.sh` counted a logical OR `grep -q A || grep -q B` as if it
	# were a pipe, because of its SECOND bar. When it was anchored,
	# `scripts/check-screenshot-coverage.sh` left the baseline — a file that
	# never had a pipe and whose own comment already said «HERE-STRING, NO
	# PIPE». `lint:sigpipe-booleans` demanded lowering the baseline in the same commit and this
	# gate rejected it: the two ratchets, again, mutually unsatisfiable.
	#
	# The rule that resolves it without opening a hole: if the push touches the CHECKER that
	# produces that baseline, the withdrawal has work behind it — just in another
	# file. It is derived from the naming convention
	# (`docs/<x>-baseline.txt` ⇒ `scripts/check-<x>.sh`) and **is said out loud**, with
	# the checker named, because an invisible permissiveness is suffered.
	if [ "$with_work" -eq 0 ]; then
		_stem="$(basename "$b")"; _stem="${_stem%-baseline.txt}"; _stem="${_stem%.txt}"
		_stem="${_stem%-baseline}"
		_checker="scripts/check-${_stem}.sh"
		if [ -f "$_checker" ] && grep -qE "(^|/)$(printf '%s' "$_checker" | sed 's/[][\.*^$+?(){}|\/]/\\&/g')$" <<<"$touched"; then
			echo "check-baseline-shrink: $b loses $n_quit entry/entries and the push does not change their paths,"
			echo "  but it does change their producer: $_checker. Removing a finding because its detector"
			echo "  no longer reports a false positive is backed by a change in another file. Accepted and reported."
			continue
		fi
	fi
	if [ "$with_work" -eq 0 ]; then
		findings=$((findings + 1))
		echo "check-baseline-shrink: ⛔ $b LOSES $n_quit entry/entries and the push CHANGES NONE of their subjects." >&2
		printf '%s\n' "$removed" | head -8 | sed 's/^/      /' >&2
		echo "  Deleting baseline entries without related changes is indistinguishable from silencing the check." >&2
		echo "  The branch passes, but the check fails after merging to main and blocks" >&2
		echo "  every contributor, rather than just the author of this change." >&2
		echo "  fix: make the changes that justify removing these entries, or keep them." >&2
	fi
done

if [ "$seen" -eq 0 ]; then
	echo "check-baseline-shrink: none of the monitored baselines exists at the comparison base; nothing to check."
	exit 0
fi
[ "$findings" -eq 0 ] || exit 1
echo "check-baseline-shrink: OK — $seen monitored baseline(s), none reduced without related changes."
exit 0
