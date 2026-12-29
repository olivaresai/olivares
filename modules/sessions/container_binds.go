// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/internal/unixsock"
)

// WHAT A CONTAINER SESSION SEES.
//
// A native child is held by a Landlock policy: the folder and the profile's homes are
// writable, the rest of the host is not. A container is held the other way round: it
// sees only what is mounted. This file turns the same decisions into mounts, so the
// promises a person was given (a read-only session cannot change its folder, a
// workspace's read-only folders stay read-only, the folder's Git hooks and
// configuration are not the session's to rewrite) hold under both isolations.
//
// The container runner (container_runner.go) renders these and decides nothing.

// containerSystemPaths are never mounted, and nothing that contains or lies inside one is:
// they hold the host's sockets (the container runtime's among them) and devices.
var containerSystemPaths = []string{"/run", "/var/run", "/proc", "/sys", "/dev"}

var containerMountRefusal = &runErr{http.StatusUnprocessableEntity, "a container session cannot be given a folder or account home that contains the engine's own data or one of the host's system directories; choose another folder or use native isolation"}

// containerRefusal is what a container launch cannot be given, decided before anything
// is built or started.
//
// A native child is held back from the engine's own data by Landlock, which carves a
// protected directory out of a grant that contains it (and grants a path inside one only
// when the policy names it, as it names an account home). A mount cannot be carved: it
// is the whole directory or nothing. So a folder or home that contains a protected path
// is refused, and one inside it is allowed, exactly as natively. The host's system
// directories (sockets, devices, /proc) are refused whichever way they overlap.
func (m *Module) containerRefusal(p CreateRunParams, d childDecision) error {
	var mounted []string
	if d.ws != nil {
		mounted = append(mounted, d.ws.rootReal)
	} else if p.WorkspaceDir != "" {
		mounted = append(mounted, p.WorkspaceDir)
	}
	if home := p.ProviderHome; home != nil {
		if !m.homeGrantAllowedUnderProtect(home, home.ConfigHome) || (!isEngineUserHome(home.UserHome) && !m.homeGrantAllowedUnderProtect(home, home.UserHome)) {
			return containerMountRefusal
		}
		mounted = append(mounted, home.ConfigHome)
		if !isEngineUserHome(home.UserHome) {
			mounted = append(mounted, home.UserHome)
		}
	}
	for _, path := range mounted {
		if path == "" {
			continue
		}
		// What lies inside a system directory is as unfit as what contains one: /run/user/<id>
		// holds the container runtime's own socket.
		for _, system := range containerSystemPaths {
			if pathsOverlap(path, system) {
				return containerMountRefusal
			}
		}
		for _, protected := range m.rt.confineProtect {
			if pathWithin(protected, path) {
				return containerMountRefusal
			}
		}
	}
	return nil
}

// underImageSystemDir reports a path an image provides for itself: mounting the host's
// copy over it would replace the image's own programs and libraries.
func underImageSystemDir(path string) bool {
	for _, dir := range []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/etc"} {
		if pathWithin(path, dir) {
			return true
		}
	}
	return false
}

// pathWithin reports whether child is parent or lies inside it, symbolic links resolved
// where the paths exist.
func pathWithin(child, parent string) bool {
	c, p := resolvedPath(child), resolvedPath(parent)
	sep := string(filepath.Separator)
	return c == p || strings.HasPrefix(c, strings.TrimSuffix(p, sep)+sep)
}

// containerFolderBinds are the mounts beyond the workspace itself. The workspace is
// LaunchSpec.Workspace, whose host root is d.ws.rootReal and whose container target is
// the path the tool runs in.
// refused is the Git guard's refusal (GitMounts' Refused): the launch must not start.
func (m *Module) containerFolderBinds(p CreateRunParams, d childDecision, preset string) (binds []ContainerBind, refused error) {
	readOnly := preset == PresetReadOnly
	root := ""
	if d.ws != nil {
		root = d.ws.rootReal
	}

	// The profile's homes, where the tool keeps its login and settings: writable,
	// except that a read-only session never gets a writable home over its folder.
	if home := p.ProviderHome; home != nil {
		grant := func(path string) {
			if path == "" {
				return
			}
			if readOnly && root != "" && pathsOverlap(path, root) {
				m.warnf("sessions: a read-only session does not get its profile home writable, because the home overlaps the session folder", "home", path, "folder", root)
				return
			}
			if !m.homeGrantAllowedUnderProtect(home, path) {
				m.warnf("sessions: a container session does not mount a profile home inside a protected server path", "home", path)
				return
			}
			binds = append(binds, ContainerBind{HostPath: path, Target: path})
		}
		grant(home.ConfigHome)
		if !isEngineUserHome(home.UserHome) {
			grant(home.UserHome)
		}
	}
	if d.ws == nil {
		// No registered workspace: the run's own directory, at the path the tool is told.
		if dir := p.WorkspaceDir; dir != "" {
			binds = append(binds, ContainerBind{HostPath: dir, Target: dir, ReadOnly: readOnly})
		}
		return binds, nil
	}

	// What the workspace holds read-only, over its read-write mount.
	for i, folder := range d.ws.readOnlyFolders {
		if target, ok := underContainerTarget(root, resolvedPath(folder), d.ws.containerTgt); ok {
			binds = append(binds, ContainerBind{HostPath: resolvedPath(folder), Target: target, ReadOnly: true, Held: d.ws.heldReadOnly(i)})
		}
	}
	// The folder's Git hooks and configuration, which the next `git` the person runs
	// there would run. A read-only session cannot write them anyway. GitMounts names
	// files it would create inside a native child's own mount namespace (commondir,
	// config.worktree); a container has no such place, and a mount of a file that does
	// not exist would stop podman and make Docker create a directory in the folder, so
	// only what exists is mounted and the rest is said. A path outside the folder (a
	// linked worktree's Git directory) is not mounted at all, so Git does not work there
	// in a container; the tool's own error says so.
	if !readOnly {
		mounts, _ := m.GitMounts(root) // it logs what it could not guard
		refused = mounts.Refused
		var unguarded []string
		for _, guarded := range mounts.ReadOnly {
			if _, err := os.Lstat(guarded); err != nil {
				unguarded = append(unguarded, filepath.Base(guarded))
				continue
			}
			if target, ok := underContainerTarget(root, guarded, d.ws.containerTgt); ok {
				binds = append(binds, ContainerBind{HostPath: guarded, Target: target, ReadOnly: true, Held: d.ws.heldIn(guarded)})
			}
		}
		if len(unguarded) > 0 {
			m.warnf("sessions: part of a folder's Git configuration is not guarded against a container session because the files do not exist yet", "folder", root, "missing", strings.Join(unguarded, ", "))
		}
	}
	return binds, refused
}

// held is the identity of name, an entry of the folder's held root ("." for the folder
// itself), read through the root the resolution holds; nil when nothing is held.
func (ws *resolvedWorkspace) held(name string) *HeldDirectory {
	if ws == nil || ws.root == nil {
		return nil
	}
	info, err := ws.root.Stat(name)
	if err != nil {
		// Not there under the held root: an identity nothing matches, so the mount is refused.
		return &HeldDirectory{}
	}
	return heldDirectoryOf(info)
}

// heldIn is held for a host path inside the folder.
func (ws *resolvedWorkspace) heldIn(path string) *HeldDirectory {
	if ws == nil || ws.root == nil {
		return nil
	}
	rel, err := filepath.Rel(ws.rootReal, path)
	if err != nil || !filepath.IsLocal(rel) {
		return &HeldDirectory{}
	}
	return ws.held(rel)
}

// heldReadOnly is the identity of the folder's i-th read-only folder as it was opened when
// the folder was judged (resolveLaunchWorkspace), not what its name leads to at launch: a
// read-only folder renamed away and replaced since would otherwise be checked against its
// replacement, and the folder judged read-only would sit writable in the read-write mount.
// A resolution that holds no handles for its read-only folders falls back to the name
// under the held root.
func (ws *resolvedWorkspace) heldReadOnly(i int) *HeldDirectory {
	if ws == nil || ws.root == nil {
		return nil
	}
	if len(ws.readOnlyHandles) != len(ws.readOnlyFolders) {
		return ws.heldIn(resolvedPath(ws.readOnlyFolders[i]))
	}
	info, err := ws.readOnlyHandles[i].Stat()
	if err != nil {
		return &HeldDirectory{}
	}
	return heldDirectoryOf(info)
}

// containerFolderRefusal is a container whose folder is not the one the engine holds
// (container_folders_linux.go): the answer of a changed root, with the check's own words
// as the cause.
type containerFolderRefusal struct {
	*runErr
	cause string
}

func (e *containerFolderRefusal) Unwrap() error { return e.runErr }

// errNoFolderReport is a container that said nothing on the folder check's socket.
var errNoFolderReport = errors.New("no folder check report")

// errContainerFoldersNeedLinux is an engine that cannot check a container's folders: off
// Linux, every runtime runs its containers in a virtual machine.
var errContainerFoldersNeedLinux = errors.New("the container folder check needs the engine on Linux")

// containerFolderUnchecked is a container whose folders could not be compared: a mount it
// could not read, or a runtime that does not show this host's identities (Runtime). It is
// a refusal, never a verdict that the folder was replaced, and it writes no ledger entry.
type containerFolderUnchecked struct {
	Cause   string
	Runtime bool
}

func (e *containerFolderUnchecked) Error() string { return e.Cause }

// containerFoldersSupported says where container sessions start: the person reads it in
// every refusal of a runtime that cannot have its folders checked.
const containerFoldersSupported = "Container sessions start with podman (rootless or rootful) or Docker Engine on the engine's own Linux host; " +
	"a runtime in a virtual machine (Docker Desktop, podman machine) and a container user other than the engine's (rootless Docker, Docker with userns-remap) are refused."

// containerFolderAnswer is the answer to a launch whose folder check did not pass, naming
// runtime, the container CLI. Only a folder that was read and differs is a replaced folder
// (containerFolderRefusal, with its ledger entry); a check that could not be made says so.
func containerFolderAnswer(err error, runtime string) error {
	var refused *containerFolderRefusal
	var unchecked *containerFolderUnchecked
	var tooLong *unixsock.TooLong
	switch {
	case err == nil, errors.As(err, &refused):
		return err
	case errors.As(err, &tooLong):
		return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf("The session was not started: the folder check's %s.", tooLong.Error())}
	case errors.As(err, &unchecked) && unchecked.Runtime:
		return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf("The session was not started: %s cannot have the folder checked in its container, because %s. %s", runtime, unchecked.Cause, containerFoldersSupported)}
	case errors.As(err, &unchecked):
		return &runErr{http.StatusConflict, fmt.Sprintf("The session was not started: the folder could not be checked in the %s container, because %s. Nothing was changed.", runtime, unchecked.Cause)}
	case errors.Is(err, errContainerFoldersNeedLinux):
		return &runErr{http.StatusUnprocessableEntity, fmt.Sprintf("The session was not started: %s on %s runs containers in a virtual machine, where the engine cannot check that a container holds the folder it checked. %s", runtime, goruntime.GOOS, containerFoldersSupported)}
	case errors.Is(err, errNoFolderReport):
		return &runErr{http.StatusBadGateway, fmt.Sprintf("The session was not started: %s started the container, but the container did not report its folder check to the engine. "+
			"The check is the engine's own program, run first in the container as the engine's user; it cannot report when the runtime runs the container as another user or in a virtual machine. %s", runtime, containerFoldersSupported)}
	}
	return err
}

// containerEndedAnswer is the answer to a launch whose container CLI ended before the
// container reported its folder check: it made no container, or the container's first process
// failed. Only the CLI knows why, so the person reads what it said. p has been stopped
// (stopErr): the rest of its output is waiting in its queue. env is what the CLI was given
// of the session's environment (containerEnv).
func containerEndedAnswer(runtime string, p Process, env []string, stopErr error) error {
	how := "ended"
	if childWasReaped(stopErr) {
		if code, _ := p.Wait(); code > 0 {
			how = fmt.Sprintf("ended with exit status %d", code)
		}
	}
	said, remedy := "It gave no reason.", ""
	if cause := containerCLISaid(p, env); cause != "" {
		said = fmt.Sprintf("%s said: %s", runtime, cause)
		if runtime == "podman" && (strings.Contains(cause, "user namespace") || (strings.Contains(cause, "/bus") && strings.Contains(cause, "permission denied"))) {
			remedy = ` On a server installed from a package, the service has NoNewPrivileges=true and rootless podman cannot work inside it: turn on the podman service of the server's account, or start the session without container isolation. The guide "Run Claude Code with Olivares AI", section "Topology 4", says more.`
		}
	}
	return &runErr{http.StatusBadGateway, fmt.Sprintf("The session was not started: %s %s before the container reported its folder check to the engine. %s%s", runtime, how, said, remedy)}
}

// containerCLISaid is what a container CLI wrote to stderr before it ended, on one line and
// bounded. The CLI held the session's environment (env, NAME=value) with its credentials, so
// those values are masked, whatever they look like, and so is all that has the shape of a
// credential (clipCause). Its warnings are left out when it also said something else: podman
// prints them whether or not it fails.
func containerCLISaid(p Process, env []string) string {
	var said, warnings []string
	for _, f := range queuedOutput(p) {
		line := strings.TrimSpace(string(f.Data))
		level, msg, record := podmanLogRecord(line)
		if record {
			line = strings.TrimSpace(msg)
		}
		switch {
		case f.Stream != streamStderr || line == "":
		case level == "warning" || strings.HasPrefix(line, "WARN["):
			warnings = append(warnings, line)
		default:
			said = append(said, line)
		}
	}
	if len(said) == 0 {
		said = warnings
	}
	return clipCause(maskSessionValues(strings.Join(said, "; "), env))
}

// maskSessionValues masks in s every line of a value of env, the longest first: one value can
// begin with another. A value under four characters is a switch, not a secret.
func maskSessionValues(s string, env []string) string {
	var values []string
	for _, e := range env {
		_, value, _ := strings.Cut(e, "=")
		for _, line := range strings.Split(value, "\n") {
			if line = strings.TrimSpace(line); len(line) >= 4 {
				values = append(values, line)
			}
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	for _, value := range values {
		s = strings.ReplaceAll(s, value, "…")
	}
	return s
}

// queuedOutput takes the output of a stopped process that nobody read. It does not wait: the
// queue of a process that could not be collected stays open.
func queuedOutput(p Process) (frames []OutputFrame) {
	for {
		select {
		case f, open := <-p.Output():
			if !open {
				return frames
			}
			frames = append(frames, f)
		default:
			return frames
		}
	}
}

// auditContainerFolderRefused records a container session that did not start because a
// folder mounted in it was not the one the engine held. The refusal stands whether or not
// the entry could be written.
func (m *Module) auditContainerFolderRefused(ctx context.Context, tenant model.TenantID, ws *resolvedWorkspace, cause string) {
	if m.Data == nil || ws == nil {
		return
	}
	err := m.sealWorkspaceMutation(ctx, tenant, wsMutationInput{
		op: "use-refused", workspaceID: ws.id, workspaceRef: ws.ref, path: ws.rootReal,
		meta: map[string]any{"reason": "container_folder_is_not_the_one_checked", "cause": cause},
	})
	if err != nil {
		m.warnf("sessions: a container session refused for a folder that changed was not recorded", "workspace_ref", ws.ref, "err", redactErr(err))
	}
}

// underContainerTarget maps a host path inside root to where the container sees it.
func underContainerTarget(root, path, target string) (string, bool) {
	rel, err := filepath.Rel(root, path)
	if err == nil && rel == "." {
		return target, true // the folder itself
	}
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(target, rel), true
}

// claudeManagedSettingsBind makes the host's Claude Code managed settings the policy a
// container session runs under: Claude Code reads /etc/claude-code in the image, and the
// hook check (CheckClaudeHookHostPolicy) judged the host's.
func claudeManagedSettingsBind() (ContainerBind, bool) {
	dir := claudeManagedSettingsDir
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || !filepath.IsAbs(dir) {
		return ContainerBind{}, false
	}
	return ContainerBind{HostPath: filepath.Clean(dir), Target: "/etc/claude-code", ReadOnly: true, NoRelabel: true}, true
}
