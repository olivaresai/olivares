#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
set -euo pipefail

# Exercise the actual migration and native installer in an offline 26.10 layout.
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
scratch="$(mktemp -d "${TMPDIR:-/tmp}/olivares-agentops-upgrade.XXXXXX")"
trap 'rm -rf -- "$scratch"' EXIT
helper="$root/packaging/service/migrate-agentops-dropin.sh"
dropin="$scratch/agentops.conf"

render_old() {
  python3 - "$root/scripts/fixtures/package-upgrade/agentops-26.10.conf" "$dropin" "$1" <<'PY'
from pathlib import Path
import sys
src, dst, workspace = sys.argv[1:]
data = '/var/lib/olivares'
quote = lambda v: '"'+v+'"' if ' ' in v else v
default = workspace == data+'/workspaces'
values = {
 'DATA_DIR': data, 'WORKSPACE_DIR': workspace,
 'RUNTIME_ENV': '/etc/olivares/agentops.env', 'CLAUDE_HOME': quote(data+'/claude-home'),
 'RUN_DIR': quote(data+'/run'),
 'WORKSPACE_PRE': 'ExecStartPre=/usr/bin/install -d -m 0750 '+quote(workspace) if default else
   '# workspace '+workspace+' is an explicitly selected external directory: not created or re-moded at start',
 'WORKSPACE_RW': ('-' if default else '')+quote(workspace),
}
text = Path(src).read_text()
for key, value in values.items(): text = text.replace('@'+key+'@', value)
home = workspace.startswith(('/home/', '/root/', '/run/user/'))
bind = home or workspace.startswith(('/tmp/', '/var/tmp/'))
text = text.replace('@WORKSPACE_PROTECT_HOME@\n', 'ProtectHome=tmpfs\n' if home else '')
text = text.replace('@WORKSPACE_BIND@\n', 'BindPaths='+quote(workspace)+'\n' if bind else '')
Path(dst).write_text(text)
PY
  chmod 0644 "$dropin"
}

for workspace in /var/lib/olivares/workspaces /home/operator/project '/home/operator/my project' /tmp/project /srv/project; do
  render_old "$workspace"
  /bin/sh "$helper" "$dropin"
  grep -qx 'ProtectHome=false' "$dropin"
  grep -qx 'ProtectSystem=full' "$dropin"
  grep -qx 'PrivateTmp=false' "$dropin"
  grep -qx 'MemoryDenyWriteExecute=false' "$dropin"
  grep -qx 'Environment=HOME=/var/lib/olivares/claude-home' "$dropin"
  grep -Fq "$workspace" "$dropin"
  [[ "$(stat -c %a "$dropin")" == 644 ]]
  cp "$dropin" "$scratch/once"
  /bin/sh "$helper" "$dropin" >/dev/null
  cmp "$dropin" "$scratch/once"
  printf 'ok - exact 26.10 layout upgraded, HOME retained: %s\n' "$workspace"
done

for edit in comment directive duplicate reordered leading-home leading-tmp truncated; do
  render_old /home/operator/project
  case "$edit" in
    comment) printf '# my local policy\n' >> "$dropin" ;;
    directive) sed -i 's/MemoryDenyWriteExecute=false/MemoryDenyWriteExecute=true/' "$dropin" ;;
    duplicate) printf 'ProtectHome=tmpfs\n' >> "$dropin" ;;
    reordered) sed -i '/^ProtectHome=tmpfs$/d; /\[Service\]/a ProtectHome=tmpfs' "$dropin" ;;
    leading-home) sed -i '/^ProtectHome=tmpfs$/d; /^BindPaths=/d' "$dropin"; sed -i '1i ProtectHome=tmpfs\nBindPaths=/home/operator/project' "$dropin" ;;
    leading-tmp) render_old /tmp/project; sed -i '/^BindPaths=/d' "$dropin"; sed -i '1i BindPaths=/tmp/project' "$dropin" ;;
    truncated) truncate -s -1 "$dropin" ;;
  esac
  cp "$dropin" "$scratch/custom"
  helper_out="$(/bin/sh "$helper" "$dropin")"
  grep -q 'kept existing drop-in.*overrides the base unit' <<<"$helper_out"
  cmp "$dropin" "$scratch/custom"
  printf 'ok - hand edit preserved byte for byte: %s\n' "$edit"
done
rm "$dropin"
cp "$scratch/custom" "$scratch/linked-before"
ln -s "$scratch/custom" "$dropin"
/bin/sh "$helper" "$dropin" >/dev/null
[[ -L "$dropin" ]]
cmp "$scratch/custom" "$scratch/linked-before"
printf 'ok - linked drop-in preserved\n'

image="$scratch/native"
mkdir -p "$image/etc/systemd/system" "$image/usr/local/bin"
printf '#!/bin/sh\nexit 0\n' > "$image/usr/local/bin/olivares"
chmod 0755 "$image/usr/local/bin/olivares"
sed -e 's|@USER_LINE@|User=olivares|' -e 's|@GROUP_LINE@|Group=olivares|' \
  -e 's|@CONFIG@|/etc/olivares/olivares.env|g' -e 's|@BINARY@|/usr/local/bin/olivares|g' \
  -e 's|@DATA_DIR@|/var/lib/olivares|g' -e 's|@PROTECT_HOME@|true|' \
  -e '/@BIND_PATHS@/d' -e 's|@WANTED_BY@|multi-user.target|' \
  "$root/packaging/service/systemd-26.10.service" > "$image/etc/systemd/system/olivares.service"
/bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image" --binary /usr/local/bin/olivares
grep -qx 'ProtectHome=false' "$image/etc/systemd/system/olivares.service"
printf 'ok - native 26.10 base unit upgraded\n'

# The unit of 0.1 and 0.2 is recognized the same way: unedited, it is replaced; with any
# local edit, the installer refuses and leaves it byte for byte.
render_unit() { # <image> <release>: the frozen unit that release rendered
  mkdir -p "$1/etc/systemd/system" "$1/usr/local/bin"
  printf '#!/bin/sh\nexit 0\n' > "$1/usr/local/bin/olivares"
  chmod 0755 "$1/usr/local/bin/olivares"
  sed -e 's|@USER_LINE@|User=olivares|' -e 's|@GROUP_LINE@|Group=olivares|' \
    -e 's|@CONFIG@|/etc/olivares/olivares.env|g' -e 's|@BINARY@|/usr/local/bin/olivares|g' \
    -e 's|@DATA_DIR@|/var/lib/olivares|g' -e 's|@WANTED_BY@|multi-user.target|' \
    -e 's|@CAPABILITIES@|CAP_NET_BIND_SERVICE|g' \
    -e '/^@STATE_DIRECTORY_LINE@$/d' \
    "$root/packaging/service/systemd-$2.service" > "$1/etc/systemd/system/olivares.service"
}
image02="$scratch/native-0.2"
render_unit "$image02" 0.2
grep -qx 'RestrictNamespaces=user net' "$image02/etc/systemd/system/olivares.service"
/bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image02" --binary /usr/local/bin/olivares
grep -qx 'RestrictNamespaces=user net mnt pid ipc uts' "$image02/etc/systemd/system/olivares.service"
grep -qx 'SystemCallFilter=mount' "$image02/etc/systemd/system/olivares.service"
printf 'ok - native 0.2 base unit upgraded\n'
image02edit="$scratch/native-0.2-edited"
render_unit "$image02edit" 0.2
printf '# local edit\n' >> "$image02edit/etc/systemd/system/olivares.service"
cp -p "$image02edit/etc/systemd/system/olivares.service" "$scratch/edited-before"
if /bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image02edit" \
    --binary /usr/local/bin/olivares >"$scratch/edited.out" 2>&1; then
  printf 'not ok - an edited 0.2 unit was replaced\n' >&2; exit 1
fi
grep -q 'refusing to replace existing service file' "$scratch/edited.out"
cmp -s "$scratch/edited-before" "$image02edit/etc/systemd/system/olivares.service"
printf 'ok - edited 0.2 base unit refused and untouched\n'

# The unit 0.5 rendered has no stop or restart limits; unedited, it is replaced by one
# that has them.
image05="$scratch/native-0.5"
render_unit "$image05" 0.5
if grep -q '^KillMode=' "$image05/etc/systemd/system/olivares.service"; then
  printf 'not ok - the frozen 0.5 unit already sets KillMode\n' >&2; exit 1
fi
/bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image05" --binary /usr/local/bin/olivares
grep -qx 'KillMode=mixed' "$image05/etc/systemd/system/olivares.service"
grep -qx 'StartLimitBurst=5' "$image05/etc/systemd/system/olivares.service"
printf 'ok - native 0.5 base unit upgraded\n'

# The unit 0.7 to 0.9 rendered ends the caller of a system call its filter refuses, so a
# person's terminal closed at its start; unedited, it is replaced by one that answers EPERM.
image09="$scratch/native-0.9"
render_unit "$image09" 0.9
if grep -q '^SystemCallErrorNumber=' "$image09/etc/systemd/system/olivares.service"; then
  printf 'not ok - the frozen 0.9 unit already sets SystemCallErrorNumber\n' >&2; exit 1
fi
/bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image09" --binary /usr/local/bin/olivares
grep -qx 'SystemCallErrorNumber=EPERM' "$image09/etc/systemd/system/olivares.service"
printf 'ok - native 0.9 base unit upgraded\n'

# The unit 1.0.0 rendered hides /dev/net/tun and refuses what pasta needs, so a session had no
# route for git over SSH; unedited, it is replaced by one that gives the session its route.
image10="$scratch/native-1.0"
render_unit "$image10" 1.0
if grep -q '^BindPaths=-/dev/net/tun$' "$image10/etc/systemd/system/olivares.service"; then
  printf 'not ok - the frozen 1.0 unit already binds /dev/net/tun\n' >&2; exit 1
fi
/bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image10" --binary /usr/local/bin/olivares
grep -qx 'BindPaths=-/dev/net/tun' "$image10/etc/systemd/system/olivares.service"
grep -qx 'DeviceAllow=/dev/net/tun rw' "$image10/etc/systemd/system/olivares.service"
grep -qx 'RestrictNamespaces=user net mnt pid ipc uts' "$image10/etc/systemd/system/olivares.service"
grep -qx 'SystemCallFilter=pivot_root umount2' "$image10/etc/systemd/system/olivares.service"
printf 'ok - native 1.0 base unit upgraded\n'
image10edit="$scratch/native-1.0-edited"
render_unit "$image10edit" 1.0
printf '# local edit\n' >> "$image10edit/etc/systemd/system/olivares.service"
cp -p "$image10edit/etc/systemd/system/olivares.service" "$scratch/edited10-before"
if /bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$image10edit" \
    --binary /usr/local/bin/olivares >"$scratch/edited10.out" 2>&1; then
  printf 'not ok - an edited 1.0 unit was replaced\n' >&2; exit 1
fi
grep -q 'refusing to replace existing service file' "$scratch/edited10.out"
cmp -s "$scratch/edited10-before" "$image10edit/etc/systemd/system/olivares.service"
printf 'ok - edited 1.0 base unit refused and untouched\n'

# The units of 1.0.1 (pre-1.0.2 TUN route) and 1.0.2-1.0.5 (NotifyAccess + pre-start
# license owner repair) predate SystemCallFilter=seccomp, and that of 1.0.6 reloads with
# /bin/kill, which not every system has; unedited, each upgrades cleanly while any local
# edit is refused and preserved byte for byte.
for rel in 1.0.1 1.0.5 1.0.6; do
  gains='SystemCallFilter=seccomp'
  [ "$rel" != 1.0.6 ] || gains="ExecReload=/usr/bin/env sh -c 'kill -HUP \"\$MAINPID\"'"
  img="$scratch/native-$rel"
  render_unit "$img" "$rel"
  if grep -Fqx "$gains" "$img/etc/systemd/system/olivares.service"; then
    printf 'not ok - the frozen %s unit already has: %s\n' "$rel" "$gains" >&2; exit 1
  fi
  out="$(/bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$img" --binary /usr/local/bin/olivares)"
  grep -Fq "upgrading the unedited $rel service unit:" <<<"$out"
  grep -Fqx "$gains" "$img/etc/systemd/system/olivares.service"
  printf 'ok - native %s base unit upgraded\n' "$rel"

  imgedit="$scratch/native-$rel-edited"
  render_unit "$imgedit" "$rel"
  printf '# local edit\n' >> "$imgedit/etc/systemd/system/olivares.service"
  cp -p "$imgedit/etc/systemd/system/olivares.service" "$scratch/edited-$rel-before"
  if /bin/sh "$root/scripts/install-service.sh" --system --init systemd --root "$imgedit" \
      --binary /usr/local/bin/olivares >"$scratch/edited-$rel.out" 2>&1; then
    printf 'not ok - an edited %s unit was replaced\n' "$rel" >&2; exit 1
  fi
  grep -q 'refusing to replace existing service file' "$scratch/edited-$rel.out"
  cmp -s "$scratch/edited-$rel-before" "$imgedit/etc/systemd/system/olivares.service"
  printf 'ok - edited %s base unit refused and untouched\n' "$rel"
done
