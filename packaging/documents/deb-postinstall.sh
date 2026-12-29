#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The Debian postinst of olivares-documents: places and loads the AppArmor profile of the document converter.
# It never fails the package: without the profile the converter works and keeps its other limits, and
# olivares doctor says that it has no profile.
set -u

case "${1-}" in
  configure|abort-upgrade|abort-remove|abort-deconfigure) ;;
  *) exit 0 ;;
esac

shipped=/usr/share/olivares/apparmor/olivares-documents
profile=/etc/apparmor.d/olivares-documents
policy=/sys/kernel/security/apparmor

without() {
  echo "olivares-documents: $1; the document converter runs without its AppArmor profile (sudo olivares doctor)" >&2
  exit 0
}

if [ -L "$profile" ] || { [ -e "$profile" ] && [ ! -f "$profile" ]; }; then
  without "$profile is not a regular file and stays as it is"
fi
# No AppArmor policy is managed here (a container, or AppArmor is off): only a file already there is renewed.
if [ ! -d "$policy" ]; then
  [ ! -f "$profile" ] || install -m 0644 "$shipped" "$profile" || without "cannot write $profile"
  exit 0
fi
command -v apparmor_parser >/dev/null 2>&1 || without "apparmor_parser is not installed"
install -m 0644 "$shipped" "$profile" || without "cannot write $profile"
if ! apparmor_parser -r -W -T "$profile"; then
  # The file would fail apparmor.service at the next start, and an earlier version still loaded may not
  # know this release's converter.
  rm -f "$profile"
  printf %s olivares-documents 2>/dev/null >"$policy/.remove" || true
  without "AppArmor refused the profile"
fi
exit 0
