// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// trustFiles reads the receipt, its signature and the pin of a fixture's trust directory:
// what the producer sealed and what the release owner selected.
func trustFiles(t *testing.T, f evidenceFixture) (receipt, sig, pin []byte) {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(f.trust, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return read(TrustReceiptFile), read(TrustReceiptSigFile), read(TrustPinFile)
}

// besideTrust lists what the install left in the trust directory's parent other than dir:
// a staging directory never survives.
func besideTrust(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != filepath.Base(dir) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestInstallReleaseTrustInstallsWhatTheSupplyChainReadVerifies(t *testing.T) {
	f := newEvidenceFixture(t)
	receipt, sig, pin := trustFiles(t, f)
	dir := filepath.Join(t.TempDir(), "etc", "olivares", "trust")
	var owned []string
	trust, replaced, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, func(p string) error {
		owned = append(owned, filepath.Base(p))
		return nil
	})
	if err != nil {
		t.Fatalf("a receipt signed by the embedded key with its matching pin installs: %v", err)
	}
	if replaced || !trust.Established() || trust.Release.Version != "1.0-rc.1" || trust.SignerSPKI != SPKISHA256(f.key) {
		t.Errorf("a first install establishes the receipt's release, got replaced=%v %+v", replaced, trust)
	}
	slices.Sort(owned)
	if want := []string{TrustReceiptFile, TrustReceiptSigFile, TrustPinFile}; len(owned) != 4 ||
		!slices.Contains(owned, want[0]) || !slices.Contains(owned, want[1]) || !slices.Contains(owned, want[2]) {
		t.Errorf("the directory and its three files are made owned by root before they are placed, got %v", owned)
	}
	for name, want := range map[string][]byte{TrustReceiptFile: receipt, TrustReceiptSigFile: sig, TrustPinFile: pin} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s holds the exact bytes given (err %v)", name, err)
		}
		if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || info.Mode() != 0o644 {
			t.Errorf("%s is a 0644 file, got %v (err %v)", name, info.Mode(), err)
		}
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o755 {
		t.Errorf("the trust directory is 0755, got %v (err %v)", info.Mode(), err)
	}
	if left := besideTrust(t, dir); len(left) != 0 {
		t.Errorf("nothing is left beside the trust directory, got %v", left)
	}

	// The reader, given the installed trust, verifies the component's evidence.
	f.trust = dir
	if res := f.verify(t, f.key, "olivares", true); res.Status != EvidenceVerifiedRehearsal || res.Reason != ReasonOK {
		t.Errorf("the supply chain read verifies the engine under the installed trust, got %s/%s", res.Status, res.Reason)
	}
}

func TestInstallReleaseTrustReplacesAnInstalledTrustWhole(t *testing.T) {
	f := newEvidenceFixture(t)
	receipt, sig, pin := trustFiles(t, f)
	dir := filepath.Join(t.TempDir(), "trust")
	owner := func(string) error { return nil }
	if _, _, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, owner); err != nil {
		t.Fatalf("first install: %v", err)
	}
	stale := filepath.Join(dir, "left-by-an-earlier-provisioning")
	if err := os.WriteFile(stale, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, replaced, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, owner)
	if err != nil || !replaced {
		t.Fatalf("a second install replaces the first, got replaced=%v err %v", replaced, err)
	}
	if _, err := os.Lstat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory is replaced whole: a file of the earlier one is gone, got %v", err)
	}
	if left := besideTrust(t, dir); len(left) != 0 {
		t.Errorf("the replaced trust is removed, got %v", left)
	}
}

func TestInstallReleaseTrustRefusalsChangeNothing(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, f *evidenceFixture) ed25519.PublicKey
		want   string
	}{
		{"a build with no OTA key", func(*testing.T, *evidenceFixture) ed25519.PublicKey { return nil }, "embeds no OTA key"},
		{"a receipt that does not verify under the build's key", func(_ *testing.T, f *evidenceFixture) ed25519.PublicKey {
			return f.other
		}, "(mismatch/signature_mismatch)"},
		{"a pin that names another signer", func(t *testing.T, f *evidenceFixture) ed25519.PublicKey {
			rewrite(t, filepath.Join(f.trust, TrustPinFile), func(d map[string]any) {
				d["signer"] = map[string]any{"spki_sha256": SPKISHA256(f.other)}
			})
			return f.key
		}, "(mismatch/signature_mismatch)"},
		{"a pin that names another candidate number", func(t *testing.T, f *evidenceFixture) ed25519.PublicKey {
			rewrite(t, filepath.Join(f.trust, TrustPinFile), func(d map[string]any) {
				d["release"].(map[string]any)["version"] = "1.0-rc.2"
			})
			return f.key
		}, "(mismatch/identity_mismatch)"},
		{"a pin for another artifact manifest", func(t *testing.T, f *evidenceFixture) ed25519.PublicKey {
			rewrite(t, filepath.Join(f.trust, TrustPinFile), func(d map[string]any) {
				d["candidate_manifest_sha256"] = strings.Repeat("c", 64)
			})
			return f.key
		}, "(mismatch/identity_mismatch)"},
		{"a candidate pinned to production", func(t *testing.T, f *evidenceFixture) ed25519.PublicKey {
			rewrite(t, filepath.Join(f.trust, TrustPinFile), func(d map[string]any) {
				d["release"].(map[string]any)["channel"] = "production"
			})
			return f.key
		}, "(mismatch/identity_mismatch)"},
		{"a pin that repeats a key", func(t *testing.T, f *evidenceFixture) ed25519.PublicKey {
			path := filepath.Join(f.trust, TrustPinFile)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			dup := strings.Replace(string(b), "{", `{"candidate_manifest_sha256": "x",`, 1)
			if err := os.WriteFile(path, []byte(dup), 0o644); err != nil {
				t.Fatal(err)
			}
			return f.key
		}, "(not_verifiable/invalid_record)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvidenceFixture(t)
			dir := filepath.Join(t.TempDir(), "trust")
			good, goodSig, goodPin := trustFiles(t, f)
			if _, _, err := InstallReleaseTrust(dir, good, goodSig, goodPin, f.key, func(string) error { return nil }); err != nil {
				t.Fatalf("setup: %v", err)
			}
			key := tc.change(t, &f)
			receipt, sig, pin := trustFiles(t, f)
			_, _, err := InstallReleaseTrust(dir, receipt, sig, pin, key, func(string) error { return nil })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s is refused saying %q, got %v", tc.name, tc.want, err)
			}
			if key != nil && !errors.Is(err, ErrTrustNotEstablished) {
				t.Errorf("a receipt and pin that do not authenticate are ErrTrustNotEstablished, got %v", err)
			}
			if got, _ := os.ReadFile(filepath.Join(dir, TrustPinFile)); !bytes.Equal(got, goodPin) {
				t.Error("a refusal leaves the installed trust as it was")
			}
			if left := besideTrust(t, dir); len(left) != 0 {
				t.Errorf("a refusal leaves no staging directory, got %v", left)
			}
		})
	}
}

func TestInstallReleaseTrustRefusesATrustPathThatIsNotADirectory(t *testing.T) {
	f := newEvidenceFixture(t)
	receipt, sig, pin := trustFiles(t, f)
	base := t.TempDir()
	target := filepath.Join(base, "elsewhere")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "trust")
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, func(string) error { return nil }); err == nil ||
		!strings.Contains(err.Error(), "is not a directory") {
		t.Fatalf("a symbolic link at the trust path is refused, got %v", err)
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Errorf("nothing is written through the link, got %v", entries)
	}
	if left := besideTrust(t, dir); !slices.Equal(left, []string{"elsewhere"}) {
		t.Errorf("no staging directory is left, got %v", left)
	}
}

func TestInstallReleaseTrustPlacesNothingWhenOwnershipFails(t *testing.T) {
	f := newEvidenceFixture(t)
	receipt, sig, pin := trustFiles(t, f)
	dir := filepath.Join(t.TempDir(), "trust")
	_, _, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, func(string) error { return os.ErrPermission })
	if err == nil || !strings.Contains(err.Error(), "owned by root") {
		t.Fatalf("a trust that cannot be made root's is not placed, got %v", err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no trust directory appears, got %v", err)
	}
	if left := besideTrust(t, dir); len(left) != 0 {
		t.Errorf("no staging directory is left, got %v", left)
	}
}

// mountedTrustDir is a trust directory that InstallReleaseTrust takes for the root of a mount,
// as a container's trust volume is, under a parent it cannot write: a read-only root filesystem.
func mountedTrustDir(t *testing.T) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "etc", "olivares")
	dir := filepath.Join(parent, "trust")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	previous := trustDirIsMountRoot
	trustDirIsMountRoot = func(path string) (bool, error) { return path == dir, nil }
	t.Cleanup(func() { trustDirIsMountRoot = previous })
	return dir
}

// inTrust lists the entries of the trust directory.
func inTrust(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestInstallReleaseTrustOnAMountedTrustDirectoryPlacesTheFilesInsideIt(t *testing.T) {
	f := newEvidenceFixture(t)
	receipt, sig, pin := trustFiles(t, f)
	dir := mountedTrustDir(t)
	var owned []string
	trust, replaced, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, func(p string) error {
		owned = append(owned, p)
		return nil
	})
	if err != nil {
		t.Fatalf("a trust volume takes the receipt, its signature and the pin, staged inside it: %v", err)
	}
	if replaced || !trust.Established() {
		t.Errorf("a first install establishes the trust, got replaced=%v %+v", replaced, trust)
	}
	if len(owned) != 4 || owned[0] != dir {
		t.Errorf("the mount point and the three files are made root's, got %v", owned)
	}
	want := []string{TrustReceiptFile, TrustReceiptSigFile, TrustPinFile}
	slices.Sort(want)
	if got := inTrust(t, dir); !slices.Equal(got, want) {
		t.Errorf("the volume holds the three files and no staging directory, got %v", got)
	}
	if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the mount point is 0755, got %v (err %v)", info.Mode(), err)
	}
	if left := besideTrust(t, dir); len(left) != 0 {
		t.Errorf("nothing is written beside the mount point, got %v", left)
	}
	f.trust = dir
	if res := f.verify(t, f.key, "olivares", true); res.Status != EvidenceVerifiedRehearsal || res.Reason != ReasonOK {
		t.Errorf("the supply chain read verifies the engine under the trust in the volume, got %s/%s", res.Status, res.Reason)
	}

	// A second install replaces the three files; a refused one leaves them as they were.
	if _, replaced, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, func(string) error { return nil }); err != nil || !replaced {
		t.Fatalf("a second install replaces the trust in the volume, got replaced=%v err %v", replaced, err)
	}
	other, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := InstallReleaseTrust(dir, receipt, sig, pin, other, func(string) error { return nil }); !errors.Is(err, ErrTrustNotEstablished) {
		t.Fatalf("a receipt that does not verify under the build's key is refused, got %v", err)
	}
	for name, b := range map[string][]byte{TrustReceiptFile: receipt, TrustReceiptSigFile: sig, TrustPinFile: pin} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, b) {
			t.Errorf("a refusal leaves %s as it was (err %v)", name, err)
		}
	}
	if got := inTrust(t, dir); !slices.Equal(got, want) {
		t.Errorf("a refusal leaves no staging directory in the volume, got %v", got)
	}
}

func TestInstallReleaseTrustOnAMountedTrustDirectoryPlacesNothingWhenOwnershipFails(t *testing.T) {
	f := newEvidenceFixture(t)
	receipt, sig, pin := trustFiles(t, f)
	dir := mountedTrustDir(t)
	if _, _, err := InstallReleaseTrust(dir, receipt, sig, pin, f.key, func(string) error { return os.ErrPermission }); err == nil ||
		!strings.Contains(err.Error(), "owned by root") {
		t.Fatalf("a trust that cannot be made root's is not placed, got %v", err)
	}
	if got := inTrust(t, dir); len(got) != 0 {
		t.Errorf("the volume stays empty, got %v", got)
	}
}
