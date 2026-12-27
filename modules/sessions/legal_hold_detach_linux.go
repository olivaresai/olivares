// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// errFileChangedInCopy is a linked file that a program that is still ending, or one outside
// Olivares AI, wrote or linked again while it was copied: the copy is not the file then, which
// keeps its name, and the next pass makes another.
var errFileChangedInCopy = errors.New("the file changed while it was copied")

// walkAndDetachTree walks rootPath strictly via open directory descriptors anchored on rootFD
// (never opening joined string paths), detaching every regular file with st_nlink > 1 into a
// fresh inode in place while preserving content, mode, owner, timestamps, and extended
// attributes (including POSIX ACLs and SELinux labels). Service-UID-owned directories with
// restrictive modes (such as 0000 or 0555) are temporarily made owner-accessible by descriptor
// and restored to their exact original mode and timestamps on exit. Obstacles that still cannot
// be detached are reported via onNotDetached rather than aborting the walk. The walk ends early,
// with every mode restored, when ctx does.
func walkAndDetachTree(ctx context.Context, rootPath, folderRef string, onDetached func(hardLinkDetached), onNotDetached func(NotDetachedFile)) {
	rootFD, restoreRoot, err := openDirDescriptorForDetach(-1, rootPath, true)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, fs.ErrNotExist) {
			return
		}
		onNotDetached(NotDetachedFile{
			FolderRef: folderRef,
			Path:      ".",
			Reason:    formatNotDetachedReason(err),
		})
		return
	}
	defer func() {
		if restoreRoot != nil {
			restoreRoot()
		}
		_ = unix.Close(rootFD)
	}()

	walkDetachDirFD(ctx, rootFD, rootFD, rootPath, folderRef, "", onDetached, onNotDetached)
}

// openDirDescriptorForDetach opens a directory by descriptor (from parentFD when parentFD >= 0,
// or rootPath when parentFD < 0), never following symlinks for child entries. If the directory
// is owned by the current effective UID and lacks owner rwx (0700), it temporarily adds 0700
// via an O_PATH|O_NOFOLLOW descriptor (zero symlink TOCTOU) and returns a restore callback that
// restores the original mode and timestamps.
func openDirDescriptorForDetach(parentFD int, name string, isRoot bool) (int, func(), error) {
	euid := uint32(os.Geteuid())
	var st unix.Stat_t
	var err error
	if isRoot {
		err = unix.Lstat(name, &st)
	} else {
		err = unix.Fstatat(parentFD, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	}
	if err != nil {
		return -1, nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return -1, nil, syscall.ENOTDIR
	}

	origMode := st.Mode & 0o7777
	origTimes := []unix.Timespec{st.Atim, st.Mtim}
	needRelax := st.Uid == euid && (origMode&0o700) != 0o700

	pathFD := -1
	if needRelax {
		flags := unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
		if isRoot {
			pathFD, err = unix.Open(name, flags, 0)
		} else {
			pathFD, err = unix.Openat(parentFD, name, flags, 0)
		}
		if err != nil {
			return -1, nil, err
		}
		var pst unix.Stat_t
		if ferr := unix.Fstat(pathFD, &pst); ferr != nil || pst.Mode&unix.S_IFMT != unix.S_IFDIR || pst.Uid != euid {
			_ = unix.Close(pathFD)
			if ferr != nil {
				return -1, nil, ferr
			}
			return -1, nil, syscall.EPERM
		}
		// Operating on /proc/self/fd/<pathFD> targets the exact O_PATH|O_NOFOLLOW inode.
		if cerr := unix.Chmod("/proc/self/fd/"+strconv.Itoa(pathFD), origMode|0o700); cerr != nil {
			_ = unix.Close(pathFD)
			return -1, nil, cerr
		}
	}

	openFlags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	var dirFD int
	if isRoot {
		dirFD, err = unix.Open(name, openFlags, 0)
	} else {
		dirFD, err = unix.Openat(parentFD, name, openFlags, 0)
	}
	if err != nil {
		if pathFD >= 0 {
			_ = unix.Chmod("/proc/self/fd/"+strconv.Itoa(pathFD), origMode)
			_ = unix.Close(pathFD)
		}
		return -1, nil, err
	}
	if pathFD >= 0 {
		// Verify the opened dirFD matches the exact inode we relaxed before closing pathFD.
		var dst, pst unix.Stat_t
		err1 := unix.Fstat(dirFD, &dst)
		err2 := unix.Fstat(pathFD, &pst)
		_ = unix.Close(pathFD)
		if err1 != nil || err2 != nil || dst.Dev != pst.Dev || dst.Ino != pst.Ino {
			_ = unix.Close(dirFD)
			return -1, nil, syscall.ELOOP
		}
	}

	var restore func()
	if needRelax {
		restore = func() {
			_ = unix.Fchmod(dirFD, origMode)
			if isRoot {
				_ = unix.UtimesNanoAt(unix.AT_FDCWD, name, origTimes, unix.AT_SYMLINK_NOFOLLOW)
			} else {
				_ = unix.UtimesNanoAt(parentFD, name, origTimes, unix.AT_SYMLINK_NOFOLLOW)
			}
		}
	}
	return dirFD, restore, nil
}

func walkDetachDirFD(ctx context.Context, rootFD, dirFD int, rootPath, folderRef, relDir string, onDetached func(hardLinkDetached), onNotDetached func(NotDetachedFile)) {
	// Duplicate dirFD so os.File.Readdirnames does not close the caller's descriptor.
	dupFD, err := unix.FcntlInt(uintptr(dirFD), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		onNotDetached(NotDetachedFile{
			FolderRef: folderRef,
			Path:      displayRel(relDir),
			Reason:    formatNotDetachedReason(err),
		})
		return
	}
	dirFile := os.NewFile(uintptr(dupFD), displayRel(relDir))
	names, err := dirFile.Readdirnames(-1)
	_ = dirFile.Close()
	if err != nil {
		onNotDetached(NotDetachedFile{
			FolderRef: folderRef,
			Path:      displayRel(relDir),
			Reason:    formatNotDetachedReason(err),
		})
		return
	}
	sort.Strings(names)

	var dirSt unix.Stat_t
	_ = unix.Fstat(dirFD, &dirSt)
	dirOrigTimes := []unix.Timespec{dirSt.Atim, dirSt.Mtim}
	dirMutated := false

	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		if name == "." || name == ".." || strings.HasPrefix(name, ".olivares-detach-") {
			continue
		}
		childRel := name
		if relDir != "" {
			childRel = relDir + "/" + name
		}
		var st unix.Stat_t
		if err := unix.Fstatat(dirFD, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if errors.Is(err, syscall.ENOENT) {
				continue
			}
			onNotDetached(NotDetachedFile{
				FolderRef: folderRef,
				Path:      childRel,
				Reason:    formatNotDetachedReason(err),
			})
			continue
		}
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFLNK:
			continue
		case unix.S_IFDIR:
			subFD, restoreSub, err := openDirDescriptorForDetach(dirFD, name, false)
			if err != nil {
				if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
					continue
				}
				onNotDetached(NotDetachedFile{
					FolderRef: folderRef,
					Path:      childRel,
					Reason:    formatNotDetachedReason(err),
				})
				continue
			}
			walkDetachDirFD(ctx, rootFD, subFD, rootPath, folderRef, childRel, onDetached, onNotDetached)
			if restoreSub != nil {
				restoreSub()
			}
			_ = unix.Close(subFD)
		case unix.S_IFREG:
			if st.Nlink <= 1 {
				continue
			}
			res, detached, err := detachRegularHardLinkFD(rootFD, dirFD, rootPath, childRel, name)
			if err != nil {
				onNotDetached(NotDetachedFile{
					FolderRef: folderRef,
					Path:      childRel,
					Reason:    formatNotDetachedReason(err),
				})
				continue
			}
			if detached {
				dirMutated = true
				onDetached(res)
			}
		}
	}
	if dirMutated && relDir != "" {
		// Restore directory mtime best-effort after replacing a hard-linked entry.
		_ = unix.UtimesNanoAt(rootFD, relDir, dirOrigTimes, unix.AT_SYMLINK_NOFOLLOW)
	}
}

// detachRegularHardLinkFD detaches a single regular file with st_nlink > 1 strictly through
// dirFD (already anchored inside rootFD, never resolving a joined string path) and validates
// containment under rootFD via openat2(RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS) whenever supported.
func detachRegularHardLinkFD(rootFD, dirFD int, rootPath, relSlash, base string) (hardLinkDetached, bool, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dirFD, base, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return hardLinkDetached{}, false, nil
		}
		return hardLinkDetached{}, false, fmt.Errorf("stat file: %w", err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink <= 1 {
		return hardLinkDetached{}, false, nil
	}
	if detachHardLinkTestHook != nil {
		if err := detachHardLinkTestHook(filepath.Join(rootPath, filepath.FromSlash(relSlash))); err != nil {
			return hardLinkDetached{}, false, err
		}
	}

	// Verify via openat2(RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS) from rootFD that relSlash still
	// resolves beneath rootFD without crossing any symlink (closing mid-walk directory swaps).
	if vfd, verr := unix.Openat2(rootFD, relSlash, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	}); verr == nil {
		var vst unix.Stat_t
		fErr := unix.Fstat(vfd, &vst)
		_ = unix.Close(vfd)
		if fErr != nil || vst.Dev != st.Dev || vst.Ino != st.Ino {
			return hardLinkDetached{}, false, fmt.Errorf("path changed beneath root during detach: %w", syscall.ELOOP)
		}
	} else if !errors.Is(verr, unix.ENOSYS) {
		if errors.Is(verr, syscall.ENOENT) {
			return hardLinkDetached{}, false, nil
		}
		return hardLinkDetached{}, false, fmt.Errorf("verify path beneath root: %w", verr)
	}

	// Ensure dirFD is writable if owned by euid (e.g. root itself was 0555).
	euid := uint32(os.Geteuid())
	var dirSt unix.Stat_t
	restoreDirMode := false
	var dirOrigMode uint32
	if unix.Fstat(dirFD, &dirSt) == nil && dirSt.Uid == euid && (dirSt.Mode&0o200) == 0 {
		dirOrigMode = dirSt.Mode & 0o7777
		if unix.Fchmod(dirFD, dirOrigMode|0o700) == nil {
			restoreDirMode = true
			defer func() { _ = unix.Fchmod(dirFD, dirOrigMode) }()
		}
	}

	// If the regular file itself is mode 0000 and owned by euid, temporarily grant u+r via
	// O_PATH|O_NOFOLLOW so it can be read into the fresh inode (exact orig mode is restored).
	origFileMode := st.Mode & 0o7777
	relaxedFilePathFD := -1
	if st.Uid == euid && (origFileMode&0o400) == 0 {
		if pfd, perr := unix.Openat(dirFD, base, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0); perr == nil {
			if unix.Chmod("/proc/self/fd/"+strconv.Itoa(pfd), origFileMode|0o400) == nil {
				relaxedFilePathFD = pfd
			} else {
				_ = unix.Close(pfd)
			}
		}
	}
	defer func() {
		if relaxedFilePathFD >= 0 {
			_ = unix.Chmod("/proc/self/fd/"+strconv.Itoa(relaxedFilePathFD), origFileMode)
			_ = unix.Close(relaxedFilePathFD)
		}
	}()

	srcFd, err := unix.Openat(dirFD, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("open linked file: %w", err)
	}
	srcFile := os.NewFile(uintptr(srcFd), base)
	defer srcFile.Close()

	var srcSt unix.Stat_t
	if err := unix.Fstat(srcFd, &srcSt); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("fstat linked file: %w", err)
	}
	if srcSt.Mode&unix.S_IFMT != unix.S_IFREG || srcSt.Nlink <= 1 {
		return hardLinkDetached{}, false, nil
	}

	tmpName := ".olivares-detach-" + rand.Text() + ".tmp"
	tmpFd, err := unix.Openat(dirFD, tmpName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("create replacement file: %w", err)
	}
	tmpFile := os.NewFile(uintptr(tmpFd), tmpName)
	renamed := false
	defer func() {
		if !renamed {
			_ = tmpFile.Close()
			_ = unix.Unlinkat(dirFD, tmpName, 0)
		}
	}()

	// No more than the file had: one that a program goes on growing ends the copy too.
	switch _, err := io.CopyN(tmpFile, srcFile, srcSt.Size); {
	case errors.Is(err, io.EOF):
		return hardLinkDetached{}, false, errFileChangedInCopy
	case err != nil:
		return hardLinkDetached{}, false, fmt.Errorf("copy linked file: %w", err)
	}
	if err := copyFileXattrs(srcFd, tmpFd); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("preserve extended attributes: %w", err)
	}
	var tmpSt unix.Stat_t
	if err := unix.Fstat(tmpFd, &tmpSt); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("stat replacement file: %w", err)
	}
	if tmpSt.Uid != srcSt.Uid || tmpSt.Gid != srcSt.Gid {
		if err := unix.Fchown(tmpFd, int(srcSt.Uid), int(srcSt.Gid)); err != nil {
			return hardLinkDetached{}, false, fmt.Errorf("preserve owner (%d:%d): %w", srcSt.Uid, srcSt.Gid, err)
		}
	}
	if err := unix.Fchmod(tmpFd, origFileMode); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("preserve mode (%o): %w", origFileMode, err)
	}
	if err := unix.Fsync(tmpFd); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("sync replacement file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("close replacement file: %w", err)
	}
	times := []unix.Timespec{srcSt.Atim, srcSt.Mtim}
	if err := unix.UtimesNanoAt(dirFD, tmpName, times, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("preserve timestamps: %w", err)
	}
	holdWindow("hardlink-detach", "copied")
	var nowSt unix.Stat_t
	if err := unix.Fstat(srcFd, &nowSt); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("fstat linked file: %w", err)
	}
	if nowSt.Size != srcSt.Size || nowSt.Mtim != srcSt.Mtim || nowSt.Ctim != srcSt.Ctim {
		return hardLinkDetached{}, false, errFileChangedInCopy
	}
	if err := unix.Renameat(dirFD, tmpName, dirFD, base); err != nil {
		return hardLinkDetached{}, false, fmt.Errorf("replace hard link: %w", err)
	}
	renamed = true
	if restoreDirMode {
		_ = unix.Fchmod(dirFD, dirOrigMode)
	}

	var afterSt unix.Stat_t
	_ = unix.Fstatat(dirFD, base, &afterSt, unix.AT_SYMLINK_NOFOLLOW)
	return hardLinkDetached{
		relPath:     relSlash,
		oldInode:    srcSt.Ino,
		newInode:    afterSt.Ino,
		nlinkBefore: uint64(srcSt.Nlink),
	}, true, nil
}

func displayRel(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

func copyFileXattrs(srcFd, dstFd int) error {
	size, err := unix.Flistxattr(srcFd, nil)
	if err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS) {
			return nil
		}
		return err
	}
	if size <= 0 {
		return nil
	}
	buf := make([]byte, size)
	n, err := unix.Flistxattr(srcFd, buf)
	if err != nil {
		return err
	}
	for _, raw := range bytes.Split(buf[:n], []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		name := string(raw)
		vsize, err := unix.Fgetxattr(srcFd, name, nil)
		if err != nil {
			if errors.Is(err, unix.ENODATA) {
				continue
			}
			return fmt.Errorf("read xattr %q: %w", name, err)
		}
		val := make([]byte, vsize)
		if vsize > 0 {
			vn, err := unix.Fgetxattr(srcFd, name, val)
			if err != nil {
				return fmt.Errorf("read xattr %q: %w", name, err)
			}
			val = val[:vn]
		}
		if err := unix.Fsetxattr(dstFd, name, val, 0); err != nil {
			// On SELinux hosts a newly created sibling file often already inherits the exact
			// same security.selinux label while Fsetxattr returns EPERM/EACCES to non-root.
			if strings.HasPrefix(name, "security.") {
				if existingSize, gerr := unix.Fgetxattr(dstFd, name, nil); gerr == nil && existingSize == len(val) {
					if existingSize == 0 {
						continue
					}
					existing := make([]byte, existingSize)
					if en, gerr := unix.Fgetxattr(dstFd, name, existing); gerr == nil && bytes.Equal(existing[:en], val) {
						continue
					}
				}
			}
			return fmt.Errorf("write xattr %q: %w", name, err)
		}
	}
	return nil
}
