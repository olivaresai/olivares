#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# The README and docs-home gallery images, as scripts/docs-captures-publications.txt declares them: one source of the
# paths, sourced by docs-captures-release.sh (to check a run) and by scripts/test-docs-captures-publications.sh.
#
# publication_targets <repo root>: `id edition stem` per line, without comments. Returns 2 when the list is unreadable.
publication_targets() {
	local file="$1/scripts/docs-captures-publications.txt"
	[ -r "$file" ] || { echo "capture-publications: ⛔ COULD NOT CHECK: $file is unreadable" >&2; return 2; }
	grep -vE '^[[:space:]]*(#|$)' "$file" || [ $? -eq 1 ]
}

# A hold names the view, date, decision maker and reason.
capture_hold_decisions() {
	local file="$1" fields owner reason extra id day trailing
	[ -r "$file" ] || { echo "capture holds unreadable: $file" >&2; return 2; }
	while IFS='|' read -r fields owner reason extra || [ -n "$fields" ]; do
		read -r id day trailing <<<"$fields"
		case "$id" in ''|'#'*) continue ;; esac
		owner="${owner# }"; owner="${owner% }"; reason="${reason# }"
		if ! [[ -z "$trailing" && -z "$extra" && "$id" =~ ^[A-Za-z0-9-]+$ &&
			"$day" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}$ && "$owner" =~ ^[[:alnum:]][[:alnum:][:space:]._-]*$ ]] ||
			[ "$(date -u -d "$day" +%F 2>/dev/null)" != "$day" ] || [ "${#reason}" -lt 12 ]; then
			echo "invalid capture hold for $id: expected date | decision maker | reason" >&2; return 2
		fi
		printf '%s %s | %s | %s\n' "$id" "$day" "$owner" "$reason"
	done <"$file"
}

publication_held() {
	local decisions
	decisions="$(capture_hold_decisions "$1/scripts/docs-captures-held.txt")" || return 2
	awk 'NF { print $1 }' <<<"$decisions"
}

# check_publications <repo root> <docs run directory>: every declared target must have both WebP images in the
# run (<run>/publish/<stem>-<theme>.webp) and the same bytes at <repo root>/<stem>-<theme>.webp. A target the run did not
# take, one the run wrote under another path than the list's, and one that was not copied to its path each print a line
# and fail (rc 1). A declared target needs fresh files even when it is held.
check_publications() {
	local root="$1" run="$2" phase="${3:-published}" targets id _ stem theme bad=0
	targets="$(publication_targets "$root")" || return 2
	[ -n "$targets" ] || { echo "capture-publications: ⛔ the publications list names no image" >&2; return 2; }
	while read -r id _ stem; do
		for theme in light dark; do
			if [ ! -s "$run/publish/$stem-$theme.webp" ]; then
				echo "capture-publications: $id was not taken: no $run/publish/$stem-$theme.webp" >&2; bad=1
			elif [ "$phase" = published ] && ! cmp -s "$run/publish/$stem-$theme.webp" "$root/$stem-$theme.webp"; then
				echo "capture-publications: $id is not published at $stem-$theme.webp (missing, or another image is there)" >&2; bad=1
			fi
		done
	done <<<"$targets"
	return "$bad"
}
