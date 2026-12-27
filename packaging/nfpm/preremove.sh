#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# nFPM ships this file as the Debian prerm, the RPM %preun and the APK .pre-deinstall
# (APK upgrades use apk-preupgrade.sh instead). The format comes from the package-init
# stamp this package shipped and a closed table of the arguments each package manager
# passes, never from $1 alone and never from host systemctl presence:
#   systemd  remove ...                      deb  removal
#   systemd  deconfigure ...                 deb  stop only (enablement kept)
#   systemd  upgrade|failed-upgrade ...      deb  upgrade
#   systemd  N (digits; 0 = erase)           rpm  removal (0) or upgrade (1 or more)
#   openrc   VERSION                         apk  removal
# Any other combination is refused by name before any effect. An upgrade never stops,
# disables or uninstalls: administrator enablement, mask and running state stay as they
# are. A Debian upgrade records the version it replaces and the version it installs, so
# the new postinst can tell this prerm from one that predates the contract; a query that
# fails records an empty version, which never matches. Deconfigure stops a running
# service and records that it ran, so abort-deconfigure alone can start it again;
# enablement never changes, and a removal consumes that record. Removal preserves
# data/config/keys and their identity; apk/dpkg/rpm then remove package-owned paths.
set -eu

olv_script=preremove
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

# Empty OLIVARES_PKG_INIT means no evidence: only an upgrade call can proceed then.
pkg_init() {
  OLIVARES_PKG_INIT=
  if [ -r /usr/lib/olivares/package-init ]; then
    read -r OLIVARES_PKG_INIT < /usr/lib/olivares/package-init || true
    case "$OLIVARES_PKG_INIT" in
      systemd|openrc) return 0 ;;
      *) refuse package-init-unknown "package-init is '$OLIVARES_PKG_INIT'" ;;
    esac
  fi
  if [ -x /etc/init.d/olivares ] && [ ! -e /usr/lib/systemd/system/olivares.service ]; then
    OLIVARES_PKG_INIT=openrc
  elif [ -e /usr/lib/systemd/system/olivares.service ] && [ ! -e /etc/init.d/olivares ]; then
    OLIVARES_PKG_INIT=systemd
  fi
}

format=
action=
pkg_init
if [ "$OLIVARES_PKG_INIT" = openrc ]; then
  if [ $# -eq 1 ] && is_apk_version "$1"; then
    format=apk action=remove
  else
    refuse argument-class-inconsistent "package-init openrc with arguments '$*' (apk passes one version)"
  fi
else
  [ $# -gt 0 ] || refuse argument-missing "no maintainer-script argument"
  case "$1" in
    remove) format=deb action=remove ;;
    deconfigure) format=deb action=deconfigure ;;
    upgrade|failed-upgrade) format=deb action=$1 ;;
    *)
      if [ $# -eq 1 ] && is_count "$1"; then
        format=rpm
        if [ "$1" -eq 0 ]; then action=remove; else action=upgrade; fi
      elif is_apk_version "$1"; then
        refuse argument-class-inconsistent "package-init ${OLIVARES_PKG_INIT:-absent} with arguments '$*'"
      else
        refuse argument-class-unknown "'$1' is neither a Debian prerm action nor an RPM count"
      fi
      ;;
  esac
  # Behavior change from ccf7ea20: with no package-init stamp and no single packaged
  # unit, a removal used to run "systemctl disable --now" and exit 0; it now refuses.
  # Only a deleted stamp reaches this, and the refusal names it.
  if [ -z "$OLIVARES_PKG_INIT" ] && { [ "$action" = remove ] || [ "$action" = deconfigure ]; }; then
    refuse package-init-unknown "no package-init stamp and no single packaged unit"
  fi
fi

if [ "$action" = deconfigure ]; then
  # dpkg deconfigures this package when a package being installed breaks it, then
  # configures it again or unwinds with abort-deconfigure. Stop a running service so
  # that package can proceed and record that it ran; enablement and mask stay.
  unit_active=unknown
  if command -v systemctl >/dev/null 2>&1; then
    unit_active=$(systemctl is-active olivares 2>/dev/null || true)
    case "$unit_active" in ''|*[!a-z-]*) unit_active=unknown ;; esac
  fi
  olv_prior=$(olv_active "$unit_active")
  olv_stopped=no
  olv_record deconfigured /run/olivares.pkg-deconfigured deb "active=$unit_active" || true
  if [ "$unit_active" = active ]; then
    systemctl stop olivares
    olv_stopped=yes
  fi
  receipt "$format" "$action" ok
  exit 0
fi

if [ "$action" != remove ]; then
  # Upgrade: record what the administrator has, change nothing. The Debian postinst
  # matches old= against the version it is told it replaces. dpkg passes this prerm
  # only the new version, so the installed one comes from a read-only dpkg-query.
  # On RPM the new %post already ran and recorded the prior state as pending; this
  # %preun honors the contract, so that pending condition is withdrawn.
  if [ "$format" = deb ] && [ "$action" = upgrade ] && [ "$OLIVARES_PKG_INIT" = systemd ]; then
    unit_enabled=unknown
    unit_active=unknown
    if command -v systemctl >/dev/null 2>&1; then
      unit_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
      unit_active=$(systemctl is-active olivares 2>/dev/null || true)
      case "$unit_enabled" in ''|*[!a-z-]*) unit_enabled=unknown ;; esac
      case "$unit_active" in ''|*[!a-z-]*) unit_active=unknown ;; esac
    fi
    olivares_old=$(dpkg-query --show --showformat='${Version}' olivares 2>/dev/null || true)
    # An error, empty or ambiguous answer is recorded as old=unknown, never guessed.
    olv_old=$(olv_ver "$olivares_old")
    olv_new=$(olv_ver "${2-}")
    olv_record upgrade-state /run/olivares.pkg-upgrade-state deb \
      "enabled=$unit_enabled" "active=$unit_active" || true
  fi
  if [ "$format" = rpm ] && olv_record_ok pending /run/olivares.pkg-pending &&
    grep -qx 'condition=replaced-package-may-disable' /run/olivares.pkg-pending; then
    rm -f /run/olivares.pkg-pending
  fi
  receipt "$format" "$action" ok
  exit 0
fi

# A removal ends any deconfigure: its record must not start a later reinstall.
rm -f /run/olivares.pkg-deconfigured
printf '%s\n' "$OLIVARES_PKG_INIT" > /run/olivares.pkg-removed-init
chmod 0600 /run/olivares.pkg-removed-init

# The engine's table describes only its own effects: package-owned files are
# unmanaged there. Report the package transaction instead, including config policy.
if [ "$OLIVARES_PKG_INIT" = openrc ]; then
  unit_path=/etc/init.d/olivares
else
  unit_path=/usr/lib/systemd/system/olivares.service
fi
printf 'olivares package: package manager will remove binary /usr/bin/olivares and unit %s\n' "$unit_path"
config_policy="$format package-manager policy"
if [ "$format" = deb ]; then
  config_policy="$config_policy (kept on remove; removed on purge)"
fi
printf 'olivares package: config /etc/olivares/olivares.env follows %s\n' "$config_policy"
printf '%s\n' 'olivares package: data /var/lib/olivares, keys and service account are preserved'

olv_stopped=no
olv_prior=unknown
if [ "$OLIVARES_PKG_INIT" = openrc ]; then
  if command -v rc-service >/dev/null 2>&1 && [ -x /etc/init.d/olivares ]; then
    if rc-service olivares status >/dev/null 2>&1; then
      olv_prior=active
      rc-service olivares stop
      olv_stopped=yes
    else
      olv_prior=inactive
    fi
  fi
  if command -v rc-update >/dev/null 2>&1; then
    rc-update del olivares default >/dev/null 2>&1 || true
  fi
  # The install record sits in the service-owned directory. When the engine refuses
  # it (a link, not a regular file, not root's), the removal still goes on: the
  # service is already stopped and out of the runlevel, and the plan is only a report.
  if [ -x /usr/bin/olivares ] && [ -r /var/lib/olivares/install-manifest.json ]; then
    if ! /usr/bin/olivares uninstall --plan --data-dir /var/lib/olivares >/dev/null; then
      echo "olivares package: install record refused by the uninstall engine; the service was stopped without it" >&2
    fi
  fi
  receipt "$format" "$action" ok
  exit 0
fi

if command -v systemctl >/dev/null 2>&1; then
  olv_prior=$(olv_active "$(systemctl is-active olivares 2>/dev/null || true)")
fi
# Record the operator's current service and path-unit choices before removal stops or disables
# them. On package managers that remove the replaced package before installing the replacement
# (apt/dpkg and zypper without single_rpmtrans), the replacement's postinstall consumes this
# record to restore the exact enabled/active state (never re-enabling a disabled path unit or
# starting a stopped service). It is bound to this boot and to this transaction, so a plain removal
# leaves nothing a later install honors. Debian purge and RPM dnf-swap postremove clear it. After
# "olivares uninstall --purge", which stopped the service itself and erased the install record,
# there is no choice to keep: nothing is recorded, here or in removed-state below. Nor is it when dpkg
# removes a package whose install never ended (its configure step failed): olivares is stopped then
# because that install had not started it yet, and not by anyone's choice. The records of the removal
# before it, if any, still hold that choice and stay as they are.
olv_unfinished=no
if [ "$format" = deb ] && olv_record_ok deb-install /run/olivares.pkg-deb-install &&
  grep -Fqx "package=${DPKG_MAINTSCRIPT_PACKAGE:-unknown}" /run/olivares.pkg-deb-install; then
  olv_unfinished=yes
  # An edition switch that did not end, removed in another transaction: when that one installs a package too, it is the way
  # back, and the state the switch found still counts. The record takes this transaction's name.
  if grep -Fqx swap=yes /run/olivares.pkg-deb-install && olv_record_ok swap-state /run/olivares.pkg-swap-state; then
    ( umask 077; sed "s/^transaction=.*/transaction=$(olv_transaction)/" /run/olivares.pkg-swap-state >/run/olivares.pkg-swap-state.tmp &&
      mv -f /run/olivares.pkg-swap-state.tmp /run/olivares.pkg-swap-state ) 2>/dev/null || true
  fi
fi
if [ "$olv_unfinished" = no ] && [ -e /var/lib/olivares/install-manifest.json ] && [ "$olv_boot" != unknown ] && { [ "$format" = deb ] || [ "$format" = rpm ]; }; then
  olv_sw_enabled=unknown
  olv_sw_active=unknown
  if command -v systemctl >/dev/null 2>&1; then
    olv_sw_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
    olv_sw_active=$(systemctl is-active olivares 2>/dev/null || true)
    case "$olv_sw_enabled" in ''|*[!a-z-]*) olv_sw_enabled=unknown ;; esac
    case "$olv_sw_active" in ''|*[!a-z-]*) olv_sw_active=unknown ;; esac
  fi
  if [ -e /usr/lib/systemd/system/olivares-edition-switch.path ]; then
    olv_sw_path_present=yes
    olv_sw_path_enabled=unknown
    olv_sw_path_active=unknown
    if command -v systemctl >/dev/null 2>&1; then
      olv_sw_path_enabled=$(systemctl is-enabled olivares-edition-switch.path 2>/dev/null || true)
      olv_sw_path_active=$(systemctl is-active olivares-edition-switch.path 2>/dev/null || true)
      case "$olv_sw_path_enabled" in ''|*[!a-z-]*) olv_sw_path_enabled=unknown ;; esac
      case "$olv_sw_path_active" in ''|*[!a-z-]*) olv_sw_path_active=unknown ;; esac
    fi
  else
    olv_sw_path_present=no
    olv_sw_path_enabled=absent
    olv_sw_path_active=absent
  fi
  ( umask 077; rm -f /run/olivares.pkg-swap-state.tmp &&
    printf 'schema=olivares.pkg-swap-state/v1\nboot=%s\ntransaction=%s\nformat=%s\nenabled=%s\nactive=%s\npath_present=%s\npath_enabled=%s\npath_active=%s\n' \
      "$olv_boot" "$(olv_transaction)" "$format" "$olv_sw_enabled" "$olv_sw_active" \
      "$olv_sw_path_present" "$olv_sw_path_enabled" "$olv_sw_path_active" >/run/olivares.pkg-swap-state.tmp &&
    mv -f /run/olivares.pkg-swap-state.tmp /run/olivares.pkg-swap-state ) 2>/dev/null || true
fi
# An RPM erase is the product's removal, or the second half of a replacement: "dnf swap olivares
# olivares-business" installs the other package of the family before it erases this one, and an
# erase of this package alone repeats a replacement that was interrupted after the other package
# was installed. Which one it is shows only once the erase is done, when the unit the other
# package also owns is still on disk (postremove.sh). So the state olivares has before this stop
# is recorded for this package's %postun: a v1 record of this boot, bound to this package manager
# process. Linger is read from logind's own file.
if [ "$format" = rpm ]; then
  erased=/run/olivares.pkg-erased
  rm -f "$erased"
  unit_enabled=unknown
  unit_active=unknown
  if command -v systemctl >/dev/null 2>&1; then
    unit_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
    unit_active=$(systemctl is-active olivares 2>/dev/null || true)
    case "$unit_enabled" in ''|*[!a-z-]*) unit_enabled=unknown ;; esac
    case "$unit_active" in ''|*[!a-z-]*) unit_active=unknown ;; esac
  fi
  unit_linger=no
  if [ -f /var/lib/systemd/linger/olivares ]; then unit_linger=yes; fi
  olv_record erased "$erased" rpm "enabled=$unit_enabled" "active=$unit_active" "linger=$unit_linger" || true
fi
# The administrator's choice survives a Debian removal until the purge: what olivares was before this stop is kept in
# root's package state, for the postinst of the next install, of this package or of another edition's. The state
# deb-systemd-helper keeps cannot say it: it reads the unit's links, which this removal takes away, and not whether the
# service ran. Nothing is recorded, and so the next install starts olivares, where systemd does not run (an image build)
# and after "olivares uninstall --purge", which stopped the service itself and erased the install record. The record takes
# the time of the contract marker, by which that postinst knows that no other install came in between.
if [ "$format" = deb ] && [ "$olv_unfinished" = no ]; then
  removed_state=/var/lib/olivares-package/removed-state
  if [ -d "${removed_state%/*}" ] && [ ! -L "${removed_state%/*}" ]; then
    rm -f "$removed_state" 2>/dev/null || true
    if [ -e /var/lib/olivares/install-manifest.json ] && command -v systemctl >/dev/null 2>&1; then
      unit_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
      unit_active=$(systemctl is-active olivares 2>/dev/null || true)
      case "$unit_enabled" in ''|*[!a-z-]*) unit_enabled=unknown ;; esac
      case "$unit_active" in ''|*[!a-z-]*) unit_active=unknown ;; esac
      case "$(systemctl is-system-running 2>/dev/null || true)" in
        offline|unknown|'') ;;
        *) olv_record removed-state "$removed_state" deb "enabled=$unit_enabled" "active=$unit_active" &&
          touch -c -r "${removed_state%/*}/scripts-contract" "$removed_state" 2>/dev/null || true ;;
      esac
    fi
  fi
fi
# The install record sits in the service-owned directory, so the service account can
# put something else at its name. The engine refuses anything but root's own regular
# file before any change (exit 2, exitcode.Usage); any other failure, such as a service
# stop that systemctl refuses, is exit 1. The removal then takes the same safe stop as a
# package without the record, and never fails on it.
olv_engine=skipped
if [ -x /usr/bin/olivares ] && [ -r /var/lib/olivares/install-manifest.json ]; then
  olv_engine_rc=0
  /usr/bin/olivares uninstall --preserve --data-dir /var/lib/olivares >/dev/null || olv_engine_rc=$?
  if [ "$olv_engine_rc" -eq 0 ]; then
    olv_engine=ran
  elif [ "$olv_engine_rc" -eq 2 ]; then
    olv_engine=refused
    echo "olivares package: install record refused by the uninstall engine; stopping the service without it" >&2
  else
    olv_engine=failed
    echo "olivares package: the uninstall engine failed (exit $olv_engine_rc); stopping the service without it" >&2
  fi
fi
if [ "$olv_engine" = ran ]; then
  olv_stopped=yes
elif command -v systemctl >/dev/null 2>&1; then
  # No usable v2 ownership record (a legacy package, or one the engine refused or
  # failed on): the safe stop, with no path list invented and nothing deleted. The
  # receipt says stopped=yes only when systemctl stopped it; otherwise the reason is
  # printed and the removal goes on, so the administrator knows to stop it.
  if olv_why=$(systemctl disable --now olivares 2>&1 >/dev/null); then
    olv_stopped=yes
  else
    # One printable line: systemctl may print several, and its text is not ours to trust.
    olv_why=$(printf '%s' "$olv_why" | tr -c '[:print:]' ' ')
    printf 'olivares package: the olivares service could not be stopped (systemctl disable --now olivares failed: %s); stop it yourself\n' "${olv_why:-no output}" >&2
  fi
fi
if [ "$format" = deb ] && [ "$OLIVARES_PKG_INIT" = systemd ] &&
  [ -f /usr/lib/systemd/system/olivares-edition-switch.path ] &&
  command -v systemctl >/dev/null 2>&1; then
  systemctl disable --now olivares-edition-switch.path >/dev/null 2>&1 || true
fi
receipt "$format" "$action" ok
