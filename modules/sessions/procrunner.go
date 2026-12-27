// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// procRunner is the NATIVE host-process Runner — the default
// and the path that is fully implemented and exercised end-to-end. It launches
// `claude` with bridged stdin/stdout, adapted from the verified connectors/mcp
// stdio transport pattern (the pattern is replicated here in AGPL code rather
// than importing the connector's unexported helpers). A container/sandbox runner
// is a drop-in alternative behind the same Runner seam.
//
// When usePTY is set, stdin/stdout are a local Unix PTY in raw mode (stderr
// stays a pipe so the two streams stay distinct). That is the Community
// terminal path; it is not the session cockpit's pane engine.
type procRunner struct {
	// lineCap bounds a single output line so a pathological frame cannot exhaust
	// memory before the ring buffer's own bound applies.
	lineCap int
	// queueBytes bounds the frames waiting for the consumer (0: outputQueueBytes).
	queueBytes int
	usePTY     bool
}

// outputQueueFrames and outputQueueBytes bound the frames a pump hands over before
// the consumer takes them; past either, the pump waits and the tool waits on its
// pipe. The bytes are what 0.5 held at most: 256 frames of its 1 MiB line. One
// frame always goes into an empty queue, so a line up to maxOutputLine still passes.
const (
	outputQueueFrames = 256
	outputQueueBytes  = 256 << 20
)

// NewProcRunner returns the native streaming runner (stdio pipes). It is
// constructed in cmd/olivares (the only layer that wires concrete runtimes
// into a module).
func NewProcRunner() Runner { return &procRunner{lineCap: maxOutputLine} }

// NewPTYRunner returns the native runner that attaches a local PTY for
// stdin/stdout. Container/sandbox isolation is still refused.
func NewPTYRunner() Runner { return &procRunner{lineCap: maxOutputLine, usePTY: true} }

// RunConfinementHelper dispatches the private session reexec stages. Keeping the
// network supervisor here leaves the standalone filesystem helper independent.
func RunConfinementHelper(args []string) int {
	return confinementStage(args).run(args)
}

// helperStage is a reexec stage of the session helper: the arguments it handles and how
// it runs them.
type helperStage struct {
	name    string
	handles func([]string) bool
	run     func([]string) int
}

// helperStages are the private stages in the order RunConfinementHelper tries them; arguments
// none of them handles go to the filesystem helper (filesystemStage).
var helperStages = []helperStage{
	{"process-init", handlesProcessInit, runProcessInit},
	{"session-guard", handlesSessionGuard, runSessionGuard},
	{"scope-env", handlesScopeEnv, runScopeEnv},
	{"network", egress.Handles, func(args []string) int { return egress.RunHelper(args, confine.RunHelperWithReady) }},
	{"container-folders", handlesContainerFolders, runContainerFolders},
}

var filesystemStage = helperStage{"filesystem", func([]string) bool { return true }, confine.RunHelper}

// confinementStage is the stage args select.
func confinementStage(args []string) helperStage {
	for _, s := range helperStages {
		if s.handles(args) {
			return s
		}
	}
	return filesystemStage
}

// boundaryErr carries the network boundary's own reason, which names no secret,
// into the run's failure instead of the generic launch failure text.
type boundaryErr struct {
	*runErr
	cause error
}

func (e boundaryErr) Unwrap() []error { return []error{e.runErr, e.cause} }

// hostBoundaryMissing is egress.HostBoundaryMissing; tests stand for a host without namespaces.
var hostBoundaryMissing = egress.HostBoundaryMissing

const networkBoundaryErrPrefix = "the session was not started because its network boundary could not be set up: "

func networkBoundaryErr(err error) error {
	return boundaryErr{&runErr{http.StatusBadGateway, networkBoundaryErrPrefix + err.Error()}, err}
}

// boundaryStartErr says what to change where a child inside a network boundary could not be started: a session's or a
// terminal's. Docker's default seccomp and AppArmor profiles refuse these namespaces; the image ships the ones that allow
// them. On a host that gives them (egress.HostBoundaryMissing), the start failed for another reason, which err says.
func boundaryStartErr(err error) error {
	if missing := hostBoundaryMissing(); missing != "" {
		return fmt.Errorf("the host or container must allow unprivileged user and network namespaces and Landlock (in Docker, run the container with --security-opt seccomp=olivares-sessions.json and, where AppArmor controls user namespaces, --security-opt apparmor=olivares-sessions, the profiles the image ships in /usr/share/olivares/; this one does not give the engine %s): %w", missing, err)
	}
	return fmt.Errorf("%w; %s", err, egress.HostBoundaryPresentRemedy)
}

// maxOutputLine is the longest output line the pump carries whole. One line is one
// message of the tool, and a message carries at most what one request to its
// provider may: a tool_result with a file or a screenshot is sent on as it is. The
// limit is the largest request a provider of a driver documents (2026-11-01):
//   - OpenAI (Codex): "Up to 512 MB total payload per request"
//     (https://developers.openai.com/api/docs/guides/images-vision);
//   - Claude API (Claude Code): Messages "128 MB"
//     (https://platform.claude.com/docs/en/api/overview#request-size-limits);
//   - Gemini API (Gemini CLI): "100 MB per request or payload"
//     (https://ai.google.dev/gemini-api/docs/file-input-methods).
//
// The Codex app-server, ACP, OpenCode, Cursor and Grok CLIs document no message size.
// A longer line is no message any provider would take: the pump replaces it with a
// compact frame (oversize_frame.go) and reads on.
const maxOutputLine = 512 << 20

// maxDiagnosticLine bounds one stderr line kept for diagnostics: a log line, never a
// protocol message.
const maxDiagnosticLine = 1 << 20

// Launch spawns the process with explicit env, a dedicated process group, and
// stdin/stdout/stderr pipes, then starts the output pumps. The ctx is the
// runtime manager's PER-RUN background context (NOT a request context), so the
// process outlives the create request and is torn down only on stop/cleanup or
// module shutdown.
func (pr *procRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	// A request that already ended starts nothing: no child and no confinement stage.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(spec.Program) == "" {
		return nil, errors.New("sessions: launch spec has no program")
	}
	if err := validateExplicitEnv(spec.Env); err != nil {
		return nil, err
	}
	// The native runner runs `claude` as a plain host child — it CANNOT honor a
	// container/sandbox isolation request (it would silently run UNISOLATED while the
	// row reports isolation=container). Refuse, deny-closed: a container/sandbox launch
	// is the job of the container Runner (container_runner.go), not this one.
	if spec.Isolation == IsolationContainer || spec.Isolation == IsolationSandbox {
		return nil, fmt.Errorf("sessions: native runner cannot honor isolation %q — container needs podman or Docker on the server, and sandbox has no runner; relaunch with isolation=native", spec.Isolation)
	}
	cmd, env, state, release, err := pr.command(ctx, &spec)
	if err != nil {
		return nil, err
	}
	if state, env, err = withPrivateProcesses(ctx, cmd, spec, env, state); err != nil {
		release()
		return nil, err
	}
	release = withGoBuildCacheBound(release, spec.Env)
	// Asked before the network boundary wraps the command: the mount layer is in its payload then.
	busHidden := !confine.UserBusExposed(cmd)
	cmd.Dir = spec.Dir
	cmd.Env = sanitizedEnv(spec.EnvAllow, env)
	var waitReady func() error
	var preview string
	if spec.NetworkPolicy != nil && spec.NetworkPolicy.PassThrough {
		// The session keeps this server's network: only its proxy variables point at the
		// run's pass-through proxy (egress.StartPassThrough), which adds a granted secret at
		// its declared host and narrows nothing.
		// Its trust file goes in the child's own TMPDIR (pr.command puts it first), the folder
		// a confined child reads at that path; a child that is not confined reads the proxy's.
		proxyEnv, releaseNetwork, err := egress.StartPassThrough(ctx, *spec.NetworkPolicy, childTempDir(state, env))
		if err != nil {
			release()
			return nil, networkBoundaryErr(err)
		}
		cmd.Env = withPassThroughEnv(cmd.Env, proxyEnv)
		releaseFiles := release
		release = func() { releaseNetwork(); releaseFiles() }
	} else if spec.NetworkPolicy != nil {
		var releaseNetwork func()
		waitReady, releaseNetwork, preview, err = egress.Wrap(ctx, cmd, *spec.NetworkPolicy)
		if err != nil {
			release()
			return nil, networkBoundaryErr(err)
		}
		releaseFiles := release
		release = func() { releaseNetwork(); releaseFiles() }
	}
	// The scope is requested by the process the engine starts, in front of the guard and so
	// outside the session's own view of processes: requested from inside it, systemd refused
	// to place the scope on systemd 257 (Debian 13, AlmaLinux 10), and every session ran
	// without its ceilings. The whole session, the guard included, lives in it.
	var scopeReason string
	scope := func(c *exec.Cmd) bool {
		applied, scoped := applySessionScopeState(c, spec.MemoryMax, spec.TasksMax, busHidden)
		scopeReason = sessionScopeReason(spec, applied)
		return scoped
	}
	if spec.WaitDelay > 0 {
		cmd.WaitDelay = spec.WaitDelay
	}
	var p *procProcess
	if pr.usePTY {
		p, err = pr.launchPTY(cmd, spec.WaitDelay, spec.StripImageData, release, spec.KillTreeOnExit, scope)
	} else {
		p, err = pr.launchPipes(cmd, spec.WaitDelay, spec.StripImageData, release, spec.KillTreeOnExit, scope)
	}
	state.Reason = joinReasons(state.Reason, scopeReason)
	if err != nil {
		release()
		if waitReady != nil {
			return nil, networkBoundaryErr(boundaryStartErr(err))
		}
		return nil, err
	}
	p.confinement = state
	p.tempDir = childTempDir(state, env)
	p.previewSocket = preview
	if spec.OnStart != nil {
		spec.OnStart(p.PID())
	}
	if waitReady != nil {
		if err := waitReady(); err != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return p, errors.Join(networkBoundaryErr(err), p.Stop(stopCtx))
		}
	}
	return p, nil
}

// startSession starts cmd. A command the session scope wrapped (systemd-run --user --scope, then the scope's
// environment stage and the guard, both the engine's own program) starts in the engine's own SELinux domain under the
// Olivares policy, which the engine names for that exec: systemd-run would otherwise enter the engine's command domain,
// which may not reach the user manager, and a domain change on the way to the guard would have the kernel check every
// descriptor the engine hands the session again. Anywhere else, and for a command without a scope, it is cmd.Start.
func startSession(cmd *exec.Cmd, scoped bool) error {
	if scoped {
		return startInDomain(cmd, confine.EngineDomain)
	}
	return cmd.Start()
}

// startInDomain starts cmd so that its exec enters domain under the Olivares policy (confine.StartInDomain); a test
// records the domain each start names.
var startInDomain = confine.StartInDomain

// scope, when not nil, is applied to the command once the guard is in front of it; it reports whether the command now
// starts the scope chain (startSession).
func (pr *procRunner) launchPipes(cmd *exec.Cmd, waitDelay time.Duration, stripImages bool, release func(), killTreeOnExit bool, scope func(*exec.Cmd) bool) (*procProcess, error) {
	// Own process group so a graceful/hard stop reaches grandchildren that would
	// otherwise hold the stdout pipe open and wedge teardown.
	configureProcGroup(cmd)
	// Own both pipe ends instead of StdoutPipe/StderrPipe. Cmd.Wait must be able
	// to reap the child without closing readers that still contain final output.
	stdinRead, stdin, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("sessions: stdin pipe: %w", err)
	}
	defer stdinRead.Close()
	started := false
	defer func() {
		if !started {
			_ = stdin.Close()
		}
	}()
	stdout, stdoutWrite, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("sessions: stdout pipe: %w", err)
	}
	defer stdoutWrite.Close()
	defer func() {
		if !started {
			_ = stdout.Close()
		}
	}()
	stderr, stderrWrite, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("sessions: stderr pipe: %w", err)
	}
	defer stderrWrite.Close()
	defer func() {
		if !started {
			_ = stderr.Close()
		}
	}()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinRead, stdoutWrite, stderrWrite
	program := specProgram(cmd) // the guard replaces cmd.Path
	engine, err := watchEngine(cmd, killTreeOnExit)
	if err != nil {
		return nil, fmt.Errorf("sessions: start %q: %w", program, err)
	}
	scoped := scope != nil && scope(cmd)
	if engine != nil {
		// A canceled launch does not kill the group, which holds the guard: closing
		// the guard's watch makes it kill every descendant, detached ones included.
		cmd.Cancel = func() error { engine.endLifetime(); return nil }
	}
	if err := startSession(cmd, scoped); err != nil {
		engine.close()
		return nil, fmt.Errorf("sessions: start %q: %w", program, err)
	}
	started = true
	engine.started()
	cmd.Env = nil
	return pr.watch(cmd, stdin, stripImagesFrom(stdout, stripImages), stderr, waitDelay, release, engine), nil
}

func specProgram(cmd *exec.Cmd) string {
	if cmd == nil || cmd.Path == "" {
		return ""
	}
	return cmd.Path
}

func (pr *procRunner) watch(cmd *exec.Cmd, stdin io.WriteCloser, stdout, stderr io.ReadCloser, waitDelay time.Duration, release func(), engine *engineWatch) *procProcess {
	release = engine.with(release)
	p := &procProcess{
		cmd:   cmd,
		stdin: stdin,
		// Retain the owned read ends to bound final drain even when a descendant
		// keeps a writer open after the direct child exits.
		stdout:       stdout,
		stderr:       stderr,
		out:          make(chan OutputFrame, outputQueueFrames),
		queueBudget:  pr.queueBytes,
		waitDone:     make(chan struct{}),
		abandon:      make(chan struct{}),
		waitDelay:    waitDelay,
		guardOutcome: engine.guardOutcome(),
	}
	if engine != nil {
		p.endTree = engine.endLifetime
		p.endTreeBound = treeKillBound
	}

	// Reaping and output drain have separate ownership. Wait does not own these
	// readers, so it can collect the direct child while the pumps preserve final
	// output. After exit, WaitDelay (or five seconds) bounds the remaining drain.
	var pumps sync.WaitGroup
	pumps.Add(2)
	go pr.pump(&pumps, p, stdout, streamStdout)
	go pr.pump(&pumps, p, stderr, streamStderr)
	drained := make(chan struct{})
	go func() { pumps.Wait(); close(drained) }()
	go func() {
		err := cmd.Wait()
		if p.guardOutcome != nil {
			var status [1]byte
			n, readErr := p.guardOutcome.Read(status[:])
			p.guardOutcomeKnown = n == 1 && (status[0] == 0 || status[0] == 1) && (readErr == nil || errors.Is(readErr, io.EOF))
			p.guardCleanupFailed = p.guardOutcomeKnown && status[0] == 1
			_ = p.guardOutcome.Close()
		}
		p.closeStdin()
		delay := waitDelay
		if delay <= 0 {
			delay = defaultWaitDelay
		}
		timer := time.NewTimer(delay)
		defer timer.Stop()
		var drainErr error
		select {
		case <-drained:
		case <-timer.C:
			// Give an already completed drain precedence over the expired timer.
			select {
			case <-drained:
			default:
				p.drainAbandoned.Store(true)
				if !p.stopping.Load() {
					drainErr = ErrOutputAbandoned
				}
				_ = procGroupKill(cmd)
				p.abandonOutput()
				p.closeOutputPipes()
				<-drained
			}
		}
		p.closeOutputPipes()
		p.exit, p.waitErr = exitCodeOf(err)
		if p.waitErr != nil {
			if cmd.ProcessState != nil {
				// exec may return a context error after OS Wait collected the child.
				p.exit = cmd.ProcessState.ExitCode()
				p.waitErr = &reapedWaitError{cause: p.waitErr}
			} else {
				p.waitErr = errors.Join(ErrChildNotReaped, p.waitErr)
			}
		}
		p.waitErr = errors.Join(p.waitErr, drainErr)
		release()
		close(p.out)
		close(p.waitDone)
	}()
	return p
}

// pump reads newline-delimited frames from r and forwards them, dropping a
// trailing CR/LF and bounding a single line. The channel is buffered and the
// consumer (the ring) drains it promptly; when it stops draining anyway, only a
// forced teardown ends the pump — see deliver.
func (pr *procRunner) pump(wg *sync.WaitGroup, p *procProcess, r io.Reader, stream string) {
	defer wg.Done()
	if stream == streamStderr {
		pr.pumpDiagnostics(p, r)
		return
	}
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := readBoundedLineWithOverflow(br, pr.lineCap, func(prefix []byte, size int, sum []byte) []byte {
			if c := p.commandResponses.Load(); c != nil {
				if replacement := c.oversizedResponse(prefix); replacement != nil {
					return replacement
				}
			}
			if c := p.catalogResponses.Load(); c != nil {
				if replacement := c.oversizedCatalogResponse(prefix); replacement != nil {
					return replacement
				}
			}
			if replacement := oversizedHookCallback(prefix); replacement != nil {
				return replacement
			}
			// The echo of a message with an image (image_echo.go).
			if replacement := oversizedImageEcho(prefix); replacement != nil {
				return replacement
			}
			// Any other record: one compact frame, and the session goes on (oversize_frame.go).
			return oversizeFrame(prefix, size, sum)
		})
		if len(line) > 0 {
			if !p.deliver(OutputFrame{Stream: stream, Data: line}) {
				return // a forced teardown gave up on delivery; it reports the loss
			}
		}
		if err != nil {
			return // EOF (process exited) or a read error; the pipe is done
		}
	}
}

// diagnosticTruncatedMark ends a stderr line cut at the line cap. The secret
// redactor reads it: the text right before it may be the beginning of a value.
const diagnosticTruncatedMark = " [diagnostic truncated]"

// pumpDiagnostics retains a bounded stderr prefix, marks truncation once, then
// discards fragments without growing storage. Closing the owned reader releases
// an unterminated discard during Stop or an expired natural-exit drain. Diagnostic
// prefixes never enter the stdout protocol parser.
func (pr *procRunner) pumpDiagnostics(p *procProcess, r io.Reader) {
	limit := maxDiagnosticLine
	if pr.lineCap > 0 {
		limit = min(pr.lineCap, maxDiagnosticLine)
	}
	br := bufio.NewReaderSize(r, min(64*1024, limit+2))
	var prefix []byte
	truncated := false
	for {
		fragment, err := br.ReadSlice('\n')
		complete := !errors.Is(err, bufio.ErrBufferFull)
		if !truncated {
			size := len(prefix) + len(fragment)
			keep := min(len(fragment), limit+2-len(prefix))
			if len(prefix)+keep > cap(prefix) {
				grown := make([]byte, len(prefix), min(limit+2, max(len(prefix)+keep, 2*cap(prefix))))
				copy(grown, prefix)
				prefix = grown
			}
			prefix = append(prefix, fragment[:keep]...)
			if size > limit+2 || (complete && len(trimCRLF(prefix)) > limit) {
				diagnostic := append(append([]byte(nil), prefix[:min(limit, len(prefix))]...), diagnosticTruncatedMark...)
				if !p.deliver(OutputFrame{Stream: streamStderr, Data: diagnostic}) {
					return
				}
				truncated = true
				prefix = nil
			} else if complete && (err == nil || errors.Is(err, io.EOF)) {
				line := trimCRLF(prefix)
				if len(line) > 0 && !p.deliver(OutputFrame{Stream: streamStderr, Data: line}) {
					return
				}
				prefix = nil
			}
		}
		if complete {
			if err != nil {
				return
			}
			truncated = false
		}
	}
}

// deliver hands one frame to the consumer and reports whether the pump may go on.
//
// The unbuffered attempt comes FIRST and it is not an optimisation: with both a
// free slot and a closed `abandon` ready, a single select would drop, at random,
// frames the consumer was perfectly able to take. Trying delivery on its own means
// a teardown can only ever abandon a frame that is genuinely stuck.
//
// Past the byte budget it waits for the consumer the same way, polling what is
// queued: the consumer takes frames from the channel and tells nobody.
func (p *procProcess) deliver(frame OutputFrame) bool {
	p.deliverMu.Lock()
	defer p.deliverMu.Unlock()
	budget := cmp.Or(p.queueBudget, outputQueueBytes)
	for len(p.out) > 0 && p.queuedBytes()+len(frame.Data) > budget {
		select {
		case <-p.abandon:
			p.abandonedFrames.Add(1)
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case p.out <- frame:
		p.noteSent(len(frame.Data))
		return true
	default:
	}
	select {
	case p.out <- frame:
		p.noteSent(len(frame.Data))
		return true
	case <-p.abandon:
		p.abandonedFrames.Add(1)
		return false
	}
}

// queuedBytes is the size of the frames still in the channel (deliverMu held).
func (p *procProcess) queuedBytes() int {
	total := 0
	for i := 1; i <= len(p.out); i++ {
		total += p.sent[(p.sentNext-i+len(p.sent))%len(p.sent)]
	}
	return total
}

func (p *procProcess) noteSent(n int) {
	p.sent[p.sentNext] = n
	p.sentNext = (p.sentNext + 1) % len(p.sent)
}

// procProcess is a live native process and its bridged streams.
type procProcess struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    io.ReadCloser
	out       chan OutputFrame
	waitDone  chan struct{}
	waitDelay time.Duration
	stopping  atomic.Bool
	// The catalog's existing waiter map is also the authority for recovering an
	// oversized initialize answer. Set before its request reaches stdin.
	commandResponses atomic.Pointer[toolCommandCache]
	// The Codex session whose own skills/list requests may be answered over the
	// line limit, recovered the same way. Set before the first request is written.
	catalogResponses atomic.Pointer[codexSession]
	drainAbandoned   atomic.Bool

	exit    int
	waitErr error

	// guardOutcome is the setup guard's typed status pipe, nil for ordinary sessions.
	guardOutcome       *os.File
	guardCleanupFailed bool
	guardOutcomeKnown  bool

	// endTree is the session guard's tree kill, engaged by closing its watch:
	// the guard SIGKILLs every descendant — a process that left the process
	// group included — and exits with it. nil where no guard stands (non-Linux),
	// so Stop's escalation falls back to the process-group kill there.
	endTree func()
	// endTreeBound is how long Stop waits for endTree before the group kill:
	// the guard's tree-kill bound, set with endTree; zero leaves the delay.
	endTreeBound time.Duration

	// confinement is how the child runs (Landlock, or none and why).
	confinement confine.State
	// tempDir is the confined child's own TMPDIR (bind-mounted into its mount namespace
	// and granted ReadWrite under Landlock), empty when unconfined.
	tempDir string
	// previewSocket is the network boundary's preview bridge; empty when the
	// child shares the engine's network (DialPreview).
	previewSocket string

	// mu guards the stdin LIFECYCLE state and the lazily built write gate. It is
	// held for state decisions ONLY and NEVER across a write to the child.
	//
	// ⛔ THAT SEPARATION IS THE FIX. Send used to take this same mutex and hold
	// it across a blocking Write, so a child that stopped draining its stdin froze
	// the one lock Stop needs to close that stdin: the process could not be told to
	// go away by the only path that could have unblocked the writer.
	mu        sync.Mutex
	stdinDone bool
	// stdinBroken is set when a frame was left HALF WRITTEN. It is terminal: the
	// child is mid-line, so the next frame would be read as this one's tail.
	stdinBroken error
	// writeGate serializes frames (capacity 1). It is a channel and not a Mutex
	// because a waiting writer must be able to give up when ITS context ends — a
	// sync.Mutex has no bounded acquire.
	writeGate chan struct{}

	// abandon releases pumps blocked on delivery after a forced Stop or an
	// expired natural-exit drain. The ordinary EOF path never abandons output.
	abandon         chan struct{}
	abandonOnce     sync.Once
	abandonedFrames atomic.Int64

	// The two pumps deliver one at a time, so out holds the last len(out) frames sent,
	// in order, and their sizes are the last len(out) entries of sent.
	deliverMu   sync.Mutex
	queueBudget int // 0: outputQueueBytes
	sent        [outputQueueFrames]int
	sentNext    int
}

// ErrOutputAbandoned classifies a Wait or Stop that DID reap the child but had to give up
// on output to get there. It is additive and fixed: the runtime wraps a Stop error
// in a credential-safe wrapper whose text is deliberately generic, and that wrapper
// preserves Unwrap — so this sentinel is what survives for errors.Is, while nothing
// provider-controlled travels with it.
var ErrOutputAbandoned = errors.New("sessions: native output was abandoned to complete a forced teardown")

// ErrChildNotReaped classifies the other outcome, and the distinction is the point:
// a stop that returns ErrOutputAbandoned has collected its child, a stop that
// returns this one has NOT and the caller must not treat the process as gone.
var ErrChildNotReaped = errors.New("sessions: the native child was not reaped")

// writeDeadliner is the bound the native stdin pipe ACTUALLY offers.
//
// ⛔ CONTEXT DOES NOT WRAP Write. io.Writer takes no context and no amount of
// select around it can retract a write that is already blocked in the kernel, so
// a Send that only reads ctx at the door is not bounded by it. exec.Cmd's
// StdinPipe hands back the write end of an os.Pipe (behind a close-once shim that
// promotes the file's methods), and an os.Pipe IS registered with the runtime
// poller: a write deadline aborts a blocked write and returns what it managed to
// write. That is the mechanism this file uses, and it is probed rather than
// assumed — a stdin that is not pollable answers ErrNoDeadline.
type writeDeadliner interface {
	SetWriteDeadline(time.Time) error
}

// writeAborted is the past instant used to expire an in-flight write. Any time in
// the past works; a fixed one keeps the intent readable.
var writeAborted = time.Unix(1, 0)

// Send writes one NDJSON line (plus a newline) to the process's stdin, BOUNDED BY
// ITS CONTEXT.
//
// The bound is real, not decorative: a driver dispatch that says "30 seconds" is
// answered by an expiring write, never by a caller blocked on a child that has
// stopped reading. Three facts are kept separate and reported honestly, because a
// caller has to know what to record:
//
//   - NOT ATTEMPTED — an already-expired context, or a context that ends while
//     this frame waits behind another one. NO byte of it reached the child.
//   - NOTHING WRITTEN — the write was attempted and the child took zero bytes.
//     The stream is still clean and the next frame may use it.
//   - HALF WRITTEN — bytes crossed and the frame did not finish. The stream is
//     now unusable and stays that way: see stdinBroken.
func (p *procProcess) Send(ctx context.Context, line []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// An already-canceled request sends NOTHING. Checked before the gate so the
	// answer cannot depend on who else happened to be writing.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("sessions: stdin write not attempted: %w", err)
	}
	gate, err := p.acquireWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { <-gate }()
	// ⛔ THE CANCELLATION IS RE-READ HERE, AND THE REASON IS A SCHEDULING FACT, NOT
	// A STYLE. When a frame queues behind another one, the gate and ctx.Done() can
	// become ready TOGETHER — the previous writer finishes at the moment the caller
	// gives up — and Go's select then picks either arm, both legally. Winning the
	// gate is not evidence that the caller still wants this frame: for a
	// cancellation-only context there is no absolute deadline on the pipe, and a
	// small frame is written and reported as a SUCCESS before the watchdog can run.
	// The independent review measured that: 17 of 32 controlled handoffs put
	// `canceled-queued-frame` on the child's stdin and returned nil.
	//
	// So the decision is made once more, here, where "already canceled" is a fact
	// and not a race: BEFORE any byte of this frame is attempted. A cancellation
	// that arrives AFTER the write has started is a different answer and keeps its
	// existing one — attempted, possibly partial, never retroactively unattempted.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("sessions: stdin write not attempted: the request was canceled while it waited for another frame: %w", err)
	}
	// Re-read the state AFTER the gate: a Stop may have closed stdin, or the
	// previous holder may have broken the stream, while this frame waited.
	if err := p.stdinWritable(); err != nil {
		return err
	}
	// One private buffer, written in ONE call. `append(line, '\n')` would write the
	// terminator into the CALLER's backing array when it has spare capacity, and
	// line+newline as two writes would let a concurrent frame land between them.
	frame := make([]byte, 0, len(line)+1)
	frame = append(frame, line...)
	frame = append(frame, '\n')

	n, werr := p.writeFrame(ctx, frame)
	if n == len(frame) && werr == nil {
		return nil
	}
	// The deadline or cancellation is the answer the caller asked for; the file's
	// own error is the mechanism that delivered it. Both travel, and the context
	// error is the one errors.Is can match.
	cause := werr
	_, hasDeadline := ctx.Deadline()
	switch {
	case ctx.Err() != nil:
		cause = fmt.Errorf("%w (%v)", ctx.Err(), werr)
	case hasDeadline && errors.Is(werr, os.ErrDeadlineExceeded):
		// ⛔ THE WRITE'S DEADLINE AND THE CONTEXT'S ARE TWO TIMERS FOR ONE INSTANT,
		// and the write's fires first as often as not — the poller wakes the writer
		// while context's own goroutine has yet to record the expiry. The write
		// expired on the deadline THIS context set, so the caller is told about the
		// context and not about a bare i/o timeout it cannot match on.
		cause = fmt.Errorf("%w (%v)", context.DeadlineExceeded, werr)
	}
	if n > 0 && n < len(frame) {
		// ⛔ A HALF FRAME IS ON THE CHILD'S STDIN. The child is parked mid-line, so
		// the next frame would be appended to this one and read as its tail: a
		// silently corrupted NDJSON stream that answers a request nobody sent. The
		// stream is retired here; the run is still stoppable, and Stop is the way out.
		p.poisonStdin(fmt.Errorf(
			"sessions: process stdin is unusable: a frame was left half written (%d of %d bytes) and the child's NDJSON stream cannot be continued", n, len(frame)))
		return fmt.Errorf("sessions: write stdin: %d of %d frame bytes were written before the write ended: %w", n, len(frame), cause)
	}
	if n == 0 {
		return fmt.Errorf("sessions: write stdin: no bytes were written: %w", cause)
	}
	return fmt.Errorf("sessions: write stdin: %w", cause)
}

// acquireWrite takes the write gate, giving up when the caller's context ends.
// Waiting for ANOTHER writer is exactly as bounded as writing: a blocked frame
// must not be able to hold a queue of callers past their own deadlines.
func (p *procProcess) acquireWrite(ctx context.Context) (chan struct{}, error) {
	p.mu.Lock()
	if p.writeGate == nil {
		p.writeGate = make(chan struct{}, 1)
	}
	gate := p.writeGate
	p.mu.Unlock()
	select {
	case gate <- struct{}{}:
		return gate, nil // uncontended: never lose the race to an equally ready ctx
	default:
	}
	select {
	case gate <- struct{}{}:
		return gate, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("sessions: stdin write not attempted: another frame was still being written: %w", ctx.Err())
	}
}

// writeFrame performs the ONE bounded write, and owns the whole mechanism:
// the deadline probe, the watchdog that converts a cancellation into an expired
// write, and the joins that leave nothing running behind it.
func (p *procProcess) writeFrame(ctx context.Context, frame []byte) (int, error) {
	deadliner, canDeadline := p.stdin.(writeDeadliner)
	if canDeadline {
		// Probing IS the point: a stdin that is not pollable (a regular file, a
		// writer a test supplied) answers ErrNoDeadline, and then the deadline is
		// not the bound we have. Setting the context's own deadline here also means
		// the kernel enforces it even if the watchdog is slow to be scheduled, and
		// it clears any deadline a previous frame left behind.
		deadline := time.Time{}
		if d, ok := ctx.Deadline(); ok {
			deadline = d
		}
		if err := deadliner.SetWriteDeadline(deadline); err != nil {
			canDeadline = false
		}
	}
	if done := ctx.Done(); done != nil {
		stop := make(chan struct{})
		watching := make(chan struct{})
		go func() {
			defer close(watching)
			select {
			case <-done:
				if canDeadline {
					_ = deadliner.SetWriteDeadline(writeAborted)
					return
				}
				// No deadline on this writer, so the only bound left is to take the
				// pipe away. It is terminal for the stream and that is acceptable
				// HERE and only here: the caller has already given up on this frame,
				// and an unbounded write would be worse than a closed one.
				p.closeStdin()
			case <-stop:
			}
		}()
		n, err := p.stdin.Write(frame)
		close(stop)
		// Joining the watchdog before returning is what makes "no writer goroutine
		// is left behind" TRUE, and it is also what lets the deadline be cleared
		// below without racing a watchdog that is still about to expire it.
		<-watching
		if canDeadline {
			_ = deadliner.SetWriteDeadline(time.Time{})
		}
		return n, err
	}
	return p.stdin.Write(frame)
}

// stdinWritable reports the stdin lifecycle state under the mutex, held for the
// decision alone.
func (p *procProcess) stdinWritable() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stdinBroken != nil {
		return p.stdinBroken
	}
	if p.stdinDone {
		return errors.New("sessions: process stdin is closed")
	}
	return nil
}

// poisonStdin retires the stream after a half-written frame. The FIRST cause is
// kept: what broke the stream is the fact worth reporting, not what noticed it.
func (p *procProcess) poisonStdin(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stdinBroken == nil {
		p.stdinBroken = err
	}
}

// Output returns the channel of output frames (closed on exit).
func (p *procProcess) Output() <-chan OutputFrame { return p.out }

// Wait blocks until the process exits and returns its exit code.
func (p *procProcess) Wait() (int, error) {
	<-p.waitDone
	return p.exit, p.waitErr
}

// WorktreeSetupCleanup reports the guard's typed outcome after Wait. known=false
// means the guard did not deliver a verdict, which setup treats as unconfirmed
// unless it failed before starting the command.
func (p *procProcess) WorktreeSetupCleanup() (failed, known bool) {
	<-p.waitDone
	return p.guardCleanupFailed, p.guardOutcomeKnown
}

// Stop closes stdin, signals the process group, and escalates after WaitDelay;
// the guard's tree kill then gets its own bound before the group kill.
// If output still cannot finish, it forces pipe closure and joins the pumps.
// The child is reaped independently; incomplete output is reported by Stop.
//
// The context is deliberately IGNORED. Callers reach Stop with a request context
// and one of them already passes context.WithoutCancel: honoring cancellation
// here would return from a teardown that had signaled a process and then not
// waited for it, which is how a session leaks a live child and its group. The
// bound is the ladder itself (WaitDelay steps and the tree-kill bound), not the caller.
func (p *procProcess) Stop(_ context.Context) error {
	select {
	case <-p.waitDone:
		// The direct child and its output are finished, but other group members
		// may have closed their descriptors and continued running.
		_ = procGroupKill(p.cmd)
		return p.completedStopReport()
	default:
	}
	p.stopping.Store(true)
	p.closeStdin()                // EOF for a child that reads stdin, and it unblocks any writer
	_ = procGroupTerminate(p.cmd) // SIGTERM the group: let claude flush its transcript
	delay := p.waitDelay
	if delay <= 0 {
		delay = defaultWaitDelay
	}
	if p.finishedWithin(delay) {
		return p.completedStopReport()
	}
	// Escalate through the session guard when there is one: it kills the whole
	// tree, what left the process group included, and exits with it. Killing the
	// group would kill the guard with the program and leak the rest.
	p.endSessionTree()
	// A group kill before the guard's tree kill ends would kill the guard
	// mid-kill and leave what it had not reached yet.
	if p.finishedWithin(max(delay, p.endTreeBound)) {
		return p.completedStopReport()
	}
	if p.endTree != nil {
		// The guard did not end the tree within its bound (its watch is gone, or a
		// process will not die): the group kill is all that is left to send.
		_ = procGroupKill(p.cmd)
		if p.finishedWithin(delay) {
			return p.completedStopReport()
		}
	}
	// A holder outside the group or a blocked consumer survived both signals.
	// Close readers and release blocked deliveries, then join the owned work. This
	// last rung reports incomplete output separately from an unreaped child.
	p.drainAbandoned.Store(true)
	p.abandonOutput()
	p.closeOutputPipes()
	if p.finishedWithin(delay) {
		return p.forcedTeardownReport()
	}
	return fmt.Errorf("sessions: the process did not finish after SIGTERM, SIGKILL, a forced close of its output pipes and abandoning its output: %w", ErrChildNotReaped)
}

// endSessionTree is Stop's escalation: the session guard kills the whole tree
// and exits with it; without a guard the process-group kill is all there is.
func (p *procProcess) endSessionTree() {
	if p.endTree != nil {
		p.endTree()
		return
	}
	_ = procGroupKill(p.cmd)
}

// completedStopReport preserves incomplete-output evidence after a natural drain
// timeout or a previous Stop. The closed waitDone guarantees the child was reaped.
func (p *procProcess) completedStopReport() error {
	if errors.Is(p.waitErr, ErrChildNotReaped) {
		return p.waitErr
	}
	if p.drainAbandoned.Load() || errors.Is(p.waitErr, ErrOutputAbandoned) {
		return p.forcedTeardownReport()
	}
	return p.waitErr
}

// childWasReaped reads a Wait or Stop error for the ONE question a caller's lifecycle
// decision turns on: is that process gone?
//
// ⛔ AN ERROR ABOUT OUTPUT IS NOT AN ANSWER OF "NO". A forced teardown that
// abandoned output still collected its child, and the runtime converts this verdict
// into "the claim may be released" (runtime.go, teardownLiveWithContext), so reading
// any non-nil error as "still running" would keep a claim and a pending generation
// alive for a process that no longer exists. ErrChildNotReaped is the "no", and it
// wins if both ever travel together.
func childWasReaped(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, ErrChildNotReaped) {
		return false
	}
	var observed *reapedWaitError
	return errors.As(err, &observed) || errors.Is(err, ErrOutputAbandoned)
}

// reapedWaitError retains a non-exit exec error and the independent positive
// ProcessState evidence. Only the native wait coordinator constructs it.
type reapedWaitError struct{ cause error }

func (e *reapedWaitError) Error() string { return e.cause.Error() }
func (e *reapedWaitError) Unwrap() error { return e.cause }

// OutputIncomplete is read after Wait. It retains forced-drain evidence even
// when explicit Stop keeps the existing successful-collection Wait result.
func (p *procProcess) OutputIncomplete() bool {
	<-p.waitDone
	return p.drainAbandoned.Load() || p.abandonedFrames.Load() > 0
}

// abandonOutput releases blocked deliveries after a forced output drain.
// It is idempotent; healthy EOF delivery never reaches it.
func (p *procProcess) abandonOutput() {
	if p.abandon == nil {
		return // a handle built without pumps (no Launch); nothing can be blocked
	}
	p.abandonOnce.Do(func() { close(p.abandon) })
}

// forcedTeardownReport says what the last rung actually gave up. The child WAS
// reaped in both cases — that is why they are errors about output and not about
// the process — and neither carries a byte of what was dropped: a count and the
// fixed sentinel, nothing provider-controlled.
func (p *procProcess) forcedTeardownReport() error {
	if dropped := p.abandonedFrames.Load(); dropped > 0 {
		return fmt.Errorf("sessions: the child was reaped, but %d output frame(s) could not be delivered and were abandoned, and the output pipes were closed, to finish the teardown: %w", dropped, errors.Join(ErrOutputAbandoned, p.waitErr))
	}
	return fmt.Errorf("sessions: the child was reaped, but output did not finish within the drain bound; its pipes were closed and further output is not bridged: %w", ErrOutputAbandoned)
}

// finishedWithin reports whether the child was reaped and both pumps joined within d.
func (p *procProcess) finishedWithin(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-p.waitDone:
		return true
	case <-timer.C:
		return false
	}
}

// closeOutputPipes closes the owned readers. Closing an os.File twice is harmless.
func (p *procProcess) closeOutputPipes() {
	if p.stdout != nil {
		_ = p.stdout.Close()
	}
	if p.stderr != nil {
		_ = p.stderr.Close()
	}
}

// PID is the process id (0 if not started).
func (p *procProcess) PID() int {
	if p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// TempDir returns the confined child's private TMPDIR (empty when unconfined).
func (p *procProcess) TempDir() string {
	if p == nil {
		return ""
	}
	return p.tempDir
}

// DialPreview connects to address, a loopback port the session listens on, in
// the session's own network: through the boundary's bridge when it has one.
func (p *procProcess) DialPreview(ctx context.Context, address string) (net.Conn, error) {
	if p.previewSocket != "" {
		return egress.DialPreview(ctx, p.previewSocket, address)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", address)
}

// closeStdin closes the child's input once. It is safe to call WHILE a Send is
// blocked in Write on the same pipe — that is the point of it no longer sharing a
// mutex with the write: os.File's poller unblocks the pending write instead of
// waiting for it, so a stop can always reach a child that stopped reading.
func (p *procProcess) closeStdin() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.stdinDone {
		if p.stdin != nil {
			_ = p.stdin.Close()
		}
		p.stdinDone = true
	}
}

// defaultWaitDelay bounds a graceful stop before SIGKILL when no spec delay is set.
const defaultWaitDelay = 5 * time.Second

// ErrOutputLineTooLong means a native output record exceeded its byte ceiling.
// No prefix is delivered: it could otherwise become a different valid JSON record.
var ErrOutputLineTooLong = errors.New("sessions: native output line exceeds its byte limit")

// readBoundedLine retains at most limit bytes plus two bytes for CRLF. ReadSlice
// adds at most the reader's fixed buffer as read-ahead; it never collects a whole
// oversized record. Excess is terminal, so no unbounded discard is needed.
func readBoundedLine(br *bufio.Reader, limit int) ([]byte, error) {
	return readBoundedLineWithOverflow(br, limit, nil)
}

// overflowHead is how much of an over-long line its replacement is chosen from.
const overflowHead = 64 << 10

// readBoundedLineWithOverflow lets overflow replace an over-long line. The rest of
// the line is read and discarded without being retained, however long it is, and
// overflow gets the line's first overflowHead bytes, its size and its SHA-256 (both
// without the line ending). A nil replacement is ErrOutputLineTooLong, and no
// truncated prefix is output. Stop and the natural-exit drain bound close the owned
// reader even without a newline.
func readBoundedLineWithOverflow(br *bufio.Reader, limit int, overflow func(prefix []byte, size int, sum []byte) []byte) ([]byte, error) {
	if limit <= 0 {
		limit = maxOutputLine
	}
	var line []byte
	for {
		fragment, err := br.ReadSlice('\n')
		size := len(line) + len(fragment)
		if size > limit+2 {
			if overflow == nil {
				return nil, ErrOutputLineTooLong
			}
			// The replacements read the head of the line only: what the record is.
			prefix := make([]byte, 0, overflowHead)
			prefix = append(prefix, line[:min(len(line), overflowHead)]...)
			prefix = append(prefix, fragment[:min(len(fragment), overflowHead-len(prefix))]...)
			hash := sha256.New()
			var held []byte // CR/LF read last: the line ending, unless more of the line follows
			size = 0
			add := func(b []byte) {
				if body := trimCRLF(b); len(body) > 0 {
					hash.Write(held)
					hash.Write(body)
					size += len(held) + len(body)
					held, b = held[:0], b[len(body):]
				}
				held = append(held, b...)
			}
			add(line)
			for {
				add(fragment)
				if !errors.Is(err, bufio.ErrBufferFull) {
					break
				}
				fragment, err = br.ReadSlice('\n')
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			if replacement := overflow(prefix, size, hash.Sum(nil)); replacement != nil {
				return replacement, err
			}
			return nil, ErrOutputLineTooLong
		}
		if size > cap(line) {
			grown := make([]byte, len(line), min(limit+2, max(size, 2*cap(line))))
			copy(grown, line)
			line = grown
		}
		line = append(line, fragment...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		line = trimCRLF(line)
		if len(line) > limit {
			if overflow != nil {
				sum := sha256.Sum256(line)
				if replacement := overflow(line, len(line), sum[:]); replacement != nil {
					return replacement, err
				}
			}
			return nil, ErrOutputLineTooLong
		}
		return line, err
	}
}

// trimCRLF drops a trailing CR/LF from a line.
func trimCRLF(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

// exitCodeOf maps a cmd.Wait error to an exit code. A non-zero exit returns the
// code with a nil error (an expected outcome the caller branches on); a true
// execution failure returns -1 with the error.
func exitCodeOf(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode(), nil
	}
	return -1, err
}

// childTempDir is the confined child's own TMPDIR, the first one its environment names
// (pr.command puts it first), or "" for a child that is not confined.
func childTempDir(state confine.State, env []EnvVar) string {
	if state.Mode == confine.ModeNone {
		return ""
	}
	for _, v := range env {
		if v.Name == "TMPDIR" {
			return v.Value
		}
	}
	return ""
}

// withPassThroughEnv is env with the proxy and trust variables it inherited replaced by the
// run's pass-through proxy's (egress.StartPassThrough): the child's proxy is the run's, with
// its credential, and its trust file holds this server's bundle and the run's authority.
func withPassThroughEnv(env, proxyEnv []string) []string {
	out := make([]string, 0, len(env)+len(proxyEnv))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if proxy, trust := driverfacts.NetworkEnv(key); proxy || trust || strings.EqualFold(key, "GIT_SSL_CAINFO") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, proxyEnv...)
}
