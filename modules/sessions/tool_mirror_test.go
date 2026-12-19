// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type tarTestEntry struct {
	name     string
	body     []byte
	mode     int64
	typeflag byte
	linkname string
}

func buildTestTarGz(t *testing.T, entries []tarTestEntry) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o755
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     mode,
			Size:     int64(len(e.body)),
			Typeflag: tf,
			Linkname: e.linkname,
		}
		if tf == tar.TypeSymlink {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func writeTestToolsIndex(t *testing.T, mirrorDir string, idx ToolsIndex) {
	t.Helper()
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mirrorDir, ToolsIndexFilename), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveToolMirrorDir(t *testing.T) {
	dir, airgap := ResolveToolMirrorDir("/var/lib/olivares", func(string) string { return "" })
	if dir != "" || airgap {
		t.Fatalf("default = (%q, %t), want (\"\", false)", dir, airgap)
	}

	dir, airgap = ResolveToolMirrorDir("/var/lib/olivares", func(k string) string {
		if k == envToolMirrorAirgap {
			return "1"
		}
		return ""
	})
	wantDefault := filepath.Join("/var/lib/olivares", "airgap", "tools")
	if dir != wantDefault || !airgap {
		t.Fatalf("airgap default = (%q, %t), want (%q, true)", dir, airgap, wantDefault)
	}

	dir, airgap = ResolveToolMirrorDir("/var/lib/olivares", func(k string) string {
		if k == EnvToolMirrorDir {
			return "/mnt/courier/tools"
		}
		return ""
	})
	if dir != filepath.Clean("/mnt/courier/tools") || airgap {
		t.Fatalf("explicit mirror = (%q, %t), want (\"/mnt/courier/tools\", false)", dir, airgap)
	}
}

func TestResolveOrInstallFromMirrorSuccess(t *testing.T) {
	mirrorDir := t.TempDir()
	archiveRel := "codex/0.134.0/codex_0.134.0_linux_amd64.tar.gz"
	archivePath := filepath.Join(mirrorDir, filepath.FromSlash(archiveRel))
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
		t.Fatal(err)
	}
	wantBin := []byte("#!/bin/sh\necho codex 0.134.0\n")
	tgz, sum := buildTestTarGz(t, []tarTestEntry{
		{name: "bin/codex", body: wantBin, mode: 0o644},
	})
	if err := os.WriteFile(archivePath, tgz, 0o644); err != nil {
		t.Fatal(err)
	}

	writeTestToolsIndex(t, mirrorDir, ToolsIndex{
		Schema:        ToolsIndexSchema,
		SchemaVersion: 1,
		Tools: []ToolMirrorEntry{
			{
				ToolID:        "codex",
				Version:       "0.134.0",
				OS:            "linux",
				Arch:          "amd64",
				Path:          archiveRel,
				SHA256:        sum,
				SizeBytes:     int64(len(tgz)),
				BinaryRelPath: "bin/codex",
				LicenseSPDX:   "Apache-2.0",
			},
		},
	})

	destDir := filepath.Join(t.TempDir(), "installed", "codex-0.134.0")
	res, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
		ToolID:     "codex",
		Version:    "0.134.0",
		TargetOS:   "linux",
		TargetArch: "amd64",
		DestDir:    destDir,
		Getenv: func(k string) string {
			if k == EnvToolMirrorDir {
				return mirrorDir
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("ResolveOrInstallFromMirror() error = %v", err)
	}
	if !res.InstalledFromMirror {
		t.Fatal("InstalledFromMirror = false, want true")
	}
	gotBytes, err := os.ReadFile(res.BinaryPath)
	if err != nil {
		t.Fatalf("read installed binary %s: %v", res.BinaryPath, err)
	}
	if !bytes.Equal(gotBytes, wantBin) {
		t.Fatalf("installed binary content mismatch: got %q, want %q", string(gotBytes), string(wantBin))
	}
	info, err := os.Stat(res.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Errorf("installed binary %s is not executable: mode %o", res.BinaryPath, info.Mode().Perm())
	}
}

func TestResolveOrInstallFromMirrorRefusesTamperedArchive(t *testing.T) {
	mirrorDir := t.TempDir()
	archiveRel := "claude/2.1.261/claude_2.1.261_linux_amd64.tar.gz"
	archivePath := filepath.Join(mirrorDir, filepath.FromSlash(archiveRel))
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
		t.Fatal(err)
	}
	tgz, sum := buildTestTarGz(t, []tarTestEntry{
		{name: "claude", body: []byte("#!/bin/sh\necho claude\n")},
	})
	tampered := append([]byte(nil), tgz...)
	tampered[len(tampered)-1] ^= 0xff
	if err := os.WriteFile(archivePath, tampered, 0o644); err != nil {
		t.Fatal(err)
	}

	writeTestToolsIndex(t, mirrorDir, ToolsIndex{
		Schema:        ToolsIndexSchema,
		SchemaVersion: 1,
		Tools: []ToolMirrorEntry{
			{
				ToolID:        "claude",
				Version:       "2.1.261",
				OS:            "linux",
				Arch:          "amd64",
				Path:          archiveRel,
				SHA256:        sum,
				BinaryRelPath: "claude",
			},
		},
	})

	destDir := filepath.Join(t.TempDir(), "installed", "claude")
	_, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
		ToolID:     "claude",
		Version:    "2.1.261",
		TargetOS:   "linux",
		TargetArch: "amd64",
		DestDir:    destDir,
		Getenv: func(k string) string {
			if k == EnvToolMirrorDir {
				return mirrorDir
			}
			return ""
		},
	})
	if !errors.Is(err, ErrToolMirrorChecksumMismatch) {
		t.Fatalf("ResolveOrInstallFromMirror() error = %v, want %v", err, ErrToolMirrorChecksumMismatch)
	}
	if _, statErr := os.Stat(destDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("destDir should not exist after tampered archive refusal: %v", statErr)
	}
}

func TestResolveOrInstallFromMirrorRefusesMissingToolInAirgap(t *testing.T) {
	dataDir := t.TempDir()
	mirrorDir := filepath.Join(dataDir, "airgap", "tools")
	if err := os.MkdirAll(mirrorDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestToolsIndex(t, mirrorDir, ToolsIndex{
		Schema:        ToolsIndexSchema,
		SchemaVersion: 1,
		Tools:         []ToolMirrorEntry{},
	})

	_, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
		ToolID:     "opencode",
		Version:    "1.0.0",
		TargetOS:   "linux",
		TargetArch: "amd64",
		DataDir:    dataDir,
		DestDir:    filepath.Join(t.TempDir(), "opencode"),
		Getenv: func(k string) string {
			if k == envToolMirrorAirgap {
				return "1"
			}
			return ""
		},
	})
	if !errors.Is(err, ErrToolMirrorAirgapBlocked) || !errors.Is(err, ErrToolMirrorNotFound) {
		t.Fatalf("ResolveOrInstallFromMirror() error = %v, want wrapped %v and %v", err, ErrToolMirrorAirgapBlocked, ErrToolMirrorNotFound)
	}
}

func TestResolveOrInstallFromMirrorRefusesAirgapWithoutMirror(t *testing.T) {
	_, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
		ToolID:     "codex",
		TargetOS:   "linux",
		TargetArch: "amd64",
		DestDir:    filepath.Join(t.TempDir(), "codex"),
		Getenv: func(k string) string {
			if k == envToolMirrorAirgap {
				return "1"
			}
			return ""
		},
	})
	if !errors.Is(err, ErrToolMirrorAirgapBlocked) {
		t.Fatalf("ResolveOrInstallFromMirror() error = %v, want %v", err, ErrToolMirrorAirgapBlocked)
	}
}

func TestResolveOrInstallFromMirrorRefusesUnsafeTarEntries(t *testing.T) {
	cases := []struct {
		name    string
		entries []tarTestEntry
	}{
		{
			name: "path traversal",
			entries: []tarTestEntry{
				{name: "../escape", body: []byte("bad")},
			},
		},
		{
			name: "symlink entry",
			entries: []tarTestEntry{
				{name: "bin/codex", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mirrorDir := t.TempDir()
			archiveRel := "codex/0.134.0/unsafe.tar.gz"
			archivePath := filepath.Join(mirrorDir, filepath.FromSlash(archiveRel))
			if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
				t.Fatal(err)
			}
			tgz, sum := buildTestTarGz(t, tc.entries)
			if err := os.WriteFile(archivePath, tgz, 0o644); err != nil {
				t.Fatal(err)
			}
			writeTestToolsIndex(t, mirrorDir, ToolsIndex{
				Schema:        ToolsIndexSchema,
				SchemaVersion: 1,
				Tools: []ToolMirrorEntry{
					{
						ToolID:        "codex",
						Version:       "0.134.0",
						OS:            "linux",
						Arch:          "amd64",
						Path:          archiveRel,
						SHA256:        sum,
						BinaryRelPath: "bin/codex",
					},
				},
			})

			destDir := filepath.Join(t.TempDir(), "installed")
			_, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
				ToolID:     "codex",
				Version:    "0.134.0",
				TargetOS:   "linux",
				TargetArch: "amd64",
				DestDir:    destDir,
				Getenv: func(k string) string {
					if k == EnvToolMirrorDir {
						return mirrorDir
					}
					return ""
				},
			})
			if !errors.Is(err, ErrToolMirrorUnsafePath) {
				t.Fatalf("ResolveOrInstallFromMirror() error = %v, want %v", err, ErrToolMirrorUnsafePath)
			}
			if _, statErr := os.Stat(destDir); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("destDir should not exist after unsafe tar refusal: %v", statErr)
			}
		})
	}
}

func TestResolveOrInstallFromMirrorOnlinePassthrough(t *testing.T) {
	res, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
		ToolID:     "codex",
		TargetOS:   "linux",
		TargetArch: "amd64",
		DestDir:    filepath.Join(t.TempDir(), "codex"),
		Getenv:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("ResolveOrInstallFromMirror() error = %v", err)
	}
	if res.InstalledFromMirror {
		t.Fatal("InstalledFromMirror = true, want false when mirror and air-gap are unset")
	}
}

func TestLookupPrefersHighestSemverVersion(t *testing.T) {
	mirrorDir := t.TempDir()
	sum := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	writeTestToolsIndex(t, mirrorDir, ToolsIndex{
		Schema:        ToolsIndexSchema,
		SchemaVersion: 1,
		Tools: []ToolMirrorEntry{
			{
				ToolID:        "claude",
				Version:       "1.9.0",
				OS:            "linux",
				Arch:          "amd64",
				Path:          "current/claude/1.9.0/claude_1.9.0_linux_amd64.tar.gz",
				SHA256:        sum,
				BinaryRelPath: "bin/claude",
			},
			{
				ToolID:        "claude",
				Version:       "1.10.0",
				OS:            "linux",
				Arch:          "amd64",
				Path:          "current/claude/1.10.0/claude_1.10.0_linux_amd64.tar.gz",
				SHA256:        sum,
				BinaryRelPath: "bin/claude",
			},
			{
				ToolID:        "claude",
				Version:       "1.10.0-rc.1",
				OS:            "linux",
				Arch:          "amd64",
				Path:          "current/claude/1.10.0-rc.1/claude_1.10.0-rc.1_linux_amd64.tar.gz",
				SHA256:        sum,
				BinaryRelPath: "bin/claude",
			},
		},
	})

	mirror, err := LoadLocalToolMirror(mirrorDir)
	if err != nil {
		t.Fatalf("LoadLocalToolMirror() error = %v", err)
	}
	got, err := mirror.Lookup("claude", "", "linux", "amd64")
	if err != nil {
		t.Fatalf("Lookup() error = %v", err)
	}
	if got.Version != "1.10.0" {
		t.Fatalf("Lookup() selected version %q, want 1.10.0 (not lexicographic 1.9.0)", got.Version)
	}
}

func TestResolveOrInstallFromMirrorWithCurrentSymlinkLayout(t *testing.T) {
	// Matches enterprise/airgap.Import staging layout:
	//   <dataDir>/airgap/tools/releases/1.1.0/claude/1.10.0/claude_1.10.0_linux_amd64.tar.gz
	//   <dataDir>/airgap/tools/current -> releases/1.1.0
	//   <dataDir>/airgap/tools/tools-index.v1.json (path: "current/claude/1.10.0/...")
	dataDir := t.TempDir()
	toolsBase := filepath.Join(dataDir, "airgap", "tools")
	relDir := filepath.Join(toolsBase, "releases", "1.1.0", "claude", "1.10.0")
	if err := os.MkdirAll(relDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wantBin := []byte("#!/bin/sh\necho claude 1.10.0\n")
	tgz, sum := buildTestTarGz(t, []tarTestEntry{
		{name: "bin/claude", body: wantBin, mode: 0o755},
	})
	if err := os.WriteFile(filepath.Join(relDir, "claude_1.10.0_linux_amd64.tar.gz"), tgz, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("releases", "1.1.0"), filepath.Join(toolsBase, "current")); err != nil {
		t.Fatal(err)
	}
	writeTestToolsIndex(t, toolsBase, ToolsIndex{
		Schema:        ToolsIndexSchema,
		SchemaVersion: 1,
		Tools: []ToolMirrorEntry{
			{
				ToolID:        "claude",
				Version:       "1.10.0",
				OS:            "linux",
				Arch:          "amd64",
				Path:          "current/claude/1.10.0/claude_1.10.0_linux_amd64.tar.gz",
				SHA256:        sum,
				SizeBytes:     int64(len(tgz)),
				BinaryRelPath: "bin/claude",
				LicenseSPDX:   "Proprietary",
			},
		},
	})

	destDir := filepath.Join(t.TempDir(), "installed", "claude-1.10.0")
	res, err := ResolveOrInstallFromMirror(ToolMirrorInstallRequest{
		ToolID:     "claude",
		TargetOS:   "linux",
		TargetArch: "amd64",
		DataDir:    dataDir,
		DestDir:    destDir,
		Getenv: func(k string) string {
			if k == envToolMirrorAirgap {
				return "1"
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("ResolveOrInstallFromMirror() error = %v", err)
	}
	if !res.InstalledFromMirror || res.Entry.Version != "1.10.0" {
		t.Fatalf("unexpected mirror result: %+v", res)
	}
	gotBin, err := os.ReadFile(res.BinaryPath)
	if err != nil {
		t.Fatalf("read installed binary: %v", err)
	}
	if !bytes.Equal(gotBin, wantBin) {
		t.Fatalf("binary mismatch: got %q, want %q", string(gotBin), string(wantBin))
	}
}
