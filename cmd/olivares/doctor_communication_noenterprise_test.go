//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDoctorCommunicationKeyringsSilentOnCommunity(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "olivares.db"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := defaultDoctorDeps()
	opts := doctorOptions{dataDir: dir, engine: "sqlite"}
	if check, ok := doctorCommunicationKeyrings(context.Background(), deps, opts, os.Getuid()); ok {
		t.Fatalf("expected no communication-keyrings check on Community, got %+v", check)
	}
}
