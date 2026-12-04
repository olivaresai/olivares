#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md
#
# scan-box-secrets.sh — looks for PLAINTEXT credentials in artifacts that no session looks at:
# browser crash dumps, cores and leftovers in TMPDIR.
#
# ⛔ WHY IT EXISTS, AND IT IS A MEASURED LEAK, NOT AN IMPROVEMENT. On 2026-09-01,
# `CLOUDFLARE_API_TOKEN=<53 characters>` was found in 18 of 70 dumps in
# `~/.config/google-chrome-for-testing/Crash Reports/pending/`, dated from 2026-05-07 to
# 2026-08-31. The mechanism is NOT the browser's: the credential was AMBIENT —it was
# exported into the process environment— and every child inherits it, so when one crashes, the
# handler dumps its memory and the `NAME=value` assignment travels inside. The proof that
# this is the mechanism and not another: in the same 70 files AWS_SECRET_ACCESS_KEY,
# ANTHROPIC_API_KEY, DODO*KEY and GITHUB_TOKEN were searched for with a value and ZERO came out — because
# only one credential was ambient.
#
# ⛔ IT IS NOT A PUSH GATE, AND THE DISTINCTION IS NOT STYLE. This reads a BOX'S DISK, not
# the tree that a push publishes: two boxes give different verdicts on the same commit, which
# is exactly the class of irreproducible control that this house already paid for once. It runs
# as a monitor/cron PER BOX. Its battery IS deterministic and that one can be gated.
#
# ⛔ IT NEVER PRINTS A VALUE. A leak report that quotes the secret is one more copy of the
# secret, and in a place that people paste into chats. It prints NAME, FILE and the
# LENGTH of the value. Whoever needs to see it, looks in the file.
#
# ⛔ AND IT ALWAYS SAYS WHAT IT LOOKED AT. Each root appears in the report with its verdict —inspected, does not
# exist, unreadable—, because «0 findings» without the list of what was scanned is indistinguishable from
# «I did not look». That is the difference between clean and blind.
#
# Exits: 0 = clean · 1 = findings · 2 = COULD NOT LOOK (never a silent green).
set -uo pipefail
export LC_ALL=C

HOME_DIR="${HOME:-}"
if [ -z "$HOME_DIR" ]; then
	echo "scan-box-secrets: COULD NOT LOOK — HOME is not set" >&2
	exit 2
fi

# The roots are declared HERE and ALL of them are printed. Adding one is one line; its appearing in the
# report is not optional.
ROOTS=(
	"${HOME_DIR}/.config"
	"${HOME_DIR}/.cache"
	"${TMPDIR:-/tmp}"
	"/var/lib/systemd/coredump"
)

# The override exists for the BATTERY, and it is SAID OUT LOUD when used: a report that measures
# other paths than the declared ones and does not say so is the same defect as a zero without the list.
if [ -n "${OLIVARES_SCAN_ROOTS:-}" ]; then
	IFS=':' read -r -a ROOTS <<<"${OLIVARES_SCAN_ROOTS}"
	echo "scan-box-secrets: WARNING — roots overridden by OLIVARES_SCAN_ROOTS (${#ROOTS[@]})"
fi

# Credential names that are searched for followed by a long value. The list is explicit: a
# generic «something=long something» regex fires on every hash of every dump and its noise hides
# the real finding.
NAMES='CLOUDFLARE_API_TOKEN|CF_API_TOKEN|AWS_SECRET_ACCESS_KEY|AWS_SESSION_TOKEN|ANTHROPIC_API_KEY|OPENAI_API_KEY|GITHUB_TOKEN|GH_TOKEN|DODO_[A-Z_]*KEY|DODO_[A-Z_]*SECRET|STRIPE_[A-Z_]*KEY|NPM_TOKEN|OLIVARES_[A-Z_]*(KEY|TOKEN|SECRET)'
MIN_VALUE=20

# ⛔ PATH EXCLUSIONS, AND THEY ARE PRINTED. Build caches hold binaries whose
# STRING TABLE glues adjacent literals together, so a fixture such as the one in
# `cmd/olivares/cmd_support_test.go:318` —which deliberately contains the text
# `export\tOLIVARES_SECRET_STORE_KEY=[REDACTED]` to test redaction— reads as a
# long value and comes out as a finding.
#
# ⛔ AND THEY CANNOT BE TOLD APART BY SHAPE: I measured it before choosing the exclusion. The real match in
# a Chrome dump is 74 characters long and the `go-build` false positive is 60; neither the
# length, nor the digits, nor the first character distinguishes them. A heuristic here would be
# guessing, and guessing silently is worse than excluding out loud.
#
# That is why the exclusion is by PATH, it is PRINTED with its reason, and `--incluir-caches` lifts it.
# A declared exclusion is a decision; a silent one is a blind spot.
EXCLUDED=(go-build node_modules ms-playwright .git)
INCLUDE_CACHES=0
[ "${1:-}" = "--incluir-caches" ] && INCLUDE_CACHES=1

findings=0
inspected=0
uninspected=0
excluded_n=0

echo "scan-box-secrets: declared roots and their verdicts"
for r in "${ROOTS[@]}"; do
	if [ ! -e "$r" ]; then
		printf '  %-44s DOES NOT EXIST\n' "$r"
		continue
	fi
	if [ ! -r "$r" ]; then
		printf '  %-44s UNREADABLE (not a pass)\n' "$r"
		uninspected=$((uninspected + 1))
		continue
	fi
	printf '  %-44s inspected\n' "$r"
	inspected=$((inspected + 1))
done

if [ "$inspected" -eq 0 ]; then
	echo "scan-box-secrets: COULD NOT LOOK — no inspectable root" >&2
	exit 2
fi

echo
echo "scan-box-secrets: findings (NAME · file · value length; the value is NEVER printed)"
for r in "${ROOTS[@]}"; do
	[ -d "$r" ] && [ -r "$r" ] || continue
	# -s: only non-empty regular files. The sweep is binary on purpose: a dump is not
	# text and `grep` without -a would skip it silently, which is how this leak survived for months.
	while IFS= read -r f; do
		if [ "$INCLUDE_CACHES" -eq 0 ]; then
			skip=0
			for x in "${EXCLUDED[@]}"; do
				case "$f" in *"/$x/"*) skip=1; break ;; esac
			done
			[ "$skip" -eq 1 ] && { excluded_n=$((excluded_n + 1)); continue; }
		fi
		[ -r "$f" ] || { uninspected=$((uninspected + 1)); continue; }
		n="$(LC_ALL=C grep -aoE "(${NAMES})=[A-Za-z0-9_.:/+-]{${MIN_VALUE},}" "$f" 2>/dev/null | wc -l)"
		[ "${n:-0}" -gt 0 ] || continue
		cred_name="$(LC_ALL=C grep -aoE "(${NAMES})=" "$f" 2>/dev/null | head -1 | tr -d '=')"
		vlen="$(LC_ALL=C grep -aoE "(${NAMES})=[A-Za-z0-9_.:/+-]{${MIN_VALUE},}" "$f" 2>/dev/null \
			| head -1 | sed 's/^[^=]*=//' | wc -c)"
		# ⛔ THE VALUE LABEL, AND IT ARISES FROM A MISTAKE OF MINE ON 2026-09-01. Without it the report
		# lists name and file, and TWO DIFFERENT VALUES OF THE SAME NAME read as one:
		# I published «23 files with the token» when there were TWO tokens —18 with the ambient one and 5
		# with a third value— and that changes WHAT HAS TO BE ROTATED, which is the only decision
		# this report exists to feed. The label is the first 12 hex digits of a
		# sha256 of the value: it groups without revealing, because a truncated sha256 cannot be inverted and
		# does not even identify the secret outside this list.
		label="$(LC_ALL=C grep -aoE "(${NAMES})=[A-Za-z0-9_.:/+-]{${MIN_VALUE},}" "$f" 2>/dev/null \
			| head -1 | sed 's/^[^=]*=//' | tr -d '\n' | sha256sum | cut -c1-12)"
		printf '  %-28s [%s] %s  (%d occurrence(s), value length ~%d characters)\n' \
			"${cred_name:-?}" "$label" "$f" "$n" "$((vlen - 1))"
		findings=$((findings + n))
	done < <(find "$r" -type f -size +0c 2>/dev/null)
done

echo
if [ "$INCLUDE_CACHES" -eq 0 ]; then
	echo "scan-box-secrets: path exclusions applied (--incluir-caches disables them):"
	for x in "${EXCLUDED[@]}"; do
		printf '  %-20s binary string tables: adjacent literals read as one value\n' "$x"
	done
	echo "  files skipped under those paths: ${excluded_n}"
fi
if [ "$uninspected" -gt 0 ]; then
	echo "scan-box-secrets: ${uninspected} UNREADABLE path(s) — the verdict is PARTIAL" >&2
fi
if [ "$findings" -gt 0 ]; then
	echo "scan-box-secrets: ${findings} finding(s) in ${inspected} inspected root(s)." >&2
	echo "  ⛔ Deleting the file does NOT end the exposure: ROTATE the credential first." >&2
	exit 1
fi
echo "scan-box-secrets: CLEAN — 0 findings in ${inspected} inspected root(s), listed above."
exit 0
