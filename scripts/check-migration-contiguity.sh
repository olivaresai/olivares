#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# check-migration-contiguity.sh — a gap in a migration directory is a migration
# that will never run, and it fails SILENTLY.
#
# WHY THIS EXISTS, measured on 2026-08-28 by against itself.
#
# golang-migrate keeps ONE scalar version per database and Up() applies only
# Next(current). So a database that reaches version 16 never applies a 014 or 015
# that lands afterwards: they are not Next(16). The migration is skipped, no error
# is raised, and the schema silently diverges from the tree.
#
# walked straight into it. Needing a slot, it censused every remote branch,
# found 014 and 015 already claimed by feature-* and feature-*, and took
# 016 to avoid a collision. That is correct reasoning about NAMES and the wrong
# direction of failure:
#
#   a duplicate number is LOUD  - two files share a prefix, the migrator refuses
#                                 at boot, and the maintainer renumbers at merge;
#   a gap is SILENT             - everything boots, and one migration never runs.
#
# => The rule for a scalar migrator is max(existing)+1 IN THE TREE YOU MERGE INTO.
# Reserving against branches solves a problem the migrator does not have, at the
# cost of one it does.
#
# Three answers, and the third is the code, not the prose (canon rule 5):
#   0  contiguous
#   1  a gap - name the missing versions
#   2  could not look (no directory, unreadable name)
set -u -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT}" || { echo "check-migration-contiguity: COULD NOT CHECK: cannot enter ${ROOT}" >&2; exit 2; }

# GitHub Actions asks for a verdict on the SHA that triggered the job, not on the mutable HEAD of the
# reused checkout. `HEAD` remains the local subject when there is no GITHUB_SHA; in that mode
# `git ls-files` further below is kept so that a freshly indexed migration counts.
#
# ⛔ THE REF IS NOT RESOLVED OUTSIDE A REPOSITORY. This gate also travels in the public export,
# where there is no `.git` and the KERNEL version falls back to disk in a declared way. A runner may
# keep GITHUB_SHA in that context: turning its repo absence into rc=2 would break the export.
TREE_REF="${GITHUB_SHA:-HEAD}"
REPO_AVAILABLE=0
TREE_SHA=""
if git rev-parse --git-dir >/dev/null 2>&1; then
	REPO_AVAILABLE=1
	if [ -n "${GITHUB_SHA:-}" ]; then
		TREE_SHA="$(git rev-parse --verify "${TREE_REF}^{commit}" 2>/dev/null)" || {
			echo "check-migration-contiguity: COULD NOT CHECK: cannot resolve ${TREE_REF} to a commit" >&2
			exit 2
		}
	fi
fi

# The directories are NAMED, not discovered, on purpose: a glob would grow this
# gate silently onto trees whose migrator may not be scalar, and a gate that
# widens by accident is how a rule stops meaning anything.
#
# One per line, and read with `while read` rather than an unquoted `for`: this
# repository runs zsh interactively, zsh does NOT word-split an unquoted
# variable, and the loop would run ONCE over the whole string while looking
# exactly like it iterated.
DEFAULT_DIRS="cloud/control-plane/migrations"
MIGRATION_DIRS="${OLIVARES_MIGRATION_DIRS:-$DEFAULT_DIRS}"

# ⛔ THE THIRD ANSWER, AND IT GOES BEFORE THE LOOP ON PURPOSE. The fallback for a missing
# directory exits with exit 2 INSIDE the loop (three places, :93/:101/:109), so a guard
# placed at the `looked -eq 0` further below would be unreachable — I measured it before writing
# this. In the PUBLISHED tree `cloud/control-plane` is curated out entirely: the leg has no
# subject and never will, so that 2 is correct as «I did not look» and is NOISE as a
# verdict, and in the public CI it takes the job down over a deliberate absence. What tells them apart is
# the classifier of hub-leg.sh —generator signature PLUS absence of every hub-only path—,
# never a loose marker file, which is a password that any copy types.
#
# AND ONLY WITH THE DEFAULT LIST, AND ONLY IF NONE IS PRESENT: if someone pointed the leg at
# other directories, or if any of its own IS present, that gets measured. Without both conditions
# the exception would be a wildcard instead of a bounded answer.
if [ "${MIGRATION_DIRS}" = "${DEFAULT_DIRS}" ]; then
	_any_present=0
	while IFS= read -r _d; do
		[ -n "${_d}" ] || continue
		[ -d "${_d}" ] && _any_present=1
	done <<EOF
${DEFAULT_DIRS}
EOF
	if [ "${_any_present}" -eq 0 ] \
	   && [ "$(bash "${ROOT}/scripts/hub-leg.sh" --classify --root "${ROOT}" 2>/dev/null)" = "public" ]; then
		echo "check-migration-contiguity: SCOPED — public export; cloud/control-plane is excluded"
		echo "  from the published tree, so ${MIGRATION_DIRS} has no files to check here."
		echo "  This check still verifies contiguity in the development repository. It is"
		echo "  inapplicable to this tree; this result does not claim an inspection passed."
		exit 0
	fi
fi

rc=0
looked=0
while IFS= read -r dir; do
	[ -n "${dir}" ] || continue
	# `.up.sql` only: a down migration carries the same version, and counting both
	# would report every version twice.
	# ⛔ THE VERSIONED TREE IS READ, NOT THE DIRECTORY ON DISK, and this is a red measured on
	# `mainline-ci`, not a precaution. Self-hosted runners reuse the same
	# checkout directory between runs: `git checkout <sha>` leaves the TRACKED files right,
	# but the UNTRACKED ones from the previous run are still there. With `ls` this
	# leg counted migrations that were not in the SHA under test and accused nonexistent
	# gaps — or, worse in the other direction, filled a real gap with a foreign
	# file and said CLEAN.
	#
	# `git ls-files` is the right primitive, and not `git ls-tree HEAD`: ls-files sees what is
	# tracked AND what is indexed, so a migration just added with `git add` —the normal case
	# of whoever is writing it— still counts, while untracked garbage
	# stops counting. `ls-tree HEAD` would have fixed the runner by breaking local use.
	#
	# The fallback to disk exists because this script TRAVELS to the exported tree, where there may be no
	# repository. It is not silent: the leg says in which mode it looked, because a gate that
	# changes source without saying so makes its green mean two different things.
	if [ "${REPO_AVAILABLE}" -eq 1 ] && [ -n "${GITHUB_SHA:-}" ]; then
		git cat-file -e "${TREE_SHA}:${dir}" 2>/dev/null || {
			echo "check-migration-contiguity: COULD NOT CHECK: ${dir} is missing in ${TREE_SHA}" >&2
			exit 2
		}
		modo="requested tree ${TREE_SHA:0:12} (git ls-tree)"
		# A failed read can emit a partial listing. Check its status before parsing
		# migration versions, and leave Git diagnostics on stderr for the caller.
		ls_tree_status=0
		ls_tree_output="$(git ls-tree --name-only "${TREE_SHA}:${dir}")" || ls_tree_status=$?
		if [ "${ls_tree_status}" -ne 0 ]; then
			echo "check-migration-contiguity: COULD NOT CHECK: git ls-tree ${TREE_SHA:0:12}:${dir} exited ${ls_tree_status}." >&2
			exit 2
		fi
		versions="$(printf '%s\n' "${ls_tree_output}" \
			| command grep -E '^[0-9]+_.*\.up\.sql$' || true)"
	elif [ "${REPO_AVAILABLE}" -eq 1 ]; then
		[ -d "${dir}" ] || {
			echo "check-migration-contiguity: COULD NOT CHECK: missing ${dir}" >&2
			exit 2
		}
		modo="tracked tree (git ls-files)"
		versions="$(git ls-files -- "${dir}/" 2>/dev/null | command sed 's|.*/||' \
			| command grep -E '^[0-9]+_.*\.up\.sql$' || true)"
	else
		[ -d "${dir}" ] || {
			echo "check-migration-contiguity: COULD NOT CHECK: missing ${dir}" >&2
			exit 2
		}
		modo="directory on disk (no repository)"
		versions="$(command ls -1 "${dir}" 2>/dev/null | command grep -E '^[0-9]+_.*\.up\.sql$' || true)"
	fi
	if [ -z "${versions}" ]; then
		echo "check-migration-contiguity: COULD NOT CHECK: ${dir} contains no .up.sql files" >&2
		exit 2
	fi
	nums="$(printf '%s\n' "${versions}" | sed -E 's/^([0-9]+)_.*/\1/' | sed -E 's/^0+([0-9])/\1/' | sort -n -u)"
	looked=$((looked + 1))
	echo "check-migration-contiguity: ${dir} read from ${modo}"
	first="$(printf '%s\n' "${nums}" | head -1)"
	last="$(printf '%s\n' "${nums}" | tail -1)"
	# Duplicates are NOT this gate's business: the migrator refuses them loudly on
	# its own, which is exactly the failure direction we prefer.
	missing=""
	n="${first}"
	while [ "${n}" -le "${last}" ]; do
		# Avoid `printf | grep -q` under `set -o pipefail`: when `grep -q` matches mid-stream
		# and closes the pipe early, `printf` can exit 141 (SIGPIPE) under load and falsely
		# report a missing version.
		case $'\n'"${nums}"$'\n' in
			*$'\n'"${n}"$'\n'*) ;;
			*) missing="${missing} $(printf '%03d' "${n}")" ;;
		esac
		n=$((n + 1))
	done
	if [ -n "${missing}" ]; then
		{
			echo "check-migration-contiguity: ${dir} has gaps:${missing}"
			echo "                 Present range: $(printf '%03d' "${first}")..$(printf '%03d' "${last}")."
			echo "                 golang-migrate stores one scalar version, and Up() applies only Next(current),"
			echo "                 so a database reaching $(printf '%03d' "${last}") will never apply the missing migrations."
			echo "                 Renumber the migration to max(existing)+1 in the tree you are merging into."
			echo "                 A number taken by another branch causes a visible collision that can be"
			echo "                 resolved during the merge; a gap silently leaves migrations unapplied."
		} >&2
		rc=1
	else
		echo "check-migration-contiguity: ${dir} CONTIGUOUS - $(printf '%03d' "${first}")..$(printf '%03d' "${last}"), $(printf '%s\n' "${nums}" | wc -l | tr -d ' ') versions."
	fi
done <<EOF
${MIGRATION_DIRS}
EOF

if [ "${looked}" -eq 0 ]; then
	echo "check-migration-contiguity: COULD NOT CHECK: no directories checked" >&2
	exit 2
fi
exit "${rc}"
