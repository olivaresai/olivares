#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-runtime-base.sh — the agent runtime base is one AlmaLinux image pinned by its index
# digest, Node.js is one even (LTS) line of its AppStream, and Dockerfile.release is where both
# are read.
#
# WHY. A Dependabot update on 2026-10-10 moved Dockerfile.release and Dockerfile's runtime stage
# from node:24-trixie-slim to node:25-trixie-slim. Node 25 is an odd release line: it never
# becomes LTS and got no security releases after 2026-06-01, so the 0.1 image shipped an
# end-of-life Node. patch-velocity parsed the pin with a hard-coded node:24 pattern, found
# nothing, and its weekly rescan stopped before the scanners ran. The runtime now takes Node from
# AlmaLinux's AppStream (nodejs24), whose odd lines are as short-lived.
#
# THE RULE. Dockerfile.release's FROM lines are exactly, in this order,
#   FROM --platform=linux/amd64/v2 quay.io/almalinuxorg/almalinux:<major>@sha256:<64 hex> AS base-amd64
#   FROM --platform=linux/arm64 quay.io/almalinuxorg/almalinux:<major>@sha256:<the same> AS base-arm64
#   FROM base-${TARGETARCH} AS base
#   FROM scratch
# followed by `COPY --from=base / /` (amd64 is AlmaLinux's x86_64_v2 build: the image's CPU floor;
# the scratch stage keeps that build's "variant: v2" out of the image's own configuration, so the
# manifest list offers plain linux/amd64), and the last four FROM lines of
# Dockerfile (its runtime stage) are the same lines. Both files install one nodejs<major> with its
# nodejs<major>-npm, the same even major. On success it prints `<image> <digest>` on stdout for
# patch-velocity's drift step, so the workflow has no second copy of the base.
#
# Exit 0 = CLEAN. Exit 1 = VIOLATION. Exit 2 = COULD NOT LOOK (a file is missing or unreadable).
#
# USAGE: scripts/check-runtime-base.sh [ROOT]   (default: this script's repository)
set -euo pipefail
export LC_ALL=C

PROG=check-runtime-base
root="${1:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)}"

for f in packaging/container/Dockerfile.release Dockerfile; do
	if [ ! -r "$root/$f" ]; then
		printf '%s: COULD NOT LOOK — %s is missing or unreadable; this is not a clean verdict\n' "$PROG" "$root/$f" >&2
		exit 2
	fi
done

violation() {
	printf '%s: VIOLATION — %s\n' "$PROG" "$1" >&2
	exit 1
}

# Instructions are case-insensitive and may be indented; such a FROM is found here and then
# refused by the canonical pattern below, never skipped.
froms() { grep -iE '^[[:space:]]*FROM[[:space:]]' "$1" || true; }
release_from="$(froms "$root/packaging/container/Dockerfile.release")"
[ "$(printf '%s\n' "$release_from" | grep -ciE '^[[:space:]]*FROM')" = 4 ] ||
	violation "Dockerfile.release must have exactly four FROM lines (base-amd64, base-arm64, base-\${TARGETARCH} AS base, scratch), found: ${release_from:-none}"
runtime_from="$(froms "$root/Dockerfile" | tail -n 4)"
[ "$runtime_from" = "$release_from" ] ||
	violation "Dockerfile's runtime stage ($runtime_from) is not Dockerfile.release's base ($release_from); keep one pinned runtime"
amd64="$(printf '%s\n' "$release_from" | sed -n 1p)" arm64="$(printf '%s\n' "$release_from" | sed -n 2p)"
re='^FROM --platform=linux/amd64/v2 (quay\.io/almalinuxorg/almalinux:([1-9][0-9]*))@(sha256:[0-9a-f]{64}) AS base-amd64$'
[[ "$amd64" =~ $re ]] ||
	violation "Dockerfile.release's first FROM ($amd64) is not AlmaLinux's x86_64_v2 build pinned by digest: FROM --platform=linux/amd64/v2 quay.io/almalinuxorg/almalinux:<major>@sha256:<digest> AS base-amd64"
image="${BASH_REMATCH[1]}" digest="${BASH_REMATCH[3]}"
[ "$arm64" = "FROM --platform=linux/arm64 $image@$digest AS base-arm64" ] ||
	violation "Dockerfile.release's second FROM ($arm64) is not the same index for arm64: FROM --platform=linux/arm64 $image@$digest AS base-arm64"
[ "$(printf '%s\n' "$release_from" | sed -n 3p)" = 'FROM base-${TARGETARCH} AS base' ] ||
	violation 'Dockerfile.release'"'"'s third FROM must be: FROM base-${TARGETARCH} AS base'
[ "$(printf '%s\n' "$release_from" | sed -n 4p)" = 'FROM scratch' ] ||
	violation 'Dockerfile.release'"'"'s fourth FROM must be: FROM scratch (a stage of the target platform itself, so the image does not carry the base'"'"'s variant)'
for f in packaging/container/Dockerfile.release Dockerfile; do
	[ "$(grep -A1 -xF 'FROM scratch' "$root/$f" | tail -n 1)" = 'COPY --from=base / /' ] ||
		violation "$f must copy the base whole right after FROM scratch: COPY --from=base / /"
done
for f in packaging/container/Dockerfile.release Dockerfile; do
	majors="$(grep -oE '(^|[[:space:]])nodejs[0-9]+(-npm)?([[:space:]]|$)' "$root/$f" | tr -d '[:space:]' | sed 's/-npm$//' | sort -u)"
	[ "$(printf '%s\n' "$majors" | grep -c .)" = 1 ] ||
		violation "$f must install exactly one Node.js line (nodejs<major> and nodejs<major>-npm), found: ${majors:-none}"
	major="${majors#nodejs}"
	[[ "$major" =~ ^[1-9][0-9]*$ ]] || violation "$f installs Node.js '$majors', not nodejs<major>"
	grep -qE "(^|[[:space:]])nodejs$major-npm([[:space:]]|\$)" "$root/$f" ||
		violation "$f installs nodejs$major without nodejs$major-npm"
	[ $((major % 2)) = 0 ] ||
		violation "$f installs Node $major, an odd release line that never becomes LTS and reaches end of life within months; use the current even (LTS) line"
	[ -z "${node_major:-}" ] || [ "$node_major" = "$major" ] ||
		violation "Dockerfile installs nodejs$major and Dockerfile.release nodejs$node_major; keep one Node line"
	node_major="$major"
done
printf '%s %s\n' "$image" "$digest"
