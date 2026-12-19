// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/olivaresai/olivares/core/dr"
)

// The scratch folders the engine makes in its backup directory: a backup's (beside the bundle
// it builds), a console restore's, and those of a console PostgreSQL restore, which runs the
// restore command in this process (cmd/olivares dr_console.go). The administrator may point the
// backup directory at a folder that other backups share, so their names start with olivares-dr-,
// which nobody else uses, and the sweep takes those alone: a folder such as manifest-20261217 may
// be someone else's, and what an engine before 1.0.4 left (manifest-*, host-trees-*,
// dr-restore-*) stays for the administrator to delete. None ends in .drbundle and none is a
// file, so the Backups list never shows one (listBundleFiles).
const (
	drManifestScratchPrefix  = "olivares-dr-manifest-"
	drHostTreesScratchPrefix = "olivares-dr-host-trees-"
	drRestoreScratchPrefix   = "olivares-dr-restore-"
)

var drBackupDirScratchPrefixes = []string{
	drManifestScratchPrefix, drHostTreesScratchPrefix, drRestoreScratchPrefix, "olivares-dr-console-pg-",
}

// sweepBackupDirScratch removes the scratch folders an engine that crashed left in its backup
// directory: no process holds them any more (dr.RemoveScratchLeftBehind).
func sweepBackupDirScratch(backupDir string) {
	dr.RemoveScratchLeftBehind(backupDir, drBackupDirScratchPrefixes...)
}

// restoreScratchDir is where a restore the engine runs makes its working folder when the
// engine's TMPDIR is not set: the folder that holds the bundle, the backup directory, where an
// upload lands (handleRestoreUpload) and the engine writes its backups and their scratch. It is
// never made: a backup disk that is not mounted gives no folder under its mount point.
func restoreScratchDir(bundlePath string) string {
	return filepath.Dir(bundlePath)
}

// consoleRestoreNeed is what a console restore writes in its working folder: the bundle
// unpacked (its members are sealed, so about the bundle's size) and the copy of its store that
// the ledger check opens. The manifest, the bundle's first entry, gives the store's size.
func consoleRestoreNeed(bundlePath string) (uint64, error) {
	f, err := os.Open(bundlePath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	m, err := dr.ReadBundleManifest(f, false)
	if err != nil {
		return 0, fmt.Errorf("extract bundle: %w", err)
	}
	return uint64(info.Size()) + uint64(max(m.Store.SizeBytes, 0)), nil
}
