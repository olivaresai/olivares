#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Arch Linux container leg of the package matrix. HOSTED ONLY: it builds real Arch
# packages with the release's native producer and runs the real pacman in disposable,
# network-none containers of the pinned archlinux:base image.
#   v1, v2   the tree's Arch package at 1.0 and 2.0, both built here with the
#            release's native producer. v1 is a synthetic N-1 built from this tree,
#            not a download of a published release asset.
#   repo     a signed pacman repository rendered from v2 by
#            `publish-package-repositories.sh --mode pacman-render`; repo-add is the
#            image's own, run through a wrapper in the same pinned image. The signing
#            key is a THROWAWAY key generated in job scratch; pacman-key --init and
#            --lsign-key run only inside the containers.
# Cells: install (pacman -U v1), upgrade (pacman -U v1 then v2), repo (pacman -Sy
# olivares under SigLevel = Required), remove (pacman -R after an operator edit; the env
# file is the operator's, not the package's, and stays), each installed state clean under
# `pacman -Qkk olivares`, three
# refusals under SigLevel = Required (an altered database, an unsigned database and a
# package signed by another key, each required to fail on the olivares signature), and
# a wrong-key causal control that installs the same package only after trusting its key.
# Every cell runs with a pacman.conf holding only [options] (the image's NoExtract lines
# kept) and [olivares]: [core] and [extra] cannot sync without network. The olivares binary is a test double that
# records its argv and reproduces only `uninstall --preserve` (systemctl disable --now);
# the containers have no systemd PID 1, so "not enabled" is read from the unit links
# and `systemctl is-enabled`, and nothing here starts the service.
# The leg records the image digest, the image's pacman version and the UTC date: Arch
# is rolling, and a digest ages.
#
# Exit 0: every cell holds. Exit 1: a measured cell failed. Exit 2: a tool, image, build
# or container could not be observed (never a pass).
#   --selftest-static   no docker and no build: cell syntax and judge controls.
#   OLIVARES_ARCH_IMAGE        archlinux:base by index digest (default below).
set -euo pipefail

_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
LC_ALL=C
export LC_ALL
export GOMAXPROCS="${GOMAXPROCS:-2}"
me=test-package-arch-matrix
CONTAINER_PREFIX=olivares-pkg-arch

could_not_look() {
	printf '%s: COULD NOT CHECK — %s\n' "$me" "$*" >&2
	exit 2
}
root="${OLIVARES_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"
# archlinux:base, index digest read 2026-09-27T09:44:35Z from registry-1.docker.io
# (image version 20260920.0.596911, created 2026-09-20).
arch_image="${OLIVARES_ARCH_IMAGE:-docker.io/library/archlinux@sha256:f3691b4dde62ba4c4b6f0ae2c1fbf28e8c0c8c4b9a35c7e06dc1f70e21aa29f6}"
[[ "$arch_image" =~ ^docker\.io/library/archlinux@sha256:[0-9a-f]{64}$ ]] || could_not_look "the Arch image is not pinned by digest: $arch_image"

# --- the cell: bash, runs as root inside the container ----------------------------------
emit_cell() {
	cat >"$1" <<'CELL'
#!/bin/bash
# Usage: cell.sh SCENARIO FINGERPRINT. /work holds the packages, the repositories, the
# public key (read-only); /out receives the observations. pacman is real.
set -u
scen=$1 fpr=$2
exec >/out/log 2>&1
obs() { printf '%s=%s\n' "$1" "$2" >>/out/obs; }
: >/out/obs
obs pacman "$(pacman -Q pacman 2>/dev/null | tr ' ' '_')"
# The image's NoExtract rules (docs, man pages, locales) stay: the licence texts are read
# where Arch keeps them, /usr/share/licenses. The count is recorded.
obs noextract-lines "$(grep -c '^NoExtract' /etc/pacman.conf || true)"
pacman-key --init >/dev/null 2>&1 || obs keyring init-failed
pacman-key --add /work/key.gpg >/dev/null 2>&1 || obs keyring add-failed
pacman-key --lsign-key "$fpr" >/dev/null 2>&1 || obs keyring lsign-failed
# write_conf REPO [CONF]: keep only the [options] section of CONF and add [olivares] at
# SigLevel = Required, served from /work/REPO. [core] and [extra] cannot sync here.
write_conf() {
	local conf="${2:-/etc/pacman.conf}"
	awk '/^\[/ {keep = ($0 == "[options]")} keep' "$conf" >"$conf.new" || return 1
	printf '\n[olivares]\nSigLevel = Required\nServer = file:///work/%s/stable/pacman/$arch\n' "$1" >>"$conf.new"
	mv -f "$conf.new" "$conf"
}
write_conf repo
# The package depends on git and passt, and these containers have no network to fetch them:
# pacman is told they are installed. No cell runs either of them.
offline=(--assume-installed git --assume-installed passt)
observe() { # PREFIX
	local p=$1 v
	v="$(pacman -Q olivares 2>/dev/null | awk '{print $2}')"; obs "$p.version" "${v:-absent}"
	obs "$p.binary" "$([ -x /usr/bin/olivares ] && echo present || echo absent)"
	obs "$p.unit" "$([ -f /usr/lib/systemd/system/olivares.service ] && echo present || echo absent)"
	obs "$p.stamp" "$(cat /usr/lib/olivares/package-init 2>/dev/null || echo absent)"
	obs "$p.user" "$(getent passwd olivares | awk -F: '{print $1 ":" $6 ":" $7}' || true)"
	obs "$p.uid" "$(id -u olivares 2>/dev/null || echo absent)"
	obs "$p.datadir" "$(stat -c '%U:%G:%a' /var/lib/olivares 2>/dev/null || echo absent)"
	obs "$p.manifest" "$(grep -o '"init": "[a-z]*"' /var/lib/olivares/install-manifest.json 2>/dev/null || echo absent)"
	obs "$p.env" "$([ -f /etc/olivares/olivares.env ] && echo present || echo absent)"
	obs "$p.envowner" "$(stat -c '%U:%G:%a' /etc/olivares/olivares.env 2>/dev/null || echo absent)"
	# The check the install message names: every file of the package as pacman recorded it.
	pacman -Qkk olivares >/out/qkk.$p 2>&1; obs "$p.qkk" "$?"
	cat /out/qkk.$p
	obs "$p.pacsave" "$([ -f /etc/olivares/olivares.env.pacsave ] && echo present || echo absent)"
	obs "$p.licenses" "$(cd /usr/share/licenses/olivares 2>/dev/null && ls -d LICENSE NOTICE LICENSING.md DISCLAIMER.md LICENSES 2>/dev/null | tr '\n' ',' || echo absent)"
	obs "$p.enabled" "$(systemctl is-enabled olivares 2>/dev/null || true)"
	obs "$p.wants" "$(find /etc/systemd/system -name 'olivares.service' 2>/dev/null | wc -l)"
}
run() { # NAME CMD...
	local name=$1 rc
	shift
	"$@"
	rc=$?
	obs "$name.rc" "$rc"
}
db_signature_error() { # LOG: only the tested repository's invalid/missing signature.
	grep -Eq "^error: olivares: (signature from .* is invalid|missing required signature)$|^error: database 'olivares' is not valid \(invalid or corrupted database \(PGP signature\)\)$|^error: failed retrieving file 'olivares.db.sig' from disk : Could not open file /work/neg-db-unsigned/stable/pacman/x86_64/olivares.db.sig$" "$1"
}
pkg_signature_error() { # LOG WRONG_FINGERPRINT: the generated key, not a display name.
	local fpr=$2
	[[ "$fpr" =~ ^[0-9A-F]{40}$ ]] || return 1
	grep -Fq "error: key \"${fpr: -16}\" could not be looked up remotely" "$1" &&
		grep -qx 'error: required key missing from keyring' "$1"
}
case "$scen" in
install)
	run install pacman -U --noconfirm "${offline[@]}" /work/v1.pkg.tar.zst
	observe install
	;;
upgrade)
	run install pacman -U --noconfirm "${offline[@]}" /work/v1.pkg.tar.zst
	observe before
	run upgrade pacman -U --noconfirm "${offline[@]}" /work/v2.pkg.tar.zst
	observe after
	grep -q 'Olivares AI upgraded from 1.0.0-1 to 2.0.0-1.' /out/log && obs upgrade.notice present || obs upgrade.notice absent
	;;
repo)
	run sync pacman -Sy --noconfirm
	run install pacman -S --noconfirm "${offline[@]}" olivares
	observe repo
	;;
remove)
	run sync pacman -Sy --noconfirm
	run install pacman -S --noconfirm "${offline[@]}" olivares
	printf '# operator edit\n' >>/etc/olivares/olivares.env
	run remove pacman -R --noconfirm olivares
	observe removed
	;;
neg-db-altered | neg-db-unsigned | neg-pkg-wrong-key)
	write_conf "$scen"
	run sync pacman -Sy --noconfirm >/out/sync.log 2>&1
	cat /out/sync.log
	if db_signature_error /out/sync.log; then obs neg.sigerr yes; else obs neg.sigerr no; fi
	# A cached database is not proof that pacman accepted its signature.
	if [ -e /var/lib/pacman/sync/olivares.db ]; then obs neg.synced present; else obs neg.synced absent; fi
	run install pacman -S --noconfirm "${offline[@]}" olivares >/out/install.log 2>&1
	cat /out/install.log
	if db_signature_error /out/install.log; then obs neg.dbsigerr yes; else obs neg.dbsigerr no; fi
	observe neg
	if [[ "$scen" == neg-pkg-wrong-key ]]; then
		wrong_fpr="$(cat /work/wrong-key.fpr)"
		if pkg_signature_error /out/install.log "$wrong_fpr"; then obs neg.pkgsigerr yes; else obs neg.pkgsigerr no; fi
		# Causal control: change only key trust, then install the same package under
		# the same Required policy. A network/tool failure cannot satisfy this pair.
		run control.add pacman-key --add /work/wrong-key.gpg
		run control.trust pacman-key --lsign-key "$wrong_fpr"
		run control.install pacman -S --noconfirm "${offline[@]}" olivares
		observe control
	fi
	;;
*) obs cell unknown-scenario ;;
esac
exit 0
CELL
}

# judge_cell OBS SCENARIO: prints the failed expectations; exit 0 when none.
judge_cell() {
	python3 - "$1" "$2" <<'PY'
import sys

obs = {}
for line in open(sys.argv[1], encoding="utf-8"):
    key, _, value = line.rstrip("\n").partition("=")
    obs[key] = value
scen = sys.argv[2]
bad = []
def want(key, value):
    if obs.get(key) != value:
        bad.append(f"{key}={obs.get(key)!r}, want {value!r}")
def refused(key):
    value = obs.get(key, "")
    if not value.isascii() or not value.isdecimal() or not 0 < int(value) < 256:
        bad.append(f"{key}={value!r}, want a nonzero command exit status")
def absent():
    for key in ("version", "binary", "unit"):
        want(f"neg.{key}", "absent")
def installed(p, version):
    want(f"{p}.version", version)
    for key, value in (("binary", "present"), ("unit", "present"), ("stamp", "systemd"),
                       ("user", "olivares:/var/lib/olivares:/usr/bin/nologin"),
                       ("datadir", "olivares:olivares:750"), ("manifest", '"init": "systemd"'),
                       ("env", "present"), ("envowner", "root:olivares:640"), ("qkk", "0"), ("licenses", "DISCLAIMER.md,LICENSE,LICENSES,LICENSING.md,NOTICE,"),
                       ("enabled", "disabled"), ("wants", "0")):
        want(f"{p}.{key}", value)
for key in ("keyring",):
    if key in obs:
        bad.append(f"keyring step failed: {obs[key]}")
if scen == "install":
    want("install.rc", "0"); installed("install", "1.0.0-1")
elif scen == "upgrade":
    want("install.rc", "0"); want("upgrade.rc", "0")
    installed("before", "1.0.0-1"); installed("after", "2.0.0-1")
    want("upgrade.notice", "present")
    if obs.get("before.uid") != obs.get("after.uid"):
        bad.append("the service account changed across the upgrade")
elif scen == "repo":
    want("sync.rc", "0"); want("install.rc", "0"); installed("repo", "2.0.0-1")
elif scen == "remove":
    want("install.rc", "0"); want("remove.rc", "0")
    for key, value in (("version", "absent"), ("binary", "absent"), ("unit", "absent"),
                       ("user", "olivares:/var/lib/olivares:/usr/bin/nologin"),
                       ("datadir", "olivares:olivares:750"), ("env", "present"), ("pacsave", "absent"),
                       ("wants", "0")):
        want(f"removed.{key}", value)
elif scen in ("neg-db-altered", "neg-db-unsigned"):
    refused("sync.rc"); refused("install.rc")
    want("neg.sigerr", "yes")
    want("neg.dbsigerr", "yes")
    absent()
elif scen == "neg-pkg-wrong-key":
    want("sync.rc", "0")
    refused("install.rc")
    want("neg.pkgsigerr", "yes")
    absent()
    for key in ("control.add.rc", "control.trust.rc", "control.install.rc"):
        want(key, "0")
    installed("control", "2.0.0-1")
else:
    bad.append(f"unknown scenario {scen}")
print("\n".join(bad))
sys.exit(1 if bad else 0)
PY
}
scenarios=(install upgrade repo remove neg-db-altered neg-db-unsigned neg-pkg-wrong-key)

selftest_static() {
	local t
	t="$(mktemp -d "${TMPDIR:?}/pkg-arch-selftest.XXXXXX")"
	st_fail() { rm -rf -- "$t"; printf 'not ok - %s\n' "$*" >&2; exit 1; }
	emit_cell "$t/cell.sh"
	bash -n "$t/cell.sh" || st_fail 'the cell does not parse'
	if grep -E '^[[:space:]]*(exec )?docker run' "$0" | grep -E -- '--privileged|docker.sock' >/dev/null; then
		st_fail 'a docker run invocation is privileged or names docker.sock'
	fi
	if grep -E '^[[:space:]]*(exec )?docker run' "$0" | grep -v -- '--network none' >/dev/null; then
		st_fail 'a docker run invocation has network'
	fi
	[[ "${#scenarios[@]}" -eq 7 ]] || st_fail "the leg has ${#scenarios[@]} cells, want 7"
	# RR-03: the cell's own pacman.conf writer on a sample of the image's file. Only
	# [options] (NoExtract kept) and [olivares] may remain: [core] and [extra] cannot
	# sync without network, and their failure must not decide a cell.
	awk '/^write_conf\(\) \{/,/^\}/' "$t/cell.sh" >"$t/write_conf.sh"
	grep -q '^write_conf()' "$t/write_conf.sh" || st_fail 'the cell has no write_conf'
	cat >"$t/pacman.conf" <<'CONF'
[options]
HoldPkg     = pacman glibc
Architecture = auto
NoExtract  = usr/share/help/* !usr/share/help/en*
NoExtract  = usr/share/gtk-doc/html/* usr/share/doc/*
SigLevel    = Required DatabaseOptional
LocalFileSigLevel = Optional

[core]
Include = /etc/pacman.d/mirrorlist

[extra]
Include = /etc/pacman.d/mirrorlist
CONF
	bash -c '. "$1"; write_conf repo "$2"' _ "$t/write_conf.sh" "$t/pacman.conf" || st_fail 'write_conf failed'
	[[ "$(grep -E '^\[' "$t/pacman.conf" | tr '\n' ' ')" == '[options] [olivares] ' ]] ||
		st_fail "pacman.conf sections after write_conf: $(grep -E '^\[' "$t/pacman.conf" | tr '\n' ' ')"
	[[ "$(grep -c '^NoExtract' "$t/pacman.conf")" -eq 2 ]] || st_fail 'write_conf dropped the image NoExtract lines'
	grep -qx 'SigLevel = Required' "$t/pacman.conf" || st_fail 'the olivares repository is not SigLevel = Required'
	grep -qx 'Server = file:///work/repo/stable/pacman/$arch' "$t/pacman.conf" || st_fail 'the olivares Server line'
	# Replay the pinned pacman's diagnostics through the emitted observers, including
	# unrelated failures and a different key. Do not infer crypto refusal from an rc.
	awk '/^(db|pkg)_signature_error\(\) \{/,/^\}/' "$t/cell.sh" >"$t/signature-errors.sh"
	printf '%s\n' "error: olivares: signature from \"TEST ONLY\" is invalid" \
		'error: failed to synchronize all databases (invalid or corrupted database (PGP signature))' >"$t/db-altered.log"
	printf '%s\n' "error: failed retrieving file 'olivares.db.sig' from disk : Could not open file /work/neg-db-unsigned/stable/pacman/x86_64/olivares.db.sig" >"$t/db-unsigned.log"
	printf '%s\n' 'error: olivares: missing required signature' \
		"error: database 'olivares' is not valid (invalid or corrupted database (PGP signature))" >"$t/db-install.log"
	printf '%s\n' 'error: olivares: failed to retrieve some files' >"$t/network.log"
	printf '%s\n' "error: database 'other' is not valid (invalid or corrupted database (PGP signature))" >"$t/other-db.log"
	for log in db-altered db-unsigned db-install; do
		bash -c '. "$1"; db_signature_error "$2"' _ "$t/signature-errors.sh" "$t/$log.log" || st_fail "missing $log signature diagnostic"
	done
	for log in network other-db; do
		if bash -c '. "$1"; db_signature_error "$2"' _ "$t/signature-errors.sh" "$t/$log.log"; then st_fail "unrelated $log counted as database signature refusal"; fi
	done
	printf '%s\n' ':: Import PGP key AAAABBBBCCCCDDDD, "Olivares.AI <enterprise@olivares.ai>"? [Y/n] error: key "AAAABBBBCCCCDDDD" could not be looked up remotely' \
		'error: required key missing from keyring' >"$t/pkg.log"
	bash -c '. "$1"; pkg_signature_error "$2" "$3"' _ "$t/signature-errors.sh" "$t/pkg.log" \
		000000000000000000000000AAAABBBBCCCCDDDD || st_fail 'missing generated-key refusal diagnostic'
	for fpr in 000000000000000000000000EEEEFFFF11112222 invalid ''; do
		if bash -c '. "$1"; pkg_signature_error "$2" "$3"' _ "$t/signature-errors.sh" "$t/pkg.log" "$fpr"; then st_fail 'an unrelated or missing key counted as the generated-key refusal'; fi
	done
	for pattern in 'required key missing' 'could not be looked up remotely'; do
		sed "/$pattern/d" "$t/pkg.log" >"$t/mutant.log"
		if bash -c '. "$1"; pkg_signature_error "$2" "$3"' _ "$t/signature-errors.sh" "$t/mutant.log" \
			000000000000000000000000AAAABBBBCCCCDDDD; then st_fail "missing $pattern counted as the generated-key refusal"; fi
	done
	good_install() {
		printf '%s\n' pacman=pacman_7.1.0-2 install.rc=0 install.version=1.0.0-1 install.binary=present \
			install.unit=present install.stamp=systemd install.user=olivares:/var/lib/olivares:/usr/bin/nologin \
			install.uid=970 install.datadir=olivares:olivares:750 'install.manifest="init": "systemd"' \
			install.env=present install.envowner=root:olivares:640 install.qkk=0 install.pacsave=absent \
			install.licenses=DISCLAIMER.md,LICENSE,LICENSES,LICENSING.md,NOTICE, install.enabled=disabled install.wants=0
	}
	good_install >"$t/good"
	judge_cell "$t/good" install >/dev/null || st_fail 'the judge refuses a good install'
	# Use independent two-number observations so fixture/judge drift is visible.
	{
		printf '%s\n' install.rc=0 upgrade.rc=0 upgrade.notice=present
		good_install | sed -e 's/^install\./before./' -e 's/^before.version=.*/before.version=1.0.0-1/'
		good_install | sed -e 's/^install\./after./' -e 's/^after.version=.*/after.version=2.0.0-1/'
	} >"$t/upgrade"
	judge_cell "$t/upgrade" upgrade >/dev/null || st_fail 'the judge refuses a MAJOR.MINOR upgrade'
	sed 's/^after.version=.*/after.version=2.0.0-1/' "$t/upgrade" >"$t/upgrade-patch"
	if judge_cell "$t/upgrade-patch" upgrade >/dev/null; then st_fail 'the judge accepts a patch-version upgrade'; fi
	sed 's/^after.uid=.*/after.uid=971/' "$t/upgrade" >"$t/upgrade-uid"
	if judge_cell "$t/upgrade-uid" upgrade >/dev/null; then st_fail 'the judge accepts a changed service account'; fi
	sed 's/^install.qkk=.*/install.qkk=1/' "$t/good" >"$t/qkk"
	if judge_cell "$t/qkk" install >/dev/null; then st_fail 'the judge accepts a pacman -Qkk olivares that reports an altered file'; fi
	sed 's/^install.envowner=.*/install.envowner=root:root:640/' "$t/good" >"$t/envowner"
	if judge_cell "$t/envowner" install >/dev/null; then st_fail 'the judge accepts an env file the olivares group cannot read'; fi
	sed 's/^install.enabled=.*/install.enabled=enabled/' "$t/good" >"$t/enabled"
	if judge_cell "$t/enabled" install >/dev/null; then st_fail 'the judge accepts an enabled unit'; fi
	sed 's/^install.licenses=.*/install.licenses=LICENSE,/' "$t/good" >"$t/nolicence"
	if judge_cell "$t/nolicence" install >/dev/null; then st_fail 'the judge accepts licence texts missing from /usr/share/licenses/olivares'; fi
	# Pacman retains rejected databases in its cache. Refusal of both operations,
	# with their own signature diagnostics and no installation, is the contract.
	printf '%s\n' sync.rc=1 install.rc=1 neg.version=absent neg.binary=absent neg.unit=absent \
		neg.sigerr=yes neg.dbsigerr=yes neg.synced=present >"$t/negdb"
	for scen in neg-db-altered neg-db-unsigned; do
		judge_cell "$t/negdb" "$scen" >"$t/verdict" || st_fail "the judge refuses the observed $scen: $(cat "$t/verdict")"
		for field in sync.rc install.rc; do
			for rc in 0 missing invalid 256 -1; do
				sed "s/^$field=.*/$field=$rc/" "$t/negdb" >"$t/mutant"
				if judge_cell "$t/mutant" "$scen" >/dev/null; then st_fail "the judge accepts $scen with $field=$rc"; fi
			done
		done
		for field in neg.sigerr neg.dbsigerr; do
			sed "s/^$field=.*/$field=no/" "$t/negdb" >"$t/mutant"
			if judge_cell "$t/mutant" "$scen" >/dev/null; then st_fail "the judge accepts $scen without $field"; fi
		done
		for field in neg.version neg.binary neg.unit; do
			sed "s/^$field=.*/$field=present/" "$t/negdb" >"$t/mutant"
			if judge_cell "$t/mutant" "$scen" >/dev/null; then st_fail "the judge accepts $scen with $field"; fi
		done
	done
	printf '%s\n' sync.rc=0 install.rc=1 neg.version=absent neg.binary=absent neg.unit=absent \
		neg.pkgsigerr=yes control.add.rc=0 control.trust.rc=0 control.install.rc=0 >"$t/negpkg"
	good_install | sed 's/^install\./control./; s/1.0.0-1/2.0.0-1/' >>"$t/negpkg"
	judge_cell "$t/negpkg" neg-pkg-wrong-key >"$t/verdict" || st_fail "the judge refuses the wrong-key refusal/control: $(cat "$t/verdict")"
	for mutation in sync.rc=1 install.rc=0 install.rc=missing install.rc=invalid neg.pkgsigerr=no \
		neg.version=present neg.binary=present neg.unit=present control.add.rc=1 control.trust.rc=1 \
		control.install.rc=1 control.version=absent; do
		sed "s/^${mutation%%=*}=.*/$mutation/" "$t/negpkg" >"$t/mutant"
		if judge_cell "$t/mutant" neg-pkg-wrong-key >/dev/null; then st_fail "the judge accepts wrong-key cell with $mutation"; fi
	done
	rm -rf -- "$t"
	printf '%s: selftest-static OK — cell parses, pacman.conf holds [options] and [olivares] only, 7 cells, no network or privilege, judge controls hold\n' "$me"
}
if [[ "${1:-}" == --selftest-static ]]; then
	selftest_static
	exit 0
fi

# --- hosted run ----------------------------------------------------------------------------
scratch_parent="${TMPDIR:-}"
[[ "$scratch_parent" == /* && -d "$scratch_parent" ]] || could_not_look 'TMPDIR must be an existing absolute directory'
for tool in bash cp curl docker find git go gpg gpgconf python3 sed sha256sum; do
	command -v "$tool" >/dev/null 2>&1 || could_not_look "missing $tool"
done
goreleaser_bin="${OLIVARES_GORELEASER:-$(command -v goreleaser 2>/dev/null || true)}"
[[ -n "$goreleaser_bin" && -x "$goreleaser_bin" ]] || could_not_look 'goreleaser is not on PATH and OLIVARES_GORELEASER is unset'
scratch="$(mktemp -d "$scratch_parent/pkg-arch.XXXXXX")"
keys="$(mktemp -d "$scratch_parent/pak.XXXXXX")"
container_names=()
cleanup() {
	rm -rf -- "${t:-}"
	local c
	for c in "${container_names[@]}"; do docker rm -f "$c" >/dev/null 2>&1 || true; done
	gpgconf --homedir "$keys/good" --kill all >/dev/null 2>&1 || true
	gpgconf --homedir "$keys/wrong" --kill all >/dev/null 2>&1 || true
	case "$scratch" in "$scratch_parent"/pkg-arch.*) rm -rf -- "$scratch" ;; esac
	case "$keys" in "$scratch_parent"/pak.*) rm -rf -- "$keys" ;; esac
}
t=   # local to the function that makes it; the trap can run here, after it returned: then t is this script's, empty
trap cleanup EXIT INT TERM
chmod 0700 "$keys"
mkdir -p "$scratch/gocache" "$scratch/work" "$scratch/cells"
export GOCACHE="$scratch/gocache"
printf 'date %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"

docker image inspect "$arch_image" >/dev/null 2>&1 || docker pull "$arch_image" >/dev/null 2>&1 ||
	could_not_look "image unavailable: $arch_image"
printf 'image %s = %s\n' "$arch_image" "$(docker image inspect --format '{{index .RepoDigests 0}}' "$arch_image" 2>/dev/null || echo unknown)"

# Two package sets from the release's exact-version native producer and a test-double binary.
build_set() { # LABEL VERSION
	local label=$1 version=$2 proj="$scratch/proj-$1" f a
	mkdir -p "$proj/cmd/olivares" "$proj/packaging" "$proj/scripts"
	cp -a "$root/packaging/." "$proj/packaging/"
	cp "$root/scripts/ensure-nfpm.sh" "$root/scripts/render-package-systemd.sh" "$proj/scripts/"
	for f in LICENSE NOTICE LICENSING.md DISCLAIMER.md; do cp "$root/$f" "$proj/"; done
	cp -a "$root/LICENSES" "$proj/LICENSES"
	# The native producer builds the product's SELinux policy package first (an rpm the Arch
	# package never carries; its own leg builds the real one). The fixture's stand-in writes a
	# noarch rpm of the same name with the pinned nFPM, as test-native-release-packages.py does.
	cat >"$proj/scripts/build-selinux-package.sh" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
dist= version=
while [ "$#" -gt 0 ]; do
	case "$1" in --dist) dist=$2; shift 2 ;; --version) version=$2; shift 2 ;; *) exit 2 ;; esac
done
[ -n "$dist" ] && [ -n "$version" ] && [ -n "${OLIVARES_NFPM_DIR:-}" ] || exit 2
nfpm="$(bash "$(dirname -- "$0")/ensure-nfpm.sh" --dest "$OLIVARES_NFPM_DIR")"
printf 'BZh9fixture' >"$dist/.policy-fixture.pp.bz2"
printf '{"name":"olivares-selinux","arch":"all","platform":"linux","version":"1.0.0","release":"1","maintainer":"fixture","description":"fixture","license":"AGPL-3.0-only","contents":[{"src":"%s","dst":"/usr/share/selinux/packages/targeted/olivares.pp.bz2"}]}\n' \
	"$dist/.policy-fixture.pp.bz2" >"$dist/.policy-fixture.json"
"$nfpm" package --config "$dist/.policy-fixture.json" --packager rpm \
	--target "$dist/olivares-selinux_${version}_linux_noarch.rpm" >/dev/null
rm -f -- "$dist/.policy-fixture.pp.bz2" "$dist/.policy-fixture.json"
SH
	cat >"$proj/cmd/olivares/main.go" <<'GO'
// Test double for the Arch leg: records argv; reproduces only the service effect of
// `olivares uninstall --preserve` for a systemd install.
package main

import (
	"os"
	"os/exec"
	"strings"
)

func main() {
	// The native package builder runs these two for the man pages and completions.
	if len(os.Args) == 3 && os.Args[1] == "__man" {
		_ = os.WriteFile(os.Args[2]+"/olivares.1", []byte(".TH OLIVARES 1\n"), 0o644)
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "completion" {
		_, _ = os.Stdout.WriteString("# olivares completion\n")
		return
	}
	if f, err := os.OpenFile("/out/calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.WriteString("olivares " + strings.Join(os.Args[1:], " ") + "\n")
		_ = f.Close()
	}
	if len(os.Args) >= 3 && os.Args[1] == "uninstall" && os.Args[2] == "--preserve" {
		_ = exec.Command("systemctl", "disable", "--now", "olivares").Run()
	}
}
GO
	printf 'module github.com/olivaresai/olivares\n\ngo 1.26\n' >"$proj/go.mod"
	{
		printf '%s\n' 'version: 2' 'project_name: olivares' 'builds:' \
			'  - id: olivares' '    main: ./cmd/olivares' '    binary: olivares' \
			'    goos: [linux]' '    goarch: [amd64, arm64]' '    env: [CGO_ENABLED=0]' \
			'archives:' '  - formats: [tar.gz]' '    files: [NOTICE]' \
			'checksum:' '  name_template: checksums.txt' \
			'snapshot:' "  version_template: \"$version\""
	} >"$proj/.goreleaser.yaml"
	(
		cd "$proj" &&
		git init -q &&
		git config user.name fixture &&
		git config user.email fixture@example.invalid &&
		git add -- .goreleaser.yaml go.mod cmd scripts packaging LICENSE NOTICE LICENSING.md DISCLAIMER.md LICENSES &&
		git -c core.hooksPath= -c commit.gpgsign=false commit -q --no-verify -s -m "test: Arch leg project" &&
		git remote add origin https://example.invalid/olivares/olivares.git &&
		"$goreleaser_bin" release --snapshot --clean --config .goreleaser.yaml \
			--skip=before,publish,sign,sbom,docker,validate,homebrew,ko,nix,scoop,snapcraft,winget,aur,announce,notarize,chocolatey,flatpak,makeself,mcp,srpm ||
			exit
		OLIVARES_NFPM_DIR="$scratch/nfpm" python3 "$root/scripts/build-native-release-packages.py" \
			--root "$proj" --dist "$proj/dist" --version "$version" \
			--source-date-epoch "$(git show -s --format=%ct HEAD)"
	) >"$scratch/build-$label.out" 2>&1 || {
		sed -n '1,120p' "$scratch/build-$label.out" >&2
		could_not_look "goreleaser could not build the $label set"
	}
	a="$(find "$proj/dist" -name "olivares_${version}_linux_amd64.pkg.tar.zst" -print | sed -n '1p')"
	[[ -n "$a" && -f "$a" ]] || could_not_look "the $label set has no olivares_${version}_linux_amd64.pkg.tar.zst"
	cp "$a" "$scratch/work/$label.pkg.tar.zst"
	mkdir -p "$scratch/release-$label"
	cp "$a" "$scratch/release-$label/"
}
build_set v1 1.0.0
build_set v2 2.0.0

# Throwaway keys, made here and nowhere else.
for name in good wrong; do
	mkdir -m 0700 "$keys/$name"
	gpg --homedir "$keys/$name" --batch --pinentry-mode loopback --passphrase '' \
		--quick-generate-key "Olivares pacman TEST ONLY $name <pacman-test-$name@invalid.olivares.ai>" rsa2048 sign 0 \
		>/dev/null 2>&1 || could_not_look "cannot generate throwaway key $name"
	gpg --homedir "$keys/$name" --batch --with-colons --list-secret-keys 2>/dev/null |
		awk -F: '$1=="fpr"{print $10; exit}' >"$keys/$name.fpr"
	gpg --homedir "$keys/$name" --batch --pinentry-mode loopback --passphrase '' --armor \
		--export-secret-keys "$(cat "$keys/$name.fpr")" >"$keys/$name.asc"
	chmod 0600 "$keys/$name.asc"
done
fpr="$(cat "$keys/good.fpr")"
cp "$keys/wrong.fpr" "$scratch/work/wrong-key.fpr"
gpg --homedir "$keys/wrong" --batch --export "$(cat "$keys/wrong.fpr")" >"$scratch/work/wrong-key.gpg" ||
	could_not_look 'cannot export the wrong public key for the trust control'

# repo-add from the pinned image, run as this user on the current directory.
cat >"$scratch/repo-add" <<WRAP
#!/usr/bin/env bash
exec docker run --rm --network none --user "$(id -u):$(id -g)" --volume "\$PWD:/r" --workdir /r \
	--entrypoint repo-add "$arch_image" "\$@"
WRAP
chmod 0755 "$scratch/repo-add"
mkdir -p "$scratch/work/repo"
OLIVARES_REPO_ADD_BIN="$scratch/repo-add" OLIVARES_PACMAN_SIGNING_KEY_FILE="$keys/good.asc" \
	OLIVARES_PACMAN_SIGNING_FINGERPRINT="$fpr" OLIVARES_PACMAN_EXPECTED_FINGERPRINT="$fpr" TMPDIR="$scratch" \
	bash "$root/scripts/publish-package-repositories.sh" --mode pacman-render --tree "$scratch/work/repo" \
	--pacman-packages "$scratch/release-v2" --version 2.0.0 --source-date-epoch "$(date -u +%s)" ||
	could_not_look 'the publisher could not render the test repository'
cp "$scratch/work/repo/keys/olivares-pacman-repository.gpg" "$scratch/work/key.gpg"
# The refusal repositories: an altered database, an unsigned database, a package signed
# by the other throwaway key.
pkg=olivares_2.0.0_linux_amd64.pkg.tar.zst
for variant in neg-db-altered neg-db-unsigned neg-pkg-wrong-key; do
	cp -a "$scratch/work/repo" "$scratch/work/$variant"
done
printf 'x' >>"$scratch/work/neg-db-altered/stable/pacman/x86_64/olivares.db"
rm -f -- "$scratch/work/neg-db-unsigned/stable/pacman/x86_64/olivares.db.sig"
gpg --homedir "$keys/wrong" --batch --yes --pinentry-mode loopback --passphrase '' \
	--local-user "$(cat "$keys/wrong.fpr")!" --no-armor --detach-sign \
	--output "$scratch/work/neg-pkg-wrong-key/stable/pacman/x86_64/$pkg.sig" \
	"$scratch/work/neg-pkg-wrong-key/stable/pacman/x86_64/$pkg" >/dev/null 2>&1 ||
	could_not_look 'cannot sign with the wrong key'
emit_cell "$scratch/work/cell.sh"
(cd "$scratch/work" && find . -type f -name '*.pkg.tar.zst' -exec sha256sum {} +) | sort | tee "$scratch/artifacts.sha256"

failed=0 cells=0 pacman_version=unknown
for scen in "${scenarios[@]}"; do
	out="$scratch/cells/$scen"
	mkdir -p "$out"
	cname="$CONTAINER_PREFIX-$scen-$$"
	container_names+=("$cname")
	set +e
	docker run --name "$cname" --rm --network none \
		--volume "$scratch/work:/work:ro" --volume "$out:/out" \
		"$arch_image" /bin/bash /work/cell.sh "$scen" "$fpr" >"$out.docker.out" 2>&1
	drc=$?
	set -e
	[[ "$drc" -eq 0 && -s "$out/obs" ]] || { sed -n '1,40p' "$out.docker.out" "$out/log" >&2 2>/dev/null; could_not_look "container $cname exited $drc"; }
	pacman_version="$(sed -n 's/^pacman=//p' "$out/obs" | sed -n '1p')"
	cells=$((cells + 1))
	if verdict="$(judge_cell "$out/obs" "$scen")"; then
		printf 'ok - %s\n' "$scen"
	else
		failed=$((failed + 1))
		printf 'not ok - %s\n%s\n' "$scen" "$(sed 's/^/    /' <<<"$verdict")"
		sed -n '1,60s/^/    | /p' "$out/log"
	fi
done
printf 'recorded: image %s, %s, date %s\n' "$arch_image" "${pacman_version:-unknown}" \
	"$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf '%s: %d cells, %d failed\n' "$me" "$cells" "$failed"
[[ "$cells" -eq "${#scenarios[@]}" && "$failed" -eq 0 ]] || exit 1
