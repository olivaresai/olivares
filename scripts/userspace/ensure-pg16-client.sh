#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# ensure-pg16-client.sh — provide the PostgreSQL 16 client binaries (pg_dump, pg_restore,
# psql) that scripts/userspace/compat.sh needs, from packages PINNED BY DIGEST, into a
# scratch root.
#
# WHY. The userspace compatibility leg backs up and restores against a PostgreSQL 16 service
# container, so its client binaries must be major 16. Staging the full PostgreSQL 15-18 server
# set (ensure-pitr-pg-binaries.sh) pulls server binaries linked against Ubuntu 24.04 libxml2.so.2
# and libicu74, which are absent on Ubuntu 26.04 runners. The PostgreSQL 16 client binaries need
# neither libxml2 nor libicu: only libpq5, postgresql-client-16, and libreadline8t64.
#
# PROVENANCE.
#   - libpq5 and postgresql-client-16: read from the single PGDG pin table in
#     scripts/ensure-pitr-pg-binaries.sh (apt-archive.postgresql.org, InRelease verified with
#     gpgv against key B97B0AFCAA1A47F044F244A07FCC7D46ACCC4CF8).
#   - libreadline8t64: read on 2026-12-08 from the signed Ubuntu snapshot
#     https://snapshot.ubuntu.com/ubuntu/20260901T000000Z/dists/noble/main/binary-amd64/Packages.xz
#     (matching SHA-256 2a6a199e1031a5c279cb346646d594993f35b1c03dd4a82aaa0323980dd92451 in
#     dists/noble/InRelease, signed by the Ubuntu Archive Automatic Signing Key (2018),
#     F6ECB3762474EDA9D21B7022871920D1991BC93C).
#
# ABI. The pinned packages require Linux x86_64 and glibc >= 2.38. Thin wrappers in
# <dest>/root/bin/{pg_dump,pg_restore,psql} scope LD_LIBRARY_PATH strictly to the staged client
# binaries so no other process inherits Ubuntu 24.04 shared libraries.
#
# USAGE:  ensure-pg16-client.sh --dest ABSOLUTE_DIR [--artifact-dir ABSOLUTE_DIR | --cache-dir ABSOLUTE_DIR]
#   On success prints one line on stdout: the absolute bin directory containing executable
#   pg_dump, pg_restore and psql wrappers.
#   exit 0  the root satisfies the manifest and every client binary runs and reports major 16
#   exit 2  could not provide one: bad argument, unsupported OS/architecture, missing tool,
#           absent or wrong artifact, network/HTTP error, unexpected control field, unresolved
#           shared library, or a binary that does not run and report major 16.
#   --artifact-dir reads the SAME pinned debs by file name, offline. It substitutes no digest.
#   --cache-dir keeps each downloaded deb, once verified, for the next run (scripts/fetch-pinned.sh): a file it
#           holds is not downloaded again. Every check below still runs on what it gives.
set -euo pipefail
LC_ALL=C
export LC_ALL

me=ensure-pg16-client
refuse() {
	printf '%s: %s\n' "$me" "$*" >&2
	exit 2
}

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# >>> PINS
# One sentinel-delimited block so offline tests can substitute fixtures in a private copy.
OS_SUPPORTED=Linux
ARCH_SUPPORTED=x86_64
DEB_ARCH=amd64
PG_MAJOR=16
LIBDIR=usr/lib/x86_64-linux-gnu
TOOLS=(pg_dump pg_restore psql)
# libpq5 and postgresql-client-16 live in the single PGDG pin table of ensure-pitr-pg-binaries.sh.
PG_PINS_FILE="$(cd "$SCRIPT_DIR/.." && pwd)/ensure-pitr-pg-binaries.sh"
PG_PINS_PACKAGES=(libpq5 "postgresql-client-${PG_MAJOR}")
# Additional client-only library rows not present in ensure-pitr-pg-binaries.sh:
# name|version|URL|bytes|sha256
EXTRA_ROWS='
libreadline8t64|8.2-4build1|https://snapshot.ubuntu.com/ubuntu/20260901T000000Z/pool/main/r/readline/libreadline8t64_8.2-4build1_amd64.deb|152856|563977a16df03b611f5239cc1e9a0426e86479fcc616b5c9e200ea32063119e5
'
# <<< PINS

dest=
artifact_dir=
cache_dir=
while (($#)); do
	case "$1" in
	--dest)
		(($# >= 2)) || refuse "--dest requires a value"
		dest=$2
		shift 2
		;;
	--dest=*)
		dest=${1#--dest=}
		shift
		;;
	--artifact-dir)
		(($# >= 2)) || refuse "--artifact-dir requires a value"
		artifact_dir=$2
		shift 2
		;;
	--artifact-dir=*)
		artifact_dir=${1#--artifact-dir=}
		shift
		;;
	--cache-dir)
		(($# >= 2)) || refuse "--cache-dir requires a value"
		cache_dir=$2
		shift 2
		;;
	--cache-dir=*)
		cache_dir=${1#--cache-dir=}
		shift
		;;
	*) refuse "unknown argument: $1" ;;
	esac
done
case "$dest" in
/*) ;;
*) refuse "--dest must be an absolute directory" ;;
esac
case "$dest" in
*/) refuse "--dest must not end in a slash" ;;
esac
if [[ -L "$dest" || -L "$dest/root" ]]; then
	refuse "--dest must not be a symbolic link"
fi
if [[ -n "$artifact_dir" ]]; then
	case "$artifact_dir" in
	/*) ;;
	*) refuse "--artifact-dir must be an absolute directory" ;;
	esac
	[[ -d "$artifact_dir" ]] || refuse "--artifact-dir is not a directory: $artifact_dir"
fi
if [[ -n "$cache_dir" ]]; then
	[[ -z "$artifact_dir" ]] ||
		refuse "--cache-dir and --artifact-dir exclude each other: the offline mode reaches no network to cache"
	case "$cache_dir" in
	/*) ;;
	*) refuse "--cache-dir must be an absolute directory" ;;
	esac
	case "$cache_dir" in
	*/) refuse "--cache-dir must not end in a slash" ;;
	esac
	[[ ! -L "$cache_dir" ]] || refuse "--cache-dir must not be a symbolic link"
fi
FETCH_PINNED="$(cd "$SCRIPT_DIR/.." && pwd)/fetch-pinned.sh"
cache_args=()
[[ -z "$cache_dir" ]] || cache_args=(--cache-dir "$cache_dir")

got_os="$(uname -s 2>/dev/null || printf 'unknown')"
got_arch="$(uname -m 2>/dev/null || printf 'unknown')"
[[ "$got_os" == "$OS_SUPPORTED" && "$got_arch" == "$ARCH_SUPPORTED" ]] ||
	refuse "unsupported platform ${got_os}/${got_arch} (pinned manifest requires ${OS_SUPPORTED}/${ARCH_SUPPORTED}; on other platforms put PostgreSQL ${PG_MAJOR} pg_dump, pg_restore and psql on PATH)"

for tool in sha256sum stat mktemp mkdir mv cp cut ldd chmod; do
	command -v "$tool" >/dev/null 2>&1 || refuse "missing $tool"
done
command -v dpkg-deb >/dev/null 2>&1 ||
	refuse "missing dpkg-deb: the pinned packages are Ubuntu 24.04 builds, unpacked on Ubuntu or Debian runners only"
if [[ -z "$artifact_dir" ]]; then
	command -v curl >/dev/null 2>&1 || refuse "missing curl, needed to fetch the pinned packages"
	[[ -f "$FETCH_PINNED" ]] || refuse "missing $FETCH_PINNED, needed to fetch the pinned packages"
fi

# load_rows: resolve PG_PINS_PACKAGES from the sentinel-delimited PINS block of PG_PINS_FILE
# (single source of truth for PGDG pins) and append EXTRA_ROWS.
load_rows() {
	local out="" pkg line matched count in_pins=0
	local -a pin_lines=()
	if ((${#PG_PINS_PACKAGES[@]} > 0)); then
		[[ -r "$PG_PINS_FILE" ]] || refuse "cannot read shared PGDG pin file: $PG_PINS_FILE"
		while IFS= read -r line; do
			if [[ "$line" == '# >>> PINS' ]]; then
				in_pins=1
				continue
			fi
			if [[ "$line" == '# <<< PINS' ]]; then
				in_pins=0
				break
			fi
			if ((in_pins)) && [[ "$line" == *'|'*'|'*'|'*'|'* ]]; then
				pin_lines+=("$line")
			fi
		done <"$PG_PINS_FILE"
		for pkg in "${PG_PINS_PACKAGES[@]}"; do
			count=0
			matched=
			for line in "${pin_lines[@]}"; do
				if [[ "${line%%|*}" == "$pkg" ]]; then
					matched=$line
					count=$((count + 1))
				fi
			done
			((count == 1)) || refuse "expected exactly 1 pin for $pkg in $PG_PINS_FILE (found $count)"
			out+="${matched}"$'\n'
		done
	fi
	out+="${EXTRA_ROWS}"
	printf '%s' "$out"
}

sh_quote() {
	printf "'%s'" "${1//\'/\'\\\'\'}"
}

# verify_binaries ROOT: every client binary exists in usr/lib/postgresql/<major>/bin,
# resolves all shared libraries under ROOT/$LIBDIR, and reports major $PG_MAJOR.
verify_binaries() {
	local root=$1
	local bindir="$root/usr/lib/postgresql/$PG_MAJOR/bin"
	local libpath="$root/$LIBDIR"
	local b out missing
	for b in "${TOOLS[@]}"; do
		[[ -x "$bindir/$b" ]] || { printf 'missing %s/%s' "$bindir" "$b"; return 1; }
		missing="$(env LD_LIBRARY_PATH="$libpath" ldd "$bindir/$b" 2>/dev/null | grep 'not found' || true)"
		[[ -z "$missing" ]] || { printf '%s of %s: %s' "$b" "$PG_MAJOR" "$missing"; return 1; }
		out="$(env LD_LIBRARY_PATH="$libpath" "$bindir/$b" --version 2>/dev/null || true)"
		[[ "$out" =~ ^${b}\ \(PostgreSQL\)\ ${PG_MAJOR}\. ]] || {
			printf '%s of %s reported "%s"' "$b" "$PG_MAJOR" "${out:-nothing}"
			return 1
		}
	done
	return 0
}

# verify_wrappers ROOT: every published wrapper exists, is executable, and reports major $PG_MAJOR.
verify_wrappers() {
	local root=$1 b out
	for b in "${TOOLS[@]}"; do
		[[ -x "$root/bin/$b" ]] || { printf 'missing wrapper %s/bin/%s' "$root" "$b"; return 1; }
		out="$("$root/bin/$b" --version 2>/dev/null || true)"
		[[ "$out" =~ ^${b}\ \(PostgreSQL\)\ ${PG_MAJOR}\. ]] || {
			printf 'wrapper %s of %s reported "%s"' "$b" "$PG_MAJOR" "${out:-nothing}"
			return 1
		}
	done
	return 0
}

write_wrappers() {
	local stage_root=$1 published_root=$2 b q_lib q_bin
	command mkdir -p -- "$stage_root/bin"
	q_lib="$(sh_quote "$published_root/$LIBDIR")"
	for b in "${TOOLS[@]}"; do
		q_bin="$(sh_quote "$published_root/usr/lib/postgresql/$PG_MAJOR/bin/$b")"
		cat >"$stage_root/bin/$b" <<EOF
#!/bin/sh
# Generated by ensure-pg16-client.sh: scope staged libraries to this client binary only.
exec env LD_LIBRARY_PATH=$q_lib"\${LD_LIBRARY_PATH:+:\$LD_LIBRARY_PATH}" $q_bin "\$@"
EOF
		command chmod 0755 "$stage_root/bin/$b"
	done
}

if [[ -e "$dest/root" ]]; then
	if why="$(verify_binaries "$dest/root")" && why="$(verify_wrappers "$dest/root")"; then
		printf '%s\n' "$dest/root/bin"
		exit 0
	fi
	refuse "the existing root $dest/root does not satisfy the pinned manifest ($why); it is left untouched: give a new, empty --dest"
fi

ROWS="$(load_rows)"

command mkdir -p -- "$dest"
stage="$(command mktemp -d "$dest/.ensure-pg16-client.XXXXXX")" ||
	refuse "could not create a staging directory under $dest"
trap 'rm -rf -- "$stage"' EXIT
command mkdir -p -- "$stage/debs" "$stage/root"

while IFS='|' read -r p_pkg p_ver p_url p_size p_sha; do
	[[ -n "$p_pkg" ]] || continue
	base="${p_url##*/}"
	deb="$stage/debs/$base"
	if [[ -n "$artifact_dir" ]]; then
		src="$artifact_dir/$base"
		[[ -f "$src" ]] || refuse "$base is absent from --artifact-dir $artifact_dir"
		command cp -- "$src" "$deb" || refuse "could not read $src"
	else
		bash "$FETCH_PINNED" --url "$p_url" --size "$p_size" --sha256 "$p_sha" --out "$deb" "${cache_args[@]}" ||
			refuse "could not download $p_url (HTTP or network error): the pinned build may be gone; re-pin from its archive with its size and sha256"
	fi
	got_size="$(command stat -c '%s' -- "$deb" 2>/dev/null || printf 'unknown')"
	[[ "$got_size" == "$p_size" ]] || refuse "$base is $got_size bytes, pinned $p_size"
	got_sha="$(command sha256sum -- "$deb" | command cut -d' ' -f1)"
	[[ "$got_sha" == "$p_sha" ]] || refuse "$base does not match its pinned sha256 (obtained $got_sha)"
	# Only AFTER size and digest match is dpkg-deb allowed to read the file.
	# dpkg is never run and no maintainer script is executed.
	f_pkg="$(command dpkg-deb --field "$deb" Package 2>/dev/null || true)"
	f_ver="$(command dpkg-deb --field "$deb" Version 2>/dev/null || true)"
	f_arch="$(command dpkg-deb --field "$deb" Architecture 2>/dev/null || true)"
	[[ "$f_pkg" == "$p_pkg" && "$f_ver" == "$p_ver" && "$f_arch" == "$DEB_ARCH" ]] ||
		refuse "$base declares ${f_pkg:-?}/${f_ver:-?}/${f_arch:-?}, pinned $p_pkg/$p_ver/$DEB_ARCH"
	command dpkg-deb -x "$deb" "$stage/root" || refuse "could not extract $base"
done <<<"$ROWS"

if ! why="$(verify_binaries "$stage/root")"; then
	refuse "the staged root does not satisfy the pinned manifest ($why)"
fi

write_wrappers "$stage/root" "$dest/root"

# Published only now, by rename inside $dest, so no consumer can observe a partial root.
command mv -- "$stage/root" "$dest/root" || refuse "could not publish the verified root at $dest/root"
if ! why="$(verify_wrappers "$dest/root")"; then
	refuse "the published wrappers do not satisfy the pinned manifest ($why)"
fi
printf '%s\n' "$dest/root/bin"
