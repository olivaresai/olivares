// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func p11MakeSealerKey(seed byte) ([]byte, string) {
	key := bytes.Repeat([]byte{seed}, 32)
	return key, base64.StdEncoding.EncodeToString(key)
}

func TestMarkErasureReplayAndRestoredSessionsMarkersP11(t *testing.T) {
	dir := t.TempDir()

	if err := MarkErasureReplay(dir); err != nil {
		t.Fatalf("MarkErasureReplay: %v", err)
	}
	if err := MarkRestoredSessions(dir); err != nil {
		t.Fatalf("MarkRestoredSessions: %v", err)
	}

	for _, name := range []string{ErasureReplayMarker, RestoredSessionsMarker} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s mode = %04o, want 0600", name, got)
		}
	}
}

func TestDecodeSealerKeyValidationP11(t *testing.T) {
	wantKey, validB64 := p11MakeSealerKey(0x42)

	got, err := decodeSealerKey("test.key", []byte("  "+validB64+"\n"))
	if err != nil {
		t.Fatalf("decodeSealerKey valid: %v", err)
	}
	if !bytes.Equal(got, wantKey) {
		t.Fatalf("decoded key mismatch")
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"bad_base64", "%%%not-base64%%%"},
		{"short_16", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 16))},
		{"long_33", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 33))},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if k, err := decodeSealerKey("bad.key", []byte(tc.raw)); err == nil || k != nil {
				t.Fatalf("decodeSealerKey(%s) = (%v, %v), want error", tc.name, k, err)
			}
		})
	}
}

func TestSealerKeyInEffectPrecedenceAndRotationP11(t *testing.T) {
	dir := t.TempDir()
	fileKey, fileB64 := p11MakeSealerKey(0x11)
	envKey, envB64 := p11MakeSealerKey(0x22)
	noEnv := func(string) string { return "" }

	// Missing file and unset env returns nil key with no error.
	key, from, err := SealerKeyInEffect(dir, SecretStoreKeyFile, SecretStoreKeyEnv, noEnv)
	if err != nil || key != nil {
		t.Fatalf("missing key: got (%v, %q, %v), want (nil, path, nil)", key, from, err)
	}
	if from != filepath.Join(dir, SecretStoreKeyFile) {
		t.Fatalf("from = %q, want %q", from, filepath.Join(dir, SecretStoreKeyFile))
	}

	// Valid file is returned when env is unset.
	if err := os.WriteFile(filepath.Join(dir, SecretStoreKeyFile), []byte(fileB64+"\n"), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	key, from, err = SealerKeyInEffect(dir, SecretStoreKeyFile, SecretStoreKeyEnv, noEnv)
	if err != nil || !bytes.Equal(key, fileKey) {
		t.Fatalf("file key: got (%x, %q, %v)", key, from, err)
	}

	// Env override takes precedence over file.
	withEnv := func(k string) string {
		if k == SecretStoreKeyEnv {
			return " " + envB64 + " "
		}
		return ""
	}
	key, from, err = SealerKeyInEffect(dir, SecretStoreKeyFile, SecretStoreKeyEnv, withEnv)
	if err != nil || from != SecretStoreKeyEnv || !bytes.Equal(key, envKey) {
		t.Fatalf("env override: got (%x, %q, %v)", key, from, err)
	}

	// Invalid env override fails even if file is valid.
	badEnv := func(k string) string {
		if k == SecretStoreKeyEnv {
			return "not-a-valid-key"
		}
		return ""
	}
	if _, from, err := SealerKeyInEffect(dir, SecretStoreKeyFile, SecretStoreKeyEnv, badEnv); err == nil || from != SecretStoreKeyEnv {
		t.Fatalf("bad env override: got (%q, %v), want error from env", from, err)
	}

	// Invalid file fails.
	if err := os.WriteFile(filepath.Join(dir, TOTPSeedKeyFile), []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("write corrupt totp key: %v", err)
	}
	if _, _, err := SealerKeyInEffect(dir, TOTPSeedKeyFile, TOTPSeedKeyEnv, noEnv); err == nil {
		t.Fatalf("corrupt file: want error, got nil")
	}

	// Presence of SecretStoreNextKeyFile triggers ErrStoreKeyRotationInterrupted.
	nextPath := filepath.Join(dir, SecretStoreNextKeyFile)
	if err := os.WriteFile(nextPath, []byte(envB64), 0o600); err != nil {
		t.Fatalf("write next key: %v", err)
	}
	key, from, err = SealerKeyInEffect(dir, SecretStoreKeyFile, SecretStoreKeyEnv, withEnv)
	if !errors.Is(err, ErrStoreKeyRotationInterrupted) || key != nil || from != nextPath {
		t.Fatalf("interrupted rotation: got (%v, %q, %v), want ErrStoreKeyRotationInterrupted", key, from, err)
	}
}

func TestSealerKeyProbeDeterminismAndDomainP11(t *testing.T) {
	keyA, _ := p11MakeSealerKey(0x31)
	keyB, _ := p11MakeSealerKey(0x32)

	p1 := SealerKeyProbe(keyA, SecretStoreKeyFile)
	p2 := SealerKeyProbe(keyA, SecretStoreKeyFile)
	if p1 != p2 {
		t.Fatalf("SealerKeyProbe not deterministic: %q != %q", p1, p2)
	}
	if len(p1) != 64 {
		t.Fatalf("probe hex length = %d, want 64", len(p1))
	}
	if p1 == SealerKeyProbe(keyB, SecretStoreKeyFile) {
		t.Fatalf("different keys produced identical probe")
	}
	if p1 == SealerKeyProbe(keyA, TOTPSeedKeyFile) {
		t.Fatalf("different key names produced identical probe")
	}
}

func TestSameInstallationAuditKeyVerificationP11(t *testing.T) {
	dir := t.TempDir()
	pub, priv, err := ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{0x55}, 64)))
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	otherPub, _, err := ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{0x66}, 64)))
	if err != nil {
		t.Fatalf("GenerateKey other: %v", err)
	}

	keyName := "audit-" + "signing.key"
	if err := os.WriteFile(filepath.Join(dir, keyName), []byte(base64.StdEncoding.EncodeToString(priv)), 0o600); err != nil {
		t.Fatalf("write audit key: %v", err)
	}

	// Matching audit key returns true.
	mMatch := &Manifest{
		Keys: []KeyRef{
			{Name: "catalog.key", Role: RoleCatalog, PubSHA256: "ignored"},
			{Name: "empty-fp.key", Role: RoleAudit, PubSHA256: ""},
			{Name: keyName, Role: RoleAudit, PubSHA256: PubFingerprint(pub)},
		},
	}
	if !SameInstallation(dir, mMatch) {
		t.Fatalf("SameInstallation(matching) = false, want true")
	}

	// Empty manifest returns false.
	if SameInstallation(dir, &Manifest{}) {
		t.Fatalf("SameInstallation(empty) = true, want false")
	}

	// Mismatched fingerprint returns false.
	mMismatch := &Manifest{
		Keys: []KeyRef{{Name: keyName, Role: RoleAudit, PubSHA256: PubFingerprint(otherPub)}},
	}
	if SameInstallation(dir, mMismatch) {
		t.Fatalf("SameInstallation(mismatched) = true, want false")
	}

	// Missing key file returns false.
	mMissing := &Manifest{
		Keys: []KeyRef{{Name: "missing-audit.key", Role: RoleAudit, PubSHA256: PubFingerprint(pub)}},
	}
	if SameInstallation(dir, mMissing) {
		t.Fatalf("SameInstallation(missing) = true, want false")
	}
}

func TestRestoreCustodyNoteAllBranchesP11(t *testing.T) {
	noEnv := func(string) string { return "" }

	// 1. All four sealer probes matching -> key custody intact.
	dirAll := t.TempDir()
	var probes []SealerProbe
	for i, k := range SealerKeyFiles {
		raw, b64 := p11MakeSealerKey(byte(0x70 + i))
		if err := os.WriteFile(filepath.Join(dirAll, k.Name), []byte(b64), 0o600); err != nil {
			t.Fatalf("write %s: %v", k.Name, err)
		}
		probes = append(probes, SealerProbe{Name: k.Name, Probe: SealerKeyProbe(raw, k.Name)})
	}
	note := RestoreCustodyNote("PASSED", &Manifest{SealerProbes: probes}, dirAll, false, noEnv)
	if note != "PASSED: ledger continuity and key custody intact" {
		t.Fatalf("unexpected intact note: %q", note)
	}

	// 2. Older bundle (no probes) with same=true and files on disk -> intact.
	note = RestoreCustodyNote("PASSED", &Manifest{}, dirAll, true, noEnv)
	if note != "PASSED: ledger continuity and key custody intact" {
		t.Fatalf("older bundle same=true: got %q", note)
	}

	// 3. Older bundle with same=false -> cannot confirm.
	note = RestoreCustodyNote("PASSED", &Manifest{}, dirAll, false, noEnv)
	if strings.Contains(note, "key custody intact") || !strings.Contains(note, "this older bundle cannot confirm") {
		t.Fatalf("older bundle same=false: got %q", note)
	}

	// 4. Mixed failure modes across the 4 sealers:
	//    - SecretStoreKeyFile: wrong key (triggers rotation hint)
	//    - TOTPSeedKeyFile: recorded empty probe
	//    - SSOSecretKeyFile: recorded probe but key missing
	//    - EventingSecretKeyFile: omitted from SealerProbes
	dirMix := t.TempDir()
	_, wrongB64 := p11MakeSealerKey(0x99)
	if err := os.WriteFile(filepath.Join(dirMix, SecretStoreKeyFile), []byte(wrongB64), 0o600); err != nil {
		t.Fatalf("write wrong store key: %v", err)
	}
	expectedStoreKey, _ := p11MakeSealerKey(0x88)
	mMix := &Manifest{
		SealerProbes: []SealerProbe{
			{Name: SecretStoreKeyFile, Probe: SealerKeyProbe(expectedStoreKey, SecretStoreKeyFile)},
			{Name: TOTPSeedKeyFile, Probe: ""},
			{Name: SSOSecretKeyFile, Probe: SealerKeyProbe(expectedStoreKey, SSOSecretKeyFile)},
		},
	}
	note = RestoreCustodyNote("PASSED", mMix, dirMix, false, noEnv)
	if strings.Contains(note, "key custody intact") {
		t.Fatalf("mixed failure note must not say key custody intact: %q", note)
	}
	for _, want := range []string{
		"is not the source's key (a backup taken before a rotation",
		"dr backup had no valid key for it",
		"is missing",
		"the backup recorded no probe for it",
	} {
		if !strings.Contains(note, want) {
			t.Fatalf("mixed failure note missing %q in %q", want, note)
		}
	}

	// 5. Interrupted rotation + invalid env key.
	dirRot := t.TempDir()
	if err := os.WriteFile(filepath.Join(dirRot, SecretStoreNextKeyFile), []byte(wrongB64), 0o600); err != nil {
		t.Fatalf("write next key: %v", err)
	}
	badEnv := func(k string) string {
		if k == TOTPSeedKeyEnv {
			return "bad-b64"
		}
		return ""
	}
	note = RestoreCustodyNote("PASSED", &Manifest{SealerProbes: probes}, dirRot, false, badEnv)
	if !strings.Contains(note, "interrupted rotation") || !strings.Contains(note, "is not a valid key") {
		t.Fatalf("rotation/invalid env note = %q", note)
	}
}
