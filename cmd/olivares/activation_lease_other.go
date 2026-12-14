// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !unix

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// lockActivationManifest refuses on a platform without the flock lease, as acquireCRLStoreLock
// does: a no-op lock would read as serialized while two writers overwrite each other's manifest.
// The published builds are linux and darwin.
func lockActivationManifest(dataDir string, _ *dataowner.Owner) (*os.File, error) {
	return nil, fmt.Errorf("%w: %s cannot be taken here; the published builds are linux and darwin",
		errActivationLockUnsafe, filepath.Join(dataDir, activationManifestLockFile))
}

// mkdirOwned creates dir; there is no account to give it to on these platforms.
func mkdirOwned(dir string, _ *dataowner.Owner) error { return os.MkdirAll(dir, 0o700) }

// giveDir gives nothing on these platforms.
func giveDir(string, *dataowner.Owner) error { return nil }
