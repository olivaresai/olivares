// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// THE POSTGRES RESTORE COULD MODIFY A LIVE ESTATE WITHOUT EXIGING OR SEALING
// ANYTHING, and the reason it was believed not to could only be found by running
// it (from the sol-max contrast of PR #588).
//
// The declaration guard classified a Postgres target as "clean" whenever the data
// dir held no local signing keys — true by design under BYOK/CMEK custody — so it
// never called decl.require and never sealed. That was defended with "a Postgres
// restore into a database that already holds the schema FAILS", which is a claim
// about pg_restore, and pg_restore does not behave that way: it is NOT atomic by
// default and the wrapper asked for neither --exit-on-error nor --single-transaction.
//
// MEASURED against PostgreSQL 16.14 with the shipped argv: rc 1, four errors, and
// the backup's rows INSERTED into both pre-existing tables of the live target.
// Exiting non-zero makes it LOUD, not non-destructive and not attributable.
//
// These tests run against a real server because that is the only place the
// property lives: no double reproduces pg_restore's partial-effect semantics, and
// a test that mocked the binary would have gone green over the defect.

// pgProbeDSN is the maintenance DSN the Postgres leg provisions its throwaway
// databases from. The variable name is the one the rest of the suite already
// gates on (core/internal/pgtest), so a run that configures Postgres configures
// this leg too; cmd/olivares cannot import that helper (it is core-internal), so
// the gate is repeated here rather than shared.
const pgProbeDSN = "OLIVARES_TEST_POSTGRES_SUPERUSER_DSN"

// pgFixture is a throwaway Postgres database, dropped when the test ends.
type pgFixture struct {
	dsn    string
	name   string
	binDir string
}

// newPGFixture creates an empty database for t and returns a handle that knows
// where the matching client binaries are. It SKIPS when no server is configured
// and FAILS when one is configured but unusable — a Postgres leg must never
// vanish quietly.
func newPGFixture(t *testing.T, label string) *pgFixture {
	t.Helper()
	super := strings.TrimSpace(os.Getenv(pgProbeDSN))
	if super == "" {
		t.Skipf("set %s to run the Postgres leg (throwaway databases are provisioned from it)", pgProbeDSN)
	}
	maint, err := sql.Open("pgx", super)
	if err != nil {
		t.Fatalf("open %s: %v", pgProbeDSN, err)
	}
	defer func() { _ = maint.Close() }()

	ctx := t.Context()
	var major int
	if err := maint.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int / 10000").Scan(&major); err != nil {
		t.Fatalf("probe server version over %s: %v", pgProbeDSN, err)
	}
	binDir := pgClientBinDir(t, major)

	name := fmt.Sprintf("s630_%s_%d", label, time.Now().UnixNano())
	if _, err := maint.ExecContext(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		t.Fatalf("create database %s: %v", name, err)
	}
	t.Cleanup(func() {
		db, err := sql.Open("pgx", super)
		if err != nil {
			return
		}
		defer func() { _ = db.Close() }()
		_, _ = db.Exec(`DROP DATABASE IF EXISTS "` + name + `" WITH (FORCE)`)
	})
	return &pgFixture{dsn: replaceDBName(t, super, name), name: name, binDir: binDir}
}

// pgClientBinDir finds pg_dump/pg_restore of the SAME major as the server. A
// mismatched pg_dump refuses to dump a newer server at all, so a test that just
// took whatever was first on PATH would report a fixture failure as a defect.
func pgClientBinDir(t *testing.T, major int) string {
	t.Helper()
	if dir := strings.TrimSpace(os.Getenv("OLIVARES_TEST_PG_BINDIR")); dir != "" {
		return dir
	}
	candidates := []string{
		filepath.Join("/usr/lib/postgresql", strconv.Itoa(major), "bin"),
		filepath.Join("/usr/pgsql-"+strconv.Itoa(major), "bin"),
	}
	for _, dir := range candidates {
		if pgBinMajor(filepath.Join(dir, "pg_dump")) == major &&
			pgBinMajor(filepath.Join(dir, "pg_restore")) == major {
			return dir
		}
	}
	if pgBinMajor("pg_dump") == major && pgBinMajor("pg_restore") == major {
		return "" // both on PATH and matching
	}
	t.Skipf("no pg_dump/pg_restore of major %d found (set OLIVARES_TEST_PG_BINDIR); "+
		"a mismatched client cannot dump this server, so the leg would measure the fixture, not the code", major)
	return ""
}

// pgBinMajor reports a client binary's major version, or 0 if it cannot be run.
func pgBinMajor(bin string) int {
	out, err := exec.Command(bin, "--version").Output() // #nosec G204 -- test-only version probe of a known client name
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(out))
	if len(fields) < 3 {
		return 0
	}
	major, err := strconv.Atoi(strings.SplitN(fields[2], ".", 2)[0])
	if err != nil {
		return 0
	}
	return major
}

// bin resolves a client binary inside the fixture's matched bin dir.
func (f *pgFixture) bin(name string) string {
	if f.binDir == "" {
		return name
	}
	return filepath.Join(f.binDir, name)
}

// exec runs SQL against the fixture database.
func (f *pgFixture) exec(t *testing.T, stmts string) {
	t.Helper()
	db, err := sql.Open("pgx", f.dsn)
	if err != nil {
		t.Fatalf("open %s: %v", f.name, err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), stmts); err != nil {
		t.Fatalf("exec on %s: %v", f.name, err)
	}
}

// canExec runs SQL that MAY be unavailable on this server (an extension the build
// does not carry), reporting whether it worked instead of failing the test. It
// exists so a cell that needs postgres_fdw can SKIP with a reason rather than
// report the server's packaging as a defect in the code.
func (f *pgFixture) canExec(t *testing.T, stmts string) bool {
	t.Helper()
	db, err := sql.Open("pgx", f.dsn)
	if err != nil {
		t.Fatalf("open %s: %v", f.name, err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), stmts); err != nil {
		t.Logf("optional DDL unavailable on this server: %v", err)
		return false
	}
	return true
}

// count runs a scalar count query against the fixture database.
func (f *pgFixture) count(t *testing.T, query string) int {
	t.Helper()
	db, err := sql.Open("pgx", f.dsn)
	if err != nil {
		t.Fatalf("open %s: %v", f.name, err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatalf("count on %s: %v", f.name, err)
	}
	return n
}

// replaceDBName rewrites the database component of a libpq URL.
func replaceDBName(t *testing.T, dsn, name string) string {
	t.Helper()
	cut := strings.LastIndex(dsn, "/")
	if cut < 0 {
		t.Fatalf("%s is not a libpq URL: %q", pgProbeDSN, dsn)
	}
	rest := dsn[cut+1:]
	query := ""
	if q := strings.Index(rest, "?"); q >= 0 {
		query = rest[q:]
	}
	return dsn[:cut+1] + name + query
}

// estateDump builds a custom-format dump of a small two-table estate and returns
// its path, plus the fixture the dump was taken from.
func estateDump(t *testing.T) string {
	t.Helper()
	src := newPGFixture(t, "src")
	src.exec(t, `
CREATE TABLE orgs (id text PRIMARY KEY, name text NOT NULL);
CREATE TABLE audit_events (id text PRIMARY KEY, tenant text NOT NULL, seq bigint NOT NULL, action text);
INSERT INTO orgs VALUES ('org-backup-1','from the BACKUP'),('org-backup-2','from the BACKUP');
INSERT INTO audit_events VALUES ('ev-b1','t1',1,'backup.event'),('ev-b2','t1',2,'backup.event');`)

	dump := filepath.Join(t.TempDir(), "dump.pgcustom")
	cmd := exec.Command(src.bin("pg_dump"), // #nosec G204 -- test-only, both operands are fixture-owned
		"--format=custom", "--no-owner", "--no-privileges", "--file", dump, "--dbname", src.dsn)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_dump: %v\n%s", err, out)
	}
	return dump
}

// TestPgRestoreIntoALiveDatabaseLeavesItUNCHANGEDWhenItFails is the measured
// defect. The target already holds the dump's schema plus a row created AFTER the
// backup — the live estate. pg_restore must fail (the objects collide) and it must
// leave NOTHING behind: no backup row, and the live row intact.
//
// Before --single-transaction this test fails on the row counts, not on the error:
// the command returned an error AND had already inserted the backup's rows.
//
// THE FIXTURE IS SHAPED TO DISCRIMINATE, and the first version was not. It gave the
// live target BOTH of the dump's tables, so the very first CREATE TABLE conflicted
// and the run stopped there — which proves --exit-on-error and says nothing about
// the transaction. An external contrast pointed that out: the semantic mutant
// (--single-transaction replaced by --exit-on-error) survived while the literal
// mutant died.
//
// So the live target holds ONLY `orgs`. pg_restore walks the TOC with audit_events
// FIRST (measured: entry 216 before 215), so audit_events is created with no
// conflict and `orgs` conflicts after it. With --exit-on-error alone the run exits
// 1 and LEAVES audit_events behind — measured on PostgreSQL 16.14. With
// --single-transaction it is rolled back, which is what the absent-table assertion
// below is for.
func TestPgRestoreIntoALiveDatabaseLeavesItUNCHANGEDWhenItFails(t *testing.T) {
	dump := estateDump(t)
	live := newPGFixture(t, "live")
	live.exec(t, `
CREATE TABLE orgs (id text PRIMARY KEY, name text NOT NULL);
INSERT INTO orgs VALUES ('org-live-9','LIVE, created AFTER the backup');`)

	err := runPgRestore(context.Background(), live.bin("pg_restore"), live.dsn, dump)
	if err == nil {
		t.Fatal("pg_restore over a live estate reported success")
	}

	// The discriminator: a table the dump creates BEFORE it hits the conflict. Only
	// a rollback removes it; stopping at the first error does not.
	if n := live.count(t, `SELECT count(*) FROM pg_catalog.pg_class c
	  JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	  WHERE n.nspname = 'public' AND c.relname = 'audit_events'`); n != 0 {
		t.Fatal("NOT TRANSACTIONAL: a table the dump created before the conflict survived the failure — " +
			"this is --exit-on-error behavior, not a rolled-back single transaction")
	}
	if n := live.count(t, `SELECT count(*) FROM orgs WHERE id LIKE 'org-backup-%'`); n != 0 {
		t.Fatalf("PARTIAL RESTORE: %d row(s) from the BACKUP landed in the live estate although the command failed", n)
	}
	if n := live.count(t, `SELECT count(*) FROM orgs WHERE id = 'org-live-9'`); n != 1 {
		t.Fatalf("the live row was disturbed by a failed restore: got %d, want 1", n)
	}
}

// TestPgRestoreStillRestoresIntoAnEmptyTarget is the other half of the atomicity
// decision: making a failed restore leave nothing must not make a GOOD restore
// leave nothing either. This is the documented Postgres path (an empty target).
func TestPgRestoreStillRestoresIntoAnEmptyTarget(t *testing.T) {
	dump := estateDump(t)
	fresh := newPGFixture(t, "fresh")

	if err := runPgRestore(context.Background(), fresh.bin("pg_restore"), fresh.dsn, dump); err != nil {
		t.Fatalf("restore into an EMPTY target failed: %v", err)
	}
	if n := fresh.count(t, `SELECT count(*) FROM orgs`); n != 2 {
		t.Fatalf("orgs restored = %d, want 2", n)
	}
	if n := fresh.count(t, `SELECT count(*) FROM audit_events`); n != 2 {
		t.Fatalf("audit_events restored = %d, want 2", n)
	}
}

// TestDRRestoreOverALivePostgresRefusesWithoutADeclaration is the classifier
// defect. The declaration was decided from the FILESYSTEM alone, so a Postgres
// estate whose keys are externally custodied (BYOK/CMEK — an empty data dir by
// design) read as "clean target" and the command asked for nothing.
//
// The refusal must land BEFORE the bundle is opened, so the bundle here is
// deliberately not a valid one: if the command gets far enough to complain about
// the bundle, the guard did not fire.
func TestDRRestoreOverALivePostgresRefusesWithoutADeclaration(t *testing.T) {
	live := newPGFixture(t, "guard")
	live.exec(t, `CREATE TABLE orgs (id text PRIMARY KEY, name text NOT NULL);
INSERT INTO orgs VALUES ('org-live-9','LIVE');`)

	emptyDataDir := t.TempDir() // externally custodied keys: nothing on disk
	bundle := filepath.Join(t.TempDir(), "not-a-bundle.drbundle")
	if err := os.WriteFile(bundle, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := runDR(t, "restore", "--engine", "postgres", "--dsn", live.dsn,
		"--data-dir", emptyDataDir, "--in", bundle)
	if err == nil {
		t.Fatalf("a Postgres restore over a LIVE database was accepted with no declaration:\n%s", out)
	}
	if !strings.Contains(err.Error(), "--operator") || !strings.Contains(err.Error(), "--reason") {
		t.Fatalf("the refusal must name both missing flags, got: %v", err)
	}
}

// TestDRRestoreIntoAnEmptyPostgresNeedsNoDeclaration keeps the guard from
// becoming "always require": a restore into an EMPTY database destroys nothing,
// and the documented Postgres path must stay usable without the flags. The
// command still fails — that is the point: it got PAST the declaration guard.
//
// WHAT IT FAILS ON NOW DEPENDS ON THE FIXTURE, and that is worth stating because
// this cell's DSN is the suite's superuser one. Since the authority pre-flight
// exists (dr_preflight.go), a superuser --dsn is refused there — before the
// bundle is even opened — which is the whole point of that control. So the arms
// are split: the superuser arm proves the declaration guard let it through and
// the AUTHORITY refused it, and the least-privilege arm (a real provisioned app
// role) proves the documented path really does reach the bundle with no
// declaration demanded. Asserting only "an error happened" would have let this
// cell go quietly vacuous.
func TestDRRestoreIntoAnEmptyPostgresNeedsNoDeclaration(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "not-a-bundle.drbundle")
	if err := os.WriteFile(bundle, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("superuser fixture DSN: past the declaration, refused on authority", func(t *testing.T) {
		fresh := newPGFixture(t, "clean")
		_, err := runDR(t, "restore", "--engine", "postgres", "--dsn", fresh.dsn,
			"--data-dir", t.TempDir(), "--in", bundle)
		if err == nil {
			t.Fatal("an invalid bundle was accepted")
		}
		if strings.Contains(err.Error(), "--operator") {
			t.Fatalf("an EMPTY Postgres target demanded a declaration it does not need: %v", err)
		}
		if !strings.Contains(err.Error(), "SUPERUSER") {
			t.Fatalf("a superuser --dsn must be refused on authority before the bundle is opened, got: %v", err)
		}
	})

	t.Run("least-privilege app role: reaches the bundle with no declaration", func(t *testing.T) {
		fresh := newPGSplitFixture(t, "cleanlp", false)
		_, err := runDR(t, "restore", "--engine", "postgres", "--dsn", fresh.appDSN,
			"--data-dir", t.TempDir(), "--in", bundle)
		if err == nil {
			t.Fatal("an invalid bundle was accepted")
		}
		if strings.Contains(err.Error(), "--operator") {
			t.Fatalf("an EMPTY Postgres target demanded a declaration it does not need: %v", err)
		}
		if strings.Contains(err.Error(), "pre-flight refused") {
			t.Fatalf("a correctly provisioned single-role target was refused by the pre-flight: %v", err)
		}
	})
}

// TestDRRestoreOverAPostgresHoldingSTATEThatIsNotATableStillRefuses is the
// external contrast's B-02, and it is the same defect class as the one this whole
// pass exists for, one level down: the FIRST version of the occupancy probe listed
// five relkinds it thought were "state" (r,p,m,v,S) and therefore answered CLEAN
// over everything else. Measured by the contrast on PostgreSQL 16.14, a database
// holding a schema, a function, an extension, a FOREIGN TABLE and a large object
// counted zero.
//
// A foreign table is the sharpest of those — `relkind='f'`, a real table to every
// query that touches it, whose data lives elsewhere — but the shape of the mistake
// is what matters: an ENUMERATION of what counts as state, written by someone
// thinking about the estate's own tables, silently defines everything it forgot as
// emptiness. The cells here are the ones that are cheap to build without an
// extension, so they run everywhere the rest of this leg runs.
func TestDRRestoreOverAPostgresHoldingSTATEThatIsNotATableStillRefuses(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "not-a-bundle.drbundle")
	if err := os.WriteFile(bundle, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, ddl string
	}{
		{"a schema of its own", `CREATE SCHEMA tenant_data;`},
		{"a function and nothing else", `CREATE FUNCTION s630_f() RETURNS int LANGUAGE sql AS 'SELECT 1';`},
		{"a sequence and nothing else", `CREATE SEQUENCE s630_seq;`},
		{"a view over nothing", `CREATE VIEW s630_v AS SELECT 1 AS one;`},
		// THE CELL THE MUTATION BATTERY DEMANDED. The four above all survive a mutant
		// that puts the old relkind enumeration back — 'S' and 'v' were on that list,
		// and a schema and a function are caught by other terms — so without this one
		// the fix for the contrast's actual finding was untested and the mutant lived.
		// A foreign table is relkind 'f', which the enumeration did not list.
		{"a FOREIGN TABLE — relkind 'f', the one the enumeration forgot", `
CREATE EXTENSION IF NOT EXISTS postgres_fdw;
CREATE SERVER s630_srv FOREIGN DATA WRAPPER postgres_fdw OPTIONS (host 'localhost');
CREATE FOREIGN TABLE s630_ft (id int) SERVER s630_srv OPTIONS (table_name 'elsewhere');`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := newPGFixture(t, "state")
			if strings.Contains(tc.ddl, "postgres_fdw") && !target.canExec(t, tc.ddl) {
				t.Skip("postgres_fdw is not installable on this server; the relkind 'f' cell cannot run here")
			}
			if !strings.Contains(tc.ddl, "postgres_fdw") {
				target.exec(t, tc.ddl)
			}
			_, err := runDR(t, "restore", "--engine", "postgres", "--dsn", target.dsn,
				"--data-dir", t.TempDir(), "--in", bundle)
			if err == nil {
				t.Fatal("an invalid bundle was accepted")
			}
			if !strings.Contains(err.Error(), "--operator") {
				t.Fatalf("a target holding %s was classified as EMPTY: %v", tc.name, err)
			}
		})
	}
}

// TestDRRestoreOverAnUnREADABLEPostgresRefusesWithoutADeclaration is the
// fail-closed half. "I could not look" is not "it is clean": a target the command
// cannot reach may well hold an estate, and the classifier that decided from the
// filesystem answered "clean" for every one of them.
func TestDRRestoreOverAnUnREADABLEPostgresRefusesWithoutADeclaration(t *testing.T) {
	if strings.TrimSpace(os.Getenv(pgProbeDSN)) == "" {
		t.Skipf("set %s to run the Postgres leg", pgProbeDSN)
	}
	bundle := filepath.Join(t.TempDir(), "not-a-bundle.drbundle")
	if err := os.WriteFile(bundle, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A DSN that resolves to nothing: the port is closed on purpose.
	dead := "postgres://olivares:olivares@127.0.0.1:1/olivares?sslmode=disable&connect_timeout=2"

	_, err := runDR(t, "restore", "--engine", "postgres", "--dsn", dead,
		"--data-dir", t.TempDir(), "--in", bundle)
	if err == nil {
		t.Fatal("a restore against an unreachable Postgres target was accepted")
	}
	if !strings.Contains(err.Error(), "--operator") {
		t.Fatalf("an UNREADABLE target must fail closed and demand the declaration, got: %v", err)
	}
}

// resolveFallbackPsql locates a real psql binary for real-server fallback tests:
// OLIVARES_TEST_PG_FALLBACK_BINDIR (for example PostgreSQL 17 clients against a 16 server)
// when set, otherwise the fixture's matched psql binary.
func resolveFallbackPsql(t *testing.T, f *pgFixture) string {
	t.Helper()
	if dir := strings.TrimSpace(os.Getenv("OLIVARES_TEST_PG_FALLBACK_BINDIR")); dir != "" {
		candidate := filepath.Join(dir, "psql")
		if _, err := os.Stat(candidate); err != nil {
			t.Fatalf("OLIVARES_TEST_PG_FALLBACK_BINDIR psql missing at %s: %v", candidate, err)
		}
		return candidate
	}
	resolved, err := exec.LookPath(f.bin("psql"))
	if err != nil {
		t.Fatalf("resolve real psql (%s): %v", f.bin("psql"), err)
	}
	return resolved
}

// TestPgRestoreFallbackRollsBackWhenPgRestoreFailsMidStream pins the transactional
// contract of the filtered psql fallback against a real PostgreSQL server and a real
// psql binary. When pg_restore --file=- streams valid DDL/DML and then exits non-zero,
// runPgRestoreInto must terminate psql BEFORE stdin reaches EOF so psql never commits
// under --single-transaction and the operator error ("NONE of the backup's objects or
// rows were written and nothing was dropped") remains true.
func TestPgRestoreFallbackRollsBackWhenPgRestoreFailsMidStream(t *testing.T) {
	t.Run("empty_target", func(t *testing.T) {
		target := newPGFixture(t, "fallback_midfail")
		realPsql := resolveFallbackPsql(t, target)

		dir := t.TempDir()
		if err := os.Symlink(realPsql, filepath.Join(dir, "psql")); err != nil {
			t.Fatalf("symlink real psql: %v", err)
		}
		standIn := filepath.Join(dir, "pg_restore")
		script := `#!/bin/sh
if [ "$1" = --list ]; then
  printf '215; 1259 16390 TABLE public partial_midfail olivares_owner\n'
  exit 0
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    printf 'SET statement_timeout = 0;\nSET transaction_timeout = 0;\nCREATE TABLE public.partial_midfail (id text PRIMARY KEY);\nINSERT INTO public.partial_midfail VALUES (\047from-aborted-stream\047);\n'
    printf 'pg_restore: error: could not read from input file: end of file\n' >&2
    exit 1
  fi
done
printf 'pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter "transaction_timeout"\nCommand was: SET transaction_timeout = 0;\n' >&2
exit 1
`
		if err := os.WriteFile(standIn, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}

		err := runPgRestoreInto(context.Background(), standIn, target.dsn, "corrupt.pgcustom", false)
		if err == nil {
			t.Fatal("mid-stream pg_restore failure reported success")
		}
		for _, want := range []string{
			"SINGLE TRANSACTION",
			"NONE of the backup's objects or rows were written and nothing was dropped",
			"could not read from input file: end of file",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error missing %q: %v", want, err)
			}
		}
		if n := target.count(t, `SELECT count(*) FROM pg_catalog.pg_class c
		  JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		  WHERE n.nspname = 'public' AND c.relname = 'partial_midfail'`); n != 0 {
			t.Fatalf("PARTIAL COMMIT: public.partial_midfail survived mid-stream pg_restore failure (count=%d)", n)
		}
	})

	t.Run("replace_live_target", func(t *testing.T) {
		live := newPGFixture(t, "fallback_midfail_replace")
		live.exec(t, `
CREATE TABLE public.live_keep (id text PRIMARY KEY);
INSERT INTO public.live_keep VALUES ('keep-me');`)
		realPsql := resolveFallbackPsql(t, live)

		dir := t.TempDir()
		if err := os.Symlink(realPsql, filepath.Join(dir, "psql")); err != nil {
			t.Fatalf("symlink real psql: %v", err)
		}
		standIn := filepath.Join(dir, "pg_restore")
		script := `#!/bin/sh
if [ "$1" = --list ]; then
  printf '215; 1259 16390 TABLE public partial_midfail olivares_owner\n'
  exit 0
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    printf 'SET statement_timeout = 0;\nSET transaction_timeout = 0;\nDROP TABLE IF EXISTS public.live_keep;\nCREATE TABLE public.partial_midfail (id text PRIMARY KEY);\n'
    printf 'pg_restore: error: could not read from input file: end of file\n' >&2
    exit 1
  fi
done
printf 'pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter "transaction_timeout"\nCommand was: SET transaction_timeout = 0;\n' >&2
exit 1
`
		if err := os.WriteFile(standIn, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}

		err := runPgRestoreInto(context.Background(), standIn, live.dsn, "corrupt.pgcustom", true)
		if err == nil {
			t.Fatal("mid-stream pg_restore failure with replace=true reported success")
		}
		if n := live.count(t, `SELECT count(*) FROM public.live_keep WHERE id = 'keep-me'`); n != 1 {
			t.Fatalf("LIVE DATA DROPPED: public.live_keep row count = %d, want 1", n)
		}
		if n := live.count(t, `SELECT count(*) FROM pg_catalog.pg_class c
		  JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		  WHERE n.nspname = 'public' AND c.relname = 'partial_midfail'`); n != 0 {
			t.Fatalf("PARTIAL COMMIT: public.partial_midfail survived failed replace restore (count=%d)", n)
		}
	})

	t.Run("large_object_post_data_error", func(t *testing.T) {
		// Regression guard for archives containing large objects: pg_restore --file=-
		// WITHOUT --single-transaction wraps large objects in inner BEGIN;/COMMIT;,
		// which committed pre-data + rows + large object before a post-data error
		// failed and falsely reported NONE written.
		src := newPGFixture(t, "fallback_lo_post_src")
		src.exec(t, `
CREATE TABLE public.lo_items (id int PRIMARY KEY, v text NOT NULL);
INSERT INTO public.lo_items SELECT g, 'row-' || g FROM generate_series(1, 100) g;
CREATE INDEX lo_items_v_idx ON public.lo_items (v);
SELECT lo_from_bytea(424242, '\xdeadbeef');
CREATE FUNCTION public.lo_evt_noop() RETURNS event_trigger LANGUAGE plpgsql AS $$BEGIN END$$;
CREATE EVENT TRIGGER lo_evt_ddl ON ddl_command_end EXECUTE FUNCTION public.lo_evt_noop();`)

		dump := filepath.Join(t.TempDir(), "lo-post-fail.pgcustom")
		dumpCmd := exec.Command(src.bin("pg_dump"), // #nosec G204 -- test-only fixture binaries
			"--format=custom", "--no-owner", "--no-privileges", "--file", dump, "--dbname", src.dsn)
		if out, err := dumpCmd.CombinedOutput(); err != nil {
			t.Fatalf("pg_dump: %v\n%s", err, out)
		}

		restoreBin := resolveFallbackPgRestore(t, src)

		// Provision a non-superuser role owning a clean target database so table,
		// rows, and large object succeed while the post-data CREATE EVENT TRIGGER
		// fails with permission denied.
		super := strings.TrimSpace(os.Getenv(pgProbeDSN))
		maint, err := sql.Open("pgx", super)
		if err != nil {
			t.Fatalf("open superuser DSN: %v", err)
		}
		defer func() { _ = maint.Close() }()

		roleName := fmt.Sprintf("s630_lo_own_%d", time.Now().UnixNano())
		if _, err := maint.ExecContext(t.Context(), `CREATE ROLE "`+roleName+`" LOGIN PASSWORD 'lo_test_pw' NOSUPERUSER NOCREATEDB NOCREATEROLE`); err != nil {
			t.Fatalf("create role %s: %v", roleName, err)
		}
		t.Cleanup(func() {
			db, err := sql.Open("pgx", super)
			if err != nil {
				return
			}
			defer func() { _ = db.Close() }()
			_, _ = db.Exec(`DROP ROLE IF EXISTS "` + roleName + `"`)
		})

		target := newPGFixture(t, "fallback_lo_post_dst")
		if _, err := maint.ExecContext(t.Context(), `ALTER DATABASE "`+target.name+`" OWNER TO "`+roleName+`"`); err != nil {
			t.Fatalf("alter target database owner: %v", err)
		}
		target.exec(t, `GRANT USAGE, CREATE ON SCHEMA public TO "`+roleName+`"`)

		u, err := url.Parse(target.dsn)
		if err != nil {
			t.Fatalf("parse target DSN: %v", err)
		}
		u.User = url.UserPassword(roleName, "lo_test_pw")
		nonSuperDSN := u.String()

		err = runPgRestoreInto(context.Background(), restoreBin, nonSuperDSN, dump, false)
		if err == nil {
			t.Fatal("large-object restore with failing post-data event trigger reported success")
		}
		if !strings.Contains(err.Error(), "NONE of the backup's objects or rows were written and nothing was dropped") {
			t.Errorf("error missing single-transaction rollback claim: %v", err)
		}
		if strings.Contains(err.Error(), "there is no transaction in progress") {
			t.Errorf("inner large-object COMMIT closed the transaction prematurely: %v", err)
		}
		if n := target.count(t, `SELECT count(*) FROM pg_catalog.pg_class c
		  JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		  WHERE n.nspname = 'public' AND c.relname = 'lo_items'`); n != 0 {
			t.Fatalf("PARTIAL COMMIT: public.lo_items survived post-data failure (count=%d)", n)
		}
		if n := target.count(t, `SELECT count(*) FROM pg_catalog.pg_largeobject_metadata WHERE oid = 424242`); n != 0 {
			t.Fatalf("PARTIAL COMMIT: large object 424242 survived post-data failure (count=%d)", n)
		}
	})

	t.Run("large_object_pg_restore_fails_at_end", func(t *testing.T) {
		// Even if pg_restore streams the entire archive (tables + large object +
		// trailing COMMIT;) and then exits 1 after a delay, the held trailing COMMIT;
		// must never reach psql and PostgreSQL must roll back everything.
		src := newPGFixture(t, "fallback_lo_end_src")
		src.exec(t, `
CREATE TABLE public.lo_items (id int PRIMARY KEY, v text NOT NULL);
INSERT INTO public.lo_items SELECT g, 'row-' || g FROM generate_series(1, 100) g;
SELECT lo_from_bytea(424242, '\xdeadbeef');`)

		dump := filepath.Join(t.TempDir(), "lo-end-fail.pgcustom")
		dumpCmd := exec.Command(src.bin("pg_dump"), // #nosec G204 -- test-only fixture binaries
			"--format=custom", "--no-owner", "--no-privileges", "--file", dump, "--dbname", src.dsn)
		if out, err := dumpCmd.CombinedOutput(); err != nil {
			t.Fatalf("pg_dump: %v\n%s", err, out)
		}

		realRestore := ""
		if fallbackDir := strings.TrimSpace(os.Getenv("OLIVARES_TEST_PG_FALLBACK_BINDIR")); fallbackDir != "" {
			realRestore = filepath.Join(fallbackDir, "pg_restore")
		} else {
			var err error
			realRestore, err = exec.LookPath(src.bin("pg_restore"))
			if err != nil {
				t.Fatalf("resolve real pg_restore: %v", err)
			}
		}
		realPsql := resolveFallbackPsql(t, src)
		wrapDir := t.TempDir()
		if err := os.Symlink(realPsql, filepath.Join(wrapDir, "psql")); err != nil {
			t.Fatalf("symlink real psql: %v", err)
		}
		wrapBin := filepath.Join(wrapDir, "pg_restore")
		var wrapScript string
		if strings.TrimSpace(os.Getenv("OLIVARES_TEST_PG_FALLBACK_BINDIR")) != "" {
			wrapScript = fmt.Sprintf(`#!/bin/sh
if [ "$1" = --list ]; then
  exec %q "$@"
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    %q "$@"
    sleep 0.2
    printf 'pg_restore: error: could not read from input file: end of file\n' >&2
    exit 1
  fi
done
exec %q "$@"
`, realRestore, realRestore, realRestore)
		} else {
			wrapScript = fmt.Sprintf(`#!/bin/sh
if [ "$1" = --list ]; then
  exec %q "$@"
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    %q "$@" | awk '
      !injected && /^SET statement_timeout = 0;/ { print; print "SET transaction_timeout = 0;"; injected=1; next }
      { print }
    '
    sleep 0.2
    printf 'pg_restore: error: could not read from input file: end of file\n' >&2
    exit 1
  fi
done
printf 'pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter "transaction_timeout"\nCommand was: SET transaction_timeout = 0;\n' >&2
exit 1
`, realRestore, realRestore)
		}
		if err := os.WriteFile(wrapBin, []byte(wrapScript), 0o700); err != nil {
			t.Fatal(err)
		}

		emptyDst := newPGFixture(t, "fallback_lo_end_empty")
		err := runPgRestoreInto(context.Background(), wrapBin, emptyDst.dsn, dump, false)
		if err == nil {
			t.Fatal("pg_restore failing after full large-object script reported success (empty target)")
		}
		if !strings.Contains(err.Error(), "NONE of the backup's objects or rows were written") || !strings.Contains(err.Error(), "could not read from input file: end of file") {
			t.Errorf("unexpected error on empty target: %v", err)
		}
		if n := emptyDst.count(t, `SELECT count(*) FROM pg_catalog.pg_class c
		  JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		  WHERE n.nspname = 'public' AND c.relname = 'lo_items'`); n != 0 {
			t.Fatalf("PARTIAL COMMIT (empty): public.lo_items survived (count=%d)", n)
		}
		if n := emptyDst.count(t, `SELECT count(*) FROM pg_catalog.pg_largeobject_metadata WHERE oid = 424242`); n != 0 {
			t.Fatalf("PARTIAL COMMIT (empty): large object 424242 survived (count=%d)", n)
		}

		liveDst := newPGFixture(t, "fallback_lo_end_live")
		liveDst.exec(t, `
CREATE TABLE public.lo_items (id int PRIMARY KEY, v text NOT NULL);
INSERT INTO public.lo_items VALUES (1, 'live-only');`)
		err = runPgRestoreInto(context.Background(), wrapBin, liveDst.dsn, dump, true)
		if err == nil {
			t.Fatal("pg_restore failing after full large-object script reported success (replace target)")
		}
		if n := liveDst.count(t, `SELECT count(*) FROM public.lo_items WHERE id = 1 AND v = 'live-only'`); n != 1 {
			t.Fatalf("LIVE DATA LOST (replace): want 1 live-only row, got %d", n)
		}
		if n := liveDst.count(t, `SELECT count(*) FROM public.lo_items`); n != 1 {
			t.Fatalf("PARTIAL COMMIT (replace): want 1 row total, got %d", n)
		}
		if n := liveDst.count(t, `SELECT count(*) FROM pg_catalog.pg_largeobject_metadata WHERE oid = 424242`); n != 0 {
			t.Fatalf("PARTIAL COMMIT (replace): large object 424242 survived (count=%d)", n)
		}
	})
}

// resolveFallbackPgRestore returns the unmodified PG 17+ pg_restore when
// OLIVARES_TEST_PG_FALLBACK_BINDIR is set, or a thin shim over the fixture's
// matched pg_restore that triggers the transaction_timeout fallback on the direct
// attempt and delegates --list and --file=- to the real binary.
func resolveFallbackPgRestore(t *testing.T, f *pgFixture) string {
	t.Helper()
	if fallbackDir := strings.TrimSpace(os.Getenv("OLIVARES_TEST_PG_FALLBACK_BINDIR")); fallbackDir != "" {
		restoreBin := filepath.Join(fallbackDir, "pg_restore")
		if _, err := os.Stat(restoreBin); err != nil {
			t.Fatalf("OLIVARES_TEST_PG_FALLBACK_BINDIR pg_restore missing at %s: %v", restoreBin, err)
		}
		return restoreBin
	}
	realRestore, err := exec.LookPath(f.bin("pg_restore"))
	if err != nil {
		t.Fatalf("resolve real pg_restore: %v", err)
	}
	realPsql := resolveFallbackPsql(t, f)
	shimDir := t.TempDir()
	if err := os.Symlink(realPsql, filepath.Join(shimDir, "psql")); err != nil {
		t.Fatalf("symlink real psql: %v", err)
	}
	restoreBin := filepath.Join(shimDir, "pg_restore")
	shim := fmt.Sprintf(`#!/bin/sh
if [ "$1" = --list ]; then
  exec %q "$@"
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    %q "$@" | awk '
      !injected && /^SET statement_timeout = 0;/ { print; print "SET transaction_timeout = 0;"; injected=1; next }
      { print }
    '
    exit $?
  fi
done
printf 'pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter "transaction_timeout"\nCommand was: SET transaction_timeout = 0;\n' >&2
exit 1
`, realRestore, realRestore)
	if err := os.WriteFile(restoreBin, []byte(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	return restoreBin
}

// TestPgRestoreFallbackPreservesTransactionTimeoutInObjectsAndData proves against a real
// PostgreSQL server and real psql that preamble-only transaction_timeout filtering strips
// only the leading session directive while preserving the literal line
// "SET transaction_timeout = 0;" inside a PL/pgSQL function body, a COMMENT literal, and
// a COPY data row of a table whose quoted identifier contains a newline.
//
// When OLIVARES_TEST_PG_FALLBACK_BINDIR points to a PostgreSQL 17+ client directory against
// a PostgreSQL 16 server, it drives the unmodified pg_restore and psql binaries directly.
func TestPgRestoreFallbackPreservesTransactionTimeoutInObjectsAndData(t *testing.T) {
	src := newPGFixture(t, "fallback_body_src")
	src.exec(t, "CREATE FUNCTION public.keep_timeout_line() RETURNS text LANGUAGE plpgsql AS $$\n"+
		"BEGIN\n"+
		"  RETURN 'header\nSET transaction_timeout = 0;\nfooter';\n"+
		"END;\n"+
		"$$;\n"+
		"CREATE TABLE public.noted (id int PRIMARY KEY);\n"+
		"COMMENT ON TABLE public.noted IS 'before\nSET transaction_timeout = 0;\nafter';\n"+
		"CREATE TABLE public.\"we\nird\" (body text NOT NULL);\n"+
		"INSERT INTO public.\"we\nird\" (body) VALUES ('plain'), ('SET transaction_timeout = 0;'), ('COMMIT;');\n"+
		"SELECT lo_from_bytea(424243, convert_to(E'before\\nSET transaction_timeout = 0;\\nafter', 'UTF8'));")

	dump := filepath.Join(t.TempDir(), "body-literals.pgcustom")
	dumpCmd := exec.Command(src.bin("pg_dump"), // #nosec G204 -- test-only fixture binaries
		"--format=custom", "--no-owner", "--no-privileges", "--file", dump, "--dbname", src.dsn)
	if out, err := dumpCmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_dump: %v\n%s", err, out)
	}

	restoreBin := resolveFallbackPgRestore(t, src)

	target := newPGFixture(t, "fallback_body_dst")
	verifyRestored := func(phase string) {
		t.Helper()
		db, err := sql.Open("pgx", target.dsn)
		if err != nil {
			t.Fatalf("%s: open target: %v", phase, err)
		}
		defer func() { _ = db.Close() }()

		var fnDef string
		if err := db.QueryRowContext(t.Context(), `SELECT pg_get_functiondef('public.keep_timeout_line()'::regprocedure)`).Scan(&fnDef); err != nil {
			t.Fatalf("%s: read function definition: %v", phase, err)
		}
		if !strings.Contains(fnDef, "\nSET transaction_timeout = 0;\n") {
			t.Errorf("%s: function body lost SET transaction_timeout line:\n%s", phase, fnDef)
		}

		var comment string
		if err := db.QueryRowContext(t.Context(), `SELECT obj_description('public.noted'::regclass, 'pg_class')`).Scan(&comment); err != nil {
			t.Fatalf("%s: read table comment: %v", phase, err)
		}
		if comment != "before\nSET transaction_timeout = 0;\nafter" {
			t.Errorf("%s: table comment = %q, want literal with SET transaction_timeout line intact", phase, comment)
		}

		var totalRows, matchingRows, commitRows int
		if err := db.QueryRowContext(t.Context(), "SELECT count(*), count(*) FILTER (WHERE body = 'SET transaction_timeout = 0;'), count(*) FILTER (WHERE body = 'COMMIT;') FROM public.\"we\nird\"").Scan(&totalRows, &matchingRows, &commitRows); err != nil {
			t.Fatalf("%s: query quoted newline table: %v", phase, err)
		}
		if totalRows != 3 || matchingRows != 1 || commitRows != 1 {
			t.Errorf("%s: quoted newline table rows = (%d total, %d timeout, %d commit), want (3, 1, 1)", phase, totalRows, matchingRows, commitRows)
		}

		var loText string
		if err := db.QueryRowContext(t.Context(), `SELECT convert_from(lo_get(424243), 'UTF8')`).Scan(&loText); err != nil {
			t.Fatalf("%s: read large object 424243: %v", phase, err)
		}
		if loText != "before\nSET transaction_timeout = 0;\nafter" {
			t.Errorf("%s: large object 424243 = %q, want literal intact", phase, loText)
		}
	}

	if err := runPgRestoreInto(context.Background(), restoreBin, target.dsn, dump, false); err != nil {
		t.Fatalf("fallback restore into empty target failed: %v", err)
	}
	verifyRestored("empty_target")

	if err := runPgRestoreInto(context.Background(), restoreBin, target.dsn, dump, true); err != nil {
		t.Fatalf("fallback restore with replace=true failed: %v", err)
	}
	verifyRestored("replace_target")
}
