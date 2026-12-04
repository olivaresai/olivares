// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// probeEngine runs engineProbe as a child of this test process (which stands for the engine)
// under confinement (nil: none) and returns its lines by probe name.
func probeEngine(t *testing.T, confinement *confine.Policy, marker []byte) map[string]string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	addr := strconv.FormatUint(uint64(uintptr(unsafe.Pointer(&marker[0]))), 16)
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: self, Args: []string{"fixture-engine-probe", strconv.Itoa(os.Getpid()), addr, strconv.Itoa(len(marker))},
		Dir: t.TempDir(), WaitDelay: time.Second, Confinement: confinement,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	// The runner hands output as frames, one line each, without the line end.
	for f := range proc.Output() {
		out.Write(f.Data)
		if len(f.Data) > 0 && f.Data[len(f.Data)-1] != '\n' {
			out.WriteByte('\n')
		}
	}
	code, werr := proc.Wait()
	runtime.KeepAlive(marker)
	got := map[string]string{}
	for _, line := range strings.Split(out.String(), "\n") {
		if name, rest, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			got[name] = rest
		} else if line = strings.TrimSpace(line); line != "" {
			got[line] = ""
		}
	}
	if _, done := got["probe-done"]; !done || code != 0 || werr != nil {
		t.Fatalf("the probe did not run to its end (exit %d, %v): %q", code, werr, out.String())
	}
	return got
}

// permissionRefused reports whether a probe's answer is a permission refusal: EACCES or EPERM, never an
// error of the address or the file (EIO, EFAULT, ENOENT), never a read.
func permissionRefused(answer string) bool { return answer == "EACCES" || answer == "EPERM" }

// keptFrom is a read of the engine's process that the child did not get: refused, or not in its
// view at all (its private view of processes has no process by that number).
func keptFrom(answer string) bool {
	return permissionRefused(answer) || answer == "ENOENT" || answer == "ESRCH"
}

// TestASessionCannotReadTheEnginesEnvironment: a confined session child cannot read the
// engine's process environment, which holds the secrets the engine was started with, nor its
// address map or its memory, on a server of a single person too (the engine
// is not the person's process). The child runs as the engine's own user, so the kernel's user
// check does not refuse it; its private view of processes and its confinement do. This test process stands
// for the engine; it plants a marker in its own memory and the probe reads at that live address,
// so «refused» is never a read of an unmapped address. Two controls: the same probe unconfined
// reads the engine's environment (so the probe can see a read), and the confined probe reads its
// own environment (so a refusal is the confinement's, not the probe failing).
//
// It needs Landlock (requireIsolationHost: skipped without it unless
// OLIVARES_TEST_REQUIRE_CONFINEMENT=1, which turns the skip into a failure). It launches the
// native runner's confined child with a minimal policy (ConfinementRequired unset), not the
// product's required-confinement launch, the container image or the deb/rpm service. Not covered
// here: the engine's fd and fdinfo, cmdline, root and cwd, and ptrace.
func TestASessionCannotReadTheEnginesEnvironment(t *testing.T) {
	requireIsolationHost(t)
	serverOfPeople(t, nil, 1)
	marker := make([]byte, 32)
	if _, err := rand.Read(marker); err != nil {
		t.Fatal(err)
	}
	copy(marker, "OLV-ENGINE-MARKER-")

	open := probeEngine(t, nil, marker)
	if open["self-environ"] != "ok" || open["environ"] != "ok" {
		t.Fatalf("unconfined control: %v; want the probe to read its own and the engine's environment", open)
	}
	if open["mem-read"] != "" && strings.HasPrefix(open["mem-read"], "ok") && open["mem-read"] != "ok "+hex.EncodeToString(marker) {
		t.Fatalf("unconfined control read %q at the marker's address, want the marker %x", open["mem-read"], marker)
	}

	folder := t.TempDir()
	got := probeEngine(t, &confine.Policy{ReadWrite: []string{folder}}, marker)
	if got["self-environ"] != "ok" {
		t.Fatalf("a confined child could not read its own environment (%v): the probe proves nothing", got)
	}
	for _, name := range []string{"environ", "maps"} {
		if !keptFrom(got[name]) {
			t.Errorf("a confined session child reading the engine's %s: %q, want it refused or out of its view", name, got[name])
		}
	}
	switch {
	case keptFrom(got["mem-open"]):
	case got["mem-open"] == "ok" && permissionRefused(got["mem-read"]):
	default:
		t.Errorf("a confined session child reading the engine's memory at a live address: open %q, read %q; want EACCES or EPERM", got["mem-open"], got["mem-read"])
	}
}
