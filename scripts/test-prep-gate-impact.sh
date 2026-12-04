#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-prep-gate-impact.sh — the battery for check-prep-gate-impact.sh.
#
# It builds throwaway repositories with FAKE prep gates, so it never runs the real ones and
# never depends on which PRs happen to be open today. Every scenario is a property of the
# tool, not of the queue.
#
# THE PROPERTY THAT MATTERS MOST is the one that nearly shipped a false finding: the mirror
# must be CLEAN between gates. A branch blob can CREATE a file main does not have; restoring
# with `git checkout -- .` alone leaves it behind, the NEXT gate's baseline runs against that
# contamination and comes back red, and the tool then blames the tree ("already red on main")
# for dirt it made itself. Measured on 2026-08-21: two gates were reported stale that were
# CLEAN in a fresh mirror.
set -uo pipefail
export LC_ALL=C
HERE="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
SUBJECT="$HERE/check-prep-gate-impact.sh"
PASS=0; FAIL=0
ok()   { PASS=$((PASS+1)); printf 'ok   %-56s %s\n' "$1" "${2:-}"; }
bad()  { FAIL=$((FAIL+1)); printf 'FAIL %-56s %s\n' "$1" "${2:-}"; }
[ -x "$SUBJECT" ] || { echo "test-prep-gate-impact: CANNOT LOOK — $SUBJECT missing or not executable" >&2; exit 2; }

# scenario <n-green-gates> ; prints the directory of the ready repo
scenario() {
	local d; d="$(mktemp -d "${TMPDIR:-/tmp}/prepimp.XXXXXX")"
	mkdir -p "$d/scripts/lib" "$d/design"
	cp "$SUBJECT" "$d/scripts/"
	# The subject LOADS scripts/lib/git-env.sh and refuses (rc=2) if it does not find it — it is
	# fail-closed on purpose: an absent sanitizer is «could not isolate». A bench that
	# did not copy it would measure that refusal instead of the property, and two cases of this
	# battery would PASS for the wrong reason, because they expect rc=2.
	cp "$HERE/lib/git-env.sh" "$d/scripts/lib/"
	# Filler: the subject REFUSES below its floors, so a minimal scenario has to
	# bring enough guardians and paths or we would measure the refusal instead of the property.
	local i
	for i in $(seq 1 "${1:-30}"); do
		printf 'design/filler-%s.md\n' "$i" > "$d/design/filler-$i.md"
		cat > "$d/scripts/check-filler$i-prep.sh" <<-EOG
			#!/usr/bin/env bash
			F="\${OLIVARES_R${i}_F:-design/filler-$i.md}"
			G="\${OLIVARES_R${i}_G:-design/filler-$i.md}"
			exit 0
		EOG
		chmod +x "$d/scripts/check-filler$i-prep.sh"
	done
	( cd "$d" && git init -q . &&
	  git -c user.email=t@example.invalid -c user.name=T add -A >/dev/null &&
	  git -c user.email=t@example.invalid -c user.name=T commit -qm base >/dev/null &&
	  git update-ref refs/remotes/origin/main HEAD )
	printf '%s' "$d"
}
branch_commit() { # branch_commit <dir> <message>
	( cd "$1" && git checkout -q -b probing 2>/dev/null || git checkout -q probing
	  git -c user.email=t@example.invalid -c user.name=T add -A >/dev/null
	  git -c user.email=t@example.invalid -c user.name=T commit -qm "$2" >/dev/null )
}
run_subject() { ( cd "$1" && bash scripts/check-prep-gate-impact.sh "${2:-probing}" 2>&1 ); }
rc_of() { ( cd "$1" && bash scripts/check-prep-gate-impact.sh "${2:-probing}" >/dev/null 2>&1; echo $? ); }

# 1 · A BRANCH THAT TOUCHES NOTHING WATCHED IS CLEAN, and it says so with both figures.
d=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${d:-}"' EXIT
d=$(scenario); printf 'something\n' > "$d/README.md"; branch_commit "$d" "nothing watched"
out=$(run_subject "$d"); rc=$(rc_of "$d")
case "$out$rc" in *CLEAN*0) ok "a branch touching nothing watched is CLEAN" "rc=0";;
	*) bad "a branch touching nothing watched is CLEAN" "rc=$rc :: $(printf '%s' "$out" | head -1)";; esac

# 2 · TOUCHING IS NOT TRIPPING. The guardian looks at the CONTENT, not at the file's name.
rm -rf -- "$d"
d=$(scenario)
cat > "$d/scripts/check-watch-prep.sh" <<'EOG'
#!/usr/bin/env bash
F="${OLIVARES_WATCH_F:-design/watched.md}"
grep -q FORBIDDEN "$F" 2>/dev/null && { echo "check-watch-prep: FAIL — landed"; exit 1; }
echo "check-watch-prep: CLEAN"; exit 0
EOG
chmod +x "$d/scripts/check-watch-prep.sh"; printf 'harmless\n' > "$d/design/watched.md"
( cd "$d" && git -c user.email=t@example.invalid -c user.name=T add -A >/dev/null &&
  git -c user.email=t@example.invalid -c user.name=T commit -qm gate >/dev/null && git update-ref refs/remotes/origin/main HEAD )
printf 'still harmless\n' > "$d/design/watched.md"; branch_commit "$d" "touches without tripping"
out=$(run_subject "$d"); rc=$(rc_of "$d")
case "$out$rc" in *touch*check-watch-prep*0) ok "touching a watched file is not tripping it" "rc=0";;
	*) bad "touching a watched file is not tripping it" "rc=$rc :: $(printf '%s' "$out" | grep -E 'TRIP|touch|CLEAN' | head -1)";; esac

# 3 · AND TRIPPING IS REPORTED WITH ITS PATH AND ITS FIRST LINE. Without this, (2) would be satisfied by a
#     script that never executes anything.
printf 'FORBIDDEN\n' > "$d/design/watched.md"; branch_commit "$d" "trips"
out=$(run_subject "$d"); rc=$(rc_of "$d")
case "$out" in *TRIP*check-watch-prep*) [ "$rc" = 1 ] && ok "a branch that trips a gate is reported, rc=1" "$rc" || bad "a branch that trips a gate is reported, rc=1" "rc=$rc";;
	*) bad "a branch that trips a gate is reported, rc=1" "$(printf '%s' "$out" | grep -E 'TRIP|touch|CLEAN' | head -1)";; esac

# 4 · THE MIRROR STAYS CLEAN BETWEEN GUARDIANS. The branch CREATES a file that main does not have; if
#     the restoration left it, the next guardian's baseline would come out red from its own dirt
#     and the verdict would be «already red on main». It is the defect that almost got published.
rm -rf -- "$d"
d=$(scenario)
cat > "$d/scripts/check-aaa-prep.sh" <<'EOG'
#!/usr/bin/env bash
F="${OLIVARES_AAA_F:-design/one.md}"
exit 0
EOG
cat > "$d/scripts/check-zzz-prep.sh" <<'EOG'
#!/usr/bin/env bash
F="${OLIVARES_ZZZ_F:-design/one.md}"
[ -e "design/intruder.md" ] && { echo "check-zzz-prep: FAIL — leftover"; exit 1; }
exit 0
EOG
chmod +x "$d/scripts/check-aaa-prep.sh" "$d/scripts/check-zzz-prep.sh"
printf 'uno\n' > "$d/design/one.md"
( cd "$d" && git -c user.email=t@example.invalid -c user.name=T add -A >/dev/null &&
  git -c user.email=t@example.invalid -c user.name=T commit -qm gates >/dev/null && git update-ref refs/remotes/origin/main HEAD )
printf 'dos\n' > "$d/design/one.md"; printf 'intruder\n' > "$d/design/intruder.md"
# `intruder.md` has to be WATCHED by the first guardian for the subject to place it.
sed -i 's#OLIVARES_AAA_F:-design/one.md#OLIVARES_AAA_F:-design/one.md}"\nI="${OLIVARES_AAA_I:-design/intruder.md#' "$d/scripts/check-aaa-prep.sh"
branch_commit "$d" "creates a file that main does not have"
out=$(run_subject "$d"); rc=$(rc_of "$d")
# ⛔ The pattern CANNOT be `*"already red"*`: the SUMMARY LINE always carries «N already
# red on origin/main», so it would match itself and the case would always fail. The line
# mark `stale ` is looked at, which only appears when there is a verdict of that kind.
suspicious=$(printf '%s\n' "$out" | grep -cE '^stale |CANNOT LOOK' || true)
if [ "${suspicious:-1}" -ne 0 ]; then
	bad "the mirror is clean between gates" "$(printf '%s' "$out" | grep -E '^stale |CANNOT LOOK' | head -1)"
elif [ "$rc" -le 1 ]; then
	ok "the mirror is clean between gates" "no false 'already red'"
else
	bad "the mirror is clean between gates" "rc=$rc"
fi

# 5 · FLOORS: a derivation that finds little REFUSES instead of saying «clean».
rm -rf -- "$d"
d=$(scenario 2); printf 'something\n' > "$d/README.md"; branch_commit "$d" "few gates"
rc=$(rc_of "$d")
[ "$rc" = 2 ] && ok "too few gates derived is CANNOT LOOK, not clean" "rc=2" || bad "too few gates derived is CANNOT LOOK, not clean" "rc=$rc"

# 6 · A REF THAT DOES NOT EXIST IS «COULD NOT LOOK», not «touches nothing».
rm -rf -- "$d"
d=$(scenario); printf 'something\n' > "$d/README.md"; branch_commit "$d" "x"
rc=$(rc_of "$d" no-such-branch)
[ "$rc" = 2 ] && ok "an unresolvable ref is CANNOT LOOK" "rc=2" || bad "an unresolvable ref is CANNOT LOOK" "rc=$rc"

printf '\nprep-gate-impact: %d passed, %d failed\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ] || exit 1
