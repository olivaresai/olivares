#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Script-level upgrade, removal and purge matrix for the nFPM maintainer scripts
# (PKG-L1). It EXECUTES the shipped packaging/nfpm/*.sh, and the ccf7ea20 copies in
# scripts/fixtures/package-upgrade/ccf7ea20/ for the old side, in the order each
# package manager calls them:
#   Debian Policy 6.6   old-prerm upgrade NEW; old-postrm upgrade NEW; new-postinst configure OLD
#   rpm-scriptlets(7)   new %post 2; old %preun 1; old %postun 1  (erase: %preun 0; %postun 0)
#                       replace (dnf swap): new %pre 1; new %post 1; old %preun 0; old %postun 0; new %posttrans
#   apk-tools           .pre-upgrade NEW OLD; .post-upgrade NEW OLD  (deinstall: one version)
# Each run happens in a throwaway root: the script's absolute product paths get that
# root as a prefix, by one fixed table, and nothing else in the script changes (checked).
# systemctl, rc-service, rc-update, the olivares uninstall engine and the account tools
# are recording stubs over a small state model. This is not a package manager and not an
# init system: the built-archive matrix (scripts/test-package-upgrade-matrix.sh) runs the
# real control archives on the hosted vehicle.
#
# r2 adds the read-r1 cells: the Debian recovery bound to the transaction (fresh install,
# remove then reinstall, upgrade then unwind, downgrade then re-upgrade), every refused
# combination, deconfigure and its unwind, postremove without evidence, the appliance
# banner, and the systemd enablement states beyond enabled, disabled and masked.
# dpkg is used only for "dpkg --compare-versions", a pure comparison; any other dpkg
# call is recorded as a package operation and fails its cell. A host without /usr/bin/dpkg
# (a runner that is not Debian-based) orders the fixture versions with GNU "sort -V" instead,
# which puts "~" before the end as dpkg does for these plain versions: test-only, and the
# `lt` operator is the only one the scripts use.
#
# Exit 0: every cell holds. Exit 1: a measured cell failed. Exit 2: could not look.
# The old→new rows measure the ccf7ea20 prerm's stop and disable and report it as a
# DEFECT with the recovery the new postinstall names; they are never counted as a pass
# of the upgrade contract.
set -euo pipefail

# Fixture parents must be closed to group writes, regardless of the lab login umask.
umask 022
LC_ALL=C
export LC_ALL
me=test-package-upgrade-scripts

could_not_look() {
	printf '%s: COULD NOT CHECK — %s\n' "$me" "$*" >&2
	exit 2
}

root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
new_dir="$root/packaging/nfpm"
old_dir="$root/scripts/fixtures/package-upgrade/ccf7ea20"
for tool in sh python3 sha256sum mktemp grep sed find sort; do
	command -v "$tool" >/dev/null 2>&1 || could_not_look "missing $tool"
done
# ver_lt A B: A sorts before B. dpkg when the host has it, else GNU sort -V (see the header).
ver_lt() {
	if [[ -x /usr/bin/dpkg ]]; then /usr/bin/dpkg --compare-versions "$1" lt "$2"; return; fi
	[[ "$1" != "$2" && "$(printf '%s\n%s\n' "$1" "$2" | sort -V | sed -n 1p)" == "$1" ]]
}
# Neither dpkg nor a sort -V that orders "~" first: the fixture ordering cannot be judged.
{ ver_lt 0.9 1.0 && ver_lt '1.0~rc1' 1.0 && ! ver_lt 1.0 '1.0~rc1' && ! ver_lt 1.0 1.0; } ||
	could_not_look "cannot order versions: no /usr/bin/dpkg, and sort -V does not sort 1.0~rc1 before 1.0"
# The held-lock cells of 6j read /proc/locks. A developer machine without it skips them visibly; CI must run them.
if [[ ! -r /proc/locks && "${GITHUB_ACTIONS:-}" == true ]]; then could_not_look "cannot read /proc/locks, which the held-lock cells need"; fi
sweep_lib="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/lib/scratch-sweep.sh"
[[ -f "$sweep_lib" ]] || could_not_look "missing $sweep_lib"
# shellcheck source=lib/scratch-sweep.sh
. "$sweep_lib"
scratch_parent="$(scratch_parent_of "${TMPDIR:-}")" ||
	could_not_look "TMPDIR must be an existing absolute directory other than / (got '${TMPDIR:-}')"

# The old side is the exact ccf7ea20 bytes. An edited copy is not a measurement.
while read -r sum name; do
	[[ -f "$old_dir/$name" ]] || could_not_look "old fixture missing: $old_dir/$name"
	[[ "$(sha256sum "$old_dir/$name" | cut -d' ' -f1)" == "$sum" ]] ||
		could_not_look "old fixture $name is not the ccf7ea20 script (digest differs)"
done <<'SUMS'
489b5be0f670199511eaf5b9263e0dc0f92949d2999c8a4f08a4cb560a70d31a preremove.sh
4b83ee7c5da56bec10fd0bc7fc4bffab3788a7672e64fc3d0fbea7f93d55e75a postinstall.sh
728bf915d0f42f3e3ac7bb39d413a58df7b8b4aaff74eda89012dcd1fe888a5f postremove.sh
973dcb4103367a93c720fa845668c4bdc35b3735b4495834cb9bff1dc7608019 apk-preupgrade.sh
SUMS
for name in preremove.sh postinstall.sh postremove.sh apk-preupgrade.sh; do
	[[ -f "$new_dir/$name" ]] || could_not_look "missing $new_dir/$name"
done

# A killed run (a cancelled job: SIGKILL, no EXIT trap) leaves its case roots with their link to /proc, which stops the
# runner's cleanup of _temp part way; scripts/lib/scratch-sweep.sh marks this run's scratch and removes what such a run left.
scratch="$(mktemp -d "$scratch_parent/pkg-upgrade-scripts.XXXXXX")"
engine_pids=
race_pid=
cleanup() {
	[[ -z "$race_pid" ]] || kill "$race_pid" 2>/dev/null || true
	# shellcheck disable=SC2086 # the list of engine processes the cells started
	[[ -z "$engine_pids" ]] || kill $engine_pids 2>/dev/null || true
	case "$scratch" in "$scratch_parent"/pkg-upgrade-scripts.*) rm -rf -- "$scratch" ;; esac
}
trap cleanup EXIT INT TERM
scratch_stamp "$scratch" || printf '%s: note: could not mark %s with its owner; it is left to the day rule\n' "$me" "$scratch" >&2
scratch_sweep "$scratch_parent" pkg-upgrade-scripts "$scratch"

failures=0
defects=0
sys_path=
run_timeout=
run_env=
run_sh=
checker="$root/scripts/fixtures/package-upgrade/records-v1/check-records-v1.py"
[[ -f "$checker" ]] || could_not_look "missing $checker"
n=0
ok() { n=$((n + 1)); printf 'ok %d - %s\n' "$n" "$*"; }
not_ok() { n=$((n + 1)); failures=$((failures + 1)); printf 'not ok %d - %s\n' "$n" "$*"; }
defect() { n=$((n + 1)); defects=$((defects + 1)); printf 'DEFECT %d - %s\n' "$n" "$*"; }

# --- sandbox ------------------------------------------------------------------------
# The fixed prefix table. Only these product paths move under the case root.
rewrite() {
	python3 - "$1" "$2" "$3" <<'PY'
import re, sys
src, dst, box = sys.argv[1], sys.argv[2], sys.argv[3]
text = open(src, encoding="utf-8").read()
prefixes = [
    "/usr/lib/olivares", "/usr/lib/systemd/system", "/usr/libexec/olivares",
    "/usr/bin/olivares", "/usr/share/olivares", "/etc/init.d/olivares",
    "/etc/subuid", "/etc/subgid", "/etc/passwd", "/etc/group", "/etc/shadow", "/etc/gshadow", "/etc/.pwd.lock", "/etc/olivares", "/var/lib/olivares", "/var/log/olivares", "/run/olivares",
    "/etc/systemd/system", "/etc/apparmor.d", "/sys/kernel/security/apparmor", "/boot", "/proc",
    "/var/lib/systemd/linger",
    "/run/install", "/run/initramfs",
    # The PostgreSQL guard looks for pg_dump here too: a runner's own /usr/local/bin must not decide a cell.
    "/usr/local/sbin", "/usr/local/bin",
]
restriction = "/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
prefixes.insert(0, restriction)
mapping = {p: box + p for p in prefixes}
# Keep the live /proc stat/boot probes, but isolate the Ubuntu switch on any host.
mapping[restriction] = box + "/state/userns-switch"
pat = re.compile(r"(?<![\w./-])(" + "|".join(re.escape(p) for p in prefixes) + r")")
out = pat.sub(lambda m: mapping[m.group(1)], text)
restored = out.replace(mapping[restriction], restriction).replace(box, "")
if restored != text:
    raise SystemExit("rewrite changed more than the path prefixes")
open(dst, "w", encoding="utf-8").write(out)
PY
}

# new_box NAME: a fresh case root with stubs. Service state lives in $box/state.
new_box() {
	box="$scratch/$1"
	mkdir -p "$box/bin" "$box/state" "$box/run" "$box/usr/lib/olivares" "$box/usr/bin" \
		"$box/var/lib/olivares" "$box/etc/olivares" "$box/var/log" "$box/usr/share/olivares"
	: >"$box/calls"
	ln -s /proc "$box/proc"   # r4: /proc is rewritten; a cell may replace the link
	printf 'disabled\n' >"$box/state/enabled"
	printf 'inactive\n' >"$box/state/active"
	printf 'disabled\n' >"$box/state/path-enabled"
	printf 'inactive\n' >"$box/state/path-active"
	printf 'no\n' >"$box/state/rc-default"
	# The pair the engine's first start publishes (the systemctl stub writes it at enable --now): leaf, then its authority.
	{ printf -- '-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n' "$(printf 'leaf certificate bytes' | base64)"
	  printf -- '-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n' "$(printf 'local authority bytes' | base64)"; } >"$box/state/ca.pem"
	cat >"$box/bin/systemctl" <<'STUB'
#!/bin/sh
# Model: enabled|enabled-runtime|linked|static|indirect|disabled|masked x active|inactive|failed.
# Assumptions owed to a real systemd guest (HM-07), not measured here: "disable" turns
# enabled and linked into disabled, leaves a mask, static, indirect and enabled-runtime as
# they are, and "--now" still stops.
S="$OLIVARES_TEST_BOX/state"
printf 'systemctl %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
now=no
verb=
unit=olivares
for a in "$@"; do
  case "$a" in
    --now) now=yes ;;
    --*) ;;
    *)
      if [ -z "$verb" ]; then verb=$a
      else unit=$a; fi ;;
  esac
done
if [ "$unit" = olivares-edition-switch.path ]; then
  EF="$S/path-enabled"; AF="$S/path-active"
else
  EF="$S/enabled"; AF="$S/active"
fi
en=$(cat "$EF" 2>/dev/null || echo disabled)
ac=$(cat "$AF" 2>/dev/null || echo inactive)
case "$verb" in
  daemon-reload) exit 0 ;;
  reset-failed)
    for a in "$@"; do
      case "$a" in
        olivares-edition-switch.path) [ "$(cat "$S/path-active" 2>/dev/null || true)" = failed ] && echo inactive >"$S/path-active" ;;
        olivares) [ "$(cat "$S/active" 2>/dev/null || true)" = failed ] && echo inactive >"$S/active" ;;
      esac
    done
    exit 0 ;;
  is-enabled) echo "$en"; case "$en" in enabled|enabled-runtime|linked|static|indirect) exit 0 ;; esac; exit 1 ;;
  is-active) echo "$ac"; [ "$ac" = active ] || exit 3 ;;
  # state/system-state names what a booted host answers (running, degraded, offline...); without it the
  # stub answers nothing, as no systemd does, and a new install starts nothing.
  is-system-running) if [ -f "$S/system-state" ]; then st=$(cat "$S/system-state"); echo "$st"; [ "$st" = running ]; else [ ! -f "$S/systemd-not-running" ]; fi ;;
  disable)
    # A host where systemctl cannot stop the unit (no systemd as PID 1: a container, WSL).
    [ "$unit" != olivares ] || [ ! -f "$S/stop-fails" ] || { echo "Removed /etc/systemd/system/multi-user.target.wants/olivares.service." >&2; echo "System has not been booted with systemd as init system (PID 1). Can't operate." >&2; exit 1; }
    case "$en" in enabled|linked) echo disabled >"$EF" ;; esac; [ $now = yes ] && echo inactive >"$AF"; exit 0 ;;
  enable) [ "$en" = masked ] && { echo "Unit file is masked." >&2; exit 1; }
    [ "$unit" != olivares ] || [ ! -f "$S/enable-fails" ] || { echo "Failed to enable unit: olivares.service." >&2; exit 1; }
    echo enabled >"$EF"; [ $now = yes ] && echo active >"$AF"
    # The engine's first start writes its served pair and local authority (state/ca.pem) unless a pair is already
    # there (an operator's); a cell may model state/start-fails (the unit fails after enable --now returned) or
    # state/ca-after SECONDS (the start writes the authority that long after enable --now returned: a slow or busy host).
    if [ "$unit" = olivares ]; then
      T="$OLIVARES_TEST_BOX/var/lib/olivares/public/tls.crt"
      if [ $now = yes ] && [ -f "$S/start-fails" ]; then echo failed >"$AF"
      elif [ $now = yes ] && [ -f "$S/ca.pem" ] && [ ! -s "$T" ]; then
        if [ -f "$S/ca-after" ]; then
          ( sleep "$(cat "$S/ca-after")"; mkdir -p "${T%/*}"; cp "$S/ca.pem" "$T" ) </dev/null >/dev/null 2>&1 &
        else mkdir -p "${T%/*}"; cp "$S/ca.pem" "$T"; fi
      fi
    fi
    exit 0 ;;
  # state/start-fails: the start job fails, as systemctl reports it.
  # state/main-pid is the service's main process while it runs (a real process a cell started, so that
  # /proc/<pid>/exe is the kernel's own answer); a start or restart replaces it by state/main-pid-next,
  # the engine that start runs, or by none (MainPID 0).
  start|restart|reload-or-restart) [ "$en" = masked ] && { echo "Unit is masked." >&2; exit 1; }
    [ "$unit" != olivares ] || [ ! -f "$S/start-fails" ] || { echo failed >"$AF"; echo "Job for olivares.service failed." >&2; exit 1; }
    if [ "$unit" = olivares ]; then
      if [ -f "$S/main-pid-next" ]; then /usr/bin/mv -f "$S/main-pid-next" "$S/main-pid"; else /usr/bin/rm -f "$S/main-pid"; fi
    fi
    echo active >"$AF" ;;
  show) [ "$*" = "show -p MainPID --value olivares" ] || { echo "systemctl stub: unmodelled show $*" >&2; exit 1; }
    if [ "$ac" = active ] && [ -f "$S/main-pid" ]; then cat "$S/main-pid"; else echo 0; fi ;;
  try-restart|condrestart)
    [ "$en" = masked ] && exit 1
    [ ! -f "$S/restart-fails" ] || { echo failed >"$AF"; exit 1; }
    [ -f "$S/allow-no-snapshot" ] || [ -s "$OLIVARES_TEST_BOX/var/lib/olivares-package/upgrade-snapshot" ] || exit 1
    exit 0 ;;
  stop) echo inactive >"$AF" ;;
  mask) echo masked >"$EF"; [ $now = yes ] && echo inactive >"$AF"; exit 0 ;;
  unmask) [ "$en" = masked ] && echo disabled >"$EF"; exit 0 ;;
  *) echo "systemctl stub: unmodelled verb $verb" >&2; exit 1 ;;
esac
STUB
	# restorecon: logged; an SELinux host relabels the snapshot request with the type the engine may read.
	# selinuxenabled: an SELinux host unless the cell says state/selinux-disabled.
	cat >"$box/bin/selinuxenabled" <<'STUB'
#!/bin/sh
[ ! -f "$OLIVARES_TEST_BOX/state/selinux-disabled" ]
STUB
	cat >"$box/bin/restorecon" <<'STUB'
#!/bin/sh
printf 'restorecon %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
[ ! -f "$OLIVARES_TEST_BOX/state/restorecon-fails" ]
STUB
	# matchpathcon and chcon: the label the policy gives a path, and a label kept per inode (state/label-INODE), which a
	# rename carries along as the kernel does. A file nothing labeled has no record: the staging directory's label.
	cat >"$box/bin/matchpathcon" <<'STUB'
#!/bin/sh
printf 'matchpathcon %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
[ ! -f "$OLIVARES_TEST_BOX/state/matchpathcon-fails" ] || exit 1
[ "$1 $2 $3 $#" = "-n -m file 4" ] || { echo "matchpathcon stub: unmodelled $*" >&2; exit 1; }
case "$4" in
  "$OLIVARES_TEST_BOX"/var/lib/olivares/*) echo system_u:object_r:olivares_var_lib_t:s0 ;;
  *) echo system_u:object_r:var_lib_t:s0 ;;
esac
STUB
	cat >"$box/bin/chcon" <<'STUB'
#!/bin/sh
printf 'chcon %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
[ ! -f "$OLIVARES_TEST_BOX/state/chcon-fails" ] || exit 1
[ $# = 2 ] && [ -f "$2" ] && [ ! -L "$2" ] || { echo "chcon stub: unmodelled $*" >&2; exit 1; }
printf '%s\n' "$1" >"$OLIVARES_TEST_BOX/state/label-$(/usr/bin/stat -c %i "$2")"
STUB
	cat >"$box/bin/sync" <<'STUB'
#!/bin/sh
printf 'sync %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
for path in "$@"; do
  case "$path" in
    */upgrade-snapshot.*) failure=request-sync ;;
    "$OLIVARES_TEST_BOX/var/lib/olivares-package") failure=directory-sync ;;
    "$OLIVARES_TEST_BOX/var/lib") failure=parent-sync ;;
    *) continue ;;
  esac
  [ ! -f "$OLIVARES_TEST_BOX/state/$failure-fails" ] || exit 1
done
exec /usr/bin/sync "$@"
STUB
	# loginctl: the service account's user manager (linger) as state/linger, yes or no, and as logind's
	# own file for the account, which the scripts read.
	cat >"$box/bin/loginctl" <<'STUB'
#!/bin/sh
printf 'loginctl %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
L="$OLIVARES_TEST_BOX/var/lib/systemd/linger"
case "$1" in
  enable-linger) echo yes >"$OLIVARES_TEST_BOX/state/linger"; mkdir -p "$L" && : >"$L/$2" ;;
  disable-linger) echo no >"$OLIVARES_TEST_BOX/state/linger"; /usr/bin/rm -f "$L/$2" ;;
  *) exit 1 ;;
esac
STUB
	cat >"$box/bin/rc-service" <<'STUB'
#!/bin/sh
S="$OLIVARES_TEST_BOX/state"
printf 'rc-service %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
[ "$1" = olivares ] || exit 1
case "$2" in
  status) [ "$(cat "$S/active")" = active ] ;;
  start) echo active >"$S/active" ;;
  stop) echo inactive >"$S/active" ;;
  *) exit 1 ;;
esac
STUB
	cat >"$box/bin/rc-update" <<'STUB'
#!/bin/sh
S="$OLIVARES_TEST_BOX/state"
printf 'rc-update %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
case "$1" in
  add) echo yes >"$S/rc-default" ;;
  del) echo no >"$S/rc-default" ;;
esac
exit 0
STUB
	# The uninstall engine's service effect, per uninstall.go stopService: systemd
	# "disable --now"; OpenRC "stop" plus "rc-update del" when in the runlevel. A refused
	# record (state/record-refused) exits 2 as cmd_uninstall.go does for a Load error; a stop
	# that fails is a plain error, exit 1, as stopServiceWithOps returns it.
	cat >"$box/usr/bin/olivares" <<'STUB'
#!/bin/sh
if [ "$*" = version ]; then
  # A read: no line in calls. state/version holds the version this cell installs.
  echo "olivares $(cat "$OLIVARES_TEST_BOX/state/version" 2>/dev/null || echo 9.9.9) Olivares AI Community (commit 0, built 0, linux/amd64)"
  exit 0
fi
printf 'olivares %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
# __place-install-manifest STAGE TARGET: the model of the product's placement helper, which writes a
# temporary file inside TARGET's directory and renames it there, then prints the placed inode and
# mtime as the script records them.
if [ "$1" = __place-install-manifest ]; then
  [ ! -f "$OLIVARES_TEST_BOX/state/place-refused" ] || exit 1
  /usr/bin/cp "$2" "$3.olv-place" && /usr/bin/mv -T "$3.olv-place" "$3" || exit 1
  printf '%s %s\n' "$(/usr/bin/stat -c %i "$3")" "$(/usr/bin/stat -c %y "$3" | tr ' ' '_')"
  [ ! -f "$OLIVARES_TEST_BOX/state/place-extra-line" ] || echo 'a notice the script must not record'
  exit 0
fi
[ "$1" = uninstall ] || exit 0
if [ -f "$OLIVARES_TEST_BOX/state/record-refused" ]; then
  echo "local install manifest must be a regular file owned by root, not a link" >&2
  exit 2
fi
# Representative engine stdout is input to the real script's reporting boundary.
# The script must suppress it without losing the engine's stderr or exit status.
cat <<'REPORT'
ACTION        ROLE          PATH
keep          binary        /usr/bin/olivares
keep          config        /etc/olivares/olivares.env
keep          unit          /usr/lib/systemd/system/olivares.service
REPORT
[ ! -f "$OLIVARES_TEST_BOX/state/engine-exit" ] || exit "$(cat "$OLIVARES_TEST_BOX/state/engine-exit")"
case "$2" in
  --preserve|--purge)
    init=$(sed -n 's/.*"init": "\([a-z]*\)".*/\1/p' "$OLIVARES_TEST_BOX/var/lib/olivares/install-manifest.json")
    case "$init" in
      # releaseUserManager: the linger of an account the package created goes with the service.
      systemd) systemctl disable --now olivares || { echo "Error: stop/disable systemd service: exit status 1" >&2; exit 1; }
        ! grep -q '"user_created": true' "$OLIVARES_TEST_BOX/var/lib/olivares/install-manifest.json" || loginctl disable-linger olivares ;;
      openrc) rc-service olivares stop; [ "$(cat "$OLIVARES_TEST_BOX/state/rc-default")" = yes ] && rc-update del olivares default ;;
    esac ;;
esac
exit 0
STUB
	# dpkg-query reports the installed version this cell sets, and the control file that declares the package's trigger
	# (state/trigger-declared); dpkg only compares versions; dpkg-trigger records what was activated.
	cat >"$box/bin/dpkg-trigger" <<'STUB'
#!/bin/sh
printf 'dpkg-trigger %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
[ ! -f "$OLIVARES_TEST_BOX/state/dpkg-trigger-fails" ] || exit 2
[ "$1 $#" = "--no-await 2" ] || { echo "dpkg-trigger stub: unmodelled $*" >&2; exit 2; }
printf '%s\n' "$2" >"$OLIVARES_TEST_BOX/state/triggered"
STUB
	cat >"$box/bin/dpkg-query" <<'STUB'
#!/bin/sh
printf 'dpkg-query %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
if [ "$1" = --control-path ]; then
  [ ! -f "$OLIVARES_TEST_BOX/state/trigger-declared" ] || echo "/var/lib/dpkg/info/$2.$3"
  exit 0
fi
[ -f "$OLIVARES_TEST_BOX/state/dpkg-version" ] || exit 1
cat "$OLIVARES_TEST_BOX/state/dpkg-version"
STUB
	cat >"$box/bin/dpkg" <<'STUB'
#!/bin/sh
if [ "${1-}" = --compare-versions ]; then
  [ -x /usr/bin/dpkg ] && exec /usr/bin/dpkg "$@"
  # No dpkg on this host: the one operator the scripts use, by GNU sort -V (test-only).
  [ "${3-}" = lt ] || exit 2
  [ "$2" != "$4" ] && [ "$(printf '%s\n%s\n' "$2" "$4" | sort -V | sed -n 1p)" = "$2" ]
  exit
fi
printf 'dpkg %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
exit 1
STUB
	# The accounts exist, in the local files and through getent alike (preinstall.sh refuses an
	# account it cannot read back or that only a directory service answers for). getent answers the
	# data directory as a home in the box, where the rewritten scripts see /var/lib/olivares.
	printf 'olivares:x:990:990:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\n' >"$box/etc/passwd"
	printf 'olivares:x:990:\n' >"$box/etc/group"
	cat >"$box/bin/getent" <<'STUB'
#!/bin/sh
printf 'getent %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
case "$1" in
passwd | group)
	# Not found is exit 2, as getent says it.
	entry=$(grep "^$2:" "$OLIVARES_TEST_BOX/state/nss-$1" 2>/dev/null || grep "^$2:" "$OLIVARES_TEST_BOX/etc/$1") || exit 2
	printf '%s\n' "$entry" | sed "s#:/var/lib/olivares:#:$OLIVARES_TEST_BOX/var/lib/olivares:#" ;;
*) exit 0 ;;
esac
STUB
	/usr/bin/chmod 0755 "$box/bin/getent"
	for tool in groupadd useradd groupdel addgroup adduser systemd-sysusers update-initramfs dracut; do
		printf '#!/bin/sh\nprintf "%%s %%s\\n" %s "$*" >>"$OLIVARES_TEST_BOX/calls"\nexit 0\n' "$tool" >"$box/bin/$tool"
	done
	# usermod as shadow does it, measured on 4.13, 4.15 and 4.17: every option and lock is checked before a file is
	# written, so one call writes all its ranges or none; it creates no absent file (exit 2); a file it writes leaves a
	# backup (subuid-); --del-sub*ids takes away only the range it names, and refuses (exit 8) while a process runs as
	# the account.
	# state/account-process: the pid of such a process. state/refuse-uids, state/refuse-gids: that range is refused.
	cat >"$box/bin/usermod" <<'STUB'
#!/bin/sh
printf 'usermod %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
etc=$OLIVARES_TEST_BOX/etc state=$OLIVARES_TEST_BOX/state edits=
while [ $# -gt 1 ]; do
  case "$1" in
  --add-subuids | --add-subgids | --del-subuids | --del-subgids) ;;
  *) echo "usermod: unrecognized option '$1'" >&2; exit 2 ;;
  esac
  case "$2" in *[!0-9-]* | -* | *- | *-*-*) echo "usermod: invalid subordinate id range '$2'" >&2; exit 3 ;; *-*) ;; *) exit 3 ;; esac
  edits="$edits $1:$2"
  shift 2
done
[ "${1-}" = olivares ] && [ -n "$edits" ] || exit 2
for e in $edits; do f=${e#--???-sub}; f=/etc/sub${f%%s:*}; [ -e "$OLIVARES_TEST_BOX$f" ] || { echo "usermod: $f does not exist" >&2; exit 2; }; done
for e in $edits; do
  case "$e" in --del-*) [ ! -f "$state/account-process" ] || {
    echo "usermod: user olivares is currently used by process $(cat "$state/account-process")" >&2; exit 8; } ;; esac
done
for e in $edits; do
  kind=${e#--???-sub}; kind=${kind%%:*}
  if [ -f "$state/refuse-$kind" ]; then
    [ "$kind" = uids ] && rc=16 || rc=18
    echo "usermod: cannot lock /etc/sub${kind%s}; try again later." >&2; exit "$rc"
  fi
done
for e in $edits; do
  kind=${e#--???-sub}; kind=${kind%%:*}; file=$etc/sub${kind%s}; range=${e#*:}; first=${range%-*}; last=${range#*-}
  cat "$file" >"$file-"
  case "$e" in
  --add-*) printf 'olivares:%s:%s\n' "$first" $((last - first + 1)) >>"$file" ;;
  --del-*) awk -F: -v a="$first" -v b="$last" '!($1 == "olivares" && $2 >= a && $2 + $3 - 1 <= b)' "$file-" >"$file" ;;
  esac
done
STUB
	# userdel olivares removes the user's local entry, same-named primary group (USERGROUPS_ENAB yes) and ranges.
	cat >"$box/bin/userdel" <<'STUB'
#!/bin/sh
printf 'userdel %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
sed -i '/^olivares:/d' "$OLIVARES_TEST_BOX/etc/passwd" "$OLIVARES_TEST_BOX/etc/group"
for f in "$OLIVARES_TEST_BOX/etc/subuid" "$OLIVARES_TEST_BOX/etc/subgid"; do
  if grep -q '^olivares:' "$f" 2>/dev/null; then sed -i '/^olivares:/d' "$f"; fi
done
STUB
	/usr/bin/chmod 0755 "$box/bin/userdel"
	# The service account resolves to the unprivileged test user.
	printf '#!/bin/sh\ncase "$1" in -u) exec /usr/bin/id -u ;; -g) exec /usr/bin/id -g ;; -nG) printf "olivares docker users\\n" ;; esac\nexit 1\n' >"$box/bin/id"
	# Observing shadows (r3b): rm, mv, chown, chmod and stat log each call and then run the
	# real tool with the same arguments. They never stand in for the operation under test.
	# A cell may drop one-shot hooks in $box/hooks: window-<name> fires when root removes
	# <name> (the old create) or just before root renames onto it (the new protocol), and
	# after-<name> fires after root's rename onto <name>, or when root chowns <name> by path.
	mkdir -p "$box/hooks"
	cat >"$box/bin/olivares-test-hook" <<'STUB'
#!/bin/sh
# olivares-test-hook KIND PATH: fire $box/hooks/KIND-<basename of PATH> once.
h="$OLIVARES_TEST_BOX/hooks/$1-${2##*/}"
[ -f "$h" ] || exit 0
/usr/bin/mv "$h" "$h.fired"
printf 'hook %s %s\n' "$1" "$2" >>"$OLIVARES_TEST_BOX/calls"
/bin/sh "$h.fired" "$2"
STUB
	cat >"$box/bin/rm" <<'STUB'
#!/bin/sh
printf 'rm %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
/usr/bin/rm "$@"; rc=$?
for a in "$@"; do case "$a" in -*) ;; *) olivares-test-hook window "$a" ;; esac; done
exit $rc
STUB
	cat >"$box/bin/mv" <<'STUB'
#!/bin/sh
printf 'mv %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
dst=; t=no
for a in "$@"; do case "$a" in -T) t=yes ;; -*) ;; *) dst=$a ;; esac; done
if [ "$t" = yes ] && [ -f "$OLIVARES_TEST_BOX/state/mv-without-T" ]; then
  echo "mv: unrecognized option: T" >&2; exit 1   # a platform whose mv lacks -T
fi
olivares-test-hook window "$dst"
/usr/bin/mv "$@"; rc=$?
[ "$rc" -eq 0 ] && olivares-test-hook after "$dst"
exit $rc
STUB
	cat >"$box/bin/chown" <<'STUB'
#!/bin/sh
for a in "$@"; do case "$a" in -*) ;; */*) olivares-test-hook after "$a" ;; esac; done
printf 'chown %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
if [ -f "$OLIVARES_TEST_BOX/state/chown-fails-staged" ]; then
  case "$*" in *install-manifest.json.new) echo "chown: changing group: Operation not permitted" >&2; exit 1 ;; esac
fi
if [ -f "$OLIVARES_TEST_BOX/state/chown-fails-env" ]; then
  case "$*" in */etc/olivares/olivares.env) echo "chown: changing group: Operation not permitted" >&2; exit 1 ;; esac
fi
# The sandbox has one user: root and olivares both stand for it, as id -u does. The real
# chown still runs on the same path.
u=$(/usr/bin/id -u); g=$(/usr/bin/id -g)
for a in "$@"; do
  shift
  case "$a" in root:olivares|root:*|olivares:olivares) a="$u:$g" ;; esac
  set -- "$@" "$a"
done
exec /usr/bin/chown "$@"
STUB
	cat >"$box/bin/chmod" <<'STUB'
#!/bin/sh
printf 'chmod %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
exec /usr/bin/chmod "$@"
STUB
	cat >"$box/bin/stat" <<'STUB'
#!/bin/sh
# With state/stage-other-fs, the staging directory reports another device (a mount the
# single-UID sandbox cannot make); everything else is the real stat.
if [ -f "$OLIVARES_TEST_BOX/state/stage-other-fs" ] && [ "$1 $2" = "-c %d" ]; then
  case "$3" in */var/lib/olivares-package) echo $(( $(/usr/bin/stat -c %d "$3") + 1 )); exit 0 ;; esac
fi
exec /usr/bin/stat "$@"
STUB
	/usr/bin/chmod 0755 "$box/bin/"* "$box/usr/bin/olivares"
}

# ship FORMAT: lay down the files that package format installs.
ship() {
	cp "$root/packaging/service/migrate-agentops-dropin.sh" "$box/usr/share/olivares/migrate-agentops-dropin.sh"
	case "$1" in
	deb | rpm)
		mkdir -p "$box/usr/lib/systemd/system"
		: >"$box/usr/lib/systemd/system/olivares.service"
		printf 'systemd\n' >"$box/usr/lib/olivares/package-init"
		;;
	apk)
		mkdir -p "$box/etc/init.d"
		printf '#!/sbin/openrc-run\n' >"$box/etc/init.d/olivares"
		chmod 0755 "$box/etc/init.d/olivares"
		printf 'openrc\n' >"$box/usr/lib/olivares/package-init"
		;;
	esac
}
# unship: the package manager removed the package files (data and config stay).
unship() {
	rm -f "$box/usr/lib/systemd/system/olivares.service" "$box/usr/lib/olivares/package-init" \
		"$box/etc/init.d/olivares"
}
appliance() {
	mkdir -p "$box/usr/libexec/olivares"
	printf '#!/bin/sh\nexit 0\n' >"$box/usr/libexec/olivares/olivares-product-package-phase"
	chmod 0755 "$box/usr/libexec/olivares/olivares-product-package-phase"
}
set_state() { printf '%s\n' "$1" >"$box/state/enabled"; printf '%s\n' "$2" >"$box/state/active"; }
state() { printf '%s/%s' "$(cat "$box/state/enabled")" "$(cat "$box/state/active")"; }

# run SIDE SCRIPT ARGS...: run one maintainer script (old|new) in the case root.
# Output goes to $box/out/<k>.{stdout,stderr,rc}; the rc is also in $last_rc.
run() {
	local side=$1 name=$2 dir k
	shift 2
	case "$side" in old) dir=$old_dir ;; new) dir=$new_dir ;; esac
	mkdir -p "$box/out" "$box/sut"
	k=$(($(find "$box/out" -name '*.rc' | wc -l) + 1))
	rewrite "$dir/$name" "$box/sut/$side-$name" "$box" || could_not_look "could not stage $side $name"
	printf '== %s %s %s\n' "$side" "$name" "$*" >>"$box/calls"
	local _env=()
	[[ -z "$run_env" ]] || read -ra _env <<<"$run_env"
	set +e
	env OLIVARES_TEST_BOX="$box" PATH="$box/bin:${sys_path:-/usr/bin:/bin}" "${_env[@]}" \
		${run_timeout:+timeout "$run_timeout"} ${run_sh:-sh} "$box/sut/$side-$name" "$@" >"$box/out/$k.stdout" 2>"$box/out/$k.stderr"
	last_rc=$?
	set -e
	printf '%s\n' "$last_rc" >"$box/out/$k.rc"
	last_out="$box/out/$k"
}
# fresh FORMAT: a fresh install as the package manager runs it, to its last script: the deb's configure step and then the
# trigger it activated, the rpm's %post and then its %posttrans, the apk's post-install. $last_out holds the output of
# both, in order, and $final_out that of the last script: what the person still has on the screen.
fresh() {
	local first= k
	case "$1" in
	deb)
		: >"$box/state/trigger-declared"
		run new postinstall.sh configure ''; first=$last_out
		if [[ "$last_rc" -eq 0 && -f "$box/state/triggered" ]]; then run new postinstall.sh triggered "$(cat "$box/state/triggered")"; fi ;;
	rpm)
		run new postinstall.sh 1; first=$last_out
		if [[ "$last_rc" -eq 0 ]]; then run new rpm-posttrans.sh 1; fi ;;
	apk) run new postinstall.sh 1.0.0-r0; first=$last_out ;;
	esac
	final_out=$last_out
	[[ "$first" != "$last_out" ]] || return 0
	for k in stdout stderr; do cat "$first.$k" "$final_out.$k" >"$box/out/fresh.$k"; done
	last_out="$box/out/fresh"
}
# Every service-changing call. Read-only queries (is-enabled, is-active, status) and
# daemon-reload are not in this set.
mutations() {
	grep -E '^(systemctl (.* )?(enable|disable|start|stop|restart|try-restart|reload-or-restart|condrestart|mask|unmask)( |$)|rc-service olivares (start|stop|restart)|rc-update |olivares uninstall --(preserve|purge)|update-initramfs|dracut|dpkg )' \
		"$box/calls" || true
}
pending_field() { [[ ! -f "$box/run/olivares.pkg-pending" ]] || sed -n "s/^$1=//p" "$box/run/olivares.pkg-pending"; }

seed_install() { # FORMAT SIDE: fresh install by that side's postinstall
	ship "$1"
	case "$1" in
	deb) run "$2" postinstall.sh configure '' ;;
	rpm) run "$2" postinstall.sh 1 ;;
	apk) run "$2" postinstall.sh 1.0.0-r0 ;;
	esac
	[[ "$last_rc" -eq 0 ]] || { not_ok "$case_id: seed install by $2 postinstall rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"; return 1; }
	rm -f "$box/run/olivares.pkg-pending"
	: >"$box/calls"
}

# Native AppArmor lifecycle: real maintainer scripts, real file operations; only
# the kernel policy loader is recorded here. The VM journey proves namespaces.
apparmor_box() {
	new_box "$1"
	ship deb
	mkdir -p "$box/usr/share/olivares/apparmor" "$box/etc/apparmor.d" "$box/sys/kernel/security/apparmor"
	: >"$box/sys/kernel/security/apparmor/profiles"
	if [[ -f "$root/packaging/apparmor/olivares-engine.conf" ]]; then
		cp "$root/packaging/apparmor/olivares-engine.conf" "$box/usr/share/olivares/apparmor/usr.bin.olivares"
	fi
	printf '1\n' >"$box/state/userns-switch"
	cat >"$box/bin/apparmor_parser" <<'STUB'
#!/bin/sh
printf 'apparmor_parser %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
[ ! -f "$OLIVARES_TEST_BOX/state/parser-fails" ] || exit 1
for arg in "$@"; do case "$arg" in /*) [ -r "$arg" ] || exit 1 ;; esac; done
case "$1" in
  -r) printf 'olivares-engine (unconfined)\n' >"$OLIVARES_TEST_BOX/sys/kernel/security/apparmor/profiles" ;;
  -R) : >"$OLIVARES_TEST_BOX/sys/kernel/security/apparmor/profiles" ;;
esac
STUB
	chmod 0755 "$box/bin/apparmor_parser"
}
for args in 'configure' 'configure 1.0' 'abort-remove'; do
	apparmor_box "apparmor-${args// /-}"
	set_state enabled active
	run new postinstall.sh $args
	profile="$box/etc/apparmor.d/usr.bin.olivares"
	load=$(grep -n '^apparmor_parser -r ' "$box/calls" | cut -d: -f1 || true)
	restart=$(grep -n '^systemctl try-restart ' "$box/calls" | cut -d: -f1 || true)
	if [[ "$last_rc" -ne 0 || ! -f "$profile" || -z "$load" ]]; then
		not_ok "AppArmor $args: profile must be installed and loaded (rc=$last_rc)"
	elif [[ -n "$restart" && "$load" -ge "$restart" ]]; then
		not_ok "AppArmor $args: load must precede restart"
	elif [[ "$(stat -c %a "$profile")" != 644 || "$(cat "$box/state/userns-switch")" != 1 ]]; then
		not_ok "AppArmor $args: profile mode or global switch changed"
	else ok "AppArmor $args: profile loaded before restart, switch unchanged"; fi
done
for failure in parser-fails profile-link; do
	apparmor_box "apparmor-$failure"
	case "$failure" in
	parser-fails) : >"$box/state/parser-fails" ;;
	profile-link) printf 'victim\n' >"$box/victim"; ln -s "$box/victim" "$box/etc/apparmor.d/usr.bin.olivares" ;;
	esac
	set_state enabled active
	run new postinstall.sh configure 1.0
	if [[ "$last_rc" -eq 0 ]] || grep -q '^systemctl try-restart ' "$box/calls"; then
		not_ok "AppArmor $failure: must refuse before restart"
	elif ! grep -q 'refused: apparmor-' "$last_out.stderr"; then
		not_ok "AppArmor $failure: missing named diagnostic"
	else ok "AppArmor $failure: refused before restart"; fi
done
apparmor_box apparmor-debian
rm "$box/state/userns-switch"
run new postinstall.sh configure
if [[ "$last_rc" -ne 0 || -e "$box/etc/apparmor.d/usr.bin.olivares" ]] || grep -q '^apparmor_parser ' "$box/calls"; then
	not_ok 'AppArmor Debian: no restriction switch must leave policy unchanged'
else ok 'AppArmor Debian: policy unchanged'; fi
# A container sees the host kernel's switch but mounts no AppArmor filesystem:
# the host's policy governs it, and the package configures without loading one.
apparmor_box apparmor-container
rm -r "$box/sys/kernel/security/apparmor"
run new postinstall.sh configure
if [[ "$last_rc" -ne 0 || -e "$box/etc/apparmor.d/usr.bin.olivares" ]] || grep -q '^apparmor_parser ' "$box/calls"; then
	not_ok "AppArmor container: no AppArmor filesystem must leave policy unchanged (rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr"))"
else ok 'AppArmor container: policy unchanged'; fi
apparmor_box apparmor-remove
run new postinstall.sh configure
run new postremove.sh upgrade 1.1
if [[ "$last_rc" -ne 0 || ! -f "$box/etc/apparmor.d/usr.bin.olivares" ]]; then
	not_ok 'AppArmor upgrade postrm must keep the loaded profile'
else ok 'AppArmor upgrade postrm keeps profile'; fi
run new preremove.sh remove
unship
rm -f "$box/usr/share/olivares/apparmor/usr.bin.olivares"
# A changed kernel or an administrator clearing the switch does not leave a
# loaded profile behind after removal.
rm -f "$box/state/userns-switch"
run new postremove.sh remove
if [[ "$last_rc" -ne 0 || -e "$box/etc/apparmor.d/usr.bin.olivares" ]] || ! grep -q '^apparmor_parser -R ' "$box/calls"; then
	not_ok 'AppArmor dpkg removal must unload and remove the profile'
else ok 'AppArmor removal unloads and removes profile'; fi
run new postremove.sh purge
if [[ "$last_rc" -ne 0 ]]; then not_ok 'AppArmor repeated purge must succeed'; else ok 'AppArmor repeated purge succeeds'; fi
apparmor_box apparmor-remove-fails
run new postinstall.sh configure
: >"$box/state/parser-fails"
run new postremove.sh remove
if [[ "$last_rc" -eq 0 || ! -f "$box/etc/apparmor.d/usr.bin.olivares" ]]; then
	not_ok 'AppArmor unload failure must be visible and retain the profile for retry'
else ok 'AppArmor unload failure retains profile for retry'; fi
apparmor_box apparmor-state-fails
run new postinstall.sh configure
rm "$box/sys/kernel/security/apparmor/profiles"
mkdir "$box/sys/kernel/security/apparmor/profiles"
run new postremove.sh remove
if [[ "$last_rc" -eq 0 || ! -f "$box/etc/apparmor.d/usr.bin.olivares" ]]; then
	not_ok 'AppArmor profile-list read failure must refuse and retain the profile'
else ok 'AppArmor profile-list read failure retains profile for retry'; fi
if [[ "${1:-}" = --apparmor-only ]]; then
	printf '%s: AppArmor cells: %d checked, %d failed\n' "$me" "$n" "$failures"
	[[ "$failures" -eq 0 ]]
	exit
fi

# Synthetic package versions exercise script contracts, not retired release identities.
pre_contract_version=0.9
contract_prerelease='1.0.0~rc1'
contract_version=1.0.0
first_contract_version="$(sed -n "s/^first_contract_version='\(.*\)'$/\1/p" "$new_dir/postinstall.sh")"
[[ -n "$first_contract_version" ]] || could_not_look 'missing first contract version'
if ver_lt "$pre_contract_version" "$first_contract_version" &&
	ver_lt "$first_contract_version" "$contract_prerelease" &&
	ver_lt "$contract_prerelease" "$contract_version"; then
	ok "fixture ordering: $pre_contract_version < $first_contract_version < $contract_prerelease < $contract_version"
else
	not_ok "fixture ordering: require $pre_contract_version < $first_contract_version < $contract_prerelease < $contract_version"

fi

states=("enabled active" "enabled inactive" "disabled active" "disabled inactive" "masked active" "masked inactive")

# --- 1. DEB/RPM: upgrade arms a snapshot, restarts active units, keeps enablement
for fmt in deb rpm; do
	for s in "${states[@]}"; do
		read -r en ac <<<"$s"
		case_id="new->new $fmt $en/$ac"
		new_box "nn-$fmt-$en-$ac"
		seed_install "$fmt" new || continue
		set_state "$en" "$ac"
		# Snapshot-style versions below the first contract version: only the prerm's
		# record, bound to the version it replaces, tells this upgrade is new->new.
		printf '%s\n' "$pre_contract_version" >"$box/state/dpkg-version"
		if [[ "$fmt" == deb ]]; then
			run new preremove.sh upgrade 2.0.0; r1=$last_rc
			run new postremove.sh upgrade 2.0.0; r2=$last_rc
			run new postinstall.sh configure "$pre_contract_version"; r3=$last_rc; post_out=$last_out
		else
			run new postinstall.sh 2; r1=$last_rc; post_out=$last_out
			run new preremove.sh 1; r2=$last_rc
			run new postremove.sh 1; r3=$last_rc
		fi
		m="$(mutations)"
		want_calls=''
		[[ "$ac" == active && "$en" != masked ]] && want_calls='systemctl try-restart olivares'
		if [[ "$r1$r2$r3" != 000 ]]; then
			not_ok "$case_id: script exit codes $r1/$r2/$r3, want 0/0/0"
		elif [[ "$(state)" != "$en/$ac" ]]; then
			not_ok "$case_id: state kept across upgrade — got $(state), want $en/$ac (calls: $(tr '\n' ';' <<<"$m"))"
		elif [[ "$m" != "$want_calls" ]]; then
			not_ok "$case_id: service calls '$m', want '$want_calls'"
		elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then
			not_ok "$case_id: no durable pre-migration snapshot request"
		elif [[ -e "$box/run/olivares.pkg-pending" ]]; then
			not_ok "$case_id: a pending condition was left on an upgrade that kept the state: $(tr '\n' ' ' <"$box/run/olivares.pkg-pending")"
		elif [[ -e "$box/run/olivares.pkg-removed-init" ]]; then
			not_ok "$case_id: the upgrade left a removal record"
		elif grep -q 'predates the upgrade contract' "$post_out.stdout"; then
			not_ok "$case_id: the postinstall warned about a replaced package that honors the contract (n-1)"
		else
			ok "$case_id: snapshot requested, active unmasked service restarted, enablement kept"
		fi
	done
done

# SELinux: the request is created under the package state directory's label, so the script relabels it after the
# rename; without that the engine is denied it and its first start after the upgrade refuses.
case_id="upgrade relabels the published snapshot request"
new_box relabel-request
if seed_install deb new; then
	set_state enabled active
	run new postinstall.sh configure 1.0
	mv_line=$(grep -nE "^mv .* $box/var/lib/olivares-package/upgrade-snapshot\$" "$box/calls" | tail -1 | cut -d: -f1 || true)
	rc_line=$(grep -nE "^restorecon .*$box/var/lib/olivares-package/upgrade-snapshot\$" "$box/calls" | tail -1 | cut -d: -f1 || true)
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc $(tail -1 "$last_out.stderr" 2>/dev/null)"
	elif [[ -z "$mv_line" ]]; then not_ok "$case_id: no rename onto the request was logged"
	elif [[ -z "$rc_line" ]]; then not_ok "$case_id: the request was not relabeled"
	elif (( rc_line < mv_line )); then not_ok "$case_id: relabeled before the rename"
	else ok "$case_id: relabeled after the rename"; fi
fi
case_id="upgrade on a host with SELinux disabled does not relabel the request"
new_box relabel-disabled
if seed_install deb new; then
	set_state enabled active
	: >"$box/state/selinux-disabled"
	run new postinstall.sh configure 1.0
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc $(tail -1 "$last_out.stderr" 2>/dev/null)"
	elif grep -q '^restorecon ' "$box/calls"; then not_ok "$case_id: restorecon ran"
	elif grep -q 'could not relabel' "$last_out.stderr"; then not_ok "$case_id: warned about a relabel"
	else ok "$case_id: no relabel, no warning"; fi
fi
case_id="upgrade whose relabel fails still completes and names the relabel"
new_box relabel-fails
if seed_install deb new; then
	set_state enabled active
	: >"$box/state/restorecon-fails"
	run new postinstall.sh configure 1.0
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc, want 0 (the engine refuses its first start; the package step does not)"
	elif ! grep -q "could not relabel $box/var/lib/olivares-package/upgrade-snapshot" "$last_out.stderr"; then not_ok "$case_id: no warning naming the request"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: the request is gone"
	else ok "$case_id: rc=0, the relabel named on stderr, the request kept"; fi
fi
# The transaction owner holds the lock on the root-only snapshot directory through DNF; a request it
# left behind is not this transaction's once the lock is free (a later plain rpm or dnf upgrade). A
# lock on the world-readable package state directory, which any local user can take, is not the owner's.
for owner in held free other; do
	case_id="upgrade with the transaction lock $owner and a completed data snapshot request"
	new_box "pretransaction-request-$owner"
	seed_install rpm new || continue
	digest=0123456789abcdef0123456789abcdef
	mkdir -p "$box/var/lib/olivares-snapshots/$digest" "$box/var/lib/olivares-package"
	printf 'upgrade-snapshot.%s\n' "$digest" >"$box/var/lib/olivares-package/upgrade-snapshot"
	set_state enabled active
	case "$owner" in
	held) exec 9<"$box/var/lib/olivares-snapshots" ;;
	other) exec 9<"$box/var/lib/olivares-package" ;;
	esac
	[[ "$owner" == free ]] || flock -n 9 || could_not_look "could not hold the $owner lock"
	run new postinstall.sh 2
	[[ "$owner" == free ]] || exec 9<&-
	request=$(cat "$box/var/lib/olivares-package/upgrade-snapshot" 2>/dev/null || true)
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif [[ "$owner" == held && "$request" != "upgrade-snapshot.$digest" ]]; then
		not_ok "$case_id: the package replaced the request of the data snapshot"
	elif [[ "$owner" != held && ( "$request" == "upgrade-snapshot.$digest" || "$request" != upgrade-snapshot.* ) ]]; then
		not_ok "$case_id: the package kept a request no owner transaction holds ('$request'); its migration gets no snapshot"
	else ok "$case_id: request '$request'"; fi
done
# A failed request or restart must be visible, with no start past a failed request.
for failure in request request-sync directory-sync parent-sync restart; do
	case_id="upgrade $failure failure"
	new_box "failure-$failure"
	seed_install deb new || continue
	set_state enabled active
	if [[ "$failure" == request ]]; then
		mkdir "$box/var/lib/olivares-package/upgrade-snapshot"
	else
		: >"$box/state/$failure-fails"
	fi
	run new postinstall.sh configure 1.0
	if [[ "$last_rc" == 0 ]]; then
		not_ok "$case_id: package falsely reported success"
	elif [[ "$failure" != restart && -n "$(mutations)" ]]; then
		not_ok "$case_id: restarted without a snapshot request"
	elif ! grep -Eq 'snapshot-request-failed|restart-failed' "$last_out.stderr"; then
		not_ok "$case_id: failure not actionable"
	else
		ok "$case_id: refused with cause; no unsafe fallback"
	fi
done

# A failed replacement leaves the unit stopped: configuring again cannot recover it.
# The refusal must name a manual start that preserves the prior enablement.
for fmt in deb rpm; do
	for en in enabled disabled; do
		case_id="upgrade $fmt $en failed-start recovery"
		new_box "recovery-$fmt-$en"
		seed_install "$fmt" new || continue
		set_state "$en" active
		: >"$box/state/restart-fails"
		args=(configure 1.0)
		[[ "$fmt" != rpm ]] || args=(2)
		run new postinstall.sh "${args[@]}"
		failed_out=$last_out
		if [[ "$last_rc" == 0 || "$(state)" != "$en/failed" ]]; then
			not_ok "$case_id: failed replacement was not reported ($last_rc, $(state))"
			continue
		fi
		rm "$box/state/restart-fails"
		: >"$box/calls"
		run new postinstall.sh "${args[@]}"
		if [[ "$last_rc" != 0 || "$(state)" != "$en/failed" || -n "$(mutations)" ]]; then
			not_ok "$case_id: configuration retry changed the failed service ($last_rc, $(state))"
		elif ! grep -Fq 'systemctl start olivares' "$failed_out.stderr"; then
			not_ok "$case_id: refusal omits the manual start required after repair"
		elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then
			not_ok "$case_id: configuration retry lost the snapshot request"
		elif ! env OLIVARES_TEST_BOX="$box" "$box/bin/systemctl" start olivares; then
			not_ok "$case_id: manual start failed after repair"
		elif [[ "$(state)" != "$en/active" ]]; then
			not_ok "$case_id: manual start did not recover while preserving enablement"
		else
			ok "$case_id: explicit start recovers after configuration retry; enablement kept"
		fi
	done
done

# --- 2. old→new DEB/RPM: the ccf7ea20 prerm runs first; measured, never counted green
for fmt in deb rpm; do
	for s in "${states[@]}"; do
		read -r en ac <<<"$s"
		case_id="old->new $fmt $en/$ac"
		new_box "on-$fmt-$en-$ac"
		seed_install "$fmt" old || continue
		set_state "$en" "$ac"
		if [[ "$fmt" == deb ]]; then
			run old preremove.sh upgrade 1.0; r1=$last_rc
			run old postremove.sh upgrade 1.0; r2=$last_rc
			run new postinstall.sh configure "$pre_contract_version"; r3=$last_rc; post_out=$last_out; post_marker=3
		else
			run new postinstall.sh 2; r1=$last_rc; post_out=$last_out; post_marker=1
			run old preremove.sh 1; r2=$last_rc
			run old postremove.sh 1; r3=$last_rc
		fi
		after="$(state)"
		old_disable="$(grep -c '^systemctl disable --now olivares$' "$box/calls" || true)"
		# The new postinstall's own calls: it never changes the service here.
		new_calls="$(awk -v n="$post_marker" '/^== /{c++; next} c==n' "$box/calls" | grep -E '^(systemctl (enable|disable|start|stop|restart|try-restart|mask|unmask)|rc-)' || true)"
		cond="$(pending_field condition)"
		instr="$(pending_field instruction)"
		if [[ "$r1$r2$r3" != 000 ]]; then
			not_ok "$case_id: script exit codes $r1/$r2/$r3, want 0/0/0"
			continue
		fi
		if [[ "$old_disable" -ne 1 ]]; then
			not_ok "$case_id: the ccf7ea20 prerm did not run 'systemctl disable --now olivares' (measured $old_disable) — the old side is not what shipped"
			continue
		fi
		if [[ -n "$new_calls" ]]; then
			not_ok "$case_id: the new postinstall changed the service after an old prerm (it must never guess): $(tr '\n' ';' <<<"$new_calls")"
			continue
		fi
		# The recovery the new postinstall names, by what it could know.
		want_cond= want_instr=
		if [[ "$fmt" == deb ]]; then
			# No witness of the prior state survives the old postrm: the instruction is
			# conditional and names both cases; nothing is restored.
			if [[ "$after" == disabled/* ]]; then
				want_cond=legacy-prerm-upgrade
				want_instr='if olivares was enabled before this upgrade: systemctl enable --now olivares; if it was running but not enabled: systemctl start olivares'
			fi
		else
			# The new %post ran before the old %preun and recorded the prior state.
			case "$en/$ac" in
			enabled/active) want_cond=replaced-package-may-disable want_instr='systemctl enable --now olivares' ;;
			enabled/inactive) want_cond=replaced-package-may-disable want_instr='systemctl enable olivares' ;;
			disabled/active) want_cond=replaced-package-may-disable want_instr='systemctl start olivares' ;;
			esac
		fi
		if [[ "$cond" != "$want_cond" || "$instr" != "$want_instr" ]]; then
			not_ok "$case_id: pending condition '$cond' / instruction '$instr', want '$want_cond' / '$want_instr'"
			continue
		fi
		if [[ -n "$want_instr" ]] && ! grep -Fq "$want_instr" "$post_out.stdout"; then
			not_ok "$case_id: the new postinstall did not print the instruction '$want_instr'"
			continue
		fi
		# Every old->new row is the old prerm's defect, measured: never a pass.
		defect "$case_id: old prerm 'disable --now' measured ($en/$ac -> $after); recovery: pending ${want_cond:-none} — ${want_instr:-no instruction (nothing to restore, or masked, which is never unmasked)}"
	done
done

# --- 3. APK upgrades: the authorized pre-upgrade stop and the post-upgrade start --------
for side in new old; do
	for ac in active inactive; do
		case_id="$side->new apk $ac"
		new_box "apk-$side-$ac"
		seed_install apk "$side" || continue
		set_state disabled "$ac"
		printf 'yes\n' >"$box/state/rc-default"
		# apk-tools runs .pre-upgrade and .post-upgrade from the NEW package; only the
		# installed state comes from the old side.
		run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0; r1=$last_rc
		run new postinstall.sh 2.0.0-r0 1.0.0-r0; r2=$last_rc
		want_calls=''
		[[ "$ac" == active ]] && want_calls=$'rc-service olivares stop\nrc-service olivares start'
		got_calls="$(mutations)"
		if [[ "$r1$r2" != 00 ]]; then
			not_ok "$case_id: exit codes $r1/$r2"
		elif [[ "$got_calls" != "$want_calls" ]]; then
			not_ok "$case_id: service calls '$(tr '\n' ';' <<<"$got_calls")', want '$(tr '\n' ';' <<<"$want_calls")'"
		elif [[ "$(cat "$box/state/active")" != "$ac" || "$(cat "$box/state/rc-default")" != yes ]]; then
			not_ok "$case_id: state after upgrade $(cat "$box/state/active")/rc-default=$(cat "$box/state/rc-default")"
		elif grep -q '^systemctl' "$box/calls"; then
			not_ok "$case_id: an APK script called systemctl"
		else
			ok "$case_id: pre-upgrade stop and post-upgrade start from the stamp only when active; runlevel kept"
		fi
	done
done

# --- 3b. the closing notice follows the action: an upgrade is not a fresh install --------
# A configured installation keeps its enablement and a running unit is restarted by the
# package, so the install steps (enable --now, token) must not print, and the notice only
# says what was measured: restarted, stays stopped, masked, or what a recovery notice owns.
install_notice='Olivares AI installed|Start it|FIRST-BOOT SETUP|rc-update add'
for fmt in deb rpm; do
	for s in "${states[@]}"; do
		read -r en ac <<<"$s"
		case_id="upgrade notice $fmt $en/$ac"
		new_box "notice-$fmt-$en-$ac"
		seed_install "$fmt" new || continue
		set_state "$en" "$ac"
		case "$fmt" in deb) run new postinstall.sh configure "$contract_version"; from="upgraded from $contract_version." ;; rpm) run new postinstall.sh 2; from='upgraded.' ;; esac
		out="$last_out.stdout"
		case "$en/$ac" in
		masked*/*) want='unmask olivares' deny='restart requested|stays stopped' ;;
		*/active) want='restart requested' deny='stays stopped|previous version|unmask' ;;
		*) want='stays stopped' deny='restart requested|unmask' ;;
		esac
		if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
		elif grep -Eq "$install_notice|enable --now" "$out"; then
			not_ok "$case_id: printed the fresh-install notice '$(grep -E "$install_notice|enable --now" "$out" | head -1)'"
		elif ! grep -Fq "Olivares AI $from" "$out"; then not_ok "$case_id: want 'Olivares AI $from', got '$(head -1 "$out")'"
		elif ! grep -Fq "$want" "$out"; then not_ok "$case_id: the notice lacks '$want'"
		elif grep -Eq "$deny" "$out"; then not_ok "$case_id: the notice claims '$(grep -E "$deny" "$out" | head -1)'"
		elif [[ "$(state)" != "$en/$ac" ]]; then not_ok "$case_id: state $(state), want $en/$ac"
		else ok "$case_id: upgrade notice; no install steps or token; says only what happened"; fi
	done
done
# apk: the service is started again only when it ran before; the notice says which.
for ac in active inactive; do
	case_id="upgrade notice apk $ac"
	new_box "notice-apk-$ac"
	seed_install apk new || continue
	set_state enabled "$ac"
	run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0; r1=$last_rc
	run new postinstall.sh 2.0.0-r0 1.0.0-r0; r2=$last_rc
	out="$last_out.stdout"
	started="$(grep -c '^rc-service olivares start' "$box/calls" || true)"
	if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: exit codes $r1/$r2"
	elif grep -Eq "$install_notice" "$out"; then not_ok "$case_id: printed the fresh-install notice '$(grep -E "$install_notice" "$out" | head -1)'"
	elif ! grep -Fq 'Olivares AI upgraded from 1.0.0-r0.' "$out"; then not_ok "$case_id: no 'upgraded from 1.0.0-r0' notice"
	elif [[ "$ac" == active ]] && { [[ "$started" != 1 ]] || grep -Fq 'not started' "$out"; }; then
		not_ok "$case_id: started $started times, or the notice says it was not started"
	elif [[ "$ac" == inactive ]] && { [[ "$started" != 0 ]] || ! grep -Fq 'was not started by this upgrade; start it with: sudo rc-service olivares start' "$out"; }; then
		not_ok "$case_id: started $started times, or the notice does not say how to start it"
	else ok "$case_id: upgrade notice; rc-service start calls $started"; fi
done
# An aborted transaction unwinds an earlier one: no install steps, no upgrade claim.
for abort in "abort-upgrade 2.0.0" "abort-remove in-favour other 1.0" "abort-deconfigure in-favour other 1.0"; do
	case_id="${abort%% *} prints no install notice"
	new_box "notice-${abort%% *}"
	seed_install deb new || continue
	set_state enabled active
	# shellcheck disable=SC2086
	run new postinstall.sh $abort
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -Eq "$install_notice|enable --now|Olivares AI upgraded" "$last_out.stdout"; then
		not_ok "$case_id: printed '$(grep -E "$install_notice|enable --now|Olivares AI upgraded" "$last_out.stdout" | head -1)'"
	else ok "$case_id: no closing install or upgrade notice"; fi
done
# The replaced prerm stopped and disabled the unit: the recovery notice owns the one
# instruction ("enable --now" restores the enablement); the closing line must not add a
# bare "start".
case_id="upgrade notice old->new deb legacy prerm"
new_box notice-legacy
if seed_install deb old; then
	set_state enabled active
	run old preremove.sh upgrade 1.0; run old postremove.sh upgrade 1.0
	run new postinstall.sh configure "$pre_contract_version"
	out="$last_out.stdout"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(pending_field condition)" != legacy-prerm-upgrade ]] || ! grep -Fq 'systemctl enable --now olivares' "$out"; then
		not_ok "$case_id: the recovery notice is missing (pending '$(pending_field condition)')"
	elif grep -Eq "$install_notice|stays stopped|previous version" "$out"; then
		not_ok "$case_id: the closing notice adds '$(grep -E "$install_notice|stays stopped|previous version" "$out" | head -1)'"
	elif ! tail -n 1 "$out" | grep -Fq 'not started again by this upgrade: if olivares was enabled before this upgrade: systemctl enable --now olivares'; then
		not_ok "$case_id: the last line does not say what the package could not do and the command: $(tail -n 1 "$out")"
	else ok "$case_id: the recovery notice's instruction, and the last line names it"; fi
fi
# The install message points where a package user can follow it: the published docs, the «Verify a release»
# page, and the check of the installed files the package manager itself has. Never a source-tree path
# (scripts/verify-release.sh is not in the package) nor the source repository as the docs.
docs_line_problem() { # FORMAT OUTFILE [DEB-PACKAGE]: prints what is wrong with the Docs line, nothing when it holds
	local fmt=$1 out=$2 check=
	# The box rewrites the package's paths under its own root: the rpm check matches the path's end.
	case "$fmt" in deb) check="sudo dpkg --verify ${3:-olivares}\$" ;; rpm) check='sudo rpm -Vf [^ ]*/usr/bin/olivares$' ;; esac
	if grep -Fq 'scripts/verify-release' "$out"; then echo "names scripts/verify-release, which the package does not ship"
	elif grep -Fq 'github.com/olivaresai/olivares' "$out"; then echo "points the docs at the source repository"
	elif ! grep -Fq 'Docs: https://docs.olivares.ai' "$out"; then echo "no Docs line naming https://docs.olivares.ai"
	elif ! grep -Fq 'https://docs.olivares.ai/how-to/verify-a-release/' "$out"; then echo "no «Verify a release» page"
	elif [[ -n "$check" ]] && ! grep -Eq "$check" "$out"; then echo "no installed-files check ($check)"
	fi
}
# A fresh install still prints the steps, and the setup token is only promised there.
for fmt in deb rpm apk; do
	case_id="install notice $fmt"
	new_box "notice-install-$fmt"
	ship "$fmt"
	fresh "$fmt"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	# deb and rpm send the person to the command that mints the token (the journal never shows it); apk to its log.
	elif ! grep -Fq 'Olivares AI installed' "$last_out.stdout" ||
		{ [[ "$fmt" == apk ]] && ! grep -Fq 'FIRST-BOOT SETUP' "$last_out.stdout"; } ||
		{ [[ "$fmt" != apk ]] && ! grep -Eq 'sudo olivares first-boot --data-dir=[^ ]*/var/lib/olivares --new-token' "$last_out.stdout"; }; then
		not_ok "$case_id: the install steps and setup token are missing"
	elif grep -Fq 'Olivares AI upgraded' "$last_out.stdout"; then not_ok "$case_id: an install printed the upgrade notice"
	elif problem=$(docs_line_problem "$fmt" "$last_out.stdout") && [[ -n "$problem" ]]; then not_ok "$case_id: the Docs line $problem"
	else ok "$case_id: install steps, setup token and the published docs printed"; fi
done
# The check names the package that is installed. Another edition's package replaces olivares and runs this
# script: dpkg names it to the script, and the rpm check finds it by the binary it owns (checked above). A name
# dpkg would never give falls back to olivares.
for name in olivares-business 'olivares;id' ''; do
	want=${name:-olivares}; [[ "$name" != *';'* ]] || want=olivares
	case_id="install notice deb checks the installed package (DPKG_MAINTSCRIPT_PACKAGE='$name')"
	new_box "notice-install-deb-package-${#name}"
	ship deb
	run_env="DPKG_MAINTSCRIPT_PACKAGE=$name"; run new postinstall.sh configure ''; run_env=
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif problem=$(docs_line_problem deb "$last_out.stdout" "$want") && [[ -n "$problem" ]]; then not_ok "$case_id: the Docs line $problem"
	elif [[ "$(grep -c 'Check the installed files' "$last_out.stdout")" != 1 ]] || grep -Fq 'olivares;id' "$last_out.stdout"; then
		not_ok "$case_id: $(grep 'Check the installed files' "$last_out.stdout" | tr '\n' ' ')"
	else ok "$case_id: sudo dpkg --verify $want"; fi
done
# OpenRC writes the engine's output to /var/log/olivares.log alone (0640 olivares:olivares; no
# syslog): the note sends the person there, or to the command that mints a new token.
case_id="install notice apk names the log file and the mint command"
new_box "notice-install-apk-token"
ship apk
run new postinstall.sh 1.0.0-r0
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
# The box rewrites the package's paths under its own root: match the path's end.
elif ! grep -Eq '/var/log/olivares\.log' "$last_out.stdout" || ! grep -Eq 'sudo olivares first-boot --data-dir=[^ ]*/var/lib/olivares --new-token' "$last_out.stdout"; then
	not_ok "$case_id: the note does not name the log file and the mint command"
elif grep -Eq 'logread|syslog|system log' "$last_out.stdout"; then
	not_ok "$case_id: the note sends the person to a system log: $(grep -E 'logread|syslog|system log' "$last_out.stdout" | head -1)"
else ok "$case_id"; fi

# --- 3c. step 6: a new deb/rpm install on a running systemd host starts the service ----
# The start path: enable --now behind is-system-running; never in a container build (offline), never a
# masked unit; the message names the setup address and never prints a token.
step6_install() { # FORMAT SYSTEM-STATE ENABLED → runs the new install in a fresh box
	new_box "step6-$1-$2-$3"
	ship "$1"
	printf '%s\n' "$2" >"$box/state/system-state"
	printf '%s\n' "$3" >"$box/state/enabled"
	fresh "$1"
}
for fmt in deb rpm; do
	case_id="step6 $fmt new install on a running systemd host starts the service"
	step6_install "$fmt" running disabled
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif ! grep -q '^systemctl enable --now olivares' "$box/calls"; then not_ok "$case_id: no enable --now call"
	elif ! grep -Fq 'Olivares AI installed and started' "$last_out.stdout" || ! grep -Fq ':8443/setup' "$last_out.stdout"; then
		not_ok "$case_id: the started message or the setup address is missing"
	elif grep -Eq 'token=|#token' "$last_out.stdout"; then not_ok "$case_id: the output carries a token"
	elif problem=$(docs_line_problem "$fmt" "$last_out.stdout") && [[ -n "$problem" ]]; then not_ok "$case_id: the Docs line $problem"
	else ok "$case_id: enabled/active, address and the published docs printed, no token"; fi
done
# The install message prints the SHA-256 of the server's local authority, which the engine writes at its first start.
# On a slow or busy host (2 vCPUs: measured 27 s after the unit became active) that is well after enable --now returns,
# so the message waits for it while the service runs, bounded and said, instead of a fixed 10 s that drops the line.
ca_pem() { # [leaf-only]: a served pair as the engine publishes it, leaf then its authority (an operator pair has no authority)
	printf -- '-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n' "$(printf 'leaf certificate bytes' | base64)"
	[[ "${1-}" == leaf-only ]] || printf -- '-----BEGIN CERTIFICATE-----\n%s\n-----END CERTIFICATE-----\n' "$(printf 'local authority bytes' | base64)"
}
want_ca_fp=$(printf 'local authority bytes' | sha256sum | cut -d' ' -f1)
for fmt in deb rpm; do
	case_id="step6 $fmt slow first start: the CA written 12 s after enable --now is still printed"
	new_box "step6-ca-slow-$fmt"
	ship "$fmt"
	printf 'running\n' >"$box/state/system-state"
	ca_pem >"$box/state/ca.pem"
	printf '12\n' >"$box/state/ca-after"
	fresh "$fmt"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif ! grep -Fq "Certificate authority SHA-256:  $want_ca_fp" "$last_out.stdout"; then
		not_ok "$case_id: no CA fingerprint line: $(tr '\n' '|' <"$last_out.stdout")"
	elif ! grep -Fq "waiting for the server's certificate authority" "$last_out.stdout"; then not_ok "$case_id: the wait is not said"
	else ok "$case_id"; fi
done
for fmt in deb rpm; do
	case_id="step6 $fmt first start that fails: no wait, the message says where to read the CA"
	new_box "step6-ca-failed-$fmt"
	ship "$fmt"
	printf 'running\n' >"$box/state/system-state"
	: >"$box/state/start-fails"
	started=$SECONDS
	fresh "$fmt"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif (( SECONDS - started > 5 )); then not_ok "$case_id: waited $((SECONDS - started)) s for a service that is not running"
	elif grep -Fq 'Certificate authority SHA-256:  ' "$last_out.stdout"; then not_ok "$case_id: printed a fingerprint it never read"
	elif ! grep -Fq ':8443/trust' "$last_out.stdout" || ! grep -Fq 'journalctl -u olivares' "$last_out.stdout"; then
		not_ok "$case_id: the message does not say where to read the CA: $(tr '\n' '|' <"$last_out.stdout")"
	else ok "$case_id"; fi
done
case_id="step6 rpm operator pair (no local authority): no CA line, no wait, no pointer"
new_box "step6-ca-operator-rpm"
ship rpm
printf 'running\n' >"$box/state/system-state"
mkdir -p "$box/var/lib/olivares/public"
ca_pem leaf-only >"$box/var/lib/olivares/public/tls.crt"
fresh rpm
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif grep -Eq 'Certificate authority SHA-256|waiting for the server|/trust' "$last_out.stdout"; then
	not_ok "$case_id: $(grep -E 'Certificate authority SHA-256|waiting for the server|/trust' "$last_out.stdout" | head -1)"
else ok "$case_id"; fi
case_id="step6 deb new install in a container build (is-system-running offline) starts nothing"
step6_install deb offline disabled
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif [[ "$(state)" != disabled/inactive ]]; then not_ok "$case_id: state $(state), want disabled/inactive"
elif grep -Eq '^systemctl (enable|start)' "$box/calls"; then not_ok "$case_id: $(grep -E '^systemctl (enable|start)' "$box/calls" | head -1)"
else ok "$case_id: nothing started"; fi
case_id="step6 deb new install of a masked unit on a running host starts nothing and does not fail"
step6_install deb running masked
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif [[ "$(state)" != masked/inactive ]]; then not_ok "$case_id: state $(state), want masked/inactive"
elif grep -Eq '^systemctl (enable|start)' "$box/calls"; then not_ok "$case_id: $(grep -E '^systemctl (enable|start)' "$box/calls" | head -1)"
else ok "$case_id: the mask is kept, rc 0"; fi

# --- 3d. the host firewall: a new install says the one command that opens the console's ports, and never opens them --
# firewalld (RHEL, AlmaLinux, Fedora) knows the olivares service the package ships; ufw (Debian, Ubuntu) its «Olivares AI»
# application profile. The package changes no firewall rule: IT decides.
# The firewall-cmd stub behaves as the measured firewalld of AlmaLinux 10: a service file dropped into its directory is unknown to
# the running daemon (INVALID_SERVICE) until a reload loads it.
firewall_stubs() { # FIREWALLD(running|stopped|absent) SERVICE-IN-ZONE(yes|no) UFW(active|inactive|absent) UFW-RULE(yes|no) [LOADED(yes|no)]
	if [[ "$1" != absent ]]; then
		printf '%s\n%s\n%s\n' "$1" "$2" "${5:-$2}" >"$box/state/firewalld"
		cat >"$box/bin/firewall-cmd" <<'STUB'
#!/bin/sh
printf 'firewall-cmd %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
f="$OLIVARES_TEST_BOX/state/firewalld"
state=$(sed -n 1p "$f"); svc=$(sed -n 2p "$f"); loaded=$(sed -n 3p "$f")
[ "$state" = running ] || { [ "$*" = --state ] || echo "FirewallD is not running" >&2; exit 252; }
unknown() { echo "Error: INVALID_SERVICE: Zone 'public': 'olivares' not among existing services" >&2; exit 101; }
case "$*" in
  --state) echo running; exit 0 ;;
  --reload) printf '%s\n%s\nyes\n' "$state" "$svc" >"$f"; echo success ;;
  --info-service=olivares) [ "$loaded" = yes ] || unknown; printf 'olivares\n  ports: 8443/tcp 8444/tcp\n' ;;
  --get-active-zones) printf 'public\n  interfaces: eth0\n' ;;
  --get-default-zone) echo public ;;
  *--query-service=olivares*) [ "$loaded" = yes ] || unknown; [ "$svc" = yes ] && { echo yes; exit 0; }; echo no; exit 1 ;;
  *--query-port=*) echo no; exit 1 ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
STUB
		chmod +x "$box/bin/firewall-cmd"
	fi
	if [[ "$3" != absent ]]; then
		printf '%s\n%s\n' "$3" "$4" >"$box/state/ufw"
		cat >"$box/bin/ufw" <<'STUB'
#!/bin/sh
printf 'ufw %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
state=$(sed -n 1p "$OLIVARES_TEST_BOX/state/ufw"); rule=$(sed -n 2p "$OLIVARES_TEST_BOX/state/ufw")
case "$*" in
  status) echo "Status: $state"; [ "$state" = active ] && [ "$rule" = yes ] && printf '\nTo  Action  From\n--  ------  ----\nOlivares AI  ALLOW  Anywhere\n'; exit 0 ;;
  *) echo "unexpected: $*" >&2; exit 2 ;;
esac
STUB
		chmod +x "$box/bin/ufw"
	fi
}
fw_install() { # FORMAT FIREWALLD SERVICE UFW RULE [LOADED] → a new install on a running systemd host with that firewall
	new_box "fw-$1-$2-$3-$4-$5-${6:-}"
	ship "$1"
	printf 'running\n' >"$box/state/system-state"
	firewall_stubs "$2" "$3" "$4" "$5" "${6:-}"
	fresh "$1"
}
fw_upgrade() { # FORMAT LOADED → an upgrade (from a version that shipped no firewalld service) under a running firewalld
	new_box "fw-up-$1-$2"
	seed_install "$1" old || return 1
	set_state enabled active
	firewall_stubs running no absent no "$2"
	case "$1" in deb) run new postinstall.sh configure 1.0 ;; rpm) run new postinstall.sh 2 ;; esac
}
fw_reloads() { grep -c '^firewall-cmd --reload$' "$box/calls" || true; }
fw_loaded() { [[ "$(sed -n 3p "$box/state/firewalld")" == yes ]]; }
fw_open_cmd='sudo firewall-cmd --permanent --add-service=olivares && sudo firewall-cmd --reload'
ufw_open_cmd="sudo ufw allow 'Olivares AI'"
# A reload loads the service file and adds no rule; nothing that adds, removes or changes a rule is ever called.
fw_never_opens() { ! grep -Eq '^(firewall-cmd .*(--add-|--remove-|--set-|--change-|--runtime-to-permanent)|ufw (allow|enable|reload|delete|insert))' "$box/calls"; }
for fmt in rpm deb; do
	case_id="firewall $fmt: firewalld running, the zone admits neither the service nor the ports: the notice names the one command"
	fw_install "$fmt" running no absent no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif ! grep -Fq "$fw_open_cmd" "$last_out.stdout"; then not_ok "$case_id: no «$fw_open_cmd» in: $(tr '\n' ' ' <"$last_out.stdout")"
	elif ! grep -Fq 'zone public' "$last_out.stdout"; then not_ok "$case_id: the notice does not name the zone"
	elif ! fw_never_opens; then not_ok "$case_id: the package changed the firewall: $(grep -E '^(firewall-cmd|ufw) ' "$box/calls" | tr '\n' ' ')"
	else ok "$case_id"; fi
	case_id="firewall $fmt: firewalld running and the service file just dropped: one reload loads it, so the notice's command works"
	fw_install "$fmt" running no absent no no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif [[ "$(fw_reloads)" != 1 ]]; then not_ok "$case_id: $(fw_reloads) reloads; firewalld still answers INVALID_SERVICE to «$fw_open_cmd»"
	elif ! fw_loaded; then not_ok "$case_id: firewalld does not know the olivares service"
	elif ! grep -Fq "$fw_open_cmd" "$last_out.stdout"; then not_ok "$case_id: no «$fw_open_cmd» in: $(tr '\n' ' ' <"$last_out.stdout")"
	elif ! fw_never_opens; then not_ok "$case_id: the package changed the firewall: $(grep -E '^(firewall-cmd|ufw) ' "$box/calls" | tr '\n' ' ')"
	else ok "$case_id"; fi
	case_id="firewall $fmt: firewalld running and already knowing the olivares service: no reload"
	fw_install "$fmt" running no absent no yes
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif [[ "$(fw_reloads)" != 0 ]]; then not_ok "$case_id: $(fw_reloads) reloads of a firewalld that knew the service"
	else ok "$case_id"; fi
	case_id="firewall $fmt: firewalld stopped: no reload (it loads the file when it starts)"
	fw_install "$fmt" stopped no absent no no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif [[ "$(fw_reloads)" != 0 ]]; then not_ok "$case_id: $(fw_reloads) reloads of a stopped firewalld"
	else ok "$case_id"; fi
	case_id="firewall $fmt: an upgrade that brings the service file under a running firewalld loads it with one reload"
	if fw_upgrade "$fmt" no; then
		if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
		elif [[ "$(fw_reloads)" != 1 ]] || ! fw_loaded; then not_ok "$case_id: $(fw_reloads) reloads; firewalld does not know the olivares service"
		elif ! fw_never_opens; then not_ok "$case_id: the package changed the firewall"
		else ok "$case_id"; fi
	fi
	case_id="firewall $fmt: firewalld already admits the olivares service: no notice"
	fw_install "$fmt" running yes absent no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -Fq 'firewall-cmd' "$last_out.stdout"; then not_ok "$case_id: a notice for an open firewall"
	else ok "$case_id"; fi
	case_id="firewall $fmt: firewalld installed and not running: no notice"
	fw_install "$fmt" stopped no absent no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -Fq 'firewall-cmd' "$last_out.stdout"; then not_ok "$case_id: a notice for a stopped firewalld"
	else ok "$case_id"; fi
	case_id="firewall $fmt: ufw active without the profile's rule: the notice names the one command"
	fw_install "$fmt" absent no active no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif ! grep -Fq "$ufw_open_cmd" "$last_out.stdout"; then not_ok "$case_id: no «$ufw_open_cmd» in: $(tr '\n' ' ' <"$last_out.stdout")"
	elif ! fw_never_opens; then not_ok "$case_id: the package changed the firewall"
	else ok "$case_id"; fi
	case_id="firewall $fmt: ufw active and allowing «Olivares AI», or inactive: no notice"
	fw_install "$fmt" absent no active yes
	a=$(grep -c 'ufw allow' "$last_out.stdout" || true)
	fw_install "$fmt" absent no inactive no
	b=$(grep -c 'ufw allow' "$last_out.stdout" || true)
	if [[ "$a$b" != 00 ]]; then not_ok "$case_id: notices allowing=$a inactive=$b"; else ok "$case_id"; fi
	case_id="firewall $fmt: no firewall manager: no notice"
	fw_install "$fmt" absent no absent no
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -Eq 'firewall-cmd|ufw allow' "$last_out.stdout"; then not_ok "$case_id: a notice with no firewall"
	else ok "$case_id"; fi
done

# --- 3e. what a person needs next is the last thing the package prints, in its last script: the output of other
# packages' triggers and scripts comes before it.
token_line='One-time setup token \(the journal never shows it\):  sudo olivares first-boot --data-dir=[^ ]*/var/lib/olivares --new-token$'
address_line='Open from another machine:  https://[^ /]+:8443/setup$'
last_two_problem() { # OUTFILE: what is wrong with its last two lines, nothing when they are the address and the command
	if ! tail -n 2 "$1" | head -n 1 | grep -Eq "$address_line"; then echo "the line before the last is not the address: $(tail -n 2 "$1" | head -n 1)"
	elif ! tail -n 1 "$1" | grep -Eq "$token_line"; then echo "the last line is not the token command: $(tail -n 1 "$1")"
	fi
}
for fmt in deb rpm; do
	for host in running offline; do
		case_id="next steps $fmt ($host): the address and the token command are the last lines of the last script"
		new_box "next-$fmt-$host"
		ship "$fmt"
		printf '%s\n' "$host" >"$box/state/system-state"
		firewall_stubs running no absent no
		ca_pem >"$box/state/ca.pem"
		fresh "$fmt"
		if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
		elif [[ "$final_out" == "$last_out" ]]; then not_ok "$case_id: the package has no last script that prints them"
		elif problem=$(last_two_problem "$final_out.stdout") && [[ -n "$problem" ]]; then not_ok "$case_id: $problem"
		elif [[ "$(grep -Ec "$token_line" "$last_out.stdout")" != 1 ]]; then not_ok "$case_id: the command is printed twice"
		elif [[ -e "$box/run/olivares.pkg-next-steps" ]]; then not_ok "$case_id: the kept message was left in /run"
		else ok "$case_id"; fi
	done
done
# The printed address is one that another machine can open. The bare host name is not: no other machine knows it.
ip_stub() { # V4 V6: `ip route get` answers with these source addresses; empty for no route
	cat >"$box/bin/ip" <<STUB
#!/bin/sh
case "\$*" in
  '-4 route get 192.0.2.1') [ -n '$1' ] || { echo 'RTNETLINK answers: Network is unreachable' >&2; exit 2; }
    printf '192.0.2.1 via 198.51.100.1 dev eth0 src %s uid 0 \n    cache \n' '$1' ;;
  '-6 route get 2001:db8::1') [ -n '$2' ] || { echo 'RTNETLINK answers: Network is unreachable' >&2; exit 2; }
    printf '2001:db8::1 from :: via fe80::1 dev eth0 proto ra src %s metric 100 pref medium\n' '$2' ;;
  *) echo "ip stub: unmodelled $*" >&2; exit 1 ;;
esac
STUB
	chmod 0755 "$box/bin/ip"
}
for fmt in deb rpm; do
	case_id="next steps $fmt: the address is the machine's own on its network, not its bare name"
	new_box "next-address-$fmt"
	ship "$fmt"
	printf 'running\n' >"$box/state/system-state"
	ip_stub 198.51.100.7 2001:db8:5::7
	fresh "$fmt"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif ! grep -Fxq '  Open from another machine:  https://198.51.100.7:8443/setup' "$last_out.stdout"; then
		not_ok "$case_id: $(grep -F 'Open from another machine' "$last_out.stdout")"
	else ok "$case_id"; fi
done
console_host_of() { sed -n '/^console_host() {$/,/^}$/p' "$root/$1"; }
case_id="next steps: every script that prints an address has the same console_host, and prints no other name"
address_scripts="packaging/nfpm/postinstall.sh packaging/nfpm/archlinux-postinstall.sh scripts/install.sh scripts/install-service.sh"
problem=
[[ -n "$(console_host_of packaging/nfpm/postinstall.sh)" ]] || problem="postinstall.sh has none"
for script in $address_scripts; do
	[[ "$(console_host_of "$script")" == "$(console_host_of packaging/nfpm/postinstall.sh)" ]] || problem+=" $script differs;"
	! sed '/^console_host() {$/,/^}$/d' "$root/$script" | grep -Eq '^[^#]*(hostname -f|uname -n)' || problem+=" $script prints a host name itself;"
done
if [[ -n "$problem" ]]; then not_ok "$case_id: $problem"; else ok "$case_id"; fi
while IFS='|' read -r says v4 v6 want; do
	case_id="next steps: console_host with $says"
	new_box "address-${says// /-}"
	ip_stub "$v4" "$v6"
	printf '#!/bin/sh\necho server7\n' >"$box/bin/hostname"; chmod 0755 "$box/bin/hostname"
	got=$(PATH="$box/bin:/usr/bin:/bin" sh -eu -c "$(console_host_of packaging/nfpm/postinstall.sh)
console_host") || got="rc $?"
	if [[ "$got" == "$want" ]]; then ok "$case_id: $want"; else not_ok "$case_id: '$got', want '$want'"; fi
done <<'ADDRESSES'
IPv4 and IPv6|198.51.100.7|2001:db8:5::7|198.51.100.7
IPv6 alone||2001:db8:5::7|[2001:db8:5::7]
no route|||server7
only link-local IPv6||fe80::7|server7
only loopback|127.0.0.1|::1|server7
only link-local IPv4|169.254.3.7||server7
link-local IPv4 and IPv6|169.254.3.7|2001:db8:5::7|[2001:db8:5::7]
ADDRESSES
# Without the trigger (a deb built without it, or dpkg-trigger failing) the configure step prints the message itself.
for how in undeclared failing; do
	case_id="next steps deb, trigger $how: the configure step prints them"
	new_box "next-deb-$how"
	ship deb
	printf 'running\n' >"$box/state/system-state"
	[[ "$how" == undeclared ]] || : >"$box/state/trigger-declared"
	[[ "$how" == undeclared ]] || : >"$box/state/dpkg-trigger-fails"
	run new postinstall.sh configure ''
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif problem=$(last_two_problem "$last_out.stdout") && [[ -n "$problem" ]]; then not_ok "$case_id: $problem"
	elif [[ -e "$box/run/olivares.pkg-next-steps" ]]; then not_ok "$case_id: the kept message was left in /run"
	else ok "$case_id"; fi
done
case_id="next steps: a link at the kept message is not followed, and an upgrade drops a message left behind"
new_box next-link
ship deb
printf 'private\n' >"$box/victim"
ln -s "$box/victim" "$box/run/olivares.pkg-next-steps"
run new postinstall.sh triggered olivares-next-steps; r1=$last_rc
a=$(cat "$last_out.stdout")
rm -f "$box/run/olivares.pkg-next-steps"
if seed_install rpm new; then
	printf 'stale\n' >"$box/run/olivares.pkg-next-steps"
	run new postinstall.sh 2; r2=$last_rc
	if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc=$r1/$r2"
	elif [[ -n "$a" ]]; then not_ok "$case_id: it printed the link's target"
	elif [[ -e "$box/run/olivares.pkg-next-steps" ]]; then not_ok "$case_id: an upgrade kept the message of an earlier install"
	else ok "$case_id"; fi
fi
# Over the data of a server whose setup is done (Community's package replaced by another edition's, a package removed and
# installed again) there is no setup to do: the message says the version, and asks for no token.
for fmt in deb rpm apk; do
	for host in running offline; do
		[[ "$fmt/$host" != apk/running ]] || continue
		case_id="next steps $fmt ($host) over a server already set up: the version and the console, no setup and no token"
		new_box "next-done-$fmt-$host"
		ship "$fmt"
		printf '%s\n' "$host" >"$box/state/system-state"
		printf '1.0.6\n' >"$box/state/version"
		mkdir -p "$box/var/lib/olivares/public"
		: >"$box/var/lib/olivares/public/setup.complete"
		fresh "$fmt"
		if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
		elif grep -Eq 'first-boot|setup token|/setup' "$last_out.stdout"; then not_ok "$case_id: it asks for a setup: $(grep -E 'first-boot|setup token|/setup' "$last_out.stdout" | head -1)"
		elif ! grep -Fq 'Olivares AI 1.0.6 installed' "$last_out.stdout"; then not_ok "$case_id: it does not say the version: $(head -2 "$last_out.stdout" | tr '\n' '|')"
		elif ! tail -n 1 "$final_out.stdout" | grep -Eq '^  Console:  https://[^ /]+:8443$'; then not_ok "$case_id: the last line is not the console: $(tail -n 1 "$final_out.stdout")"
		elif [[ "$host" == offline ]] && ! grep -q 'Start it:' "$last_out.stdout"; then not_ok "$case_id: it does not say how to start the service"
		elif [[ "$host" == running && "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state)"
		else ok "$case_id"; fi
	done
done
# Passkeys do not work at an IP address, so the address the server declares comes before this machine's own.
while IFS='|' read -r says line want; do
	case_id="next steps over a server already set up, $says"
	new_box "next-declared-${says// /-}"
	ship deb
	printf 'running\n' >"$box/state/system-state"
	mkdir -p "$box/var/lib/olivares/public" "$box/etc/olivares"
	: >"$box/var/lib/olivares/public/setup.complete"
	ip_stub 198.51.100.7 ''
	printf '# OLIVARES_PUBLIC_URL=https://comment.example\n%s\n' "$line" >"$box/etc/olivares/olivares.env"
	fresh deb
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(tail -n 1 "$final_out.stdout")" != "  Console:  $want" ]]; then not_ok "$case_id: $(tail -n 1 "$final_out.stdout")"
	else ok "$case_id"; fi
done <<'DECLARED'
a declared address|OLIVARES_PUBLIC_URL=https://ai.example.org|https://ai.example.org
a declared address in quotes|OLIVARES_PUBLIC_URL="https://ai.example.org:9443"|https://ai.example.org:9443
an empty declaration|OLIVARES_PUBLIC_URL=|https://198.51.100.7:8443
a declaration that is no address|OLIVARES_PUBLIC_URL=ai.example.org|https://198.51.100.7:8443
DECLARED
case_id="next steps: packages.json declares the trigger for the deb, and only the deb"
if python3 -I - "$root/packaging/nfpm/packages.json" <<'PY'
import json, sys
nfpms = json.load(open(sys.argv[1]))["nfpms"]
assert nfpms[0].get("deb") == {"triggers": {"interest_noawait": ["olivares-next-steps"]}}
assert "deb" not in nfpms[1]
PY
then ok "$case_id"; else not_ok "$case_id: packages.json does not declare it"; fi

# --- 4. removal and purge keep today's contract (same service effects as ccf7ea20) ----
removal_calls() { # SIDE FORMAT → prints the service-changing calls of a removal (+purge)
	local side=$1 fmt=$2
	new_box "rm-$side-$fmt"
	seed_install "$fmt" "$side" >/dev/null || return 1
	set_state enabled active
	printf 'yes\n' >"$box/state/rc-default"
	case "$fmt" in
	deb) run "$side" preremove.sh remove; unship; run "$side" postremove.sh remove; run "$side" postremove.sh purge ;;
	rpm) run "$side" preremove.sh 0; unship; run "$side" postremove.sh 0 ;;
	apk) run "$side" preremove.sh 1.0.0-r0; unship; run "$side" postremove.sh 1.0.0-r0 ;;
	esac
	grep -E '^(systemctl (disable|stop|enable|start|daemon-reload)|rc-service olivares (stop|start)|rc-update |olivares uninstall)' "$box/calls" |
		awk '!(/daemon-reload/ && seen++)' | sed "s|$box||g"
	printf 'final %s rc-default=%s data=%s record=%s\n' "$(state)" "$(cat "$box/state/rc-default")" \
		"$([[ -f "$box/var/lib/olivares/install-manifest.json" ]] && echo kept || echo gone)" \
		"$([[ -e "$box/run/olivares.pkg-removed-init" ]] && echo left || echo consumed)"
	grep -h . "$box"/out/*.rc | sort -u | tr '\n' ' '
}
for fmt in deb rpm apk; do
	case_id="removal+purge $fmt"
	old_r="$(removal_calls old "$fmt")" || true
	new_r="$(removal_calls new "$fmt")" || true
	if [[ "$new_r" != "$old_r" ]]; then
		not_ok "$case_id: removal effects differ from ccf7ea20: new [$(tr '\n' ';' <<<"$new_r")] old [$(tr '\n' ';' <<<"$old_r")]"
	elif ! grep -q 'data=kept' <<<"$new_r" || ! grep -q 'record=consumed' <<<"$new_r"; then
		not_ok "$case_id: data not kept or removal record left: $(tr '\n' ';' <<<"$new_r")"
	else
		ok "$case_id: same service effects as ccf7ea20 ($(tr '\n' ';' <<<"$new_r"))"
	fi
done

# --- 5. the format contract: each format admitted, each refused combination named -----
admit() { # CASE FORMAT SCRIPT ARGS...
	local id=$1 fmt=$2 script=$3
	shift 3
	new_box "admit-$n"
	ship "$fmt"
	[[ "$script" != postinstall.sh ]] && { run new postinstall.sh "$(case $fmt in deb) echo configure ;; rpm) echo 1 ;; apk) echo 1.0.0-r0 ;; esac)" >/dev/null; : >"$box/calls"; }
	run new "$script" "$@"
	if [[ "$last_rc" -ne 0 ]]; then
		not_ok "format contract admits $id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif ! grep -Eq " script=${script%.sh} .* format=$fmt " "$box/run/olivares.pkg-phases" 2>/dev/null; then
		not_ok "format contract admits $id: no phase receipt naming ${script%.sh} $fmt"
	else
		ok "format contract admits $id"
	fi
}
admit 'deb postinst configure (install)' deb postinstall.sh configure ''
admit 'deb postinst abort-upgrade' deb postinstall.sh abort-upgrade 2.0.0
admit 'rpm %post 1 (install)' rpm postinstall.sh 1
admit 'apk .post-install NEW' apk postinstall.sh 1.0.0-r0
admit 'apk .post-upgrade NEW OLD' apk postinstall.sh 2.0.0-r0 1.0.0-r0
admit 'apk post-install without arguments (runtime witness)' apk postinstall.sh
admit 'deb prerm remove in-favour' deb preremove.sh remove in-favour other 1.0
admit 'deb prerm failed-upgrade' deb preremove.sh failed-upgrade 1.0.0 2.0.0
admit 'apk .pre-upgrade NEW OLD' apk apk-preupgrade.sh 2.0.0-r0 1.0.0-r0
admit 'deb postrm abort-install' deb postremove.sh abort-install

new_box installroot
ship deb
rm -f "$box/usr/lib/olivares/package-init" "$box/usr/lib/systemd/system/olivares.service" \
  "$box/usr/share/olivares/migrate-agentops-dropin.sh"
mkdir -p "$box/run/install"
run new postinstall.sh 1
if [[ "$last_rc" -ne 0 ]]; then
	not_ok "installroot admits no identity files: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
else
	ok "installroot admits no identity files"
fi
new_box running-host-no-identity
ship deb
rm -f "$box/usr/lib/olivares/package-init" "$box/usr/lib/systemd/system/olivares.service"
mkdir -p "$box/run/initramfs"
run new postinstall.sh 1
if [[ "$last_rc" -eq 0 ]] || ! grep -Fq 'package-init-unknown' "$last_out.stderr"; then
	not_ok "a real running host with no identity refuses: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
else
	ok "a real running host with no identity refuses"
fi
new_box running-host-missing-helper
ship deb
rm -f "$box/usr/share/olivares/migrate-agentops-dropin.sh"
mkdir -p "$box/run/initramfs"
run new postinstall.sh 1
if [[ "$last_rc" -eq 0 ]] || ! grep -Fq 'migration helper is missing' "$last_out.stderr"; then
	not_ok "a real running host with no migration helper refuses: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
else
	ok "a real running host with no migration helper refuses"
fi

refuse() { # CASE INIT SCRIPT WANT ARGS...
	local id=$1 init=$2 script=$3 want=$4
	shift 4
	new_box "refuse-$n"
	case "$init" in
	systemd) ship deb ;;
	openrc) ship apk ;;
	record:*) ship deb; printf '%s\n' "${init#record:}" >"$box/run/olivares.pkg-removed-init" ;;
	*) ship deb; printf '%s\n' "$init" >"$box/usr/lib/olivares/package-init" ;;
	esac
	run new "$script" "$@"
	local m
	m="$(mutations)"
	if [[ "$last_rc" -eq 0 ]]; then
		not_ok "format contract refuses $id: rc=0"
	elif ! grep -Fq "refused: $want" "$last_out.stderr"; then
		not_ok "format contract refuses $id: stderr lacks 'refused: $want': $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ -n "$m" ]] || grep -q '^systemctl daemon-reload' "$box/calls"; then
		not_ok "format contract refuses $id: acted before refusing: $(tr '\n' ';' <"$box/calls")"
	elif ! grep -Eq " result=refused:$want " "$box/run/olivares.pkg-phases" 2>/dev/null; then
		not_ok "format contract refuses $id: no 'refused:$want' phase receipt"
	else
		ok "format contract refuses $id ($want)"
	fi
}
refuse 'systemd prerm with an APK version' systemd preremove.sh argument-class-inconsistent 1.2.3-r0
refuse 'systemd prerm without arguments' systemd preremove.sh argument-missing
refuse 'systemd prerm unknown Debian action' systemd preremove.sh argument-class-unknown frobnicate
refuse 'openrc pre-deinstall with a Debian action' openrc preremove.sh argument-class-inconsistent upgrade 2.0.0
refuse 'openrc pre-deinstall with upgrade arguments' openrc preremove.sh argument-class-inconsistent 2.0.0-r0 1.0.0-r0
refuse 'unknown package-init' upstart preremove.sh package-init-unknown remove
refuse 'rpm %post 0' systemd postinstall.sh argument-class-inconsistent 0
refuse 'openrc post-install with a Debian action' openrc postinstall.sh argument-class-inconsistent configure 1.0.0
refuse 'systemd postinst with an APK version' systemd postinstall.sh argument-class-inconsistent 2.0.0-r0
refuse 'unknown package-init in postinst' upstart postinstall.sh package-init-unknown configure
refuse 'systemd postrm with an APK version' systemd postremove.sh argument-class-inconsistent 1.0.0-r0
refuse 'openrc post-deinstall with a Debian action' openrc postremove.sh argument-class-inconsistent purge
refuse 'systemd pre-upgrade (APK hook) ' systemd apk-preupgrade.sh argument-class-inconsistent 2.0.0-r0 1.0.0-r0
refuse 'openrc pre-upgrade with one argument' openrc apk-preupgrade.sh argument-class-inconsistent 2.0.0-r0
# r2 (read-r1 m-1): every other refused combination, by name.
refuse 'postrm with a corrupt removal record' record:upstart postremove.sh removal-record-unknown remove
refuse 'postrm without arguments' systemd postremove.sh argument-missing
refuse 'postrm unknown Debian action' systemd postremove.sh argument-class-unknown frobnicate
refuse 'unknown package-init in postrm' upstart postremove.sh package-init-unknown upgrade 2.0.0
refuse 'postinst unknown Debian action' systemd postinstall.sh argument-class-unknown frobnicate
refuse 'openrc post-install with three versions' openrc postinstall.sh argument-class-inconsistent 3.0.0-r0 2.0.0-r0 1.0.0-r0
refuse 'rpm %preun count with an extra argument' systemd preremove.sh argument-class-inconsistent 1 extra
refuse 'rpm %post count with an extra argument' systemd postinstall.sh argument-class-inconsistent 2 extra

# --- 6. the appliance: the bridge is installed → no start or restart, a named pending --
for fmt in deb rpm apk; do
	case_id="appliance $fmt upgrade, active"
	new_box "appl-$fmt"
	seed_install "$fmt" new || continue
	appliance
	set_state enabled active
	case "$fmt" in
	deb) run new preremove.sh upgrade 2.0.0; run new postremove.sh upgrade 2.0.0; run new postinstall.sh configure 1.0.0; post_out=$last_out ;;
	rpm) run new postinstall.sh 2; post_out=$last_out; run new preremove.sh 1; run new postremove.sh 1 ;;
	apk) run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0; run new postinstall.sh 2.0.0-r0 1.0.0-r0; post_out=$last_out ;;
	esac
	starts="$(grep -E '^(systemctl (.* )?(enable|start|restart|try-restart|reload-or-restart)|rc-service olivares start)' "$box/calls" || true)"
	if [[ -n "$starts" ]]; then
		not_ok "$case_id: started or restarted on the appliance: $(tr '\n' ';' <<<"$starts")"
	elif [[ "$(pending_field condition)" != package_recovery_required ||
		"$(pending_field reason)" != product-start-owned-by-package-phase ]]; then
		not_ok "$case_id: pending condition '$(pending_field condition)/$(pending_field reason)', want package_recovery_required/product-start-owned-by-package-phase"
	elif ! grep -Fq 'olivares-product-package-phase' "$post_out.stdout"; then
		not_ok "$case_id: the postinstall did not name the package-phase owner"
	else
		ok "$case_id: no start or restart; pending package_recovery_required ($(pending_field prior))"
	fi
done

# --- 8. r2 M-1: the Debian recovery is bound to the transaction ------------------------
# clean_after CASE OUT: no pending record, no legacy notice, no upgrade record left.
clean_after() {
	if [[ -e "$box/run/olivares.pkg-pending" ]]; then
		not_ok "$1: pending condition reported: $(tr '\n' ' ' <"$box/run/olivares.pkg-pending")"
	elif grep -q 'predates the upgrade contract' "$2.stdout"; then
		not_ok "$1: the postinstall printed the legacy-prerm notice"
	elif [[ -e "$box/run/olivares.pkg-upgrade-state" ]]; then
		not_ok "$1: the upgrade record was left behind: $(tr '\n' ' ' <"$box/run/olivares.pkg-upgrade-state")"
	else
		return 0
	fi
	return 1
}
case_id="M-1 deb fresh install (configure without an old version) (guard)"
new_box m1-fresh
ship deb
run new postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif clean_after "$case_id" "$last_out"; then ok "$case_id: no pending condition"; fi

case_id="M-1 deb remove, then reinstall of a contract version"
new_box m1-reinstall
seed_install deb new || true
set_state enabled active
run new preremove.sh remove; r1=$last_rc
unship
run new postremove.sh remove; r2=$last_rc
ship deb
# dpkg keeps the configured version of a config-files package: configure <old>.
run new postinstall.sh configure "$contract_prerelease"; r3=$last_rc; post_out=$last_out
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$(state)" != disabled/inactive ]]; then not_ok "$case_id: the removal effect changed: $(state)"
elif clean_after "$case_id" "$post_out"; then ok "$case_id: the operator's removal is not reported as a legacy prerm"; fi

# olivares: dpkg calls the preinst of a removed, not purged package with "install OLD NEW", then its postinst with
# "configure OLD", as for an upgrade. The removal stopped and disabled the service, so the install starts it again.
reinstall_box() { # NAME [ENABLED ACTIVE]: olivares installed, in that state, then removed; the data and the configuration stay
	new_box "$1"
	seed_install deb new || return 1
	printf 'running\n' >"$box/state/system-state"
	set_state "${2:-enabled}" "${3:-active}"
	# What the first start published: the notice of an install that starts the service waits for it.
	mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
	# In a process of its own, as the apt command that removes: the later install is another transaction, not a swap.
	(
		run new preremove.sh remove; printf '%s' "$last_rc" >"$box/pair-rcs"
		unship
		run new postremove.sh remove; printf '%s' "$last_rc" >>"$box/pair-rcs"
	)
	[[ "$(cat "$box/pair-rcs")" == 00 && "$(state)" == disabled/inactive ]] ||
		{ not_ok "$case_id: the removal: rc $(cat "$box/pair-rcs"), state $(state)"; return 1; }
	: >"$box/calls"
}
reinstall() { # OLD NEW [PACKAGE]: dpkg's preinst and postinst of a package that was removed and not purged. rcs is "RC/RC".
	run_env="DPKG_MAINTSCRIPT_PACKAGE=${3:-olivares}"
	printf '%s\n' "$2" >"$box/state/dpkg-version"
	if [[ -n "$1" ]]; then run new preinstall.sh install "$1" "$2"; else run new preinstall.sh install; fi; rcs=$last_rc
	ship deb
	run new postinstall.sh configure "$1"; rcs+=/$last_rc
	run_env=
}
for new_version in "$contract_version" 1.99.0; do
	case_id="M-1 deb removed, then installed again ($contract_version to $new_version) on a running host starts the service"
	reinstall_box "m1-restart-$new_version" || continue
	record="$box/run/olivares.pkg-deb-install"
	reinstall "$contract_version" "$new_version"
	if [[ "$rcs" != 0/0 ]]; then not_ok "$case_id: rc $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif ! grep -Fq 'Olivares AI installed and started' "$last_out.stdout" || grep -Eq 'upgraded from|stays stopped' "$last_out.stdout"; then
		not_ok "$case_id: the notice is not an install's: $(head -2 "$last_out.stdout" | tr '\n' '|')"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request for the kept data"
	elif [[ -e "$record" ]]; then not_ok "$case_id: the record outlived the install"
	else ok "$case_id"; fi
done
case_id="M-1 deb removed, then installed again, the configure step failing once and retried: it starts the service"
if reinstall_box m1-restart-retried; then
	# The snapshot request cannot be placed: the first configure step stops after it read its record.
	mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
	reinstall "$contract_version" "$contract_version"; first=$rcs
	rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"
	run new postinstall.sh configure "$contract_version"
	run_env=
	if [[ "$first" == */0 || "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc $first then $last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif [[ -e "$box/run/olivares.pkg-deb-install" ]]; then not_ok "$case_id: the record outlived the install"
	else ok "$case_id"; fi
fi
case_id="M-1 deb removed, then installed again with the unit masked: the mask stays"
if reinstall_box m1-restart-masked; then
	set_state masked inactive
	reinstall "$contract_version" "$contract_version"
	if [[ "$rcs" != 0/0 || "$(state)" != masked/inactive ]]; then not_ok "$case_id: rc=$rcs state $(state)"; else ok "$case_id"; fi
fi
case_id="M-1 deb removed, then installed again in an image build (systemd offline): nothing starts"
if reinstall_box m1-restart-offline; then
	printf 'offline\n' >"$box/state/system-state"
	reinstall "$contract_version" "$contract_version"
	if [[ "$rcs" != 0/0 || "$(state)" != disabled/inactive ]]; then not_ok "$case_id: rc=$rcs state $(state)"; else ok "$case_id"; fi
fi
# The administrator's choice survives a Debian removal, as with deb-systemd-helper, until the purge.
kept=var/lib/olivares-package/removed-state
while read -r was want verb says; do
	case_id="M-1 deb $was, removed, then installed again: $want"
	reinstall_box "m1-kept-${was/\//-}" "${was%/*}" "${was#*/}" || continue
	grammar=ok; python3 "$checker" "$box/$kept" 2>"$box/v1check.err" || grammar="$(cat "$box/v1check.err")"
	mode=$(stat -c %a "$box/$kept" 2>/dev/null || true)
	times=$(stat -c %y "$box/$kept" "$box/var/lib/olivares-package/scripts-contract" 2>/dev/null | sort -u | wc -l)
	# The choice outlives a reboot: the record's boot is not this one.
	sed -i 's/^boot=.*/boot=3f2b8c1e-9a4d-4e6f-8b7a-1c2d3e4f5a6b/' "$box/$kept" 2>/dev/null || true
	touch -c -r "$box/var/lib/olivares-package/scripts-contract" "$box/$kept"
	reinstall "$contract_version" "$contract_version"
	did="$(mutations | sed -n '/ olivares$/p' | tr '\n' ';')"
	[[ "$verb" != - ]] || verb=
	if [[ "$rcs" != 0/0 ]]; then not_ok "$case_id: rc $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$grammar" != ok || "$mode" != 600 ]]; then not_ok "$case_id: the prerm's record: mode ${mode:-none}, $grammar"
	elif [[ "$times" -ne 1 ]]; then not_ok "$case_id: the prerm's record does not have the marker's time"
	elif [[ "$(state)" != "$want" ]]; then not_ok "$case_id: state $(state)"
	elif [[ "$did" != "${verb//_/ }" ]]; then not_ok "$case_id: did '$did', want '${verb//_/ }'"
	elif ! grep -Fq "${says//_/ }" "$last_out.stdout"; then not_ok "$case_id: the notice does not say '${says//_/ }'"
	elif [[ -e "$box/$kept" ]]; then not_ok "$case_id: the record outlived the install"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request for the kept data"
	else ok "$case_id"; fi
done <<'CASES'
disabled/inactive disabled/inactive - sudo_systemctl_enable_--now_olivares
disabled/active disabled/active systemctl_start_olivares; sudo_systemctl_enable_olivares
enabled/active enabled/active systemctl_enable_--now_olivares; installed_and_started
enabled/inactive enabled/active systemctl_enable_--now_olivares; installed_and_started
enabled/failed enabled/active systemctl_enable_--now_olivares; installed_and_started
CASES
# An edition switch: apt removes the replaced package first, in the same transaction, and that one removal writes both
# records, the swap's and the removal's. The swap's counts: an enabled service that was stopped stays stopped, which the
# removal's would start. A second switch, back to a package dpkg still knows, does the same.
swap_to() { # PACKAGE OLD [FROM]: package FROM is removed for PACKAGE, last configured at OLD (or empty). both=yes: both records.
	run_env="DPKG_MAINTSCRIPT_PACKAGE=${3:-olivares}"
	run new preremove.sh remove in-favour "$1" "$contract_version"; rcs=$last_rc
	both=no; [[ ! -e "$box/run/olivares.pkg-swap-state" || ! -e "$box/$kept" ]] || both=yes
	unship
	run new postremove.sh remove; rcs+=/$last_rc
	local first=$rcs
	reinstall "$2" "$contract_version" "$1"; rcs=$first/$rcs
}
for was in disabled/inactive disabled/active enabled/active enabled/inactive; do
	case_id="M-1 deb Community, olivares-business, Community again with the service $was: it stays so, with both records written"
	new_box "m1-switch-${was/\//-}"
	seed_install deb new || continue
	printf 'running\n' >"$box/state/system-state"
	mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
	set_state "${was%/*}" "${was#*/}"
	swap_to olivares-business ''; there=$rcs/$both/$(state)
	swap_to olivares "$contract_version" olivares-business; back=$rcs/$both/$(state)
	if [[ "$there" != "0/0/0/0/yes/$was" ]]; then not_ok "$case_id: to olivares-business: $there"
	elif [[ "$back" != "0/0/0/0/yes/$was" ]]; then not_ok "$case_id: back: $back"
	elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-swap-state" ]]; then not_ok "$case_id: a record outlived the install"
	else ok "$case_id"; fi
done
case_id="M-1 deb Community, then olivares-business over a server already set up, the service stopped: the message says that it stays so"
new_box m1-switch-set-up
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	mkdir -p "$box/var/lib/olivares/public"; : >"$box/var/lib/olivares/public/setup.complete"
	set_state enabled inactive
	swap_to olivares-business ''
	if [[ "$rcs/$(state)" != 0/0/0/0/enabled/inactive ]]; then not_ok "$case_id: rc $rcs state $(state)"
	elif ! grep -Fq 'olivares was enabled/inactive before the package replacement and stays stopped' "$last_out.stdout" ||
		! grep -Fxq '  Start it:  sudo systemctl start olivares' "$last_out.stdout" || grep -Eq 'first-boot|/setup' "$last_out.stdout"; then
		not_ok "$case_id: it says: $(tr '\n' '|' <"$last_out.stdout")"
	else ok "$case_id"; fi
fi
# An install that did not end: its configure step failed, dpkg then removes the package (it runs the prerm there too) and it
# is installed again. The failed install had not started olivares yet, so what that prerm finds is nobody's choice: what
# olivares was before the first removal counts, and a first install starts it.
remove_unfinished() { # PACKAGE: dpkg --remove, in a transaction of its own. Its rcs are added to rcs.
	( run_env="DPKG_MAINTSCRIPT_PACKAGE=$1"
		run new preremove.sh remove; printf '/%s' "$last_rc" >"$box/pair-rcs"
		unship
		run new postremove.sh remove; printf '/%s' "$last_rc" >>"$box/pair-rcs" )
	rcs+=$(cat "$box/pair-rcs")
}
dpkg_again() { # UNPACKED NEW CONFIGURED: "dpkg -i" of NEW over UNPACKED, whose configure step failed. Its rcs are added to rcs.
	run new preremove.sh upgrade "$2"; rcs+=/$last_rc
	run new preinstall.sh upgrade "$1" "$2"; rcs+=/$last_rc
	run new postremove.sh upgrade "$2"; rcs+=/$last_rc
	printf '%s\n' "$2" >"$box/state/dpkg-version"
	run new postinstall.sh configure "$3"; rcs+=/$last_rc
}
for was in enabled/active disabled/inactive disabled/active; do
	case_id="M-1 deb $was, removed, installed with a configure step that fails, removed, installed again: $was"
	reinstall_box "m1-unfinished-${was/\//-}" "${was%/*}" "${was#*/}" || continue
	mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
	reinstall "$contract_version" "$contract_version"; first=$rcs
	rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
	rcs=; remove_unfinished olivares; first+=$rcs
	reinstall "$contract_version" "$contract_version"
	if [[ "$first" != 0/1/0/0 || "$rcs" != 0/0 ]]; then not_ok "$case_id: rc $first then $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(state)" != "$was" ]]; then not_ok "$case_id: state $(state)"
	elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-deb-install" ]]; then not_ok "$case_id: a record outlived the install"
	else ok "$case_id"; fi
done
case_id="M-1 deb a first install that stops at AppArmor, removed, installed again: it starts the service"
apparmor_box m1-unfinished-first
printf 'running\n' >"$box/state/system-state"
mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
: >"$box/state/parser-fails"
reinstall '' "$contract_version"; first=$rcs
rm -f "$box/state/parser-fails"
rcs=; remove_unfinished olivares; first+=$rcs
reinstall '' "$contract_version"
if [[ "$first" != 0/1/0/0 || "$rcs" != 0/0 ]]; then not_ok "$case_id: rc $first then $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state)"
else ok "$case_id"; fi
for was in enabled/active disabled/active enabled/inactive; do
	case_id="M-1 deb $was, a switch to olivares-business that fails, Community again in the same transaction: $was"
	new_box "m1-unfinished-switch-${was/\//-}"
	seed_install deb new || continue
	printf 'running\n' >"$box/state/system-state"
	mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
	set_state "${was%/*}" "${was#*/}"
	mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
	swap_to olivares-business ''; there=$rcs
	rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
	swap_to olivares "$contract_version" olivares-business
	if [[ "$there" != 0/0/0/1 || "$rcs" != 0/0/0/0 ]]; then not_ok "$case_id: rc $there then $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(state)" != "$was" ]]; then not_ok "$case_id: state $(state)"
	elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-swap-state" ]]; then not_ok "$case_id: a record outlived the install"
	else ok "$case_id"; fi
done
# "dpkg -i" of a package that replaces the installed one runs the new preinst before the old postrm; apt removes first.
direct_swap() { # PACKAGE OLD FROM
	run_env="DPKG_MAINTSCRIPT_PACKAGE=$3"; run new preremove.sh remove in-favour "$1" "$contract_version"; rcs=$last_rc
	printf '%s\n' "$contract_version" >"$box/state/dpkg-version"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=$1"; if [[ -n "$2" ]]; then run new preinstall.sh install "$2" "$contract_version"; else run new preinstall.sh install; fi
	rcs+=/$last_rc
	unship
	run_env="DPKG_MAINTSCRIPT_PACKAGE=$3"; run new postremove.sh remove; rcs+=/$last_rc
	ship deb
	run_env="DPKG_MAINTSCRIPT_PACKAGE=$1"; run new postinstall.sh configure "$2"; rcs+=/$last_rc
	run_env=
}
for was in disabled/inactive disabled/active enabled/active enabled/inactive; do
	case_id="M-1 deb Community, olivares-business, Community again by dpkg -i, with the service $was: it stays so"
	new_box "m1-direct-${was/\//-}"
	seed_install deb new || continue
	printf 'running\n' >"$box/state/system-state"
	mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
	set_state "${was%/*}" "${was#*/}"
	direct_swap olivares-business '' olivares; there=$rcs/$(state)
	direct_swap olivares "$contract_version" olivares-business; back=$rcs/$(state)
	if [[ "$there" != "0/0/0/0/$was" ]]; then not_ok "$case_id: to olivares-business: $there"
	elif [[ "$back" != "0/0/0/0/$was" ]]; then not_ok "$case_id: back: $back"
	elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-swap-state" || -e "$box/run/olivares.pkg-deb-install" ]]; then
		not_ok "$case_id: a record outlived the install"
	else ok "$case_id"; fi
done
# The way back to Community keeps the console's own switch working: the path unit that starts it stays enabled and active
# through Community, olivares-business, Community, by apt, by dpkg -i and by dnf swap, and one the administrator disabled
# stays disabled. A removal by 1.0.0 to 1.0.5 disables the path unit and records nothing: the install enables it again.
for how in apt dpkg-i dnf-swap apt-earlier-release; do
	for path_was in enabled/active disabled/inactive; do
		want_path=$path_was; [[ "$how" != apt-earlier-release ]] || want_path=enabled/active
		case_id="M-1 $how Community, olivares-business, Community again with the path unit $path_was: it is $want_path"
		new_box "m1-path-$how-${path_was/\//-}"
		if [[ "$how" == dnf-swap ]]; then seed_install rpm new || continue; else seed_install deb new || continue; fi
		printf 'running\n' >"$box/state/system-state"
		mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
		set_state enabled active
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		printf '%s\n' "${path_was%/*}" >"$box/state/path-enabled"; printf '%s\n' "${path_was#*/}" >"$box/state/path-active"
		trip=
		for step in "olivares-business::olivares" "olivares:$contract_version:olivares-business"; do
			IFS=: read -r to old from <<<"$step"
			case "$how" in
			apt) swap_to "$to" "$old" "$from" ;;
			dpkg-i) direct_swap "$to" "$old" "$from" ;;
			dnf-swap)
				rcs=
				for args in "preinstall.sh 1" "postinstall.sh 1" "preremove.sh 0" "postremove.sh 0" "rpm-posttrans.sh 1"; do
					# shellcheck disable=SC2086 # a script and its one argument
					run new $args; rcs+=/$last_rc
				done ;;
			apt-earlier-release)
				run_env="DPKG_MAINTSCRIPT_PACKAGE=$from"
				run new preremove.sh remove in-favour "$to" "$contract_version"; rcs=$last_rc
				rm -f "$box/run/olivares.pkg-swap-state" "$box/$kept"
				unship; run new postremove.sh remove; rcs+=/$last_rc
				first=$rcs; reinstall "$old" "$contract_version" "$to"; rcs=$first/$rcs ;;
			esac
			trip+="$to $rcs $(state) path $(cat "$box/state/path-enabled")/$(cat "$box/state/path-active"); "
			[[ "$rcs" != *[1-9]* && "$(state)" == enabled/active &&
				"$(cat "$box/state/path-enabled")/$(cat "$box/state/path-active")" == "$want_path" ]] || { not_ok "$case_id: $trip"; continue 2; }
		done
		ok "$case_id"
	done
done
# A switch that does not end in its own transaction: its configure step fails, or apt stops before it. What ends it is
# "dpkg --configure -a" or a second "dpkg -i", another transaction, and it is still that switch.
for how in configure-fails never-configured dpkg-i-again; do
	for was in enabled/inactive disabled/active; do
		case_id="M-1 deb $was, a switch to olivares-business ended later ($how): $was, and the path unit stays disabled"
		new_box "m1-later-$how-${was/\//-}"
		seed_install deb new || continue
		printf 'running\n' >"$box/state/system-state"
		mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
		set_state "${was%/*}" "${was#*/}"
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		printf 'disabled\n' >"$box/state/path-enabled"; printf 'inactive\n' >"$box/state/path-active"
		if [[ "$how" == never-configured ]]; then
			wanted=0/0/0/0
			run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"
			run new preremove.sh remove in-favour olivares-business "$contract_version"; rcs=$last_rc
			unship; run new postremove.sh remove; rcs+=/$last_rc
			run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"
			printf '%s\n' "$contract_version" >"$box/state/dpkg-version"
			run new preinstall.sh install; rcs+=/$last_rc
			ship deb
		else
			wanted=0/0/0/1/0; [[ "$how" != dpkg-i-again ]] || wanted=0/0/0/1/0/0/0/0
			mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
			swap_to olivares-business ''
			rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
		fi
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		( run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; rcs=
			if [[ "$how" == dpkg-i-again ]]; then dpkg_again "$contract_version" "$contract_version" ''
			else run new postinstall.sh configure ''; rcs=/$last_rc; fi
			printf '%s' "$rcs" >"$box/pair-rcs" )
		rcs+=$(cat "$box/pair-rcs")
		if [[ "$rcs" != "$wanted" ]]; then not_ok "$case_id: rc $rcs"
		elif [[ "$(state)" != "$was" ]]; then not_ok "$case_id: state $(state)"
		elif [[ "$(cat "$box/state/path-enabled")" != disabled ]]; then not_ok "$case_id: the path unit is $(cat "$box/state/path-enabled")"
		elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-swap-state" || -e "$box/run/olivares.pkg-deb-install" ]]; then
			not_ok "$case_id: a record outlived the install"
		else ok "$case_id"; fi
	done
done
# The way back from a switch that failed, by a second command: another transaction, whose removal finds the switch unfinished.
# What the switch found still counts. apt removes olivares-business before the preinst of olivares, "dpkg -i" after it.
for order in apt dpkg; do
	for was in enabled/active enabled/inactive disabled/active disabled/inactive; do
		case_id="M-1 deb $was, a switch to olivares-business that fails, Community again by a second command ($order): $was, and the path unit stays disabled"
		new_box "m1-way-back-$order-${was/\//-}"
		seed_install deb new || continue
		printf 'running\n' >"$box/state/system-state"
		mkdir -p "$box/var/lib/olivares/public"; cp "$box/state/ca.pem" "$box/var/lib/olivares/public/tls.crt"
		set_state "${was%/*}" "${was#*/}"
		path_unit="$box/usr/lib/systemd/system/olivares-edition-switch.path"
		: >"$path_unit"
		printf 'disabled\n' >"$box/state/path-enabled"; printf 'inactive\n' >"$box/state/path-active"
		mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
		swap_to olivares-business ''; there=$rcs
		rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
		: >"$path_unit"
		(
			run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"
			run new preremove.sh remove in-favour olivares "$contract_version"; rcs=$last_rc
			if [[ "$order" == apt ]]; then unship; run new postremove.sh remove; rcs+=/$last_rc; fi
			run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"
			run new preinstall.sh install "$contract_version" "$contract_version"; rcs+=/$last_rc
			if [[ "$order" == dpkg ]]; then
				unship; run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postremove.sh remove; rcs+=/$last_rc
			fi
			ship deb; : >"$path_unit"
			run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postinstall.sh configure "$contract_version"; rcs+=/$last_rc
			printf '%s' "$rcs" >"$box/pair-rcs"
		)
		rcs=$(cat "$box/pair-rcs")
		if [[ "$there" != 0/0/0/1 || "$rcs" != 0/0/0/0 ]]; then not_ok "$case_id: rc $there then $rcs"
		elif [[ "$(state)" != "$was" ]]; then not_ok "$case_id: state $(state)"
		elif [[ "$(cat "$box/state/path-enabled")" != disabled ]]; then not_ok "$case_id: the path unit is $(cat "$box/state/path-enabled")"
		elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-swap-state" || -e "$box/run/olivares.pkg-deb-install" ]]; then
			not_ok "$case_id: a record outlived the install"
		else ok "$case_id"; fi
	done
done
# "dpkg -i" over an install whose configure step failed calls the preinst with "upgrade", and the postinst still with the
# version configured before the removal: it is the same install, of the version unpacked now.
for again in "$contract_version" 1.99.1; do
	for was in enabled/active disabled/inactive disabled/active; do
		case_id="M-1 deb $was, removed, installed with a configure step that fails, dpkg -i of $again: $was"
		reinstall_box "m1-again-$again-${was/\//-}" "${was%/*}" "${was#*/}" || continue
		mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
		reinstall "$contract_version" 1.99.0; first=$rcs
		rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; rcs=; dpkg_again 1.99.0 "$again" "$contract_version"; run_env=
		if [[ "$first$rcs" != 0/1/0/0/0/0 ]]; then not_ok "$case_id: rc $first$rcs: $(tr '\n' ' ' <"$last_out.stderr")"
		elif [[ "$(state)" != "$was" ]]; then not_ok "$case_id: state $(state)"
		elif grep -Fq 'upgraded from' "$last_out.stdout"; then not_ok "$case_id: the notice is an upgrade's"
		elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-deb-install" ]]; then not_ok "$case_id: a record outlived the install"
		else ok "$case_id"; fi
	done
done
# Both records after a plain removal: the swap's is of another transaction, so the removal's counts, for this package's
# next install and for another edition's.
for package in olivares olivares-business; do
	for was in disabled/inactive disabled/active enabled/inactive; do
		want=$was; [[ "$was" != enabled/inactive ]] || want=enabled/active
		case_id="M-1 deb $was, removed, then $package installed in a later transaction with both records left: $want"
		reinstall_box "m1-both-$package-${was/\//-}" "${was%/*}" "${was#*/}" || continue
		both=no; [[ ! -e "$box/run/olivares.pkg-swap-state" || ! -e "$box/$kept" ]] || both=yes
		old=$contract_version; [[ "$package" == olivares ]] || old=
		reinstall "$old" "$contract_version" "$package"
		if [[ "$both" != yes ]]; then not_ok "$case_id: the removal did not write both records"
		elif [[ "$rcs" != 0/0 ]]; then not_ok "$case_id: rc $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
		elif [[ "$(state)" != "$want" ]]; then not_ok "$case_id: state $(state)"
		elif [[ -e "$box/$kept" || -e "$box/run/olivares.pkg-swap-state" ]]; then not_ok "$case_id: a record outlived the install"
		else ok "$case_id"; fi
	done
done
# The PostgreSQL deferral enables only what was enabled, by whichever record counts.
for how in swap later; do
	for was in disabled/active enabled/active disabled/inactive; do
		case_id="M-1 deb PostgreSQL without --admin-dsn, $was, olivares-business by a $how install: left stopped, ${was%/*}"
		if [[ "$how" == later ]]; then reinstall_box "m1-pg-$how-${was/\//-}" "${was%/*}" "${was#*/}" || continue
		else
			new_box "m1-pg-$how-${was/\//-}"
			seed_install deb new || continue
			printf 'running\n' >"$box/state/system-state"
			set_state "${was%/*}" "${was#*/}"
		fi
		mkdir -p "$box/etc/olivares"; printf 'OLIVARES_EXTRA_ARGS="--engine=postgres --dsn=file:/etc/olivares/dsn"\n' >"$box/etc/olivares/olivares.env"
		if [[ "$how" == later ]]; then reinstall '' "$contract_version" olivares-business; else swap_to olivares-business ''; fi
		if [[ "$rcs" == *[1-9]* ]]; then not_ok "$case_id: rc $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
		elif [[ "$(state)" != "${was%/*}/inactive" ]]; then not_ok "$case_id: state $(state)"
		elif ! grep -Fq 'olivares was left stopped' "$last_out.stdout"; then not_ok "$case_id: the notice: $(head -2 "$last_out.stdout" | tr '\n' '|')"
		elif ! grep -Fq 'stores its data in PostgreSQL without --admin-dsn' "$last_out.stderr"; then not_ok "$case_id: the notice does not give the PostgreSQL reason"
		else ok "$case_id"; fi
	done
done
# Without a record the install starts the service: a removal by 1.0.0 to 1.0.5 wrote none, a purge deletes it, and
# "olivares uninstall --purge", which stops the service itself, leaves no installation whose choice could be kept.
for how in earlier-release purge uninstall-purge uninstall-purge-swap; do
	case_id="M-1 deb disabled, removed ($how), then installed again: it starts"
	if [[ "$how" == uninstall-purge* ]]; then
		new_box "m1-kept-$how"
		seed_install deb new || continue
		printf 'running\n' >"$box/state/system-state"
		printf 'schema=olivares.pkg-removed-state/v1\nenabled=disabled\nactive=inactive\n' >"$box/$kept"
		rm -rf "${box:?}/var/lib/olivares"
		: >"$box/pair-rcs"
		half() { run new preremove.sh remove; printf '%s' "$last_rc" >>"$box/pair-rcs"; unship; run new postremove.sh remove; printf '%s' "$last_rc" >>"$box/pair-rcs"; }
		if [[ "$how" == *swap ]]; then half; else ( half ); fi
		r1=$(cat "$box/pair-rcs") r2=
	else
		reinstall_box "m1-kept-$how" disabled inactive || continue
		r1=0 r2=0
		[[ -e "$box/$kept" ]] || { not_ok "$case_id: the removal recorded nothing"; continue; }
		if [[ "$how" == purge ]]; then run new postremove.sh purge; r2=$last_rc; else rm -f "$box/$kept"; fi
	fi
	left=no; [[ ! -e "$box/$kept" ]] || left=yes
	old=$contract_version; [[ "$how" != purge ]] || old=
	reinstall "$old" "$contract_version"
	if [[ "$r1$r2 $rcs" != "00 0/0" ]]; then not_ok "$case_id: rc $r1$r2 $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$left" != no ]]; then not_ok "$case_id: the record is still there"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	else ok "$case_id"; fi
done
# The record says what the last removal found. An install and a removal by 1.0.0 to 1.0.5 in between do not read it, write it
# or delete it, and write the contract marker: the record is then an old one, whatever the clock said, and the install
# starts the service.
for how in older-release clock-set-back retried; do
	want=enabled/active; [[ "$how" != retried ]] || want=disabled/inactive
	case_id="M-1 deb disabled, removed, then installed again ($how): $want"
	reinstall_box "m1-kept-$how" disabled inactive || continue
	touch -d '2 minutes ago' "$box/$kept" "$box/var/lib/olivares-package/scripts-contract"
	if [[ "$how" == older-release ]]; then touch -d '1 minute ago' "$box/var/lib/olivares-package/scripts-contract"
	elif [[ "$how" == clock-set-back ]]; then touch -d '3 minutes ago' "$box/var/lib/olivares-package/scripts-contract"
	else
		# This release's own install, stopped by a failure after it wrote the marker: the snapshot request cannot be placed.
		mkdir -p "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way"
	fi
	reinstall "$contract_version" "$contract_version"; wanted=0/0
	if [[ "$how" == retried ]]; then
		wanted=0/1/0
		rmdir "$box/var/lib/olivares-package/upgrade-snapshot/in-the-way" "$box/var/lib/olivares-package/upgrade-snapshot"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postinstall.sh configure "$contract_version"; rcs+=/$last_rc; run_env=
	fi
	if [[ "$rcs" != "$wanted" ]]; then not_ok "$case_id: rc $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(state)" != "$want" ]]; then not_ok "$case_id: state $(state)"
	elif [[ -e "$box/$kept" ]]; then not_ok "$case_id: the record outlived the install"
	else ok "$case_id"; fi
done
case_id="M-1 deb a directory at the record's name fails neither the removal nor the install"
if reinstall_box m1-kept-directory; then
	rm -f "$box/$kept"; mkdir "$box/$kept"
	reinstall "$contract_version" "$contract_version"; between=$(state)
	run new preremove.sh remove; rcs+=/$last_rc
	if [[ "$rcs" != 0/0/0 ]]; then not_ok "$case_id: rc $rcs: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$between" != enabled/active ]]; then not_ok "$case_id: state $between"
	else ok "$case_id"; fi
fi
case_id="M-1 deb disabled, removed, then installed again over a server already set up: the message says that it stays so"
if reinstall_box m1-kept-set-up disabled inactive; then
	: >"$box/var/lib/olivares/public/setup.complete"
	reinstall "$contract_version" "$contract_version"
	if [[ "$rcs" != 0/0 || "$(state)" != disabled/inactive ]]; then not_ok "$case_id: rc=$rcs state $(state)"
	elif ! grep -Fq 'stays disabled and stopped, as it was before the removal' "$last_out.stdout" ||
		! grep -Fq 'sudo systemctl enable --now olivares' "$last_out.stdout"; then
		not_ok "$case_id: it says: $(head -3 "$last_out.stdout" | tr '\n' '|')"
	else ok "$case_id"; fi
fi
# An upgrade is never taken for a reinstall. dpkg names here, as the version configured before, one that the record of the
# interrupted reinstall was still to configure: that one was configured, so the record is an old one and goes. A record of
# another package or version is not this configure's (6j below).
case_id="M-1 deb upgrade of a stopped, disabled service after an interrupted reinstall: it stays stopped"
if reinstall_box m1-restart-stale; then
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"
	run new preinstall.sh install "$contract_version" 1.99.0
	left=no; [[ ! -e "$box/run/olivares.pkg-deb-install" ]] || left=yes
	ship deb
	run new preinstall.sh upgrade 1.99.0 1.99.1; r1=$last_rc
	printf '1.99.1\n' >"$box/state/dpkg-version"
	run new postinstall.sh configure 1.99.0; r2=$last_rc
	dropped=yes; [[ ! -e "$box/run/olivares.pkg-deb-install" ]] || dropped=no
	run_env=
	if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc $r1/$r2"
	elif [[ "$left$dropped" != yesyes ]]; then not_ok "$case_id: the record: written $left, dropped by the upgrade $dropped"
	elif [[ "$(state)" != disabled/inactive ]]; then not_ok "$case_id: state $(state)"
	else ok "$case_id"; fi
fi

case_id="M-1 deb upgrade, then unwind (abort-upgrade consumes the record)"
new_box m1-unwind
seed_install deb new || true
set_state enabled active
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"; r1=$last_rc
run new postremove.sh abort-upgrade "$contract_prerelease" "$contract_version"; r2=$last_rc
run new postinstall.sh abort-upgrade "$contract_version"; r3=$last_rc; post_out=$last_out
m="$(mutations)"
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$(state)" != enabled/active || -n "$m" ]]; then not_ok "$case_id: state $(state), calls $(tr '\n' ';' <<<"$m")"
elif clean_after "$case_id" "$post_out"; then ok "$case_id: state kept, record consumed, no pending"; fi

case_id="M-1 deb prerm upgrade fails over, then only postinst abort-upgrade runs"
# Policy 6.6: old-prerm upgrade fails, new-prerm failed-upgrade fails, and dpkg unwinds
# with old-postinst abort-upgrade alone. The record the prerm wrote must not outlive it.
new_box m1-unwind-postinst
seed_install deb new || true
set_state enabled active
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"; r1=$last_rc
run new postinstall.sh abort-upgrade "$contract_version"; r2=$last_rc; post_out=$last_out
if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: exit codes $r1/$r2"
elif [[ "$(state)" != enabled/active || -n "$(mutations)" ]]; then not_ok "$case_id: state $(state)"
elif clean_after "$case_id" "$post_out"; then ok "$case_id: record consumed by postinst abort-upgrade"; fi

case_id="M-1 deb downgrade to ccf7ea20, then re-upgrade in the same boot"
new_box m1-downgrade
seed_install deb new || true
set_state enabled active
printf '1.0\n' >"$box/state/dpkg-version"
run new preremove.sh upgrade "$pre_contract_version"; r1=$last_rc
run new postremove.sh upgrade "$pre_contract_version"; r2=$last_rc
run old postinstall.sh configure 1.0; r3=$last_rc
run old preremove.sh upgrade 1.0; r4=$last_rc
run old postremove.sh upgrade 1.0; r5=$last_rc
run new postinstall.sh configure "$pre_contract_version"; r6=$last_rc; post_out=$last_out
want_instr='if olivares was enabled before this upgrade: systemctl enable --now olivares; if it was running but not enabled: systemctl start olivares'
if [[ "$r1$r2$r3$r4$r5$r6" != 000000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3/$r4/$r5/$r6"
elif [[ "$(grep -c '^systemctl disable --now olivares$' "$box/calls")" -ne 1 ]]; then not_ok "$case_id: the ccf7ea20 prerm's disable was not measured once"
elif [[ "$(pending_field condition)" != legacy-prerm-upgrade || "$(pending_field instruction)" != "$want_instr" ]]; then
	not_ok "$case_id: pending '$(pending_field condition)' / '$(pending_field instruction)', want legacy-prerm-upgrade (a stale record hid the defect)"
elif ! grep -Fq "$want_instr" "$post_out.stdout"; then not_ok "$case_id: the instruction was not printed"
else defect "$case_id: old prerm 'disable --now' measured (enabled/active -> $(state)); recovery: pending legacy-prerm-upgrade — $want_instr"; fi

case_id="n-1 rpm new->new with the contract marker missing: the current %preun withdraws the record"
# Without the marker the %post cannot tell a current %preun from an old one, so it
# records the state and warns; the current %preun then withdraws that record.
new_box n1-rpm-no-marker
seed_install rpm new || true
# r3b: the marker lives in the root-owned /var/lib/olivares-package (r2 and r3: the data directory).
rm -f "$box/var/lib/olivares-package/scripts-contract" "$box/var/lib/olivares/.package-scripts-contract"
set_state enabled active
run new postinstall.sh 2; r1=$last_rc
wrote="$(pending_field condition)"
run new preremove.sh 1; r2=$last_rc
run new postremove.sh 1; r3=$last_rc
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$wrote" != replaced-package-may-disable ]]; then not_ok "$case_id: the %post wrote '$wrote', want replaced-package-may-disable"
elif [[ -e "$box/run/olivares.pkg-pending" ]]; then not_ok "$case_id: the current %preun did not withdraw the record"
elif [[ "$(state)" != enabled/active || -n "$(mutations)" ]]; then not_ok "$case_id: state $(state)"
else ok "$case_id: recorded, then withdrawn; state kept"; fi

# --- 9. r2 m-2: deconfigure stops without disabling; its unwind restarts from the record
for s in "enabled active" "disabled inactive"; do
	read -r en ac <<<"$s"
	for next in abort-deconfigure configure; do
		case_id="m-2 deb deconfigure, then $next $en/$ac"
		new_box "m2-$next-$en-$ac"
		seed_install deb new || continue
		set_state "$en" "$ac"
		run new preremove.sh deconfigure in-favour other "$contract_version" removing olivares "$contract_prerelease"; r1=$last_rc
		if [[ "$next" == configure ]]; then
			run new postinstall.sh configure "$contract_prerelease"; r2=$last_rc; post_out=$last_out
		else
			run new postinstall.sh abort-deconfigure in-favour other "$contract_version" removing olivares "$contract_prerelease"; r2=$last_rc; post_out=$last_out
		fi
		m="$(mutations)"
		want=''
		want_state="$en/$ac"
		if [[ "$ac" == active && "$next" == configure ]]; then
			# r3 (read-r2 M2-1): configure consumes the record without a start and prints
			# the instruction; only abort-deconfigure restarts.
			want='systemctl stop olivares'
			want_state="$en/inactive"
		elif [[ "$ac" == active ]]; then
			want=$'systemctl stop olivares\nsystemctl start olivares'
		fi
		if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: exit codes $r1/$r2"
		elif [[ "$(state)" != "$want_state" ]]; then not_ok "$case_id: state $(state), want $want_state (calls: $(tr '\n' ';' <<<"$m"))"
		elif [[ "$m" != "$want" ]]; then not_ok "$case_id: service calls '$(tr '\n' ';' <<<"$m")', want '$(tr '\n' ';' <<<"$want")'"
		elif [[ -e "$box/run/olivares.pkg-pending" || -e "$box/run/olivares.pkg-deconfigured" ]]; then not_ok "$case_id: a pending condition or the deconfigure record was left"
		elif [[ "$want_state" != "$en/$ac" ]] && ! grep -Fq 'olivares was stopped when it was deconfigured; start it with: systemctl start olivares' "$post_out.stdout"; then
			not_ok "$case_id: the configure did not print the start instruction"
		elif [[ "$want_state" == "$en/$ac" && "$next" == configure ]] && grep -q 'stopped when it was deconfigured' "$post_out.stdout"; then
			not_ok "$case_id: an instruction was printed for a service that was not running"
		else ok "$case_id: enablement kept; $( [[ "$want_state" == "$en/$ac" ]] && echo 'state kept' || echo 'not restarted, instruction printed')"; fi
	done
done
case_id="m-2 appliance deb deconfigure, then abort-deconfigure enabled/active"
new_box m2-appliance
seed_install deb new || true
appliance
set_state enabled active
run new preremove.sh deconfigure in-favour other 1.0; r1=$last_rc
run new postinstall.sh abort-deconfigure in-favour other 1.0; r2=$last_rc
starts="$(grep -E '^systemctl (.* )?(enable|start|restart|try-restart)' "$box/calls" || true)"
if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: exit codes $r1/$r2"
elif [[ -n "$starts" || "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state $(state), starts '$(tr '\n' ';' <<<"$starts")' (want enabled/inactive, no start)"
elif [[ "$(pending_field condition)" != package_recovery_required || "$(pending_field prior)" != active-before-deconfigure ]]; then
	not_ok "$case_id: pending '$(pending_field condition)' prior '$(pending_field prior)', want package_recovery_required / active-before-deconfigure"
else ok "$case_id: no start on the appliance; pending package_recovery_required (active-before-deconfigure)"; fi

# --- 10. r2 m-3: postremove without evidence records format=unknown ------------------
for args in purge 1.0.0-r0; do
	case_id="m-3 postremove $args with no removal record and no stamp"
	new_box "m3-$args"
	run new postremove.sh "$args"
	rec="$(grep -o 'script=[a-z-]* .* format=[a-z]*' "$box/run/olivares.pkg-phases" 2>/dev/null | sed 's/ maintscript=[^ ]*//' || true)"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$rec" != "script=postremove format=unknown" ]]; then not_ok "$case_id: receipt '$rec', want format unknown"
	elif [[ -n "$(mutations)" ]] || grep -q '^systemctl' "$box/calls"; then not_ok "$case_id: acted without evidence"
	else ok "$case_id: receipt '$rec', no effect"; fi
done

# --- 11. r2 m-4: on the appliance the postinstall prints only the appliance notice ----
for fmt in deb apk; do
	case_id="m-4 appliance $fmt fresh install prints no start or enable instruction"
	new_box "m4-$fmt"
	ship "$fmt"
	appliance
	case "$fmt" in deb) run new postinstall.sh configure '' ;; apk) run new postinstall.sh 1.0.0-r0 ;; esac
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -E 'Start it|enable --now|rc-service olivares start|rc-update add' "$last_out.stdout" >/dev/null; then
		not_ok "$case_id: printed '$(grep -E 'Start it|enable --now|rc-service olivares start|rc-update add' "$last_out.stdout" | head -1)'"
	elif ! grep -Fq 'olivares-product-package-phase' "$last_out.stdout"; then not_ok "$case_id: the appliance notice is missing"
	else ok "$case_id: appliance notice only"; fi
done

# --- 12. r2 n-4: the other systemd enablement states ----------------------------------
# RPM old->new: the new %post records the state the old %preun will change.
for s in "static active systemctl start olivares" "enabled-runtime active systemctl start olivares" \
	"indirect active systemctl start olivares" "linked active systemctl start olivares" \
	"static inactive" "linked inactive"; do
	read -r en ac want_instr <<<"$s"
	case_id="n-4 old->new rpm $en/$ac"
	new_box "n4-rpm-$en-$ac"
	seed_install rpm old || continue
	set_state "$en" "$ac"
	run new postinstall.sh 2; r1=$last_rc
	run old preremove.sh 1; r2=$last_rc
	run old postremove.sh 1; r3=$last_rc
	want_cond=''
	[[ -n "$want_instr" ]] && want_cond=replaced-package-may-disable
	if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
	elif [[ "$(pending_field condition)" != "$want_cond" || "$(pending_field instruction)" != "$want_instr" ]]; then
		not_ok "$case_id: pending '$(pending_field condition)' / '$(pending_field instruction)', want '$want_cond' / '$want_instr'"
	else defect "$case_id: old %preun 'disable --now' measured ($en/$ac -> $(state)); recovery: ${want_instr:-none (nothing to restore)}"; fi
done
# DEB old->new: a static unit stays static after the old prerm, which still stopped it.
case_id="n-4 old->new deb static/active"
new_box n4-deb-static
seed_install deb old || true
set_state static active
run old preremove.sh upgrade 1.0; r1=$last_rc
run old postremove.sh upgrade 1.0; r2=$last_rc
run new postinstall.sh configure "$pre_contract_version"; r3=$last_rc
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$(pending_field condition)" != legacy-prerm-upgrade ]]; then not_ok "$case_id: pending '$(pending_field condition)', want legacy-prerm-upgrade (static/active -> $(state))"
else defect "$case_id: old prerm 'disable --now' measured (static/active -> $(state)); recovery: pending legacy-prerm-upgrade"; fi

# --- 13. r3 M2-1: the deconfigure record is honored only by abort-deconfigure -----------
# deconf_after CASE WANT_STATE: no start or enable after the deconfigure's stop, and the
# deconfigure record is gone.
deconf_after() {
	local starts
	starts="$(grep -E '^systemctl (.* )?(enable|start|restart|try-restart|reload-or-restart)' "$box/calls" || true)"
	if [[ -n "$starts" ]]; then not_ok "$1: the package started the service: $(tr '\n' ';' <<<"$starts")"
	elif [[ "$(state)" != "$2" ]]; then not_ok "$1: state $(state), want $2"
	elif [[ -e "$box/run/olivares.pkg-deconfigured" ]]; then not_ok "$1: the deconfigure record was left"
	else return 0; fi
	return 1
}
case_id="M2-1 deb deconfigure, then remove, then reinstall (configure $contract_prerelease)"
new_box m21-remove-reinstall
seed_install deb new || true
set_state enabled active
run new preremove.sh deconfigure in-favour other "$contract_version"; r1=$last_rc
run new preremove.sh remove; r2=$last_rc
unship
run new postremove.sh remove; r3=$last_rc
ship deb
run new postinstall.sh configure "$contract_prerelease"; r4=$last_rc; post_out=$last_out
if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3/$r4"
elif deconf_after "$case_id" disabled/inactive; then
	if grep -q 'stopped when it was deconfigured' "$post_out.stdout"; then not_ok "$case_id: the removal did not consume the record (the reinstall printed the deconfigure instruction)"
	else ok "$case_id: no start; the removal consumed the record"; fi
fi

case_id="M2-1 deb deconfigure, then remove and purge, then fresh install"
new_box m21-purge-fresh
seed_install deb new || true
set_state enabled active
run new preremove.sh deconfigure in-favour other 1.0; r1=$last_rc
run new preremove.sh remove; r2=$last_rc
unship
run new postremove.sh remove; r3=$last_rc
run new postremove.sh purge; r4=$last_rc
ship deb
run new postinstall.sh configure ''; r5=$last_rc
if [[ "$r1$r2$r3$r4$r5" != 00000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3/$r4/$r5"
elif deconf_after "$case_id" disabled/inactive; then ok "$case_id: no start on the fresh install"; fi

case_id="M2-1 deb deconfigure, then its files disappear (postrm disappear), then fresh install"
# The one Policy path where the postrm runs without prerm remove: it must consume the record.
new_box m21-disappear
seed_install deb new || true
set_state enabled active
run new preremove.sh deconfigure in-favour other 1.0; r1=$last_rc
unship
run new postremove.sh disappear other 1.0; r2=$last_rc
ship deb
run new postinstall.sh configure ''; r3=$last_rc; post_out=$last_out
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif deconf_after "$case_id" enabled/inactive; then
	if grep -q 'stopped when it was deconfigured' "$post_out.stdout"; then not_ok "$case_id: postrm disappear did not consume the record"
	else ok "$case_id: no start; postrm disappear consumed the record"; fi
fi

case_id="M2-1 appliance deb deconfigure, then configure enabled/active"
new_box m21-appliance-configure
seed_install deb new || true
appliance
set_state enabled active
run new preremove.sh deconfigure in-favour other "$contract_version"; r1=$last_rc
run new postinstall.sh configure "$contract_prerelease"; r2=$last_rc; post_out=$last_out
if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: exit codes $r1/$r2"
elif deconf_after "$case_id" enabled/inactive; then
	if [[ "$(pending_field condition)" != package_recovery_required || "$(pending_field prior)" != active-before-deconfigure ]]; then
		not_ok "$case_id: pending '$(pending_field condition)' prior '$(pending_field prior)', want package_recovery_required / active-before-deconfigure"
	elif grep -q 'systemctl start olivares' "$post_out.stdout"; then not_ok "$case_id: the appliance printed a start instruction"
	else ok "$case_id: no start; pending package_recovery_required"; fi
fi

# --- 14. r3 m2-3: a masked unit is never started from the deconfigure record ------------
case_id="m2-3 deb deconfigure, then abort-deconfigure masked/active (guard)"
new_box m23-masked
seed_install deb new || true
set_state masked active
run new preremove.sh deconfigure in-favour other 1.0; r1=$last_rc
run new postinstall.sh abort-deconfigure in-favour other 1.0; r2=$last_rc
m="$(mutations)"
if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: exit codes $r1/$r2"
elif [[ "$m" != 'systemctl stop olivares' || "$(state)" != masked/inactive ]]; then
	not_ok "$case_id: calls '$(tr '\n' ';' <<<"$m")', state $(state); want only the stop and masked/inactive"
else ok "$case_id: stopped, never started, still masked"; fi

# --- 15. r3 m2-1: the contract-marker test fails closed without a working find ---------
for how in failing missing; do
	case_id="m2-1 rpm downgrade to ccf7ea20 and back with find $how: the %post still warns"
	new_box "m21-find-$how"
	seed_install rpm new || continue
	set_state enabled active
	run old postinstall.sh 2; run new preremove.sh 1; run new postremove.sh 1
	if [[ "$how" == failing ]]; then
		printf '#!/bin/sh\nexit 127\n' >"$box/bin/find"
		chmod 0755 "$box/bin/find"
	else
		# Every system tool but find: the scripts' own PATH lookup must miss it.
		mkdir -p "$box/sys"
		for f in /usr/bin/* /bin/*; do
			b=${f##*/}
			[[ "$b" == find || -e "$box/sys/$b" ]] || ln -s "$f" "$box/sys/$b"
		done
		sys_path="$box/sys"
	fi
	run new postinstall.sh 2; r1=$last_rc; post_out=$last_out
	sys_path=
	run old preremove.sh 1; r2=$last_rc
	run old postremove.sh 1; r3=$last_rc
	if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3 $(tr '\n' ' ' <"$post_out.stderr")"
	elif [[ "$(pending_field condition)" != replaced-package-may-disable ]] || ! grep -q 'predates the upgrade contract' "$post_out.stdout"; then
		not_ok "$case_id: no pending record or warning — an unavailable find was read as 'honors the contract'"
	else defect "$case_id: old %preun 'disable --now' measured (enabled/active -> $(state)); recovery: pending replaced-package-may-disable"; fi
done

case_id="m2-1 rpm old->new with a contract marker link planted by the service account"
# A link at the marker path, to a file newer than the manifest, must not read as
# "the installed scripts honor the contract": the old %preun still disables.
new_box m21-marker-link
seed_install rpm old || true
set_state enabled active
# r4: the target forges a marker that matches the current manifest's inode and mtime,
# so only the link test can refuse it.
printf 'upgrade-dispatch-v1\nmanifest_ino=%s\nmanifest_mtime=%s\n' "$(stat -c %i "$box/var/lib/olivares/install-manifest.json")" \
	"$(stat -c %y "$box/var/lib/olivares/install-manifest.json" | tr ' ' '_')" >"$box/fresh"
# r3b: planted where the postinst reads it, the root-owned /var/lib/olivares-package
# (as if that directory had been compromised), and at the r3 location in the data directory.
mkdir -p "$box/var/lib/olivares-package"
rm -f "$box/var/lib/olivares-package/scripts-contract"
ln -s "$box/fresh" "$box/var/lib/olivares-package/scripts-contract"
ln -s "$box/fresh" "$box/var/lib/olivares/.package-scripts-contract"
run new postinstall.sh 2; r1=$last_rc; post_out=$last_out
run old preremove.sh 1; r2=$last_rc
run old postremove.sh 1; r3=$last_rc
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$(pending_field condition)" != replaced-package-may-disable ]] || ! grep -q 'predates the upgrade contract' "$post_out.stdout"; then
	not_ok "$case_id: no pending record or warning — a linked marker was read as 'honors the contract'"
else defect "$case_id: old %preun 'disable --now' measured (enabled/active -> $(state)); recovery: pending replaced-package-may-disable"; fi

# --- 16. r3 m2-2: root never writes through a link planted in /var/lib/olivares ---------
for target in install-manifest.json .package-scripts-contract; do
	case_id="m2-2 deb postinst with a symlink planted at /var/lib/olivares/$target"
	new_box "m22-$target"
	seed_install deb new || continue
	printf 'victim\n' >"$box/victim"
	chmod 0600 "$box/victim"
	rm -f "$box/var/lib/olivares/$target"
	ln -s "$box/victim" "$box/var/lib/olivares/$target"
	run new postinstall.sh configure "$contract_prerelease"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(cat "$box/victim")" != victim || "$(stat -c '%a' "$box/victim")" != 600 ]]; then
		not_ok "$case_id: the link target was rewritten or re-moded: '$(head -c 40 "$box/victim" | tr '\n' ' ')' mode $(stat -c '%a' "$box/victim")"
	elif [[ "$target" == install-manifest.json ]] && [[ -L "$box/var/lib/olivares/$target" || ! -f "$box/var/lib/olivares/$target" ]]; then
		not_ok "$case_id: $target is not a regular file after the postinst"
	elif [[ "$target" != install-manifest.json ]] && [[ -L "$box/var/lib/olivares-package/scripts-contract" || ! -f "$box/var/lib/olivares-package/scripts-contract" ]]; then
		# r3b: the marker lives in the root-owned /var/lib/olivares-package.
		not_ok "$case_id: no regular marker in /var/lib/olivares-package"
	else ok "$case_id: the link target untouched; $( [[ "$target" == install-manifest.json ]] && echo 'the link was replaced' || echo 'the marker is in the root-owned directory')"; fi
done

# --- 17. r3 Root N-10: a failed dpkg-query leaves old= empty and is never read as legacy -
case_id="N-10 deb prerm upgrade with dpkg-query failing, then configure $contract_prerelease"
new_box n10-query-fails
seed_install deb new || true
set_state disabled inactive
rm -f "$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"; r1=$last_rc
rec_old="$(grep -x 'old=.*' "$box/run/olivares.pkg-upgrade-state" 2>/dev/null || echo 'no record')"
run new postremove.sh upgrade "$contract_version"; r2=$last_rc
run new postinstall.sh configure "$contract_prerelease"; r3=$last_rc; post_out=$last_out
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$rec_old" != 'old=unknown' ]]; then
	# r4: the v1 schema spells N-10's empty value "unknown"; it never matches.
	not_ok "$case_id: the prerm recorded '$rec_old', want old=unknown when the query fails"
elif clean_after "$case_id" "$post_out"; then ok "$case_id: old= empty; nothing reported"; fi

# --- 18. r3b m2-2: custody of the manifest and the marker (owner's protocol) -------------
# The manifest keeps its final name <data-dir>/install-manifest.json; the marker lives in
# the root-owned /var/lib/olivares-package. Planted objects are placed by one-shot hooks in
# the observing shadows: "window" fires when root removes the name (the r3 create) or just
# before root renames onto it (the r3b protocol); "after" fires after root put the file in
# place (after the rename, or on the r3 chown of the final name).
M=var/lib/olivares/install-manifest.json
K=var/lib/olivares/.package-scripts-contract
KNEW=var/lib/olivares-package/scripts-contract
# plant_hook KIND NAME COMMAND: a one-shot hook that runs COMMAND with $1 = the path.
plant_hook() { printf '%s\n' "$3" >"$box/hooks/$1-$2"; }
# custody_ok CASE: the manifest is a regular file carrying the v2 schema, the marker the
# postinst reads next time is a regular file in the root-owned directory, rc 0.
custody_ok() {
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$1: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr" | cut -c1-160)"
	elif [[ -L "$box/$M" || ! -f "$box/$M" ]] || ! grep -q 'olivares.ai/local-install/v2' "$box/$M"; then
		not_ok "$1: install-manifest.json is not a regular file with the manifest"
	elif [[ -L "$box/$KNEW" || ! -f "$box/$KNEW" ]]; then not_ok "$1: no regular marker in /var/lib/olivares-package"
	else return 0; fi
	return 1
}
victim_ok() { [[ "$(cat "$box/victim")" == victim && "$(stat -c '%a' "$box/victim")" == 600 ]]; }
# refused_as CASE NAME: a named refusal with its receipt, and nothing written into the
# data directory under the manifest name by this run.
refused_as() {
	if [[ "$last_rc" -eq 0 ]]; then not_ok "$1: rc=0, want refused: $2"
	elif ! grep -Fq "refused: $2" "$last_out.stderr"; then not_ok "$1: stderr lacks 'refused: $2': $(tr '\n' ' ' <"$last_out.stderr" | cut -c1-160)"
	elif ! grep -Eq " result=refused:$2 " "$box/run/olivares.pkg-phases" 2>/dev/null; then not_ok "$1: no 'refused:$2' receipt"
	else return 0; fi
	return 1
}
for name in install-manifest.json .package-scripts-contract; do
	for kind in fifo device regular; do
		case_id="m2-2 $name: a $kind link planted at the name in the window before root's final operation"
		new_box "m22b-$kind-$name"
		ship deb
		printf 'victim\n' >"$box/victim"; chmod 0600 "$box/victim"
		case "$kind" in
		fifo) mkfifo "$box/fifo"; tgt="$box/fifo"; ( timeout 4 cat "$box/fifo" >"$box/captured" 2>/dev/null ) & reader=$! ;;
		device) tgt=/dev/null ;;
		regular) tgt="$box/victim" ;;
		esac
		# A FIFO is planted only in the window: a FIFO there from the start would block any
		# script that reads the name (the next cell covers that separately).
		[[ "$kind" == fifo ]] || ln -s "$tgt" "$box/var/lib/olivares/$name"
		plant_hook window "$name" "/usr/bin/rm -f \"\$1\"; ln -s '$tgt' \"\$1\""
		run new postinstall.sh configure ''
		if [[ "$kind" == fifo ]]; then wait "$reader" 2>/dev/null || true; fi
		if [[ "$kind" == fifo && -s "$box/captured" ]]; then not_ok "$case_id: root wrote $(wc -c <"$box/captured") bytes through the FIFO link"
		elif ! victim_ok; then not_ok "$case_id: the victim was rewritten or re-moded"
		elif custody_ok "$case_id"; then ok "$case_id: nothing written through it; manifest renamed into place, marker in the root-owned directory"; fi
	done
done
case_id="m2-2 install-manifest.json: a FIFO at the name does not block the postinst"
# A reader opening the FIFO blocks until a writer comes; the unblocker opens it for writing
# after 5 s. A postinst that never reads through the name finishes before that.
new_box m22b-fifo-name
ship deb
mkfifo "$box/$M"
# Every reader is released while the name is still a FIFO; once root replaced it, the
# unblocker stops. It is killed at the end in case it waits on a FIFO nobody reads.
( sleep 5; while [ -p "$box/$M" ]; do exec 3>"$box/$M"; exec 3>&-; done ) & unblock=$!
start=$SECONDS
run_timeout=30
run new postinstall.sh configure ''
run_timeout=
took=$((SECONDS - start))
kill "$unblock" 2>/dev/null || true; wait "$unblock" 2>/dev/null || true
if [[ "$took" -ge 5 ]]; then not_ok "$case_id: the postinst waited ${took}s on the FIFO (it read through the name)"
elif custody_ok "$case_id"; then ok "$case_id: finished in ${took}s; the FIFO was replaced by the rename"; fi
case_id="m2-2 install-manifest.json: a directory at the destination refuses by name"
new_box m22b-dir-static
ship deb
mkdir -p "$box/$M"
run new postinstall.sh configure ''
if refused_as "$case_id" manifest-destination-not-replaceable; then
	if ! grep -Fq 'move it aside' "$last_out.stderr"; then not_ok "$case_id: the refusal does not give the instruction"
	elif [[ ! -d "$box/$M" ]] || [[ -n "$(ls -A "$box/$M")" ]]; then not_ok "$case_id: the directory was changed"
	else ok "$case_id: refused by name, with the instruction; the directory untouched"; fi
fi
case_id="m2-2 install-manifest.json: a directory planted in the window refuses by name"
new_box m22b-dir-window
ship deb
plant_hook window install-manifest.json '/usr/bin/rm -f "$1"; mkdir "$1"'
run new postinstall.sh configure ''
if refused_as "$case_id" manifest-rename-failed; then
	if [[ -n "$(ls -A "$box/$M" 2>/dev/null)" ]]; then not_ok "$case_id: a file was moved into the planted directory"
	else ok "$case_id: refused by name; nothing moved into the directory"; fi
fi
case_id="m2-2 .package-scripts-contract: a directory at the old marker name no longer blocks the postinst"
new_box m22b-dir-marker
ship deb
mkdir -p "$box/$K"
run new postinstall.sh configure ''
if custody_ok "$case_id"; then ok "$case_id: postinst completes; the old name is untouched"; fi
case_id="m2-2 install-manifest.json: a hard link swapped in after root put the file in place"
new_box m22b-hardlink-after
ship deb
printf 'victim\n' >"$box/victim"; chmod 0600 "$box/victim"
plant_hook after install-manifest.json "/usr/bin/rm -f \"\$1\"; ln '$box/victim' \"\$1\""
run new postinstall.sh configure ''
late="$(awk '/^hook after .*install-manifest.json$/{f=1; next} f' "$box/calls" | grep -E "^(chown|chmod|rm|mv) .*$box/$M\$" || true)"
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif ! grep -q '^hook after ' "$box/calls"; then not_ok "$case_id: root never put the manifest in place by a rename or chown the hook could observe"
elif [[ -n "$late" ]]; then not_ok "$case_id: root operated on the manifest name after placing it: $(tr '\n' ';' <<<"$late")"
elif ! victim_ok; then not_ok "$case_id: the victim was changed"
else ok "$case_id: no root path operation on the name after the rename; the victim untouched"; fi
# The label of the placed manifest, with no policy package in the transaction: only this script runs, so nothing
# relabels the data directory after it. The stage is labeled before the rename, never the name in the data directory.
package_contract_names_manifest() {
	grep -qx "manifest_ino=$(stat -c %i "$box/$M")" "$box/var/lib/olivares-package/scripts-contract" &&
		grep -qx "manifest_mtime=$(stat -c %y "$box/$M" | tr ' ' '_')" "$box/var/lib/olivares-package/scripts-contract"
}
manifest_label() { cat "$box/state/label-$(stat -c %i "$box/$M")" 2>/dev/null || echo "the staging directory's"; }
policy_label=system_u:object_r:olivares_var_lib_t:s0
for how in 'deb configure' 'deb configure 1.0' 'rpm 1' 'rpm 2'; do
	case_id="SELinux label of the placed manifest: $how, the policy package not in the transaction"
	new_box "manifest-label-${how// /-}"
	case "$how" in *' 1.0'|*' 2') seed_install "${how%% *}" new || continue ;; *) ship "${how%% *}" ;; esac
	rm -f "$box"/state/label-*
	# shellcheck disable=SC2086
	run new postinstall.sh ${how#* }
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc $(tail -1 "$last_out.stderr" 2>/dev/null)"
	elif [[ "$(manifest_label)" != "$policy_label" ]]; then not_ok "$case_id: the manifest has $(manifest_label) label, want $policy_label"
	elif grep -qE "^(chcon|restorecon) .*$box/$M\$" "$box/calls"; then not_ok "$case_id: root relabeled the name in the data directory"
	elif ! package_contract_names_manifest; then not_ok "$case_id: the contract marker does not name the placed manifest"
	else ok "$case_id: $policy_label, given before the rename"; fi
done
for fails in matchpathcon chcon; do
	case_id="SELinux label of the placed manifest: a failing $fails is reported and the package step completes"
	new_box "manifest-label-$fails-fails"
	seed_install rpm new || continue
	: >"$box/state/$fails-fails"
	run new postinstall.sh 2
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc, want 0"
	elif [[ ! -f "$box/$M" ]]; then not_ok "$case_id: no manifest in place"
	elif ! grep -qF "could not give $box/$M its SELinux label" "$last_out.stderr"; then not_ok "$case_id: nothing on stderr names the manifest"
	else ok "$case_id: rc=0, the manifest named on stderr"; fi
done
case_id="SELinux label of the placed manifest: a host with SELinux disabled labels nothing and warns of nothing"
new_box manifest-label-disabled
if seed_install rpm new; then
	: >"$box/state/selinux-disabled"
	run new postinstall.sh 2
	if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -qE '^(matchpathcon|chcon) ' "$box/calls"; then not_ok "$case_id: a label was looked up or set"
	elif grep -q 'SELinux label' "$last_out.stderr"; then not_ok "$case_id: warned about a label"
	else ok "$case_id"; fi
fi
case_id="m2-2 install-manifest.json: the data directory on its own filesystem gets the manifest from the product's placement helper"
# The appliance: /var/lib/olivares is its own volume, so root's staging cannot be renamed into it (the regression, measured:
# 'refused: manifest-staging-cross-filesystem' on every install, upgrade and edition swap). The product's helper writes
# and renames inside the data directory, and the upgrade marker records what it placed.
new_box m22b-cross-fs
ship deb
: >"$box/state/stage-other-fs"
run new postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tail -1 "$last_out.stderr" 2>/dev/null)"
elif ! grep -q "^olivares __place-install-manifest " "$box/calls"; then not_ok "$case_id: the placement helper was not called"
elif [[ ! -f "$box/$M" ]] || ! grep -q '"manifest": ".*/var/lib/olivares/install-manifest.json"' "$box/$M"; then not_ok "$case_id: no manifest in place"
elif grep -qE "^mv .*install-manifest.json.new .*$M\$" "$box/calls"; then not_ok "$case_id: root renamed the stage across filesystems"
elif [[ "$(sed -n 's/^manifest_ino=//p' "$box/var/lib/olivares-package/scripts-contract")" != "$(stat -c %i "$box/$M")" ]]; then not_ok "$case_id: the upgrade marker does not name the placed manifest's inode"
else ok "$case_id: placed by the helper; the marker names it"; fi
case_id="m2-2 install-manifest.json: a refusing placement helper refuses the package step by name"
new_box m22b-cross-fs-refused
ship deb
: >"$box/state/stage-other-fs"
: >"$box/state/place-refused"
run new postinstall.sh configure ''
if refused_as "$case_id" manifest-placement-failed; then
	if [[ -e "$box/$M" ]]; then not_ok "$case_id: a manifest was put in place anyway"
	else ok "$case_id: refused by name; nothing in place"; fi
fi
case_id="m2-2 install-manifest.json: a placement helper that prints more than its one line refuses by name"
new_box m22b-cross-fs-extra
ship deb
: >"$box/state/stage-other-fs"
: >"$box/state/place-extra-line"
run new postinstall.sh configure ''
if refused_as "$case_id" manifest-placement-failed; then
	if grep -q 'notice' "$box/var/lib/olivares-package/scripts-contract" 2>/dev/null; then not_ok "$case_id: the extra line reached the upgrade marker"
	else ok "$case_id: refused by name; the marker not rewritten"; fi
fi
case_id="m2-2 install-manifest.json: an mv without -T refuses by name"
new_box m22b-no-T
ship deb
: >"$box/state/mv-without-T"
run new postinstall.sh configure ''
if refused_as "$case_id" manifest-rename-unsupported; then
	if [[ -e "$box/$M" ]]; then not_ok "$case_id: a manifest was put in place anyway"
	else ok "$case_id: refused by name before any rename"; fi
fi
for how in link writable file parent; do
	case_id="m2-2 an unsafe /var/lib/olivares-package ($how) refuses by name"
	new_box "m22b-state-$how"
	ship deb
	case "$how" in
	link) mkdir -p "$box/elsewhere"; ln -s "$box/elsewhere" "$box/var/lib/olivares-package" ;;
	writable) mkdir -p "$box/var/lib/olivares-package"; chmod 0777 "$box/var/lib/olivares-package" ;;
	file) : >"$box/var/lib/olivares-package" ;;
	parent) chmod 0777 "$box/var/lib" ;;   # a parent the service account could write
	esac
	run new postinstall.sh configure ''
	if refused_as "$case_id" marker-directory-unsafe; then
		if [[ -e "$box/$M" || -n "$(ls -A "$box/elsewhere" 2>/dev/null)" ]]; then not_ok "$case_id: something was written anyway"
		else ok "$case_id: refused by name before any write"; fi
	fi
done

# --- 19. r4: the m-5 record schema v1 and the read-r3b decisions ------------------------
# Every line and record the shipped scripts write is parsed by the fixture's checker
# (scripts/fixtures/package-upgrade/records-v1), in --grammar mode (boot=unknown allowed).
P=run/olivares.pkg-phases
host_boot="$(cat /proc/sys/kernel/random/boot_id)"
v1ok() { python3 "$checker" --grammar "$@" 2>"$box/v1check.err"; }
fieldof() { sed -n "s/.* $1=\\([^ ]*\\).*/\\1/p" <<<"$2"; }
# lineof SCRIPT: the last pkg-phases line of that script.
lineof() { { grep " script=$1 " "$box/$P" 2>/dev/null || true; } | tail -1; }
want_fields() { # CASE LINE KEY=VALUE...: each field equals its value
	local id=$1 l=$2 kv k v
	shift 2
	for kv in "$@"; do
		k=${kv%%=*} v=${kv#*=}
		if [[ "$(fieldof "$k" "$l")" != "$v" ]]; then not_ok "$id: $k=$(fieldof "$k" "$l"), want $v (line: ${l:0:160})"; return 1; fi
	done
	return 0
}
victim_fresh() { printf 'victim\n' >"$box/victim"; chmod 0600 "$box/victim"; }
v1_record() { # NAME BOOT OWN-LINES...: a v1 record with the common fields
	local name=$1 b=$2
	shift 2
	printf 'schema=olivares.pkg-%s/v1\nboot=%s\npid=4242\npid_start=1\nppid=4200\nppid_start=1\nbatch=none\nmaintscript=prerm\nformat=deb\nold=unknown\nnew=unknown\ncontract=upgrade-dispatch-v1\n' "$name" "$b"
	printf '%s\n' "$@"
}

case_id="r4 d1: under <data-dir> root does only the one mv -T (a link planted at install-manifest.json.new) (guard)"
new_box r4-d1
ship deb
victim_fresh
ln -s "$box/victim" "$box/var/lib/olivares/install-manifest.json.new"
run new postinstall.sh configure ''
under="$(grep -E "^(rm|chown|chmod) .*$box/var/lib/olivares/" "$box/calls" || true)"
mvs="$(grep -E "^mv .*$box/var/lib/olivares/" "$box/calls" || true)"
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif ! victim_ok; then not_ok "$case_id: the victim behind install-manifest.json.new was written or re-moded"
elif [[ -n "$under" ]]; then not_ok "$case_id: root path operations under the data directory: $(tr '\n' ';' <<<"$under" | sed "s|$box||g")"
elif [[ "$(grep -c . <<<"$mvs")" -ne 1 || "$mvs" != "mv -T "*"$box/$M" ]]; then not_ok "$case_id: want exactly one mv -T onto the final name, got: $(tr '\n' ';' <<<"$mvs" | sed "s|$box||g")"
else ok "$case_id: one mv -T; nothing else under the data directory; the planted link untouched"; fi

# The migration read of an older package's manifest: install-state absent.
grep_shim() {
	cat >"$box/bin/grep" <<'STUB'
#!/bin/sh
for a in "$@"; do case "$a" in */var/lib/olivares/install-manifest.json)
  printf 'grep %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
  if [ -f "$OLIVARES_TEST_BOX/state/fifo-before-grep" ]; then
    /usr/bin/rm -f "$OLIVARES_TEST_BOX/state/fifo-before-grep" "$a"; mkfifo "$a"
  fi ;;
esac; done
exec /usr/bin/grep "$@"
STUB
	/usr/bin/chmod 0755 "$box/bin/grep"
}
case_id="r4 d2 (J7): a FIFO swapped in before the migration read finishes within the bound"
new_box r4-j7
seed_install deb old || true
grep_shim
: >"$box/state/fifo-before-grep"
start=$SECONDS
run_timeout=30
run new postinstall.sh configure "$pre_contract_version"
run_timeout=
took=$((SECONDS - start))
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc after ${took}s (124: killed while blocked on the read)"
elif [[ "$took" -ge 10 ]]; then not_ok "$case_id: took ${took}s"
elif ! grep -q ' result=old-manifest-unread ' "$box/$P"; then not_ok "$case_id: no old-manifest-unread receipt"
elif ! grep -q '"user_created": false' "$box/$M" || ! grep -q '"group_created": false' "$box/$M"; then not_ok "$case_id: the values are not both false"
else ok "$case_id: finished in ${took}s; old-manifest-unread; both values false"; fi

case_id="r4 d2: group_created and user_created come from the root-owned install-state"
new_box r4-install-state
ship deb
mkdir -p "$box/var/lib/olivares-package"
v1_record install-state "$host_boot" group_created=true user_created=true >"$box/var/lib/olivares-package/install-state"
printf '{"user_created": false, "group_created": false}\n' >"$box/$M"
grep_shim
run new postinstall.sh configure "$contract_prerelease"
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif grep -q "^grep .*$box/$M" "$box/calls"; then not_ok "$case_id: the service-owned manifest was read although install-state exists"
elif ! grep -q '"user_created": true' "$box/$M" || ! grep -q '"group_created": true' "$box/$M"; then not_ok "$case_id: the manifest does not carry install-state's values"
elif ! v1ok "$box/var/lib/olivares-package/install-state"; then not_ok "$case_id: install-state is not a v1 record: $(cat "$box/v1check.err")"
else ok "$case_id: values from install-state; the manifest never read"; fi

case_id="r4 d3 (J8): a backdated copy of the manifest after a downgrade is not a fresh marker"
new_box r4-j8
seed_install rpm new || true
set_state enabled active
run old postinstall.sh 2; run new preremove.sh 1; run new postremove.sh 1
cp -p "$box/$M" "$box/m.copy"; /usr/bin/rm -f "$box/$M"; cp "$box/m.copy" "$box/$M"; touch -d '2000-01-01' "$box/$M"
run new postinstall.sh 2; r1=$last_rc; post_out=$last_out
run old preremove.sh 1; r2=$last_rc
run old postremove.sh 1; r3=$last_rc
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$(pending_field condition)" != replaced-package-may-disable ]] || ! grep -q 'predates the upgrade contract' "$post_out.stdout"; then
	not_ok "$case_id: no pending record or warning — the backdated copy read as 'honors the contract'"
else defect "$case_id: old %preun 'disable --now' measured (enabled/active -> $(state)); recovery: pending replaced-package-may-disable"; fi

case_id="r4 d3 (J8b): a copy of the placed manifest with its exact mtime (new inode) is not a fresh marker"
# Only the inode tells this copy from the file root placed: the mtime is the recorded one.
new_box r4-j8b
seed_install rpm new || true
set_state enabled active
cp -p "$box/$M" "$box/m.copy"; /usr/bin/rm -f "$box/$M"; /usr/bin/mv "$box/m.copy" "$box/$M"
run new postinstall.sh 2; r1=$last_rc; post_out=$last_out
wrote="$(pending_field condition)"
run new preremove.sh 1; r2=$last_rc
run new postremove.sh 1; r3=$last_rc
if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3"
elif [[ "$wrote" != replaced-package-may-disable ]] || ! grep -q 'predates the upgrade contract' "$post_out.stdout"; then
	not_ok "$case_id: the %post read the copy as 'honors the contract' (pending '$wrote')"
elif [[ -e "$box/run/olivares.pkg-pending" || "$(state)" != enabled/active ]]; then not_ok "$case_id: the current %preun did not withdraw the record, or the state changed ($(state))"
else ok "$case_id: recorded and warned, then withdrawn by the current %preun; state kept"; fi

for fmt in deb rpm apk; do
	case_id="r4 d4 $fmt: /var/lib/olivares-package survives the upgrade and goes with the final removal"
	new_box "r4-d4-$fmt"
	seed_install "$fmt" new || continue
	case "$fmt" in
	deb) run new preremove.sh upgrade 2.0.0; run new postremove.sh upgrade 2.0.0; run new postinstall.sh configure 1.0.0 ;;
	rpm) run new postinstall.sh 2; run new preremove.sh 1; run new postremove.sh 1 ;;
	apk) run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0; run new postinstall.sh 2.0.0-r0 1.0.0-r0 ;;
	esac
	kept=no; [[ -d "$box/var/lib/olivares-package" ]] && kept=yes
	case "$fmt" in
	deb) run new preremove.sh remove; unship; run new postremove.sh remove
		[[ -d "$box/var/lib/olivares-package" ]] || kept=removed-by-remove
		run new postremove.sh purge ;;
	rpm) run new preremove.sh 0; unship; run new postremove.sh 0 ;;
	apk) run new preremove.sh 1.0.0-r0; unship; run new postremove.sh 1.0.0-r0 ;;
	esac
	if [[ "$kept" != yes ]]; then not_ok "$case_id: after the upgrade (and, for deb, remove before purge): $kept"
	elif [[ -e "$box/var/lib/olivares-package" ]]; then not_ok "$case_id: still there after the final removal: $(ls -A "$box/var/lib/olivares-package" | tr '\n' ' ')"
	elif [[ ! -d "$box/var/lib/olivares" ]]; then not_ok "$case_id: the product data directory was removed"
	else ok "$case_id: kept on upgrade$([[ $fmt == deb ]] && echo ' and remove'); removed on the final removal; data kept"; fi
done

case_id="r4 d5 (F2): a failed marker write refuses by name"
new_box r4-f2
ship deb
mkdir -p "$box/var/lib/olivares-package/scripts-contract"
run new postinstall.sh configure ''
if refused_as "$case_id" marker-write-failed; then ok "$case_id: refused marker-write-failed with its receipt"; fi
case_id="r4 d5 (F3): a failed chown of the staged manifest refuses by name"
new_box r4-f3
ship deb
: >"$box/state/chown-fails-staged"
run new postinstall.sh configure ''
if refused_as "$case_id" manifest-staging-failed; then
	if [[ -e "$box/$M" ]]; then not_ok "$case_id: the manifest was put in place without its group"
	else ok "$case_id: refused manifest-staging-failed; nothing renamed"; fi
fi

case_id="r4 v1: every pkg-phases line is the v1 line in its fixed key order"
new_box r4-lines
seed_install deb new || true
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"; run new postremove.sh upgrade "$contract_version"; run new postinstall.sh configure "$contract_prerelease"
run new postinstall.sh frobnicate
n_lines=$(grep -c . "$box/$P" || true)
if [[ "$n_lines" -lt 4 ]]; then not_ok "$case_id: $n_lines lines"
elif ! v1ok "$box/$P"; then not_ok "$case_id: $(head -3 "$box/v1check.err" | tr '\n' ' ')"
else ok "$case_id: $n_lines lines, all v1"; fi

case_id="r4 v1: every key=value record begins with schema= and carries the common fields"
new_box r4-records
seed_install deb new || true
set_state enabled active
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"
cp "$box/run/olivares.pkg-upgrade-state" "$box/rec.upgrade-state" 2>/dev/null || : >"$box/rec.upgrade-state"
run new preremove.sh deconfigure in-favour other "$contract_version"
cp "$box/run/olivares.pkg-deconfigured" "$box/rec.deconfigured" 2>/dev/null || : >"$box/rec.deconfigured"
appliance
run new postinstall.sh configure "$contract_prerelease"
cp "$box/run/olivares.pkg-pending" "$box/rec.pending" 2>/dev/null || : >"$box/rec.pending"
cp "$box/var/lib/olivares-package/install-state" "$box/rec.install-state" 2>/dev/null || : >"$box/rec.install-state"
if ! v1ok "$box"/rec.*; then not_ok "$case_id: $(tr '\n' ' ' <"$box/v1check.err" | sed "s|$box||g" | cut -c1-240)"
else ok "$case_id: upgrade-state, deconfigured, pending and install-state are v1 records"; fi

case_id="r4 v1: ppid_start is field 22 counted after the last ')' of a parent named 'sh) (x'"
new_box r4-pidstart
ship deb
mkdir -p "$box/weird"
cp "$(readlink -f "$(command -v sh)")" "$box/weird/sh) (x"
cat >"$box/weird/runner" <<'STUB'
#!/bin/sh
exec "$(dirname "$0")/sh) (x" -c 'cat /proc/$$/stat >"$OLIVARES_TEST_BOX/parent.stat"; sh "$@"; exit $?' runner "$@"
STUB
chmod 0755 "$box/weird/runner"
run_sh="$box/weird/runner"
run new postinstall.sh configure ''
run_sh=
want_ppid_start="$(python3 -c 'import sys; s=open(sys.argv[1]).read(); print(s[s.rindex(")")+1:].split()[19])' "$box/parent.stat" 2>/dev/null || echo none)"
l="$(lineof postinstall)"
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif ! grep -q ') (x)' "$box/parent.stat" 2>/dev/null; then not_ok "$case_id: the parent's comm is not 'sh) (x'"
elif want_fields "$case_id" "$l" "ppid_start=$want_ppid_start"; then
	if [[ "$(fieldof pid_start "$l")" != [0-9]* ]]; then not_ok "$case_id: pid_start=$(fieldof pid_start "$l")"
	else ok "$case_id: ppid_start=$want_ppid_start; pid_start=$(fieldof pid_start "$l")"; fi
fi

case_id="r4 v1: an unreadable /proc gives pid_start, ppid_start and boot unknown"
new_box r4-noproc
ship deb
/usr/bin/rm -f "$box/proc"; mkdir "$box/proc"
run new postinstall.sh configure ''
l="$(lineof postinstall)"
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif want_fields "$case_id" "$l" pid_start=unknown ppid_start=unknown boot=unknown; then
	if ! v1ok "$box/$P"; then not_ok "$case_id: $(cat "$box/v1check.err")"; else ok "$case_id: unknown, and still a v1 line"; fi
fi

case_id="r4 v1: format, old and new come only from their listed sources"
new_box r4-versions
seed_install deb new || true
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"
l1="$(lineof preremove)"
run new postinstall.sh configure "$contract_prerelease"
l2="$(lineof postinstall)"
run new postinstall.sh configure "${contract_prerelease}-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
l3="$(lineof postinstall)"
new_box r4-versions-apk
seed_install apk new || true
run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0
l4="$(lineof apk-preupgrade)"
run new postinstall.sh 2.0.0-r0 1.0.0-r0
l5="$(lineof postinstall)"
new_box r4-versions-rpm
seed_install rpm new || true
run new postinstall.sh 2
l6="$(lineof postinstall)"
if want_fields "$case_id (deb prerm upgrade)" "$l1" "format=deb" "old=$contract_prerelease" "new=$contract_version" &&
	want_fields "$case_id (deb postinst configure)" "$l2" "format=deb" "old=$contract_prerelease" new=unknown &&
	want_fields "$case_id (a 44-character version)" "$l3" old=unknown &&
	want_fields "$case_id (apk pre-upgrade)" "$l4" format=apk new=2.0.0-r0 old=1.0.0-r0 &&
	want_fields "$case_id (apk post-upgrade)" "$l5" format=apk new=2.0.0-r0 old=1.0.0-r0 &&
	want_fields "$case_id (rpm %post)" "$l6" format=rpm old=unknown new=unknown; then
	ok "$case_id: deb prerm/postinst, apk pre/post-upgrade, rpm and an over-long version"
fi

case_id="r4 v1: stopped and prior on each stop line"
new_box r4-stop-a; seed_install deb new || true; set_state enabled active
run new preremove.sh deconfigure in-favour other 1.0; la="$(lineof preremove)"
new_box r4-stop-b; seed_install deb new || true; set_state enabled inactive
run new preremove.sh deconfigure in-favour other 1.0; lb="$(lineof preremove)"
new_box r4-stop-c; seed_install deb new || true; set_state enabled activating
run new preremove.sh deconfigure in-favour other 1.0; lc="$(lineof preremove)"
new_box r4-stop-d; seed_install deb new || true; set_state enabled active
run new preremove.sh remove; ld="$(lineof preremove)"
new_box r4-stop-e; seed_install apk new || true; set_state disabled active
run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0; le="$(lineof apk-preupgrade)"
new_box r4-stop-f; seed_install apk new || true; set_state disabled inactive
run new apk-preupgrade.sh 2.0.0-r0 1.0.0-r0; lf="$(lineof apk-preupgrade)"
run new postinstall.sh 2.0.0-r0 1.0.0-r0; lg="$(lineof postinstall)"
if want_fields "$case_id (deconfigure active)" "$la" stopped=yes prior=active &&
	want_fields "$case_id (deconfigure inactive)" "$lb" stopped=no prior=inactive &&
	want_fields "$case_id (deconfigure activating)" "$lc" stopped=no prior=unknown &&
	want_fields "$case_id (prerm remove active)" "$ld" stopped=yes prior=active &&
	want_fields "$case_id (apk stop active)" "$le" stopped=yes prior=active &&
	want_fields "$case_id (apk inactive)" "$lf" stopped=no prior=inactive &&
	want_fields "$case_id (postinstall)" "$lg" stopped=n/a prior=n/a; then
	ok "$case_id: yes/no with active, inactive, unknown; n/a where nothing stops"
fi

hexid=0123456789abcdef0123456789abcdef
for how in valid link malformed absent off; do
	case_id="r4 v1: batch= with the bridge's file $how"
	new_box "r4-batch-$how"
	ship deb
	[[ "$how" == off ]] || appliance
	mkdir -p "$box/run/olivares-bridge"
	case "$how" in
	valid | off) printf 'v1 %s 7\n' "$hexid" >"$box/run/olivares-bridge/batch" ;;
	link) printf 'v1 %s 7\n' "$hexid" >"$box/elsewhere-batch"; ln -s "$box/elsewhere-batch" "$box/run/olivares-bridge/batch" ;;
	malformed) printf 'v1 %s 07\n' "$hexid" >"$box/run/olivares-bridge/batch" ;;
	esac
	run new postinstall.sh configure ''
	case "$how" in valid) want="$hexid.7" ;; off) want=none ;; *) want=absent ;; esac
	if want_fields "$case_id" "$(lineof postinstall)" "batch=$want"; then ok "$case_id: batch=$want"; fi
done

case_id="r4 v1: maintscript= from DPKG_MAINTSCRIPT_NAME on deb, n/a on rpm and apk"
new_box r4-maint; ship deb
run_env=DPKG_MAINTSCRIPT_NAME=postinst; run new postinstall.sh configure ''; m1="$(lineof postinstall)"
run_env=DPKG_MAINTSCRIPT_NAME=bogus; run new postinstall.sh configure ''; m2="$(lineof postinstall)"
new_box r4-maint-rpm; ship rpm
run_env=DPKG_MAINTSCRIPT_NAME=postinst; run new postinstall.sh 1; m3="$(lineof postinstall)"
new_box r4-maint-apk; ship apk
run new postinstall.sh 1.0.0-r0; m4="$(lineof postinstall)"
run_env=
if want_fields "$case_id (deb postinst)" "$m1" maintscript=postinst &&
	want_fields "$case_id (deb bogus)" "$m2" maintscript=unknown &&
	want_fields "$case_id (rpm)" "$m3" maintscript=n/a &&
	want_fields "$case_id (apk)" "$m4" maintscript=n/a; then ok "$case_id"; fi

refuse 'triggered is an unknown action (r4)' systemd postinstall.sh unknown-action triggered /usr/lib/olivares

case_id="r4 v1: a failed pkg-phases append is loud, and the package action goes on"
new_box r4-append-fails
ship deb
mkdir -p "$box/$P"
run new postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif ! grep -Fq "receipt-not-written $box/$P" "$last_out.stderr"; then not_ok "$case_id: stderr lacks 'receipt-not-written <path>': $(tr '\n' ' ' <"$last_out.stderr" | cut -c1-160)"
elif [[ ! -f "$box/$M" ]]; then not_ok "$case_id: the postinst stopped"
else ok "$case_id: receipt-not-written printed; postinst completed"; fi

case_id="r4 v1: a failed record write is loud, and the next script treats the record as absent"
new_box r4-record-fails
seed_install deb new || true
set_state enabled active
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
mkdir -p "$box/run/olivares.pkg-upgrade-state.tmp" "$box/run/olivares.pkg-deconfigured.tmp"
run new preremove.sh upgrade "$contract_version"; r1=$last_rc; e1="$last_out.stderr"
run new postremove.sh upgrade "$contract_version"
run new postinstall.sh configure "$contract_prerelease"; r2=$last_rc
pend_after_upgrade="$(pending_field condition)"
run new preremove.sh deconfigure in-favour other "$contract_version"; r3=$last_rc; e3="$last_out.stderr"
run new postinstall.sh abort-deconfigure in-favour other "$contract_version"; r4=$last_rc
if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: exit codes $r1/$r2/$r3/$r4"
elif ! grep -q 'record-not-written upgrade-state' "$e1" || ! grep -q 'record-not-written deconfigured' "$e3"; then not_ok "$case_id: a failed record write was silent"
elif ! grep -q ' result=record-not-written:upgrade-state ' "$box/$P"; then not_ok "$case_id: no record-not-written receipt"
elif [[ -n "$pend_after_upgrade" ]]; then not_ok "$case_id: the absent upgrade record was read as legacy: $pend_after_upgrade"
elif grep -q '^systemctl start olivares' "$box/calls" || [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: started without a deconfigure record ($(state))"
else ok "$case_id: loud; absent record means no legacy and no start"; fi

case_id="r4 v1: a record past 1024 bytes is replaced by the short record-too-large record"
new_box r4-too-large
ship deb
appliance
set_state "$(printf 'x%.0s' $(seq 1 1100))" active
run new postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif [[ "$(cat "$box/run/olivares.pkg-pending" 2>/dev/null)" != $'schema=olivares.pkg-pending/v1\nresult=record-too-large' ]]; then
	not_ok "$case_id: pending is $(wc -c <"$box/run/olivares.pkg-pending" 2>/dev/null || echo 0) bytes: $(head -c 80 "$box/run/olivares.pkg-pending" 2>/dev/null | tr '\n' ' ')"
elif ! v1ok "$box/run/olivares.pkg-pending"; then not_ok "$case_id: $(cat "$box/v1check.err")"
else ok "$case_id: the short record, and it parses"; fi

case_id="r4 v1: upgrade-state and deconfigured are staged as .tmp and moved into place"
new_box r4-staged
seed_install deb new || true
set_state enabled active
printf '%s\n' "$contract_prerelease" >"$box/state/dpkg-version"
run new preremove.sh upgrade "$contract_version"
run new preremove.sh deconfigure in-favour other "$contract_version"
if ! grep -Eq "^mv .*$box/run/olivares.pkg-upgrade-state.tmp $box/run/olivares.pkg-upgrade-state\$" "$box/calls"; then not_ok "$case_id: upgrade-state was not moved into place from .tmp"
elif ! grep -Eq "^mv .*$box/run/olivares.pkg-deconfigured.tmp $box/run/olivares.pkg-deconfigured\$" "$box/calls"; then not_ok "$case_id: deconfigured was not moved into place from .tmp"
else ok "$case_id"; fi

case_id="r4 v1: an append that would pass 65536 bytes rotates pkg-phases to pkg-phases.1"
new_box r4-rotate
ship deb
for i in $(seq 1 655); do printf '%099d\n' 0; done >"$box/$P"
before=$(wc -c <"$box/$P")
run new postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif [[ ! -f "$box/$P.1" || "$(wc -c <"$box/$P.1")" -ne "$before" ]]; then not_ok "$case_id: pkg-phases.1 is not the $before-byte log"
elif [[ "$(grep -c . "$box/$P")" -ne 1 ]] || ! v1ok "$box/$P"; then not_ok "$case_id: pkg-phases after the rotation: $(wc -l <"$box/$P") lines"
else ok "$case_id: $before bytes moved to pkg-phases.1; one new v1 line"; fi

for how in other-boot unknown-schema; do
	case_id="r4 v1: a deconfigure record ($how) is never honored"
	new_box "r4-stale-$how"
	seed_install deb new || true
	set_state enabled inactive
	case "$how" in
	other-boot) v1_record deconfigured 00000000-0000-4000-8000-000000000000 active=active >"$box/run/olivares.pkg-deconfigured" ;;
	unknown-schema) v1_record deconfigured "$host_boot" active=active | sed '1s|/v1$|/v2|' >"$box/run/olivares.pkg-deconfigured" ;;
	esac
	run new postinstall.sh abort-deconfigure in-favour other 1.0
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -q '^systemctl start olivares' "$box/calls"; then not_ok "$case_id: started from it"
	else ok "$case_id: no start"; fi
done

# --- 6c. the service env file: root:olivares, a mode doctor accepts, the operator's content kept
# BEFORE is the mode of the file the package manager left: the 0640 payload, or an
# operator-edited conffile it kept on upgrade (dpkg/rpm never re-mode a kept conffile);
# "none" is APK, which copies the example. Doctor accepts 0400, 0440, 0600 and 0640.
E=etc/olivares/olivares.env
env_case() { # ID FORMAT BEFORE WANT ARGS...
	local before=$3 want=$4 gid
	case_id=$1
	new_box "env-$2-$3"
	ship "$2"
	if [[ "$before" == none ]]; then
		printf 'OLIVARES_EXTRA_ARGS=\n# example\n' >"$box/usr/share/olivares/olivares.env.example"
	else
		printf 'OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443\n# operator edit\n' >"$box/$E"
		chmod "$before" "$box/$E"
	fi
	shift 4
	run new postinstall.sh "$@"
	gid=$(id -g)
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(stat -c %a "$box/$E" 2>/dev/null)" != "$want" ]]; then not_ok "$case_id: mode $(stat -c %a "$box/$E" 2>/dev/null || echo absent), want $want"
	elif ! grep -qx "chown root:$gid $box/$E" "$box/calls"; then not_ok "$case_id: the file was not given to root:olivares"
	elif ! grep -qx "# $([[ "$before" == none ]] && echo example || echo 'operator edit')" "$box/$E"; then
		not_ok "$case_id: the content was replaced"
	else ok "$case_id: mode $want, root:olivares, content kept"; fi
}
env_case "env deb upgrade keeps an operator-edited 0644 file and closes it" deb 644 640 configure 1.0
env_case "env rpm upgrade keeps an operator-edited 0644 file and closes it" rpm 644 640 2
env_case "env rpm install gives the 0640 payload to the service group" rpm 640 640 1
env_case "env deb install gives the 0640 payload to the service group" deb 640 640 configure ''
env_case "env an operator's stricter 0600 is kept" deb 600 600 configure 1.0
env_case "env an operator's 0440 is kept" rpm 440 440 2
env_case "env an operator's 0400 is kept" deb 400 400 configure 1.0
env_case "env a group-writable 0660 is closed" deb 660 640 configure 1.0
env_case "env apk install copies the example as 0640 root:olivares" apk none 640 1.0.0-r0

case_id="env an operator who deleted the env file gets none back"
new_box env-absent
ship deb
run new postinstall.sh configure 1.0
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif [[ -e "$box/$E" || -L "$box/$E" ]]; then not_ok "$case_id: an env file was created"
else ok "$case_id: rc 0, nothing created"; fi

case_id="env a failed chown refuses by name"
new_box env-chown-fails
ship deb
printf 'OLIVARES_EXTRA_ARGS=\n' >"$box/$E"; chmod 0644 "$box/$E"
: >"$box/state/chown-fails-env"
run new postinstall.sh configure 1.0
if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: rc=0"
elif ! grep -Fq 'refused: env-file-owner-failed' "$last_out.stderr"; then not_ok "$case_id: $(tr '\n' ' ' <"$last_out.stderr")"
else ok "$case_id: refused: env-file-owner-failed"; fi

case_id="env a link at the env file's name is not followed"
new_box env-link
ship deb
printf 'victim\n' >"$box/victim-env"; chmod 0644 "$box/victim-env"
ln -s "$box/victim-env" "$box/$E"
run new postinstall.sh configure 1.0
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif [[ "$(stat -c %a "$box/victim-env")" != 644 ]] || grep -qE "^ch(own|mod) .*$box/$E\$" "$box/calls"; then
	not_ok "$case_id: root changed the link's target"
else ok "$case_id: the target untouched"; fi

# --- 6c2. subordinate IDs: the service account's rootless Podman (sandboxes, container sessions) unpacks an image's
# files owned by other users only with a range in /etc/subuid and /etc/subgid. useradd --system gives none, on Debian as on
# AlmaLinux: deb and rpm allocate one outside every existing range, never past the highest id there is (4294967294), and
# keep an administrator's; apk leaves them alone.
subid_case() { # ID FORMAT SEED(none|other|own|top|podman) WANT(olivares:START:65536|none) ARGS...
	local seed=$3 want=$4 f got
	case_id=$1
	new_box "subid-$2-$3"
	ship "$2"
	case "$seed" in
	other) printf 'person:100000:65536\n' >"$box/etc/subuid"; printf 'person:100000:65536\n' >"$box/etc/subgid" ;;
	own) printf 'olivares:300000:65536\n' >"$box/etc/subuid"; printf 'olivares:300000:65536\n' >"$box/etc/subgid" ;;
	top) printf 'topuser:4294901759:65536\n' | tee "$box/etc/subuid" >"$box/etc/subgid" ;;
	podman) printf 'person:100000:65536\ncontainers:2147483647:2147483648\n' | tee "$box/etc/subuid" >"$box/etc/subgid" ;;
	esac
	shift 4
	run new postinstall.sh "$@"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"; return; fi
	for f in subuid subgid; do
		got=$({ grep '^olivares:' "$box/etc/$f" 2>/dev/null || true; } | tr '\n' ' ')
		got=${got% }
		if [[ "$got" != "${want/#none/}" ]]; then not_ok "$case_id: /etc/$f has '${got:-no line}', want '${want/#none/no line}'"; return; fi
	done
	if [[ "$seed" == own ]] && grep -q '^usermod ' "$box/calls"; then not_ok "$case_id: an administrator's range was changed"; return; fi
	ok "$case_id: ${want/#none/no subordinate IDs}"
}
subid_case "subordinate IDs: a deb install gives the account a range after the existing ones" deb other olivares:165536:65536 configure ''
subid_case "subordinate IDs: a deb upgrade from a version that gave none gives one" deb none olivares:100000:65536 configure 1.0
subid_case "subordinate IDs: a deb upgrade keeps an administrator's range" deb own olivares:300000:65536 configure 1.0
subid_case "subordinate IDs: a range that ends at the highest id leaves the account the first free one" deb top olivares:100000:65536 configure ''
subid_case "subordinate IDs: with Podman's own range at the top the account gets the gap after the others" rpm podman olivares:165536:65536 1
subid_case "subordinate IDs: an rpm install gives the account a range after the existing ones" rpm other olivares:165536:65536 1
subid_case "subordinate IDs: an rpm upgrade keeps an administrator's range" rpm own olivares:300000:65536 2
subid_case "subordinate IDs: apk leaves them alone" apk none none 1.0.0-r0

# zypper replaces olivares with olivares-business (and back) in separate erase and install RPM steps,
# so RPM saves a modified /etc/olivares/olivares.env as .rpmsave and unpacks the stock example.
rpmsave_case() { # ID DIRECTION SAVED_MODE WANT_MODE
	local dir=$2 smode=$3 want=$4 gid
	case_id=$1
	new_box "env-rpmsave-$dir"
	ship rpm
	printf 'OLIVARES_EXTRA_ARGS=\n# stock example\n' >"$box/usr/share/olivares/olivares.env.example"
	cp "$box/usr/share/olivares/olivares.env.example" "$box/$E"
	chmod 0640 "$box/$E"
	printf 'OLIVARES_LICENSE_SERVICE=http://127.0.0.1:8787\n# operator edit (%s)\n' "$dir" >"$box/$E.rpmsave"
	chmod "$smode" "$box/$E.rpmsave"
	run new postinstall.sh 1
	gid=$(id -g)
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ -e "$box/$E.rpmsave" ]]; then not_ok "$case_id: .rpmsave was not moved back"
	elif ! grep -qx "# operator edit ($dir)" "$box/$E"; then not_ok "$case_id: operator content was not restored"
	elif [[ "$(stat -c %a "$box/$E")" != "$want" ]]; then not_ok "$case_id: mode $(stat -c %a "$box/$E"), want $want"
	elif ! grep -qx "chown root:$gid $box/$E" "$box/calls"; then not_ok "$case_id: owner was not set to root:olivares"
	elif ! grep -qx "restorecon $box/$E" "$box/calls"; then not_ok "$case_id: restorecon did not relabel $E"
	else ok "$case_id: restored, mode $want, root:olivares, restorecon"; fi
}
rpmsave_case "env rpm replacement (community->business) restores .rpmsave over stock example" c2b 644 640
rpmsave_case "env rpm replacement (business->community) restores .rpmsave and keeps 0600" b2c 600 600

case_id="env rpm install does not clobber customized olivares.env with stale .rpmsave"
new_box env-rpmsave-stale-install
ship rpm
printf 'OLIVARES_EXTRA_ARGS=\n# stock example\n' >"$box/usr/share/olivares/olivares.env.example"
printf 'OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443\n# current operator edit\n' >"$box/$E"
chmod 0640 "$box/$E"
printf 'OLIVARES_EXTRA_ARGS=\n# stale rpmsave\n' >"$box/$E.rpmsave"
chmod 0640 "$box/$E.rpmsave"
run new postinstall.sh 1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif ! grep -qx '# current operator edit' "$box/$E"; then not_ok "$case_id: customized env file was clobbered"
elif [[ ! -f "$box/$E.rpmsave" ]]; then not_ok "$case_id: stale .rpmsave was removed"
else ok "$case_id: customized env kept"; fi

case_id="env rpm upgrade does not restore stale .rpmsave even over stock example"
new_box env-rpmsave-stale-upgrade
ship rpm
printf 'OLIVARES_EXTRA_ARGS=\n# stock example\n' >"$box/usr/share/olivares/olivares.env.example"
cp "$box/usr/share/olivares/olivares.env.example" "$box/$E"
chmod 0640 "$box/$E"
printf 'OLIVARES_EXTRA_ARGS=\n# stale rpmsave\n' >"$box/$E.rpmsave"
chmod 0640 "$box/$E.rpmsave"
run new postinstall.sh 2
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
elif ! grep -qx '# stock example' "$box/$E"; then not_ok "$case_id: upgrade restored stale .rpmsave"
elif [[ ! -f "$box/$E.rpmsave" ]]; then not_ok "$case_id: stale .rpmsave was removed on upgrade"
else ok "$case_id: upgrade left .rpmsave alone"; fi

case_id="env rpm install refuses symlink or hardlink .rpmsave"
new_box env-rpmsave-unsafe
ship rpm
printf 'OLIVARES_EXTRA_ARGS=\n# stock example\n' >"$box/usr/share/olivares/olivares.env.example"
cp "$box/usr/share/olivares/olivares.env.example" "$box/$E"
chmod 0640 "$box/$E"
printf '# victim\n' >"$box/victim-rpmsave"
ln -s "$box/victim-rpmsave" "$box/$E.rpmsave"
run new postinstall.sh 1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id (symlink): rc=$last_rc"
elif ! grep -qx '# stock example' "$box/$E" || [[ ! -L "$box/$E.rpmsave" ]]; then not_ok "$case_id: followed symlink .rpmsave"
else
	rm -f "$box/$E.rpmsave"
	ln "$box/victim-rpmsave" "$box/$E.rpmsave"
	run new postinstall.sh 1
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id (hardlink): rc=$last_rc"
	elif ! grep -qx '# stock example' "$box/$E"; then not_ok "$case_id: restored hard-linked .rpmsave"
	else ok "$case_id: symlink and hardlink ignored"; fi
fi

case_id="env packages.json ships olivares.env.example for rpm"
if python3 -I - "$root/packaging/nfpm/packages.json" <<'PY'
import json, sys
contents = json.load(open(sys.argv[1]))["nfpms"][0]["contents"]
assert any(c.get("dst") == "/usr/share/olivares/olivares.env.example" and c.get("packager") == "rpm" and c.get("src") == "packaging/olivares.env.example" for c in contents)
PY
then ok "$case_id"; else not_ok "$case_id: packages.json does not ship /usr/share/olivares/olivares.env.example for rpm"; fi

# --- 6d. a removal whose service stop fails names the stop, never a refused record -----
# The engine exits 2 for a record it refuses and 1 for a stop that failed; the removal
# completes either way. The message names the true cause with systemctl's reason, and the
# receipt says stopped=yes only when the service was stopped (a host where systemctl cannot
# stop the unit: no systemd as PID 1, a container or WSL).
# stop_case ID FORMAT RECORD STOP: remove the package; RECORD is trusted|refused (exit 2)|broken
# (the engine exits 3), STOP ok|fails.
stop_case() {
	local id=$1 fmt=$2 record=$3 stop=$4 arg=remove want=yes l
	[[ "$fmt" == rpm ]] && arg=0
	case_id=$id
	new_box "stop-$fmt-$record-$stop"
	seed_install "$fmt" new || return 0
	set_state enabled active
	[[ "$record" == refused ]] && : >"$box/state/record-refused"
	[[ "$record" == broken ]] && printf '3\n' >"$box/state/engine-exit"
	[[ "$stop" == fails ]] && { : >"$box/state/stop-fails"; want=no; }
	run new preremove.sh "$arg"
	l="$(lineof preremove)"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$id: the removal failed, rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -Eq '^keep[[:space:]]+(binary|config|unit)[[:space:]]' "$last_out.stdout"; then
		not_ok "$id: the engine's keep table reached package-removal stdout"
	elif ! want_fields "$id" "$l" stopped=$want result=ok; then :
	elif [[ "$record" != refused ]] && grep -Fq 'install record refused' "$last_out.stderr"; then
		not_ok "$id: a failure that is not a refusal was reported as one: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$record" == broken ]] && ! grep -Fq 'uninstall engine failed (exit 3)' "$last_out.stderr"; then
		not_ok "$id: the engine's exit status is not named: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$record" == trusted && "$stop" == fails ]] && ! grep -Fq 'Error: stop/disable systemd service: exit status 1' "$last_out.stderr"; then
		not_ok "$id: the engine's stop diagnostic was swallowed"
	elif [[ "$record" == refused ]] && ! grep -Fq 'local install manifest must be a regular file owned by root, not a link' "$last_out.stderr"; then
		not_ok "$id: the engine's refusal diagnostic was swallowed"
	elif [[ "$record" == trusted && "$stop" == fails ]] && ! grep -Fq 'uninstall engine failed (exit 1)' "$last_out.stderr"; then
		not_ok "$id: the engine failure is not named: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$record" == refused ]] && ! grep -Fq 'install record refused' "$last_out.stderr"; then
		not_ok "$id: the refusal is not reported: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$stop" == ok ]] && grep -Fq 'could not be stopped' "$last_out.stderr"; then
		not_ok "$id: a stop that worked was reported as failed: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$stop" == fails ]] && { ! grep -Fq 'could not be stopped' "$last_out.stderr" ||
		! grep -Fq "Can't operate" <(grep -F 'could not be stopped' "$last_out.stderr") ||
		! grep -Fq 'stop it yourself' "$last_out.stderr"; }; then
		not_ok "$id: the failed stop is not named with its reason: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$id: stopped=$want and the cause is named truthfully"; fi
}
stop_case "6d control: deb removal, record accepted, stop works" deb trusted ok
stop_case "6d deb removal, record accepted, stop fails: the stop is named, stopped=no" deb trusted fails
stop_case "6d rpm removal, record accepted, stop fails: the stop is named, stopped=no" rpm trusted fails
stop_case "6d deb removal, record refused, stop fails: both causes named, stopped=no" deb refused fails
stop_case "6d deb removal, record refused, stop works: the safe stop, stopped=yes" deb refused ok
stop_case "6d deb removal, engine exits 3, stop works: named by its exit, not refused, stopped=yes" deb broken ok

# --- 6e. package removal reports the package manager's effects, not the engine's ----
for fmt in deb rpm apk; do
	for record in trusted missing refused; do
		case_id="6e $fmt removal output ($record record)"
		new_box "report-$fmt-$record"
		seed_install "$fmt" new || continue
		[[ "$record" == missing ]] && rm -f "$box/var/lib/olivares/install-manifest.json"
		[[ "$record" == refused ]] && : >"$box/state/record-refused"
		arg=remove unit="$box/usr/lib/systemd/system/olivares.service"
		[[ "$fmt" == rpm ]] && arg=0
		[[ "$fmt" == apk ]] && { arg=1.0.0-r0; unit="$box/etc/init.d/olivares"; }
		run new preremove.sh "$arg"
		if [[ "$last_rc" != 0 ]]; then not_ok "$case_id: rc=$last_rc"
		elif [[ "$record" == refused ]] && ! grep -Fq 'local install manifest must be a regular file owned by root, not a link' "$last_out.stderr"; then
			not_ok "$case_id: the engine's refusal diagnostic was swallowed"
		elif grep -Eq '^keep[[:space:]]+(binary|config|unit)[[:space:]]' "$last_out.stdout"; then
			not_ok "$case_id: the engine's keep table reached package-removal stdout"
		elif ! grep -Fq "package manager will remove binary $box/usr/bin/olivares and unit $unit" "$last_out.stdout"; then
			not_ok "$case_id: package-owned binary/unit removal is not disclosed"
		elif ! grep -Fq "config $box/etc/olivares/olivares.env follows $fmt package-manager policy" "$last_out.stdout"; then
			not_ok "$case_id: config policy is not disclosed"
		elif [[ "$fmt" == deb ]] && ! grep -Fq 'kept on remove; removed on purge' "$last_out.stdout"; then
			not_ok "$case_id: Debian remove/purge distinction is missing"
		elif ! grep -Fq "data $box/var/lib/olivares, keys and service account are preserved" "$last_out.stdout"; then
			not_ok "$case_id: retained data/keys/account are not disclosed"
		else ok "$case_id: package paths and config policy disclosed, no false keep table"; fi
	done
done

for fmt in deb rpm; do
	case_id="6e $fmt upgrade has no removal notice"
	new_box "report-upgrade-$fmt"
	seed_install "$fmt" new || continue
	arg=upgrade; [[ "$fmt" == rpm ]] && arg=1
	run new preremove.sh "$arg"
	if [[ "$last_rc" != 0 || -s "$last_out.stdout" ]]; then
		not_ok "$case_id: rc=$last_rc, stdout must be empty"
	else ok "$case_id: no removal report"; fi
done

# --- 6f. a PostgreSQL package host without an admin DSN is refused BEFORE the swap -------
# cmd/olivares/packageupgrade.go refuses to boot after a package upgrade when the store is
# PostgreSQL and there is no --admin-dsn (or no pg_dump), and postinstall.sh then try-restarts
# the service: a 1.0 host that followed the install guide without --admin-dsn would end the
# upgrade with a stopped service. The new package's pre-swap script (deb preinst, rpm %pre)
# must refuse first, name the setting, and leave the running service alone. The APK is not
# covered: on OpenRC postinstall.sh writes no snapshot request (only systemd gets one), the
# engine boots with none, and such an upgrade works today, so it must stay unrefused.
pg_script() { case "$1" in deb | rpm) echo preinstall.sh ;; apk) echo apk-preupgrade.sh ;; esac; }
pg_args() { case "$1" in deb) echo "upgrade 1.0" ;; rpm) echo 2 ;; apk) echo "2.0.0-r0 1.0.0-r0" ;; esac; }
pg_data=
pg_prefix=
# pg_stub: yes = pg_dump on the sandbox PATH; local = only in the sandbox's usr/local/bin; no = nowhere.
pg_stub=yes
# pg_case ID FORMAT WANT EXTRA_ARGS LAYOUT [SCRIPT-ARGS...]
#   WANT      refuse-admin | refuse-pgdump | pass
#   EXTRA_ARGS the OLIVARES_EXTRA_ARGS value of the env file, or - for no env file
#   LAYOUT     - | dir (saved PostgreSQL files in the data directory) | admin (dir plus admin.dsn)
pg_case() {
	local id=$1 fmt=$2 want=$3 extra=$4 layout=$5 script args m err stub_dir
	shift 5
	script=$(pg_script "$fmt")
	case_id="pg-upgrade $fmt: $id"
	if [[ ! -f "$new_dir/$script" ]]; then
		not_ok "$case_id: no pre-swap script $script is shipped for $fmt"
		return 0
	fi
	if [[ $# -gt 0 ]]; then args="$*"; else args=$(pg_args "$fmt"); fi
	new_box "pg-$fmt-${id//[^A-Za-z0-9]/-}"
	seed_install "$fmt" new || return 0
	if [[ "$fmt" == apk ]]; then
		set_state disabled active
		printf 'yes\n' >"$box/state/rc-default"
	else
		set_state enabled active
	fi
	rm -f "$box/$E"
	[[ "$extra" == - ]] || printf '%sOLIVARES_EXTRA_ARGS=%s\n' "$pg_prefix" "$extra" >"$box/$E"
	local data=${pg_data:-$box/var/lib/olivares}
	case "$layout" in
	dir | admin)
		mkdir -p "$data/postgres"
		printf 'postgres://app@db/olivares\n' >"$data/postgres/app.dsn"
		[[ "$layout" != admin ]] || printf 'postgres://admin@db/olivares\n' >"$data/postgres/admin.dsn"
		;;
	esac
	case "$pg_stub" in
	yes) stub_dir="$box/bin" ;;
	local) stub_dir="$box/usr/local/bin" ;;
	*) stub_dir= ;;
	esac
	if [[ -n "$stub_dir" ]]; then
		mkdir -p "$stub_dir"
		printf '#!/bin/sh\nexit 0\n' >"$stub_dir/pg_dump"
		chmod 0755 "$stub_dir/pg_dump"
	fi
	# Hermetic PATH: the script sees the sandbox's bin and an empty directory, never the runner's
	# /usr/bin, and its own /usr/local lookup is rewritten into the sandbox, so a pg_dump installed
	# on the runner cannot turn a cell.
	# It still holds the base tools every system has (the account check reads its files with them).
	if [[ "$pg_stub" != yes ]]; then
		mkdir -p "$box/none"
		for t in cat cut grep tr printf rm mv stat id sed awk head; do p=$(command -v "$t") && ln -sf "$p" "$box/none/$t"; done
		sys_path="$box/none"
		run_sh=/bin/sh
	fi
	# shellcheck disable=SC2086
	run new "$script" $args
	sys_path=
	run_sh=
	m="$(mutations)"
	err="$(tr '\n' ' ' <"$last_out.stderr")"
	case "$want" in
	pass)
		if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc, want 0: $err"
		else ok "$case_id: not refused"; fi
		;;
	refuse-admin | refuse-pgdump)
		local needle=--admin-dsn
		[[ "$want" == refuse-pgdump ]] && needle=pg_dump
		if [[ "$last_rc" -ne 1 ]]; then not_ok "$case_id: rc=$last_rc, want 1 (no refusal before the swap)"
		elif [[ "$(wc -l <"$last_out.stderr")" -ne 1 ]] || ! grep -Fq -- "$needle" "$last_out.stderr"; then
			not_ok "$case_id: want one line naming $needle, got: $err"
		elif [[ -n "$m" ]]; then not_ok "$case_id: the refusal changed the service: $(tr '\n' ';' <<<"$m")"
		elif [[ "$fmt" != apk && "$(state)" != enabled/active ]] || [[ "$fmt" == apk && "$(cat "$box/state/active")" != active ]]; then
			not_ok "$case_id: the running service was left $(state)"
		else ok "$case_id: refused before the swap naming $needle; the service is untouched and active"; fi
		;;
	esac
}
pgx='--engine=postgres --dsn=file:/etc/olivares/secrets/app.dsn'
adm=' --admin-dsn=file:/etc/olivares/secrets/admin.dsn'
for fmt in deb rpm; do
	pg_case 'postgres without an admin DSN is refused' "$fmt" refuse-admin "$pgx" -
	pg_case 'two-token flags are read the same way' "$fmt" refuse-admin '--engine postgres --dsn file:/x/app.dsn --admin-dsn=' -
	pg_case 'saved PostgreSQL files without admin.dsn are refused' "$fmt" refuse-admin '' dir
	pg_case 'an admin DSN in the flags passes' "$fmt" pass "$pgx$adm" -
	pg_case 'an admin DSN in two tokens passes' "$fmt" pass "$pgx --admin-dsn file:/etc/olivares/secrets/admin.dsn" -
	pg_case 'saved PostgreSQL files with admin.dsn pass' "$fmt" pass '' admin
	pg_case 'SQLite with no env file passes' "$fmt" pass - -
	pg_case 'SQLite with flags passes' "$fmt" pass '--listen=127.0.0.1:8443' -
	pg_case 'a fresh install is never refused' "$fmt" pass "$pgx" - "$([[ $fmt == deb ]] && echo install || echo 1)"
	# --allow-privileged-db-role is a Go bool flag (pflag: strconv.ParseBool), so these spell it on or off.
	pg_case 'the privileged-role flag passes' "$fmt" pass "$pgx --allow-privileged-db-role" -
	for v in 1 t T true TRUE True; do
		pg_case "--allow-privileged-db-role=$v skips only the admin check" "$fmt" pass "$pgx --allow-privileged-db-role=$v" -
	done
	for v in 0 f F false FALSE False; do
		pg_case "--allow-privileged-db-role=$v is off" "$fmt" refuse-admin "$pgx --allow-privileged-db-role=$v" -
	done
	# Systemd's EnvironmentFile allows blanks before the name; a missed line would show the guard
	# no flags at all (a wrong pass for the first cell, a wrong refusal for the second).
	for lead in '  ' $'\t'; do
		pg_prefix=$lead
		pg_case "blanks before OLIVARES_EXTRA_ARGS (${#lead} chars): the flags are read" "$fmt" refuse-admin "$pgx" -
		pg_case "blanks before OLIVARES_EXTRA_ARGS (${#lead} chars): --dsn beats the saved files" "$fmt" pass '--dsn=file:/etc/olivares/secrets/app.dsn' dir
		pg_prefix=
	done
	# pg_dump is still needed with a privileged role or an admin DSN, and /usr/local/bin counts.
	pg_stub=no
	pg_case 'a missing pg_dump is refused' "$fmt" refuse-pgdump "$pgx$adm" -
	pg_case 'a missing pg_dump is refused with a privileged role' "$fmt" refuse-pgdump "$pgx --allow-privileged-db-role" -
	pg_case 'a missing pg_dump is refused for the saved files' "$fmt" refuse-pgdump '' admin
	pg_stub=local
	pg_case 'pg_dump in /usr/local/bin is found' "$fmt" pass "$pgx$adm" -
	pg_stub=yes
done
pg_case 'a Debian reinstall of a removed package is never refused' deb pass "$pgx" - install 1.0
pg_case 'a Debian same-version reinstall (upgrade VER VER) is never refused' deb pass "$pgx" - upgrade 1.0.2 1.0.2
pg_case 'a Debian different-version upgrade (upgrade OLD NEW) without an admin DSN is refused' deb refuse-admin "$pgx" - upgrade 1.0.0 1.0.2
pg_case 'a Debian abort-upgrade is never refused' deb pass "$pgx" - abort-upgrade 1.0.1
# OpenRC: no snapshot request exists there, so the engine boots after the upgrade with no admin DSN.
pg_case 'PostgreSQL without an admin DSN is NOT refused on APK/OpenRC' apk pass "$pgx" -
pg_data="$scratch/pg-datadir"
rm -rf "$pg_data"
pg_case 'the --data-dir flag moves the saved files' deb refuse-admin "--data-dir=$scratch/pg-datadir" dir
pg_case 'the --data-dir flag moves the saved admin.dsn' deb pass "--data-dir=$scratch/pg-datadir" admin
pg_data=

case_id="pg-upgrade: deb and rpm run the pre-swap script; the APK scripts stay as they were"
if python3 - "$root/packaging/nfpm/packages.json" <<'PY'
import json, sys
n = json.load(open(sys.argv[1]))["nfpms"][0]
want = "packaging/nfpm/preinstall.sh"
assert n["overrides"]["deb"]["scripts"]["preinstall"] == want, "deb preinst is not wired"
assert n["overrides"]["rpm"]["scripts"]["preinstall"] == want, "rpm %pre is not wired"
assert "preinstall" not in n["scripts"], "the APK would ship a .pre-install"
assert n["apk"]["scripts"] == {"postupgrade": "packaging/nfpm/postinstall.sh", "preupgrade": "packaging/nfpm/apk-preupgrade.sh"}
PY
then ok "$case_id"; else not_ok "$case_id: packages.json does not wire it"; fi


# --- 6g. the accounts exist before the package's files are unpacked ------------------------
# The deb and the rpm declare /var/lib/olivares olivares:olivares and /etc/olivares/olivares.env
# root:olivares, the owners postinstall.sh gives them, so that the install message's check
# (rpm -V, dpkg --verify) passes on a clean install. dpkg and rpm resolve those names when they
# unpack, after the pre-install script and before the post-install one: on a fresh install the
# pre-install script creates the group and the user, and the post-install script still records
# that the package created them (install-state), so an uninstall removes them as before. An
# upgrade, where they exist, creates nothing and leaves no record.
accounts_absent() { # [classic]: no account until systemd-sysusers, or with classic groupadd and useradd, ran in this box; they add local entries
	: >"$box/etc/passwd"
	: >"$box/etc/group"
	cat >"$box/bin/systemd-sysusers" <<'STUB'
#!/bin/sh
printf 'systemd-sysusers %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
sed 's/^/sysusers< /' >>"$OLIVARES_TEST_BOX/calls"
grep -q '^olivares:' "$OLIVARES_TEST_BOX/etc/group" || printf 'olivares:x:990:\n' >>"$OLIVARES_TEST_BOX/etc/group"
grep -q '^olivares:' "$OLIVARES_TEST_BOX/etc/passwd" || printf 'olivares:x:990:990:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\n' >>"$OLIVARES_TEST_BOX/etc/passwd"
STUB
	/usr/bin/chmod 0755 "$box/bin/systemd-sysusers"
	if [[ "${1-}" == classic ]]; then classic_tools; fi
	cat >"$box/bin/groupadd" <<'STUB'
#!/bin/sh
printf 'groupadd %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
gid=990
while [ $# -gt 0 ]; do
	case "$1" in --gid) gid=${2:-990}; shift 2 ;; *) shift ;; esac
done
printf 'olivares:x:%s:\n' "$gid" >>"$OLIVARES_TEST_BOX/etc/group"
STUB
	printf '#!/bin/sh\nprintf "useradd %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\nprintf "olivares:x:990:990:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\\n" >>"$OLIVARES_TEST_BOX/etc/passwd"\n' >"$box/bin/useradd"
	/usr/bin/chmod 0755 "$box/bin/groupadd" "$box/bin/useradd"
}
# A system without systemd-sysusers: the box's stub is removed, and the PATH holds the box and only the
# base tools (the runner's own systemd-sysusers, if it has one, is out of reach). Reset sys_path after the run.
classic_tools() {
	rm -f "$box/bin/systemd-sysusers"
	sys_path="$box/sys"; mkdir -p "$sys_path"
	for t in sh cat cut grep tr printf rm mv stat id sed awk head sleep install; do p=$(command -v "$t") && ln -sf "$p" "$sys_path/$t"; done
}
for fmt in deb rpm; do
	for mech in sysusers classic; do
	case_id="6g $fmt fresh install ($mech): the pre-install script creates the accounts; install-state says the package created them"
	new_box "accounts-fresh-$fmt-$mech"
	if [[ "$mech" == classic ]]; then accounts_absent classic; else accounts_absent; fi
	pre=install; post=configure; [[ "$fmt" == rpm ]] && pre=1 && post=1
	run new preinstall.sh "$pre"
	pre_rc=$last_rc
	sys_path=
	created="$(grep -E '^(groupadd|useradd|systemd-sysusers|sysusers<) ' "$box/calls" || true)"
	pre_subids=$(cat "$box/etc/subuid" "$box/etc/subgid" 2>/dev/null | grep -c '^olivares:' || true)
	ship "$fmt"
	if [[ "$fmt" == deb ]]; then run new postinstall.sh configure ''; else run new postinstall.sh 1; fi
	is_file=$box/var/lib/olivares-package/install-state
	if [[ "$pre_rc" -ne 0 ]]; then not_ok "$case_id: pre-install rc=$pre_rc: $(tr '\n' ' ' <"$box/out/1.stderr")"
	elif [[ "$mech" == classic ]] && { ! grep -q '^groupadd --system olivares' <<<"$created" || ! grep -q '^useradd --system --gid olivares ' <<<"$created"; }; then
		not_ok "$case_id: the pre-install script did not create the group and the user: $(tr '\n' ';' <<<"$created")"
	elif [[ "$mech" == sysusers ]] && { grep -qE '^(groupadd|useradd) ' <<<"$created" || ! grep -qx 'systemd-sysusers -' <<<"$created" ||
		! grep -qx 'sysusers< g olivares -' <<<"$created" || ! grep -qxF "sysusers< u olivares - \"Olivares AI\" $box/var/lib/olivares /usr/sbin/nologin" <<<"$created"; }; then
		not_ok "$case_id: the accounts were not created by systemd-sysusers alone: $(tr '\n' ';' <<<"$created")"
	elif [[ "$pre_subids" != 2 ]]; then not_ok "$case_id: preinstall did not allocate a subordinate uid and gid range ($pre_subids of 2)"
	elif [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: post-install rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif ! grep -qx 'group_created=true' "$is_file" 2>/dev/null || ! grep -qx 'user_created=true' "$is_file"; then
		not_ok "$case_id: install-state does not say the package created the accounts: $(tr '\n' ' ' <"$is_file" 2>/dev/null)"
	elif [[ -e "$box/run/olivares.pkg-accounts" ]]; then not_ok "$case_id: the pre-install record was left in /run"
	else ok "$case_id"; fi
	done

	case_id="6g $fmt upgrade: the accounts exist; the pre-install script creates nothing and leaves no record"
	new_box "accounts-upgrade-$fmt"
	seed_install "$fmt" new || continue
	if [[ "$fmt" == deb ]]; then run new preinstall.sh upgrade 1.0; else run new preinstall.sh 2; fi
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qE '^(groupadd|useradd|addgroup|adduser|systemd-sysusers) ' "$box/calls"; then not_ok "$case_id: an account was created on an upgrade"
	elif [[ -e "$box/run/olivares.pkg-accounts" ]]; then not_ok "$case_id: a record was written although nothing was created"
	else ok "$case_id"; fi
done

# --- 6j. an account the pre-install script cannot create or use stops the install before the unpack -----
# Measured on Ubuntu 26.04 with the 1.0.2 deb: with /etc/passwd locked or without useradd, the failure
# was discarded, dpkg unpacked /var/lib/olivares and its public/ root's, and the post-install script then
# failed (half-configured, files root's); with an account only a directory service answers for (NSS), dpkg
# unpacked public/ root's and the engine failed at every start. The script now refuses (exit 1, the
# package manager unpacks nothing) and names the cause; a usable account, created or found, passes.
refused_with() { # SLUG: the last run refused with that slug and created no user
	if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: accepted (rc 0)"; return; fi
	if ! grep -q "refused: $1 — " "$last_out.stderr"; then not_ok "$case_id: not refused with $1: $(tr '\n' ' ' <"$last_out.stderr")"; return; fi
	if grep -qE '^(useradd|systemd-sysusers) ' "$box/calls" && grep -q '^olivares:' "$box/etc/passwd"; then not_ok "$case_id: a user was created by a refused install"; return; fi
	if [[ -e "$box/run/olivares.pkg-accounts" ]]; then not_ok "$case_id: an accounts record was left"; return; fi
	ok "$case_id"
}
account_in_use() { # the account of an installed package, its service running as it, and no subordinate ranges
	printf 'olivares:x:996:996:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\n' >"$box/etc/passwd"
	printf 'olivares:x:996:\n' >"$box/etc/group"
	: >"$box/etc/subuid"; : >"$box/etc/subgid"
	printf '5651\n' >"$box/state/account-process"
}
accounts_now() { # the account files, their backups included, by name and content
	(cd "$box/etc" && for f in passwd* group* shadow* gshadow* subuid* subgid*; do [[ ! -e "$f" ]] || sha256sum "$f"; done)
}
refused_unchanged() { # refused over the ranges; the account files as in $accounts_before; no range taken away on the way
	local after
	after=$(accounts_now)
	if [[ "$after" != "$accounts_before" ]]; then
		not_ok "$case_id: account files changed: $(diff <(printf '%s\n' "$accounts_before") <(printf '%s\n' "$after") | grep '^[<>]' | tr '\n' ' ')"
	elif grep -q '^usermod .*--del-' "$box/calls"; then not_ok "$case_id: a range was taken away: $(grep '^usermod ' "$box/calls" | tr '\n' ';')"
	else refused_with accounts-subids-not-allocated; fi
}
for fmt in deb rpm; do
	pre=install; [[ "$fmt" == rpm ]] && pre=1
	up=upgrade; [[ "$fmt" == rpm ]] && up=2

	case_id="6j $fmt groupadd fails (a locked /etc/group): refused before the unpack"
	new_box "accounts-group-fails-$fmt"; accounts_absent classic
	printf '#!/bin/sh\necho "groupadd: cannot lock /etc/group; try again later." >&2\nexit 10\n' >"$box/bin/groupadd"
	run new preinstall.sh "$pre"
	sys_path=
	refused_with accounts-group-not-created

	case_id="6j $fmt useradd fails after groupadd: refused, and the group it made is removed"
	new_box "accounts-user-fails-$fmt"; accounts_absent classic
	printf '#!/bin/sh\nprintf "useradd %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\necho "useradd: cannot lock /etc/passwd; try again later." >&2\nexit 1\n' >"$box/bin/useradd"
	printf '#!/bin/sh\nprintf "groupdel %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\n' >"$box/bin/groupdel"
	/usr/bin/chmod 0755 "$box/bin/useradd" "$box/bin/groupdel"
	run new preinstall.sh "$pre"
	sys_path=
	if ! grep -q '^groupdel olivares' "$box/calls"; then not_ok "$case_id: the group the script created was left"
	else refused_with accounts-user-not-created; fi

	case_id="6j $fmt no useradd or groupadd on the system: refused, naming the package that has them"
	new_box "accounts-no-tools-$fmt"; accounts_absent classic
	rm -f "$box/bin/groupadd" "$box/bin/useradd"
	run new preinstall.sh "$pre"
	sys_path=
	if ! grep -q 'apt-get install passwd' "$last_out.stderr" || ! grep -q 'dnf install shadow-utils' "$last_out.stderr"; then
		not_ok "$case_id: the message does not name the packages: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_with accounts-tools-missing; fi

	case_id="6j $fmt systemd-sysusers fails (a read-only /etc): refused, nothing created, no group left"
	new_box "accounts-sysusers-fails-$fmt"; accounts_absent
	printf '#!/bin/sh\nprintf "systemd-sysusers %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\necho "Failed to write files: Read-only file system" >&2\nexit 1\n' >"$box/bin/systemd-sysusers"
	run new preinstall.sh "$pre"
	if grep -qE '^(groupadd|useradd) ' "$box/calls"; then not_ok "$case_id: the classic commands ran after systemd-sysusers failed"
	elif ! grep -q 'Read-only file system' "$last_out.stderr"; then not_ok "$case_id: the cause is not named: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_with accounts-not-created; fi

	case_id="6j $fmt a stale /etc/passwd.lock: refused before any account is created (usermod would fail in post-install)"
	new_box "accounts-locked-$fmt"; accounts_absent
	: >"$box/etc/passwd.lock"
	run new preinstall.sh "$pre"
	if grep -qE '^(groupadd|useradd|systemd-sysusers|usermod) ' "$box/calls"; then not_ok "$case_id: an account tool ran: $(tr '\n' ';' <"$box/calls")"
	elif ! grep -qF "sudo rm $box/etc/passwd.lock" "$last_out.stderr"; then not_ok "$case_id: the lock file is not named: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_with accounts-locked; fi

	case_id="6j $fmt an unlocked empty /etc/.pwd.lock does not refuse a fresh install"
	new_box "accounts-pwdlock-unlocked-$fmt"; accounts_absent
	: >"$box/etc/.pwd.lock"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$case_id"; fi

	if [[ -r /proc/locks ]]; then
	case_id="6j $fmt an actively held /etc/.pwd.lock: refused before any account is created"
	new_box "accounts-pwdlock-held-$fmt"; accounts_absent
	: >"$box/etc/.pwd.lock"
	python3 -c 'import fcntl, sys, time; f=open(sys.argv[1],"a+"); fcntl.lockf(f.fileno(), fcntl.LOCK_EX|fcntl.LOCK_NB); open(sys.argv[2],"w").write("ok"); time.sleep(30)' "$box/etc/.pwd.lock" "$box/pwdlock.ready" &
	_olv_lp=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [[ -f "$box/pwdlock.ready" ]] && break; sleep 0.1; done
	run new preinstall.sh "$pre"
	kill "$_olv_lp" 2>/dev/null || true; wait "$_olv_lp" 2>/dev/null || true
	if grep -qE '^(groupadd|useradd|systemd-sysusers|usermod) ' "$box/calls"; then not_ok "$case_id: an account tool ran: $(tr '\n' ';' <"$box/calls")"
	elif ! grep -qF "$box/etc/.pwd.lock is held by " "$last_out.stderr"; then not_ok "$case_id: the lock message is wrong: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qF 'sudo rm' "$last_out.stderr"; then not_ok "$case_id: live lock message advised sudo rm: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_with accounts-locked; fi

	case_id="6j $fmt a brief /etc/.pwd.lock (2 s) is waited out and accepted"
	new_box "accounts-pwdlock-brief-$fmt"; accounts_absent
	: >"$box/etc/.pwd.lock"
	python3 -c 'import fcntl, sys, time; f=open(sys.argv[1],"a+"); fcntl.lockf(f.fileno(), fcntl.LOCK_EX|fcntl.LOCK_NB); open(sys.argv[2],"w").write("ok"); time.sleep(2)' "$box/etc/.pwd.lock" "$box/pwdlock.ready" &
	_olv_lp=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [[ -f "$box/pwdlock.ready" ]] && break; sleep 0.1; done
	run new preinstall.sh "$pre"
	wait "$_olv_lp" 2>/dev/null || true
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$case_id"; fi

	case_id="6j $fmt a flock on /etc/.pwd.lock does not refuse a fresh install"
	new_box "accounts-pwdlock-flock-$fmt"; accounts_absent
	: >"$box/etc/.pwd.lock"
	python3 -c 'import fcntl, sys, time; f=open(sys.argv[1],"a+"); fcntl.flock(f.fileno(), fcntl.LOCK_EX|fcntl.LOCK_NB); open(sys.argv[2],"w").write("ok"); time.sleep(30)' "$box/etc/.pwd.lock" "$box/pwdlock.ready" &
	_olv_lp=$!
	for _ in 1 2 3 4 5 6 7 8 9 10; do [[ -f "$box/pwdlock.ready" ]] && break; sleep 0.1; done
	run new preinstall.sh "$pre"
	kill "$_olv_lp" 2>/dev/null || true; wait "$_olv_lp" 2>/dev/null || true
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$case_id"; fi
	else
	ok "6j $fmt /etc/.pwd.lock held/brief/flock cells # SKIP cannot read /proc/locks"
	fi

	case_id="6j $fmt a /etc/passwd.lock naming a dead pid does not refuse (usermod clears it)"
	new_box "accounts-locked-deadpid-$fmt"; accounts_absent
	(exit 0) & _olv_dp=$!; wait "$_olv_dp" 2>/dev/null || true
	printf '%s\0' "$_olv_dp" >"$box/etc/passwd.lock"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$case_id"; fi

	case_id="6j $fmt empty /etc/group.lock and /etc/gshadow.lock do not refuse (usermod does not take them)"
	new_box "accounts-locked-group-$fmt"; accounts_absent
	: >"$box/etc/group.lock"; : >"$box/etc/gshadow.lock"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$case_id"; fi

	case_id="6j $fmt a /etc/passwd.lock naming a live pid: waited out then refused without advising sudo rm"
	new_box "accounts-locked-livepid-$fmt"; accounts_absent
	sleep 30 & _olv_hp=$!
	printf '%s\0' "$_olv_hp" >"$box/etc/passwd.lock"
	run new preinstall.sh "$pre"
	kill "$_olv_hp" 2>/dev/null || true; wait "$_olv_hp" 2>/dev/null || true
	if grep -qE '^(groupadd|useradd|systemd-sysusers|usermod) ' "$box/calls"; then not_ok "$case_id: an account tool ran: $(tr '\n' ';' <"$box/calls")"
	elif ! grep -qF "$box/etc/passwd.lock is held by process $_olv_hp" "$last_out.stderr"; then not_ok "$case_id: pid not named: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qF 'sudo rm' "$last_out.stderr"; then not_ok "$case_id: live lock message advised sudo rm: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_with accounts-locked; fi

	case_id="6j $fmt a lock file removed between existence test and read is not misreported as PID-less"
	new_box "accounts-locked-race-$fmt"; accounts_absent
	printf '#!/bin/sh\nexit 0\n' >"$box/bin/sleep"; /usr/bin/chmod 0755 "$box/bin/sleep"
	mkdir -p "$box/sut" "$box/out"
	rewrite "$new_dir/preinstall.sh" "$box/sut/new-preinstall.sh" "$box" || could_not_look "could not stage preinstall.sh"
	printf '%s\0' "$$" >"$box/lock.src"
	(
		while [[ ! -f "$box/race.stop" ]] && kill -0 "$$" 2>/dev/null; do # $$ is this test: killed outright, it runs no trap
			/usr/bin/ln "$box/lock.src" "$box/etc/passwd.lock" 2>/dev/null || true
			/usr/bin/rm -f "$box/etc/passwd.lock" 2>/dev/null || true
		done
	) &
	race_pid=$!
	_olv_race_bad=
	for _olv_i in $(seq 1 250); do
		: >"$box/etc/passwd"; : >"$box/etc/group"; : >"$box/etc/subuid"; : >"$box/etc/subgid"
		env OLIVARES_TEST_BOX="$box" PATH="$box/bin:/usr/bin:/bin" ${run_sh:-sh} "$box/sut/new-preinstall.sh" "$pre" >/dev/null 2>"$box/out/race.stderr" || true
		if grep -qE 'exists with no process id|cannot open .*passwd\.lock' "$box/out/race.stderr"; then
			_olv_race_bad="iter $_olv_i: $(tr '\n' ' ' <"$box/out/race.stderr")"
			break
		fi
	done
	: >"$box/race.stop"; wait "$race_pid" 2>/dev/null || true
	race_pid=
	/usr/bin/rm -f "$box/etc/passwd.lock"
	if [[ -n "$_olv_race_bad" ]]; then not_ok "$case_id: $_olv_race_bad"
	else ok "$case_id"; fi

	case_id="6j $fmt ranges present, account absent, empty /etc/passwd.lock: accepted (lock-file loop skipped)"
	new_box "accounts-locked-ranges-only-$fmt"; accounts_absent
	printf 'olivares:300000:65536\n' >"$box/etc/subuid"; printf 'olivares:300000:65536\n' >"$box/etc/subgid"
	: >"$box/etc/passwd.lock"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	else ok "$case_id"; fi

	case_id="6j $fmt usermod missing (along with userdel/groupdel) with ranges missing: refused before creating account"
	new_box "accounts-no-usermod-early-$fmt"; accounts_absent
	sys_path="$box/sys"; mkdir -p "$sys_path"
	for _olv_t in sh cat cut grep tr printf rm mv stat id sed awk head sleep install; do
		_olv_tp=$(command -v "$_olv_t" 2>/dev/null || true)
		[[ -n "$_olv_tp" ]] && ln -sf "$_olv_tp" "$sys_path/$_olv_t"
	done
	rm -f "$box/bin/usermod" "$box/bin/userdel" "$box/bin/groupdel"
	run new preinstall.sh "$pre"
	sys_path=
	if grep -qE '^(systemd-sysusers|groupadd|useradd) ' "$box/calls"; then not_ok "$case_id: account tool ran before usermod check: $(tr '\n' ';' <"$box/calls")"
	elif grep -q '^olivares:' "$box/etc/passwd" "$box/etc/group"; then not_ok "$case_id: orphaned olivares account left behind"
	else refused_with accounts-tools-missing; fi

	case_id="6j $fmt subordinate ids already assigned and a lock file: accepted, nothing changed"
	new_box "accounts-locked-subids-$fmt"
	printf 'olivares:x:996:996::/var/lib/olivares:/usr/sbin/nologin\n' >"$box/etc/passwd"
	printf 'olivares:x:996:\n' >"$box/etc/group"
	printf 'olivares:300000:65536\n' >"$box/etc/subuid"; printf 'olivares:300000:65536\n' >"$box/etc/subgid"
	: >"$box/etc/passwd.lock"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qE '^(groupadd|useradd|systemd-sysusers|usermod) ' "$box/calls"; then not_ok "$case_id: the account was changed"
	else ok "$case_id"; fi

	case_id="6j $fmt usermod cannot allocate the subordinate ids: refused, and the accounts it made are removed"
	new_box "accounts-subids-fail-$fmt"; accounts_absent
	printf '#!/bin/sh\nprintf "usermod %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\necho "usermod: cannot lock /etc/subuid; try again later." >&2\nexit 1\n' >"$box/bin/usermod"
	printf '#!/bin/sh\nprintf "groupdel %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\n' >"$box/bin/groupdel"
	/usr/bin/chmod 0755 "$box/bin/usermod" "$box/bin/groupdel"
	run new preinstall.sh "$pre"
	if ! grep -q '^userdel olivares' "$box/calls" || ! grep -q '^groupdel olivares' "$box/calls"; then not_ok "$case_id: the accounts the script created were left: $(tr '\n' ';' <"$box/calls")"
	elif ! grep -q 'cannot lock /etc/subuid' "$last_out.stderr"; then not_ok "$case_id: the cause is not named: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_with accounts-subids-not-allocated; fi

	case_id="6j $fmt pre-existing group olivares survives rollback when usermod fails on Podman top-of-space range"
	new_box "accounts-subids-keep-group-$fmt"; accounts_absent
	printf 'olivares:x:997:\n' >"$box/etc/group"
	printf 'containers:2147483647:2147483648\n' >"$box/etc/subuid"
	printf 'containers:2147483647:2147483648\n' >"$box/etc/subgid"
	printf '#!/bin/sh\nprintf "usermod %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\necho "usermod: invalid subordinate uid range '\''4294967295-4295032830'\''" >&2\nexit 1\n' >"$box/bin/usermod"
	/usr/bin/chmod 0755 "$box/bin/usermod"
	run new preinstall.sh "$pre"
	if ! grep -qx 'olivares:x:997:' "$box/etc/group"; then not_ok "$case_id: pre-existing group olivares (gid 997) was lost: $(cat "$box/etc/group")"
	elif grep -q '^olivares:' "$box/etc/passwd"; then not_ok "$case_id: created user olivares was not removed"
	elif grep -q '^groupdel olivares' "$box/calls"; then not_ok "$case_id: groupdel ran on a pre-existing group"
	else refused_with accounts-subids-not-allocated; fi

	case_id="6j $fmt a range that ends at the highest id: the account gets the first free range, before the unpack"
	new_box "accounts-subids-top-$fmt"; accounts_absent
	printf 'topuser:4294901759:65536\n' | tee "$box/etc/subuid" >"$box/etc/subgid"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(grep '^usermod ' "$box/calls")" != 'usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares' ]]; then
		not_ok "$case_id: usermod calls: $(grep '^usermod ' "$box/calls" | tr '\n' ';')"
	else ok "$case_id"; fi

	case_id="6j $fmt no 65536 free ids: refused, naming the file and no range to assign"
	new_box "accounts-subids-full-$fmt"; accounts_absent
	printf 'all:100000:4294867295\n' | tee "$box/etc/subuid" >"$box/etc/subgid"
	run new preinstall.sh "$pre"
	if grep -q '^usermod ' "$box/calls"; then not_ok "$case_id: usermod ran: $(grep '^usermod ' "$box/calls" | tr '\n' ';')"
	elif grep -q 'add-sub' "$last_out.stderr" || ! grep -q '/etc/subuid' "$last_out.stderr"; then not_ok "$case_id: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -q '^olivares:' "$box/etc/passwd"; then not_ok "$case_id: the account it made was left"
	else refused_with accounts-subids-not-allocated; fi

	# An account that existed before the run, as on an upgrade: whichever range is refused, the account files stay as
	# they were, byte for byte, also while the service runs as the account, when usermod takes no range back.
	for _olv_k in uids gids; do
	case_id="6j $fmt existing account in use, no ranges, the $_olv_k range refused: the account files are unchanged"
	new_box "accounts-subids-refused-$_olv_k-$fmt"; account_in_use
	: >"$box/state/refuse-$_olv_k"
	accounts_before=$(accounts_now)
	run new preinstall.sh "$pre"
	if ! grep -q "cannot lock /etc/sub${_olv_k%s}" "$last_out.stderr"; then not_ok "$case_id: the cause is not named: $(tr '\n' ' ' <"$last_out.stderr")"
	else refused_unchanged; fi

	case_id="6j $fmt existing account in use, the cause of the refused $_olv_k range removed: both ranges in one call"
	rm -f "$box/state/refuse-$_olv_k"; : >"$box/calls"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif [[ "$(cat "$box/etc/subuid" "$box/etc/subgid")" != $'olivares:100000:65536\nolivares:100000:65536' ]]; then
		not_ok "$case_id: ranges: $(tr '\n' ' ' <"$box/etc/subuid") / $(tr '\n' ' ' <"$box/etc/subgid")"
	elif [[ "$(grep '^usermod ' "$box/calls")" != 'usermod --add-subuids 100000-165535 --add-subgids 100000-165535 olivares' ]]; then
		not_ok "$case_id: usermod calls: $(grep '^usermod ' "$box/calls" | tr '\n' ';')"
	else ok "$case_id"; fi
	done

	# No process here, so a range a refusal took away would be gone: the administrator's own ranges must survive it.
	case_id="6j $fmt the administrator's own uid ranges, the gid range refused: no range is taken away"
	new_box "accounts-subids-admin-ranges-$fmt"; account_in_use
	rm -f "$box/state/account-process"
	printf 'olivares:300000:65536\nother:400000:65536\nolivares:500000:1000\n' >"$box/etc/subuid"
	: >"$box/state/refuse-gids"
	accounts_before=$(accounts_now)
	run new preinstall.sh "$pre"
	refused_unchanged

	case_id="6j $fmt absent /etc/subuid and /etc/subgid, the gid range refused: neither file nor a backup of it is left"
	new_box "accounts-subids-no-new-file-$fmt"; accounts_absent
	rm -f "$box/etc/subuid" "$box/etc/subgid"
	: >"$box/state/refuse-gids"
	accounts_before=$(accounts_now)
	run new preinstall.sh "$pre"
	refused_unchanged

	case_id="6j $fmt an account only a directory service answers for, fresh install: refused"
	new_box "accounts-nss-fresh-$fmt"
	: >"$box/etc/passwd"; : >"$box/etc/group"
	printf 'olivares:x:990:990:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\n' >"$box/state/nss-passwd"
	printf 'olivares:x:990:\n' >"$box/state/nss-group"
	run new preinstall.sh "$pre"
	refused_with accounts-not-local

	case_id="6j $fmt an account only a directory service answers for, upgrade of a data directory it owns: accepted"
	new_box "accounts-nss-upgrade-$fmt"
	seed_install "$fmt" new || continue
	me=$(id -u)
	: >"$box/etc/passwd"; : >"$box/etc/group"
	printf 'olivares:x:%s:%s:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\n' "$me" "$me" >"$box/state/nss-passwd"
	printf 'olivares:x:%s:\n' "$me" >"$box/state/nss-group"
	mkdir -p "$box/var/lib/olivares/public"
	run new preinstall.sh "$up" 1.0.1
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qE '^(groupadd|useradd|systemd-sysusers) ' "$box/calls"; then not_ok "$case_id: an account was created"
	else ok "$case_id"; fi

	case_id="6j $fmt an account olivares with uid 0: refused"
	new_box "accounts-root-$fmt"
	printf 'olivares:x:0:0:Olivares AI:/var/lib/olivares:/usr/sbin/nologin\n' >"$box/etc/passwd"
	run new preinstall.sh "$pre"
	refused_with accounts-root

	case_id="6j $fmt an existing account with another primary group and shell: accepted, nothing created"
	new_box "accounts-other-group-$fmt"
	printf 'olivares:x:996:995::/var/lib/olivares:/bin/bash\n' >"$box/etc/passwd"
	printf 'svcgrp:x:995:\nolivares:x:994:\n' >"$box/etc/group"
	run new preinstall.sh "$pre"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qE '^(groupadd|useradd|systemd-sysusers) ' "$box/calls"; then not_ok "$case_id: an account was created"
	else ok "$case_id"; fi

	case_id="6j $fmt an existing account whose home is not the data directory, fresh install: refused, naming usermod"
	new_box "accounts-other-home-$fmt"
	printf 'olivares:x:996:996::/home/olivares:/bin/bash\n' >"$box/etc/passwd"
	printf 'olivares:x:996:\n' >"$box/etc/group"
	run new preinstall.sh "$pre"
	if grep -qF "sudo usermod --home $box/var/lib/olivares olivares" "$last_out.stderr"; then refused_with accounts-home
	else not_ok "$case_id: the fix is not named: $(tr '\n' ' ' <"$last_out.stderr")"; fi

	case_id="6j $fmt an account whose home is not the data directory, upgrade of a data directory it owns: accepted"
	new_box "accounts-other-home-upgrade-$fmt"
	seed_install "$fmt" new || continue
	me=$(id -u)
	printf 'olivares:x:%s:%s::/home/olivares:/bin/bash\n' "$me" "$me" >"$box/etc/passwd"
	printf 'olivares:x:%s:\n' "$me" >"$box/etc/group"
	mkdir -p "$box/var/lib/olivares/public"
	run new preinstall.sh "$up" 1.0.1
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc: $(tr '\n' ' ' <"$last_out.stderr")"
	elif grep -qE '^(groupadd|useradd|systemd-sysusers|usermod) ' "$box/calls"; then not_ok "$case_id: the account was changed"
	else ok "$case_id"; fi
done

# --- 6h. an RPM that replaces another package of the family keeps the service's state -----------
# "dnf swap olivares olivares-business", and back for a downgrade, is one RPM transaction, run in
# rpm's order: the new package's %pre 1, the unpack, its %post 1, then the replaced package's %preun 0
# and %postun 0 (the files the new package also owns stay), then the new package's %posttrans, when
# the recipe ships one (packages.json rpm.scripts.posttrans). Measured on AlmaLinux 10.2 with SELinux
# enforcing, 2026-12-06: without a %posttrans the swap ends with olivares stopped and disabled, after
# the new %post printed "installed and started". The new %pre sees the replacement by the unit the
# other package installed, whatever the unit's state and whether the package state is still there.
posttrans=$(python3 -I - "$root/packaging/nfpm/packages.json" <<'PY'
import json, sys
path = json.load(open(sys.argv[1]))["nfpms"][0].get("rpm", {}).get("scripts", {}).get("posttrans", "")
print(path.rsplit("/", 1)[-1] if path.startswith("packaging/nfpm/") else path)
PY
)
# rpm_swap OLD-SIDE: the transaction over an installed package whose scripts are OLD-SIDE's.
rpm_swap() {
	swap_rcs=
	run new preinstall.sh 1; swap_rcs="$swap_rcs pre=$last_rc"
	ship rpm
	run new postinstall.sh 1; swap_rcs="$swap_rcs post=$last_rc"; swap_post=$last_out
	run "$1" preremove.sh 0; swap_rcs="$swap_rcs preun=$last_rc"
	run "$1" postremove.sh 0; swap_rcs="$swap_rcs postun=$last_rc"
	swap_line_erased=$(wc -l <"$box/calls")
	swap_trans=
	if [[ -n "$posttrans" ]]; then
		run new "$posttrans" 1; swap_rcs="$swap_rcs posttrans=$last_rc"; swap_trans=$last_out
	fi
}
swap_rcs_ok() { [[ "$swap_rcs" != *=[1-9]* ]]; }
# The calls after the replaced package's erase: what the %posttrans did.
after_erase() { sed -n "$((swap_line_erased + 1)),\$p" "$box/calls"; }
set_linger() { # yes|no: logind's file for the service account, as loginctl keeps it
	printf '%s\n' "$1" >"$box/state/linger"
	mkdir -p "$box/var/lib/systemd/linger"
	if [[ "$1" == yes ]]; then : >"$box/var/lib/systemd/linger/olivares"; else rm -f "$box/var/lib/systemd/linger/olivares"; fi
}
swap_box() { # NAME SIDE ENABLED ACTIVE: an installed, running system, accounts created by the package
	new_box "$1"
	seed_install rpm "$2" || return 1
	# A package of the contract keeps root's install-state there; a ccf7ea20 package keeps no package state.
	if [[ -d "$box/var/lib/olivares-package" ]]; then
		v1_record install-state "$host_boot" group_created=true user_created=true >"$box/var/lib/olivares-package/install-state"
	fi
	sed -i 's/"user_created": false/"user_created": true/; s/"group_created": false/"group_created": true/' "$box/$M"
	set_linger yes
	printf 'running\n' >"$box/state/system-state"
	set_state "$3" "$4"
}
package_state_back() { # the package state the %post wrote, in place again for the manifest in place
	local marker="$box/var/lib/olivares-package/scripts-contract" is_file="$box/var/lib/olivares-package/install-state"
	grep -qx 'user_created=true' "$is_file" 2>/dev/null && grep -qx 'group_created=true' "$is_file" &&
		[[ "$(sed -n 1p "$marker" 2>/dev/null)" == upgrade-dispatch-v1 ]] &&
		[[ "$(sed -n 's/^manifest_ino=//p' "$marker")" == "$(stat -c %i "$box/$M")" ]]
}

case_id="6h rpm swap: the placed manifest has the policy's SELinux label with no policy package in the transaction"
if swap_box swap-manifest-label new enabled active; then
	rm -f "$box"/state/label-*
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(manifest_label)" != "$policy_label" ]]; then not_ok "$case_id: the manifest has $(manifest_label) label, want $policy_label"
	else ok "$case_id"; fi
fi
case_id="6h rpm swap of a running, enabled olivares: enabled and running again, nothing claimed early"
if swap_box swap-running new enabled active; then
	rpm_swap new
	is_file="$box/var/lib/olivares-package/install-state"
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != enabled/active ]]; then
		not_ok "$case_id: state $(state) after the swap, want enabled/active (%posttrans: ${posttrans:-none in the recipe})"
	elif grep -Fq 'installed and started' "$swap_post.stdout"; then
		not_ok "$case_id: the %post claims a start that the replaced package's %preun undoes"
	elif ! grep -qx 'systemctl restart olivares' <(after_erase); then
		not_ok "$case_id: the service was not restarted after the erase: $(after_erase | tr '\n' ';' | sed "s|$box||g")"
	elif [[ "$(grep -c '^systemctl restart olivares$' "$box/calls")" -ne 1 ]]; then
		not_ok "$case_id: the service was restarted more than once: $(grep '^systemctl ' "$box/calls" | tr '\n' ';')"
	elif ! grep -Fqx 'Olivares AI installed and started.' "$swap_trans.stdout"; then
		not_ok "$case_id: the %posttrans does not say started: $(tr '\n' '|' <"$swap_trans.stdout")"
	elif [[ "$(cat "$box/state/linger")" != yes ]]; then not_ok "$case_id: the account's user manager (linger) was not given back"
	elif ! package_state_back; then
		not_ok "$case_id: the package state was not restored: $(tr '\n' ' ' <"$is_file" 2>/dev/null)"
	elif [[ -e "$box/run/olivares.pkg-replaced" || -e "$box/run/olivares.pkg-erased" ]]; then not_ok "$case_id: a record was left in /run"
	elif ! want_fields "$case_id" "$(lineof posttrans)" format=rpm action=replace result=ok prior=active; then :
	elif ! v1ok "$box/$P" "$is_file"; then not_ok "$case_id: records-v1 refuses what was written: $(cat "$box/v1check.err")"
	else ok "$case_id"; fi

	# zypper runs %posttrans under "rpm -vv", which starts the shell with -x, and drops only the lines that begin with
	# "+ " (libzypp, RpmDb::runposttrans): the trace of a command substitution begins with "++ " and reached the person.
	case_id="6h the %posttrans traced as zypper runs it shows no trace line"
	run_sh='sh -x' run new "${posttrans:-postinstall.sh}" 1
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
	elif grep -v '^+ ' "$last_out.stderr" | grep -q .; then not_ok "$case_id: $(grep -v '^+ ' "$last_out.stderr" | head -3 | tr '\n' '|')"
	else ok "$case_id"; fi

	case_id="6h a plain dnf upgrade after the swap restarts as an upgrade does; the %posttrans adds nothing"
	: >"$box/calls"
	run new preinstall.sh 2; run new postinstall.sh 2; up_post=$last_out
	run new preremove.sh 1; run new postremove.sh 1
	before=$(mutations)
	run new "${posttrans:-postinstall.sh}" 1; up_trans=$last_out
	if [[ -z "$posttrans" ]]; then not_ok "$case_id: the recipe ships no %posttrans"
	elif [[ "$last_rc" -ne 0 || -s "$up_trans.stdout" ]]; then not_ok "$case_id: the %posttrans ran or printed on an upgrade (rc=$last_rc)"
	elif [[ "$(mutations)" != "$before" ]]; then not_ok "$case_id: the %posttrans changed the service on an upgrade"
	elif ! grep -q '^systemctl try-restart olivares' <<<"$before"; then
		not_ok "$case_id: the upgrade did not restart the service (the contract marker was lost in the swap?): $(tr '\n' '|' <"$up_post.stdout")"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state)"
	else ok "$case_id"; fi

	case_id="6h dnf remove after the swap still stops and disables"
	if [[ "$(state)" != enabled/active || "$(cat "$box/state/linger")" != yes ]]; then
		not_ok "$case_id: before the remove olivares is $(state) with linger $(cat "$box/state/linger"), want enabled/active with linger yes"
	else
		: >"$box/calls"
		run new preremove.sh 0; rm_rc=$last_rc; unship; run new postremove.sh 0
		if [[ "$rm_rc" -ne 0 || "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$rm_rc/$last_rc"
		elif [[ "$(state)" != disabled/inactive ]]; then not_ok "$case_id: state $(state), want disabled/inactive"
		elif [[ "$(cat "$box/state/linger")" != no ]]; then not_ok "$case_id: the removal kept the account's user manager"
		elif [[ -e "$box/var/lib/olivares-package" ]]; then not_ok "$case_id: the removal kept the package state"
		elif [[ -e "$box/run/olivares.pkg-erased" || -e "$box/run/olivares.pkg-replaced" ]]; then not_ok "$case_id: the removal left a record in /run"
		elif grep -Fq 'provides olivares' "$last_out.stdout"; then not_ok "$case_id: a removal was taken for a replacement"
		else ok "$case_id"; fi
	fi
fi

# The replaced package's scripts may be older than the contract (ccf7ea20 keeps no marker).
case_id="6h rpm swap over a package with pre-contract scripts: enabled and running again"
if swap_box swap-old old enabled active; then
	rpm_swap old
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif grep -Fq 'installed and started' "$swap_post.stdout"; then not_ok "$case_id: the %post claims a start"
	else ok "$case_id"; fi
fi

# The package state may be gone while the product stays installed: a swap by a package without the
# %posttrans emptied it and left olivares disabled and stopped. The %pre still sees the replacement:
# nothing starts, nothing is claimed, and the package state comes back.
for prior in disabled/inactive masked/inactive; do
	case_id="6h rpm swap without the package state keeps $prior: nothing starts or is claimed, the package state comes back"
	swap_box "swap-nostate-${prior/\//-}" new "${prior%/*}" "${prior#*/}" || continue
	rm -f "$box/var/lib/olivares-package/scripts-contract" "$box/var/lib/olivares-package/install-state"
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != "$prior" ]]; then not_ok "$case_id: state $(state), want $prior"
	elif grep -Eq '^systemctl (start|restart|enable --now)' "$box/calls"; then
		not_ok "$case_id: the service was started: $(grep '^systemctl ' "$box/calls" | tr '\n' ';')"
	elif grep -Fq 'installed and started' "$swap_post.stdout" "$swap_trans.stdout"; then not_ok "$case_id: \"installed and started\" is claimed"
	elif grep -Fq 'Start it:' "$swap_post.stdout"; then not_ok "$case_id: the %post printed a fresh install's steps: $(tr '\n' '|' <"$swap_post.stdout")"
	elif ! grep -Fq "olivares was $prior" "$swap_post.stdout"; then not_ok "$case_id: the %post does not say the state it saw: $(tr '\n' '|' <"$swap_post.stdout")"
	elif [[ "$(sed -n 1p "$box/var/lib/olivares-package/scripts-contract" 2>/dev/null)" != upgrade-dispatch-v1 ||
		! -f "$box/var/lib/olivares-package/install-state" ]]; then not_ok "$case_id: the package state did not come back"
	elif [[ "$prior" == masked/* ]] && ! grep -Fq 'masked' "$swap_trans.stdout"; then not_ok "$case_id: the mask is not said"
	else ok "$case_id"; fi
done

# Every prior state comes back as it was, and "started" is said only for a service that runs. A
# masked unit that ran is stopped by the replaced package's %preun and is never started again.
for prior in enabled/active disabled/active enabled/inactive disabled/inactive enabled/failed masked/inactive masked/active static/active; do
	case_id="6h rpm swap keeps $prior"
	swap_box "swap-${prior/\//-}" new "${prior%/*}" "${prior#*/}" || continue
	rpm_swap new
	want=$prior
	case "$prior" in */failed | masked/active) want=${prior%/*}/inactive ;; esac
	started=no
	case "$prior" in masked/*) ;; */active) started=yes ;; esac
	said=no
	grep -Fq 'installed and started' "$swap_post.stdout" "${swap_trans:-$swap_post}.stdout" && said=yes
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != "$want" ]]; then not_ok "$case_id: state $(state), want $want"
	elif [[ "$said" != "$started" ]]; then not_ok "$case_id: \"installed and started\" said=$said, running=$started"
	elif [[ "$started" == no ]] && grep -Eq '^systemctl (start|restart|enable --now)' <(after_erase); then
		not_ok "$case_id: the %posttrans started a service that did not run before"
	elif [[ "$prior" == masked/* ]] && ! grep -Fq 'masked' "$swap_trans.stdout"; then not_ok "$case_id: the mask is not said"
	elif [[ "$started" == no && "$prior" != masked/* ]] && ! grep -Fq 'sudo systemctl start olivares' "$swap_trans.stdout"; then
		not_ok "$case_id: no start instruction: $(tr '\n' '|' <"$swap_trans.stdout")"
	else ok "$case_id"; fi
done

case_id="6h rpm swap keeps a user manager the administrator turned off (linger no) off"
if swap_box swap-linger-off new enabled active; then
	set_linger no
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif [[ "$(cat "$box/state/linger")" != no ]] || grep -q '^loginctl enable-linger' "$box/calls"; then
		not_ok "$case_id: the swap turned the account's user manager on again"
	else ok "$case_id"; fi
fi

case_id="6h rpm swap on the appliance: the package state and the user manager come back; only the bridge enables and starts"
if swap_box swap-appliance new enabled active; then
	appliance
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif grep -Eq '^systemctl (enable|start|restart|try-restart|reload-or-restart)( |$)' "$box/calls"; then
		not_ok "$case_id: a package script enabled or started the product: $(grep '^systemctl ' "$box/calls" | tr '\n' ';')"
	elif ! package_state_back; then not_ok "$case_id: the package state did not come back"
	elif [[ "$(cat "$box/state/linger")" != yes ]]; then not_ok "$case_id: the account's user manager (linger) did not come back"
	elif [[ -e "$box/run/olivares.pkg-replaced" ]]; then not_ok "$case_id: the replacement record was left in /run"
	elif ! grep -Fq 'package phase owner' "$swap_post.stdout"; then not_ok "$case_id: the %post did not print the appliance notice"
	elif [[ -s "$swap_trans.stdout" ]]; then not_ok "$case_id: the %posttrans printed on the appliance: $(tr '\n' '|' <"$swap_trans.stdout")"
	elif ! want_fields "$case_id" "$(lineof posttrans)" format=rpm action=replace result=ok; then :
	else ok "$case_id"; fi
fi

case_id="6h rpm swap where systemctl is missing (a minimal container): both stages of the record are well-formed, and no empty state is said"
if swap_box swap-no-systemctl new enabled active; then
	rm -f "$box/bin/systemctl"
	mkdir -p "$box/sys"
	for f in /usr/bin/* /bin/*; do
		b=${f##*/}
		[[ "$b" == systemctl || -e "$box/sys/$b" ]] || ln -s "$f" "$box/sys/$b"
	done
	sys_path="$box/sys"
	run new preinstall.sh 1; pre_rc=$last_rc
	cp "$box/run/olivares.pkg-replaced" "$box/replaced.pre" 2>/dev/null || true
	ship rpm
	run new postinstall.sh 1; post_rc=$last_rc; post_out=$last_out
	cp "$box/run/olivares.pkg-replaced" "$box/replaced.post" 2>/dev/null || true
	sys_path=
	if [[ "$pre_rc$post_rc" != 00 ]]; then not_ok "$case_id: rc=$pre_rc/$post_rc: $(tr '\n' ' ' <"$post_out.stderr")"
	elif [[ ! -f "$box/replaced.pre" || ! -f "$box/replaced.post" ]]; then not_ok "$case_id: a stage of the replacement record was not written"
	elif ! grep -qx 'stage=preinstall' "$box/replaced.pre" || ! grep -qx 'stage=postinstall' "$box/replaced.post"; then
		not_ok "$case_id: the stages are not named: $(grep stage= "$box/replaced.pre" "$box/replaced.post" | tr '\n' ' ')"
	elif ! grep -qx 'enabled=unknown' "$box/replaced.post" || ! grep -qx 'active=unknown' "$box/replaced.post"; then
		not_ok "$case_id: want enabled=unknown and active=unknown: $(tr '\n' ' ' <"$box/replaced.post")"
	elif ! python3 "$checker" "$box/replaced.pre" "$box/replaced.post" 2>"$box/v1check.err"; then
		not_ok "$case_id: records-v1 refuses the record: $(cat "$box/v1check.err")"
	elif grep -Fq 'olivares was /' "$post_out.stdout"; then not_ok "$case_id: the %post says «olivares was /»"
	else ok "$case_id"; fi
fi

# The replaced package's own %preun and %postun restore the state when the incoming package has no
# %posttrans (a package older than it: the swap back to a published 1.0.0) and when this package is
# erased alone after a swap that was interrupted once the other package was installed (dnf then
# sees that package installed and repeats only the erase). Both leave the unit on disk: the
# %postun sees that another package provides it and puts back what its %preun recorded.
case_id="6h rpm swap to a package without the %pre record or the %posttrans: the replaced package's %postun restores the state"
if swap_box swap-to-older new enabled active; then
	ship rpm
	run new postinstall.sh 1; r1=$last_rc   # the incoming %post sees no record: a fresh install's
	run new preremove.sh 0; r2=$last_rc
	line_preun=$(wc -l <"$box/calls")
	run new postremove.sh 0; r3=$last_rc; postun_out=$last_out
	after_preun=$(sed -n "$((line_preun + 1)),\$p" "$box/calls")
	if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3: $(tr '\n' ' ' <"$postun_out.stderr")"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif ! grep -qx 'systemctl restart olivares' <<<"$after_preun"; then
		not_ok "$case_id: the %postun did not restart olivares: $(tr '\n' ';' <<<"$after_preun" | sed "s|$box||g")"
	elif [[ "$(cat "$box/state/linger")" != yes ]]; then not_ok "$case_id: the account's user manager (linger) did not come back"
	elif ! package_state_back; then not_ok "$case_id: the %postun removed the package state of the package that stays"
	elif [[ -e "$box/run/olivares.pkg-erased" ]]; then not_ok "$case_id: the erase record was left in /run"
	elif ! grep -Fq 'olivares runs again' "$postun_out.stdout"; then not_ok "$case_id: the %postun does not say it: $(tr '\n' '|' <"$postun_out.stdout")"
	elif ! v1ok "$box/$P"; then not_ok "$case_id: records-v1 refuses pkg-phases: $(cat "$box/v1check.err")"
	else ok "$case_id"; fi
fi

for prior in enabled/active disabled/inactive masked/inactive; do
	case_id="6h an interrupted rpm swap repeated as the erase alone keeps $prior"
	swap_box "swap-interrupted-${prior/\//-}" new "${prior%/*}" "${prior#*/}" || continue
	# The interrupted transaction, by another package manager process: the new package installed,
	# its %post done, the replaced package not erased and the %posttrans never run.
	( run new preinstall.sh 1; ship rpm; run new postinstall.sh 1 )
	stale=no; [[ -e "$box/run/olivares.pkg-replaced" ]] && stale=yes
	: >"$box/calls"
	run new preremove.sh 0; r1=$last_rc
	run new postremove.sh 0; r2=$last_rc; postun_out=$last_out
	started=no; [[ "$prior" == enabled/active ]] && started=yes
	if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc=$r1/$r2: $(tr '\n' ' ' <"$postun_out.stderr")"
	elif [[ "$stale" != yes ]]; then not_ok "$case_id: the interrupted transaction left no replacement record to ignore"
	elif [[ "$(state)" != "$prior" ]]; then not_ok "$case_id: state $(state), want $prior"
	elif [[ "$started" == yes ]] && ! grep -qx 'systemctl restart olivares' "$box/calls"; then
		not_ok "$case_id: olivares was not restarted on the package that stays"
	elif [[ "$started" == no ]] && grep -Eq '^systemctl (start|restart|enable --now)' "$box/calls"; then
		not_ok "$case_id: a service that did not run was started"
	elif [[ "$(cat "$box/state/linger")" != yes ]]; then not_ok "$case_id: the account's user manager (linger) did not come back"
	elif ! package_state_back; then not_ok "$case_id: the package state of the package that stays was removed"
	elif [[ -e "$box/run/olivares.pkg-erased" || -e "$box/run/olivares.pkg-replaced" ]]; then not_ok "$case_id: a record was left in /run"
	elif [[ "$prior" == masked/* ]] && ! grep -Fq 'masked' "$postun_out.stdout"; then not_ok "$case_id: the mask is not said"
	else ok "$case_id"; fi
done

case_id="6h the erase alone on the appliance: the user manager and the package state stay; only the bridge enables and starts"
if swap_box swap-interrupted-appliance new enabled active; then
	appliance
	( run new preinstall.sh 1; ship rpm; run new postinstall.sh 1 )
	: >"$box/calls"
	run new preremove.sh 0; r1=$last_rc
	run new postremove.sh 0; r2=$last_rc; postun_out=$last_out
	if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc=$r1/$r2"
	elif grep -Eq '^systemctl (enable|start|restart|try-restart|reload-or-restart)( |$)' "$box/calls"; then
		not_ok "$case_id: a package script enabled or started the product: $(grep '^systemctl ' "$box/calls" | tr '\n' ';')"
	elif [[ "$(cat "$box/state/linger")" != yes ]]; then not_ok "$case_id: the account's user manager (linger) did not come back"
	elif ! package_state_back; then not_ok "$case_id: the package state of the package that stays was removed"
	else ok "$case_id"; fi
fi

case_id="6h a restart that fails is said, never \"started\""
if swap_box swap-start-fails new enabled active; then
	: >"$box/state/start-fails"
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif grep -Fq 'installed and started' "$swap_post.stdout" "$swap_trans.stdout"; then not_ok "$case_id: \"started\" is claimed"
	elif ! grep -Fq 'journalctl -u olivares' "$swap_trans.stderr"; then not_ok "$case_id: the failure is not said"
	elif [[ "$(state)" != enabled/failed ]]; then not_ok "$case_id: state $(state), want enabled/failed"
	else ok "$case_id"; fi
fi

case_id="6h without a running systemd (an image build) the enablement comes back and nothing starts"
if swap_box swap-offline new enabled active; then
	printf 'offline\n' >"$box/state/system-state"
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state $(state), want enabled/inactive"
	elif grep -Eq '^systemctl (start|restart)' <(after_erase); then not_ok "$case_id: a start without a running systemd"
	elif grep -Fq 'installed and started' "$swap_trans.stdout"; then not_ok "$case_id: \"started\" is claimed"
	else ok "$case_id"; fi
fi

case_id="6h a replacement record of another transaction is dropped and changes nothing"
if swap_box swap-stale new enabled active; then
	run new preinstall.sh 1
	ship rpm
	run new postinstall.sh 1
	if ! grep -qx 'stage=postinstall' "$box/run/olivares.pkg-replaced" 2>/dev/null; then
		not_ok "$case_id: the %post wrote no replacement record to make stale"
	else
		sed -i 's/^ppid=.*/ppid=1/' "$box/run/olivares.pkg-replaced"
		set_state disabled inactive
		: >"$box/calls"
		run new "${posttrans:-postinstall.sh}" 1
		if [[ -z "$posttrans" ]]; then not_ok "$case_id: the recipe ships no %posttrans"
		elif [[ "$last_rc" -ne 0 || -n "$(mutations)" || -s "$last_out.stdout" ]]; then
			not_ok "$case_id: rc=$last_rc, it acted on another transaction's record: $(mutations | tr '\n' ';')"
		elif [[ -e "$box/run/olivares.pkg-replaced" ]]; then not_ok "$case_id: the stale record was kept"
		else ok "$case_id"; fi
	fi
fi

for fresh in fresh-running fresh-offline; do
	case_id="6h a fresh rpm install ($fresh) is the %post's alone; the %posttrans only prints the next steps"
	new_box "swap-$fresh"
	[[ "$fresh" == fresh-offline ]] || printf 'running\n' >"$box/state/system-state"
	run new preinstall.sh 1
	ship rpm
	run new postinstall.sh 1; fresh_post=$last_out
	before=$(mutations)
	want=disabled/inactive; [[ "$fresh" == fresh-offline ]] || want=enabled/active
	run new "${posttrans:-postinstall.sh}" 1
	if [[ -z "$posttrans" ]]; then not_ok "$case_id: the recipe ships no %posttrans"
	elif [[ "$last_rc" -ne 0 || "$(mutations)" != "$before" ]]; then
		not_ok "$case_id: the %posttrans acted on a fresh install (rc=$last_rc)"
	elif ! tail -n 1 "$last_out.stdout" | grep -Eq "$token_line"; then not_ok "$case_id: the next steps are not its last lines"
	elif [[ -e "$box/run/olivares.pkg-replaced" ]]; then not_ok "$case_id: a fresh install wrote a replacement record"
	elif [[ "$(state)" != "$want" ]]; then not_ok "$case_id: state $(state), want $want"
	elif grep -Fq 'Olivares AI installed' "$fresh_post.stdout"; then not_ok "$case_id: the %post printed the closing message too"
	elif [[ "$want" == enabled/active ]] && ! grep -Fq 'installed and started' "$last_out.stdout"; then
		not_ok "$case_id: the %post no longer starts a fresh install"
	else ok "$case_id"; fi
done

case_id="6h packages.json gives the rpm, and only the rpm, the %posttrans"
if python3 -I - "$root/packaging/nfpm/packages.json" <<'PY'
import json, sys
nfpms = json.load(open(sys.argv[1]))["nfpms"]
assert nfpms[0]["rpm"] == {"scripts": {"posttrans": "packaging/nfpm/rpm-posttrans.sh"}}
assert all("posttrans" not in json.dumps(n.get(k, {})) for n in nfpms for k in ("scripts", "overrides", "apk", "archlinux"))
assert "rpm" not in nfpms[1]
PY
then ok "$case_id"; else not_ok "$case_id: packages.json does not wire packaging/nfpm/rpm-posttrans.sh as the rpm's %posttrans"; fi

# --- 6i. rpm %pre after a policy module SELinux refused -----------------------------
# olivares-selinux installs before this package in a transaction and exits 1 when the store does not hold its module
# at 200 (semodule -lfull -m: the sha256 of the CIL it was given, which the package ships in
# /usr/share/olivares-selinux/olivares.cil.sha256). dnf 4 completes a transaction whose %post failed, so the product's
# %pre refuses it: an install fails and an upgrade keeps the installed engine. The store is not read while it lacks
# container or pasta (openSUSE installs them in %posttrans, and olivares-selinux's own %posttrans fails there), nor
# where the policy package ships no checksum (an older one, or none).
shipped_sum=$(printf 'olivares module' | sha256sum | cut -d ' ' -f 1)
selinux_box() { # name store-lines checksum-file(yes|no)
	new_box "selinux-$1"
	printf '%b' "$2" >"$box/state/store"
	mkdir -p "$box/usr/share/olivares-selinux"
	[[ "$3" == no ]] || printf '%s\n' "$shipped_sum" >"$box/usr/share/olivares-selinux/olivares.cil.sha256"
	cat >"$box/bin/semodule" <<'STUB'
#!/bin/sh
printf 'semodule %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
case "$*" in
"-s targeted -lfull -m") cat "$OLIVARES_TEST_BOX/state/store" ;;
*) echo "unexpected semodule $*" >&2; exit 64 ;;
esac
STUB
	chmod 0755 "$box/bin/semodule"
	accounts_absent
}
deps="200 container cil sha256:$(printf c | sha256sum | cut -d ' ' -f 1)\n200 pasta cil sha256:$(printf p | sha256sum | cut -d ' ' -f 1)\n"
for cell in "refused|$deps|yes|1 2|1" "kept-the-previous-module|${deps}200 olivares cil sha256:$(printf old | sha256sum | cut -d ' ' -f 1)\n|yes|1 2|1" \
	"loaded|${deps}200 olivares cil sha256:$shipped_sum\n|yes|1 2|0" \
	"overridden-at-400|${deps}400 olivares cil sha256:$(printf admin | sha256sum | cut -d ' ' -f 1)\n200 olivares cil sha256:$shipped_sum\n|yes|1 2|0" \
	"without-container-or-pasta|200 container cil sha256:0\n|yes|1 2|0" "no-checksum|$deps|no|1 2|0" \
	"deb|$deps|yes|install|0"; do
	IFS='|' read -r name store sum calls want <<<"$cell"
	for call in $calls; do
		case_id="6i %pre $call after olivares-selinux: $name"
		selinux_box "$name-$call" "$store" "$sum"
		if [[ "$call" == install ]]; then run new preinstall.sh install; else run new preinstall.sh "$call"; fi
		if [[ "$last_rc" -ne "$want" ]]; then not_ok "$case_id: rc=$last_rc, want $want: $(cat "$last_out.stderr")"
		elif [[ "$want" -eq 1 ]] && ! grep -Fq 'refused: selinux-module-refused — SELinux refused the policy module olivares' "$last_out.stderr"; then
			not_ok "$case_id: the refusal does not name the module: $(cat "$last_out.stderr")"
		elif [[ "$want" -eq 1 ]] && { [[ -n "$(mutations)" ]] || grep -qE '^(groupadd|useradd) ' "$box/calls"; }; then
			not_ok "$case_id: a refused %pre changed the host: $(grep -E '^(systemctl|groupadd|useradd) ' "$box/calls" | tr '\n' ';')"
		elif [[ "$name" == deb || "$name" == no-checksum ]] && grep -q '^semodule' "$box/calls"; then
			not_ok "$case_id: the store was read"
		else ok "$case_id"; fi
	done
done
# --- 6j. edition swaps (apt/deb, dnf/rpm, zypper/rpm) and same-version reinstalls -------------
# Models each package manager's measured transaction order:
#   - apt (deb): removes old package (prerm/postrm remove) BEFORE unpacking and configuring new.
#   - dnf (rpm): runs new %pre 1, unpacks, new %post 1, erases old %preun 0/%postun 0, then new %posttrans.
#   - zypper (rpm, Conflicts without Obsoletes): removes old in rpm subprocess 1 (%preun 0/%postun 0),
#     then installs new in rpm subprocess 2 (%pre 1, unpack, %post 1).
# None of these refuses in preinstall.sh (which would leave neither edition installed on apt/dnf).
# Accepted swaps publish and relabel upgrade-snapshot.if-needed.* before starting olivares.
# Manual PostgreSQL swaps lacking --admin-dsn or pg_dump leave one edition installed, snapshot
# requested, service cleanly stopped, and print one recovery message naming the cause and start act.

make_no_pgdump_path() {
	local d="$box/no-pgdump-bin" cmd src
	mkdir -p "$d"
	for cmd in sh awk base64 cat chmod chown cp cut date dirname getent grep hostname id install ln mkdir mktemp mv printf readlink rm sed sha256sum sleep stat sync tr uname wc; do
		src=$(command -v "$cmd" 2>/dev/null || true)
		[[ -n "$src" ]] && ln -sf "$src" "$d/$cmd"
	done
	printf '%s\n' "$d"
}

case_id="6j rpm (dnf) swap accepted (SQLite): publishes and relabels upgrade-snapshot.if-needed even if replaced %postun wipes package state"
if swap_box swap-snapshot-legacy-postun new enabled active; then
	run new preinstall.sh 1; r1=$last_rc
	ship rpm
	run new postinstall.sh 1; r2=$last_rc
	run new preremove.sh 0; r3=$last_rc
	# Simulate published 1.0.0 %postun wiping /var/lib/olivares-package completely.
	rm -rf "$box/var/lib/olivares-package"
	: >"$box/calls"
	run new "$posttrans" 1; r4=$last_rc
	req_val=$(cat "$box/var/lib/olivares-package/upgrade-snapshot" 2>/dev/null || true)
	mv_line=$(grep -nE "^mv .* $box/var/lib/olivares-package/upgrade-snapshot\$" "$box/calls" | tail -1 | cut -d: -f1 || true)
	rc_line=$(grep -nE "^restorecon .*$box/var/lib/olivares-package/upgrade-snapshot\$" "$box/calls" | tail -1 | cut -d: -f1 || true)
	rs_line=$(grep -n '^systemctl restart olivares$' "$box/calls" | tail -1 | cut -d: -f1 || true)
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ "$req_val" != upgrade-snapshot.if-needed.* ]]; then not_ok "$case_id: snapshot request='$req_val', want upgrade-snapshot.if-needed.*"
	elif [[ -z "$mv_line" || -z "$rc_line" || -z "$rs_line" ]]; then not_ok "$case_id: missing mv ($mv_line), restorecon ($rc_line), or restart ($rs_line)"
	elif (( rc_line < mv_line || rs_line < rc_line )); then not_ok "$case_id: wrong order mv=$mv_line restorecon=$rc_line restart=$rs_line"
	else ok "$case_id"; fi
fi

case_id="6j rpm (dnf) swap accepted (PostgreSQL with --admin-dsn and pg_dump): publishes upgrade-snapshot.if-needed and restarts"
if swap_box swap-dnf-pg-ok new enabled active; then
	printf 'OLIVARES_EXTRA_ARGS="%s%s"\n' "$pgx" "$adm" >"$box/$E"
	printf '#!/bin/sh\nexit 0\n' >"$box/bin/pg_dump" && chmod 0755 "$box/bin/pg_dump"
	run new preinstall.sh 1; r1=$last_rc
	ship rpm
	run new postinstall.sh 1; r2=$last_rc
	run new preremove.sh 0; r3=$last_rc
	run new postremove.sh 0; r4=$last_rc
	: >"$box/calls"
	run new "$posttrans" 1; r5=$last_rc
	if [[ "$r1$r2$r3$r4$r5" != 00000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4/$r5"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
	elif ! grep -Fq 'installed and started' "$last_out.stdout"; then not_ok "$case_id: missing started confirmation"
	else ok "$case_id"; fi
fi

case_id="6j rpm (dnf) swap deferred (PostgreSQL without --admin-dsn): keeps new package installed, snapshot requested, service cleanly stopped, one recovery message"
if swap_box swap-dnf-pg-no-admin new enabled active; then
	printf 'OLIVARES_EXTRA_ARGS="%s"\n' "$pgx" >"$box/$E"
	printf '#!/bin/sh\nexit 0\n' >"$box/bin/pg_dump" && chmod 0755 "$box/bin/pg_dump"
	run new preinstall.sh 1; r1=$last_rc
	ship rpm
	run new postinstall.sh 1; r2=$last_rc
	run new preremove.sh 0; r3=$last_rc
	run new postremove.sh 0; r4=$last_rc
	: >"$box/calls"
	run new "$posttrans" 1; r5=$last_rc
	if [[ "$r1$r2$r3$r4$r5" != 00000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4/$r5"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request"
	elif [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state=$(state), want enabled/inactive"
	elif grep -Eq '^systemctl (restart|start) olivares$' "$box/calls"; then not_ok "$case_id: started olivares without --admin-dsn"
	elif grep -Fq 'installed and started' "$last_out.stdout"; then not_ok "$case_id: falsely claimed installed and started"
	elif ! grep -Fq -- '--admin-dsn' "$last_out.stderr" || ! grep -Fq 'sudo systemctl start olivares' "$last_out.stderr"; then
		not_ok "$case_id: recovery message incomplete: $(cat "$last_out.stderr")"
	else ok "$case_id"; fi
fi

case_id="6j rpm (dnf) swap deferred (PostgreSQL without pg_dump): keeps new package installed, snapshot requested, service cleanly stopped, one recovery message"
if swap_box swap-dnf-pg-no-pgdump new enabled active; then
	printf 'OLIVARES_EXTRA_ARGS="%s%s"\n' "$pgx" "$adm" >"$box/$E"
	no_pgd=$(make_no_pgdump_path)
	run new preinstall.sh 1; r1=$last_rc
	ship rpm
	run new postinstall.sh 1; r2=$last_rc
	run new preremove.sh 0; r3=$last_rc
	run new postremove.sh 0; r4=$last_rc
	: >"$box/calls"
	sys_path="$no_pgd"; run_sh=/bin/sh
	run new "$posttrans" 1; r5=$last_rc
	sys_path=; run_sh=
	if [[ "$r1$r2$r3$r4$r5" != 00000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4/$r5"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request"
	elif [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state=$(state), want enabled/inactive"
	elif grep -Eq '^systemctl (restart|start) olivares$' "$box/calls"; then not_ok "$case_id: started olivares without pg_dump"
	elif ! grep -Fq 'pg_dump' "$last_out.stderr" || ! grep -Fq 'sudo systemctl start olivares' "$last_out.stderr"; then
		not_ok "$case_id: recovery message incomplete: $(cat "$last_out.stderr")"
	else ok "$case_id"; fi
fi

case_id="6j rpm (zypper today) swap accepted (SQLite): removes old first, then installs new, publishes upgrade-snapshot.if-needed and starts"
new_box zypper-edition-swap-snapshot
if seed_install rpm new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	: >"$box/var/lib/olivares/olivares.db"
	# Zypper (Conflicts without Obsoletes) runs two separate rpm subprocesses: erase old, then install new.
	run new preremove.sh 0; r1=$last_rc
	unship
	run new postremove.sh 0; r2=$last_rc
	: >"$box/calls"
	run new preinstall.sh 1; r3=$last_rc
	ship rpm
	run new postinstall.sh 1; r4=$last_rc
	req_val=$(cat "$box/var/lib/olivares-package/upgrade-snapshot" 2>/dev/null || true)
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ "$req_val" != upgrade-snapshot.if-needed.* ]]; then not_ok "$case_id: snapshot request='$req_val', want upgrade-snapshot.if-needed.*"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
	else ok "$case_id"; fi
fi

case_id="6j deb (apt) swap accepted (SQLite): removes old first, publishes and relabels upgrade-snapshot.if-needed before starting"
new_box deb-edition-swap-snapshot
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	: >"$box/var/lib/olivares/olivares.db"
	run new preremove.sh remove; r1=$last_rc
	unship
	run new postremove.sh remove; r2=$last_rc
	: >"$box/calls"
	run new preinstall.sh install; r3=$last_rc
	ship deb
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postinstall.sh configure ''; r4=$last_rc; run_env=
	req_val=$(cat "$box/var/lib/olivares-package/upgrade-snapshot" 2>/dev/null || true)
	mv_line=$(grep -nE "^mv .* $box/var/lib/olivares-package/upgrade-snapshot\$" "$box/calls" | tail -1 | cut -d: -f1 || true)
	rc_line=$(grep -nE "^restorecon .*$box/var/lib/olivares-package/upgrade-snapshot\$" "$box/calls" | tail -1 | cut -d: -f1 || true)
	en_line=$(grep -n '^systemctl enable --now olivares$' "$box/calls" | tail -1 | cut -d: -f1 || true)
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ "$req_val" != upgrade-snapshot.if-needed.* ]]; then not_ok "$case_id: snapshot request='$req_val', want upgrade-snapshot.if-needed.*"
	elif [[ -z "$mv_line" || -z "$rc_line" || -z "$en_line" ]]; then not_ok "$case_id: missing mv ($mv_line), restorecon ($rc_line), or enable ($en_line)"
	elif (( rc_line < mv_line || en_line < rc_line )); then not_ok "$case_id: wrong order mv=$mv_line restorecon=$rc_line enable=$en_line"
	else ok "$case_id"; fi
fi

case_id="6j deb (apt) round-trip swap from rc state (preinst install OLD NEW + postinst configure OLD): enables and starts olivares"
new_box deb-edition-swap-roundtrip
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	: >"$box/var/lib/olivares/olivares.db"
	run new preremove.sh remove; r1=$last_rc
	unship
	run new postremove.sh remove; r2=$last_rc
	: >"$box/calls"
	# Real dpkg exports DPKG_MAINTSCRIPT_PACKAGE (never DPKG_MAINTSCRIPT_VERSION), passes NEW as
	# $3 to `preinst install OLD NEW`, and exposes NEW via dpkg-query during `postinst configure`.
	printf '1.0.6\n' >"$box/state/dpkg-version"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new preinstall.sh install 1.0.5 1.0.6; r3=$last_rc; run_env=
	ship deb
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postinstall.sh configure 1.0.5; r4=$last_rc; run_env=
	req_val=$(cat "$box/var/lib/olivares-package/upgrade-snapshot" 2>/dev/null || true)
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
	elif [[ "$req_val" != upgrade-snapshot.if-needed.* ]]; then not_ok "$case_id: snapshot request='$req_val', want upgrade-snapshot.if-needed.*"
	elif [[ -e "$box/run/olivares.pkg-deb-install" ]]; then not_ok "$case_id: /run/olivares.pkg-deb-install was left behind"
	else ok "$case_id"; fi
fi

case_id="6j deb abort-install clears /run/olivares.pkg-deb-install and a later upgrade keeps a disabled service disabled"
new_box deb-abort-install-marker
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state disabled inactive
	printf '1.0.6\n' >"$box/state/dpkg-version"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new preinstall.sh install 1.0.5 1.0.6; r1=$last_rc; run_env=
	had_marker=no; [[ -f "$box/run/olivares.pkg-deb-install" ]] && had_marker=yes
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postremove.sh abort-install 1.0.5 1.0.6; r2=$last_rc; run_env=
	left_after_abort=no; [[ -e "$box/run/olivares.pkg-deb-install" ]] && left_after_abort=yes
	: >"$box/calls"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postinstall.sh configure 1.0.5; r3=$last_rc; run_env=
	if [[ "$r1$r2$r3" != 000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3"
	elif [[ "$had_marker" != yes ]]; then not_ok "$case_id: preinst install wrote no marker"
	elif [[ "$left_after_abort" != no ]]; then not_ok "$case_id: postrm abort-install left /run/olivares.pkg-deb-install behind"
	elif [[ "$(state)" != disabled/inactive ]]; then not_ok "$case_id: state=$(state), want disabled/inactive"
	elif grep -Eq '^systemctl (enable|start|restart)' "$box/calls"; then not_ok "$case_id: upgrade enabled/started a disabled service: $(grep '^systemctl ' "$box/calls" | tr '\n' ';')"
	else ok "$case_id"; fi
fi

for mismatch in package version old; do
	case_id="6j deb stale /run/olivares.pkg-deb-install with mismatched $mismatch is ignored on configure OLD"
	new_box "deb-stale-marker-$mismatch"
	if seed_install deb new; then
		printf 'running\n' >"$box/state/system-state"
		set_state disabled inactive
		printf '1.0.6\n' >"$box/state/dpkg-version"
		case "$mismatch" in
			package) pre_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; pre_old=1.0.5; pre_new=1.0.6 ;;
			version) pre_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; pre_old=1.0.5; pre_new=1.0.7 ;;
			old)     pre_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; pre_old=1.0.4; pre_new=1.0.6 ;;
		esac
		run_env="$pre_env"; run new preinstall.sh install "$pre_old" "$pre_new"; r1=$last_rc; run_env=
		: >"$box/calls"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postinstall.sh configure 1.0.5; r2=$last_rc; run_env=
		if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc=$r1/$r2"
		elif [[ "$(state)" != disabled/inactive ]]; then not_ok "$case_id: state=$(state), want disabled/inactive"
		elif [[ -e "$box/run/olivares.pkg-deb-install" ]]; then not_ok "$case_id: stale marker was left behind"
		elif grep -Eq '^systemctl (enable|start|restart)' "$box/calls"; then not_ok "$case_id: stale marker triggered enable/start"
		else ok "$case_id"; fi
	fi
done

# R3: Operator's choice for olivares.service AND olivares-edition-switch.path is preserved across
# edition swaps on DEB (apt/dpkg), RPM (dnf swap), and RPM (zypper swap).
for prior in disabled/inactive enabled/inactive disabled/active masked/inactive; do
	case_id="6j deb edition swap preserves operator service state $prior and disabled path unit"
	new_box "deb-swap-choice-${prior/\//-}"
	if seed_install deb new; then
		printf 'running\n' >"$box/state/system-state"
		set_state "${prior%/*}" "${prior#*/}"
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		printf 'disabled\n' >"$box/state/path-enabled"
		printf 'inactive\n' >"$box/state/path-active"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new preremove.sh remove; r1=$last_rc; run_env=
		unship
		rm -f "$box/usr/lib/systemd/system/olivares-edition-switch.path"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postremove.sh remove; r2=$last_rc; run_env=
		: >"$box/calls"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new preinstall.sh install; r3=$last_rc; run_env=
		ship deb
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postinstall.sh configure ''; r4=$last_rc; run_env=
		want_svc=$prior
		[[ "$prior" == masked/* ]] && want_svc=masked/inactive
		path_st="$(cat "$box/state/path-enabled")/$(cat "$box/state/path-active")"
		if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
		elif [[ "$(state)" != "$want_svc" ]]; then not_ok "$case_id: service state=$(state), want $want_svc"
		elif [[ "$path_st" != disabled/inactive ]]; then not_ok "$case_id: path state=$path_st, want disabled/inactive"
		elif [[ -e "$box/run/olivares.pkg-swap-state" ]]; then not_ok "$case_id: /run/olivares.pkg-swap-state left behind"
		else ok "$case_id"; fi
	fi
done

case_id="6j deb edition swap repairs an enabled failed path unit while keeping olivares running"
new_box deb-swap-path-failed
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
	printf 'enabled\n' >"$box/state/path-enabled"
	printf 'failed\n' >"$box/state/path-active"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new preremove.sh remove; r1=$last_rc; run_env=
	unship
	rm -f "$box/usr/lib/systemd/system/olivares-edition-switch.path"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; run new postremove.sh remove; r2=$last_rc; run_env=
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new preinstall.sh install; r3=$last_rc; run_env=
	ship deb
	: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postinstall.sh configure ''; r4=$last_rc; run_env=
	path_st="$(cat "$box/state/path-enabled")/$(cat "$box/state/path-active")"
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: service state=$(state), want enabled/active"
	elif [[ "$path_st" != enabled/active ]]; then not_ok "$case_id: path state=$path_st, want enabled/active"
	else ok "$case_id"; fi
fi

# The engine renews its license as it starts, and that renewal signals the path unit once: an upgrade
# repairs a path unit an earlier release left failed before it restarts the engine.
for fmt in deb rpm; do
	case_id="6j $fmt upgrade repairs an enabled failed path unit before it restarts olivares"
	new_box "$fmt-upgrade-path-failed"
	if seed_install "$fmt" new; then
		printf 'running\n' >"$box/state/system-state"
		set_state enabled active
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		mkdir -p "$box/var/lib/olivares-package"
		: >"$box/var/lib/olivares-package/edition-switch-path-configured"
		printf 'enabled\n' >"$box/state/path-enabled"
		printf 'failed\n' >"$box/state/path-active"
		: >"$box/calls"
		case "$fmt" in deb) run new postinstall.sh configure "$contract_version" ;; rpm) run new postinstall.sh 2 ;; esac
		path_st="$(cat "$box/state/path-enabled")/$(cat "$box/state/path-active")"
		repaired=$(grep -n '^systemctl restart olivares-edition-switch.path$' "$box/calls" | cut -d: -f1 || true)
		restarted=$(grep -n '^systemctl try-restart olivares$' "$box/calls" | cut -d: -f1 || true)
		if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc"
		elif [[ "$path_st" != enabled/active ]]; then not_ok "$case_id: path state=$path_st, want enabled/active"
		elif [[ ! "$repaired" =~ ^[0-9]+$ || ! "$restarted" =~ ^[0-9]+$ || "$repaired" -gt "$restarted" ]]; then
			not_ok "$case_id: path unit restarted at call [$repaired], olivares at [$restarted]; want one of each, the path unit first"
		else ok "$case_id"; fi
	fi
done

for pstate in disabled/inactive enabled/inactive enabled/failed enabled/active masked/inactive; do
	case_id="6j rpm dnf swap preserves operator path-unit state $pstate"
	if swap_box "rpm-dnf-swap-path-${pstate/\//-}" new enabled active; then
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		printf '%s\n' "${pstate%/*}" >"$box/state/path-enabled"
		printf '%s\n' "${pstate#*/}" >"$box/state/path-active"
		rm -f "$box/var/lib/olivares-package/edition-switch-path-configured"
		rpm_swap new
		want_p=$pstate
		[[ "$pstate" == enabled/failed ]] && want_p=enabled/active
		path_st="$(cat "$box/state/path-enabled")/$(cat "$box/state/path-active")"
		if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
		elif [[ "$path_st" != "$want_p" ]]; then not_ok "$case_id: path state=$path_st, want $want_p"
		elif [[ -e "$box/run/olivares.pkg-replaced-path" ]]; then not_ok "$case_id: /run/olivares.pkg-replaced-path left behind"
		else ok "$case_id"; fi
	fi
done

for prior in disabled/inactive enabled/inactive disabled/active; do
	case_id="6j rpm zypper swap (erase before install) preserves operator service state $prior and disabled path unit"
	new_box "rpm-zypper-swap-${prior/\//-}"
	if seed_install rpm new; then
		printf 'running\n' >"$box/state/system-state"
		set_state "${prior%/*}" "${prior#*/}"
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		printf 'disabled\n' >"$box/state/path-enabled"
		printf 'inactive\n' >"$box/state/path-active"
		run new preremove.sh 0; r1=$last_rc
		unship
		rm -f "$box/usr/lib/systemd/system/olivares-edition-switch.path"
		run new postremove.sh 0; r2=$last_rc
		: >"$box/calls"
		run new preinstall.sh 1; r3=$last_rc
		ship rpm
		: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
		run new postinstall.sh 1; r4=$last_rc
		path_st="$(cat "$box/state/path-enabled")/$(cat "$box/state/path-active")"
		if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
		elif [[ "$(state)" != "$prior" ]]; then not_ok "$case_id: service state=$(state), want $prior"
		elif [[ "$path_st" != disabled/inactive ]]; then not_ok "$case_id: path state=$path_st, want disabled/inactive"
		elif [[ -e "$box/run/olivares.pkg-swap-state" ]]; then not_ok "$case_id: /run/olivares.pkg-swap-state left behind"
		else ok "$case_id"; fi
	fi
done

# A stop, a removal and a later install are two transactions of the package manager, not a swap: the
# later install is a new one and starts olivares, whatever state the removed package had, but for a
# service that was disabled before a Debian removal, which stays so (M-1 above). erase_then_install
# FMT STATE yes|no: "yes" runs each half in a process of its own under this shell, as two dnf commands do.
# The exit codes go through $box/pair-rcs, which a half in another process can write too.
erase_half() {
	local fmt=$1 erase=remove
	if [[ "$fmt" == rpm ]]; then erase=0; else run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares"; fi
	run new preremove.sh "$erase"; printf '%s' "$last_rc" >>"$box/pair-rcs"
	unship
	rm -f "$box/usr/lib/systemd/system/olivares-edition-switch.path"
	run new postremove.sh "$erase"; printf '%s' "$last_rc" >>"$box/pair-rcs"
	run_env=
}
install_half() {
	local fmt=$1
	local -a pre=(install) post=(configure '')
	if [[ "$fmt" == rpm ]]; then pre=(1); post=(1); else run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; fi
	run new preinstall.sh "${pre[@]}"; printf '%s' "$last_rc" >>"$box/pair-rcs"
	ship "$fmt"
	: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
	run new postinstall.sh "${post[@]}"; printf '%s' "$last_rc" >>"$box/pair-rcs"
	run_env=
}
erase_then_install() {
	local fmt=$1 prior=$2 separate=$3
	printf 'running\n' >"$box/state/system-state"
	set_state "${prior%/*}" "${prior#*/}"
	: >"$box/usr/lib/systemd/system/olivares-edition-switch.path"
	printf 'enabled\n' >"$box/state/path-enabled"
	printf 'active\n' >"$box/state/path-active"
	: >"$box/pair-rcs"
	if [[ "$separate" == yes ]]; then
		( erase_half "$fmt" )
		( install_half "$fmt" )
	else
		erase_half "$fmt"
		install_half "$fmt"
	fi
	pair_rcs=$(cat "$box/pair-rcs")
}
# pm_programs NAME...: programs of those names, copies of bash, so that /proc/PID/exe names them. "step" is what a
# copy named dpkg or rpm runs for one maintainer script, whose parent it is.
pm_programs() {
	local name
	mkdir -p "$box/pm"
	for name in "$@"; do cp "$(readlink -f "$(command -v bash)")" "$box/pm/$name"; done
	printf 'sh "$@"\nexit $?\n' >"$box/pm/step"
}
# under_manager NAME FUNCTION ARGS...: the function in a process of the program NAME, which runs every step.
under_manager() {
	local name=$1
	shift
	{
		declare -p box root old_dir new_dir sys_path run_timeout run_env run_sh me
		declare -f
	} >"$box/pm/functions"
	"$box/pm/$name" -c 'set -euo pipefail; . "$1"; shift; "$@"' "$name" "$box/pm/functions" "$@"
}
# The managers' own process trees: apt and zypper keep one process over the dpkg and rpm they run per step (a swap:
# the administrator's stop is kept); dpkg and rpm run by hand from one shell are two commands (a new install, started).
for tree in deb:apt-get:dpkg rpm:zypper:rpm; do
	IFS=: read -r fmt manager step <<<"$tree"
	case_id="6j $fmt swap by $manager, which runs $step per step, of a stopped olivares: it stays stopped"
	new_box "$fmt-tree-$manager"
	if seed_install "$fmt" new; then
		pm_programs "$manager" "$step"
		run_sh="$box/pm/$step $box/pm/step"
		under_manager "$manager" erase_then_install "$fmt" enabled/inactive no
		run_sh=
		pair_rcs=$(cat "$box/pair-rcs")
		if [[ "$pair_rcs" != 0000 ]]; then not_ok "$case_id: rc=$pair_rcs"
		elif [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state=$(state), want enabled/inactive"
		else ok "$case_id"; fi
	fi
	case_id="6j $fmt $step run by hand from one shell, an erase of a stopped olivares and then an install: a new install, started"
	new_box "$fmt-tree-$step-by-hand"
	if seed_install "$fmt" new; then
		pm_programs "$step"
		run_sh="$box/pm/$step $box/pm/step"
		erase_then_install "$fmt" enabled/inactive no
		run_sh=
		if [[ "$pair_rcs" != 0000 ]]; then not_ok "$case_id: rc=$pair_rcs"
		elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
		else ok "$case_id"; fi
	fi
done
for fmt in deb rpm; do
	for prior in enabled/inactive disabled/inactive; do
		want=enabled/active; [[ "$fmt/$prior" != deb/disabled/inactive ]] || want=$prior
		case_id="6j $fmt erase of a $prior olivares, then an install in a later transaction: a new install, $want"
		new_box "$fmt-later-install-${prior/\//-}"
		if seed_install "$fmt" new; then
			erase_then_install "$fmt" "$prior" yes
			if [[ "$pair_rcs" != 0000 ]]; then not_ok "$case_id: rc=$pair_rcs"
			elif [[ "$(state)" != "$want" ]]; then not_ok "$case_id: state=$(state), want $want"
			elif [[ -e "$box/run/olivares.pkg-swap-state" ]]; then not_ok "$case_id: /run/olivares.pkg-swap-state left behind"
			else ok "$case_id"; fi
		fi
	done
	# systemd reports activating while Restart=on-failure waits for the next try (a database that is
	# not up yet), and failed after a crash: neither is an administrator's stop.
	for prior in enabled/activating enabled/reloading enabled/failed; do
		case_id="6j $fmt swap (erase before install) of an $prior olivares: started on the new package"
		new_box "$fmt-swap-${prior/\//-}"
		if seed_install "$fmt" new; then
			erase_then_install "$fmt" "$prior" no
			if [[ "$pair_rcs" != 0000 ]]; then not_ok "$case_id: rc=$pair_rcs"
			elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
			else ok "$case_id"; fi
		fi
	done
done
case_id="6j rpm dnf swap of an enabled/activating olivares: started on the new package"
if swap_box rpm-dnf-swap-activating new enabled activating; then
	rpm_swap new
	if ! swap_rcs_ok; then not_ok "$case_id: a scriptlet failed:$swap_rcs"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
	else ok "$case_id"; fi
fi

case_id="6j deb (apt) swap accepted (PostgreSQL with --admin-dsn and pg_dump): publishes upgrade-snapshot.if-needed and starts"
new_box deb-swap-pg-ok
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	printf 'OLIVARES_EXTRA_ARGS="%s%s"\n' "$pgx" "$adm" >"$box/$E"
	printf '#!/bin/sh\nexit 0\n' >"$box/bin/pg_dump" && chmod 0755 "$box/bin/pg_dump"
	run new preremove.sh remove; r1=$last_rc
	unship
	run new postremove.sh remove; r2=$last_rc
	run new preinstall.sh install; r3=$last_rc
	ship deb
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postinstall.sh configure ''; r4=$last_rc; run_env=
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
	else ok "$case_id"; fi
fi

case_id="6j deb (apt) swap deferred (PostgreSQL without --admin-dsn): leaves olivares-business installed, snapshot requested, service enabled but stopped, one recovery message"
new_box deb-swap-pg-no-admin
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	printf 'OLIVARES_EXTRA_ARGS="%s"\n' "$pgx" >"$box/$E"
	printf '#!/bin/sh\nexit 0\n' >"$box/bin/pg_dump" && chmod 0755 "$box/bin/pg_dump"
	run new preremove.sh remove; r1=$last_rc
	unship
	run new postremove.sh remove; r2=$last_rc
	: >"$box/calls"
	run new preinstall.sh install; r3=$last_rc
	ship deb
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postinstall.sh configure ''; r4=$last_rc; run_env=
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request"
	elif [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state=$(state), want enabled/inactive"
	elif grep -Eq '^systemctl (enable --now|start|restart) olivares$' "$box/calls"; then not_ok "$case_id: started olivares without --admin-dsn"
	elif grep -Fq 'installed and started' "$last_out.stdout"; then not_ok "$case_id: falsely claimed installed and started"
	elif ! grep -Fq -- '--admin-dsn' "$last_out.stderr" || ! grep -Fq 'sudo systemctl start olivares' "$last_out.stderr"; then
		not_ok "$case_id: recovery message incomplete: $(cat "$last_out.stderr")"
	else ok "$case_id"; fi
fi

case_id="6j deb (apt) swap deferred (PostgreSQL without pg_dump): leaves olivares-business installed, snapshot requested, service enabled but stopped, one recovery message"
new_box deb-swap-pg-no-pgdump
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	printf 'OLIVARES_EXTRA_ARGS="%s%s"\n' "$pgx" "$adm" >"$box/$E"
	no_pgd=$(make_no_pgdump_path)
	run new preremove.sh remove; r1=$last_rc
	unship
	run new postremove.sh remove; r2=$last_rc
	: >"$box/calls"
	run new preinstall.sh install; r3=$last_rc
	ship deb
	sys_path="$no_pgd"; run_sh=/bin/sh
	run_env="DPKG_MAINTSCRIPT_PACKAGE=olivares-business"; run new postinstall.sh configure ''; r4=$last_rc; run_env=
	sys_path=; run_sh=
	if [[ "$r1$r2$r3$r4" != 0000 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4"
	elif [[ ! -s "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: no snapshot request"
	elif [[ "$(state)" != enabled/inactive ]]; then not_ok "$case_id: state=$(state), want enabled/inactive"
	elif grep -Eq '^systemctl (enable --now|start|restart) olivares$' "$box/calls"; then not_ok "$case_id: started olivares without pg_dump"
	elif ! grep -Fq 'pg_dump' "$last_out.stderr" || ! grep -Fq 'sudo systemctl start olivares' "$last_out.stderr"; then
		not_ok "$case_id: recovery message incomplete: $(cat "$last_out.stderr")"
	else ok "$case_id"; fi
fi

case_id="6j deb same-version reinstall (preinst upgrade VER VER + postinst configure VER): passes PG guard and stages upgrade-snapshot.if-needed for engine read-only check"
new_box deb-same-version-reinstall
if seed_install deb new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	rm -f "$box/var/lib/olivares-package/upgrade-snapshot"
	run new preinstall.sh upgrade 1.0.2 1.0.2; r1=$last_rc
	run new postinstall.sh configure 1.0.2; r2=$last_rc
	req_val=$(cat "$box/var/lib/olivares-package/upgrade-snapshot" 2>/dev/null || true)
	if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc=$r1/$r2"
	elif [[ "$req_val" != upgrade-snapshot.if-needed.* ]]; then not_ok "$case_id: snapshot request='$req_val', want upgrade-snapshot.if-needed.*"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state=$(state), want enabled/active"
	else ok "$case_id"; fi
fi

case_id="6j fresh deb install writes no upgrade-snapshot request"
new_box deb-fresh-no-snapshot
printf 'running\n' >"$box/state/system-state"
run new preinstall.sh install; r1=$last_rc
ship deb
run new postinstall.sh configure ''; r2=$last_rc
if [[ "$r1$r2" != 00 ]]; then not_ok "$case_id: rc=$r1/$r2"
elif [[ -e "$box/var/lib/olivares-package/upgrade-snapshot" ]]; then not_ok "$case_id: fresh install unexpectedly wrote upgrade-snapshot"
else ok "$case_id"; fi

case_id="6j rpm-posttrans refused snapshot staging says service was left stopped and how to start it"
if swap_box swap-posttrans-unsafe-dir new enabled active; then
	run new preinstall.sh 1; r1=$last_rc
	ship rpm
	run new postinstall.sh 1; r2=$last_rc
	run new preremove.sh 0; r3=$last_rc
	# Make /var/lib/olivares-package group-writable so state_dir_safe refuses snapshot staging.
	chmod 0775 "$box/var/lib/olivares-package"
	run new "$posttrans" 1; r4=$last_rc
	chmod 0755 "$box/var/lib/olivares-package"
	if [[ "$r1$r2$r3" != 000 || "$r4" -ne 1 ]]; then not_ok "$case_id: rc=$r1/$r2/$r3/$r4, want 0/0/0/1"
	elif ! grep -Fq 'refused: snapshot-request-failed' "$last_out.stderr"; then not_ok "$case_id: missing refusal slug: $(cat "$last_out.stderr")"
	elif ! grep -Fq 'olivares was left stopped' "$last_out.stderr" || ! grep -Fq 'sudo systemctl enable --now olivares' "$last_out.stderr"; then
		not_ok "$case_id: refused staging message does not state service was left stopped and start command: $(cat "$last_out.stderr")"
	else ok "$case_id"; fi
fi

# --- 20. an rpm upgrade whose installed scripts no contract marker vouches for --------------
# A Server 1.0.0 image carries contract scripts but no marker that matches its manifest, and a
# ccf7ea20 package's %preun stops and disables. Either way the new %post cannot rely on the old
# %preun: the new %posttrans, after it, puts the enablement back and restarts a service that ran,
# so it runs the new binary (a plain `dnf upgrade` otherwise left the old engine running).
upgrade_unvouched() { # OLD-SIDE: new %pre 2, new %post 2, OLD %preun 1, OLD %postun 1, new %posttrans
	up_rcs=
	run new preinstall.sh 2; up_rcs="$up_rcs pre=$last_rc"
	run new postinstall.sh 2; up_rcs="$up_rcs post=$last_rc"; up_post=$last_out
	run "$1" preremove.sh 1; up_rcs="$up_rcs preun=$last_rc"
	run "$1" postremove.sh 1; up_rcs="$up_rcs postun=$last_rc"
	up_line_erased=$(wc -l <"$box/calls")
	run new "$posttrans" 1; up_rcs="$up_rcs posttrans=$last_rc"; up_trans=$last_out
}
up_after() { sed -n "$((up_line_erased + 1)),\$p" "$box/calls"; }
for side in old new; do
	for st in enabled/active disabled/active enabled/inactive disabled/inactive masked/inactive; do
		case_id="20 rpm upgrade over $side scripts with no contract marker, olivares $st: put back and on the new binary"
		new_box "up-$side-${st/\//-}"
		seed_install rpm "$side" || continue
		rm -f "$box/var/lib/olivares-package/scripts-contract"
		printf 'running\n' >"$box/state/system-state"
		set_state "${st%/*}" "${st#*/}"
		: >"$box/calls"
		upgrade_unvouched "$side"
		restarts=$(up_after | grep -c '^systemctl restart olivares$' || true)
		if [[ -z "$posttrans" ]]; then not_ok "$case_id: the recipe ships no %posttrans"
		elif [[ "$up_rcs" == *=[1-9]* ]]; then not_ok "$case_id: a scriptlet failed:$up_rcs"
		elif [[ "$(state)" != "$st" ]]; then not_ok "$case_id: state $(state) after the upgrade, want $st"
		elif [[ "${st#*/}" == active && "$restarts" -ne 1 ]]; then
			not_ok "$case_id: $restarts restarts after the erase, want 1: $(up_after | tr '\n' ';' | sed "s|$box||g")"
		elif [[ "${st#*/}" != active && "$(up_after | grep -cE '^systemctl (start|restart|try-restart)' || true)" -ne 0 ]]; then
			not_ok "$case_id: a service that did not run was started"
		elif grep -q 'stops and disables it after this step' "$up_post.stdout"; then
			not_ok "$case_id: the %post still says the old %preun stops and disables olivares"
		elif [[ "${st#*/}" == active ]] && ! grep -q "restarted on this package's binary" "$up_trans.stdout"; then
			not_ok "$case_id: the %posttrans does not say what it did: $(tr '\n' '|' <"$up_trans.stdout")"
		elif [[ -e "$box/run/olivares.pkg-upgraded" ]]; then not_ok "$case_id: the upgrade record was left in /run"
		else ok "$case_id"; fi
	done
done

case_id="20 an rpm upgrade the contract marker vouches for leaves the %posttrans nothing to do"
new_box up-vouched
if seed_install rpm new; then
	printf 'running\n' >"$box/state/system-state"
	set_state enabled active
	: >"$box/calls"
	upgrade_unvouched new
	if [[ "$up_rcs" == *=[1-9]* ]]; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif [[ -n "$(up_after | grep -E '^systemctl (enable|start|restart)' || true)" ]]; then
		not_ok "$case_id: the %posttrans acted on an upgrade the %post handled: $(up_after | tr '\n' ';')"
	elif [[ -e "$box/run/olivares.pkg-upgraded" ]]; then not_ok "$case_id: a record was written for a vouched upgrade"
	else ok "$case_id"; fi
fi


# --- 6j. every RPM update ends on the new engine --------------------------------------------------
# RPM puts /usr/bin/olivares in place by a rename, so the engine that ran before the update keeps the
# replaced file, which the kernel names "<path> (deleted)" in /proc/<pid>/exe. The engine here is a real
# process: a copy of sleep, deleted once it runs, for the engine the update replaced; a copy left in place
# for one that runs the installed binary. The %posttrans reads /proc/<MainPID>/exe as on a host.
# engine replaced|current: start one, print its pid.
engine() {
	local dir="${box:?}/engine-$1-$RANDOM" pid i
	mkdir -p "$dir"
	cp "$(command -v sleep)" "$dir/sleep"
	"$dir/sleep" 600 </dev/null >/dev/null 2>&1 &
	pid=$!
	engine_pids="$engine_pids $pid"
	for i in $(seq 1 100); do
		[[ "$(readlink "/proc/$pid/exe" 2>/dev/null)" != "$dir/sleep" ]] || break
		sleep 0.05
	done
	[[ "$(readlink "/proc/$pid/exe" 2>/dev/null)" == "$dir/sleep" ]] || could_not_look "the stand-in engine $dir/sleep did not start"
	[[ "$1" != replaced ]] || /usr/bin/rm -f "${dir:?}/sleep"
	printf '%s\n' "$pid"
}
# update_box NAME SIDE ENABLED ACTIVE ENGINE: an installed package whose scripts are SIDE's, olivares in that
# state, its main process an engine of that kind (none: no main process), on a running systemd; the start
# the update asks for runs a current engine.
update_box() {
	new_box "$1"
	seed_install rpm "$2" || return 1
	printf 'running\n' >"$box/state/system-state"
	set_state "$3" "$4"
	[[ "$5" == none ]] || engine "$5" >"$box/state/main-pid"
	engine current >"$box/state/main-pid-next"
	update_from=$(cat "$box/state/main-pid" 2>/dev/null || echo 0)
}
# The manifest copied back by a file-level restore: a new inode, so the contract marker no longer matches it.
restore_manifest() { cp -p "${box:?}/${M:?}" "$box/m.copy"; /usr/bin/mv -f "$box/m.copy" "${box:?}/${M:?}"; }
# rpm_update OLD-SIDE: "dnf upgrade" in rpm's order: new %pre 2, new %post 2, then the replaced package's
# %preun 1 and %postun 1 (OLD-SIDE's scripts), then the new package's %posttrans.
rpm_update() {
	up_rcs=
	run new preinstall.sh 2; up_rcs="$up_rcs pre=$last_rc"
	run new postinstall.sh 2; up_rcs="$up_rcs post=$last_rc"; up_post=$last_out
	run "$1" preremove.sh 1; up_rcs="$up_rcs preun=$last_rc"
	run "$1" postremove.sh 1; up_rcs="$up_rcs postun=$last_rc"
	up_line=$(wc -l <"$box/calls")
	run new "${posttrans:-postinstall.sh}" 1; up_rcs="$up_rcs posttrans=$last_rc"; up_trans=$last_out
}
up_rcs_ok() { [[ "$up_rcs" != *=[1-9]* ]]; }
posttrans_calls() { sed -n "$((up_line + 1)),\$p" "$box/calls"; }
main_pid() { cat "$box/state/main-pid" 2>/dev/null || echo 0; }
# on_new_engine CASE: olivares was restarted once, at the end, and its main process is the one that start ran.
on_new_engine() {
	if [[ "$(grep -c '^systemctl restart olivares$' "$box/calls")" -ne 1 ]] || ! posttrans_calls | grep -qx 'systemctl restart olivares'; then
		not_ok "$1: not restarted once at the end of the transaction: $(grep '^systemctl ' "$box/calls" | tr '\n' ';')"
	elif [[ "$(main_pid)" == "$update_from" || "$(readlink "/proc/$(main_pid)/exe" 2>/dev/null)" == *' (deleted)' ]]; then
		not_ok "$1: olivares still runs the replaced binary ($(readlink "/proc/$(main_pid)/exe" 2>/dev/null))"
	elif ! grep -Fq 'olivares was restarted and runs this package' "$up_trans.stdout"; then
		not_ok "$1: the %posttrans does not say it restarted olivares: $(cat "$up_trans.stdout" "$up_trans.stderr" | tr '\n' '|')"
	elif [[ -e "$box/run/olivares.pkg-pending" ]]; then
		not_ok "$1: a pending record was left: $(tr '\n' ' ' <"$box/run/olivares.pkg-pending")"
	elif ! want_fields "$1" "$(lineof posttrans)" format=rpm action=upgrade result=ok; then :
	elif ! v1ok "$box/$P"; then not_ok "$1: records-v1 refuses the receipts: $(cat "$box/v1check.err")"
	else return 0; fi
	return 1
}

case_id="6j rpm upgrade after a file-level restore (the contract marker no longer matches): the engine runs the new binary"
if update_box 6j-restore new enabled active replaced; then
	restore_manifest
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif [[ "$(state)" != enabled/active ]]; then not_ok "$case_id: state $(state), want enabled/active"
	elif ! grep -Fq 'The end of this transaction puts that state back and restarts olivares' "$up_post.stdout"; then
		not_ok "$case_id: the %post does not say what the end of the transaction does: $(tr '\n' '|' <"$up_post.stdout")"
	elif on_new_engine "$case_id"; then ok "$case_id"; fi
fi

for prior in enabled/active disabled/active static/active enabled/inactive; do
	case_id="6j rpm upgrade over a package whose %preun predates the contract keeps $prior on the new binary"
	kind=replaced
	[[ "$prior" == */active ]] || kind=none
	update_box "6j-old-${prior/\//-}" old "${prior%/*}" "${prior#*/}" "$kind" || continue
	rpm_update old
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif [[ "$(state)" != "$prior" ]]; then not_ok "$case_id: state $(state), want $prior: $(cat "$up_trans.stdout" "$up_trans.stderr" | tr '\n' '|')"
	elif [[ "$prior" == */active ]]; then
		if on_new_engine "$case_id"; then ok "$case_id"; fi
	elif posttrans_calls | grep -Eq '^systemctl (start|restart)'; then not_ok "$case_id: the %posttrans started a service that did not run"
	elif ! grep -Fq 'olivares is enabled again, as before this update' "$up_trans.stdout"; then
		not_ok "$case_id: the %posttrans does not say it enabled olivares again: $(tr '\n' '|' <"$up_trans.stdout")"
	elif [[ -e "$box/run/olivares.pkg-pending" ]]; then not_ok "$case_id: a pending record was left"
	else ok "$case_id"; fi
done

case_id="6j rpm upgrade whose %post restarted olivares: the %posttrans changes and says nothing"
if update_box 6j-current new enabled active current; then
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif ! grep -q '^systemctl try-restart olivares' "$box/calls"; then not_ok "$case_id: the %post did not restart olivares"
	elif posttrans_calls | grep -Eq '^systemctl (enable|start|restart|try-restart)'; then
		not_ok "$case_id: the %posttrans changed the service: $(posttrans_calls | grep '^systemctl ' | tr '\n' ';')"
	elif [[ -s "$up_trans.stdout" || -s "$up_trans.stderr" ]]; then
		not_ok "$case_id: the %posttrans printed: $(cat "$up_trans.stdout" "$up_trans.stderr" | tr '\n' '|')"
	elif [[ -n "$(lineof posttrans)" ]]; then not_ok "$case_id: the %posttrans wrote a receipt"
	else ok "$case_id"; fi
fi

case_id="6j rpm upgrade after a file-level restore whose restart fails: the last line says so, with the command"
if update_box 6j-start-fails new enabled active replaced; then
	restore_manifest
	: >"$box/state/start-fails"
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif ! tail -n 1 "$up_trans.stderr" | grep -Fq "did not start again on this package's binary (it still ran the binary this update replaced); see journalctl -u olivares, then run: sudo systemctl restart olivares"; then
		not_ok "$case_id: last line '$(tail -n 1 "$up_trans.stderr")'"
	elif grep -Fq 'runs this package' "$up_trans.stdout"; then not_ok "$case_id: a restart is claimed"
	else ok "$case_id"; fi
fi

case_id="6j rpm upgrade over a pre-contract %preun whose systemctl enable fails: restart runs, pending stays, command is said"
if update_box 6j-enable-fails old enabled active replaced; then
	: >"$box/state/enable-fails"
	rpm_update old
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif [[ "$(state)" != disabled/active ]]; then not_ok "$case_id: state $(state), want disabled/active"
	elif [[ "$(main_pid)" == "$update_from" || "$(readlink "/proc/$(main_pid)/exe" 2>/dev/null)" == *' (deleted)' ]]; then
		not_ok "$case_id: olivares still runs the replaced binary ($(readlink "/proc/$(main_pid)/exe" 2>/dev/null))"
	elif [[ ! -f "$box/run/olivares.pkg-pending" ]]; then
		not_ok "$case_id: pending record was removed even though enable restoration failed"
	elif ! grep -Fq 'could not be enabled again; enable it with: sudo systemctl enable olivares' "$up_trans.stderr"; then
		not_ok "$case_id: stderr did not print enable recovery command: $(tr '\n' '|' <"$up_trans.stderr")"
	elif ! grep -Fq 'olivares was restarted and runs this package' "$up_trans.stdout" || grep -Fq 'enabled again' "$up_trans.stdout"; then
		not_ok "$case_id: unexpected stdout: $(tr '\n' '|' <"$up_trans.stdout")"
	else ok "$case_id"; fi
fi

case_id="6j rpm upgrade of a masked olivares that still runs the replaced binary: never unmasked, the command is said"
if update_box 6j-masked new masked active replaced; then
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif posttrans_calls | grep -Eq '^systemctl (unmask|start|restart|enable)'; then not_ok "$case_id: the %posttrans changed a masked unit"
	elif [[ "$(state)" != masked/active ]]; then not_ok "$case_id: state $(state)"
	elif ! tail -n 1 "$up_trans.stderr" | grep -Fq 'masked and still runs the binary this update replaced; unmask it, then restart it: sudo systemctl unmask olivares && sudo systemctl restart olivares'; then
		not_ok "$case_id: last line '$(tail -n 1 "$up_trans.stderr")'"
	else ok "$case_id"; fi
fi

case_id="6j rpm upgrade when the engine's binary cannot be read: no restart on a guess, the command is said"
if update_box 6j-unreadable new enabled active none; then
	restore_manifest
	printf '99999999\n' >"$box/state/main-pid"
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif posttrans_calls | grep -Eq '^systemctl (start|restart)'; then not_ok "$case_id: restarted on a guess"
	elif ! tail -n 1 "$up_trans.stderr" | grep -Fq '/proc/99999999/exe); make sure it does: sudo systemctl restart olivares'; then
		not_ok "$case_id: last line '$(tail -n 1 "$up_trans.stderr")'"
	else ok "$case_id"; fi
fi

case_id="6j rpm upgrade without a running systemd (a chroot, a container build): the %posttrans starts nothing"
if update_box 6j-offline new enabled active replaced; then
	: >"$box/state/systemd-not-running"
	printf 'offline\n' >"$box/state/system-state"
	restore_manifest
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif posttrans_calls | grep -Eq '^systemctl (enable|start|restart)'; then not_ok "$case_id: the %posttrans started olivares"
	elif [[ -s "$up_trans.stdout" ]]; then not_ok "$case_id: the %posttrans printed: $(tr '\n' '|' <"$up_trans.stdout")"
	else ok "$case_id"; fi
fi

case_id="6j rpm upgrade on the appliance: the package-phase owner alone restarts, even a replaced engine"
if update_box 6j-appliance new enabled active replaced; then
	appliance
	restore_manifest
	rpm_update new
	if ! up_rcs_ok; then not_ok "$case_id: a scriptlet failed:$up_rcs"
	elif posttrans_calls | grep -Eq '^systemctl (enable|start|restart)'; then not_ok "$case_id: the %posttrans restarted the product on the appliance"
	elif [[ -s "$up_trans.stdout" ]]; then not_ok "$case_id: the %posttrans printed on the appliance"
	else ok "$case_id"; fi
fi

# --- 7. boundary: no product script touches boot artifacts --------------------------
# /boot as a path component: /proc/sys/kernel/random/boot_id (r4, boot= of the v1
# records) is not a path under /boot.
if grep -nE '(^|[^A-Za-z0-9_./-])/boot($|/|[^A-Za-z0-9_.-])|update-initramfs|dracut' "$new_dir/preremove.sh" "$new_dir/postinstall.sh" \
	"$new_dir/postremove.sh" "$new_dir/apk-preupgrade.sh" ${posttrans:+"$new_dir/$posttrans"}; then
	not_ok 'boundary: a product script names /boot, update-initramfs or dracut'
elif grep -rqE '^(update-initramfs|dracut)' "$scratch"/*/calls; then
	not_ok 'boundary: a product script called update-initramfs or dracut'
else
	ok 'boundary: no /boot path, update-initramfs or dracut in the scripts or their calls'
fi

printf '%s: %d cells, %d failed, %d old->new defects measured (reported, not counted green)\n' \
	"$me" "$n" "$failures" "$defects"
[[ "$failures" -eq 0 ]] || exit 1
exit 0
