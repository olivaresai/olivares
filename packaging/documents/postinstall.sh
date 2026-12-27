#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
set -eu

if command -v selinuxenabled >/dev/null 2>&1 && selinuxenabled \
  && command -v restorecon >/dev/null 2>&1 \
  && [ -d /usr/lib/olivares/markitdown ]; then
  restorecon -R /usr/lib/olivares/markitdown >/dev/null 2>&1 || true
fi
