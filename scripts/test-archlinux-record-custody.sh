#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Custody of the install record, as the Arch Linux scriptlets handle it. The same cells as
# scripts/test-package-manifest-custody.sh, run the way pacman runs them: nFPM (v2.47.0
# arch/arch.go writeScripts) copies each scriptlet body into a function of .INSTALL, and
# pacman sources .INSTALL and calls post_install NEW, post_upgrade NEW OLD or pre_remove OLD.
# The scriptlets are rewritten into a throwaway root by one fixed prefix table (checked to
# change nothing else); account tools, systemctl and the uninstall engine are recording
# stubs, and the engine stub refuses a record the way localinstall.Load does. No root, no
# container, and no host path outside the throwaway root is touched.
#
# Cells, each against an unrelated victim file where one applies:
#   W  the write: a link, a FIFO or a directory at the record's name, a link planted again
#      just before root's final operation, and a hard link swapped in after root placed the
#      record; the staging directory's safety and rename refusals; the data directory on its
#      own filesystem, where the product's helper places the record.
#   M  the migration: account-ownership claims in a record the service account can replace
#      are never imported; root's own record carries them, and goes with the package.
#   R  the readers: when the engine refuses the record (link, FIFO, directory, untrusted),
#      pre_remove still completes with the safe stop and touches no victim.
#   C  the service env file: post_install and post_upgrade leave it root:olivares with a
#      mode doctor accepts (0400, 0440, 0600, 0640; anything else becomes 0640), keep the
#      operator's content, and never follow a link at its name.
# Exit 0: every cell holds. Exit 1: a measured cell failed. Exit 2: could not look.
set -euo pipefail
LC_ALL=C
export LC_ALL
me=test-archlinux-record-custody

could_not_look() {
	printf '%s: COULD NOT CHECK — %s\n' "$me" "$*" >&2
	exit 2
}
root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
nfpm="$root/packaging/nfpm"
for tool in bash python3 mktemp mkfifo timeout stat ln; do
	command -v "$tool" >/dev/null 2>&1 || could_not_look "missing $tool"
done
for name in archlinux-postinstall.sh archlinux-preremove.sh archlinux-postremove.sh; do
	[[ -f "$nfpm/$name" ]] || could_not_look "missing $nfpm/$name"
done
sweep_lib="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/lib/scratch-sweep.sh"
[[ -f "$sweep_lib" ]] || could_not_look "missing $sweep_lib"
# shellcheck source=lib/scratch-sweep.sh
. "$sweep_lib"
scratch_parent="$(scratch_parent_of "${TMPDIR:-}")" ||
	could_not_look "TMPDIR must be an existing absolute directory other than / (got '${TMPDIR:-}')"
# Each box links /proc; scripts/lib/scratch-sweep.sh marks this run's scratch and removes what a killed run left.
scratch="$(mktemp -d "$scratch_parent/arch-record-custody.XXXXXX")"
cleanup() {
	chmod -R u+w "$scratch" 2>/dev/null || true
	case "$scratch" in "$scratch_parent"/arch-record-custody.*) rm -rf -- "$scratch" ;; esac
}
trap cleanup EXIT INT TERM
scratch_stamp "$scratch" || printf '%s: note: could not mark %s with its owner; it is left to the day rule\n' "$me" "$scratch" >&2
scratch_sweep "$scratch_parent" arch-record-custody "$scratch"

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
    "/etc/systemd/system", "/etc/subuid", "/etc/subgid", "/boot", "/proc",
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
	chmod 0755 "$box" "$box/var" "$box/var/lib"
	# The package ships the env file's example; the scriptlet makes the file from it.
	printf '# Olivares AI service environment (example)\n' >"$box/usr/share/olivares/olivares.env.example"
	chmod 0644 "$box/usr/share/olivares/olivares.env.example"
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
  disable)
    if [ -f "$OLIVARES_TEST_BOX/state/stop-fails" ]; then
      echo "Removed /etc/systemd/system/multi-user.target.wants/olivares.service." >&2
      echo "System has not been booted with systemd as init system (PID 1). Can't operate." >&2
      exit 1
    fi ;;
esac
exit 0
STUB
	for tool in rc-service rc-update update-initramfs dracut usermod; do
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
# temporary file inside TARGET's directory and renames it there, then prints the placed inode and mtime.
if [ "$1" = __place-install-manifest ]; then
  [ ! -f "$OLIVARES_TEST_BOX/state/place-refused" ] || exit 1
  if [ -f "$OLIVARES_TEST_BOX/state/place-output" ]; then cat "$OLIVARES_TEST_BOX/state/place-output"; exit 0; fi
  /usr/bin/cp -p "$2" "$3.olv-place" && /usr/bin/mv -T "$3.olv-place" "$3" || exit 1
  printf '%s %s\n' "$(/usr/bin/stat -c %i "$3")" "$(/usr/bin/stat -c %y "$3" | tr ' ' '_')"
  [ ! -f "$OLIVARES_TEST_BOX/state/place-extra-line" ] || echo 'a notice the script must not accept'
  exit 0
fi
[ "$1" = uninstall ] || exit 0
m="$OLIVARES_TEST_BOX/var/lib/olivares/install-manifest.json"
if [ -L "$m" ] || [ ! -f "$m" ] || [ -f "$OLIVARES_TEST_BOX/state/record-untrusted" ]; then
  echo "local install manifest must be a regular file owned by root, not a link: $m" >&2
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
# A failed stop is a plain error, exit 1, as in localinstall.stopService; a refused record is 2.
case "$2" in --preserve|--purge)
  systemctl disable --now olivares || { echo "Error: stop/disable systemd service: exit status 1" >&2; exit 1; } ;;
esac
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
	chmod 0755 "$box/bin/"* "$box/usr/bin/olivares"
	printf 'victim\n' >"$box/victim"
	chmod 0600 "$box/victim"
}
plant_hook() { printf '%s\n' "$3" >"$box/hooks/$1-$2"; }

# run FUNCTION ARGS...: pacman's call of one scriptlet function from .INSTALL, assembled as
# nFPM v2.47.0 writes it from the rewritten scriptlets; rc in $last_rc.
run_timeout=30
run() {
	local fn=$1 k name file
	shift
	mkdir -p "$box/out" "$box/sut"
	k=$(($(find "$box/out" -name '*.rc' | wc -l) + 1))
	: >"$box/sut/.INSTALL"
	for name in post_install post_upgrade pre_remove post_remove; do
		case "$name" in
		post_install | post_upgrade) file=archlinux-postinstall.sh ;;
		pre_remove) file=archlinux-preremove.sh ;;
		post_remove) file=archlinux-postremove.sh ;;
		esac
		rewrite "$nfpm/$file" "$box/sut/$file" "$box" || could_not_look "could not stage $file"
		{ printf 'function %s() {\n' "$name"; cat "$box/sut/$file"; printf '\n}\n\n'; } >>"$box/sut/.INSTALL"
	done
	printf '== %s %s\n' "$fn" "$*" >>"$box/calls"
	set +e
	env OLIVARES_TEST_BOX="$box" PATH="$box/bin:/usr/bin:/bin" timeout "$run_timeout" \
		bash -c '. "$1"; fn=$2; shift 2; "$fn" "$@"' _ "$box/sut/.INSTALL" "$fn" "$@" \
		>"$box/out/$k.stdout" 2>"$box/out/$k.stderr"
	last_rc=$?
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
run post_install 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! victim_ok; then not_ok "$case_id: the victim was rewritten or re-moded (mode $(stat -c %a "$box/victim"))"
elif ! record_ok; then not_ok "$case_id: the record is not a regular file after the install"
else ok "$case_id: the victim untouched; the link replaced by the record"; fi

case_id="W2 a link planted again just before root's final operation on the name"
new_box w2; installed
ln -s "$box/victim" "$box/$M"
plant_hook window install-manifest.json "/usr/bin/rm -f \"\$1\"; ln -s '$box/victim' \"\$1\""
run post_install 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! victim_ok; then not_ok "$case_id: the victim was rewritten or re-moded (mode $(stat -c %a "$box/victim"))"
elif ! record_ok; then not_ok "$case_id: the record is not a regular file after the install"
else ok "$case_id: the victim untouched; the name replaced without following the link"; fi

case_id="W3 a FIFO at the record's name does not block the install"
new_box w3; installed
mkfifo "$box/$M"
( sleep 5; while [ -p "$box/$M" ]; do exec 3>"$box/$M"; exec 3>&-; done ) & unblock=$!
start=$SECONDS
run post_install 26.10.0-1
took=$((SECONDS - start))
kill "$unblock" 2>/dev/null || true; wait "$unblock" 2>/dev/null || true
if [[ "$took" -ge 5 ]]; then not_ok "$case_id: the install waited ${took}s on the FIFO (rc=$last_rc)"
elif [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! record_ok; then not_ok "$case_id: the record is not a regular file after the install"
else ok "$case_id: finished in ${took}s; the FIFO replaced by the record"; fi

case_id="W4 a directory at the record's name refuses by name and stays empty"
new_box w4; installed
mkdir -p "$box/$M"
run post_install 26.10.0-1
if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: rc=0"
elif ! grep -Fq 'refused: manifest-destination-not-replaceable' "$last_out.stderr" || ! grep -Fq 'move it aside' "$last_out.stderr"; then
	not_ok "$case_id: no named refusal with the instruction: $(err)"
elif [[ ! -d "$box/$M" || -n "$(ls -A "$box/$M")" ]]; then not_ok "$case_id: the directory was changed"
else ok "$case_id: refused by name, with the instruction; the directory untouched"; fi

case_id="W5 a hard link to a victim swapped in after root placed the record"
new_box w5; installed
plant_hook after install-manifest.json "/usr/bin/rm -f \"\$1\"; ln '$box/victim' \"\$1\""
run post_install 26.10.0-1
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
	run post_install 26.10.0-1
	if [[ "$last_rc" -eq 0 ]]; then not_ok "$case_id: rc=0"
	elif ! grep -Fq 'refused: marker-directory-unsafe' "$last_out.stderr"; then not_ok "$case_id: $(err)"
	elif [[ -e "$box/$M" || -n "$(ls -A "$box/elsewhere" 2>/dev/null)" ]]; then not_ok "$case_id: something was written anyway"
	else ok "$case_id"; fi
done

# The data directory on its own volume or btrfs subvolume: root's stage cannot be renamed into it, so the
# product's helper places the record. The same install and upgrade on one filesystem never call it.
S=var/lib/olivares-package
# placed ID FS: the last run left the record, as FS (same|other) places it, and root's own state.
placed() {
	local id=$1 fs=$2 helper
	helper="$(grep -c "^olivares __place-install-manifest $box/$S/install-manifest.json.new $box/$M\$" "$box/calls" || true)"
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$id: rc=$last_rc $(err)"
	elif ! record_ok; then not_ok "$id: no record in place"
	elif [[ "$(stat -c %a "$box/$M")" != 640 ]]; then not_ok "$id: the record's mode is $(stat -c %a "$box/$M"), want 640"
	elif ! grep -qx "chown root:$(id -g) $box/$S/install-manifest.json.new" "$box/calls"; then not_ok "$id: the record was not given to root:olivares"
	elif [[ ! -f "$box/$S/install-state" ]]; then not_ok "$id: root's install-state was not written"
	elif [[ -e "$box/$S/install-manifest.json.new" ]]; then not_ok "$id: the stage was left behind"
	elif [[ "$fs" == other && "$helper" -ne 1 ]]; then not_ok "$id: the product's helper ran $helper times, want 1"
	elif [[ "$fs" == other ]] && grep -q "^mv .*$box/$M\$" "$box/calls"; then not_ok "$id: root renamed the stage across filesystems"
	elif [[ "$fs" == same && "$helper" -ne 0 ]]; then not_ok "$id: the helper ran on one filesystem"
	else ok "$id"; fi
}
for fs in same other; do
	new_box "w7-$fs"
	[[ "$fs" == same ]] || : >"$box/state/stage-other-fs"
	run post_install 26.10.0-1
	placed "W7 post_install with the data directory on the $fs filesystem places the record" "$fs"
	before="$(stat -c %i "$box/$M" 2>/dev/null || true)"
	: >"$box/calls"
	run post_upgrade 26.10.1-1 26.10.0-1
	case_id="W7 post_upgrade with the data directory on the $fs filesystem places a new record"
	if [[ "$last_rc" -eq 0 && "$(stat -c %i "$box/$M")" == "$before" ]]; then not_ok "$case_id: the old record is still there"
	elif [[ "$last_rc" -eq 0 ]] && ! grep -q '"user_created": true' "$box/$M"; then not_ok "$case_id: the record of the created account is lost"
	else placed "$case_id" "$fs"; fi
done

for how in refused extra-line empty no-mtime; do
	case_id="W7b a placement helper that fails ($how) refuses by name"
	new_box "w7b-$how"; installed
	: >"$box/state/stage-other-fs"
	case "$how" in
	refused | extra-line) : >"$box/state/place-$how" ;;
	empty) : >"$box/state/place-output" ;;
	no-mtime) printf '42\n' >"$box/state/place-output" ;;
	esac
	run post_install 26.10.0-1
	if [[ "$last_rc" -eq 0 ]] || ! grep -Fq 'refused: manifest-placement-failed' "$last_out.stderr"; then not_ok "$case_id: rc=$last_rc $(err)"
	elif [[ -e "$box/$S/install-manifest.json.new" ]]; then not_ok "$case_id: the stage was left behind"
	elif [[ -e "$box/$S/install-state" ]]; then not_ok "$case_id: the step went on after the refusal"
	else ok "$case_id"; fi
done

case_id="W8 an mv without -T refuses by name before any rename"
new_box w8; installed
: >"$box/state/mv-without-T"
run post_install 26.10.0-1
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
run post_upgrade 26.10.0-1 26.9.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! grep -q '"user_created": false' "$box/$M" || ! grep -q '"group_created": false' "$box/$M"; then
	not_ok "$case_id: the new record carries the claims: $(grep -o '"[a-z]*_created": [a-z]*' "$box/$M" | tr '\n' ' ')"
elif grep -qx 'user_created=true\|group_created=true' "$box/var/lib/olivares-package/install-state" 2>/dev/null; then
	not_ok "$case_id: root's install-state carries the claims"
elif ! grep -Fq 'legacy account claims not imported' "$last_out.stderr"; then not_ok "$case_id: no notice: $(err)"
else ok "$case_id: both false; notice printed"; fi

case_id="M2 an account this package created stays recorded across the next install"
new_box m2
run post_install 26.10.0-1
first=$last_rc
run post_upgrade 26.10.1-1 26.10.0-1
if [[ "$first$last_rc" != 00 ]]; then not_ok "$case_id: rc=$first/$last_rc $(err)"
elif ! grep -q '^groupadd ' "$box/calls" || ! grep -q '^useradd ' "$box/calls"; then not_ok "$case_id: the first install created no account"
elif ! grep -q '"user_created": true' "$box/$M" || ! grep -q '"group_created": true' "$box/$M"; then
	not_ok "$case_id: the second install lost root's own record of the account"
else ok "$case_id: created, then carried by root's own record"; fi

# reinstall_case ID FS: the package creates the account and is removed; the administrator removes the
# account and makes it again by hand; the package is installed again.
reinstall_case() {
	local id=$1 fs=$2 first removed
	new_box "m3-$fs"
	[[ "$fs" == same ]] || : >"$box/state/stage-other-fs"
	run post_install 26.10.0-1
	first=$last_rc
	grep -qx 'user_created=true' "$box/$S/install-state" 2>/dev/null || { not_ok "$id: the first install (rc=$first) did not record the account: $(err)"; return; }
	run pre_remove 26.10.0-1
	run post_remove 26.10.0-1
	removed=$last_rc
	if [[ "$removed" -ne 0 ]]; then not_ok "$id: the removal failed, rc=$removed $(err)"; return; fi
	if [[ -e "$box/$S" ]]; then not_ok "$id: the removal left $(find "$box/$S" | sed "s|$box||" | tr '\n' ' ')"; return; fi
	if [[ ! -f "$box/$M" || ! -f "$box/etc/olivares/olivares.env" ]]; then not_ok "$id: the removal took the data or the env file"; return; fi
	: >"$box/calls"
	run post_install 26.10.0-1
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$id: rc=$last_rc $(err)"
	elif grep -Eq '^(user|group)add ' "$box/calls"; then not_ok "$id: the account was created again"
	elif ! grep -q '"user_created": false, "group_created": false' "$box/$M"; then not_ok "$id: the record claims the account made by hand"
	elif ! grep -qx 'user_created=false' "$box/$S/install-state"; then not_ok "$id: root's own record claims the account made by hand"
	else ok "$id"; fi
}
reinstall_case "M3 after a removal, an account made by hand is not claimed by the next install (same filesystem)" same
reinstall_case "M3 after a removal, an account made by hand is not claimed by the next install (other filesystem)" other

case_id="M4 a removal follows no link at the package state directory"
new_box m4-link; installed
mkdir -p "$box/elsewhere"; printf 'x\n' >"$box/elsewhere/install-state"
ln -s "$box/elsewhere" "$box/$S"
run post_remove 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ ! -f "$box/elsewhere/install-state" ]]; then not_ok "$case_id: the removal followed the link"
else ok "$case_id"; fi

case_id="M5 a removal takes only the package's own names"
new_box m5-other; installed
mkdir -p "$box/$S"; printf 'x\n' >"$box/$S/kept-by-the-administrator"; : >"$box/$S/install-state"
run post_remove 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ -e "$box/$S/install-state" || ! -f "$box/$S/kept-by-the-administrator" ]]; then not_ok "$case_id: want install-state gone and the other file kept"
else ok "$case_id"; fi

case_id="M6 a removal leaves a package state directory that another user owns"
new_box m6-owner; installed
mkdir -p "$box/$S"; : >"$box/$S/install-state"
printf '#!/bin/sh\necho $(( $(/usr/bin/id "$1") + 1 ))\n' >"$box/bin/id"
run post_remove 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ ! -e "$box/$S/install-state" ]]; then not_ok "$case_id: the removal deleted a file in it"
else ok "$case_id"; fi

# --- C: the service env file ----------------------------------------------------------------
E=etc/olivares/olivares.env
# env_case ID BEFORE WANT FUNCTION ARGS...: BEFORE is the mode of the file pacman left (the
# payload, or an operator-edited backup file it kept); WANT is the mode after the scriptlet.
env_case() {
	local id=$1 before=$2 want=$3 gid
	shift 3
	new_box "c-$before"; installed
	printf 'OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443\n# operator edit\n' >"$box/$E"
	chmod "$before" "$box/$E"
	run "$@"
	gid=$(id -g)
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$id: rc=$last_rc $(err)"
	elif [[ "$(stat -c %a "$box/$E")" != "$want" ]]; then not_ok "$id: mode $(stat -c %a "$box/$E"), want $want"
	elif ! grep -qx "chown root:$gid $box/$E" "$box/calls"; then not_ok "$id: the file was not given to root:olivares"
	elif ! grep -qx '# operator edit' "$box/$E"; then not_ok "$id: the operator's content was replaced"
	else ok "$id: mode $want, root:olivares, content kept"; fi
}
env_case "C1 post_upgrade keeps an operator-edited 0644 env file and closes it" 644 640 post_upgrade 26.10.1-1 26.10.0-1
env_case "C2 post_install of the 0640 payload gives the group to the service account" 640 640 post_install 26.10.1-1
env_case "C3 an operator's stricter 0600 is kept" 600 600 post_upgrade 26.10.1-1 26.10.0-1
env_case "C3b an operator's 0440 is kept" 440 440 post_upgrade 26.10.1-1 26.10.0-1

case_id="C4 a link at the env file's name is not followed"
new_box c4; installed
printf 'victim\n' >"$box/victim-env"; chmod 0644 "$box/victim-env"
ln -s "$box/victim-env" "$box/$E"
run post_upgrade 26.10.1-1 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ "$(stat -c %a "$box/victim-env")" != 644 ]] || grep -qE "^ch(own|mod) .*$box/$E\$" "$box/calls"; then
	not_ok "$case_id: root changed the link's target"
else ok "$case_id: the victim untouched"; fi

# The env file is not a file of the package (pacman -Qkk compares every packaged file with
# root:root, and the olivares group's id differs per machine): the scriptlet makes it from the
# example when it is absent, and an upgrade from a package that still owned it puts back the
# edited file pacman saved as olivares.env.pacsave.
P=$E.pacsave
case_id="C5 post_install with no env file makes it from the example, 0640 root:olivares"
new_box c5; installed
run post_install 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ ! -f "$box/$E" || -L "$box/$E" ]]; then not_ok "$case_id: no env file"
elif [[ "$(stat -c %a "$box/$E")" != 640 ]]; then not_ok "$case_id: mode $(stat -c %a "$box/$E"), want 640"
elif ! grep -qx "chown root:$(id -g) $box/$E" "$box/calls"; then not_ok "$case_id: the file was not given to root:olivares"
elif ! cmp -s "$box/$E" "$box/usr/share/olivares/olivares.env.example"; then not_ok "$case_id: not the example's content"
else ok "$case_id"; fi

case_id="C6 post_upgrade from a package that owned the env file puts back the edited one pacman saved"
new_box c6; installed
printf 'OLIVARES_EXTRA_ARGS=--listen=127.0.0.1:8443\n# operator edit\n' >"$box/$P"; chmod 0640 "$box/$P"
run post_upgrade 26.10.1-1 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! grep -qx '# operator edit' "$box/$E" 2>/dev/null; then not_ok "$case_id: the operator's file is not in place"
elif [[ -e "$box/$P" ]]; then not_ok "$case_id: the .pacsave is still there"
elif [[ "$(stat -c %a "$box/$E")" != 640 ]] || ! grep -qx "chown root:$(id -g) $box/$E" "$box/calls"; then
	not_ok "$case_id: the file is not 0640 root:olivares"
elif ! grep -Fq "Your edited $box/$E is in place again" "$last_out.stdout"; then not_ok "$case_id: the notice does not say so"
else ok "$case_id"; fi

case_id="C7 post_install never takes a .pacsave left by an earlier removal"
new_box c7; installed
printf '# an old removal\n' >"$box/$P"
run post_install 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! cmp -s "$box/$E" "$box/usr/share/olivares/olivares.env.example"; then not_ok "$case_id: the env file is not the example"
elif ! grep -qx '# an old removal' "$box/$P"; then not_ok "$case_id: the .pacsave was touched"
else ok "$case_id"; fi

case_id="C8 post_upgrade keeps an env file that is there and leaves a .pacsave alone"
new_box c8; installed
printf '# current\n' >"$box/$E"; chmod 0640 "$box/$E"; printf '# saved\n' >"$box/$P"
run post_upgrade 26.10.1-1 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif ! grep -qx '# current' "$box/$E" || ! grep -qx '# saved' "$box/$P"; then not_ok "$case_id: a file was replaced"
else ok "$case_id"; fi

case_id="C9 a link at the .pacsave name is not moved into place"
new_box c9; installed
printf 'victim\n' >"$box/victim-env"; ln -s "$box/victim-env" "$box/$P"
run post_upgrade 26.10.1-1 26.10.0-1
if [[ "$last_rc" -ne 0 ]]; then not_ok "$case_id: rc=$last_rc $(err)"
elif [[ -L "$box/$E" ]] || ! cmp -s "$box/$E" "$box/usr/share/olivares/olivares.env.example"; then
	not_ok "$case_id: the link was taken as the env file"
elif [[ ! -L "$box/$P" ]] || [[ "$(cat "$box/victim-env")" != victim ]]; then not_ok "$case_id: the link or its victim changed"
else ok "$case_id"; fi

# --- R: the readers --------------------------------------------------------------------------
# reader_case ID HOW FORMAT: seed an install, damage the record HOW, remove the package.
reader_case() {
	local id=$1 how=$2 fmt=$3 start took
	new_box "r-$how-$fmt" "$fmt"; installed
	run post_install 26.10.0-1
	[[ "$last_rc" -eq 0 ]] || { not_ok "$id: seed install rc=$last_rc $(err)"; return; }
	case "$how" in
	trusted) ;;
	untrusted) : >"$box/state/record-untrusted" ;;
	link) rm -f "$box/$M"; ln -s "$box/victim" "$box/$M" ;;
	fifo) rm -f "$box/$M"; mkfifo "$box/$M" ;;
	directory) rm -f "$box/$M"; mkdir -p "$box/$M" ;;
	esac
	: >"$box/calls"
	start=$SECONDS
	run pre_remove 26.10.0-1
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
reader_case "R0 control: a trusted record, pacman -R" trusted deb
reader_case "R1 the engine refuses an untrusted record, pacman -R" untrusted deb
reader_case "R2 a link to a victim at the record's name, pacman -R" link deb
reader_case "R3 a FIFO at the record's name, pacman -R" fifo deb
reader_case "R4 a directory at the record's name, pacman -R" directory deb

# --- S: the stop that fails ------------------------------------------------------------------
# The engine exits 2 for a record it refuses and 1 for a stop that failed (a host where
# systemctl cannot stop the unit). The removal completes either way and names the true cause.
# stop_case ID HOW STOP: remove the package; HOW is trusted|untrusted, STOP ok|fails.
stop_case() {
	local id=$1 how=$2 stop=$3
	new_box "s-$how-$stop"; installed
	run post_install 26.10.0-1
	[[ "$last_rc" -eq 0 ]] || { not_ok "$id: seed install rc=$last_rc $(err)"; return; }
	[[ "$how" == untrusted ]] && : >"$box/state/record-untrusted"
	[[ "$stop" == fails ]] && : >"$box/state/stop-fails"
	: >"$box/calls"
	run pre_remove 26.10.0-1
	if [[ "$last_rc" -ne 0 ]]; then not_ok "$id: the removal failed, rc=$last_rc $(err)"
	elif grep -Eq '^keep[[:space:]]+(binary|config|unit)[[:space:]]' "$last_out.stdout"; then
		not_ok "$id: the engine's keep table reached package-removal stdout"
	elif ! grep -Fq "package manager will remove binary $box/usr/bin/olivares and unit $box/usr/lib/systemd/system/olivares.service" "$last_out.stdout"; then
		not_ok "$id: package-owned binary/unit removal is not disclosed"
	elif ! grep -Fq "config $box/etc/olivares/olivares.env is kept: it is the operator's, not a file of the package" "$last_out.stdout"; then
		not_ok "$id: config policy is not disclosed"
	elif ! grep -Fq "data $box/var/lib/olivares, keys and service account are preserved" "$last_out.stdout"; then
		not_ok "$id: retained data/keys/account are not disclosed"
	elif [[ "$how" == trusted ]] && grep -Fq 'install record refused' "$last_out.stderr"; then
		not_ok "$id: a record the engine accepted was reported refused: $(err)"
	elif [[ "$how" == trusted && "$stop" == fails ]] && ! grep -Fq 'Error: stop/disable systemd service: exit status 1' "$last_out.stderr"; then
		not_ok "$id: the engine's stop diagnostic was swallowed"
	elif [[ "$how" == untrusted ]] && ! grep -Fq 'local install manifest must be a regular file owned by root, not a link' "$last_out.stderr"; then
		not_ok "$id: the engine's refusal diagnostic was swallowed"
	elif [[ "$how" == trusted && "$stop" == fails ]] && ! grep -Fq 'uninstall engine failed (exit 1)' "$last_out.stderr"; then
		not_ok "$id: the engine failure is not named: $(err)"
	elif [[ "$how" == untrusted ]] && ! grep -Fq 'install record refused' "$last_out.stderr"; then
		not_ok "$id: the refusal is not reported: $(err)"
	elif [[ "$stop" == ok ]] && grep -Fq 'could not be stopped' "$last_out.stderr"; then
		not_ok "$id: a stop that worked was reported as failed: $(err)"
	elif [[ "$stop" == fails ]] && { ! grep -Fq 'could not be stopped' "$last_out.stderr" ||
		! grep -Fq "Can't operate" <(grep -F 'could not be stopped' "$last_out.stderr") ||
		! grep -Fq 'stop it yourself' "$last_out.stderr"; }; then
		not_ok "$id: the failed stop is not named with its reason: $(err)"
	else ok "$id: the cause is named truthfully"; fi
}
stop_case "S0 control: a trusted record, the stop works, pacman -R" trusted ok
stop_case "S1 a trusted record, the stop fails: the stop is named, pacman -R" trusted fails
stop_case "S2 a refused record, the stop fails: both causes named, pacman -R" untrusted fails
stop_case "S3 a refused record, the stop works: the safe stop, pacman -R" untrusted ok

printf '%s: %d cells, %d failed\n' "$me" "$cells" "$failures"
[[ "$failures" -eq 0 ]]
