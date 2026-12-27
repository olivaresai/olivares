// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// sessionGuardArg selects the session guard among the private reexec stages.
const sessionGuardArg = "--session-guard-v1"

// sessionGuardKillTreeArg selects the same guard with a typed cleanup outcome for
// the engine, used only by one-shot worktree setup commands: every guard kills the
// tree when its program exits, only this one reports whether it could.
const sessionGuardKillTreeArg = "--session-guard-kill-tree-v1"

// sessionGuardPrivateArg, right after the stage's flag, has the guard start the program as
// the only child of a process init (processInitArg) in a PID, mount and IPC namespace of its own.
const sessionGuardPrivateArg = "--private-processes"

// processInitArg selects the init of a private view of processes: the first process of its
// PID namespace, between the guard and the program.
const processInitArg = "--process-init-v1"

// sessionGuardCleanupFailedCode reports unconfirmed setup cleanup. Its trusted
// counterpart is the outcome byte, never this status alone or setup output.
const sessionGuardCleanupFailedCode = 125

// maxGuardFD bounds the descriptor number the guard is told: the engine passes a
// handful of descriptors, never thousands.
const maxGuardFD = 1024

// The kernel carries the parent-death signal to the process the engine starts,
// not across fork, and nothing runs after a kill -9. So the engine puts a guard
// in front of every session: a process that is its subreaper and so the parent
// of every process the session starts for itself, however it detaches (a double
// fork leaves the guard as parent; setsid leaves the process group, not the tree).
// The guard holds the read end of a pipe whose write end only the engine holds.
// The kernel closes it when the engine dies, and the guard then kills the tree.
//
// Checked before choosing it: a process group kill needs a live process to send
// it; a cgroup kill needs a delegated cgroup (this uid sits in the root cgroup) and
// a live writer; a PID namespace needs an unprivileged user namespace, which a host
// or container may refuse (`unshare --user --pid` fails with EPERM on the build
// host), and by the kernel's rules its init drops SIGTERM from outside, so a
// graceful Stop would turn into SIGKILL.
//
// The guard covers the session to its end: when the program it started exits —
// the tool finishing, or a stop's signal reaching it — the guard kills every
// remaining descendant before it exits, so a command the session left running
// in the background ends with the session even after it left the process group
// with setsid. A stop that has to escalate closes the guard's watch instead of
// killing the group: the guard then kills the whole tree rather than dying with
// it. What the guard cannot kill it says plainly on the diagnostic stream. A
// process in uninterruptible sleep cannot be killed until it wakes; the guard
// gives up on it after about ten seconds. A guard whose wait itself fails has no
// child left to wait for and ends without the pass.

// engineWatch is the engine's side of the guard's pipes. read and hold watch the
// engine's lifetime. outcomeRead receives the setup tree's typed cleanup outcome;
// outcomeWrite is the guard's end, closed here once the guard has started.
type engineWatch struct{ read, hold, outcomeRead, outcomeWrite *os.File }

// watchEngine puts the guard in front of cmd and returns the pipe's engine side.
// It runs last, after the confinement and network stages have rewritten cmd, so
// the guard is the process the engine starts and the stages below it are unchanged.
// The guard replaces the parent-death signal on the process the engine starts: a
// guard that is killed with the engine cannot kill the tree.
func watchEngine(cmd *exec.Cmd, killTreeOnExit bool) (*engineWatch, error) {
	// What Start would have reported for a program that cannot run, now that the
	// process the engine starts is the guard and always can.
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	program := cmd.Path
	if !filepath.IsAbs(program) && cmd.Dir != "" {
		program = filepath.Join(cmd.Dir, program) // the program starts after the chdir
	}
	var st syscall.Stat_t
	if err := syscall.Stat(program, &st); err != nil {
		return nil, &fs.PathError{Op: "fork/exec", Path: cmd.Path, Err: err}
	}
	if st.Mode&syscall.S_IFMT == syscall.S_IFDIR {
		return nil, &fs.PathError{Op: "fork/exec", Path: cmd.Path, Err: syscall.EACCES}
	}
	if err := unix.Access(program, unix.X_OK); err != nil {
		return nil, &fs.PathError{Op: "fork/exec", Path: cmd.Path, Err: err}
	}
	// The guard is the engine's own image, as every stage after it (confine.SelfImage).
	self, err := confine.SelfImage()
	if err != nil {
		return nil, fmt.Errorf("sessions: locate the engine binary for the session guard: %w", err)
	}
	read, hold, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("sessions: session guard pipe: %w", err)
	}
	var outcomeRead, outcomeWrite *os.File
	if killTreeOnExit {
		outcomeRead, outcomeWrite, err = os.Pipe()
		if err != nil {
			_ = read.Close()
			_ = hold.Close()
			return nil, fmt.Errorf("sessions: setup guard outcome pipe: %w", err)
		}
	}
	argv := cmd.Args
	if len(argv) == 0 {
		argv = []string{cmd.Path}
	}
	// A command that asked for a private view of processes (confine.PrivateProcesses) gets its
	// PID namespace below the guard: the guard keeps the engine's view, so its tree kill and the
	// way it ends, by the program's own signal, stay what they are.
	var private []string
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Cloneflags&syscall.CLONE_NEWPID != 0 {
		cmd.SysProcAttr.Cloneflags &^= syscall.CLONE_NEWPID
		private = []string{sessionGuardPrivateArg}
	}
	fd := 3 + len(cmd.ExtraFiles)
	cmd.ExtraFiles = append(cmd.ExtraFiles, read)
	stage := sessionGuardArg
	guardArgs := append([]string{self, confine.HelperArg, stage}, private...)
	guardArgs = append(guardArgs, strconv.Itoa(fd), cmd.Path, "--")
	if killTreeOnExit {
		stage = sessionGuardKillTreeArg
		cmd.ExtraFiles = append(cmd.ExtraFiles, outcomeWrite)
		guardArgs = append([]string{self, confine.HelperArg, stage}, private...)
		guardArgs = append(guardArgs, strconv.Itoa(fd), strconv.Itoa(fd+1), cmd.Path, "--")
	}
	cmd.Args = append(guardArgs, argv...)
	cmd.Path = self
	// os/exec kills the guard WaitDelay after a cancellation closed its watch: never
	// before its tree kill can end, or what it had not reached yet outlives it.
	if cmd.WaitDelay > 0 {
		cmd.WaitDelay = max(cmd.WaitDelay, treeKillBound)
	}
	if cmd.SysProcAttr != nil {
		cmd.SysProcAttr.Pdeathsig = 0
	}
	return &engineWatch{read: read, hold: hold, outcomeRead: outcomeRead, outcomeWrite: outcomeWrite}, nil
}

// started closes the engine's copy of the guard's end once the guard has it.
func (w *engineWatch) started() {
	if w != nil {
		_ = w.read.Close()
		_ = w.outcomeWrite.Close()
	}
}

// guardOutcome is the engine's read end of the setup's typed outcome channel.
func (w *engineWatch) guardOutcome() *os.File {
	if w == nil {
		return nil
	}
	return w.outcomeRead
}

// endLifetime closes only the lifetime watch. The outcome reader stays open until
// the process waiter collects the guard's verdict.
func (w *engineWatch) endLifetime() {
	if w != nil {
		_ = w.read.Close()
		_ = w.hold.Close()
	}
}

// close ends the watch: with the guard gone nothing reads the pipe any more.
func (w *engineWatch) close() {
	w.endLifetime()
	if w != nil {
		_ = w.outcomeRead.Close()
		_ = w.outcomeWrite.Close()
	}
}

// with returns release that also closes the watch. The write end must stay open
// while the session runs, so the closure is what keeps it from being collected.
func (w *engineWatch) with(release func()) func() {
	if w == nil {
		return release
	}
	return func() { w.close(); release() }
}

// SessionGuard is the session guard of a program started outside this package.
type SessionGuard struct{ watch *engineWatch }

// GuardSession puts the session guard in front of cmd, a program the caller starts
// itself. Call it last, after confinement rewrote cmd, so the guard is the process
// started; call Started once cmd has started. When the program exits, the guard
// kills what the session left running, including what left it with setsid. Stop the
// session with End, never by killing the process: that is the guard, and what left the
// session would outlive it. A cancellation of an exec.CommandContext command ends the
// watch for the same reason. A WaitDelay is raised to the bound of the guard's tree kill.
func GuardSession(cmd *exec.Cmd) (*SessionGuard, error) {
	watch, err := watchEngine(cmd, false)
	if err != nil {
		return nil, err
	}
	if cmd.Cancel != nil {
		cmd.Cancel = func() error { watch.endLifetime(); return nil }
	}
	return &SessionGuard{watch: watch}, nil
}

// Started closes the caller's copy of the guard's end once the guard has it.
func (g *SessionGuard) Started() { g.watch.started() }

// End closes the watch: the guard kills every process of the session and ends by
// SIGKILL. It escalates a stop without killing the guard first, and releases the
// watch once the program was reaped. A repeated call does nothing.
func (g *SessionGuard) End() { g.watch.close() }

// handlesSessionGuard reports whether args select the guard stage.
func handlesSessionGuard(args []string) bool {
	return len(args) > 0 && (args[0] == sessionGuardArg || args[0] == sessionGuardKillTreeArg)
}

// runSessionGuard is the guard stage: args are the stage's flag, the lifetime
// descriptor, the program's path, "--" and the program's argv. Setup adds an
// outcome descriptor after the lifetime descriptor. It returns the program's exit
// code, or ends by the signal that ended the program.
// guardArgs are the guard stage's arguments (parseGuardArgs).
type guardArgs struct {
	killOnExit, private bool
	fd, outcomeFD       int
	path                string
	argv                []string
}

// parseGuardArgs reads the guard stage's arguments: its flag, --private-processes when the
// program gets a private view of processes, the lifetime descriptor, for a setup the outcome
// descriptor, the program's path, "--" and its argv.
func parseGuardArgs(args []string) (guardArgs, error) {
	g := guardArgs{killOnExit: len(args) > 0 && args[0] == sessionGuardKillTreeArg}
	g.private = len(args) > 1 && args[1] == sessionGuardPrivateArg
	if g.private {
		args = append(args[:1:1], args[2:]...)
	}
	if g.killOnExit {
		if len(args) < 6 || args[4] != "--" {
			return g, errors.New("malformed setup arguments")
		}
	} else if len(args) < 5 || args[3] != "--" {
		return g, errors.New("malformed arguments")
	}
	fd, err := strconv.Atoi(args[1])
	if err != nil || fd < 3 || fd > maxGuardFD {
		return g, errors.New("bad descriptor " + strconv.Quote(args[1]))
	}
	g.fd, g.path, g.argv = fd, args[2], args[4:]
	if g.killOnExit {
		outcomeFD, err := strconv.Atoi(args[2])
		if err != nil || outcomeFD < 3 || outcomeFD > maxGuardFD {
			return g, errors.New("bad setup outcome descriptor " + strconv.Quote(args[2]))
		}
		g.outcomeFD, g.path, g.argv = outcomeFD, args[3], args[5:]
	}
	return g, nil
}

func runSessionGuard(args []string) int {
	g, err := parseGuardArgs(args)
	if !g.private {
		// Only a process init reads the session's temporary directories (runProcessInit).
		_ = os.Unsetenv(privateTempEnv)
	}
	if err != nil {
		return guardFailed(err.Error())
	}
	killOnExit, private, fd, path, argv := g.killOnExit, g.private, g.fd, g.path, g.argv
	var outcome *os.File
	if killOnExit {
		outcome = os.NewFile(uintptr(g.outcomeFD), "session-guard-outcome")
		unix.CloseOnExec(g.outcomeFD)
	}
	// Pdeathsig fires when the thread that forked the child exits: stay on this one.
	runtime.LockOSThread()
	engine := os.NewFile(uintptr(fd), "session-guard-engine")
	unix.CloseOnExec(fd)
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return guardFailed(err.Error())
	}
	holdSignals()
	files := []uintptr{0, 1, 2}
	for i := 3; i < fd; i++ {
		if _, err := unix.FcntlInt(uintptr(i), unix.F_GETFD, 0); err != nil {
			files = append(files, ^uintptr(0)) // the engine left this descriptor closed
			continue
		}
		files = append(files, uintptr(i))
	}
	attr := &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	var died, report *os.File        // the init's report of how the program ended
	var specRead, specWrite *os.File // the launch chain handed to the process init off its command line
	var specPayload []byte
	if private {
		// The init gets the descriptors the stages own at their numbers, its report pipe after
		// them, and the program's launch chain on a one-shot pipe closed before exec: /proc/1/cmdline
		// inside the session's PID namespace is readable by the kernel's procfs rules even with
		// PR_SET_DUMPABLE cleared, so neither --protect paths nor session arguments belong on argv.
		self, err := confine.SelfImage()
		if err != nil {
			return guardFailed("locate the engine binary for the session's process init: " + err.Error())
		}
		specPayload, err = json.Marshal(processInitSpec{Path: path, Argv: argv})
		if err != nil {
			return guardFailed("the process init's launch specification: " + err.Error())
		}
		// Numbered above the guard's own descriptors: the stages' range is closed below.
		if died, report, err = pipeFrom(fd + 2); err != nil {
			return guardFailed("the process init's report pipe: " + err.Error())
		}
		defer died.Close()
		if specRead, specWrite, err = pipeFrom(fd + 4); err != nil {
			_ = report.Close()
			return guardFailed("the process init's launch pipe: " + err.Error())
		}
		reportIdx := len(files)
		specIdx := reportIdx + 1
		argv = []string{self, confine.HelperArg, processInitArg, strconv.Itoa(reportIdx), strconv.Itoa(specIdx)}
		path = self
		files = append(files, report.Fd(), specRead.Fd())
		// Its IPC namespace too: no System V shared memory, semaphore or message queue of the
		// engine or of another session is in its view.
		attr.Cloneflags = syscall.CLONE_NEWPID | syscall.CLONE_NEWNS | syscall.CLONE_NEWIPC
	}
	child, err := syscall.ForkExec(path, argv, &syscall.ProcAttr{Env: os.Environ(), Files: files, Sys: attr}) // #nosec G204 -- path and argv are the launch chain the engine built for this session (watchEngine), the same program it would have started itself
	if report != nil {
		// Only the init writes the report: its reader must not wait on this copy.
		_ = report.Close()
	}
	if specRead != nil {
		_ = specRead.Close()
	}
	if err != nil {
		if specWrite != nil {
			_ = specWrite.Close()
		}
		return guardFailed(fmt.Sprint(&fs.PathError{Op: "fork/exec", Path: path, Err: err}))
	}
	if specWrite != nil {
		go func(w *os.File, payload []byte) {
			_, _ = w.Write(payload)
			_ = w.Close()
		}(specWrite, specPayload)
	}
	// The stages below own their descriptors now; a copy held here would keep
	// their readiness pipe from ending when they fail.
	for i := 3; i < fd; i++ {
		_ = unix.Close(i)
	}
	dropCapabilities()
	// From here the guard only waits: what it read of the binary to start is given back.
	releaseStartupPages()
	var engineGone atomic.Bool
	// Of the engine's death and the program's end as the process init reports it, the first
	// is the guard's end; the other waits on ending until the process is gone.
	var ending sync.Mutex
	go func() {
		if _, err := io.Copy(io.Discard, engine); err != nil { // nil at EOF: every writer is gone, the engine died
			fmt.Fprintln(os.Stderr, "olivares: session guard: cannot watch the engine, the session is not guarded:", err)
			return
		}
		engineGone.Store(true)
		ending.Lock()
		if killOnExit {
			os.Exit(endSetupTree(outcome))
		}
		os.Exit(endTree())
	}()
	// The process init says how the program ended the moment it reaps it, and that report is
	// the session's end. The guard does not wait for the init's own exit to read the result:
	// that exit ends with the kernel tearing down the init's namespaces, which on a loaded host
	// takes seconds. A guard still waiting then was taken for a session that ignored its stop,
	// and the engine's escalation turned a clean end into a kill.
	//
	// reported says the init reported the program's end, and so that the report's reader ends
	// the guard; reportRead is closed once the report was read, or the pipe ended without one.
	var reported atomic.Bool
	reportRead := make(chan struct{})
	if died != nil {
		go func() {
			end, ok := readProgramEnd(died)
			if ok {
				ending.Lock()
				reported.Store(true)
			}
			close(reportRead)
			if ok {
				os.Exit(sessionOver(killOnExit, outcome, end, func() (int, error) { return killReported("/proc", os.Getpid(), child, reapChildren) }))
			}
		}()
	}
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, 0, nil) // reaps what the session orphaned, too
		if err == syscall.EINTR {
			continue
		}
		if err == syscall.ECHILD && (engineGone.Load() || reported.Load()) {
			select {} // the end that is under way reaped the last child itself and ends the guard when it is done
		}
		if err != nil {
			if killOnExit {
				fmt.Fprintln(os.Stderr, "olivares: session guard: wait:", err)
				return endSetupTree(outcome)
			}
			return guardFailed("wait: " + err.Error())
		}
		if pid != child {
			continue
		}
		// The program ended while the engine died: the tree is still to be killed.
		if engineGone.Load() || engineClosed(fd) {
			select {} // endTree ends the guard when it is done
		}
		if died != nil {
			// The process init is gone. Its report, when it made one, ends the guard; without
			// one the init ended on its own (it could not start the program, or was killed),
			// and its own status is all there is to read.
			if <-reportRead; reported.Load() {
				select {}
			}
		}
		end := programEnd{status: status.ExitStatus()}
		if status.Signaled() {
			end = programEnd{signal: status.Signal()}
		}
		// A command the tool left running in the background is the guard's child by the
		// subreaper, whatever process group it left for, so this pass reaches what a stop's
		// group signal cannot.
		return sessionOver(killOnExit, outcome, end, func() (int, error) { return killTree(os.Getpid()) })
	}
}

// sessionOver is the guard's end once the session's program has ended by itself: what the
// session started ends with it (kill), and the guard returns the program's exit code or ends
// by the signal that ended the program. A setup reports whether its tree could be killed.
func sessionOver(killOnExit bool, outcome *os.File, end programEnd, kill func() (survivors int, err error)) int {
	survivors, err := kill()
	if killOnExit {
		failed := err != nil || survivors > 0
		if err != nil {
			fmt.Fprintln(os.Stderr, "olivares: session guard: cannot list the setup's processes:", err)
		}
		if survivors > 0 {
			fmt.Fprintf(os.Stderr, "olivares: session guard: %d setup processes could not be killed\n", survivors)
		}
		reportSessionGuardOutcome(outcome, failed)
		if failed {
			return sessionGuardCleanupFailedCode
		}
	} else {
		// Unlike endTree, which has only the group left to signal, a program that
		// ended by itself keeps its own exit status: the group kill would take this
		// guard with it and turn that status into SIGKILL. So when the tree cannot be
		// fully listed the guard kills what it did list, says what it could not on its
		// stderr, the session's diagnostic output, and a later Stop still ends the group's members.
		if err != nil {
			fmt.Fprintln(os.Stderr, "olivares: session guard: cannot list the session's processes, what it left running may still run:", err)
		}
		if survivors > 0 {
			fmt.Fprintf(os.Stderr, "olivares: session guard: %d processes of the session could not be killed\n", survivors)
		}
	}
	if end.signal != 0 {
		return egress.DieOfSignal(end.signal)
	}
	return end.status
}

// programEnd is how a session's program ended: by signal, or with status when signal is 0.
// The process init of a private view of processes writes it on its report pipe as two bytes,
// the kind and its value, the moment it reaps the program.
type programEnd struct {
	signal syscall.Signal
	status int
}

const (
	programExited   = 'x'
	programSignaled = 's'
)

func (e programEnd) report() []byte {
	if e.signal != 0 {
		return []byte{programSignaled, byte(e.signal)}
	}
	return []byte{programExited, byte(e.status)}
}

// readProgramEnd reads the process init's report. ok is false when the pipe ended without a
// whole one: the init ended before it reaped a program.
func readProgramEnd(report io.Reader) (end programEnd, ok bool) {
	var b [2]byte
	if _, err := io.ReadFull(report, b[:]); err != nil {
		return end, false
	}
	switch {
	case b[0] == programExited:
		return programEnd{status: int(b[1])}, true
	case b[0] == programSignaled && b[1] != 0:
		return programEnd{signal: syscall.Signal(b[1])}, true
	}
	return end, false
}

// pipeFrom is a pipe whose two ends are numbered from min up, both close-on-exec.
func pipeFrom(minimum int) (r, w *os.File, err error) {
	var p [2]int
	if err := unix.Pipe2(p[:], unix.O_CLOEXEC); err != nil {
		return nil, nil, err
	}
	var moved [2]int
	for i, f := range p {
		moved[i], err = unix.FcntlInt(uintptr(f), unix.F_DUPFD_CLOEXEC, minimum)
		_ = unix.Close(f)
		if err != nil {
			if i == 1 {
				_ = unix.Close(moved[0])
			} else {
				_ = unix.Close(p[1])
			}
			return nil, nil, err
		}
	}
	return os.NewFile(uintptr(moved[0]), "process-init-report"), os.NewFile(uintptr(moved[1]), "process-init-report"), nil
}

// handlesProcessInit reports whether args select the process init stage.
func handlesProcessInit(args []string) bool { return len(args) > 0 && args[0] == processInitArg }

// initEndingSignals are the signals the Go runtime ends a program on, with a traceback, when
// the program is sent one. Sent to the process init with kill(2) (by the session itself: no
// other session can name it), each still ends the session, now by that signal, as if the
// program had died of it (runProcessInit). One queued with sigqueue(3) is not covered: its
// code is not one the Go runtime reads as a signal a program sent, so a queued SEGV, BUS, FPE
// or ILL still ends the init the Go way, with a traceback in the session's output and status 2.
var initEndingSignals = map[syscall.Signal]bool{
	syscall.SIGABRT: true, syscall.SIGSEGV: true, syscall.SIGBUS: true, syscall.SIGFPE: true,
	syscall.SIGILL: true, syscall.SIGTRAP: true, syscall.SIGSYS: true, syscall.SIGSTKFLT: true,
}

// processInitSpec carries the confinement helper path and arguments from runSessionGuard to
// runProcessInit over a close-on-exec pipe so they never appear in /proc/1/cmdline.
type processInitSpec struct {
	Path string   `json:"path"`
	Argv []string `json:"argv"`
}

// runProcessInit is the first process of a session's private view of processes: args are
// the stage's flag, its report descriptor and its launch-specification descriptor.
// It reads the launch specification from that pipe and closes it, mounts the /proc of its
// namespace before it starts anything, takes every signal as a
// value (a Go default would end this init, and the kernel would then kill the program before
// it flushed), starts the program and reaps every process of the namespace. The moment it
// reaps the program it says on the report descriptor how the program ended, by its exit status
// or by the signal that ended it (the kernel ignores a signal an init sends itself), and exits
// with that status; the guard ends by the report (programEnd). A signal of initEndingSignals
// sent to the init with kill(2) ends it the same way, named as the program's; every other
// sent with kill(2) leaves it running, among them those a stop or the terminal sends the
// session's process group (the program has its own copy of each).
// parseProcessInitArgs reads the process init's arguments: its flag, its report descriptor and
// its launch-specification descriptor, the next one.
func parseProcessInitArgs(args []string) (reportFD, specFD int, err error) {
	malformed := errors.New("malformed process init arguments")
	if len(args) != 3 {
		return 0, 0, malformed
	}
	reportFD, err = strconv.Atoi(args[1])
	if err != nil || reportFD < 3 || reportFD > maxGuardFD {
		return 0, 0, malformed
	}
	specFD, err = strconv.Atoi(args[2])
	if err != nil || specFD != reportFD+1 || specFD > maxGuardFD {
		return 0, 0, malformed
	}
	return reportFD, specFD, nil
}

// decodeProcessInitSpec reads the launch specification the guard hands the process init.
// strict also refuses a field this binary does not know (the argument contract's test).
func decodeProcessInitSpec(raw []byte, strict bool) (processInitSpec, error) {
	var spec processInitSpec
	var err error
	if strict {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		err = dec.Decode(&spec)
	} else {
		err = json.Unmarshal(raw, &spec)
	}
	if err != nil || spec.Path == "" || len(spec.Argv) == 0 {
		return spec, errors.New("malformed process init launch specification")
	}
	return spec, nil
}

func runProcessInit(args []string) int {
	reportFD, specFD, err := parseProcessInitArgs(args)
	if err != nil {
		return guardFailed(err.Error())
	}
	report := os.NewFile(uintptr(reportFD), "process-init-report")
	unix.CloseOnExec(reportFD)
	specPipe := os.NewFile(uintptr(specFD), "process-init-spec")
	unix.CloseOnExec(specFD)
	rawSpec, err := io.ReadAll(specPipe)
	_ = specPipe.Close()
	if err != nil {
		return guardFailed("read the process init's launch specification: " + err.Error())
	}
	spec, err := decodeProcessInitSpec(rawSpec, false)
	if err != nil {
		return guardFailed(err.Error())
	}
	path, argv := spec.Path, spec.Argv
	if err := confine.MountPrivateProc(); err != nil {
		return guardFailed("the session's private view of processes: " + err.Error())
	}
	// A session on the host's network gets a /tmp and a root of the children's TMPDIRs of its own
	// (privateTemp), before anything of it runs; the program never sees the variable.
	if raw, ok := os.LookupEnv(privateTempEnv); ok {
		_ = os.Unsetenv(privateTempEnv)
		var temp confine.PrivateTemp
		if err := json.Unmarshal([]byte(raw), &temp); err != nil {
			return guardFailed("the session's private temporary directories: " + err.Error())
		}
		if err := confine.MountPrivateTemp(temp); err != nil {
			return guardFailed("the session's private temporary directories: " + err.Error())
		}
	}
	// Nothing of this init is the session's to look at. Not dumpable, its /proc entries are
	// root's there: the session cannot list its descriptors, among them the report pipe the
	// guard ends by. (Opening one was refused already, by the confinement.)
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		return guardFailed("keep the process init out of the session's reach: " + err.Error())
	}
	runtime.LockOSThread() // Pdeathsig fires when the thread that forked the child exits
	// The first end, the program's or a signal's, is the init's: it reports it and exits; a
	// second waits on ending until the process is gone. The report comes first: the guard takes
	// it as the session's end, and the kernel's teardown of this init's namespaces, which its
	// exit then waits for, is no part of the session's result.
	var ending sync.Mutex
	endWith := func(end programEnd) int {
		ending.Lock()
		_, _ = report.Write(end.report())
		if end.signal != 0 {
			return 128 + int(end.signal)
		}
		return end.status
	}
	signals := make(chan os.Signal, 16)
	signal.Notify(signals)
	signal.Reset(syscall.SIGCHLD, syscall.SIGURG) // the end of a child, and the Go runtime's own
	go func() {
		for s := range signals {
			if sig, ok := s.(syscall.Signal); ok && initEndingSignals[sig] {
				os.Exit(endWith(programEnd{signal: sig}))
			}
		}
	}()
	files := []uintptr{0, 1, 2}
	for i := 3; i < reportFD; i++ {
		if _, err := unix.FcntlInt(uintptr(i), unix.F_GETFD, 0); err != nil {
			files = append(files, ^uintptr(0))
			continue
		}
		files = append(files, uintptr(i))
	}
	child, err := syscall.ForkExec(path, argv, &syscall.ProcAttr{Env: os.Environ(), Files: files, Sys: &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}}) // #nosec G204 -- the launch chain the guard was given
	if err != nil {
		return guardFailed(fmt.Sprint(&fs.PathError{Op: "fork/exec", Path: path, Err: err}))
	}
	for i := 3; i < reportFD; i++ {
		_ = unix.Close(i)
	}
	dropCapabilities()
	// From here the init only waits: what it read of the binary to start is given back.
	releaseStartupPages()
	for {
		var status syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &status, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return guardFailed("process init wait: " + err.Error())
		}
		if pid != child {
			continue
		}
		// Exiting ends the namespace: the kernel kills what the program left in it.
		if status.Signaled() {
			return endWith(programEnd{signal: status.Signal()})
		}
		return endWith(programEnd{status: status.ExitStatus()})
	}
}

// holdSignals keeps the guard alive through the signals that would end it. Stop
// signals the whole group, so the program has its own copy of each, and the
// guard must outlive them while it flushes: the guard's end would kill it. The
// guard's stderr is a pipe only the engine reads, so when the engine dies a
// diagnostic written there ends the program with SIGPIPE before endTree kills
// anything. Notify, not Ignore: an ignored signal stays ignored through exec,
// and the program must keep its default.
func holdSignals() chan os.Signal {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGPIPE)
	return c
}

// guardFailed says why the guard could not start the program. The text reaches
// the engine as the session's diagnostic output, like a helper stage's.
func guardFailed(reason string) int {
	if why := confine.ReleaseMismatch(); why != "" {
		reason += "; " + why
	}
	fmt.Fprintln(os.Stderr, "olivares: session guard:", reason)
	return 126
}

// engineClosed reports whether the engine's end of the pipe is closed already.
func engineClosed(fd int) bool {
	polls := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	n, err := unix.Poll(polls, 0)
	return err == nil && n > 0 && polls[0].Revents&unix.POLLHUP != 0
}

// endTree is the guard's end when the engine died: it kills what the session
// started and says so when it cannot.
func endTree() int {
	survivors, err := killTree(os.Getpid())
	switch {
	case err != nil:
		// Without /proc the tree cannot be listed. The group is all that is left to
		// signal, and it holds the guard too.
		fmt.Fprintln(os.Stderr, "olivares: session guard: cannot list the session's processes, killing its process group; what left the group may still run:", err)
		_ = syscall.Kill(-os.Getpid(), syscall.SIGKILL)
	case survivors > 0:
		fmt.Fprintf(os.Stderr, "olivares: session guard: %d processes of the session could not be killed\n", survivors)
	}
	// End by SIGKILL, as the group kill this replaces did: the engine reads a forced
	// end as killed, not as the tool's own failure.
	return egress.DieOfSignal(syscall.SIGKILL)
}

// endSetupTree is endTree for a one-shot setup: its typed outcome reaches the
// engine even when cancellation was the reason the guard ended.
func endSetupTree(outcome *os.File) int {
	survivors, err := killTree(os.Getpid())
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: session guard: cannot list the setup's processes:", err)
	}
	if survivors > 0 {
		fmt.Fprintf(os.Stderr, "olivares: session guard: %d setup processes could not be killed\n", survivors)
	}
	reportSessionGuardOutcome(outcome, err != nil || survivors > 0)
	return 1
}

// reportSessionGuardOutcome writes one trusted byte: 0 means the setup tree is
// empty, 1 means cleanup is unconfirmed. Setup output is never this channel.
func reportSessionGuardOutcome(outcome *os.File, failed bool) {
	if outcome == nil {
		return
	}
	status := byte(0)
	if failed {
		status = 1
	}
	_, _ = outcome.Write([]byte{status})
	_ = outcome.Close()
}

// dropCapabilities gives up what the guard holds after the program has started
// with it (the network stage's ambient capabilities): the guard kills same-user
// processes and needs none. Capabilities are per thread, so this goes to all.
// A binary built with cgo cannot do that (ENOTSUP): the engine is built without
// it, so only a test build keeps them.
func dropCapabilities() {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	_, _, e1 := syscall.AllThreadsSyscall(syscall.SYS_PRCTL, unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0)
	_, _, e2 := syscall.AllThreadsSyscall(syscall.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&data[0])), 0)
	for _, errno := range []syscall.Errno{e1, e2} {
		if errno != 0 && errno != syscall.ENOTSUP {
			fmt.Fprintf(os.Stderr, "olivares: session guard: keeping its capabilities: %v\n", errno)
			return
		}
	}
}

// killTree kills what lives below the guard and returns how many were still alive
// when it gave up. The guard is the subreaper, so each process of the tree becomes
// its child as soon as the parent it had is killed: a pass that kills the children
// and the next one that kills theirs end it. A process with SIGKILL pending cannot
// finish a fork, so a pass that finds none is the end.
func killTree(guard int) (survivors int, err error) {
	return killTreeWith("/proc", guard, reapChildren)
}

// reapChildren collects the children that ended, so a killed one leaves the guard's
// list. It never waits, and the guard's own wait loop may collect them first.
func reapChildren() {
	var status syscall.WaitStatus
	for {
		if pid, err := syscall.Wait4(-1, &status, syscall.WNOHANG, nil); pid <= 0 || err != nil {
			return
		}
	}
}

// killPassPause is the wait between two kill passes, long enough for a killed
// process to die and hand its children to the guard. A variable so a test can
// widen the window it changes the listing in.
var killPassPause = defaultKillPassPause

const defaultKillPassPause = 5 * time.Millisecond

// killPasses bounds the tree kill's passes: about ten seconds of pauses.
const killPasses = 2000

// treeKillBound is the longest the guard's tree kill takes: its passes' pauses,
// doubled for the listings between them. Nothing may kill the guard sooner. The
// guard is its own process, so its pause is the default one.
const treeKillBound = 2 * killPasses * defaultKillPassPause

// killTreeAt is killTree at a procfs root, without reaping: a test's fake listing
// changes by itself.
func killTreeAt(procfs string, guard int) (survivors int, err error) {
	return killTreeWith(procfs, guard, nil)
}

// killTreeWith ends only when the guard has no child left, live or zombie. A killed
// multi-threaded program is a zombie while its last threads still exit, and its
// children are handed to the guard only when the last one is gone: a pass that
// stopped at a zombie ended the guard first, and the command the program had
// started was left to PID 1. reap, when set, collects the zombies each pass.
// A pass kills every child it lists before it looks at the error: a child whose
// state cannot be read is still killed, and the error says the tree could not be
// proven empty. Such a child cannot be told from a zombie, so it is signaled once
// and the passes go on until one finds nothing new to kill: what it had started is
// the guard's child by then.
func killTreeWith(procfs string, guard int, reap func()) (survivors int, err error) {
	return killListed(func() ([]int, int, error) { return childrenAt(procfs, guard) }, reap, killPasses)
}

// reportedEndPasses bounds the tree kill of a session whose process init reported the
// program's end: a quarter of a second of pauses. The init is ending by then, and the kernel
// with it every process of its namespace; the guard does not hold the session's result until
// the kernel is done.
const reportedEndPasses = 50

// killReported is the tree kill once the process init reported the program's end. It kills and
// counts at every level below the guard, not its children only: while the kernel tears down
// the init's namespaces, what the session left running is still listed below the init, never
// handed to the guard. The init itself is ending: the passes wait for it as for a zombie and
// do not count it as running. One the kernel has not finished with when the passes end is
// left to end by itself; whoever adopts the guard's children collects it.
func killReported(procfs string, guard, initPID int, reap func()) (survivors int, err error) {
	return killListed(func() ([]int, int, error) {
		live, zombies, err := descendantsAt(procfs, guard)
		if i := slices.Index(live, initPID); i >= 0 {
			live, zombies = slices.Delete(live, i, i+1), zombies+1
		}
		return live, zombies, err
	}, reap, reportedEndPasses)
}

// killListed is the tree kill's passes over what list finds: the processes that still run,
// and the count of zombies.
func killListed(list func() (live []int, zombies int, err error), reap func(), passes int) (survivors int, err error) {
	signaled := map[int]bool{}
	var unread error
	for range passes {
		live, zombies, err := list()
		if unread == nil {
			unread = err
		}
		fresh := false
		for _, pid := range live {
			fresh = fresh || !signaled[pid]
			signaled[pid] = true
			_ = syscall.Kill(pid, syscall.SIGKILL) // ESRCH: gone already; anything else shows as a survivor
		}
		if (len(live) == 0 && zombies == 0) || (err != nil && !fresh) {
			return 0, unread
		}
		time.Sleep(killPassPause)
		if reap != nil {
			reap()
		}
	}
	live, _, err := list()
	if err == nil {
		err = unread
	}
	return len(live), err
}

// liveChildrenAt lists the children of pid that are not zombies, from the procfs
// at root; childrenAt also counts the zombies.
func liveChildrenAt(procfs string, pid int) ([]int, error) {
	live, _, err := childrenAt(procfs, pid)
	return live, err
}

// childrenAt lists the children of pid that are not zombies, and counts the zombies,
// from the procfs at root. The kernel keeps the list of a process's children in its own /proc
// entry (one file per thread), so the guard reads only what it needs: under
// SELinux the engine may read the state of its tool's and commands' domains and no
// other, and a walk of every pid died at the first process of anyone else. A
// kernel without that file (CONFIG_PROC_CHILDREN) gets the walk. Only a process
// that vanished between the listing and its stat read is ignored; every other
// failure is an error, never evidence that the tree is empty. A listed child whose
// state cannot be read stays in the list with the error, so a kill pass can still
// end it.
func childrenAt(procfs string, pid int) (live []int, zombies int, err error) {
	kids, ok, err := listedChildren(procfs, pid)
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return scannedChildren(procfs, pid)
	}
	return statesOf(procfs, kids)
}

// statesOf sorts listed processes into the ones that are not zombies and the count of
// zombies. One whose state cannot be read stays in the list with the error.
func statesOf(procfs string, pids []int) (live []int, zombies int, unread error) {
	for _, pid := range pids {
		state, _, err := processState(procfs, pid)
		if err != nil {
			live = append(live, pid) // state unknown: kill it, and say it could not be read
			if unread == nil {
				unread = err
			}
			continue
		}
		if isLive(state) {
			live = append(live, pid)
		} else if state == "Z" {
			zombies++
		}
	}
	return live, zombies, unread
}

// descendantsAt is childrenAt for every level below pid: its children, theirs and so on. A
// zombie is counted and its children still listed. A kernel without the children file lists
// pid's own children only, by the walk.
func descendantsAt(procfs string, pid int) (live []int, zombies int, err error) {
	level, ok, err := listedChildren(procfs, pid)
	if err != nil || !ok {
		return childrenAt(procfs, pid)
	}
	for len(level) > 0 {
		l, z, unread := statesOf(procfs, level)
		live, zombies = append(live, l...), zombies+z
		if err == nil {
			err = unread
		}
		var next []int
		for _, parent := range level {
			kids, _, unlisted := listedChildren(procfs, parent) // none when it ended since it was listed
			if err == nil {
				err = unlisted
			}
			next = append(next, kids...)
		}
		level = next
	}
	return live, zombies, err
}

// listedChildren reads pid's children from /proc/<pid>/task/<tid>/children, each
// thread's own list: an orphan of the session goes to the guard's thread the
// kernel picks, not always the one that forked. ok is false when no thread has the
// file, as on a kernel built without it.
func listedChildren(procfs string, pid int) (kids []int, ok bool, err error) {
	taskDir := filepath.Join(procfs, strconv.Itoa(pid), "task")
	tasks, err := os.ReadDir(taskDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	for _, task := range tasks {
		raw, err := os.ReadFile(filepath.Join(taskDir, task.Name(), "children"))
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // no such file here, or the thread ended since the listing
		}
		if err != nil {
			return nil, false, fmt.Errorf("read the children of process %d: %w", pid, err)
		}
		ok = true
		for _, field := range strings.Fields(string(raw)) {
			child, err := strconv.Atoi(field)
			if err != nil {
				return nil, false, fmt.Errorf("parse the children of process %d: %w", pid, err)
			}
			kids = append(kids, child)
		}
	}
	return kids, ok, nil
}

// scannedChildren is childrenAt without the kernel's list: every process's
// parent, read from its stat. A record it cannot read leaves it unable to say whose
// child that process is, so it returns the error and lists nothing, and the pass
// kills nothing: only a kernel without CONFIG_PROC_CHILDREN reaches this.
func scannedChildren(procfs string, pid int) (live []int, zombies int, err error) {
	entries, err := os.ReadDir(procfs)
	if err != nil {
		return nil, 0, err
	}
	for _, e := range entries {
		child, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		state, ppid, err := processState(procfs, child)
		if err != nil {
			return nil, 0, err
		}
		if ppid != pid {
			continue
		}
		if isLive(state) {
			live = append(live, child)
		} else if state == "Z" {
			zombies++
		}
	}
	return live, zombies, nil
}

// isLive reports whether a state letter from processState is a process that still
// runs: not vanished, not a zombie, not dead.
func isLive(state string) bool { return state != "" && state != "Z" && state != "X" }

// processState reads a process's state letter and parent from /proc/<pid>/stat.
// An empty state means the process vanished between the listing and this read.
func processState(procfs string, pid int) (state string, ppid int, err error) {
	stat, err := os.ReadFile(filepath.Join(procfs, strconv.Itoa(pid), "stat"))
	if err != nil {
		if os.IsNotExist(err) || errors.Is(err, syscall.ESRCH) {
			return "", 0, nil
		}
		return "", 0, fmt.Errorf("read process %d stat: %w", pid, err)
	}
	// "pid (comm) S ppid ...": comm may hold spaces and parentheses, so cut at the last ')'.
	i := strings.LastIndexByte(string(stat), ')')
	if i < 0 {
		return "", 0, fmt.Errorf("parse process %d stat", pid)
	}
	fields := strings.Fields(string(stat[i+1:]))
	if len(fields) < 2 {
		return "", 0, fmt.Errorf("parse process %d stat", pid)
	}
	ppid, err = strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, fmt.Errorf("parse process %d parent: %w", pid, err)
	}
	return fields[0], ppid, nil
}

// isSessionGuard reports whether pid is a session guard, from its argument vector.
func isSessionGuard(procfs string, pid int) bool {
	return runsStage(procfs, pid, sessionGuardArg, sessionGuardKillTreeArg)
}

// isProcessInit reports whether pid is the init of a private view of processes, from its
// argument vector.
func isProcessInit(procfs string, pid int) bool { return runsStage(procfs, pid, processInitArg) }

// runsStage reports whether pid's argument vector is that of one of these reexec stages.
func runsStage(procfs string, pid int, stages ...string) bool {
	raw, err := os.ReadFile(filepath.Join(procfs, strconv.Itoa(pid), "cmdline"))
	if err != nil {
		return false
	}
	args := strings.Split(string(raw), "\x00")
	return len(args) > 2 && args[1] == confine.HelperArg && slices.Contains(stages, args[2])
}
