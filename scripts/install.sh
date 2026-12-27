#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Universal verified installer. On Linux as root (uid 0) with no binary-only or pinned
# flags, it detects the host package manager (apt, dnf, yum, zypper or apk) and installs from the
# signed Olivares AI package repository (https://packages.olivares.ai), bringing the
# distribution service unit and SELinux/AppArmor confinement. Elsewhere (macOS, other
# Linux distributions, unprivileged users, pinned versions, custom --bindir, or
# --method binary), it downloads the release archive and verifies it with cosign.
# Release builds replace the marker below and publish olivares-install-<version>.sh as an
# asset covered by the cosign-signed checksums.txt. It never bypasses verification. It runs
# sudo in one case only: the host lets sessions start only from the signed package, and the
# person at the terminal answered yes to the exact command it shows (ask_for_the_package).
set -eu

REPO="olivaresai/olivares"
GITHUB="${OLIVARES_GITHUB_URL:-https://github.com}"
GITHUB="${GITHUB%/}"
API="${OLIVARES_GITHUB_API_URL:-}"
API="${API%/}"
PKG_REPO="${OLIVARES_PACKAGE_REPO_URL:-https://packages.olivares.ai}"
PKG_REPO="${PKG_REPO%/}"
# Production package-repository signing anchors (openpgp_fingerprint and apk_public_key_sha256
# match packaging/repositories/production-key-descriptor.json; repo_asc_digest matches the
# published olivares-packages.asc SHA-256 and apt_sources_digest matches olivares.sources
# assembled from it by scripts/assemble-package-repository-publish-tree.py).
REPO_KEY_FINGERPRINT='AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8'
repo_asc_digest() { printf '%s' d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3; }
apt_sources_digest() { printf '%s' 05d146291c57d9d99ad61762f1e9027faabd800d381d841ebe6573ed58fefad2; }
apk_pub_digest() { printf '%s' 467c99df4b7f038a29669fedf24990dbafb879188a159653285b9781b086baa0; }
INSTALLER_URL='https://olivares.ai/olivares/install.sh'
EMBEDDED_VERSION='@OLIVARES_INSTALLER_VERSION@'
# By default cosign binds the certificate identity to the exact release workflow and tag requested.
# OLIVARES_CERT_IDENTITY overrides that (e.g. for candidate rehearsals): a leading '^' selects
# --certificate-identity-regexp; any other value selects exact --certificate-identity.
CERT_IDENTITY_OVERRIDE="${OLIVARES_CERT_IDENTITY:-}"
CERT_OIDC_ISSUER="${OLIVARES_CERT_OIDC_ISSUER:-https://token.actions.githubusercontent.com}"
# cosign is the verifier and is never optional. When it is not on PATH the installer fetches
# the pinned cosign release below into its own temporary directory, checks the binary against
# the SHA-256 embedded here (from sigstore's signed cosign_checksums.txt; the same rows
# scripts/assert-cosign-binary.sh approves) and removes it together with that directory.
# --install-cosign keeps the verified copy next to olivares; OLIVARES_COSIGN names your own.
COSIGN_VERSION='v2.6.4'
COSIGN_RELEASE="${OLIVARES_COSIGN_RELEASE_URL:-https://github.com/sigstore/cosign/releases/download}"
cosign_digest() { # cosign_digest <os> <arch> -> pinned SHA-256 of cosign-<os>-<arch>
  case "$1-$2" in
    linux-amd64) printf '%s' 309779b0c4e409186b0a80daba99041fe2cf65a920ce645013901df6211895a9 ;;
    linux-arm64) printf '%s' df408e5418129306fed7349ec46e27be0445d05c5127c07f435e9a566af67593 ;;
    darwin-amd64) printf '%s' ec648fddfedf1dad59dff9fbab177284a618204e03126ea37a87ab3cec4e7cb1 ;;
    darwin-arm64) printf '%s' b2987c1b55a1e2735c59ac5c3e140acbf7ba5c1ed0cc07dbbf1b85676595237e ;;
    *) return 1 ;;
  esac
}

say() { printf '%s\n' "$*"; }
err() { printf 'error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
shell_quote() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }
# administrator_prefix: "sudo " or "doas " when this process was started with one of them, else nothing. For printed commands.
administrator_prefix() {
  if [ -n "${SUDO_USER:-}" ]; then
    printf 'sudo '
  elif [ -n "${DOAS_USER:-}" ]; then
    printf 'doas '
  fi
}

# firewall_command: the command that opens the console to other machines, when the running firewall keeps it closed.
# The installer changes no firewall rule. Only root can ask. The packages name the ports as a firewalld service and a
# ufw application profile; an install from the archive has neither, so there the command names the ports.
firewall_command() {
  [ "$(id -u)" -eq 0 ] || return 0
  if have firewall-cmd && firewall-cmd --state </dev/null >/dev/null 2>&1; then
    firewall-cmd --query-service=olivares </dev/null >/dev/null 2>&1 ||
      firewall-cmd --query-port=8443/tcp </dev/null >/dev/null 2>&1 || {
      fw_open="--add-port=8443/tcp --add-port=8444/tcp"
      ! firewall-cmd --info-service=olivares </dev/null >/dev/null 2>&1 || fw_open=--add-service=olivares
      printf '%s' "$1firewall-cmd --permanent $fw_open && $1firewall-cmd --reload"
    }
  elif have ufw && ufw status </dev/null 2>/dev/null | grep -q '^Status: active'; then
    ufw status </dev/null 2>/dev/null | grep -q -e '^Olivares AI ' -e '^8443' || {
      fw_open=8443:8444/tcp
      ! ufw app info 'Olivares AI' </dev/null >/dev/null 2>&1 || fw_open="'Olivares AI'"
      printf '%s' "$1ufw allow $fw_open"
    }
  fi
}
# console_host: how another machine reaches this one, for printed links: the address this machine has on its network.
# The host name comes second: most networks do not know it. "ip route get" only reads the routes; it sends nothing,
# and the two addresses are the ones reserved for documentation. The same function is in every script that prints one.
console_host() {
  olv_addr="$(ip -4 route get 192.0.2.1 2>/dev/null | sed -n '1s/.* src \([0-9.]*\).*/\1/p')"
  case "$olv_addr" in
    ''|127.*|169.254.*) olv_addr="$(ip -6 route get 2001:db8::1 2>/dev/null | sed -n '1s/.* src \([0-9A-Fa-f:]*\).*/[\1]/p')" ;;
  esac
  case "$olv_addr" in ''|'[::1]'|'[fe80:'*) olv_addr="$(hostname -f 2>/dev/null || uname -n)" ;; esac
  printf '%s' "$olv_addr"
}
# server_next_steps ELEVATE BINARY DATA_DIR DATA_DIR_QUOTED: the last lines of an install that left the server running.
# What a person does next comes last: the address, then the one command that prints the one-time setup token. ELEVATE
# is "sudo ", "doas " or empty; BINARY and DATA_DIR_QUOTED are as a shell reads them.
server_next_steps() {
  say ""
  say "Olivares AI is installed and running. To check it: $1$2 doctor --data-dir $4"
  if [ -e "$OLIVARES_SYSROOT$3/public/setup.complete" ]; then
    say "It is already set up. This command prints the address of its console:"
    say "Next: $1$2 first-boot --data-dir $4"
    return 0
  fi
  next_host="$(console_host)"
  next_firewall="$(firewall_command "$1")"
  [ -z "$next_firewall" ] || say "This machine's firewall keeps the console closed to other machines. To open it: $next_firewall"
  say "Open it in a browser, on this or another machine:  https://$next_host:8443/setup"
  say "  (a browser learns to trust this server once, at https://$next_host:8443/trust)"
  say "The page asks for a one-time setup token. This command prints it:"
  say "Next: $1$2 first-boot --data-dir $4 --new-token"
}

# On a host whose AppArmor restricts unprivileged user namespaces (kernel.
# apparmor_restrict_unprivileged_userns=1, Ubuntu 24.04 and later), a program creates the
# user and mount namespaces that confine each session only under a profile that grants it
# `userns`. The .deb installs one for /usr/bin/olivares; a binary this installer puts
# elsewhere needs its own, which only root can load. AppArmor attaches a profile by path, so
# one is offered only for a path that root alone can change (userns_grantable): any program
# written to a path the user may write would run with the namespaces the restriction keeps
# from it. apparmor_slug names the profile after the binary's path, as /etc/apparmor.d names
# profiles; `olivares doctor` prints the same command (cmd/olivares/apparmor_userns.go), and
# --apparmor-step prints it here.
OLIVARES_SYSROOT="${OLIVARES_TEST_SYSROOT:-}" # tests only: the root the host checks below read
apparmor_slug() { printf '%s' "${1#/}" | tr '/' '.' | tr -c 'A-Za-z0-9._-' '_'; }
# apparmor_unnamable <path>: a profile cannot name the path exactly: it holds a quote, a
# backslash, a character AppArmor reads as a pattern (* ? [ ] { } ^) or a control character.
apparmor_unnamable() {
  case "$1" in *'
'*) return 0 ;; esac
  printf '%s' "$1" | LC_ALL=C grep -q "[][*?{}^\"'\\\\[:cntrl:]]"
}
# root_alone <existing path>: it belongs to root, and neither its group, nor others, nor an
# access control list may write it. Otherwise it prints why and fails: a path whose owner, mode or
# access control list cannot be read (ls fails) is not taken for root's alone.
root_alone() (
  set -f
  p=$1
  line="$(LC_ALL=C ls -ldn -- "$p" 2>/dev/null)" || { say "$p: its owner, mode or access control list cannot be read, so it is not taken for root's alone"; exit 1; }
  # shellcheck disable=SC2086 # the fields of one ls line
  set -- $line
  if [ "$#" -lt 3 ] || [ "$3" != 0 ]; then say "$p can be changed by an account other than root"; exit 1; fi
  case "$1" in ?????w*|????????w*|??????????+*) say "$p can be changed by an account other than root"; exit 1 ;; esac
)
# userns_grantable <absolute binary path>: only root can change what runs at the path, as
# AppArmor resolves it: its directory exists, and the binary (when it is there) and every
# directory up to / belong to root alone. Otherwise it prints why and fails.
userns_grantable() {
  dir="$(dirname -- "$1")" base="$(basename -- "$1")"
  real="$(cd -P -- "$dir" 2>/dev/null && pwd -P)" || { say "$dir does not exist"; return 1; }
  [ "$real" = / ] && real=""
  file="$real/$base"
  if [ -L "$file" ]; then say "$file is a symbolic link"; return 1; fi
  if [ -e "$file" ] && ! why="$(root_alone "$file")"; then say "$why"; return 1; fi
  p="${real:-/}"
  while :; do
    why="$(root_alone "$p")" || { say "$why"; return 1; }
    [ "$p" = / ] && return 0
    p="$(dirname -- "$p")"
  done
}
# physical_binary <binary path>: the path with its directory resolved, as AppArmor sees it
# (unchanged when the directory does not exist yet).
physical_binary() {
  real="$(cd -P -- "$(dirname -- "$1")" 2>/dev/null && pwd -P)" || { printf '%s' "$1"; return; }
  [ "$real" = / ] && real=""
  printf '%s/%s' "$real" "$(basename -- "$1")"
}
apparmor_step() { # apparmor_step <absolute binary path> -> the one root command
  slug="$(apparmor_slug "$1")"
  printf "printf '%%s\\\\n' 'abi <abi/4.0>,' 'include <tunables/global>' 'profile olivares-engine-%s \"%s\" flags=(unconfined) {' '  userns,' '}' | sudo tee /etc/apparmor.d/%s >/dev/null && sudo apparmor_parser -r /etc/apparmor.d/%s\n" \
    "$slug" "$1" "$slug" "$slug"
}
# apparmor_step_for <binary path>: the step for a path a profile may name and root alone can
# change, or an error that says why there is none.
apparmor_step_for() {
  case "$1" in /*) ;; *) err "the binary path must be absolute: $1" ;; esac
  ! apparmor_unnamable "$1" || err "the binary path $1 holds a quote, a backslash, a pattern character (* ? [ ] { } ^) or a control character, which an AppArmor profile cannot name exactly; choose another --bindir"
  why="$(userns_grantable "$1")" || err "no AppArmor profile is offered for $1: $why, and any program written there would run with the user namespaces this host keeps from ordinary programs. Install the .deb, or install as root into a directory only root can write (such as /usr/local/bin)"
  apparmor_step "$(physical_binary "$1")"
}
userns_restricted() {
  [ "$(cat "$OLIVARES_SYSROOT/proc/sys/kernel/apparmor_restrict_unprivileged_userns" 2>/dev/null)" = 1 ] &&
    [ -d "$OLIVARES_SYSROOT/sys/kernel/security/apparmor" ]
}
userns_allowed() { # userns_allowed <binary path>: its profile is installed and, where this user may read the list, loaded
  slug="$(apparmor_slug "$1")"
  profile="$OLIVARES_SYSROOT/etc/apparmor.d/$slug"
  [ -f "$profile" ] && grep -Fq "profile olivares-engine-$slug \"$1\" flags=(unconfined) {" "$profile" &&
    grep -Fqx '  userns,' "$profile" || return 1
  # The list of loaded profiles is mode 0444, yet AppArmor refuses it to an ordinary user at
  # open (Ubuntu 24.04): only a list actually read can say the profile is not loaded.
  loaded="$(cat "$OLIVARES_SYSROOT/sys/kernel/security/apparmor/profiles" 2>/dev/null)" || return 0
  printf '%s\n' "$loaded" | grep -Fq "olivares-engine-$slug "
}
deb_installed() { # deb_installed: the .deb binary and its AppArmor userns profile are present
  [ -x "$OLIVARES_SYSROOT/usr/bin/olivares" ] &&
    [ -f "$OLIVARES_SYSROOT/etc/apparmor.d/usr.bin.olivares" ] &&
    grep -Fq 'profile olivares-engine /usr/bin/olivares flags=(unconfined) {' \
      "$OLIVARES_SYSROOT/etc/apparmor.d/usr.bin.olivares" &&
    grep -Fqx '  userns,' "$OLIVARES_SYSROOT/etc/apparmor.d/usr.bin.olivares"
}
# packaged_olivares: the package that owns /usr/bin/olivares, as "FORMAT NAME" (deb, rpm, apk or pacman; olivares or
# another edition's), or nothing. Every package manager on the host is asked, also those with no repository of ours.
packaged_olivares() {
  [ -e "$OLIVARES_SYSROOT/usr/bin/olivares" ] || return 0
  owner=""
  if have dpkg && owner="$(dpkg -S /usr/bin/olivares </dev/null 2>/dev/null | sed -n 's/^\([a-z0-9][a-z0-9.+-]*\)[:,].*/\1/p' | sed -n 1p)" && [ -n "$owner" ]; then
    printf 'deb %s' "$owner"
  elif have rpm && owner="$(rpm -q --qf '%{NAME}\n' -f /usr/bin/olivares </dev/null 2>/dev/null)" && [ -n "$owner" ]; then
    printf 'rpm %s' "$(printf '%s\n' "$owner" | sed -n 1p)"
  # apk answers NAME-VERSION, and -rN after it only where the package has a release number; ours has none.
  elif have apk && owner="$(apk info --who-owns /usr/bin/olivares </dev/null 2>/dev/null | sed -n 's/^.* is owned by \(.*\)-[0-9][^-]*\(-r[0-9][0-9]*\)\{0,1\}$/\1/p')" && [ -n "$owner" ]; then
    printf 'apk %s' "$owner"
  elif have pacman && owner="$(pacman -Qqo /usr/bin/olivares </dev/null 2>/dev/null)" && [ -n "$owner" ]; then
    printf 'pacman %s' "$owner"
  fi
}
# repository_configured FORMAT: an Olivares AI repository is set up for that package manager and is not turned off. An
# internal copy counts: its files keep our key or section name. So does our file that only root may read. dnf5 turns a
# repository off in a file of its own, which has the last word.
repository_configured() {
  case "$1" in
    deb) set -- "$OLIVARES_SYSROOT/etc/apt/sources.list" "$OLIVARES_SYSROOT"/etc/apt/sources.list.d/* ;;
    rpm) set -- "$OLIVARES_SYSROOT"/etc/yum.repos.d/* "$OLIVARES_SYSROOT"/etc/zypp/repos.d/* ;;
    apk) set -- "$OLIVARES_SYSROOT/etc/apk/repositories" "$OLIVARES_SYSROOT"/etc/apk/repositories.d/* ;;
    *) return 1 ;;
  esac
  override=""
  for source_file in "$OLIVARES_SYSROOT"/etc/dnf/repos.override.d/*.repo; do
    [ ! -r "$source_file" ] || override="$override$(cat "$source_file")
"
  done
  for source_file in "$@"; do
    [ -f "$source_file" ] || continue
    case "${source_file##*/}" in
      repositories|*.list) source_kind=line ;;
      *.sources) source_kind=stanza ;;
      *.repo) source_kind=section ;;
      *) continue ;;
    esac
    if [ ! -r "$source_file" ]; then
      case "${source_file##*/}" in *olivares*) return 0 ;; esac
      continue
    fi
    if printf '%s' "$override" | awk -v kind="$source_kind" -v repo="$PKG_REPO" '
      function finish() {
        if (overriding) { if (enabled != "") override[section] = enabled }
        else if (ours) {
          if (kind == "section" && section in override) enabled = override[section]
          if (enabled != "off") found = 1
        }
        ours = 0; enabled = ""
      }
      FNR == 1 { finish(); section = ""; overriding = own }
      /^[ \t]*[#;]/ { next }
      kind == "line" || (kind == "stanza" && /^[ \t]*$/) || ((kind == "section" || overriding) && /^[ \t]*\[/) { finish() }
      {
        if (index($0, "olivares") || index($0, repo)) ours = 1
        setting = tolower($0); gsub(/[ \t]/, "", setting)
        if (setting ~ /^\[.*\]$/) section = setting
        if (setting ~ /^enabled[:=]/) enabled = (setting ~ /[:=](0|no|false|off)$/) ? "off" : "on"
      }
      END { finish(); exit !found }' own=1 - own=0 "$source_file"; then
      return 0
    fi
  done
  return 1
}
# administrator_command: administrator_prefix, or the one this host has. For printed commands.
administrator_command() {
  administrator_prefix
  [ -z "$(administrator_prefix)" ] && [ "$(id -u)" -ne 0 ] || return 0
  have sudo && { printf 'sudo '; return 0; }
  have doas && printf 'doas '
  return 0
}
# how_to_update FORMAT NAME OTHER: the command that updates that package here. With no repository of ours configured,
# this installer adds it where it can (not beside OTHER, an installation from the archive), and elsewhere the new files
# are installed.
how_to_update() {
  as_root="$(administrator_command)"
  run_it=run
  [ -n "$as_root" ] || [ "$(id -u)" -eq 0 ] || run_it="run as root"
  from_files=""
  case "$1" in
    deb)
      from_repository="${as_root}apt update && ${as_root}apt install -y $2"
      from_files="${as_root}apt install ./olivares_<version>_linux_$arch.deb" ;;
    rpm)
      rpm_files="./olivares-selinux_<version>_linux_noarch.rpm ./olivares_<version>_linux_$arch.rpm"
      if [ "$pkg_manager" = zypper ]; then
        from_repository="${as_root}zypper refresh && ${as_root}zypper update -y $2"
        from_files="${as_root}zypper install --allow-unsigned-rpm $rpm_files"
      else
        rpm_tool=dnf
        have dnf || rpm_tool=yum
        from_repository="${as_root}$rpm_tool upgrade -y $2"
        from_files="${as_root}$rpm_tool install $rpm_files"
      fi ;;
    apk)
      from_repository="${as_root}apk update && ${as_root}apk add --upgrade $2"
      from_files="${as_root}apk add --allow-untrusted ./olivares_<version>_linux_$arch.apk" ;;
    pacman)
      from_repository=""
      from_files="${as_root}pacman -U ./olivares_<version>_linux_$arch.pkg.tar.zst" ;;
  esac
  if repository_configured "$1"; then
    say "To update it, $run_it:"
    say "  $from_repository"
  elif [ "$2" != olivares ]; then
    say "Update $2 from the place it was installed from."
  elif [ -z "$3" ] && [ -n "$pkg_manager" ] && qualified_package_system; then
    say "No Olivares AI package repository is configured here. To add it and update the package, $run_it:"
    say "  curl -fsSL https://olivares.ai/olivares/install.sh | ${as_root}sh"
  else
    say "No Olivares AI package repository is configured here. Download and verify the new version (https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install), then $run_it:"
    say "  $from_files"
  fi
}

# A release version is already its tag. Never normalize an invalid input.
release_tag() {
  case "$1" in ''|*[!0-9.]*) err "invalid release version: $1" ;; esac
  printf '%s\n' "$1" | grep -Eq '^(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' || err "invalid release version: $1"
  printf '%s' "$1"
}
usage() {
  cat <<'EOF'
Usage: olivares-install-<version>.sh [--method auto|package|binary]
       [--version MAJOR.MINOR.PATCH] [--bindir DIR]
       [--user|--system] [--init auto|systemd|openrc|launchd]
       [--data-dir PATH] [--config PATH] [--start] [--install-cosign] [--dry-run]
       olivares-install-<version>.sh --uninstall (--plan|--preserve|--purge)
       [--data-dir PATH] [--bindir DIR] [--yes]
       olivares-install-<version>.sh --apparmor-step PATH

The tracked source adapts to the host automatically (--method auto, the default):
- On a qualified Linux host as root (uid 0) with a supported package manager
  (apt, dnf, yum, zypper or apk) and no prior non-package install or binary-only/version-pin
  flags, it verifies the pinned repository signing key, writes a fixed local
  repository configuration for https://packages.olivares.ai, and installs the native
  package with its service definition and SELinux/AppArmor confinement.
- On macOS, other Linux distributions, prior non-package installs, unprivileged
  installs, pinned releases, or explicit --bindir/--user/--system/--method binary
  installs, it verifies the release archive with cosign and installs the static binary.
- Where a package already installed Olivares AI (a .deb, .rpm, .apk or pacman package), it does not
  put a second program beside it: it updates the package where it can, and otherwise stops with
  exit status 1 and prints the command that updates it. --bindir, --method, --user and --system
  go on, with a warning.

The release asset is pinned to its embedded version and uses the verified
archive path by default (pass --method package as root to install the latest
signed native package instead). cosign verifies every archive download and is
never bypassed: cosign on PATH is used; otherwise a pinned copy is fetched into
a temporary directory, checked against the SHA-256 embedded in this script, and
removed afterwards (--install-cosign keeps it in the install directory;
OLIVARES_COSIGN=/path/to/cosign uses your own). Service installation for archive
installs is opt-in; --start requires --user or --system and runs only after
configuration validation.

sudo runs only after a yes at the terminal, in one case: the next paragraph. With
no terminal, with CI=1 or with OLIVARES_NONINTERACTIVE=1 the installer asks
nothing, never runs sudo, prints the command and exits 1.

On a Linux host whose AppArmor restricts unprivileged user namespaces (Ubuntu
24.04 and later), the server cannot confine a session, so it cannot start one,
unless an AppArmor profile lets its binary create them. Running this installer as
root installs the .deb automatically with its AppArmor profile. Run without root, it
shows the command that installs the .deb and asks whether to run it with sudo. With
flags that choose the binary or a version it asks nothing: it stops before installing
and prints the one next step, which is that command or, for a --bindir only root can
change (such as /usr/local/bin), the root command that installs a profile for its
path. A path an ordinary account can write is never offered a profile.
--apparmor-step PATH prints that command for the binary at PATH.
EOF
}

main() {
requested="${OLIVARES_VERSION:-}"
requested_bindir="${OLIVARES_BINDIR:-}"
bindir="$requested_bindir"
install_method="${OLIVARES_INSTALL_METHOD:-auto}"
cosign_bin="${OLIVARES_COSIGN:-}"
cosign_temporary=0
exedir=""
install_cosign=0
dry_run=0
service_mode=""
service_init=auto
service_data_dir=""
service_config=""
service_start=0
uninstall=0
uninstall_action=""
uninstall_yes=0
uninstall_version_arg=0
uninstall_method_arg=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --method) [ "$#" -ge 2 ] || err "--method needs a value"; install_method="$2"; uninstall_method_arg=1; shift 2 ;;
    --version) [ "$#" -ge 2 ] || err "--version needs a value"; requested="$2"; uninstall_version_arg=1; shift 2 ;;
    --bindir) [ "$#" -ge 2 ] || err "--bindir needs a value"; bindir="$2"; requested_bindir="$2"; shift 2 ;;
    --user) [ -z "$service_mode" ] || err "choose exactly one of --user or --system"; service_mode=user; shift ;;
    --system) [ -z "$service_mode" ] || err "choose exactly one of --user or --system"; service_mode=system; shift ;;
    --init) [ "$#" -ge 2 ] || err "--init needs a value"; service_init="$2"; shift 2 ;;
    --data-dir) [ "$#" -ge 2 ] || err "--data-dir needs a value"; service_data_dir="$2"; shift 2 ;;
    --config) [ "$#" -ge 2 ] || err "--config needs a value"; service_config="$2"; shift 2 ;;
    --start) service_start=1; shift ;;
    --install-cosign) install_cosign=1; shift ;;
    --dry-run) dry_run=1; shift ;;
    --uninstall) uninstall=1; shift ;;
    --plan) [ -z "$uninstall_action" ] || err "choose exactly one uninstall action"; uninstall_action=plan; shift ;;
    --preserve) [ -z "$uninstall_action" ] || err "choose exactly one uninstall action"; uninstall_action=preserve; shift ;;
    --purge) [ -z "$uninstall_action" ] || err "choose exactly one uninstall action"; uninstall_action=purge; shift ;;
    --yes|-y) uninstall_yes=1; shift ;;
    --apparmor-step) [ "$#" -eq 2 ] || err "--apparmor-step takes one absolute binary path and nothing else"; apparmor_step_for "$2"; exit 0 ;;
    -h|--help) usage; exit 0 ;;
    *) err "unknown argument: $1" ;;
  esac
done
if [ "$uninstall" -eq 1 ]; then
  [ -n "$uninstall_action" ] || err "--uninstall requires exactly one of --plan, --preserve or --purge"
  [ -z "$service_mode$service_config" ] && [ "$service_init" = auto ] && [ "$service_start" -eq 0 ] &&
    [ "$dry_run" -eq 0 ] && [ "$uninstall_version_arg" -eq 0 ] && [ "$uninstall_method_arg" -eq 0 ] && [ "$install_cosign" -eq 0 ] ||
    err "--uninstall accepts only its action, --data-dir, --bindir and --yes"
  [ "$uninstall_yes" -eq 0 ] || [ "$uninstall_action" = purge ] || err "--yes is valid only with --uninstall --purge"
  if [ -n "$bindir" ]; then
    case "$bindir" in /*) ;; *) err "--bindir must be an absolute path: $bindir" ;; esac
    installed="$bindir/olivares"
  elif installed="$(command -v olivares 2>/dev/null)" && [ -n "$installed" ]; then
    :
  elif [ -x /usr/local/bin/olivares ]; then installed=/usr/local/bin/olivares
  elif [ -n "${HOME:-}" ] && [ -x "$HOME/.local/bin/olivares" ]; then installed="$HOME/.local/bin/olivares"
  elif [ -x /usr/bin/olivares ]; then installed=/usr/bin/olivares
  else err "cannot find an installed olivares binary; pass --bindir"
  fi
  case "$installed" in /*) ;; *) err "installed binary path is not absolute: $installed" ;; esac
  [ -x "$installed" ] || err "installed binary is not executable: $installed"
  set -- "$installed" uninstall "--$uninstall_action"
  [ -z "$service_data_dir" ] || set -- "$@" --data-dir "$service_data_dir"
  [ "$uninstall_yes" -eq 0 ] || set -- "$@" --yes
  exec "$@"
fi
[ -z "$uninstall_action" ] && [ "$uninstall_yes" -eq 0 ] || err "--plan/--preserve/--purge/--yes require --uninstall"
case "$install_method" in
  auto|package|binary) ;;
  *) err "unsupported --method: $install_method (auto, package or binary)" ;;
esac
[ "$service_start" -eq 0 ] || [ -n "$service_mode" ] || err "--start requires --user or --system"
if [ -z "$service_mode" ] &&
  { [ "$service_init" != auto ] || [ -n "$service_data_dir" ] || [ -n "$service_config" ]; }; then
  err "--init, --data-dir and --config require --user or --system"
fi
if [ "$dry_run" -eq 0 ] && [ "$service_mode" = system ] && [ "$(id -u)" -ne 0 ]; then
  err "--system requires an explicitly privileged process; run this installer as root"
fi

case "$EMBEDDED_VERSION" in
  SNAPSHOT) err "snapshot installers are not installable; use a tagged release asset" ;;
  @*) pinned="" ;;
  *) pinned="$(release_tag "$EMBEDDED_VERSION")" ;;
esac
if [ -n "$pinned" ]; then
  if [ -n "$requested" ] && [ "$requested" != "$pinned" ]; then
    err "this installer is pinned to $pinned, not $requested"
  fi
  tag="$pinned"
else
  tag="$requested"
  [ -z "$tag" ] || tag="$(release_tag "$tag")"
fi

  dl() { # dl <url> <destination>
    if have curl; then curl -fsSL "$1" -o "$2"
    elif have wget; then wget -qO "$2" "$1"
    else err "curl or wget is required"; fi
  }
  dl_https() { # dl_https <https-url> <destination>
    case "$1" in
      https://*) ;;
      *) err "refusing non-HTTPS package repository URL: $1" ;;
    esac
    if have curl; then
      curl --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL "$1" -o "$2"
    elif have wget; then
      if wget --help 2>&1 | grep -Fq -- '--secure-protocol'; then
        wget --secure-protocol=TLSv1_2 -qO "$2" "$1"
      else
        wget -qO "$2" "$1"
      fi
    else
      err "curl or wget is required"
    fi
  }
  dl_stdout() { # dl_stdout <url>
    if have curl; then curl -fsSL "$1"
    elif have wget; then wget -qO- "$1"
    else err "curl or wget is required"; fi
  }
  detect_pkg_manager() { # detect_pkg_manager -> apt|dnf|yum|zypper|apk when a signed packages.olivares.ai repo exists
    [ "$os" = linux ] || return 1
    if have apt-get && have dpkg && [ -d "$OLIVARES_SYSROOT/etc/apt" ]; then
      printf 'apt'
    elif have dnf && have rpm && ! have zypper && [ -d "$OLIVARES_SYSROOT/etc/yum.repos.d" ]; then
      printf 'dnf'
    elif have yum && have rpm && ! have zypper && [ -d "$OLIVARES_SYSROOT/etc/yum.repos.d" ]; then
      printf 'yum'
    # Only on openSUSE and SUSE: Fedora has a zypper package too, which is not what installs the system's packages.
    elif have zypper && have rpm && [ -d "$OLIVARES_SYSROOT/etc/zypp/repos.d" ] &&
      grep -Eqs '^ID(_LIKE)?=.*suse' "$OLIVARES_SYSROOT/etc/os-release" "$OLIVARES_SYSROOT/usr/lib/os-release"; then
      printf 'zypper'
    elif have apk && [ -d "$OLIVARES_SYSROOT/etc/apk" ]; then
      printf 'apk'
    else
      return 1
    fi
  }
  # qualified_package_system: return 0 when /etc/os-release matches a system whose
  # native package route is qualified for automatic selection in --method auto: those
  # of packaging/supported-systems.json, and Alpine. scripts/test-release-installer.sh
  # fails when the two lists differ.
  qualified_package_system() {
    [ ! -e "$OLIVARES_SYSROOT/run/ostree-booted" ] || return 1
    osrel=""
    if [ -r "$OLIVARES_SYSROOT/etc/os-release" ]; then
      osrel="$OLIVARES_SYSROOT/etc/os-release"
    elif [ -r "$OLIVARES_SYSROOT/usr/lib/os-release" ]; then
      osrel="$OLIVARES_SYSROOT/usr/lib/os-release"
    else
      return 1
    fi
    os_id="$(sed -n 's/^ID=//p' "$osrel" | sed -n '1p' | tr -d "\"'" | tr '[:upper:]' '[:lower:]')"
    os_ver="$(sed -n 's/^VERSION_ID=//p' "$osrel" | sed -n '1p' | tr -d "\"'")"
    case "$os_id:$os_ver" in
      debian:12|debian:12.*|debian:13|debian:13.*) return 0 ;;
      ubuntu:24.04|ubuntu:26.04) return 0 ;;
      almalinux:10|almalinux:10.*|rhel:10|rhel:10.*|rocky:10|rocky:10.*) return 0 ;;
      fedora:44|fedora:45) return 0 ;;
      opensuse-leap:16.0) return 0 ;;
      alpine:*) return 0 ;;
      *) return 1 ;;
    esac
  }
  # is_devnull_link <path>: return 0 when <path> is a symbolic link targeting /dev/null (masked unit).
  is_devnull_link() {
    [ -L "$1" ] || return 1
    if have readlink; then
      [ "$(readlink "$1" 2>/dev/null || true)" = /dev/null ]
    else
      LC_ALL=C ls -ld -- "$1" 2>/dev/null | grep -Fq ' -> /dev/null'
    fi
  }
  # pkg_owns_path <path>: return 0 when the detected native package manager owns <path>
  # (resolving directory symlinks such as usr-merge /bin -> /usr/bin via physical_binary).
  pkg_owns_path() {
    raw="$1"
    real="$(physical_binary "$raw")"
    if [ -n "$OLIVARES_SYSROOT" ]; then
      case "$raw" in "$OLIVARES_SYSROOT"/*) raw="${raw#"$OLIVARES_SYSROOT"}" ;; esac
      case "$real" in "$OLIVARES_SYSROOT"/*) real="${real#"$OLIVARES_SYSROOT"}" ;; esac
    fi
    case "$pkg_manager" in
      apt)
        dpkg -S "$real" </dev/null >/dev/null 2>&1 ||
          { [ "$raw" != "$real" ] && dpkg -S "$raw" </dev/null >/dev/null 2>&1; }
        ;;
      dnf|yum|zypper)
        rpm -qf "$real" </dev/null >/dev/null 2>&1 ||
          { [ "$raw" != "$real" ] && rpm -qf "$raw" </dev/null >/dev/null 2>&1; }
        ;;
      apk)
        apk info --who-owns "$real" </dev/null >/dev/null 2>&1 ||
          { [ "$raw" != "$real" ] && apk info --who-owns "$raw" </dev/null >/dev/null 2>&1; }
        ;;
      *)
        return 1
        ;;
    esac
  }
  # existing_archive_install: print the conflicting path and return 0 when a
  # non-package (archive/adapter) installation is present that a native package
  # would conflict with or be shadowed by.
  existing_archive_install() {
    if [ -e "$OLIVARES_SYSROOT/usr/local/bin/olivares" ] || [ -L "$OLIVARES_SYSROOT/usr/local/bin/olivares" ]; then
      if ! pkg_owns_path "$OLIVARES_SYSROOT/usr/local/bin/olivares"; then
        printf '%s' /usr/local/bin/olivares
        return 0
      fi
    fi
    if [ -e "$OLIVARES_SYSROOT/usr/bin/olivares" ] || [ -L "$OLIVARES_SYSROOT/usr/bin/olivares" ]; then
      if ! pkg_owns_path "$OLIVARES_SYSROOT/usr/bin/olivares"; then
        printf '%s' /usr/bin/olivares
        return 0
      fi
    fi
    etc_unit="$OLIVARES_SYSROOT/etc/systemd/system/olivares.service"
    if { [ -e "$etc_unit" ] || [ -L "$etc_unit" ]; } && ! is_devnull_link "$etc_unit"; then
      has_pkg_unit=0
      if [ -f "$OLIVARES_SYSROOT/usr/lib/systemd/system/olivares.service" ] ||
        [ -f "$OLIVARES_SYSROOT/lib/systemd/system/olivares.service" ] ||
        { [ -e "$OLIVARES_SYSROOT/usr/bin/olivares" ] && pkg_owns_path "$OLIVARES_SYSROOT/usr/bin/olivares"; }; then
        has_pkg_unit=1
      fi
      if [ "$has_pkg_unit" -eq 0 ]; then
        printf '%s' /etc/systemd/system/olivares.service
        return 0
      fi
      unit_exec="$(sed -n 's/^[[:space:]]*ExecStart=[[:space:]]*[-+@:!]*[[:space:]]*\([^[:space:]].*\)$/\1/p' "$etc_unit" 2>/dev/null | tail -n 1)"
      case "$unit_exec" in
        \"*) unit_exec="${unit_exec#\"}"; unit_exec="${unit_exec%%\"*}" ;;
        \'*) unit_exec="${unit_exec#\'}"; unit_exec="${unit_exec%%\'*}" ;;
        *) unit_exec="${unit_exec%%[[:space:]]*}" ;;
      esac
      if [ -n "$unit_exec" ]; then
        unit_exec_real="$(physical_binary "$OLIVARES_SYSROOT$unit_exec")"
        if [ -n "$OLIVARES_SYSROOT" ]; then
          case "$unit_exec_real" in "$OLIVARES_SYSROOT"/*) unit_exec_real="${unit_exec_real#"$OLIVARES_SYSROOT"}" ;; esac
        fi
        if [ "$unit_exec_real" != /usr/bin/olivares ] && ! pkg_owns_path "$OLIVARES_SYSROOT$unit_exec"; then
          printf '%s' /etc/systemd/system/olivares.service
          return 0
        fi
      fi
    fi
    if [ "$pkg_manager" = apk ] && { [ -e "$OLIVARES_SYSROOT/etc/init.d/olivares" ] || [ -L "$OLIVARES_SYSROOT/etc/init.d/olivares" ]; }; then
      if ! apk info -e olivares </dev/null >/dev/null 2>&1 && ! pkg_owns_path "$OLIVARES_SYSROOT/etc/init.d/olivares"; then
        printf '%s' /etc/init.d/olivares
        return 0
      fi
    fi
    if [ -z "$OLIVARES_SYSROOT" ]; then
      found_bin="$(command -v olivares 2>/dev/null || true)"
      if [ -n "$found_bin" ]; then
        found_real="$(physical_binary "$found_bin")"
        if [ "$found_real" != /usr/bin/olivares ] && ! pkg_owns_path "$found_bin"; then
          printf '%s' "$found_bin"
          return 0
        fi
      fi
    fi
    return 1
  }
  verify_pgp_key() { # verify_pgp_key <armored-key-file>
    grep -Fq -- '-----BEGIN PGP PUBLIC KEY BLOCK-----' "$1" &&
      grep -Fq -- '-----END PGP PUBLIC KEY BLOCK-----' "$1" ||
      err "downloaded OpenPGP repository key is malformed"
    want_asc="$(repo_asc_digest)"
    got_asc="$(sha256_of "$1")"
    [ "$want_asc" = "$got_asc" ] ||
      err "downloaded OpenPGP repository key does not match its pinned SHA-256 (pinned $want_asc, obtained $got_asc)"
    if have gpg; then
      gpg_out="$(gpg --batch --show-keys --with-colons "$1" </dev/null 2>/dev/null)" ||
        err "gpg could not parse the downloaded OpenPGP repository key"
      printf '%s\n' "$gpg_out" | awk -F: -v want="$REPO_KEY_FINGERPRINT" '
        $1 == "pub" { pubs++ }
        $1 == "sub" { subs++ }
        $1 == "fpr" { fprs++; if (toupper($10) != want) bad++ }
        END { exit !(pubs == 1 && subs == 0 && fprs == 1 && bad == 0) }
      ' || err "downloaded OpenPGP repository key failed fingerprint check (expected single key $REPO_KEY_FINGERPRINT)"
    elif have sq; then
      sq_out="$(sq inspect "$1" </dev/null 2>/dev/null)" ||
        err "sq could not parse the downloaded OpenPGP repository key"
      printf '%s\n' "$sq_out" | awk -v want="$REPO_KEY_FINGERPRINT" '
        /Fingerprint:/ {
          fprs++
          if (index(toupper($0), want) == 0) bad++
        }
        END { exit !(fprs == 1 && bad == 0) }
      ' || err "downloaded OpenPGP repository key failed fingerprint check (expected single key $REPO_KEY_FINGERPRINT)"
    fi
  }
  check_package_repo() {
    case "$PKG_REPO" in
      https://*[!A-Za-z0-9._:/~-]*) err "OLIVARES_PACKAGE_REPO_URL contains an unsafe character: $PKG_REPO" ;;
      https://?*) ;;
      *) err "OLIVARES_PACKAGE_REPO_URL must use https://: $PKG_REPO" ;;
    esac
  }
  install_native_package() {
    check_package_repo
    say "Olivares AI universal installer plan"
    say "  method: package ($pkg_manager)"
    say "  platform: $os/$arch"
    say "  repository: $PKG_REPO"
    if [ "$pkg_manager" = apk ]; then
      say "  trust: signed APK repository (pinned RSA public key SHA-256 $(apk_pub_digest))"
    else
      say "  trust: signed $pkg_manager repository (pinned OpenPGP key SHA-256 $(repo_asc_digest); fingerprint $REPO_KEY_FINGERPRINT; local template)"
    fi
    if [ "$(id -u)" -eq 0 ]; then
      say "  privilege: root (this process); sudo is never invoked"
    else
      say "  privilege: non-root (dry-run only; root is required to install; sudo is never invoked)"
    fi
    if [ "$dry_run" -eq 1 ]; then
      say "  action: dry-run; no downloads or filesystem changes"
      exit 0
    fi

    have install || err "the POSIX install utility is required"
    tmp="$(mktemp -d "${TMPDIR:-/tmp}/olivares-install.XXXXXX")"
    cleanup_native_package() { rm -rf "$tmp"; }
    trap cleanup_native_package EXIT HUP INT TERM

    case "$pkg_manager" in
      apt)
        if [ ! -f "$OLIVARES_SYSROOT/etc/ssl/certs/ca-certificates.crt" ] || { ! have curl && ! have wget; }; then
          say "==> ensuring ca-certificates and curl are installed"
          DEBIAN_FRONTEND=noninteractive apt-get update -qq </dev/null
          DEBIAN_FRONTEND=noninteractive apt-get install -y -qq ca-certificates curl </dev/null
        fi
        say "==> configuring signed APT repository ($PKG_REPO/stable/apt)"
        dl_https "$PKG_REPO/olivares-packages.asc" "$tmp/olivares-packages.asc"
        verify_pgp_key "$tmp/olivares-packages.asc"
        mkdir -p "$OLIVARES_SYSROOT/etc/apt/keyrings" "$OLIVARES_SYSROOT/etc/apt/sources.list.d"
        install -m 0644 "$tmp/olivares-packages.asc" \
          "$OLIVARES_SYSROOT/etc/apt/keyrings/olivares-package-repository.asc"
        cat >"$tmp/olivares.sources" <<EOF
Types: deb
URIs: $PKG_REPO/stable/apt
Suites: stable
Components: main
Signed-By: /etc/apt/keyrings/olivares-package-repository.asc
EOF
        install -m 0644 "$tmp/olivares.sources" "$OLIVARES_SYSROOT/etc/apt/sources.list.d/olivares.sources"
        say "==> installing olivares via apt-get"
        DEBIAN_FRONTEND=noninteractive apt-get update -qq </dev/null
        DEBIAN_FRONTEND=noninteractive apt-get install -y \
          -o Dpkg::Options::=--force-confdef \
          -o Dpkg::Options::=--force-confold \
          olivares </dev/null
        if [ -d "$OLIVARES_SYSROOT/run/systemd/system" ] && have systemctl; then
          if ! systemctl is-enabled olivares </dev/null 2>/dev/null | grep -Fqx masked; then
            systemctl is-active --quiet olivares </dev/null || systemctl enable --now olivares </dev/null
          fi
        fi
        ;;
      dnf|yum|zypper)
        repos_d=/etc/yum.repos.d
        [ "$pkg_manager" != zypper ] || repos_d=/etc/zypp/repos.d
        say "==> configuring signed RPM repository ($PKG_REPO/stable/rpm/\$basearch)"
        dl_https "$PKG_REPO/olivares-packages.asc" "$tmp/olivares-packages.asc"
        verify_pgp_key "$tmp/olivares-packages.asc"
        mkdir -p "$OLIVARES_SYSROOT/etc/pki/rpm-gpg" "$OLIVARES_SYSROOT$repos_d"
        install -m 0644 "$tmp/olivares-packages.asc" \
          "$OLIVARES_SYSROOT/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository"
        # dnf gives rpm this key when it installs a package of ours from the repository, and not where the newest one is
        # already installed from a file. An unattended update accepts no new key, so it would refuse the next release.
        # zypper accepts none either without an answer at the terminal, so there the import has to work.
        if ! rpm --import "$OLIVARES_SYSROOT/etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository" </dev/null; then
          import_key="rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository"
          [ "$pkg_manager" != zypper ] ||
            err "nothing was installed: rpm did not import the key of the Olivares AI packages, and zypper refuses them without it. Run as root: $import_key, then run this installer again"
          printf '%s\n' "warning: rpm did not import the key of the Olivares AI packages, so automatic updates may refuse the next release. Run as root: $import_key" >&2
        fi
        cat >"$tmp/olivares.repo" <<EOF
[olivares]
name=Olivares AI
baseurl=$PKG_REPO/stable/rpm/\$basearch
enabled=1
gpgcheck=1
pkg_gpgcheck=1
repo_gpgcheck=1
gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-olivares-package-repository
metadata_expire=0
type=rpm-md
EOF
        if [ "$pkg_manager" = zypper ]; then
          # What metadata_expire=0 is to dnf: without it zypper looks for a new release only after `zypper refresh`.
          printf 'autorefresh=1\n' >>"$tmp/olivares.repo"
        fi
        install -m 0644 "$tmp/olivares.repo" "$OLIVARES_SYSROOT$repos_d/olivares.repo"
        [ "$pkg_manager" != zypper ] || zypper --non-interactive refresh olivares </dev/null
        say "==> installing olivares via $pkg_manager"
        # The package needs olivares-selinux where the targeted policy is. Each policy package rebuilds the
        # whole policy, and dnf shows what a package prints only when that has ended.
        ! rpm -q selinux-policy-targeted </dev/null >/dev/null 2>&1 ||
          say "This system has SELinux: this step prepares its policy and can take a few minutes. Do not interrupt it."
        if [ "$pkg_manager" = zypper ]; then
          # It installs the package or updates it. zypper(8): a status above 100 comes with a finished install, but 104
          # (not found) and 105 (a signal). 106 is a repository of the system that it skipped, and it says which.
          zypper_status=0
          zypper --non-interactive install olivares </dev/null || zypper_status=$?
          case "$zypper_status" in
            0|102|103|106) ;;
            107) printf '%s\n' "warning: the packages are installed, but the script of one of them failed: see the lines of zypper above, or /var/log/zypp/history. Then check this server: $(administrator_prefix)/usr/bin/olivares doctor --data-dir /var/lib/olivares" >&2 ;;
            *) exit "$zypper_status" ;;
          esac
        elif rpm -q olivares </dev/null >/dev/null 2>&1; then
          "$pkg_manager" upgrade -y olivares </dev/null
        else
          "$pkg_manager" install -y olivares </dev/null
        fi
        if [ -d "$OLIVARES_SYSROOT/run/systemd/system" ] && have systemctl; then
          if ! systemctl is-enabled olivares </dev/null 2>/dev/null | grep -Fqx masked; then
            systemctl is-active --quiet olivares </dev/null || systemctl enable --now olivares </dev/null
          fi
        fi
        ;;
      apk)
        if [ ! -f "$OLIVARES_SYSROOT/etc/ssl/certs/ca-certificates.crt" ] || { ! have curl && ! have wget; }; then
          say "==> ensuring ca-certificates and curl are installed"
          apk add --no-cache ca-certificates curl </dev/null
        fi
        say "==> configuring signed APK repository ($PKG_REPO/stable/apk)"
        dl_https "$PKG_REPO/olivares-packages-apk.rsa.pub" "$tmp/olivares-packages-apk.rsa.pub"
        want_apk_key="$(apk_pub_digest)"
        got_apk_key="$(sha256_of "$tmp/olivares-packages-apk.rsa.pub")"
        [ "$want_apk_key" = "$got_apk_key" ] ||
          err "downloaded APK repository key does not match its pinned SHA-256 (pinned $want_apk_key, obtained $got_apk_key)"
        mkdir -p "$OLIVARES_SYSROOT/etc/apk/keys"
        install -m 0644 "$tmp/olivares-packages-apk.rsa.pub" \
          "$OLIVARES_SYSROOT/etc/apk/keys/olivares-packages-apk.rsa.pub"
        apk_repo_line="$PKG_REPO/stable/apk"
        if [ ! -f "$OLIVARES_SYSROOT/etc/apk/repositories" ] ||
          ! grep -Fqx -- "$apk_repo_line" "$OLIVARES_SYSROOT/etc/apk/repositories"; then
          [ ! -s "$OLIVARES_SYSROOT/etc/apk/repositories" ] ||
            [ -z "$(tail -c 1 "$OLIVARES_SYSROOT/etc/apk/repositories" 2>/dev/null)" ] ||
            printf '\n' >>"$OLIVARES_SYSROOT/etc/apk/repositories"
          printf '%s\n' "$apk_repo_line" >>"$OLIVARES_SYSROOT/etc/apk/repositories"
        fi
        say "==> installing olivares via apk"
        apk update </dev/null
        apk add --upgrade olivares </dev/null
        if [ -d "$OLIVARES_SYSROOT/run/openrc" ] && have rc-update && have rc-service; then
          rc-update add olivares default </dev/null >/dev/null 2>&1 || true
          if ! rc-service olivares status </dev/null >/dev/null 2>&1; then
            rc-service olivares start </dev/null
          fi
        fi
        ;;
      *)
        err "unsupported package manager: $pkg_manager"
        ;;
    esac

    installed_bin="$OLIVARES_SYSROOT/usr/bin/olivares"
    if [ -x "$installed_bin" ]; then
      say "==> installed package binary: /usr/bin/olivares"
      "$installed_bin" version </dev/null || err "the installed binary did not report its version"
    fi
    if [ "$pkg_manager" = apk ] && [ ! -d "$OLIVARES_SYSROOT/run/openrc" ]; then
      if [ -n "${SUDO_USER:-}" ]; then
        say "Next: sudo rc-update add olivares default && sudo rc-service olivares start"
      elif [ -n "${DOAS_USER:-}" ]; then
        say "Next: doas rc-update add olivares default && doas rc-service olivares start"
      else
        say "Next: rc-update add olivares default && rc-service olivares start"
      fi
    else
      next_elevate="$(administrator_prefix)"
      if { have systemctl && systemctl is-active --quiet olivares </dev/null; } ||
        { [ "$pkg_manager" = apk ] && have rc-service && rc-service olivares status </dev/null >/dev/null 2>&1; }; then
        server_next_steps "$next_elevate" /usr/bin/olivares /var/lib/olivares /var/lib/olivares
      else
        say "Next: ${next_elevate}/usr/bin/olivares doctor --data-dir /var/lib/olivares"
      fi
    fi
    exit 0
  }
  resolve_latest_tag() { # resolve_latest_tag <url> -> tag from /releases/tag/<tag> redirect
    latest_url="$1"
    effective=""
    if have curl; then
      effective="$(curl -fsSLI --max-redirs 5 -o /dev/null -w '%{url_effective}' "$latest_url" 2>/dev/null || true)"
    elif have wget; then
      effective="$(wget -S --spider "$latest_url" 2>&1 | tr -d '\r' |
        sed -n \
          -e 's/^[[:space:]]*[Ll][Oo][Cc][Aa][Tt][Ii][Oo][Nn]:[[:space:]]*\([^[:space:]]*\).*/\1/p' \
          -e 's/^[[:space:]]*HTTP response 200[[:space:]]*\[\([^]]*\)\].*/\1/p' |
        tail -n 1 || true)"
    else
      err "curl or wget is required"
    fi
    effective="${effective%%\?*}"
    effective="${effective%%#*}"
    effective="${effective%/}"
    case "$effective" in
      */releases/tag/*) printf '%s' "${effective##*/releases/tag/}" ;;
      *) return 1 ;;
    esac
  }
  sha256_of() { # sha256_of <file> -> lowercase hex digest
    if have sha256sum; then sha256sum "$1" | awk '{print tolower($1)}'
    elif have shasum; then shasum -a 256 "$1" | awk '{print tolower($1)}'
    elif have openssl; then openssl dgst -sha256 "$1" | awk '{print tolower($NF)}'
    else err "sha256sum, shasum or openssl is required"; fi
  }
  # root_words: what root runs to install the signed package on this host. package_command shows
  # these words and ask_for_the_package runs them, so both are always the same. No word needs
  # quoting: check_package_repo has refused every other character in the repository address.
  root_words() {
    [ -z "${OLIVARES_PACKAGE_REPO_URL:-}" ] || printf 'OLIVARES_PACKAGE_REPO_URL=%s ' "$PKG_REPO"
    printf 'sh'
    qualified_package_system || printf ' -s -- --method package'
  }
  # package_command: the one command that installs the signed package on this host. It is written
  # with sudo unless this process is root itself or the host has no sudo.
  package_command() {
    printf 'curl -fsSL %s | ' "$INSTALLER_URL"
    if [ -n "${SUDO_USER:-}" ] || { [ "$(id -u)" -ne 0 ] && have sudo; }; then
      printf 'sudo '
    fi
    root_words
  }
  # removal_command <path>: the one command that removes an earlier non-package install and keeps
  # its data. An install with a service has a manifest, and --uninstall --preserve reads it; a
  # binary alone has none. sudo is written only for what this account cannot change itself, and
  # never to run a program an ordinary account can write.
  removal_command() {
    if [ -e "$OLIVARES_SYSROOT/etc/systemd/system/olivares.service" ] || [ -e "$OLIVARES_SYSROOT/etc/init.d/olivares" ]; then
      printf 'curl -fsSL %s | %ssh -s -- --uninstall --preserve' "$INSTALLER_URL" "$(administrator_command)"
    elif [ -n "${HOME:-}" ] && [ -e "$HOME/.config/systemd/user/olivares.service" ]; then
      printf 'curl -fsSL %s | sh -s -- --uninstall --preserve --bindir %s' "$INSTALLER_URL" "$(shell_quote "$(dirname -- "$1")")"
    elif [ -w "$OLIVARES_SYSROOT$(dirname -- "$1")" ]; then
      printf 'rm -- %s' "$(shell_quote "$1")"
    else
      printf 'sudo rm -- %s' "$(shell_quote "$1")"
    fi
  }
  # terminal_present: a person can be asked. A pipe (curl | sh) has the script on stdin, so the
  # question and the answer go through /dev/tty.
  terminal_present() {
    case "${CI:-}" in 1|true|TRUE) return 1 ;; esac
    [ "${OLIVARES_NONINTERACTIVE:-0}" != 1 ] || return 1
    ( : <>/dev/tty ) 2>/dev/null
  }
  # ask_for_the_package: show the command, ask, and run it only on an explicit yes. It never
  # returns. This is the only place this installer runs sudo. What root runs is fetched over
  # HTTPS into this process's memory and piped to it, so no file another program could change
  # lies between the download and root.
  ask_for_the_package() {
    command_shown="$(package_command)"
    {
      say "This system lets Olivares AI start sessions only from its signed package."
      say "The package needs administrator rights. It adds the Olivares AI repository"
      say "to apt and starts Olivares AI as a service. This is the command:"
      say ""
      say "  $command_shown"
      say ""
      printf 'Run it now? [y/N] '
    } >/dev/tty
    answer=""
    IFS= read -r answer </dev/tty || say "" >/dev/tty
    case "$answer" in
      y|Y|yes|Yes|YES) ;;
      *) say "Nothing was installed. Run that command when you are ready." >/dev/tty; exit 1 ;;
    esac
    root_script="$(dl_https "$INSTALLER_URL" -)" ||
      err "the installer could not be downloaded from $INSTALLER_URL; nothing was installed. Try again: $command_shown"
    # A cut download or a page that is not the installer never reaches root.
    case "$root_script" in
      '#!/bin/sh'*'main "$@"') ;;
      *) err "$INSTALLER_URL did not answer with the complete installer; nothing was installed. Try again: $command_shown" ;;
    esac
    rc=0
    # shellcheck disable=SC2046 # the words the command on the screen shows
    printf '%s\n' "$root_script" 2>/dev/null | sudo $(root_words) || rc=$?
    if [ "$rc" -ne 0 ] && [ ! -e "$OLIVARES_SYSROOT/usr/bin/olivares" ]; then
      say "error: Olivares AI was not installed; the reason is above. An administrator of this server can run: $command_shown" >&2
    fi
    exit "$rc"
  }
  # cache_parent_owned <dir>: dir is an existing directory (not a symlink) owned by
  # the current effective user and not world-writable, so another local user cannot
  # rename a staged temporary directory inside it.
  cache_parent_owned() (
    set -f
    p=$1
    [ ! -L "$p" ] && [ -d "$p" ] || exit 1
    line="$(LC_ALL=C ls -ldn -- "$p" 2>/dev/null)" || exit 1
    # shellcheck disable=SC2086 # the fields of one ls line
    set -- $line
    [ "$#" -ge 3 ] && [ "$3" = "$(id -u)" ] || exit 1
    case "$1" in ????????w*) exit 1 ;; esac
  )
  # resolve_cosign sets cosign_bin: OLIVARES_COSIGN, then PATH, then a pinned copy fetched
  # into $tmp and used only if its SHA-256 equals the digest embedded in this script.
  resolve_cosign() {
    if [ -n "$cosign_bin" ]; then
      [ -x "$cosign_bin" ] || err "OLIVARES_COSIGN is not an executable file: $cosign_bin"
      if [ "${OLIVARES_COSIGN_TEMPORARY:-0}" = 1 ]; then cosign_temporary=1; fi
      return 0
    fi
    if have cosign; then
      cosign_bin="$(command -v cosign)"
      return 0
    fi
    want="$(cosign_digest "$os" "$arch")" ||
      err "cosign is not on PATH and this installer pins no cosign for $os/$arch; install cosign (https://docs.sigstore.dev/cosign/system_config/installation/) and retry"
    say "==> cosign is not on PATH: fetching the pinned cosign $COSIGN_VERSION for $os/$arch into a temporary directory (about 120 MB; checked against its pinned SHA-256 before use)"
    dl "$COSIGN_RELEASE/$COSIGN_VERSION/cosign-$os-$arch" "$tmp/cosign"
    got="$(sha256_of "$tmp/cosign")"
    [ "$want" = "$got" ] ||
      err "the downloaded cosign does not match its pinned SHA-256 (pinned $want, obtained $got); it was not executed"
    chmod 0755 "$tmp/cosign"
    if "$tmp/cosign" version >/dev/null 2>&1; then
      cosign_bin="$tmp/cosign"
    else
      # ${TMPDIR:-/tmp} may be mounted noexec: stage the verified copy where binaries can run,
      # refusing any cache parent the current user does not own.
      if [ -n "${XDG_CACHE_HOME:-}" ]; then
        exebase="$XDG_CACHE_HOME"
      elif [ -n "${HOME:-}" ]; then
        exebase="$HOME/.cache"
      else
        err "the verified cosign cannot execute from $tmp (noexec mount?) and neither XDG_CACHE_HOME nor HOME is set; set TMPDIR to an executable filesystem or OLIVARES_COSIGN=/path/to/cosign"
      fi
      [ ! -L "$exebase" ] ||
        err "refusing to stage cosign under symlink $exebase; set TMPDIR to an executable filesystem or OLIVARES_COSIGN=/path/to/cosign"
      if [ ! -e "$exebase" ]; then
        mkdir -p "$exebase" ||
          err "the verified cosign cannot execute from $tmp and $exebase could not be created; set TMPDIR to an executable filesystem or OLIVARES_COSIGN=/path/to/cosign"
      fi
      cache_parent_owned "$exebase" ||
        err "refusing to stage cosign under $exebase: directory must be owned by the current user and not world-writable; set TMPDIR to an executable filesystem or OLIVARES_COSIGN=/path/to/cosign"
      exedir="$(mktemp -d "$exebase/olivares-install.XXXXXX")" &&
        mv "$tmp/cosign" "$exedir/cosign" && "$exedir/cosign" version >/dev/null 2>&1 ||
        err "the verified cosign cannot execute from $tmp or ${exedir:-$exebase} (noexec mount?); set TMPDIR to an executable filesystem or OLIVARES_COSIGN=/path/to/cosign"
      cosign_bin="$exedir/cosign"
    fi
    cosign_temporary=1
  }

os="${OLIVARES_OS:-$(uname -s | tr '[:upper:]' '[:lower:]')}"
case "$os" in
  linux) os=linux ;;
  darwin) os=darwin ;;
  *) err "unsupported OS: $os (linux and darwin only)" ;;
esac
arch="${OLIVARES_ARCH:-$(uname -m)}"
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) err "unsupported architecture: $arch (amd64 and arm64 only)" ;;
esac

pkg_manager="$(detect_pkg_manager || true)"
packaged=""
[ "$os" != linux ] || packaged="$(packaged_olivares)"
resolved_method=binary
if [ "$install_method" = package ]; then
  [ "$os" = linux ] || err "--method package is supported only on Linux"
  [ -z "$requested" ] ||
    err "--method package installs the latest signed package from $PKG_REPO and cannot be combined with --version"
  [ -z "$requested_bindir" ] && [ -z "$service_mode" ] && [ "$install_cosign" -eq 0 ] ||
    err "--method package cannot be combined with --bindir, --user, --system or --install-cosign"
  [ -n "$pkg_manager" ] ||
    err "no supported native package manager (apt, dnf, yum, zypper or apk) was detected on this host; rerun with --method binary"
  if [ "$dry_run" -eq 0 ] && [ "$(id -u)" -ne 0 ]; then
    err "--method package requires uid 0 (run as root or pipe to sudo sh). Use --method binary for an unprivileged user install"
  fi
  if conflict="$(existing_archive_install)"; then
    err "refusing --method package because an existing non-package installation was found at $conflict (it would shadow or conflict with /usr/bin/olivares); remove it first (for example: --uninstall --preserve) and rerun with --method package"
  fi
  if [ -n "$pinned" ]; then
    say "note: --method package overrides the embedded $pinned version pin; installing latest signed package from $PKG_REPO"
  fi
  resolved_method=package
elif [ "$install_method" = auto ]; then
  if [ "$os" = linux ] && [ -n "$pkg_manager" ] &&
    [ -z "$requested" ] && [ -z "$requested_bindir" ] &&
    [ -z "$service_mode" ] && [ "$install_cosign" -eq 0 ] &&
    [ -z "${OLIVARES_GITHUB_URL:-}" ] && [ -z "${OLIVARES_GITHUB_API_URL:-}" ] &&
    [ "$(id -u)" -eq 0 ]; then
    if [ -n "$pinned" ]; then
      if qualified_package_system && userns_restricted; then
        say "note: this installer is pinned to $pinned, so --method auto stays on the verified binary archive; on this AppArmor-restricted host, rerun with --method package to install the latest signed $pkg_manager package from $PKG_REPO, or pre-load an AppArmor profile for the binary path"
      fi
    elif conflict="$(existing_archive_install)"; then
      [ -n "$packaged" ] || say "note: keeping binary installation because an existing non-package install was found at $conflict (to migrate to the $pkg_manager package: run $(removal_command "$conflict") first, then rerun with --method package)"
    elif qualified_package_system; then
      resolved_method=package
    else
      say "note: using verified binary archive because this host is outside the qualified automatic package list (pass --method package to opt in explicitly)"
    fi
  fi
fi
# A program beside the package's would leave two versions: the package's service runs one and a shell may find the other.
# And a package of another edition is never replaced without being asked for.
packaged_name="${packaged#* }"
if [ -n "$packaged" ] && { [ "$resolved_method" != package ] || [ "$packaged_name" != olivares ]; }; then
  if [ "$install_method" = auto ] && [ -z "$requested_bindir" ] && [ -z "$service_mode" ]; then
    other=""
    if [ -n "$pkg_manager" ]; then
      other="$(existing_archive_install)" || other=""
    elif [ -e "$OLIVARES_SYSROOT/usr/local/bin/olivares" ]; then
      other=/usr/local/bin/olivares
    fi
    {
      say "error: nothing was installed: Olivares AI is already installed on this system by the package $packaged_name, at /usr/bin/olivares."
      how_to_update "${packaged%% *}" "$packaged_name" "$other"
      if [ -n "$other" ]; then
        say "An installation from the archive is also on this system (found at $other). To update that one, pass --bindir with the directory of its program."
      else
        say "To install a second program beside it all the same, pass --bindir DIR."
      fi
    } >&2
    exit 1
  elif [ "$resolved_method" = package ]; then
    say "warning: the package $packaged_name is installed on this system; the package olivares takes its place, or the package manager refuses it." >&2
  fi
fi
if [ "$resolved_method" = package ]; then
  install_native_package
fi

if [ -z "$bindir" ]; then
  if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
    bindir=/usr/local/bin
  else
    [ -n "${HOME:-}" ] || err "HOME is unset; pass --bindir DIR"
    bindir="$HOME/.local/bin"
  fi
fi
case "$bindir" in /*) ;; *) err "--bindir must be an absolute path: $bindir" ;; esac

# A server that could not start a session is not installed: stop BEFORE resolving a release over
# the network or printing a binary plan. The person gets one next step: the package, asked for at
# the terminal or printed as one command, or, for a --bindir root alone can change, the command
# that loads a profile for it.
target="$(physical_binary "$bindir/olivares")"
if [ "$os" = linux ] && userns_restricted && ! userns_allowed "$target"; then
  check_package_repo
  # Flags that choose the binary, its version or its place are not overridden by a question.
  plain_run=0
  if [ "$install_method" = auto ] && [ -z "$requested" ] && [ -z "$pinned" ] && [ -z "$requested_bindir" ] &&
    [ -z "$service_mode" ] && [ "$install_cosign" -eq 0 ]; then
    plain_run=1
  fi
  if [ "$dry_run" -eq 1 ] && [ "$install_method" = auto ] && [ -z "$requested_bindir" ] &&
    [ "$(id -u)" -ne 0 ] && ! deb_installed && have apt-get; then
    say "Olivares AI universal installer plan"
    say "  platform: $os/$arch"
    say "  privilege: none (sudo runs only after a yes at the terminal)"
    say "  method: binary (blocked by AppArmor userns); rerun with sudo sh to auto-select package (apt)"
    say "  recommended: $(package_command)"
    say "  action: dry-run; no downloads or filesystem changes"
    exit 0
  fi
  if deb_installed; then
    {
      say "error: Olivares AI is already installed from the .deb package at /usr/bin/olivares with its AppArmor userns profile; nothing was installed to $target."
      say "To upgrade it, run:"
      say "  sudo apt update && sudo apt install -y olivares"
    } >&2
    exit 1
  fi
  if [ -n "$requested_bindir" ] && ! apparmor_unnamable "$target" && userns_grantable "$target" >/dev/null; then
    {
      say "error: nothing was installed: this system lets $target start sessions only with an AppArmor profile. Load it once, then run this installer again:"
      say "  $(apparmor_step "$target")"
    } >&2
    exit 1
  fi
  if [ "$pkg_manager" != apt ]; then
    err "nothing was installed: this system lets Olivares AI start sessions only from its .deb package. Install it: https://github.com/olivaresai/olivares/blob/main/INSTALL.md#install"
  fi
  if conflict="$(existing_archive_install)"; then
    {
      say "error: nothing was installed: an earlier Olivares AI at $conflict is in the way of the signed package, the only one that can start sessions on this system. Remove the program (its data stays), then run this installer again:"
      say "  $(removal_command "$conflict")"
    } >&2
    exit 1
  fi
  if [ "$plain_run" -eq 1 ] && [ "$dry_run" -eq 0 ] && [ "$(id -u)" -ne 0 ] && have sudo && terminal_present; then
    ask_for_the_package
  fi
  run_as="As an administrator"
  have sudo || run_as="As root"
  # The signed repository serves its newest version, so a chosen version is not kept: say it.
  [ -z "$tag" ] || run_as="The package is the newest version, not necessarily $tag. $run_as"
  {
    say "error: nothing was installed: this system lets Olivares AI start sessions only from its signed package. $run_as, run:"
    say "  $(package_command)"
  } >&2
  exit 1
fi

[ -z "$packaged" ] ||
  say "warning: Olivares AI is already installed on this system by the package $packaged_name, at /usr/bin/olivares. This installs a second program, which an update of the package does not change." >&2
if [ -z "$tag" ]; then
  say "==> resolving the latest release of $REPO"
  if [ -n "$API" ]; then
    tag="$(dl_stdout "$API/repos/$REPO/releases/latest" 2>/dev/null |
      sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | sed -n '1p' || true)"
    [ -n "$tag" ] || err "could not resolve the latest release from $API/repos/$REPO/releases/latest; pass --version MAJOR.MINOR.PATCH"
  else
    tag="$(resolve_latest_tag "$GITHUB/$REPO/releases/latest" || true)"
    [ -n "$tag" ] || err "could not resolve the latest release from $GITHUB/$REPO/releases/latest; pass --version MAJOR.MINOR.PATCH"
  fi
fi
case "$tag" in ''|*[!0-9.]*) err "invalid release version: $tag" ;; esac
printf '%s\n' "$tag" | grep -Eq '^(0\.[1-9][0-9]*|([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*))$' ||
  err "invalid release version: $tag"

version="$tag"
archive="olivares_${version}_${os}_${arch}.tar.gz"
base="$GITHUB/$REPO/releases/download/$tag"
say "Olivares AI verified installer plan"
say "  version: $tag"
say "  platform: $os/$arch"
say "  archive: $base/$archive"
say "  install: $bindir/olivares"
say "  trust: cosign identity + signed checksums.txt + archive SHA-256"
say "  privilege: none (sudo is never invoked)"
if [ -n "$service_mode" ]; then
  say "  service: $service_mode mode; init=$service_init; start=$([ "$service_start" -eq 1 ] && printf explicit || printf no)"
  [ -z "$service_data_dir" ] || say "  data: $service_data_dir"
  [ -z "$service_config" ] || say "  config: $service_config"
else
  say "  service: binary only (pass --user or --system to install an adapter)"
fi
if [ -n "$cosign_bin" ]; then
  say "  cosign: $cosign_bin (OLIVARES_COSIGN)"
elif have cosign; then
  say "  cosign: $(command -v cosign) (on PATH)"
else
  say "  cosign: not on PATH; a temporary copy of cosign $COSIGN_VERSION, checked against the SHA-256 pinned in this installer, verifies the download and is removed afterwards"
  if [ "$install_cosign" -eq 1 ]; then
    say "          --install-cosign: that verified copy is kept at $bindir/cosign"
  else
    say "          (pass --install-cosign to keep it at $bindir/cosign, or set OLIVARES_COSIGN=/path/to/cosign)"
  fi
fi
if [ "$dry_run" -eq 1 ]; then
  say "  action: dry-run; no downloads or filesystem changes"
  exit 0
fi

have install || err "the POSIX install utility is required"

tmp="$(mktemp -d "${TMPDIR:-/tmp}/olivares-install.XXXXXX")"
stage=""
cleanup() { [ -z "$stage" ] || rm -f "$stage"; rm -rf "$tmp"; [ -z "$exedir" ] || rm -rf "$exedir"; }
trap cleanup EXIT HUP INT TERM

resolve_cosign
dl "$base/checksums.txt" "$tmp/checksums.txt"
dl "$base/checksums.txt.sig" "$tmp/checksums.txt.sig"
dl "$base/checksums.txt.pem" "$tmp/checksums.txt.pem"

say "==> verifying the release identity and signed checksum manifest"
cert_id_flag="--certificate-identity"
cert_id_value="https://github.com/$REPO/.github/workflows/release.yml@refs/tags/$tag"
if [ -n "$CERT_IDENTITY_OVERRIDE" ]; then
  cert_id_value="$CERT_IDENTITY_OVERRIDE"
  case "$CERT_IDENTITY_OVERRIDE" in
    ^*) cert_id_flag="--certificate-identity-regexp" ;;
  esac
fi
"$cosign_bin" verify-blob \
  --certificate "$tmp/checksums.txt.pem" \
  --signature "$tmp/checksums.txt.sig" \
  "$cert_id_flag" "$cert_id_value" \
  --certificate-oidc-issuer "$CERT_OIDC_ISSUER" \
  "$tmp/checksums.txt" >/dev/null

dl "$base/$archive" "$tmp/$archive"

if ! want="$(awk -v name="$archive" '
  $2 == name && length($1) == 64 && $1 !~ /[^0-9a-fA-F]/ {
    count++; value=tolower($1)
  }
  END { if (count == 1) print value; else exit 1 }
' "$tmp/checksums.txt")"; then
  err "signed checksums.txt must contain exactly one SHA-256 row for $archive"
fi
got="$(sha256_of "$tmp/$archive")"
[ "$want" = "$got" ] || err "checksum mismatch for $archive (signed $want, obtained $got)"

if ! tar -xOf "$tmp/$archive" olivares >"$tmp/olivares"; then
  if [ "$(df -Pk "$tmp" | awk 'END { print $4 }')" = 0 ]; then
    err "no space left in ${TMPDIR:-/tmp} while extracting olivares; free space there or set TMPDIR to a directory with more space and retry"
  fi
  err "could not extract olivares into $tmp; see the tar error above. If temporary space is full, free space in ${TMPDIR:-/tmp} or set TMPDIR to a directory with more space"
fi
[ -s "$tmp/olivares" ] || err "the verified olivares binary is empty"

resolved_service_data_dir=""
if [ -n "$service_mode" ]; then
  mkdir -p "$tmp/service-assets"
  # GNU and BSD tar accept the packaging/service directory prefix; BusyBox tar
  # (Alpine) requires explicit member names when the archive omits directory entries.
  if ! tar -xzf "$tmp/$archive" -C "$tmp/service-assets" \
    scripts/install-service.sh packaging/service 2>/dev/null; then
    set --
    while IFS= read -r member; do
      case "$member" in
        scripts/install-service.sh|packaging/service/[!.]*)
          case "$member" in
            packaging/service/*/*|*'..'*) continue ;;
          esac
          set -- "$@" "$member"
          ;;
      esac
    done <<SERVICE_MEMBERS
$(tar -tzf "$tmp/$archive" 2>/dev/null || true)
SERVICE_MEMBERS
    [ "$#" -gt 0 ] &&
      tar -xzf "$tmp/$archive" -C "$tmp/service-assets" "$@" ||
      err "the verified archive does not contain its service adapter and templates"
  fi
  [ -f "$tmp/service-assets/scripts/install-service.sh" ] &&
    [ -f "$tmp/service-assets/packaging/service/systemd.service" ] ||
    err "the verified archive does not contain its service adapter and templates"
  /bin/sh -n "$tmp/service-assets/scripts/install-service.sh" ||
    err "the verified service adapter does not parse as POSIX shell"
  # Resolve and disclose the service plan before replacing a binary. The real
  # call below repeats every check against the installed path.
  set -- /bin/sh "$tmp/service-assets/scripts/install-service.sh" "--$service_mode" \
    --binary "$bindir/olivares" --init "$service_init" --managed-binary --dry-run
  [ -z "$service_data_dir" ] || set -- "$@" --data-dir "$service_data_dir"
  [ -z "$service_config" ] || set -- "$@" --config "$service_config"
  if ! OLIVARES_ASSET_ROOT="$tmp/service-assets" "$@" >"$tmp/service-plan.out" 2>"$tmp/service-plan.err"; then
    cat "$tmp/service-plan.out"
    cat "$tmp/service-plan.err" >&2
    exit 1
  fi
  cat "$tmp/service-plan.out"
  cat "$tmp/service-plan.err" >&2
  resolved_service_data_dir="$service_data_dir"
  if [ -z "$resolved_service_data_dir" ]; then
    resolved_service_data_dir="$(sed -n \
      -e 's/^  data: \(.*\) (default layout)$/\1/p' \
      -e 's/^  data: \(.*\) (custom layout)$/\1/p' \
      "$tmp/service-plan.out" | sed -n '1p')"
  fi
  [ -n "$resolved_service_data_dir" ] ||
    err "could not determine the service data directory from the service installation plan"
fi
mkdir -p "$bindir" || err "cannot create $bindir; create it with the intended owner and retry"
stage="$(mktemp "$bindir/.olivares-install.XXXXXX")" &&
  install -m 0755 "$tmp/olivares" "$stage" ||
  err "cannot write $bindir; choose a writable --bindir or perform the privilege step explicitly"
# Probe on the destination filesystem before replacing a working installation.
# A wrong architecture, missing loader or noexec mount leaves the old binary intact.
"$stage" version >/dev/null ||
  err "the candidate binary did not report its version; the existing installation was not replaced. Check the platform and executable permissions of $bindir, then retry"
mv "$stage" "$bindir/olivares"
stage=""

say "==> installed verified binary: $bindir/olivares"
"$bindir/olivares" version || err "the installed binary did not report its version"
if [ "$install_cosign" -eq 1 ]; then
  if [ "$cosign_temporary" -eq 1 ]; then
    want="$(cosign_digest "$os" "$arch")" || err "olivares is installed; this installer pins no cosign for $os/$arch, so none was kept"
    [ "$want" = "$(sha256_of "$cosign_bin")" ] ||
      err "olivares is installed; the temporary cosign no longer matches its pinned SHA-256 and was not kept"
    stage="$bindir/.cosign-install.$$"
    install -m 0755 "$cosign_bin" "$stage" || err "olivares is installed; cosign could not be written to $bindir"
    mv "$stage" "$bindir/cosign"
    say "==> installed cosign $COSIGN_VERSION: $bindir/cosign"
  else
    say "note: cosign is already available at $cosign_bin; --install-cosign changed nothing"
  fi
elif [ "$cosign_temporary" -eq 1 ]; then
  say "note: the temporary cosign $COSIGN_VERSION is removed with the temporary directory; rerun with --install-cosign to keep it, or install cosign from https://docs.sigstore.dev/cosign/system_config/installation/"
fi
if [ -n "$service_mode" ]; then
  set -- /bin/sh "$tmp/service-assets/scripts/install-service.sh" "--$service_mode" \
    --binary "$bindir/olivares" --init "$service_init" --managed-binary
  [ -z "$service_data_dir" ] || set -- "$@" --data-dir "$service_data_dir"
  [ -z "$service_config" ] || set -- "$@" --config "$service_config"
  [ "$service_start" -eq 0 ] || set -- "$@" --start
  OLIVARES_ASSET_ROOT="$tmp/service-assets" "$@" ||
    err "verified binary remains installed, but service configuration failed; correct the named precondition and rerun this pinned installer"
fi
next_binary=olivares
if [ "$service_mode" != system ] || { [ -z "${SUDO_USER:-}" ] && [ -z "${DOAS_USER:-}" ]; }; then
  case ":$PATH:" in
    *":$bindir:"*) ;;
    *)
      say "note: $bindir is not on PATH. Run this in your shell:"
      printf '  export PATH=%s:"$PATH"\n' "$(shell_quote "$bindir")"
      next_binary="$(shell_quote "$bindir/olivares")"
      ;;
  esac
fi
if [ -n "$service_mode" ]; then
  next_data_dir="$(shell_quote "$resolved_service_data_dir")"
  next_elevate=
  if [ "$service_mode" = system ]; then
    next_binary="$(shell_quote "$bindir/olivares")"
    next_elevate="$(administrator_prefix)"
  fi
  # With --start the adapter ended well only after the server answered /livez and /readyz.
  if [ "$service_start" -eq 1 ]; then
    server_next_steps "$next_elevate" "$next_binary" "$resolved_service_data_dir" "$next_data_dir"
  else
    say "Next: $next_elevate$next_binary doctor --data-dir $next_data_dir"
  fi
else
  if [ "$install_method" = auto ] && [ -z "$requested_bindir" ] && [ -n "$pkg_manager" ] && [ "$(id -u)" -ne 0 ] &&
    qualified_package_system; then
    say "note: installed for the current user only; for a system-wide $pkg_manager package with a service and automatic updates, rerun as root (curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh)"
  fi
  say "Next: $next_binary quickstart"
fi
}

main "$@"
