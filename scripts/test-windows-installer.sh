#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The Windows setup, built on Linux (packaging/windows/build-installer.sh) from a small stand-in
# Debian package, and checked from outside: it is one signed .exe whose signature verifies, it
# carries the engine, the Linux environment, the package and the license, the Linux environment is
# a WSL 2 root with systemd on and nothing of one machine in it, every language carries every
# string, the command-line options the setup reads are the ones the guide documents, and the
# engine's pure parts pass scripts/test-windows-installer.ps1 in PowerShell. Needs Docker.
set -euo pipefail
repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
win="$repo/packaging/windows"
guide="$repo/docs-site/src/content/docs/how-to/install-on-windows.md"
DEBIAN_IMAGE="debian:stable-slim@sha256:fbfb4059d2127120aa05b6e6064523d2102552f0cf0026ddf0701c12f1f8f3e0"
PWSH_IMAGE="mcr.microsoft.com/powershell:7.4-debian-12@sha256:206a748b34deec1b64553fcfa92294fc871c2df5855e9f340df172756bef201f"

fail=0
ok() { printf 'ok   %s\n' "$1"; }
bad() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }
check() { local name="$1"; shift; if "$@"; then ok "$name"; else bad "$name"; fi; }

for f in installer.nsi launcher.nsi strings.nsh setup.ps1 make-rootfs.sh compile.sh build-installer.sh wsl.conf olivares-package-repository.asc; do
  [ -f "$win/$f" ] || { echo "FAIL packaging/windows/$f is missing"; exit 1; }
done

# --- static checks: languages, options and the guide ---------------------------------------
langs=$(grep -c '^!insertmacro MUI_LANGUAGE' "$win/strings.nsh")
keys=$(grep -o '^LangString [A-Za-z0-9]*' "$win/strings.nsh" | awk '{print $2}' | sort -u)
for k in $keys; do
  n=$(grep -c "^LangString $k " "$win/strings.nsh" || true)
  [ "$n" = "$langs" ] || bad "string $k is in $n of $langs languages"
done
used=$(grep -o '\$([A-Za-z0-9]*)' "$win/installer.nsi" | tr -d '$()' | sort -u)
for k in $used; do grep -q "^LangString $k " "$win/strings.nsh" || bad "installer.nsi uses \$($k), which strings.nsh does not define"; done
check "10 languages, every string in each" test "$langs" = 10
# The options the setup reads (Option/Flag macros) and the ones the guide's table documents.
read_opts=$( { grep -o '!insertmacro Option \$[A-Za-z]* "[A-Z]*"' "$win/installer.nsi" | awk -F'"' '{print $2"="}';
  grep -o '!insertmacro Flag \$[A-Za-z]* "/[a-z]*"' "$win/installer.nsi" | awk -F'"' '{print $2}'; } | sort -u)
doc_opts=$(sed -n '/<!-- silent-options -->/,/<!-- \/silent-options -->/p' "$guide" 2>/dev/null |
  grep -o '^| `[^`]*`' | sed 's/^| `//; s/`$//; s/<[^>]*>$//' | grep -v -E '^/S$|^/D=' | sort -u)
if [ "$read_opts" = "$doc_opts" ]; then ok "the guide documents exactly the options the setup reads"; else
  bad "options read by the setup and documented in the guide differ:"; diff <(echo "$read_opts") <(echo "$doc_opts") || true; fi
check "the guide documents /S and /D=" grep -q '^| `/S`' "$guide"
check "the package repository key is the one make-rootfs.sh pins" bash -c "grep -q \"^pinned_asc_sha256=\$(sha256sum '$win/olivares-package-repository.asc' | cut -d' ' -f1)\$\" '$win/make-rootfs.sh'"
check "the setup asks for administrator rights" grep -q '^RequestExecutionLevel admin' "$win/installer.nsi"
check "the launcher runs unelevated" grep -q '^RequestExecutionLevel user' "$win/launcher.nsi"
check "the setup registers itself in Apps with a quiet uninstall" grep -q 'QuietUninstallString' "$win/installer.nsi"
check "64-bit PowerShell, never the 32-bit one" bash -c "! grep -n 'SYSDIR.*powershell' '$win/installer.nsi' '$win/launcher.nsi' && grep -q 'Sysnative' '$win/installer.nsi'"
check "the engine never logs the setup token" bash -c "! grep -q . <(grep -n 'Write-OlivaresStep.*token' '$win/setup.ps1' | grep -v -i 'one-time setup token,')"
check "wsl.conf turns systemd on, drives and interop off" bash -c "grep -q '^systemd=true' '$win/wsl.conf' && grep -q 'enabled=false' <(grep -A1 '^\[automount\]' '$win/wsl.conf') && grep -q 'enabled=false' <(grep -A1 '^\[interop\]' '$win/wsl.conf')"
check "PE FILEVERSION orders rc.N below final X.Y.Z.65535" bash -c '
  win=$1
  parse_ver() (
    version=$1 fileversion="" display=""
    err() { exit 1; }
    eval "$(sed -n "/^if \[\[ \$version =~ /,/^fi\$/p" "$win/compile.sh")" || exit 1
    printf "%s|%s\n" "$fileversion" "$display"
  )
  [ "$(parse_ver 1.0.0~rc.7)" = "1.0.0.7|1.0.0-rc.7" ] &&
  [ "$(parse_ver 1.0.0-rc.4)" = "1.0.0.4|1.0.0-rc.4" ] &&
  [ "$(parse_ver 1.0.0)" = "1.0.0.65535|1.0.0" ] &&
  ! parse_ver 1.0.0~rc.65535 &&
  ! parse_ver 1.0.0~rc.0
' _ "$win"

# --- the engine's pure parts, in PowerShell ------------------------------------------------
if docker run --rm -v "$repo:/r:ro" "$PWSH_IMAGE" pwsh -NoProfile -File /r/scripts/test-windows-installer.ps1; then
  ok "setup.ps1 helpers (scripts/test-windows-installer.ps1)"
else
  bad "setup.ps1 helpers (scripts/test-windows-installer.ps1)"
fi

# --- a real build from a stand-in package ---------------------------------------------------
work="$(mktemp -d "${TMPDIR:-/tmp}/olivares-wintest.XXXXXX")"
trap 'docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" chown -R "$(id -u):$(id -g)" /w >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
mkdir -p "$work/pkg/DEBIAN" "$work/pkg/usr/bin" "$work/pkg/lib/systemd/system" "$work/pkg/etc/olivares" "$work/pkg/usr/share/doc/olivares" "$work/out"
cat >"$work/pkg/DEBIAN/control" <<'EOF'
Package: olivares
Version: 1.0.0~rc.7
Architecture: amd64
Maintainer: Olivares AI <maintainers@olivares.ai>
Description: stand-in for the Windows setup test
EOF
printf '/etc/olivares/olivares.env\n' >"$work/pkg/DEBIAN/conffiles"
printf '#!/bin/sh\nset -e\ngetent group olivares >/dev/null || groupadd --system olivares\ngetent passwd olivares >/dev/null || useradd --system --gid olivares --home-dir /var/lib/olivares --no-create-home --shell /usr/sbin/nologin olivares\ninstall -d -o olivares -g olivares -m 0750 /var/lib/olivares\ninstall -d -o olivares -g olivares -m 0755 /var/lib/olivares/public\n' >"$work/pkg/DEBIAN/postinst"
chmod 0755 "$work/pkg/DEBIAN/postinst"
printf '#!/bin/sh\necho olivares stand-in\n' >"$work/pkg/usr/bin/olivares"
chmod 0755 "$work/pkg/usr/bin/olivares"
printf '[Unit]\nDescription=stand-in\n[Service]\nExecStart=/usr/bin/olivares\n[Install]\nWantedBy=multi-user.target\n' >"$work/pkg/lib/systemd/system/olivares.service"
printf '# stand-in\n' >"$work/pkg/etc/olivares/olivares.env"
cp "$repo/DISCLAIMER.md" "$work/pkg/usr/share/doc/olivares/DISCLAIMER.md"
{ cat "$repo/NOTICE"; printf '\n=== standin-deb-attribution v0.0.0 ===\n'; } >"$work/pkg/usr/share/doc/olivares/NOTICE"
docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" dpkg-deb --root-owner-group --build /w/pkg /w/olivares_1.0.0~rc.7_linux_amd64.deb >/dev/null

# Refusal: a .deb missing /usr/share/doc/olivares/NOTICE or DISCLAIMER.md must be refused.
for missing in NOTICE DISCLAIMER.md; do
  cp -a "$work/pkg" "$work/pkg-no-$missing"
  rm -f "$work/pkg-no-$missing/usr/share/doc/olivares/$missing"
  docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" dpkg-deb --root-owner-group --build "/w/pkg-no-$missing" "/w/olivares_no_${missing}.deb" >/dev/null
  if SOURCE_DATE_EPOCH=1764000000 bash "$win/build-installer.sh" --deb "$work/olivares_no_${missing}.deb" --out "$work/out-no-$missing" >"$work/no-${missing}.txt" 2>&1; then
    check "refuses .deb missing /usr/share/doc/olivares/$missing" false
  else
    check "refuses .deb missing /usr/share/doc/olivares/$missing" grep -qF -- "/usr/share/doc/olivares/$missing is missing or empty" "$work/no-${missing}.txt"
  fi
done

# Refusal: a .deb that leaves server data inside /var/lib/olivares/public/ must be refused.
cp -a "$work/pkg" "$work/pkg-public-file"
printf 'touch /var/lib/olivares/public/tls.crt\n' >>"$work/pkg-public-file/DEBIAN/postinst"
docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" dpkg-deb --root-owner-group --build /w/pkg-public-file /w/olivares_public_file.deb >/dev/null
if SOURCE_DATE_EPOCH=1764000000 bash "$win/build-installer.sh" --deb "$work/olivares_public_file.deb" --out "$work/out-public-file" >"$work/public-file.txt" 2>&1; then
  check "refuses .deb leaving files inside /var/lib/olivares/public/" false
else
  check "refuses .deb leaving files inside /var/lib/olivares/public/" grep -qF -- "/var/lib/olivares holds server data the image must not carry: /var/lib/olivares/public/tls.crt" "$work/public-file.txt"
fi

if ! SOURCE_DATE_EPOCH=1764000000 bash "$win/build-installer.sh" --deb "$work/olivares_1.0.0~rc.7_linux_amd64.deb" --out "$work/out"; then
  echo "FAIL build-installer.sh"; exit 1
fi
exe="$work/out/OlivaresAI-Setup-1.0.0-rc.7-x64.exe"
check "one setup named OlivaresAI-Setup-<version>-x64.exe" test -s "$exe"
check "its SHA-256 file matches" bash -c "cd '$work/out' && sha256sum -c --quiet OlivaresAI-Setup-1.0.0-rc.7-x64.exe.sha256"
check "no TEST certificate generated when no signing key is given" test ! -e "$work/out/olivares-windows-TEST-signing.cer"
check "the record of what the Linux environment holds" grep -q '^olivares	1.0.0~rc.7	amd64$' "$work/out/olivares-wsl.packages"

# --require-production-cert must refuse before building when no --pfx/--pass-file is given.
if SOURCE_DATE_EPOCH=1764000000 bash "$win/build-installer.sh" --require-production-cert --deb "$work/olivares_1.0.0~rc.7_linux_amd64.deb" --out "$work/out-req" >"$work/req.txt" 2>&1; then
  check "--require-production-cert refuses without --pfx/--pass-file" false
else
  check "--require-production-cert refuses without --pfx/--pass-file" grep -q -- '--require-production-cert' "$work/req.txt"
fi

# Inspect the default setup in a tools container: unsigned PE, version resource, contents, Linux environment.
cat >"$work/inspect.sh" <<'EOF'
set -eu
apt-get update -q >/dev/null && apt-get install -y -q --no-install-recommends osslsigncode 7zip openssl >/dev/null
exe=/w/out/OlivaresAI-Setup-1.0.0-rc.7-x64.exe
osslsigncode verify -in "$exe" >/w/verify.txt 2>&1 || true
echo "== verify"; cat /w/verify.txt
echo "== extract"
if osslsigncode extract-signature -in "$exe" -out /w/sig.der >/dev/null 2>&1; then
  echo "SIG_PRESENT"
else
  echo "NO_SIG_EMBEDDED"
fi
echo "== list"; 7z l -slt "$exe" | sed -n 's/^Path = //p'
mkdir -p /w/x && cd /w/x && 7z x -y "$exe" >/dev/null
launcher=$(find /w/x -name 'Olivares AI.exe' | head -1)
echo "== launcher"
if [ -n "$launcher" ]; then
  osslsigncode verify -in "$launcher" >/w/launcher-verify.txt 2>&1 || true
  if osslsigncode extract-signature -in "$launcher" -out /w/launcher-sig.der >/dev/null 2>&1; then
    echo "LAUNCHER_SIG_PRESENT"
  else
    echo "NO_LAUNCHER_SIG_EMBEDDED"
  fi
fi
cat /w/launcher-verify.txt || true
rootfs=$(find /w/x -name olivares-wsl.tar | head -1)
tar -tvf "$rootfs" | awk '{print $3, $6}' >/w/rootfs.txt
echo "== wsl.conf"; tar -xOf "$rootfs" ./etc/wsl.conf
echo "== marker"; tar -xOf "$rootfs" ./etc/olivares/wsl-distribution
echo "== keyring"; tar --numeric-owner -tvf "$rootfs" ./etc/apt/keyrings/olivares-package-repository.asc | awk '{print $1, $2}'
tar -xOf "$rootfs" ./etc/apt/keyrings/olivares-package-repository.asc | sha256sum
EOF
docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" sh /w/inspect.sh >"$work/inspect.txt" 2>&1 || true
section() { sed -n "/^== $1\$/,/^== /p" "$work/inspect.txt"; }
check "default build has no embedded Authenticode signature" bash -c "grep -q '^NO_SIG_EMBEDDED$' <(sed -n '/^== extract\$/,/^== list\$/p' '$work/inspect.txt') && ! grep -qE 'Signature verification: ok|O=Olivares AI' <(sed -n '/^== verify\$/,/^== extract\$/p' '$work/inspect.txt')"
check "default Start-menu launcher has no embedded TEST signature" bash -c "grep -q '^NO_LAUNCHER_SIG_EMBEDDED$' <(sed -n '/^== launcher\$/,/^== wsl.conf\$/p' '$work/inspect.txt') && ! grep -q 'O=Olivares AI' <(sed -n '/^== launcher\$/,/^== wsl.conf\$/p' '$work/inspect.txt')"

# Explicit --pfx / --pass-file + --cafile signing path (using a throwaway PKCS#12 fixture inside $work).
mkdir -p "$work/sign-fixture"
printf 'fixture-pass\n' >"$work/sign-fixture/pass.txt"
chmod 0600 "$work/sign-fixture/pass.txt"
docker run --rm -v "$work/sign-fixture:/s" "$DEBIAN_IMAGE" sh -c '
  set -eu
  apt-get update -q >/dev/null && apt-get install -y -q --no-install-recommends openssl >/dev/null
  openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=Olivares Fixture Signer/O=Olivares AI" \
    -keyout /s/key.pem -out /s/ca.pem >/dev/null 2>&1
  openssl pkcs12 -export -out /s/signer.p12 -inkey /s/key.pem -in /s/ca.pem -passout file:/s/pass.txt >/dev/null 2>&1
  chmod 0644 /s/key.pem /s/ca.pem /s/signer.p12
'
if ! SOURCE_DATE_EPOCH=1764000000 OLIVARES_SIGN_TIMESTAMP_URL="" bash "$win/build-installer.sh" \
    --deb "$work/olivares_1.0.0~rc.7_linux_amd64.deb" --out "$work/out-signed" \
    --pfx "$work/sign-fixture/signer.p12" --pass-file "$work/sign-fixture/pass.txt" \
    --cafile "$work/sign-fixture/ca.pem" --require-production-cert; then
  echo "FAIL signed build-installer.sh"; exit 1
fi
signed_exe="$work/out-signed/OlivaresAI-Setup-1.0.0-rc.7-x64.exe"
check "explicit --pfx build produces signed setup" test -s "$signed_exe"
check "signed setup SHA-256 file matches" bash -c "cd '$work/out-signed' && sha256sum -c --quiet OlivaresAI-Setup-1.0.0-rc.7-x64.exe.sha256"
docker run --rm -v "$work:/w" "$DEBIAN_IMAGE" sh -c '
  set -eu
  apt-get update -q >/dev/null && apt-get install -y -q --no-install-recommends osslsigncode 7zip >/dev/null
  osslsigncode verify -CAfile /w/sign-fixture/ca.pem -in /w/out-signed/OlivaresAI-Setup-1.0.0-rc.7-x64.exe > /w/signed-verify.txt 2>&1
  mkdir -p /w/xs && cd /w/xs && 7z x -y /w/out-signed/OlivaresAI-Setup-1.0.0-rc.7-x64.exe >/dev/null
  launcher=$(find /w/xs -name "Olivares AI.exe" | head -1)
  [ -n "$launcher" ] && osslsigncode verify -CAfile /w/sign-fixture/ca.pem -in "$launcher" > /w/signed-launcher-verify.txt 2>&1
' || true
check "explicit --pfx setup signature verifies (SHA-256)" bash -c "grep -q 'Signature verification: ok' '$work/signed-verify.txt' && grep -qi 'sha256' '$work/signed-verify.txt'"
check "explicit --pfx launcher signature verifies" grep -q 'Signature verification: ok' "$work/signed-launcher-verify.txt"
for f in setup.ps1 wsl.conf olivares-wsl.tar olivares.deb olivares.version LICENSE.txt DISCLAIMER.txt NOTICE.txt 'Olivares AI.exe' olivares.ico; do
  check "the setup carries $f" bash -c "grep -qF -- '$f' <(sed -n '/^== list\$/,/^== /p' '$work/inspect.txt')"
done
check "NOTICE.txt comes from the .deb with its attributions" bash -c "cmp -s <(tr -d '\r' < '$work/x/NOTICE.txt') '$work/pkg/usr/share/doc/olivares/NOTICE'"
check "DISCLAIMER.txt comes from the .deb" bash -c "cmp -s <(tr -d '\r' < '$work/x/DISCLAIMER.txt') '$work/pkg/usr/share/doc/olivares/DISCLAIMER.md'"
rootfs="$work/rootfs.txt"
check "Linux environment: the olivares binary" grep -q ' ./usr/bin/olivares$' "$rootfs"
check "Linux environment: curl is installed" grep -q ' ./usr/bin/curl$' "$rootfs"
check "Linux environment: the package repository key in /etc/apt/keyrings, root's, 0644" bash -c "grep -q -x -e '-rw-r--r-- 0/0' <(sed -n '/^== keyring\$/,\$p' '$work/inspect.txt')"
check "Linux environment: the package repository key is the pinned one" bash -c "grep -q '^d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3  -\$' <(sed -n '/^== keyring\$/,\$p' '$work/inspect.txt')"
check "Linux environment: olivares enabled in systemd" grep -q 'multi-user.target.wants/olivares.service' "$rootfs"
check "Linux environment: systemd is init" grep -q -E ' ./(usr/)?lib/systemd/systemd$' "$rootfs"
check "Linux environment: empty machine-id" grep -q '^0 ./etc/machine-id$' "$rootfs"
check "Linux environment: no server data beyond install manifest and empty public/" bash -c "! grep -q . <(grep ' ./var/lib/olivares/.' '$rootfs' | grep -vE ' (/var/lib/olivares|\./var/lib/olivares)/(install-manifest\.json|public/)\$')"
check "Linux environment: no apt lists or logs" bash -c "! grep -q -E ' ./var/lib/apt/lists/.+_| ./var/log/.+' '$rootfs'"
check "Linux environment: the mount points WSL needs" bash -c "for d in dev proc sys run tmp; do grep -q \" ./\$d/\$\" '$rootfs' || exit 1; done"
check "Linux environment: wsl.conf is this folder's" bash -c "diff <(section() { sed -n \"/^== \$1\\\$/,/^== /p\" '$work/inspect.txt'; }; section wsl.conf | sed '1d;\$d') '$win/wsl.conf' >/dev/null"
check "Linux environment: marked as Olivares AI's" bash -c "grep -q '^1.0.0~rc.7$' <(sed -n '/^== marker\$/,\$p' '$work/inspect.txt')"

if [ "$fail" -ne 0 ]; then
  echo "--- inspection output"; cat "$work/inspect.txt"
  echo "$fail check(s) failed"; exit 1
fi
echo "all checks passed"
