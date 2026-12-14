// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// restoreUsernsStage names the test a child runs as root of its own user and mount namespace.
const restoreUsernsStage = "OLIVARES_TEST_RESTORE_USERNS"

// asRootOfAMountNamespace runs body in a child of this test binary that is root of its own user
// namespace with its own mount namespace (unshare -rm): it can mount a small tmpfs, a read-only one,
// or a file over /etc/fstab, and nothing it mounts reaches the host. Where the host allows no user
// namespace the test is skipped, saying so.
func asRootOfAMountNamespace(t *testing.T, body func(t *testing.T)) {
	t.Helper()
	if os.Getenv(restoreUsernsStage) == t.Name() {
		if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); errors.Is(err, unix.EPERM) {
			t.Skipf("this host gives a user namespace no right to mount (%v)", err)
		} else if err != nil {
			t.Fatalf("make the mount namespace private: %v", err)
		}
		body(t)
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), restoreUsernsStage+"="+t.Name())
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
		GidMappingsEnableSetgroups: false,
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Skipf("this host gives no user namespace to an unprivileged process (%v): the restore's checks of the filesystems it writes to are not exercised here", err)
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

func mountTmpfs(t *testing.T, dir string, flags uintptr, size string) {
	t.Helper()
	if err := unix.Mount("tmpfs", dir, "tmpfs", flags, "size="+size+",mode=0755"); err != nil {
		t.Fatalf("mount a tmpfs of %s on %s: %v", size, dir, err)
	}
}

// backUpAFolder makes a data directory with one registered folder at folder holding size bytes in
// big.bin, backs it up, and gives the bundle and its passphrase file.
func backUpAFolder(t *testing.T, folder string, size int) (bundle, pf string) {
	t.Helper()
	src := t.TempDir()
	seedDataDir(t, src)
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
	registerFolder(t, src, "docs", folder, "rw", nil)
	pf = l3Passphrase(t)
	bundle = filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	return bundle, pf
}

func emptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("a restore that stopped wrote into %s: %v", dir, entries)
	}
}

func refusedUnchanged(t *testing.T, dst, before string, err error, out string, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("the restore completed:\n%s", out)
	}
	if got := exitcode.From(err); got != exitcode.Conflict {
		t.Fatalf("exit %d, want %d: %v\n%s", got, exitcode.Conflict, err, out)
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal lacks %q:\n%v", want, err)
		}
	}
	if after := dataDirState(t, dst); after != before {
		t.Fatalf("a restore that stopped changed the target:\nbefore %s\nafter  %s", before, after)
	}
}

// A restore either completes or changes nothing. Restoring a server whose registered folder lands on a
// filesystem without room for it replaced the store and its keys, kept the old ones as
// *.pre-restore-*, and then stopped, exit 1, «the store is restored but its files are not: … no space
// left on device». It now refuses before it writes anything, exit 5, naming the folder, the filesystem,
// the bytes it needs and the bytes free, with the data directory as it was, byte for byte, and the
// filesystem as it was; the same for a --files-root on a filesystem without room; and the documented
// way out, --files-root on a filesystem with room, completes.
func TestARestoreWithoutRoomForItsFoldersChangesNothing(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		prevVersion := version
		version = "1.9.0"
		t.Cleanup(func() { version = prevVersion })
		base := t.TempDir()
		srv := filepath.Join(base, "srv")
		folder := filepath.Join(srv, "docs")
		bundle, pf := backUpAFolder(t, folder, 2<<20)

		// The second machine: /srv is a filesystem of 256 KiB, and the server has an estate of its own.
		if err := os.RemoveAll(srv); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(srv, 0o755); err != nil {
			t.Fatal(err)
		}
		mountTmpfs(t, srv, 0, "256k")
		t.Cleanup(func() { _ = unix.Unmount(srv, unix.MNT_DETACH) })
		dst := t.TempDir()
		seedDataDir(t, dst)
		before := dataDirState(t, dst)
		args := []string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force",
			"--operator", "ops@example.test", "--reason", "restore drill"}

		out, err := runDR(t, args...)
		refusedUnchanged(t, dst, before, err, out, "nothing was restored", "the filesystem mounted at "+srv+":",
			"bytes are free", "folder docs ("+folder+")", "--files-root <directory>")
		emptyDir(t, srv)

		small := filepath.Join(base, "small")
		if err := os.Mkdir(small, 0o755); err != nil {
			t.Fatal(err)
		}
		mountTmpfs(t, small, 0, "256k")
		t.Cleanup(func() { _ = unix.Unmount(small, unix.MNT_DETACH) })
		out, err = runDR(t, append(args, "--files-root", small)...)
		refusedUnchanged(t, dst, before, err, out, "the filesystem mounted at "+small+":", "folder docs ("+filepath.Join(small, "folder-docs")+")")
		emptyDir(t, small)

		roomy := t.TempDir()
		if out, err := runDR(t, append(args, "--files-root", roomy)...); err != nil {
			t.Fatalf("the restore with --files-root on a filesystem with room: %v\n%s", err, out)
		}
		if info, err := os.Stat(filepath.Join(roomy, "folder-docs", "big.bin")); err != nil || info.Size() != 2<<20 {
			t.Fatalf("the restored folder's file: %v %v", info, err)
		}
	})
}

// A folder whose mount is missing is not restored onto the disk underneath unless the person says
// so. With /etc/fstab declaring the folder's disk and that disk not mounted, the folder's mount point
// is an empty folder of the disk below: a restore wrote the folder there and exited 0, and the files
// were hidden once the disk was mounted. Without --force it now refuses before it writes anything,
// naming the mount point, fstab, and every way through in order (mount it, --files-root, --force,
// the fstab line); with --force it writes onto the disk underneath and says so in one warning line;
// with the disk mounted the same restore completes onto it, with no warning. The real /etc/fstab and
// /proc/self/mountinfo are read: a file of this test is mounted over /etc/fstab in the test's own mount
// namespace.
func TestARestoreRefusesAFolderWhoseMountIsMissing(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		prevVersion := version
		version = "1.9.0"
		t.Cleanup(func() { version = prevVersion })
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		disk := filepath.Join(base, "disk")
		if err := os.Mkdir(disk, 0o755); err != nil {
			t.Fatal(err)
		}
		mountTmpfs(t, disk, 0, "16m")
		folder := filepath.Join(disk, "docs")
		bundle, pf := backUpAFolder(t, folder, 64<<10)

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
		restore := func(dst string, more ...string) (string, error) {
			return runDR(t, append([]string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
				"--operator", "ops@example.test", "--reason", "restore drill"}, more...)...)
		}
		// Without --force, into the clean data directory of a new machine (one that already holds an
		// engine's files needs --force for them, and says so first).
		dst := t.TempDir()
		before := dataDirState(t, dst)
		out, err := restore(dst)
		refusedUnchanged(t, dst, before, err, out, "nothing was restored",
			"folder docs ("+folder+"): "+disk+" is a mount point in /etc/fstab and is not mounted\n",
			"  mount it, then run this restore again: sudo mount "+disk+"\n"+
				"  restore the folders under another directory: olivares dr restore … --files-root <directory>\n"+
				"  write on the disk underneath: olivares dr restore … --force",
			"if the disk of "+disk+" is gone for good: /etc/fstab is what declares it; remove its line from /etc/fstab, then sudo systemctl daemon-reload")
		emptyDir(t, disk)

		// --force: onto the disk underneath, said once.
		dst = t.TempDir()
		seedDataDir(t, dst)
		out, err = restore(dst, "--force")
		if err != nil {
			t.Fatalf("the restore with --force: %v\n%s", err, out)
		}
		if !strings.Contains(out, "warning: --force: folder docs ("+folder+") is written on the disk underneath "+disk+", a mount point in /etc/fstab with nothing mounted there") {
			t.Fatalf("--force wrote under a missing mount without its warning:\n%s", out)
		}
		if info, err := os.Stat(filepath.Join(folder, "big.bin")); err != nil || info.Size() != 64<<10 {
			t.Fatalf("the folder's file on the disk underneath: %v %v", info, err)
		}
		if err := os.RemoveAll(folder); err != nil {
			t.Fatal(err)
		}

		// The first way through: the disk mounted. The same restore completes onto it, with no warning.
		mountTmpfs(t, disk, 0, "16m")
		t.Cleanup(func() { _ = unix.Unmount(disk, unix.MNT_DETACH) })
		dst = t.TempDir()
		seedDataDir(t, dst)
		out, err = restore(dst, "--force")
		if err != nil {
			t.Fatalf("the restore with the disk mounted: %v\n%s", err, out)
		}
		if strings.Contains(out, "warning: --force: folder docs") {
			t.Fatalf("a warning for a mounted disk:\n%s", out)
		}
		if info, err := os.Stat(filepath.Join(folder, "big.bin")); err != nil || info.Size() != 64<<10 {
			t.Fatalf("the restored folder's file: %v %v", info, err)
		}
	})
}

// Run as root, a restore whose folder cannot be written names the folder, what blocks it and why,
// and prints no command that cannot work: on a read-only filesystem «sudo install -d» fails like the
// restore. The data directory stays as it was.
func TestARestoreAsRootNamesWhatBlocksAFolderAndNoCommandThatCannotWork(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		prevVersion := version
		version = "1.9.0"
		t.Cleanup(func() { version = prevVersion })
		base := t.TempDir()
		ro := filepath.Join(base, "ro")
		folder := filepath.Join(ro, "docs")
		bundle, pf := backUpAFolder(t, folder, 4<<10)
		if err := os.RemoveAll(ro); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(ro, 0o755); err != nil {
			t.Fatal(err)
		}
		mountTmpfs(t, ro, unix.MS_RDONLY, "16m")
		t.Cleanup(func() { _ = unix.Unmount(ro, unix.MNT_DETACH) })
		dst := t.TempDir()
		seedDataDir(t, dst)
		before := dataDirState(t, dst)
		out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force",
			"--operator", "ops@example.test", "--reason", "restore drill")
		refusedUnchanged(t, dst, before, err, out, "nothing was restored: run as ",
			"folder docs ("+folder+"): "+ro+" cannot be written: "+unix.EROFS.Error(), "--files-root <directory>")
		if msg := err.Error(); strings.Contains(msg, "install -d") || strings.Contains(msg, "needs what only root can give") {
			t.Fatalf("root's refusal prints a command that cannot work:\n%s", msg)
		}
	})
}

// aTestDisk is a small tmpfs a test mounted: the only kind of filesystem a filler may write to.
type aTestDisk struct {
	path string // its mount point
	size int64  // the size the test asked for, in bytes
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

// A test never fills a filesystem it did not make. A filler pointed at a folder of the host's own
// filesystem, with the size of a small tmpfs promised, refuses before it writes a byte, naming the
// folder and what it found; and a filler whose filesystem holds more than it was promised stops at
// that size and removes what it wrote.
func TestAFillerWritesOnlyOnTheTmpfsItsTestMounted(t *testing.T) {
	host := t.TempDir()
	r := &fatalRecorder{TB: t}
	var fl *aFiller
	done := make(chan struct{})
	go func() { defer close(done); fl = aFillerOn(r, host, aTestDisk{path: host, size: 1 << 20}) }()
	<-done
	if fl != nil || !strings.Contains(r.fatal, "a filler writes only on the small tmpfs the test mounted, and "+host+" is not on it: ") {
		t.Fatalf("a filler on the host's own filesystem did not refuse: %q", r.fatal)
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

// A restore that cannot finish changes nothing. Its checks settle the room of every filesystem it
// writes to before it writes; another program can still fill one while it writes. A restore whose
// folder's disk was filled between its checks and its write replaced the store and its keys, then
// stopped, «the store is restored but its files are not: … no space left on device», with the store
// of the backup in the data directory and the folder half written. It now puts the state before it
// back, and says so: the data directory as it was, byte for byte, the files it replaced in the folder
// back, what it wrote removed. The same for an --in-place restore.
func TestARestoreWhoseDiskIsFilledWhileItWritesChangesNothing(t *testing.T) {
	asRootOfAMountNamespace(t, func(t *testing.T) {
		prevVersion := version
		version = "1.9.0"
		t.Cleanup(func() { version = prevVersion })
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		srv := filepath.Join(base, "srv")
		folder := filepath.Join(srv, "docs")
		bundle, pf := backUpAFolder(t, folder, 1<<20)
		if err := os.RemoveAll(srv); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(srv, 0o755); err != nil {
			t.Fatal(err)
		}
		mountTmpfs(t, srv, 0, "16m")
		t.Cleanup(func() { _ = unix.Unmount(srv, unix.MNT_DETACH) })
		prevPlanned := drRestorePlanned
		t.Cleanup(func() { drRestorePlanned = prevPlanned })

		for _, way := range [][]string{{"--force"}, {"--in-place", "--force"}} {
			// The second machine has the folder, with a file of the same name and one of its own.
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, "big.bin"), []byte("this machine's big.bin\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, "own.txt"), []byte("a file only this machine has\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			dst := t.TempDir()
			seedDataDir(t, dst)
			before, folderBefore := dataDirState(t, dst), dataDirState(t, folder)
			filler := aFillerOn(t, srv, aTestDisk{path: srv, size: 16 << 20})
			filled, fillErr := false, error(nil)
			drRestorePlanned = func() { filled, fillErr = true, filler.fill() }
			out, err := runDR(t, append([]string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
				"--operator", "ops@example.test", "--reason", "restore drill"}, way...)...)
			if fillErr != nil {
				t.Fatal(fillErr)
			}
			if !filled {
				t.Fatalf("%v: the restore stopped before its write:\n%v\n%s", way, err, out)
			}
			if err == nil {
				t.Fatalf("%v: the restore completed on a full disk:\n%s", way, out)
			}
			for _, want := range []string{"nothing was restored: ", "no space left on device",
				"the state before this restore is back (the copies it kept as *.pre-restore-"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("%v: the error lacks %q:\n%v", way, want, err)
				}
			}
			if after := dataDirState(t, dst); after != before {
				t.Fatalf("%v: a restore that could not finish changed the data directory:\nbefore %s\nafter  %s", way, before, after)
			}
			if after := dataDirState(t, folder); after != folderBefore {
				t.Fatalf("%v: a restore that could not finish changed the folder:\nbefore %s\nafter  %s", way, folderBefore, after)
			}
			filler.free()
			drRestorePlanned = func() {}

			// With the room back, the same restore completes, and keeps no copy of what it replaced.
			if out, err := runDR(t, append([]string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf,
				"--operator", "ops@example.test", "--reason", "restore drill"}, way...)...); err != nil {
				t.Fatalf("%v: the restore with room: %v\n%s", way, err, out)
			}
			if info, err := os.Stat(filepath.Join(folder, "big.bin")); err != nil || info.Size() != 1<<20 {
				t.Fatalf("%v: the restored file: %v %v", way, info, err)
			}
			if kept, _ := filepath.Glob(filepath.Join(folder, "*.pre-restore-*")); len(kept) != 0 {
				t.Fatalf("%v: a complete restore left the copies it kept: %v", way, kept)
			}
			if err := os.RemoveAll(folder); err != nil {
				t.Fatal(err)
			}
		}
	})
}
