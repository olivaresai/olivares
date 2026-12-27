// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

var _ store.IntegrityChecker = (*sqlStore)(nil)

// integrityFindings is how many lines of the check are kept: SQLite writes up to a hundred, and
// the first ones already say that the file is damaged and where.
const integrityFindings = 5

// integrityWatch is what the store knows about damage to its file, and the check that runs.
type integrityWatch struct {
	mu   sync.Mutex
	last store.Integrity
	// stop and done belong to the check that runs; nil when none does.
	stop context.CancelFunc
	done chan struct{}
	// held counts the work a check may not overlap.
	held int
}

// Integrity implements store.IntegrityChecker.
func (s *sqlStore) Integrity() (store.Integrity, bool) {
	if s.sqliteFile == "" {
		return store.Integrity{}, false
	}
	s.integrity.mu.Lock()
	defer s.integrity.mu.Unlock()
	return s.integrity.last, true
}

// CheckIntegrity implements store.IntegrityChecker. It reads the file through a connection of
// its own, read-only: the store has one connection, and reading a large file takes minutes.
func (s *sqlStore) CheckIntegrity(ctx context.Context) error {
	if s.sqliteFile == "" {
		return nil
	}
	w := &s.integrity
	w.mu.Lock()
	if w.held > 0 || w.done != nil {
		w.mu.Unlock()
		return store.ErrIntegrityCheckStopped
	}
	checkCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	w.stop, w.done = stop, done
	w.mu.Unlock()

	damage, err := readSQLiteDamage(checkCtx, s.sqliteFile)
	stopped := checkCtx.Err() != nil
	stop()

	w.mu.Lock()
	defer w.mu.Unlock()
	w.stop, w.done = nil, nil
	close(done)
	switch {
	case stopped && ctx.Err() == nil:
		return store.ErrIntegrityCheckStopped
	case stopped:
		return ctx.Err()
	case err != nil:
		return fmt.Errorf("sqlstore: read the whole database file: %w", err)
	}
	w.last = store.Integrity{CheckedAt: time.Now().UTC(), Damage: damage}
	return nil
}

// holdIntegrityCheck ends the check that runs, waits until it has left the file, and keeps
// another from starting until release: an erasure cannot empty the write-ahead log while
// something reads the database, and a restore replaces the file.
func (s *sqlStore) holdIntegrityCheck() (release func()) {
	w := &s.integrity
	w.mu.Lock()
	w.held++
	done := w.done
	if w.stop != nil {
		w.stop()
	}
	w.mu.Unlock()
	if done != nil {
		<-done
	}
	return func() {
		w.mu.Lock()
		w.held--
		w.mu.Unlock()
	}
}

// noteDamage keeps the error of a statement that met damage, so the file is read again without
// waiting for the next daily check. It decides nothing about the file: a callback can return the
// error of another database it opened.
func (s *sqlStore) noteDamage(err error) {
	if err == nil || s.sqliteFile == "" || !isSQLiteDamageErr(err) {
		return
	}
	s.integrity.mu.Lock()
	defer s.integrity.mu.Unlock()
	if s.integrity.last.Damage == "" && s.integrity.last.Suspected == "" {
		s.integrity.last.Suspected = err.Error()
	}
}

// readSQLiteDamage runs SQLite's own check over the file at path and returns the first lines it
// reports, or nothing for an intact file. A file so damaged that SQLite cannot end the check is
// damaged too. The check is one row, so its whole work is one step, which ending ctx interrupts.
func readSQLiteDamage(ctx context.Context, path string) (string, error) {
	db, err := sql.Open("sqlite", sqliteReadOnlyPreflightDSN(path))
	if err != nil {
		return "", err
	}
	defer db.Close() //nolint:errcheck // read-only use; nothing to flush
	db.SetMaxOpenConns(1)
	var report string
	err = db.QueryRowContext(ctx, "SELECT group_concat(integrity_check, char(10)) FROM pragma_integrity_check").Scan(&report)
	switch {
	case err != nil && ctx.Err() == nil && isSQLiteDamageErr(err):
		return err.Error(), nil
	case err != nil:
		return "", err
	case report == "ok":
		return "", nil
	}
	lines := strings.Split(report, "\n")
	return strings.Join(lines[:min(len(lines), integrityFindings)], "; "), nil
}

// isSQLiteDamageErr reports that SQLite found the file damaged: SQLITE_CORRUPT (11), or
// SQLITE_NOTADB (26) when what it read is not a database at all. The extended codes keep the
// primary one in the low byte, as isSQLiteBusyErr reads them.
func isSQLiteDamageErr(err error) bool {
	var coded interface{ Code() int }
	if !errors.As(err, &coded) {
		return false
	}
	c := coded.Code() & 0xff
	return c == 11 || c == 26
}
