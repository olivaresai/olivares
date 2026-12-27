// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
)

var _ store.ErasedSpaceReclaimer = (*sqlStore)(nil)

// erasedSpaceRoom asks the file systems for the room a rewrite needs. A variable so a test can
// stand for a full disk.
var erasedSpaceRoom = dr.CheckRestoreRoom

// ErasedSpaceRoom implements store.ErasedSpaceReclaimer.
func (s *sqlStore) ErasedSpaceRoom(ctx context.Context) error {
	return s.withSQLiteFile(ctx, func(conn *sql.Conn, path string) error {
		return roomToRewriteSQLite(ctx, conn, path)
	})
}

// ReclaimErasedSpace implements store.ErasedSpaceReclaimer.
func (s *sqlStore) ReclaimErasedSpace(ctx context.Context) error {
	defer s.holdIntegrityCheck()()
	return s.withSQLiteFile(ctx, func(conn *sql.Conn, path string) error {
		if err := roomToRewriteSQLite(ctx, conn, path); err != nil {
			return err
		}
		if err := vacuumBeside(ctx, conn, filepath.Dir(path)); err != nil {
			return fmt.Errorf("the database could not be written again without what was erased from it: %w", err)
		}
		return emptySQLiteLog(ctx, conn)
	})
}

// SettleErasedSpace implements store.ErasedSpaceReclaimer.
func (s *sqlStore) SettleErasedSpace(ctx context.Context) error {
	defer s.holdIntegrityCheck()()
	return s.withSQLiteFile(ctx, func(conn *sql.Conn, _ string) error {
		return emptySQLiteLog(ctx, conn)
	})
}

// withSQLiteFile runs fn on the store's one connection with the path of its database file. It does
// nothing for PostgreSQL, whose server owns the files, or for a database held in memory, which has none.
func (s *sqlStore) withSQLiteFile(ctx context.Context, fn func(conn *sql.Conn, path string) error) error {
	if s.engine != store.EngineSQLite {
		return nil
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("sqlstore: reserve the database: %w", err)
	}
	defer conn.Close() //nolint:errcheck // gives the connection back to the pool
	var path string
	if err := conn.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path); err != nil {
		return fmt.Errorf("sqlstore: locate the database file: %w", err)
	}
	if path == "" {
		return nil
	}
	return fn(conn, path)
}

// roomToRewriteSQLite refuses when the file system of the database has no room for a VACUUM: the
// temporary copy of the pages in use, and the same pages again in the write-ahead log, each with
// the header the log gives it.
func roomToRewriteSQLite(ctx context.Context, conn *sql.Conn, path string) error {
	var pages, free, size int64
	for _, p := range []struct {
		pragma string
		into   *int64
	}{{"page_count", &pages}, {"freelist_count", &free}, {"page_size", &size}} {
		if err := conn.QueryRowContext(ctx, "PRAGMA "+p.pragma).Scan(p.into); err != nil {
			return fmt.Errorf("sqlstore: read the database's %s: %w", p.pragma, err)
		}
	}
	const logHeader = 24
	err := erasedSpaceRoom([]dr.RoomNeed{{
		What: "the database", Path: filepath.Dir(path), Bytes: 2 * (pages - free) * (size + logHeader),
	}})
	var short *dr.NoRoomError
	if errors.As(err, &short) && len(short.Short) > 0 {
		s := short.Short[0]
		return fmt.Errorf("the file system mounted at %s has no room to write the database again without what is erased from it: "+
			"it needs %d bytes free there for a moment and %d are; free that much space, then try again",
			s.FS.MountPoint, s.NeedBytes, s.FS.Avail)
	}
	return err
}

// vacuumBeside runs VACUUM with its temporary copy in dir. The store keeps SQLite's temporary
// storage in memory, because a confined engine may not write the system's temporary directory; this
// copy is as large as the database, so it goes beside the database, on the disk that already holds
// it. SQLite unlinks the file as it opens it, so a stop halfway leaves nothing of it.
func vacuumBeside(ctx context.Context, conn *sql.Conn, dir string) (err error) {
	defer func() {
		// The directory belongs to the process, not to the connection: it is given back whatever
		// happened, also when the caller is gone.
		back := context.WithoutCancel(ctx)
		for _, pragma := range []string{"PRAGMA temp_store = MEMORY", "PRAGMA temp_store_directory = ''"} {
			if _, berr := conn.ExecContext(back, pragma); berr != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w", pragma, berr))
			}
		}
	}()
	directory := "PRAGMA temp_store_directory = '" + strings.ReplaceAll(dir, "'", "''") + "'" // #nosec G202 -- a PRAGMA takes a literal, not a bound parameter; dir is the directory of the store's own database, single quotes doubled
	for _, statement := range []string{directory, "PRAGMA temp_store = FILE", "VACUUM"} {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// emptySQLiteLog moves the write-ahead log into the database file and truncates it: until then the
// file keeps the pages as they were, and the log every image of them since it was last emptied.
func emptySQLiteLog(ctx context.Context, conn *sql.Conn) error {
	var busy, logged, moved int
	if err := conn.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logged, &moved); err != nil {
		return fmt.Errorf("the database's write-ahead log could not be emptied into it: %w", err)
	}
	if busy != 0 {
		return errors.New("something else is reading the database (a backup, or a check of the ledger from the command line), " +
			"and what was erased stays in its files until that ends")
	}
	return nil
}
