#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Install a service definition around an already verified Olivares binary. This
# script never invokes sudo and never starts a daemon unless --start was explicit.
set -eu
# Cleared before the trap: an exit before the assignment removes nothing of the caller's.
tmp='' old_tmp='' red_tmp='' probe_raw='' probe_unit='' probe_props='' probe_err='' user_tmp='' cur_raw='' cur_alt='' old_user_tmp=''
trap 'rm -rf -- "${tmp:-}" "${old_tmp:-}" "${red_tmp:-}" "${probe_raw:-}" "${probe_unit:-}" "${probe_props:-}" "${probe_err:-}" "${user_tmp:-}" "${cur_raw:-}" "${cur_alt:-}" "${old_user_tmp:-}"' EXIT   # every exit, success or not

say() { printf '%s\n' "$*"; }
# diag writes operator diagnostics to stderr. They accompany a failure, so they
# must not land in the stdout stream that carries the result-json contract.
diag() { printf '%s\n' "$*" >&2; }
err() { printf 'error: %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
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
# same_bytes <a> <b>: the idempotency check for rendered service files. `cmp` belongs to
# diffutils, which minimal images do not carry (fedora:latest container: "cmp: command not
# found", and the missing tool read as "refusing to replace existing service file",
# 2026-09-17). Without cmp the two files are compared by SHA-256 (sha256sum or shasum).
same_bytes() {
  if have cmp; then cmp -s "$1" "$2"; return; fi
  if have sha256sum; then [ "$(sha256sum "$1" | awk '{print $1}')" = "$(sha256sum "$2" | awk '{print $1}')" ]; return; fi
  if have shasum; then [ "$(shasum -a 256 "$1" | awk '{print $1}')" = "$(shasum -a 256 "$2" | awk '{print $1}')" ]; return; fi
  err "cannot compare $1 with $2: none of cmp, sha256sum or shasum is available"
}
usage() {
  cat <<'EOF'
Usage: install-service.sh (--user|--system) --binary ABSOLUTE_PATH
       [--init auto|systemd|openrc|launchd] [--data-dir PATH] [--config PATH]
       [--managed-binary] [--start] [--dry-run] [--root ABSOLUTE_STAGING_ROOT]

--system requires uid 0 and never invokes sudo. --root stages an offline image,
cannot be combined with --start, and does not create the service account.
EOF
}

mode=""
init=auto
binary=""
data_dir=""
config=""
start=0
dry_run=0
root_prefix=""
managed_binary=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --user) [ -z "$mode" ] || err "choose exactly one of --user or --system"; mode=user; shift ;;
    --system) [ -z "$mode" ] || err "choose exactly one of --user or --system"; mode=system; shift ;;
    --binary) [ "$#" -ge 2 ] || err "--binary needs a value"; binary="$2"; shift 2 ;;
    --init) [ "$#" -ge 2 ] || err "--init needs a value"; init="$2"; shift 2 ;;
    --data-dir) [ "$#" -ge 2 ] || err "--data-dir needs a value"; data_dir="$2"; shift 2 ;;
    --config) [ "$#" -ge 2 ] || err "--config needs a value"; config="$2"; shift 2 ;;
    --root) [ "$#" -ge 2 ] || err "--root needs a value"; root_prefix="$2"; shift 2 ;;
    --managed-binary) managed_binary=1; shift ;;
    --start) start=1; shift ;;
    --dry-run) dry_run=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) err "unknown argument: $1" ;;
  esac
done
[ -n "$mode" ] || err "choose exactly one of --user or --system"
case "$binary" in /*) ;; *) err "--binary must be an absolute path" ;; esac
case "$root_prefix" in "") ;; /) err "--root may not be /" ;; /*) ;; *) err "--root must be absolute" ;; esac
[ "$start" -eq 0 ] || [ -z "$root_prefix" ] || err "--start cannot target an offline --root"

# Characters that a sed replacement, a systemd/OpenRC value or a plist would
# reinterpret: separators, quotes, escapes, template markers, systemd
# specifiers/variables, shell comment/command separators and anything not
# printable (which covers tabs and newlines). A plain space is allowed and is
# quoted where the service format supports it (see clean_path/quote_unit).
safe_path() {
  case "$1" in
    *'|'*|*'&'*|*'<'*|*'>'*|*'@'*|*\\*|*'"'*|*"'"*|*'$'*|*'%'*|*';'*|*'#'*|*[![:print:]]*)
      err "path contains a character unsafe for a service definition: $1" ;;
  esac
}
# A recorded path is canonical or it is refused: absolute, no empty, "." or
# ".." components and no trailing slash. Nothing is rewritten on the
# operator's behalf, so the path in the unit is the path they asked for.
clean_path() {
  case "$1" in
    /) err "path may not be the filesystem root" ;;
    /*) ;;
    *) err "path must be absolute: $1" ;;
  esac
  case "$1" in
    */|*//*|*/./*|*/../*|*/.|*/..) err "path must be canonical (no trailing slash, empty, . or .. components): $1" ;;
  esac
}
safe_path "$binary"

goos="${OLIVARES_OS:-$(uname -s | tr '[:upper:]' '[:lower:]')}"
case "$goos" in linux|darwin) ;; *) err "service adapters support linux and darwin, not $goos" ;; esac
if [ "$init" = auto ]; then
  if [ "$goos" = darwin ]; then
    init=launchd
  elif have systemctl && [ -d /run/systemd/system ]; then
    init=systemd
  elif have rc-service && { [ -d /run/openrc ] || [ -d /lib/rc ]; }; then
    init=openrc
  else
    err "no supported init detected; pass --init after confirming systemd, OpenRC or launchd"
  fi
fi
case "$init" in
  systemd|openrc) [ "$goos" = linux ] || err "$init is supported only on linux" ;;
  launchd) [ "$goos" = darwin ] || err "launchd is supported only on darwin" ;;
  *) err "unsupported init: $init" ;;
esac
[ "$init" != openrc ] || [ "$mode" = system ] || err "OpenRC has no user-service adapter; use --system"

home="${HOME:-}"
if [ "$mode" = user ]; then
  case "$home" in /*) ;; *) err "HOME must be absolute for --user" ;; esac
  xdg_config="${XDG_CONFIG_HOME:-$home/.config}"
  xdg_data="${XDG_DATA_HOME:-$home/.local/share}"
  case "$xdg_config:$xdg_data" in /*:/*) ;; *) err "XDG_CONFIG_HOME and XDG_DATA_HOME must be absolute" ;; esac
  [ -n "$data_dir" ] || data_dir="$xdg_data/olivares"
  [ -n "$config" ] || config="$xdg_config/olivares/olivares.env"
  case "$init" in
    systemd) unit="$xdg_config/systemd/user/olivares.service" ;;
    launchd) unit="$home/Library/LaunchAgents/dev.olivares.olivares.plist" ;;
  esac
else
  if [ "$init" = launchd ]; then
    [ -n "$data_dir" ] || data_dir="/Library/Application Support/Olivares"
    [ -n "$config" ] || config="/Library/Preferences/dev.olivares.olivares.env"
    unit="/Library/LaunchDaemons/dev.olivares.olivares.plist"
  else
    [ -n "$data_dir" ] || data_dir=/var/lib/olivares
    [ -n "$config" ] || config=/etc/olivares/olivares.env
    case "$init" in
      systemd) unit=/etc/systemd/system/olivares.service ;;
      openrc) unit=/etc/init.d/olivares ;;
    esac
  fi
fi
for path in "$data_dir" "$config" "$unit"; do
  case "$path" in /*) ;; *) err "resolved path is not absolute: $path" ;; esac
  safe_path "$path"
  clean_path "$path"
done

# Binary, config and unit are the exact routes emitted as install_layout by
# render-release-index.sh: the uninstaller deletes them by name and refuses
# any other. The data directory is either the tuple's default or a custom
# directory admitted by the policy below; the manifest records which
# ("layout": default|custom) and the uninstaller then requires the unit
# rendered here to name the same directory before it plans anything.
layout=default
if [ "$mode" = system ]; then
  case "$binary" in
    /usr/bin/olivares|/usr/local/bin/olivares|/opt/olivares|/opt/olivares/bin/olivares) ;;
    *) err "system binary path is outside the release-index install_layout: $binary" ;;
  esac
  case "$init:$config:$unit" in
    systemd:/etc/olivares/olivares.env:/etc/systemd/system/olivares.service|\
    openrc:/etc/olivares/olivares.env:/etc/init.d/olivares) default_data=/var/lib/olivares ;;
    "launchd:/Library/Preferences/dev.olivares.olivares.env:/Library/LaunchDaemons/dev.olivares.olivares.plist")
      default_data="/Library/Application Support/Olivares" ;;
    *) err "system config/unit tuple is outside the release-index install_layout" ;;
  esac
else
  case "$binary" in "$home/.local/bin/olivares") ;; *) err "user binary path is outside the release-index install_layout: $binary" ;; esac
  case "$init:$config:$unit" in
    "systemd:$home/.config/olivares/olivares.env:$home/.config/systemd/user/olivares.service") default_data="$home/.local/share/olivares" ;;
    "launchd:$home/Library/Preferences/dev.olivares.olivares.env:$home/Library/LaunchAgents/dev.olivares.olivares.plist")
      default_data="$home/Library/Application Support/Olivares" ;;
    *) err "user config/unit tuple is outside the release-index install_layout" ;;
  esac
fi
if [ "$data_dir" != "$default_data" ]; then
  layout=custom
  # A custom data directory is purged as a tree, so it must be a dedicated
  # directory at least two levels deep (a top-level directory is a shared
  # system root everywhere) and must not contain the files the plan removes by
  # name. This is a shape rule, not an allowlist: no location is forbidden.
  case "$data_dir" in
    /*/*) ;;
    *) err "custom data directory must be a dedicated directory at least two levels deep (for example /srv/olivares), not a top-level directory: $data_dir" ;;
  esac
  for path in "$binary" "$config" "$unit"; do
    case "$path" in
      "$data_dir"|"$data_dir"/*) err "custom data directory $data_dir must not contain the installed path $path" ;;
    esac
  done
fi
case "$init" in
  openrc) case "$binary$data_dir$config" in *' '*) err "openrc paths may not contain spaces" ;; esac ;;
  systemd) case "$binary$config" in *' '*) err "systemd binary and config paths may not contain spaces" ;; esac ;;
esac
# Durable product state does not belong on kernel/device API filesystems.
# Homes and temporary project folders remain visible; the product confines
# session and MCP children to the folder selected for that session.
if [ "$init" = systemd ] && [ "$mode" = system ]; then
  case "$data_dir" in
    /dev|/dev/*|/proc|/proc/*|/sys|/sys/*)
      err "data directory $data_dir is under an API file system (/dev, /proc, /sys): choose a real directory" ;;
  esac
fi
# quote_unit renders a path for a systemd or OpenRC value: bare when it has
# no whitespace, double-quoted otherwise (systemd unquotes whole or partial
# words; OpenRC never receives a path with spaces, see above).
quote_unit() {
  case "$1" in *' '*) printf '"%s"' "$1" ;; *) printf '%s' "$1" ;; esac
}

test_root="${OLIVARES_TEST_ROOT:-}" # tests only: redirects live filesystem paths without disabling --start
if [ -n "$test_root" ]; then
  [ "${OLIVARES_TEST_ROOT_ALLOW:-}" = 1 ] || err "OLIVARES_TEST_ROOT is for tests only; set OLIVARES_TEST_ROOT_ALLOW=1"
  [ -z "$root_prefix" ] || err "OLIVARES_TEST_ROOT cannot be combined with --root"
  case "$test_root" in /*) ;; *) err "OLIVARES_TEST_ROOT must be absolute: $test_root" ;; esac
  case "$test_root" in *'/..'*|'..'*) err "OLIVARES_TEST_ROOT must not contain ..: $test_root" ;; esac
  test_root="${test_root%/}"
fi
target() { printf '%s%s\n' "${root_prefix:-$test_root}" "$1"; }
binary_target="$(target "$binary")"
unit_target="$(target "$unit")"
data_target="$(target "$data_dir")"
config_target="$(target "$config")"
asset_root="${OLIVARES_ASSET_ROOT:-$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)}"
templates="$asset_root/packaging/service"
for template in systemd.service openrc.sh launchd.xml; do
  [ -r "$templates/$template" ] || err "service template is missing: $templates/$template"
done

say "Olivares AI service installation plan"
say "  mode: $mode"
say "  init: $init"
say "  binary: $binary"
say "  config: $config (create only; existing files are preserved)"
say "  data: $data_dir ($layout layout)"
case "$data_dir" in
  /tmp/*|/var/tmp/*) say "  note: /tmp and /var/tmp may be cleared on boot or on a timer; use a persistent data directory for a lasting installation." ;;
esac
say "  unit: $unit"
say "  start: $([ "$start" -eq 1 ] && printf explicit || printf no)"
[ -z "$root_prefix" ] || say "  staging root: $root_prefix (no account or daemon mutation)"
if [ "$dry_run" -eq 1 ]; then
  say "  result: dry-run; no filesystem, account or init mutation"
  exit 0
fi

if [ "$mode" = system ] && [ -z "$root_prefix" ] && [ "$(id -u)" -ne 0 ]; then
  err "--system requires uid 0; this script never invokes sudo"
fi
[ -f "$binary_target" ] || err "verified binary is absent: $binary_target"
[ -x "$binary_target" ] || err "verified binary is not executable: $binary_target"

account_name=olivares
account_group=olivares
account_user_created=0
account_group_created=0
ensure_account() {
  [ "$mode" = system ] && [ -z "$root_prefix" ] || return 0
  if [ "$goos" = linux ]; then
    have getent || err "getent is required to verify the system service account"
    if ! getent group olivares >/dev/null 2>&1; then
      if have groupadd; then groupadd --system olivares
      elif have addgroup; then addgroup -S olivares
      else err "groupadd or addgroup is required to create group olivares"; fi
      account_group_created=1
    fi
    getent group olivares >/dev/null 2>&1 || err "group olivares was not created"
    if ! getent passwd olivares >/dev/null 2>&1; then
      if have useradd; then
        useradd --system --gid olivares --home-dir "$data_dir" --shell /usr/sbin/nologin \
          --comment "Olivares AI" olivares
      elif have adduser; then
        adduser -S -D -H -G olivares -h "$data_dir" -s /sbin/nologin olivares
      else err "useradd or adduser is required to create user olivares"; fi
      account_user_created=1
    fi
    getent passwd olivares >/dev/null 2>&1 || err "user olivares was not created"
    return 0
  fi

  # launchd has no package-manager account hook. Use a hidden, non-login account
  # in Apple's system uid range and fail instead of silently running as root.
  account_name=_olivares
  account_group=staff
  have dscl || err "dscl is required to create the launchd service account"
  if ! dscl . -read /Users/_olivares >/dev/null 2>&1; then
    uid=499
    while [ "$uid" -ge 400 ] && dscl . -search /Users UniqueID "$uid" >/dev/null 2>&1; do
      uid=$((uid - 1))
    done
    [ "$uid" -ge 400 ] || err "no unused macOS system uid in the 400-499 range"
    dscl . -create /Users/_olivares
    dscl . -create /Users/_olivares RealName "Olivares AI"
    dscl . -create /Users/_olivares UniqueID "$uid"
    dscl . -create /Users/_olivares PrimaryGroupID 20
    dscl . -create /Users/_olivares NFSHomeDirectory "$data_dir"
    dscl . -create /Users/_olivares UserShell /usr/bin/false
    account_user_created=1
  fi
  dscl . -read /Users/_olivares UniqueID >/dev/null 2>&1 ||
    err "launchd service account _olivares was not created"
}

stat_mode() {
  stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1" 2>/dev/null ||
    err "cannot measure permissions of $1"
}
stat_uid() {
  stat -c '%u' "$1" 2>/dev/null || stat -f '%u' "$1" 2>/dev/null ||
    err "cannot measure owner of $1"
}

# A custom data directory is provisioned through the operator's own path, so
# every existing component of that path must be a real directory: a link
# anywhere along it would make mkdir/chmod/chown act on an unrelated target.
# The operator names the resolved path instead; nothing is resolved for them.
refuse_link_components() {
  prefix=""
  rest="${1#/}"
  while [ -n "$rest" ]; do
    component="${rest%%/*}"
    prefix="$prefix/$component"
    case "$rest" in */*) rest="${rest#*/}" ;; *) rest="" ;; esac
    if [ -L "$prefix" ]; then
      err "path component is a symbolic link ($prefix -> $(readlink "$prefix" 2>/dev/null || printf '?')); pass the resolved path instead of provisioning through a link: $1"
    fi
  done
}
if [ "$layout" = custom ]; then
  refuse_link_components "$data_target"
fi

render_content() {
  sed \
    -e '/^@STATE_DIRECTORY_LINE@$/d' \
    -e "s|@USER_LINE@|$user_line|g" \
    -e "s|@GROUP_LINE@|$group_line|g" \
    -e "s|@WANTED_BY@|$wanted_by|g" \
    -e "s|@CAPABILITIES@|$capabilities|g" \
    -e "s|@USER_KEY@|$user_key|g" \
    -e "s|@BINARY@|$binary|g" \
    -e "s|@DATA_DIR@|$data_value|g" \
    -e "s|@CONFIG@|$config|g" \
    -e "s|@PROGRAM@|$program|g" \
    -e "s|@LOG_PATH@|$log_path|g" \
    -e "s|@PROTECT_HOME@|$legacy_protect_home|g" \
    -e "$legacy_bind_expr" \
    "$1" > "$2"
}

# strip_system_only_directives leaves out of a systemd --user unit what only the system manager can
# give it:
# - the root-privilege prefixes ('+' and '!') of every Exec*= directive; prefixes that are not
#   root's, such as '-', '@' and ':', stay in any order (e.g. ExecStartPre=-+/... -> -/...);
# - PrivateDevices=. A user manager may not make device nodes, so systemd binds the host's
#   /dev/ptmx into the private /dev as a single file, and the kernel looks for the pts beside it
#   inside that one mount: every open answers ENOENT and no terminal starts, on every systemd
#   where the unit starts at all. A system manager makes a node of its own, so a system unit
#   keeps the line. Nothing can put this one device back: BindPaths= makes the same bind.
strip_system_only_directives() {
  awk '
    /^PrivateDevices=/ {
      print "# No PrivateDevices= in a user service: its manager cannot make a /dev/ptmx that opens, and no terminal starts."
      next
    }
    /^Exec[A-Za-z]*=/ {
      eq = index($0, "=")
      key = substr($0, 1, eq)
      val = substr($0, eq + 1)
      prefix = ""
      while (length(val) > 0) {
        c = substr(val, 1, 1)
        if (c == "-" || c == "@" || c == "+" || c == "!" || c == ":") {
          if (c != "+" && c != "!") prefix = prefix c
          val = substr(val, 2)
        } else {
          break
        }
      }
      print key prefix val
      next
    }
    { print }
  ' "$1" > "$2"
}

# strip_user_reduced_directives also removes the directives, and only those, that fail
# with 218/CAPABILITIES (prctl(PR_CAPBSET_DROP) -> EPERM) on systemd 252 user
# managers (Debian 12), keeping all other hardening directives intact.
strip_user_reduced_directives() {
  red_tmp="$(mktemp "${TMPDIR:-/tmp}/olivares-service-reduced.XXXXXX")"
  sed \
    -e '/^CapabilityBoundingSet=/d' \
    -e '/^ProtectClock=/d' \
    -e '/^ProtectKernelModules=/d' \
    "$1" > "$red_tmp"
  strip_system_only_directives "$red_tmp" "$2"
  rm -f "$red_tmp"
}

apply_user_unit_profile() {
  if [ "$user_hardening" = reduced ]; then
    strip_user_reduced_directives "$1" "$2"
  else
    strip_system_only_directives "$1" "$2"
  fi
}

# Determine user-unit hardening profile BEFORE mutating any directories, config
# or unit files so a probe failure or timeout writes nothing to disk.
#
# Primary mechanism: probe the live systemd --user manager via transient
# `systemd-run --user --wait --collect` using the hardening properties derived
# directly from the rendered user unit (single source of truth).
# - Full probe passes -> install full hardening (same userns/ro-fs/
#   capability/seccomp protections enforced on systemd >= 257; measured on
#   Debian 13 / AlmaLinux 10 / Rocky 10 systemd 257, Fedora 44 systemd 259,
#   Fedora 45 systemd 262).
# - Full probe fails ONLY with a systemd sandbox-setup exit status from
#   systemd.exec(5) / src/basic/exit-status.h (218 EXIT_CAPABILITIES,
#   226 EXIT_NAMESPACE, 227 EXIT_NO_NEW_PRIVILEGES, 228 EXIT_SECCOMP,
#   243 EXIT_CREDENTIALS) -> probe the minimal reduced set (omitting only the
#   directives measured to trigger 218/CAPABILITIES on systemd 252 / Debian 12:
#   CapabilityBoundingSet, ProtectClock, ProtectKernelModules; no user unit has the
#   fourth, PrivateDevices, see strip_system_only_directives).
#   If that passes, install the reduced unit and report which protections were
#   omitted; if it fails or if the full probe failed for any unrelated reason or
#   timed out, refuse with the exact error and write nothing.
# - Fallback when the probe cannot run (offline --root staging, systemd-run
#   missing, or unreachable user bus): read the TARGET root's systemd version in
#   --root mode (never the host's) or the host's systemctl --version on a live
#   host. Measured boundary: 252 fails; 257 is the lowest measured supported
#   version where the full set applies. Unknown version chooses reduced and says
#   so: never install full without a passing probe or a measured version >= 257.
user_hardening=full
USER_HARDENING_PROBE_TIMEOUT="${OLIVARES_SYSTEMD_PROBE_TIMEOUT:-15}"
case "$USER_HARDENING_PROBE_TIMEOUT" in
  ''|*[!0-9]*|0) USER_HARDENING_PROBE_TIMEOUT=15 ;;
esac

systemd_major_version() {
  systemctl --version 2>/dev/null | sed -n '1s/^systemd \([0-9][0-9]*\).*/\1/p'
}

# Read the target root's systemd major version without consulting the host's
# systemctl: package databases first (dpkg, rpm, pacman), then the target's
# libsystemd-shared-<major>.so library, then the target's systemd binary.
systemd_major_version_in_root() {
  target_root="$1"
  ver=""
  if [ -r "$target_root/var/lib/dpkg/status" ]; then
    ver="$(awk '
      /^Package:[[:space:]]*systemd$/ { in_pkg = 1; next }
      /^Package:/ { in_pkg = 0 }
      /^$/ { in_pkg = 0 }
      in_pkg && /^Version:/ {
        v = $2
        sub(/^[0-9]+:/, "", v)
        if (match(v, /^[0-9]+/)) {
          print substr(v, RSTART, RLENGTH)
          exit
        }
      }
    ' "$target_root/var/lib/dpkg/status" 2>/dev/null || true)"
    case "$ver" in ''|*[!0-9]*) ;; *) printf '%s\n' "$ver"; return 0 ;; esac
  fi
  if have rpm && { [ -d "$target_root/var/lib/rpm" ] || [ -d "$target_root/usr/lib/sysimage/rpm" ]; }; then
    ver="$(rpm --root "$target_root" -q --qf '%{VERSION}\n' systemd 2>/dev/null | sed -n '1s/^\([0-9][0-9]*\).*/\1/p' || true)"
    case "$ver" in ''|*[!0-9]*) ;; *) printf '%s\n' "$ver"; return 0 ;; esac
  fi
  for p in "$target_root/var/lib/pacman/local"/systemd-[0-9]*; do
    [ -e "$p" ] || continue
    ver="$(basename -- "$p" | sed -n 's/^systemd-\([0-9][0-9]*\).*/\1/p')"
    case "$ver" in ''|*[!0-9]*) ;; *) printf '%s\n' "$ver"; return 0 ;; esac
  done
  for p in \
    "$target_root/usr/lib/systemd"/libsystemd-shared-[0-9]*.so* \
    "$target_root/lib/systemd"/libsystemd-shared-[0-9]*.so* \
    "$target_root/usr/lib64/systemd"/libsystemd-shared-[0-9]*.so* \
    "$target_root/usr/lib/"*"/systemd"/libsystemd-shared-[0-9]*.so*; do
    [ -e "$p" ] || continue
    ver="$(basename -- "$p" | sed -n 's/^libsystemd-shared-\([0-9][0-9]*\).*/\1/p')"
    case "$ver" in ''|*[!0-9]*) ;; *) printf '%s\n' "$ver"; return 0 ;; esac
  done
  for p in "$target_root/usr/lib/systemd/systemd" "$target_root/lib/systemd/systemd"; do
    [ -x "$p" ] || continue
    ver="$("$p" --version 2>/dev/null | sed -n '1s/^systemd \([0-9][0-9]*\).*/\1/p' || true)"
    case "$ver" in ''|*[!0-9]*) ;; *) printf '%s\n' "$ver"; return 0 ;; esac
  done
  return 0
}

# Extract every [Service] hardening Key=Value line from the rendered user unit
# (single source of truth for systemd-run -p arguments). Excludes ONLY the
# non-hardening lifecycle, execution, and pre-provisioning path directives:
# - Type, NotifyAccess, Restart*, OOMPolicy, KillMode, TimeoutStopSec: transient --wait lifecycle
# - User, Group: commented out in user mode
# - EnvironmentFile: config file is not written before the probe runs
# - Exec*: probe runs its own no-op command after `--`
# - RuntimeDirectory, RuntimeDirectoryMode: must not collide with an active unit's /run dir
# - StateDirectory, ReadWritePaths: data directory is not created before the probe runs
extract_user_probe_properties() {
  probe_profile="$1"
  probe_props_out="$2"
  user_line='# user service runs as the invoking account'
  group_line='# group is inherited from the invoking account'
  wanted_by=default.target
  capabilities=''
  user_key='<!-- user agent runs as the logged-in account -->'
  program="$binary"
  log_path="$data_dir/olivares.log"
  data_value="$(quote_unit "$data_dir")"
  legacy_protect_home=false
  legacy_bind_expr='/@BIND_PATHS@/d'
  probe_raw="$(mktemp "${TMPDIR:-/tmp}/olivares-probe-raw.XXXXXX")"
  probe_unit="$(mktemp "${TMPDIR:-/tmp}/olivares-probe-unit.XXXXXX")"
  render_content "$templates/systemd.service" "$probe_raw"
  if [ "$probe_profile" = reduced ]; then
    strip_user_reduced_directives "$probe_raw" "$probe_unit"
  else
    strip_system_only_directives "$probe_raw" "$probe_unit"
  fi
  rm -f "$probe_raw"
  awk '
    /^\[Service\]$/ { in_svc = 1; next }
    /^\[/ { in_svc = 0; next }
    !in_svc { next }
    /^[[:space:]]*$/ || /^[[:space:]]*#/ { next }
    {
      eq = index($0, "=")
      if (eq == 0) next
      key = substr($0, 1, eq - 1)
      if (key == "Type" || key == "NotifyAccess" || key == "User" || key == "Group" ||
          key == "EnvironmentFile" || key == "Restart" || key == "RestartSec" ||
          key == "RestartPreventExitStatus" || key == "OOMPolicy" ||
          key == "KillMode" || key == "TimeoutStopSec" ||
          key == "RuntimeDirectory" || key == "RuntimeDirectoryMode" ||
          key == "StateDirectory" || key == "ReadWritePaths" ||
          key ~ /^Exec[A-Za-z]*$/) {
        next
      }
      print $0
    }
  ' "$probe_unit" > "$probe_props_out"
  rm -f "$probe_unit"
}

run_with_probe_timeout() {
  outer_timeout=$((USER_HARDENING_PROBE_TIMEOUT + 2))
  if have timeout; then
    timeout -k 5 "$outer_timeout" "$@"
  else
    "$@"
  fi
}

probe_timed_out() {
  pt_rc="$1"
  pt_file="$2"
  case "$pt_rc" in
    124|137) return 0 ;;
  esac
  grep -Eq '^Finished with result: timeout([[:space:]]|$)' "$pt_file" 2>/dev/null
}

# Extract the numeric systemd execution exit status from systemd-run --wait.
# Exit status table (systemd.exec(5) / systemd src/basic/exit-status.h):
#   218 EXIT_CAPABILITIES      - CapabilityBoundingSet= / AmbientCapabilities=
#   226 EXIT_NAMESPACE         - ProtectSystem=, ProtectClock=, ProtectKernelModules=, etc.
#   227 EXIT_NO_NEW_PRIVILEGES - NoNewPrivileges=
#   228 EXIT_SECCOMP           - SystemCallFilter=, SystemCallArchitectures=, RestrictNamespaces=, etc.
#   243 EXIT_CREDENTIALS       - credential / private-mount setup in user manager
extract_probe_exit_status() {
  ep_rc="$1"
  ep_file="$2"
  case "$ep_rc" in
    218|226|227|228|243) printf '%s\n' "$ep_rc"; return 0 ;;
  esac
  sed -n 's/^Main processes terminated with: code=exited[, ]*status=\([0-9][0-9]*\)\/.*$/\1/p' "$ep_file" | head -n 1
}

run_user_hardening_probe() {
  probe_profile="$1"
  probe_err_file="$2"
  probe_props="$(mktemp "${TMPDIR:-/tmp}/olivares-probe-props.XXXXXX")"
  extract_user_probe_properties "$probe_profile" "$probe_props"
  set -- systemd-run --user --wait --collect -p "RuntimeMaxSec=${USER_HARDENING_PROBE_TIMEOUT}s"
  while IFS= read -r prop_line || [ -n "$prop_line" ]; do
    [ -n "$prop_line" ] || continue
    set -- "$@" -p "$prop_line"
  done < "$probe_props"
  rm -f "$probe_props"
  if [ -n "$probe_arg" ]; then
    run_with_probe_timeout "$@" -- "$probe_exec" "$probe_arg" >/dev/null 2>"$probe_err_file"
  else
    run_with_probe_timeout "$@" -- "$probe_exec" >/dev/null 2>"$probe_err_file"
  fi
}

user_hardening_version_fallback() {
  fallback_reason="$1"
  ver=""
  if [ -n "$root_prefix" ]; then
    ver="$(systemd_major_version_in_root "$root_prefix")"
  elif have systemctl; then
    ver="$(systemd_major_version)"
  fi
  case "$ver" in
    ''|*[!0-9]*)
      user_hardening=reduced
      say "note: systemd user manager probe unavailable ($fallback_reason); systemd version unknown, using reduced user-unit hardening (omits CapabilityBoundingSet, ProtectClock, and ProtectKernelModules)"
      ;;
    *)
      if [ "$ver" -lt 257 ]; then
        user_hardening=reduced
        say "note: systemd user manager probe unavailable ($fallback_reason); systemd $ver < 257 fallback omits CapabilityBoundingSet, ProtectClock, and ProtectKernelModules"
      else
        user_hardening=full
        say "note: systemd user manager probe unavailable ($fallback_reason); systemd $ver >= 257 fallback uses full user-unit hardening"
      fi
      ;;
  esac
}

probe_user_systemd_hardening() {
  [ "$init" = systemd ] && [ "$mode" = user ] || return 0
  if [ -n "$root_prefix" ]; then
    user_hardening_version_fallback "offline --root staging"
    return 0
  fi
  if ! have systemd-run; then
    user_hardening_version_fallback "systemd-run not found"
    return 0
  fi
  if [ -x "$binary_target" ]; then
    probe_exec="$binary_target"
    probe_arg="version"
  elif [ -x /usr/bin/true ]; then
    probe_exec=/usr/bin/true
    probe_arg=""
  else
    probe_exec=/bin/true
    probe_arg=""
  fi
  probe_err="$(mktemp "${TMPDIR:-/tmp}/olivares-systemd-probe.XXXXXX")"
  base_rc=0
  if [ -n "$probe_arg" ]; then
    run_with_probe_timeout systemd-run --user --wait --collect --quiet -p "RuntimeMaxSec=${USER_HARDENING_PROBE_TIMEOUT}s" -- "$probe_exec" "$probe_arg" >/dev/null 2>"$probe_err" || base_rc=$?
  else
    run_with_probe_timeout systemd-run --user --wait --collect --quiet -p "RuntimeMaxSec=${USER_HARDENING_PROBE_TIMEOUT}s" -- "$probe_exec" >/dev/null 2>"$probe_err" || base_rc=$?
  fi
  if [ "$base_rc" -ne 0 ]; then
    if probe_timed_out "$base_rc" "$probe_err"; then
      rm -f "$probe_err"
      err "systemd --user probe timed out after ${USER_HARDENING_PROBE_TIMEOUT}s; nothing was written"
    fi
    rm -f "$probe_err"
    user_hardening_version_fallback "user bus unreachable or linger inactive"
    return 0
  fi
  full_rc=0
  run_user_hardening_probe full "$probe_err" || full_rc=$?
  if [ "$full_rc" -eq 0 ]; then
    rm -f "$probe_err"
    user_hardening=full
    return 0
  fi
  if probe_timed_out "$full_rc" "$probe_err"; then
    rm -f "$probe_err"
    err "systemd --user hardening probe timed out after ${USER_HARDENING_PROBE_TIMEOUT}s; nothing was written"
  fi
  full_status="$(extract_probe_exit_status "$full_rc" "$probe_err")"
  full_msg="$(tr '\n' ' ' < "$probe_err" | sed 's/[[:space:]][[:space:]]*/ /g; s/^ //; s/ $//')"
  case "$full_status" in
    218|226|227|228|243)
      red_rc=0
      run_user_hardening_probe reduced "$probe_err" || red_rc=$?
      if [ "$red_rc" -eq 0 ]; then
        rm -f "$probe_err"
        user_hardening=reduced
        say "note: this system's systemd user manager cannot apply CapabilityBoundingSet, ProtectClock, or ProtectKernelModules; installing the user unit without them"
        return 0
      fi
      if probe_timed_out "$red_rc" "$probe_err"; then
        rm -f "$probe_err"
        err "systemd --user reduced hardening probe timed out after ${USER_HARDENING_PROBE_TIMEOUT}s; nothing was written"
      fi
      red_msg="$(tr '\n' ' ' < "$probe_err" | sed 's/[[:space:]][[:space:]]*/ /g; s/^ //; s/ $//')"
      rm -f "$probe_err"
      err "systemd --user rejected both the full (rc=$full_rc, status=$full_status: $full_msg) and reduced (rc=$red_rc: $red_msg) hardening probes; nothing was written"
      ;;
    *)
      rm -f "$probe_err"
      err "systemd --user hardening probe failed (rc=$full_rc: $full_msg); nothing was written"
      ;;
  esac
}
probe_user_systemd_hardening

data_created=0
if [ -e "$data_target" ]; then
  [ -d "$data_target" ] || err "data path is not a directory: $data_target"
  data_mode="$(stat_mode "$data_target")"
  if [ "$mode" = system ]; then
    case "$data_mode" in 700|750) ;; *) err "existing system data directory mode is $data_mode; require 0700 or 0750" ;; esac
  else
    [ "$data_mode" = 700 ] || err "existing user data directory mode is $data_mode; require 0700"
  fi
else
  if [ "$layout" = custom ]; then
    # Never create ancestors under privilege for an operator-chosen location:
    # the operator owns the parent and its ownership, this adapter owns only
    # the dedicated directory.
    [ -d "$(dirname -- "$data_target")" ] ||
      err "parent of the custom data directory does not exist; create it with the intended owner first: $(dirname -- "$data_target")"
    mkdir "$data_target"
  else
    mkdir -p "$data_target"
  fi
  data_created=1
  if [ "$mode" = system ]; then chmod 0750 "$data_target"; else chmod 0700 "$data_target"; fi
fi
mkdir -p "$(dirname -- "$config_target")" "$(dirname -- "$unit_target")"

config_managed=0
if [ ! -e "$config_target" ]; then
  umask 0077
  {
    printf '%s\n' '# Generated by install-service.sh; preserved on reinstall.'
    printf '%s\n' 'OLIVARES_EXTRA_ARGS='
  } >"$config_target"
  config_managed=1
  if [ "$mode" = system ]; then chmod 0640 "$config_target"; else chmod 0600 "$config_target"; fi
fi
if [ "$config_managed" -eq 0 ] &&
  grep -Fqx '# Generated by install-service.sh; preserved on reinstall.' "$config_target"; then
  config_managed=1
fi
[ -f "$config_target" ] || err "configuration path is not a regular file: $config_target"
config_mode="$(stat_mode "$config_target")"
if [ "$mode" = system ]; then
  case "$config_mode" in 400|440|600|640) ;; *) err "existing system config mode is $config_mode; require 0400, 0440, 0600 or 0640" ;; esac
else
  case "$config_mode" in 400|600) ;; *) err "existing user config mode is $config_mode; require 0400 or 0600" ;; esac
fi

validate_config_names() {
  config_line=0
  while IFS= read -r line || [ -n "$line" ]; do
    config_line=$((config_line + 1))
    case "$line" in ''|'#'*) continue ;; *=*) key=${line%%=*} ;; *) err "invalid config line $config_line (expected KEY=value; value redacted)" ;; esac
    case "$key" in OLIVARES_EXTRA_ARGS) continue ;; esac
    case "$key" in OLIVARES_*) ;; *) err "invalid config key at line $config_line (expected OLIVARES_ name; value redacted)" ;; esac
    case "$key" in *[!A-Z0-9_]*) err "invalid config key at line $config_line (expected uppercase name; value redacted)" ;; esac
    env -i PATH="$PATH" HOME="${HOME:-/}" "$key=" "$binary_target" config validate >/dev/null 2>&1 ||
      err "configuration contains an unrecognized key: $key (line $config_line; value redacted)"
  done <"$config_target"
}
validate_config_names

# Account creation is intentionally after every pre-existing path/config check:
# an unsafe directory or unknown key must not leave a new host identity behind.
ensure_account
if [ "$mode" = system ] && [ -z "$root_prefix" ]; then
  account_uid="$(id -u "$account_name")"
  if [ "$data_created" -eq 1 ]; then
    chown "$account_name:$account_group" "$data_target"
  elif [ "$(stat_uid "$data_target")" != "$account_uid" ]; then
    err "existing data directory is not owned by $account_name; refusing recursive ownership changes"
  fi
  if [ "$(stat_uid "$config_target")" != 0 ]; then
    err "existing system config is not owned by root; refusing to take it over"
  fi
  chown "root:$account_group" "$config_target"
elif [ "$mode" = user ] && [ -z "$root_prefix" ] && [ "$(stat_uid "$data_target")" != "$(id -u)" ]; then
  err "existing user data directory is not owned by the invoking uid"
fi

render() {
  input="$1" output="$2" mode_bits="$3"
  user_line='# user service runs as the invoking account'
  group_line='# group is inherited from the invoking account'
  wanted_by=default.target
  # A user service manager has no capability to give: only a system service binds a port below 1024.
  capabilities=''
  user_key='<!-- user agent runs as the logged-in account -->'
  if [ "$mode" = system ]; then
    user_line="User=$account_name"; group_line="Group=$account_group"
    wanted_by=multi-user.target
    capabilities=CAP_NET_BIND_SERVICE
    user_key="<key>UserName</key><string>$account_name</string>"
  fi
  program="$binary"
  wrapper=""
  log_path="$data_dir/olivares.log"
  if [ "$init" = launchd ]; then
    wrapper="$data_dir/launchd-run.sh"
    program="$wrapper"
  fi
  # Stage beside $output so mv stays on one filesystem and inherits the target
  # directory's default SELinux label (moving a file from /tmp keeps user_tmp_t,
  # which systemd on SELinux-enforcing EL10 refuses to open).
  tmp="$(mktemp "$(dirname -- "$output")/.olivares-service-render.XXXXXX")"
  data_value="$data_dir"
  [ "$init" = launchd ] || data_value="$(quote_unit "$data_dir")"
  # These two substitutions apply only to the retained 26.10 template used to
  # recognize an unedited install. They do not change the new unit's policy.
  legacy_protect_home=false
  legacy_bind_expr='/@BIND_PATHS@/d'
  if [ "$mode" = system ]; then
    legacy_protect_home=true
    case "$data_dir" in
      /home/*|/root/*|/run/user/*) legacy_protect_home=tmpfs; legacy_bind_expr="s|@BIND_PATHS@|BindPaths=$data_value|" ;;
    esac
  fi
  case "$data_dir" in /tmp/*|/var/tmp/*) legacy_bind_expr="s|@BIND_PATHS@|BindPaths=$data_value|" ;; esac
  render_content "$input" "$tmp"
  if [ "$init" = systemd ] && [ "$mode" = user ]; then
    user_tmp="$(mktemp "$(dirname -- "$output")/.olivares-service-user.XXXXXX")"
    apply_user_unit_profile "$tmp" "$user_tmp"
    mv "$user_tmp" "$tmp"
  fi
  if grep -Eq '@[A-Z_]+@' "$tmp"; then rm -f "$tmp"; err "unresolved service template marker"; fi
  if [ -e "$output" ]; then
    if same_bytes "$tmp" "$output"; then
      rm -f "$tmp"
      chmod "$mode_bits" "$output"
      if [ -z "$root_prefix" ] && have restorecon; then restorecon "$output" >/dev/null 2>&1 || true; fi
      return 0
    fi
    legacy_match=""
    if [ "$init" = systemd ] && [ ! -L "$output" ]; then
      # In user mode, first check whether an existing unedited unit was rendered
      # from the current template under the alternate hardening profile (for
      # example a reduced Debian 12 unit upgrading to full hardening on Debian 13).
      if [ "$mode" = user ]; then
        cur_raw="$(mktemp "${TMPDIR:-/tmp}/olivares-service-cur-raw.XXXXXX")"
        cur_alt="$(mktemp "${TMPDIR:-/tmp}/olivares-service-cur-alt.XXXXXX")"
        render_content "$input" "$cur_raw"
        if same_bytes "$cur_raw" "$output"; then
          legacy_match="current-raw"
        else
          strip_user_reduced_directives "$cur_raw" "$cur_alt"
          if same_bytes "$cur_alt" "$output"; then
            legacy_match="reduced"
          else
            strip_system_only_directives "$cur_raw" "$cur_alt"
            if same_bytes "$cur_alt" "$output"; then legacy_match="full"; fi
          fi
        fi
        rm -f "$cur_raw" "$cur_alt"
      fi
      # Frozen copies of the units earlier releases rendered, newest first.
      # In user mode, check the raw historical render (1.0.0-1.0.5), the full
      # user render, and the reduced render so every unedited
      # predecessor upgrades cleanly while operator edits stay refused.
      if [ -z "$legacy_match" ]; then
        for legacy in 1.0.6 1.0.5 1.0.1 1.0 0.9 0.5 0.2 26.10; do
          [ -r "$templates/systemd-$legacy.service" ] || continue
          old_tmp="$(mktemp "${TMPDIR:-/tmp}/olivares-service-legacy.XXXXXX")"
          render_content "$templates/systemd-$legacy.service" "$old_tmp"
          if same_bytes "$old_tmp" "$output"; then
            legacy_match="$legacy"
          elif [ "$mode" = user ]; then
            old_user_tmp="$(mktemp "${TMPDIR:-/tmp}/olivares-service-legacy-user.XXXXXX")"
            strip_system_only_directives "$old_tmp" "$old_user_tmp"
            if same_bytes "$old_user_tmp" "$output"; then
              legacy_match="$legacy"
            else
              strip_user_reduced_directives "$old_tmp" "$old_user_tmp"
              if same_bytes "$old_user_tmp" "$output"; then legacy_match="$legacy"; fi
            fi
            rm -f "$old_user_tmp"
          fi
          rm -f "$old_tmp"
          [ -z "$legacy_match" ] || break
        done
      fi
    fi
    if [ -z "$legacy_match" ]; then
      rm -f "$tmp"
      err "refusing to replace existing service file: $output"
    fi
    unit_upgraded=1
    say "  upgrading the unedited $legacy_match service unit: $output"
  fi
  chmod "$mode_bits" "$tmp"
  mv "$tmp" "$output"
  if [ -z "$root_prefix" ] && have restorecon; then restorecon "$output" >/dev/null 2>&1 || true; fi
}

render_launchd_wrapper() {
  output="$1"
  tmp="$(mktemp "${TMPDIR:-/tmp}/olivares-launchd-wrapper.XXXXXX")"
  {
    printf '%s\n' '#!/bin/sh'
    printf 'config=%s\n' "'$config'"
    printf '%s\n' "if [ -r \"\$config\" ]; then"
    printf '%s\n' "  while IFS= read -r line || [ -n \"\$line\" ]; do"
    printf '%s\n' "    case \"\$line\" in \"\"|\"#\"*) continue ;; *=*) export \"\$line\" || exit 1 ;; *) exit 1 ;; esac"
    printf '%s\n' "  done <\"\$config\""
    printf '%s\n' 'fi'
    printf '%s\n' 'set -f'
    # --listen=:8443 is the dual-stack wildcard: the console accepts connections from
    # the network, TLS is on with a self-signed first-boot certificate and there are no
    # default credentials. OLIVARES_EXTRA_ARGS is appended, so
    # --listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444 in the env file restricts it.
    printf "exec %s serve --data-dir=%s --listen=:8443 --grpc-listen=:8444 --checkpoint-interval=1h \${OLIVARES_EXTRA_ARGS:-}\n" "'$binary'" "'$data_dir'"
  } >"$tmp"
  if [ -e "$output" ]; then
    if same_bytes "$tmp" "$output"; then rm -f "$tmp"; chmod 0755 "$output"; return 0; fi
    rm -f "$tmp"
    err "refusing to replace existing launchd wrapper: $output"
  fi
  chmod 0755 "$tmp"
  mv "$tmp" "$output"
}

unit_upgraded=0
case "$init" in
  systemd) render "$templates/systemd.service" "$unit_target" 0644 ;;
  openrc) render "$templates/openrc.sh" "$unit_target" 0755 ;;
  launchd)
    wrapper="$data_dir/launchd-run.sh"
    wrapper_target="$(target "$wrapper")"
    render_launchd_wrapper "$wrapper_target"
    render "$templates/launchd.xml" "$unit_target" 0644
    ;;
esac

if [ "$init" = systemd ]; then
  /bin/sh "$templates/migrate-agentops-dropin.sh" "$unit_target.d/agentops.conf"
fi

manifest_target="$data_target/install-manifest.json"
manifest_logical="$data_dir/install-manifest.json"

# --- BEGIN shared ownership-record reader ------------------------------------------
# READ_OWNERSHIP_RECORD is a semantic reader for the ownership manifest this
# adapter itself writes and, on a reinstall, has to carry forward.
#
# WHY IT IS A PARSER AND NOT A PATTERN. The record is JSON, and JSON does not
# say anything about line breaks, indentation or the order of properties: the
# engine that consumes it accepts every presentation of the same object. The
# line-oriented sed/grep this block used before only recognised the exact rows
# THIS script prints, so a semantically identical record written compactly, or
# with its properties reordered, silently carried NOTHING — a successful upgrade
# dropped the recorded workspace and the AgentOps roles without a word. That is
# the defect measured in the independent review of 2026-09-05.
#
# WHY awk AND NOT jq, python OR THE INSTALLED ENGINE. jq and python are not
# guaranteed on a target host, and adding a runtime dependency to an installer
# to read one small file is not a trade this product makes. The engine binary
# could parse it — it is the authority on this contract — but it must not be
# EXECUTED here: `--root` stages images for another host (and, for a release
# image, another architecture), and this adapter never runs the staged binary
# just to read a file. awk is POSIX, is already required by the co-deployment
# installer, and the reader below is checked by scripts/test-service-install.sh
# against the very presentations the review used.
#
# BOTH INSTALLERS CARRY THIS BLOCK BYTE-IDENTICALLY, between the two markers around it,
# and scripts/test-agentops-install.sh compares them. They are delivered independently
# — install-service.sh comes out of the signed archive, install-agentops.sh is fetched on
# its own — so neither may source the other, and fetching a parser over plain HTTPS is
# exactly the trust boundary this installer refuses to cross elsewhere.
#
# It prints TAB-separated records (no recorded path may contain a control
# character, so the separator is unambiguous):
#   field<TAB>NAME<TAB>VALUE          one top-level string field
#   account<TAB>NAME<TAB>VALUE        one account field
#   file<TAB>ROLE<TAB>PATH<TAB>MODE<TAB>MANAGED
# and refuses, with the reason and the file named: malformed JSON, a duplicate
# key, an unknown field (the engine refuses those too), a wrong type, a string
# escape it will not guess at, or trailing content.
READ_OWNERSHIP_RECORD='
function fail(msg) { printf("error: ownership record %s: %s\n", f, msg) > "/dev/stderr"; exit 3 }
function skipws(   c) {
  while (pos <= N) { c = substr(doc, pos, 1)
    if (c == " " || c == "\t" || c == "\n" || c == "\r") pos++; else return }
}
function parseValue(path,   c) {
  if (path in T) fail("duplicate key \"" path "\"")
  skipws()
  if (pos > N) fail("unexpected end of document")
  c = substr(doc, pos, 1)
  if (c == "{") { T[path] = "object"; parseObject(path); return }
  if (c == "[") { T[path] = "array"; parseArray(path); return }
  if (c == "\"") { T[path] = "string"; V[path] = parseString(); return }
  parseLiteral(path)
}
function parseObject(path,   c, key, child) {
  pos++; skipws()
  if (substr(doc, pos, 1) == "}") { pos++; return }
  while (1) {
    skipws()
    if (substr(doc, pos, 1) != "\"") fail("an object key must be a quoted string")
    key = parseString(); skipws()
    if (substr(doc, pos, 1) != ":") fail("expected \":\" after key \"" key "\"")
    pos++
    child = (path == "" ? key : path "." key)
    parseValue(child)
    CH[path, ++NCH[path]] = key
    skipws(); c = substr(doc, pos, 1)
    if (c == ",") { pos++; continue }
    if (c == "}") { pos++; return }
    fail("expected \",\" or \"}\" in an object")
  }
}
function parseArray(path,   c, i) {
  pos++; skipws()
  if (substr(doc, pos, 1) == "]") { pos++; NEL[path] = 0; return }
  i = 0
  while (1) {
    parseValue(path "[" i "]"); i++
    skipws(); c = substr(doc, pos, 1)
    if (c == ",") { pos++; continue }
    if (c == "]") { pos++; NEL[path] = i; return }
    fail("expected \",\" or \"]\" in an array")
  }
}
function parseString(   out, c, e) {
  pos++; out = ""
  while (1) {
    if (pos > N) fail("unterminated string")
    c = substr(doc, pos, 1)
    if (c == "\"") { pos++; return out }
    if (c == "\\") {
      e = substr(doc, pos + 1, 1)
      if (e == "\"" || e == "\\" || e == "/") { out = out e; pos += 2; continue }
      fail("string escape \\" e " is not supported in an ownership record; repair the record")
    }
    if (c ~ /[[:cntrl:]]/) fail("a control character inside a string")
    out = out c; pos++
  }
}
function parseLiteral(path,   start, c, lit) {
  start = pos
  while (pos <= N) { c = substr(doc, pos, 1)
    if (c == "," || c == "}" || c == "]" || c == " " || c == "\t" || c == "\n" || c == "\r") break
    pos++ }
  lit = substr(doc, start, pos - start)
  if (lit == "true" || lit == "false") { T[path] = "bool"; V[path] = lit; return }
  if (lit == "null") { T[path] = "null"; V[path] = ""; return }
  if (lit ~ /^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][-+]?[0-9]+)?$/) { T[path] = "number"; V[path] = lit; return }
  fail("unexpected value " (lit == "" ? "(empty)" : "\"" lit "\""))
}
function emitAccount(   i, key, path) {
  for (i = 1; i <= NCH["account"]; i++) {
    key = CH["account", i]; path = "account." key
    if (key == "user" || key == "group") {
      if (T[path] != "string") fail("\"" path "\" must be a string")
    } else if (key == "user_created" || key == "group_created") {
      if (T[path] != "bool") fail("\"" path "\" must be true or false")
    } else fail("unexpected field \"" path "\"")
    printf("account\t%s\t%s\n", key, V[path])
  }
}
function emitFiles(   i, j, base, key, path, role, p, mode, managed) {
  for (i = 0; i < NEL["files"]; i++) {
    base = "files[" i "]"
    if (T[base] != "object") fail("\"" base "\" must be an object")
    role = ""; p = ""; mode = ""; managed = ""
    for (j = 1; j <= NCH[base]; j++) {
      key = CH[base, j]; path = base "." key
      if (key == "path" || key == "role" || key == "mode") {
        if (T[path] != "string") fail("\"" path "\" must be a string")
        if (key == "path") p = V[path]; else if (key == "role") role = V[path]; else mode = V[path]
      } else if (key == "managed") {
        if (T[path] != "bool") fail("\"" path "\" must be true or false")
        managed = V[path]
      } else fail("unexpected field \"" path "\"")
    }
    if (p == "" || role == "" || mode == "" || managed == "") fail("\"" base "\" must record path, role, mode and managed")
    printf("file\t%s\t%s\t%s\t%s\n", role, p, mode, managed)
  }
}
function emit(   i, key) {
  if (T[""] != "object") fail("the top-level value must be a JSON object")
  for (i = 1; i <= NCH[""]; i++) {
    key = CH["", i]
    if (key == "schema" || key == "mode" || key == "init" || key == "layout" ||
        key == "data_dir" || key == "config" || key == "workspace_dir" || key == "manifest") {
      if (T[key] != "string") fail("\"" key "\" must be a string")
      printf("field\t%s\t%s\n", key, V[key])
    } else if (key == "account") {
      if (T[key] != "object") fail("\"account\" must be an object")
      emitAccount()
    } else if (key == "files") {
      if (T[key] != "array") fail("\"files\" must be an array")
      emitFiles()
    } else fail("unexpected field \"" key "\"; the engine refuses unknown fields, so this record cannot be carried")
  }
}
BEGIN { doc = ""; f = "the previous manifest" }
{ doc = doc $0 "\n"; if (FILENAME != "") f = FILENAME }
END {
  N = length(doc); pos = 1
  if (N == 0) fail("is empty")
  parseValue(""); skipws()
  if (pos <= N) fail("trailing content after the top-level JSON value")
  emit()
}
'
read_ownership_record() {
  have awk || err "awk is required to read the ownership record $1"
  awk "$READ_OWNERSHIP_RECORD" "$1"
}
# --- END shared ownership-record reader --------------------------------------------

# Preserve, across an idempotent reinstall or an engine upgrade, everything a
# previous run of this adapter and of install-agentops.sh recorded and this run
# does not compute for itself: the account ownership flags, the AgentOps
# workspace and the AgentOps drop-in / runtime env entries. Each carried value
# is validated against the layout THIS run renders — the workspace must be a
# canonical, service-safe absolute path, the drop-in must be THIS unit's
# agentops.conf, the runtime env must sit beside THIS config — and anything
# else is refused with the record named, never dropped in silence. The
# uninstall witness a preserve may have left is not carried: the unit rendered
# by this run is the witness again.
carried_workspace=""
carried_dropin_path=""
carried_dropin_managed=""
carried_env_path=""
carried_env_managed=""
if [ -r "$manifest_target" ]; then
  ownership_record="$(read_ownership_record "$manifest_target")" ||
    err "the previous ownership manifest cannot be read: $manifest_logical (repair it, or move it aside to reinstall without its records)"
  tab="$(printf '\t')"
  recorded_data=""
  dropin_count=0
  env_count=0
  carried_dropin_mode=""
  carried_env_mode=""
  # Every loop variable is prefixed: `read` assigns in the CURRENT shell, and a bare
  # `mode`/`value` here would overwrite this script's own $mode (user|system) with a
  # file mode from the record. That is not hypothetical — it happened, and everything
  # downstream that branches on $mode (the manifest's own "mode", the config file mode,
  # the account block, the manifest permissions, the final result JSON) silently
  # switched to the user branch, so an upgraded estate recorded `"mode": ""` and the
  # engine then refused its own manifest with `unexpected install mode ""`.
  while IFS="$tab" read -r rec_kind rec_key rec_value rec_mode rec_managed; do
    case "$rec_kind" in
      field)
        case "$rec_key" in
          data_dir) recorded_data="$rec_value" ;;
          workspace_dir) carried_workspace="$rec_value" ;;
        esac ;;
      account)
        case "$rec_key=$rec_value" in
          user_created=true) account_user_created=1 ;;
          group_created=true) account_group_created=1 ;;
        esac ;;
      file)
        case "$rec_key" in
          dropin)
            dropin_count=$((dropin_count + 1))
            carried_dropin_path="$rec_value"; carried_dropin_mode="$rec_mode"; carried_dropin_managed="$rec_managed" ;;
          runtime-env)
            env_count=$((env_count + 1))
            carried_env_path="$rec_value"; carried_env_mode="$rec_mode"; carried_env_managed="$rec_managed" ;;
        esac ;;
    esac
  done <<OWNERSHIP_RECORD
$ownership_record
OWNERSHIP_RECORD
  [ "$recorded_data" = "$data_dir" ] ||
    err "the previous manifest at $manifest_logical owns data directory ${recorded_data:-<none recorded>}, not $data_dir; repair $manifest_logical"
  if [ -n "$carried_workspace" ]; then
    safe_path "$carried_workspace"
    clean_path "$carried_workspace"
  fi
  if [ "$dropin_count" -gt 0 ]; then
    [ "$dropin_count" = 1 ] || err "previous manifest records more than one AgentOps drop-in; repair $manifest_logical"
    [ "$init" = systemd ] || err "previous manifest records an AgentOps drop-in but this adapter is $init; repair $manifest_logical"
    [ "$carried_dropin_path" = "$unit.d/agentops.conf" ] ||
      err "previous manifest records an AgentOps drop-in at $carried_dropin_path, not $unit.d/agentops.conf; repair $manifest_logical"
    [ "$carried_dropin_mode" = 0644 ] ||
      err "previous manifest records the AgentOps drop-in with mode $carried_dropin_mode, not 0644; repair $manifest_logical"
  fi
  if [ "$env_count" -gt 0 ]; then
    [ "$env_count" = 1 ] || err "previous manifest records more than one AgentOps runtime env; repair $manifest_logical"
    [ "$carried_env_path" = "$(dirname -- "$config")/agentops.env" ] ||
      err "previous manifest records an AgentOps runtime env at $carried_env_path, not $(dirname -- "$config")/agentops.env; repair $manifest_logical"
    [ "$carried_env_mode" = 0640 ] ||
      err "previous manifest records the AgentOps runtime env with mode $carried_env_mode, not 0640; repair $manifest_logical"
  fi
fi
bool() { [ "$1" -eq 1 ] && printf true || printf false; }
wrapper_json=""
[ "$init" != launchd ] || wrapper_json=",\n    {\"path\": \"$data_dir/launchd-run.sh\", \"role\": \"wrapper\", \"mode\": \"0755\", \"managed\": true}"
[ -z "$carried_dropin_path" ] ||
  wrapper_json="$wrapper_json,\n    {\"path\": \"$carried_dropin_path\", \"role\": \"dropin\", \"mode\": \"0644\", \"managed\": $carried_dropin_managed}"
[ -z "$carried_env_path" ] ||
  wrapper_json="$wrapper_json,\n    {\"path\": \"$carried_env_path\", \"role\": \"runtime-env\", \"mode\": \"0640\", \"managed\": $carried_env_managed}"
umask 0077
{
	  printf '{\n  "schema": "olivares.ai/local-install/v2",\n'
	  printf '  "mode": "%s",\n  "init": "%s",\n  "layout": "%s",\n' "$mode" "$init" "$layout"
	  printf '  "data_dir": "%s",\n  "config": "%s",\n' "$data_dir" "$config"
	  [ -z "$carried_workspace" ] || printf '  "workspace_dir": "%s",\n' "$carried_workspace"
	  printf '  "files": [\n'
	  printf '    {"path": "%s", "role": "binary", "mode": "0755", "managed": %s},\n' "$binary" "$(bool "$managed_binary")"
	  printf '    {"path": "%s", "role": "config", "mode": "%s", "managed": %s},\n' "$config" "$([ "$mode" = system ] && printf 0640 || printf 0600)" "$(bool "$config_managed")"
	  printf '    {"path": "%s", "role": "unit", "mode": "%s", "managed": true}%b\n' "$unit" "$([ "$init" = openrc ] && printf 0755 || printf 0644)" "$wrapper_json"
	  printf '  ],\n'
	  if [ "$mode" = system ]; then
	    printf '  "account": {"user": "%s", "group": "%s", "user_created": %s, "group_created": %s},\n' \
	      "$account_name" "$account_group" "$(bool "$account_user_created")" "$(bool "$account_group_created")"
	  else
	    printf '  "account": {"user_created": false, "group_created": false},\n'
	  fi
	  printf '  "manifest": "%s"\n}\n' "$manifest_logical"
} >"$manifest_target"
if [ "$mode" = system ]; then chmod 0640 "$manifest_target"; else chmod 0600 "$manifest_target"; fi

# Do not report a complete live installation if a pre-existing, byte-identical
# control file is owned by another uid. Offline roots defer ownership to the
# image/package installer and are deliberately excluded from this host check.
if [ -z "$root_prefix" ]; then
  if [ "$mode" = system ]; then expected_uid=0; else expected_uid="$(id -u)"; fi
  for owned_path in "$unit_target" "$manifest_target"; do
    [ "$(stat_uid "$owned_path")" = "$expected_uid" ] ||
      err "installed control file is not owned by expected uid $expected_uid: $owned_path"
  done
  if [ "$init" = launchd ]; then
    [ "$(stat_uid "$wrapper_target")" = "$expected_uid" ] ||
      err "installed launchd wrapper is not owned by expected uid $expected_uid: $wrapper_target"
  fi
fi

# First-boot wait bounds. FIRST_BOOT_DEADLINE is the wall-clock limit on the
# readiness polling; FIRST_BOOT_MAX_ATTEMPTS caps the work even if every attempt
# returns instantly; the two request limits bound a single request and are
# clipped to whatever is left of the deadline. FIRST_BOOT_DIAGNOSIS_TIMEOUT is a
# separate bound on the one optional probe run after the wait has already ended.
FIRST_BOOT_DEADLINE=180
FIRST_BOOT_MAX_ATTEMPTS=180
FIRST_BOOT_CONNECT_TIMEOUT=2
FIRST_BOOT_REQUEST_TIMEOUT=5
FIRST_BOOT_DIAGNOSIS_TIMEOUT=5

# first_boot_tick refreshes probe_elapsed and probe_remaining.
#
# TIMING, stated rather than implied. This is a WHOLE-SECOND WALL-CLOCK budget
# read from `date +%s`, and POSIX shell has no monotonic clock, so it is subject
# to clock adjustment. The clamp below does NOT make it monotonic: a backward
# step STALLS probe_elapsed until the clock catches up, so a real wait can run
# past FIRST_BOOT_DEADLINE by roughly the size of that step. All the clamp does
# is stop the counter moving backwards, which would otherwise hand the wait
# extra budget. What does not depend on the clock at all is
# FIRST_BOOT_MAX_ATTEMPTS and each request's own connect and total limits. A
# forward step ends the wait sooner. The deadline bounds when a request may
# START and, through the clip below, how long it may run; the total can also
# exceed it by curl's own shutdown granularity.
first_boot_tick() {
  probe_spent=$(( $(date +%s) - probe_started ))
  if [ "$probe_spent" -gt "$probe_elapsed" ]; then probe_elapsed="$probe_spent"; fi
  probe_remaining=$(( FIRST_BOOT_DEADLINE - probe_elapsed ))
}

# first_boot_clip <seconds> — that limit, or the remaining budget if it is
# smaller. Never zero: curl reads --max-time 0 and --connect-timeout 0 as NO
# timeout, so a clip that reached zero would unbound the request it bounds.
# Callers only reach here with probe_remaining >= 1; the floor is the guard for
# the day one of them stops checking.
first_boot_clip() {
  if [ "$probe_remaining" -lt "$1" ]; then
    if [ "$probe_remaining" -lt 1 ]; then printf 1; else printf '%s' "$probe_remaining"; fi
  else
    printf '%s' "$1"
  fi
}

# first_boot_log_hint names where the one-time setup token is. It is printed
# after a successful install and again, on stderr, when a first boot fails: one
# definition, so the two paths cannot drift. Under systemd the engine's output is
# the journal, which other accounts than root read, so the engine prints no token
# there: the hint is the command that mints one on a terminal, which only root or
# the engine's own account can run.
first_boot_log_hint() {
  case "$init:$mode" in
    systemd:system) say "first-boot setup: sudo '$binary' first-boot --new-token --data-dir '$data_dir'" ;;
    systemd:user) say "first-boot setup: '$binary' first-boot --new-token --data-dir '$data_dir'" ;;
    openrc:*) say "first-boot setup: sed -n '/FIRST-BOOT SETUP/,/========================/p' '$data_dir/olivares.log'" ;;
    launchd:*) say "first-boot setup: sed -n '/FIRST-BOOT SETUP/,/========================/p' '$data_dir/olivares.log'" ;;
  esac
}

# first_boot_diagnosis runs ONE optional probe after the wait has already ended,
# under its own FIRST_BOOT_DIAGNOSIS_TIMEOUT — not the polling deadline, which is
# spent by then. It asks the binary this run installed, already verified before
# it was placed and already trusted here to answer `config validate`. That probe
# reaches numeric loopback only, carries no credential, follows no redirect and
# ignores ambient proxies. For a recognized not-ready state it prints fixed
# sentences held in the binary, so no response body or header reaches this
# output. A verdict it could NOT measure is different and is piped here too: it
# reports the input, TLS or transport failure that stopped it, in that error's
# own unfiltered words. The probe only reaches numeric loopback, so that text
# describes this host's own engine, but nothing classifies or redacts it. The
# installer never parses a readiness body itself: the bound and the refusal to
# echo a body stay in one reviewed place. An older binary has no `readyz`
# subcommand, which is said plainly rather than guessed around.
first_boot_diagnosis() {
  if ! env -i PATH="$PATH" HOME="${HOME:-/}" "$binary_target" readyz --help >/dev/null 2>&1; then
    diag "local readiness diagnosis is unavailable: this build has no 'olivares readyz' subcommand"
  elif [ ! -r "$data_target/tls.crt" ]; then
    diag "local readiness diagnosis is unavailable: $data_dir/tls.crt is not readable, so the"
    diag "engine has not written its own TLS material yet"
  else
    diag "local readiness diagnosis (one ${FIRST_BOOT_DIAGNOSIS_TIMEOUT}s probe, separate from the wait above):"
    env -i PATH="$PATH" HOME="${HOME:-/}" "$binary_target" readyz \
      --server https://127.0.0.1:8443 --ca-cert "$data_target/tls.crt" \
      --timeout "${FIRST_BOOT_DIAGNOSIS_TIMEOUT}s" 2>&1 |
      sed -n '1,6s/^/  /p' >&2 || true
  fi
  if [ "$init" = systemd ] && have systemctl; then
    if [ "$mode" = user ]; then
      unit_state="$(systemctl --user show -p ActiveState -p SubState -p Result -p ExecMainStatus olivares 2>/dev/null | tr '\n' ' ' || true)"
    else
      unit_state="$(systemctl show -p ActiveState -p SubState -p Result -p ExecMainStatus olivares 2>/dev/null | tr '\n' ' ' || true)"
    fi
    case "$unit_state" in
      *ActiveState=failed*|*ActiveState=inactive*|*Result=exit-code*|*Result=signal*|*Result=start-limit-hit*)
        if [ "$mode" = user ]; then
          diag "systemd unit state: ${unit_state% } (check: journalctl --user -u olivares -n 40)"
        else
          diag "systemd unit state: ${unit_state% } (check: sudo journalctl -u olivares -n 40)"
        fi
        ;;
    esac
  fi
  # err() exits before the success path prints this, and after a failed first
  # boot the engine's own log is the only place left to look.
  first_boot_log_hint >&2
}

# user_linger keeps the account's user manager from boot on, systemd's own way: a user service
# runs only while its user manager runs, which is from the account's first sign-in to its last
# sign-out unless the account lingers, and that manager is also what gives each session a systemd
# scope of its own with its memory and task ceilings. logind decides who may ask for it (polkit):
# an account that may not is given the one root command, and the engine says so again when it
# starts and `olivares doctor` names the same step.
user_linger() {
  have loginctl || return 0
  account="$(id -un)"
  [ "$(loginctl show-user "$account" --property=Linger --value 2>/dev/null)" != yes ] || return 0
  loginctl --no-ask-password enable-linger "$account" >/dev/null 2>&1 || true
  if [ "$(loginctl show-user "$account" --property=Linger --value 2>/dev/null)" = yes ]; then
    say "the user manager of $account now starts at boot and outlives a sign-out (loginctl enable-linger)"
    return 0
  fi
  diag "warning: the server runs only while $account is signed in and does not start at boot;"
  diag "  keep its user manager running with: sudo loginctl enable-linger $account"
}

# system_linger gives the system service account this adapter created a lingering
# user manager, matching the native packages: without it each session starts without
# its systemd memory and task ceilings and `olivares doctor` fails session-ceilings.
# A pre-existing operator account (account_user_created=0) is left unchanged.
system_linger_changed=0
system_linger() {
  [ "$account_user_created" -eq 1 ] || return 0
  have loginctl || return 0
  if [ "$(loginctl show-user "$account_name" --property=Linger --value 2>/dev/null)" != yes ]; then
    loginctl enable-linger "$account_name" >/dev/null 2>&1 || true
    if [ "$(loginctl show-user "$account_name" --property=Linger --value 2>/dev/null)" != yes ]; then
      diag "warning: $account_name has no lingering user manager, so sessions start without memory and task ceilings;"
      diag "  enable it with: sudo loginctl enable-linger $account_name && sudo systemctl restart olivares"
      return 0
    fi
    system_linger_changed=1
    say "the user manager of $account_name now starts at boot (loginctl enable-linger)"
  fi
  linger_wait=0
  while [ "$linger_wait" -lt 10 ] && [ ! -S "${test_root}/run/user/$account_uid/bus" ]; do
    sleep 1
    linger_wait=$((linger_wait + 1))
  done
}

if [ "$start" -eq 1 ]; then
  # This validation is deliberately adjacent to and before every init mutation.
  validate_config_names
  case "$init:$mode" in
    systemd:system)
      was_active=0
      if systemctl is-active --quiet olivares 2>/dev/null; then was_active=1; fi
      system_linger
      systemctl daemon-reload
      if [ "$was_active" -eq 0 ] && [ "$unit_upgraded" -eq 1 ] && systemctl is-failed --quiet olivares 2>/dev/null; then
        systemctl reset-failed olivares >/dev/null 2>&1 || true
      fi
      systemctl enable --now olivares
      if [ "$was_active" -eq 1 ] && { [ "$unit_upgraded" -eq 1 ] || [ "$system_linger_changed" -eq 1 ]; }; then
        if [ "$unit_upgraded" -eq 1 ]; then
          say "restarting olivares so the engine picks up the upgraded service unit"
        else
          say "restarting olivares so the engine picks up the new user manager for session ceilings"
        fi
        systemctl try-restart olivares
      fi
      ;;
    systemd:user)
      was_active=0
      if systemctl --user is-active --quiet olivares 2>/dev/null; then was_active=1; fi
      systemctl --user daemon-reload
      if [ "$was_active" -eq 0 ] && [ "$unit_upgraded" -eq 1 ] && systemctl --user is-failed --quiet olivares 2>/dev/null; then
        systemctl --user reset-failed olivares >/dev/null 2>&1 || true
      fi
      systemctl --user enable --now olivares
      if [ "$was_active" -eq 1 ] && [ "$unit_upgraded" -eq 1 ]; then
        say "restarting olivares so the engine picks up the upgraded service unit"
        systemctl --user try-restart olivares
      fi
      user_linger
      ;;
    openrc:system) rc-update add olivares default; rc-service olivares start ;;
    launchd:system) launchctl bootstrap system "$unit" ;;
    launchd:user) launchctl bootstrap "gui/$(id -u)" "$unit" ;;
  esac
  have curl || err "curl is required to verify first boot"
  # The remaining budget is read before every request and before every sleep,
  # and each request's own limits are clipped to it, so no request starts or
  # runs past the deadline. A response that arrives after it is a LATE answer:
  # the wait it belonged to is over, and accepting it would report an unready
  # deployment as healthy.
  probe_ok=0
  probe_late=0
  attempts=0
  probe_elapsed=0
  probe_remaining="$FIRST_BOOT_DEADLINE"
  probe_started="$(date +%s)"
  while :; do
    attempts=$((attempts + 1))
    probe_ok=1
    [ -r "$data_target/tls.crt" ] || probe_ok=0
    for probe_path in livez readyz; do
      [ "$probe_ok" -eq 1 ] || break
      first_boot_tick
      if [ "$probe_remaining" -lt 1 ]; then probe_ok=0; break; fi
      curl -fsS --cacert "$data_target/tls.crt" \
        --connect-timeout "$(first_boot_clip "$FIRST_BOOT_CONNECT_TIMEOUT")" \
        --max-time "$(first_boot_clip "$FIRST_BOOT_REQUEST_TIMEOUT")" \
        "https://127.0.0.1:8443/$probe_path" >/dev/null 2>&1 || probe_ok=0
    done
    first_boot_tick
    if [ "$probe_ok" -eq 1 ]; then
      if [ "$probe_remaining" -ge 1 ]; then break; fi
      probe_late=1
      probe_ok=0
    fi
    [ "$attempts" -lt "$FIRST_BOOT_MAX_ATTEMPTS" ] && [ "$probe_remaining" -ge 1 ] || break
    sleep 1
  done
  if [ "$probe_ok" -ne 1 ]; then
    [ "$probe_late" -eq 0 ] ||
      diag "both endpoints answered, but only after the ${FIRST_BOOT_DEADLINE}s wait had ended; a late answer is not this wait's result"
    first_boot_diagnosis
    err "service started but /livez and /readyz were not both healthy: gave up after $attempts attempt(s) over ${probe_elapsed}s, bounded at $FIRST_BOOT_MAX_ATTEMPTS attempts and ${FIRST_BOOT_DEADLINE}s; the service, its configuration and its data were left exactly as installed and nothing was rolled back"
  fi
  # A slow first boot shows here, not only when it outlasts the wait.
  say "first boot: /livez and /readyz healthy after ${probe_elapsed}s ($attempts attempt(s), bounded at $FIRST_BOOT_MAX_ATTEMPTS attempts and ${FIRST_BOOT_DEADLINE}s)"
fi

say "service installation complete; manifest: $manifest_logical"
printf 'result-json: {"schema":"olivares.ai/service-install-result/v1","mode":"%s","init":"%s","started":%s,"manifest":"%s"}\n' \
  "$mode" "$init" "$([ "$start" -eq 1 ] && printf true || printf false)" "$manifest_logical"
[ "$start" -eq 0 ] || say "open the console: https://$(console_host):8443/setup"
first_boot_log_hint
[ "$start" -eq 1 ] || say "service not started; re-run with --start only after reviewing $config"
exit 0
