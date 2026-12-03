#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# ci-dr-pg-replica-drill.sh — run the three PostgreSQL DR topology refusal tests
# against real ephemeral PostgreSQL 16 clusters (primary, streaming physical
# standby, and an independent unrelated cluster) and require every test to pass
# with zero skips.
#
# Usage:
#   bash scripts/ci-dr-pg-replica-drill.sh
#   bash scripts/ci-dr-pg-replica-drill.sh --verify-report <go-test-json-file>
#
# Exit codes:
#   0  all three DR topology refusal tests passed with zero skips
#   1  one or more tests failed, skipped, or did not run
#   2  COULD NOT RUN (missing PG16 binaries, tool, or cluster setup failure)
set -euo pipefail

REQUIRED_TESTS=(
  TestDRRefusesAnAdminReaderOnAPhysicalReplica
  TestDRRefusesAnAdminReaderOnAnUnrelatedCluster
  TestDRRefusesADDLPoolOnAStandby
)

verify_report() {
  local report="$1"
  if [ ! -f "$report" ]; then
    echo "ci-dr-pg-replica-drill: COULD NOT RUN — report file not found: $report" >&2
    return 2
  fi
  python3 - "$report" "${REQUIRED_TESTS[@]}" <<'PY'
import json
import sys

report_path = sys.argv[1]
required = sys.argv[2:]
passed = set()
skipped = set()
failed = set()

with open(report_path, encoding="utf-8") as fh:
    for line in fh:
        line = line.strip()
        if not line:
            continue
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        if not isinstance(ev, dict):
            continue
        test = ev.get("Test")
        action = ev.get("Action")
        if not test:
            continue
        if action == "pass":
            passed.add(test)
        elif action == "skip":
            skipped.add(test)
        elif action == "fail":
            failed.add(test)

problems = []
for name in required:
    if name in skipped:
        problems.append(f"{name}: skipped (a skip is not a pass)")
    elif name in failed:
        problems.append(f"{name}: failed")
    elif name not in passed:
        problems.append(f"{name}: did not pass")

if problems:
    for p in problems:
        print(f"ci-dr-pg-replica-drill: FAIL — {p}", file=sys.stderr)
    sys.exit(1)

print(f"ci-dr-pg-replica-drill: PASS — all {len(required)} DR topology refusal tests passed with 0 skips")
PY
}

if [ "${1:-}" = "--verify-report" ]; then
  [ $# -eq 2 ] || { echo "usage: $0 --verify-report <file>" >&2; exit 2; }
  verify_report "$2"
  exit $?
fi

if [ $# -ne 0 ]; then
  echo "usage: $0 [--verify-report <file>]" >&2
  exit 2
fi

resolve_pg16_bindir() {
  local entry major dir
  if [ -n "${OLIVARES_TEST_PITR_BINDIRS:-}" ]; then
    IFS=',' read -ra entries <<< "$OLIVARES_TEST_PITR_BINDIRS"
    for entry in "${entries[@]}"; do
      major="${entry%%=*}"
      dir="${entry#*=}"
      if [ "$major" = "16" ] && [ -n "$dir" ] && [ -x "$dir/initdb" ]; then
        printf '%s\n' "$dir"
        return 0
      fi
    done
  fi
  local fallback="${OLIVARES_PG16_FALLBACK_BINDIR:-/usr/lib/postgresql/16/bin}"
  if [ -x "$fallback/initdb" ]; then
    printf '%s\n' "$fallback"
    return 0
  fi
  return 1
}

PG16_BIN="$(resolve_pg16_bindir || true)"
if [ -z "$PG16_BIN" ]; then
  echo "ci-dr-pg-replica-drill: COULD NOT RUN — no PostgreSQL 16 server binaries found (set OLIVARES_TEST_PITR_BINDIRS=16=<dir>)" >&2
  exit 2
fi

for bin in initdb pg_ctl pg_basebackup pg_isready psql; do
  if [ ! -x "$PG16_BIN/$bin" ]; then
    echo "ci-dr-pg-replica-drill: COULD NOT RUN — missing $PG16_BIN/$bin" >&2
    exit 2
  fi
done

for tool in python3 go; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "ci-dr-pg-replica-drill: COULD NOT RUN — missing $tool on PATH" >&2
    exit 2
  fi
done

SCRATCH="$(mktemp -d "${TMPDIR:-/tmp}/olivares-dr-replica.XXXXXX")"
PRIMARY_DIR="$SCRATCH/primary"
REPLICA_DIR="$SCRATCH/replica"
UNRELATED_DIR="$SCRATCH/unrelated"
STARTED_DIRS=()

cleanup() {
  local d
  for d in "${STARTED_DIRS[@]}"; do
    "$PG16_BIN/pg_ctl" -D "$d" -m immediate -w stop >/dev/null 2>&1 || true
  done
  rm -rf -- "$SCRATCH"
}
trap cleanup EXIT

mkdir -p "$SCRATCH/sock-primary" "$SCRATCH/sock-replica" "$SCRATCH/sock-unrelated"
chmod 700 "$SCRATCH/sock-primary" "$SCRATCH/sock-replica" "$SCRATCH/sock-unrelated"

read -r PRIMARY_PORT REPLICA_PORT UNRELATED_PORT < <(python3 - <<'PY'
import socket

socks = []
ports = []
for _ in range(3):
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.bind(("127.0.0.1", 0))
    ports.append(str(s.getsockname()[1]))
    socks.append(s)
for s in socks:
    s.close()
print(" ".join(ports))
PY
)

wait_ready() {
  local port="$1"
  local i
  for i in $(seq 1 60); do
    if "$PG16_BIN/pg_isready" -h 127.0.0.1 -p "$port" -U postgres -d postgres >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.5
  done
  echo "ci-dr-pg-replica-drill: COULD NOT RUN — PostgreSQL on port $port did not become ready" >&2
  return 2
}

provision_roles_and_db() {
  local port="$1"
  "$PG16_BIN/psql" -h 127.0.0.1 -p "$port" -U postgres -d postgres -v ON_ERROR_STOP=1 >/dev/null <<'SQL'
CREATE ROLE olivares_app LOGIN PASSWORD 'olivares_app' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS;
CREATE ROLE olivares_admin LOGIN PASSWORD 'olivares_admin' NOSUPERUSER NOCREATEDB NOCREATEROLE BYPASSRLS;
CREATE DATABASE olivares OWNER olivares_app;
SQL
  "$PG16_BIN/psql" -h 127.0.0.1 -p "$port" -U postgres -d olivares -v ON_ERROR_STOP=1 >/dev/null <<'SQL'
GRANT USAGE, CREATE ON SCHEMA public TO olivares_app;
GRANT USAGE ON SCHEMA public TO olivares_admin;
SQL
}

# 1. Primary cluster
"$PG16_BIN/initdb" --username=postgres --auth=trust --no-sync -D "$PRIMARY_DIR" >/dev/null
cat >> "$PRIMARY_DIR/postgresql.conf" <<EOF
listen_addresses = '127.0.0.1'
port = ${PRIMARY_PORT}
unix_socket_directories = '${SCRATCH}/sock-primary'
wal_level = replica
max_wal_senders = 4
max_replication_slots = 4
hot_standby = on
fsync = off
synchronous_commit = off
shared_buffers = 64MB
EOF
cat > "$PRIMARY_DIR/pg_hba.conf" <<'EOF'
local   all         all                       trust
host    all         all         127.0.0.1/32  trust
host    replication postgres    127.0.0.1/32  trust
EOF
STARTED_DIRS+=("$PRIMARY_DIR")
"$PG16_BIN/pg_ctl" -D "$PRIMARY_DIR" -l "$SCRATCH/primary.log" -w start >/dev/null
wait_ready "$PRIMARY_PORT"
provision_roles_and_db "$PRIMARY_PORT"

# 2. Streaming physical standby of primary
"$PG16_BIN/pg_basebackup" -h 127.0.0.1 -p "$PRIMARY_PORT" -U postgres \
  -D "$REPLICA_DIR" -Fp -Xs -R >/dev/null
chmod 700 "$REPLICA_DIR"
cat >> "$REPLICA_DIR/postgresql.auto.conf" <<EOF
listen_addresses = '127.0.0.1'
port = ${REPLICA_PORT}
unix_socket_directories = '${SCRATCH}/sock-replica'
hot_standby = on
EOF
STARTED_DIRS+=("$REPLICA_DIR")
"$PG16_BIN/pg_ctl" -D "$REPLICA_DIR" -l "$SCRATCH/replica.log" -w start >/dev/null
wait_ready "$REPLICA_PORT"

in_recovery="$("$PG16_BIN/psql" -h 127.0.0.1 -p "$REPLICA_PORT" -U postgres -d olivares -tAc 'SELECT pg_is_in_recovery()' | tr -d '[:space:]')"
if [ "$in_recovery" != "t" ]; then
  echo "ci-dr-pg-replica-drill: COULD NOT RUN — replica did not start in recovery (got '$in_recovery')" >&2
  exit 2
fi

# 3. Independent unrelated cluster with the same database and role names
"$PG16_BIN/initdb" --username=postgres --auth=trust --no-sync -D "$UNRELATED_DIR" >/dev/null
cat >> "$UNRELATED_DIR/postgresql.conf" <<EOF
listen_addresses = '127.0.0.1'
port = ${UNRELATED_PORT}
unix_socket_directories = '${SCRATCH}/sock-unrelated'
fsync = off
synchronous_commit = off
shared_buffers = 64MB
EOF
cat > "$UNRELATED_DIR/pg_hba.conf" <<'EOF'
local   all         all                       trust
host    all         all         127.0.0.1/32  trust
EOF
STARTED_DIRS+=("$UNRELATED_DIR")
"$PG16_BIN/pg_ctl" -D "$UNRELATED_DIR" -l "$SCRATCH/unrelated.log" -w start >/dev/null
wait_ready "$UNRELATED_PORT"
provision_roles_and_db "$UNRELATED_PORT"

export OLIVARES_TEST_POSTGRES_DSN="postgres://olivares_app:olivares_app@127.0.0.1:${PRIMARY_PORT}/olivares?sslmode=disable"
export OLIVARES_TEST_POSTGRES_ADMIN_DSN="postgres://olivares_admin:olivares_admin@127.0.0.1:${PRIMARY_PORT}/olivares?sslmode=disable"
export OLIVARES_TEST_POSTGRES_SUPERUSER_DSN="postgres://postgres@127.0.0.1:${PRIMARY_PORT}/postgres?sslmode=disable"
export OLIVARES_TEST_PG_REPLICA_DSN="postgres://olivares_admin:olivares_admin@127.0.0.1:${REPLICA_PORT}/olivares?sslmode=disable"
export OLIVARES_TEST_PG_REPLICA_APP_DSN="postgres://olivares_app:olivares_app@127.0.0.1:${REPLICA_PORT}/olivares?sslmode=disable"
export OLIVARES_TEST_PG_UNRELATED_DSN="postgres://olivares_admin:olivares_admin@127.0.0.1:${UNRELATED_PORT}/olivares?sslmode=disable"

report="$SCRATCH/dr-replica-events.jsonl"
run_expr='^(TestDRRefusesAnAdminReaderOnAPhysicalReplica|TestDRRefusesAnAdminReaderOnAnUnrelatedCluster|TestDRRefusesADDLPoolOnAStandby)$'

test_rc=0
go test -count=1 -json -timeout 5m ./cmd/olivares -run "$run_expr" > "$report" || test_rc=$?
if [ "$test_rc" -ne 0 ]; then
  cat "$report" >&2
  exit "$test_rc"
fi

verify_report "$report"
