// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

// KeepRestReadOnly puts Mounts.Rest for p in front of cmd, a helper command that confines its
// program to p. Every confined child gets it but a server plugin and one whose seccomp filter refuses
// every change (Policy.changesNothing): Wrap calls it, and so does a caller that builds the helper
// command itself. limit is what the child runs without on this host, for the child's confinement to
// say: where the engine found, when it started, that the host refuses the mount call itself in the
// namespaces it gives (RestReadOnlyAnswer), cmd is left as it is and Landlock alone confines the
// child, as before the read-only mounts. Any other failure is an error, a *HostLimitError where the
// host is its cause: cmd is then not to be started, and the next launch tries again.
func KeepRestReadOnly(cmd *exec.Cmd, p Policy) (limit string, err error) {
	refused, err := restAnswer()
	if err != nil {
		msg := fmt.Sprintf("this host gave the session no read-only mounts, which keep it from changing files it may not write (%v); it was not started, and the next one tries again (the session-confinement check of olivares doctor names the cause)", err)
		if namespacesRefused(err) {
			msg = fmt.Sprintf("this host refuses the namespaces that keep the program from changing files it may not write (%v); it was not started. To allow them: %s", err, HostRemedy(EngineDeployment(), err.Error()))
		}
		return "", &HostLimitError{Msg: msg, Cause: err}
	}
	if refused != nil {
		return fmt.Sprintf("this host refuses the read-only mounts of a session (%v), so Landlock alone keeps it from what it may not write; olivares doctor names the setting that allows them", refused), nil
	}
	rest := restOf(p)
	slow := rest.Unanswering
	for _, held := range rest.ReadOnly {
		if at := slices.IndexFunc(slow, func(point string) bool { return contains(point, held) }); at >= 0 {
			msg := fmt.Sprintf("the network mount %s, which holds %s, does not answer; the session was not started, and the next one tries again", slow[at], held)
			return "", &HostLimitError{Msg: msg, Cause: errors.New(msg)}
		}
	}
	if len(slow) > 0 {
		limit = fmt.Sprintf("the network mounts %s did not answer when it started and stay as this server mounts them; Landlock alone keeps it from what it may not write there", strings.Join(slow, ", "))
	}
	// The mounts were tried above, by the calls this layer makes.
	return limit, wrapMounts(cmd, Mounts{Rest: rest}, func() error { return nil })
}

// namespacesRefused reports a probe that never ran, because the host refused it a namespace of its own.
func namespacesRefused(err error) bool {
	var start *os.PathError
	return errors.As(err, &start) && start.Op == "fork/exec" && (errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) || errors.Is(err, unix.ENOSPC))
}

// restHost is whether this host gives a child the read-only mounts. given and refused are final for the
// life of the process; anything else that kept the probe from answering is tried again by the next
// launch, and shared by the launches that waited for it.
var restHost struct {
	sync.Mutex
	runs    atomic.Int64
	dir     string // the engine's data directory (CheckRestReadOnly); empty in a process that is not the engine
	given   bool
	refused error
	last    error
}

// CheckRestReadOnly asks, once and when the engine starts, whether this host gives a child the
// read-only mounts, and returns RestReadOnlyAnswer's refusal, or why there is none yet. It makes every
// mount of the host's table read-only, as a launch does, and dataDir, the engine's own data directory,
// which no session may write, a mount of its own first: nothing is made in it.
func CheckRestReadOnly(dataDir string) error {
	restHost.Lock()
	// The directory is where serve --data-dir names it, which may be relative to where it was run.
	if dir, err := filepath.Abs(dataDir); dataDir != "" && err == nil {
		restHost.dir = realPath(dir)
	}
	restHost.Unlock()
	refused, err := restAnswer()
	return cmp.Or(refused, err)
}

// RestReadOnlyAnswer is the host's final answer: given, or its refusal of the mount call that a child's
// read-only mounts need, where CheckRestReadOnly met one. Both are empty while there is none.
func RestReadOnlyAnswer() (given bool, refused error) {
	restHost.Lock()
	defer restHost.Unlock()
	return restHost.given, restHost.refused
}

// restAnswer returns the final refusal, or why the probe has no answer yet; both are nil on a host
// that gives the mounts.
func restAnswer() (refused, err error) {
	seen := restHost.runs.Load()
	restHost.Lock()
	defer restHost.Unlock()
	if restHost.given || restHost.refused != nil {
		return restHost.refused, nil
	}
	if restHost.runs.Load() == seen {
		restHost.last = probeRest(restHost.dir)
		restHost.runs.Add(1)
		var no *mountRefusal
		switch {
		case restHost.last == nil:
			restHost.given = true
		case restHost.dir != "" && errors.As(restHost.last, &no):
			// A process that made no check of its own, with a directory no session can write,
			// never decides that the mounts are refused.
			restHost.refused = no
			return no, nil
		}
	}
	return nil, restHost.last
}

// probeRest runs the helper in namespaces of its own, as a child is started, to make the read-only
// mounts there, with dir as what is to be kept read-only, or a directory made for it when dir is empty.
func probeRest(dir string) error { return runProbe(dir, restProbeHelper) }

// restProbeHelper is that helper's command; a test replaces it.
var restProbeHelper = func(ctx context.Context, dir string) (*exec.Cmd, error) {
	return probeCommand(ctx, append([]string{mountsRestProbeArg, dir}, unansweringMounts([]string{dir})...))
}

// mountRefusal is a probe whose helper ran in its namespaces and was refused the mount call itself
// (mountRefusedExit). cause is what it was doing and the kernel's answer.
type mountRefusal struct{ cause string }

func (e *mountRefusal) Error() string { return e.cause }

// mountError is a mount(2) call that failed.
type mountError struct {
	doing string
	err   error
}

func (e *mountError) Error() string { return e.doing + ": " + e.err.Error() }
func (e *mountError) Unwrap() error { return e.err }

// tryRest makes, in this namespace, which ends with the probe, the mounts of a child that may write
// nothing: a host may allow the calls on one mount and refuse them on another (SELinux decides by the
// file system's type). dir becomes a mount of its own first, as a path of a child's policy does.
// unanswering are the network mounts left as they are.
func tryRest(dir string, unanswering []string) error {
	if err := privateNamespace(); err != nil {
		return err
	}
	if err := bindItself(dir, nil); err != nil {
		return err
	}
	if err := (RestReadOnly{ReadOnly: []string{dir}, Unanswering: unanswering}).apply(); err != nil {
		return err
	}
	table, err := mountTable()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(table, func(m mountEntry) bool { return m.point == dir && m.readOnly() }) {
		return fmt.Errorf("%s is still writable after it was mounted read-only", dir)
	}
	return nil
}

// privateNamespace keeps what is mounted in this namespace from reaching the host's.
func privateNamespace() error {
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return &mountError{"make the mount namespace private", err}
	}
	return nil
}

// restOf is what p lets the child write, as paths of the mount table.
func restOf(p Policy) *RestReadOnly {
	rest := &RestReadOnly{OwnTempSource: p.OwnTempSource}
	judged := slices.Clone(p.JudgedDirs)
	if p.Folder != nil {
		// Without an identity the helper finds no such directory there, and starts nothing.
		dir := ReadFile{Path: p.Folder.Name()}
		if info, err := p.Folder.Stat(); err == nil {
			dir = ReadFileOf(dir.Path, info)
		}
		judged = append(judged, dir)
	}
	for _, path := range slices.Concat(p.ReadWrite, p.NoDelete, p.KeepWritable) {
		resolved := realPath(path)
		if at := slices.IndexFunc(judged, func(dir ReadFile) bool { return filepath.Clean(dir.Path) == filepath.Clean(path) }); at >= 0 {
			// Named by where it really is: another place its name leads to now is not the one judged.
			resolved = filepath.Clean(path)
			rest.Judged = append(rest.Judged, judged[at])
		} else if p.Folder != nil && contains(p.Folder.Name(), filepath.Clean(path)) {
			resolved = filepath.Clean(path)
		}
		if grantedAt(filepath.Clean(path), resolved, p.Protect) {
			rest.Writable = append(rest.Writable, resolved)
		}
	}
	for _, path := range p.Protect {
		rest.ReadOnly = append(rest.ReadOnly, realPath(path))
	}
	for _, file := range p.SealedFiles {
		rest.ReadOnly = append(rest.ReadOnly, file.Name())
	}
	for _, path := range p.Sealed {
		if !slices.Contains(p.SealedFileTrees, path) {
			rest.ReadOnly = append(rest.ReadOnly, realPath(path))
			continue
		}
		// A tool makes names of its own beside the trees the engine wrote for it, and goes on when
		// Landlock refuses (EACCES) but not on a read-only filesystem (EROFS): the read-only folder
		// that holds the tree, the session's HOME, keeps its files read-only one by one too.
		tree := realPath(path)
		root := tree
		for _, grant := range p.ReadOnly {
			if above := realPath(grant); contains(above, tree) && (root == tree || contains(root, above)) {
				root = above
			}
		}
		if slices.ContainsFunc(rest.Writable, func(w string) bool { return contains(root, w) && contains(w, tree) }) {
			root = tree
		}
		rest.Files = append(rest.Files, root)
	}
	rest.Unanswering = unansweringMounts(rest.ReadOnly)
	return rest
}

// grantedAt reports whether Landlock grants the writable path clean where it leads, resolved: a link
// never leads into a protected path, nor out of one (grantNamed).
func grantedAt(clean, resolved string, protect []string) bool {
	for _, protected := range protect {
		named, at := filepath.Clean(protected), realPath(protected)
		if contains(at, resolved) {
			if !namedInsideProtect(clean, resolved, named, at) {
				return false
			}
		} else if contains(at, clean) || contains(named, clean) {
			return false
		}
	}
	return true
}

// apply makes every mount of this namespace read-only but what r names. A path whose access
// differs from what holds it becomes a mount of its own first; then each mount that is not to be
// written is remounted read-only by itself. It uses mount(2), for bind mounts and bind remounts: the
// engine's unit and the container's seccomp profile, which a running container keeps through an
// update, refuse mount_setattr, which is for the mounts that a host refuses to remount (makeReadOnly).
func (r RestReadOnly) apply() error {
	writable := map[string]bool{}
	for _, path := range r.Writable {
		writable[path] = true
	}
	for _, path := range r.ReadOnly {
		writable[path] = false
	}
	// The access a path has is that of the longest path named that holds it; nothing named, read-only.
	nearest := func(path string) (held string) {
		for named := range writable {
			if contains(named, path) && len(named) > len(held) {
				held = named
			}
		}
		return held
	}
	// A path to keep read-only that this user cannot reach is left as it is, unless the child could
	// open the way itself: the directory that closes it is this user's own, in what the child writes.
	// (The helper reaches past the mode of such a directory only when it maps its group too.)
	closed := func(path string, err error) error {
		if !errors.Is(err, errOutOfReach) {
			return err
		}
		if dir := closingDirectory(path); dir != "" && writable[nearest(dir)] {
			return fmt.Errorf("%s is to be kept read-only, and the mode of %s keeps the engine from reaching it; make that directory searchable (chmod u+x) and start again", path, dir)
		}
		return nil
	}
	var files []string
	for _, root := range r.Files {
		found, over, err := treeFiles(root, ReadOnlyFilesLimit)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return fmt.Errorf("list the files of %s: %w", root, err)
		}
		writable[root] = !over
		if !over {
			files = append(files, slices.DeleteFunc(found, func(file string) bool { return nearest(file) != root })...)
		}
	}
	table, err := mountTable()
	if err != nil {
		return err
	}
	for _, path := range slices.SortedFunc(maps.Keys(writable), func(a, b string) int { return len(a) - len(b) }) {
		if writable[path] == writable[nearest(filepath.Dir(path))] && path != "/" ||
			slices.ContainsFunc(table, func(m mountEntry) bool { return m.point == path }) {
			continue
		}
		if err := closed(path, bindItself(path, r.Judged)); err != nil {
			return err
		}
	}
	if table, err = mountTable(); err != nil {
		return err
	}
	made := map[uint64]bool{} // the mounts made read-only here
	for _, m := range table {
		if m.readOnly() || writable[nearest(m.point)] || slices.Contains(kernelFilesystems, m.fstype) ||
			(r.OwnTempSource != "" && m.fstype == "tmpfs" && m.source == r.OwnTempSource) ||
			slices.Contains(r.Unanswering, m.point) {
			continue
		}
		if err := closed(m.point, r.makeReadOnly(m)); err != nil {
			return err
		}
		made[m.id] = true
	}
	for _, file := range files {
		if err := bindFileReadOnly(file); err != nil {
			return err
		}
	}
	// A judged directory moved while the mounts were made is not left read-only: nothing starts.
	for _, dir := range r.Judged {
		if !writable[filepath.Clean(dir.Path)] {
			continue
		}
		fd, err := openNoSymlinks(dir.Path, unix.O_DIRECTORY)
		if err != nil {
			return movedSince(dir.Path)
		}
		var st unix.Stat_t
		err = unix.Fstat(fd, &st)
		id, idErr := mountIDOf(fd)
		_ = unix.Close(fd)
		if err != nil || idErr != nil || !dir.is(st) || made[id] {
			return movedSince(dir.Path)
		}
	}
	return nil
}

func (f ReadFile) is(st unix.Stat_t) bool { return uint64(st.Dev) == f.Dev && uint64(st.Ino) == f.Ino }

var errOutOfReach = errors.New("out of this user's reach")

// closingDirectory is the directory whose mode keeps this user from path, when it is this user's
// own: its owner may open it again. It is empty when another user's directory does.
func closingDirectory(path string) string {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		fd, err := openNoSymlinks(dir, 0)
		if err != nil {
			if dir == "/" {
				return ""
			}
			continue
		}
		var st unix.Stat_t
		err = unix.Fstat(fd, &st)
		_ = unix.Close(fd)
		if err != nil || int(st.Uid) != os.Geteuid() {
			return ""
		}
		return dir
	}
}

func movedSince(path string) error {
	return fmt.Errorf("%s moved since it was checked; the session was not started", path)
}

// holdWorkingDir returns what enters the working directory again once the mounts are made. Until
// then it is on the mount below the one its path reaches now, which nobody made read-only, or, for
// a directory entered through a handle of the engine's, on a mount of the engine's own namespace.
func holdWorkingDir() (enter func() error, err error) {
	path, err := os.Readlink("/proc/self/cwd")
	if err != nil {
		return nil, fmt.Errorf("read the working directory: %w", err)
	}
	var was unix.Stat_t
	if err := unix.Stat(".", &was); err != nil {
		return nil, fmt.Errorf("look at the working directory: %w", err)
	}
	return func() error {
		fd, err := openNoSymlinks(path, unix.O_DIRECTORY)
		if err != nil {
			return fmt.Errorf("enter the working directory %s again: %w", path, err)
		}
		defer unix.Close(fd)
		var now unix.Stat_t
		if err := unix.Fstat(fd, &now); err != nil || now.Dev != was.Dev || now.Ino != was.Ino {
			return movedSince(path)
		}
		return unix.Fchdir(fd)
	}, nil
}

// bindItself makes the directory or file at path a mount of its own, with what is mounted in it.
// No link is followed: a name changed since the engine resolved it leads nowhere else. What is not
// there, or is a device (which a read-only mount does not keep from being written), is left as it
// is; what this user cannot reach is errOutOfReach. A judged directory is bound only when it is
// still the one judged.
func bindItself(path string, judged []ReadFile) error {
	fd, err := openNoSymlinks(path, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return nil
	}
	if errors.Is(err, unix.EACCES) {
		return errOutOfReach
	}
	if err != nil {
		return fmt.Errorf("open %s without symlinks: %w", path, err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("look at %s: %w", path, err)
	}
	if slices.ContainsFunc(judged, func(dir ReadFile) bool { return filepath.Clean(dir.Path) == path && !dir.is(st) }) {
		return movedSince(path)
	}
	if kind := st.Mode & unix.S_IFMT; kind == unix.S_IFCHR || kind == unix.S_IFBLK {
		return nil
	}
	held := fmt.Sprintf("/proc/self/fd/%d", fd)
	if err := unix.Mount(held, held, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return &mountError{"bind " + path, err}
	}
	return nil
}

// mountEntry is one line of /proc/self/mountinfo.
type mountEntry struct {
	id                    uint64
	point, fstype, source string
	options               []string
}

func (m mountEntry) readOnly() bool { return slices.Contains(m.options, "ro") }

func mountTable() ([]mountEntry, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, fmt.Errorf("read the mount table: %w", err)
	}
	var table []mountEntry
	for line := range strings.Lines(string(raw)) {
		// id parent major:minor root mount-point options [optional ...] - type source super-options
		fields := strings.Split(strings.TrimSpace(line), " ")
		dash := slices.Index(fields, "-")
		if dash < 6 || len(fields) < dash+3 {
			return nil, fmt.Errorf("read the mount table: %q", line)
		}
		id, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("read the mount table: %w", err)
		}
		table = append(table, mountEntry{id: id, point: unescapeMountPath(fields[4]), options: strings.Split(fields[5], ","),
			fstype: fields[dash+1], source: unescapeMountPath(fields[dash+2])})
	}
	return table, nil
}

// kernelFilesystems are the kernel's own interfaces whose files are root's, but for a process's own,
// which the child's stages still write (/proc/self/attr). The ones that hold files of the engine's
// user, its terminals (devpts), control groups and shared memory, are made read-only as any other.
// A message queue is opened by its name in the IPC namespace (mq_open), not through its mount, so a
// read-only mqueue would keep nothing from being changed; Landlock covers the path.
//
// selinuxfs is not among them, and that it is read-only is what a child needs of it: libselinux then
// answers that SELinux is off, as in a container, and programs leave labels to the policy. Where it
// answers that SELinux is on, cp -a asks for the label of each file it makes under /proc, which
// Landlock refuses a child, and ends at the first symbolic link with the rest of the folder not copied.
var kernelFilesystems = []string{"proc", "sysfs", "devtmpfs", "securityfs", "smackfs", "debugfs", "tracefs",
	"configfs", "fusectl", "pstore", "efivarfs", "bpf", "binfmt_misc", "autofs", "nsfs", "rpc_pipefs", "nfsd", "mqueue"}

// makeReadOnly remounts m read-only by itself. The mount table says all it needs, and nothing is asked
// of the file system: under SELinux the engine may remount any one (SCOPE-20), not look into it.
// A mount that cannot be opened is left as it is when no way leads to it, because another one lies
// over it, or when nothing it holds is named in r.ReadOnly.
func (r RestReadOnly) makeReadOnly(m mountEntry) error {
	fd, err := unix.Open(m.point, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.EACCES) {
		return errOutOfReach
	}
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) ||
			!slices.ContainsFunc(r.ReadOnly, func(path string) bool { return contains(m.point, path) }) {
			return nil
		}
		return fmt.Errorf("open the mount at %s, which holds what is to be kept read-only: %w", m.point, err)
	}
	defer unix.Close(fd)
	id, err := mountIDOf(fd)
	if err != nil {
		return fmt.Errorf("identify the mount at %s: %w", m.point, err)
	}
	if id != m.id {
		return nil // another mount lies over it
	}
	// The flags of the host's mount, which a user namespace may not drop; without one for access
	// times the kernel keeps those as they are.
	flags := uintptr(unix.MS_BIND | unix.MS_REMOUNT | unix.MS_RDONLY)
	for option, flag := range map[string]uintptr{"nosuid": unix.MS_NOSUID, "nodev": unix.MS_NODEV, "noexec": unix.MS_NOEXEC, "nosymfollow": unix.MS_NOSYMFOLLOW} {
		if slices.Contains(m.options, option) {
			flags |= flag
		}
	}
	err = remountMount(fd, flags)
	if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
		// SELinux lets a container remount some types of file system only, and those that Podman takes
		// from the host's /run are not among them. mount_setattr takes the write access of this one
		// mount away without that question.
		if mountSetattr(fd, "", unix.AT_EMPTY_PATH, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY}) == nil {
			return nil
		}
	}
	if err != nil {
		return &mountError{"make the mount at " + m.point + " read-only", err}
	}
	return nil
}

// remountMount changes the flags of the mount fd was opened on; a test replaces it to stand for a host
// that refuses one.
var remountMount = func(fd int, flags uintptr) error {
	return unix.Mount("", fmt.Sprintf("/proc/self/fd/%d", fd), "", flags, "")
}

// mountIDOf is the number in the mount table of the mount that fd was opened on.
func mountIDOf(fd int) (uint64, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", fd))
	if err != nil {
		return 0, err
	}
	for line := range strings.Lines(string(raw)) {
		if id, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			return strconv.ParseUint(strings.TrimSpace(id), 10, 64)
		}
	}
	return 0, errors.New("the kernel does not say on which mount a file is")
}

// networkFilesystem reports a filesystem whose server may not answer, where opening a path waits.
func networkFilesystem(fstype string) bool {
	return slices.Contains([]string{"nfs", "nfs4", "cifs", "smb3", "ceph", "9p", "afs", "lustre", "gfs2", "ocfs2", "fuse"}, fstype) || //nolint:misspell // Lustre is a filesystem
		strings.HasPrefix(fstype, "fuse.")
}

// networkMountWait bounds how long a launch waits for the host's network mounts to answer, and
// heldMountWait for one that holds a path the child must find read-only: a slow server is no reason
// to refuse the child, and one that is away is (KeepRestReadOnly).
var (
	networkMountWait = time.Second
	heldMountWait    = 20 * time.Second
)

// asking holds, for each network mount asked and not yet answering, the channel its answer closes:
// a mount whose server is away has one question in the kernel, not one for each launch.
var asking sync.Map

// askMount asks the server of the network mount at point something; a test replaces it.
var askMount = func(point string) {
	var fs unix.Statfs_t
	if fd, err := unix.Open(point, unix.O_PATH|unix.O_CLOEXEC, 0); err == nil {
		_ = unix.Fstatfs(fd, &fs)
		_ = unix.Close(fd)
	}
}

// writableNetworkMounts are the network mounts of this namespace that are not read-only already; a
// test replaces it.
var writableNetworkMounts = func() (points []string) {
	table, err := mountTable()
	if err != nil {
		return nil // the helper reads the table too, and refuses
	}
	for _, m := range table {
		if !m.readOnly() && networkFilesystem(m.fstype) {
			points = append(points, m.point)
		}
	}
	return points
}

// unansweringMounts are the writable network mounts whose server does not answer now. Opening a
// path there waits for as long as the server is away, so the helper leaves them as they are
// (RestReadOnly.Unanswering), or no session would start until it is back. The engine asks, in a
// goroutine that may wait; the helper must not. One that holds a path of readOnly is waited for
// longer: the child does not start without it.
func unansweringMounts(readOnly []string) []string {
	pending := map[string]chan struct{}{}
	for _, point := range writableNetworkMounts() {
		answer := make(chan struct{})
		if earlier, waiting := asking.LoadOrStore(point, answer); waiting {
			pending[point] = earlier.(chan struct{})
			continue
		}
		pending[point] = answer
		ask := askMount
		go func() {
			ask(point)
			asking.Delete(point)
			close(answer)
		}()
	}
	short, long := time.After(networkMountWait), time.After(heldMountWait)
	var silent []string
	for _, held := range []bool{false, true} {
		bound := short
		if held {
			bound = long
		}
		over := false
		for point, answer := range pending {
			if slices.ContainsFunc(readOnly, func(path string) bool { return contains(point, path) }) != held {
				continue
			}
			if !over {
				select {
				case <-answer:
					continue
				case <-bound:
					over = true
				}
			}
			select {
			case <-answer:
			default:
				silent = append(silent, point)
			}
		}
	}
	slices.Sort(silent)
	return silent
}
