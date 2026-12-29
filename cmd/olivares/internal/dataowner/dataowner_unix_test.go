// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dataowner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// asRootOver makes this process act as root over dir, owned by 64042:64043, and
// records what is given.
func asRootOver(t *testing.T, dir string) map[string][2]int {
	t.Helper()
	given := map[string][2]int{}
	t.Cleanup(SetTestHost(Host{
		AsRoot: func() bool { return true },
		DirOwner: func(d string) (int, int, error) {
			if _, err := os.Stat(d); err != nil {
				return 0, 0, err
			}
			return 64042, 64043, nil
		},
		Give: func(root *os.Root, name string, uid, gid int) error {
			given[filepath.Join(root.Name(), name)] = [2]int{uid, gid}
			return nil
		},
	}))
	return given
}

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFinishGivesWhatTheRunCreatedAndKeepsWhatWasThere(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "install-manifest.json")
	write(t, old)
	given := asRootOver(t, dir)
	h, err := Begin(dir, "olivares x")
	if err != nil || h == nil {
		t.Fatalf("Begin = %v, %v", h, err)
	}
	created := []string{filepath.Join(dir, "license.key"), filepath.Join(dir, "public", "license.changed")}
	for _, p := range created {
		write(t, p)
	}
	var note string
	if err := h.Finish(func(s string) { note = s }, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range append(created, filepath.Join(dir, "public")) {
		if given[p] != [2]int{64042, 64043} {
			t.Errorf("%s was not given to 64042:64043 (%v)", p, given[p])
		}
	}
	if _, ok := given[old]; ok {
		t.Error("an entry that was there before was given away")
	}
	if !strings.Contains(note, "3 files and directories") {
		t.Errorf("note = %q", note)
	}
}

// `olivares activate` waits for the edition switch it started, and that switch installs the other
// package, whose script puts a new install record in place of the old one.
func TestFinishKeepsTheRecordOfAPackageInstalledDuringTheRun(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "install-manifest.json")
	write(t, record)
	given := asRootOver(t, dir)
	h, err := Begin(dir, "olivares activate …")
	if err != nil || h == nil {
		t.Fatalf("Begin = %v, %v", h, err)
	}
	license := filepath.Join(dir, "license.key")
	write(t, license)
	staged := filepath.Join(t.TempDir(), "install-manifest.json.new")
	write(t, staged)
	if err := os.Rename(staged, record); err != nil {
		t.Fatal(err)
	}
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	if to, ok := given[record]; ok {
		t.Errorf("the package's install record was given to %v; `olivares uninstall` accepts it only from root", to)
	}
	if _, ok := given[license]; !ok {
		t.Error("the license the run wrote was not given")
	}
}

func TestFinishGivesOnAFailedRunToo(t *testing.T) {
	dir := t.TempDir()
	given := asRootOver(t, dir)
	h, _ := Begin(dir, "olivares x")
	write(t, filepath.Join(dir, "half"))
	failed := errors.New("stopped half way")
	if err := h.Finish(nil, failed); !errors.Is(err, failed) {
		t.Fatalf("Finish = %v, want the run's own error", err)
	}
	if _, ok := given[filepath.Join(dir, "half")]; !ok {
		t.Error("a failed run left what it wrote to root")
	}
}

// A second name for a file is how the directory's account could point root's chown at
// a root file elsewhere on the same filesystem: it is never given.
func TestFinishNeverGivesAFileWithASecondName(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "shadow")
	given := asRootOver(t, dir)
	h, _ := Begin(dir, "olivares x")
	write(t, outside)
	if err := os.Link(outside, filepath.Join(dir, "planted")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	err := h.Finish(nil, nil)
	if err == nil || !strings.Contains(err.Error(), "more than one name") {
		t.Fatalf("Finish = %v, want the planted link named", err)
	}
	if _, ok := given[filepath.Join(dir, "planted")]; ok {
		t.Error("a file with a second name was given away")
	}
}

// A symbolic link planted in the directory is changed itself, never followed.
func TestFinishChangesALinkNotWhatItPointsAt(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "passwd")
	write(t, outside)
	given := asRootOver(t, dir)
	h, _ := Begin(dir, "olivares x")
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := given[outside]; ok {
		t.Error("the walk followed a link out of the directory")
	}
	if _, ok := given[filepath.Join(dir, "link")]; !ok {
		t.Error("the link the run created was not given")
	}
}

func TestKeepLeavesNamedEntriesToRoot(t *testing.T) {
	dir := t.TempDir()
	given := asRootOver(t, dir)
	h, _ := Begin(dir, "olivares x")
	tool := filepath.Join(dir, "tools", "bin")
	write(t, tool)
	h.Keep(tool)
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := given[tool]; ok {
		t.Error("a kept entry was given away")
	}
	if _, ok := given[filepath.Join(dir, "tools")]; !ok {
		t.Error("the directory the run created was not given")
	}
}

func TestAStoreOutsideTheDataDirectoryIsGivenByItsNames(t *testing.T) {
	dir, storeDir := t.TempDir(), t.TempDir()
	store := filepath.Join(storeDir, "olivares.db")
	other := filepath.Join(storeDir, "unrelated")
	given := asRootOver(t, dir)
	h, _ := Begin(dir, "olivares x", StoreFile(dir, store)...)
	for _, p := range []string{store, store + "-wal", other} {
		write(t, p)
	}
	if err := h.Finish(nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{store, store + "-wal"} {
		if _, ok := given[p]; !ok {
			t.Errorf("%s was not given", p)
		}
	}
	if _, ok := given[other]; ok {
		t.Error("a file beside the store that is not the store's was given")
	}
	if StoreFile(dir, filepath.Join(dir, "olivares.db")) != nil {
		t.Error("a store inside the data directory got a place of its own")
	}
}

func TestAnotherAccountIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	t.Cleanup(SetTestHost(Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	}))
	_, err := Begin(t.TempDir(), "olivares license install …")
	if exitcode.From(err) != exitcode.Usage {
		t.Fatalf("Begin = %v, want a usage refusal", err)
	}
	for _, want := range []string{"belongs to uid 64042", "sudo -u '#64042' olivares license install …", "sudo olivares license install …", "nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
}

// Refuse is Begin's decision without the walk: a command calls it before it reads the data
// directory, so a person without access is told the commands that work.
func TestRefuseIsBeginsDecisionWithoutReadingTheDirectory(t *testing.T) {
	restore := SetTestHost(Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	})
	err := Refuse(t.TempDir(), "olivares license install …")
	restore()
	if exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "sudo -u '#64042' olivares license install …") {
		t.Errorf("another account: %v, want Begin's refusal", err)
	}
	t.Cleanup(SetTestHost(Host{
		AsRoot:   func() bool { return true },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	}))
	if err := Refuse(t.TempDir(), "olivares x"); err != nil {
		t.Errorf("root over another account's directory: %v, want nil (it gives what it writes)", err)
	}
	if err := Refuse(filepath.Join(t.TempDir(), "absent"), "olivares x"); err != nil {
		t.Errorf("a data directory that does not exist yet: %v", err)
	}
}

// AccountOf is the account a Handover would give to, for a command that needs no Handover. Behind a link
// at the data directory it is the account of the directory the link leads to.
func TestAccountOfIsTheAccountOfTheDirectoryALinkLeadsTo(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "olivares")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetTestHost(Host{
		AsRoot: func() bool { return true },
		DirOwner: func(d string) (int, int, error) {
			if d != dir {
				return 0, 0, errors.New(d + " is not a directory")
			}
			return 64042, 64043, nil
		},
	}))
	for _, at := range []string{dir, link} {
		if uid, gid, ok, err := AccountOf(at); err != nil || !ok || uid != 64042 || gid != 64043 {
			t.Errorf("AccountOf(%s) = %d:%d, %v, %v, want 64042:64043", at, uid, gid, ok, err)
		}
	}
	if _, _, ok, err := AccountOf(filepath.Join(dir, "absent")); ok || err != nil {
		t.Errorf("a data directory that does not exist: %v, %v, want nothing to give", ok, err)
	}
	restore := SetTestHost(Host{AsRoot: func() bool { return false }})
	defer restore()
	if _, _, ok, err := AccountOf(dir); ok || err != nil {
		t.Errorf("an account other than root: %v, %v, want nothing to give", ok, err)
	}
}

// A fresh Kubernetes persistent volume is root's: fsGroup gives the pod's group the right to
// write in it, never its owner. The engine's account runs a command there (`dr restore` in a
// pod hardened as the chart's), and what it writes is its own: nothing to give, no refusal.
func TestARootOwnedDirectoryThisAccountMayWriteInIsWrittenAsItIs(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in every directory: the case is an account other than root")
	}
	t.Cleanup(SetTestHost(Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 0, 65532, nil },
	}))
	dir := t.TempDir()
	if h, err := Begin(dir, "olivares dr restore …"); h != nil || err != nil {
		t.Errorf("Begin over a root-owned directory this account may write in = %v, %v; want nothing to give", h, err)
	}
	if h, err := BeginNames(dir, "olivares …", "enterprise-activation.json"); h != nil || err != nil {
		t.Errorf("BeginNames = %v, %v; want nothing to give", h, err)
	}
	if err := Refuse(dir, "olivares dr restore …"); err != nil {
		t.Errorf("Refuse = %v, want nil", err)
	}
	if err := RefuseRead(dir, "olivares airgap lease status"); err != nil {
		t.Errorf("RefuseRead = %v, want nil: this account reads what the pod's group may", err)
	}
	// Where this account may not write, the refusal still names the two commands that work.
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	err := Refuse(locked, "olivares dr restore …")
	if exitcode.From(err) != exitcode.Usage || !strings.Contains(err.Error(), "belongs to uid 0") ||
		!strings.Contains(err.Error(), "sudo olivares dr restore …") {
		t.Errorf("a root-owned directory this account may not write in: %v, want the usage refusal", err)
	}
}

func TestNothingToGive(t *testing.T) {
	if h, err := Begin(filepath.Join(t.TempDir(), "absent"), "olivares x"); h != nil || err != nil {
		t.Errorf("a data directory that does not exist yet: %v, %v", h, err)
	}
	// The account that runs the command owns the directory: the real host.
	if h, err := Begin(t.TempDir(), "olivares x"); h != nil || err != nil {
		t.Errorf("a data directory this account owns: %v, %v", h, err)
	}
	var h *Handover
	if err := h.Finish(nil, nil); err != nil {
		t.Error(err)
	}
}
