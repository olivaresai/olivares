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
	"time"
)

func validReceiptV2Fixture(releaseDir string) ReceiptV2 {
	digest := strings.Repeat("a", 64)
	return ReceiptV2{
		Schema:           ReceiptSchemaV2,
		Driver:           DriverCodex,
		Version:          "1.2.3",
		VendorPlatform:   "x86_64-unknown-linux-musl",
		Platform:         PlatformV2{OS: "linux", Arch: "amd64", Libc: "musl"},
		Destination:      Destination{Root: filepath.Dir(releaseDir), ReleaseDir: releaseDir, Executable: filepath.Join(releaseDir, "bin", "codex")},
		PlanDigest:       digest,
		PackagePolicyID:  PackagePolicyCodexMixedV1,
		VerificationKind: VerificationSigstoreCosign,
		FetchedObject:    FetchedObjectObserved{SHA256: digest, Size: 1024},
		InstalledAt:      time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
		InstallerVersion: "1.0.3",
	}
}

func TestReadReceiptSchemaCoverage(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("os.OpenRoot: %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })

	if err := os.WriteFile(filepath.Join(dir, "valid.json"), []byte(`{"schema":"`+ReceiptSchemaV2+`"}`), 0o600); err != nil {
		t.Fatalf("write valid.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{not json`), 0o600); err != nil {
		t.Fatalf("write bad.json: %v", err)
	}

	cases := []struct {
		name        string
		rel         string
		wantSchema  string
		wantErrText string
	}{
		{name: "valid schema", rel: "valid.json", wantSchema: ReceiptSchemaV2},
		{name: "invalid JSON", rel: "bad.json", wantErrText: "parse receipt schema"},
		{name: "missing file", rel: "missing.json", wantErrText: "no such file"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readReceiptSchema(root, tc.rel)
			if tc.wantErrText != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrText) {
					t.Fatalf("readReceiptSchema(%q) = (%q, %v), want error containing %q", tc.rel, got, err, tc.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("readReceiptSchema(%q) unexpected error: %v", tc.rel, err)
			}
			if got != tc.wantSchema {
				t.Errorf("schema = %q, want %q", got, tc.wantSchema)
			}
		})
	}
}

func TestReadReceiptV2Coverage(t *testing.T) {
	dir := t.TempDir()
	releaseDir := filepath.Join(dir, "releases", "codex-1.2.3")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("os.OpenRoot: %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })

	writeReceipt := func(t *testing.T, name string, rec ReceiptV2) {
		t.Helper()
		b, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("marshal receipt: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	t.Run("valid receipt succeeds", func(t *testing.T) {
		want := validReceiptV2Fixture(releaseDir)
		writeReceipt(t, "ok.json", want)
		got, err := readReceiptV2(root, "ok.json", releaseDir)
		if err != nil {
			t.Fatalf("readReceiptV2 unexpected error: %v", err)
		}
		if got.Driver != want.Driver || got.Version != want.Version || got.PlanDigest != want.PlanDigest {
			t.Errorf("got receipt %+v, want %+v", got, want)
		}
	})

	t.Run("valid declared receipt succeeds", func(t *testing.T) {
		want := validReceiptV2Fixture(releaseDir)
		want.Driver = "declared-tool"
		want.Tool = &ToolDeclaration{}
		want.VerificationKind = VerificationCatalogSHA256
		writeReceipt(t, "ok-declared.json", want)
		got, err := readReceiptV2(root, "ok-declared.json", releaseDir)
		if err != nil {
			t.Fatalf("readReceiptV2 declared unexpected error: %v", err)
		}
		if got.Tool == nil || got.VerificationKind != VerificationCatalogSHA256 {
			t.Errorf("got declared receipt %+v", got)
		}
	})

	t.Run("symlink rejected", func(t *testing.T) {
		target := filepath.Join(dir, "ok.json")
		link := filepath.Join(dir, "link.json")
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("os.Symlink: %v", err)
		}
		if _, err := readReceiptV2(root, "link.json", releaseDir); err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("readReceiptV2(symlink) err = %v, want regular file error", err)
		}
	})

	t.Run("directory rejected", func(t *testing.T) {
		if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
			t.Fatalf("os.Mkdir: %v", err)
		}
		if _, err := readReceiptV2(root, "subdir", releaseDir); err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("readReceiptV2(dir) err = %v, want regular file error", err)
		}
	})

	t.Run("oversized file rejected", func(t *testing.T) {
		big := filepath.Join(dir, "big.json")
		f, err := os.Create(big)
		if err != nil {
			t.Fatalf("os.Create: %v", err)
		}
		_ = f.Close()
		if err := os.Truncate(big, MaxReceiptBytes+1); err != nil {
			t.Fatalf("os.Truncate: %v", err)
		}
		if _, err := readReceiptV2(root, "big.json", releaseDir); err == nil || !strings.Contains(err.Error(), "larger than") {
			t.Fatalf("readReceiptV2(oversized) err = %v, want size limit error", err)
		}
	})

	t.Run("unknown field rejected", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "unknown.json"), []byte(`{"schema":"`+ReceiptSchemaV2+`","extra":true}`), 0o600); err != nil {
			t.Fatalf("write unknown.json: %v", err)
		}
		if _, err := readReceiptV2(root, "unknown.json", releaseDir); err == nil || !strings.Contains(err.Error(), "parse receipt") {
			t.Fatalf("readReceiptV2(unknown field) err = %v, want parse receipt error", err)
		}
	})

	t.Run("trailing JSON value rejected", func(t *testing.T) {
		b, _ := json.Marshal(validReceiptV2Fixture(releaseDir))
		b = append(b, []byte(` {"trailing":1}`)...)
		if err := os.WriteFile(filepath.Join(dir, "trailing.json"), b, 0o600); err != nil {
			t.Fatalf("write trailing.json: %v", err)
		}
		if _, err := readReceiptV2(root, "trailing.json", releaseDir); err == nil || !strings.Contains(err.Error(), "trailing JSON value") {
			t.Fatalf("readReceiptV2(trailing) err = %v, want trailing JSON value error", err)
		}
	})

	mutCases := []struct {
		name        string
		mutate      func(*ReceiptV2)
		wantRelDir  string
		wantErrText string
	}{
		{
			name:        "wrong schema",
			mutate:      func(r *ReceiptV2) { r.Schema = "olivares.ai/tool-install/receipt/v1" },
			wantRelDir:  releaseDir,
			wantErrText: "receipt schema",
		},
		{
			name:        "empty driver",
			mutate:      func(r *ReceiptV2) { r.Driver = "" },
			wantRelDir:  releaseDir,
			wantErrText: "invalid driver or version",
		},
		{
			name:        "invalid version",
			mutate:      func(r *ReceiptV2) { r.Version = "../evil" },
			wantRelDir:  releaseDir,
			wantErrText: "invalid driver or version",
		},
		{
			name:        "invalid vendor platform",
			mutate:      func(r *ReceiptV2) { r.VendorPlatform = "INVALID/PLATFORM" },
			wantRelDir:  releaseDir,
			wantErrText: "invalid vendor platform",
		},
		{
			name:        "invalid fetched sha256",
			mutate:      func(r *ReceiptV2) { r.FetchedObject.SHA256 = "not-hex" },
			wantRelDir:  releaseDir,
			wantErrText: "no complete fetched-object digest",
		},
		{
			name:        "zero fetched size",
			mutate:      func(r *ReceiptV2) { r.FetchedObject.Size = 0 },
			wantRelDir:  releaseDir,
			wantErrText: "no complete fetched-object digest",
		},
		{
			name:        "invalid plan digest",
			mutate:      func(r *ReceiptV2) { r.PlanDigest = "short" },
			wantRelDir:  releaseDir,
			wantErrText: "no plan digest",
		},
		{
			name:        "mismatched release dir",
			mutate:      func(r *ReceiptV2) {},
			wantRelDir:  filepath.Join(dir, "releases", "other"),
			wantErrText: "moved or copied",
		},
		{
			name:        "declared driver missing tool declaration",
			mutate:      func(r *ReceiptV2) { r.Driver = "declared-x"; r.VerificationKind = VerificationCatalogSHA256 },
			wantRelDir:  releaseDir,
			wantErrText: "declaration and verification kind disagree",
		},
		{
			name:        "non-declared driver with catalog sha256",
			mutate:      func(r *ReceiptV2) { r.VerificationKind = VerificationCatalogSHA256 },
			wantRelDir:  releaseDir,
			wantErrText: "declaration and verification kind disagree",
		},
		{
			name:        "relative executable path",
			mutate:      func(r *ReceiptV2) { r.Destination.Executable = "bin/codex" },
			wantRelDir:  releaseDir,
			wantErrText: "not an absolute path",
		},
	}

	for _, tc := range mutCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := validReceiptV2Fixture(releaseDir)
			tc.mutate(&rec)
			file := strings.ReplaceAll(tc.name, " ", "_") + ".json"
			writeReceipt(t, file, rec)
			_, err := readReceiptV2(root, file, tc.wantRelDir)
			if err == nil || !strings.Contains(err.Error(), tc.wantErrText) {
				t.Fatalf("readReceiptV2(%s) err = %v, want substring %q", tc.name, err, tc.wantErrText)
			}
		})
	}
}
