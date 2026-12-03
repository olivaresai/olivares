#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The capability probes of docs-captures.sh, web-e2e-demo.sh and quickstart-smoke.sh accept a 403 only
# when its body says edition_required. That answer means «not in this edition» on a Community
# build alone: a build that names a paid edition serves the capability, so its refusal is a regression.
# scripts/lib/edition-probe.sh holds the one rule; this test pins it and that each probe applies it once
# the build's edition is read.
set -u -o pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
ok=0
fail=0
paso() { printf 'ok   %s\n' "$1"; ok=$((ok + 1)); }
malo() { printf 'FAIL %s\n' "$1"; fail=$((fail + 1)); }

# shellcheck source=lib/edition-probe.sh
if ! . "$ROOT/scripts/lib/edition-probe.sh" 2>/dev/null || ! declare -F paid_edition_refused >/dev/null; then
	malo "scripts/lib/edition-probe.sh does not define paid_edition_refused"
	printf '\ntest-edition-probe: %d passed, %d failed\n' "$ok" "$fail"
	exit 1
fi

refused() { # expect rc and arguments
	local want="$1" got
	shift
	paid_edition_refused "$@" 2>/dev/null
	got=$?
	if [ "$got" = "$want" ]; then
		paso "paid_edition_refused $* -> rc $got"
	else
		malo "paid_edition_refused $* -> rc $got, expected $want"
	fi
}
# rc 0: a paid edition refused a capability it serves. rc 1: nothing to refuse.
refused 1 community 403 200
refused 1 community 403 403
refused 1 community 200 200
refused 0 business 403 200
refused 0 enterprise 200 403
refused 1 business 200 200
refused 1 enterprise 501 200
if paid_edition_refused business 403 200 2>&1 >/dev/null | grep -q 'business edition refused'; then
	paso "the refusal names the edition in one line on stderr"
else
	malo "the refusal does not name the edition"
fi

# A module selection that names a module placed above the build answers 403 edition_required, so the
# capture run selects only what its build carries (placement: core/modulespec/modules.json).
placed="$ROOT/core/modulespec/modules.json"
selects() { # edition, expected names, requested names
	local edition="$1" want="$2" got
	shift 2
	got="$(modules_in_edition "$edition" "$placed" "$@" 2>/dev/null)"
	if [ "$got" = "$want" ]; then
		paso "modules_in_edition $edition keeps: ${want:-nothing}"
	else
		malo "modules_in_edition $edition returned '$got', expected '$want'"
	fi
}
selects community "sessions gitpublish" sessions accessmap gitpublish adoption
selects engineer "sessions accessmap gitpublish" sessions accessmap gitpublish adoption
selects business "sessions accessmap gitpublish adoption" sessions accessmap gitpublish adoption
selects enterprise "adoption" adoption
selects community "" accessmap adoption
if modules_in_edition community "$placed" sessions no-such-module >/dev/null 2>&1; then
	malo "modules_in_edition accepted a module the placement file does not list"
else
	paso "modules_in_edition refuses a module the placement file does not list"
fi
if modules_in_edition gold "$placed" sessions >/dev/null 2>&1; then
	malo "modules_in_edition accepted an unknown edition"
else
	paso "modules_in_edition refuses an unknown edition"
fi
python3 - "$ROOT/scripts/docs-captures.sh" <<'PY' && paso "docs-captures.sh reads the build edition before it selects modules and selects only the carried ones" || malo "docs-captures.sh selects modules before it reads the build edition, or not through modules_in_edition"
import sys
text = open(sys.argv[1], encoding="utf8").read()
read = text.find('BUILD_EDITION="$(')
pick = text.find('modules_in_edition "$BUILD_EDITION"')
enable = text.find('enable_console_modules "http://127.0.0.1:$PORT" $MODULES')
sys.exit(0 if 0 <= read < pick < enable and text.count('BUILD_EDITION="$(') == 1 else 1)
PY

python3 - "$ROOT/scripts/docs-captures.sh" <<'PY' && paso "docs-captures.sh seeds work items only on a build above Community" || malo "docs-captures.sh seeds work items without checking the build edition"
import re, sys
text = open(sys.argv[1], encoding="utf8").read()
m = re.search(r'if \[ "\$BUILD_EDITION" = community \]; then\n[^\n]*\nelse\n(?:[^\n]*\n)*?[^\n]*seed-demo-work\.py[^\n]*\n[^\n]*\nfi\n', text)
sys.exit(0 if m and text.count("seed-demo-work.py") == 1 else 1)
PY
# Each probe sources the rule and applies it right after it reads the build's edition, before it acts on
# the capability statuses.
for script in docs-captures.sh web-e2e-demo.sh; do
	src="$ROOT/scripts/$script"
	if grep -qE '^[^#]*\. "\$ROOT/scripts/lib/edition-probe\.sh"' "$src" &&
		python3 - "$src" <<'PY'; then
import re, sys
text = open(sys.argv[1], encoding="utf8").read()
read = text.find('BUILD_EDITION="$(')
used = text.find('paid_edition_refused "$BUILD_EDITION" "$GRAPH_STATUS" "$IDENTITY_STATUS"')
sys.exit(0 if 0 <= read < used else 1)
PY
		paso "$script applies the rule to the graph and identity statuses once the edition is read"
	else
		malo "$script does not apply paid_edition_refused after it reads BUILD_EDITION"
	fi
done

# quickstart-smoke.sh probes no capability: since it became the page-is-the-test check, it runs
# check-docs-commands.py on the binary of this tree and reads no build edition and no capability
# status, so the rule has nothing to apply to there. If it ever reads the edition or a capability
# status again, it must apply the rule like the two probes above.
smoke="$ROOT/scripts/quickstart-smoke.sh"
if grep -qE '^[^#]*(BUILD_EDITION=|capability_status|GRAPH_STATUS=|IDENTITY_STATUS=)' "$smoke"; then
	if grep -qE '^[^#]*paid_edition_refused "\$BUILD_EDITION" "\$GRAPH_STATUS" "\$IDENTITY_STATUS"' "$smoke"; then
		paso "quickstart-smoke.sh reads capability statuses and applies the rule"
	else
		malo "quickstart-smoke.sh reads the edition or a capability status but does not apply paid_edition_refused"
	fi
else
	paso "quickstart-smoke.sh reads no edition and no capability status (it runs the first-hour pages), so no rule applies"
fi

printf '\ntest-edition-probe: %d passed, %d failed\n' "$ok" "$fail"
[ "$fail" -eq 0 ] || exit 1
exit 0
