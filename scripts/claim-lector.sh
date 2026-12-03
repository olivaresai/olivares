#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# claim-lector.sh — DRAFT. Makes it VISIBLE that someone is reading a claim. It does NOT enforce it.
#
# ⛔ FIRST THING, BECAUSE IT DECIDES HOW IT IS USED: this is NOT a lock, and cannot be one.
# `git push --force-with-lease=<ref>:<expected>` ALWAYS compares the ref being pushed against itself:
# its grammar does not allow saying «push A only if B is X». So nothing prevents someone from moving
# `<claim>` while `<claim>.lector` exists. What this script gives is a SIGNAL: the reader publishes it,
# whoever was about to move looks first, and the claims watcher lists it. If someone skips it, it shows —
# which is exactly what was not visible on the night of 2026-08-30, when I moved a claim twice
# with a reader inside and the cost was going to be paid by whoever merged next.
#
# WHY `.lector` AND NOT `.lock`, measured and not chosen on a whim:
#   · `git check-ref-format refs/integration-claims/x.lock`  -> INVALID (rc 1). Git reserves that
#     suffix for its own ref locks, so the name does not exist as a ref.
#   · `refs/integration-claims/x.lector` -> VALID, and `scripts/prepush-refclass.sh` classifies it as
#     `skip` («signalling, never content»), like the base claim: publishing the signal does not pay a gate.
#     Verified on 2026-08-30 by feeding it the real protocol on stdin.
#
# WHY THE REF POINTS TO A TAG OBJECT AND NOT TO THE BARE SHA — the only deviation from the
# assignment, and it is stated: if `.lector` pointed at the SHA read, `libre` could say WHAT is being read but not
# SINCE WHEN, because the only date available would be that of the claim's commit, which is from another
# moment and another person. That is, word for word, the defect that the canon already has on file
# for the `refs/gate-locks/heavy` mutex («the age of the lock is the commit date»). An
# annotated tag object carries ITS OWN creation date and its message, so the age is that of the
# TAKE and the reader is named. The SHA read is not lost: it is the target of the tag.
#   Honest caveat: that date is still the clock of whoever takes. A slow clock gives a take
#   older than it is. It cannot be fixed from here; it is stated.
#
# VERBS (Spanish names kept: they are the CLI contract; tomar = take, soltar = release, libre = is it free)
#   tomar  <claim> [<sha>]  publishes the signal. Without <sha>, whatever the server has for the claim.
#                           Refuses if there is already a reader (lease against a nonexistent ref).
#   soltar <claim>          deletes the signal. Idempotent: if there was none, it says so and exits 0.
#   libre  <claim>          0 if there is no reader · 1 with a reader, SHA and age · 2 if it could not look.
#
# Exit contract: 0 clean · 1 finding · 2 COULD NOT CHECK.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

# ⛔ GIT ENVIRONMENT ISOLATION. This script talks to `origin` from wherever it is called, and its battery
# builds disposable repositories: git EXPORTS `GIT_DIR` to the hooks from every LINKED worktree
# and `GIT_DIR` TAKES PRECEDENCE OVER `-C`. It fails closed.
_olivares_git_env="$ROOT/scripts/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
olivares_git_env_isolate

REMOTE="${OLIVARES_CLAIM_REMOTE:-origin}"
READER="${OLIVARES_LECTOR:-$(git config user.name 2>/dev/null)}"

usage() {
	cat >&2 <<'USAGE'
usage: claim-lector.sh tomar|soltar|libre <claim> [<sha>]
     <claim> is the name under refs/integration-claims/, without the prefix or suffix.
USAGE
	exit 2
}

name_ok() { # a claim carries no slashes nor the suffix: the suffix is added by this script
	case "$1" in
	'' | *' '* | */* | *.lector) return 1 ;;
	esac
	git check-ref-format "refs/integration-claims/$1.lector"
}

ref_de() { printf 'refs/integration-claims/%s.lector' "$1"; }
ref_claim() { printf 'refs/integration-claims/%s' "$1"; }

remote_read() { # <ref> -> prints the SHA, empty if absent; rc 2 if it could not look
	local out
	out="$(git ls-remote "$REMOTE" "$1" 2>/dev/null)" || return 2
	printf '%s' "$out" | awk 'NR==1{print $1}'
}

cmd_tomar() {
	local claim="$1" sha="${2:-}"
	if [ -z "$sha" ]; then
		sha="$(remote_read "$(ref_claim "$claim")")" || {
			echo "could not inspect the claim on $REMOTE" >&2
			return 2
		}
		[ -n "$sha" ] || {
			echo "claim '$claim' does not exist on $REMOTE: there is nothing to read" >&2
			return 1
		}
	fi
	git cat-file -e "$sha^{commit}" 2>/dev/null || {
		echo "object $sha is unavailable locally; fetch before taking the claim" >&2
		return 2
	}
	local tag
	tag="$(GIT_COMMITTER_NAME="${READER:-lector}" GIT_COMMITTER_EMAIL=lector@invalid \
		git mktag <<-EOT 2>/dev/null || true
			object $sha
			type commit
			tag lector
			tagger ${READER:-lector} <lector@invalid> $(date +%s) +0000

			lector-v1
			leyendo $claim
			sha-leido $sha
		EOT
	)"
	[ -n "$tag" ] || {
		echo "could not create the signal object" >&2
		return 2
	}
	# The lease against the EMPTY string = «this ref must not exist yet». It is what keeps two
	# readers from overwriting each other; it does NOT prevent someone moving the claim, which cannot be done (see header).
	if git push --force-with-lease="$(ref_de "$claim"):" "$REMOTE" "$tag:$(ref_de "$claim")" >/dev/null 2>&1; then
		printf 'taken: %s is reading %s at %s\n' "${READER:-lector}" "$claim" "$sha"
		return 0
	fi
	local existing
	existing="$(remote_read "$(ref_de "$claim")")" || return 2
	if [ -n "$existing" ]; then
		echo "'$claim' already has a reader — release that signal or wait:" >&2
		cmd_libre "$claim" >&2
		return 1
	fi
	echo "pushing the signal failed and the ref is still empty: could not take the claim" >&2
	return 2
}

cmd_soltar() {
	local claim="$1" existing
	existing="$(remote_read "$(ref_de "$claim")")" || return 2
	[ -n "$existing" ] || {
		printf '%s had no reader\n' "$claim"
		return 0
	}
	git push "$REMOTE" --delete "$(ref_de "$claim")" >/dev/null 2>&1 || {
		echo "could not delete the signal for '$claim'" >&2
		return 2
	}
	printf 'released: %s\n' "$claim"
}

cmd_libre() {
	local claim="$1" signal_sha sha_claim
	signal_sha="$(remote_read "$(ref_de "$claim")")" || {
		echo "could not inspect $REMOTE" >&2
		return 2
	}
	sha_claim="$(remote_read "$(ref_claim "$claim")")" || {
		echo "could not inspect the claim on $REMOTE" >&2
		return 2
	}
	if [ -z "$signal_sha" ]; then
		# Re-read for the SAME reason: saying «free» when there is already a reader is the most expensive
		# false answer of this script, because it authorizes moving.
		local second_read
		second_read="$(remote_read "$(ref_de "$claim")")" || return 2
		if [ -n "$second_read" ]; then
			printf 'COULD NOT LOOK: a reader appeared on %s during inspection\n' "$claim" >&2
			return 2
		fi
		printf 'free: %s has no reader\n' "$claim"
		return 0
	fi
	# ⛔ SIGNAL WITHOUT SOURCE = COULD NOT LOOK, never «free» nor «busy». A reader on a claim
	#    that does not exist is a state this script does not know how to interpret: it may be a withdrawn claim
	#    with its reader still inside (and then somebody is reading smoke) or an orphan signal. Both
	#    call for intervention, and neither looks like «go ahead».
	if [ -z "$sha_claim" ]; then
		printf 'COULD NOT LOOK: %s has a reader but the claim does NOT exist on %s\n' "$claim" "$REMOTE" >&2
		return 2
	fi
	# ⛔ THE WINDOW BETWEEN THE TWO READS, AND IT IS NOT COVERED WITH PROSE. Between reading the signal and reading the
	#    claim, someone can TAKE the signal: then the first read saw empty and this script
	#    would answer «free» with a reader inside — a FALSE answer, which is worse than none.
	#    It cannot be closed (two `ls-remote` are not one operation), but it CAN be turned into
	#    fail-closed: the signal is re-read at the end and, if it changed underfoot, the answer is 2.
	local final_signal
	final_signal="$(remote_read "$(ref_de "$claim")")" || return 2
	if [ "$final_signal" != "$signal_sha" ]; then
		printf 'COULD NOT LOOK: the signal for %s changed during inspection\n' "$claim" >&2
		return 2
	fi
	git cat-file -e "$signal_sha" 2>/dev/null || git fetch -q "$REMOTE" "$(ref_de "$claim")" >/dev/null 2>&1
	local body who when_ts target age
	body="$(git cat-file tag "$signal_sha" 2>/dev/null)" || {
		printf 'COULD NOT LOOK: %s has a reader (%s), but the signal could not be read\n' "$claim" "$signal_sha" >&2
		return 2
	}
	# The authority is VERSIONED: a signal of a format this script does not know is not interpreted
	# halfway. Without this, adding a field tomorrow would make an old reader read garbage as data.
	# ⛔ EXACT LINE, NOT SUBSTRING. `*"lector-v1"*` accepts `lector-v10` as if it were v1 —a
	#    FUTURE version read by an old script, which is exactly what versioning exists to
	#    prevent— while `lector-v2` did give 2. The marker is compared against the whole LINE.
	case "$body" in
	*$'\n'"lector-v1"$'\n'* | "lector-v1"$'\n'*) ;;
	*)
		printf 'COULD NOT LOOK: the signal for %s does not declare lector-v1\n' "$claim" >&2
		return 2 ;;
	esac
	target="$(printf '%s' "$body" | awk '/^object /{print $2; exit}')"
	who="$(printf '%s' "$body" | sed -n 's/^tagger \(.*\) <.*/\1/p' | head -1)"
	when_ts="$(printf '%s' "$body" | sed -n 's/^tagger .*> \([0-9][0-9]*\) .*/\1/p' | head -1)"
	if [ -n "$when_ts" ]; then
		age="$(( ( $(date +%s) - when_ts ) / 60 ))"
	else
		age="?"
	fi
	# ⛔ AND THE CHECK THAT GIVES MEANING TO EVERYTHING: the signal PINS the SHA that was being read. If the
	#    claim is no longer that, someone moved it with a reader inside. The script cannot prevent it
	#    —the hook tries that— but it CAN make it visible afterwards, which no earlier
	#    version did: they read «busy» and nobody compared against the source.
	if [ -n "$target" ] && [ "$target" != "$sha_claim" ]; then
		printf 'MOVED WITH READER: %s has been read by %s for %s min at %s; the claim is NOW %s\n' \
			"$claim" "${who:-?}" "$age" "$target" "$sha_claim"
		return 1
	fi
	printf 'busy: %s has been read by %s for %s min (SHA read: %s)\n' \
		"$claim" "${who:-?}" "$age" "${target:-?}"
	return 1
}

[ $# -ge 2 ] || usage
verb="$1"
claim="$2"
name_ok "$claim" || {
	echo "invalid claim name: '$claim'" >&2
	exit 2
}
case "$verb" in
tomar) cmd_tomar "$claim" "${3:-}" ;;
soltar) cmd_soltar "$claim" ;;
libre) cmd_libre "$claim" ;;
*) usage ;;
esac
