#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The first hour from a native package, as IT meets it: a clean Debian 13 or AlmaLinux 10 host with
# systemd as PID 1 installs the package with its own package manager, and a second machine on the same
# network opens the printed address in a browser, creates the first administrator with the token the
# journal shows, adds a person and signs in as that person. Then the same package is applied again as an
# upgrade, and the administrator, the person and the store must still be there.
#
# usage: release-first-hour-package.sh deb|rpm PACKAGE
#   exit 0  every step held; exit 1  a step failed; exit 2  it could not be measured
# Needs docker, and web/node_modules (pnpm --dir web install) for the locked Playwright harness.
# Everything it creates carries one run prefix and is removed on exit; it pulls but never removes images.
set -euo pipefail

format=${1:-}
package=${2:-}
case "$format" in deb | rpm) ;; *) echo 'usage: release-first-hour-package.sh deb|rpm PACKAGE' >&2; exit 2 ;; esac
[[ -f $package ]] || { echo "no package at '$package'" >&2; exit 2; }
command -v docker >/dev/null || { echo 'docker is not available' >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
harness_version=$(node -p 'require(process.argv[1]).version' "$root/web/node_modules/@playwright/test/package.json") ||
  { echo 'the locked Playwright harness is not installed: pnpm --dir web install --frozen-lockfile' >&2; exit 2; }

# The images of scripts/test-package-upgrade-matrix.sh and appliance/layer/base/fixture/almalinux, by index digest.
case "$format" in
  deb) base=docker.io/library/debian@sha256:9cc080028c43b27d2074d63a5f9caf7166d731494965616c1a6d2827a004585c
       prepare='apt-get update && apt-get install -y --no-install-recommends systemd systemd-sysv dbus curl ca-certificates && rm -rf /var/lib/apt/lists/*'
       install='apt-get update && apt-get install -y /var/tmp/olivares.deb'
       upgrade='dpkg -i /var/tmp/olivares.deb' ;;
  rpm) base=docker.io/library/almalinux@sha256:838c2fafefb1a8a0d7f8cdbc3b0551c2a2b1eb0cd87aad6d62aecadb18311f1b
       prepare='dnf install -y systemd dbus-broker hostname && dnf clean all'
       install='dnf install -y /var/tmp/olivares.rpm'
       upgrade='rpm -U --replacepkgs /var/tmp/olivares.rpm' ;;
esac
browser_image=mcr.microsoft.com/playwright:v1.65.2-noble@sha256:d25b33f3d4d72b7cdc149823ebe8ced8df5d9cd2ceb543cfc92e1bfac071d2e5
[[ $browser_image == "mcr.microsoft.com/playwright:v$harness_version-noble@"* ]] ||
  { echo 'Playwright image version differs from the locked harness' >&2; exit 2; }

run=olv-fh-pkg-$format-$$
host=$run-server
work=$(mktemp -d "${TMPDIR:-/tmp}/first-hour-package.XXXXXX")
chmod 700 "$work"
evidence=${FIRST_HOUR_ARTIFACTS:-$work/evidence}
mkdir -p "$evidence"
created=()
cleanup() {
  local rc=$? c
  trap - EXIT
  # The journal holds the spent token: keep only the lines without it.
  docker exec "$host" journalctl -u olivares --no-pager 2>/dev/null | grep -v 'olst_' > "$evidence/engine.log" || true
  for c in "${created[@]}"; do docker rm --force "$c" >/dev/null 2>&1 || rc=1; done
  docker network rm "$run" >/dev/null 2>&1 || true
  docker image rm "$run-image" >/dev/null 2>&1 || true
  rm -rf "$work"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

failures=0
step() {
  local name=$1
  shift
  if "$@"; then echo "PASS $name"; else echo "FAIL $name"; failures=$((failures + 1)); fi
}
in_host() { docker exec "$host" sh -c "$1"; }

# A clean host: the distribution's image plus its init, nothing of Olivares.
printf 'FROM %s\nRUN %s\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' "$base" "$prepare" |
  docker build --quiet --tag "$run-image" - >/dev/null || { echo 'could not build the clean host' >&2; exit 2; }
docker network create "$run" >/dev/null
created+=("$host")
# systemd as PID 1 needs a shared mount tree (https://systemd.io/CONTAINER_INTERFACE/), as the firstboot fixture does.
docker run --detach --name "$host" --hostname "$host" --network "$run" --privileged --cgroupns=private \
  --tmpfs /run --tmpfs /run/lock "$run-image" /bin/sh -c 'mount --make-rshared / && exec /sbin/init' >/dev/null
for _ in $(seq 1 60); do
  case $(in_host 'systemctl is-system-running' 2>/dev/null || true) in running | degraded) break ;; esac
  sleep 2
done
case $(in_host 'systemctl is-system-running' 2>/dev/null || true) in
  running | degraded) ;;
  *) echo 'the clean host did not finish booting' >&2; exit 2 ;;
esac
# /var/tmp, not /tmp: the clean host's systemd mounts a tmpfs on /tmp as it boots (Debian 13 does), and a
# file copied under that mount is not what apt or dnf sees.
docker cp "$package" "$host:/var/tmp/olivares.$format"

# 1. Install as IT does. The output is what apt or dnf shows (and apt keeps in term.log).
in_host "$install" > "$evidence/install.log" 2>&1 || { echo 'the package did not install' >&2; cat "$evidence/install.log" >&2; exit 1; }
step install-prints-no-token bash -c "! grep -q 'olst_' '$evidence/install.log'"
# The address is this host's own on the network, or its name where the image has no `ip`. The browser opens the one printed.
address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$host")
printed=$(sed -n 's#.*\(https://[^ /]*:8443\)/setup.*#\1#p' "$evidence/install.log" | tail -n 1)
expected="https://$address:8443"
in_host 'command -v ip >/dev/null' || expected="https://$(in_host 'hostname -f'):8443"
step install-prints-address test "$printed" = "$expected"
step install-prints-token-command grep -qF "sudo olivares first-boot --data-dir=/var/lib/olivares --new-token" "$evidence/install.log"
step service-enabled-and-active in_host 'systemctl is-enabled olivares && systemctl is-active olivares'
ready=no
for _ in $(seq 1 60); do
  if in_host 'curl -fsk -o /dev/null https://127.0.0.1:8443/readyz'; then ready=yes; break; fi
  sleep 2
done
step engine-ready [ "$ready" = yes ]
grep -E '^  (Open|Certificate|One-time|Token)' "$evidence/install.log" || true

# 2. The token, by the command the install printed, run as root. It stays in this run's private
# directory. The journal of the unit, which the adm and wheel groups read, holds none.
step journal-holds-no-token bash -c "! grep -q 'olst_' <(docker exec '$host' journalctl -u olivares --no-pager)"
in_host "olivares first-boot --data-dir=/var/lib/olivares --new-token" |
  grep -oE 'olst_[A-Z2-7]+' | head -1 > "$work/setup-token" || true
chmod 600 "$work/setup-token"
step first-boot-mints-token test -s "$work/setup-token"
if ((failures)); then
  echo "first hour from the $format package: FAIL ($failures)"
  exit 1
fi

# 3. A second machine on the network: a browser, the printed address, nothing seeded.
browse() {
  local phase=$1 name=$run-browser-$1
  created+=("$name")
  docker run --name "$name" --network "$run" --init --user "$(id -u):$(id -g)" --read-only --cap-drop ALL \
    --security-opt no-new-privileges --shm-size 256m --tmpfs /tmp:rw,nosuid,nodev,size=256m \
    --volume "$root/web:/harness:ro" --volume "$root/scripts/fixtures/package-upgrade:/spec:ro" \
    --volume "$work:/run/first-hour" --volume "$evidence:/artifacts" --workdir /spec \
    --env HOME=/tmp --env PLAYWRIGHT_BROWSERS_PATH=/ms-playwright --env NODE_PATH=/harness/node_modules \
    --env "FIRST_HOUR_URL=$printed" --env FIRST_HOUR_PHASE="$phase" \
    --env FIRST_HOUR_DIR=/run/first-hour \
    "$browser_image" node /harness/node_modules/@playwright/test/cli.js test first-admin.spec.cjs \
    --workers=1 --retries=0 --reporter=list --output "/artifacts/browser-$phase"
}
step browser-first-admin-and-person browse install

# 4. The upgrade: the same package applied again by the package manager, then the same people sign in.
in_host "$upgrade" > "$evidence/upgrade.log" 2>&1 || { cat "$evidence/upgrade.log" >&2; exit 1; }
step upgrade-prints-no-token bash -c "! grep -q 'olst_' '$evidence/upgrade.log'"
ready=no
for _ in $(seq 1 60); do
  if in_host 'systemctl is-active -q olivares && curl -fsk -o /dev/null https://127.0.0.1:8443/readyz'; then ready=yes; break; fi
  sleep 2
done
step upgrade-engine-ready [ "$ready" = yes ]
step upgrade-keeps-administrator-and-person browse upgrade

if ((failures)); then
  echo "first hour from the $format package: FAIL ($failures)"
  exit 1
fi
echo "first hour from the $format package: PASS"
