#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# deb preinst and rpm %pre. The APK has none: on OpenRC the engine takes no pre-upgrade snapshot,
# since postinstall.sh writes the request only for systemd, and the APK declares no file to the
# service account. It runs from the NEW package before its files are unpacked, and it has three
# jobs. It refuses an upgrade that would leave the service stopped, and changes nothing then. Fresh
# installs, a Debian reinstall of a removed package and an abort-upgrade are never refused. A
# non-zero exit makes dpkg abort the unpack and rpm skip the package, so the installed version, its
# files and its running service stay as they are. Otherwise, on an RPM install that replaces another
# package of the family, it records the service's state before the replacement (olv_replaced); and
# it creates the service group and user when they do not exist (olv_accounts), so that the files
# unpacked next carry the owners the package declares for them.
#   deb  preinst install | install OLD | upgrade OLD | abort-upgrade NEW
#   rpm  %pre 1 (install) | 2 (upgrade)
set -eu

# After a package upgrade the engine refuses to boot when its store is PostgreSQL and it has no
# --admin-dsn or no pg_dump (cmd/olivares/packageupgrade.go), and the package then restarts it, so
# the host would be left stopped. This reads what the service reads: the data directory the unit
# names, the flags in OLIVARES_EXTRA_ARGS of /etc/olivares/olivares.env (systemd's EnvironmentFile:
# leading blanks allowed, the last assignment wins; split on whitespace, the last value of a flag
# wins) and, when no --dsn is given, the PostgreSQL files a quickstart saved in the data directory. An operator who allowed a privileged
# role (--allow-privileged-db-role, read as Go's strconv.ParseBool does) is not refused for the admin
# DSN, since whether the engine then uses --dsn for it depends on the live role, but still needs
# pg_dump. olv_pg_why gets "slug sentence" and the function returns 1 when the upgrade must not start.
olv_pg_why=
olv_pg_guard() {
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
    olv_pg_why="postgres-admin-dsn-missing this host stores its data in PostgreSQL without --admin-dsn, so the upgraded service would refuse to start (it takes a pg_dump snapshot first); add --admin-dsn=file:<path> to OLIVARES_EXTRA_ARGS in /etc/olivares/olivares.env, then upgrade again (docs/UPGRADE-AND-ROLLBACK.md)"
    return 1
  fi
  if ! ( PATH="$PATH:/usr/local/sbin:/usr/local/bin"; command -v pg_dump >/dev/null 2>&1 ); then
    olv_pg_why="postgres-pg-dump-missing this host stores its data in PostgreSQL and pg_dump is not installed, so the upgraded service would refuse to start (it takes a pg_dump snapshot first); install the PostgreSQL client package, then upgrade again (docs/UPGRADE-AND-ROLLBACK.md)"
    return 1
  fi
  return 0
}

# This boot's id (the kernel's boot_id, a UUID) binds the records below to this boot; empty when
# /proc cannot be read (a chroot), and then no record is written.
olv_boot=
if [ -r /proc/sys/kernel/random/boot_id ]; then
  read -r olv_boot 2>/dev/null </proc/sys/kernel/random/boot_id || olv_boot=
fi
case "$olv_boot" in *[!0-9a-f-]*) olv_boot= ;; esac
[ "${#olv_boot}" -eq 36 ] || olv_boot=

# The deb and the rpm declare /var/lib/olivares olivares:olivares 0750 and /etc/olivares/olivares.env
# root:olivares 0640, the owners postinstall.sh gives them, so that `rpm -V`, the check the install
# message names, finds a clean install as the package made it (dpkg --verify reads only contents).
# dpkg and rpm resolve those names when they unpack the files, after this script and before
# postinstall.sh: an account that does not exist yet would leave them root's. So the group and the user are created here, as postinstall.sh
# creates them where this script does not run, and what was created is recorded for postinstall.sh
# (a v1 record of this boot), which keeps root's own record of it (install-state): an uninstall then
# removes only the accounts the package created. Without a boot id there is no record, and the
# accounts are then kept on uninstall, the safe side.
olv_accounts() {
  olv_group_created=false
  olv_user_created=false
  if ! getent group olivares >/dev/null 2>&1; then
    if groupadd --system olivares 2>/dev/null; then olv_group_created=true; fi
  fi
  if ! getent passwd olivares >/dev/null 2>&1; then
    if useradd --system --gid olivares --home-dir /var/lib/olivares \
      --shell /usr/sbin/nologin --comment "Olivares AI" olivares 2>/dev/null; then
      olv_user_created=true
    fi
  fi
  [ "$olv_group_created$olv_user_created" != falsefalse ] || return 0
  [ -n "$olv_boot" ] || return 0
  if ! ( umask 077; rm -f /run/olivares.pkg-accounts.tmp &&
    printf 'schema=olivares.pkg-accounts/v1\nboot=%s\ngroup_created=%s\nuser_created=%s\n' \
      "$olv_boot" "$olv_group_created" "$olv_user_created" >/run/olivares.pkg-accounts.tmp &&
    mv -f /run/olivares.pkg-accounts.tmp /run/olivares.pkg-accounts ) 2>/dev/null; then
    echo "olivares package: record-not-written accounts" >&2
  fi
  return 0
}

# An RPM install (%pre 1) over the unit another package of the family installed is that package's
# replacement: "dnf swap olivares olivares-business", and back. RPM unpacks and configures this
# package before it erases the other one, whose %preun and %postun then run as for a removal: they
# stop and disable olivares, release the service account's user manager (linger) and remove the
# package state. So the state olivares has now, before this package changes anything, is recorded
# for this package's %post and %posttrans (rpm-posttrans.sh), which put it back once the erase is
# done. The record is a v1 record of this boot, bound to this package manager process (its pid and
# start time), so another transaction never reads it. A unit under /etc/systemd/system is an
# administrator's, not a package's, and a fresh install, an upgrade (%pre 2) and every deb or apk
# call find no record. Linger is read from logind's own file: loginctl answers only for a user
# that lingers or has a session.
olv_starttime() { # PID: field 22 of /proc/PID/stat, counted after the last ')'; unknown if unreadable
  olv_st=
  if [ -r "/proc/$1/stat" ]; then read -r olv_st 2>/dev/null <"/proc/$1/stat" || true; fi
  case "$olv_st" in *\)*) ;; *) echo unknown; return 0 ;; esac
  olv_st=${olv_st##*\)}
  # shellcheck disable=SC2086
  set -- $olv_st
  if [ $# -lt 20 ]; then echo unknown; return 0; fi
  eval "olv_st=\${20}"
  case "$olv_st" in '' | *[!0-9]*) echo unknown ;; *) echo "$olv_st" ;; esac
}
olv_replaced() {
  case "${1-}" in '' | *[!0-9]*) return 0 ;; esac
  olv_rf=/run/olivares.pkg-replaced
  rm -f "$olv_rf" 2>/dev/null || true
  [ "$1" = 1 ] && [ -e /usr/lib/systemd/system/olivares.service ] || return 0
  olv_r_enabled=unknown
  olv_r_active=unknown
  if command -v systemctl >/dev/null 2>&1; then
    olv_r_enabled=$(systemctl is-enabled olivares 2>/dev/null || true)
    olv_r_active=$(systemctl is-active olivares 2>/dev/null || true)
    case "$olv_r_enabled" in '' | *[!a-z-]*) olv_r_enabled=unknown ;; esac
    case "$olv_r_active" in '' | *[!a-z-]*) olv_r_active=unknown ;; esac
  fi
  olv_r_linger=no
  if [ -f /var/lib/systemd/linger/olivares ]; then olv_r_linger=yes; fi
  olv_r_batch=none
  if [ -x /usr/libexec/olivares/olivares-product-package-phase ]; then
    olv_r_batch=absent
    if [ -f /run/olivares-bridge/batch ] && [ ! -L /run/olivares-bridge/batch ]; then
      olv_v='' olv_tx='' olv_bn='' olv_x=''
      read -r olv_v olv_tx olv_bn olv_x 2>/dev/null </run/olivares-bridge/batch || olv_v=
      if [ "$olv_v" = v1 ] && [ -z "$olv_x" ] && [ "${#olv_tx}" -eq 32 ] && [ "${#olv_bn}" -le 20 ]; then
        case "$olv_tx" in
          *[!0-9a-f]*) ;;
          *) case "$olv_bn" in '' | 0* | *[!0-9]*) ;; *) olv_r_batch="$olv_tx.$olv_bn" ;; esac ;;
        esac
      fi
    fi
  fi
  olv_r_ppid_start=$(olv_starttime "$PPID")
  if [ -z "$olv_boot" ] || [ "$olv_r_ppid_start" = unknown ] || ! ( umask 077; rm -f "$olv_rf.tmp" &&
    printf 'schema=olivares.pkg-replaced/v1\nboot=%s\npid=%s\npid_start=%s\nppid=%s\nppid_start=%s\nbatch=%s\nmaintscript=n/a\nformat=rpm\nold=unknown\nnew=unknown\ncontract=upgrade-dispatch-v1\nstage=preinstall\nenabled=%s\nactive=%s\nlinger=%s\n' \
      "$olv_boot" "$$" "$(olv_starttime "$$")" "$PPID" "$olv_r_ppid_start" "$olv_r_batch" \
      "$olv_r_enabled" "$olv_r_active" "$olv_r_linger" >"$olv_rf.tmp" &&
    mv -f "$olv_rf.tmp" "$olv_rf" ) 2>/dev/null; then
    echo "olivares package: record-not-written replaced — this install replaces another Olivares AI package, whose removal next stops and disables olivares; then restore the state it had ($olv_r_enabled/$olv_r_active), for example: sudo systemctl enable --now olivares" >&2
  fi
  return 0
}

case "${1-}" in
  upgrade | 2)
    if ! olv_pg_guard; then
      echo "error: olivares package: refused: ${olv_pg_why%% *} — ${olv_pg_why#* }" >&2
      exit 1
    fi
    ;;
  abort-upgrade) exit 0 ;;
esac
olv_replaced "${1-}"
olv_accounts
exit 0
