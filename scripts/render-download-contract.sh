#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# render-download-contract.sh — emits to stdout the EIGHT facts of the download gate that the
# OVERLAY gates need, DERIVED from the .ts files that are their authority.
#
# ⛔ WHY IT EXISTS. The overlay checks that its producer publishes exactly the key that the
# gate reads, and for that it reads `commercial/license-worker/src/download/{artifacts,sets}.ts` through
# `hub-gate-contract.sh`. In the DEVELOPMENT repo its `public/` submodule points at the development repository and the
# files are there; in the published MIRROR it points at the export, which removes `commercial/` ENTIRELY
# (`export-public.sh` TOP_BLOCK). Result measured on 2026-08-30: two of the mirror's fifteen legs
# cannot look — `lint:set-producer` (its only red) and `lint:release-manifests`, which
# would have failed next if only the first were cured.
#
# ⛔ AND WHY THE CONTRACT TRAVELS AND NOT THE SOURCE. The two .ts files are `LicenseRef-Olivares-Commercial`
# and `check-spdx.sh:58` says of `commercial/`: «internal fulfilment backend; never exported».
# Exporting them would be relicensing commercial source, which is not a gate decision. Here eight
# FACTS travel under AGPL, not code.
#
# ⛔ GENERATED, NEVER TRANSCRIBED — and it is not a preference: `sets.ts:24-25` tells the episode with
# its figure, «adding a fifth add-on would have left ALLOWED_SET_SLUGS short (17 instead of 33) — 404
# for its buyers — with the test GREEN, because it checked agreement against its own copy».
# That is why `check-download-contract.sh` regenerates and compares instead of reading a hand-written list.
set -uo pipefail
blind() { printf 'render-download-contract: COULD NOT LOOK — %s\n' "$*" >&2; exit 2; }
ROOT="${OLIVARES_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
D="$ROOT/commercial/license-worker/src/download"
A="$D/artifacts.ts"; T="$D/sets.ts"
for f in "$A" "$T"; do [ -r "$f" ] || blind "cannot read $f, the authoritative source for the contract"; done

PREFIX="$(command grep -oE 'ARTIFACT_BASENAME_PREFIX = "[^"]+"' "$A" | command grep -oE '"[^"]+"' | tr -d '"')"
[ -n "$PREFIX" ] || blind "could not read ARTIFACT_BASENAME_PREFIX from artifacts.ts"

KEY="$(command grep -oE 'return `enterprise/\$\{[^`]*`' "$A" | head -1)"
[ -n "$KEY" ] || blind "could not read the key format from artifactKey()"
KEY="${KEY#return \`}"; KEY="${KEY%\`}"

# Same anchoring doctrine as below: the first template with backticks in artifacts.ts is the
# KEY (:68), which MENTIONS artifactFilename inside it. The fact is taken from the `return` that follows its
# DECLARATION, not from the first one that appears — measured: the naive anchor gives the key, not the name.
FNAME="$(awk '/^export function artifactFilename/{f=1} f&&/return `/{print; exit}' "$A" \
	| command grep -oE '`[^`]*`' | head -1)"
[ -n "$FNAME" ] || blind "could not read the filename format from artifactFilename()"
FNAME="${FNAME#\`}"; FNAME="${FNAME%\`}"

# ⛔ ANCHORED ON THE DECLARATION, NOT ON THE MENTION. The first appearance of ALLOWED_SET_SLUGS in
# sets.ts is a COMMENT (:24): starting there captures ADDON_CODES and BASE_CODE and returns six
# slugs instead of seventeen. Measured while writing this.
#
# ⛔ AND A SINGLE READER, THE ONE USED BY ITS CONSUMERS. The first version of this script used its own
# extractor, a looser one (`"[a-z0-9][a-z0-9+_-]*"` over the whole block). Measured on
# 2026-08-30: with today's `sets.ts` both give 17, but renaming a slug to `biz+reg2` —
# perfectly valid TypeScript — the loose one sees 17 and the one in `set-sku-matrix.sh` sees 16. A contract
# generated with the loose reader and consumed by the strict one is F02 coming back through the back
# door: the short list travels to the mirror and its producer publishes one set fewer, in green.
# `set-sku-matrix.sh:52` already says it of its two readers — «two different readers of the same
# authority cannot disagree about what a slug is» — and this is the third.
BLOCK="$(sed -n '/^export const ALLOWED_SET_SLUGS/,/^]);/p' "$T")"
[ -n "$BLOCK" ] || blind "could not find the ALLOWED_SET_SLUGS block in sets.ts"
mapfile -t _SLUGS < <(printf '%s\n' "$BLOCK" |
	command grep -oE '^[[:space:]]+"[a-z+]+",?$' | command grep -oE '"[a-z+]+"' | tr -d '"')
[ "${#_SLUGS[@]}" -gt 0 ] || blind "0 slugs read from sets.ts: extraction failed or the download interface changed format"

# ⛔ AND THE COMPLETENESS GUARD, WHICH IS WHAT MAKES THE CONTRACT TRUSTWORTHY. The mirror does not have the
# source: it cannot check that the list is COMPLETE, it can only believe the one that reaches it. So
# completeness is checked HERE, where the source is. We count what the block DECLARES —
# lines that are not an opening, a closing, blank or a comment — and it must match what was parsed.
# If the parser understands less, NO contract is generated: rc=2. A half-read list is not a list.
DECLARED="$(printf '%s\n' "$BLOCK" | sed -e '1d' -e '$d' |
	command grep -vE '^[[:space:]]*(//|/\*|\*|$)' | command grep -c '[^[:space:]]')"
[ "$DECLARED" = "${#_SLUGS[@]}" ] || blind "the ALLOWED_SET_SLUGS block declares $DECLARED entry/entries, but only ${#_SLUGS[@]} could be read.
  Generating the contract from the shorter list would publish it to the mirror, whose producer would build
  one fewer set while PASSING and return 404 to buyers. Review sets.ts: single quotes,
  a digit or hyphen in a code, or a multiline format are valid changes that this
  extractor does NOT recognize."
SLUGS="${_SLUGS[*]}"

# The add-ons, the base and the enterprise code: `set-sku-matrix.sh` needs them to compose the
# SKUs and for its two-way correspondence (every code of a slug is BASE or an add-on, and
# every add-on appears in some slug). Without them the mirror would have the slugs and could not validate them.
ADDON_DECL="$(sed -n 's/^export const ADDON_CODES = \[\(.*\)\] as const;/\1/p' "$T")"
[ -n "$ADDON_DECL" ] || blind "ADDON_CODES is not in the single-line format this extractor recognizes; add-ons will not be guessed"
mapfile -t _ADDONS < <(printf '%s\n' "$ADDON_DECL" | command grep -oE '"[a-z]+"' | tr -d '"')
_N_COMMAS="$(printf '%s' "$ADDON_DECL" | tr -cd ',' | wc -c | tr -d ' ')"
[ "$((_N_COMMAS + 1))" = "${#_ADDONS[@]}" ] || blind "ADDON_CODES declares $((_N_COMMAS + 1)) code(s), but only ${#_ADDONS[@]} could be read: an unread add-on leaves its tag out of ALL builds"
ADDONS="${_ADDONS[*]}"

BASE="$(sed -n 's/^export const BASE_CODE = "\([a-z]*\)";/\1/p' "$T")"
ENTC="$(sed -n 's/^export const ENTERPRISE_CODE = "\([a-z]*\)";/\1/p' "$T")"
[ -n "$BASE" ] && [ -n "$ENTC" ] || blind "could not read BASE_CODE/ENTERPRISE_CODE from sets.ts"
# The Engineer code (self_hosted.engineer) is a licence slug of its own with no build of its own: it
# downloads the biz archive (artifactSetFor). The mirror's set-sku-matrix.sh needs it to tell that slug
# from a slug whose codes are neither the base nor an add-on.
ENGC="$(sed -n 's/^export const ENGINEER_CODE = "\([a-z]*\)";/\1/p' "$T")"
[ -n "$ENGC" ] || blind "could not read ENGINEER_CODE from sets.ts"
case " $SLUGS " in *" $ENGC "*) ;; *) blind "ENGINEER_CODE '$ENGC' is not in ALLOWED_SET_SLUGS: the gate would not serve the slug the contract names" ;; esac

printf '# SPDX-FileCopyrightText: 2026 Olivares AI\n'
printf '# SPDX-License-Identifier: AGPL-3.0-only\n'
printf '#\n'
printf '# GENERATED by scripts/render-download-contract.sh — DO NOT edit by hand.\n'
printf '# Authority: commercial/license-worker/src/download/{artifacts,sets}.ts (excluded because they are\n'
printf '# LicenseRef-Olivares-Commercial). These facts are exported so the\n'
printf '# PUBLISHED tree can check its producer without the commercial source.\n'
printf '# `lint:download-contract` regenerates and compares: any difference FAILS.\n'
printf 'artifact_basename_prefix=%s\n' "$PREFIX"
printf 'artifact_key_shape=%s\n' "$KEY"
printf 'artifact_filename_shape=%s\n' "$FNAME"
printf 'allowed_set_slugs=%s\n' "$SLUGS"
printf 'addon_codes=%s\n' "$ADDONS"
printf 'base_code=%s\n' "$BASE"
printf 'enterprise_code=%s\n' "$ENTC"
printf 'engineer_code=%s\n' "$ENGC"
