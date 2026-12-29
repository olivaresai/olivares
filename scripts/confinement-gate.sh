#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The installed-confinement gate: ordinary use of the installed product logs no denial.
#
# It boots a clean, digest-pinned cloud image under KVM (AlmaLinux 10, Rocky Linux 10, Fedora 44 or openSUSE Leap 16.0
# with SELinux Enforcing, Debian 12, Debian 13 or Ubuntu 24.04 with AppArmor), installs the packages of --packages DIR as the install
# guide says (the rpm with its policy package, by dnf or by zypper, or the deb; with --route repository, the guide's
# repository route instead: `dnf install olivares` from a repository holding them), checks on rpm that the release's
# policy package is installed and that SELinux holds the module it ships, and walks the journeys of scripts/confinement-gate/walk.py (or --walk FILE, a paid edition's walk that
# imports it; --with FILE puts a module it needs beside it) against the model double (scripts/speed/model-double.py), which runs on this host's loopback and which
# the guest reaches as 10.0.2.2. Then scripts/confinement-denials.sh reads every denial the kernel and the user-space
# object managers logged since the install: it must have seen its own canary, and it must find nothing outside
# scripts/confinement-denials.allow (empty at delivery).
#
# --from DIR is the upgrade proof: the guest installs DIR's packages first (a published release and its policy; or, with
# --from channel, the release the package channel serves, by the install guide's repository line),
# walks the journeys so that release writes its data and profile homes, then upgrades to --packages by the upgrade
# guide's repository line (`dnf upgrade olivares`, or apt's --only-upgrade, from a local repository of --packages; with
# --upgrade-names all, a plain `dnf upgrade` of everything; zypper, which the guide gives no repository for, installs the
# release's files as its install line does) with
# the package manager alone (no manual relabel), checks that the release's policy package came with it and that SELinux
# holds the module it ships, checks that every file under the data directory and the registered
# folders carries the label the installed policy gives it (restorecon -n finds nothing to change), walks again, and
# then installs the product package again without the policy package and checks the labels again (rpm).
# The census window then starts at the upgrade.
#
# usage: confinement-gate.sh --system almalinux-10|rocky-10|fedora-44|opensuse-leap-16|debian-12|debian-13|ubuntu-24.04
#                            --packages DIR [--from DIR] [--walk FILE] [--route files|repository]
#                            [--steps 'STEP ...'] [--from-steps 'STEP ...'] [--upgrade-names 'NAME ...'|all]
#                            [--rollback] [--no-userns] [--with FILE]... [--evidence DIR]
#        --from-steps are the journeys walked on the previous release (default: setup folders tools provider session_plain;
#        1.0.1 starts no session in a Git repository);
#        --upgrade-names are the packages the upgrade line names (default: olivares; all: every package, `dnf upgrade`),
#        and the packages --route repository installs by name.
#        --rollback (with --from DIR, dnf): after the walk on the upgraded release, the product package alone goes back
#        to --from's (the upgrade guide's systemd rollback, `dnf downgrade`), the policy package stays, and every
#        installed tool starts a session again on the previous engine under the new policy;
#        --no-userns: the guest allows no user namespaces (sysctl user.max_user_namespaces=0) before the install,
#        as a host whose administrator turned them off;
#        (--from DIR|channel)
#        confinement-gate.sh guest URL       (run in the guest by cloud-init; not for people)
# env:   OLV_GATE_CACHE (default ~/.cache/olivares-confinement-gate) keeps the verified images;
#        OLV_GATE_MINUTES (default 60) bounds the guest; OLV_GATE_MEM (MiB, default 4096), OLV_GATE_CPUS (default 2);
#        OLV_GATE_DOOR on a shared test host: a command the gate runs with the guest's MiB appended before the guest
#        starts; exit 0 admits it, any other exit means wait (asked again every 2 minutes, at most
#        OLV_GATE_DOOR_MINUTES, default 60). OLV_GATE_WRAP: words put before the guest's command (a resource slice of the host).
#        In a CI job the guest is the job's own: neither is set.
# One guest at a time: run the legs one after the other. The gate reports the guest's peak resident memory.
# Needs: qemu-system-x86_64, qemu-img, curl, python3 and a usable /dev/kvm. No root on the host.
# Answers: 0 no denial · 1 a denial, or a journey failed · 2 usage · 3 could not look (no canary, no guest, no result).
set -euo pipefail
export LC_ALL=C

HERE=$(cd "$(dirname "$0")" && pwd)

# --------------------------------------------------------------------------------------------------- in the guest
if [[ ${1:-} == guest ]]; then
  url=${2:?url}
  out=/dev/ttyS1
  [[ -w $out ]] || out=/dev/stderr
  exec > >(tee -a /root/confinement-gate.log > "$out") 2>&1
  say() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*"; }
  result() { trap - EXIT; say "GUEST-RESULT $1"; sync; exit 0; }
  trap 'say "GUEST-RESULT BLIND the guest script stopped before its result"' EXIT
  kit=/root/gate-kit
  mkdir -p "$kit"
  curl -fsS --retry 5 -o "$kit/MANIFEST" "$url/kit/MANIFEST" || result "BLIND the kit could not be fetched"
  while read -r f; do
    mkdir -p "$kit/$(dirname "$f")"
    curl -fsS --retry 5 -o "$kit/$f" "$url/kit/$f" || result "BLIND $f could not be fetched"
  done < "$kit/MANIFEST"
  chmod +x "$kit/confinement-denials.sh"
  # shellcheck disable=SC1091
  . "$kit/gate.env"
  export OLV_DOUBLE OLV_GATE_STATE=/root/gate-state.json
  cd "$kit"   # a paid edition's walk imports walk.py from here
  walk=$kit/walk.py
  [[ -s $kit/walk-extra.py ]] && walk=$kit/walk-extra.py
  names=${GATE_UPGRADE_NAMES:-olivares}
  if command -v dnf > /dev/null; then
    family=rpm
    [[ $(getenforce) == Enforcing ]] || result "BLIND SELinux is $(getenforce), not Enforcing"
    dnf -y -q install git policycoreutils-python-utils audit > /dev/null || result "BLIND the system's packages could not be installed"
    repo() {
      dnf -y -q install createrepo_c > /dev/null && createrepo_c -q "$1" &&
        printf '[gate-release]\nname=gate release\nbaseurl=file://%s\ngpgcheck=0\nenabled=1\n' "$1" > /etc/yum.repos.d/gate-release.repo
    }
    # The install guide's two routes: the release's files, or the repository and the package by name.
    if [[ ${GATE_ROUTE:-files} == repository ]]; then
      # shellcheck disable=SC2086
      install() { repo "$1" && say "dnf install $names" && dnf -y install $names; }
    else
      install() { dnf -y -q install "$1"/*.rpm; }
    fi
    # The upgrade guide's repository route: the release's packages in a repository, then `dnf upgrade olivares`
    # (or a plain `dnf upgrade` of everything).
    upgrade() {
      repo "$1" || return 1
      if [[ $names == all ]]; then say "dnf upgrade (everything)"; dnf -y upgrade; else say "dnf upgrade $names"; dnf -y upgrade $names; fi
    }
    remove() { dnf -y remove "$@"; }
  elif command -v zypper > /dev/null; then
    family=rpm
    [[ $(getenforce) == Enforcing ]] || result "BLIND SELinux is $(getenforce), not Enforcing"
    zypper -n -q install git policycoreutils-python-utils audit > /dev/null || result "BLIND the system's packages could not be installed"
    systemctl enable --now auditd > /dev/null 2>&1 || true
    # The install guide's zypper line. zypper exits non-zero when container-selinux or passt-selinux come in with the
    # packages although all stay installed (INSTALL.md), so what decides is whether rpm holds every package.
    install() {
      zypper -n install --allow-unsigned-rpm "$1"/*.rpm || say "zypper exited $?"
      local names
      read -ra names <<< "$(rpm -qp --qf '%{NAME} ' "$1"/*.rpm)"
      rpm -q "${names[@]}"
    }
    # The guide gives zypper no repository: the upgrade installs the new release's files the same way.
    upgrade() { say "zypper install --allow-unsigned-rpm (the new release's files)"; install "$1"; }
    remove() { zypper -n rm "$@"; }
  else
    family=deb
    aa-enabled -q 2> /dev/null || [[ $(cat /sys/module/apparmor/parameters/enabled 2> /dev/null) == Y ]] ||
      result "BLIND AppArmor is not enabled"
    export DEBIAN_FRONTEND=noninteractive
    apt-get -qq update && apt-get -qq install -y git apparmor-utils > /dev/null || result "BLIND the system's packages could not be installed"
    install() { apt-get -qq install -y "$1"/*.deb; }
    # The upgrade guide's repository route: the release's packages in a repository, then apt's only-upgrade.
    upgrade() {
      apt-get -qq install -y dpkg-dev > /dev/null && (cd "$1" && dpkg-scanpackages -m . > Packages) &&
        echo "deb [trusted=yes] file:$1 ./" > /etc/apt/sources.list.d/gate-release.list &&
        apt-get -qq update && apt-get install -y --only-upgrade ${GATE_UPGRADE_NAMES:-olivares}
    }
  fi
  # The guide's start, then the service must be active and answer /readyz on its own address.
  hidden_pass() {
    local t0 r=0 h lost0 lost1 seen=0
    t0=$(date +%s)
    lost0=$(auditctl -s 2> /dev/null | awk '$1 == "lost" { print $2 }')
    semodule -DB || { say "semodule -DB failed"; return 1; }
    h=$(date +%s)
    python3 "$walk" tool_starts || r=1
    "$kit/confinement-denials.sh" --since "$h" > "$kit/hidden.out" 2>&1 || seen=$?
    sed 's/^/  hidden: /' "$kit/hidden.out"
    semodule -B || { say "semodule -B failed: the dontaudit rules are not restored"; return 1; }
    # A rule hides every refusal of its types, not only the one its row names: each hidden record must be one a row
    # of expected-denials.tsv names, or a refusal of denied.tsv the distribution's policy hides (hidden.py, from the
    # table generate.py writes beside it).
    if ((seen != 3)); then
      python3 -I "$kit/hidden.py" "$kit/denials.tsv" "$kit/hidden.out" || { r=1; say "a rule hides a refusal no row accounts for (above)"; }
    fi
    lost1=$(auditctl -s 2> /dev/null | awk '$1 == "lost" { print $2 }')
    say "audit records the kernel lost while dontaudit rules were off: $((${lost1:-0} - ${lost0:-0}))"
    say "the tools' starts with dontaudit rules off: $([[ $r == 0 ]] && echo succeeded || echo FAILED) ($(($(date +%s) - t0)) s)"
    ((seen != 3)) || return 3
    return "$r"
  }
  start() {
    systemctl enable --now olivares || return 1
    local _
    for _ in $(seq 1 90); do
      curl -fsSk -o /dev/null https://127.0.0.1:8443/readyz && { say "started: olivares is $(systemctl is-active olivares) and /readyz answers 200"; return 0; }
      sleep 2
    done
    systemctl status olivares --no-pager | tail -n 20
    say "olivares did not answer /readyz in 180 s"
    return 1
  }
  # rpm: the release's policy package is the one installed, and SELinux holds the module it ships at priority 200.
  policy_check() {
    [[ $family == rpm ]] || return 0
    local want have shipped
    want=$(rpm -qp --qf '%{VERSION}-%{RELEASE}' "$kit"/packages/olivares-selinux*.rpm)
    have=$(rpm -q --qf '%{VERSION}-%{RELEASE}' olivares-selinux || true)
    shipped=$(cat /usr/share/olivares-selinux/olivares.cil.sha256 2> /dev/null || true)
    say "policy package $1: $have (the release's: $want)"
    [[ $have == "$want" ]] || result "FAIL the policy package is $have $1, not the release's $want"
    semodule -s targeted -lfull -m | awk -v sum="sha256:$shipped" '$1 == 200 && $2 == "olivares" && $4 == sum { f = 1 } END { exit !f }' ||
      result "FAIL SELinux does not hold the module the release's policy package ships (sha256:$shipped)"
    say "loaded: the module olivares at priority 200 is the one the release ships (sha256:$shipped)"
  }
  # rpm: every file of the data directory, the registered folders, and the packaged document converter has the label
  # the installed policy gives it.
  labels_check() {
    local changed dirs=(/var/lib/olivares /srv/w-plain /srv/w-git /srv/w-skills)
    [[ -d /usr/lib/olivares/markitdown ]] && dirs+=(/usr/lib/olivares/markitdown)
    changed=$(restorecon -nRv "${dirs[@]}" 2>&1 | head -50 || true)
    [[ -z $changed ]] || { printf '%s\n' "$changed"; result "FAIL labels left wrong $1 (restorecon -n would change them)"; }
    say "labels $1: restorecon -n finds nothing to change under the data directory, registered folders, and converter"
  }
  # rpm: erasing the packages after the walk labeled its folders as INSTALL.md says leaves SELinux no module of
  # olivares and no file-context record of its types (a record names the module, and semodule refused to remove it:
  # measured on openSUSE Leap 16.0), prints nothing about a script the system does not have, and the release installs
  # again over the data the erase keeps.
  erase_check() {
    [[ $family == rpm ]] || return 0
    local out left pkgs=(olivares olivares-selinux)
    rpm -q olivares-documents >/dev/null 2>&1 && pkgs+=(olivares-documents)
    say "erasing ${pkgs[*]}, with the walk's folders labeled as INSTALL.md says"
    out=$(remove "${pkgs[@]}" 2>&1) || { printf '%s\n' "$out"; result "FAIL the erase failed"; }
    if [[ " ${pkgs[*]} " == *" olivares-documents "* && -e /usr/lib/olivares/markitdown ]]; then
      result "FAIL /usr/lib/olivares/markitdown was left behind after erasing olivares-documents"
    fi
    printf '%s\n' "$out" | grep -E 'olivares-selinux:|varrun' | sed 's/^/  erase: /' || true
    ! printf '%s\n' "$out" | grep -q 'varrun-convert' || result "FAIL the erase printed an error about varrun-convert.sh"
    ! semodule -s targeted -l | awk '$1 == "olivares" { f = 1 } END { exit !f }' ||
      result "FAIL SELinux still holds the module olivares after the erase"
    left=$(semanage fcontext -l -C 2> /dev/null | grep -E ':olivares_[a-z0-9_]+_t:' || true)
    [[ -z $left ]] || { printf '%s\n' "$left"; result "FAIL file-context records of the module's types are left after the erase"; }
    say "erased: SELinux holds no module olivares and no file-context record of its types"
    install "$kit/packages" && start || result "FAIL the release did not install again after the erase"
    policy_check "after the erase and a new install"
  }
  if [[ -n ${GATE_NO_USERNS:-} ]]; then
    sysctl -q -w user.max_user_namespaces=0 || result "BLIND user namespaces could not be turned off"
    say "user namespaces off: user.max_user_namespaces=$(sysctl -n user.max_user_namespaces)"
  fi
  steps=${GATE_STEPS:-}
  if [[ -s $kit/from-channel.sh ]]; then
    before=$(date +%s)
    say "installing the previous release from the package channel by the install guide's line:"
    sed 's/^/  /' "$kit/from-channel.sh"
    bash -e "$kit/from-channel.sh" && start || result "FAIL the channel's release did not install"
    say "installed from the channel: $(rpm -q olivares olivares-selinux 2> /dev/null || dpkg-query -W olivares)"
    mkdir -p "$kit/from"
  fi
  if [[ -d $kit/from ]]; then
    if [[ ! -s $kit/from-channel.sh ]]; then
    before=$(date +%s)
    say "installing the previous release: $(cd "$kit/from" && echo *)"
    install "$kit/from" && start || result "FAIL the previous release did not install"
    fi
    # shellcheck disable=SC2086
    python3 "$walk" ${GATE_FROM_STEPS:-setup folders tools provider session_plain} || result "FAIL a journey failed on the previous release"
    # For the record, not the verdict: what the previous release's policy denied on the same journeys.
    say "denials under the previous release (for the record):"
    "$kit/confinement-denials.sh" --since "$before" 2>&1 | sed 's/^/  before: /' || true
    since=$(date +%s)
    say "upgrading by the guide's repository line to: $(cd "$kit/packages" && echo *)"
    upgrade "$kit/packages" || result "FAIL the upgrade did not install"
    systemctl restart olivares
    start || result "FAIL olivares did not answer after the upgrade"
    policy_check "after the upgrade"
    rm -f /srv/w-plain/made-by-bash.txt /srv/w-plain/made-by-opencode.txt /srv/w-plain/notes.md /srv/w-plain/term.out
    if [[ $family == rpm ]]; then
      homes=$(find /var/lib/olivares/accounts -path '*/profile-homes' -prune -exec ls -dZ {} + 2> /dev/null | head -20 || true)
      say "profile homes the previous release wrote, as labeled after the upgrade: ${homes:-none}"
      labels_check "after the upgrade"
    fi
    # shellcheck disable=SC2086
    python3 "$walk" ${steps:-sessions tool_starts terminal skills backup reload} || result "FAIL a journey failed after the upgrade"
    if [[ $family == rpm ]]; then
      # The policy package relabels the data directory at the end of its own transaction, which hides a label the
      # product's scriptlets leave wrong. Whether the policy moved above depends on the two releases, so the product
      # package alone is installed again here: its scriptlets run as an upgrade's and the policy package does not move.
      products=()
      for f in "$kit"/packages/*.rpm; do [[ ${f##*/} == *selinux* ]] || products+=("$f"); done
      say "installing the product package again, without the policy package: ${products[*]##*/}"
      rpm -U --replacepkgs --nosignature "${products[@]}" || result "FAIL the product package did not install again"
      start || result "FAIL olivares did not answer after the product package was installed again"
      labels_check "after the product package alone"
    fi
    if [[ -n ${GATE_ROLLBACK:-} ]]; then
      # The upgrade guide's systemd rollback: the previous package by the package manager's downgrade; the policy
      # package is not named, so the new policy stays loaded under the previous engine.
      say "rolling back the product package alone: dnf downgrade $(cd "$kit/from" && echo olivares_*.rpm)"
      dnf -y downgrade "$kit"/from/olivares_*.rpm || result "FAIL the product package did not go back"
      say "after the rollback: $(rpm -q olivares olivares-selinux | tr '\n' ' ')"
      systemctl restart olivares || true
      start || { journalctl -u olivares -n 20 --no-pager | sed 's/^/  journal: /'; result "FAIL the previous engine did not answer under the new policy"; }
      python3 "$walk" tool_starts || result "FAIL a tool's session failed on the previous engine under the new policy"
      say "rollback: every installed tool started a session on the previous engine under the new policy"
    fi
  else
    since=$(date +%s)
    say "installing: $(cd "$kit/packages" && echo *)"
    install "$kit/packages" && start || result "FAIL the packages did not install"
    policy_check "after the install"
    # shellcheck disable=SC2086
    # A failed journey still gets its census: the denial is most often why it failed.
    python3 "$walk" $steps || walk_failed=1
  fi
  "$kit/confinement-denials.sh" --self-test || result "BLIND the reader did not see its canary"
  rc=0
  "$kit/confinement-denials.sh" --since "$since" --allow "$kit/confinement-denials.allow" || rc=$?
  # A refusal the policy hides by design (dontaudit) leaves no record, and one such refusal once broke a tool's start
  # with every window clean. So the tools' starts run once more with the dontaudit rules off (semodule -DB, then -B):
  # a start must still succeed, every refusal the rules hide is printed, and one that no row accounts for fails.
  if [[ $family == rpm && $rc -le 1 ]]; then
    hidden_pass || { r=$?; ((r == 3)) && rc=3 || rc=$((rc > 1 ? rc : 1)); }
  fi
  [[ -z ${walk_failed:-} ]] || result "FAIL a journey failed (census above)"
  ((rc != 0)) || erase_check
  case $rc in
    0) result PASS ;;
    1) result "FAIL denials" ;;
    *) result "BLIND the reader could not look (rc $rc)" ;;
  esac
fi

# ---------------------------------------------------------------------------------------------------- on the host
# This script runs git beside a temporary directory: it isolates from the ambient git environment first
# (scripts/lib/git-env.sh; lint:git-env). Here and not above: the guest runs this file alone, without scripts/lib.
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
usage() { sed -n '/^# usage:/,/^# Answers:/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2; }
system='' packages='' from='' walk_extra='' steps='' evidence='' with=() from_steps='' upgrade_names='' route=files rollback='' no_userns=''
while (($#)); do
  case $1 in
    --system) system=${2:-}; shift 2 ;;
    --packages) packages=${2:-}; shift 2 ;;
    --from) from=${2:-}; shift 2 ;;
    --walk) walk_extra=${2:-}; shift 2 ;;
    --steps) steps=${2:-}; shift 2 ;;
    --from-steps) from_steps=${2:-}; shift 2 ;;
    --upgrade-names) upgrade_names=${2:-}; shift 2 ;;
    --route) route=${2:-}; shift 2 ;;
    --rollback) rollback=yes; shift ;;
    --no-userns) no_userns=yes; shift ;;
    --with) [[ -f ${2:-} ]] || usage; with+=("$2"); shift 2 ;;
    --evidence) evidence=${2:-}; shift 2 ;;
    *) usage ;;
  esac
done
declare -A IMG=(
  [almalinux-10]="0c3261d2b2d6ac47b4786bb4f0e96706b885caad760e653aac11276de283f3e3 https://vault.almalinux.org/10.2/cloud/x86_64/images/AlmaLinux-10-GenericCloud-10.2-20261109.0.x86_64.qcow2"
  [debian-12]="bb108e06add4bcab69b0a4d2129d5cdb9024c51a996d9b8c0ff83993e07db3cb https://cloud.debian.org/images/cloud/bookworm/20261217-2695/debian-12-genericcloud-amd64-20261217-2695.qcow2"
  [debian-13]="e2d95cfb631bf38e30017c32653c2536b8d95447d4083040faffd147942ab9e9 https://cloud.debian.org/images/cloud/trixie/20261111-2659/debian-13-genericcloud-amd64-20261111-2659.qcow2"
  [ubuntu-24.04]="04e8f2461a16a44e78a370284471f29616cdd9baf1893df25807b71f985b6c94 https://cloud-images.ubuntu.com/releases/noble/release-20261017/ubuntu-24.04-server-cloudimg-amd64.img"
  [rocky-10]="68eae06d402c8b19e7dca06e85bdc43a3476089afa3ee20d93d0d43cf9871e9e https://dl.rockylinux.org/pub/rocky/10/images/x86_64/Rocky-10-GenericCloud-Base-10.3-20261112.0.x86_64.qcow2"
  [fedora-44]="28680fe5b371a5a82ebf43a31926e086a168e59949d03969c5093e7071f90b7f https://download.fedoraproject.org/pub/fedora/linux/releases/44/Cloud/x86_64/images/Fedora-Cloud-Base-Generic-44-1.7.x86_64.qcow2"
  # openSUSE keeps only its current build: when this URL answers 404, pin the new one from its signed .sha256.
  [opensuse-leap-16]="9a019f9a1204b1eac8c0779dae5e0ee7a697238cfafd1833325e467e60da3e8b https://download.opensuse.org/distribution/leap/16.0/appliances/Leap-16.0-Minimal-VM.x86_64-Cloud-Build18.126.qcow2"
)
[[ -n ${IMG[$system]+set} && -d $packages && $route =~ ^(files|repository)$ ]] || usage
[[ $route == files || $system != opensuse-leap-16 ]] || { echo "confinement-gate: the install guide gives zypper no repository route" >&2; exit 2; }
[[ -z $from || $from == channel || -d $from ]] || usage
[[ -z $walk_extra || -f $walk_extra ]] || usage
[[ -z $rollback || ( -d $from && $system =~ ^(almalinux-10|rocky-10|fedora-44)$ ) ]] ||
  { echo "confinement-gate: --rollback goes back to the packages of --from DIR, with dnf" >&2; exit 2; }
case $system in almalinux-10 | rocky-10 | fedora-44 | opensuse-leap-16) pat='*.rpm' ;; *) pat='*.deb' ;; esac
compgen -G "$packages/$pat" > /dev/null || { echo "confinement-gate: no $pat in $packages" >&2; exit 2; }
[[ -z $from || $from == channel ]] || compgen -G "$from/$pat" > /dev/null || { echo "confinement-gate: no $pat in $from" >&2; exit 2; }

say() { printf 'confinement-gate: %s\n' "$*" >&2; }
blind() { say "COULD NOT LOOK — $*"; exit 3; }
for tool in qemu-system-x86_64 qemu-img curl python3; do command -v "$tool" > /dev/null || blind "no $tool"; done
[[ -r /dev/kvm && -w /dev/kvm ]] || blind "no usable /dev/kvm"

work=$(mktemp -d "${TMPDIR:-/tmp}/confinement-gate.XXXXXX")
pids=()
cleanup() {
  local p
  for p in "${pids[@]}"; do kill "$p" 2> /dev/null || true; done
  wait 2> /dev/null || true
  if [[ -n $evidence ]]; then
    mkdir -p "$evidence"
    cp -f "$work"/{result.log,console.log,double.log} "$evidence/" 2> /dev/null || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT

read -r sum url <<< "${IMG[$system]}"
cache=${OLV_GATE_CACHE:-$HOME/.cache/olivares-confinement-gate}
mkdir -p "$cache"
image=$cache/$sum.qcow2
if [[ ! -s $image || $(sha256sum < "$image" | cut -d' ' -f1) != "$sum" ]]; then
  curl -fsSL --retry 3 -o "$image.part" "$url" || blind "the $system image could not be fetched"
  [[ $(sha256sum < "$image.part" | cut -d' ' -f1) == "$sum" ]] || { rm -f "$image.part"; blind "the $system image differs from its pinned digest"; }
  mv "$image.part" "$image"
fi

free_port() {
  local p
  # Stay clear of SELinux service-labeled TCP ports in 20000-29999 (mountd/nfs 20048-20049,
  # syslogd 20514, syncthing 22000, gluster 24007-24027, pulp 24816-24817, cobbler 25151,
  # rabbitmq 25672, redis 26379, mongod 27017-27019/28017-28019).
  for p in $(shuf -i 22001-23999 -n 200); do (exec 3<> "/dev/tcp/127.0.0.1/$p") 2> /dev/null || { echo "$p"; return; }; done
  blind "no free port"
}

# The model double, on loopback only; the guest reaches the host's loopback as 10.0.2.2 (QEMU user networking).
double_port=$(free_port)
python3 -I "$HERE/speed/model-double.py" "$double_port" "$work/double.log" 127.0.0.1 &
pids+=($!)

# The kit the guest fetches, and its cloud-init seed, from one loopback HTTP server.
www=$work/www
mkdir -p "$www/kit/packages" "$www/seed"
cp "$HERE/confinement-denials.sh" "$HERE/confinement-denials.allow" "$HERE/confinement-gate/walk.py" \
  "$HERE/confinement-gate/hidden.py" "$HERE/confinement-gate/denials.tsv" "$www/kit/"
[[ -z $walk_extra ]] || cp "$walk_extra" "$www/kit/walk-extra.py"
for f in "${with[@]}"; do cp "$f" "$www/kit/"; done
cp "$0" "$www/kit/gate.sh"
# shellcheck disable=SC2086
cp $packages/$pat "$www/kit/packages/"
if [[ $from == channel ]]; then
  # The install guide's own repository line for this family, as root (no sudo) and without its start, which the
  # guest does itself and checks.
  case $pat in '*.rpm') key='packages.olivares.ai/olivares.repo' ;; *) key='packages.olivares.ai/olivares.sources' ;; esac
  line=$(grep -m 1 -F "$key" "$HERE/../INSTALL.md" | grep -F 'install -y olivares') || { echo "confinement-gate: INSTALL.md has no repository line for $system" >&2; exit 2; }
  line=${line//sudo /}
  printf '%s\n' "${line% && systemctl enable --now olivares}" > "$www/kit/from-channel.sh"
elif [[ -n $from ]]; then
  mkdir -p "$www/kit/from"
  # shellcheck disable=SC2086
  cp $from/$pat "$www/kit/from/"
fi
printf 'OLV_DOUBLE=%q\nGATE_STEPS=%q\nGATE_FROM_STEPS=%q\nGATE_UPGRADE_NAMES=%q\nGATE_ROUTE=%q\nGATE_ROLLBACK=%q\nGATE_NO_USERNS=%q\n' \
  "http://10.0.2.2:$double_port" "$steps" "$from_steps" "$upgrade_names" "$route" "$rollback" "$no_userns" > "$www/kit/gate.env"
(cd "$www/kit" && find . -type f ! -name MANIFEST -printf '%P\n' | sort > MANIFEST)
www_port=$(free_port)
python3 -I -m http.server --bind 127.0.0.1 --directory "$www" "$www_port" > "$work/www.log" 2>&1 &
pids+=($!)
kit_url=http://10.0.2.2:$www_port
printf 'instance-id: confinement-gate-%s\nlocal-hostname: confinement-gate\n' "$$" > "$www/seed/meta-data"
cat > "$www/seed/user-data" << EOF
#cloud-config
runcmd:
  - [bash, -c, 'curl -fsS --retry 10 -o /root/gate.sh $kit_url/kit/gate.sh && bash /root/gate.sh guest $kit_url; sync; systemctl poweroff']
EOF
echo -n > "$www/seed/vendor-data"

qemu-img create -q -f qcow2 -F qcow2 -b "$image" "$work/guest.qcow2" 20G
mem=${OLV_GATE_MEM:-4096}
run=()
if [[ -n ${OLV_GATE_DOOR:-} ]]; then
  deadline=$(($(date +%s) + 60 * ${OLV_GATE_DOOR_MINUTES:-60}))
  # shellcheck disable=SC2086
  until answer=$($OLV_GATE_DOOR "$mem" 2>&1); do
    say "admission: $answer"
    (($(date +%s) < deadline)) || blind "the host's admission did not admit a $mem MiB guest in ${OLV_GATE_DOOR_MINUTES:-60} minutes"
    sleep 120
  done
  say "admission: $answer"
fi
# shellcheck disable=SC2206
[[ -z ${OLV_GATE_WRAP:-} ]] || run=($OLV_GATE_WRAP)
say "booting $system; packages: $(cd "$packages" && echo $pat)${from:+; from: $(cd "$from" && echo $pat)}"
t0=$(date +%s)
qemu_rc=0
# The guest's peak resident memory, sampled from its process while it runs.
(peak=0; while sleep 5; do
   pid=$(pgrep -f -- "file=$work/guest.qcow2" | while read -r p; do
     [[ $(cat "/proc/$p/comm" 2> /dev/null) == qemu-system* ]] && echo "$p"; done | head -n 1)
   [[ -n $pid ]] || continue
   hwm=$(awk '/^VmHWM:/{print int($2/1024)}' "/proc/$pid/status" 2> /dev/null) || continue
   ((hwm > peak)) && { peak=$hwm; echo "$peak" > "$work/peak-mib"; }
 done) &
pids+=($!)
# Debian 12 ships cloud-init 22.4, which only fetches an HTTP seed with ds=nocloud-net.
seed_ds=nocloud
[[ $system == debian-12 ]] && seed_ds=nocloud-net
"${run[@]}" timeout -k 30s "${OLV_GATE_MINUTES:-60}m" qemu-system-x86_64 -machine q35,accel=kvm -cpu host \
  -m "$mem" -smp "${OLV_GATE_CPUS:-2}" -display none -monitor none -no-reboot \
  -serial "file:$work/console.log" -serial "file:$work/result.log" \
  -drive "if=virtio,format=qcow2,file=$work/guest.qcow2" \
  -smbios "type=1,serial=ds=$seed_ds;s=$kit_url/seed/" \
  -nic user,model=virtio-net-pci || qemu_rc=$?
tr -d '\000\r' < "$work/result.log" | sed 's/^/[guest] /' >&2
line=$(tr -d '\000\r' < "$work/result.log" | grep -a '^[0-9:]* GUEST-RESULT ' | tail -n 1 || true)
say "guest ran $(($(date +%s) - t0)) s (qemu rc $qemu_rc); its peak resident memory: $(cat "$work/peak-mib" 2> /dev/null || echo unknown) MiB of $mem configured"
case $line in
  *"GUEST-RESULT PASS") say "PASS: the journeys were walked and no denial was logged"; exit 0 ;;
  *"GUEST-RESULT FAIL"*)
    say "the last commands' output the tools sent the model double:"
    python3 -I -c 'import json, sys
for l in open(sys.argv[1], encoding="utf-8").readlines()[-60:]:
    e = json.loads(l)
    if e.get("result"):
        print("  " + e.get("prompt", "")[:120].replace("\n", " ") + " -> " + e["result"].replace("\n", " | ")[:600])' \
      "$work/double.log" 2> /dev/null | tail -n 12 >&2 || true
    say "FAIL: ${line#*GUEST-RESULT FAIL }"; exit 1 ;;
  *"GUEST-RESULT BLIND"*) blind "${line#*GUEST-RESULT BLIND }" ;;
  *)
    tr -d '\000\r' < "$work/console.log" | tail -n 40 >&2
    blind "the guest gave no result"
    ;;
esac
