// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package store

import (
	"context"
	"errors"
	"time"
)

// Integrity is what a store knows about damage to its database file.
type Integrity struct {
	// CheckedAt is when the last check that read the whole file ended. It is zero until the
	// first one does: the file was not read yet, which says nothing about it.
	CheckedAt time.Time
	// Damage is what that check found, the first lines of it; empty when the file is intact.
	Damage string
	// Suspected is the error of a statement that met damage after that check: the file has to
	// be read again. It is not a verdict, because the error can come from another database.
	Suspected string
}

// ErrIntegrityCheckStopped: the check gave way to work that needs the database file to itself
// (an erasure, a restore, the end of the server). It found nothing out; run it again.
var ErrIntegrityCheckStopped = errors.New("store: the check of the database file was stopped before it ended")

// IntegrityChecker is an OPTIONAL capability of a store that keeps its database in a file of
// its own (SQLite). A database reached over a connection answers a ping while its file is
// damaged, and only reading the file finds that out.
type IntegrityChecker interface {
	// Integrity repeats what the last check found and reads nothing. ok is false for a store
	// with no file of its own: PostgreSQL, whose server keeps the files, or a database in memory.
	Integrity() (last Integrity, ok bool)
	// CheckIntegrity reads the whole file, beside the work of the store, and keeps what it
	// finds for Integrity. Damage is a finding, not an error: an error says the file could not
	// be read to its end, and leaves the last result as it was.
	CheckIntegrity(ctx context.Context) error
}
