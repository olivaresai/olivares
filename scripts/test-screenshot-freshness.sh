#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery of check-screenshot-freshness.sh.
#
# ⛔ WHY IT EXISTS, and I write it the same day I found the gate's worst defect: its selection pattern
#    chose **exactly 10 files and all 10 were historical archive**, so it gave 10
#    false findings and covered ZERO live material. Nothing saw it because nothing checked WHAT it examines.
#
#    A gate of this kind is not tested by counting findings —the number adds up by chance—: it is
#    tested by asserting **what enters the examination** and **what verdict comes out**. Case 7 is the one that would have
#    caught that defect and that is why it is written as its own case.
#
# ⚠ NO BACK DOOR: the decoy is set up as a real git repo and handed to the gate through
#   `OLIVARES_CLONE`, which is the anchor the gate already documents for itself — not a test
#   parameter added for this.
set -uo pipefail
d= D=   # cleared before the trap: an exit before the assignment removes nothing of the caller's
trap 'rm -rf -- "${D:-}" "${d:-}"' EXIT   # every exit; D and d only ever hold decoy repos and shims made here

# ⛔ GIT ENVIRONMENT ISOLATION, AND I DID NOT PUT THIS LINE HERE: `lint:git-env` demanded it on push,
#    and it was right. This battery pairs `mktemp -d` with `git init`, and git EXPORTS `GIT_DIR` to its
#    hooks from any LINKED worktree — that is, from every parallel session of this repo.
#    Unsanitized, my decoy repos would have been steered at the LIVE repo. It already happened on 2026-08-06 and
#    left PR #526's branch pointing at a fixture commit.
#
#    Fail-closed on purpose: a sanitizer that cannot be loaded is «could not isolate», never
#    «no need to isolate».
_olivares_git_env="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd)/lib/git-env.sh"
# shellcheck source=/dev/null
. "$_olivares_git_env" || {
	echo "FATAL: cannot source $_olivares_git_env (git-env isolation)" >&2
	exit 2
}
unset _olivares_git_env
LC_ALL=C; export LC_ALL

HERE="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")" && pwd -P)"
GATE="$HERE/check-screenshot-freshness.sh"
# The interposed git shims must execute: they go to the shared executable directory beside the repository
# (scripts/lib/exec-tmpdir.sh), never /tmp (noexec) or a path of one host's layout.
# shellcheck source=lib/exec-tmpdir.sh
. "$HERE/lib/exec-tmpdir.sh"
EXEC_TMP="$(olivares_exec_tmpdir "$(dirname "$(dirname "$HERE")")")" || {
	echo "test-screenshot-freshness: ⛔ COULD NOT CHECK: no executable temporary directory outside the repository (set OLIVARES_EXEC_TMPDIR)" >&2
	exit 2
}
FAILS=0
CASES=0

# Fixed dates: the decoy cannot depend on the clock of whoever runs it.
T_OLD='2026-01-01T00:00:00Z'
T_UI='2026-06-01T00:00:00Z'
T_NEW='2026-07-01T00:00:00Z'

commit_at() { # <date> <message>
    GIT_AUTHOR_DATE="$1" GIT_COMMITTER_DATE="$1" \
        git -c user.email=t@t -c user.name=T commit -q -m "$2" --no-verify
}

decoy() { # prints the root of a new decoy repo
    local d; d="$(mktemp -d)"
    git -C "$d" init -q
    mkdir -p "$d/web/src/features" "$d/docs-site/public/console" "$d/design"
    # 1) OLD screenshots, before the UI moved
    printf 'png' > "$d/docs-site/public/console/screen-light.png"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_OLD" "old screenshots")
    # 2) the UI moves
    printf 'export const X = 1\n' > "$d/web/src/features/x.tsx"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_UI" "the UI changes")
    printf '%s' "$d"
}

# Decoy with a FROZEN PAIR: active `…/2026-06/` + documentation `…/docs/2026-06/` that cites it
# **relatively**, which is how the real tree cites it. A decoy whose consumer cited the path with the
# repo prefix would measure a citation that does not exist in production.
decoy_frozen() {
    local d; d="$(mktemp -d)"
    git -C "$d" init -q
    mkdir -p "$d/web/src/features" "$d/docs-site/src/assets/console/2026-06" \
             "$d/docs-site/src/content/docs/2026-06" "$d/design"
    printf 'png' > "$d/docs-site/src/assets/console/2026-06/screen-light.png"
    printf 'img: ../../../../../assets/console/2026-06/screen-light.png\n' \
        > "$d/docs-site/src/content/docs/2026-06/x.mdx"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_OLD" "frozen pair")
    printf 'export const X = 1\n' > "$d/web/src/features/x.tsx"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_UI" "the UI changes")
    printf '%s' "$d"
}

run_gate() { # <root> -> prints "rc<TAB>output"
    local out rc
    out="$(OLIVARES_CLONE="$1" bash "$GATE" 2>&1)"; rc=$?
    printf '%s\t%s' "$rc" "$out"
}

case_row() { # <name> <expected rc> <root> [text that must appear]
    local r; r="$(run_gate "$3")"
    local rc="${r%%$'\t'*}" out="${r#*$'\t'}"
    if [ "$rc" != "$2" ]; then
        echo "  FAIL $1: rc=$rc, expected $2"; echo "$out" | sed 's/^/        /' | head -4
        CASES=$((CASES+1)); FAILS=$((FAILS+1)); return
    fi
    # ⛔ `case`, NOT `printf … | grep -q`. With `pipefail`, `grep -q` exits as soon as it finds, the
    #    producer dies with SIGPIPE and the PIPE returns 141 **in the success case**. It was caught by
    #    `lint:sigpipe-booleans` on push. The text is already in a variable: the pipe was superfluous.
    if [ -n "${4:-}" ]; then
        case "$out" in
            *"$4"*) : ;;
            *)  echo "  FAIL $1: correct rc but missing “$4”"
                printf '%s\n' "$out" | head -4 | sed 's/^/        /'
                CASES=$((CASES+1)); FAILS=$((FAILS+1)); return ;;
        esac
    fi
    CASES=$((CASES+1)); echo "  ok    $1"
}

# 1) A screenshot older than the UI's last change is a finding.
D="$(decoy)"
case_row "a screenshot older than the UI returns 1 and is named" 1 "$D" "screen-light.png"

# 7) THE CASE THAT WOULD HAVE CAUGHT THE REAL DEFECT: `docs-site/public/console/` has to ENTER the
#    examination. It is asserted on the count of examined files, not on the verdict, because the verdict
#    can come out right by chance while the file is not even looked at.
R="$(run_gate "$D")"
case "${R#*$'\t'}" in
    *"· 1 examined"*)
        CASES=$((CASES+1)); echo "  ok    docs-site/public/console IS inspected (the previous hero-image blind spot)" ;;
    *)  echo "  FAIL docs-site/public/console was not inspected"; CASES=$((CASES+1)); FAILS=$((FAILS+1)) ;;
esac

# ⛔⛔ THE PIN CASES, and they exist because the first version of the registry WAS a list of
#    exceptions. An internal adversarial panel showed it on 2026-08-18 with three lines of free
#    reason —«pending», «see ticket», «TODO»— that silenced the 38 stale screenshots of the real
#    tree and left the gate at rc=0. The registry's header forbade exactly that, in capitals.
#
#    What follows tests the mechanism that replaces it, and **the order matters**: first that the
#    LEGITIMATE still passes (a hardening that breaks what is true gets switched off entirely), and
#    then, one by one, each form of the lie.
D="$(decoy_frozen)"
PIN="$D/design/screenshot-pins.txt"
ACT='docs-site/src/assets/console/2026-06/'
DOC='docs-site/src/content/docs/2026-06'

# 2) The legitimate pair: frozen asset + frozen consumer that USES IT.
printf '%s\tsnapshot-de-version\t%s\tThe 2026-06 doc describes that product.\n' "$ACT" "$DOC" > "$PIN"
case_row "a snapshot with a frozen consumer using it passes" 0 "$D" "1 with declared age"

# 2-bis) …and it is PRINTED. A mechanism that silences public material without saying what it silences
#        becomes the place where things get hidden.
case_row "an honored pin reports its class and anchor" 0 "$D" "· pinned $ACT [snapshot-de-version"

# 3) ⭐ THE PANEL'S ABUSE, TEXTUAL. The line that silenced the whole tree no longer PARSES.
printf 'docs-site/public/console/\tpendiente\n' > "$PIN"
case_row "the panel line (<path><TAB>pending) returns 2" 2 "$D" "is missing fields"

# 3-bis) ⭐ And with the four fields neither: a path without a version marker IS NOT EXPRESSIBLE as a
#        snapshot. It is the leg that closes the hole — the lie is not detected, it cannot be
#        escribir.
printf 'docs-site/public/console/\tsnapshot-de-version\t%s\tpending re-capture\n' "$DOC" > "$PIN"
case_row "a path without a version marker cannot be pinned" 2 "$D" "has no version marker"

# 3-ter) A version that does not match: the asset is from 2026-06 and the declared consumer from 2025-01.
mkdir -p "$D/docs-site/src/content/docs/2025-01"
printf 'nothing\n' > "$D/docs-site/src/content/docs/2025-01/x.mdx"
printf '%s\tsnapshot-de-version\tdocs-site/src/content/docs/2025-01\tconsumer of another version\n' "$ACT" > "$PIN"
case_row "a consumer from ANOTHER version returns 2" 2 "$D" "belongs to '2025-01'"

# 3-quater) The consumer is of the right version but USES none of those images.
printf 'text without images\n' > "$D/docs-site/src/content/docs/2026-06/x.mdx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_OLD" "consumer without images")
printf '%s\tsnapshot-de-version\t%s\tclaims to be its consumer\n' "$ACT" "$DOC" > "$PIN"
case_row "a consumer not using the images returns 2" 2 "$D" "uses no images"
printf 'img: ../../../../../assets/console/2026-06/screen-light.png\n' > "$D/docs-site/src/content/docs/2026-06/x.mdx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_OLD" "consumer restored")

# 3-quinquies) Unknown class: the set is CLOSED. Not knowing what something is does not authorize pinning it.
printf '%s\tpor-ahora\t%s\tan invented class\n' "$ACT" "$DOC" > "$PIN"
case_row "an unknown class returns 2" 2 "$D" "unknown class"

# 3-sexies) ⭐ AND THE SECOND CLASS HAS TO CLOSE THE SAME DOOR, or the hole has only moved:
#           the panel's path declared as dated evidence does not pass either, because its path does not carry
#           the date. BOTH classes reject a path without a timestamp, which is what makes the
#           refutation's line not expressible in either of them.
printf 'docs-site/public/console/\tevidencia-fechada\t2026-06-30\tevidence from that day\n' > "$PIN"
case_row "the panel path also fails as dated evidence" 2 "$D" "does not contain that date"

# 3-sexies-bis) An anchor that is not an ISO date.
printf 'design/seo/30062026/\tevidencia-fechada\tJune 2026\tprose instead of a date\n' > "$PIN"
case_row "a non-ISO-date anchor returns 2" 2 "$D" "must be an ISO date"

# 3-septies) …and the DDMMYYYY form IS recognized (control: the rule is not narrower than the truth).
mkdir -p "$D/design/seo/30062026"
printf 'png' > "$D/design/seo/30062026/screenshot-search.png"
git -C "$D" add -A && (cd "$D" && commit_at "$T_OLD" "seo evidence")
printf '%s\tsnapshot-de-version\t%s\tok\ndesign/seo/30062026/\tevidencia-fechada\t2026-06-30\tIts value is its date.\n' "$ACT" "$DOC" > "$PIN"
case_row "DDMMYYYY date format is recognized" 0 "$D" "2 with declared age"

# 4) A declaration that no longer covers anything rots: 2, not green.
printf '%s\tsnapshot-de-version\t%s\talready re-captured\n' "${ACT}nonexistent/" "$DOC" > "$PIN"
case_row "a declaration covering nothing returns 2" 2 "$D" "covers no screenshots"
rm -rf "$D"

# ⛔ THE DELAY MARGIN. It first replaced a `|| true` and then a COUNT ceiling that was
#    the wrong measure: after refreshing the reel's 8, the remaining 30 all came out at «0 days»
#    —the UI commit lands after the capture, always— so a ceiling by number went back to
#    its maximum with every UI change and went red from mechanics, not from carelessness. What tells
#    the healthy from the rotten is HOW FAR BEHIND a capture is.
#
#    The decoy has the capture 151 days behind (T_OLD to T_UI), so it serves for both
#    directions without manufacturing anything.
D="$(decoy)"
r="$(OLIVARES_CLONE="$D" OLIVARES_SCREENSHOT_MAX_LAG_DAYS=200 bash "$GATE" 2>&1; echo "rc=$?")"
case "$r" in
    *"rc=0"*) CASES=$((CASES+1)); echo "  ok    a screenshot WITHIN tolerance is not a finding" ;;
    *) echo "  FAIL tolerance did not absorb a smaller delay"; CASES=$((CASES+1)); FAILS=$((FAILS+1)) ;;
esac
# …and the direction that DOES have to fire: the same delay against a smaller margin.
r="$(OLIVARES_CLONE="$D" OLIVARES_SCREENSHOT_MAX_LAG_DAYS=100 bash "$GATE" 2>&1; echo "rc=$?")"
case "$r" in
    *"rc=1"*) CASES=$((CASES+1)); echo "  ok    the same delay fails against a smaller tolerance" ;;
    *) echo "  FAIL delay exceeding tolerance did not fail"; CASES=$((CASES+1)); FAILS=$((FAILS+1)) ;;
esac
# …and the report says HOW FAR BEHIND the worst one is, which is the number the decision is made with.
case "$r" in
    *"worst: 151"*) CASES=$((CASES+1)); echo "  ok    the report names the worst delay" ;;
    *) echo "  FAIL report did not quantify the worst delay"; CASES=$((CASES+1)); FAILS=$((FAILS+1))
       printf '%s\n' "$r" | head -3 | sed 's/^/        /' ;;
esac
# …and a tolerance that is not a number is «could not look», never «no margin».
r="$(OLIVARES_CLONE="$D" OLIVARES_SCREENSHOT_MAX_LAG_DAYS=mucho bash "$GATE" 2>&1; echo "rc=$?")"
case "$r" in
    *"rc=2"*) CASES=$((CASES+1)); echo "  ok    nonnumeric tolerance returns 2" ;;
    *) echo "  FAIL nonnumeric tolerance did not return 2"; CASES=$((CASES+1)); FAILS=$((FAILS+1)) ;;
esac
rm -rf "$D"

# 5) A screenshot NEWER than the UI: truly green.
D="$(decoy)"
printf 'new png' > "$D/docs-site/public/console/screen-light.png"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "re-captured")
case_row "a screenshot newer than the UI returns 0" 0 "$D" "0 more than"
rm -rf "$D"

# 6) Zero recognized screenshots: 2. An empty set is not approved.
D="$(mktemp -d)"
git -C "$D" init -q
mkdir -p "$D/web/src/features"
printf 'export const X = 1\n' > "$D/web/src/features/x.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_UI" "UI only")
case_row "zero recognized screenshots returns 2" 2 "$D" "no screenshots found"
rm -rf "$D"

# ── a repository gate: the gate is scoped to the push's DIFF ────────────────────────────────────
#
# ⛔ THE 19 CASES ABOVE TEST NOTHING OF THIS, and saying so matters: their decoys have no
#    `origin/main`, so they fall to the deny-closed and CHARGE the same as before. That they stay green
#    shows I did not break the old path -- not that the new one works. The new path needs
#    a decoy WITH a trunk, and that is why this block exists.
decoy_with_trunk() { # prints the root; leaves origin/main at the UI commit
    local d; d="$(mktemp -d)"
    git -C "$d" init -q
    mkdir -p "$d/web/src/features" "$d/docs-site/public/console" "$d/design" "$d/scripts"
    printf 'png' > "$d/docs-site/public/console/screen-light.png"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_OLD" "old screenshots")
    printf 'export const X = 1\n' > "$d/web/src/features/x.tsx"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_UI" "the UI changes")
    # The trunk stays HERE: what comes after is «what the push adds».
    git -C "$d" update-ref refs/remotes/origin/main HEAD
    printf '%s' "$d"
}

# (20) FIRING direction: the push moves the UI that dates the screenshots ⇒ it charges.
D="$(decoy_with_trunk)"
printf 'export const Y = 2\n' > "$D/web/src/features/y.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "the push touches the UI")
case_row "(GAT-35) a push changing the UI checks screenshot age" 1 "$D" "screen-light.png"
rm -rf "$D"

# (21) NON-firing direction, which is the half this exists for: the push touches no
#      screenshot, no UI, nothing that references it ⇒ it reports and does NOT kill.
D="$(decoy_with_trunk)"
printf '#!/bin/sh\necho ajeno\n' > "$D/scripts/ajeno.sh"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "unrelated push")
case_row "(GAT-35) an unrelated push skips age enforcement and reports that" 0 "$D" "changes none of them"
rm -rf "$D"

# (22) The third way to charge: the push touches a file that REFERENCES the screenshot. Without this
#      case, «unrelated» would be confused with «does not touch the UI» and a doc that shows a stale image
#      would slip by.
D="$(decoy_with_trunk)"
printf 'See docs-site/public/console/screen-light.png\n' > "$D/docs-site/guia.md"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "a doc that references it")
case_row "(GAT-35) a push referencing a screenshot checks its age" 1 "$D" "screen-light.png"
rm -rf "$D"

# (23) THE EDGE THAT PROTECTS `main`: HEAD == origin/main ⇒ the range is EMPTY. Reading it as «touches
#      nothing» would switch the gate off right on the trunk. Empty = could not scope = it charges.
D="$(decoy_with_trunk)"
case_row "(GAT-35) an empty range ENFORCES age checks" 1 "$D" "screen-light.png"
rm -rf "$D"

# (24)(25) THE FALLBACK PATH, MEASURED — the P contrast asked for it and was right: the four
#          cases above test the routes that RESOLVE the range; none asserted that the
#          deny-closed cuts. A fallback path that is never seen cutting is a branch of code
#          that nobody has ever run, and those rot in silence.
#
#          There are TWO and not one because the range can fail to resolve for two different reasons and
#          whoever fixes one must see the other stay covered: the trunk does not exist, or it exists and does not
#          share history with HEAD.
D="$(decoy_with_trunk)"
git -C "$D" update-ref -d refs/remotes/origin/main
printf '#!/bin/sh\necho ajeno\n' > "$D/scripts/ajeno.sh"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "unrelated push, but no trunk")
case_row "(GAT-35) without a base branch, age checks remain enforced" 1 "$D" "screen-light.png"
rm -rf "$D"

# Unrelated histories: the trunk EXISTS and `merge-base` returns nothing. Without this case, someone
# who changed the trunk check to a bare `rev-parse` would believe they were covered.
#
# ⛔ The orphan trunk is manufactured with `commit-tree`, WITHOUT touching the working tree. The first
#    version did `checkout --orphan` and the case came out green for the wrong reason: that
#    checkout re-commits the capture with TODAY's date, so it stopped being old and the gate had
#    nothing to judge. A case that passes because its subject disappeared proves nothing.
D="$(decoy_with_trunk)"
printf '#!/bin/sh\necho ajeno\n' > "$D/scripts/ajeno.sh"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "unrelated push")
EMPTY_TREE="$(git -C "$D" hash-object -t tree /dev/null)"
NO_PARENT="$(GIT_AUTHOR_DATE="$T_UI" GIT_COMMITTER_DATE="$T_UI" \
    git -C "$D" -c user.email=t@t -c user.name=T commit-tree "$EMPTY_TREE" -m "trunk without kinship")"
git -C "$D" update-ref refs/remotes/origin/main "$NO_PARENT"
case_row "(GAT-35) without a merge-base, age checks remain enforced" 1 "$D" "screen-light.png"
rm -rf "$D"

# ── a repository gate: age is measured against THE SOURCE IT DEPICTS ──────────────────────────────
#
# ⛔ THE CASES ABOVE DO NOT TEST THIS. Their decoys have no component whose name matches
#    the capture, so they fall to the deny-closed and are measured against `UI_TS` the same as before. That
#    they stay green says I did not break the old path — the new one needs decoys that RESOLVE.
decoy_with_source() { # prints the root; the capture depicts `screen-view.tsx` and both are old
    local d; d="$(mktemp -d)"
    git -C "$d" init -q
    mkdir -p "$d/web/src/features/screen" "$d/web/src/features/other" \
             "$d/web/src/components/ui" "$d/docs-site/public/console" "$d/design"
    printf "import { Boton } from '@/components/ui/boton'\nexport const V = 1\n" \
        > "$d/web/src/features/screen/screen-view.tsx"
    printf 'export const Boton = 1\n' > "$d/web/src/components/ui/boton.tsx"
    printf 'png' > "$d/docs-site/public/console/screen-light.png"
    git -C "$d" add -A && (cd "$d" && commit_at "$T_OLD" "the view, its button and its screenshot")
    printf '%s\n' "$d"
}

# (26) a repository gate's purpose: another screen changes without aging this capture.
# A global UI_TS falsely rejects it, the false positive that previously blocked pushes.
D="$(decoy_with_source)"
printf 'export const O = 2\n' > "$D/web/src/features/other/other-view.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "ANOTHER screen moves")
case_row "(GAT-36) changes to another screen do NOT age an accurate screenshot" 0 "$D" "from source imports"
rm -rf "$D"

# (27) And the opposite, or the gate would be good for nothing: its OWN source moves ⇒ red.
D="$(decoy_with_source)"
printf "import { Boton } from '@/components/ui/boton'\nexport const V = 2\n" \
    > "$D/web/src/features/screen/screen-view.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "ITS view moves")
case_row "(GAT-36) changes to its own source age the screenshot" 1 "$D" "screen-light.png"
rm -rf "$D"

# (28) Symmetric blind spot measured by: components/ui/ is outside UI_TS,
# so a button restyle could change every capture unnoticed. Deriving the clock through
# imports reaches shared components through their actual consumers.
D="$(decoy_with_source)"
printf 'export const Boton = 2 // restyle\n' > "$D/web/src/components/ui/boton.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "restyle of the SHARED button")
case_row "(GAT-36) restyling an imported ui/ component ages the screenshot" 1 "$D" "screen-light.png"
rm -rf "$D"

# (29) DENY-CLOSED: a capture that does not resolve a source is measured against UI_TS, as always. The P
#      contrast asked for it: a fallback path that is never seen running is dead code.
D="$(decoy)"   # its capture is called screen-light.png and there is NO screen.tsx: it does not resolve
case_row "(GAT-36) unresolved source falls back to UI_TS and enforces age checks" 1 "$D" "from UI_TS"
rm -rf "$D"

# (30-31) Keep the mutant that exposed the defect as a permanent regression test.
# Codex sol max restored the global clock on 2026-08-30 and saw cases 26 and 28 fail.
# Cases 26-29 prove current behavior; this mutant ensures reverting source derivation
# cannot silently pass. Preserve the clock function but remove its body after its
# initial RELOJ="$UI_TS" assignment: this recreates the pre-a repository gate gate while still
# running the full checker.
global_clock_mutant() { # prints the path of a gate with the per-SOURCE clock annulled
    local m; m="$(mktemp)" # mktemp-keep: m returned to the caller as MUT, which the caller removes
    sed 's@^    fuentes_de_captura "$1" || return 0$@    return 0  # GLOBAL-CLOCK-MUTANT@' \
        "$GATE" > "$m"
    printf '%s\n' "$m"
}

mutant_case() { # <name> <expected rc WITH the mutant> <root> <mutated gate> <text that must appear>
    local out rc
    out="$(OLIVARES_CLONE="$3" bash "$4" 2>&1)"; rc=$?
    if [ "$rc" != "$2" ]; then
        echo "  FAIL $1: mutant SURVIVED — rc=$rc, expected $2"
        printf '%s\n' "$out" | head -4 | sed 's/^/        /'
        CASES=$((CASES+1)); FAILS=$((FAILS+1)); return
    fi
    case "$out" in
        *"$5"*) : ;;
        *)  echo "  FAIL $1: correct rc but mutant did not report “$5”"
            printf '%s\n' "$out" | head -4 | sed 's/^/        /'
            CASES=$((CASES+1)); FAILS=$((FAILS+1)); return ;;
    esac
    CASES=$((CASES+1)); echo "  ok    $1"
}

MUT="$(global_clock_mutant)"

# ⛔ POSITIVE CONTROL THAT THE MUTANT WAS APPLIED, and it goes BEFORE using it. Without it, a `sed` that
#    matches nothing produces an IDENTICAL copy of the gate: the two cases below would come out green and the
#    battery would be vouching for a mutation that never happened. It is «could not look», and it exits 2.
MUT_MARKS="$(grep -c 'GLOBAL-CLOCK-MUTANT' "$MUT" || true)"
if [ "$MUT_MARKS" != "1" ]; then
    echo "test-screenshot-freshness: ⛔ COULD NOT CHECK: the clock mutation was not" >&2
    echo "        applied ($MUT_MARKS markers, expected 1). If the check changed format, update the sed anchor." >&2
    rm -f "$MUT"; exit 2
fi
if ! bash -n "$MUT" 2>/dev/null; then
    echo "test-screenshot-freshness: ⛔ COULD NOT CHECK: the mutant is not syntactically" >&2
    echo "        valid, so its failure would measure sed instead of the check." >&2
    rm -f "$MUT"; exit 2
fi

# (30) Restoring the global clock restores the false positive: changing another screen
# ages an accurate capture, the exact failure that blocked pushes.
D="$(decoy_with_source)"
printf 'export const O = 2\n' > "$D/web/src/features/other/other-view.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "ANOTHER screen moves")
mutant_case "(GAT-36) global clock restores the false positive from case 26" 1 "$D" "$MUT" "screen-light.png"
rm -rf "$D"

# (31) And the symmetric FALSE NEGATIVE comes back: `components/ui/` is not in `UI_TS`, so the
#      restyle of the shared button stops being seen. The gate keeps quiet about a capture that already lies.
D="$(decoy_with_source)"
printf 'export const Boton = 2 // restyle\n' > "$D/web/src/components/ui/boton.tsx"
git -C "$D" add -A && (cd "$D" && commit_at "$T_NEW" "restyle of the SHARED button")
mutant_case "(GAT-36) global clock misses the restyle from case 28" 0 "$D" "$MUT" "0 more than"
rm -rf "$D"
rm -f "$MUT"

# ⛔⛔ (32) THE CASE THAT FORBIDS THE BATCH — before, this lived ONLY in prose, and prose prevents nothing.
#
# This gate's ceiling is ~594 calls to `git log` at ~226 ms. The obvious optimization is ONE
# pass `git log --format=%ct --name-only` building the whole map: 359 ms, 370× cheaper.
# **And it gives different verdicts.** Against 40 real files of the tree it disagreed on 3 of 40 (whole
# repo) and on 1 of 40 (scoped to `web/src`).
#
# The mechanism, which is what this case FREEZES: `git log -1 -- <path>` can return a
# MERGE commit, and `--name-only` **prints no files for a merge**, so the batch can never
# see it. An odd merge is not needed: one that RESOLVES the file —content different from both its
# parents—, which is what happens when resolving a conflict, is enough. The live case that exposed it was
# `web/src/components/data/data-table.tsx` → `86a4a8f69`, two parents, 2.3 h apart.
#
# If anyone brings in the batch, this case goes red. That is its whole reason for being.
D="$(mktemp -d)"
git -C "$D" init -q -b main
printf 'v1\n' > "$D/f.txt"; git -C "$D" add f.txt
(cd "$D" && commit_at "$T_OLD" "base")
git -C "$D" checkout -q -b side
printf 'side\n' > "$D/f.txt"; git -C "$D" add f.txt
(cd "$D" && commit_at "$T_OLD" "the side touches f.txt")
git -C "$D" checkout -q main
printf 'main\n' > "$D/f.txt"; git -C "$D" add f.txt
(cd "$D" && commit_at "$T_OLD" "main touches f.txt")
# The merge conflicts on f.txt by design (rc 1, MERGE_HEAD left for the resolving commit below). It
# carries the fixture's identity like commit_at: without one, as on a build host with no git identity,
# `git merge` refuses before merging (rc 128, «Committer identity unknown») and no merge is ever made.
git -C "$D" -c user.email=t@t -c user.name=T merge --no-ff side -m merge >/dev/null 2>&1 || true
printf 'resuelto\n' > "$D/f.txt"; git -C "$D" add f.txt
(cd "$D" && commit_at "$T_NEW" "merge that RESOLVES f.txt")

_padres="$(git -C "$D" log -1 --format=%p -- f.txt | wc -w)"
_suelta="$(git -C "$D" log -1 --format=%ct -- f.txt)"
_lote="$(git -C "$D" log --format='C%ct' --name-only |
    awk '/^C/{ts=substr($0,2);next} $0=="f.txt" && !v {print ts; v=1}')"

CASES=$((CASES + 1))
if [ "$_padres" -ne 2 ]; then
    echo "  FAIL (batch) fixture produced no MERGE: $_padres parent(s). Without a merge this case measures nothing."
    FAILS=$((FAILS + 1))
elif [ "$_suelta" = "$_lote" ]; then
    echo "  FAIL (batch) batch pass matched the individual call ($_suelta)."
    echo "        If Git changed and no longer misses merges, batch rejection must be RE-MEASURED"
    echo "        against the actual tree before adoption — matching this fixture alone is insufficient."
    FAILS=$((FAILS + 1))
else
    echo "  ok    (batch) --name-only misses the merge: individual=$_suelta batch=$_lote — batching is NOT equivalent"
fi
rm -rf "$D"

# ⛔⛔ (33-34) HEAD REALLY MOVES, AND EACH CASE VOUCHES FOR A DIFFERENT EXTREME.
#
# History of these two, because it explains their shape. First they were ONE case that mutated the FINAL read
# of the subject to an impossible literal: it vouched for the COMPARATOR and not the interval. Then they were two that
# moved a real HEAD, but the «late» one fired with the GENERIC pattern `log -1 --format=%ct`, which
# matches FIRST in the `UI_TS` calculation — so both measured the same early extreme and the
# late one did not exist. The contrast caught it, twice in a row.
#
# So now each case declares WHERE it has to fire and the assertion CHECKS it: the shim leaves
# the command line that triggered it in `$OLV_TRACE`, and the case demands that the trace contain its own.
# A witness that does not prove where it fired cannot be called «late».
move_head_at() { # <pattern> -> prints the directory of the interposed git
    local pat="$1" d
    # ⛔ OUTSIDE `/tmp`, WHICH IS NOEXEC. A shim there does not execute and the case would come out green for never
    #    having run — the most expensive zero there is. It is checked, not assumed.
    d="$(mktemp -d "$EXEC_TMP/shim.XXXXXX")" || return 1
    # ⛔ `case`, NOT `printf … | grep -q`. With `pipefail`, `grep -q` exits at the first match, the
    #    producer dies with SIGPIPE and the pipe returns 141 IN THE SUCCESS CASE. It is on record in
    #    this same tree, `lint:sigpipe-booleans` enforces it — and I still wrote it here, in the
    #    file that documents the trap two functions further up.
    cat > "$d/git" <<SHIM
#!/usr/bin/env bash
if [ ! -e "\$OLV_MOVED" ]; then
    case " \$* " in
    *'$pat'*)
        : > "\$OLV_MOVED"
        printf '%s\n' "\$*" > "\$OLV_TRACE"
        printf 'x\n' >> "\$OLV_REPO/moves.txt"
        /usr/bin/git -C "\$OLV_REPO" add moves.txt >/dev/null 2>&1
        /usr/bin/git -C "\$OLV_REPO" -c user.name=t -c user.email=t@t commit -qm 'another change pushes' >/dev/null 2>&1
        ;;
    esac
fi
exec /usr/bin/git "\$@"
SHIM
    chmod +x "$d/git"
    [ -x "$d/git" ] && "$d/git" --version >/dev/null 2>&1 || { rm -rf "$d"; return 1; }
    printf '%s\n' "$d"
}

head_moved_case() { # <name> <pattern> <what the TRACE must contain>
    local name="$1" pat="$2" expect_text="$3" d shim before after out rc trace
    d="$(decoy)"
    before="$(git -C "$d" rev-parse HEAD)"
    if ! shim="$(move_head_at "$pat")"; then
        echo "test-screenshot-freshness: ⛔ COULD NOT CHECK: could not create a Git shim" >&2
        echo "        EXECUTABLE under $EXEC_TMP (noexec?)." >&2
        rm -rf "$d"; exit 2
    fi
    out="$(OLV_REPO="$d" OLV_MOVED="$shim/done" OLV_TRACE="$shim/trace" PATH="$shim:$PATH" \
           OLIVARES_CLONE="$d" bash "$GATE" 2>&1)"; rc=$?
    after="$(git -C "$d" rev-parse HEAD)"
    trace="$(cat "$shim/trace" 2>/dev/null || true)"
    CASES=$((CASES + 1))
    if [ "$before" = "$after" ]; then
        echo "  FAIL $name: HEAD did NOT move (${before:0:9}); the case measured nothing."
        echo "        If the check stopped invoking “$pat”, update the trigger anchor."
        FAILS=$((FAILS + 1)); rm -rf "$d" "$shim"; return
    fi
    case "$trace" in
    *"$expect_text"*) : ;;
    *)  echo "  FAIL $name: triggered at the WRONG location — trace does not contain “$expect_text”."
        echo "        trace: ${trace:-(empty)}"
        echo "        A probe that does not prove WHERE it triggered cannot verify the claimed endpoint."
        FAILS=$((FAILS + 1)); rm -rf "$d" "$shim"; return ;;
    esac
    if [ "$rc" != "2" ]; then
        echo "  FAIL $name: HEAD ${before:0:9} -> ${after:0:9} and check returned $rc, expected 2."
        printf '%s\n' "$out" | head -3 | sed 's/^/        /'
        FAILS=$((FAILS + 1)); rm -rf "$d" "$shim"; return
    fi
    case "$out" in
    *"the tree changed during measurement"*)
        echo "  ok    $name: HEAD ${before:0:9} -> ${after:0:9}, triggered at “$expect_text”, rc 2 and names it" ;;
    *)  echo "  FAIL $name: correct rc 2 for another reason — did not report “the tree changed”."
        printf '%s\n' "$out" | head -3 | sed 's/^/        /'
        FAILS=$((FAILS + 1)) ;;
    esac
    rm -rf "$d" "$shim"
}

# (33) EARLY EXTREME: when enumerating the captures (`git ls-files`), which happens AFTER fixing the
#      subject and BEFORE where the bad version fixed it. It is where the contrast moved the real HEAD and
#      the gate published a green. It vouches for the ANCHORING.
head_moved_case "(subject) HEAD moving while screenshots are enumerated returns 2" 'ls-files' 'ls-files'

# (34) LATE EXTREME: measuring the age of ONE specific CAPTURE, already inside the main loop — that
#      is, AFTER even where the bad version fixed the subject. It vouches for the final RE-READ.
#      The trigger is tied to the PNG's name on purpose: the generic pattern `log -1 --format=%ct`
#      matches earlier in `UI_TS` and turned this case into a duplicate of 33 without anyone noticing.
head_moved_case "(subject) HEAD moving while screenshot age is measured returns 2" 'screen-light.png' 'screen-light.png'

if [ "$FAILS" -gt 0 ]; then
    echo "test-screenshot-freshness: $FAILS failed case(s)" >&2
    exit 1
fi
# ⛔ THE COUNT IS NOT WRITTEN BY HAND. It said «7 cases» while 15 ran: a number in prose
#    ages in silence, and a battery that says how many cases it has without counting them is the same
#    class of probe that this gate exists not to be.
#
#    And it carries a FLOOR: if someone deletes cases, the battery goes red instead of congratulating itself on fewer.
FLOOR=34
if [ "$CASES" -lt "$FLOOR" ]; then
    echo "test-screenshot-freshness: ⛔ COULD NOT CHECK: $CASES cases ran; minimum is $FLOOR." >&2
    echo "                                       If the test suite intentionally shrinks, lower the minimum IN THE SAME commit." >&2
    exit 2
fi
echo "test-screenshot-freshness: OK — $CASES cases"
