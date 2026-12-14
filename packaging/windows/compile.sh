#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The second half of build-installer.sh, inside a clean Debian container: compiles the Start-menu
# launcher and the setup with NSIS, signs both (and the uninstaller the setup writes) with
# osslsigncode, and checks the signatures. Mounts: /w work (rootfs/ made by make-rootfs.sh, sign/),
# /src this folder, /src-license/LICENSE, /src-icons the product icons, /out the result.
set -euo pipefail
err() { printf 'compile: error: %s\n' "$*" >&2; exit 1; }

export DEBIAN_FRONTEND=noninteractive
apt-get update -q >/dev/null
apt-get install -y -q --no-install-recommends nsis osslsigncode icoutils imagemagick openssl dpkg-dev ca-certificates >/dev/null
makensis -VERSION

deb=/w/rootfs/olivares.deb
version="$(dpkg-deb -f "$deb" Version)"
arch="$(dpkg-deb -f "$deb" Architecture)"
[ "$arch" = amd64 ] || err "the package is $arch; this setup is x64 (amd64)"
# The release's name for the version (Debian writes a candidate MAJOR.MINOR.PATCH~rc.N so it sorts
# before MAJOR.MINOR.PATCH) and four 16-bit numbers for Windows PE FILEVERSION:
# MAJOR.MINOR.PATCH.65535 for a final release and MAJOR.MINOR.PATCH.N (1 <= N < 65535) for rc.N
# (or .0 for a local SNAPSHOT), so Windows and winget order every candidate strictly below its final release.
if [[ $version =~ ^([0-9]+)\.([0-9]+)(\.([0-9]+))?([~-]rc\.([1-9][0-9]*)|[~-]SNAPSHOT[.~-]?[A-Za-z0-9._-]*)?$ ]]; then
  major=$((10#${BASH_REMATCH[1]}))
  minor=$((10#${BASH_REMATCH[2]}))
  patch=$((10#${BASH_REMATCH[4]:-0}))
  if [[ -n "${BASH_REMATCH[6]:-}" ]]; then
    rc_num=$((10#${BASH_REMATCH[6]}))
    if (( rc_num < 1 || rc_num >= 65535 )); then
      err "candidate number out of PE FILEVERSION range: $version"
    fi
  elif [[ -n "${BASH_REMATCH[5]:-}" ]]; then
    rc_num=0
  else
    rc_num=65535
  fi
  if (( major > 65535 || minor > 65535 || patch > 65535 )); then
    err "version components exceed Windows 16-bit FILEVERSION limit (65535): $version"
  fi
  fileversion="${major}.${minor}.${patch}.${rc_num}"
  display="${version/\~/-}"
else
  err "unexpected package version: $version"
fi

payload=/w/payload
mkdir -p "$payload"
mv /w/rootfs/olivares-wsl.tar "$payload/"
cp "$deb" "$payload/olivares.deb"
printf '%s\n' "$version" >"$payload/olivares.version"
cp /src/setup.ps1 /src/wsl.conf "$payload/"
# The license page shows the text as it is; Windows wants CRLF. DISCLAIMER.md and NOTICE
# must come from /usr/share/doc/olivares/ inside the release .deb (carrying full dependency
# attributions); refuse instead of falling back silently to the repository root.
to_crlf() { sed 's/\r$//; s/$/\r/' "$1" >"$2"; }
deb_doc() {
  local name="$1" out="$2"
  if dpkg-deb --fsys-tarfile "$deb" | tar -xOf - "./usr/share/doc/olivares/$name" >"$payload/.doc.tmp" 2>/dev/null && [ -s "$payload/.doc.tmp" ]; then
    to_crlf "$payload/.doc.tmp" "$out"
  elif dpkg-deb --fsys-tarfile "$deb" | tar -xOf - "usr/share/doc/olivares/$name" >"$payload/.doc.tmp" 2>/dev/null && [ -s "$payload/.doc.tmp" ]; then
    to_crlf "$payload/.doc.tmp" "$out"
  else
    rm -f "$payload/.doc.tmp"
    err "/usr/share/doc/olivares/$name is missing or empty in $deb"
  fi
  rm -f "$payload/.doc.tmp"
}
to_crlf /src-license/LICENSE "$payload/LICENSE.txt"
deb_doc DISCLAIMER.md "$payload/DISCLAIMER.txt"
deb_doc NOTICE "$payload/NOTICE.txt"
# The wizard's artwork from the product icon: the Welcome and Finish side image (164x314) and the
# page header (150x57), 24-bit BMP as NSIS requires.
convert -size 164x314 xc:white \( /src-icons/icon-128.png -resize 104x104 \) -gravity north -geometry +0+72 \
  -composite -type TrueColor BMP3:"$payload/wizard.bmp"
convert -size 150x57 xc:white \( /src-icons/icon-48.png -resize 44x44 \) -gravity east -geometry +8+0 \
  -composite -type TrueColor BMP3:"$payload/header.bmp"
icotool -c -o "$payload/olivares.ico" /src-icons/icon-16.png /src-icons/icon-24.png /src-icons/icon-32.png \
  /src-icons/icon-48.png /src-icons/icon-256.png

# Authenticode signing: use the supplied certificate only. Without --pfx / --pass-file, build cleanly
# unsigned for SHA-256 + cosign verification (never mint a self-signed TEST certificate).
signdir=/w/sign
sign_defs=()
if [ -f "$signdir/signing.p12" ]; then
  cat >"$signdir/sign.sh" <<'EOF'
#!/bin/sh
# sign.sh <file>: Authenticode SHA-256 signature in place (NSIS !finalize and !uninstfinalize).
set -eu
f="$1"
osslsigncode sign -pkcs12 /w/sign/signing.p12 -readpass /w/sign/signing.pass -h sha256 \
  -n "Olivares AI" -i "https://olivares.ai" ${OLIVARES_SIGN_TIMESTAMP_URL:+-ts "$OLIVARES_SIGN_TIMESTAMP_URL"} \
  -in "$f" -out "$f.signed" >/dev/null
mv -f "$f.signed" "$f"
EOF
  chmod 0755 "$signdir/sign.sh"
  sign_defs=(-DSIGNCMD="$signdir/sign.sh")
fi

name="OlivaresAI-Setup-${display}-x64.exe"
cd /src
makensis -V2 -INPUTCHARSET UTF8 -DVERSION="$display" -DFILEVERSION="$fileversion" -DPAYLOAD="$payload" \
  -DOUTFILE="$payload/launcher.exe" "${sign_defs[@]}" launcher.nsi
makensis -V2 -INPUTCHARSET UTF8 -DVERSION="$display" -DFILEVERSION="$fileversion" -DPAYLOAD="$payload" \
  -DOUTFILE="/out/$name" "${sign_defs[@]}" installer.nsi

if [ -f "$signdir/signing.p12" ]; then
  cafile="$signdir/ca.crt"
  [ -f "$cafile" ] || cafile=/etc/ssl/certs/ca-certificates.crt
  for f in "$payload/launcher.exe" "/out/$name"; do
    osslsigncode verify -CAfile "$cafile" -in "$f" >/w/verify.txt 2>&1 || { cat /w/verify.txt; err "the signature of $(basename "$f") does not verify"; }
    grep -q 'Signature verification: ok' /w/verify.txt || { cat /w/verify.txt; err "the signature of $(basename "$f") does not verify"; }
  done
else
  echo "compile: built unsigned setup /out/$name (no commercial signing certificate supplied; verify with checksums.txt + cosign)"
fi
cp /w/rootfs/olivares-wsl.packages /out/
(cd /out && sha256sum "$name" >"$name.sha256")
chown "${HOST_UID:-0}:${HOST_GID:-0}" /out/* 2>/dev/null || true
echo "compile: /out/$name ($(stat -c %s "/out/$name") bytes), package $version, file version $fileversion"
