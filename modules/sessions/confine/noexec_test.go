// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"path/filepath"
	"testing"
)

func TestDirNoExecResolvesMissingChildSubdir(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "tool-tmp", "s-12345")
	if _, err := DirNoExec(missing); err != nil {
		t.Fatalf("DirNoExec(%q) returned unexpected error: %v", missing, err)
	}
}
