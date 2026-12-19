#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Hermetic battery of the Windows one command (scripts/install.ps1) and the recipe it runs
# inside the WSL 2 distribution (packaging/wsl/provision.sh). The recipe is POSIX shell and runs
# here for real against a fixture release, with fake apt, dpkg, curl, cosign and systemctl:
# every way it must refuse, and the way it installs. install.ps1 needs Windows to run; here its
# embedded recipe, its pins and its encoding are checked, and its functions run in
# scripts/test-install-ps1.ps1 under pwsh (on PATH, else the pinned PowerShell image in Docker).
# Neither one here is declared, never counted as a pass.
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
recipe="$root/packaging/wsl/provision.sh"
ps1="$root/scripts/install.ps1"
scratch_parent="${OLIVARES_TEST_SCRATCH_ROOT:-$(dirname -- "$root")}"
scratch="$(mktemp -d "$scratch_parent/.olivares-wsl-install-test.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
passes=0
ok() { printf 'ok %d - %s\n' "$((passes += 1))" "$1"; }
fail() { printf 'not ok - %s\n' "$*" >&2; exit 1; }

# --- static: one recipe, ASCII, the approved cosign -------------------------------------
[[ -x "$recipe" ]] || fail "packaging/wsl/provision.sh is not executable"
/bin/sh -n "$recipe" || fail "packaging/wsl/provision.sh does not parse as POSIX shell"
ok "the recipe parses as POSIX shell"
python3 - "$ps1" "$recipe" <<'PY' || fail "install.ps1 does not embed packaging/wsl/provision.sh byte for byte (copy the file between \$OlivaresProvision = @' and '@)"
import sys
ps1, recipe = (open(p, encoding="utf-8").read() for p in sys.argv[1:])
start = "$OlivaresProvision = @'\n"
assert ps1.count(start) == 1
body = ps1.split(start, 1)[1].split("\n'@\n", 1)[0] + "\n"
assert body == recipe, "embedded copy differs"
PY
ok "install.ps1 embeds the recipe byte for byte"
if LC_ALL=C grep -nP '[^\x00-\x7F]' "$ps1" "$recipe" >"$scratch/nonascii"; then
  cat "$scratch/nonascii" >&2
  fail "install.ps1 and the recipe must be ASCII: Windows PowerShell 5.1 reads a file without BOM as ANSI"
fi
if grep -n $'\r' "$ps1" "$recipe" >/dev/null; then fail "install.ps1 and the recipe must use LF line endings"; fi
ok "install.ps1 and the recipe are ASCII with LF endings"
python3 - "$root" <<'PY' || fail "the recipe's cosign pins must equal scripts/assert-cosign-binary.sh"
import pathlib, re, sys
root = pathlib.Path(sys.argv[1])
approved_text = (root / "scripts/assert-cosign-binary.sh").read_text()
table = approved_text.split("<<'DIGESTS'", 1)[1].split("\nDIGESTS\n", 1)[0]
approved = {name: digest for digest, name in (line.split() for line in table.strip().splitlines())}
version = re.search(r"cosign/releases/download/(v[0-9.]+)/cosign_checksums\.txt", approved_text).group(1)
text = (root / "packaging/wsl/provision.sh").read_text()
assert f"COSIGN_VERSION='{version}'" in text
body = text.split("cosign_digest() {", 1)[1].split("\n}\n", 1)[0]
rows = dict(re.findall(r"^\s+([a-z0-9]+-[a-z0-9]+)\) printf '%s' ([0-9a-f]{64}) ;;$", body, re.M))
assert sorted(rows) == ["linux-amd64", "linux-arm64"], rows
for platform, digest in rows.items():
    assert digest == approved[f"cosign-{platform}"], platform
install = (root / "scripts/install.sh").read_text()
assert 'cert_id_flag="--certificate-identity"' in install
assert 'cert_id_value="https://github.com/$REPO/.github/workflows/release.yml@refs/tags/$tag"' in install
assert "cert_id_flag='--certificate-identity'" in text
assert 'cert_id_value="https://github.com/$REPO/.github/workflows/release.yml@refs/tags/$version"' in text
assert "DEFAULT_CERT_IDENTITY=" not in install and "DEFAULT_CERT_IDENTITY=" not in text
PY
ok "the recipe uses the approved cosign and the release identity of install.sh"
for needle in "Set-StrictMode -Version 3" "\$ErrorActionPreference = 'Stop'" "Get-FileHash \$File -Algorithm SHA256" \
  "\$WslVmCreatorId = '{40E0AC32-46A5-438A-A0B2-2B479E8F2E90}'" "-LogonType S4U" "Stop-OlivaresInstall"; do
  grep -Fq -- "$needle" "$ps1" || fail "install.ps1 lost: $needle"
done
if grep -nE 'Invoke-Expression|\biex\b' "$ps1" | grep -v '^[0-9]*:#' >/dev/null; then
  fail "install.ps1 must not evaluate downloaded text"
fi
if grep -nE '^\s*exit\b' "$ps1" >/dev/null; then
  fail "install.ps1 must throw, not exit: under irm | iex an exit closes the user's PowerShell window"
fi
ok "install.ps1 keeps strict mode, the hash check, the WSL firewall id, and never evaluates downloads or exits"
if grep -nE '(^|[^0-9.])0\.[1-9][0-9]*([^0-9.]|$)' "$recipe" "$ps1" "$root/scripts/test-install-ps1.ps1" \
  "$root/scripts/test-wsl-recipe-container.sh" "${BASH_SOURCE[0]}" | grep -v 'grep -nE' >"$scratch/old"; then
  cat "$scratch/old" >&2
  fail "no default, fixture or text of the Windows installer names a release before 1.0.0"
fi
ok "no default, fixture or text names a release before 1.0.0"
grep -Fq "'--listen', \$listen" "$ps1" || fail "install.ps1 must pass the listen mode to the recipe"
ok "install.ps1 passes the listen mode to the recipe"
grep -Fq '$recipeEnv = @(Get-OlivaresRecipeEnv ([Environment]::GetEnvironmentVariables()))' "$ps1" ||
  fail "install.ps1 must pass the candidate-origin variables of the Windows environment to the recipe"
grep -Fq "'--exec') + \$recipeEnv + @('/bin/sh', '/root/olivares-provision.sh'" "$ps1" ||
  fail "install.ps1 must run the recipe through those variables"
ok "install.ps1 passes the candidate-origin variables to the recipe"
grep -Fq "[System.Net.Dns]::GetHostEntry('').HostName" "$ps1" || fail "install.ps1 must resolve this PC's DNS name by default"
grep -Fq "Get-OlivaresDefaultPublicHost" "$ps1" || fail "install.ps1 must validate the resolved default host name"
grep -Fq "Get-OlivaresPublicUrlWarning" "$ps1" || fail "install.ps1 must warn when -PublicHost is an IP address"
if grep -Fq "IPv4Address" "$ps1"; then
  fail "install.ps1 must not fall back to the adapter's IPv4 address for OLIVARES_PUBLIC_URL"
fi
ok "install.ps1 defaults OLIVARES_PUBLIC_URL to the PC's DNS name and warns on an explicit IP"
for flag in '[switch]$Silent' '[switch]$Uninstall' '[switch]$KeepData' 'function Uninstall-Olivares'; do
  grep -Fq -- "$flag" "$ps1" || fail "install.ps1 missing parity flag or handler: $flag"
done
ok "install.ps1 exposes -Silent, -Uninstall, and -KeepData parity with setup.ps1"

# --- the recipe, run for real against a fixture release -------------------------------------
fix="$scratch/release/olivaresai/olivares/releases/download/1.0.0"
fakebin="$scratch/bin"
toolbin="$scratch/tools"
mkdir -p "$fix" "$fakebin" "$toolbin"
# Only these tools are on the recipe's PATH, so a cosign installed on this host cannot stand in.
for tool in sh jq awk sed grep mktemp rm cp chmod mkdir cat sha256sum touch tr; do
  ln -s "$(command -v "$tool")" "$toolbin/$tool"
done
printf 'fake debian package 1.0.0\n' >"$fix/olivares_1.0.0_linux_amd64.deb"
printf 'sig\n' >"$fix/checksums.txt.sig"
printf 'pem\n' >"$fix/checksums.txt.pem"
good_sum="$(sha256sum "$fix/olivares_1.0.0_linux_amd64.deb" | awk '{print $1}')"
write_sums() { printf '%s\n' "$@" >"$fix/checksums.txt"; }
write_sums "$good_sum  olivares_1.0.0_linux_amd64.deb" "$(printf '%064d' 0)  olivares_1.0.0_linux_arm64.deb"

cat >"$fakebin/id" <<'EOF'
#!/bin/sh
[ "$1" = -u ] && { printf '%s\n' "${FAKE_UID:-0}"; exit 0; }
exec /usr/bin/id "$@"
EOF
cat >"$fakebin/dpkg" <<'EOF'
#!/bin/sh
[ "$1" = --print-architecture ] && { printf 'amd64\n'; exit 0; }
exit 2
EOF
cat >"$fakebin/dpkg-query" <<'EOF'
#!/bin/sh
[ -n "${FAKE_INSTALLED:-}" ] || exit 1
printf '%s' "$FAKE_INSTALLED"
EOF
cat >"$fakebin/apt-get" <<'EOF'
#!/bin/sh
printf 'apt-get %s\n' "$*" >>"$FAKE_LOG"
for a in "$@"; do case "$a" in *.deb) cp "$a" "$FAKE_LOG.installed" ;; esac; done
exit 0
EOF
cat >"$fakebin/curl" <<'EOF'
#!/bin/sh
out=""; url=""; accept=""
while [ "$#" -gt 0 ]; do
  case "$1" in -H) accept="$2"; shift 2 ;; -o) out="$2"; shift 2 ;; --proto|--tlsv1.2.0) [ "$1" = --proto ] && shift; shift ;; -*) shift ;; *) url="$1"; shift ;; esac
done
printf 'curl %s\n' "$url" >>"$FAKE_LOG"
case "$url" in
  https://github.com/*) exit 22 ;;
  https://api.github.com/repos/olivaresai/olivares/releases/assets/*)
    [ "$accept" = 'Accept: application/octet-stream' ] || exit 22 ;;
esac
path="$FAKE_RELEASE/${url#*://*/}"
[ -f "$path" ] || exit 22
cp "$path" "$out"
EOF
cat >"$scratch/cosign" <<'EOF'
#!/bin/sh
printf 'cosign %s\n' "$*" >>"$FAKE_LOG"
if [ -n "${FAKE_CERT_IDENTITY:-}" ]; then
  exact=""
  re=""
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --certificate-identity) exact="$2"; shift 2 ;;
      --certificate-identity-regexp) re="$2"; shift 2 ;;
      *) shift ;;
    esac
  done
  if [ -n "$exact" ]; then
    [ "$exact" = "$FAKE_CERT_IDENTITY" ] || exit 1
  elif [ -n "$re" ]; then
    grep -Eq -- "$re" <<IDENTITY || exit 1
$FAKE_CERT_IDENTITY
IDENTITY
  else
    exit 1
  fi
fi
exit "${FAKE_COSIGN_RC:-0}"
EOF
cat >"$fakebin/systemctl" <<'EOF'
#!/bin/sh
printf 'systemctl %s\n' "$*" >>"$FAKE_LOG"
EOF
chmod 0755 "$fakebin"/* "$scratch/cosign"
# The cosign mirror for the "no cosign on PATH" cases.
mkdir -p "$scratch/release/sigstore/v2.6.4"
printf 'not the pinned cosign\n' >"$scratch/release/sigstore/v2.6.4/cosign-linux-amd64"

run_recipe() { # run_recipe <want rc> <label> [recipe args...]; env FAKE_* set by the caller
  local want="$1" label="$2"
  shift 2
  rm -rf "$scratch/root" "$scratch/log" "$scratch/log.installed"
  mkdir -p "$scratch/root"
  set +e
  env PATH="$fakebin:$toolbin" FAKE_LOG="$scratch/log" FAKE_RELEASE="$scratch/release" \
    OLIVARES_WSL_ROOT="$scratch/root" OLIVARES_GITHUB_URL="https://example.invalid" \
    OLIVARES_COSIGN_RELEASE_URL="https://example.invalid/sigstore" \
    ${RECIPE_ENV:-} /bin/sh "$recipe" "$@" >"$scratch/out" 2>"$scratch/err"
  local got=$?
  set -e
  touch "$scratch/log"
  [[ "$got" -eq "$want" ]] || {
    cat "$scratch/out" "$scratch/err" >&2
    fail "$label (wanted rc=$want, got rc=$got)"
  }
}
args=(--version 1.0.0 --public-url https://192.0.2.10:8443)
not_installed() { [[ ! -e "$scratch/log.installed" ]] || fail "$1: the package was installed"; }
said() { grep -Fq -- "$1" "$scratch/err" || { cat "$scratch/err" >&2; fail "missing cause: $1"; }; }

# fake cosign on PATH unless a case removes it
RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign"

run_recipe 0 "installs" "${args[@]}"
cmp -s "$scratch/log.installed" "$fix/olivares_1.0.0_linux_amd64.deb" || fail "the verified package was not the one installed"
grep -Fq 'cosign verify-blob' "$scratch/log" || fail "cosign was not asked"
# The recipe binds cosign to the exact workflow and exact requested tag by default.
expected_identity='https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.0.0'
grep -Fq -- "--certificate-identity $expected_identity" "$scratch/log" ||
  fail "cosign was not given the exact tag-bound release identity"
! grep -Fq -- '--certificate-identity-regexp' "$scratch/log" ||
  fail "default verification must bind exact --certificate-identity, not a broad regexp"
grep -qx 'OLIVARES_PUBLIC_URL=https://192.0.2.10:8443' "$scratch/root/etc/olivares/olivares.env" || fail "public URL not written"
[[ "$(stat -c %a "$scratch/root/etc/olivares/olivares.env")" = 640 ]] || fail "a new env file is not 0640"
for line in 'systemd=true' 'enabled=false' 'appendWindowsPath=false' 'default=root'; do
  grep -qx "$line" "$scratch/root/etc/wsl.conf" || fail "wsl.conf lacks $line"
done
[[ "$(grep -c '^enabled=false$' "$scratch/root/etc/wsl.conf")" -eq 2 ]] || fail "wsl.conf must turn off both automount and interop"
grep -qx '1.0.0' "$scratch/root/etc/olivares/wsl-distribution" || fail "the distribution marker is missing"
! grep -q '^OLIVARES_EXTRA_ARGS=' "$scratch/root/etc/olivares/olivares.env" || fail "the default listen mode wrote OLIVARES_EXTRA_ARGS"
grep -Fq 'systemctl enable olivares' "$scratch/log" || fail "the service was not enabled"
ok "recipe: verifies with the exact tag-bound release identity, installs that package, writes the address, wsl.conf and marker"

# Presenting a valid certificate from another release tag (1.1.0) while installing 1.0.0 must be refused.
RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign FAKE_CERT_IDENTITY=https://github.com/olivaresai/olivares/.github/workflows/release.yml@refs/tags/1.1.0" \
  run_recipe 1 "cross-tag signature refused" "${args[@]}"
not_installed "cross-tag signature"
ok "recipe: refuses a valid signature from another release tag"

# Explicit OLIVARES_CERT_IDENTITY override (candidate rehearsals) continues to work.
RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign OLIVARES_CERT_IDENTITY=^https://github\.com/olivaresai/olivares/\.github/workflows/rc\.yml@refs/heads/main\$ FAKE_CERT_IDENTITY=https://github.com/olivaresai/olivares/.github/workflows/rc.yml@refs/heads/main" \
  run_recipe 0 "candidate identity override" "${args[@]}"
grep -Fq -- '--certificate-identity-regexp ^https://github\.com/olivaresai/olivares/\.github/workflows/rc\.yml@refs/heads/main$' "$scratch/log" ||
  fail "OLIVARES_CERT_IDENTITY override was not passed to cosign"
ok "recipe: OLIVARES_CERT_IDENTITY override remains supported"

# Simulate the direct GitHub endpoint failing for every asset.
api="$scratch/release/repos/olivaresai/olivares/releases"
mkdir -p "$api/tags" "$api/assets"
assets=(olivares_1.0.0_linux_amd64.deb checksums.txt checksums.txt.sig checksums.txt.pem)
for i in "${!assets[@]}"; do cp "$fix/${assets[i]}" "$api/assets/$((i + 1))"; done
jq -n --args '$ARGS.positional | to_entries | {assets: map({name: .value, id: (.key + 1)})}' \
  "${assets[@]}" > "$api/tags/1.0.0"
RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign OLIVARES_GITHUB_URL=https://github.com" run_recipe 0 "API asset fallback" "${args[@]}"
grep -Fq 'cosign verify-blob' "$scratch/log" || fail "API assets bypassed cosign"
printf 'tampered\n' >> "$api/assets/1"
RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign OLIVARES_GITHUB_URL=https://github.com" run_recipe 1 "corrupt API asset" "${args[@]}"
not_installed "corrupt API asset"
ok "the API fallback installs verified bytes and refuses a tampered package"

mkdir -p "$scratch/keep"
printf 'OLIVARES_EXTRA_ARGS=--x\nOLIVARES_PUBLIC_URL=https://old:8443\n' >"$scratch/keep/env"
run_recipe_again() {
  rm -rf "$scratch/root" "$scratch/log" "$scratch/log.installed"
  mkdir -p "$scratch/root/etc/olivares" "$scratch/root/run/systemd/system"
  cp "$scratch/keep/env" "$scratch/root/etc/olivares/olivares.env"
  env PATH="$fakebin:$toolbin" FAKE_LOG="$scratch/log" FAKE_RELEASE="$scratch/release" FAKE_INSTALLED=1.0.0 \
    OLIVARES_WSL_ROOT="$scratch/root" OLIVARES_GITHUB_URL="https://example.invalid" OLIVARES_COSIGN="$scratch/cosign" \
    /bin/sh "$recipe" --version 1.0.0 --public-url https://olivares.lan:8443 "$@" >"$scratch/out" 2>"$scratch/err" ||
    { cat "$scratch/out" "$scratch/err" >&2; fail "second run failed"; }
}
run_recipe_again
touch "$scratch/log"
! grep -q '^curl ' "$scratch/log" || fail "the same version was downloaded again"
not_installed "same version"
grep -qx 'OLIVARES_PUBLIC_URL=https://olivares.lan:8443' "$scratch/root/etc/olivares/olivares.env" || fail "address not replaced"
[[ "$(grep -c '^OLIVARES_PUBLIC_URL=' "$scratch/root/etc/olivares/olivares.env")" -eq 1 ]] || fail "address duplicated"
grep -qx 'OLIVARES_EXTRA_ARGS=--x' "$scratch/root/etc/olivares/olivares.env" || fail "other settings were lost"
grep -Fq 'systemctl restart olivares' "$scratch/log" || fail "a running systemd did not get a restart"
ok "recipe: running it again downloads nothing, keeps other settings, replaces the address and restarts"

# Downgrade refusal: an older requested release must fail before downloading or changing anything.
for newer in 1.0.1 1.10.0 2.0.0 1.0.3-1 1:1.0.3-1; do
  RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign FAKE_INSTALLED=$newer" \
    run_recipe 1 "downgrade refused from $newer" "${args[@]}"
  said "installed olivares $newer is newer than requested 1.0.0: refusing downgrade"
  not_installed "downgrade from $newer"
  ! grep -q . "$scratch/log" || fail "downgrade from $newer still touched apt, curl, cosign or systemctl"
done
ok "recipe refuses: downgrading from a newer installed release (including Debian epoch/revision) before touching anything"

# Unparseable installed version must fail closed rather than skipping the downgrade check.
for weird in not-a-version 1.0.0+custom; do
  RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign FAKE_INSTALLED=$weird" \
    run_recipe 1 "unparseable installed version $weird refused" "${args[@]}"
  said "cannot compare installed olivares version '$weird' with requested '1.0.0': refusing to proceed"
  not_installed "unparseable installed $weird"
  ! grep -q . "$scratch/log" || fail "unparseable installed $weird still touched apt, curl, cosign or systemctl"
done
ok "recipe refuses: unparseable installed versions fail closed before touching anything"

# Upgrade from a pre-release candidate (1.0.0~rc.1 -> 1.0.0) logs the upgrade summary and installs.
RECIPE_ENV="OLIVARES_COSIGN=$scratch/cosign FAKE_INSTALLED=1.0.0~rc.1" \
  run_recipe 0 "upgrade from rc" "${args[@]}"
grep -Fq 'upgrading olivares 1.0.0~rc.1 -> 1.0.0 (data preserved)' "$scratch/out" ||
  { cat "$scratch/out" >&2; fail "upgrade did not log the upgrade summary"; }
cmp -s "$scratch/log.installed" "$fix/olivares_1.0.0_linux_amd64.deb" ||
  fail "upgrade did not install the verified package"
ok "recipe: upgrading from an older release logs the upgrade summary and installs"

# -Network None: the server listens on loopback only, through the env file's documented OLIVARES_EXTRA_ARGS;
# switching back to every interface removes exactly those flags and keeps the user's own.
local_flags='--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444'
run_recipe 0 "local only, fresh" "${args[@]}" --listen local
grep -qx "OLIVARES_EXTRA_ARGS=\"$local_flags\"" "$scratch/root/etc/olivares/olivares.env" ||
  { cat "$scratch/root/etc/olivares/olivares.env" >&2; fail "local only did not restrict the listeners"; }
cp "$scratch/root/etc/olivares/olivares.env" "$scratch/keep/local.env"
printf 'OLIVARES_EXTRA_ARGS="--x --listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444"\n' >"$scratch/keep/env"
run_recipe_again --listen all
grep -qx 'OLIVARES_EXTRA_ARGS="--x"' "$scratch/root/etc/olivares/olivares.env" ||
  { cat "$scratch/root/etc/olivares/olivares.env" >&2; fail "every interface did not drop the loopback flags, or lost --x"; }
printf "OLIVARES_EXTRA_ARGS='--x'\nOLIVARES_PUBLIC_URL=https://old:8443\n" >"$scratch/keep/env"
run_recipe_again --listen local
grep -qx "OLIVARES_EXTRA_ARGS=\"--x $local_flags\"" "$scratch/root/etc/olivares/olivares.env" ||
  { cat "$scratch/root/etc/olivares/olivares.env" >&2; fail "local only lost the user's own flags"; }
run_recipe_again --listen local
[[ "$(grep -o -- '--listen=127.0.0.1:8443' "$scratch/root/etc/olivares/olivares.env" | wc -l)" -eq 1 ]] || fail "local only added its flags twice"
run_recipe 1 "bad listen mode" "${args[@]}" --listen lan
said "--listen must be local or all"
ok "recipe: --listen local makes the server listen on loopback only; all removes exactly those flags"

# The env file may hold credentials (a DSN in OLIVARES_EXTRA_ARGS). Rewriting it must never put its contents in a
# file others can read, even under the usual 022 umask, and must keep the file's own mode and leave nothing behind.
real_awk="$(command -v awk)"
cat >"$fakebin/awk" <<EOF
#!/bin/sh
out="\$(/usr/bin/readlink /proc/\$\$/fd/1 2>/dev/null || true)"
[ -f "\$out" ] && /usr/bin/stat -c '%a' "\$out" >>"\$FAKE_LOG.modes"
exec "$real_awk" "\$@"
EOF
chmod 0755 "$fakebin/awk"
printf 'OLIVARES_EXTRA_ARGS="--dsn=postgres://app:secret@db/olivares"\n' >"$scratch/keep/env"
chmod 0640 "$scratch/keep/env"
rm -f "$scratch/log.modes"
( umask 022; run_recipe_again --listen local )
rm -f "$fakebin/awk"
[[ -s "$scratch/log.modes" ]] || fail "the rewrite of the env file was not observed"
if grep -vx '600' "$scratch/log.modes" >/dev/null; then
  sort "$scratch/log.modes" | uniq -c >&2
  fail "the env file's contents were written to a file others can read"
fi
[[ "$(stat -c %a "$scratch/root/etc/olivares/olivares.env")" = 640 ]] || fail "the env file lost its own mode"
leftover="$(find "$scratch/root/etc/olivares" -name 'olivares.env?*')"
[[ -z "$leftover" ]] || fail "the rewrite left a copy behind: $leftover"
grep -qF 'secret@db' "$scratch/root/etc/olivares/olivares.env" || fail "the user's own flags were lost"
ok "recipe: the env file is rewritten through a 0600 file, keeps its mode, and leaves no copy"

FAKE_COSIGN_RC=1 run_recipe 1 "unsigned checksums" "${args[@]}"
said "is not signed by the release workflow"; not_installed "unsigned"
ok "recipe refuses: checksums.txt not signed by the release identity"

write_sums "$(printf '%064d' 1)  olivares_1.0.0_linux_amd64.deb"
run_recipe 1 "tampered package" "${args[@]}"
said "does not match the signed checksums.txt"; not_installed "tampered"
ok "recipe refuses: the package does not match its signed row"

write_sums "$good_sum  olivares_1.0.0_linux_amd64.deb" "$good_sum  olivares_1.0.0_linux_amd64.deb"
run_recipe 1 "two rows" "${args[@]}"
said "exactly one SHA-256"; not_installed "two rows"
write_sums "$good_sum  olivares_1.0.0_linux_arm64.deb"
run_recipe 1 "no row" "${args[@]}"
said "exactly one SHA-256"; not_installed "no row"
write_sums "$good_sum  olivares_1.0.0_linux_amd64.deb"
ok "recipe refuses: no row, or more than one, for the package"

run_recipe 1 "missing release" --version 7.7.0 --public-url https://192.0.2.10:8443
said "download failed"; not_installed "missing release"
grep -qx 'pending' "$scratch/root/etc/olivares/wsl-distribution" ||
  fail "a failed run left no ownership marker: the next run would refuse its own distribution"
ok "recipe refuses: a release that does not exist, and the distribution is already marked as ours"

for bad in "1.0" "v1.0.0" "" "1.0.0;rm"; do
  run_recipe 1 "bad version $bad" --version "$bad" --public-url https://192.0.2.10:8443
  said "--version must be a release"
  ! grep -q . "$scratch/log" || fail "bad version $bad still reached apt or curl"
done
for bad in "http://192.0.2.10:8443" "https://h:8443/path" "https://user@h" "https://h:8443 x"; do
  run_recipe 1 "bad url $bad" --version 1.0.0 --public-url "$bad"
  said "--public-url must be"
  ! grep -q . "$scratch/log" || fail "bad address $bad still reached apt or curl"
done
ok "recipe refuses bad versions and addresses before touching anything"

FAKE_UID=1000 run_recipe 1 "not root" "${args[@]}"
said "run as root"
ok "recipe refuses to run without root"

RECIPE_ENV="" run_recipe 1 "cosign not pinned" "${args[@]}"
said "does not match its pinned SHA-256"; not_installed "cosign mismatch"
ok "recipe refuses a downloaded cosign that is not the pinned one"

# --- install.ps1 explains a failed WSL install from what it measured, and speaks TLS 1.2 ----------
python3 - "$ps1" <<'PY' || fail "install.ps1 must explain a failed wsl --install with Get-OlivaresWslInstallFailure and set TLS 1.2 before its first download"
import sys
text = open(sys.argv[1], encoding="utf-8").read()
# The one wsl --install call is judged by its answer, never by a fixed firmware message.
assert "turn on virtualization in the firmware and try again" not in text, "a fixed firmware message is still there"
step = text.split("# --- 2. WSL itself", 1)[1].split("# --- 3.", 1)[0]
assert "Invoke-OlivaresShown wsl.exe @('--install', '--no-distribution')" in step, "wsl --install output is not kept"
assert "Get-OlivaresWslInstallFailure $wsl.Text $desktop $hypervisor $firmware" in step, "the failure is not explained from the measures"
assert "[Environment]::UserInteractive" in step and "SessionId -ne 0" in step, "the desktop session is not measured"
# Windows PowerShell 5.1 offers TLS 1.0 by default; GitHub's and Microsoft's hosts need TLS 1.2.
tls = "[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12"
body = text.split("function Install-Olivares {", 1)[1]
first = min(body.find(c) for c in ("Invoke-RestMethod", "Invoke-WebRequest") if c in body)
assert 0 <= body.find(tls) < first, "TLS 1.2 is not set before the first download"
# The header's command works in Windows PowerShell 5.1: the TLS line comes before irm.
head = text.split("[CmdletBinding()]", 1)[0]
assert "#   " + tls + "\n#   irm https://olivares.ai/olivares/install.ps1 | iex\n" in head, "the header's command does not set TLS 1.2 first"
PY
ok "install.ps1: a failed WSL install says what wsl.exe answered, and every download speaks TLS 1.2"

# --- install.ps1's own functions, where pwsh exists -----------------------------------------
# Without pwsh on PATH (the CI hosts have none), they run in the pinned PowerShell image that
# scripts/test-windows-installer.sh runs the setup's helpers in, when Docker is here.
pwsh_image="$(sed -n 's/^PWSH_IMAGE="\(.*\)"$/\1/p' "$root/scripts/test-windows-installer.sh")"
[[ "$pwsh_image" == mcr.microsoft.com/powershell:*@sha256:* ]] || fail "no pinned PWSH_IMAGE in scripts/test-windows-installer.sh"
if command -v pwsh >/dev/null 2>&1; then
  pwsh -NoLogo -NoProfile -NonInteractive -File "$root/scripts/test-install-ps1.ps1" ||
    fail "scripts/test-install-ps1.ps1 failed"
  ok "install.ps1 parses and its functions pass under pwsh $(pwsh -NoProfile -Command '$PSVersionTable.PSVersion.ToString()')"
elif command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  docker run --rm --network none -v "$root/scripts:/r/scripts:ro" -v "$root/packaging/wsl:/r/packaging/wsl:ro" "$pwsh_image" \
    pwsh -NoLogo -NoProfile -NonInteractive -File /r/scripts/test-install-ps1.ps1 ||
    fail "scripts/test-install-ps1.ps1 failed in $pwsh_image"
  ok "install.ps1 parses and its functions pass under pwsh in $pwsh_image"
else
  printf 'SKIP install.ps1 functions: neither pwsh nor Docker is here (scripts/test-install-ps1.ps1 not run)\n'
fi
printf 'test-wsl-install: %d ok\n' "$passes"
