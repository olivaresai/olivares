# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# exec-workdir.sh — SOURCE THIS when a battery needs scratch space whose EXECUTE BIT IS
# REAL. Not executable, not a program: it exists to be `.`-sourced and defines one function.
#
# THE ENVIRONMENT FACT (measured 2026-08-04, container in use by every contributor):
#
#     findmnt -no OPTIONS /tmp  ->  rw,nosuid,nodev,noexec,relatime,size=2097152k,…
#
# /tmp is mounted `noexec`, so the obvious `mktemp -d -t` hands back a directory where
# every execve dies. A battery that stands up a shim there runs the REAL tool instead and
# passes for the wrong reason — which is how this was first found, in
# scripts/test-check-secrets.sh case 5.
#
# THE SECOND EDGE, measured 2026-08-07 and the reason this stopped being one battery's
# private helper. It is not only execve that breaks:
#
#     D=$(mktemp -d -p /tmp …); printf '#!/bin/sh\nexit 7\n' >"$D/h"; chmod +x "$D/h"
#     [ -x "$D/h" ]   ->  FALSE          # the bit IS set; the mount hides it
#     "$D/h"          ->  rc=126
#
# `test -x` itself answers FALSE on a noexec mount. So a gate that checks whether a HOOK is
# executable — scripts/check-hooks-path.sh — cannot be exercised from /tmp at all: its
# clean case would go red because the bit reads false, and its not-executable case would go
# green for a reason that has nothing to do with the code under test. Both directions
# broken, one of them silently.
#
# Two consumers now depend on this fact, which is exactly why it lives in one file: a fix
# applied to a copy is a fix the other copy does not get.
#
# Usage:
#   HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)
#   . "$HERE/lib/exec-workdir.sh"
#   WORK="$(olivares_pick_exec_workdir my-battery)" || { …; exit 2; }   # exit 2, never a pass

# Try candidates in order and PROVE each one can run a file before using it. Prints the
# directory on stdout and returns 0; returns 1 if none qualifies — which the caller must
# treat as "could not run the battery", never as a pass.
#
# Order matters: the CI runner's own temp first, this container's exec-capable scratch LAST
# (creating /workspace on a CI runner would be rude, and there it simply fails and falls
# through to nothing).
# ⛔ SECOND QUESTION, OPT-IN: can ANOTHER uid traverse it? Measured on 2026-08-19 on
# build-host: the probe below succeeds as the owner, but the engine
# could not launch its plugin, because `/home/runner` is `-rwx------` and plugjail drops the child to a
# dedicated non-root uid that cannot TRAVERSE it. The probe answered for the wrong user.
#
# The heart of the matter: «I can execute here» and «the uid I am going to drop to can execute here»
# are DIFFERENT questions, and the second depends on ancestors that we neither created nor own.
#
# It goes as a second argument and not by default because requiring it always would discard
# perfectly good candidates for the gates that do NOT change identity, which is almost all of them.
olivares_dir_traversable_by_others() {
	local d="$1" p mode
	p="$(cd "$d" 2>/dev/null && pwd -P)" || return 1
	while :; do
		mode="$(stat -c '%a' "$p" 2>/dev/null)" || return 1
		case "$mode" in
		*[13579]) : ;; # an odd last digit carries the x bit for «others»
		*) return 1 ;;
		esac
		[ "$p" = "/" ] && return 0
		p="$(dirname "$p")"
	done
}

olivares_pick_exec_workdir() {
	local tag="${1:-olivares-battery}"
	local require_others="${2:-}"
	local cand d rc
	# The explicit override goes FIRST and still has to pass the execution test: whoever sets it
	# is choosing the volume, not skipping the check. Empty by default, so callers
	# that do not use it notice nothing.
	# /var/tmp enters on 2026-08-19 and it is not filler: it is a DIFFERENT MOUNT from /tmp. Both are
	# 1777 —traversable by anyone, which is the half the jail needs—, but a host can
	# mount /tmp noexec and leave /var/tmp normal, which is exactly the case that would leave without a candidate
	# a runner whose RUNNER_TEMP hangs off a $HOME 0700. It goes AFTER /tmp because it is persistent
	# across reboots and therefore a worse place for garbage, not because it is less useful.
	for cand in "${OLIVARES_GATE_BINDIR:-}" "${RUNNER_TEMP:-}" "${TMPDIR:-}" /tmp /var/tmp "${HOME:-}" /workspace/.olivares-tmptest; do
		[ -n "$cand" ] || continue
		mkdir -p "$cand" 2>/dev/null || continue
		d="$(mktemp -d -p "$cand" "${tag}.XXXXXX" 2>/dev/null)" || continue  # mktemp-keep: d a library: printed to the caller, which removes it; removed here on every refusal
		# mktemp -d creates 0700, and binaries that may change uid are launched in here: the
		# engine, when it runs as root, starts each plugin under a dedicated non-root uid, and
		# that child cannot TRAVERSE somebody else's 0700 to reach its own executable. 0711
		# grants passage without granting listing; nothing becomes readable.
		chmod 711 "$d" 2>/dev/null || true
		printf '#!/bin/sh\nexit 7\n' >"$d/.exectest" 2>/dev/null && chmod +x "$d/.exectest" 2>/dev/null
		# BOTH legs, because the two failure modes are different and only one is loud:
		# `test -x` reading false is what breaks a permission-bit assertion, and a failed
		# execve is what breaks a shim. A directory has to pass both to be usable here.
		if [ -x "$d/.exectest" ]; then
			# ⛔ THE 7 MUST NOT KILL THE CALLER. The probe exits 7 on purpose —a code that
			# no failure produces by accident— but under `set -e` that 7 aborts the subshell
			# of `$(...)` and the function returns empty: the caller concludes «there is no executable
			# directory» while having a perfectly good one. Measured 2026-08-18 with
			# check-install-manifest.sh, which runs with `set -e` under `sh`: the probe ran
			# CORRECTLY and the gate still answered 2.
			rc=0
			"$d/.exectest" 2>/dev/null || rc=$?
			if [ "$rc" -eq 7 ]; then
				if [ "$require_others" = "--traversable-by-others" ] &&
					! olivares_dir_traversable_by_others "$d"; then
					# It executes for US and not for the jailed uid. Discarding and moving on is
					# correct: choosing it would produce an EACCES that reads as noexec.
					rm -rf "$d"
					continue
				fi
				rm -f "$d/.exectest"
				printf '%s' "$d"
				return 0
			fi
		fi
		rm -rf "$d"
	done
	return 1
}
