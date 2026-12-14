#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Battery for the AUTHORIZATION WIRING of the two release workflows (independent review P1-02 /
# P2-02 / P3-02). The §C.4 contract is structural — "the preflight is a read-only job
# that runs first, and every mutating job depends on it and consumes its outputs" — so a
# script-level battery cannot see it drift: the preflight script stayed green while the
# production caller ran it as a step INSIDE the already-privileged build job and no
# sibling depended on it. These checks pin the named structures in the YAML text; they
# are honest LINTS on declared shape (a determined edit can satisfy the string and break
# the semantics — the adversarial reviewer owns that class), but they turn the exact
# regression Codex found into a red battery instead of a re-discovery.
#
# OLIVARES_WIRING_WORKFLOWS overrides the workflow dir; the red-first proof points it at
# the pre-fix tree.
#
# `grep >/dev/null`, never `grep -q`, on anything PIPED here: under pipefail a -q that
# exits at the first match SIGPIPEs the producer and turns a MATCH into exit 141 — this
# battery's own first run failed its longest job block exactly that way.
#
# NO `set -e` (battery reports through check(); see test-pg-test-env.sh).
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WFDIR="${OLIVARES_WIRING_WORKFLOWS:-$ROOT/.github/workflows}"
R="$WFDIR/release.yml"

pass=0
fail=0
check() {
	if [ "$3" -eq 0 ]; then
		pass=$((pass + 1))
		printf '  ok    %-62s %s\n' "$1" "$2"
	else
		fail=$((fail + 1))
		printf '  FAIL  %-62s %s\n' "$1" "$2"
	fi
}

# job NAME FILE — print the block of one top-level job (2-space indent) up to the next.
job() {
	awk -v j="$1" '
		$0 ~ "^  "j":$" { p = 1; print; next }
		p && /^  [a-zA-Z_-]+:$/ { p = 0 }
		p { print }
	' "$2"
}

echo "release authorization wiring — §C.4 as structure, not narrative"

[ -f "$R" ]
check "the production release workflow exists" "release.yml" $?

# --- release.yml: the preflight is a separate READ-ONLY job ----------------------------
pf="$(job preflight "$R")"
[ -n "$pf" ]
check "release.yml has a dedicated preflight JOB (not a step)" "P1-02 root" $?
printf '%s' "$pf" | grep 'contents: read' >/dev/null && ! printf '%s' "$pf" | grep -E ': write' >/dev/null
check "the production preflight job holds NO write permission" "read-only root" $?
printf '%s' "$pf" | grep 'outputs:' >/dev/null
check "the production preflight exposes job outputs" "§C.4.10" $?
printf '%s' "$pf" | grep "if: github.event_name == 'push'" >/dev/null &&
	! printf '%s' "$pf" | grep 'if:' | grep 'github.repository' >/dev/null
check "production preflight is event-scoped only — wrong repo fails RED, never skips" "P2-02" $?

# --- release.yml: every mutating job depends on preflight and is governed by it --------
for j in goreleaser provenance-binaries provenance-image promote-latest mirror-dockerhub; do
	job "$j" "$R" | grep 'needs: \[preflight' >/dev/null
	check "release.yml job '$j' needs the preflight" "authorization root" $?
done
job goreleaser "$R" | grep -c 'needs\.preflight\.outputs\.' | awk '{exit !($1 >= 5)}'
check "the build job consumes the validated outputs (not literals)" ">=5 refs" $?
job promote-latest "$R" | grep "publish_latest == 'true'" >/dev/null
check "PUBLISH_LATEST governs promote-latest" "load-bearing switch" $?
job provenance-binaries "$R" | grep "run_slsa == 'true'" >/dev/null &&
	job provenance-image "$R" | grep "run_slsa == 'true'" >/dev/null
check "RUN_SLSA governs both provenance jobs" "load-bearing switch" $?
# The «latest» surfaces move in phase 2, after the publication and the published-bytes installer proof.
# promote-latest and publish-homebrew need publish-ota-manifest and qualify-published-installer, run only on the
# phase-2 dispatch and read every need through GitHub's implicit success(). The mirrors run once the release is
# published (the versioned tag is a documented pull coordinate), and mirror latest only when promote-latest moved it.
# Each job checks, by itself, that the release is the latest published one and was proven on every supported system
# for this exact commit before it moves a «latest» surface (structure in scripts/test-release-train-off.py; here, the
# wiring).
job promote-latest "$R" | grep -Fx '    needs: [preflight, publish-ota-manifest, qualify-published-installer]' >/dev/null
check "release.yml job 'promote-latest' waits for publication and installer proof" "publication and proof before alias" $?
job publish-homebrew "$R" | grep -Fx '    needs: [preflight, publish-ota-manifest, qualify-published-installer]' >/dev/null
check "release.yml job 'publish-homebrew' waits for publication and installer proof" "publication and proof before the tap" $?
for j in promote-latest publish-homebrew; do
	job "$j" "$R" | grep -E '^    if: ' | grep -F "github.event_name == 'workflow_dispatch'" | grep -vE 'failure\(\)|always\(\)|cancelled\(\)' >/dev/null
	check "release.yml job '$j' runs only in phase 2, and only when every need succeeded" "phase 2, implicit success()" $?
done
for j in mirror-dockerhub mirror-preprod; do
	job "$j" "$R" | grep -Fx '    needs: [preflight, publish-ota-manifest, promote-latest]' >/dev/null
	check "release.yml job '$j' waits for the publication and promote-latest" "alias before mirror" $?
	job "$j" "$R" | grep -E '^    if: ' | grep -F "&& github.event_name == 'workflow_dispatch' && !cancelled() && needs.preflight.result == 'success' && needs.publish-ota-manifest.result == 'success'" | grep -vE 'failure\(\)|always\(\)' >/dev/null
	check "release.yml job '$j' runs only in phase 2, after the publication" "phase 2, published" $?
done
# shellcheck disable=SC2016 # the workflow's own text, its variables unexpanded, is what each job must carry
for j in promote-latest mirror-dockerhub mirror-preprod publish-homebrew; do
	job "$j" "$R" | grep -F 'python3 -I scripts/release-train.py latest --repository "$RELEASE_REPO" --version "$RELEASE_TAG"' >/dev/null &&
		job "$j" "$R" | grep -F 'python3 -I scripts/release-train.py qualified --repository "$RELEASE_REPO" --version "$RELEASE_TAG" --commit "$RELEASE_COMMIT"' >/dev/null
	check "release.yml job '$j' checks the latest published release and installer proof on this commit" "never down, never before the matrix" $?
done
for f in "$R"; do
	[ -f "$f" ] || continue
	job preflight "$f" | grep -F -B1 -A2 'name: SLSA provenance is not started' | grep -F 'if: github.event.repository.private' >/dev/null
	check "${f##*/} preflight tells a private run why SLSA did not start" "job summary" $?
done
job mirror-dockerhub "$R" | grep "publish_dockerhub != 'false'" >/dev/null
check "PUBLISH_DOCKERHUB governs the Docker Hub mirror" "load-bearing switch" $?
grep -q "publish_ota_stable == 'true'" "$R"
check "PUBLISH_OTA_STABLE governs the phase-1 stable draft upload" "load-bearing switch" $?
# The contract comment sits ABOVE the job key (block comments precede jobs), so this
# check is file-scoped on the marker string.
grep 'AUTHORIZATION CONTRACT OF THIS DISPATCH' "$R" >/dev/null
check "the OTA dispatch declares its separate authorization contract" "written, not implied" $?

# A successful copy must also authenticate the destination digest with this release's identity.
mirror="$(job mirror-dockerhub "$R")"
printf '%s' "$mirror" | grep -F 'bash scripts/cosign-verified.sh verify "${DST}@sha256:${dst_manifest}"' >/dev/null
check "Docker Hub destination digest is cosign verified" "signature readback" $?
printf '%s' "$mirror" | grep -F -- '--certificate-identity "https://github.com/${GITHUB_REPOSITORY}/.github/workflows/release.yml@refs/tags/${RELEASE_VERSION}"' >/dev/null
check "Docker Hub verification pins this release workflow and tag" "exact identity" $?
printf '%s' "$mirror" | grep -F -- '--certificate-oidc-issuer https://token.actions.githubusercontent.com' >/dev/null
check "Docker Hub verification pins the GitHub OIDC issuer" "issuer" $?

# --- release.yml: the phase-2 dispatch is a PUBLICATION ceremony (QA07) ----------------
# The wording is load-bearing rather than cosmetic: the `ota-release-ceremony` environment's
# reviewers are the only human gate on this operation, and until QA07 what they approved was
# signing and attachment. Now approving makes a release public. A prompt that still described
# the old meaning would be asking a person to consent to something else.
p2="$(job publish-ota-manifest "$R")"
[ -n "$p2" ]
check "release.yml has the phase-2 publication job" "the ceremony exists" $?
printf '%s' "$p2" | grep 'actions: read' >/dev/null
check "phase 2 may read the run its candidate came from" "actions: read, bounded" $?
printf '%s' "$p2" | grep -c ': write' | awk '{exit !($1 == 1)}'
check "and it still holds exactly ONE write permission" "no widening beside it" $?
printf '%s' "$p2" | grep '^          bash scripts/release-finalize-stable.sh "' >/dev/null
check "phase 2 invokes the publication finalizer" "the ceremony finishes its own job" $?
[ -f "$ROOT/scripts/release-finalize-stable.sh" ]
check "the finalizer script exists in the tree" "not a dangling invocation" $?
# ORDER, not mere presence: publishing before the custody upload would publish a release
# whose verified pair is not on it yet.
# ⛔ THE INVOCATION, NOT A MENTION OF IT. Both script names also appear in prose and inside
# a diagnostic `echo` — the reconciliation step prints the finalizer command for an operator
# — so a loose grep found the ECHO first and reported the order backwards. The anchor is the
# run-block indentation plus the exact argument list, which only an invocation has.
_att="$(printf '%s' "$p2" | grep -n '^          bash scripts/release-attach-stable-pair.sh "' | head -1 | cut -d: -f1)"
_fin="$( { printf '%s' "$p2" | grep -n '^          bash scripts/release-finalize-stable.sh "' || true; } | awk -F: 'NR == 1 { print $1 }')"
[ -n "$_att" ] && [ -n "$_fin" ] && [ "$_att" -lt "$_fin" ]
check "publication comes AFTER the verified pair is attached" "order is the contract" $?
# The reconciliation step must precede the signer: re-signing and clobbering a published
# release is the one effect in this chain that cannot be undone.
_rec="$(printf '%s' "$p2" | grep -n 'name: reconcile the release state before signing' | head -1 | cut -d: -f1)"
_sign="$(printf '%s' "$p2" | grep -n 'name: sign the OTA manifest in-job' | head -1 | cut -d: -f1)"
[ -n "$_rec" ] && [ -n "$_sign" ] && [ "$_rec" -lt "$_sign" ]
check "the published-state reconciliation precedes the signer" "no re-sign of a public release" $?
# --- the SLSA verifier prerequisite, and WHERE it may sit (root return 03) ---------------
# scripts/verify-release.sh --strict-publication FAILS when slsa-verifier is absent, so the
# tool is a deployment prerequisite of this job rather than a convenience. Its placement is
# the load-bearing part: every later `run:` consumes the tree inside the untouched-checkout
# assertion, and no step boundary — therefore no `uses:` — may be scheduled inside that
# window. This pins the ordering, not the presence.
printf '%s' "$p2" | grep 'uses: slsa-framework/slsa-verifier/actions/installer@[0-9a-f]\{40\} #' >/dev/null
check "phase 2 installs slsa-verifier from a SHA-pinned action" "the strict-mode prerequisite" $?
_inst="$(printf '%s' "$p2" | grep -n 'uses: slsa-framework/slsa-verifier/actions/installer@' | head -1 | cut -d: -f1)"
_guard="$(printf '%s' "$p2" | grep -n 'name: assert the checkout is untouched before anything consumes it (phase 2)' | head -1 | cut -d: -f1)"
[ -n "$_inst" ] && [ -n "$_guard" ] && [ "$_inst" -lt "$_guard" ]
check "the installer runs BEFORE the untouched-checkout guard" "never inside the custody window" $?
# LAST `uses:` OF THE JOB. A later action would reopen the window whatever its name is, so the
# rule is positional and is asserted positionally.
_lastuses="$(printf '%s' "$p2" | grep -n '^      - uses:' | tail -1 | cut -d: -f1)"
[ -n "$_lastuses" ] && [ "$_lastuses" -eq "$_inst" ]
check "and it is the LAST action of the job" "no step boundary after it" $?
# The installed binary is asserted by digest at execution time, like the cosign binary: a
# SHA-pinned installer still resolves its VERSION through the tags API.
_assert="$(printf '%s' "$p2" | grep -n 'name: assert the slsa-verifier binary is the reviewed artifact' | head -1 | cut -d: -f1)"
[ -n "$_assert" ] && [ "$_inst" -lt "$_assert" ] && [ "$_assert" -lt "$_guard" ]
check "its digest assertion runs between the installer and the guard" "resolved, hashed, compared" $?
printf '%s' "$p2" | grep "EXPECTED_SLSA_VERIFIER_SHA256: '946dbec729094195e88ef78e1734324a27869f03e2c6bd2f61cbc06bd5350339'" >/dev/null
check "and it pins the upstream published linux/amd64 digest" "the reviewed artifact, by bytes" $?
# SIGPIPE: `producer | grep -q` exits 141 when grep closes the pipe on a match, and under
# pipefail that reads as a failure on success. The check consumes its input whole.
! printf '%s' "$p2" | grep -E 'version_out.*\|.*grep" -q' >/dev/null
check "the version predicate drains its producer" "no 141 on a successful match" $?

grep -q 'description: "PUBLISH this draft release tag' "$R"
check "the dispatch input says it PUBLISHES" "the approver is told what they approve" $?
grep -q 'authorizes PUBLICATION of the release named by' "$R"
check "the authorization contract names publication" "written, not implied" $?
# The goreleaser recipe must still keep the draft — the finalizer is what undrafts it, and a
# config that auto-published would route around the protected environment entirely.
grep -qE '^  draft: true' "$ROOT/.goreleaser.yaml"
check "the build config still creates a DRAFT" "publication stays in the protected job" $?
# ONE DRAFT PER TAG. Without this line a re-run of phase 1 creates a SECOND draft for the same
# tag while the producers upload to another, which is what happened to v26.9.0 on 2026-09-17:
# the build's signed assets on one draft, the producers' output on the other, and no complete
# candidate anywhere. `replace_existing_draft` is a no-op on a tag's first run and only ever
# removes a draft, never a published release (GoReleaser v2.17.0, gated on `draft: true`).
grep -qE '^  replace_existing_draft: true' "$ROOT/.goreleaser.yaml"
check "a re-run replaces the previous draft instead of adding one" "one draft per tag" $?
# SAME-TAG SERIALIZATION SURVIVES THE NEW STEP. Phase 1 creates the draft and phase 2 now
# publishes it; without one concurrency group over BOTH, a tag run and a publication of the
# same release can interleave, and the QA contrast already measured what that buys — a
# ceremony finishing rc=0 over a draft another writer had just changed. `cancel-in-progress:
# false` because a publisher is never cancelled.
grep -q 'group: release-${{ github.event_name ==' "$R" && grep -q 'cancel-in-progress: false' "$R"
check "both phases share one same-tag concurrency group" "publication is serialized too" $?
grep -q 'release-build-context.json' "$ROOT/.goreleaser.yaml"
check "the build context is declared in the goreleaser recipe" "checksummed and uploaded" $?
# PER BLOCK, NOT A GLOBAL COUNT. `checksum.extra_files` puts the file's digest inside the signed checksums.txt and
# `release.extra_files` uploads the file; neither implies the other in v2.17.0, so each block is read on its own and
# each must declare it exactly once. The checksum declaration is the snapshot-guarded form: a real release renders the
# literal name and still stops when the file is missing, a snapshot renders nothing and GoReleaser skips the empty glob
# (scripts/test-release-snapshot-checksum.sh pins that boundary). The upload declaration stays literal, since the
# release pipe never runs for a snapshot. The previous `grep -c 'glob: <name>' -eq 2` held only while both were
# literal: it went red on the guarded form (40/1 at 63850f92) with neither declaration missing, and it could not
# say WHICH block had lost the file.
gr_extra_globs() { # gr_extra_globs <top-level key> — that block's extra_files globs, comments dropped, one per line
	awk -v k="$1:" '
		$0 == k { on = 1; next }
		on && /^[a-z_]+:/ { exit }
		on && /^[[:space:]]*#/ { next }
		on && /^  extra_files:[[:space:]]*$/ { ef = 1; next }
		on && ef && /^  [a-z_]+:/ { ef = 0 }
		on && ef && /^    - glob:/ { sub(/^    - glob:[[:space:]]*/, ""); print }
	' "$ROOT/.goreleaser.yaml"
}
# `grep -c` reads its whole input, so no producer is cut short (the SIGPIPE note at the top of this file).
_bc_guarded="'{{ if not .IsSnapshot }}release-build-context.json{{ end }}'"
_ck_g="$(gr_extra_globs checksum | grep -cxF "$_bc_guarded")"
_ck_l="$(gr_extra_globs checksum | grep -cxF 'release-build-context.json')"
_rl_l="$(gr_extra_globs release | grep -cxF 'release-build-context.json')"
_rl_g="$(gr_extra_globs release | grep -cxF "$_bc_guarded")"
if [ "$_ck_g" -eq 1 ] && [ "$_ck_l" -eq 0 ] && [ "$_rl_l" -eq 1 ] && [ "$_rl_g" -eq 0 ]; then _bc=0; else _bc=1; fi
check "and in BOTH extra_files declarations" "checksum: ${_ck_g} guarded, ${_ck_l} literal; release: ${_rl_l} literal, ${_rl_g} guarded" "$_bc"

# --- release.yml: promotion aliases through the digest-asserting script ----------------
job promote-latest "$R" | grep 'scripts/alias-image-digest.sh' >/dev/null
check "latest* aliases go through the digest-asserting alias script" "P1-01" $?
! job promote-latest "$R" | grep 'imagetools create' >/dev/null
check "no bare imagetools create remains in promote-latest" "no unasserted alias" $?


# --- the release-candidate workflow: the candidate is verified WITHOUT provenance, on purpose -
# A candidate is test-signed and carries no SLSA provenance (no *.intoto.jsonl, no slsa-verifier
# in the job). verify-release.sh fails closed on a provenance it did not verify unless
# --no-provenance is given, so the candidate step must say so explicitly, both where it runs
# the script and in the command it prints for the person downloading the candidate.
# The export withholds the release-candidate workflow (it attaches a build to a draft of the private
# development repository) and the file that names it, so the published tree has no candidate step to hold to the flag.
# export-closure: absent-by-design .github/ci/workflow-names-private.json — development-only workflow names; the export withholds it and the read below is guarded by file existence
_wf_names="$ROOT/.github/ci/workflow-names-private.json"
RC_WF=""
[ -f "$_wf_names" ] && RC_WF="$WFDIR/$(python3 -I -c 'import json, sys; print(json.load(open(sys.argv[1]))["release_candidate"])' "$_wf_names")"
if [ -n "$RC_WF" ] && [ -f "$RC_WF" ]; then
	_rc_run="$(grep -c '^          bash "$GITHUB_WORKSPACE/scripts/verify-release.sh" --key cosign-test.pub --no-provenance$' "$RC_WF")"
	_rc_any="$(grep -c 'verify-release.sh" --key' "$RC_WF")"
	[ "$_rc_run" -eq 1 ] && [ "$_rc_any" -eq 1 ]
	check "the candidate step runs verify-release.sh with --no-provenance" "no provenance on a candidate" $?
	_rc_doc="$(grep -c '^          bash verify-release.sh --key cosign-test.pub --no-provenance$' "$RC_WF")"
	_rc_doc_any="$(grep -c '^          bash verify-release.sh ' "$RC_WF")"
	[ "$_rc_doc" -eq 1 ] && [ "$_rc_doc_any" -eq 1 ]
	check "and the command it prints for the candidate says so too" "the note matches the run" $?
elif [ "$(bash "$ROOT/scripts/hub-leg.sh" --classify --root "$ROOT" 2>/dev/null || true)" = public ]; then
	check "SCOPED: the published tree has no release-candidate workflow" "nothing to compare" 0
else
	check "the candidate step runs verify-release.sh with --no-provenance" "the workflow is missing and this tree is not the public export" 1
fi
# The lab runbook verifies the same candidate draft by hand: the same flag, or it exits 1. The export
# withholds the runbook with scripts/release, so the published tree has no runbook to hold to the run.
# export-closure: hub-only scripts/release/README.md — the lab runbook exists only in the development tree; read only inside the presence test below
if [ -f "$ROOT/scripts/release/README.md" ]; then
	_rb_any="$(grep -c 'verify-release.sh" --key cosign-test.pub' "$ROOT/scripts/release/README.md")"
	_rb_flag="$(grep -c 'verify-release.sh" --key cosign-test.pub --offline --no-provenance ' "$ROOT/scripts/release/README.md")"
	[ "$_rb_any" -ge 1 ] && [ "$_rb_flag" -eq "$_rb_any" ]
	check "the RC runbook verifies the candidate with --no-provenance" "the runbook matches the run" $?
elif [ "$(bash "$ROOT/scripts/hub-leg.sh" --classify --root "$ROOT" 2>/dev/null || true)" = public ]; then
	check "SCOPED: the published tree has no RC runbook to hold to the run" "nothing to compare" 0
else
	check "the RC runbook verifies the candidate with --no-provenance" "the runbook is missing and this tree is not the public export" 1
fi

echo ""
python3 scripts/test-qemu-image-pin.py
check "privileged QEMU image is pinned in every release path" "image digest" $?

echo "release wiring battery: $pass passed, $fail failed"
[ "$fail" -eq 0 ] || exit 1
