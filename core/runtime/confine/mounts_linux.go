// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// probeMounts reports whether this host gives a child a user and mount
// namespace in which it may mount. It runs the helper: a host that allows the
// clone can still deny the mount (an AppArmor or seccomp policy on user
// namespaces), and only the mount itself shows it. Only a success is kept, so
// a probe that failed is tried again by the next launch; the launches that waited
// for a probe of the same kind take its answer instead of each running their own in
// turn. It tries the cover of a user manager's directory only where this host has
// one: a run covers nothing else, and a container (no user manager) runs under a
// seccomp profile that refuses the cover's mount (a new filesystem mounted read-only).
var probeMounts = func() error {
	return probeMountsMode(len(UserBusDirs()) > 0)
}

func probeMountsMode(hide bool) error {
	seen := probeRuns.Load()
	probeMu.Lock()
	defer probeMu.Unlock()
	if probeOK[hide] {
		return nil
	}
	if probeRuns.Load() != seen && probeHide == hide {
		return probeErr
	}
	probeErr = runMountsProbe(hide)
	probeHide = hide
	probeOK[hide] = probeErr == nil
	probeRuns.Add(1)
	return probeErr
}

var (
	probeMu   sync.Mutex
	probeOK   = map[bool]bool{}
	probeErr  error
	probeHide bool
	probeRuns atomic.Int64
)

// probeBound is how long the probe may take. A loaded host starts the helper slowly
// (more than ten seconds on a CI runner at load 30,); slow is not a refusal, so
// the bound only keeps a launch from waiting forever on a helper that never ends.
const probeBound = time.Minute

// probeHelper is the probe's command on dir: the engine itself, in its own user and
// mount namespace; hide adds the cover.
var probeHelper = func(ctx context.Context, dir string, hide bool) (*exec.Cmd, error) {
	return probeCommand(ctx, probeArgs(dir, hide))
}

// probeCommand is the engine itself running the helper with args, in its own user and mount
// namespace.
func probeCommand(ctx context.Context, args []string) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, append([]string{HelperArg}, args...)...) // #nosec G204 -- the engine re-executes itself with a fixed helper argument
	enterMountNamespace(cmd)
	return cmd, nil
}

func runMountsProbe(hide bool) error {
	return runProbe(func(ctx context.Context, dir string) (*exec.Cmd, error) {
		if hide {
			if err := os.Mkdir(filepath.Join(dir, "keep"), 0o700); err != nil {
				return nil, err
			}
		}
		return probeHelper(ctx, dir, hide)
	})
}

// runProbe runs the probe command makes on a directory of its own.
func runProbe(command func(context.Context, string) (*exec.Cmd, error)) error {
	// The helper mounts this directory, so only this process can remove it.
	dir, err := os.MkdirTemp("", "olivares-mounts-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), probeBound)
	defer cancel()
	cmd, err := command(ctx, dir)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("the namespace probe did not end within %s: %w", probeBound, err)
		}
		if reason := strings.TrimSpace(string(out)); reason != "" {
			return fmt.Errorf("%w: %s", err, reason)
		}
		return err
	}
	return nil
}

// enterMountNamespace gives cmd its own user namespace (the caller's uid and gid
// mapped to themselves) and mount namespace. The two capabilities are held only
// until the helper has mounted: Exec and the network helper clear them.
func enterMountNamespace(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	attr := cmd.SysProcAttr
	attr.Cloneflags |= syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS
	attr.UidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}}
	attr.GidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}}
	attr.GidMappingsEnableSetgroups = false
	for _, capability := range []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_SETPCAP} {
		if !slices.Contains(attr.AmbientCaps, capability) {
			attr.AmbientCaps = append(attr.AmbientCaps, capability)
		}
	}
}

// MountsUnavailable says why this host cannot give a child a user and mount namespace of its own
// for the mounts (WrapMounts), wrapping ErrMountsUnavailable, or nil when it can.
func MountsUnavailable() error {
	if err := probeMounts(); err != nil {
		return fmt.Errorf("%w: %v", ErrMountsUnavailable, err)
	}
	return nil
}

// ReadOnlyMounted reports whether path is on a read-only mount, where nothing can write or truncate
// the files beneath it (EROFS), whatever the Landlock ABI.
func ReadOnlyMounted(path string) bool {
	if !readOnlyMount(path) {
		return false
	}
	nested, err := mountsUnder(path)
	if err != nil {
		return false
	}
	for _, mount := range nested {
		if !readOnlyMount(mount) {
			return false
		}
	}
	return true
}

// readOnlyMount reports whether the mount path reaches is read-only.
func readOnlyMount(path string) bool {
	var fs unix.Statfs_t
	return unix.Statfs(path, &fs) == nil && fs.Flags&unix.ST_RDONLY != 0
}

// mountsUnder are the mount points strictly inside path in this process's mount namespace
// (/proc/self/mountinfo), each once.
func mountsUnder(path string) ([]string, error) {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	clean := filepath.Clean(path)
	prefix := clean + "/"
	if clean == "/" {
		prefix = "/"
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		// "id parent major:minor root mount-point options ...": octal escapes in the path
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mount := unescapeMountPath(fields[4])
		if mount != clean && strings.HasPrefix(mount, prefix) && !slices.Contains(out, mount) {
			out = append(out, mount)
		}
	}
	return out, nil
}

// unescapeMountPath undoes the kernel's octal escapes in a mountinfo path (\040 for a space).
func unescapeMountPath(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ReadOnlyBindUnavailable says why a child on this host cannot have path bound read-only with
// everything mounted inside it, or nil when it can (given a mount namespace, MountsUnavailable).
// A path with no mount inside it needs nothing more. One with a mount inside it needs
// mount_setattr (Linux 5.12) in the child's namespace to make that mount read-only too: without
// it the mount would stay writable, or, bound alone, its content would be hidden.
func ReadOnlyBindUnavailable(path string) error {
	nested, err := mountsUnder(path)
	if err != nil {
		return fmt.Errorf("read the mounts inside %s: %w", path, err)
	}
	if len(nested) == 0 {
		return nil
	}
	if err := probeRecursive(); err != nil {
		return fmt.Errorf("%s has a mount inside it (%s), which this host cannot make read-only for a child without mount_setattr (Linux 5.12): %v", path, nested[0], err)
	}
	return nil
}

// probeRecursive says whether a child can make a recursive bind read-only with mount_setattr;
// the answer is kept once it is yes. A test replaces it.
var probeRecursive = func() error {
	recursiveMu.Lock()
	defer recursiveMu.Unlock()
	if recursiveOK {
		return nil
	}
	err := runProbe(func(ctx context.Context, dir string) (*exec.Cmd, error) {
		return probeCommand(ctx, []string{mountsRecursiveProbeArg, dir})
	})
	recursiveOK = err == nil
	return err
}

var (
	recursiveMu sync.Mutex
	recursiveOK bool
)

// WrapMounts makes cmd, a session helper command (modules/sessions/confine),
// apply m before its Landlock stage. cmd.Args must be the helper's:
// [path, HelperArg, ...]. The first stage that still holds the capability calls
// ConsumeMounts: the session helper, the network supervisor and Wrap's own helper
// (a plugin jail hides the user manager the same way). On a host without namespaces it
// leaves cmd unchanged and returns an error wrapping ErrMountsUnavailable; any other
// error is the caller's fault.
func WrapMounts(cmd *exec.Cmd, m Mounts) error {
	if len(m.ReadOnly)+len(m.ReadOnlyFiles)+len(m.Pin)+len(m.Hide)+len(m.Isolate)+len(m.Copies) == 0 {
		return nil
	}
	if len(cmd.Args) < 3 || cmd.Args[1] != HelperArg {
		return errors.New("confine: mounts apply to the confinement helper command")
	}
	paths := append(append(append(append([]string{}, m.ReadOnly...), m.ReadOnlyFiles...), m.Pin...), m.Hide...)
	for _, iso := range m.Isolate {
		paths = append(paths, iso.Root)
		if iso.Keep != "" {
			paths = append(paths, iso.Keep)
			if !filepath.IsAbs(iso.Root) || !filepath.IsAbs(iso.Keep) {
				return fmt.Errorf("confine: isolate paths %q and %q must be absolute", iso.Root, iso.Keep)
			}
			rel, err := filepath.Rel(filepath.Clean(iso.Root), filepath.Clean(iso.Keep))
			if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("confine: isolate keep %q is not inside root %q", iso.Keep, iso.Root)
			}
		}
	}
	for _, n := range m.Create {
		paths = append(paths, n.Path)
	}
	for _, c := range m.Copies {
		paths = append(paths, c.Path)
		for _, f := range c.Files {
			if f.Name == "" || f.Name == "." || f.Name == ".." || strings.ContainsRune(f.Name, '/') {
				return fmt.Errorf("confine: %q is not a plain file name", f.Name)
			}
		}
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("confine: %q is not an absolute path", path)
		}
	}
	if err := probeMounts(); err != nil {
		return fmt.Errorf("%w: %v", ErrMountsUnavailable, err)
	}
	if len(m.Hide)+len(m.Isolate)+len(m.Copies) > 0 && len(UserBusDirs()) == 0 {
		if err := probeMountsMode(true); err != nil {
			return fmt.Errorf("%w: %v", ErrMountsUnavailable, err)
		}
	}
	// Nothing is made on a host that cannot guard it. A node that cannot be made
	// (a read-only repository) is one the child could not make either; the
	// mounts are then not applied at all, and the caller says so.
	for _, n := range m.Create {
		if err := create(n); errors.Is(err, ErrNodeDirectoryChanged) {
			return err
		} else if err != nil {
			return fmt.Errorf("%w: cannot create %s: %v", ErrMountsUnavailable, n.Path, err)
		}
	}
	rest := cmd.Args[2:]
	if earlier, ok := mountsLayer(cmd); ok {
		// A layer an earlier call put in front (the user bus, hidden by every confined
		// command) is joined, not wrapped again: the helper consumes one.
		m = Mounts{
			ReadOnly:      append(slices.Clone(earlier.ReadOnly), m.ReadOnly...),
			ReadOnlyFiles: append(slices.Clone(earlier.ReadOnlyFiles), m.ReadOnlyFiles...),
			Pin:           append(slices.Clone(earlier.Pin), m.Pin...),
			Hide:          append(slices.Clone(earlier.Hide), m.Hide...),
			Isolate:       append(slices.Clone(earlier.Isolate), m.Isolate...),
			Copies:        append(slices.Clone(earlier.Copies), m.Copies...),
		}
		rest = cmd.Args[4:]
	}
	rest, err := recordGuard(rest, m.ReadOnly, m.Pin)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	cmd.Args = append([]string{cmd.Args[0], HelperArg, mountsArg, string(payload)}, rest...)
	enterMountNamespace(cmd)
	return nil
}

// recordGuard records, in the explicit policy that follows the mount layer (rest), the
// read-only mounts and the pins that lie inside the policy's held working folder or inside
// one of its judged directories (Policy.Guarded, Policy.Pinned): the helper checks each from
// the directory it holds, once it holds it. Arguments that carry no explicit policy, or a
// policy with neither, come back as they were.
func recordGuard(rest, readOnly, pin []string) ([]string, error) {
	if len(rest) < 2 || !IsExplicitPolicy(rest) {
		return rest, nil
	}
	var req request
	if err := json.Unmarshal([]byte(rest[1]), &req); err != nil {
		return nil, fmt.Errorf("confine: read the policy the mounts guard: %w", err)
	}
	if req.Folder == nil && len(req.Policy.JudgedDirs) == 0 {
		return rest, nil
	}
	held := func(path string) bool {
		if req.Folder != nil && path != req.Folder.Path && contains(req.Folder.Path, path) {
			return true
		}
		return slices.ContainsFunc(req.Policy.JudgedDirs, func(dir ReadFile) bool { return contains(dir.Path, path) })
	}
	for _, path := range readOnly {
		if held(path) && !slices.Contains(req.Policy.Guarded, path) {
			req.Policy.Guarded = append(req.Policy.Guarded, path)
		}
	}
	for _, path := range pin {
		if held(path) && !slices.Contains(req.Policy.Pinned, path) {
			req.Policy.Pinned = append(req.Policy.Pinned, path)
		}
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return append([]string{rest[0], string(payload)}, rest[2:]...), nil
}

// mountsLayer is the mount layer WrapMounts put in front of cmd's helper arguments.
func mountsLayer(cmd *exec.Cmd) (Mounts, bool) {
	var m Mounts
	if len(cmd.Args) < 4 || cmd.Args[1] != HelperArg || cmd.Args[2] != mountsArg || json.Unmarshal([]byte(cmd.Args[3]), &m) != nil {
		return Mounts{}, false
	}
	return m, true
}

// userManagerSockets are the sockets, relative to a runtime directory, a user manager
// answers on: the D-Bus user bus (a separate package, dbus-user-session, which a minimal
// image lacks) and systemd's own private socket, which `systemd-run --user` and
// `systemctl --user` use without any bus.
var userManagerSockets = []string{"bus", "systemd/private"}

// UserBusDirs are the runtime directories of the engine's user that hold a user manager's
// socket: the one XDG_RUNTIME_DIR names and the one systemd gives the user
// (/run/user/<uid>), which a child can name itself. A user manager answers there, and a
// unit started through it runs outside the child's confinement: Landlock does not govern
// connect() to a socket at a path. None when the user has no user manager.
func UserBusDirs() []string {
	var dirs []string
	for _, dir := range []string{os.Getenv("XDG_RUNTIME_DIR"), "/run/user/" + strconv.Itoa(os.Geteuid())} {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || slices.Contains(dirs, dir) {
			continue
		}
		for _, socket := range userManagerSockets {
			if _, err := os.Lstat(filepath.Join(dir, socket)); err == nil {
				dirs = append(dirs, dir)
				break
			}
		}
	}
	return dirs
}

// UserBusExposed reports whether the engine user has a user bus that a child started with
// cmd can reach: no mount layer of cmd's covers one of UserBusDirs.
func UserBusExposed(cmd *exec.Cmd) bool {
	layer, _ := mountsLayer(cmd)
	for _, dir := range UserBusDirs() {
		if !slices.Contains(layer.Hide, dir) {
			return true
		}
	}
	return false
}

// SSHClientConfigDir is the directory of drop-ins OpenSSH's client includes on the
// distributions that ship one (Debian, Ubuntu, Fedora, AlmaLinux: Include in ssh_config).
var SSHClientConfigDir = "/etc/ssh/ssh_config.d"

// sshTrustedOwner is the owner OpenSSH trusts for a system drop-in besides the user (root).
var sshTrustedOwner uint32

const sshConfigCopyLimit = 256 << 10

// SSHClientConfigCopy is what a confined child's ssh must find in SSHClientConfigDir:
// OpenSSH reads each drop-in only when root or the user owns it and nobody else may write
// it, and in the child's user namespace root owns nothing it can see, so ssh stops at the
// first one ("Bad owner or permissions"). The copy holds the drop-ins OpenSSH would trust
// on the host (a regular file, owned by root, writable by no one else, in a directory the
// same holds for), with their text, judged here, outside the namespace, where owners are
// real. A link is followed, as OpenSSH follows it (Ubuntu 26.04's systemd drop-in is a link
// into /usr/lib/systemd/ssh_config.d), and what it leads to is judged. A file any other
// account could write, or one the engine cannot read, is left out. ok is false when there
// is nothing to copy (no such directory, no drop-in).
func SSHClientConfigCopy() (c DirCopy, ok bool) {
	dir := SSHClientConfigDir
	trusted := func(st *unix.Stat_t, kind uint32) bool {
		return st.Mode&unix.S_IFMT == kind && st.Uid == sshTrustedOwner && st.Mode&0o022 == 0
	}
	var st unix.Stat_t
	if unix.Lstat(dir, &st) != nil || !trusted(&st, unix.S_IFDIR) {
		return DirCopy{}, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return DirCopy{}, false
	}
	total := 0
	c.Path = dir
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0) // a link is followed, as ssh does
		if err != nil {
			continue
		}
		var fst unix.Stat_t
		if unix.Fstat(fd, &fst) != nil || !trusted(&fst, unix.S_IFREG) || fst.Size > sshConfigCopyLimit || total+int(fst.Size) > sshConfigCopyLimit {
			_ = unix.Close(fd)
			continue
		}
		f := os.NewFile(uintptr(fd), path)
		content, err := io.ReadAll(io.LimitReader(f, sshConfigCopyLimit+1))
		_ = f.Close()
		if err != nil || len(content) > sshConfigCopyLimit {
			continue
		}
		total += len(content)
		c.Files = append(c.Files, FileCopy{Name: e.Name(), Content: content})
	}
	return c, len(c.Files) > 0
}

// OwnSSHClientConfig gives cmd, a confinement helper command, the system's ssh client
// drop-ins as its own (SSHClientConfigCopy), so ssh in a confined child keeps the
// administrator's client settings instead of refusing them. It fails like WrapMounts does;
// a host without user and mount namespaces leaves cmd as it was, and there the child sees
// the drop-ins as root's, which it can then still trust.
func OwnSSHClientConfig(cmd *exec.Cmd) error {
	c, ok := SSHClientConfigCopy()
	if !ok {
		return nil
	}
	return WrapMounts(cmd, Mounts{Copies: []DirCopy{c}})
}

// HideUserBus makes cmd, a confinement helper command, see an empty directory where the
// engine user's user bus is. It is for every confined child, whatever it does: the bus
// is the user's, not the launch's. It fails like WrapMounts does; a host without user and
// mount namespaces leaves cmd as it was and UserBusExposed says so.
func HideUserBus(cmd *exec.Cmd) error {
	if !UserBusExposed(cmd) {
		return nil
	}
	return WrapMounts(cmd, Mounts{Hide: UserBusDirs()})
}

// UserBusUnhideable is why a confined child on this host cannot be kept away from the
// engine user's user manager: nil when there is no manager to hide or the host gives the
// child the namespaces to hide it. HideUserBus fails for exactly this reason.
func UserBusUnhideable() error {
	if len(UserBusDirs()) == 0 {
		return nil
	}
	if err := probeMounts(); err != nil {
		return fmt.Errorf("%w: %v", ErrMountsUnavailable, err)
	}
	return nil
}

// create makes n whole or not at all: git reads some of these names, and an
// empty commondir stops it. The file is written beside its name and linked in,
// which never replaces what is there.
func create(n Node) error {
	if n.In.Path != "" {
		return createIn(n)
	}
	if n.Dir {
		err := os.Mkdir(n.Path, 0o755)
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(n.Path), ".olivares-node-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(n.Content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), n.Path); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// createIn is create in the directory n.In names, reached with no link in any of its names
// and only when it is the directory the caller judged: every name is made through that
// descriptor, so a directory swapped in after the check gets nothing.
func createIn(n Node) error {
	if filepath.Dir(n.Path) != n.In.Path {
		return fmt.Errorf("%w: %s is not an entry of %s", ErrNodeDirectoryChanged, n.Path, n.In.Path)
	}
	dir, err := openNoSymlinks(n.In.Path, unix.O_DIRECTORY)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrNodeDirectoryChanged, n.In.Path, err)
	}
	defer unix.Close(dir)
	var st unix.Stat_t
	if err := unix.Fstat(dir, &st); err != nil || uint64(st.Dev) != n.In.Dev || uint64(st.Ino) != n.In.Ino {
		return fmt.Errorf("%w: %s", ErrNodeDirectoryChanged, n.In.Path)
	}
	name := filepath.Base(n.Path)
	if n.Dir {
		if err := unix.Mkdirat(dir, name, 0o755); err != nil && !errors.Is(err, unix.EEXIST) {
			return err
		}
		return nil
	}
	tmp := ".olivares-node-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	fd, err := unix.Openat(dir, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Unlinkat(dir, tmp, 0) }()
	f := os.NewFile(uintptr(fd), tmp)
	if _, err := f.WriteString(n.Content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := unix.Linkat(dir, tmp, dir, name, 0); err != nil && !errors.Is(err, unix.EEXIST) {
		return err
	}
	return nil
}

// IsMountsProbe reports whether args are the helper's namespace probe: the flag
// and the empty directory the probe may mount.
func IsMountsProbe(args []string) bool {
	return len(args) == 2 && (args[0] == mountsProbeArg || args[0] == mountsHideProbeArg || args[0] == mountsRecursiveProbeArg)
}

// probeArgs are the probe's helper arguments for dir; hide adds the cover.
func probeArgs(dir string, hide bool) []string {
	if hide {
		return []string{mountsHideProbeArg, dir}
	}
	return []string{mountsProbeArg, dir}
}

// probeLayer is what the probe named by args mounts on its directory. When hide is set,
// it exercises the full isolation sequence (tmpfs root, kept bind, per-mount read-only
// remount) as well as read-only bind and empty tmpfs cover so any seccomp or AppArmor
// mismatch surfaces here as ErrMountsUnavailable instead of failing a real launch.
func probeLayer(args []string) Mounts {
	if args[0] == mountsHideProbeArg {
		keep := filepath.Join(args[1], "keep")
		return Mounts{
			Isolate:  []DirIsolate{{Root: args[1], Keep: keep}},
			ReadOnly: []string{keep},
			Hide:     []string{keep},
		}
	}
	return Mounts{ReadOnly: []string{args[1]}}
}

// RunMountsProbe does what a real run does, on the directory the probe names:
// make the mount namespace private, bind the directory, remount it read-only and,
// where the host has a user manager to cover, cover it with an empty filesystem. A
// host that refuses any step refuses the probe, so a run that passes it can mount.
func RunMountsProbe(args []string) int {
	if args[0] == mountsRecursiveProbeArg {
		// A read-only path with a mount inside it: the whole tree, by mount_setattr alone.
		err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, "")
		if err == nil {
			err = bindReadOnly(args[1], true)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 126
		}
		return 0
	}
	if err := applyMounts(probeLayer(args)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 126
	}
	return 0
}

// ConsumeMounts applies the mount layer WrapMounts put in front of a helper's
// arguments and returns the arguments that follow it. Arguments without the
// layer come back unchanged, so the first stage that still holds the
// capability (the network supervisor or the filesystem helper) can call it.
func ConsumeMounts(args []string) ([]string, error) {
	if len(args) == 0 || args[0] != mountsArg {
		return args, nil
	}
	var m Mounts
	if len(args) < 2 {
		return nil, errors.New("mount layer: no payload")
	}
	if err := json.Unmarshal([]byte(args[1]), &m); err != nil {
		return nil, fmt.Errorf("mount layer: invalid payload: %w", err)
	}
	if err := applyMounts(m); err != nil {
		return nil, fmt.Errorf("mount layer: %w", err)
	}
	if err := dropSysAdmin(); err != nil {
		return nil, fmt.Errorf("mount layer: %w", err)
	}
	return args[2:], nil
}

func applyMounts(m Mounts) error {
	// A bind mount must not propagate to the host's mount namespace.
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("make the mount namespace private: %w", err)
	}
	for _, iso := range m.Isolate {
		if err := isolateDir(iso); err != nil {
			return err
		}
	}
	for _, path := range m.Pin {
		if err := bindOnto(path, false); err != nil {
			return err
		}
	}
	for _, path := range m.ReadOnly {
		if err := bindOnto(path, true); err != nil {
			return err
		}
	}
	for _, root := range m.ReadOnlyFiles {
		if err := bindTreeFiles(root); err != nil {
			return err
		}
	}
	for _, path := range m.Hide {
		if err := hide(path); err != nil {
			return err
		}
	}
	for _, c := range m.Copies {
		if err := coverWithCopies(c); err != nil {
			return err
		}
	}
	return nil
}

// coverWithCopies covers the directory c.Path with a tmpfs of the child's own, writes c's
// files into it (the child's user owns them, 0644) and makes it read-only. Like hide it
// mounts through /proc/self/fd on the node it holds, then writes through the new mount.
func coverWithCopies(c DirCopy) error {
	node, err := openNode(c.Path)
	if err != nil {
		return err
	}
	defer unix.Close(node)
	target := fmt.Sprintf("/proc/self/fd/%d", node)
	flags := uintptr(unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC)
	if err := unix.Mount("tmpfs", target, "tmpfs", flags, "size=1m,mode=0755"); err != nil {
		return fmt.Errorf("cover %s: %w", c.Path, err)
	}
	dir, err := unix.Open(c.Path, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("cover %s: %w", c.Path, err)
	}
	defer unix.Close(dir)
	for _, f := range c.Files {
		fd, err := unix.Openat(dir, f.Name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
		if err != nil {
			return fmt.Errorf("cover %s: %s: %w", c.Path, f.Name, err)
		}
		_, werr := unix.Write(fd, f.Content)
		cerr := unix.Close(fd)
		if werr != nil || cerr != nil {
			return fmt.Errorf("cover %s: %s: %w", c.Path, f.Name, errors.Join(werr, cerr))
		}
	}
	// Per-mount read-only remount (MS_BIND|MS_REMOUNT), not a superblock remount:
	// the shipped container seccomp profile admits bind remounts and denies plain
	// filesystem remounts.
	if err := unix.Mount("", c.Path, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY|flags, ""); err != nil {
		return fmt.Errorf("cover %s read-only: %w", c.Path, err)
	}
	return nil
}

// hide covers the directory at path with an empty read-only tmpfs. Like bindOnto it
// holds the node by descriptor and mounts through /proc/self/fd.
func hide(path string) error {
	node, err := openNode(path)
	if err != nil {
		return err
	}
	defer unix.Close(node)
	if err := unix.Mount("tmpfs", fmt.Sprintf("/proc/self/fd/%d", node), "tmpfs", unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=4k,mode=0555"); err != nil {
		return fmt.Errorf("hide %s: %w", path, err)
	}
	return nil
}

// isolateDir covers iso.Root with a fresh tmpfs so sibling entries under iso.Root do not exist
// in the child's mount namespace. When iso.Keep is set, only iso.Keep is bind-mounted back at
// its canonical path using a descriptor opened before iso.Root was covered.
func isolateDir(iso DirIsolate) error {
	if iso.Keep == "" {
		return hide(iso.Root)
	}
	rootClean, keepClean := filepath.Clean(iso.Root), filepath.Clean(iso.Keep)
	rel, err := filepath.Rel(rootClean, keepClean)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("isolate %s: keep %s is not inside root", iso.Root, iso.Keep)
	}
	keepFD, err := openNode(keepClean)
	if err != nil {
		return err
	}
	defer unix.Close(keepFD)
	rootFD, err := openNode(rootClean)
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	cwd, cwdErr := os.Getwd()
	flags := uintptr(unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC)
	if err := unix.Mount("tmpfs", fmt.Sprintf("/proc/self/fd/%d", rootFD), "tmpfs", flags, "size=64k,mode=0700"); err != nil {
		return fmt.Errorf("isolate %s: %w", rootClean, err)
	}
	curFD, err := unix.Open(rootClean, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("isolate %s: open tmpfs root: %w", rootClean, err)
	}
	opened := []int{curFD}
	defer func() {
		for i := len(opened) - 1; i >= 0; i-- {
			_ = unix.Close(opened[i])
		}
	}()
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if err := unix.Mkdirat(curFD, part, 0o700); err != nil {
			return fmt.Errorf("isolate %s: mkdir %s: %w", rootClean, part, err)
		}
		nextFD, err := unix.Openat(curFD, part, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return fmt.Errorf("isolate %s: open %s: %w", rootClean, part, err)
		}
		opened = append(opened, nextFD)
		curFD = nextFD
	}
	if err := unix.Mount(fmt.Sprintf("/proc/self/fd/%d", keepFD), fmt.Sprintf("/proc/self/fd/%d", curFD), "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return fmt.Errorf("isolate %s: bind %s: %w", rootClean, keepClean, err)
	}
	for i := len(opened) - 2; i >= 0; i-- {
		if err := unix.Fchmod(opened[i], 0o555); err != nil {
			return fmt.Errorf("isolate %s: chmod tmpfs parent: %w", rootClean, err)
		}
	}
	// Per-mount read-only remount (MS_BIND|MS_REMOUNT), not a superblock remount:
	// the shipped container seccomp profile admits bind remounts and denies plain
	// filesystem remounts.
	if err := unix.Mount("", rootClean, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY|flags, ""); err != nil {
		return fmt.Errorf("isolate %s read-only: %w", rootClean, err)
	}
	if cwdErr == nil && (cwd == keepClean || contains(keepClean, cwd)) {
		if err := unix.Chdir(cwd); err != nil {
			return fmt.Errorf("isolate %s: chdir %s: %w", rootClean, cwd, err)
		}
	}
	return nil
}

// bindOnto binds the directory or file at path onto itself, read-only when asked.
// It holds the node by descriptor (never a symlink) and mounts through
// /proc/self/fd, so a path swapped after the check is not the one mounted.
func bindOnto(path string, readOnly bool) error {
	if readOnly {
		return bindReadOnly(path, false)
	}
	node, err := openNode(path)
	if err != nil {
		return err
	}
	defer unix.Close(node)
	held := fmt.Sprintf("/proc/self/fd/%d", node)
	if err := unix.Mount(held, held, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind %s: %w", path, err)
	}
	return nil
}

// treeFiles lists the regular files beneath root (root itself when it is one), links not
// followed and mounts inside it crossed, and says whether there are more than limit.
func treeFiles(root string, limit int) (files []string, over bool, err error) {
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			if len(files) == limit {
				over = true
				return filepath.SkipAll
			}
			files = append(files, path)
		}
		return nil
	})
	return files, over, err
}

// bindTreeFiles binds every regular file beneath root read-only onto itself (Mounts.ReadOnlyFiles),
// or root whole when it holds more than ReadOnlyFilesLimit of them.
func bindTreeFiles(root string) error {
	files, over, err := treeFiles(root, ReadOnlyFilesLimit)
	if err != nil {
		return fmt.Errorf("list the files of %s: %w", root, err)
	}
	if over {
		return bindReadOnly(root, false)
	}
	for _, file := range files {
		if err := bindFileReadOnly(file); err != nil {
			return err
		}
	}
	return nil
}

// bindFileReadOnly binds the regular file at path read-only onto itself. A file has nothing
// mounted inside it, so a remount of its own bind suffices on every kernel; the result is
// checked from the path.
func bindFileReadOnly(path string) error {
	node, err := openNode(path)
	if err != nil {
		return err
	}
	defer unix.Close(node)
	var st unix.Stat_t
	if err := unix.Fstat(node, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("bind %s read-only: it is no longer a regular file", path)
	}
	held := fmt.Sprintf("/proc/self/fd/%d", node)
	if err := unix.Mount(held, held, "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("bind %s: %w", path, err)
	}
	top, err := openNode(path)
	if err != nil {
		return err
	}
	defer unix.Close(top)
	below, err := nodeID(node)
	if err != nil {
		return fmt.Errorf("identify %s: %w", path, err)
	}
	above, err := nodeID(top)
	if err != nil {
		return fmt.Errorf("identify %s: %w", path, err)
	}
	if below.ino != above.ino || below.mount == above.mount {
		return fmt.Errorf("bind %s: the new mount is not the one the path reaches", path)
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(top, &fs); err != nil {
		return fmt.Errorf("read the mount flags of %s: %w", path, err)
	}
	target := fmt.Sprintf("/proc/self/fd/%d", top)
	if err := unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|lockedFlags(uint64(fs.Flags)), ""); err != nil {
		return fmt.Errorf("make %s read-only: %w", path, err)
	}
	if !readOnlyMount(path) {
		return fmt.Errorf("%s is still writable after its read-only bind", path)
	}
	return nil
}

// SealedKept reports whether nothing can write or truncate the files beneath path: path is on a
// read-only mount with everything mounted inside it (ReadOnlyMounted), or every regular file
// beneath it is (Mounts.ReadOnlyFiles).
func SealedKept(path string) bool {
	if ReadOnlyMounted(path) {
		return true
	}
	files, over, err := treeFiles(path, ReadOnlyFilesLimit)
	if err != nil || over {
		return false
	}
	for _, file := range files {
		if !readOnlyMount(file) {
			return false
		}
	}
	return true
}

// mountSetattr is mount_setattr(2) (Linux 5.12); a test replaces it to stand for a host without it.
var mountSetattr = unix.MountSetattr

// bindReadOnly binds path onto itself with everything mounted inside it, so nothing in it is
// hidden, and makes every one of those mounts read-only. mount_setattr does that for the whole
// tree at once. Without it (an older kernel, or a sandbox that refuses it), a tree with no mount
// inside it is made read-only by a remount of its own, and one with a mount inside it is refused:
// that mount would stay writable. strict refuses without mount_setattr in any case (the probe).
// The result is checked: every mount of the tree must read as read-only.
func bindReadOnly(path string, strict bool) error {
	node, err := openNode(path)
	if err != nil {
		return err
	}
	defer unix.Close(node)
	held := fmt.Sprintf("/proc/self/fd/%d", node)
	if err := unix.Mount(held, held, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
		return fmt.Errorf("bind %s: %w", path, err)
	}
	// The descriptor still names the mount below. Reopen the path to reach the
	// new one, and refuse to change anything that is not a mount of its own:
	// that would make the whole filesystem read-only.
	top, err := openNode(path)
	if err != nil {
		return err
	}
	defer unix.Close(top)
	below, err := nodeID(node)
	if err != nil {
		return fmt.Errorf("identify %s: %w", path, err)
	}
	above, err := nodeID(top)
	if err != nil {
		return fmt.Errorf("identify %s: %w", path, err)
	}
	if below.ino != above.ino || below.mount == above.mount {
		return fmt.Errorf("bind %s: the new mount is not the one the path reaches", path)
	}
	attr := unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY}
	if serr := mountSetattr(top, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &attr); serr != nil {
		if strict {
			return fmt.Errorf("make %s read-only with mount_setattr (Linux 5.12): %w", path, serr)
		}
		nested, err := mountsUnder(path)
		if err != nil {
			return fmt.Errorf("read the mounts inside %s: %w", path, err)
		}
		if len(nested) != 0 {
			return fmt.Errorf("%s has a mount inside it (%s), which cannot be made read-only without mount_setattr (Linux 5.12): %w", path, nested[0], serr)
		}
		var fs unix.Statfs_t
		if err := unix.Fstatfs(top, &fs); err != nil {
			return fmt.Errorf("read the mount flags of %s: %w", path, err)
		}
		flags := lockedFlags(uint64(fs.Flags))
		target := fmt.Sprintf("/proc/self/fd/%d", top)
		if err := unix.Mount("", target, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|flags, ""); err != nil {
			return fmt.Errorf("make %s read-only: %w", path, err)
		}
	}
	if !ReadOnlyMounted(path) {
		return fmt.Errorf("%s, or a mount inside it, is still writable after its read-only bind", path)
	}
	return nil
}

func openNode(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, fmt.Errorf("guard %s: %w", path, err)
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("guard %s: %w", path, err)
	}
	if kind := st.Mode & unix.S_IFMT; kind != unix.S_IFDIR && kind != unix.S_IFREG {
		_ = unix.Close(fd)
		return -1, fmt.Errorf("guard %s: not a directory or a regular file", path)
	}
	return fd, nil
}

type nodeIdentity struct {
	ino   uint64
	mount uint64
}

func nodeID(fd int) (nodeIdentity, error) {
	var stx unix.Statx_t
	if err := unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_INO|unix.STATX_MNT_ID, &stx); err != nil {
		return nodeIdentity{}, err
	}
	if stx.Mask&unix.STATX_MNT_ID == 0 {
		return nodeIdentity{}, errors.New("this kernel does not report mount identifiers")
	}
	return nodeIdentity{ino: stx.Ino, mount: stx.Mnt_id}, nil
}

// lockedFlags are the mount flags a mount made in a user namespace must keep as
// its parent had them. statfs reports them as ST_* values, which are the MS_*
// values for all but relatime.
func lockedFlags(statfs uint64) uintptr {
	var flags uintptr
	for st, ms := range map[uint64]uintptr{
		unix.ST_NOSUID:     unix.MS_NOSUID,
		unix.ST_NODEV:      unix.MS_NODEV,
		unix.ST_NOEXEC:     unix.MS_NOEXEC,
		unix.ST_NOATIME:    unix.MS_NOATIME,
		unix.ST_NODIRATIME: unix.MS_NODIRATIME,
		unix.ST_RELATIME:   unix.MS_RELATIME,
	} {
		if statfs&st != 0 {
			flags |= ms
		}
	}
	if flags&(unix.MS_NOATIME|unix.MS_RELATIME) == 0 {
		// A strictatime mount: without this the kernel remounts it as relatime,
		// which differs from the locked flag and is refused.
		flags |= unix.MS_STRICTATIME
	}
	return flags
}

// dropSysAdmin removes CAP_SYS_ADMIN from the process once the mounts are made:
// what stays (the network supervisor, which serves requests the tool feeds it)
// must not be able to undo them. Capabilities are per thread, so it asks the
// runtime to change them on every thread; a build that links cgo cannot, and
// then only the calling thread is changed.
// ponytail: with cgo the supervisor's other threads keep it, and nothing the tool
// can reach uses them; the engine release is static. Revisit if that changes.
func dropSysAdmin() error {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		return fmt.Errorf("read capabilities: %w", err)
	}
	bit := uint32(1) << unix.CAP_SYS_ADMIN
	data[0].Effective &^= bit
	data[0].Permitted &^= bit
	data[0].Inheritable &^= bit
	_, _, errno := syscall.AllThreadsSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&header)), uintptr(unsafe.Pointer(&data[0])), 0)
	switch errno {
	case 0:
		return nil
	case syscall.ENOTSUP:
		return unix.Capset(&header, &data[0])
	}
	return fmt.Errorf("drop CAP_SYS_ADMIN: %w", errno)
}
