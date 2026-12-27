// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The dumps in testdata/pgdump are of PostgreSQL's own programs, made by
// testdata/pgdump/make.sh: one database, dumped by each supported version, and by version 18 in
// each other form that pg_dump --format=custom has. Beside each version's dump is what its own
// pg_restore --list prints. The two that went to standard output have a test of their own.
var pgDumpForms = []string{"pg15", "pg16", "pg17", "pg18", "pg18-pipe", "pg18-none", "pg18-zstd"}

func pgDumpFixture(t *testing.T, name string) string {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("testdata", "pgdump", name+".bin"))
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// tocEntries are the lines of a list of contents that name an entry, less the ones pg_restore does
// not list: the database itself, its encoding and two settings.
func tocEntries(list string) []string {
	var out []string
	for _, line := range strings.Split(list, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || strings.HasPrefix(line, ";") || strings.Contains(line, " DATABASE ") ||
			slices.Contains([]string{"ENCODING", "STDSTRINGS", "SEARCHPATH"}, fields[3]) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func listHere(ctx context.Context, path string) (string, error) {
	var out drTOCBuffer
	err := listPGArchive(ctx, drNoPGRestore, path, &out)
	return out.buffer.String(), err
}

func TestTheEngineListsADumpAsPgRestoreDoes(t *testing.T) {
	for _, name := range pgDumpForms {
		t.Run(name, func(t *testing.T) {
			got, err := listHere(t.Context(), pgDumpFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			major, _, _ := strings.Cut(name, "-")
			golden, err := os.ReadFile(filepath.Join("testdata", "pgdump", major+".golden.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if g, w := tocEntries(got), tocEntries(string(golden)); len(w) < 20 || !reflect.DeepEqual(g, w) {
				t.Errorf("the engine lists\n%s\n\npg_restore lists\n%s", strings.Join(g, "\n"), strings.Join(w, "\n"))
			}
			for _, line := range strings.Split(string(golden), "\n") {
				if strings.HasPrefix(line, ";     Dumped by pg_dump version:") && !strings.Contains(got, line+"\n") {
					t.Errorf("the head has no line %q:\n%s", line, got)
				}
			}
		})
	}
}

func TestABackupReadsADumpWithoutPostgreSQLPrograms(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	client := drRestoreClientForDump("pg_dump")
	if client != drNoPGRestore {
		t.Fatalf("on a server without the programs a backup uses %q", client)
	}
	want := []sessions.BackupFolder{
		{Ref: "wsp_a", RootPath: "/srv/reports", Backup: true},
		{Ref: "wsp_b", RootPath: "/srv/a tab\tand a \\ in it", Backup: false},
		{Ref: "wsp_c", RootPath: "/srv/Reports Ω 2026", Backup: true},
	}
	for _, name := range pgDumpForms {
		t.Run(name, func(t *testing.T) {
			dump := pgDumpFixture(t, name)
			proof, err := classifyDRPayload(t.Context(), "postgres", dr.MethodPgDump, dump, client)
			if err != nil {
				t.Fatalf("the check of the dump: %v", err)
			}
			if err := proof.unchanged(); err != nil {
				t.Fatal(err)
			}
			got, err := pgDumpFolders(t.Context(), client, dump)
			if err != nil {
				t.Fatalf("the registered folders: %v", err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("the registered folders are %+v, want %+v", got, want)
			}
		})
	}
}

// A restore runs pg_restore itself, so it is refused before anything changes when that is missing.
func TestARestoreNamesAMissingPgRestore(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := classifyDRPayload(t.Context(), "postgres", dr.MethodPgDump, pgDumpFixture(t, "pg18"), "pg_restore")
	if err == nil || !strings.Contains(err.Error(), `"pg_restore" is not found`) {
		t.Fatalf("the refusal is %v, want it to name the missing program", err)
	}
}

func TestADumpThatTheEngineCannotUnpackSaysSo(t *testing.T) {
	dump := pgDumpFixture(t, "pg18-lz4")
	if _, err := classifyDRPayload(t.Context(), "postgres", dr.MethodPgDump, dump, drNoPGRestore); err != nil {
		t.Fatalf("the list of contents is not compressed: %v", err)
	}
	_, err := pgDumpFolders(t.Context(), drNoPGRestore, dump)
	if err == nil || !strings.Contains(err.Error(), "compressed with lz4") || !strings.Contains(err.Error(), "default compression") {
		t.Fatalf("the refusal is %v, want it to name lz4 and what to do", err)
	}
}

func damaged(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "damaged.pgcustom")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A dump that is cut anywhere is refused with that as its cause, never read as a shorter one: also when
// the folder registry is whole and only what comes after it is missing.
func TestADumpThatIsCutShortIsRefused(t *testing.T) {
	for _, name := range []string{"pg15", "pg18", "pg18-pipe", "pg18-none"} {
		whole, err := os.ReadFile(pgDumpFixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		path := damaged(t, whole)
		listed := len(whole) // the shortest length at which the list is whole
		for n := len(whole) - 1; n >= 0; n-- {
			if err := os.Truncate(path, int64(n)); err != nil {
				t.Fatal(err)
			}
			list, err := listHere(t.Context(), path)
			switch {
			case err != nil && !strings.Contains(err.Error(), "cut short"):
				t.Fatalf("%s cut to %d of %d bytes: %v", name, n, len(whole), err)
			case err == nil && (listed != n+1 || len(tocEntries(list)) < 20):
				t.Fatalf("%s cut to %d of %d bytes: a short list was accepted:\n%s", name, n, len(whole), list)
			case err == nil:
				listed = n
			}
			if folders, err := pgDumpFolders(t.Context(), drNoPGRestore, path); err == nil || !strings.Contains(err.Error(), "cut short") {
				t.Fatalf("%s cut to %d of %d bytes has the folders %+v, %v; want it refused as cut short", name, n, len(whole), folders, err)
			}
		}
		if listed >= len(whole)-1 {
			t.Fatalf("%s: the list is whole from %d of %d bytes on", name, listed, len(whole))
		}
	}
}

// pg_dump that writes to its standard output, and that is a file, leaves a second table of contents at the
// end (secondContents): the engine's own pg_dump and every pg_dump > file. Such a dump is whole, also that
// of version 18, made with --statistics, whose definitions the second one leaves out. It is refused as cut
// short at every length but the one at which its data ends, which is what a pipe gets.
func TestADumpWrittenToStandardOutputIsReadToItsEnd(t *testing.T) {
	for _, name := range []string{"pg16-stdout", "pg18-stdout"} {
		whole, err := os.ReadFile(pgDumpFixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		path := damaged(t, whole)
		var good []int
		for n := len(whole); n >= 0; n-- {
			if err := os.Truncate(path, int64(n)); err != nil {
				t.Fatal(err)
			}
			switch folders, err := pgDumpFolders(t.Context(), drNoPGRestore, path); {
			case err != nil && !strings.Contains(err.Error(), "cut short"):
				t.Fatalf("%s cut to %d of %d bytes: %v", name, n, len(whole), err)
			case err == nil && len(folders) != 3:
				t.Fatalf("%s cut to %d of %d bytes has the folders %+v", name, n, len(whole), folders)
			case err == nil:
				good = append(good, n)
			}
		}
		if len(good) != 2 || good[0] != len(whole) {
			t.Errorf("%s of %d bytes is whole at the lengths %v; want its own and the end of its data", name, len(whole), good)
		}
		if _, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, append(whole, 0))); err == nil || !strings.Contains(err.Error(), "goes on after its data") {
			t.Errorf("%s with one more byte: %v", name, err)
		}
	}
}

// One byte of its entry said that the folder registry has no data, and the backup was complete without
// a single registered folder.
func TestADumpWhoseRegistryLostItsDataIsRefused(t *testing.T) {
	for _, name := range pgDumpForms {
		if folders, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, withoutRowsOf(t, name, sessions.BackupFolderTable))); err == nil || !strings.Contains(err.Error(), "no valid place of its data") {
			t.Errorf("%s has the folders %+v, %v; want it refused", name, folders, err)
		}
	}
}

// withoutRowsOf is the dump with one byte changed: the entry of a table's rows says that it has no data.
func withoutRowsOf(t *testing.T, name, table string) []byte {
	t.Helper()
	content, err := os.ReadFile(pgDumpFixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	a, err := openPGArchive(t.Context(), pgDumpFixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	state := int64(0) // where the entry says whether it has data
	err = a.contents(io.Discard, keepNoSQL, func(e *pgArchiveEntry) error {
		if e.desc == "TABLE DATA" && e.namespace == "public" && e.tag == table {
			read, err := a.file.Seek(0, io.SeekCurrent)
			state = read - int64(a.r.Buffered()) - int64(a.offsetSize) - 1
			return err
		}
		return nil
	})
	if err != nil || state == 0 || content[state] == pgOffsetNoData {
		t.Fatalf("%s: the entry of the rows of %s at %d: %v", name, table, state, err)
	}
	content[state] = pgOffsetNoData
	return content
}

// pg_restore prints the list and the registered folders of a dump that lacks the rows of another table, and
// ends with 0. (The stand-in here gives a good list and ends with 0 for every dump.) So a backup on a server
// that has it reads a finished dump to its end as well. It refuses such a dump before it asks the database,
// and goes on to the database with a whole one, whatever its form.
func TestABackupRefusesAFinishedDumpThatIsNotWholeWherePgRestoreIs(t *testing.T) {
	list, err := filepath.Abs(filepath.Join("testdata", "pgdump", "pg18.golden.txt"))
	if err != nil {
		t.Fatal(err)
	}
	bin, dataDir, key := t.TempDir(), t.TempDir(), drPayloadTestKEK(t)
	for _, name := range []string{"pg_dump", "pg_restore"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n[ \"$1\" != --list ] || cat '"+list+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	seedDataDir(t, dataDir)
	refusal := func(dump string) string {
		t.Helper()
		out := filepath.Join(t.TempDir(), "estate.drbundle")
		_, err := runDR(t, "backup", "--engine", "postgres", "--dsn", "host=127.0.0.1 port=1 dbname=fixture connect_timeout=1", "--data-dir", dataDir,
			"--pg-dump", filepath.Join(bin, "pg_dump"), "--snapshot-file", dump, "--out", out, "--kek-key-file", key)
		if _, statErr := os.Stat(out); err == nil || !os.IsNotExist(statErr) {
			t.Fatalf("a backup without its database: %v, its bundle: %v", err, statErr)
		}
		return err.Error()
	}
	for _, name := range append(slices.Clone(pgDumpForms), "pg18-lz4", "pg16-stdout", "pg18-stdout") {
		whole, err := os.ReadFile(pgDumpFixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ what, dump, want string }{
			{"whole", pgDumpFixture(t, name), "UNREACHABLE"},
			{"without its last byte", damaged(t, whole[:len(whole)-1]), "cut short"},
			{"with one damaged byte in the entry of another table", damaged(t, withoutRowsOf(t, name, "a_big_one")), "no valid place of its data"},
		} {
			if got := refusal(tc.dump); !strings.Contains(got, tc.want) {
				t.Errorf("%s %s: %s; want %q", name, tc.what, got, tc.want)
			}
		}
	}
}

// Whatever a damaged byte makes of the dump, reading it ends, and soon; and the backup either refuses
// the dump or still carries every registered folder.
func TestADamagedDumpNeverStopsTheEngineOrLosesAFolder(t *testing.T) {
	for _, name := range []string{"pg16", "pg18-pipe"} { // gzip, whose checksum covers the rows
		whole, err := os.ReadFile(pgDumpFixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		dump := damaged(t, whole)
		f, err := os.OpenFile(dump, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		for i, was := range whole {
			for _, b := range []byte{0x00, 0xff, was ^ 1, was ^ 2, was} { // the last one repairs it
				if _, err := f.WriteAt([]byte{b}, int64(i)); err != nil {
					t.Fatal(err)
				}
				if b == was {
					continue
				}
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				err := classifyPGArchive(ctx, drNoPGRestore, dump, nil)
				var folders []sessions.BackupFolder
				if err == nil {
					folders, err = pgDumpFolders(ctx, drNoPGRestore, dump)
				}
				if ctx.Err() != nil {
					t.Fatalf("%s with %#x at %d was still read after 10 seconds", name, b, i)
				}
				cancel()
				for _, root := range []string{"/srv/reports", "/srv/Reports Ω 2026"} {
					if err == nil && !slices.ContainsFunc(folders, func(f sessions.BackupFolder) bool { return f.Backup && f.RootPath == root }) {
						t.Errorf("%s with %#x in place of %#x at %d: the backup would be complete without %s, with %+v", name, b, was, i, root, folders)
					}
				}
			}
		}
		if _, err := pgDumpFolders(t.Context(), drNoPGRestore, dump); err != nil {
			t.Fatalf("%s is not whole again: %v", name, err)
		}
	}
}

// pgArchiveOf writes a dump whose encoding is UTF8, with as many entries as asked for of the data
// of one table, and the rows of the first one as they are.
func pgArchiveOf(minor byte, name string, entries int, rows string) []byte {
	var b bytes.Buffer
	number := func(n int) {
		sign := byte(0)
		if n < 0 {
			sign, n = 1, -n
		}
		b.WriteByte(sign)
		_ = binary.Write(&b, binary.LittleEndian, uint32(n))
	}
	text := func(s string) { number(len(s)); b.WriteString(s) }
	entry := func(id int, name, kind, definition, copyRows, namespace string) {
		hasData, offsetState := 1, byte(pgOffsetUnknown)
		if copyRows == "" {
			hasData, offsetState = 0, pgOffsetNoData
		}
		number(id)
		number(hasData)
		for _, s := range []string{"0", "0", name, kind} {
			text(s)
		}
		number(3)
		for _, s := range []string{definition, "", copyRows, namespace, "", ""} {
			text(s)
		}
		if minor >= 16 {
			number(0)
		}
		text("owner")
		text("false")
		number(-1)
		b.WriteByte(offsetState)
		b.Write(make([]byte, 8))
	}
	b.WriteString("PGDMP")
	b.Write([]byte{1, minor, 0, 4, 8, 1})
	if minor >= 15 {
		b.WriteByte(0)
	} else {
		number(0)
	}
	for range 7 {
		number(1)
	}
	text("olivares")
	text("18.6")
	text("18.6")
	number(entries + 1)
	entry(entries+1, "ENCODING", "ENCODING", "SET client_encoding = 'UTF8';\n", "", "")
	for id := 1; id <= entries; id++ {
		entry(id, name, "TABLE DATA", "", "COPY public."+name+" (workspace_ref, root_path) FROM stdin;\n", "public")
	}
	b.WriteByte(1)
	number(1)
	number(len(rows))
	b.WriteString(rows)
	number(0)
	return b.Bytes()
}

// pg_dump --compress=zstd:long asks the reader for a window of 128 MiB.
func TestADumpWithALongZstdWindowIsRead(t *testing.T) {
	const rows = "wsp_a\t/srv\n\\.\n\n\n"
	frame := append([]byte{0x28, 0xb5, 0x2f, 0xfd, 0, (27 - 10) << 3, byte(len(rows)<<3 | 1), 0, 0}, rows...) // one block, not compressed
	dump := pgArchiveOf(16, sessions.BackupFolderTable, 1, string(frame))
	dump[len("PGDMP")+6] = pgCompressZstd
	folders, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, dump))
	if err != nil || len(folders) != 1 || folders[0].RootPath != "/srv" {
		t.Fatalf("the registered folders are %+v, %v", folders, err)
	}
}

// pg_dump --quote-all-identifiers writes the names in the COPY statement in quotes.
func TestADumpWithQuotedNamesIsRead(t *testing.T) {
	text := func(s string) []byte {
		return append(binary.LittleEndian.AppendUint32([]byte{0}, uint32(len(s))), s...)
	}
	quoted := text(`COPY "public"."sessions_workspace" ("workspace_ref", "root_path") FROM stdin;` + "\n")
	dump := bytes.Replace(pgArchiveOf(16, sessions.BackupFolderTable, 1, "wsp_a\t/srv\n\\.\n\n\n"),
		text("COPY public.sessions_workspace (workspace_ref, root_path) FROM stdin;\n"), quoted, 1)
	if !bytes.Contains(dump, quoted) {
		t.Fatal("the dump has no quoted names")
	}
	folders, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, dump))
	if err != nil || len(folders) != 1 || folders[0].RootPath != "/srv" {
		t.Fatalf("the registered folders are %+v, %v", folders, err)
	}
}

func TestAHostileDumpIsRefusedByItsCause(t *testing.T) {
	const table = "sessions_workspace"
	good := pgArchiveOf(16, table, 1, "wsp_a\t/srv\n\\.\n\n\n")
	if folders, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, good)); err != nil || len(folders) != 1 {
		t.Fatalf("the dump the cases start from: %+v, %v", folders, err)
	}
	at := bytes.Index(good, []byte("TABLE DATA")) - 5
	for name, tc := range map[string]struct {
		content []byte
		want    string
	}{
		"a newer format":           {pgArchiveOf(17, table, 1, ""), "archive format 1.17"},
		"an older format":          {pgArchiveOf(13, table, 1, ""), "archive format 1.13"},
		"a zero byte in a name":    {pgArchiveOf(16, "olv_dr_restore_control_v1\x00x", 1, ""), "zero byte"},
		"a list that is too large": {pgArchiveOf(16, strings.Repeat("a", 60<<10), 150, ""), "larger than 8 MiB"},
		"a text that is too large": {append(append(bytes.Clone(good[:at]), 0, 0, 0, 0, 0x7f), good[at+5:]...), "more than 1048576"},
		"a sign that is none":      {append(append(bytes.Clone(good[:at]), 2), good[at+1:]...), "the sign 2"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := classifyDRPayload(t.Context(), "postgres", dr.MethodPgDump, damaged(t, tc.content), drNoPGRestore)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "backup or restore refused") {
				t.Fatalf("the refusal is %v, want the cause %q", err, tc.want)
			}
		})
	}
	t.Run("the coordination of a restore", func(t *testing.T) {
		_, err := classifyDRPayload(t.Context(), "postgres", dr.MethodPgDump, damaged(t, pgArchiveOf(16, "olv_dr_restore_control_v1", 1, "")), drNoPGRestore)
		if err == nil || !strings.Contains(err.Error(), "operational restore coordination") {
			t.Fatalf("a dump with the coordination of a restore: %v", err)
		}
	})
	t.Run("the coordination of a restore behind an object number", func(t *testing.T) {
		const hidden = "olv_dr_restore_control_v1"
		dump := pgArchiveOf(16, hidden, 1, "")
		name := bytes.Index(dump, []byte(hidden)) - 5 // before it is the number 0: five bytes of its length, and the digit
		dump = append(append(bytes.Clone(dump[:name-6]), "\x00\x0d\x00\x00\x000 COMMENT - x"...), dump[name:]...)
		if err := classifyPGArchive(t.Context(), drNoPGRestore, damaged(t, dump), nil); err == nil || !strings.Contains(err.Error(), "an object number") {
			t.Fatalf("the table passed for a comment: %v", err)
		}
	})
	t.Run("a name with a line break", func(t *testing.T) {
		list, err := listHere(t.Context(), damaged(t, pgArchiveOf(16, "a\n2; 0 0 TABLE public b owner", 1, "")))
		if err != nil || len(tocEntries(list)) != 1 {
			t.Fatalf("one entry became %q, %v", list, err)
		}
	})
	t.Run("the rows twice", func(t *testing.T) {
		if _, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, pgArchiveOf(16, table, 2, ""))); err == nil || !strings.Contains(err.Error(), "more than once") {
			t.Fatalf("two sets of rows: %v", err)
		}
	})
	t.Run("more after its data", func(t *testing.T) {
		if _, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, append(bytes.Clone(good), good...))); err == nil || !strings.Contains(err.Error(), "goes on after its data") {
			t.Fatalf("a dump with another one behind it: %v", err)
		}
	})
	t.Run("the table without its rows", func(t *testing.T) {
		dump := bytes.Replace(good, []byte("\x0a\x00\x00\x00TABLE DATA"), []byte("\x05\x00\x00\x00TABLE"), 1)
		if _, err := pgDumpFolders(t.Context(), drNoPGRestore, damaged(t, dump)); err == nil || !strings.Contains(err.Error(), "without its rows") {
			t.Fatalf("a dump taken without the rows of the registry: %v", err)
		}
	})
	t.Run("too many rows", func(t *testing.T) {
		dump := damaged(t, pgArchiveOf(16, table, 1, strings.Repeat("x", 2000)))
		if err := printPGFolders(t.Context(), drNoPGRestore, dump, &drBoundedBuffer{limit: 1000}); err == nil || !strings.Contains(err.Error(), "exceeds 1000 bytes") {
			t.Fatalf("rows past the limit: %v", err)
		}
	})
	t.Run("a time limit", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		if err := classifyPGArchive(ctx, drNoPGRestore, damaged(t, good), nil); err == nil || !strings.Contains(err.Error(), "time limit") {
			t.Fatalf("a read past its limit: %v", err)
		}
		if _, err := pgDumpFolders(ctx, drNoPGRestore, damaged(t, good)); err == nil || !strings.Contains(err.Error(), "did not finish") {
			t.Fatalf("a read past its limit: %v", err)
		}
	})
}
