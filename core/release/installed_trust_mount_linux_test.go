// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsMountRootTellsAMountPointFromADirectory(t *testing.T) {
	if got, err := isMountRoot("/proc"); err != nil || !got {
		t.Errorf("/proc is the root of a mount, got %v (err %v)", got, err)
	}
	dir := filepath.Join(t.TempDir(), "trust")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := isMountRoot(dir); err != nil || got {
		t.Errorf("a directory made inside another is not a mount point, got %v (err %v)", got, err)
	}
	if got, err := isMountRoot(filepath.Join(dir, "absent")); err != nil || got {
		t.Errorf("an absent directory is not a mount point, got %v (err %v)", got, err)
	}
}
