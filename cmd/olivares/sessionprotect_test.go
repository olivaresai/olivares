// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The engine started with a relative --data-dir keeps its data directory from every confined
// session, as with the absolute path of the same directory: boot and an administrator's command,
// which reads the flag itself, name the same one.
func TestARelativeDataDirectoryIsProtectedFromSessions(t *testing.T) {
	sandboxHome(t)
	t.Chdir(t.TempDir())
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(wd, "data")
	for _, relative := range []string{"data", "./data", "data/", "x/../data"} {
		if got, want := sessionProtectPaths(relative), sessionProtectPaths(data); !slices.Contains(got, data) || !slices.Equal(got, want) {
			t.Errorf("protected for %q = %q, want %q", relative, got, want)
		}
	}
	if got := sessionProtectPaths(""); slices.Contains(got, wd) {
		t.Errorf("without a data directory the working directory is protected: %q", got)
	}
	prepareCompositionTestBoot(t)
	eng, err := boot(t.Context(), bootConfig{DataDir: "data", Engine: "sqlite", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if eng.dataDir != data {
		t.Errorf("the engine's data directory = %q, want %q", eng.dataDir, data)
	}
}

// A space at either end of the data directory's name is part of the name (OLIVARES_DATA_DIR is taken
// verbatim, and a container's environment file keeps it): the engine keeps its data there, and that
// directory is the one kept from the sessions, not the one without the space.
func TestADataDirectoryWithASpaceInItsNameIsTheOneProtected(t *testing.T) {
	sandboxHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "data ")
	prepareCompositionTestBoot(t)
	eng, err := boot(t.Context(), bootConfig{DataDir: data, Engine: "sqlite", Version: "test", Logger: discardLog()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if eng.dataDir != data {
		t.Errorf("the engine's data directory = %q, want %q", eng.dataDir, data)
	}
	if got := sessionProtectPaths(eng.dataDir); !slices.Contains(got, data) || slices.Contains(got, filepath.Join(root, "data")) {
		t.Errorf("protected = %q, want %q and not the name without the space", got, data)
	}
}

// A relative data directory that cannot be resolved stops the start, and the refusal names it.
func TestAStartWhoseDataDirectoryCannotBeResolvedIsRefused(t *testing.T) {
	sandboxHome(t)
	prepareCompositionTestBoot(t)
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Skip("SKIPPED, not passed: this system keeps a working directory in use: ", err)
	}
	if wd, err := os.Getwd(); err == nil {
		t.Skip("SKIPPED, not passed: this system still names the removed working directory: ", wd)
	}
	eng, err := boot(t.Context(), bootConfig{DataDir: "data", Engine: "sqlite", Version: "test", Logger: discardLog()})
	if err == nil {
		_ = eng.Close()
		t.Fatal("the engine started with a data directory it could not resolve")
	}
	if !strings.Contains(err.Error(), `resolve the data directory "data"`) {
		t.Errorf("the refusal = %q, want it to name the data directory", err)
	}
}
