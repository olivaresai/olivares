#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-disk-residue.sh — tests for check-disk-residue.sh.
# Cases 9-16 lock down defects reproduced by the model max on 2026-09-02. Cases
# 12 and 14 kill the surviving mutants that ignore directory weight or invent attribution.
# Run 33965105298 on 2026-09-05 added 12-bis: chmod 000 did not establish unreadability
# for the actual reader. Measure every fixture precondition before asserting results.
# Blocks 17-27 (twelve cases, including 23's control) cover the production first-level
# enumeration defect: one successful root erased another's failure, and partial find
# output was treated as complete. the model reproduced it on 0525eed8e1, 2026-09-05
# (review/first-level-enumeration-followup.md). Cover its acceptance table row by row:
# five cases fail on the old watcher; the others preserve exact 0/1 behavior.
# Acceptance controls matter: false accusations against running gates discourage use.
set -u
GATE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/check-disk-residue.sh"
cases=0
failures=0
skipped=0

new_dir() { mktemp -d "${TMPDIR:-/tmp}/residue-test.XXXXXX"; }

# A long path segment, to dig deep with few `mkdir`s. 200 < NAME_MAX (255) on tmpfs,
# ext4 and overlayfs, which are the three file systems this battery runs on.
SEG="$(printf '%0200d' 0 | tr 0 p)"

# THE WATCHER'S READER, ASKED DIRECTLY: can it traverse this ENTIRE path? It is the same
# `os.walk` with `onerror` that `peso()` uses in scripts/lib/disk-residue.py, so it answers for the
# REAL access of this process on this box, not for some permission bits.
#   0  it gets stuck (there is a traversal error)   1  it traverses it entirely   2  could not measure
reader_stuck() { # <path>
	local rc=0
	python3 - "$1" <<-'PY' || rc=$?
	import os, sys
	errs = []
	for _ in os.walk(sys.argv[1], onerror=lambda e: errs.append(e)):
	    pass
	sys.exit(0 if errs else 1)
	PY
	case "$rc" in
	0 | 1) return "$rc" ;;
	*) return 2 ;;
	esac
}

# A descendant that NO reader can traverse, whatever privileges it has: the chain
# exceeds PATH_MAX and the kernel rejects the name in `getname()` with ENAMETOOLONG, BEFORE looking at
# permissions or capabilities. No `root` helps there, which is exactly what `chmod 000` did not give.
# It digs in chunks and RE-MEASURES after each one: the depth is DERIVED from PATH_MAX and then
# checked, instead of fixing a magic number and trusting it.
dig_unreadable() { # <entry> -> 0 if, when finished, the reader cannot traverse it
	local entry="$1" pmax chunk round
	pmax="$(getconf PATH_MAX "$entry" 2>/dev/null)"
	case "$pmax" in
	'' | *[!0-9]*) pmax=4096 ;;
	esac
	chunk=$((pmax / ${#SEG} + 6))
	for round in 1 2 3; do
		(
			cd "$entry" 2>/dev/null || exit 1
			while cd "$SEG" 2>/dev/null; do :; done
			n=0
			while [ "$n" -lt "$chunk" ]; do
				mkdir "$SEG" 2>/dev/null && cd "$SEG" 2>/dev/null || exit 1
				n=$((n + 1))
			done
			head -c 4096 /dev/zero >blob 2>/dev/null || exit 1
		) || return 1
		reader_stuck "$entry" && return 0
	done
	return 1
}

# The REAL `find`, at an ABSOLUTE path. Used by the premise probes and the laboratory shim.
FIND_REAL="$(command -v find)"

# Does this reader enumerate the ENTIRE root? It is the first-level census question, asked with the
# same `find` the watcher uses. No root case assumes that its condition got set up.
root_enumerable() { # <root>
	"$FIND_REAL" "$1" -maxdepth 1 -mindepth 1 -printf '%p\n' >/dev/null 2>&1
}

# A laboratory `find` that emits VALID records and THEN fails — find's documented
# contract: it reports what it could and exits != 0. It lives ONLY in this battery and is injected through PATH in the
# case's invocation: the production script has no, and must not have any, variable to
# substitute its `find`. And it works with and without privileges, which is what a `chmod 000` does not give.
#
# ⛔ ABSOLUTE PATH, AND IT IS CHECKED. A shim called `find` that delegates to plain `find` finds
# ITSELF through PATH. Measured today while setting up this probe: a recursive `exec`, a process
# spinning at 100 % CPU and never finishing. A case that hangs the battery is worse than one that
# fails, so the premise is verified before writing the shim.
#
# ⛔ AND THE SHIM CANNOT LIVE JUST ANYWHERE: `/tmp` and `/dev/shm` are mounted NOEXEC on
# this box, and there `chmod +x` sets the bit but `access(X_OK)` still says no — so
# bash SKIPS the shim in its PATH search and runs the real `find` WITHOUT SAYING ANYTHING. Measured
# on 2026-09-05 running the battery with TMPDIR=/tmp: three cases gave rc 1 instead of 2 and the
# failure looked like the watcher's when it was the MOUNT's. That is why the base is chosen by EXECUTING a probe,
# like the `tmpdir` step of mainline-ci does, and then the shim is checked by running it.
SHIM_DIR=""
trap 'rm -rf -- "${SHIM_DIR:-}"' EXIT   # every exit, success or not
seed_shim() { # -> 0 and leaves the shim in $SHIM_DIR; 1 if there is nowhere to execute it
	SHIM_DIR=""
	case "$FIND_REAL" in
	/*) : ;;
	*) return 1 ;;
	esac
	local base dir probed
	for base in "${TMPDIR:-/tmp}" "${HOME:-}" /var/tmp; do
		[ -n "$base" ] && [ -d "$base" ] || continue
		dir="$(mktemp -d "$base/residue-shim.XXXXXX" 2>/dev/null)" || continue  # mktemp-keep: dir handed over as SHIM_DIR, which the EXIT trap removes
		{
			printf '#!/usr/bin/env bash\n'
			# Test-only projection: keep default root discovery, but enumerate owned entries.
			# The real find and Python reader still inspect those entries and their descendants.
			printf 'root="${1:-}"\n'
			printf 'if [ -n "${RESIDUE_TEST_MAP_ROOT:-}" ] && [ "$root" = "$RESIDUE_TEST_MAP_ROOT" ]; then\n'
			printf '\tprintf "%%s\\n" "$root" >>"${RESIDUE_TEST_MAP_LOG:?}" || exit 74\n'
			printf '\tshift; set -- "${RESIDUE_TEST_MAP_TO:?}" "$@"\n'
			printf 'fi\n'
			printf 'if [ "$root" = "${FAULT_ROOT:?}" ]; then\n'
			printf '\t%s "$@"\n' "$FIND_REAL"
			printf '\texit 1\n'
			printf 'fi\n'
			printf 'exec %s "$@"\n' "$FIND_REAL"
		} >"$dir/find" 2>/dev/null || { rm -rf "$dir"; continue; }
		chmod +x "$dir/find" 2>/dev/null || { rm -rf "$dir"; continue; }
		# IT IS CHECKED BY EXECUTING, not by looking at the bit: on a noexec mount the bit is there and
		# execution is not. It is asked to delegate on the shim's own directory.
		probed="$(FAULT_ROOT=/dev/null "$dir/find" "$dir" \
			-maxdepth 0 -printf x 2>/dev/null)"
		if [ "$probed" = x ]; then
			SHIM_DIR="$dir"
			return 0
		fi
		rm -rf "$dir"
	done
	return 1
}

# A case that CANNOT set up its condition DECLARES itself skipped and is counted apart: neither a silent green
# nor a red over something that is not the subject. The final summary says so.
skip_case() { # <name> <reason>
	skipped=$((skipped + 1))
	printf 'skip %s: %s\n' "$1" "$2"
}
# Like `expect`, but it also requires that a text NOT come out. It is needed for the case that tests that
# a PARTIAL output is not analyzed: what shows it was not analyzed is that its family is not
# named anywhere.
#
# ⛔ And the forbidden text is the FAMILY NAME, never the word «SUSPICION»: the watcher's own
# diagnostic says «a CLEAN or a SUSPICION here would be a categorical verdict», so
# searching for that word matches its PROSE and not its verdict. Measured today: a first version
# of this probe gave a false FAIL for exactly that.
expect_and_never() { # <name> <dir> <rc> <text-that-MUST> <text-that-MUST-NOT> [VAR=val ...]
	local name="$1" dir="$2" want="$3" must_say="$4" must_not="$5"
	shift 5
	local out rc
	cases=$((cases + 1))
	out="$(env OLIVARES_RESIDUE_DIRS="$dir" "$@" bash "$GATE" 2>&1)"
	rc=$?
	if [ "$rc" != "$want" ]; then
		printf 'FAIL %s: expected rc %s, got %s\n' "$name" "$want" "$rc"
		printf '%s\n' "$out" | sed 's/^/        /' | head -4
		failures=$((failures + 1))
		return
	fi
	case "$out" in
	*"$must_say"*) ;;
	*)
		printf 'FAIL %s: rc %s, but never said: %s\n' "$name" "$rc" "$must_say"
		printf '%s\n' "$out" | sed 's/^/        /' | head -4
		failures=$((failures + 1))
		return
		;;
	esac
	case "$out" in
	*"$must_not"*)
		printf 'FAIL %s: rc %s, but said what it should NOT: %s\n' "$name" "$rc" "$must_not"
		printf '%s\n' "$out" | sed 's/^/        /' | head -4
		failures=$((failures + 1))
		;;
	*) printf 'ok    %s\n' "$name" ;;
	esac
}

expect() { # <name> <dir> <rc> <text> [VAR=val ...]
	local name="$1" dir="$2" want="$3" txt="$4"
	shift 4
	local out rc
	cases=$((cases + 1))
	out="$(env OLIVARES_RESIDUE_DIRS="$dir" "$@" bash "$GATE" 2>&1)"
	rc=$?
	if [ "$rc" != "$want" ]; then
		printf 'FAIL %s: expected rc %s, got %s\n' "$name" "$want" "$rc"
		printf '%s\n' "$out" | sed 's/^/        /' | head -4
		failures=$((failures + 1))
		return
	fi
	case "$out" in
	*"$txt"*) printf 'ok    %s\n' "$name" ;;
	*)
		printf 'FAIL %s: correct rc %s, but the verdict never said: %s\n' "$name" "$rc" "$txt"
		printf '%s\n' "$out" | sed 's/^/        /' | head -5
		failures=$((failures + 1))
		;;
	esac
}

# Exercise the unchanged default discovery path: TMPDIR plus canonical /tmp.
# Only /tmp's find input is mapped to an owned directory. Its output names real
# fixture entries, so neither recursive readability nor the 0/1/2 reader is mocked.
expect_default() { # <name> <fixture> <rc> <text>
	local name="$1" fixture="$2" want="$3" text="$4" out rc
	cases=$((cases + 1))
	: >"$fixture/mapped.log"
	out="$(env -u OLIVARES_RESIDUE_DIRS TMPDIR="$fixture/scratch" \
		PATH="$SHIM_DIR:$PATH" FAULT_ROOT=/no-residue-test-fault \
		RESIDUE_TEST_MAP_ROOT="$troot" RESIDUE_TEST_MAP_TO="$fixture/mapped" \
		RESIDUE_TEST_MAP_LOG="$fixture/mapped.log" bash "$GATE" 2>&1)"
	rc=$?
	if [ "$(cat "$fixture/mapped.log")" != "$troot" ]; then
		printf 'FAIL %s: default /tmp was not enumerated exactly once through the fixture\n' "$name"
		failures=$((failures + 1))
	elif [ "$rc" != "$want" ] || [ "${out#*"$text"}" = "$out" ]; then
		printf 'FAIL %s: expected rc %s and %s, got rc %s\n' "$name" "$want" "$text" "$rc"
		printf '%s\n' "$out" | sed 's/^/        /' | head -4
		failures=$((failures + 1))
	else
		printf 'ok    %s\n' "$name"
	fi
}

# --- 1. Suspicion on both axes.
d="$(new_dir)"
for i in $(seq 100 124); do head -c 3000000 /dev/zero >"$d/leak.a${i}bcd"; done
expect "suspicion based on count AND size" "$d" 1 "leak.XXXXXX"
rm -rf "$d"

# --- 2. DOES NOT FIRE: same family without weight.
d="$(new_dir)"
for i in $(seq 100 124); do printf 'x' >"$d/small.a${i}bcd"; done
expect "same family without size: CLEAN" "$d" 0 "CLEAN"
rm -rf "$d"

# --- 3. Suspicion by COUNT alone. It is the measured `hubgate` case: 425 files and 3.9 MiB.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/counted.a${i}bcd"; done
expect "suspicion based on count even without size" "$d" 1 "counted.XXXXXX"
rm -rf "$d"

# --- 4. DOES NOT FIRE: a large cache with ONE entry.
d="$(new_dir)"
mkdir -p "$d/a-large-cache"
head -c 80000000 /dev/zero >"$d/a-large-cache/blob"
expect "a large cache with one entry: CLEAN" "$d" 0 "CLEAN"
rm -rf "$d"

# --- 5. DOES NOT FIRE: entry with an open descriptor.
d="$(new_dir)"
for i in $(seq 100 229); do printf 'x' >"$d/inuse.a${i}bcd"; done
sleep 25 <"$d/inuse.a100bcd" &
live=$!
sleep 1
expect "open descriptor: that entry is not residue" "$d" 0 "CLEAN" \
	OLIVARES_RESIDUE_COUNT_ONLY=200
kill "$live" 2>/dev/null; wait "$live" 2>/dev/null
rm -rf "$d"

# --- 6. Third answer: no readable TMPDIR.
expect "nonexistent TMPDIR: COULD NOT CHECK" "/does-not-exist-for-the-suite" 2 "COULD NOT CHECK"

# --- 7. Attribution with file:line.
# ⛔ THE FIXTURE'S PRODUCER HAS TO TRAVEL WITH THE TREE. Until 2026-09-16 the family was
#    `exportcheck.*`, whose producer (`check-export-closure.sh`) the export CURES: in the
#    published tree the attribution answered «UNATTRIBUTED (no script in the tree creates that
#    template)» and this case, and 14, came out red in the mirror's `hook-only-legs` (mainline-ci
#    35127694552 on olivares.preprod, hosted). The family is now `residue-list.*`, which the
#    gate under test itself creates (`check-disk-residue.sh`), present in the source repository and in the export.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/residue-list.a${i}bcd"; done
expect "attributes to the producer with file:line" "$d" 1 "check-disk-residue.sh:"
rm -rf "$d"

# --- 8. And when it cannot attribute, it says so.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/fabricated.a${i}bcd"; done
expect "no producer in the tree: reports it" "$d" 1 "producer is outside the tree"
rm -rf "$d"

# --- 9. F-02: ONE live sibling does NOT absolve the orphans. The contrast created 120, held one and
#        got CLEAN; on closing that single descriptor, LEAK, without changing any file.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/f02.a${i}bcd"; done
sleep 25 <"$d/f02.a100bcd" &
live=$!
sleep 1
expect "one live sibling does not clear the 119 orphans" "$d" 1 "f02.XXXXXX" \
	OLIVARES_RESIDUE_COUNT_ONLY=100
kill "$live" 2>/dev/null; wait "$live" 2>/dev/null
rm -rf "$d"

# --- 10. F-01: a `cwd` in a DESCENDANT holds the entry that contains it.
d="$(new_dir)"
for i in $(seq 100 219); do mkdir -p "$d/f01.a${i}bcd"; done
mkdir -p "$d/f01.a100bcd/sub"
(cd "$d/f01.a100bcd/sub" && sleep 25) &
live=$!
sleep 1
expect "a cwd in a descendant keeps its entry alive" "$d" 1 "119" OLIVARES_RESIDUE_COUNT_ONLY=100
kill "$live" 2>/dev/null; wait "$live" 2>/dev/null
rm -rf "$d"

# --- 11. F-03: the duplicated root is NOT counted twice.
d="$(new_dir)"
for i in $(seq 100 159); do head -c 1000000 /dev/zero >"$d/f03.a${i}bcd"; done
expect "repeated root: does not duplicate the census (CLEAN)" "$d $d" 0 "CLEAN" \
	OLIVARES_RESIDUE_MIN_COUNT=100 OLIVARES_RESIDUE_COUNT_ONLY=100
rm -rf "$d"

# --- 12. F-05 and MUTANT M1: a descendant the reader CANNOT TRAVERSE is not worth zero MiB; it is
#         the third answer. It kills the mutant "peso(directory) returns 0" and the mutant "the
#         os.walk error is swallowed without counting": both give CLEAN where this demands rc 2.
#
# ⛔ UNTIL 2026-09-05 THIS CASE SET UP ITS CONDITION WITH `chmod 000`, AND THAT IS NOT UNREADABILITY:
# it is a DAC refusal, and DAC does not apply to a reader with CAP_DAC_OVERRIDE or with
# CAP_DAC_READ_SEARCH. These runners' service runs as root (the workflow itself says so,
# `.github/workflows/mainline-ci.yml:641` and `:2292`: «the runner service runs with HOME=/root»),
# so in run 33965105298 (job 101303747425, step 23 `leg-disk-residue-selftest`) the watcher
# READ all 25 directories, summed 71.5 MiB and said SUSPICION, quite rightly: rc 1 where the case
# demanded 2. The watcher did not fail: the CASE's premise did, taking a permission as denied without
# measuring it. Reproduced in both directions on 2026-09-05 on this tree, with the same
# template and the same watcher: reader denied -> rc 2 and «25 unreadable entry(ies)»; reader NOT
# denied -> rc 1 and «25 x f05.XXXXXX  71.5 MiB», which is the exact line of that run's log.
#
# The current setup depends on no privilege (PATH_MAX is cut off by the kernel before looking at
# permissions) and is also CHECKED by measuring. The DAC path is not lost because of it: it stays alive in
# 12-bis, which now asserts something in EACH branch instead of skipping the one that does not apply.
d="$(new_dir)"
mounted=0
for i in $(seq 100 124); do
	mkdir -p "$d/f05.a${i}bcd"
	dig_unreadable "$d/f05.a${i}bcd" && mounted=$((mounted + 1))
done
if [ "$mounted" -ne 25 ]; then
	# A case that cannot set up its condition is NOT counted as passed: it says so and adds a failure.
	cases=$((cases + 1))
	failures=$((failures + 1))
	printf 'FAIL unreadable descendants: could not establish the condition (%d of 25)\n' "$mounted"
else
	expect "unreadable descendants: COULD NOT CHECK, not CLEAN" "$d" 2 "COULD NOT CHECK"
fi
rm -rf "$d"

# --- 12-bis. THE DAC PATH, with its premise MEASURED. `chmod 000` denies the unprivileged owner and
#         does NOT deny root, so the watcher's CORRECT answer is different on each box. Both
#         are asserted here (a case that skips measures nothing, and it was the missing half):
#           . reader denied    -> rc 2: what could not be read is not turned into zero
#           . reader NOT denied -> rc 0 CLEAN: it read the 25 entries and CANNOT invent an
#             unreadability out of permission bits that do not apply to it
#         The second branch is the one run 33965105298 needed and did not have. And the fixture
#         weighs 100 KiB instead of 75 MB: the count decides the verdict, not the size.
d="$(new_dir)"
for i in $(seq 100 124); do
	mkdir -p "$d/f05b.a${i}bcd"
	head -c 4096 /dev/zero >"$d/f05b.a${i}bcd/blob"
	chmod 000 "$d/f05b.a${i}bcd"
done
reader_stuck "$d/f05b.a100bcd"
seen=$?
case "$seen" in
0) expect "chmod 000 that DOES deny the reader: COULD NOT CHECK" "$d" 2 "COULD NOT CHECK" ;;
1) expect "chmod 000 that does NOT deny the reader: no invented unreadability" "$d" 0 "CLEAN" ;;
*)
	cases=$((cases + 1))
	failures=$((failures + 1))
	# Assuming the answer is THE defect this case corrects: if it cannot be measured, it is a failure.
	printf 'FAIL chmod 000: could not MEASURE whether the reader is denied (rc %s)\n' "$seen"
	;;
esac
chmod -R u+rwX "$d" 2>/dev/null
rm -rf "$d"

# --- 13. Hard links: the same inode is not counted twice.
d="$(new_dir)"
head -c 3000000 /dev/zero >"$d/base.dat"
for i in $(seq 100 124); do ln "$d/base.dat" "$d/f13.a${i}bcd"; done
expect "hard links to the same inode: do not inflate size (CLEAN)" "$d" 0 "CLEAN" \
	OLIVARES_RESIDUE_COUNT_ONLY=100
rm -rf "$d"

# --- 14. MUTANT M2: a fictitious attribution must not pass. The tree's real LINE is demanded.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/residue-list.a${i}bcd"; done
out14="$(env OLIVARES_RESIDUE_DIRS="$d" bash "$GATE" 2>&1)"
cases=$((cases + 1))
if printf '%s' "$out14" | grep -q ':999999'; then
	printf 'FAIL CASE 14: attribution returned a fictitious line\n'
	failures=$((failures + 1))
elif printf '%s' "$out14" | grep -qE 'check-disk-residue\.sh:[0-9]{1,4}\b'; then
	printf 'ok    attribution cites a real line in the tree\n'
else
	printf 'FAIL CASE 14: did not cite any plausible line\n'
	printf '%s\n' "$out14" | sed 's/^/        /' | head -4
	failures=$((failures + 1))
fi
rm -rf "$d"

# --- 15. A threshold that is not a number is COULD NOT CHECK, not a silent default value.
d="$(new_dir)"
printf 'x' >"$d/x.a100bcd"
expect "nonnumeric threshold: COULD NOT CHECK" "$d" 2 "is not an integer" \
	OLIVARES_RESIDUE_MIN_COUNT=not-a-number
rm -rf "$d"

# First-level enumeration contract (cases 17-27), matching every acceptance-table row
# in review/first-level-enumeration-followup.md.
# the model measured the defect on 0525eed8e1: a single boolean let one successful
# root erase failed roots, and partial find output looked complete, returning CLEAN
# rc 0 despite omitting a requested root.
# Cases 21-23 use a fixture find that emits output then fails, independent of privilege.
# Cases 19-20 retain DAC tests with measured preconditions and assert both branches,
# like 12-bis. A reader not denied access must not be required to return rc 2.

# --- 17. Row 1: an accessible, empty root is CLEAN. A complete census over zero entries is
#         a verdict, not a gap.
d="$(new_dir)"
expect "accessible empty root: CLEAN" "$d" 0 "CLEAN"
rm -rf "$d"

# --- 18. Row 2: a family that crosses the threshold with a COMPLETE census is still 1.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/f18.a${i}bcd"; done
expect "family above the threshold with a complete census: SUSPICION" "$d" 1 "f18.XXXXXX"
rm -rf "$d"

# --- 19. Row 3: a single root that the reader cannot enumerate is 2. MEASURED premise: `chmod 000`
#         does not deny root, so under an unrestricted reader the right thing is to read it and say CLEAN.
d="$(new_dir)"
mkdir -p "$d/f19"
printf 'x' >"$d/f19/inside.a100bcd"
chmod 000 "$d/f19"
if root_enumerable "$d/f19"; then
	expect "single root that the reader DOES enumerate: no invented failure" "$d/f19" 0 "CLEAN"
else
	expect "single root that the reader cannot enumerate: COULD NOT CHECK" "$d/f19" 2 "COULD NOT CHECK"
fi
chmod -R u+rwX "$d" 2>/dev/null
rm -rf "$d"

# --- 20. Row 4: denied root + accessible root is STILL 2, never 0. It is the half of the defect
#         that was seen with permissions; the other half, without permissions and deterministic, goes in 22.
d="$(new_dir)"
mkdir -p "$d/f20bad" "$d/f20good"
printf 'x' >"$d/f20bad/inside.a100bcd"
chmod 000 "$d/f20bad"
if root_enumerable "$d/f20bad"; then
	expect "denied+accessible with an unrestricted reader: CLEAN" "$d/f20bad $d/f20good" 0 "CLEAN"
else
	expect "denied+accessible: 2, the healthy root does NOT hide the other" "$d/f20bad $d/f20good" 2 \
		"COULD NOT CHECK"
fi
chmod -R u+rwX "$d" 2>/dev/null
rm -rf "$d"

# --- 21. Row 5, first half: `find` emits valid records and fails; that root alone is 2 and its
#         output is NOT analyzed. Deterministic and without permissions.
d="$(new_dir)"
for i in $(seq 100 219); do printf 'x' >"$d/parcial21.a${i}bcd"; done
if seed_shim; then
	proot="$(cd "$d" && pwd -P)"
	expect_and_never "find that emits then fails, single root: COULD NOT CHECK" "$proot" 2 \
		"COULD NOT CHECK" "parcial21.XXXXXX" \
		PATH="$SHIM_DIR:$PATH" FAULT_ROOT="$proot"
	rm -rf "$SHIM_DIR"
else
	skip_case "find that emits then fails, single root" "no executable base for the shim"
fi
rm -rf "$d"

# --- 22. Row 5, second half, AND THE DEFECT'S REGRESSION: `find` emits and fails on one root, another
#         root enumerates entirely. Before, this gave rc 0 CLEAN analyzing the partial listing. That the partial
#         family is NOT named is what shows its output was discarded.
d="$(new_dir)"
mkdir -p "$d/bad" "$d/good"
for i in $(seq 100 219); do printf 'x' >"$d/bad/parcial22.a${i}bcd"; done
if seed_shim; then
	proot="$(cd "$d/bad" && pwd -P)"
	broot="$(cd "$d/good" && pwd -P)"
	expect_and_never "failing find + healthy root: 2, the partial output is NOT analyzed" \
		"$proot $broot" 2 "COULD NOT CHECK" "parcial22.XXXXXX" \
		PATH="$SHIM_DIR:$PATH" FAULT_ROOT="$proot"
	rm -rf "$SHIM_DIR"
else
	skip_case "failing find + healthy root" "no executable base for the shim"
fi
rm -rf "$d"

# --- 23. Row 6: failed root + root with a SUSPECT family. The failure rules: a suspicion over a
#         census with holes is not a verdict. The suspect family must not be named.
d="$(new_dir)"
mkdir -p "$d/bad" "$d/good"
printf 'x' >"$d/bad/something.a100bcd"
for i in $(seq 100 219); do printf 'x' >"$d/good/suspect23.a${i}bcd"; done
broot="$(cd "$d/good" && pwd -P)"
if seed_shim; then
	proot="$(cd "$d/bad" && pwd -P)"
	expect_and_never "failure + suspicion: failure takes precedence, no verdict" \
		"$proot $broot" 2 "COULD NOT CHECK" "suspect23.XXXXXX" \
		PATH="$SHIM_DIR:$PATH" FAULT_ROOT="$proot"
	rm -rf "$SHIM_DIR"
else
	skip_case "failure + suspicion" "no executable base for the shim"
fi
# The control that gives it meaning, and it ALWAYS runs: that SAME healthy root, alone and without a shim, DOES fire.
expect "control: the healthy root alone DOES report SUSPICION" "$broot" 1 "suspect23.XXXXXX"
rm -rf "$d"

# --- 24. Row 7: two different SPELLINGS of the same root are ONE root. With 60 entries and the threshold
#         at 100, duplicating the census would give 120 and fire: that it comes out CLEAN is the proof.
d="$(new_dir)"
for i in $(seq 100 159); do printf 'x' >"$d/f24.a${i}bcd"; done
ln -s "$d" "$d.alias"
expect "two aliases of the same root: one obligation, no duplication" "$d/. $d.alias" 0 "CLEAN" \
	OLIVARES_RESIDUE_MIN_COUNT=100 OLIVARES_RESIDUE_COUNT_ONLY=100
rm -f "$d.alias"
rm -rf "$d"

# --- 25. DEFAULT MODE: a candidate that EXISTS and cannot be enumerated is a failure, not a silent
#         omission. Without OLIVARES_RESIDUE_DIRS the roots are TMPDIR and /tmp; the shim
#         makes the /tmp one fail and the verdict has to be 2.
d="$(new_dir)"
if seed_shim; then
	troot="$(cd /tmp && pwd -P)"
	cases=$((cases + 1))
	out25="$(env -u OLIVARES_RESIDUE_DIRS TMPDIR="$d" PATH="$SHIM_DIR:$PATH" \
		FAULT_ROOT="$troot" bash "$GATE" 2>&1)"
	rc25=$?
	rm -rf "$SHIM_DIR"
	if [ "$rc25" = 2 ] && [ "${out25#*COULD NOT CHECK}" != "$out25" ]; then
		printf 'ok    default mode: an unenumerable candidate does NOT disappear\n'
	else
		printf 'FAIL default mode: expected 2 and COULD NOT CHECK, got %s\n' "$rc25"
		printf '%s\n' "$out25" | sed 's/^/        /' | head -4
		failures=$((failures + 1))
	fi
else
	skip_case "default mode: unenumerable candidate" "no executable base for the shim"
fi
rm -rf "$d"

# --- 26. Default discovery must use a fixture, not the host's shared /tmp.
# First-level enumeration does not prove descendant readability: publication-23
# reproduced a correct reader rc 2 on unreadable host entries while the old case
# demanded 0/1. Map only the /tmp enumeration to real owned entries; require that
# it actually happened, and exercise the real reader's clean, suspicion and partial
# results. Neither production discovery nor the checker has a test-only override.
d="$(new_dir)"
mkdir -p "$d/scratch" "$d/mapped"
if seed_shim; then
	troot="$(cd /tmp && pwd -P)"
	expect_default "default owned roots: CLEAN" "$d" 0 "CLEAN"
	for i in $(seq 100 219); do printf 'x' >"$d/mapped/default26.a${i}bcd"; done
	expect_default "default /tmp owned family: SUSPICION" "$d" 1 "default26.XXXXXX"
	rm -f "$d/mapped"/default26.*
	for location in mapped scratch; do
		mkdir -p "$d/$location/unreadable"
		if dig_unreadable "$d/$location/unreadable"; then
			expect_default "default $location unreadable descendant: COULD NOT CHECK" \
				"$d" 2 "unreadable entry/entries"
		else
			cases=$((cases + 1))
			failures=$((failures + 1))
			printf 'FAIL default %s: could not establish an unreadable descendant\n' "$location"
		fi
		rm -rf "$d/$location/unreadable"
	done
	rm -rf "$SHIM_DIR"
else
	skip_case "default discovery and reader mapping" "no executable base for the fixture shim"
fi
rm -rf "$d"

# --- 27. THE CONTRACT, said in the direction that separates it: a REQUESTED root that does not exist is 2
#         and is named as requested. A DEFAULT candidate that does not exist would not be — but
#         that branch CANNOT be set up here and is not faked: the watcher creates its own temporaries in
#         `${TMPDIR:-/tmp}`, so a nonexistent TMPDIR kills it before the census, and `/tmp`
#         exists. It is left written in the report instead of manufacturing the condition.
expect "nonexistent REQUESTED root: 2, and reports it was requested" \
	"/does-not-exist-for-the-suite" 2 "REQUESTED but does not exist"

# A completed find is insufficient if reading or appending its census fails.
# Isolate all checker temporaries: the append fixture changes only its own list.
for fault in reader append; do
	d="$(new_dir)"
	mkdir -p "$d/root" "$d/scratch"
	for i in $(seq 100 219); do printf 'x' >"$d/root/appendfail.a${i}bcd"; done
	if seed_shim; then
		rm -f "$SHIM_DIR/find"
		if [ "$fault" = reader ]; then
			cat >"$SHIM_DIR/cat" <<-'SH'
			#!/usr/bin/env bash
			case "${1:-}" in "${TMPDIR:?}"/residue-root.*) exit 74 ;; esac
			exec "${RESIDUE_TEST_CAT:?}" "$@"
			SH
			chmod +x "$SHIM_DIR/cat"
		else
			cat >"$SHIM_DIR/find" <<-'SH'
			#!/usr/bin/env bash
			"${RESIDUE_TEST_FIND:?}" "$@" || exit $?
			if [ "${1:-}" = "${FAULT_ROOT:?}" ]; then
				for list in "${TMPDIR:?}"/residue-list.*; do
					[ -f "$list" ] || continue
					mv "$list" "$list.original" && mkdir "$list" || exit 75
				done
			fi
			SH
			chmod +x "$SHIM_DIR/find"
		fi
		expect_and_never "complete census but $fault fails: no verdict" \
			"$d/root" 2 "could not incorporate the complete" "appendfail.XXXXXX" \
			TMPDIR="$d/scratch" PATH="$SHIM_DIR:$PATH" FAULT_ROOT="$d/root" \
			RESIDUE_TEST_CAT="$(type -P cat)" RESIDUE_TEST_FIND="$FIND_REAL"
		rm -rf "$SHIM_DIR"
	else
		skip_case "census incorporation ($fault)" "no executable base for the shim"
	fi
	rm -rf "$d"
done

echo
if [ "$cases" -eq 0 ]; then
	echo "test-disk-residue: NO CASE RAN - that is not a pass." >&2
	exit 2
fi
summary=""
if [ "$skipped" -ne 0 ]; then
	# An incomplete battery must also fail for whoever only observes its exit code.
	summary=" and $skipped skipped, which are not passes"
fi
if [ "$failures" -ne 0 ]; then
	echo "test-disk-residue: FAIL ($failures of $cases case(s)$summary)" >&2
	exit 1
fi
if [ "$skipped" -ne 0 ]; then
	echo "test-disk-residue: INCOMPLETE ($cases case(s)$summary)" >&2
	exit 2
fi
echo "test-disk-residue: $cases case(s), all behaved as expected"
