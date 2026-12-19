// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewReleaseInstallTrustCmdMetadataAndFlags(t *testing.T) {
	cmd := newReleaseInstallTrustCmd()
	if cmd.Use != "install-trust" {
		t.Errorf("Use = %q, want install-trust", cmd.Use)
	}
	if cmd.Annotations["changes_data"] != "write" {
		t.Errorf("Annotations[changes_data] = %q, want write", cmd.Annotations["changes_data"])
	}
	for _, flagName := range []string{"receipt", "signature", "pin"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Errorf("missing expected flag --%s", flagName)
		}
	}
	cmd.SetArgs([]string{"unexpected-arg"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected positional argument to be rejected by cobra.NoArgs")
	}
}

func TestRunReleaseInstallTrustRequiredFlags(t *testing.T) {
	cases := []struct {
		name    string
		opts    installTrustOptions
		wantErr string
	}{
		{
			name:    "missing receipt",
			opts:    installTrustOptions{signature: "/tmp/sig", pin: "/tmp/pin"},
			wantErr: "--receipt is required",
		},
		{
			name:    "whitespace-only receipt",
			opts:    installTrustOptions{receipt: "   ", signature: "/tmp/sig", pin: "/tmp/pin"},
			wantErr: "--receipt is required",
		},
		{
			name:    "missing signature",
			opts:    installTrustOptions{receipt: "/tmp/rcpt", pin: "/tmp/pin"},
			wantErr: "--signature is required",
		},
		{
			name:    "whitespace-only signature",
			opts:    installTrustOptions{receipt: "/tmp/rcpt", signature: "\t ", pin: "/tmp/pin"},
			wantErr: "--signature is required",
		},
		{
			name:    "missing pin",
			opts:    installTrustOptions{receipt: "/tmp/rcpt", signature: "/tmp/sig"},
			wantErr: "--pin is required",
		},
		{
			name:    "whitespace-only pin",
			opts:    installTrustOptions{receipt: "/tmp/rcpt", signature: "/tmp/sig", pin: " \n "},
			wantErr: "--pin is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newReleaseInstallTrustCmd()
			err := runReleaseInstallTrust(cmd, &tc.opts)
			if err == nil {
				t.Fatalf("runReleaseInstallTrust() = nil, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestRunReleaseInstallTrustRefusesNonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("test verifies non-root refusal; current process runs as root")
	}
	cmd := newReleaseInstallTrustCmd()
	err := runReleaseInstallTrust(cmd, &installTrustOptions{
		receipt:   "/nonexistent/installed-release.json",
		signature: "/nonexistent/installed-release.sig",
		pin:       "/nonexistent/installed-release.pin.json",
	})
	if err == nil {
		t.Fatal("expected non-root refusal, got nil")
	}
	if !strings.Contains(err.Error(), "owned by root") || !strings.Contains(err.Error(), installTrustDir) {
		t.Errorf("unexpected non-root error: %v", err)
	}
}

func TestReadTrustSourceCoverage(t *testing.T) {
	dir := t.TempDir()

	regularPath := filepath.Join(dir, "receipt.json")
	regularContent := []byte(`{"version":"1.0.0"}`)
	if err := os.WriteFile(regularPath, regularContent, 0o600); err != nil {
		t.Fatal(err)
	}

	emptyPath := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	exactLimitPath := filepath.Join(dir, "exact-limit.bin")
	exactLimitContent := bytes.Repeat([]byte("a"), maxTrustFile)
	if err := os.WriteFile(exactLimitPath, exactLimitContent, 0o600); err != nil {
		t.Fatal(err)
	}

	overLimitPath := filepath.Join(dir, "over-limit.bin")
	overLimitContent := bytes.Repeat([]byte("b"), maxTrustFile+1)
	if err := os.WriteFile(overLimitPath, overLimitContent, 0o600); err != nil {
		t.Fatal(err)
	}

	symlinkPath := filepath.Join(dir, "link.json")
	if err := os.Symlink(regularPath, symlinkPath); err != nil {
		t.Fatal(err)
	}

	subDir := filepath.Join(dir, "subdir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name        string
		path        string
		wantBytes   []byte
		wantErr     bool
		wantErrText string
	}{
		{
			name:      "valid regular file",
			path:      regularPath,
			wantBytes: regularContent,
		},
		{
			name:      "empty regular file",
			path:      emptyPath,
			wantBytes: []byte{},
		},
		{
			name:      "file at exact maxTrustFile boundary",
			path:      exactLimitPath,
			wantBytes: exactLimitContent,
		},
		{
			name:        "file exceeding maxTrustFile by 1 byte is rejected",
			path:        overLimitPath,
			wantErr:     true,
			wantErrText: "larger than",
		},
		{
			name:    "symlink is rejected without following",
			path:    symlinkPath,
			wantErr: true,
		},
		{
			name:        "directory is rejected as non-regular",
			path:        subDir,
			wantErr:     true,
			wantErrText: "not a regular file",
		},
		{
			name:    "nonexistent file returns error",
			path:    filepath.Join(dir, "missing.json"),
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readTrustSource(tc.path)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("readTrustSource(%q) succeeded with %d bytes, want error", tc.path, len(got))
				}
				if tc.wantErrText != "" && !strings.Contains(err.Error(), tc.wantErrText) {
					t.Errorf("error = %q, want substring %q", err.Error(), tc.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatalf("readTrustSource(%q) unexpected error: %v", tc.path, err)
			}
			if !bytes.Equal(got, tc.wantBytes) {
				t.Errorf("read %d bytes, want %d bytes", len(got), len(tc.wantBytes))
			}
		})
	}
}
