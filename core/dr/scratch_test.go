// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// scratchHost stands for the host's filesystems: each place by its folder, held in memory or
// not, with the bytes free there. A folder it does not name reads as a disk with room.
func scratchHost(t *testing.T, system string, fss map[string]RoomFilesystem) {
	t.Helper()
	prevProbe, prevSystem := roomProbe, scratchSystemDir
	t.Cleanup(func() { roomProbe, scratchSystemDir = prevProbe, prevSystem })
	scratchSystemDir = system
	roomProbe = func(p string) (RoomFilesystem, int, bool) {
		for dir, fs := range fss {
			if p == dir || strings.HasPrefix(p, dir+string(filepath.Separator)) {
				fs.MountPoint = dir
				return fs, 0, true
			}
		}
		return RoomFilesystem{Avail: 1 << 40, MountPoint: "/"}, 0, true
	}
}

func scratchPlaceAndMode(t *testing.T, dir, place, prefix string) {
	t.Helper()
	rest, ok := strings.CutPrefix(filepath.Base(dir), prefix)
	if filepath.Dir(dir) != place || !ok || rest == "" || strings.Trim(rest, "0123456789") != "" {
		t.Fatalf("scratch folder %s, want %s<digits> in %s", dir, prefix, place)
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("scratch folder %s: %v (%v), want a 0700 folder", dir, info, err)
	}
}

// TMPDIR, when set, is the operator's choice: the scratch folder is made there, private, even
// on a filesystem held in memory; without room there the command writes nothing and says how
// much it needs, where, and how to choose another place.
func TestMakeScratchUsesTMPDIRWhenSet(t *testing.T) {
	chosen, system := t.TempDir(), t.TempDir()
	scratchHost(t, system, map[string]RoomFilesystem{chosen: {Memory: true, Avail: 10 << 20}})
	t.Setenv("TMPDIR", chosen)
	s, err := MakeScratch("olivares-dr-verify-", 1<<20, "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Remove()
	scratchPlaceAndMode(t, s.Dir, chosen, "olivares-dr-verify-")

	_, err = MakeScratch("olivares-dr-verify-", 20<<20, "")
	var short *NoScratchError
	if !errors.As(err, &short) || short.TMPDIR != chosen || short.Need != 20<<20 {
		t.Fatalf("MakeScratch with TMPDIR short of room = %v, want a NoScratchError naming TMPDIR", err)
	}
	for _, want := range []string{"nothing was written", strconv.Itoa(20 << 20), chosen, strconv.Itoa(10<<20) + " bytes free", "set TMPDIR to a folder"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	if entries, _ := os.ReadDir(system); len(entries) != 0 {
		t.Fatalf("with TMPDIR set, the command wrote in %s: %v", system, entries)
	}
}

// Without TMPDIR the scratch folder is made on disk: in /var/tmp, or, when /var/tmp is held in
// memory (a tmpfs, as /tmp is on Debian 13, the measured failure) or has no room, in the data
// directory's tmp. With no place left, the command writes nothing and names each place and why.
func TestMakeScratchWithoutTMPDIRUsesADiskWithRoom(t *testing.T) {
	t.Setenv("TMPDIR", "")
	system, dataDir := t.TempDir(), t.TempDir()
	dataTmp := filepath.Join(dataDir, "tmp")
	if err := os.Mkdir(dataTmp, 0o700); err != nil {
		t.Fatal(err)
	}

	scratchHost(t, system, nil)
	s, err := MakeScratch("olivares-dr-restore-", 1<<30, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	scratchPlaceAndMode(t, s.Dir, system, "olivares-dr-restore-")
	s.Remove()

	scratchHost(t, system, map[string]RoomFilesystem{system: {Memory: true, Avail: 1 << 40}})
	s, err = MakeScratch("olivares-dr-restore-", 1<<30, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	scratchPlaceAndMode(t, s.Dir, dataTmp, "olivares-dr-restore-")
	s.Remove()

	// A place that cannot be written (/var/tmp on a container's read-only root) is passed over.
	scratchHost(t, system, nil)
	if err := os.Chmod(system, 0o500); err != nil {
		t.Fatal(err)
	}
	s, err = MakeScratch("olivares-dr-restore-", 1<<30, dataDir)
	_ = os.Chmod(system, 0o700)
	if os.Geteuid() != 0 {
		if err != nil {
			t.Fatal(err)
		}
		scratchPlaceAndMode(t, s.Dir, dataTmp, "olivares-dr-restore-")
	}
	if s != nil {
		s.Remove()
	}

	scratchHost(t, system, map[string]RoomFilesystem{system: {Avail: 5 << 20}, dataTmp: {Avail: 6 << 20}})
	_, err = MakeScratch("olivares-dr-restore-", 2225062955, dataDir)
	var short *NoScratchError
	if !errors.As(err, &short) || short.TMPDIR != "" || len(short.Tried) != 2 {
		t.Fatalf("MakeScratch with no room = %v, want a NoScratchError naming both places", err)
	}
	for _, want := range []string{"2225062955 bytes free", system + ": " + strconv.Itoa(5<<20) + " bytes free", dataTmp + ": " + strconv.Itoa(6<<20) + " bytes free", "TMPDIR="} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}

	scratchHost(t, system, map[string]RoomFilesystem{system: {Memory: true, Avail: 1 << 40}})
	_, err = MakeScratch("olivares-dr-verify-", 1, "")
	if !errors.As(err, &short) || !strings.Contains(err.Error(), "held in memory") {
		t.Fatalf("a verify with only a memory-backed place = %v, want it refused, saying why", err)
	}
	for _, place := range []string{system, dataTmp} {
		if entries, _ := os.ReadDir(place); len(entries) != 0 {
			t.Fatalf("a refused command wrote in %s: %v", place, entries)
		}
	}
}

// On a new volume no engine has started on, the data directory has no tmp. With a read-only /var/tmp
// (a container's root) a restore used to refuse there, with a volume it could write: the command now
// makes tmp, private, and removes it with its scratch folder.
func TestMakeScratchMakesTheDataDirectorysTmp(t *testing.T) {
	t.Setenv("TMPDIR", "")
	const prefix = "olivares-dr-restore-"
	noSystem := filepath.Join(t.TempDir(), "not-there")
	var refused *NoScratchError

	t.Run("a new volume", func(t *testing.T) {
		dataDir := t.TempDir()
		dataTmp := filepath.Join(dataDir, "tmp")
		scratchHost(t, noSystem, nil)
		s, err := MakeScratch(prefix, 1<<20, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		scratchPlaceAndMode(t, s.Dir, dataTmp, prefix)
		if info, err := os.Lstat(dataTmp); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("the data directory's tmp: %v (%v), want a 0700 folder", info, err)
		}
		// A second command there at the same time keeps it.
		other, err := MakeScratch(prefix, 1<<20, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		s.Remove()
		scratchPlaceAndMode(t, other.Dir, dataTmp, prefix)
		other.Remove()

		s, err = MakeScratch(prefix, 1<<20, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s.Remove()
		if _, err := os.Lstat(filepath.Dir(s.Dir)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the tmp the command made is still there: %v", err)
		}
	})

	t.Run("one that is there keeps its mode", func(t *testing.T) {
		dataDir := t.TempDir()
		dataTmp := filepath.Join(dataDir, "tmp")
		if err := os.Mkdir(dataTmp, 0o750); err != nil {
			t.Fatal(err)
		}
		scratchHost(t, noSystem, nil)
		s, err := MakeScratch(prefix, 1, dataDir)
		if err != nil {
			t.Fatal(err)
		}
		s.Remove()
		if info, err := os.Lstat(dataTmp); err != nil || info.Mode().Perm() != 0o750 {
			t.Fatalf("the tmp that was there: %v (%v), want it as it was", info, err)
		}
	})

	t.Run("nothing is made through a link", func(t *testing.T) {
		dataDir, target := t.TempDir(), filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Symlink(target, filepath.Join(dataDir, "tmp")); err != nil {
			t.Fatal(err)
		}
		scratchHost(t, noSystem, nil)
		if _, err := MakeScratch(prefix, 1, dataDir); !errors.As(err, &refused) {
			t.Fatalf("a tmp that is a link to nothing = %v, want a refusal", err)
		}
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the link's target was made: %v", err)
		}
	})

	t.Run("a data directory that is not there is not made", func(t *testing.T) {
		dataDir := filepath.Join(t.TempDir(), "data")
		scratchHost(t, noSystem, nil)
		if _, err := MakeScratch(prefix, 1, dataDir); !errors.As(err, &refused) {
			t.Fatalf("no data directory = %v, want a refusal", err)
		}
		if _, err := os.Lstat(dataDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the data directory was made: %v", err)
		}
	})

	t.Run("a refusal leaves no tmp", func(t *testing.T) {
		for _, fs := range []RoomFilesystem{{Avail: 1 << 10}, {Memory: true, Avail: 1 << 40}} {
			dataDir := t.TempDir()
			scratchHost(t, noSystem, map[string]RoomFilesystem{dataDir: fs})
			if _, err := MakeScratch(prefix, 1<<20, dataDir); !errors.As(err, &refused) {
				t.Fatalf("a volume of %+v = %v, want a refusal", fs, err)
			}
			if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
				t.Fatalf("a refused command wrote in the data directory: %v (%v)", entries, err)
			}
		}
	})

	t.Run("a data directory it cannot write says so", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes in a folder of mode 0500")
		}
		dataDir := t.TempDir()
		if err := os.Chmod(dataDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dataDir, 0o700) })
		scratchHost(t, noSystem, nil)
		if _, err := MakeScratch(prefix, 1, dataDir); !errors.As(err, &refused) || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("a data directory of mode 0500 = %v, want a refusal that says why", err)
		}
	})
}

// The engine's own scratch (a restore from the console) is made in the backup directory, never
// made itself, or in the engine's TMPDIR when its service sets one; without room it writes nothing
// and says what to free, without telling anyone to run a command again.
func TestMakeEngineScratchUsesTheBackupDirectory(t *testing.T) {
	t.Setenv("TMPDIR", "")
	backups := filepath.Join(t.TempDir(), "backups")
	var refused *NoScratchError
	if _, err := MakeEngineScratch("dr-restore-", 1, backups); !errors.As(err, &refused) || !refused.Engine {
		t.Fatalf("a backup directory that is not there = %v, want a refusal", err)
	}
	if _, err := os.Lstat(backups); !os.IsNotExist(err) {
		t.Fatalf("the backup directory was made: %v", err)
	}
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	scratchHost(t, t.TempDir(), map[string]RoomFilesystem{backups: {Memory: true, Avail: 1 << 30}})
	s, err := MakeEngineScratch("dr-restore-", 1<<20, backups)
	if err != nil {
		t.Fatal(err)
	}
	scratchPlaceAndMode(t, s.Dir, backups, "dr-restore-")
	s.Remove()

	scratchHost(t, t.TempDir(), map[string]RoomFilesystem{backups: {Avail: 7 << 20}})
	_, err = MakeEngineScratch("dr-restore-", 2225062955, backups)
	var short *NoScratchError
	if !errors.As(err, &short) || !short.Engine || short.Need != 2225062955 {
		t.Fatalf("MakeEngineScratch without room = %v, want an engine NoScratchError", err)
	}
	for _, want := range []string{"nothing was written", "2225062955 bytes free in the backup directory", backups + ": " + strconv.Itoa(7<<20) + " bytes free", "deleted from Backups", "engine's service environment"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "run the command again") {
		t.Errorf("the console's refusal %q tells to run a command again", err)
	}
	if entries, _ := os.ReadDir(backups); len(entries) != 0 {
		t.Fatalf("a refused restore wrote in %s: %v", backups, entries)
	}

	chosen := t.TempDir()
	t.Setenv("TMPDIR", chosen)
	s, err = MakeEngineScratch("dr-restore-", 1<<20, backups)
	if err != nil {
		t.Fatal(err)
	}
	scratchPlaceAndMode(t, s.Dir, chosen, "dr-restore-")
	s.Remove()
}

// CheckScratchRoom refuses a write the scratch folder's filesystem cannot take.
func TestCheckScratchRoom(t *testing.T) {
	dir := t.TempDir()
	scratchHost(t, t.TempDir(), map[string]RoomFilesystem{dir: {Avail: 100}})
	if err := CheckScratchRoom(dir, 100); err != nil {
		t.Fatal(err)
	}
	var short *NoScratchError
	if err := CheckScratchRoom(dir, 101); !errors.As(err, &short) || short.Need != 101 {
		t.Fatalf("CheckScratchRoom past the room = %v", err)
	}
}
