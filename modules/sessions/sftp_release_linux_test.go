// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// descriptorsOn counts the engine's open descriptors on the directory dir.
func descriptorsOn(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if at, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name())); err == nil && at == dir {
			n++
		}
	}
	return n
}

// An SFTP session holds its folder's root from the check to its end, and no longer: the
// engine keeps no descriptor on the folder once the session is over.
func TestAnSFTPSessionReleasesTheFolderItHeld(t *testing.T) {
	r := newSFTPRig(t)
	root, err := filepath.EvalSymlinks(r.root)
	if err != nil {
		t.Fatal(err)
	}
	before := descriptorsOn(t, root)
	key, _ := r.connect(r.person(func(auth.TrusteeRight) bool { return false }))
	if out, ok := r.sftp(key, "ls\n"); !ok {
		t.Fatalf("sftp failed: %s", out)
	}
	// The session leaves the open set first and releases what it holds right after.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (r.openSessions() != 0 || descriptorsOn(t, root) != before) {
		time.Sleep(50 * time.Millisecond)
	}
	if open := r.openSessions(); open != 0 {
		t.Fatalf("%d SFTP sessions still open after the client ended", open)
	}
	if after := descriptorsOn(t, root); after != before {
		t.Errorf("the engine holds %d descriptors on the folder after its SFTP session ended, %d before it began", after, before)
	}
}
