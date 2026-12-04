// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"strings"
	"testing"
)

// TestDirNoExecReadsTheNoexecFlagOfTheMount holds DirNoExec to the kernel's own mount table:
// a mount reads as noexec exactly when its options say noexec. nosuid is another flag. A check
// that read it took every nosuid mount (devtmpfs /dev, most /run and tmpfs /tmp mounts) for a
// noexec one, so a native Antigravity session was refused there and doctor warned.
func TestDirNoExecReadsTheNoexecFlagOfTheMount(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Skipf("no mount table to compare with: %v", err)
	}
	// The mount point (field 5) and its per-mount options (field 6); the last mount on a point
	// is the one a path there reaches.
	options := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || strings.Contains(f[4], `\`) {
			continue
		}
		options[f[4]] = f[5]
	}
	nosuidOnly := 0
	for point, opts := range options {
		set := "," + opts + ","
		noexec, nosuid := strings.Contains(set, ",noexec,"), strings.Contains(set, ",nosuid,")
		if !noexec && !nosuid {
			continue
		}
		if fi, err := os.Stat(point); err != nil || !fi.IsDir() {
			continue
		}
		got, err := DirNoExec(point)
		if err != nil {
			continue // a mount this process cannot read says nothing about the flag
		}
		if got != noexec {
			t.Errorf("DirNoExec(%q) = %v, but the mount's options are %s", point, got, opts)
		}
		if nosuid && !noexec {
			nosuidOnly++
		}
	}
	if nosuidOnly == 0 {
		t.Skip("no mount here is nosuid without noexec, the case that tells the two flags apart")
	}
}
