#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# deb preinst and rpm %pre. The APK has none: on OpenRC the engine takes no pre-upgrade snapshot,
# since postinstall.sh writes the request only for systemd, and the APK declares no file to the
# service account. It runs from the NEW package before its files are unpacked, and it has two jobs.
# It refuses an upgrade that would leave the service stopped, and changes nothing then. Fresh
# installs, a Debian reinstall of a removed package and an abort-upgrade are never refused. A
# non-zero exit makes dpkg abort the unpack and rpm skip the package, so the installed version, its
# files and its running service stay as they are. Otherwise it creates the service group and user
# when they do not exist (olv_accounts), so that the files unpacked next carry the owners the
# package declares for them.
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
  olv_b=
  if [ -r /proc/sys/kernel/random/boot_id ]; then
    read -r olv_b 2>/dev/null </proc/sys/kernel/random/boot_id || olv_b=
  fi
  case "$olv_b" in *[!0-9a-f-]* | '') return 0 ;; esac
  [ "${#olv_b}" -eq 36 ] || return 0
  if ! ( umask 077; rm -f /run/olivares.pkg-accounts.tmp &&
    printf 'schema=olivares.pkg-accounts/v1\nboot=%s\ngroup_created=%s\nuser_created=%s\n' \
      "$olv_b" "$olv_group_created" "$olv_user_created" >/run/olivares.pkg-accounts.tmp &&
    mv -f /run/olivares.pkg-accounts.tmp /run/olivares.pkg-accounts ) 2>/dev/null; then
    echo "olivares package: record-not-written accounts" >&2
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
olv_accounts
exit 0
