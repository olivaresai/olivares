// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package api

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/dr"
)

// consoleRestoreUsernsStage names the test a child runs as root of its own user and mount namespace.
const consoleRestoreUsernsStage = "OLIVARES_TEST_CONSOLE_RESTORE_USERNS"

// asRootOfAMountNamespace runs body in a child of this test binary that is root of its own user
// namespace with its own mount namespace (unshare -rm): it can mount a small tmpfs or a file over
// /etc/fstab, and nothing it mounts reaches the host. Where the host allows no user namespace the
// test is skipped, saying so.
func asRootOfAMountNamespace(t *testing.T, body func(t *testing.T)) {
	t.Helper()
	if os.Getenv(consoleRestoreUsernsStage) == t.Name() {
		if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); errors.Is(err, unix.EPERM) {
			t.Skipf("this host gives a user namespace no right to mount (%v)", err)
		} else if err != nil {
			t.Fatalf("make the mount namespace private: %v", err)
		}
		body(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), consoleRestoreUsernsStage+"="+t.Name())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Skipf("this host gives no user namespace to an unprivileged process (%v): the console restore's checks of the filesystems it writes to are not exercised here", err)
	}
	err := cmd.Wait()
	t.Logf("as root of a user and mount namespace:\n%s", out.String())
	if err == nil && strings.Contains(out.String(), "--- SKIP: "+t.Name()) {
		t.Skip("skipped as root of a user and mount namespace (above)")
	}
	if err != nil {
		t.Fatalf("the test as root of a user and mount namespace: %v", err)
	}
	if !strings.Contains(out.String(), "--- PASS: "+t.Name()) {
		t.Fatalf("the test as root of a user and mount namespace did not pass")
	}
}

func mountConsoleTmpfs(t *testing.T, dir string, size string) {
	t.Helper()
	if err := unix.Mount("tmpfs", dir, "tmpfs", 0, "size="+size+",mode=0755"); err != nil {
		t.Fatalf("mount a tmpfs of %s on %s: %v", size, dir, err)
	}
}

// bundleOfAFolder backs up a registered folder «docs» at folder holding size random bytes in big.bin.
func bundleOfAFolder(t *testing.T, folder string, size int) string {
	t.Helper()
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	body := make([]byte, size)
	if _, err := rand.Read(body); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "big.bin"), body, 0o640); err != nil {
		t.Fatal(err)
	}
	bundle, _ := buildTestBundleWithTrees(t, "correct horse battery staple",
		[]dr.TreeSource{{Kind: dr.TreeKindFolder, Name: "docs", Path: folder}})
	return bundle
}

// dataDirOwnFiles are the files an engine's data directory holds besides its store and keys, and
// which a restore leaves as they are: the locks of the disaster-recovery operations (one beside the
// data directory's contents, one beside the store), and the marker that keeps the directory out of
// version control, which every start writes (a test's fresh directory gets it from the restore).
var dataDirOwnFiles = [...]string{".dr-control.lock", "olivares.db.dr-control.lock", ".gitignore"}

// refusedBeforeAnything checks a console restore job that must have refused before it changed
// anything: failed with the words, the store never drained, no maintenance, the live store and its
// key as they were, and nothing of the restore left in the data directory.
func refusedBeforeAnything(t *testing.T, job drJob, dataDir string, drained bool, s *Server, wants ...string) {
	t.Helper()
	if job.Status != drJobFailed {
		t.Fatalf("the console restore was not refused: status=%q phase=%q error=%q notes=%q", job.Status, job.Phase, job.Error, job.Notes)
	}
	for _, want := range wants {
		if !strings.Contains(job.Error, want) {
			t.Fatalf("the refusal lacks %q:\n%s", want, job.Error)
		}
	}
	if drained {
		t.Fatalf("a console restore that cannot finish drained the live store before it refused:\n%s", job.Error)
	}
	if s.drSvc.restartRequired.Load() {
		t.Fatal("a refused console restore left the engine in maintenance until a restart")
	}
	if !job.restartSafe {
		t.Fatal("a refused console restore says the engine must restart")
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		switch e.Name() {
		case "olivares.db", "olivares.db-wal", "olivares.db-shm", "audit-signing.key", dataDirOwnFiles[0], dataDirOwnFiles[1], dataDirOwnFiles[2]:
		default:
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) > 0 {
		t.Fatalf("a refused console restore left in the data directory: %v", names)
	}
	if key, err := os.ReadFile(filepath.Join(dataDir, "audit-signing.key")); err != nil || string(key) != liveSigningKey {
		t.Fatalf("a refused console restore changed the signing key: %q err=%v", key, err)
	}
}

// A restore either completes or changes nothing, from the console as from the command. A console
// restore whose registered folder lands on a filesystem without room for it drained the store,
// promoted the bundle's store and keys, then stopped writing the folder («no space left on device»),
// with the engine in maintenance until a restart put the state before it back. It now refuses before
// it drains anything, naming the folder, the filesystem, the bytes it needs and the bytes free; the
// engine keeps serving its store and keys as they were; with room the same restore completes.
func TestAConsoleRestoreWithoutRoomForAFolderChangesNothing(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		srv := filepath.Join(base, "srv")
		folder := filepath.Join(srv, "docs")
		bundle := bundleOfAFolder(t, folder, 2<<20)
		if err := os.RemoveAll(srv); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(srv, 0o755); err != nil {
			t.Fatal(err)
		}
		mountConsoleTmpfs(t, srv, "256k")
		t.Cleanup(func() { _ = unix.Unmount(srv, unix.MNT_DETACH) })

		drained := false
		job, dataDir, live, s := runConsoleRestoreBundle(t, bundle, false, false, func(string) { drained = true })
		refusedBeforeAnything(t, job, dataDir, drained, s, "nothing was restored", "the filesystem mounted at "+srv+":",
			"bytes are free", "folder docs ("+folder+")", "free that much space there, then run this restore again")
		var marker string
		if err := live.QueryRow("SELECT value FROM marker").Scan(&marker); err != nil || marker != "live" {
			t.Fatalf("a refused console restore changed the live store: marker=%q err=%v", marker, err)
		}
		if _, err := live.Exec("INSERT INTO marker VALUES ('after')"); err != nil {
			t.Fatalf("a live write after the refused restore: %v", err)
		}
		if entries, err := os.ReadDir(srv); err != nil || len(entries) != 0 {
			t.Fatalf("a refused console restore wrote into %s: %v %v", srv, entries, err)
		}

		// The way out the refusal names: room where the folder goes. The same restore completes.
		if err := unix.Unmount(srv, unix.MNT_DETACH); err != nil {
			t.Fatal(err)
		}
		mountConsoleTmpfs(t, srv, "16m")
		job, _, _, _ = runConsoleRestoreBundle(t, bundle, false, false)
		if job.Status != drJobCompleted {
			t.Fatalf("the console restore with room: status=%q error=%q", job.Status, job.Error)
		}
		if info, err := os.Stat(filepath.Join(folder, "big.bin")); err != nil || info.Size() != 2<<20 {
			t.Fatalf("the restored folder's file: %v %v", info, err)
		}
	})
}

// A folder whose mount is missing is not restored onto the disk underneath, from the console as
// from the command. With /etc/fstab declaring the folder's disk and that disk not mounted, a console
// restore wrote the folder onto the disk below and completed; the files were hidden once the disk was
// mounted. It now refuses before it drains anything, naming the mount point, fstab and the command
// that mounts it; with the disk mounted the same restore completes onto it. The real /etc/fstab and
// /proc/self/mountinfo are read: a file of this test is mounted over /etc/fstab in the test's own
// mount namespace.
func TestAConsoleRestoreRefusesAFolderWhoseMountIsMissing(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		disk := filepath.Join(base, "disk")
		if err := os.Mkdir(disk, 0o755); err != nil {
			t.Fatal(err)
		}
		mountConsoleTmpfs(t, disk, "16m")
		folder := filepath.Join(disk, "docs")
		bundle := bundleOfAFolder(t, folder, 64<<10)

		fstab := filepath.Join(t.TempDir(), "fstab")
		if err := os.WriteFile(fstab, []byte("UUID=0a1b / ext4 defaults 0 1\ntmpfs "+disk+" tmpfs size=16m,nofail 0 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount(fstab, "/etc/fstab", "", unix.MS_BIND, ""); err != nil {
			t.Skipf("no /etc/fstab to stand in for here: %v", err)
		}
		// The disk goes missing: its mount point is an empty folder of the disk below.
		if err := unix.Unmount(disk, 0); err != nil {
			t.Fatal(err)
		}

		drained := false
		job, dataDir, live, s := runConsoleRestoreBundle(t, bundle, false, false, func(string) { drained = true })
		refusedBeforeAnything(t, job, dataDir, drained, s, "nothing was restored",
			"folder docs ("+folder+"): "+disk+" is a mount point in /etc/fstab and is not mounted\n",
			"mount it, then run this restore again: sudo mount "+disk)
		var marker string
		if err := live.QueryRow("SELECT value FROM marker").Scan(&marker); err != nil || marker != "live" {
			t.Fatalf("a refused console restore changed the live store: marker=%q err=%v", marker, err)
		}
		if entries, err := os.ReadDir(disk); err != nil || len(entries) != 0 {
			t.Fatalf("a refused console restore wrote onto the disk underneath %s: %v %v", disk, entries, err)
		}

		// The way out the refusal names: mount the disk. The same restore completes onto it.
		mountConsoleTmpfs(t, disk, "16m")
		t.Cleanup(func() { _ = unix.Unmount(disk, unix.MNT_DETACH) })
		job, _, _, _ = runConsoleRestoreBundle(t, bundle, false, false)
		if job.Status != drJobCompleted {
			t.Fatalf("the console restore with the disk mounted: status=%q error=%q", job.Status, job.Error)
		}
		if info, err := os.Stat(filepath.Join(folder, "big.bin")); err != nil || info.Size() != 64<<10 {
			t.Fatalf("the restored folder's file: %v %v", info, err)
		}
	})
}

// aTestDisk is a small tmpfs a test mounted: the only kind of filesystem a filler may write to.
type aTestDisk struct {
	path string // its mount point
	size int64  // the size the test asked for, in bytes
}

// onASharedDiskOf runs what follows on one tmpfs of size bytes: every temporary folder of the test
// (the data directory, the bundle, the registered folder) is made on it, as on a server whose one
// disk holds them all. t.TempDir makes its folders under GOTMPDIR when it is set (as a build host's
// job runner sets it), and under TMPDIR otherwise: both are set, and the folder t.TempDir gives is
// checked to be on the tmpfs.
func onASharedDiskOf(t *testing.T, size int64) aTestDisk {
	t.Helper()
	path, err := os.MkdirTemp("", "olivares-shared-disk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	mountConsoleTmpfs(t, path, strconv.FormatInt(size, 10))
	t.Cleanup(func() { _ = unix.Unmount(path, unix.MNT_DETACH) })
	disk := aTestDisk{path: path, size: size}
	t.Setenv("GOTMPDIR", path)
	t.Setenv("TMPDIR", path)
	if why := notOnTheDisk(t.TempDir(), disk); why != "" {
		t.Fatalf("the test's temporary folders are not on the tmpfs it mounted at %s: %s", path, why)
	}
	return disk
}

// notOnTheDisk says why dir is not on the tmpfs the test mounted as disk, or "" when it is: the
// same device as the mount point, which is a mount point (a device other than its parent's), a tmpfs
// by statfs, and no larger than the size the test asked for.
func notOnTheDisk(dir string, disk aTestDisk) string {
	var d, m, p unix.Stat_t
	if err := unix.Stat(dir, &d); err != nil {
		return err.Error()
	}
	if err := unix.Stat(disk.path, &m); err != nil {
		return err.Error()
	}
	if err := unix.Stat(filepath.Dir(disk.path), &p); err != nil {
		return err.Error()
	}
	if m.Dev == p.Dev {
		return fmt.Sprintf("%s is not a mount point (device %d, as its parent's)", disk.path, m.Dev)
	}
	if d.Dev != m.Dev {
		return fmt.Sprintf("%s is on device %d, not on device %d mounted at %s", dir, d.Dev, m.Dev, disk.path)
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return err.Error()
	}
	if fs.Type != unix.TMPFS_MAGIC {
		return fmt.Sprintf("%s is on a filesystem of type %#x, not a tmpfs", dir, fs.Type)
	}
	if total := int64(fs.Blocks) * int64(fs.Bsize); total > disk.size {
		return fmt.Sprintf("the filesystem of %s holds %d bytes, more than the %d the test mounted", dir, total, disk.size)
	}
	return ""
}

// fillerMargin is how far past the size of the filesystem it was promised a filler may write
// before it stops: a tmpfs rounds its size up to whole pages.
const fillerMargin = 4 << 20

// aFiller writes into a filesystem of a test until it has no byte left, as another program can
// while a restore runs.
type aFiller struct {
	f       *os.File
	ceiling int64
}

// aFillerOn makes a filler in dir, which must be on disk, the tmpfs the test mounted; anything else
// fails the test before a byte is written. The filler's file is removed when the test ends, however
// it ends; the tmpfs dies with the test's mount namespace if the test binary is killed.
func aFillerOn(t testing.TB, dir string, disk aTestDisk) *aFiller {
	t.Helper()
	if why := notOnTheDisk(dir, disk); why != "" {
		t.Fatalf("a filler writes only on the small tmpfs the test mounted, and %s is not on it: %s", dir, why)
	}
	f, err := os.CreateTemp(dir, ".another-writer-*")
	if err != nil {
		t.Fatal(err)
	}
	fl := &aFiller{f: f, ceiling: disk.size + fillerMargin}
	t.Cleanup(fl.free)
	return fl
}

// fill writes until the filesystem has no byte left. It stops, removes what it wrote and fails once
// it has written more than the filesystem it was promised holds, whatever the first check said.
func (fl *aFiller) fill() error {
	chunk := make([]byte, 64<<10)
	var written int64
	for _, n := range []int{len(chunk), 4096, 512, 1} {
		for {
			if written+int64(n) > fl.ceiling {
				fl.free()
				return fmt.Errorf("the filler wrote %d bytes into %s, more than the filesystem it was promised holds: it stopped and removed them", written, fl.f.Name())
			}
			w, err := fl.f.Write(chunk[:n])
			written += int64(w)
			if errors.Is(err, unix.ENOSPC) {
				break
			}
			if err != nil {
				fl.free()
				return err
			}
		}
	}
	return nil
}

// free removes what the filler wrote.
func (fl *aFiller) free() {
	_ = fl.f.Close()
	_ = os.Remove(fl.f.Name())
}

// fatalRecorder stands in for a test whose Fatal ends the goroutine it runs on, recording the words.
type fatalRecorder struct {
	testing.TB
	fatal string
}

func (r *fatalRecorder) Fatal(args ...any) { r.fatal = fmt.Sprint(args...); runtime.Goexit() }
func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// aFillerOnTheHost runs aFillerOn on dir as it would run in a test, and returns the words of its
// refusal ("" when it did not refuse) with the filler it made.
func aFillerOnTheHost(t *testing.T, dir string, disk aTestDisk) (string, *aFiller) {
	r := &fatalRecorder{TB: t}
	var fl *aFiller
	done := make(chan struct{})
	go func() { defer close(done); fl = aFillerOn(r, dir, disk) }()
	<-done
	return r.fatal, fl
}

// A test never fills a filesystem it did not make. A filler pointed at a folder of the host's own
// filesystem, with the size of a small tmpfs promised, refuses before it writes a byte, naming the
// folder and what it found; and a filler whose filesystem holds more than it was promised stops at
// that size and removes what it wrote. A test's data directory once landed on a build host's disk
// (t.TempDir follows GOTMPDIR, the test moved only TMPDIR) and its filler wrote 220 GiB there.
func TestAFillerWritesOnlyOnTheTmpfsItsTestMounted(t *testing.T) {
	host := t.TempDir()
	why, fl := aFillerOnTheHost(t, host, aTestDisk{path: host, size: 1 << 20})
	if fl != nil || !strings.Contains(why, "a filler writes only on the small tmpfs the test mounted, and "+host+" is not on it: ") {
		t.Fatalf("a filler on the host's own filesystem did not refuse: %q", why)
	}
	if entries, err := os.ReadDir(host); err != nil || len(entries) != 0 {
		t.Fatalf("a refused filler wrote into %s: %v %v", host, entries, err)
	}

	// Whatever the first check said, a filler stops at the size it was promised.
	f, err := os.CreateTemp(host, ".another-writer-*")
	if err != nil {
		t.Fatal(err)
	}
	fl = &aFiller{f: f, ceiling: 1<<20 + fillerMargin}
	t.Cleanup(fl.free)
	if err := fl.fill(); err == nil || !strings.Contains(err.Error(), "more than the filesystem it was promised holds") {
		t.Fatalf("a filler on a filesystem larger than promised did not stop: %v", err)
	}
	if entries, err := os.ReadDir(host); err != nil || len(entries) != 0 {
		t.Fatalf("a filler that stopped left in %s: %v %v", host, entries, err)
	}
}

// folderState is every entry under dir, a file with the digest of its bytes and a link with what it
// points to, sorted.
func folderState(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("%s %x", rel, sha256.Sum256(b)))
			return nil
		}
		if link, err := os.Readlink(p); err == nil {
			lines = append(lines, rel+" -> "+link)
			return nil
		}
		lines = append(lines, rel+"/")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "; ")
}

// theStateBeforeTheRestore checks dataDir holds the store and the key it had before a console
// restore that did not happen, and nothing of the restore: opened anew, as the engine's next start
// opens it.
func theStateBeforeTheRestore(t *testing.T, dataDir string) {
	t.Helper()
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		switch e.Name() {
		case "olivares.db", "olivares.db-wal", "olivares.db-shm", "audit-signing.key", dataDirOwnFiles[0], dataDirOwnFiles[1], dataDirOwnFiles[2]:
		default:
			t.Errorf("left in the data directory: %s", e.Name())
		}
	}
	if key, err := os.ReadFile(filepath.Join(dataDir, "audit-signing.key")); err != nil || string(key) != liveSigningKey {
		t.Fatalf("the signing key is not the one before the restore: %q err=%v", key, err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var marker string
	if err := db.QueryRow("SELECT value FROM marker").Scan(&marker); err != nil || marker != "live" {
		t.Fatalf("the store is not the one before the restore: marker=%q err=%v", marker, err)
	}
}

// The next start finishes a console restore that a stop cut short, also on a full disk. Its
// rollback copied the preserved keys and store back, and on a disk another program had filled it
// stopped with «no space left on device»: the engine refused to start, and said to put the files
// back by hand. It now puts them back without writing any data (a hard link renamed over each
// name), and the engine starts on the state before the restore.
func TestTheStartAfterAConsoleRestoreWasCutShortPutsItBackOnAFullDisk(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		disk := onASharedDiskOf(t, 64<<20)
		dataDir, _, reached := stopConsoleRestoreAt(t, "keys_promoted")
		if !reached {
			t.Fatal("the restore never reached the keys_promoted boundary")
		}
		filler := aFillerOn(t, dataDir, disk)
		if err := filler.fill(); err != nil {
			t.Fatal(err)
		}
		recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil)
		if err != nil || !recovered {
			t.Fatalf("the start after a cut restore on a full disk: recovered=%t err=%v", recovered, err)
		}
		filler.free()
		theStateBeforeTheRestore(t, dataDir)
	})
}

// A console restore that cannot finish changes nothing, also when another program fills the disk
// it shares with the restore while the restore writes. Its checks passed; the disk filled after the
// store and the keys were promoted; writing the folder stopped with «no space left on device», and
// the job said to restart the engine, whose start then had to put the state back on that full disk.
// The restore now puts the state before it back at once, without the room it no longer has: the
// store, the key and the folder as they were (the folder's file of the same name back, what the
// restore wrote removed), and it says so; the next start, on a disk still full, has nothing to do.
func TestAConsoleRestoreWhoseDiskFillsWhileItWritesChangesNothing(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		disk := onASharedDiskOf(t, 64<<20)
		folder := filepath.Join(disk.path, "srv", "docs")
		bundle := bundleOfAFolder(t, folder, 2<<20)
		if err := os.RemoveAll(folder); err != nil {
			t.Fatal(err)
		}
		// This server's own folder: a file of the same name, and one of its own.
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "big.bin"), []byte("this server's big.bin\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "own.txt"), []byte("a file only this server has\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		folderBefore := folderState(t, folder)
		filler := aFillerOn(t, disk.path, disk)
		filled, fillErr := false, error(nil)
		consoleRestoreAtBoundary = func(stage, dataDir string) {
			if stage == "keys_promoted" {
				filled, fillErr = true, filler.fill()
			}
		}
		t.Cleanup(func() { consoleRestoreAtBoundary = nil })
		job, dataDir, _, s := runConsoleRestoreBundle(t, bundle, false, false)
		consoleRestoreAtBoundary = nil
		if fillErr != nil {
			t.Fatal(fillErr)
		}
		if !filled {
			t.Fatalf("the restore never reached the keys_promoted boundary: status=%q error=%q", job.Status, job.Error)
		}
		if why := notOnTheDisk(dataDir, disk); why != "" {
			t.Fatalf("the data directory is not on the shared disk: %s", why)
		}
		if job.Status != drJobFailed {
			t.Fatalf("the console restore on a full disk: status=%q error=%q", job.Status, job.Error)
		}
		for _, want := range []string{"nothing was restored: ", "no space left on device", "the state before this restore is back"} {
			if !strings.Contains(job.Error, want) {
				t.Fatalf("the job's error lacks %q:\n%s", want, job.Error)
			}
		}
		if !job.restartSafe {
			t.Fatalf("a restore put back says a restart is not safe: %s", job.Error)
		}
		if !s.drSvc.restartRequired.Load() {
			t.Fatal("the engine serves a store it drained")
		}
		// The disk is still full when the engine starts again.
		recovered, err := RecoverInterruptedConsoleRestore(dataDir, nil)
		if err != nil || recovered {
			t.Fatalf("the start after the restore was put back: recovered=%t err=%v", recovered, err)
		}
		filler.free()
		theStateBeforeTheRestore(t, dataDir)
		if after := folderState(t, folder); after != folderBefore {
			t.Fatalf("a console restore that could not finish changed the folder:\nbefore %s\nafter  %s", folderBefore, after)
		}
	})
}
