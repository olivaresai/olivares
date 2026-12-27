#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 Olivares AI
# SPDX-License-Identifier: AGPL-3.0-only
# Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
#
# make.sh writes the dumps that dr_pgarchive_test.go reads, with PostgreSQL's own programs:
#
#   eval "$(scripts/ensure-pitr-pg-binaries.sh --dest /abs/dir | sed 's/^/export /')"
#   cmd/olivares/testdata/pgdump/make.sh
#
# For each version it makes one database, dumps it (pg<n>.bin) and keeps what that version's
# pg_restore --list prints of the dump (pg<n>.golden.txt). Version 18 also writes the other forms
# of --format=custom: through a pipe, without compression, with zstd and with lz4. Versions 16 and 18
# also write one to standard output that is a file, where the table of contents comes twice; that of
# version 18 has the statistics, whose definitions the second one leaves out.
set -euo pipefail
cd "$(dirname "$0")"
: "${OLIVARES_TEST_PITR_BINDIRS:?see the head of this file}"
work=$(mktemp -d)
bin=
finish() {
	if [ -n "$bin" ]; then "$bin/pg_ctl" -D "$work/data" -m immediate stop >"$work/stop.log" 2>&1 || true; fi
	rm -rf "$work"
}
trap finish EXIT

IFS=, read -ra pairs <<<"$OLIVARES_TEST_PITR_BINDIRS"
for pair in "${pairs[@]}"; do
	version=${pair%%=*}
	bin=${pair#*=}
	"$bin/initdb" -D "$work/data" -U olivares -A trust --encoding=UTF8 --locale=C --no-sync >"$work/initdb.log"
	"$bin/pg_ctl" -D "$work/data" -w -l "$work/server.log" -o "-c listen_addresses='' -k $work" start >"$work/start.log"
	run=(-h "$work" -U olivares)
	"$bin/psql" "${run[@]}" -d postgres -v ON_ERROR_STOP=1 -qc 'CREATE DATABASE estate'
	"$bin/psql" "${run[@]}" -d estate -v ON_ERROR_STOP=1 -q <<-'SQL'
		COMMENT ON DATABASE estate IS 'left out of the list';
		CREATE SCHEMA other;
		CREATE FUNCTION public.olivares_directory_inventory_v1(a text, b text) RETURNS text LANGUAGE sql AS 'SELECT a || b';
		CREATE TABLE public.a_big_one (id bigserial PRIMARY KEY, body text NOT NULL);
		COMMENT ON TABLE public.a_big_one IS E'two\nlines';
		INSERT INTO public.a_big_one (body) SELECT repeat(md5(i::text), 4) FROM generate_series(1, 20) i;
		CREATE INDEX a_big_one_body ON public.a_big_one (body);
		CREATE TABLE public.sessions_workspace (
			tenant_id text NOT NULL, workspace_ref text NOT NULL, root_path text NOT NULL, backup boolean,
			CONSTRAINT sessions_workspace_pk PRIMARY KEY (tenant_id, workspace_ref));
		INSERT INTO public.sessions_workspace VALUES
			('t', 'wsp_a', '/srv/reports', NULL),
			('t', 'wsp_b', E'/srv/a tab\tand a \\ in it', false),
			('t', 'wsp_c', '/srv/Reports Ω 2026', true);
		ALTER TABLE public.sessions_workspace ENABLE ROW LEVEL SECURITY;
		CREATE POLICY one_tenant ON public.sessions_workspace USING (tenant_id = 't');
		CREATE TABLE other.sessions_workspace (workspace_ref text, root_path text);
		INSERT INTO other.sessions_workspace VALUES ('not_ours', '/nowhere');
		CREATE VIEW public.z_view AS SELECT workspace_ref FROM public.sessions_workspace;
		CREATE TABLE public.z_child (id bigint REFERENCES public.a_big_one (id), at timestamptz DEFAULT now());
		SELECT lo_from_bytea(0, 'a large object');
	SQL
	dump=("$bin/pg_dump" "${run[@]}" -d estate --format=custom)
	"${dump[@]}" --file "pg$version.bin"
	"$bin/pg_restore" --list "pg$version.bin" >"pg$version.golden.txt"
	if [ "$version" = 16 ]; then "${dump[@]}" >pg16-stdout.bin; fi
	if [ "$version" = 18 ]; then
		"${dump[@]}" --statistics >pg18-stdout.bin
		"${dump[@]}" | cat >pg18-pipe.bin
		"${dump[@]}" --compress=none --file pg18-none.bin
		"${dump[@]}" --compress=zstd --file pg18-zstd.bin
		"${dump[@]}" --compress=lz4 --file pg18-lz4.bin
	fi
	"$bin/pg_ctl" -D "$work/data" -m immediate stop >"$work/stop.log"
	bin=
	rm -rf "$work/data"
done
