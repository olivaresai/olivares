// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// UPGRADE-OOM-137: `olivares upgrade` held the artifact, the unpacked archive and the binary in
// memory, and a 3 GiB host with no swap killed it unpacking the 495 MiB Business binary. The real
// command upgrades a binary padded to 256 MiB here; what it allocates must not grow with that size.
func TestUpgradeMemoryStaysBoundedWhateverTheReleaseSize(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	const pad = 256 << 20
	v1 := buildStub(t, "1.7.0")
	v2 := buildStub(t, "1.8.0")
	// Zeros after the executable: it still runs, and the archive stays small to serve.
	size := len(v2) + pad
	f := newUpdFixture(t, "1.8.0", "1.6.0", append(append(make([]byte, 0, size), v2...), make([]byte, pad)...))
	target := writeTarget(t, v1)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := runUpgradeCmd(t, "--endpoint", f.server.URL, "--pubkey", f.pubB64,
		"--target", target, "--os", "linux", "--arch", "amd64", "--yes", "--data-dir", t.TempDir())
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if got := runsVersion(t, target); !strings.Contains(got, "1.8.0") {
		t.Fatalf("target not upgraded: %q", got)
	}
	if fi, err := os.Stat(target); err != nil || fi.Size() != int64(size) {
		t.Fatalf("installed %v (err %v), want the %d bytes of the release", fi, err, size)
	}
	grown := after.TotalAlloc - before.TotalAlloc
	t.Logf("a %d MiB binary was upgraded with %d MiB allocated in all", size>>20, grown>>20)
	if grown > pad/8 {
		t.Fatalf("upgrading a %d MiB binary allocated %d MiB: the release passed through memory", size>>20, grown>>20)
	}
}

// A run killed before it finished (for memory, as on that host) leaves its lock file and its
// download beside the binary. The next run says so in one sentence and removes what it left;
// the kernel had released the lock with the process.
func TestAnUpgradeSaysWhenTheLastOneDiedAndClearsWhatItLeft(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain not available to build stub binaries")
	}
	v1 := buildStub(t, "1.7.0")
	v2 := buildStub(t, "1.8.0")
	f := newUpdFixture(t, "1.8.0", "1.6.0", v2)
	target := writeTarget(t, v1)
	lock := target + ".upgrade-lock"
	if err := os.WriteFile(lock, []byte("pid 4242 upgrading\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, base := filepath.Dir(target), filepath.Base(target)
	left := []string{
		filepath.Join(dir, "."+base+".upgrade-download-1234"),
		filepath.Join(dir, "."+base+".upgrade-new-5678"),
	}
	for _, p := range left {
		if err := os.WriteFile(p, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runUpgradeCmd(t, "--endpoint", f.server.URL, "--pubkey", f.pubB64,
		"--target", target, "--os", "linux", "--arch", "amd64", "--yes", "--data-dir", t.TempDir())
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	want := "olivares: an earlier upgrade of " + target + " (pid 4242) ended before it finished; its lock ended with it, and this run removed the 2 files it left beside the binary."
	if strings.Count(out, want) != 1 {
		t.Fatalf("output does not say once %q:\n%s", want, out)
	}
	for _, p := range left {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s is still there (%v)", p, err)
		}
	}
	if got := runsVersion(t, target); !strings.Contains(got, "1.8.0") {
		t.Fatalf("target not upgraded: %q", got)
	}
	// A run that finishes leaves nothing for the next one to report.
	if b, err := os.ReadFile(lock); err != nil || len(b) != 0 {
		t.Fatalf("lock file after a finished run = %q (err %v), want empty", b, err)
	}
}
