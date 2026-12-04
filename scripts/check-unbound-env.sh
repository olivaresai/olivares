#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# check-unbound-env.sh — an environment variable that ALWAYS exists on THIS box does not exist on
# the runners, and under `set -u` that is not a warning: it is the death of the script.
#
# WHY IT EXISTS, and it is not hypothetical: it has bitten FOUR times with the exact same shape.
#   · check-ci-ports.sh and census-blind-verdict.sh — «the runners without $HOME, six of nine»,
#     according to their own comments, now corrected.
#   · check-cosign-pins.sh — died with «HOME: unbound variable» on build-host on 2026-08-18.
#   · test-gates-failclosed.sh — on 2026-08-19 it took down the ENTIRE `control-plane` job on main,
#     and did so in the worst possible way: the license boundary check had said
#     «Boundary check OK across 259 package graphs», so the red appeared under the
#     label «license boundary» when the license was perfectly fine. A reasonable reader
#     goes off looking for an Apache connector importing from the AGPL core that does not exist.
#
# That is what justifies a gate instead of fixing the one of the moment: the symptom DOES NOT LOOK like
# the cause, so every time it costs an entire investigation.
#
# WHAT IT MEASURES, exactly and without frills: shell files that enable `set -u` and that read one
# of the variables in the list below WITHOUT a default form (`${VAR:-something}`). The list is
# short on purpose — only variables that have been VERIFIED to be missing on the runners — because
# a long list produces noise and a noisy gate gets disabled.
#
# THREE ANSWERS: clean (0), dirty (1), COULD NOT CHECK (2).
#
# LIMITS THIS GATE DOES NOT COVER, written so that nobody reads too much into its green:
#   · It only looks at the variables in VARS. An unguarded `$FOO` that is also missing is not seen.
#   · It works by lines: a `$HOME` inside SINGLE quotes is literal and is not expanded,
#     and here it is discarded by a line heuristic, not by shell analysis. A rare case with
#     mixed quotes can slip through, and that is a false GREEN — preferred over a false
#     red, which is what makes a gate end up switched off.
#   · It does not follow `source`: a file without its own `set -u` included from another that does
#     inherits the option and this gate will not see it.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VARS="HOME TMPDIR USER LOGNAME XDG_CACHE_HOME XDG_CONFIG_HOME"

scan() {
	# A minimal lexer, and it is needed: the first version compared by LINE and gave three
	# false positives, two of them from the same cause —an escaped `\$HOME` inside
	# double quotes is TEXT, not expansion— and the third a `$HOME` inside a string
	# in single quotes opened lines earlier. The two cases read the same on a single
	# line and mean the opposite. So it walks character by character with three
	# states (normal / single quote / double quote), the single quote SURVIVES the
	# line break, and a backslash eats the next character.
	#
	# KNOWN LIMIT: it does not interpret heredocs. A `$HOME` inside a <<'EOF' is declared
	# literal and here it would count as a read. If it appears, mark it with `# unbound-ok` at the end
	# of the line and this gate will respect it — with the exemption VISIBLE in the code, which is the
	# opposite of an exclusion list in another file that nobody rereads.
	local root="$1"
	find "$root" -type f \( -name '*.sh' -o -name 'pre-push' -o -name 'commit-msg' \) 2>/dev/null |
		sort | while IFS= read -r f; do
		grep -qE '^[[:space:]]*set -[a-zA-Z]*u|set -o nounset' "$f" 2>/dev/null || continue
		printf '%s\n' "$f"
	done | while IFS= read -r f; do
		awk -v file_path="${f#"$ROOT"/}" -v vars="$VARS" '
			BEGIN { split(vars, V, " "); state = "n" }
			{
				line = $0
				if (line ~ /# *unbound-ok *$/) next
				# A guard ON THE SAME LINE and BEFORE the use covers it: the pattern
				#   [ -n "${VAR:-}" ] && do_something "$VAR"
				# is correct and widely used here, and flagging it would push people to rewrite
				# healthy code to please the gate — which is how a gate earns being switched off.
				# LIMIT: it checks that the guard comes BEFORE in the text, not that it dominates the
				# flow. A `[ -n "${V:-}" ] || true; use "$V"` would pass. That is accepted: a narrow false
				# green against a false red that pushes people to make the code worse.
				delete guarded
				for (k in V) {
					pos = index(line, "${" V[k] ":")
					if (pos > 0) guarded[V[k]] = pos
				}
				# ⛔ AN ASSIGNMENT IN THE FILE ITSELF COVERS THE LATER READS, and it is detected
				# HERE and not in the loop below for a concrete reason: that loop only examines `$`
				# characters, and `export TMPDIR=...` carries none. My first attempt hung the
				# registration on the assignment branches of that loop and CHANGED NOTHING — a verdict
				# identical to the original gate on the new cases. It was seen by comparing the two
				# outputs, not by reading the code.
				#
				# The case that motivates it: the short rehearsal script came out with TWENTY findings and all
				# twenty were `$TMPDIR` after its own `export TMPDIR=...` on line 43.
				# The variable does not come from the environment: the script sets it, so the reason this
				# gate exists —that it will not exist on the runner— does not apply.
				#
				# And the mechanical cure would have been WORSE: `${TMPDIR:-/tmp}` sends to /tmp, which on this
				# box is **noexec**, exactly what the probe on its line 47 aborts on. It is exactly what
				# the comment on the guard above calls «rewriting healthy code to please
				# the gate».
				#
				# LIMIT, with the same criterion as the line guard: it looks at the ORDER in the text,
				# not the flow. An assignment inside an `if` that is not taken would pass. That is accepted,
				# and that is why the battery carries the `read-then-assign` case, which MUST keep coming out red.
				# ⛔ THE SELF-REFERENTIAL ASSIGNMENT IS A READ, and the rule below does not see it.
				#    A VAR=$VAR marks VAR as assigned and swallows the read on the SAME line,
				#    which is exactly the one that blows up if the variable does not exist. Measured on 2026-09-02:
				#    with that defect reintroduced, this leg came out CLEAN rc 0 — and that defect
				#    took down the overlay enterprise-ci after fifteen green cases.
				#    It goes BEFORE registering the assignment, or the order covers it up again.
				for (k in V) {
					# IMMEDIATELY after the =, or it matches TEXT: my first version flagged a
					# printf that WRITES a fixture, where the VAR= and the $VAR had no relation.
					# (No single quotes in this comment: they close the awk program.)
					if (line ~ ("(^|[[:space:]])(export[[:space:]]+)?" V[k] "=\"?\\$\\{?" V[k] "\\}?\"?([[:space:]]|;|$)")) {
						printf "%s:%d  %s=\"$%s\" (self-referential: reads a value before it exists)\n", file_path, FNR, V[k], V[k]
						dirty = 1
					}
				}
				for (k in V) {
					if (!(V[k] in assigned) && line ~ ("(^|[[:space:]])(export[[:space:]]+)?" V[k] "="))
						assigned[V[k]] = FNR
				}
				n = length(line)
				for (i = 1; i <= n; i++) {
					c = substr(line, i, 1)
					if (state == "s") { if (c == "'"'"'") state = "n"; continue }
					if (c == "\\") { i++; continue }
					if (state == "d") {
						# Inside DOUBLE quotes the variable IS expanded: here we only
						# close the string, we do not skip the check for $ — skipping it
						# was the failure of the first version of the lexer and left the gate at
						# zero findings, which is the worst possible result for a gate.
						if (c == "\"") { state = "n"; continue }
					} else {
						if (c == "'"'"'") { state = "s"; continue }
						if (c == "\"") { state = "d"; continue }
						if (c == "#" && (i == 1 || substr(line, i-1, 1) ~ /[[:space:]]/)) break
					}
					if (c != "$") continue
					rest = substr(line, i + 1)
					brace = (substr(rest, 1, 1) == "{")
					if (brace) rest = substr(rest, 2)
					for (k in V) {
						v = V[k]
						if (substr(rest, 1, length(v)) != v) continue
						sig = substr(rest, length(v) + 1, 1)
						if (sig ~ /[A-Za-z0-9_]/) continue          # another, longer variable
						if (brace && sig == ":") continue           # ${VAR:-...} already has a guard
						if (v in guarded && guarded[v] < i) continue  # earlier guard on the same line
						if (!brace && sig == "=") continue          # assignment
						if (i > 1 && substr(line, 1, i-1) ~ /(^|[[:space:]])(export[[:space:]]+)?$/ && sig == "=") continue
						# ⛔ A READ DOMINATED BY AN ASSIGNMENT IN THE FILE ITSELF CANNOT BLOW UP.
						# Added on 2026-08-30: the short rehearsal script came out with TWENTY findings,
						# and all twenty were `$TMPDIR` **after** its own
						# `export TMPDIR="$SCRATCH/.tmp-rehearsal-$STAMP"` on line 43. The variable does not
						# come from the environment: the script sets it, so the reason this gate
						# exists —that it will not exist on the runner— does not apply.
						#
						# And the mechanical cure would have been WORSE than the false positive: `${TMPDIR:-/tmp}`
						# sends to /tmp, which on this box is **noexec**, exactly what the probe on its
						# line 47 exists to abort on. A gate that pushes people to break the script it reviews
						# is not a strict gate: it is a wrong gate.
						#
						# The gate ALREADY had this idea in `guarded[]`, but only within the SAME
						# line. This carries it to the file, which is where `set -u` evaluates it.
						if (v in assigned && assigned[v] <= FNR) continue
						printf "  %s:%d  $%s without ${%s:-...}\n", file_path, FNR, v, v
						findings++
					}
				}
			}
			END { printf "%d\n", findings + 0 > "/dev/stderr" }
		' "$f"
	done
}

if [ "${1:-}" = "--selftest" ]; then
	fail=0
	work="$(mktemp -d "${TMPDIR:-/tmp}/unbound-selftest.XXXXXX")"
	trap 'rm -rf "$work"' EXIT
	printf '#!/bin/bash\nset -euo pipefail\necho "$HOME/x"\n' > "$work/bad.sh"
	printf '#!/bin/bash\nset -euo pipefail\necho "${HOME:-/nope}/x"\n' > "$work/good.sh"
	printf '#!/bin/bash\necho "$HOME/x"\n' > "$work/no-set-u.sh"
	printf '#!/bin/bash\nset -euo pipefail\necho '"'"'literal $HOME here'"'"'\n' > "$work/quotes.sh"

	n="$(scan "$work" 2>/dev/null | grep -c . || true)"
	if [ "$n" = "1" ]; then
		echo "  ok    detects only the unguarded read (1 of 4 files)"
	else
		echo "  FAIL expected 1 finding, got $n"; fail=1
		scan "$work" 2>/dev/null | sed 's/^/        /'
	fi

	out="$(bash "$0" "$work" 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "1" ] && grep -q 'bad.sh' <<<"$out"; then
		echo "  ok    a tree with violations fails and names the file"
	else
		echo "  FAIL  a tree with violations did not fail (rc=$rc)"; fail=1
	fi

	rm -f "$work/bad.sh"
	out="$(bash "$0" "$work" 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "0" ]; then
		echo "  ok    removing the unguarded read makes the check pass (negative control)"
	else
		echo "  FAIL  a clean tree did not pass (rc=$rc)"; fail=1
	fi

	out="$(bash "$0" /path-that-does-not-exist-for-the-selftest 2>&1)" && rc=0 || rc=$?
	if [ "$rc" = "2" ] && grep -q 'COULD NOT CHECK' <<<"$out"; then
		echo "  ok    an unreadable root returns COULD NOT CHECK, not a pass"
	else
		echo "  FAIL  an unreadable root did not return the third result (rc=$rc)"; fail=1
	fi

	# ⛔ FILE SCOPE: in ITS OWN directory, because the cases above share one and
	#    the third deletes `bad.sh` expecting GREEN — putting a dirty file here breaks it. I
	#    learned it by breaking it: the battery went from 4/0 to FAILED in the clean-tree case.
	scope_dir="$(mktemp -d "${TMPDIR:-/tmp}/unbound-scope.XXXXXX")"
	trap 'rm -rf "$work" "$scope_dir"' EXIT
	printf '#!/bin/bash\nset -euo pipefail\nexport HOME=/w/x\necho "$HOME/y"\n' > "$scope_dir/assign-then-read.sh"
	na="$(scan "$scope_dir" 2>/dev/null | grep -c . || true)"
	if [ "$na" = "0" ]; then
		echo "  ok    a read preceded by an assignment in the same file is not a finding"
	else
		echo "  FAIL  assign-then-read expected 0, got $na"; fail=1
		scan "$scope_dir" 2>/dev/null | sed 's/^/        /'
	fi

	# And the one that proves that ORDER matters: without this, a gate that ignored every variable assigned
	# anywhere in the file would pass just as green and be INCORRECT.
	rm -f "$scope_dir/assign-then-read.sh"
	printf '#!/bin/bash\nset -euo pipefail\necho "$HOME/y"\nexport HOME=/w/x\n' > "$scope_dir/read-then-assign.sh"
	nb="$(scan "$scope_dir" 2>/dev/null | grep -c . || true)"
	if [ "$nb" = "1" ]; then
		echo "  ok    a read before assignment remains a finding; order matters"
	else
		echo "  FAIL  read-then-assign expected 1, got $nb"; fail=1
	fi

	# ⛔ CASE 7: THE DEFECT THIS LEG DID NOT SEE. It reintroduces `TMPDIR="$TMPDIR"` under `set -u`,
	#    which is what took down the overlay enterprise-ci on 2026-09-02 while this leg, without the
	#    rule above, said CLEAN rc 0.
	selfref_dir="$(mktemp -d "${TMPDIR:-/tmp}/unbound-selfref.XXXXXX")"
	trap 'rm -rf "$work" "$scope_dir" "$selfref_dir"' EXIT
	# The fixture WRITES the silhouette that the leg hunts, so it would see itself: VISIBLE
	# exemption on the line with the marker that this leg already supports.
	printf '#!/bin/bash\nset -uo pipefail\nenv TMPDIR="$TMPDIR" true\n' > "$selfref_dir/selfref.sh" # unbound-ok
	nsr="$(scan "$selfref_dir" 2>/dev/null | grep -c 'self-referential' || true)"
	if [ "${nsr:-0}" -ge 1 ]; then
		echo "  ok    a self-referential assignment is detected"
	else
		echo "  FAIL  self-reference is missed; this defect broke the overlay runner"; fail=1
	fi
	# CASE 8, its negative control: a printf that WRITES a fixture is not a self-reference.
	printf '#!/bin/bash\nset -uo pipefail\nprintf "export HOME=/w/x %s" "$PWD" > /dev/null\n' > "$selfref_dir/fixture.sh"
	rm -f "$selfref_dir/selfref.sh"
	nfx="$(scan "$selfref_dir" 2>/dev/null | grep -c 'self-referential' || true)"
	if [ "${nfx:-0}" = "0" ]; then echo "  ok    a fixture written by printf is not self-reference"
	else echo "  FAIL  false positive on a printf writing a fixture"; fail=1; fi

	[ "$fail" = "0" ] && { echo "check-unbound-env selftest: 8 passed, 0 failed"; exit 0; }
	echo "check-unbound-env selftest: FAILED"; exit 1
fi

SCAN_ROOT="${1:-$ROOT/scripts}"
EXTRA="${2:-$ROOT/.githooks}"
[ -d "$SCAN_ROOT" ] || {
	echo "check-unbound-env: COULD NOT CHECK — '$SCAN_ROOT' is not a directory; nothing was" >&2
	echo "  examined, so the tree cannot be reported as clean." >&2
	exit 2
}

# A single pass per root, and the total is counted from the OUTPUT. The previous version scanned
# twice and pasted the two texts together with no line break between them, so the last finding
# of one root and the first of the other came out on the same line.
output="$(scan "$SCAN_ROOT" 2>/dev/null)"
if [ -d "$EXTRA" ] && [ "$EXTRA" != "$SCAN_ROOT" ]; then
	extra_txt="$(scan "$EXTRA" 2>/dev/null)"
	[ -n "$extra_txt" ] && output="$(printf '%s\n%s' "$output" "$extra_txt")"
fi
output="$(printf '%s' "$output" | sed '/^$/d')"
total="$(printf '%s' "$output" | grep -c . || true)"

if [ "$total" -gt 0 ]; then
	echo "check-unbound-env: FAIL — $total read(s) without defaults under 'set -u':"
	printf '%s\n' "$output"
	echo
	echo "  These variables are not always set in CI runners (HOME was absent in six of"
	echo "  nine measured runners). Under 'set -u', the script exits at that line, and CI"
	echo "  names the step rather than the variable. On 2026-08-19, an unguarded \$HOME"
	echo "  broke 'control-plane' under 'license boundary' even though the license was valid."
	echo "  Fix: \${VAR:-value}. If no reasonable default exists, check and report the missing value."
	exit 1
fi
echo "check-unbound-env: CLEAN — no unguarded reads of [$VARS] under 'set -u'."
