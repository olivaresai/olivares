#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-cli-transport-exempt.sh — the lint's selftest, and it exists because a gate that has never been
# seen to go red may or may not discriminate; it may just be shouting.
#
# ⛔ EVERY CASE GOES BOTH WAYS. A case that only checks red does not tell «the
# gate catches this» from «the gate catches everything»; and one that only checks green does not tell «this
# is fine» from «the gate is blind».
set -u -o pipefail
T= T2=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${T:-}" "${T2:-}"' EXIT   # every exit, success or not
SCRIPT="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)/check-cli-transport-exempt.sh"
ok=0; bad=0
pass_row(){ printf '  ok    %s\n' "$*"; ok=$((ok+1)); }
failed(){ printf '  ⛔ FAIL %s\n' "$*"; bad=$((bad+1)); }

# A toy tree with the population FLOOR satisfied (the lint requires >=50 .go files).
make_tree(){
	T=$(mktemp -d); mkdir -p "$T/cmd/olivares"
	for i in $(seq 1 60); do printf 'package main\n' > "$T/cmd/olivares/filler$i.go"; done
	printf 'package main\n' > "$T/cmd/olivares/clitransport.go"
	printf '%s\n' "$T"
}
run_lint(){ bash "$SCRIPT" "$1" >/dev/null 2>&1; printf '%s' "$?"; }

# --- 1 · a network route WITHOUT an exemption -> FINDING (rc=1) ---
T=$(make_tree)
printf 'package main\nfunc f(){ c := &http.Client{} ; _ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 1 ] && pass_row "a route without an exemption is a FINDING (rc=1)" \
	|| failed "a route without an exemption did NOT return 1"

# --- 2 · INVERSE CONTROL: the same route WITH a valid exemption -> CLEAN (rc=0) ---
printf 'package main\n// cli-transport-exempt: OTA download pinned to the manifest signature\nfunc f(){ c := &http.Client{} ; _ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 0 ] && pass_row "negative control: valid exemption is CLEAN (rc=0)" \
	|| failed "valid exemption did NOT return 0 — the gate flags everything"

# --- 3 · BARE marker (no reason) -> FINDING. «Someone typed the magic word» does not count ---
printf 'package main\n// cli-transport-exempt:\nfunc f(){ c := &http.Client{} ; _ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 1 ] && pass_row "marker without a reason is a FINDING" || failed "bare marker was accepted"

# --- 4 · reason TOO SHORT -> FINDING (the threshold discriminates, it is not decoration) ---
printf 'package main\n// cli-transport-exempt: ota\nfunc f(){ c := &http.Client{} ; _ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 1 ] && pass_row "reason shorter than 10 characters is a FINDING" || failed "short reason was accepted"

# --- 5 · THE NEW RULE, permissive direction: a LONG comment exhausts nothing ---
#     Under the 6-line window this would have FAILED; under the block rule, it passes.
{ printf 'package main\n// cli-transport-exempt: OTA download pinned to the manifest signature\n'
  for i in $(seq 1 12); do printf '// explanation line %d\n' "$i"; done
  printf 'func f(){ c := &http.Client{} ; _ = c }\n'; } > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 0 ] && pass_row "marker 13 lines away in the SAME block: CLEAN (a 6-line window would reject it)" \
	|| failed "a long comment breaks its own exemption — the block rule is missing"

# --- 6 · THE NEW RULE, strict direction: a line of CODE ends the block ---
#     Under the 6-line window this would have PASSED (distance 2); under the block rule, it does not.
printf 'package main\n// cli-transport-exempt: OTA download pinned to the manifest signature\nvar corta = 1\nfunc f(){ c := &http.Client{} ; _ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 1 ] && pass_row "a CODE line ends the block: FINDING (a 6-line window would accept it)" \
	|| failed "a marker separated by code still counts — the old rule remains"

# --- 6b · MARKER ON THE CLIENT'S OWN LINE, valid reason -> CLEAN ---
#     The declaredExempt test (`for i := idx`) already exempted it. Starting at i-1 made the two
#     gates disagree on the same file, and this one's message printed the reason on the
#     very line it said did not have it. Measured on 2026-08-25.
printf 'package main\nfunc f(){ c := &http.Client{} // cli-transport-exempt: OTA download pinned to the manifest signature\n_ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 0 ] && pass_row "marker on the SAME client line: CLEAN (matches declaredExempt)" \
	|| failed "marker on the client line is a FINDING — differs from declaredExempt"

# --- 6c · INVERSE CONTROL of the previous one: same line, SHORT reason -> FINDING ---
printf 'package main\nfunc f(){ c := &http.Client{} // cli-transport-exempt: ota\n_ = c }\n' > "$T/cmd/olivares/subject.go"
[ "$(run_lint "$T")" = 1 ] && pass_row "negative control: short reason on the client line is a FINDING" \
	|| failed "short reason on the client line was accepted — the threshold is not applied there"

# --- 7 · the failure message NAMES the adjacency rule (documented != diagnosable) ---
printf 'package main\nfunc f(){ c := &http.Client{} ; _ = c }\n' > "$T/cmd/olivares/subject.go"
# ⛔ IT IS CAPTURED BEFORE FILTERING. With `pipefail`, `script | grep -q` returns the SCRIPT's rc
#    (which here is 1 on purpose) and not grep's: the case failed with the right message
#    in front of it. It is the `push | tail` trap of this very night, in its fourth form.
MSG=$(bash "$SCRIPT" "$T" 2>&1 || true)
case "$MSG" in
	*Adjacency*) pass_row "failure message NAMES adjacency" ;;
	*) failed "failure does not name the rule: documentation does not ensure diagnostics" ;;
esac

# --- 8 · insufficient population -> COULD NOT LOOK (rc=2), never a green ---
T2=$(mktemp -d); mkdir -p "$T2/cmd/olivares"; printf 'package main\n' > "$T2/cmd/olivares/one.go"
[ "$(run_lint "$T2")" = 2 ] && pass_row "a glob that misses the package returns 2, not 0" \
	|| failed "insufficient population did NOT return 2 — an unjustified zero"

# --- 9 · nonexistent path -> COULD NOT LOOK (rc=2) ---
[ "$(run_lint "$T/no-such-dir")" = 2 ] && pass_row "a nonexistent root returns 2" || failed "nonexistent root did not return 2"

rm -rf "$T" "$T2"
printf '\ntest-cli-transport-exempt: %d passed, %d failed\n' "$ok" "$bad"
[ "$bad" = 0 ] || exit 1
