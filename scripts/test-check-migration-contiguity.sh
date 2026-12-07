#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for scripts/check-migration-contiguity.sh — the gate that refuses a GAP in a migration
# directory.
#
# ⛔ WHY THIS BATTERY EXISTS, AND WHY IT ARRIVES LATE. The gate was written without one, and with
# `ls` it read the DIRECTORY ON DISK instead of the versioned tree. Self-hosted runners
# reuse the same checkout between runs: `git checkout <sha>` leaves the TRACKED files right, but
# the UNTRACKED garbage of the previous run is still there. That broke `mainline-ci` and was
# invisible to any test that did not fabricate that condition on purpose — which is
# exactly what the «untracked garbage» case below does.
#
# Every green case is paired with the red that proves it did not pass by chance, and the two
# cases that hold up the fix lean on a real repository, not on a mock.
set -u

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"

# ⛔ GIT ENVIRONMENT ISOLATION. Git EXPORTS `GIT_DIR` to hooks from every LINKED worktree
# —that is, from any parallel session— and `GIT_DIR` TAKES PRECEDENCE OVER `-C`: without sanitizing, the
# throwaway repositories that this battery builds are the LIVE repository of whoever invokes it.
# MEASURED on 2026-08-30 against a throwaway target repository, without this line: the target
# received COMMITS. It fails closed: not being able to isolate is «could not».
#
# This file is `#!/bin/sh`, so the path is resolved through `$0` and not `BASH_SOURCE` —
# verified that `scripts/lib/git-env.sh` sources cleanly under dash.
_olivares_git_env="${ROOT}/scripts/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
olivares_git_env_isolate
# GitHub Actions exports GITHUB_SHA for the outer repository, which does not exist in
# the throwaway repositories below. Unset it (and any ambient OLIVARES_MIGRATION_DIRS)
# so local-index and public-export cases exercise their own mode; GITHUB_SHA cases pass
# an explicit commit from the throwaway repository.
unset GITHUB_SHA OLIVARES_MIGRATION_DIRS
SCRIPT="${ROOT}/scripts/check-migration-contiguity.sh"
pass=0
fail=0

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT HUP INT TERM

check() {
	if [ "$3" -eq 0 ]; then
		pass=$((pass + 1)); printf '  ok    %-58s %s\n' "$1" "$2"
	else
		fail=$((fail + 1)); printf '  FAIL  %-58s %s\n' "$1" "$2"
	fi
}

# ⛔ THE SCRIPT IS COPIED INSIDE THE TOY REPO, and it is not a convenience: the gate resolves its root
# with `ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"`, so it ALWAYS looks at the
# repository where the file lives. Invoking it from outside with another `cwd` proves nothing — I
# tried it and the eight boxes gave «m does not exist», which is a COULD_NOT_LOOK disguised as a
# red. Copied inside, `BASH_SOURCE` falls in the throwaway repo and the gate measures what it is asked.
repo="$WORK/r"
mkdir -p "$repo/scripts" "$repo/m"
cp "$SCRIPT" "$repo/scripts/"
GATE="scripts/$(basename "$SCRIPT")"
( cd "$repo" && git init -q . && git config user.email t@t && git config user.name t )
for n in 001 002 003; do : > "$repo/m/${n}_x.up.sql"; done
( cd "$repo" && git add -A >/dev/null 2>&1 && git commit -qm base )

run_gate() { ( cd "$repo" && env OLIVARES_MIGRATION_DIRS=m "$@" bash "$GATE" ) >"$WORK/out" 2>"$WORK/err"; rc=$?; }

echo "check-migration-contiguity — tracked tree, not the directory"

run_gate
[ "$rc" -eq 0 ] && grep -q 'CONTIGUOUS' "$WORK/out"
check "three contiguous tracked migrations: CONTIGUOUS" "exit 0" $?

grep -q 'tracked tree' "$WORK/out"
check "the check SAYS where it read from (no silent fallback)" "declared mode" $?

# GitHub asks for the tree that triggered the job, even if HEAD has advanced in the persistent checkout.
# Both answers and the third are tested: clean historical, gap at HEAD and unresolvable ref.
clean_sha="$(git -C "$repo" rev-parse HEAD)"
clean_short="$(printf '%.12s' "$clean_sha")"
( cd "$repo" && git rm -q m/002_x.up.sql && git commit -qm gap )
gap_sha="$(git -C "$repo" rev-parse HEAD)"
run_gate GITHUB_SHA="$clean_sha"
[ "$rc" -eq 0 ] && grep -q "requested tree ${clean_short}" "$WORK/out"
check "clean GITHUB_SHA overrides a later HEAD with a gap" "requested tree" $?

run_gate GITHUB_SHA="$gap_sha"
[ "$rc" -eq 1 ] && grep -q 'has gaps: 002' "$WORK/err"
check "a gap in requested GITHUB_SHA still returns red" "missing 002" $?

run_gate GITHUB_SHA=ffffffffffffffffffffffffffffffffffffffff
[ "$rc" -eq 2 ] && grep -q 'COULD NOT CHECK: cannot resolve' "$WORK/err"
check "an unresolvable GITHUB_SHA returns 2, not a pass" "third response" $?

# Executable mutant: it ignores the input and goes back to HEAD. The clean historical SHA must kill it against
# the gappy HEAD; this way the cell cannot pass because both trees happened to be equal.
mutant="$repo/scripts/check-migration-contiguity.head-mutant.sh"
sed 's/^TREE_REF="${GITHUB_SHA:-HEAD}"$/TREE_REF=HEAD/' "$SCRIPT" > "$mutant"
if cmp -s "$SCRIPT" "$mutant" || ! bash -n "$mutant"; then
	echo "check-migration-contiguity: TREE_REF mutation not applied or syntax broken" >&2
	exit 2
fi
( cd "$repo" && env OLIVARES_MIGRATION_DIRS=m GITHUB_SHA="$clean_sha" \
	bash "scripts/$(basename "$mutant")" ) >"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 1 ] && grep -q 'has gaps: 002' "$WORK/err"
check "TREE_REF=HEAD mutant dies against the historical SHA" "red mutant" $?

git -C "$repo" checkout -q "$clean_sha"

# ⛔ THE CASE THAT HOLDS UP THE WHOLE FIX: UNTRACKED garbage from the previous runner.
: > "$repo/m/009_left_by_the_previous_run.up.sql"
run_gate
[ "$rc" -eq 0 ] && grep -q '001..003' "$WORK/out"
check "an UNTRACKED .up.sql does not count (previous runner residue)" "ls-files, not ls" $?

# and the control that proves the previous case does not pass by not looking: the SAME garbage, tracked,
# does open a gap and the gate flags it.
( cd "$repo" && git add m/009_left_by_the_previous_run.up.sql >/dev/null 2>&1 )
run_gate
[ "$rc" -ne 0 ] && grep -q '004' "$WORK/err" 2>/dev/null || grep -q '004' "$WORK/out"
check "the SAME migration, now tracked, DOES flag gap 004..008" "positive control" $?
( cd "$repo" && git rm -q --cached m/009_left_by_the_previous_run.up.sql >/dev/null 2>&1; rm -f m/009_left_by_the_previous_run.up.sql )

# a migration just added to the index —the case of whoever is writing it— DOES count.
: > "$repo/m/004_the_one_i_am_writing.up.sql"
( cd "$repo" && git add m/004_the_one_i_am_writing.up.sql >/dev/null 2>&1 )
run_gate
[ "$rc" -eq 0 ] && grep -q '001..004' "$WORK/out"
check "a migration in the INDEX counts (ls-tree HEAD would miss it)" "indexed" $?
( cd "$repo" && git rm -q --cached m/004_the_one_i_am_writing.up.sql >/dev/null 2>&1; rm -f m/004_the_one_i_am_writing.up.sql )

# real gap, tracked: red
: > "$repo/m/006_x.up.sql"
( cd "$repo" && git add -A >/dev/null 2>&1 )
run_gate
[ "$rc" -eq 1 ] && grep -q 'has gaps: 004 005' "$WORK/err"
check "a REAL gap still returns red" "missing 004..005" $?
( cd "$repo" && git rm -q --cached m/006_x.up.sql >/dev/null 2>&1; rm -f m/006_x.up.sql )

# Outside a repository: fallback to disk, DECLARED. GITHUB_SHA is left set on purpose:
# the export can inherit the Actions input and its lack of `.git` must NOT turn into rc=2.
flat="$WORK/p"; mkdir -p "$flat/m"
for n in 001 002; do : > "$flat/m/${n}_x.up.sql"; done
( mkdir -p "$flat/scripts" && cp "$SCRIPT" "$flat/scripts/" && cd "$flat" \
	&& env OLIVARES_MIGRATION_DIRS=m GITHUB_SHA=ffffffffffffffffffffffffffffffffffffffff \
	bash "$GATE" ) >"$WORK/out" 2>&1; rc=$?
[ "$rc" -eq 0 ] && grep -q 'directory on disk' "$WORK/out"
check "no repository + GITHUB_SHA: disk fallback is DECLARED" "export without git" $?

# a directory that does not exist is COULD_NOT_LOOK, not a green
( cd "$repo" && env OLIVARES_MIGRATION_DIRS=does-not-exist bash "$GATE" ) >"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 2 ] && grep -q 'COULD NOT CHECK: missing does-not-exist' "$WORK/err"
check "a missing directory returns 2, not 0" "third response" $?

# ⛔ THE THIRD ANSWER, AND ITS TWO HALVES. In the published export the whole module is
# cured away, so the leg has no subject and NEVER will: rc=2 there is noise and brings down
# the job of the public CI. The two cases go together on purpose — the green only means something
# if the mutant that changes the classification puts the rc=2 back.
public_tree="$WORK/exported"
mkdir -p "$public_tree/scripts"
cp "$ROOT/scripts/hub-leg.sh" "$public_tree/scripts/hub-leg.sh"
bash "$ROOT/scripts/hub-leg.sh" --marker-signature > "$public_tree/PUBLIC-EXPORT.md"
cp "$SCRIPT" "$public_tree/scripts/check-migration-contiguity.sh"
( cd "$public_tree" && git init -q . && git config user.email t@t && git config user.name t )

( cd "$public_tree" && bash scripts/check-migration-contiguity.sh ) >"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 0 ] && grep -q 'SCOPED' "$WORK/out"
check "public export without the module: SCOPED rc 0, not 2 that fails the job" "third response" $?

# MUTANT: the SAME tree stops being public as soon as a hub-only path appears. If the
# rc kept being 0 here, the exception would be a wildcard and not a bounded answer.
mkdir -p "$public_tree/commercial"
( cd "$public_tree" && bash scripts/check-migration-contiguity.sh ) >"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 2 ] && grep -q 'COULD NOT CHECK: missing cloud/control-plane/migrations' "$WORK/err"
check "classifier->hub mutant: returns 2 again" "third response" $?
rmdir "$public_tree/commercial"

# And the exception is ONLY for the DEFAULT subject: pointing the leg elsewhere in the
# same public tree is still a 2, because there the error belongs to whoever pointed it.
( cd "$public_tree" && env OLIVARES_MIGRATION_DIRS=does-not-exist bash scripts/check-migration-contiguity.sh ) \
	>"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 2 ] && grep -q 'COULD NOT CHECK: missing does-not-exist' "$WORK/err"
check "in the export, a NONDEFAULT subject still returns 2" "third response" $?

# A partial, failed Git read must preserve diagnostics and refuse classification.
fake_git="$WORK/bin"
mkdir -p "$fake_git"
cat > "$fake_git/git" <<'FAKE'
#!/usr/bin/env bash
# Only the tree listing fails; other Git operations retain their actual behavior.
if [ "${1:-}" = "ls-tree" ]; then
	printf '001_x.up.sql
003_x.up.sql
'
	printf 'synthetic tree read failure\n' >&2
	exit 128
fi
exec /usr/bin/env -u PATH_FAKE "$OLIVARES_REAL_GIT" "$@"
FAKE
chmod +x "$fake_git/git"
OLIVARES_REAL_GIT="$(command -v git)"
export OLIVARES_REAL_GIT

( cd "$repo" && env OLIVARES_MIGRATION_DIRS=m GITHUB_SHA="$(cd "$repo" && command git rev-parse HEAD)" 	PATH="$fake_git:$PATH" bash "$GATE" ) >"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 2 ] && grep -q 'COULD NOT CHECK' "$WORK/err" && grep -q 'ls-tree' "$WORK/err" \
	&& grep -q 'synthetic tree read failure' "$WORK/err"
check "partial failed ls-tree: rc 2 COULD NOT LOOK" "partial read" $?

# A read failure must not recommend renumbering a migration.
! grep -q 'has gaps' "$WORK/out" && ! grep -q 'has gaps' "$WORK/err" \
	&& ! grep -qi 'renumera' "$WORK/out" && ! grep -qi 'renumera' "$WORK/err"
check "a partial read NEVER reports GAPS or recommends renumbering" "partial read" $?

# The complete listing of the same tree still passes.
( cd "$repo" && env OLIVARES_MIGRATION_DIRS=m GITHUB_SHA="$(cd "$repo" && command git rev-parse HEAD)" 	bash "$GATE" ) >"$WORK/out" 2>"$WORK/err"; rc=$?
[ "$rc" -eq 0 ] && grep -q 'CONTIGUOUS' "$WORK/out"
check "complete read of the same tree: still CONTIGUOUS rc 0" "partial read" $?

echo ""
echo "check-migration-contiguity battery: $pass passed, $fail failed"
[ "$fail" -eq 0 ] || exit 1
