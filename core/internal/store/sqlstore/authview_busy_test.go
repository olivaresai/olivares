// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// TestAuthViewReportsABusySQLiteWriterAsUnavailable is the storage half of the
// regression. On SQLite a read view binds its
// tenant by writing the scope table, so it queues behind a writer that holds the
// database; past busy_timeout the driver returns SQLITE_BUSY. That error was handed
// back unclassified, and authentication read an error it could not name as "this
// credential is not valid" (401). It must come back as store.ErrStoreUnavailable,
// which the API answers as a retryable 503, and only for contention: an error the
// callback itself returns stays the callback's own.
func TestAuthViewReportsABusySQLiteWriterAsUnavailable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "busy.db")
	st, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: path}, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// The pool holds one connection, so this applies to every read the store makes.
	// 50 ms instead of the production 5 s keeps the test short; the code path is the
	// same one.
	if _, err := st.(*sqlStore).db.ExecContext(ctx, "PRAGMA busy_timeout=50"); err != nil {
		t.Fatalf("shorten busy_timeout: %v", err)
	}

	// An independent connection plays the writer that holds the database.
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	hold, err := writer.Conn(ctx)
	if err != nil {
		t.Fatalf("writer conn: %v", err)
	}
	t.Cleanup(func() { _ = hold.Close() })
	if _, err := hold.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("hold the writer: %v", err)
	}

	called := false
	err = st.AuthView(ctx, func(store.AuthScope) error { called = true; return nil })
	if err == nil {
		t.Fatal("AuthView succeeded while an independent writer held the database")
	}
	if !errors.Is(err, store.ErrStoreUnavailable) {
		t.Fatalf("AuthView under a busy writer = %v, want it to wrap store.ErrStoreUnavailable", err)
	}
	if called {
		t.Fatal("the callback ran although the view could not begin")
	}

	if _, err := hold.ExecContext(ctx, "ROLLBACK"); err != nil {
		t.Fatalf("release the writer: %v", err)
	}

	// Control: once the writer lets go the same call succeeds, and a callback's own
	// error passes through untouched, not relabeled as an outage.
	if err := st.AuthView(ctx, func(store.AuthScope) error { return nil }); err != nil {
		t.Fatalf("AuthView after the writer released: %v", err)
	}
	own := errors.New("the callback's own answer")
	err = st.AuthView(ctx, func(store.AuthScope) error { return own })
	if !errors.Is(err, own) || errors.Is(err, store.ErrStoreUnavailable) {
		t.Fatalf("callback error = %v, want it unchanged and not store.ErrStoreUnavailable", err)
	}
}
