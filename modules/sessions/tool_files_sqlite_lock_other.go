// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !linux

package sessions

import (
	"errors"
	"os"
)

// lockSQLiteStore: off Linux no lock keeps every other connection from a store on its open
// file description, so a store is not masked there.
func lockSQLiteStore(*os.File) error {
	return errors.New("a SQLite database cannot be locked on its open file description on this system")
}
