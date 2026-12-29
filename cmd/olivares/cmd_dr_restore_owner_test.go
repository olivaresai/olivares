// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
)

func estateFiles(t *testing.T, dir string) map[[2]uint64]string {
	t.Helper()
	ids := map[[2]uint64]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		st := info.Sys().(*syscall.Stat_t)
		ids[[2]uint64{uint64(st.Dev), uint64(st.Ino)}] = path
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// preRestoreName is the suffix the restore gives what it moves aside.
var preRestoreName = regexp.MustCompile(`\.pre-restore-[0-9]{8}-[0-9]{6}`)

// wroteByRestore reports whether the entry now at path, with number id, is one the run
// wrote: before (estateFiles ahead of it) has no entry with that number, or the entry it
// has is another one. A file system gives the number of an inode that is gone to a file it
// creates later (ext4 the lowest free one), so a number alone cannot tell; an entry that
// was there keeps its name, or the one the restore moved it aside to.
func wroteByRestore(before map[[2]uint64]string, id [2]uint64, path string) bool {
	old, ok := before[id]
	return !ok || preRestoreName.ReplaceAllString(path, "") != old
}

// restoreAsRootOver makes the restore see itself as root over a data directory owned by
// 64042:64043, and records what it gives.
func restoreAsRootOver(t *testing.T) map[string][2]int {
	t.Helper()
	given := map[string][2]int{}
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot: func() bool { return true },
		DirOwner: func(dir string) (int, int, error) {
			if _, err := os.Stat(dir); err != nil {
				return 0, 0, err
			}
			return 64042, 64043, nil
		},
		Give: func(root *os.Root, name string, uid, gid int) error {
			if _, err := root.Lstat(name); err != nil {
				return err
			}
			given[filepath.Join(root.Name(), name)] = [2]int{uid, gid}
			return nil
		},
		// A file written in place is given while it is still staged under ".<name>.tmp-*",
		// before it takes its name: it is recorded under the name it takes.
		GiveFile: func(f *os.File, uid, gid int) error {
			dir, base := filepath.Split(f.Name())
			if staged := stagedName.FindStringSubmatch(base); staged != nil {
				base = staged[1]
			}
			given[filepath.Join(dir, base)] = [2]int{uid, gid}
			return nil
		},
	}))
	return given
}

// stagedName is the name writeAtomicGiven stages a file under before it renames it.
var stagedName = regexp.MustCompile(`^\.(.+)\.tmp-[0-9]+$`)

func init() { postgresRestoreAsRoot = restoreAsRootKeepingModes }

// restoreAsRootKeepingModes makes the restore that follows run as root over dataDir, which
// the engine's account 64042:64043 owns, and returns the check run after it: every entry the
// restore wrote there was given to that account, none that was there before was given away,
// and every file the restore wrote in place of one the engine made has that file's mode.
func restoreAsRootKeepingModes(t *testing.T, dataDir string) func() {
	t.Helper()
	before := estateFiles(t, dataDir)
	modes := map[string]fs.FileMode{}
	for _, path := range before {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			modes[path] = info.Mode().Perm()
		}
	}
	given := restoreAsRootOver(t)
	return func() {
		t.Helper()
		wrote := 0
		for id, path := range estateFiles(t, dataDir) {
			written := wroteByRestore(before, id, path)
			owner, gave := given[path]
			switch {
			case written && owner != [2]int{64042, 64043}:
				t.Errorf("%s was written by the restore and given to %v (given: %v), want the data directory's account 64042:64043: the engine cannot open it", path, owner, gave)
			case !written && gave:
				t.Errorf("%s was there before the restore and was given away", path)
			}
			if !written {
				continue
			}
			wrote++
			if mode, ok := modes[path]; ok {
				if info, err := os.Lstat(path); err == nil && info.Mode().Perm() != mode {
					t.Errorf("%s: mode %v after the restore, the engine's own is %v", path, info.Mode().Perm(), mode)
				}
			}
		}
		if wrote == 0 {
			t.Fatal("the restore wrote nothing in the data directory")
		}
	}
}

// TestDRRestoreAsRootGivesTheEngineItsFiles: the restore is run by root and the
// engine by the account that owns the data directory. Every entry the restore wrote
// there goes to that account, with the mode the engine itself gives the file it
// replaces; what root owned there before, and the previous state the restore moved
// aside, keep their owner.
func TestDRRestoreAsRootGivesTheEngineItsFiles(t *testing.T) {
	e := newRestoreEstate(t)
	// The package's install record: root's, beside the engine's files, on purpose.
	manifest := filepath.Join(e.target, "install-manifest.json")
	if err := os.WriteFile(manifest, []byte("{}\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	before := estateFiles(t, e.target)

	const engineUID, engineGID = 64042, 64043
	given := restoreAsRootOver(t)

	out, err := runDR(t, e.howToRestore(t)...)
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}

	after := estateFiles(t, e.target)
	created := 0
	for id, path := range after {
		existed := !wroteByRestore(before, id, path)
		owner, gave := given[path]
		switch {
		case existed && gave:
			t.Errorf("%s was there before the restore and was given away", path)
		case !existed && !gave:
			t.Errorf("%s was written by the restore and left to root: the engine cannot open it", path)
		case gave && owner != [2]int{engineUID, engineGID}:
			t.Errorf("%s was given to %v, want the data directory's account %d:%d", path, owner, engineUID, engineGID)
		}
		if !existed {
			created++
		}
	}
	if created == 0 {
		t.Fatal("the restore wrote nothing new in the data directory")
	}
	if _, gave := given[manifest]; gave {
		t.Errorf("root's install record was given to the engine's account")
	}

	// The mode of each restored file is the one the engine gave the file it replaced.
	preserved, err := filepath.Glob(filepath.Join(e.target, "*.pre-restore-*"))
	if err != nil || len(preserved) == 0 {
		t.Fatalf("the restore moved nothing aside (%v): %v", err, preserved)
	}
	for _, old := range preserved {
		restored := old[:strings.Index(old, ".pre-restore-")]
		// Everything moved aside is named in what the restore says.
		if !strings.Contains(out, filepath.Base(old)) {
			t.Errorf("the restore moved %s aside without naming it:\n%s", filepath.Base(old), out)
		}
		// The replaced database's write-ahead log, shared memory and journal are its
		// own: the restored database is the bundle's single file and must not replay
		// them, so they have no restored counterpart. Those that were there before the
		// restore keep their owner (the walk above holds it); those the restore's own
		// read of the old database created are its writing, given like the rest.
		switch filepath.Base(restored) {
		case "olivares.db-wal", "olivares.db-shm", "olivares.db-journal":
			continue
		}
		if _, gave := given[old]; gave {
			t.Errorf("%s, the previous state, was given away", filepath.Base(old))
		}
		oi, err := os.Lstat(old)
		if err != nil {
			t.Fatal(err)
		}
		ri, err := os.Lstat(restored)
		if err != nil {
			t.Errorf("%s was moved aside and not restored: %v", filepath.Base(restored), err)
			continue
		}
		if ri.Mode().Perm() != oi.Mode().Perm() {
			t.Errorf("%s: mode %v, the engine's own is %v", filepath.Base(restored), ri.Mode().Perm(), oi.Mode().Perm())
		}
	}
	if !strings.Contains(out, "now belong to uid 64042, gid 64043") {
		t.Errorf("the restore does not say whose its files now are:\n%s", out)
	}
}

// TestDRRestoreAsRootGivesWhatItWritesWhereRootsOwnFilesWere: the how-to's restore of a
// server that has an administrator, onto a replacement machine where root already ran
// `olivares first-boot --new-token`, which left public/setup.complete root's. The restore
// retires the machine's setup token, which replaces that marker, and then writes the
// node's activation file; ext4 gives that file the marker's number. Every file the
// restore wrote goes to the account that owns the data directory, that one too: the
// engine refuses to start on an activation file it cannot read.
func TestDRRestoreAsRootGivesWhatItWritesWhereRootsOwnFilesWere(t *testing.T) {
	for _, mode := range [][]string{nil, {"--in-place"}} {
		t.Run(strings.Join(append([]string{"restore"}, mode...), " "), func(t *testing.T) {
			prevVersion := version
			version = "1.9.0"
			t.Cleanup(func() { version = prevVersion })
			clearSealerKeyEnv(t)
			t.Setenv(envExecutionEnvironmentID, "")
			src := t.TempDir()
			estateWithAdministrator(t, src)
			e := restoreEstate{
				bundle: filepath.Join(t.TempDir(), "olivares-dr.drbundle"),
				pass:   filepath.Join(t.TempDir(), "pass"),
				target: t.TempDir(),
			}
			if err := os.WriteFile(e.pass, []byte("a strong DR passphrase\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", e.bundle, "--passphrase-file", e.pass); err != nil {
				t.Fatalf("backup: %v\n%s", err, out)
			}
			// The replacement machine: its own first start, its token, the package's record.
			seedDataDir(t, e.target)
			recordConsole(t, e.target)
			if err := os.MkdirAll(filepath.Join(e.target, "public"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(e.target, "install-manifest.json"), []byte("{}\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			// What `sudo olivares first-boot --new-token` does there: it retires the token,
			// which leaves public/setup.complete, then mints the replacement.
			if err := secure.NewSetupToken(filepath.Join(e.target, "setup.token")).Consume(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(e.target, "public", "setup.complete")); err != nil {
				t.Fatalf("retiring the token left no public/setup.complete: %v", err)
			}
			mintLeftoverToken(t, e.target)
			before := estateFiles(t, e.target)
			given := restoreAsRootOver(t)

			out, err := runDR(t, append(e.howToRestore(t), mode...)...)
			if err != nil {
				t.Fatalf("restore: %v\n%s", err, out)
			}
			if !strings.Contains(out, "setup token retired") {
				t.Fatalf("the restore did not retire the replacement machine's token:\n%s", out)
			}
			activation := filepath.Join(e.target, "enterprise-activation.json")
			if _, err := os.Lstat(activation); err != nil {
				t.Fatalf("the restore wrote no activation file: %v", err)
			}
			for id, path := range estateFiles(t, e.target) {
				if wroteByRestore(before, id, path) && given[path] != [2]int{64042, 64043} {
					t.Errorf("%s was written by the restore and left to root (%v): the engine cannot open it", path, given[path])
				}
			}
		})
	}
	runRealRootDRRestoreSubtest(t)
	t.Run("what the restore says of the registered folders' owners", func(t *testing.T) {
		old, here := dr.TreeAccount{UID: 999999, GID: 989989}, dr.TreeAccount{UID: 987, GID: 987}
		unknown := dr.TreeAccount{UID: dr.UnknownID, GID: dr.UnknownID}
		for name, c := range map[string]struct {
			o         restoredOwners
			rep       dr.TreeRestoreReport
			says, not []string
		}{
			"the same numbers": {restoredOwners{here, here}, dr.TreeRestoreReport{OwnerMapped: 3, OwnerKept: 2}, nil, []string{"o"}},
			"other numbers": {restoredOwners{old, here}, dr.TreeRestoreReport{OwnerMapped: 3, OwnerMappedAt: "/srv/a"},
				[]string{"3 files and folders (for example /srv/a) belonged to the service account (999999:989989)", "belong to it here (987:987)"}, []string{"note:", "number was kept"}},
			// Id 0 is an account that every machine has, whatever system runs the test.
			"numbers of another account here": {restoredOwners{dr.TreeAccount{}, here}, dr.TreeRestoreReport{OwnerMapped: 1, OwnerMappedAt: "/srv/a"},
				[]string{"uid 0 is the account ", "gid 0 is the group ", "the restore gave it none of the service account's files"}, nil},
			"an account there with this account's number": {restoredOwners{old, here}, dr.TreeRestoreReport{OwnerMapped: 3, OwnerKept: 2, OwnerTaken: 7, OwnerTakenAt: []string{"/srv/a", "/srv/b"}},
				[]string{"2 have another owner or group"}, []string{"WARNING"}},
			"only another group": {restoredOwners{dr.TreeAccount{UID: 987, GID: 989989}, here}, dr.TreeRestoreReport{OwnerMapped: 1, OwnerMappedAt: "/srv/a"},
				[]string{"belonged to the service account's group (989989)", "belong to it here (987)"}, []string{"987:", "uid 987"}},
			"a group the backup does not show": {restoredOwners{dr.TreeAccount{UID: 999999, GID: dr.UnknownID}, here}, dr.TreeRestoreReport{OwnerMapped: 1, OwnerKept: 1, OwnerMappedAt: "/srv/a"},
				[]string{"does not show the service account's group", "belonged to the service account (uid 999999)", "belong to it here (uid 987)"}, []string{"987:987", "?"}},
			"an account in root's group": {restoredOwners{old, dr.TreeAccount{UID: 987}}, dr.TreeRestoreReport{OwnerMapped: 1, OwnerKept: 1, OwnerMappedAt: "/srv/a"},
				[]string{"belonged to the service account (uid 999999)", "belong to it here (uid 987)"}, []string{"does not show", "987:0"}},
			"a second run": {restoredOwners{old, here}, dr.TreeRestoreReport{}, nil, []string{"o"}},
			"a second run of a bundle that does not say": {restoredOwners{unknown, here}, dr.TreeRestoreReport{}, nil, []string{"o"}},
			"a bundle that does not say": {restoredOwners{unknown, here}, dr.TreeRestoreReport{OwnerKept: 4},
				[]string{"does not show the service account's user and group", "keep the number it recorded"}, []string{"belonged to the service account"}},
		} {
			got := c.o.note(c.rep)
			for _, want := range c.says {
				if !strings.Contains(got, want) {
					t.Errorf("%s: %q does not say %q", name, got, want)
				}
			}
			for _, not := range c.not {
				if strings.Contains(got, not) {
					t.Errorf("%s: %q must not say %q", name, got, not)
				}
			}
		}
		warning := restoredOwners{old, here}.taken(dr.TreeRestoreReport{OwnerTaken: 7, OwnerTakenAt: []string{"/srv/a", "/srv/b"}})
		for _, want := range []string{"WARNING: 7 files and folders", "(987:987)", "sudo chown -h", "setfacl -x", "\n  /srv/a\n  /srv/b\n  and 5 more"} {
			if !strings.Contains(warning, want) {
				t.Errorf("the warning %q does not say %q", warning, want)
			}
		}
	})
}

// TestDRRestoreAsAnotherAccountIsRefused: an account other than root cannot give
// files away, and the engine's account could not read the files it would write. It
// is refused before anything changes, with the two commands that work.
func TestDRRestoreAsAnotherAccountIsRefused(t *testing.T) {
	e := newRestoreEstate(t)
	before := estateFiles(t, e.target)
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
	}))

	out, err := runDR(t, e.howToRestore(t)...)
	if err == nil {
		t.Fatalf("a restore by another account than the engine's ran:\n%s", out)
	}
	if got := exitcode.From(err); got != exitcode.Usage {
		t.Errorf("exit code = %d, want %d", got, exitcode.Usage)
	}
	for _, want := range []string{"belongs to uid 64042", "sudo olivares dr restore", "sudo -u '#64042' olivares dr restore", "nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not say %q: %v", want, err)
		}
	}
	if after := estateFiles(t, e.target); len(after) != len(before) {
		t.Errorf("the refused restore changed the data directory: %d entries before, %d after", len(before), len(after))
	}
}

// TestDRRestoreByTheEngineAccountIntoARootOwnedVolume: the Business Helm restore. A fresh
// Kubernetes persistent volume is root's and fsGroup opens it to the pod's group; the restore
// runs in a pod as the engine's account, as the chart's pods do. It restores, as that account.
func TestDRRestoreByTheEngineAccountIntoARootOwnedVolume(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the case is an account other than root")
	}
	e := newRestoreEstate(t)
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return false },
		DirOwner: func(string) (int, int, error) { return 0, 65532, nil },
	}))
	if out, err := runDR(t, e.howToRestore(t)...); err != nil {
		t.Fatalf("the restore into a root-owned volume this account may write in was refused: %v\n%s", err, out)
	}
}

// TestDRRestoreGivesWhatItWroteTheHostsSELinuxLabels: on an SELinux host the restore, run by root
// in its own domain, gives what it wrote the labels of the host's policy (restorecon), so a restored
// tool keeps the installed tools' type and the engine may run it; it says so, and a relabel that
// fails fails the restore with the command to run. Without SELinux it gives nothing and says nothing.
func TestDRRestoreGivesWhatItWroteTheHostsSELinuxLabels(t *testing.T) {
	var calls [][]string
	prev := restoreSELinuxLabels
	t.Cleanup(func() { restoreSELinuxLabels = prev })
	restoreSELinuxLabels = func(_ string, paths []string) (bool, dr.LabelsLeft, error) {
		calls = append(calls, paths)
		if _, err := os.Stat(filepath.Join(paths[0], "olivares.db")); err != nil {
			t.Errorf("relabeled before the store was restored: %v", err)
		}
		return true, dr.LabelsLeft{}, nil
	}
	e := newRestoreEstate(t)
	out, err := runDR(t, e.howToRestore(t)...)
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if len(calls) != 1 || calls[0][0] != e.target {
		t.Fatalf("relabeled %v, want the data directory %s once", calls, e.target)
	}
	if !strings.Contains(out, "SELinux: what the restore wrote has the labels of this host's policy") {
		t.Errorf("the restore does not say it relabeled:\n%s", out)
	}

	restoreSELinuxLabels = func(string, []string) (bool, dr.LabelsLeft, error) {
		return true, dr.LabelsLeft{}, errors.New("restorecon failed")
	}
	e = newRestoreEstate(t)
	out, err = runDR(t, e.howToRestore(t)...)
	if err == nil || !strings.Contains(err.Error(), "restorecon failed") || !strings.Contains(err.Error(), "restorecon -R "+e.target) {
		t.Fatalf("a failed relabel: %v\n%s; want the restore to fail naming the command", err, out)
	}

	restoreSELinuxLabels = func(string, []string) (bool, dr.LabelsLeft, error) { return false, dr.LabelsLeft{}, nil }
	e = newRestoreEstate(t)
	out, err = runDR(t, e.howToRestore(t)...)
	if err != nil || strings.Contains(out, "SELinux:") {
		t.Fatalf("without SELinux: %v\n%s; want a restore that says nothing of it", err, out)
	}
}
