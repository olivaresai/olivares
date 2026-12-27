// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/olivaresai/olivares/core/release"
)

const manifestAuthAlgorithm = "hmac-sha256-kek-v1"

// CheckImportCompatibility refuses a bundle produced by a newer engine before
// any restore write. Both sides must be orderable build versions, a release or a
// release candidate of one (release.ParseBuildVersion); an unstamped binary cannot
// claim that a stamped export is compatible. A snapshot build (release.IsSnapshot) has
// no place in that order, so its bundle is compatible only with the build that made it.
func CheckImportCompatibility(m *Manifest, currentVersion string) error {
	if m == nil || strings.TrimSpace(m.Version) == "" {
		return fmt.Errorf("DR manifest does not declare the producing engine version")
	}
	if release.IsSnapshot(m.Version) || release.IsSnapshot(currentVersion) {
		if m.Version == currentVersion {
			return nil
		}
		return fmt.Errorf("refusing DR import from engine %s into %s: a snapshot build restores only the backups it made itself", m.Version, currentVersion)
	}
	producer, err := release.ParseBuildVersion(m.Version)
	if err != nil || release.IsUnstamped(m.Version) {
		return fmt.Errorf("DR manifest engine version %q is not an orderable release version", m.Version)
	}
	if release.IsUnstamped(currentVersion) {
		return fmt.Errorf("this binary is unstamped (%s), so it cannot prove compatibility with export %s; use a released Olivares binary", currentVersion, m.Version)
	}
	current, err := release.ParseBuildVersion(currentVersion)
	if err != nil {
		return fmt.Errorf("running engine version %q is not orderable: %w", currentVersion, err)
	}
	if release.Compare(producer, current) > 0 {
		return fmt.Errorf("refusing DR import from newer engine %s into %s; install %s or later first", m.Version, currentVersion, m.Version)
	}
	return nil
}

// AuthenticateBundle fills the per-file digest inventory and authenticates the complete
// manifest under the operator KEK. Call it after snapshot/key sealing and before
// WriteBundle.
func AuthenticateBundle(in BundleInput, cipher *KeyCipher) error {
	if in.Manifest == nil || cipher == nil || len(cipher.kek) != kekLen {
		return fmt.Errorf("dr: authenticate bundle requires a manifest and initialized KEK")
	}
	files, err := bundleFileDigests(in)
	if err != nil {
		return err
	}
	in.Manifest.Files = files
	in.Manifest.Authentication = ManifestAuthentication{Algorithm: manifestAuthAlgorithm}
	value, err := manifestMAC(in.Manifest, cipher.kek)
	if err != nil {
		return err
	}
	in.Manifest.Authentication.Value = value
	return nil
}

// VerifyBundleIntegrity proves the keyed manifest authentication and every declared
// payload before restore writes anything. Legacy unsigned bundles require an
// explicit caller decision; their historical snapshot digest is still checked
// by the caller, but they do not satisfy the v2 migration contract.
//
// It also OPENS a sealed snapshot: the plaintext lands at work/<Store.File> and the
// sealed member is removed, so every caller reads the snapshot only after this
// returns nil, and the call is made once per extracted bundle.
func VerifyBundleIntegrity(work string, m *Manifest, _ KDFParams, cipher *KeyCipher, allowLegacyUnsigned bool) error {
	if m == nil || cipher == nil || len(cipher.kek) != kekLen {
		return fmt.Errorf("dr: verify bundle integrity requires a manifest and initialized KEK")
	}
	if m.Authentication.Algorithm == "" && m.Authentication.Value == "" && len(m.Files) == 0 {
		if !allowLegacyUnsigned {
			return fmt.Errorf("DR manifest is unsigned and has no per-file digest inventory; pass --allow-legacy-unsigned only for a separately authenticated bundle without the keyed manifest signature")
		}
		// An unsigned manifest proves nothing about itself, so it cannot claim the
		// sealed format: nothing below would open the snapshot it names.
		if m.Format != ManifestFormatV1 || m.Store.sealed() || m.Store.Compression != "" {
			return fmt.Errorf("DR manifest is unsigned but claims format %q with snapshot encryption %q; --allow-legacy-unsigned only accepts a pre-v2 bundle", m.Format, m.Store.Encryption)
		}
		if len(m.Trees) > 0 || len(m.NotIncluded) > 0 {
			return fmt.Errorf("DR manifest is unsigned but lists folder files; they travel only in an authenticated bundle")
		}
		if m.License != nil {
			return fmt.Errorf("DR manifest is unsigned but lists license files; they travel only in an authenticated bundle")
		}
		return nil
	}
	if m.Authentication.Algorithm != manifestAuthAlgorithm {
		return fmt.Errorf("dr: unsupported manifest authentication %q", m.Authentication.Algorithm)
	}
	if is, err := manifestAuthentic(m, cipher.kek); err != nil {
		return err
	} else if !is {
		return fmt.Errorf("DR manifest authentication mismatch (wrong KEK or altered manifest)")
	}
	if m.Store.Compression != "" && (m.Store.Compression != "gzip" || !m.Store.sealed() || m.Store.Method == MethodPITR || m.Store.SizeBytes < 0) {
		return fmt.Errorf("dr: unsupported snapshot compression %q for this snapshot", m.Store.Compression)
	}
	// The format and the snapshot encryption must agree: a v2 manifest names a sealed
	// snapshot and a v1 manifest a plaintext one. Only a producer holding the KEK can
	// write a keyed manifest where they differ, which is a producer bug to refuse.
	if m.Store.Method != MethodPITR {
		if m.Store.Encryption != "" && m.Store.Encryption != snapshotEncChunked {
			return fmt.Errorf("dr: unsupported snapshot encryption %q", m.Store.Encryption)
		}
		if (m.Format == ManifestFormat) != m.Store.sealed() {
			return fmt.Errorf("dr: manifest format %q and snapshot encryption %q disagree", m.Format, m.Store.Encryption)
		}
	}

	expected := map[string]bool{bundleKEKName: true} //verifier-truth:allow expected is the file set the manifest declares; presence is verified below against the bundle, entry by entry
	if m.Store.Method != MethodPITR {
		expected[m.Store.memberPath()] = true
	}
	for _, ref := range m.Keys {
		expected[ref.File] = true
	}
	if err := validLicenseCustody(m.License); err != nil {
		return err
	}
	if m.License != nil {
		for _, ref := range m.License.Files {
			expected[ref.File] = true
		}
	}
	if err := validateTrees(m.Trees); err != nil {
		return err
	}
	for _, t := range m.Trees {
		expected[t.Member] = true
	}
	if len(m.Files) != len(expected) {
		return fmt.Errorf("DR manifest file inventory has %d entries, want %d", len(m.Files), len(expected))
	}
	seen := map[string]bool{}
	for _, declared := range m.Files {
		if !expected[declared.Path] || seen[declared.Path] {
			return fmt.Errorf("DR manifest contains unexpected or duplicate file digest for %q", declared.Path)
		}
		seen[declared.Path] = true
		payloadPath, joinErr := safeJoin(work, declared.Path)
		if joinErr != nil {
			return joinErr
		}
		got, size, err := FileSHA256(payloadPath)
		if err != nil {
			return fmt.Errorf("read DR payload %s: %w", declared.Path, err)
		}
		if size != declared.SizeBytes || got != declared.SHA256 {
			return fmt.Errorf("DR payload digest mismatch for %s (corrupt or altered export)", declared.Path)
		}
	}
	// Every chunk of every tree authenticates here, before a restore writes a file.
	for _, t := range m.Trees {
		if err := verifyTreeMember(cipher, work, t); err != nil {
			return err
		}
	}
	if m.Store.Method == MethodPITR || !m.Store.sealed() {
		return nil
	}
	return openBundleSnapshot(work, m, cipher)
}

// openBundleSnapshot opens the sealed snapshot member to Store.File, where every
// restore path reads it, and drops the sealed copy. Each chunk is authenticated as
// it is opened, so a wrong KEK or an altered, truncated or reordered member fails
// here, in the scratch directory, before any caller has written anything. The
// plaintext must also match the digest and size the keyed manifest vouches for.
func openBundleSnapshot(work string, m *Manifest, cipher *KeyCipher) error {
	sealedPath, err := safeJoin(work, m.Store.memberPath())
	if err != nil {
		return err
	}
	plainPath, err := safeJoin(work, m.Store.File)
	if err != nil {
		return err
	}
	size, sum, err := openSnapshotFile(cipher, sealedPath, plainPath, m.Store)
	if err != nil {
		return err
	}
	if size != m.Store.SizeBytes || sum != m.Store.SHA256 {
		_ = os.Remove(plainPath)
		return fmt.Errorf("DR snapshot digest mismatch after opening %s (corrupt or altered export)", m.Store.memberPath())
	}
	return os.Remove(sealedPath)
}

func bundleFileDigests(in BundleInput) ([]FileDigest, error) {
	expectedKeys := map[string]bool{}
	for _, ref := range in.Manifest.Keys {
		if ref.File == "" || expectedKeys[ref.File] {
			return nil, fmt.Errorf("dr: duplicate or empty key payload path %q", ref.File)
		}
		if _, err := safeJoin(filepath.Clean(string(filepath.Separator)+"bundle-root"), ref.File); err != nil {
			return nil, err
		}
		expectedKeys[ref.File] = true
		if _, ok := in.SealedKeys[ref.File]; !ok {
			return nil, fmt.Errorf("dr: manifest key %s has no sealed payload", ref.File)
		}
	}
	if err := validLicenseCustody(in.Manifest.License); err != nil {
		return nil, err
	}
	if in.Manifest.License != nil {
		for _, ref := range in.Manifest.License.Files {
			if expectedKeys[ref.File] {
				return nil, fmt.Errorf("dr: duplicate license payload path %q", ref.File)
			}
			expectedKeys[ref.File] = true
			if _, ok := in.SealedKeys[ref.File]; !ok {
				return nil, fmt.Errorf("dr: manifest license file %s has no sealed payload", ref.File)
			}
		}
	}
	if len(expectedKeys) != len(in.SealedKeys) {
		return nil, fmt.Errorf("dr: sealed key payload set differs from manifest key set")
	}
	kekBytes, err := json.MarshalIndent(in.KEK, "", "  ")
	if err != nil {
		return nil, err
	}
	files := []FileDigest{digestBytes(bundleKEKName, kekBytes)}
	for _, name := range sortedKeys(in.SealedKeys) {
		files = append(files, digestBytes(name, in.SealedKeys[name]))
	}
	if in.Manifest.Store.Method != MethodPITR {
		if in.SnapshotPath == "" {
			return nil, fmt.Errorf("dr: non-PITR bundle has no snapshot payload")
		}
		if _, err := safeJoin(filepath.Clean(string(filepath.Separator)+"bundle-root"), in.Manifest.Store.File); err != nil {
			return nil, err
		}
		sum, size, err := FileSHA256(in.SnapshotPath)
		if err != nil {
			return nil, err
		}
		if sum != in.Manifest.Store.SHA256 || size != in.Manifest.Store.SizeBytes {
			return nil, fmt.Errorf("dr: snapshot bytes differ from manifest before bundle write")
		}
		// What travels is the sealed twin when the manifest says sealed; the inventory
		// binds the member, the manifest's Store fields bind the plaintext.
		member := FileDigest{Path: in.Manifest.Store.memberPath(), SizeBytes: size, SHA256: sum}
		if in.Manifest.Store.sealed() {
			if in.sealedSnapshot == "" {
				return nil, fmt.Errorf("dr: manifest says the snapshot is sealed but no sealed member was produced")
			}
			if member.SHA256, member.SizeBytes, err = FileSHA256(in.sealedSnapshot); err != nil {
				return nil, err
			}
		}
		files = append(files, member)
	} else if in.SnapshotPath != "" {
		return nil, fmt.Errorf("dr: PITR companion must not carry snapshot bytes")
	}
	if len(in.Manifest.Trees) != len(in.Trees) {
		return nil, fmt.Errorf("dr: manifest lists %d trees but %d were packed", len(in.Manifest.Trees), len(in.Trees))
	}
	for _, p := range in.Trees {
		sum, size, err := FileSHA256(p.sealed)
		if err != nil {
			return nil, err
		}
		files = append(files, FileDigest{Path: p.Tree.Member, SizeBytes: size, SHA256: sum})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func digestBytes(name string, body []byte) FileDigest {
	sum := sha256.Sum256(body)
	return FileDigest{Path: name, SizeBytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
}

func manifestMAC(m *Manifest, key []byte) (string, error) {
	body, err := manifestBody(m)
	if err != nil {
		return "", err
	}
	return bodyMAC(body, key), nil
}

// manifestBody is what the authentication of m covers.
func manifestBody(m *Manifest) ([]byte, error) {
	copyManifest := *m
	copyManifest.Authentication.Value = ""
	return json.Marshal(copyManifest)
}

func bodyMAC(body, key []byte) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("olivares.dr.manifest.auth.v1\x00"))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// escapedName is how Go wrote, in JSON, a byte that is not UTF-8 until Go 1.27, which writes the
// character U+FFFD itself. Read back, both are that character.
var escapedName = []byte(`\ufffd`)

// manifestAuthentic reports whether m is the manifest its producer authenticated. A server built with
// Go 1.26 authenticated a file name that is not UTF-8 in its escaped form, which is lost once the
// manifest is read: its own verify refused the bundle as altered. So such a manifest is authenticated
// as its bundle holds it (Manifest.written), when that is what m was read from.
func manifestAuthentic(m *Manifest, key []byte) (bool, error) {
	body, err := manifestBody(m)
	if err != nil {
		return false, err
	}
	authentic := func(body []byte) bool {
		return subtle.ConstantTimeCompare([]byte(bodyMAC(body, key)), []byte(m.Authentication.Value)) == 1
	}
	if authentic(body) {
		return true, nil
	}
	if m.written == nil {
		return false, nil
	}
	var read Manifest
	if err := json.Unmarshal(m.written, &read); err != nil {
		return false, err
	}
	if same, err := manifestBody(&read); err != nil || !bytes.Equal(same, body) {
		return false, err
	}
	var written bytes.Buffer
	if err := json.Compact(&written, m.written); err != nil {
		return false, err
	}
	value := []byte(`"value":"` + m.Authentication.Value + `"`)
	at := bytes.LastIndex(written.Bytes(), value) // the authentication is the last field
	if at < 0 {
		return false, nil
	}
	return authentic(slices.Concat(written.Bytes()[:at], []byte(`"value":""`), written.Bytes()[at+len(value):])), nil
}
