// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package confine applies an explicit child-process filesystem policy. It adds
// no roots, devices or resource limits: those decisions belong to the caller.
// Linux uses the engine's re-exec helper, Landlock and no_new_privs, and clears
// the child's capability sets; it empties the bounding set only when the helper
// holds CAP_SETPCAP (DropCapabilities). It does not restrict network access or
// install seccomp unless Offline is requested.
package confine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// HelperArg selects the engine's confinement helper before normal startup.
const HelperArg = "__olivares_confine"

const policyArg = "--policy-v1"

// A distinct marker makes an older on-disk engine refuse an offline launch,
// rather than ignore a JSON field it does not understand after an upgrade.
const offlinePolicyArg = "--offline-policy-v1"

// noUnixSocketsArg, after the mount layer and before the policy (DenyUnixSockets), has the helper
// start the program unable to make a unix socket. A helper that predates it refuses the argument,
// never ignores it.
const noUnixSocketsArg = "--no-unix-sockets-v1"

// maxHelperFD bounds the descriptor numbers a payload names: the engine passes a handful
// after the caller's own, and the kernel truncates a larger number to another descriptor.
const maxHelperFD = 1024

// Policy grants only the paths and devices explicitly supplied by a caller.
// Sealed paths cannot overlap any writable grant; Protect paths are carved out
// of directory grants. Limits is optional and never supplied by the mechanism.
// NoDelete folders are writable without the rights to remove, rename or move a
// name: the child may create and change entries and never lose one. Like Sealed
// paths they cannot overlap a writable grant, which would give the rights back.
// KeepWritable names the one kind of exception: a path inside a NoDelete folder that
// keeps the full write rights (a Git directory, which Git rewrites by renaming a lock
// file over the index). It must lie strictly inside a NoDelete folder: the folder
// itself would give every right back.
type Policy struct {
	// Offline denies sockets, namespace entry and descriptor theft in the child.
	Offline bool `json:",omitempty"`
	// NoUnixSockets leaves the child unable to make a unix socket (DenyUnixSockets). The helper
	// sets it from its own argument; a payload never carries it.
	NoUnixSockets                                                bool `json:"-"`
	ReadWrite, ReadOnly, Protect, Sealed, NoDelete, KeepWritable []string
	// ReadFiles are files the child may read, each one a regular file of its own that the caller
	// already checked (ReadFileOf). Unlike a ReadOnly path, which may be a folder or a link, each is
	// opened again when the grant is made, and the launch is refused unless the path still leads,
	// with no link, to that same file.
	ReadFiles []ReadFile
	// SealedFiles are borrowed canonical directory handles; the caller closes them after launch.
	SealedFiles []*os.File `json:"-"`
	// SealedByMounts says the caller binds every Sealed path and SealedFiles directory read-only in
	// the child's mount namespace (Mounts.ReadOnly), which keeps their files from truncation where
	// Landlock cannot (ABI 1 and 2). The helper does not take it on trust: where the child starts,
	// after its mounts, each must be on a read-only mount, or the child is not started.
	SealedByMounts bool `json:",omitempty"`
	// SealedFileTrees are the Sealed paths whose files the caller binds one by one
	// (Mounts.ReadOnlyFiles) rather than whole: a session's own skills trees, which the engine
	// wrote before the launch. Each must then have every regular file on a read-only mount.
	SealedFileTrees []string `json:",omitempty"`
	Devices         []Device
	Limits          *Limits
	// Ready is an optional inherited launch handshake. It receives a positive
	// marker only after confinement is installed, then closes on successful exec.
	Ready *os.File `json:"-"`
	// Folder is the child's working folder, a borrowed directory handle the caller holds
	// since it judged the folder, named by its canonical path. Where ReadWrite, NoDelete or
	// ReadOnly names that path, the grant is made through the handle, never by resolving
	// the name again, and the program starts in the held folder. The caller closes it after
	// launch.
	Folder *os.File `json:"-"`
	// ExecDomain is the SELinux domain the program's exec enters under the Olivares Server policy:
	// TerminalDomain for a person's shell, ModelServerDomain for a model server. Empty leaves the exec to the policy's own transitions, and
	// a domain the helper may not name is refused. Off that policy it changes nothing.
	ExecDomain string `json:",omitempty"`
	// Guarded are paths the mount layer binds read-only, and Pinned are directories it binds
	// onto themselves so that they cannot be moved away, that lie inside Folder or inside one
	// of JudgedDirs (WrapMounts records them). The layer places its mounts by name, while the
	// program's folder and the judged directories are reached by what they are. So once the
	// helper holds such a directory, each of these, named from it with no link, must be what
	// the layer makes of it: read-only there, or the root of a mount of its own. Otherwise
	// the program is not started.
	Guarded []string `json:",omitempty"`
	Pinned  []string `json:",omitempty"`
	// JudgedDirs are directories the caller judged, each by the path where it really is and
	// the identity it had then (ReadFileOf). A ReadWrite or ReadOnly path that is one of them
	// is opened again when the grant is made, with no link in any of its names, and granted
	// through that descriptor only when it is still that directory; otherwise the launch is
	// refused. Without this a named path is granted where its name leads at that moment.
	JudgedDirs []ReadFile `json:",omitempty"`
	// OwnTemp are the directories (/tmp, /var/tmp) where the child's process init mounts a tmpfs of
	// the launch's own, named OwnTempSource in the mount table (PrivateTemp.Own). The helper grants
	// each one read-write only where, in its own mount namespace, the directory at that path is the
	// root of a tmpfs of that name with nothing mounted under it; anywhere else (a child the host
	// gives no private view of processes, which keeps the server's /tmp) it grants nothing there.
	OwnTemp       []string `json:",omitempty"`
	OwnTempSource string   `json:",omitempty"`
	// ManagedToolsRoot is the configured root directory that owns Olivares-managed tool
	// installations (<root>/<driver>/<release-or-staging>/bin/<program>). Only launchers
	// residing under this root without symlinks are unwrapped by ResolveManagedLauncher.
	// Empty disables managed launcher unwrapping.
	ManagedToolsRoot string `json:",omitempty"`
	// RefuseLauncherMismatch makes the helper refuse launch when an Olivares-written
	// launcher under ManagedToolsRoot points to an unrecognized vendor script, instead of
	// falling back to the original script.
	RefuseLauncherMismatch bool `json:",omitempty"`
	// WithoutRestReadOnly leaves out KeepRestReadOnly, which every other child gets: a server
	// plugin, which an administrator installs and the engine starts on hosts without namespaces.
	WithoutRestReadOnly bool `json:"-"`
	// HandedFiles is how many of cmd.ExtraFiles, from the first, the caller hands to the program itself:
	// its descriptors 3 and on. Every other descriptor is closed when the program starts.
	HandedFiles int `json:",omitempty"`
}

// handed are the descriptors HandedFiles names.
func (p Policy) handed() []int {
	var fds []int
	for i := range p.HandedFiles {
		fds = append(fds, 3+i)
	}
	return fds
}

// ReadFile is a file the caller checked: the path where it really is, and the device and inode it
// had when it was checked. A file with another identity at that path is not granted.
type ReadFile struct {
	Path     string
	Dev, Ino uint64
}

// Device grants file rights without implicitly granting execute or ioctl.
type Device struct {
	Path                  string
	Write, Execute, IOCTL bool
}

// Limits lowers the child's core/file size ceilings and adds Nice to its nice
// value. It never raises an existing limit and imposes no memory ceiling.
type Limits struct {
	CoreSize, FileSize uint64
	Nice               int
}

type Mode string

const (
	ModeLandlock Mode = "landlock"
	ModeNone     Mode = "none"
)

// State reports host support, rather than whether a child has already entered
// its Landlock domain.
type State struct {
	Mode   Mode
	ABI    int
	Reason string
}

func (s State) String() string {
	if s.Mode == ModeLandlock {
		return fmt.Sprintf("landlock (ABI %d)", s.ABI)
	}
	return "none: " + s.Reason
}

// addReason adds limit to what the child runs without.
func (s *State) addReason(limit string) {
	if s.Reason != "" && limit != "" {
		s.Reason += "; "
	}
	s.Reason += limit
}

func Probe() State { return probe() }

type request struct {
	Policy  Policy
	Program string
	Handles []directoryHandle `json:",omitempty"`
	// Folder is the descriptor the helper inherits Policy.Folder on, after the sealed handles.
	Folder *directoryHandle `json:",omitempty"`
	// ReadyFD is the descriptor the helper inherits Policy.Ready on, after the other handles.
	ReadyFD int `json:",omitempty"`
}

type directoryHandle struct {
	FD   int
	Path string
}

// IsExplicitPolicy distinguishes the shared helper payload from the published
// session helper's legacy four-field flags.
func IsExplicitPolicy(args []string) bool {
	return len(args) > 0 && (args[0] == policyArg || args[0] == offlinePolicyArg)
}

// IsWrapped reports whether Wrap replaced cmd's executable with the helper. A mount layer
// WrapMounts put in front of the policy (the user manager hidden from a plugin), and the socket
// filter DenyUnixSockets put after it, are looked through: the arguments that follow are Wrap's.
func IsWrapped(cmd *exec.Cmd) bool {
	if len(cmd.Args) < 3 || cmd.Args[1] != HelperArg {
		return false
	}
	args := cmd.Args[2:]
	if args[0] == mountsArg && len(args) > 2 {
		args = args[2:]
	}
	args, _ = ConsumeNoUnixSockets(args)
	return IsExplicitPolicy(args)
}

// DenyUnixSockets makes cmd, a confinement helper command (Wrap's, or one the session helper
// runs), start its program unable to make a unix socket: socket(2) and socketpair(2) for AF_UNIX
// are refused with EPERM, and so are io_uring, which makes sockets without either call, and
// pidfd_getfd, which takes one from another process. Landlock does not govern connect(2) to a
// socket at a path, so a child that needs none is kept from every one this way. The argument goes
// after a mount layer, which the first stage holding the capability consumes, and before the
// policy. A child in a network boundary needs none of it: the boundary's filter refuses more.
func DenyUnixSockets(cmd *exec.Cmd) error {
	if cmd == nil || len(cmd.Args) < 3 || cmd.Args[1] != HelperArg {
		return errors.New("confine: a socket filter applies to the confinement helper command")
	}
	at := 2
	if cmd.Args[2] == mountsArg && len(cmd.Args) > 4 {
		at = 4
	}
	if cmd.Args[at] == noUnixSocketsArg {
		return nil
	}
	cmd.Args = append(append(slices.Clone(cmd.Args[:at]), noUnixSocketsArg), cmd.Args[at:]...)
	return nil
}

// ConsumeNoUnixSockets takes DenyUnixSockets's argument from the front of a helper's arguments,
// once its mount layer is consumed, and reports whether it was there.
func ConsumeNoUnixSockets(args []string) ([]string, bool) {
	if len(args) > 0 && args[0] == noUnixSocketsArg {
		return args[1:], true
	}
	return args, false
}

// WithNoUnixSockets is args with DenyUnixSockets's argument in front: a stage that consumed it
// hands it on to the explicit policy's helper (RunHelperWithReady).
func WithNoUnixSockets(args []string) []string {
	return append([]string{noUnixSocketsArg}, args...)
}

// Wrap preserves the caller's environment, directory, streams, cancellation
// and native credentials/cgroup settings. Borrowed sealed handles are appended
// to ExtraFiles; existing descriptor positions stay intact. Unsupported hosts
// leave cmd unchanged and say why.
func Wrap(cmd *exec.Cmd, p Policy) (State, error) {
	state := Probe()
	if err := p.validateHeldABI(state); err != nil {
		return state, err
	}
	if state.Mode != ModeLandlock {
		return state, nil
	}
	if err := p.validate(); err != nil {
		return state, err
	}
	self, err := SelfImage()
	if err != nil {
		return state, fmt.Errorf("confine: locate the engine binary: %w", err)
	}
	req := request{Policy: p, Program: cmd.Path}
	next := 3 + len(cmd.ExtraFiles)
	for _, file := range p.SealedFiles {
		req.Handles = append(req.Handles, directoryHandle{FD: next, Path: file.Name()})
		next++
	}
	if p.Folder != nil {
		req.Folder = &directoryHandle{FD: next, Path: p.Folder.Name()}
		next++
	}
	if p.Ready != nil {
		req.ReadyFD = next
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return state, err
	}
	marker := policyArg
	if p.Offline {
		marker = offlinePolicyArg
	}
	argv := append([]string{self, HelperArg, marker, string(payload), "--"}, cmd.Args...)
	program, args, files := cmd.Path, cmd.Args, cmd.ExtraFiles
	cmd.Path, cmd.Args = self, argv
	cmd.ExtraFiles = append(cmd.ExtraFiles, p.SealedFiles...)
	if p.Folder != nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, p.Folder)
	}
	if p.Ready != nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, p.Ready)
	}
	if !p.WithoutRestReadOnly && !p.changesNothing() {
		limit, err := KeepRestReadOnly(cmd, p)
		if err != nil {
			cmd.Path, cmd.Args, cmd.ExtraFiles = program, args, files
			return state, err
		}
		state.addReason(limit)
	}
	return state, nil
}

// decodeExplicit reads an explicit policy's arguments, once the mount layer and the socket filter
// in front of them are taken: the marker, the payload, "--" and the program's argv. strict also
// refuses a field of the payload that this binary does not know (CheckHelperArgs), where the
// helper reads the payload as encoding/json does.
func decodeExplicit(args []string, strict bool) (request, error) {
	var req request
	if len(args) < 4 || !IsExplicitPolicy(args) || args[2] != "--" {
		return req, errors.New("invalid explicit confinement payload")
	}
	if err := decodeJSON(args[1], &req, strict); err != nil {
		return req, err
	}
	if args[0] == offlinePolicyArg {
		req.Policy.Offline = true
	}
	return req, nil
}

// decodeJSON is json.Unmarshal, and with strict a field the value has no place for is refused.
func decodeJSON(payload string, v any, strict bool) error {
	if !strict {
		return json.Unmarshal([]byte(payload), v)
	}
	dec := json.NewDecoder(strings.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("invalid character after the top-level value")
	}
	return nil
}

// RunHelper applies the explicit policy and execs the original program path.
// A return means the program never ran; successful confinement does not return.
func RunHelper(args []string) int {
	return RunHelperWithReady(args, nil)
}

// RunHelperWithReady preserves the launch handshake through the explicit helper.
func RunHelperWithReady(args []string, ready *os.File) int {
	if IsMountsProbe(args) {
		return RunMountsProbe(args)
	}
	if IsProcessViewProbe(args) {
		return RunProcessViewProbe()
	}
	var req request
	// A plugin jail's mount layer (the engine user's user manager hidden from it) comes
	// before the policy, as in the session helper; arguments without one come back as they were.
	args, err := ConsumeMounts(args)
	args, noUnixSockets := ConsumeNoUnixSockets(args)
	if err == nil {
		if req, err = decodeExplicit(args, false); err == nil {
			req.Policy.NoUnixSockets = noUnixSockets
			if req.ReadyFD > maxHelperFD {
				err = errors.New("invalid ready descriptor")
			} else if req.ReadyFD >= 3 {
				adopted := os.NewFile(uintptr(req.ReadyFD), "confine-ready")
				if ready == nil {
					ready = adopted
				} else {
					// The stage in front (the network supervisor) gave its own ready, the
					// one Exec marks close-on-exec: the payload's would reach the program,
					// which could forge "ready" on the caller's handshake. Closed, the
					// caller reads the end of its pipe as a refusal.
					_ = adopted.Close()
				}
			}
			req.Policy.Ready = ready
			for _, handle := range req.Handles {
				if handle.FD < 3 || handle.FD > maxHelperFD {
					err = errors.New("invalid sealed directory handle")
					break
				}
				req.Policy.SealedFiles = append(req.Policy.SealedFiles, os.NewFile(uintptr(handle.FD), handle.Path))
			}
			if err == nil && req.Folder != nil {
				if req.Folder.FD < 3 || req.Folder.FD > maxHelperFD {
					err = errors.New("invalid working folder handle")
				} else {
					req.Policy.Folder = os.NewFile(uintptr(req.Folder.FD), req.Folder.Path)
				}
			}
			if err == nil {
				err = Exec(req.Policy, req.Program, args[3:])
			}
		}
	}
	if why := ReleaseMismatch(); why != "" {
		err = fmt.Errorf("%w; %s", err, why)
	}
	if ready != nil {
		_, _ = fmt.Fprintln(ready, "filesystem confinement failed:", err)
	}
	fmt.Fprintln(os.Stderr, "olivares: the program was not started because it could not be confined:", err)
	return 126
}

// Exec enters the caller's domain and replaces the helper with program. The
// program path and argv are separate so argv[0] retains the caller's value.
func Exec(p Policy, program string, argv []string) error {
	if program == "" || len(argv) == 0 {
		return errors.New("confine: a program path and argv are required")
	}
	if err := p.validate(); err != nil {
		return err
	}
	return restrictAndExec(p, program, argv)
}

func (p Policy) validate() error {
	if p.ExecDomain != "" && !slices.Contains(helperDomains, p.ExecDomain) {
		return fmt.Errorf("confine: %q is not a domain the helper may enter", p.ExecDomain)
	}
	if p.ManagedToolsRoot != "" {
		if !filepath.IsAbs(p.ManagedToolsRoot) || filepath.Clean(p.ManagedToolsRoot) != p.ManagedToolsRoot || strings.ContainsRune(p.ManagedToolsRoot, 0) {
			return fmt.Errorf("confine: managed tools root %q must be a clean absolute path", p.ManagedToolsRoot)
		}
	}
	readFiles := make([]string, 0, len(p.ReadFiles)+len(p.JudgedDirs))
	for _, file := range p.ReadFiles {
		readFiles = append(readFiles, file.Path)
	}
	for _, dir := range p.JudgedDirs {
		readFiles = append(readFiles, dir.Path)
	}
	for _, group := range [][]string{p.ReadWrite, p.ReadOnly, readFiles, p.Protect, p.Sealed, p.NoDelete, p.KeepWritable} {
		for _, path := range group {
			if !filepath.IsAbs(path) {
				return fmt.Errorf("confine: %q is not an absolute path", path)
			}
		}
	}
	writable := append([]string{}, p.ReadWrite...)
	for _, device := range p.Devices {
		if !filepath.IsAbs(device.Path) {
			return fmt.Errorf("confine: %q is not an absolute path", device.Path)
		}
		if device.Write {
			writable = append(writable, device.Path)
		}
	}
	if p.Limits != nil && (p.Limits.Nice < 0 || p.Limits.Nice > 19) {
		return errors.New("confine: nice increment must be between 0 and 19")
	}
	if p.Folder != nil {
		if err := ValidateFolderHandle(p.Folder); err != nil {
			return err
		}
	}
	sealedPaths := append([]string{}, p.Sealed...)
	for _, file := range p.SealedFiles {
		if err := ValidateDirectoryHandle(file); err != nil {
			return err
		}
		sealedPaths = append(sealedPaths, file.Name())
	}
	// A no-delete folder is writable too: a read-only path under it would be changed
	// through it, so it is checked like any writable grant. So is a path it keeps writable.
	for _, sealed := range sealedPaths {
		s := realPath(sealed)
		for _, path := range append(append(append([]string{}, writable...), p.NoDelete...), p.KeepWritable...) {
			w := realPath(path)
			if contains(s, w) || contains(w, s) {
				return fmt.Errorf("confine: the read-only path %q would be writable through %q; the session was not started", sealed, path)
			}
		}
	}
	for _, folder := range p.NoDelete {
		n := realPath(folder)
		for _, path := range writable {
			w := realPath(path)
			if contains(n, w) || contains(w, n) {
				return fmt.Errorf("confine: the no-delete folder %q could delete through %q; the session was not started", folder, path)
			}
		}
	}
	for _, kept := range p.KeepWritable {
		if !slices.ContainsFunc(p.NoDelete, func(folder string) bool {
			f, k := realPath(folder), realPath(kept)
			return f != k && contains(f, k)
		}) {
			return fmt.Errorf("confine: %q is kept writable outside every no-delete folder; the session was not started", kept)
		}
	}
	return nil
}

// changesNothing reports an offline child with no writable filesystem grant, whose seccomp filter
// refuses every call that changes a file (denyNetwork): it needs no read-only mounts. A writable
// device such as /dev/null must not switch that filter off, and does not count.
func (p Policy) changesNothing() bool {
	return p.Offline && len(p.ReadWrite) == 0 && len(p.NoDelete) == 0 && len(p.KeepWritable) == 0 && len(p.OwnTemp) == 0
}

// HostLimitError is a refusal because this host cannot give a child the confinement it needs. Its
// text names the cause in fixed words and may name a path of this server; it holds no argument,
// environment or output of the launch, so the person who started it may be shown it.
type HostLimitError struct {
	Msg   string
	Cause error
}

func (e *HostLimitError) Error() string { return e.Msg }
func (e *HostLimitError) Unwrap() error { return e.Cause }

func (p Policy) validateHeldABI(state State) error {
	if len(p.SealedFiles) > 0 && (state.Mode != ModeLandlock || state.ABI < 3) && (state.Mode != ModeLandlock || !p.SealedByMounts) {
		return &HostLimitError{Msg: "this kernel's Landlock cannot block truncation of existing files in read-only folders, and they are not bound read-only for the session; use a kernel with Landlock ABI 3 or later (Linux 6.2), allow unprivileged user and mount namespaces for the engine, or remove the extra read-only folders"}
	}
	return nil
}

// validateHeldMounted is validateHeldABI where the child starts, after its mounts: where Landlock
// cannot block truncation and the caller binds the sealed paths read-only (SealedByMounts), each
// Sealed path and each SealedFiles directory must be on a read-only mount, the handle's own
// directory, or the child is not started.
func (p Policy) validateHeldMounted(state State) error {
	if !p.SealedByMounts || state.Mode != ModeLandlock || state.ABI >= 3 {
		return p.validateHeldABI(state)
	}
	for _, path := range p.Sealed {
		kept := ReadOnlyMounted(path)
		if slices.Contains(p.SealedFileTrees, path) {
			kept = SealedKept(path)
		}
		if !kept {
			return &HostLimitError{Msg: "the read-only path " + path + " is not bound read-only for the session, and this kernel's Landlock cannot block truncation of its files"}
		}
	}
	for _, file := range p.SealedFiles {
		held, err := file.Stat()
		named, nerr := os.Stat(file.Name())
		if err != nil || nerr != nil || !os.SameFile(held, named) || !ReadOnlyMounted(file.Name()) {
			return &HostLimitError{Msg: "the read-only folder " + file.Name() + " is not bound read-only for the session, and this kernel's Landlock cannot block truncation of its files"}
		}
	}
	return nil
}

func realPath(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return filepath.Clean(path)
}

func contains(dir, path string) bool {
	return dir == path || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// OpenDirectory holds a canonical directory without following symlinks.
func OpenDirectory(path string) (*os.File, error) { return openDirectory(path) }

// ValidateFolderHandle checks a held working folder (Policy.Folder): a directory that is
// still where its name says, so the grant made through it is the folder that was judged.
func ValidateFolderHandle(file *os.File) error {
	if file == nil || !filepath.IsAbs(file.Name()) {
		return errors.New("confine: the working folder needs an absolute named handle")
	}
	info, err := file.Stat()
	if err != nil || !info.IsDir() {
		return errors.New("confine: the held working folder is unavailable")
	}
	if directoryHandleUnchanged(file) != nil {
		return errors.New("confine: the working folder moved since it was checked; the session was not started")
	}
	return nil
}

// ValidateDirectoryHandle checks the held object, without reopening its pathname.
func ValidateDirectoryHandle(file *os.File) error {
	if file == nil || !filepath.IsAbs(file.Name()) {
		return errors.New("confine: a sealed directory needs an absolute named handle")
	}
	info, err := file.Stat()
	if err != nil || !info.IsDir() {
		return errors.New("confine: the validated read-only directory handle is unavailable")
	}
	return directoryHandleUnchanged(file)
}
