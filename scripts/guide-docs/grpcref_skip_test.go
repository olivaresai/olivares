// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestFindGRPCFilesSkipsThrowawayExportCopies pins the control that was missing when this gate
// accused the tree of copies of itself.
//
// Measured on 2026-08-21: `lint:export --check` leaves its tree in `.export-tmp/tmp.XXXX/public/`
// and does not always clean it up — 117 MB from a previous run were found. `findGRPCFiles` did not
// skip it, so the gate reported «2 difference(s) between the tree and the published
// guides» naming `.export-tmp/.../api_grpc.pb.go`. The tree was clean; what was dirty was the
// residue. A gate that measures a throwaway copy accuses the wrong content.
//
// The test covers BOTH directions on purpose: skipping the residue CANNOT serve as an
// alibi for no longer seeing the real file underneath.
func TestFindGRPCFilesSkipsThrowawayExportCopies(t *testing.T) {
	root := t.TempDir()

	real := filepath.Join(root, "core", "api", "genpb", "apiv1")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	if err := os.WriteFile(filepath.Join(real, "api_grpc.pb.go"), []byte("package apiv1\n"), 0o644); err != nil {
		t.Fatalf("write real: %v", err)
	}

	exportCopy := filepath.Join(root, ".export-tmp", "tmp.ABC123", "public", "core", "api", "genpb", "apiv1")
	if err := os.MkdirAll(exportCopy, 0o755); err != nil {
		t.Fatalf("mkdir copy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(exportCopy, "api_grpc.pb.go"), []byte("package apiv1\n"), 0o644); err != nil {
		t.Fatalf("write copy: %v", err)
	}

	got, err := findGRPCFiles(root)
	if err != nil {
		t.Fatalf("findGRPCFiles: %v", err)
	}

	want := "core/api/genpb/apiv1/api_grpc.pb.go"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("walk returned %v; wanted exactly [%s] — neither .export-tmp residue\n"+
			"nor, in the opposite direction, a walk that also skipped the real file", got, want)
	}
}

// TestFindGRPCFilesStillWalksWithoutResidue is the negative control of the previous one: without
// `.export-tmp` in front, the same tree returns the same file. Without it, a `findGRPCFiles`
// that always returned an empty list would pass the test above.
func TestFindGRPCFilesStillWalksWithoutResidue(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "sdk", "plugin", "genpb", "olivaresv1")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(real, "v1_grpc.pb.go"), []byte("package olivaresv1\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	got, err := findGRPCFiles(root)
	if err != nil {
		t.Fatalf("findGRPCFiles: %v", err)
	}
	want := "sdk/plugin/genpb/olivaresv1/v1_grpc.pb.go"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("walk returned %v; wanted [%s]", got, want)
	}
}

// TestFindGRPCFilesLeavesOutThePaidTree: the paid tree at the root is never exported, so its
// services are not owed by the Community guide. A folder of that name anywhere else is walked.
func TestFindGRPCFilesLeavesOutThePaidTree(t *testing.T) {
	root := t.TempDir()
	paid := filepath.Join("ee", "genpb", "api_grpc.pb.go")
	other := filepath.Join("core", paid)
	for _, rel := range []string{paid, other} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package genpb\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := findGRPCFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.ToSlash(other); len(got) != 1 || got[0] != want {
		t.Fatalf("walk returned %v, want only %s", got, want)
	}
}
