#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# report-prep-gate-pins.sh — which open PRs would turn a preparation gate RED on landing.
#
# ⛔ WHY THIS FILE EXISTS AND NOT A MESSAGE WITH THE LIST.
# On 2026-08-21 it was measured that 32 of 56 open PRs turn a `check-*-prep.sh` red on landing, and
# it was published in the mailboxes. **That list expires with every landing**, and not slowly: a batch can
# bring A FIX AND THE GATE THAT FORBIDS IT AT THE SAME TIME — it happened that very day and left `main` red with
# a gate that DID NOT EXIST when it was measured. A ruling against yesterday's message rules on a
# tree that is no longer there. ⇒ the list is RE-DERIVED when you sit down to use it; that is why this is a script.
#
# ⛔ AND IT IS MEASURED BY EXECUTING, NOT BY READING. That a PR TOUCHES the file a gate watches does not mean it
# TRIGGERS its assertion: of 33 that touched it, 32 triggered. The measurement puts the PR's blob at its
# path (`git checkout <ref> -- <path>`), RUNS the gate and restores. Without that, this would be a `grep` with
# airs.
#
# ⛔ THREE PROBE DEFECTS THAT THIS SCRIPT AVOIDS ON PURPOSE, and all three were paid for that day:
#
#   1. THE CLASS OF THE VARIABLE NAME INCLUDES DIGITS. Paths are derived from assignments
#      `VAR="${OLIVARES_...:-<path>}"`, and with `[A-Z_]+` every variable such as
#      `OLIVARES_ALC01S3_WIRE` is lost. With that short class the block showed as 15 PRs; with
#      `[A-Z0-9_]+` it is 32. **A floor published as a count.**
#   2. THERE ARE TWO POLARITIES AND ADDING THEM INFLATES. The same scripts carry `fail "… lost …"` —which fires
#      when something is REMOVED— next to `fail "… landed — this HOLD lote does not apply …"`, which fires when
#      something LANDS. **Only the second blocks a landing.** Counting both gave 31.
#   3. WITHOUT A BASELINE, «N reds» means nothing. If a gate is already red on the clean tree,
#      its red with the PR applied does not implicate the PR. The baseline is ALWAYS measured and printed.
#
# ⚠ WHAT THIS REPORT CANNOT SEE, said here and not in a footnote: each watched path is
# tested ISOLATED, not the whole merged tree. A PR may bring in its own batch the correction of
# the gate's premise. What is claimed is **«it would turn red if it lands as is»**, never «it is
# impossible to land». Whoever plans with this plans with a range, not a ceiling.
#
# EXITS: 0 = no PR pinned · 1 = some PRs are pinned · 2 = COULD NOT LOOK.
# The third is not cosmetic: without `gh`, without a network or with a broken baseline, «zero pinned» would be a
# false green over the biggest bottleneck in the queue.
#
# USAGE
#   scripts/report-prep-gate-pins.sh              # all open PRs
#   scripts/report-prep-gate-pins.sh 995 1023     # only those
#   OLIVARES_PINS_NO_NET=1 …                      # only the gate census and the baseline
set -euo pipefail
export LC_ALL=C
export GIT_OPTIONAL_LOCKS=0

ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
cd "$ROOT" || { echo "report-prep-gate-pins: ⛔ COULD NOT LOOK: the root is inaccessible." >&2; exit 2; }

cannot_check() { printf 'report-prep-gate-pins: ⛔ COULD NOT LOOK: %s\n' "$1" >&2; exit 2; }

command -v git >/dev/null 2>&1 || cannot_check "git is unavailable"
git rev-parse --git-dir >/dev/null 2>&1 || cannot_check "this is not a Git repository"

# ── PHASE 1 — derived census. No hand-written lists: they age toward the blind side.
declare -a GATE_FILE=() GATE_NAME=() GATE_PATH=()
n_prep=0; n_frozen=0; n_block=0
for f in scripts/check-*-prep.sh; do
	[ -f "$f" ] || continue
	n_prep=$((n_prep + 1))
	grep -qE 'does not apply|not landed|lost HOLD|must stay' "$f" 2>/dev/null || continue
	n_frozen=$((n_frozen + 1))
	# POLARITY: only «must not have landed» can block a landing.
	grep -qE 'does not apply' "$f" 2>/dev/null || continue
	# PATHS: the class INCLUDES DIGITS. Without them this measures half and does not complain.
	paths=$(grep -oE '^[A-Z0-9_]+="[$][{][A-Z0-9_]+:-[^"}]+[}]"' "$f" 2>/dev/null |
		sed -E 's/.*:-//; s/[}]"$//' | grep -E '\.(go|ts|tsx|sql)$' || true)
	[ -n "$paths" ] || continue
	n_block=$((n_block + 1))
	gate_name=$(basename "$f" .sh)
	while IFS= read -r r; do
		[ -n "$r" ] || continue
		GATE_FILE+=("$f"); GATE_NAME+=("${gate_name#check-}"); GATE_PATH+=("$r")
	done <<<"$paths"
done

[ "$n_prep" -gt 0 ] || cannot_check "no scripts/check-*-prep.sh found — the census cannot be empty"
[ "${#GATE_FILE[@]}" -gt 0 ] && : || cannot_check "no gates remain after filtering: the derivation is broken, not the tree"

printf 'report-prep-gate-pins: %s *-prep script(s) · %s with frozen assertions · %s anchor CODE with MUST-NOT-LAND\n' \
	"$n_prep" "$n_frozen" "$n_block"
printf '                       %s gate→watched-path pair(s)\n' "${#GATE_FILE[@]}"

# ── PHASE 2 — baseline. A gate that is already red cannot accuse anyone.
declare -A BASE_RED=()
base_red=0
i=0
while [ "$i" -lt "${#GATE_FILE[@]}" ]; do
	f="${GATE_FILE[$i]}"
	if [ -z "${BASE_RED[$f]+x}" ]; then
		if timeout 120 bash "$f" >/dev/null 2>&1; then BASE_RED["$f"]=0; else
			BASE_RED["$f"]=1; base_red=$((base_red + 1))
			printf '  ⛔ ALREADY FAILING on the clean tree: %s — failure with a PR applied does NOT implicate that PR\n' "${GATE_NAME[$i]}"
		fi
	fi
	i=$((i + 1))
done
printf 'report-prep-gate-pins: baseline — %s failing gate(s) on the current tree\n' "$base_red"

if [ "${OLIVARES_PINS_NO_NET:-0}" = "1" ]; then
	echo "report-prep-gate-pins: OLIVARES_PINS_NO_NET=1 — census and baseline only; the queue is not queried."
	exit 0
fi

# ── PHASE 3 — which PR pins which gate. It is MEASURED, not inferred.
if [ "$#" -gt 0 ]; then
	PRS=("$@")
else
	command -v gh >/dev/null 2>&1 || cannot_check "gh is unavailable and no PR was passed as an argument"
	mapfile -t PRS < <(gh pr list --state open --limit 300 --json number --jq '.[].number' 2>/dev/null || true)
	[ "${#PRS[@]}" -gt 0 ] || cannot_check "gh returned no open PRs — an empty queue cannot be distinguished from a failed query"
fi
printf 'report-prep-gate-pins: %s PR(s) to measure\n\n' "${#PRS[@]}"

dirty=$(git status --porcelain | grep -c . || true)
[ "${dirty:-0}" -eq 0 ] || cannot_check "the working tree is NOT clean ($dirty entry/entries): this measurement WRITES and restores files, so it cannot run over uncommitted work"

pinned=0
for n in "${PRS[@]}"; do
	case "$n" in '' | *[!0-9]*) continue ;; esac
	ref="refs/remotes/pins/pr$n"
	git fetch -q origin "+refs/pull/$n/head:$ref" 2>/dev/null || continue
	touched=$(git diff --name-only "HEAD...$ref" 2>/dev/null || true)
	[ -n "$touched" ] || continue
	hits=""
	i=0
	while [ "$i" -lt "${#GATE_FILE[@]}" ]; do
		f="${GATE_FILE[$i]}"; g="${GATE_NAME[$i]}"; r="${GATE_PATH[$i]}"
		i=$((i + 1))
		[ "${BASE_RED[$f]:-0}" -eq 0 ] || continue
		# No pipe to close: `producer | grep -q` returns 141 WHEN IT MATCHES under
		# `pipefail` (SIGPIPE to the producer), and the `||` reads it as «not there». Process
		# substitution is the form that check-sigpipe-booleans.sh itself documents.
		grep -qxF -- "$r" <(printf '%s\n' "$touched") || continue
		git checkout -q "$ref" -- "$r" 2>/dev/null || continue
		timeout 120 bash "$f" >/dev/null 2>&1 || hits="$hits ${g%-prep}"
		# ALWAYS RESTORE, in both forms: if the path does not exist in HEAD, `checkout` does not
		# delete it — the PR ADDS it, and leaving it there contaminates the next PR's measurement.
		if git cat-file -e "HEAD:$r" 2>/dev/null; then
			git checkout -q HEAD -- "$r" 2>/dev/null || true
		else
			git rm -q --cached --force -- "$r" >/dev/null 2>&1 || true
			rm -f -- "$r" 2>/dev/null || true
		fi
	done
	if [ -n "$hits" ]; then
		pinned=$((pinned + 1))
		printf '  PINNED   #%-6s → %s\n' "$n" "$(printf '%s' "$hits" | tr ' ' '\n' | grep . | sort -u | tr '\n' ' ')"
	fi
done

leftover=$(git status --porcelain | grep -c . || true)
[ "${leftover:-0}" -eq 0 ] || cannot_check "the measurement left $leftover entry/entries in the tree: restoration failed and the verdict is unreliable"

printf '\nreport-prep-gate-pins: %s of %s PR(s) would fail a gate if landed AS IS.\n' "$pinned" "${#PRS[@]}"
echo "                       Measured by EXECUTION with each path ISOLATED: a PR may include a correction to"
echo "                       the gate premise in the same batch. This is a range, not an upper bound."
[ "$pinned" -eq 0 ]
