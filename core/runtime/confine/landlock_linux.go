// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

var landlockABI = func() (int, error) {
	r, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}

func probe() State {
	abi, err := landlockABI()
	switch {
	case errors.Is(err, unix.ENOSYS):
		return State{Mode: ModeNone, Reason: "this Linux kernel has no Landlock (needs 5.13 or later)"}
	case errors.Is(err, unix.EOPNOTSUPP):
		return State{Mode: ModeNone, Reason: "Landlock is disabled at boot on this kernel (add landlock to the lsm= list)"}
	case err != nil:
		return State{Mode: ModeNone, Reason: "Landlock is not usable here: " + err.Error()}
	case abi < 1:
		return State{Mode: ModeNone, Reason: "Landlock reported no usable ABI"}
	}
	return State{Mode: ModeLandlock, ABI: capABI(abi)}
}

// access are the rights for one ABI: every right on directories the child
// writes, file-only rights for single files, and read+execute for the rest.
type access struct {
	handled, dirRW, dirNoDelete, fileRW, dirRO, fileRO uint64
}

// grantKind says how far a path is opened: read and run, change, or change
// without the rights to remove, rename or move a name.
type grantKind int

const (
	grantRead grantKind = iota
	grantWrite
	grantNoDelete
)

func accessFor(abi int) access {
	fileRW := uint64(unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_READ_FILE)
	handled := fileRW | unix.LANDLOCK_ACCESS_FS_READ_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_MAKE_SYM
	if abi >= 2 {
		handled |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		handled |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
		fileRW |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	if abi >= 5 {
		handled |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
		fileRW |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	fileRO := uint64(unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE)
	dirRW := handled &^ unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK &^ unix.LANDLOCK_ACCESS_FS_MAKE_CHAR
	return access{
		handled: handled,
		dirRW:   dirRW,
		// Removing a name needs REMOVE_FILE or REMOVE_DIR and moving one needs REFER
		// (a rename also removes the old name); creating and changing need none.
		dirNoDelete: dirRW &^ (unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REFER),
		fileRW:      fileRW,
		dirRO:       fileRO | unix.LANDLOCK_ACCESS_FS_READ_DIR,
		fileRO:      fileRO,
	}
}

// ruleset collects path rules for one Landlock domain.
type ruleset struct {
	fd         int
	access     access
	protect    []string
	rawProtect []string
	paths      []string
	// folder is the held working folder (Policy.Folder): its path is granted through it.
	folder *os.File
	// judged are the directories the caller judged (Policy.JudgedDirs), by path.
	judged map[string]ReadFile
	// guarded and pinned are what the mount layer made inside the folder and the judged
	// directories (Policy.Guarded, Policy.Pinned); found holds the ones mountsHold saw there.
	guarded, pinned []string
	found           map[string]bool
}

// grant allows path (directory or file) with the rights for its kind. A path
// that contains a protected path is not granted as a whole: its entries are,
// recursively, except the protected ones. A protected path itself is never
// granted; a path under one is granted only when the policy names it (a tool
// install, an account home). A missing path is skipped.
func (r *ruleset) grant(path string, kind grantKind) error {
	if r.folder != nil && path == r.folder.Name() {
		return r.grantFolder(kind)
	}
	if want, ok := r.judged[filepath.Clean(path)]; ok {
		return r.grantJudged(want, kind)
	}
	return r.grantNamed(path, kind)
}

// grantJudged grants a directory the caller judged, and only that directory: its path is
// opened with no link in any of its names, the object opened must be a directory with the
// device and inode the caller recorded, and the rule is added through that descriptor, so
// the directory that passed is the directory granted. A name that leads elsewhere now, a
// link or another directory put in its place refuses the launch.
func (r *ruleset) grantJudged(want ReadFile, kind grantKind) error {
	changed := fmt.Errorf("confine: %s is not the directory that was checked; the session was not started", want.Path)
	cleanWant := filepath.Clean(want.Path)
	for _, p := range r.protect {
		if cleanWant == p {
			return nil
		}
	}
	fd, err := openNoSymlinks(want.Path, unix.O_DIRECTORY)
	if err != nil {
		return changed
	}
	file := os.NewFile(uintptr(fd), want.Path)
	defer file.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || uint64(st.Dev) != want.Dev || uint64(st.Ino) != want.Ino {
		return changed
	}
	// The mount layer's work inside it is asked of this very directory, before it is granted.
	if err := r.mountsHold(fd, want.Path); err != nil {
		return err
	}
	return r.grantHeld(file, want.Path, true, kind)
}

// namedInsideProtect reports whether cleanPath (whose symlinks resolve to resolved inside prot)
// names that exact protected target without following any symlink below Protect. Either cleanPath
// already equals resolved (canonical path with no symlinks anywhere), or cleanPath lies under
// rawProt (when Protect itself or an ancestor above it is a symlink) with the identical relative
// path below rawProt as resolved has below prot.
func namedInsideProtect(cleanPath, resolved, rawProt, prot string) bool {
	if cleanPath == resolved {
		return true
	}
	if !contains(rawProt, cleanPath) {
		return false
	}
	rawRel, err1 := filepath.Rel(rawProt, cleanPath)
	realRel, err2 := filepath.Rel(prot, resolved)
	return err1 == nil && err2 == nil && rawRel == realRel
}

// grantNamed is grant for a path reached by its name. A symlink must never punch into Protect
// from outside Protect, nor redirect a path named inside Protect to a sibling protected path
// (such as <data>/run or <data>/olivares.db) or to a target outside Protect.
func (r *ruleset) grantNamed(path string, kind grantKind) error {
	cleanPath := filepath.Clean(path)
	resolved := realPath(path)
	named := true
	for i, p := range r.protect {
		if contains(p, resolved) {
			if !namedInsideProtect(cleanPath, resolved, r.rawProtect[i], p) {
				named = false
				break
			}
		} else if contains(p, cleanPath) || contains(r.rawProtect[i], cleanPath) {
			// A path named inside Protect followed a symlink out of Protect; never grant the redirect target.
			return nil
		}
	}
	before := len(r.paths)
	err := r.grantPath(resolved, kind, named)
	if err == nil && len(r.paths) > before && path != resolved {
		r.paths = append(r.paths, path)
	}
	return err
}

// grantFolder grants the held working folder, through its handle: the directory the caller
// judged, whatever its name leads to now. A protected path is never granted, and one
// inside the folder is carved out of it, as for a named folder.
func (r *ruleset) grantFolder(kind grantKind) error {
	name := r.folder.Name()
	for _, p := range r.protect {
		if name == p {
			return nil
		}
	}
	info, err := r.folder.Stat()
	if err != nil || !info.IsDir() {
		return fmt.Errorf("the held working folder %s is unavailable", name)
	}
	return r.grantHeld(r.folder, name, true, kind)
}

// grantInFolder grants path, a directory the policy keeps writable inside a no-delete folder
// (a repository's Git directory), with the full write rights. When it lies in the held
// working folder it is opened from the folder's handle, with no link in any of its names, so
// the grant is on the directory inside the folder that was judged, never on what the
// folder's name leads to now; one that is not there, or is reached through a link, is not
// granted. A path outside the held folder is granted by its name, as before.
func (r *ruleset) grantInFolder(path string) error {
	name := r.folder.Name()
	if !contains(name, path) {
		return r.grantNamed(path, grantWrite)
	}
	for _, p := range r.protect {
		if path == p || contains(p, path) {
			return nil
		}
	}
	fd, err := openNoSymlinksAt(int(r.folder.Fd()), strings.TrimPrefix(path, name+"/"), unix.O_DIRECTORY)
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return nil
		}
		return fmt.Errorf("open %s in the held working folder: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	return r.grantHeld(file, path, true, grantWrite)
}

// mountsHold checks, from dir, a directory the helper holds by what it is (the working folder
// it has entered, a judged directory it has compared) and whose path is base, that the mount
// layer's work at and below base is there: each guarded path read-only, each pinned directory
// the root of a mount of its own. The layer placed its mounts by name: when the name led
// elsewhere at that moment, the mounts lie on another directory and this one has none, so
// the program is not started.
func (r *ruleset) mountsHold(dir int, base string) error {
	check := func(path string, pinned bool) error {
		if !contains(base, path) {
			return nil
		}
		missing := fmt.Errorf("confine: %s is not read-only in the directory that was checked; the session was not started", path)
		if pinned {
			missing = fmt.Errorf("confine: %s is not pinned in the directory that was checked; the session was not started", path)
		}
		fd := dir
		if path != base {
			var err error
			if fd, err = openNoSymlinksAt(dir, strings.TrimPrefix(path, base+"/"), 0); err != nil {
				return missing
			}
			defer unix.Close(fd)
		}
		if pinned {
			if root, err := mountRoot(fd); err != nil || !root {
				return missing
			}
		} else {
			var mount unix.Statfs_t
			if err := unix.Fstatfs(fd, &mount); err != nil || uint64(mount.Flags)&unix.ST_RDONLY == 0 {
				return missing
			}
		}
		r.found[path] = true
		return nil
	}
	for _, path := range r.guarded {
		if err := check(path, false); err != nil {
			return err
		}
	}
	for _, path := range r.pinned {
		if err := check(path, true); err != nil {
			return err
		}
	}
	return nil
}

// mountRoot reports whether fd is the root of a mount.
func mountRoot(fd int) (bool, error) {
	var stx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, 0, &stx); err != nil {
		return false, err
	}
	if stx.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT == 0 {
		return false, errors.New("this kernel does not say which directories are mount roots")
	}
	return stx.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0, nil
}

// mountsHeld is asked last: every path the mount layer recorded was found in a directory
// the helper held. One that lies in a directory the policy does not grant was never asked.
func (r *ruleset) mountsHeld() error {
	for _, path := range slices.Concat(r.guarded, r.pinned) {
		if !r.found[path] {
			return fmt.Errorf("confine: %s is in no directory that was checked; the session was not started", path)
		}
	}
	return nil
}

// enterFolder makes the held working folder the program's working directory. The handle was
// opened by the engine, in the engine's mount namespace, and this process may run in one of
// its own (the mount layer): a working directory entered through the handle would lie outside
// that namespace, where the program cannot read its own path and the layer's read-only mounts
// do not cover what it names from there. So the folder is opened again by its name here, with
// no link in any of its names, and entered only when that is the very directory held.
func enterFolder(folder *os.File) error {
	moved := errors.New("confine: the working folder moved since it was checked; the session was not started")
	fd, err := openNoSymlinks(folder.Name(), unix.O_DIRECTORY)
	if err != nil {
		return moved
	}
	defer unix.Close(fd)
	var held, here unix.Stat_t
	if err := unix.Fstat(int(folder.Fd()), &held); err != nil {
		return fmt.Errorf("enter the working folder: %w", err)
	}
	if err := unix.Fstat(fd, &here); err != nil {
		return fmt.Errorf("enter the working folder: %w", err)
	}
	if held.Dev != here.Dev || held.Ino != here.Ino {
		return moved
	}
	if err := unix.Fchdir(fd); err != nil {
		return fmt.Errorf("enter the working folder: %w", err)
	}
	return nil
}

// grantReadFile grants one file read-only, and only the file the caller checked: the path is opened with no
// link in any of its names, the held object must be a regular file with a single link and the device and
// inode the caller recorded, and the rule is added through that descriptor, so the object that passed is the
// object granted. A missing path, a link, a folder, a second name for another file or another file put in its
// place refuses the launch; the caller judged the file where it really is, and that name now leads to it
// without a link.
func (r *ruleset) grantReadFile(want ReadFile) error {
	path := want.Path
	fd, err := openNoSymlinks(path, 0)
	if err != nil {
		return fmt.Errorf("open read-only file %s without symlinks: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("stat read-only file %s: %w", path, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return fmt.Errorf("read-only file %s is not a regular file of its own", path)
	}
	if uint64(st.Dev) != want.Dev || uint64(st.Ino) != want.Ino {
		return fmt.Errorf("read-only file %s is not the file that was checked", path)
	}
	return r.addRuleHandle(fd, path, r.access.fileRO)
}

// ReadFileOf is the file at path as info, its os.Lstat, describes it: the identity the helper requires
// when it grants it. An info with no identity names no file the helper grants.
func ReadFileOf(path string, info fs.FileInfo) ReadFile {
	file := ReadFile{Path: path}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		file.Dev, file.Ino = uint64(st.Dev), uint64(st.Ino)
	}
	return file
}

func (r *ruleset) grantPath(resolved string, kind grantKind, named bool) error {
	fd, err := openNoSymlinks(resolved, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return nil
		}
		if errors.Is(err, unix.ELOOP) {
			// Check only for an absent or unreachable target (a link into a folder only root may search, such as
			// /etc/grub2-efi.cfg into /boot/efi); never grant a reopened path. A loop still refuses the launch.
			if _, statErr := os.Stat(resolved); errors.Is(statErr, os.ErrNotExist) || errors.Is(statErr, os.ErrPermission) {
				return nil
			}
		}
		return fmt.Errorf("open confined path %s without symlinks: %w", resolved, err)
	}
	file := os.NewFile(uintptr(fd), resolved)
	defer file.Close()
	for _, p := range r.protect {
		// An entry found while carving (not named by the policy) that resolves
		// into a protected path, e.g. a symlink planted in a granted folder, is
		// skipped; so is the protected path itself, whoever names it.
		if resolved == p || (!named && contains(p, resolved)) {
			return nil
		}
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() && !named && !info.Mode().IsRegular() {
		return nil // sockets, FIFOs and devices found while carving are not granted
	}
	return r.grantHeld(file, resolved, info.IsDir(), kind)
}

// grantHeld grants the held object at real, or, for a directory that contains a
// protected path, each of its entries.
func (r *ruleset) grantHeld(file *os.File, resolved string, dir bool, kind grantKind) error {
	if dir {
		for _, p := range r.protect {
			if contains(resolved, p) {
				return r.grantEntries(file, resolved, kind)
			}
		}
	}
	mask := r.access.dirRO
	switch {
	case dir && kind == grantWrite:
		mask = r.access.dirRW
	case dir && kind == grantNoDelete:
		mask = r.access.dirNoDelete
	case !dir && kind != grantRead:
		mask = r.access.fileRW
	case !dir:
		mask = r.access.fileRO
	}
	return r.addRuleHandle(int(file.Fd()), resolved, mask)
}

// grantEntries grants the entries of the held directory dir, except the protected
// ones. An entry's kind comes from the listing (d_type) and the entry is opened
// relative to the held directory, so a carved directory or regular file is never
// stat'ed: the engine needs no attribute access to types it does not otherwise use
// (an SELinux appliance labels /etc's entries with a dozen of them). A symlink is
// resolved and checked by grantPath, as a named path is; sockets, FIFOs and devices
// are not granted.
func (r *ruleset) grantEntries(held *os.File, dir string, kind grantKind) error {
	fd, err := unix.Openat(int(held.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("list confined folder %s: %w", dir, err)
	}
	list := os.NewFile(uintptr(fd), dir)
	entries, err := list.ReadDir(-1)
	_ = list.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		switch typ := e.Type(); {
		case typ&os.ModeSymlink != 0:
			err = r.grantPath(realPath(path), kind, false)
		case typ.IsDir() || typ.IsRegular():
			err = r.grantEntry(held, e.Name(), path, typ.IsDir(), kind)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// grantEntry opens the listed name relative to the held directory without
// following a symlink. A directory is opened O_DIRECTORY, so a name swapped for a
// link or a file since the listing is refused; a regular file swapped for a link
// yields the link's own inode, whose rule grants nothing, because Landlock checks
// the hierarchy of the file a path resolves to.
func (r *ruleset) grantEntry(held *os.File, name, path string, dir bool, kind grantKind) error {
	for _, p := range r.protect {
		if path == p || contains(p, path) {
			return nil
		}
	}
	flags := unix.O_PATH | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if dir {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(held.Fd()), name, flags, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil // removed since the listing
	}
	if err != nil {
		return fmt.Errorf("open confined path %s without symlinks: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	return r.grantHeld(file, path, dir, kind)
}

func (r *ruleset) addRule(path string, mask uint64) error {
	fd, err := unix.Open(realPath(path), unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EACCES) {
			return nil
		}
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer unix.Close(fd)
	return r.addRuleHandle(fd, path, mask)
}

func (r *ruleset) addRuleHandle(fd int, path string, mask uint64) error {
	attr := unix.LandlockPathBeneathAttr{Allowed_access: mask & r.access.handled, Parent_fd: int32(fd)}
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(r.fd), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&attr)), 0, 0, 0)
	if errno != 0 {
		return fmt.Errorf("allow %s: %w", path, errno)
	}
	r.paths = append(r.paths, path)
	return nil
}

// restrictAndExec builds the domain for p, enters it and execs argv. Landlock,
// no_new_privs and capabilities apply to the calling thread, so the thread that
// restricts itself is the one that calls execve.
// Helper re-exec only. In the engine process a locked goroutine that exits would
// fire the parent-death signal of the short-lived children the engine starts (git;
// modules/sessions/procrunner_pdeathsig_linux.go). A session's guard ends its tree instead.
func restrictAndExec(p Policy, program string, argv []string) error {
	runtime.LockOSThread()
	if err := nameExecDomain(p.ExecDomain); err != nil {
		return err
	}
	execEnv := os.Environ()
	refuseLauncherMismatch := p.RefuseLauncherMismatch || SELinuxEnforcingConfined()
	state := probe()
	if err := p.validateHeldMounted(state); err != nil {
		return err
	}
	if state.Mode != ModeLandlock {
		return errors.New(state.Reason)
	}
	acc := accessFor(state.ABI)
	attr := unix.LandlockRulesetAttr{Handled_access_fs: acc.handled}
	if state.ABI >= 6 {
		// The child may not signal or reach abstract sockets of processes
		// outside its own domain (the engine).
		attr.Scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
	}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("create the Landlock ruleset: %w", errno)
	}
	r := &ruleset{fd: int(fd), access: acc, folder: p.Folder, judged: map[string]ReadFile{}, guarded: p.Guarded, pinned: p.Pinned, found: map[string]bool{}}
	for _, dir := range p.JudgedDirs {
		r.judged[filepath.Clean(dir.Path)] = dir
	}
	for _, path := range p.Protect {
		r.rawProtect = append(r.rawProtect, filepath.Clean(path))
		r.protect = append(r.protect, realPath(path))
	}
	for _, file := range p.SealedFiles {
		for _, protected := range r.protect {
			if contains(file.Name(), protected) || contains(protected, file.Name()) {
				_ = file.Close()
				return errors.New("confine: a validated read-only directory overlaps a protected engine folder")
			}
		}
		err := r.addRuleHandle(int(file.Fd()), file.Name(), acc.dirRO)
		// ExtraFiles survive the first exec. Close before the tool's exec so it
		// inherits the Landlock grant, never an unrestricted directory handle.
		_ = file.Close()
		if err != nil {
			return err
		}
	}
	for _, path := range p.ReadWrite {
		if err := r.grant(path, grantWrite); err != nil {
			return err
		}
	}
	if err := r.grantOwnTemp(p.OwnTemp, p.OwnTempSource); err != nil {
		return err
	}
	for _, path := range p.NoDelete {
		if err := r.grant(path, grantNoDelete); err != nil {
			return err
		}
	}
	for _, path := range p.KeepWritable {
		grant := func() error { return r.grant(path, grantWrite) }
		if p.Folder != nil {
			grant = func() error { return r.grantInFolder(path) }
		}
		if err := grant(); err != nil {
			return err
		}
	}
	readOnly := append(append([]string{}, p.ReadOnly...), p.Sealed...)
	for _, path := range readOnly {
		if err := r.grant(path, grantRead); err != nil {
			return err
		}
	}
	for _, file := range p.ReadFiles {
		if err := r.grantReadFile(file); err != nil {
			return err
		}
	}
	for _, device := range p.Devices {
		mask := uint64(unix.LANDLOCK_ACCESS_FS_READ_FILE)
		if device.Write {
			mask |= unix.LANDLOCK_ACCESS_FS_WRITE_FILE | (acc.fileRW & unix.LANDLOCK_ACCESS_FS_TRUNCATE)
		}
		if device.Execute {
			mask |= unix.LANDLOCK_ACCESS_FS_EXECUTE
		}
		if device.IOCTL {
			mask |= acc.fileRW & unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
		}
		if err := r.addRule(device.Path, mask); err != nil {
			return err
		}
	}
	if p.Limits != nil {
		if err := applyLimits(*p.Limits); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no_new_privs: %w", err)
	}
	if err := DropCapabilities(false); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		// Check DAC after dropping capabilities, before Landlock can mask the
		// cause. The kernel honors supplementary groups and directory ACLs.
		for _, path := range append([]string{program}, r.paths...) {
			info, err := os.Stat(path)
			if err == nil && info.IsDir() {
				err = unix.Faccessat(unix.AT_FDCWD, path, unix.X_OK, unix.AT_EACCESS)
			}
			if errors.Is(err, unix.EACCES) {
				return fmt.Errorf("confine: path %q cannot be traversed without DAC override; use a root-owned data directory (the default or /var/lib/olivares) and ensure granted paths are searchable by the child", path)
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("check confined path %q after dropping capabilities: %w", path, err)
			}
		}
	}
	if p.Folder != nil {
		// The program starts in the folder that was judged, not where its name leads now. The
		// handle is closed before the tool's exec, as the sealed handles are.
		err := enterFolder(p.Folder)
		if err == nil {
			var here int
			if here, err = unix.Open(".", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0); err == nil {
				err = r.mountsHold(here, p.Folder.Name())
				_ = unix.Close(here)
			}
		}
		_ = p.Folder.Close()
		if err != nil {
			return err
		}
	}
	if err := r.mountsHeld(); err != nil {
		return err
	}
	if err := CloseExtraFDsOnExec(p.handed()...); err != nil {
		return fmt.Errorf("mark extra descriptors close-on-exec: %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return fmt.Errorf("enter the Landlock domain: %w", errno)
	}
	_ = unix.Close(int(fd))
	if p.Offline {
		if err := denyNetwork(p.changesNothing()); err != nil {
			return fmt.Errorf("offline confinement: %w", err)
		}
	} else if p.NoUnixSockets {
		if err := denyUnixSockets(); err != nil {
			return fmt.Errorf("unix socket filter: %w", err)
		}
	}
	resolved := ManagedLauncherResult{Program: program, Argv: argv, Env: execEnv, ExecFD: -1}
	if p.ExecDomain == "" && p.ManagedToolsRoot != "" {
		var err error
		resolved, err = ResolveManagedLauncher(program, argv, execEnv, ManagedLauncherOptions{
			ManagedToolsRoot: p.ManagedToolsRoot,
			RefuseOnMismatch: refuseLauncherMismatch,
		})
		if err != nil {
			return err
		}
		defer resolved.Close()
	}
	if p.Ready != nil {
		unix.CloseOnExec(int(p.Ready.Fd()))
		if _, err := p.Ready.WriteString("ready\n"); err != nil {
			return fmt.Errorf("signal confined launch: %w", err)
		}
	}
	if err := CloseExtraFDsOnExec(p.handed()...); err != nil {
		return fmt.Errorf("mark extra descriptors close-on-exec before exec: %w", err)
	}
	err := ExecResolved(resolved)
	return fmt.Errorf("execute %s in the confined domain: %w", resolved.Program, err)
}

// DropCapabilities clears the calling thread's permitted, effective, inheritable
// and ambient capabilities, and empties its bounding set when it holds
// CAP_SETPCAP (a root engine, or the network helper in its user namespace).
// Without CAP_SETPCAP the bounding set cannot change: requireBoundingSet then
// refuses, otherwise no_new_privs keeps any later exec from regaining the
// cleared sets. The caller execs from this locked thread.
// Helper re-exec only. In the engine process a locked goroutine that exits would
// fire the parent-death signal of the short-lived children the engine starts (git;
// modules/sessions/procrunner_pdeathsig_linux.go). A session's guard ends its tree instead.
func DropCapabilities(requireBoundingSet bool) error {
	runtime.LockOSThread()
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	data := [2]unix.CapUserData{}
	if err := unix.Capget(&header, &data[0]); err != nil {
		return fmt.Errorf("read capabilities: %w", err)
	}
	switch {
	case data[0].Effective&(1<<unix.CAP_SETPCAP) != 0:
		// The kernel, not this build, knows its last capability: EINVAL ends the set.
		for capability := 0; ; capability++ {
			err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(capability), 0, 0, 0)
			if errors.Is(err, unix.EINVAL) && capability > 0 {
				break
			}
			if err != nil {
				return fmt.Errorf("drop bounding capability %d: %w", capability, err)
			}
		}
	case requireBoundingSet:
		return errors.New("empty the capability bounding set: CAP_SETPCAP is not held")
	}
	data = [2]unix.CapUserData{}
	if err := unix.Capset(&header, &data[0]); err != nil {
		return fmt.Errorf("clear capabilities: %w", err)
	}
	return nil
}

func openDirectory(path string) (*os.File, error) {
	fd, err := openNoSymlinks(path, unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// openNoSymlinks opens path O_PATH with flags and refuses a symlink in any of its names with ELOOP, as openat2's
// RESOLVE_NO_SYMLINKS does. systemd's RestrictSUIDSGID= (the engine's unit sets it) answers openat2 with ENOSYS so
// that programs use openat, whose flags it can filter (src/shared/seccomp-util.c, seccomp_restrict_sxid). Then the
// path is walked one name at a time from held descriptors, each name opened O_NOFOLLOW and checked before the next.
func openNoSymlinks(path string, flags int) (int, error) {
	return openNoSymlinksAt(unix.AT_FDCWD, path, flags)
}

// openNoSymlinksAt is openNoSymlinks for a path named from the directory dir holds (AT_FDCWD:
// the working directory). An absolute path ignores dir.
func openNoSymlinksAt(dir int, path string, flags int) (int, error) {
	fd, err := unix.Openat2(dir, path, &unix.OpenHow{
		Flags: uint64(unix.O_PATH | unix.O_CLOEXEC | flags), Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if !errors.Is(err, unix.ENOSYS) {
		return fd, err
	}
	if path == "" {
		return -1, unix.ENOENT
	}
	start := "."
	if filepath.IsAbs(path) {
		start = "/"
	}
	fd, err = unix.Openat(dir, start, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	names := strings.FieldsFunc(path, func(r rune) bool { return r == '/' })
	for i, name := range names {
		next, err := unix.Openat(fd, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		_ = unix.Close(fd)
		if err != nil {
			return -1, err
		}
		var st unix.Stat_t
		if err := unix.Fstat(next, &st); err != nil {
			_ = unix.Close(next)
			return -1, err
		}
		switch kind := st.Mode & unix.S_IFMT; {
		case kind == unix.S_IFLNK:
			_ = unix.Close(next)
			return -1, unix.ELOOP
		case kind != unix.S_IFDIR && (i < len(names)-1 || flags&unix.O_DIRECTORY != 0):
			_ = unix.Close(next)
			return -1, unix.ENOTDIR
		}
		fd = next
	}
	return fd, nil
}

// Read the kernel's label of this already-held object, never reopen the stored
// pathname. A moved directory could otherwise acquire write rights from a new
// ancestor: Landlock grants add up. A changed location refuses the launch.
func directoryHandleUnchanged(file *os.File) error {
	current, err := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(file.Fd()), 10))
	if err != nil || current != file.Name() {
		return errors.New("confine: a validated read-only directory moved; the session was not started")
	}
	return nil
}

// grantOwnTemp grants the child each directory of paths that is, in this mount namespace, the root
// of a tmpfs named source with nothing mounted under it: a /tmp or /var/tmp of its own, which its
// process init mounted (PrivateTemp.Own). The directory is held first and checked through that
// descriptor, so the directory checked is the directory granted. One that is anything else (the
// server's /tmp of a child the host gives no private view of processes) is not granted. Nothing of
// the server's lies in such a tmpfs, so no protected path is carved out of it.
func (r *ruleset) grantOwnTemp(paths []string, source string) error {
	if len(paths) == 0 {
		return nil
	}
	if !validOwnTempSource(source) {
		return fmt.Errorf("confine: own temporary directories named %q: not a name of a launch's own", source)
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("confine: own temporary directory %q: not an absolute, clean path", path)
		}
		fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			continue
		}
		if err != nil {
			return fmt.Errorf("hold %s: %w", path, err)
		}
		own, err := ownTempMounted(fd, path, source)
		if err == nil && own {
			err = r.addRuleHandle(fd, path, r.access.dirRW)
		}
		_ = unix.Close(fd)
		if err != nil {
			return fmt.Errorf("confine: own temporary directory %s: %w", path, err)
		}
	}
	return nil
}
