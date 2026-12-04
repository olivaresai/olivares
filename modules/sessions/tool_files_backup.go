// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
)

// What a backup carries in the place of a tool's files (backup_masker.go): a plain file masked as
// it streams into the bundle, through the backup's own read-only handle and with no copy made
// (backup_stream_mask.go); a SQLite database copied into the backup's scratch folder as a
// consistent snapshot and masked there as an ended session's database is. The files of the
// tool's home are never written.

// scratchName is a new name in scratch, for a copy that SQLite creates itself.
func scratchName(scratch, prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return filepath.Join(scratch, prefix+hex.EncodeToString(b)), nil
}
