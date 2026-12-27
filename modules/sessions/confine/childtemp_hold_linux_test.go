// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const takeRootEnv = "OLIVARES_TEST_TAKE_CHILD_TEMP_ROOT"

// otherServerTakes reports whether another process can take root, as another server on the same
// data directory would.
func otherServerTakes(t *testing.T, root string) bool {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperServerTakesTheRoot$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), takeRootEnv+"="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the other server: %v\n%s", err, out)
	}
	took, refused := strings.Contains(string(out), "the root is mine"), strings.Contains(string(out), "the root is held")
	if took == refused {
		t.Fatalf("the other server did not say whether it took the root:\n%s", out)
	}
	return took
}

// TestHelperServerTakesTheRoot is the other server of the tests here; on its own it does nothing.
func TestHelperServerTakesTheRoot(t *testing.T) {
	root := os.Getenv(takeRootEnv)
	if root == "" {
		return
	}
	switch hold, err := TryHoldRoot(root); {
	case err == nil:
		t.Log("the root is mine")
		hold.Release()
	case errors.Is(err, ErrChildTempHeld):
		t.Log("the root is held")
	default:
		t.Fatal(err)
	}
}

// Servers that share a data directory hold its root one at a time, and the one that gives it back
// lets the next take it without ending. While a server holds it, its own sweeps find it held by them.
func TestTheRootIsHeldByOneServerAtATime(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data", "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	hold, err := TryHoldRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := TryHoldRoot(root); !errors.Is(err, ErrChildTempHeld) {
		t.Fatalf("a second engine of this process took the root too: %v", err)
	}
	if err := HoldChildTemp(); err != nil {
		t.Fatalf("the server that holds the root does not know it: %v", err)
	}
	if otherServerTakes(t, root) {
		t.Fatal("another server took the root while this one held it")
	}

	hold.Release()
	if !otherServerTakes(t, root) {
		t.Fatal("no other server could take the root once this one gave it back")
	}
	next, err := TryHoldRoot(root)
	if err != nil {
		t.Fatalf("the server cannot take the root again: %v", err)
	}
	hold.Release() // the first hold is over: this gives nothing back
	if otherServerTakes(t, root) {
		t.Fatal("a hold that was over gave the next one's root back")
	}
	next.Release()
	(*RootHold)(nil).Release()
}

// A storage server may keep the lock of a machine that is gone. The way out is to remove the lock
// file: the next server then locks a new one, and the lock of the old file holds nobody back.
func TestARemovedLockFileLetsTheNextServerTakeTheRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	hold, err := TryHoldRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Release()
	if err := os.Remove(root + ".lock"); err != nil {
		t.Fatal(err)
	}
	if !otherServerTakes(t, root) {
		t.Fatal("the lock of a removed file still held the root")
	}
}

// The lock file says which server wrote it last. An empty one, as every engine before this one left
// it, says nothing, and a link in its place is not followed.
func TestTheLockFileNamesTheServerThatWroteItLast(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	if note, ok := ReadLockNote(root); ok {
		t.Fatalf("a root without a lock file named %+v", note)
	}
	hold, err := TryHoldRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Release()
	if note, ok := ReadLockNote(root); ok {
		t.Fatalf("an empty lock file named %+v", note)
	}
	for _, want := range []LockNote{
		{Server: strings.Repeat("a-long-name.", 20) + "example", Epoch: 12345},
		{Server: "b", Epoch: 7},
	} {
		if err := WriteLockNote(root, want); err != nil {
			t.Fatal(err)
		}
		if note, ok := ReadLockNote(root); !ok || note != want {
			t.Fatalf("read %+v (%v), want %+v", note, ok, want)
		}
	}
	if otherServerTakes(t, root) {
		t.Fatal("writing the note gave the root away")
	}

	other := filepath.Join(t.TempDir(), "somebody's file")
	if err := os.WriteFile(other, []byte(`{"server":"c","epoch":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "tool-tmp")
	if err := os.Symlink(other, linked+".lock"); err != nil {
		t.Fatal(err)
	}
	if note, ok := ReadLockNote(linked); ok {
		t.Fatalf("read %+v through a link", note)
	}
	if err := WriteLockNote(linked, LockNote{Server: "d", Epoch: 2}); err == nil {
		t.Fatal("wrote a note through a link")
	}
}
