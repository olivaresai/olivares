// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A download is bounded as it streams: one byte over the limit is refused, the limit itself is not.
func TestADownloadLargerThanAReleaseMayHoldIsRefused(t *testing.T) {
	if err := copyBounded(io.Discard, strings.NewReader("0123456789"), 10); err != nil {
		t.Fatalf("10 bytes under a 10-byte limit: %v", err)
	}
	err := copyBounded(io.Discard, strings.NewReader("0123456789a"), 10)
	if err == nil || wrapDownloadCopy("https://updates.example", err).Error() != "the response is larger than the 10 bytes a release may hold" {
		t.Fatalf("11 bytes under a 10-byte limit: %v", err)
	}
	// A full disk is said as it is, not as a network error.
	err = copyBounded(failingWriter{}, strings.NewReader("0123456789"), 10)
	if got := wrapDownloadCopy("https://updates.example", err); got == nil || !strings.Contains(got.Error(), "no space left on device") {
		t.Fatalf("a failed write: %v", got)
	}
	// What the network fails stays a redacted transport error.
	err = copyBounded(io.Discard, io.MultiReader(strings.NewReader("01"), failingReader{}), 10)
	var transport *upgradeTransportError
	if got := wrapDownloadCopy("https://updates.example", err); !errors.As(got, &transport) {
		t.Fatalf("a failed read: %v, want a transport error", got)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, syscall.ENOSPC }

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset by peer") }

// The binary is unpacked from a file the next pass may find changed: every pass over the file must
// read the bytes the manifest signs, those after the executable included, or nothing is trusted.
func TestUnpackingTrustsOnlyTheSignedBytes(t *testing.T) {
	bin := []byte("the-executable")
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range []struct{ name, body string }{{"olivares", string(bin)}, {"LICENSE", "AGPL"}} {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	signed := buf.Bytes()
	want := sha256hex(signed)
	extract := func(t *testing.T, content []byte, wantSHA string) ([]byte, error) {
		t.Helper()
		p := filepath.Join(t.TempDir(), "artifact")
		if err := os.WriteFile(p, content, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		var out bytes.Buffer
		err = extractVerifiedBinary(f, int64(len(content)), wantSHA, "olivares", &out)
		return out.Bytes(), err
	}
	if got, err := extract(t, signed, want); err != nil || !bytes.Equal(got, bin) {
		t.Fatalf("the signed artifact: %q, %v", got, err)
	}
	changed := bytes.Replace(signed, []byte("AGPL"), []byte("EVIL"), 1)
	if _, err := extract(t, changed, want); !errors.Is(err, errArtifactNotSigned) {
		t.Fatalf("a change after the executable: err = %v, want it refused", err)
	}
	if _, err := extract(t, signed, sha256hex([]byte("another release"))); !errors.Is(err, errArtifactNotSigned) {
		t.Fatalf("another digest: err = %v, want it refused", err)
	}
}

// What a dead run leaves is the target's own download and candidate; nothing else is touched.
func TestOnlyTheTargetsOwnLeftoversAreRemoved(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "olivares")
	mine := []string{".olivares.upgrade-download-1", ".olivares.upgrade-new-2"}
	others := []string{"olivares", ".other.upgrade-new-3", "olivares.bak-1", "olivares.upgrade-lock", ".olivares.tmp-4"}
	for _, n := range append(append([]string{}, mine...), others...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, ".olivares.upgrade-new-dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if n := removeStageLeftovers(target); n != len(mine) {
		t.Fatalf("removed %d, want %d", n, len(mine))
	}
	for _, n := range mine {
		if _, err := os.Lstat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Fatalf("%s is still there", n)
		}
	}
	for _, n := range append(others, ".olivares.upgrade-new-dir") {
		if _, err := os.Lstat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s was removed: %v", n, err)
		}
	}
}

func TestTheStaleUpgradeNoteIsOneSentence(t *testing.T) {
	for _, tc := range []struct {
		previous string
		left     int
		want     string
	}{
		{"pid 7", 0, "olivares: an earlier upgrade of /usr/bin/olivares (pid 7) ended before it finished; its lock ended with it, and it left no file behind."},
		{"pid 7", 1, "olivares: an earlier upgrade of /usr/bin/olivares (pid 7) ended before it finished; its lock ended with it, and this run removed the file it left beside the binary."},
		{"", 2, "olivares: an earlier upgrade of /usr/bin/olivares ended before it finished; its lock ended with it, and this run removed the 2 files it left beside the binary."},
	} {
		if got := staleUpgradeNote("/usr/bin/olivares", tc.previous, tc.left); got != tc.want {
			t.Errorf("staleUpgradeNote(%q, %d) = %q, want %q", tc.previous, tc.left, got, tc.want)
		}
	}
}

// The upgrade's download becomes the volume's evidence by a move, not a copy through memory.
func TestTheDownloadBecomesTheEvidence(t *testing.T) {
	isolateTemp(t)
	rel := signRelease(t, newSigningKey(t), "1.8.0", []byte("applied-binary-1.8.0"))
	stageDir, dataDir := t.TempDir(), t.TempDir()
	stage := newUpgradeStage(filepath.Join(stageDir, "olivares"))
	if err := stage.download(func(w io.Writer) error { _, err := w.Write(rel.archive); return err }); err != nil {
		t.Fatal(err)
	}
	downloaded := stage.artifact
	if err := recordAppliedArtifact(dataDir, rel.manifest, rel.sig, stage, sha256hex(rel.bin)); err != nil {
		t.Fatal(err)
	}
	stage.discard()
	if _, err := os.Lstat(downloaded); !os.IsNotExist(err) {
		t.Fatalf("the download is still in the stage: %v", err)
	}
	fi, err := os.Lstat(filepath.Join(dataDir, "ota", appliedArtifactPfx+sha256hex(rel.archive)))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("evidence artifact: %v %v, want a 0600 file", fi, err)
	}
	if _, binSHA, err := verifyAppliedRelease(dataDir, rel.pub); err != nil || binSHA != sha256hex(rel.bin) {
		t.Fatalf("verify: %s %v", binSHA, err)
	}
}
