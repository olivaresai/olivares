// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/firstparty"
)

func TestWireComponentEvidenceNilServerCoverage(t *testing.T) {
	wireComponentEvidence(nil, t.TempDir(), t.TempDir(), func(string) string { return "" })
}

func TestEvidenceRootForCoverage(t *testing.T) {
	sysExists := false
	if info, err := os.Stat(systemEvidenceRoot); err == nil && info.IsDir() {
		sysExists = true
	}

	tests := []struct {
		name string
		exe  string
		want string
	}{
		{
			name: "empty executable path",
			exe:  "",
			want: "",
		},
		{
			name: "unpacked distribution binary under bin",
			exe:  filepath.Join("/opt", "olivares", "bin", "olivares"),
			want: filepath.Join("/opt", "olivares", "share", "olivares", "evidence", "v1"),
		},
		{
			name: "nested prefix binary under bin",
			exe:  filepath.Join("/srv", "app", "release", "bin", "olivares"),
			want: filepath.Join("/srv", "app", "release", "share", "olivares", "evidence", "v1"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := evidenceRootFor(tc.exe)
			want := tc.want
			if sysExists {
				want = systemEvidenceRoot
			}
			if got != want {
				t.Fatalf("evidenceRootFor(%q) = %q, want %q", tc.exe, got, want)
			}
		})
	}
}

func TestOpenRunningEngineCoverage(t *testing.T) {
	f, err := openRunningEngine()
	if err != nil {
		t.Fatalf("openRunningEngine() error: %v", err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		t.Fatalf("f.Stat() error: %v", err)
	}
	if info.Size() <= 0 {
		t.Fatalf("running engine binary size = %d, want > 0", info.Size())
	}
}

func TestExtractedConnectorsOpenCoverage(t *testing.T) {
	c := &extractedConnectors{
		dir:   t.TempDir(),
		paths: map[string]string{},
	}

	t.Run("unknown connector returns error", func(t *testing.T) {
		f, err := c.open("nonexistent-connector-name")
		if err == nil {
			_ = f.Close()
			t.Fatal("open(nonexistent) succeeded, want error")
		}
		if _, cached := c.paths["nonexistent-connector-name"]; cached {
			t.Fatal("failed extraction should not populate cache")
		}
	})

	t.Run("embedded connector extracts once and caches path", func(t *testing.T) {
		avail := firstparty.Available()
		if len(avail) == 0 {
			t.Skip("no embedded first-party connectors in this build")
		}
		name := avail[0]
		f1, err := c.open(name)
		if err != nil {
			t.Fatalf("first open(%q) error: %v", name, err)
		}
		_ = f1.Close()

		cachedPath, ok := c.paths[name]
		if !ok || cachedPath == "" {
			t.Fatalf("expected cached path for %q, got %q (ok=%v)", name, cachedPath, ok)
		}

		f2, err := c.open(name)
		if err != nil {
			t.Fatalf("second open(%q) error: %v", name, err)
		}
		_ = f2.Close()

		if c.paths[name] != cachedPath {
			t.Fatalf("cached path changed from %q to %q", cachedPath, c.paths[name])
		}
	})
}
