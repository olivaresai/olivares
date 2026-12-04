#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# check-publisher-contract.sh — the publisher's contract has to be what its generator
# produces TODAY from its sources, byte for byte.
#
# ⛔ WHY (REL-109-bis). `scripts/publish-enterprise-artifacts.sh` used to read its three authorities
# from `commercial/license-worker/src/**.ts`, and `commercial/` DOES NOT TRAVEL to the export or to the overlay:
# after the re-pointing of D-06 the publisher died. Now it reads a generated JSON that DOES travel — and a
# generated JSON is a COPY. A copy with nobody to compare it is the class that this repository has already
# paid for: the manifest key lived copied in three places, moved in one, and the other
# two stayed in agreement WITH EACH OTHER while the buyer received a 404.
#
# This leg is that comparator: it REGENERATES and demands byte-for-byte identity. It does not compare «important»
# fields nor normalize: if the generator produces something else, it is a finding, because the
# publisher reads the WHOLE file and not a selection.
#
# Verdicts: 0 = identical · 1 = differs (how is said) · 2 = COULD NOT LOOK.
set -uo pipefail
export LC_ALL=C

# ⛔ GIT ENVIRONMENT ISOLATION. This leg runs `git archive` to materialize the tips of the
# push, and with the inherited GIT_* of the environment that can resolve against ANOTHER repository without
# saying so: it would measure a tree that is not the one being pushed and give a plausible and false verdict. It is
# demanded by `lint:git-env` of every leg that joins `mktemp -d` with git, and the demand is correct.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env

ROOT="${OLIVARES_ROOT:-$(git rev-parse --show-toplevel 2>/dev/null || pwd)}"
W="$ROOT/commercial/license-worker"
CONTRACT="$W/contracts/publisher.gen.json"
GEN="$W/scripts/gen-publisher-contract.ts"

cannot() { echo "check-publisher-contract: ⛔ COULD NOT CHECK: $*" >&2; exit 2; }

# ⛔ THE THREE PATHS THAT THIS LEG INVOKES ARE HUB-ONLY, AND ARE DECLARED. This script DOES travel to the
# public tree —it has to be able to say there «SKIP, no commercial/»— but what it calls does not travel, and
# `lint:export-closure` demands that this be a decision written at the call site and not a
# discovery by whoever reads the red. The three calls are guarded by presence (`[ -r … ]`
# / `[ -d … ]`), so in the public tree none is executed: the verdict there is SKIP 0.
#
# export-closure: hub-only commercial/license-worker/scripts/gen-publisher-contract.ts — the generator
#   lives under `commercial/`, which does not travel; without it there is nothing to regenerate and the leg comes out SKIP.
# export-closure: hub-only scripts/publish-enterprise-artifacts.sh — the publisher is in
#   SCRIPTS_BLOCK on purpose (it names our buckets and the credential that writes them), so the
#   consumer check only runs where the consumer exists.

# ⛔ IF THE SUBJECT IS NOT THERE, IT IS SKIPPED AND SAID — the EXPORTED tree does not carry `commercial/`, which is
# just the fact that originates all this. Turning its absence into «could not look» would turn the
# gate red in the only tree where its absence is CORRECT.
#
# ⛔ AND WHICH TREE IT IS IS NOT ASSUMED: IT IS CLASSIFIED. «commercial/ is not there» is also what is seen
# in a half-cloned hub, in a partial checkout or if someone deletes the directory — and as it
# stood, those three cases came out SKIP 0: the leg kept quiet exactly when it was needed most. It was
# raised by the sol max contrast as F-04. The house classifier is asked, which already knows how to
# tell an export from a hub by the mark the export stamps; a THIRD definition of
# «public tree» here would be the copy that this whole contract came to close.
if [ ! -d "$W" ]; then
	CLASSIFIER="$ROOT/scripts/hub-leg.sh"
	[ -x "$CLASSIFIER" ] || cannot "neither commercial/license-worker nor $CLASSIFIER is available; cannot classify this tree"
	CLASE="$("$CLASSIFIER" --classify 2>/dev/null)" || CLASE=""
	case "$CLASE" in
	public)
		echo "check-publisher-contract: SKIP — classified public tree (commercial/ is correctly absent)"
		exit 0
		;;
	hub)
		echo "check-publisher-contract: FAIL — classified development tree is missing commercial/license-worker." >&2
		echo "  This input is required in the development repository; the checkout is incomplete or it was deleted." >&2
		echo "  The previous SKIP 0 hid this defect exactly when the check was needed (F-04)." >&2
		exit 1
		;;
	*)
		cannot "commercial/license-worker is absent and the classifier cannot identify this tree (returned '${CLASE:-nothing}')"
		;;
	esac
fi
[ -r "$CONTRACT" ] || cannot "cannot find $CONTRACT; generate it with 'npm run contract:publisher'"
[ -r "$GEN" ] || cannot "cannot find generator $GEN"
command -v node >/dev/null 2>&1 || cannot "node is not in PATH"

TMP="$(mktemp -d "${TMPDIR:-/tmp}/pubcontract.XXXXXX")" || cannot "cannot create a temporary directory"
trap 'rm -rf "$TMP"' EXIT INT TERM

# ────────────────────────────────────────────────────────────────────────────────────────────────
# measure <label> <tree_root> — checks ONE tree. Exits 0 clean, 1 finding, 2 could not look.
#
# This leg measures a TREE that it is given, not «the place where I am». That is what allows measuring the commit
# that the push is going to send instead of the dirty bytes of the worktree (F-02 of the sol max contrast).
# ────────────────────────────────────────────────────────────────────────────────────────────────
n_measured=0
measure() {
	local label="$1" tree_root="$2"
	local w="$tree_root/commercial/license-worker"
	local contract="$w/contracts/publisher.gen.json"
	local gen="$w/scripts/gen-publisher-contract.ts"
	local pub="$tree_root/scripts/publish-enterprise-artifacts.sh"

	if [ ! -d "$w" ]; then
		echo "check-publisher-contract: [$label] SKIP — commercial/license-worker is absent"
		return 0
	fi
	[ -r "$contract" ] || { echo "check-publisher-contract: [$label] FAIL — commercial/license-worker exists but the contract is missing ($contract)." >&2; return 1; }
	[ -r "$gen" ] || { echo "check-publisher-contract: [$label] ⛔ COULD NOT CHECK: cannot find generator $gen" >&2; return 2; }

	# ⛔ THE GENERATOR WRITES TO THE TEMP DIRECTORY, NOT TO THE TREE. Until 2026-09-02 this leg deleted
	# the worktree's contract, regenerated IN PLACE and restored it afterwards: during those
	# milliseconds the tree was half-done, and if the process died in between (a Ctrl-C, an OOM)
	# the contract was left DELETED. The contrast raised it as F-02/F-07.
	local nuevo="$TMP/regen-$n_measured.json"
	n_measured=$((n_measured + 1))
	# ⛔ IT IS INVOKED BY ITS FULL PATH, not with a `cd` in front. With `cd "$w" && node
	# scripts/gen-publisher-contract.ts`, the export closure verifier resolves that string
	# from the ROOT and sees a path that does not exist — and declaring it hub-only does not work either, because
	# then it complains that the declared path does not exist. Naming the real file fixes
	# both things. It is possible since the generator takes its root from `import.meta.url` (F-08): it no
	# longer depends on the directory it is called from.
	if ! node "$gen" "$nuevo" >"$TMP/gen.out" 2>"$TMP/gen.err"; then
		echo "check-publisher-contract: [$label] ⛔ COULD NOT CHECK: generator failed: $(head -1 "$TMP/gen.err" 2>/dev/null)" >&2
		return 2
	fi
	# The blind-green guard, without touching the tree: a generator that exits 0 and writes nothing would leave the
	# comparison without a subject, and «nothing ran» cannot be read as «identical». Measured on 2026-09-02
	# on this very leg: with the file being compared against itself, it came out CLEAN with the generator
	# broken.
	if [ ! -s "$nuevo" ]; then
		echo "check-publisher-contract: [$label] ⛔ COULD NOT CHECK: generator exited 0 but wrote no contract; nothing to compare" >&2
		return 2
	fi

	# ⛔ AND NOW THE OTHER SIDE OF THE CONTRACT: THAT THE CONSUMER KNOWS HOW TO READ IT. Until today this leg
	# compared the producer WITH ITSELF and said CLEAN while the publisher was broken — it was
	# found by the sol max contrast (F-01) and reproduced: the JSON moved to its definitive schema
	# (`releaseShape.regexEre`, `setSlugs`) and the reader kept asking for the old names, so
	# EVERY invocation died on the first validation. A gate that only looks at one side does not watch a
	# contract: it watches a file.
	#
	# ⛔ THE KEYS ARE DERIVED FROM THE PUBLISHER ITSELF, they are not written here. A second list would be
	# the copy that this whole contract came to close: if someone adds a new read to the
	# publisher, this check demands it without anybody noting it down.
	if [ -r "$pub" ]; then
		local keys missing_inputs k
		keys="$(grep -oE 'leer_contrato [A-Za-z_][A-Za-z_.]*' "$pub" | awk '{print $2}' | sort -u)"
		if [ -z "$keys" ]; then
			echo "check-publisher-contract: [$label] ⛔ COULD NOT CHECK: cannot determine which keys the publisher consumes" >&2
			return 2
		fi
		missing_inputs=""
		while IFS= read -r k; do
			[ -n "$k" ] || continue
			python3 -c 'import json,sys
d = json.load(open(sys.argv[1], encoding="utf-8"))
v = d
for part in sys.argv[2].split("."):
    if not isinstance(v, dict) or part not in v:
        sys.exit(3)
    v = v[part]' "$contract" "$k" || missing_inputs="$missing_inputs $k"
		done <<-EOF
		$keys
		EOF
		if [ -n "$missing_inputs" ]; then
			echo "check-publisher-contract: [$label] FAIL — publisher reads keys missing from the contract:$missing_inputs" >&2
			echo "  The contract and its consumer differ. Keys requested by the publisher:" >&2
			printf '    %s\n' $keys >&2
			echo "  Fix: align the schema in scripts/publish-enterprise-artifacts.sh or regenerate" >&2
			echo "  the contract. A contract its consumer cannot read is unusable." >&2
			return 1
		fi
		echo "check-publisher-contract: [$label] publisher reads $(printf '%s\n' $keys | wc -l | tr -d ' ') key(s); the contract includes them all."
	fi

	if cmp -s "$contract" "$nuevo"; then
		echo "check-publisher-contract: [$label] CLEAN — contract matches its generator's output."
		return 0
	fi
	echo "check-publisher-contract: [$label] FAIL — committed contract differs from the generator's output." >&2
	echo "  An authoritative source changed without regeneration. Difference:" >&2
	diff "$contract" "$nuevo" | head -20 >&2
	cmp "$contract" "$nuevo" 2>&1 | head -2 | sed 's/^/  /' >&2
	echo "  Fix: cd commercial/license-worker && npm run contract:publisher, then commit the JSON." >&2
	return 1
}

# ────────────────────────────────────────────────────────────────────────────────────────────────
# ⛔ WHICH TREE IS MEASURED. The worktree is NOT what the push sends: it is the COMMITS of the tips. A
# regenerated and uncommitted contract gave CLEAN here while the commit that traveled carried the
# old one, and the other way around — a dirty tree turned a perfectly healthy push red. It was raised by the sol max
# contrast as F-02, and the cure it names is this one: measure the tips of `OLIVARES_PUSH_REFS_FILE`,
# which is the file that the hook already exports and that other legs of this house read.
#
# When there is no push (a manual run, `task lint:publisher-contract`) there are no tips to read and the
# worktree is measured, which there IS the correct subject. It is said which of the two was done: a verdict
# that does not say which tree it was taken over cannot be reproduced.
# ────────────────────────────────────────────────────────────────────────────────────────────────
extract_tip() { # extract_tip <oid> <dest> -> 0 if it left something
	local oid="$1" dest="$2" path left_any=1
	mkdir -p "$dest" || return 1
	for path in commercial/license-worker scripts/publish-enterprise-artifacts.sh; do
		git -C "$ROOT" cat-file -e "$oid:$path" 2>/dev/null || continue
		git -C "$ROOT" archive "$oid" "$path" 2>/dev/null | tar -x -C "$dest" 2>/dev/null && left_any=0
	done
	return $left_any
}

worst=0
note_worst() { [ "$1" -gt "$worst" ] && worst="$1"; return 0; }

if [ -n "${OLIVARES_PUSH_REFS_FILE:-}" ] && [ -r "${OLIVARES_PUSH_REFS_FILE}" ] \
	&& command -v git >/dev/null 2>&1 && command -v tar >/dev/null 2>&1; then
	tips=0
	while read -r _lref loid _rref _roid; do
		[ -n "${loid:-}" ] || continue
		# A deletion (all-zero oid) brings no tree to measure.
		case "$loid" in *[!0]*) ;; *) continue ;; esac
		tips=$((tips + 1))
		d="$TMP/tip-$tips"
		if ! extract_tip "$loid" "$d"; then
			echo "check-publisher-contract: [${loid:0:12}] SKIP — this commit contains neither the worker nor the publisher"
			continue
		fi
		measure "${loid:0:12}" "$d"; note_worst $?
	done <"$OLIVARES_PUSH_REFS_FILE"
	if [ "$tips" -eq 0 ]; then
		echo "check-publisher-contract: SKIP — push carries no tips with trees (deletions only)"
		exit 0
	fi
	echo "check-publisher-contract: measured $tips pushed tip(s), not the worktree."
	exit "$worst"
fi

measure "worktree" "$ROOT"; note_worst $?
exit "$worst"
