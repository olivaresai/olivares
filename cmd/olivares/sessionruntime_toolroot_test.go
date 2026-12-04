// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

// TestSessionRuntimeCompositionNamesTheManagedToolRoot: the composition passes the
// sessions module the directory where this server installs the official tools, <data>/tools
// of the engine's own data directory. Without it the server would start and every person's
// terminal would offer no tool, and nothing else would fail.
func TestSessionRuntimeCompositionNamesTheManagedToolRoot(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	m := sessions.New(buildSessionRuntimeOptions(func(string) string { return "" }, nil, data, nil)...)
	if got, want := m.ManagedToolRoot(), filepath.Join(data, "tools"); got != want {
		t.Fatalf("the managed tool root the composition names = %q, want %q", got, want)
	}
	// The control: a module the composition did not build names none.
	if got := sessions.New().ManagedToolRoot(); got != "" {
		t.Fatalf("an unwired module names the managed tool root %q", got)
	}
}
