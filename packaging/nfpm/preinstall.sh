#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# deb preinst and rpm %pre. The APK has none: on OpenRC the engine takes no pre-upgrade snapshot,
# since postinstall.sh writes the request only for systemd, and the APK declares no file to the
# service account. It runs from the NEW package before its files are unpacked, and it has four
# jobs. It refuses a plain upgrade (deb upgrade OLD NEW with OLD != NEW, or rpm %pre 2) that would
# leave a PostgreSQL service stopped, and changes nothing then. It refuses an rpm install or upgrade
# after the policy package whose module SELinux refused in the same transaction (olv_selinux_guard). A
# non-zero exit makes dpkg abort the unpack and rpm skip the package, so the installed version, its
# files and its running service stay as they are. Fresh installs, Debian same-version reinstalls
# (upgrade VER VER), Debian reinstalls of a removed package (install OLD), edition swaps (install /
# %pre 1) and abort-upgrade are never refused by the PostgreSQL upgrade guard here: on an edition
# swap apt removes the conflicting package before preinst runs and dnf/rpm erases the old package
# even after %pre 1 fails, so refusing the swap there would leave neither edition installed. They
# can still be refused below when the olivares account or its subordinate id ranges are missing and
# cannot be created or are held locked after waiting, or by olv_selinux_guard on RPM; an upgrade,
# reinstall or edition swap whose account and ranges already exist skips the lock check. Edition-
# switch pre-checks run in olivares edition-switch before invoking the package manager; manual swaps
# leave one edition installed and cleanly stopped with one recovery message until the snapshot
# prerequisites are met.
# Otherwise, on an RPM install that replaces another package of the family, it records the
# service's state before the replacement (olv_replaced); and it creates the service group and user
# when they do not exist (olv_accounts), so that the files unpacked next carry the owners the
# package declares for them.
#   deb  preinst install | install OLD | upgrade OLD [NEW] | abort-upgrade NEW
#   rpm  %pre 1 (install) | 2 (upgrade)
set -eu

# After a package upgrade the engine refuses to boot when its store is PostgreSQL and it has no
# --admin-dsn or no pg_dump (cmd/olivares/packageupgrade.go), and the package then restarts it, so
# the host would be left stopped. This reads what the service reads: the data directory the unit
# names, the flags in OLIVARES_EXTRA_ARGS of /etc/olivares/olivares.env (systemd's
# EnvironmentFile: leading blanks allowed, the last assignment wins; split on whitespace, the last
# value of a flag wins) and, when no --dsn is given, the PostgreSQL files a quickstart saved in the
# data directory. An operator who allowed a privileged role (--allow-privileged-db-role, read as
# Go's strconv.ParseBool does) is not refused for the admin DSN, since whether the engine then uses
# --dsn for it depends on the live role, but still needs pg_dump. olv_pg_why gets "slug sentence"
# and the function returns 1 when the upgrade must not start.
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

# olivares-selinux, which the rpm requires on a host with the targeted policy, installs before this
# package and fails its %post when the store does not hold its module olivares at priority 200: the
# sha256 semodule -lfull -m prints for it must be the one the package ships, so a module SELinux
# refused and an upgrade that kept the previous module are both caught. dnf 4 still completes such a
# transaction, and the engine would be installed or upgraded outside olivares_t; refusing here fails
# it, and an upgrade keeps the installed engine with the module it runs under. Nothing is read where
# the policy package ships no checksum (none is installed, or an earlier one that ships none), or while the
# store lacks container or pasta: openSUSE installs those in %posttrans, after this script, and
# olivares-selinux's own %posttrans fails the transaction there. olv_selinux_why gets "slug sentence".
olv_selinux_why=
olv_selinux_guard() {
  [ -r /usr/share/olivares-selinux/olivares.cil.sha256 ] || return 0
  olv_s_shipped=
  read -r olv_s_shipped </usr/share/olivares-selinux/olivares.cil.sha256 || true
  if ! olv_s_store=$(semodule -s targeted -lfull -m 2>/dev/null); then
    olv_selinux_why="selinux-store-unreadable semodule could not list the SELinux policy store, so the policy module olivares that olivares-selinux installs cannot be confirmed; repair the store (semodule -lfull), reinstall olivares-selinux, then install this package again"
    return 1
  fi
  printf '%s\n' "$olv_s_store" | awk '$2 == "container" { c = 1 } $2 == "pasta" { p = 1 } END { exit !(c && p) }' || return 0
  if [ -n "$olv_s_shipped" ] && printf '%s\n' "$olv_s_store" |
    awk -v sum="sha256:$olv_s_shipped" '$1 == 200 && $2 == "olivares" && $4 == sum { f = 1 } END { exit !f }'; then
    return 0
  fi
  olv_selinux_why="selinux-module-refused SELinux refused the policy module olivares that olivares-selinux installs (its message is above), so the engine would run outside its SELinux domain and start no session; fix the cause, reinstall olivares-selinux, then install this package again"
  return 1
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
# postinstall.sh: an account that does not exist yet would leave them root's. So the group and the user
# are created here, by the system's own account mechanism (systemd-sysusers where the system has it, else
# groupadd and useradd), and what was created is recorded for postinstall.sh (a v1 record of this boot),
# which keeps root's own record of it (install-state): an uninstall then removes only the accounts the
# package created. Without a boot id there is no record, and the accounts are then kept on uninstall.
# The account must also be usable, or the package refuses here: this script failing makes dpkg and rpm
# stop before any file is unpacked, so nothing is half-installed. Usable means:
# - the group and the user are in the local /etc/group and /etc/passwd, where dpkg resolves the owners it
#   unpacks (an account that only a directory service answers for through NSS left
#   /var/lib/olivares/public root's: measured on Ubuntu 26.04, the engine then failed at every start);
# - its home is /var/lib/olivares, the data directory, which the engine also reads as $HOME;
# - neither the user's uid nor the group's gid is 0.
# An installation the account already runs (its data directory and public/ owned by its uid) is never
# refused for the first two. The primary group and the shell are not checked: the unit sets
# Group=olivares and runs no login shell, and an account with another primary group was measured to
# install and run. olv_accounts_why gets "slug sentence".
olv_accounts_why=
olv_create_hint="sudo groupadd --system olivares; sudo useradd --system --gid olivares --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares"
olv_local() { # FILE: the account olivares has a line of its own in that local file
  [ -r "$1" ] && grep -q '^olivares:' "$1"
}
olv_runs_here() { # UID: the data directory and its public/ are that uid's (an installation it already runs)
  [ "$(stat -c %u /var/lib/olivares 2>/dev/null)" = "$1" ] &&
    [ "$(stat -c %u /var/lib/olivares/public 2>/dev/null)" = "$1" ]
}
olv_undo_group() { # a refusal leaves no group of its own making behind
  if [ "$olv_had_group" = false ] && getent group olivares >/dev/null 2>&1; then
    groupdel olivares >/dev/null 2>&1 || true
  fi
}
olv_create() {
  if command -v systemd-sysusers >/dev/null 2>&1; then
    if ! olv_a_out=$(printf '%s\n' 'g olivares -' 'u olivares - "Olivares AI" /var/lib/olivares /usr/sbin/nologin' |
      systemd-sysusers - 2>&1); then
      olv_undo_group
      olv_accounts_why="accounts-not-created systemd-sysusers could not create the service account olivares ($(printf '%s' "$olv_a_out" | tr '\n' ' ')); fix that (a read-only /etc, a full disk), or create the account yourself ($olv_create_hint), then install this package again"
      return 1
    fi
    return 0
  fi
  if [ "$olv_had_group" = false ]; then
    if ! command -v groupadd >/dev/null 2>&1; then
      olv_accounts_why="accounts-tools-missing groupadd is not installed, so the service account olivares cannot be created; install it (Debian, Ubuntu: sudo apt-get install passwd; Fedora, RHEL, AlmaLinux, Rocky Linux: sudo dnf install shadow-utils; openSUSE: sudo zypper install shadow), then install this package again"
      return 1
    fi
    if ! olv_a_out=$(groupadd --system olivares 2>&1); then
      olv_accounts_why="accounts-group-not-created groupadd --system olivares failed ($(printf '%s' "$olv_a_out" | tr '\n' ' ')); fix that (a stale /etc/group.lock or /etc/gshadow.lock, a read-only /etc), or create the group yourself (sudo groupadd --system olivares), then install this package again"
      return 1
    fi
  fi
  if [ "$olv_had_user" = false ]; then
    if ! command -v useradd >/dev/null 2>&1; then
      olv_undo_group
      olv_accounts_why="accounts-tools-missing useradd is not installed, so the service account olivares cannot be created; install it (Debian, Ubuntu: sudo apt-get install passwd; Fedora, RHEL, AlmaLinux, Rocky Linux: sudo dnf install shadow-utils; openSUSE: sudo zypper install shadow), then install this package again"
      return 1
    fi
    if ! olv_a_out=$(useradd --system --gid olivares --home-dir /var/lib/olivares \
      --shell /usr/sbin/nologin --comment "Olivares AI" olivares 2>&1); then
      olv_undo_group
      olv_accounts_why="accounts-user-not-created useradd --system --gid olivares olivares failed ($(printf '%s' "$olv_a_out" | tr '\n' ' ')); fix that (a stale /etc/passwd.lock or /etc/shadow.lock, a read-only /etc), or create the user yourself (sudo useradd --system --gid olivares --home-dir /var/lib/olivares --shell /usr/sbin/nologin olivares), then install this package again"
      return 1
    fi
  fi
}
olv_accounts() {
  olv_had_group=false
  olv_had_user=false
  if getent group olivares >/dev/null 2>&1; then olv_had_group=true; fi
  if getent passwd olivares >/dev/null 2>&1; then olv_had_user=true; fi
  if [ "$olv_had_group$olv_had_user" != truetrue ]; then
    olv_create || return 1
  fi
  olv_group_created=false
  olv_user_created=false
  if [ "$olv_had_group" = false ] && getent group olivares >/dev/null 2>&1; then olv_group_created=true; fi
  if [ "$olv_had_user" = false ] && getent passwd olivares >/dev/null 2>&1; then olv_user_created=true; fi
  olv_a_uid=$(getent passwd olivares | cut -d: -f3)
  olv_a_gid=$(getent group olivares | cut -d: -f3)
  case "$olv_a_uid:$olv_a_gid" in
    *[!0-9:]* | :* | *:) olv_accounts_why="accounts-unreadable the service account olivares or its group could not be read back (uid '$olv_a_uid', gid '$olv_a_gid'); check getent passwd olivares and getent group olivares, or create the account ($olv_create_hint), then install this package again"; return 1 ;;
  esac
  if [ "$olv_a_uid" = 0 ] || [ "$olv_a_gid" = 0 ]; then
    olv_accounts_why="accounts-root the service account olivares has uid $olv_a_uid and its group gid $olv_a_gid; the engine must not run as root: give olivares its own system uid and group (sudo userdel olivares, and the package creates it), then install this package again"
    return 1
  fi
  if ! olv_local /etc/passwd || ! olv_local /etc/group; then
    olv_runs_here "$olv_a_uid" && return 0
    olv_accounts_why="accounts-not-local the account olivares or its group is answered by a directory service (NSS), not by /etc/passwd and /etc/group, where the package manager resolves the owners of the files it unpacks, so they would be root's and the engine could not start; copy the entries into the local files, keeping their ids (getent group olivares | sudo tee -a /etc/group; getent passwd olivares | sudo tee -a /etc/passwd), then install this package again"
    return 1
  fi
  olv_a_home=$(getent passwd olivares | cut -d: -f6)
  if [ "$olv_a_home" != /var/lib/olivares ] && ! olv_runs_here "$olv_a_uid"; then
    olv_accounts_why="accounts-home the service account olivares has the home '$olv_a_home', not /var/lib/olivares, the data directory the engine uses as its home; set it (sudo usermod --home /var/lib/olivares olivares), then install this package again"
    return 1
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
    # A Debian same-version reinstall (preinst upgrade VER VER) runs no migration and needs no snapshot.
    if [ "${1-}" = upgrade ] && [ -n "${2-}" ] && [ "${2-}" = "${3-}" ]; then
      :
    elif ! olv_pg_guard; then
      echo "error: olivares package: refused: ${olv_pg_why%% *} — ${olv_pg_why#* }" >&2
      exit 1
    fi
    ;;
  abort-upgrade) exit 0 ;;
esac
case "${1-}" in
  1 | 2)
    if ! olv_selinux_guard; then
      echo "error: olivares package: refused: ${olv_selinux_why%% *} — ${olv_selinux_why#* }" >&2
      exit 1
    fi
    ;;
esac
# On RPM and deb systems the account also needs a subordinate uid and gid range (/etc/subuid, /etc/subgid)
# for the rootless session runtime; useradd and systemd-sysusers give a system user none. They are allocated
# here, beyond every existing range, so that a failure refuses the install before the unpack: allocated after
# it, in postinstall.sh, a PID-less /etc/passwd.lock (which usermod honors and systemd-sysusers does not)
# failed post-install after the files were unpacked, leaving a half-configured deb or an rpm recorded
# installed while the service never started. A lock held by a live process or an active POSIX/OFD lock on
# /etc/.pwd.lock is waited out for up to 15 s (matching lckpwdf); a lock file with no PID is refused at once,
# and a lock file naming a dead PID is left for usermod to clear. Ranges an administrator assigned are kept.
olv_subids_missing() {
  ! grep -q '^olivares:' /etc/subuid 2>/dev/null || ! grep -q '^olivares:' /etc/subgid 2>/dev/null
}
olv_lock_blocks() { # FILE: a lock file usermod does not clear itself; it removes one whose process is gone (shadow, commonio.c)
  [ -e "$1" ] || return 1
  # A running tool can unlink its lock between [ -e ] and opening it; treat a vanished lock as released,
  # and group the redirection so the shell's open-failure diagnostic does not leak to stderr.
  olv_lock_pid=$({ tr -d '\000' <"$1"; } 2>/dev/null) || return 1
  case "$olv_lock_pid" in '' | 0 | *[!0-9]*) return 0 ;; esac
  kill -0 "$olv_lock_pid" 2>/dev/null || return 1
  olv_lock_waits=true
  return 0
}
olv_locked() { # a lock usermod would fail on, or an active POSIX/OFD lock on /etc/.pwd.lock; olv_lock_waits says whether waiting can help
  olv_lock_waits=false
  if olv_subids_missing; then
    for olv_lock in /etc/passwd.lock /etc/shadow.lock /etc/subuid.lock /etc/subgid.lock; do
      if olv_lock_blocks "$olv_lock"; then
        if [ "$olv_lock_waits" = true ]; then
          olv_accounts_why="accounts-locked $olv_lock is held by process $olv_lock_pid, so the subordinate ids of the service account olivares cannot be allocated; wait for the running account tool (useradd, usermod, passwd, vipw) to finish, then install this package again"
        else
          olv_accounts_why="accounts-locked $olv_lock exists with no process id, so the subordinate ids of the service account olivares cannot be allocated; if no account tool (useradd, usermod, passwd, vipw) is running, remove it (sudo rm $olv_lock), then install this package again"
        fi
        return 0
      fi
    done
  fi
  # /etc/.pwd.lock is a permanent empty file on modern Linux; only an active POSIX or OFDLCK lock conflicts with lckpwdf/systemd-sysusers (not FLOCK).
  if [ -e /etc/.pwd.lock ] && [ -r /proc/locks ]; then
    olv_pwd_d=$(stat -c '%d' /etc/.pwd.lock 2>/dev/null || true)
    olv_pwd_i=$(stat -c '%i' /etc/.pwd.lock 2>/dev/null || true)
    case "$olv_pwd_d:$olv_pwd_i" in
      :* | *: | *[!0-9:]*) ;;
      *)
        olv_pwd_maj=$(( (olv_pwd_d / 256) % 4096 ))
        olv_pwd_min=$(( (olv_pwd_d % 256) + ((olv_pwd_d / 1048576) * 256) ))
        olv_pwd_key=$(printf '%02x:%02x:%s' "$olv_pwd_maj" "$olv_pwd_min" "$olv_pwd_i")
        olv_pwd_pid=$(awk -v k="$olv_pwd_key" '($2 == "POSIX" || $2 == "OFDLCK") && $6 == k { print $5; exit }' /proc/locks 2>/dev/null || true)
        if [ -n "$olv_pwd_pid" ]; then
          olv_lock_waits=true
          olv_pwd_who="another process"
          case "$olv_pwd_pid" in
            '' | 0 | *[!0-9]*) ;;
            *)
              olv_pwd_comm=$({ tr -d '\000\r\n' <"/proc/$olv_pwd_pid/comm"; } 2>/dev/null) || olv_pwd_comm=
              if [ -n "$olv_pwd_comm" ]; then
                olv_pwd_who="process $olv_pwd_pid ($olv_pwd_comm)"
              else
                olv_pwd_who="process $olv_pwd_pid"
              fi
              ;;
          esac
          olv_accounts_why="accounts-locked /etc/.pwd.lock is held by $olv_pwd_who, so the service account olivares cannot be updated; wait for the running account tool (useradd, usermod, passwd, vipw, systemd-sysusers) to finish, then install this package again"
          return 0
        fi
        ;;
    esac
  fi
  return 1
}
olv_undo_accounts() { # a refusal after olv_accounts leaves no account of its own making behind
  if [ "${olv_user_created-false}" = true ]; then
    userdel olivares >/dev/null 2>&1 || true
    # userdel also removes a same-named primary group without other members (USERGROUPS_ENAB): put back one this run did not create.
    if [ "${olv_had_group-false}" = true ] && ! getent group olivares >/dev/null 2>&1; then
      groupadd --system --gid "$olv_a_gid" olivares >/dev/null 2>&1 || true
    fi
  fi
  if [ "${olv_group_created-false}" = true ]; then groupdel olivares >/dev/null 2>&1 || true; fi
  rm -f /run/olivares.pkg-accounts 2>/dev/null || true
}
olv_subids() {
  olv_subids_missing || return 0
  if ! command -v usermod >/dev/null 2>&1; then
    olv_accounts_why="accounts-tools-missing usermod is not installed, so the subordinate ids of the service account olivares cannot be allocated; install it (Debian, Ubuntu: sudo apt-get install passwd; Fedora, RHEL, AlmaLinux, Rocky Linux: sudo dnf install shadow-utils; openSUSE: sudo zypper install shadow), then install this package again"
    return 1
  fi
  olv_id_args=
  olv_subuid_created=false
  olv_subgid_created=false
  for olv_id_kind in uids gids; do
    case "$olv_id_kind" in uids) olv_id_file=/etc/subuid ;; gids) olv_id_file=/etc/subgid ;; esac
    if [ ! -e "$olv_id_file" ]; then
      if install -m 0644 /dev/null "$olv_id_file" 2>/dev/null; then
        case "$olv_id_kind" in uids) olv_subuid_created=true ;; gids) olv_subgid_created=true ;; esac
      fi
    fi
    grep -q '^olivares:' "$olv_id_file" 2>/dev/null && continue
    olv_id_start=$(awk -F: 'BEGIN { n=100000 } NF==3 && $2+$3>n { n=$2+$3 } END { printf "%.0f", n }' "$olv_id_file" 2>/dev/null) || olv_id_start=
    case "$olv_id_start" in '' | *[!0-9]*) olv_id_start=100000 ;; esac
    olv_id_args="$olv_id_args --add-sub$olv_id_kind $olv_id_start-$((olv_id_start + 65535))"
  done
  [ -n "$olv_id_args" ] || return 0
  # Every missing range goes in one usermod call: it locks and checks both files before it writes either, so a
  # refusal writes no range and there is none to take back. A range cannot be taken back from an account in use:
  # usermod --del-subuids refuses while a process runs as the account, as the service does during an upgrade.
  # shellcheck disable=SC2086 # olv_id_args is the list of options built above, digits and dashes only
  if ! olv_a_out=$(usermod $olv_id_args olivares 2>&1); then
    # Nor does a subordinate-id file this run created, still empty, stay behind a refusal.
    if [ "$olv_subuid_created" = true ] && [ -e /etc/subuid ] && [ ! -s /etc/subuid ]; then rm -f /etc/subuid 2>/dev/null || true; fi
    if [ "$olv_subgid_created" = true ] && [ -e /etc/subgid ] && [ ! -s /etc/subgid ]; then rm -f /etc/subgid 2>/dev/null || true; fi
    olv_accounts_why="accounts-subids-not-allocated usermod$olv_id_args olivares failed ($(printf '%s' "$olv_a_out" | tr '\n' ' ')); fix that (a stale lock file in /etc, a read-only /etc), or assign the ranges yourself (sudo usermod$olv_id_args olivares), then install this package again"
    return 1
  fi
  return 0
}

olv_replaced "${1-}"
# A running account tool holds its locks briefly: wait 1 s at a time up to 15 s (matching lckpwdf).
olv_lock_tries=0
while { olv_subids_missing || ! getent group olivares >/dev/null 2>&1 || ! getent passwd olivares >/dev/null 2>&1; } && olv_locked; do
  olv_lock_tries=$((olv_lock_tries + 1))
  if [ "$olv_lock_waits" = false ] || [ "$olv_lock_tries" -gt 15 ]; then
    echo "error: olivares package: refused: ${olv_accounts_why%% *} — ${olv_accounts_why#* }" >&2
    exit 1
  fi
  sleep 1
done
# Check usermod before creating the account when ranges are missing, so a host without shadow tools
# (no usermod and no userdel/groupdel) is not left with an orphaned olivares account on refusal.
if olv_subids_missing && ! command -v usermod >/dev/null 2>&1; then
  echo "error: olivares package: refused: accounts-tools-missing — usermod is not installed, so the subordinate ids of the service account olivares cannot be allocated; install it (Debian, Ubuntu: sudo apt-get install passwd; Fedora, RHEL, AlmaLinux, Rocky Linux: sudo dnf install shadow-utils; openSUSE: sudo zypper install shadow), then install this package again" >&2
  exit 1
fi
if ! olv_accounts; then
  echo "error: olivares package: refused: ${olv_accounts_why%% *} — ${olv_accounts_why#* }" >&2
  exit 1
fi
if ! olv_subids; then
  olv_undo_accounts
  echo "error: olivares package: refused: ${olv_accounts_why%% *} — ${olv_accounts_why#* }" >&2
  exit 1
fi
exit 0
