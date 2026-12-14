#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# ci-engine-binary.sh <dest-dir> — build the engine the session-isolation proofs of modules/sessions/egress run.
#
# TestArtifactBoundSessionNetwork, TestArtifactBoundSessionForwardsOnlyItsKey and
# TestArtifactPrivilegedLoopbackStartsOrNamesCause skip unless OLIVARES_TEST_ENGINE_BIN names the engine, and
# ci/test-skips.json no longer allows that skip: whoever runs the package must build the engine first. Two callers run
# it: the battery shard (scripts/pr-suite-shards.sh run) and the development suite's go-changed leg (its plain go test lines).
#
# INPUT (stdin): what the caller is about to run: package paths, one or several per line, or a go-changed plan
# (`packages <paths>` / `group <path> <expression>`). OUTPUT (stdout): the binary's path when the egress package, its
# subtree, or an ancestor pattern that includes it is named; nothing otherwise. EXIT: 0, or 2 when the build fails
# (nothing is printed then), so a caller refuses its run instead of skipping the proofs.
#
# The development tree builds without a built console (core/internal/webui/dist/PLACEHOLDER is committed).
set -euo pipefail

dest=${1:-}
[ -n "$dest" ] || {
	echo "ci-engine-binary: usage: ci-engine-binary.sh <dest-dir>" >&2
	exit 2
}

named=0
# `|| [ -n "$line" ]`: a last line without a newline is still a line.
while IFS= read -r line || [ -n "$line" ]; do
	read -r -a words <<<"$line"
	for word in "${words[@]}"; do
		case "$word" in
		*/modules/sessions/egress | */modules/sessions/egress/... | */modules/sessions/... | */modules/... | ./...)
			named=1
			;;
		esac
	done
done
[ "$named" = 1 ] || exit 0

mkdir -p "$dest"
if ! CGO_ENABLED=0 go build -trimpath -o "$dest/olivares" github.com/olivaresai/olivares/cmd/olivares >&2; then
	echo "ci-engine-binary: the engine binary of modules/sessions/egress's isolation proofs did not build" >&2
	exit 2
fi
printf '%s\n' "$dest/olivares"
