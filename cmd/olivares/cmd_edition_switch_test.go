// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// A license change that removed the license leaves olivares-edition-switch.service nothing to switch, so it must not
// end failed; a switch asked for by hand, and any switch that failed, still end with the error.
func TestEditionSwitchUnitEndsWellWithoutALicense(t *testing.T) {
	prev := runEditionSwitch
	t.Cleanup(func() { runEditionSwitch = prev })
	for _, tc := range []struct {
		name, phase string
		args        []string
		wantErr     bool
	}{
		{"the unit, license removed", activation.SwitchPhaseIdle, []string{"--from-unit"}, false},
		{"by hand, no license", activation.SwitchPhaseIdle, nil, true},
		{"the unit, a switch that failed", activation.SwitchPhaseFailed, []string{"--from-unit"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
				return editionswitch.Result{Status: activation.EditionSwitchStatus{Phase: tc.phase}}, errors.New("read license.key: no such file or directory")
			}
			if _, _, err := execRoot(t, append([]string{"edition-switch"}, tc.args...)...); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want an error: %v", err, tc.wantErr)
			}
		})
	}
}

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
