#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# KVM guest matrix for the non-root systemd user-service route (`--user --start`).
#
# Modes:
#   --mode extent   Measure published https://olivares.ai/olivares/install.sh as an
#                   unprivileged user on each requested system (exit code, service state,
#                   /readyz, and on Ubuntu 24.04/26.04 the expected AppArmor refusal).
#   --mode verify   Build/stage a candidate archive from the current checkout (or use
#                   --archive-dir DIR) and verify on each requested system:
#                     - Ubuntu 24.04/26.04: AppArmor userns refusal by design
#                     - Other systems:
#                         1. Fresh candidate `--user --start` -> exit 0, active, /readyz 200,
#                            no root-only directives in the rendered unit, and a
#                            pseudoterminal opens in the service's mount namespace
#                         2. Upgrade from published 1.0.5 `--user --start` (including a
#                            failed/never-started 1.0.5 unit on Debian 12) -> exit 0,
#                            unit upgraded, active (restarted if previously active),
#                            /readyz 200, idempotent rerun keeps PID unchanged.
#
# Usage:
#   scripts/test-user-service-guests.sh --mode extent|verify [--archive-dir DIR] [system ...]
#
# Default systems: debian-12 debian-13 ubuntu-24.04 ubuntu-26.04 almalinux-10 rocky-10 fedora-44 fedora-45
set -euo pipefail

HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -- "$HERE/.." && pwd)"

mode=""
archive_dir=""
systems=()
while [ "$#" -gt 0 ]; do
  case "$1" in
    --mode) mode="${2:-}"; shift 2 ;;
    --archive-dir) archive_dir="${2:-}"; shift 2 ;;
    -h|--help)
      sed -n '2,25p' "$0"
      exit 0
      ;;
    -*) echo "unknown option: $1" >&2; exit 2 ;;
    *) systems+=("$1"); shift ;;
  esac
done

case "$mode" in
  extent|verify) ;;
  *) echo "usage: $0 --mode extent|verify [--archive-dir DIR] [system ...]" >&2; exit 2 ;;
esac

if [ "${#systems[@]}" -eq 0 ]; then
  systems=(debian-12 debian-13 ubuntu-24.04 ubuntu-26.04 almalinux-10 rocky-10 fedora-44 fedora-45)
fi

declare -A IMG=(
  [debian-12]="bb108e06add4bcab69b0a4d2129d5cdb9024c51a996d9b8c0ff83993e07db3cb https://cloud.debian.org/images/cloud/bookworm/20261217-2695/debian-12-genericcloud-amd64-20261217-2695.qcow2"
  [debian-13]="e2d95cfb631bf38e30017c32653c2536b8d95447d4083040faffd147942ab9e9 https://cloud.debian.org/images/cloud/trixie/20261111-2659/debian-13-genericcloud-amd64-20261111-2659.qcow2"
  [ubuntu-24.04]="04e8f2461a16a44e78a370284471f29616cdd9baf1893df25807b71f985b6c94 https://cloud-images.ubuntu.com/releases/noble/release-20261017/ubuntu-24.04-server-cloudimg-amd64.img"
  [ubuntu-26.04]="3deac6366b7ab3a2f0c60e96292362ec707ea245c8a5d3cbdff02f5afaa6f1c0 https://cloud-images.ubuntu.com/releases/26.04/release-20261212/ubuntu-26.04-server-cloudimg-amd64.img"
  [almalinux-10]="0c3261d2b2d6ac47b4786bb4f0e96706b885caad760e653aac11276de283f3e3 https://vault.almalinux.org/10.2/cloud/x86_64/images/AlmaLinux-10-GenericCloud-10.2-20261109.0.x86_64.qcow2"
  [rocky-10]="68eae06d402c8b19e7dca06e85bdc43a3476089afa3ee20d93d0d43cf9871e9e https://dl.rockylinux.org/pub/rocky/10/images/x86_64/Rocky-10-GenericCloud-Base-10.3-20261112.0.x86_64.qcow2"
  [fedora-44]="28680fe5b371a5a82ebf43a31926e086a168e59949d03969c5093e7071f90b7f https://download.fedoraproject.org/pub/fedora/linux/releases/44/Cloud/x86_64/images/Fedora-Cloud-Base-Generic-44-1.7.x86_64.qcow2"
  [fedora-45]="50bdc5e70f6a24f540932d15411c1c6ae9fcfa40fb990d876d83c5cc823b2ad0 https://download.fedoraproject.org/pub/fedora/linux/releases/45/Cloud/x86_64/images/Fedora-Cloud-Base-Generic-45-1.4.x86_64.qcow2"
)

for sys in "${systems[@]}"; do
  [ -n "${IMG[$sys]+set}" ] || { echo "unknown system: $sys" >&2; exit 2; }
done

for tool in qemu-system-x86_64 qemu-img curl python3 ss; do
  command -v "$tool" >/dev/null || { echo "COULD NOT LOOK — missing $tool" >&2; exit 3; }
done
[ -r /dev/kvm ] && [ -w /dev/kvm ] || { echo "COULD NOT LOOK — no usable /dev/kvm" >&2; exit 3; }

CACHE="${OLV_GATE_CACHE:-$HOME/.cache/olivares-confinement-gate}"
mkdir -p "$CACHE"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/olv-user-svc-guests.XXXXXX")"
HTTP_PID=""
cleanup() {
  [ -n "$HTTP_PID" ] && kill "$HTTP_PID" 2>/dev/null || true
  rm -rf "$WORK"
}
trap cleanup EXIT

WWW="$WORK/www"
mkdir -p "$WWW/pkgs"

if [ "$mode" = verify ]; then
  [ -n "$archive_dir" ] || { echo "--archive-dir is required for --mode verify (directory holding fixture/ and olivares-install-1.0.6.sh)" >&2; exit 2; }
  mkdir -p "$WWW/olivaresai/olivares/releases/download/1.0.6"
  # Rebuild the candidate tarball's scripts/ and packaging/service/ from the current worktree
  # while reusing the compiled olivares binary from $archive_dir/fixture/olivares_1.0.6_linux_amd64.tar.gz.
  STAGE="$WORK/stage"
  mkdir -p "$STAGE/scripts" "$STAGE/packaging"
  tar -xzf "$archive_dir/fixture/olivares_1.0.6_linux_amd64.tar.gz" -C "$STAGE" olivares
  cp "$ROOT/scripts/install-service.sh" "$STAGE/scripts/"
  cp -r "$ROOT/packaging/service" "$STAGE/packaging/"
  tar -C "$STAGE" -czf "$WWW/olivaresai/olivares/releases/download/1.0.6/olivares_1.0.6_linux_amd64.tar.gz" \
    olivares scripts/install-service.sh packaging/service
  digest="$(sha256sum "$WWW/olivaresai/olivares/releases/download/1.0.6/olivares_1.0.6_linux_amd64.tar.gz" | awk '{print $1}')"
  printf '%s  %s\n' "$digest" olivares_1.0.6_linux_amd64.tar.gz > "$WWW/olivaresai/olivares/releases/download/1.0.6/checksums.txt"
  printf 'candidate-sig\n' > "$WWW/olivaresai/olivares/releases/download/1.0.6/checksums.txt.sig"
  printf 'candidate-pem\n' > "$WWW/olivaresai/olivares/releases/download/1.0.6/checksums.txt.pem"
  bash "$ROOT/scripts/render-release-installer.sh" 1.0.6 "$WWW/pkgs/olivares-install-1.0.6.sh"
  chmod +x "$WWW/pkgs/olivares-install-1.0.6.sh"
fi

# Cache cosign once on the host so guests do not hit GitHub rate limits.
COSIGN_CACHE="$CACHE/cosign-v2.6.4-linux-amd64"
if [ ! -s "$COSIGN_CACHE" ]; then
  curl -fsSL --retry 3 "https://github.com/sigstore/cosign/releases/download/v2.6.4/cosign-linux-amd64" -o "$COSIGN_CACHE.part"
  mv "$COSIGN_CACHE.part" "$COSIGN_CACHE"
fi
cp "$COSIGN_CACHE" "$WWW/pkgs/cosign"
chmod 0755 "$WWW/pkgs/cosign"

cat > "$WWW/pkgs/guest-extent.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
KIT_URL="$1"
SYS_NAME="$2"
exec > /dev/ttyS1 2>&1

echo "EXTENT_HOST: sys=$SYS_NAME | $(grep PRETTY_NAME /etc/os-release || true) | kernel=$(uname -r) | systemd=$(systemctl --version | head -1)"
curl -fsSL "$KIT_URL/pkgs/cosign" -o /usr/local/bin/cosign
chmod 0755 /usr/local/bin/cosign

useradd -m -s /bin/bash olvuser
loginctl enable-linger olvuser || true
OLVUID=$(id -u olvuser)
systemctl start "user@${OLVUID}.service" || true
for _ in $(seq 1 30); do
  [ -S "/run/user/${OLVUID}/bus" ] && break
  sleep 1
done

USER_ENV="XDG_RUNTIME_DIR=/run/user/${OLVUID} DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/${OLVUID}/bus"

if [[ "$SYS_NAME" == ubuntu-* ]]; then
  echo "--- [$SYS_NAME] Running documented non-root command: curl -fsSL https://olivares.ai/olivares/install.sh | sh ---"
  PLAIN_RC=0
  su - olvuser -c "$USER_ENV sh -c 'curl -fsSL https://olivares.ai/olivares/install.sh | sh'" > /tmp/plain.out 2>&1 || PLAIN_RC=$?
  echo "EXTENT_PLAIN_RC=$PLAIN_RC"
  cat /tmp/plain.out
  echo "--- [$SYS_NAME] Running documented non-root user-service command: curl -fsSL https://olivares.ai/olivares/install.sh | sh -s -- --user --start ---"
  SVC_RC=0
  su - olvuser -c "$USER_ENV sh -c 'curl -fsSL https://olivares.ai/olivares/install.sh | sh -s -- --user --start'" > /tmp/svc.out 2>&1 || SVC_RC=$?
  echo "EXTENT_SVC_RC=$SVC_RC"
  cat /tmp/svc.out
  echo "EXTENT_ROW: sys=$SYS_NAME plain_rc=$PLAIN_RC svc_rc=$SVC_RC state=not-installed readyz=n/a"
  echo "GUEST-RESULT DONE"
  exit 0
fi

echo "--- [$SYS_NAME] Running published: curl -fsSL https://olivares.ai/olivares/install.sh | sh -s -- --user --start ---"
SVC_RC=0
su - olvuser -c "$USER_ENV sh -c 'curl -fsSL https://olivares.ai/olivares/install.sh | sh -s -- --user --start'" > /tmp/svc.out 2>&1 || SVC_RC=$?
echo "EXTENT_SVC_RC=$SVC_RC"
tail -n 35 /tmp/svc.out

ACTIVE=$(su - olvuser -c "$USER_ENV systemctl --user is-active olivares 2>&1" || true)
SHOW=$(su - olvuser -c "$USER_ENV systemctl --user show -p ActiveState -p SubState -p Result -p ExecMainStatus -p MainPID olivares 2>/dev/null" | tr '\n' ' ' || true)
READYZ=$(curl -ksS -o /dev/null -w '%{http_code}' --max-time 5 https://127.0.0.1:8443/readyz 2>/dev/null || true)
[ -n "$READYZ" ] || READYZ=000
echo "EXTENT_SHOW: $SHOW"
if [ "$SVC_RC" -ne 0 ] || [ "$ACTIVE" != "active" ]; then
  echo "--- [$SYS_NAME] journal tail ---"
  journalctl _UID="$OLVUID" --no-pager -n 20 || true
fi
echo "EXTENT_ROW: sys=$SYS_NAME svc_rc=$SVC_RC active=$ACTIVE readyz=$READYZ $SHOW"
echo "GUEST-RESULT DONE"
EOF

cat > "$WWW/pkgs/guest-verify.sh" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
KIT_URL="$1"
SYS_NAME="$2"
exec > /dev/ttyS1 2>&1
on_err() {
  local ln="$1" rc="$2"
  echo "VERIFY_ERR line=$ln rc=$rc"
  for u in olvfresh olvup; do
    if id "$u" >/dev/null 2>&1; then
      local uid; uid=$(id -u "$u")
      echo "--- diagnostics for $u ---"
      su - "$u" -c "XDG_RUNTIME_DIR=/run/user/$uid DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$uid/bus systemctl --user status olivares --no-pager" || true
      journalctl _UID="$uid" --no-pager -n 20 || true
    fi
  done
  echo "GUEST-RESULT FAIL line=$ln rc=$rc"
}
trap 'on_err $LINENO $?' ERR

echo "VERIFY_HOST: sys=$SYS_NAME | $(grep PRETTY_NAME /etc/os-release || true) | kernel=$(uname -r) | systemd=$(systemctl --version | head -1)"
mkdir -p /tmp/ver
curl -fsSL "$KIT_URL/pkgs/cosign" -o /usr/local/bin/cosign
chmod 0755 /usr/local/bin/cosign
curl -fsSL "$KIT_URL/pkgs/olivares-install-1.0.6.sh" -o /tmp/ver/install-1.0.6.sh
chmod 0755 /tmp/ver/install-1.0.6.sh
cat > /usr/local/bin/fake-cosign <<'FC'
#!/bin/sh
exit 0
FC
chmod 0755 /usr/local/bin/fake-cosign

setup_user() {
  local u="$1"
  useradd -m -s /bin/bash "$u"
  loginctl enable-linger "$u" || true
  local uid; uid=$(id -u "$u")
  systemctl start "user@${uid}.service" || true
  for _ in $(seq 1 30); do
    [ -S "/run/user/${uid}/bus" ] && break
    sleep 1
  done
}

check_user_unit_profile() {
  local unit="$1" expect_mode="$2"
  grep -Fqx 'NoNewPrivileges=true' "$unit"
  grep -Fqx 'ProtectSystem=full' "$unit"
  grep -Fqx 'ProtectControlGroups=true' "$unit"
  grep -Fqx 'BindPaths=-/dev/net/tun' "$unit"
  grep -Fqx 'DeviceAllow=/dev/net/tun rw' "$unit"
  grep -Fqx 'ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing' "$unit"
  grep -Fqx 'SystemCallFilter=seccomp' "$unit"
  grep -Fqx 'SystemCallErrorNumber=EPERM' "$unit"
  grep -Fqx 'UMask=0027' "$unit"
  if grep -Eq '^Exec[A-Za-z]*=[-@:!+]*[+!]' "$unit"; then
    echo "FAIL: root +/! prefix found in $unit"
    return 1
  fi
  if grep -q '^PrivateDevices=' "$unit"; then
    echo "FAIL: PrivateDevices= in $unit: no terminal opens under a user manager"
    return 1
  fi
  if [ "$expect_mode" = reduced ]; then
    if grep -Eq '^(CapabilityBoundingSet|ProtectClock|ProtectKernelModules)=' "$unit"; then
      echo "FAIL: systemd-252 incompatible directive found in reduced unit $unit"
      return 1
    fi
  else
    grep -Fqx 'CapabilityBoundingSet=' "$unit"
    grep -Fqx 'ProtectClock=true' "$unit"
    grep -Fqx 'ProtectKernelModules=true' "$unit"
  fi
}

measure_security_score() {
  local user="$1" env_str="$2"
  su - "$user" -c "$env_str systemd-analyze --user security --no-pager olivares 2>/dev/null" \
    | sed -n 's/.*Overall exposure level for olivares\.service:[[:space:]]*\([0-9][0-9.]*\).*/\1/p' | tail -n 1
}

# A session terminal opens a pseudoterminal in the service's own mount namespace, as its account.
verify_terminal_opens() {
  local pid="$1" uid="$2" gid="$3"
  nsenter --target "$pid" --mount --setuid "$uid" --setgid "$gid" python3 - <<'PYPTY'
import os
primary, replica = os.openpty()
os.write(replica, b"olv")
assert os.read(primary, 3) == b"olv"
print("PROBE_PTY=" + os.ttyname(replica), flush=True)
PYPTY
}

verify_full_kernel_protections() {
  local pid="$1" uid="$2" gid="$3"
  local ns1 nsp capbnd seccomp_n
  ns1=$(readlink /proc/1/ns/mnt)
  nsp=$(readlink "/proc/$pid/ns/mnt")
  test "$ns1" != "$nsp"
  capbnd=$(awk '/^CapBnd:/{print $2}' "/proc/$pid/status")
  seccomp_n=$(awk '/^Seccomp_filters:/{print $2}' "/proc/$pid/status")
  echo "KERNEL_PROBES: pid=$pid mnt_ns_isolated=yes capbnd=$capbnd seccomp_filters=$seccomp_n"
  test "$capbnd" = "0000000000000000"
  test "$seccomp_n" -ge 18
  # Create a world-writable canary under /etc on the host, then probe /etc/olv-etc-canary (EROFS)
  # from inside the running service's mount namespace.
  printf 'canary\n' > /etc/olv-etc-canary
  chmod 0666 /etc/olv-etc-canary
  nsenter --target "$pid" --mount --setuid "$uid" --setgid "$gid" python3 - <<'PYPROBE'
import errno, os
try:
    fd = os.open("/etc/olv-etc-canary", os.O_WRONLY | os.O_APPEND)
    os.close(fd)
    raise SystemExit("FAIL: /etc/olv-etc-canary writable under ProtectSystem=full")
except OSError as e:
    if e.errno != errno.EROFS:
        raise SystemExit(f"FAIL: /etc/olv-etc-canary errno={e.errno} ({e.strerror}), want EROFS")
print("PROBE_ETC_CANARY=EROFS", flush=True)
PYPROBE
  rm -f /etc/olv-etc-canary
}

EXPECT_PROFILE=full
if [ "$SYS_NAME" = debian-12 ]; then
  EXPECT_PROFILE=reduced
fi

# On minimal Debian cloud images, dbus-user-session may be absent by default so
# /run/user/<uid>/bus does not exist. On Debian 12, first verify the no-bus
# version fallback works cleanly, then install dbus-user-session on Debian 12/13
# so the live `systemd-run --user --wait --collect` probe runs end-to-end.
if [ "$SYS_NAME" = debian-12 ] && [ ! -f /usr/share/dbus-1/services/org.freedesktop.systemd1.service ]; then
  echo "--- [debian-12] 0. Minimal cloud image (no user bus): verify version fallback ---"
  setup_user olvnobus
  NUID=$(id -u olvnobus)
  NENV="XDG_RUNTIME_DIR=/run/user/${NUID}"
  su - olvnobus -c "$NENV OLIVARES_GITHUB_URL=$KIT_URL OLIVARES_COSIGN=/usr/local/bin/fake-cosign /tmp/ver/install-1.0.6.sh --version 1.0.6 --user --start" | tee /tmp/ver/nobus.out
  grep -Fq 'systemd 252 < 257 fallback omits CapabilityBoundingSet, ProtectClock, and ProtectKernelModules' /tmp/ver/nobus.out
  NB_ACTIVE=$(su - olvnobus -c "$NENV systemctl --user is-active olivares")
  NB_READYZ=$(curl -fsS --cacert /home/olvnobus/.local/share/olivares/tls.crt -o /dev/null -w '%{http_code}' https://127.0.0.1:8443/readyz)
  check_user_unit_profile /home/olvnobus/.config/systemd/user/olivares.service reduced
  echo "VERIFY_NOBUS_FALLBACK: sys=debian-12 active=$NB_ACTIVE readyz=$NB_READYZ"
  test "$NB_ACTIVE" = "active"
  test "$NB_READYZ" = "200"
  su - olvnobus -c "$NENV systemctl --user stop olivares"
  sleep 1
fi

if [[ "$SYS_NAME" == debian-* ]] && ! dpkg -s dbus-user-session >/dev/null 2>&1; then
  DEBIAN_FRONTEND=noninteractive apt-get -qq update && DEBIAN_FRONTEND=noninteractive apt-get -qq install -y dbus-user-session >/dev/null
fi

setup_user olvfresh
FUID=$(id -u olvfresh)
FGID=$(id -g olvfresh)
FENV="XDG_RUNTIME_DIR=/run/user/${FUID} DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/${FUID}/bus"

if [[ "$SYS_NAME" == ubuntu-* ]]; then
  RC=0
  su - olvfresh -c "$FENV OLIVARES_GITHUB_URL=$KIT_URL OLIVARES_COSIGN=/usr/local/bin/fake-cosign /tmp/ver/install-1.0.6.sh --version 1.0.6 --user --start" > /tmp/ver/ub.out 2>&1 || RC=$?
  echo "VERIFY_UBUNTU_RC=$RC"
  cat /tmp/ver/ub.out
  test "$RC" -eq 1
  grep -Fq 'apparmor_restrict_unprivileged_userns=1' /tmp/ver/ub.out
  grep -Fq 'curl -fsSL https://olivares.ai/olivares/install.sh | sudo sh' /tmp/ver/ub.out
  test ! -e /home/olvfresh/.local/bin/olivares
  echo "VERIFY_ROW: sys=$SYS_NAME ubuntu_refusal_rc=$RC"
  echo "GUEST-RESULT PASS"
  exit 0
fi

echo "--- [$SYS_NAME] 1. Fresh candidate 1.0.6 --user --start (expect=$EXPECT_PROFILE via live probe) ---"
su - olvfresh -c "$FENV OLIVARES_GITHUB_URL=$KIT_URL OLIVARES_COSIGN=/usr/local/bin/fake-cosign /tmp/ver/install-1.0.6.sh --version 1.0.6 --user --start" | tee /tmp/ver/fresh.out
if grep -Fq 'probe unavailable' /tmp/ver/fresh.out; then
  echo "FAIL: expected live systemd-run probe to run, not fallback"
  exit 1
fi
if [ "$EXPECT_PROFILE" = reduced ]; then
  grep -Fq 'cannot apply CapabilityBoundingSet, ProtectClock, or ProtectKernelModules' /tmp/ver/fresh.out
fi
FRESH_ACTIVE=$(su - olvfresh -c "$FENV systemctl --user is-active olivares")
FRESH_PID=$(su - olvfresh -c "$FENV systemctl --user show -p MainPID --value olivares")
FRESH_READYZ=$(curl -fsS --cacert /home/olvfresh/.local/share/olivares/tls.crt -o /dev/null -w '%{http_code}' https://127.0.0.1:8443/readyz)
check_user_unit_profile /home/olvfresh/.config/systemd/user/olivares.service "$EXPECT_PROFILE"
verify_terminal_opens "$FRESH_PID" "$FUID" "$FGID"
if [ "$EXPECT_PROFILE" = full ]; then
  verify_full_kernel_protections "$FRESH_PID" "$FUID" "$FGID"
fi
echo "VERIFY_FRESH: sys=$SYS_NAME profile=$EXPECT_PROFILE active=$FRESH_ACTIVE pid=$FRESH_PID readyz=$FRESH_READYZ"
test "$FRESH_ACTIVE" = "active"
test "$FRESH_PID" -gt 1
test "$FRESH_READYZ" = "200"

# Stop olvfresh so port 8443 is free for the upgrade test user.
su - olvfresh -c "$FENV systemctl --user stop olivares"
sleep 1

echo "--- [$SYS_NAME] 2. Upgrade from published 1.0.5 --user --start -> candidate 1.0.6 --user --start ---"
setup_user olvup
UUID=$(id -u olvup)
UGID=$(id -g olvup)
UENV="XDG_RUNTIME_DIR=/run/user/${UUID} DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/${UUID}/bus"

BEFORE_RC=0
su - olvup -c "$UENV sh -c 'curl -fsSL https://olivares.ai/olivares/install.sh | sh -s -- --version 1.0.5 --user --start'" > /tmp/ver/u105.out 2>&1 || BEFORE_RC=$?
BEFORE_ACTIVE=$(su - olvup -c "$UENV systemctl --user is-active olivares 2>&1" || true)
BEFORE_PID=$(su - olvup -c "$UENV systemctl --user show -p MainPID --value olivares 2>/dev/null" || echo 0)
# 1.0.5's unit has PrivateDevices=true and opens no terminal, so its score is taken without that line:
# nothing else may get weaker.
OVERRIDE=/home/olvup/.config/systemd/user/olivares.service.d
install -d -o olvup -g "$UGID" "$OVERRIDE"
printf '[Service]\nPrivateDevices=false\n' > "$OVERRIDE/score.conf"
su - olvup -c "$UENV systemctl --user daemon-reload"
SCORE_105=$(measure_security_score olvup "$UENV" || true)
rm -r "$OVERRIDE"
su - olvup -c "$UENV systemctl --user daemon-reload"
echo "VERIFY_UPGRADE_BEFORE: sys=$SYS_NAME rc=$BEFORE_RC active=$BEFORE_ACTIVE pid=$BEFORE_PID security_105=${SCORE_105:-n/a}"
test -f /home/olvup/.config/systemd/user/olivares.service

su - olvup -c "$UENV OLIVARES_GITHUB_URL=$KIT_URL OLIVARES_COSIGN=/usr/local/bin/fake-cosign /tmp/ver/install-1.0.6.sh --version 1.0.6 --user --start" | tee /tmp/ver/u106.out
grep -Fq 'upgrading the unedited 1.0.5 service unit:' /tmp/ver/u106.out
AFTER_ACTIVE=$(su - olvup -c "$UENV systemctl --user is-active olivares")
AFTER_PID=$(su - olvup -c "$UENV systemctl --user show -p MainPID --value olivares")
AFTER_READYZ=$(curl -fsS --cacert /home/olvup/.local/share/olivares/tls.crt -o /dev/null -w '%{http_code}' https://127.0.0.1:8443/readyz)
SCORE_106=$(measure_security_score olvup "$UENV" || true)
check_user_unit_profile /home/olvup/.config/systemd/user/olivares.service "$EXPECT_PROFILE"
verify_terminal_opens "$AFTER_PID" "$UUID" "$UGID"
if [ "$EXPECT_PROFILE" = full ]; then
  verify_full_kernel_protections "$AFTER_PID" "$UUID" "$UGID"
  python3 - "$SCORE_105" "$SCORE_106" <<'PYSC'
import sys
s105, s106 = float(sys.argv[1]), float(sys.argv[2])
if s106 > s105:
    raise SystemExit(f"FAIL: systemd-analyze security score regressed: 1.0.5={s105} -> 1.0.6={s106}")
print(f"SECURITY_SCORE_OK: 1.0.5={s105} -> 1.0.6={s106}", flush=True)
PYSC
fi
echo "VERIFY_UPGRADE_AFTER: sys=$SYS_NAME profile=$EXPECT_PROFILE active=$AFTER_ACTIVE pid=$AFTER_PID readyz=$AFTER_READYZ security_106=${SCORE_106:-n/a}"
test "$AFTER_ACTIVE" = "active"
test "$AFTER_PID" -gt 1
if [ "$BEFORE_PID" -gt 1 ]; then
  test "$AFTER_PID" != "$BEFORE_PID"
fi
test "$AFTER_READYZ" = "200"

# Idempotent rerun must not restart the service.
su - olvup -c "$UENV OLIVARES_GITHUB_URL=$KIT_URL OLIVARES_COSIGN=/usr/local/bin/fake-cosign /tmp/ver/install-1.0.6.sh --version 1.0.6 --user --start" > /tmp/ver/u106-idem.out
IDEM_PID=$(su - olvup -c "$UENV systemctl --user show -p MainPID --value olivares")
echo "VERIFY_IDEM: sys=$SYS_NAME pid_before=$AFTER_PID pid_after=$IDEM_PID"
test "$IDEM_PID" = "$AFTER_PID"

echo "VERIFY_ROW: sys=$SYS_NAME profile=$EXPECT_PROFILE fresh=PASS(pid=$FRESH_PID,readyz=$FRESH_READYZ) upgrade=PASS(105_rc=$BEFORE_RC,105_state=$BEFORE_ACTIVE,pid=${BEFORE_PID}->${AFTER_PID},readyz=$AFTER_READYZ,score=${SCORE_105:-n/a}->${SCORE_106:-n/a},idem=unchanged)"
echo "GUEST-RESULT PASS"
EOF

chmod +x "$WWW/pkgs/guest-extent.sh" "$WWW/pkgs/guest-verify.sh"

python3 -I -m http.server 0 --directory "$WWW" --bind 127.0.0.1 > "$WORK/http.log" 2>&1 &
HTTP_PID=$!
sleep 1
WWW_PORT="$(ss -ltnp | awk -v pid="pid=$HTTP_PID," '$0 ~ pid {split($4,a,":"); print a[length(a)]; exit}')"
KIT_URL="http://10.0.2.2:$WWW_PORT"

failures=0
for sys in "${systems[@]}"; do
  read -r sum url <<< "${IMG[$sys]}"
  image="$CACHE/$sum.qcow2"
  if [ ! -s "$image" ] || [ "$(sha256sum < "$image" | cut -d' ' -f1)" != "$sum" ]; then
    echo "fetching $sys image ($url)..." >&2
    curl -fsSL --retry 3 -o "$image.part" "$url"
    got="$(sha256sum < "$image.part" | cut -d' ' -f1)"
    [ "$got" = "$sum" ] || { rm -f "$image.part"; echo "digest mismatch for $sys: got $got want $sum" >&2; exit 3; }
    mv "$image.part" "$image"
  fi
  gdir="$WORK/$sys"
  sdir="$WWW/seed-$sys"
  mkdir -p "$gdir" "$sdir"
  printf 'instance-id: user-svc-%s-%s\nlocal-hostname: %s\n' "$sys" "$$" "$sys" > "$sdir/meta-data"
  echo -n > "$sdir/vendor-data"
  script="guest-${mode}.sh"
  cat > "$sdir/user-data" <<EOF
#cloud-config
runcmd:
  - [bash, -c, "curl -fsS --retry 10 -o /root/run.sh $KIT_URL/pkgs/$script && bash /root/run.sh $KIT_URL $sys; sync; systemctl poweroff"]
EOF
  qemu-img create -q -f qcow2 -F qcow2 -b "$image" "$gdir/disk.qcow2" 12G
  ds=nocloud
  [ "$sys" = debian-12 ] && ds=nocloud-net
  echo "=== [$mode] BOOTING $sys ($ds) ==="
  timeout -k 30s 12m qemu-system-x86_64 -machine q35,accel=kvm -cpu host \
    -m 2048 -smp 2 -display none -monitor none -no-reboot \
    -serial "file:$gdir/console.log" -serial "file:$gdir/result.log" \
    -drive "if=virtio,format=qcow2,file=$gdir/disk.qcow2" \
    -smbios "type=1,serial=ds=$ds;s=$KIT_URL/seed-$sys/" \
    -nic user,model=virtio-net-pci || true
  echo "--- [$mode:$sys] result.log ---"
  tr -d '\000\r' < "$gdir/result.log"
  if [ "$mode" = verify ]; then
    if ! tr -d '\000\r' < "$gdir/result.log" | grep -q '^GUEST-RESULT PASS$'; then
      echo "FAIL: $sys did not pass" >&2
      failures=$((failures + 1))
    fi
  else
    if ! tr -d '\000\r' < "$gdir/result.log" | grep -q '^GUEST-RESULT DONE$'; then
      echo "FAIL: $sys did not complete extent measurement" >&2
      failures=$((failures + 1))
    fi
  fi
done

exit "$failures"
