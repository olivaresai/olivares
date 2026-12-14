#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# fetch-pinned.sh — provide ONE file pinned by size and SHA-256: from a verified cache when it holds the file,
# otherwise over HTTPS with bounded retries.
#
# WHY. ensure-bsdtar.sh, ensure-pitr-pg-binaries.sh and userspace/ensure-pg16-client.sh downloaded every pinned .deb
# in every CI run. On 2026-12-09 snapshot.ubuntu.com answered 500, 502 and 503 intermittently for hours, some answers
# only after 24-69 s; a fixed-delay retry ran into the step's 5-minute limit, and a probe completed 7 to 12 of the 14
# bsdtar files per round. No independent origin serves these exact bytes: Launchpad's file links redirect to a
# librarian that answered 502 as well, and the Ubuntu archive and its mirrors keep only the current builds (404 for
# the 7 superseded ones). So the bytes are kept, once verified, in the runner's persistent cache, and the network is
# reached only for a file the cache lacks, with retries that outlast such an outage.
#
# TRUST MODEL (the one of .github/actions/olivares-tool-cache/install.sh). The cache is a convenience, never a trust
# source: an entry is <cache-dir>/<pinned sha256>/<file name>, opened only if it is a regular file of the pinned size,
# and every use copies it beside --out and checks THAT copy's size and SHA-256 against the pin before it takes --out's
# name. A download is checked the same way before it is cached, and --out then gets a checked copy of the download
# itself, never of the entry another job may be replacing. Publication is a rename of verified bytes, never a delete
# first, and needs no lock: rename(2) is atomic, a reader that already opened the old entry keeps reading the old
# inode, and of two jobs that publish the same file the last rename wins with the same bytes. Nothing is executed from
# the cache, and no environment variable pins anything here. The callers still check size, digest and control fields
# of what they receive.
#
# BOUNDS, chosen from the outage above:
#   attempt  connect within 15 s; cut when it moves under 1 KiB/s for 20 s (a stalled answer: the slow 5xx answers
#            took 24-69 s); at most 30 s + size / 64 KiB/s, a floor far below a healthy link (10.9 MB: 196 s).
#   retries  only on a transient answer: HTTP 408, 429 or 5xx, a timeout, a refused, reset, truncated or empty
#            connection. curl's own --retry is not used: it does not count a reset connection as transient, and
#            --retry-all-errors would spend the whole window on a 404. The waits grow 2, 4, 8, 16, then 30 s, and no
#            attempt starts later than 180 s after the first: an answer that fails at once gets 9 attempts (at 0, 2, 6,
#            14, 30, 60, 90, 120 and 150 s), a stalled one 6 (at 0, 22, 46, 74, 110 and 160 s). At the worst measured
#            round, one attempt in two failing, six attempts leave one file in 64 without its bytes. If attempts fail
#            independently, a cold fetch of the 14 bsdtar files then fails 1 - (63/64)^14 = 19.8 % of the time (2.7 %
#            when every failure comes at once, with 9 attempts each); the files already fetched stay cached.
#   worst    one file: 180 s + its attempt bound. A caller's step budget holds the sum over its files.
#
# USAGE:  fetch-pinned.sh --url HTTPS_URL --size BYTES --sha256 HEX --out ABSOLUTE_FILE [--cache-dir ABSOLUTE_DIR]
#   exit 0  --out holds exactly the pinned bytes. Nothing is printed on stdout.
#   exit 2  could not provide them («COULD NOT LOOK», the reason on stderr): a bad argument, a missing tool, a link
#           or a non-directory at <cache-dir>/<sha256> (an entry that is not a regular file is moved aside and
#           replaced instead), an answer that is not transient, a spent retry window, bytes that do not match the pin
#           (expected and obtained are named), an entry that cannot be replaced, or an --out that cannot take them.
#           --out is not created, and only verified bytes are ever cached.
set -euo pipefail
LC_ALL=C
export LC_ALL

me=fetch-pinned
CONNECT_TIMEOUT=15
SPEED_LIMIT=1024
SPEED_TIME=20
ATTEMPT_BASE=30
FLOOR_BYTES_PER_SECOND=65536
WAIT_FIRST=2
WAIT_MAX=30
WINDOW=180

refuse() {
	printf '%s: COULD NOT LOOK — %s\n' "$me" "$*" >&2
	exit 2
}
usage() {
	printf 'usage: %s --url HTTPS_URL --size BYTES --sha256 HEX --out ABSOLUTE_FILE [--cache-dir ABSOLUTE_DIR]\n' "$me" >&2
	exit 2
}

url='' size='' sha='' out='' cache_dir=''
while (($#)); do
	(($# >= 2)) || usage
	case "$1" in
	--url) url=$2 ;;
	--size) size=$2 ;;
	--sha256) sha=$2 ;;
	--out) out=$2 ;;
	--cache-dir) cache_dir=$2 ;;
	*) usage ;;
	esac
	shift 2
done
case "$url" in
https://?*) ;;
*) refuse "--url must be an https:// URL (got '${url:-<empty>}')" ;;
esac
[[ "$size" =~ ^[1-9][0-9]*$ ]] || refuse "--size must be a positive number of bytes (got '${size:-<empty>}')"
[[ "$sha" =~ ^[0-9a-f]{64}$ ]] || refuse "--sha256 must be 64 lowercase hex characters (got '${sha:-<empty>}')"
# plain_path FLAG VALUE: absolute, no trailing slash, not a symbolic link (a link is how a shared or hostile path gets
# written through).
plain_path() {
	case "$2" in
	/*) ;;
	*) refuse "$1 must be absolute (got '${2:-<empty>}')" ;;
	esac
	case "$2" in
	*/) refuse "$1 must not end in a slash (got '$2')" ;;
	esac
	[[ ! -L "$2" ]] || refuse "$1 is a symbolic link, which is never written through: $2"
}
plain_path --out "$out"
[[ ! -d "$out" ]] || refuse "--out is a directory: $out"
out_dir=${out%/*}
out_dir=${out_dir:-/}
[[ -d "$out_dir" ]] || refuse "the directory of --out does not exist: $out_dir"
name=${out##*/}
if [[ -n "$cache_dir" ]]; then
	plain_path --cache-dir "$cache_dir"
fi
for tool in sha256sum stat cut cp mv mktemp; do
	command -v "$tool" >/dev/null 2>&1 || refuse "missing $tool"
done

# shape FILE: prints why and returns 1 unless FILE is a regular file, not a symbolic link, of the pinned size. FILE is
# not opened, so a FIFO, a link to a device or a file of another size is named here and never read.
shape() {
	local got
	if [[ ! -f "$1" || -L "$1" ]]; then
		printf 'not a regular file'
		return 1
	fi
	got="$(stat -c '%s' -- "$1")"
	if [[ "$got" != "$size" ]]; then
		printf 'size: expected %s bytes, obtained %s' "$size" "$got"
		return 1
	fi
}
# check FILE: shape, then the SHA-256. The size comes first, so a short or long file is named without hashing it.
check() {
	local got
	shape "$1" || return 1
	got="$(sha256sum -- "$1" | cut -d' ' -f1)"
	if [[ "$got" != "$sha" ]]; then
		printf 'sha256: expected %s, obtained %s' "$sha" "${got:-nothing}"
		return 1
	fi
}

tmp_out=
staging=
cleanup() {
	[[ -z "$tmp_out" ]] || rm -f -- "$tmp_out"
	[[ -z "$staging" ]] || rm -rf -- "$staging"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
tmp_out="$(mktemp "$out_dir/.$me.XXXXXX")" || refuse "could not create a temporary file in $out_dir"

# stage SRC: copies SRC beside --out and checks THAT private copy against the pin; prints why and returns 1 unless it
# matched. SRC's shape is checked before it is copied: a cache entry that is a FIFO, or a link to one or to /dev/zero,
# must neither hang nor fill the disk.
stage() {
	shape "$1" || return 1
	cp -- "$1" "$tmp_out" 2>/dev/null || {
		printf 'could not be copied'
		return 1
	}
	check "$tmp_out"
}
# give_out: the checked copy takes --out's name, and never goes inside a directory that took that name meanwhile.
give_out() {
	local err
	err="$(mv -fT -- "$tmp_out" "$out" 2>&1)" || refuse "could not give $out the verified bytes: ${err:-mv failed}"
}

# plain_dir DIR: refuses unless DIR is absent or a directory that is not a symbolic link. A link below --cache-dir would
# have the cache read from, or written to, wherever it points.
plain_dir() {
	[[ ! -e "$1" && ! -L "$1" ]] || [[ -d "$1" && ! -L "$1" ]] ||
		refuse "$1 is a symbolic link or not a directory, and the cache is never read or written through one"
}

entry=
if [[ -n "$cache_dir" ]]; then
	plain_dir "$cache_dir/$sha"
	entry="$cache_dir/$sha/$name"
	if [[ -e "$entry" || -L "$entry" ]]; then
		if why="$(stage "$entry")"; then
			give_out
			exit 0
		fi
		printf '%s: the cached %s does not match its pin (%s); it is not used, and a verified download replaces it\n' \
			"$me" "$entry" "$why" >&2
	fi
fi

command -v curl >/dev/null 2>&1 || refuse "missing curl, needed to fetch $url"
if [[ -n "$cache_dir" ]]; then
	mkdir -p -- "$cache_dir/$sha" || refuse "could not create $cache_dir/$sha"
	# A run killed outright (SIGKILL) leaves its staging directory behind. A live one is never older than the retry
	# window plus its file's attempt bound (469 s for the largest file pinned today, 16.9 MB; an hour only past 222 MB),
	# so one untouched for an hour is swept: only that name, at the top of the cache, never through a link.
	find "$cache_dir" -mindepth 1 -maxdepth 1 -type d -name '.staging.*' -mmin +60 -exec rm -rf -- {} + ||
		printf '%s: could not sweep the old staging directories of %s\n' "$me" "$cache_dir" >&2
	# Staging inside the cache directory, so publication is a rename on one filesystem.
	staging="$(mktemp -d "$cache_dir/.staging.XXXXXX")" || refuse "could not create a staging directory in $cache_dir"
	part="$staging/part"
else
	part=$tmp_out
fi

# transient CURL_EXIT HTTP_CODE: worth another attempt. 6 name resolution, 7 connection refused or unreachable,
# 18 body cut short, 28 timeout or stall, 35 TLS handshake failed, 52 empty reply, 55/56 connection reset while
# sending/receiving, 16/92 HTTP/2 framing or stream error; 22 only for HTTP 408, 429 and 5xx.
transient() {
	case "$1" in
	6 | 7 | 16 | 18 | 28 | 35 | 52 | 55 | 56 | 92) return 0 ;;
	22) [[ "$2" == 408 || "$2" == 429 || "$2" == 5[0-9][0-9] ]] ;;
	*) return 1 ;;
	esac
}

max_time=$((ATTEMPT_BASE + (size + FLOOR_BYTES_PER_SECOND - 1) / FLOOR_BYTES_PER_SECOND))
start="$(date +%s)"
wait_s=$WAIT_FIRST
attempt=0
while :; do
	attempt=$((attempt + 1))
	code="$(curl --fail --silent --show-error --proto '=https' --proto-redir '=https' --tlsv1.2 \
		--location --max-redirs 3 --connect-timeout "$CONNECT_TIMEOUT" \
		--speed-limit "$SPEED_LIMIT" --speed-time "$SPEED_TIME" --max-time "$max_time" \
		--max-filesize "$size" --write-out '%{http_code}' -o "$part" "$url")" && rc=0 || rc=$?
	((rc != 0)) || break
	transient "$rc" "$code" ||
		refuse "$url failed with an answer that is not transient (curl exit $rc, HTTP ${code:-none})"
	now="$(date +%s)"
	((now + wait_s < start + WINDOW)) ||
		refuse "$url failed $attempt times in $((now - start)) s (last: curl exit $rc, HTTP ${code:-none}); the $WINDOW s retry window is spent"
	printf '%s: attempt %d for %s failed (curl exit %d, HTTP %s); retrying in %d s\n' \
		"$me" "$attempt" "$url" "$rc" "${code:-none}" "$wait_s" >&2
	sleep "$wait_s"
	wait_s=$((wait_s * 2 > WAIT_MAX ? WAIT_MAX : wait_s * 2))
done

why="$(check "$part")" || refuse "$url does not match its pin ($why); nothing was kept"

if [[ -n "$cache_dir" ]]; then
	# --out gets a checked copy of this job's own download, made before publication: never the entry, which a
	# concurrent job may be moving aside or replacing.
	why="$(stage "$part")" || refuse "could not copy the verified download beside $out ($why)"
	# Rename-only publication: a regular file at the entry (a corrupt one, or another job's) is replaced at once, and a
	# reader that already opened it keeps reading the old inode. Anything else there (a directory, a FIFO, a link) is
	# first moved aside into the staging directory, which goes at exit, so it cannot wedge every later run. That move is
	# best effort: a concurrent job may have moved the same thing aside already, and a directory still standing there
	# makes the rename refuse. The entry's directory is checked again here, at the last moment before the rename: a link
	# put there during the download is not written through.
	plain_dir "$cache_dir/$sha"
	if [[ -L "$entry" || (-e "$entry" && ! -f "$entry") ]]; then
		mv -fT -- "$entry" "$staging/aside" 2>/dev/null || true
	fi
	mv -fT -- "$part" "$entry" || refuse "could not publish $entry"
fi
give_out
