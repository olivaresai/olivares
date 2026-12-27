// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

// stampFixture is a container with a release applied, and the temporary directory its proofs go to.
type stampFixture struct {
	dataDir, image, tmp string
	priv                ed25519.PrivateKey
	rel                 appliedRelease
}

func newStampFixture(t *testing.T) stampFixture {
	t.Helper()
	f := stampFixture{tmp: isolateTemp(t), dataDir: t.TempDir(), priv: newSigningKey(t)}
	f.rel = signRelease(t, f.priv, "1.8.0", []byte("applied-binary-1.8.0"))
	f.image = filepath.Join(t.TempDir(), "olivares")
	if err := os.WriteFile(f.image, []byte("image-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := recordAppliedRelease(f.dataDir, f.rel.manifest, f.rel.sig, f.rel.archive, f.rel.bin); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f stampFixture) run(t *testing.T) handOverRun {
	t.Helper()
	return runHandOver(t, f.dataDir, f.image, "1.7.0", f.rel.pub, nil)
}

func (f stampFixture) slot() string { return appliedBinaryPath(f.dataDir) }

func (f stampFixture) dropArtifacts(t *testing.T) {
	t.Helper()
	names, _ := filepath.Glob(filepath.Join(f.dataDir, "ota", "artifact-*"))
	for _, n := range names {
		if err := os.Remove(n); err != nil {
			t.Fatal(err)
		}
	}
}

// recreate is what `docker compose up -d --force-recreate` does to the temporary directory.
func (f stampFixture) recreate(t *testing.T) {
	t.Helper()
	names, _ := filepath.Glob(filepath.Join(f.tmp, "olivares-applied-*"))
	for _, n := range names {
		if err := os.Remove(n); err != nil {
			t.Fatal(err)
		}
	}
}

// The unpack that proves the applied binary is paid once; the commands after it (a health probe
// every few seconds) rely on a stamp in the container's temporary directory, and a recreate, which
// empties that directory, brings the proof back.
func TestHandOverRemembersAProofInTheTemporaryDirectory(t *testing.T) {
	f := newStampFixture(t)
	if r := f.run(t); r.execed != f.slot() {
		t.Fatalf("first hand-over: exec = %q warned = %q", r.execed, r.warned)
	}
	if names, _ := filepath.Glob(filepath.Join(f.tmp, "olivares-applied-*")); len(names) != 1 {
		t.Fatalf("stamps = %v, want the one proof", names)
	}
	f.dropArtifacts(t) // nothing left to unpack: only a stamp can vouch for the slot now
	if r := f.run(t); r.execed != f.slot() || r.warned != "" {
		t.Fatalf("with a proof: exec = %q warned = %q, want a hand-over that unpacked nothing", r.execed, r.warned)
	}
	f.recreate(t)
	if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
		t.Fatalf("after a recreate: exec = %q warned = %q, want the release refused: it can no longer be proved", r.execed, r.warned)
	}
}

// The attack the stamp exists for. Everything on the volume is the writer's: a public signed
// manifest at the image's version or above, a binary of their own and the digest of it in
// release.json. With no artifact to prove the binary, no command may run it, however often it asks.
func TestHandOverRefusesAPlantedSlotWithForgedEvidence(t *testing.T) {
	f := newStampFixture(t)
	f.dropArtifacts(t)
	planted := []byte("#!/bin/sh\necho planted\n")
	if err := os.WriteFile(f.slot(), planted, 0o755); err != nil {
		t.Fatal(err)
	}
	editEvidence(t, f.dataDir, func(ev *appliedEvidence) { ev.BinarySHA256 = sha256hex(planted) })
	for i := 0; i < 2; i++ {
		if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
			t.Fatalf("run %d: exec = %q warned = %q, want the planted binary refused", i+1, r.execed, r.warned)
		}
	}
	if names, _ := filepath.Glob(filepath.Join(f.tmp, "olivares-applied-*")); len(names) != 0 {
		t.Fatalf("a refused release left a proof: %v", names)
	}
}

// A proof is about one manifest and one file as the filesystem knows it. Rewriting the binary in
// place with its size and mtime put back invalidates the proof once its ctime changes.
// A different signed manifest is a different proof.
func TestHandOverStampFollowsTheSlotAndTheManifest(t *testing.T) {
	f := newStampFixture(t)
	if r := f.run(t); r.execed != f.slot() || r.warned != "" {
		t.Fatalf("initial hand-over: exec = %q warned = %q", r.execed, r.warned)
	}
	if bin, _, ok := rememberedBinary(f.dataDir, f.rel.manifest, f.slot()); !ok {
		t.Fatal("initial hand-over did not leave a matching stamp")
	} else if err := bin.Close(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(f.slot())
	if err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Repeat([]byte("x"), len(f.rel.bin))
	// Coarse filesystem timestamps can keep the same ctime for a same-tick write.
	// Exercise ctime invalidation explicitly; same-tick acceptance is tracked in.
	// Waiting alone does not update ctime, so repeat the write and restore mtime.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := os.WriteFile(f.slot(), tampered, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(f.slot(), time.Now(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
		rewritten, err := os.Stat(f.slot())
		if err != nil {
			t.Fatal(err)
		}
		if rewritten.Sys().(*syscall.Stat_t).Ctim != fi.Sys().(*syscall.Stat_t).Ctim {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rewriting the slot did not advance ctime: %s", fileIdentity(rewritten))
		}
		time.Sleep(time.Millisecond)
	}
	f.dropArtifacts(t)
	recorded := f.rel
	// Without the artifact the rewritten slot cannot be proved, and the old stamp must not vouch for it.
	if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
		rewritten, err := os.Stat(f.slot())
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("stamped ctime=%+v identity=%s; rewritten ctime=%+v identity=%s",
			fi.Sys().(*syscall.Stat_t).Ctim, fileIdentity(fi),
			rewritten.Sys().(*syscall.Stat_t).Ctim, fileIdentity(rewritten))
		t.Fatalf("a rewritten slot: exec = %q warned = %q, want it refused", r.execed, r.warned)
	}
	// Restore the evidence's artifact: the slot is healed from it, not run as it is.
	if err := recordAppliedRelease(f.dataDir, recorded.manifest, recorded.sig, recorded.archive, recorded.bin); err != nil {
		t.Fatal(err)
	}
	if r := f.run(t); r.execed != f.slot() {
		t.Fatalf("after restoring the artifact: exec = %q warned = %q", r.execed, r.warned)
	}
	if got, _ := os.ReadFile(f.slot()); !bytes.Equal(got, f.rel.bin) {
		t.Fatalf("the slot holds %q, want the artifact's binary", got)
	}

	// Another signed manifest, whose artifact is not there, is not covered by the old proof.
	other := signRelease(t, f.priv, "1.9.0", []byte("applied-binary-1.9.0"))
	if err := recordAppliedRelease(f.dataDir, other.manifest, other.sig, other.archive, other.bin); err != nil {
		t.Fatal(err)
	}
	f.dropArtifacts(t)
	if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
		t.Fatalf("another manifest: exec = %q warned = %q, want the old proof not to vouch for it", r.execed, r.warned)
	}
}

// A temporary directory inside the data directory is the volume again: a proof kept there is the
// writer's to forge, and no hand-over trusts one.
func TestHandOverIgnoresAStampInTheDataDirectory(t *testing.T) {
	f := newStampFixture(t)
	inVolume := filepath.Join(f.dataDir, "tmp")
	if err := os.MkdirAll(inVolume, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", inVolume)
	first := f.run(t)
	if first.execed != f.slot() || !strings.Contains(first.warned, "inside it") {
		t.Fatalf("first: exec = %q warned = %q, want a hand-over that says why nothing is remembered", first.execed, first.warned)
	}
	f.dropArtifacts(t)
	if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
		t.Fatalf("second: exec = %q warned = %q, want no proof taken from the volume", r.execed, r.warned)
	}
}

// When the release is this image's own build there is nothing to hand over to, and nothing to
// prove: the artifact is not read, so a missing or damaged one is no news.
func TestHandOverSameBuildNeedsNoUnpack(t *testing.T) {
	f := newStampFixture(t)
	same := signRelease(t, f.priv, "1.7.0", []byte("image-binary"))
	if err := recordAppliedRelease(f.dataDir, same.manifest, same.sig, same.archive, same.bin); err != nil {
		t.Fatal(err)
	}
	f.dropArtifacts(t)
	f.rel = same
	if r := f.run(t); r.execed != "" || r.warned != "" || r.notice != "" {
		t.Fatalf("exec = %q warned = %q notice = %q, want the image to run in silence", r.execed, r.warned, r.notice)
	}
}

// A proven slot does not excuse evidence that no longer verifies: the signature and the key are
// checked on every hand-over, stamp or not.
func TestHandOverRefusesBadEvidenceEvenWithAProvenSlot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, f stampFixture) ed25519.PublicKey
		want   string
	}{
		{"a tampered manifest", func(t *testing.T, f stampFixture) ed25519.PublicKey {
			editEvidence(t, f.dataDir, func(ev *appliedEvidence) {
				ev.Manifest = bytes.Replace(ev.Manifest, []byte("1.8.0"), []byte("1.9.0"), 1)
			})
			return f.rel.pub
		}, "signature"},
		{"a missing signature", func(t *testing.T, f stampFixture) ed25519.PublicKey {
			editEvidence(t, f.dataDir, func(ev *appliedEvidence) { ev.Signature = nil })
			return f.rel.pub
		}, "signature"},
		{"a key that did not sign it", func(t *testing.T, f stampFixture) ed25519.PublicKey {
			return newSigningKey(t).Public().(ed25519.PublicKey)
		}, "signature"},
		{"a build with no OTA key", func(t *testing.T, f stampFixture) ed25519.PublicKey { return nil }, "no OTA key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStampFixture(t)
			if r := f.run(t); r.execed != f.slot() {
				t.Fatalf("setup hand-over: exec = %q warned = %q", r.execed, r.warned)
			}
			pub := tc.mutate(t, f)
			r := runHandOver(t, f.dataDir, f.image, "1.7.0", pub, nil)
			if r.execed != "" || !strings.Contains(r.warned, tc.want) {
				t.Fatalf("exec = %q warned = %q, want the image to run with a warning naming %q", r.execed, r.warned, tc.want)
			}
		})
	}
}

// The version probes `olivares upgrade` runs on a binary it is about to decide about carry a name of
// their own, so that binary answers for itself instead of handing over to the applied release.
func TestExecProbeNamesItsProbe(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build a stub binary")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	if err := os.WriteFile(src, []byte("package main\nimport (\"fmt\"; \"os\")\nfunc main(){ fmt.Println(\"olivares argv0=\" + os.Args[0]) }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	probed := filepath.Join(execCapableDir(t), "probed")
	if out, err := exec.Command("go", "build", "-o", probed, src).CombinedOutput(); err != nil {
		t.Fatalf("build the stub: %v\n%s", err, out)
	}
	line, err := execProbe(t.Context(), probed, nil, "")
	if err != nil || line != "olivares argv0="+probeArg0 {
		t.Fatalf("probe line = %q err = %v, want the probe to run under the name %q", line, err, probeArg0)
	}
}

// A volume's writer can swap the applied binary at any moment, and an honest health probe can heal it
// during an upgrade. Either way the proof must be of the file that was hashed. Here the slot is
// replaced by a planted file just after the hash: the descriptor's identity changes under the hash,
// so nothing is vouched for, the plant is overwritten by the artifact's binary, and the stamp names
// the file that was written. A stamp taken from the path afterwards would name the plant, and the
// next command would run it with no artifact left to check it.
func TestHandOverStampsTheFileItProved(t *testing.T) {
	f := newStampFixture(t)
	if err := os.WriteFile(f.slot(), f.rel.bin, 0o755); err != nil { // a healthy slot, and no stamp yet
		t.Fatal(err)
	}
	planted := []byte("#!/bin/sh\necho planted\n")
	swapped := false
	old := afterSlotHash
	afterSlotHash = func() {
		if swapped {
			return
		}
		swapped = true
		stage := f.slot() + ".plant"
		if err := os.WriteFile(stage, planted, 0o755); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(stage, f.slot()); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { afterSlotHash = old })
	if r := f.run(t); r.execed != f.slot() {
		t.Fatalf("first: exec = %q warned = %q", r.execed, r.warned)
	}
	afterSlotHash = old
	if got, _ := os.ReadFile(f.slot()); !bytes.Equal(got, f.rel.bin) {
		t.Fatalf("the slot holds %q: the planted file survived the hand-over", got)
	}
	f.dropArtifacts(t) // only a stamp can vouch now, and it must be for the file that is there
	if r := f.run(t); r.execed != f.slot() || r.warned != "" {
		t.Fatalf("second: exec = %q warned = %q, want the stamp to match the written file", r.execed, r.warned)
	}
}

// Where timestamps are coarse, a rewrite within one clock tick of the proof keeps every field of the
// slot's identity, the ctime too (observed in 122 of 200 runs on a CI runner on kernel 6.8). The test makes
// that case certain instead of racing the clock: the slot gets other bytes of the same size and its
// mtime back, and the stamp is recorded again for the identity the rewritten file has, which is the
// stamp an unchanged ctime leaves behind. The stamp must still not vouch for bytes it did not prove.
func TestHandOverRefusesASlotRewrittenWithinTheStampsClockTick(t *testing.T) {
	f := newStampFixture(t)
	if r := f.run(t); r.execed != f.slot() || r.warned != "" {
		t.Fatalf("first hand-over: exec = %q warned = %q", r.execed, r.warned)
	}
	if names, _ := filepath.Glob(filepath.Join(f.tmp, "olivares-applied-*")); len(names) != 1 {
		t.Fatalf("stamps = %v, want the one proof", names)
	}
	fi, err := os.Stat(f.slot())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.slot(), bytes.Repeat([]byte("x"), len(f.rel.bin)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f.slot(), time.Now(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	rewritten, err := os.Lstat(f.slot())
	if err != nil {
		t.Fatal(err)
	}
	// The proof's manifest and digest, and the identity as the filesystem gives it now.
	if err := rememberApplied(f.dataDir, f.rel.manifest, sha256hex(f.rel.bin), fileIdentity(rewritten)); err != nil {
		t.Fatal(err)
	}
	f.dropArtifacts(t)
	if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
		t.Fatalf("a slot rewritten within the stamp's tick: exec = %q warned = %q, want it refused", r.execed, r.warned)
	}
	// The artifact back: the slot is healed from it, not run as it is.
	if err := recordAppliedRelease(f.dataDir, f.rel.manifest, f.rel.sig, f.rel.archive, f.rel.bin); err != nil {
		t.Fatal(err)
	}
	if r := f.run(t); r.execed != f.slot() {
		t.Fatalf("after restoring the artifact: exec = %q warned = %q", r.execed, r.warned)
	}
	if got, _ := os.ReadFile(f.slot()); !bytes.Equal(got, f.rel.bin) {
		t.Fatalf("the slot holds %q, want the artifact's binary", got)
	}
}

// A stamp is trusted only if it is this user's alone: one that others can read or write could have
// been made by anyone in the container.
func TestHandOverIgnoresAStampOthersCanWrite(t *testing.T) {
	f := newStampFixture(t)
	f.run(t)
	names, _ := filepath.Glob(filepath.Join(f.tmp, "olivares-applied-*"))
	if len(names) != 1 {
		t.Fatalf("stamps = %v", names)
	}
	if err := os.Chmod(names[0], 0o666); err != nil {
		t.Fatal(err)
	}
	f.dropArtifacts(t)
	if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
		t.Fatalf("exec = %q warned = %q, want a world-writable stamp not to vouch", r.execed, r.warned)
	}
}

// Where no proof can be kept (a relative temporary directory, the data directory itself) every
// command proves in full, and says so.
func TestHandOverKeepsNoProofWhereItCannotBeTrusted(t *testing.T) {
	for _, tc := range []struct {
		name string
		tmp  func(f stampFixture) string
	}{
		{"a relative temporary directory", func(stampFixture) string { return "relative-tmp" }},
		{"the data directory itself", func(f stampFixture) string { return f.dataDir }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newStampFixture(t)
			t.Chdir(t.TempDir())
			if err := os.Mkdir("relative-tmp", 0o700); err != nil { // it exists and could hold a stamp: only the rule refuses
				t.Fatal(err)
			}
			t.Setenv("TMPDIR", tc.tmp(f))
			if r := f.run(t); r.execed != f.slot() || !strings.Contains(r.warned, "cannot remember") {
				t.Fatalf("first: exec = %q warned = %q, want a hand-over that says no proof is kept", r.execed, r.warned)
			}
			f.dropArtifacts(t)
			if r := f.run(t); r.execed != "" || !strings.Contains(r.warned, "artifact-") {
				t.Fatalf("second: exec = %q warned = %q, want no proof taken from there", r.execed, r.warned)
			}
		})
	}
}

// A data directory whose ota is a plain file (not a directory) has nothing applied, and a command
// has nothing to say about it.
func TestHandOverIsSilentWhenOtaIsNotADirectory(t *testing.T) {
	isolateTemp(t)
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "ota"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(t.TempDir(), "olivares")
	if err := os.WriteFile(image, []byte("image-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := runHandOver(t, dataDir, image, "1.7.0", newSigningKey(t).Public().(ed25519.PublicKey), nil)
	if r.execed != "" || r.warned != "" || r.notice != "" {
		t.Fatalf("exec = %q warned = %q notice = %q, want silence", r.execed, r.warned, r.notice)
	}
}

// What an upgrade writes and removes in ota/ must not be sent elsewhere by a link in its place.
func TestRecordRefusesALinkedAppliedDirectory(t *testing.T) {
	isolateTemp(t)
	rel := signRelease(t, newSigningKey(t), "1.8.0", []byte("applied-binary-1.8.0"))
	dataDir := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(dataDir, "ota")); err != nil {
		t.Fatal(err)
	}
	if err := recordAppliedRelease(dataDir, rel.manifest, rel.sig, rel.archive, rel.bin); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("err = %v, want a linked ota/ refused", err)
	}
	if names, _ := filepath.Glob(filepath.Join(elsewhere, "*")); len(names) != 0 {
		t.Fatalf("wrote through the link: %v", names)
	}
}

// A file that only carries the artifact's name must not cost the memory of its size: it is
// streamed through the hash and refused before anything is loaded.
func TestHandOverDoesNotLoadAnArtifactItHasNotHashed(t *testing.T) {
	f := newStampFixture(t)
	names, _ := filepath.Glob(filepath.Join(f.dataDir, "ota", "artifact-*"))
	if len(names) != 1 {
		t.Fatalf("artifacts = %v", names)
	}
	const size = 200 << 20 // sparse: costs no disk
	if err := os.Truncate(names[0], size); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r := f.run(t)
	runtime.ReadMemStats(&after)
	if r.execed != "" || !strings.Contains(r.warned, "SHA-256") {
		t.Fatalf("exec = %q warned = %q, want the file refused by its digest", r.execed, r.warned)
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > size/4 {
		t.Fatalf("a %d MiB file that is not the artifact cost %d MiB of allocation", size>>20, grown>>20)
	}
}

// Two starts of one image (the server and its health check) can heal the slot at the same moment
// from the same verified artifact. The other's rename replaces the file this start just wrote with
// the same bytes under a new inode: the start proves what the path names again and runs it,
// instead of giving up on the licensed build and running the image.
func TestHandOverRunsTheSlotAnotherStartHealedAtTheSameMoment(t *testing.T) {
	f := newStampFixture(t)
	if err := os.WriteFile(f.slot(), []byte("not the release"), 0o755); err != nil { // a slot to heal
		t.Fatal(err)
	}
	swapped := false
	old := afterSlotHash
	afterSlotHash = func() {
		if got, _ := os.ReadFile(f.slot()); swapped || !bytes.Equal(got, f.rel.bin) {
			return // only once this start has written the release's binary
		}
		swapped = true
		stage := f.slot() + ".other-start"
		if err := os.WriteFile(stage, f.rel.bin, 0o755); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(stage, f.slot()); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { afterSlotHash = old })
	r := f.run(t)
	if !swapped {
		t.Fatal("the other start never healed the slot: the test did not race")
	}
	if r.execed != f.slot() {
		t.Fatalf("exec = %q warned = %q, want the slot both starts healed", r.execed, r.warned)
	}
}

// Others can write in a data directory that is a volume's mount point, so they can put a directory
// of their own where ota was after the release was verified. What runs is the binary that was
// verified, from the directory it was verified in.
func TestHandOverRunsTheVerifiedBinaryWhenOtaIsReplaced(t *testing.T) {
	inAPod(t)
	f := newStampFixture(t)
	if err := os.Chmod(f.dataDir, 0o777); err != nil {
		t.Fatal(err)
	}
	ota := filepath.Dir(f.slot())
	if err := os.Chmod(ota, 0o770); err != nil { // as an fsGroup leaves it
		t.Fatal(err)
	}
	old := version
	version = "1.7.0"
	t.Cleanup(func() { version = old })
	for _, start := range []string{"first start", "start with a proof"} {
		var ran []byte
		if err := handOverToApplied(f.dataDir, f.image, f.rel.pub, io.Discard, io.Discard, func(path string) error {
			if err := os.Rename(ota, ota+".away"); err != nil {
				return err
			}
			if err := os.Mkdir(ota, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(f.slot(), []byte("another binary"), 0o755); err != nil {
				return err
			}
			var err error
			ran, err = os.ReadFile(path)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(ran, f.rel.bin) {
			t.Fatalf("%s ran %q, want the verified binary", start, ran)
		}
		if err := os.RemoveAll(ota); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(ota+".away", ota); err != nil {
			t.Fatal(err)
		}
		if got := othersWrite(t, ota); got != 0 {
			t.Fatalf("%s left ota writable by others (%04o)", start, got)
		}
	}
}

// anotherAccounts has the file or directory at path, as it is now, belong to another account.
func anotherAccounts(t *testing.T, path string) {
	t.Helper()
	want, old := inodeOf(t, path), appliedOwner
	t.Cleanup(func() { appliedOwner = old })
	appliedOwner = func(ino uint64, uid uint32) uint32 {
		if ino == want {
			return 4242
		}
		return old(ino, uid)
	}
}

func inodeOf(t *testing.T, path string) uint64 {
	t.Helper()
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		t.Fatal(err)
	}
	return st.Ino
}

// openForWriting tries to open path as another account's process would, without waiting.
func openForWriting(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err == nil {
		_ = f.Close()
	}
	return err
}

// An applied binary that others may write (every mount of a volume with an fsGroup can leave it so),
// or that another account owns, may hold the right bytes when it is hashed and other ones when it
// runs: whoever opened it meanwhile still writes to it. It is replaced by a new file, which no such
// descriptor reaches, whether or not an earlier start proved it.
func TestHandOverRewritesASlotThatIsNotTheEnginesAlone(t *testing.T) {
	for name, spoil := range map[string]func(*testing.T, string){
		"writable by its group":  func(t *testing.T, slot string) { chmod(t, slot, 0o775) },
		"writable by others":     func(t *testing.T, slot string) { chmod(t, slot, 0o757) },
		"another account's file": anotherAccounts,
	} {
		// Without an open writer only the owner and mode tell; with one the lease is not given either.
		for _, c := range []struct{ proved, writing bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
			t.Run(fmt.Sprintf("%s, proved=%v, writing=%v", name, c.proved, c.writing), func(t *testing.T) {
				f := newStampFixture(t)
				f.run(t) // heals the slot and leaves a proof
				if !c.proved {
					f.recreate(t)
				}
				before := inodeOf(t, f.slot())
				write := func() {}
				if c.writing {
					writer, err := os.OpenFile(f.slot(), os.O_WRONLY, 0)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = writer.Close() }()
					write = func() {
						if _, err := writer.WriteAt([]byte("planted"), 0); err != nil {
							t.Error(err)
						}
					}
				}
				spoil(t, f.slot())
				ran := f.runThen(t, write)
				if !bytes.Equal(ran, f.rel.bin) {
					t.Fatalf("ran %q, want the verified binary", ran)
				}
				if after := inodeOf(t, f.slot()); after == before || othersWrite(t, f.slot()) != 0 {
					t.Fatalf("the slot (inode %d, was %d) was not replaced by a private file", after, before)
				}
			})
		}
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// runThen hands over with the real version order, runs meanwhile between the last look at the applied
// binary and its exec, and returns the bytes the exec would run.
func (f stampFixture) runThen(t *testing.T, meanwhile func()) (ran []byte) {
	t.Helper()
	inAPod(t)
	old := version
	version = "1.7.0"
	defer func() { version = old }()
	var warn bytes.Buffer
	if err := handOverToApplied(f.dataDir, f.image, f.rel.pub, io.Discard, &warn, func(path string) (err error) {
		meanwhile()
		ran, err = os.ReadFile(path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if ran == nil {
		t.Fatalf("no hand-over: %s", &warn)
	}
	return ran
}

// What runs are the bytes that were hashed, also when the volume's group gets write access to
// everything in it between the two: nobody can open the binary for writing until it runs.
func TestHandOverHoldsTheBytesItHashed(t *testing.T) {
	f := newStampFixture(t)
	f.run(t)
	probe, err := os.Open(f.slot())
	if err != nil {
		t.Fatal(err)
	}
	if leased, _ := leaseSlot(probe); !leased {
		t.Skipf("the filesystem of %s has no file leases", f.dataDir)
	}
	_ = probe.Close()

	for _, start := range []string{"start with a proof", "first start"} {
		t.Run(start+", a write before the exec", func(t *testing.T) {
			ran := f.runThen(t, func() {
				chmod(t, f.slot(), 0o777)
				if err := openForWriting(f.slot()); !errors.Is(err, unix.EAGAIN) {
					t.Errorf("opening the proved binary for writing = %v, want it held", err)
				}
			})
			if !bytes.Equal(ran, f.rel.bin) {
				t.Fatalf("ran %q, want the verified binary", ran)
			}
		})
		f.recreate(t)
	}
	t.Run("a writer that comes during the hash", func(t *testing.T) {
		came, old := 0, afterSlotHash
		afterSlotHash = func() {
			if came++; came == 1 {
				if err := openForWriting(f.slot()); !errors.Is(err, unix.EAGAIN) {
					t.Errorf("opening the binary for writing = %v, want it held", err)
				}
			}
		}
		defer func() { afterSlotHash = old }()
		if ran := f.runThen(t, func() {}); !bytes.Equal(ran, f.rel.bin) || came < 2 {
			t.Fatalf("ran %q after %d looks, want the verified binary proved again", ran, came)
		}
	})
}

// A directory put at ota before the start, with a release in it that verifies: it is not the
// engine's, so nothing in it runs. The image does, and the reason is said once.
func TestHandOverIgnoresAnOtaThatIsNotTheEngines(t *testing.T) {
	for name, tc := range map[string]struct {
		put  func(t *testing.T, ota string)
		want string
	}{
		"another account's directory": {anotherAccounts, "belongs to user id 4242"},
		"a link to a directory": {func(t *testing.T, ota string) {
			if err := os.Rename(ota, ota+".theirs"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(ota+".theirs", ota); err != nil {
				t.Fatal(err)
			}
		}, "is not a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStampFixture(t)
			chmod(t, f.dataDir, 0o777)
			if r := f.run(t); r.execed != f.slot() { // leaves a healthy slot and a proof of it
				t.Fatalf("exec = %q warned = %q", r.execed, r.warned)
			}
			tc.put(t, filepath.Dir(f.slot()))
			r := f.run(t)
			if r.err != nil || r.execed != "" {
				t.Fatalf("exec = %q err = %v, want the image to run", r.execed, r.err)
			}
			if strings.Count(r.warned, "ignoring the applied release") != 1 || !strings.Contains(r.warned, tc.want) {
				t.Fatalf("warned = %q, want it to say once that ota %s", r.warned, tc.want)
			}
			// Nothing else takes it for an applied release or adds to it.
			if _, _, err := readAppliedEvidence(f.dataDir, f.rel.pub); !errors.Is(err, errOTAVolumeUnsafe) {
				t.Errorf("its evidence = %v, want it refused", err)
			}
			if err := ensureAppliedDir(filepath.Dir(f.slot())); err == nil {
				t.Error("an upgrade would install there")
			}
		})
	}
}

// The verified binary, started from an ota that was renamed at once, does not take itself for the
// image and hand over to the directory now at that path.
func TestHandOverFromARenamedOtaIsNotRepeated(t *testing.T) {
	f := newStampFixture(t)
	f.run(t)
	ota := filepath.Dir(f.slot())
	if err := os.Rename(ota, ota+".away"); err != nil {
		t.Fatal(err)
	}
	if err := recordAppliedRelease(f.dataDir, f.rel.manifest, f.rel.sig, f.rel.archive, f.rel.bin); err != nil {
		t.Fatal(err)
	}
	if r := runHandOver(t, f.dataDir, filepath.Join(ota+".away", binaryName), "1.7.0", f.rel.pub, nil); r.execed != "" || r.warned != "" {
		t.Fatalf("exec = %q warned = %q, want it to go on as it is", r.execed, r.warned)
	}
}

// A command run as root heals the slot for the account ota belongs to.
func TestHandOverAsRootGivesTheSlotToTheOwnerOfOta(t *testing.T) {
	f := newStampFixture(t)
	gave := ""
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:    func() bool { return true },
		ChownFile: func(_ *os.File, uid, gid int) error { gave = fmt.Sprintf("%d:%d", uid, gid); return nil },
	}))
	if r := f.run(t); r.err != nil || r.execed != f.slot() {
		t.Fatalf("exec = %q err = %v warned = %q", r.execed, r.err, r.warned)
	}
	if want := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()); gave != want && os.Getuid() != 0 {
		t.Fatalf("the slot was given to %q, want %s", gave, want)
	}
}

// The exec itself, in a process of its own: the program runs from the open file, with this process's
// arguments, and is not ended by the kernel's word that a writer waits for that file.
func TestHandOverStartsTheOpenFile(t *testing.T) {
	const env = "OLIVARES_TEST_HAND_OVER"
	if args := strings.Split(os.Getenv(env), "|"); len(args) == 3 {
		pub, err := hex.DecodeString(args[2])
		if err != nil {
			t.Fatal(err)
		}
		inAPod(t)
		version = "1.7.0"
		t.Fatal(handOverToApplied(args[0], args[1], ed25519.PublicKey(pub), io.Discard, os.Stderr, func(path string) error {
			_ = openForWriting(appliedBinaryPath(args[0]))
			return execApplied(path)
		}))
	}
	echo, err := exec.LookPath("echo")
	if err != nil {
		t.Skip(err)
	}
	program, err := os.ReadFile(echo)
	if err != nil {
		t.Fatal(err)
	}
	// The stand-in runs under the slot's name, not its own. An echo that is one program for many utilities
	// (uutils, busybox) looks at the name of its file and refuses that; it cannot stand in for the release.
	renamed := filepath.Join(t.TempDir(), binaryName)
	if err := os.WriteFile(renamed, program, 0o700); err != nil {
		t.Fatal(err)
	}
	probe := exec.Command(renamed, "stands in")
	probe.Args[0] = "echo"
	if out, err := probe.Output(); err != nil || strings.TrimSpace(string(out)) != "stands in" {
		t.Skipf("%s does not run under another file name (%v): no stand-in program on this system", echo, err)
	}
	isolateTemp(t)
	dataDir := t.TempDir()
	rel := signRelease(t, newSigningKey(t), "1.8.0", program)
	if err := recordAppliedRelease(dataDir, rel.manifest, rel.sig, rel.archive, rel.bin); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHandOverStartsTheOpenFile$", "handed over")
	cmd.Args[0] = "echo"
	cmd.Env = append(os.Environ(), env+"="+dataDir+"|"+os.Args[0]+"|"+hex.EncodeToString(rel.pub))
	if out, err := cmd.CombinedOutput(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "$ handed over") {
		t.Fatalf("%v: %q, want the program's output", err, out)
	}
}
