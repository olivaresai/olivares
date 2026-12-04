// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Only the private, read-only mappings of the binary itself, with no copy-on-write page, are
// given back: never a writable mapping, another file's, a shared one, or one a relocation wrote.
func TestReleasableSpansKeepsOnlyCleanReadOnlyMappingsOfTheBinary(t *testing.T) {
	const exe = "/usr/local/bin/olivares"
	smaps := `00400000-02000000 r-xp 00000000 fd:01 1234                               /usr/local/bin/olivares
Size:              28672 kB
Rss:               29144 kB
Anonymous:             0 kB
VmFlags: rd ex mr mw me dw sd
02000000-04000000 r--p 01c00000 fd:01 1234                               /usr/local/bin/olivares
Rss:               30772 kB
Anonymous:             0 kB
04000000-04100000 rw-p 03c00000 fd:01 1234                               /usr/local/bin/olivares
Rss:                2432 kB
Anonymous:           524 kB
04100000-04200000 r--p 03d00000 fd:01 1234                               /usr/local/bin/olivares
Rss:                  64 kB
Anonymous:             4 kB
04200000-04300000 r--s 00000000 fd:01 1234                               /usr/local/bin/olivares
Rss:                  64 kB
Anonymous:             0 kB
7f0000000000-7f0000100000 r--p 00000000 fd:01 99                         /usr/lib/locale/C.utf8/LC_CTYPE
Rss:                  12 kB
Anonymous:             0 kB
c000000000-c004000000 rw-p 00000000 00:00 0
Rss:               25456 kB
Anonymous:         25456 kB
7ffd00000000-7ffd00021000 rw-p 00000000 00:00 0                          [stack]
Rss:                  16 kB
Anonymous:            16 kB
`
	got := releasableSpans(strings.NewReader(smaps), exe)
	want := []span{{0x00400000, 0x02000000}, {0x02000000, 0x04000000}}
	if len(got) != len(want) {
		t.Fatalf("releasable spans = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("releasable spans = %#v, want %#v", got, want)
		}
	}

	// A binary replaced in place runs from a deleted file: the kernel names it so in both places.
	deleted := strings.ReplaceAll(smaps, exe, exe+" (deleted)")
	if n := len(releasableSpans(strings.NewReader(deleted), exe+" (deleted)")); n != 2 {
		t.Fatalf("a deleted binary's read-only mappings: %d releasable, want 2", n)
	}
	// Another binary's mappings are never this process's to drop.
	if n := len(releasableSpans(strings.NewReader(smaps), "/usr/bin/other")); n != 0 {
		t.Fatalf("%d spans released for a binary that is not mapped, want none", n)
	}
	// A mapping whose Anonymous line is missing from a cut read is not known clean.
	cut := smaps[:strings.Index(smaps, "Anonymous:             0 kB\nVmFlags")]
	if got := releasableSpans(strings.NewReader(cut), exe); len(got) != 0 {
		t.Fatalf("a mapping read without its Anonymous line gives %#v, want nothing released", got)
	}
}

// exeReadOnlyRSS is the resident size, in kB, of the private read-only mappings of the
// binary process pid runs.
func exeReadOnlyRSS(t *testing.T, pid int) int {
	t.Helper()
	p := "/proc/" + strconv.Itoa(pid)
	exe, err := os.Readlink(p + "/exe")
	if err != nil {
		t.Fatal(err)
	}
	smaps, err := os.ReadFile(p + "/smaps")
	if err != nil {
		t.Fatal(err)
	}
	total, in := 0, false
	sc := bufio.NewScanner(bytes.NewReader(smaps))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 6 && strings.Contains(f[0], "-") {
			in = len(f[1]) == 4 && f[1][1] == '-' && f[1][3] == 'p' && strings.Join(f[5:], " ") == exe
			continue
		}
		if in && len(f) >= 2 && f[0] == "Rss:" {
			n, _ := strconv.Atoi(f[1])
			total += n
		}
	}
	return total
}

// The pages are given back, and the process goes on running from them.
func TestReleaseStartupPagesGivesBackTheBinarysPages(t *testing.T) {
	before := exeReadOnlyRSS(t, os.Getpid())
	if before < 1024 {
		t.Skipf("only %d kB of the test binary is resident: nothing to measure", before)
	}
	releaseStartupPages()
	after := exeReadOnlyRSS(t, os.Getpid())
	if after*2 > before {
		t.Fatalf("the binary's read-only mappings hold %d kB after the release, %d kB before: want at most half", after, before)
	}
	// The code runs on: what it touches again comes back from the file.
	if got := strings.Repeat("ok", 2); got != "okok" {
		t.Fatal(got)
	}
	if spans := releasableSpans(strings.NewReader("bad"), "x"); spans != nil {
		t.Fatal(spans)
	}
}

// holdPagesEnv makes TestSessionGuardHoldsLittleOfTheBinaryWhileItWaits act as a reference
// process: this test binary, started and initialized as a guard is, that then waits without
// giving anything back.
const holdPagesEnv = "OLIVARES_TEST_HOLD_START_PAGES"

// A session guard that waits on its program holds little of the engine binary: it gave back what
// its start read: twenty idle sessions were over the speed budget of the speed rows. The reference is
// the same binary started the same way, holding what its start read.
func TestSessionGuardHoldsLittleOfTheBinaryWhileItWaits(t *testing.T) {
	if os.Getenv(holdPagesEnv) == "1" {
		time.Sleep(2 * time.Minute)
		return
	}
	ref := exec.Command(os.Args[0], "-test.run=^TestSessionGuardHoldsLittleOfTheBinaryWhileItWaits$", "-test.count=1")
	ref.Env = append(os.Environ(), holdPagesEnv+"=1")
	if err := ref.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ref.Process.Kill(); _ = ref.Wait() }()
	proc, err := NewProcRunner().Launch(context.Background(), LaunchSpec{Dir: t.TempDir(), Program: "/bin/sleep", Args: []string{"600"}, WaitDelay: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Stop(context.Background()) }()
	guard := proc.PID()
	if !isSessionGuard("/proc", guard) {
		t.Skipf("process %d is not a session guard here", guard)
	}
	time.Sleep(time.Second) // both have started and settled
	var held, kept int
	for range 40 {
		held, kept = exeReadOnlyRSS(t, guard), exeReadOnlyRSS(t, ref.Process.Pid)
		if kept >= 1024 && held*4 < kept {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the waiting guard holds %d kB of the binary's read-only mappings, a process of the same binary that keeps its start pages %d kB: want under a quarter", held, kept)
}
