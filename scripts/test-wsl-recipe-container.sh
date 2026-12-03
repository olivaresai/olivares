#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The WSL 2 recipe on the very image Windows imports, without Windows: Microsoft's Debian WSL
# image (checked against the SHA-256 of Microsoft's manifest, as scripts/install.ps1 checks it)
# becomes a Docker image, packaging/wsl/provision.sh runs in it as install.ps1 runs it (root,
# no systemd yet), then the distribution "restarts" with systemd as PID 1, as `wsl --terminate`
# and the keep-alive task make it do, and the server must report ready with the declared address.
# It needs Docker and the network, and installs the published release it is given.
#   bash scripts/test-wsl-recipe-container.sh MAJOR.MINOR
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
version="${1:-}"
[[ "$version" =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || { printf 'usage: %s MAJOR.MINOR.PATCH (a published release)\n' "$0" >&2; exit 2; }
manifest_url='https://raw.githubusercontent.com/microsoft/WSL/master/distributions/DistributionInfo.json'
tag="olivares-wsl-proof:$$"
name="olivares-wsl-proof-$$"
url='https://192.0.2.10:8443'
work="$(mktemp -d "${TMPDIR:-/tmp}/olivares-wsl-proof.XXXXXX")"
cleanup() {
  docker rm -f "$name" "$name-1" >/dev/null 2>&1 || true
  docker rmi -f "$tag" "$tag-installed" >/dev/null 2>&1 || true
  rm -rf -- "$work"
}
trap cleanup EXIT
step() { printf '\n== %s\n' "$*"; }

step "Microsoft's Debian WSL image, checked against the manifest"
curl -fsSL -o "$work/manifest.json" "$manifest_url"
read -r image_url image_sha < <(python3 -I - "$work/manifest.json" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
deb = [x for x in d["ModernDistributions"]["Debian"] if x["Name"] == "Debian"][0]["Amd64Url"]
print(deb["Url"], deb["Sha256"].lower().removeprefix("0x"))
PY
)
printf 'image: %s\nmanifest sha256: %s\n' "$image_url" "$image_sha"
curl -fsSL -o "$work/debian.wsl" "$image_url"
got="$(sha256sum "$work/debian.wsl" | awk '{print $1}')"
[[ "$got" = "$image_sha" ]] || { printf 'FAIL: image sha256 %s != manifest %s\n' "$got" "$image_sha" >&2; exit 1; }
printf 'sha256 matches\n'
docker import "$work/debian.wsl" "$tag" >/dev/null
docker run --rm "$tag" cat /etc/os-release | grep -E '^(PRETTY_NAME|VERSION_ID)='

step "first run of the recipe (root, no systemd), as install.ps1 runs it"
docker run --name "$name-1" -v "$root/packaging/wsl/provision.sh:/root/olivares-provision.sh:ro" "$tag" \
  /bin/sh /root/olivares-provision.sh --version "$version" --public-url "$url"
docker commit "$name-1" "$tag-installed" >/dev/null
docker rm "$name-1" >/dev/null

step "the distribution restarts with systemd as PID 1"
docker run -d --name "$name" --privileged --cgroupns=private --tmpfs /run --tmpfs /run/lock \
  -v "$root/packaging/wsl/provision.sh:/root/olivares-provision.sh:ro" "$tag-installed" /lib/systemd/systemd >/dev/null
ready=1
for _ in $(seq 1 60); do
  sleep 3
  if docker exec "$name" olivares readyz --server=https://127.0.0.1:8443 \
      --ca-cert=/var/lib/olivares/public/tls.crt --timeout=3s >/dev/null 2>&1; then ready=0; break; fi
done
docker exec "$name" systemctl is-active olivares || true
docker exec "$name" sh -c 'cat /etc/wsl.conf; cat /etc/olivares/olivares.env | grep ^OLIVARES_PUBLIC_URL; cat /etc/olivares/wsl-distribution'
if [[ "$ready" -ne 0 ]]; then
  docker exec "$name" journalctl -u olivares --no-pager -n 80 || true
  printf 'FAIL: the server did not report ready\n' >&2
  exit 1
fi
printf 'readyz: ready\n'
docker exec "$name" dpkg-query -W -f='package olivares ${Version}\n' olivares
docker exec "$name" sh -c "journalctl -u olivares --no-pager | grep -c 'FIRST-BOOT SETUP' | sed 's/^/setup panels in the journal: /'"
if grep -q 'olst_' <(docker exec "$name" journalctl -u olivares --no-pager); then
  printf 'FAIL: the one-time setup token is in the journal\n' >&2
  exit 1
fi
docker exec "$name" olivares first-boot --data-dir=/var/lib/olivares --new-token | grep -c 'olst_' | sed 's/^/tokens minted by first-boot: /'
docker exec "$name" sh -c 'openssl x509 -in /var/lib/olivares/public/tls.crt -noout -ext subjectAltName 2>/dev/null || true'
docker exec "$name" sh -c 'olivares doctor --mode system --data-dir /var/lib/olivares 2>&1 | grep -iE "confinement|landlock" || true'

step "second run of the recipe, with systemd running: nothing downloaded, the address changes"
docker exec "$name" /bin/sh /root/olivares-provision.sh --version "$version" --public-url https://olivares.lan:8443
docker exec "$name" grep -x 'OLIVARES_PUBLIC_URL=https://olivares.lan:8443' /etc/olivares/olivares.env
ready=1
for _ in $(seq 1 40); do
  sleep 3
  if docker exec "$name" olivares readyz --server=https://127.0.0.1:8443 \
      --ca-cert=/var/lib/olivares/public/tls.crt --timeout=3s >/dev/null 2>&1; then ready=0; break; fi
done
[[ "$ready" -eq 0 ]] || { printf 'FAIL: not ready after the second run\n' >&2; exit 1; }
printf 'readyz after the second run: ready\n'
printf '\nPASS: WSL recipe on Microsoft Debian image %s, release %s\n' "$image_sha" "$version"
