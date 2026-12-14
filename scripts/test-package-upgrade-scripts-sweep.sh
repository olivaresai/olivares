#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-package-upgrade-scripts-sweep.sh — scripts/lib/scratch-sweep.sh, and its use by the three batteries whose boxes
# link /proc: test-package-upgrade-scripts.sh, test-archlinux-record-custody.sh and test-package-manifest-custody.sh.
#
# A cancelled job is killed after its grace, so a battery's EXIT trap does not run and its scratch stays in the runner's
# _temp with a link to /proc in every box. The GitHub runner cannot remove that link: its cleanup of _temp then stops
# part way at every later job start, deleting every file and keeping every directory, and later jobs found a hollow
# tool root there. Each battery now marks its scratch with its pid, pid namespace and start time, and at start removes
# what a killed run left. The cases below hold the rule: at once only for a marker that is exactly one line of this pid
# namespace whose pid is gone or reused; after a day for any other scratch of the battery's exact name, unless its owner
# is alive in this namespace; never its own, a live run's, a fresh scratch whose marker is malformed (more than one line,
# stray spaces, too long), empty, a link or from another namespace, a link with the scratch name, or anything outside the
# name; a TMPDIR that resolves to / is refused before anything is made; a marker holding a NUL tells nothing; and a sweep
# given a parent that does not resolve to a directory other than /, or a prefix that is not a plain name, touches nothing.
#
# exit 0 every case held · 1 a case failed · 2 could not look
set -euo pipefail
LC_ALL=C
export LC_ALL

me=test-package-upgrade-scripts-sweep
root_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
lib="$root_dir/scripts/lib/scratch-sweep.sh"
could_not_look() {
	printf '%s: COULD NOT CHECK — %s\n' "$me" "$*" >&2
	exit 2
}
for tool in find touch mktemp head readlink chmod grep sleep; do
	command -v "$tool" >/dev/null 2>&1 || could_not_look "missing $tool"
done
[[ -f "$lib" ]] || could_not_look "the helper is absent: $lib"
[[ -r "/proc/$$/stat" && -e "/proc/$$/ns/pid" ]] || could_not_look '/proc does not show this shell'
pass=0
fail=0
ok() {
	pass=$((pass + 1))
	printf 'ok - %s\n' "$*"
}
bad() {
	fail=$((fail + 1))
	printf 'not ok - %s\n' "$*"
}
check() { # DESCRIPTION COMMAND...: ok when COMMAND holds
	local what=$1
	shift
	if "$@"; then ok "$what"; else bad "$what"; fi
}

work="$(mktemp -d)"
live=
finish() {
	[[ -z "$live" ]] || kill "$live" 2>/dev/null || :
	chmod -R u+w -- "$work" 2>/dev/null || :
	rm -rf -- "$work"
}
trap finish EXIT
# shellcheck source=lib/scratch-sweep.sh
. "$lib"

self_ns="$(readlink "/proc/$$/ns/pid")"
self_start="$(scratch_start "$$")" || could_not_look "no start time for this shell in /proc/$$/stat"
# A pid that is gone: a child that has exited and been reaped.
bash -c 'exit 0' &
dead=$!
wait "$dead" || true
[[ ! -e "/proc/$dead" ]] || could_not_look "pid $dead was reused at once"
# A live run of this namespace: a sleeping child.
sleep 600 &
live=$!
live_start="$(scratch_start "$live")" || could_not_look "no start time for pid $live"

# ---- the marker
stamped="$work/stamped"
mkdir -p "$stamped"
scratch_stamp "$stamped"
check 'the marker is the whole line "<pid> <pid namespace> <start time>" of the shell that made the scratch' \
	test "$(cat "$stamped/.owner-pid")" == "$$ $self_ns $self_start"
check 'the marker is written whole and renamed into place (no temporary file stays)' test ! -e "$stamped/.owner-pid.tmp"
if scratch_owner_gone "$stamped" "$self_ns"; then bad 'a marker of this live shell does not read as gone'; else ok 'a marker of this live shell does not read as gone'; fi

# ---- the parent (links, . and .. are resolved before / is refused)
work_real="$(cd -P -- "$work" && pwd -P)"
ln -s / "$work/link-to-root"
ln -s "$work" "$work/link-to-work"
mkdir -p "$work/sub"
for p in / // /. /./ /proc/.. /proc/../ "$work/link-to-root" "$work/link-to-root/" '' relative/dir "$work/missing"; do
	if scratch_parent_of "$p" >/dev/null; then bad "TMPDIR '$p' is refused"; else ok "TMPDIR '$p' is refused"; fi
done
check 'a trailing slash is dropped from TMPDIR' test "$(scratch_parent_of "$work/")" == "$work_real"
check 'trailing slashes are dropped from TMPDIR' test "$(scratch_parent_of "$work//")" == "$work_real"
check 'a leading // is read as / (bash keeps it in pwd -P)' test "$(scratch_parent_of "/$work")" == "$work_real"
check 'a TMPDIR with .. resolves to the real directory' test "$(scratch_parent_of "$work/sub/..")" == "$work_real"
check 'a TMPDIR that is a link resolves to the directory it names' test "$(scratch_parent_of "$work/link-to-work")" == "$work_real"

# ---- the sweep refuses a parent or a prefix it cannot trust, and touches nothing
refuse="$work/refuse"
mkdir -p "$refuse/.123456" "$refuse/p.123456" "$refuse/x.123456"
touch -d '2 days ago' "$refuse/.123456" "$refuse/p.123456" "$refuse/x.123456"
refused() { # DESCRIPTION ARGS...: the sweep returns non-zero for ARGS and removes nothing under $refuse
	local what=$1 rc=0
	shift
	(scratch_sweep "$@") >/dev/null 2>&1 || rc=$?
	if [[ "$rc" != 0 && -d "$refuse/.123456" && -d "$refuse/p.123456" && -d "$refuse/x.123456" ]]; then ok "$what"; else bad "$what (exit $rc)"; fi
}
refused 'an empty prefix is refused (it would match .123456)' "$refuse" ''
for pre in . .. a/b '*' '?' -x 'a b' '../refuse/p'; do
	refused "the prefix '$pre' is refused" "$refuse" "$pre"
done
for par in '' relative/dir / // /. "$work/link-to-root" "$work/missing"; do
	refused "the parent '$par' is refused" "$par" p
done

# ---- trailing newlines in TMPDIR or a symlink target must not escape to parent or sibling directories
esc_p="$work/esc_parent"
esc_child="$esc_p/"$'\n'
mkdir -p "$esc_child" "$esc_p/pkg-upgrade-scripts.OUTSID/case"
printf '%s %s %s\n' "$dead" "$self_ns" "$self_start" >"$esc_p/pkg-upgrade-scripts.OUTSID/.owner-pid"

sib="$work/sib"
sib_nl="$work/sib"$'\n'
mkdir -p "$sib/pkg-upgrade-scripts.SIBLNG/case" "$sib_nl"
printf '%s %s %s\n' "$dead" "$self_ns" "$self_start" >"$sib/pkg-upgrade-scripts.SIBLNG/.owner-pid"

ln -s "$esc_child" "$work/clean-link"

for case_spec in \
	"trailing-newline child:$esc_child:$esc_p/pkg-upgrade-scripts.OUTSID" \
	"trailing-newline sibling:$sib_nl:$sib/pkg-upgrade-scripts.SIBLNG" \
	"clean symlink to trailing-newline dir:$work/clean-link:$esc_p/pkg-upgrade-scripts.OUTSID"; do
	label=${case_spec%%:*}
	rest=${case_spec#*:}
	target_dir=${rest%%:*}
	outside_dir=${rest#*:}
	if scratch_parent_of "$target_dir" >/dev/null; then
		bad "scratch_parent_of refuses $label"
	else
		ok "scratch_parent_of refuses $label"
	fi
	rc=0
	(scratch_sweep "$target_dir" pkg-upgrade-scripts none) >/dev/null 2>&1 || rc=$?
	if [[ "$rc" != 0 && -d "$outside_dir/case" ]]; then
		ok "scratch_sweep refuses $label and leaves outside directory intact"
	else
		bad "scratch_sweep refuses $label and leaves outside directory intact (exit $rc)"
	fi
done

# ---- the sweep
parent="$work/temp"
mkdir -p "$parent"
P=pkg-upgrade-scripts
# mk NAME MARKER AGE: a scratch as a battery makes it, with a box that links /proc. MARKER is the marker's bytes or -
# for none; AGE is fresh or old (two days).
mk() {
	local d="$parent/$P.$1"
	mkdir -p "$d/case/bin"
	: >"$d/case/calls"
	ln -s /proc "$d/case/proc"
	[[ "$2" == - ]] || printf '%s' "$2" >"$d/.owner-pid"
	[[ "$3" != old ]] || touch -d '2 days ago' "$d"
}
mk OWNRUN "$$ $self_ns $self_start"$'\n' fresh
mk KILLED "$dead $self_ns $self_start"$'\n' fresh
mk LIVERN "$live $self_ns $live_start"$'\n' fresh
mk REUSED "$live $self_ns $((live_start + 1))"$'\n' fresh
mk OLDRUN - old
mk FRESHR - fresh
mk TWOFLD "$live $self_ns"$'\n' fresh
mk CORRPT 'corrupt-marker-99999999'$'\n' fresh
mk CORROL 'corrupt-marker-99999999'$'\n' old
mk EXTRAF "$dead $self_ns $self_start extra"$'\n' fresh
mk EMPTYO '' old
mk EMPTYF '' fresh
mk NONNUM 'not-a-number'$'\n' old
mk SYMLNK - fresh
printf '%s\n' "$dead $self_ns $self_start" >"$work/dead-marker"
ln -s "$work/dead-marker" "$parent/$P.SYMLNK/.owner-pid"
mk SYMOSR - fresh
ln -s /etc/os-release "$parent/$P.SYMOSR/.owner-pid"
mk OTHERN "$dead pid:[1] $self_start"$'\n' fresh
mk OTHERO "$dead pid:[1] $self_start"$'\n' old
mk RDONLY "$dead $self_ns $self_start"$'\n' fresh
mkdir -p "$parent/$P.RDONLY/case/sealed"
: >"$parent/$P.RDONLY/case/sealed/file"
chmod 0555 "$parent/$P.RDONLY/case/sealed"
mk TOOLONG - old
mk SHORT - old
# Only exactly one line "<pid> <ns> <start>" reads as a marker; each of these names a dead pid of this namespace,
# so a scratch kept here was kept for its format alone.
mk MLINE "$dead $self_ns $self_start"$'\n''second-line'$'\n' fresh
mk LEADSP " $dead $self_ns $self_start"$'\n' fresh
mk TRAILS "$dead $self_ns $self_start "$'\n' fresh
mk DBLSPC "$dead  $self_ns $self_start"$'\n' fresh
mk TABSEP "$dead"$'\t'"$self_ns"$'\t'"$self_start"$'\n' fresh
mk CRLFMK "$dead $self_ns $self_start"$'\r\n' fresh
mk TWONLS "$dead $self_ns $self_start"$'\n\n' fresh
mk LONGMK "$dead $self_ns $self_start"$'\n'"$(printf '%0130d' 0)" fresh
mk BIGPID "99999999 $self_ns $self_start"$'\n' fresh
mk NOEOLN "$dead $self_ns $self_start" fresh
# A NUL in the marker; a command substitution would drop it and read the dead line around it.
mk NULMRK - fresh
printf '%s %s %s\0\n' "$dead" "$self_ns" "$self_start" >"$parent/$P.NULMRK/.owner-pid"
# An owner proven alive in this namespace keeps its scratch past the day rule.
mk LIVOLD "$live $self_ns $live_start"$'\n' old
other="$parent/bsdtar-3.7.2-2ubuntu0.8-noble-amd64"
mkdir -p "$other/root/usr" && touch -d '2 days ago' "$other"
target="$work/linked-away"
mkdir -p "$target" && : >"$target/keep" && touch -d '2 days ago' "$target"
ln -s "$target" "$parent/$P.LINKED"

rc=0
said="$( (scratch_sweep "$parent" "$P" "$parent/$P.OWNRUN") 2>&1 >/dev/null)" || rc=$?
check 'the sweep returns 0' test "$rc" == 0
check 'the sweep writes nothing on stderr (no byte of a marker is dropped with a warning)' test -z "$said"

gone() { [[ ! -e "$parent/$P.$1" && ! -L "$parent/$P.$1" ]]; }
kept() { [[ -d "$parent/$P.$1/case" ]]; }
check 'its own scratch is kept' kept OWNRUN
check 'a scratch whose marked pid is gone is removed at once, with its link to /proc' gone KILLED
check 'a scratch whose marked pid lives, with the same start time, is kept' kept LIVERN
check 'a scratch whose marked pid lives but started at another time (a reused pid) is removed' gone REUSED
check 'an unmarked scratch older than a day is removed' gone OLDRUN
check 'an unmarked scratch younger than a day is kept' kept FRESHR
check 'a fresh scratch with a two-field marker naming a live pid is kept' kept TWOFLD
check 'a fresh scratch whose marker is text with digits in it is kept' kept CORRPT
check 'a scratch with such a marker goes by the day rule' gone CORROL
check 'a fresh scratch whose marker has a fourth field is kept' kept EXTRAF
check 'a scratch with an empty marker goes by the day rule' gone EMPTYO
check 'a fresh scratch with an empty marker is kept' kept EMPTYF
check 'a scratch whose marker has no number goes by the day rule' gone NONNUM
check 'a fresh scratch whose marker is a link (to a dead marker line) is kept' kept SYMLNK
check 'the linked marker is not followed into a change' test "$(cat "$work/dead-marker")" == "$dead $self_ns $self_start"
check 'a fresh scratch whose marker links to /etc/os-release is kept' kept SYMOSR
check 'a fresh scratch marked in another pid namespace is kept' kept OTHERN
check 'a scratch marked in another pid namespace goes by the day rule' gone OTHERO
check 'a dead scratch with a read-only directory inside is removed' gone RDONLY
check 'a fresh scratch whose marker has a second line is kept' kept MLINE
check 'a fresh scratch whose marker starts with a space is kept' kept LEADSP
check 'a fresh scratch whose marker ends with a space is kept' kept TRAILS
check 'a fresh scratch whose marker has two spaces between fields is kept' kept DBLSPC
check 'a fresh scratch whose marker is split by tabs is kept' kept TABSEP
check 'a fresh scratch whose marker ends with CR LF is kept' kept CRLFMK
check 'a fresh scratch whose marker ends with an empty line is kept' kept TWONLS
check 'a fresh scratch whose marker is longer than 128 bytes is kept' kept LONGMK
check 'a fresh scratch whose marker names a pid beyond any pid_max is kept' kept BIGPID
check 'a marker without its final newline still reads (dead pid: removed)' gone NOEOLN
check 'a fresh scratch whose marker holds a NUL is kept' kept NULMRK
check 'a scratch older than a day whose owner is alive in this namespace is kept' kept LIVOLD
check 'a name longer than the mktemp template is outside the sweep' test -d "$parent/$P.TOOLONG/case"
check 'a name shorter than the mktemp template is outside the sweep' test -d "$parent/$P.SHORT/case"
check 'a directory outside the scratch pattern is kept' test -d "$other/root/usr"
check 'a link with the scratch name is neither removed nor followed' test -L "$parent/$P.LINKED" -a -f "$target/keep"
check '/proc is untouched' test -d /proc/self

# The parent may be named through a link: the sweep works in the directory it names, and OWN is matched by identity.
mk VIALNK "$dead $self_ns $self_start"$'\n' fresh
ln -s "$parent" "$work/parent-link"
(scratch_sweep "$work/parent-link" "$P" "$work/parent-link/$P.OWNRUN") || bad 'the sweep through a linked parent returns 0'
check 'a sweep through a linked parent removes a dead scratch' gone VIALNK
check 'a sweep through a linked parent keeps its own scratch named through the link' kept OWNRUN

# Measured: the sweeper itself in another pid namespace (its /proc does not show the live run).
if command -v unshare >/dev/null 2>&1 && unshare -Urpf --mount-proc true 2>/dev/null; then
	mk XNSLIV "$live $self_ns $live_start"$'\n' fresh
	unshare -Urpf --mount-proc bash -c '. "$1"; scratch_sweep "$2" "$3" none' sweep "$lib" "$parent" "$P" 2>/dev/null || :
	check 'a sweeper in another pid namespace keeps the live scratch of this one' kept XNSLIV
else
	printf '# skip - the sweeper in a new pid namespace: unshare -Urpf --mount-proc is not available here\n'
fi

# ---- the batteries: each refuses a TMPDIR of / before it makes anything, and wires the helper in order.
ln_of() { { grep -nE -m1 -- "$1" "$script" | cut -d: -f1; } || :; } # PATTERN: the first line of $script that matches, or nothing
# A line a battery lacks is reported as missing, not an abort of this script under pipefail.
if absent="$(script="$lib" ln_of '^no such line in the helper$')"; then
	check 'ln_of answers nothing, without failing, for a line that is absent' test -z "$absent"
else
	bad 'ln_of answers nothing, without failing, for a line that is absent'
fi
for name in test-package-upgrade-scripts:pkg-upgrade-scripts test-archlinux-record-custody:arch-record-custody \
	test-package-manifest-custody:pkg-manifest-custody; do
	script="$root_dir/scripts/${name%%:*}.sh"
	prefix=${name#*:}
	[[ -f "$script" ]] || { bad "${name%%:*}.sh is present"; continue; }
	for t in / //; do
		rc=0
		out="$(TMPDIR=$t bash "$script" 2>&1 >/dev/null)" || rc=$?
		if [[ "$rc" == 2 && "$out" == *'TMPDIR must be an existing absolute directory other than /'* ]]; then
			ok "${name%%:*}.sh refuses TMPDIR=$t (exit 2)"
		else
			bad "${name%%:*}.sh refuses TMPDIR=$t (exit $rc: ${out:0:160})"
		fi
	done
	check "no $prefix scratch was made in /" test -z "$(find / -maxdepth 1 -name "$prefix.*" 2>/dev/null)"
	# The order that makes the sweep safe and useful: the helper, the parent, the scratch, its trap, the marker, the
	# sweep, and only then the first box (each box links /proc).
	l_src=$(ln_of '^\. "\$sweep_lib"$')
	l_par=$(ln_of '^scratch_parent="\$\(scratch_parent_of "\$\{TMPDIR:-\}"\)"')
	l_mk=$(ln_of "^scratch=\"\\\$\\(mktemp -d \"\\\$scratch_parent/${prefix}\\.XXXXXX\"\\)\"\$")
	l_trap=$(ln_of '^trap cleanup EXIT INT TERM$')
	l_stamp=$(ln_of '^scratch_stamp "\$scratch"')
	l_sweep=$(ln_of "^scratch_sweep \"\\\$scratch_parent\" ${prefix} \"\\\$scratch\"\$")
	l_box=$(ln_of '^new_box [A-Za-z0-9]')
	order="src=${l_src:-none} parent=${l_par:-none} mktemp=${l_mk:-none} trap=${l_trap:-none} stamp=${l_stamp:-none} sweep=${l_sweep:-none} first-box=${l_box:-none}"
	if [[ -n "$l_src" && -n "$l_par" && -n "$l_mk" && -n "$l_trap" && -n "$l_stamp" && -n "$l_sweep" && -n "$l_box" ]] &&
		((l_src < l_par && l_par < l_mk && l_mk < l_trap && l_trap < l_stamp && l_stamp < l_sweep && l_sweep < l_box)); then
		ok "${name%%:*}.sh sources the helper, makes its scratch, marks it and sweeps before its first box ($order)"
	else
		bad "${name%%:*}.sh sources the helper, makes its scratch, marks it and sweeps before its first box ($order)"
	fi
	check "${name%%:*}.sh has no sweep of its own beside the helper" test -z "$(grep -n 'sweep_stale_scratch' "$script")"
done

printf '\n%s: %d ok, %d not ok\n' "$me" "$pass" "$fail"
[[ "$fail" == 0 ]] || exit 1
