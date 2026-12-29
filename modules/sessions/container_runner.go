// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/cliruntime"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// THE CONTAINER RUNNER: isolation=container, wired.
//
// A container session is the same child as a native one (the same program, argv and
// environment, the same stdio bridge) started inside `podman run` or `docker run`
// instead of beside the engine. The engine drives the CLI; it never talks to a daemon
// of its own and never asks for a privilege the CLI does not already give its user.
// podman is the platform's own on AlmaLinux and RHEL 10 (rootless, SELinux-aware), and
// Docker answers the same arguments.
//
// WHAT THE CONTAINER IS: the tool's program is the host's, mounted read-only at its
// own path (version selection and signature checks stay where they are); everything
// else the child sees is what the module decided in LaunchSpec.Workspace and
// LaunchSpec.Binds. The root filesystem is read-only, no capability is kept and no
// privilege can be gained. A bound session has the runtime's own network, which reaches
// the organisation's network and never the host's loopback; an engine-side proxy and an
// in-container loopback relay enforce the same provider and credential policy as the
// native runner. Unbound sessions use the runtime's default network; the
// engine's loopback endpoints (tool-call hook, MCP server, inference gateway) reach them
// through the same Unix-socket relay, never the host's network, including on SELinux hosts.
//
// ⛔ A SECRET NEVER TRAVELS IN ARGV. Argv is readable by every user on the host; a
// process's environment is readable only by its own user, which is where a native
// child's secrets already are. The explicit environment is therefore passed with
// `-e NAME`, which makes the CLI copy the value from its own environment into the
// container: argv carries the name and never the value. The few names the CLI itself
// reads (HOME, PATH, XDG_RUNTIME_DIR, …) are the exception: the session's value goes in
// argv as `-e NAME=value`, because the CLI must keep its own. Those are not secrets.
// The CLI's own environment is otherwise a short allowlist, never the engine's.

// SessionContainerLabel marks every container the engine starts, so one that outlives
// a crashed engine can be found: `podman ps --filter label=ai.olivares.session`.
const SessionContainerLabel = "ai.olivares.session"

const containerNamePrefix = "olivares-session-"

// containerRemoveTimeout bounds the cleanup call after a session ends.
const containerRemoveTimeout = 10 * time.Second

// containerClientEnv are the host variables the CLI itself needs: where its storage,
// runtime directory and socket are. They configure the CLI; none of them reaches the
// container.
var containerClientEnv = []string{
	"PATH", "HOME", "USER", "LANG", "LC_ALL", "TMPDIR",
	"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "DBUS_SESSION_BUS_ADDRESS",
	"CONTAINER_HOST", "CONTAINER_CONNECTION", "CONTAINERS_CONF",
	"DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CONTEXT",
}

// ContainerClientEnvNames returns the host variables a container CLI needs. It is for a
// service that drives its own image through the same runtime, so it reads the same
// allowlist as a session and cannot drift from it.
func ContainerClientEnvNames() []string { return append([]string(nil), containerClientEnv...) }

// containerSessionMayName are the CLI-owned names a session may carry a value for: where
// its own home and temporary files are. The rest steer the CLI (its daemon, its
// credentials), and a session's value for one would sit in argv.
var containerSessionMayName = map[string]bool{
	"PATH": true, "HOME": true, "USER": true, "LANG": true, "LC_ALL": true, "TMPDIR": true,
	"XDG_RUNTIME_DIR": true, "XDG_CONFIG_HOME": true, "XDG_DATA_HOME": true,
}

// PodmanLogDriver is the log driver the engine names on every podman run. Unnamed, podman
// takes journald wherever it can list /var/log/journal (containers/common's useJournald),
// so the output of a session, a sandbox or the Ollama service would also land in the
// host's journal and outlive the container; k8s-file keeps it in the container's own
// storage, removed with it. Where SELinux enforces, the engine may not list the journal
// (N-ENGINE-JOURNAL-LIST), podman already falls back to k8s-file, and naming it makes
// every host behave the same. Docker's driver is its daemon's setting, left alone.
const PodmanLogDriver = "--log-driver=k8s-file"

// ContainerRuntime is the container CLI the engine drives and the image sessions run in.
type ContainerRuntime struct {
	// Path is the podman or docker executable. Its base name tells the two apart.
	Path string
	// Image is where a session runs. It must hold what the tool shells out to (git,
	// a shell) and be compatible with the host's program, which is mounted into it.
	Image string
	// SELinux is true when the host enforces SELinux: mounts are then labeled (z) so
	// the container may read them.
	SELinux bool
	// ClientDir is a private directory of the engine (mode 0700, with no user bus) used as
	// XDG_RUNTIME_DIR when podman runs as a client of the account's podman.socket.
	ClientDir string
	// As is the account whose podman CheckImage asks, for a caller that is root and is not that account
	// (olivares doctor): a rootless podman keeps its images by account. Nil asks as the caller.
	As *user.User
	// Warn reports what the runner cannot return to a caller: a container it could not
	// remove after its session ended. Nil says nothing.
	Warn func(msg string, kv ...any)
	// foldersForTest replaces the folder check for a test whose container CLI is a stand-in
	// that starts nothing. Nothing outside this package's tests can set it, and
	// TestOnlyTestsReplaceTheContainerFolderCheck holds that no product file does.
	foldersForTest func(ctx context.Context, mounts []heldMount, argv []string) (args []string, dir string, wait func() error, release func(), err error)
}

func (rt ContainerRuntime) isPodman() bool {
	return strings.HasPrefix(filepath.Base(rt.Path), "podman")
}

// ready is the effect-free check behind the readiness read: the CLI is still there.
func (rt ContainerRuntime) ready() bool {
	_, err := exec.LookPath(rt.Path)
	return err == nil && rt.Image != ""
}

// imageCheckTimeout bounds the image query: a runtime that has not answered in time has
// not said the image is absent. A variable so a test can shorten it.
var imageCheckTimeout = 5 * time.Second

// imageCacheTTL is how long the last answer is reused. A variable so a test can shorten it.
var imageCacheTTL = 2 * time.Second

var prepareContainer = egress.PrepareContainer

// localImagePrefix marks an image only this host can hold. Any other name a registry may
// serve, and the runtime pulls it on first use, so its absence from the host says nothing.
const localImagePrefix = "localhost/"

// lastImageAnswer is the host-wide answer to the last image query. The readiness read is
// open to every viewer and each container launch asks too, so a runtime that is slow or
// wedged is asked once, not once per request. Its mutex guards the fields only; imageQuery
// admits one query at a time and a reader waiting for it leaves when its request ends.
var lastImageAnswer struct {
	sync.Mutex
	key   string
	at    time.Time
	state RunnerImageState
	err   error
}

var imageQuery = make(chan struct{}, 1)

// cachedImageAnswer returns the last answer when it is for key and still fresh.
func cachedImageAnswer(key string) (RunnerImageState, bool, error) {
	lastImageAnswer.Lock()
	defer lastImageAnswer.Unlock()
	if lastImageAnswer.key != key || time.Since(lastImageAnswer.at) >= imageCacheTTL {
		return RunnerImageUnknown, false, nil
	}
	return lastImageAnswer.state, true, lastImageAnswer.err
}

// CheckImage asks the runtime itself whether the session image is on this host. It starts
// no container and pulls nothing. Missing is the runtime's own "absent" for an image no
// registry could provide. Anything else is Unknown, never Missing: an image the runtime
// would pull, a runtime that cannot be asked, a request that was canceled. The error is
// set only when the runtime was asked and gave no usable answer, and says why in one line,
// so a broken runtime is not mistaken for a ready one.
func (rt ContainerRuntime) CheckImage(ctx context.Context) (RunnerImageState, error) {
	if rt.Path == "" || !strings.HasPrefix(rt.Image, localImagePrefix) {
		return RunnerImageUnknown, nil
	}
	key := rt.Path + "\x00" + rt.Image + "\x00" + rt.ClientDir
	if rt.As != nil {
		key += "\x00" + rt.As.Uid
	}
	if state, ok, err := cachedImageAnswer(key); ok {
		return state, err
	}
	select {
	case imageQuery <- struct{}{}:
		defer func() { <-imageQuery }()
	case <-ctx.Done():
		return RunnerImageUnknown, nil
	}
	// A query that ran while this reader waited has answered for it too.
	if state, ok, err := cachedImageAnswer(key); ok {
		return state, err
	}
	state, err := rt.queryImage(ctx)
	if ctx.Err() == nil { // a canceled request says nothing about the host: keep no answer
		lastImageAnswer.Lock()
		lastImageAnswer.key, lastImageAnswer.at, lastImageAnswer.state, lastImageAnswer.err = key, time.Now(), state, err
		lastImageAnswer.Unlock()
	}
	return state, err
}

func (rt ContainerRuntime) queryImage(ctx context.Context) (RunnerImageState, error) {
	runCtx, cancel := context.WithTimeout(ctx, imageCheckTimeout)
	defer cancel()
	// podman answers in its exit code (0 present, 1 absent, 125 could not ask) and prints
	// nothing; Docker has no such command and says "No such image" when `image inspect`
	// finds nothing.
	args := []string{"image", "inspect", "--format", "{{.Id}}", rt.Image}
	if rt.isPodman() {
		args = []string{"image", "exists", rt.Image}
	}
	cmd := exec.CommandContext(runCtx, rt.Path, args...) // #nosec G204 -- the runtime path is operator-detected and the arguments are built here without a shell
	cmd.Dir = "/"
	if rt.As == nil {
		cmd.Env = rt.clientEnviron()
	} else if err := asAccount(cmd, rt.As); err != nil {
		return RunnerImageUnknown, err
	}
	// The timeout kills the CLI; WaitDelay stops a helper that inherited its pipes from
	// holding this call past it.
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return RunnerImagePresent, nil
	}
	base := filepath.Base(rt.Path)
	said := strings.TrimSpace(string(out))
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return RunnerImageUnknown, nil
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		return RunnerImageUnknown, fmt.Errorf("%s did not answer within %s", base, imageCheckTimeout)
	case !errors.As(err, &exit):
		return RunnerImageUnknown, fmt.Errorf("%s could not be asked: %w", base, err)
	case rt.isPodman() && exit.ExitCode() == 1 && podmanSaidAbsent(said):
		return RunnerImageMissing, nil
	case !rt.isPodman() && imageAbsentMessage(said):
		return RunnerImageMissing, nil
	}
	line, _, _ := strings.Cut(said, "\n")
	if _, msg, ok := podmanLogRecord(line); ok && rt.isPodman() {
		line = msg // the record's message, not its clock: two reads of one host say the same
	}
	if len(line) > 200 {
		line = line[:200]
	}
	return RunnerImageUnknown, fmt.Errorf("%s answered %q (exit %d), which is not an image verdict", base, line, exit.ExitCode())
}

// imageAbsentMessage reads what `docker image inspect` says for an image that is not there:
// Docker's own "No such image", and the wording of podman behind a docker-named command.
func imageAbsentMessage(said string) bool {
	said = strings.ToLower(said)
	return strings.Contains(said, "no such image") || strings.Contains(said, "image not known")
}

// podmanSaidAbsent reports whether podman's output is only its own environment warnings.
// It prints them while still answering "absent" in the exit code: as WARN[0000] lines on a
// terminal, and as warning records (podmanLogRecord) when its stderr is not one, which is
// how the engine asks. Neither is a verdict, while an Error line or record is one.
func podmanSaidAbsent(said string) bool {
	for _, line := range strings.Split(said, "\n") {
		line = strings.TrimSpace(line)
		if level, _, ok := podmanLogRecord(line); line != "" && !strings.HasPrefix(line, "WARN[") && (!ok || level != "warning") {
			return false
		}
	}
	return true
}

// podmanRecord is a log record as podman writes it when its stderr is not a terminal:
// time="2026-11-27T11:08:52Z" level=warning msg="…".
var podmanRecord = regexp.MustCompile(`^time="[^"]*" level=([a-z]+) msg=("(?:[^"\\]|\\.)*")`)

// podmanLogRecord reads one such record: its level and its message, unquoted.
func podmanLogRecord(line string) (level, msg string, ok bool) {
	m := podmanRecord.FindStringSubmatch(line)
	if m == nil {
		return "", "", false
	}
	msg, err := strconv.Unquote(m[2])
	if err != nil {
		return "", "", false
	}
	return m[1], msg, true
}

type containerRunner struct {
	rt     ContainerRuntime
	native *procRunner // the same pipes, pumps and teardown as a native child
}

// NewContainerRunner returns the Runner for isolation=container over the stdio pipes.
// It refuses any other isolation: routing is NewRunnerWithContainers' job.
func NewContainerRunner(rt ContainerRuntime) Runner { return newContainerRunner(rt) }

func newContainerRunner(rt ContainerRuntime) *containerRunner {
	return &containerRunner{rt: rt, native: &procRunner{lineCap: maxOutputLine}}
}

func (cr *containerRunner) Launch(ctx context.Context, spec LaunchSpec) (proc Process, err error) {
	// A container session runs the engine's binary from its path (the runtime binds the file into
	// the container; container_program_linux.go says when it binds a copy): while an update has
	// replaced that file and the engine has not restarted yet, a refusal says so, with its remedy.
	defer func() {
		if err != nil && confine.ImageReplaced() {
			err = fmt.Errorf("%w; %s", err, confine.EngineReplacedRemedy)
		}
	}()
	if spec.Isolation != IsolationContainer {
		return nil, fmt.Errorf("sessions: the container runner runs isolation %q only, not %q", IsolationContainer, spec.Isolation)
	}
	if strings.TrimSpace(spec.Program) == "" {
		return nil, errors.New("sessions: launch spec has no program")
	}
	if err := validateExplicitEnv(spec.Env); err != nil {
		return nil, err
	}
	if err := refuseOutsideEngineDomain(); err != nil {
		return nil, err
	}
	if spec.ConfinementMounts.Refused != nil {
		return nil, spec.ConfinementMounts.Refused // the folder's Git guard cannot hold (gitMounts)
	}
	if err := refuseOlderSELinuxPolicy(); err != nil {
		return nil, err
	}
	refuseLauncherMismatch := cr.rt.SELinux && confine.SELinuxEnforcingConfined()
	if spec.ManagedToolsRoot != "" {
		var envStrings []string
		for _, e := range spec.Env {
			envStrings = append(envStrings, e.Name+"="+e.Value)
		}
		res, inspectErr := confine.InspectManagedLauncher(spec.Program, append([]string{spec.Program}, spec.Args...), envStrings, confine.ManagedLauncherOptions{
			ManagedToolsRoot: spec.ManagedToolsRoot,
			RefuseOnMismatch: refuseLauncherMismatch,
		})
		if inspectErr != nil {
			return nil, &runErr{http.StatusBadGateway, inspectErr.Error()}
		}
		if res.Mismatch != nil {
			if cr.rt.Warn != nil {
				cr.rt.Warn("sessions: managed tool launcher mismatch; falling back to vendor launcher",
					"tool", res.Mismatch.Tool, "script", res.Mismatch.Script, "reason", res.Mismatch.Reason, "program", spec.Program)
			} else {
				slog.Warn("sessions: managed tool launcher mismatch; falling back to vendor launcher",
					"tool", res.Mismatch.Tool, "script", res.Mismatch.Script, "reason", res.Mismatch.Reason, "program", spec.Program)
			}
		}
	}
	if spec.NetworkPolicy == nil {
		spec.NetworkPolicy = engineLoopbackPolicy(spec)
	}
	releaseNetwork := func() {}
	originalProgram := spec.Program
	var waitReady func() error
	program, releaseProgram, err := containerProgram()
	if err != nil {
		return nil, err
	}
	launched := false
	defer func() {
		if !launched {
			releaseProgram()
		}
	}()
	engine := program.path
	spec.engineProgram = program
	if spec.NetworkPolicy != nil {
		originalBinds, err := containerBinds(spec)
		if err != nil {
			return nil, err
		}
		// The relay's key in the run's own directory, mounted read-only (run_origin.go): a copy,
		// so the launch's policy, which a companion shares, is unchanged.
		policy := *spec.NetworkPolicy
		keyFile, err := keyDirFile(spec.KeyDir, "relay", ".key")
		if err != nil {
			return nil, err
		}
		policy.KeyFile = keyFile
		policy.ManagedToolsRoot = spec.ManagedToolsRoot
		policy.RefuseLauncherMismatch = refuseLauncherMismatch
		args, dir, ready, release, err := prepareContainer(ctx, policy, append([]string{spec.Program}, spec.Args...))
		if err != nil {
			return nil, networkBoundaryErr(err)
		}
		releaseNetwork, waitReady = release, ready
		spec.Program, spec.Args = engine, args
		spec.Binds = append(originalBinds,
			ContainerBind{HostPath: engine, Target: engine, ReadOnly: true, NoRelabel: true},
			ContainerBind{HostPath: dir, Target: dir, ReadOnly: true})
		if keyFile != "" {
			spec.Binds = append(spec.Binds, ContainerBind{HostPath: keyFile, Target: keyFile, ReadOnly: true})
		}
	}
	defer func() {
		if !launched {
			releaseNetwork()
		}
	}()
	// Every container starts through the engine's own program, which checks that each
	// folder mounted is the one the engine holds before it executes the tool or the relay
	// (container_folders_linux.go). There is no launch without it: a container that does
	// not report the check is stopped, and the session does not start.
	waitFolders, releaseFolders, err := cr.folderCheck(ctx, engine, &spec, refuseLauncherMismatch)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !launched {
			releaseFolders()
		}
	}()
	envArgs, cliEnv, err := containerEnv(spec)
	if err != nil {
		return nil, err
	}
	name, err := containerName()
	if err != nil {
		return nil, err
	}
	passwdBinds, forgetPasswd, err := cr.engineUserBinds()
	if err != nil {
		return nil, err
	}
	args, err := cr.runArgs(spec, name, envArgs, passwdBinds, originalProgram)
	if err != nil {
		forgetPasswd()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, cr.rt.Path, args...) // #nosec G204 -- the runtime path is operator-detected and the arguments are built here without a shell
	cmd.Dir = "/"
	launchClientEnv := cr.rt.clientEnviron()
	cmd.Env = append(slices.Clone(launchClientEnv), cliEnv...)
	// The CLI forwards a TERM to the container; the default KILL would leave a
	// container the daemon owns running after the engine stopped.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	if spec.WaitDelay > 0 {
		cmd.WaitDelay = spec.WaitDelay
	}
	var ended atomic.Bool // the CLI ended on its own: set before the folder check's socket closes
	p, err := cr.native.launchPipes(cmd, spec.WaitDelay, spec.StripImageData, withGoBuildCacheBound(func() {
		ended.Store(true)
		cr.removeWithEnv(name, launchClientEnv)
		if spec.ContainerIDFile != "" {
			_ = os.Remove(spec.ContainerIDFile)
		}
		forgetPasswd()
		releaseNetwork()
		releaseFolders()
		releaseProgram()
	}, spec.Env), false, nil)
	if err != nil {
		forgetPasswd()
		return nil, err
	}
	launched = true
	if spec.OnStart != nil {
		spec.OnStart(p.PID())
	}
	if spec.OnContainer != nil {
		cli, container, inspectEnv := cr.rt.Path, name, slices.Clone(launchClientEnv)
		spec.OnContainer(func() (string, error) { return containerGroupOf(cli, container, inspectEnv) })
	}
	if err := waitFolders(); err != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), containerRemoveTimeout)
		defer cancel()
		runtime, endedItself := filepath.Base(cr.rt.Path), ended.Load() && ctx.Err() == nil
		stopErr := p.Stop(stopCtx)
		if endedItself && errors.Is(err, errNoFolderReport) {
			return p, errors.Join(containerEndedAnswer(runtime, p, cliEnv, stopErr), stopErr)
		}
		return p, errors.Join(containerFolderAnswer(err, runtime), stopErr)
	}
	if waitReady != nil {
		if err := waitReady(); err != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), containerRemoveTimeout)
			defer cancel()
			return p, errors.Join(networkBoundaryErr(err), p.Stop(stopCtx))
		}
	}
	return p, nil
}

// folderCheck makes the engine's folder check the first process of the container spec
// describes: it puts the check in front of the program (the tool, or the network relay
// Launch already put there), mounts the engine's program and the check's socket, and
// returns the wait for the container's report, whose error containerFolderAnswer turns into
// the answer, and the release of the socket.
func (cr *containerRunner) folderCheck(ctx context.Context, engine string, spec *LaunchSpec, refuseLauncherMismatch bool) (wait func() error, release func(), err error) {
	mounts, err := heldMountsOf(*spec)
	if err != nil && cr.rt.foldersForTest == nil {
		return nil, nil, err
	}
	// The mounts as they stand, the program's among them, before the program becomes the engine's.
	binds, err := containerBinds(*spec)
	if err != nil {
		return nil, nil, err
	}
	// The check's key in the run's own directory, mounted read-only (run_origin.go).
	keyFile, err := keyDirFile(spec.KeyDir, "check", ".key")
	if err != nil {
		return nil, nil, err
	}
	prepare := func(ctx context.Context, mounts []heldMount, argv []string) ([]string, string, func() error, func(), error) {
		return prepareContainerFoldersWithLauncher(ctx, keyFile, mounts, spec.ManagedToolsRoot, refuseLauncherMismatch, argv)
	}
	if cr.rt.foldersForTest != nil {
		prepare = cr.rt.foldersForTest
	}
	runtime := filepath.Base(cr.rt.Path)
	args, dir, wait, release, err := prepare(ctx, mounts, append([]string{spec.Program}, spec.Args...))
	if err != nil {
		return nil, nil, containerFolderAnswer(err, runtime)
	}
	if dir == "" {
		// A test's stand-in: the launch as it was.
		return wait, release, nil
	}
	spec.Program, spec.Args = engine, args
	spec.Binds = append(binds,
		ContainerBind{HostPath: engine, Target: engine, ReadOnly: true, NoRelabel: true},
		ContainerBind{HostPath: dir, Target: dir, ReadOnly: true})
	if keyFile != "" {
		spec.Binds = append(spec.Binds, ContainerBind{HostPath: keyFile, Target: keyFile, ReadOnly: true})
	}
	return wait, release, nil
}

// engineUserBinds gives a Docker session an /etc/passwd entry for the engine's id. Docker
// runs the process as --user uid:gid and writes no entry for that id, and OpenSSH refuses
// to run without one ("No user exists for uid"). Podman writes the entry itself, and root
// has one in every image. The file holds root and the engine user only; it is removed
// when the session ends.
func (cr *containerRunner) engineUserBinds() ([]ContainerBind, func(), error) {
	uid, gid := os.Geteuid(), os.Getegid()
	if cr.rt.isPodman() || uid == 0 {
		return nil, func() {}, nil
	}
	dir, err := confine.ChildTempDir()
	if err != nil {
		return nil, func() {}, fmt.Errorf("sessions: the session's passwd directory: %w", err)
	}
	forget := func() { confine.RemoveChildTemp(dir) }
	path := filepath.Join(dir, "passwd")
	if err := os.WriteFile(path, passwdEntries(uid, gid), 0o644); err != nil {
		forget()
		return nil, func() {}, fmt.Errorf("sessions: the session's passwd file: %w", err)
	}
	return []ContainerBind{{HostPath: path, Target: "/etc/passwd", ReadOnly: true}}, forget, nil
}

// passwdEntries is the session's /etc/passwd: root, and the engine's id under the name the
// host gives it ("olivares" when the host has none).
func passwdEntries(uid, gid int) []byte {
	name := "olivares"
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil && u.Username != "" && !strings.ContainsAny(u.Username, ":\n\r\x00") {
		name = u.Username
	}
	return []byte(fmt.Sprintf("root:x:0:0:root:/:/bin/sh\n%s:x:%d:%d:%s:/tmp:/bin/sh\n", name, uid, gid, name))
}

// runArgs is everything after the CLI's name. Order matters in one place only: the
// image ends the options and the program and its arguments follow it untouched.
func (cr *containerRunner) runArgs(spec LaunchSpec, name string, envArgs []string, passwdBinds []ContainerBind, originalProgram ...string) ([]string, error) {
	program := spec.Program
	if len(originalProgram) > 0 {
		program = originalProgram[0]
	}
	size, _, err := sessionTmpLimit()
	if err != nil {
		return nil, err
	}
	// The root is read-only; /tmp and /var/tmp are the container's own, where programs write
	// scratch files by name, held to the size a native session's are (SessionTmpMaxEnv), and go
	// with it. Only the size: podman refuses nr_inodes among --tmpfs options («unknown mount
	// option»), so the number of files is the runtime's default; what they hold counts toward
	// the container's memory.
	tmpfs := fmt.Sprintf(":rw,exec,nosuid,nodev,size=%d", size)
	args := []string{
		"run", "--rm", "-i", "--name", name, "--label", SessionContainerLabel + "=1",
		"--read-only", "--tmpfs", "/tmp" + tmpfs, "--tmpfs", "/var/tmp" + tmpfs,
		"--cap-drop=ALL", "--security-opt=no-new-privileges",
		// The program is what runs, not whatever the image's entrypoint wraps it in.
		"--entrypoint", "",
	}
	if spec.ContainerIDFile != "" {
		// The runtime writes the container's id there: the run's origin tells the container's
		// processes by it (run_origin.go).
		args = append(args, "--cidfile", spec.ContainerIDFile)
	}
	if cr.rt.isPodman() {
		args = append(args, PodmanLogDriver)
	}
	useInit := !cr.rt.isPodman()
	if cr.rt.Image == "" || strings.HasPrefix(cr.rt.Image, "-") || strings.ContainsAny(cr.rt.Image, " \t\r\n\x00") {
		return nil, fmt.Errorf("sessions: %q is not a container image name", cr.rt.Image)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if cr.rt.isPodman() && uid != 0 {
		// Rootless podman maps the engine user to root inside by default, and tools
		// refuse their unattended modes as root; keep the real id instead.
		args = append(args, "--userns=keep-id")
	} else {
		// A daemon runs as root, so files the session writes in the folder would be
		// root's unless the container runs as the engine user.
		args = append(args, "--user", fmt.Sprintf("%d:%d", uid, gid))
	}
	args = append(args, envArgs...)
	switch {
	case spec.NetworkPolicy != nil && (spec.NetworkPolicy.OwnNetwork || spec.NetworkPolicy.OpensNetwork()):
		// The runtime's own network: the organisation's network, routed as the runtime routes a
		// container (rootless pasta or slirp4netns, a bridge), never to the host's loopback. The
		// bound provider and the engine's loopback endpoints arrive through the relay, and the
		// provider key stays in the engine's proxy.
	case spec.NetworkPolicy != nil:
		// An offline session (a stopped session's own Git) has no network, nor has a program held
		// to its listed hosts, which it reaches through the relay.
		args = append(args, "--network=none")
	case reachesEngineLoopback(spec):
		return nil, errors.New("sessions: container loopback endpoints require a network relay, never host networking")
	}
	if filepath.IsAbs(spec.Dir) {
		args = append(args, "-w", spec.Dir)
	}

	binds, err := containerBinds(spec)
	if err != nil {
		return nil, err
	}
	if !bindCovers(binds, "/etc/passwd") {
		binds = append(binds, passwdBinds...)
	}
	for _, b := range binds {
		if err := b.valid(); err != nil {
			return nil, err
		}
		// A path the Olivares policy labels (the tool's folder, the workspace, a run's files) keeps its label: a :z
		// would make it container_file_t and take it from native sessions. A probe error refuses the launch,
		// never silently turns into a generic :z mount or a plain container_t process.
		if cr.rt.SELinux {
			label, err := hostSELinuxType(b.HostPath)
			if err != nil {
				return nil, fmt.Errorf("sessions: cannot read the SELinux label of %s: %w", b.HostPath, err)
			}
			if strings.HasPrefix(label, "olivares_") {
				b.NoRelabel = true
			}
		}
		args = append(args, "-v", b.volume(cr.rt.SELinux))
	}
	if home := containerHome(spec); home != "" && !bindCovers(binds, home) {
		if strings.ContainsAny(home, ":,\n\r\x00") {
			return nil, fmt.Errorf("sessions: HOME %q cannot be a tmpfs in a container: it has a ':' or ','", home)
		}
		args = append(args, "--tmpfs", fmt.Sprintf("%s:rw,nosuid,nodev,mode=0700,uid=%d,gid=%d", home, uid, gid))
	}
	// On the Olivares Server a session's container starts in the dedicated relay domain: its first process is the engine's
	// folder check (and, under a network policy, the relay), which enters the tool's own SELinux domain, holding exactly a
	// native session's rights, only by its exec of the tool. The label follows the program's own label, set by the policy,
	// never the request; another SELinux host keeps the runtime's default. A probe error refuses the launch.
	if cr.rt.SELinux {
		label, err := hostSELinuxType(program)
		if err != nil {
			return nil, fmt.Errorf("sessions: cannot read the SELinux label of %s: %w", spec.Program, err)
		}
		toolExecutable := isContainerToolSELinuxType(label)
		if spec.NetworkPolicy != nil && !toolExecutable {
			return nil, fmt.Errorf("sessions: a network policy requires an Olivares tool executable, not %s", label)
		}
		if toolExecutable {
			useInit = false // runc, not docker-init, starts the check in the relay domain.
			args = append(args, "--security-opt", "label=type:olivares_container_relay_t")
		}
	}
	if useInit {
		args = append(args, "--init")
	}
	for _, device := range spec.CDIDevices {
		// Only a CDI name: a host path here would hand the container the node itself.
		if !validCDIDevice(device) {
			return nil, fmt.Errorf("sessions: %q is not a container device name", device)
		}
		args = append(args, "--device", device)
	}
	args = append(args, cr.rt.Image, spec.Program)
	return append(args, spec.Args...), nil
}

// engineEndpoint is an engine endpoint on loopback that a launch names; control is true
// for a tool-call hook or the session's MCP server, false for the inference gateway.
type engineEndpoint struct {
	url     string
	control bool
}

// engineLoopbackEndpoints are the launch's engine endpoints on a loopback address: the
// engine's own variables (OLIVARES_*: the hook endpoint), its inference gateway
// (ANTHROPIC_BASE_URL) and the session's MCP server (SessionMCPURL, EngineControls).
// Nothing else counts, so a value a person or a vault supplies cannot add one.
func engineLoopbackEndpoints(spec LaunchSpec) []engineEndpoint {
	candidates := []engineEndpoint{{spec.SessionMCPURL, true}}
	for _, u := range spec.EngineControls {
		candidates = append(candidates, engineEndpoint{u, true})
	}
	for _, e := range spec.Env {
		if strings.HasPrefix(e.Name, "OLIVARES_") || e.Name == "ANTHROPIC_BASE_URL" {
			candidates = append(candidates, engineEndpoint{e.Value, e.Name != "ANTHROPIC_BASE_URL"})
		}
	}
	var loopback []engineEndpoint
	for _, c := range candidates {
		u, err := url.Parse(c.url)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			loopback = append(loopback, c)
		}
	}
	return loopback
}

func reachesEngineLoopback(spec LaunchSpec) bool { return len(engineLoopbackEndpoints(spec)) > 0 }

// engineLoopbackPolicy is the relay a container with its own network needs to reach the
// engine on loopback: nil when the launch names no such endpoint. The engine proxy admits
// only these endpoints (the hook and MCP paths, the gateway) over a Unix socket the runner
// mounts, and the container keeps the runtime's network without the host's loopback.
func engineLoopbackPolicy(spec LaunchSpec) *egress.Policy {
	endpoints := engineLoopbackEndpoints(spec)
	if len(endpoints) == 0 {
		return nil
	}
	// Its proxy runs in the engine and carries the session's calls to these endpoints: it stamps
	// them with the run's origin, as the proxy of a policy the launch built does.
	p := &egress.Policy{OwnNetwork: true, Origin: spec.Origin}
	for _, e := range endpoints {
		if e.control {
			p.Controls = append(p.Controls, e.url)
		} else {
			p.Providers = append(p.Providers, e.url)
		}
	}
	return p
}

// containerBinds is the program, the workspace and the module's other binds, in the
// order they are mounted, one per target. Two mounts of one target are one mount: the
// stricter of the two when they name the same source, a refusal when they do not.
func containerBinds(spec LaunchSpec) ([]ContainerBind, error) {
	var all []ContainerBind
	if filepath.IsAbs(spec.Program) {
		// The host's own program, read-only, at the path the launch already names. A
		// program the host does not have is a configuration fact, not something to
		// leave for the image to fail on.
		host := spec.Program
		if host == spec.engineProgram.path {
			host = spec.engineProgram.source
		}
		resolved, err := filepath.EvalSymlinks(host)
		if err != nil {
			return nil, fmt.Errorf("sessions: the tool's program cannot be mounted in the container: %w", err)
		}
		if info, err := os.Stat(resolved); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("sessions: the tool's program %q is not a file", spec.Program)
		}
		all = append(all, ContainerBind{HostPath: resolved, Target: spec.Program, ReadOnly: true})
		progDir, resolvedDir := filepath.Dir(host), filepath.Dir(resolved)
		for _, dir := range confine.ProgramReadDirs(host) {
			clean := filepath.Clean(dir)
			if clean == progDir || clean == resolvedDir || isContainerSystemDir(clean) {
				continue
			}
			all = append(all, ContainerBind{HostPath: clean, Target: clean, ReadOnly: true})
		}
	}
	if ws := spec.Workspace; ws != nil {
		all = append(all, ContainerBind{HostPath: ws.HostPath, Target: ws.ContainerTarget, ReadOnly: ws.ReadOnly})
	}
	all = append(all, spec.Binds...)
	if engine := spec.engineProgram; engine.source != engine.path {
		// The private copy, which SELinux may label for the container as it does a session's folder.
		for i := range all {
			if all[i].HostPath == engine.path {
				all[i].HostPath, all[i].NoRelabel = engine.source, false
			}
		}
	}
	if len(spec.HeldFolders) > 0 {
		for i := range all {
			if slices.ContainsFunc(spec.HeldFolders, func(h string) bool { return pathsOverlap(all[i].HostPath, h) }) {
				all[i].ReadOnly = true
			}
		}
	}

	var binds []ContainerBind
	at := make(map[string]int, len(all))
	for _, b := range all {
		i, dup := at[b.Target]
		switch {
		case !dup:
			at[b.Target] = len(binds)
			binds = append(binds, b)
		case binds[i].HostPath != b.HostPath:
			return nil, fmt.Errorf("sessions: %q is the mount point of both %q and %q", b.Target, binds[i].HostPath, b.HostPath)
		default:
			binds[i].ReadOnly = binds[i].ReadOnly || b.ReadOnly
			binds[i].NoRelabel = binds[i].NoRelabel || b.NoRelabel
		}
	}
	return binds, nil
}

func (b ContainerBind) valid() error {
	for _, p := range []string{b.HostPath, b.Target} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || strings.ContainsAny(p, ":,\n\r\x00") {
			return fmt.Errorf("sessions: %q cannot be mounted in a container: a mount path is absolute, clean and has no ':' or ','", p)
		}
	}
	// Docker makes a missing source a directory owned by root, in the person's folder.
	if _, err := os.Lstat(b.HostPath); err != nil {
		return fmt.Errorf("sessions: %q cannot be mounted in a container: %w", b.HostPath, err)
	}
	return nil
}

// hostSELinuxType is the SELinux type of a host path. Tests replace it; probe errors refuse an SELinux launch.
var hostSELinuxType = selinuxFileType

// volume is the -v form of the mount. The SELinux label is not applied to a bind marked
// NoRelabel (the engine's own program, the host's policy) or to the host's own program
// under /usr: those are already readable to a container, and relabelling them would
// change what the host itself may run or read.
func (b ContainerBind) volume(selinux bool) string {
	var opts []string
	if b.ReadOnly {
		opts = append(opts, "ro")
	}
	if selinux && !b.NoRelabel && !strings.HasPrefix(b.HostPath, "/usr/") {
		opts = append(opts, "z")
	}
	out := b.HostPath + ":" + b.Target
	if len(opts) > 0 {
		out += ":" + strings.Join(opts, ",")
	}
	return out
}

// containerHome is the HOME the session was given, or "" when it names none. A launch
// that names none is given /tmp (containerEnv).
func containerHome(spec LaunchSpec) string {
	for _, e := range spec.Env {
		if e.Name == envUserHome && filepath.IsAbs(e.Value) {
			return filepath.Clean(e.Value)
		}
	}
	return ""
}

// bindCovers reports whether a mount already provides path (it is a target, or inside one).
func bindCovers(binds []ContainerBind, path string) bool {
	for _, b := range binds {
		if path == b.Target || strings.HasPrefix(path, strings.TrimSuffix(b.Target, "/")+"/") {
			return true
		}
	}
	return false
}

// containerEnv is the session's environment as `-e` arguments plus the variables the CLI
// must hold so it can copy them (see the note at the top). The host names a launch
// allowlists (EnvAllow) come along; nothing else of the engine's does.
//
// A name that would change how the CLI itself runs (a library to preload, where it
// finds its daemon or registry credentials, a proxy) is refused unless it is one of the
// names the CLI owns, whose session value goes in argv and leaves the CLI's alone.
func containerEnv(spec LaunchSpec) (args, cliEnv []string, err error) {
	cliOwns := make(map[string]bool, len(containerClientEnv))
	for _, name := range containerClientEnv {
		cliOwns[name] = true
	}
	seen := make(map[string]bool, len(spec.Env))
	add := func(name, value string) error {
		seen[name] = true
		if containerSessionMayName[name] {
			args = append(args, "-e", name+"="+value)
			return nil
		}
		if cliOwns[name] || cliAffectingEnv(name) {
			return fmt.Errorf("sessions: %s cannot be passed to a container session: the container CLI would read it too", name)
		}
		args = append(args, "-e", name)
		cliEnv = append(cliEnv, name+"="+value)
		return nil
	}
	for _, e := range spec.Env {
		if validEnvName(e.Name) && !seen[e.Name] {
			if err := add(e.Name, e.Value); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, name := range spec.EnvAllow {
		name = strings.TrimSpace(name)
		if seen[name] || !validEnvName(name) || forbiddenInheritedEnvName(name) || engineSecretEnvName(name) {
			continue
		}
		if value, ok := os.LookupEnv(name); ok {
			if err := add(name, value); err != nil {
				return nil, nil, err
			}
		}
	}
	if !seen[envUserHome] {
		// The root filesystem is read-only; /tmp is the one place a tool without a home
		// can keep its state.
		args = append(args, "-e", envUserHome+"=/tmp")
	}
	return args, cliEnv, nil
}

// cliAffectingEnv names the variables that change how a container CLI (or the loader
// that starts it) behaves.
func cliAffectingEnv(name string) bool {
	upper := strings.ToUpper(name)
	for _, prefix := range []string{"LD_", "PODMAN_", "CONTAINER_", "CONTAINERS_", "DOCKER_", "REGISTRY_", "SSL_CERT_", "DBUS_"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return strings.HasSuffix(upper, "_PROXY")
}

func containerName() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("sessions: container name: %w", err)
	}
	return containerNamePrefix + hex.EncodeToString(raw[:]), nil
}

// containerClientEnviron is the CLI's own environment: the allowlisted names, from the engine's.
func containerClientEnviron() []string {
	var out []string
	for _, name := range containerClientEnv {
		if value, ok := os.LookupEnv(name); ok {
			out = append(out, name+"="+value)
		}
	}
	return out
}

// clientEnviron is containerClientEnviron for this runtime. A podman that cannot make a container
// itself is a client of the account's own podman service (podmanService) with a private runtime
// directory that carries no user D-Bus socket.
func (rt ContainerRuntime) clientEnviron() []string {
	env := containerClientEnviron()
	if !rt.isPodman() {
		return env
	}
	service := podmanService()
	if service == "" {
		return env
	}
	if err := privateClientDir(rt.ClientDir); err != nil {
		if rt.Warn != nil {
			rt.Warn("sessions: the podman client's directory cannot be used", "dir", rt.ClientDir, "error", err.Error())
		}
		return env
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") || strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=")
	})
	return append(env, "CONTAINER_HOST="+service, "XDG_RUNTIME_DIR="+rt.ClientDir)
}

// userRuntimeRoot is where systemd keeps each account's runtime directory. Tests stand in for it.
var userRuntimeRoot = "/run/user"

// asAccount makes cmd, a podman query, run as the account u: its user and group and no other group, its home, and
// its runtime directory while it has one. With the account's podman.socket on, the query goes to that service, which
// is where the packaged engine's container sessions go (podmanService). Of the caller's environment it keeps the
// program path and the language.
func asAccount(cmd *exec.Cmd, u *user.User) error {
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return fmt.Errorf("account %s has the user number %q", u.Username, u.Uid)
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return fmt.Errorf("account %s has the group number %q", u.Username, u.Gid)
	}
	cmd.Env = []string{"HOME=" + u.HomeDir, "USER=" + u.Username}
	for _, name := range []string{"PATH", "LANG", "LC_ALL"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	dir := filepath.Join(userRuntimeRoot, u.Uid)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		cmd.Env = append(cmd.Env, "XDG_RUNTIME_DIR="+dir)
		socket := filepath.Join(dir, "podman", "podman.sock")
		if info, err := os.Lstat(socket); err == nil && info.Mode()&os.ModeSocket != 0 {
			cmd.Env = append(cmd.Env, "CONTAINER_HOST=unix://"+socket)
		}
	}
	if int(uid) != os.Geteuid() {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: []uint32{}}}
	}
	return nil
}

// removeWithEnv deletes the container by name once the session has ended, using the
// client environment captured when the container was launched. --rm already did when the
// container exited cleanly, so "no such container" is the usual answer and says nothing.
// Any other failure leaves a container running or stopped under the session's name, which
// the runner cannot return to a caller (the session is over): it is reported through Warn
// with the name, and SessionContainerLabel finds it.
func (cr *containerRunner) removeWithEnv(name string, clientEnv []string) {
	ctx, cancel := context.WithTimeout(context.Background(), containerRemoveTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cr.rt.Path, "rm", "-f", name) // #nosec G204 -- the name is generated here
	cmd.Dir = "/"
	cmd.Env = clientEnv
	out, err := cmd.CombinedOutput()
	if err == nil || cr.rt.Warn == nil || strings.Contains(strings.ToLower(string(out)), "no such") {
		return
	}
	text := strings.TrimSpace(string(out))
	if len(text) > 300 {
		text = text[:300]
	}
	cr.rt.Warn("sessions: a session's container could not be removed after it ended; remove it by name",
		"container", name, "error", err.Error(), "output", text)
}

// InspectLaunch answers the readiness read without starting anything: the CLI is
// present, the session image is on the host, and the host's program is an executable.
func (cr *containerRunner) InspectLaunch(ctx context.Context, in RunnerInspection) (RunnerObservation, error) {
	out := RunnerObservation{Isolation: RunnerIsolationUnsupported}
	if in.Isolation == IsolationContainer && cr.rt.ready() {
		out.Isolation = RunnerIsolationSupported
		var err error
		out.Image, err = cr.rt.CheckImage(ctx)
		if err != nil {
			// Asked, no usable answer. The read says unavailable — not ready, and not
			// missing, which would send the operator to build an image that may already
			// be there — while the operator finds why in the log. The launch is not
			// refused here: the runtime itself decides when it runs.
			out.Image = RunnerImageUnavailable
			if cr.rt.Warn != nil {
				cr.rt.Warn("sessions: the container runtime could not say whether the session image is on this host",
					"image", cr.rt.Image, "error", err.Error())
			}
		}
	}
	out.Program = inspectProgramMetadata(in.Program)
	return out, nil
}

// containerRouter sends isolation=container to the container runner and everything
// else to the native runner, which keeps refusing what only another runner can hold.
type containerRouter struct {
	native    Runner
	container *containerRunner
}

// NewRunnerWithContainers adds the container runner to a native one: one Runner for the
// module, chosen per launch by the isolation the launch asks for. Without it a
// container launch is refused, as before.
func NewRunnerWithContainers(native Runner, rt ContainerRuntime) Runner {
	return &containerRouter{native: native, container: newContainerRunner(rt)}
}

// nativeRunner is the runner that starts a launch of this isolation as a process of the host,
// also where a container runtime is installed and the module's runner routes to both; nil when
// another runner starts it.
func (m *Module) nativeRunner(isolation Isolation) *procRunner {
	runner := m.rt.Runner
	if router, ok := runner.(*containerRouter); ok && isolation != IsolationContainer {
		runner = router.native
	}
	native, _ := runner.(*procRunner)
	return native
}

func (r *containerRouter) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	if spec.Isolation == IsolationContainer {
		return r.container.Launch(ctx, spec)
	}
	return r.native.Launch(ctx, spec)
}

func (r *containerRouter) InspectLaunch(ctx context.Context, in RunnerInspection) (RunnerObservation, error) {
	if in.Isolation == IsolationContainer {
		return r.container.InspectLaunch(ctx, in)
	}
	inspector, ok := r.native.(RunnerInspector)
	if !ok {
		return RunnerObservation{}, errors.New("sessions: the native runner cannot be inspected")
	}
	return inspector.InspectLaunch(ctx, in)
}

// ProvidesTransport is the native runner's: a container session bridges the same
// stdio pipes.
func (r *containerRouter) ProvidesTransport() cliruntime.Transport {
	if reporter, ok := r.native.(RunnerTransportReporter); ok {
		return reporter.ProvidesTransport()
	}
	return ""
}

// containerToolSELinuxTypes are the file types in the Olivares SELinux policy that
// transition olivares_container_relay_t into olivares_tool_t on exec.
// TestContainerToolSELinuxTypesMatchPolicy fails if policy adds or removes a
// relay-to-tool entrypoint transition without updating this list.
var containerToolSELinuxTypes = []string{
	"olivares_tool_exec_t",
	"olivares_tool_claude_exec_t",
	"olivares_tool_opencode_exec_t",
	"olivares_tool_vibe_exec_t",
}

func isContainerToolSELinuxType(label string) bool {
	return slices.Contains(containerToolSELinuxTypes, label)
}

// isContainerSystemDir reports host directories that must never be bind-mounted
// wholesale into a container because they would shadow the image's system files.
func isContainerSystemDir(dir string) bool {
	clean := filepath.Clean(dir)
	switch clean {
	case "/", "/bin", "/sbin", "/usr", "/usr/bin", "/usr/sbin", "/usr/local", "/usr/local/bin",
		"/lib", "/lib32", "/lib64", "/libx32", "/etc", "/tmp", "/var", "/var/tmp", "/proc", "/sys", "/dev", "/run":
		return true
	}
	return false
}
