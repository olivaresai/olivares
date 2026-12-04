// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package secure

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// EnsureAs writes the token as the account given, through the staging descriptor, so a
// root caller never publishes a file the engine cannot read. A group this process
// is not in makes the ownership change observable without root: the kernel refuses it,
// and nothing may be left at the path.
func TestSetupTokenEnsureAsGivesTheFileToTheAccount(t *testing.T) {
	dir := t.TempDir()
	st := NewSetupToken(filepath.Join(dir, "setup.token"))
	tok, created, err := st.EnsureAs(os.Getuid(), os.Getgid())
	if err != nil || !created || !st.Verify(tok) {
		t.Fatalf("EnsureAs(own account) = (created=%v, err=%v); verifies=%v", created, err, st.Verify(tok))
	}
	if err := st.Consume(); err != nil {
		t.Fatal(err)
	}
	groups, _ := os.Getgroups()
	foreign := -1
	for gid := 0; gid < 1<<16 && foreign < 0; gid++ {
		if gid != os.Getgid() && !slices.Contains(groups, gid) {
			foreign = gid
		}
	}
	_, _, err = st.EnsureAs(os.Getuid(), foreign)
	if os.Geteuid() == 0 {
		// Root may give the file to any group: it must then carry that group.
		if err != nil {
			t.Fatalf("EnsureAs as root: %v", err)
		}
		info, statErr := os.Stat(filepath.Join(dir, "setup.token"))
		if statErr != nil || int(info.Sys().(*syscall.Stat_t).Gid) != foreign {
			t.Fatalf("setup.token does not belong to group %d (stat err %v)", foreign, statErr)
		}
		return
	}
	if err == nil {
		t.Fatalf("EnsureAs gave the token to group %d, which this process is not in", foreign)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("a refused EnsureAs left %d entries behind (first %q)", len(entries), entries[0].Name())
	}
}

// THE SETUP-COMPLETE MARKER BELONGS TO THE ENGINE'S ACCOUNT, WHOEVER WRITES IT.
// A root caller (a restore run as root) wrote
// public/setup.complete root-owned, the one root entry in a data directory the service
// account owns. As root it is now given, through the staging descriptor, to the
// account that owns public/; a marker that cannot be given away is not published; any
// other caller writes it as itself, as before.
func TestSetupCompleteMarkerGoesToThePublicDirectoryOwner(t *testing.T) {
	stage := func(t *testing.T) (st *SetupToken, public string, uid, gid int) {
		dir := t.TempDir()
		public = filepath.Join(dir, "public")
		if err := os.Mkdir(public, 0o755); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(public)
		if err != nil {
			t.Fatal(err)
		}
		s := info.Sys().(*syscall.Stat_t)
		st = NewSetupToken(filepath.Join(dir, "setup.token"))
		if _, _, err := st.Ensure(); err != nil {
			t.Fatal(err)
		}
		return st, public, int(s.Uid), int(s.Gid)
	}
	asRoot := func(t *testing.T, chown func(*os.File, int, int) error) {
		savedEUID, savedChown := markerEUID, chownMarker
		markerEUID, chownMarker = func() int { return 0 }, chown
		t.Cleanup(func() { markerEUID, chownMarker = savedEUID, savedChown })
	}

	t.Run("root gives it to the owner of public/ before it is published", func(t *testing.T) {
		st, public, uid, gid := stage(t)
		if uid == 0 {
			t.Skip("public/ is root's here: nothing to give away")
		}
		var got []int
		asRoot(t, func(f *os.File, u, g int) error {
			if _, err := os.Lstat(filepath.Join(public, "setup.complete")); !os.IsNotExist(err) {
				t.Errorf("the marker was published before it was given away (lstat: %v)", err)
			}
			got = append(got, u, g)
			return nil
		})
		if err := st.Consume(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []int{uid, gid}) {
			t.Errorf("the marker was given to %v, want public/'s owner [%d %d]", got, uid, gid)
		}
		if _, err := os.Lstat(filepath.Join(public, "setup.complete")); err != nil {
			t.Errorf("the marker was not published: %v", err)
		}
	})

	t.Run("a marker root cannot give away is not published", func(t *testing.T) {
		st, public, uid, _ := stage(t)
		if uid == 0 {
			t.Skip("public/ is root's here: nothing to give away")
		}
		asRoot(t, func(*os.File, int, int) error { return syscall.EPERM })
		if err := st.Consume(); err != nil {
			t.Fatal(err)
		}
		entries, _ := os.ReadDir(public)
		if len(entries) != 0 {
			t.Errorf("public/ holds %d entries after a refused hand-over, want none (no marker, no staging file)", len(entries))
		}
	})

	t.Run("Retire publishes no marker", func(t *testing.T) {
		st, public, _, _ := stage(t)
		if err := st.Retire(); err != nil {
			t.Fatal(err)
		}
		if st.Exists() {
			t.Error("the token is still active after Retire")
		}
		if _, err := os.Lstat(filepath.Join(public, "setup.complete")); !os.IsNotExist(err) {
			t.Errorf("Retire published the setup-complete marker (lstat: %v)", err)
		}
	})
}
