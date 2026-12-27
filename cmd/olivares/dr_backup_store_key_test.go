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

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// TestDRBackupRefusesAStoreKeyThatDoesNotOpenTheStore is the Business distribution
// row 3: a backup run with a secret-store key that is PRESENT and not the store's
// (another variable, or a stale key file left on the volume) fails closed before
// it writes anything, says why, and names no key. With the store's own key, from
// the file or the variable, it is written as before; with no key in effect it is
// written too, and the bundle vouches for no store key (a restore names it). A key
// file that holds no whole key is no key in effect: the backup leaves it out and says so.
func TestDRBackupRefusesAStoreKeyThatDoesNotOpenTheStore(t *testing.T) {
	e := newRotateEstate(t, false)
	keyPath := filepath.Join(e.dir, rotateStoreKeyFileName)
	key := e.keyFile(t, rotateStoreKeyFileName)
	e.recordsKeyCheckOf(t, key)
	wrongEnv, wrong := otherStoreKey(t)
	pf := l3Passphrase(t)
	const ours = "backup refused, nothing was written"

	putKeyFile := func(t *testing.T, content []byte) {
		t.Helper()
		if content == nil {
			if err := os.Remove(keyPath); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(keyPath, content, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.WriteFile(keyPath, key, 0o600); err != nil {
				t.Fatal(err)
			}
		})
	}
	refused := func(t *testing.T, says ...string) {
		t.Helper()
		bundle := filepath.Join(t.TempDir(), "refused.drbundle")
		out, err := runDR(t, "backup", "--data-dir", e.dir, "--out", bundle, "--passphrase-file", pf)
		if err == nil {
			t.Fatalf("dr backup wrote a bundle with a store key that does not open the store:\n%s", out)
		}
		if exitcode.From(err) == 0 {
			t.Errorf("the refusal must fail with a non-zero exit: %v", err)
		}
		msg := err.Error() + "\n" + out
		for _, want := range says {
			if !strings.Contains(msg, want) {
				t.Errorf("the refusal does not say %q:\n%s", want, msg)
			}
		}
		for _, k := range [][]byte{key, wrong} {
			for _, form := range rotateKeyForms(t, k) {
				if bytes.Contains([]byte(msg), form) {
					t.Errorf("the refusal holds a key:\n%s", msg)
				}
			}
		}
		if _, err := os.Lstat(bundle); !os.IsNotExist(err) {
			t.Errorf("a refused backup left %s: %v", bundle, err)
		}
	}
	written := func(t *testing.T) {
		t.Helper()
		bundle := filepath.Join(t.TempDir(), "ok.drbundle")
		if out, err := runDR(t, "backup", "--data-dir", e.dir, "--out", bundle, "--passphrase-file", pf); err != nil {
			t.Fatalf("dr backup with the store's own key: %v\n%s", err, out)
		}
	}

	t.Run("another key in the variable", func(t *testing.T) {
		t.Setenv(secretStoreKeyEnv, wrongEnv)
		refused(t, ours, secretStoreKeyEnv, storeKeyMismatchSentence)
	})
	t.Run("a stale key file on the volume, the variable unset", func(t *testing.T) {
		putKeyFile(t, wrong)
		refused(t, ours, secretStoreKeyEnv, storeKeyMismatchSentence, keyPath)
	})
	t.Run("no key in effect is not refused", func(t *testing.T) {
		putKeyFile(t, nil)
		written(t)
	})
	t.Run("a key file that holds no whole key is left out and named", func(t *testing.T) {
		putKeyFile(t, []byte("not-a-key\n"))
		bundle := filepath.Join(t.TempDir(), "without.drbundle")
		out, err := runDR(t, "backup", "--data-dir", e.dir, "--out", bundle, "--passphrase-file", pf)
		if err != nil {
			t.Fatalf("dr backup while the key file holds no key: %v\n%s", err, out)
		}
		if want := "not included in this bundle: " + keyPath + " (it holds no whole key"; !strings.Contains(out, want) {
			t.Errorf("the backup does not say %q:\n%s", want, out)
		}
	})
	t.Run("the store's key from the file", func(t *testing.T) {
		written(t)
	})
	t.Run("the store's key from the variable, a stale file beside it", func(t *testing.T) {
		putKeyFile(t, wrong)
		t.Setenv(secretStoreKeyEnv, strings.TrimSpace(string(key)))
		written(t)
	})
	t.Run("a store without a check value and another key", func(t *testing.T) {
		e.forgetStoreKeyCheck(t)
		t.Setenv(secretStoreKeyEnv, wrongEnv)
		refused(t, ours, secretStoreKeyEnv, storeKeyMismatchSentence)
	})
}
