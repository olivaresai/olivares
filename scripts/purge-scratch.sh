#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# purge-scratch.sh [--apply] <scratch-directory>
#
# ⛔ WHY IT EXISTS, and it is a measurement, not a precaution. On 2026-08-31 at 01:2xZ I purged my
# scratch as asked (9.2 GB -> 131 MB) and took `cc-socks/` along with it: the bus socket of
# my own session. My process stayed alive and so did my watcher, but **I ceased to exist for the
# fleet** — out of `ListAgents`, and every message to me bouncing. Another session had the same
# socket exposed and was NOT cut off, with the same command. The difference was not care: it was the SHAPE.
#
# My purge carried SIX guards —non-empty path, inside the scratch, never the root, never
# `claude-1000`, `cwd` through /proc for directories and open descriptors for files— and
# `cc-socks/` **fails none of them**: no process has its `cwd` there or an fd on the directory.
#
#   A unix socket is a NAME in the filesystem for a listener that lives in the kernel.
#   Deleting the name does not break any use in progress: it breaks the POSSIBILITY OF BEING FOUND.
#   ⇒ an «is it in use?» guard cannot protect against a deletion that breaks no use.
#
# The two properties that this script has and my purge did not:
#
#   1 · IT ENUMERATES WHAT IT DELETES, NEVER WHAT IT KEEPS. An exclusion list («everything but X») deletes
#       everything you did not think to think of; an inclusion one deletes only what you named. My six
#       guards were deep on the wrong question while the SHAPE had already decided.
#   2 · IT LOOKS AT THE TYPE BEFORE `rm -rf`. `rm -rf <dir>` is BLIND TO TYPE: it does not inspect what is
#       inside. Here, a candidate directory that contains a socket or a FIFO is REJECTED with its
#       path, even if nobody has it open — they are exactly the things that cannot be detected by use.
#
# By default it does NOT delete: it prints. `--apply` is required, because a destructive sweep whose default
# mode is to act gets run by accident exactly once.
set -u -o pipefail

APPLY=no
case "${1:-}" in --apply) APPLY=yes; shift;; esac
DIR="${1:-${OLIVARES_SCRATCH_DIR:-}}"

# ⛔ An argument that is not honored is worth 2, and the message says which one IS honored.
if [ -z "$DIR" ]; then
	echo "purge-scratch: COULD NOT LOOK: missing directory." >&2
	echo "               usage: purge-scratch.sh [--apply] <dir>   (or OLIVARES_SCRATCH_DIR)" >&2
	exit 2
fi
[ -d "$DIR" ] || { echo "purge-scratch: COULD NOT LOOK: '$DIR' is not a directory." >&2; exit 2; }

# ⛔ CANONICALIZING COMES FIRST, AND BEFORE EVERY GUARD. Reader 47 raised it and I reproduced it:
# passing it a RELATIVE path, the use guards **did not cut** and it deleted a file with an open descriptor
# and a directory that was a process's cwd, with rc 0.
#
# The mechanism: `/proc/<pid>/cwd` and `/proc/<pid>/fd/*` ALWAYS resolve to absolute paths, and I
# compared against the path **as it arrived**. A relative one does not match an absolute one, so the
# IN_USE_PATHS set recognized nothing and everything came out as free. The guard existed, it was tested... and
# I had only exercised it with `mktemp -d` paths, which are absolute: **I never varied the SHAPE of the
# input**, which is exactly what the reader did.
#
# And it fixes in passing a second hole with the same cause: the refusal on dangerous roots
# (`/`, `/workspace`, `/tmp`, `$HOME`) compared text, so a `.` while IN `/workspace` did not
# match `/workspace` and the refusal did not fire.
if command -v realpath >/dev/null 2>&1; then
	DIR=$(realpath -m -- "$DIR") || { echo "purge-scratch: COULD NOT LOOK: cannot resolve the canonical path of '$DIR'." >&2; exit 2; }
else
	DIR=$(cd -- "$DIR" 2>/dev/null && pwd -P) || { echo "purge-scratch: COULD NOT LOOK: cannot resolve the canonical directory path." >&2; exit 2; }
fi
case "$DIR" in /*) : ;; *) echo "purge-scratch: COULD NOT LOOK: the canonical path is not absolute." >&2; exit 2;; esac
# ⛔ AND CANONICALIZING ONE HALF LEAVES THE GUARD JUST AS BLIND. Reader 47 raised it on v3,
# which already canonicalized the ARGUMENT: this comparison pitted the canonical `$DIR` against the **raw**
# `$HOME`, so with HOME being a link to the scratch the refusal did not fire and the purge deleted
# with rc 0 and zero rejections. **The references also travel without canonicalizing**, and a comparison
# is only as good as its most careless side.
#
# BOTH halves are canonicalized, and all the roots, not just the one that failed: `/tmp` may be
# a link on another machine and the defect would be identical. Curing only `$HOME` would be treating the instance.
_canon(){ realpath -m -- "$1" 2>/dev/null || printf '%s' "$1"; }
# ⛔ THE SENTINEL AND ITS WHY ARE FROM (c4332c6b2, landed on main). My loop replaces the
# `case` that they cured —it canonicalizes BOTH halves, which their form did not— but their
# reasoning holds just the same and is kept literally, because it explains why the sentinel cannot
# be the empty string. Resolving a conflict by keeping one's own side does NOT authorize throwing away
# the other's why:
# ${HOME:-/dev/null/sin-home}, and NOT ${HOME:-}: under `set -u` an undefined HOME killed the script
# (fail-closed); with ${HOME:-} the arm becomes an EMPTY pattern that matches no
# directory and the home guard disappears SILENTLY (fail-open) in a tool that
# DELETES. The sentinel cannot be a directory: without HOME, the arm simply does not apply and the
# other three stay whole. (2026-08-31 03:45Z, verified in four directions.)
for _raiz in / /workspace /tmp "${HOME:-/dev/null/sin-home}"; do
	[ -n "$_raiz" ] || continue
	if [ "$DIR" = "$(_canon "$_raiz")" ]; then
		echo "purge-scratch: ⛔ refused: '$DIR' is (or resolves to) '$_raiz', which is not a scratch directory." >&2
		exit 2
	fi
done
unset _raiz

# UNTOUCHABLE NAMES: they are worth being FINDABLE, not being open. No usage probe
# protects them, so they are protected by name. `cc-socks` is the bus socket; `claude-1000`, the
# harness scratch. Anything whose value is that somebody else finds it goes here.
INTOCABLES=(cc-socks claude-1000)

# WHAT GETS DELETED, named. Nothing else is touched, whatever happens.
# The classes can be extended through the environment (a box has its own leftovers). It is done THIS way and not
# with an editable exclusion list: extending what is DELETED forces naming it; extending what
# is kept leaves out what you did not think of. And it is what makes the list of untouchable
# names checkable: with the classes open to `*`, the only thing that saves `cc-socks` is its NAME.
read -r -a FILE_CLASSES <<< "${OLIVARES_PURGE_FILE_CLASSES:-tmp.*}"
read -r -a DIR_CLASSES     <<< "${OLIVARES_PURGE_DIR_CLASSES:-wt-* arbol-* main-* shallow.* ec-* gp-*}"

# ⛔ USE GUARDS — AND THEY ARE HERE BECAUSE v1 DID NOT HAVE THEM AND THE HEADER TALKED ABOUT THEM.
# Reader 47 tested it and reproduced it: a file with an OPEN DESCRIPTOR and a directory that was
# the CWD of a process were deleted with rc 0. The header narrated «the six guards» of the manual
# purge that gave rise to this —cwd through /proc, open descriptors— and a reasonable reader understands
# that the tool carries them. IT DID NOT. A header that describes a control that the code does not
# implement is worse than documenting nothing: it turns a review into a confirmation.
#
# The set of IN-USE paths is built in one pass and each candidate is tested against it. A
# file is in use if some process has it open; a directory, if it is somebody's cwd or if
# a cwd or an open file hangs from it. And note: this does NOT replace the protection by NAME of
# the section above — a socket fails no usage test, which is how all this started.
#
# ⛔ ONE readlink PER BATCH, NOT ONE PER LINK. This scan used to fork `readlink` once for every cwd and
# every open descriptor on the host: 1,874 processes for one dry run on a CI host at load 22
# (2026-11-30), 31 with the batches, and its bench went from 24.0 s to 1.9 s there.
# GNU readlink resolves every operand it is given, so xargs hands it the links in batches. The output
# is the same set: a link that vanishes mid-walk (its process exited) prints nothing, as before, and
# an empty glob leaves the pattern itself, which does not resolve and prints nothing.
#
# And a readlink that takes ONE operand (busybox) would resolve nothing here, silently: an EMPTY set
# says «nothing is in use» and the purge would delete under a live process. So it is asked first,
# on two links that always exist, and a readlink that does not answer both is «could not look».
if [ "$(readlink -- /proc/self/cwd /proc/self/exe 2>/dev/null | wc -l)" != 2 ]; then
	echo "purge-scratch: COULD NOT LOOK: this readlink does not resolve several links in one call; the in-use guard cannot run." >&2
	exit 2
fi
IN_USE_PATHS=$(
	printf '%s\0' /proc/[0-9]*/cwd /proc/[0-9]*/fd/* | xargs -0 -r readlink -- 2>/dev/null | sort -u
)
_in_use(){
	# the candidate is also canonicalized: `find` returns it hanging from $DIR —already canonical—, but
	# a future call from somewhere else does not have to, and this guard must not depend on that.
	local r u
	r=$(realpath -m -- "$1" 2>/dev/null) || r="$1"
	while IFS= read -r u; do
		[ -n "$u" ] || continue
		case "$u" in "$r"|"$r"/*) return 0;; esac
	done <<< "$IN_USE_PATHS"
	return 1
}

TO_DELETE=""; REJECTED=""
_intocable(){ local n; for n in "${INTOCABLES[@]}"; do [ "$1" = "$n" ] && return 0; done; return 1; }

_file_matches(){ local pat; for pat in "${FILE_CLASSES[@]}"; do find "$DIR" -mindepth 1 -maxdepth 1 -name "$pat" 2>/dev/null; done; }
_dir_matches(){ local pat; for pat in "${DIR_CLASSES[@]}"; do find "$DIR" -mindepth 1 -maxdepth 1 -type d -name "$pat" 2>/dev/null; done; }

while IFS= read -r f; do
	[ -n "$f" ] || continue
	b=$(basename "$f")
	if _intocable "$b"; then REJECTED="${REJECTED}${f}	protected name"$'\n'; continue; fi
	# The type rules: a socket or a FIFO is never deleted, whoever names them.
	#
	# ⛔ THIS CHECK IS REDUNDANT FOR DELETION, AND IT IS NOT SUPERFLUOUS. Its own mutant uncovered it:
	# neutralizing it does NOT delete the socket, because the `[ -f "$f" ]` two lines below already leaves it
	# out (a socket is not a regular file). That is, the guard that I had NAMED was not
	# the one acting — my case went through another path, which is how to have a green battery without
	# covering anything. What this line really contributes is the DIAGNOSTIC: without it the socket drops
	# out of the list SILENTLY, and a sweep that does not say why it did not touch something teaches nothing to whoever
	# reads it. That is why this branch's mutant is judged by its MESSAGE, not by whether the file
	# survives. If somebody deletes it as «dead code», the battery catches it.
	if [ -S "$f" ] || [ -p "$f" ]; then REJECTED="${REJECTED}${f}	socket/FIFO: must remain discoverable"$'\n'; continue; fi
	if _in_use "$f"; then REJECTED="${REJECTED}${f}	IN USE: a process has it open"$'\n'; continue; fi
	[ -f "$f" ] && TO_DELETE="${TO_DELETE}${f}"$'\n'
done < <(_file_matches)

while IFS= read -r d; do
	[ -n "$d" ] || continue
	b=$(basename "$d")
	if _intocable "$b"; then REJECTED="${REJECTED}${d}	protected name"$'\n'; continue; fi
	# ⛔ HERE IS THE GUARD THAT I WAS MISSING: `rm -rf` does not look inside, so I look BEFORE.
	dentro=$(find "$d" \( -type s -o -type p \) 2>/dev/null | head -3)
	if [ -n "$dentro" ]; then
		REJECTED="${REJECTED}${d}	contains a socket/FIFO: $(printf '%s' "$dentro" | tr '\n' ' ')"$'\n'; continue
	fi
	if _in_use "$d"; then REJECTED="${REJECTED}${d}	IN USE: a process has its working directory or an open file under this directory"$'\n'; continue; fi
	[ -d "$d" ] && TO_DELETE="${TO_DELETE}${d}"$'\n'
done < <(_dir_matches)

nb=$(printf '%s' "$TO_DELETE" | sed '/^$/d' | wc -l)
nr=$(printf '%s' "$REJECTED" | sed '/^$/d' | wc -l)
[ "$nr" -gt 0 ] && { echo "purge-scratch: REJECTED ($nr):"; printf '%s' "$REJECTED" | sed '/^$/d' | sed 's/^/      /'; }
echo "purge-scratch: to delete: $nb entry/entries in the specified classes."
[ "$APPLY" = no ] && { echo "purge-scratch: DRY RUN. Nothing deleted; use --apply."; exit 0; }

n=0
while IFS= read -r p; do
	[ -n "$p" ] || continue
	case "$p" in "$DIR"/*) : ;; *) echo "purge-scratch: ⛔ outside the scratch directory; leaving untouched: $p" >&2; continue;; esac
	rm -rf -- "$p" && n=$((n+1))
done < <(printf '%s' "$TO_DELETE" | sed '/^$/d')
echo "purge-scratch: deleted $n entry/entries; $nr rejected."
