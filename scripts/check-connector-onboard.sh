#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-connector-onboard.sh — a wired connector is OFFERED and appears on the public page.
#
# ⛔ WHY IT EXISTS, with the case that brought it and the arithmetic that justifies it. On 2026-08-18
#    `connectors/grok` landed with its code, its cells, its registration in `sources.go` and **the three Go
#    gates green** (`lint:connectors`, `lint:boundary`, `lint:spdx`). It carried TWO defects that
#    none of them looks at:
#
#      · wired in `buildInProcSource` and **NOT offered** in `inProcConnectorKinds` — it could be
#        built and was never offered;
#      · **absent** from `docs-site/…/reference/connectors.md` — the public page announced all the wired
#        kinds except that one.
#
#    Both lived on `main` until the integration lane ran the FULL gate on an anchored tree. The tests that catch them
#    —`TestConnectorCatalogCoversSwitch` and
#    `TestConnectorDocsListEveryWiredKind`— exist and are correct; the problem is **when** they run:
#    only inside `go test ./...` of `cmd/olivares`, which in that run cost **4,484 s**.
#
# ⇒ This gate does NOT reimplement anything. It runs EXACTLY those two tests, which remain the
#   authority, and costs **13 s** measured (the compilation; the tests themselves, 0.034 s). Thirteen seconds
#   in the fast lane against an hour and a quarter in the heavy one, for the class of defect that only appears
#   when someone adds a connector — that is, exactly when the fast lane is the only thing
#   that is run.
#
# ⛔⛔ AND THE POSITIVE CONTROL IS WHAT KEEPS THIS FROM BEING DECORATIVE. `go test -run <regex>` with a
#     pattern that matches NOTHING exits **0**: if someone renames one of the two tests, this gate
#     would stay green forever without executing a single assertion — the probe that answers the same for
#     any input. That is why it runs with `-v` and REQUIRES seeing the `--- PASS:` of each one by
#     name. Without both lines, the verdict is 2, not 0.
#
# Output: 0 both tests ran and passed · 1 one failed · 2 COULD NOT LOOK.
set -uo pipefail
LC_ALL=C
export LC_ALL

ROOT="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT/cmd/olivares" 2>/dev/null || {
	echo "check-connector-onboard: ⛔ COULD NOT CHECK: missing $ROOT/cmd/olivares" >&2
	exit 2
}

TESTS="TestConnectorCatalogCoversSwitch|TestConnectorDocsListEveryWiredKind"
output="$(go test -run "$TESTS" -count=1 -v . 2>&1)"
rc=$?

# ── The positive control, BEFORE looking at the rc ───────────────────────────────────────
# It is checked that EACH test ran, by name. A `-run` that matches nothing, a package
# that does not compile with `-run` filtered, or a renamed test, all come out through here and NEVER through 0.
missing_inputs=""
for t in TestConnectorCatalogCoversSwitch TestConnectorDocsListEveryWiredKind; do
	# ⛔ THERE WAS A PIPE HERE, and under `pipefail` it returns 141 ON SUCCESS: `grep -q` closes its
	# input at the first match, `printf` receives SIGPIPE, and the pipe's code becomes
	# 141 — that is, the case that SUCCEEDS reads as a failure. It is the trap that `lint:sigpipe-booleans`
	# watches for, and that cost `check-egress-claims.sh` a working day. The pipe-free form is a
	# here-string.
	grep -qE "^(--- )?(PASS|FAIL): +${t}\b" <<<"$output" || missing_inputs="${missing_inputs} ${t}"
done
if [ -n "$missing_inputs" ]; then
	echo "check-connector-onboard: ⛔ COULD NOT CHECK: these tests did not run:${missing_inputs}" >&2
	echo "                        'go test -run' exits 0 when no tests match; that is not a pass." >&2
	echo "                        Were they renamed or moved to another package? Update TESTS here." >&2
	printf '%s\n' "$output" | tail -12 | sed 's/^/  /' >&2
	exit 2
fi

if [ "$rc" -ne 0 ]; then
	echo "check-connector-onboard: ⛔ a wired connector is not offered or is missing from the public page:" >&2
	printf '%s\n' "$output" | grep -E "^\s+--- FAIL|_test\.go:|wired" | head -12 | sed 's/^/  /' >&2
	echo "                        Offer: inProcConnectorKinds in cmd/olivares. Publish:" >&2
	echo "                        docs-site/src/content/docs/reference/connectors.md" >&2
	exit 1
fi

echo "check-connector-onboard: OK — wired connectors are offered and published (2 tests executed)."
exit 0
