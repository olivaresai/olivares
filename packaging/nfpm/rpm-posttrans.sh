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
# there is no replacement to undo, and a stale record is dropped. A removal never runs it.
# Every other transaction (an upgrade, a reinstall, a fresh install) ends with the service on this
# package's binary: see finish_update below. After a fresh install it prints the next steps.
#   rpm  %posttrans [N]   (rpm may pass a count; its value is not used)
set +x   # zypper runs %posttrans under "rpm -vv", which traces the shell, and hides only the trace lines that begin with "+ "
set -eu
snapshot_request=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${snapshot_request:-}"' EXIT   # every exit, success or not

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
replaced_path=/run/olivares.pkg-replaced-path
# olv_same_transaction FILE: the record was written by a scriptlet of this transaction, which the
# same package manager process runs: the same parent pid, started at the same time.
olv_same_transaction() {
  [ "$olv_ppid_start" != unknown ] &&
    [ "$(sed -n 's/^ppid=//p' "$1")" = "$olv_ppid" ] &&
    [ "$(sed -n 's/^ppid_start=//p' "$1")" = "$olv_ppid_start" ]
}
# The end of an upgrade, a reinstall or a fresh install: olivares runs this package's binary. RPM puts
# /usr/bin/olivares in place by a rename, so an engine started before keeps running the replaced file,
# which the kernel names "/usr/bin/olivares (deleted)" in /proc/<pid>/exe. The %post restarts it when the
# installed package's scripts honor the upgrade contract. When nothing shows that they do (the contract
# marker no longer matches the install manifest, after a file-level restore for one, or the scripts
# predate the contract), the %post restarts nothing, because a %preun of the old kind stops and disables
# olivares after it; it records the state it saw as pending (and upgraded) instead, and a current %preun
# withdraws the pending record. Here, after every %preun, the state a pending or upgraded record of this
# transaction holds is put back, and a service that still runs the replaced binary (or whose %post left
# the restart to %posttrans) is restarted. Nothing is said when nothing was needed. A masked unit is never
# unmasked; the appliance's package-phase owner alone starts the product there; and without a running
# systemd (a chroot, a container build, the installer) nothing is started.
pending=/run/olivares.pkg-pending
upgraded=/run/olivares.pkg-upgraded
# olv_engine_read: olv_engine is replaced (the service's main process runs a binary that is no longer at
# its path), current, none (no main process), or unreadable; olv_main is the process.
olv_engine_read() {
  olv_engine=unreadable
  olv_main=$(systemctl show -p MainPID --value olivares 2>/dev/null || true)
  case "$olv_main" in
    0) olv_engine=none; return 0 ;;
    ''|*[!0-9]*) olv_main=unknown; return 0 ;;
  esac
  olv_exe=$(readlink "/proc/$olv_main/exe" 2>/dev/null) || return 0
  case "$olv_exe" in
    '') ;;
    *' (deleted)') olv_engine=replaced ;;
    *) olv_engine=current ;;
  esac
}
finish_update() {
  olv_up_want=
  if olv_record_ok upgraded "$upgraded" && grep -qx 'stage=postinstall' "$upgraded" &&
    olv_same_transaction "$upgraded"; then
    up_en=$(sed -n 's/^enabled=//p' "$upgraded")
    up_ac=$(sed -n 's/^active=//p' "$upgraded")
    [ -n "$up_en" ] && [ -n "$up_ac" ] && olv_up_want="$up_en/$up_ac"
  fi
  rm -f "$upgraded"
  [ ! -x /usr/libexec/olivares/olivares-product-package-phase ] || return 0
  command -v systemctl >/dev/null 2>&1 && [ ! -d /run/install ] || return 0
  case "$(systemctl is-system-running 2>/dev/null || true)" in offline|unknown|'') return 0 ;; esac
  action=upgrade
  olv_en=$(systemctl is-enabled olivares 2>/dev/null || true)
  olv_ac=$(systemctl is-active olivares 2>/dev/null || true)
  case "$olv_en" in ''|*[!a-z-]*) olv_en=unknown ;; esac
  case "$olv_ac" in ''|*[!a-z-]*) olv_ac=unknown ;; esac
  olv_prior=$(olv_active "$olv_ac")
  # The state the %post saw, when a %preun of the old kind may have undone it after.
  olv_want=
  if olv_record_ok pending "$pending" && grep -qx 'condition=replaced-package-may-disable' "$pending" &&
    olv_same_transaction "$pending"; then
    olv_want=$(sed -n 's/^prior=//p' "$pending")
    case "$olv_want" in */*) ;; *) olv_want= ;; esac
  fi
  olv_said=
  olv_enable_failed=no
  case "$olv_en" in
    masked|masked-runtime)
      olv_engine=none
      [ "$olv_ac" != active ] || olv_engine_read
      if [ "$olv_engine" = replaced ]; then
        olv_stopped=no
        receipt rpm "$action" ok
        echo "Olivares AI: olivares is masked and still runs the binary this update replaced; unmask it, then restart it: sudo systemctl unmask olivares && sudo systemctl restart olivares" >&2
      elif [ "${olv_want#*/}" = active ] && [ "$olv_ac" != active ]; then
        olv_stopped=no
        receipt rpm "$action" ok
        echo "Olivares AI: olivares ran before this update and is masked now, so it was not started; unmask it, then start it: sudo systemctl unmask olivares && sudo systemctl start olivares" >&2
      fi
      return 0 ;;
  esac
  if [ "${olv_want%/*}" = enabled ] && [ "$olv_en" = disabled ]; then
    if systemctl enable olivares >/dev/null 2>&1; then
      olv_said="enabled again"
    else
      olv_enable_failed=yes
      echo "Olivares AI: olivares was enabled before this update and could not be enabled again; enable it with: sudo systemctl enable olivares" >&2
    fi
  fi
  olv_restart=
  if [ "$olv_ac" = active ]; then
    olv_engine_read
    case "$olv_engine" in
      replaced) olv_restart="it still ran the binary this update replaced" ;;
      none)
        # When MainPID is not reported (for instance in a harness without a live process)
        # and %post recorded an unvouched active upgrade, restart to pick up the new binary.
        if [ "${olv_up_want#*/}" = active ]; then
          olv_restart="restarted on this package's binary"
        fi ;;
      unreadable)
        olv_stopped=no
        receipt rpm "$action" ok
        echo "Olivares AI: whether olivares runs this package's binary could not be read (/proc/$olv_main/exe); make sure it does: sudo systemctl restart olivares" >&2
        return 0 ;;
    esac
  elif [ "${olv_want#*/}" = active ]; then
    olv_restart="the replaced package's %preun had stopped it"
  fi
  if [ -z "$olv_restart" ]; then
    if [ -n "$olv_said" ]; then
      rm -f "$pending"
      olv_stopped=no
      receipt rpm "$action" ok
      echo "Olivares AI: olivares is $olv_said, as before this update (the replaced package's %preun had disabled it)."
    fi
    return 0
  fi
  olv_stopped=no
  if systemctl restart olivares && systemctl is-active olivares >/dev/null 2>&1; then
    olv_engine_read
    if [ "$olv_engine" != replaced ]; then
      [ "$olv_enable_failed" = yes ] || rm -f "$pending"
      receipt rpm "$action" ok
      case "$olv_restart" in
        *"restarted on this package's binary"*)
          echo "Olivares AI: olivares was restarted and runs this package's binary now ($olv_restart${olv_said:+; it is $olv_said})." ;;
        *)
          echo "Olivares AI: olivares was restarted and runs this package's binary now ($olv_restart; restarted on this package's binary${olv_said:+; it is $olv_said})." ;;
      esac
      return 0
    fi
  fi
  receipt rpm "$action" ok
  echo "Olivares AI: olivares did not start again on this package's binary ($olv_restart); see journalctl -u olivares, then run: sudo systemctl restart olivares" >&2
}
if ! olv_record_ok replaced "$replaced" || ! grep -qx 'stage=postinstall' "$replaced" ||
  ! olv_same_transaction "$replaced"; then
  rm -f "$replaced" "$replaced_path"
  finish_update
  # The next steps of a fresh install, which this package's %post kept for the end of the transaction: the scripts of
  # the packages installed with this one have printed by now, so the address and the token command come last.
  next_steps=/run/olivares.pkg-next-steps
  if [ -f "$next_steps" ] && [ ! -L "$next_steps" ]; then cat "$next_steps" || true; fi
  rm -f "$next_steps"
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
olv_has_replaced_path=no
prior_path_present=no
prior_path_enabled=absent
prior_path_active=absent
if olv_record_ok replaced-path "$replaced_path" && olv_same_transaction "$replaced_path"; then
  olv_has_replaced_path=yes
  prior_path_present=$(sed -n 's/^path_present=//p' "$replaced_path")
  prior_path_enabled=$(sed -n 's/^path_enabled=//p' "$replaced_path")
  prior_path_active=$(sed -n 's/^path_active=//p' "$replaced_path")
  case "$prior_path_present" in yes|no) ;; *) prior_path_present=no ;; esac
  case "$prior_path_enabled" in ''|*[!a-z-]*) prior_path_enabled=unknown ;; esac
  case "$prior_path_active" in ''|*[!a-z-]*) prior_path_active=unknown ;; esac
fi
rm -f "$replaced_path"
case "$prior_enabled" in ''|*[!a-z-]*) prior_enabled=unknown ;; esac
case "$prior_active" in ''|*[!a-z-]*) prior_active=unknown ;; esac
# Between two tries of Restart=on-failure systemd says activating: the service was not stopped.
case "$prior_active" in activating|reloading|refreshing) prior_active=active ;; esac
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

# Publish the pre-migration snapshot request after the replaced package's %postun has run
# (an older package's %postun deletes /var/lib/olivares-package including any request %post
# wrote). The engine consumes this request before opening or migrating the store.
pretransaction_request=no
if [ -f "$package_state_dir/upgrade-snapshot" ] && [ ! -L "$package_state_dir/upgrade-snapshot" ] &&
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

if [ "$pretransaction_request" = no ]; then
  state_dir_safe "$package_state_dir" ||
    refuse snapshot-request-failed "cannot stage a pre-migration snapshot request: $package_state_dir is unsafe; olivares was left stopped — fix the cause and start it with: sudo systemctl enable --now olivares"
  snapshot_request=$(mktemp "$package_state_dir/upgrade-snapshot.if-needed.XXXXXXXX") ||
    refuse snapshot-request-failed "cannot stage a pre-migration snapshot request; olivares was left stopped — fix the cause and start it with: sudo systemctl enable --now olivares"
  if ! { printf '%s\n' "${snapshot_request##*/}" >"$snapshot_request" &&
    chmod 0644 "$snapshot_request" &&
    sync "$snapshot_request" &&
    mv -T "$snapshot_request" "$package_state_dir/upgrade-snapshot" &&
    sync "$package_state_dir" && sync "${package_state_dir%/*}"; }; then
    rm -f "$snapshot_request"
    refuse snapshot-request-failed "cannot publish the pre-migration snapshot request; olivares was left stopped — fix the cause and start it with: sudo systemctl enable --now olivares"
  fi
  if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled && command -v restorecon >/dev/null 2>&1 &&
    ! restorecon "$package_state_dir/upgrade-snapshot"; then
    echo "olivares package: could not relabel $package_state_dir/upgrade-snapshot; under SELinux the engine refuses its first start after this package replacement (restorecon $package_state_dir/upgrade-snapshot, then start it)" >&2
  fi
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
    elif ! olv_pg_snapshot_missing; then
      olivares_state=$olv_pg_missing_why
    elif systemctl restart olivares && systemctl is-active olivares >/dev/null 2>&1; then
      olivares_started=yes
    else
      olivares_state=start-failed
    fi
  elif [ -z "$olivares_state" ] && ! olv_pg_snapshot_missing; then
    olivares_state=$olv_pg_missing_why
  fi
fi
# An RPM edition swap (for example `dnf swap olivares olivares-business`, or back) skips
# postinstall.sh's install and upgrade path-unit blocks (action=install, rpm_replacing=yes).
# Enable the path unit once when replacing a release prior to olivares-edition-switch.path, and
# restore the exact enabled/active state recorded by preinstall.sh otherwise: repair an enabled
# path unit that an earlier release left failed (unit-start-limit-hit), and never re-enable or
# start a path unit the administrator disabled, stopped or masked.
if [ "$olv_systemd" = yes ] && [ ! -x /usr/libexec/olivares/olivares-entitled-repo ] &&
  [ -f /usr/lib/systemd/system/olivares-edition-switch.path ]; then
  olv_cur_path_en=$(systemctl is-enabled olivares-edition-switch.path 2>/dev/null || true)
  case "$olv_cur_path_en" in
    masked|masked-runtime) ;;
    *)
      if [ "$olv_has_replaced_path" = yes ]; then
        if [ "$prior_path_present" = no ]; then
          systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
          systemctl enable --now olivares-edition-switch.path >/dev/null 2>&1 || true
        else
          case "$prior_path_enabled/$prior_path_active" in
            enabled/active|enabled/failed)
              systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
              systemctl enable olivares-edition-switch.path >/dev/null 2>&1 || true
              systemctl restart olivares-edition-switch.path >/dev/null 2>&1 ||
                echo "Olivares AI: olivares-edition-switch.path did not restart; see: systemctl status olivares-edition-switch.path" >&2 ;;
            enabled/*)
              systemctl enable olivares-edition-switch.path >/dev/null 2>&1 || true ;;
            */active)
              systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
              systemctl restart olivares-edition-switch.path >/dev/null 2>&1 ||
                echo "Olivares AI: olivares-edition-switch.path did not restart; see: systemctl status olivares-edition-switch.path" >&2 ;;
          esac
        fi
      elif [ ! -e "$package_state_dir/edition-switch-path-configured" ]; then
        systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
        systemctl enable --now olivares-edition-switch.path >/dev/null 2>&1 || true
      elif [ "$olv_cur_path_en" = enabled ]; then
        case "$(systemctl is-active olivares-edition-switch.path 2>/dev/null || true)" in
          active|failed)
            systemctl reset-failed olivares-edition-switch.service olivares-edition-switch.path >/dev/null 2>&1 || true
            systemctl restart olivares-edition-switch.path >/dev/null 2>&1 ||
              echo "Olivares AI: olivares-edition-switch.path did not restart; see: systemctl status olivares-edition-switch.path" >&2 ;;
        esac
      fi ;;
  esac
  if [ -d "$package_state_dir" ] && [ ! -L "$package_state_dir" ]; then
    : >"$package_state_dir/edition-switch-path-configured" 2>/dev/null || true
  fi
fi
olv_stopped=no
receipt rpm replace ok

if [ "$olivares_started" = yes ]; then
  olivares_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
  echo "Olivares AI installed and started."
  olv_runs=$(/usr/bin/olivares version 2>/dev/null | sed -n '1s/^olivares \([0-9][0-9A-Za-z.+~-]*\) .*/ (\1)/p')
  echo "  It replaced the other Olivares AI package: olivares runs this package's binary$olv_runs and is ${olivares_enabled:-unknown}, as before."
else
  echo "Olivares AI installed."
  case "$olivares_state" in
    pg-admin-dsn-missing)
      echo "  olivares was left stopped; your PostgreSQL data is untouched and unmigrated: this host stores its data in PostgreSQL without --admin-dsn, so no migration may run until a pre-migration snapshot can be captured. Add --admin-dsn=file:<path> to OLIVARES_EXTRA_ARGS in /etc/olivares/olivares.env, then run: sudo systemctl start olivares (docs/UPGRADE-AND-ROLLBACK.md)" >&2 ;;
    pg-dump-missing)
      echo "  olivares was left stopped; your PostgreSQL data is untouched and unmigrated: this host stores its data in PostgreSQL and pg_dump is not installed, so no migration may run until a pre-migration snapshot can be captured. Install the PostgreSQL client package, then run: sudo systemctl start olivares (docs/UPGRADE-AND-ROLLBACK.md)" >&2 ;;
    masked) echo "  olivares is masked and was not started; unmask it, then start it: sudo systemctl unmask olivares && sudo systemctl start olivares" ;;
    no-systemd) echo "  olivares ran before the package replacement; systemd is not running here, so it was not started. Start it with: sudo systemctl start olivares" ;;
    start-failed) echo "  olivares ran before the package replacement and did not start again; see: journalctl -u olivares" >&2 ;;
    *) echo "  olivares was $prior_enabled/$prior_active before the package replacement and stays stopped; start it with: sudo systemctl start olivares" ;;
  esac
fi
