# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# review-output.sh — source this. The capture harness starts each run with empty outputs: the
# documentation captures (web/playwright-report/docs), the review set (web/playwright-report/review) and
# the directory REVIEW_CAPTURE_DIR names, relative to web/, where the wave A kit writes. A file left by an
# earlier run would otherwise sit beside the new pictures and stay listed in captures.txt.

# check_review_output ROOT — rc 0 when REVIEW_CAPTURE_DIR is empty or names a directory under
# ROOT/web/playwright-report; otherwise one line on stderr and rc 1. It removes nothing.
check_review_output() {
  local root="$1" base out
  [ -n "${REVIEW_CAPTURE_DIR:-}" ] || return 0
  base="$(realpath -m -- "$root/web/playwright-report")"
  out="$(cd "$root/web" && realpath -m -- "$REVIEW_CAPTURE_DIR")"
  case "$out/" in
  "$base"/?*/) return 0 ;;
  esac
  echo "ERROR: REVIEW_CAPTURE_DIR must be a directory under web/playwright-report, not $REVIEW_CAPTURE_DIR" >&2
  return 1
}

# clear_capture_outputs ROOT — empties docs/, review/ and the REVIEW_CAPTURE_DIR directory; refuses
# (rc 1, nothing removed) a REVIEW_CAPTURE_DIR outside web/playwright-report.
clear_capture_outputs() {
  local root="$1"
  check_review_output "$root" || return 1
  rm -rf "$root/web/playwright-report/docs" "$root/web/playwright-report/review"
  if [ -n "${REVIEW_CAPTURE_DIR:-}" ]; then
    rm -rf "$(cd "$root/web" && realpath -m -- "$REVIEW_CAPTURE_DIR")"
  fi
}
