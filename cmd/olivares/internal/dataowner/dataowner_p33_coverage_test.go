// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dataowner

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInsidePathContainmentP33(t *testing.T) {
	base := t.TempDir()
	cases := []struct {
		name string
		path string
		dir  string
		want bool
	}{
		{"directChild", filepath.Join(base, "olivares.db"), base, true},
		{"nestedChild", filepath.Join(base, "sub", "file.txt"), base, true},
		{"sameDir", base, base, false},
		{"parentDir", filepath.Dir(base), base, false},
		{"prefixSibling", base + "2/file.txt", base, false},
		{"traversal", filepath.Join(base, "..", "escape"), base, false},
	}
	for _, tc := range cases {
		if got := Inside(tc.path, tc.dir); got != tc.want {
			t.Errorf("%s: Inside(%q, %q) = %v, want %v", tc.name, tc.path, tc.dir, got, tc.want)
		}
	}
}

func TestStoreFilePlacesP33(t *testing.T) {
	dataDir := t.TempDir()
	if got := StoreFile(dataDir, ""); got != nil {
		t.Fatalf("StoreFile(empty) = %v, want nil", got)
	}
	if got := StoreFile(dataDir, filepath.Join(dataDir, "olivares.db")); got != nil {
		t.Fatalf("StoreFile(inside dataDir) = %v, want nil", got)
	}
	extDir := t.TempDir()
	extDB := filepath.Join(extDir, "custom.db")
	places := StoreFile(dataDir, extDB)
	if len(places) != 1 {
		t.Fatalf("StoreFile(outside) len = %d, want 1", len(places))
	}
	if places[0].Dir != extDir {
		t.Errorf("places[0].Dir = %q, want %q", places[0].Dir, extDir)
	}
	wantNames := []string{"custom.db", "custom.db-wal", "custom.db-shm", "custom.db-journal"}
	if !slices.Equal(places[0].Names, wantNames) {
		t.Errorf("places[0].Names = %v, want %v", places[0].Names, wantNames)
	}
}

func TestDirAccountAndNilReceiversP33(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := DirAccount(dir); err != nil {
		t.Fatalf("DirAccount(valid dir): %v", err)
	}
	filePath := filepath.Join(dir, "regular")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DirAccount(filePath); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("DirAccount(file) error = %v, want not a directory", err)
	}
	if _, _, err := DirAccount(filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("DirAccount(missing) error = %v, want ErrNotExist", err)
	}

	var nilH *Handover
	if uid, gid, ok := nilH.Account(); uid != 0 || gid != 0 || ok {
		t.Fatalf("nil Handover.Account() = (%d, %d, %v), want (0, 0, false)", uid, gid, ok)
	}
	nilH.Keep(filePath)
	sentinel := errors.New("p33-sentinel")
	if err := nilH.Finish(nil, sentinel); !errors.Is(err, sentinel) {
		t.Fatalf("nil Handover.Finish() = %v, want %v", err, sentinel)
	}

	var nilOwner *Owner
	if err := nilOwner.Give(nil); err != nil {
		t.Fatalf("nil Owner.Give(nil) = %v, want nil", err)
	}
}

func TestRefuseAndRefuseReadWithTestHostP33(t *testing.T) {
	dir := t.TempDir()
	otherUID := os.Geteuid() + 100
	if otherUID == 0 {
		otherUID = 1000
	}

	// Non-root against directory owned by another account must be refused.
	restore := SetTestHost(Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return otherUID, otherUID, nil },
	})
	defer restore()

	if err := Refuse(dir, "olivares license install"); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatalf("Refuse(other owner, non-root) = %v, want sudo refusal", err)
	}
	if err := RefuseRead(dir, "olivares license status"); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatalf("RefuseRead(other owner, non-root) = %v, want sudo refusal", err)
	}

	// Root against directory owned by another account is permitted.
	restoreRoot := SetTestHost(Host{
		AsRoot:   func() bool { return true },
		DirOwner: func(string) (int, int, error) { return otherUID, otherUID, nil },
	})
	defer restoreRoot()

	if err := Refuse(dir, "olivares license install"); err != nil {
		t.Fatalf("Refuse(other owner, root) = %v, want nil", err)
	}
	if err := RefuseRead(dir, "olivares license status"); err != nil {
		t.Fatalf("RefuseRead(other owner, root) = %v, want nil", err)
	}
}

func TestOwnerForAndMatchDirOwnerWithTestHostP33(t *testing.T) {
	dir := t.TempDir()
	otherUID := os.Geteuid() + 200
	if otherUID == 0 {
		otherUID = 2000
	}
	otherGID := otherUID + 1

	var gaveUID, gaveGID int
	var chownedUID, chownedGID int
	restore := SetTestHost(Host{
		AsRoot:   func() bool { return true },
		DirOwner: func(string) (int, int, error) { return otherUID, otherGID, nil },
		GiveFile: func(_ *os.File, uid, gid int) error {
			gaveUID, gaveGID = uid, gid
			return nil
		},
		ChownFile: func(_ *os.File, uid, gid int) error {
			chownedUID, chownedGID = uid, gid
			return nil
		},
	})
	defer restore()

	owner, err := For(dir, "olivares license install")
	if err != nil || owner == nil {
		t.Fatalf("For(root, other owner) = (%v, %v), want non-nil owner", owner, err)
	}
	f, err := os.CreateTemp(dir, "p33-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()

	if err := owner.Give(f); err != nil {
		t.Fatalf("Owner.Give: %v", err)
	}
	if gaveUID != otherUID || gaveGID != otherGID {
		t.Fatalf("Owner.Give passed (%d, %d), want (%d, %d)", gaveUID, gaveGID, otherUID, otherGID)
	}

	if err := MatchDirOwner(f, filepath.Join(dir, "target.json")); err != nil {
		t.Fatalf("MatchDirOwner: %v", err)
	}
	if chownedUID != otherUID || chownedGID != otherGID {
		t.Fatalf("MatchDirOwner passed (%d, %d), want (%d, %d)", chownedUID, chownedGID, otherUID, otherGID)
	}

	// Non-root MatchDirOwner is a no-op.
	chownedUID, chownedGID = 0, 0
	restoreNonRoot := SetTestHost(Host{
		AsRoot:    func() bool { return false },
		ChownFile: func(_ *os.File, uid, gid int) error { chownedUID, chownedGID = uid, gid; return nil },
	})
	defer restoreNonRoot()
	if err := MatchDirOwner(f, filepath.Join(dir, "target.json")); err != nil {
		t.Fatalf("MatchDirOwner(non-root): %v", err)
	}
	if chownedUID != 0 || chownedGID != 0 {
		t.Fatalf("MatchDirOwner(non-root) unexpectedly called ChownFile with (%d, %d)", chownedUID, chownedGID)
	}
}
