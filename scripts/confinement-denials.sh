#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# confinement-denials.sh: the one reader of confinement denials (SELinux and AppArmor) for every
# gate and harness. Run it as root on the machine under test, either in place or over ssh:
#
#   ssh HOST 'sudo bash -s -- --since EPOCH' < scripts/confinement-denials.sh
#
# It reads an explicit window [--since EPOCH, now] from the logs themselves:
#   SELinux   AVC, USER_AVC and SELINUX_ERR records, with `ausearch --input-logs` when auditd runs
#             (ausearch reads standard input when that is a pipe, which is how an ssh or `bash -s`
#             reader went blind; every reader here has standard input closed), otherwise the journal;
#   AppArmor  every `apparmor="DENIED"` record, from auditd the same way or from the journal.
# A zero is trusted only from a reader that has just proven it can see: before it reads, it
# provokes one harmless denial of its own (the canary) and fails as "could not look" when the
# window does not show it. The canary's own records are then left out of the census.
#
# The census fails on every remaining record that no line of the allow-list matches. The
# allow-list (default: confinement-denials.allow next to this script) holds one extended regular
# expression and its reason per line, separated by a tab; it is empty at delivery.
#
# usage: confinement-denials.sh --since EPOCH [--allow FILE] [--canary-domain TYPE]
#        confinement-denials.sh --self-test
#        confinement-denials.sh --records FILE --mac selinux|apparmor [--allow FILE]
#            (tests only: census of saved records, no canary, no system read)
#   exit 0  the reader saw its canary and the window holds no other denial
#   exit 1  denials: each is printed, one record per line
#   2       usage
#   3       could not look: no confinement enforcing, no reader, a mode change in the window, or a
#           canary the reader did not see. A gate that could not look holds, exactly like a red one.
set -uo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || true)
since="" allow="" records="" mac="" self_test=0
canary_domain="olivares_cmd_t"
if [[ -n "$here" && -f "$here/confinement-denials.allow" ]]; then allow="$here/confinement-denials.allow"; fi

usage() { printf 'usage: %s --since EPOCH [--allow FILE] [--canary-domain TYPE] | --self-test\n' "${0##*/}" >&2; exit 2; }
cannot() { printf 'could not look: %s\n' "$*" >&2; exit 3; }

while (($#)); do
  case "$1" in
    --since) since=${2:-}; shift 2 || usage ;;
    --allow) allow=${2:-}; shift 2 || usage ;;
    --canary-domain) canary_domain=${2:-}; shift 2 || usage ;;
    --records) records=${2:-}; shift 2 || usage ;;
    --mac) mac=${2:-}; shift 2 || usage ;;
    --self-test) self_test=1; shift ;;
    *) usage ;;
  esac
done

# The census of saved records: drop the canary's lines and the allow-listed ones, print the rest.
census() { # $1 records file, $2 canary marker (may be empty)
  local line pattern reason allowed
  local -a patterns=()
  if [[ -n "$allow" ]]; then
    [[ -r "$allow" ]] || cannot "allow-list $allow is not readable"
    while IFS=$'\t' read -r pattern reason || [[ -n "$pattern" ]]; do
      [[ -z "$pattern" || "$pattern" == \#* ]] && continue
      [[ -n "${reason// /}" ]] || { printf 'allow-list line without a reason: %s\n' "$pattern" >&2; exit 2; }
      patterns+=("$pattern")
    done <"$allow"
  fi
  local found=0
  while IFS= read -r line; do
    # This run's canary, and an earlier run's in the same window, are the reader's own records.
    [[ -n "$2" && "$line" == *"$2"* ]] && continue
    [[ "$line" =~ (name|profile|path)=\"(/root/)?olv-canary-[0-9]+-[0-9]+-[0-9]+\" ]] && continue
    # A self-test's planted denial is the reader's own record too, outside the self-test that checks it is reported.
    ((${keep_planted:-0})) || [[ ! "$line" =~ (name|profile|path)=\"([^\"]*/)?olv-planted-[0-9]+-[0-9]+\" ]] || continue
    allowed=0
    for pattern in "${patterns[@]+"${patterns[@]}"}"; do
      if [[ "$line" =~ $pattern ]]; then allowed=1; break; fi
    done
    ((allowed)) && continue
    printf '%s\n' "$line"
    found=1
  done < <(denial_lines <"$1")
  return "$found"
}

denial_lines() {
  case "$mac" in
    # AVC and USER_AVC denials (an AVC "granted" is an auditallow, a USER_AVC without "denied" is a
    # policy load or a mode notice), and every SELINUX_ERR (type 1401 when the kernel prints it).
    selinux) grep -E 'avc:[[:space:]]+denied|type=(SELINUX_ERR|1401)[[:space:]]' ;;
    apparmor) grep -F 'apparmor="DENIED"' ;;
  esac
}

if [[ -n "$records" ]]; then
  [[ "$mac" == selinux || "$mac" == apparmor ]] || usage
  [[ -r "$records" ]] || cannot "records file $records is not readable"
  census "$records" ""
  exit $?
fi

if [[ -z "$since" && "$self_test" == 0 ]]; then usage; fi
[[ -z "$since" || "$since" =~ ^[0-9]+$ ]] || usage
[[ "$(id -u)" == 0 ]] || cannot "the reader needs root"
work=$(mktemp -d) || cannot "no temporary directory"
trap 'rm -rf "$work"' EXIT

# Which confinement runs, and that it enforces.
if command -v getenforce >/dev/null 2>&1 && [[ "$(getenforce 2>/dev/null)" != Disabled ]]; then
  mac=selinux
  [[ "$(getenforce)" == Enforcing ]] || cannot "SELinux is $(getenforce), not Enforcing"
elif [[ "$(cat /sys/module/apparmor/parameters/enabled 2>/dev/null)" == Y ]]; then
  mac=apparmor
  command -v apparmor_parser >/dev/null 2>&1 || cannot "AppArmor is enabled but apparmor_parser is missing"
else
  cannot "neither SELinux nor AppArmor is enabled"
fi

auditd=0
if systemctl is-active --quiet auditd 2>/dev/null && command -v ausearch >/dev/null 2>&1; then auditd=1; fi

# read_window EPOCH: every record of the window, standard input closed for every reader.
read_window() {
  local e=$1
  if ((auditd)); then
    local d t
    d=$(LC_ALL=C date -d "@$e" +%x) && t=$(LC_ALL=C date -d "@$e" +%T) || return 1
    # ausearch exits 1 on "<no matches>"; any other failure is an error.
    LC_ALL=C ausearch --input-logs --raw -ts "$d" "$t" </dev/null 2>"$work/ausearch.err"
    local rc=$?
    if ((rc > 1)) || { ((rc == 1)) && ! grep -q '<no matches>' "$work/ausearch.err"; }; then
      cat "$work/ausearch.err" >&2
      return 1
    fi
  fi
  # Without auditd the kernel's records reach the journal; with it, AppArmor's userspace (D-Bus)
  # records may still reach the journal only.
  if ! ((auditd)) || [[ "$mac" == apparmor ]]; then
    command -v journalctl >/dev/null 2>&1 || return 1
    journalctl --since "@$e" --no-pager -q -o short-unix </dev/null || return 1
  fi
}

nonce="olv-canary-$(date +%s)-$$-$RANDOM" keep_planted=0
canary_selinux() { # provoke one denial whose record names the nonce, from any caller's domain
  # A program in root's home, named by the nonce, run in the canary's domain: a caller that may not enter that domain
  # (cloud-init's, systemd's) is refused the transition, any other the entrypoint (no domain enters from root's home
  # type), and either record names the program's path.
  local f="/root/$nonce" rc=0
  cp /usr/bin/true "$f" && chmod 0700 "$f" && restorecon "$f" 2>/dev/null
  runcon "system_u:system_r:${canary_domain}:s0" "$f" </dev/null >/dev/null 2>"$work/canary.err" || rc=$?
  canary_said="ran from $(id -Z 2>/dev/null), runcon rc $rc: $(tr '\n' ' ' <"$work/canary.err" | cut -c1-200)"
  rm -f "$f"
}
canary_apparmor() { # a profile of the canary's own, which may not read the file it is asked to
  local f="$work/$nonce" p="$work/$nonce.profile"
  : >"$f"
  printf 'abi <abi/3.0>,\ninclude <tunables/global>\nprofile %s {\n  include <abstractions/base>\n  /usr/bin/cat mr,\n}\n' "$nonce" >"$p"
  apparmor_parser -r -W "$p" </dev/null >/dev/null 2>&1 || cannot "the canary profile did not load"
  sh -c 'printf "exec %s" "$1" >/proc/self/attr/apparmor/exec 2>/dev/null || printf "exec %s" "$1" >/proc/self/attr/exec; exec /usr/bin/cat "$2"' \
    canary "$nonce" "$f" </dev/null >/dev/null 2>&1
  apparmor_parser -R "$p" </dev/null >/dev/null 2>&1
  rm -f "$f" "$p"
}

# look EPOCH: the canary, the read, the proof the reader saw it; leaves the window in $work/records.
look() {
  local e=$1
  if [[ "$mac" == selinux ]]; then canary_selinux; else canary_apparmor; fi
  local _
  for _ in $(seq 1 30); do # auditd writes asynchronously, and late under a flood of records
    read_window "$e" >"$work/records" || cannot "the log reader failed"
    if denial_lines <"$work/records" | grep -qF "$nonce"; then break; fi
    sleep 1
  done
  if ! denial_lines <"$work/records" | grep -qF "$nonce"; then
    # Say what the canary met: the reader's own context and the last denials of the window.
    printf 'canary: %s\nthe window holds %s denial line(s); the last:\n' "${canary_said:-}" \
      "$(denial_lines <"$work/records" | wc -l)" >&2
    denial_lines <"$work/records" | tail -n 3 | cut -c1-400 >&2
    cannot "the reader did not report its own canary denial ($mac, auditd=$auditd)"
  fi
  if [[ "$mac" == selinux ]] && grep -E 'type=MAC_STATUS' "$work/records" | grep -q 'enforcing=0'; then
    cannot "SELinux left enforcing during the window"
  fi
}

if ((self_test)); then
  # A denial planted after the canary must come out of the census; a clean reader must not invent one.
  start=$(($(date +%s) - 1))
  planted="olv-planted-$(date +%s)-$$"
  nonce_saved=$nonce keep_planted=1
  nonce=$planted
  if [[ "$mac" == selinux ]]; then canary_selinux; else canary_apparmor; fi
  nonce=$nonce_saved
  look "$start"
  out=$(census "$work/records" "$nonce"); rc=$?
  if ((rc != 1)) || ! grep -qF "$planted" <<<"$out"; then
    printf 'self-test failed: the planted denial %s was not reported (rc %s)\n' "$planted" "$rc" >&2
    exit 1
  fi
  printf 'self-test passed: %s reader (auditd=%s) saw its canary and reported the planted denial\n' "$mac" "$auditd"
  exit 0
fi

look "$since"
# Whether the policy's dontaudit rules were in force when this reader ran (semodule -DB turns them off and leaves
# this file in the policy store): with them on, a refusal the policy hides by design leaves no record to read.
dontaudit=on
if [[ $mac == selinux ]]; then
  type=$(awk -F= '$1 == "SELINUXTYPE" {print $2}' /etc/selinux/config 2>/dev/null)
  [[ -e /var/lib/selinux/${type:-targeted}/active/disable_dontaudit ]] && dontaudit=off
else
  dontaudit=n/a
fi
census "$work/records" "$nonce"
rc=$?
if ((rc == 0)); then
  printf 'no denial since %s (%s, auditd=%s, dontaudit rules %s; the canary was seen)\n' "$since" "$mac" "$auditd" "$dontaudit" >&2
else
  printf 'denials since %s (%s, auditd=%s, dontaudit rules %s)\n' "$since" "$mac" "$auditd" "$dontaudit" >&2
fi
exit "$rc"
