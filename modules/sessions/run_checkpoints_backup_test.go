// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A checkpoint repository keeps its objects loose, whoever runs git on it: a pack is left out of a backup (a backup
// cannot look inside one to mask it), so the repository's own configuration turns automatic packing off.
func TestACheckpointRepositoryKeepsItsObjectsLoose(t *testing.T) {
	repo, err := ensureCheckpointRepo(context.Background(), t.TempDir())
	if err != nil {
		t.Skipf("no git here: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(repo, "config"))
	if err != nil {
		t.Fatal(err)
	}
	config := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{"[gc] auto = 0", "[maintenance] auto = false"} {
		if !strings.Contains(config, want) {
			t.Errorf("the checkpoint repository's configuration does not say %q:\n%s", want, raw)
		}
	}
}
