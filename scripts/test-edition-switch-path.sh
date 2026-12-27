#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Every ring of the edition-switch doorbells starts olivares-edition-switch.service through the
# packaged olivares-edition-switch.path, under a real systemd, on the systems named below
# (default: Debian 13, Ubuntu 24.04 and Fedora 45, whose systemd releases differ). For each, it
# builds a clean systemd host image from the base pinned by digest in
# packaging/supported-systems.json and runs TestEditionSwitchPathUnitStartsOnEveryRing
# (cmd/olivares/edition_switch_path_linux_test.go) with OLIVARES_TEST_SYSTEMD_IMAGE set to it.
# Then the upgrade on the same systems: the published 1.0.5 package (fetched from the public release,
# its sha256 checked against the release's checksums.txt) is installed and its path unit is made to
# fail the way 1.0.2 to 1.0.5 can (a fourth start of olivares-edition-switch.service within ten
# minutes: unit-start-limit-hit, and the path unit stops watching); then this tree's package, built
# by the release's own package builder (scripts/build-native-release-packages.py), is installed over
# it. The path unit must be watching again, and five license changes in a row must start five runs.
# Needs docker that runs privileged containers with the host's cgroups, Go, nFPM's prerequisites and
# network for the images and the release.
#   bash scripts/test-edition-switch-path.sh [system-id ...]
# Exit 0: every ring started the service and every upgrade left the path unit watching, on every
# system. Exit 1: a ring was lost or an upgrade left the path unit deaf. Exit 2: an image, a build, a
# download or a container could not be made (never a pass).
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
runtime="${OLIVARES_TEST_CONTAINER_RUNTIME:-docker}"
[ "$#" -gt 0 ] || set -- deb-debian-13 deb-ubuntu-noble rpm-fedora-45
work="$(mktemp -d)"
images=()
containers=()
cleanup() {
	local i
	for i in "${containers[@]}"; do "$runtime" rm -f "$i" >/dev/null 2>&1 || true; done
	for i in "${images[@]}"; do "$runtime" rmi -f "$i" >/dev/null 2>&1 || true; done
	rm -rf "$work"
}
trap cleanup EXIT

if ! (cd "$root/cmd/olivares" && CGO_ENABLED=0 go test -c -o "$work/olivares.test" .); then
	echo "test-edition-switch-path: the cmd/olivares test binary did not build" >&2
	exit 2
fi
# This tree's packages, as a version above the published release they upgrade.
from_version=1.0.5
if ! (cd "$root/cmd/olivares" && CGO_ENABLED=0 go build -trimpath -o "$work/bin/olivares" .) ||
	! python3 "$root/scripts/build-native-release-packages.py" --ci-binary "$work/bin/olivares" \
		--version "1.0.6~ci.1" --dist "$work/new" >/dev/null; then
	echo "test-edition-switch-path: this tree's packages did not build" >&2
	exit 2
fi
mkdir -p "$work/old"
release="https://github.com/olivaresai/olivares/releases/download/$from_version"
if ! curl -fsSL --retry 3 -o "$work/old/checksums.txt" "$release/checksums.txt"; then
	echo "test-edition-switch-path: the $from_version checksums could not be fetched" >&2
	exit 2
fi
for f in "olivares_${from_version}_linux_amd64.deb" "olivares_${from_version}_linux_amd64.rpm"; do
	want="$(awk -v f="$f" '$2 == f { print $1 }' "$work/old/checksums.txt")"
	if [ -z "$want" ] || ! curl -fsSL --retry 3 -o "$work/old/$f" "$release/$f" ||
		[ "$(sha256sum <"$work/old/$f" | cut -d' ' -f1)" != "$want" ]; then
		echo "test-edition-switch-path: $f could not be fetched with the release's checksum" >&2
		exit 2
	fi
done

# upgrade ID IMAGE: 1.0.5 with its path unit failed, then this tree's package over it.
upgrade() {
	local id=$1 image=$2 c route old new
	case "$id" in deb-*) route=deb ;; *) route=rpm ;; esac
	old="olivares_${from_version}_linux_amd64.$route"
	new="candidate.$route"
	c="$("$runtime" run -d --privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock \
		--tmpfs /tmp -v "$work/old:/old:ro" -v "$work/new:/new:ro" "$image")" || return 2
	containers+=("$c")
	x() { "$runtime" exec "$c" sh -c "$1"; }
	local i s
	for i in $(seq 90); do
		s="$(x 'systemctl is-system-running' 2>/dev/null || true)"
		case "$s" in running | degraded) break ;; esac
		sleep 1
	done
	case "$s" in running | degraded) ;; *) echo "  $id: systemd did not boot ($s)" >&2; return 2 ;; esac
	if [ "$route" = deb ]; then
		x "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq /old/$old" >/dev/null 2>&1 || { echo "  $id: $old did not install" >&2; return 2; }
	elif [[ "$id" == zypper-* ]]; then
		x "zypper --non-interactive install --allow-unsigned-rpm /old/$old" >/dev/null 2>&1 || { echo "  $id: $old did not install" >&2; return 2; }
	else
		x "dnf install -y -q /old/$old" >/dev/null 2>&1 || { echo "  $id: $old did not install" >&2; return 2; }
	fi
	# Four starts within ten minutes: the fourth is refused, and the path unit fails with it.
	x 'for i in 1 2 3 4; do systemctl start olivares-edition-switch.service >/dev/null 2>&1; done; true'
	s="$(x 'systemctl show -p Result --value olivares-edition-switch.path')"
	echo "  $id: $from_version path unit after four starts: $(x 'systemctl is-active olivares-edition-switch.path')/$s"
	[ "$s" = unit-start-limit-hit ] || { echo "  $id: $from_version did not reach the failed path unit this test repairs" >&2; return 2; }
	if [ "$route" = deb ]; then
		x "DEBIAN_FRONTEND=noninteractive apt-get install -y -qq /new/$new" >/dev/null 2>&1 || { echo "  $id: $new did not install over $from_version" >&2; return 1; }
	elif [[ "$id" == zypper-* ]]; then
		x "zypper --non-interactive install --allow-unsigned-rpm /new/$new" >/dev/null 2>&1 || { echo "  $id: $new did not install over $from_version" >&2; return 1; }
	else
		x "dnf install -y -q /new/$new" >/dev/null 2>&1 || { echo "  $id: $new did not install over $from_version" >&2; return 1; }
	fi
	s="$(x 'printf "%s/%s/%s\n" "$(systemctl show -p ActiveState --value olivares-edition-switch.path)" "$(systemctl show -p SubState --value olivares-edition-switch.path)" "$(systemctl show -p Result --value olivares-edition-switch.path)"')"
	echo "  $id: after the upgrade: $(x 'olivares version | head -1 | cut -c1-40'); path unit $s"
	[ "$s" = active/waiting/success ] || return 1
	# Five license changes in a row, each after the last run ended: five runs, and the path unit still watching.
	local n0 n
	n0="$(x "journalctl -u olivares-edition-switch.service -o cat | grep -c '^Starting ' || true")"
	for i in 1 2 3 4 5; do
		x ': > /var/lib/olivares/public/license.changed'
		for s in $(seq 50); do
			[ "$(x "journalctl -u olivares-edition-switch.service -o cat | grep -c '^Starting ' || true")" -ge $((n0 + i)) ] &&
				[ "$(x 'systemctl is-active olivares-edition-switch.service' || true)" != activating ] && break
			sleep 0.2
		done
	done
	n=$(($(x "journalctl -u olivares-edition-switch.service -o cat | grep -c '^Starting ' || true") - n0))
	s="$(x 'printf "%s/%s/%s\n" "$(systemctl show -p ActiveState --value olivares-edition-switch.path)" "$(systemctl show -p SubState --value olivares-edition-switch.path)" "$(systemctl show -p Result --value olivares-edition-switch.path)"')"
	echo "  $id: five license changes started $n runs; path unit $s"
	[ "$n" -eq 5 ] && [ "$s" = active/waiting/success ]
}
mkdir -p "$work/host"
cat >"$work/host/Dockerfile" <<'DOCKERFILE'
ARG BASE
FROM ${BASE}
RUN . /etc/os-release \
    && case "$ID" in \
         debian|ubuntu) \
           export DEBIAN_FRONTEND=noninteractive \
           && apt-get update \
           && apt-get install -y --no-install-recommends systemd systemd-sysv dbus libpam-systemd ca-certificates curl \
           && rm -rf /var/lib/apt/lists/* ;; \
         almalinux|rocky|rhel|fedora) \
           dnf install -y systemd ca-certificates \
           && systemctl unmask systemd-logind.service \
           && { command -v curl >/dev/null || dnf install -y curl; } \
           && dnf clean all ;; \
         opensuse-leap) \
           zypper --non-interactive install --no-recommends systemd dbus-1 ca-certificates curl \
           && { [ -e /sbin/init ] || ln -s /usr/lib/systemd/systemd /sbin/init; } \
           && zypper clean --all ;; \
         *) echo "test-edition-switch-path: unsupported base system $ID" >&2; exit 1 ;; \
       esac \
    && systemctl mask systemd-sysctl.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
DOCKERFILE

rc=0
for id in "$@"; do
	base="$(python3 -I -c 'import json, sys
for s in json.load(open(sys.argv[1]))["systems"]:
    if s["id"] == sys.argv[2]:
        print(s["base"])' "$root/packaging/supported-systems.json" "$id")"
	if [ -z "$base" ]; then
		echo "test-edition-switch-path: $id is not in packaging/supported-systems.json" >&2
		exit 2
	fi
	image="olivares-edition-switch-path-$id:$$"
	if ! "$runtime" build -q -t "$image" --build-arg "BASE=$base" "$work/host" >/dev/null; then
		echo "test-edition-switch-path: the $id host image ($base) did not build" >&2
		exit 2
	fi
	images+=("$image")
	echo "== $id ($base)"
	if ! (cd "$root/cmd/olivares" && OLIVARES_TEST_SYSTEMD_IMAGE="$image" OLIVARES_TEST_CONTAINER_RUNTIME="$runtime" \
		"$work/olivares.test" -test.run '^TestEditionSwitchPathUnitStartsOnEveryRing$' -test.v -test.count=1); then
		rc=1
	fi
	echo "== $id: upgrade from $from_version with a failed path unit"
	r=0
	upgrade "$id" "$image" || r=$?
	case $r in
	0) echo "  $id: upgrade ok" ;;
	2) echo "test-edition-switch-path: the $id upgrade could not be measured" >&2; exit 2 ;;
	*) echo "  $id: upgrade FAILED"; rc=1 ;;
	esac
done
exit "$rc"
