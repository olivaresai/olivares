// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A snapshot reads the folder's files itself. What it does with a very large one:
// it stops when its deadline passes, and it does not copy the file into the engine's own
// directory, which is on the disk every organization's store and ledger write to.

// engineBytes is how much the files under dir, a directory of the engine's own, hold.
func engineBytes(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, ierr := entry.Info(); ierr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

// sparseFile makes a file of size bytes that holds nothing on disk.
func sparseFile(name string, size int64) error {
	file, err := os.Create(name)
	if err != nil {
		return err
	}
	err = file.Truncate(size)
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	return err
}

// run_checkpoints.go: «checkpointDeadline bounds the snapshot a message waits for». The
// folder holds one very large file (a disk image, a core file: 64 GiB long, nothing on
// disk). The deadline passes while the engine reads it: the snapshot stops then, and leaves
// nothing of the file in the engine's own directory.
func TestASnapshotStopsAtItsDeadlineWhileItReadsAVeryLargeFile(t *testing.T) {
	f := newTreeFixture(t)
	const size = int64(64) << 30
	// The folder on another filesystem than the engine's directory when the host has one,
	// as a registered folder usually is.
	folder := f.folder
	if shm, err := os.MkdirTemp("/dev/shm", "held-large-"); err == nil {
		t.Cleanup(func() { _ = os.RemoveAll(shm) })
		if sparseFile(filepath.Join(shm, "disk.img"), size) == nil {
			folder = shm
		}
	}
	big := filepath.Join(folder, "disk.img")
	if folder == f.folder {
		if err := sparseFile(big, size); err != nil {
			t.Skipf("SKIPPED, not passed: no file of %d bytes can be made here: %v", size, err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fsFolder, fsEngine unix.Statfs_t
	_ = unix.Statfs(folder, &fsFolder)
	_ = unix.Statfs(filepath.Dir(f.repo), &fsEngine)
	t.Logf("the folder is at %s (filesystem type %#x), the engine's directory at %s (type %#x)", folder, fsFolder.Type, filepath.Dir(f.repo), fsEngine.Type)
	held, err := holdRunDir(&resolvedWorkspace{}, folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	dir := filepath.Dir(f.repo)
	before := engineBytes(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := checkpointSnapshot(ctx, f.repo, held, true)
		done <- err
	}()
	var (
		passed   time.Time // when the deadline was made to pass
		atPass   int64     // what the engine's directory had gained by then
		most     int64
		cut      bool // the file was cut short to end the read
		snapErr  error
		finished bool
	)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !finished {
		select {
		case snapErr = <-done:
			finished = true
		case <-tick.C:
			now := engineBytes(dir) - before
			most = max(most, now)
			switch {
			case passed.IsZero() && (now >= 32<<20 || time.Since(start) > 500*time.Millisecond):
				// The deadline passes here, while the engine is reading the file.
				atPass, passed = now, time.Now()
				cancel()
			case !passed.IsZero() && !cut && (now-atPass >= 1<<30 || time.Since(passed) > 10*time.Second):
				// Enough was seen. The file ends here, so the host's disk is spared.
				cut = true
				if err := os.Truncate(big, 0); err != nil {
					t.Errorf("the file could not be cut short: %v", err)
				}
			}
		}
	}
	if passed.IsZero() {
		t.Fatalf("the snapshot ended (%v) after %s, before its deadline was made to pass: nothing was measured", snapErr, time.Since(start))
	}
	after := time.Since(passed)
	t.Logf("the deadline passed %s after the start, with %d bytes gained by the engine's directory; the snapshot ended %s later (%v); most gained %d bytes; cut short: %v",
		passed.Sub(start).Round(time.Millisecond), atPass, after.Round(time.Millisecond), snapErr, most, cut)
	switch {
	case cut:
		t.Errorf("after its deadline passed the snapshot went on reading: the engine's own directory gained %d more bytes of the folder's file, and the snapshot ended only when the file was cut short, %s after the deadline",
			most-atPass, after.Round(time.Millisecond))
	case after > 2*time.Second:
		t.Errorf("the snapshot ended %s after its deadline passed, want it to stop when the deadline does", after.Round(time.Millisecond))
	case snapErr == nil:
		t.Error("a snapshot whose deadline passed while it read a file was kept")
	}
	if left := engineBytes(dir) - before; left > 1<<20 {
		t.Errorf("%d bytes are left in the engine's own directory by a snapshot that was stopped", left)
	}
}

// A large file is handed to git as it is read. The engine's own directory gains the object
// git makes of it (here almost nothing: the file is 512 MiB of zeros), never a copy of the
// file, and the snapshot holds the file whole.
func TestASnapshotOfALargeFileDoesNotCopyItIntoTheEnginesDirectory(t *testing.T) {
	f := newTreeFixture(t)
	const size = int64(512) << 20
	if err := sparseFile(filepath.Join(f.folder, "disk.img"), size); err != nil {
		t.Skipf("SKIPPED, not passed: no file of %d bytes can be made here: %v", size, err)
	}
	f.write("a.txt", "v1\n", 0o644)
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	dir := filepath.Dir(f.repo)
	before := engineBytes(dir)
	type result struct {
		tree string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		tree, err := checkpointSnapshot(context.Background(), f.repo, held, true)
		done <- result{tree, err}
	}()
	var most int64
	var got result
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for finished := false; !finished; {
		select {
		case got = <-done:
			finished = true
		case <-tick.C:
			most = max(most, engineBytes(dir)-before)
		}
	}
	if got.err != nil {
		t.Fatalf("the snapshot of a folder with a %d-byte file = %v", size, got.err)
	}
	t.Logf("the engine's directory gained at most %d bytes while a file of %d bytes was snapshotted", most, size)
	if most > size/8 {
		t.Errorf("the engine's own directory gained %d bytes during the snapshot of a %d-byte file of zeros: the file was copied there", most, size)
	}
	listed, err := gitOK(context.Background(), f.repo, "--git-dir="+f.repo, "ls-tree", "-r", "-l", got.tree)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listed, " 536870912\tdisk.img") || !strings.Contains(listed, "\ta.txt") {
		t.Errorf("the snapshot holds:\n%swant a.txt and disk.img whole (536870912 bytes)", listed)
	}
}

// A folder or a file the engine cannot read is not a path that went away: a tree without
// it would say the turn deleted it, and a rewind to that turn would remove it. No snapshot
// is kept then, as `git add` kept none; once it can be read again the snapshot holds it.
func TestASnapshotThatCouldNotReadAFolderOrAFileIsNotKept(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("SKIPPED, not passed: root reads every folder, so nothing is unreadable here")
	}
	f := newTreeFixture(t)
	f.write("a.txt", "v1\n", 0o644)
	f.write("sub/x.txt", "x\n", 0o644)
	f.write("private.txt", "p\n", 0o644)
	f.same("the folder as it is")
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	ctx := context.Background()
	for _, c := range []struct {
		what, path string
		readable   os.FileMode
	}{
		{"a folder", "sub", 0o755},
		{"a file", "private.txt", 0o644},
	} {
		full := filepath.Join(f.folder, c.path)
		if err := os.Chmod(full, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(full, c.readable) })
		// A file whose content the last snapshot read is not opened again; this one is new.
		f.write("a.txt", "changed while "+c.what+" cannot be read\n", 0o644)
		tree, err := checkpointSnapshot(ctx, f.repo, held, false)
		if err == nil {
			names, _ := gitOK(ctx, f.repo, "--git-dir="+f.repo, "ls-tree", "-r", "--name-only", tree)
			t.Errorf("a snapshot was kept while %s of the folder could not be read; it holds:\n%s", c.what, names)
		} else {
			t.Logf("while %s cannot be read: %v", c.what, err)
		}
		if err := os.Chmod(full, c.readable); err != nil {
			t.Fatal(err)
		}
	}
	f.same("once everything can be read again")
}

// A file is replaced by another of the same size, mode and write time (a copy that keeps
// times, a restore from an archive). The next snapshot holds the new content, as git's does:
// the engine tells the two apart by when the system last changed the file and which file
// it is.
func TestAFileReplacedByOneOfTheSameSizeAndTimeIsReadAgain(t *testing.T) {
	f := newTreeFixture(t)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	f.write("a.txt", "v1\n", 0o644)
	a := filepath.Join(f.folder, "a.txt")
	if err := os.Chtimes(a, old, old); err != nil {
		t.Fatal(err)
	}
	f.same("the first snapshot")
	next := a + ".new"
	if err := os.WriteFile(next, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(next, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, a); err != nil {
		t.Fatal(err)
	}
	f.same("after the file was replaced by one of the same size and time")
}

// blobID is the object id git gives a file of this content.
func blobID(content string) string {
	sum := sha1.Sum([]byte(fmt.Sprintf("blob %d\x00%s", len(content), content)))
	return hex.EncodeToString(sum[:])
}

// A file and a folder of the session's folder are exchanged, again and again, with links
// that lead out of it to another person's files, while snapshots are taken. No snapshot
// holds the other person's text or a file of the other folder: a link is kept as a link or
// the path is left out. (Every read is through the held root, which refuses a name that
// leaves it.)
func TestASnapshotTakesNothingThroughALinkPutWhereAFileOrAFolderWas(t *testing.T) {
	f := newTreeFixture(t)
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const theirs = "another person's text\n"
	for _, name := range []string{"secret.txt", "inner.txt"} {
		if err := os.WriteFile(filepath.Join(other, name), []byte(theirs), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.write("a.txt", "v1\n", 0o644)
	f.write("note.txt", "mine\n", 0o644)
	f.write("sub/inner.txt", "mine too\n", 0o644)
	note, sub := filepath.Join(f.folder, "note.txt"), filepath.Join(f.folder, "sub")
	noteLink, subLink := filepath.Join(f.folder, "note.link"), filepath.Join(f.folder, "sub.link")
	if err := os.Symlink(filepath.Join(other, "secret.txt"), noteLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, subLink); err != nil {
		t.Fatal(err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, note, unix.AT_FDCWD, noteLink, unix.RENAME_EXCHANGE); err != nil {
		t.Skipf("SKIPPED, not passed: RENAME_EXCHANGE is unavailable here: %v", err)
	}
	_ = unix.Renameat2(unix.AT_FDCWD, note, unix.AT_FDCWD, noteLink, unix.RENAME_EXCHANGE)
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	var halt atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; !halt.Load(); i++ {
			_ = unix.Renameat2(unix.AT_FDCWD, note, unix.AT_FDCWD, noteLink, unix.RENAME_EXCHANGE)
			if i%2 == 0 {
				_ = unix.Renameat2(unix.AT_FDCWD, sub, unix.AT_FDCWD, subLink, unix.RENAME_EXCHANGE)
			}
			time.Sleep(time.Duration(20+(i%7)*40) * time.Microsecond)
		}
	}()
	ctx := context.Background()
	trees := map[string]bool{}
	taken, failed := 0, 0
	var lastErr error
	for deadline := time.Now().Add(60 * time.Second); taken+failed < 300 && time.Now().Before(deadline); {
		// Nothing is remembered: every file is read again for every snapshot.
		tree, err := checkpointSnapshot(ctx, f.repo, held, false)
		if err != nil {
			failed, lastErr = failed+1, err
			continue
		}
		taken++
		trees[tree] = true
	}
	halt.Store(true)
	<-done
	t.Logf("snapshots taken=%d failed=%d (last error: %v), distinct trees=%d", taken, failed, lastErr, len(trees))
	if taken < 50 {
		t.Errorf("only %d snapshots were taken: too few to say that none holds the other person's text", taken)
	}
	theirID := blobID(theirs)
	for tree := range trees {
		listed, err := gitOK(ctx, f.repo, "--git-dir="+f.repo, "ls-tree", "-r", tree)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(listed, theirID) || strings.Contains(listed, "secret.txt") {
			t.Errorf("a snapshot holds the other person's text, read through a link put where a file or a folder was:\n%s", listed)
			break
		}
	}
}

// A restore (the rewind's and the fork's write) is handed the files to put back, and a
// folder they are in is then replaced by a link to another person's folder that has files
// of the same names. Nothing is written or removed where the link leads.
func TestARestoreWritesAndRemovesNothingThroughALinkPutWhereAFolderWas(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	f.write("sub/x.txt", "v1\n", 0o644)
	held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer held.close()
	first, err := checkpointSnapshot(ctx, f.repo, held, true)
	if err != nil {
		t.Fatal(err)
	}
	f.write("sub/x.txt", "v2\n", 0o644)
	f.write("sub/added.txt", "added since\n", 0o644)
	now, err := checkpointSnapshot(ctx, f.repo, held, true)
	if err != nil {
		t.Fatal(err)
	}
	files, truncated, err := checkpointDiff(ctx, f.repo, now, first)
	if err != nil || truncated || len(files) != 2 {
		t.Fatalf("the files to restore = %v, truncated %v, %v; want sub/x.txt and sub/added.txt", files, truncated, err)
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	theirs := map[string]string{"x.txt": "theirs\n", "added.txt": "theirs too\n"}
	for name, text := range theirs {
		if err := os.WriteFile(filepath.Join(other, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(f.folder, "sub")
	if err := os.Rename(sub, sub+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, sub); err != nil {
		t.Fatal(err)
	}
	err = restoreCheckpoint(ctx, filepath.Dir(f.repo), f.repo, held.root, first, files)
	t.Logf("the restore = %v", err)
	if err == nil {
		t.Error("the restore said it put the files back, and the folder they were in leads out of the session's folder")
	}
	for name, text := range theirs {
		if got, rerr := os.ReadFile(filepath.Join(other, name)); rerr != nil || string(got) != text {
			t.Errorf("%s where the link leads, after the restore = %q, %v; want it untouched", name, got, rerr)
		}
	}
	if entries, _ := os.ReadDir(other); len(entries) != len(theirs) {
		t.Errorf("the folder the link leads to holds %d entries after the restore, want its own %d", len(entries), len(theirs))
	}
}

// Files at and around the size from which the engine sends a file as it reads it, and names
// that are not UTF-8: the snapshot is still the tree `git add --all` makes.
func TestASnapshotOfLargeFilesAndOddNamesHoldsWhatGitAddAllHeld(t *testing.T) {
	f := newTreeFixture(t)
	big := strings.Repeat("0123456789abcdef", (5<<20)/16)
	f.write("big.bin", big, 0o644)
	f.write("edge.bin", big[:checkpointHoldUnder], 0o755)
	f.write("under.bin", big[:checkpointHoldUnder-1], 0o644)
	f.write("bad\xff\xfename.txt", "not UTF-8\n", 0o644)
	f.write("cr\rname", "cr\n", 0o644)
	f.write("dir\xff/in.txt", "in\n", 0o644)
	f.same("large files and names that are not UTF-8")
	f.write("big.bin", big[:100], 0o644)
	f.write("under.bin", big, 0o644)
	f.same("after two files crossed the size limit")
	f.same("unchanged")
}
