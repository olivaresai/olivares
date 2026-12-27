#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Custody of the package install record, as the shipped nFPM maintainer scripts handle it.
# It EXECUTES packaging/nfpm/{postinstall,preremove}.sh in a throwaway root: the scripts'
# absolute product paths get that root as a prefix by one fixed table, and nothing else in
# the scripts changes (checked). The account tools, systemctl, OpenRC and the olivares
# uninstall engine are recording stubs; the engine stub refuses a record that is a link,
# not a regular file, or marked untrusted, as localinstall.Load does. No root, no
# container, and no host path outside the throwaway root is touched.
#
# Cells, each against an unrelated victim file where one applies:
#   W  the write: a link, a FIFO or a directory at the record's name, a link planted again
#      just before root's final operation, and a hard link swapped in after root placed the
#      record; the staging directory's safety, filesystem and rename refusals.
#   M  the migration: account-ownership claims in a record the service account can replace
#      are never imported; root's own record carries them.
#   R  the readers: when the engine refuses the record (link, FIFO, directory, untrusted),
#      the package removal still completes with the safe stop and touches no victim.
#   A  AppArmor: the box, not the host, says whether AppArmor is managed here. The deb's
#      postinstall loads its profile only where /sys/kernel/security/apparmor exists; the
#      host's (every Ubuntu build host has one) used to send each deb cell into that branch
#      with this run's PATH, which has no sbin, so 12 cells failed «apparmor-parser-missing»
#      on such hosts, and a parser found would have written the host's /etc/apparmor.d.
#      /sys/kernel/security and /etc/apparmor.d are box paths now; a box has an AppArmor
#      filesystem only in the A cells: the profile goes into the box and a recording parser
#      loads it (A1); with no parser the configuration is refused (A2). An A box has its own
#      /proc with the kernel's userns switch, so the A cells run the same on any kernel.
#   I  isolation, deny-closed: every absolute path in the staged maintainer scripts (and the migration helper they run)
#      is inside the throwaway root, or one of the read-only system paths a script names as a tool or an argument to a
#      stub (/dev/null, /bin/sh, /usr/bin/install, the nologin shells); a glob pattern is not a path. Any other path
#      fails the cell by name: the suite never reaches the host's state (rpm's /etc/subuid and /etc/subgid, Anaconda's
#      /run/install and AppArmor's files are box paths too).
#   I2 deny-closed for commands (found in review: loginctl enable-linger and usermod --add-subuids reached the host's tools
#      through /usr/bin): every command a script ran in any cell (its shell trace) is a shell builtin, a function the
#      scripts define, or provided by the box, $box/bin: a recorder stub or a read-only tool linked in on purpose. The
#      scripts run with PATH=$box/bin only.
# Exit 0: every cell holds. Exit 1: a measured cell failed. Exit 2: could not look.
set -euo pipefail
LC_ALL=C
export LC_ALL
me=test-package-manifest-custody

could_not_look() {
	printf '%s: COULD NOT CHECK — %s\n' "$me" "$*" >&2
	exit 2
}
root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
nfpm="$root/packaging/nfpm"
for tool in sh python3 mktemp mkfifo timeout stat ln; do
	command -v "$tool" >/dev/null 2>&1 || could_not_look "missing $tool"
done
for name in postinstall.sh preremove.sh; do
	[[ -f "$nfpm/$name" ]] || could_not_look "missing $nfpm/$name"
done
sweep_lib="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/lib/scratch-sweep.sh"
[[ -f "$sweep_lib" ]] || could_not_look "missing $sweep_lib"
# shellcheck source=lib/scratch-sweep.sh
. "$sweep_lib"
scratch_parent="$(scratch_parent_of "${TMPDIR:-}")" ||
	could_not_look "TMPDIR must be an existing absolute directory other than / (got '${TMPDIR:-}')"
# Each box links /proc; scripts/lib/scratch-sweep.sh marks this run's scratch and removes what a killed run left.
scratch="$(mktemp -d "$scratch_parent/pkg-manifest-custody.XXXXXX")"
cleanup() {
	chmod -R u+w "$scratch" 2>/dev/null || true
	case "$scratch" in "$scratch_parent"/pkg-manifest-custody.*) rm -rf -- "$scratch" ;; esac
}
trap cleanup EXIT INT TERM
scratch_stamp "$scratch" || printf '%s: note: could not mark %s with its owner; it is left to the day rule\n' "$me" "$scratch" >&2
scratch_sweep "$scratch_parent" pkg-manifest-custody "$scratch"

cells=0 failures=0
ok() { cells=$((cells + 1)); printf 'ok %d - %s\n' "$cells" "$*"; }
not_ok() { cells=$((cells + 1)); failures=$((failures + 1)); printf 'not ok %d - %s\n' "$cells" "$*"; }

# rewrite SRC DST BOX: only the fixed product-path prefixes move under BOX.
rewrite() {
	python3 - "$1" "$2" "$3" <<'PY'
import re, sys
src, dst, box = sys.argv[1], sys.argv[2], sys.argv[3]
text = open(src, encoding="utf-8").read()
prefixes = [
    "/usr/lib/olivares", "/usr/lib/systemd/system", "/usr/libexec/olivares",
    "/usr/bin/olivares", "/usr/share/olivares", "/etc/init.d/olivares",
    "/etc/olivares", "/var/lib/olivares", "/var/log/olivares", "/run/olivares",
    "/etc/systemd/system", "/boot", "/proc", "/etc/apparmor.d", "/sys/kernel/security",
    "/etc/subuid", "/etc/subgid", "/run/install", "/var/lib/systemd/linger",
    "/usr/local/sbin", "/usr/local/bin",
]
pat = re.compile(r"(?<![\w./-])(" + "|".join(re.escape(p) for p in prefixes) + r")")
out = pat.sub(lambda m: box + m.group(1), text)
if out.replace(box, "") != text:
    raise SystemExit("rewrite changed more than the path prefixes")
open(dst, "w", encoding="utf-8").write(out)
PY
}

M=var/lib/olivares/install-manifest.json
# new_box NAME [FORMAT]: a fresh throwaway root with stubs, shipped for FORMAT (deb|apk).
new_box() {
	box="$scratch/$1"
	mkdir -p "$box/bin" "$box/state" "$box/run" "$box/hooks" "$box/usr/lib/olivares" "$box/usr/bin" \
		"$box/var/lib/olivares" "$box/etc/olivares" "$box/var/log" "$box/usr/share/olivares"
	cp "$root/packaging/service/migrate-agentops-dropin.sh" "$box/usr/share/olivares/migrate-agentops-dropin.sh"
	chmod 0755 "$box" "$box/var" "$box/var/lib"
	: >"$box/calls"
	ln -s /proc "$box/proc"
	printf 'disabled\n' >"$box/state/enabled"
	printf 'inactive\n' >"$box/state/active"
	case "${2:-deb}" in
	deb)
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
	cat >"$box/bin/systemctl" <<'STUB'
#!/bin/sh
printf 'systemctl %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
case "$1" in
  is-enabled) cat "$OLIVARES_TEST_BOX/state/enabled"; exit 1 ;;
  is-active) cat "$OLIVARES_TEST_BOX/state/active"; exit 3 ;;
esac
exit 0
STUB
	for tool in rc-service rc-update update-initramfs dracut; do
		printf '#!/bin/sh\nprintf "%s %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\nexit 0\n' "$tool" >"$box/bin/$tool"
	done
	# Accounts: a state file per identity. The service account resolves to the test user.
	cat >"$box/bin/getent" <<'STUB'
#!/bin/sh
case "$1" in group|passwd) [ -e "$OLIVARES_TEST_BOX/state/account-$1" ] ;; *) exit 2 ;; esac
STUB
	for tool in groupadd addgroup; do
		printf '#!/bin/sh\nprintf "%s %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\n: >"$OLIVARES_TEST_BOX/state/account-group"\n' "$tool" >"$box/bin/$tool"
	done
	for tool in useradd adduser; do
		printf '#!/bin/sh\nprintf "%s %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\n: >"$OLIVARES_TEST_BOX/state/account-passwd"\n' "$tool" >"$box/bin/$tool"
	done
	printf '#!/bin/sh\ncase "$1" in -u) exec /usr/bin/id -u ;; -g) exec /usr/bin/id -g ;; esac\nexit 1\n' >"$box/bin/id"
	cat >"$box/bin/dpkg" <<'STUB'
#!/bin/sh
[ "${1-}" = --compare-versions ] && [ -x /usr/bin/dpkg ] && exec /usr/bin/dpkg "$@"
printf 'dpkg %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
exit 1
STUB
	printf '#!/bin/sh\nprintf "dpkg-query %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\nexit 1\n' >"$box/bin/dpkg-query"
	# The uninstall engine: refuses as localinstall.Load does (a link, not a regular file,
	# or a record the owner check would refuse), else performs the service effect only.
	cat >"$box/usr/bin/olivares" <<'STUB'
#!/bin/sh
printf 'olivares %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
# __place-install-manifest STAGE TARGET: the model of the product's placement helper, which writes a
# temporary file inside TARGET's directory and renames it there, then prints the placed inode and
# mtime as the script records them.
if [ "$1" = __place-install-manifest ]; then
  /usr/bin/cp "$2" "$3.olv-place" && /usr/bin/mv -T "$3.olv-place" "$3" || exit 1
  printf '%s %s\n' "$(/usr/bin/stat -c %i "$3")" "$(/usr/bin/stat -c %y "$3" | tr ' ' '_')"
  exit 0
fi
[ "$1" = uninstall ] || exit 0
m="$OLIVARES_TEST_BOX/var/lib/olivares/install-manifest.json"
if [ -L "$m" ] || [ ! -f "$m" ] || [ -f "$OLIVARES_TEST_BOX/state/record-untrusted" ]; then
  echo "local install manifest must be a regular file owned by root, not a link: $m" >&2
  exit 2
fi
case "$2" in --preserve|--purge) systemctl disable --now olivares ;; esac
exit 0
STUB
	# Observing shadows: each logs, fires a one-shot hook, then runs the real tool.
	# window-<name> fires after root removes <name> or just before root renames onto it;
	# after-<name> fires after root's rename onto <name>, or before root chowns or chmods it.
	cat >"$box/bin/olivares-test-hook" <<'STUB'
#!/bin/sh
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
  echo "mv: unrecognized option: T" >&2; exit 1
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
u=$(/usr/bin/id -u); g=$(/usr/bin/id -g)
for a in "$@"; do
  shift
  case "$a" in root:*|olivares:*|*:olivares) a="$u:$g" ;; esac
  set -- "$@" "$a"
done
exec /usr/bin/chown "$@"
STUB
	cat >"$box/bin/chmod" <<'STUB'
#!/bin/sh
for a in "$@"; do case "$a" in -*|[0-7][0-7][0-7]|[0-7][0-7][0-7][0-7]) ;; */*) olivares-test-hook after "$a" ;; esac; done
printf 'chmod %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
exec /usr/bin/chmod "$@"
STUB
	cat >"$box/bin/stat" <<'STUB'
#!/bin/sh
if [ -f "$OLIVARES_TEST_BOX/state/stage-other-fs" ] && [ "$1 $2" = "-c %d" ]; then
  case "$3" in */var/lib/olivares-package) echo $(( $(/usr/bin/stat -c %d "$3") + 1 )); exit 0 ;; esac
fi
exec /usr/bin/stat "$@"
STUB
	# I2: the scripts run with PATH=$box/bin only. Commands that change the system are recorder stubs
	# (loginctl's linger, the account tools, sync); the tools below only read, or act on the paths they are given, which
	# I1 keeps inside the box, and are linked in by name. Anything else is «not found» and fails its cell.
	for t in loginctl sync useradd usermod groupadd adduser addgroup userdel groupdel deluser delgroup; do
		[[ -e "$box/bin/$t" ]] && continue
		printf '#!/bin/sh\nprintf "%s %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\nexit 0\n' "$t" >"$box/bin/$t"
	done
	# hostname sets the host's name when it is given one, so it is a stub too: it answers a name and changes nothing.
	printf '#!/bin/sh\nprintf "hostname %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\nprintf "box.example.test\\n"\n' >"$box/bin/hostname"
	# So is ip, which can change the network: it answers the route the installer asks for.
	printf '#!/bin/sh\nprintf "ip %%s\\n" "$*" >>"$OLIVARES_TEST_BOX/calls"\nprintf "192.0.2.1 via 198.51.100.1 dev eth0 src 198.51.100.7 uid 0\\n"\n' >"$box/bin/ip"
	chmod 0755 "$box/bin/"* "$box/usr/bin/olivares"
	# Linked after the chmod above: chmod follows a link, and the host's own tools are not this suite's to change.
	for t in cat date grep install mkdir mktemp sed tr wc awk cut head tail touch ln cp readlink dirname basename sleep id sort find env uname; do
		[[ -e "$box/bin/$t" ]] && continue
		real=$(PATH=/usr/bin:/bin command -v "$t") || could_not_look "missing $t"
		ln -s "$real" "$box/bin/$t"
	done
	printf 'victim\n' >"$box/victim"
	chmod 0600 "$box/victim"
}
plant_hook() { printf '%s\n' "$3" >"$box/hooks/$1-$2"; }

# run SCRIPT ARGS...: one maintainer script in the throwaway root; rc in $last_rc.
run_timeout=30
# The box's PATH has no timeout: it is the harness's, resolved here from the host's PATH.
timeout_bin=$(command -v timeout) || could_not_look "missing timeout"
run() {
	local name=$1 k
	shift
	mkdir -p "$box/out" "$box/sut"
	k=$(($(find "$box/out" -name '*.rc' | wc -l) + 1))
	rewrite "$nfpm/$name" "$box/sut/$name" "$box" || could_not_look "could not stage $name"
	printf '== %s %s\n' "$name" "$*" >>"$box/calls"
	set +e
	env OLIVARES_TEST_BOX="$box" PATH="$box/bin" "$timeout_bin" "$run_timeout" /bin/sh -x "$box/sut/$name" "$@" \
		>"$box/out/$k.stdout" 2>"$box/out/$k.err"
	last_rc=$?
	# I2: the shell's trace of every command the script ran goes to its own file; stderr is the script's own.
	grep '^+ ' "$box/out/$k.err" >"$box/out/$k.trace" || true
	grep -v '^+ ' "$box/out/$k.err" >"$box/out/$k.stderr" || true
	rm -f -- "$box/out/$k.err"
	set -e
	printf '%s\n' "$last_rc" >"$box/out/$k.rc"
	last_out="$box/out/$k"
}
victim_ok() { [[ "$(cat "$box/victim")" == victim && "$(stat -c '%a' "$box/victim")" == 600 ]]; }
record_ok() { [[ ! -L "$box/$M" && -f "$box/$M" ]] && grep -q 'olivares.ai/local-install/v2' "$box/$M"; }
err() { tr '\n' ' ' <"$last_out.stderr" | cut -c1-200; }
installed() { : >"$box/state/account-group"; : >"$box/state/account-passwd"; }

# --- W: the write ---------------------------------------------------------------------------
case_id="W1 a link to a victim at the record's name"
new_box w1; installed
ln -s "$box/victim" "$box/$M"
run postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! victim_ok; then not_ok "$case_id: the victim was rewritten or re-moded (mode $(stat -c %a "$box/victim"))"
elif ! record_ok; then not_ok "$case_id: the record is not a regular file after the install"
else ok "$case_id: the victim untouched; the link replaced by the record"; fi

case_id="W2 a link planted again just before root's final operation on the name"
new_box w2; installed
ln -s "$box/victim" "$box/$M"
plant_hook window install-manifest.json "/usr/bin/rm -f \"\$1\"; ln -s '$box/victim' \"\$1\""
run postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! victim_ok; then not_ok "$case_id: the victim was rewritten or re-moded (mode $(stat -c %a "$box/victim"))"
elif ! record_ok; then not_ok "$case_id: the record is not a regular file after the install"
else ok "$case_id: the victim untouched; the name replaced without following the link"; fi

case_id="W3 a FIFO at the record's name does not block the install"
new_box w3; installed
mkfifo "$box/$M"
( sleep 5; while [ -p "$box/$M" ]; do exec 3>"$box/$M"; exec 3>&-; done ) & unblock=$!
start=$SECONDS
run postinstall.sh configure ''
took=$((SECONDS - start))
kill "$unblock" 2>/dev/null || true; wait "$unblock" 2>/dev/null || true
if [[ "$took" -ge 5 ]]; then not_ok "$case_id: the install waited ${took}s on the FIFO (rc=$last_rc)"
elif [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! record_ok; then not_ok "$case_id: the record is not a regular file after the install"
else ok "$case_id: finished in ${took}s; the FIFO replaced by the record"; fi

case_id="W4 a directory at the record's name refuses by name and stays empty"
new_box w4; installed
mkdir -p "$box/$M"
run postinstall.sh configure ''
if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: rc=0"
elif ! grep -Fq 'refused: manifest-destination-not-replaceable' "$last_out.stderr" || ! grep -Fq 'move it aside' "$last_out.stderr"; then
	not_ok "$case_id: no named refusal with the instruction: $(err)"
elif [[ ! -d "$box/$M" || -n "$(ls -A "$box/$M")" ]]; then not_ok "$case_id: the directory was changed"
else ok "$case_id: refused by name, with the instruction; the directory untouched"; fi

case_id="W5 a hard link to a victim swapped in after root placed the record"
new_box w5; installed
plant_hook after install-manifest.json "/usr/bin/rm -f \"\$1\"; ln '$box/victim' \"\$1\""
run postinstall.sh configure ''
late="$(awk '/^hook after .*install-manifest.json$/{f=1; next} f' "$box/calls" | grep -E "^(chown|chmod|rm|mv) .*$box/$M\$" || true)"
if ! grep -q '^hook after ' "$box/calls"; then not_ok "$case_id: root never placed the record by a rename or chown the hook could observe (rc=$last_rc)"
elif [[ -n "$late" ]]; then not_ok "$case_id: root operated on the name after placing it: $(tr '\n' ';' <<<"$late" | sed "s|$box||g")"
elif ! victim_ok; then not_ok "$case_id: the victim was changed (mode $(stat -c %a "$box/victim"))"
elif [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
else ok "$case_id: no root path operation on the name after the rename; the victim untouched"; fi

for how in link writable file parent; do
	case_id="W6 an unsafe /var/lib/olivares-package ($how) refuses by name before any write"
	new_box "w6-$how"; installed
	case "$how" in
	link) mkdir -p "$box/elsewhere"; ln -s "$box/elsewhere" "$box/var/lib/olivares-package" ;;
	writable) mkdir -p "$box/var/lib/olivares-package"; chmod 0777 "$box/var/lib/olivares-package" ;;
	file) : >"$box/var/lib/olivares-package" ;;
	parent) chmod 0777 "$box/var/lib" ;;
	esac
	run postinstall.sh configure ''
	if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: rc=0"
	elif ! grep -Fq 'refused: marker-directory-unsafe' "$last_out.stderr"; then not_ok "$case_id: $(err)"
	elif [[ -e "$box/$M" || -n "$(ls -A "$box/elsewhere" 2>/dev/null)" ]]; then not_ok "$case_id: something was written anyway"
	else ok "$case_id"; fi
done

case_id="W7 the staging directory on another filesystem: the product's helper places the record, root renames nothing across"
# The appliance keeps /var/lib/olivares on its own volume: root hands the stage to the product's
# placement helper, which writes and renames inside the data directory.
new_box w7; installed
: >"$box/state/stage-other-fs"
run postinstall.sh configure ''
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! grep -q '^olivares __place-install-manifest ' "$box/calls"; then not_ok "$case_id: the placement helper was not called"
elif [[ ! -f "$box/$M" || -L "$box/$M" ]]; then not_ok "$case_id: no record in place"
elif grep -qE "^mv .*install-manifest.json.new .*$M\$" "$box/calls"; then not_ok "$case_id: root renamed the stage across filesystems"
else ok "$case_id: placed by the helper; nothing renamed across filesystems by root"; fi

case_id="W8 an mv without -T refuses by name before any rename"
new_box w8; installed
: >"$box/state/mv-without-T"
run postinstall.sh configure ''
if [[ "$last_rc" -eq 0 ]] || ! grep -Fq 'refused: manifest-rename-unsupported' "$last_out.stderr"; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ -e "$box/$M" ]]; then not_ok "$case_id: a record was put in place anyway"
else ok "$case_id: refused before any rename"; fi

# --- M: the migration ------------------------------------------------------------------------
legacy() { # a record the service account could have written, claiming the account
	cat >"$box/$M" <<'JSON'
{"schema": "olivares.ai/local-install/v2", "account": {"user": "olivares", "group": "olivares", "user_created": true, "group_created": true}}
JSON
}
case_id="M1 account claims in a replaceable record are not imported into root's state"
new_box m1; installed
legacy
run postinstall.sh configure 26.9.0
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! grep -q '"user_created": false' "$box/$M" || ! grep -q '"group_created": false' "$box/$M"; then
	not_ok "$case_id: the new record carries the claims: $(grep -o '"[a-z]*_created": [a-z]*' "$box/$M" | tr '\n' ' ')"
elif grep -qx 'user_created=true\|group_created=true' "$box/var/lib/olivares-package/install-state" 2>/dev/null; then
	not_ok "$case_id: root's install-state carries the claims"
elif ! grep -Fq 'legacy account claims not imported' "$last_out.stderr"; then not_ok "$case_id: no notice: $(err)"
else ok "$case_id: both false; notice printed"; fi

case_id="M2 an account this package created stays recorded across the next install"
new_box m2
run postinstall.sh configure ''
first=$last_rc
run postinstall.sh configure 26.10.0
if [[ "$first$last_rc" != 00 ]]; then not_ok "$case_id: rc=$first/$last_rc $(err)"
elif ! grep -q '^groupadd ' "$box/calls" || ! grep -q '^useradd ' "$box/calls"; then not_ok "$case_id: the first install created no account"
elif ! grep -q '"user_created": true' "$box/$M" || ! grep -q '"group_created": true' "$box/$M"; then
	not_ok "$case_id: the second install lost root's own record of the account"
else ok "$case_id: created, then carried by root's own record"; fi

# --- R: the readers --------------------------------------------------------------------------
# reader_case ID HOW FORMAT: seed an install, damage the record HOW, remove the package.
reader_case() {
	local id=$1 how=$2 fmt=$3 arg start took
	new_box "r-$how-$fmt" "$fmt"; installed
	case "$fmt" in apk) run postinstall.sh 1.0.0-r0 ;; *) run postinstall.sh configure '' ;; esac
	[[ "$last_rc" -eq 0 ]] || { not_ok "$id: seed install rc=$last_rc $(err)"; return; }
	case "$fmt" in apk) arg=1.0.0-r0 ;; *) arg=remove ;; esac
	case "$how" in
	trusted) ;;
	untrusted) : >"$box/state/record-untrusted" ;;
	link) rm -f "$box/$M"; ln -s "$box/victim" "$box/$M" ;;
	fifo) rm -f "$box/$M"; mkfifo "$box/$M" ;;
	directory) rm -f "$box/$M"; mkdir -p "$box/$M" ;;
	esac
	: >"$box/calls"
	start=$SECONDS
	run preremove.sh "$arg"
	took=$((SECONDS - start))
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$id: the removal failed, rc=$last_rc $(err)"
	elif [[ "$took" -ge 5 ]]; then not_ok "$id: the removal waited ${took}s"
	elif ! victim_ok; then not_ok "$id: the victim was changed"
	elif [[ "$how" == trusted ]]; then
		if [[ "$fmt" == deb ]] && ! grep -q '^olivares uninstall --preserve ' "$box/calls"; then not_ok "$id: the engine was not asked to preserve"
		elif grep -Fq 'install record refused' "$last_out.stderr"; then not_ok "$id: a trusted record was reported refused"
		else ok "$id: the engine ran on the trusted record"; fi
	elif ! grep -Fq 'install record refused' "$last_out.stderr"; then not_ok "$id: the refusal is not reported: $(err)"
	elif [[ "$fmt" == deb ]] && ! grep -q '^systemctl disable --now olivares$' "$box/calls"; then not_ok "$id: no safe stop after the refusal"
	else ok "$id: removal completed with the safe stop; nothing followed"; fi
}
reader_case "R0 control: a trusted record, deb removal" trusted deb
reader_case "R1 the engine refuses an untrusted record, deb removal" untrusted deb
reader_case "R2 a link to a victim at the record's name, deb removal" link deb
reader_case "R3 a FIFO at the record's name, deb removal" fifo deb
reader_case "R4 a directory at the record's name, deb removal" directory deb
reader_case "R5 the engine refuses an untrusted record, apk removal" untrusted apk

# --- A: AppArmor, inside the box --------------------------------------------------------------
apparmor_box() {   # NAME PARSER(yes|no): a deb box whose kernel manages AppArmor
	new_box "$1" deb; installed
	# The box's own /proc: the kernel's userns switch present, the boot id copied (all the scripts read there besides a
	# process's stat, which a fresh configure does not reach), so the A cells run the same on any kernel.
	rm -f "$box/proc"; mkdir -p "$box/proc/sys/kernel/random"
	printf '0\n' >"$box/proc/sys/kernel/apparmor_restrict_unprivileged_userns"
	cat /proc/sys/kernel/random/boot_id >"$box/proc/sys/kernel/random/boot_id" 2>/dev/null || printf '00000000-0000-0000-0000-000000000000\n' >"$box/proc/sys/kernel/random/boot_id"
	mkdir -p "$box/sys/kernel/security/apparmor" "$box/etc/apparmor.d" "$box/usr/share/olivares/apparmor"
	cp "$root/packaging/apparmor/olivares-engine.conf" "$box/usr/share/olivares/apparmor/usr.bin.olivares"
	if [[ "$2" == yes ]]; then
		cat >"$box/bin/apparmor_parser" <<'STUB'
#!/bin/sh
printf 'apparmor_parser %s\n' "$*" >>"$OLIVARES_TEST_BOX/calls"
STUB
		chmod 0755 "$box/bin/apparmor_parser"
	fi
}
	case_id="A1 the profile is installed in the box and loaded before any start"
	apparmor_box a1 yes
	run postinstall.sh configure ''
	profile="$box/etc/apparmor.d/usr.bin.olivares"
	# No match is an answer here, not an error (set -e and pipefail end the suite on a pipeline that finds nothing).
	load=$({ grep -n "^apparmor_parser -r -W -T $profile\$" "$box/calls" || true; } | head -1 | cut -d: -f1)
	start=$({ grep -n -E '^systemctl (start|restart|try-restart)' "$box/calls" || true; } | head -1 | cut -d: -f1)
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
	elif ! cmp -s "$profile" "$root/packaging/apparmor/olivares-engine.conf"; then not_ok "$case_id: the box has no copy of the shipped profile"
	elif [[ -z "$load" ]]; then not_ok "$case_id: the parser did not load $profile"
	elif [[ -n "$start" && "$start" -lt "$load" ]]; then not_ok "$case_id: a start came before the load"
	else ok "$case_id"; fi
	case_id="A2 with no apparmor_parser the configuration is refused, the box untouched"
	apparmor_box a2 no
	run postinstall.sh configure ''
	if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: rc=0"
	elif ! grep -q 'apparmor-parser-missing' "$last_out.stderr"; then not_ok "$case_id: not refused as apparmor-parser-missing: $(err)"
	elif [[ -e "$box/etc/apparmor.d/usr.bin.olivares" ]]; then not_ok "$case_id: a profile was installed anyway"
	else ok "$case_id"; fi

# --- I: isolation, deny-closed --------------------------------------------------------------------------
case_id="I1 every path in the staged install scripts is inside the throwaway root or a read-only system path"
new_box i1 deb
mkdir -p "$box/sut"
for name in postinstall.sh preremove.sh rpm-posttrans.sh; do rewrite "$nfpm/$name" "$box/sut/$name" "$box" || could_not_look "could not stage $name"; done
outside=$(python3 - "$box" "$box/sut/postinstall.sh" "$box/sut/preremove.sh" "$box/sut/rpm-posttrans.sh" "$root/packaging/service/migrate-agentops-dropin.sh" <<'PY'
import re, sys
box, files = sys.argv[1], sys.argv[2:]
allowed = {"/dev/null", "/bin/sh", "/usr/bin/install", "/usr/sbin/nologin", "/sbin/nologin"}
path = re.compile(r"(?<![\w./$}-])/(?:etc|var|run|usr|sys|proc|opt|home|srv|tmp|lib|lib64|boot|root|bin|sbin|dev|mnt|media)(?:/[\w.+*-]*)*")
found = set()
for f in files:
    for line in open(f, encoding="utf-8"):
        if line.lstrip().startswith("#"):
            continue
        for m in path.finditer(line):
            p = m.group(0).rstrip("/")
            if p == box or p.startswith(box + "/") or "*" in p or p in allowed:
                continue
            found.add(p)
print(" ".join(sorted(found)))
PY
)
if [[ -n "$outside" ]]; then not_ok "$case_id: outside the box: $outside"; else ok "$case_id"; fi

case_id="I2 every command the scripts ran in any cell is a builtin, a script function or provided by the box"
unboxed=$(python3 - "$scratch" "$nfpm/postinstall.sh" "$nfpm/preremove.sh" "$nfpm/rpm-posttrans.sh" <<'PY'
import re, shutil, sys
from pathlib import Path
scratch = Path(sys.argv[1])
HOST_PATH = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
builtins = set("alias bg break cd command continue echo eval exec exit export false fc fg getopts hash jobs kill local "
               "printf pwd read readonly return set shift test times trap true type ulimit umask unalias unset wait [ : . "
               "if then else elif fi for while until do done case esac in { } ! &&".split())
functions = set()
for f in sys.argv[2:]:
    functions |= set(re.findall(r"^\s*([A-Za-z_][\w]*)\s*\(\)", Path(f).read_text(encoding="utf-8"), re.M))
missing = set()
for trace in scratch.glob("*/out/*.trace"):
    box = trace.parent.parent
    for line in trace.read_text(encoding="utf-8", errors="replace").splitlines():
        words = line[2:].split()
        while words and re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", words[0]):
            words.pop(0)
        if not words:
            continue
        cmd = words[0]
        if cmd in builtins or cmd in functions:
            continue
        # Only a command the host itself could run counts (a multi-line string's continuation lines are not commands).
        if not re.match(r"^(/[\w./+-]+|[A-Za-z_][\w.+-]*)$", cmd):
            continue
        if not cmd.startswith("/") and not shutil.which(cmd, path=HOST_PATH):
            continue
        if cmd.startswith("/"):
            if cmd == "/bin/sh" or cmd.startswith(str(scratch) + "/"):
                continue
            missing.add(cmd)
        elif not (box / "bin" / cmd).exists():
            missing.add(cmd)
print(" ".join(sorted(missing)))
PY
)
if [[ -n "$unboxed" ]]; then not_ok "$case_id: not provided by the box: $unboxed"; else ok "$case_id"; fi

printf '%s: %d cells, %d failed\n' "$me" "$cells" "$failures"
[[ "$failures" -eq 0 ]]
