// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// These cells need no server: they pin the argument list pg_restore receives, the
// credentials a scratch role is given, and the safety copy a forced replacement
// takes, which the real-server cells reach only through a whole round trip.

// fakePgRestore writes a stand-in pg_restore that records its argv, prints
// stderrText and fails.
func fakePgRestore(t *testing.T, stderrText string) (bin, argvFile string) {
	t.Helper()
	dir := t.TempDir()
	argvFile = filepath.Join(dir, "argv")
	bin = filepath.Join(dir, "pg_restore")
	body := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argvFile + "'\nprintf '%s\\n' '" + stderrText + "' >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, argvFile
}

func TestRunPgRestoreIntoArgumentsAndLockHint(t *testing.T) {
	const lockMessage = "HINT: You might need to increase max_locks_per_transaction."
	for _, tc := range []struct {
		name     string
		replace  bool
		stderr   string
		want     []string
		deny     []string
		wantHint bool
	}{
		{"an empty target meets the dump as it is", false, "boom", []string{"--single-transaction"}, []string{"--clean", "--if-exists"}, false},
		{"a replacement drops what the dump replaces, in the same transaction", true, "boom", []string{"--single-transaction", "--clean", "--if-exists"}, nil, false},
		{"a replacement that ran out of locks names the setting", true, lockMessage, []string{"--clean"}, nil, true},
		{"the same message on an empty target is not given a replacement's remedy", false, lockMessage, nil, []string{"--clean"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, argvFile := fakePgRestore(t, tc.stderr)
			err := runPgRestoreInto(context.Background(), bin, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", tc.replace)
			if err == nil {
				t.Fatal("a pg_restore that exits 1 was reported as success")
			}
			argv := string(readFileOrFatal(t, argvFile))
			for _, flag := range append([]string{"--no-owner", "--no-privileges"}, tc.want...) {
				if !strings.Contains(argv, flag+"\n") {
					t.Errorf("pg_restore was not given %s:\n%s", flag, argv)
				}
			}
			for _, flag := range tc.deny {
				if strings.Contains(argv, flag+"\n") {
					t.Errorf("pg_restore was given %s:\n%s", flag, argv)
				}
			}
			if got := strings.Contains(err.Error(), "raise max_locks_per_transaction"); got != tc.wantHint {
				t.Errorf("lock hint present = %v, want %v: %v", got, tc.wantHint, err)
			}
			if tc.wantHint {
				// The remedy is complete in the message: the value, the file and the restart.
				for _, step := range []string{"max_locks_per_transaction = 256", "postgresql.conf", "run SHOW config_file as a PostgreSQL superuser on the database server", "restart PostgreSQL", "and run the same restore again"} {
					if !strings.Contains(err.Error(), step) {
						t.Errorf("the lock hint does not give %q: %v", step, err)
					}
				}
			}
			if !strings.Contains(err.Error(), "nothing was dropped") {
				t.Errorf("the failure must say the transaction left everything in place: %v", err)
			}
		})
	}
}

// TestScratchRoleDSNInheritsOnlyTransportParameters is the cell for the override
// hole: libpq and pgx apply URL query parameters AFTER the userinfo and the path,
// so a maintenance DSN carrying user=, password= or dbname= would turn every
// scratch role into the DBA and aim pg_restore at the maintenance database.
func TestScratchRoleDSNInheritsOnlyTransportParameters(t *testing.T) {
	base, err := url.Parse("postgres://dba:dbapw@db.example:5433/postgres?sslmode=require&connect_timeout=5" +
		"&user=dba&password=dbapw&dbname=postgres&service=prod&servicefile=/etc/pg_service.conf&passfile=/root/.pgpass&options=-c%20role%3Ddba")
	if err != nil {
		t.Fatal(err)
	}
	got, err := url.Parse(scratchRoleDSN(base, url.UserPassword("olvdr_own_x", "scratchpw"), "olvdr_x"))
	if err != nil {
		t.Fatal(err)
	}
	if got.User.Username() != "olvdr_own_x" || got.Host != "db.example:5433" || got.Path != "/olvdr_x" {
		t.Fatalf("the scratch DSN must name the scratch role, the server and the scratch database: %s", got.Redacted())
	}
	q := got.Query()
	if q.Get("sslmode") != "require" || q.Get("connect_timeout") != "5" {
		t.Errorf("transport parameters must be inherited: %v", q)
	}
	for _, key := range []string{"user", "password", "dbname", "service", "servicefile", "passfile", "options"} {
		if _, ok := q[key]; ok {
			t.Errorf("the maintenance DSN's %s= must not reach a scratch role: %v", key, q)
		}
	}
}

func TestSafetyDumpPostgresNeedsAnAdminRoleAndLeavesNothingOnFailure(t *testing.T) {
	prev := pgDumpIntoRunner
	t.Cleanup(func() { pgDumpIntoRunner = prev })
	dir := t.TempDir()

	t.Run("no admin role: refused before anything is written", func(t *testing.T) {
		pgDumpIntoRunner = func(context.Context, string, string, *os.File) error {
			t.Fatal("pg_dump ran without an admin role")
			return nil
		}
		_, err := safetyDumpPostgres(context.Background(), drFlags{}, "pg_dump", dir, "20261025-000000")
		if err == nil || !strings.Contains(err.Error(), "--admin-dsn") || !strings.Contains(err.Error(), "nothing was changed") {
			t.Fatalf("the refusal must name --admin-dsn: %v", err)
		}
	})

	t.Run("a copy is a 0600 file named for the restore", func(t *testing.T) {
		pgDumpIntoRunner = func(_ context.Context, _, dsn string, out *os.File) error {
			if dsn != "postgres://admin@h/db" {
				t.Errorf("the safety copy must be dumped through the admin role, got %q", dsn)
			}
			_, err := out.WriteString("dump")
			return err
		}
		out, err := safetyDumpPostgres(context.Background(), drFlags{adminDSN: "postgres://admin@h/db"}, "pg_dump", dir, "20261025-000000")
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(out) != "database.pgcustom.pre-restore-20261025-000000" {
			t.Errorf("unexpected name %s", out)
		}
		if info, err := os.Stat(out); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("the copy must be readable by its owner only: %v %v", info, err)
		}
	})

	t.Run("an existing copy is never overwritten", func(t *testing.T) {
		existing := t.TempDir()
		if err := os.WriteFile(filepath.Join(existing, "database.pgcustom.pre-restore-20261025-000002"), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		pgDumpIntoRunner = func(context.Context, string, string, *os.File) error {
			t.Fatal("pg_dump ran over an existing safety copy")
			return nil
		}
		_, err := safetyDumpPostgres(context.Background(), drFlags{adminDSN: "postgres://admin@h/db"}, "pg_dump", existing, "20261025-000002")
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("an existing safety copy must be refused: %v", err)
		}
	})

	t.Run("the dump is written under a .partial name and the final name appears only on success", func(t *testing.T) {
		seen := t.TempDir()
		pgDumpIntoRunner = func(_ context.Context, _, _ string, out *os.File) error {
			if !strings.HasSuffix(out.Name(), ".partial") {
				t.Errorf("pg_dump must write to a .partial name, got %s", out.Name())
			}
			if _, err := os.Lstat(strings.TrimSuffix(out.Name(), ".partial")); err == nil {
				t.Errorf("the final name exists while pg_dump is still writing")
			}
			if info, err := os.Stat(out.Name()); err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("the file must exist with mode 0600 before pg_dump writes: %v %v", info, err)
			}
			_, err := out.WriteString("dump")
			return err
		}
		out, err := safetyDumpPostgres(context.Background(), drFlags{adminDSN: "postgres://admin@h/db"}, "pg_dump", seen, "20261025-000003")
		if err != nil {
			t.Fatal(err)
		}
		if left, _ := filepath.Glob(filepath.Join(seen, "*.partial")); len(left) != 0 || filepath.Base(out) != "database.pgcustom.pre-restore-20261025-000003" {
			t.Errorf("unexpected files after success: %v %s", left, out)
		}
	})

	t.Run("a failed dump leaves no file and says nothing was changed", func(t *testing.T) {
		failDir := t.TempDir()
		pgDumpIntoRunner = func(_ context.Context, _, _ string, out *os.File) error {
			_, _ = out.WriteString("partial")
			return os.ErrPermission
		}
		_, err := safetyDumpPostgres(context.Background(), drFlags{adminDSN: "postgres://admin@h/db"}, "pg_dump", failDir, "20261025-000001")
		if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
			t.Fatalf("a failed safety copy must stop the replacement: %v", err)
		}
		if left, _ := filepath.Glob(filepath.Join(failDir, "*")); len(left) != 0 {
			t.Errorf("a failed safety copy left files behind: %v", left)
		}
	})
}

func TestCheckScratchBaseRefusesWhatTheScratchRolesWouldNotInherit(t *testing.T) {
	for _, tc := range []struct {
		dsn, wantErr string
	}{
		{"postgres://dba:pw@db.example:5432/postgres?sslmode=require&connect_timeout=5", ""},
		{"postgres://dba:pw@db.example/postgres", ""},
		{"postgres:///postgres?host=/var/run/postgresql", "must name the server in its host part"},
		{"postgres://db.example/postgres?target_session_attrs=read-write", `query parameter "target_session_attrs"`},
		{"postgres://db.example/postgres?channel_binding=require", `query parameter "channel_binding"`},
		{"postgres://db.example/postgres?user=other", `query parameter "user"`},
	} {
		u, err := url.Parse(tc.dsn)
		if err != nil {
			t.Fatal(err)
		}
		err = checkScratchBase(u)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected refusal: %v", tc.dsn, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("%s: want a refusal containing %q, got %v", tc.dsn, tc.wantErr, err)
		}
	}
}

func TestScratchRoleDSNKeepsASpaceInACertificatePath(t *testing.T) {
	base, err := url.Parse("postgres://dba@db.example/postgres?sslrootcert=%2Fetc%2Fmy%20certs%2Fca.pem")
	if err != nil {
		t.Fatal(err)
	}
	dsn := scratchRoleDSN(base, url.UserPassword("r", "p"), "d")
	if !strings.Contains(dsn, "sslrootcert=%2Fetc%2Fmy%20certs%2Fca.pem") || strings.Contains(dsn, "+") {
		t.Fatalf("a space must stay %%20 for libpq's decoder: %s", dsn)
	}
}

// A dump of a split-role estate carries the recording release routine db init installed in
// the source; the target db init prepared holds its own. The restore's list drops exactly
// that routine's entries (the routine, its privileges, its comment), keeps every other
// entry, a routine of another name and comment lines, and is not asked for when the dump
// holds none of them.
func TestTheRestoreLeavesTheRoutinesDBInitInstalledToTheTarget(t *testing.T) {
	const routine = "olivares_release_recording_frames"
	list := strings.Join([]string{
		";",
		"; Archive created at 2026-11-25 20:00:00 UTC",
		";",
		"215; 1259 16390 TABLE public recording_frames olivares_owner",
		"301; 1255 16400 FUNCTION public " + routine + "(text, text, text, text, text) olivares_recording_purge",
		"302; 0 0 ACL public FUNCTION " + routine + "(p_tenant text, p_session text, p_digest text, p_actor text, p_reason text) olivares_recording_purge",
		"303; 0 0 COMMENT public FUNCTION " + routine + "(text, text, text, text, text) olivares_recording_purge",
		"304; 1255 16401 FUNCTION public olivares_frame_guard() olivares_owner",
		"305; 1255 16402 FUNCTION public " + routine + "_shadow(text) olivares_owner",
		"4100; 0 16390 TABLE DATA public recording_frames olivares_owner",
		"",
	}, "\n")
	kept, dropped := dropProvisionedRoutines(list, []string{routine})
	if dropped != 3 {
		t.Fatalf("dropped %d entries, want the routine, its ACL and its comment:\n%s", dropped, kept)
	}
	if strings.Contains(kept, " "+routine+"(") {
		t.Errorf("the list still restores the routine db init installs:\n%s", kept)
	}
	for _, want := range []string{"; Archive created", "TABLE public recording_frames", "FUNCTION public olivares_frame_guard()", routine + "_shadow(text)", "TABLE DATA public recording_frames"} {
		if !strings.Contains(kept, want) {
			t.Errorf("the list lost %q:\n%s", want, kept)
		}
	}

	// The list pg_restore is handed is the one without the routine; a dump without it is
	// restored with no list at all.
	for _, tc := range []struct {
		name, listed string
		useList      bool
	}{
		{"a dump that carries the routine", list, true},
		{"a dump that does not", "215; 1259 16390 TABLE public recording_frames olivares_owner\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			listed, argvFile, usedList := filepath.Join(dir, "listed"), filepath.Join(dir, "argv"), filepath.Join(dir, "used-list")
			if err := os.WriteFile(listed, []byte(tc.listed), 0o600); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "pg_restore")
			body := "#!/bin/sh\nif [ \"$1\" = --list ]; then cat '" + listed + "'; exit 0; fi\n" +
				"printf '%s\\n' \"$@\" > '" + argvFile + "'\n" +
				"prev=; for a in \"$@\"; do [ \"$prev\" = --use-list ] && cp \"$a\" '" + usedList + "'; prev=$a; done\nexit 0\n"
			if err := os.WriteFile(bin, []byte(body), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := runPgRestoreInto(context.Background(), bin, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", false); err != nil {
				t.Fatal(err)
			}
			argv := string(readFileOrFatal(t, argvFile))
			if got := strings.Contains(argv, "--use-list\n"); got != tc.useList {
				t.Fatalf("pg_restore given --use-list = %v, want %v:\n%s", got, tc.useList, argv)
			}
			if !tc.useList {
				return
			}
			used := string(readFileOrFatal(t, usedList))
			if strings.Contains(used, " "+routine+"(") || !strings.Contains(used, "TABLE DATA public recording_frames") {
				t.Errorf("the list pg_restore restored from is not the dump's less the routine:\n%s", used)
			}
			if matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "olivares-restore-list-*")); len(matches) > 0 {
				for _, m := range matches {
					if strings.Contains(string(readFileOrFatal(t, m)), "TABLE DATA public recording_frames") {
						t.Errorf("the restore's list was left behind: %s", m)
					}
				}
			}
		})
	}
}

func TestFilterUnsupportedPgRestoreSQL(t *testing.T) {
	longVal := strings.Repeat("x", 300<<10)
	input := strings.Join([]string{
		"--",
		"-- PostgreSQL database dump",
		"--",
		"",
		`\restrict deadbeef`,
		"",
		"-- Dumped from database version 16.16",
		"-- Dumped by pg_dump version 17.12",
		"",
		"SET statement_timeout = 0;",
		"SET lock_timeout = 0;",
		"SET idle_in_transaction_session_timeout = 0;",
		"BEGIN;",
		"SET transaction_timeout = 0;",
		"SET client_encoding = 'UTF8';",
		"SET standard_conforming_strings = on;",
		"SELECT pg_catalog.set_config('search_path', '', false);",
		"SET transaction_timeout = 0;\r",
		"SET row_security = off;",
		"",
		"CREATE FUNCTION public.keep_timeout_line() RETURNS text LANGUAGE plpgsql AS $$",
		"BEGIN",
		"  RETURN 'header",
		"SET transaction_timeout = 0;",
		"footer';",
		"END;",
		"$$;",
		"CREATE TABLE public.noted (id int);",
		"COMMENT ON TABLE public.noted IS 'before",
		"SET transaction_timeout = 0;",
		"after';",
		`CREATE TABLE public."we`,
		`ird" (body text);`,
		`COPY public."we`,
		`ird" (body) FROM stdin;`,
		"plain",
		"SET transaction_timeout = 0;",
		longVal,
		`\.`,
		"SET transaction_timeout = 0;",
		"ALTER TABLE ONLY public.noted ADD CONSTRAINT noted_pkey PRIMARY KEY (id);",
		`\unrestrict deadbeef`,
		"",
	}, "\n")

	var out bytes.Buffer
	if err := filterUnsupportedPgRestoreSQL(&out, strings.NewReader(input)); err != nil {
		t.Fatalf("filterUnsupportedPgRestoreSQL: %v", err)
	}
	got := out.String()
	want := strings.Join([]string{
		"--",
		"-- PostgreSQL database dump",
		"--",
		"",
		`\restrict deadbeef`,
		"",
		"-- Dumped from database version 16.16",
		"-- Dumped by pg_dump version 17.12",
		"",
		"SET statement_timeout = 0;",
		"SET lock_timeout = 0;",
		"SET idle_in_transaction_session_timeout = 0;",
		"BEGIN;",
		"SET client_encoding = 'UTF8';",
		"SET standard_conforming_strings = on;",
		"SELECT pg_catalog.set_config('search_path', '', false);",
		"SET row_security = off;",
		"",
		"CREATE FUNCTION public.keep_timeout_line() RETURNS text LANGUAGE plpgsql AS $$",
		"BEGIN",
		"  RETURN 'header",
		"SET transaction_timeout = 0;",
		"footer';",
		"END;",
		"$$;",
		"CREATE TABLE public.noted (id int);",
		"COMMENT ON TABLE public.noted IS 'before",
		"SET transaction_timeout = 0;",
		"after';",
		`CREATE TABLE public."we`,
		`ird" (body text);`,
		`COPY public."we`,
		`ird" (body) FROM stdin;`,
		"plain",
		"SET transaction_timeout = 0;",
		longVal,
		`\.`,
		"SET transaction_timeout = 0;",
		"ALTER TABLE ONLY public.noted ADD CONSTRAINT noted_pkey PRIMARY KEY (id);",
		`\unrestrict deadbeef`,
		"",
	}, "\n")
	if got != want {
		t.Fatalf("filtered SQL mismatch:\ngot len=%d want len=%d\ngot prefix=%q\nwant prefix=%q", len(got), len(want), got[:min(len(got), 600)], want[:min(len(want), 600)])
	}

	// streamPgRestoreSQLHoldingCommit preserves in-body COMMIT; lines and oversized
	// rows while holding ONLY the final trailing COMMIT; + \unrestrict trailer.
	streamIn := strings.Join([]string{
		`\restrict deadbeef`,
		"BEGIN;",
		"SET statement_timeout = 0;",
		"SET transaction_timeout = 0;",
		`COPY public.t (body) FROM stdin;`,
		"COMMIT;",
		longVal,
		"SET transaction_timeout = 0;",
		`\.`,
		"COMMIT;",
		"-- PostgreSQL database dump complete",
		`\unrestrict deadbeef`,
		"",
	}, "\n")
	var bodyOut bytes.Buffer
	trailing, err := streamPgRestoreSQLHoldingCommit(&bodyOut, strings.NewReader(streamIn))
	if err != nil {
		t.Fatalf("streamPgRestoreSQLHoldingCommit: %v", err)
	}
	wantBody := strings.Join([]string{
		`\restrict deadbeef`,
		"BEGIN;",
		"SET statement_timeout = 0;",
		`COPY public.t (body) FROM stdin;`,
		"COMMIT;",
		longVal,
		"SET transaction_timeout = 0;",
		`\.`,
		"",
	}, "\n")
	wantTrailing := "COMMIT;\n-- PostgreSQL database dump complete\n\\unrestrict deadbeef\n"
	if bodyOut.String() != wantBody {
		t.Fatalf("stream body mismatch:\ngot len=%d want len=%d", bodyOut.Len(), len(wantBody))
	}
	if string(trailing) != wantTrailing {
		t.Fatalf("held trailing commit mismatch:\ngot:  %q\nwant: %q", string(trailing), wantTrailing)
	}
}

func TestRunPgRestoreIntoRetriesWithFilteredPsqlOnTransactionTimeout(t *testing.T) {
	dir := t.TempDir()
	dumpArgv := filepath.Join(dir, "dump.argv")
	psqlArgv := filepath.Join(dir, "psql.argv")
	psqlStdin := filepath.Join(dir, "psql.stdin")

	pgRestore := filepath.Join(dir, "pg_restore")
	restoreScript := `#!/bin/sh
if [ "$1" = --list ]; then
  printf '215; 1259 16390 TABLE public events olivares_owner\n'
  exit 0
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    printf '%s\n' "$@" > '` + dumpArgv + `'
    printf 'BEGIN;\nSET statement_timeout = 0;\nSET transaction_timeout = 0;\nCREATE TABLE public.events (body text);\nCOPY public.events (body) FROM stdin;\nSET transaction_timeout = 0;\nCOMMIT;\n\\.\nCOMMIT;\n'
    exit 0
  fi
done
printf 'pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter "transaction_timeout"\nCommand was: SET transaction_timeout = 0;\n' >&2
exit 1
`
	if err := os.WriteFile(pgRestore, []byte(restoreScript), 0o700); err != nil {
		t.Fatal(err)
	}

	psql := filepath.Join(dir, "psql")
	psqlScript := `#!/bin/sh
printf '%s\n' "$@" > '` + psqlArgv + `'
cat > '` + psqlStdin + `'
if [ -n "$TEST_PSQL_FAIL" ]; then
  printf '%s\n' "$TEST_PSQL_FAIL" >&2
  exit 3
fi
exit 0
`
	if err := os.WriteFile(psql, []byte(psqlScript), 0o700); err != nil {
		t.Fatal(err)
	}

	var domains []string
	prevStart := startPgClient
	startPgClient = func(cmd *exec.Cmd, domain string) error {
		domains = append(domains, filepath.Base(cmd.Path)+":"+domain)
		return prevStart(cmd, domain)
	}
	t.Cleanup(func() { startPgClient = prevStart })

	// Capture stderr to verify N4: a succeeding fallback does not print the direct
	// attempt's retried transaction_timeout error to the operator's terminal.
	origStderr := os.Stderr
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = wErr
	runErr := runPgRestoreInto(context.Background(), pgRestore, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", true)
	_ = wErr.Close()
	os.Stderr = origStderr
	stderrBytes, _ := io.ReadAll(rErr)
	_ = rErr.Close()
	if runErr != nil {
		t.Fatalf("runPgRestoreInto PG17->PG16 fallback failed: %v", runErr)
	}
	if strings.Contains(string(stderrBytes), `unrecognized configuration parameter "transaction_timeout"`) {
		t.Errorf("succeeding fallback printed raw direct-attempt transaction_timeout error to stderr:\n%s", stderrBytes)
	}
	if !strings.Contains(string(stderrBytes), "retrying restore atomically through psql") {
		t.Errorf("succeeding fallback missing single retry notice on stderr:\n%s", stderrBytes)
	}
	gotDumpArgv := string(readFileOrFatal(t, dumpArgv))
	for _, want := range []string{"--no-owner", "--no-privileges", "--single-transaction", "--clean", "--if-exists", "--file=-", "dump.pgcustom"} {
		if !strings.Contains(gotDumpArgv, want+"\n") {
			t.Errorf("pg_restore --file=- missing %q:\n%s", want, gotDumpArgv)
		}
	}
	gotPsqlArgv := string(readFileOrFatal(t, psqlArgv))
	for _, want := range []string{"--no-psqlrc", "--set=ON_ERROR_STOP=1", "--dbname", "service=olivares"} {
		if !strings.Contains(gotPsqlArgv, want+"\n") {
			t.Errorf("psql missing %q:\n%s", want, gotPsqlArgv)
		}
	}
	if strings.Contains(gotPsqlArgv, "--single-transaction\n") {
		t.Errorf("psql must not also pass --single-transaction (pg_restore owns the single transaction to suppress inner large-object commits):\n%s", gotPsqlArgv)
	}
	gotSQL := string(readFileOrFatal(t, psqlStdin))
	wantSQL := "BEGIN;\nSET statement_timeout = 0;\nCREATE TABLE public.events (body text);\nCOPY public.events (body) FROM stdin;\nSET transaction_timeout = 0;\nCOMMIT;\n\\.\nCOMMIT;\n"
	if gotSQL != wantSQL {
		t.Fatalf("psql stdin mismatch:\ngot:\n%s\nwant:\n%s", gotSQL, wantSQL)
	}
	if !strings.Contains(strings.Join(domains, ","), "psql:"+coreconfine.PgBackupDomain) {
		t.Errorf("psql did not run in %s: %v", coreconfine.PgBackupDomain, domains)
	}

	// Failure in psql fallback still reports single-transaction rollback and lock hint.
	t.Setenv("TEST_PSQL_FAIL", "ERROR: out of shared memory\nHINT: You might need to increase max_locks_per_transaction.")
	err = runPgRestoreInto(context.Background(), pgRestore, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", true)
	if err == nil {
		t.Fatal("failed psql fallback reported success")
	}
	if errors.Is(err, errPgRestoreOutcomeUnknown) {
		t.Fatalf("definite server SQL error must not be reported as unknown outcome: %v", err)
	}
	if !strings.Contains(err.Error(), "SINGLE TRANSACTION") || !strings.Contains(err.Error(), "NONE of the backup's objects or rows were written") || !strings.Contains(err.Error(), "raise max_locks_per_transaction") {
		t.Fatalf("psql fallback error missing single-transaction rollback or lock hint: %v", err)
	}

	// N1: connection lost / COMMIT in doubt must report UNKNOWN outcome (not "NONE").
	t.Setenv("TEST_PSQL_FAIL", "DETAIL:  The transaction has already committed locally, but might not have been replicated to the standby.\nconnection to server was lost")
	err = runPgRestoreInto(context.Background(), pgRestore, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", false)
	if err == nil {
		t.Fatal("connection-lost psql fallback reported success")
	}
	if !errors.Is(err, errPgRestoreOutcomeUnknown) {
		t.Fatalf("connection-lost psql fallback missing errPgRestoreOutcomeUnknown: %v", err)
	}
	if strings.Contains(err.Error(), "NONE of the backup's objects or rows were written") || !strings.Contains(err.Error(), "UNKNOWN") {
		t.Fatalf("connection-lost psql fallback must report UNKNOWN rather than NONE: %v", err)
	}

	// N1 on direct pg_restore path: Command was: COMMIT / connection lost reports UNKNOWN.
	directInDoubtBin, _ := fakePgRestore(t, "pg_restore: error: could not execute query: server closed the connection unexpectedly\nCommand was: COMMIT")
	err = runPgRestoreInto(context.Background(), directInDoubtBin, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", false)
	if err == nil || !errors.Is(err, errPgRestoreOutcomeUnknown) || strings.Contains(err.Error(), "NONE of the backup's objects or rows were written") {
		t.Fatalf("direct pg_restore commit-in-doubt must report UNKNOWN rather than NONE: %v", err)
	}

	// Out of locks and the connection lost: the restore may have committed, so the remedy
	// never says to run it again before the target has been inspected.
	lockInDoubtBin, _ := fakePgRestore(t, "HINT: You might need to increase max_locks_per_transaction.\nserver closed the connection unexpectedly")
	err = runPgRestoreInto(context.Background(), lockInDoubtBin, "postgres://u:p@127.0.0.1:1/db", "dump.pgcustom", true)
	if err == nil || !errors.Is(err, errPgRestoreOutcomeUnknown) {
		t.Fatalf("out of locks with the connection lost must report UNKNOWN: %v", err)
	}
	for _, want := range []string{"max_locks_per_transaction = 256", "restart PostgreSQL", "Run the restore again only after the inspection shows that it did not commit"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the remedy of an unknown outcome does not say %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "run the same restore again") {
		t.Errorf("an unknown outcome must not tell the operator to run the restore again: %v", err)
	}

	// If pg_restore prints its entire script INCLUDING COMMIT; and then exits 1,
	// COMMIT; must never reach psql and psql must be killed before seeing EOF.
	eofMarker := filepath.Join(dir, "psql.saw-eof")
	commitSeenMarker := filepath.Join(dir, "psql.saw-commit")
	midFailDir := t.TempDir()
	midFailRestore := filepath.Join(midFailDir, "pg_restore")
	midFailRestoreScript := `#!/bin/sh
if [ "$1" = --list ]; then
  printf '215; 1259 16390 TABLE public events olivares_owner\n'
  exit 0
fi
for a in "$@"; do
  if [ "$a" = --file=- ]; then
    printf 'BEGIN;\nSET statement_timeout = 0;\nSET transaction_timeout = 0;\nCREATE TABLE public.partial (id text);\nCOMMIT;\n'
    printf 'pg_restore: error: could not read from input file: end of file\n' >&2
    exit 1
  fi
done
printf 'pg_restore: error: could not execute query: ERROR:  unrecognized configuration parameter "transaction_timeout"\n' >&2
exit 1
`
	if err := os.WriteFile(midFailRestore, []byte(midFailRestoreScript), 0o700); err != nil {
		t.Fatal(err)
	}
	midFailPsql := filepath.Join(midFailDir, "psql")
	midFailPsqlScript := `#!/bin/sh
while IFS= read -r line; do
  if [ "$line" = "COMMIT;" ]; then
    printf 'COMMIT\n' > '` + commitSeenMarker + `'
  fi
done
printf 'COMMITTED\n' > '` + eofMarker + `'
exit 0
`
	if err := os.WriteFile(midFailPsql, []byte(midFailPsqlScript), 0o700); err != nil {
		t.Fatal(err)
	}
	err = runPgRestoreInto(context.Background(), midFailRestore, "postgres://u:p@127.0.0.1:1/db", "corrupt.pgcustom", false)
	if err == nil {
		t.Fatal("mid-stream pg_restore failure reported success")
	}
	if !strings.Contains(err.Error(), "could not read from input file: end of file") {
		t.Fatalf("mid-stream failure did not surface pg_restore stderr: %v", err)
	}
	if _, statErr := os.Stat(commitSeenMarker); !os.IsNotExist(statErr) {
		t.Fatalf("psql received COMMIT; before pg_restore exited 0 (marker %s exists)", commitSeenMarker)
	}
	if _, statErr := os.Stat(eofMarker); !os.IsNotExist(statErr) {
		t.Fatalf("psql observed EOF and committed after pg_restore exited 1 (marker %s exists)", eofMarker)
	}
}
