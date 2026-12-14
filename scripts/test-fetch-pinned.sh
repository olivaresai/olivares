#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-fetch-pinned.sh — finite offline battery for scripts/fetch-pinned.sh, and for the one caller that has no
# battery of its own, scripts/ensure-pitr-pg-binaries.sh (ensure-bsdtar.sh and userspace/ensure-pg16-client.sh are
# measured with the cache in their own batteries).
#
# The network never moves: `curl` is a port that follows a plan (fail with an exit code and an HTTP code, then
# serve the fixture), and `date` and `sleep` are a fake clock, so the retry schedule and the 180 s window are
# measured exactly and in milliseconds. A canary `curl` fails and records that it was reached.
#
# exit 0  every case held
# exit 1  a case failed — the helper's behaviour changed
# exit 2  could not look: a tool this battery needs is absent. NEVER reported as a pass.
set -euo pipefail
LC_ALL=C
export LC_ALL

me=test-fetch-pinned
root_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
helper="$root_dir/scripts/fetch-pinned.sh"
pitr="$root_dir/scripts/ensure-pitr-pg-binaries.sh"

could_not_look() {
	printf '%s: COULD NOT CHECK — %s\n' "$me" "$*" >&2
	exit 2
}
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

[[ -f "$helper" ]] || could_not_look "the helper under test is absent: $helper"
[[ -f "$pitr" ]] || could_not_look "the caller under test is absent: $pitr"
for tool in date sleep timeout touch dpkg-deb sha256sum stat mktemp mkfifo ln ls head yes seq tr cut grep sed find; do
	command -v "$tool" >/dev/null 2>&1 || could_not_look "missing $tool, needed by this battery"
done
real_sleep="$(command -v sleep)"
real_date="$(command -v date)"
real_rm="$(command -v rm)"
real_cp="$(command -v cp)"
real_mv="$(command -v mv)"
real_dpkg_deb="$(command -v dpkg-deb)"

scratch_parent="${TMPDIR:-/tmp}"
case "$scratch_parent" in
/*) ;;
*) could_not_look "TMPDIR must be absolute, got '$scratch_parent'" ;;
esac
scratch="$(mktemp -d "$scratch_parent/test-fetch-pinned.XXXXXX" 2>/dev/null)" ||
	could_not_look "mktemp could not create a scratch directory under $scratch_parent"
[[ -n "$scratch" && -d "$scratch" && ! -L "$scratch" ]] ||
	could_not_look "mktemp did not produce a plain scratch directory: '$scratch'"
trap 'rm -rf -- "$scratch"' EXIT

# --- fixtures ------------------------------------------------------------------
fx="$scratch/fixtures"
mkdir -p "$fx"
good="$fx/pkg_1.0_amd64.deb"
head -c 70000 <(yes 'pinned fixture bytes') >"$good"
size="$(stat -c '%s' "$good")"
sha="$(sha256sum "$good" | cut -d' ' -f1)"
# Same length, other content: caught by the digest, not by the cheaper size check in front of it.
wrong="$fx/wrong.deb"
head -c 70000 <(yes 'pinned fixture bytez') >"$wrong"
wrong_sha="$(sha256sum "$wrong" | cut -d' ' -f1)"
short="$fx/short.deb"
head -c 1000 "$good" >"$short"
url="https://fixture.invalid/pool/pkg_1.0_amd64.deb"
# 30 s + 70000 bytes at 64 KiB/s, rounded up.
want_max_time=32

# --- ports ---------------------------------------------------------------------
# net: curl follows $scratch/plan, one line per call: «EXIT HTTP SECONDS» fails after moving the fake clock; with the
# plan spent it serves the file named in $scratch/serve, then runs $scratch/hook if there is one (something that
# happens to the disk during a download). date and sleep are the fake clock; rm and cp are watched, and cp runs
# $scratch/cphook after copying if there is one. mv plays the other job of a race when $scratch/mvrace names one:
# «aside-taken» moves a move-aside's source away just before it, «entry-taken» moves a published entry away just after.
net="$scratch/net"
mkdir -p "$net"
cat >"$net/curl" <<STUBEOF
#!/usr/bin/env bash
set -uo pipefail
printf '%s\n' "\$*" >>"$scratch/curl.argv"
out=; url=
while [[ \$# -gt 0 ]]; do
	case "\$1" in
	-o) out=\$2; shift 2 ;;
	https://*) url=\$1; shift ;;
	*) shift ;;
	esac
done
[[ -n "\$out" && -n "\$url" ]] || exit 90
case "\$out" in "$scratch"/*) ;; *) printf 'curl stub refused to write outside the scratch: %s\n' "\$out" >&2; exit 91 ;; esac
step="\$(head -n 1 "$scratch/plan" 2>/dev/null || true)"
if [[ -n "\$step" ]]; then
	sed -i 1d "$scratch/plan"
	read -r rc code secs <<<"\$step"
	printf '%s\n' \$((\$(cat "$scratch/clock") + secs)) >"$scratch/clock"
	printf 'curl: (%s) fixture failure\n' "\$rc" >&2
	printf '%s' "\$code"
	exit "\$rc"
fi
cp -- "\$(cat "$scratch/serve")" "\$out"
[[ ! -f "$scratch/hook" ]] || bash "$scratch/hook"
printf '200'
STUBEOF
cat >"$net/date" <<STUBEOF
#!/usr/bin/env bash
if [[ "\$*" == '+%s' ]]; then cat "$scratch/clock"; else exec "$real_date" "\$@"; fi
STUBEOF
cat >"$net/sleep" <<STUBEOF
#!/usr/bin/env bash
printf '%s\n' "\$1" >>"$scratch/sleeps"
printf '%s\n' \$((\$(cat "$scratch/clock") + \$1)) >"$scratch/clock"
STUBEOF
cat >"$net/rm" <<STUBEOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >>"$scratch/rm.argv"
exec "$real_rm" "\$@"
STUBEOF
cat >"$net/cp" <<STUBEOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >>"$scratch/cp.argv"
"$real_cp" "\$@"
rc=\$?
[[ ! -f "$scratch/cphook" ]] || bash "$scratch/cphook"
exit \$rc
STUBEOF
cat >"$net/mv" <<STUBEOF
#!/usr/bin/env bash
race="\$(cat "$scratch/mvrace" 2>/dev/null)"
src=\${*: -2:1}
dst=\${*: -1}
if [[ "\$race" == aside-taken && "\$dst" == */aside ]]; then
	"$real_mv" -fT -- "\$src" "$scratch/race-taken"
fi
(exec -a mv "$real_mv" "\$@")
rc=\$?
if [[ "\$race" == entry-taken && "\$src" == */part && \$rc == 0 ]]; then
	"$real_mv" -fT -- "\$dst" "$scratch/race-taken"
fi
exit \$rc
STUBEOF
chmod +x "$net/curl" "$net/date" "$net/sleep" "$net/rm" "$net/cp" "$net/mv"
canary="$scratch/canary"
mkdir -p "$canary"
cat >"$canary/curl" <<STUBEOF
#!/usr/bin/env bash
printf '%s\n' "\$*" >>"$scratch/canary.argv"
printf 'network canary: curl must not be invoked in this mode\n' >&2
exit 97
STUBEOF
chmod +x "$canary/curl"

# reset PLAN SERVE: a fresh plan, the file to serve, no hooks, no race, a fresh clock and fresh records.
reset() {
	printf '%s' "$1" >"$scratch/plan"
	printf '%s\n' "$2" >"$scratch/serve"
	rm -f -- "$scratch/hook" "$scratch/cphook" "$scratch/mvrace"
	rm -rf -- "$scratch/race-taken"
	printf '1000000\n' >"$scratch/clock"
	: >"$scratch/curl.argv"
	: >"$scratch/canary.argv"
	: >"$scratch/sleeps"
	: >"$scratch/rm.argv"
	: >"$scratch/cp.argv"
}
# run LABEL PORTDIR ARGS... — runs the helper with PORTDIR before $run_path, under a 60 s timeout (a helper that hangs
# ends rc 124 instead of holding the battery) and, when $run_fsize is set, that file size limit in KiB; sets rc,
# rc_out and rc_err.
run_path=$PATH
run_fsize=
run() {
	local label=$1 portdir=$2
	shift 2
	local o="$scratch/out/$label.stdout" e="$scratch/out/$label.stderr"
	mkdir -p "$scratch/out"
	set +e
	(
		[[ -z "$run_fsize" ]] || ulimit -f "$run_fsize"
		exec timeout -k 5 60 env PATH="$portdir:$run_path" bash "$helper" "$@"
	) >"$o" 2>"$e"
	rc=$?
	set -e
	rc_out="$(cat "$o")"
	rc_err="$(cat "$e")"
}
calls() { grep -c '' "$scratch/curl.argv" || true; }
lines() { printf '%s' "$1" | grep -c '' || true; }
matches() { [[ -f "$1" && "$(sha256sum "$1" | cut -d' ' -f1)" == "$sha" ]]; }
# leftovers DIR: what the helper may have left besides its results (temporary files, staging directories).
leftovers() { find "$1" -name '.fetch-pinned.*' -o -name '.staging.*' | sort; }

# --- 1. no cache: the bytes reach --out and nothing else stays -----------------
reset '' "$good"
d1="$scratch/d1"
mkdir -p "$d1"
run c1 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d1/pkg.deb"
if [[ "$rc" == 0 && -z "$rc_out" && -z "$rc_err" ]] && matches "$d1/pkg.deb" && [[ -z "$(leftovers "$d1")" ]]; then
	ok "without a cache the pinned bytes reach --out, stdout and stderr stay silent, nothing else stays"
else
	bad "no cache: rc=$rc stdout='$rc_out' stderr='$rc_err' leftovers='$(leftovers "$d1")'"
fi

# --- 2. the bounds and HTTPS restrictions in curl's argv -----------------------
argv="$(head -n 1 "$scratch/curl.argv")"
for want in '--fail' "--proto =https" "--proto-redir =https" '--tlsv1.2' '--connect-timeout 15' \
	'--speed-limit 1024' '--speed-time 20' "--max-time $want_max_time" "--max-filesize $size" "$url"; do
	if [[ " $argv " == *" $want "* ]]; then ok "curl argv carries $want"; else bad "curl argv lacks $want: $argv"; fi
done
for unwanted in '--insecure' ' -k ' '--retry' '--proto-default'; do
	if [[ " $argv " != *"$unwanted"* ]]; then ok "curl argv carries no $unwanted"; else bad "curl argv carries $unwanted: $argv"; fi
done

# --- 3. a cold cache is filled; a warm one serves offline ----------------------
cache="$scratch/cache"
entry="$cache/$sha/pkg.deb"
reset '' "$good"
d3="$scratch/d3"
mkdir -p "$d3"
run c3 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d3/pkg.deb" --cache-dir "$cache"
if [[ "$rc" == 0 && -z "$rc_out" && -z "$rc_err" ]] && matches "$d3/pkg.deb" && matches "$entry" &&
	[[ -z "$(leftovers "$cache")$(leftovers "$d3")" ]]; then
	ok "a cold cache: one download, published at <cache>/<sha256>/<name>, no staging left"
else
	bad "cold cache: rc=$rc stderr='$rc_err' leftovers='$(leftovers "$cache")$(leftovers "$d3")'"
fi
reset '' "$good"
d4="$scratch/d4"
mkdir -p "$d4"
run c4 "$canary" --url "$url" --size "$size" --sha256 "$sha" --out "$d4/pkg.deb" --cache-dir "$cache"
if [[ "$rc" == 0 && -z "$rc_out" && -z "$rc_err" && ! -s "$scratch/canary.argv" ]] && matches "$d4/pkg.deb"; then
	ok "a warm cache: --out is served with the network canary untouched"
else
	bad "warm cache: rc=$rc stderr='$rc_err' canary='$(cat "$scratch/canary.argv")'"
fi

# --- 4. a corrupt entry is not used, and a verified download replaces it -------
cp -- "$wrong" "$entry"
ino_before="$(stat -c '%i' "$entry")"
reset '' "$good"
d5="$scratch/d5"
mkdir -p "$d5"
run c5 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d5/pkg.deb" --cache-dir "$cache"
if [[ "$rc" == 0 && -z "$rc_out" && "$(lines "$rc_err")" == 1 && "$rc_err" == *"does not match its pin"* &&
	"$rc_err" == *"obtained $wrong_sha"* && "$(calls)" == 1 ]] && matches "$d5/pkg.deb" && matches "$entry"; then
	ok "a corrupt entry: one stderr line naming what it holds, one download, --out and the entry hold the pin"
else
	bad "corrupt entry: rc=$rc calls=$(calls) stderr='$rc_err'"
fi
if [[ "$(stat -c '%i' "$entry")" != "$ino_before" ]] && ! grep -qF -- "$entry" "$scratch/rm.argv"; then
	ok "the corrupt entry was replaced by rename, never deleted first"
else
	bad "the corrupt entry was not replaced by rename: rm calls '$(cat "$scratch/rm.argv")'"
fi
# ...and the wrong size is named the same way, before any hash.
cp -- "$short" "$entry"
reset '' "$good"
run c5b "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d5/pkg.deb" --cache-dir "$cache"
# The entry is never copied: the short one is named by its size without being opened, and --out gets a copy of the
# download itself.
if [[ "$rc" == 0 && "$(lines "$rc_err")" == 1 && "$rc_err" == *"expected $size bytes, obtained 1000"* &&
	"$(grep -cF -- "$entry" "$scratch/cp.argv" || true)" == 0 ]] && matches "$entry" && matches "$d5/pkg.deb"; then
	ok "a short entry is named by its size and never opened; --out gets the download, and the entry is replaced"
else
	bad "short entry: rc=$rc stderr='$rc_err' copies='$(cat "$scratch/cp.argv")'"
fi

# --- 5. transient answers, then the file ---------------------------------------
cache6="$scratch/cache6"
reset $'22 503 0\n56 000 0\n28 000 0\n' "$good"
d6="$scratch/d6"
mkdir -p "$d6"
run c6 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d6/pkg.deb" --cache-dir "$cache6"
if [[ "$rc" == 0 && -z "$rc_out" && "$(calls)" == 4 && "$(tr '\n' ' ' <"$scratch/sleeps")" == '2 4 8 ' &&
	"$(grep -c 'retrying in' <<<"$rc_err")" == 3 ]] && matches "$d6/pkg.deb" && matches "$cache6/$sha/pkg.deb"; then
	ok "a 503, a reset and a timeout are retried after 2, 4 and 8 s, then the file is kept and cached"
else
	bad "transient then success: rc=$rc calls=$(calls) sleeps='$(tr '\n' ' ' <"$scratch/sleeps")' stderr='$rc_err'"
fi
for code in '7 000' '6 000' '18 000' '35 000' '52 000' '55 000' '92 000' '22 408' '22 429' '22 500' '22 502' '22 504'; do
	reset "$code 0"$'\n' "$good"
	run "c6-${code// /-}" "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d6/pkg.deb"
	if [[ "$rc" == 0 && "$(calls)" == 2 ]]; then
		ok "curl exit/HTTP $code is transient: retried once, then served"
	else
		bad "curl exit/HTTP $code: rc=$rc calls=$(calls) stderr='$rc_err'"
	fi
done

# --- 6. every attempt failing: the window, then rc 2 and nothing kept ----------
cache7="$scratch/cache7"
reset "$(for _ in $(seq 40); do printf '22 503 0\n'; done)" "$good"
d7="$scratch/d7"
mkdir -p "$d7"
run c7 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d7/pkg.deb" --cache-dir "$cache7"
if [[ "$rc" == 2 && -z "$rc_out" && "$(calls)" == 9 && "$(tr '\n' ' ' <"$scratch/sleeps")" == '2 4 8 16 30 30 30 30 ' &&
	"$rc_err" == *'COULD NOT LOOK'*'retry window is spent'* && ! -e "$d7/pkg.deb" && ! -e "$cache7/$sha/pkg.deb" &&
	-z "$(leftovers "$cache7")$(leftovers "$d7")" ]]; then
	ok "answers that fail at once: 9 attempts in the 180 s window, rc 2, no entry, no --out, no staging"
else
	bad "every attempt failing: rc=$rc calls=$(calls) sleeps='$(tr '\n' ' ' <"$scratch/sleeps")' stderr='$rc_err'"
fi
# Stalled answers (cut after 20 s each) fit 6 attempts: at 0, 22, 46, 74, 110 and 160 s.
reset "$(for _ in $(seq 40); do printf '28 000 20\n'; done)" "$good"
run c7b "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d7/pkg.deb" --cache-dir "$cache7"
if [[ "$rc" == 2 && "$(calls)" == 6 && "$(tr '\n' ' ' <"$scratch/sleeps")" == '2 4 8 16 30 ' && ! -e "$d7/pkg.deb" ]]; then
	ok "stalled answers: 6 attempts in the 180 s window, then rc 2"
else
	bad "stalled answers: rc=$rc calls=$(calls) sleeps='$(tr '\n' ' ' <"$scratch/sleeps")' stderr='$rc_err'"
fi

# --- 7. an answer that is not transient is final --------------------------------
for code in '22 404' '22 403' '63 000' '1 000' '60 000'; do
	reset "$code 0"$'\n' "$good"
	run "c8-${code// /-}" "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d7/pkg.deb" --cache-dir "$cache7"
	if [[ "$rc" == 2 && "$(calls)" == 1 && ! -s "$scratch/sleeps" && "$rc_err" == *'not transient'* && ! -e "$d7/pkg.deb" &&
		-z "$(leftovers "$cache7")" ]]; then
		ok "curl exit/HTTP $code is final: one attempt, rc 2, nothing kept"
	else
		bad "curl exit/HTTP $code: rc=$rc calls=$(calls) stderr='$rc_err'"
	fi
done

# --- 8. wrong bytes from the network: rc 2, expected and obtained, nothing kept --
for case_ in "wrong|$wrong|sha256: expected $sha, obtained $wrong_sha" "short|$short|size: expected $size bytes, obtained 1000"; do
	IFS='|' read -r label file want <<<"$case_"
	reset '' "$file"
	run "c9-$label" "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d7/pkg.deb" --cache-dir "$cache7"
	if [[ "$rc" == 2 && -z "$rc_out" && "$rc_err" == *"$want"* && "$(calls)" == 1 && ! -e "$d7/pkg.deb" &&
		! -e "$cache7/$sha/pkg.deb" && -z "$(leftovers "$cache7")$(leftovers "$d7")" ]]; then
		ok "$label bytes from the network: rc 2 naming expected and obtained, not retried, nothing cached, no --out"
	else
		bad "$label bytes: rc=$rc calls=$(calls) stderr='$rc_err'"
	fi
done

# --- 9. arguments ---------------------------------------------------------------
mkdir -p "$scratch/real-dir"
ln -s "$scratch/real-dir" "$scratch/link-dir"
ln -s "$scratch/real-dir/x.deb" "$scratch/link.deb"
for case_ in \
	'http URL|--url|http://fixture.invalid/pkg.deb|https://' \
	'ftp URL|--url|ftp://fixture.invalid/pkg.deb|https://' \
	'empty URL|--url||https://' \
	'relative --out|--out|rel/pkg.deb|absolute' \
	'symlinked --out|--out|'"$scratch/link.deb"'|symbolic link' \
	'directory --out|--out|'"$scratch/real-dir"'|is a directory' \
	'--out in a missing directory|--out|'"$scratch/absent/pkg.deb"'|does not exist' \
	'relative --cache-dir|--cache-dir|rel/cache|absolute' \
	'--cache-dir with a trailing slash|--cache-dir|'"$scratch/cache/"'|slash' \
	'symlinked --cache-dir|--cache-dir|'"$scratch/link-dir"'|symbolic link' \
	'zero --size|--size|0|positive' \
	'non-numeric --size|--size|12k|positive' \
	'short --sha256|--sha256|abc|64 lowercase hex' \
	'uppercase --sha256|--sha256|'"${sha^^}"'|64 lowercase hex'; do
	IFS='|' read -r label flag value want <<<"$case_"
	args=(--url "$url" --size "$size" --sha256 "$sha" --out "$d7/pkg.deb" --cache-dir "$cache7")
	for i in "${!args[@]}"; do
		[[ "${args[i]}" != "$flag" ]] || args[i+1]=$value
	done
	reset '' "$good"
	run "c10-${label// /-}" "$canary" "${args[@]}"
	if [[ "$rc" == 2 && -z "$rc_out" && "$rc_err" == *"$want"* && ! -s "$scratch/canary.argv" && ! -e "$d7/pkg.deb" ]]; then
		ok "$label is refused before the network"
	else
		bad "$label: rc=$rc stderr='$rc_err' canary='$(cat "$scratch/canary.argv")'"
	fi
done
for argv_case in '--url' '--bogus x' ''; do
	read -r -a extra <<<"$argv_case"
	reset '' "$good"
	run c11 "$canary" "${extra[@]}"
	if [[ "$rc" == 2 && "$rc_err" == *'usage:'* || "$rc" == 2 && -z "$argv_case" ]]; then
		ok "argv '$argv_case' is refused with rc 2"
	else
		bad "argv '$argv_case': rc=$rc stderr='$rc_err'"
	fi
done

# --- 10. two concurrent fetches into one cache ---------------------------------
# Each port waits until both downloads are under way, so both publish to one entry name: both runs succeed, one
# valid entry remains and no staging is left.
barrier="$scratch/barrier"
mkdir -p "$barrier"
cat >"$barrier/curl" <<STUBEOF
#!/usr/bin/env bash
set -uo pipefail
out=; url=
while [[ \$# -gt 0 ]]; do
	case "\$1" in
	-o) out=\$2; shift 2 ;;
	https://*) url=\$1; shift ;;
	*) shift ;;
	esac
done
: >"$scratch/arrived.\$\$"
for _ in \$(seq 100); do
	[[ "\$(find "$scratch" -maxdepth 1 -name 'arrived.*' | wc -l)" -ge 2 ]] && break
	"$real_sleep" 0.1
done
cp -- "$good" "\$out"
printf '200'
STUBEOF
chmod +x "$barrier/curl"
cache12="$scratch/cache12"
mkdir -p "$scratch/d12a" "$scratch/d12b" "$scratch/out"
set +e
env PATH="$barrier:$PATH" bash "$helper" --url "$url" --size "$size" --sha256 "$sha" --out "$scratch/d12a/pkg.deb" \
	--cache-dir "$cache12" >"$scratch/out/c12a.stdout" 2>"$scratch/out/c12a.stderr" &
pid_a=$!
env PATH="$barrier:$PATH" bash "$helper" --url "$url" --size "$size" --sha256 "$sha" --out "$scratch/d12b/pkg.deb" \
	--cache-dir "$cache12" >"$scratch/out/c12b.stdout" 2>"$scratch/out/c12b.stderr" &
pid_b=$!
wait "$pid_a"
rc_a=$?
wait "$pid_b"
rc_b=$?
set -e
arrived="$(find "$scratch" -maxdepth 1 -name 'arrived.*' | wc -l)"
entries="$(find "$cache12" -type f | wc -l)"
if [[ "$rc_a" == 0 && "$rc_b" == 0 && "$arrived" == 2 && "$entries" == 1 ]] && matches "$cache12/$sha/pkg.deb" &&
	matches "$scratch/d12a/pkg.deb" && matches "$scratch/d12b/pkg.deb" && [[ -z "$(leftovers "$cache12")" ]]; then
	ok "two concurrent downloads into one cache: both rc 0, one valid entry, no staging left"
else
	bad "concurrent: rc=$rc_a/$rc_b arrived=$arrived entries=$entries $(cat "$scratch/out/c12a.stderr" "$scratch/out/c12b.stderr")"
fi

# --- 11. ensure-pitr-pg-binaries.sh through the helper --------------------------
# A private copy whose pin block holds one fixture package with the four majors' programs, and the helper beside
# it where the copy looks for it. The fixture programs are shell scripts, so ldd finds no library to miss.
pfx="$fx/pitr/root"
for m in 15 16 17 18; do
	mkdir -p "$pfx/usr/lib/postgresql/$m/bin"
	for b in initdb postgres pg_basebackup; do
		printf '#!/bin/sh\nexit 0\n' >"$pfx/usr/lib/postgresql/$m/bin/$b"
	done
	printf '#!/bin/sh\necho "pg_ctl (PostgreSQL) %s.1"\n' "$m" >"$pfx/usr/lib/postgresql/$m/bin/pg_ctl"
	chmod 0755 "$pfx/usr/lib/postgresql/$m/bin/"*
done
mkdir -p "$pfx/DEBIAN"
printf 'Package: fixture-pg\nVersion: 1.0-1\nArchitecture: amd64\nMaintainer: Olivares fixture <fixture@example.invalid>\nDescription: offline fixture for test-fetch-pinned\n' \
	>"$pfx/DEBIAN/control"
pdeb="$fx/pitr/fixture-pg_1.0-1_amd64.deb"
"$real_dpkg_deb" --build --root-owner-group "$pfx" "$pdeb" >/dev/null 2>&1 ||
	could_not_look "dpkg-deb could not build the PostgreSQL fixture package"
psize="$(stat -c '%s' "$pdeb")"
psha="$(sha256sum "$pdeb" | cut -d' ' -f1)"
pdir="$scratch/pitr"
mkdir -p "$pdir"
[[ "$(grep -c '^# >>> PINS$' "$pitr")" == 1 ]] || could_not_look "ensure-pitr-pg-binaries.sh must carry one '# >>> PINS' sentinel"
{
	sed '/^# >>> PINS$/,$d' "$pitr"
	printf "# >>> PINS\nROWS='\nfixture-pg|1.0-1|https://fixture.invalid/pool/fixture-pg_1.0-1_amd64.deb|%s|%s\n'\n# <<< PINS\n" "$psize" "$psha"
	sed '1,/^# <<< PINS$/d' "$pitr"
} >"$pdir/ensure-pitr-pg-binaries.sh"
cp -- "$helper" "$pdir/fetch-pinned.sh"
pcache="$scratch/pitr-cache"
# run_pitr LABEL PORTDIR ARGS...
run_pitr() {
	local label=$1 portdir=$2
	shift 2
	set +e
	env -u LD_LIBRARY_PATH PATH="$portdir:$PATH" bash "$pdir/ensure-pitr-pg-binaries.sh" "$@" \
		>"$scratch/out/$label.stdout" 2>"$scratch/out/$label.stderr"
	rc=$?
	set -e
	rc_out="$(cat "$scratch/out/$label.stdout")"
	rc_err="$(cat "$scratch/out/$label.stderr")"
}
want_env() {
	printf 'OLIVARES_TEST_PITR_BINDIRS=15=%s/root/usr/lib/postgresql/15/bin,16=%s/root/usr/lib/postgresql/16/bin,17=%s/root/usr/lib/postgresql/17/bin,18=%s/root/usr/lib/postgresql/18/bin\nLD_LIBRARY_PATH=%s/root/usr/lib/x86_64-linux-gnu' \
		"$1" "$1" "$1" "$1" "$1"
}
reset '' "$pdeb"
run_pitr p1 "$net" --dest "$scratch/pitr-d1" --cache-dir "$pcache"
if [[ "$rc" == 0 && "$rc_out" == "$(want_env "$scratch/pitr-d1")" && "$(calls)" == 1 && -f "$pcache/$psha/fixture-pg_1.0-1_amd64.deb" ]]; then
	ok "ensure-pitr-pg-binaries.sh fetches through the helper into --cache-dir; stdout is exactly its two env lines"
else
	bad "pitr cold cache: rc=$rc calls=$(calls) stdout='$rc_out' stderr='$rc_err'"
fi
if grep -q -- '--speed-time 20' "$scratch/curl.argv"; then
	ok "ensure-pitr-pg-binaries.sh's download carries the helper's bounds"
else
	bad "pitr download argv: $(cat "$scratch/curl.argv")"
fi
reset '' "$pdeb"
run_pitr p2 "$canary" --dest "$scratch/pitr-d2" --cache-dir "$pcache"
if [[ "$rc" == 0 && "$rc_out" == "$(want_env "$scratch/pitr-d2")" && ! -s "$scratch/canary.argv" ]]; then
	ok "ensure-pitr-pg-binaries.sh with a warm --cache-dir never reaches the network"
else
	bad "pitr warm cache: rc=$rc stdout='$rc_out' stderr='$rc_err' canary='$(cat "$scratch/canary.argv")'"
fi
# The cache is a convenience: a corrupt entry is replaced, and the caller still checks what it receives.
printf 'corrupt' >"$pcache/$psha/fixture-pg_1.0-1_amd64.deb"
reset '' "$pdeb"
run_pitr p3 "$net" --dest "$scratch/pitr-d3" --cache-dir "$pcache"
if [[ "$rc" == 0 && "$rc_out" == "$(want_env "$scratch/pitr-d3")" && "$rc_err" == *'does not match its pin'* && "$(calls)" == 1 ]]; then
	ok "ensure-pitr-pg-binaries.sh replaces a corrupt cache entry by a verified download"
else
	bad "pitr corrupt entry: rc=$rc stderr='$rc_err'"
fi
for case_ in "relative|rel/cache|absolute" "trailing slash|$pcache/|slash" "symlink|$scratch/link-dir|symbolic link"; do
	IFS='|' read -r label value want <<<"$case_"
	reset '' "$pdeb"
	run_pitr "p4-${label// /-}" "$canary" --dest "$scratch/pitr-d4" --cache-dir "$value"
	if [[ "$rc" == 2 && -z "$rc_out" && "$rc_err" == *"$want"* && ! -e "$scratch/pitr-d4" && ! -s "$scratch/canary.argv" ]]; then
		ok "ensure-pitr-pg-binaries.sh refuses a $label --cache-dir before anything is created"
	else
		bad "pitr $label --cache-dir: rc=$rc stderr='$rc_err'"
	fi
done
mkdir -p "$scratch/pitr-artifacts"
reset '' "$pdeb"
run_pitr p5 "$canary" --dest "$scratch/pitr-d5" --cache-dir "$pcache" --artifact-dir "$scratch/pitr-artifacts"
if [[ "$rc" == 2 && -z "$rc_out" && "$rc_err" == *'--artifact-dir'* && ! -e "$scratch/pitr-d5" ]]; then
	ok "ensure-pitr-pg-binaries.sh refuses --cache-dir together with --artifact-dir"
else
	bad "pitr --cache-dir with --artifact-dir: rc=$rc stderr='$rc_err'"
fi
cp -- "$pdeb" "$scratch/pitr-artifacts/"
reset '' "$pdeb"
run_pitr p6 "$canary" --dest "$scratch/pitr-d6" --artifact-dir "$scratch/pitr-artifacts"
if [[ "$rc" == 0 && "$rc_out" == "$(want_env "$scratch/pitr-d6")" && ! -s "$scratch/canary.argv" ]]; then
	ok "ensure-pitr-pg-binaries.sh's offline --artifact-dir mode is unchanged"
else
	bad "pitr --artifact-dir: rc=$rc stdout='$rc_out' stderr='$rc_err'"
fi

# --- 12. publication needs no lock ------------------------------------------------
# Only the tools the helper and the ports use are on PATH, flock not among them: a rename of verified bytes needs no
# lock tool and leaves no lock file.
bare="$scratch/bare"
mkdir -p "$bare"
for tool in bash sha256sum stat cut cp mv mktemp mkdir find cat head sed; do
	ln -s "$(command -v "$tool")" "$bare/$tool"
done
cache13="$scratch/cache13"
d13="$scratch/d13"
mkdir -p "$d13"
reset '' "$good"
run_path=$bare
run c13 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d13/pkg.deb" --cache-dir "$cache13"
run_path=$PATH
if [[ "$rc" == 0 && -z "$rc_out" && -z "$rc_err" ]] && matches "$d13/pkg.deb" && matches "$cache13/$sha/pkg.deb" &&
	[[ "$(find "$cache13" -type f | wc -l)" == 1 && -z "$(leftovers "$cache13")" ]]; then
	ok "a cold cache is filled with no flock on PATH, and only the entry is left in it"
else
	bad "no flock: rc=$rc stderr='$rc_err' files='$(find "$cache13" -type f)'"
fi

# --- 13. a link at <cache>/<sha256> is neither written nor read through ---------
cache14="$scratch/cache14"
away="$scratch/away14"
d14="$scratch/d14"
mkdir -p "$cache14" "$away" "$d14"
ln -s "$away" "$cache14/$sha"
reset '' "$good"
run c14 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d14/pkg.deb" --cache-dir "$cache14"
if [[ "$rc" == 2 && "$rc_err" == *'symbolic link or not a directory'* && "$(calls)" == 0 && -z "$(ls -A "$away")" &&
	! -e "$d14/pkg.deb" && -z "$(leftovers "$cache14")$(leftovers "$d14")" ]]; then
	ok "a link at <cache>/<sha256>: rc 2 before the network, nothing written where it points"
else
	bad "linked hash directory: rc=$rc calls=$(calls) stderr='$rc_err' away='$(ls -A "$away")'"
fi
cp -- "$good" "$away/pkg.deb"
reset '' "$good"
run c14b "$canary" --url "$url" --size "$size" --sha256 "$sha" --out "$d14/pkg.deb" --cache-dir "$cache14"
if [[ "$rc" == 2 && "$rc_err" == *'symbolic link or not a directory'* && ! -s "$scratch/canary.argv" && ! -e "$d14/pkg.deb" ]]; then
	ok "a link at <cache>/<sha256> to a valid entry is not read through either"
else
	bad "linked hash directory read: rc=$rc stderr='$rc_err'"
fi
# The same link put there during the download: the rename does not follow it.
rm -f -- "$cache14/$sha" "$away/pkg.deb"
printf 'mv -- "%s" "%s" && ln -s "%s" "%s"\n' "$cache14/$sha" "$scratch/aside14" "$away" "$cache14/$sha" >"$scratch/hook.next"
reset '' "$good"
mv -- "$scratch/hook.next" "$scratch/hook"
run c14c "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d14/pkg.deb" --cache-dir "$cache14"
if [[ "$rc" == 2 && "$rc_err" == *'symbolic link or not a directory'* && "$(calls)" == 1 && -z "$(ls -A "$away")" &&
	! -e "$d14/pkg.deb" && -z "$(leftovers "$cache14")$(leftovers "$d14")" ]]; then
	ok "a link put at <cache>/<sha256> during the download: rc 2, nothing written where it points"
else
	bad "hash directory linked during the download: rc=$rc calls=$(calls) stderr='$rc_err' away='$(ls -A "$away")'"
fi

# --- 14. an entry that is not a regular file is not opened, and is replaced ------
# A FIFO would block the copy, a link to /dev/zero would fill the disk (run under a 2 MiB file size limit here), a
# link to a valid file elsewhere would be read through, and a directory could not be renamed over: each is named in
# one stderr line, a verified download takes its place, and the staging directory it was moved into is gone.
outside15="$scratch/outside15.deb"
cp -- "$good" "$outside15"
for kind in fifo devzero link dir; do
	cache15="$scratch/cache15-$kind"
	entry15="$cache15/$sha/pkg.deb"
	d15="$scratch/d15-$kind"
	mkdir -p "$cache15/$sha" "$d15"
	case "$kind" in
	fifo) mkfifo "$entry15" ;;
	devzero) ln -s /dev/zero "$entry15" ;;
	link) ln -s "$outside15" "$entry15" ;;
	dir) mkdir -p "$entry15/sub" && printf 'x' >"$entry15/sub/file" ;;
	esac
	reset '' "$good"
	[[ "$kind" != devzero ]] || run_fsize=2048
	run "c15-$kind" "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d15/pkg.deb" --cache-dir "$cache15"
	run_fsize=
	if [[ "$rc" == 0 && -z "$rc_out" && "$(lines "$rc_err")" == 1 && "$rc_err" == *'(not a regular file)'* &&
		"$(calls)" == 1 && -f "$entry15" && ! -L "$entry15" && -z "$(leftovers "$cache15")$(leftovers "$d15")" ]] &&
		matches "$entry15" && matches "$d15/pkg.deb" && matches "$outside15"; then
		ok "a $kind entry is named without being opened, and a verified download replaces it"
	else
		bad "$kind entry: rc=$rc calls=$(calls) stderr='$rc_err' leftovers='$(leftovers "$cache15")'"
	fi
done

# --- 15. a staging directory left by a killed run is swept after an hour ----------
# Only directories named .staging.* at the top of the cache and untouched for an hour go: a fresh one (a live run's),
# a link of that name and what it points to, and another old directory stay.
cache16="$scratch/cache16"
target16="$scratch/target16"
d16="$scratch/d16"
mkdir -p "$cache16/.staging.old/inner" "$cache16/.staging.fresh" "$cache16/keep.old" "$target16" "$d16"
printf 'x' >"$cache16/.staging.old/inner/part"
printf 'y' >"$target16/file"
ln -s "$target16" "$cache16/.staging.link"
touch -d '2 hours ago' "$cache16/.staging.old/inner/part" "$cache16/.staging.old/inner" "$cache16/.staging.old" \
	"$cache16/keep.old" "$target16"
touch -h -d '2 hours ago' "$cache16/.staging.link"
reset '' "$good"
run c16 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d16/pkg.deb" --cache-dir "$cache16"
if [[ "$rc" == 0 && -z "$rc_err" && ! -e "$cache16/.staging.old" && -d "$cache16/.staging.fresh" &&
	-L "$cache16/.staging.link" && -f "$target16/file" && -d "$cache16/keep.old" ]] && matches "$cache16/$sha/pkg.deb"; then
	ok "a cold fetch sweeps an hour-old .staging.* directory and keeps a fresh one, a link and other names"
else
	bad "staging sweep: rc=$rc stderr='$rc_err' cache='$(ls -A "$cache16")'"
fi

# --- 16. --out that became a directory during the download -----------------------
# The verified file is never moved into it: rc 2, and the refusal says why.
for mode in plain cached; do
	d17="$scratch/d17-$mode"
	cache_args=()
	[[ "$mode" == plain ]] || cache_args=(--cache-dir "$scratch/cache17")
	mkdir -p "$d17"
	printf 'mkdir -p -- "%s"\n' "$d17/pkg.deb" >"$scratch/hook.next"
	reset '' "$good"
	mv -- "$scratch/hook.next" "$scratch/hook"
	run "c17-$mode" "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d17/pkg.deb" "${cache_args[@]}"
	if [[ "$rc" == 2 && "$rc_err" == *"could not give $d17/pkg.deb "*': mv: '?* && -d "$d17/pkg.deb" &&
		-z "$(ls -A "$d17/pkg.deb")" && -z "$(leftovers "$d17")" ]]; then
		ok "$mode: --out turned into a directory is refused with mv's reason, and nothing is moved into it"
	else
		bad "$mode --out turned directory: rc=$rc stderr='$rc_err' inside='$(ls -A "$d17/pkg.deb")'"
	fi
done
# ...and during the copy of a cached entry: refused at once with mv's reason, with no download and no line that blames
# the entry.
cache18="$scratch/cache18"
d18="$scratch/d18"
mkdir -p "$cache18/$sha" "$d18"
cp -- "$good" "$cache18/$sha/pkg.deb"
printf 'mkdir -p -- "%s"\n' "$d18/pkg.deb" >"$scratch/cphook.next"
reset '' "$good"
mv -- "$scratch/cphook.next" "$scratch/cphook"
run c18 "$canary:$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d18/pkg.deb" --cache-dir "$cache18"
if [[ "$rc" == 2 && "$(lines "$rc_err")" == 1 && "$rc_err" == *"could not give $d18/pkg.deb "*': mv: '?* &&
	! -s "$scratch/canary.argv" && -d "$d18/pkg.deb" && -z "$(ls -A "$d18/pkg.deb")" && -z "$(leftovers "$d18")" ]] &&
	matches "$cache18/$sha/pkg.deb"; then
	ok "cache hit: --out turned into a directory is refused with mv's reason, before any download"
else
	bad "cache hit --out turned directory: rc=$rc stderr='$rc_err' canary='$(cat "$scratch/canary.argv")'"
fi

# --- 17. races with a concurrent job --------------------------------------------
# Two jobs see the same non-file entry and both move it aside: the one that loses that race publishes and delivers all
# the same. The mv port plays the winner, just before this job's own move-aside.
for kind in fifo link dir; do
	cache19="$scratch/cache19-$kind"
	entry19="$cache19/$sha/pkg.deb"
	d19="$scratch/d19-$kind"
	mkdir -p "$cache19/$sha" "$d19"
	case "$kind" in
	fifo) mkfifo "$entry19" ;;
	link) ln -s "$outside15" "$entry19" ;;
	dir) mkdir -p "$entry19/sub" ;;
	esac
	reset '' "$good"
	printf 'aside-taken' >"$scratch/mvrace"
	run "c19-$kind" "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d19/pkg.deb" --cache-dir "$cache19"
	if [[ "$rc" == 0 && "$(lines "$rc_err")" == 1 && "$rc_err" == *'(not a regular file)'* &&
		(-e "$scratch/race-taken" || -L "$scratch/race-taken") && -f "$entry19" && ! -L "$entry19" &&
		-z "$(leftovers "$cache19")$(leftovers "$d19")" ]] && matches "$entry19" && matches "$d19/pkg.deb"; then
		ok "a $kind entry another job moved aside first: this job still publishes and delivers, rc 0"
	else
		bad "lost move-aside race ($kind): rc=$rc stderr='$rc_err'"
	fi
done
# A job that saw a non-file entry before this job's rename moves this job's fresh entry aside right after it: --out
# comes from this job's own checked download, never from the entry.
cache20="$scratch/cache20"
d20="$scratch/d20"
mkdir -p "$d20"
reset '' "$good"
printf 'entry-taken' >"$scratch/mvrace"
run c20 "$net" --url "$url" --size "$size" --sha256 "$sha" --out "$d20/pkg.deb" --cache-dir "$cache20"
if [[ "$rc" == 0 && -z "$rc_err" && ! -e "$cache20/$sha/pkg.deb" && -z "$(leftovers "$cache20")$(leftovers "$d20")" ]] &&
	matches "$d20/pkg.deb" && matches "$scratch/race-taken"; then
	ok "an entry taken away right after its publication: --out still holds this job's verified download, rc 0"
else
	bad "entry taken after publication: rc=$rc stderr='$rc_err'"
fi

printf '\n%s: %d ok, %d not ok\n' "$me" "$pass" "$fail"
[[ "$fail" == 0 ]] || exit 1
