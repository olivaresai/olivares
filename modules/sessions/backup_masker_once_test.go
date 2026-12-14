// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // the engine's own SQLite driver

	"github.com/olivaresai/olivares/core/dr"
)

// packed is what the backup's tree packer carries for a file the masker judged: the copy it
// names, what its stream mask writes (read once through the held handle, at the size the
// packer saw), or else the file itself, read through the held handle up to that size.
func packed(t *testing.T, held *os.File, size int64, sub dr.TreeSubstitute) []byte {
	t.Helper()
	if sub.File != "" {
		raw, err := os.ReadFile(sub.File)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if sub.Through != nil {
		var out bytes.Buffer
		if _, err := sub.Through(held, size, &out); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	raw, err := io.ReadAll(io.NewSectionReader(held, 0, size))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A file a running tool writes while the backup takes it: the bundle carries exactly the bytes
// the mask read, never a second read. A value the tool writes into the file after the masker
// judged it is masked as the pack reads it, and is not in what the backup packs.
func TestABackupPacksExactlyTheBytesItScanned(t *testing.T) {
	const value = "ghpWRITTENafterTHEscan0123456789abcdef"
	dir := t.TempDir()
	path := filepath.Join(dir, "log.jsonl")
	clean := `{"line":"` + strings.Repeat("x", len(value)) + `"}` + "\n"
	if err := os.WriteFile(path, []byte(clean), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	info, err := held.Stat()
	if err != nil {
		t.Fatal(err)
	}
	sub, err := NewBackupMasker([][]byte{[]byte(value)}).Copy(path, folderRoot(t, path), filepath.Base(path), held, t.TempDir())
	if err != nil || sub.Omit {
		t.Fatalf("copy = %+v, %v", sub, err)
	}
	// The tool writes the value into the file after the masker read it, before the pack.
	if err := os.WriteFile(path, []byte(`{"line":"`+value+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := packed(t, held, info.Size(), sub); bytes.Contains(got, []byte(value)) {
		t.Fatalf("the backup packs a value written after its scan: %q", got)
	}
}

// A database's side file whose database this backup did not copy (it appeared, or became a
// database, after its own entry was walked) is left out of the bundle and named: a -wal holds
// row data in the clear, and is never packed as it is.
func TestABackupLeavesOutASideFileWhoseDatabaseItDidNotCopy(t *testing.T) {
	const value = "ghpROWinTHElogNOTcopied0123456789abcdef"
	dir := t.TempDir()
	store := filepath.Join(dir, "store.db")
	db, err := sql.Open("sqlite", "file:"+store)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{"PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0",
		"CREATE TABLE part (body TEXT)", "INSERT INTO part VALUES ('" + value + "')"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	wal := store + "-wal"
	held, err := os.Open(wal)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	info, err := held.Stat()
	if err != nil {
		t.Fatal(err)
	}
	// A masker that has not met the database in this walk.
	sub, err := NewBackupMasker([][]byte{[]byte(value)}).Copy(wal, folderRoot(t, wal), filepath.Base(wal), held, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !sub.Omit || sub.Reason == "" {
		if got := packed(t, held, info.Size(), sub); bytes.Contains(got, []byte(value)) {
			t.Fatalf("the backup packs the log of a database it did not copy, with the value in it (%+v)", sub)
		}
		t.Fatalf("the log of a database the backup did not copy is not left out and named: %+v", sub)
	}
}

// A SQLite log or journal with no database beside it holds pages in the clear that no SQL
// read can reach: it is left out of the bundle and named, never packed, masked raw or not.
func TestABackupLeavesOutALoneLogOrJournal(t *testing.T) {
	const value = "ghpROWinALONElog0123456789abcdefghij"
	scratch := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(scratch, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{"PRAGMA journal_mode = WAL", "PRAGMA wal_autocheckpoint = 0",
		"CREATE TABLE part (body TEXT)", "INSERT INTO part VALUES ('" + value + "')"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	logBytes, err := os.ReadFile(filepath.Join(scratch, "live.db-wal"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"lone.db-wal", "lone.db-journal"} {
		path := filepath.Join(dir, name)
		body := logBytes
		if strings.HasSuffix(name, "-journal") {
			// A rollback journal's header, then a page holding the value.
			body = append([]byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}, []byte(strings.Repeat("x", 504)+value)...)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		sub, err := NewBackupMasker([][]byte{[]byte(value)}).Copy(path, folderRoot(t, path), name, held, t.TempDir())
		_ = held.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !sub.Omit || sub.Reason == "" {
			t.Fatalf("the lone %s is packed (%+v), want it left out and named", name, sub)
		}
	}
}

// The case a raw scan cannot see: in a lone journal, the only copy of a value lies across two
// pages, split by the 4-byte pointer that begins an overflow page. Scanned raw, the file holds
// no whole value; read as pages, it does. It is left out and named, never packed.
func TestABackupLeavesOutALoneJournalWhoseValueIsSplitAcrossPages(t *testing.T) {
	const value = "ghpSPLITacrossOVERFLOWpages0123456789"
	const page = 512
	body := []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}
	body = append(body, bytes.Repeat([]byte{0}, page-len(body))...)
	first := append(bytes.Repeat([]byte("x"), page-12), value[:12]...)
	second := append([]byte{0, 0, 0, 7}, value[12:]...)
	second = append(second, bytes.Repeat([]byte("y"), page-len(second))...)
	body = append(append(body, first...), second...)
	if bytes.Contains(body, []byte(value)) {
		t.Fatal("the value lies whole in the journal: the case is not made")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "lone.db-journal")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	sub, err := NewBackupMasker([][]byte{[]byte(value)}).Copy(path, folderRoot(t, path), filepath.Base(path), held, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !sub.Omit || sub.Reason == "" {
		t.Fatalf("a lone journal holding a value split across pages is packed (%+v), want it left out and named", sub)
	}
}

// BackupMasker masks or omits arbitrary JSON \uXXXX escapes (ASCII escapes like \u0046ormTok_...,
// nested \\uXXXX, and non-ASCII surrogate pairs) across plain files, compressed files, and SQLite
// databases so live or unproven tool files never leak escaped secrets into backup bundles.
func TestRV4BackupMaskerJSONUnicodeEscape(t *testing.T) {
	const (
		value     = "FormTok_7Hq2Zx9LmA4wR0"
		escaped   = `\u0046ormTok_7Hq2Zx9LmA4wR0`
		nestedEsc = `\\u0046ormTok_7Hq2Zx9LmA4wR0`
		emojiVal  = "EmojiTok_\U0001F680_9x2ZqA"
		emojiEsc  = `EmojiTok_\uD83D\uDE80_9x2ZqA`
	)
	masker := NewBackupMasker([][]byte{[]byte(value), []byte(emojiVal)})

	t.Run("plain file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "transcript.jsonl")
		body := `{"a":"` + escaped + `","b":"` + nestedEsc + `","c":"` + emojiEsc + `"}` + "\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		info, err := held.Stat()
		if err != nil {
			t.Fatal(err)
		}
		sub, err := masker.Copy(path, folderRoot(t, path), filepath.Base(path), held, t.TempDir())
		if err != nil || sub.Omit {
			t.Fatalf("plain Copy = %+v, %v; want streamed masked copy", sub, err)
		}
		got := packed(t, held, info.Size(), sub)
		for _, leak := range []string{value, escaped, nestedEsc, emojiVal, emojiEsc} {
			if bytes.Contains(got, []byte(leak)) {
				t.Fatalf("backup plain stream leaked %q: %s", leak, got)
			}
		}
	})

	t.Run("sqlite database", func(t *testing.T) {
		dir := t.TempDir()
		dbPath := filepath.Join(dir, "opencode.db")
		db, err := sql.Open("sqlite", "file:"+dbPath)
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		for _, stmt := range []string{
			`CREATE TABLE part(id INTEGER PRIMARY KEY, body TEXT, raw BLOB)`,
			`INSERT INTO part(body, raw) VALUES ('{"tok":"` + escaped + `"}', CAST('{"e":"` + emojiEsc + `"}' AS BLOB))`,
		} {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		info, err := held.Stat()
		if err != nil {
			t.Fatal(err)
		}
		sub, err := masker.Copy(dbPath, folderRoot(t, dbPath), filepath.Base(dbPath), held, t.TempDir())
		if err != nil || sub.Omit || sub.File == "" {
			t.Fatalf("sqlite Copy = %+v, %v; want masked db copy", sub, err)
		}
		got := packed(t, held, info.Size(), sub)
		for _, leak := range []string{value, escaped, emojiVal, emojiEsc} {
			if bytes.Contains(got, []byte(leak)) {
				t.Fatalf("backup SQLite copy leaked %q", leak)
			}
		}
	})

	t.Run("gzip compressed file", func(t *testing.T) {
		dir := t.TempDir()
		gzPath := filepath.Join(dir, "log.jsonl.gz")
		var buf bytes.Buffer
		gw := gzip.NewWriter(&buf)
		if _, err := gw.Write([]byte(`{"tok":"` + escaped + `"}` + "\n")); err != nil {
			t.Fatal(err)
		}
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gzPath, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		held, err := os.Open(gzPath)
		if err != nil {
			t.Fatal(err)
		}
		defer held.Close()
		sub, err := masker.Copy(gzPath, folderRoot(t, gzPath), filepath.Base(gzPath), held, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if !sub.Omit || sub.Reason == "" {
			t.Fatalf("gzip Copy holding JSON \\uXXXX escape = %+v, want omitted with reason", sub)
		}
	})
}
