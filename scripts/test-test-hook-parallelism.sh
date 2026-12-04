#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
#
# test-test-hook-parallelism.sh — battery for `check-test-hook-parallelism.sh`.
#
# The deciding case is 2: the REALISTIC MUTANT. Not a toy file — the two REAL files of the
# package, taken from git, with `t.Parallel()` added to the test that really installs the
# hook. It is the mutant that whoever introduces the defect would write, and it is the condition set by
# whoever commissioned it (the attribution goes in the commit trailer, not here: naming who asked in the
# source raises the export's vocabulary ratchet and blocks the push — measured today, with this
# very file).
#
# And cases 3-6 are the other half of that condition: **the inverse control**. A gate that is only
# tested in the direction that turns it red is not known to discriminate, or merely to shout.

set -u -o pipefail
export LC_ALL=C

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")/.." && pwd)"

# ⛔ This battery pairs `mktemp -d` with git, so it is a member of the `lint:git-env` class:
# an inherited GIT_DIR overrides the `cd` and would operate on the LIVE repository. I learned it today with
# the sibling battery, which landed WITHOUT this and put `lint:git-env` in BROKEN — and that gate runs without
# `|| true`, so it would have left every push blocked.
# shellcheck source=/dev/null
. "${ROOT_DIR}/scripts/lib/git-env.sh" || {
	echo "test-test-hook-parallelism: COULD NOT CHECK — cannot source scripts/lib/git-env.sh" >&2
	exit 2
}

GATE="$ROOT_DIR/scripts/check-test-hook-parallelism.sh"
passed=0
failed=0

WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/hookpar.XXXXXX")"
trap 'chmod -R u+rwX "$WORKDIR" 2>/dev/null; rm -rf "$WORKDIR"' EXIT

# ⛔ NO `printf … | grep -q`: under `pipefail`, `grep -q` closes the pipe at the first match
# and the producer dies with SIGPIPE, so SUCCESS returns 141. `lint:sigpipe-booleans` caught it
# in my own push -- the fourth time today that a new gate of mine trips over another. The form without a
# pipe is a here-string.
check_gate() { # <desc> <expected-rc> <root> [pattern]
	local desc="$1" expected="$2" root="$3" pattern="${4:-}"
	local output rc
	output="$(bash "$GATE" "$root" 2>&1)"
	rc=$?
	if [ "$rc" != "$expected" ]; then
		printf '  FAIL   %-56s rc=%s (expected %s)\n' "$desc" "$rc" "$expected"
		failed=$((failed + 1)); return
	fi
	if [ -n "$pattern" ] && ! grep -q -- "$pattern" <<<"$output"; then
		printf '  FAIL   %-56s rc=%s but does not say «%s»\n' "$desc" "$rc" "$pattern"
		failed=$((failed + 1)); return
	fi
	printf '  ok     %-56s rc=%s\n' "$desc" "$rc"
	passed=$((passed + 1))
}

seed_file() { # <dir> <file>  <- content on stdin
	mkdir -p "$1"; cat > "$1/$2"
}

# ── 1 · the real tree ────────────────────────────────────────────────────────────────────────
check_gate "the real tree is clean" 0 "$ROOT_DIR" "CLEAN"

# ── 2 · THE DECIDING CASE: REALISTIC mutant on the REAL files ────────────────────────────────
# They are taken from git instead of copied by hand: a hand copy ages and would end up testing another
# file with the same name. And it works on a copy: the live tree is not touched.
PROD="core/internal/store/sqlstore/directoryactivation.go"
TEST="core/internal/store/sqlstore/directoryactivation_test.go"
FUNC="TestDirectoryActivationSQLiteCommitBoundary"
VAR="directoryActivationCommitTestHook"
REAL="$WORKDIR/real/core/internal/store/sqlstore"
if git -C "$ROOT_DIR" show "HEAD:$PROD" > /dev/null 2>&1 && git -C "$ROOT_DIR" show "HEAD:$TEST" > /dev/null 2>&1; then
	mkdir -p "$REAL"
	git -C "$ROOT_DIR" show "HEAD:$PROD" > "$REAL/${PROD##*/}"
	git -C "$ROOT_DIR" show "HEAD:$TEST" > "$REAL/${TEST##*/}"
	# NEGATIVE control first: the unmutated copy has to come out clean, or case 2 measures the copy
	check_gate "the unmodified REAL copy is clean" 0 "$WORKDIR/real" "CLEAN"
	if grep -q "^func ${FUNC}(" "$REAL/${TEST##*/}"; then
		awk -v f="$FUNC" '{ print; if ($0 ~ ("^func " f "\\(")) print "\tt.Parallel()" }' \
			"$REAL/${TEST##*/}" > "$REAL/.mut" && mv "$REAL/.mut" "$REAL/${TEST##*/}"
		check_gate "REALISTIC MUTANT: t.Parallel in the real test is killed" 1 "$WORKDIR/real" "$VAR"
		check_gate "  and NAMES the test that introduces it" 1 "$WORKDIR/real" "$FUNC"
	else
		printf '  FAIL   %-56s the real test %s no longer exists\n' "realistic mutant" "$FUNC"
		failed=$((failed + 1))
	fi
else
	printf '  ok     %-56s (without git or those files here)\n' "realistic mutant — skipped"
	passed=$((passed + 1))
fi

# ── 3 · INVERSE CONTROL A: assigns the global but is SERIAL ─────────────────────────────────
D="$WORKDIR/serial/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var beforeInsertTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestSerialInstallsTheHook(t *testing.T) {
	beforeInsertTestHook = func() error { return nil }
	_ = beforeInsertTestHook
}
GO
check_gate "INVERSE CONTROL A: assigns the global but is SERIAL -> clean" 0 "$WORKDIR/serial" "CLEAN"

# ── 4 · INVERSE CONTROL B: it is PARALLEL but assigns no global ─────────────────────────────
D="$WORKDIR/parallel/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var beforeInsertTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestParallelTouchesNothing(t *testing.T) {
	t.Parallel()
	local := 1
	local = 2
	_ = local
}
GO
check_gate "INVERSE CONTROL B: parallel test that assigns nothing -> clean" 0 "$WORKDIR/parallel" "CLEAN"

# ── 5 · the BLANK identifier: the whole class of false positives ─────────────────────────────
# Without this exclusion the tree census gave 41 findings and all 41 were `_`.
D="$WORKDIR/blank/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

type iface interface{ M() }

type impl struct{}

func (impl) M() {}

var _ iface = impl{}
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestParallelAssignsBlank(t *testing.T) {
	t.Parallel()
	_ = 1
}
GO
check_gate "the blank identifier _ is NOT a finding" 0 "$WORKDIR/blank" "CLEAN"

# ── 6 · LOCAL shadow: same name, declared with := in the function ───────────────────────────
D="$WORKDIR/shadow/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var commitTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestParallelShadowsTheName(t *testing.T) {
	t.Parallel()
	commitTestHook := func() error { return nil }
	commitTestHook = func() error { return nil }
	_ = commitTestHook
}
GO
check_gate "a LOCAL with the same name is not the global" 0 "$WORKDIR/shadow" "CLEAN"

# ── 7 · the mutant that proves 5 and 6 are not green by vacuity ──────────────────────────────
D="$WORKDIR/mutant/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var commitTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestParallelAssignsTheGlobal(t *testing.T) {
	t.Parallel()
	commitTestHook = func() error { return nil }
}
GO
check_gate "synthetic MUTANT: parallel + global -> killed and names it" 1 "$WORKDIR/mutant" "commitTestHook"

# ── 8 · the three answers ────────────────────────────────────────────────────────────────────
check_gate "a nonexistent root returns 2, not 0" 2 "$WORKDIR/does-not-exist" "COULD NOT LOOK"

D="$WORKDIR/unreadable/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var h func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestX(t *testing.T) { t.Parallel() }
GO
chmod 000 "$D/prod.go"
if [ -r "$D/prod.go" ]; then
	printf '  ok     %-56s (running as root)\n' "an unreadable file returns 2 — skipped"
	passed=$((passed + 1))
else
	check_gate "an unreadable file returns 2, never clean" 2 "$WORKDIR/unreadable" "COULD NOT LOOK"
fi
chmod 644 "$D/prod.go"

# ── 9 · a tree WITHOUT Go passes, and says so ────────────────────────────────────────────────
mkdir -p "$WORKDIR/empty"
check_gate "a tree without Go files passes and reports it" 0 "$WORKDIR/empty" "has no Go test files"

# ── 10 · THE THREE FROM THE BRIEF, which came from answering by hand the questions I
#         would have asked of a contrast with the engine down. All three found something.

# 10a · `var a, b func()` declares TWO names: taking the first one lost the rest.
D="$WORKDIR/multiname/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var (
	hookA func() error
)
var hookB, hookC func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestParallelAssignsAll(t *testing.T) {
	t.Parallel()
	hookA = func() error { return nil }
	hookB = func() error { return nil }
	hookC = func() error { return nil }
}
GO
output="$(bash "$GATE" "$WORKDIR/multiname" 2>&1)"
if [ "$(printf '%s' "$output" | grep -c 'assigns package variable')" = "3" ]; then
	printf '  ok     %-56s 3 of 3\n' "multi-name declaration: detects ALL names"
	passed=$((passed + 1))
else
	printf '  FAIL   %-56s only %s\n' "multi-name declaration: detects ALL names" \
		"$(printf '%s' "$output" | grep -c 'assigns package variable')"
	failed=$((failed + 1))
fi

# 10b · assignment INSIDE a parallel subtest: the parent is serial and is still dangerous.
D="$WORKDIR/inside-subtest/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var commitTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestSerialBodyParallelSubtest(t *testing.T) {
	t.Run("a", func(t *testing.T) {
		t.Parallel()
		commitTestHook = func() error { return nil }
	})
}
GO
check_gate "assignment INSIDE a parallel subtest: FINDING" 1 "$WORKDIR/inside-subtest" "commitTestHook"

# 10c · the symmetric one: SERIAL assignment with an UNRELATED parallel subtest -> clean.
#       Flagging it would be over-accusing on `t.Run` + `t.Parallel`, which is idiomatic.
D="$WORKDIR/foreign-subtest/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var commitTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestAssignsSeriallyButHasAParallelSubtest(t *testing.T) {
	commitTestHook = func() error { return nil }
	t.Run("independent", func(t *testing.T) {
		t.Parallel()
		_ = 1
	})
}
GO
check_gate "parallel subtest UNRELATED to the assignment: clean" 0 "$WORKDIR/foreign-subtest" "CLEAN"

# --- 7 · MEASURED REGRESSION: the `t.Parallel()` that lives in a COMMENT --------------------
# A REAL case, not an invented one: guardledgerconcurrency_pg_test.go carries a comment that WARNS
# about the danger by quoting «the package has 171 calls to `t.Parallel()`». The first version of the
# gate read the raw line, took that comment for code, and accused an assignment in a
# SERIAL test — rejecting the push of anyone who touched the file. Looking for the symptom
# inside the text that TALKS ABOUT the symptom gives a guaranteed false positive.
D="$WORKDIR/comment/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var beforeInsertTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestSerialButTalksAboutParallelism(t *testing.T) {
	// This test is SERIAL on purpose: the package has 171 calls to `t.Parallel()`
	// and it is enough for someone to add one here for the global to become shared.
	beforeInsertTestHook = func() error { return nil }
	_ = beforeInsertTestHook
}
GO
check_gate "t.Parallel() in a COMMENT does not make the test parallel" 0 "$WORKDIR/comment" "CLEAN"

# and the same file with a REAL t.Parallel() has to die, or the case above
# only proves that the gate has gone blind
sed 's|^\tbeforeInsertTestHook|\tt.Parallel()\n\tbeforeInsertTestHook|' \
	"$D/prod_test.go" > "$D/.m" && mv "$D/.m" "$D/prod_test.go"
check_gate "  inverse control: with REAL t.Parallel(), it is killed" 1 "$WORKDIR/comment" "beforeInsertTestHook"

# --- 8 · the same trap in a string LITERAL ------------------------------------------------
D="$WORKDIR/string/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var beforeInsertTestHook func() error
GO
seed_file "$D" "prod_test.go" <<'GO'
package pkg

import "testing"

func TestSerialWithLiteral(t *testing.T) {
	msg := "remember to call t.Parallel() in new tests"
	beforeInsertTestHook = func() error { return nil }
	_ = beforeInsertTestHook
	_ = msg
}
GO
check_gate "t.Parallel() inside a LITERAL is not counted either" 0 "$WORKDIR/string" "CLEAN"

# --- 9 · BROKEN BY CROSS-REVIEW: BLOCK comment and MULTILINE raw string ----------------------
# They surfaced while attacking the fix for case 7. They are FALSE POSITIVES, which is the
# EXPENSIVE mode: the gate rejects a legitimate push. And the first one is the SAME case that motivated the fix
# —a comment that WARNS about the danger— written with /* */ instead of //. The cause was
# a single one: `codigo()` looked LINE BY LINE and Go's lexical grammar is not.
D="$WORKDIR/lexical/pkg"
seed_file "$D" "prod.go" <<'GO'
package pkg

var beforeInsertTestHook func() error
GO
seed_file "$D" "a_test.go" <<'GO'
package pkg

import "testing"

func TestSerialWithBlockComment(t *testing.T) {
	/* This test is SERIAL. The package has 171 calls to t.Parallel()
	   and it is enough to add one here to share the global. */
	beforeInsertTestHook = func() error { return nil }
	_ = beforeInsertTestHook
}
GO
seed_file "$D" "b_test.go" <<'GO'
package pkg

import "testing"

func TestSerialWithMultilineRawString(t *testing.T) {
	template := `func Example(t *testing.T) {
	t.Parallel()
}`
	beforeInsertTestHook = func() error { return nil }
	_ = beforeInsertTestHook
	_ = template
}
GO
check_gate "t.Parallel() in a BLOCK comment does not make the test parallel" 0 "$WORKDIR/lexical" "CLEAN"

# inverse control, or the two above only prove that the gate went blind
seed_file "$D" "c_test.go" <<'GO'
package pkg

import "testing"

func TestTrulyParallel(t *testing.T) {
	t.Parallel()
	beforeInsertTestHook = func() error { return nil }
	_ = beforeInsertTestHook
}
GO
check_gate "  inverse control: with all three, ONLY the truly parallel test is killed" 1 "$WORKDIR/lexical" "TestTrulyParallel"

# --- 10 · WITHDRAWN: it could not fail ------------------------------------------------------
# I wrote a case «an open raw string does NOT blind the next file» and when mutating the per-file
# reset the battery STAYED GREEN: `awk` is invoked ONCE PER FILE
# (check-test-hook-parallelism.sh:145-153), so state cannot cross from one to the other
# and the case was decoration. It is withdrawn instead of left in: an assertion that cannot turn
# red proves nothing and also makes people believe that risk is covered by a test.
#
# 2026-08-25 · THE PREMISE OF THIS WITHDRAWAL CHANGED; THE WITHDRAWAL STILL HOLDS. The text above is not
# rewritten —it is history: it records what a session decided and why— but its citation no longer
# describes the tree: the gate stopped being `awk` and is `scripts/hookpar` (`go/ast`), so
# «check-test-hook-parallelism.sh:145-153» points at a file rewritten whole. Same class as
# the line citation that a merge moved and was left pointing at foreign code with nothing turning red.
#
# The UNDERLYING reason does not change, and that is why the case stays withdrawn: in the new implementation
# state does not cross from one file to another either. Verified before writing this, not assumed —
# `parser.ParseFile` is called ONCE PER FILE inside the loop of `revisarPaquete`
# (scripts/hookpar/main.go:150), and each one receives its own `*ast.File`. So the assertion
# would still not be able to turn red.

printf 'test-hook-parallelism gate: %s passed, %s failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
