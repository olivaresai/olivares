#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# release-preflight.sh — the mandatory fail-closed release-target preflight.
# The §C.x tags below number the reviewed release-safety invariants it enforces.
#
# It runs FIRST, before any registry login and before any job receives
# `id-token: write`, `contents: write` or `packages: write`, and it decides one
# question: is this run allowed to mutate the target it claims? The caller
# DECLARES the full profile in env; this script validates every declared value
# against the reviewed profile tuples below and re-emits the validated
# values as job outputs. Mutating jobs consume THOSE OUTPUTS, never the raw
# dispatch inputs (§C.4.10) — if this script did not run, the outputs are empty
# and every dependent job refuses to start.
#
# There is deliberately no way to pass an arbitrary destination: owner, name,
# registry and namespace are reviewed profile constants (§C.1), not inputs. A
# missing RELEASE_MODE or target variable is an ERROR, never a silent fallback
# to production (§C.2).
#
# THIS SCRIPT IS PUBLIC AND EMBEDS ONLY PRODUCTION DESTINATIONS. It ships with the
# exported tree (the production release.yml invokes it), and the export gate forbids any
# internal identity in shipped files — so the rehearsal tuple cannot live here. The
# resolution is DENY-CLOSED, which is stronger than a name list: in rehearsal mode the
# script refuses outright unless the INTERNAL rehearsal workflow (not exported; the
# hard-guard literals live fixed and reviewed in that versioned file, never in mutable
# repository variables) injects its expected tuple via OLIVARES_REHEARSAL_EXPECTED_*.
# Every property check then still applies to the injected tuple: the run repository must
# BE the declared destination (§C.4.2 — a run can only mutate itself), no rehearsal
# destination may name a production surface (§C.4.6), every publication switch must be
# false, signing must be key/no-tlog, and the tag must match the rehearsal grammar. An
# unclassified or expectation-less rehearsal cannot run at all.
#
# The ten §C.4 requirements, in order, are marked "§C.4.N" at their checks.
#
# Inputs (env):
#   RELEASE_MODE                production | preprod | rehearsal (required)
#   RELEASE_GITHUB_REPO         declared release destination owner/name
#   OCI_IMAGE_REPO              declared OCI destination
#   SOURCE_REPOSITORY_URL       declared OCI source label
#   MIRROR_IMAGE_REPO           declared image-mirror destination
#   HOMEBREW_TAP_REPO           declared Homebrew owner/name destination
#   RELEASE_TAG                 the tag under release (push ref or dispatch input)
#   COSIGN_MODE                 keyless | key
#   COSIGN_TLOG_UPLOAD          true | false
#   REPOSITORY_PRIVATE          preprod: github.event.repository.private, which must be exactly
#                               "true" (false refuses; empty or anything else is unreadable and refuses)
#   PUBLISH_LATEST PUBLISH_DOCKERHUB PUBLISH_HOMEBREW PUBLISH_OTA_STABLE
#                               true | false | auto
#   RUN_SLSA                    true | false
#   ACKNOWLEDGE_PUBLIC_SLSA_LOG preprod and rehearsal: must be exactly "true" — the
#                               SLSA generators write PUBLIC records naming the
#                               running repository, so a non-production act must
#                               say out loud that it accepts them
#   OLIVARES_LICENSE_PUBKEY / OLIVARES_OTA_PUBKEY
#                               production: required (identity-checked); preprod:
#                               required (sandbox pair, form only — design/ is not
#                               exported); rehearsal: optional (per-run pairs)
#   DOCKERHUB_USERNAME / DOCKERHUB_TOKEN / HOMEBREW_TAP_GITHUB_TOKEN
#                               presence only: all three are refused outside production; production
#                               admits them as repository secrets (a token needs its username) or the
#                               tokens as secrets of release-publish, invisible to this job (§C.4.7)
#   HOMEBREW_PREPROD_TAP_GITHUB_TOKEN
#                               preprod-scoped tap credential; required only in preprod
#   GITHUB_REPOSITORY GITHUB_REF GITHUB_REF_NAME GITHUB_REF_TYPE GITHUB_SHA
#                               provided by the runner
#   GITHUB_OUTPUT               required — outputs ARE the contract (§C.4.10)
#   GITHUB_STEP_SUMMARY         optional — §C.4.9 summary when present
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"

fail() {
	printf '::error::release-preflight: %s\n' "$*" >&2
	exit 1
}

req() {
	# req VAR — the variable must be set and non-empty. Nothing here defaults.
	eval "v=\${$1:-}"
	[ -n "$v" ] || fail "$1 is required and unset/empty — the caller must declare the full profile; a missing value never falls back to production (§C.2)"
}

# --- reviewed tuples (§C.4.1). These constants/derivations ARE the profiles. -------------
PROD_REPO="olivaresai/olivares"
PROD_OCI="ghcr.io/olivaresai/olivares"
PROD_SOURCE="https://github.com/olivaresai/olivares"
# Releases are bare MAJOR.MINOR.PATCH (MAJOR 1..25, no leading zeroes). Prefixes and suffixes are
# refused before any publication permissions or credentials reach a mutating job.
PROD_TAG_RE='^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

# Rehearsals use the same bare version in an isolated destination. Their mode,
# injected tuple and publication/signing guards provide containment, not a suffix.

req RELEASE_MODE
req RELEASE_GITHUB_REPO
req OCI_IMAGE_REPO
req SOURCE_REPOSITORY_URL
req MIRROR_IMAGE_REPO
req HOMEBREW_TAP_REPO
req RELEASE_TAG
req COSIGN_MODE
req COSIGN_TLOG_UPLOAD
req PUBLISH_LATEST
req PUBLISH_DOCKERHUB
req PUBLISH_HOMEBREW
req PUBLISH_OTA_STABLE
req RUN_SLSA
req GITHUB_REPOSITORY
req GITHUB_REF
req GITHUB_REF_NAME
req GITHUB_REF_TYPE
req GITHUB_SHA
[ -n "${GITHUB_OUTPUT:-}" ] || fail "GITHUB_OUTPUT is unset — validated job outputs are the contract every mutating job consumes (§C.4.10); refusing to run without them"

case "$RELEASE_MODE" in
production)
	want_repo="$PROD_REPO" want_oci="$PROD_OCI" want_source="$PROD_SOURCE" tag_re="$PROD_TAG_RE"
	want_mirror="docker.io/olivaresai/olivares" want_tap="olivaresai/homebrew-tap"
	want_cosign_mode="keyless" want_tlog="true"
	want_latest="true" want_dockerhub="auto" want_homebrew="auto" want_ota="true"
	;;
rehearsal)
	# DENY-CLOSED: the rehearsal destination is internal infrastructure. Without the
	# internal caller's injected expectations this public script refuses — there is no
	# rehearsal name to fall back to, by design (export gate; see the header).
	want_repo="${OLIVARES_REHEARSAL_EXPECTED_REPO:-}"
	want_oci="${OLIVARES_REHEARSAL_EXPECTED_OCI:-}"
	want_source="${OLIVARES_REHEARSAL_EXPECTED_SOURCE:-}"
	if [ -z "$want_repo" ] || [ -z "$want_oci" ] || [ -z "$want_source" ]; then
		fail "rehearsal mode requires the internal rehearsal workflow to inject its expected destination tuple (OLIVARES_REHEARSAL_EXPECTED_REPO/_OCI/_SOURCE). This public script embeds no rehearsal destination and refuses an unclassified rehearsal (deny-closed)"
	fi
	want_mirror="${want_oci}/mirror"
	want_tap="${want_repo%%/*}/homebrew-rehearsal"
	tag_re="$PROD_TAG_RE"
	want_cosign_mode="key" want_tlog="false"
	want_latest="false" want_dockerhub="false" want_homebrew="false" want_ota="false"
	;;
preprod)
	# A PREPROD ACT RUNS ONLY IN A PRIVATE REPOSITORY. Its signatures use a test key and write nothing to a public
	# transparency log; a public repository is a public surface, so it never runs preprod. The value comes from the
	# event (github.event.repository.private), not from a variable: exactly "true" passes, "false" refuses, and an
	# empty or other value is a state this script could not read, which refuses too.
	case "${REPOSITORY_PRIVATE:-}" in
	true) ;;
	false) fail "preprod runs only in a private repository; this one is public (REPOSITORY_PRIVATE=false) — refusing (§C.4.6)" ;;
	*) fail "REPOSITORY_PRIVATE is '${REPOSITORY_PRIVATE:-}', not 'true' or 'false': whether this repository is private could not be read, so preprod refuses (§C.4.6)" ;;
	esac
	# DENY-CLOSED, exactly like rehearsal and for the same reason: this script SHIPS in the
	# exported tree and the export gate forbids naming an internal repository here (it blocks
	# the owner literal outright), so there is no preprod name to fall back to.
	#
	# WHERE THE TUPLE COMES FROM, AND WHY IT DIFFERS FROM REHEARSAL. A rehearsal is dispatched
	# by an INTERNAL, unexported workflow, which can carry the literals fixed and reviewed. A
	# preprod act runs the EXPORTED release.yml INSIDE the repository that declares that profile itself, so there
	# is no unexported file to inject from: the only injection point is that repository's own
	# variables. A repository variable is admin-mutable without review, and here that is SAFE —
	# not because the variable is trusted, but because two checks below make a tampered value
	# useless: §C.4.2 forces the declared destination to BE the running repository (a run can
	# only mutate itself), and §C.4.6 admits only the exact rehearsal coordinates, by digest. The
	# worst a tampered variable achieves is making its own run refuse.
	want_repo="${OLIVARES_PREPROD_EXPECTED_REPO:-}"
	want_oci="${OLIVARES_PREPROD_EXPECTED_OCI:-}"
	want_source="${OLIVARES_PREPROD_EXPECTED_SOURCE:-}"
	if [ -z "$want_repo" ] || [ -z "$want_oci" ] || [ -z "$want_source" ]; then
		fail "preprod mode requires the repository that declares that profile to inject its expected destination tuple (OLIVARES_PREPROD_EXPECTED_REPO/_OCI/_SOURCE) — this public script embeds no preprod name, by design (§C.4.1)"
	fi
	# The two side destinations are derived from the validated tuple instead of accepting
	# arbitrary settings: the image mirror is a child package, and the tap is a dedicated
	# repository under the same owner. A mutable variable can therefore only make the run
	# refuse; it cannot redirect either publisher.
	want_mirror="${want_oci}/mirror"
	want_tap="${want_repo%%/*}/homebrew-preprod"
	# A preprod act rehearses the real release grammar in its isolated destination.
	tag_re="$PROD_TAG_RE"
	# SIGN WITH THE PREPROD TEST KEY, AND WRITE NOTHING TO A PUBLIC LOG. Keyless signing is not private:
	# Fulcio publishes every certificate it issues to a Certificate Transparency log, with the workflow
	# ref (and so the repository name) in it, and Rekor records every signature. A preprod act runs in a
	# private repository (checked above), where release.yml starts no SLSA generator either, so a key
	# held in that repository's `preprod` environment leaves no public record at all. Every verifier
	# of a preprod act checks the test public key (the repository variable COSIGN_PREPROD_PUBLIC_KEY)
	# and ignores the transparency log; production keeps keyless signing with the log.
	want_cosign_mode="key" want_tlog="false"
	# The act is COMPLETE: the Docker-Hub-shaped copy goes to the child GHCR package and the
	# cask goes to the preprod-only tap. Neither path carries a production credential.
	want_latest="true" want_dockerhub="true" want_homebrew="true" want_ota="true"
	;;
*)
	fail "RELEASE_MODE '$RELEASE_MODE' is not a reviewed profile — only 'production', 'preprod' and 'rehearsal' tuples are accepted (§C.4.1)"
	;;
esac

# --- §C.4.1: only the exact reviewed tuples ---------------------------------------------
[ "$RELEASE_GITHUB_REPO" = "$want_repo" ] || fail "declared RELEASE_GITHUB_REPO '$RELEASE_GITHUB_REPO' is not the reviewed $RELEASE_MODE destination '$want_repo' — arbitrary targets are rejected (§C.4.1)"
[ "$OCI_IMAGE_REPO" = "$want_oci" ] || fail "declared OCI_IMAGE_REPO '$OCI_IMAGE_REPO' is not the reviewed $RELEASE_MODE registry '$want_oci' — arbitrary targets are rejected (§C.4.1)"
[ "$SOURCE_REPOSITORY_URL" = "$want_source" ] || fail "declared SOURCE_REPOSITORY_URL '$SOURCE_REPOSITORY_URL' is not the reviewed $RELEASE_MODE source '$want_source' (§C.4.1)"
[ "$MIRROR_IMAGE_REPO" = "$want_mirror" ] || fail "declared MIRROR_IMAGE_REPO '$MIRROR_IMAGE_REPO' is not the reviewed $RELEASE_MODE mirror '$want_mirror' (§C.4.1)"
[ "$HOMEBREW_TAP_REPO" = "$want_tap" ] || fail "declared HOMEBREW_TAP_REPO '$HOMEBREW_TAP_REPO' is not the reviewed $RELEASE_MODE tap '$want_tap' (§C.4.1)"

# --- §C.4.2: the run repository must BE the declared destination ------------------------
[ "$GITHUB_REPOSITORY" = "$RELEASE_GITHUB_REPO" ] || fail "this run executes in '$GITHUB_REPOSITORY' but the $RELEASE_MODE profile targets '$RELEASE_GITHUB_REPO' — a run may only mutate the repository it runs in (§C.4.2)"

# --- §C.4.3: the ref and the declared tag must be the same tag ref ----------------------
[ "$GITHUB_REF_TYPE" = "tag" ] || fail "GITHUB_REF_TYPE is '$GITHUB_REF_TYPE', not 'tag' — a release/rehearsal only runs on a tag ref (§C.4.3)"
case "$RELEASE_MODE" in
production | preprod)
	case "$RELEASE_TAG" in
	v[0-9]*)
		fail "tag '$RELEASE_TAG' carries a v prefix: release tags are bare MAJOR.MINOR.PATCH (e.g. 1.0.0) under the release version policy (§C.4.3)"
		;;
	esac
	;;
esac
printf '%s' "$RELEASE_TAG" | grep -Eq "$tag_re" || fail "tag '$RELEASE_TAG' does not match the $RELEASE_MODE tag contract $tag_re (§C.4.3)"
[ "$GITHUB_REF" = "refs/tags/$RELEASE_TAG" ] || fail "dispatch/push ref '$GITHUB_REF' is not 'refs/tags/$RELEASE_TAG' — the ref and the declared tag must be identical tag refs (§C.4.3)"
[ "$GITHUB_REF_NAME" = "$RELEASE_TAG" ] || fail "GITHUB_REF_NAME '$GITHUB_REF_NAME' differs from the declared tag '$RELEASE_TAG' (§C.4.3)"

# --- §C.4.4: publication switches are a closed enum; rehearsal is all-false -------------
for switch in PUBLISH_LATEST PUBLISH_DOCKERHUB PUBLISH_HOMEBREW PUBLISH_OTA_STABLE; do
	eval "v=\$$switch"
	case "$v" in
	true | false | auto) ;;
	*) fail "$switch is '$v'; only exactly 'true', 'false' or 'auto' are accepted (§C.4.4)" ;;
	esac
done
[ "$PUBLISH_LATEST" = "$want_latest" ] || fail "PUBLISH_LATEST must be '$want_latest' in $RELEASE_MODE, got '$PUBLISH_LATEST' (§C.4.4)"
[ "$PUBLISH_DOCKERHUB" = "$want_dockerhub" ] || fail "PUBLISH_DOCKERHUB must be '$want_dockerhub' in $RELEASE_MODE, got '$PUBLISH_DOCKERHUB' (§C.4.4)"
[ "$PUBLISH_HOMEBREW" = "$want_homebrew" ] || fail "PUBLISH_HOMEBREW must be '$want_homebrew' in $RELEASE_MODE, got '$PUBLISH_HOMEBREW' (§C.4.4)"
[ "$PUBLISH_OTA_STABLE" = "$want_ota" ] || fail "PUBLISH_OTA_STABLE must be '$want_ota' in $RELEASE_MODE, got '$PUBLISH_OTA_STABLE' (§C.4.4)"

# --- §C.4.5: rehearsal signs with a per-run key and NEVER uploads to the tlog -----------
[ "$COSIGN_MODE" = "$want_cosign_mode" ] || fail "COSIGN_MODE must be '$want_cosign_mode' in $RELEASE_MODE, got '$COSIGN_MODE' (§C.4.5)"
[ "$COSIGN_TLOG_UPLOAD" = "$want_tlog" ] || fail "COSIGN_TLOG_UPLOAD must be '$want_tlog' in $RELEASE_MODE, got '$COSIGN_TLOG_UPLOAD' (§C.4.5)"

# --- SLSA: the official generators create NON-DELETABLE public transparency-log ---------
# records under the run identity. RUN_SLSA is a profile constant (true in both
# profiles); in rehearsal it requires the explicit per-run acknowledgement.
# There is deliberately NO RUN_SLSA=false input: that partial-rehearsal variant
# is escalated to the maintainer and NOT approved.
case "$RUN_SLSA" in
true | false) ;;
*) fail "RUN_SLSA is '$RUN_SLSA'; only 'true' or 'false' are accepted" ;;
esac
[ "$RUN_SLSA" = "true" ] || fail "RUN_SLSA must be 'true' — the RUN_SLSA=false partial rehearsal is elevated and unapproved; do not encode it as reachable"
if [ "$RELEASE_MODE" = "rehearsal" ] || [ "$RELEASE_MODE" = "preprod" ]; then
	[ "${ACKNOWLEDGE_PUBLIC_SLSA_LOG:-}" = "true" ] || fail "acknowledge_public_slsa_log must be exactly 'true': the official SLSA generator jobs create PERMANENT, NON-DELETABLE public Rekor transparency-log records under the disposable rehearsal identity. Without that explicit acknowledgement no rehearsal runs (§C.1)"
fi

# --- §C.4.6: a non-production destination is never a production surface -----------------
# REHEARSAL: a denylist. No resolved destination may name a production surface.
if [ "$RELEASE_MODE" = "rehearsal" ]; then
	for v in "$RELEASE_GITHUB_REPO" "$OCI_IMAGE_REPO" "$SOURCE_REPOSITORY_URL" "$MIRROR_IMAGE_REPO" "$HOMEBREW_TAP_REPO"; do
		case "$v" in
		*olivaresai* | *docker.io* | *homebrew-tap*)
			fail "resolved $RELEASE_MODE destination '$v' names a production surface (olivaresai / docker.io / homebrew-tap) — refusing (§C.4.6)"
			;;
		esac
	done
fi
# PREPROD: an allow-list. A preprod act writes only to the exact rehearsal coordinates, each pinned
# here by the SHA-256 of its bytes, in this order: repository, OCI repository, source URL, image
# mirror, Homebrew tap. The coordinates themselves are private and this file ships, so it holds
# their digests and never their names. Any other value, a production coordinate or a rehearsal
# coordinate changed by one byte, refuses; so does a digest this script could not compute.
PREPROD_ALLOWED_SHA256="9ffa7bf3d42d8df90e1d687c0e9948f5af82986d9b1fdaa3cbeb7ab244b84a1e
6541f2f9eabf91ba2f1f7146532d6ac69f41181bca924e2e545e5caf1c01443a
847af2bd65a9ae52183f423cfbd500cf019147e60b519ed45750d96575628c52
f40c5beb3f13c704e55153a75b036fe8d4374acebdca9683f65133ac7c4e4a29
3c9a50107bf284547dee2f9f4cef847eaa95f0f717eb73ce8a860495bf2b67da"
if [ "$RELEASE_MODE" = "preprod" ]; then
	set -- RELEASE_GITHUB_REPO OCI_IMAGE_REPO SOURCE_REPOSITORY_URL MIRROR_IMAGE_REPO HOMEBREW_TAP_REPO
	for want in $PREPROD_ALLOWED_SHA256; do
		field="$1"
		shift
		eval "v=\$$field"
		have="$(printf '%s' "$v" | sha256sum 2>/dev/null)" || have=""
		have="${have%% *}"
		case "$have" in
		*[!0-9a-f]* | "") fail "could not compute the SHA-256 of $field (sha256sum missing or failing) — preprod refuses a destination it could not check (§C.4.6)" ;;
		esac
		[ "${#have}" -eq 64 ] || fail "could not compute the SHA-256 of $field (sha256sum missing or failing) — preprod refuses a destination it could not check (§C.4.6)"
		[ "$have" = "$want" ] || fail "preprod destination $field '$v' is not the reviewed rehearsal coordinate (its SHA-256 is not the pinned one) — refusing (§C.4.6)"
	done
	[ "$#" -eq 0 ] || fail "the preprod allow-list does not pin every destination field — refusing (§C.4.6)"
fi

# --- §C.4.7: a non-production repository holds no production publication credential --------------------------
# The production tokens are read only where they publish, by mirror-dockerhub and publish-homebrew, which run in the
# protected release-publish environment and see its secrets and the repository's. Production admits either placement:
# secrets of release-publish (this job declares no environment and sees neither token; mirror-dockerhub checks the
# Docker Hub pair both-or-neither) or repository secrets (seen here, presence only). A rehearsal or preprod
# repository names no production account and holds no production token. Preprod does carry one separate
# credential, scoped only to its dedicated tap; a different secret name makes accidental reuse visible in both the
# workflow and the repository inventory.
if [ "$RELEASE_MODE" = "rehearsal" ] || [ "$RELEASE_MODE" = "preprod" ]; then
	[ -z "${DOCKERHUB_USERNAME:-}" ] || fail "the $RELEASE_MODE repository holds PRODUCTION Docker Hub credentials — refusing (§C.4.7)"
	[ -z "${DOCKERHUB_TOKEN:-}" ] || fail "the $RELEASE_MODE repository holds PRODUCTION Docker Hub credentials — refusing (§C.4.7)"
	[ -z "${HOMEBREW_TAP_GITHUB_TOKEN:-}" ] || fail "the $RELEASE_MODE repository holds the PRODUCTION Homebrew tap token — refusing (§C.4.7)"
fi
# A Docker Hub token this job can see is a repository secret: its account name must be there too. The username
# alone is the release-publish placement, whose token only mirror-dockerhub sees.
if [ -n "${DOCKERHUB_TOKEN:-}" ] && [ -z "${DOCKERHUB_USERNAME:-}" ]; then
	fail "DOCKERHUB_TOKEN is set without DOCKERHUB_USERNAME — the Docker Hub credentials are both-or-neither (§C.4.7)"
fi
case "$RELEASE_MODE" in
preprod)
	[ -n "${HOMEBREW_PREPROD_TAP_GITHUB_TOKEN:-}" ] || fail "preprod requires HOMEBREW_PREPROD_TAP_GITHUB_TOKEN, scoped only to '$HOMEBREW_TAP_REPO'; without it the real Homebrew publisher is not rehearsed (§C.4.7)"
	;;
production | rehearsal)
	[ -z "${HOMEBREW_PREPROD_TAP_GITHUB_TOKEN:-}" ] || fail "$RELEASE_MODE must not receive the preprod Homebrew tap credential (§C.4.7)"
	;;
esac

# --- §C.4.8: the two public release anchors --------------------------------------------
license_fp="per-run"
ota_fp="per-run"
if [ "$RELEASE_MODE" = "production" ]; then
	sh "$ROOT/scripts/check-release-pubkey.sh" || fail "release public-anchor validation failed (§C.4.8)"
	# ⛔ FORM IS NOT IDENTITY, and until 2026-08-28 this block only checked form and then PRINTED a
	# fingerprint. Printing a fingerprint is not comparing it. Measured that day: the production
	# anchors of olivaresai/olivares were the PRE-rotation pair for five days after commit
	# 9354dd555 rotated them "after a traced command exposed the private halves" — and this
	# preflight said `OK — production profile validated`, rc=0, with the exposed anchor injected.
	# The mutant survived, so the check was decoration. It now compares against the reviewed
	# anchor (the published table, and the ceremony record when the tree carries it).
	sh "$ROOT/scripts/check-release-anchor-identity.sh" ||
		fail "release public-anchor IDENTITY check failed (§C.4.8): the anchors in effect are not the reviewed ones — a well-formed anchor is not a correct anchor"
	license_fp="$(printf '%s' "${OLIVARES_LICENSE_PUBKEY}" | base64 -d | sha256sum | cut -c1-8)"
	ota_fp="$(printf '%s' "${OLIVARES_OTA_PUBKEY}" | base64 -d | sha256sum | cut -c1-8)"
elif [ "$RELEASE_MODE" = "preprod" ]; then
	# A preprod act carries the SANDBOX pair, declared as repository variables of the preprod
	# repository — not a per-run throwaway (it must survive between acts so a client can be
	# upgraded twice) and not the production pair (that one never leaves its custody).
	#
	# FORM IS CHECKED, IDENTITY CANNOT BE, and the reason is structural rather than a decision.
	#
	# ⛔ THE REASON WRITTEN HERE UNTIL 2026-08-30 WAS STALE, and it is corrected in place rather
	# than deleted, because a dead reason beside a live decision is what makes someone "fix" the
	# decision wrongly six months later. It used to say check-release-anchor-identity.sh compares
	# only against `an internal design note (not shipped)*.pub`, which `design/` does not export, "so the reviewed
	# table simply is not on disk there". Both halves are false today: the reviewed table IS
	# `docs/RELEASE-VERIFICATION.md`, it DOES travel (15 793 B in the exported tree), and that
	# script has read TWO homes since 2026-08-29 — measured by running it with the ceremony
	# directory pointed at a non-existent path: identical verdict.
	#
	# THE TRUE REASON is that in preprod the comparison has no valid subject. The reviewed table
	# carries exactly two anchor rows, both v26.8.0 PRODUCTION (license 5144ae08, OTA 1eee9d76)
	# and ZERO preprod rows, and its own prose says the sandbox licence key "is a third,
	# independent pair ... and never appears in release artifacts". A preprod act ships that
	# third pair by design, so contrasting it against the production row compares two
	# ENVIRONMENTS: the mismatch is an artefact of subject, not an impersonation. The enterprise
	# mirror learned this the hard way — the control was wired into its release step 10 on
	# 2026-08-30 and blocked the release with rc=2 until it was removed.
	#
	# WHEN THIS COMES BACK: the day the table gains a preprod row, the contrast acquires a
	# subject and this branch should call the control with OLIVARES_RELEASE_PROFILE=preprod,
	# which it has understood since 2026-08-30. Declaring the anchors is
	# therefore REQUIRED — a preprod act with no anchor would sign and publish an update
	# channel nothing pins — but what this check can assert is well-formedness, and saying
	# otherwise would be the same "printing a fingerprint is not comparing it" defect the
	# production branch above was built to kill.
	[ -n "${OLIVARES_LICENSE_PUBKEY:-}" ] && [ -n "${OLIVARES_OTA_PUBKEY:-}" ] ||
		fail "preprod requires BOTH anchor variables (OLIVARES_LICENSE_PUBKEY, OLIVARES_OTA_PUBKEY) — the sandbox pair; an act that publishes an update channel with no anchor pins nothing (§C.4.8)"
	sh "$ROOT/scripts/check-release-pubkey.sh" || fail "the preprod anchor variables are malformed (§C.4.8)"
	license_fp="sandbox/$(printf '%s' "${OLIVARES_LICENSE_PUBKEY}" | base64 -d | sha256sum | cut -c1-8)"
	ota_fp="sandbox/$(printf '%s' "${OLIVARES_OTA_PUBKEY}" | base64 -d | sha256sum | cut -c1-8)"
else
	# Rehearsal anchors are per-run throwaway pairs generated INSIDE the build job
	# (design §C.3), so they cannot exist yet at preflight time. If the disposable
	# repository nevertheless carries anchor variables they must at least be
	# well-formed — and the build job re-runs this same validator on the pair it
	# generates, immediately after generating it.
	if [ -n "${OLIVARES_LICENSE_PUBKEY:-}" ] || [ -n "${OLIVARES_OTA_PUBKEY:-}" ]; then
		sh "$ROOT/scripts/check-release-pubkey.sh" || fail "this repository declares release anchor variables and they are malformed (§C.4.8). Remove them (per-run pairs are generated in the build job) or fix them"
		license_fp="$(printf '%s' "${OLIVARES_LICENSE_PUBKEY}" | base64 -d | sha256sum | cut -c1-8)"
		ota_fp="$(printf '%s' "${OLIVARES_OTA_PUBKEY}" | base64 -d | sha256sum | cut -c1-8)"
		license_fp="declared/${license_fp} (superseded by per-run pair)"
		ota_fp="declared/${ota_fp} (superseded by per-run pair)"
	fi
fi

release_version="$RELEASE_TAG"

# --- §C.4.9: the non-secret resolved profile, visible BEFORE any approval ---------------
summary() {
	cat <<-EOF
		## release-preflight — resolved $RELEASE_MODE profile (validated)

		| field | value |
		|---|---|
		| mode | \`$RELEASE_MODE\` |
		| run repository | \`$GITHUB_REPOSITORY\` |
		| release destination | \`$RELEASE_GITHUB_REPO\` |
		| OCI destination | \`$OCI_IMAGE_REPO\` |
		| image-mirror destination | \`$MIRROR_IMAGE_REPO\` |
		| Homebrew tap destination | \`$HOMEBREW_TAP_REPO\` |
		| source label | \`$SOURCE_REPOSITORY_URL\` |
		| tag | \`$RELEASE_TAG\` (version \`$release_version\`) |
		| source SHA | \`$GITHUB_SHA\` |
		| cosign | mode \`$COSIGN_MODE\`, tlog upload \`$COSIGN_TLOG_UPLOAD\` |
		| license anchor | \`$license_fp\` |
		| OTA anchor | \`$ota_fp\` |
		| publish latest / dockerhub / homebrew / ota-stable | \`$PUBLISH_LATEST\` / \`$PUBLISH_DOCKERHUB\` / \`$PUBLISH_HOMEBREW\` / \`$PUBLISH_OTA_STABLE\` |
		| SLSA generators | \`$RUN_SLSA\`$([ "$RELEASE_MODE" != "production" ] && printf ' %s' '(public-log acknowledgement given)') |
	EOF
}
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	summary >>"$GITHUB_STEP_SUMMARY"
fi
summary

# --- §C.4.10: validated values become the ONLY source downstream jobs may use -----------
{
	echo "release_mode=$RELEASE_MODE"
	echo "release_github_repo=$RELEASE_GITHUB_REPO"
	echo "release_github_owner=${RELEASE_GITHUB_REPO%%/*}"
	echo "release_github_name=${RELEASE_GITHUB_REPO#*/}"
	echo "oci_image_repo=$OCI_IMAGE_REPO"
	echo "mirror_image_repo=$MIRROR_IMAGE_REPO"
	echo "homebrew_tap_owner=${HOMEBREW_TAP_REPO%%/*}"
	echo "homebrew_tap_name=${HOMEBREW_TAP_REPO#*/}"
	echo "source_repository_url=$SOURCE_REPOSITORY_URL"
	echo "release_tag=$RELEASE_TAG"
	echo "release_version=$release_version"
	echo "cosign_mode=$COSIGN_MODE"
	echo "cosign_tlog_upload=$COSIGN_TLOG_UPLOAD"
	echo "publish_latest=$PUBLISH_LATEST"
	echo "publish_dockerhub=$PUBLISH_DOCKERHUB"
	echo "publish_homebrew=$PUBLISH_HOMEBREW"
	echo "publish_ota_stable=$PUBLISH_OTA_STABLE"
	echo "run_slsa=$RUN_SLSA"
} >>"$GITHUB_OUTPUT"

echo "release-preflight: OK — $RELEASE_MODE profile validated for $GITHUB_REPOSITORY at $RELEASE_TAG"
