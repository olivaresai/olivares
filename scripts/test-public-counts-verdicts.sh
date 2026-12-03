#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# test-public-counts-verdicts.sh — proves that check-public-counts.sh tells «a public figure
# is FALSE» (1) from «COULD NOT LOOK» (2). C15-P6.
#
# ⛔ WHY IT WAS NEEDED, and the detail that makes it interesting: the gate ALREADY told the truth in
#    prose. Its messages carried «an unmeasurable claim is not a passing one» and
#    «a vanished measurement, not a zero» — the reasoning was right. What was wrong was the
#    ENCODING: `sys.exit("FAIL …")` with a string exits with **1** in Python, and in this
#    repository 1 means «a public claim is false».
#
#    A census that is missing makes no claim false: it prevents checking them. And the difference
#    rules where the CODE is read and not the text — a CI job, a `||` in the Taskfile, someone
#    triaging ten red gates: «the figure lies» sends people to fix copy, «could not look» sends them to
#    fix the checkout.
#
# ⛔ THE NEGATIVE CONTROL IS THE HALF THAT COUNTS. Without it, a gate that returned
#    2 ALWAYS would pass this battery — which would be exactly the opposite defect and would distinguish nothing. That is why the
#    last cell breaks a figure for real and demands 1.
#
# Exit: 0 all pass · 1 some fail · 2 the bench could not be set up.
set -uo pipefail

# ⛔ The ambient git environment is sanitized even though this script clones nothing.
#
# It entered the class of `lint:git-env` on 2026-08-21 and **the detector is right**: it builds a
# decoy tree with `mktemp -d` from the repository and runs a gate on top. With an inherited `GIT_DIR`
# (and git exports it to every `pre-push` hook, that is, from any parallel session)
# any git operation this script or the subject performed would go to the LIVE repository instead of
# the decoy, and the battery would measure the wrong tree believing it measured its own.
#
# It is not hypothetical in this house: the same oversight left PR #526's branch pointing at a fixture
# commit. Fail-closed: a sanitizer that cannot be loaded is «could not isolate».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "test-public-counts-verdicts: FATAL: cannot load $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
LC_ALL=C
export LC_ALL

REPO_ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)"
GATE="$REPO_ROOT/scripts/check-public-counts.sh"
[ -r "$GATE" ] || {
	echo "test-public-counts-verdicts: ⛔ CANNOT INSPECT: $GATE does not exist" >&2
	exit 2
}
cd "$REPO_ROOT" || exit 2

# ⛔ THE BENCH GOES OUTSIDE THE REPO TREE, not inside. It was at `$REPO_ROOT/.cpc-verdicts-XXXXXX`,
#    that is, an UNTRACKED directory inside a tree that three containers share —
#    exactly the pattern RULE ZERO cites with its measurement: the 51 files of
#    `console-walk-out/` that any foreign `git add -A` would have committed. And `.cpc-verdicts-*`
#    is NOT in `.gitignore`, so there was not even that net. It goes to the PARENT: same file system
#    (the `cp -al` below needs it) and out of reach of any `git add`.
BENCH="$(mktemp -d "$(dirname -- "$REPO_ROOT")/.cpc-verdicts-XXXXXX")" || {
	echo "test-public-counts-verdicts: ⛔ CANNOT INSPECT: could not create the test workspace" >&2
	exit 2
}
# The trap no longer restores files because the suite no longer mutates the real tree.
# The first version edited README.md then restored it added trap restoration
# (9361223a2) for process death. That did not prevent another worker's git add -A
# from collecting the intermediate “157 integrations” copy. Shortening the exposure
# window did not close it, as CLAUDE.md's rule zero explains.
# Run the negative control in a hardlink fixture tree (cp -al, .git excluded;
# 981 ms measured). sed -i replaces the inode, leaving the original untouched.
# Verified fixture inode 56530459 / real 16692728, mutated count 1 / real 0:
# the actual tree is never temporarily modified.
trap '[ -n "${BENCH:-}" ] && rm -rf "$BENCH"' EXIT

pass_count=0
fail_count=0
assert_rc() {
	if [ "$3" -eq "$2" ]; then
		printf '  ok    %-56s rc=%s\n' "$1" "$3"
		pass_count=$((pass_count + 1))
	else
		printf '  FAIL %-56s rc=%s (expected %s)\n' "$1" "$3" "$2"
		fail_count=$((fail_count + 1))
	fi
}

# ── FLOOR: the healthy tree must exit 0, or everything else measures something else ────────────────
bash "$GATE" >"$BENCH/0.log" 2>&1
assert_rc "the healthy tree passes" 0 "$?"

# ── 1 · Enforcement census absent ⇒ COULD NOT LOOK ─────────────────────────────────
CPC_ENFORCEMENT_CENSUS="$BENCH/no-such.tsv" bash "$GATE" >"$BENCH/1.log" 2>&1
assert_rc "missing census means CANNOT INSPECT" 2 "$?"

# ── 2 · Census present but EMPTY ⇒ vanished measurement, not a zero ─────────────────────
: >"$BENCH/empty.tsv"
CPC_ENFORCEMENT_CENSUS="$BENCH/empty.tsv" bash "$GATE" >"$BENCH/2.log" 2>&1
assert_rc "empty census means CANNOT INSPECT, not zero" 2 "$?"

# ── 3 · Unreadable OpenAPI contract ⇒ could not be counted ────────────────────────────────────
printf '{not json' >"$BENCH/bad.json"
CPC_OPENAPI_CONTRACT="$BENCH/bad.json" bash "$GATE" >"$BENCH/3.log" 2>&1
assert_rc "unreadable contract means CANNOT INSPECT" 2 "$?"

# ── 4 · Valid contract with NO paths ⇒ not a zero either ─────────────────────────────────
printf '{"paths":{}}' >"$BENCH/no-paths.json"
CPC_OPENAPI_CONTRACT="$BENCH/no-paths.json" bash "$GATE" >"$BENCH/4.log" 2>&1
assert_rc "contract without routes means CANNOT INSPECT" 2 "$?"

# ── 5 · The message of 2 says that it COULD NOT be checked ───────────────────────────────────
if grep -q "UNVERIFIED" "$BENCH/1.log" 2>/dev/null; then
	printf '  ok    %-56s\n' "exit 2 is explained with UNVERIFIED"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL %-56s\n' "exit 2 did not explain inability to verify"
	fail_count=$((fail_count + 1))
fi

# ── 6 · NEGATIVE CONTROL: a figure that is REALLY wrong is still a finding (1) ─────
# Without this cell, a gate that returned 2 always would pass the five above.
# The decoy carries EVERYTHING by construction (it is the whole tree, linked), which is the only
# way a decoy does not measure itself: one that lacks what the subject reads
# returns red for the absent file and reads as «it detected the figure». The gate does not use `git`
# (checked: its only mentions are comments), so excluding `.git` takes nothing from it.
TREE="$BENCH/arbol"
mkdir -p "$TREE" || exit 2
if ! cp -al $(ls -A "$REPO_ROOT" | grep -v '^\.git$' | sed "s|^|$REPO_ROOT/|") "$TREE/" 2>"$BENCH/6.cp"; then
	# Without hardlinks (another file system) it is really copied: slower, same result.
	rm -rf "${TREE:?}"/* 2>/dev/null
	cp -a $(ls -A "$REPO_ROOT" | grep -v '^\.git$' | sed "s|^|$REPO_ROOT/|") "$TREE/" 2>>"$BENCH/6.cp" || {
		echo "test-public-counts-verdicts: ⛔ CANNOT INSPECT: could not stage the decoy" >&2
		exit 2
	}
fi

# ── 6 · POSITIVE CONTROL of the decoy: unmutated, the gate must exit 0 ─────────────
# Without this, cell 7's red could come from the decoy lacking something, and we would be
# measuring the decoy instead of the gate.
# ⛔ THE DECOY'S COPY IS INVOKED, NOT `$GATE`. `check-public-counts.sh:47` does
#    `cd "$(dirname "$0")/.."`: it anchors to the tree WHERE THE SCRIPT LIVES and does not care about the cwd.
#    I wrote this as `( cd "$TREE" && bash "$GATE" )` and it came out **green** — because it measured the
#    real tree, unmutated. The decoy was the subject of nothing.
#
#    And what exposed it was the NEGATIVE CONTROL, not the positive one: «unmutated exits 0» holds
#    just as well if the decoy is fine as if it is ignored entirely. It is the usual family — a probe
#    that answers the same for any input has not measured anything —, and that is why the cell that
#    breaks a figure for real is the one that counts.
bash "$TREE/scripts/check-public-counts.sh" >"$BENCH/6.log" 2>&1
base_rc=$?
# ⛔ THIS IS A PRECONDITION, NOT ONE MORE CELL, AND IT ABORTS.
#
# It was `assert_rc … 0 "$?"` and it CONTINUED. Measured on 2026-08-20 over FOUR trees of the same SHA: with
# `web/node_modules` the battery exits **10/10**; without it, **5/5** in two different worktrees; and in a
# batch tree, **2/8**. Three figures and a single fact: **if the unmutated decoy does not come out clean, the
# baseline is broken and everything that follows measures against it.** How many cells fall depends on
# which one trips first, not on what is in the tree — that is why 5 here and 8 there **are not two
# defects: it is one broken base counted two ways**.
#
# And the damage is not the number, it is that **a count LOOKS like a diagnosis**: it sent people looking for five
# defects that do not exist, including a search for «which branch fixes it» whose answer was
# NONE, while `lint:public-counts` blocked every push (line 774
# of the hook, without `|| true`, under `set -euo pipefail`).
#
# With the abort the answer can only be **green** or **«cannot run here»**. Never «5 fail»
# on one box and «8» on another over the same commit.
if [ "$base_rc" -ne 0 ]; then
	echo "test-public-counts-verdicts: ⛔ CANNOT RUN: the UNMUTATED decoy already exits ${base_rc}, not 0." >&2
	echo "  The baseline is broken, so subsequent cells would measure the decoy rather than the gate." >&2

	# ⛔ THE DIAGNOSIS IS MEASURED HERE, NOT RECITED.
	#
	# Until 2026-08-31 this block ALWAYS claimed «the WEB toolchain of THIS worktree is missing», which
	# was the cause measured on 2026-08-20 — and it printed it whatever the real reason was.
	# And it showed `head -12` of the log, when check-public-counts.sh puts its findings AT THE
	# END: the first twelve lines are OK/EXCLUDED/NOTE. That is, a confident diagnosis that had
	# not been checked, with evidence that did not contain the failure.
	#
	# Cost measured that day: the real finding was `video: manifest[render] ... reel.html changed`
	# —from a change already in progress— and it was read as «27 variables documented outside
	# config_registry.go», which is an informative NOTE that falls within those twelve lines. It sent people
	# to cure a figure that was not broken. It is the same defect this file denounces twelve lines
	# above: **a count LOOKS like a diagnosis**.
	if [ ! -d "$TREE/web/node_modules" ]; then
		echo "  Verified: \`web/node_modules\` is missing from the test tree. This is ONE known cause of a" >&2
		echo "  broken baseline — not necessarily TODAY'S cause: the findings below determine the verdict." >&2
		echo "  Documented remedy: \`task setup\` (Taskfile.yml:16 — «git hooks + cosign" >&2
		echo "  containment + commit tooling + web deps»). Session startup installs ONLY the commit tooling" >&2
		echo "  and refers to \`task setup\` when a session touches /web, so a newly created worktree" >&2
		echo "  does NOT have the toolchain and this gate cannot run there." >&2
	else
		echo "  \`web/node_modules\` IS present, ruling out the missing web toolchain. The cause appears in" >&2
		echo "  the findings below; fix them at their source." >&2
	fi

	echo "  What the gate actually found (its findings, not its preamble):" >&2
	if ! grep -aE '^\s*(FAIL|.*:[[:space:]]*(⛔|BROKEN))|^\s{2,}[a-z-]+:' "$BENCH/6.log" 2>/dev/null \
		| grep -avE 'NOTE|EXCLUDED|^\s*OK ' | head -12 | sed 's/^/    /' >&2; then
		echo "    (could not isolate findings; full log in $BENCH/6.log)" >&2
	fi
	exit 2
fi
assert_rc "the UNMUTATED decoy passes (otherwise the test measures the decoy)" 0 "$base_rc"

# ── 7 · and mutated, the gate must say FINDING ─────────────────────────────────────
# The figure that is mutated is the one the README declares today, not a literal: a literal expires with
# the first new module or connector and leaves the cell measuring nothing ("it was not mutated").
# One less falls inside the ±8 neighborhood the gate prohibits, so it has to be a FINDING.
real_readme="$(sha256sum < "$REPO_ROOT/README.md")"
n="$(grep -oE '(^|[^0-9])[0-9]+ integrations' "$TREE/README.md" | head -1 | grep -oE '[0-9]+')"
[ -n "$n" ] || {
	echo "test-public-counts-verdicts: ⛔ CANNOT INSPECT: the decoy README declares no integrations" >&2
	exit 2
}
m=$((n - 1))
sed -i "s/\b$n integrations\b/$m integrations/" "$TREE/README.md" || exit 2
grep -q "\b$m integrations\b" "$TREE/README.md" || {
	echo "test-public-counts-verdicts: ⛔ CANNOT INSPECT: the decoy was not mutated ($n → $m)" >&2
	exit 2
}
bash "$TREE/scripts/check-public-counts.sh" >"$BENCH/7.log" 2>&1
assert_rc "an incorrect public count remains a FINDING" 1 "$?"

# ── 7b · a broken delegated leg must not silence the counts ────────
# The gate ran its three delegated legs BEFORE the count body and exited on the first
# failure, so a leg that could not look (2) hid every count finding behind it — measured
# on main 2026-10-08: exit at the config-env leg with zero count findings while the count
# body held 338. With the README still mutated by cell 7, break one leg and demand BOTH
# verdicts in one run: rc 1 (the false claim outranks the blindness) and the count
# finding still present. The fake leg lands through `mv` — a plain `>` would truncate the
# hardlink's shared inode and clobber the real tree, exactly what cell 8 guards against.
printf '#!/bin/sh\nexit 2\n' >"$BENCH/fake-leg.sh"
mv "$BENCH/fake-leg.sh" "$TREE/scripts/check-config-env-docs.sh"
bash "$TREE/scripts/check-public-counts.sh" >"$BENCH/7b.log" 2>&1
assert_rc "a broken delegated leg does not silence the counts" 1 "$?"
if grep -q "integrations (measured" "$BENCH/7b.log" && grep -q "configuration reference" "$BENCH/7b.log"; then
	printf '  ok    %-56s\n' "broken leg recorded, count finding still visible"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL %-56s\n' "the broken leg hid the count or was not recorded" >&2
	fail_count=$((fail_count + 1))
fi

# ── 7c · a DRIFTING delegated leg must not silence the counts either ─────────────────
# 7b covers the leg that could not look (2); the measured incident on main was DRIFT (1)
# at the config-env leg — and a plausible regression is "keep stopping on real drift".
# Same demand with an exit-1 stub: the count finding stays the verdict and the leg's
# drift wording is recorded in the same log.
printf '#!/bin/sh\nexit 1\n' >"$BENCH/fake-leg-drift.sh"
mv "$BENCH/fake-leg-drift.sh" "$TREE/scripts/check-config-env-docs.sh"
bash "$TREE/scripts/check-public-counts.sh" >"$BENCH/7c.log" 2>&1
assert_rc "a drifting delegated leg does not silence the counts" 1 "$?"
if grep -q "integrations (measured" "$BENCH/7c.log" && grep -q "out of date" "$BENCH/7c.log"; then
	printf '  ok    %-56s\n' "drifting leg recorded, count finding still visible"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL %-56s\n' "the drifting leg hid the count or was not recorded" >&2
	fail_count=$((fail_count + 1))
fi

# ── 7d/7e · the combined-exit TAIL itself, on counts that are CLEAN ────────────────────
# In 7b/7c the rc 1 comes from the count body (the mutated README), so a tail that
# swapped its branches — or never ran — would still pass those cells. These two run the
# UNMUTATED decoy (README restored to canon) so the verdict is produced by the tail
# alone: drift leg ⇒ 1 with "reported drift", blind leg ⇒ 2 with "counts themselves
# were checked".
sed -i "s/\b$m integrations\b/$n integrations/" "$TREE/README.md"
bash "$TREE/scripts/check-public-counts.sh" >"$BENCH/7d.log" 2>&1
assert_rc "clean counts + drifting leg exits 1 via the tail" 1 "$?"
if grep -q "reported drift" "$BENCH/7d.log"; then
	printf '  ok    %-56s\n' "tail drift verdict recorded"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL %-56s\n' "tail drift verdict missing" >&2
	fail_count=$((fail_count + 1))
fi
printf '#!/bin/sh\nexit 2\n' >"$BENCH/fake-leg-blind.sh"
mv "$BENCH/fake-leg-blind.sh" "$TREE/scripts/check-config-env-docs.sh"
bash "$TREE/scripts/check-public-counts.sh" >"$BENCH/7e.log" 2>&1
assert_rc "clean counts + blind leg exits 2 via the tail" 2 "$?"
if grep -q "could not look (exit 2" "$BENCH/7e.log"; then
	printf '  ok    %-56s\n' "tail blind verdict recorded"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL %-56s\n' "tail blind verdict missing" >&2
	fail_count=$((fail_count + 1))
fi

# Abnormal exits are inability to compare, not evidence of a false claim. Exercise
# each delegate through the real gate with clean counts, including shell noexec /
# not-found statuses and a simulated signal status. Restore files via rename.
cp "$TREE/scripts/check-config-env-docs.sh" "$BENCH/saved-env.sh"
printf '#!/bin/sh\nexit 0\n' >"$BENCH/clean-env.sh"
mv "$BENCH/clean-env.sh" "$TREE/scripts/check-config-env-docs.sh"
for leg in check-config-env-docs check-cli-ref-docs check-openapi-op-descriptions; do
	cp "$TREE/scripts/$leg.sh" "$BENCH/saved-leg.sh"
	for abnormal_rc in 126 127 137; do
		printf '#!/bin/sh\nexit %s\n' "$abnormal_rc" >"$BENCH/abnormal-leg.sh"
		mv "$BENCH/abnormal-leg.sh" "$TREE/scripts/$leg.sh"
		log="$BENCH/$leg-$abnormal_rc.log"
		bash "$TREE/scripts/check-public-counts.sh" >"$log" 2>&1
		assert_rc "clean counts + $leg exit $abnormal_rc" 2 "$?"
		if grep -q "died abnormally (exit $abnormal_rc)" "$log" \
			&& grep -q "CANNOT LOOK" "$log" \
			&& grep -q "could not look (exit 2" "$log" \
			&& ! grep -qE 'reported drift|out of date|--write' "$log"; then
			printf '  ok    %-56s\n' "$leg exit $abnormal_rc explains inability to compare"
			pass_count=$((pass_count + 1))
		else
			printf '  FAIL %-56s\n' "$leg exit $abnormal_rc misclassified" >&2
			fail_count=$((fail_count + 1))
		fi
	done
	mv "$BENCH/saved-leg.sh" "$TREE/scripts/$leg.sh"
done
mv "$BENCH/saved-env.sh" "$TREE/scripts/check-config-env-docs.sh"

# ── A · --counts-only (the dev pull-request check) runs the count body alone ────────────
# The body is python3 and needs no Go toolchain; the three Go legs are skipped by name. A
# healthy tree must pass in that form, and one extra integration must still fail with the
# legs skipped, not with a CANNOT LOOK from a leg that did not run. The probe lives in the
# fixture tree only: the directory copies are new inodes, the real tree is never touched.
bash "$TREE/scripts/check-public-counts.sh" --counts-only >"$BENCH/A-healthy.log" 2>&1
assert_rc "counts-only: healthy tree passes without Go" 0 "$?"
# The drift expectation takes the live count from the healthy run's derived line, not a
# hardcoded number: the next PR that adds a connector and updates README.md would otherwise
# turn this cell red with nothing wrong (review of).
integrations_count="$(sed -n 's/^derived:.* integrations=\([0-9][0-9]*\).*/\1/p' "$BENCH/A-healthy.log" | head -n 1)"
mkdir -p "$TREE/connectors/zz-count-probe" && printf 'package zzcountprobe\n' >"$TREE/connectors/zz-count-probe/probe.go"
[ -f "$TREE/connectors/zz-count-probe/probe.go" ] || {
	echo "test-public-counts-verdicts: ⛔ CANNOT INSPECT: the cell A probe never landed" >&2
	exit 2
}
bash "$TREE/scripts/check-public-counts.sh" --counts-only >"$BENCH/A-drift.log" 2>&1
assert_rc "counts-only: one extra integration is red" 1 "$?"
if grep -q "SKIP check-config-env-docs" "$BENCH/A-drift.log" \
	&& grep -q "SKIP check-cli-ref-docs" "$BENCH/A-drift.log" \
	&& grep -q "SKIP check-openapi-op-descriptions" "$BENCH/A-drift.log" \
	&& grep -qF "states $integrations_count integrations (measured: $((integrations_count + 1)))" "$BENCH/A-drift.log" \
	&& ! grep -q "CANNOT LOOK" "$BENCH/A-drift.log"; then
	printf '  ok    %-56s\n' "counts-only skips all three legs, reports the drift"
	pass_count=$((pass_count + 1))
else
	printf '  FAIL %-56s\n' "counts-only skips all three legs, reports the drift"
	fail_count=$((fail_count + 1))
fi

# ── 8 · and the REAL tree was not touched at any moment ──────────────────────────────
# It is the cell that answers for the whole fix, and it also covers a NEW risk that the
# hardlink introduces: if the gate wrote IN PLACE over a linked file, it would corrupt the
# original. If someone reintroduces the mutation in the tree, or the gate writes, this goes red.
if [ "$(sha256sum < "$REPO_ROOT/README.md")" != "$real_readme" ]; then
	printf '  FAIL %-56s\n' "the real tree was MUTATED" >&2
	fail_count=$((fail_count + 1))
else
	printf '  ok    %-56s\n' "the real tree is never touched"
	pass_count=$((pass_count + 1))
fi

# And the tree is left as it was: a battery that leaves the repo touched is worse than not having one.
bash "$GATE" >"$BENCH/7.log" 2>&1
assert_rc "the tree is clean again after the mutation" 0 "$?"

echo "test-public-counts-verdicts: $pass_count passed, $fail_count failed"
[ "$fail_count" -eq 0 ] || exit 1
exit 0
