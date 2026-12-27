#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# test-selinux-package-export.sh: the Community release builds olivares-selinux beside the rpm in the exported tree
# (scripts/export-public.sh), which never holds appliance/ (it ships in olivares-server). So build-selinux-package.sh
# must take every input from what the export ships. The container engine is a stand-in that records its arguments and
# leaves the package the real build would leave, so the test needs neither Docker nor the network. The package channels
# build olivares-appliance-selinux from the same inputs (--appliance-for): the stand-in answers that build too, or refuses.
set -euo pipefail
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
fail() { echo "FAIL  $*" >&2; exit 1; }

# In the development tree the exporter writes the Community tree; the exported tree is that tree already.
# export-closure: hub-only scripts/export-public.sh — the exporter stays in the development tree; run only inside the presence test below
if [ -f "$root/scripts/export-public.sh" ]; then
  bash "$root/scripts/export-public.sh" --check-tree "$work/community" > "$work/export.log" 2>&1 ||
    { tail -n 20 "$work/export.log" >&2; fail "scripts/export-public.sh --check-tree did not write the Community tree"; }
  tree=$work/community
else
  [ "$(bash "$root/scripts/hub-leg.sh" --classify --root "$root")" = public ] ||
    fail "scripts/export-public.sh is missing from a tree that is not the Community export"
  tree=$root
fi
[ ! -e "$tree/appliance" ] || fail "the exported tree holds appliance/, which ships only in olivares-server"
echo "ok    the exported tree holds no appliance/"

cat > "$work/engine" <<'ENGINE'
#!/bin/sh
# A stand-in for docker or podman: records its arguments, then leaves the policy package in the /out volume.
printf '%s\n' "$@" > "$ENGINE_LOG"
out= prev=
for a in "$@"; do
  case $prev in --volume|-v) case $a in *:/out) out=${a%:/out} ;; esac ;; esac
  prev=$a
done
[ -n "$out" ] || { echo "stand-in engine: no /out volume" >&2; exit 3; }
[ -z "${ENGINE_RC:-}" ] || exit "$ENGINE_RC"
if [ -f "$out/signed.rpm" ]; then
  : > "$out/olivares-appliance-selinux-1.0.0-49.el10.noarch.rpm"
else
  : > "$out/olivares-selinux-1.0.0-49.el10.noarch.rpm"
fi
ENGINE
chmod +x "$work/engine"

(cd "$tree" && ENGINE_LOG="$work/engine.args" OLIVARES_CONTAINER_ENGINE="$work/engine" \
  bash scripts/build-selinux-package.sh --dist "$work/dist" --version 1.0.0) > "$work/build.log" 2>&1 ||
  { cat "$work/build.log" >&2; fail "build-selinux-package.sh refused in the exported tree"; }
[ -f "$work/dist/olivares-selinux_1.0.0_linux_noarch.rpm" ] ||
  fail "build-selinux-package.sh left no dist/olivares-selinux_1.0.0_linux_noarch.rpm"
echo "ok    build-selinux-package.sh builds olivares-selinux in the exported tree"

# Every host path a build mounts lies in the exported tree or in its own output directory.
mounts_stay_inside() {
  local volumes v host
  volumes=$(awk 'prev == "--volume" || prev == "-v" { print } { prev = $0 }' "$work/engine.args")
  [ -n "$volumes" ] || fail "the engine was given no volume"
  while IFS= read -r v; do
    host=${v%%:*}
    case $host in
      "$tree"/*|"$work/dist"/*) ;;
      *) fail "the build mounts $host, outside the exported tree" ;;
    esac
  done <<< "$volumes"
}
mounts_stay_inside
echo "ok    every mount of the build lies in the exported tree or its output"

# The appliance's module, for a release that signed olivares-selinux.
appliance() {
  (cd "$tree" && ENGINE_LOG="$work/engine.args" OLIVARES_CONTAINER_ENGINE="$work/engine" \
    bash scripts/build-selinux-package.sh --dist "$work/dist" --version 1.0.0 --appliance-for "$@") > "$work/build.log" 2>&1
}
printf 'signed\n' > "$work/signed.rpm"
made=$work/dist/olivares-appliance-selinux_1.0.0_community_noarch.rpm
appliance "$work/signed.rpm" ||
  { cat "$work/build.log" >&2; fail "build-selinux-package.sh --appliance-for refused in the exported tree"; }
[ -f "$made" ] || fail "build-selinux-package.sh --appliance-for left no $made"
mounts_stay_inside
grep -q -- '--without appliance' "$work/engine.args" && fail "--appliance-for builds without the appliance's module"
grep -q 'diff -u --label signed --label built' "$work/engine.args" || fail "--appliance-for does not compare the module with the signed one"
echo "ok    build-selinux-package.sh --appliance-for builds olivares-appliance-selinux in the exported tree"
rm -f "$made"
if ENGINE_RC=65 appliance "$work/signed.rpm"; then fail "a build that refused the signed package passed"; fi
if appliance "$work/absent.rpm"; then fail "an absent signed package passed"; fi
mkdir -p "$work/older"
cp "$tree"/packaging/selinux/{olivares-selinux.spec,olivares.te,olivares.fc,olivares.if,builder.json} "$work/older/"
if appliance "$work/signed.rpm" --source "$work/older"; then fail "sources without the appliance's module passed"; fi
grep -q 'olivares_appliance.te is missing' "$work/build.log" || fail "the refusal does not name the missing source"
[ ! -e "$made" ] || fail "sources without the appliance's module left $made"
[ -z "$(find "$work/dist" -name '.selinux-*')" ] || fail "a refused build left its work directory"
echo "ok    a refused build, an absent signed package and sources without the appliance's module leave no package"
