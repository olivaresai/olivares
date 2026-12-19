// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortHashCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "shorter than 12", in: "abcdef", want: "abcdef"},
		{name: "exact 12", in: "0123456789ab", want: "0123456789ab"},
		{name: "longer than 12", in: "0123456789abcdef9999", want: "0123456789ab"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortHash(tc.in); got != tc.want {
				t.Fatalf("shortHash(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestFingerprintTargetCoverage(t *testing.T) {
	dir := t.TempDir()
	validFile := filepath.Join(dir, "olivares-bin")
	payload := []byte("simulated-binary-payload-v1")
	if err := os.WriteFile(validFile, payload, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	tests := []struct {
		name        string
		target      string
		wantErr     bool
		wantSize    int64
		wantSHA256  string
		wantContain string
	}{
		{
			name:        "empty target path fails",
			target:      "",
			wantErr:     true,
			wantContain: "no target path",
		},
		{
			name:        "missing file fails",
			target:      filepath.Join(dir, "does-not-exist"),
			wantErr:     true,
			wantContain: "open ",
		},
		{
			name:        "directory fails to read",
			target:      dir,
			wantErr:     true,
			wantContain: "read ",
		},
		{
			name:       "regular file computes size and sha256",
			target:     validFile,
			wantSize:   int64(len(payload)),
			wantSHA256: wantHash,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fp := fingerprintTarget(tc.target)
			if tc.wantErr {
				if fp.Err == nil {
					t.Fatalf("fingerprintTarget(%q).Err = nil, want error", tc.target)
				}
				if tc.wantContain != "" && !strings.Contains(fp.Err.Error(), tc.wantContain) {
					t.Fatalf("fingerprintTarget(%q).Err = %q, want substring %q", tc.target, fp.Err.Error(), tc.wantContain)
				}
				return
			}
			if fp.Err != nil {
				t.Fatalf("fingerprintTarget(%q) unexpected error: %v", tc.target, fp.Err)
			}
			if fp.Size != tc.wantSize {
				t.Fatalf("Size = %d, want %d", fp.Size, tc.wantSize)
			}
			if fp.SHA256 != tc.wantSHA256 {
				t.Fatalf("SHA256 = %q, want %q", fp.SHA256, tc.wantSHA256)
			}
			if fp.ModTime.IsZero() {
				t.Fatal("ModTime is zero, want non-zero")
			}
		})
	}
}

func TestRefuseIfTargetMovedCoverage(t *testing.T) {
	t.Run("unchanged target passes", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "bin")
		if err := os.WriteFile(p, []byte("original-bytes"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		before := fingerprintTarget(p)
		if err := refuseIfTargetMoved(p, before); err != nil {
			t.Fatalf("refuseIfTargetMoved(unchanged) = %v, want nil", err)
		}
	})

	t.Run("prior fingerprint error refuses fail-closed", func(t *testing.T) {
		before := targetFingerprint{Err: errors.New("stat failed")}
		err := refuseIfTargetMoved("/nonexistent/bin", before)
		if err == nil || !strings.Contains(err.Error(), "REFUSING to swap") {
			t.Fatalf("refuseIfTargetMoved(before.Err) = %v, want refusal", err)
		}
	})

	t.Run("target deleted before swap refuses", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "bin")
		if err := os.WriteFile(p, []byte("original-bytes"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		before := fingerprintTarget(p)
		if err := os.Remove(p); err != nil {
			t.Fatalf("remove: %v", err)
		}
		err := refuseIfTargetMoved(p, before)
		if err == nil || !strings.Contains(err.Error(), "could not re-read") {
			t.Fatalf("refuseIfTargetMoved(removed) = %v, want re-read refusal", err)
		}
	})

	t.Run("same-size content replacement refuses", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "bin")
		if err := os.WriteFile(p, []byte("version-1111"), 0o600); err != nil {
			t.Fatalf("write v1: %v", err)
		}
		before := fingerprintTarget(p)
		if err := os.WriteFile(p, []byte("version-2222"), 0o600); err != nil {
			t.Fatalf("write v2: %v", err)
		}
		err := refuseIfTargetMoved(p, before)
		if err == nil || !strings.Contains(err.Error(), "it CHANGED while this upgrade was downloading") {
			t.Fatalf("refuseIfTargetMoved(modified) = %v, want changed refusal", err)
		}
	})
}

func TestUniqueBackupPathCoverage(t *testing.T) {
	dir := t.TempDir()
	prefix := filepath.Join(dir, "olivares.bak.")

	first, err := uniqueBackupPath(prefix)
	if err != nil {
		t.Fatalf("first uniqueBackupPath: %v", err)
	}
	if !strings.HasPrefix(first, prefix) {
		t.Fatalf("first path %q does not start with %q", first, prefix)
	}
	if _, statErr := os.Stat(first); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("reserved path %q should be removed after reservation, stat err = %v", first, statErr)
	}

	second, err := uniqueBackupPath(prefix)
	if err != nil {
		t.Fatalf("second uniqueBackupPath: %v", err)
	}
	if second == first {
		t.Fatalf("consecutive calls returned identical path %q", first)
	}

	if _, err := uniqueBackupPath(filepath.Join(dir, "no-such-dir", "olivares.bak.")); err == nil {
		t.Fatal("uniqueBackupPath in nonexistent directory succeeded, want error")
	}
}
