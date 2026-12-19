// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// The Backups list reads a bundle's manifest, its first entry, and stops: a few kilobytes of
// a bundle of any size, and nothing written. The whole read checks the bundle as an extraction
// does, and writes nothing either: a damaged bundle, or one without its key parameters, is
// refused there.
func TestReadBundleManifestReadsOnlyTheManifestAndWritesNothing(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd) // a read that wrote would write here, relative to "."
	c := testCipher(t, 1)
	plain := randomBytes(t, 4<<20)
	dir := t.TempDir()
	plainPath, sealedPath := filepath.Join(dir, "x.db"), filepath.Join(dir, "x.db.sealed")
	if err := os.WriteFile(plainPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sealedPath, sealBytes(t, c, plain), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(plain)
	m := &Manifest{Format: ManifestFormat, EngineKind: "sqlite", TipMatch: TipExact, Notes: "nightly", Store: StoreSnapshot{
		Method: MethodVacuumInto, File: "store/x.db", SizeBytes: int64(len(plain)),
		SHA256: hex.EncodeToString(sum[:]), Encryption: snapshotEncChunked,
	}}
	in := BundleInput{Manifest: m, KEK: c.Params(), SnapshotPath: plainPath, SealedKeys: map[string][]byte{}, sealedSnapshot: sealedPath}
	if err := AuthenticateBundle(in, c); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteBundle(&buf, in); err != nil {
		t.Fatal(err)
	}
	full := buf.Bytes()

	cr := &countingReader{r: bytes.NewReader(full)}
	got, err := ReadBundleManifest(cr, false)
	if err != nil || got.Notes != "nightly" || got.Store.SizeBytes != int64(len(plain)) {
		t.Fatalf("manifest only = %+v, %v", got, err)
	}
	if cr.n > 256<<10 || cr.n*8 > int64(len(full)) {
		t.Fatalf("the manifest read took %d of the bundle's %d bytes", cr.n, len(full))
	}
	if got, err := ReadBundleManifest(bytes.NewReader(full), true); err != nil || got.Notes != "nightly" {
		t.Fatalf("whole read = %+v, %v", got, err)
	}

	// A bundle cut short: the list still reads its manifest; the whole read and an extraction refuse it.
	cut := full[:len(full)/2]
	if got, err := ReadBundleManifest(bytes.NewReader(cut), false); err != nil || got.Notes != "nightly" {
		t.Fatalf("manifest of a cut bundle = %+v, %v", got, err)
	}
	if _, err := ReadBundleManifest(bytes.NewReader(cut), true); err == nil {
		t.Fatal("the whole read accepted a bundle cut short")
	}
	if _, _, err := ExtractBundle(bytes.NewReader(cut), t.TempDir()); err == nil {
		t.Fatal("an extraction accepted a bundle cut short")
	}

	// A bundle without keys/kek.json, and one with an entry that escapes: refused by the whole read, as by an extraction.
	for name, entries := range map[string][]string{
		"no kek":  {bundleManifestName},
		"escapes": {bundleManifestName, bundleKEKName, "../outside"},
	} {
		var b bytes.Buffer
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		for _, e := range entries {
			body := []byte("{}")
			if e == bundleManifestName {
				body = []byte(`{"format":"` + ManifestFormat + `"}`)
			}
			if err := writeTarBytes(tw, e, body); err != nil {
				t.Fatal(err)
			}
		}
		_ = tw.Close()
		_ = gz.Close()
		if _, err := ReadBundleManifest(bytes.NewReader(b.Bytes()), true); err == nil {
			t.Errorf("%s: the whole read accepted it", name)
		}
		work := t.TempDir()
		if _, _, err := ExtractBundle(bytes.NewReader(b.Bytes()), work); err == nil {
			t.Errorf("%s: an extraction accepted it", name)
		}
	}
	if names, _ := os.ReadDir(cwd); len(names) != 0 {
		t.Fatalf("reading the manifest wrote %v in the working directory", names)
	}
}
