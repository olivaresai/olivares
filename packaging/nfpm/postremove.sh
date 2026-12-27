#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# nFPM ships this file as the Debian postrm, the RPM %postun and the APK
# .post-deinstall. After a removal it reloads systemd only when this package
# shipped a systemd unit; after an upgrade it does nothing (the new package's
# postinstall reloads). It deliberately does NOT delete /var/lib/olivares or
# the `olivares` user. That directory holds the append-only audit ledger, the
# audit signing key and TLS material — silently erasing audit data on an
# uninstall would be exactly the kind of dishonest behavior this product
# refuses. To purge, use the manifest-checked command BEFORE removing the
# package:
#   sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
#
# The format comes from the init this package recorded and a closed table of
# the arguments each package manager passes:
#   systemd  remove|purge|disappear ...                            deb  removal
#   systemd  upgrade|failed-upgrade|abort-install|abort-upgrade    deb  upgrade
#   systemd  N (digits; 0 = erase)                                 rpm  removal (0) or upgrade
#   openrc   VERSION                                               apk  removal
# The init is the removal record preremove wrote in /run (the unit and stamp
# are already gone), else the package-init stamp that an upgrade leaves in
# place. With neither, the argument alone is all there is: its class is
# checked (unknown words still refuse), the format is recorded as "unknown",
# a version string is never taken for APK, and nothing is reloaded. That is
# the Debian purge after the remove that already reloaded. abort-upgrade
# consumes the prerm's upgrade record, so an unwound upgrade leaves none;
# remove, purge and disappear consume the deconfigure record, so a later
# reinstall never starts the service from it.
# The final removal (Debian purge, RPM erase, APK deinstall) also removes root's
# own /var/lib/olivares-package: its fixed names, then the directory, and only
# when it is a real directory owned by root. An upgrade never touches it, and the
# product's data directory keeps its own purge rule. An RPM erase after which another
# package of the family still provides the unit is a replacement, not a removal: the
# package state stays, and the service's state comes back (see olivares_kept below).
# Any other combination is refused by name.
set -eu

olv_script=postremove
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

format=
action=
removed_record=/run/olivares.pkg-removed-init
olivares_removed_init=
if [ -r "$removed_record" ]; then
  read -r olivares_removed_init < "$removed_record" || true
  case "$olivares_removed_init" in
    systemd|openrc) ;;
    *) refuse removal-record-unknown "the removal record names '$olivares_removed_init'" ;;
  esac
elif [ -r /usr/lib/olivares/package-init ]; then
  read -r olivares_removed_init < /usr/lib/olivares/package-init || true
  case "$olivares_removed_init" in
    systemd|openrc) ;;
    *) refuse package-init-unknown "package-init is '$olivares_removed_init'" ;;
  esac
fi

if [ "$olivares_removed_init" = openrc ]; then
  if [ $# -eq 1 ] && is_apk_version "$1"; then
    format=apk action=remove
  else
    refuse argument-class-inconsistent "init openrc with arguments '$*' (apk passes one version)"
  fi
else
  [ $# -gt 0 ] || refuse argument-missing "no maintainer-script argument"
  case "$1" in
    remove|purge|disappear) format=deb action=$1 ;;
    upgrade|failed-upgrade|abort-install|abort-upgrade) format=deb action=$1 ;;
    *)
      if [ $# -eq 1 ] && is_count "$1"; then
        format=rpm
        if [ "$1" -eq 0 ]; then action=remove; else action=upgrade; fi
      elif [ $# -eq 1 ] && is_apk_version "$1" && [ -z "$olivares_removed_init" ]; then
        action=remove
      elif is_apk_version "$1"; then
        refuse argument-class-inconsistent "init ${olivares_removed_init:-absent} with arguments '$*'"
      else
        refuse argument-class-unknown "'$1' is neither a Debian postrm action nor an RPM count"
      fi
      ;;
  esac
  if [ -z "$olivares_removed_init" ]; then
    format=unknown
  fi
fi

# dpkg has removed the packaged source by postrm; the installed policy remains
# available for unloading. Upgrade/unwind calls keep it for the configured engine.
case "$1" in
  remove|purge|disappear)
    apparmor_profile=/etc/apparmor.d/usr.bin.olivares
    if [ -e "$apparmor_profile" ] || [ -L "$apparmor_profile" ]; then
      if [ ! -f "$apparmor_profile" ] || [ -L "$apparmor_profile" ]; then
        refuse apparmor-profile-unsafe "$apparmor_profile must be a regular file, not a link"
      fi
      if [ -d /sys/kernel/security/apparmor ]; then
        [ -r /sys/kernel/security/apparmor/profiles ] ||
          refuse apparmor-state-unreadable "cannot read the loaded AppArmor profiles"
        apparmor_loaded=0
        grep -q '^olivares-engine ' /sys/kernel/security/apparmor/profiles || apparmor_loaded=$?
        case "$apparmor_loaded" in
          0)
            command -v apparmor_parser >/dev/null 2>&1 ||
              refuse apparmor-parser-missing "install apparmor, then retry the package removal"
            apparmor_parser -R "$apparmor_profile" ||
              refuse apparmor-unload-failed "cannot unload $apparmor_profile; repair AppArmor and retry the package removal" ;;
          1) ;;
          *) refuse apparmor-state-unreadable "cannot read the loaded AppArmor profiles" ;;
        esac
      fi
      rm -f "$apparmor_profile" || refuse apparmor-remove-failed "cannot remove $apparmor_profile"
    fi ;;
esac

case "$action" in
  abort-install|abort-upgrade|failed-upgrade|remove|purge|disappear)
    # "dpkg -i" of a package that replaces this one runs that package's preinst before this postrm: its record stays.
    if [ -z "${DPKG_MAINTSCRIPT_PACKAGE-}" ] || grep -Fqx "package=$DPKG_MAINTSCRIPT_PACKAGE" /run/olivares.pkg-deb-install 2>/dev/null; then
      rm -f /run/olivares.pkg-deb-install
    fi ;;
esac
case "$action" in
  abort-install|purge)
    rm -f /run/olivares.pkg-swap-state ;;
esac
if [ "$action" = abort-upgrade ]; then
  rm -f /run/olivares.pkg-upgrade-state
fi

if [ "$action" = remove ] || [ "$action" = purge ] || [ "$action" = disappear ]; then
  rm -f /run/olivares.pkg-deconfigured
  rm -f "$removed_record"
  if [ "$olivares_removed_init" = systemd ] && command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload >/dev/null 2>&1 || true
  fi
fi
# An RPM erase after which the unit is still on disk was not the product's removal: another package
# of the family owns it too and stays installed ("dnf swap olivares olivares-business" installs it
# before it erases this package, and an erase of this package alone repeats a replacement that was
# interrupted after it was installed). This package's %preun stopped and disabled olivares and
# released the user manager as for a removal; the package state the other package's %post wrote
# stays. When that package's %posttrans restores the state in this transaction (its replacement
# record), nothing more is done here. Otherwise, as when the other package is older than that
# %posttrans or the transaction erases this package alone, the state the %preun recorded comes back
# here: the user manager, the enablement and a service that ran, which is restarted on the other
# package's binary; a masked unit is never unmasked, and on the appliance the package-phase bridge
# owns the enablement and the start. A removal of the product (the unit is gone) leaves neither
# record behind.
replaced=/run/olivares.pkg-replaced
replaced_path=/run/olivares.pkg-replaced-path
erased=/run/olivares.pkg-erased
olivares_kept=no
if [ "$format" = rpm ] && [ "$action" = remove ]; then
  if [ -e /usr/lib/systemd/system/olivares.service ]; then
    olivares_kept=yes
    rm -f /run/olivares.pkg-swap-state
  else
    rm -f "$replaced" "$replaced_path"
  fi
fi
# olv_same_transaction FILE: written by a scriptlet of this transaction, which the same package
# manager process runs: the same parent pid, started at the same time.
olv_same_transaction() {
  [ "$olv_ppid_start" != unknown ] &&
    [ "$(sed -n 's/^ppid=//p' "$1")" = "$olv_ppid" ] &&
    [ "$(sed -n 's/^ppid_start=//p' "$1")" = "$olv_ppid_start" ]
}
if [ "$olivares_kept" = yes ]; then
  echo "Olivares AI: another installed Olivares AI package provides olivares, so its binary and unit stay."
  if olv_record_ok replaced "$replaced" && grep -qx 'stage=postinstall' "$replaced" && olv_same_transaction "$replaced"; then
    : # That package's %posttrans restores the state at the end of this transaction.
  elif olv_record_ok erased "$erased" && olv_same_transaction "$erased"; then
    rm -f "$replaced" "$replaced_path"
    erased_enabled=$(sed -n 's/^enabled=//p' "$erased")
    erased_active=$(sed -n 's/^active=//p' "$erased")
    erased_linger=$(sed -n 's/^linger=//p' "$erased")
    case "$erased_enabled" in ''|*[!a-z-]*) erased_enabled=unknown ;; esac
    case "$erased_active" in ''|*[!a-z-]*) erased_active=unknown ;; esac
    # Between two tries of Restart=on-failure systemd says activating: the service was not stopped.
    case "$erased_active" in activating|reloading|refreshing) erased_active=active ;; esac
    olv_prior=$(olv_active "$erased_active")
    if [ "$erased_linger" = yes ] && command -v loginctl >/dev/null 2>&1; then
      if ! olv_linger=$(loginctl enable-linger olivares 2>&1); then
        olv_linger=$(printf '%s' "loginctl enable-linger olivares: ${olv_linger:-failed}" | tr '\n' ' ')
        echo "olivares package: no-user-manager — the olivares account has no user manager ($olv_linger), so sessions start without their memory and task ceilings; give it one: sudo loginctl enable-linger olivares && sudo systemctl restart olivares (olivares doctor: session-ceilings)" >&2
      fi
    fi
    olivares_state=
    if [ -x /usr/libexec/olivares/olivares-product-package-phase ]; then
      olivares_state=appliance
    elif command -v systemctl >/dev/null 2>&1; then
      olv_systemd=no
      if [ ! -d /run/install ]; then
        case "$(systemctl is-system-running 2>/dev/null || true)" in
          offline|unknown|'') ;;
          *) olv_systemd=yes ;;
        esac
      fi
      olv_now_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
      case "$olv_now_enabled" in ''|*[!a-z-]*) olv_now_enabled=unknown ;; esac
      case "$erased_enabled/$olv_now_enabled" in
        */masked|*/masked-runtime) olivares_state=masked ;;
        enabled/enabled) ;;
        enabled/*)
          if ! systemctl enable olivares >/dev/null 2>&1; then
            echo "Olivares AI: olivares could not be enabled again; enable it with: sudo systemctl enable olivares" >&2
          fi ;;
      esac
      if [ "$olivares_state" != masked ] && [ "$erased_active" = active ]; then
        if [ "$olv_systemd" = no ]; then
          olivares_state=no-systemd
        elif systemctl restart olivares && systemctl is-active olivares >/dev/null 2>&1; then
          olivares_state=started
        else
          olivares_state=start-failed
        fi
      fi
    fi
    case "$olivares_state" in
      appliance) ;;
      started)
        olv_now_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
        echo "  olivares runs again, on that package's binary, and is ${olv_now_enabled:-unknown}, as before." ;;
      masked) echo "  olivares is masked and was not started; unmask it, then start it: sudo systemctl unmask olivares && sudo systemctl start olivares" ;;
      no-systemd) echo "  olivares ran before this erase; systemd is not running here, so it was not started. Start it with: sudo systemctl start olivares" ;;
      start-failed) echo "  olivares ran before this erase and did not start again; see: journalctl -u olivares" >&2 ;;
      *) echo "  olivares was $erased_enabled/$erased_active before this erase and stays stopped; start it with: sudo systemctl start olivares" ;;
    esac
  else
    rm -f "$replaced" "$replaced_path"
    echo "  The state olivares had before this erase was not recorded; check it, and start it if it should run: systemctl status olivares" >&2
  fi
fi
if [ "$format" = rpm ] && [ "$action" = remove ]; then rm -f "$erased"; fi

package_state_dir=/var/lib/olivares-package
# purge is a word only Debian's postrm receives; after "postrm remove" consumed the
# removal record its format is unknown, and the word alone selects this cleanup. An RPM erase
# that left the unit in place keeps the package state of the package that provides it.
case "$format:$action:$olivares_kept" in
  rpm:remove:no)
    if [ "$olivares_removed_init" = systemd ] && command -v systemctl >/dev/null 2>&1 &&
      { [ -f "$package_state_dir/edition-switch-path-configured" ] || [ -e /etc/systemd/system/multi-user.target.wants/olivares-edition-switch.path ]; }; then
      systemctl disable --now olivares-edition-switch.path >/dev/null 2>&1 || true
    fi ;;
esac
case "$format:$action:$olivares_kept" in
  deb:purge:no|unknown:purge:no|rpm:remove:no|apk:remove:no)
    if [ -d "$package_state_dir" ] && [ ! -L "$package_state_dir" ] &&
      [ "$(stat -c %u "$package_state_dir" 2>/dev/null)" = "$(id -u)" ]; then
      for olv_name in scripts-contract install-state install-state.tmp install-manifest.json.new removed-state removed-state.tmp \
        .mv-probe-a .mv-probe-b upgrade-snapshot edition-switch-path-configured; do
        rm -f "$package_state_dir/$olv_name" 2>/dev/null || true
      done
      rmdir "$package_state_dir" 2>/dev/null || true
    fi ;;
esac
receipt "$format" "$action" ok
