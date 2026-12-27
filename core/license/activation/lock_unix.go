// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package activation

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/hostcmd"
)

// lockWait bounds how long a writer waits for another one: each holds the lock only while it
// reads and writes three small files.
var lockWait = 30 * time.Second

// lockActivation takes the key activation's lock in dataDir, across processes: the engine, the
// `olivares activate` and `olivares deactivate` commands (root) and the root edition switcher.
// flock belongs to the open file description, so two descriptors in one process exclude each
// other too, and the kernel drops the lock when its holder dies.
//
// The lock file is opened read-only (takeFlock), never followed, never waited on if something other
// than a regular file was planted there, and created 0644 by whichever writer comes first: the engine's
// account can open a lock file root created, and root one the engine created. Without create
// (the switcher, which never creates a file in the data directory) a missing lock file means no
// writer ever ran there, and there is nothing to exclude: unlock is a no-op.
func lockActivation(dataDir string, exclusive, create bool) (func(), error) {
	f, err := openLockFile(filepath.Join(dataDir, ActivationLockFile), create)
	if err != nil || f == nil {
		return func() {}, err
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	if f, err = takeFlock(ctx, f, how, nil); err != nil {
		return nil, err
	}
	return unlockFunc(f), nil
}

// serialize holds the request lock of dataDir (Serialize).
func serialize(ctx context.Context, dataDir string, waiting func()) (func(), error) {
	f, err := openLockFile(filepath.Join(dataDir, RequestLockFile), true)
	if err != nil {
		return nil, err
	}
	wctx, cancel := context.WithTimeout(ctx, RequestWait)
	defer cancel()
	if f, err = takeFlock(wctx, f, syscall.LOCK_EX, waiting); err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrActivationInProgress
		}
		return nil, err
	}
	return unlockFunc(f), nil
}

// takeFlock waits for the flock how on f, a lock file open read-only, and returns the descriptor
// that holds it. On a local file system that is f, so an account that may only read the file takes
// the lock too. NFS gives an exclusive flock to a descriptor open for writing only (EBADF,
// flock(2)): there the same file is opened again for writing. Without the lock nothing stays open.
func takeFlock(ctx context.Context, f *os.File, how int, waiting func()) (*os.File, error) {
	err := waitFlock(ctx, f, how, waiting)
	if how == syscall.LOCK_EX && errors.Is(err, syscall.EBADF) {
		writable, oerr := openForWriting(f)
		_ = f.Close()
		if oerr != nil {
			return nil, oerr
		}
		f, err = writable, waitFlock(ctx, writable, how, waiting)
	}
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
	}
	return f, nil
}

// openForWriting opens the lock file that f has open read-only once more, for writing.
func openForWriting(f *os.File) (*os.File, error) {
	path := f.Name()
	writable, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrPermission) {
		return nil, &lockDiagnosticError{diag: LockFailureDiagnostic(filepath.Dir(path), path, err), cause: err}
	}
	if err != nil {
		return nil, err
	}
	was, werr := f.Stat()
	is, ierr := writable.Stat()
	if werr != nil || ierr != nil || !os.SameFile(was, is) {
		_ = writable.Close()
		return nil, fmt.Errorf("%s was replaced while it was opened", path)
	}
	return writable, nil
}

// openLockFile opens the lock file at path read-only, never following it, and refuses anything
// but a regular file. With create it is created when missing and given explicit mode 0644
// regardless of process umask (so both the engine under UMask=0027 and root commands under
// hardened umasks 0027/0077 can open it); when root creates or finds a lock file, it also gives
// it the data directory's owner and group and syncs the change durably. Without create, a missing
// file returns (nil, nil).
func openLockFile(path string, create bool) (*os.File, error) {
	existed := false
	if info, err := os.Lstat(path); err == nil {
		existed = true
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file; refused without opening it", path)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("inspect %s: %w", path, err)
	} else if !create {
		return nil, nil
	}
	flags := os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if create {
		flags |= os.O_CREATE
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		if !create && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if errors.Is(err, fs.ErrPermission) {
			return nil, &lockDiagnosticError{
				diag:  LockFailureDiagnostic(filepath.Dir(path), path, err),
				cause: err,
			}
		}
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	held, err := f.Stat()
	if err != nil || !held.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	st, ok := held.Sys().(*syscall.Stat_t)
	if !ok {
		_ = f.Close()
		return nil, fmt.Errorf("inspect %s: missing stat metadata", path)
	}
	// Lock files are strictly 0-byte, single-link advisory flock sentinels. Refuse hardlinks
	// (nlink != 1) and non-empty files (such as a renamed root-owned install-manifest.json)
	// before root can ever chown or chmod the descriptor.
	if st.Nlink != 1 {
		_ = f.Close()
		return nil, fmt.Errorf("%s has %d links (want 1); refused as an activation lock file", path, st.Nlink)
	}
	if held.Size() != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not empty (%d bytes); refused as an activation lock file", path, held.Size())
	}
	if create {
		changed := !existed
		if owned, cerr := keepDirOwner(f, filepath.Dir(path), held); cerr != nil {
			_ = f.Close()
			return nil, fmt.Errorf("give lock file %s to data directory owner: %w", path, cerr)
		} else if owned {
			changed = true
		}
		if held.Mode().Perm() != 0o644 {
			if ownerAsRoot() || st.Uid == uint32(os.Geteuid()) {
				if cerr := f.Chmod(0o644); cerr != nil {
					_ = f.Close()
					return nil, fmt.Errorf("set mode 0644 on %s: %w", path, cerr)
				}
				changed = true
			}
		}
		if changed {
			_ = f.Sync()
			_ = syncDir(filepath.Dir(path))
		}
	}
	return f, nil
}

// LockFailureDiagnostic returns a human-readable diagnostic naming path, its current owner and
// mode (when stat-able), and the single command that repairs it for the data directory's account.
func LockFailureDiagnostic(dataDir, path string, cause error) string {
	dirOwner := formatAccountSpec(dataDir)
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Sprintf("cannot open %s (%v). Repair with: sudo chown %s %s && sudo chmod 0644 %s",
			path, cause, dirOwner, hostcmd.Word(path), hostcmd.Word(path))
	}
	if !info.Mode().IsRegular() {
		return fmt.Sprintf("%s is not a regular file (mode %s); remove it with: sudo rm -rf %s",
			path, info.Mode().String(), hostcmd.Word(path))
	}
	ownerDesc := "unknown owner"
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		ownerDesc = describeUIDGID(st.Uid, st.Gid)
	}
	return fmt.Sprintf("cannot open %s (owned by %s, mode %04o; %v). Repair with: sudo chown %s %s && sudo chmod 0644 %s",
		path, ownerDesc, info.Mode().Perm(), cause, dirOwner, hostcmd.Word(path), hostcmd.Word(path))
}

// CheckLockFiles inspects both activation lock files in dataDir against dataDir's owner and
// returns a diagnostic (path, owner, repair command) if either lock file is non-regular or cannot
// be opened for reading by dataDir's owner account. Returns "" when both are absent or usable.
func CheckLockFiles(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	dirInfo, err := ownerStat(dataDir)
	if err != nil {
		return ""
	}
	dirSt, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	for _, name := range []string{RequestLockFile, ActivationLockFile} {
		path := filepath.Join(dataDir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return LockFailureDiagnostic(dataDir, path, err)
		}
		if !info.Mode().IsRegular() {
			return LockFailureDiagnostic(dataDir, path, errors.New("not a regular file"))
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		if !accountCanRead(info.Mode().Perm(), st.Uid, st.Gid, dirSt.Uid, dirSt.Gid) {
			return LockFailureDiagnostic(dataDir, path, fs.ErrPermission)
		}
	}
	return ""
}

func accountCanRead(perm fs.FileMode, fileUID, fileGID, acctUID, acctGID uint32) bool {
	if acctUID == 0 {
		return true
	}
	switch {
	case fileUID == acctUID:
		return perm&0o400 != 0
	case fileGID == acctGID:
		return perm&0o040 != 0
	default:
		return perm&0o004 != 0
	}
}

func describeUIDGID(uid, gid uint32) string {
	name := ""
	if u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10)); err == nil && u.Username != "" {
		name = u.Username
	} else if uid == 0 {
		name = "root"
	}
	if name != "" {
		return fmt.Sprintf("%s (uid %d, gid %d)", name, uid, gid)
	}
	return fmt.Sprintf("uid %d, gid %d", uid, gid)
}

func formatAccountSpec(dir string) string {
	info, err := ownerStat(dir)
	if err != nil {
		return "olivares:olivares"
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "olivares:olivares"
	}
	uStr := strconv.FormatUint(uint64(st.Uid), 10)
	gStr := strconv.FormatUint(uint64(st.Gid), 10)
	if u, err := user.LookupId(uStr); err == nil && u.Username != "" {
		uStr = u.Username
	}
	if g, err := user.LookupGroupId(gStr); err == nil && g.Name != "" {
		gStr = g.Name
	}
	return uStr + ":" + gStr
}

// waitFlock takes the flock how on f, polling until ctx ends. waiting, when set, runs once, the
// first time another holder makes it wait.
func waitFlock(ctx context.Context, f *os.File, how int, waiting func()) error {
	for {
		err := flock(f, how|syscall.LOCK_NB)
		if err == nil {
			return nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if waiting != nil {
			waiting()
			waiting = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func unlockFunc(f *os.File) func() {
	return func() {
		_ = flock(f, syscall.LOCK_UN)
		_ = f.Close()
	}
}

// flockCall is flock(2). A test puts one in its place that answers as NFS does.
var flockCall = syscall.Flock

func flock(f *os.File, how int) error {
	rc, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var ferr error
	if err := rc.Control(func(fd uintptr) { ferr = flockCall(int(fd), how) }); err != nil {
		return err
	}
	return ferr
}
