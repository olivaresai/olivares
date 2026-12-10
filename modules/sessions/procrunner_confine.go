// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// confineCommand builds a confined command that holds handles, folders or a domain.
var confineCommand = confine.CommandWithJudgedDirs

// wrapMounts applies a mount layer to a confined command; a test replaces it to stand for a
// host whose mount namespace is unavailable.
var wrapMounts = confine.WrapMounts

// SessionConfinementEnv configures whether session launches require full OS and process
// confinement ("required"), refusing single-person fallback to the host's /proc view when a
// private PID and mount namespace cannot be built. Unset or "auto" uses the private process
// view wherever the host supports it and keeps the single-person fallback only on unshipped
// hosts that cannot mount a private /proc. Any other value refuses the launch.
const SessionConfinementEnv = "OLIVARES_SESSION_CONFINEMENT"

func sessionConfinementMode() (strict bool, err error) {
	raw := strings.TrimSpace(os.Getenv(SessionConfinementEnv))
	switch strings.ToLower(raw) {
	case "", "auto":
		return false, nil
	case "required":
		return true, nil
	default:
		return false, &runErr{
			http.StatusBadGateway,
			fmt.Sprintf("invalid %s=%q: expected \"required\" or \"auto\" (or unset); the session was not started", SessionConfinementEnv, raw),
		}
	}
}

// command builds the child's command and environment. A spec with a
// confinement policy runs the program through confine.Command with a private
// temporary directory (TMPDIR) the child may write; release removes it once the
// child has exited. Without a policy the program runs as before. The judged directories and
// read files the launch grants for the tools on the child's PATH are added to spec, which the
// caller hands withPrivateProcesses next.
func (pr *procRunner) command(ctx context.Context, spec *LaunchSpec) (*exec.Cmd, []EnvVar, confine.State, func(), error) {
	none := confine.State{Mode: confine.ModeNone, Reason: "no confinement policy was given for this child (the engine was composed without WithConfinement)"}
	strict, modeErr := sessionConfinementMode()
	if modeErr != nil {
		return nil, nil, none, nil, modeErr
	}
	if strict {
		spec.ConfinementRequired = true
		spec.ProcessViewRequired = true
	}
	if spec.Confinement == nil {
		if spec.ConfinementRequired {
			return nil, nil, none, nil, &runErr{http.StatusBadGateway, "this server has no session confinement policy: enable session confinement (Landlock and unprivileged user/network namespaces) for the filesystem confinement helper on the engine host; the session was not started"}
		}
		cmd := exec.CommandContext(ctx, spec.Program, spec.Args...) // #nosec G204 -- spec.Program/Args are operator-configured session runtime; env is sanitized and container/sandbox isolation is refused deny-closed
		return cmd, spec.Env, none, func() {}, nil
	}
	tmp, home, release, err := childTemp(ctx, *spec)
	if err != nil {
		return nil, nil, none, nil, fmt.Errorf("sessions: the session's temporary directory: %w", err)
	}
	policy := *spec.Confinement
	policy.ReadWrite = append(append([]string{}, policy.ReadWrite...), tmp)
	// The tools on the child's PATH that live outside the system directories (a person's
	// ~/.nvm, ~/.local/bin, ~/.cargo/bin, /home/<user>/opt) are granted read and execute, each
	// folder judged where it really is (confine.PathToolsFor); a folder that is the home, above
	// it or holds a secret path is refused and named in the child's confinement. They join the
	// launch's judged directories and read files, so what decides the child's private /tmp
	// (launchPaths) sees them as well.
	var tools confine.PathTools
	if confine.Probe().Mode == confine.ModeLandlock {
		tools = confine.PathToolsFor(childPath(spec.Env), func(name string) string { return firstEnv(spec.Env, name) }, policy, spec.ConfinementNoDelete)
		policy.ReadOnly = append(append([]string{}, policy.ReadOnly...), tools.ReadOnly()...)
		spec.ConfinementJudgedDirs = append(slices.Clone(spec.ConfinementJudgedDirs), tools.Dirs...)
		spec.ConfinementReadFiles = append(slices.Clone(spec.ConfinementReadFiles), tools.Files...)
	}
	// The skills trees the engine wrote are bound file by file below ABI 3; a folder, whole.
	ctx = confine.SealFileByFile(ctx, spec.ConfinementSealedTrees...)
	var cmd *exec.Cmd
	var state confine.State
	if spec.ConfinementFolder != nil || len(spec.ConfinementFiles) > 0 || len(spec.ConfinementNoDelete) > 0 || len(spec.ConfinementReadFiles) > 0 || len(spec.ConfinementJudgedDirs) > 0 || spec.ConfinementExecDomain != "" {
		// Held read-only grants require ABI 3, satisfying any strict template choice; a held
		// folder, a no-delete, a read-file or a judged-directory grant, or an exec domain, alone
		// needs only Landlock.
		cmd, state, err = confineCommand(ctx, policy, spec.ConfinementRequireTruncateProtection, spec.ConfinementFolder, spec.ConfinementJudgedDirs, spec.ConfinementFiles, spec.ConfinementNoDelete, spec.ConfinementReadFiles, spec.ConfinementExecDomain, spec.Program, spec.Args...)
	} else {
		cmd, state, err = confine.CommandWithTruncateProtection(ctx, policy, spec.ConfinementRequireTruncateProtection, spec.Program, spec.Args...)
	}
	if err == nil && state.Mode == confine.ModeLandlock {
		gitMounts := spec.ConfinementMounts
		isolate := gitMounts.Isolate
		gitMounts.Isolate = nil
		mountErr := wrapMounts(cmd, gitMounts)
		switch {
		case errors.Is(mountErr, confine.ErrMountsUnavailable):
			// An honest limit, not a refusal: the session still starts, and the
			// run's confinement reason names the protection this host cannot give.
			state.Reason = joinReasons(state.Reason, "the folder's Git hooks and configuration stay writable ("+mountErr.Error()+")")
		case mountErr != nil:
			err = fmt.Errorf("sessions: guard the folder's Git hooks and configuration: %w", mountErr)
		case spec.ConfinementMountsNote != "":
			state.Reason = joinReasons(state.Reason, "some of the folder's Git hooks and configuration stay writable ("+spec.ConfinementMountsNote+")")
		}
		if err == nil && len(isolate) > 0 {
			isoErr := wrapMounts(cmd, confine.Mounts{Isolate: isolate})
			switch {
			case errors.Is(isoErr, confine.ErrMountsUnavailable):
				if strict || (spec.ConfinementRequired && !onePersonServer(ctx)) {
					err = &runErr{http.StatusBadGateway, "this server cannot isolate personal folders in a mount namespace (it needs user and mount namespaces; the session-confinement check of olivares doctor names the cause); the child was not started"}
				} else {
					state.Reason = joinReasons(state.Reason, "other personal folders remain reachable by path ("+isoErr.Error()+")")
				}
			case isoErr != nil:
				err = fmt.Errorf("sessions: isolate personal folders: %w", isoErr)
			}
		}
	}
	if err == nil && state.Mode == confine.ModeLandlock && confine.UserBusExposed(cmd) {
		// The engine user's user manager answers on a socket Landlock does not govern, and a
		// unit started through it runs outside this child's confinement. Every confined child
		// is kept away from it (the command constructors); a host that cannot do that starts
		// no child that must be confined, and names the limit for any other.
		const exposed = "the child can reach the engine user's user manager, which could start commands outside its confinement (this host gives it no user and mount namespace to hide the manager's sockets from it)"
		if spec.ConfinementRequired {
			err = &runErr{http.StatusBadGateway, "this server cannot keep a confined child away from the engine user's user manager (it needs user and mount namespaces; the session-confinement check of olivares doctor names the cause); the child was not started"}
		} else {
			state.Reason = joinReasons(state.Reason, exposed)
		}
	}
	// A launch refused with ModeNone was refused because the host cannot confine: what it
	// holds (a folder, read-only sub-paths, a no-delete mount, a domain) needs Landlock.
	if state.Mode == confine.ModeNone && (spec.ConfinementRequired || err != nil) {
		err = &runErr{http.StatusBadGateway, "this server cannot confine sessions; enable Landlock on the engine host and run olivares doctor; the session was not started"}
	}
	if err != nil {
		release()
		return nil, nil, state, nil, err
	}
	// The session's TMPDIR comes first so it wins over any inherited value: a
	// confined child can write nowhere else for scratch files. A child that names
	// no HOME (a stdio MCP server) gets a directory of its own there as HOME
	// (childTemp), so tools that keep caches there (npx, uvx) work; the inherited
	// HOME would be unwritable.
	if why := tools.Reason(); why != "" {
		state.Reason = joinReasons(state.Reason, why)
	}
	env := append([]EnvVar{{Name: "TMPDIR", Value: tmp}}, spec.Env...)
	if tools.RustupHome != "" && !envNamed(spec.Env, "RUSTUP_HOME") {
		// A rustup proxy finds its toolchains under $HOME/.rustup, and the child's HOME is not
		// the home rustup was installed in: name the home whose toolchains it was granted.
		env = append(env, EnvVar{Name: "RUSTUP_HOME", Value: tools.RustupHome})
	}
	if !envNamed(spec.Env, envUserHome) {
		env = append(env, EnvVar{Name: envUserHome, Value: home})
		if spec.ScratchHome != nil {
			if err := spec.ScratchHome(home); err != nil {
				release()
				return nil, nil, state, nil, err
			}
		}
	}
	return cmd, env, state, release, nil
}

// privateProcesses gives a confined command a private view of processes; a test replaces it
// to stand for a host that cannot.
var privateProcesses = confine.PrivateProcesses

// serverPeople counts the active people of the server whose children this process starts:
// the composition root names it once (UseServerPeople). Unnamed, the server counts as more
// than one person.
var serverPeople atomic.Pointer[func(ctx context.Context, limit int) (int, bool, error)]

// UseServerPeople names how this process counts the server's active people (the
// authenticator's ActiveUserCount: the count up to max, and whether there are more). Every
// confined child the session guard starts asks it, through withPrivateProcesses, so no
// launch decides its private view of processes on its own.
func UseServerPeople(count func(ctx context.Context, limit int) (int, bool, error)) {
	serverPeople.Store(&count)
}

// onePersonServer reports a server with at most one active person. A count that cannot be
// read, or none named, is more than one.
func onePersonServer(ctx context.Context) bool {
	count := serverPeople.Load()
	if count == nil || *count == nil {
		return false
	}
	n, capped, err := (*count)(ctx, 1)
	return err == nil && !capped && n <= 1
}

// singlePersonProcessView is the confinement reason of a confined child on a server with a
// single person whose host cannot give it a private view of processes (withPrivateProcesses).
const singlePersonProcessView = "a single person on this server, whose host cannot give a session a view of only its own processes: it sees this server's processes, the engine's included, as that person's other sessions and terminals do; from two people on, a session is not started on this host"

// hostSharedMemory is the confinement reason of a child that has a private view of processes
// and keeps the host's /dev/shm (confine.KeepsHostSharedMemory).
const hostSharedMemory = "it shares this server's /dev/shm with every other session, because its program, folder or temporary directory is inside /dev/shm, where a /dev/shm of its own would hide it"

// withPrivateProcesses gives a confined child that the session guard starts a private view of
// processes (the guard starts it under a process init, runProcessInit): a PID namespace of its
// own whose /proc shows that namespace only, so it cannot read another session's arguments or
// signal its processes (same user, so the kernel's user checks do not), or name the engine.
// It is the one place that decides for every confined child (a session, its worktree's setup
// command, its Git commands, a terminal, SFTP, a tool's catalog or sign-in read, the
// stored-conversation reader, an MCP server): call it on the command pr.command built, before
// the network boundary and the scope wrap it. The view applies however many people the server
// has: the engine is not the person's process, so a child of a server with a
// single person does not list the engine's descriptors or read its command line either. A host
// that cannot give it refuses the launch with the cause on a server of two or more people; on a
// server of a single person that child keeps the host's view of processes, its confinement says
// so, and the watch stops it when a second person joins (watchHostProcessViews).
// env is the child's environment as pr.command returned it: it names the child's temporary
// directory, which with the child's folder decides whether its /dev/shm can be its own. The
// environment to start the child with comes back: for a child on the host's network (spec names
// no NetworkPolicy, so the caller must name there the boundary it will wrap the command in) it
// carries the /tmp and TMPDIR root of the child's own that the process init makes (privateTemp),
// and the reason names an abstract unix socket the kernel cannot keep from the child.
func withPrivateProcesses(ctx context.Context, cmd *exec.Cmd, spec LaunchSpec, env []EnvVar, state confine.State) (confine.State, []EnvVar, error) {
	// Only this function names the process init's temporary directories: a launch's own value is
	// never the init's.
	env = withoutEnv(env, privateTempEnv)
	terminalNeedsPrivatePts := spec.Confinement != nil && spec.ConfinementExecDomain == confine.TerminalDomain && selinuxEngineConfined()
	if spec.Confinement == nil || state.Mode != confine.ModeLandlock {
		if terminalNeedsPrivatePts {
			return state, env, &runErr{
				http.StatusBadGateway,
				"this server confines terminals under SELinux (olivares_terminal_t) and requires a private /dev/pts instance for every terminal; Landlock confinement is unavailable so the terminal was not started",
			}
		}
		return state, env, nil
	}
	strictEnv, modeErr := sessionConfinementMode()
	if modeErr != nil {
		return state, env, modeErr
	}
	requireView := spec.ProcessViewRequired || strictEnv || terminalNeedsPrivatePts
	err := privateProcesses(cmd)
	if errors.Is(err, confine.ErrProcessViewUnavailable) && !requireView && onePersonServer(ctx) {
		// A host that cannot give the view (one not shipped: SECURITY.md) keeps a server of one
		// person working with the host's view, as before, and the child's confinement says so.
		state.Reason = joinReasons(state.Reason, singlePersonProcessView)
		return state, env, nil
	}
	// The engine's own record of whether it can give the view: its first confined start, and
	// every refusal on a server of two or more people (or under required confinement), with the setting of this deployment that allows it.
	if first := sawSeveralPeople.CompareAndSwap(false, true); errors.Is(err, confine.ErrProcessViewUnavailable) || (first && err == nil) {
		recordProcessView(err)
	}
	switch {
	case err == nil:
		tmp := ""
		for _, v := range env {
			if v.Name == "TMPDIR" {
				tmp = v.Value
				break
			}
		}
		if confine.KeepsHostSharedMemory(spec.Dir, tmp) {
			state.Reason = joinReasons(state.Reason, hostSharedMemory)
		}
		if spec.NetworkPolicy != nil {
			// Its network boundary's seccomp filter lets it make no unix socket at all, and its
			// network supervisor, between the init and the program, reaches the session's proxy by
			// its path in the engine's temporary directory.
			return state, env, nil
		}
		temp, shared := privateTemp(spec, env)
		if temp != nil {
			payload, err := json.Marshal(temp)
			if err != nil {
				return state, env, fmt.Errorf("sessions: the child's private temporary directories: %w", err)
			}
			env = append(env, EnvVar{Name: privateTempEnv, Value: string(payload)})
		}
		if len(shared) > 0 {
			state.Reason = joinReasons(state.Reason, sharedTempReason(shared))
		}
		if state.ABI < 6 {
			state.Reason = joinReasons(state.Reason, abstractSocketsReachable)
		}
		return state, env, nil
	case !errors.Is(err, confine.ErrProcessViewUnavailable):
		return state, env, fmt.Errorf("sessions: the child's private view of processes: %w", err)
	}
	reason := "this server cannot give a confined child a private view of processes, which keeps it from reading or signaling the processes of another person's sessions; with more than one person on the server every confined child needs it"
	if terminalNeedsPrivatePts && !spec.ProcessViewRequired && !strictEnv {
		reason = "this server confines terminals under SELinux (olivares_terminal_t) and requires a private /dev/pts instance for every terminal, even on a one-person server, so a terminal cannot open another terminal's PTY"
	} else if requireView && onePersonServer(ctx) {
		reason = "this server requires full session process confinement (" + SessionConfinementEnv + "=required) and cannot give a confined child a private view of processes, which keeps it from inspecting the engine's process or other sessions"
	}
	if check := lastProcessViewCheck.Load(); check != nil && !check.Available {
		reason += " (the engine's own check, deployment " + check.Deployment + ", was refused: " + check.Refusal + "); to allow it: " + check.Remedy
	}
	return state, env, &runErr{http.StatusBadGateway, reason + "; the session-confinement check of olivares doctor reports the engine's own check; it was not started"}
}

// Confinement reports how the child runs.
func (p *procProcess) Confinement() confine.State { return p.confinement }

// confinementOf is the confinement a launched process reports, if any.
func confinementOf(proc Process) (confine.State, bool) {
	c, ok := proc.(interface{ Confinement() confine.State })
	if !ok {
		return confine.State{}, false
	}
	return c.Confinement(), true
}

// childPath is the PATH a child launched with env runs with: the first one env names, which
// sanitizedEnv keeps, else the engine's, which it passes on.
func childPath(env []EnvVar) string {
	if envNamed(env, "PATH") {
		return firstEnv(env, "PATH")
	}
	return os.Getenv("PATH")
}

// firstEnv is the first value env gives name, the one sanitizedEnv keeps, or "".
func firstEnv(env []EnvVar, name string) string {
	for _, e := range env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

func envNamed(env []EnvVar, name string) bool {
	for _, e := range env {
		if e.Name == name {
			return true
		}
	}
	return false
}

// joinReasons is one confinement reason out of the ones a launch collected.
func joinReasons(reasons ...string) string {
	var kept []string
	for _, r := range reasons {
		if r != "" {
			kept = append(kept, r)
		}
	}
	return strings.Join(kept, "; ")
}
