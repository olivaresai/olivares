# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
# Cache compiled helpers by source content. Publish completed binaries by atomic rename.
# Build failures remain failures; an unavailable cache falls back to building.

# olivares_cached_gate_bin <module-directory> <name>
#
# Prints on stdout the path of a binary built from that module. Returns 1 if it
# could not be built — whoever calls it translates that into their own «could not look».
olivares_cached_gate_bin() {
	local srcdir="$1" name="$2"
	local base="${TMPDIR:-/workspace/.olivares-tmptest}/olivares-gate-bin"

	# Without sha256sum there is no possible key: it is built into a temporary and returned. The
	# saving is lost; correctness is not.
	if ! command -v sha256sum >/dev/null 2>&1 || ! mkdir -p "$base" 2>/dev/null; then
		local fallback
		fallback="$(mktemp "${TMPDIR:-/workspace/.olivares-tmptest}/${name}.XXXXXX")" || return 1  # mktemp-keep: fallback a library: returned to the caller as the binary to run (only without sha256sum)
		(cd "$srcdir" || exit 1; GOWORK=off go build -o "$fallback" .) || { rm -f "$fallback"; return 1; }
		printf '%s\n' "$fallback"
		return 0
	fi

	# The key: the content of EVERYTHING that goes into the binary. `LC_ALL=C sort` fixes the
	# order so that the key does not depend on the locale of whoever computes it.
	local key
	key="$(find "$srcdir" -maxdepth 1 -type f \( -name '*.go' -o -name 'go.mod' -o -name 'go.sum' \) \
		-print0 2>/dev/null | LC_ALL=C sort -z | xargs -0 sha256sum 2>/dev/null | sha256sum | cut -c1-32)" || return 1
	[ -n "$key" ] || return 1

	# ⛔ A CACHE WITHOUT PRUNING IS A SLOW DISK LEAK, and here the disk is a
	# measured resource: `/workspace` was at **96 %** on 2026-08-27 and `disk-headroom` rejects
	# pushes below its floor. Each binary weighs a few MB and there is one per
	# source VERSION, so the count is set by how many people edit the guards.
	# Those older than seven days are pruned, quietly and without blocking: on Linux unlinking
	# a binary that another process is executing is safe —the inode lives until it
	# closes—, and deleting ANOTHER process's file breaks nothing for it: it rebuilds, which
	# is what it did before this cache existed.
	find "$base" -maxdepth 1 -type f -mtime +7 -delete 2>/dev/null || true

	local cached="$base/$name-$key"
	if [ -x "$cached" ]; then
		printf '%s\n' "$cached"
		return 0
	fi

	local tmp
	tmp="$(mktemp "$base/$name-$key.XXXXXX")" || return 1  # mktemp-keep: tmp a library sets no EXIT trap of its caller; moved into the cache below or removed
	if ! (cd "$srcdir" || exit 1; GOWORK=off go build -o "$tmp" .); then
		rm -f "$tmp"
		return 1
	fi
	# Atomic rename within the same filesystem. If another process won the
	# race, theirs is byte for byte the same binary: the key is the content.
	mv -f "$tmp" "$cached" 2>/dev/null || { rm -f "$tmp"; return 1; }
	printf '%s\n' "$cached"
}
