#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-public-counts.sh — the numeric-truth gate for every public surface.
#
# The counts the product states about itself (modules, integrations, framework catalogs,
# deny-closed enforcement points) are DERIVED HERE from the same sources as
# the full source tree's state script, and every public surface that states one is checked against the
# derived value — as a digit with its localized noun (emphasis markers and CJK counters
# normalized first), as a spelled-out English/Spanish number word, or as a hedge
# ("more than / about / über / 以上 / 超过 / около…", all forbidden: the counts are exact).
#
# The checks are POSITIVE CONTRACTS, not just forbidden-pattern sweeps: required files
# must exist and be non-empty, required claims must be present, the sidebar translation
# set must equal the locale roster, and the reel's rendered masters must match a
# content-hash manifest written by the render pipeline itself
# (an internal design note (not shipped)) — git timestamps are not trusted
# (shallow clones and dirty trees defeat them).
#
# The derivations, in the script, so a number's provenance is code:
#   modules       = unique selectable module packages in core/modulespec/modules.json
#   selectable_modules = selectable namespaces in that spec (CLI/console catalog)
#   integrations  = production Go capability dirs, excluding libraries and the conformance matrix
#   catalogs      = private compliance.catalog.json in an assembled Business tree;
#                   unavailable in Community, never measured as zero
#   enforcement   = deny-closed PEP seams whose PROOF is intact, per the (seam, proof)
#                   census in scripts/enforcement-seams.tsv — not seam files present,
#                   which is what this counted until 2026-08-05 and which a fail-OPEN
#                   seam satisfied just as well
#
# Exemptions are explicit, never silent: the frozen docs-site 2026-06 snapshot, dated
# ADRs, and a VERSIONED allowlist of historical-quote lines (path + literal); the
# `counts-gate: historical-quote` token outside that allowlist FAILS the gate.
# The retired launch reel has a versioned frozen-census policy in its README;
# its publication ban and render-manifest integrity remain mandatory.
#
# The curated public export drops design/, docs/launch/ and sessions/ on purpose
# (the export curation script): those sections print SKIP when their root is absent. In
# the full source tree a missing file inside a present root is a FAILURE, never a skip.
#
# Version strings (v26.6.0 vs v26.7.0) are deliberately NOT checked yet: that
# contradiction is an explicit pending owner decision; the single-source version check
# lands with the export-integrity workstream once decided.
#
# Usage: check-public-counts.sh [--selftest | --counts-only]
#   --counts-only runs the count body and skips the three delegated Go legs (SKIP lines name
#   them). The body is plain python3 and needs no Go toolchain; the legs do. The dev pull-request
#   check runs this form, and mainline-ci plus enterprise compliance:catalog:check run the full script.
#   --selftest runs the red-fixture battery (every trap this gate exists to catch must
#   FAIL on a fixture) and exits without scanning the tree.
set -eu
cd "$(dirname "$0")/.."

CPC_SELFTEST=0
[ "${1:-}" = "--selftest" ] && CPC_SELFTEST=1
CPC_COUNTS_ONLY=0
[ "${1:-}" = "--counts-only" ] && CPC_COUNTS_ONLY=1
export CPC_SELFTEST

# ── delegated-leg verdicts: collected, never a detour ───────────────────────────
#
# The three delegated legs below used to exit the gate the moment one of them failed, so a
# stale config-env reference or a toolchain the host lacks silenced EVERY count finding
# that came after them — measured on main 2026-10-08: rc 1 at the config-env leg with zero
# count findings, while the count body alone held 338. Each leg's verdict is now recorded
# and the count body always runs; the combined exit keeps this repo's 1-vs-2 contract
# (test-public-counts-verdicts.sh): a false public claim (1) outranks a leg that could not
# look (2), because both verdicts are printed and "the figure lies" is the one a triager
# can act on without fixing a checkout first. One asymmetry is deliberate: when the count
# body itself could not look (its own blind() exits 2 — census or contract unreadable),
# that 2 propagates even past a leg's recorded drift, because with no derivation there is
# no "figure lies" to rank first.
cpc_leg_drift=0
cpc_leg_blind=0
cpc_leg_note() { # <rc> <drift-message> <blind-message>
	if [ "$1" = "2" ]; then
		echo "$3" >&2
		cpc_leg_blind=1
	elif [ "$1" = "1" ]; then
		echo "$2" >&2
		cpc_leg_drift=1
	else
		# An abnormal death (noexec, missing interpreter, a signal) is not drift: nothing
		# was compared, so prescribing --write would be a remedy for a comparison that
		# never ran. Record inability to compare (2), just like a blind delegate.
		echo "FAIL check-public-counts: CANNOT LOOK — a delegated leg died abnormally (exit $1); no comparison ran, so no regeneration is prescribed. The counts below were still checked." >&2
		cpc_leg_blind=1
	fi
}

# ── the OLIVARES_* configuration reference, delegated (C09-02) ──────────────────
#
# WHY IT HANGS HERE. This script calls itself "the numeric-truth gate for every public
# surface", and the configuration reference is one: measured 2026-08-16, it stated 7 of
# the 311 OLIVARES_* names the non-test Go sources declare. That count is not derived
# here because it is not a count — it is a ROSTER, enumerated from the code by
# scripts/config-env-docs and rendered into the page, so the gate is a regeneration
# check rather than a digit comparison. It is invoked from HERE, and not hung off the
# `lint` aggregate, for exactly the reason lint:docs-honesty records at Taskfile.yml:
# `task lint:public-counts` is what .githooks/pre-push:619 and mainline-ci.yml:517
# actually call, one by one; a check on the aggregate would never run.
#
# It costs 0.95s (check) / 0.28s (self-test), measured 2026-08-16 in the dev container.
#
# TMPDIR IS SET HERE AND NOT LEFT TO THE CALLER, same as lint:error-mappers does for
# its sibling: the gate builds a small Go helper and then EXECUTES it, and /tmp is
# tmpfs+noexec in the dev container — a build under the default TMPDIR dies at exit 126
# with "permission denied" on a file whose exec bit is set, and the wrapper reports it
# as CANNOT LOOK. .config-env-docs-tmp/ is gitignored beside its siblings.
#
# NOTE FOR THE INTEGRATOR: this belongs in a `lint:config-env-docs` task of its
# own; it lives here because was told not to touch Taskfile.yml. Promoting it is a
# six-line Taskfile block plus deleting this delegation — the gate itself does not
# change.
if [ "$CPC_COUNTS_ONLY" = 1 ]; then
	echo "SKIP check-config-env-docs: --counts-only (this leg runs in public-counts-go-legs, mainline-ci and enterprise)"
elif [ -x scripts/check-config-env-docs.sh ] || [ -f scripts/check-config-env-docs.sh ]; then
	cpc_env_arg=""
	[ "$CPC_SELFTEST" = "1" ] && cpc_env_arg="--self-test"
	TMPDIR="$PWD/.config-env-docs-tmp" bash scripts/check-config-env-docs.sh $cpc_env_arg || {
		cpc_env_rc=$?
		# The delegate keeps drift (1) and CANNOT LOOK (2) apart; prescribing --write on a
		# 2 publishes a page built from an enumeration that was never made (see the sibling
		# leg's note for the measured cost of flattening them).
		cpc_leg_note "$cpc_env_rc" \
			"FAIL check-public-counts: the generated OLIVARES_* configuration reference is out of date (exit $cpc_env_rc). Regenerate with: bash scripts/check-config-env-docs.sh --write" \
			"FAIL check-public-counts: CANNOT LOOK — the OLIVARES_* configuration reference was not checked against the code (exit 2; the cause is named above when the delegate printed one). Do NOT regenerate with --write."
	}
else
	# Fail closed, in the shape check-migrations.sh uses: the delegation's own absence
	# is "I could not look", never "nothing to report".
	echo "FAIL check-public-counts: CANNOT LOOK — scripts/check-config-env-docs.sh is missing, so the" >&2
	echo "  OLIVARES_* configuration reference was not checked against the code at all." >&2
	cpc_leg_blind=1
fi

# ── the generated CLI reference, delegated (C09-03) ────────────────────────────
#
# WHY IT HANGS HERE, for the same reason as its sibling above: `task lint:public-counts`
# is what .githooks/pre-push:619 and mainline-ci.yml:517 actually call, one by one, and a
# check hung off the `lint` aggregate would never run at all.
#
# WHAT IT COSTS, and why that is affordable in the fast path. The command tree only
# exists at RUNTIME, so the gate walks it with `go test -run TestCLIRefDump
# ./cmd/olivares`. That looks expensive and is not: `task vet` runs at pre-push:397 and
# COMPILES THE TEST FILES of every workspace module, so by the time this runs the test
# binary is a cache hit. Measured 2026-08-16 in the dev container: 2.8s warm, of which
# ~2.6s is the walk and the rest the gate's own build.
#
# TMPDIR IS SET HERE AND NOT LEFT TO THE CALLER, same as the delegation above: the gate
# builds a Go helper and then EXECUTES it, and /tmp is tmpfs+noexec in the dev container
# — a build under the default TMPDIR dies at exit 126 with "permission denied" on a file
# whose exec bit is set. .cli-ref-docs-tmp/ is gitignored beside its siblings.
#
# NOTE FOR THE INTEGRATOR: this belongs in a `lint:cli-ref-docs` task of its own; it
# lives here because was told not to touch Taskfile.yml. Promoting it is a six-line
# Taskfile block plus deleting this delegation — the gate itself does not change:
#
#   lint:cli-ref-docs:
#     desc: Fail when the generated CLI reference and the olivares command tree disagree.
#     cmds:
#       - bash scripts/check-cli-ref-docs.sh --self-test
#       - bash scripts/check-cli-ref-docs.sh
#
# ...called one by one from .githooks/pre-push and .github/workflows/mainline-ci.yml,
# never from an aggregate.
if [ "$CPC_COUNTS_ONLY" = 1 ]; then
	echo "SKIP check-cli-ref-docs: --counts-only (the Go legs run in mainline-ci and enterprise)"
elif [ -x scripts/check-cli-ref-docs.sh ] || [ -f scripts/check-cli-ref-docs.sh ]; then
	cpc_cli_arg=""
	[ "$CPC_SELFTEST" = "1" ] && cpc_cli_arg="--self-test"
	TMPDIR="$PWD/.cli-ref-docs-tmp" bash scripts/check-cli-ref-docs.sh $cpc_cli_arg || {
		cpc_cli_rc=$?
		# The delegate keeps drift (1) and CANNOT LOOK (2) apart on purpose, so this
		# must not flatten them back. Measured 2026-08-16 with the walk forced to bail:
		# the delegate said CANNOT LOOK and this line still reported "out of date" and
		# prescribed --write — a false diagnosis with a harmful remedy, because
		# regenerating would write the page from an enumeration that was never made.
		cpc_leg_note "$cpc_cli_rc" \
			"FAIL check-public-counts: the generated CLI reference is out of date with the binary (exit $cpc_cli_rc). Regenerate with: bash scripts/check-cli-ref-docs.sh --write" \
			"FAIL check-public-counts: CANNOT LOOK — the CLI reference was not checked against the command tree at all (exit 2; the cause is named above when the delegate printed one). Fix what stopped the walk. Do NOT regenerate: --write would publish a page built from an enumeration this gate could not make."
	}
else
	echo "FAIL check-public-counts: CANNOT LOOK — scripts/check-cli-ref-docs.sh is missing, so the" >&2
	echo "  CLI reference was not checked against the command tree at all." >&2
	cpc_leg_blind=1
fi

# ── the published OpenAPI operation descriptions, delegated (C09-04) ───────────
#
# WHY IT HANGS HERE, the same reason as its two siblings above: `task lint:public-counts`
# is what .githooks/pre-push:619 and mainline-ci.yml:517 actually call, one by one, and a
# check hung off the `lint` aggregate would never run at all.
#
# WHAT IT CHECKS. web/openapi/openapi.json publishes 71 operations and
# web/openapi/openapi.beta.json publishes 686; on 2026-08-16 not one of the 757 carried a
# description. This is a ROSTER, not a count — one description per published operation,
# read from the doc comment of the handler the module registered (go/parser) or, where
# the code cannot describe it, from scripts/openapi-op-catalog.tsv — so the gate is a
# regeneration check rather than a digit comparison, exactly like the delegation above.
#
# WHAT IT COSTS, with the conditions it was taken under, because a duration without them
# ages in silence: 0.43s / 0.43s / 0.44s for the check and 0.24s for the self-test, three
# runs each on 2026-08-16 at loadavg 2.2 over 16 cpu in the dev container, with a warm Go
# build cache. It parses the module packages and reads both committed documents; it
# neither builds the binary nor starts a server. Re-measure before citing it.
#
# TMPDIR IS SET HERE AND NOT LEFT TO THE CALLER, same as its siblings: the gate builds a
# Go helper and then EXECUTES it, and /tmp is tmpfs+noexec in the dev container — a build
# under the default TMPDIR dies at exit 126 with "permission denied" on a file whose exec
# bit is set. .openapi-op-descriptions-tmp/ is gitignored beside its siblings.
#
# NOTE FOR THE INTEGRATOR: this belongs in a `lint:openapi-op-descriptions` task of
# its own; it lives here because was told not to touch Taskfile.yml. Promoting it is
# a six-line Taskfile block plus deleting this delegation — the gate does not change:
#
#   lint:openapi-op-descriptions:
#     desc: Fail when a published OpenAPI operation has no description, or one the code does not compose.
#     cmds:
#       - bash scripts/check-openapi-op-descriptions.sh --self-test
#       - bash scripts/check-openapi-op-descriptions.sh
#
# ...called one by one from .githooks/pre-push and .github/workflows/mainline-ci.yml,
# never from an aggregate.
if [ "$CPC_COUNTS_ONLY" = 1 ]; then
	echo "SKIP check-openapi-op-descriptions: --counts-only (this leg runs in public-counts-go-legs, mainline-ci and enterprise)"
elif [ -x scripts/check-openapi-op-descriptions.sh ] || [ -f scripts/check-openapi-op-descriptions.sh ]; then
	cpc_oad_arg=""
	[ "$CPC_SELFTEST" = "1" ] && cpc_oad_arg="--self-test"
	TMPDIR="$PWD/.openapi-op-descriptions-tmp" bash scripts/check-openapi-op-descriptions.sh $cpc_oad_arg || {
		cpc_oad_rc=$?
		cpc_leg_note "$cpc_oad_rc" \
			"FAIL check-public-counts: a published OpenAPI operation description is out of date with the code (exit $cpc_oad_rc). Regenerate with: bash scripts/check-openapi-op-descriptions.sh --write && task openapi:dump" \
			"FAIL check-public-counts: CANNOT LOOK — the published OpenAPI operation descriptions were not checked against the code (exit 2; the cause is named above when the delegate printed one). Do NOT regenerate: --write would publish descriptions from an enumeration this gate could not make."
	}
else
	echo "FAIL check-public-counts: CANNOT LOOK — scripts/check-openapi-op-descriptions.sh is missing, so the" >&2
	echo "  published OpenAPI operation descriptions were not checked against the code at all." >&2
	cpc_leg_blind=1
fi

# ── the console, gRPC and upgrade guides: PROMOTED OUT of this gate ─────────────────
#
# This delegated to `scripts/check-guide-docs.sh`, and the note its author left right here asked to
# promote it to a task of its own: *«this belongs in a `lint:guide-docs` task of its own … promoting
# it is a six-line Taskfile block plus deleting this delegation — the gate does not change»*.
# Done, and not for hygiene: **this gate runs in the FAST LANE and the delegate needs the
# TypeScript compiler**, which a freshly created worktree does not have.
#
# Measured on 2026-08-20 in a new worktree of `origin/main`:
#
#     console-dump: CANNOT LOOK — no TypeScript compiler under web/node_modules or node_modules
#     FAIL check-public-counts: CANNOT LOOK … (exit 2)
#
# ⇒ the gate was NOT broken: it was fail-closed and honest, and that is why it **knocked down
#   everybody's push**: it runs without `|| true` under `set -euo pipefail`. It was measured the same
#   day giving THREE verdicts for one SHA (anchored worktree PASSES · new worktree 5/5
#   FAIL · batch worktree 2/8), and the cause is exactly this: its verdict was about the
#   TREE it runs in, not about the code.
#
# The rule already written in this repository placed it: **«the fast path cannot run
# node»**, which is why `lint:format-ratchet` lives in the HEAVY lane. `lint:guide-docs` now goes
# next to it, and `mainline-ci` runs it with the deps it ALREADY installs on purpose for this gate
# (`.github/workflows/mainline-ci.yml`, step `install web deps … needed by lint:public-counts`).
#
# ⛔ Nothing has been weakened: the delegate keeps its `--self-test` (46 cases, 37 red and 9
#   green) and its distinction between drift (1) and COULD NOT LOOK (2). The only thing that changes is WHERE
#   it is asked.

hub_only_missing() { # <path> <reason>
	if [ -f .olivares-public-export ]; then
		printf 'SKIP %s (hub-only: %s)\n' "$1" "$2"
		return 0
	fi
	printf 'FAIL check-public-counts: hub-only input %s is missing from an unstamped hub: %s\n' \
		"$1" "$2" >&2
	return 1
}

CPC_RELEASE_CHECKLIST=""
# export-closure: hub-only docs/launch/RELEASE-CHECKLIST.md — it contains unpublished maintainer approvals, not product documentation.
if [ -f "docs/launch/RELEASE-CHECKLIST.md" ]; then
	CPC_RELEASE_CHECKLIST="docs/launch/RELEASE-CHECKLIST.md"
else
	hub_only_missing "docs/launch/RELEASE-CHECKLIST.md" \
		"maintainer approval decisions are not published" || exit 1
fi

CPC_REVIEW_NOTES=""
# export-closure: hub-only docs/launch/REVIEW-NOTES.md — it contains internal pre-publication findings, not product documentation.
if [ -f "docs/launch/REVIEW-NOTES.md" ]; then
	CPC_REVIEW_NOTES="docs/launch/REVIEW-NOTES.md"
else
	hub_only_missing "docs/launch/REVIEW-NOTES.md" \
		"pre-publication review findings remain internal" || exit 1
fi

CPC_DAY_D_RUNBOOK=""
# export-closure: hub-only docs/launch/RUNBOOK-DAY-D.md — it contains private launch timing and escalation instructions.
if [ -f "docs/launch/RUNBOOK-DAY-D.md" ]; then
	CPC_DAY_D_RUNBOOK="docs/launch/RUNBOOK-DAY-D.md"
else
	hub_only_missing "docs/launch/RUNBOOK-DAY-D.md" \
		"launch timing and escalation steps are maintainer-only" || exit 1
fi

CPC_BLOG_DRAFT=""
# export-closure: hub-only docs/launch/blog-launch-post.md — it is an unpublished editorial draft with maintainer placeholders.
if [ -f "docs/launch/blog-launch-post.md" ]; then
	CPC_BLOG_DRAFT="docs/launch/blog-launch-post.md"
else
	hub_only_missing "docs/launch/blog-launch-post.md" \
		"the announcement is an unpublished editorial draft" || exit 1
fi

CPC_LAUNCH_INDEX=""
# export-closure: hub-only docs/launch/README.md — it indexes the private launch workspace and publication plan.
if [ -f "docs/launch/README.md" ]; then
	CPC_LAUNCH_INDEX="docs/launch/README.md"
else
	hub_only_missing "docs/launch/README.md" \
		"the launch workspace index is internal planning material" || exit 1
fi

CPC_AGENT_STATE=""
# export-closure: hub-only docs/ai-context/STATE.md — it is mutable operational context for agents, not a public product contract.
if [ -f "docs/ai-context/STATE.md" ]; then
	CPC_AGENT_STATE="docs/ai-context/STATE.md"
else
	hub_only_missing "docs/ai-context/STATE.md" \
		"the dated inventory is private agent-operational context" || exit 1
fi

# The waiver allowlist below quotes dated statements from launch documents that the public
# export removes with docs/launch. It only NAMES these paths to match a quotation; nothing reads
# or runs them, and in the published tree the entries never match.
# export-closure: absent-by-design docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md — quoted as history by the waiver allowlist, never read or run.
# export-closure: absent-by-design docs/launch/NOTES-v26.8.0.md — quoted as history by the waiver allowlist, never read or run.
# export-closure: absent-by-design docs/launch/PLAN-COMUNIDADES-v26.8.0.md — quoted as history by the waiver allowlist, never read or run.
# export-closure: absent-by-design docs/launch/POSTS-2026-08-30.md — quoted as history by the waiver allowlist, never read or run.
# export-closure: absent-by-design docs/launch/video-demo-script.md — quoted as history by the waiver allowlist, never read or run.

export CPC_RELEASE_CHECKLIST CPC_REVIEW_NOTES CPC_DAY_D_RUNBOOK
export CPC_BLOG_DRAFT CPC_LAUNCH_INDEX CPC_AGENT_STATE

python3 - <<'PY'
import glob, hashlib, json, os, re, runpy, sys

SELFTEST = os.environ.get("CPC_SELFTEST") == "1"
failures = []
skips = []


def blind(msg):
    """COULD NOT LOOK (C15-P6): exits 2, not 1.

    ⛔ WHY SEPARATE IT, when this file ALREADY said the truth in prose. Its messages carry
       written «an unmeasurable claim is not a passing one» and «a vanished measurement, not a
       zero»: the reasoning was right and the ENCODING was not: `sys.exit("FAIL …")` with a
       string exits with code 1, which in this repository means «a public claim is
       FALSE». A missing census does not make any claim false: it prevents checking them.

       The difference matters where the code is read and not the text: a CI job, a `||` in a
       Taskfile, a person who triages ten red gates. «The public figure lies» sends you to fix
       copy; «could not look» sends you to fix the checkout. Confusing them costs the session of
       whoever reads it.

       2 is still NONZERO: nothing is relaxed. The only thing that changes is that the code says which of
       the two things happened.
    """
    print(msg, file=sys.stderr)
    sys.exit(2)

# The explicit public-export marker (written by the curation pipeline, never tracked in
# the full source tree): a curated-out root's absence is sanctioned ONLY when it is present. In the
# hub, a vanished design/ or docs/launch is a broken checkout, not an export.
PUBLIC_EXPORT = os.path.isfile(".olivares-public-export")

def curated_absence(surface, root, label):
    if PUBLIC_EXPORT:
        skips.append(label)
    else:
        fail(surface, f"{root} is MISSING and this tree carries no public-export marker — a hub input vanished")

def fail(surface, msg):
    failures.append(f"{surface}: {msg}")

def rd(path):
    with open(path, encoding="utf-8") as fh:
        return fh.read()

def norm(line):
    """Strip emphasis/code markers and normalize exotic spaces so `**156** integrations`
    and NBSP-joined CJK counters cannot hide a number from its noun."""
    return (line.replace("**", "").replace("__", "").replace("`", "")
                .replace(" ", " ").replace("　", " "))

# ── the enforcement census: POSTURE, not file existence ─────────────────────────────────
# Until 2026-08-05 this metric was `sum(1 for f in seams if os.path.isfile(f))` over four
# hardcoded paths. That counted THE EXISTENCE OF A FILE, so a seam present but fail-OPEN
# counted exactly like a deny-closed one and the published adjective "deny-closed" rested
# on nothing this gate could see. The audit that replaced it found two of those four paths
# were not the enforcement point at all: modules/inferenceproxy/api.go is the module's
# admin CRUD surface ("This module DECIDES NOTHING about a live request" — its own
# doc.go:13) and connectors/a2a/a2a.go is the read-only Agent-Card SourceConnector.
#
# A seam counts only when the proof named in the census exists AND its assertion is still
# INSIDE that test function's body: a function gutted to a no-op keeps its name and stops
# counting. the full source tree's state script reads the SAME census, so the two counters cannot drift —
# duplicating a weak count in two places is how this defect survived.
ENFORCEMENT_CENSUS = os.environ.get("CPC_ENFORCEMENT_CENSUS") or "scripts/enforcement-seams.tsv"

# The assertion must sit inside a FAILING call. Without this a `t.Log`, a comment or a
# string constant carrying the same words counts as a proof — the census would be back to
# matching text that merely looks like enforcement.
ASSERT_CALL = re.compile(r"\bt\.(?:Fatal|Error)f?\(")

def proven_seams(census=None, root=""):
    census = census or ENFORCEMENT_CENSUS
    def under(p):
        return os.path.join(root, p) if root else p
    if not os.path.isfile(census):
        blind(f"UNVERIFIED check-public-counts: {census} is missing — the public deny-closed "
                 "claim has no census to rest on, and an unmeasurable claim is not a "
                 "passing one")
    n = rows = present_rows = 0
    unpublished = False
    seen = {"seam": set(), "proof": set(), "label": set()}
    for i, raw in enumerate(rd(census).splitlines(), 1):
        if not raw.strip() or raw.lstrip().startswith("#"):
            continue
        parts = raw.split("\t")
        if len(parts) != 5 or not all(p.strip() for p in parts):
            blind(f"UNVERIFIED check-public-counts: {census}:{i} is malformed (want 5 non-empty "
                     f"tab-separated fields, got {len(parts)}) — a census row nobody can read "
                     "must not quietly fail to count")
        rows += 1
        seam, test, func, assertion, label = parts
        # Duplicates would let one seam be counted twice: three real enforcement points
        # could publish "four" by listing one of them again.
        for key, val in (("seam", seam), ("proof", (test, func)), ("label", label)):
            if val in seen[key]:
                sys.exit(f"FAIL check-public-counts: {census}:{i} repeats a {key} already "
                         f"counted ({val!r}) — one enforcement point is one row, or the "
                         "count inflates itself")
            seen[key].add(val)
        # Curated public exports (.olivares-public-export) withhold Engineer's inferencepep;
        # keep checking every shipped enforcement row and report unavailability only when
        # all present rows stay intact and only inferencepep is absent.
        if (not root and PUBLIC_EXPORT
                and seam.startswith("cmd/olivares/internal/inferencepep/")
                and test.startswith("cmd/olivares/internal/inferencepep/")
                and not os.path.isfile(under(seam))
                and not os.path.isfile(under(test))):
            unpublished = True
            continue
        present_rows += 1
        for role, path in (("seam", seam), ("proof", test)):
            if not os.path.isfile(under(path)):
                blind(f"UNVERIFIED check-public-counts: {census}:{i} ({label}): missing "
                      f"{role} file: {path} — the enforcement count cannot be measured")
        # `func ... ^}` bounds the search to that ONE function body: the file merely
        # mentioning the assertion elsewhere is not a proof that this test makes it. The
        # closing brace is REQUIRED — a truncated function has no body to trust.
        body = re.search(func + r".*?^\}", rd(under(test)), re.S | re.M)
        if not body:
            continue
        for line in body.group(0).splitlines():
            if re.search(assertion, line) and ASSERT_CALL.search(line):
                n += 1
                break
    if rows == 0:
        blind(f"UNVERIFIED check-public-counts: {census} has no rows — an empty census is a "
                 "vanished measurement, not a zero")
    if unpublished and n == present_rows:
        return None
    return n

# ── the published API surface: read from the CONTRACT, never transcribed ────────────────
# The reference index states this count TWICE per language and it had drifted to THREE
# values at once (contract 53, EN/ES 24, and five locales 24) with nothing watching. The
# derivation is not new: the full source tree's state script already emits (line 241) `openapi_paths` from this
# exact file. It was derived in one place and gated in NEITHER — which is the whole
# mechanism, because a number nobody compares is a number that only ever drifts.
#
# `web/openapi/openapi.json` is the CORE document, not "the API": the module routes
# (/v1/m/…) live in web/openapi/openapi.beta.json and the pages say so explicitly. Both
# are generated artefacts — Taskfile.yml regenerates them under `git diff --exit-code`,
# and core/api/openapi_router_parity_test.go proves every published operation exists in
# the router — so counting keys here is counting the shipped surface, not a hand list.
OPENAPI_CONTRACT = os.environ.get("CPC_OPENAPI_CONTRACT") or "web/openapi/openapi.json"

def openapi_paths(path=None):
    p = path or OPENAPI_CONTRACT
    if not os.path.isfile(p):
        blind(f"UNVERIFIED check-public-counts: {p} is missing — the published path count has no "
                 "contract to rest on, and an unmeasurable claim is not a passing one")
    try:
        spec = json.loads(rd(p))
    except json.JSONDecodeError as exc:
        blind(f"UNVERIFIED check-public-counts: {p} is not valid JSON ({exc}) — a contract nobody "
                 "can parse must not quietly stop being counted")
    paths = spec.get("paths")
    # Anti-vacuity, the same rule the enforcement census carries: a contract whose paths
    # object vanished or emptied would derive 0, and 0 sits under every floor — the gate
    # would go green over a claim with nothing behind it. An empty measurement is not a zero.
    if not isinstance(paths, dict) or not paths:
        blind(f"UNVERIFIED check-public-counts: {p} declares no paths — an empty contract is a "
                 "vanished measurement, not a count of zero")
    return len(paths)

# ── derivations (mirror the full source tree's state script; keep the two in step) ───────────────────
def derive():
    specs = json.loads(rd("core/modulespec/modules.json"))
    modules = len({spec["package"] for spec in specs if spec["selectable"]})
    try:
        connector_census = runpy.run_path("scripts/lib/connector_census.py")["connector_census"]
        counts = connector_census()
    except (OSError, ValueError) as exc:
        blind(f"UNVERIFIED check-public-counts: cannot measure connector directories: {exc}")
    conn_dirs = sorted(d for d in glob.glob("connectors/*/")
                       if os.path.isdir(d) and d.rstrip("/").split("/")[-1] != "node_modules")
    catalog_count = runpy.run_path("scripts/lib/catalog_count.py")["catalog_count"]
    try:
        catalogs = catalog_count()
    except (OSError, ValueError, KeyError, TypeError) as exc:
        blind(f"UNVERIFIED check-public-counts: cannot measure private compliance catalog: {exc}")
    enforcement = proven_seams()
    census_lib = runpy.run_path("scripts/lib/source_census.py")
    source_census = census_lib["source_census"]
    try:
        roster_path = "cmd/olivares/identity_noenterprise.go"
        roster_seam = rd(roster_path) if os.path.exists(roster_path) else None
        source_kinds, inproc_dirs, all_kinds = source_census(rd("cmd/olivares/sources.go"), roster_seam)
        business_path = "cmd/olivares/sources_business.go"
        business_dirs = census_lib["business_source_dirs"](rd(business_path) if os.path.exists(business_path) else None)
    except (OSError, ValueError) as exc:
        blind(f"UNVERIFIED check-public-counts: cannot measure source wiring: {exc}")
    kinds = len(all_kinds)
    # connector taxonomy (mirrors the ai-state.sh compile-time-assertion greps): the
    # connectors/README.md breakdown states every one of these, so every one is derived.
    plugins = len(glob.glob("connectors/*/cmd/*/main.go"))
    asserts = {"output": re.compile(r"_\s+sdk\.OutputConnector\s*="),
               "roster": re.compile(r"_\s+identitysource\.GraphProvider\s*="),
               "content": re.compile(r"_\s+contentsource\.Source\s*="),
               "content_live": re.compile(r"_\s+contentsource\.LiveSource\s*=")}
    hits = {k: set() for k in asserts}
    for d in conn_dirs:
        top = d.rstrip("/").split("/")[1]
        for root, dirs, files in os.walk(d):
            dirs[:] = [x for x in dirs if x != "node_modules"]
            for f in files:
                if not f.endswith(".go") or f.endswith("_test.go"):
                    continue
                src = rd(os.path.join(root, f))
                for k, pat in asserts.items():
                    if pat.search(src):
                        hits[k].add(top)
    # SOURCE-SCAFFOLD gate (ported from ai-state.sh, which nothing in CI runs): every
    # sdk.SourceConnector must have an activation path — an inProcSourceFactories entry, a
    # plugin binary, or a roster/output/content class. The allowlist may only SHRINK.
    src_pat = re.compile(r"_\s+sdk\.SourceConnector\s*=")
    source_dirs = set()
    for d in conn_dirs:
        top = d.rstrip("/").split("/")[1]
        for root, dirs2, files2 in os.walk(d):
            dirs2[:] = [x for x in dirs2 if x != "node_modules"]
            if any(src_pat.search(rd(os.path.join(root, f))) for f in files2
                   if f.endswith(".go") and not f.endswith("_test.go")):
                source_dirs.add(top)
                break
    plugin_dirs = {p.split("/")[1] for p in glob.glob("connectors/*/cmd/*/main.go")}
    SCAFFOLD_ALLOW = {"a2a"}  # pending its source-face wiring; this set may only shrink
    scaffolds = source_dirs - inproc_dirs - plugin_dirs - business_dirs - hits["roster"] - hits["output"] - hits["content"]
    rogue = scaffolds - SCAFFOLD_ALLOW
    if rogue and not SELFTEST:
        sys.exit("FAIL check-public-counts: source connector(s) with NO activation path "
                 f"(not in the shrink-only allowlist): {sorted(rogue)} — wire them or do not merge")
    return (modules, counts["dirs"], counts["nongo"], catalogs, enforcement, kinds, plugins,
            len(hits["output"]), len(hits["roster"]), len(hits["content"]), len(hits["content_live"]), counts["libraries"],
            openapi_paths(), counts["integrations"], len(source_kinds), len(inproc_dirs))

if not SELFTEST:
    (MODULES, CONN_DIRS, NONGO, CATALOGS, ENFORCEMENT, KINDS,
     PLUGINS, OUTPUT, ROSTER, CONTENT, CONTENT_LIVE, LIBS, PATHS, INTEGRATIONS,
     SRC_KINDS, SRC_DIRS) = derive()
else:
    # fixtures assume today's canon; the real run re-derives every time
    (MODULES, CONN_DIRS, NONGO, CATALOGS, ENFORCEMENT, KINDS,
     PLUGINS, OUTPUT, ROSTER, CONTENT, CONTENT_LIVE, LIBS, PATHS, INTEGRATIONS,
     SRC_KINDS, SRC_DIRS) = (30, 170, 1, 26, 4, 110, 67, 22, 23, 11, 10, 12, 54, 157, 97, 95)
# Every live catalog follows CLI/console switches, including translations.
# Keep selectable namespaces distinct from their implementation packages.
SELECTABLE_MODULES = 30 if SELFTEST else len([
    spec for spec in json.loads(rd("core/modulespec/modules.json")) if spec["selectable"]
])
WITH_GO = CONN_DIRS - NONGO

EXPECT = {"modules": MODULES, "selectable_modules": SELECTABLE_MODULES, "integrations": INTEGRATIONS,
          "catalogs": CATALOGS, "enforcement": ENFORCEMENT, "paths": PATHS}

# ── digit-with-noun matching, all locales, CJK counters normalized ──────────────────────
def locale_data(path):
    try:
        data = json.loads(rd(path))
    except (OSError, UnicodeError, json.JSONDecodeError) as error:
        blind(f"UNVERIFIED check-public-counts: cannot read locale data {path}: {error}")
    if not isinstance(data, dict):
        blind(f"UNVERIFIED check-public-counts: locale data {path} must be a JSON object")
    return data

COUNT_LOCALES = {}
for locale, required in (("es", ("selectable_modules", "modules", "twenty_one")),
                         ("fr", ("selectable_modules", "selectable_adjective"))):
    path = f"scripts/locales/{locale}/public-counts.json"
    data = locale_data(path)
    if any(not isinstance(data.get(key), str) for key in required):
        blind(f"UNVERIFIED check-public-counts: locale data {path} lacks required string vocabulary")
    COUNT_LOCALES[locale] = data
JOIN = r"(?:[\s\-]|の|個の|个|件の|项|項|つの|间的|개의|개)*"
NOUN = {
    "selectable_modules": r"(?:selectable\s+modules?\b|auswählbar(?:e|en)\s+Modul(?:e|en)\b|" + COUNT_LOCALES["es"]["selectable_modules"] + r"|" + COUNT_LOCALES["fr"]["selectable_modules"] + r"|選択可能なモジュール|выбираемых\s+модул\w*|可选模块)",
    # "module dirs" is a DIFFERENT metric (31 incl. modules/example): the lookahead keeps a
    # correct "31 module dirs" claim from tripping the wired-module check. `path` and `route`
    # joined it on 2026-08-15, found by a fixture for the new paths metric: "24 module paths"
    # is a claim about the BETA CONTRACT's surface, and this pattern read it as a claim that
    # the product ships 24 modules — a true sentence about one metric failing the gate of
    # another, which is the same class the "dir" lookahead was written for.
    "modules": r"(?:product\s+)?(?:modules?\b(?!\s+(?:dir|path|route|" + COUNT_LOCALES["fr"]["selectable_adjective"] + r"))|" + COUNT_LOCALES["es"]["modules"] + r"|Produktmodule\w*|Module\b(?!\s+(?:dir|path|route))|Modulen\b|modules?\s+produit|モジュール|модул\w*|模块)",
    # language-data-begin: localized wording of the counted nouns the gate matches in the localized front pages
    "integrations": r"(?:integrations?\b|integraciones|Integrationen|intégrations|統合|интеграц\w*|集成)",
    "catalogs": r"(?:(?:compliance[- ])?framework\s+catalogs?|catálogos\s+de\s+marcos|frameworks?\b|Framework-Katalog\w*|catalogues\s+de\s+cadres|フレームワークカタログ|каталог\w*(?:\s+фреймворков)?|фреймворк\w*|框架目录)",
    "enforcement": r"(?:deny-closed\s+)?(?:enforcement\s+points?|puntos\s+de\s+aplicación|Enforcement\s+Points?|points\s+d'application|エンフォースメントポイント|точк\w*\s+принуждени\w*|执行点)",
    # language-data-end
    # "core" is load-bearing in every language: it is what separates this document from the
    # beta module contract, which the same pages name three lines below. A pattern matching
    # a bare "paths" would also match the beta count and the two would silently swap.
    # `path stable core` is the SECOND wording the same claim ships in — the open-core page and
    # the reference index both say "N-path stable core contract". It was measured stale in EN
    # itself on 2026-08-16 while the two "N core paths" sites of the same file were already
    # correct: one page, one number, two spellings, and only one of them was being watched.
    # The other two odd forms («à N chemins», «контракт из N путей») were normalised to the
    # canonical noun in the same commit rather than pattern-matched, because a bare "N chemins"
    # or "N путей" would match unrelated prose and this gate must not fire on a true sentence.
    # Only the beta-sentence wordings below are pattern-matched, each anchored.
    # `paths rendered` joined on 2026-10-08: explanation/architecture/overview.md:93
    # shipped "54 paths rendered from the product's own OpenAPI 3.1 contract" for two releases
    # and NO noun above could see it. The lookbehind is defense-in-depth for the beta
    # document's "N module paths rendered": today JOIN (spaces/hyphens/CJK counters) can
    # never bridge the word "module", so the beta phrase cannot match with or without it —
    # it guards a future widening of JOIN, and the selftest's beta fixture pins the
    # outcome either way.
    # The groups after `paths rendered` are the wordings of the sentence «not part of the
    # stable N-path core document» in the non-English reference indexes, quickstarts and
    # honesty pages (; the fr and ru honesty pages use a noun above). Each locale
    # words it differently, so each phrase is anchored on the words next to it instead of
    # loosening the noun: a bare «N Pfaden», «N chemins» or «N путей» is unrelated prose.
    # The per-line check only sees an anchor that sits on the same line as the number, so
    # a rewrap would blind it: the docs-site loop below also requires the claim over the
    # whole text of each of those pages, where a wrap cannot hide it.
    "paths": r"(?:core\s+paths?|paths?\s+core|Core-Paths?|chemins?\s+de\s+cœur|コアパス|базов\w*\s+пут\w*|条?核心路径|-?\s*path\s+stable\s+core|(?<!module\s)paths?\s+rendered"
             r"|Pfaden(?=[.;]\s+[Ss]ie\s+werden\s+als\b)|Pfad-Core-Vertrag"
             r"|(?:paths|rutas)\s+del\s+n\u00facleo|rutas(?=;\s+se\s+publican\s+en\s+un\s+documento\s+beta\b)"
             r"|chemins\s+du\s+cœur|routes(?=\s;\s+elles\s+sont\s+publi\u00e9es\b)"
             r"|パスの安定(?:版)?コア"
             r"|путей(?=[.;]\s+[Оо]ни\s+опубликованы\b)"
             r"|条路径的(?=\s*稳定核心))",
}
# The digit must stand alone: "v1 module" and "v1.26.0 module" are version strings, not
# catalog counts — hence the lookbehind. ASCII-only on purpose: \w would match CJK text,
# where digits legitimately follow a character with no space ("全部で156件の統合"). And a
# LOW count with these nouns is legitimate subset prose ("three modules make up X",
# "11 content sources"); the wrong-count trap only exists near the canonical magnitude,
# so each metric carries a floor.
# README languages added after es/fr (uk, pt, ko): each adds its own count nouns from its locale data,
# so the patterns above stay as written. An empty string adds nothing.
for locale in ("uk", "pt", "ko"):
    path = f"scripts/locales/{locale}/public-counts.json"
    data = locale_data(path)
    for metric in ("modules", "integrations", "catalogs", "enforcement"):
        if not isinstance(data.get(metric), str):
            blind(f"UNVERIFIED check-public-counts: locale data {path} lacks {metric}")
        if data[metric]:
            NOUN[metric] = NOUN[metric][:-1] + "|" + data[metric] + ")"
DIGIT_UNIT = {m: re.compile(r"(?<![A-Za-z0-9.])(\d+)" + JOIN + NOUN[m]) for m in NOUN}
FLOOR = {"modules": 15, "selectable_modules": 15, "integrations": 100, "catalogs": 10, "enforcement": 0, "paths": 20}

# The per-line waiver token, valid ONLY on the versioned allowlist below (audit trails
# that QUOTE dead values as history). Anywhere else the token itself is a failure.
WAIVER = "counts-gate: historical-quote"
RELEASE_CHECKLIST = os.environ.get("CPC_RELEASE_CHECKLIST", "")
REVIEW_NOTES = os.environ.get("CPC_REVIEW_NOTES", "")
DAY_D_RUNBOOK = os.environ.get("CPC_DAY_D_RUNBOOK", "")
BLOG_DRAFT = os.environ.get("CPC_BLOG_DRAFT", "")
LAUNCH_INDEX = os.environ.get("CPC_LAUNCH_INDEX", "")
AGENT_STATE = os.environ.get("CPC_AGENT_STATE", "")
WAIVER_ALLOWLIST = [(path, literal) for path, literal in (
    # 2026-08-31 approved v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md", "the numbers on day D with `scripts/check-public-counts.sh` (2026-08-30: 30 modules · 158"),
    # 2026-08-31 approved v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md", "7. Numbers, with their script: 30 modules, 158 integrations (connector directories with Go code;"),
    # 2026-08-31 approved v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md", "**4/** Measured by the script the README runs: 30 modules, 158 integrations, 26 compliance"),
    # 2026-08-31 approved v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md", "- 30 modules, 158 integrations, 26 compliance framework catalogs — counted by"),
    # 2026-08-31 approved v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md", "The AGPL build is the whole platform: 30 product modules wired into one self-hosted Go binary"),
    # 2026-08-31 approved v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/BORRADORES-COMUNIDADES-v26.8.0.md", "**6. Numbers, and the script that produces them.** 30 modules, 158 integrations (connector"),
    # v26.8.0 release notes; preserve this exact historical statement.
    ("docs/launch/NOTES-v26.8.0.md", "30 modules · 158 integrations · 26 catalogs · 4 enforcement points."),
    # v26.8.0 release notes; preserve this exact historical statement.
    ("docs/launch/NOTES-v26.8.0.md", "- **One binary, 30 modules, 158 integrations, 26 framework catalogs, four"),
    # v26.8.0 release notes; preserve this exact historical statement.
    ("docs/launch/NOTES-v26.8.0.md", "- **Counting integrations honestly.** 158 integrations are connector directories"),
    # v26.8.0 launch plan; preserve this exact historical statement.
    # language-data-begin: exact historical statement of a Spanish launch document
    ("docs/launch/PLAN-COMUNIDADES-v26.8.0.md", "- Números medidos por `scripts/check-public-counts.sh` (30-08): **30** módulos, **158**"),
    # language-data-end
    # 2026-08-29 measurement and dated v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/POSTS-2026-08-30.md", "2026-08-29 (30 modules · 158 integrations · 26 framework catalogs · 4 deny-closed"),
    # 2026-08-29 measurement and dated v26.8.0 draft; preserve this exact historical statement.
    ("docs/launch/POSTS-2026-08-30.md", "**4/** One binary, 30 modules, 158 integrations, four deny-closed enforcement points."),
    # 2026-08-01 census in the old release runbook; preserve this exact historical statement.
    (RELEASE_CHECKLIST, "      **Catalog counts refreshed to canon 2026-08-01: 30 modules · 158 integrations ·"),
    # 2026-08-01 census in the old release runbook; preserve this exact historical statement.
    (RELEASE_CHECKLIST, "(30 modules, all wired; 158 integrations; 26 framework catalogs; 4 deny-closed PEPs; 4 client SDKs —"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "> among 30 modules, NOT \"the pillar\"**; **\"control plane\" / \"govern agents\" are barred** from every title,"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "> bootstrapped\" caveat was about **connectors**, not modules); **158 integrations** — counted as connector"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "### C2. Catalog counts — corrected to code-verified figures: 30 modules (all wired), 158 integrations"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "Every artifact now states **30 modules, all wired into the binary** (no \"23\", no \"~20 of 23\"), with honest"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "per-capability maturity, and frames the connector breadth as **158 integrations** — counted as connector"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "operation as **two of the most demo-able capabilities among the 30-module breadth** (re-verified"),
    # dated review and 2026-08-01 measurements; preserve this exact historical statement.
    (REVIEW_NOTES, "  counts (30 modules all-wired; 158 integrations; 26 frameworks; 4 PEPs; 4 SDKs — re-verified 2026-08-01,"),
    # 2026-07-06 rehearsed runbook; preserve this exact historical statement.
    (DAY_D_RUNBOOK, "`scripts/check-public-counts.sh`): **30 modules wired · 158 integrations · 26 framework catalogs ·"),
    # withdrawn 2026-08-29; preserved script; preserve this exact historical statement.
    ("docs/launch/video-demo-script.md", "rest; it complements your agents and does not compete with or replace them. One Go binary, 30 modules, one console. Status: beta, pre-1.0."),
    (RELEASE_CHECKLIST, 'more than 125'),
    (REVIEW_NOTES, '23 modules'),
    (DAY_D_RUNBOOK, 'more than 125'),
    (DAY_D_RUNBOOK, '41 console views'),
    (DAY_D_RUNBOOK, '28 · ~109'),
    (DAY_D_RUNBOOK, '97 bootstrapped / ~18 remaining'),
) if path]

def waiver_ok(path, line):
    return any(path.endswith(p) and lit in line for p, lit in WAIVER_ALLOWLIST)

def check_units(surface, path, text, metrics=("modules", "selectable_modules", "integrations", "catalogs", "enforcement", "paths")):
    for i, raw in enumerate(text.splitlines(), 1):
        line = norm(raw)
        if WAIVER in raw:
            if not waiver_ok(path, raw):
                fail(surface, f"{path}:{i} waiver token OUTSIDE the versioned allowlist — remove it or extend WAIVER_ALLOWLIST with path+literal+reason")
            continue
        for metric in metrics:
            if EXPECT[metric] is None:
                continue
            for m in DIGIT_UNIT[metric].finditer(line):
                n = int(m.group(1))
                if n != EXPECT[metric] and n >= FLOOR[metric]:
                    fail(surface, f"{path}:{i} states {n} {metric} (measured: {EXPECT[metric]}) — «{m.group(0)}»")

# hedges: the counts are exact by owner ruling — every approximation resurrects a lie
HEDGES = [
    r"\b(?:more than|over|about|around|approximately|nearly|some|roughly)\s+\d+\s*integrations?",
    # language-data-begin: localized hedge phrases the gate refuses on the localized front pages
    r"(?:más de|aproximadamente|alrededor de|unas|cerca de)\s+\d+\s*integraciones",
    r"(?:mehr als|etwa|rund|ungefähr|circa)\s+\d+\s*Integrationen",
    r"[Üü]ber\s+\d+\s*Integrationen(?!\s+hinweg)",
    r"(?:plus de|environ|autour de|près de|quelque)\s+\d+\s*intégrations",
    r"\d+\s*(?:を超える|以上の?)\s*統合", r"約\s*\d+\s*(?:件の)?統合",
    r"(?:более(?:\s+чем)?|около|порядка|примерно|свыше)\s+\d+\s*интеграц",
    r"(?:超过|约|大约|近)\s*\d+\s*项?集成", r"\d+\s*项以上集成",
    r"~\s?\d+\s*(?:integrations?|integraciones|Integrationen|intégrations|統合|интеграц\w*|集成)",
    # language-data-end
]

def check_hedges(surface, path, text):
    for i, raw in enumerate(text.splitlines(), 1):
        if WAIVER in raw and waiver_ok(path, raw):
            continue
        line = norm(raw)
        for h in HEDGES:
            if re.search(h, line):
                fail(surface, f"{path}:{i} hedged/approximate integration count — «{line.strip()[:80]}»")

# ── spelled-out numbers (EN/ES) for ALL FOUR metrics ────────────────────────────────────
EN_ONES = ["zero","one","two","three","four","five","six","seven","eight","nine","ten",
           "eleven","twelve","thirteen","fourteen","fifteen","sixteen","seventeen",
           "eighteen","nineteen"]
EN_TENS = ["","","twenty","thirty","forty","fifty","sixty","seventy","eighty","ninety"]
def en_words(n):
    if n < 20: return EN_ONES[n]
    if n < 100:
        return EN_TENS[n // 10] + ("-" + EN_ONES[n % 10] if n % 10 else "")
    if n < 1000:
        return r"(?:a|one) hundred" + (" and " + en_words(n % 100) if n % 100 else "")
    sys.exit(f"check-public-counts: extend en_words for {n}")

# language-data-begin: Spanish number words the gate accepts in the Spanish front page
ES_BASE = {0:"cero",1:"uno",2:"dos",3:"tres",4:"cuatro",5:"cinco",6:"seis",7:"siete",
           8:"ocho",9:"nueve",10:"diez",11:"once",12:"doce",13:"trece",14:"catorce",
           15:"quince",16:"dieciséis",17:"diecisiete",18:"dieciocho",19:"diecinueve",
           20:"veinte",21:"veintiuno",22:"veintidós",23:"veintitrés",24:"veinticuatro",
           25:"veinticinco",26:"veintiséis",27:"veintisiete",28:"veintiocho",29:"veintinueve"}
ES_TENS = {30:"treinta",40:"cuarenta",50:"cincuenta",60:"sesenta",70:"setenta",
           80:"ochenta",90:"noventa"}
def es_words(n):
# language-data-end
    # A pattern, not a string: before a masculine noun a Spanish number ending in one drops its
    # final vowel (the forms for 21 and 31), and both forms are correct.
    # `una` sits in the same alternation because the integrations noun is FEMININE
    # (161 takes the feminine form, the only correct Spanish): without it the
    # required-claim check demanded the ungrammatical masculine form the day the count
    # first ended in one (161).
    if n == 21: return COUNT_LOCALES["es"]["twenty_one"]
    if n in ES_BASE: return ES_BASE[n]
    if n < 100:
        t = (n // 10) * 10
        if n % 10 == 1:
            return ES_TENS[t] + r" y un(?:o|a)?"
        return ES_TENS[t] + (" y " + ES_BASE[n % 10] if n % 10 else "")
    if n < 200:
        return "ciento" + (" " + es_words(n % 100) if n % 100 else "")
    sys.exit(f"check-public-counts: extend es_words for {n}")

SPELLED_NOUNS = {  # metric -> (EN noun, ES noun)
    # language-data-begin: English and Spanish nouns of the spelled-out counts
    "modules": (r"modules", r"módulos"),
    "integrations": (r"integrations", r"integraciones"),
    "catalogs": (r"framework catalogs", r"catálogos de marcos"),
    "enforcement": (r"enforcement points", r"puntos de aplicación"),
    # language-data-end
}

def check_spelled(surface, path, text, require=(), require_langs=("en", "es"), expected=None):
    """Forbid integration word-forms across the supported hundred range and neighbouring
    word-forms (±8) of other metrics; require
    the canonical spelled form for the metrics in `require` (the VO-bearing files), in the
    languages the file actually carries (an .en. subtitle has no Spanish to demand)."""
    expected = EXPECT if expected is None else expected
    flat = " ".join(norm(text).split()).lower()
    for metric, (noun_en, noun_es) in SPELLED_NOUNS.items():
        canon = expected[metric]
        if canon is None:
            continue
        # A taxonomy correction can move farther than eight directories. Keep
        # detecting old integration claims throughout the number-word helpers'
        # supported range, just as digit claims are checked above their floor.
        numbers = (range(FLOOR[metric], 200) if metric == "integrations"
                   else range(max(0, canon - 8), canon + 9))
        for n in numbers:
            if n == canon:
                continue
            if re.search(en_words(n) + r"\s+" + noun_en, flat):
                fail(surface, f"{path} spells out '{en_words(n)} {noun_en}' (measured: {canon})")
            if re.search(es_words(n) + r"\s+" + noun_es, flat):
                fail(surface, f"{path} spells out '{es_words(n)} {noun_es}' (measured: {canon})")
    for metric in require:
        noun_en, noun_es = SPELLED_NOUNS[metric]
        canon = expected[metric]
        if canon is None:
            continue
        if "en" in require_langs and not re.search(en_words(canon) + r"\s+" + noun_en, flat):
            fail(surface, f"{path} lacks the required spelled EN claim '{en_words(canon)} {noun_en}'")
        if "es" in require_langs and not re.search(es_words(canon) + r"\s+" + noun_es, flat):
            fail(surface, f"{path} lacks the required spelled ES claim '{es_words(canon)} {noun_es}'")

def require_digit_claim(surface, path, text, metric, minimum=1):
    if EXPECT[metric] is None:
        return
    flat = norm(text)
    pat = re.compile(str(EXPECT[metric]) + JOIN + NOUN[metric])
    found = len(pat.findall(flat))
    if found < minimum:
        fail(surface, f"{path} declares the {metric} count ({EXPECT[metric]}) in {found} place(s), "
                      f"required {minimum} — a claim that vanished is as false as a wrong one, and "
                      "if the phrasing changed, update this gate's noun patterns")

# The core-path count is NOT written in the docs-site pages. Every locale carries this token
# and docs-site/src/core-paths-plugin.mjs fills it in at build time from the same
# web/openapi/openapi.json the REST reference is rendered from (: 42 hand-kept copies in
# seven locales went stale on every API pull request, 129 -> 132 -> 134 in one day).
CORE_PATHS_TOKEN = "{{core-paths}}"

def require_core_paths_token(surface, path, text, minimum=1):
    found = text.count(CORE_PATHS_TOKEN)
    if found < minimum:
        fail(surface, f"{path} carries the {CORE_PATHS_TOKEN} token in {found} place(s), required {minimum} — "
                      "a page must state the core-path count through the token, never as a number, "
                      "and a claim that vanished is as false as a wrong one")

MALFORMED_TOKEN = re.compile(r"\{\{\s*core[-_ ]?paths?\s*\}\}", re.I)

def forbid_hand_kept_paths(surface, path, text):
    """A literal core-path count in a docs-site page is refused even when it is correct:
    it is wrong at the next API change. The check_units pass still names a wrong number.
    A token spelled any other way ({{core-path}}, {{ core-paths }}) is refused too: the
    build only fills in the exact one, so the page would publish the braces."""
    for i, raw in enumerate(text.splitlines(), 1):
        for m in MALFORMED_TOKEN.finditer(raw):
            if m.group(0) != CORE_PATHS_TOKEN:
                fail(surface, f"{path}:{i} spells the core-path token «{m.group(0)}»; write {CORE_PATHS_TOKEN}")
    if EXPECT["paths"] is None:
        return
    for i, raw in enumerate(text.splitlines(), 1):
        for m in DIGIT_UNIT["paths"].finditer(norm(raw)):
            if int(m.group(1)) >= FLOOR["paths"]:
                fail(surface, f"{path}:{i} states the core-path count by hand — «{m.group(0)}»; "
                              f"write {CORE_PATHS_TOKEN} instead")

def require_nonempty(surface, path, text, floor):
    if len(text.strip()) < floor:
        fail(surface, f"{path} is empty or gutted ({len(text.strip())} chars < {floor}) — a vanished claim is as false as a wrong one")

def check_connectors_readme(text, path="connectors/README.md"):
    """The connector taxonomy breakdown ships with the Apache tree and once drifted a
    full release cycle behind the code (150 dirs, 6 scaffolds, 84/79 aliases, 9 content)
    with nothing watching — every figure it states is derived above and required here."""
    require_nonempty("connectors-readme", path, text, 1000)
    for needle, what in ((f"**{CONN_DIRS} connector directories**", "connector dir count"),
                         (f"**{WITH_GO} containing Go code**", "with-Go split"),
                         (f"**{INTEGRATIONS} integrations**", "capability count"),
                         (f"**{KINDS} unique kind aliases**", "in-proc kind count"),
                         (f"**{PLUGINS} binaries**", "plugin binary count"),
                         (f"output connectors (**{OUTPUT}**)", "output connector count"),
                         (f"identity-roster providers (**{ROSTER}**)", "roster provider count"),
                         (f"content sources (**{CONTENT}**", "content source count"),
                         (f"**{CONTENT_LIVE} live**", "live content source count"),
                         (f"**{LIBS} are shared contract/library", "contract/library count")):
        if needle not in text:
            fail("connectors-readme", f"{path} lacks '{needle}' ({what}) — refresh the breakdown from the derivations in this gate")
    check_units("connectors-readme", path, text)
    check_hedges("connectors-readme", path, text)

def first_table_rows(text):
    """Label -> value cell of the first table row carrying each label.

    The agent context files keep a retained historical snapshot below the live block, and
    the snapshot repeats labels with old values. The first row for a label is the live one."""
    rows = {}
    for line in text.splitlines():
        if line.lstrip().startswith("|"):
            cells = [cell.strip() for cell in line.strip().strip("|").split("|")]
            if len(cells) >= 2:
                rows.setdefault(cells[0], cells[1])
    return rows

def check_state_block(text, path="STATE.md"):
    """The count rows of the agent state snapshot, each matched by its row label.

    A needle searched anywhere in the file was satisfied by the historical snapshot while
    the live row went stale (kind aliases 128 beside a historical 114). The first row for
    a label is the live one and its value cell must equal the measurement. The compliance
    and enforcement rows exist only in the retained snapshot today, so they are matched
    there, as the substring check did before."""
    rows = first_table_rows(text)
    for label, want in (("Product modules", f"**{MODULES} wired**"),
                        ("Connector dirs", f"**{CONN_DIRS}** ({WITH_GO} with Go code)"),
                        ("Integrations", f"**{INTEGRATIONS}**"),
                        ("In-proc kind aliases", str(KINDS)),
                        ("Compliance frameworks", None if CATALOGS is None else f"**{CATALOGS}**"),
                        ("Deny-closed enforcement points", None if ENFORCEMENT is None else f"**{ENFORCEMENT}**")):
        if want is not None and rows.get(label) != want:
            fail("state", f"{path} row '{label}' says {rows.get(label)!r}, measured {want!r} — "
                          "regenerate the table from the derivations in this gate")

def check_connectors_context(text, path="CONNECTORS.md"):
    """The derivable Summary rows and the canonical phrasing of the connector context.

    The source-only census (kinds and directories of inProcSourceFactories and its
    aliases) is not the all-builder kind count of the README and STATE: the context file
    stated 107 and 102 while the source measured 101 and 99, and nothing compared them.
    The Summary rows for the no-op Gather allowlist, source scaffolds, the Git-host
    adapter and unclassified dirs are not derived here and stay unchecked."""
    rows = first_table_rows(text)
    for label, want in (("Connector directories", CONN_DIRS),
                        ("In-process source kind aliases", SRC_KINDS),
                        ("In-process source directories", SRC_DIRS),
                        ("Out-of-process plugin binaries", PLUGINS),
                        ("Output connector dirs", OUTPUT),
                        ("Identity roster providers", ROSTER),
                        ("Content source dirs", CONTENT),
                        ("Live content source dirs", CONTENT_LIVE),
                        ("Contract/lib dirs", LIBS),
                        ("Go integration capabilities", INTEGRATIONS),
                        ("Non-Go dirs", NONGO)):
        if rows.get(label) != str(want):
            fail("connectors-context", f"{path} row '{label}' says {rows.get(label)!r}, measured '{want}' — "
                                       "refresh the table from the derivations in this gate")
    # Only the canonical section counts: a correct copy of the sentence elsewhere in the
    # file must not hide a stale one here. The leading space keeps a figure from matching
    # inside a longer number.
    section = re.search(r"^## Canonical Public Phrasing\n(.*?)(?=^## |\Z)", text, re.M | re.S)
    flat = " " + " ".join(section.group(1).split()) if section else ""
    for needle in (f" ({MODULES} wired Go module packages) and {CONN_DIRS} connector directories: "
                   f"{SRC_KINDS} in-process source kind aliases across "
                   f"{SRC_DIRS} source directories, {PLUGINS} out-of-process plugin binaries, {OUTPUT} output "
                   f"connector dirs, {ROSTER} identity roster providers, {CONTENT} content sources "
                   f"({CONTENT_LIVE} live), {LIBS} contract/library dirs",
                   f" contains {WITH_GO} Go directories; the public integration count is {INTEGRATIONS} "
                   f"after excluding the {LIBS} libraries",
                   f" docs-site catalog has {MODULES} wired module rows"):
        if needle not in flat:
            fail("connectors-context", f"{path} lacks the canonical phrasing '{needle.strip()[:70]}…' under "
                                       "'## Canonical Public Phrasing' — refresh it from the derivations in this gate")

# ── sidebar translations: the key set must EQUAL the locale roster ──────────────────────
SIDEBAR_LOCALES = {"es", "de", "fr", "ja", "ru", "zh-CN"}

def check_sidebar_block(surface, sidebar_text):
    m = re.search(r'"Overview — the (\d+) (?:selectable )?modules": \{(.*?)\n  \}', sidebar_text, re.S)
    if not m:
        fail(surface, "sidebar-i18n.mjs: overview label block not found (did its EN key change?)")
        return
    if int(m.group(1)) != SELECTABLE_MODULES:
        fail(surface, f"sidebar-i18n.mjs overview key says {m.group(1)} selectable modules (measured: {SELECTABLE_MODULES})")
    entries = dict(re.findall(r'"([a-zA-Z-]+)": "([^"]+)"', m.group(2)))
    if set(entries) != SIDEBAR_LOCALES:
        fail(surface, f"sidebar-i18n.mjs overview translations cover {sorted(entries)} — required exactly {sorted(SIDEBAR_LOCALES)}")
    for loc, label in entries.items():
        if str(SELECTABLE_MODULES) not in label:
            fail(surface, f"sidebar-i18n.mjs overview label for '{loc}' lacks the count {SELECTABLE_MODULES}")
    if re.search(r'"zh": ', sidebar_text):
        fail(surface, "sidebar-i18n.mjs uses \"zh\" keys — Starlight matches by BCP-47 lang (zh-CN); with \"zh\" the Chinese sidebar silently falls back to English")

# ── render-manifest verification (content hashes, not git timestamps) ───────────────────
def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()

MANIFEST_REQUIRED = {  # deleting a manifest entry must not hide an output
    "render": ["design/launch-video/out/olivares-launch-reel.webm",
               "design/launch-video/out/olivares-launch-reel-9x16.webm"],
    "derive": ["design/launch-video/out/olivares-launch-reel.mp4",
               "design/launch-video/out/olivares-launch-reel-9x16.mp4",
               "design/launch-video/out/olivares-console-tour-short.gif",
               "design/launch-video/out/cuts/olivares-cut-access-deny-169.mp4",
               "design/launch-video/out/cuts/olivares-cut-access-deny-916.mp4"],
    "subtitles": ["design/launch-video/out/olivares-launch-reel.en.srt",
                  "design/launch-video/out/olivares-launch-reel.es.srt",
                  "design/launch-video/out/olivares-launch-reel.en.vtt",
                  "design/launch-video/out/olivares-launch-reel.es.vtt"],
}

def inputs_digest(inputs):
    pairs = sorted(inputs.items())
    blob = json.dumps([[k, v] for k, v in pairs], separators=(",", ":"), ensure_ascii=False)
    return hashlib.sha256(blob.encode()).hexdigest()

def check_manifest(surface, man, hash_fn):
    sections = man.get("sections", {})
    for section, required in MANIFEST_REQUIRED.items():
        sec = sections.get(section)
        if not sec:
            fail(surface, f"render-manifest.json lacks the '{section}' section — run its pipeline tool")
            continue
        for p, recorded in sec.get("inputs", {}).items():
            actual = hash_fn(p)
            if actual is None:
                fail(surface, f"manifest[{section}] input {p} is missing from the tree")
            elif actual != recorded:
                fail(surface, f"manifest[{section}] input {p} changed since the last render — re-run the pipeline")
        digest = inputs_digest(sec.get("inputs", {}))
        if digest != sec.get("inputsDigest"):
            fail(surface, f"manifest[{section}] inputsDigest is stale — re-run the pipeline tool")
        outputs = sec.get("outputs", {})
        for p in required:
            if p not in outputs:
                fail(surface, f"manifest[{section}] does not record required output {p}")
        for p, rec in outputs.items():
            actual = hash_fn(p)
            if actual is None:
                fail(surface, f"manifest[{section}] output {p} is missing from the tree")
            elif actual != rec.get("sha256"):
                fail(surface, f"manifest[{section}] output {p} does not match its recorded hash — regenerate it from the pipeline, never by hand")
            if rec.get("from") != digest:
                fail(surface, f"manifest[{section}] output {p} was derived from OLDER inputs — re-run the full {section} step")

# Version 1 is scoped to the already retired family, never to current publication copy.
def video_counts(readme):
    policy = "<!-- counts-gate: retired-launch-reel-v1 -->"
    banner = "> # ⛔ EL REEL DEL 28-08 NO SE PUBLICA · RETIRADO EL 2026-08-29"
    if "counts-gate: retired-launch-reel-" not in readme:
        return EXPECT
    if re.findall(r"<!-- counts-gate: retired-launch-reel-[^>]* -->", readme) != [policy] or banner not in readme.splitlines():
        fail("video", "retirement exemption requires policy v1 and the original publication ban")
        return EXPECT
    print("WAIVER video: retired-launch-reel-v1 (retired 2026-08-29): frozen "
          "31 modules / 159 integrations / 26 catalogs / 4 enforcement points; "
          "not publishable; render-manifest integrity still checked")
    return dict(EXPECT, modules=31, integrations=159, catalogs=26, enforcement=4)

# ── selftest: every trap this gate exists for must fail on a fixture ────────────────────
def check_module_catalog_rows(surface, path, text, expected):
    # Paid references are edition labels, not links to pages the export withholds.
    rows = sum(1 for line in text.splitlines()
               if re.match(r"^\| (?:\[|[^|\n]+ \(Olivares AI (?:Engineer|Business)\) \|)", line))
    if rows != expected:
        fail(surface, f"{path} lists {rows} module rows in the live catalog (expected: {expected})")

def selftest():
    global CATALOGS
    def expect_red(name, fn):
        del failures[:]
        fn()
        if not failures:
            print(f"selftest FAIL: red fixture '{name}' passed the gate")
            sys.exit(1)
        print(f"selftest ok: {name} -> red ({failures[0][:90]}…)")
    def expect_green(name, fn):
        del failures[:]
        fn()
        if failures:
            print(f"selftest FAIL: green fixture '{name}' turned red: {failures[0]}")
            sys.exit(1)
        print(f"selftest ok: {name} -> green")

    expect_red("bold-wrapped wrong digit", lambda: check_units("t", "f.md", "**156** integrations here"))
    expect_red("CJK counter wrong digit", lambda: check_units("t", "f.md", "全部で156件の統合です"))
    expect_red("wrong enforcement digit", lambda: check_units("t", "f.md", "3 enforcement points"))
    expect_red("wrong catalog digit de", lambda: check_units("t", "f.md", "25 Framework-Kataloge"))
    # The core-path count, in the five wordings that were actually stale. Each locale gets
    # its own fixture because each has its own noun: a single EN case would have passed
    # while «24 条核心路径» shipped, which is precisely how these five survived.
    expect_red("wrong paths digit en", lambda: check_units("t", "f.md", "The contract describes **24 core paths**."))
    # language-data-begin: localized sample sentences of the gate's own self-test
    expect_red("wrong paths digit es", lambda: check_units("t", "f.md", "El contrato describe **24 paths core**."))
    expect_red("wrong paths digit de", lambda: check_units("t", "f.md", "Contract des Produkts (24 Core-Paths)"))
    expect_red("wrong paths digit fr", lambda: check_units("t", "f.md", "Le contrat décrit **24 chemins de cœur**."))
    expect_red("wrong paths digit ja", lambda: check_units("t", "f.md", "契約は **24 のコアパス**を記述する。"))
    expect_red("wrong paths digit ru", lambda: check_units("t", "f.md", "Контракт описывает **24 базовых пути**."))
    # language-data-end
    expect_red("wrong paths digit zh", lambda: check_units("t", "f.md", "该契约描述 **24 条核心路径**。"))
    # The "not part of the stable N-path core document" sentence of reference/index.md,
    # start/quickstart.md and start/honesty-and-limits.md states the same count in a wording
    # the nouns above never matched, in every non-English locale. One red fixture per
    # phrase, each the real sentence of its page; a bare "N Pfaden" / "N chemins" / "N путей"
    # must stay green, so each phrase is anchored on its neighbouring words.
    for name, line in (
        ("de sentence", "— sind **nicht** Teil des stabilen Core-Dokuments mit 24 Pfaden. Sie werden als"),
        ("de hyphen compound", "  24-Pfad-Core-Vertrags; sie werden als separates **Beta**-Dokument veröffentlicht —"),
        ("de quickstart", "Kernvertrag mit 24 Pfaden; sie werden als separates **Beta**-Dokument in der"),
        ("es paths del n\u00facleo", "**no** forman parte del documento estable de 24 paths del n\u00facleo. Se publican como un"),
        ("es rutas del n\u00facleo", "  24 rutas del n\u00facleo; se publican como un documento **beta** separado: la"),
        ("es quickstart", "24 rutas; se publican en un documento **beta** separado — la"),
        ("fr chemins du cœur", "**pas** partie du document stable de 24 chemins du cœur. Elles sont publi\u00e9es dans un"),
        ("fr quickstart", "24 routes ; elles sont publi\u00e9es dans un document **bêta** distinct — la"),
        ("ja stable core", "`/v1/m/accessmap/drift` —— は、24 パスの安定コアドキュメントには"),
        ("ja stable edition core", "アクセスマップのグラフとドリフト）は、24 パスの安定版コアコントラクトには含まれません。"),
        ("ru sentence", "входят в стабильный базовый документ из 24 путей. Они опубликованы как"),
        ("ru quickstart", "входят в стабильный основной контракт из 24 путей; они опубликованы отдельным"),
        ("zh stable core", "`/v1/m/accessmap/*` 路由不属于包含 24 条路径的稳定核心契约；它们以独立的"),
    ):
        expect_red(f"wrong paths digit, beta sentence {name}", lambda line=line: check_units("t", "f.md", line))
        expect_green(f"canon paths digit, beta sentence {name}", lambda line=line: check_units("t", "f.md", line.replace("24", "54")))
    # A wrapped sentence hides its anchor from the per-line check, so the docs-site loop requires
    # the claim over the whole text: found when true across the wrap, missing when stale.
    zh_wrapped = "`/v1/m/accessmap/drift`——**不**属于包含 {} 条路径的\n稳定核心文档。它们作为独立的 **beta** 文档发布。"
    expect_green("whole-text claim survives a wrap", lambda: require_digit_claim(
        "t", "f.md", zh_wrapped.format(54), "paths", minimum=1))
    expect_red("whole-text claim finds a stale count missing", lambda: require_digit_claim(
        "t", "f.md", zh_wrapped.format(24), "paths", minimum=1))
    # The same nouns in unrelated prose are not the core-path count.
    for name, line in (
        ("de", "Das Skript durchsucht 40 Pfaden im Dateisystem."),
        ("es", "El script recorre 40 rutas del disco."),
        ("fr", "Le script parcourt 40 chemins et 40 routes."),
        ("ja", "スクリプトは 40 パスを走査する。"),
        ("ru", "Скрипт обходит 40 путей на диске."),
        ("zh", "脚本遍历 40 条路径。"),
        ("zh possessive", "统计 40 条路径的数量。"),
        ("zh wrapped", "该脚本扫描 40 条路径的"),
    ):
        expect_green(f"bare path noun is not this metric {name}", lambda line=line: check_units("t", "f.md", line))
    # The rendered form overview.md shipped for two releases with no noun watching it:
    # 53 ≠ the fixture canon 54, and the beta guard below must not swallow the true one.
    expect_red("wrong paths digit rendered form", lambda: check_units("t", "f.md",
        "The stable core REST surface — 53 paths rendered from the product's own OpenAPI 3.1 contract — is documented in the API reference."))
    expect_green("rendered-form canon", lambda: check_units("t", "f.md",
        "The stable core REST surface — 54 paths rendered from the product's own OpenAPI 3.1 contract — is documented in the API reference."))
    expect_green("beta module paths rendered is not this metric", lambda: check_units("t", "f.md",
        "the beta reference serves 24 module paths rendered from the routes the modules register"))
    # One site fixed and the other left behind — the failure mode this metric exists for.
    expect_red("paths claimed in only ONE of the two sites",
               lambda: require_digit_claim("t", "reference/index.md",
                                           "row: (54 core paths)\nprose: the contract describes 24 core paths",
                                           "paths", minimum=2))
    expect_red("spelled wrong integrations", lambda: check_spelled("t", "f.srt", "A hundred and fifty-six\nintegrations."))
    # language-data-begin: localized sample sentences of the gate's own self-test
    expect_red("spelled wrong modules es", lambda: check_spelled("t", "f.srt", "Veintinueve módulos."))
    expect_red("spelled wrong modules es apocope", lambda: check_spelled("t", "f.srt", "Treinta y un módulos."))
    expect_red("hedge about", lambda: check_hedges("t", "f.md", "about 157 integrations"))
    expect_red("hedge es", lambda: check_hedges("t", "f.md", "más de **135** integraciones"))
    # language-data-end
    expect_red("hedge ja", lambda: check_hedges("t", "f.md", "135を超える統合"))
    outside_waiver = BLOG_DRAFT or "fixtures/unpublished-blog.md"
    allowlisted_waiver = DAY_D_RUNBOOK or "fixtures/internal-day-d-runbook.md"
    if not DAY_D_RUNBOOK:
        WAIVER_ALLOWLIST.append((allowlisted_waiver, '41 console views'))
    expect_red("waiver outside allowlist", lambda: check_units("t", outside_waiver, f"28 modules <!-- {WAIVER} -->"))
    expect_red("gutted required page", lambda: require_nonempty("t", "what-is.md", "  ", 1000))
    expect_red("missing required claim", lambda: require_digit_claim("t", "f.md", "no numbers here at all", "integrations"))
    expect_red("missing spelled requirement", lambda: check_spelled("t", "f.srt", "no numbers", require=("modules",)))
    expect_red("connectors breakdown stale", lambda: check_connectors_readme(
        "x" * 1200 + " There are currently **150 connector directories** in the tree."))
    # The retained historical snapshot carries the same labels with old values. A live row
    # that went stale was hidden by it: the bare substring `| 114 |` matched the historical
    # "legacy broad count" row while the live row said 128. The historical block of
    # these fixtures also repeats every live label with the CORRECT value, so only a check
    # that reads the first row of a label is red on a stale live row.
    state_rows = (("Product modules", f"**{MODULES} wired**"),
                  ("Connector dirs", f"**{CONN_DIRS}** ({WITH_GO} with Go code)"),
                  ("Integrations", f"**{INTEGRATIONS}**"),
                  ("In-proc kind aliases", str(KINDS)))
    state_history = (("Product modules", f"31 dirs / **{MODULES} wired**"),
                     ("In-proc kind aliases (legacy broad count)", str(KINDS)),
                     ("Compliance frameworks", f"**{CATALOGS}**"),
                     ("Deny-closed enforcement points", f"**{ENFORCEMENT}**"))
    def state_fixture(edit=None, drop=None):
        """edit=(label, value) replaces a live row, or adds one for a snapshot-only label."""
        live = {label: value for label, value in state_rows if label != drop}
        if edit:
            live[edit[0]] = edit[1]
        return ("| Metric | Value | Method |\n|---|---|---|\n"
                + "".join(f"| {label} | {value} | x |\n" for label, value in live.items())
                + "\n## Historical snapshot — retained unchanged\n\n"
                + "".join(f"| {label} | {value} | x |\n" for label, value in state_rows + state_history))
    expect_green("state block current", lambda: check_state_block(state_fixture()))
    for label, _ in state_rows + state_history[2:]:
        expect_red(f"state live row '{label}' stale, snapshot repeats the right value",
                   lambda label=label: check_state_block(state_fixture(edit=(label, "999"))))
    expect_red("state live kind row carries extra text",
               lambda: check_state_block(state_fixture(edit=("In-proc kind aliases", f"{KINDS} (all)"))))
    expect_red("state live kind row missing, snapshot has another label",
               lambda: check_state_block(state_fixture(drop="In-proc kind aliases") .replace(
                   "| In-proc kind aliases | " + str(KINDS) + " | x |\n", "")))
    # no private catalog in a Community tree: that row is skipped, not compared with zero
    measured_catalogs, CATALOGS = CATALOGS, None
    expect_green("state compliance row skipped without a catalog measurement",
                 lambda: check_state_block(state_fixture(edit=("Compliance frameworks", "999"))))
    CATALOGS = measured_catalogs

    context_rows = (("Connector directories", CONN_DIRS), ("In-process source kind aliases", SRC_KINDS),
                    ("In-process source directories", SRC_DIRS), ("Out-of-process plugin binaries", PLUGINS),
                    ("Output connector dirs", OUTPUT), ("Identity roster providers", ROSTER),
                    ("Content source dirs", CONTENT), ("Live content source dirs", CONTENT_LIVE),
                    ("Contract/lib dirs", LIBS), ("Go integration capabilities", INTEGRATIONS),
                    ("Non-Go dirs", NONGO))
    context_phrase = (f"23 numbered capability modules ({MODULES} wired Go module packages) and "
                      f"{CONN_DIRS} connector directories: {SRC_KINDS} in-process source kind aliases across "
                      f"{SRC_DIRS} source directories, {PLUGINS} out-of-process plugin binaries, {OUTPUT} output "
                      f"connector dirs, {ROSTER} identity roster providers, {CONTENT} content sources "
                      f"({CONTENT_LIVE} live), {LIBS} contract/library dirs. The parser inventory contains {WITH_GO} "
                      f"Go directories; the public integration count is {INTEGRATIONS} after excluding the {LIBS} "
                      f"libraries and `interop`.\n\nThe live docs-site catalog has {MODULES} wired module rows.\n")
    def context_fixture(edit=None, drop=None, phrase=context_phrase, history=""):
        rows = {label: value for label, value in context_rows if label != drop}
        if edit:
            rows[edit[0]] = edit[1]
        return ("## Summary\n\n" + "".join(f"| {label} | {value} | x |\n" for label, value in rows.items())
                + "\n## Canonical Public Phrasing\n\n" + phrase + history)
    expect_green("connector context current", lambda: check_connectors_context(context_fixture()))
    expect_green("connector context sentence wrapped over lines", lambda: check_connectors_context(
        context_fixture(phrase=context_phrase.replace(", ", ",\n"))))
    for label, _ in context_rows:
        expect_red(f"connector context row '{label}' stale",
                   lambda label=label: check_connectors_context(context_fixture(edit=(label, "999"))))
    expect_red("connector context row missing", lambda: check_connectors_context(
        context_fixture(drop="In-process source directories")))
    for what, old, new in (("kinds", f"{SRC_KINDS} in-process", f"{SRC_KINDS + 6} in-process"),
                           ("integration count", f"integration count is {INTEGRATIONS}", "integration count is 999"),
                           ("module packages", f"({MODULES} wired Go", "(999 wired Go"),
                           ("catalog module rows", f"has {MODULES} wired module rows", "has 999 wired module rows")):
        expect_red(f"connector context phrasing {what} stale", lambda old=old, new=new: check_connectors_context(
            context_fixture(phrase=context_phrase.replace(old, new))))
    expect_red("connector context stale phrasing hidden by a correct copy elsewhere", lambda: check_connectors_context(
        context_fixture(phrase=context_phrase.replace(f"({MODULES} wired Go", "(999 wired Go"),
                        history="\n## History\n\n" + context_phrase)))
    expect_red("connector context figure matched inside a longer number", lambda: check_connectors_context(
        context_fixture(phrase=context_phrase.replace(f"and {CONN_DIRS} connector", f"and 9{CONN_DIRS} connector"))))
    expect_red("sidebar locale deleted", lambda: check_sidebar_block("t",
        '"Overview — the 30 modules": {\n    "es": "los 30", "de": "die 30", "ja": "30個", "ru": "30", "zh-CN": "30 个"\n  }'))
    expect_red("sidebar zh key", lambda: check_sidebar_block("t",
        '"Overview — the 30 modules": {\n    "es": "los 30", "de": "die 30", "fr": "les 30", "ja": "30個", "ru": "30", "zh-CN": "30 个"\n  }\n  "Other": { "zh": "x" }'))

    retirement = "<!-- counts-gate: retired-launch-reel-v1 -->"
    banner = "> # ⛔ EL REEL DEL 28-08 NO SE PUBLICA · RETIRADO EL 2026-08-29"
    archived = dict(EXPECT, modules=31, integrations=159, catalogs=26, enforcement=4)
    if video_counts(banner + "\n" + retirement) != archived:
        print("selftest FAIL: retired reel did not select its frozen census")
        sys.exit(1)
    if video_counts(banner) != EXPECT:
        print("selftest FAIL: reel without retirement policy did not select live census")
        sys.exit(1)
    expect_red("retirement policy without publication ban", lambda: video_counts(retirement))
    expect_red("unknown retirement policy version", lambda: video_counts(banner + "\n" + retirement.replace("v1", "v2")))
    expect_red("mixed retirement policy versions", lambda: video_counts(banner + "\n" + retirement + "\n" + retirement.replace("v1", "v2")))
    expect_green("retired spelled census", lambda: check_spelled("t", "f.srt",
        "Thirty-one modules. A hundred and fifty-nine integrations. Twenty-six framework catalogs.",
        require=("modules", "integrations", "catalogs"), require_langs=("en",), expected=archived))
    expect_red("retired spelled count drift", lambda: check_spelled("t", "f.srt",
        "Thirty-two modules.", expected=archived))

    good_inputs = {"design/launch-video/reel.html": "aa"}
    digest = inputs_digest(good_inputs)
    def man(out_sha="bb", frm=None):
        outs = {p: {"sha256": out_sha, "from": frm or digest} for req in MANIFEST_REQUIRED.values() for p in req}
        return {"sections": {s: {"inputs": good_inputs, "inputsDigest": digest,
                                 "outputs": {p: outs[p] for p in MANIFEST_REQUIRED[s]}}
                             for s in MANIFEST_REQUIRED}}
    hashes = {"design/launch-video/reel.html": "aa"}
    hash_ok = lambda p: hashes.get(p, "bb")
    expect_green("manifest coherent", lambda: check_manifest("t", man(), hash_ok))
    expect_red("manifest tampered output", lambda: check_manifest("t", man(out_sha="TAMPERED"), hash_ok))
    expect_red("manifest stale derivation", lambda: check_manifest("t", man(frm="olddigest"), hash_ok))
    expect_red("manifest input drift", lambda: check_manifest("t", man(), lambda p: "CHANGED" if p.endswith("reel.html") else "bb"))

    expect_green("exact digits", lambda: check_units("t", "f.md", "**30 modules**, 157 integrations, 26 framework catalogs, 4 deny-closed enforcement points"))
    expect_green("ja counters", lambda: check_units("t", "f.md", "30個のモジュール、157件の統合、26 のフレームワークカタログ"))
    expect_green("spelled canon", lambda: check_spelled("t", "f.srt",
        # language-data-begin: localized sample sentence of the gate's own self-test
        "Thirty modules. A hundred and fifty-seven integrations. Twenty-six framework catalogs. Treinta módulos. Ciento cincuenta y siete integraciones. Veintiséis catálogos de marcos."))
        # language-data-end
    # The feminine agreement the 161 count forced into the ES VO ("ciento sesenta y una
    # integraciones"): es_words must ACCEPT it, not demand ungrammatical "un integraciones".
    # Asserted directly because the fixture canon (157) ends in seven, not one.
    if not re.search(es_words(161) + r"\s+integraciones", "ciento sesenta y una integraciones"):
        print("selftest FAIL: es_words(161) rejects the feminine 'una integraciones'")
        sys.exit(1)
    print("selftest ok: es feminine una accepted")
    expect_green("allowlisted waiver", lambda: check_units("t", allowlisted_waiver, f"the old '41 console views' figure <!-- {WAIVER} -->"))
    expect_green("module dirs metric untouched", lambda: check_units("t", "f.md", "31 module dirs"))
    catalog = ("| [Sessions](/reference/modules/ii-sessions/) | live | Work |\n"
               "| Skills (Olivares AI Engineer) | live | Manage |\n"
               "| Compliance (Olivares AI Business) | live | Evidence |\n")
    expect_green("catalog counts Community links and paid edition labels",
                 lambda: check_module_catalog_rows("t", "overview.md", catalog, 3))
    expect_red("catalog rejects an omitted paid row",
               lambda: check_module_catalog_rows("t", "overview.md", catalog.splitlines()[0], 3))
    expect_red("catalog does not count unlabelled unlinked rows",
               lambda: check_module_catalog_rows("t", "overview.md", catalog.replace(" (Olivares AI Engineer)", ""), 3))
    expect_green("selectable modules match their own roster", lambda: check_units("t", "f.md", "30 selectable modules"))
    expect_red("selectable module count drifts", lambda: check_units("t", "f.md", "31 selectable modules"))
    expect_green("paths canon, all seven nouns", lambda: check_units("t", "f.md",
        "(54 core paths) · **54 paths core** · (54 Core-Paths) · **54 chemins de cœur** · "
        "**54 のコアパス** · **54 базовых пути** · **54 条核心路径**"))
    expect_green("paths claimed at BOTH sites", lambda: require_digit_claim(
        "t", "reference/index.md", "row: (54 core paths)\nprose: describes **54 core paths**.",
        "paths", minimum=2))
    #: a docs-site page states the count through the build-time token, never as a number.
    # A CORRECT number is refused too (it is wrong at the next API change), in every language.
    expect_red("hand-kept core-path count, even the correct one", lambda: forbid_hand_kept_paths(
        "t", "f.md", "The contract describes **54 core paths**."))
    expect_red("hand-kept core-path count, zh", lambda: forbid_hand_kept_paths(
        "t", "f.md", "该契约描述 **54 条核心路径**。"))
    expect_red("hand-kept core-path count, rendered form", lambda: forbid_hand_kept_paths(
        "t", "f.md", "The stable core REST surface — 54 paths rendered from the product's own OpenAPI 3.1 contract."))
    expect_green("core-path count through the token", lambda: forbid_hand_kept_paths(
        "t", "f.md", "The contract describes **{{core-paths}} core paths**, not the {{core-paths}}-path beta."))
    for name, spelling in (("singular", "{{core-path}}"), ("spaced", "{{ core-paths }}"), ("underscore", "{{core_paths}}")):
        expect_red(f"malformed core-path token, {name}", lambda spelling=spelling: forbid_hand_kept_paths(
            "t", "f.md", f"The contract describes **{spelling} core paths**."))
    expect_green("beta module paths are not a hand-kept core count", lambda: forbid_hand_kept_paths(
        "t", "f.md", "the beta document publishes 654 module paths"))
    expect_red("token at only ONE of the two sites", lambda: require_core_paths_token(
        "t", "reference/index.md", "row: ({{core-paths}} core paths)\nprose: describes core paths.", minimum=2))
    expect_red("token replaced by a number at a site", lambda: require_core_paths_token(
        "t", "reference/index.md", "row: ({{core-paths}} core paths)\nprose: describes **54 core paths**.", minimum=2))
    expect_green("token at BOTH sites", lambda: require_core_paths_token(
        "t", "reference/index.md", "row: ({{core-paths}} core paths)\nprose: describes **{{core-paths}} core paths**.", minimum=2))
    # Subset prose below the floor stays legal: "three core paths handle auth" is a true
    # sentence about a subset, and only the canonical magnitude carries the wrong-count trap.
    expect_green("low paths count is subset prose", lambda: check_units("t", "f.md", "three of them, 3 core paths, handle auth"))
    # The beta module contract is a DIFFERENT document with its own count: matching a bare
    # "paths" would have made these two collide and swap without a word.
    expect_green("beta module paths are not this metric", lambda: check_units("t", "f.md", "the beta document publishes 24 module paths"))

    # ── the enforcement census, hermetically ────────────────────────────────────────────
    # These fixtures exist because the counter that replaced `os.path.isfile` was itself
    # only ever seen returning 4. A gate whose new half nothing exercises is a gate on
    # trust. `proven_seams` REFUSES (sys.exit) rather than appending to `failures`, so it
    # needs its own two expectations.
    import shutil, tempfile
    def expect_count(name, census_body, test_body, want):
        d = tempfile.mkdtemp(prefix="cpc-census-")
        try:
            os.makedirs(os.path.join(d, "pkg"))
            for stem in ("seam.go", "seam_test.go"):
                with open(os.path.join(d, "pkg", stem), "w", encoding="utf-8") as fh:
                    fh.write(test_body if stem.endswith("_test.go") else "package pkg\n")
            cpath = os.path.join(d, "census.tsv")
            with open(cpath, "w", encoding="utf-8") as fh:
                fh.write(census_body)
            got = proven_seams(cpath, d)
            if got != want:
                print(f"selftest FAIL: census fixture '{name}' counted {got}, want {want}")
                sys.exit(1)
            print(f"selftest ok: census {name} -> {got}")
        finally:
            shutil.rmtree(d, ignore_errors=True)
    def expect_refusal(name, census_body, missing=None):
        d = tempfile.mkdtemp(prefix="cpc-census-")
        try:
            os.makedirs(os.path.join(d, "pkg"))
            for stem in ("seam.go", "seam_test.go"):
                if stem != missing:
                    with open(os.path.join(d, "pkg", stem), "w", encoding="utf-8") as fh:
                        fh.write(PROOF if stem.endswith("_test.go") else "package pkg\n")
            cpath = os.path.join(d, "census.tsv")
            with open(cpath, "w", encoding="utf-8") as fh:
                fh.write(census_body)
            try:
                proven_seams(cpath, d)
            except SystemExit as exc:
                if missing is not None and exc.code != 2:
                    raise
                print(f"selftest ok: census {name} -> refused")
                return
            print(f"selftest FAIL: census fixture '{name}' was accepted; it must refuse")
            sys.exit(1)
        finally:
            shutil.rmtree(d, ignore_errors=True)

    ROW = "pkg/seam.go\tpkg/seam_test.go\t^func TestX\\(\tmust deny\tX"
    PROOF = 'package pkg\n\nfunc TestX(t *testing.T) {\n\tif ok {\n\t\tt.Fatal("must deny")\n\t}\n}\n'
    expect_count("intact proof counts", ROW + "\n", PROOF, 1)
    expect_count("no trailing newline still counts", ROW, PROOF, 1)
    expect_count("name kept, body gutted", ROW + "\n",
                 'package pkg\n\nfunc TestX(t *testing.T) {\n\t_ = t\n}\n', 0)
    expect_count("assertion outside the named function", ROW + "\n",
                 'package pkg\n\nfunc TestX(t *testing.T) {\n}\n\nfunc TestY(t *testing.T) {\n\tt.Fatal("must deny")\n}\n', 0)
    expect_count("t.Log is not an assertion", ROW + "\n",
                 'package pkg\n\nfunc TestX(t *testing.T) {\n\tt.Log("must deny")\n}\n', 0)
    expect_count("truncated function has no body to trust", ROW + "\n",
                 'package pkg\n\nfunc TestX(t *testing.T) {\n\tt.Fatal("must deny")\n', 0)
    expect_count("longer name is not this proof", "pkg/seam.go\tpkg/seam_test.go\t^func TestX\\(\tmust deny\tX\n",
                 'package pkg\n\nfunc TestXExtra(t *testing.T) {\n\tt.Fatal("must deny")\n}\n', 0)
    expect_refusal("missing seam", ROW + "\n", "seam.go")
    expect_refusal("missing proof", ROW + "\n", "seam_test.go")
    expect_refusal("empty census", "# only a comment\n")
    expect_refusal("four fields", "a\tb\tc\td\n")
    expect_refusal("six fields (a stray tab)", "a\tb\tc\td\te\tf\n")
    expect_refusal("trailing tab", "a\tb\tc\td\te\t\n")
    expect_refusal("duplicate seam", ROW + "\n" + "pkg/seam.go\tother_test.go\t^func TestZ\\(\tz\tZ\n")
    expect_refusal("duplicate proof", ROW + "\n" + "pkg/other.go\tpkg/seam_test.go\t^func TestX\\(\tmust deny\tOther\n")
    # ── the contract derivation: it must REFUSE, never answer zero ──────────────────────
    # A vanished or emptied `paths` object derives 0, and 0 is under every floor — the gate
    # would print OK over a claim with nothing behind it. Same shape as the census refusals
    # above, and it needs its own fixtures for the same reason: `openapi_paths` exits rather
    # than appending to `failures`, so no red fixture elsewhere can reach it.
    def expect_paths(name, body, want):
        d = tempfile.mkdtemp(prefix="cpc-openapi-")
        try:
            p = os.path.join(d, "openapi.json")
            with open(p, "w", encoding="utf-8") as fh:
                fh.write(body)
            got = openapi_paths(p)
            if got != want:
                print(f"selftest FAIL: contract fixture '{name}' counted {got}, want {want}")
                sys.exit(1)
            print(f"selftest ok: contract {name} -> {got}")
        finally:
            shutil.rmtree(d, ignore_errors=True)
    def expect_paths_refusal(name, body):
        d = tempfile.mkdtemp(prefix="cpc-openapi-")
        try:
            p = os.path.join(d, "openapi.json")
            if body is not None:
                with open(p, "w", encoding="utf-8") as fh:
                    fh.write(body)
            try:
                openapi_paths(p)
            except SystemExit:
                print(f"selftest ok: contract {name} -> refused")
                return
            print(f"selftest FAIL: contract fixture '{name}' was accepted; it must refuse")
            sys.exit(1)
        finally:
            shutil.rmtree(d, ignore_errors=True)

    expect_paths("two paths count two", '{"paths": {"/a": {"get": {}}, "/b": {"post": {}}}}', 2)
    expect_paths_refusal("empty paths object", '{"paths": {}}')
    expect_paths_refusal("paths key absent", '{"info": {"title": "x"}}')
    expect_paths_refusal("paths is a list, not a map", '{"paths": ["/a", "/b"]}')
    expect_paths_refusal("unparseable contract", '{"paths": {')
    expect_paths_refusal("contract file missing", None)

    print("selftest OK — every red case is red, every green case is green")
    sys.exit(0)

if SELFTEST:
    selftest()

print(f"derived: modules={MODULES} integrations={INTEGRATIONS} ({CONN_DIRS} dirs, {WITH_GO} with Go, {LIBS} libraries) "
      f"paths={PATHS} "
      f"catalogs={CATALOGS} enforcement={ENFORCEMENT} kinds={KINDS}")

# ═══ surface 1: README family (10 languages, hardcoded digits, identical structure) ══════
README_FAMILY = ["README.md", "docs/i18n/README.es.md", "docs/i18n/README.de.md", "docs/i18n/README.fr.md",
                 "docs/i18n/README.ja.md", "docs/i18n/README.ru.md", "docs/i18n/README.zh.md",
                 "docs/i18n/README.uk.md", "docs/i18n/README.ko.md", "docs/i18n/README.pt.md"]
# The spelled enforcement claim, per locale, REQUIRED — and keyed by the MEASURED count,
# not hardcoded to four. This table used to be seven literals saying "four", which meant
# the seven front pages spell the number as a WORD, check_units only matches (\d+), and so
# NOTHING here compared the published claim against the measurement: had the count fallen
# to three, this gate would have gone on demanding "four deny-closed enforcement points"
# and the READMEs would have shipped green stating a number the tree no longer supported.
# An honest counter behind a literal table is still a coincidence.
#
# Only counts with a vetted sentence in all seven languages are listed. 1 and 0 are absent
# ON PURPOSE and fail loudly below: they cross a grammatical-number boundary (EN point/
# points, ES un/dos, DE Point/Points, FR singular/plural agreement, RU one/two forms of the noun), and the
# copy needs a human, not a numeral substituted into a plural sentence. A count nobody has
# written a correct sentence for must not ship.
# Each locale lists EVERY wording the claim is made in, because each front page states it
# TWICE — once in the "Deny-closed checks" bullet and once in the Security paragraph — and
# fr/ru word the two differently (measured: the other five reuse one wording). ALL forms
# for the measured count must be present, and NO form of any other count may appear. A
# single required phrase would have let a session update the bullet, leave a stale "quatre"
# in the table row, and still pass: the gate would have found what it was looking for and
# stopped looking. It is the same defect as counting a file and calling it a posture.
ENFORCEMENT_PHRASE = {
    "README.md": {
        4: [r"four deny-closed enforcement points"],
        3: [r"three deny-closed enforcement points"],
        2: [r"two deny-closed enforcement points"],
    },
    # language-data-begin: the Spanish and French wording the enforcement claim must have
    "docs/i18n/README.es.md": {
        4: [r"cuatro puntos de aplicación deny-closed"],
        3: [r"tres puntos de aplicación deny-closed"],
        2: [r"dos puntos de aplicación deny-closed"],
    },
    "docs/i18n/README.de.md": {
        4: [r"vier deny-closed Enforcement Points"],
        3: [r"drei deny-closed Enforcement Points"],
        2: [r"zwei deny-closed Enforcement Points"],
    },
    "docs/i18n/README.fr.md": {
        4: [r"quatre points d'application fermés par défaut \(deny-closed\)",
            r"quatre points d'application deny-closed"],
        3: [r"trois points d'application fermés par défaut \(deny-closed\)",
            r"trois points d'application deny-closed"],
        2: [r"deux points d'application fermés par défaut \(deny-closed\)",
            r"deux points d'application deny-closed"],
    },
    # language-data-end
    "docs/i18n/README.ja.md": {
        4: [r"4\s*つの\s*deny-closed\s*エンフォースメントポイント"],
        3: [r"3\s*つの\s*deny-closed\s*エンフォースメントポイント"],
        2: [r"2\s*つの\s*deny-closed\s*エンフォースメントポイント"],
    },
    "docs/i18n/README.ru.md": {
        4: [r"четыре закрытые по умолчанию \(deny-closed\) точки принуждения",
            r"четыре deny-closed точки принуждения"],
        3: [r"три закрытые по умолчанию \(deny-closed\) точки принуждения",
            r"три deny-closed точки принуждения"],
        2: [r"две закрытые по умолчанию \(deny-closed\) точки принуждения",
            r"две deny-closed точки принуждения"],
    },
    "docs/i18n/README.zh.md": {
        4: [r"四个\s*deny-closed\s*执行点"],
        3: [r"三个\s*deny-closed\s*执行点"],
        2: [r"两个\s*deny-closed\s*执行点"],
    },
    "docs/i18n/README.uk.md": {
        4: [r"чотири deny-closed точки застосування"],
        3: [r"три deny-closed точки застосування"],
        2: [r"дві deny-closed точки застосування"],
    },
    "docs/i18n/README.ko.md": {
        4: [r"4\s*개의\s*deny-closed\s*시행\s*지점"],
        3: [r"3\s*개의\s*deny-closed\s*시행\s*지점"],
        2: [r"2\s*개의\s*deny-closed\s*시행\s*지점"],
    },
    "docs/i18n/README.pt.md": {
        4: [r"quatro pontos de aplicação deny-closed"],
        3: [r"três pontos de aplicação deny-closed"],
        2: [r"dois pontos de aplicação deny-closed"],
    },
}
# ── C10-06: the figure that lives INSIDE an already rendered SVG ─────────────────────
#
# ⛔ WHY THIS BLOCK EXISTS. «FRAMEWORKS · 8 MAPPED» is labeled inside three diagrams
#    that appear in the launch material, and until today **no gate looked at it**: this script
#    scanned the seven READMEs and nothing else. A public figure inside an image is the one that ages
#    most, because it appears in no prose `grep` and nobody rereads it when the code changes.
#
# ⚠ AND THIS GATE DOES NOT ADJUDICATE: IT REFUSES. The engine catalog declares CATALOGS frameworks
#    (`modules/compliance/frameworks.go`, top-level entries); the label says something else.
#    **I do not know which of the two questions the label answers**: «declared frameworks» and «frameworks
#    with complete control mapping» are different figures and both are legitimate. Choosing one here
#    would be fabricating a tie, which is the defect this campaign already paid for once. So the
#    gate shows both and stops; a person decides, and what they decide is written down.
FRAMEWORK_DIAGRAMS = [
    "design/launch-video/assets/diagrams/04-activity-to-evidence.svg",
    "design/logo-olivaresai-01-resources/06-OUTPUT/P04-diagrams/04-activity-to-evidence-dark.svg",
    "design/logo-olivaresai-01-resources/06-OUTPUT/P04-diagrams/04-activity-to-evidence-light.svg",
]
FRAMEWORK_LABEL = re.compile(r"FRAMEWORKS\s*[·.\u00b7]\s*(\d+)\s*MAPPED", re.I)

def check_framework_diagrams(paths=None, waiver=None):
    """The frameworks label of the diagrams, checked against the derived catalog.

    `waiver` allows declaring IN WRITING that the label measures something else; while none exists, a
    discrepancy is red. An empty waiver does not count: it has to say WHAT the label measures."""
    if CATALOGS is None:
        return
    paths = FRAMEWORK_DIAGRAMS if paths is None else paths
    present = [p for p in paths if os.path.isfile(p)]
    if not present:
        # The diagrams are design material and may be absent from an exported tree. Their absence is
        # NOT a green: it means nothing can be looked at here, and that is said.
        print("check-public-counts: (framework diagrams absent from this tree; not measured)")
        return
    for p in present:
        text = rd(p)
        m = FRAMEWORK_LABEL.search(text)
        if not m:
            fail("diagrams", f"{p} no longer labels «FRAMEWORKS · N MAPPED» — a public count that "
                             "disappears is as misleading as an incorrect one; if the diagram changed, "
                             "update FRAMEWORK_LABEL in this check")
            continue
        labeled = int(m.group(1))
        if waiver:
            # A waiver does NOT silence: it is PRINTED on every run, with its reason. A permission that
            # nobody rereads is like having no gate, only with a clear conscience.
            print(f"check-public-counts: ⚠ diagram {os.path.basename(p)} labels {labeled} "
                  f"frameworks, with a declared waiver — {waiver}")
            continue
        if labeled != CATALOGS:
            fail("diagrams", f"{p} labels {labeled} frameworks, but the engine catalog declares "
                             f"{CATALOGS} (private compliance.catalog.json frameworks). This check cannot choose: declared frameworks and fully mapped frameworks "
                             f"measure different things. Correct the diagram, or document "
                             f"what the label measures and pass it as a waiver to check_framework_diagrams.")

# ⛔ DECLARED WAIVER, with its measurement, because the right figure is a PRODUCT decision.
#
# RE-MEASURED on 2026-08-17 over `modules/compliance/frameworks.go`, and the PREVIOUS measurement in this
# same comment does not hold. It said «23 frameworks with mapped controls; the other 3 declared and
# unmapped», and **no natural definition gives 23**. Counting by brace-matched blocks:
#
#     26  DECLARED  (top-level entries; this is what this gate derives as CATALOGS)
#     26  with AT LEAST one mapped control  ⇒ NO framework is unmapped
#     18  with ALL their controls mapped
#      8  with some control lacking `Capabilities`, and that is 17 controls in total:
#         nist_ai_rmf 1/14 · iso_42001 2/13 · nist_ai_600_1 3/12 · cisa_ai_data_security 1/10
#         csa_aicm 5/18 · llm_top10 1/10 · pci_dss_401_ai 3/11 · ferpa 1/7
#
# ⛔ It matters because the work that hung from that 23 («complete the three mappings») DOES NOT EXIST: there
#    are no three unmapped frameworks. What there is are 17 CONTROLS without capabilities spread over eight
#    frameworks, which is another task and of another size.
#
# The label goes from 8 to 26, which is the figure ALL the other public surfaces already declare and
# this gate verifies. With that the block passes on its own merits and the waiver is no longer needed.
#
# ⚠ DECLARED RESIDUE, and it is a product one: the label word is MAPPED, and in its strict reading
#   («frameworks with EVERYTHING mapped») the figure would be 18, not 26. 26 is «declared/with mapping». Both
#   are defensible and the choice is a public claim that neither a gate nor this session decides: it stays
#   escalated with this measure, which is better than the one that escalated it the first time.
check_framework_diagrams()

for f in README_FAMILY:
    if not os.path.isfile(f):
        fail("readme", f"{f} missing — the 10-language README family is a public invariant")
        continue
    text = rd(f)
    require_nonempty("readme", f, text, 4000)
    check_units("readme", f, text)
    check_hedges("readme", f, text)
    # The front page of Olivares AI Community states the counts of what this tree builds. The framework catalogs are
    # the Business Compliance Packs': a README that names them is still checked against the measurement (check_units),
    # but it is not required to name a paid edition's catalog.
    for metric in ("modules", "integrations"):
        require_digit_claim("readme", f, text, metric)
    flat_readme = norm(text)
    if ENFORCEMENT is not None:
        vetted = ENFORCEMENT_PHRASE[f].get(ENFORCEMENT)
        if vetted is None:
            fail("readme", f"{f}: the census proves {ENFORCEMENT} enforcement seams and no vetted "
                           f"sentence exists for that count — write the copy in all seven languages "
                           f"and add it to ENFORCEMENT_PHRASE; do not substitute a numeral")
        else:
            for form in vetted:
                if not re.search(form, flat_readme):
                    fail("readme", f"{f} does not state the measured enforcement count ({ENFORCEMENT}) "
                                   f"in the wording «{form}» — the census proves {ENFORCEMENT} seams, "
                                   f"so every place this page makes the claim must say {ENFORCEMENT}")
            # Every page makes the claim TWICE — the "Deny-closed checks" bullet and the
            # Security paragraph (measured across all ten). Requiring each
            # wording only ONCE would let a page keep a correct first mention and carry a
            # second one saying something else: the gate would find what it looked for and
            # stop looking, which is the same mistake as counting a file and calling it a
            # posture. Five locales reuse one wording for both sites, so count occurrences.
            sites = sum(len(re.findall(form, flat_readme)) for form in vetted)
            if sites < 2:
                fail("readme", f"{f} states the enforcement claim in {sites} place(s), expected the "
                               f"bullet AND the Security paragraph — a mention that vanished is as "
                               f"wrong as one that lies, and a second mention nobody checks is worse")
        for other, forms in ENFORCEMENT_PHRASE[f].items():
            if other == ENFORCEMENT:
                continue
            for form in forms:
                if re.search(form, flat_readme):
                    fail("readme", f"{f} still claims {other} enforcement points somewhere «{form}» "
                                   f"while the census proves {ENFORCEMENT} — a stale second mention is "
                                   f"as false as a stale first one")

# ═══ surface 2: org profile (ships with the public org) ═════════════════════════════════
ORG = ".github/org-profile/README.md"
if not os.path.isfile(ORG):
    fail("org-profile", f"{ORG} missing — the org profile is a public surface")
else:
    t = rd(ORG)
    require_nonempty("org-profile", ORG, t, 1000)
    check_units("org-profile", ORG, t)
    check_hedges("org-profile", ORG, t)
    for metric in ("modules", "integrations", "catalogs"):
        require_digit_claim("org-profile", ORG, t, metric)

# ═══ surface 3: docs-site — FULL live tree, dated roots excluded explicitly ═════════════
DOCS_ROOT = "docs-site/src/content/docs"
EXCLUDED_SEGMENTS = ("/2026-06/", "/adr/")
live_docs = []
for root, dirs, files in os.walk(DOCS_ROOT):
    for name in files:
        if not name.endswith((".md", ".mdx")):
            continue
        p = os.path.join(root, name).replace(os.sep, "/")
        if any(seg in p + "/" for seg in EXCLUDED_SEGMENTS):
            continue
        live_docs.append(p)
for p in sorted(live_docs):
    t = rd(p)
    check_units("docs-site", p, t)
    check_hedges("docs-site", p, t)
    forbid_hand_kept_paths("docs-site", p, t)

LOCALES = ["", "es/", "de/", "fr/", "ja/", "ru/", "zh/"]
for loc in LOCALES:
    ov = f"{DOCS_ROOT}/{loc}reference/modules/overview.md"
    if not os.path.isfile(ov):
        fail("docs-site", f"{ov} missing")
        continue
    check_module_catalog_rows("docs-site", ov, rd(ov), SELECTABLE_MODULES)
    wi = f"{DOCS_ROOT}/{loc}start/what-is-olivares-ai.md"
    if not os.path.isfile(wi):
        fail("docs-site", f"{wi} missing")
    else:
        require_nonempty("docs-site", wi, rd(wi), 2000)
        require_digit_claim("docs-site", wi, rd(wi), "integrations")
    # The API reference index states the core-path count THREE times — the capability-table row,
    # the prose sentence under it and the «not part of the stable core document» sentence
    # (, whose wording differs per locale and went unwatched) — in all seven languages.
    # Requiring it ONCE would let a session fix the sentence, leave a stale row above it, and
    # pass: the gate would find what it was looking for and stop looking. Since the
    # sites carry the token and the build fills the number in, so the count is required at
    # all three and may never be a number.
    ri = f"{DOCS_ROOT}/{loc}reference/index.md"
    if not os.path.isfile(ri):
        fail("docs-site", f"{ri} missing — the API reference index is a public surface in every locale")
    else:
        require_nonempty("docs-site", ri, rd(ri), 2000)
        require_core_paths_token("docs-site", ri, rd(ri), minimum=3)
    # The same count sits once in the quickstart, once in the honesty page and once in the
    # architecture overview of every locale; the claim over the whole text
    # survives a rewrap that hides it from the per-line check.
    for page in ("start/quickstart.md", "start/honesty-and-limits.md", "explanation/architecture/overview.md"):
        pp = f"{DOCS_ROOT}/{loc}{page}"
        if not os.path.isfile(pp):
            fail("docs-site", f"{pp} missing — it states the core-path count in every locale")
        else:
            require_core_paths_token("docs-site", pp, rd(pp))
    eu = f"{DOCS_ROOT}/{loc}explanation/eu-ai-act-evidence.md"
    if not os.path.isfile(eu):
        fail("docs-site", f"{eu} missing")
    else:
        require_nonempty("docs-site", eu, rd(eu), 2000)
        require_digit_claim("docs-site", eu, rd(eu), "catalogs")

astro = rd("docs-site/astro.config.mjs")
if f"Overview — the {SELECTABLE_MODULES} selectable modules" not in astro:
    fail("docs-site", f"astro.config.mjs sidebar label does not say 'the {SELECTABLE_MODULES} selectable modules'")
sidebar = {}
for locale in SIDEBAR_LOCALES:
    directory = "zh" if locale == "zh-CN" else locale
    path = f"docs-site/src/locales/{directory}.json"
    labels = locale_data(path)
    for label, translations in labels.items():
        if (not isinstance(translations, dict) or
                any(not isinstance(value, str) for value in translations.values())):
            blind(f"UNVERIFIED check-public-counts: locale data {path} must contain translation maps")
        sidebar.setdefault(label, {}).update(translations)
check_sidebar_block("docs-site", json.dumps(sidebar, ensure_ascii=False, indent=2))

# ═══ surface 4: docs/trust + STATE.md + AGENTS.md ═══════════════════════════════════════
TRUST_REQUIRED = ["docs/trust/README.md", "docs/trust/questionnaire-answer-bank.md",
                  "docs/trust/i18n-roadmap.md", "docs/trust/reference-architecture.md",
                  "docs/trust/one-pager.md"]
for p in TRUST_REQUIRED:
    if not os.path.isfile(p):
        fail("trust", f"{p} missing — the trust package is a public evaluation surface")
trust_files = sorted(glob.glob("docs/trust/*.md"))
if not trust_files:
    fail("trust", "docs/trust/ has no markdown at all")
for p in trust_files:
    t = rd(p)
    check_units("trust", p, t)
    check_hedges("trust", p, t)
    for i, line in enumerate(t.splitlines(), 1):
        if re.search(r"\b1[47][ -]framework", line) or re.search(r"\b1[47] frameworks", line):
            fail("trust", f"{p}:{i} pre-26 framework-catalog count — «{line.strip()[:80]}»")
if os.path.isfile("docs/trust/reference-architecture.md"):
    if not re.search(rf"core \+ (?:{MODULES} )?modules", rd("docs/trust/reference-architecture.md")):
        fail("trust", f"reference-architecture.md diagram must say 'core + modules' or 'core + {MODULES} modules'")

if AGENT_STATE:
    check_state_block(rd(AGENT_STATE), AGENT_STATE)
    connectors_context = os.path.join(os.path.dirname(AGENT_STATE), "CONNECTORS.md")
    if os.path.isfile(connectors_context):
        check_connectors_context(rd(connectors_context), connectors_context)
    else:
        fail("connectors-context", f"{connectors_context} missing — the connector context the agents read")
elif os.path.isdir("docs/ai-context"):
    fail("state", "agent state snapshot missing")
else:
    # the curated public export drops docs/ai-context wholesale — absence of the DIR is
    # the curation working; absence of the FILE with the dir present is a real hole
    curated_absence("state", "docs/ai-context", "docs/ai-context (absent: curated export)")

if os.path.isfile("AGENTS.md"):
    check_units("agents-md", "AGENTS.md", rd("AGENTS.md"), ("modules",))

if not os.path.isfile("ARCHITECTURE.md"):
    fail("architecture", "ARCHITECTURE.md missing — the public architecture overview")
else:
    check_units("architecture", "ARCHITECTURE.md", rd("ARCHITECTURE.md"))
    check_hedges("architecture", "ARCHITECTURE.md", rd("ARCHITECTURE.md"))

if os.path.isfile("connectors/README.md"):
    check_connectors_readme(rd("connectors/README.md"))
else:
    fail("connectors-readme", "connectors/README.md missing — the Apache tree's front door")

# ═══ surface 5: docs/launch (blocked from the public export; hub-only) ══════════════════
if os.path.isdir("docs/launch"):
    LAUNCH_FORBIDDEN = [r"\b28 modules", r"28-module", r"\b29 modules", r"~\s?109", r"roughly 109",
                        r"\b97 (?:of|are|wired|bootstrapped|connectors)", r"~\s?18\b",
                        r"1[47]-framework", r"\b1[47] (?:framework|compliance)",
                        r"\b25 framework", r"~\s?140", r"more than 12[0-9]", r"more than 13[0-9]",
                        r"\d+ console views",
                        r"(?:each|every)\b[^.\n]{0,60}wired activation path"]
    for p in sorted(glob.glob("docs/launch/*.md")):
        t = rd(p)
        for i, raw in enumerate(t.splitlines(), 1):
            if WAIVER in raw:
                continue  # allowlist validity is enforced inside check_units
            line = norm(raw)
            for fb in LAUNCH_FORBIDDEN:
                if re.search(fb, line):
                    fail("launch", f"{p}:{i} stale marker /{fb}/ — «{line.strip()[:80]}»")
        check_units("launch", p, t)
        check_hedges("launch", p, t)
    lr = rd(LAUNCH_INDEX) if LAUNCH_INDEX else ""
    if not lr:
        fail("launch", "launch package index missing")
    else:
        for metric in ("modules", "integrations", "catalogs", "enforcement"):
            require_digit_claim("launch", LAUNCH_INDEX, lr, metric)
else:
    curated_absence("launch", "docs/launch", "docs/launch (absent: curated export)")

# ═══ surface 6: the launch video family — sources AND rendered masters ══════════════════
if os.path.isdir("design/launch-video"):
    video = video_counts(rd("design/launch-video/README.md"))
    modules, integrations, catalogs, enforcement = (video[k] for k in
        ("modules", "integrations", "catalogs", "enforcement"))
    reel = rd("design/launch-video/reel.html")
    m = re.search(r"const data = \[(.*?)\];", reel)
    if not m:
        fail("video", "reel.html: scene-13 data literal not found (did the scene change? update this gate)")
    else:
        pairs = re.findall(r'\["([^"]+)", "([^"]+)"\]', m.group(1))
        want = {"modules": str(modules), "integrations": str(integrations),
                "framework catalogs": str(catalogs), "enforcement points": str(enforcement)}
        if catalogs is None:
            del want["framework catalogs"]
        got = {label: value for value, label in pairs}
        for label, value in want.items():
            if got.get(label) != value:
                fail("video", f"reel.html scene 13 shows {got.get(label)!r} {label} (measured: {value})")
    catalog_pattern = str(catalogs) if catalogs is not None else r"[0-9]+"
    tuple_re = rf"{modules} modules · {integrations} integrations · {catalog_pattern} framework catalogs · {enforcement} enforcement points"
    if not re.search(tuple_re, rd("design/launch-video/SCRIPT.md")):
        fail("video", f"SCRIPT.md lacks the canonical tuple «{tuple_re}»")
    if not re.search(rf"\({modules} / {integrations} / {catalog_pattern} / {enforcement}", rd("design/launch-video/README.md")):
        fail("video", f"launch-video/README.md honesty rule is not ({modules} / {integrations} / {catalogs} / {enforcement}, …)")
    VO_FILES = ["design/launch-video/PROMPTS.md", "design/launch-video/subtitles.cjs",
                "design/launch-video/locales/es.json",
                *sorted(glob.glob("design/launch-video/out/*.srt")),
                *sorted(glob.glob("design/launch-video/out/*.vtt"))]
    if len(VO_FILES) < 7:
        fail("video", f"expected PROMPTS + subtitles.cjs + Spanish locale + 4 srt/vtt, found {len(VO_FILES)} — a missing subtitle file hides a claim")
    for p in VO_FILES:
        subtitle = p.endswith((".srt", ".vtt"))
        langs = ("en",) if ".en." in p else ("es",) if ".es." in p else ("en", "es")
        check_spelled("video", p, rd(p),
                      require=("modules", "integrations", "catalogs") if subtitle else (),
                      require_langs=langs, expected=video)
    check_spelled("video", "design/launch-video/SCRIPT.md", rd("design/launch-video/SCRIPT.md"), expected=video)

    MF = "design/launch-video/out/render-manifest.json"
    if not os.path.isfile(MF):
        fail("video", f"{MF} missing — re-run render.cjs, derive.cjs and subtitles.cjs so provenance is recorded")
    else:
        check_manifest("video", json.loads(rd(MF)),
                       lambda p: sha256_file(p) if os.path.isfile(p) else None)
else:
    curated_absence("video", "design/launch-video", "design/launch-video (absent: curated export)")

# ═══ surface 7: the assets ledger — its LATEST counts declaration is live ═══════════════
LEDGER = "design/ASSETS-LEDGER.md"
if os.path.isfile(LEDGER):
    decls = re.findall(r"\*\*\d+ modules? · [^*]*\*\*", rd(LEDGER))
    if not decls:
        fail("ledger", f"{LEDGER}: no counts declaration found")
    else:
        last = re.sub(r"\s+", " ", decls[-1])
        for needle in (f"{MODULES} modules", f"{INTEGRATIONS} integrations",
                       f"{CATALOGS} framework", f"{ENFORCEMENT} enforcement points"):
            if CATALOGS is None and needle == "None framework":
                continue
            if ENFORCEMENT is None and needle == "None enforcement points":
                continue
            if needle not in last:
                fail("ledger", f"{LEDGER}: latest counts declaration lacks '{needle}' — «{last[:100]}»")
elif os.path.isdir("design"):
    fail("ledger", f"{LEDGER} missing")
else:
    curated_absence("ledger", "design/", "design/ (absent: curated export)")

for s in skips:
    print(f"SKIP {s}")
if failures:
    print(f"\nFAIL check-public-counts: {len(failures)} finding(s)\n")
    for f in failures:
        print(f"  {f}")
    sys.exit(1)
if CATALOGS is None:
    print("UNAVAILABLE framework-catalog measurement: private Business catalog; run this guard on the assembled Business tree. Other dimensions were measured.")
if ENFORCEMENT is None:
    print("UNAVAILABLE enforcement-census measurement: withheld Engineer inferencepep; run this guard on the full hub tree. Other enforcement seams were verified.")
print(f"OK check-public-counts: public surfaces agree with the available measurements "
      f"({MODULES} modules · {INTEGRATIONS} integrations · "
      f"{CATALOGS if CATALOGS is not None else 'unavailable'} catalogs · {ENFORCEMENT if ENFORCEMENT is not None else 'unavailable'} enforcement points · {PATHS} core paths)")
PY

# The count body has spoken (a non-zero rc already propagated with its own verdict). When
# it is clean, a delegated leg's recorded verdict still stands on its own — the legs were
# never a reason to skip the counts, and they are not a reason to ignore them either.
if [ "$cpc_leg_drift" = "1" ]; then
	echo "FAIL check-public-counts: a delegated leg reported drift (recorded above); the counts themselves were checked and clean." >&2
	exit 1
fi
if [ "$cpc_leg_blind" = "1" ]; then
	echo "FAIL check-public-counts: a delegated leg could not look (exit 2, recorded above); the counts themselves were checked." >&2
	exit 2
fi
