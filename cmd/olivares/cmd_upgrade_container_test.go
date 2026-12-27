// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// realInContainer is the production container test, kept before any test stands another in.
var realInContainer = inContainer

// containerUpgrade runs `olivares upgrade` as the image binary against f, into dataDir.
func containerUpgrade(t *testing.T, f *updFixture, dataDir string, extra ...string) (string, error) {
	t.Helper()
	args := append([]string{"--endpoint", f.server.URL, "--pubkey", f.pubB64,
		"--os", "linux", "--arch", "amd64", "--yes", "--data-dir", dataDir}, extra...)
	return runUpgradeCmd(t, args...)
}

// startsApplied replays what a recreated container does: the image binary hands over, and the
// path it would exec is returned ("" when it would keep running).
func startsApplied(t *testing.T, f *updFixture, dataDir, image string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(f.pubB64)
	if err != nil {
		t.Fatal(err)
	}
	var execed string
	var warn strings.Builder
	if err := handOverToApplied(dataDir, image, ed25519.PublicKey(raw), io.Discard, &warn, func(p string) error {
		execed = execedFile(p)
		return nil
	}); err != nil {
		t.Fatalf("hand-over: %v", err)
	}
	if execed == "" {
		t.Logf("hand-over kept the image: %s", warn.String())
	}
	return execed
}

// asContainerImage makes this process look like an image binary at imagePath, stamped ver,
// running in a container whose data volume is dataDir.
func asContainerImage(t *testing.T, imagePath, ver string) {
	t.Helper()
	isolateTemp(t) // the container's temporary directory: where proofs of the applied binary are kept
	oldBin, oldIn, oldVer := runningBinary, inContainer, version
	runningBinary = func() (string, error) { return imagePath, nil }
	inContainer = func() bool { return true }
	version = ver
	t.Cleanup(func() { runningBinary, inContainer, version = oldBin, oldIn, oldVer })
}

// TestUpgradeInContainerLeavesTheImageAlone is the reproducer for the Business container
// that lost its OTA-applied binary on `docker compose up -d --force-recreate`: the upgrade
// replaced /usr/local/bin/olivares, a file of the image layer, and a recreate brings the
// image's file back. In a container the image is immutable and the data volume is not, so
// the upgrade must install into the volume and leave the image binary alone.
func TestUpgradeInContainerLeavesTheImageAlone(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1 := buildStub(t, "1.7.0")
	v2 := buildStub(t, "1.8.0")
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")

	if _, err := runUpgradeCmd(t, "--endpoint", f.server.URL, "--pubkey", f.pubB64,
		"--os", "linux", "--arch", "amd64", "--yes", "--data-dir", dataDir); err != nil {
		t.Fatalf("upgrade in a container: %v", err)
	}
	if got := runsVersion(t, image); !strings.Contains(got, "1.7.0") {
		t.Fatalf("the image binary was replaced (%q): a recreate brings the old one back and the upgrade is lost", got)
	}
	applied := filepath.Join(dataDir, "ota", "olivares")
	if got := runsVersion(t, applied); !strings.Contains(got, "1.8.0") {
		t.Fatalf("the data volume holds %q at %s, want the applied 1.8.0", got, applied)
	}
	// The write side and the read side meet here: the recreated container's image binary must
	// accept the evidence this very upgrade stored and start the applied release.
	if got := startsApplied(t, f, dataDir, image); got != applied {
		t.Fatalf("after a recreate the image binary would exec %q, want %q", got, applied)
	}
}

func TestUpgradeInContainerAppliesOverAnExistingRelease(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2, v3 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0"), buildStub(t, "1.9.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	applied := filepath.Join(dataDir, "ota", "olivares")

	_, priv, _ := ed25519.GenerateKey(nil) // one deployment, one OTA key
	f2 := newUpdFixtureSignedBy(t, priv, "1.8.0", "1.6.0", v2)
	if _, err := containerUpgrade(t, f2, dataDir); err != nil {
		t.Fatalf("first upgrade: %v", err)
	}
	f3 := newUpdFixtureSignedBy(t, priv, "1.9.0", "1.6.0", v3)
	if _, err := containerUpgrade(t, f3, dataDir); err != nil {
		t.Fatalf("second upgrade: %v", err)
	}
	if got := runsVersion(t, image); !strings.Contains(got, "1.7.0") {
		t.Fatalf("the image binary changed: %q", got)
	}
	if got := runsVersion(t, applied); !strings.Contains(got, "1.9.0") {
		t.Fatalf("the volume runs %q, want 1.9.0", got)
	}
	if got := startsApplied(t, f3, dataDir, image); got != applied {
		t.Fatalf("a recreate would exec %q, want the second release at %s", got, applied)
	}
	// No backup stays: the next start rebuilds the slot from the evidence, so a backup is no
	// rollback, and each upgrade would otherwise leave one more full binary in the volume.
	if backups, _ := filepath.Glob(applied + ".bak-*"); len(backups) != 0 {
		t.Fatalf("backups = %v, want none", backups)
	}
	// What the volume holds is private to the engine's uid; only the binary is executable.
	artifacts, _ := filepath.Glob(filepath.Join(dataDir, "ota", "artifact-*"))
	want := map[string]os.FileMode{
		filepath.Join(dataDir, "ota"): 0o700,
		applied:                       0o755,
		filepath.Join(dataDir, "ota", "release.json"): 0o600,
	}
	for _, a := range artifacts {
		want[a] = 0o600
	}
	if len(artifacts) != 1 {
		t.Fatalf("artifacts = %v, want only the current release's", artifacts)
	}
	for path, mode := range want {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != mode {
			t.Fatalf("%s: mode %v (%v), want %v", path, fi.Mode().Perm(), err, mode)
		}
	}
}

func TestUpgradeInContainerIgnoresAStaleAppliedBinary(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v0, v1, v2 := buildStub(t, "1.6.0"), buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	applied := filepath.Join(dataDir, "ota", "olivares")
	if err := os.MkdirAll(filepath.Dir(applied), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(applied, v0, 0o755); err != nil {
		t.Fatal(err)
	}
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)
	out, err := containerUpgrade(t, f, dataDir)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if !strings.Contains(out, "current:   1.7.0") {
		t.Fatalf("the guards were decided about the stale applied binary, not the newer image:\n%s", out)
	}
	if got := runsVersion(t, applied); !strings.Contains(got, "1.8.0") {
		t.Fatalf("the slot runs %q, want the applied 1.8.0 over the stale 1.6.0", got)
	}
	if backups, _ := filepath.Glob(applied + ".bak-*"); len(backups) != 0 {
		t.Fatalf("backups = %v, want none (a copy of the image is no rollback)", backups)
	}
}

func TestUpgradeInContainerCheckAndTargetLeaveTheVolumeAlone(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)

	if _, err := containerUpgrade(t, f, dataDir, "--check"); err != nil {
		t.Fatalf("--check: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "ota")); err == nil {
		t.Fatal("--check wrote into the data volume")
	}
	explicit := writeTarget(t, v1)
	if _, err := containerUpgrade(t, f, dataDir, "--target", explicit); err != nil {
		t.Fatalf("--target: %v", err)
	}
	if got := runsVersion(t, explicit); !strings.Contains(got, "1.8.0") {
		t.Fatalf("an explicit --target must still be upgraded in place: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "ota")); err == nil {
		t.Fatal("an explicit --target used the data volume")
	}
}

func TestUpgradeInContainerReportsMissingEvidence(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	// A directory where release.json belongs makes the evidence unwritable.
	if err := os.MkdirAll(filepath.Join(dataDir, "ota", "release.json", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)
	_, err := containerUpgrade(t, f, dataDir)
	if err == nil || !strings.Contains(err.Error(), "the next start runs the release applied before it, or the image if there was none") {
		t.Fatalf("err = %v, want the upgrade to say which binary the next start runs", err)
	}
	if got := runsVersion(t, image); !strings.Contains(got, "1.7.0") {
		t.Fatalf("the image binary changed: %q", got)
	}
}

// A failed download must not leave a copy of the image in the volume: the slot is seeded only
// once the artifact is in hand.
func TestUpgradeInContainerLeavesNoCopyWhenTheDownloadFails(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)
	f.corrupt = true

	if _, err := containerUpgrade(t, f, dataDir); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("err = %v, want a byte-flipped artifact refused by its digest", err)
	}
	// The upgrade lock is a persistent file next to its target, here and beside any binary; the
	// copy of the image and the evidence of a release are what must not be left.
	all, _ := filepath.Glob(filepath.Join(dataDir, "ota", "*"))
	var left []string
	for _, p := range all {
		if !strings.HasSuffix(p, upgradeLockSuffix) {
			left = append(left, p)
		}
	}
	if len(left) != 0 {
		t.Fatalf("a failed upgrade left %v in the volume", left)
	}
}

// After a recreate `olivares upgrade` runs as the applied binary: the hand-over presents the slot
// as the running executable, stamped with its own version. The next upgrade must work from there,
// keep the image alone and refuse a release that is not newer than the slot.
func TestUpgradeInContainerRunsFromTheAppliedBinary(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2, v3 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0"), buildStub(t, "1.9.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	applied := filepath.Join(dataDir, "ota", "olivares")
	_, priv, _ := ed25519.GenerateKey(nil)

	f2 := newUpdFixtureSignedBy(t, priv, "1.8.0", "1.6.0", v2)
	if _, err := containerUpgrade(t, f2, dataDir); err != nil {
		t.Fatalf("first upgrade: %v", err)
	}
	// What a recreated container does: the image binary hands over, and the slot is what runs.
	runningBinary = func() (string, error) { return applied, nil }
	version = "1.8.0"

	f3 := newUpdFixtureSignedBy(t, priv, "1.9.0", "1.6.0", v3)
	if _, err := containerUpgrade(t, f3, dataDir); err != nil {
		t.Fatalf("upgrade run as the applied binary: %v", err)
	}
	if got := runsVersion(t, applied); !strings.Contains(got, "1.9.0") {
		t.Fatalf("the slot runs %q, want 1.9.0", got)
	}
	if got := runsVersion(t, image); !strings.Contains(got, "1.7.0") {
		t.Fatalf("the image binary changed: %q", got)
	}
	version = "1.7.0" // a recreate starts the image binary again
	if got := startsApplied(t, f3, dataDir, image); got != applied {
		t.Fatalf("a recreate would exec %q, want %q", got, applied)
	}
	version = "1.9.0" // and the hand-over runs the slot again
	// The slot is already at 1.9.0: the same release is not an upgrade, an older one is a downgrade.
	before, _ := os.ReadFile(applied)
	out, err := containerUpgrade(t, f3, dataDir)
	if err != nil || !strings.Contains(out, "up to date") {
		t.Fatalf("same release: err = %v out:\n%s", err, out)
	}
	if _, err := containerUpgrade(t, f2, dataDir); err == nil {
		t.Fatal("a downgrade of the applied binary was installed without --force-rollback")
	}
	if after, _ := os.ReadFile(applied); !bytes.Equal(before, after) {
		t.Fatal("a refused upgrade changed the applied binary")
	}
}

// The issue's own command: `olivares upgrade --enterprise` in a container keeps the release in
// the volume, so a recreate starts it again. The fixture models the licensed download route.
func TestUpgradeEnterpriseInContainerSurvivesARecreate(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	installDevLicense(t, dataDir)
	asContainerImage(t, image, "1.7.0")
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)

	out, err := containerUpgrade(t, f, dataDir, "--enterprise", "--download-protocol", "legacy", "--token", "tkn")
	if err != nil {
		t.Fatalf("upgrade --enterprise in a container: %v\n%s", err, out)
	}
	applied := filepath.Join(dataDir, "ota", "olivares")
	if got := runsVersion(t, image); !strings.Contains(got, "1.7.0") {
		t.Fatalf("the image binary was replaced: %q", got)
	}
	if got := startsApplied(t, f, dataDir, image); got != applied {
		t.Fatalf("after a recreate the image binary would exec %q, want %q", got, applied)
	}
	// The fixture's key is not the one this test binary embeds, and the output must say so.
	if !strings.Contains(out, "not the key embedded in this image") {
		t.Fatalf("the output does not warn that a recreate will not start a release verified with another key:\n%s", out)
	}
}

func TestInContainerExcludesKubernetes(t *testing.T) {
	marker := filepath.Join(t.TempDir(), ".dockerenv")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	old := containerMarkers
	containerMarkers = []string{marker}
	t.Cleanup(func() { containerMarkers = old })

	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if !inContainer() {
		t.Fatal("a Docker container (marker present) is not recognized")
	}
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	if inContainer() {
		t.Fatal("a Kubernetes pod is declarative: `olivares upgrade` must not move its binary into the volume")
	}
	containerMarkers = []string{filepath.Join(t.TempDir(), "absent")}
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	if inContainer() {
		t.Fatal("a host without a marker was taken for a container")
	}
}

func TestDataDirFromArgs(t *testing.T) {
	t.Setenv("OLIVARES_DATA_DIR", "/from/env")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"serve", "--data-dir", "/a"}, "/a"},
		{[]string{"serve", "--data-dir=/b", "--listen", ":1"}, "/b"},
		{[]string{"--data-dir", "/c", "upgrade"}, "/c"},
		{[]string{"serve", "--data-dir"}, "/from/env"},
		{[]string{"serve", "--data-dir", "/a", "--data-dir", "/z"}, "/z"},
		{[]string{"serve", "--data-dir=/a", "--data-dir=/z"}, "/z"},
		{[]string{"serve", "--data-dir="}, "/from/env"},
		{[]string{"version"}, "/from/env"},
		{[]string{"agent", "--data-dir", "/a", "--", "--data-dir", "/z"}, "/a"}, // after `--` it is somebody else's argument
		{[]string{"--", "--data-dir", "/z"}, "/from/env"},
		{[]string{"serve", "--data-dir", "relative/dir"}, "relative/dir"}, // made absolute by the caller
	} {
		if got := dataDirFromArgs(tc.args); got != tc.want {
			t.Errorf("dataDirFromArgs(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

// Outside a container nothing changes: with no --target the upgrade replaces the binary it runs
// from, and no ota/ appears. A Kubernetes pod is declarative and counts as outside too. Without
// these two, dropping the container test from runUpgrade would send every host upgrade into a
// directory nothing ever executes from.
func TestUpgradeOutsideAContainerReplacesTheBinaryInPlace(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	marker := filepath.Join(t.TempDir(), ".dockerenv")
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		set  func(t *testing.T)
	}{
		{"a host", func(t *testing.T) { inContainer = func() bool { return false } }},
		{"a Kubernetes pod", func(t *testing.T) {
			inContainer = realInContainer // the production test, on a host that shows a container marker
			old := containerMarkers
			containerMarkers = []string{marker}
			t.Cleanup(func() { containerMarkers = old })
			t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v1, v2 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
			image := writeTarget(t, v1)
			dataDir := execCapableDir(t)
			asContainerImage(t, image, "1.7.0")
			tc.set(t) // after asContainerImage, which stands a container in
			f := newUpdFixture(t, "1.8.0", "1.6.0", v2)
			out, err := containerUpgrade(t, f, dataDir)
			if err != nil {
				t.Fatalf("upgrade: %v\n%s", err, out)
			}
			if got := runsVersion(t, image); !strings.Contains(got, "1.8.0") {
				t.Fatalf("the running binary was not replaced in place: %q", got)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "ota")); err == nil {
				t.Fatal("an upgrade outside a container wrote into the data volume")
			}
			if backups, _ := filepath.Glob(image + ".bak-*"); len(backups) != 1 {
				t.Fatalf("backups = %v, want the one beside the binary that was replaced", backups)
			}
			if strings.Contains(out, "kept:") || strings.Contains(out, "data volume") {
				t.Fatalf("a container note outside a container:\n%s", out)
			}
		})
	}
}

// An upgrade whose candidate does not run after the swap is rolled back by the swap itself. In a
// container that must leave the previous release applied and verifiable, with nothing new stored.
func TestUpgradeInContainerRolledBackKeepsThePreviousRelease(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1, v2 := buildStub(t, "1.7.0"), buildStub(t, "1.8.0")
	flaky := buildFlakyStub(t, filepath.Join(t.TempDir(), "sentinel"))
	image := writeTarget(t, v1)
	dataDir := execCapableDir(t)
	asContainerImage(t, image, "1.7.0")
	applied := filepath.Join(dataDir, "ota", "olivares")
	_, priv, _ := ed25519.GenerateKey(nil)

	f2 := newUpdFixtureSignedBy(t, priv, "1.8.0", "1.6.0", v2)
	if _, err := containerUpgrade(t, f2, dataDir); err != nil {
		t.Fatalf("first upgrade: %v", err)
	}
	evidence, _ := os.ReadFile(filepath.Join(dataDir, "ota", "release.json"))

	f3 := newUpdFixtureSignedBy(t, priv, "1.9.0", "1.6.0", flaky)
	if _, err := containerUpgrade(t, f3, dataDir); err == nil {
		t.Fatal("a candidate that does not run after the swap was installed")
	}
	if got := runsVersion(t, applied); !strings.Contains(got, "1.8.0") {
		t.Fatalf("the slot runs %q after the rollback, want the previous 1.8.0", got)
	}
	if after, _ := os.ReadFile(filepath.Join(dataDir, "ota", "release.json")); !bytes.Equal(evidence, after) {
		t.Fatal("a rolled-back upgrade replaced the stored evidence")
	}
	if got := startsApplied(t, f2, dataDir, image); got != applied {
		t.Fatalf("a recreate would exec %q, want the previous release at %s", got, applied)
	}
}

// A container upgrade runs the files it proved, whatever their paths name by then: the applied
// binary it asks for its version, and the candidate it swaps in.
func TestTheUpgradeRunsTheFilesItProved(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("a release is applied from a data volume on Linux only")
	}
	says := func(what string) []byte { return []byte("#!/bin/sh\necho 'olivares " + what + "'\n") }
	replace := func(path string, with []byte) {
		t.Helper()
		if err := os.WriteFile(path+".other", with, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".other", path); err != nil {
			t.Fatal(err)
		}
	}
	dir := execCapableDir(t)

	t.Run("a probe of a held file", func(t *testing.T) {
		slot := filepath.Join(dir, "slot")
		if err := os.WriteFile(slot, says("proved"), 0o755); err != nil {
			t.Fatal(err)
		}
		held, _, ok := openProvedSlot(slot, hexSHA(string(says("proved"))))
		if !ok {
			t.Fatal("the slot was not proved")
		}
		defer func() { _ = held.Close() }()
		replace(slot, says("planted"))
		if line, err := execProbe(t.Context(), slot, held, ""); err != nil || line != "olivares proved" {
			t.Fatalf("probe = %q, %v, want the file that was proved", line, err)
		}
	})

	t.Run("a candidate replaced before it is opened", func(t *testing.T) {
		target, tmp := filepath.Join(dir, "target-a"), filepath.Join(dir, "candidate-a")
		ran := filepath.Join(t.TempDir(), "ran")
		for path, body := range map[string][]byte{target: says("previous"), tmp: []byte("#!/bin/sh\ntouch '" + ran + "'\necho olivares planted\n")} {
			if err := os.WriteFile(path, body, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := atomicSwapStaged(target, tmp, hexSHA(string(says("candidate"))), ""); err == nil || !strings.Contains(err.Error(), "changed after it was unpacked") {
			t.Fatalf("swap of a replaced candidate = %v, want the refusal", err)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Fatal("the planted candidate ran")
		}
		if got, _ := os.ReadFile(target); !bytes.Equal(got, says("previous")) {
			t.Fatalf("the target holds %q, want the previous binary", got)
		}
		if _, err := os.Lstat(tmp); err == nil {
			t.Fatal("the refused candidate was left behind")
		}
		fds, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, fd := range fds {
			if name, _ := os.Readlink("/proc/self/fd/" + fd.Name()); strings.HasPrefix(name, tmp) {
				t.Fatalf("the refused candidate is still open: %s", name)
			}
		}
	})

	t.Run("a candidate somebody still has open for writing", func(t *testing.T) {
		target, tmp := filepath.Join(dir, "target-c"), filepath.Join(dir, "candidate-c")
		for path, body := range map[string][]byte{target: says("previous"), tmp: says("candidate")} {
			if err := os.WriteFile(path, body, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		probe, err := os.Open(tmp)
		if err != nil {
			t.Fatal(err)
		}
		leased, _ := leaseSlot(probe)
		_ = probe.Close()
		if !leased {
			t.Skipf("the filesystem of %s has no file leases", dir)
		}
		writer, err := os.OpenFile(tmp, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = writer.Close() }()
		if _, _, err := atomicSwapStaged(target, tmp, hexSHA(string(says("candidate"))), ""); err == nil || !strings.Contains(err.Error(), "still open for writing") {
			t.Fatalf("swap of a candidate open for writing = %v, want the refusal", err)
		}
		if got, _ := os.ReadFile(target); !bytes.Equal(got, says("previous")) {
			t.Fatalf("the target holds %q, want the previous binary", got)
		}
	})

	t.Run("a candidate replaced while it is probed", func(t *testing.T) {
		target, tmp := filepath.Join(dir, "target-b"), filepath.Join(dir, "candidate-b")
		planted, ran := filepath.Join(dir, "planted-b"), filepath.Join(t.TempDir(), "ran")
		// The candidate itself puts another file at its path during its first probe.
		candidate := []byte("#!/bin/sh\n[ -e '" + planted + "' ] && mv '" + planted + "' '" + tmp + "'\necho olivares candidate\n")
		for path, body := range map[string][]byte{target: says("previous"), tmp: candidate, planted: []byte("#!/bin/sh\ntouch '" + ran + "'\necho olivares planted\n")} {
			if err := os.WriteFile(path, body, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := atomicSwapStaged(target, tmp, hexSHA(string(candidate)), ""); err == nil || !strings.Contains(err.Error(), "rolled back to the previous binary") {
			t.Fatalf("swap of a candidate replaced under the probe = %v, want the rollback", err)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Fatal("the planted file ran")
		}
		if got, _ := os.ReadFile(target); !bytes.Equal(got, says("previous")) {
			t.Fatalf("the target holds %q after the rollback, want the previous binary", got)
		}
	})
}

// A server that runs the applied release starts its upgrades through the image's binary, which
// proves the release again before it hands over, never from the path in the data volume.
func TestAServerOnTheAppliedReleaseUpgradesThroughTheImage(t *testing.T) {
	if !canReexec {
		t.Skip("no release is applied from a data volume here")
	}
	image := filepath.Join(execCapableDir(t), "olivares")
	if err := os.WriteFile(image, []byte("#!/bin/sh\necho \"image $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	asContainerImage(t, image, "1.7.0")
	t.Setenv(envHandedOverFrom, image)
	out, err := runSelfUpgrade(t.Context(), []string{"upgrade", "--check"})
	if err != nil || strings.TrimSpace(string(out)) != "image upgrade --check" {
		t.Fatalf("the upgrade ran %q, %v, want the image's binary", out, err)
	}
}
