// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// rotationNextKeyFile is the next key of an interrupted rotation of the store's key
// (`olivares keys rotate-store`), spelled here as the data directory holds it.
const rotationNextKeyFile = "secret-store-next.key"

func writeRotationKey(t *testing.T, path string, fill byte) []byte {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = fill + byte(i)
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return key
}

// While the next key of an interrupted rotation lies in the data directory, which
// key opens the stored secrets is not known from the files. So no store key is "in
// effect" for a backup to vouch for, whether the key is the file or the variable,
// and the restore's closing line names the command that finishes the rotation
// instead of saying custody is intact. The other sealers are not touched.
func TestBackupBesideAnInterruptedRotationVouchesForNoStoreKey(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }
	current := writeRotationKey(t, filepath.Join(dir, dr.SecretStoreKeyFile), 1)
	writeRotationKey(t, filepath.Join(dir, dr.TOTPSeedKeyFile), 50)

	key, _, err := dr.SealerKeyInEffect(dir, dr.SecretStoreKeyFile, dr.SecretStoreKeyEnv, noEnv)
	if err != nil || string(key) != string(current) {
		t.Fatalf("with no rotation under way the key file is in effect: (%v, %v)", key != nil, err)
	}
	m := &dr.Manifest{}
	for _, k := range dr.SealerKeyFiles {
		p := dr.SealerProbe{Name: k.Name}
		if in, _, kerr := dr.SealerKeyInEffect(dir, k.Name, k.Env, noEnv); kerr == nil && in != nil {
			p.Probe = dr.SealerKeyProbe(in, k.Name)
		}
		m.SealerProbes = append(m.SealerProbes, p)
	}

	writeRotationKey(t, filepath.Join(dir, rotationNextKeyFile), 100)
	for name, getenv := range map[string]func(string) string{
		"the key file": noEnv,
		"the variable": func(k string) string {
			if k == dr.SecretStoreKeyEnv {
				return base64.StdEncoding.EncodeToString(current)
			}
			return ""
		},
	} {
		key, from, err := dr.SealerKeyInEffect(dir, dr.SecretStoreKeyFile, dr.SecretStoreKeyEnv, getenv)
		if err == nil || key != nil {
			t.Errorf("%s: a store key is reported in effect beside an interrupted rotation (from %s)", name, from)
		}
		if !strings.HasSuffix(from, rotationNextKeyFile) {
			t.Errorf("%s: the answer names %q, want the next key file", name, from)
		}
	}
	if key, _, err := dr.SealerKeyInEffect(dir, dr.TOTPSeedKeyFile, dr.TOTPSeedKeyEnv, noEnv); err != nil || key == nil {
		t.Errorf("the rotation of the store's key changed what is in effect for another sealer: %v", err)
	}

	note := dr.RestoreCustodyNote("restore verified", m, dir, true, noEnv)
	if strings.Contains(note, "key custody intact") {
		t.Errorf("the restore says custody is intact beside an interrupted rotation:\n%s", note)
	}
	if !strings.Contains(note, "secret-store.key (OLIVARES_SECRET_STORE_KEY)") || !strings.Contains(note, "olivares keys rotate-store") {
		t.Errorf("the restore does not name the store's key and the command that finishes the rotation:\n%s", note)
	}
	if strings.Contains(note, "is not a valid key") {
		t.Errorf("the restore calls a valid key invalid:\n%s", note)
	}
}
