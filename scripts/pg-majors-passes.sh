#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Per-leg shard runner for .github/workflows/pg-majors.yml.
# Keep this script literal and GitHub-expression-free so pgmajorsenvtest can
# execute and mutate-test it directly.
# Record every test result without disabling fail-fast for setup or ledger writes.
set -euo pipefail
majors="${PG_MAJORS-15 16 17 18}"
shard="${PG_SHARD-1}"
shards="${PG_SHARDS-2}"
if [ -z "${majors//[[:space:]]/}" ]; then
  echo "::error::PG_MAJORS is empty; a leg must name the major it verifies" >&2
  exit 1
fi
for m in $majors; do
  case "$m" in
    15 | 16 | 17 | 18) ;;
    *)
      echo "::error::PG_MAJORS names unsupported major '$m'; supported majors are 15 16 17 18" >&2
      exit 1 ;;
  esac
done
case "$shard" in
  '' | *[!0-9]*)
    echo "::error::PG_SHARD must be a positive integer (got '$shard')" >&2
    exit 1 ;;
esac
case "$shards" in
  '' | *[!0-9]*)
    echo "::error::PG_SHARDS must be a positive integer (got '$shards')" >&2
    exit 1 ;;
esac
if [ "$shards" -lt 1 ] || [ "$shard" -lt 1 ] || [ "$shard" -gt "$shards" ]; then
  echo "::error::PG_SHARD=$shard is outside 1..$shards" >&2
  exit 1
fi
pkgs_rel=$(grep -v '^#' .github/ci/pg-majors-packages.txt | grep -v '^[[:space:]]*$')
if grep -Fxq 'core/internal/store/sqlstore' <<< "$pkgs_rel"; then
  sharded_pkg='core/internal/store/sqlstore'
else
  sharded_pkg=$(head -n 1 <<< "$pkgs_rel")
fi
other_pkgs=$(grep -Fxv "$sharded_pkg" <<< "$pkgs_rel" | sed 's|^|github.com/olivaresai/olivares/|' || true)
sharded_full="github.com/olivaresai/olivares/${sharded_pkg}"
go test -list '^Test' "$sharded_full" > pg-majors-sqlstore-list.txt
: > pg-majors-exits.txt
# shellcheck disable=SC2086 # $majors is the validated space-separated selection.
for m in $majors; do
  port=$(eval "echo \${PGPORT_$m}")
  skip=$(python3 scripts/pg-majors-evaluate.py --skip-pattern "$m")
  shard_run=$(python3 scripts/pg-majors-evaluate.py \
    --shard-run-pattern "$shard" "$shards" \
    --test-list pg-majors-sqlstore-list.txt \
    --write-selected "pg-majors-selected-${m}-s${shard}.txt")
  echo "== pass pg${m} shard ${shard}/${shards} (host port ${port}) =="
  # Per-major legs run with ONE server: do not export MAJOR_DSNS or OTHER_DSN
  # here. Cross-major tests are excluded before execution and run in pg-major-matrix.
  # Using -run for sharding is safe here because --shard-run-pattern emits an
  # exact anchored union of `go test -list` names and evaluate enforces both
  # conservation and `executed ⊇ selected` (so an empty/dropped -run turns RED).
  if env \
    OLIVARES_TEST_POSTGRES_DSN="postgres://olivares_app:apppw@127.0.0.1:${port}/olivares?sslmode=disable" \
    OLIVARES_TEST_POSTGRES_ADMIN_DSN="postgres://olivares_admin:adminpw@127.0.0.1:${port}/olivares?sslmode=disable" \
    OLIVARES_TEST_POSTGRES_SUPERUSER_DSN="postgres://postgres:postgres@127.0.0.1:${port}/postgres?sslmode=disable" \
    OLIVARES_TEST_VECTOR_DSN="postgres://olivares_app:apppw@127.0.0.1:${port}/olivares?sslmode=disable" \
    OLIVARES_TEST_POSTGRES_REQUIRED=1 \
    OLIVARES_TEST_PG_EXPECT_MAJOR="$m" \
    go test -json -run "$shard_run" -skip "$skip" -count=1 -timeout 300m "$sharded_full" > "gotest-${m}-s${shard}.json" 2>&1; then
    pass_rc=0
  else
    pass_rc=$?
  fi
  if [ "$shard" -eq 1 ] && [ -n "$other_pkgs" ]; then
    # shellcheck disable=SC2086 # $other_pkgs is the newline-separated non-sharded package list.
    if env \
      OLIVARES_TEST_POSTGRES_DSN="postgres://olivares_app:apppw@127.0.0.1:${port}/olivares?sslmode=disable" \
      OLIVARES_TEST_POSTGRES_ADMIN_DSN="postgres://olivares_admin:adminpw@127.0.0.1:${port}/olivares?sslmode=disable" \
      OLIVARES_TEST_POSTGRES_SUPERUSER_DSN="postgres://postgres:postgres@127.0.0.1:${port}/postgres?sslmode=disable" \
      OLIVARES_TEST_VECTOR_DSN="postgres://olivares_app:apppw@127.0.0.1:${port}/olivares?sslmode=disable" \
      OLIVARES_TEST_POSTGRES_REQUIRED=1 \
      OLIVARES_TEST_PG_EXPECT_MAJOR="$m" \
      go test -json -skip "$skip" -count=1 -timeout 300m $other_pkgs >> "gotest-${m}-s${shard}.json" 2>&1; then
      other_rc=0
    else
      other_rc=$?
    fi
    if [ "$pass_rc" -eq 0 ] && [ "$other_rc" -ne 0 ]; then
      pass_rc=$other_rc
    fi
  fi
  echo "${m}-s${shard} ${pass_rc}" >> pg-majors-exits.txt
done
cat pg-majors-exits.txt
