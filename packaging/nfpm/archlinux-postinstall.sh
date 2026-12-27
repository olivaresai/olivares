#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Arch Linux post_install and post_upgrade. nFPM (v2.47.0 arch/arch.go writeScripts)
# copies this body into `function post_install() { ... }` and
# `function post_upgrade() { ... }` in .INSTALL; pacman sources .INSTALL and calls
# post_install NEW or post_upgrade NEW OLD. The body therefore stays valid inside a
# function: no top-level `return`, and `exit` ends the scriptlet.
#
# Creates the hardened, no-login system user and the data directory and places the
# install manifest. It never enables, starts or restarts the service. pacman's own
# systemd hook reloads unit files, so this scriptlet does not call daemon-reload.
# The deb/rpm/apk scripts are separate files because their argument tables differ; the
# manifest custody below is theirs (the staged record, one "mv -T", root's install-state).
set -eu

refuse() {
  echo "error: olivares package: refused: $1 — $2" >&2
  exit 1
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

olivares_pkg_init=
if [ -r /usr/lib/olivares/package-init ]; then
  read -r olivares_pkg_init < /usr/lib/olivares/package-init || olivares_pkg_init=
fi
if [ "$olivares_pkg_init" != systemd ]; then
  refuse package-init-unknown "package-init is '$olivares_pkg_init', want systemd"
fi

# Custody: /var/lib/olivares belongs to the service account, so root never writes,
# chowns or chmods by path inside it. The root user's own state lives in the root-owned
# /var/lib/olivares-package: it and its parent must be real directories, owned by
# the running (root) user, with no group or other write. It is created 0755 when
# absent; anything else refuses before any effect.
package_state_dir=/var/lib/olivares-package
olivares_manifest=/var/lib/olivares/install-manifest.json
olivares_stage=$package_state_dir/install-manifest.json.new
install_state=$package_state_dir/install-state
olivares_me=$(id -u)
state_dir_safe() {
  [ -d "$1" ] && [ ! -L "$1" ] || return 1
  [ "$(stat -c %u "$1")" = "$olivares_me" ] || return 1
  case "$(stat -c %A "$1")" in ?????w????|????????w?) return 1 ;; esac
}
state_dir_safe "${package_state_dir%/*}" ||
  refuse marker-directory-unsafe "${package_state_dir%/*} is not a directory owned by uid $olivares_me and closed to group and other writes"
if [ ! -e "$package_state_dir" ] && [ ! -L "$package_state_dir" ]; then
  mkdir -m 0755 "$package_state_dir" || refuse marker-directory-unsafe "cannot create $package_state_dir"
fi
state_dir_safe "$package_state_dir" ||
  refuse marker-directory-unsafe "$package_state_dir must be a real directory owned by uid $olivares_me with no group or other write"

# Whether this package created the account is root's own record, install-state, and
# nothing else. A manifest left in the service-owned directory is never read for it:
# the service account can replace that file. Without install-state both values stay
# false, the safe side (an uninstall then keeps the account).
group_created=false
user_created=false
if [ -f "$install_state" ] && [ ! -L "$install_state" ] &&
  read -r olv_is_first <"$install_state" && [ "$olv_is_first" = schema=olivares.pkg-install-state/v1 ]; then
  if grep -qx 'group_created=true' "$install_state"; then group_created=true; fi
  if grep -qx 'user_created=true' "$install_state"; then user_created=true; fi
elif [ -e "$olivares_manifest" ] || [ -L "$olivares_manifest" ]; then
  echo "olivares package: old-manifest-unread $olivares_manifest: legacy account claims not imported; an uninstall keeps the olivares account and group" >&2
fi
if ! getent group olivares >/dev/null 2>&1; then
  groupadd --system olivares
  group_created=true
fi
if ! getent passwd olivares >/dev/null 2>&1; then
  useradd --system --gid olivares --home-dir /var/lib/olivares --no-create-home \
    --shell /usr/bin/nologin --comment "Olivares AI" olivares
  user_created=true
fi

# BEGIN subordinate IDs
# System users get no subordinate IDs from useradd on Arch Linux either. The
# account's rootless Podman (sandboxes, container sessions) needs a range in each file
# to unpack an image's files owned by other users; retain administrator assignments on
# upgrade. Allocate outside all existing ranges, never a fixed range that might belong to
# another user.
# olv_subid_start FILE: the first of 65536 free ids. Above every range of FILE when they fit under the highest id there
# is (4294967294), else in the lowest gap from 100000 up: a range can already reach the top, as the one the Podman guide
# gives "containers" does. Status 3: no gap holds them.
olv_subid_start() {
  awk -F: '
    function fits(a, i) {
      if (a + 65536 > 4294967295) return 0
      for (i = 1; i <= n; i++) if (a < last[i] && first[i] < a + 65536) return 0
      return 1
    }
    BEGIN { n = 0; top = 100000 }
    NF == 3 && $3 + 0 > 0 { n++; first[n] = $2 + 0; last[n] = $2 + $3; if (last[n] > top) top = last[n] }
    END {
      start = 0
      if (fits(top)) start = top
      else if (fits(100000)) start = 100000
      else for (k = 1; k <= n; k++) if (last[k] > 100000 && (start == 0 || last[k] < start) && fits(last[k])) start = last[k]
      if (start == 0) exit 3
      printf "%.0f", start
    }' "$1"
}
if ! command -v usermod >/dev/null 2>&1; then
  refuse accounts-tools-missing "usermod is not installed, so the subordinate ids of the service account olivares cannot be allocated; install shadow, then install this package again"
fi
for olv_id_kind in uids gids; do
  case "$olv_id_kind" in uids) olv_id_file=/etc/subuid ;; gids) olv_id_file=/etc/subgid ;; esac
  if [ ! -e "$olv_id_file" ]; then
    install -m 0644 /dev/null "$olv_id_file" ||
      refuse accounts-subids-not-allocated "cannot create $olv_id_file"
  fi
  if ! grep -q '^olivares:' "$olv_id_file"; then
    olv_id_rc=0
    olv_id_start=$(olv_subid_start "$olv_id_file") || olv_id_rc=$?
    [ "$olv_id_rc" -ne 3 ] ||
      refuse accounts-subids-not-allocated "no 65536 free ids are left in $olv_id_file up to 4294967294, the highest there is, for the service account olivares; free a range there, or assign the account one of any size yourself (a line olivares:<first id>:<count>)"
    case "$olv_id_start" in '' | *[!0-9]*) olv_id_start=100000 ;; esac
    usermod "--add-sub$olv_id_kind" "$olv_id_start-$((olv_id_start + 65535))" olivares ||
      refuse accounts-subids-not-allocated "usermod --add-sub$olv_id_kind $olv_id_start-$((olv_id_start + 65535)) olivares failed"
  fi
done
# END subordinate IDs

mkdir -p /var/lib/olivares
chmod 0750 /var/lib/olivares
olivares_uid=$(id -u olivares) || {
  echo "error: service user olivares was not created" >&2
  exit 1
}
olivares_gid=$(id -g olivares) || {
  echo "error: service group olivares was not created" >&2
  exit 1
}
chown "$olivares_uid:$olivares_gid" /var/lib/olivares
dir_uid=$(stat -c '%u' /var/lib/olivares)
if [ "$dir_uid" != "$olivares_uid" ]; then
  echo "error: data dir is not owned by olivares (dir=$dir_uid want=$olivares_uid)" >&2
  exit 1
fi
# The env file is not a file of the package: nFPM's .MTREE records no owner, so pacman
# -Qkk, the check the install message names, compares every packaged file with
# root:root, and the olivares group's id differs on every machine. The package ships the
# example and this scriptlet makes the file when it is absent, as the APK's does. An
# upgrade from a package that still owned it: pacman removed it, keeping an edited one
# as olivares.env.pacsave, and that edited file is put back, never the example over it.
olivares_env_saved=false
if [ ! -e /etc/olivares/olivares.env ] && [ ! -L /etc/olivares/olivares.env ]; then
  mkdir -p /etc/olivares
  if [ "$#" -ge 2 ] && [ -f /etc/olivares/olivares.env.pacsave ] && [ ! -L /etc/olivares/olivares.env.pacsave ]; then
    mv /etc/olivares/olivares.env.pacsave /etc/olivares/olivares.env ||
      refuse env-file-restore-failed "cannot move /etc/olivares/olivares.env.pacsave back to /etc/olivares/olivares.env"
    olivares_env_saved=true
  else
    ( umask 027; cp /usr/share/olivares/olivares.env.example /etc/olivares/olivares.env ) ||
      refuse env-file-create-failed "cannot create /etc/olivares/olivares.env from /usr/share/olivares/olivares.env.example"
  fi
fi
# The env file carries the listen, TLS and DSN flags: root:olivares, closed to other
# users, as install-service.sh sets it and doctor requires. The package manager keeps an
# operator-edited file on upgrade with its old mode (0644 in the 26.x packages): its content
# stays, a mode doctor refuses becomes 0640 (doctor accepts 0400, 0440, 0600 and 0640),
# then the group is set. A link at the name is left alone.
if [ -f /etc/olivares/olivares.env ] && [ ! -L /etc/olivares/olivares.env ]; then
  case "$(stat -c %a /etc/olivares/olivares.env)" in
    400|440|600|640) ;;
    *) chmod 0640 /etc/olivares/olivares.env ||
         refuse env-file-mode-failed "cannot set /etc/olivares/olivares.env to 0640" ;;
  esac
  chown "root:$olivares_gid" /etc/olivares/olivares.env ||
    refuse env-file-owner-failed "cannot give /etc/olivares/olivares.env to root:olivares"
fi

# The same v2 manifest the deb/rpm packages write. pacman owns and removes the
# package paths, so none is marked managed. It keeps its final name (the uninstall
# engine reads it there), but it is written complete, with its group and mode, in the
# root-owned staging directory, then moved by one rename: "mv -T" replaces whatever
# name the service account left there (a link, a FIFO, a file) without following it,
# and never moves the file into a directory. No root path operation touches the final
# name after the rename. On another filesystem the product's helper places it.
rm -f "$olivares_stage"
( umask 027; cat > "$olivares_stage" <<EOF
{
  "schema": "olivares.ai/local-install/v2",
  "mode": "system",
  "init": "systemd",
  "data_dir": "/var/lib/olivares",
  "config": "/etc/olivares/olivares.env",
  "files": [
    {"path": "/usr/bin/olivares", "role": "binary", "mode": "0755", "managed": false},
    {"path": "/etc/olivares/olivares.env", "role": "config", "mode": "0640", "managed": false},
    {"path": "/usr/lib/systemd/system/olivares.service", "role": "unit", "mode": "0644", "managed": false}
  ],
  "account": {"user": "olivares", "group": "olivares", "user_created": $user_created, "group_created": $group_created},
  "manifest": "/var/lib/olivares/install-manifest.json"
}
EOF
) || refuse manifest-staging-failed "cannot write $olivares_stage"
chown "root:$olivares_gid" "$olivares_stage" || refuse manifest-staging-failed "cannot set the group of $olivares_stage"
chmod 0640 "$olivares_stage" || refuse manifest-staging-failed "cannot set the mode of $olivares_stage"
if [ -d "$olivares_manifest" ] && [ ! -L "$olivares_manifest" ]; then
  rm -f "$olivares_stage"
  refuse manifest-destination-not-replaceable "$olivares_manifest is a directory; move it aside (sudo mv $olivares_manifest $olivares_manifest.blocked) and run the package operation again"
fi
if [ "$(stat -c %d "$package_state_dir")" != "$(stat -c %d "${olivares_manifest%/*}")" ]; then
  # The data directory is its own volume or btrfs subvolume, where this rename cannot be atomic, and root writes in
  # the service account's directory only by descriptor. The product's helper, the one the deb/rpm/apk script runs,
  # writes and renames inside that directory and prints one line, the placed inode and mtime.
  if ! olv_placed=$(/usr/bin/olivares __place-install-manifest "$olivares_stage" "$olivares_manifest"); then
    rm -f "$olivares_stage"
    refuse manifest-placement-failed "the product could not place $olivares_manifest from $olivares_stage"
  fi
  rm -f "$olivares_stage"
  olv_placed_ino=${olv_placed%% *}
  olv_placed_mtime=${olv_placed#* }
  case "$olv_placed_ino" in
    ''|*[!0-9]*) refuse manifest-placement-failed "the product's placement helper reported '$olv_placed'" ;;
  esac
  case "$olv_placed_mtime" in
    ''|"$olv_placed"|*[!0-9_:.+-]*) refuse manifest-placement-failed "the product's placement helper reported '$olv_placed'" ;;
  esac
else
  rm -f "$package_state_dir/.mv-probe-a" "$package_state_dir/.mv-probe-b"
  : >"$package_state_dir/.mv-probe-a"
  if ! mv -T "$package_state_dir/.mv-probe-a" "$package_state_dir/.mv-probe-b" 2>/dev/null ||
    [ ! -f "$package_state_dir/.mv-probe-b" ]; then
    rm -f "$package_state_dir/.mv-probe-a" "$package_state_dir/.mv-probe-b" "$olivares_stage"
    refuse manifest-rename-unsupported "mv here has no -T (no-target-directory)"
  fi
  rm -f "$package_state_dir/.mv-probe-b"
  if ! mv -T "$olivares_stage" "$olivares_manifest"; then
    rm -f "$olivares_stage"
    refuse manifest-rename-failed "cannot rename $olivares_stage onto $olivares_manifest (a directory there?); move it aside and run the package operation again"
  fi
fi
# The root user's own record of whether this package created the account, read by the next run
# (the same first line and keys as the deb/rpm/apk scripts write).
if ! ( umask 077; rm -f "$install_state.tmp" &&
  printf 'schema=olivares.pkg-install-state/v1\ngroup_created=%s\nuser_created=%s\n' "$group_created" "$user_created" >"$install_state.tmp" &&
  mv -f "$install_state.tmp" "$install_state" ); then
  refuse install-state-write-failed "cannot write $install_state"
fi

if [ "$#" -ge 2 ]; then
  cat <<EOF
Olivares AI upgraded from $2 to $1.
The package does not restart the service. If it is running, restart it:
  sudo systemctl restart olivares
EOF
  if [ "$olivares_env_saved" = true ]; then
    echo "Your edited /etc/olivares/olivares.env is in place again (pacman had saved it as olivares.env.pacsave)."
  fi
else
  cat <<EOF
Olivares AI installed. The package does not enable or start the service.
Docs: https://docs.olivares.ai  ·  verify a release: https://docs.olivares.ai/how-to/verify-a-release/
  Check the installed files: sudo pacman -Qkk olivares
  1. Review /etc/olivares/olivares.env.
  2. Start it:   sudo systemctl enable --now olivares
  3. Open from another machine:  https://$(console_host):8443/setup
  4. One-time setup token (the journal never shows it):  sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
EOF
fi
