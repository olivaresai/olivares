// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secure

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// A key file is on the disk only when two flushes have run: one of the file's bytes, and one
// of the directory that names it. Without the first, a power cut can leave the name with no
// bytes behind it (ext4 commits names on its journal timer, every 5 to 30 seconds, and the
// bytes of a file nobody flushed later); without the second, the name itself can be gone.
// Either way a key the engine already sealed with is lost, and so is everything it sealed.
//
// syncFile and syncDir are those two flushes. They are variables so a test can stand in for
// the disk (SetSyncHooksForTest) and model what a power cut leaves.
var (
	syncFile = func(f *os.File) error { return f.Sync() }
	syncDir  = syncDirectory
	// linkFile publishes a new secret under its name; a variable so a test can stand in for a
	// filesystem that has no hard links.
	linkFile = os.Link
)

// syncDirectory flushes dir. Some filesystems (a CIFS share, some FUSE mounts) flush no
// directory at all and answer EINVAL or "not supported": that is all the durability they give,
// so it is not a reason to refuse the key the engine needs to start.
func syncDirectory(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("secure: open %s to flush it: %w", dir, err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, errors.ErrUnsupported) {
		return fmt.Errorf("secure: flush %s: %w", dir, err)
	}
	return nil
}

// SyncFile flushes f's bytes to the disk.
func SyncFile(f *os.File) error { return syncFile(f) }

// SyncDir flushes dir, so the names created, renamed or removed in it survive a power cut.
func SyncDir(dir string) error { return syncDir(dir) }

// syncDirsOf flushes the directory of each path once.
func syncDirsOf(paths ...string) error {
	seen := map[string]bool{}
	for _, p := range paths {
		dir := filepath.Dir(p)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if err := syncDir(dir); err != nil {
			return err
		}
	}
	return nil
}

// SetSyncHooksForTest replaces the two flushes of every durable write in this package with
// file and dir (nil keeps one), and returns what puts them back. Tests only: it is how a test
// records what reached the disk and models a power cut.
func SetSyncHooksForTest(file func(*os.File) error, dir func(string) error) (restore func()) {
	prevFile, prevDir := syncFile, syncDir
	if file != nil {
		syncFile = file
	}
	if dir != nil {
		syncDir = dir
	}
	return func() { syncFile, syncDir = prevFile, prevDir }
}

// CreateSecretFile writes b to path as a new file, mode 0600, and returns only once both the
// bytes and the name are on the disk. It never replaces anything: when path exists the answer
// is an error that errors.Is reports as fs.ErrExist, and the file there is left as it is.
//
// It is the writer of every key or identity the engine mints once and cannot mint again
// without loss. The bytes go to a staging file of a random name in the same directory, which
// is flushed and then LINKED to path; the staging name is removed and the directory flushed.
// A link publishes a whole file or nothing, and fails when path exists, so two processes that
// mint at once can never leave two keys, and a crash leaves the old state or the new one,
// never a name over empty bytes. The staging file is made in path's own directory by the
// writing process, so it carries that directory's default SELinux type, and the link keeps
// it: path ends with the label a file of that name made there would have.
func CreateSecretFile(path string, b []byte) error {
	return createFile(path, b, keyFilePerm, -1, -1)
}

// createFile is CreateSecretFile for a file of another mode, or given to uid:gid when uid >= 0.
func createFile(path string, b []byte, perm os.FileMode, uid, gid int) error {
	dir := filepath.Dir(path)
	if err := EnsureDir(dir); err != nil {
		return err
	}
	tmpName, err := stageSecret(dir, path, b, perm, uid, gid)
	if err != nil {
		return err
	}
	err = linkFile(tmpName, path)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		err = installWithoutLink(tmpName, path)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("secure: %s exists; it is not replaced: %w", path, fs.ErrExist)
		}
		return fmt.Errorf("secure: install %s: %w", path, err)
	}
	if err := os.Remove(tmpName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("secure: remove the staging name of %s: %w", path, err)
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	return assertPerm(path, perm)
}

// createOnce gives path its first content. Servers that share a data directory can start at the same
// moment: made is false when another one gave the file its content first, and the caller goes on with
// what is there, which is whole. A name that leads nowhere (a link whose target is gone) is no file
// and is replaced, as writeSecretAs does.
func createOnce(path string, b []byte, perm os.FileMode, uid, gid int) (made bool, err error) {
	err = createFile(path, b, perm, uid, gid)
	if !errors.Is(err, fs.ErrExist) {
		return err == nil, err
	}
	if fileExists(path) {
		return false, nil
	}
	err = replaceFile(path, b, perm, uid, gid)
	return err == nil, err
}

// installWithoutLink gives the flushed staging file its name on a filesystem that refuses hard
// links (exFAT, some network and shared folders), where releases up to 1.0.5 started: it takes
// the name with an exclusive create, so of two processes one still wins, and renames the
// staging file over it. The one state a crash can leave that the link cannot is the name over
// no bytes, before the rename and so before anything used the key.
func installWithoutLink(tmpName, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, keyFilePerm)
	if err != nil {
		return err
	}
	err = f.Close()
	if err == nil {
		err = os.Rename(tmpName, path)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// stageSecret writes b to a new file of a random name in dir, mode perm (owned by uid:gid when
// uid >= 0), flushed, and returns its name. path only names the secret in errors.
func stageSecret(dir, path string, b []byte, perm os.FileMode, uid, gid int) (string, error) {
	tmp, err := os.CreateTemp(dir, ".olivares-secret-*")
	if err != nil {
		return "", fmt.Errorf("secure: stage %s: %w", path, err)
	}
	tmpName := tmp.Name()
	fail := func(format string, a ...any) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf(format, a...)
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail("secure: set mode %04o while staging %s: %w", perm, path, err)
	}
	if uid >= 0 {
		if err := tmp.Chown(uid, gid); err != nil {
			return fail("secure: give %s to %d:%d while staging it: %w", path, uid, gid, err)
		}
	}
	if _, err := tmp.Write(b); err != nil {
		return fail("secure: write %s: %w", path, err)
	}
	if err := syncFile(tmp); err != nil {
		return fail("secure: flush %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("secure: close the staging file for %s: %w", path, err)
	}
	if err := assertPerm(tmpName, perm); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}
