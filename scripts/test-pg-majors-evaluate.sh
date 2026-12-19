#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Mutation battery for scripts/pg-majors-evaluate.py — every row is a failure mode
# the evaluator must catch, plus the green baseline it must accept. A gate that
# has only ever been seen passing has never been seen working (the repo's
# standing rule for lint:cosign-pins and lint:ci-ports); the pg-majors workflow
# runs this battery in the same job before trusting the evaluator's verdict.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/olivares-pgmaj-eval.XXXXXX")" || exit 1
cleanup() { rm -rf "$WORK"; }
trap cleanup EXIT HUP INT TERM

pass=0
fail=0
check() {
	if [ "$3" -eq 0 ]; then
		pass=$((pass + 1))
		printf '  ok    %-58s %s\n' "$1" "$2"
	else
		fail=$((fail + 1))
		printf '  FAIL  %-58s %s\n' "$1" "$2"
	fi
}

# baseline fixture: 2 packages (pkg/alpha sharded across s1+s2, pkg/beta on s1),
# floors 2 and 1, 1 cross-major test in pg-major-matrix, four clean majors.
setup() { # setup <casedir>
	local d="$1"
	mkdir -p "$d/.github/ci"
	cat >"$d/.github/ci/pg-majors-packages.txt" <<'EOF'
# comment line
pkg/alpha
pkg/beta
EOF
	cat >"$d/.github/ci/pg-majors-expectations.json" <<'EOF'
{"floors": {"pkg/alpha": 2, "pkg/beta": 1}}
EOF
	cat >"$d/.github/ci/pg-majors-cross-tests.txt" <<'EOF'
# cross-major tests
TestCrossMatrix
EOF
	: >"$d/pg-majors-exits.txt"
	: >"$d/pg-majors-receipts.txt"
	: >"$d/pg-majors-receipts-matrix.txt"
	for m in 15 16 17 18; do
		cat >"$d/gotest-${m}-s1.json" <<EOF
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha","Test":"TestOne"}
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/beta","Test":"TestB"}
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha"}
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/beta"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=$m|connected=$m|server_version_num=${m}0000\n"}
EOF
		cat >"$d/gotest-${m}-s2.json" <<EOF
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha","Test":"TestTwo"}
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=$m|connected=$m|server_version_num=${m}0000\n"}
EOF
		for s in 1 2; do
			printf 'TestCrossMatrix\nTestOne\nTestTwo\n' >"$d/pg-majors-sqlstore-list-${m}-s${s}.txt"
			echo "${m}-s${s} 0" >>"$d/pg-majors-exits.txt"
			echo "PG_MAJOR_DSN_VERIFIED|major=$m|shard=$s|port=400${s}${m}|server_version_num=${m}0000" >>"$d/pg-majors-receipts.txt"
		done
		printf 'TestOne\n' >"$d/pg-majors-selected-${m}-s1.txt"
		printf 'TestTwo\n' >"$d/pg-majors-selected-${m}-s2.txt"
		echo "PG_MAJOR_DSN_VERIFIED|major=$m|port=4100$m|server_version_num=${m}0000" >>"$d/pg-majors-receipts-matrix.txt"
	done
	cat >"$d/gotest-matrix.json" <<'EOF'
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha","Test":"TestCrossMatrix"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    guardmajormatrix_pg_test.go:452: GUARD_SHAPE_CERTIFIED|major=15|relations=3|predicates_compared=true\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    guardmajormatrix_pg_test.go:452: GUARD_SHAPE_CERTIFIED|major=16|relations=3|predicates_compared=true\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    guardmajormatrix_pg_test.go:452: GUARD_SHAPE_CERTIFIED|major=17|relations=3|predicates_compared=true\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    guardmajormatrix_pg_test.go:452: GUARD_SHAPE_CERTIFIED|major=18|relations=3|predicates_compared=true\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=15|connected=15|server_version_num=150000\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=16|connected=16|server_version_num=160000\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=17|connected=17|server_version_num=170000\n"}
{"Action":"output","Package":"github.com/olivaresai/olivares/pkg/alpha","Output":"    pgtest.go:220: PG_MAJOR_ASSERTED|expected=18|connected=18|server_version_num=180000\n"}
{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha"}
EOF
	echo "matrix 0" >>"$d/pg-majors-exits.txt"
}

run_case() { # run_case <name>  (case dir must exist) -> sets rc
	(cd "$WORK/$1" && python3 "$ROOT/scripts/pg-majors-evaluate.py" >out.log 2>&1)
	rc=$?
}

# ---- green baseline -------------------------------------------------------
setup "$WORK/green"
run_case green
check "clean four-major sharded + matrix run is ACCEPTED" "baseline" "$rc"

# ---- selector modes -------------------------------------------------------
setup "$WORK/selection"
cat >"$WORK/selection/.github/ci/pg-majors-expectations.json" <<'EOF'
{"floors":{"pkg/alpha":2,"pkg/beta":1},"exclusions":[
  {"test":"TestHelper","majors":[15,16,17,18],"reason":"subprocess entry point"},
  {"test":"TestMajorSpecific","majors":[15,16],"reason":"capability starts at 17"},
  {"test":"TestPortable/postgres/impossible_type","majors":[15,16,17,18],"reason":"native type prevents this fixture"}
]}
EOF
(cd "$WORK/selection" && python3 "$ROOT/scripts/pg-majors-evaluate.py" --skip-pattern 15 >pattern)
rc=$?
ok=1
if [ "$rc" -eq 0 ] && [ "$(cat "$WORK/selection/pattern")" = '^TestHelper$|^TestMajorSpecific$|^TestPortable$/^postgres$/^impossible_type$' ]; then ok=0; fi
check "selection names exactly the declared major's exclusions" "native Go selector" "$ok"
(cd "$WORK/selection" && python3 "$ROOT/scripts/pg-majors-evaluate.py" --skip-pattern 18 >pattern)
rc=$?
ok=1
if [ "$rc" -eq 0 ] && [ "$(cat "$WORK/selection/pattern")" = '^TestHelper$|^TestPortable$/^postgres$/^impossible_type$' ]; then ok=0; fi
check "a later major keeps its supported capability in scope" "major boundary" "$ok"

(cd "$WORK/selection" && python3 "$ROOT/scripts/pg-majors-evaluate.py" --cross-run-pattern >cross)
rc=$?
ok=1
if [ "$rc" -eq 0 ] && [ "$(cat "$WORK/selection/cross")" = '^(TestCrossMatrix)$' ]; then ok=0; fi
check "cross-run-pattern anchors all cross-major tests" "cross selector" "$ok"

printf 'TestAlpha\nTestBeta\nTestGamma\nTestDelta\nTestCrossMatrix\nok github.com/olivaresai/olivares/pkg/alpha 0.01s\n' >"$WORK/selection/all.txt"
(cd "$WORK/selection" && python3 "$ROOT/scripts/pg-majors-evaluate.py" --shard-run-pattern 1 2 --test-list all.txt --write-selected s1.txt >r1 &&
	python3 "$ROOT/scripts/pg-majors-evaluate.py" --shard-run-pattern 2 2 --test-list all.txt --write-selected s2.txt >r2)
rc=$?
if [ "$rc" -eq 0 ]; then
	python3 - "$WORK/selection/s1.txt" "$WORK/selection/s2.txt" <<'PY'
import sys
s1 = set(open(sys.argv[1]).read().split())
s2 = set(open(sys.argv[2]).read().split())
assert s1 and s2
assert not (s1 & s2)
assert "TestCrossMatrix" not in (s1 | s2)
assert (s1 | s2) == {"TestAlpha", "TestBeta", "TestGamma", "TestDelta"}
PY
	rc=$?
fi
check "shard-run-pattern partitions non-cross tests disjointly" "shard selector" "$rc"

# ---- mutations: every one must turn the verdict red -----------------------
setup "$WORK/m-fail-event"
echo '{"Action":"fail","Package":"github.com/olivaresai/olivares/pkg/beta","Test":"TestBroke"}' >>"$WORK/m-fail-event/gotest-18-s1.json"
run_case m-fail-event
[ "$rc" -ne 0 ] && grep -q 'FAIL in matrix packages' "$WORK/m-fail-event/out.log"
check "a failure event stays RED even with a forged zero exit" "assertion preservation" "$?"

setup "$WORK/m-exit"
sed -i 's/^17-s2 0$/17-s2 1/' "$WORK/m-exit/pg-majors-exits.txt"
run_case m-exit
[ "$rc" -ne 0 ] && grep -q "pg17 shard 2: go test exit 1" "$WORK/m-exit/out.log"
check "a non-zero shard exit is RED" "exit status" "$?"

setup "$WORK/m-floor"
sed -i '0,/TestTwo/{/TestTwo/d}' "$WORK/m-floor/gotest-16-s2.json"
run_case m-floor
[ "$rc" -ne 0 ] && grep -q "pkg/alpha passed 1 < floor 2" "$WORK/m-floor/out.log"
check "a pass below its floor is RED" "under-execution" "$?"

setup "$WORK/m-skip"
echo '{"Action":"skip","Package":"github.com/olivaresai/olivares/pkg/beta","Test":"TestSkipped"}' >>"$WORK/m-skip/gotest-18-s1.json"
run_case m-skip
[ "$rc" -ne 0 ] && grep -q "SKIP in matrix packages" "$WORK/m-skip/out.log"
check "a single SKIP in a matrix package is RED" "no-skip rule" "$?"

setup "$WORK/m-receipt"
sed -i '/major=16|shard=2/d' "$WORK/m-receipt/pg-majors-receipts.txt"
run_case m-receipt
[ "$rc" -ne 0 ] && grep -q "receipts do not cover exactly" "$WORK/m-receipt/out.log"
check "a missing major shard receipt is RED" "receipt coverage" "$?"

setup "$WORK/m-dupe"
sed -i 's/major=16|shard=2/major=15|shard=2/' "$WORK/m-dupe/pg-majors-receipts.txt"
run_case m-dupe
[ "$rc" -ne 0 ] && grep -q "receipts do not cover exactly" "$WORK/m-dupe/out.log"
check "duplicate receipts for the SAME (major, shard) are RED" "same-server trap" "$?"

setup "$WORK/m-missing-shard"
rm "$WORK/m-missing-shard/gotest-17-s2.json"
run_case m-missing-shard
[ "$rc" -ne 0 ] && grep -q "gotest-17-s2.json missing" "$WORK/m-missing-shard/out.log"
check "a missing shard stream is RED" "absent shard" "$?"

setup "$WORK/m-dup-test-across-shards"
echo '{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/alpha","Test":"TestOne"}' >>"$WORK/m-dup-test-across-shards/gotest-16-s2.json"
run_case m-dup-test-across-shards
[ "$rc" -ne 0 ] && grep -q "duplicate test(s) executed across shards" "$WORK/m-dup-test-across-shards/out.log"
check "duplicate test executed across shards is RED" "shard disjointness" "$?"

setup "$WORK/m-dropped-test"
printf 'TestCrossMatrix\nTestOne\nTestTwo\nTestDropped\n' >"$WORK/m-dropped-test/pg-majors-sqlstore-list-15-s1.txt"
printf 'TestCrossMatrix\nTestOne\nTestTwo\nTestDropped\n' >"$WORK/m-dropped-test/pg-majors-sqlstore-list-15-s2.txt"
run_case m-dropped-test
[ "$rc" -ne 0 ] && grep -q "conservation failed — dropped test(s)" "$WORK/m-dropped-test/out.log"
check "a test dropped from shards+cross is RED" "exact conservation" "$?"

setup "$WORK/m-unexecuted-selected"
printf 'TestCrossMatrix\nTestOne\nTestTwo\nTestThree\n' >"$WORK/m-unexecuted-selected/pg-majors-sqlstore-list-16-s1.txt"
printf 'TestCrossMatrix\nTestOne\nTestTwo\nTestThree\n' >"$WORK/m-unexecuted-selected/pg-majors-sqlstore-list-16-s2.txt"
printf 'TestTwo\nTestThree\n' >"$WORK/m-unexecuted-selected/pg-majors-selected-16-s2.txt"
run_case m-unexecuted-selected
[ "$rc" -ne 0 ] && grep -q "pass pg16 shard 2: selected test(s) did not pass: \['TestThree'\]" "$WORK/m-unexecuted-selected/out.log"
check "a selected shard test that never executed is RED" "executed >= selected" "$?"

setup "$WORK/m-matrix-receipt"
sed -i '/major=18/d' "$WORK/m-matrix-receipt/pg-majors-receipts-matrix.txt"
run_case m-matrix-receipt
[ "$rc" -ne 0 ] && grep -q "pg-major-matrix receipts do not cover" "$WORK/m-matrix-receipt/out.log"
check "a missing pg-major-matrix DSN receipt is RED" "matrix receipts" "$?"

setup "$WORK/m-matrix-skip"
echo '{"Action":"skip","Package":"github.com/olivaresai/olivares/pkg/alpha","Test":"TestCrossMatrix"}' >>"$WORK/m-matrix-skip/gotest-matrix.json"
run_case m-matrix-skip
[ "$rc" -ne 0 ] && grep -q "SKIP in cross-major tests" "$WORK/m-matrix-skip/out.log"
check "a skipped cross-major test in pg-major-matrix is RED" "cross no-skip" "$?"

setup "$WORK/m-matrix-missing-cert"
grep -v 'GUARD_SHAPE_CERTIFIED|major=17' "$WORK/m-matrix-missing-cert/gotest-matrix.json" >"$WORK/m-matrix-missing-cert/tmp.json"
mv "$WORK/m-matrix-missing-cert/tmp.json" "$WORK/m-matrix-missing-cert/gotest-matrix.json"
run_case m-matrix-missing-cert
[ "$rc" -ne 0 ] && grep -q "GUARD_SHAPE_CERTIFIED receipts do not cover" "$WORK/m-matrix-missing-cert/out.log"
check "a missing GUARD_SHAPE_CERTIFIED major receipt is RED" "matrix certification" "$?"

setup "$WORK/m-matrix-missing-test"
grep -v '"Test":"TestCrossMatrix"' "$WORK/m-matrix-missing-test/gotest-matrix.json" >"$WORK/m-matrix-missing-test/tmp.json"
mv "$WORK/m-matrix-missing-test/tmp.json" "$WORK/m-matrix-missing-test/gotest-matrix.json"
run_case m-matrix-missing-test
[ "$rc" -ne 0 ] && grep -q "cross-major test(s) did not pass" "$WORK/m-matrix-missing-test/out.log"
check "an unexecuted cross-major test is RED" "cross completeness" "$?"

setup "$WORK/m-stowaway"
printf 'pkg/gamma\n' >>"$WORK/m-stowaway/.github/ci/pg-majors-packages.txt"
run_case m-stowaway
[ "$rc" -ne 0 ] && grep -q "floors mismatch" "$WORK/m-stowaway/out.log"
check "a listed package with NO floor is RED" "stowaway package" "$?"

setup "$WORK/m-zerofloor"
sed -i 's/"pkg\/beta": 1/"pkg\/beta": 0/' "$WORK/m-zerofloor/.github/ci/pg-majors-expectations.json"
run_case m-zerofloor
[ "$rc" -ne 0 ] && grep -q "every floor must be > 0" "$WORK/m-zerofloor/out.log"
check "a zero floor is RED" "test-less package trap" "$?"

setup "$WORK/m-torn"
printf '{"Action":"pass","Package":"github.com/olivaresai/olivares/pkg/beta"' >>"$WORK/m-torn/gotest-17-s1.json"
run_case m-torn
[ "$rc" -ne 0 ] && grep -q "stream is torn" "$WORK/m-torn/out.log"
check "a torn stream line is RED" "truncated write" "$?"

setup "$WORK/m-terminal"
grep -v '"Package":"github.com/olivaresai/olivares/pkg/alpha"}$' \
	"$WORK/m-terminal/gotest-16-s2.json" >"$WORK/m-terminal/stream.tmp"
mv "$WORK/m-terminal/stream.tmp" "$WORK/m-terminal/gotest-16-s2.json"
run_case m-terminal
[ "$rc" -ne 0 ] && grep -q "no terminal package event" "$WORK/m-terminal/out.log"
check "a stream without its package event is RED" "truncated stream" "$?"

setup "$WORK/m-no-assert"
grep -v 'PG_MAJOR_ASSERTED' "$WORK/m-no-assert/gotest-15-s1.json" >"$WORK/m-no-assert/stream.tmp"
mv "$WORK/m-no-assert/stream.tmp" "$WORK/m-no-assert/gotest-15-s1.json"
run_case m-no-assert
[ "$rc" -ne 0 ] && grep -q "no PG_MAJOR_ASSERTED receipt" "$WORK/m-no-assert/out.log"
check "a shard with no major assertion is RED" "closing condition" "$?"

setup "$WORK/m-wrong-assert"
sed -i 's/expected=17|connected=17/expected=17|connected=16/' "$WORK/m-wrong-assert/gotest-17-s1.json"
run_case m-wrong-assert
[ "$rc" -ne 0 ] && grep -q "PG_MAJOR_ASSERTED expected=17 connected=16" "$WORK/m-wrong-assert/out.log"
check "a shard that measured another server is RED" "assertion mismatch" "$?"

echo
echo "pg-majors-evaluate: ${pass} passed, ${fail} failed"
[ "$fail" -eq 0 ] || exit 1
