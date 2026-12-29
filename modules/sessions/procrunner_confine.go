// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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

// SessionTmpMaxEnv is the most each of a confined session's and terminal's own /tmp and /var/tmp
// may hold (privateTemp): a size in bytes, or with K, M, G or T (powers of 1024), from 1M. Each may
// also hold one file or directory per 4 KiB of it. A write past either fails in that child alone,
// with "No space left on device". Unset, defaultSessionTmpMax; any other value refuses the launch.
const SessionTmpMaxEnv = "OLIVARES_SESSION_TMP_MAX"

// defaultSessionTmpMax is above what a coding tool's session writes to /tmp by name (measured on
// 1914 sessions of one tool that writes there: 8 KiB at the median, 1 MiB at the 90th percentile,
// 518 MiB at the 99th) and well below a host's memory: a tmpfs is memory, which the session's
// memory ceiling (OLIVARES_SESSION_MEMORY_MAX) counts as well.
const defaultSessionTmpMax = "1G"

// sessionTmpLimit is the size and the number of files and directories of each of a confined
// child's own /tmp and /var/tmp (SessionTmpMaxEnv).
func sessionTmpLimit() (size, inodes uint64, err error) {
	raw := strings.TrimSpace(os.Getenv(SessionTmpMaxEnv))
	if raw == "" {
		raw = defaultSessionTmpMax
	}
	size, ok := parseTmpSize(raw)
	if !ok {
		return 0, 0, &runErr{
			http.StatusBadGateway,
			fmt.Sprintf("invalid %s=%q: expected a size from 1M, such as 512M or 2G (or unset for %s); the session was not started", SessionTmpMaxEnv, raw, defaultSessionTmpMax),
		}
	}
	return size, size / 4096, nil
}

// parseTmpSize reads a size of SessionTmpMaxEnv: digits, then K, M, G or T or nothing (bytes),
// from 1 MiB to 1 PiB.
func parseTmpSize(raw string) (uint64, bool) {
	unit := uint64(1)
	switch strings.ToUpper(raw[len(raw)-1:]) {
	case "K":
		unit = 1 << 10
	case "M":
		unit = 1 << 20
	case "G":
		unit = 1 << 30
	case "T":
		unit = 1 << 40
	}
	digits := raw
	if unit > 1 {
		digits = raw[:len(raw)-1]
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	if err != nil || n == 0 || n > (1<<50)/unit || n*unit < 1<<20 {
		return 0, false
	}
	return n * unit, true
}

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
	if err := refuseOutsideEngineDomain(); err != nil {
		return nil, nil, none, nil, err
	}
	if err := refuseOlderSELinuxPolicy(); err != nil {
		return nil, nil, none, nil, err
	}
	strict, modeErr := sessionConfinementMode()
	if modeErr != nil {
		return nil, nil, none, nil, modeErr
	}
	if strict {
		spec.ConfinementRequired = true
		spec.ProcessViewRequired = true
	}
	if spec.ManagedToolsRoot != "" && spec.ConfinementExecDomain == "" {
		var envStrings []string
		for _, e := range spec.Env {
			envStrings = append(envStrings, e.Name+"="+e.Value)
		}
		res, inspectErr := confine.InspectManagedLauncher(spec.Program, append([]string{spec.Program}, spec.Args...), envStrings, confine.ManagedLauncherOptions{
			ManagedToolsRoot: spec.ManagedToolsRoot,
			RefuseOnMismatch: confine.SELinuxEnforcingConfined(),
		})
		if inspectErr != nil {
			return nil, nil, none, nil, &runErr{http.StatusBadGateway, inspectErr.Error()}
		}
		if res.Mismatch != nil {
			slog.Warn("sessions: managed tool launcher mismatch; falling back to vendor launcher",
				"tool", res.Mismatch.Tool, "script", res.Mismatch.Script, "reason", res.Mismatch.Reason, "program", spec.Program)
		}
	}
	if spec.Confinement == nil {
		if len(spec.HeldFolders) > 0 {
			return nil, nil, none, nil, &confine.HostLimitError{Msg: "this server has no session confinement policy, so it cannot keep the folder read-only to a program; the program was not started"}
		}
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
	// Its /tmp and /var/tmp, where its process init mounts a tmpfs of its own under a name of this
	// launch (privateTemp): the helper grants them where it finds them mounted under that name, and
	// nowhere else (the server's /tmp of a child that keeps the host's view of processes).
	spec.ownTemp, err = confine.NewOwnTempSource()
	if err != nil {
		release()
		return nil, nil, none, nil, fmt.Errorf("sessions: the session's own /tmp: %w", err)
	}
	var ownDirs []string
	for _, dir := range []string{sharedTemp, sharedVarTemp} {
		if dir = resolvedPath(dir); isDir(dir) {
			ownDirs = append(ownDirs, dir)
		}
	}
	ctx = confine.GrantOwnTemp(ctx, spec.ownTemp, ownDirs...)
	caches := giveCommandCaches(spec)
	policy := *spec.Confinement
	// A folder under a legal hold stays read-only to the child whatever its policy grants.
	if err := holdConfinement(spec, &policy); err != nil {
		release()
		return nil, nil, none, nil, err
	}
	policy.ReadWrite = append(append([]string{}, policy.ReadWrite...), tmp)
	// Snapshot the launch's explicit grants before inferring host PATH toolchain grants so
	// personsCover, admitPersonsGrants, and homeInUncoveredRoot never treat an inferred tool
	// directory as a person's home or disable whole-HOME cover.
	explicitSpec := *spec
	explicitSpec.ConfinementJudgedDirs = slices.Clone(spec.ConfinementJudgedDirs)
	explicitSpec.ConfinementReadFiles = slices.Clone(spec.ConfinementReadFiles)
	explicitPolicy := policy
	explicitPolicy.ReadOnly = slices.Clone(policy.ReadOnly)
	// The tools on the engine's trusted host PATH that live outside the system directories
	// (a person's ~/.nvm, ~/.local/bin, ~/.cargo/bin, /home/<user>/opt) are granted read and
	// execute, each folder judged where it really is (confine.PathToolsFor). Entries added
	// only by spec.Env["PATH"] or spec.Env["RUSTUP_HOME"] never derive confinement grants,
	// and directories overlapping Protect, PersonsRoots, profile homes, or workspaces are
	// refused. They join the launch's judged directories and read files, so what decides the
	// child's private /tmp (launchPaths) sees them as well.
	var tools confine.PathTools
	judged := append(slices.Clone(spec.ConfinementJudgedDirs), spec.ConfinementJudgedHomes...)
	if confine.Probe().Mode == confine.ModeLandlock {
		forbidden, fErr := forbiddenToolPaths(*spec)
		if fErr != nil {
			logPersonsRefusal(*spec, "sessions: skipping non-system PATH tool grants because restricted path exclusions could not be read", "err", fErr.Error())
		} else {
			tools = confine.PathToolsFor(trustedToolPath(spec.Env), os.Getenv, policy, spec.ConfinementNoDelete, forbidden...)
			policy.ReadOnly = append(append([]string{}, policy.ReadOnly...), tools.ReadOnly()...)
			spec.ConfinementJudgedDirs = append(slices.Clone(spec.ConfinementJudgedDirs), tools.Dirs...)
			judged = append(judged, tools.Dirs...)
			spec.ConfinementReadFiles = append(slices.Clone(spec.ConfinementReadFiles), tools.Files...)
		}
	}
	// The skills trees the engine wrote are bound file by file below ABI 3; a folder, whole.
	ctx = confine.SealFileByFile(ctx, spec.ConfinementSealedTrees...)
	if spec.ManagedToolsRoot != "" {
		ctx = confine.WithManagedToolsRoot(ctx, spec.ManagedToolsRoot)
	}
	if len(spec.ConfinementDevices) > 0 {
		ctx = confine.GrantDevices(ctx, spec.ConfinementDevices...)
	}
	var cmd *exec.Cmd
	var state confine.State
	if spec.ConfinementFolder != nil || len(spec.ConfinementFiles) > 0 || len(spec.ConfinementNoDelete) > 0 || len(spec.ConfinementReadFiles) > 0 || len(judged) > 0 || spec.ConfinementExecDomain != "" {
		// Held read-only grants require ABI 3, satisfying any strict template choice; a held
		// folder, a no-delete, a read-file or a judged-directory grant, or an exec domain, alone
		// needs only Landlock.
		cmd, state, err = confineCommand(ctx, policy, spec.ConfinementRequireTruncateProtection, spec.ConfinementFolder, judged, spec.ConfinementFiles, spec.ConfinementNoDelete, spec.ConfinementReadFiles, spec.ConfinementExecDomain, spec.Program, spec.Args...)
	} else {
		cmd, state, err = confine.CommandWithTruncateProtection(ctx, policy, spec.ConfinementRequireTruncateProtection, spec.Program, spec.Args...)
	}
	if err == nil && state.Mode == confine.ModeLandlock && len(spec.HeldFolders) > 0 && state.ABI >= 3 && (!spec.allowHeldWithoutMounts || holdMountsUnavailable() == nil) {
		// Below ABI 3 the sealed paths, the held folders among them, are bound read-only with
		// the command (the protection is required); from ABI 3 Landlock stops truncation, and
		// the bind is what keeps modes, times and extended attributes as they are.
		if binds := holdMounts(spec.HeldFolders, policy, spec.Dir); len(binds) > 0 {
			if mountErr := wrapMounts(cmd, confine.Mounts{ReadOnly: binds}); mountErr != nil {
				err = &confine.HostLimitError{Msg: fmt.Sprintf("this host could not bind the folder read-only for the program (%v); the program was not started", mountErr)}
			}
		}
	}
	noteSessionMounts()
	if _, refused := restReadOnlyAnswer(); err == nil && strict && refused != nil {
		err = &runErr{http.StatusBadGateway, "this server requires full session confinement (" + SessionConfinementEnv + "=required) and its host refuses the read-only mounts of a session (" + refused.Error() + "); the session was not started" + toAllow(refused)}
	}
	if refusal := SeveralPeopleNeedReadOnlyMounts(ctx); err == nil && state.Mode == confine.ModeLandlock && refusal != "" {
		err = &runErr{http.StatusBadGateway, refusal + "; it was not started"}
	}
	if err == nil && state.Mode == confine.ModeLandlock {
		gitMounts := spec.ConfinementMounts
		isolate, over, own := slices.Clone(gitMounts.Isolate), slices.Clone(gitMounts.Over), slices.Clone(gitMounts.Own)
		gitMounts.Isolate, gitMounts.Over, gitMounts.Own = nil, nil, nil
		// Every root of people's homes on this server is covered but the child's own entry
		// (persons_cover.go); a child given more of one than that is not started. The child is
		// counted from now on: a root that is named, or whose directory changes, after this is
		// one it does not have covered.
		var roots []personsRootEntry
		writable := writableGrants(*spec, policy)
		for _, r := range personsRootsOf(*spec) {
			named, done := r.startForWithGrants(childLabel(*spec), writable)
			roots = append(roots, named...)
			release = afterRelease(release, done)
		}
		persons, uncovered, coverErr := personsCover(explicitSpec, explicitPolicy, roots)
		if coverErr == nil {
			coverErr = admitPersonsGrants(ctx, explicitSpec, explicitPolicy)
		}
		// A writable folder that holds a root of people's homes could move them aside, where no
		// cover is: on a server of several people that child is not started; on a server of one
		// person it starts, and its run says so.
		if above := grantsAboveRoots(*spec, policy, roots); coverErr == nil && len(above) > 0 {
			if onePersonServer(ctx) {
				state.Reason = joinReasons(state.Reason, grantsAboveRootsReason(above))
			} else {
				coverErr = errGrantAboveRoots(above)
				logPersonsRefusal(*spec, "sessions: a confined program was not started: its writable folder holds a root of people's homes",
					"program", childLabel(*spec), "refusal", coverErr.Error())
			}
		}
		isolate = append(isolate, persons...)
		mountErr := coverErr
		if mountErr == nil {
			if gitMounts.Refused != nil {
				// Do not create missing guard files on disk when the launch will be refused.
				gitMounts.Create = nil
			}
			mountErr = wrapMounts(cmd, gitMounts)
		}
		switch {
		case coverErr != nil:
			err = coverErr
		case errors.Is(mountErr, confine.ErrMountsUnavailable):
			// An honest limit, not a refusal: the session still starts, and the
			// run's confinement reason names the protection this host cannot give.
			state.Reason = joinReasons(state.Reason, "the folder's Git hooks and configuration stay writable ("+mountErr.Error()+")")
		case mountErr != nil:
			err = fmt.Errorf("sessions: guard the folder's Git hooks and configuration: %w", mountErr)
		case gitMounts.Refused != nil:
			// Only where the binds apply: a file with another hard link would stay writable
			// through that name. Where they cannot apply, the reason above already says the
			// files stay writable.
			err = gitMounts.Refused
		case spec.ConfinementMountsNote != "":
			state.Reason = joinReasons(state.Reason, "some of the folder's Git hooks and configuration stay writable ("+spec.ConfinementMountsNote+")")
		}
		// A root of people's homes this host cannot cover is named in the child's run, on a
		// server of any size: the refusal stays where the homes are, with a launch that would keep
		// a home there (PersonsRoots.refuseUncoverable). Only an administrator who requires full
		// confinement has every such child refused.
		if err == nil && len(uncovered) > 0 {
			u, inIt := homeInUncoveredRoot(explicitSpec, explicitPolicy, uncovered)
			switch {
			case strict:
				err = errUncoveredPersons(uncovered)
			case inIt && !onePersonServer(ctx):
				// This child would run in a home there: only it is refused.
				err = errUncoverableRoot(u.root, u.cause)
				logPersonsRefusal(*spec, "sessions: a home was not used: this host cannot hide the people's homes in its root from other programs",
					"root", u.root, "cause", u.cause, "program", childLabel(*spec))
			default:
				state.Reason = joinReasons(state.Reason, uncoveredReason(uncovered))
			}
		}
		if err == nil && len(over) > 0 {
			overErr := wrapMounts(cmd, confine.Mounts{Over: over})
			switch {
			case errors.Is(overErr, confine.ErrMountsUnavailable):
				// The guard stands first on PATH only (git_guard.go).
				state.Reason = joinReasons(state.Reason, "git is guarded only when it is run by its name: a git run by its full path, and the git Git itself runs (a submodule's), are the real one ("+overErr.Error()+")")
			case overErr != nil:
				err = fmt.Errorf("sessions: put the Git guard in place: %w", overErr)
			}
		}
		if err == nil && len(own) > 0 {
			for i := range own {
				own[i].In = tmp
			}
			// Where this host gives no mounts, nothing the copies stand for is mounted read-only
			// either: the program works on the files themselves, and there is no limit to name.
			if ownErr := wrapMounts(cmd, confine.Mounts{Own: own}); ownErr != nil && !errors.Is(ownErr, confine.ErrMountsUnavailable) {
				err = fmt.Errorf("sessions: give the program copies of its own: %w", ownErr)
			}
		}
		if err == nil && len(isolate) > 0 {
			isoErr := wrapMounts(cmd, confine.Mounts{Isolate: isolate})
			switch {
			case errors.Is(isoErr, confine.ErrMountsUnavailable):
				if strict || (spec.ConfinementRequired && !onePersonServer(ctx)) {
					err = &runErr{http.StatusBadGateway, "this server cannot isolate personal folders in a mount namespace, which hides one person's folder from another's programs (" + isoErr.Error() + "); the child was not started" + toAllow(isoErr)}
				} else {
					state.Reason = joinReasons(state.Reason, unisolatedReason(persons, isoErr))
				}
			case isoErr != nil:
				err = fmt.Errorf("sessions: isolate personal folders: %w", isoErr)
			default:
				// Record the applied isolations on spec so privateTemp (run by
				// withPrivateProcesses after command) keeps every isolated root visible for
				// this mount layer when the data directory lies under /tmp or /var/tmp.
				spec.ConfinementMounts.Isolate = isolate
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
	if !envNamed(spec.Env, "TMUX_TMPDIR") {
		// tmux puts its server's socket in TMUX_TMPDIR, or in /tmp, which is each child's own: in
		// its TMPDIR, the person's other sessions and terminals find it, as they find an ssh agent's.
		env = append(env, EnvVar{Name: "TMUX_TMPDIR", Value: tmp})
	}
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
	if caches != "" {
		release = withGoBuildCacheBound(release, []EnvVar{{Name: envUserHome, Value: caches}})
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

// SeveralPeopleNeedReadOnlyMounts is why a confined child is not started on a server of two or more
// people whose host refuses the read-only mounts (confine.RestReadOnlyAnswer), and "" where it may
// start: Landlock alone keeps one person's sessions as they were, and never stands alone between two.
// A caller outside this package that confines a child itself (coreconfine.Wrap) asks it before the start.
func SeveralPeopleNeedReadOnlyMounts(ctx context.Context) string {
	_, refused := restReadOnlyAnswer()
	if refused == nil || onePersonServer(ctx) {
		return ""
	}
	why := "this server has more than one person, and its host refuses the read-only mounts that keep a session from changing what it may not write (" + refused.Error() + ")"
	if check, ok := SessionMounts(); ok && check.Remedy != "" {
		why += "; to allow them: " + check.Remedy
	}
	return why + "; the session-confinement check of olivares doctor reports the engine's own check"
}

// singlePersonProcessView is the confinement reason of a confined child on a server with a
// single person whose host cannot give it a private view of processes (withPrivateProcesses).
const singlePersonProcessView = "a single person on this server, whose host cannot give a session a view of only its own processes: it sees this server's processes, the engine's included, as that person's other sessions and terminals do; from two people on, a session is not started on this host"

// hostTempNotWritable is the confinement reason of a child that keeps the host's view of processes,
// and so the host's /tmp and /var/tmp, which its confinement does not let it write: a program that
// writes there by name fails, and one that honors TMPDIR writes in its own.
const hostTempNotWritable = "its /tmp and /var/tmp are this server's, which it may not write, because a /tmp of its own comes with a view of only its own processes, which this host cannot give; it writes its temporary files in its $TMPDIR, which its person's other sessions and terminals share"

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
// environment to start the child with comes back: it carries the /tmp, /var/tmp and TMPDIR root of
// the child's own that the process init makes (privateTemp). spec names the boundary the caller
// will wrap the command in (NetworkPolicy), so the init keeps the boundary's proxy in view; for a
// child on the host's network the reason names an abstract unix socket the kernel cannot keep
// from the child.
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
		state.Reason = joinReasons(state.Reason, singlePersonProcessView, hostTempNotWritable)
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
		// Every child with the view gets a /tmp and a /var/tmp of its own (privateTemp), a tmpfs
		// of that launch alone held to OLIVARES_SESSION_TMP_MAX: one in a network boundary of its
		// own too, which makes no unix socket (its seccomp filter) but writes scratch files there
		// by name, as compilers, package managers, Git and a shell's here-documents do. Its network
		// helper, between the init and the program, dials its proxy by path in
		// egress.RuntimeRoot, which the init keeps in its view (launchPaths).
		size, inodes, err := sessionTmpLimit()
		if err != nil {
			return state, env, err
		}
		temp, shared, notOwn := privateTemp(spec, env, size, inodes)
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
		if len(notOwn) > 0 {
			state.Reason = joinReasons(state.Reason, notOwnTempReason(notOwn))
		}
		if boundary := spec.NetworkPolicy != nil && !spec.NetworkPolicy.PassThrough; !boundary && state.ABI < 6 {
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

// trustedToolPath returns the directories from the engine's host PATH that also appear
// on the child's PATH. Entries introduced solely by LaunchSpec.Env["PATH"] (for example,
// a tenant-supplied MCP server environment) never derive PathToolsFor confinement grants.
func trustedToolPath(env []EnvVar) string {
	host := os.Getenv("PATH")
	if !envNamed(env, "PATH") {
		return host
	}
	hostDirs := map[string]bool{}
	for _, d := range filepath.SplitList(host) {
		if d != "" && filepath.IsAbs(d) {
			hostDirs[filepath.Clean(d)] = true
		}
	}
	var out []string
	for _, d := range filepath.SplitList(firstEnv(env, "PATH")) {
		if d != "" && filepath.IsAbs(d) && hostDirs[filepath.Clean(d)] {
			out = append(out, d)
		}
	}
	return strings.Join(out, string(os.PathListSeparator))
}

// forbiddenToolPaths collects every persons root and module-declared restricted path
// that inferred PathToolsFor grants must never overlap. Any read failure returns an
// error so callers fail closed instead of granting non-system PATH directories.
func forbiddenToolPaths(spec LaunchSpec) ([]string, error) {
	var out []string
	for _, r := range personsRootsOf(spec) {
		out = append(out, r.paths()...)
		extra, err := r.extraToolExclusions()
		if err != nil {
			return nil, err
		}
		out = append(out, extra...)
	}
	return out, nil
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

// afterRelease is release, then done.
// childLabel names a confined child in the engine's log: its run, or its program, whom it is for
// and its folder.
func childLabel(spec LaunchSpec) string {
	if spec.RunRef != "" {
		return "run " + spec.RunRef
	}
	label := filepath.Base(spec.Program)
	if spec.Person != "" {
		label += " for " + spec.Person
	}
	if spec.Dir != "" {
		label += " in " + spec.Dir
	}
	return label
}

// logPersonsRefusal writes one refusal of the persons cover to the engine's log, through the
// first registry of spec's roots that has one.
func logPersonsRefusal(spec LaunchSpec, msg string, args ...any) {
	for _, r := range personsRootsOf(spec) {
		if r.warn != nil {
			r.logf(msg, args...)
			return
		}
	}
}

func afterRelease(release, done func()) func() {
	return func() { release(); done() }
}

// admitPersonsGrants refuses a child whose grants lie in a root of people's homes that a child
// still running does not have covered (PersonsRoots.admit).
func admitPersonsGrants(ctx context.Context, spec LaunchSpec, policy confine.Policy) error {
	for _, r := range personsRootsOf(spec) {
		for _, g := range launchGrants(spec, policy) {
			if err := r.admit(ctx, g); err != nil {
				return err
			}
		}
	}
	return nil
}

// unisolatedReason is the confinement reason of a child whose personal folders this host cannot
// isolate in a mount namespace (err): it names the persons folders among them.
func unisolatedReason(persons []confine.DirIsolate, err error) string {
	var roots []string
	for _, iso := range persons {
		roots = append(roots, iso.Root)
	}
	if len(roots) == 0 {
		return "other personal folders remain reachable by path (" + err.Error() + ")"
	}
	return "other personal folders remain reachable by path, other people's homes in the persons folder " + strings.Join(roots, ", ") + " among them (" + err.Error() + ")"
}
