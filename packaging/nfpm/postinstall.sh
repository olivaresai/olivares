#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# nFPM ships this file as the Debian postinst, the RPM %post and the APK
# .post-install and .post-upgrade. Creates a hardened, no-login system user and
# the data directory. A new DEB/RPM install on a running systemd host enables and
# starts the service, so it answers at once; everywhere else (a container build, a
# chroot, Anaconda, a masked unit, APK) it does not. An RPM install that replaces another
# package of the family starts nothing: its %pre (preinstall.sh) and this script record the
# service's state, and the %posttrans (rpm-posttrans.sh) restores it once the replaced package
# is erased. DEB/RPM upgrades request a
# pre-migration snapshot and restart an active, unmasked service. Package type comes from the packaged stamp (or, for
# packages that predate the stamp, from which unit this package installed) —
# never from whether systemctl happens to be on PATH — and a closed table of the
# arguments each package manager passes:
#   systemd  configure [OLD]                       deb  install, or upgrade from OLD
#   systemd  abort-upgrade|abort-remove|abort-deconfigure ...   deb  unwind
#   systemd  N (digits; 1 = install)               rpm  install (1) or upgrade (2 or more)
#   systemd  (none)                                manual run: install effects only
#   openrc   [NEW [OLD]]                           apk  install or upgrade (the stamp decides the start)
# Any other combination is refused by name before any effect.
# A Debian upgrade treats the replaced prerm as one that predates the upgrade
# contract (and so stopped and disabled olivares) only when no prerm record names
# the old version it is given, and that version sorts before the first contract
# version by "dpkg --compare-versions". A service a deconfigure stopped is started
# again from that prerm's record only on abort-deconfigure; configure consumes the
# record without a start and prints the start instruction instead.
# On the appliance (the package-phase bridge is installed) it never starts or
# restarts the product and prints only the appliance notice: the bridge's finish
# phase owns that start.
set -eu
snapshot_request=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${snapshot_request:-}"' EXIT   # every exit, success or not

pkg_init() {
  if [ -r /usr/lib/olivares/package-init ]; then
    read -r OLIVARES_PKG_INIT < /usr/lib/olivares/package-init || return 1
    case "$OLIVARES_PKG_INIT" in
      systemd|openrc) return 0 ;;
      *) echo "error: olivares package: refused: package-init-unknown — package-init is '$OLIVARES_PKG_INIT'" >&2
         receipt unknown unknown refused:package-init-unknown; return 1 ;;
    esac
  fi
  if [ -x /etc/init.d/olivares ] && [ ! -e /usr/lib/systemd/system/olivares.service ]; then
    OLIVARES_PKG_INIT=openrc
    return 0
  fi
  if [ -e /usr/lib/systemd/system/olivares.service ] && [ ! -e /etc/init.d/olivares ]; then
    OLIVARES_PKG_INIT=systemd
    return 0
  fi
  # Only Anaconda's /run/install witnesses an installroot; /run/initramfs can persist after boot.
  if [ -d /run/install ]; then
    OLIVARES_PKG_INIT=systemd
    return 0
  fi
  echo "error: olivares package: refused: package-init-unknown — cannot determine package init from installed units" >&2
  receipt unknown unknown refused:package-init-unknown
  return 1
}

olv_script=postinstall
# --- v1 package records (fixed-order maintainer script record format).
# The same block is in every maintainer script, because nFPM ships each file alone.
# pkg-phases gets one line per record in a fixed key order (at most 512 bytes); the
# key=value records begin with schema= and the common fields (at most 1024 bytes).
# A failed write is printed, never silent, and the package action goes on.
olv_phases=/run/olivares.pkg-phases
olv_old=unknown
olv_new=unknown
olv_stopped=n/a
olv_prior=n/a
olv_pid=$$
olv_ppid=$PPID
# olv_ver VALUE: VALUE when it is [0-9A-Za-z.+~:-]{1,40}, else unknown.
olv_ver() {
  case "${1-}" in ''|*[!0-9A-Za-z.+~:-]*) echo unknown; return 0 ;; esac
  if [ "${#1}" -le 40 ]; then echo "$1"; else echo unknown; fi
}
# olv_starttime PID: field 22 of /proc/PID/stat, counted after the last ')', since the
# command name (field 2) may hold spaces and parentheses; unknown if unreadable.
olv_starttime() {
  olv_st=
  if [ -r "/proc/$1/stat" ]; then read -r olv_st 2>/dev/null <"/proc/$1/stat" || true; fi
  case "$olv_st" in *\)*) ;; *) echo unknown; return 0 ;; esac
  olv_st=${olv_st##*\)}
  set -- $olv_st
  if [ $# -lt 20 ]; then echo unknown; return 0; fi
  eval "olv_st=\${20}"
  case "$olv_st" in ''|*[!0-9]*) echo unknown ;; *) echo "$olv_st" ;; esac
}
olv_pid_start=$(olv_starttime "$olv_pid")
olv_ppid_start=$(olv_starttime "$olv_ppid")
olv_boot=unknown
if [ -r /proc/sys/kernel/random/boot_id ]; then
  olv_b=
  read -r olv_b 2>/dev/null </proc/sys/kernel/random/boot_id || true
  case "$olv_b" in
    *[!0-9a-f-]*|'') ;;
    *) if [ "${#olv_b}" -eq 36 ]; then olv_boot=$olv_b; fi ;;
  esac
fi
# batch=: copied from the bridge's file on the appliance, never minted.
olv_batch=none
if [ -x /usr/libexec/olivares/olivares-product-package-phase ]; then
  olv_batch=absent
  if [ -f /run/olivares-bridge/batch ] && [ ! -L /run/olivares-bridge/batch ]; then
    olv_v= olv_tx= olv_bn= olv_x=
    read -r olv_v olv_tx olv_bn olv_x 2>/dev/null </run/olivares-bridge/batch || olv_v=
    if [ "$olv_v" = v1 ] && [ -z "$olv_x" ] && [ "${#olv_tx}" -eq 32 ] && [ "${#olv_bn}" -le 20 ]; then
      case "$olv_tx" in
        *[!0-9a-f]*) ;;
        *) case "$olv_bn" in ''|0*|*[!0-9]*) ;; *) olv_batch="$olv_tx.$olv_bn" ;; esac ;;
      esac
    fi
  fi
fi
# olv_maint FORMAT: maintscript= for that format.
olv_maint() {
  case "$1" in
    deb) case "${DPKG_MAINTSCRIPT_NAME-}" in
           preinst|postinst|prerm|postrm) echo "$DPKG_MAINTSCRIPT_NAME" ;;
           *) echo unknown ;;
         esac ;;
    rpm|apk) echo n/a ;;
    *) echo unknown ;;
  esac
}
# olv_active STATE: the prior= value for a unit state.
olv_active() {
  case "$1" in active|inactive|failed) echo "$1" ;; *) echo unknown ;; esac
}
# receipt FORMAT ACTION RESULT: append this script's v1 line to pkg-phases.
receipt() {
  olv_f=$1
  case "$olv_f" in deb|rpm|apk) ;; *) olv_f=unknown ;; esac
  olv_a=$2
  case "$olv_a" in ''|*[!a-z-]*) olv_a=unknown ;; esac
  olv_now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  olv_line="v1 $olv_now script=$olv_script maintscript=$(olv_maint "$olv_f") format=$olv_f action=$olv_a result=$3 old=$(olv_ver "$olv_old") new=$(olv_ver "$olv_new") stopped=$olv_stopped prior=$olv_prior boot=$olv_boot pid=$olv_pid pid_start=$olv_pid_start ppid=$olv_ppid ppid_start=$olv_ppid_start batch=$olv_batch contract=upgrade-dispatch-v1"
  if [ "${#olv_line}" -ge 512 ]; then
    olv_line="v1 $olv_now script=$olv_script result=record-too-large"
  fi
  if [ -f "$olv_phases" ] && [ ! -L "$olv_phases" ]; then
    olv_size=$(wc -c <"$olv_phases" 2>/dev/null | tr -d ' ') || olv_size=0
    case "$olv_size" in ''|*[!0-9]*) olv_size=0 ;; esac
    if [ $((olv_size + ${#olv_line} + 1)) -gt 65536 ]; then
      mv -f "$olv_phases" "$olv_phases.1" 2>/dev/null || true
    fi
  fi
  if ! ( umask 077; printf '%s\n' "$olv_line" >>"$olv_phases" ) 2>/dev/null; then
    echo "olivares package: receipt-not-written $olv_phases" >&2
  fi
  return 0
}
# olv_record NAME FILE FORMAT KEY=VALUE...: write a v1 record, staged as FILE.tmp and
# moved into place; past 1024 bytes it is the short record-too-large record. A failed
# write is printed and receipted, and returns 1.
olv_record() {
  olv_rn=$1 olv_rf=$2 olv_rfmt=$3
  shift 3
  case "$olv_rfmt" in deb|rpm|apk) ;; *) olv_rfmt=unknown ;; esac
  olv_rec="schema=olivares.pkg-$olv_rn/v1
boot=$olv_boot
pid=$olv_pid
pid_start=$olv_pid_start
ppid=$olv_ppid
ppid_start=$olv_ppid_start
batch=$olv_batch
maintscript=$(olv_maint "$olv_rfmt")
format=$olv_rfmt
old=$(olv_ver "$olv_old")
new=$(olv_ver "$olv_new")
contract=upgrade-dispatch-v1"
  for olv_kv in "$@"; do
    olv_rec="$olv_rec
$olv_kv"
  done
  if [ $((${#olv_rec} + 1)) -gt 1024 ]; then
    olv_rec="schema=olivares.pkg-$olv_rn/v1
result=record-too-large"
  fi
  if ( umask 077; rm -f "$olv_rf.tmp" && printf '%s\n' "$olv_rec" >"$olv_rf.tmp" && mv -f "$olv_rf.tmp" "$olv_rf" ) 2>/dev/null; then
    return 0
  fi
  echo "olivares package: record-not-written $olv_rn" >&2
  receipt "$olv_rfmt" "${action:-unknown}" "record-not-written:$olv_rn"
  return 1
}
# olv_record_ok NAME FILE: a regular, non-link v1 record of this boot within the bound.
# Anything else is absent: stale, foreign, oversized or unknown records are never honored.
olv_record_ok() {
  [ -f "$2" ] && [ ! -L "$2" ] || return 1
  olv_rs=$(wc -c <"$2" 2>/dev/null | tr -d ' ') || return 1
  case "$olv_rs" in ''|*[!0-9]*) return 1 ;; esac
  [ "$olv_rs" -le 1024 ] || return 1
  olv_l1=
  read -r olv_l1 <"$2" || return 1
  [ "$olv_l1" = "schema=olivares.pkg-$1/v1" ] || return 1
  [ "$olv_boot" != unknown ] || return 1
  grep -qx "boot=$olv_boot" "$2"
}
# --- end of the v1 record block
# olv_exe PID: the name of the program that process runs; empty when /proc does not say.
olv_exe() {
  olv_ex=$(readlink "/proc/$1/exe" 2>/dev/null) || olv_ex=
  olv_ex=${olv_ex##*/}
  echo "${olv_ex%% (deleted)}"
}
# olv_transaction: the package manager process this script runs under, and its start time. dnf runs the
# scripts itself; apt runs dpkg, and zypper runs rpm, once per step, so for dpkg and rpm it is the
# process that runs them, unless that is a shell, which outlives the command. An edition swap keeps it
# from the removal to the install; a removal and an install made later have different ones. unknown
# when /proc does not say.
olv_transaction() {
  olv_tx_pid=$olv_ppid
  case "$(olv_exe "$olv_ppid")" in
    '') echo unknown; return 0 ;;
    dpkg|rpm)
      olv_tx_st=
      if [ -r "/proc/$olv_ppid/stat" ]; then read -r olv_tx_st 2>/dev/null <"/proc/$olv_ppid/stat" || true; fi
      case "$olv_tx_st" in *\)*) ;; *) echo unknown; return 0 ;; esac
      olv_tx_st=${olv_tx_st##*\)}
      # shellcheck disable=SC2086
      set -- $olv_tx_st
      case "${2-}" in ''|*[!0-9]*) echo unknown; return 0 ;; esac
      case "$(olv_exe "$2")" in
        '') echo unknown; return 0 ;;
        sh|ash|bash|dash|zsh|fish|csh|tcsh|ksh*|mksh|busybox) ;;
        *) olv_tx_pid=$2 ;;
      esac ;;
  esac
  olv_tx_start=$(olv_starttime "$olv_tx_pid")
  if [ "$olv_tx_start" = unknown ]; then echo unknown; else echo "$olv_tx_pid:$olv_tx_start"; fi
}
refuse() {
  echo "error: olivares package: refused: $1 — $2" >&2
  receipt "${format:-unknown}" "${action:-unknown}" "refused:$1"
  exit 1
}
is_count() {
  case "${1-}" in ''|*[!0-9]*) return 1 ;; esac
}
is_apk_version() {
  case "${1-}" in [0-9]*) ;; *) return 1 ;; esac
  case "$1" in *[!0-9A-Za-z._+~-]*) return 1 ;; esac
}

pkg_init

format=
action=
# The next steps of a fresh install, kept for the last script the package manager runs (show_last below).
next_steps=/run/olivares.pkg-next-steps
configured_old=
if [ "$OLIVARES_PKG_INIT" = openrc ]; then
  [ $# -le 2 ] || refuse argument-class-inconsistent "package-init openrc with arguments '$*' (apk passes at most two versions)"
  for olivares_arg in "$@"; do
    is_apk_version "$olivares_arg" ||
      refuse argument-class-inconsistent "package-init openrc with argument '$olivares_arg' (apk passes versions)"
  done
  format=apk
  case $# in 2) action=upgrade ;; 1) action=install ;; *) action=unspecified ;; esac
  if [ $# -eq 2 ]; then
    # APK passes NEW-VERSION OLD-VERSION to the post-upgrade (apk-tools).
    olv_new=$(olv_ver "$1")
    olv_old=$(olv_ver "$2")
  fi
elif [ $# -eq 0 ]; then
  format=unspecified action=install
else
  case "$1" in
    configure)
      format=deb configured_old=${2-}
      olv_old=$(olv_ver "$configured_old")
      # A removed package keeps its configured version (dpkg's config-files state), so its reinstall is configured with
      # that version, as an upgrade is. The removal stopped and disabled olivares; this install starts it, as the rpm's
      # does, unless the administrator had stopped or disabled it (below). preinstall.sh, which dpkg calls with
      # "install" only then, recorded it.
      olv_deb_install_record=/run/olivares.pkg-deb-install
      olv_was_deb_install=no
      olv_deb_swap=no
      if olv_record_ok deb-install "$olv_deb_install_record"; then
        olv_di_pkg=$(sed -n 's/^package=//p' "$olv_deb_install_record")
        olv_di_ver=$(sed -n 's/^version=//p' "$olv_deb_install_record")
        olv_di_old=$(sed -n 's/^old=//p' "$olv_deb_install_record")
        olv_cur_pkg=${DPKG_MAINTSCRIPT_PACKAGE:-unknown}
        case "$olv_cur_pkg" in ''|*[!A-Za-z0-9.+-]*) olv_cur_pkg=unknown ;; esac
        olv_cur_ver=
        if [ "$olv_cur_pkg" != unknown ] && command -v dpkg-query >/dev/null 2>&1; then
          olv_cur_ver=$(dpkg-query --show --showformat='${Version}' "$olv_cur_pkg" 2>/dev/null || true)
        fi
        case "$olv_cur_ver" in ''|*[!0-9A-Za-z.+~:-]*) olv_cur_ver=unknown ;; esac
        olv_cur_old=${configured_old:-none}
        case "$olv_cur_old" in ''|*[!0-9A-Za-z.+~:-]*) olv_cur_old=none ;; esac
        # dpkg gives the preinst of a first install no version, so its record says unknown.
        [ "$olv_di_ver/$olv_di_old" != unknown/none ] || olv_di_ver=$olv_cur_ver
        if [ "$olv_di_pkg" != unknown ] && [ "$olv_di_ver" != unknown ] &&
          [ "$olv_di_pkg" = "$olv_cur_pkg" ] && [ "$olv_di_ver" = "$olv_cur_ver" ] && [ "$olv_di_old" = "$olv_cur_old" ]; then
          olv_was_deb_install=yes
          [ -z "$configured_old" ] || olv_new=$olv_di_ver
          ! grep -Fqx swap=yes "$olv_deb_install_record" || olv_deb_swap=yes
        fi
      fi
      # A record that is this install's stays until the install is done, so that a configure step retried after a failure
      # (dpkg --configure -a) is still an install, and a removal after that failure knows that this install did not end
      # (preremove.sh). A first install has no OLD to compare and is an install whatever the record says.
      [ "$olv_was_deb_install" = yes ] || [ -z "$configured_old" ] || rm -f "$olv_deb_install_record"
      if [ -n "$configured_old" ] && [ "$olv_was_deb_install" != yes ]; then
        action=upgrade
      else
        action=install
      fi ;;
    abort-upgrade|abort-remove|abort-deconfigure)
      rm -f /run/olivares.pkg-deb-install
      format=deb action=$1 ;;
    triggered)
      # The deb's one trigger (packages.json, deb.triggers): the configure step of this same package activates it,
      # and dpkg runs it after the triggers of the other packages. It prints the next steps and does nothing else.
      format=deb
      [ "$#" -eq 2 ] && [ "$2" = olivares-next-steps ] ||
        refuse unknown-action "olivares declares interest in no trigger but olivares-next-steps"
      if [ -f "$next_steps" ] && [ ! -L "$next_steps" ]; then
        cat "$next_steps" || true
        rm -f "$next_steps"
      fi
      exit 0 ;;
    *)
      if [ $# -eq 1 ] && is_count "$1" && [ "$1" -ge 1 ]; then
        format=rpm
        if [ "$1" -ge 2 ]; then action=upgrade; else action=install; fi
      elif is_count "$1" || is_apk_version "$1"; then
        refuse argument-class-inconsistent "package-init systemd with arguments '$*'"
      else
        refuse argument-class-unknown "'$1' is neither a Debian postinst action nor an RPM count"
      fi
      ;;
  esac
fi

# Custody: /var/lib/olivares belongs to the service account, so root never writes,
# chowns or chmods by path inside it. The root user's own state lives in the root-owned
# /var/lib/olivares-package: it and its parent must be real directories, owned by
# the running (root) user, with no group or other write. It is created 0755 when
# absent; anything else refuses before any effect.
package_state_dir=/var/lib/olivares-package
contract_marker=$package_state_dir/scripts-contract
removed_state=$package_state_dir/removed-state
olivares_manifest=/var/lib/olivares/install-manifest.json
olivares_stage=$package_state_dir/install-manifest.json.new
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

# Detect whether this install replaces another Olivares AI package (edition swap
# olivares <-> olivares-business) or reinstalls over an existing installation/store, BEFORE
# this script writes the new manifest, install-state, or contract marker.
olv_prior_install=no
if [ -f "$contract_marker" ] || [ -f "$package_state_dir/install-state" ] ||
  [ -e "$olivares_manifest" ] || [ -f /var/lib/olivares/olivares.db ] ||
  [ -d /var/lib/olivares/postgres ]; then
  olv_prior_install=yes
fi

# The contract marker: every postinstall of this contract writes it after it
# renames the manifest into place. Its first line is the contract, then the inode
# and mtime of the manifest it placed (read from the root-owned staging name; a
# rename keeps both). Any older postinstall rewrites the manifest, which changes
# the mtime, and a copy has another inode. So the installed package's scripts
# honor the upgrade contract only when the current manifest still has both. It
# is read here, before this run replaces the manifest.
replaced_honors_contract=no
olv_marker_first=
if [ -f "$contract_marker" ] && [ ! -L "$contract_marker" ]; then
  read -r olv_marker_first <"$contract_marker" || olv_marker_first=
fi
if [ "$olv_marker_first" = upgrade-dispatch-v1 ] &&
  [ -f "$olivares_manifest" ] && [ ! -L "$olivares_manifest" ]; then
  olv_want_ino=$(sed -n 's/^manifest_ino=//p' "$contract_marker")
  olv_want_mtime=$(sed -n 's/^manifest_mtime=//p' "$contract_marker")
  olv_cur_ino=$(stat -c %i "$olivares_manifest" 2>/dev/null || true)
  olv_cur_mtime=$(stat -c %y "$olivares_manifest" 2>/dev/null | tr ' ' '_')
  if [ -n "$olv_want_ino" ] && [ "$olv_cur_ino" = "$olv_want_ino" ] &&
    [ -n "$olv_want_mtime" ] && [ "$olv_cur_mtime" = "$olv_want_mtime" ]; then
    replaced_honors_contract=yes
  fi
fi

# Create the service group + user across glibc (useradd/groupadd) and Alpine/busybox
# (addgroup/adduser) toolchains. Idempotent: skip if they already exist.
# Whether this package created them is root's own record, install-state, in the
# root-owned directory, and nothing else. A manifest left by an older package is
# never read for them: it sits in the service-owned directory, so the service
# account can replace it, and the older postinstall copied these two values from
# whatever file stood at that name. Without install-state both stay false, the
# safe side (an uninstall then keeps the account), with the receipt
# old-manifest-unread; from this run on, install-state carries them.
group_created=false
user_created=false
install_state=$package_state_dir/install-state
if [ -f "$install_state" ] && [ ! -L "$install_state" ] &&
  read -r olv_is_first <"$install_state" && [ "$olv_is_first" = schema=olivares.pkg-install-state/v1 ]; then
  if grep -qx 'group_created=true' "$install_state"; then group_created=true; fi
  if grep -qx 'user_created=true' "$install_state"; then user_created=true; fi
elif [ -e "$olivares_manifest" ] || [ -L "$olivares_manifest" ]; then
  echo "olivares package: old-manifest-unread $olivares_manifest: legacy account claims not imported; an uninstall keeps the olivares account and group" >&2
  receipt "$format" "$action" old-manifest-unread
fi
if ! getent group olivares >/dev/null 2>&1; then
  if groupadd --system olivares 2>/dev/null || addgroup -S olivares 2>/dev/null; then
    group_created=true
  fi
fi
if ! getent passwd olivares >/dev/null 2>&1; then
  if useradd --system --gid olivares --home-dir /var/lib/olivares \
          --shell /usr/sbin/nologin --comment "Olivares AI" olivares 2>/dev/null \
    || adduser -S -D -H -G olivares -h /var/lib/olivares -s /sbin/nologin olivares 2>/dev/null; then
    user_created=true
  fi
fi
# On a deb or an rpm the accounts usually exist by now: preinstall.sh creates them before the files
# are unpacked, so that they carry the owners the package declares, and records which ones it
# created. Its record of this boot is honored once and removed.
olv_accounts_record=/run/olivares.pkg-accounts
if olv_record_ok accounts "$olv_accounts_record"; then
  if grep -qx 'group_created=true' "$olv_accounts_record"; then group_created=true; fi
  if grep -qx 'user_created=true' "$olv_accounts_record"; then user_created=true; fi
fi
rm -f "$olv_accounts_record"

# BEGIN subordinate IDs
# System users get no subordinate IDs from useradd, on Debian as on RPM systems. The
# account's rootless Podman (sandboxes, container sessions) needs a range in each file
# to unpack an image's files owned by other users; retain administrator assignments on
# upgrade. Allocate outside all existing ranges, never a fixed range that might belong to
# another user. On RPM and deb, preinstall.sh allocates them before the unpack, where a
# failure refuses the install; this finds them there and changes nothing.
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
if [ "$format" = rpm ] || [ "$format" = deb ]; then
  for olv_id_kind in uids gids; do
    case "$olv_id_kind" in uids) olv_id_file=/etc/subuid ;; gids) olv_id_file=/etc/subgid ;; esac
    if [ ! -e "$olv_id_file" ]; then install -m 0644 /dev/null "$olv_id_file"; fi
    if ! grep -q '^olivares:' "$olv_id_file"; then
      olv_id_start=$(olv_subid_start "$olv_id_file") || {
        echo "error: olivares package: no 65536 free ids are left in $olv_id_file up to 4294967294, the highest there is, for the service account olivares; free a range there, or assign the account one of any size yourself (a line olivares:<first id>:<count>)" >&2
        exit 1
      }
      usermod "--add-sub$olv_id_kind" "$olv_id_start-$((olv_id_start + 65535))" olivares
    fi
  done
fi
# END subordinate IDs

mkdir -p /var/lib/olivares /etc/olivares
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
# OpenRC start-stop-daemon opens output_log after switching to command_user.
# A data-dir log was EACCES (Alpine 3.22 OpenRC 0.62.6). The packaged unit
# writes /var/log/olivares.log instead.
if [ "$OLIVARES_PKG_INIT" = openrc ]; then
  if [ ! -e /var/log/olivares.log ]; then
    : >/var/log/olivares.log
  fi
  chown "$olivares_uid:$olivares_gid" /var/log/olivares.log
  chmod 0640 /var/log/olivares.log
  log_uid=$(stat -c '%u' /var/log/olivares.log)
  if [ "$log_uid" != "$olivares_uid" ]; then
    echo "error: /var/log/olivares.log is not owned by olivares (log=$log_uid want=$olivares_uid)" >&2
    exit 1
  fi
fi
dir_uid=$(stat -c '%u' /var/lib/olivares)
if [ "$dir_uid" != "$olivares_uid" ]; then
  echo "error: data dir is not owned by olivares (dir=$dir_uid want=$olivares_uid)" >&2
  exit 1
fi
# APK ships only the example; deb and rpm ship the file itself (0640 root:olivares).
if [ "$format" = apk ] && [ ! -e /etc/olivares/olivares.env ] && [ -f /usr/share/olivares/olivares.env.example ]; then
  cp /usr/share/olivares/olivares.env.example /etc/olivares/olivares.env
fi
# On openSUSE (zypper without single_rpmtrans), replacing olivares with olivares-business
# (or back) erases the old package before installing the new one: RPM renames a modified
# /etc/olivares/olivares.env to /etc/olivares/olivares.env.rpmsave and unpacks the stock
# example at /etc/olivares/olivares.env. Restore the saved operator file only on an RPM
# install ($1 = 1), only when the saved file is a single-link regular file owned by this
# (root) user, and only when /etc/olivares/olivares.env is absent or still byte-for-byte
# the shipped example (never clobber an already-customized file with a stale .rpmsave).
olv_env_restored=no
if [ "$format" = rpm ] && [ "$action" = install ] &&
  [ -f /etc/olivares/olivares.env.rpmsave ] && [ ! -L /etc/olivares/olivares.env.rpmsave ] &&
  [ "$(stat -c %u /etc/olivares/olivares.env.rpmsave 2>/dev/null || echo -1)" = "$olivares_me" ] &&
  [ "$(stat -c %h /etc/olivares/olivares.env.rpmsave 2>/dev/null || echo 0)" = 1 ]; then
  olv_env_is_stock=no
  if [ ! -e /etc/olivares/olivares.env ] && [ ! -L /etc/olivares/olivares.env ]; then
    olv_env_is_stock=yes
  elif [ -f /etc/olivares/olivares.env ] && [ ! -L /etc/olivares/olivares.env ] &&
    [ -f /usr/share/olivares/olivares.env.example ] && [ ! -L /usr/share/olivares/olivares.env.example ]; then
    olv_cur_sum=$(sha256sum < /etc/olivares/olivares.env 2>/dev/null | awk '{print $1}') || olv_cur_sum=
    olv_ex_sum=$(sha256sum < /usr/share/olivares/olivares.env.example 2>/dev/null | awk '{print $1}') || olv_ex_sum=
    if [ -n "$olv_cur_sum" ] && [ "$olv_cur_sum" = "$olv_ex_sum" ]; then
      olv_env_is_stock=yes
    fi
  fi
  if [ "$olv_env_is_stock" = yes ]; then
    mv -f /etc/olivares/olivares.env.rpmsave /etc/olivares/olivares.env ||
      refuse env-file-restore-failed "cannot move /etc/olivares/olivares.env.rpmsave back to /etc/olivares/olivares.env"
    olv_env_restored=yes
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
  if [ "$olv_env_restored" = yes ] && command -v restorecon >/dev/null 2>&1; then
    restorecon /etc/olivares/olivares.env >/dev/null 2>&1 || true
  fi
fi

if [ "$OLIVARES_PKG_INIT" = openrc ]; then
  unit_path=/etc/init.d/olivares
  unit_mode=0755
else
  unit_path=/usr/lib/systemd/system/olivares.service
  unit_mode=0644
fi

# deb/rpm and apk upgrades share this migration. APK normally uses OpenRC, but
# preserve or replace a previous native systemd drop-in if one is present.
if [ -x /usr/share/olivares/migrate-agentops-dropin.sh ]; then
  /bin/sh /usr/share/olivares/migrate-agentops-dropin.sh /etc/systemd/system/olivares.service.d/agentops.conf
elif [ ! -d /run/install ]; then
  echo "error: olivares package: migration helper is missing: /usr/share/olivares/migrate-agentops-dropin.sh" >&2
  exit 1
fi

# Package-owned paths are listed but not marked managed: dpkg/rpm/apk removes
# them. The same v2 manifest still drives plan/preserve/purge and bounds an
# explicit data purge to the release-index install_layout.
# The manifest keeps its final name (the uninstall engine reads it there), but it is
# written complete, with its group and mode, in the root-owned staging directory,
# then moved by one rename: "mv -T" replaces whatever name the service account left
# there (a link, a FIFO, a device link, a file) without following it, and never
# moves the file into a directory. No root path operation touches the final name
# after the rename.
rm -f "$olivares_stage"
( umask 027; cat > "$olivares_stage" <<EOF
{
  "schema": "olivares.ai/local-install/v2",
  "mode": "system",
  "init": "$OLIVARES_PKG_INIT",
  "data_dir": "/var/lib/olivares",
  "config": "/etc/olivares/olivares.env",
  "files": [
    {"path": "/usr/bin/olivares", "role": "binary", "mode": "0755", "managed": false},
    {"path": "/etc/olivares/olivares.env", "role": "config", "mode": "0640", "managed": false},
    {"path": "$unit_path", "role": "unit", "mode": "$unit_mode", "managed": false}
  ],
  "account": {"user": "olivares", "group": "olivares", "user_created": $user_created, "group_created": $group_created},
  "manifest": "/var/lib/olivares/install-manifest.json"
}
EOF
) || refuse manifest-staging-failed "cannot write $olivares_stage"
chown root:olivares "$olivares_stage" || refuse manifest-staging-failed "cannot set the group of $olivares_stage"
chmod 0640 "$olivares_stage" || refuse manifest-staging-failed "cannot set the mode of $olivares_stage"
if [ -d "$olivares_manifest" ] && [ ! -L "$olivares_manifest" ]; then
  rm -f "$olivares_stage"
  refuse manifest-destination-not-replaceable "$olivares_manifest is a directory; move it aside (sudo mv $olivares_manifest $olivares_manifest.blocked) and run the package operation again"
fi
if [ "$(stat -c %d "$package_state_dir")" != "$(stat -c %d "${olivares_manifest%/*}")" ]; then
  # The appliance keeps the data directory on its own volume, where this rename cannot be atomic, and root writes in
  # the service account's directory only by descriptor. The product's helper writes and renames inside that
  # directory and prints the placed inode and mtime.
  olv_placed=
  if ! olv_placed=$(/usr/bin/olivares __place-install-manifest "$olivares_stage" "$olivares_manifest"); then
    rm -f "$olivares_stage"
    refuse manifest-placement-failed "the product could not place $olivares_manifest from $olivares_stage"
  fi
  rm -f "$olivares_stage"
  olv_placed_ino=${olv_placed%% *}
  olv_placed_mtime=${olv_placed#* }
  # One line, "INODE MTIME": the mtime is stat's %y with its blanks as "_", so any other character (a second line
  # included) is output the marker must not record.
  case "$olv_placed_ino" in
    ''|*[!0-9]*) refuse manifest-placement-failed "the product's placement helper reported '$olv_placed'" ;;
  esac
  case "$olv_placed_mtime" in
    *[!0-9_:.+-]*) refuse manifest-placement-failed "the product's placement helper reported '$olv_placed'" ;;
  esac
  [ -n "$olv_placed_mtime" ] && [ "$olv_placed_mtime" != "$olv_placed" ] ||
    refuse manifest-placement-failed "the product's placement helper reported '$olv_placed'"
else
  # "mv -T" (no target directory) is GNU coreutils on DEB and RPM; busybox on APK is
  # probed the same way. Without it the rename could move the file into a directory.
  rm -f "$package_state_dir/.mv-probe-a" "$package_state_dir/.mv-probe-b"
  : >"$package_state_dir/.mv-probe-a"
  if ! mv -T "$package_state_dir/.mv-probe-a" "$package_state_dir/.mv-probe-b" 2>/dev/null ||
    [ ! -f "$package_state_dir/.mv-probe-b" ]; then
    rm -f "$package_state_dir/.mv-probe-a" "$package_state_dir/.mv-probe-b" "$olivares_stage"
    refuse manifest-rename-unsupported "mv here has no -T (no-target-directory)"
  fi
  rm -f "$package_state_dir/.mv-probe-b"
  # A rename keeps the SELinux label the staging directory gave the file. The policy package relabels the data
  # directory only when it is in the transaction itself, so the stage gets the final name's label here, before the
  # rename: afterwards root would relabel a name the service account can replace. A host without SELinux has no label.
  if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled &&
    ! { olv_label=$(matchpathcon -n -m file "$olivares_manifest") && chcon "$olv_label" "$olivares_stage"; }; then
    echo "olivares package: could not give $olivares_manifest its SELinux label; it keeps the label of $package_state_dir until it is relabeled (restorecon $olivares_manifest)" >&2
  fi
  olv_placed_ino=$(stat -c %i "$olivares_stage")
  olv_placed_mtime=$(stat -c %y "$olivares_stage" | tr ' ' '_')
  if ! mv -T "$olivares_stage" "$olivares_manifest"; then
    rm -f "$olivares_stage"
    refuse manifest-rename-failed "cannot rename $olivares_stage onto $olivares_manifest (a directory there?); move it aside and run the package operation again"
  fi
fi
olv_record install-state "$install_state" "$format" \
  "group_created=$group_created" "user_created=$user_created" || true
# A removal gives its record the marker's time. With another time the record is not of the last removal: an install wrote
# the marker after it, of a release older than this record, whose own removal wrote none. A
# record that stays takes the time of the marker written here, so that this install, retried after a failure, still reads it.
if [ "$contract_marker" -nt "$removed_state" ] || [ "$contract_marker" -ot "$removed_state" ]; then rm -f "$removed_state" 2>/dev/null || true; fi
if ! { rm -f "$contract_marker" &&
  printf 'upgrade-dispatch-v1\nmanifest_ino=%s\nmanifest_mtime=%s\n' "$olv_placed_ino" "$olv_placed_mtime" >"$contract_marker" &&
  chmod 0644 "$contract_marker"; } 2>/dev/null; then
  refuse marker-write-failed "cannot write $contract_marker"
fi
touch -c -r "$contract_marker" "$removed_state" 2>/dev/null || true

# Keep AppArmor 4 syntax out of older hosts' profile directories. The deb ships
# it as data and activates it only where the kernel exposes the userns restriction
# and AppArmor policy is managed here: a container sees the host kernel's switch but
# no AppArmor filesystem, and the host's policy governs it (as postremove assumes).
# Load before any start/restart: an already running engine acquires it on exec.
if [ "$format" = deb ] && [ -r /proc/sys/kernel/apparmor_restrict_unprivileged_userns ] &&
  [ -d /sys/kernel/security/apparmor ]; then
  apparmor_profile=/etc/apparmor.d/usr.bin.olivares
  if [ -e "$apparmor_profile" ] || [ -L "$apparmor_profile" ]; then
    if [ ! -f "$apparmor_profile" ] || [ -L "$apparmor_profile" ]; then
      refuse apparmor-profile-unsafe "$apparmor_profile must be a regular file, not a link"
    fi
  fi
  command -v apparmor_parser >/dev/null 2>&1 ||
    refuse apparmor-parser-missing "install apparmor, then retry the package configuration"
  install -m 0644 /usr/share/olivares/apparmor/usr.bin.olivares "$apparmor_profile" ||
    refuse apparmor-install-failed "cannot install $apparmor_profile"
  apparmor_parser -r -W -T "$apparmor_profile" ||
    refuse apparmor-load-failed "cannot load $apparmor_profile; repair AppArmor and retry the package configuration"
fi

upgrade_stamp=/run/olivares.pkg-upgrade-was-active
upgrade_state=/run/olivares.pkg-upgrade-state
deconfigured=/run/olivares.pkg-deconfigured
pending=/run/olivares.pkg-pending
replaced=/run/olivares.pkg-replaced
upgraded=/run/olivares.pkg-upgraded
package_phase=/usr/libexec/olivares/olivares-product-package-phase
# The first release whose prerm honors the upgrade contract; "~" sorts before
# any of its pre-releases.
first_contract_version='1.0.0~'

# RPM installs this package before it erases the package it replaces ("dnf swap olivares
# olivares-business", or back): that package's %preun then runs with $1 = 0, after this step, and
# stops and disables olivares as for a removal, and its %postun removes the package state. This
# package's %pre (preinstall.sh) saw the replacement before the files were unpacked and recorded the
# state olivares had then. Its record, of this boot and of this transaction (written under the same
# package manager process), is read here and written again with what this step adds: the accounts
# the product created and the manifest it placed. This package's %posttrans (rpm-posttrans.sh)
# restores that state once the erase is done. Nothing is started, given a user manager or claimed
# here, on the appliance too. A record of another transaction is dropped.
rpm_replacing=no
prior_enabled=unknown
prior_active=unknown
prior_linger=unknown
if [ "$format" = rpm ]; then
  if [ "$action" = install ] && [ "$OLIVARES_PKG_INIT" = systemd ] &&
    olv_record_ok replaced "$replaced" && grep -qx 'stage=preinstall' "$replaced" &&
    [ "$olv_ppid_start" != unknown ] &&
    [ "$(sed -n 's/^ppid=//p' "$replaced")" = "$olv_ppid" ] &&
    [ "$(sed -n 's/^ppid_start=//p' "$replaced")" = "$olv_ppid_start" ]; then
    rpm_replacing=yes
    prior_enabled=$(sed -n 's/^enabled=//p' "$replaced")
    prior_active=$(sed -n 's/^active=//p' "$replaced")
    prior_linger=$(sed -n 's/^linger=//p' "$replaced")
    case "$prior_enabled" in ''|*[!a-z-]*) prior_enabled=unknown ;; esac
    case "$prior_active" in ''|*[!a-z-]*) prior_active=unknown ;; esac
    case "$prior_linger" in yes|no) ;; *) prior_linger=unknown ;; esac
  fi
  rm -f "$replaced"
  if [ "$rpm_replacing" = yes ]; then
    olv_record replaced "$replaced" rpm stage=postinstall "enabled=$prior_enabled" "active=$prior_active" \
      "linger=$prior_linger" "group_created=$group_created" "user_created=$user_created" \
      "manifest_ino=$olv_placed_ino" "manifest_mtime=$olv_placed_mtime" || rpm_replacing=unrecorded
  fi
fi

unit_enabled=unknown
unit_active=unknown
if [ "$OLIVARES_PKG_INIT" = systemd ] && command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  # A user manager for the service account lets the engine give each session its own
  # systemd scope, with the memory and task ceilings. Without it the install still
  # completes, sessions start without the ceilings and the engine says why; this says it
  # here too, with the step that gives them. Only for the account this package created:
  # uninstall releases that manager again, and an account that was here before is not
  # ours to change. A replacement keeps the linger it had: the %posttrans gives it back.
  if [ "$user_created" = true ] && [ "$rpm_replacing" = no ]; then
    olv_linger='loginctl is not installed'
    if command -v loginctl >/dev/null 2>&1; then
      if olv_linger=$(loginctl enable-linger olivares 2>&1); then
        olv_linger=
      else
        olv_linger=$(printf '%s' "loginctl enable-linger olivares: ${olv_linger:-failed}" | tr '\n' ' ')
      fi
    fi
    [ -z "$olv_linger" ] || echo "olivares package: no-user-manager — the olivares account has no user manager ($olv_linger), so sessions start without their memory and task ceilings; give it one: sudo loginctl enable-linger olivares && sudo systemctl restart olivares (olivares doctor: session-ceilings)" >&2
  fi
  unit_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
  unit_active=$(systemctl is-active olivares 2>/dev/null || true)
  case "$unit_enabled" in ''|*[!a-z-]*) unit_enabled=unknown ;; esac
  case "$unit_active" in ''|*[!a-z-]*) unit_active=unknown ;; esac
fi

# The Debian records of this transaction are read, then consumed: configure and
# abort-upgrade end an upgrade; configure and abort-deconfigure end a deconfigure.
record_old=
deconfigured_active=no
if [ "$format" = deb ]; then
  if olv_record_ok upgrade-state "$upgrade_state"; then
    record_old=$(sed -n 's/^old=//p' "$upgrade_state")
    [ "$record_old" != unknown ] || record_old=
  fi
  case "$action" in
    install|upgrade|abort-upgrade) rm -f "$upgrade_state" ;;
  esac
  # Only abort-deconfigure honors the deconfigure record; configure (install or
  # upgrade) and abort-upgrade consume it without a start.
  case "$action" in
    install|upgrade|abort-upgrade|abort-deconfigure)
      if olv_record_ok deconfigured "$deconfigured" && grep -qx 'active=active' "$deconfigured"; then
        deconfigured_active=yes
      fi
      rm -f "$deconfigured" ;;
  esac
fi

# write_pending CONDITION REASON PRIOR INSTRUCTION: the visible pending record.
write_pending() {
  olv_record pending "$pending" "$format" \
    "condition=$1" "reason=$2" "prior=$3" "instruction=$4" || true
}

# Check whether this host stores its data in PostgreSQL and is missing the prerequisites for
# a pre-migration snapshot (--admin-dsn without --allow-privileged-db-role, or pg_dump).
# Mirrors preinstall.sh's olv_pg_guard. Returns 1 and sets olv_pg_missing_why when missing.
olv_pg_missing_why=
olv_pg_snapshot_missing() {
  olv_g_args=
  if [ -r /etc/olivares/olivares.env ]; then
    while IFS= read -r olv_g_line || [ -n "$olv_g_line" ]; do
      olv_g_line=${olv_g_line#"${olv_g_line%%[![:blank:]]*}"}
      case "$olv_g_line" in
        OLIVARES_EXTRA_ARGS=*)
          olv_g_args=${olv_g_line#OLIVARES_EXTRA_ARGS=}
          case "$olv_g_args" in
            \"*\") olv_g_args=${olv_g_args#\"}; olv_g_args=${olv_g_args%\"} ;;
            \'*\') olv_g_args=${olv_g_args#\'}; olv_g_args=${olv_g_args%\'} ;;
          esac ;;
      esac
    done </etc/olivares/olivares.env
  fi
  olv_g_data=/var/lib/olivares
  olv_g_engine=
  olv_g_dsn=
  olv_g_admin=
  olv_g_priv=no
  olv_g_want=
  set -f
  # shellcheck disable=SC2086
  set -- $olv_g_args
  set +f
  for olv_g_a in "$@"; do
    if [ -n "$olv_g_want" ]; then
      case "$olv_g_want" in
        engine) olv_g_engine=$olv_g_a ;;
        dsn) olv_g_dsn=$olv_g_a ;;
        admin) olv_g_admin=$olv_g_a ;;
        data) olv_g_data=$olv_g_a ;;
      esac
      olv_g_want=
      continue
    fi
    case "$olv_g_a" in
      --engine=*) olv_g_engine=${olv_g_a#--engine=} ;;
      --engine) olv_g_want='engine' ;;
      --dsn=*) olv_g_dsn=${olv_g_a#--dsn=} ;;
      --dsn) olv_g_want='dsn' ;;
      --admin-dsn=*) olv_g_admin=${olv_g_a#--admin-dsn=} ;;
      --admin-dsn) olv_g_want='admin' ;;
      --data-dir=*) olv_g_data=${olv_g_a#--data-dir=} ;;
      --data-dir) olv_g_want='data' ;;
      --allow-privileged-db-role | --allow-privileged-db-role=1 | --allow-privileged-db-role=t | --allow-privileged-db-role=T | \
        --allow-privileged-db-role=true | --allow-privileged-db-role=TRUE | --allow-privileged-db-role=True) olv_g_priv=yes ;;
      --allow-privileged-db-role=*) olv_g_priv=no ;;
    esac
  done
  olv_g_pg=no
  if [ "$olv_g_engine" = postgres ]; then olv_g_pg=yes; fi
  if [ -z "$olv_g_dsn" ] && [ -d "$olv_g_data/postgres" ]; then
    olv_g_pg=yes
    if [ -z "$olv_g_admin" ] && [ -f "$olv_g_data/postgres/admin.dsn" ]; then olv_g_admin=saved; fi
  fi
  if [ "$olv_g_pg" != yes ]; then return 0; fi
  if [ -z "$olv_g_admin" ] && [ "$olv_g_priv" = no ]; then
    olv_pg_missing_why=pg-admin-dsn-missing
    return 1
  fi
  if ! ( PATH="$PATH:/usr/local/sbin:/usr/local/bin"; command -v pg_dump >/dev/null 2>&1 ); then
    olv_pg_missing_why=pg-dump-missing
    return 1
  fi
  return 0
}

# On the appliance, the product transaction owner publishes this request before the package
# transaction, with the digest of the read-only data snapshot it took then, and holds the lock on
# the root-only snapshot directory until the transaction ends (the package state directory is
# world-readable, so any local user could hold a lock on it). Keep that identity while the lock is
# held and the completed snapshot exists. Any other request, such as one left by an earlier owner
# transaction under a later plain rpm or dnf upgrade, is minted below.
# Request a conditional pre-migration snapshot on every systemd upgrade AND on every
# install over prior package/data state (edition swap or reinstall of a removed package).
# Maintainer postinst cannot reliably tell from arguments alone whether the target schema
# needs a migration (for example, dpkg passes `configure <old-version>` without exporting
# a new-version env var, and an edition swap or removed-package reinstall enters as an
# install), so the engine decides strictly read-only at start (StoreNeedsMigration) and
# takes the snapshot only when a migration or guard transition is actually pending.
need_snapshot=no
snapshot_prefix=upgrade-snapshot.if-needed.
if [ "$OLIVARES_PKG_INIT" = systemd ]; then
  if [ "$action" = upgrade ]; then
    need_snapshot=yes
  elif [ "$action" = install ] && { [ "$rpm_replacing" != no ] || [ "$olv_prior_install" = yes ]; }; then
    need_snapshot=yes
  fi
fi
pretransaction_request=no
if [ "$need_snapshot" = yes ] &&
  [ -f "$package_state_dir/upgrade-snapshot" ] && [ ! -L "$package_state_dir/upgrade-snapshot" ] &&
  [ -d /var/lib/olivares-snapshots ] && [ ! -L /var/lib/olivares-snapshots ] &&
  command -v flock >/dev/null 2>&1 && ! flock -n /var/lib/olivares-snapshots true; then
  olv_request=
  read -r olv_request <"$package_state_dir/upgrade-snapshot" || olv_request=
  olv_digest=${olv_request#upgrade-snapshot.}
  case "$olv_digest" in
    *[!0-9a-f]*) ;;
    *)
      if [ "$olv_digest" != "$olv_request" ] && [ "${#olv_digest}" -eq 32 ] &&
        [ -d "/var/lib/olivares-snapshots/$olv_digest" ] && [ ! -L "/var/lib/olivares-snapshots/$olv_digest" ]; then
        pretransaction_request=yes
      fi ;;
  esac
fi
# The installed binary consumes this request with its resolved store configuration,
# before opening/migrating the store. Keep it outside the service-owned data tree;
# the completed snapshot lives under that installation's backups/pre-upgrade.
if [ "$OLIVARES_PKG_INIT" = systemd ] && [ "$action" = install ] && [ "$need_snapshot" = no ]; then
  rm -f "$package_state_dir/upgrade-snapshot"
fi
if [ "$need_snapshot" = yes ] && [ "$pretransaction_request" = no ]; then
  snapshot_request=$(mktemp "$package_state_dir/${snapshot_prefix}XXXXXXXX") ||
    refuse snapshot-request-failed "cannot stage a pre-migration snapshot request"
  if ! { printf '%s\n' "${snapshot_request##*/}" >"$snapshot_request" &&
    chmod 0644 "$snapshot_request" &&
    sync "$snapshot_request" &&
    mv -T "$snapshot_request" "$package_state_dir/upgrade-snapshot" &&
    sync "$package_state_dir" && sync "${package_state_dir%/*}"; }; then
    rm -f "$snapshot_request"
    refuse snapshot-request-failed "cannot publish the pre-migration snapshot request"
  fi
  # SELinux creates the request with the package state directory's label, which the engine may not read; its file
  # context gives it the one type the engine reads. A host without SELinux has nothing to relabel.
  if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled && command -v restorecon >/dev/null 2>&1 &&
    ! restorecon "$package_state_dir/upgrade-snapshot"; then
    echo "olivares package: could not relabel $package_state_dir/upgrade-snapshot; under SELinux the engine refuses its first start after this upgrade (restorecon $package_state_dir/upgrade-snapshot, then start it)" >&2
  fi
fi

olivares_started=no # yes once this script itself started or restarted the service
if [ -x "$package_phase" ]; then
  # The appliance: the package-phase bridge recorded the prior state before any
  # prerm and its finish phase is the only owner of the product start. This
  # script never starts or restarts the product here, even after an APK stop or
  # a deconfigure.
  olivares_prior="$unit_enabled/$unit_active"
  if [ "$OLIVARES_PKG_INIT" = openrc ]; then
    if [ -f "$upgrade_stamp" ]; then olivares_prior=active-before-upgrade; else olivares_prior=unknown; fi
  fi
  if [ "$deconfigured_active" = yes ]; then
    olivares_prior=active-before-deconfigure
  fi
  write_pending package_recovery_required product-start-owned-by-package-phase \
    "$olivares_prior" "$package_phase status-v1"
  cat <<EOF
Olivares AI: this appliance's package phase owner ($package_phase finish-v1)
  starts or restarts olivares after the package transaction; this package did not.
  Pending: package_recovery_required until that phase completes. Status: $package_phase status-v1
  If it does not complete, repair from the appliance console (tty1).
EOF
else
  if [ "$OLIVARES_PKG_INIT" = openrc ] && [ -f "$upgrade_stamp" ]; then
    if command -v rc-service >/dev/null 2>&1; then
      rc-service olivares start
      olivares_started=yes
    fi
    rm -f "$upgrade_stamp"
  fi
  if [ "$deconfigured_active" = yes ] && [ "$OLIVARES_PKG_INIT" = systemd ]; then
    case "$unit_enabled" in
      masked|masked-runtime) ;;
      *)
        if [ "$action" = abort-deconfigure ]; then
          # The deconfigure is undone: the service it stopped runs again.
          if command -v systemctl >/dev/null 2>&1; then
            systemctl start olivares
            unit_active=active
          fi
        elif [ "$action" = install ] || [ "$action" = upgrade ]; then
          echo "Olivares AI: olivares was stopped when it was deconfigured; start it with: systemctl start olivares"
        fi ;;
    esac
  fi
  if [ "$format" = deb ] && [ "$action" = upgrade ]; then
    if [ -n "$record_old" ] && [ "$record_old" = "$configured_old" ]; then
      : # This transaction's prerm honored the upgrade contract: nothing changed.
    elif command -v dpkg >/dev/null 2>&1 &&
      dpkg --compare-versions "$configured_old" lt "$first_contract_version"; then
      # The replaced version predates the contract: its prerm ran "uninstall
      # --preserve" (stop and disable), and its postrm removed the only trace, so
      # the prior state is unknown and nothing is restored. An enabled unit shows
      # the disable did not happen; a masked one is never unmasked.
      case "$unit_enabled" in
        enabled|masked|masked-runtime|unknown) ;;
        *)
          olivares_instruction='if olivares was enabled before this upgrade: systemctl enable --now olivares; if it was running but not enabled: systemctl start olivares'
          write_pending legacy-prerm-upgrade replaced-prerm-stopped-and-disabled unknown "$olivares_instruction"
          cat <<EOF
Olivares AI: the previously configured version $configured_old predates the upgrade contract
  (first contract version ${first_contract_version%\~}). Its prerm stops and disables olivares and
  records nothing, so the prior state is unknown and nothing was restored.
  Pending: legacy-prerm-upgrade ($pending)
  $olivares_instruction
EOF
          ;;
      esac
    fi
  elif [ "$format" = rpm ] && [ "$action" = upgrade ] && [ "$replaced_honors_contract" = no ]; then
    # RPM runs this %post before the replaced package's %preun. When no fresh contract
    # marker vouches for the installed package's scripts (an image whose manifest was
    # rewritten after its install, or a package state an edition swap removed), that
    # %preun may stop and disable olivares after this point, or leave the previous
    # binary running. Record the state before it; this package's %posttrans, which runs
    # once every %preun and %postun is done, puts the enablement back and restarts a
    # service that ran, whatever the replaced scripts did. A current %preun withdraws
    # the pending record; the %posttrans record stays, because the restart is still owed.
    olivares_instruction=
    case "$unit_enabled/$unit_active" in
      enabled/active) olivares_instruction='systemctl enable --now olivares' ;;
      enabled/*) olivares_instruction='systemctl enable olivares' ;;
      # disable keeps these enablement states (or, for linked, cannot be undone by the
      # package unit); only the stop needs undoing.
      disabled/active|static/active|indirect/active|enabled-runtime/active|linked/active|linked-runtime/active)
        olivares_instruction='systemctl start olivares' ;;
      # disabled, static, indirect, enabled-runtime and linked while inactive, and
      # every masked state: nothing to restore.
    esac
    if [ -n "$olivares_instruction" ]; then
      write_pending replaced-package-may-disable replaced-preun-may-stop-and-disable \
        "$unit_enabled/$unit_active" "$olivares_instruction"
      olv_record upgraded "$upgraded" rpm stage=postinstall "enabled=$unit_enabled" "active=$unit_active" || true
      cat <<EOF
Olivares AI: olivares was $unit_enabled/$unit_active before this upgrade, and nothing shows that the
  installed package's scripts postdate the upgrade contract (its contract marker does not match the install
  manifest): if its %preun predates the upgrade contract, it may stop or disable olivares.
  Pending: replaced-package-may-disable ($pending, withdrawn by a current %preun)
  The end of this transaction puts that state back and restarts olivares on this package's binary.
  If systemctl then still reports it stopped or disabled: $olivares_instruction
EOF
    fi
  fi
  # On every upgrade, an enabled olivares-edition-switch.path that an earlier release left failed
  # (its service's start limit refused a start: unit-start-limit-hit, and the path unit stopped
  # watching) is cleared and restarted, so it watches again under the new units. A disabled or masked
  # path unit is the administrator's decision and is left as it is. This comes before the engine restarts
  # below: its license renewal at that start is then heard.
  if [ "$action" = upgrade ] && [ "$OLIVARES_PKG_INIT" = systemd ] && [ "$format" != unspecified ] &&
    [ ! -d /run/install ] && command -v systemctl >/dev/null 2>&1 &&
    [ ! -x /usr/libexec/olivares/olivares-entitled-repo ] &&
    [ -f /usr/lib/systemd/system/olivares-edition-switch.path ]; then
    case "$(systemctl is-system-running 2>/dev/null || true)/$(systemctl is-enabled olivares-edition-switch.path 2>/dev/null || true)/$(systemctl is-active olivares-edition-switch.path 2>/dev/null || true)" in
      offline/*|unknown/*|/*) ;;
      */enabled/active|*/enabled/failed)
        systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
        systemctl restart olivares-edition-switch.path >/dev/null 2>&1 ||
          echo "Olivares AI: olivares-edition-switch.path did not restart; see: systemctl status olivares-edition-switch.path" >&2 ;;
    esac
  fi
  if [ "$action" = upgrade ] && [ "$unit_active" = active ]; then
    case "$unit_enabled" in
      masked|masked-runtime|unknown) ;;
      *)
        # A pre-contract RPM %preun would stop the service after this %post.
        # Preserve its existing recovery notice instead of claiming a restart.
        if [ "$format" != rpm ] || [ "$replaced_honors_contract" = yes ]; then
          systemctl try-restart olivares ||
            refuse restart-failed "snapshot requested; inspect journalctl -u olivares and repair the cause, then retry the package configuration and run: systemctl start olivares"
          olivares_started=yes
          if [ "$need_snapshot" = yes ]; then
            echo "Olivares AI: restart requested; boot must snapshot the store before migrations. Check readiness and journalctl -u olivares."
          else
            echo "Olivares AI: restart requested. Check readiness and journalctl -u olivares."
          fi
        fi ;;
    esac
  fi
  # Consume any boot-scoped swap-state record written by a replaced package's preremove
  # (apt/dpkg or zypper edition swap) so the operator's prior enablement and running state for
  # both olivares.service and olivares-edition-switch.path are preserved across the swap. A record
  # of another transaction is a plain removal's: this is then a new install, which starts olivares
  # unless a Debian removal found it disabled (next). A Debian swap that another transaction ends
  # (dpkg --configure -a) is known by its preinst's record.
  olv_swap_record=/run/olivares.pkg-swap-state
  olv_has_swap_state=no
  olv_swap_enabled=unknown
  olv_swap_active=unknown
  olv_swap_path_present=no
  olv_swap_path_enabled=absent
  olv_swap_path_active=absent
  if [ "$action" = install ] && [ "$rpm_replacing" = no ] && [ "$OLIVARES_PKG_INIT" = systemd ] &&
    { [ "$format" = deb ] || [ "$format" = rpm ]; } &&
    olv_record_ok swap-state "$olv_swap_record" && grep -qx "format=$format" "$olv_swap_record" &&
    { [ "${olv_deb_swap:-no}" = yes ] || { olv_swap_tx=$(olv_transaction) && [ "$olv_swap_tx" != unknown ] &&
      grep -qx "transaction=$olv_swap_tx" "$olv_swap_record"; }; }; then
    olv_has_swap_state=yes
    olv_swap_enabled=$(sed -n 's/^enabled=//p' "$olv_swap_record")
    olv_swap_active=$(sed -n 's/^active=//p' "$olv_swap_record")
    olv_swap_path_present=$(sed -n 's/^path_present=//p' "$olv_swap_record")
    olv_swap_path_enabled=$(sed -n 's/^path_enabled=//p' "$olv_swap_record")
    olv_swap_path_active=$(sed -n 's/^path_active=//p' "$olv_swap_record")
    case "$olv_swap_enabled" in ''|*[!a-z-]*) olv_swap_enabled=unknown ;; esac
    case "$olv_swap_active" in ''|*[!a-z-]*) olv_swap_active=unknown ;; esac
    # Only an inactive service was stopped by someone. Between two tries of Restart=on-failure (a
    # database not up yet) systemd says activating, and after a crash failed: this install starts it.
    # A state systemctl could not tell keeps nothing back either.
    case "$olv_swap_active" in inactive|deactivating) ;; *) olv_swap_active=active ;; esac
    if [ "$olv_swap_enabled" = unknown ]; then olv_swap_enabled=enabled olv_swap_active=active; fi
    case "$olv_swap_path_present" in yes|no) ;; *) olv_swap_path_present=no ;; esac
    case "$olv_swap_path_enabled" in ''|*[!a-z-]*) olv_swap_path_enabled=unknown ;; esac
    case "$olv_swap_path_active" in ''|*[!a-z-]*) olv_swap_path_active=unknown ;; esac
  fi
  case "$action" in
    install|upgrade|abort-upgrade|abort-remove|abort-deconfigure)
      rm -f "$olv_swap_record" ;;
  esac
  # What an earlier removal found, for a Debian install that is no swap (preremove.sh): a service the administrator had
  # disabled is not enabled, and it starts only if it ran. An enabled one starts, as on a first install, and so does one
  # whose removal recorded nothing, as a release older than the record does. A swap's removal writes both records at once. The
  # swap's is then the one that counts: it also says whether an enabled service was stopped, and what the path unit was.
  olivares_verb='enable --now'
  olivares_kept=
  if [ "$olv_has_swap_state" = no ] && [ "$format" = deb ] && [ "$action" = install ] && [ -f "$removed_state" ] && [ ! -L "$removed_state" ] &&
    read -r olv_removed_first <"$removed_state" && [ "$olv_removed_first" = schema=olivares.pkg-removed-state/v1 ] &&
    grep -qx 'enabled=disabled' "$removed_state"; then
    if grep -Eqx 'active=(active|activating|reloading)' "$removed_state"; then
      olivares_verb=start olivares_kept=running
    else
      olivares_kept=stopped
    fi
  fi

  # A new install on a running systemd host starts the service; a replacement (above) does not.
  # When replacing another edition on apt/dpkg or zypper, restore the exact enabled/active state
  # recorded before the replaced package's preremove stopped and disabled the units.
  # is-system-running answers "offline" in a chroot or a container build; /run/install is
  # Anaconda's installroot. On a manual Debian edition swap over PostgreSQL without --admin-dsn
  # or pg_dump, keep the new package installed and enabled (unless previously disabled), leave
  # olivares stopped so data stays untouched and unmigrated, and print one recovery message below.
  olivares_pg_deferred=
  if [ "$action" = install ] && [ "$OLIVARES_PKG_INIT" = systemd ] && [ "$format" != unspecified ] &&
    [ "$rpm_replacing" = no ] && [ ! -d /run/install ] && command -v systemctl >/dev/null 2>&1; then
    case "$(systemctl is-system-running 2>/dev/null || true)/$unit_enabled" in
      offline/*|unknown/*|/*|*/masked|*/masked-runtime) olivares_kept= ;;
      *)
        if [ "$format" = deb ] && [ "$olv_prior_install" = yes ] &&
          { { [ -n "${DPKG_MAINTSCRIPT_PACKAGE-}" ] && [ "$DPKG_MAINTSCRIPT_PACKAGE" != olivares ]; } ||
            { [ -n "$configured_old" ] && [ "$olv_old" != "$olv_new" ]; }; } &&
          ! olv_pg_snapshot_missing; then
          # What was disabled stays disabled: by the swap's record, or by the removal's.
          if [ "$olv_has_swap_state" = yes ]; then olv_pg_enable=$olv_swap_enabled
          elif [ -n "$olivares_kept" ]; then olv_pg_enable=disabled
          else olv_pg_enable=enabled; fi
          [ "$olv_pg_enable" != enabled ] || systemctl enable olivares >/dev/null 2>&1 || true
          olivares_pg_deferred=$olv_pg_missing_why
        elif [ "$olivares_kept" = stopped ]; then
          : # The last lines say how to start it.
        elif [ "$olv_has_swap_state" = yes ]; then
          case "$olv_swap_enabled/$olv_swap_active" in
            enabled/active)
              if systemctl enable --now olivares; then
                olivares_started=yes
              else
                echo "Olivares AI: the service did not start; see: journalctl -u olivares" >&2
              fi ;;
            enabled/*)
              systemctl enable olivares >/dev/null 2>&1 || true ;;
            */active)
              if systemctl start olivares; then
                olivares_started=yes
              else
                echo "Olivares AI: the service did not start; see: journalctl -u olivares" >&2
              fi ;;
          esac
        # A start that fails must not fail the install: dpkg would leave the package half-configured.
        # shellcheck disable=SC2086
        elif systemctl $olivares_verb olivares; then
          olivares_started=yes
          [ "$olivares_kept" != running ] ||
            echo "Olivares AI: olivares runs and is not enabled, as before the removal. To start it at every boot: sudo systemctl enable olivares"
        else
          echo "Olivares AI: the service did not start; see: journalctl -u olivares" >&2
        fi
        # Enable or restore the non-appliance edition switcher path unit (never on Olivares AI Server).
        # Clear any failed state left by a replaced earlier package (for example a DEB edition
        # swap over an earlier release whose start limit failed the path unit), while preserving an
        # administrator's disabled, stopped or masked choice on a swap from a current package.
        if [ ! -x /usr/libexec/olivares/olivares-entitled-repo ] &&
          [ -f /usr/lib/systemd/system/olivares-edition-switch.path ]; then
          case "$(systemctl is-enabled olivares-edition-switch.path 2>/dev/null || true)" in
            masked|masked-runtime) ;;
            *)
              if [ "$olv_has_swap_state" = yes ] && [ "$olv_swap_path_present" = yes ]; then
                case "$olv_swap_path_enabled/$olv_swap_path_active" in
                  enabled/active|enabled/failed)
                    systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
                    systemctl enable --now olivares-edition-switch.path >/dev/null 2>&1 || true ;;
                  enabled/*)
                    systemctl enable olivares-edition-switch.path >/dev/null 2>&1 || true ;;
                  */active)
                    systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
                    systemctl restart olivares-edition-switch.path >/dev/null 2>&1 || true ;;
                esac
              else
                systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
                systemctl enable --now olivares-edition-switch.path >/dev/null 2>&1 || true
              fi ;;
          esac
          if [ -d "$package_state_dir" ] && [ ! -L "$package_state_dir" ]; then
            : >"$package_state_dir/edition-switch-path-configured" 2>/dev/null || true
          fi
        fi ;;
    esac
  fi
  # On upgrades from releases prior to olivares-edition-switch.path,
  # enable the path unit once while honoring any later sysadmin disable/mask decision.
  if [ "$action" = upgrade ] && [ "$OLIVARES_PKG_INIT" = systemd ] && [ "$format" != unspecified ] &&
    [ ! -d /run/install ] && command -v systemctl >/dev/null 2>&1 &&
    [ ! -x /usr/libexec/olivares/olivares-entitled-repo ] &&
    [ -f /usr/lib/systemd/system/olivares-edition-switch.path ] &&
    [ ! -e "$package_state_dir/edition-switch-path-configured" ]; then
    case "$(systemctl is-system-running 2>/dev/null || true)" in
      offline|unknown|'') ;;
      *)
        case "$(systemctl is-enabled olivares-edition-switch.path 2>/dev/null || true)" in
          masked|masked-runtime) ;;
          *)
            systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
            systemctl enable --now olivares-edition-switch.path >/dev/null 2>&1 || true ;;
        esac
        if [ -d "$package_state_dir" ] && [ ! -L "$package_state_dir" ]; then
          : >"$package_state_dir/edition-switch-path-configured" 2>/dev/null || true
        fi ;;
    esac
  fi
fi
# Neither name may fail an install that is done, whatever root put there.
rm -f "$removed_state" /run/olivares.pkg-deb-install 2>/dev/null || true
receipt "$format" "$action" ok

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

# show_last: standard input is the closing message of an install, which holds what the person needs next: the address
# of the console and the command for the one-time setup token. Printed here, it is followed by the output of other
# packages' triggers (man-db, libc-bin, ufw) or scripts and leaves the screen. So the last script that the package
# manager runs for this package prints it: the deb's own trigger, or the rpm's %posttrans (rpm-posttrans.sh). It holds
# no secret. An apk has no such script, a deb may be built without the trigger, and /run may be missing: then the
# message is printed here.
show_last() {
  olv_message=$(cat)
  olv_later=no
  case "$format" in
    deb)
      case "$(dpkg-query --control-path "${DPKG_MAINTSCRIPT_PACKAGE:-olivares}" triggers 2>/dev/null || true)" in
        */*triggers) olv_later=yes ;;
      esac ;;
    rpm) olv_later=yes ;;
  esac
  if [ "$olv_later" = yes ] && ( umask 077; printf '%s\n' "$olv_message" >"$next_steps" ) 2>/dev/null; then
    [ "$format" != deb ] || dpkg-trigger --no-await olivares-next-steps 2>/dev/null || olv_later=no
    [ "$olv_later" = no ] || return 0
    rm -f "$next_steps"
  fi
  printf '%s\n' "$olv_message"
}

# Every install message says where a package user reads on, and the check of the installed files
# their package manager has. Verifying a release (its signature and provenance) is done on the downloaded files, as
# the docs page says; the source tree's scripts/verify-release.sh is not in the package. The check names the package
# that is installed, which is olivares or another edition's package that replaces it: dpkg gives the script its
# package's name, and rpm gives none, so the rpm check finds the package by the binary it owns.
docs_line() {
  echo "Docs: https://docs.olivares.ai  ·  verify a release: https://docs.olivares.ai/how-to/verify-a-release/"
  case "$format" in
    deb)
      olv_package=${DPKG_MAINTSCRIPT_PACKAGE:-olivares}
      case "$olv_package" in ''|*[!a-z0-9.+-]*) olv_package=olivares ;; esac
      echo "  Check the installed files: sudo dpkg --verify $olv_package" ;;
    rpm) echo "  Check the installed files: sudo rpm -Vf /usr/bin/olivares" ;;
  esac
}

# The host firewall decides which machines reach the console; the package opens nothing: IT decides. It ships the
# ports as firewalld's olivares service (/usr/lib/firewalld/services/olivares.xml) and as ufw's «Olivares AI»
# application profile (/etc/ufw/applications.d/olivares, deb; ufw reads its profiles at each command), and when the
# running firewall admits neither, says the one command that does.
#
# A running firewalld reads its service directories when it starts or reloads, not when a file appears there (the
# firewalld of AlmaLinux 10 answered the notice's command with INVALID_SERVICE until a reload). When it does not know
# the olivares service yet, it is reloaded once, as Fedora's %firewalld_reload does for a package that ships a service:
# the reload loads the file and adds no rule. A firewalld that knows the service, or is not running, is left alone.
firewall_load() {
  command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1 || return 0
  firewall-cmd --info-service=olivares >/dev/null 2>&1 && return 0
  firewall-cmd --reload >/dev/null 2>&1 ||
    echo "Olivares AI: firewalld did not reload; it knows the olivares service after: sudo firewall-cmd --reload" >&2
}

firewall_notice() {
  if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
    fw_zones=$(firewall-cmd --get-active-zones 2>/dev/null | sed -n 's/^\([^[:space:]][^[:space:]]*\).*/\1/p')
    [ -n "$fw_zones" ] || fw_zones=$(firewall-cmd --get-default-zone 2>/dev/null)
    fw_closed=
    for fw_zone in $fw_zones; do
      firewall-cmd --zone="$fw_zone" --query-service=olivares >/dev/null 2>&1 ||
        { firewall-cmd --zone="$fw_zone" --query-port=8443/tcp >/dev/null 2>&1 &&
          firewall-cmd --zone="$fw_zone" --query-port=8444/tcp >/dev/null 2>&1; } ||
        fw_closed="$fw_closed $fw_zone"
    done
    if [ -n "$fw_closed" ]; then
      echo "  The host firewall (firewalld, zone$fw_closed) keeps 8443 and 8444 closed to other machines. To open them:"
      echo "    sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload"
    fi
  elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q '^Status: active'; then
    if ! ufw status 2>/dev/null | grep -q -e '^Olivares AI ' -e '^8443'; then
      echo "  The host firewall (ufw) keeps 8443 and 8444 closed to other machines. To open them:"
      echo "    sudo ufw allow 'Olivares AI'"
    fi
  fi
}

# installed_version: the version of the binary this package placed, with a space before it, or nothing when it does not
# say one.
installed_version() {
  /usr/bin/olivares version 2>/dev/null | sed -n '1s/^olivares \([0-9][0-9A-Za-z.+~-]*\) .*/ \1/p'
}

case "$action" in abort-*) ;; *) firewall_load ;; esac
rm -f "$next_steps"
# An install over the data of a server whose setup is done (another edition's package in this one's place, a package
# removed and installed again): it has its administrator, so no message asks for a setup token. The engine writes the
# marker when the first administrator exists.
setup_done=no
[ ! -e /var/lib/olivares/public/setup.complete ] || setup_done=yes

if [ -x "$package_phase" ]; then
  : # The appliance notice above is the whole message.
elif [ "${action#abort-}" != "$action" ]; then
  : # An aborted transaction unwinds an earlier one; the notices above are the whole message.
elif [ "$action" = upgrade ]; then
  # An upgrade keeps the configuration and the enablement, so the install steps do not
  # apply. Say only what was measured: a service this script started needs nothing, and a
  # recovery notice written above owns the instruction.
  olivares_from=
  [ "$olv_old" = unknown ] || olivares_from=" from $olv_old"
  echo "Olivares AI upgraded$olivares_from."
  if [ "$olivares_started" = no ] && [ -e "$pending" ] && [ "$format" = deb ]; then
    # The last line names what this package could not do and the command that does it.
    olivares_instruction=$(sed -n 's/^instruction=//p' "$pending" 2>/dev/null)
    [ -z "$olivares_instruction" ] ||
      echo "  olivares was not started again by this upgrade: $olivares_instruction"
  elif [ "$olivares_started" = no ] && [ -e "$pending" ] && [ "$format" = rpm ]; then
    echo "  The end of this transaction restarts olivares on this package's binary, or says what to run."
  elif [ "$olivares_started" = no ] && [ ! -e "$pending" ]; then
    if [ "$OLIVARES_PKG_INIT" = openrc ]; then
      echo "  olivares was not started by this upgrade; start it with: sudo rc-service olivares start"
    else
      case "$unit_enabled/$unit_active" in
        masked*/active) echo "  olivares is masked and still runs the previous version; unmask it, then restart it: sudo systemctl unmask olivares && sudo systemctl restart olivares" ;;
        masked*/*) echo "  olivares is masked and was not started; unmask it, then start it: sudo systemctl unmask olivares && sudo systemctl start olivares" ;;
        */inactive|*/failed)
          if [ "$need_snapshot" = yes ]; then
            echo "  olivares is not running and stays stopped; start it with: sudo systemctl start olivares (the pre-migration snapshot is taken at that start)."
          else
            echo "  olivares is not running and stays stopped; start it with: sudo systemctl start olivares."
          fi
          echo "  If setup was never completed, the first start prints the one-time setup token: see INSTALL.md." ;;
        */active)
          if [ "$format" = rpm ]; then
            echo "  olivares still runs the previous version; the end of this transaction restarts it on this package's binary, or says what to run."
          else
            echo "  olivares is still running the previous version; restart it: sudo systemctl restart olivares"
          fi ;;
        *) echo "  The state of olivares could not be read (${unit_active:-unreadable}); check it with: systemctl status olivares" ;;
      esac
    fi
  fi
elif [ "$setup_done" = yes ] && [ "$rpm_replacing" = no ] && [ -z "${olivares_pg_deferred:-}" ]; then
  # The address this server already declares, if any: passkeys work there and not at an IP address.
  olivares_console=$(sed -n 's/^[[:space:]]*OLIVARES_PUBLIC_URL=//p' /etc/olivares/olivares.env 2>/dev/null | tail -n 1 | tr -d "\"'")
  case "$olivares_console" in
    *[[:space:]]*|https://) olivares_console= ;;
    https://*|http://*) ;;
    *) olivares_console= ;;
  esac
  [ -n "$olivares_console" ] || olivares_console="https://$(console_host):8443"
  {
    if [ "$olivares_started" = yes ]; then
      echo "Olivares AI$(installed_version) installed and started, on the data this server already had."
    elif [ "${olivares_kept:-}" = stopped ]; then
      echo "Olivares AI$(installed_version) installed, on the data this server already had; olivares stays disabled and stopped, as it was before the removal."
    elif [ "${olv_has_swap_state:-no}" = yes ]; then
      echo "Olivares AI$(installed_version) installed, on the data this server already had; olivares was $olv_swap_enabled/$olv_swap_active before the package replacement and stays stopped."
    else
      echo "Olivares AI$(installed_version) installed, on the data this server already had. It is not running."
    fi
    docs_line
    firewall_notice
    if [ "$olivares_started" = yes ]; then :
    elif [ "$OLIVARES_PKG_INIT" = openrc ]; then echo "  Start it:  sudo rc-service olivares start"
    elif [ "${olv_has_swap_state:-no}" = yes ]; then echo "  Start it:  sudo systemctl start olivares"
    else echo "  Start it:  sudo systemctl enable --now olivares"
    fi
    echo "  Console:  $olivares_console"
  } | show_last
elif [ "$OLIVARES_PKG_INIT" = openrc ]; then
  olivares_host=$(console_host)
  cat <<EOF
Olivares AI installed. The package does not enable or start the service.
$(docs_line)
  1. Review /etc/olivares/olivares.env: listeners use all interfaces (:8443/:8444); restrict to loopback with OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444".
  2. Start it:   sudo rc-service olivares start
     Optional enable (not done by the package): sudo rc-update add olivares default
  3. Open from another machine:  https://$olivares_host:8443/setup
  4. The one-time setup token: the first start writes it to /var/log/olivares.log, which only
     root and the olivares account read (0640):
       sudo sed -n '/FIRST-BOOT SETUP/,/========================/p' /var/log/olivares.log
     Lost, or setup still pending after a restart? Mint a new one:
       sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
EOF
elif [ "$rpm_replacing" != no ]; then
  # The replaced package's removal runs after this message; the %posttrans says what it restored.
  echo "Olivares AI installed, in place of the Olivares AI package it replaces (olivares was $prior_enabled/$prior_active)."
  if [ "$rpm_replacing" = yes ]; then
    echo "  That package's removal runs next; the end of this transaction restores the state olivares had."
  else
    case "$prior_enabled/$prior_active" in
      enabled/active) olivares_instruction='sudo systemctl enable --now olivares' ;;
      enabled/*) olivares_instruction='sudo systemctl enable olivares' ;;
      */active) olivares_instruction='sudo systemctl start olivares' ;;
      *) olivares_instruction= ;;
    esac
    [ -z "$olivares_instruction" ] ||
      echo "  That package's removal runs next and stops and disables olivares; then restore it: $olivares_instruction"
  fi
  docs_line
elif [ "${olivares_kept:-}" = stopped ] && [ -z "${olivares_pg_deferred:-}" ]; then
  echo "Olivares AI installed; olivares stays disabled and stopped, as it was before the removal."
  echo "  Start it:   sudo systemctl enable --now olivares"
  docs_line
elif [ "$olivares_started" = yes ]; then
  # This output reaches apt's term.log, so no token here: the engine prints it once, to the journal.
  olivares_host=$(console_host)
  # The engine publishes leaf then CA; the DER digest of the CA is what the browser's trust dialog shows. It writes
  # them at its first start, which on a slow or busy host (2 vCPUs: measured 27 s after the unit became active) ends
  # well after enable --now returns. So the message waits for them while the service runs, at most
  # $olivares_ca_wait_max seconds, and says so; a service that is no longer running ends the wait at once, and an
  # authority still missing is pointed to instead of dropped.
  olivares_public=/var/lib/olivares/public/tls.crt
  olivares_ca_wait_max=120
  olivares_wait=0
  if [ ! -s "$olivares_public" ] && systemctl is-active olivares >/dev/null 2>&1; then
    echo "Olivares AI: waiting for the server's certificate authority (at most $olivares_ca_wait_max s)..."
    while [ ! -s "$olivares_public" ] && [ "$olivares_wait" -lt "$olivares_ca_wait_max" ] &&
      systemctl is-active olivares >/dev/null 2>&1; do
      sleep 1
      olivares_wait=$((olivares_wait + 1))
    done
  fi
  olivares_ca_fp=
  if [ -f "$olivares_public" ] && [ ! -L "$olivares_public" ] && command -v base64 >/dev/null 2>&1; then
    olivares_ca_fp=$(awk '/BEGIN CERT/{n++} n==2 && !/-----/' "$olivares_public" | base64 -d 2>/dev/null | sha256sum | cut -d' ' -f1)
    # sha256sum of nothing: no second certificate, so an operator pair and no local CA to compare.
    [ "$olivares_ca_fp" != e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 ] || olivares_ca_fp=
  fi
  # The two lines a person needs next are the last ones: the address, then the command for the token.
  {
    echo "Olivares AI installed and started."
    docs_line
    firewall_notice
    if [ -n "$olivares_ca_fp" ]; then
      echo "  Certificate authority SHA-256:  $olivares_ca_fp"
      echo "    Compare it at https://$olivares_host:8443/trust, where a browser learns to trust this server."
    elif [ ! -s "$olivares_public" ]; then
      # Not written yet (the first start is still running, or it failed): say where the fingerprint is read later. The
      # server's log on this machine comes first: the /trust page is served by the very server being checked.
      echo "  Certificate authority SHA-256: not written yet; once the server runs, read it on this machine:"
      echo "    sudo journalctl -u olivares | grep ca_fingerprint_sha256"
      echo "    (https://$olivares_host:8443/trust shows it too, as a convenience: that page is served by this server)"
    fi
    echo "  Open from another machine:  https://$olivares_host:8443/setup"
    echo "  One-time setup token (the journal never shows it):  sudo olivares first-boot --data-dir=/var/lib/olivares --new-token"
  } | show_last
elif [ -n "${olivares_pg_deferred:-}" ]; then
  olv_pkg_name=${DPKG_MAINTSCRIPT_PACKAGE:-olivares}
  echo "Olivares AI ($olv_pkg_name) installed; olivares was left stopped."
  if [ "$olivares_pg_deferred" = pg-admin-dsn-missing ]; then
    echo "  Your PostgreSQL data is untouched and unmigrated: this host stores its data in PostgreSQL without --admin-dsn, so no migration may run until a pre-migration snapshot can be captured. Add --admin-dsn=file:<path> to OLIVARES_EXTRA_ARGS in /etc/olivares/olivares.env, then run: sudo systemctl start olivares (docs/UPGRADE-AND-ROLLBACK.md)" >&2
  else
    echo "  Your PostgreSQL data is untouched and unmigrated: this host stores its data in PostgreSQL and pg_dump is not installed, so no migration may run until a pre-migration snapshot can be captured. Install the PostgreSQL client package, then run: sudo systemctl start olivares (docs/UPGRADE-AND-ROLLBACK.md)" >&2
  fi
  docs_line
elif [ "${olv_has_swap_state:-no}" = yes ]; then
  echo "Olivares AI installed."
  echo "  olivares was $olv_swap_enabled/$olv_swap_active before the package replacement and stays stopped; start it with: sudo systemctl start olivares"
  docs_line
else
  olivares_host=$(console_host)
  {
    echo "Olivares AI installed."
    docs_line
    firewall_notice
    cat <<EOF
  1. Review /etc/olivares/olivares.env: listeners use all interfaces (:8443/:8444); restrict to loopback with OLIVARES_EXTRA_ARGS="--listen=127.0.0.1:8443 --grpc-listen=127.0.0.1:8444".
  2. Start it:   sudo systemctl enable --now olivares
  3. Open from another machine:  https://$olivares_host:8443/setup
  4. One-time setup token (the journal never shows it):  sudo olivares first-boot --data-dir=/var/lib/olivares --new-token
EOF
  } | show_last
fi
