#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The README and docs-home gallery images that a capture run writes (scripts/docs-captures-publications.txt). No browser
# and no binary: it reads the list, the spec, the held list and the pages that name the images, and drives
# check_publications (scripts/lib/capture-publications.sh) over fixtures. It fails when
#   - an image a page names is not a target of the list, or a target is named by no page (the run would take an image
#     nothing shows, or leave one a page shows to a hand);
#   - a target is missing from the spec's PUBLICATIONS, or the spec has one the list does not;
#   - the spec spells a path of its own instead of reading the list's;
#   - a target no flow can photograph is not held;
#   - a run did not take a target the candidate can show, or took it under another path than the list's, or the image
#     was not copied to its path.
set -euo pipefail
ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
SPEC="$ROOT/web/e2e/docs-captures.spec.ts"
. "$ROOT/scripts/lib/capture-publications.sh"
fail=0
ok() { printf 'ok   %s\n' "$1"; }
bad() { printf 'FAIL %s\n' "$1" >&2; fail=1; }
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT

targets="$(publication_targets "$ROOT")" || { echo "FAIL the publications list cannot be read" >&2; exit 2; }
ids="$(awk '{ print $1 }' <<<"$targets" | sort)"
stems="$(awk '{ print $3 }' <<<"$targets" | sort)"

[ -z "$(uniq -d <<<"$ids")" ] && [ -z "$(uniq -d <<<"$stems")" ] && ok 'no id and no path is listed twice' || bad 'an id or a path is listed twice'
bad_edition="$(awk '$2 !~ /^(community|engineer|business)$/ { print $1 }' <<<"$targets")"
[ -z "$bad_edition" ] && ok 'every target names the edition its screen needs' || bad "no edition (community, engineer or business) for: $bad_edition"

# The pages that name the images: every one is a target, every target is named.
named="$(
  {
    grep -hoE '\.github/assets/readme-overview-(light|dark)\.webp' "$ROOT"/README.md
    grep -hoE '/overview/[0-9]+-[a-z-]+-(light|dark)\.webp' "$ROOT/docs-site/src/content/docs/index.mdx" | sed 's#^#docs-site/public#'
  } | sed -E 's/-(light|dark)\.webp$//' | sort -u
)"
listed="$stems"
if [ "$named" = "$listed" ]; then ok "the README and the docs home name exactly the $(wc -l <<<"$listed") listed images"
else bad "the pages and the list differ:$(printf '\n%s' "$(diff <(echo "$named") <(echo "$listed") || true)")"; fi

# The localized READMEs show the same image as README.md: the dark capture, which reads on a light and a dark page.
readme_images="$(grep -hoE '\.github/assets/readme-overview-(light|dark)\.webp' "$ROOT/README.md" | sort -u)"
[ -n "$readme_images" ] || bad 'README.md names no console capture'
for f in "$ROOT"/docs/i18n/README.*.md; do
  [ "$(grep -hoE '\.github/assets/readme-overview-(light|dark)\.webp' "$f" | sort -u)" = "$readme_images" ] ||
    bad "${f##*/} does not name the console capture README.md names ($readme_images)"
done
for f in "$ROOT"/docs-site/src/content/docs/*/index.mdx; do
  case "$f" in */2026-06/*) continue ;; esac
  n="$(grep -hoE '/overview/[0-9]+-[a-z-]+-(light|dark)\.webp' "$f" | sort -u | wc -l)"
  [ "$n" -eq 28 ] || bad "${f#"$ROOT"/} names $n gallery images, not 28"
done

# Every listed image is a file at its path today (a path nobody can write to is a path nobody can publish to).
missing="$(while read -r _ _ stem; do for t in light dark; do [ -f "$ROOT/$stem-$t.webp" ] || echo "$stem-$t.webp"; done; done <<<"$targets")"
[ -z "$missing" ] && ok 'every listed image is published at its path' || bad "not at its path: $missing"

# The spec and the list agree, and the spec spells no path.
spec_ids="$(awk "/^const PUBLICATIONS/,/^\]\$/" "$SPEC" | grep -oE "id: '(readme|gallery)-[a-z0-9-]+'" | sed -E "s/id: '(.*)'/\1/" | sort)"
[ -n "$spec_ids" ] || bad 'the spec declares no PUBLICATIONS'
if [ "$spec_ids" = "$ids" ]; then ok 'PUBLICATIONS in the spec has the ids of the list'; else bad "PUBLICATIONS and the list differ:$(printf '\n%s' "$(diff <(echo "$spec_ids") <(echo "$ids") || true)")"; fi
paths_in_spec="$(grep -vE '^[[:space:]]*//' "$SPEC" | grep -nE '\.github/assets|docs-site/public|/overview/' || true)"
[ -z "$paths_in_spec" ] && ok 'the spec reads every path from the list' || bad "the spec spells a path of its own: $paths_in_spec"
grep -qF "'../scripts/docs-captures-publications.txt'" "$SPEC" && ok 'the spec reads the list' || bad 'the spec does not read scripts/docs-captures-publications.txt'

# Every publication has an implemented flow. A hold can never stand in for a fresh image.
if sed -n '/^const PUBLICATIONS/,/^\]/p' "$SPEC" | grep -F 'noFlow:' >/dev/null; then
  bad 'a publication has no capture flow'
fi

fixture() { # name -> prints the root; the run is $root/run
  local r="$T/$1"
  mkdir -p "$r/scripts" "$r/run/publish" "$r/.github/assets"
  printf '# list\nreadme-a community .github/assets/a\nreadme-b community .github/assets/b\n' >"$r/scripts/docs-captures-publications.txt"
  printf '# held\n' >"$r/scripts/docs-captures-held.txt"
  mkdir -p "$r/run/publish/.github/assets"
  for s in a b; do for t in light dark; do
    printf 'image %s %s' "$s" "$t" >"$r/run/publish/.github/assets/$s-$t.webp"
    cp "$r/run/publish/.github/assets/$s-$t.webp" "$r/.github/assets/$s-$t.webp"
  done; done
  printf '%s' "$r"
}
expect() { # name, wanted rc, root
  local rc=0 out
  out="$(check_publications "$3" "$3/run" "${4:-published}" 2>&1)" || rc=$?
  if [ "$rc" = "$2" ]; then ok "$1"; else bad "$1: rc=$rc, wanted $2: $out"; fi
}
r="$(fixture good)"; expect 'a run that took every target and published them is accepted' 0 "$r"
r="$(fixture missing)"; rm "$r/run/publish/.github/assets/b-dark.webp"; expect 'a target the run did not take fails' 1 "$r"
expect 'staging rejects a missing target before replacing the published image' 1 "$r" staged
r="$(fixture moved)"; mkdir -p "$r/run/publish/other"; mv "$r/run/publish/.github/assets/a-light.webp" "$r/run/publish/other/a-light.webp"; expect 'a target written to another path than the list names fails' 1 "$r"
r="$(fixture unpublished)"; rm "$r/.github/assets/a-light.webp"; expect 'a target not copied to its path fails' 1 "$r"
r="$(fixture stale)"; printf 'an earlier image' >"$r/.github/assets/a-dark.webp"; expect 'a published image that is not the run'"'"'s fails' 1 "$r"
expect 'a complete stage may replace an older published image' 0 "$r" staged
r="$(fixture held)"; rm "$r/run/publish/.github/assets/b-light.webp" "$r/run/publish/.github/assets/b-dark.webp"; printf 'readme-b 2026-11-18 | Test Maintainer | held for a test\n' >>"$r/scripts/docs-captures-held.txt"; expect 'a held referenced target still needs both current takes' 1 "$r"
r="$(fixture empty)"; : >"$r/scripts/docs-captures-publications.txt"; expect 'an empty list is not a pass' 2 "$r"
[ "$fail" = 0 ]
