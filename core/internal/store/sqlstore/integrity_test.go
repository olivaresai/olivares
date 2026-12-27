// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// openIntegrityStore is a store in a file of its own, opened as the server opens it.
func openIntegrityStore(t *testing.T) (*sqlStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "olivares.db")
	st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st.(*sqlStore), path
}

// damageDatabaseFile puts zeros over one page of a table of its own, so the server that has the
// file open keeps working and answers its pings: only reading the whole file finds it.
func damageDatabaseFile(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() //nolint:errcheck // test
	db.SetMaxOpenConns(1)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec("CREATE TABLE damaged_probe (id INTEGER PRIMARY KEY, body TEXT NOT NULL)")
	for i := range 200 {
		exec("INSERT INTO damaged_probe (body) VALUES (?)", fmt.Sprintf("%d %s", i, strings.Repeat("x", 400)))
	}
	var root, size, busy, logged, moved int64
	if err := db.QueryRow("SELECT rootpage FROM sqlite_master WHERE name = 'damaged_probe'").Scan(&root); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA page_size").Scan(&size); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &moved); err != nil || busy != 0 {
		t.Fatalf("empty the write-ahead log: busy=%d, %v", busy, err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(make([]byte, size), (root-1)*size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// A database whose file is damaged answers a ping and opens every page that does not read the
// damaged part. The check reads the whole file and keeps what it found.
func TestCheckIntegrityFindsADamagedFile(t *testing.T) {
	ctx := context.Background()
	s, path := openIntegrityStore(t)
	if last, ok := s.Integrity(); !ok || !last.CheckedAt.IsZero() || last.Damage != "" {
		t.Fatalf("before the first check = %+v, %t; want no verdict", last, ok)
	}
	if err := s.CheckIntegrity(ctx); err != nil {
		t.Fatal(err)
	}
	intact, _ := s.Integrity()
	if intact.CheckedAt.IsZero() || intact.Damage != "" {
		t.Fatalf("an intact file = %+v; want it checked and no damage", intact)
	}

	damageDatabaseFile(t, path)
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("the damaged database does not answer a ping (%v): this test proves nothing", err)
	}
	if err := s.CheckIntegrity(ctx); err != nil {
		t.Fatalf("damage is a finding, not an error: %v", err)
	}
	damaged, _ := s.Integrity()
	if damaged.Damage == "" || damaged.CheckedAt.Before(intact.CheckedAt) {
		t.Fatalf("a damaged file = %+v; want what the check found", damaged)
	}
}

// A file cut short, or whose header is gone, cannot be checked by SQLite at all: that is damage,
// never «could not look».
func TestReadSQLiteDamageOfAFileSQLiteCannotRead(t *testing.T) {
	s, path := openIntegrityStore(t)
	// Closing the store moves the write-ahead log into the file: before that the file can be one
	// page long, and half of it still passes for an empty database.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	header := append(make([]byte, 100), whole[100:]...)
	for name, body := range map[string][]byte{"cut short": whole[:len(whole)/2], "no header": header} {
		copied := filepath.Join(t.TempDir(), "copy.db")
		if err := os.WriteFile(copied, body, 0o600); err != nil {
			t.Fatal(err)
		}
		if damage, err := readSQLiteDamage(context.Background(), copied); err != nil || damage == "" {
			t.Errorf("%s: damage = %q, %v; want damage", name, damage, err)
		}
	}
	missing := filepath.Join(t.TempDir(), "none.db")
	if damage, err := readSQLiteDamage(context.Background(), missing); err == nil || damage != "" {
		t.Errorf("a file that is not there = %q, %v; want an error and no verdict", damage, err)
	}
}

type codedError int

func (e codedError) Error() string { return fmt.Sprintf("coded error %d", int(e)) }
func (e codedError) Code() int     { return int(e) }

// A statement that met damage asks for a check and is no verdict; the next check decides.
func TestDamageMetByAStatementAsksForACheck(t *testing.T) {
	ctx := context.Background()
	s, _ := openIntegrityStore(t)
	view := func(result error) {
		t.Helper()
		if err := s.AuthView(ctx, func(store.AuthScope) error { return result }); !errors.Is(err, result) {
			t.Fatalf("view = %v, want %v", err, result)
		}
	}
	const busy, corrupt, corruptIndex = codedError(5), codedError(11), codedError(11 | 3<<8)
	view(busy)
	if last, _ := s.Integrity(); last.Suspected != "" {
		t.Fatalf("a busy database was taken for a damaged one: %+v", last)
	}
	for _, met := range []error{corrupt, fmt.Errorf("list the sessions: %w", corruptIndex)} {
		view(met)
		last, _ := s.Integrity()
		if last.Suspected != met.Error() || last.Damage != "" {
			t.Fatalf("after %v = %+v; want it suspected and no verdict", met, last)
		}
		if err := s.CheckIntegrity(ctx); err != nil {
			t.Fatal(err)
		}
		if last, _ := s.Integrity(); last.Suspected != "" || last.Damage != "" {
			t.Fatalf("the check of an intact file left %+v", last)
		}
	}
}

// An erasure empties the write-ahead log and a restore replaces the file: neither can wait
// minutes for a check, so the check that runs ends and none starts meanwhile.
func TestIntegrityCheckGivesWayToWorkOnTheFile(t *testing.T) {
	ctx := context.Background()
	s, _ := openIntegrityStore(t)

	left := make(chan struct{})
	s.integrity.done, s.integrity.stop = left, func() { close(left) }
	release := s.holdIntegrityCheck()
	select {
	case <-left:
	default:
		t.Fatal("the check that runs was not stopped")
	}
	s.integrity.done, s.integrity.stop = nil, nil
	if err := s.CheckIntegrity(ctx); !errors.Is(err, store.ErrIntegrityCheckStopped) {
		t.Fatalf("a check beside the held file = %v, want %v", err, store.ErrIntegrityCheckStopped)
	}
	release()
	if err := s.CheckIntegrity(ctx); err != nil {
		t.Fatalf("a check after the release: %v", err)
	}
	if err := s.SettleErasedSpace(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckIntegrity(ctx); err != nil {
		t.Fatalf("a check after an erasure: %v", err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	before, _ := s.Integrity()
	if err := s.CheckIntegrity(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("a check of a server that stops = %v, want canceled", err)
	}
	if after, _ := s.Integrity(); after != before {
		t.Fatalf("a check that did not end changed the result: %+v, was %+v", after, before)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckIntegrity(ctx); !errors.Is(err, store.ErrIntegrityCheckStopped) {
		t.Fatalf("a check of a closed store = %v, want %v", err, store.ErrIntegrityCheckStopped)
	}
}

// A database in memory has no file to read, so nothing claims it was checked.
func TestIntegrityOfADatabaseInMemory(t *testing.T) {
	st, err := Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test
	checker := st.(store.IntegrityChecker)
	if err := checker.CheckIntegrity(context.Background()); err != nil {
		t.Fatal(err)
	}
	if last, ok := checker.Integrity(); ok {
		t.Fatalf("a database in memory reported %+v", last)
	}
}
