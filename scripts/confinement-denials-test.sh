#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# The census of scripts/confinement-denials.sh on saved records, with no system to read: which lines are denials, that
# the canary's own records are left out, that the allow-list needs a reason and matches, and that a clean window is 0.
# The reader's live half (the canary it must see, an enforcing check, the logs) runs on the enforcing guests of the
# installed-confinement gate (scripts/confinement-gate.sh); its own --self-test plants a denial there.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
reader=$here/confinement-denials.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail=0
check() { # name, expected rc, records file, mac, [allow file], [expected output fragment]
  local name=$1 want=$2 records=$3 mac=$4 allow=${5:-} frag=${6:-} out rc
  if [[ -n $allow ]]; then out=$(bash "$reader" --records "$records" --mac "$mac" --allow "$allow" 2>&1); rc=$?
  else out=$(bash "$reader" --records "$records" --mac "$mac" --allow /dev/null 2>&1); rc=$?; fi
  if [[ $rc != "$want" ]] || { [[ -n $frag ]] && ! grep -qF -- "$frag" <<<"$out"; }; then
    printf 'FAIL %s: rc %s (want %s)\n%s\n' "$name" "$rc" "$want" "$out" >&2
    fail=1
  else
    printf 'ok   %s\n' "$name"
  fi
}

cat >"$work/selinux.log" <<'EOF'
type=SYSCALL msg=audit(1796937692.210:1520): arch=c000003e syscall=257 success=no exit=-13 comm="cat"
type=AVC msg=audit(1796937692.210:1521): avc:  denied  { read } for  pid=6068 comm="cat" name="olv-canary-1796937692-6042-926" dev="vda4" ino=1 scontext=system_u:system_r:olivares_cmd_t:s0 tcontext=unconfined_u:object_r:admin_home_t:s0 tclass=file permissive=0
type=USER_AVC msg=audit(1796937692.300:1522): pid=1 uid=0 auid=4294967295 ses=4294967295 subj=system_u:system_r:init_t:s0 msg='avc:  received policyload notice (seqno=3)  exe="/usr/lib/systemd/systemd" sauid=0 hostname=? addr=? terminal=?'
type=AVC msg=audit(1796937692.400:1523): avc:  granted  { setsecparam } for  pid=1 comm="systemd" scontext=system_u:system_r:init_t:s0 tcontext=system_u:object_r:security_t:s0 tclass=security
type=MAC_STATUS msg=audit(1796937692.500:1524): enforcing=1 old_enforcing=1 auid=0 ses=1 enabled=1 old-enabled=1 lsm=selinux res=1
EOF
check "a window with only the canary, a policy load and an auditallow is clean" 0 "$work/selinux.log" selinux

cp "$work/selinux.log" "$work/transition.log"
cat >>"$work/transition.log" <<'EOF'
type=AVC msg=audit(1796951875.407:402): avc:  denied  { transition } for  pid=5775 comm="runcon" path="/root/olv-canary-1796951875-5770-31" dev="vda4" ino=3 scontext=system_u:system_r:cloud_init_t:s0 tcontext=system_u:system_r:olivares_cmd_t:s0 tclass=process permissive=0
EOF
check "a canary refused its transition (named by path) is the reader's own record" 0 "$work/transition.log" selinux

cp "$work/selinux.log" "$work/planted.log"
cat >>"$work/planted.log" <<'EOF'
type=AVC msg=audit(1796952085.976:123): avc:  denied  { read } for  pid=2536 comm="cat" name="olv-planted-1796952085-2523" dev="vda4" ino=4 scontext=system_u:system_r:olivares_cmd_t:s0 tcontext=unconfined_u:object_r:admin_home_t:s0 tclass=file permissive=0
EOF
check "an earlier self-test's planted denial is the reader's own record" 0 "$work/planted.log" selinux

cp "$work/selinux.log" "$work/denied.log"
cat >>"$work/denied.log" <<'EOF'
type=AVC msg=audit(1796937700.000:1600): avc:  denied  { search } for  pid=7 comm="bash" name="session-skill-homes" dev="vda4" ino=2 scontext=system_u:system_r:olivares_cmd_t:s0 tcontext=system_u:object_r:olivares_skill_home_t:s0 tclass=dir permissive=0
EOF
check "a kernel AVC denial fails the census" 1 "$work/denied.log" selinux "" 'name="session-skill-homes"'

cat >"$work/user.log" <<'EOF'
type=USER_AVC msg=audit(1796937701.000:1700): pid=1 uid=0 auid=4294967295 ses=4294967295 subj=system_u:system_r:init_t:s0 msg='avc:  denied  { start } for auid=n/a uid=0 gid=0 path="/usr/lib/systemd/system/x.service" cmdline="" scontext=system_u:system_r:olivares_t:s0 tcontext=system_u:object_r:systemd_unit_file_t:s0 tclass=service permissive=0'
EOF
check "a USER_AVC denial fails the census" 1 "$work/user.log" selinux "" 'tclass=service'

cat >"$work/err.log" <<'EOF'
type=SELINUX_ERR msg=audit(1796937702.000:1800): op=security_compute_sid invalid_context="system_u:system_r:olivares_tool_t:s0" scontext=system_u:system_r:olivares_t:s0 tcontext=system_u:object_r:bin_t:s0 tclass=process
Dec 10 21:00:00 host kernel: audit: type=1401 audit(1796937702.100:1801): op=security_bounded_transition seresult=denied oldcontext=system_u:system_r:olivares_t:s0 newcontext=system_u:system_r:olivares_tool_t:s0
EOF
check "SELINUX_ERR from auditd and from the kernel's own line fail the census" 1 "$work/err.log" selinux "" 'security_bounded_transition'

cat >"$work/journal.log" <<'EOF'
1796937703.000000 host kernel: audit: type=1400 audit(1796937703.000:1900): avc:  denied  { watch } for  pid=9 comm="opencode" path="/" dev="vda4" ino=128 scontext=system_u:system_r:olivares_tool_t:s0 tcontext=system_u:object_r:root_t:s0 tclass=dir permissive=0
EOF
check "a denial printed by the kernel to the journal fails the census" 1 "$work/journal.log" selinux "" 'comm="opencode"'

printf '# comment\nname="session-skill-homes"\tthe test reason\n' >"$work/allow"
check "an allow-list line with its reason leaves that denial out" 0 "$work/denied.log" selinux "$work/allow"
printf 'name="session-skill-homes"\n' >"$work/allow-noreason"
check "an allow-list line without a reason is refused" 2 "$work/denied.log" selinux "$work/allow-noreason"

cat >"$work/apparmor.log" <<'EOF'
1796937704.000000 host kernel: audit: type=1400 audit(1796937704.000:10): apparmor="DENIED" operation="open" class="file" profile="olv-canary-1796937704-77-12" name="/tmp/tmp.x/olv-canary-1796937704-77-12" pid=1 comm="cat" requested_mask="r" denied_mask="r" fsuid=0 ouid=0
1796937704.100000 host kernel: audit: type=1400 audit(1796937704.100:11): apparmor="STATUS" operation="profile_load" profile="unconfined" name="olivares" pid=2 comm="apparmor_parser"
1796937704.200000 host kernel: audit: type=1400 audit(1796937704.200:12): apparmor="ALLOWED" operation="open" profile="x" name="/etc/x" pid=3 comm="y"
EOF
check "an AppArmor window with only the canary, a profile load and a complain-mode record is clean" 0 "$work/apparmor.log" apparmor
cat >>"$work/apparmor.log" <<'EOF'
1796937705.000000 host kernel: audit: type=1400 audit(1796937705.000:13): apparmor="DENIED" operation="open" class="file" profile="olivares" name="/etc/shadow" pid=4 comm="olivares" requested_mask="r" denied_mask="r" fsuid=999 ouid=0
EOF
check "an AppArmor denial fails the census" 1 "$work/apparmor.log" apparmor "" 'name="/etc/shadow"'

check "a records file that cannot be read cannot be looked at" 3 "$work/missing.log" selinux
[[ $(bash "$reader" 2>/dev/null; echo $?) == 2 ]] && echo "ok   no window is a usage error" || { echo "FAIL no window is a usage error" >&2; fail=1; }

allow_lines=$(grep -cvE '^[[:space:]]*(#|$)' "$here/confinement-denials.allow" || true)
if [[ $allow_lines != 0 ]]; then
  printf 'FAIL the delivered allow-list holds %s lines; each needs its own decision\n' "$allow_lines" >&2
  fail=1
else
  echo "ok   the delivered allow-list is empty"
fi
exit "$fail"
