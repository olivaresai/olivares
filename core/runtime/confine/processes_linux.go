// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

// PrivateProcesses asks for cmd, a confinement helper command, to start in a PID namespace of
// its own, inside the user and mount namespace WrapMounts gives (it adds them when cmd has
// none, so the first process holds the capability to make the namespace). The first process
// of the namespace must call MountPrivateProc before it starts anything and reap what it
// starts. A caller that puts a supervisor in front of the program can give the namespace to
// a process that supervisor starts instead (the session guard does): HasPrivateProcesses is
// the request. On a host that cannot do it cmd is left unchanged and the error wraps
// ErrProcessViewUnavailable; any other error is the caller's fault.
func PrivateProcesses(cmd *exec.Cmd) error {
	if len(cmd.Args) < 2 || cmd.Args[1] != HelperArg {
		return errors.New("confine: a private view of processes applies to the confinement helper command")
	}
	if err := probeProcessView(); err != nil {
		return fmt.Errorf("%w: %v", ErrProcessViewUnavailable, err)
	}
	enterMountNamespace(cmd)
	cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWPID
	return nil
}

// ProcessViewUnavailable is why this host cannot give a child a private view of processes,
// or nil when it can: the check `olivares doctor` runs. It wraps ErrProcessViewUnavailable.
func ProcessViewUnavailable() error {
	if err := probeProcessView(); err != nil {
		return fmt.Errorf("%w: %v", ErrProcessViewUnavailable, err)
	}
	return nil
}

// HasPrivateProcesses reports whether cmd starts in a PID namespace of its own.
func HasPrivateProcesses(cmd *exec.Cmd) bool {
	return cmd != nil && cmd.SysProcAttr != nil && cmd.SysProcAttr.Cloneflags&syscall.CLONE_NEWPID != 0
}

// MountPrivateProc is the first step of the first process of a private view of processes:
// it keeps its mounts from reaching the parent's namespace and mounts on /proc a /proc of
// its own PID namespace. It refuses unless the caller is that namespace's first process and
// the new /proc shows it as such, so a caller that goes on never reads the host's processes
// as its own. It then gives the namespace a /dev/shm and a /dev/pts of its own (mountPrivateShm,
// mountPrivatePts).
func MountPrivateProc() error {
	if os.Getpid() != 1 {
		return errors.New("not the first process of a PID namespace")
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make the mount namespace private: %w", err)
	}
	if err := unix.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		return fmt.Errorf("mount a /proc of the namespace: %w", err)
	}
	if self, err := os.Readlink("/proc/self"); err != nil || self != "1" {
		return fmt.Errorf("the new /proc does not show this namespace (self is %q: %v)", self, err)
	}
	if err := mountPrivateShm(); err != nil {
		return err
	}
	return mountPrivatePts()
}

// sharedMemoryDir is where POSIX shared memory lives: files of the engine's user that every
// child of that user can open, whatever a file's mode says.
const sharedMemoryDir = "/dev/shm"

// KeepsHostSharedMemory reports whether a child of this program that works in dir, with the
// temporary directory tmp, keeps the host's /dev/shm in a private view of processes: this
// program, dir or tmp is itself inside /dev/shm (an engine run from there, as a test whose
// temporary directory is there), where a /dev/shm of the child's own would hide it. The
// process init asks it before it mounts, and the launch asks it to say so in the child's
// confinement reason.
func KeepsHostSharedMemory(dir, tmp string) bool {
	shm, err := filepath.EvalSymlinks(sharedMemoryDir)
	if err != nil {
		return false
	}
	self, _ := os.Executable()
	for _, used := range []string{self, dir, tmp} {
		if resolved, err := filepath.EvalSymlinks(used); err == nil {
			used = resolved
		}
		if used == shm || strings.HasPrefix(used, shm+"/") {
			return true
		}
	}
	return false
}

// mountPrivateShm mounts an empty tmpfs over the host's /dev/shm, with the host's size and
// its noexec, so a file one child leaves there is not in another's view. A host without the
// directory has nothing shared there. A child that would lose its own files under the new
// mount keeps the host's (KeepsHostSharedMemory).
func mountPrivateShm() error {
	shm, err := filepath.EvalSymlinks(sharedMemoryDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("resolve %s: %w", sharedMemoryDir, err)
	}
	if info, err := os.Stat(shm); err != nil || !info.IsDir() {
		return nil
	}
	var host unix.Statfs_t
	if err := unix.Statfs(shm, &host); err != nil {
		return fmt.Errorf("read the host's %s: %w", sharedMemoryDir, err)
	}
	if dir, _ := os.Getwd(); KeepsHostSharedMemory(dir, os.Getenv("TMPDIR")) {
		return nil
	}
	flags := uintptr(unix.MS_NOSUID | unix.MS_NODEV)
	if host.Flags&unix.ST_NOEXEC != 0 {
		flags |= unix.MS_NOEXEC
	}
	options := "mode=1777"
	if size := host.Blocks * uint64(host.Bsize); size > 0 {
		options += ",size=" + strconv.FormatUint(size, 10)
	}
	if err := unix.Mount("tmpfs", shm, "tmpfs", flags, options); err != nil {
		return fmt.Errorf("mount a %s of the namespace: %w", sharedMemoryDir, err)
	}
	return nil
}

// mountOwnTemp mounts the launch's own tmpfs at target, with its label at the root where it has
// one (ownTempLabelOption). A policy that refuses that label (EACCES), or that does not know it
// (EINVAL), leaves the tmpfs with its kind's default label: it is mounted again without it.
func mountOwnTemp(o *OwnTemp, target, options string) error {
	if label := ownTempLabelOption(o.Label); label != "" {
		err := unix.Mount(o.Source, target, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, options+","+label)
		if err == nil || (!errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EPERM)) {
			return err
		}
	}
	return unix.Mount(o.Source, target, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, options)
}

// ownTempLabelOption is the rootcontext= option for an SELinux context, quoted (a context's
// categories hold commas), or empty for no label or one it cannot pass in a mount's options.
func ownTempLabelOption(label string) string {
	label = strings.TrimRight(label, "\x00")
	if label == "" || strings.ContainsAny(label, "\"\\\n") || strings.Count(label, ":") < 3 {
		return ""
	}
	return `rootcontext="` + label + `"`
}

// MountPrivateTemp gives the first process of a private view of processes, after
// MountPrivateProc, the temporary directories of t (PrivateTemp): every path of t.Keep is held
// first, by a descriptor that names no link; then each directory of t.Cover becomes an empty tmpfs
// in its mount namespace, and each held path under it is bound back at its own path, on a mount
// point made in that tmpfs. A kept path that is gone, or that is a link, is left out: the launch
// names the target of a link it hands the child as well. Each directory of t.Cover that t.Own names
// is instead a tmpfs of the child's own (OwnTemp), writable, named t.Own.Source in the mount table and
// held to its size and number of files; none of the kept paths may lie under it. Nothing of the
// host's namespace changes. Last, the working directory is entered again by its name, through the
// new mounts (reanchorWorkingDirectory).
func MountPrivateTemp(t PrivateTemp) error {
	type held struct {
		path string
		fd   int
		dir  bool
	}
	var keep []held
	defer func() {
		for _, h := range keep {
			_ = unix.Close(h.fd)
		}
	}()
	cwd, err := unix.Getwd()
	if err != nil {
		return fmt.Errorf("read the working directory: %w", err)
	}
	wd, err := unix.Open(".", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("hold the working directory %s: %w", cwd, err)
	}
	defer unix.Close(wd)
	for _, path := range t.Keep {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return fmt.Errorf("keep %q: not an absolute, clean path", path)
		}
		fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return fmt.Errorf("hold %s: %w", path, err)
		}
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			_ = unix.Close(fd)
			return fmt.Errorf("hold %s: %w", path, err)
		}
		if st.Mode&unix.S_IFMT == unix.S_IFLNK {
			_ = unix.Close(fd)
			continue
		}
		keep = append(keep, held{path: path, fd: fd, dir: st.Mode&unix.S_IFMT == unix.S_IFDIR})
	}
	shown := -1
	if t.Tmp != "" {
		if !filepath.IsAbs(t.Tmp) || filepath.Clean(t.Tmp) != t.Tmp {
			return fmt.Errorf("tmp %q: not an absolute, clean path", t.Tmp)
		}
		fd, err := unix.Open(t.Tmp, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return fmt.Errorf("hold %s: %w", t.Tmp, err)
		}
		defer unix.Close(fd)
		shown = fd
	}
	var own []string
	ownOptions := ""
	if t.Own != nil {
		if !validOwnTempSource(t.Own.Source) || t.Own.Size == 0 || t.Own.Inodes == 0 {
			return fmt.Errorf("own temporary directories %+v: a source of its own, a size and a number of files are needed", *t.Own)
		}
		own = t.Own.At
		ownOptions = fmt.Sprintf("mode=1777,size=%d,nr_inodes=%d", t.Own.Size, t.Own.Inodes)
	}
	for _, dir := range t.Cover {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
			return fmt.Errorf("cover %q: not an absolute, clean directory below the root", dir)
		}
		node, err := unix.Open(dir, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) {
			continue // nothing there to share
		}
		if err != nil {
			return fmt.Errorf("hold %s: %w", dir, err)
		}
		if slices.Contains(own, dir) {
			if slices.ContainsFunc(keep, func(h held) bool { return strings.HasPrefix(h.path, dir+"/") }) {
				_ = unix.Close(node)
				return fmt.Errorf("a %s of the child's own would hide a kept path under it", dir)
			}
			// Programs run from it as from the host's /tmp (an installer it downloads); nothing in it
			// is set-user-ID or a device.
			err = mountOwnTemp(t.Own, fmt.Sprintf("/proc/self/fd/%d", node), ownOptions)
			_ = unix.Close(node)
			if err != nil {
				return fmt.Errorf("mount a %s of the child's own: %w", dir, err)
			}
			continue
		}
		if dir == "/tmp" && shown >= 0 {
			if slices.ContainsFunc(keep, func(h held) bool { return strings.HasPrefix(h.path, "/tmp/") }) {
				_ = unix.Close(node)
				return fmt.Errorf("%s would hide a kept path under /tmp", t.Tmp)
			}
			err = unix.Mount(fmt.Sprintf("/proc/self/fd/%d", shown), fmt.Sprintf("/proc/self/fd/%d", node), "", unix.MS_BIND|unix.MS_REC, "")
			_ = unix.Close(node)
			if err != nil {
				return fmt.Errorf("bind %s at /tmp: %w", t.Tmp, err)
			}
			continue
		}
		// Nothing runs from the tmpfs itself: what is bound back keeps its own mount's flags.
		err = unix.Mount("tmpfs", fmt.Sprintf("/proc/self/fd/%d", node), "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "mode=0755,size=64k")
		_ = unix.Close(node)
		if err != nil {
			return fmt.Errorf("mount a %s of the namespace: %w", dir, err)
		}
		var bound []string
		for _, h := range keep {
			if !strings.HasPrefix(h.path, dir+"/") || slices.ContainsFunc(bound, func(b string) bool { return strings.HasPrefix(h.path, b+"/") }) {
				continue // not under this directory, or under a path already bound back with all it holds
			}
			if err := bindBack(h.fd, h.path, h.dir, dir); err != nil {
				return err
			}
			bound = append(bound, h.path)
		}
	}
	return reanchorWorkingDirectory(wd, cwd)
}

// reanchorWorkingDirectory enters again, by its name cwd, the working directory held by wd, which was
// entered before the cover. A working directory keeps the mount it was entered on, so one below a
// covered directory would still lead into the host's: its .. into a directory between it and the
// cover, and from there to another session's socket beside it. Entered by its name it is the bound
// back directory, in the new mounts. The name must lead, with no link, to the very directory held;
// otherwise the child is not started.
func reanchorWorkingDirectory(wd int, cwd string) error {
	fd, err := openNoSymlinks(cwd, unix.O_DIRECTORY)
	if err != nil {
		return fmt.Errorf("the working directory %s is not in the private view: %w", cwd, err)
	}
	defer unix.Close(fd)
	var held, here unix.Stat_t
	if err := unix.Fstat(wd, &held); err != nil {
		return fmt.Errorf("hold the working directory %s: %w", cwd, err)
	}
	if err := unix.Fstat(fd, &here); err != nil {
		return fmt.Errorf("enter the working directory %s: %w", cwd, err)
	}
	if held.Dev != here.Dev || held.Ino != here.Ino {
		return fmt.Errorf("the working directory %s is another directory in the private view", cwd)
	}
	if err := unix.Fchdir(fd); err != nil {
		return fmt.Errorf("enter the working directory %s: %w", cwd, err)
	}
	return nil
}

// bindBack binds the node held by fd back at path, which lies under dir, a directory just covered
// by a tmpfs: the directories between them are made in that tmpfs, and so is the mount point, a
// directory for a directory and an empty file for anything else (a file, a socket). Each is made
// by name, without following a link: nothing but this process has written that tmpfs.
func bindBack(fd int, path string, dir bool, under string) error {
	parent := under
	for _, name := range strings.Split(strings.TrimPrefix(filepath.Dir(path), under), "/") {
		if name == "" {
			continue
		}
		parent += "/" + name
		if err := unix.Mkdir(parent, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
			return fmt.Errorf("make the way to %s: %w", path, err)
		}
	}
	var err error
	if dir {
		err = unix.Mkdir(path, 0o755)
	} else {
		err = unix.Mknod(path, unix.S_IFREG|0o600, 0)
	}
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("make the mount point of %s: %w", path, err)
	}
	if err := unix.Mount(fmt.Sprintf("/proc/self/fd/%d", fd), path, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return fmt.Errorf("bind %s back: %w", path, err)
	}
	return nil
}

// probeProcessView reports whether this host gives a child a private view of processes. It
// runs the helper as the first process of a new PID namespace, which mounts its /proc: a
// host that allows the clone can still refuse the mount (a /proc that is partly covered, as
// in a container). Only a success is kept, so a probe that failed under load is tried again
// by the next launch; the launches that waited for a probe take its answer instead of each
// running their own in turn, as the mount probe's do (probeMounts).
var probeProcessView = func() error {
	seen := processViewRuns.Load()
	processViewWaits()
	processViewMu.Lock()
	defer processViewMu.Unlock()
	if processViewOK {
		return nil
	}
	if processViewRuns.Load() != seen {
		return processViewErr
	}
	processViewErr = runProcessViewProbe()
	processViewOK = processViewErr == nil
	processViewRuns.Add(1)
	return processViewErr
}

var (
	processViewMu   sync.Mutex
	processViewOK   bool
	processViewErr  error
	processViewRuns atomic.Int64
)

// processViewWaits is called as a launch starts to wait for the probe's answer: a seam for
// the tests, which let a probe end only once every launch they started waits for it.
var processViewWaits = func() {}

// processViewBound is how long the probe may take: the mount probe's bound, for the same
// reason (a loaded host starts the helper slowly, and slow is not a refusal).
var processViewBound = probeBound

// processViewHelper is the probe's command: the engine itself, as the first process of a new
// PID namespace.
var processViewHelper = func(ctx context.Context) (*exec.Cmd, error) {
	self, err := SelfImage()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, HelperArg, processViewProbeArg) // #nosec G204 -- the engine re-executes itself with a fixed helper argument
	enterMountNamespace(cmd)
	// The namespaces the session guard gives a session's process init.
	cmd.SysProcAttr.Cloneflags |= syscall.CLONE_NEWPID | syscall.CLONE_NEWIPC
	return cmd, nil
}

func runProcessViewProbe() error {
	ctx, cancel := context.WithTimeout(context.Background(), processViewBound)
	defer cancel()
	cmd, err := processViewHelper(ctx)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("the process view probe did not end within %s: %w", processViewBound, err)
		}
		if reason := strings.TrimSpace(string(out)); reason != "" {
			return fmt.Errorf("%w: %s", err, reason)
		}
		return err
	}
	return nil
}

// IsProcessViewProbe reports whether args are the helper's private process view probe.
func IsProcessViewProbe(args []string) bool { return len(args) == 1 && args[0] == processViewProbeArg }

// RunProcessViewProbe does what the first process of a real run does: it mounts the /proc
// of its namespace.
func RunProcessViewProbe() int {
	if err := MountPrivateProc(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 126
	}
	return 0
}

// ptsDir holds the terminal devices of the engine's user: every person's, on a server of
// several, and a device's mode does not keep a child of the same user out.
const ptsDir = "/dev/pts"

// maxPtsIndex bounds the number of a terminal device kept by name (keepStartedTerminal): the
// kernel's default limit of pseudo-terminals.
const maxPtsIndex = 4096

// mountPrivatePts gives the namespace a devpts instance of its own at /dev/pts, as a container
// has: the pseudo-terminals a program opens there (tmux, script, a tool's own) are its own,
// and no other session's terminal device is in its view. /dev/ptmx leads to the new instance:
// a link into /dev/pts already does, and a node of its own gets the instance's bound over it.
// The terminal this process was started on is a device of the host's instance; it is bound
// into the new one under its own name, so a program still finds it by that name (ttyname). A
// host without /dev/pts has no terminal devices to share.
func mountPrivatePts() error {
	if info, err := os.Stat(ptsDir); err != nil || !info.IsDir() {
		return nil
	}
	started, index := startedOnTerminal()
	if started >= 0 {
		defer unix.Close(started)
	}
	if err := unix.Mount("devpts", ptsDir, "devpts", unix.MS_NOSUID|unix.MS_NOEXEC, "newinstance,ptmxmode=0666,"+hostPtsOptions()); err != nil {
		return fmt.Errorf("mount a %s of the namespace: %w", ptsDir, err)
	}
	if info, err := os.Lstat("/dev/ptmx"); err == nil && info.Mode()&os.ModeSymlink == 0 {
		if err := unix.Mount(ptsDir+"/ptmx", "/dev/ptmx", "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("lead /dev/ptmx to the namespace's %s: %w", ptsDir, err)
		}
	}
	if started >= 0 {
		keepStartedTerminal(started, index)
	}
	return nil
}

// hostPtsOptions are the mode, and the group when this namespace maps it, that the host's
// devpts gives a new terminal device, as its mount says; mode 0620 when it does not say. A
// user namespace maps the engine's own group only, so the host's tty group is rarely kept.
func hostPtsOptions() string {
	mode, gid := "0620", ""
	raw, _ := os.ReadFile("/proc/self/mountinfo")
	for _, line := range strings.Split(string(raw), "\n") {
		// "id parent major:minor root mount-point options ... - type source super-options"
		fields := strings.Fields(line)
		sep := slices.Index(fields, "-")
		if len(fields) < 5 || fields[4] != ptsDir || sep < 0 || len(fields) < sep+4 || fields[sep+1] != "devpts" {
			continue
		}
		mode, gid = "0620", "" // the mount on top is listed last
		for _, option := range strings.Split(fields[sep+3], ",") {
			switch name, value, _ := strings.Cut(option, "="); {
			case name == "mode":
				mode = value
			case name == "gid" && value == strconv.Itoa(os.Getgid()):
				gid = ",gid=" + value
			}
		}
	}
	return "mode=" + mode + gid
}

// startedOnTerminal is a handle on the terminal device this process has as its standard input,
// output or error, when that is a device under /dev/pts, and the device's number there; -1
// when it was started on none.
func startedOnTerminal() (handle, index int) {
	for fd := 0; fd <= 2; fd++ {
		name, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
		if err != nil || filepath.Dir(name) != ptsDir {
			continue
		}
		index, err := strconv.Atoi(filepath.Base(name))
		if err != nil || index < 0 || index > maxPtsIndex {
			continue
		}
		handle, err := unix.Open(name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		var named, own unix.Stat_t
		if unix.Fstat(handle, &named) == nil && unix.Fstat(fd, &own) == nil && named.Rdev == own.Rdev && named.Ino == own.Ino && named.Dev == own.Dev {
			return handle, index
		}
		_ = unix.Close(handle)
	}
	return -1, 0
}

// keepStartedTerminal binds the terminal device behind handle into the namespace's devpts
// under its number. devpts has a name only for a pseudo-terminal of its own, so one of the
// instance's is opened to hold that name and stays open for the life of this process; the
// ones with lower numbers, opened on the way to it, are closed again. Where the name cannot
// be made the terminal still works, without a name in this namespace.
func keepStartedTerminal(handle, index int) {
	var opened []int
	holder := -1
	for holder < 0 && len(opened) <= index {
		master, err := unix.Open(ptsDir+"/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
		if err != nil {
			break
		}
		opened = append(opened, master)
		number, err := unix.IoctlGetInt(master, unix.TIOCGPTN)
		if err != nil || number > index {
			break
		}
		if number == index {
			holder = master
		}
	}
	for _, master := range opened {
		if master != holder {
			_ = unix.Close(master)
		}
	}
	if holder < 0 {
		return
	}
	if err := unix.Mount("/proc/self/fd/"+strconv.Itoa(handle), ptsDir+"/"+strconv.Itoa(index), "", unix.MS_BIND, ""); err != nil {
		_ = unix.Close(holder)
	}
}
