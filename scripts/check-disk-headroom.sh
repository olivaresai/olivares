#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-disk-headroom.sh — refuse to start a gate that the disk cannot finish.
#
# CENSUS-SUBJECT: external
# Its subject is the DISK, not the repository: passing over an empty tree is CORRECT.
# The declaration lives here rather than in a manually maintained census list, which
# could silently become stale. The census reads each gate's own declaration.
#
# WHY THIS EXISTS, measured 2026-08-10. The eleven-module build died with
#
#   link: mapping output file failed: no space left on device
#
# and that reads EXACTLY like a compiler error. The tree was innocent: /workspace was at
# 100% with 888G used and 1.3G free. The cause was 31 single-use GOCACHE directories, one
# per finished Codex run (gocache-codex-k1-rest, gocache-k1-eventing, …), several GB each.
# Removing the dead ones took free space from 2G to 22G and the same build returned 0.
#
# So this is not housekeeping: it is the THREE ANSWERS applied to the machine. Without it a
# gate cannot tell "the code is broken" from "I could not look", and the default reading —
# the one a human makes at speed — is the wrong one.
#
# SECOND SUBJECT, added 2026-08-19: /tmp is a DIFFERENT filesystem and it was unmeasured.
# This gate watched /workspace (a large disk) with a 15G floor and never looked at the tmp
# filesystem. Measured on this container the same day: /tmp is a 2048M **tmpfs** — that is
# RAM — at 65% used, 733M free. The biggest single consumer is 964M of accumulated agent
# scratchpads under /tmp/claude-1000, and there were 47.520 leaked `olivares-prepush-refs.*`
# files, one per push, from a missing trap in our own pre-push hook (fixed the same day).
#
# The stale `mktemp -d` residue is 60M across 753 directories — censused as 0 dirty trees
# and 0 unpublished commits, so residue and not lost work. It is written here as 60M and
# NOT as the 704M first claimed, because that figure was `du -sm` rounding each of 753
# directories up to one megabyte — 11,7x the real figure: an artefact of the measurement, in exactly the shape this
# script's own tmp_hogs() documents. It is corrected here rather than quietly dropped.
#
# It matters because a 15G floor is not just wrong for a 2G filesystem, it is UNREACHABLE:
# pointing the old gate at /tmp would have answered BROKEN forever. So the floor here is
# sized to the filesystem, and the honest label on it is PROVISIONAL — the 15G figure came
# from a measured build, this one has no equivalent measurement behind it. What is measured
# is the ACCUMULATION rate, and that is what the floor is for.
#
# And /tmp is not incidental to a gate: it is where `mktemp -d` lands by default, where Go
# and Node put scratch, and where unix sockets are bound. An ENOSPC there surfaces as a
# compiler error, a test failure or a `bind: invalid argument` — never as "the disk is full",
# which is the exact misreading this gate was written to stop.
#
#   CLEAN       enough headroom to run a full gate
#   BROKEN      below the floor; a heavy gate WILL die and blame the code (exit 1)
#   UNVERIFIED  df could not be read; nothing was measured (exit 2)
#
# The floor is 15G because that is the measured cost of one full local gate: the heavy path
# links eleven modules plus the connector plugin binaries. The warning band is 30G so a contributor
# is told BEFORE the next agent's cache pushes it over.
set -euo pipefail

# SELF-TEST. A gate nobody proved can go red is a decoration, and this one is a single
# comparison — exactly the shape that rots into "always green" without anybody noticing.
# Three legs, one per answer, each forcing the condition rather than asserting the current
# state of the disk (which would make the battery depend on how full the machine happens to
# be — a test that passes for the wrong reason).
if [ "${1:-}" = "--selftest" ]; then
	skipped=0
	fail=0
	out="$(OLIVARES_DISK_FLOOR_GB=999999 bash "$0" /workspace 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "1" ] && grep -q '^check-disk-headroom: BROKEN' <<<"$out"; then
		echo "  ok    an impossible floor is BROKEN, and it says so"
	else
		echo "  FAIL  an impossible floor did not go red (rc=$rc)"; fail=1
	fi
	out="$(bash "$0" /nonexistent-path-for-selftest 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "2" ] && grep -q 'UNVERIFIED' <<<"$out"; then
		echo "  ok    an unreadable target is UNVERIFIED, not CLEAN"
	else
		echo "  FAIL  an unreadable target did not answer UNVERIFIED (rc=$rc)"; fail=1
	fi
	out="$(OLIVARES_DISK_FLOOR_GB=0 OLIVARES_DISK_WARN_GB=0 bash "$0" /workspace 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "0" ] && grep -q '^check-disk-headroom: CLEAN' <<<"$out"; then
		echo "  ok    a floor of zero is CLEAN (the non-firing direction)"
	else
		echo "  FAIL  a floor of zero did not stay green (rc=$rc)"; fail=1
	fi
	# The three cases above pass an EXPLICIT target, disabling the tmpfs check. These
	# three exercise it. The first also checks that a failure NAMES the correct filesystem:
	# BROKEN pointing at /workspace when /tmp is full sends the operator to repair the
	# wrong part of the machine.
	out="$(OLIVARES_TMP_FLOOR_MB=99999999 OLIVARES_DISK_FLOOR_GB=0 OLIVARES_DISK_WARN_GB=0 bash "$0" 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "1" ] && grep -q 'BROKEN' <<<"$out" && grep -q "${TMPDIR:-/tmp}" <<<"$out"; then
		echo "  ok    an impossible tmpfs minimum is BROKEN and names that mount point"
	else
		echo "  FAIL  the tmpfs minimum did not fail or named the wrong disk (rc=$rc)"; fail=1
	fi
	out="$(OLIVARES_TMP_TARGET=/nonexistent-tmp-for-selftest OLIVARES_DISK_FLOOR_GB=0 OLIVARES_DISK_WARN_GB=0 bash "$0" 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "2" ] && grep -q 'UNVERIFIED' <<<"$out"; then
		echo "  ok    an unreadable tmpfs is UNVERIFIED, not CLEAN"
	else
		echo "  FAIL  an unreadable tmpfs did not return UNVERIFIED (rc=$rc)"; fail=1
	fi
	out="$(OLIVARES_TMP_FLOOR_MB=0 OLIVARES_TMP_WARN_MB=0 OLIVARES_DISK_FLOOR_GB=0 OLIVARES_DISK_WARN_GB=0 bash "$0" 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "0" ] && grep -q '^check-disk-headroom: CLEAN' <<<"$out"; then
		echo "  ok    a zero tmpfs minimum passes (negative control)"
	else
		echo "  FAIL  a zero tmpfs minimum did not pass (rc=$rc)"; fail=1
	fi
	# Two cases for the bounded census. The FIRST verifies that truncation is reported;
	# the SECOND verifies that it cannot affect the verdict, which makes bounded diagnostics acceptable.
	# THE TEST BUILDS ITS FIXTURE. Previously this case required the truncation message, which only
	# appears when `gocache-*` directories exist. Without them the glob has no match, `du`
	# returns rc=1, and NEVER reaches 124. It passed on this machine because residue existed
	# and failed on a clean machine. A test that depends on environmental
	# residue measures the machine, not the code.
	# TEST THE FIXTURE ROOT. The old comment assumed the shim lived under $TMPDIR
	# (=/workspace/...), rather than /tmp mounted NOEXEC. Neither this script nor
	# `.githooks/pre-push` sets that variable: the hook only consumes it as `${TMPDIR:-/tmp}`
	# (:141, :200, :220, :462). Measured on 2026-08-23 on this branch:
	# `TMPDIR=/workspace/... --selftest` returns 13/13, but `env -u TMPDIR --selftest` FAILED.
	# The shim landed in NOEXEC /tmp and never ran, so `du` was not slowed and the census
	# was not truncated. The same environment-dependent defect had moved: instead of
	# requiring a dirty machine, the test now required a specific TMPDIR.
	#
	# Test by EXECUTING: create and run a one-byte script. `-x` is insufficient because
	# NOEXEC belongs to the mount, which `chmod` cannot override.
	FIXROOT=""
	_probe=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
	trap 'rm -rf -- "${_probe:-}"' EXIT   # every exit; the fixture trap below keeps removing it
	for _cand in "${TMPDIR:-}" /workspace/.olivares-tmptest/tmp /workspace/.olivares-tmptest .; do
		[ -n "$_cand" ] && [ -d "$_cand" ] || continue
		_probe="$(mktemp -d "$_cand/hogsprobe.XXXXXX" 2>/dev/null)" || continue
		printf '#!/usr/bin/env bash\nexit 0\n' > "$_probe/x" 2>/dev/null
		chmod +x "$_probe/x" 2>/dev/null
		if "$_probe/x" >/dev/null 2>&1; then FIXROOT="$_cand"; rm -rf "$_probe"; break; fi
		rm -rf "$_probe"
	done
	if [ -z "$FIXROOT" ]; then
		# Count this as neither pass nor failure: report it. An unavailable case printed like
		# an `ok` is a silent pass, a defect this script has already encountered.
		echo "  skip  scan timeout: UNMEASURABLE, no directory can execute the shim"
		skipped=$((skipped + 1))
		FIX=""
	else
	FIX="$(mktemp -d "$FIXROOT/hogsfix.XXXXXX")" || { echo "  FAIL  could not create the fixture"; fail=1; }
	trap 'rm -rf -- "${_probe:-}"; rm -rf "${FIX:-}"' EXIT
	mkdir -p "$FIX/gocache-selftest" "$FIX/otro" "$FIX/bin"
	# DO NOT FORCE TRUNCATION WITH SIZE: that is a RACE. The first version populated
	# 8 directories of 4 KiB, and `du` finished at 68 KiB before the 1 ms limit fired.
	# The case passed or failed depending on the machine. Force truncation with a SLOW
	# `du` on PATH so the cutoff no longer depends on timing luck.
	#
	# The shim lives under $FIXROOT, a root PROVEN executable above.
	printf '#!/usr/bin/env bash\nsleep 5\n' > "$FIX/bin/du"
	chmod +x "$FIX/bin/du"
	out="$(PATH="$FIX/bin:$PATH" OLIVARES_HOGS_ROOT="$FIX" OLIVARES_HOGS_TIMEOUT_S=0.001 OLIVARES_DISK_FLOOR_GB=999999 bash "$0" /workspace 2>&1)" && rc=0 || rc=$?
	# Require BOTH censuses by name. With only a grep for the truncation message, removing the timeout
	# from the EXPENSIVE census — 11.353 entries, the only one taking six minutes — left
	# the test passing because the cheap census still timed out and satisfied it alone.
	# A mutant exposed this: when two guards can satisfy the same assertion, the test
	# measures whichever fires first, not necessarily the one that matters.
	if grep -q 'gocache: scan stopped after' <<<"$out" && grep -q 'tmp entries: scan stopped after' <<<"$out"; then
		echo "  ok    both scans report their timeout, each by name"
	else
		echo "  FAIL  a scan stopped silently, or did not stop (rc=$rc)"; fail=1
	fi
	if [ "$rc" = "1" ] && grep -q '^check-disk-headroom: BROKEN' <<<"$out"; then
		echo "  ok    the verdict stays BROKEN: the scan supplies diagnostics, not the verdict"
	else
		echo "  FAIL  stopping the scan changed the verdict (rc=$rc)"; fail=1
	fi
	fi
	# A HOSTILE VALUE MUST NOT DISABLE THE LIMIT. GNU coreutils interprets `timeout 0` as
	# UNLIMITED, `--version` exits 0 printing a version that was sorted and printed as
	# census data, and `abc`/`-1` exit 125, silently skipping the census. Test all three
	# failure modes: no bound, fabricated data, and no census.
	for hostil in 0 --version abc; do
		out="$(OLIVARES_HOGS_TIMEOUT_S="$hostil" OLIVARES_DISK_FLOOR_GB=999999 bash "$0" /workspace 2>&1)" && rc=0 || rc=$?
		if grep -q 'must be a number of seconds' <<<"$out" &&
			! grep -qi 'GNU coreutils\|Free Software Foundation' <<<"$out"; then
			echo "  ok    OLIVARES_HOGS_TIMEOUT_S=$hostil: rejected and reported without fabricated output"
		else
			echo "  FAIL  OLIVARES_HOGS_TIMEOUT_S=$hostil passed without a warning or injected unrelated text (rc=$rc)"; fail=1
		fi
	done

	# NON-FIRING CONTROL: a VALID value must not trigger the warning. Without this case,
	# a validator that ALWAYS rejected would pass all three above and fix the limit
	# at 5s, ignoring the caller's configuration.
	out="$(OLIVARES_HOGS_TIMEOUT_S=0.001 OLIVARES_DISK_FLOOR_GB=999999 bash "$0" /workspace 2>&1)" && rc=0 || rc=$?
	if grep -q 'must be a number of seconds' <<<"$out"; then
		echo "  FAIL  a valid value (0.001) triggered the warning: validation is too strict"; fail=1
	else
		echo "  ok    a valid value does not trigger the warning (negative control)"
	fi

	# DO NOT SILENTLY REDIRECT THE PRODUCTION PATH. The root is configurable so the
	# truncation case can build its input, but changing the DEFAULT could make the census
	# silently inspect another location. Pin its shape here.
	if grep -q 'HOGS_ROOT="${OLIVARES_HOGS_ROOT:-/workspace/.olivares-tmptest}"' "$0"; then
		echo "  ok    the default root remains the production root"
	else
		echo "  FAIL  the default scan no longer targets /workspace/.olivares-tmptest" >&2; fail=1
	fi
	# The count includes skipped cases. An unavailable case that disappears from the total
	# looks like a pass, overstating the suite's coverage.
	[ "$fail" = "0" ] && { echo "check-disk-headroom selftest: $((13 - skipped)) passed, 0 failed, $skipped unmeasurable on this host"; exit 0; }
	echo "check-disk-headroom selftest: FAILED"; exit 1
fi

TARGET="${1:-${OLIVARES_DISK_TARGET:-/workspace}}"
FLOOR_GB="${OLIVARES_DISK_FLOOR_GB:-15}"
WARN_GB="${OLIVARES_DISK_WARN_GB:-30}"

# The temporary filesystem, in MEGABYTES: it is a separate device, often tmpfs (RAM), and
# two orders of magnitude smaller. A floor in gigabytes cannot apply to it.
TMP_TARGET="${OLIVARES_TMP_TARGET:-${TMPDIR:-/tmp}}"
TMP_FLOOR_MB="${OLIVARES_TMP_FLOOR_MB:-512}"
TMP_WARN_MB="${OLIVARES_TMP_WARN_MB:-1024}"

# Skip ONLY when the caller requests a specific target (the self-test and calls with
# an argument), because the question then concerns only THAT mount point.
CHECK_TMP=1
[ -n "${1:-}" ] && CHECK_TMP=0
[ -n "${OLIVARES_DISK_TARGET:-}" ] && CHECK_TMP=0

avail_gb="$(df -BG --output=avail "$TARGET" 2>/dev/null | tail -1 | tr -dc '0-9')" || true
if [ -z "${avail_gb:-}" ]; then
	echo "check-disk-headroom: UNVERIFIED — df could not read ${TARGET}; nothing was measured." >&2
	exit 2
fi
pct="$(df --output=pcent "$TARGET" 2>/dev/null | tail -1 | tr -dc '0-9')"

# hogs_presupuesto — the time limit in seconds, VALIDATED before passing it to `timeout`.
#
# Measured on 2026-08-22 on this branch: the value was passed through unchanged,
# opening three distinct SILENT failures:
#
#   OLIVARES_HOGS_TIMEOUT_S=0      -> GNU coreutils interprets ZERO as UNLIMITED,
#                                    disabling exactly the bound this branch adds.
#   =-1 or =abc                   -> `timeout` exits 125, silently skipping the census.
#   =--version                    -> `timeout` exits 0 and prints its VERSION, which was
#                                    sorted and printed AS THOUGH IT WERE CENSUS DATA.
#
# The third is worst: it FABRICATES output. Validate the SHAPE — a positive, bounded
# number of seconds — instead of rejecting a list of known values, which would miss
# the next unexpected value.
#
# Warn and use the default instead of refusing: the census is diagnostic and runs
# AFTER the verdict, so rejecting a push for a mistyped variable would cost more than
# it protects. Silence is unacceptable.
# THE CENSUS ROOT IS CONFIGURABLE so the self-test can construct its input. Measured
# on 2026-08-22 on a CLEAN machine: the truncation case required the truncation message,
# which appears only when `gocache-*` directories exist. Without them the glob does not
# match, `du` returns rc=1, and **never reaches 124**. The test passed only on a DIRTY
# machine; this machine happened to have two such directories.
#
# The default is EXACTLY the production path, pinned by a test. Silently redirecting
# the production census would be worse than the defect this fixes.
HOGS_ROOT="${OLIVARES_HOGS_ROOT:-/workspace/.olivares-tmptest}"

hogs_presupuesto() {
	local crudo="${OLIVARES_HOGS_TIMEOUT_S:-5}"
	# Integer or decimal, without a sign or unit suffix, and bounded: `timeout` accepts
	# `1e100` and `inf`, which make the limit ineffective.
	if [[ "$crudo" =~ ^([0-9]+|[0-9]*\.[0-9]+)$ ]] &&
		[[ ! "$crudo" =~ ^0*\.?0*$ ]] &&
		[ "${crudo%%.*}" -le 600 ] 2>/dev/null; then
		printf '%s' "$crudo"
		return 0
	fi
	printf 'check-disk-headroom: OLIVARES_HOGS_TIMEOUT_S=%s must be a number of seconds between 0 and 600;\n' "$crudo" >&2
	printf '  using 5s. An invalid value does not silently disable the limit.\n' >&2
	printf '5'
}

hogs() {
	# Named, not guessed: the two shapes that actually filled it.
	#
	# This used to claim «Bounded depth so this stays instant — a gate pre-check must never itself
	# be the slow thing». Both halves were false, and the second described the actual defect:
	# **`du -sh X/` does NOT bound depth.** `-s` is a SUMMARY, recursively scanning each entry;
	# there is no `--max-depth`.
	#
	# Measured on 2026-08-21 on this machine: `/workspace/.olivares-tmptest/*/` matches
	# **11.353 directories**, and the census took **~6 min** inside a push's fast checks.
	#
	# Every push pays that cost, even when the disk is not full: `--selftest` deliberately
	# forces BROKEN to verify that the gate can fail, so the census runs on EVERY PUSH,
	# with 115G free and without being requested. A six-minute pre-check is exactly what
	# its own comment prohibited.
	#
	# BOUND the census in time and REPORT truncation, including the entry count: that
	# count diagnoses directory accumulation and costs one `ls`. Silent truncation would
	# be worse than no census, because a short list looks like a complete inventory.
	#
	# THE VERDICT DOES NOT DEPEND ON THIS. hogs() is diagnostic: it runs AFTER the verdict
	# has been decided and printed. A truncated census cannot turn BROKEN into CLEAN.
	local t crudo rc n
	t="$(hogs_presupuesto)"
	# `crudo="$(...)"; rc=$?` fails under `set -e`: a substitution failure aborts the
	# function before its `if`. The form below is already used by --selftest.
	crudo="$(timeout "$t" du -shx "$HOGS_ROOT"/gocache-* 2>/dev/null)" && rc=0 || rc=$?
	if [ "$rc" -eq 124 ]; then
		echo "gocache: scan stopped after ${t}s — not measured"
	elif [ "$rc" -ne 0 ]; then
		# Neither complete nor truncated: COULD NOT CHECK. Previously this reached
		# `elif [ -n "$crudo" ]` below and printed NOTHING for empty output, indistinguishable
		# from no consumers. `timeout` exits 125 for an invalid first argument, 126/127 when
		# it cannot execute `du`, and 128+N when killed by a signal.
		echo "gocache: scan did not run (rc=${rc}) — not measured; this does not mean there are no entries"
	elif [ -n "$crudo" ]; then
		# Use awk as the final consumer, not `head`: closing the pipe early sends SIGPIPE to
		# `sort`, and under `pipefail` the function would exit 141 despite succeeding. This
		# is the same reason documented in tmp_hogs() below.
		sort -rh <<<"$crudo" | awk 'NR <= 5'
	fi
	crudo="$(timeout "$t" du -shx "$HOGS_ROOT"/*/ 2>/dev/null)" && rc=0 || rc=$?
	if [ "$rc" -eq 124 ]; then
		n="$(find "$HOGS_ROOT" -maxdepth 1 -mindepth 1 -type d 2>/dev/null | wc -l)"
		echo "tmp entries: scan stopped after ${t}s across ${n} directories — not measured."
		echo "  With this many entries, measuring each one's size exceeds the quick check's budget."
		echo "  The likely space consumer is the number of entries, not a single large entry."
	elif [ "$rc" -ne 0 ]; then
		echo "tmp entries: scan did not run (rc=${rc}) — not measured; this does not mean there are no entries"
	elif [ -n "$crudo" ]; then
		sort -rh <<<"$crudo" | awk 'NR <= 5'
	fi
}

if [ "$avail_gb" -lt "$FLOOR_GB" ]; then
	echo "check-disk-headroom: BROKEN — ${avail_gb}G free on ${TARGET} (${pct}% used), floor is ${FLOOR_GB}G."
	echo "  A heavy gate needs ~15G to link eleven modules and the connector plugins. Starting one"
	echo "  now produces 'no space left on device', which reads as a COMPILER error and is not one."
	echo "  Largest consumers:"
	hogs | sed 's/^/    /'
	echo "  Usual cause: one GOCACHE per agent run. Reuse a shared cache; do not mint a new one."
	echo "  NEVER 'go clean -cache': it is shared by three containers and kills the other contributors."
	exit 1
fi

if [ "$avail_gb" -lt "$WARN_GB" ]; then
	echo "check-disk-headroom: CLEAN — ${avail_gb}G free (${pct}% used), above the ${FLOOR_GB}G floor,"
	echo "  but under the ${WARN_GB}G warning band. Largest consumers:"
	hogs | sed 's/^/    /'
	exit 0
fi

if [ "$CHECK_TMP" = "1" ]; then
	tmp_avail_mb="$(df -BM --output=avail "$TMP_TARGET" 2>/dev/null | tail -1 | tr -dc '0-9')" || true
	if [ -z "${tmp_avail_mb:-}" ]; then
		echo "check-disk-headroom: UNVERIFIED — df could not read ${TMP_TARGET}; the temporary" >&2
		echo "  filesystem was not measured and cannot be reported as healthy." >&2
		exit 2
	fi
	tmp_size_mb="$(df -BM --output=size "$TMP_TARGET" 2>/dev/null | tail -1 | tr -dc '0-9')"
	tmp_pct="$(df --output=pcent "$TMP_TARGET" 2>/dev/null | tail -1 | tr -dc '0-9')"
	tmp_fs="$(df --output=source "$TMP_TARGET" 2>/dev/null | tail -1 | tr -d ' ')"

	tmp_hogs() {
		# Delete nothing: multiple sessions share this machine, and cleaning up one stream
		# must not discard another stream's working tree.
		#
		# Three traps encountered while writing this, each producing a confident but false
		# number or list:
		#
		# 1. `du -sm "$DIR"/*` died with «Argument list too long» (52.608 entries), and
		#    2>/dev/null turned the error into an EMPTY list: the gate printed a consumers
		#    heading without any entries. Hence find -print0 | xargs -0.
		# 2. Summing `du -sh` is invalid: awk reads "512K" as 512 and "1.2M" as 1.2, so
		#    0,7G of residue was printed as 0.1G.
		# 3. Summing `du -sm` also fails here: it rounds EACH entry up to at least 1M.
		#    With 49.933 loose files it invented 52,3G «in use» inside a 2G tmpfs.
		#    Measure in KILOBYTES and take total usage from df, the authoritative source.
		local listado usado_mb
		usado_mb=$(( tmp_size_mb - tmp_avail_mb ))
		# `|| true` is deliberate: xargs exits 123 when ONE entry belongs to another uid
		# and du cannot read it. Under `set -e` that would abort the function, again leaving
		# an empty list. An undercount is acceptable in a diagnostic; complete silence is not.
		listado="$(find "$TMP_TARGET" -maxdepth 1 -mindepth 1 -print0 2>/dev/null |
			xargs -0 -r du -sk 2>/dev/null | sort -rn -k1,1 || true)"
		if [ -z "$listado" ]; then
			echo "COULD NOT CHECK: neither find nor du enumerated ${TMP_TARGET}. The df total is"
			echo "valid; the per-consumer breakdown is not. This does not mean there are no consumers."
			return 0
		fi
		# Keep everything in ONE awk, without `head` or `sed` after it: closing the pipe sends
		# SIGPIPE to printf, and under `pipefail` the function exits 141 despite succeeding.
		printf '%s\n' "$listado" | awk -v usado="$usado_mb" '
			{ if ($2 ~ /\/tmp\.[^\/]*$/) { resto += $1; n++ }
			  if (NR <= 5) { top[NR] = $0 } ; ultima = NR }
			END {
				if (n > 0) printf "%d uncollected mktemp-style directories: %.1fG of the %.1fG used\n", n, resto/1048576, usado/1024
				for (i = 1; i <= 5 && i <= ultima; i++) {
					split(top[i], c, "\t")
					printf "%.0fM\t%s\n", c[1]/1024, c[2]
				}
			}'
	}


	if [ "$tmp_avail_mb" -lt "$TMP_FLOOR_MB" ]; then
		echo "check-disk-headroom: BROKEN — ${tmp_avail_mb}M free on ${TMP_TARGET} (${tmp_fs}, ${tmp_size_mb}M, ${tmp_pct}% used),"
		echo "  minimum ${TMP_FLOOR_MB}M. This is a different filesystem from ${TARGET}, which has enough space."
		echo "  It holds 'mktemp -d' directories, Go and Node scratch files, and Unix sockets. Exhausting"
		echo "  its space may appear as a compiler error, a test failure, or"
		echo "  'bind: invalid argument'. Consumers:"
		tmp_hogs | sed 's/^/    /'
		echo "  A tmpfs also consumes RAM: accumulated files leave less memory for the check."
		exit 1
	fi
	if [ "$tmp_avail_mb" -lt "$TMP_WARN_MB" ]; then
		echo "check-disk-headroom: CLEAN — ${tmp_avail_mb}M free on ${TMP_TARGET} (${tmp_fs}, ${tmp_pct}% used),"
		echo "  above the ${TMP_FLOOR_MB}M minimum but within the warning band. Consumers:"
		tmp_hogs | sed 's/^/    /'
	fi
fi

echo "check-disk-headroom: CLEAN — ${avail_gb}G free on ${TARGET} (${pct}% used)."
