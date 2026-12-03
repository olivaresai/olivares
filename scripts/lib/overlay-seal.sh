# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# overlay-seal.sh — a repository gate. The freshness seal of the overlay's sibling clone.
#
# ⛔ WHY IT EXISTS: A FROZEN REF IS NOT A VERDICT. On 2026-08-29 the whole box read a
# STALE `origin/main` of the overlay for hours — the clone FETCHES over SSH (which fails SILENTLY without a
# key) and PUSHES over HTTPS —, and the checkers compared against the old ref and said CLEAN. No
# gate failed: they all measured correctly against a ref that was one merge behind.
#
# Readers share one fetch per batch. The hook renews before addon-sets if it reaches
# that second batch; the run keeps its nonce and the age limit remains 900s.
#
#   writes:   scripts/fetch-overlay-seal.sh   (the cheap leg of the hook, next to the registries)
#   readers:  the SEVEN checkers that resolve `origin/main` of the sibling clone
#
# READER CONTRACT — it demands TWO things, not one:
#   1. that the seal be OF THE SAME ACT: its act ID == that of this act (by default the HEAD being
#      pushed), `rc=0`, and age <= OLIVARES_OVERLAY_SEAL_MAX_S (900 s) as a second belt.
#      ⛔ AGE ALONE does not prove «same act»: a seal from the previous push with the same SHA and
#      fewer than N seconds would pass. The `sol max` contrast said so (A-04) and that is why there is an ID.
#   2. that the sealed SHA MATCH the one that this checker resolves NOW in the clone
# If it cannot establish both, the checker exits 2 — «could not look» —, never 0. The second
# is not redundant: a fresh seal from ANOTHER clone, or another worktree, is fresh and says nothing about this one.

# Returns 0 if freshness is established; 1 if not, with OVERLAY_SEAL_WHY set.
overlay_seal_require() {
	local ent="$1" seal age now line srel ssha src
	OVERLAY_SEAL_WHY=""
	seal="${OLIVARES_OVERLAY_SEAL:-${OLIVARES_ROOT:-.}/.overlay-fetch-seal}"

	if [ ! -r "$seal" ]; then
		OVERLAY_SEAL_WHY="no overlay freshness seal at $seal: nobody fetched the sibling clone in"
		OVERLAY_SEAL_WHY="$OVERLAY_SEAL_WHY this act, so its origin/main is not a verdict"
		return 1
	fi
	line="$(head -1 "$seal" 2>/dev/null)" || line=""
	# form: <epoch> <act-id> <sha40> rc=<n>
	srel="${line%% *}"
	sact="$(printf '%s' "$line" | awk '{print $2}')"
	ssha="$(printf '%s' "$line" | awk '{print $3}')"
	src="$(printf '%s' "$line" | awk '{print $4}')"
	case "$srel" in '' | *[!0-9]*)
		OVERLAY_SEAL_WHY="the seal at $seal is malformed ('$line'): it is not a verdict either"
		return 1
		;;
	esac
	if [ "$src" != "rc=0" ]; then
		OVERLAY_SEAL_WHY="the seal records a FAILED fetch ($src): the ref may be stale and nothing"
		OVERLAY_SEAL_WHY="$OVERLAY_SEAL_WHY here can tell"
		return 1
	fi
	case "$ssha" in
	[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]*) ;;
	*)
		OVERLAY_SEAL_WHY="the seal carries no object id ('$ssha')"
		return 1
		;;
	esac
	# ⛔ A-04 · THE ACT IS IDENTIFIED, NOT INFERRED FROM THE AGE. The `sol max` contrast said it with
	# the case: a seal from the PREVIOUS push, with the same SHA and fewer than N seconds, passed — and it is
	# another act. The id is required to match that of THIS act (by default, the HEAD being
	# pushed). The age is kept as a second belt, not as the definition.
	local act_now
	# ⚠ Without `OLIVARES_ACT_ID` an id equivalent to the writer's is NOT invented: deriving it from HEAD
	# here would make two retries of the same commit share an act (A-04). If nobody sets it,
	# this cannot establish which act the seal is from, and that is «could not look».
	act_now="${OLIVARES_ACT_ID:-}"
	if [ -z "$act_now" ]; then
		OVERLAY_SEAL_WHY="no act id in the environment: the act that fetched cannot be identified,"
		OVERLAY_SEAL_WHY="$OVERLAY_SEAL_WHY and freshness cannot be established from a timestamp alone"
		return 1
	fi
	if [ -z "$sact" ] || [ "$sact" != "$act_now" ]; then
		OVERLAY_SEAL_WHY="the seal belongs to act ${sact:-<none>} and this is act $act_now: it is"
		OVERLAY_SEAL_WHY="$OVERLAY_SEAL_WHY from ANOTHER act, however recent"
		return 1
	fi
	now="$(date -u +%s)"
	age=$((now - srel))
	if [ "$age" -lt 0 ] || [ "$age" -gt "${OLIVARES_OVERLAY_SEAL_MAX_S:-900}" ]; then
		OVERLAY_SEAL_WHY="the seal is ${age}s old (max ${OLIVARES_OVERLAY_SEAL_MAX_S:-900}s): it is"
		OVERLAY_SEAL_WHY="$OVERLAY_SEAL_WHY from another act, and a stale fetch is not a fresh ref"
		return 1
	fi
	live="$(git -C "$ent" rev-parse origin/main 2>/dev/null || true)"
	if [ -z "$live" ]; then
		OVERLAY_SEAL_WHY="cannot resolve origin/main in $ent to compare against the seal"
		return 1
	fi
	if [ "$live" != "$ssha" ]; then
		OVERLAY_SEAL_WHY="the seal says $ssha but this clone resolves $live: the seal is fresh and"
		OVERLAY_SEAL_WHY="$OVERLAY_SEAL_WHY does NOT describe the clone being read"
		return 1
	fi
	return 0
}
