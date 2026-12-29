#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The Debian postrm of olivares-documents: unloads and deletes the AppArmor profile of the document converter,
# also when the package goes back to a release that has none. It never fails the package.
set -u

case "${1-}" in
  remove|purge|disappear) ;;
  upgrade) dpkg --compare-versions "${2-}" lt 1.0.7~~ || exit 0 ;;
  *) exit 0 ;;
esac

directory=/etc/apparmor.d
profile=$directory/olivares-documents
policy=/sys/kernel/security/apparmor
cache=/var/cache/apparmor

# By name, not with apparmor_parser: that one reads the file, and a mistake in local/ would keep the profile loaded.
if grep -q '^olivares-documents ' "$policy/profiles" 2>/dev/null; then
  printf %s olivares-documents 2>/dev/null >"$policy/.remove" ||
    echo "olivares-documents: the AppArmor profile stays loaded until the next start of this host" >&2
fi
if [ -f "$profile" ] && [ ! -L "$profile" ]; then
  rm -f "$profile" || echo "olivares-documents: cannot delete $profile" >&2
fi
rm -f "$cache"/*/olivares-documents || true
# A purge takes the settings too: lines of the administrator's own, and the links of aa-disable and aa-complain.
if [ "$1" = purge ] && [ ! -e "$profile" ] && [ ! -L "$profile" ]; then
  rm -f "$directory/local/olivares-documents" "$directory/disable/olivares-documents" \
    "$directory/force-complain/olivares-documents" || true
fi
exit 0
