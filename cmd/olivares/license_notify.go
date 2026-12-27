// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/olivaresai/olivares/core/license/activation"
)

// notifyLicenseChanged publishes no license material. Root path units watch this
// public file because PID 1 must not read the private engine files to arm inotify.
// An existing notification is rewritten in place: closing it raises the event every
// time, where systemd can lose the event of a rename over a file it watches beside
// an absent one (activation.RingInPlace). A missing, linked or foreign file is replaced
// atomically; the public directory's SELinux label is inherited by the staging file,
// including on first activation.
func notifyLicenseChanged(dataDir string) error {
	dir := filepath.Join(dataDir, "public")
	if err := os.Mkdir(dir, 0o755); err != nil && !os.IsExist(err) {
		return fmt.Errorf("license changed but notification directory failed: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("license changed but notification directory failed: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("license changed but public notification directory is unsafe")
	}
	path := filepath.Join(dir, activation.LicenseChangedFile)
	if activation.RingInPlace(path, nil, 0o600) {
		return nil
	}
	if err := writeKeyFile(path, nil, 0o600, true, "license notification"); err != nil {
		return fmt.Errorf("license changed but notification failed: %w", err)
	}
	return nil
}
