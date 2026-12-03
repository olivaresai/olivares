#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-disk-residue.sh - flags families of temporary files that DESERVE THEIR OWNER'S LOOK.
#
# CENSUS-SUBJECT: external
#   Its subject is THE BOX (the TMPDIRs), not the repository. That is why it is NOT a hook leg: passing
#   over a clean tree says nothing about a dirty box. Run it when a session closes.
#
# ⛔ THE VERDICT IS CALLED SUSPICION AND NOT LEAK, AND THAT IS NOT CAUTION: IT IS WHAT THE PREDICATE MEASURES.
# The earlier version claimed "it has no false positives by construction". An independent
# contrast of 2026-09-02 REFUTED IT BY EXECUTION, reproducing both directions of the error:
# it accused a live producer that had no open descriptors at the instant of the snapshot, it accused
# 120 entries that had already been DELETED saying they "are still there", and it acquitted 119 orphans
# because ONE sibling was alive. Its verdict was NO-LAND and it was right.
#
# WHAT WAS FIXED, point by point, and what was NOT:
#   . roots canonicalized and DEDUPLICATED  -> `TMPDIR=/tmp` no longer counted `/tmp` twice
#   . TWO snapshots of /proc, before and after, and the UNION is taken -> closes half of the race interval
#   . /proc/PID/exe is also censused, and a live path covers the entry that CONTAINS it
#   . the live ENTRY is excluded, not the whole family; n and bytes are recomputed without it
#   . existence is revalidated at decision time: what disappeared is not counted nor claimed to still be there
#   . bytes deduplicate by (st_dev, st_ino): a hard link is not counted twice
#   . what is unreadable is NOT turned into zero: it degrades to the third answer
#   . the family carries its ROOT in the key: two roots are not summed into a false family
#   . the FIRST-LEVEL census is counted PER ROOT and not with a boolean; each `find` writes to ITS OWN
#     temporary file and is only attached if it ends 0; any root not enumerated whole ends in 2
#     BEFORE the analysis. Added on 2026-09-05 by an independent review,
#     which reproduced the opposite defect: a healthy root erased the failure of another and a partial listing
#     was analyzed as complete, that is CLEAN after omitting a root that was requested.
#   . NOT fixed, and said so: without a registry of gate activity (PID + root) or without an age
#     window, cardinality and size cannot give a categorical verdict. Hence SUSPICION.
#
# ⚠ AND A LIMIT OF THE CONSUMER, measured by the same contrast: `task disk:residue` FLATTENS 1 and 2
# to 201. Whoever needs to tell "finding" from "could not look" has to invoke this script
# directly, not the task.
#
#   0  CLEAN          no family passes the thresholds over what could be read
#   1  SUSPICION      a family deserves its owner's look
#   2  COULD NOT LOOK any requested root not enumerated whole, no root enumerated,
#                     non-numeric threshold, or partial read of the descendants
set -u

N_MIN="${OLIVARES_RESIDUE_MIN_COUNT:-20}"
MIB_MIN="${OLIVARES_RESIDUE_MIN_MIB:-50}"
N_SOLO="${OLIVARES_RESIDUE_COUNT_ONLY:-100}"
RAIZ="${OLIVARES_CLONE:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"

if [ "${1:-}" = "--selftest" ]; then
	exec bash "$(dirname "${BASH_SOURCE[0]}")/test-disk-residue.sh"
fi

lista="$(mktemp "${TMPDIR:-/tmp}/residue-list.XXXXXX" 2>/dev/null)" || {
	echo "check-disk-residue: COULD NOT CHECK - cannot create a separate temporary directory." >&2
	exit 2
}
vivos="$(mktemp "${TMPDIR:-/tmp}/residue-live.XXXXXX" 2>/dev/null)" || {
	rm -f "$lista"
	echo "check-disk-residue: COULD NOT CHECK - cannot create a separate temporary directory." >&2
	exit 2
}
# ONE single trap with ALL the files and armed here: `trap` replaces, it does not accumulate. It is the rule
# this script exists to watch, applied to itself. `parcial` is the PER-ROOT temporary of the census
# below: it is declared empty so the trap covers it from now on, even before it exists.
parcial=""
trap 'rm -f "$lista" "$vivos" "${parcial:-}"' EXIT

foto_vivos() {
	{
		find /proc -maxdepth 3 -path '/proc/[0-9]*/fd/*' -type l -printf '%l\n' 2>/dev/null
		find /proc -maxdepth 2 -path '/proc/[0-9]*/cwd' -type l -printf '%l\n' 2>/dev/null
		find /proc -maxdepth 2 -path '/proc/[0-9]*/exe' -type l -printf '%l\n' 2>/dev/null
	} 2>/dev/null
}

# FOTO 1, antes de censar.
foto_vivos >"$vivos"

# --- FIRST-LEVEL CENSUS. The contract, and it is NOT the same for the two sources of roots:
#
#   . EXPLICIT (`OLIVARES_RESIDUE_DIRS`): each one is an OBLIGATION of this invocation. If it cannot
#     be enumerated WHOLE (it does not exist, is not a directory, cannot be read, does not canonicalize,
#     or `find` does not end 0) the inspection is PARTIAL and the global verdict is 2. It does not pretend to
#     have looked at a root that is not there: it says it was requested and could not be done.
#   . BY DEFAULT (`TMPDIR` and `/tmp`): they are CANDIDATES of this box, not requests. One that DOES NOT
#     EXIST is not a failure (it is simply not a root of this box) and it is NAMED in the
#     diagnostic instead of disappearing. One that EXISTS and cannot be enumerated IS a failure: there
#     is a real blind spot there. And if no root is left enumerated, there is no verdict to give.
#
# ⛔ THIS WAS A SINGLE BOOLEAN `mirado` ("looked"), AND AN INDEPENDENT REVIEW of 2026-09-05 over
# `0525eed8e1` REFUTED IT BY EXECUTION. ANY root that ended 0 set it to 1, so
# ONE HEALTHY ROOT ERASED THE FAILURE OF ANOTHER. Reproduced by two different mechanisms:
#
#   . a requested root with `chmod 000`  -> rc 2 on its own; with an empty root beside it, rc 0 CLEAN
#   . a `find` that emits valid records and ends 1 -> rc 2 on its own; with a healthy root beside it,
#     rc 0 CLEAN **and also analyzing the partial listing**, which had already been added to `lista`
#
# A categorical CLEAN after omitting a root that was requested is exactly what this script
# exists not to do. Three things close it: it counts PER ROOT and not with a boolean; each
# `find` writes to ITS OWN temporary file and is attached only if it ends 0; and any failure ends in 2
# BEFORE the analysis is called, because a suspicion over a census with holes is not a verdict.
if [ -n "${OLIVARES_RESIDUE_DIRS:-}" ]; then
	# With explicit roots the given list rules: the default ones are not added.
	fuente=explicitas
	crudas="$(printf '%s\n' "$OLIVARES_RESIDUE_DIRS" | tr ' ' '\n' | sed '/^$/d' | sort -u)"
else
	fuente=defecto
	crudas="$(printf '%s\n%s\n' "${TMPDIR:-/tmp}" '/tmp' | sed '/^$/d' | sort -u)"
fi

# `sort -u` over the RAW paths and another over the CANONICAL ones: repeating the same root (with the same
# spelling or another) does not create a second obligation or duplicate the census. That does not change.
incompleto=0    # roots that were NOT enumerated whole; >0 forces 2
ausentes=0      # default candidates that do not exist: not a failure, but they are named
motivos=""      # aggregated diagnostic: paths and reasons, NEVER the content of the temporaries
canonicas=""

anota() { motivos="$motivos    $1"$'\n'; }

while IFS= read -r d; do
	[ -n "$d" ] || continue
	if [ ! -e "$d" ]; then
		if [ "$fuente" = defecto ]; then
			ausentes=$((ausentes + 1))
			anota "$d: does not exist. This is a default candidate, not a root on this machine."
		else
			incompleto=$((incompleto + 1))
			anota "$d: REQUESTED but does not exist. Cannot inspect a missing path."
		fi
		continue
	fi
	if [ ! -d "$d" ]; then
		incompleto=$((incompleto + 1))
		anota "$d: exists but is not a directory."
		continue
	fi
	if [ ! -r "$d" ]; then
		incompleto=$((incompleto + 1))
		anota "$d: exists but this reader cannot read it."
		continue
	fi
	c="$(cd "$d" 2>/dev/null && pwd -P)" || c=""
	if [ -z "$c" ]; then
		incompleto=$((incompleto + 1))
		anota "$d: could not resolve its canonical path (cd/pwd -P)."
		continue
	fi
	canonicas="$canonicas$c"$'\n'
done <<<"$crudas"
canonicas="$(printf '%s' "$canonicas" | sed '/^$/d' | sort -u)"

enumeradas=0
while IFS= read -r d; do
	[ -n "$d" ] || continue
	# ONE temporary PER ROOT. Before, `find` wrote straight into `lista`, so a failure in the middle of
	# enumeration left inside the records it had managed to emit and the analysis
	# took them for a complete census. That it produced lines does NOT mean it enumerated whole.
	parcial="$(mktemp "${TMPDIR:-/tmp}/residue-root.XXXXXX" 2>/dev/null)" || {
		parcial=""
		incompleto=$((incompleto + 1))
		anota "$d: could not create the temporary inventory file."
		continue
	}
	if find "$d" -maxdepth 1 -mindepth 1 -printf "$d\t%p\n" >"$parcial" 2>/dev/null; then
		if cat "$parcial" >>"$lista"; then
			enumeradas=$((enumeradas + 1))
		else
			incompleto=$((incompleto + 1))
			anota "$d: could not incorporate the complete temporary inventory file."
		fi
	else
		incompleto=$((incompleto + 1))
		anota "$d: `find` did not exit 0. Its partial output is discarded without analysis."
	fi
	rm -f "$parcial"
	parcial=""
done <<<"$canonicas"

if [ "$incompleto" -ne 0 ] || [ "$enumeradas" -eq 0 ]; then
	{
		if [ "$enumeradas" -eq 0 ]; then
			echo "check-disk-residue: COULD NOT CHECK - no root fully enumerated."
		else
			echo "check-disk-residue: COULD NOT CHECK - partial inspection:" \
				"$enumeradas fully enumerated, $incompleto not enumerated."
		fi
		printf '%s' "$motivos"
		echo "  A readable root does not compensate for an unreadable one. An incomplete scan"
		echo "  cannot support a definitive verdict, so this check exits 2."
	} >&2
	exit 2
fi
if [ "$ausentes" -ne 0 ]; then
	# It is not a failure, and that is why it does not change the exit code; but disappearing silently is
	# exactly the defect this block corrects, so it is named.
	{
		echo "check-disk-residue: $ausentes default candidate(s) missing:"
		printf '%s' "$motivos"
	} >&2
fi

# SNAPSHOT 2, after censusing: the UNION is taken. A process that opened in between appears here, and
# a single snapshot would have left it out. It does not close the whole race (that requires an
# activity registry), but it closes the half that can be closed without changing the model.
foto_vivos >>"$vivos"

RAIZ="$RAIZ" \
	OLIVARES_RESIDUE_MIN_COUNT="$N_MIN" \
	OLIVARES_RESIDUE_MIN_MIB="$MIB_MIN" \
	OLIVARES_RESIDUE_COUNT_ONLY="$N_SOLO" \
	python3 "$(dirname "${BASH_SOURCE[0]}")/lib/disk-residue.py" "$lista" "$vivos"
