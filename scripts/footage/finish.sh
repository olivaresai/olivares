#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# finish.sh FILE FOOTAGE_DIR: the redaction check, then the manifest line, for one recorded file.
# A file that fails the check is quarantined by it and still gets its (unshipped) manifest line.
# Needs FOOTAGE_DENY_PRIVATE and FOOTAGE_VALUES (the operator's private deny list and the take's
# known values, both mode 600, outside every repository). Exit: the redaction check's status, or
# the manifest's when the check passed.
set -euo pipefail
HERE="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
file=$1 footage=$2
for v in FOOTAGE_DENY_PRIVATE FOOTAGE_VALUES; do
  [ -n "${!v:-}" ] || { echo "finish: $v is not set; $file stays unchecked and unshipped" >&2; exit 2; }
done
check_rc=0
python3 -I "$HERE/redaction-check.py" --deny "$HERE/deny-list.txt" --deny "$FOOTAGE_DENY_PRIVATE" \
  --values "$FOOTAGE_VALUES" --quarantine "$footage/quarantine" "$file" || check_rc=$?
[ "$check_rc" = 0 ] || file="$footage/quarantine/$(basename -- "$file")"
python3 -I "$HERE/manifest.py" add --manifest "$footage/manifest.jsonl" "$file"
exit "$check_rc"
