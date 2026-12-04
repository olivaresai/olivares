# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# edition-probe.sh — source this. The capability probes of docs-captures.sh, web-e2e-demo.sh and
# quickstart-smoke.sh accept a 403 only when its body says edition_required. That answer means
# «not in this edition» on a Community build alone: a build that names a paid edition serves the
# capability, so the same refusal there is a regression and the probe must fail.

# paid_edition_refused EDITION STATUS... — rc 0, with one line on stderr, when EDITION is not community
# and any STATUS is 403; rc 1 otherwise. The caller fails on rc 0.
paid_edition_refused() {
  local edition="$1" status
  shift
  [ "$edition" = community ] && return 1
  for status in "$@"; do
    if [ "$status" = 403 ]; then
      echo "ERROR: the $edition edition refused a capability it serves (403 edition_required)" >&2
      return 0
    fi
  done
  return 1
}

# modules_in_edition EDITION MODULES_JSON NAME... — the names, on one line, whose placement in MODULES_JSON
# (core/modulespec/modules.json) is at or below EDITION. A build answers 403 edition_required to a module
# selection that names a module placed above it, so a run on that build selects only what it carries. A name
# the file does not list fails: a stale request must not pass as an empty selection.
modules_in_edition() {
  python3 -I - "$@" <<'PY'
import json, sys
rank = {"community": 0, "engineer": 1, "business": 2, "enterprise": 3}
edition, path, *names = sys.argv[1:]
placed = {m["namespace"]: m["edition"] for m in json.load(open(path, encoding="utf8"))}
unknown = [n for n in names if n not in placed]
if edition not in rank or unknown:
    sys.exit("modules_in_edition: unknown edition or module: " + " ".join([edition] * (edition not in rank) + unknown))
print(" ".join(n for n in names if rank[placed[n]] <= rank[edition]))
PY
}
