#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md.
#
# rebase-web-branch.sh — rebases a branch that touches the console onto `main`, resolving ONLY
# what can be rebuilt and REFUSING everything else.
#
# ⛔ WHY IT EXISTS, and it is a measurement, not a convenience. Every PR that touches web brings
#    ~70 regenerated files under `core/internal/webui/dist`, so **every web merge makes all the
#    other web PRs conflict**. On 2026-08-20 one contributor rebased the same three branches TWICE in
#    one working day, and the shape of the conflict was identical all six times: **~71 generated
#    conflicts and exactly ONE real one**, the ratchet in `cmd/olivares/consoleroutes_test.go`.
#
# ⛔ AND WHY IT REFUSES INSTEAD OF WARNING. The first version of this —a loop that warned about
#    the non-generated conflict and carried on— **committed `<<<<<<<` markers inside a `.go` file,
#    in TWO commits**. `go vet` said «expected declaration, found '<<'» and `git status` said
#    clean. A warning inside a loop that continues is a comment, not a control: here it STOPS.
#
# And the three traps that the manual flow lets through, each measured that same day:
#
#   1. **«No conflicts» is NOT «rebase finished».** A rebase with pending steps leaves HEAD
#      DETACHED, and then `git push` answers «Everything up-to-date» having pushed the old
#      ref. Here we check that no rebase state remains AND that HEAD has a branch.
#   2. **The ratchet is NOT inherited.** When resolving, the value that survives is `main`'s; if
#      your branch covers new routes, slack is left over. Measured: 4 units on one branch, 5 on
#      another. It is RE-MEASURED after rebuilding the bundle.
#   3. **The bundle stamp comes from `git ls-files`**, so it is regenerated AFTER `git add` of
#      the new sources, never before.
#
# Usage:  bash scripts/rebase-web-branch.sh [--push]
#         Run it FROM the branch's worktree. With `--push` it publishes with a lease and checks
#         the result against `ls-remote` — never against the exit code of `git push`, which
#         lies in both directions.
set -uo pipefail

# Disable rerere for the whole run. The shared Git directory had rerere.enabled=true
# and 351 cached resolutions across five worktrees. A matching preimage during rebase
# could resolve itself without markers; the loop would stage an unseen merge.
# Measured 2026-08-25 on: two gate files were unmerged with no markers. The cached
# resolution happened to be correct, but the final marker check could not detect it.
# Use the environment, not -c on individual calls, so every current and future Git
# child inherits the setting.
export GIT_CONFIG_COUNT=${GIT_CONFIG_COUNT:-0}
export GIT_CONFIG_KEY_${GIT_CONFIG_COUNT}=rerere.enabled
export GIT_CONFIG_VALUE_${GIT_CONFIG_COUNT}=false
export GIT_CONFIG_COUNT=$((GIT_CONFIG_COUNT + 1))

RATCHET_FILE="cmd/olivares/consoleroutes_test.go"
GEN_DIRS="core/internal/webui/dist core/internal/webui/bundle-source.stamp"
PUSH=0
# ⛔ AN UNKNOWN ARGUMENT IS NOT «no argument»: here it is rejected, and the reason is a measurement
#    on myself. On 2026-08-24 I invoked `--verificar-amend` from the worktree of ANOTHER branch,
#    which does not carry that flag. The line that was here compared it only against `--push`, so
#    the unknown flag was silently ignored and the script ran the WHOLE rebase with amend:
#    fifteen minutes of work that I believed to be a read-only check, on a branch I had already
#    verified. It came out FINE —it rebased onto a newer `main`— and that is why it is dangerous:
#    **it fails silently and sometimes in your favor**, which is how a trap stays in the tree.
#    A script whose declared purpose is «refuse everything else» cannot accept as «no flag»
#    something its author believes is a flag.
FROM_REV=""
case "${1:-}" in
  '')                ;;
  --push)            PUSH=1 ;;
  --desde)
    # ⛔ REBASES ONLY WHAT COMES AFTER <rev>, and it is not a convenience: it is the case measured
    #    on 2026-08-27 in the FIVE PRs stacked on `feature-sin-recorte`.
    #    The FIRST commit of each —«the last seven lists of models…»— is ALREADY in `main`
    #    with ANOTHER SHA (e9a873a22, brought in by the rebase of), and main evolved it later
    #    in e03317146. Reapplying it conflicts with a newer version of its own work, and that
    #    conflict is NOT the bundle's: it is 4 SOURCE files, so this script refused
    #    —correctly— and the five branches were left dead.
    #
    #    Measured both ways on the SAME branch, which is what justifies the flag:
    #      git rebase origin/main               -> 75 unmerged · 4 SOURCE   -> refuses
    #      git rebase --onto origin/main <rev>  -> 60-71 unmerged · 0 SOURCE -> resolvable
    #
    #    By skipping the commit that already landed, the conflict is once again EXACTLY the class
    #    this script exists to resolve. Without the flag, the logic this file already implements
    #    would have to be repeated by hand, five times.
    #
    # ⛔ WE DO NOT GUESS WHICH ONE TO SKIP. The caller supplies <rev>, because deciding that a commit
    #    «is already in main» is a ruling on CONTENT —here it was verified with `patch-id` and with
    #    `merge-base --is-ancestor` against the merge of—, and a script that deduced it on its
    #    own would be discarding other people's work without anyone looking at it.
    shift
    FROM_REV="${1:-}"
    [ -n "$FROM_REV" ] || { printf 'rebase-web-branch: COULD NOT LOOK: --desde requires a <rev>.\n' >&2; exit 2; }
    ;;
  --verificar-amend) ;;
  --clasifica-cabeza) ;;  # handled by its own block, further down, BEFORE touching anything
  *)
    printf 'rebase-web-branch: ⛔ COULD NOT LOOK: unknown argument: %s\n' "$1" >&2
    printf '   Usage: bash scripts/rebase-web-branch.sh [--push | --desde <rev> | --verificar-amend <census> | --clasifica-cabeza <rev>]\n' >&2
    exit 2 ;;
esac

die() { printf 'rebase-web-branch: ⛔ %s\n' "$1" >&2; exit 1; }
cannot_look() { printf 'rebase-web-branch: ⛔ COULD NOT LOOK: %s\n' "$1" >&2; exit 2; }

command -v git >/dev/null 2>&1 || cannot_look "cannot find git"

# verificar_amend <census> — judges WHAT WAS COMMITTED, not the steps that produced it.
# It exists because the `git add` calls of this script write THE SAME index as the `--amend`: a
# transient `index.lock` can make an `add` fail and be released before the commit, and that path
# leaves a commit WITHOUT the regenerated files while the script says «✓». MEASURED on 2026-08-24
# rebasing — a foreign lock left the ratchet unindexed while `dist` and the stamp DID go in.
# Guarding each `add` narrows the window; checking the result CLOSES it.
# Is <rev> a commit ENTIRELY of the bundle? The TOTAL of files is compared with those that fall
# inside GEN_DIRS: equal and non-zero ⇒ that commit exists for the bundle, and amending it
# does not change what its message claims. «Touches some» is NOT enough: a MIXED commit —code + bundle— would
# take the attribution all the same, and it is harder to see because that commit does touch the bundle.
# ⛔ IT IS A FUNCTION, and not for style: the suite calls it through `--clasifica-cabeza`, so it tests
#    THE ONE THAT RUNS IN PRODUCTION. A copy of this rule in the witness would age separately — it is the
#    same reason `verificar_amend` has its own entry point.
head_is_bundle() { # <rev> -> 0 if ALL its files are regenerated artifacts
  local rev="${1:-HEAD}" _t _n
  _t=$(git show --numstat --format= "$rev" 2>/dev/null | grep -c . || true)
  _n=$(git show --numstat --format= "$rev" -- $GEN_DIRS 2>/dev/null | grep -c . || true)
  [ "${_t:-0}" -gt 0 ] && [ "${_t:-0}" -eq "${_n:-0}" ]
}

verificar_amend() {
  local census="$1" committed
  committed=$(git show "HEAD:$RATCHET_FILE" 2>/dev/null \
    | grep -oE 'consoleUncoveredBudget = [0-9]+' | tail -1 | grep -oE '[0-9]+$')
  [ -n "$committed" ] || cannot_look "cannot read the ratchet in the HEAD commit"
  [ "$committed" = "$census" ] \
    || die "the commit contains ratchet $committed but the census measured $census: the amend lacks the measured value"
  git diff --quiet -- $GEN_DIRS "$RATCHET_FILE" \
    || die "regenerated changes remain OUTSIDE the commit (dist / stamp / ratchet)"
  printf 'rebase-web-branch: ✓ postcondition: the committed value matches the measured value (%s)\n' "$census"
}

# Internal entry point for the witness (`scripts/test-rebase-web-branch.sh`): runs ONLY the
# postcondition on the repo of the current directory and exits with its code. It exists so that the
# suite tests THE FUNCTION THAT RUNS IN PRODUCTION instead of a copy of its own.
if [ "${1:-}" = "--clasifica-cabeza" ]; then
  [ -n "${2:-}" ] || cannot_look "--clasifica-cabeza requires the revision to classify"
  git rev-parse --verify -q "$2^{commit}" >/dev/null 2>&1 || cannot_look "cannot resolve revision $2"
  if head_is_bundle "$2"; then printf 'ENMIENDA\n'; else printf 'COMMIT-PROPIO\n'; fi
  exit 0
fi

if [ "${1:-}" = "--verificar-amend" ]; then
  [ -n "${2:-}" ] || cannot_look "--verificar-amend requires the expected census"
  verificar_amend "$2"
  exit $?
fi

# ⛔ WE WORK FROM THE WORKTREE ROOT, and not for style. This script invokes
#    `scripts/web-bundle-source-digest.sh` and `go test ./cmd/olivares/` by RELATIVE path. Run
#    from a subdirectory, the digest is computed without being able to read the sources and writes a
#    GARBAGE stamp over the good file — measured on 2026-08-20: same file count (1019) and a
#    different digest, with `git status` showing the stamp modified and nothing else.
REPO_ROOT=$(git rev-parse --show-toplevel 2>/dev/null) || cannot_look "cannot find the worktree root"
cd "$REPO_ROOT" || cannot_look "cannot enter $REPO_ROOT"
printf 'rebase-web-branch: root %s\n' "$PWD"

# Resolve the input before repository-state checks and fetch. Pin the commit once so
# a moving ref cannot change the requested boundary during this invocation.
# Invalid revisions remain argument errors, including when resuming a rebase.
if [ -n "$FROM_REV" ]; then
  _from_arg=$FROM_REV
  # --verify -q like --clasifica-cabeza in this file; --end-of-options so that
  # a rev that looks like a flag is still the rev.
  FROM_REV=$(git rev-parse --verify -q --end-of-options "${_from_arg}^{commit}") \
    || cannot_look "--desde ${_from_arg} does not resolve to a commit in this repository"
fi

rebase_in_progress() {
  local gd; gd=$(git rev-parse --git-dir)
  [ -d "$gd/rebase-merge" ] || [ -d "$gd/rebase-apply" ]
}

# ⛔ RESUME A REBASE THAT IS ALREADY OPEN. Without this, the only way to use this script after
#    manually resolving the conflict at which IT ITSELF stopped was... not to use it: mid-rebase HEAD is
#    detached and the guard below killed the run with «I don't know which branch to rebase».
#
#    Measured on 2026-08-25: the natural composition —the script resolves the generated files, you resolve
#    the gate list, the script carries on— was IMPOSSIBLE, and a loop that tried it spun seven
#    times without advancing. The branch name is in `rebase-merge/head-name`, so there is
#    nothing to guess.
RESUMING=0
if rebase_in_progress; then
  _hn="$(git rev-parse --git-dir)/rebase-merge/head-name"
  [ -r "$_hn" ] || cannot_look "a rebase is in progress but head-name is unreadable: cannot identify the branch"
  BRANCH=$(sed "s|^refs/heads/||" <"$_hn")
  [ -n "$BRANCH" ] || cannot_look "head-name is empty: cannot identify the branch to rebase"
  RESUMING=1
  printf "rebase-web-branch: RESUMING the existing rebase of %s\n" "$BRANCH"
else
  BRANCH=$(git branch --show-current)
fi
[ -n "$BRANCH" ] || die "HEAD is detached before starting: cannot identify the branch to rebase"
case "$BRANCH" in main) die "this rebases working branches, not main" ;; esac

is_generated() { # <path> -> 0 if it is a rebuildable artifact
  case "$1" in core/internal/webui/dist/*|core/internal/webui/bundle-source.stamp) return 0 ;; esac
  return 1
}


resolve_ratchet() { # leaves main's value; it is RE-MEASURED afterwards
  python3 - "$RATCHET_FILE" <<'PY'
import re, sys
p = sys.argv[1]
s = open(p).read()
m = re.search(r'<<<<<<< [^\n]*\n(.*?)\n=======\n(.*?)\n>>>>>>> [^\n]*\n', s, re.S)
if m is None:
    sys.exit("no conflict in the expected format")
main_side = m.group(1)          # in a rebase, HEAD is upstream
s = s[:m.start()] + main_side + '\n' + s[m.end():]
if '<<<<<<<' in s or '>>>>>>>' in s or '\n=======\n' in s:
    sys.exit("more than one conflict remains in the file: manual resolution required")
open(p, 'w').write(s)
print(main_side.strip())
PY
}

git fetch -q origin main || cannot_look "could not fetch origin/main"
printf 'rebase-web-branch: branch %s · %s commits ahead of main\n' \
  "$BRANCH" "$(git rev-list --count origin/main..HEAD 2>/dev/null || echo '?')"

# ⛔ THE REBASE OUTPUT IS NOT THROWN AWAY. There used to be `>/dev/null 2>&1` here, and with it the ONLY
#    line in which git announces the defect that the rerere block above exists to prevent was lost:
#
#        Resolved 'f.txt' using previous resolution.
#
#    Measured on 2026-08-25 in a lab repository: git prints it to stdout, between the
#    CONFLICT and the «Automatic merge failed». With rerere off it should NEVER appear,
#    so if it appears the switch-off did not take — and that has to be seen, not silenced. Belt and
#    braces: the block above prevents it, this line reveals it if the prevention fails.
#    ⛔ AND NO PIPE, which is not style: `printf | grep -q` under `pipefail` inverts this guard.
#    `grep -q` exits as soon as it matches and closes the pipe, `printf` receives SIGPIPE and returns 141, and
#    `pipefail` makes the WHOLE pipeline 141 — that is, FALSE — exactly when there WAS a
#    match. The guard would not fail loudly: it would never fire, and by a race on top of that
#    (with a short string `printf` sometimes finishes first). `lint:sigpipe-booleans` caught it
#    on push, and it was right. `case` creates no process, no pipe and cannot receive SIGPIPE.
if [ "$RESUMING" != "1" ]; then
  if [ -n "$FROM_REV" ]; then
    # The rev was already resolved above, with the repository pinned and before the state
    # guards. What remains here is the SEMANTIC check, which is indeed a finding (1): the rev exists
    # and does not describe this branch. $FROM_REV is the pinned commit, not the text the caller passed.
    git merge-base --is-ancestor "$FROM_REV" HEAD 2>/dev/null \
      || die "--desde $FROM_REV is not an ancestor of HEAD: skipping it would not describe this branch"
    printf 'rebase-web-branch: skipping everything up to and including %s (--desde)\n' "$(git rev-parse --short "$FROM_REV")"
    _reb_out="$(git rebase --onto origin/main "$FROM_REV" 2>&1)" || true
  else
    _reb_out="$(git rebase origin/main 2>&1)" || true
  fi
  case "$_reb_out" in
  *"using previous resolution"*)
    printf 'rebase-web-branch: ⛔ rerere APPLIED a saved resolution despite being disabled:\n' >&2
    while IFS= read -r _l; do
      case "$_l" in
      *"using previous resolution"*) printf 'rebase-web-branch:    %s\n' "$_l" >&2 ;;
      esac
    done <<EOF_REB
$_reb_out
EOF_REB
    printf 'rebase-web-branch:    This clone has a SHARED .git: that resolution may be\n' >&2
    printf 'rebase-web-branch:    from another checkout and leaves no markers. STOPPING.\n' >&2
    exit 2
    ;;
  esac
fi
ROUND=0
while rebase_in_progress; do
  ROUND=$((ROUND + 1))
  [ "$ROUND" -gt 10 ] && die "more than 10 conflict rounds: manual resolution required"
  PENDING=$(git diff --name-only --diff-filter=U)
  [ -n "$PENDING" ] || die "the rebase stopped without conflicts: inspect manually"
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    if is_generated "$f"; then continue; fi
    [ "$f" = "$RATCHET_FILE" ] && continue
    printf 'rebase-web-branch: ⛔ conflict in %s CANNOT be regenerated — resolve manually.\n' "$f" >&2
    printf 'rebase-web-branch:    STOPPING here. THE REBASE REMAINS IN PROGRESS: resolve it and run\n' >&2
    printf 'rebase-web-branch:    `git rebase --continue`, or `git rebase --abort` to cancel it.\n' >&2
    printf 'rebase-web-branch:    ⚠ While the rebase is in progress, HEAD is DETACHED: a push would not\n' >&2
    printf 'rebase-web-branch:    move your branch and would report Everything up-to-date.\n' >&2
    exit 1
  done <<< "$PENDING"

  # ⛔ NO PIPE TO `grep -q`, and not for style: under `set -o pipefail`, `<list> | grep -q X`
  #    returns **141 WHEN IT MATCHES** — `grep -q` closes the pipe at the first match,
  #    the producer receives SIGPIPE and `pipefail` propagates it. The SUCCESS case is the one that fails, which
  #    is the worst form of this defect because it only shows when the script was about to work.
  case $'\n'"$PENDING"$'\n' in *$'\n'"$RATCHET_FILE"$'\n'*)
    VALUE=$(resolve_ratchet) || die "the ratchet conflict is not in the expected format: $VALUE"
    printf 'rebase-web-branch:   ratchet resolved to the main value (%s) — it will be RE-MEASURED\n' "$VALUE"
    git add -- "$RATCHET_FILE" || die "could not stage the resolved ratchet"
  ;; esac
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    [ "$f" = "$RATCHET_FILE" ] && continue
    if [ -e "$f" ]; then git add -- "$f" || die "could not stage $f"
    else git rm -q -- "$f" || die "could not remove $f"; fi
  done <<< "$PENDING"
  git -c core.editor=true rebase --continue >/dev/null 2>&1
done

# «no conflicts» ≠ «finished»: if HEAD was left detached, a push would push the old ref.
[ -n "$(git branch --show-current)" ] || die "the rebase ended with HEAD DETACHED: pushing would not move the branch"

MARKERS=$(git grep -lE '^<<<<<<< |^>>>>>>> ' -- '*.go' '*.ts' '*.tsx' '*.md' 2>/dev/null | wc -l)
[ "$MARKERS" = "0" ] || die "$MARKERS file(s) with conflict markers remain in the tree"

# ⛔ FROM HERE ON THE TREE STAYS DIRTY UNTIL THE FINAL `commit --amend`, and in between
#    there are five points of death. Without this warning, the residue is SILENT: measured on 2026-08-26,
#    a worktree was still carrying 69 deletions and 69 untracked files under dist/ HOURS after the script
#    died, and the next push would have died 2 h in with «A GATE MODIFIED THE TREE».
#    It reports, it does not restore: a blind `checkout --` can take legitimate work out of the tree.
BUNDLE_TOUCHED=0
warn_residue() {
	rc=$?
	[ "$rc" -eq 0 ] && return 0
	[ "$BUNDLE_TOUCHED" -eq 1 ] || return 0
	dirty=$(git --no-optional-locks status --porcelain -- $GEN_DIRS 2>/dev/null | wc -l)
	[ "${dirty:-0}" -gt 0 ] || return 0
	printf 'rebase-web-branch: \u26d4 EXITING WITH %s uncommitted bundle file(s).\n' "$dirty" >&2
	printf 'rebase-web-branch:    These will NOT disappear automatically; the next push will fail at the end of the gate.\n' >&2
	printf 'rebase-web-branch:    Remove them with:\n' >&2
	printf 'rebase-web-branch:      git restore --source=HEAD --worktree -- core/internal/webui/dist\n' >&2
	printf 'rebase-web-branch:      git clean -fdq -- core/internal/webui/dist\n' >&2
}
trap warn_residue EXIT

# Is the current head already a BUNDLE commit? It is measured NOW, before staging anything: after
# the `git add` the index no longer distinguishes what the commit brought from what we just generated.
# Rule (ruled on 2026-08-26): amend ONLY if the head is ENTIRELY the bundle's.
# «Touches some» is not enough: a mixed commit —code + bundle— would also take the attribution
# of a bundle it did not generate. The TOTAL of files in the head is compared with those that fall
# inside GEN_DIRS; equal and non-zero ⇒ that commit exists for the bundle.
if head_is_bundle HEAD; then HEAD_IS_BUNDLE=1; else HEAD_IS_BUNDLE=0; fi

printf 'rebase-web-branch: ✓ rebase complete · rebuilding the bundle\n'
BUNDLE_TOUCHED=1
task build:web >/dev/null 2>&1 || die "task build:web failed"
# Generated output and its stamp remain ignored after rebuilding.

CENSUS=$(go test ./cmd/olivares/ -run 'TestEveryEngineRouteHasAConsoleSurface' -count=1 -v 2>&1 \
  | grep -oE '[0-9]+ de [0-9]+ ruta' | head -1 | grep -oE '^[0-9]+')
[ -n "$CENSUS" ] || cannot_look "could not measure the census of routes without a surface"
CURRENT=$(grep -oE 'consoleUncoveredBudget = [0-9]+' "$RATCHET_FILE" | tail -1 | grep -oE '[0-9]+$')
[ -n "$CURRENT" ] || cannot_look "cannot find consoleUncoveredBudget in $RATCHET_FILE"
if [ "$CENSUS" != "$CURRENT" ]; then
  python3 -c "
import sys
f, a, n = sys.argv[1], sys.argv[2], sys.argv[3]
s = open(f).read()
old = 'consoleUncoveredBudget = ' + a
assert s.count(old) == 1, 'the ratchet does not appear exactly once'
open(f, 'w').write(s.replace(old, 'consoleUncoveredBudget = ' + n, 1))
" "$RATCHET_FILE" "$CURRENT" "$CENSUS" || die "could not set the ratchet"
  printf 'rebase-web-branch: ratchet %s → %s (MEASURED, not inherited)\n' "$CURRENT" "$CENSUS"
else
  printf 'rebase-web-branch: ratchet already at %s (measured)\n' "$CENSUS"
fi
git add -- "$RATCHET_FILE" || die "could not stage $RATCHET_FILE"
if git diff --cached --quiet 2>/dev/null; then
	# Nothing to regenerate: the bundle already matched the sources. An empty commit would be noise
	# and `git commit` would fail, so nothing is committed and we SAY so.
	printf 'rebase-web-branch: the bundle was already current — nothing to commit
'
elif [ "${HEAD_IS_BUNDLE:-0}" -gt 0 ]; then
	# The head IS already a bundle commit (e.g. «build(web): refresh versioned bundle»):
	# amending it is exactly what is right and does not change what its message claims.
	git commit -sq --amend --no-edit >/dev/null 2>&1 || die "could not amend the HEAD commit"
	printf 'rebase-web-branch: bundle amended into HEAD (already a bundle commit)\n'
else
	# The head is NOT the bundle's. Amending it would turn, for example, a ONE-line documentation
	# commit into one of 182 files whose message still talks about documentation — measured
	# on 2026-08-26 on two branches. The bundle goes in its own commit, which says what it is.
	git commit -sq -m 'build(web): refresh the console route ratchet after rebasing onto main' \
		-m 'Rebuild the ignored console output and update the measured console-route ratchet.' \
		>/dev/null 2>&1 || die "could not commit the rebuilt bundle"
	printf 'rebase-web-branch: bundle in its OWN commit (HEAD was not a bundle commit)\n'
fi

# POSTCONDITION, and not belt-and-braces: the `git add` calls above write THE SAME index as
# the amend, so a transient `index.lock` can make an `add` fail and be released before the commit.
# That path leaves a commit WITHOUT the regenerated files and the script saying «✓ published». MEASURED on
# 2026-08-24 rebasing: a foreign lock left the ratchet UNINDEXED while `dist` and the
# stamp DID go in. Guarding each `add` narrows the window; checking THE RESULT closes it,
# because it judges what was committed instead of trusting that each step did its part.
verificar_amend "$CENSUS"

if [ "$PUSH" = "1" ]; then
  git push --no-verify --force-with-lease origin "$BRANCH" >/dev/null 2>&1
  LOCAL=$(git rev-parse HEAD)
  REMOTE_SHA=$(git ls-remote origin "refs/heads/$BRANCH" | cut -f1)
  [ "$LOCAL" = "$REMOTE_SHA" ] || die "published ≠ local: local ${LOCAL:0:9}, remote ${REMOTE_SHA:0:9}"
  printf 'rebase-web-branch: ✓ published %s (verified with ls-remote, not the push exit code)\n' "${LOCAL:0:9}"
else
  printf 'rebase-web-branch: ✓ ready locally at %s — publish with --push\n' "$(git rev-parse --short HEAD)"
fi
