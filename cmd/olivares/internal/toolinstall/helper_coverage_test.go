// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sha256HexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func buildTestTarGz(t *testing.T, entries []struct {
	name     string
	body     []byte
	typeflag byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o755,
			Size:     int64(len(e.body)),
			Typeflag: tf,
		}
		if tf == tar.TypeSymlink {
			hdr.Size = 0
			hdr.Linkname = "target"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader(%q): %v", e.name, err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("Write(%q): %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func TestHelperDirCoverage(t *testing.T) {
	h := helper{
		Name:    "ripgrep",
		Folder:  ".rg",
		Program: "rg",
		For:     "search",
		Pins: func() map[string]helperPin {
			return map[string]helperPin{
				"amd64": {Version: "14.1.0", Platform: "linux-amd64"},
			}
		},
	}

	cases := []struct {
		name string
		root string
		arch string
		want string
	}{
		{
			name: "empty root returns empty string",
			root: "",
			arch: "amd64",
			want: "",
		},
		{
			name: "unpinned arch returns empty string",
			root: "/opt/tools",
			arch: "riscv64",
			want: "",
		},
		{
			name: "pinned arch returns expected folder",
			root: "/opt/tools",
			arch: "amd64",
			want: filepath.Join("/opt/tools", ".rg", "14.1.0-linux-amd64"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := h.dir(tc.root, tc.arch); got != tc.want {
				t.Errorf("dir(%q, %q) = %q, want %q", tc.root, tc.arch, got, tc.want)
			}
		})
	}
}

func TestHelperEnsureUnpinnedAndAlreadyInPlaceCoverage(t *testing.T) {
	payload := []byte("#!/bin/sh\necho ok\n")
	payloadSum := sha256HexBytes(payload)

	h := helper{
		Name:    "ripgrep",
		Folder:  ".rg",
		Program: "rg",
		For:     "search",
		Pins: func() map[string]helperPin {
			return map[string]helperPin{
				"amd64": {
					Version:       "14.1.0",
					Platform:      "linux-amd64",
					ProgramSHA256: payloadSum,
					ProgramSize:   int64(len(payload)),
				},
			}
		},
	}

	t.Run("unpinned arch writes notice and returns nil", func(t *testing.T) {
		var progress bytes.Buffer
		err := h.ensure(context.Background(), fetcher{}, t.TempDir(), "s390x", &progress)
		if err != nil {
			t.Fatalf("ensure() = %v, want nil", err)
		}
		if !strings.Contains(progress.String(), "no pinned ripgrep for s390x") {
			t.Errorf("progress = %q, want unpinned notice", progress.String())
		}
	})

	t.Run("already in place matching digest skips download", func(t *testing.T) {
		destRoot := t.TempDir()
		relDir := filepath.Join(destRoot, ".rg", "14.1.0-linux-amd64")
		if err := os.MkdirAll(relDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(filepath.Join(relDir, "rg"), payload, 0o755); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}

		var progress bytes.Buffer
		err := h.ensure(context.Background(), fetcher{}, destRoot, "amd64", &progress)
		if err != nil {
			t.Fatalf("ensure() = %v, want nil", err)
		}
		if !strings.Contains(progress.String(), "already in place") {
			t.Errorf("progress = %q, want already in place notice", progress.String())
		}
	})
}

func TestHelperExtractCoverage(t *testing.T) {
	payload := []byte("helper-binary-bytes")
	payloadSum := sha256HexBytes(payload)

	h := helper{
		Name:    "ripgrep",
		Folder:  ".rg",
		Program: "rg",
	}

	cases := []struct {
		name     string
		archive  []byte
		pin      helperPin
		wantKind string
	}{
		{
			name: "valid archive extracts pinned member and sets 0755",
			archive: buildTestTarGz(t, []struct {
				name     string
				body     []byte
				typeflag byte
			}{
				{name: "pkg/README.md", body: []byte("readme")},
				{name: "pkg/rg", body: payload},
			}),
			pin: helperPin{
				Member:        "pkg/rg",
				ProgramSize:   int64(len(payload)),
				ProgramSHA256: payloadSum,
			},
			wantKind: "",
		},
		{
			name:    "non-gzip archive refuses manifest invalid",
			archive: []byte("not a gzip stream"),
			pin: helperPin{
				Member:        "pkg/rg",
				ProgramSize:   int64(len(payload)),
				ProgramSHA256: payloadSum,
			},
			wantKind: KindManifestInvalid,
		},
		{
			name: "missing member refuses manifest invalid",
			archive: buildTestTarGz(t, []struct {
				name     string
				body     []byte
				typeflag byte
			}{
				{name: "pkg/other", body: payload},
			}),
			pin: helperPin{
				Member:        "pkg/rg",
				ProgramSize:   int64(len(payload)),
				ProgramSHA256: payloadSum,
			},
			wantKind: KindManifestInvalid,
		},
		{
			name: "wrong member size refuses manifest invalid",
			archive: buildTestTarGz(t, []struct {
				name     string
				body     []byte
				typeflag byte
			}{
				{name: "pkg/rg", body: payload},
			}),
			pin: helperPin{
				Member:        "pkg/rg",
				ProgramSize:   int64(len(payload) + 1),
				ProgramSHA256: payloadSum,
			},
			wantKind: KindManifestInvalid,
		},
		{
			name: "symlink member refuses manifest invalid",
			archive: buildTestTarGz(t, []struct {
				name     string
				body     []byte
				typeflag byte
			}{
				{name: "pkg/rg", typeflag: tar.TypeSymlink},
			}),
			pin: helperPin{
				Member:        "pkg/rg",
				ProgramSize:   0,
				ProgramSHA256: sha256HexBytes(nil),
			},
			wantKind: KindManifestInvalid,
		},
		{
			name: "digest mismatch refuses digest mismatch",
			archive: buildTestTarGz(t, []struct {
				name     string
				body     []byte
				typeflag byte
			}{
				{name: "pkg/rg", body: payload},
			}),
			pin: helperPin{
				Member:        "pkg/rg",
				ProgramSize:   int64(len(payload)),
				ProgramSHA256: strings.Repeat("0", 64),
			},
			wantKind: KindDigestMismatch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "archive.tar.gz"), tc.archive, 0o600); err != nil {
				t.Fatalf("WriteFile archive: %v", err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("OpenRoot: %v", err)
			}
			defer func() { _ = root.Close() }()

			err = h.extract(root, "archive.tar.gz", "rg", tc.pin)
			if tc.wantKind != "" {
				if err == nil {
					t.Fatalf("extract() = nil, want refusal %q", tc.wantKind)
				}
				if got := KindOf(err); got != tc.wantKind {
					t.Errorf("KindOf(err) = %q (err=%v), want %q", got, err, tc.wantKind)
				}
				return
			}
			if err != nil {
				t.Fatalf("extract() = %v, want nil", err)
			}
			gotBytes, err := os.ReadFile(filepath.Join(dir, "rg"))
			if err != nil {
				t.Fatalf("ReadFile extracted: %v", err)
			}
			if !bytes.Equal(gotBytes, payload) {
				t.Errorf("extracted bytes = %q, want %q", gotBytes, payload)
			}
			fi, err := os.Stat(filepath.Join(dir, "rg"))
			if err != nil {
				t.Fatalf("Stat extracted: %v", err)
			}
			if fi.Mode().Perm() != 0o755 {
				t.Errorf("extracted mode = %o, want 755", fi.Mode().Perm())
			}
		})
	}
}
