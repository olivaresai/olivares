#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# build-selinux-package.sh --dist DIST --version VERSION: build olivares-selinux, the product's SELinux policy module
# package, from packaging/selinux alone: the inputs the Community export ships, which never holds appliance/ (it ships
# in olivares-server). appliance/selinux/generate.py writes packaging/selinux and its --check holds it: the product
# module's sources (olivares.te, .fc, .if), the spec, built here --without appliance, and builder.json, the recipe's
# pinned almalinux:10 builder, the selinux-policy builds of its lock and its build tools' whole transaction on that
# image (rpm-build, make, bzip2, checkpolicy and every package dnf installs or upgrades with them), which the Server's
# build-rpm.sh installs too. dnf installs those files alone, with every repository disabled, so the package is built
# from the lock alone and a build tool that is not pinned fails the build.
# So this is the module the Server's packages carry. Writes DIST/olivares-selinux_VERSION_linux_noarch.rpm, the name
# the release lists beside olivares_VERSION_linux_ARCH.rpm.
#   build-selinux-package.sh --check-inputs: check packaging/selinux and name what is missing; builds nothing.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
src=$root/packaging/selinux
dist= version= check=
while [ $# -gt 0 ]; do
  case $1 in
    --dist) dist=${2:?}; shift 2 ;;
    --version) version=${2:?}; shift 2 ;;
    --check-inputs) check=1; shift ;;
    *) echo "build-selinux-package.sh: unknown argument $1" >&2; exit 64 ;;
  esac
done
# export-closure: absent-by-design appliance/selinux/generate.py — named in the refusal as where these files come from in
#   the development tree, never run here; the export ships the generated files under packaging/selinux.
for name in olivares-selinux.spec olivares.te olivares.fc olivares.if builder.json; do
  [ -f "$src/$name" ] || { echo "build-selinux-package.sh: packaging/selinux/$name is missing (appliance/selinux/generate.py writes it)" >&2; exit 1; }
done
# The builder image on the first line, then one "sha256 url" line per pinned policy build.
pins=$(python3 -I - "$src/builder.json" <<'PY'
import json, re, sys
builder = json.load(open(sys.argv[1]))
image = builder.get("image", "")
if not re.fullmatch(r"docker\.io/library/almalinux:10@sha256:[0-9a-f]{64}", image):
    sys.exit("builder.json names no pinned docker.io/library/almalinux:10 image")
names = [p.get("name") for p in builder.get("packages", [])]
if names[:3] != ["selinux-policy", "selinux-policy-targeted", "selinux-policy-devel"]:
    sys.exit("builder.json does not pin selinux-policy, selinux-policy-targeted and selinux-policy-devel: %s" % names)
missing = [n for n in ("rpm-build", "make", "bzip2", "checkpolicy", "m4") if n not in names[3:]]
if missing:
    sys.exit("builder.json does not pin the build tools %s" % ", ".join(missing))
print(image)
for p in builder["packages"]:
    if not re.fullmatch(r"https://repo\.almalinux\.org/almalinux/\S+\.(noarch|x86_64)\.rpm", p.get("url", "")) or \
            not re.fullmatch(r"[0-9a-f]{64}", p.get("sha256", "")):
        sys.exit("builder.json: %s has no AlmaLinux URL and sha256" % p.get("name"))
    print(p["sha256"], p["url"])
PY
) || { echo "build-selinux-package.sh: packaging/selinux/builder.json is not usable" >&2; exit 1; }
# The first line by expansion, not through a pipe: under pipefail, a reader that stops early (head) kills the
# writer with SIGPIPE and the build ends 141 without a word.
image=${pins%%$'\n'*}
if [ -n "$check" ]; then
  echo "build-selinux-package.sh: packaging/selinux holds the spec, the product module and builder.json ($image)"
  exit 0
fi
[ -n "$dist" ] && [ -n "$version" ] || { echo "usage: build-selinux-package.sh --dist DIST --version VERSION | --check-inputs" >&2; exit 64; }
[[ $version =~ ^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*|-SNAPSHOT-[A-Za-z0-9]+)?$ ]] || { echo "build-selinux-package.sh: invalid version $version" >&2; exit 64; }
engine=${OLIVARES_CONTAINER_ENGINE:-$(command -v docker || command -v podman || :)}
[ -n "$engine" ] || { echo "build-selinux-package.sh: needs docker or podman" >&2; exit 1; }
mkdir -p "$dist"
out=$(mktemp -d "$dist/.selinux-XXXXXX")
trap 'rm -rf -- "$out"' EXIT
printf '%s\n' "$pins" | tail -n +2 > "$out/pins.txt"
"$engine" run --rm --volume "$src:/src:ro" --volume "$(cd "$out" && pwd):/out" "$image" bash -c '
  set -euo pipefail
  mkdir -p /tmp/pins /tmp/rpmbuild
  while read -r sha url; do
    curl -fsSL --retry 3 -o "/tmp/pins/${url##*/}" "$url"
    echo "$sha  /tmp/pins/${url##*/}" | sha256sum -c - >/dev/null
  done < /out/pins.txt
  rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-AlmaLinux-10
  dnf -y -q --disablerepo="*" --setopt=install_weak_deps=False --setopt=localpkg_gpgcheck=1 install /tmp/pins/*.rpm >/dev/null
  rpmbuild -bb --without appliance --define "_topdir /tmp/rpmbuild" --define "_sourcedir /src" /src/olivares-selinux.spec >/dev/null
  cp /tmp/rpmbuild/RPMS/noarch/olivares-selinux-[0-9]*.noarch.rpm /out/
  chown -R '"$(id -u):$(id -g)"' /out'
built=("$out"/olivares-selinux-[0-9]*.noarch.rpm)
[ "${#built[@]}" -eq 1 ] && [ -f "${built[0]}" ] || { echo "build-selinux-package.sh: no single olivares-selinux package was built" >&2; exit 1; }
mv -- "${built[0]}" "$dist/olivares-selinux_${version}_linux_noarch.rpm"
echo "$dist/olivares-selinux_${version}_linux_noarch.rpm"
