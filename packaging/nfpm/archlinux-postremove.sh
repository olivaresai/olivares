#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Arch Linux post_remove. nFPM copies this body into `function post_remove() { ... }`
# in .INSTALL; pacman calls it as post_remove OLD after the package files are gone.
# pacman's own systemd hook reloads unit files. It deliberately does NOT delete
# /var/lib/olivares or the `olivares` account: that directory holds the append-only
# audit ledger, the audit signing key and TLS material. To purge, run the
# manifest-checked command BEFORE removing the package:
#   sudo olivares uninstall --purge --data-dir /var/lib/olivares --yes
# The package's own state in /var/lib/olivares-package goes with the package, as when the
# rpm and apk packages are removed: a record left behind would tell a later install that
# the package created an account the administrator has made since.
set -eu

package_state_dir=/var/lib/olivares-package
if [ -d "$package_state_dir" ] && [ ! -L "$package_state_dir" ] &&
  [ "$(stat -c %u "$package_state_dir" 2>/dev/null)" = "$(id -u)" ]; then
  for olv_name in install-state install-state.tmp install-manifest.json.new .mv-probe-a .mv-probe-b; do
    rm -f "$package_state_dir/$olv_name" 2>/dev/null || true
  done
  rmdir "$package_state_dir" 2>/dev/null || true
fi

cat <<'NOTICE'
Olivares AI removed. /etc/olivares/olivares.env, /var/lib/olivares and the olivares account remain.
NOTICE
