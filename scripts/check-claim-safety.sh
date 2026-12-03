#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Would this commit, once materialized, DESTROY something that nobody has decided to destroy?
#
# ⛔ WHY IT EXISTS, AND IT IS NOT HYPOTHETICAL. On 2026-08-30 I published a claim that I declared as «one
# file, +14/−3» and that deleted **32 lines in EACH of the nine mailboxes** — an entry
# published to the whole fleet. The cause: `read-tree origin/main` in one call and
# `commit-tree -p origin/main` minutes later; `origin/main` moved FOUR TIMES in five
# minutes (worktrees share refs and the publishing one fetches on every entry), so the
# tree was from one `main` and the parent from ANOTHER, and everything `main` gained in between came out as DELETED.
#
# ⛔ AND WHAT NEEDS TO BE UNDERSTOOD: `git merge-tree` gave **rc 0**. It did not lie — it said «it does not
# CONFLICT», which is another question. **A clean deletion in fast-forward is exactly what that
# witness cannot see.** For «does not destroy» you have to COUNT THE DELETIONS, and that is what this does.
#
# Verdicts: 0 = clean · 1 = finding (deletes something protected, or touches a different number of files than
# declared) · 2 = COULD NOT LOOK. Never 0 by silence.
#
#   bash scripts/check-claim-safety.sh <commit> [base]        # default base: its first parent
#   OLIVARES_CLAIM_FILES=1 bash scripts/check-claim-safety.sh <commit>
set -u

# ⛔ THE AMBIENT GIT ENVIRONMENT DOES NOT DECIDE WHICH REPOSITORY OR WHICH STORE IS LOOKED AT. `GIT_DIR` arrives
# exported from any linked worktree, and an inherited `GIT_OBJECT_DIRECTORY` or
# `GIT_ALTERNATE_OBJECT_DIRECTORIES` would change the store that is read and the one that is written.
# It is sanitized like the rest of the house, before resolving anything; the library also brings the
# merge's own store (below).
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
  echo "check-claim-safety: COULD NOT CHECK: cannot load $_olivares_git_env (git isolation)." >&2
  exit 2; }
unset _olivares_git_env

PROTEGIDO="${OLIVARES_CLAIM_PROTECTED:-sessions/status/inbox/}"
# ⛔ MANDATORY since v2, and the reason is the one the reader found: being optional, OMITTING IT
# gave rc 0 «clean». A guard whose default mode is to check nothing does not protect: it protects
# whoever remembers it, who is precisely the one who does not need it. Now without it it is 2 — «could not look».
DECL="${OLIVARES_CLAIM_FILES:-}"
# ⛔ DELETIONS OUTSIDE WHAT IS PROTECTED, and this guard was born from a failure of MINE that it did not itself catch. On
# 2026-08-30 I published a claim that deleted **24 lines of the `Taskfile`** —by reusing wiring
# files built against an EARLIER base— and this guard said «clean»: it only looked at deletions
# under the protected prefix and at modes. **A guard that only protects what its author remembered to
# protect leaves out precisely what they did not foresee.**
#
# The form is the same one that already works with `OLIVARES_CLAIM_FILES`: what is expected is DECLARED, and
# the default is ZERO. A claim that only adds cannot have deletions; if it has them, either you reused a
# stale file or you are reverting someone else's work — both show up in the same number.
BORRA_OK="${OLIVARES_CLAIM_DELETIONS:-0}"

[ -n "$DECL" ] || { echo "check-claim-safety: COULD NOT CHECK: OLIVARES_CLAIM_FILES is not set." >&2
                    echo "  Declare how many files the change must touch. A change declared as one file" >&2
                    echo "  that touches ten must be rejected; without a declared count, there is nothing" >&2
                    echo "  to compare against. Example: OLIVARES_CLAIM_FILES=1 bash $0 <commit> [base]" >&2; exit 2; }

C="${1:-}"
[ -n "$C" ] || { echo "check-claim-safety: COULD NOT CHECK: no commit specified for review." >&2
                 echo "  usage: bash scripts/check-claim-safety.sh <commit> [base]" >&2; exit 2; }
git rev-parse --git-dir >/dev/null 2>&1 || { echo "check-claim-safety: COULD NOT CHECK: outside a repository." >&2; exit 2; }
CS=$(git rev-parse --verify "${C}^{commit}" 2>/dev/null) \
  || { echo "check-claim-safety: COULD NOT CHECK: '$C' is not a commit in this clone." >&2; exit 2; }

if [ $# -ge 2 ] && [ -n "${2:-}" ]; then
  BS=$(git rev-parse --verify "${2}^{commit}" 2>/dev/null) \
    || { echo "check-claim-safety: COULD NOT CHECK: base '$2' cannot be resolved." >&2; exit 2; }
else
  BS=$(git rev-parse --verify "${CS}^" 2>/dev/null) \
    || { echo "check-claim-safety: COULD NOT CHECK: '$C' has no first parent and no base was specified." >&2; exit 2; }
fi

# ⛔ THE BASE IS PRINTED RESOLVED TO A SHA, ALWAYS. A verdict against `origin/main` is not citable:
# that name means one thing now and another in five minutes, which is precisely the defect that created this.
echo "check-claim-safety: commit ${CS} · base ${BS}"

# ⛔ THE QUESTION IS ABOUT THE MERGED TREE, NOT ABOUT THE DIFF. A `git diff base..claim` measures
# «replace», and for a claim that DIVERGES from the base that marks as deleted everything the base
# gained on its own — which is the same false alarm I already ate today with the ten claims. What
# really lands is the MERGE: for a fast-forward claim the merged tree IS the claim's
# (and the deletion shows), and for a divergent one the merge keeps what is in the base (and there is no deletion).
# The merged tree is computed and THAT is compared with the base.
# ⛔ THE MERGE VERDICT IS READ FROM THE rc, NOT FROM WHETHER stdout CAME BACK EMPTY. An empty stdout can be
# a conflict, a git failure or a binary that is not there: all three are written the same. `merge-tree`
# exits != 0 when it conflicts, and that is the datum.
#
# ⛔ AND THE MERGE WRITES, AND IT CANNOT DO SO IN THE STORE OF THE REPOSITORY BEING JUDGED. `merge-tree
# --write-tree` writes the merged tree and, on conflict, the blobs with markers: measured with git
# 2.39.5 in a disposable repository, 2 loose objects in a merge that conflicts and 1 in a clean
# divergent one. On conflict this script exits 2 below and nobody reaches them again. The merge and
# EVERY read that depends on its tree go against a store of its OWN, temporary, that reads from the
# repository's resolved store and its alternates (`scripts/lib/git-env.sh`). Nothing is exported, and it is
# deleted on exit or on interruption; a SIGKILL lets no cleanup run. If it cannot be
# opened, or it does not read the base and the claim, it is 2: a store that does not see what it measures gives no verdict.
trap olivares_git_owned_store_close EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
olivares_git_owned_store_open "$BS" "$CS" "${BS}^{tree}" "${CS}^{tree}" || {
  echo "check-claim-safety: COULD NOT CHECK: could not open a separate object store for the merge." >&2
  echo "  Without it, the merge would write unreachable objects to the repository's store." >&2
  echo "  A store that cannot read both the base and the change cannot produce a valid result." >&2
  exit 2; }
FUS=$(olivares_git_owned merge-tree --write-tree "$BS" "$CS" 2>/dev/null); RCM=$?
if [ "$RCM" -ne 0 ] || [ -z "$FUS" ]; then
  echo "check-claim-safety: COULD NOT CHECK: merging ${CS} onto ${BS} causes conflicts." >&2
  echo "  The deletion check requires a conflict-free merge: rebase the change first." >&2; exit 2
fi
# The OID is MARKED: that tree lives in the own store and disappears with it. Citing it as an object
# recoverable from the repository would be citing something that does not exist there.
echo "  merged tree (temporary, in a separate object store removed on exit): ${FUS}"
NUM=$(olivares_git_owned diff --numstat "$BS" "$FUS" 2>/dev/null) || { echo "check-claim-safety: COULD NOT CHECK: git diff failed." >&2; exit 2; }
if [ -z "$NUM" ]; then
  echo "check-claim-safety: COULD NOT CHECK: the merge changes nothing from the base." >&2
  echo "  An empty change cannot be reported as clean: it may already be merged, or compared against itself." >&2; exit 2
fi

# The guard above is what makes this count reliable: `printf '%s\n' ""` emits ONE empty line,
# so over an empty diff this would give 1 and not 0. It is never reached with $NUM empty, on purpose.
NF=$(printf '%s\n' "$NUM" | wc -l)
printf '%s\n' "$NUM" | awk '{printf "  %6s +%-6s -%s\n", "", $1, $2" "$3}'
echo "  -- ${NF} file(s)"

RC=0
# 0-bis · deletions OUTSIDE the protected prefix, against what was declared
case "$BORRA_OK" in ''|*[!0-9]*) echo "check-claim-safety: COULD NOT CHECK: OLIVARES_CLAIM_DELETIONS='$BORRA_OK' is not a number." >&2; exit 2;; esac
BORRADAS=$(printf '%s\n' "$NUM" | awk -F'\t' -v p="$PROTEGIDO" '$3 !~ "^"p && $2 ~ /^[0-9]+$/ {s+=$2} END{print s+0}')
if [ "$BORRADAS" -gt "$BORRA_OK" ]; then
  echo "check-claim-safety: ⛔ FINDING — deletes ${BORRADAS} line(s) outside '${PROTEGIDO}', but ${BORRA_OK} were declared:" >&2
  printf '%s\n' "$NUM" | awk -F'\t' -v p="$PROTEGIDO" '$3 !~ "^"p && $2+0 > 0 {printf "      %s: -%s\n", $3, $2}' >&2
  echo "      An additions-only change cannot delete lines. Deletions may come from reusing a file" >&2
  echo "      built against a different base or reverting someone else's work." >&2
  echo "      If intentional: OLIVARES_CLAIM_DELETIONS=${BORRADAS}" >&2
  RC=1
fi
# ⛔ 0 · MODES. `git diff --numstat` COUNTS LINES and the mode travels in the TREE, not in the text
# diff: my own check «one file, +12/-0» was TRUE AND BLIND while the commit turned
# `test-claim-safety.sh` from 100755 into 100644 — a non-executable battery is a battery that the
# hook cannot run (`./scripts/...` exits 126). The probe that sees it is `git diff --summary`.
SUM=$(olivares_git_owned diff --summary "$BS" "$FUS" 2>/dev/null)
MODO=$(printf '%s\n' "$SUM" | grep -E '^ *mode change ' || true)
NONEXEC=$(printf '%s\n' "$SUM" | grep -E '^ *create mode 100644 scripts/' || true)
if [ -n "$MODO" ]; then
  echo "check-claim-safety: ⛔ FINDING — the commit changes file modes:" >&2
  printf '%s\n' "$MODO" | sed 's/^ */      /' >&2
  echo "      Mode changes do not appear in \`--numstat\`; inspect \`--summary\`. If unintentional," >&2
  echo "      rebuild the tree with the correct mode." >&2
  RC=1
fi
if [ -n "$NONEXEC" ]; then
  echo "check-claim-safety: ⛔ FINDING — new nonexecutable script(s) under scripts/:" >&2
  printf '%s\n' "$NONEXEC" | sed 's/^ */      /' >&2
  echo "      A script created with mode 100644 cannot run as \`./scripts/<name>.sh\` (exit 126)." >&2
  RC=1
fi

# 1 · deletions in protected paths
MAL=$(printf '%s\n' "$NUM" | awk -v p="$PROTEGIDO" '$3 ~ "^"p && $2 ~ /^[0-9]+$/ && $2+0 > 0 {print "      " $3 ": -" $2}')
if [ -n "$MAL" ]; then
  echo "check-claim-safety: ⛔ FINDING — the commit deletes lines under '${PROTEGIDO}':" >&2
  printf '%s\n' "$MAL" >&2
  echo "      Published correspondence must not be deleted as part of a code change. If an entry" >&2
  echo "      must be removed, use a separate commit that describes the removal." >&2
  RC=1
fi

# 2 · the DECLARED number of files
if [ -n "$DECL" ]; then
  case "$DECL" in ''|*[!0-9]*) echo "check-claim-safety: COULD NOT CHECK: OLIVARES_CLAIM_FILES='$DECL' is not a number." >&2; exit 2;; esac
  if [ "$NF" -ne "$DECL" ]; then
    echo "check-claim-safety: ⛔ FINDING — ${DECL} file(s) declared, but the change touches ${NF}." >&2
    echo "      A one-file change with ${NF} rows must be rejected before further review." >&2
    RC=1
  fi
fi

# ⛔ NARROW WARNING, AND IT COMES FROM A FLEET INCIDENT. `scripts/` TRAVELS WHOLE IN THE EXPORT, so
# a NEW script can reference paths that the mirror curates — and `lint:export-closure` is A LEG
# OF THE HOOK (three invocations in `.githooks/pre-push`). On 2026-08-30 I published
# `scripts/test-claim-safety.sh` without running that gate on it: `main` went red and from
# 17:20Z **no local push from any box passed the hook**. It was not one session's failure: the
# whole fleet paid for it.
#
# It fires ONLY with NEW files under `scripts/` —not with modifications— because a warning that
# lights up on everything does not inform: people learn to skip it. And it is a WARNING, not a finding: it does not change the rc,
# because this does not know whether you already ran it.
NEW_FILES=$(printf '%s\n' "$NUM" | awk -F'\t' '$3 ~ /^scripts\// {print $3}' | while IFS= read -r f; do
           olivares_git_owned cat-file -e "${BS}:${f}" 2>/dev/null || printf '%s\n' "$f"; done)
if [ -n "$NEW_FILES" ]; then
  echo "  ⚠ new script(s) under scripts/ — \`scripts/\` is included in the export:"
  printf '%s\n' "$NEW_FILES" | sed 's/^/      /'
  echo "     Run \`task lint:export-closure\` in a real checkout before publishing: this check"
  echo "     runs in the hook, and a finding on \`main\` blocks pushes from every host."
fi

[ "$RC" -eq 0 ] && echo "check-claim-safety: CLEAN — ${NF} file(s), no deletions under '${PROTEGIDO}'."
exit "$RC"
