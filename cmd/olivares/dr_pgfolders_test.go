// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions"
)

// pgRestoreScript is the shape of what `pg_restore --data-only --table=…` prints for
// the registry table.
func pgRestoreScript(encoding, block string) string {
	return "--\n-- PostgreSQL database dump\n--\n\nSET statement_timeout = 0;\nSET client_encoding = '" + encoding + "';\n" +
		"SET standard_conforming_strings = on;\nSELECT pg_catalog.set_config('search_path', '', false);\n\n" + block +
		"\n--\n-- PostgreSQL database dump complete\n--\n\n"
}

func TestParsePGCopyFoldersReadsTheRegistryOfADump(t *testing.T) {
	rows := "1\tt1\twsp_a\tWork\t/srv/Reports \\316\\251\\\\2026\\tQ4\t\\N\n" +
		"2\tt1\twsp_b\t\\N\t/srv/scratch\tf\n" +
		"3\tt2\twsp_c\tShared\t/srv/c\\x41\tt\n" +
		"\\.\n"
	want := []sessions.BackupFolder{
		{Ref: "wsp_a", RootPath: "/srv/Reports Ω\\2026\tQ4", Backup: true},
		{Ref: "wsp_b", RootPath: "/srv/scratch", Backup: false},
		{Ref: "wsp_c", RootPath: "/srv/cA", Backup: true},
	}
	for _, header := range []string{
		`COPY public.sessions_workspace (id, tenant_id, workspace_ref, "name", root_path, backup) FROM stdin;`,
		`COPY "public"."sessions_workspace" ("id", "tenant_id", "workspace_ref", "name", "root_path", "backup") FROM stdin;`, // pg_dump --quote-all-identifiers
	} {
		got, err := parsePGCopyFolders(strings.NewReader(pgRestoreScript("UTF8", header+"\n"+rows)))
		if err != nil {
			t.Fatalf("parse %s: %v", header, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s\nfolders = %+v\nwant      %+v", header, got, want)
		}
	}
}

// A dump taken by an older binary has no backup column: every folder is backed up,
// as on SQLite (TestListBackupFoldersReadsARegistryWithoutTheBackupColumn).
func TestParsePGCopyFoldersWithoutTheBackupColumnBacksEveryFolderUp(t *testing.T) {
	block := "COPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\nwsp_a\t/srv/a\n\\.\n"
	got, err := parsePGCopyFolders(strings.NewReader(pgRestoreScript("UTF8", block)))
	if err != nil || len(got) != 1 || !got[0].Backup {
		t.Fatalf("folders = %+v, err %v; want wsp_a backed up", got, err)
	}
}

// A dump without the registry table (the sessions module never ran) has no folders,
// as a SQLite snapshot without the table has none.
func TestParsePGCopyFoldersOfADumpWithoutTheTableIsEmpty(t *testing.T) {
	got, err := parsePGCopyFolders(strings.NewReader(pgRestoreScript("UTF8", "")))
	if err != nil || len(got) != 0 {
		t.Fatalf("folders = %+v, err %v; want none", got, err)
	}
}

// Every answer that cannot be read refuses: a backup that cannot say which folders
// it must carry must not report itself complete.
func TestParsePGCopyFoldersRefusesWhatItCannotRead(t *testing.T) {
	for _, c := range []struct{ name, script, want string }{
		{"INSERT statements", pgRestoreScript("UTF8", "INSERT INTO public.sessions_workspace (workspace_ref, root_path) VALUES ('a', '/a');\n"), "INSERT"},
		{"another encoding", pgRestoreScript("LATIN1", "COPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\na\t/a\n\\.\n"), "encoding"},
		{"no end marker", "SET client_encoding = 'UTF8';\nCOPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\na\t/a\n", "end marker"},
		{"a short row", pgRestoreScript("UTF8", "COPY public.sessions_workspace (workspace_ref, root_path, backup) FROM stdin;\na\t/a\n\\.\n"), "fields"},
		{"no path column", pgRestoreScript("UTF8", "COPY public.sessions_workspace (workspace_ref) FROM stdin;\na\n\\.\n"), "root_path"},
		{"a NULL path", pgRestoreScript("UTF8", "COPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\na\t\\N\n\\.\n"), "no reference or path"},
		{"a backup value that is not a boolean", pgRestoreScript("UTF8", "COPY public.sessions_workspace (workspace_ref, root_path, backup) FROM stdin;\na\t/a\tmaybe\n\\.\n"), "not a boolean"},
		{"rows of something else", pgRestoreScript("UTF8", "COPY other.sessions_workspace (workspace_ref, root_path) FROM stdin;\na\t/a\n\\.\n"), "does not read"},
		{"the table twice", pgRestoreScript("UTF8", "COPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\n\\.\nCOPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\n\\.\n"), "twice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := parsePGCopyFolders(strings.NewReader(c.script))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("parse = %+v, %v; want an error naming %q", got, err, c.want)
			}
		})
	}
}

// A dump in SQL_ASCII holds the bytes the engine wrote, unconverted: a cluster
// initialized under the C locale makes SQL_ASCII databases, and a backup run with
// PGCLIENTENCODING=SQL_ASCII dumps in it too (review of). Its folders are read
// as they are; pg_dump writes a non-ASCII byte verbatim.
func TestParsePGCopyFoldersReadsASQLASCIIDump(t *testing.T) {
	block := "COPY public.sessions_workspace (workspace_ref, root_path, backup) FROM stdin;\n" +
		"wsp_a\t/srv/Reports Ω 2026\tt\n\\.\n"
	got, err := parsePGCopyFolders(strings.NewReader(pgRestoreScript("SQL_ASCII", block)))
	if err != nil || len(got) != 1 || got[0].RootPath != "/srv/Reports Ω 2026" || !got[0].Backup {
		t.Fatalf("folders = %+v, err %v; want wsp_a at /srv/Reports Ω 2026", got, err)
	}
}

// A backup with no folder registered never fails on the dump's encoding: there is
// no path to decode.
func TestParsePGCopyFoldersOfAnEmptyRegistryNeverFailsOnEncoding(t *testing.T) {
	for _, encoding := range []string{"UTF8", "SQL_ASCII", "LATIN1", "EUC_JP", ""} {
		block := "COPY public.sessions_workspace (workspace_ref, root_path, backup) FROM stdin;\n\\.\n"
		got, err := parsePGCopyFolders(strings.NewReader(pgRestoreScript(encoding, block)))
		if err != nil || len(got) != 0 {
			t.Errorf("an empty registry in encoding %q = %+v, %v; want no folder and no error", encoding, got, err)
		}
	}
}

// pg_restore reads the folder registry from the dump on its standard input, the file the engine
// opened: under SELinux it runs in the engine command domain, which opens no file of the backups.
func TestPGDumpFoldersHandsTheDumpOnStandardInput(t *testing.T) {
	dir := t.TempDir()
	dump := filepath.Join(dir, "snapshot.pgcustom")
	block := "COPY public.sessions_workspace (id, tenant_id, workspace_ref, \"name\", root_path, backup) FROM stdin;\n" +
		"1\tt1\twsp_a\tWork\t/srv/reports\tt\n\\.\n"
	if err := os.WriteFile(dump, []byte(pgRestoreScript("UTF8", block)), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := filepath.Join(dir, "pg_restore")
	if err := os.WriteFile(restore, []byte(`#!/bin/sh
for a in "$@"; do case "$a" in *.pgcustom) echo "pg_restore: opened the dump by its path" >&2; exit 2;; esac; done
exec cat
`), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := pgDumpFolders(t.Context(), restore, dump)
	if err != nil {
		t.Fatalf("pgDumpFolders: %v", err)
	}
	if want := []sessions.BackupFolder{{Ref: "wsp_a", RootPath: "/srv/reports", Backup: true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("folders = %+v, want %+v (what pg_restore read on its standard input)", got, want)
	}
}

// A pg_restore that runs out of time says so, instead of "signal: killed".
func TestPGDumpFoldersSaysWhenItRanOutOfTime(t *testing.T) {
	slow := filepath.Join(t.TempDir(), "pg_restore")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	dump := filepath.Join(t.TempDir(), "dump.pgcustom")
	if err := os.WriteFile(dump, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := pgDumpFolders(ctx, slow, dump)
	if err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("pgDumpFolders past its deadline = %v, want an error that says it did not finish in time", err)
	}
}

// The limit is one pass over the dump at 25 MiB/s plus two minutes.
func TestPGFoldersReadLimitScalesWithTheDump(t *testing.T) {
	for _, c := range []struct {
		size int64
		want time.Duration
	}{
		{0, 2 * time.Minute},
		{25 << 20 * 60, 3 * time.Minute},
		{100 << 30, 2*time.Minute + 4096*time.Second},
	} {
		if got := pgFoldersReadLimit(c.size); got != c.want {
			t.Errorf("pgFoldersReadLimit(%d) = %s, want %s", c.size, got, c.want)
		}
	}
}
