# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# cjk-fonts.sh — source this. The console names its languages in their own script (Settings > Language:
# 日本語, 한국어, 中文), and a browser on a person's machine has fonts for them. A capture host without
# them draws those names blank, so a picture taken there shows text the product draws and the host
# cannot: the capture harness refuses such a host before it starts an engine.

# require_cjk_fonts — rc 0 when fontconfig knows a font for Japanese, Korean and Chinese; otherwise one
# line on stderr naming what is missing, and rc 1.
require_cjk_fonts() {
  local lang missing=""
  if ! command -v fc-list >/dev/null 2>&1; then
    echo "ERROR: this capture host has no fc-list, so it cannot say whether it has Japanese, Korean and Chinese fonts; install fontconfig and a CJK font (fonts-noto-cjk)" >&2
    return 1
  fi
  for lang in ja ko zh; do
    [ -n "$(fc-list ":lang=$lang" family 2>/dev/null)" ] || missing="${missing:+$missing }$lang"
  done
  if [ -n "$missing" ]; then
    echo "ERROR: this capture host has no font for $missing; the console's language names would be blank in the pictures. Install a CJK font (fonts-noto-cjk) first" >&2
    return 1
  fi
  return 0
}
