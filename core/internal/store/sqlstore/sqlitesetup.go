// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/olivaresai/olivares/core/dr/opgate"
)

// sqliteSetupWait bounds how long an open waits for another process that is making the same
// store. A first start takes seconds, and tens of seconds on a loaded host. A variable so a
// test can shorten it.
var sqliteSetupWait = 2 * time.Minute

// lockSQLiteSetup keeps two processes from making one SQLite store at the same time, which is
// what the migration advisory lock does on PostgreSQL: SQLite serializes their transactions,
// not the first start they are part of, so each found the other's half-made schema or a locked
// database. It waits while another process makes the store of target, then returns the release
// of the lock when the store is still to be made, and nothing to release when it is there: a
// store that exists is opened as before, by any number of processes.
//
// The lock is an flock on the store's directory. It leaves no file in the data directory, and
// the kernel drops it when its holder dies. It is not on the database file: closing any
// descriptor of that file drops the locks SQLite holds on it in this process. The restore
// control's lock (opgate) cannot serve: every boot holds it shared for its whole start.
//
// ponytail: a first start that dies half-way leaves a file with content, so the starts after
// it are not serialized, as an upgrade of an existing store is not.
func lockSQLiteSetup(ctx context.Context, target opgate.SQLiteTarget) (release func(), err error) {
	release = func() {}
	path := target.CanonicalPath()
	if target.Memory() || path == "" {
		return release, nil
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		// The open of the store says what is wrong with its directory.
		slog.DebugContext(ctx, "sqlstore: the store's directory is not locked for its setup", "error", err)
		return release, nil
	}
	defer func() {
		if err != nil {
			_ = dir.Close()
		}
	}()
	waited := time.NewTimer(sqliteSetupWait)
	defer waited.Stop()
	for {
		held, lerr := tryLockDir(dir)
		if lerr != nil {
			// A file system without flock (some network ones): the store opens as it did.
			slog.DebugContext(ctx, "sqlstore: the store's directory is not locked for its setup", "error", lerr)
			_ = dir.Close()
			return release, nil
		}
		if held {
			break
		}
		select {
		case <-ctx.Done():
			return release, fmt.Errorf("sqlstore: another command is setting up the data directory %s: %w", dir.Name(), ctx.Err())
		case <-waited.C:
			return release, fmt.Errorf("sqlstore: another command is setting up the data directory %s and has not finished in %s; run this command again when it has", dir.Name(), sqliteSetupWait)
		case <-time.After(50 * time.Millisecond):
		}
	}
	release = func() { _ = dir.Close() } // closing the descriptor drops its flock
	if info, serr := os.Stat(path); serr == nil && info.Size() > 0 {
		release()
		return func() {}, nil
	}
	return release, nil
}
