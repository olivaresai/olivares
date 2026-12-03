#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# Writes core/driverfacts/acp_registry.json: the entries of the official ACP Registry that
# the tool table names (a Facts row's Registry id), as the registry states them today,
# trimmed to the Linux builds this server installs. The engine never reads the registry at
# run time: an install and a launch use only what this build carries.
#
# Usage: scripts/acp-registry-snapshot.sh <registry id>... > core/driverfacts/acp_registry.json
#        ACP_REGISTRY_JSON=<file> uses a saved copy of the index instead of the network.
#        ACP_REGISTRY_KEEP=<snapshot> keeps that snapshot's entries for the ids not named, as
#        they are: an agent measured on one version stays on it until it is read again.
#
# Each entry records the day its facts were read from the registry («read»).
#
# A binary entry must state the archive's SHA-256: one that does not is refused, never
# recorded without a digest. Each archive's size is the length its own origin announces
# (a HEAD request, no download); the SHA-256 is what binds the bytes.
#
# An npm entry (the registry's npx form) is resolved by npm itself, lockfile only and with
# no install script (`npm install --package-lock-only --ignore-scripts --omit=dev`): every
# package of the locked tree is recorded with the tarball and the sha512 integrity the npm
# registry states, its length (a HEAD request) and its os, cpu and libc fields (a package
# bundled inside another's tarball comes with it and is not listed). It needs
# npm on the machine that runs this script, never on the server.
set -euo pipefail

index_url=https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json
[ "$#" -gt 0 ] || { echo "usage: $0 <registry id>..." >&2; exit 64; }

if [ -n "${ACP_REGISTRY_JSON:-}" ]; then
	index=$(cat "$ACP_REGISTRY_JSON")
else
	index=$(curl -fsSL --proto '=https' --max-time 60 "$index_url")
fi

# archive_size prints the Content-Length of the final answer to a HEAD of url, or, when
# the origin states none (the npm registry answers HEAD without one), the total length of
# a one-byte range answer (Content-Range: bytes 0-0/<length>).
archive_size() {
	curl -fsSIL --proto '=https' --max-time 60 "$1" | tr -d '\r' |
		awk 'tolower($1)=="content-length:"{n=$2} END{if (n=="") exit 1; print n}' ||
		curl -fsSL --proto '=https' --max-time 60 -r 0-0 -D - -o /dev/null "$1" | tr -d '\r' |
		awk 'tolower($1)=="content-range:"{split($2" "$3, a, "/"); n=a[2]} END{if (n !~ /^[0-9]+$/) exit 1; print n}'
}

# work holds the lockfile directory of each npm agent; it is removed on every exit.
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT

# npm_entry adds the npm form of registry agent id (package spec name@version).
npm_entry() {
	local id=$1 spec=$2 entry=$3 dir name lock top bin bin_path packages='[]' row size
	name=${spec%@*}
	[ -n "$name" ] && [ "$name" != "$spec" ] || { echo "$id: the npm package $spec names no exact version" >&2; exit 65; }
	dir=$work/$id
	mkdir -p "$dir"
	printf '{"private":true}\n' >"$dir/package.json"
	(cd "$dir" && npm install --package-lock-only --ignore-scripts --omit=dev --no-audit --no-fund "$spec" >/dev/null) ||
		{ echo "$id: npm could not resolve $spec" >&2; exit 65; }
	lock=$dir/package-lock.json
	top=$(jq -ce --arg p "node_modules/$name" '.packages[$p]' "$lock") || { echo "$id: the lockfile has no $name" >&2; exit 65; }
	# The program npx runs: the package's only program, or the one named like the package.
	bin=$(jq -r --arg n "${name##*/}" 'if (.bin|type) == "string" then $n
		elif (.bin|length) == 1 then (.bin|keys[0]) elif .bin[$n] then $n else "" end' <<<"$top")
	[ -n "$bin" ] || { echo "$id: $name has no program npx would run" >&2; exit 65; }
	bin_path=$(jq -r --arg b "$bin" 'if (.bin|type) == "string" then .bin else .bin[$b] end | ltrimstr("./")' <<<"$top")
	if jq -e '.packages | to_entries[] | select(.key != "" and (.value.link // false))' "$lock" >/dev/null; then
		echo "$id: the locked tree of $spec links a package" >&2; exit 65
	fi
	while IFS= read -r row; do
		size=$(archive_size "$(jq -r .tarball <<<"$row")") || { echo "$id: no length for $(jq -r .tarball <<<"$row")" >&2; exit 65; }
		packages=$(jq -c --argjson r "$row" --argjson size "$size" '. + [$r + {size: $size}]' <<<"$packages")
	done < <(jq -c '.packages | to_entries[] | select(.key != "" and ((.value.dev // false) | not) and ((.value.inBundle // false) | not)) |
		{path: .key, tarball: .value.resolved, integrity: .value.integrity} +
		(if .value.os then {os: .value.os} else {} end) + (if .value.cpu then {cpu: .value.cpu} else {} end) +
		(if .value.libc then {libc: .value.libc} else {} end) + (if .value.optional then {optional: true} else {} end)' "$lock")
	entries=$(jq -c --arg id "$id" --argjson e "$entry" --arg read "$read_day" --arg name "$name" --arg bin "$bin" \
		--arg bin_path "$bin_path" --arg node "$(jq -r '.engines.node // ""' <<<"$top")" --argjson packages "$packages" \
		'.[$id] = {name: $e.name, version: $e.version, license: ($e.license // ""), icon: ($e.icon // ""), read: $read,
		npm: {package: $name, bin: $bin, bin_path: $bin_path, args: ($e.distribution.npx.args // []),
		env: ($e.distribution.npx.env // {}), node: $node, packages: $packages}}' <<<"$entries")
}

entries='{}'
if [ -n "${ACP_REGISTRY_KEEP:-}" ]; then
	entries=$(jq -c --args '.read as $day | .agents | map_values(.read //= $day) |
		with_entries(select(.key as $k | $ARGS.positional | index($k) | not))' "$@" <"$ACP_REGISTRY_KEEP")
fi
read_day=$(date -u +%F)
for id in "$@"; do
	entry=$(jq -ce --arg id "$id" '.agents[] | select(.id == $id)' <<<"$index") ||
		{ echo "$id: not in the registry" >&2; exit 65; }
	platforms='{}'
	for platform in linux-x86_64 linux-aarch64; do
		build=$(jq -c --arg p "$platform" '.distribution.binary[$p] // empty' <<<"$entry")
		[ -n "$build" ] || continue
		archive=$(jq -r .archive <<<"$build")
		sha256=$(jq -r '.sha256 // ""' <<<"$build")
		[[ "$sha256" =~ ^[0-9a-f]{64}$ ]] ||
			{ echo "$id $platform: the registry states no SHA-256 for $archive" >&2; exit 65; }
		size=$(archive_size "$archive") || { echo "$id $platform: no length for $archive" >&2; exit 65; }
		platforms=$(jq -c --arg p "$platform" --argjson b "$build" --argjson size "$size" \
			'.[$p] = {archive: $b.archive, sha256: $b.sha256, size: $size, cmd: $b.cmd, args: ($b.args // []), env: ($b.env // {})}' <<<"$platforms")
	done
	if [ "$platforms" != '{}' ]; then
		entries=$(jq -c --arg id "$id" --argjson e "$entry" --argjson p "$platforms" \
			--arg read "$read_day" '.[$id] = {name: $e.name, version: $e.version, license: ($e.license // ""), icon: ($e.icon // ""), read: $read, linux: $p}' <<<"$entries")
		continue
	fi
	spec=$(jq -r '.distribution.npx.package // ""' <<<"$entry")
	[ -n "$spec" ] || { echo "$id: no Linux build and no npm package in the registry" >&2; exit 65; }
	npm_entry "$id" "$spec" "$entry"
done

jq -S --arg src "$index_url" '{source: $src, agents: .}' <<<"$entries"
