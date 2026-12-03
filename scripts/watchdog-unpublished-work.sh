#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# watchdog-unpublished-work.sh — a repository gate, the companion to check-unpublished-work.sh.
# This is a watchdog, not a push gate. lint:unpublished-work was introduced and retired
# on 2026-08-10 after two workers measured the problem over four hours: branches
# belong to a clone shared by three containers and many sessions, but a push belongs
# to one. Blocking it charged the pusher for another session's unresolved work.
# One worker published feature mid-work to reduce the count, but the live session
# kept committing and it rose again. With many active sessions it cannot reach zero;
# a guard whose only remedy is --no-verify defeats its own policy.
# The hook says a watchdog should wake the owner without blocking others. Never block.
#
# Age makes the census actionable: some unpublished work always exists while sessions
# work. Under 45 minutes is normal in-flight work, with no notification; 45 minutes
# to four hours merits an owner reminder; over four hours risks forgotten work (nine
# reports on 2026-08-12). Attribute owners by worktree: all three workers share the
# same noreply signing identity, so commit author cannot distinguish them.
# Exit: 0 no forgotten work · 1 forgotten work · 2 could not check. Without known
# remotes, every commit would look unpublished; do not report that as a finding.
set -euo pipefail

ROOT_DIR="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || echo "")}"
[ -n "$ROOT_DIR" ] || { echo "watchdog-unpublished-work: ⛔ COULD NOT LOOK: not inside a repository." >&2; exit 2; }
cd "$ROOT_DIR" || { echo "watchdog-unpublished-work: ⛔ COULD NOT LOOK: cannot enter '$ROOT_DIR'." >&2; exit 2; }

STALE="${OLIVARES_WATCHDOG_STALE_SECS:-2700}"      # 45 min
FORGOTTEN_SECS="${OLIVARES_WATCHDOG_FORGOTTEN_SECS:-14400}" # 4 h
case "$STALE$FORGOTTEN_SECS" in *[!0-9]*) echo "watchdog-unpublished-work: ⛔ COULD NOT LOOK: thresholds are not numeric." >&2; exit 2;; esac
if [ "$FORGOTTEN_SECS" -le "$STALE" ]; then
	# A forgotten threshold below the warning one would make the intermediate band unreachable and the
	# watchdog would shout about everything. It is corrected and REPORTED, as the mutex does with WAIT/STALE.
	echo "watchdog-unpublished-work: ⚠ FORGOTTEN ($FORGOTTEN_SECS) <= STALE ($STALE); using FORGOTTEN=$((STALE + 3600))." >&2
	FORGOTTEN_SECS=$((STALE + 3600))
fi

if [ "${OLIVARES_WATCHDOG_NO_FETCH:-0}" != "1" ]; then
	# ⛔ `--prune` IS NOT OPTIONAL, and without it this watchdog has a MEASURED FALSE GREEN.
	#
	# Backup is decided with `rev-list HEAD --not --remotes`, which reads LOCAL tracking refs.
	# When a branch is deleted on the server —the normal case when merging a PR— the ref
	# `origin/<branch>` SURVIVES here, and its commits still count as «backed up» even though the
	# server no longer has them. Reproduced on 2026-08-21 in a four-command fixture: branch
	# published, deleted on the remote, `ls-remote` without the SHA ⇒ unrecoverable, and `--not --remotes`
	# answering ZERO UNPUBLISHED. It is exactly the class this watchdog exists to warn about,
	# and it was the only one it could not see.
	#
	# ⚠ And it is NOT the `prune` that this repository forbids. That one is `git prune`/`git gc`, which deletes
	# OBJECTS and would take other people's in-flight work with it (417 commits on 2026-08-20).
	# `git fetch --prune` deletes only dead TRACKING REFS: no object disappears, and the
	# `gc.log` brake still prevents automatic collection. The effect is that MORE
	# warnings appear, never fewer — it fails toward the noisy side, which is the only acceptable one in a warning.
	git fetch -q --prune origin 2>/dev/null || true
fi
n_rem="$(git for-each-ref --format='%(refname)' refs/remotes/ 2>/dev/null | grep -c . || true)"
if [ "${n_rem:-0}" -eq 0 ]; then
	echo "watchdog-unpublished-work: ⛔ COULD NOT LOOK: no known remote refs." >&2
	echo "                           That would mark EVERYTHING as unpublished, making the warning meaningless." >&2
	exit 2
fi

now="$(date +%s)"
forgotten=0; warnings=0; in_flight=0
echo "watchdog-unpublished-work: $n_rem known remote ref(s) — the probe can measure."

while IFS= read -r d; do
	[ -d "$d" ] || continue
	h="$(git -C "$d" rev-parse HEAD 2>/dev/null)" || continue
	n="$(git -C "$d" rev-list --count HEAD --not --remotes 2>/dev/null)" || continue
	[ "${n:-0}" -gt 0 ] || continue
	branch="$(git -C "$d" symbolic-ref --short -q HEAD 2>/dev/null || echo '(detached HEAD)')"
	# The OLDEST unpublished commit sets the age: the tip may be a minute old
	# and sit on top of yesterday's work, and it is that work that gets lost.
	oldest="$(git -C "$d" rev-list HEAD --not --remotes 2>/dev/null | tail -1)"
	[ -n "$oldest" ] || continue
	ct="$(git -C "$d" show -s --format=%ct "$oldest" 2>/dev/null)" || continue
	age=$(( now - ct )); [ "$age" -ge 0 ] || age=0
	hm="$((age / 3600))h$(( (age % 3600) / 60 ))m"
	# ⛔ SECOND SIGNAL, and I learned it on the FIRST run of this: «it is in no remote»
	# is reachability by SHA, and it is NOT «it is not published». The first FORGOTTEN this
	# watchdog found —373 h in /workspace/.s525-board4— had its 44 lines WHOLE in `main`,
	# published by another route (rebase or cherry-pick change the SHA and leave it orphaned).
	# Warning about a loss that does not exist wastes the warning, which is exactly how a watchdog dies.
	#
	# `git cherry` compares by patch-id and marks with `-` what is already upstream. It is only used to
	# LOWER: if it says it is applied, we say so; if it says no, the alarm is NOT raised, because
	# a patch-id changes when a conflict is resolved and this project already measured that `git cherry`
	# counts already-done work as pending. A signal that can only remove noise cannot
	# introduce a false negative.
	equiv=""
	if up="$(git -C "$d" rev-parse --verify -q origin/main 2>/dev/null)" && [ -n "$up" ]; then
		applied="$(git -C "$d" cherry origin/main HEAD 2>/dev/null | grep -c '^-' || true)"
		[ "${applied:-0}" -gt 0 ] && equiv="  [${applied}/${n} already applied upstream by content]"
	fi
	if   [ "$age" -ge "$FORGOTTEN_SECS" ]; then
		printf '  ⛔ FORGOTTEN   %-34s %2d commit(s), oldest: %-8s ago %s%s\n' "$branch" "$n" "$hm" "$d" "$equiv"
		forgotten=$((forgotten + 1))
	elif [ "$age" -ge "$STALE" ]; then
		printf '  ⚠  UNPUBLISHED  %-33s %2d commit(s), oldest: %-8s ago %s%s\n' "$branch" "$n" "$hm" "$d" "$equiv"
		warnings=$((warnings + 1))
	else
		in_flight=$((in_flight + 1))
	fi
done < <(git worktree list --porcelain 2>/dev/null | awk '/^worktree /{print $2}')

echo "watchdog-unpublished-work: forgotten=$forgotten warnings=$warnings in-progress=$in_flight"
if [ "$forgotten" -gt 0 ]; then
	echo "watchdog-unpublished-work: ⛔ $forgotten unpublished for more than $((FORGOTTEN_SECS / 3600)) h." >&2
	echo "                           This does NOT block anyone: publish from THAT worktree." >&2
	exit 1
fi
echo "watchdog-unpublished-work: ✔ nothing forgotten."
exit 0
