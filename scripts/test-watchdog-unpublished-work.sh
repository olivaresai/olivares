#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# Battery for watchdog-unpublished-work.sh. Real fixtures, not simulations.
#
# ⛔ THE SANDBOX GUARD IS CALLED FROM THE MAIN SHELL AND REQUIRES THE PATH TO HANG UNDER $TMP.
# It is not ceremony: on 2026-08-17 a battery of mine ran `git add -A` and `git commit` INSIDE the
# repository and truncated README.md to 3 bytes. The first guard was decorative because the `exit`
# lived inside a `$( )`, where it only kills the subshell. And `cd ""` EXITS 0 without changing
# directory, so a fixture with an empty path works wherever you happen to be. Both things, here, together.
set -euo pipefail

# ⛔ GIT ENVIRONMENT ISOLATION. Git EXPORTS `GIT_DIR` to hooks from every LINKED worktree
# —that is, from any parallel session— and `GIT_DIR` OVERRIDES `-C`: unsanitized, the throwaway
# repositories this battery builds are the LIVE repository of whoever invokes it.
# MEASURED on 2026-08-30 against a throwaway target repository, with this very file and without
# this line: the target received COMMITS. It fails closed: being unable to isolate means «could not check».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
olivares_git_env_isolate

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SCRIPT="$ROOT_DIR/scripts/watchdog-unpublished-work.sh"
TMP="$(mktemp -d "${TMPDIR:-/tmp}/watchdog-bat.XXXXXX")"
trap 'rm -rf "$TMP"' EXIT

passed=0; failed=0
sandbox() { # INVOKED in the main shell: an exit here kills the battery, which is what we want
	case "$1" in
		"") echo "⛔ EMPTY fixture path — 'cd \"\"' returns 0 and would operate in the repository." >&2; exit 2;;
		"$TMP"/*) : ;;
		*) echo "⛔ fixture OUTSIDE the sandbox: '$1' is not under '$TMP'." >&2; exit 2;;
	esac
	[ -d "$1" ] || { echo "⛔ nonexistent fixture: '$1'." >&2; exit 2; }
}

check_case() { # name · expected rc · expected pattern (empty = not checked) · dir
	local n="$1" rc_want="$2" pat="$3" d="$4"; shift 4
	sandbox "$d"
	local out rc
	# `env` IN FRONT: without it, "$@" puts `VAR=value` in COMMAND position and exits 127
	# «command not found» — which the battery read as a failure of the script and not its own.
	out="$(cd "$d" && env OLIVARES_WATCHDOG_NO_FETCH=1 "$@" bash "$SCRIPT" 2>&1)" && rc=0 || rc=$?
	local ok=1
	[ "$rc" = "$rc_want" ] || ok=0
	# ⛔ HERE-STRING, NOT A PIPE. `printf … | grep -q` returns **141 ON SUCCESS** under `pipefail`:
	# grep finds, closes its input and printf dies of SIGPIPE. It already cost me two hours of
	# red lane on 2026-08-17 and I repeated it TODAY in the two batteries I wrote, blocking the
	# push until `lint:sigpipe-booleans` named it.
	if [ -n "$pat" ] && ! grep -q -- "$pat" <<<"$out"; then ok=0; fi
	if [ "$ok" = 1 ]; then printf '  ok   %-52s rc=%s\n' "$n" "$rc"; passed=$((passed+1))
	else printf '  FAIL  %-51s rc=%s (expected %s) pat=%s\n' "$n" "$rc" "$rc_want" "${pat:-<none>}"
	     printf '%s\n' "$out" | sed 's/^/        /' | head -6; failed=$((failed+1)); fi
}

new_repo() { # $1 = name; leaves a repo with a bare remote and one published commit
	local d="$TMP/$1"
	mkdir -p "$d.remote" "$d"
	git init -q --bare "$d.remote"
	git init -q -b main "$d"
	git -C "$d" config user.name t; git -C "$d" config user.email t@t
	git -C "$d" config commit.gpgsign false
	echo base > "$d/f"; git -C "$d" add f; git -C "$d" commit -qm base
	git -C "$d" remote add origin "$d.remote"; git -C "$d" push -q origin main
	git -C "$d" fetch -q origin
	printf '%s' "$d"
}

commit_aged() { # $1 dir · $2 age in seconds · $3 text
	# ⛔ `@epoch +0000` FORMAT ON PURPOSE. An ISO timestamp WITHOUT a zone is read by git in LOCAL time, and
	# this container runs on Europe/Madrid: the "1 minute ago" fixture came out 2h1m old and the
	# battery accused the script of misclassifying. The offset was in the fixture, not in what was measured.
	local date_str="@$(( $(date +%s) - $2 )) +0000"
	echo "$3" >> "$1/f"; git -C "$1" add f
	GIT_AUTHOR_DATE="$date_str" GIT_COMMITTER_DATE="$date_str" git -C "$1" commit -qm "$3"
}

echo "watchdog-unpublished-work: test suite"

d="$(new_repo clean)"
check_case "all work published is clean" 0 "nothing forgotten" "$d"

d="$(new_repo inflight)"; commit_aged "$d" 60 "recent"
check_case "a commit from 1 minute ago is IN FLIGHT, not a warning" 0 "in-progress=1" "$d"

d="$(new_repo warn)"; commit_aged "$d" 3600 "from an hour ago"
check_case "one hour unpublished is a WARNING, not a block" 0 "warnings=1" "$d"

d="$(new_repo forgotten)"; commit_aged "$d" 90000 "from the day before yesterday"
check_case "more than 4 h is FORGOTTEN and returns 1" 1 "FORGOTTEN" "$d"

# The case that motivated the design: a fresh tip on old work. If the age were taken from HEAD
# this would come out IN FLIGHT and the work from the day before yesterday would stay invisible.
d="$(new_repo stacked)"; commit_aged "$d" 90000 "old"; commit_aged "$d" 30 "fresh tip"
check_case "age comes from the OLDEST commit, not the tip" 1 "FORGOTTEN" "$d"

d="$(new_repo noremote)"; commit_aged "$d" 90000 "x"; git -C "$d" remote remove origin
check_case "no remote refs is COULD NOT LOOK, not clean" 2 "COULD NOT LOOK" "$d"

d="$(new_repo badthreshold)"; commit_aged "$d" 90000 "x"
check_case "nonnumeric threshold is COULD NOT LOOK" 2 "COULD NOT LOOK" "$d" OLIVARES_WATCHDOG_STALE_SECS=ten

d="$(new_repo invertedthreshold)"; commit_aged "$d" 90000 "x"
check_case "FORGOTTEN<=STALE is corrected and REPORTED" 1 "using FORGOTTEN" "$d" \
	OLIVARES_WATCHDOG_STALE_SECS=100 OLIVARES_WATCHDOG_FORGOTTEN_SECS=50

# ⛔ THE MISSING CLASS: a branch DELETED on the server leaves its tracking ref here, and with
# it the work looks backed up when it is already unrecoverable. It is what happened to a branch on
# 2026-08-21 and what `--prune` fixes. BOTH halves are included: the case and its negative control, which
# is the one that shows the check measures the prune and nothing else.
d="$(new_repo deadref)"
git -C "$d" checkout -q -b topic
commit_aged "$d" 90000 "work that only lives on the branch"
git -C "$d" push -q origin topic
git -C "$d" fetch -q origin
git -C "$d.remote" update-ref -d refs/heads/topic
# ⚠ THE ORDER IS PART OF THE CASE: `--prune` is PERSISTENT. If the positive ran first it
# would leave the fixture already pruned and the negative control would measure the previous one's state, not its own
# — which is exactly what the first version of this check did.
check_case "stale ref falsely reports work as backed up and clean (negative control)" 0 "nothing forgotten" "$d"
check_case "…and with fetch --prune the same branch is FORGOTTEN" 1 "FORGOTTEN" "$d" \
	OLIVARES_WATCHDOG_NO_FETCH=0

# Positive control of the guard: the sandbox itself must refuse to leave $TMP.
if ( sandbox "/etc" ) 2>/dev/null; then
	echo "  FAIL the sandbox guard ACCEPTED /etc"; failed=$((failed+1))
else
	echo "  ok   the guard rejects a path outside the sandbox         rc=2"; passed=$((passed+1))
fi

echo "watchdog-unpublished-work: $passed passed, $failed failed"
[ "$failed" -eq 0 ]
