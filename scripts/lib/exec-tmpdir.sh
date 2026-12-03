# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# exec-tmpdir.sh — source this to choose an executable temporary directory for the engine.
# The engine extracts and runs connector plugins in TMPDIR (cmd/olivares/boot.go:1423,
# os.MkdirTemp("", "olivares-connectors-")). In these containers noexec /tmp causes
# fork/exec permission denied despite executable mode, so source reload fails.
# Measured 2026-08-30 while investigating empty /adoption captures.
# Probe execution by writing and running a one-line script, not by mount-name guesses
# or /proc/mounts parsing. Candidate directories must be outside the repository,
# where another git add -A or cleanliness gate could collect temporary files.
#
# Usage:
#     . "$ROOT/scripts/lib/exec-tmpdir.sh"
#     EXEC_TMP="$(olivares_exec_tmpdir)" || {
#       # Tried paths have already been printed to stderr; print the remedy here.
#       echo "No candidate executes. Set OLIVARES_EXEC_TMPDIR to an executable directory." >&2
#       exit 2  # Or explicitly report continuing without connectors if supported.
#     }
#     TMPDIR="$EXEC_TMP" "$BIN" serve …
#
# The old `|| EXEC_TMP=""` example allowed ${EXEC_TMP:-${TMPDIR:-/tmp}} to fall back
# to the noexec directory (the reviewer). All four launchers already refused with rc 2;
# only this example and the capture harness retained the unsafe pattern.
# Return the path on stdout with rc 0, or rc 1 if no candidate executes. The caller
# must report failure. Print attempted paths on stderr, not a variable: calls inside
# $(...) run in a subshell, so assigned variables disappear; stderr reaches the caller.
#
# Scope correction, 2026-08-30: build-bin.sh does not build connectors; the Taskfile's
# build:connectors dependency does. Clean firstparty/bins holds only PLACEHOLDER, but
# docs-captures.sh explicitly builds connectors before the binary, so execution here
# determines whether /adoption has data. Other callers can also inherit embedded plugins
# from a previous build:connectors in that worktree.

olivares_exec_tmpdir() {
	local root_dir cand
	# `$1` lets the caller propose its own root; otherwise the repository's sibling is used.
	root_dir="${1:-$(dirname "${ROOT:-$PWD}")}"
	# It is re-armed on EVERY call: otherwise a second call would accumulate the paths of the first and
	# the diagnostic would name candidates that this run did not look at.
	local tried=""
	for cand in "${OLIVARES_EXEC_TMPDIR:-}" "$root_dir/.olivares-exec-tmp"; do
		[ -n "$cand" ] || continue
		tried="${tried:+$tried }$cand"
		mkdir -p "$cand" 2>/dev/null || continue
		# Use unique probe names (the reviewer): shared names collided between chmod and execve,
		# with only 3 successes out of 50 concurrent calls. Remove the probe before every
		# exit from the loop body, including success and failed printf (full disk or SIGPIPE
		# rc 153), and remove stale residue before starting (A-01).
		# mktemp supplies uniqueness. A .probe-exec.$$ fix still failed 29 of 30 concurrent
		# calls because $$ names the parent shell, not the command-substitution subshell.
		local probe
		probe="$(mktemp "$cand/.probe-exec.XXXXXX" 2>/dev/null)" || continue  # mktemp-keep: probe a library sets no EXIT trap of its caller; removed on every branch of this loop
		if ! printf '#!/bin/sh\nexit 0\n' >"$probe" 2>/dev/null; then
			rm -f "$probe" 2>/dev/null
			continue
		fi
		if ! chmod +x "$probe" 2>/dev/null; then
			rm -f "$probe" 2>/dev/null
			continue
		fi
		if "$probe" 2>/dev/null; then
			rm -f "$probe" 2>/dev/null
			# ⛔ SUBDIRECTORY OWN TO THIS RUN, not the shared root. Two harnesses at once
			#    do not step on each other's plugins, and —what really matters— the caller CAN delete what is
			#    theirs without taking somebody else's. Without this, the root accumulates one extraction per run
			#    and nobody ever cleans it: on a box at 93 % disk that is a slow leak.
			# ⛔ THE PURGE GOES HERE, AT CREATION, BECAUSE A CLEANUP THAT HAS TO BE REMEMBERED
			#    IS NOT A MECHANISM. The comment above had said since its first day
			#    «nobody ever cleans it … it is a slow leak» and described a defect instead of
			#    closing it: TWELVE orphan `run-*` measured on 2026-08-30. It is the model this house already
			#    uses with `go-build`: whoever passes through here advances the purge.
			#
			#    TWO SIEVES, AND THE SECOND IS NOT OPTIONAL. Age first: 12 h, which is not an
			#    inherited figure but a margin over the longest MEASURED run (the heavy gate, 3 h 37). And
			#    then a WITNESS THAT NOBODY IS USING IT, because age is an ASSUMPTION about
			#    duration and not a guarantee: a reader measured that a `run-*` of more than 12 h WITH a
			#    process inside was deleted all the same and the process was left pointing at `(deleted)`. Killing
			#    live work is the one failure a purge cannot afford — and when I cleaned
			#    this store BY HAND I did look at processes and descriptors: I applied a looser
			#    standard to the mechanism than to myself.
			#
			#    /proc is read ONCE and with `ls -l`, which resolves the links in C: a shell loop
			#    cost 11.6 s per directory —unacceptable here—; this way it is 104 ms for 2,432
			#    links. The WHOLE path after `-> ` is compared, not a prefix: `run-AA` does not match
			#    `run-AABB`.
			#
			#    ⛔ AND THE /proc WITNESS HAS A BLIND SPOT OF CLASS, not of permissions: a live SOCKET
			#    appears in `/proc/<pid>/fd` as `socket:[<inode>]` and NEVER with its path, so
			#    comparing paths does not see it — and its owner does not have to be there with the `cwd` either.
			#    Measured on this session's bus socket: 0 links with the path, 535 with the form
			#    `socket:[…]`. Deleting the NAME does not break any open descriptor: it breaks anyone being able to
			#    FIND it, and that failure is mute at both ends. That is why there is a second
			#    guard that does not depend on /proc: if the directory contains a socket, it is not touched.
			#    (A session on this machine was left cut off from the bus exactly like that.)
			#
			#    LIMITS that REMAIN, stated: only the processes whose links we can read are seen, and the
			#    socket guard looks at the candidate's tree, not at other forms of use without a path.
			_olv_old="$(find "$cand" -maxdepth 1 -type d -name 'run-*' -mmin +720 2>/dev/null)"
			if [ -n "$_olv_old" ]; then
				_olv_use="$(ls -l /proc/[0-9]*/cwd /proc/[0-9]*/fd/* 2>/dev/null)"$'\n'
				while IFS= read -r _olv_d; do
					[ -n "$_olv_d" ] || continue
					case "$_olv_use" in
					*"-> $_olv_d"$'\n'* | *"-> $_olv_d/"*) continue ;;
					esac
					# The guard that /proc cannot give: a live socket does not expose its path in any fd.
					[ -z "$(find "$_olv_d" -type s -print -quit 2>/dev/null)" ] || continue
					rm -rf "$_olv_d" 2>/dev/null || true
				done <<EOF
$_olv_old
EOF
				unset _olv_old _olv_use _olv_d
			fi
			local own_dir
			own_dir="$(mktemp -d "$cand/run-XXXXXX" 2>/dev/null)" || continue # mktemp-keep: own_dir returned to the caller, which removes it as EXEC_TMP
			printf '%s' "$own_dir"
			return 0
		fi
		rm -f "$probe" 2>/dev/null
	done
	printf 'exec-tmpdir: no candidate supports execution. Tried: %s\n' "${tried:-<none>}" >&2
	return 1
}
