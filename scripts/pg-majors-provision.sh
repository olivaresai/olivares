#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# Verify that a per-major pg-majors service container reports its declared major
# version, emit its PG_MAJOR_DSN_VERIFIED receipt, apply disposable tmpfs tuning,
# and provision the olivares_app/olivares_admin roles and pgvector extension.
set -euo pipefail

command -v psql >/dev/null 2>&1 || { sudo apt-get update && sudo apt-get install -y --no-install-recommends postgresql-client; }
: > pg-majors-receipts.txt
port=$(eval "echo \${PGPORT_$MAJOR}")
svn=$(psql "postgres://postgres@127.0.0.1:${port}/postgres" -tAc "SHOW server_version_num")
if [ "${svn:0:2}" != "$MAJOR" ]; then
  echo "::error::service postgres (port $port) reports server_version_num=$svn — wrong major behind the port (want $MAJOR)" >&2
  exit 1
fi
# RECEIPT, honestly labelled: this proves the EXPORTED DSN points at
# major $MAJOR; pgtest independently corroborates
# OLIVARES_TEST_PG_EXPECT_MAJOR on its own connection before provisioning.
echo "PG_MAJOR_DSN_VERIFIED|major=$MAJOR|shard=$SHARD|port=$port|server_version_num=$svn" | tee -a pg-majors-receipts.txt
base="postgres://postgres@127.0.0.1:${port}"
# Disposable tmpfs service container only (production keeps normal
# PostgreSQL durability settings): disabling fsync, synchronous_commit,
# and full_page_writes avoids checkpoint flush latency across hundreds
# of per-test database creations on throwaway CI fixtures.
psql "$base/postgres" -v ON_ERROR_STOP=1 -c "ALTER SYSTEM SET fsync = off;"
psql "$base/postgres" -v ON_ERROR_STOP=1 -c "ALTER SYSTEM SET synchronous_commit = off;"
psql "$base/postgres" -v ON_ERROR_STOP=1 -c "ALTER SYSTEM SET full_page_writes = off;"
psql "$base/postgres" -v ON_ERROR_STOP=1 -c "SELECT pg_reload_conf();"
psql "$base/postgres" -v ON_ERROR_STOP=1 -v app_password=apppw -f deploy/postgres/01-app-role.sql
psql "$base/postgres" -v ON_ERROR_STOP=1 -c \
  "DROP ROLE IF EXISTS olivares_admin; CREATE ROLE olivares_admin LOGIN PASSWORD 'adminpw' NOSUPERUSER BYPASSRLS NOCREATEROLE NOCREATEDB NOREPLICATION;"
psql "$base/postgres" -v ON_ERROR_STOP=1 -c \
  "GRANT CONNECT ON DATABASE olivares TO olivares_admin;"
psql "$base/olivares" -v ON_ERROR_STOP=1 -c \
  "GRANT USAGE ON SCHEMA public TO olivares_admin; ALTER DEFAULT PRIVILEGES FOR ROLE olivares_app IN SCHEMA public GRANT SELECT ON TABLES TO olivares_admin;"
psql "$base/olivares" -v ON_ERROR_STOP=1 -c \
  "CREATE EXTENSION IF NOT EXISTS vector;"
