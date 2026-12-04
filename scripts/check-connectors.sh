#!/bin/sh
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-connectors.sh — connector inventory honesty guards (E4).
#
# This is intentionally a small POSIX-sh lint. It re-derives mechanical connector
# classes from source signals, rather than trusting docs/ai-context/CONNECTORS.md.
# The LiveSource Fetch check is a grep heuristic: live content connectors may keep
# s.Store.Fetch(docID) as the export-mode fallback, but the same file must dispatch
# to s.fetchLive(ctx, docID) first.

set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

fail=0
tmp_noops="$(mktemp)"
trap 'rm -f "$tmp_noops"' EXIT

contract_lib_dirs="$(python3 - <<'PY'
import runpy
print(" ".join(sorted(runpy.run_path("scripts/lib/connector_census.py")["CONTRACT_LIB_DIRS"])))
PY
)"
is_contract_lib() {
	case "$1" in
		interop) return 0 ;;
	esac
	case " $contract_lib_dirs " in
		*" $1 "*)
			return 0
			;;
	esac
	return 1
}

is_git_host_adapter() {
	# gitpublish implements its own Host and modules/gitpublish.Git contracts;
	# it is a module write adapter, not a library, SDK source/output, or plugin.
	case "$1" in
		gitpublish) return 0 ;;
	esac
	return 1
}

is_noop_allowlisted() {
	case "$1" in
		spiffe)
			return 0
			;;
	esac
	return 1
}

# `find ... -exec grep -Eq {} +` reports FIND's status, and with `+` find exits 0 when it
# matched no files at all — grep never runs. So a connector directory with no Go sources
# answered "yes, the pattern is there", and every caller reads a 0 from this function as
# a class signal being PRESENT. The file list is now materialised first, and an empty
# list is a NO rather than a yes.
grep_go() {
	dir="$1"
	pattern="$2"
	# `testdata/` is pruned for the same reason `_test.go` already was: what lives under it
	# is INPUT to a test, not shipped code, and Go itself ignores those trees when building.
	# A fixture that happens to contain the pattern would otherwise classify a connector on
	# evidence that proves nothing about what the connector does.
	files="$(find "$dir" \
		-path '*/node_modules' -prune -o \
		-name 'testdata' -prune -o \
		-name '*_test.go' -prune -o \
		-name '*.go' -type f -print 2>/dev/null)"
	[ -n "$files" ] || return 1
	printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 -r grep -Eq "$pattern" 2>/dev/null
}

has_plugin_main() {
	dir="$1"
	[ -d "$dir/cmd" ] || return 1
	find "$dir/cmd" -mindepth 2 -maxdepth 2 -name main.go -type f -print 2>/dev/null | grep -q .
}

# ⛔ WITHOUT `connectors/` THERE IS NOTHING TO EXAMINE, AND THAT IS NOT A DISHONEST INVENTORY.
# This gate answered the absence with `find: 'connectors': No such file or directory` and an
# `exit 1`, which reads as «there are connectors that lie». They are two distinct facts and only one belongs to the
# product: the other belongs to the tree. It matters exactly where it hurts most —a shallow clone, an
# exported tree, a badly mounted runner—, because there it sends someone looking for a nonexistent defect
# while the real fact goes unsaid. Measured on 2026-08-18 on a decoy without a subject: this one was
# one of the eleven gates that answered «broken» to an absence.
#
# ⚠ And the POSITIVE CONTROL goes with it: a `connectors/` that is present but EMPTY is not approved either. «0
# problems out of 0 connectors» and «I found no connectors» are the same sentence with a different
# meaning, and the second is not a green.
if [ ! -d connectors ]; then
	echo "check-connectors: ⛔ COULD NOT CHECK: missing connectors/ in this tree." >&2
	echo "                  There is no inventory to check." >&2
	exit 2
fi
if [ -z "$(find connectors -name '*.go' -type f -print -quit 2>/dev/null)" ]; then
	echo "check-connectors: ⛔ COULD NOT CHECK: connectors/ contains no .go files." >&2
	echo "                  An empty set cannot pass: the tree may be incomplete or the files may have moved." >&2
	exit 2
fi

find connectors \
	-path '*/node_modules' -prune -o \
	-name '*_test.go' -prune -o \
	-name '*.go' -type f -print |
while IFS= read -r file; do
	awk -v file="$file" '
		function check_body(body) {
			sub(/\}.*/, "", body)
			gsub(/[[:space:];]/, "", body)
			if (body == "returnnil") {
				print file ":" start
			}
		}
		/func[[:space:]].*Gather[[:space:]]*\(.*\).*error[[:space:]]*\{/ {
			in_gather = 1
			start = FNR
			body = $0
			sub(/^[^{]*\{/, "", body)
			if (body ~ /\}/) {
				check_body(body)
				in_gather = 0
			}
			next
		}
		in_gather {
			body = body "\n" $0
			if ($0 ~ /\}/) {
				check_body(body)
				in_gather = 0
			}
		}
	' "$file"
done >"$tmp_noops"

allowed_noops=0
while IFS= read -r hit; do
	[ -n "$hit" ] || continue
	dir="${hit#connectors/}"
	dir="${dir%%/*}"
	if is_noop_allowlisted "$dir"; then
		allowed_noops=$((allowed_noops + 1))
	else
		echo "connector lint: literal no-op Gather outside allowlist: $hit" >&2
		fail=1
	fi
done <"$tmp_noops"

# aicontroltower and keycloak were no-ops here until directory inventory became Business:
# in Community their Gather now refuses with «directory inventory requires Business»
# (roster_unavailable.go), which is deny-closed, not a no-op, so only spiffe remains.
if [ "$allowed_noops" -ne 1 ]; then
	echo "connector lint: expected 1 documented no-op Gather connector, found $allowed_noops" >&2
	fail=1
fi

for dir in connectors/*; do
	[ -d "$dir" ] || continue
	base="${dir#connectors/}"

	class_signal=0
	if has_plugin_main "$dir"; then class_signal=1; fi
	if grep_go "$dir" '_[[:space:]]+sdk\.SourceConnector[[:space:]]*='; then class_signal=1; fi
	if grep_go "$dir" '_[[:space:]]+sdk\.OutputConnector[[:space:]]*='; then class_signal=1; fi
	if grep_go "$dir" '_[[:space:]]+identitysource\.GraphProvider[[:space:]]*='; then class_signal=1; fi
	if grep_go "$dir" '_[[:space:]]+contentsource\.Source[[:space:]]*='; then class_signal=1; fi
	if is_contract_lib "$base"; then class_signal=1; fi
	if is_git_host_adapter "$base"; then class_signal=1; fi
	if [ "$base" = "backstage" ]; then class_signal=1; fi

	if [ "$class_signal" -eq 0 ]; then
		# ⛔ «UNCLASSIFIED» IS DISTINGUISHED FROM «NOT A CONNECTOR», and it is not cosmetic: the message
		#    below sends you looking for an interface that is missing its registration, and in the most frequent case nothing
		#    is missing — it is a RESIDUE directory that someone left under `connectors/`. It happened to
		#    another contributor on 2026-08-18: an EMPTY, untracked `connectors/tools/surfacesdump`,
		#    left over from a census, brought down its push and cost it ten minutes looking for a missing registration.
		#    Git does not version empty directories, so it does not even show up in a `git status`.
		if [ -z "$(find "$dir" -name '*.go' -not -path '*/node_modules/*' -print -quit 2>/dev/null)" ]; then
			echo "connector lint: $dir contains no .go files; it is residue under connectors/, not an unclassified connector. Delete it or move it elsewhere." >&2
		else
			echo "connector lint: unclassified top-level connector dir: $dir" >&2
		fi
		fail=1
	fi

	if grep_go "$dir" '_[[:space:]]+contentsource\.LiveSource[[:space:]]*='; then
		find "$dir" \
			-path '*/node_modules' -prune -o \
			-name '*_test.go' -prune -o \
			-name '*.go' -type f -print |
		while IFS= read -r gofile; do
			if grep -q 'return[[:space:]]*s\.Store\.Fetch(docID)' "$gofile" &&
				! grep -q 'return[[:space:]]*s\.fetchLive(ctx, docID)' "$gofile"; then
				echo "connector lint: LiveSource Fetch fallback without live dispatch: $gofile" >&2
				exit 9
			fi
		done || fail=1
	fi
done

if [ "$fail" -ne 0 ]; then
	echo "Connector lint FAILED." >&2
	exit 1
fi

echo "Connector lint OK: no unexpected no-op Gather, no unclassified dirs, LiveSource Fetch dispatch present."
