#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md.
#
# test-rebase-web-branch.sh — battery of `rebase-web-branch.sh`.
#
# It measures WHAT MATTERS, which is what it REFUSES to do. The version this script replaces warned
# about a non-reconstructible conflict and went on, and with that it committed `<<<<<<<` markers inside a
# `.go` in two commits. A battery that only checked the happy path would have come out green.
#
# The decoys are real git repositories under a temp dir of their OWN (not `/tmp`, which in this
# container is `noexec` and which other processes on the machine also share), with their local `origin`, and the SUT is
# invoked with `bash` so that the execute bit does not enter the measurement.
set -uo pipefail

# ⛔ GIT ENVIRONMENT ISOLATION. Git EXPORTS `GIT_DIR` to hooks from every LINKED worktree
# —that is, from any parallel session— and `GIT_DIR` OVERRIDES `-C`: unsanitized, the
# disposable repositories this bench builds are the LIVE repository of whoever invokes it.
# MEASURED on 2026-08-30 against a disposable target repository, with this very file and without
# this line: the target received COMMITS. It fails closed: not being able to isolate is «could not».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
olivares_git_env_isolate

SUT="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/rebase-web-branch.sh"
[ -f "$SUT" ] || { echo "test-rebase-web-branch: ⛔ COULD NOT CHECK: cannot find $SUT" >&2; exit 2; }

PASSED=0; FAILED=0
judge() { # <expected status> <actual status> <name> <output> [required fragment]
  local want="$1" actual="$2" name="$3" out="$4" frag="${5:-}"
  if [ "$want" != "$actual" ]; then
    printf 'FAIL   %-58s expected=%s got=%s\n' "$name" "$want" "$actual"; FAILED=$((FAILED+1))
    printf '%s\n' "$out" | head -4 | sed 's/^/       SUT| /'
    return
  fi
  # ⛔ SAME REASON AS IN THE SUT: `<producer> | grep -q` exits 141 WHEN IT MATCHES under pipefail.
  #    Here it would also be a battery that fails exactly when the case PASSES.
  if [ -n "$frag" ] && case "$out" in *"$frag"*) false ;; *) true ;; esac; then
    printf 'FAIL   %-58s correct rc but missing «%s»\n' "$name" "$frag"; FAILED=$((FAILED+1))
    printf '%s\n' "$out" | head -4 | sed 's/^/       SUT| /'
    return
  fi
  printf 'ok     %-58s %s\n' "$name" "rc=$actual"; PASSED=$((PASSED+1))
}

# ⛔ OUTSIDE THE REPOSITORY, AND AN INCIDENT OF MY OWN TAUGHT ME THIS. The first version put the
#    decoys in `<repo>/.rebase-web-selftest`, that is INSIDE the tree: the «outside a
#    git repository» case then ran the SUT against MY OWN repository, which is one — it even
#    ran `task build:web` and rewrote `bundle-source.stamp` in my worktree. The case «passed»
#    for a reason that was not its own, and its mutant SURVIVED. A decoy inside the subject is not
#    a decoy.
ROOT_TMP=$(mktemp -d "${TMPDIR:-/var/tmp}/rebase-web-selftest.XXXXXX") || {
  echo "test-rebase-web-branch: ⛔ COULD NOT CHECK: could not create the temporary directory" >&2; exit 2; }
trap 'rm -rf "$ROOT_TMP"' EXIT

g() { GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_CONFIG_NOSYSTEM=1 \
      GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t \
      git "$@"; }

make_fixture() { # <conflicting file> -> prints the branch's worktree
  # ⛔ TWO SEPARATE `local`s, and it is not style: `local a="$1" b="$a"` declares BOTH names before
  #    assigning, so `$a` in the second expansion is the freshly declared and EMPTY local. With
  #    `set -u` that aborts the function; without it, the three decoys would have shared a directory and
  #    two cases would have «passed» inside someone else's open rebase. Measured here.
  local conflict_file="$1"
  local d="$ROOT_TMP/$(printf '%s' "$conflict_file" | tr '/.' '__')"
  mkdir -p "$d/upstream" "$d/clone"
  ( cd "$d/upstream" && g init -q -b main . \
      && mkdir -p "$(dirname "$conflict_file")" && printf 'base\n' > "$conflict_file" \
      && g add -A && g commit -qm base ) >/dev/null 2>&1
  # ⛔ THE SETUP IS CHECKED, NOT ASSUMED: without HEAD the clone has nothing to rebase onto and the
  #    SUT would fail for a reason that is not the one the case measures.
  g -C "$d/upstream" rev-parse --verify -q HEAD >/dev/null 2>&1 || { printf ''; return 2; }
  ( cd "$d" && g clone -q upstream clone ) >/dev/null 2>&1
  local branch_side="${2:-from the branch}"
  local main_side="${3:-from main}"
  ( cd "$d/clone" && g checkout -q -b feature/x \
      && printf '%s\n' "$branch_side" > "$conflict_file" && g add -A && g commit -qm branch ) >/dev/null 2>&1
  # and main moves in the SAME file, so that it conflicts
  ( cd "$d/upstream" && printf '%s\n' "$main_side" > "$conflict_file" && g add -A && g commit -qm advance ) >/dev/null 2>&1
  printf '%s' "$d/clone"
}

# ── 1 · a conflict in SOURCE is refused, and says so by name ──────────────────────────────────
t=$(make_fixture "core/api/something.go"); rc_m=$?
if [ "$rc_m" = "2" ] || [ -z "$t" ]; then
  echo 'FAIL   source fixture could not be built — inconclusive'; FAILED=$((FAILED+1))
else
  out=$( cd "$t" && bash "$SUT" 2>&1 ); rc=$?
  judge 1 "$rc" 'a conflict in a SOURCE file is REJECTED' "$out" 'core/api/something.go'
  judge 1 "$rc" 'and warns that the rebase remains OPEN' "$out" 'THE REBASE REMAINS IN PROGRESS'
  # and it has not touched the tree beyond the rebase: the file keeps its markers for the human
  if [ "$(cd "$t" && git grep -c '^<<<<<<< ' -- 'core/api/something.go' 2>/dev/null | tail -1)" = "" ]; then
    printf 'FAIL   %-58s the conflict was not left visible to the user\n' 'leaves the conflict unresolved'; FAILED=$((FAILED+1))
  else
    printf 'ok     %-58s\n' 'leaves the conflict unresolved for the user'; PASSED=$((PASSED+1))
  fi
fi

# ── 2 · on `main` it refuses without touching anything ───────────────────────────────────────
t=$(make_fixture "core/api/other.go")
if [ -n "$t" ]; then
  out=$( cd "$t" && git checkout -q main 2>/dev/null; cd "$t" && bash "$SUT" 2>&1 ); rc=$?
  judge 1 "$rc" 'on main it is REJECTED' "$out" 'not main'
fi

# ── 3 · with a DETACHED HEAD it refuses BEFORE rebasing ────────────────────────────────────
t=$(make_fixture "core/api/third.go")
if [ -n "$t" ]; then
  out=$( cd "$t" && git checkout -q --detach 2>/dev/null; cd "$t" && bash "$SUT" 2>&1 ); rc=$?
  judge 1 "$rc" 'with DETACHED HEAD it is rejected before starting' "$out" 'detached'
fi

# ── 4 · outside a git repository: COULD NOT LOOK (2), not a green ───────────────────────
mkdir -p "$ROOT_TMP/no-git"
out=$( cd "$ROOT_TMP/no-git" && bash "$SUT" 2>&1 ); rc=$?
judge 2 "$rc" 'outside a git repository reports COULD NOT CHECK' "$out" 'COULD NOT LOOK'

# ── 5 · from a SUBDIRECTORY it anchors to the worktree's root ─────────────────────────────────
#    It reproduces the incident that cost the fix: run from a subdirectory, the script
#    computed the digest without being able to read the sources and wrote a GARBAGE stamp over the good one.
t=$(make_fixture "core/api/fourth.go")
if [ -n "$t" ]; then
  mkdir -p "$t/un/sub/dir"
  out=$( cd "$t/un/sub/dir" && bash "$SUT" 2>&1 ); rc=$?
  root=$(printf '%s' "$out" | sed -n 's/^rebase-web-branch: root //p' | head -1)
  real=$(cd "$t" && pwd -P)
  if [ "$(cd "${root:-/nothing}" 2>/dev/null && pwd -P)" = "$real" ]; then
    printf 'ok     %-58s\n' 'from a subdirectory it anchors to the root'; PASSED=$((PASSED+1))
  else
    printf 'FAIL   %-58s anchor=%s root=%s\n' 'from a subdirectory it anchors to the root' "${root:-<empty>}" "$real"
    FAILED=$((FAILED+1))
    printf '%s\n' "$out" | head -3 | sed 's/^/       SUT| /'
  fi
fi

# ── 6 · the RATCHET conflict is resolved and said, instead of refused ─────────────────────
#    ⛔ THIS CASE EXISTS BECAUSE IT WAS MISSING. The five above conflict in a SOURCE, so the SUT
#    refuses before reaching the ratchet resolution — the path that really does work
#    had not a single box. It was exposed on rewriting that `if` as a `case` to take a
#    pipe off `grep -q` (which under pipefail exits 141 WHEN IT MATCHES): the change compiled, the
#    battery stayed green, and it measured nothing.
#
#    It does not reach the end on purpose: after resolving, the SUT rebuilds the bundle and the decoy is not
#    the repo. What is asserted is that it RESOLVES AND SAYS SO, not that it finishes.
t=$(make_fixture "cmd/olivares/consoleroutes_test.go" "const consoleUncoveredBudget = 61" "const consoleUncoveredBudget = 60")
if [ -n "$t" ]; then
  out=$( cd "$t" && bash "$SUT" 2>&1 )
  case "$out" in
    *"ratchet resolved to the main value"*)
      printf 'ok     %-58s\n' 'the ratchet conflict is resolved and reported'; PASSED=$((PASSED+1)) ;;
    *)
      printf 'FAIL   %-58s the SUT did not resolve the ratchet\n' 'the ratchet conflict is resolved and reported'
      FAILED=$((FAILED+1)); printf '%s\n' "$out" | head -4 | sed 's/^/       SUT| /' ;;
  esac
fi


# ── 7 · the amend's POST-CONDITION: WHAT WAS COMMITTED is judged ──────────────────────────
#    The SUT indexes the regenerated files with several `git add`s and then amends the head commit. The
#    `add`s and the `--amend` write THE SAME index, so a transient `index.lock` can
#    knock down an `add` and be released before the commit: that path leaves a commit WITHOUT the regenerated files and
#    the SUT saying «✓», that is, INHERITING the ratchet that exists to RE-MEASURE.
#    MEASURED on 2026-08-24 rebasing: a foreign lock left the ratchet unindexed while
#    `dist` and the stamp DID get in. Guarding each `add` narrows the window; checking the RESULT
#    closes it. These boxes come in through `--verificar-amend`, which runs THE SAME function as the
#    production path: a copy of the logic in the battery would age separately.
montar_trinquete() { # <dir> <valor commiteado>
  mkdir -p "$1/cmd/olivares" "$1/core/internal/webui/dist" || return 1
  ( cd "$1" || exit 1
    git init -q .
    git config user.email testigo@olivares.ai
    git config user.name testigo
    printf 'const consoleUncoveredBudget = %s\n' "$2" > cmd/olivares/consoleroutes_test.go
    printf 'x\n' > core/internal/webui/dist/a.js
    printf 'sello\n' > core/internal/webui/bundle-source.stamp
    git add -- cmd/olivares/consoleroutes_test.go core/internal/webui/dist \
               core/internal/webui/bundle-source.stamp
    git commit -qm base ) >/dev/null 2>&1
}

t="$ROOT_TMP/pc-coincide"
if montar_trinquete "$t" 7; then
  out=$( cd "$t" && bash "$SUT" --verificar-amend 7 2>&1 ); rc=$?
  judge 0 "$rc" 'postcondition: committed content matches the measurement' "$out"
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'postcondition: matches'; FAILED=$((FAILED+1))
fi

# THE DEFECT THIS EXISTS TO CATCH: the commit was left with the old ratchet.
t="$ROOT_TMP/pc-heredado"
if montar_trinquete "$t" 51; then
  out=$( cd "$t" && bash "$SUT" --verificar-amend 38 2>&1 ); rc=$?
  judge 1 "$rc" 'postcondition: inherited ratchet (51) with census 38' "$out" 'lacks the measured value'
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'postcondition: inherited'; FAILED=$((FAILED+1))
fi

t="$ROOT_TMP/pc-sucio"
if montar_trinquete "$t" 7; then
  printf 'y\n' > "$t/core/internal/webui/dist/a.js"
  out=$( cd "$t" && bash "$SUT" --verificar-amend 7 2>&1 ); rc=$?
  judge 1 "$rc" 'postcondition: regenerated content OUTSIDE the commit' "$out" 'OUTSIDE the commit'
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'postcondition: dirty'; FAILED=$((FAILED+1))
fi

# And the THIRD ANSWER: «could not look» (2) is not confused with «finding» (1).
t="$ROOT_TMP/pc-unreadable"
mkdir -p "$t" && ( cd "$t" || exit 1
  git init -q .; git config user.email t@olivares.ai; git config user.name t
  printf 'nothing\n' > otro.txt; git add -- otro.txt; git commit -qm base ) >/dev/null 2>&1
out=$( cd "$t" && bash "$SUT" --verificar-amend 7 2>&1 ); rc=$?
judge 2 "$rc" 'postcondition: no readable ratchet in HEAD exits 2, not 1' "$out"

# ── An UNKNOWN argument is rejected, and does NOT touch the repository ────────────────────
#    Before this box, any flag that was not `--push` was silently ignored and the SUT
#    ran the WHOLE rebase with amend. I measured it on myself invoking `--verificar-amend` from
#    the worktree of a branch that does not carry that flag: fifteen minutes of work where I expected a
#    read. The box demands BOTH halves, because an `exit 2` that has already amended is worth
#    nothing: rc=2 **and** the head intact.
t=$(make_fixture "core/api/unknown.go")
if [ -n "$t" ]; then
  before=$( cd "$t" && git rev-parse HEAD 2>/dev/null )
  out=$( cd "$t" && bash "$SUT" --no-such-flag 2>&1 ); rc=$?
  after=$( cd "$t" && git rev-parse HEAD 2>/dev/null )
  judge 2 "$rc" 'an unknown flag reports COULD NOT CHECK' "$out" 'unknown argument'
  if [ -n "$before" ] && [ "$before" = "$after" ]; then
    printf 'ok     %-58s\n' 'and leaves the branch head unchanged'; PASSED=$((PASSED+1))
  else
    printf 'FAIL   %-58s before=%s after=%s\n' 'and leaves the branch head unchanged' "${before:0:9}" "${after:0:9}"
    FAILED=$((FAILED+1))
  fi
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'unknown flag'; FAILED=$((FAILED+1))
fi

# ── WHOSE WORK THE BUNDLE IS ATTRIBUTED TO ──────────────────────────────────────────
# The SUT rebuilds the bundle and puts it in a commit. Until 2026-08-26 it ALWAYS put it in the
# head with `--amend`, and that ATTRIBUTES its work to whoever passed through last: measured on two
# real branches, a ONE-line commit titled `docs(audit): ...` came out with 182 and 183 files, the
# bundle inside. It breaks nothing -the content and the merge are identical- and that is why it survived: the
# damage is that `git blame` on dist/assets/*.js points to a documentation commit.
#
# Rule: it is amended ONLY if ALL the head's files fall in GEN_DIRS. «Touches any» is NOT
# enough, and it is the case that slips through: a MIXED commit (code + bundle) would also carry off
# the attribution, and it is harder to see because that commit does touch the bundle. The mixed case below is
# exactly the counterexample to the lax version.
clasifica() { # <repo> <sha> -> ENMIENDA | COMMIT-PROPIO
  # ⛔ IT CALLS THE SUT, IT DOES NOT REIMPLEMENT THE RULE. The first version of this battery copied here
  #    the two `show --numstat`s and the `-eq`, with the comment «the EXACT logic of the SUT» — and that is
  #    precisely what ages separately: the day production changes the rule, the copy would stay
  #    green testing the old rule. It is the same reason `verificar_amend` has its entry
  #    point; this one uses `--clasifica-cabeza`.
  ( cd "$1" && bash "$SUT" --clasifica-cabeza "$2" 2>/dev/null )
}

attrib="$ROOT_TMP/atribucion"
mkdir -p "$attrib/core/internal/webui/dist/assets" "$attrib/docs" "$attrib/web/src"
( cd "$attrib" && g init -q -b main . && printf 'seed\n' > README.md && g add -A && g commit -qm seed ) >/dev/null 2>&1
if ! g -C "$attrib" rev-parse --verify -q HEAD >/dev/null 2>&1; then
  printf 'FAIL   %-58s %s\n' 'attribution: setup' 'could not create the repo: the three cases prove nothing'
  FAILED=$((FAILED+1))
else
  ( cd "$attrib" && printf 'var a=1\n' > core/internal/webui/dist/assets/a.js \
      && printf 'stamp\n' > core/internal/webui/bundle-source.stamp && g add -A \
      && g commit -qm 'build(web): refresh versioned bundle' ) >/dev/null 2>&1
  bundle_only=$(g -C "$attrib" rev-parse HEAD)
  ( cd "$attrib" && printf 'text\n' > docs/nota.md && g add -A && g commit -qm 'docs(audit): one line' ) >/dev/null 2>&1
  docs_only=$(g -C "$attrib" rev-parse HEAD)
  ( cd "$attrib" && printf 'export const x=1\n' > web/src/x.ts \
      && printf 'var b=2\n' > core/internal/webui/dist/assets/b.js && g add -A \
      && g commit -qm 'feat(web): codigo Y bundle' ) >/dev/null 2>&1
  mixto=$(g -C "$attrib" rev-parse HEAD)

  for pair in "bundle_only:ENMIENDA:a head consisting ENTIRELY of the bundle is amended" \
             "docs_only:COMMIT-PROPIO:a docs head is NOT amended" \
             "mixto:COMMIT-PROPIO:a MIXED head is not amended either"; do
    var="${pair%%:*}"; rest="${pair#*:}"; want="${rest%%:*}"; name="${rest#*:}"
    eval "sha=\$$var"
    got=$(clasifica "$attrib" "$sha")
    if [ "$got" = "$want" ]; then
      printf 'ok     %-58s %s\n' "$name" "$got"; PASSED=$((PASSED+1))
    else
      printf 'FAIL   %-58s expected=%s got=%s\n' "$name" "$want" "$got"; FAILED=$((FAILED+1))
    fi
  done

  # COUNTERFACTUAL: the lax rule («touches any») on the MIXED gives ENMIENDA. If it stopped giving it,
  # this case would no longer be distinguishing anything and would have to be redone.
  laxa=$(g -C "$attrib" show --numstat --format= "$mixto" -- core/internal/webui/dist core/internal/webui/bundle-source.stamp 2>/dev/null | grep -c . || true)
  if [ "${laxa:-0}" -gt 0 ]; then
    printf 'ok     %-58s %s\n' 'the mixed case DISTINGUISHES the two rules' 'the relaxed rule would amend it'
    PASSED=$((PASSED+1))
  else
    printf 'FAIL   %-58s %s\n' 'the mixed case DISTINGUISHES the two rules' 'the mixed case does not touch the bundle: it distinguishes nothing'
    FAILED=$((FAILED+1))
  fi
fi



# ⛔ THE THREE NEGATIVES OF `--desde`, and they are negative ON PURPOSE. The flag exists to SKIP a
#    commit that already landed in `main` with another SHA, that is, to DISCARD work from a branch. A
#    flag like that has to refuse more than it accepts, and the three ways of getting it wrong are: not giving
#    <rev>, giving one that does not exist, and giving one that is not an ancestor of the branch (skipping it would not describe
#    that branch, it would describe another).
#
#    The three are tested HERE and not by hand because a check that only lives in a commit
#    message is never run again by anyone.
SCRIPT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/rebase-web-branch.sh"

rc_of() { ( cd "$(git rev-parse --show-toplevel)" && bash "$SCRIPT" "$@" >/dev/null 2>&1 ); echo $?; }

rc=$(rc_of --desde)
if [ "$rc" = "2" ]; then
    printf 'ok     %-58s %s\n' '--desde without <rev> reports COULD NOT CHECK' "rc=$rc"; PASSED=$((PASSED+1))
else
    printf 'FAIL   %-58s %s\n' '--desde without <rev> reports COULD NOT CHECK' "expected 2, got $rc"; FAILED=$((FAILED+1))
fi

rc=$(rc_of --desde no-such-rev)
if [ "$rc" = "2" ]; then
    printf 'ok     %-58s %s\n' '--desde <nonexistent rev> reports COULD NOT CHECK' "rc=$rc"; PASSED=$((PASSED+1))
else
    printf 'FAIL   %-58s %s\n' '--desde <nonexistent rev> reports COULD NOT CHECK' "expected 2, got $rc"; FAILED=$((FAILED+1))
fi

# And the one that discriminates: a commit that EXISTS but is not an ancestor of HEAD. Without this cell the two
# above would pass with a script that ALWAYS refused.
FOREIGN="$(git rev-list --max-count=1 origin/main 2>/dev/null || true)"
if [ -n "$FOREIGN" ] && ! git merge-base --is-ancestor "$FOREIGN" HEAD 2>/dev/null; then
    rc=$(rc_of --desde "$FOREIGN")
    if [ "$rc" = "1" ]; then
        printf 'ok     %-58s %s\n' '--desde <non-ancestor rev> is REJECTED' "rc=$rc"; PASSED=$((PASSED+1))
    else
        printf 'FAIL   %-58s %s\n' '--desde <non-ancestor rev> is REJECTED' "expected 1, got $rc"; FAILED=$((FAILED+1))
    fi
else
    printf 'ok     %-58s %s\n' '--desde <non-ancestor>: no subject in this tree' 'declared, not simulated'
    PASSED=$((PASSED+1))
fi

# ⛔ PRECEDENCE OF `--desde` OVER THE STATE, IN DISPOSABLE REPOSITORIES.
#    The three cells above measure rc against the tree the bench is invoked from.
#    These measure the DEFECT that those cannot: the same malformed `--desde` had to
#    exit 2 on feature, on main, with a detached HEAD and with a rebase already open, and it
#    could not touch HEAD / index / worktree / rebase state nor fetch origin/main.
#    Decoys: their own `git init` + `git clone`, with GIT_CONFIG_GLOBAL/SYSTEM at /dev/null.
#    Never `git worktree add` on the product. The SUT is $SUT (the real script).
work_state() { # <repo>
  local d="$1" gd
  # --absolute-git-dir: `rev-parse --git-dir` can be `.git` relative to this bench,
  #    and then rebase-merge would read the PRODUCT repository, not the decoy.
  gd=$(g -C "$d" rev-parse --absolute-git-dir 2>/dev/null) || { printf 'NOGIT\n'; return; }
  printf 'HEAD=%s\n' "$(g -C "$d" rev-parse --verify -q HEAD 2>/dev/null || echo none)"
  printf 'SYM=%s\n' "$(g -C "$d" symbolic-ref -q HEAD 2>/dev/null || echo detached)"
  printf 'LS=%s\n' "$(g -C "$d" ls-files -s | cksum)"
  printf 'UNMERGED=%s\n' "$(g -C "$d" ls-files -u | cksum)"
  printf 'PORCELAIN=%s\n' "$(g -C "$d" status --porcelain=v1 | cksum)"
  printf 'DIFF=%s\n' "$(g -C "$d" diff 2>/dev/null | cksum)"
  printf 'CACHED=%s\n' "$(g -C "$d" diff --cached 2>/dev/null | cksum)"
  printf 'RM=%s\n' "$( [ -d "$gd/rebase-merge" ] && echo yes || echo no )"
  printf 'RA=%s\n' "$( [ -d "$gd/rebase-apply" ] && echo yes || echo no )"
  if [ -d "$gd/rebase-merge" ]; then
    printf 'HEADNAME=%s\n' "$(cat "$gd/rebase-merge/head-name" 2>/dev/null)"
    printf 'ONTO=%s\n' "$(cat "$gd/rebase-merge/onto" 2>/dev/null)"
    printf 'MSGNUM=%s\n' "$(cat "$gd/rebase-merge/msgnum" 2>/dev/null)"
    printf 'END=%s\n' "$(cat "$gd/rebase-merge/end" 2>/dev/null)"
    printf 'STOPPED=%s\n' "$(cat "$gd/rebase-merge/stopped-sha" 2>/dev/null)"
  fi
  if [ -d "$gd/rebase-apply" ]; then
    printf 'APPLYHEAD=%s\n' "$(cat "$gd/rebase-apply/head-name" 2>/dev/null)"
  fi
}
remote_state() { # <repo> — moves if the SUT fetches
  local d="$1"
  printf 'ORIGIN_MAIN=%s\n' "$(g -C "$d" rev-parse origin/main 2>/dev/null || echo none)"
  printf 'FETCH_HEAD=%s\n' "$(g -C "$d" rev-parse --verify -q FETCH_HEAD 2>/dev/null || echo none)"
}
run_sut() { # <repo> [args...] -> the SUT's stdout+stderr; rc in $?
  local d="$1"
  shift
  ( cd "$d" && GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_CONFIG_NOSYSTEM=1 \
      GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@t GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@t \
      bash "$SUT" "$@" 2>&1 )
}
assert_unchanged() { # <before_work> <before_remote> <repo> <name>
  local before_work="$1" before_remote="$2" d="$3" name="$4" after_work after_remote
  after_work=$(work_state "$d")
  after_remote=$(remote_state "$d")
  if [ "$before_work" = "$after_work" ] && [ "$before_remote" = "$after_remote" ]; then
    printf 'ok     %-58s\n' "$name"; PASSED=$((PASSED+1))
  else
    printf 'FAIL   %-58s the SUT changed HEAD/index/worktree/rebase or fetched origin\n' "$name"
    FAILED=$((FAILED+1))
  fi
}

# feature + nonexistent rev => 2, without mutating or fetching
t=$(make_fixture "core/api/since-feature.go")
if [ -n "$t" ]; then
  before_work=$(work_state "$t"); before_remote=$(remote_state "$t")
  out=$( run_sut "$t" --desde no-such-rev ); rc=$?
  judge 2 "$rc" 'nonexistent --desde on feature returns 2' "$out" 'does not resolve to a commit'
  assert_unchanged "$before_work" "$before_remote" "$t" 'and on feature neither changes state nor fetches origin'
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'nonexistent --desde on feature'; FAILED=$((FAILED+1))
fi

# main + nonexistent rev => 2 (it used to exit 1 «not main»), without mutating
t=$(make_fixture "core/api/since-main.go")
if [ -n "$t" ]; then
  g -C "$t" checkout -q main
  before_work=$(work_state "$t"); before_remote=$(remote_state "$t")
  out=$( run_sut "$t" --desde no-such-rev ); rc=$?
  judge 2 "$rc" 'nonexistent --desde on main returns 2' "$out" 'does not resolve to a commit'
  assert_unchanged "$before_work" "$before_remote" "$t" 'and on main neither changes state nor fetches origin'
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'nonexistent --desde on main'; FAILED=$((FAILED+1))
fi

# detached HEAD + nonexistent rev => 2 (it used to exit 1 «detached»), without mutating
t=$(make_fixture "core/api/since-detach.go")
if [ -n "$t" ]; then
  g -C "$t" checkout -q --detach
  before_work=$(work_state "$t"); before_remote=$(remote_state "$t")
  out=$( run_sut "$t" --desde no-such-rev ); rc=$?
  judge 2 "$rc" 'nonexistent --desde with detached HEAD returns 2' "$out" 'does not resolve to a commit'
  assert_unchanged "$before_work" "$before_remote" "$t" 'and with detached HEAD neither changes state nor fetches origin'
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'nonexistent --desde with detached HEAD'; FAILED=$((FAILED+1))
fi

# open rebase + nonexistent rev => 2, and the rebase stays exactly the same
t=$(make_fixture "core/api/since-rebase.go")
if [ -n "$t" ]; then
  g -C "$t" fetch -q origin main
  ( cd "$t" && g rebase origin/main >/dev/null 2>&1 ) || true
  gd=$(g -C "$t" rev-parse --absolute-git-dir)
  if [ -d "$gd/rebase-merge" ] || [ -d "$gd/rebase-apply" ]; then
    before_work=$(work_state "$t"); before_remote=$(remote_state "$t")
    out=$( run_sut "$t" --desde no-such-rev ); rc=$?
    judge 2 "$rc" 'nonexistent --desde with an open rebase returns 2' "$out" 'does not resolve to a commit'
    assert_unchanged "$before_work" "$before_remote" "$t" 'and the open rebase is left unchanged'
  else
    printf 'FAIL   %-58s could not leave a rebase open\n' 'nonexistent --desde with an open rebase'
    FAILED=$((FAILED+1))
  fi
else
  printf 'FAIL   %-58s could not set up the fixture\n' 'nonexistent --desde with an open rebase'; FAILED=$((FAILED+1))
fi

# a commit that EXISTS and is not an ancestor: it is still 1 (finding), not 2
t=$(make_fixture "core/api/since-ajeno.go")
if [ -n "$t" ]; then
  ( cd "$t" || exit 1
    g checkout -q -b tmp/ajeno main
    printf 'ajeno\n' > ajeno.txt
    g add ajeno.txt
    g commit -qm ajeno ) >/dev/null 2>&1
  FOREIGN_FIX=$(g -C "$t" rev-parse HEAD)
  g -C "$t" checkout -q feature/x
  before_work=$(work_state "$t")
  out=$( run_sut "$t" --desde "$FOREIGN_FIX" ); rc=$?
  judge 1 "$rc" '--desde <non-ancestor rev> is REJECTED (fixture)' "$out" 'is not an ancestor'
  after_work=$(work_state "$t")
  if [ "$before_work" = "$after_work" ]; then
    printf 'ok     %-58s\n' 'non-ancestor: HEAD/index/worktree/rebase unchanged'; PASSED=$((PASSED+1))
  else
    printf 'FAIL   %-58s changed the work while rejecting it\n' 'non-ancestor: HEAD/index/worktree/rebase unchanged'
    FAILED=$((FAILED+1))
  fi
else
  printf 'FAIL   %-58s could not set up the fixture\n' '--desde non-ancestor fixture'; FAILED=$((FAILED+1))
fi

# a valid ancestor: the same SOURCE-conflict refusal as without --desde (current behavior)
t=$(make_fixture "core/api/since-ancestor.go")
if [ -n "$t" ]; then
  ANC=$(g -C "$t" rev-parse --verify -q 'HEAD^')
  if [ -n "$ANC" ]; then
    out=$( run_sut "$t" --desde "$ANC" ); rc=$?
    judge 1 "$rc" '--desde <ancestor> still conflicts in SOURCE' "$out" 'core/api/since-ancestor.go'
    judge 1 "$rc" '--desde <ancestor> leaves the rebase OPEN' "$out" 'THE REBASE REMAINS IN PROGRESS'
    judge 1 "$rc" '--desde <ancestor> announces the skip' "$out" 'skipping everything up to'
  else
    printf 'FAIL   %-58s could not determine the ancestor\n' '--desde ancestor fixture'; FAILED=$((FAILED+1))
  fi
else
  printf 'FAIL   %-58s could not set up the fixture\n' '--desde ancestor fixture'; FAILED=$((FAILED+1))
fi

printf 'test-rebase-web-branch: %s passed, %s failed\n' "$PASSED" "$FAILED"
[ "$FAILED" -eq 0 ]
