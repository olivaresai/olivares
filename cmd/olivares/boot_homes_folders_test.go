// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

// boot() creates the data directory's homes folders (profile-homes, tool-logins, and
// session-skill-homes when the skills catalog is composed) with mode 0700 before any child
// starts — including when NoIngest skips runtime Start, and during a full serving boot.
func TestBootCreatesHomesFoldersBeforeAnyChildStarts(t *testing.T) {
	want := []string{sessions.ProfileHomesDirName, sessions.ToolLoginsDirName}
	if skillsHeld {
		want = append(want, sessions.SessionSkillHomesDirName)
	}
	for _, tc := range []struct {
		name     string
		noIngest bool
	}{
		{"before runtime start (NoIngest)", true},
		{"full serving boot", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			prepareCompositionTestBoot(t)
			eng, err := boot(context.Background(), bootConfig{
				DataDir: dir, Engine: "sqlite", Version: "test",
				ServeMode: true, NoIngest: tc.noIngest, Logger: discardLogger(),
			})
			if err != nil {
				t.Fatalf("boot (%s): %v", tc.name, err)
			}
			defer func() { _ = eng.Close() }()
			for _, name := range want {
				p := filepath.Join(dir, name)
				info, err := os.Stat(p)
				if err != nil {
					t.Errorf("%s: homes folder %s was not created by boot(): %v", tc.name, name, err)
					continue
				}
				if !info.IsDir() {
					t.Errorf("%s: %s is not a directory", tc.name, name)
				}
				if perm := info.Mode().Perm(); perm != 0o700 {
					t.Errorf("%s: %s mode = %#o, want 0700", tc.name, name, perm)
				}
			}
		})
	}
}
