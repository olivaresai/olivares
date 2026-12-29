#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Hermetic DIST-24-04 battery. Offline roots exercise every adapter without
# mutating host accounts/init; named mutants prove the gate observes its claims.
set -euo pipefail
# ⛔ THE BATTERY OWNS ITS USER ENVIRONMENT. install-service.sh --user derives the config/unit tuple
#    from XDG_CONFIG_HOME and XDG_DATA_HOME when they are set. GitHub-hosted runners export
#    XDG_CONFIG_HOME=/home/runner/.config, so every --user case that overrode only HOME produced a
#    tuple outside its fake home and the installer refused it: "user config/unit tuple is outside the
#    release-index install_layout" (hosted preprod rehearsal 35133811772, control-plane, 2026-09-16).
#    Unset once here, for all six --user cases: an execution-scoped fact the battery declares
#    instead of inheriting from the box. Control: the previous battery is red under that variable.
unset XDG_CONFIG_HOME XDG_DATA_HOME

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
scratch_parent="${OLIVARES_TEST_SCRATCH_ROOT:-$(dirname -- "$root")}"
scratch="$(mktemp -d "$scratch_parent/.olivares-service-install-test.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
passes=0
case_ok() { printf 'ok %d - %s\n' "$((passes += 1))" "$1"; }
expect_rc() {
  local want="$1" label="$2"
  shift 2
  set +e
  "$@" >"$scratch/out" 2>"$scratch/err"
  local got=$?
  set -e
  if [[ "$got" -ne "$want" ]]; then
    printf 'not ok - %s (wanted rc=%s, got rc=%s)\n' "$label" "$want" "$got" >&2
    sed -n '1,160p' "$scratch/out" >&2
    sed -n '1,160p' "$scratch/err" >&2
    exit 1
  fi
  case_ok "$label"
}

make_binary() {
  local path="$1"
  mkdir -p "$(dirname -- "$path")"
  cat >"$path" <<'FAKE'
#!/bin/sh
case "${OLIVARES_NOT_A_REAL_KEY+x}" in x) exit 1 ;; esac
exit 0
FAKE
  chmod 0755 "$path"
}

expect_rc 0 "canonical service and doctor contract" bash "$root/scripts/check-service-install.sh"
expect_rc 0 "26.10 AgentOps upgrade preserves operator edits" \
  env TMPDIR="$scratch" bash "$root/scripts/test-agentops-upgrade.sh"

dry="$scratch/dry"
mkdir -p "$scratch/home/.local/bin"
make_binary "$scratch/home/.local/bin/olivares"
expect_rc 0 "user dry-run is mutation-free" env OLIVARES_OS=linux HOME="$scratch/home" \
  /bin/sh "$root/scripts/install-service.sh" --user --init systemd \
  --binary "$scratch/home/.local/bin/olivares" --dry-run
[[ ! -e "$dry" ]] || { printf 'dry-run mutated %s\n' "$dry" >&2; exit 1; }

# Exercise the full signed second stage, not just its helper in isolation. The
# fixture archive has GoReleaser's real member layout and the fake cosign only
# controls the already-covered cryptographic boundary.
e2e="$scratch/signed-stage"
mkdir -p "$e2e/payload/scripts" "$e2e/payload/packaging/service" "$e2e/fixture" "$e2e/fakebin"
make_binary "$e2e/payload/olivares"
cp "$root/scripts/install-service.sh" "$e2e/payload/scripts/"
cp "$root/packaging/service/"* "$e2e/payload/packaging/service/"
tar -C "$e2e/payload" -czf "$e2e/fixture/olivares_1.0.0_linux_amd64.tar.gz" \
  olivares scripts/install-service.sh packaging/service
digest="$(sha256sum "$e2e/fixture/olivares_1.0.0_linux_amd64.tar.gz" | awk '{print $1}')"
printf '%s  %s\n' "$digest" olivares_1.0.0_linux_amd64.tar.gz >"$e2e/fixture/checksums.txt"
printf '%s\n' test-signature >"$e2e/fixture/checksums.txt.sig"
printf '%s\n' test-certificate >"$e2e/fixture/checksums.txt.pem"
cat >"$e2e/fakebin/curl" <<'FAKECURL'
#!/bin/sh
set -eu
url="" dest=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) dest="$2"; shift 2 ;;
    http://*|https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
[ -n "$url" ] && [ -n "$dest" ]
cp "$FIXTURE/${url##*/}" "$dest"
FAKECURL
cat >"$e2e/fakebin/cosign" <<'FAKECOSIGN'
#!/bin/sh
exit 0
FAKECOSIGN
chmod 0755 "$e2e/fakebin/curl" "$e2e/fakebin/cosign"
rendered="$e2e/olivares-install-1.0.0.sh"
bash "$root/scripts/render-release-installer.sh" 1.0.0 "$rendered"
expect_rc 0 "signed second stage installs its archived user-service adapter" \
  env FIXTURE="$e2e/fixture" HOME="$e2e/home" OLIVARES_OS=linux OLIVARES_ARCH=amd64 \
  OLIVARES_GITHUB_URL=https://fixture.invalid PATH="$e2e/fakebin:/usr/bin:/bin" \
  /bin/sh "$rendered" --version 1.0.0 --bindir "$e2e/home/.local/bin" --user --init systemd
[[ -x "$e2e/home/.local/bin/olivares" ]]
[[ -f "$e2e/home/.config/systemd/user/olivares.service" ]]
[[ -f "$e2e/home/.local/share/olivares/install-manifest.json" ]]
grep -Fq 'result-json: {"schema":"olivares.ai/service-install-result/v1"' "$scratch/out"
grep -Fq "first-boot setup: '$e2e/home/.local/bin/olivares' first-boot --new-token --data-dir '$e2e/home/.local/share/olivares'" \
  "$scratch/out"
case_ok "signed second stage leaves a machine-readable local ownership manifest"

stage="$scratch/systemd-root"
make_binary "$stage/opt/olivares/bin/olivares"
expect_rc 0 "systemd system adapter stages modes, config and manifest" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$stage" --init systemd \
  --binary /opt/olivares/bin/olivares --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env
[[ "$(stat -c '%a' "$stage/var/lib/olivares")" = 750 ]]
[[ "$(stat -c '%a' "$stage/etc/olivares/olivares.env")" = 640 ]]
[[ "$(stat -c '%a' "$stage/etc/systemd/system/olivares.service")" = 644 ]]
grep -Fq 'User=olivares' "$stage/etc/systemd/system/olivares.service"
# A system service binds a console port below 1024 (443) with one ambient capability.
grep -Fqx 'CapabilityBoundingSet=CAP_NET_BIND_SERVICE' "$stage/etc/systemd/system/olivares.service"
grep -Fqx 'AmbientCapabilities=CAP_NET_BIND_SERVICE' "$stage/etc/systemd/system/olivares.service"
grep -Fq "first-boot setup: sudo '/opt/olivares/bin/olivares' first-boot --new-token --data-dir '/var/lib/olivares'" \
  "$scratch/out"
grep -Fq 'https://127.0.0.1:8443' "$scratch/out" || true
python3 - "$stage/var/lib/olivares/install-manifest.json" <<'PY'
import json, pathlib, sys
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
assert v["schema"] == "olivares.ai/local-install/v2"
assert v["mode"] == "system" and v["init"] == "systemd"
assert {x["path"] for x in v["files"]} >= {
    "/opt/olivares/bin/olivares", "/etc/olivares/olivares.env",
    "/etc/systemd/system/olivares.service",
}
assert {x["role"] for x in v["files"]} >= {"binary", "config", "unit"}
assert v["data_dir"] == "/var/lib/olivares"
PY
case_ok "systemd manifest is machine-readable and complete"
sh "$root/scripts/render-package-systemd.sh" > "$scratch/rendered.service"
# The release packages ship this render, not the checked-in copy: systemd applies StateDirectoryMode at every start,
# and 0755 when none is set.
expect_rc 0 "the package unit render keeps the data directory private" \
  grep -qx 'StateDirectoryMode=0750' "$scratch/rendered.service"
expect_rc 0 "the package unit render exposes a runtime discovery directory" \
  grep -qx 'RuntimeDirectory=olivares' "$scratch/rendered.service"
expect_rc 0 "the package unit render sets 0755 on the runtime discovery directory" \
  grep -qx 'RuntimeDirectoryMode=0755' "$scratch/rendered.service"
# systemd applies the last RuntimeDirectoryMode= to every RuntimeDirectory=: a second line overrides
# the first (0700 then 0755 left 0755), so each unit names its directory and its mode once.
for unit in "package:$scratch/rendered.service" "installer:$stage/etc/systemd/system/olivares.service"; do
  expect_rc 0 "the ${unit%%:*} unit names RuntimeDirectory= once" \
    test "$(grep -c '^RuntimeDirectory=' "${unit#*:}")" = 1
  expect_rc 0 "the ${unit%%:*} unit names RuntimeDirectoryMode= once" \
    test "$(grep -c '^RuntimeDirectoryMode=' "${unit#*:}")" = 1
done
expect_rc 0 "the installer's unit keeps the runtime directory at 0700" \
  grep -qx 'RuntimeDirectoryMode=0700' "$stage/etc/systemd/system/olivares.service"
# The render refuses a template whose runtime directory mode it would not be the only one to set.
mini="$scratch/render-mutant"
mkdir -p "$mini/scripts" "$mini/packaging/service"
cp "$root/scripts/render-package-systemd.sh" "$mini/scripts/"
sed 's/^RuntimeDirectoryMode=0700$/&\nRuntimeDirectoryMode=0755/' "$root/packaging/service/systemd.service" \
  > "$mini/packaging/service/systemd.service"
expect_rc 1 "mutant: a template with a second RuntimeDirectoryMode= is refused by the render" \
  sh "$mini/scripts/render-package-systemd.sh"
sed '/^RuntimeDirectoryMode=0700$/d' "$root/packaging/service/systemd.service" \
  > "$mini/packaging/service/systemd.service"
expect_rc 1 "mutant: a template with no RuntimeDirectoryMode=0700 to widen is refused by the render" \
  sh "$mini/scripts/render-package-systemd.sh"
expect_rc 0 "checked-in package unit matches the template render" \
  cmp "$scratch/rendered.service" "$root/packaging/systemd/olivares.service"
# Package and archive installs use the same unit. Only the binary location and
# package-owned StateDirectory/RuntimeDirectory (and their modes) differ; all policy and command bytes must agree.
sed 's|/opt/olivares/bin/olivares|/usr/bin/olivares|g' \
  "$stage/etc/systemd/system/olivares.service" > "$scratch/installer.service"
# The package owns its state directory lines (@STATE_DIRECTORY_LINE@) and its runtime directory's
# 0755, where the installer keeps 0700: the template's one RuntimeDirectory=olivares is policy both
# units keep.
sed '/^# Generated by scripts\/render-package-systemd.sh/d; /^StateDirectory=olivares$/d; /^StateDirectoryMode=0750$/d; s/^RuntimeDirectoryMode=0755$/RuntimeDirectoryMode=0700/' \
  "$root/packaging/systemd/olivares.service" > "$scratch/package.service"
expect_rc 0 "package and installer systemd units share one template" \
  diff -u "$scratch/installer.service" "$scratch/package.service"

expect_rc 0 "systemd staging is idempotent without clobbering config" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$stage" --init systemd \
  --binary /opt/olivares/bin/olivares --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env

python3 - "$stage/var/lib/olivares/install-manifest.json" <<'PY'
import json, pathlib, sys
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
assert v["layout"] == "default", v
PY
case_ok "default tuple records the default layout"

# Custom data directory with a space: rendered quoted into the unit, recorded as
# a custom layout, idempotent, and never through a link or a shared root.
custom="$scratch/custom-root"
make_binary "$custom/usr/local/bin/olivares"
mkdir -p "$custom/srv"
expect_rc 0 "systemd system adapter admits a custom data directory with a space" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
[[ "$(stat -c '%a' "$custom/srv/olivares data")" = 750 ]]
grep -Fq 'ExecStart=/usr/local/bin/olivares serve --data-dir="/srv/olivares data" --listen=:8443' \
  "$custom/etc/systemd/system/olivares.service"
grep -Fqx 'ReadWritePaths="/srv/olivares data"' "$custom/etc/systemd/system/olivares.service"
grep -Fq 'data: /srv/olivares data (custom layout)' "$scratch/out"
python3 - "$custom/srv/olivares data/install-manifest.json" <<'PY'
import json, pathlib, sys
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
assert v["layout"] == "custom" and v["data_dir"] == "/srv/olivares data", v
assert v["manifest"] == "/srv/olivares data/install-manifest.json", v
assert {x["path"] for x in v["files"]} == {
    "/usr/local/bin/olivares", "/etc/olivares/olivares.env", "/etc/systemd/system/olivares.service",
}
PY
case_ok "custom data directory is quoted in the unit and recorded as a custom layout"
expect_rc 0 "custom layout reinstall is idempotent" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'

expect_rc 1 "mutant: top-level custom data directory is refused" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir /srv
grep -Fq 'at least two levels deep' "$scratch/err"
[[ ! -e "$custom/srv/install-manifest.json" ]]

expect_rc 1 "mutant: traversal in a data directory is refused" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir /srv/olivares/../etc
grep -Fq 'must be canonical' "$scratch/err"

expect_rc 1 "mutant: data directory containing the config path is refused" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir /etc/olivares
grep -Fq 'must not contain the installed path' "$scratch/err"

expect_rc 1 "mutant: absent parent of a custom data directory is not created under privilege" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir /data/nested/olivares
grep -Fq 'parent of the custom data directory does not exist' "$scratch/err"
[[ ! -e "$custom/data" ]]

mkdir -p "$custom/real-target"
chmod 0700 "$custom/real-target"
ln -s "$custom/real-target" "$custom/srv/linked"
expect_rc 1 "mutant: symlink component in a custom data path is refused" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir /srv/linked/olivares
grep -Fq 'symbolic link' "$scratch/err"
[[ "$(stat -c '%a' "$custom/real-target")" = 700 ]]
[[ ! -e "$custom/real-target/olivares" ]]

expect_rc 1 "mutant: unit-unsafe character in a data path is refused" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares%i'
grep -Fq 'unsafe for a service definition' "$scratch/err"

# The normal install runs Node tools and exposes chosen project folders. The
# product's session launcher applies the per-folder boundary.
unit="$stage/etc/systemd/system/olivares.service"
for directive in ProtectSystem=full ProtectHome=false PrivateTmp=false MemoryDenyWriteExecute=false; do
  grep -Fqx "$directive" "$unit"
done
if grep -vqFx 'BindPaths=-/dev/net/tun' <(grep '^BindPaths=' "$unit"); then
  printf 'default unit gained a folder-specific bind mount\n' >&2; exit 1
fi
grep -Fqx 'BindPaths=-/dev/net/tun' "$unit"
grep -Fqx 'DeviceAllow=/dev/net/tun rw' "$unit"
grep -Fqx 'SystemCallFilter=@system-service landlock_create_ruleset landlock_add_rule landlock_restrict_self' "$unit"
grep -Fqx 'RestrictNamespaces=user net mnt pid ipc uts' "$unit"
grep -Fqx 'SystemCallFilter=mount' "$unit"
grep -Fqx 'SystemCallFilter=pivot_root umount2' "$unit"
case_ok "default unit supports Node and chosen folders without a second installer"

# Engine upgrade: the adapter rewrites the manifest and must carry the AgentOps
# records the co-deployment installer added, after validating them.
python3 - "$custom/srv/olivares data/install-manifest.json" <<'PY'
import pathlib, sys
path = pathlib.Path(sys.argv[1])
text = path.read_text(encoding="utf-8")
text = text.replace('  "config": "/etc/olivares/olivares.env",\n',
                    '  "config": "/etc/olivares/olivares.env",\n  "workspace_dir": "/mnt/work spaces",\n', 1)
text = text.replace('"role": "unit", "mode": "0644", "managed": true}\n',
                    '"role": "unit", "mode": "0644", "managed": true},\n'
                    '    {"path": "/etc/systemd/system/olivares.service.d/agentops.conf", "role": "dropin", "mode": "0644", "managed": true},\n'
                    '    {"path": "/etc/olivares/agentops.env", "role": "runtime-env", "mode": "0640", "managed": false}\n', 1)
path.write_text(text, encoding="utf-8")
PY
expect_rc 0 "adapter rerun carries validated workspace and AgentOps roles" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
python3 - "$custom/srv/olivares data/install-manifest.json" <<'PY'
import json, pathlib, sys
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
assert v["layout"] == "custom" and v["workspace_dir"] == "/mnt/work spaces", v
roles = {x["role"]: x for x in v["files"]}
assert set(roles) == {"binary", "config", "unit", "dropin", "runtime-env"}, roles
assert roles["dropin"]["path"] == "/etc/systemd/system/olivares.service.d/agentops.conf" and roles["dropin"]["managed"] is True
assert roles["runtime-env"]["path"] == "/etc/olivares/agentops.env" and roles["runtime-env"]["managed"] is False
assert v["account"]["user_created"] is False  # offline root never creates accounts
PY
case_ok "carried records are exact and the layout stays custom"

tamper="$custom/srv/olivares data/install-manifest.json"
cp "$tamper" "$scratch/manifest.good"
sed -i 's|"workspace_dir": "/mnt/work spaces"|"workspace_dir": "/mnt/../etc"|' "$tamper"
expect_rc 1 "mutant: a non-canonical recorded workspace is refused, not carried" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
grep -Fq 'must be canonical' "$scratch/err"
cp "$scratch/manifest.good" "$tamper"
sed -i 's|olivares.service.d/agentops.conf", "role": "dropin"|other.service.d/agentops.conf", "role": "dropin"|' "$tamper"
expect_rc 1 "mutant: a recorded drop-in outside this unit is refused, not carried" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
grep -Fq 'records an AgentOps drop-in at' "$scratch/err"
cp "$scratch/manifest.good" "$tamper"
sed -i 's|/etc/olivares/agentops.env", "role": "runtime-env"|/etc/other/agentops.env", "role": "runtime-env"|' "$tamper"
expect_rc 1 "mutant: a recorded runtime env beside another config is refused, not carried" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
grep -Fq 'records an AgentOps runtime env at' "$scratch/err"
cp "$scratch/manifest.good" "$tamper"

# R4. The record is JSON, so the same document written another way must carry the same
# meaning; and what cannot be carried is refused with the record and the reason named,
# never dropped in silence. Each presentation below is produced FROM the record on disk,
# so it is byte-different and semantically identical to the one before it.
carry_rerun() {
  expect_rc "$1" "$2" \
    env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
    /bin/sh "$root/scripts/install-service.sh" --system --root "$custom" --init systemd \
    --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
}

python3 - "$tamper" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
p.write_text(json.dumps(json.loads(p.read_text(encoding="utf-8")), separators=(",", ":")), encoding="utf-8")
PY
carry_rerun 0 "a compact record carries the same workspace and roles"
python3 - "$tamper" <<'PY'
import json, pathlib, sys
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
assert v["mode"] == "system" and v["init"] == "systemd" and v["layout"] == "custom", v
assert v["workspace_dir"] == "/mnt/work spaces", v
roles = {x["role"]: x for x in v["files"]}
assert set(roles) == {"binary", "config", "unit", "dropin", "runtime-env"}, roles
assert roles["dropin"]["managed"] is True and roles["runtime-env"]["managed"] is False, roles
assert v["account"]["user"] == "olivares" and v["account"]["user_created"] is False, v
PY
case_ok "a compact previous record keeps the install mode, account and every carried flag"
[[ "$(stat -c '%a' "$tamper")" = 640 ]]
case_ok "and the rewritten manifest keeps the system mode's own permissions"

python3 - "$tamper" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
d = json.loads(p.read_text(encoding="utf-8"))
rows = ['  %s : %s' % (json.dumps(k), json.dumps(v)) for k, v in reversed(list(d.items())) if k != "files"]
entries = []
for f in d["files"]:
    fields = ',\n'.join('      %s: %s' % (json.dumps(a), json.dumps(b)) for a, b in reversed(list(f.items())))
    entries.append('    {\n' + fields + '\n    }')
rows.append('  "files": [\n' + ',\n'.join(entries) + '\n  ]')
p.write_text('{\n' + ',\n'.join(rows) + '\n}\n', encoding="utf-8")
PY
carry_rerun 0 "a reordered, multi-line record carries the same workspace and roles"
grep -Fq '"workspace_dir": "/mnt/work spaces"' "$tamper"
[[ "$(grep -c '"role": "dropin"' "$tamper")" = 1 ]]
cp "$tamper" "$scratch/manifest.reordered"

python3 - "$tamper" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
p.write_text(p.read_text(encoding="utf-8").replace('{', '{"data_dir": "/srv/olivares data", ', 1), encoding="utf-8")
PY
carry_rerun 1 "mutant: a duplicated key is refused, not resolved by last-one-wins"
grep -Fq 'duplicate key' "$scratch/err"

cp "$scratch/manifest.reordered" "$tamper"
python3 - "$tamper" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
d = json.loads(p.read_text(encoding="utf-8"))
d["workspace_dir"] = ["/mnt/work spaces"]
p.write_text(json.dumps(d), encoding="utf-8")
PY
carry_rerun 1 "mutant: a field of the wrong type is refused"
grep -Fq '"workspace_dir" must be a string' "$scratch/err"

cp "$scratch/manifest.reordered" "$tamper"
python3 - "$tamper" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
d = json.loads(p.read_text(encoding="utf-8"))
d["extra_field"] = "x"
p.write_text(json.dumps(d), encoding="utf-8")
PY
carry_rerun 1 "mutant: an unknown field is refused, because the engine refuses it too"
grep -Fq 'unexpected field "extra_field"' "$scratch/err"

cp "$scratch/manifest.reordered" "$tamper"
python3 - "$tamper" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
d = json.loads(p.read_text(encoding="utf-8"))
d["files"].append({"path": "/etc/systemd/system/olivares.service.d/agentops.conf",
                   "role": "dropin", "mode": "0644", "managed": True})
p.write_text(json.dumps(d), encoding="utf-8")
PY
carry_rerun 1 "mutant: a duplicated drop-in record is refused however it is presented"
grep -Fq 'records more than one AgentOps drop-in' "$scratch/err"

cp "$scratch/manifest.reordered" "$tamper"
python3 - "$tamper" <<'PY'
import json, pathlib, sys
p = pathlib.Path(sys.argv[1])
d = json.loads(p.read_text(encoding="utf-8"))
d["data_dir"] = "/srv/other"
p.write_text(json.dumps(d), encoding="utf-8")
PY
carry_rerun 1 "mutant: a record owning another data directory is refused"
grep -Fq 'owns data directory /srv/other' "$scratch/err"

cp "$scratch/manifest.reordered" "$tamper"
python3 - "$tamper" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
p.write_text(p.read_text(encoding="utf-8").rstrip() + " trailing\n", encoding="utf-8")
PY
carry_rerun 1 "mutant: trailing content after the document is refused"
grep -Fq 'trailing content' "$scratch/err"

cp "$scratch/manifest.good" "$tamper"
carry_rerun 0 "the producer's own presentation still carries, unchanged"

# The normal unit does not mask home or temporary folders, including data paths
# with spaces or colons. No service restart/bind-mount override is needed when a
# user selects another session folder.
location_index=0
for location in /home/olivares/data /tmp/olivares '/var/tmp/olivares estate' '/tmp/olivares:estate'; do
  location_index=$((location_index + 1))
  folder_root="$scratch/folder-root-$location_index"
  make_binary "$folder_root/usr/local/bin/olivares"
  mkdir -p "$folder_root$(dirname "$location")"
  expect_rc 0 "chosen directory $location remains visible" \
    env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
    /bin/sh "$root/scripts/install-service.sh" --system --root "$folder_root" --init systemd \
    --binary /usr/local/bin/olivares --data-dir "$location"
  folder_unit="$folder_root/etc/systemd/system/olivares.service"
  for directive in ProtectSystem=full ProtectHome=false PrivateTmp=false MemoryDenyWriteExecute=false; do
    grep -Fqx "$directive" "$folder_unit"
  done
  if grep -vqFx 'BindPaths=-/dev/net/tun' <(grep '^BindPaths=' "$folder_unit"); then
    printf 'chosen folder still needs a bind mount\n' >&2; exit 1
  fi
  case "$location" in
    *' '*) grep -Fqx "ReadWritePaths=\"$location\"" "$folder_unit" ;;
    *) grep -Fqx "ReadWritePaths=$location" "$folder_unit" ;;
  esac
done
home_root="$scratch/folder-root-1"

user_tmp_root="$scratch/user-tmp-root"
user_home="$scratch/user-tmp-home"
mkdir -p "$user_tmp_root/tmp" "$user_home/.local/bin"
make_binary "$user_tmp_root$user_home/.local/bin/olivares"
expect_rc 0 "a user service keeps chosen temporary folders visible" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" HOME="$user_home" \
  /bin/sh "$root/scripts/install-service.sh" --user --root "$user_tmp_root" --init systemd \
  --binary "$user_home/.local/bin/olivares" --data-dir /tmp/user-estate
user_unit="$user_tmp_root$user_home/.config/systemd/user/olivares.service"
grep -Fqx 'NoNewPrivileges=true' "$user_unit"
grep -Fqx 'RestrictNamespaces=user net mnt pid ipc uts' "$user_unit"
grep -Fqx 'SystemCallFilter=mount' "$user_unit"
grep -Fqx 'SystemCallFilter=seccomp' "$user_unit"
grep -Fqx 'SystemCallErrorNumber=EPERM' "$user_unit"
grep -Fqx 'UMask=0027' "$user_unit"
# Offline --root staging with unknown target systemd version selects the reduced
# user-unit profile (retaining ProtectSystem=full, ProtectHome=false, PrivateTmp=false,
# BindPaths, DeviceAllow, RestrictNamespaces, SystemCallFilter, UMask while omitting
# the 4 systemd-252-incompatible directives) and strips root '+'/'!' prefixes from Exec*.
grep -Fqx 'ProtectSystem=full' "$user_unit"
grep -Fqx 'ProtectHome=false' "$user_unit"
grep -Fqx 'PrivateTmp=false' "$user_unit"
grep -Fqx 'BindPaths=-/dev/net/tun' "$user_unit"
grep -Fqx 'DeviceAllow=/dev/net/tun rw' "$user_unit"
if grep -Eq '^Exec[A-Za-z]*=[-@:!+]*[+!]' "$user_unit"; then
  printf 'user unit kept root +/! prefix on Exec* directive\n' >&2
  exit 1
fi

expect_rc 1 "mutant: data directory under /proc is refused as an API file system" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$home_root" --init systemd \
  --binary /usr/local/bin/olivares --data-dir /proc/olivares
grep -Fq 'API file system' "$scratch/err"
[[ ! -e "$home_root/proc/olivares" ]]

openrc="$scratch/openrc-root"
make_binary "$openrc/usr/local/bin/olivares"
expect_rc 0 "OpenRC adapter stages an executable init script" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$openrc" --init openrc \
  --binary /usr/local/bin/olivares --data-dir /var/lib/olivares \
  --config /etc/olivares/olivares.env
[[ "$(stat -c '%a' "$openrc/etc/init.d/olivares")" = 755 ]]
grep -Fq 'command_user="olivares:olivares"' "$openrc/etc/init.d/olivares"
grep -Fq "sed -n '/FIRST-BOOT SETUP/,/========================/p' '/var/lib/olivares/olivares.log'" \
  "$scratch/out"
case_ok "OpenRC unit binds the service account"
openrc_custom="$scratch/openrc-custom-root"
make_binary "$openrc_custom/usr/local/bin/olivares"
mkdir -p "$openrc_custom/srv"
expect_rc 0 "OpenRC adapter admits a custom data directory" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$openrc_custom" --init openrc \
  --binary /usr/local/bin/olivares --data-dir /srv/olivares
grep -Fq 'command_args_base="serve --data-dir=/srv/olivares --listen' "$openrc_custom/etc/init.d/olivares"
# The base is a witness only because the unit copies it into command_args, the
# assignment OpenRC runs: at top level and again with the extra flags in
# start_pre. A template that stops copying would still pass the grep above.
grep -Fqx 'command_args="$command_args_base"' "$openrc_custom/etc/init.d/olivares"
grep -Fq 'command_args="$command_args_base $olivares_extra_args"' "$openrc_custom/etc/init.d/olivares"
case_ok "OpenRC custom unit copies command_args_base into the command_args OpenRC runs"
python3 - "$openrc_custom/srv/olivares/install-manifest.json" <<'PY'
import json, pathlib, sys
v = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
assert v["layout"] == "custom" and v["init"] == "openrc" and v["data_dir"] == "/srv/olivares", v
PY
expect_rc 1 "mutant: OpenRC cannot represent a data directory with a space" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$openrc_custom" --init openrc \
  --binary /usr/local/bin/olivares --data-dir '/srv/olivares data'
grep -Fq 'openrc paths may not contain spaces' "$scratch/err"

launchd="$scratch/launchd-root"
make_binary "$launchd/Users/demo/.local/bin/olivares"
expect_rc 0 "launchd user adapter stages plist and wrapper" \
  env OLIVARES_OS=darwin OLIVARES_ASSET_ROOT="$root" HOME=/Users/demo \
  /bin/sh "$root/scripts/install-service.sh" --user --root "$launchd" --init launchd \
  --binary /Users/demo/.local/bin/olivares --data-dir '/Users/demo/Library/Application Support/Olivares' \
  --config /Users/demo/Library/Preferences/dev.olivares.olivares.env
plist="$launchd/Users/demo/Library/LaunchAgents/dev.olivares.olivares.plist"
wrapper="$launchd/Users/demo/Library/Application Support/Olivares/launchd-run.sh"
[[ "$(stat -c '%a' "$plist")" = 644 && "$(stat -c '%a' "$wrapper")" = 755 ]]
grep -Fq '<string>Background</string>' "$plist"
grep -Fq "sed -n '/FIRST-BOOT SETUP/,/========================/p' '/Users/demo/Library/Application Support/Olivares/olivares.log'" \
  "$scratch/out"
/bin/sh -n "$wrapper"
grep -Fq "export \"\$line\"" "$wrapper"
if grep -Eq '(^|[[:space:]])(\.|source)[[:space:]]+.*config' "$wrapper"; then
  printf 'launchd wrapper executes the config as shell code\n' >&2
  exit 1
fi
case_ok "launchd plist is background-scoped"

printf '%s\n' '# mutant: stale wrapper' >"$wrapper"
expect_rc 1 "mutant: launchd wrapper drift is never preserved" \
  env OLIVARES_OS=darwin OLIVARES_ASSET_ROOT="$root" HOME=/Users/demo \
  /bin/sh "$root/scripts/install-service.sh" --user --root "$launchd" --init launchd \
  --binary /Users/demo/.local/bin/olivares --data-dir '/Users/demo/Library/Application Support/Olivares' \
  --config /Users/demo/Library/Preferences/dev.olivares.olivares.env
grep -Fq 'refusing to replace existing launchd wrapper' "$scratch/err"

unsafe="$scratch/unsafe-root"
make_binary "$unsafe/opt/olivares"
mkdir -p "$unsafe/var/lib/olivares"
chmod 0777 "$unsafe/var/lib/olivares"
expect_rc 1 "mutant: unsafe pre-existing data mode is refused" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$unsafe" --init systemd \
  --binary /opt/olivares --data-dir /var/lib/olivares --config /etc/olivares/olivares.env
grep -Fq 'existing system data directory mode is 777' "$scratch/err"
[[ ! -e "$unsafe/etc/systemd/system/olivares.service" ]]

badcfg="$scratch/bad-config-root"
make_binary "$badcfg/opt/olivares"
mkdir -p "$badcfg/etc/olivares"
printf '%s\n' 'OLIVARES_NOT_A_REAL_KEY=do-not-print' >"$badcfg/etc/olivares/olivares.env"
chmod 0640 "$badcfg/etc/olivares/olivares.env"
expect_rc 1 "mutant: unknown config key refuses before unit creation" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$badcfg" --init systemd \
  --binary /opt/olivares --data-dir /var/lib/olivares --config /etc/olivares/olivares.env
grep -Fq 'unrecognized key: OLIVARES_NOT_A_REAL_KEY' "$scratch/err"
if grep -Fq 'do-not-print' "$scratch/out" "$scratch/err"; then
  printf 'config refusal disclosed a value\n' >&2
  exit 1
fi
[[ ! -e "$badcfg/etc/systemd/system/olivares.service" ]]

expect_rc 1 "offline root can never start a host service" \
  env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
  /bin/sh "$root/scripts/install-service.sh" --system --root "$stage" --init systemd \
  --binary /opt/olivares/bin/olivares --start
grep -Fq -- '--start cannot target an offline --root' "$scratch/err"

if [[ "$(id -u)" -ne 0 ]]; then
	  expect_rc 1 "system installation never escalates privileges implicitly" \
	    env OLIVARES_OS=linux OLIVARES_ASSET_ROOT="$root" \
	    /bin/sh "$root/scripts/install-service.sh" --system --init systemd \
	    --binary /opt/olivares/bin/olivares
  grep -Fq 'requires uid 0; this script never invokes sudo' "$scratch/err"
fi

# --start: the bounded first-boot wait and the local diagnosis it surfaces.
#
# The init manager, every request, the sleep and the clock are fixtures on PATH,
# so these cases execute the real --start branch of the adapter without touching
# this host's service manager or its network. HOME, the data directory and the
# unit all live inside the scratch tree.
#
# The fixture clock is coherent rather than free-running: `date` only READS it,
# and it advances exactly when something takes time — a request by its own
# duration, clipped to the --max-time the adapter passed, and a sleep by its
# argument. That is what lets a case place a response on either side of the
# deadline without the battery spending those seconds.
start_binary() {
  local path="$1" support="$2"
  mkdir -p "$(dirname -- "$path")"
  {
    printf '%s\n' '#!/bin/sh'
    printf '%s\n' 'case "${OLIVARES_NOT_A_REAL_KEY+x}" in x) exit 1 ;; esac'
    printf '%s\n' 'case "$1" in'
    printf '%s\n' '  readyz)'
    if [[ "$support" = legacy ]]; then
      printf '%s\n' '    printf '"'"'Error: unknown command "readyz" for "olivares"\n'"'"' >&2; exit 1 ;;'
    else
      printf '%s\n' '    case "$2" in --help) exit 0 ;; esac'
      printf '%s\n' '    printf '"'"'not ready: https://127.0.0.1:8443/readyz returned HTTP 503\n'"'"' >&2'
      printf '%s\n' '    printf '"'"'diagnosis: first-boot setup is blocked: no cross-tenant admin database pool.\n'"'"' >&2'
      printf '%s\n' '    printf '"'"'remedy: provision the admin role in deploy/postgres/README.md and restart.\n'"'"' >&2'
      printf '%s\n' '    exit 1 ;;'
    fi
    printf '%s\n' 'esac'
    printf '%s\n' 'exit 0'
  } >"$path"
  chmod 0755 "$path"
}

start_fixture() {
  local name="$1" support="$2"
  local dir="$scratch/$name"
  mkdir -p "$dir/fakebin" "$dir/home/.local/bin" "$dir/home/.local/share/olivares"
  chmod 700 "$dir/home/.local/share/olivares"
  printf '%s\n' 'not-a-real-certificate' >"$dir/home/.local/share/olivares/tls.crt"
  start_binary "$dir/home/.local/bin/olivares" "$support"
  cat >"$dir/fakebin/systemctl" <<'FAKESYSTEMCTL'
#!/bin/sh
case "$1" in --version) printf 'systemd 257 (257.13-1)\n'; exit 0 ;; esac
printf 'systemctl %s\n' "$*" >>"$INIT_LOG"
exit 0
FAKESYSTEMCTL
  # The fixture answers with a real readiness body carrying a secret, so the
  # battery can prove the adapter never puts a response body on an operator's
  # terminal: if anyone drops the >/dev/null, that body is what would appear.
  #
  # CURL_SECONDS is the request's own duration and is clipped to --max-time, the
  # way a real curl aborts. CURL_EXTRA_SECONDS is an UNCLIPPED step applied after
  # the CURL_EXTRA_ON-th request: a forward clock step or an overrun, which is
  # how a response can still arrive after the deadline it was clipped to.
  cat >"$dir/fakebin/curl" <<'FAKECURL2'
#!/bin/sh
set -eu
printf '%s\n' "curl $*" >>"$REQUEST_LOG"
max_time=0
prev=""
for arg in "$@"; do
  case "$prev" in --max-time) max_time="$arg" ;; esac
  prev="$arg"
done
spent="${CURL_SECONDS:-0}"
[ "$max_time" -eq 0 ] || [ "$spent" -le "$max_time" ] || spent="$max_time"
extra=0
if [ "$(grep -c . "$REQUEST_LOG")" -eq "${CURL_EXTRA_ON:-0}" ]; then
  extra="${CURL_EXTRA_SECONDS:-0}"
fi
now="$(cat "$CLOCK_FILE")"
printf '%s\n' "$((now + spent + extra))" >"$CLOCK_FILE"
printf '{"status":"setup_blocked","code":"cross_tenant_admin_pool_not_configured","d":"PGPASSWORD=installer-body-secret"}\n'
exit "${CURL_RC:-0}"
FAKECURL2
  cat >"$dir/fakebin/sleep" <<'FAKESLEEP'
#!/bin/sh
now="$(cat "$CLOCK_FILE")"
printf '%s\n' "$((now + ${1:-0}))" >"$CLOCK_FILE"
exit 0
FAKESLEEP
  cat >"$dir/fakebin/date" <<'FAKEDATE'
#!/bin/sh
[ "$1" = "+%s" ] || exec /bin/date "$@"
cat "$CLOCK_FILE"
FAKEDATE
  # logind: LINGER is the account's answer (yes by default), LINGER_GRANT=yes makes the
  # account's own enable-linger succeed. The host's own logind is never asked.
  cat >"$dir/fakebin/loginctl" <<'FAKELOGINCTL'
#!/bin/sh
printf 'loginctl %s\n' "$*" >>"$INIT_LOG"
state="${INIT_LOG%/*}/linger"
case "$*" in
  "show-user "*" --property=Linger --value") cat "$state" 2>/dev/null || printf '%s\n' "${LINGER:-yes}" ;;
  "--no-ask-password enable-linger "*)
    [ "${LINGER_GRANT:-no}" = yes ] || { printf 'Could not enable linger: Access denied\n' >&2; exit 1; }
    printf 'yes\n' >"$state" ;;
esac
exit 0
FAKELOGINCTL
  chmod 0755 "$dir/fakebin/systemctl" "$dir/fakebin/curl" "$dir/fakebin/sleep" "$dir/fakebin/date" "$dir/fakebin/loginctl"
  printf '%s\n' 1700000000 >"$dir/clock"
  printf '%s\n' "$dir"
}

start_env() {
  local dir="$1" rc="$2" seconds="$3" extra="$4" extra_on="$5"
  printf '%s\n' "HOME=$dir/home" "OLIVARES_OS=linux" "OLIVARES_ASSET_ROOT=$root" \
    "PATH=$dir/fakebin:$PATH" "INIT_LOG=$dir/init.log" "REQUEST_LOG=$dir/requests.log" \
    "CLOCK_FILE=$dir/clock" "CURL_RC=$rc" "CURL_SECONDS=$seconds" \
    "CURL_EXTRA_SECONDS=$extra" "CURL_EXTRA_ON=$extra_on"
}

start_run() {
  local dir="$1" want="$2" label="$3" rc="$4" seconds="$5" extra="$6" extra_on="$7"
  : >"$dir/requests.log"
  expect_rc "$want" "$label" \
    env $(start_env "$dir" "$rc" "$seconds" "$extra" "$extra_on") \
    /bin/sh "$root/scripts/install-service.sh" --user --init systemd \
    --binary "$dir/home/.local/bin/olivares" --start
}

request_count() { grep -c . "$1/requests.log"; }
# max_time_of <dir> <n> — the --max-time the adapter passed on its n-th request.
max_time_of() {
  sed -n "${2}p" "$1/requests.log" | sed 's/.*--max-time \([0-9][0-9]*\).*/\1/'
}
window="first-boot --new-token --data-dir"

# Case 1 — positive control. A first boot that answers must still install, start
# and report success, with no failure diagnosis anywhere in its output.
healthy="$(start_fixture start-healthy modern)"
start_run "$healthy" 0 "a first boot that answers is started and reported without a diagnosis" 0 0 0 0
grep -Fq 'result-json: {"schema":"olivares.ai/service-install-result/v1","mode":"user","init":"systemd","started":true' \
  "$scratch/out"
grep -Fq 'systemctl --user enable --now olivares' "$healthy/init.log"
grep -Fq "$window" "$scratch/out"
grep -Eq '^open the console: https://[^ /]+:8443/setup$' "$scratch/out"
grep -Fq 'first boot: /livez and /readyz healthy after 0s (1 attempt(s), bounded at 180 attempts and 180s)' "$scratch/out"
grep -Fq '/livez' "$healthy/requests.log"
grep -Fq '/readyz' "$healthy/requests.log"
[[ "$(request_count "$healthy")" -eq 2 ]]
if grep -Fq 'local readiness diagnosis' "$scratch/out" "$scratch/err"; then
  printf 'a healthy first boot printed a failure diagnosis\n' >&2
  exit 1
fi
case_ok "a healthy first boot needs exactly one attempt over both endpoints"

# A user service runs only while its user manager runs: an account that already lingers is left
# alone; one that does not asks logind itself, without a password prompt; one logind refuses is
# told the one root command, and the install still succeeds.
grep -Fq 'loginctl show-user' "$healthy/init.log"
if grep -Fq 'enable-linger' "$healthy/init.log" "$scratch/out" "$scratch/err"; then
  printf 'an account that lingers was asked to linger again\n' >&2
  exit 1
fi
lingered="$(start_fixture start-linger-granted modern)"
LINGER=no LINGER_GRANT=yes start_run "$lingered" 0 "an account that may linger is made to" 0 0 0 0
grep -Fq "loginctl --no-ask-password enable-linger $(id -un)" "$lingered/init.log"
grep -Fq 'now starts at boot and outlives a sign-out' "$scratch/out"
refused="$(start_fixture start-linger-refused modern)"
LINGER=no start_run "$refused" 0 "an account logind refuses is told the root command" 0 0 0 0
grep -Fq "keep its user manager running with: sudo loginctl enable-linger $(id -un)" "$scratch/err"
case_ok "a user service's account lingers, or is told the one root command that makes it"

# Every request carries its own connect and total limit, and with the whole
# budget left those are the configured values. Read from the fixture's argv log,
# not from the source: a flag counted in a file is not a flag passed to a process.
while IFS= read -r request; do
  case "$request" in
    *"--connect-timeout 2"*"--max-time 5"*) ;;
    *) printf 'a first-boot request ran unbounded: %s\n' "$request" >&2; exit 1 ;;
  esac
done <"$healthy/requests.log"
case_ok "with the whole budget left, a request carries the configured connect and total limit"

# Case 2 — the attempt bound. Requests fail instantly, so only the 1s sleep moves
# the clock and the attempt cap is what must stop the loop.
capped="$(start_fixture start-attempt-capped modern)"
start_run "$capped" 1 "a first boot that never answers stops at its attempt bound and diagnoses locally" 1 0 0 0
grep -Fq 'gave up after 180 attempt(s)' "$scratch/err"
grep -Fq 'bounded at 180 attempts and 180s' "$scratch/err"
grep -Fq 'left exactly as installed and nothing was rolled back' "$scratch/err"
[[ "$(request_count "$capped")" -eq 180 ]]
grep -Fq 'local readiness diagnosis (one 5s probe, separate from the wait above):' "$scratch/err"
grep -Fq '  diagnosis: first-boot setup is blocked' "$scratch/err"
grep -Fq '  remedy: provision the admin role' "$scratch/err"
grep -Fq "$window" "$scratch/err"
if grep -Fq 'installer-body-secret' "$scratch/out" "$scratch/err"; then
  printf 'the installer printed a readiness response body\n' >&2
  exit 1
fi
if grep -Fq "$window" "$scratch/out"; then
  printf 'a failed first boot printed the success output\n' >&2
  exit 1
fi
case_ok "the failed first boot surfaced the binary's local verdict and no response body"

[[ -f "$capped/home/.config/systemd/user/olivares.service" ]]
[[ -f "$capped/home/.config/olivares/olivares.env" ]]
[[ -f "$capped/home/.local/share/olivares/install-manifest.json" ]]
[[ -f "$capped/home/.local/share/olivares/tls.crt" ]]
grep -Fq 'systemctl --user enable --now olivares' "$capped/init.log"
if grep -Eq 'disable|stop|reset-failed' "$capped/init.log"; then
  printf 'a failed first boot withdrew the service it had started\n' >&2
  exit 1
fi
case_ok "a failed first boot preserves the unit, config, data and started service"

# Case 3 — the wall-clock bound, and the clip that enforces it. Each request
# costs 2s and each sleep 1s, so the remaining budget walks 180, 177 … 3: the last
# request must be clipped to the 3s that are left, not the configured 5, and the
# wait must land ON the deadline rather than past it.
timed="$(start_fixture start-deadline modern)"
start_run "$timed" 1 "a first boot that outlasts the deadline stops on wall clock, not on attempts" 1 2 0 0
grep -Fq 'gave up after 61 attempt(s) over 180s' "$scratch/err"
grep -Fq 'bounded at 180 attempts and 180s' "$scratch/err"
[[ "$(request_count "$timed")" -eq 60 ]]
[[ "$(max_time_of "$timed" 60)" -eq 3 ]]
case_ok "the wall-clock deadline ends the wait on the deadline, with the last request clipped to it"

# No request may be issued with --max-time 0: curl reads that as NO timeout, so a
# clip that reaches zero would silently unbound the very request it was bounding.
while IFS= read -r request; do
  case "$request" in
    *"--max-time 0"*|*"--connect-timeout 0"*)
      printf 'a clipped first-boot request was unbounded by a zero limit: %s\n' "$request" >&2
      exit 1 ;;
  esac
done <"$timed/requests.log"
case_ok "a clipped limit never reaches the zero curl reads as no timeout"

# Case 4 — the deadline is consulted before EACH request, not once per attempt.
# The first request succeeds and a clock step carries the wait past its end; the
# second must never be issued.
crossed="$(start_fixture start-boundary-crossed modern)"
start_run "$crossed" 1 "a wait that ends mid-attempt issues no further request" 0 0 181 1
[[ "$(request_count "$crossed")" -eq 1 ]]
grep -Fq '/livez' "$crossed/requests.log"
if grep -Fq '/readyz' "$crossed/requests.log"; then
  printf 'a request was issued after the wait had ended\n' >&2
  exit 1
fi
grep -Fq 'bounded at 180 attempts and 180s' "$scratch/err"
[[ -f "$crossed/home/.config/systemd/user/olivares.service" ]]
case_ok "the remaining budget is read before each request, not once per attempt"

# Case 5 — a success that arrives after the deadline is a late answer, not this
# wait's result. Both endpoints answer 200; the clock steps past the end during
# the second. Accepting it would report an unready deployment as healthy.
late="$(start_fixture start-late-success modern)"
start_run "$late" 1 "a success that lands after the deadline is refused, not reported healthy" 0 0 181 2
[[ "$(request_count "$late")" -eq 2 ]]
grep -Fq 'after the 180s wait had ended' "$scratch/err"
grep -Fq 'left exactly as installed and nothing was rolled back' "$scratch/err"
if grep -Fq 'result-json' "$scratch/out"; then
  printf 'a late answer was reported as a completed installation\n' >&2
  exit 1
fi
[[ -f "$late/home/.config/systemd/user/olivares.service" ]]
[[ -f "$late/home/.local/share/olivares/install-manifest.json" ]]
case_ok "a late answer is refused while the installed state is preserved"

# Case 6 — an older installed binary has no readyz subcommand. The adapter says
# so and names what to read; it never invents a diagnosis from a probe it could
# not run, and the failure and the installed state are unchanged.
legacy="$(start_fixture start-legacy-binary legacy)"
start_run "$legacy" 1 "an older installed binary is named, not guessed at" 1 0 0 0
grep -Fq "this build has no 'olivares readyz' subcommand" "$scratch/err"
grep -Fq "$window" "$scratch/err"
grep -Fq 'left exactly as installed and nothing was rolled back' "$scratch/err"
if grep -Fq 'local readiness diagnosis (one ' "$scratch/err"; then
  printf 'an older binary produced a diagnosis it cannot have measured\n' >&2
  exit 1
fi
[[ -f "$legacy/home/.config/systemd/user/olivares.service" ]]
case_ok "an older binary falls back without fabricating a verdict"

make_mutant() {
  local dest="$scratch/$1"
  mkdir -p "$dest/scripts" "$dest/packaging/service" "$dest/cmd/olivares" "$dest/docs"
  cp "$root/.goreleaser.yaml" "$dest/.goreleaser.yaml"
  cp "$root/scripts/install.sh" "$root/scripts/install-bootstrap.sh" \
    "$root/scripts/install-service.sh" "$dest/scripts/"
  cp "$root/packaging/service/"* "$dest/packaging/service/"
  cp "$root/RELEASE-VERSION" "$root/CHANGELOG.md" "$dest/"
  cp "$root/cmd/olivares/cmd_doctor.go" "$root/cmd/olivares/main.go" "$dest/cmd/olivares/"
  cp "$root/docs/RELEASE-INSTALLER.md" "$dest/docs/"
  cp -R "$root/packaging/systemd" "$dest/packaging/"
  cp "$root/INSTALL.md" "$dest/"
  local docs=docs-site/src/content/docs page
  for page in install-from-packages run-claude-code-with-olivares self-hosting; do
    (cd "$root" && cp --parents "$docs/how-to/$page.md" "$docs"/[a-z][a-z]/how-to/"$page.md" "$dest/")
  done
  printf '%s\n' "$dest"
}

# A mutant is red only if the unmutated copy is green.
mutant="$(make_mutant control)"
expect_rc 0 "control: an unmutated copy of the contract is green" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

# expect_docs_red <rc> <label> <expected finding>: the docs check names the variant.
expect_docs_red() {
  expect_rc "$1" "$2" env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"
  grep -Fq -- "$3" "$scratch/err" || { printf 'not ok - %s: missing "%s"\n' "$2" "$3" >&2; exit 1; }
}

mutant="$(make_mutant docs-protecthome)"
sed -i 's/`ProtectHome=false`/`ProtectHome=true`/' \
  "$mutant/docs-site/src/content/docs/how-to/install-from-packages.md"
expect_docs_red 1 "mutant: install docs that claim ProtectHome=true are red" \
  'install-from-packages.md: `ProtectHome=true`, unit sets'

mutant="$(make_mutant docs-bare-directive)"
sed -i '0,/`MemoryDenyWriteExecute=false`/s//`MemoryDenyWriteExecute`/' \
  "$mutant/docs-site/src/content/docs/de/how-to/install-from-packages.md"
expect_docs_red 1 "mutant: a translated page naming a relaxed directive as on is red" \
  'de/how-to/install-from-packages.md: bare `MemoryDenyWriteExecute` reads as on'

# INSTALL.md names no directive; one it does name is read against the packages' unit.
mutant="$(make_mutant docs-install-md)"
printf '\nThe unit sets `ProtectHome=true`.\n' >>"$mutant/INSTALL.md"
expect_docs_red 1 "mutant: INSTALL.md that claims ProtectHome=true is red" \
  'INSTALL.md: `ProtectHome=true`, unit sets'

mutant="$(make_mutant docs-unknown-directive)"
sed -i 's/`ProtectHome=false`/`ProtectHom=false`/' \
  "$mutant/docs-site/src/content/docs/how-to/install-from-packages.md"
expect_docs_red 1 "mutant: a directive the unit does not set is red" \
  '`ProtectHom=false`, unit sets nothing'

mutant="$(make_mutant unit-privatetmp)"
sed -i 's/^PrivateTmp=false$/PrivateTmp=true/' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a unit change the install docs do not follow is red" \
  'how-to/install-from-packages.md: `PrivateTmp=false`, unit sets'

mutant="$(make_mutant unit-no-mount-namespace)"
sed -i 's/^RestrictNamespaces=user net mnt pid ipc uts$/RestrictNamespaces=user net/' "$mutant/packaging/service/systemd.service"
expect_docs_red 1 "mutant: a unit that denies a namespace a session starts in is red" \
  'packaging/service/systemd.service denies a namespace a session starts in'

mutant="$(make_mutant unit-covers-proc)"
sed -i 's/^ProtectControlGroups=true$/&\nProtectKernelLogs=true/' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a unit that covers entries of /proc is red" \
  'packaging/systemd/olivares.service covers entries of /proc'

mutant="$(make_mutant unit-no-mount-call)"
sed -i '/^SystemCallFilter=mount$/d' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a unit that denies the mount syscall is red" \
  "packaging/systemd/olivares.service denies the mount syscall"

mutant="$(make_mutant unit-mount-before-deny)"
sed -i -e '/^SystemCallFilter=mount$/d' \
  -e 's/^SystemCallFilter=~@privileged @resources$/SystemCallFilter=mount\n&/' \
  "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: mount allowed before the deny line that removes it is red" \
  "packaging/systemd/olivares.service denies the mount syscall"

mutant="$(make_mutant unit-mount-removed-later)"
sed -i 's/^SystemCallFilter=mount$/&\nSystemCallFilter=~@mount/' "$mutant/packaging/service/systemd.service"
expect_docs_red 1 "mutant: a later line that removes mount again is red" \
  "packaging/service/systemd.service denies the mount syscall"

mutant="$(make_mutant unit-no-setpriority-call)"
sed -i '/^SystemCallFilter=setpriority$/d' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a unit that denies the helper's setpriority is red" \
  "packaging/systemd/olivares.service denies the setpriority syscall"

mutant="$(make_mutant unit-setpriority-before-deny)"
sed -i -e '/^SystemCallFilter=setpriority$/d' \
  -e 's/^SystemCallFilter=~@privileged @resources$/SystemCallFilter=setpriority\n&/' \
  "$mutant/packaging/service/systemd.service"
expect_docs_red 1 "mutant: setpriority allowed before the deny line that removes it is red" \
  "packaging/service/systemd.service denies the setpriority syscall"

mutant="$(make_mutant unit-setpriority-removed-later)"
sed -i 's/^SystemCallFilter=setpriority$/&\nSystemCallFilter=~@resources/' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a later line that removes setpriority again is red" \
  "packaging/systemd/olivares.service denies the setpriority syscall"

mutant="$(make_mutant unit-refused-call-ends-caller)"
sed -i '/^SystemCallErrorNumber=EPERM$/d' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a unit that ends the caller of a refused call is red" \
  "packaging/systemd/olivares.service ends the caller of a refused system call"

mutant="$(make_mutant unit-refused-call-reset-later)"
sed -i 's/^SystemCallErrorNumber=EPERM$/&\nSystemCallErrorNumber=kill/' "$mutant/packaging/service/systemd.service"
expect_docs_red 1 "mutant: a later line that ends the caller again is red" \
  "packaging/service/systemd.service ends the caller of a refused system call"

mutant="$(make_mutant unit-oom-stops-engine)"
sed -i '/^OOMPolicy=continue$/d' "$mutant/packaging/systemd/olivares.service"
expect_docs_red 1 "mutant: a unit that stops the engine when one program runs out of memory is red" \
  "packaging/systemd/olivares.service stops the engine when one of its programs runs out of memory"

mutant="$(make_mutant frozen-template-edited)"
printf '# edited\n' >> "$mutant/packaging/service/systemd-0.2.service"
expect_docs_red 1 "mutant: an edit to a frozen upgrade-recognition template is red" \
  'packaging/service/systemd-0.2.service is a frozen upgrade-recognition template and changed'

mutant="$(make_mutant frozen-105-deleted)"
rm -f -- "$mutant/packaging/service/systemd-1.0.5.service"
expect_docs_red 1 "mutant: deleting a frozen published template is red" \
  'file is missing: packaging/service/systemd-1.0.5.service'

mutant="$(make_mutant frozen-105-edited)"
printf '# tampered 1.0.5\n' >> "$mutant/packaging/service/systemd-1.0.5.service"
expect_docs_red 1 "mutant: editing frozen 1.0.5 template is red" \
  'packaging/service/systemd-1.0.5.service sha256 mismatch'

mutant="$(make_mutant current-template-unfrozen)"
printf '# unrecorded template edit\n' >> "$mutant/packaging/service/systemd.service"
expect_docs_red 1 "mutant: changing packaging/service/systemd.service without freezing the previous template is red" \
  'packaging/service/systemd.service changed without freezing the previous published template'

mutant="$(make_mutant current-template-pin-only)"
cp "$root/scripts/check-service-install.sh" "$mutant/scripts/check-service-install.sh"
printf '# edit with only current_pin bumped\n' >> "$mutant/packaging/service/systemd.service"
new_sha="$(sha256sum "$mutant/packaging/service/systemd.service" | awk '{print $1}')"
sed -i "s/^current_pin = \".*\"/current_pin = \"$new_sha\"/" "$mutant/scripts/check-service-install.sh"
expect_rc 1 "mutant: editing systemd.service and bumping only current_pin is red" \
  env OLIVARES_ROOT="$mutant" bash "$mutant/scripts/check-service-install.sh"
grep -Fq 'manifest current_template.sha256' "$scratch/err"

mutant="$(make_mutant published-template-unfrozen-after-pin-bump)"
cp "$root/scripts/check-service-install.sh" "$mutant/scripts/check-service-install.sh"
old_cur_sha="$(sha256sum "$mutant/packaging/service/systemd.service" | awk '{print $1}')"
python3 - "$mutant/packaging/service/published-systemd-units.json" "$mutant/RELEASE-VERSION" "$mutant/CHANGELOG.md" "$mutant/scripts/check-service-install.sh" "$old_cur_sha" <<'PY'
import hashlib, json, pathlib, re, sys
mp, rp, cp, chk = [pathlib.Path(a) for a in sys.argv[1:5]]
old_sha = sys.argv[5]
m = json.loads(mp.read_text(encoding="utf-8"))
m["published"]["1.0.6"] = {"file": "packaging/service/systemd.service", "sha256": old_sha}
list_sha = hashlib.sha256(
    json.dumps({"published": m["published"], "extra_frozen": m["extra_frozen"]}, sort_keys=True, separators=(",", ":")).encode("utf-8")
).hexdigest()
m["list_sha256"] = list_sha
mp.write_text(json.dumps(m, indent=2) + "\n", encoding="utf-8")
rp.write_text("1.0.6\n", encoding="utf-8")
cp.write_text(cp.read_text(encoding="utf-8").replace("## [Unreleased]", "## [Unreleased]\n\n## [1.0.6] - 2026-12-22"), encoding="utf-8")
chk.write_text(re.sub(r'^manifest_list_pin = ".*"$', f'manifest_list_pin = "{list_sha}"', chk.read_text(encoding="utf-8"), flags=re.M), encoding="utf-8")
PY
printf '# breaking edit after 1.0.6 published without freezing it\n' >> "$mutant/packaging/service/systemd.service"
new_sha2="$(sha256sum "$mutant/packaging/service/systemd.service" | awk '{print $1}')"
sed -i "s/^current_pin = \".*\"/current_pin = \"$new_sha2\"/" "$mutant/scripts/check-service-install.sh"
python3 - "$mutant/packaging/service/published-systemd-units.json" "$new_sha2" <<'PY'
import json, pathlib, sys
mp = pathlib.Path(sys.argv[1])
m = json.loads(mp.read_text(encoding="utf-8"))
m["current_template"]["sha256"] = sys.argv[2]
mp.write_text(json.dumps(m, indent=2) + "\n", encoding="utf-8")
PY
expect_rc 1 "mutant: editing published systemd.service and bumping both pin and current_template without freezing is red" \
  env OLIVARES_ROOT="$mutant" bash "$mutant/scripts/check-service-install.sh"
grep -Fq 'manifest published[1.0.6] packaging/service/systemd.service sha256 mismatch' "$scratch/err"

mutant="$(make_mutant manifest-version-missing)"
python3 - "$mutant/packaging/service/published-systemd-units.json" <<'PY'
import json, pathlib, sys
mp = pathlib.Path(sys.argv[1])
m = json.loads(mp.read_text(encoding="utf-8"))
del m["published"]["1.0.4"]
mp.write_text(json.dumps(m, indent=2) + "\n", encoding="utf-8")
PY
expect_docs_red 1 "mutant: omitting a published version from published-systemd-units.json is red" \
  'published release 1.0.4 is missing from packaging/service/published-systemd-units.json'

mutant="$(make_mutant manifest-110-missing)"
printf '1.1.0\n' > "$mutant/RELEASE-VERSION"
expect_docs_red 1 "mutant: RELEASE-VERSION 1.1.0 without manifest entry is red" \
  'published release 1.1.0 is missing from packaging/service/published-systemd-units.json'

mutant="$(make_mutant manifest-200-missing)"
printf '2.0.0\n' > "$mutant/RELEASE-VERSION"
expect_docs_red 1 "mutant: RELEASE-VERSION 2.0.0 without manifest entry is red" \
  'published release 2.0.0 is missing from packaging/service/published-systemd-units.json'

mutant="$(make_mutant manifest-self-attested-repoint)"
python3 - "$mutant/packaging/service/published-systemd-units.json" <<'PY'
import hashlib, json, pathlib, sys
mp = pathlib.Path(sys.argv[1])
m = json.loads(mp.read_text(encoding="utf-8"))
# Repoint 1.0.5 to 1.0.0's template with its valid file sha256 AND recompute list_sha256 inside the JSON;
# check-service-install.sh's pinned manifest_list_pin must still reject this self-attested tamper.
m["published"]["1.0.5"] = dict(m["published"]["1.0.0"])
m["list_sha256"] = hashlib.sha256(
    json.dumps({"published": m["published"], "extra_frozen": m["extra_frozen"]}, sort_keys=True, separators=(",", ":")).encode("utf-8")
).hexdigest()
mp.write_text(json.dumps(m, indent=2) + "\n", encoding="utf-8")
PY
expect_docs_red 1 "mutant: repointing a manifest version without matching manifest_list_pin is red" \
  'does not match manifest_list_pin'

mutant="$(make_mutant manifest-list-pin-only-bump)"
cp "$root/scripts/check-service-install.sh" "$mutant/scripts/check-service-install.sh"
sed -i 's/^manifest_list_pin = ".*"/manifest_list_pin = "0000000000000000000000000000000000000000000000000000000000000000"/' "$mutant/scripts/check-service-install.sh"
expect_rc 1 "mutant: changing manifest_list_pin without matching manifest is red" \
  env OLIVARES_ROOT="$mutant" bash "$mutant/scripts/check-service-install.sh"
grep -Fq 'does not match manifest_list_pin' "$scratch/err"

mutant="$(make_mutant probe-drops-template-hardening)"
sed -i 's/key == "ReadWritePaths"/key == "ReadWritePaths" || key == "RestrictRealtime"/' "$mutant/scripts/install-service.sh"
expect_docs_red 1 "mutant: dropping a template hardening directive from probe -p list is red" \
  'full probe -p list differs from rendered full user unit hardening lines'

mutant="$(make_mutant template-hardening-added-only)"
sed -i 's/^LockPersonality=true$/LockPersonality=true\nPrivateIPC=true/' "$mutant/packaging/service/systemd.service"
expect_rc 1 "mutant: adding an unpinned hardening directive to systemd.service is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"
# Also verify install-service.sh single-source derivation automatically passes the new template directive to systemd-run -p.
expect_rc 0 "single-source probe passes a template-added hardening directive directly to systemd-run" \
  python3 - "$mutant" "$scratch" <<'PYR2'
import os, pathlib, subprocess, sys
mutant, scratch = map(pathlib.Path, sys.argv[1:])
d = scratch / "r2-single-source"
home = d / "home"
fake = d / "fakebin"
fake.mkdir(parents=True)
(home / ".local/bin").mkdir(parents=True)
binp = home / ".local/bin/olivares"
binp.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
binp.chmod(0o755)
logp = d / "props.log"
srun = fake / "systemd-run"
srun.write_text("#!/bin/sh\nprintf '%s\\n' \"$@\" >>\"$PROPS_LOG\"\nexit 0\n", encoding="utf-8")
srun.chmod(0o755)
res = subprocess.run(
    ["/bin/sh", str(mutant / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(binp)],
    env={"PATH": f"{fake}:/usr/bin:/bin", "HOME": str(home), "OLIVARES_OS": "linux",
         "OLIVARES_ASSET_ROOT": str(mutant), "PROPS_LOG": str(logp)},
    capture_output=True, text=True, timeout=30,
)
assert res.returncode == 0, (res.returncode, res.stderr)
logged = logp.read_text(encoding="utf-8").splitlines()
assert "PrivateIPC=true" in logged, f"template-added directive not passed to systemd-run: {logged}"
PYR2

mutant="$(make_mutant legacy-loop-missing-template)"
sed -i 's/for legacy in 1\.0\.6 /for legacy in /' "$mutant/scripts/install-service.sh"
expect_docs_red 1 "mutant: omitting a frozen template from install-service.sh legacy loop is red" \
  'scripts/install-service.sh legacy list'

mutant="$(make_mutant dropin-protecthome)"
sed -i 's/^ProtectHome=false$/ProtectHome=true/' \
  "$mutant/packaging/systemd/olivares.service.d/agentops.conf"
expect_docs_red 1 "mutant: a drop-in change the AgentOps docs do not follow is red" \
  'how-to/run-claude-code-with-olivares.md: `ProtectHome=false`, unit sets'

mutant="$(make_mutant docs-page-missing)"
rm -f -- "$mutant/docs-site/src/content/docs/ja/how-to/self-hosting.md"
expect_docs_red 2 "mutant: a missing translated page is unverified, not green" \
  'ja/how-to/self-hosting.md'

mutant="$(make_mutant no-readyz)"
sed -i 's#/readyz#/not-ready#' "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: first boot without readyz is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant first-boot-window)"
sed -i "s#first-boot --new-token --data-dir#journalctl -u#" \
  "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: a hint that sends the operator to the journal for the token is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant unbounded-request)"
sed -i '/--max-time "\$(first_boot_clip/d' "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: a first-boot request without its own time limit is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant unclipped-request)"
sed -i 's|"\$(first_boot_clip "\$FIRST_BOOT_REQUEST_TIMEOUT")"|"\$FIRST_BOOT_REQUEST_TIMEOUT"|' \
  "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: a request limit that is not clipped to the remaining budget is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant late-success-accepted)"
sed -i '/^      probe_late=1$/d' "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: accepting an answer that arrived after the deadline is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant attempt-counting-wait)"
sed -i 's/^  while :; do$/  while [ "$attempts" -lt 180 ]; do/' "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: counting 180 attempts again instead of keeping a deadline is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant user-privileged-leak)"
sed -i '/CapabilityBoundingSet=\/d/d' "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: leaking CapabilityBoundingSet into the reduced user unit is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant user-exec-dashplus-leak)"
sed -i 's|if (c != "+" && c != "!")|if (c != "!")|' "$mutant/scripts/install-service.sh"
sed -i 's|^ExecStartPre=+|ExecStartPre=-+|' "$mutant/packaging/service/systemd.service"
expect_rc 1 "mutant: leaking -+ root prefix on ExecStartPre into user unit is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"
grep -Fq 'kept root modifier in ExecStartPre=' "$scratch/err"

mutant="$(make_mutant silent-first-boot-failure)"
sed -i '/^    first_boot_diagnosis$/d' "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: a first-boot failure that diagnoses nothing is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant rollback-claim)"
sed -i 's/left exactly as installed and nothing was rolled back/cleaned up/' \
  "$mutant/scripts/install-service.sh"
expect_rc 1 "mutant: a first-boot failure that claims a rollback is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant archive-missing)"
sed -i '0,/      - packaging\/service\//d' "$mutant/.goreleaser.yaml"
expect_rc 1 "mutant: one archive without service templates is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

mutant="$(make_mutant doctor-rc)"
sed -i 's/return exitcode.Usage \/\/ DIST-24-04/return exitcode.OK \/\/ DIST-24-04/' \
  "$mutant/cmd/olivares/cmd_doctor.go"
expect_rc 1 "mutant: doctor unmeasurable-to-green inversion is red" \
  env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"

# Root return 01's defect, kept as a permanent EXECUTABLE witness rather than a
# source assertion: with the clock read only AFTER both requests, an iteration
# that begins inside the deadline spends its whole request budget outside it. On
# the same fixture as the wall-clock case above, this mutant issues a 61st
# request and reports 181s against the 180s it names — both of which that case
# forbids. A static flag count cannot see either.
mutant="$(make_mutant late-clock-read)"
sed -i '/^      first_boot_tick$/d; /^      if \[ "\$probe_remaining" -lt 1 \]; then probe_ok=0; break; fi$/d' \
  "$mutant/scripts/install-service.sh"
late_clock="$(start_fixture start-late-clock-mutant modern)"
: >"$late_clock/requests.log"
expect_rc 1 "mutant: reading the remaining budget only after both requests still fails the boot" \
  env $(start_env "$late_clock" 1 2 0 0) \
  /bin/sh "$mutant/scripts/install-service.sh" --user --init systemd \
  --binary "$late_clock/home/.local/bin/olivares" --start
[[ "$(request_count "$late_clock")" -eq 61 ]]
grep -Fq 'over 181s, bounded at 180 attempts and 180s' "$scratch/err"
case_ok "mutant: it overruns the deadline it names, which the wall-clock case forbids"

# Implicit privilege: the installers run sudo once, after a yes at the terminal, and they may print a
# root step for the person to run (install.sh's AppArmor step). The scan reads the installers as the shell does. Text a print
# command writes to the terminal is no privilege; every form the shell runs, or that turns text into
# a command, is: text written to a file, a pipe or a substitution, and a shell behind a wrapper.
# The line-matching scan before it failed the printed step and the usage text, and missed every
# executed form below except the plain command and the here-document written to a file.
privilege=0
privilege_case() { # privilege_case <rc> <label> <snippet> [<finding>]
  privilege=$((privilege + 1))
  mutant="$(make_mutant "privilege-$privilege")"
  printf '\n%s\n' "$3" >>"$mutant/scripts/install-service.sh"
  if [[ "$1" -eq 0 ]]; then
    expect_rc 0 "$2" env OLIVARES_ROOT="$mutant" bash "$root/scripts/check-service-install.sh"
  else
    expect_docs_red 1 "$2" "$4"
  fi
}
privilege_case 0 "privilege: a root step printed with | sudo tee is an instruction, not privilege" \
  "say \"run as root: printf 'x' | sudo tee /etc/x >/dev/null && sudo apparmor_parser -r /etc/x\""
privilege_case 0 "privilege: a printed command that starts with sudo is an instruction" \
  "printf '%s\\n' 'sudo apparmor_parser -r /etc/apparmor.d/x'"
privilege_case 0 "privilege: usage text a cat here-document prints is an instruction" \
  "usage_root() {
  cat <<'EOF'
sudo apt install olivares
EOF
}"
privilege_case 1 "privilege: sudo as a command is red" "sudo true" "runs sudo"
privilege_case 1 "privilege: sudo by its path is red" "/usr/bin/sudo true" "runs sudo"
privilege_case 1 "privilege: a quoted or escaped sudo command is red" "\"sudo\" true; \\sudo true" "runs sudo"
privilege_case 1 "privilege: sudo after if is red" "if sudo true; then :; fi" "sudo outside quoted text"
privilege_case 1 "privilege: sudo given to another command is red" "env sudo true" "runs sudo"
privilege_case 1 "privilege: sudo in a command substitution is red" "x=\"\$(sudo id -u)\"" "runs sudo"
privilege_case 1 "privilege: sudo in a backquoted substitution, even inside printed text, is red" \
  "say \"uid \`sudo id -u\`\"" "runs sudo"
privilege_case 1 "privilege: sudo in text eval runs is red" "eval \"sudo true\"" "eval runs text as commands"
privilege_case 1 "privilege: sudo in text sh -c runs is red" "sh -c 'sudo true'" "sudo in text that no print command writes to the terminal (sh)"
privilege_case 1 "privilege: printed text piped into a shell is red" "printf 'sudo true\\n' | sh" "sh reads commands from text or its input"
privilege_case 1 "privilege: sudo kept in a variable is red" "step='sudo tee /etc/x'" "sudo in text that no print command writes to the terminal (a variable assignment)"
privilege_case 1 "privilege: sudo in a here-document written to a file is red" \
  "cat >/tmp/olivares-step.sh <<EOF
sudo true
EOF" "sudo in a here-document that is not printed to the terminal (cat)"

# Printed means written to the terminal: text redirected to a file, piped on or captured is not
# printed (review of 9795107d: each of these passed as printed).
privilege_case 1 "privilege: printed text written to a file a shell runs is red" "printf 'sudo true' > f; sh f" \
  "(printf, whose output does not reach the terminal)"
privilege_case 1 "privilege: printed text piped into env sh is red" "say 'sudo true' | env sh" \
  "(say, whose output does not reach the terminal)"
privilege_case 1 "privilege: printed text piped into command bash is red" "say 'sudo true' | command bash" \
  "(say, whose output does not reach the terminal)"
privilege_case 1 "privilege: printed text piped into xargs sh -c is red" "say 'sudo true' | xargs sh -c" \
  "(say, whose output does not reach the terminal)"
privilege_case 1 "privilege: printed text written to a file and sourced is red" "echo 'sudo true' > f; . f" \
  "(echo, whose output does not reach the terminal)"
privilege_case 1 "privilege: printed text captured in a variable is red" "step=\"\$(say 'sudo true')\"" \
  "(say, whose output does not reach the terminal)"
privilege_case 1 "privilege: printed text sent to another descriptor is red" "say 'sudo true' >&3" \
  "(say, whose output does not reach the terminal)"
privilege_case 0 "privilege: printed text sent to the error output is still printed" "err \"run as root: sudo true\" >&2"
# A shell behind a wrapper, or a file the script writes run as commands, is red even when the text
# it runs holds no sudo the scan can see.
for wrapper in "env -i PATH=/bin" command exec "xargs -I {}" "timeout -k 5 10" "nice -n 5" nohup "stdbuf -oL"; do
  privilege_case 1 "privilege: a shell behind $wrapper reading piped text is red" "say \"\$step\" | $wrapper sh" \
    "sh reads commands from text or its input"
done
privilege_case 1 "privilege: a written file sourced is red" "say \"\$step\" > \"\$tmp/step\"; source \"\$tmp/step\"" \
  "source runs a file this script writes as commands"
privilege_case 1 "privilege: a written file given to a shell is red" "say \"\$step\" > \"\$tmp/step\"; sh \"\$tmp/step\"" \
  "sh runs a file this script writes as commands"
privilege_case 0 "privilege: command -v sh runs nothing" "command -v sh >/dev/null"

# The one sudo of install.sh is accepted only as it is: after the question, for the command shown.
consent_case() { # consent_case <label> <text in install.sh> <what replaces it>
  privilege=$((privilege + 1))
  mutant="$(make_mutant "privilege-$privilege")"
  python3 -I - "$mutant/scripts/install.sh" "$2" "$3" <<'PYCONSENT'
import pathlib
import sys

path, old, new = pathlib.Path(sys.argv[1]), sys.argv[2], sys.argv[3]
text = path.read_text(encoding="utf-8")
if text.count(old) != 1:
    sys.exit(f"{text.count(old)} of {old!r} in install.sh, wanted 1")
path.write_text(text.replace(old, new), encoding="utf-8")
PYCONSENT
  expect_docs_red 1 "$1" "runs sudo"
}
consent_case "privilege: sudo without waiting for an answer is red" 'IFS= read -r answer </dev/tty || say "" >/dev/tty' 'answer=y'
consent_case "privilege: sudo after an empty answer is red" 'y|Y|yes|Yes|YES) ;;' "y|Y|yes|Yes|YES|'') ;;"
consent_case "privilege: sudo after a no is red" 'when you are ready." >/dev/tty; exit 1 ;;' 'when you are ready." >/dev/tty ;;'
consent_case "privilege: sudo that runs other words than the command shown is red" '| sudo $(root_words)' '| sudo sh'
consent_case "privilege: a second sudo beside the consented one is red" '    exit "$rc"
  }' '    sudo true
    exit "$rc"
  }'
mutant="$(make_mutant privilege-have)"
sed -i 's|^have() .*|have() { "$1" --version >/dev/null 2>\&1; }|' "$mutant/scripts/install.sh"
expect_docs_red 1 "privilege: have sudo is a lookup only while have runs nothing" "sudo outside quoted text"

mutant="$(make_mutant privilege-unit)"
sed -i 's|^ExecStart=|ExecStartPre=/usr/bin/sudo true\nExecStart=|' "$mutant/packaging/service/systemd.service"
expect_docs_red 1 "privilege: sudo in a service unit is red" "systemd.service:"

# system --start staging beside the unit (not TMPDIR), restorecon on both
# write and same-bytes rerun, system_linger only for adapter-created accounts, and
# systemctl try-restart olivares only when linger was newly enabled on an active unit.
expect_rc 0 "system --start stages beside unit, calls restorecon, enables linger for created accounts, and restarts running units" \
  python3 - "$root" "$scratch" <<'PYSYS'
import os
import pathlib
import shutil
import subprocess
import sys

root, scratch = map(pathlib.Path, sys.argv[1:])
work = scratch / "r1-r3-system"
fakebin = work / "fakebin"
fakebin.mkdir(parents=True)

real_mktemp = shutil.which("mktemp")
real_stat = shutil.which("stat")

(fakebin / "id").write_text("""#!/bin/sh
if [ "$1" = "-u" ] && [ "${2:-}" = "olivares" ]; then
  printf '999\\n'; exit 0
fi
if [ "$1" = "-u" ]; then
  printf '0\\n'; exit 0
fi
printf 'root\\n'
""", encoding="utf-8")

(fakebin / "getent").write_text("""#!/bin/sh
case "$1:$2" in
  group:olivares) [ -f "$ACCT_STATE/group" ] && printf 'olivares:x:999:\\n' || exit 2 ;;
  passwd:olivares) [ -f "$ACCT_STATE/user" ] && printf 'olivares:x:999:999::/var/lib/olivares:/usr/sbin/nologin\\n' || exit 2 ;;
  *) exit 2 ;;
esac
""", encoding="utf-8")

(fakebin / "groupadd").write_text("""#!/bin/sh
touch "$ACCT_STATE/group"
""", encoding="utf-8")

(fakebin / "useradd").write_text("""#!/bin/sh
touch "$ACCT_STATE/user"
""", encoding="utf-8")

(fakebin / "chown").write_text("""#!/bin/sh
printf '%s %s\\n' "$1" "$2" >>"$OWNER_LOG"
""", encoding="utf-8")

(fakebin / "stat").write_text(f"""#!/bin/sh
if [ "$1" = "-c" ] && [ "$2" = "%u" ]; then
  case "$3" in
    */var/lib/olivares)
      if grep -Fq "olivares:olivares $3" "$OWNER_LOG" 2>/dev/null || [ "${{PREOWNED_DATA:-no}}" = yes ]; then
        printf '999\\n'; exit 0
      fi
      printf '0\\n'; exit 0
      ;;
    *) printf '0\\n'; exit 0 ;;
  esac
fi
exec {real_stat} "$@"
""", encoding="utf-8")

(fakebin / "mktemp").write_text(f"""#!/bin/sh
printf '%s\\n' "$*" >>"$MKTEMP_LOG"
exec {real_mktemp} "$@"
""", encoding="utf-8")

(fakebin / "restorecon").write_text("""#!/bin/sh
printf 'restorecon %s\\n' "$*" >>"$RESTORECON_LOG"
exit 0
""", encoding="utf-8")

(fakebin / "systemctl").write_text("""#!/bin/sh
case "$1" in
  --version) printf 'systemd %s (%s.0-1)\\n' "${SYSTEMD_VERSION:-257}" "${SYSTEMD_VERSION:-257}"; exit 0 ;;
  --user)
    shift
    case "$1" in
      is-active)
        printf 'systemctl --user %s\\n' "$*" >>"$INIT_LOG"
        [ "${SYSTEMCTL_ACTIVE:-no}" = yes ] && exit 0 || exit 3
        ;;
      is-failed)
        printf 'systemctl --user %s\\n' "$*" >>"$INIT_LOG"
        [ "${SYSTEMCTL_FAILED:-no}" = yes ] && exit 0 || exit 1
        ;;
      show)
        if [ "${SYSTEMCTL_SHOW_FAILED:-no}" = yes ]; then
          printf 'ActiveState=failed\\nSubState=failed\\nResult=exit-code\\nExecMainStatus=2\\n'
        fi
        exit 0
        ;;
      enable)
        printf 'systemctl --user %s\\n' "$*" >>"$INIT_LOG"
        mkdir -p "$HOME/.local/share/olivares"
        printf 'not-a-real-cert\\n' >"$HOME/.local/share/olivares/tls.crt"
        exit 0
        ;;
    esac
    printf 'systemctl --user %s\\n' "$*" >>"$INIT_LOG"
    exit 0
    ;;
  is-active)
    printf 'systemctl %s\\n' "$*" >>"$INIT_LOG"
    [ "${SYSTEMCTL_ACTIVE:-no}" = yes ] && exit 0 || exit 3
    ;;
  is-failed)
    printf 'systemctl %s\\n' "$*" >>"$INIT_LOG"
    [ "${SYSTEMCTL_FAILED:-no}" = yes ] && exit 0 || exit 1
    ;;
  show)
    if [ "${SYSTEMCTL_SHOW_FAILED:-no}" = yes ]; then
      printf 'ActiveState=failed\\nSubState=failed\\nResult=exit-code\\nExecMainStatus=2\\n'
    fi
    exit 0
    ;;
  enable)
    printf 'systemctl %s\\n' "$*" >>"$INIT_LOG"
    printf 'not-a-real-cert\\n' >"$TEST_ROOT/var/lib/olivares/tls.crt"
    exit 0
    ;;
esac
printf 'systemctl %s\\n' "$*" >>"$INIT_LOG"
exit 0
""", encoding="utf-8")

(fakebin / "systemd-run").write_text("""#!/bin/sh
# Fake systemd-run driven by PROBE_MODE:
#   bus_down          -> baseline fails (simulates unreachable user bus / no linger)
#   full_ok           -> baseline and full probe both pass
#   full_fail_218_red -> baseline passes, full probe fails 218/CAPABILITIES, reduced passes
#   full_fail_243_rc  -> baseline passes, full probe exits 243 directly (EXIT_CREDENTIALS), reduced passes
#   full_unrelated    -> baseline passes, full probe fails with unrelated status=203/EXEC (and unit name has digits 218), reduced would pass
#   both_fail         -> baseline passes, both full and reduced probes fail 226/NAMESPACE
#   hang_full         -> baseline passes, full probe sleeps 10s (outer timeout kills it)
#   timeout_base      -> baseline prints systemd 'Finished with result: timeout' and exits 1
mode="${PROBE_MODE:-bus_down}"
has_prop=0
has_full_only=0
has_rtmax=0
for arg in "$@"; do
  case "$arg" in
    NoNewPrivileges=true) has_prop=1 ;;
    CapabilityBoundingSet=|ProtectClock=true|ProtectKernelModules=true) has_full_only=1 ;;
    RuntimeMaxSec=*) has_rtmax=1 ;;
  esac
done
if [ -n "${PROBE_LOG:-}" ]; then
  printf 'probe has_prop=%d has_full_only=%d has_rtmax=%d\\n' "$has_prop" "$has_full_only" "$has_rtmax" >>"$PROBE_LOG"
fi
if [ "$mode" = bus_down ]; then
  printf 'Failed to connect to bus: No medium found\\n' >&2
  exit 1
fi
if [ "$mode" = timeout_base ] && [ "$has_prop" -eq 0 ]; then
  printf 'Finished with result: timeout\\n' >&2
  exit 1
fi
if [ "$has_prop" -eq 0 ]; then
  exit 0
fi
if [ "$mode" = full_ok ]; then
  exit 0
fi
if [ "$mode" = full_fail_218_red ]; then
  if [ "$has_full_only" -eq 1 ]; then
    printf 'Main processes terminated with: code=exited, status=218/CAPABILITIES\\n' >&2
    exit 1
  fi
  exit 0
fi
if [ "$mode" = full_fail_243_rc ]; then
  if [ "$has_full_only" -eq 1 ]; then
    exit 243
  fi
  exit 0
fi
if [ "$mode" = full_unrelated ]; then
  if [ "$has_full_only" -eq 1 ]; then
    printf 'Running as unit: run-u218226.service\\nFinished with result: exit-code\\nMain processes terminated with: code=exited, status=203/EXEC\\n' >&2
    exit 1
  fi
  exit 0
fi
if [ "$mode" = hang_full ]; then
  if [ "$has_full_only" -eq 1 ]; then
    /bin/sleep 10
    exit 0
  fi
  exit 0
fi
if [ "$mode" = both_fail ]; then
  printf 'Main processes terminated with: code=exited, status=226/NAMESPACE\\n' >&2
  exit 1
fi
exit 1
""", encoding="utf-8")
(fakebin / "systemd-run").chmod(0o755)

(fakebin / "loginctl").write_text("""#!/bin/sh
printf 'loginctl %s\\n' "$*" >>"$INIT_LOG"
state="$ACCT_STATE/linger"
case "$*" in
  "show-user "*" --property=Linger --value")
    cat "$state" 2>/dev/null || printf '%s\\n' "${LINGER_INITIAL:-no}"
    ;;
  "enable-linger "*)
    printf 'yes\\n' >"$state"
    mkdir -p "$TEST_ROOT/run/user/999"
    # Create a real Unix domain socket at /run/user/999/bus so -S passes without sleeping.
    python3 -c 'import socket,sys,os; p=sys.argv[1]; os.path.exists(p) and os.unlink(p); s=socket.socket(socket.AF_UNIX); s.bind(p)' "$TEST_ROOT/run/user/999/bus"
    ;;
esac
exit 0
""", encoding="utf-8")

(fakebin / "curl").write_text("""#!/bin/sh
printf '{"status":"ok"}\\n'
exit 0
""", encoding="utf-8")

(fakebin / "sleep").write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")

for name in ("id", "getent", "groupadd", "useradd", "chown", "stat", "mktemp", "restorecon", "systemctl", "loginctl", "curl", "sleep"):
    (fakebin / name).chmod(0o755)

def make_case(name):
    cdir = work / name
    troot = cdir / "root"
    acct = cdir / "acct"
    tmpd = cdir / "tmpdir"
    (troot / "usr/local/bin").mkdir(parents=True)
    acct.mkdir(parents=True)
    tmpd.mkdir(parents=True)
    binp = troot / "usr/local/bin/olivares"
    binp.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    binp.chmod(0o755)
    env = {
        "PATH": f"{fakebin}:/usr/bin:/bin",
        "OLIVARES_OS": "linux",
        "OLIVARES_ASSET_ROOT": str(root),
        "OLIVARES_TEST_ROOT": str(troot),
        "OLIVARES_TEST_ROOT_ALLOW": "1",
        "TEST_ROOT": str(troot),
        "TMPDIR": str(tmpd),
        "ACCT_STATE": str(acct),
        "OWNER_LOG": str(cdir / "owner.log"),
        "MKTEMP_LOG": str(cdir / "mktemp.log"),
        "RESTORECON_LOG": str(cdir / "restorecon.log"),
        "INIT_LOG": str(cdir / "init.log"),
    }
    return cdir, troot, acct, tmpd, env

def run_sys(env, extra=None):
    e = dict(env)
    if extra:
        e.update(extra)
    return subprocess.run(
        ["/bin/sh", str(root / "scripts/install-service.sh"),
         "--system", "--init", "systemd", "--binary", "/usr/local/bin/olivares", "--start"],
        env=e, capture_output=True, text=True, timeout=30,
    )

# Case 0: OLIVARES_TEST_ROOT without explicit opt-in is refused.
cdir0, troot0, _, _, env0 = make_case("guard")
env0.pop("OLIVARES_TEST_ROOT_ALLOW")
res0 = run_sys(env0, {"SYSTEMCTL_ACTIVE": "no", "LINGER_INITIAL": "no"})
assert res0.returncode != 0 and "OLIVARES_TEST_ROOT_ALLOW=1" in res0.stderr, (res0.returncode, res0.stderr)

# Case A: Fresh install (adapter creates olivares user, unit was inactive).
cdir, troot, acct, tmpd, env = make_case("fresh")
res = run_sys(env, {"SYSTEMCTL_ACTIVE": "no", "LINGER_INITIAL": "no"})
assert res.returncode == 0, res.stderr
mk_lines = (cdir / "mktemp.log").read_text(encoding="utf-8").splitlines()
render_lines = [l for l in mk_lines if ".olivares-service-render." in l]
assert len(render_lines) == 1, mk_lines
unit_dir = str(troot / "etc/systemd/system")
assert render_lines[0].startswith(unit_dir + "/.olivares-service-render."), f"staged outside unit dir: {render_lines[0]}"
assert str(tmpd) not in render_lines[0], f"staged inside TMPDIR: {render_lines[0]}"
rc_lines = (cdir / "restorecon.log").read_text(encoding="utf-8").splitlines()
assert rc_lines == [f"restorecon {troot}/etc/systemd/system/olivares.service"], rc_lines
init_lines = (cdir / "init.log").read_text(encoding="utf-8").splitlines()
assert "loginctl enable-linger olivares" in init_lines, init_lines
assert "systemctl enable --now olivares" in init_lines, init_lines
assert "systemctl try-restart olivares" not in init_lines, f"fresh install must not try-restart: {init_lines}"

# Case B: Rerun over an already-active unit whose linger was still no (simulating upgrade from 1.0.0).
(cdir / "restorecon.log").unlink()
(cdir / "init.log").unlink()
(acct / "linger").unlink()  # simulate 1.0.0 install that had not lingered yet
res2 = run_sys(env, {"SYSTEMCTL_ACTIVE": "yes", "LINGER_INITIAL": "no"})
assert res2.returncode == 0, res2.stderr
rc_lines2 = (cdir / "restorecon.log").read_text(encoding="utf-8").splitlines()
assert rc_lines2 == [f"restorecon {troot}/etc/systemd/system/olivares.service"], f"same-bytes rerun missed restorecon: {rc_lines2}"
init_lines2 = (cdir / "init.log").read_text(encoding="utf-8").splitlines()
assert "loginctl enable-linger olivares" in init_lines2, init_lines2
assert "systemctl try-restart olivares" in init_lines2, f"active unit with newly enabled linger must try-restart: {init_lines2}"

# Case C: Second rerun when linger is already yes -> no enable-linger, no try-restart.
(cdir / "init.log").unlink()
res3 = run_sys(env, {"SYSTEMCTL_ACTIVE": "yes"})
assert res3.returncode == 0, res3.stderr
init_lines3 = (cdir / "init.log").read_text(encoding="utf-8").splitlines()
assert "loginctl enable-linger olivares" not in init_lines3, init_lines3
assert "systemctl try-restart olivares" not in init_lines3, init_lines3

# Case D: Pre-existing operator account (user existed before install -> account_user_created=0) -> never enable-linger or try-restart.
cdir_d, troot_d, acct_d, tmpd_d, env_d = make_case("preexisting-account")
(acct_d / "group").write_text("", encoding="utf-8")
(acct_d / "user").write_text("", encoding="utf-8")
res_d = run_sys(env_d, {"SYSTEMCTL_ACTIVE": "yes", "LINGER_INITIAL": "no"})
assert res_d.returncode == 0, res_d.stderr
init_lines_d = (cdir_d / "init.log").read_text(encoding="utf-8").splitlines()
assert "loginctl enable-linger olivares" not in init_lines_d, f"preexisting account must not be lingered: {init_lines_d}"
assert "systemctl try-restart olivares" not in init_lines_d, init_lines_d

# Case E: Active system service upgrading from an unedited 1.0.5 unit with Linger ALREADY yes ->
# unit is replaced, daemon-reload runs, and systemctl try-restart olivares runs even though
# system_linger_changed == 0.
def render_legacy(tpl_name, mode, binary, data_dir, config):
    text = (root / "packaging/service" / tpl_name).read_text(encoding="utf-8")
    lines = [line for line in text.splitlines(keepends=True) if line.strip() != "@STATE_DIRECTORY_LINE@"]
    out = "".join(lines)
    repls = {
        "@USER_LINE@": "User=olivares" if mode == "system" else "# user service runs as the invoking account",
        "@GROUP_LINE@": "Group=olivares" if mode == "system" else "# group is inherited from the invoking account",
        "@CONFIG@": config,
        "@BINARY@": binary,
        "@DATA_DIR@": data_dir,
        "@WANTED_BY@": "multi-user.target" if mode == "system" else "default.target",
        "@CAPABILITIES@": "CAP_NET_BIND_SERVICE" if mode == "system" else "",
    }
    for k, v in repls.items():
        out = out.replace(k, v)
    return out

cdir_e, troot_e, acct_e, _, env_e = make_case("u105")
(troot_e / "etc/systemd/system").mkdir(parents=True)
unit_e = troot_e / "etc/systemd/system/olivares.service"
unit_e.write_text(render_legacy("systemd-1.0.5.service", "system", "/usr/local/bin/olivares", "/var/lib/olivares", "/etc/olivares/olivares.env"), encoding="utf-8")
assert "SystemCallFilter=seccomp" not in unit_e.read_text(encoding="utf-8")
(acct_e / "linger").write_text("yes\n", encoding="utf-8")
bus_dir = troot_e / "run/user/999"
bus_dir.mkdir(parents=True)
import socket as _sock
_s = _sock.socket(_sock.AF_UNIX)
_cwd = os.getcwd()
try:
    os.chdir(str(bus_dir))
    _s.bind("bus")
finally:
    os.chdir(_cwd)
res_e = run_sys(env_e, {"SYSTEMCTL_ACTIVE": "yes", "LINGER_INITIAL": "yes"})
_s.close()
assert res_e.returncode == 0, (res_e.returncode, res_e.stdout, res_e.stderr)
assert "SystemCallFilter=seccomp" in unit_e.read_text(encoding="utf-8")
init_lines_e = (cdir_e / "init.log").read_text(encoding="utf-8").splitlines()
assert "loginctl enable-linger olivares" not in init_lines_e, init_lines_e
assert "systemctl daemon-reload" in init_lines_e, init_lines_e
assert "systemctl try-restart olivares" in init_lines_e, f"upgraded active system unit must try-restart even when linger was already yes: {init_lines_e}"

# Case F: Active user service upgrading from an unedited 1.0.5 unit -> unit replaced,
# systemctl --user daemon-reload and try-restart run; idempotent rerun does NOT try-restart.
cdir_f = work / "upgrade-105-user"
home_f = cdir_f / "home"
(home_f / ".local/bin").mkdir(parents=True)
(home_f / ".config/systemd/user").mkdir(parents=True)
(home_f / ".local/share/olivares").mkdir(parents=True)
(home_f / ".local/share/olivares").chmod(0o700)
bin_f = home_f / ".local/bin/olivares"
bin_f.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_f.chmod(0o755)
unit_f = home_f / ".config/systemd/user/olivares.service"
unit_f.write_text(render_legacy("systemd-1.0.5.service", "user", str(bin_f), str(home_f / ".local/share/olivares"), str(home_f / ".config/olivares/olivares.env")), encoding="utf-8")
assert "SystemCallFilter=seccomp" not in unit_f.read_text(encoding="utf-8")
(cdir_f / "acct").mkdir(parents=True)
(cdir_f / "acct/linger").write_text("yes\n", encoding="utf-8")
env_f = {
    "PATH": f"{fakebin}:/usr/bin:/bin",
    "HOME": str(home_f),
    "OLIVARES_OS": "linux",
    "OLIVARES_ASSET_ROOT": str(root),
    "ACCT_STATE": str(cdir_f / "acct"),
    "INIT_LOG": str(cdir_f / "init.log"),
    "MKTEMP_LOG": str(cdir_f / "mktemp.log"),
    "RESTORECON_LOG": str(cdir_f / "restorecon.log"),
    "OWNER_LOG": str(cdir_f / "owner.log"),
    "SYSTEMCTL_ACTIVE": "yes",
    "LINGER_INITIAL": "yes",
    "PROBE_MODE": "full_ok",
}
res_f = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_f), "--start"],
    env=env_f, capture_output=True, text=True, timeout=30,
)
assert res_f.returncode == 0, (res_f.returncode, res_f.stdout, res_f.stderr)
unit_f_lines = [l.strip() for l in unit_f.read_text(encoding="utf-8").splitlines() if l.strip() and not l.lstrip().startswith("#")]
assert "SystemCallFilter=seccomp" in unit_f_lines
# Full probe passed: all full hardening directives stay intact, while root '+'/'!' Exec* prefixes and
# PrivateDevices= are left out: under a user manager it gives a /dev/ptmx that no process can open.
for keep in ("CapabilityBoundingSet=", "ProtectClock=true", "ProtectKernelModules=true",
             "ProtectSystem=full", "ProtectControlGroups=true", "BindPaths=-/dev/net/tun", "DeviceAllow=/dev/net/tun rw"):
    assert keep in unit_f_lines, f"full-probe user unit lost {keep}"
assert not any(l.startswith(("ExecCondition=+", "ExecStartPre=+")) for l in unit_f_lines)
assert not any(l.startswith("PrivateDevices=") for l in unit_f_lines), "a user unit must not have PrivateDevices="
init_lines_f = (cdir_f / "init.log").read_text(encoding="utf-8").splitlines()
assert "systemctl --user daemon-reload" in init_lines_f, init_lines_f
assert "systemctl --user try-restart olivares" in init_lines_f, f"upgraded active user unit must try-restart: {init_lines_f}"
# Idempotent rerun over already-upgraded user unit must not try-restart.
(cdir_f / "init.log").unlink()
res_f2 = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_f), "--start"],
    env=env_f, capture_output=True, text=True, timeout=30,
)
assert res_f2.returncode == 0, (res_f2.returncode, res_f2.stdout, res_f2.stderr)
init_lines_f2 = (cdir_f / "init.log").read_text(encoding="utf-8").splitlines()
assert "systemctl --user try-restart olivares" not in init_lines_f2, init_lines_f2

# Case G: Failed (never-started) 1.0.5 user unit on Debian 12 (full probe fails 218/CAPABILITIES,
# reduced probe passes) -> upgrade replaces the unit with only the directives systemd 252 refuses also stripped,
# keeps ProtectSystem=full/ProtectControlGroups=true/ReadOnlyPaths=/BindPaths=/DeviceAllow=,
# calls systemctl --user reset-failed olivares before enable --now olivares, and does not try-restart.
cdir_g = work / "upgrade-105-user-failed"
home_g = cdir_g / "home"
(home_g / ".local/bin").mkdir(parents=True)
(home_g / ".config/systemd/user").mkdir(parents=True)
(home_g / ".local/share/olivares").mkdir(parents=True)
(home_g / ".local/share/olivares").chmod(0o700)
bin_g = home_g / ".local/bin/olivares"
bin_g.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_g.chmod(0o755)
unit_g = home_g / ".config/systemd/user/olivares.service"
unit_g.write_text(render_legacy("systemd-1.0.5.service", "user", str(bin_g), str(home_g / ".local/share/olivares"), str(home_g / ".config/olivares/olivares.env")), encoding="utf-8")
(cdir_g / "acct").mkdir(parents=True)
(cdir_g / "acct/linger").write_text("yes\n", encoding="utf-8")
env_g = {
    "PATH": f"{fakebin}:/usr/bin:/bin",
    "HOME": str(home_g),
    "OLIVARES_OS": "linux",
    "OLIVARES_ASSET_ROOT": str(root),
    "ACCT_STATE": str(cdir_g / "acct"),
    "INIT_LOG": str(cdir_g / "init.log"),
    "MKTEMP_LOG": str(cdir_g / "mktemp.log"),
    "RESTORECON_LOG": str(cdir_g / "restorecon.log"),
    "OWNER_LOG": str(cdir_g / "owner.log"),
    "PROBE_LOG": str(cdir_g / "probe.log"),
    "PROBE_MODE": "full_fail_218_red",
    "SYSTEMD_VERSION": "252",
    "SYSTEMCTL_ACTIVE": "no",
    "SYSTEMCTL_FAILED": "yes",
    "LINGER_INITIAL": "yes",
}
res_g = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_g), "--start"],
    env=env_g, capture_output=True, text=True, timeout=30,
)
assert res_g.returncode == 0, (res_g.returncode, res_g.stdout, res_g.stderr)
assert "cannot apply CapabilityBoundingSet, ProtectClock, or ProtectKernelModules" in res_g.stdout, res_g.stdout
unit_g_lines = [l.strip() for l in unit_g.read_text(encoding="utf-8").splitlines() if l.strip() and not l.lstrip().startswith("#")]
assert "SystemCallFilter=seccomp" in unit_g_lines
for omitted in ("CapabilityBoundingSet=", "PrivateDevices=", "ProtectClock=", "ProtectKernelModules="):
    assert not any(l.startswith(omitted) for l in unit_g_lines), f"reduced user unit must omit {omitted}"
for kept in ("ProtectSystem=full", "ProtectControlGroups=true", "BindPaths=-/dev/net/tun",
             "DeviceAllow=/dev/net/tun rw", "ReadOnlyPaths=-/sys/fs/bpf -/sys/kernel/debug -/sys/kernel/tracing"):
    assert kept in unit_g_lines, f"reduced user unit must keep {kept}"
init_lines_g = (cdir_g / "init.log").read_text(encoding="utf-8").splitlines()
assert "systemctl --user daemon-reload" in init_lines_g, init_lines_g
assert "systemctl --user reset-failed olivares" in init_lines_g, f"failed upgraded user unit must reset-failed: {init_lines_g}"
assert init_lines_g.index("systemctl --user reset-failed olivares") < init_lines_g.index("systemctl --user enable --now olivares"), init_lines_g
assert "systemctl --user try-restart olivares" not in init_lines_g, init_lines_g

# Case H1: Upgrade path reduced -> full (e.g., Debian 12 -> Debian 13 dist-upgrade where the
# full probe now passes): unedited reduced unit is upgraded to full and active service restarts;
# operator-edited reduced unit is still refused.
(cdir_g / "init.log").unlink()
env_g_full = dict(env_g, PROBE_MODE="full_ok", SYSTEMD_VERSION="257", SYSTEMCTL_ACTIVE="yes", SYSTEMCTL_FAILED="no")
res_g_up = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_g), "--start"],
    env=env_g_full, capture_output=True, text=True, timeout=30,
)
assert res_g_up.returncode == 0, (res_g_up.returncode, res_g_up.stdout, res_g_up.stderr)
assert "upgrading the unedited reduced service unit:" in res_g_up.stdout, res_g_up.stdout
unit_g_full_lines = [l.strip() for l in unit_g.read_text(encoding="utf-8").splitlines() if l.strip() and not l.lstrip().startswith("#")]
for restored in ("CapabilityBoundingSet=", "ProtectClock=true", "ProtectKernelModules=true"):
    assert restored in unit_g_full_lines, f"upgraded reduced->full unit must restore {restored}"
assert not any(l.startswith("PrivateDevices=") for l in unit_g_full_lines), "a user unit must not have PrivateDevices="
init_lines_g_up = (cdir_g / "init.log").read_text(encoding="utf-8").splitlines()
assert "systemctl --user try-restart olivares" in init_lines_g_up, init_lines_g_up

# Edited unit still refused.
unit_g.write_text(unit_g.read_text(encoding="utf-8") + "# operator edit\n", encoding="utf-8")
res_g_ed = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_g)],
    env=dict(env_g_full, PROBE_MODE="full_fail_218_red"), capture_output=True, text=True, timeout=30,
)
assert res_g_ed.returncode == 1 and "refusing to replace existing service file:" in res_g_ed.stderr, (res_g_ed.returncode, res_g_ed.stderr)

# Case H2: Both full and reduced probes fail -> refuses (exit 1) and writes NOTHING to disk.
cdir_h2 = work / "probe-both-fail"
home_h2 = cdir_h2 / "home"
(home_h2 / ".local/bin").mkdir(parents=True)
bin_h2 = home_h2 / ".local/bin/olivares"
bin_h2.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_h2.chmod(0o755)
env_h2 = dict(env_g, HOME=str(home_h2), PROBE_MODE="both_fail", PROBE_LOG=str(cdir_h2 / "probe.log"))
res_h2 = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_h2)],
    env=env_h2, capture_output=True, text=True, timeout=30,
)
assert res_h2.returncode == 1, (res_h2.returncode, res_h2.stdout, res_h2.stderr)
assert "rejected both the full" in res_h2.stderr and "226/NAMESPACE" in res_h2.stderr and "nothing was written" in res_h2.stderr, res_h2.stderr
assert not (home_h2 / ".config/systemd/user/olivares.service").exists(), "unit must not be written when probes fail"
assert not (home_h2 / ".config/olivares/olivares.env").exists(), "config must not be written when probes fail"
assert not (home_h2 / ".local/share/olivares").exists(), "data dir must not be created when probes fail"

# Case H3: Probe bus unreachable -> version fallback (252 -> reduced with fallback note; 257 -> full with fallback note).
for ver_tag, want_reduced in (("252", True), ("257", False)):
    cdir_fb = work / f"probe-fallback-{ver_tag}"
    home_fb = cdir_fb / "home"
    (home_fb / ".local/bin").mkdir(parents=True)
    bin_fb = home_fb / ".local/bin/olivares"
    bin_fb.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    bin_fb.chmod(0o755)
    env_fb = dict(env_g, HOME=str(home_fb), PROBE_MODE="bus_down", SYSTEMD_VERSION=ver_tag, PROBE_LOG=str(cdir_fb / "probe.log"))
    res_fb = subprocess.run(
        ["/bin/sh", str(root / "scripts/install-service.sh"),
         "--user", "--init", "systemd", "--binary", str(bin_fb)],
        env=env_fb, capture_output=True, text=True, timeout=30,
    )
    assert res_fb.returncode == 0, (ver_tag, res_fb.returncode, res_fb.stdout, res_fb.stderr)
    assert "probe unavailable" in res_fb.stdout and "fallback" in res_fb.stdout, res_fb.stdout
    fb_lines = [l.strip() for l in (home_fb / ".config/systemd/user/olivares.service").read_text(encoding="utf-8").splitlines() if l.strip() and not l.lstrip().startswith("#")]
    if want_reduced:
        assert not any(l.startswith("CapabilityBoundingSet=") for l in fb_lines)
        assert "ProtectSystem=full" in fb_lines
    else:
        assert "CapabilityBoundingSet=" in fb_lines
        assert "ProtectClock=true" in fb_lines
    assert not any(l.startswith("PrivateDevices=") for l in fb_lines), "a user unit must not have PrivateDevices="

# Case H4 (Remark 2): first_boot_diagnosis prints `systemd unit state:` even when tls.crt
# already exists from a prior boot.
cdir_h4 = work / "diag-with-existing-tls"
home_h4 = cdir_h4 / "home"
(home_h4 / ".local/bin").mkdir(parents=True)
(home_h4 / ".local/share/olivares").mkdir(parents=True)
(home_h4 / ".local/share/olivares").chmod(0o700)
(home_h4 / ".local/share/olivares/tls.crt").write_text("prior-boot-cert\n", encoding="utf-8")
bin_h4 = home_h4 / ".local/bin/olivares"
bin_h4.write_text("#!/bin/sh\nif [ \"$1\" = readyz ] && [ \"$2\" = --help ]; then exit 0; fi\nif [ \"$1\" = readyz ]; then echo 'connect: connection refused'; exit 1; fi\nexit 0\n", encoding="utf-8")
bin_h4.chmod(0o755)
failbin = cdir_h4 / "failbin"
failbin.mkdir()
(failbin / "curl").write_text("#!/bin/sh\nexit 7\n", encoding="utf-8")
(failbin / "curl").chmod(0o755)
(failbin / "sleep").write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
(failbin / "sleep").chmod(0o755)
env_h4 = dict(env_g, PATH=f"{failbin}:{fakebin}:/usr/bin:/bin", HOME=str(home_h4),
              PROBE_MODE="full_ok", SYSTEMCTL_ACTIVE="no", SYSTEMCTL_FAILED="yes",
              SYSTEMCTL_SHOW_FAILED="yes", INIT_LOG=str(cdir_h4 / "init.log"))
res_h4 = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_h4), "--start"],
    env=env_h4, capture_output=True, text=True, timeout=30,
)
assert res_h4.returncode == 1, (res_h4.returncode, res_h4.stderr)
assert "local readiness diagnosis (one 5s probe" in res_h4.stderr, res_h4.stderr
assert "systemd unit state: ActiveState=failed SubState=failed Result=exit-code ExecMainStatus=2" in res_h4.stderr, res_h4.stderr

# Case H5 (R1): Unrelated full-probe failure (status=203/EXEC, even with 'exit-code' and '218' in
# unit name, when reduced would succeed) MUST refuse with the real error, NEVER try reduced, and
# write NOTHING to disk. Direct exit status 243 (EXIT_CREDENTIALS) DOES fall through to reduced.
cdir_h5 = work / "probe-unrelated-fail"
home_h5 = cdir_h5 / "home"
(home_h5 / ".local/bin").mkdir(parents=True)
bin_h5 = home_h5 / ".local/bin/olivares"
bin_h5.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_h5.chmod(0o755)
plog_h5 = cdir_h5 / "probe.log"
res_h5 = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_h5)],
    env=dict(env_g, HOME=str(home_h5), PROBE_MODE="full_unrelated", PROBE_LOG=str(plog_h5)),
    capture_output=True, text=True, timeout=30,
)
assert res_h5.returncode == 1, (res_h5.returncode, res_h5.stdout, res_h5.stderr)
assert "203/EXEC" in res_h5.stderr and "nothing was written" in res_h5.stderr, res_h5.stderr
assert "rejected both" not in res_h5.stderr, f"unrelated failure must not try reduced: {res_h5.stderr}"
plog_lines_h5 = plog_h5.read_text(encoding="utf-8").splitlines()
assert len(plog_lines_h5) == 2 and plog_lines_h5[1].startswith("probe has_prop=1 has_full_only=1"), plog_lines_h5
assert not (home_h5 / ".config/systemd/user/olivares.service").exists()
assert not (home_h5 / ".config/olivares/olivares.env").exists()
assert not (home_h5 / ".local/share/olivares").exists()

# Direct rc=243 (EXIT_CREDENTIALS) -> reduced installs cleanly.
res_h5_243 = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_h5)],
    env=dict(env_g, HOME=str(home_h5), PROBE_MODE="full_fail_243_rc", PROBE_LOG=str(cdir_h5 / "probe243.log")),
    capture_output=True, text=True, timeout=30,
)
assert res_h5_243.returncode == 0, (res_h5_243.returncode, res_h5_243.stderr)
u_243 = (home_h5 / ".config/systemd/user/olivares.service").read_text(encoding="utf-8").splitlines()
assert not any(l.startswith("CapabilityBoundingSet=") for l in u_243)

# Case H6 (R3): Unknown systemd version (no systemctl on PATH) -> reduced + note;
# offline --root reads TARGET root's version (not host's):
#   - target root 252 (dpkg status and libsystemd-shared) from a 257 host -> reduced + note
#   - target root 257 (libsystemd-shared) from a 252 host -> full + note
#   - empty target root (unknown) from a 257 host -> reduced + note
cdir_h6 = work / "r3-target-root"
# 6a. No systemctl on PATH (only basic POSIX utilities, no systemctl/systemd-run)
nosys_bin = cdir_h6 / "nosys-bin"
nosys_bin.mkdir(parents=True)
for cmd in ("sh", "awk", "sed", "grep", "tr", "head", "mkdir", "chmod", "mv", "rm", "cp", "cmp", "mktemp", "dirname", "basename", "id", "stat", "cat", "uname", "env", "date", "printf", "touch"):
    p = shutil.which(cmd)
    if p:
        os.symlink(p, nosys_bin / cmd)
home_6a = cdir_h6 / "home-6a"
(home_6a / ".local/bin").mkdir(parents=True)
bin_6a = home_6a / ".local/bin/olivares"
bin_6a.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_6a.chmod(0o755)
res_6a = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--init", "systemd", "--binary", str(bin_6a)],
    env={"PATH": str(nosys_bin), "HOME": str(home_6a), "OLIVARES_OS": "linux", "OLIVARES_ASSET_ROOT": str(root)},
    capture_output=True, text=True, timeout=30,
)
assert res_6a.returncode == 0, (res_6a.returncode, res_6a.stdout, res_6a.stderr)
assert "systemd version unknown, using reduced user-unit hardening" in res_6a.stdout, res_6a.stdout
u_6a = (home_6a / ".config/systemd/user/olivares.service").read_text(encoding="utf-8").splitlines()
assert not any(l.startswith("CapabilityBoundingSet=") for l in u_6a)
assert "ProtectSystem=full" in u_6a

# 6b. Staged root with dpkg systemd 252 on a 257 host -> reduced + note
root_6b = cdir_h6 / "root-252-dpkg"
home_6b = cdir_h6 / "home-6b"
(root_6b / "var/lib/dpkg").mkdir(parents=True)
(root_6b / "var/lib/dpkg/status").write_text("Package: systemd\nStatus: install ok installed\nVersion: 252.39-1~deb12u2\n\n", encoding="utf-8")
bin_6b_staged = root_6b / str(home_6b).lstrip("/") / ".local/bin/olivares"
bin_6b_staged.parent.mkdir(parents=True)
bin_6b_staged.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_6b_staged.chmod(0o755)
res_6b = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--root", str(root_6b), "--init", "systemd", "--binary", str(home_6b / ".local/bin/olivares")],
    env=dict(env_g, HOME=str(home_6b), SYSTEMD_VERSION="257"),
    capture_output=True, text=True, timeout=30,
)
assert res_6b.returncode == 0, (res_6b.returncode, res_6b.stdout, res_6b.stderr)
assert "systemd 252 < 257 fallback" in res_6b.stdout, res_6b.stdout
u_6b = (root_6b / str(home_6b).lstrip("/") / ".config/systemd/user/olivares.service").read_text(encoding="utf-8").splitlines()
assert not any(l.startswith("CapabilityBoundingSet=") for l in u_6b)

# 6c. Staged root with libsystemd-shared-257.so on a 252 host -> full + note
root_6c = cdir_h6 / "root-257-lib"
home_6c = cdir_h6 / "home-6c"
(root_6c / "usr/lib/systemd").mkdir(parents=True)
(root_6c / "usr/lib/systemd/libsystemd-shared-257.so").write_text("", encoding="utf-8")
bin_6c_staged = root_6c / str(home_6c).lstrip("/") / ".local/bin/olivares"
bin_6c_staged.parent.mkdir(parents=True)
bin_6c_staged.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_6c_staged.chmod(0o755)
res_6c = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--root", str(root_6c), "--init", "systemd", "--binary", str(home_6c / ".local/bin/olivares")],
    env=dict(env_g, HOME=str(home_6c), SYSTEMD_VERSION="252"),
    capture_output=True, text=True, timeout=30,
)
assert res_6c.returncode == 0, (res_6c.returncode, res_6c.stdout, res_6c.stderr)
assert "systemd 257 >= 257 fallback" in res_6c.stdout, res_6c.stdout
u_6c = (root_6c / str(home_6c).lstrip("/") / ".config/systemd/user/olivares.service").read_text(encoding="utf-8").splitlines()
assert "CapabilityBoundingSet=" in u_6c and "ProtectClock=true" in u_6c
assert not any(l.startswith("PrivateDevices=") for l in u_6c), "a user unit must not have PrivateDevices="

# 6d. Empty staged root (version unknown) on a 257 host -> reduced + note
root_6d = cdir_h6 / "root-empty"
home_6d = cdir_h6 / "home-6d"
bin_6d_staged = root_6d / str(home_6d).lstrip("/") / ".local/bin/olivares"
bin_6d_staged.parent.mkdir(parents=True)
bin_6d_staged.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
bin_6d_staged.chmod(0o755)
res_6d = subprocess.run(
    ["/bin/sh", str(root / "scripts/install-service.sh"),
     "--user", "--root", str(root_6d), "--init", "systemd", "--binary", str(home_6d / ".local/bin/olivares")],
    env=dict(env_g, HOME=str(home_6d), SYSTEMD_VERSION="257"),
    capture_output=True, text=True, timeout=30,
)
assert res_6d.returncode == 0, (res_6d.returncode, res_6d.stdout, res_6d.stderr)
assert "systemd version unknown, using reduced user-unit hardening" in res_6d.stdout, res_6d.stdout
u_6d = (root_6d / str(home_6d).lstrip("/") / ".config/systemd/user/olivares.service").read_text(encoding="utf-8").splitlines()
assert not any(l.startswith("CapabilityBoundingSet=") for l in u_6d)

# Case H7 (R4): Probe timeout (outer timeout killing a hung full probe, AND systemd
# 'Finished with result: timeout' on baseline probe) -> refuses (rc=1) with plain message,
# writes NOTHING to disk.
for tmode, tname in (("hang_full", "outer-timeout"), ("timeout_base", "runtime-max-timeout")):
    cdir_t = work / f"r4-{tname}"
    home_t = cdir_t / "home"
    (home_t / ".local/bin").mkdir(parents=True)
    bin_t = home_t / ".local/bin/olivares"
    bin_t.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
    bin_t.chmod(0o755)
    res_t = subprocess.run(
        ["/bin/sh", str(root / "scripts/install-service.sh"),
         "--user", "--init", "systemd", "--binary", str(bin_t)],
        env=dict(env_g, HOME=str(home_t), PROBE_MODE=tmode, OLIVARES_SYSTEMD_PROBE_TIMEOUT="1",
                 PROBE_LOG=str(cdir_t / "probe.log")),
        capture_output=True, text=True, timeout=20,
    )
    assert res_t.returncode == 1, (tname, res_t.returncode, res_t.stdout, res_t.stderr)
    assert "timed out" in res_t.stderr and "nothing was written" in res_t.stderr, (tname, res_t.stderr)
    assert not (home_t / ".config/systemd/user/olivares.service").exists(), tname
    assert not (home_t / ".config/olivares/olivares.env").exists(), tname
    assert not (home_t / ".local/share/olivares").exists(), tname

print("ok - system & user --start probe, R1-R5 guards, fallback, reduced->full upgrade, failed-unit reset, diagnostics and try-restart verified")
PYSYS


printf '1..%d\n' "$passes"
