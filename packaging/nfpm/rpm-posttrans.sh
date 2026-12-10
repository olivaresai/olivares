#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# nFPM ships this file as the RPM %posttrans (rpm.scripts.posttrans) and nothing else. RPM runs it
# when the whole transaction is done: after this package's %post, and after the %preun and %postun
# of every package the transaction erased. It matters when this package replaced another package of
# the Olivares AI family that owns the same files: "dnf swap olivares olivares-business", and back
# for a downgrade. RPM installs the new package before it erases the old one, so the replaced
# package's %preun runs with $1 = 0 after this package's %post and treats it as the product's
# removal: it stops and disables olivares and releases the service account's user manager
# (linger); its %postun then removes the package state (install-state and the contract marker)
# that this package's %post had just written. apt removes the conflicting package before it
# unpacks the new one, so a deb never needs this.
# This package's %pre saw the replacement (an install over the unit another package installed) and
# recorded the state before it in /run/olivares.pkg-replaced; its %post added the accounts and the
# manifest it placed, without starting the service, giving the account a user manager or saying it
# started. This script puts that state back: the package state, the user manager (linger) as it
# was, the enablement, and a service that ran, which it restarts so that it runs this package's
# binary. It says "installed and started" only once systemctl reports olivares active. A masked
# unit is never unmasked. On the appliance the package-phase bridge owns the enablement and the
# start, so there it puts back only the package state and the user manager.
# Without a record of this boot written in this transaction (by the same package manager process)
# it changes nothing: a fresh install, an upgrade and a reinstall pass through it unused, a stale
# record is dropped, and a removal never runs it.
#   rpm  %posttrans [N]   (rpm may pass a count; its value is not used)
set -eu

olv_script=posttrans
# --- v1 package records (the grammar: scripts/fixtures/package-upgrade/records-v1).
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

format=rpm
action=replace
case $# in
  0) ;;
  1) is_count "$1" || refuse argument-class-unknown "'$1' is not an RPM count" ;;
  *) refuse argument-class-unknown "RPM passes %posttrans one count, not '$*'" ;;
esac

replaced=/run/olivares.pkg-replaced
# olv_same_transaction FILE: the record was written by a scriptlet of this transaction, which the
# same package manager process runs: the same parent pid, started at the same time.
olv_same_transaction() {
  [ "$olv_ppid_start" != unknown ] &&
    [ "$(sed -n 's/^ppid=//p' "$1")" = "$olv_ppid" ] &&
    [ "$(sed -n 's/^ppid_start=//p' "$1")" = "$olv_ppid_start" ]
}
if ! olv_record_ok replaced "$replaced" || ! grep -qx 'stage=postinstall' "$replaced" ||
  ! olv_same_transaction "$replaced"; then
  rm -f "$replaced"
  exit 0
fi
olv_field() { sed -n "s/^$1=//p" "$replaced"; }
prior_enabled=$(olv_field enabled)
prior_active=$(olv_field active)
prior_linger=$(olv_field linger)
group_created=$(olv_field group_created)
user_created=$(olv_field user_created)
manifest_ino=$(olv_field manifest_ino)
manifest_mtime=$(olv_field manifest_mtime)
rm -f "$replaced"
case "$prior_enabled" in ''|*[!a-z-]*) prior_enabled=unknown ;; esac
case "$prior_active" in ''|*[!a-z-]*) prior_active=unknown ;; esac
case "$prior_linger" in yes|no) ;; *) prior_linger=unknown ;; esac
case "$group_created" in true) ;; *) group_created=false ;; esac
case "$user_created" in true) ;; *) user_created=false ;; esac
case "$manifest_ino" in *[!0-9]*) manifest_ino= ;; esac
case "$manifest_mtime" in *[!0-9_:.+-]*) manifest_mtime= ;; esac
olv_prior=$(olv_active "$prior_active")

# The package state this package's %post wrote and the replaced package's %postun removed: root's
# record of the accounts this product created, and the contract marker, which tells the next
# upgrade that the installed package's scripts honor the upgrade contract. The marker vouches for
# the manifest the %post placed, so it is written again only while that manifest is still in place.
package_state_dir=/var/lib/olivares-package
contract_marker=$package_state_dir/scripts-contract
install_state=$package_state_dir/install-state
olivares_manifest=/var/lib/olivares/install-manifest.json
olivares_me=$(id -u)
state_dir_safe() {
  [ -d "$1" ] && [ ! -L "$1" ] || return 1
  [ "$(stat -c %u "$1")" = "$olivares_me" ] || return 1
  case "$(stat -c %A "$1")" in ?????w????|????????w?) return 1 ;; esac
}
olv_state_kept=no
if state_dir_safe "${package_state_dir%/*}"; then
  if [ ! -e "$package_state_dir" ] && [ ! -L "$package_state_dir" ]; then
    mkdir -m 0755 "$package_state_dir" 2>/dev/null || true
  fi
  if state_dir_safe "$package_state_dir" &&
    olv_record install-state "$install_state" rpm "group_created=$group_created" "user_created=$user_created"; then
    olv_cur_ino=$(stat -c %i "$olivares_manifest" 2>/dev/null || true)
    olv_cur_mtime=$(stat -c %y "$olivares_manifest" 2>/dev/null | tr ' ' '_')
    if [ -f "$olivares_manifest" ] && [ ! -L "$olivares_manifest" ] &&
      [ -n "$manifest_ino" ] && [ "$olv_cur_ino" = "$manifest_ino" ] &&
      [ -n "$manifest_mtime" ] && [ "$olv_cur_mtime" = "$manifest_mtime" ] &&
      { rm -f "$contract_marker" &&
        printf 'upgrade-dispatch-v1\nmanifest_ino=%s\nmanifest_mtime=%s\n' "$manifest_ino" "$manifest_mtime" >"$contract_marker" &&
        chmod 0644 "$contract_marker"; } 2>/dev/null; then
      olv_state_kept=yes
    fi
  fi
fi
if [ "$olv_state_kept" = no ]; then
  echo "olivares package: package-state-not-restored $package_state_dir: the next upgrade of this package treats the installed scripts as older ones and says what to check" >&2
fi

# The user manager the replaced package's removal released, given back only when the account had
# one before (logind's linger file, read by the %pre): one an administrator turned off stays off.
if [ "$prior_linger" = yes ] && command -v loginctl >/dev/null 2>&1; then
  if ! olv_linger=$(loginctl enable-linger olivares 2>&1); then
    olv_linger=$(printf '%s' "loginctl enable-linger olivares: ${olv_linger:-failed}" | tr '\n' ' ')
    echo "olivares package: no-user-manager — the olivares account has no user manager ($olv_linger), so sessions start without their memory and task ceilings; give it one: sudo loginctl enable-linger olivares && sudo systemctl restart olivares (olivares doctor: session-ceilings)" >&2
  fi
fi

# The appliance: the package-phase bridge recorded the prior state before any prerm, and its finish
# phase alone enables and starts the product (this package's %post printed that notice).
if [ -x /usr/libexec/olivares/olivares-product-package-phase ]; then
  olv_stopped=no
  receipt rpm replace ok
  exit 0
fi

# The enablement and the running service. The replaced %preun's disable turns enabled (and linked)
# into disabled and leaves the other enablement states as they are; its stop is undone for any of
# them. A restart, not a start: a replaced package whose %preun did not stop olivares leaves the
# previous binary running.
olivares_started=no
olivares_state=
olv_systemd=no
if command -v systemctl >/dev/null 2>&1 && [ ! -d /run/install ]; then
  case "$(systemctl is-system-running 2>/dev/null || true)" in
    offline|unknown|'') ;;
    *) olv_systemd=yes; systemctl daemon-reload >/dev/null 2>&1 || true ;;
  esac
fi
if command -v systemctl >/dev/null 2>&1; then
  olv_now_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
  case "$olv_now_enabled" in ''|*[!a-z-]*) olv_now_enabled=unknown ;; esac
  case "$prior_enabled/$olv_now_enabled" in
    */masked|*/masked-runtime) olivares_state=masked ;;
    enabled/enabled) ;;
    enabled/*)
      if ! systemctl enable olivares >/dev/null 2>&1; then
        echo "Olivares AI: olivares could not be enabled again; enable it with: sudo systemctl enable olivares" >&2
      fi ;;
  esac
  if [ "$olivares_state" != masked ] && [ "$prior_active" = active ]; then
    if [ "$olv_systemd" = no ]; then
      olivares_state=no-systemd
    elif systemctl restart olivares && systemctl is-active olivares >/dev/null 2>&1; then
      olivares_started=yes
    else
      olivares_state=start-failed
    fi
  fi
fi
olv_stopped=no
receipt rpm replace ok

if [ "$olivares_started" = yes ]; then
  olivares_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
  echo "Olivares AI installed and started."
  echo "  It replaced the other Olivares AI package: olivares runs this package's binary and is ${olivares_enabled:-unknown}, as before."
else
  echo "Olivares AI installed."
  case "$olivares_state" in
    masked) echo "  olivares is masked and was not started; unmask it, then start it: sudo systemctl unmask olivares && sudo systemctl start olivares" ;;
    no-systemd) echo "  olivares ran before the package replacement; systemd is not running here, so it was not started. Start it with: sudo systemctl start olivares" ;;
    start-failed) echo "  olivares ran before the package replacement and did not start again; see: journalctl -u olivares" >&2 ;;
    *) echo "  olivares was $prior_enabled/$prior_active before the package replacement and stays stopped; start it with: sudo systemctl start olivares" ;;
  esac
fi
