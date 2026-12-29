// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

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

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/sdk/gitlayout"
)

// OpenDirectory holds a canonical directory without following changed symlinks.
// The launch resolver closes the returned handle after launch.
func OpenDirectory(path string) (*os.File, error) { return coreconfine.OpenDirectory(path) }

// CommandWithHandles adds borrowed directory grants without changing the published
// four-field Policy or Command. The helper closes its copies before tool execution.
func CommandWithHandles(ctx context.Context, p Policy, files []*os.File, program string, args ...string) (*exec.Cmd, State, error) {
	return CommandWithNoDelete(ctx, p, false, files, nil, program, args...)
}

// CommandWithNoDelete is CommandWithHandles plus folders the child may fill and
// change but never lose a name from: no unlink, rmdir, rename or move out. Like
// the handles it leaves the published Policy alone. The rights it withholds
// exist from Landlock ABI 1, so it needs no newer kernel than confinement does;
// a host that cannot confine refuses the launch. A writable grant over or inside
// a no-delete folder would give the rights back and refuses the launch too.
// The one exception is the Git directory of a folder that is a repository: Git
// rewrites its index by renaming index.lock over it (even git status does, after a
// file's timestamp changed), and a refused rename leaves the lock behind for good.
// That directory keeps the full write rights, so the agent can empty it and destroy
// the repository's history (the directory itself stays: removing it needs the withheld
// rights on the folder); the working files cannot be removed. A linked worktree's Git directories are
// granted by the caller and lie outside the folder.
// required is CommandWithTruncateProtection's strict kernel requirement for p.Sealed.
func CommandWithNoDelete(ctx context.Context, p Policy, required bool, files []*os.File, noDelete []string, program string, args ...string) (*exec.Cmd, State, error) {
	return CommandWithReadFiles(ctx, p, required, files, noDelete, nil, program, args...)
}

// CommandWithReadFiles is CommandWithNoDelete plus files the child may read that the caller
// already checked (a credential broker's result). The helper opens each again when it grants it,
// with no link in any name, and refuses the launch unless it is still that file, regular and of its own:
// the published Policy would grant a link's target. On a host that cannot confine, a launch with
// nothing else to hold runs as before and State says why, since nothing there limits what it reads.
func CommandWithReadFiles(ctx context.Context, p Policy, required bool, files []*os.File, noDelete []string, readFiles []ReadFile, program string, args ...string) (*exec.Cmd, State, error) {
	return CommandInFolder(ctx, p, required, nil, files, noDelete, readFiles, program, args...)
}

// CommandInFolder is CommandWithReadFiles for a child that works in folder, a directory
// handle the caller holds since it judged the folder (OpenDirectory), named by the folder's
// canonical path. The helper grants that path through the handle instead of resolving the
// name again, and starts the program in the held folder, so a folder whose name is swapped
// for a link after the check gives the child nothing the link leads to. The caller closes
// folder after launch. On a host that cannot confine, a launch with nothing else to hold
// runs as before and State says why.
func CommandInFolder(ctx context.Context, p Policy, required bool, folder *os.File, files []*os.File, noDelete []string, readFiles []ReadFile, program string, args ...string) (*exec.Cmd, State, error) {
	return CommandWithExecDomain(ctx, p, required, folder, files, noDelete, readFiles, "", program, args...)
}

// CommandWithExecDomain is CommandInFolder plus the SELinux domain the program's exec enters
// on the Olivares Server (a person's terminal shell: TerminalDomain). The helper names it
// right before that exec, so the engine's own re-execution in front of it keeps the engine's
// domain. Where Landlock confines, a launch that names one goes through the helper. On a host
// that cannot confine it is what CommandInFolder gives there, a plain command whose State says
// why, so the caller's refusal of an unconfined child names the fix; the domain needs the
// helper, and the Olivares Server policy refuses the engine's own exec of a shell. Off that
// policy the domain changes nothing.
func CommandWithExecDomain(ctx context.Context, p Policy, required bool, folder *os.File, files []*os.File, noDelete []string, readFiles []ReadFile, domain, program string, args ...string) (*exec.Cmd, State, error) {
	return CommandWithJudgedDirs(ctx, p, required, folder, nil, files, noDelete, readFiles, domain, program, args...)
}

// CommandWithJudgedDirs is CommandWithExecDomain plus directories the caller judged, each by
// the path where it really is and its identity then (ReadFileOf): a path of the policy that
// is one of them is granted only when it is still that directory, reached with no link, and
// otherwise the launch is refused. A session in a worktree of its own names its
// repository's Git directories so: they lie inside the registered folder, which that
// launch does not work in and so does not hold as its folder.
func CommandWithJudgedDirs(ctx context.Context, p Policy, required bool, folder *os.File, judged []ReadFile, files []*os.File, noDelete []string, readFiles []ReadFile, domain, program string, args ...string) (*exec.Cmd, State, error) {
	if len(files) == 0 && len(noDelete) == 0 && ((folder == nil && len(readFiles) == 0 && len(judged) == 0 && domain == "") || Probe().Mode != ModeLandlock) {
		return CommandWithTruncateProtection(ctx, p, required, program, args...)
	}
	state := Probe()
	if state.Mode != ModeLandlock {
		return nil, state, errors.New(state.Reason)
	}
	// The held read-only folders are sealed as well: on Landlock ABI 1 and 2 they are bound
	// read-only with the sealed paths, by the names they were opened at; the helper checks that
	// each is still the held directory.
	trees, whole := splitSealed(p.Sealed, fileTrees(ctx))
	for _, file := range files {
		whole = append(whole, file.Name())
	}
	bound, unbound := bindsSealed(state, trees, whole)
	state, err := p.validateSealedABI(state, required, bound, unbound)
	if err != nil {
		return nil, state, err
	}
	if len(files) > 0 && unbound != nil {
		// A held read-only folder always needs the protection.
		return nil, state, sealedRefusal(state, unbound)
	}
	if err := p.validate(); err != nil {
		return nil, state, err
	}
	check := p
	// A no-delete folder is writable too: a read-only path under it is not read-only.
	keep := gitDirs(noDelete)
	check.ReadWrite = append(append(append([]string{}, p.ReadWrite...), noDelete...), keep...)
	check.Sealed = append([]string{}, p.Sealed...)
	for _, file := range files {
		if err := coreconfine.ValidateDirectoryHandle(file); err != nil {
			return nil, state, err
		}
		check.Sealed = append(check.Sealed, file.Name())
	}
	if err := check.sealedConflict(defaultWritable()); err != nil {
		return nil, state, err
	}
	devices := devicesOf(ctx)
	if err := checkDevices(devices); err != nil {
		return nil, state, err
	}
	cmd := exec.CommandContext(ctx, program, args...) // #nosec G204 -- the caller's original program/argv, no shell
	if cmd.Err != nil {
		return nil, state, cmd.Err
	}
	if cmd.Path, err = filepath.Abs(cmd.Path); err != nil {
		return nil, state, err
	}
	beside := cmd.Path
	if folder != nil && grantsFolder(p, noDelete, folder.Name()) && contains(folder.Name(), cmd.Path) {
		// A program in the held folder is reached through the folder's own grant, which is made
		// through the handle. Its directory, package tree and library are not granted by name as
		// well: a name in the folder may lead somewhere else by the time the helper grants it.
		beside = ""
	}
	if slices.ContainsFunc(readFiles, func(rf ReadFile) bool { return filepath.Clean(rf.Path) == filepath.Clean(cmd.Path) }) {
		// A program already pinned by (Dev, Ino) in readFiles had its companion directories
		// validated and pinned by the caller. Never re-resolve ProgramReadDirs(cmd.Path) here:
		// a rename->symlink->restore race between caller validation and sessionPolicy would
		// inject an unjudged target directory into q.ReadOnly.
		beside = ""
	}
	q := sessionPolicy(p, beside)
	q.OwnTempSource, q.OwnTemp = ownTempOf(ctx)
	q.Devices = append(q.Devices, deviceRules(devices)...)
	q.Folder = folder
	q.SealedFiles = files
	q.SealedByMounts = bound
	q.SealedFileTrees = trees
	q.ReadFiles = readFiles
	q.JudgedDirs = judged
	q.NoDelete = noDelete
	q.KeepWritable = keep
	q.ExecDomain = domain
	q.ManagedToolsRoot = ManagedToolsRoot(ctx)
	wrapped, err := coreconfine.Wrap(cmd, q)
	if err != nil {
		return nil, state, err
	}
	state = state.lacking(wrapped.Reason)
	hideUserBus(cmd)
	if bound {
		// The helper of a held launch refuses a child whose sealed paths are not bound once the
		// policy says they are, so a bind that cannot be made refuses here, required or not.
		if state, err = bindSealed(cmd, state, trees, whole, true); err != nil {
			return nil, state, err
		}
	}
	return cmd, state, nil
}

// grantsFolder reports whether the policy grants folder, the held folder's canonical path, by
// name: the helper makes that grant through the handle, and it covers what the folder holds.
func grantsFolder(p Policy, noDelete []string, folder string) bool {
	return slices.Contains(p.ReadWrite, folder) || slices.Contains(noDelete, folder) || slices.Contains(p.ReadOnly, folder)
}

// gitDirs is the Git directory inside each folder that is a plain repository.
func gitDirs(folders []string) []string {
	var dirs []string
	for _, folder := range folders {
		if layout, ok := gitlayout.Read(folder); ok && !layout.Linked() {
			dirs = append(dirs, layout.GitDir)
		}
	}
	return dirs
}

// ReadFile is a file the caller checked, by the path where it really is and its identity then.
type ReadFile = coreconfine.ReadFile

// ReadFileOf is the file at path as info, its os.Lstat, describes it.
func ReadFileOf(path string, info fs.FileInfo) ReadFile { return coreconfine.ReadFileOf(path, info) }

// Mounts names paths of a writable grant that the child must see read-only. They
// are applied in a mount namespace of the child's own, before Landlock.
type Mounts = coreconfine.Mounts

// BindOver is one regular file shown in place of another (Mounts.Over).
type BindOver = coreconfine.BindOver

// OwnCopy is one regular file the child sees as a copy of its own (Mounts.Own).
type OwnCopy = coreconfine.OwnCopy

// DirIsolate hides sibling entries under Root in the child's mount namespace, keeping at most
// Keep visible at its canonical path.
type DirIsolate = coreconfine.DirIsolate

// Node is a directory or file that WrapMounts makes, when it is missing, before
// it binds it.
type Node = coreconfine.Node

// ErrMountsUnavailable is what WrapMounts wraps on a host that gives the child
// no user and mount namespace; the child can still be started without them.
var ErrMountsUnavailable = coreconfine.ErrMountsUnavailable

// MountsUnavailable is why this host gives a child no user and mount namespace to mount in, or
// nil when it does.
func MountsUnavailable() error { return coreconfine.MountsUnavailable() }

// ProbeCover runs the mount helper's cover on dir in a user and mount namespace of its own,
// which ends with it: nil when this host lets the helper cover dir as a run covers a folder of
// people's homes. A host may refuse one directory and not another (an SELinux policy that lets
// the engine mount only on some types).
func ProbeCover(dir string) error { return coreconfine.ProbeCover(dir) }

// WrapMounts applies m to cmd, which Command or CommandWithHandles returned and
// which is therefore the confinement helper's command. The Policy stays as it
// was published; the mounts are a separate layer in front of its arguments.
func WrapMounts(cmd *exec.Cmd, m Mounts) error { return coreconfine.WrapMounts(cmd, m) }

// UserBusExposed reports whether the engine user has a user bus that the child cmd
// starts can reach. Every confined command hides it when the host allows (Command and
// its variants); a caller that must not start a child that can reach it asks here.
func UserBusExposed(cmd *exec.Cmd) bool { return coreconfine.UserBusExposed(cmd) }

// UserBusUnhideable is why this host cannot keep a confined child away from the engine
// user's user manager (nil when it can, or there is none): the check `olivares doctor` runs.
func UserBusUnhideable() error { return coreconfine.UserBusUnhideable() }

// TruncateProtectionUnavailable says why this host cannot keep a session's read-only paths (its
// skills, a read-only folder or session) from truncation, or nil when it can: Landlock ABI 3 or
// later blocks it, and on an earlier ABI a read-only bind in the session's own mount namespace
// does. Without Landlock it says nothing: the session is not confined at all, which the
// confinement check reports.
func TruncateProtectionUnavailable() error {
	state := Probe()
	if state.Mode != ModeLandlock || state.ABI >= 3 {
		return nil
	}
	if err := mountsUnavailable(); err != nil {
		return &HostLimitError{Msg: fmt.Sprintf("this host's Landlock (ABI %d) cannot keep a session's read-only paths (its skills, a read-only folder) from truncation, which needs ABI 3 (Linux 6.2), and it gives a session no mount namespace to bind them read-only (%v): a session with skills, a read-only folder or a read-only session is not started", state.ABI, err)}
	}
	return nil
}

// UserBusDirs are the runtime directories of the engine's user that hold its user bus.
func UserBusDirs() []string { return coreconfine.UserBusDirs() }

// hideUserBus is best effort by design: a host without user and mount namespaces
// starts the child as before, and UserBusExposed tells the caller who must know.
func hideUserBus(cmd *exec.Cmd) {
	_ = coreconfine.HideUserBus(cmd)
	// In the same layer, best effort like the bus: the child's ssh keeps the system's client
	// drop-ins, which root owns and its user namespace would show as nobody's.
	_ = coreconfine.OwnSSHClientConfig(cmd)
	// And it finds host names where the server's SELinux policy keeps it out of /run/systemd.
	_ = showResolver(cmd)
}

// ErrProcessViewUnavailable is wrapped by PrivateProcesses when this host cannot give a
// child a private view of processes (a PID namespace with a /proc of its own).
var ErrProcessViewUnavailable = coreconfine.ErrProcessViewUnavailable

// PrivateProcesses asks for cmd, a confined command the session guard starts, to run in a PID
// namespace of its own: the guard starts it under a process init, the namespace's first
// process, which mounts the namespace's /proc. The child cannot name, read or signal another
// session's processes or the engine.
func PrivateProcesses(cmd *exec.Cmd) error { return coreconfine.PrivateProcesses(cmd) }

// ProcessViewUnavailable is why this host cannot give a confined child a private view of
// processes, or nil when it can: the check `olivares doctor` runs.
func ProcessViewUnavailable() error { return coreconfine.ProcessViewUnavailable() }

// HasPrivateProcesses reports whether cmd starts in a PID namespace of its own.
func HasPrivateProcesses(cmd *exec.Cmd) bool { return coreconfine.HasPrivateProcesses(cmd) }

// KeepsHostSharedMemory reports whether a confined child that works in dir, with the temporary
// directory tmp, keeps the host's /dev/shm in a private view of processes, because one of its
// own files is inside /dev/shm.
func KeepsHostSharedMemory(dir, tmp string) bool { return coreconfine.KeepsHostSharedMemory(dir, tmp) }

// MountPrivateProc mounts the /proc of the caller's PID namespace; only that namespace's
// first process may call it.
func MountPrivateProc() error { return coreconfine.MountPrivateProc() }

// PrivateTemp is what a confined child keeps of /tmp and of the root of the confined children's
// TMPDIRs: an empty directory of its own over each, with the paths its launch hands it bound back.
type PrivateTemp = coreconfine.PrivateTemp

// OwnTemp is the /tmp and /var/tmp of a confined child's own (PrivateTemp.Own).
type OwnTemp = coreconfine.OwnTemp

// NewOwnTempSource is a name, unique to one launch, for its own /tmp and /var/tmp.
func NewOwnTempSource() (string, error) { return coreconfine.NewOwnTempSource() }

// MountPrivateTemp gives the caller's mount namespace the directories of t; only the first
// process of a private view of processes calls it, after MountPrivateProc.
func MountPrivateTemp(t PrivateTemp) error { return coreconfine.MountPrivateTemp(t) }

// DenyUnixSockets makes cmd, a confined command, start its program unable to make a unix socket
// (socket and socketpair for AF_UNIX, io_uring and pidfd_getfd refused): for a child that needs
// none on the host's network, where Landlock does not keep it from another's socket at a path.
// Call it after WrapMounts.
func DenyUnixSockets(cmd *exec.Cmd) error { return coreconfine.DenyUnixSockets(cmd) }
