#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Community installation surfaces only; fleet publication is checked in the private distribution.
# Bind current install prose to both a measured publication state and a real
# producer. This is deliberately network-free: changing a live state requires
# updating the dated witness first, then making every affected command agree.
#
# THREE PUBLICATION RESULTS, NOT TWO (2026-09-24). A surface is `published`, `not-published` or
# `publication-unverified`. The third is an INABILITY: every read that could settle the state was
# refused or unreadable, and a refusal is not an absence. It carries its `inabilities` (when, what
# was asked, what answered). The Helm OCI chart, the one surface published outside the engine
# release, states its result causally: `published` only with a digest-bound `publication`
# (identity, digest, the chart version of deploy/helm/olivares/Chart.yaml); `not-published` only
# with an authoritative `absence` whose scope is stated; otherwise it is publication-unverified.
#
# Two answers from one witness. The default run is the docs gate: it binds the prose to whatever
# the witness can say (an unverified surface keeps its source install documented and refuses every
# remote-install or absence claim) and names the inability. `--qualify` is the publication
# qualification: 0 only when every surface's result was observed; any publication-unverified
# surface is INABILITY (exit 2), never a qualification.
#
# Usage: check-install-docs.sh [--qualify]
set -uo pipefail
LC_ALL=C
export LC_ALL

ROOT="${OLIVARES_ROOT:-$(unset CDPATH; cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)}"

fail() { printf 'check-install-docs: FINDING — %s\n' "$*" >&2; exit 1; }
blind() { printf 'check-install-docs: COULD NOT CHECK — %s\n' "$*" >&2; exit 2; }

QUALIFY=0
case "${1:-}" in
--qualify) QUALIFY=1 ;;
"") ;;
*) blind "unknown argument: $1 (usage: check-install-docs.sh [--qualify])" ;;
esac

for tool in jq grep find sort awk mktemp sed wc tr readlink; do
	command -v "$tool" >/dev/null 2>&1 || blind "missing required tool: $tool"
done
[ -r "$ROOT/RELEASE-VERSION" ] || blind "cannot read $ROOT/RELEASE-VERSION"

version="$(awk '!/^[[:space:]]*(#|$)/ { print; exit }' "$ROOT/RELEASE-VERSION")"
# The witness is bound to the current two-number release identity.
grep -Eq '^([1-9]|1[0-9]|2[0-4])\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' <<<"$version" || blind 'RELEASE-VERSION must be MAJOR.MINOR.PATCH'

plain_version="$version"

# ⛔ THE WITNESS PATH IS DERIVED FROM THE CANON, NOT WRITTEN DOWN. It used to name
# v26.8.0 as a literal default, so re-deriving RELEASE-VERSION for the next cut left this
# gate binding the PREVIOUS release's witness to the NEW version and failing with "not bound
# to <canon>" — a true complaint about the wrong file. One release, one dated witness, and
# the name of the current one is a function of the canon. An earlier release keeps its own
# file beside it: docs/releases/ is the ledger, and nothing here rewrites a past entry.
STATE="${OLIVARES_INSTALL_SURFACES:-$ROOT/docs/releases/$version-install-surfaces.json}"
[ -r "$STATE" ] || blind "cannot read $STATE (the witness for $version; one release, one dated witness)"

if ! jq -e --arg version "$version" '
  type == "object" and
  ((keys | sort) == (["$comment","measured_at","schema","surfaces","version"] | sort)) and
  .schema == "olivares.ai/install-surfaces/v1" and .version == $version and
  (.measured_at | type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$")) and
  (.surfaces | type == "array" and length == 7) and
  ([.surfaces[].id] | sort == [
    "archives","docker-hub","ghcr","github-release","homebrew","installer","native-packages"
  ]) and
  ([.surfaces[].id] | length == (unique | length)) and
  (all(.surfaces[];
    ((keys | sort) as $k | ["evidence","id","producer","prose","status"] as $base |
      $k == ($base | sort) or
      (.status == "publication-unverified" and $k == ($base + ["inabilities"] | sort)) or
      (.status == "not-published" and $k == ($base + ["absence"] | sort)) or
      (.status == "published" and $k == ($base + ["publication"] | sort))) and
    (.status == "published" or .status == "not-published" or .status == "publication-unverified") and
    (if .status == "publication-unverified" then
      (.inabilities | type == "array" and length >= 1 and all(.[];
        type == "object" and ((keys | sort) == ["answer","observed_at","request"]) and
        (.observed_at | type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$")) and
        (.request | type == "string" and length > 10) and (.answer | type == "string" and length > 5)))
    else true end) and
    (.evidence | type == "string" and length > 20) and
    (.producer | type == "object" and (keys | sort) == ["matches","path"] and
      (.path | test("^[A-Za-z0-9._/-]+$")) and (.matches | type == "string" and length > 0)) and
    (.prose | type == "object" and (keys | sort) == ["contains","path"] and
      (.path | test("^[A-Za-z0-9._/-]+$")) and (.contains | type == "string" and length > 0))))
' "$STATE" >/dev/null 2>&1; then
	fail "install-surface witness is malformed, incomplete, duplicated, or not bound to $version: $STATE"
fi

contains() { # contains <file> <literal> <role>
	local file="$1" needle="$2" role="$3" rc=0
	[ -r "$file" ] || blind "$role file is unreadable: $file"
	grep -Fq -- "$needle" "$file" || rc=$?
	case "$rc" in
	0) ;;
	1) fail "$role anchor is absent from ${file#"$ROOT/"}: $needle" ;;
	*) blind "grep failed with rc=$rc while reading $file" ;;
	esac
}

matches() { # matches <file> <extended-regexp> <role>
	local file="$1" pattern="$2" role="$3" rc=0
	[ -r "$file" ] || blind "$role file is unreadable: $file"
	grep -Eq -- "$pattern" "$file" || rc=$?
	case "$rc" in
	0) ;;
	1) fail "$role active anchor is absent from ${file#"$ROOT/"}: $pattern" ;;
	*) blind "grep failed with rc=$rc while reading $file" ;;
	esac
}

# Every public claim has a source producer and an explicit prose anchor. The
# status is not inferred from the existence of a workflow: Helm proves why those
# are distinct facts (producer present, publication unverified).
while IFS=$'\t' read -r producer_path producer_pattern prose_path prose_anchor; do
	matches "$ROOT/$producer_path" "$producer_pattern" "producer"
	contains "$ROOT/$prose_path" "$prose_anchor" "prose"
done < <(jq -r '.surfaces[] | [.producer.path,.producer.matches,.prose.path,.prose.contains] | @tsv' "$STATE")

# The package command is derived from the producers' literal naming templates, then checked
# against the filenames that the dated release witness says were measured. A generic wildcard
# cannot hide a wrong public filename. GoReleaser names the archives. The native packages have
# no GoReleaser section any more: scripts/build-native-release-packages.py builds them from the
# release archives with the formats that packaging/nfpm/packages.json declares, so those two
# files are the producer, and the formats are read as data, not matched as text.
contains "$ROOT/.goreleaser.yaml" '{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}' "archive name producer"
contains "$ROOT/scripts/build-native-release-packages.py" "olivares_{version}_linux_{arch}.{ext}" "native-package name producer"
[ -r "$ROOT/packaging/nfpm/packages.json" ] || blind "native-package format producer file is unreadable: $ROOT/packaging/nfpm/packages.json"
native_formats="$(jq -c '[.nfpms[]?.formats]' "$ROOT/packaging/nfpm/packages.json")" \
	|| blind "jq failed while reading the native-package formats in packaging/nfpm/packages.json"
case "$native_formats" in
*'["deb","rpm","apk"]'*) ;;
*) fail "native-package format producer: packaging/nfpm/packages.json declares $native_formats, not deb, rpm and apk" ;;
esac
package_doc="$ROOT/docs-site/src/content/docs/how-to/install-from-packages.md"
contains "$package_doc" "olivares_${plain_version}_linux_amd64.deb" "package command"
contains "$package_doc" "olivares_${plain_version}_linux_amd64.rpm" "package command"
contains "$package_doc" "olivares_${plain_version}_linux_amd64.apk" "package command"
contains "$package_doc" 'arm64' "package architecture"
contains "$package_doc" 'draft: false' "published package guide"
matches "$ROOT/docs-site/astro.config.mjs" "^[[:space:]]*\\{ label: 'Install from a package', slug: 'how-to/install-from-packages' \\},$" "package guide route"

tmp="$(mktemp -d "${TMPDIR:-/tmp}/check-install-docs.XXXXXX")" || blind "cannot create scratch directory"
trap 'rm -rf "$tmp"' EXIT
current="$tmp/current-docs"
if ! find "$ROOT/docs-site/src/content/docs" -type f \
	! -path '*/2026-06/*' \( -name '*.md' -o -name '*.mdx' \) -print | sort >"$current"; then
	blind "cannot enumerate current docs-site prose"
fi
[ -s "$current" ] || blind "current docs-site census is empty"

# ── THE PACKAGE FILENAME IS CHECKED IN EVERY LOCALE, NOT ONLY IN ENGLISH ────
# The three literals above are the English guide's, and they were the ONLY three of
# twenty-one that anything checked. Measured on the v26.9.1 cut: after the version sweep,
# `olivares_<previous>_linux_amd64.{deb,rpm,apk}` survived in all seven locales, because
# NEITHER arm of check-release-version.sh could see that shape then — both token regexes ended
# on `\b` and the next character is `_`, a word character, so there was no boundary. Its
# documentation arm now reads the complete token and judges this name; its pin census does not.
# The HYPHEN form of the same name matches and has a case of its own; the UNDERSCORE form
# is the one GoReleaser actually produces.
#
# No release number is written in this comment, and that is not shyness: this script is
# scanned by the pin census of check-release-version.sh, which exempts only its OWN
# fixtures. The first draft spelled the hyphen form with a real past version and the gate
# refused the push, naming this line. A gate that catches its sibling's prose is the gate
# working.
#
# Same discipline as the three sibling loops below: enumerate the locales from the tree and
# check the LITERAL a reader copies, so an omitted translation is independently red rather
# than covered by its English original.
list="$tmp/install-from-packages.md"
find "$ROOT/docs-site/src/content/docs" -type f -name 'install-from-packages.md' ! -path '*/2026-06/*' -print | sort >"$list" \
	|| blind "cannot enumerate install-from-packages.md"
[ "$(wc -l <"$list" | tr -d ' ')" = 7 ] || fail "expected seven current package guides"
while IFS= read -r file; do
	for ext in deb rpm apk; do
		contains "$file" "olivares_${plain_version}_linux_amd64.$ext" "localized package command"
	done
	contains "$file" 'arm64' "localized package architecture"
	contains "$file" 'draft: false' "published localized package guide"
done <"$list"

# First-release stale claims are barred from the current public surfaces. This
# intentionally excludes the dated 2026-06 snapshot, which records what readers
# were told then rather than what they should do now.
#
# ── DOCUMENTATION SCOPE: docs/ IS WALKED, NOT LISTED (added 2026-09-03) ──────
# The census below enumerated its members by hand and `docs/` was in NONE of them,
# so a whole class of release-bearing prose was scanned by neither arm. Measured on
# the landed tree with the tag already cut: 29 stale lines in 11 files — the six
# launch texts posts from, the launch README, the video script, the release
# checklist, its review notes, and `docs/trust/one-pager.md`, which is the trust
# one-pager an evaluator reads.
#
# Listing the files that happened to be reported would have rebuilt the exact blind
# spot this closes; the twelfth declarant would be born invisible. The prunes carry
# over the sibling gate's rule AND its warning (check-release-version.sh, 2026-08-14):
# EXACT directory names, never substrings, so a live `archived-decisions/` is not
# swallowed by a prune meant for `archive/`. `find -name` is an exact match by
# construction, which is why the walk is written this way and not with `-path '*adr*'`.
stale="$tmp/stale-release-hits"
: >"$stale"
scan_files=(
	"$ROOT/README.md"
	"$ROOT/docs/i18n/README.de.md" "$ROOT/docs/i18n/README.es.md" "$ROOT/docs/i18n/README.fr.md"
	"$ROOT/docs/i18n/README.ja.md" "$ROOT/docs/i18n/README.ru.md" "$ROOT/docs/i18n/README.zh.md"
	"$ROOT/docs/i18n/README.uk.md" "$ROOT/docs/i18n/README.ko.md" "$ROOT/docs/i18n/README.pt.md"
	"$ROOT/INSTALL.md" "$ROOT/SECURITY.md" "$ROOT/SUPPORT.md" "$ROOT/CHANGELOG.md"
	"$ROOT/RELEASE-VERSION" "$package_doc"
)
while IFS= read -r file; do scan_files+=("$file"); done <"$current"
walked="$tmp/walked-docs"
# ⛔ THE `find` NAMES ARE QUOTED, AND IT IS NOT STYLE: the one above, unquoted,
# put this file in the class of `check-git-env-isolation.sh` — «builds a disposable repository
# AND RUNS GIT»— without this script invoking git even once. Its membership predicate
# is `mktemp -d|git init` (met by the scratch at :97, which comes from main) AND also
# `(^|[^-[:alnum:]_])git ` — and the dot of the name satisfies that character class, with a space
# after it. Result measured on 2026-09-04: the class went from 116 members to 121 and the leg gave
# BROKEN, accusing this file of not isolating a git environment it never touches.
# Quoting changes nothing for `find` (there are no metacharacters) and makes the text say what
# is meant: an exact LITERAL, which is just what the block above demands. The cause —a
# predicate that does not tell an invocation from an argument— has been reported to the owner of the gate.
if ! find "$ROOT/docs" \
	\( -type d \( -name '2026-06' -o -name 'adr' -o -name 'archive' \
		-o -name '.git' -o -name 'node_modules' -o -name 'vendor' \) -prune \) -o \
	-type f -name '*.md' -print >"$walked"; then
	blind "cannot walk docs/ for release-bearing prose"
fi
[ -s "$walked" ] || blind "docs/ walk is empty"
# The scope of the template MARKER and that of the pre-release QUALIFIER are NOT the
# same, and confusing them over-blocks. `[VERIFICAR]` is a legitimate WORK marker
# in a planning document: measured today, six live in docs/launch/PLAN-* and
# BORRADORES-*, which nobody publishes. Its subject was always the PUBLISHED prose, so it
# keeps the census of surfaces; the qualifier, which is a claim about the
# product whoever reads it, uses the whole walk.
surface_files=("${scan_files[@]}")
while IFS= read -r file; do scan_files+=("$file"); done <"$walked"

# ── THE PRE-RELEASE QUALIFIER IS BARRED ONLY ONCE THE TAG IS CUT ─────────
# RELEASE-VERSION cannot answer this: it carried v26.8.0 BEFORE the cut and after it,
# because CalVer derives the number from the intended date, not from publication. The
# witness can — `github-release`.status is the machine-readable fact, and it is the
# same file this gate already trusts for the Helm transition.
#
# WHY THE CONDITION IS THE WHOLE POINT. `docs/launch/RELEASE-CHECKLIST.md` carried:
# «If the tag isn't cut yet, every artifact must keep "build from source until
# v26.8.0" — confirm that wording is what's live.Âb That item was CORRECT. The tag
# landed on 2026-09-01, nothing re-evaluated the condition, and two days into the
# launch 29 lines still told readers to build from source. A checklist is read when
# you pass it, never when the world changes underneath; an unticked box cannot tell
# "not looked at" from "no longer applies". This gate is that missing twin: while the
# status is not-published the phrasings are TRUE and must NOT be barred (barring them
# would make a correct pre-release tree unpushable); the moment it flips, each one is
# red with its file and line.
release_status="$(jq -r '.surfaces[] | select(.id == "github-release") | .status' "$STATE")"
case "$release_status" in
published)
	# Two shapes, because the claim wraps across lines in Markdown and a same-line
	# pairing requirement measured 2 genuine misses (`launch/README.md:57` ends at
	# "until it lands, build", with "from source" on the next line).
	prerelease_pattern='no tagged release exists|no release tag exists|no public release cut yet|not yet released|pending the first public release|first release is still a draft|build from source until|until then,? build from source|public but still empty'
	# "until it lands" ALONE is not evidence: it measured 2 false positives on prose
	# about a FEATURE landing (`docs/RELEASE-EXECUTION-HANDOFF.md:50`, inside a bullet
	# deliberately kept as a retired record, and `docs/07-LICENSE-AND-OPEN-CORE.md:467`).
	# A claim about THE RELEASE landing names the release, so the version must be on the
	# same line — and taking it from RELEASE-VERSION keeps this true after the next cut.
	landing_pattern='until (it|that tag) lands'
	;;
not-published)
	prerelease_pattern=''
	landing_pattern=''
	;;
publication-unverified)
	# Whether the tag is cut decides which phrasing is barred, and nothing observed says so.
	blind "github-release publication is unverified, so whether the pre-release phrasing is barred cannot be decided (INABILITY)"
	;;
*) fail "unknown github-release publication status: $release_status" ;;
esac

# The placeholder marker is unconditional: folding it into the status-gated block would
# have silently disarmed it on every pre-release tree. The pattern accepts BOTH shapes.
# `[VERIFICAR:` was the only one checked, so a bare `[VERIFICAR]` on a published page was
# invisible — measured today: zero in scope, which is why widening it costs nothing now and
# closes the hole for the next page that lands with one. In an ERE bracket expression `]`
# must come FIRST to be a literal, hence `[]:]` and not `[:\]]`.
for file in "${surface_files[@]}"; do
	rc=0
	grep -HnEi -- '\[VERIFICAR[]:]' "$file" >>"$stale" || rc=$?
	case "$rc" in 0|1) ;; *) blind "grep failed with rc=$rc while reading $file" ;; esac
done

landing="$tmp/landing-hits"
for file in "${scan_files[@]}"; do
	[ -n "$prerelease_pattern" ] || continue
	rc=0
	grep -HnEi -- "$prerelease_pattern" "$file" >>"$stale" || rc=$?
	case "$rc" in 0|1) ;; *) blind "grep failed with rc=$rc while reading $file" ;; esac
	# NOT `grep ... | grep ...`: under `pipefail` the pipeline reports the RIGHTMOST
	# non-zero status, so a real rc=2 from the first grep is masked by the second one's
	# rc=1 — the gate would read "could not look" as "nothing found", which is the one
	# confusion this file exists to prevent.
	rc=0
	grep -HnEi -- "$landing_pattern" "$file" >"$landing" || rc=$?
	case "$rc" in 0|1) ;; *) blind "grep failed with rc=$rc while reading $file" ;; esac
	rc=0
	grep -F -- "$version" "$landing" >>"$stale" || rc=$?
	case "$rc" in 0|1) ;; *) blind "grep failed with rc=$rc while filtering $file" ;; esac
done
[ ! -s "$stale" ] || fail "public prose still describes the pre-release state:\n$(sed "s#^$ROOT/##" "$stale")"

contains "$ROOT/CHANGELOG.md" '## [Unreleased]' "changelog"
# ⛔ THE DATE IS READ FROM THE SECTION, NOT TYPED HERE. This line carried the literal
# 2026-09-01, which is the date of the FIRST cut: re-deriving the canon made it demand that
# the new release section carry the old release's date, so the gate asked for a false record.
# What must be true is the binding, not a particular day — the canon has a dated section, and
# the date is whatever that section states. The shape is pinned (ISO 8601, anchored both ends)
# so an UNDATED heading and a non-date marker are still red.
#
# WHAT THIS CANNOT SEE, SAID PLAINLY, because the literal it replaced could: a WELL-FORMED date
# that is simply the wrong day. A version-cut series is prepared before the tag exists and
# renders a sample date, and this check cannot tell that sample from the real one. Nothing in
# the tree can: the cut date is not derivable from the tree, it is an act. The control is the
# release procedure — one sed over this one heading at tag time — not a gate, and pretending
# otherwise here would be the worse failure, because a false literal blocked correct trees
# without ever catching a plausible wrong date either.
version_re="$(printf '%s' "$plain_version" | sed 's/[.]/[.]/g')"
matches "$ROOT/CHANGELOG.md" "^## \\[${version_re}\\] - [0-9]{4}-[0-9]{2}-[0-9]{2}\$" "released changelog section"
# The supported row names the canon in ITS OWN form: v-prefixed before 26.10, bare from
# 26.10 on — the row is a shipped surface, so the correction's spelling rule binds it too.
contains "$ROOT/SECURITY.md" "$version" "supported release"

unverified="$(jq -r '[.surfaces[] | select(.status == "publication-unverified") | .id] | join(", ")' "$STATE")" \
	|| blind "jq failed while listing unverified surfaces in $STATE"
n_unverified="$(jq '[.surfaces[] | select(.status == "publication-unverified")] | length' "$STATE")" \
	|| blind "jq failed while counting unverified surfaces in $STATE"
if [ "$QUALIFY" = 1 ]; then
	# The qualification answers with its verdict only: a docs "OK" line printed inside a refused
	# qualification would read as a success.
	[ -z "$unverified" ] || blind "publication NOT QUALIFIED — publication-unverified: $unverified; an inability is never a qualification"
	printf 'check-install-docs: publication qualified — %s published, %s not-published, every one observed\n' \
		"$(jq '[.surfaces[] | select(.status == "published")] | length' "$STATE")" \
		"$(jq '[.surfaces[] | select(.status == "not-published")] | length' "$STATE")"
	exit 0
fi
printf 'check-install-docs: OK — 7 Community producer/state/prose bindings (%s observed, %s publication-unverified), exact package names, 7 current package guides\n' \
	"$((7 - n_unverified))" "$n_unverified"
[ -z "$unverified" ] || printf 'check-install-docs: INABILITY — publication-unverified: %s (the docs are bound to it; the publication qualification, --qualify, answers 2)\n' "$unverified"
