#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The recipe that turns a fresh Debian WSL 2 distribution into a ready Olivares AI server.
# scripts/install.ps1 imports Microsoft's Debian image (checked against the SHA-256 in
# Microsoft's distribution manifest) and runs this file in it as root. A copy of this file
# is embedded in scripts/install.ps1; scripts/test-wsl-install.sh fails when they differ.
#
# It installs the release's own Debian package, verified the way scripts/install.sh verifies
# a release: cosign checks checksums.txt against the release workflow's identity, and the
# package must match its one row in that signed file. It never installs anything unverified
# and it is safe to run again: the same version is not downloaded twice, a newer one is
# installed over the old one with apt, and the address and WSL settings are rewritten.
set -eu

REPO="olivaresai/olivares"
GITHUB="${OLIVARES_GITHUB_URL:-https://github.com}"
GITHUB="${GITHUB%/}"
# By default cosign binds the certificate identity to the exact release workflow and tag requested.
# OLIVARES_CERT_IDENTITY overrides that (e.g. for candidate rehearsals): a leading '^' selects
# --certificate-identity-regexp; any other value selects exact --certificate-identity.
CERT_IDENTITY_OVERRIDE="${OLIVARES_CERT_IDENTITY:-}"
CERT_OIDC_ISSUER="${OLIVARES_CERT_OIDC_ISSUER:-https://token.actions.githubusercontent.com}"
# The same cosign and the same digests as scripts/install.sh (scripts/check-release-installer.sh
# keeps them equal to scripts/assert-cosign-binary.sh).
COSIGN_VERSION='v2.6.4'
COSIGN_RELEASE="${OLIVARES_COSIGN_RELEASE_URL:-https://github.com/sigstore/cosign/releases/download}"
cosign_digest() { # cosign_digest <os> <arch> -> pinned SHA-256 of cosign-<os>-<arch>
  case "$1-$2" in
    linux-amd64) printf '%s' 309779b0c4e409186b0a80daba99041fe2cf65a920ce645013901df6211895a9 ;;
    linux-arm64) printf '%s' df408e5418129306fed7349ec46e27be0445d05c5127c07f435e9a566af67593 ;;
    *) return 1 ;;
  esac
}
# Tests point this at a scratch tree; on a real distribution it is the root.
ROOT="${OLIVARES_WSL_ROOT:-}"

err() { printf 'olivares wsl: error: %s\n' "$*" >&2; exit 1; }
say() { printf 'olivares wsl: %s\n' "$*"; }

# Compare two release versions [EPOCH:]MAJOR.MINOR[.PATCH][~rc.N|-rc.N][-DEB_REV]
# (Debian order: epoch first, then upstream version with a candidate before its release).
# Prints -1, 0, or 1; exits non-zero if either does not match the scheme.
compare_version() {
  awk -v a="$1" -v b="$2" '
    function parse(v, out,    epoch, rc, base, n, parts) {
      gsub(/^[ \t]+|[ \t]+$/, "", v)
      epoch = 0
      if (v ~ /^[0-9]+:/) {
        epoch = v
        sub(/:.*$/, "", epoch)
        epoch = epoch + 0
        sub(/^[0-9]+:/, "", v)
      }
      if (v ~ /-[0-9A-Za-z.+~]+$/ && v !~ /-rc\.[0-9]+$/) {
        sub(/-[^-]+$/, "", v)
      }
      if (v !~ /^[0-9]+\.[0-9]+(\.[0-9]+)?([~-]rc\.[0-9]+)?$/) return 0
      rc = 2147483647
      base = v
      if (v ~ /[~-]rc\.[0-9]+$/) {
        sub(/^.*[~-]rc\./, "", v)
        rc = v + 0
        sub(/[~-]rc\.[0-9]+$/, "", base)
      }
      n = split(base, parts, ".")
      out[1] = epoch
      out[2] = parts[1] + 0
      out[3] = parts[2] + 0
      out[4] = (n >= 3 ? parts[3] + 0 : 0)
      out[5] = rc
      return 1
    }
    BEGIN {
      if (!parse(a, ka) || !parse(b, kb)) exit 2
      for (i = 1; i <= 5; i++) {
        if (ka[i] < kb[i]) { print -1; exit 0 }
        if (ka[i] > kb[i]) { print 1; exit 0 }
      }
      print 0
    }
  '
}

version=""
public_url=""
listen=all
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version) [ "$#" -ge 2 ] || err "--version needs a value"; version="$2"; shift 2 ;;
    --public-url) [ "$#" -ge 2 ] || err "--public-url needs a value"; public_url="$2"; shift 2 ;;
    --listen) [ "$#" -ge 2 ] || err "--listen needs a value"; listen="$2"; shift 2 ;;
    *) err "unknown argument: $1" ;;
  esac
done
printf '%s\n' "$version" | grep -Eq '^(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' || err "--version must be a release, MAJOR.MINOR.PATCH: '$version'"
# A bare https origin, as OLIVARES_PUBLIC_URL requires: no path, query or credentials.
printf '%s\n' "$public_url" | grep -Eq '^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?$' ||
  err "--public-url must be https://<host>[:port] with nothing after it: '$public_url'"
case "$listen" in local|all) ;; *) err "--listen must be local or all: '$listen'" ;; esac
[ "$(id -u)" = 0 ] || err "run as root (install.ps1 runs it with wsl -u root)"

# Mark the distribution as Olivares AI's before anything that can fail, so that install.ps1
# recognises its own half-made distribution on the next run. The version replaces "pending" at the end.
marker="$ROOT/etc/olivares/wsl-distribution"
mkdir -p "$ROOT/etc/olivares"
[ -s "$marker" ] || printf 'pending\n' >"$marker"

arch="$(dpkg --print-architecture)" || err "dpkg is missing: this is not a Debian distribution"
case "$arch" in
  amd64|arm64) ;;
  *) err "no Olivares AI package for architecture $arch (amd64 and arm64 only)" ;;
esac
deb="olivares_${version}_linux_${arch}.deb"

installed="$(dpkg-query -W -f='${Version}' olivares 2>/dev/null || true)"
if [ "$installed" = "$version" ]; then
  say "olivares $version is already installed: not downloading it again"
else
  if [ -n "$installed" ]; then
    cmp_rc="$(compare_version "$installed" "$version")" ||
      err "cannot compare installed olivares version '$installed' with requested '$version': refusing to proceed"
    if [ "$cmp_rc" = "1" ]; then
      err "installed olivares $installed is newer than requested $version: refusing downgrade (install $installed or newer)"
    fi
    say "upgrading olivares $installed -> $version (data preserved)"
  fi
  say "installing the system packages the server needs (systemd, curl, CA certificates)"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q >/dev/null || err "apt-get update failed: is the network up inside WSL?"
  apt-get install -y -q --no-install-recommends ca-certificates curl jq systemd systemd-sysv dbus >/dev/null ||
    err "apt-get could not install systemd, curl and ca-certificates"

  tmp="$(mktemp -d)" || err "cannot create a temporary directory"
  trap 'rm -rf "$tmp"' EXIT HUP INT TERM
  # Fetch the same asset through the release API if the GitHub download endpoint fails.
  # Explicit mirrors remain authoritative. Both routes feed the same verification steps.
  dl() { # direct URL, destination, repository, tag, asset name
    curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1" && return 0
    [ "$1" = "https://github.com/$3/releases/download/$4/$5" ] || err "download failed: $1"
    api="https://api.github.com/repos/$3/releases"
    curl -fsSL --proto '=https' --tlsv1.2 -o "$tmp/release.json" "$api/tags/$4" || err "download failed: $1"
    asset_id=$(jq -er --arg name "$5" '[.assets[] | select(.name == $name)] |
      if length == 1 then .[0].id else empty end | numbers | select(. > 0 and . == floor)' "$tmp/release.json") ||
      err "release API did not identify one asset: $5"
    curl -fsSL --proto '=https' --tlsv1.2 -H 'Accept: application/octet-stream' \
      -o "$2" "$api/assets/$asset_id" || err "download failed: $1"
  }

  cosign_bin="${OLIVARES_COSIGN:-}"
  if [ -z "$cosign_bin" ] && command -v cosign >/dev/null 2>&1; then cosign_bin="$(command -v cosign)"; fi
  if [ -z "$cosign_bin" ]; then
    want="$(cosign_digest linux "$arch")"
    dl "$COSIGN_RELEASE/$COSIGN_VERSION/cosign-linux-$arch" "$tmp/cosign" sigstore/cosign "$COSIGN_VERSION" "cosign-linux-$arch"
    got="$(sha256sum "$tmp/cosign" | awk '{print tolower($1)}')"
    [ "$want" = "$got" ] || err "the downloaded cosign does not match its pinned SHA-256 (want $want, got $got)"
    chmod 0755 "$tmp/cosign"
    cosign_bin="$tmp/cosign"
  fi

  base="$GITHUB/$REPO/releases/download/$version"
  say "downloading the signed checksums of release $version"
  for f in checksums.txt checksums.txt.sig checksums.txt.pem; do dl "$base/$f" "$tmp/$f" "$REPO" "$version" "$f"; done
  say "verifying the release identity and the signed checksums"
  if [ -n "$CERT_IDENTITY_OVERRIDE" ]; then
    case "$CERT_IDENTITY_OVERRIDE" in
      ^*) cert_id_flag='--certificate-identity-regexp'; cert_id_value="$CERT_IDENTITY_OVERRIDE" ;;
      *) cert_id_flag='--certificate-identity'; cert_id_value="$CERT_IDENTITY_OVERRIDE" ;;
    esac
  else
    cert_id_flag='--certificate-identity'
    cert_id_value="https://github.com/$REPO/.github/workflows/release.yml@refs/tags/$version"
  fi
  "$cosign_bin" verify-blob \
    --certificate "$tmp/checksums.txt.pem" \
    --signature "$tmp/checksums.txt.sig" \
    "$cert_id_flag" "$cert_id_value" \
    --certificate-oidc-issuer "$CERT_OIDC_ISSUER" \
    "$tmp/checksums.txt" >/dev/null 2>&1 ||
    err "checksums.txt of release $version is not signed by the release workflow: nothing was installed"
  say "downloading $deb"
  dl "$base/$deb" "$tmp/$deb" "$REPO" "$version" "$deb"
  if ! want="$(awk -v name="$deb" '
    $2 == name && length($1) == 64 && $1 !~ /[^0-9a-fA-F]/ { count++; value=tolower($1) }
    END { if (count == 1) print value; else exit 1 }
  ' "$tmp/checksums.txt")"; then
    err "the signed checksums.txt must list exactly one SHA-256 for $deb: nothing was installed"
  fi
  got="$(sha256sum "$tmp/$deb" | awk '{print tolower($1)}')"
  [ "$want" = "$got" ] || err "$deb does not match the signed checksums.txt (signed $want, got $got): nothing was installed"

  say "installing $deb"
  apt-get install -y -q "$tmp/$deb" >/dev/null || err "apt-get could not install $deb"
fi

# The address other machines type: it goes into the first-boot certificate.
env_file="$ROOT/etc/olivares/olivares.env"
if [ ! -f "$env_file" ]; then
  : >"$env_file"
  chmod 0640 "$env_file"
fi
if grep -q '^OLIVARES_PUBLIC_URL=' "$env_file"; then
  sed -i "s|^OLIVARES_PUBLIC_URL=.*|OLIVARES_PUBLIC_URL=$public_url|" "$env_file"
else
  printf 'OLIVARES_PUBLIC_URL=%s\n' "$public_url" >>"$env_file"
fi

# Where the server listens. "local" (install.ps1 -Network None) restricts both listeners to loopback
# with the env file's documented OLIVARES_EXTRA_ARGS flags; "all" removes exactly those flags again.
# Any other flag in OLIVARES_EXTRA_ARGS is the user's and is kept.
local_flags='--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444'
# The env file may hold credentials: the rewrite goes through a 0600 file beside it (mktemp), which is removed
# on every exit, and is copied back over the original so that the file keeps its own mode and owner.
tmp_env="$(mktemp "$env_file.XXXXXX")" || err "cannot create a temporary file beside $env_file"
trap 'rm -f "$tmp_env"; [ -z "${tmp:-}" ] || rm -rf "$tmp"' EXIT HUP INT TERM
awk -v mode="$listen" -v flags="$local_flags" '
  function trim(v) { gsub(/^[ \t]+|[ \t]+$/, "", v); gsub(/[ \t]+/, " ", v); return v }
  function emit(v) { v = trim(v); if (v == "") print "OLIVARES_EXTRA_ARGS="; else print "OLIVARES_EXTRA_ARGS=\"" v "\"" }
  /^OLIVARES_EXTRA_ARGS=/ {
    seen = 1
    v = substr($0, 21)
    if (v ~ /^".*"$/ || v ~ /^\047.*\047$/) v = substr(v, 2, length(v) - 2)
    had = index(v, flags) > 0
    if (had) { i = index(v, flags); v = substr(v, 1, i - 1) substr(v, i + length(flags)) }
    if (mode == "local") emit(v " " flags)
    else if (had) emit(v)
    else print
    next
  }
  { print }
  END { if (!seen && mode == "local") emit(flags) }
' "$env_file" >"$tmp_env" || err "could not rewrite $env_file"
cat "$tmp_env" >"$env_file" || err "could not write $env_file"
rm -f "$tmp_env"

# This distribution belongs to Olivares AI alone. systemd runs the service; Windows drives are
# not mounted and Windows programs cannot be started from inside, so a session confined here
# cannot reach the user's Windows files or leave Linux through interop.
cat >"$ROOT/etc/wsl.conf" <<'EOF'
# Written by Olivares AI (packaging/wsl/provision.sh). Run it again rather than editing this file.
[boot]
systemd=true

[automount]
enabled=false
mountFsTab=false

[interop]
enabled=false
appendWindowsPath=false

[user]
default=root
EOF
printf '%s\n' "$version" >"$marker"

systemctl enable olivares >/dev/null 2>&1 || err "systemctl could not enable the olivares service"
if [ -d "$ROOT/run/systemd/system" ]; then
  systemctl restart olivares || err "the olivares service did not start: journalctl -u olivares -n 100"
  say "olivares $version is running; address for other machines: $public_url"
else
  say "olivares $version is installed; it starts when the distribution restarts with systemd"
fi
