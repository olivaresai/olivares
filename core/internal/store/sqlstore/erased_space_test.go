// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

// erasedText is what a person wrote and an erasure deletes: no other row of the fixture has it.
const erasedText = "Maria keeps the blue notebook behind the third shelf"

// sqliteFilesHold reports which files of the database at path hold text, by their raw bytes: the
// reader the erasure is for does not ask SQLite.
func sqliteFilesHold(t *testing.T, path, text string) []string {
	t.Helper()
	var holding []string
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		raw, err := os.ReadFile(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(text)) {
			holding = append(holding, "db"+suffix)
		}
	}
	return holding
}

// deletedWithoutTrace makes a database as an earlier version of the store leaves one: rows
// deleted by a connection that does not clear them. It returns its path and the live rows.
func deletedWithoutTrace(t *testing.T) (path string, live int) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "olivares.db")
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=secure_delete(0)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck
	db.SetMaxOpenConns(1)
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := db.Exec(statement, args...); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	exec("CREATE TABLE memories (id TEXT PRIMARY KEY, body TEXT NOT NULL)")
	for i := range 400 {
		body := fmt.Sprintf("memory %d: %s", i, strings.Repeat("the weekly report is due on Friday. ", 20))
		if i%40 == 7 {
			body = fmt.Sprintf("memory %d: %s", i, erasedText)
		} else {
			live++
		}
		exec("INSERT INTO memories (id, body) VALUES (?, ?)", fmt.Sprintf("m-%04d", i), body)
	}
	exec("DELETE FROM memories WHERE body LIKE '%'||?||'%'", erasedText)
	if holding := sqliteFilesHold(t, path, erasedText); len(holding) == 0 {
		t.Fatal("the fixture's files hold nothing of the deleted rows: this test proves nothing")
	}
	return path, live
}

// serving is a store over the database at path, with the connection every store has.
func serving(t *testing.T, path string) *sqlStore {
	t.Helper()
	db, err := openSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &sqlStore{engine: store.EngineSQLite, db: db}
}

// TestReclaimErasedSpaceClearsTheDatabaseFiles: rows deleted by an earlier version stay readable
// in the database's files, also once a store that clears what it deletes has opened them.
// Reclaiming takes them out of every file, keeps every live row and gives the connection back as
// it was.
func TestReclaimErasedSpaceClearsTheDatabaseFiles(t *testing.T) {
	ctx := context.Background()
	path, live := deletedWithoutTrace(t)
	s := serving(t, path)
	if len(sqliteFilesHold(t, path, erasedText)) == 0 {
		t.Fatal("opening the store already cleared the files: this test proves nothing")
	}
	if err := s.ErasedSpaceRoom(ctx); err != nil {
		t.Fatalf("a disk with room was refused: %v", err)
	}
	if err := s.ReclaimErasedSpace(ctx); err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if holding := sqliteFilesHold(t, path, erasedText); len(holding) != 0 {
		t.Fatalf("the erased text is still in %v", holding)
	}

	var rows int
	if err := s.db.QueryRow("SELECT count(*) FROM memories").Scan(&rows); err != nil || rows != live {
		t.Fatalf("live rows after the reclaim = %d (%v), want %d", rows, err, live)
	}
	assertPragma(ctx, t, s.db, "integrity_check", "ok")
	assertPragma(ctx, t, s.db, "temp_store", "2")
	assertPragma(ctx, t, s.db, "secure_delete", "1")
	assertPragma(ctx, t, s.db, "journal_mode", "wal")
	// The directory of SQLite's temporary files is the whole process's.
	var dir string
	if err := s.db.QueryRow("PRAGMA temp_store_directory").Scan(&dir); !errors.Is(err, sql.ErrNoRows) && dir != "" {
		t.Errorf("SQLite's temporary directory is left at %q (%v)", dir, err)
	}
	left, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range left {
		if !strings.HasPrefix(f.Name(), filepath.Base(path)) {
			t.Errorf("the reclaim left %s beside the database", f.Name())
		}
	}
}

// TestSettleErasedSpaceClearsARowJustDeleted: a row the store itself deletes is still in the
// database file, as it was, and in the write-ahead log, until the log is emptied.
func TestSettleErasedSpaceClearsARowJustDeleted(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "olivares.db")
	s := serving(t, path)
	for _, statement := range []string{
		"CREATE TABLE keys (id TEXT PRIMARY KEY, subject TEXT NOT NULL)",
		"INSERT INTO keys VALUES ('k-1', '" + erasedText + "'), ('k-2', 'another person')",
	} {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SettleErasedSpace(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM keys WHERE id = 'k-1'"); err != nil {
		t.Fatal(err)
	}
	if holding := sqliteFilesHold(t, path, erasedText); len(holding) == 0 {
		t.Fatal("the deletion alone cleared the files: this test proves nothing")
	}
	if err := s.SettleErasedSpace(ctx); err != nil {
		t.Fatalf("settle: %v", err)
	}
	if holding := sqliteFilesHold(t, path, erasedText); len(holding) != 0 {
		t.Fatalf("the deleted row is still in %v", holding)
	}
	if holding := sqliteFilesHold(t, path, "another person"); len(holding) == 0 {
		t.Fatal("the row beside it is gone")
	}
}

// TestReclaimErasedSpaceSaysWhoKeepsTheOldPages: while something else reads the database as it
// was, its old pages cannot leave the files. The reclaim says so, and works once that ends.
func TestReclaimErasedSpaceSaysWhoKeepsTheOldPages(t *testing.T) {
	ctx := context.Background()
	path, _ := deletedWithoutTrace(t)
	s := serving(t, path)
	if _, err := s.db.Exec("PRAGMA busy_timeout = 50"); err != nil {
		t.Fatal(err)
	}
	backup, err := sql.Open("sqlite", path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close() //nolint:errcheck
	reading, err := backup.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := reading.QueryRow("SELECT count(*) FROM memories").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := s.ReclaimErasedSpace(ctx); err == nil || !strings.Contains(err.Error(), "something else is reading the database") {
		t.Fatalf("reclaim beside a reader = %v, want the reader named", err)
	}
	if err := reading.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := s.ReclaimErasedSpace(ctx); err != nil {
		t.Fatalf("reclaim once the reader ended: %v", err)
	}
	if holding := sqliteFilesHold(t, path, erasedText); len(holding) != 0 {
		t.Fatalf("the erased text is still in %v", holding)
	}
}

// TestReclaimErasedSpaceAsksForRoomFirst: a file system without room for the copy is named with
// what it lacks, and nothing is written.
func TestReclaimErasedSpaceAsksForRoomFirst(t *testing.T) {
	ctx := context.Background()
	path, _ := deletedWithoutTrace(t)
	s := serving(t, path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var asked []dr.RoomNeed
	was := erasedSpaceRoom
	t.Cleanup(func() { erasedSpaceRoom = was })
	erasedSpaceRoom = func(needs []dr.RoomNeed) error {
		asked = append(asked, needs...)
		return &dr.NoRoomError{Short: []dr.RoomShortfall{{
			FS: dr.RoomFilesystem{MountPoint: "/var/lib", Avail: 4096}, NeedBytes: uint64(needs[0].Bytes), BytesShort: true,
		}}}
	}
	for name, call := range map[string]func(context.Context) error{
		"asking for room": s.ErasedSpaceRoom, "reclaiming": s.ReclaimErasedSpace,
	} {
		err := call(ctx)
		if err == nil {
			t.Fatalf("%s on a full disk was not refused", name)
		}
		for _, part := range []string{"/var/lib", "4096", fmt.Sprint(asked[0].Bytes), "try again"} {
			if !strings.Contains(err.Error(), part) {
				t.Errorf("%s: %q does not say %q", name, err, part)
			}
		}
	}
	if asked[0].Path != filepath.Dir(path) {
		t.Errorf("room was asked for %q, want the database's directory", asked[0].Path)
	}
	// The copy is the pages in use, once in the temporary file and once in the write-ahead log.
	if low, high := int64(len(before)), 3*int64(len(before)); asked[0].Bytes < low || asked[0].Bytes > high {
		t.Errorf("room asked = %d bytes for a database of %d, want about twice as much", asked[0].Bytes, len(before))
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("a refused reclaim changed the database (%v)", err)
	}
}

// TestReclaimErasedSpaceWithoutAFileOfItsOwn: a database in memory keeps its rows, and a store
// whose server owns the files is not asked anything.
func TestReclaimErasedSpaceWithoutAFileOfItsOwn(t *testing.T) {
	ctx := context.Background()
	memory := serving(t, ":memory:")
	if _, err := memory.db.Exec("CREATE TABLE t (v TEXT); INSERT INTO t VALUES ('kept')"); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]*sqlStore{"in memory": memory, "PostgreSQL": {engine: store.EnginePostgres}} {
		for step, call := range map[string]func(context.Context) error{
			"room": s.ErasedSpaceRoom, "reclaim": s.ReclaimErasedSpace, "settle": s.SettleErasedSpace,
		} {
			if err := call(ctx); err != nil {
				t.Errorf("%s, %s: %v", name, step, err)
			}
		}
	}
	var v string
	if err := memory.db.QueryRow("SELECT v FROM t").Scan(&v); err != nil || v != "kept" {
		t.Fatalf("the database in memory lost its row: %q, %v", v, err)
	}
}
