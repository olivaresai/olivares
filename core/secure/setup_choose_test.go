// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The setup token a deployment chooses is stored as a minted one is, and takes its place.
func TestChosenSetupTokenTakesThePlaceOfAMintedOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup.token")
	st := NewSetupToken(path)
	minted, _, err := st.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	// What the platforms generate: hexadecimal, letters and digits, base64, a UUID, and the server's own format.
	for _, chosen := range []string{
		"9f86d081884c7d659a2feaa0c55ad015",
		"k3v8q1zt7mhw0xr5bncy2jfd6gsl9pae",
		"Q2hvb3NlIG1lLCBJIGFtIHJhbmRvbSE+/w==",
		"6fa459ea-ee8a-4ca4-894e-db77e160355e",
		minted,
	} {
		if err := st.Choose(chosen); err != nil {
			t.Fatalf("Choose refused a generated token of %d characters: %v", len(chosen), err)
		}
		if !st.Verify(chosen) {
			t.Fatalf("the chosen token of %d characters does not verify", len(chosen))
		}
		if chosen != minted && st.Verify(minted) {
			t.Fatal("the token minted before the deployment chose one still verifies")
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 || strings.Contains(string(stored), chosen) {
			t.Fatalf("setup.token is %v and holds the token itself: %t", info.Mode(), strings.Contains(string(stored), chosen))
		}
		// The next start of a deployment that keeps its token changes nothing on disk.
		if err := st.Choose(chosen); err != nil {
			t.Fatal(err)
		}
		if again, err := os.Stat(path); err != nil || !os.SameFile(info, again) {
			t.Fatalf("choosing the token in force wrote the file again (err %v)", err)
		}
	}
}

// Whoever presents the setup token first is the administrator, so one that somebody else could guess is refused, and the
// token in force stays. The refusal never repeats the value.
func TestGuessableSetupTokenIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup.token")
	st := NewSetupToken(path)
	minted, _, err := st.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	for why, values := range map[string][]string{
		"shorter than 32 characters": {"", "changeme", "9f86d081884c7d659a2feaa0c55ad01"},
		"a space or a character outside ASCII": {
			"9f86d081884c7d65 9a2feaa0c55ad015", "9f86d081884c7d65\t9a2feaa0c55ad015", "9f86d081884c7d65\u00fc9a2feaa0c55ad015",
		},
		"a placeholder": {
			"changemechangemechangemechangeme", "CHANGE_ME_CHANGE_ME_CHANGE_ME_CHANGE_ME",
			"your-super-secret-jwt-token-with-at-least-32-characters-long",
			"replace-with-the-output-of-openssl-rand", "passwordpasswordpasswordpassword",
		},
		"repeats itself or follows a series": {
			strings.Repeat("a", 40), "12345678901234567890123456789012", "abcdefghijklmnopqrstuvwxyz012345",
			"0123456789abcdef0123456789abcdef", "olivaresolivaresolivaresolivares", "00000000-0000-0000-0000-000000000000",
		},
	} {
		for _, value := range values {
			err := st.Choose(value)
			if !errors.Is(err, ErrSetupTokenGuessable) || !strings.Contains(err.Error(), why) {
				t.Errorf("Choose(%q) = %v, want a refusal that says %q", value, err, why)
				continue
			}
			if value != "" && strings.Contains(err.Error(), value) {
				t.Errorf("the refusal repeats the token: %v", err)
			}
		}
	}
	if !st.Verify(minted) {
		t.Error("a refused token replaced the one in force")
	}
}
