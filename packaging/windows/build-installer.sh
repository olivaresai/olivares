#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Builds the Olivares AI setup for Windows (OlivaresAI-Setup-<version>-x64.exe) from the
# release's own Debian package, on Linux, with Docker: the Linux environment in a clean Debian
# container (make-rootfs.sh), the wizard with NSIS and, when --pfx / --pass-file are supplied,
# the Authenticode signature with osslsigncode in another. Without --pfx / --pass-file, the setup
# is emitted cleanly unsigned (verified via SHA-256 / cosign), and never minted with a TEST cert.
#
# release
#   packaging/windows/build-installer.sh --deb dist/olivares_1.0.1_linux_amd64.deb --out dist/windows
# /release
#
# Signing: --pfx <file.p12> --pass-file <file> signs with that commercial certificate (the
# password is read from the file, never from the command line) and timestamps with
# OLIVARES_SIGN_TIMESTAMP_URL when set. --require-production-cert refuses to build unless both
# --pfx and --pass-file are given. Optional --cafile <pem> verifies against an explicit root CA.
# Outputs in --out: OlivaresAI-Setup-<version>-x64.exe, its .sha256, and olivares-wsl.packages.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
# The same pinned Debian as the installer matrix (.github/workflows/installer-matrix.yml).
DEBIAN_IMAGE="${OLIVARES_WINDOWS_DEBIAN_IMAGE:-debian:stable-slim@sha256:fbfb4059d2127120aa05b6e6064523d2102552f0cf0026ddf0701c12f1f8f3e0}"

err() { printf 'build-installer: error: %s\n' "$*" >&2; exit 1; }
deb="" out="" pfx="" pass_file="" cafile="" require_prod_cert=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --deb) deb="${2:?}"; shift 2 ;;
    --out) out="${2:?}"; shift 2 ;;
    --pfx) pfx="${2:?}"; shift 2 ;;
    --pass-file) pass_file="${2:?}"; shift 2 ;;
    --cafile) cafile="${2:?}"; shift 2 ;;
    --require-production-cert) require_prod_cert=1; shift ;;
    *) err "unknown argument: $1" ;;
  esac
done
[ -f "$deb" ] || err "--deb <the release's olivares_<version>_linux_amd64.deb> is required"
[ -n "$out" ] || err "--out <folder> is required"
if [ -n "$pfx" ] || [ -n "$pass_file" ]; then
  [ -f "$pfx" ] && [ -f "$pass_file" ] || err "--pfx and --pass-file go together and must both exist"
elif [ "$require_prod_cert" -eq 1 ]; then
  err "--require-production-cert set, but --pfx and --pass-file were not supplied"
fi
if [ -n "$cafile" ]; then
  [ -f "$cafile" ] || err "--cafile must exist: $cafile"
fi
command -v docker >/dev/null || err "docker is required"
for icon in icon-16.png icon-24.png icon-32.png icon-48.png icon-128.png icon-256.png; do
  [ -f "$here/icons/$icon" ] || err "product icon is missing: $here/icons/$icon"
done
mkdir -p "$out"
out="$(cd "$out" && pwd)"
deb_abs="$(cd "$(dirname "$deb")" && pwd)/$(basename "$deb")"
# Refuse early if the input .deb omits the release disclaimer or dependency NOTICE.
if ! docker run --rm -v "$deb_abs:/w/olivares.deb:ro" "$DEBIAN_IMAGE" sh -ec '
  for name in DISCLAIMER.md NOTICE; do
    if (dpkg-deb --fsys-tarfile /w/olivares.deb | tar -xOf - "./usr/share/doc/olivares/$name" 2>/dev/null | grep -q .) \
       || (dpkg-deb --fsys-tarfile /w/olivares.deb | tar -xOf - "usr/share/doc/olivares/$name" 2>/dev/null | grep -q .); then
      continue
    fi
    printf "build-installer: error: /usr/share/doc/olivares/%s is missing or empty in %s\n" "$name" "/w/olivares.deb" >&2
    exit 1
  done
'; then
  err "input .deb must carry non-empty /usr/share/doc/olivares/DISCLAIMER.md and /usr/share/doc/olivares/NOTICE: $deb"
fi
epoch="${SOURCE_DATE_EPOCH:-$(git -C "$repo" log -1 --format=%ct 2>/dev/null || date +%s)}"

work="$(mktemp -d "${TMPDIR:-/tmp}/olivares-windows.XXXXXX")"
cleanup() {
  # The containers ran as root: give the files back before removing them.
  docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" chown -R "$(id -u):$(id -g)" /w >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
mkdir -p "$work/rootfs" "$work/sign"
cp "$deb" "$work/rootfs/olivares.deb"
cp "$here/wsl.conf" "$here/make-rootfs.sh" "$here/olivares-package-repository.asc" "$work/rootfs/"
if [ -n "$pfx" ]; then
  cp "$pfx" "$work/sign/signing.p12"
  cp "$pass_file" "$work/sign/signing.pass"
  [ -z "$cafile" ] || cp "$cafile" "$work/sign/ca.crt"
  chmod 0600 "$work/sign/"*
fi

echo "build-installer: the Linux environment (Debian $DEBIAN_IMAGE + $(basename "$deb"))"
docker run --rm --network bridge -e SOURCE_DATE_EPOCH="$epoch" -v "$work/rootfs:/w" "$DEBIAN_IMAGE" sh /w/make-rootfs.sh

echo "build-installer: the wizard (NSIS)$( [ -n "$pfx" ] && printf ' and its signature (osslsigncode)' || printf ' (unsigned)' )"
ts_url=""
if [ -n "$pfx" ]; then
  ts_url="${OLIVARES_SIGN_TIMESTAMP_URL-http://timestamp.digicert.com}"
fi
docker run --rm -e SOURCE_DATE_EPOCH="$epoch" -e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
  -e OLIVARES_SIGN_TIMESTAMP_URL="$ts_url" \
  -v "$work:/w" -v "$here:/src:ro" \
  -v "$repo/LICENSE:/src-license/LICENSE:ro" \
  -v "$here/icons:/src-icons:ro" -v "$out:/out" \
  "$DEBIAN_IMAGE" bash /src/compile.sh
echo "build-installer: done:"
ls -l "$out"
