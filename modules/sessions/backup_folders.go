// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// BackupFolder is a registered folder as the disaster-recovery backup reads it.
type BackupFolder struct {
	// Ref is the folder's registry reference, a stable unique token.
	Ref string
	// RootPath is the canonical host path the folder was registered with.
	RootPath string
	// Backup is false for a folder registered with backup: false (a scratch folder);
	// a row that never set it is backed up.
	Backup bool
}

// The folder registry as a reader of a PostgreSQL dump finds it: the table, and the
// columns BackupFolderFrom takes. The dump holds the registry as this table's rows,
// so that reader does not run the query below.
const (
	BackupFolderTable        = workspaceTable
	BackupFolderRefColumn    = colWsRef
	BackupFolderRootColumn   = colWsRootPath
	BackupFolderBackupColumn = colWsBackup
)

// The provider accounts as a restore reads them from the store it is about to replace:
// the table, the column naming the execution environment an account is bound to, and the
// state of an account that no longer counts (dr restore, dr_environment.go).
const (
	ProviderAccountTable             = providerProfileTable
	ProviderAccountEnvironmentColumn = colPPEnvRef
	ProviderAccountStateColumn       = colPPState
	ProviderAccountRetiredState      = ProfileRetired
)

// BackupFolderFrom is the folder of one registry row. A row that never set backup
// (NULL, or a store without the column) is backed up, as the API documents.
func BackupFolderFrom(ref, rootPath string, backup sql.NullBool) BackupFolder {
	return BackupFolder{Ref: ref, RootPath: rootPath, Backup: !backup.Valid || backup.Bool}
}

// ListBackupFolders reads every registered folder, whatever its tenant or state, from
// a SQLite store snapshot. A disabled folder still holds a person's files. A
// snapshot without the folder registry has no folders.
func ListBackupFolders(ctx context.Context, snapshot *sql.DB) ([]BackupFolder, error) {
	// A store written by an older binary has no backup column yet, and the snapshot is
	// read-only, so it cannot be migrated first: read the column only where it exists.
	// Absent reads as NULL, which is backed up, as the API documents.
	backupCol := "NULL"
	var present int
	if err := snapshot.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info(?) WHERE name = ?", workspaceTable, colWsBackup).Scan(&present); err != nil {
		return nil, fmt.Errorf("read registered folders: %w", err)
	}
	if present > 0 {
		backupCol = colWsBackup
	}
	rows, err := snapshot.QueryContext(ctx, "SELECT "+colWsRef+", "+colWsRootPath+", "+backupCol+" FROM "+workspaceTable+" ORDER BY "+colWsRef)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return nil, nil
		}
		return nil, fmt.Errorf("read registered folders: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []BackupFolder
	for rows.Next() {
		var ref, root string
		var backup sql.NullBool
		if err := rows.Scan(&ref, &root, &backup); err != nil {
			return nil, fmt.Errorf("read registered folders: %w", err)
		}
		out = append(out, BackupFolderFrom(ref, root, backup))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read registered folders: %w", err)
	}
	return out, nil
}
