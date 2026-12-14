#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Makes the Olivares AI Linux environment for Windows (a WSL 2 root file system) from the release's
# own Debian package. build-installer.sh runs it as root inside a clean Debian container (the base
# image pinned by digest) with the work folder mounted at /w:
#   /w/olivares.deb  in   the release's package
#   /w/wsl.conf      in   this folder's wsl.conf
#   /w/olivares-package-repository.asc  in  this folder's copy of the package repository's public key
#   /w/olivares-wsl.tar, /w/olivares-wsl.packages  out
# Nothing in the result belongs to one machine: no machine id, no host keys, no server data. The
# server makes its certificate authority, keys and one-time setup token at its first start on the PC.
set -eu

err() { printf 'make-rootfs: error: %s\n' "$*" >&2; exit 1; }
[ "$(id -u)" = 0 ] || err "run as root inside the build container"
[ -f /w/olivares.deb ] && [ -f /w/wsl.conf ] && [ -f /w/olivares-package-repository.asc ] ||
  err "/w/olivares.deb, /w/wsl.conf and /w/olivares-package-repository.asc are required"
# The packages.olivares.ai repository key (fingerprint AE27B5B818C9BCFE485B4D8B155E5EC6550A6EF8), byte for byte as
# https://packages.olivares.ai/olivares-packages.asc serves it and as the license guide pins it.
pinned_asc_sha256=d78feb7424f3b9692d90f76180e6f57fc654426cf180219945884729ce6828b3
printf '%s  %s\n' "$pinned_asc_sha256" /w/olivares-package-repository.asc | sha256sum -c --status - ||
  err "/w/olivares-package-repository.asc is not the package repository's public key (sha256 $pinned_asc_sha256)"
epoch="${SOURCE_DATE_EPOCH:?SOURCE_DATE_EPOCH is required}"

export DEBIAN_FRONTEND=noninteractive
apt-get update -q
# systemd runs the service (wsl.conf turns it on); dbus for systemctl; curl for local/health checks; the package's own dependencies.
apt-get install -y -q --no-install-recommends systemd systemd-sysv dbus ca-certificates curl /w/olivares.deb
# The package's postinstall cannot start a service in a container; enable it for the first boot.
systemctl enable olivares.service
install -m 0644 /w/wsl.conf /etc/wsl.conf
# The key the entitled channel's repository file names (olivares license connect apt-refresh), so a paid switch in WSL 2
# needs no download of it.
install -D -o 0 -g 0 -m 0644 /w/olivares-package-repository.asc /etc/apt/keyrings/olivares-package-repository.asc
mkdir -p /etc/olivares
printf '%s\n' "$(dpkg-query -W -f='${Version}' olivares)" >/etc/olivares/wsl-distribution
# Units that have no place in WSL: the console getty (WSL has no consoles) and the
# network-wait units (WSL brings the network up before systemd).
systemctl mask getty@tty1.service serial-getty@ttyS0.service systemd-networkd-wait-online.service >/dev/null 2>&1 || true

# What the environment holds, for the release's records.
dpkg-query -W -f='${binary:Package}\t${Version}\t${Architecture}\n' | LC_ALL=C sort >/w/olivares-wsl.packages

# Machine-specific and transient state goes.
apt-get clean
rm -rf /var/lib/apt/lists/* /var/cache/debconf/*-old /var/log/* /tmp/* /var/tmp/* /root/.cache
: >/etc/machine-id
rm -f /var/lib/dbus/machine-id /etc/ssh/ssh_host_* /var/lib/systemd/random-seed
# The package's own install manifest and its empty public/ directory (0755, owned by olivares) are
# the only entries the server's data folder may hold: the certificate authority, keys, database,
# TLS certificate and setup token are made on the PC at the first start.
extra="$(find /var/lib/olivares -mindepth 1 ! -path /var/lib/olivares/install-manifest.json ! \( -type d -path /var/lib/olivares/public \) -print 2>/dev/null | head -5)"
[ -z "$extra" ] || err "/var/lib/olivares holds server data the image must not carry: $extra"

# The tree, sorted, with fixed times and numeric owners, so the same inputs make the same bytes.
cd /
tar --create --file=/w/olivares-wsl.tar --sort=name --numeric-owner --format=gnu \
  --mtime="@$epoch" --clamp-mtime --one-file-system \
  --exclude=./w --exclude=./proc --exclude=./sys --exclude=./dev --exclude=./run \
  --exclude=./tmp --exclude=./.dockerenv \
  --exclude=./etc/hostname --exclude=./etc/hosts --exclude=./etc/resolv.conf \
  .
# Empty mount points WSL expects.
mkdir -p /w/empty/dev /w/empty/proc /w/empty/sys /w/empty/run /w/empty/tmp
chmod 1777 /w/empty/tmp
tar --append --file=/w/olivares-wsl.tar -C /w/empty --sort=name --numeric-owner --format=gnu \
  --owner=0 --group=0 --mtime="@$epoch" ./dev ./proc ./sys ./run ./tmp
rm -rf /w/empty
printf 'make-rootfs: %s (%s bytes)\n' /w/olivares-wsl.tar "$(stat -c %s /w/olivares-wsl.tar)"
