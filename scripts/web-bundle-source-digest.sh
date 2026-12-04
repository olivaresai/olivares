#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Hash console source paths and Git blob hashes, from a commit or the filesystem.
# The filesystem mode includes new sources and works in archives without .git.
set -uo pipefail
LC_ALL=C
export LC_ALL

ROOT_DIR="${OLIVARES_CLONE:-$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd -P)}"
cd "$ROOT_DIR" 2>/dev/null || {
	echo "web-bundle-source-digest: ⛔ COULD NOT LOOK: $ROOT_DIR does not exist" >&2
	exit 2
}
SRC_DIR="${OLIVARES_WEB_DIR_REL:-web}"

# docs/editions.md is a bundled input too: web/vite.config.ts quotes its edition summaries.
filter_bundled() {
	grep -E "^(${SRC_DIR}/(src/|public/|index\.html|vite\.config|tsconfig|package\.json|pnpm-lock\.yaml)|docs/editions\.md)" |
		grep -vE "$(printf '\\.(test|spec)\\.(ts|tsx|js|jsx)(\t|$)')" |
		grep -vE "^${SRC_DIR}/(e2e|tests)/"
}

if [ "$#" -ge 1 ] && [ -n "${1:-}" ]; then
	# From a commit: `ls-tree` gives <mode> <type> <sha>\t<path>, which is already exactly the
	# (content, path) pair that is needed. Nothing is written to disk.
	pairs="$(git ls-tree -r "$1" -- "$SRC_DIR" docs/editions.md 2>/dev/null | awk -F'\t' '{split($1,c," "); print c[3]"\t"$2}')" || {
		echo "web-bundle-source-digest: ⛔ COULD NOT LOOK: '$1' is not a readable tree." >&2
		exit 2
	}
	if [ -z "$pairs" ]; then
		echo "web-bundle-source-digest: ⛔ COULD NOT LOOK: '$1' does not contain $SRC_DIR/." >&2
		exit 2
	fi
	entries="$(printf '%s\n' "$pairs" | awk -F'\t' '{print $2"\t"$1}' | filter_bundled | sort)"
else
    # Enumerate actual build inputs, including new source files. This also works
    # in a source archive without .git; git hash-object does not need a repository.
    dirs=("$SRC_DIR")
    for dir in "$SRC_DIR/src" "$SRC_DIR/public"; do
        [ ! -d "$dir" ] || dirs+=("$dir")
    done
    paths="$( { find "$SRC_DIR" -maxdepth 1 -type f || exit 2; \
        for dir in "${dirs[@]:1}"; do find "$dir" -type f || exit 2; done; \
        [ ! -f docs/editions.md ] || echo docs/editions.md; } | filter_bundled | sort)" || {
        echo "web-bundle-source-digest: cannot enumerate source files" >&2
        exit 2
    }
	if [ -z "$paths" ]; then
		echo "web-bundle-source-digest: ⛔ COULD NOT LOOK: no bundled source files in $SRC_DIR/." >&2
		exit 2
	fi
	# One `hash-object` per batch, not per file: there are hundreds.
	shas="$(printf '%s\n' "$paths" | tr '\n' '\0' | xargs -0 git hash-object -- 2>/dev/null)" || {
		echo "web-bundle-source-digest: ⛔ COULD NOT LOOK: git hash-object failed." >&2
		exit 2
	}
	entries="$(paste -d'\t' <(printf '%s\n' "$paths") <(printf '%s\n' "$shas"))"
fi

# POSITIVE CONTROL: an empty set is not a digest, it is an absence. Sealing «nothing» would leave the
# gate green forever, which is the failure this file exists to prevent.
n="$(printf '%s\n' "$entries" | grep -c . || true)"
if [ "${n:-0}" -eq 0 ]; then
	echo "web-bundle-source-digest: ⛔ COULD NOT LOOK: the filter left ZERO source files." >&2
	exit 2
fi

printf '%s\n' "$entries" | sha256sum | awk -v n="$n" '{print $1" "n}'
