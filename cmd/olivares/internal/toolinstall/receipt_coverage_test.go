// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadReceiptCoverage(t *testing.T) {
	validSHA := strings.Repeat("c", 64)
	baseReceipt := func(releaseDir string) Receipt {
		return Receipt{
			Schema:         ReceiptSchema,
			Driver:         "claude",
			Version:        "1.2.3",
			VendorPlatform: "linux-x64",
			Artifact: Artifact{
				Name:   "claude",
				SHA256: validSHA,
				Size:   2048,
			},
			Destination: Destination{
				Root:       "/opt/olivares/tools",
				ReleaseDir: releaseDir,
				Executable: filepath.Join(releaseDir, "claude"),
			},
		}
	}

	marshal := func(t *testing.T, rec Receipt) []byte {
		t.Helper()
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal receipt: %v", err)
		}
		return b
	}

	tests := []struct {
		name           string
		setup          func(t *testing.T, dir string) string
		wantReleaseDir string
		wantErrSubstr  string
	}{
		{
			name: "valid receipt matching release dir",
			setup: func(t *testing.T, dir string) string {
				rel := ReceiptFile
				if err := os.WriteFile(filepath.Join(dir, rel), marshal(t, baseReceipt(dir)), 0o600); err != nil {
					t.Fatal(err)
				}
				return rel
			},
			wantReleaseDir: "USE_DIR",
		},
		{
			name: "valid receipt empty wantReleaseDir",
			setup: func(t *testing.T, dir string) string {
				rel := ReceiptFile
				if err := os.WriteFile(filepath.Join(dir, rel), marshal(t, baseReceipt(dir)), 0o600); err != nil {
					t.Fatal(err)
				}
				return rel
			},
			wantReleaseDir: "",
		},
		{
			name: "missing file",
			setup: func(t *testing.T, dir string) string {
				return "does-not-exist.json"
			},
			wantErrSubstr: "no such file",
		},
		{
			name: "symlink refused",
			setup: func(t *testing.T, dir string) string {
				target := filepath.Join(dir, "real.json")
				if err := os.WriteFile(target, marshal(t, baseReceipt(dir)), 0o600); err != nil {
					t.Fatal(err)
				}
				link := filepath.Join(dir, ReceiptFile)
				if err := os.Symlink(target, link); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "regular file",
		},
		{
			name: "directory refused",
			setup: func(t *testing.T, dir string) string {
				sub := "subdir"
				if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
					t.Fatal(err)
				}
				return sub
			},
			wantErrSubstr: "regular file",
		},
		{
			name: "malformed json",
			setup: func(t *testing.T, dir string) string {
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), []byte("{bad"), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "parse receipt",
		},
		{
			name: "unknown json field refused",
			setup: func(t *testing.T, dir string) string {
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), []byte(`{"schema":"olivares.ai/tool-install/receipt/v1","extra":true}`), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "parse receipt",
		},
		{
			name: "trailing json value refused",
			setup: func(t *testing.T, dir string) string {
				data := append(marshal(t, baseReceipt(dir)), []byte(" {}")...)
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), data, 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "trailing JSON value",
		},
		{
			name: "wrong schema",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt(dir)
				rec.Schema = "olivares.ai/tool-install/receipt/v99"
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "receipt schema",
		},
		{
			name: "invalid version",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt(dir)
				rec.Version = "../evil"
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "invalid driver, version or platform",
		},
		{
			name: "empty driver",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt(dir)
				rec.Driver = ""
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "invalid driver, version or platform",
		},
		{
			name: "invalid vendor platform",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt(dir)
				rec.VendorPlatform = "LINUX_X64"
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "invalid driver, version or platform",
		},
		{
			name: "incomplete artifact digest",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt(dir)
				rec.Artifact.SHA256 = "short"
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "no complete artifact digest",
		},
		{
			name: "non-positive artifact size",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt(dir)
				rec.Artifact.Size = 0
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantErrSubstr: "no complete artifact digest",
		},
		{
			name: "moved release directory mismatch",
			setup: func(t *testing.T, dir string) string {
				rec := baseReceipt("/other/release/dir")
				if err := os.WriteFile(filepath.Join(dir, ReceiptFile), marshal(t, rec), 0o600); err != nil {
					t.Fatal(err)
				}
				return ReceiptFile
			},
			wantReleaseDir: "USE_DIR",
			wantErrSubstr:  "moved or copied",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			rel := tc.setup(t, dir)
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatalf("os.OpenRoot: %v", err)
			}
			defer func() { _ = root.Close() }()

			wantDir := tc.wantReleaseDir
			if wantDir == "USE_DIR" {
				wantDir = dir
			}

			got, err := readReceipt(root, rel, wantDir)
			if tc.wantErrSubstr != "" {
				if err == nil {
					t.Fatalf("readReceipt() = %+v, want error containing %q", got, tc.wantErrSubstr)
				}
				if !strings.Contains(err.Error(), tc.wantErrSubstr) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErrSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got == nil || got.Driver != "claude" || got.Version != "1.2.3" {
				t.Fatalf("unexpected receipt: %+v", got)
			}
		})
	}
}
