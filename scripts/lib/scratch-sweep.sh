# shellcheck shell=bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# scratch-sweep.sh — mark a test's scratch directory with its owner, and remove the scratch a killed run left.
#
# Some batteries put a link to /proc inside their scratch. A cancelled job is killed after its grace (SIGKILL: no EXIT
# trap), so that scratch stays in the runner's _temp. The GitHub runner cannot remove the link: its cleanup of _temp then
# stops part way at every later job start, deleting every file and keeping every directory, which hollows out any tool
# root kept there. Source this file, then:
#
#   scratch_parent="$(scratch_parent_of "${TMPDIR:-}")" || could_not_look ...
#   scratch="$(mktemp -d "$scratch_parent/PREFIX.XXXXXX")"
#   scratch_stamp "$scratch"
#   scratch_sweep "$scratch_parent" PREFIX "$scratch"
#
# The marker .owner-pid holds the one line "<pid> <pid namespace> <start time>" of the shell that made the scratch. A
# scratch goes at once only when its marker names this pid namespace and a pid that is gone or that started at another
# time. A scratch whose owner is alive in this namespace stays, whatever its age. A scratch whose marker is missing,
# empty, malformed, a link, or from another pid namespace goes only when it is older than a day. Only directories this
# user owns whose name is exactly PREFIX plus the six characters of mktemp's template are looked at; a link with that
# name is left alone, and rm -rf removes the links inside without following them. PARENT must resolve to an existing
# directory other than / and PREFIX must be a plain name, or nothing is looked at.

# scratch_parent_of DIR: print the real path of DIR (links, . and .. resolved) when DIR is absolute, contains no newline
# (before or after resolving links), and resolves to an existing directory other than /. Bash's pwd -P keeps a leading //
# (for //, for //tmp, for a link to / named with a trailing slash), which POSIX leaves to the system; on Linux it is /, so
# it is read as /. A trailing sentinel preserves trailing newlines in pwd -P output so command substitution cannot strip
# them into a parent or sibling directory.
scratch_parent_of() {
	local p=${1:-}
	[[ "$p" == /* && "$p" != *$'\n'* ]] || return 1
	p="$(CDPATH='' cd -P -- "$p" 2>/dev/null && pwd -P && printf x)" || return 1
	p=${p%$'\n'x}
	[[ "$p" != *$'\n'* ]] || return 1
	while [[ "$p" == //* ]]; do p=${p#/}; done
	[[ "$p" == /?* ]] || return 1
	printf '%s\n' "$p"
}

# scratch_start PID: print the start time of PID (field 22 of /proc/PID/stat, counted after the last ')').
scratch_start() {
	local stat rest
	local -a f
	stat="$(head -c 4096 -- "/proc/$1/stat" 2>/dev/null)" || return 1
	[[ "$stat" == *') '* ]] || return 1
	rest=${stat##*) }
	read -r -a f <<<"$rest"
	[[ "${f[19]:-}" =~ ^[0-9]+$ ]] || return 1
	printf '%s\n' "${f[19]}"
}

# scratch_stamp DIR: write DIR/.owner-pid for this shell, atomically (a reader sees no marker or the whole line).
scratch_stamp() {
	local ns start
	ns="$(readlink "/proc/$$/ns/pid" 2>/dev/null)" || return 1
	[[ "$ns" =~ ^pid:\[[0-9]+\]$ ]] || return 1
	start="$(scratch_start "$$")" || return 1
	printf '%s %s %s\n' "$$" "$ns" "$start" >"$1/.owner-pid.tmp" && mv -f -- "$1/.owner-pid.tmp" "$1/.owner-pid"
}

# scratch_owner_gone DIR SELF_NS: 0 when DIR/.owner-pid is a regular file holding exactly the one line
# "<pid> <ns> <start>", its namespace is SELF_NS, and its pid is gone or started at another time (a reused pid); 2 when
# that owner is alive; 1 when the marker tells nothing (missing, a link, longer than 128 bytes, holding a NUL, not that
# one line, or from another namespace).
scratch_owner_gone() {
	local m=$1/.owner-pid raw='' now LC_ALL=C re='^([1-9][0-9]{0,6}) (pid:\[[0-9]+\]) ([0-9]+)$'
	[[ "${2:-}" =~ ^pid:\[[0-9]+\]$ && -f "$m" && ! -L "$m" ]] || return 1
	# read succeeds when it meets a NUL or has read 129 bytes, and fails at the end of a shorter file (or one it cannot
	# open, leaving raw empty). A command substitution would drop the NUL and read the bytes around it as one line.
	! IFS= read -r -d '' -n 129 raw 2>/dev/null <"$m" || return 1
	raw=${raw%$'\n'}
	[[ "$raw" =~ $re && "${BASH_REMATCH[2]}" == "$2" ]] || return 1
	now="$(scratch_start "${BASH_REMATCH[1]}")" || return 0
	[[ "$now" != "${BASH_REMATCH[3]}" ]] || return 2
}

# scratch_sweep PARENT PREFIX [OWN]: remove what an earlier run left in PARENT (never OWN). Returns 1, touching nothing,
# when PARENT does not resolve to a directory other than / or PREFIX is not a plain name.
scratch_sweep() {
	local parent d self_ns gone
	parent="$(scratch_parent_of "${1:-}")" || return 1
	[[ "${2:-}" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*$ ]] || return 1
	self_ns="$(readlink "/proc/$$/ns/pid" 2>/dev/null)" || self_ns=
	for d in "$parent/$2".??????; do
		[[ -d "$d" && ! -L "$d" && -O "$d" ]] || continue
		[[ -n "${3:-}" && "$d" -ef "$3" ]] && continue
		gone=0
		scratch_owner_gone "$d" "$self_ns" || gone=$?
		if ((gone == 0)) || { ((gone == 1)) && [[ -n "$(find "$d" -maxdepth 0 -mmin +1440 2>/dev/null)" ]]; }; then
			chmod -R u+w -- "$d" 2>/dev/null || :
			rm -rf -- "$d" 2>/dev/null || :
		fi
	done
}
