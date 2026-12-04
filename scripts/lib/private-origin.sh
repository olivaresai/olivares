#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The one rule for a private package-repository origin: a staging repository signed with a
# test key, served on the operator's own network and never published. The origin is exactly
# http(s)://ADDRESS[:PORT], where ADDRESS is a literal in 10.0.0.0/8, 172.16.0.0/12,
# 192.168.0.0/16, 127.0.0.0/8 or [fd00::/8]. A host name is refused, since DNS can point it
# anywhere; so are an octet with a leading zero (some resolvers read it as octal), a path,
# user information and port 0. Bash builtins only ([[ ]] and parameter expansion), so the
# clean-client containers run it with nothing their pinned images do not ship.
#
# Sourced: private_origin_ok URL returns 0 or 1. Run: private-origin.sh URL exits 0, 1 or 2.

_private_ipv4_ok() {
	local octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9][0-9]|[0-9])'
	[[ "$1" =~ ^$octet\.$octet\.$octet\.$octet$ ]] || return 1
	local first="${BASH_REMATCH[1]}" second="${BASH_REMATCH[2]}"
	[[ "$first" == 10 || "$first" == 127 || "$first.$second" == 192.168 ]] && return 0
	[[ "$first" == 172 && "$second" -ge 16 && "$second" -le 31 ]]
}

_private_ipv6_ok() {
	local address="$1" group='[0-9a-f]{1,4}' left right colons
	if [[ "$address" != *::* ]]; then
		[[ "$address" =~ ^fd[0-9a-f]{2}(:$group){7}$ ]]
		return
	fi
	left="${address%%::*}"
	right="${address#*::}"
	[[ "$right" != *::* && "$left" =~ ^fd[0-9a-f]{2}(:$group)*$ ]] || return 1
	[[ -z "$right" || "$right" =~ ^$group(:$group)*$ ]] || return 1
	# One mark per group beside "::" (a side's colons plus one): "::" stands for at least one, so seven at most.
	colons="${left//[^:]/}:"
	[[ -z "$right" ]] || colons="$colons${right//[^:]/}:"
	[[ "${#colons}" -le 7 ]]
}

# private_origin_ok URL: 0 when URL is a private staging origin as above, else 1.
private_origin_ok() {
	local url="${1:-}" host port
	[[ "$url" =~ ^https?://(\[[0-9a-f:]+\]|[0-9.]+)(:([0-9]+))?$ ]] || return 1
	host="${BASH_REMATCH[1]}"
	port="${BASH_REMATCH[3]}"
	if [[ -n "$port" ]]; then
		[[ "$port" =~ ^[1-9][0-9]{0,4}$ && "$port" -le 65535 ]] || return 1
	fi
	if [[ "$host" == \[*\] ]]; then
		host="${host#[}"
		_private_ipv6_ok "${host%]}"
	else
		_private_ipv4_ok "$host"
	fi
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
	[[ "$#" -eq 1 ]] || {
		printf '%s\n' 'usage: private-origin.sh URL' >&2
		exit 2
	}
	private_origin_ok "$1"
fi
