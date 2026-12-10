// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/license/activation"
)

func TestReadPublicTLSCertNoFollowRefusesSymlinksAndNonRegularFiles(t *testing.T) {
	t.Run("regular tls.crt succeeds", func(t *testing.T) {
		dataDir := t.TempDir()
		pubDir := filepath.Join(dataDir, activation.PublicSubdir)
		if err := os.Mkdir(pubDir, 0o755); err != nil {
			t.Fatal(err)
		}
		want := "-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n"
		if err := os.WriteFile(filepath.Join(pubDir, "tls.crt"), []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := readPublicTLSCertNoFollow(dataDir)
		if err != nil {
			t.Fatalf("readPublicTLSCertNoFollow failed: %v", err)
		}
		if string(got) != want {
			t.Fatalf("got %q, want %q", string(got), want)
		}
	})

	t.Run("symlink tls.crt to external file is refused", func(t *testing.T) {
		dataDir := t.TempDir()
		pubDir := filepath.Join(dataDir, activation.PublicSubdir)
		if err := os.Mkdir(pubDir, 0o755); err != nil {
			t.Fatal(err)
		}
		secret := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(secret, []byte("secret-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, filepath.Join(pubDir, "tls.crt")); err != nil {
			t.Fatal(err)
		}
		if _, err := readPublicTLSCertNoFollow(dataDir); err == nil {
			t.Fatal("expected symlinked tls.crt to be refused")
		}
	})

	t.Run("symlink tls.crt to internal file is refused", func(t *testing.T) {
		dataDir := t.TempDir()
		pubDir := filepath.Join(dataDir, activation.PublicSubdir)
		if err := os.Mkdir(pubDir, 0o755); err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(pubDir, "other.crt")
		if err := os.WriteFile(other, []byte("other"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other.crt", filepath.Join(pubDir, "tls.crt")); err != nil {
			t.Fatal(err)
		}
		if _, err := readPublicTLSCertNoFollow(dataDir); err == nil {
			t.Fatal("expected relative symlink tls.crt to be refused")
		}
	})

	t.Run("symlink public directory is refused", func(t *testing.T) {
		dataDir := t.TempDir()
		outside := t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "tls.crt"), []byte("cert"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dataDir, activation.PublicSubdir)); err != nil {
			t.Fatal(err)
		}
		if _, err := readPublicTLSCertNoFollow(dataDir); err == nil {
			t.Fatal("expected symlinked public directory to be refused")
		}
	})

	t.Run("non-regular tls.crt directory is refused", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir, "tls.crt"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := readPublicTLSCertNoFollow(dataDir); err == nil {
			t.Fatal("expected directory tls.crt to be refused")
		}
	})
}
