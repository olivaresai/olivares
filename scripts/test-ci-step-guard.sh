#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-ci-step-guard.sh — battery of `check-ci-step-guard.sh`.
#
# The three answers are tested separately, and the LIMIT is tested from both sides: a gate
# that is only tested with its red case does not tell «it catches what it looks for» from «it catches everything».
#
# ⛔ AND IT CARRIES A NEGATIVE CONTROL. The first version of a battery like this measures the fixture, not the gate:
# if the clean fixture came out red, all the «ok» below would be the same red repeated.

set -u -o pipefail
export LC_ALL=C

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]:-$0}")/.." && pwd)"
SUT="$ROOT/scripts/check-ci-step-guard.sh"
[ -x "$SUT" ] || { echo "test-ci-step-guard: ⛔ COULD NOT LOOK: $SUT is not executable" >&2; exit 2; }

TMP="$(mktemp -d "${TMPDIR:-/tmp}/stepguard.XXXXXX")" || exit 2
[ -d "$TMP" ] || exit 2
trap 'rm -rf "$TMP"' EXIT

pass_count=0; fail_count=0

ok()   { printf '  ok    %-58s %s\n' "$1" "${2:-}"; pass_count=$((pass_count+1)); }
fail_case() { printf '  FAIL  %-58s %s\n' "$1" "${2:-}" >&2; fail_count=$((fail_count+1)); }

# check_case <title> <expected-rc> <dir> [string-that-must-appear]
check_case() {
	local title="$1" want="$2" dir="$3" needle="${4:-}"
	local output rc
	output="$("$SUT" "$dir" 2>&1)"
	rc=$?
	if [ "$rc" -ne "$want" ]; then
		fail_case "$title" "rc=$rc, expected $want"
		return
	fi
	# NO PIPE, and it is not style: `printf … | grep -q` under `set -o pipefail` returns **141
	# WHEN IT FINDS** — grep exits at the first match, closes its end, printf receives
	# SIGPIPE and pipefail propagates that 141. The check fails exactly when it succeeds, and
	# intermittently. `lint:sigpipe-booleans` caught it on the push of this very commit.
	if [ -n "$needle" ]; then
		case "$output" in
		*"$needle"*) ;;
		*)
			fail_case "$title" "correct rc but does not report «$needle»"
			return
			;;
		esac
	fi
	ok "$title" "rc=$rc"
}

new_dir() { local d="$TMP/$1"; mkdir -p "$d"; printf '%s' "$d"; }

# ── job ABOVE the threshold and WITHOUT a step guard: it is the finding ─────────────────────
D="$(new_dir red)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  slow:
    runs-on: ubuntu-latest
    timeout-minutes: 90
    steps:
      - name: what takes long
        run: sleep 1
YAML
check_case "a 90-minute job without a step guard is a FINDING" 1 "$D" "«slow»"

# ── the same job WITH a guard: clean ──────────────────────────────────────────────────────
D="$(new_dir green)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  slow:
    runs-on: ubuntu-latest
    timeout-minutes: 90
    steps:
      - name: what takes long
        timeout-minutes: 60
        run: sleep 1
YAML
check_case "the SAME job with a step guard is clean" 0 "$D" "CLEAN"

# ── NEGATIVE CONTROL: the clean fixture has to come out clean, or it measures the fixture ─────
if [ "$("$SUT" "$D" >/dev/null 2>&1; echo $?)" = "0" ]; then
	ok "negative control: the clean fixture does NOT flag itself" "rc=0"
else
	fail_case "negative control" "clean fixture returns red: test would measure the fixture"
fi

# ── THE LIMIT, FROM BOTH SIDES. The threshold is STRICTLY GREATER ─────────────────────────────
D="$(new_dir exact)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  justo:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - name: no guard
        run: sleep 1
YAML
check_case "EXACTLY at the threshold (30) is NOT a finding" 0 "$D" "CLEAN"

D="$(new_dir over)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  over:
    runs-on: ubuntu-latest
    timeout-minutes: 31
    steps:
      - name: no guard
        run: sleep 1
YAML
check_case "ONE MINUTE above the threshold (31) IS a finding" 1 "$D" "«over»"

# ── a cheap job without a guard is not a finding: it is the false positive that would make the gate be ignored ───
D="$(new_dir cheap)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  cheap:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - name: no guard
        run: sleep 1
YAML
check_case "a 5-minute job without a guard is NOT a finding" 0 "$D" "CLEAN"

# ── several jobs: ALL the offenders are named, not just the first ──────────────────────────────
D="$(new_dir several)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  one:
    runs-on: ubuntu-latest
    timeout-minutes: 90
    steps:
      - name: a
        run: sleep 1
  two:
    runs-on: ubuntu-latest
    timeout-minutes: 45
    steps:
      - name: b
        run: sleep 1
YAML
output="$("$SUT" "$D" 2>&1)"; rc=$?
names_both=false
case "$output" in
*'«one»'*)
	case "$output" in
	*'«two»'*) names_both=true ;;
	esac
	;;
esac
if [ "$rc" = 1 ] && [ "$names_both" = true ]; then
	ok "both noncompliant jobs are NAMED" "rc=1"
else
	fail_case "two noncompliant jobs" "rc=$rc and does not name both"
fi

# ── the threshold is configurable, and moving it changes the verdict ─────────────────────────
D="$(new_dir threshold)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  medium:
    runs-on: ubuntu-latest
    timeout-minutes: 40
    steps:
      - name: no guard
        run: sleep 1
YAML
if [ "$(OLIVARES_STEP_GUARD_MIN=60 "$SUT" "$D" >/dev/null 2>&1; echo $?)" = "0" ]; then
	ok "with threshold 60, a 40-minute job is no longer a finding" "rc=0"
else
	fail_case "configurable threshold" "threshold is not honored"
fi

# ── THE THREE ANSWERS: the third case is a CODE, not a phrase ─────────────────────────────────
check_case "a nonexistent directory is COULD NOT LOOK" 2 "$TMP/does-not-exist" "COULD NOT CHECK"

D="$(new_dir empty)"
check_case "a directory WITHOUT workflows is COULD NOT LOOK" 2 "$D" "COULD NOT CHECK"

D="$(new_dir unreadable)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  x:
    timeout-minutes: 90
    steps:
      - name: a
        run: sleep 1
YAML
chmod 000 "$D/w.yml"
if [ "$(id -u)" = "0" ]; then
	printf '  skip  %-58s %s\n' "an unreadable file is COULD NOT LOOK" "(root can still read it)"
else
	check_case "an UNREADABLE file is COULD NOT LOOK, not clean" 2 "$D" "COULD NOT CHECK"
fi
chmod 644 "$D/w.yml" 2>/dev/null || true

# ── a threshold that is not a number is not resolved in favor of the green ────────────────────
D="$(new_dir badthreshold)"
cat > "$D/w.yml" <<'YAML'
name: w
on: {workflow_dispatch: {}}
jobs:
  x:
    timeout-minutes: 90
    steps:
      - name: a
        run: sleep 1
YAML
if [ "$(OLIVARES_STEP_GUARD_MIN=forty "$SUT" "$D" >/dev/null 2>&1; echo $?)" = "2" ]; then
	ok "a nonnumeric threshold is COULD NOT LOOK" "rc=2"
else
	fail_case "nonnumeric threshold" "does not return 2"
fi

# ── THE REAL TREE: this repository has to be clean ────────────────────────────────────────────
if [ -d "$ROOT/.github/workflows" ]; then
	check_case "the real .github/workflows tree is clean" 0 "$ROOT/.github/workflows" "CLEAN"
fi

printf '\ncheck-ci-step-guard selftest: %d passed, %d failed\n' "$pass_count" "$fail_count"
[ "$fail_count" -eq 0 ] || exit 1
exit 0
