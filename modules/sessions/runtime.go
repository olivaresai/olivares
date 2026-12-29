// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// runtimeState holds the OPERATE runtime: the governed seams (all deny-closed or
// additive by default), the configuration, and the in-memory registry of LIVE
// processes (the durable state of record is the sessions_run table; this map is
// the live handles keyed by tenant|run_ref).
type runtimeState struct {
	// leads says whether sessions and terminals may start on this server now (takeover.go).
	leads leaderGate
	// endStartWork ends the context of the work a takeover leaves running beside it; Stop joins that
	// work with followWG.
	endStartWork      context.CancelFunc
	DocumentConverter func(context.Context, string, []byte) ([]byte, error)
	DocumentOCR       func() bool
	limitResumeCancel context.CancelFunc
	limitResumeWG     sync.WaitGroup
	// toolMu holds launch selection through live registration against release removal.
	toolMu sync.RWMutex
	// starts admits session starts: one initialization per tool home, a host width at
	// once (start_admission.go).
	starts *startAdmission
	// homes is the sessions running in each tool home that is not one session's own
	// (shared_profile_home_session.go).
	homes homeUses
	*Dependencies
	// secretHostLookup resolves the address of a secret that agents use; nil is the
	// server's own resolver (session_secret_door.go).
	secretHostLookup secretHostLookupFunc

	launchObserver        runtimeLaunchObserverState
	factsCache            runFactsCache
	queuedAuthMu          sync.Mutex
	queuedRefs            map[string]auth.PrincipalRef
	skillsMu              sync.Mutex
	skillDeliveries       map[string]*sessionSkillDelivery
	sessionSkills         SessionSkillsSource
	sessionSkillHomesRoot string

	// sessionWorkspaceRoot is where a run with NO registered workspace gets a
	// directory of its own (<root>/<run_ref>), wired by the composition root from
	// the engine's data directory. Empty is DENY-CLOSED for such a run
	// (runtime_workspace_dir.go): the alternative is the engine's own working
	// directory, which is the defect that root exists to remove.
	sessionWorkspaceRoot string
	// personalFilesRoot holds one folder per person (<root>/<user-id>), wired from the
	// data directory (personal_folder.go). Empty leaves personal folders off, and
	// personalMu keeps one person's first two requests from registering it twice.
	personalFilesRoot string
	personalMu        sync.Mutex
	undecidedFSWarned sync.Map
	// attachmentRoot is where images attached to a message are kept (run_attachment.go).
	// Empty refuses attaching with a 503.
	attachmentRoot string
	// checkpointRoot is where each session's turn checkpoints are kept (run_checkpoints.go).
	// Empty takes none.
	checkpointRoot string
	// updateFrom and updateTo are the update window (WithUpdateWindow): the launches that failed
	// in it are asked again at the start.
	updateFrom, updateTo time.Time
	// checkpointDiffs keeps what differs between two snapshots of a session for the
	// checkpoint list (run_checkpoints.go).
	checkpointDiffs checkpointDiffMemo
	// sessionWorkspaceRootRefusal is why a root the composition root OFFERED was
	// not taken (runtime_workspace_dir.go, validateSessionWorkspaceRoot). It is
	// kept so a refused wiring answers with the reason and its remedy instead of
	// with the generic "nothing is wired": an operator who configured a root and
	// sees "not wired" has no way to learn that the value they set is the problem.
	sessionWorkspaceRootRefusal error
	// dirOwner is the ownership condition the session-workspace root is validated
	// with (runtime_workspace_dir.go). Nil is the platform's own check; a control
	// substitutes one to measure another condition on its own.
	dirOwner dirOwnerFunc
	// workspaceRegistryScanRows is how many of a tenant's workspace registrations
	// one release reads before it refuses to conclude that none of them sits under
	// the directory it is about to remove (runtime_workspace_dir.go). Zero is the
	// default bound; a control lowers it so the REFUSAL past the bound can be
	// measured without registering thousands of workspaces. A field and not a
	// package variable, so one test's bound cannot race another's.
	workspaceRegistryScanRows int
	// worktreeRoot is where a session launched with the worktree option gets its git
	// worktree (<root>/<run_ref>), and worktreeBranchPrefix starts the branch name it
	// is given (runtime_worktree.go). Empty root is DENY-CLOSED for that option only.
	worktreeRoot         string
	worktreeBranchPrefix string
	// worktreeRootRefusal is why a worktree directory the composition root offered
	// was not taken, kept so the refusal a launch gets names the value and its remedy.
	worktreeRootRefusal error
	// activityAudits is when each person's read of each session (activity, messages,
	// attach) was last recorded (session_activity.go).
	activityAudits sync.Map
	// origins holds each launched run's origin (run_origin.go), keyed by liveKey, and
	// foreignBearers the runs whose bearer was refused to a caller that was not the run.
	origins        sync.Map
	foreignBearers sync.Map

	program string // the executable to launch ("claude")
	// drivers is the OPERABLE set of registered provider drivers, keyed by driver
	// key. Registration is what makes a provider launchable on this node —
	// readiness is per driver, never one shared flag. The historical
	// Claude path is not in here: it is the frame-driven runtime, unchanged.
	drivers map[string]ProviderDriver
	// driverPrograms are the operator's explicit executable overrides per driver.
	// Absent ⇒ programResolver, then the driver's own official program name.
	driverPrograms map[string]string
	// openCodeSearchDir holds the ripgrep OpenCode's glob and grep run, and
	// openCodeRipgrepSHA256 is its pin (WithOpenCodeSearchDir); "" when the node
	// installs none.
	openCodeSearchDir     string
	openCodeRipgrepSHA256 string
	// programPinned records that WithProgram set the Claude executable explicitly.
	programPinned bool
	// hookDataDir and hookBinary place a Claude session's PEP hook settings
	// (ConfigureClaudeHookPEP): the engine's data directory and its own binary.
	hookDataDir, hookBinary string
	// providerCreds are the governed managed-injection adapters, per driver. There
	// is NO default: a managed launch of a driver with no adapter is refused by
	// name rather than borrowing another provider's issuer.
	providerCreds map[string]ProviderCredentialSource
	// productVersion is what Olivares calls itself in a provider handshake. The
	// composition root supplies the build's value; the module invents none.
	productVersion string
	// driverCallTimeout bounds one client->server protocol request;
	// driverApprovalDeadline bounds one server->client approval.
	driverCallTimeout      time.Duration
	driverApprovalDeadline time.Duration
	// environmentRef is this node's persistent execution-environment identity
	// late-bound by the composition root. "" keeps launches and continuations
	// deny-closed.
	environmentRef              string
	baseURL                     string // optional ANTHROPIC_BASE_URL → Olivares' inference gateway
	idleWindow                  time.Duration
	waitDelay                   time.Duration
	ringFrames                  int
	ringBytes                   int
	credentialHeartbeatInterval time.Duration
	stopSweepInterval           time.Duration
	idleAutoStopPolicy          func(context.Context) (time.Duration, error)
	idleSettingMissed           string        // cause of the previous sweep's failed read; cleared when a read succeeds
	idleSettingWarned           string        // cause of the last unreadable-setting warning; cleared when the read succeeds
	idleSweepInterval           time.Duration // zero: idlePolicySweepInterval
	maxBootResumes              int           // <= 0: derived from host RAM budget (runtime_engine_stop_resume.go)
	bootResumeConcurrency       int           // <= 0: defaultBootResumeConcurrency
	sweepCancel                 func()

	// rewindAdmitted, when set, runs in a rewind once openRunGit judged the folder and
	// before the rewind reads or writes it: where a test changes what the folder's name
	// leads to.
	rewindAdmitted func()
	// checkpointStep, when set, runs at a step of a message's snapshot (snapshotWatch):
	// where a test makes the snapshot slow.
	checkpointStep func(stage, name string)
	// checkpointTimer, when set, stands for time.AfterFunc as the deadline a message waits
	// for its snapshot (checkpointDeadline): where a test says when the message goes on. A
	// seam of its own, so a test that replaces afterFunc for a run's ceiling never sees it.
	checkpointTimer func(time.Duration, func()) runTimer
	// confineProtect are the paths no session child may reach (the engine data
	// directory); nil leaves children unconfined (runtime_confinement.go).
	confineProtect      []string
	confineRequired     bool
	processViewRequired bool
	// folderHome is the directory inside the data directory a deployment keeps its
	// registered folders in (WithFolderHome); "" names none.
	folderHome string
	// serverData is the protected list, the login homes, the folder home and the personal
	// files root as the folder check compares them, resolved once for the paths configured
	// (workspace_server_data.go). A change of a configured path resolves them again.
	serverData atomic.Pointer[serverDataView]
	// folderIndex is the last reading of every registered folder, which a folder may not
	// overlap when another organization or person registered it (workspace_folder_overlap.go).
	folderIndex folderIndexCache
	// folderRights is what this node knows of changes to who reaches a folder
	// (session_folder_hold.go).
	folderRights folderRights
	// shipPreview caches remote-control preview snapshots per folder state (run_ship_own.go).
	shipPreview shipPreviewCache
	// shipStep, when set by a test, runs between steps of CommitRun (B4 race probes).
	shipStep func(step string)
	// editionEntries are the names the edition keeps in the data directory, lowercased
	// (WithServerDataEntries): server data entries beside serverDataEntries.
	editionEntries []string
	// limits are the per-person cap and the per-session ceilings (session_ceilings.go).
	limits SessionLimits
	// credentialDataDir is the engine data directory, the one protected folder whose run
	// directory a broker may grant from (session_credentials.go); empty grants from none.
	credentialDataDir string

	// afterFunc is the TIMER seam behind the template duration ceiling. It is a
	// seam of its own and not a derivative of the module clock, because a controllable
	// clock with an uncontrollable timer measures the HOST: the test would move the fake
	// clock an hour and then wait an hour of wall time for time.AfterFunc to fire. The
	// production value is time.AfterFunc; a test substitutes one it can trigger.
	afterFunc func(time.Duration, func()) runTimer

	mu                     sync.Mutex
	live                   map[string]*liveRun
	traceMu                sync.Mutex
	traceTokens            map[[32]byte]*liveRun
	approvalWorkers        map[string]context.CancelFunc
	resumeApprovalWatchers map[string]resumeApprovalWatcher
	resumeApprovalSeq      uint64
	pendingResumeIntents   map[string]pendingResumeIntent
	approvalWorkersStopped bool
	// stopping is closed when the engine begins to stop (BeginStop); hostStopping asks the
	// host whether it is going down, and stopGrace is how long a tool ended by SIGTERM waits
	// for the engine's own stop before its end is its own (engineEnded).
	stopping     chan struct{}
	stoppingOnce sync.Once
	hostStopping func(context.Context) bool
	stopGrace    time.Duration
	approvalWG   sync.WaitGroup
	pushStopped  bool
	pushWG       sync.WaitGroup
	// followWG holds a run's follow-up work that runs off its caller and reads the store:
	// the queue's send at launch and at a turn's end, the background checkpoint pass, and the
	// report (and the agent tree's stop) once a run settles. What a takeover leaves running
	// beside it too (endStartWork). followStopped (guarded by mu) rejects late adds once Stop
	// begins waiting, preventing WaitGroup Add/Wait races at shutdown.
	followStopped bool
	followWG      sync.WaitGroup

	// opMu guards opLocks; opLocks serializes lifecycle OPERATIONS on the same run
	// (resume/stop/cleanup/delete) so two operators cannot double-launch or race a
	// transition. The bridge's finalize() runs independently and is made safe by the
	// state-machine guard in transition(), not by this lock (so a stop waiting on
	// finalize cannot deadlock it).
	opMu    sync.Mutex
	opLocks map[string]*opLock

	// retireMu serializes retired-home moves (retirePersonsHomes) and retirement cancellations
	// (cancelDeferredRetirementAndNameRoot) against live runs finishing tool-file masking
	// (maskLaunchToolFiles): any home held by a live run whose tool files have not yet been
	// masked stays in place until that run finishes masking, then deferredRetirements retries
	// retirement. Lock order: retireMu -> (DB view, rt.mu, lr.mu, persons.mu), never reversed.
	retireMu            sync.Mutex
	deferredRetirements map[string]ProviderProfile

	// deferredSettlements is a defensive queue of orphaned runs whose runtime
	// credentials have already been revoked during recovery, but whose row
	// settlement transaction was refused by a disposition hold (for example, if
	// another held kind or stricter policy refuses the settlement write). The end of
	// a session that the store did not take waits here too (finalize).
	// Protected by mu; retried in the background until settled or stopped.
	deferredSettlements        map[string]deferredSettlement
	deferredSettlementCancel   context.CancelFunc
	deferredSettlementStopped  bool
	deferredSettlementWG       sync.WaitGroup
	deferredSettlementInterval time.Duration
	deferredSettlementSweeps   atomic.Int64

	// unreadStops holds the runs the sweep ended because it could not read the emergency stop,
	// until they go on or a stop covers them (continueUnreadStops). Protected by mu.
	unreadStops map[string]unreadStop
}

type deferredSettlement struct {
	tenant model.TenantID
	runRef string
	// detail is why the run ended, when its handle is lost (ended is nil).
	detail string
	// ended is the launch that ended here: only its row is settled, never that of a later launch.
	// It is asked why it ended when the row is written (lostEnd), because somebody may have
	// stopped it since.
	ended *liveRun
}

// heldSettlementError marks a disposition refusal met only while settling an
// orphaned run row AFTER its Claim was released and its runtime credentials were
// already revoked. Because sessions.live admits additive settlement updates under
// a legal hold, this is a defensive fallback (for example, if another held kind
// in the settlement transaction refuses the write): recovery records it and
// defers settlement without taking down promotion or leaving live credentials behind.
type heldSettlementError struct {
	err error
}

func (e *heldSettlementError) Error() string { return e.err.Error() }
func (e *heldSettlementError) Unwrap() error { return e.err }

// opLock is a per-run operation permit with a reference count so it can be
// reclaimed. The permit is ONE token in a single-capacity channel rather than a
// mutex: a waiter must be able to select between the permit and its caller's
// cancellation, and sync.Mutex.Lock offers no such choice. refs counts the
// holder plus every queued waiter, so the entry stays reachable for as long as
// anyone can still act on it.
type opLock struct {
	token chan struct{}
	refs  int
}

// runTimer is the cancellable one-shot the duration ceiling arms (*time.Timer in
// production).
type runTimer interface{ Stop() bool }

// realAfterFunc is the production timer seam.
func realAfterFunc(d time.Duration, f func()) runTimer { return time.AfterFunc(d, f) }

// newRuntimeState builds the runtime with DENY-CLOSED launch credentials/runner
// and additive (no-op) governance gates.
func newRuntimeState(d *Dependencies) *runtimeState {
	if d == nil {
		d = &Dependencies{}
	}
	d.normalize()
	rt := &runtimeState{
		Dependencies:                d,
		program:                     "claude",
		drivers:                     map[string]ProviderDriver{},
		driverPrograms:              map[string]string{},
		providerCreds:               map[string]ProviderCredentialSource{},
		driverCallTimeout:           defaultDriverCallTimeout,
		driverApprovalDeadline:      defaultDriverApprovalDeadline,
		idleWindow:                  defaultRuntimeIdleWindow,
		waitDelay:                   defaultWaitDelay,
		ringFrames:                  defaultRingFrames,
		ringBytes:                   defaultRingBytes,
		credentialHeartbeatInterval: defaultLeaseTTL / 2,
		live:                        map[string]*liveRun{},
		traceTokens:                 map[[32]byte]*liveRun{},
		opLocks:                     map[string]*opLock{},
		deferredRetirements:         map[string]ProviderProfile{},
		deferredSettlements:         map[string]deferredSettlement{},
		unreadStops:                 map[string]unreadStop{},
		deferredSettlementInterval:  defaultDeferredSettlementInterval,
		afterFunc:                   realAfterFunc,
		starts:                      newStartAdmission(hostStartWidth()),
		stopping:                    make(chan struct{}),
		hostStopping:                hostStopping,
		stopGrace:                   engineStopGrace,
	}
	return rt
}

// errNilOperationContext refuses an admission request that carries no context at
// all. That is a programming error at the call site, not a canceled or expired
// request, so it is a distinct fixed private error and never a caller status.
var errNilOperationContext = errors.New("run operation admission requires a context")

// lockRunContext admits ONE operation owner per key and returns that owner's
// single release, or refuses with the caller's own context error.
//
// The wait itself is cancellable: a caller whose context ends while another
// owner holds the key leaves the queue instead of being admitted late, because
// a canceled waiter is not an active execution owner.
//
// Cancellation is checked twice and the two checks answer different questions.
// The first refuses a caller that was ALREADY canceled or expired, so an
// already-dead request cannot consume a free permit. The second runs immediately
// after a token is received, because the select below may pick the token branch
// when both are ready; observing the cancellation there returns the permit
// instead of carrying it into an operation nobody is waiting for.
//
// It promises cancellation-aware waiting and nothing more: no fairness or FIFO
// order between waiters, no finite bound for a caller whose context cannot be
// canceled, and no atomicity between a context signal and a process effect.
// Cancellation observed AFTER a successful return belongs to the operation body.
func (rt *runtimeState) lockRunContext(ctx context.Context, key string) (func(), error) {
	if ctx == nil {
		return nil, errNilOperationContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err // refused before an entry is allocated: no reference, no permit
	}
	l := rt.retainOpLock(key)
	select {
	case <-l.token:
	case <-ctx.Done():
		rt.releaseOpRef(key, l) // never held the permit; drop exactly this waiter's reference
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		l.token <- struct{}{} // hand the permit straight back to the next waiter
		rt.releaseOpRef(key, l)
		return nil, err
	}
	return rt.opReleaser(key, l), nil
}

// lockRun is the uncancellable compatibility entrypoint. It is the SAME
// exclusion as lockRunContext on the SAME token namespace — not a second
// mechanism — waiting on a context that is never canceled.
//
// The kill-switch sweep is its only caller and stays here deliberately: routing
// that wait through a cancellable sweep context would newly skip emergency-stop
// admission whenever the sweep is canceled, which would be a policy change.
func (rt *runtimeState) lockRun(key string) func() {
	release, err := rt.lockRunContext(context.Background(), key)
	if err != nil {
		// Unreachable: context.Background() is not nil, never canceled and has no
		// deadline, and those three are the only refusals above. Returning a no-op
		// release instead would be the one way to lose exclusion on this path, so
		// the impossible case fails loudly rather than silently admitting a second
		// owner of a live process.
		panic("sessions: background run operation admission refused: " + err.Error())
	}
	return release
}

// retainOpLock takes one reference on key's entry, creating it with its single
// permit when absent, and returns that EXACT entry. Taking the reference under
// opMu before waiting outside it is what keeps a holder's release from reclaiming
// an entry a queued waiter still points at.
func (rt *runtimeState) retainOpLock(key string) *opLock {
	rt.opMu.Lock()
	defer rt.opMu.Unlock()
	l := rt.opLocks[key]
	if l == nil {
		l = &opLock{token: make(chan struct{}, 1)}
		l.token <- struct{}{}
		rt.opLocks[key] = l
	}
	l.refs++
	return l
}

// releaseOpRef drops exactly one reference and reclaims the entry only when the
// last reference to that IDENTICAL entry is gone. The identity comparison matters:
// a late drop must never delete a successor entry that a different operation is
// already using under the same key.
func (rt *runtimeState) releaseOpRef(key string, l *opLock) {
	rt.opMu.Lock()
	defer rt.opMu.Unlock()
	l.refs--
	if l.refs == 0 && rt.opLocks[key] == l {
		delete(rt.opLocks, key)
	}
}

// opReleaser builds the one release closure handed to an admitted owner. It is
// idempotent against concurrent duplicate calls as well as sequential ones, so a
// double release can neither mint a second permit nor drive the reference count
// below zero.
//
// The permit is returned BEFORE the owner's reference is dropped. In the reverse
// order the entry could be reclaimed and a fresh one created for the same key
// while this owner still carried the old permit — two owners of one run.
func (rt *runtimeState) opReleaser(key string, l *opLock) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			l.token <- struct{}{}
			rt.releaseOpRef(key, l)
		})
	}
}

// defaultRuntimeIdleWindow: an operated session with no output within this window
// is DERIVED as idle (the process is not killed; idle is a read-time projection,
// like the observe overlay's cc_state — never a stored flip-flop).
const defaultRuntimeIdleWindow = 5 * time.Minute

// liveRun is a process Olivares currently supervises.
type liveRun struct {
	// startTicket is the start's admission, released once its tool initialized, or once its
	// process ended when it did not (start_admission.go).
	startTicket *startTicket

	durableTurns    []model.ID
	unsettledTurns  map[model.ID]string // outcome whose store write failed, written again at process end
	admittedTurn    model.ID            // a checked input's row, committed with its admission (admitRunTurn)
	costCapMicroUSD int64
	costSpent       int64
	costOverflowed  bool
	runTimeout      bool
	program         string      // canonical executable selected before confinement and launch
	programIdentity fs.FileInfo // immutable identity captured before exec
	// authorityMu pins registration while a profiled effect commits and publishes.
	authorityMu sync.RWMutex
	tenant      model.TenantID
	runRef      string
	runID       model.ID
	transport   Transport
	proc        Process
	// setupProcess marks a one-shot worktree setup in launch-error custody. Its
	// typed cleanup outcome is persisted by the bridge's final settlement.
	setupProcess bool
	ring         *outputRing
	// outputMu serializes publication and recording with output finalization.
	outputMu     sync.Mutex
	outputClosed bool
	// redact withholds this session's vault secret values from everything the
	// plane stores or streams of its output (nil: the session has none).
	redact *secretRedactor
	// sentMessage is the person's message this launch last sent its tool ("" before any):
	// a refused start's log line masks where the tool's error repeats it (redactedCause).
	sentMessage string
	// personWords are the other texts of the person this launch carries, which its tool may
	// repeat in a refusal: the session's title and the instructions appended to its system
	// prompt (a template's, a department's). The same line masks them.
	personWords           []string
	hasStoredConversation bool
	// toolFiles is where the tool keeps its own state, masked of every value redact holds
	// once the process has ended (tool_files_mask.go).
	toolFiles toolFiles
	// homeHold is the session's place in a tool home it shares with other sessions, given
	// back once its tool's files are masked at its end (shared_profile_home_session.go).
	homeHold *homeHold
	// inheritedNeedles, inheritedRuns and inheritedManifests are the values, runs and
	// tool-files.json manifests of sessions that ended in a home this one still runs in: their
	// mask runs with this one's, and their manifests stay on disk until this one finishes
	// masking (liveRun.inheritMask).
	inheritedNeedles   [][]byte
	inheritedRuns      []string
	inheritedManifests []string
	// toolFilesDone is set once maskLaunchToolFiles finishes for this run (either masked or
	// handed off), so deferred retired-home moves know this run no longer reads its tool files.
	toolFilesDone bool
	// secretHold is the bindings this launch keeps for a grant on its launcher, and the
	// question that says whether each is still granted (session_secret_grants.go).
	secretHold secretHold
	// folderHold is the registered folder this launch works in and the question that says
	// whether its person still may, and folderUnreadSince when that question stopped being
	// answered, under mu (session_folder_hold.go).
	folderHold        folderHold
	folderUnreadSince time.Time
	cancel            context.CancelFunc // cancels the per-run background context
	context           context.Context
	// checkpoints is the checkpoint work beside the run's lock (run_checkpoints.go).
	checkpoints checkpointWork
	companion   LaunchSpec // paths and runner posture only; no agent credentials

	// redactsEveryEarlierValue: the redactor holds every vault secret, repository read
	// token and package registry token the session's transcript can hold. It holds the
	// values this launch was given, so it is true for the run's first launch; after a
	// resume, a launch before it may have printed one the redactor does not hold (a
	// secret rotated or removed since, the read token minted for that launch). Set
	// once, before the handle is published, and false unless a launch sets it. The
	// activity reads and the bridge's replay rule (withholdsReplay) both ask it.
	redactsEveryEarlierValue bool

	// recordIO is the LaunchGate's verdict: record this run's bridged I/O as
	// governed ledger evidence. agentRef is the kill-switch agent dimension the active
	// stop sweep scopes on (empty ⇒ only the estate graduation can stop this run).
	recordIO bool
	agentRef string
	// stopDims is the run's subject for the scoped stops (person, groups, provider,
	// node), fixed at launch; the sweep asks the StopGate about it.
	stopDims StopDims

	// claim is the admission lease this run was launched under. The bridge
	// renews it while the process lives and binds the provider's session id to its
	// canonical session; the zero value means the launcher named no holder.
	claim    Lease
	launchID model.ID
	// profile is the home snapshot this process was launched under, nil for a
	// legacy run. The bridge binds the provider's session id under this profile's
	// scope; it never reads the profile from a frame.
	profile *ProviderHomeSnapshot
	// driver / session are the owned protocol driver of a NON-Claude launch and
	// its per-run conversation. Both nil on the historical frame-driven path, and
	// that nil is what keeps that path byte-identical.
	driver  ProviderDriver
	session DriverSession
	// acpEcho holds the person's accepted ACP prompts until the bridge writes them
	// into the output stream (acp_prompt_echo.go).
	acpEcho acpPromptEcho
	// imageEcho holds the messages with images until the tool's echo of each is
	// replaced by a compact frame (image_echo.go).
	imageEcho imageEcho
	// commands is the tool's command catalog for this process (tool_commands.go).
	commands toolCommandCache
	// toolHooks pairs the two hooks that ask about each tool call (claude_tool_hooks.go).
	toolHooks claudeToolHooks
	// credentialRefused is set while the engine interrupts a Claude turn whose
	// provider refused the credential, so the turn's further retries add nothing;
	// claudeTurnsEnded counts the turn results seen, so that interrupt is bound to
	// the turn it was raised for (runtime_credential_refused.go).
	credentialRefused bool
	claudeTurnsEnded  uint64
	// workCredentialID is the non-sensitive revocation handle of the exact-SID
	// kernel bearer injected at launch. The bearer itself never leaves LaunchSpec.
	workCredentialID                model.ID
	workCredentialNotAfter          time.Time
	communicationWorkspaceID        model.ID
	communicationCredentialID       model.ID
	communicationCredentialNotAfter time.Time
	runtimeCredentialsRenewing      bool
	runtimeHeartbeatRunning         bool
	credentialHeartbeatCancel       context.CancelFunc
	// leaseExpires is when the launch's lease lapses as last renewed (zero: claim.ExpiresAt),
	// and renewSoon asks the heartbeat loop to try again before its usual interval: a
	// renewal or authority check failed without settling anything (runtime_lease_renewal.go).
	leaseExpires time.Time
	renewSoon    bool

	// The reservation window: between `go m.bridge(lr)` and the transition that
	// reserves the row (`launched`/`resumed`) the bridge can already write, and its
	// write races that transition's CAS. The bridge keeps CONSUMING as always (ring,
	// recorder and backpressure untouched) and defers only the effects that touch
	// the ROW, applying them IN ORDER as soon as the reservation commits.
	//
	// aplicaMu serializes that flush (the launch goroutine) against direct
	// application (the bridge goroutine). Deferring gives onStdout a second caller,
	// and without this mutex `lastActivityWrite` would race.
	aplicaMu       sync.Mutex
	reservaAbierta bool
	diferidos      []func()

	mu            sync.Mutex
	stopRequested bool
	stopActor     string                 // audit actor of the first operator stop; empty for runtime stops
	stopActorKind string                 // what stopActor is, as the run's ledger names it
	revoked       SessionRevocationCause // set with stopRequested when the stop takes the session from its launcher
	// engineStopReplaced says that somebody asked for the stop after the engine had stopped the
	// run by itself (takeStop), so the row must not keep the engine's reason (holdStop).
	engineStopReplaced bool
	// lastIOAt and activityVersion are the idle policy's window and its change
	// witness (runtime_idle_policy.go).
	lastIOAt         time.Time
	activityVersion  uint64
	idleRecheckAt    time.Time // idle policy: no costly look before this
	idleWarned       string    // idle policy: the cause last logged for this run
	pendingApprovals []*runApprovalWait
	// approvalCut says the engine's stop closed a request this run waited on
	// (cutWaitingApprovals); droppedApprovals are the requests whose waiting call went away
	// unanswered (cutDroppedApprovals).
	approvalCut      bool
	droppedApprovals []droppedApproval
	// denials is this run's policy-denial budget (runtime_denial_budget.go); viewers counts the
	// open attach streams, the only "someone is watching" fact the runtime has. The idle policy
	// reads the same count: a run somebody holds open is not idle.
	denials            denialCount
	viewers            atomic.Int32
	previewRequests    atomic.Int32 // preview requests in flight: holds the idle policy off, is no viewer for the denial budget
	sessionCalls       []*runtimeSessionCall
	sessionCallsEnded  bool
	claudeTurnDone     chan struct{}
	turnSettledCh      chan struct{}
	claudePendingTurns int
	claudeTurnReplays  int  // inputs Claude replayed since its last result: one result can end several (a steer joins the running turn)
	claudeResultOwed   bool // a confirmed interrupt ended the running turn; the tool's own result for it ends nothing more (endClaudeTurns)
	claudeOwedTurnKey  string
	claudeOwedSince    time.Time
	driverInputStarted bool // this process generation attempted input; handshake/replay output is not input
	driverTurnEnded    bool // a driver's last turn ended and no input has started the next (waitingForInput)
	claudeOutputOpen   bool // Claude produced turn output since its last result (waitingForInput)
	turnInterrupted    bool // confirmed interrupt; late output cannot reopen work before accepted input
	inputsAccepted     uint64
	selfTurnRefused    bool // the last turn the tool began by itself was past a limit, and no input came since (turn_by_itself.go)
	resumedAtRest      bool // the engine's own resume, with or without a stored conversation: at rest until input (waitingForInput)
	restartResume      bool // the engine started it again after a restart (engineResumeFailedDetail)
	stopReason         string
	ioEvidenceFailure  string                 // safe, terminal reason; protected by mu, survives an operator stop
	queueSendErr       string                 // why the queue's first message last failed to go (run_queue.go); cleared when one goes
	accessStopCause    runtimeAccessStopCause // exact-generation lifecycle cause, never parsed from text

	// Consecutive owner-read failures belong to this supervised generation.
	// A successful read resets the grace and backoff; no durable state is added.
	ownerAccessFailureSince time.Time
	ownerAccessRetryAt      time.Time
	ownerAccessAttempts     int

	launchFailed bool
	// abandoned: another server leads, so this run ends here without a word to the store (abandon).
	abandoned bool
	// launchErr and failureDetail describe a start that ended before the tool ran
	// (runtime_launch_background.go): the typed error whose cleanup outcome the final
	// settlement keeps, and the refusal text that settlement records as the detail.
	launchErr         error
	failureDetail     string
	finalized         bool
	processReaped     bool // Wait confirmed collection; finalization alone does not
	finalizedCh       chan struct{}
	lastActivityWrite time.Time
	// idleCompactAfter is the profile's idle window: a Claude turn that arrives after the
	// run has had no input or output for longer is preceded by /compact (0 = never).
	idleCompactAfter  time.Duration
	sessionIDCaptured bool
	// conversationID is the provider conversation the correlated root response
	// nominated for this launch, and authState the readiness the provider itself
	// reported. Both are in-memory facts: the durable ones are the scoped alias and
	// the run row, written only after the reservation commits.
	conversationID string
	authState      string
	// agentSpan is the run's GenAI invoke_agent span, started when the launched
	// process is registered and ended at finalize; traceToken is the SHA-256 of
	// the session's inference bearer, the link the inference proxy resolves
	// (runtime_trace.go). Zero/nil when tracing is off.
	agentSpan  *obstrace.AgentSpan
	traceToken [32]byte
	// sessionIDConflictReported dedups the warning for a profiled run whose
	// announced id is already bound to another session: reported once.
	sessionIDConflictReported bool
	// deadline is the template's session-duration ceiling, nil when unbounded.
	// It is stopped by finalize/teardown so an early exit leaves no timer behind.
	deadline runTimer

	// usage credits the CUMULATIVE metering of each result frame as a delta
	// (runtime_usage.go). It lives on the live run because the provider's counters
	// restart with every incarnation: the durable sum is on the row.
	usage         usageAccount
	priorCredited modelUsage
	// inflight is what the turn in progress has used so far, from its assistant
	// messages. It is read, never stored: the turn's result replaces it.
	inflight inflightUsage
	// limitClear says the stored limit column is known to be empty, so a successful
	// turn costs no read; windowResetsAt is the latest reset among the account
	// windows the tool called used up in this turn (runtime_limit.go).
	limitClear     bool
	windowResetsAt time.Time
	// costSinkUnwiredReported dedups the "this session's cost reaches no ledger"
	// warning to once per run instead of once per turn.
	costSinkUnwiredReported bool
	// workspaceRef is the launch's operator-facing workspace reference, kept for
	// the spend ledger's workspace dimension. It is the launch INPUT, not the
	// authorization lineage, exactly like the column of the same name.
	workspaceRef string
	// workspaceDir is the resolved folder path the live process works in (registered or own),
	// used by EnforceLegalHolds to check folder overlaps and own-folder holds.
	workspaceDir string
	// launcherUserID is the launcher's user id string, used by EnforceLegalHolds to check
	// user-scoped holds on a session's own folder without a store round-trip per run.
	launcherUserID string
	// readOnly is a launch that cannot write its folder (the read-only preset: a person's
	// plan mode, or a folder mounted read-only or under a legal hold).
	readOnly bool
	// heldEnforced is true only when this live process was started with full legal-hold
	// enforcement on its primary folder (HeldFolders / read-only bind mount at every Landlock
	// ABI or container :ro). readOnlyFolders, gitDirs (LaunchSpec.gitDirs) and heldFolders track
	// attached read-only folders, the Git directories granted outside its folder
	// and which folders were bound read-only under a legal hold at launch so EnforceLegalHolds
	// stops the run if any attached folder becomes held later.
	heldEnforced    bool
	readOnlyFolders []string
	gitDirs         []string
	heldFolders     []string
	// legalHoldStopConfirmed records that stopForLegalHold saw the child finalized/reaped;
	// until finalizedCh closes, each sweep retries proc.Stop so a still_ending writer is never
	// abandoned.
	legalHoldStopConfirmed bool
}

// holdSubjects are the legal-hold subjects that cover the session's own folder (ownFolderHeld).
func (lr *liveRun) holdSubjects() [][2]string {
	return [][2]string{
		{holdSubjectSession, lr.runRef},
		{holdSubjectSession, lr.claim.SID},
		{holdSubjectAgent, lr.agentRef},
		{holdSubjectUser, lr.launcherUserID},
	}
}

// boundForHolds reports whether the run was started read-only for a legal hold on every folder it
// reaches: a hold placed since asks nothing more of it.
func (lr *liveRun) boundForHolds() bool {
	return lr.heldEnforced && allPathsCovered(slices.Concat(lr.readOnlyFolders, lr.gitDirs), lr.heldFolders)
}

// registerLiveRun asks the legal holds again for lr, which its start judged before its process
// existed, and puts it in the table of live runs in the same act of the disposition barrier. So
// a hold placed meanwhile refuses it here, or finds it in the table and stops it. A run bound
// read-only for every folder it reaches has nothing left to ask, and its caller puts it there.
func (m *Module) registerLiveRun(ctx context.Context, tenant model.TenantID, lr *liveRun, ws *resolvedWorkspace) error {
	if m.holdGate == nil || lr.boundForHolds() {
		return nil
	}
	return m.underLegalHolds(ctx, tenant, "run-register", func(ctx context.Context) error {
		if !lr.heldEnforced {
			held, folder := false, ws
			var err error
			if ws == nil {
				folder = &resolvedWorkspace{rootReal: lr.workspaceDir}
				held, err = m.ownFolderHeld(ctx, tenant, lr.holdSubjects())
			}
			if err == nil && !held {
				held, err = m.folderUnderHold(ctx, tenant, folder)
			}
			if err != nil {
				return err
			}
			if held {
				return &codedRunErr{&runErr{http.StatusLocked, "this session's folder is under a legal hold; start the session again to run read-only"}, "legal_hold"}
			}
		}
		for _, ro := range lr.readOnlyFolders {
			if pathCoveredBy(ro, lr.heldFolders) {
				continue
			}
			roHeld, err := m.PathUnderLegalHold(ctx, tenant, ro)
			if err != nil {
				return err
			}
			if roHeld {
				return &codedRunErr{&runErr{http.StatusLocked, "a read-only folder of this session is under a legal hold; start the session again"}, "legal_hold"}
			}
		}
		if err := m.refuseHeldGit(ctx, tenant, lr.gitDirs, lr.heldFolders, "start the session again to work with the repository read-only"); err != nil {
			return err
		}
		holdWindow("run-register", "destroy")
		m.rt.putLive(lr)
		return nil
	})
}

// endUnregistered ends lr, whose process exists, because registerLiveRun refused it with err,
// and answers the launch. The run goes the way of any other that ends: its output is read to
// the end and its row settled. A process that does not end keeps its row, its claim and its
// admission, as one that outlives its handshake does.
func (m *Module) endUnregistered(ctx context.Context, lr *liveRun, err error) error {
	lr.mu.Lock()
	lr.stopRequested = true
	lr.stopReason = legalHoldStopDetail
	lr.launchFailed = true
	lr.launchErr = err
	lr.failureDetail = launchFailedErr("legal hold", err).msg
	lr.mu.Unlock()
	m.rt.putLive(lr)
	go m.bridge(lr)
	stopped, teardownErr := m.teardownLiveWithContext(ctx, lr)
	if stopped {
		lr.startTicket.release()
		m.awaitFinalize(lr)
	}
	return errors.Join(launchRefusal("legal hold", err), teardownErr)
}

func wsReadOnlyFolders(ws *resolvedWorkspace) []string {
	if ws == nil {
		return nil
	}
	return slices.Clone(ws.readOnlyFolders)
}

func liveKey(tenant model.TenantID, runRef string) string {
	return tenant.String() + "|" + runRef
}

// process is the run's process, or nil when the run was registered without one.
func (lr *liveRun) process() Process {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return lr.proc
}

// stopProcess asks the run's process to stop. A run without one has nothing to stop, which
// is no error: a stop goes on to the run's credentials and its row.
func (lr *liveRun) stopProcess(ctx context.Context) error {
	proc := lr.process()
	if proc == nil {
		return nil
	}
	return proc.Stop(ctx)
}

// collectionConfirmed distinguishes a retained attach tail from unresolved child custody.
func (lr *liveRun) collectionConfirmed() bool {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return lr.finalized && lr.processReaped
}

// refuseUncollectedProcess is called under the per-run operation lock, before
// a terminal control can discard the child handle, its workspace or its row.
func (m *Module) refuseUncollectedProcess(tenant model.TenantID, runRef, state, action string) error {
	if lr, ok := m.rt.getLive(tenant, runRef); ok && !lr.collectionConfirmed() {
		return conflictErr("session is marked " + state +
			" but its supervised process has not finished; " + action + " cannot confirm termination")
	}
	return nil
}

func (rt *runtimeState) getLive(tenant model.TenantID, runRef string) (*liveRun, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	lr, ok := rt.live[liveKey(tenant, runRef)]
	return lr, ok
}

func (rt *runtimeState) putLive(lr *liveRun) {
	key := liveKey(lr.tenant, lr.runRef)
	for {
		prior, _ := rt.getLive(lr.tenant, lr.runRef)
		if prior != nil {
			prior.authorityMu.Lock()
		}
		rt.mu.Lock()
		if rt.live[key] != prior {
			rt.mu.Unlock()
			if prior != nil {
				prior.authorityMu.Unlock()
			}
			continue
		}
		rt.live[key] = lr
		rt.mu.Unlock()
		if prior != nil {
			prior.authorityMu.Unlock()
		}
		rt.leads.launched(key)
		return
	}
}

func (rt *runtimeState) dropLive(tenant model.TenantID, runRef string) {
	for {
		lr, ok := rt.getLive(tenant, runRef)
		if !ok || rt.dropLiveIf(lr) {
			return
		}
	}
}

func (rt *runtimeState) dropLiveIf(lr *liveRun) bool {
	lr.authorityMu.Lock()
	defer lr.authorityMu.Unlock()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	key := liveKey(lr.tenant, lr.runRef)
	if rt.live[key] != lr {
		return false
	}
	delete(rt.live, key)
	if lr.proc != nil {
		rt.dropRunOrigin(lr.tenant, lr.runRef, lr.proc.PID())
	}
	return true
}

// runErr is a runtime error carrying the HTTP status the API should return, so a
// handler maps lifecycle failures (denied, conflict, not-found) to the right code
// without re-deriving them.
type runErr struct {
	status int
	msg    string
}

func (e *runErr) Error() string { return e.msg }

// requestNotOffered is a launch refused because the request named a value the tool
// does not offer: nothing failed, so the run ends stopped, not failed.
type requestNotOffered struct{ *runErr }

func (e *requestNotOffered) Unwrap() error { return e.runErr }

// endHandshake marks a launch or resume whose handshake failed for teardown. A refused
// request (requestNotOffered) is a stop with the refusal as its reason; anything else
// failed, with failedReason. It writes the one log line of that refusal, with the session,
// the code and the handshake's own error, and returns the answer for the person
// (handshakeRefusal).
func (m *Module) endHandshake(lr *liveRun, herr error, failedReason string) error {
	var stored []string
	if strings.HasPrefix(failedReason, "driver_resume_") || lr.hasStoredConversation {
		// A resume or imported start hands the tool the stored conversation: its refusal may quote it.
		stored = m.storedPersonWords(lr)
	}
	m.warnf("sessions: the tool refused the session's start",
		"run_ref", lr.runRef, "code", failedReason, "tool", toolDisplayName(lr.driverKey()), "cause", lr.redactedCause(herr, stored...))
	lr.mu.Lock()
	defer lr.mu.Unlock()
	lr.stopRequested, lr.stopReason = true, failedReason
	var notOffered *requestNotOffered
	if errors.As(herr, &notOffered) {
		lr.stopReason = herr.Error()
		return herr
	}
	lr.launchFailed = true
	return handshakeRefusal(lr.driverKey(), herr)
}

// HTTPStatusCode lets composed interfaces preserve a sessions refusal's status.
func (e *runErr) HTTPStatusCode() int { return e.status }

func badRequest(msg string) *runErr   { return &runErr{http.StatusBadRequest, msg} }
func notFoundErr() *runErr            { return &runErr{http.StatusNotFound, "session not found"} }
func conflictErr(msg string) *runErr  { return &runErr{http.StatusConflict, msg} }
func forbiddenErr(msg string) *runErr { return &runErr{http.StatusForbidden, msg} }

// ClientStatus and ClientMessage say what the caller of a route that renders a department's
// instructions may be told (modules/governance clientError): the refusal as it is worded here.
func (e *runErr) ClientStatus() int     { return e.status }
func (e *runErr) ClientMessage() string { return e.msg }

// permModeBypass is the "full" preset: every tool, no prompts.
const permModeBypass = "bypassPermissions"

// permModeAuto is Claude Code's own automatic mode: its classifier, not a person,
// approves each call.
const permModeAuto = "auto"

// needsRunAdministration says a mode lets the tool act without a person approving
// each call ("full" and "auto"), so only a run administrator may choose it.
func needsRunAdministration(mode string) bool {
	switch strings.TrimSpace(mode) {
	case permModeBypass, permModeAuto:
		return true
	}
	return false
}

// refuseUnrestrictedFor answers a launch or a resume in the "full" or "auto" preset
// by a caller who is not a run administrator.
func refuseUnrestrictedFor(mode string, mayRunUnrestricted bool) error {
	if needsRunAdministration(mode) && !mayRunUnrestricted {
		name := "full"
		if strings.TrimSpace(mode) == permModeAuto {
			name = "auto"
		}
		return forbiddenErr("only an administrator can run a session with " + name + " permissions; you can choose supervised, read only, auto-accept edits, or edits and commands")
	}
	return nil
}

// CreateRunParams is the validated input to a launch (built from the API body).
type CreateRunParams struct {
	profileOwner string // owner observed by the launch access check; rechecked under the account lock
	// admittedProfile is the profile row the launch's assignment admitted (resolveLaunchProfileInto):
	// the save re-reads it in its own transaction, which for a person confined to a department
	// answers exactly that row (api.WithAdmittedRow).
	admittedProfile      model.ID
	resolvedProgram      string
	resolvedIdentity     fs.FileInfo
	resolvedVersion      string // its --version line, for a tool whose releases differ (launchRelease)
	codexSandboxFallback bool
	queuedCredential     auth.QueuedCredential
	queuedIntent         *LaunchIntent
	schedule             *ScheduledLaunch
	ownerSchedule        *OwnerScheduledLaunch
	Name                 string
	RepositoryURL        string  `json:"repository_url,omitempty"`
	RepositoryRef        string  `json:"repository_ref,omitempty"`
	CostCapMicroUSD      int64   `json:"cost_cap_micro_usd,omitempty"`
	TimeoutSeconds       float64 `json:"timeout_seconds,omitempty"`
	runDeadline          time.Time
	costSpent            int64
	Transport            Transport
	PermissionMode       string
	Effort               string
	Model                string
	// Optional speed choices are omitted from old dispatch digests.
	FastMode     *bool  `json:"fast_mode,omitempty"`
	ServiceTier  string `json:"service_tier,omitempty"`
	WorkspaceRef string
	// RunOn names the enrolled remote node for this launch. Empty is the local engine.
	// The approval and dispatch digests include it; resume reads the stored value.
	RunOn string `json:"run_on,omitempty"`
	// WorkspaceDir is the HOST directory this launch's work lands in: the
	// canonical root of the registered workspace named above, or — when none is
	// named — the directory of its OWN this plane created for the run
	// (<session-workspace-root>/<run_ref>, runtime_workspace_dir.go). It is
	// recorded on the row so "where did this session run" is answerable without
	// reading the child's own frames.
	//
	// SERVER-SET ONLY — the request DTO has no such field — and deliberately OUT
	// of the launch digest (`json:"-"`): for an unworkspaced run it derives
	// from a reference minted AFTER the dispatch reservation, so it is not part of
	// the semantic request, and including it would change every digest already
	// dispatched.
	WorkspaceDir string `json:"-"`
	// WorkspaceDirOwned says whether THIS module created WorkspaceDir for THIS
	// run. It is what the release purge acts on, and it is carried explicitly
	// rather than inferred from the path because the path cannot tell the two
	// apart (runtime_schema.go, colRunWorkspaceDirOwned). Server-set and
	// `json:"-"` for the same reasons WorkspaceDir is.
	WorkspaceDirOwned bool `json:"-"`
	// Worktree is the person's opt-in to a git worktree of their own for this
	// session, on a new branch of the named workspace's repository. Today's default,
	// the governed workspace directory itself, applies when it is false, and
	// omitempty keeps every existing launch's dispatch digest unchanged.
	Worktree bool `json:"worktree,omitempty"`
	// NoSetup skips the folder's setup command for this start only.
	NoSetup bool `json:"no_setup,omitempty"`
	// WorktreeFrom is where that worktree starts: a commit id or a local branch of the
	// workspace's repository (runtime_worktree.go, resolveWorktreeStart). Empty starts it
	// at the workspace's HEAD, as before, and omitempty keeps every existing launch's
	// dispatch digest unchanged. Meaningful only with Worktree.
	WorktreeFrom string `json:"worktree_from,omitempty"`
	// FromCheckpoint starts that worktree with the files a turn of another session of the
	// caller's found: «Edit from here» on a session in its own worktree (run_checkpoints.go,
	// forkCheckpoint). Meaningful only with Worktree; omitempty keeps every other launch's
	// dispatch digest unchanged.
	FromCheckpoint *RunCheckpointRef `json:"from_checkpoint,omitempty"`
	// WorktreeBranch is the branch this module made for the run's worktree. It is
	// SERVER-SET only and, like WorkspaceDir, is not part of the semantic request
	// the digest pins (runtime_worktree.go).
	WorktreeBranch string `json:"-"`
	// SourceURL is the page of the GitHub issue or pull request this session starts
	// from (session_source_item.go). It implies Worktree, names the branch after the
	// item and stays on the session as a link; omitempty keeps every existing
	// launch's dispatch digest unchanged. worktreeBranchStem is derived from it.
	SourceURL          string `json:"source_url,omitempty"`
	worktreeBranchStem string
	// ToolSurface is the effective tool surface resolved for this launch, and
	// ToolSurfaceDeclared says whether the launch form must emit it
	// (provider_profile_policy.go). Server-set from the profile, never from the
	// wire, and `json:"-"` for the same reason WorkspaceDir is: it is re-resolved
	// on every launch and resume, so it is not part of the semantic request the
	// launch digest pins.
	//
	// A profiled launch whose profile declared NOTHING gets the tool's default
	// surface; one that declared an empty list gets none. Both set
	// ToolSurfaceDeclared so the Claude launch form emits --tools explicitly.
	ToolSurface         []string `json:"-"`
	ToolSurfaceDeclared bool     `json:"-"`
	Isolation           Isolation
	EnvAllow            []string // allowlisted host env var NAMES to forward to the child
	ResumeOf            string   // a run_ref to resume (optional; reserved for future use)
	Actor               string
	ActorKind           string
	// ImportConversationID resumes a native conversation after its managed home is validated.
	ImportConversationID string `json:"import_conversation_id,omitempty"`
	// AgentRef is the AUTHENTICATED agent identity driving this launch
	// (auth.Principal.AgentIdentity), and it is a SEPARATE fact from the audit
	// actor on purpose. An agent-OBO token authenticates as kind "token" with
	// actor "token:<cred-id>" — correct evidence, and exactly why the agent
	// dimension cannot be recovered from Actor/ActorKind. Without it a run launched
	// over HTTP by an agent would store agent_ref NULL: SessionActsForAgent could
	// not recognize the driver, and an agent-scoped EMERGENCY STOP would not match
	// the run, because the kill-switch decides scope on exactly this value
	// (sessionStopGate.Check -> st.Stopped(dims.AgentRef)).
	//
	// Server-set only: the request DTO has no agent_ref field, so a caller cannot
	// declare somebody else's agent (a confused deputy).
	AgentRef string
	// HandoffOf is the run_ref of the session a handoff started this one from
	// (session_handoff.go). Server-set only, never from the wire.
	HandoffOf string `json:"-"`
	// RecordRequested is the operator's per-launch opt-in to full I/O recording for a
	// non-CRITICAL session (CRITICAL/privileged sessions are recorded regardless — the
	// LaunchGate decides).
	RecordRequested bool

	// --- The template plane (templateapply.go). ---
	//
	// TemplateID is the workspace template whose terms GOVERN this launch. The server
	// resolves it and merges its terms into these params BEFORE validation and before the
	// governance gates, so everything downstream — the CRITICAL determination, the budget
	// dimensions, the argv — sees the RESTRICTED launch. The four fields below are the
	// merge's OUTPUT and are not accepted from the wire: a caller cannot post an
	// allowlist, only a template that carries one, so "restricted" always traces to a
	// stored, permissioned template rather than to whatever the request asked for.
	TemplateID string
	// ExpectedTemplateVersion is an optional server-side precondition for a run
	// whose earlier approval already named a template revision. It is never wire
	// input; resolution refuses a stale approval before applying any terms.
	ExpectedTemplateVersion int64         `json:"-"`
	AllowedTools            []string      // the child's allow rules; enforced with permission-mode dontAsk
	Instructions            string        // appended to the child's system prompt
	MaxDuration             time.Duration // the runtime stops the session at this age (0 = unbounded)
	// TemplateVersion is the RESOLVED template's store version at the moment of this
	// launch. It reaches the launch gate in the intent so a governed approval binds to the
	// terms that were approved, and it is persisted so an operator can tell which revision
	// a running child was started from after the template is edited.
	TemplateVersion int64
	// TemplateBuiltin records that the template was one of the engine's own built-ins,
	// resolved from the store (never accepted from the wire). The launch gate reads it:
	// a dontAsk launch confined by a built-in allowlist is not a privileged launch.
	// omitempty keeps every existing launch's dispatch digest unchanged.
	TemplateBuiltin bool `json:"template_builtin,omitempty"`

	// Server-resolved peer default, persisted only at creation. A resume keeps
	// the run's stored rule or explicit peer list rather than reapplying this.
	templatePeersRule string
	// Server-resolved from today's stored template; absent preserves compatibility.
	requireTruncateProtection bool
	requireReadOnlyFolders    bool

	// MayRunUnrestricted is set by the server from the AUTHENTICATED caller's run
	// administration permission, never from the wire. "full" (bypassPermissions) is
	// an administrator's own decision: it needs no approval and nobody else may make
	// it. An in-process launch leaves it false.
	MayRunUnrestricted bool `json:"-"`
	// asks, when set, answers MayRunUnrestricted and MayUseSecretEnv for the
	// effective terms (askCallerQuestions); the API sets it from the authenticated
	// caller, so the question is asked and recorded only where it decides.
	asks callerAsks
	// standardsRefs are the instruction templates the launch's department and group standards
	// came from (department_standards.go). A fresh launch fills them in; a resume and a queued
	// launch read them from the run and keep them.
	standardsRefs []string
	// egressGrants are the destinations approved for the run after its proxy refused
	// them (egress_grant.go), read from the run on resume; a fresh launch has none.
	egressGrants []string
	// permissionModeNamed records that the LAUNCH named its permission mode (the
	// person's preset), captured before a template or validateCreate can change it:
	// a profile's declared mode applies only to a launch that named none
	// (applySessionPolicy), and a template never widens a named one (templateapply.go).
	permissionModeNamed bool
	// resuming marks a relaunch: today's template and profile re-apply over the
	// stored mode, and full permissions are judged on that effective result.
	resuming bool
	// SecretEnv names the vault secrets the child receives as environment variables
	// (session_secret_values.go). Names only, and digested; omitempty keeps every
	// existing launch's dispatch digest unchanged. The values are opened for one launch into
	// secretEnvValues and are never persisted.
	SecretEnv []SecretEnvRef `json:"secret_env,omitempty"`
	// MayUseSecretEnv is set by the server from the AUTHENTICATED caller's tenant
	// administration, never from the wire. An in-process launch leaves it false.
	MayUseSecretEnv bool `json:"-"`
	secretEnvValues []EnvVar
	// grantedSecretEnv is the bindings this launch keeps for the grants on its launcher
	// (session_secret_grants.go): on the run row and in the ledger, never among SecretEnv.
	// The child's environment holds no value for them. secretDoors is the ones the session's
	// proxy serves, each with the stand-in its child holds (session_secret_door.go), and
	// endedSecretGrants the ones a resume found no longer granted.
	grantedSecretEnv  []SecretEnvRef
	secretDoors       *secretDoors
	endedSecretGrants []SecretEnvRef
	// GitRead names one approved repository binding the child gets a GitHub read
	// credential for (session_git_read.go). A name only; omitempty keeps every
	// existing launch's dispatch digest unchanged. The token is minted per launch
	// into gitReadToken and never persisted; gitReadDetail is the ledger's line.
	GitRead       string `json:"git_read,omitempty"`
	gitReadToken  string
	gitReadDetail string
	// Credentials names the managed credentials the Business broker gives the child a
	// way to use (session_credentials.go). Names only; omitempty keeps every existing
	// launch's dispatch digest unchanged. credentialWithhold holds the brokered values
	// for the output redactor for this launch only; credentialDetail is the ledger's line.
	Credentials        []string `json:"credentials,omitempty"`
	credentialWithhold []string
	credentialDetail   string
	// providerWithhold is the session token of a provider key the server holds, and that
	// key (Credential.withheld), for the output redactor of this launch only.
	providerWithhold []string
	// profilePrograms, profileRegistries and profileEgressHosts are the profile's
	// declared programs, package registries and egress hosts
	// (provider_profile_packages.go), re-read on every launch and resume.
	// registryTokens are the opened registry tokens, held for the output redactor
	// and never persisted; registryDetail and egressDetail are the ledger's lines.
	profilePrograms    []string
	profileRegistries  []SessionRegistry
	profileEgressHosts []string
	// profileAutoCompactWindow is the profile's declared Claude Code auto-compact window
	// (tokens, 0 = none), re-read on every launch and resume; it is not persisted.
	profileAutoCompactWindow int
	// profileBinaryPath and profileLaunchArgs are the profile's launch terms
	// (provider_profile_launch_terms.go), re-read on every launch and resume.
	profileBinaryPath string
	profileLaunchArgs []string
	// profileLaunchEnv are the profile's allowed extra environment variables
	// (provider_profile_launch_env.go), re-read on every launch and resume.
	profileLaunchEnv map[string]string
	// profileIdleCompactMinutes is the profile's idle window (0 = none), re-read on every
	// launch and resume and kept by the live run (idleCompactAfter).
	profileIdleCompactMinutes int
	registryTokens            []EnvVar
	registryDetail            string
	egressDetail              string

	// --- The provider-profile plane (provider_profile.go). ---
	//
	// ProviderProfileRef names the profile the launch runs under, and it is the ONLY
	// profile-shaped thing a caller may send. ProviderHome is the SERVER's resolution of
	// it — the non-secret home snapshot the run row persists before the spawn and the
	// child is started with — never accepted from the wire: the request DTO has no such
	// field and an in-process value is overwritten by the resolver. Both carry
	// `omitempty` on purpose: historical dispatches retain their exact stored digest
	// bytes, while a current launch digests the profile AND the effective snapshot, so
	// the same dispatch key with another home is a conflict rather than a replay.
	ProviderProfileRef string                `json:"ProviderProfileRef,omitempty"`
	ProviderHome       *ProviderHomeSnapshot `json:"ProviderHome,omitempty"`
	orchestrationGrant string

	// launchLease is the claim this launch holds, renewed while its start waits for its
	// turn; startTicket is the admission it got (start_admission.go).
	launchLease Lease
	startTicket *startTicket
	// startOwner is the session's launcher a resume starts for (colRunLauncherUserID): whose
	// turn and place the start takes in the queue (startPerson).
	startOwner string
	// ownFolderHeld says a legal hold covers the session's own folder (ownFolderHeld): the
	// session is launched read-only there, as in a registered folder under a hold.
	ownFolderHeld bool
}

// launchIntentFor builds the references-only launch intent the governance gates
// scope on, from the validated params and the RESOLVED workspace (nil ⇒ no
// workspace). runRef is the run being launched — on a create it is the reference
// minted BEFORE the gate is consulted, so an admission decorator can scope on it.
// The agent dimension is the actor
// only when it is an agent NHI; the workspace flags are derived from the resolved
// workspace so the (cmd-side) gate never re-reads the workspace table.
//
// lease is the claim ACQUIRED for this launch (zero value when none was acquired,
// e.g. a caller that named no actor — an admission gate refuses that, the bare
// runtime does not).
func launchIntentFor(ctx context.Context, action LaunchAction, runRef string, p CreateRunParams, ws *resolvedWorkspace, lease Lease) LaunchIntent {
	intent := LaunchIntent{
		Action: action, RunRef: runRef, Transport: p.Transport,
		PermissionMode: p.PermissionMode, Model: p.Model, RunOn: p.RunOn, WorkspaceRef: p.WorkspaceRef,
		Actor: p.Actor, ActorKind: p.ActorKind, UserGroupRefs: p.asks.userGroups, RecordRequested: p.RecordRequested,
		Holder: lease.Holder, Fence: lease.Fence, ClaimSID: lease.SID,
		TemplateRef: p.TemplateID, TemplateVersion: p.TemplateVersion, TemplateBuiltin: p.TemplateBuiltin,
		AllowedTools: append([]string(nil), p.AllowedTools...),
		ToolSurface:  append([]string(nil), p.ToolSurface...), ToolSurfaceDeclared: p.ToolSurfaceDeclared,
		SecretEnv:       append([]SecretEnvRef(nil), p.SecretEnv...),
		RegistrySecrets: registryTokenRefs(p.profileRegistries),
		GitRead:         p.GitRead,
		Credentials:     slices.Clone(p.Credentials),
		Schedule:        p.schedule,
		OwnerSchedule:   p.ownerSchedule,
	}
	intent.CostCapMicroUSD = p.CostCapMicroUSD
	if !p.runDeadline.IsZero() {
		intent.RunDeadlineAt = model.NewTimestamp(p.runDeadline).String()
	}
	if launcher, ok := api.RequestPrincipal(ctx); ok {
		intent.LauncherPrincipal = launcher
	} else if launcher, ok := engineResumeFrom(ctx); ok {
		intent.LauncherPrincipal = launcher
	}
	// The authenticated identity wins; the actor-derived form stays for
	// in-process callers that name an agent actor directly and never had a
	// separate AgentRef to give.
	if p.AgentRef != "" {
		intent.AgentRef = p.AgentRef
	} else if p.ActorKind == model.ActorAgent {
		intent.AgentRef = p.Actor
	}
	intent.ProviderRef = ledgerProviderRef("")
	if p.ProviderHome != nil {
		intent.ProviderRef = ledgerProviderRef(p.ProviderHome.Driver)
		intent.ProviderProfileRef = p.ProviderHome.ProfileID
		intent.ProviderEnvironmentRef = p.ProviderHome.EnvironmentRef
	}
	if ws != nil {
		intent.WorkspaceClassified = ws.dlpMode != dlpOff
		intent.WorkspaceReadWrite = ws.mountMode != mountRO // write_no_delete still writes
	}
	dir, mount := launchWorkspaceTarget(p, ws)
	intent.FolderPath = dir
	if p.RunOn == "" {
		if intent.HostFolderPath = dir; mount != nil {
			intent.HostFolderPath = mount.HostPath
		}
	}
	if startsElsewhere(ctx, p.WorkspaceRef) {
		intent.StartedOutside = p.WorkspaceRef
		if ws != nil && ws.rootReal != "" {
			intent.StartedOutside = ws.rootReal
		}
	}
	return intent
}

// admit is the launch's admission preamble: it resolves the run's canonical
// session and ACQUIRES the working claim for the launcher.
//
// It acquires rather than verifies, and the difference is the whole design. A
// launch carries no claim token, so a gate that demanded one would be a control
// nobody could satisfy — and a gate that
// looked the current fence up on the caller's behalf would be comparing a value
// with itself. What CAN be asserted here is exclusivity: Claim refuses with
// ErrClaimHeld when another holder's lease is still live, and that refusal is the
// control. The acquired lease is then stamped on the run row, which is what every
// later governed write compares against.
//
// A launcher that names no holder gets no claim and a zero Lease. The bare runtime
// stays permissive for it (the module's gates are additive by contract); a composed
// ClaimAdmission refuses it.
func (m *Module) admit(ctx context.Context, tenant model.TenantID, runRef, holder string) (Lease, error) {
	return m.admitInWorkspace(ctx, tenant, runRef, holder, "")
}

// admitInWorkspace is a work launch's first-sight form of admission. A normal
// HTTP launch has no authoritative core workspace unless its operator-owned
// orchestration profile declares one. A work launch gets its workspace only from
// the stored WorkItem and binds it to the canonical SID before Claim or either
// runtime credential is issued.
func (m *Module) admitInWorkspace(
	ctx context.Context,
	tenant model.TenantID,
	runRef, holder string,
	workspaceID model.ID,
) (Lease, error) {
	if holder == "" || m.Data == nil {
		return Lease{}, nil
	}
	// The session's identity is the engine's record that the session exists, minted with the
	// engine's authority: a person confined to a department may not write identities
	// (sessions.identity is read-only to a confined Scope), and this one is stamped with the
	// launch's workspace, their own department, and nothing they chose.
	sid, err := m.ResolveSession(api.DetachRequestContext(ctx), tenant, SessionBinding{
		Provider: ProviderOperated, ExternalID: runRef, Origin: OriginOperated,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		// An unreadable identity plane never means "go".
		return Lease{}, denyClosedErr("session identity unavailable", err)
	}
	lease, err := m.Claim(ctx, tenant, sid, holder, 0)
	if err != nil {
		return Lease{}, denyClosedErr("could not claim the session", err)
	}
	return lease, nil
}

// admitResume acquires a fresh claim generation for a new supervised process.
// A normal Claim deliberately renews a live claim held by the same actor without
// moving its fence. That is correct for heartbeats, but wrong for resume: if the
// previous finalizer could not release the claim and revoke its process bearer,
// renewing the same generation would make that stale bearer authoritative again.
//
// Release happens before Claim and before any governance hook or process effect.
// A store failure therefore denies the resume without extending old authority;
// a released/lapsed row is safely reacquired at the next monotonic fence. Another
// live holder still wins through Claim's ordinary ErrClaimHeld path.
func (m *Module) admitResume(
	ctx context.Context,
	tenant model.TenantID,
	runRef, holder string,
	previousFence int64,
) (Lease, error) {
	if holder == "" || m.Data == nil || previousFence <= 0 {
		return m.admit(ctx, tenant, runRef, holder)
	}
	// The session's identity is the engine's record that the session exists, resolved with the
	// engine's authority as a launch resolves it (admitInWorkspace): a person confined to a
	// department holds no session alias in their own Scope. The run was already read as theirs;
	// its claim below is still released and taken through the request's Scope.
	sid, err := m.ResolveSession(api.DetachRequestContext(ctx), tenant, SessionBinding{
		Provider: ProviderOperated, ExternalID: runRef, Origin: OriginOperated,
	})
	if err != nil {
		return Lease{}, denyClosedErr("session identity unavailable", err)
	}
	if err := m.Release(ctx, tenant, sid, holder, previousFence); err != nil &&
		!errors.Is(err, ErrLeaseLost) && !errors.Is(err, ErrNoClaim) {
		return Lease{}, denyClosedErr("could not rotate the session claim", err)
	}
	lease, err := m.Claim(ctx, tenant, sid, holder, 0)
	if err != nil {
		return Lease{}, denyClosedErr("could not claim the session", err)
	}
	if lease.Fence <= previousFence {
		// A missing/regressed identity record must never turn an old process
		// generation into a current one. Best-effort release closes the newly
		// observed claim while expiry remains the durable fallback.
		_ = m.Release(context.WithoutCancel(ctx), tenant, sid, holder, lease.Fence)
		return Lease{}, denyClosedErr("session claim generation did not advance", ErrLeaseLost)
	}
	return lease, nil
}

// envSessionRuntimeTokenFileName is the composition root's token-file variable as
// it appears in an operator's environment. The module never reads the environment —
// it names the variable so a refusal is actionable, which is the same reason the
// unwired message below already spells both variables out.
const envSessionRuntimeTokenFileName = "OLIVARES_SESSION_RUNTIME_TOKEN_FILE"

// ErrCredentialUnavailable is the classification a composition-root credential
// adapter returns when a CONFIGURED source could not be read — the operator chose a
// source and the deployment cannot produce it.
//
// It is deliberately NOT errNoCredential: "you wired nothing" and "what you wired is
// unreadable" have different remedies, and an operator who receives the first for the
// second goes looking for a configuration they already wrote. It is equally not the
// fallthrough: an unreachable mint backend is still not a decision about this
// launcher, so only a source that reported its own deny-closed cause is
// classified here.
//
// The adapter wraps its cause behind this sentinel, so error IDENTITY survives for
// internal inspection while the public answer below stays a fixed sentence.
var ErrCredentialUnavailable = errors.New(
	"sessions: the configured inference credential source could not be read; launch denied")

// credentialUnavailableMsg is the FIXED public text for that refusal. It is a
// constant on purpose: the cause's Error() carries the executor's own wording, and a
// credential path is exactly the kind of value that must not be concatenated into a
// response body. What the client gets is the variable NAME and the remedy; the cause
// stays on the internal error.
const credentialUnavailableMsg = "the configured inference credential source could not be read; " +
	"stream-json launches are deny-closed (the file named by " + envSessionRuntimeTokenFileName +
	" must exist, be readable by the Olivares process and be non-empty). " +
	"remote-control launches do not need it"

// denyClosedErr refuses an operation while PRESERVING what kind of failure it was.
//
// Both outcomes refuse, and deny-closed is not in question here or anywhere else in
// this preamble. What differs is what the caller is TOLD. A business verdict —
// somebody else holds the claim, the lease moved, the fence is exhausted — is a
// decision, and a 403 or 409 correctly says "do not retry this". A store that is
// unavailable, or a node that is no longer the leader, is a transient condition with
// its own contract status; flattening it into a 403 would tell the caller that a
// failover was a policy decision, and would copy the backend's own message into the
// response body.
//
// So a business verdict is given a status here and none of the cause's text, and
// everything else travels WITH its cause to the store mapper, which is where that
// taxonomy is defined (core/api/errors.go, mirrored by writeStoreError).
func denyClosedErr(what string, err error) error {
	switch {
	case errors.Is(err, ErrClaimHeld):
		return &runErr{http.StatusConflict, "session is claimed by another holder with a live lease"}
	case errors.Is(err, ErrLeaseLost), errors.Is(err, ErrNoClaim),
		errors.Is(err, ErrNoHolder), errors.Is(err, ErrFenceExhausted):
		return forbiddenErr(what + " (deny-closed): the session's admission plane refused")
	case errors.Is(err, errNoCredential):
		// NOT the same thing as a mint backend that is merely unreachable, which is
		// what the fallthrough below deliberately protects: this is the CONFIGURED
		// state of having no credential source wired at all, which the operator
		// chose (or has not chosen yet). It is a decision, and it has a remedy: the
		// boot already says stream-json launches are deny-closed, and "I refuse, and
		// here is why" is not "I broke".
		//
		// 503 is the status the sibling issuers in this module answer for an unwired
		// dependency (runtime.go "work-session credential issuer is not available",
		// runtime_communication_credential.go "communication credential issuer is
		// not available" and "session identity is not available"). The first-hour
		// remedies come first (an account is the tool's own login or an API key from
		// Providers); the gateway variables are for a deployment that brings its own
		// inference credential.
		return &runErr{
			http.StatusServiceUnavailable,
			"this session has no credential: sign the tool in with its own login (AI tools), " +
				"or start it with an API key saved in Providers. A deployment with its own inference " +
				"gateway sets OLIVARES_SESSION_RUNTIME_WIF or OLIVARES_SESSION_RUNTIME_TOKEN_FILE " +
				"(inference credential source is not wired; stream-json launches are deny-closed)",
		}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		// Work that was canceled or ran out of time is not a verdict about any
		// dependency, and it must not borrow one on its way out — including the
		// credential classification below, which a canceled read can carry with it.
		// Falling through leaves the established cancellation taxonomy in charge.
	case errors.Is(err, ErrCredentialUnavailable):
		// The CONFIGURED-but-unreadable source. Same 503 the unwired case answers,
		// because both are an unavailable dependency, and a different sentence,
		// because they have different remedies. The cause is dropped here and only
		// here: it is preserved on the error the adapter returned.
		return &runErr{http.StatusServiceUnavailable, credentialUnavailableMsg}
	}
	var re *runErr
	if errors.As(err, &re) {
		return err // a lower layer already decided the status this deserves
	}
	return fmt.Errorf("sessions: %s (deny-closed): %w", what, err)
}

// createRun validates, runs the pre-flight gates, mints a credential, launches the
// process, persists the lifecycle, and starts the I/O bridge. It returns the run
// DTO once the process is running (or a typed error mapped to an HTTP status).
func (m *Module) createRun(ctx context.Context, tenant model.TenantID, p CreateRunParams) (runDTO, error) {
	return m.createRunInternal(ctx, tenant, p, nil)
}

// createRunInternal is shared by the ordinary HTTP launch and the work module's
// private RuntimeControl. A non-nil work call adds a durable dispatch reservation and
// lease bind before Runner.Launch; it never turns WorkLaunchSpec into an HTTP
// request or lets orchestration call a handler.
func (m *Module) createRunInternal(
	ctx context.Context,
	tenant model.TenantID,
	p CreateRunParams,
	work *workLaunchCall,
) (runDTO, error) {
	if err := m.rt.leads.pass(ctx); err != nil {
		return runDTO{}, err
	}
	// A start from an item works in a worktree named after it. Settled first, so
	// every gate below judges the launch it will be.
	if p.SourceURL != "" {
		ref, err := parseSourceItemURL(p.SourceURL)
		if err != nil {
			return runDTO{}, err
		}
		if p.RepositoryURL != "" {
			return runDTO{}, badRequest("source_url cannot be combined with repository_url")
		}
		p.SourceURL, p.Worktree, p.worktreeBranchStem = ref.URL(), true, ref.branchStem()
	}
	placementPrincipal, _ := api.RequestPrincipal(ctx)
	if work != nil {
		placementPrincipal = auth.Principal{AgentIdentity: work.spec.askedAgent}
	}
	node, err := m.checkRunPlacement(ctx, tenant, p.RunOn, placementPrincipal)
	if err != nil {
		return runDTO{}, err
	}
	p.RunOn = node
	if err := m.refuseRemoteInputs(p); err != nil {
		return runDTO{}, err
	}
	// Apply requested model/effort overrides when a cross-driver switch creates a handoff run.
	if p.HandoffOf != "" {
		if ov, ok := switchOverridesFrom(ctx); ok {
			if ov.model != "" {
				p.Model = ov.model
			}
			if ov.effort != "" {
				p.Effort = ov.effort
			}
		}
	}
	// The person's preset is what the launch NAMED, read before the template below can
	// change it: read after, a template's wider mode would count as the person's choice.
	p.permissionModeNamed = strings.TrimSpace(p.PermissionMode) != ""
	tpl, tplConflicts, err := m.prepareLaunchTerms(ctx, tenant, &p, sessionPolicy{})
	if err != nil {
		return runDTO{}, err
	}
	// The grants on the launcher: a binding is kept for each, and nothing is handed over.
	if err := p.bindGrantedSecrets(ctx); err != nil {
		return runDTO{}, err
	}
	// A session an agent starts holds no more than the session that starts it, on the settled
	// terms: before anything is asked of a person, opened or kept.
	if err := refuseBeyondAgentStart(ctx, &p); err != nil {
		return runDTO{}, err
	}
	p.askCallerQuestions()
	if p.ImportConversationID != "" {
		release, err := m.rt.lockRunContext(ctx, "import:"+tenant.String()+":"+p.ProviderProfileRef+":"+p.ImportConversationID)
		if err != nil {
			return runDTO{}, err
		}
		defer release()
		if err := m.validateConversationImport(ctx, tenant, p); err != nil {
			return runDTO{}, err
		}
	}
	// Judged on the EFFECTIVE mode, after the template and the profile's policy.
	if err := refuseUnrestrictedFor(p.PermissionMode, p.MayRunUnrestricted); err != nil {
		return runDTO{}, err
	}
	// Vault secrets: who may give them is asked first, and they are opened before
	// anything durable, so a missing secret refuses the launch by name and leaves no row.
	// The reference is minted here, before the secrets are asked for and opened, so the
	// record names the session each use was for; nothing durable exists yet.
	runRef := string(model.NewID())
	if err := m.refuseSecretEnv(ctx, tenant, &p, runRef); err != nil {
		return runDTO{}, err
	}
	if err := refuseEnvAllowFor(&p); err != nil {
		return runDTO{}, err
	}
	if p.secretEnvValues, err = m.resolveSecretEnv(ctx, tenant, p.SecretEnv, launchSecretUse(&p, runRef)); err != nil {
		return runDTO{}, err
	}
	if err := m.refuseGitReadFor(p); err != nil {
		return runDTO{}, err
	}
	if err := m.refuseCredentialsFor(p); err != nil {
		return runDTO{}, err
	}
	var orchestrationGrant *SessionWorkGrant
	if p.ProviderHome != nil {
		orchestrationGrant, err = decodeProfileWorkGrant(p.orchestrationGrant)
		if err != nil {
			return runDTO{}, err
		}
		if orchestrationGrant != nil && p.AgentRef == "" {
			return runDTO{}, forbiddenErr("orchestration requires an authenticated agent")
		}
	}
	if work != nil {
		reservation, existing, replayed, err := m.prepareWorkLaunch(
			ctx, tenant, work.spec, &p,
		)
		if err != nil {
			return runDTO{}, err
		}
		work.reservation, work.replayed = reservation, replayed
		if replayed {
			return m.toRunDTO(existing), nil
		}
	}
	// What the launch hands its session is known: a value of its own stays in that session
	// (shared_profile_home_session.go). After the work replay, whose digest is of the launch
	// as it was asked, and before anything durable names the session's home.
	homePlace, err := m.settleSessionHome(ctx, tenant, runRef, &p)
	if err != nil {
		return runDTO{}, err
	}
	defer homePlace.releaseUnkept()
	// A name a session holds is refused before anything is claimed, approved or
	// made; persistNewRun repeats the check under the run-name lock, where a
	// racing launch is caught. A launch an agent workflow makes for a work item is
	// exempt: its name is the workflow's label for a step, which repeats across
	// runs and retries, and no person picks a session by it.
	if work == nil {
		if err := m.refuseHeldRunName(ctx, tenant, p.nameOwner(), p.Name); err != nil {
			return runDTO{}, err
		}
	}
	if err := m.resolveProviderDefaultModel(ctx, tenant, &p); err != nil {
		return runDTO{}, err
	}
	if err := p.asks.refuseModel(p.Model); err != nil {
		return runDTO{}, err
	}
	// Formalize workspace_ref → governed host path/mount BEFORE the gates so the
	// CRITICAL determination can read the workspace's classification/mount
	// posture. A non-empty ref that is not a registered workspace fails deny-closed.
	// The caller's rights on the folder come first: a refusal must not say whether its
	// root is available on this node.
	if err := p.asks.refuseWorkspace(p.WorkspaceRef, launchPreset(p)); err != nil {
		return runDTO{}, err
	}
	// The kill-switch is checked FIRST and on its own, before the admission preamble
	// writes anything: a stopped estate writes NOTHING, not even the ledger entry of a
	// refused folder (auditRootMoved). Stop therefore outranks the admission plane as
	// well as the launch gate.
	agentRef := p.AgentRef
	if agentRef == "" && p.ActorKind == model.ActorAgent {
		agentRef = p.Actor
	}
	if err := m.preflightStop(ctx, tenant, stopDimsOf("", agentRef, p.queuedCredential.UserID, p.asks.userGroups, p.RunOn, p.ProviderHome)); err != nil {
		return runDTO{}, err
	}
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, p.WorkspaceRef)
	if err != nil {
		return runDTO{}, err
	}
	defer ws.close()
	if err := p.checkTemplateWorkspace(ws); err != nil {
		return runDTO{}, err
	}
	if ws == nil {
		// The session's own folder is covered by a hold on the organization, on the person
		// it acts for or on its agent, as a registered folder is (a new session has no hold
		// of its own yet).
		subjects := [][2]string{{holdSubjectSession, runRef}, {holdSubjectAgent, agentRef}}
		if launcher := p.queuedCredential.UserID; !launcher.IsZero() {
			subjects = append(subjects, [2]string{holdSubjectUser, launcher.String()})
		}
		if p.ownFolderHeld, err = m.ownFolderHeld(ctx, tenant, subjects); err != nil {
			return runDTO{}, err
		}
	}
	// The folder's effective access is the session's, from here on: the launch intent, the
	// hook credential's scope and the stored session all say read-only (prepareChild says it
	// to the tool).
	if heldOrReadOnly(ws, p.ownFolderHeld) {
		p.PermissionMode = "plan"
	}
	if err := m.refuseHeldRemote(ctx, tenant, p.RunOn, p.ownFolderHeld || (ws != nil && ws.underHold) || len(ws.heldGitDirs()) > 0); err != nil {
		return runDTO{}, err
	}
	// The organization's source bindings on the model and the provider, for the person the
	// session acts for, in its folder: before anything is claimed or written.
	if err := m.refuseLaunchSources(ctx, tenant, &p, ws, nil); err != nil {
		return runDTO{}, err
	}
	if ws != nil {
		// A named workspace is the effective directory, and it is the OPERATOR's
		// directory: this plane records it and never creates or removes it.
		p.WorkspaceDir = ws.rootReal
	}
	// The per-person cap comes before any claim, budget or approval is spent on a
	// launch that will be refused anyway.
	if err := m.refuseOverSessionCap(ctx, tenant, p.queuedCredential.UserID); err != nil {
		return runDTO{}, err
	}
	// The work and communication credentials are one indivisible posture. Refuse incomplete
	// composition before admission acquires a Claim or the launch gate can open
	// approvals/provision any authority of its own.
	if err := m.ensureRuntimeCredentialWiring(); err != nil {
		return runDTO{}, err
	}
	if err := m.ensureRuntimeCredentialReadiness(ctx); err != nil {
		return runDTO{}, err
	}

	// The reference (minted before the secrets were opened) exists BEFORE the gate is
	// consulted, and the claim is acquired against it, so the gate is asked about a
	// launch that has an identity and a holder instead of about an empty string.
	// A start without the worktree it starts would do nothing, silently: refused before
	// anything is made.
	if p.WorktreeFrom != "" && !p.Worktree {
		return runDTO{}, worktreeRefusal("worktree_from starts a new worktree: ask for one with worktree")
	}
	// A run that named NO registered workspace gets a directory of its OWN here —
	// created BEFORE the claim, the gates, any credential and the row, so a node
	// that cannot make one refuses the launch with nothing durable behind it.
	// Without it the child would run in the engine's own working directory
	// (runtime_workspace_dir.go).
	//
	// `rowCommitted` + the defer are what keep a refused launch from leaving an
	// empty directory behind: os.Remove only succeeds on an empty one, so a child
	// that wrote something keeps its bytes.
	rowCommitted := false
	var fork forkSource
	if p.FromCheckpoint != nil {
		if !p.Worktree {
			return runDTO{}, worktreeRefusal("from_checkpoint starts a new worktree: ask for one with worktree")
		}
		if fork, err = m.forkCheckpoint(ctx, tenant, p); err != nil {
			return runDTO{}, err
		}
	}
	if p.Worktree {
		if err := workspaceSetupStartError(ws, p.NoSetup); err != nil {
			return runDTO{}, err
		}
		// The opt-in: a worktree and branch of the workspace's repository. Made at
		// the same point as the directory above, for the same reason, and removed
		// again (fresh, so nothing is lost) when the launch is refused before its row.
		dir, branch, werr := m.prepareRunWorktree(ctx, runRef, ws, p.Isolation, p.WorktreeFrom, p.worktreeBranchStem)
		if werr != nil {
			return runDTO{}, werr
		}
		p.WorkspaceDir, p.WorktreeBranch = dir, branch
		defer func() {
			if !rowCommitted {
				m.discardRunWorktree(ctx, ws, dir, branch)
			}
		}()
		if fork.dir != "" {
			if err := m.placeForkCheckpoint(ctx, tenant, fork, dir); err != nil {
				return runDTO{}, err
			}
		}
	} else if ws == nil {
		dir, derr := m.prepareRunWorkspaceDir(runRef)
		if derr != nil {
			return runDTO{}, derr
		}
		p.WorkspaceDir, p.WorkspaceDirOwned = dir, true
		defer func() {
			if !rowCommitted {
				if p.RepositoryURL != "" {
					_ = os.RemoveAll(dir)
				} else {
					discardEmptyRunWorkspaceDir(dir)
				}
			}
		}()
		if p.RepositoryURL != "" {
			fetchCtx := ctx
			cancel := func() {}
			if !p.runDeadline.IsZero() {
				fetchCtx, cancel = context.WithDeadline(ctx, p.runDeadline)
			}
			err := prepareRepositorySource(fetchCtx, dir, p.RepositoryURL, p.RepositoryRef)
			cancel()
			if err != nil {
				return runDTO{}, err
			}
		}
	}
	var identityWorkspace model.ID
	if orchestrationGrant != nil {
		identityWorkspace = orchestrationGrant.WorkspaceID
		if work != nil && work.reservation.workspaceID != identityWorkspace {
			return runDTO{}, forbiddenErr("orchestration grant does not cover the work workspace")
		}
	}
	claimHolder := p.Actor
	if work != nil {
		identityWorkspace = work.reservation.workspaceID
		claimHolder = work.reservation.claimHolder
	}
	// A person confined to a department starts the session in it: its identity, its claim
	// and its run belong to the department, the one place they work. A work item
	// or an orchestration grant names its own workspace, which already held to theirs.
	if identityWorkspace.IsZero() && work == nil {
		caller, ok := api.RequestPrincipal(ctx)
		if !ok {
			caller, ok = engineResumeFrom(ctx)
		}
		if ok {
			if department, confined := caller.ConfinedWorkspaceIn(tenant); confined {
				identityWorkspace = department
			}
		}
	}
	// Repo-resident agent configuration is untrusted input. It is read before the
	// claim, the budget and any approval are spent, in the directory the tool runs
	// in; only a Claude launch that may still carry the engine's hooks waits for
	// the gate's environment to be decided.
	projectConfig := m.checkProjectConfig(ctx, tenant, p, ws)
	if projectConfig.refusal != nil && !m.claudeHooksMayApply(p) {
		return runDTO{}, projectConfig.refusal
	}
	lease, err := m.admitInWorkspace(ctx, tenant, runRef, claimHolder, identityWorkspace)
	if err != nil {
		return runDTO{}, err
	}

	// Governance pre-flight (budget/HITL/PEP). Returns the PEP env to inject and
	// whether to record I/O.
	intent := launchIntentFor(ctx, LaunchActionCreate, runRef, p, ws, lease)
	launchDims := stopDimsOf(runRef, intent.AgentRef, p.queuedCredential.UserID, intent.UserGroupRefs, p.RunOn, p.ProviderHome)
	launchDims.RunRef = ""
	pr, err := m.preflight(ctx, tenant, intent, launchDims, launchDriverKey(p))
	if err != nil {
		var waiting *waitingApprovalError
		if errors.As(err, &waiting) && p.ownerSchedule != nil {
			// A schedule never stands in for a person's approval: a start that needs one
			// is refused, with its reason on the schedule, and nothing waits for it.
			m.releaseLaunchClaim(ctx, tenant, lease)
			return runDTO{}, forbiddenErr("this start needs an approval, which a scheduled start cannot wait for; start the session yourself")
		}
		if errors.As(err, &waiting) && work == nil {
			if m.rt.QueuedCredentialCapture != nil {
				var err error
				p.queuedCredential, err = m.rt.QueuedCredentialCapture(ctx, p.queuedCredential)
				if err != nil {
					m.releaseLaunchClaim(ctx, tenant, lease)
					return runDTO{}, denyClosedErr("request credential could not be retained for approval", err)
				}
			}
			ctx = withQueuedLaunchUser(ctx, p.queuedCredential.UserID)
			p.queuedIntent = &intent
			_, persistErr := m.persistWaitingRun(ctx, tenant, runRef, p, govFactsFor(intent, pr), lease)
			m.releaseLaunchClaim(ctx, tenant, lease)
			if persistErr != nil {
				return runDTO{}, persistErr
			}
			rowCommitted = true
			m.watchApproval(tenant, runRef, intent)
			return m.getRun(context.WithoutCancel(ctx), tenant, runRef)
		}
		// The launch was refused AFTER the preamble took the claim. Give it back: a
		// refused launch must not leave the session held by a launcher that never ran.
		// The canonical identity is deliberately kept — "somebody tried to launch this"
		// is a fact, and the identity plane is where facts about sessions live.
		m.releaseLaunchClaim(ctx, tenant, lease)
		return runDTO{}, err
	}
	// A Claude launch the check let through until the gate granted its environment
	// is decided here (projectConfigStartError); nothing is minted before it.
	if err := m.projectConfigStartError(ctx, tenant, p, ws, projectConfig, pr.injectEnv); err != nil {
		m.releaseLaunchClaim(ctx, tenant, lease)
		return runDTO{}, err
	}
	// Resolve the AUTHORIZED authentication source into the short-lived material
	// this launch runs under: the Claude inference credential on the historical
	// path (stream-json only; remote-control uses the operator's subscription
	// OAuth, which this engine does not mint), the driver's own
	// governed adapter under managed injection, or NOTHING at all when the profile
	// is authorized to use its own account home.
	cred, providerEnv, err := m.mintLaunchAuthority(ctx, tenant, runRef, p)
	if err != nil {
		m.releaseLaunchClaim(ctx, tenant, lease)
		return runDTO{}, err
	}
	p.providerWithhold = cred.withheld()
	// The secrets granted to the launcher: a stand-in for each one the session's proxy
	// serves, or the reason on its binding, before the row is written.
	if err := m.settleGrantedSecrets(ctx, tenant, runRef, &p, cred); err != nil {
		m.releaseLaunchClaim(ctx, tenant, lease)
		return runDTO{}, err
	}
	runtimeCreds, err := m.mintRuntimeCredentials(withOrchestrationLaunchProfile(ctx, p.ProviderHome, p.orchestrationGrant), tenant, runRef, intent.AgentRef, lease)
	if err != nil {
		m.releaseLaunchClaim(ctx, tenant, lease)
		return runDTO{}, err
	}
	runtimeCreds.launchID = model.NewID()
	p.queuedCredential = m.bindResumeCredential(ctx, runRef, p.queuedCredential)

	// Persist the PENDING row + the 'created' ledger event (one transaction), with the
	// admission stamp written under the claim's own authority: the claim row is re-read
	// and CAS-updated in this SAME transaction, so a takeover that commits in the
	// window takes this write down with it rather than letting it land unauthorized.
	var workReservation *workLaunchReservation
	if work != nil {
		workReservation = &work.reservation
	}
	runID, err := m.persistCreateWithWork(
		ctx, tenant, runRef, p, cred.ID, cred.Scheme, govFactsFor(intent, pr), lease,
		workReservation, runtimeCreds,
	)
	if err != nil {
		revokeErr := m.revokeRuntimeCredentialSet(ctx, runtimeCreds, false).err
		m.releaseLaunchClaim(ctx, tenant, lease)
		if work != nil && errors.Is(err, store.ErrConflict) {
			if existing, found, lookupErr := m.findWorkLaunchByDispatch(
				ctx, tenant, work.reservation.dispatchKey,
			); lookupErr != nil {
				return runDTO{}, errors.Join(lookupErr, revokeErr)
			} else if found {
				if replayErr := validateWorkLaunchReplay(existing, work.reservation); replayErr != nil {
					return runDTO{}, errors.Join(replayErr, revokeErr)
				}
				work.replayed = true
				return m.toRunDTO(existing), revokeErr
			}
		}
		return runDTO{}, errors.Join(err, revokeErr)
	}
	// The row exists: from here the session's own directory belongs to a run an
	// operator can see, and releasing that run is what removes it (cleanupRun).
	rowCommitted = true
	if work != nil {
		if err := m.bindWorkLaunch(
			ctx, tenant, p, work.reservation, runRef, lease,
		); err != nil {
			cleanupCtx := context.WithoutCancel(ctx)
			revokeErr := m.revokeRuntimeCredentialSet(cleanupCtx, runtimeCreds, true).err
			m.releaseLaunchClaim(cleanupCtx, tenant, lease)
			workLeaseErr := m.OwnerDied(
				cleanupCtx, tenant, lease.SID, runRef, "runtime_launch_bind_failed",
			)
			_, transitionErr := m.transition(cleanupCtx, tenant, runRef, transitionInput{
				event: "failed", toState: stateFailed,
				detail: "work launch bind failed", actor: p.Actor, actorKind: p.ActorKind,
				guard: guardRuntimeLaunch(runtimeCreds.launchID),
				mutate: func(rec model.Record) {
					rec[colExitCode] = int64(-1)
					rec[colRuntimeLaunchID] = nil
				},
			})
			return runDTO{}, errors.Join(err, revokeErr, workLeaseErr, transitionErr)
		}
	}

	// Launch under a PER-RUN background context (NOT the request ctx) so the process
	// outlives the create request; the lifecycle-persisting writes use a
	// non-cancellable context so a client disconnect cannot strand a launched
	// process with an un-finalized row.
	wctx := context.WithoutCancel(ctx)
	runCtx, cancel := context.WithCancel(context.Background())
	m.rt.toolMu.RLock()
	defer m.rt.toolMu.RUnlock()
	decision := childDecision{
		cred: cred, work: runtimeCreds.work, communication: runtimeCreds.communication,
		ws: ws, gateEnv: pr.injectEnv, providerEnv: providerEnv,
		setupRun: p.Worktree && !p.NoSetup,
		resumeID: p.ImportConversationID,
	}
	// A start with a setup command to run may have to hand that setup to the session when
	// the request has waited long enough: it prepares the child here and starts the setup
	// and the tool below, from the registered session (runtime_launch_background.go).
	var background *backgroundLaunch
	var spec LaunchSpec
	var proc Process
	var stage string
	// The tool's own files written from here on may hold what this launch hands the session
	// (tool_files_mask.go).
	launchStart := time.Now()
	// The live run takes the lease as the queue renewed it while the start waited (claim:
	// p.launchLease below), not as it was before the wait.
	p.launchLease = lease
	// A stop that canceled this start while it waited reads the run once it has ended here.
	defer m.rt.starts.ended(liveKey(tenant, runRef))
	launchCtx, entered, lerr := m.rt.leads.enter(ctx, liveKey(tenant, runRef))
	defer entered()
	switch {
	case lerr != nil:
		stage = leaderGateStage
	case decision.setupInBackground():
		background = newBackgroundLaunch(ctx, runCtx)
		spec, proc, stage, lerr = m.prepareChild(launchCtx, runCtx, tenant, runRef, &p, decision)
	default:
		spec, proc, stage, lerr = m.launchChild(launchCtx, runCtx, tenant, runRef, &p, decision)
	}
	if lerr != nil || (proc == nil && background == nil) {
		// Runner saw both raw bearers in LaunchSpec. Its error is therefore treated
		// as secret-bearing even if the built-in runner currently returns safe text.
		m.warnf("session launch failed", "run_ref", runRef, "reason", launchLogReason(stage, lerr))
		var compensationErr error
		if proc != nil {
			// A Runner may legally return a process together with an error. Register
			// that child before attempting Stop so a failed Stop cannot make it
			// unenumerable. The bridge owns/drains Output and will confirm a later exit.
			lr := &liveRun{
				tenant: tenant, runRef: runRef, runID: runID, transport: p.Transport,
				costCapMicroUSD: p.CostCapMicroUSD, costSpent: p.costSpent, runTimeout: false,
				proc: proc, program: spec.Program, programIdentity: p.resolvedIdentity, ring: newOutputRing(m.rt.ringFrames, m.rt.ringBytes),
				redact: p.outputRedactor(), secretHold: p.secretHold(), folderHold: p.folderHold(), redactsEveryEarlierValue: true,
				cancel: cancel, context: runCtx, companion: companionSpec(spec), finalizedCh: make(chan struct{}),
				toolFiles: m.launchToolFiles(tenant, runRef, p, spec, launchStart),
				homeHold:  homePlace.keep(),
				recordIO:  pr.recordIO, agentRef: intent.AgentRef, stopDims: launchDims, claim: lease, profile: p.ProviderHome,
				workspaceRef:                    p.WorkspaceRef,
				idleCompactAfter:                time.Duration(p.profileIdleCompactMinutes) * time.Minute,
				launchID:                        runtimeCreds.launchID,
				workCredentialID:                runtimeCreds.work.ID,
				workCredentialNotAfter:          runtimeCreds.work.NotAfter,
				communicationWorkspaceID:        runtimeCreds.communication.WorkspaceID,
				communicationCredentialID:       runtimeCreds.communication.ID,
				communicationCredentialNotAfter: runtimeCreds.communication.NotAfter,
				stopRequested:                   true, stopReason: "launch_error", launchFailed: true,
				launchErr: lerr, failureDetail: launchFailedErr(stage, lerr).msg,
			}
			lr.setupProcess = stage == worktreeSetupStage
			m.rt.putLive(lr)
			go m.bridge(lr)
			stopConfirmed, stopErr := m.teardownLiveWithContext(wctx, lr)
			compensationErr = stopErr
			if !stopConfirmed {
				// Keep Claim + pending generation intact. A later Stop/promotion retries
				// the same registered child; no successor can be admitted meanwhile.
				return runDTO{}, errors.Join(
					launchRefusal(stage, lerr),
					compensationErr,
				)
			}
			p.startTicket.release()
			m.awaitFinalize(lr)
			return runDTO{}, errors.Join(
				launchRefusal(stage, lerr),
				compensationErr,
			)
		}
		entered() // no process: what follows only asks the store
		cancel()
		compensationErr = m.revokeRuntimeCredentialSet(wctx, runtimeCreds, true).err
		// No process, so no bridge and no finalize to give the claim back: release it
		// here or the session stays held for the rest of its TTL by a launch that
		// never happened.
		m.releaseLaunchClaim(wctx, tenant, lease)
		var workLeaseErr error
		if work != nil && lease.SID != "" {
			workLeaseErr = m.OwnerDied(
				wctx, tenant, lease.SID, runRef, "runtime_launch_failed",
			)
		}
		event, toState, detail := launchEndOf(stage, lerr)
		_, transitionErr := m.transition(wctx, tenant, runRef, transitionInput{
			event: event, toState: toState,
			detail: detail, actor: p.Actor, actorKind: p.ActorKind,
			guard: guardRuntimeLaunch(runtimeCreds.launchID),
			mutate: func(rec model.Record) {
				rec[colExitCode] = int64(-1)
				rec[colRuntimeLaunchID] = nil
				markWorktreeSetupCleanupFailure(rec, lerr)
				markWorktreeSetupCleanupOutcome(rec, stage, proc)
			},
		})
		return runDTO{}, errors.Join(
			launchRefusal(stage, lerr),
			compensationErr, workLeaseErr, transitionErr,
		)
	}

	createLauncherUserID := ""
	if !p.queuedCredential.UserID.IsZero() {
		createLauncherUserID = p.queuedCredential.UserID.String()
	}
	lr := &liveRun{
		tenant: tenant, runRef: runRef, runID: runID, transport: p.Transport, startTicket: p.startTicket,
		costCapMicroUSD: p.CostCapMicroUSD, costSpent: p.costSpent, runTimeout: false,
		proc: proc, program: spec.Program, programIdentity: p.resolvedIdentity, ring: newOutputRing(m.rt.ringFrames, m.rt.ringBytes),
		redact: p.outputRedactor(), secretHold: p.secretHold(), folderHold: p.folderHold(), redactsEveryEarlierValue: true,
		cancel: cancel, context: runCtx, companion: companionSpec(spec), finalizedCh: make(chan struct{}),
		toolFiles: m.launchToolFiles(tenant, runRef, p, spec, launchStart),
		homeHold:  homePlace.keep(),
		toolHooks: claudeToolHooks{installed: spec.toolHooks},
		recordIO:  pr.recordIO, agentRef: intent.AgentRef, stopDims: launchDims, claim: p.launchLease, profile: p.ProviderHome,
		workspaceRef:                    p.WorkspaceRef,
		workspaceDir:                    resolvedPath(spec.Dir),
		launcherUserID:                  createLauncherUserID,
		readOnly:                        launchPreset(p) == PresetReadOnly,
		heldEnforced:                    (ws != nil && ws.underHold) || p.ownFolderHeld,
		readOnlyFolders:                 wsReadOnlyFolders(ws),
		gitDirs:                         spec.gitDirs,
		heldFolders:                     slices.Clone(spec.HeldFolders),
		personWords:                     launchPersonWords(p.Name, p.Instructions),
		hasStoredConversation:           p.ImportConversationID != "",
		idleCompactAfter:                time.Duration(p.profileIdleCompactMinutes) * time.Minute,
		launchID:                        runtimeCreds.launchID,
		workCredentialID:                runtimeCreds.work.ID,
		workCredentialNotAfter:          runtimeCreds.work.NotAfter,
		communicationWorkspaceID:        runtimeCreds.communication.WorkspaceID,
		communicationCredentialID:       runtimeCreds.communication.ID,
		communicationCredentialNotAfter: runtimeCreds.communication.NotAfter,
	}
	if background != nil {
		// The tool's process does not exist yet: the run is supervised through the
		// handle that becomes it, so stop, heartbeat and settlement need no second path.
		lr.proc = background.pp
	}
	m.startAgentSpan(lr, p, cred)
	if err := m.registerLiveRun(wctx, tenant, lr, ws); err != nil {
		if background != nil {
			background.abandon()
		}
		return runDTO{}, m.endUnregistered(wctx, lr, err)
	}
	m.rt.putLive(lr)
	m.askFolderAfterStart(lr)
	m.startRuntimeCredentialHeartbeat(lr)
	// The owned protocol session exists BEFORE the pump does, so no frame can
	// arrive with nobody to correlate it. A no-op on the Claude path.
	m.attachDriverSession(lr, p, spec, p.ImportConversationID)
	// The window opens BEFORE the bridge starts: opened after, frames arriving in
	// between would be applied directly and race the reservation's CAS, the race it
	// closes. It is ALWAYS flushed on the way out, committed or failed: left queued,
	// the effects would never apply and `last_activity_at` would freeze at launch,
	// so a live run would look idle.
	lr.abreVentanaDeReserva()
	go m.bridge(lr)
	m.warmCheckpoint(lr) // the session is live: its folder is read off the message path
	m.openShipWindow(lr) // a session that keeps no turns: its window opens (run_ship_remote.go)
	m.armPipelineDeadline(lr, p)

	// complete is the launch from the moment the tool's process exists: the handshake, the
	// launch transition and the answer. A start that waits runs it inline; a start that
	// owns its setup runs it once the setup is done (runLaunchInBackground).
	complete := func(proc Process) (runDTO, error) {
		// The owned handshake runs INSIDE the reservation window on purpose: the
		// provider's root response is allowed to arrive before the launch transition
		// commits, and the alias it nominates is queued rather than written — so a
		// launch that then loses its row binds nothing, and the retry converges.
		if herr := m.finishDriverLaunch(wctx, lr); herr != nil {
			herr = m.endHandshake(lr, herr, "driver_handshake_failed")
			stopped, teardownErr := m.teardownLiveWithContext(wctx, lr)
			if !stopped {
				// Keep the claim and the pending generation: an unstopped child is still
				// ours, and a later stop retries that exact process. It may still write in
				// its tool home, so its admission stays too, until its ceiling.
				return runDTO{}, errors.Join(herr, teardownErr)
			}
			lr.startTicket.release()
			m.awaitFinalize(lr)
			return runDTO{}, errors.Join(herr, teardownErr)
		}
		lr.startTicket.release()

		// Transition PENDING → RUNNING (+ pid, started_at, 'launched' event). The guard
		// permits 'launched' only FROM pending: if the process already exited and the
		// bridge finalized the row to a terminal state, this loses the race — return the
		// row's TRUE state rather than resurrecting a dead session to running.
		rec, err := m.transition(wctx, tenant, runRef, transitionInput{
			event: "launched", toState: stateRunning,
			detail: joinDetail(pr.contextPolicySummary, templateDetail(tpl, tplConflicts), m.confinementDetail(proc, runRef),
				secretEnvDetail(p.SecretEnv), grantedSecretDetail(p.grantedSecretEnv), endedSecretGrantDetail(p.endedSecretGrants), p.gitReadDetail, p.credentialDetail, p.registryDetail, p.egressDetail, codexSandboxDetail(p, spec)),
			actor: p.Actor, actorKind: p.ActorKind, guard: guardRuntimeLaunch(runtimeCreds.launchID),
			confinement: reportedConfinement(proc),
			mutate: func(rec model.Record) {
				rec[colStartedAt] = model.NewTimestamp(m.now()).String()
				rec[colLastActivityAt] = model.NewTimestamp(m.now()).String()
				rec[colRunSetupPending] = false
				if pid := proc.PID(); pid > 0 {
					rec[colPID] = int64(pid)
				}
				rec[colRunProcessIdentity] = m.recordedProcessIdentity(rec, proc.PID())
			},
		})
		if err != nil {
			stopped, teardownErr := m.teardownLiveWithContext(wctx, lr)
			if isRunConflict(err) {
				return m.racedFinalizeDTO(wctx, tenant, runRef, lr, stopped, err, teardownErr)
			}
			return runDTO{}, errors.Join(err, teardownErr)
		}
		completion := runtimeLaunchCompletion(tenant, runRef, runtimeCreds.launchID, rec)
		dto := m.toRunDTO(m.settleDriverLaunch(wctx, lr, rec))
		dto.Completion = completion
		m.publishLaunchReach(wctx, lr, spec, launchDriverKey(p), rec.String(colRunCoreSessionID), ws)
		m.observeRuntimeLaunch(wctx, completion)
		m.queueLaunched(lr)
		return dto, nil
	}
	if background == nil {
		defer lr.cierraVentanaYVuelca()
		return complete(proc)
	}
	background.lr, background.wctx, background.tenant, background.runRef = lr, wctx, tenant, runRef
	background.p, background.decision, background.spec, background.finish = p, decision, spec, complete
	return m.runLaunchInBackground(background)
}

// resumeRun relaunches a stopped run. agentIdentity is the AUTHENTICATED agent
// driving the resume (empty for a human): setRunGovFacts re-derives the
// governance posture on every resume with setOrNull, so without it a resume
// would ERASE an agent run's attribution — and with it, a genuinely human resume
// still clears an attribution that no longer describes the driver, which is the
// behavior runtime_governance_test.go already pins.
//
// This port (and the completion port that calls it) carries no authenticated
// principal whose current run administration could be asked, so it never runs a
// session full: a stored full mode is not authority. A full
// session is resumed through the API, by a caller with run administration now.
// It holds no authenticated tenant administration either, so a run that was given
// vault secrets is refused here; the API resume asks (resumeRunAsCaller).
//
// A stopped session kept its queue (run_queue.go) and no turn ends to send it, so the
// resume is the moment it goes, as after the API resume. The drain runs after the run's
// lock is released: the queue's lock is always taken before it.
func (m *Module) resumeRun(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, agentIdentity string) (runDTO, error) {
	dto, err := m.resumeRunInternal(ctx, tenant, runRef, actor, actorKind, agentIdentity, false, callerAsks{})
	if err == nil {
		m.drainRunQueue(ctx, tenant, runRef)
	}
	return dto, err
}

// resumeRunAsCaller is a person's resume through the API: full permissions after
// today's template need that caller's run administration, as at launch, and vault
// secrets need their tenant administration. Each is asked (asks) only if the
// resumed session's effective terms need it.
func (m *Module) resumeRunAsCaller(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, agentIdentity string, asks callerAsks) (runDTO, error) {
	return m.resumeRunInternal(ctx, tenant, runRef, actor, actorKind, agentIdentity, false, asks)
}

// resumeRunAs is resumeRun for a caller whose tenant administration the server
// established (mayUseSecretEnv) with its step-up, the questions a run with vault secrets adds.
func (m *Module) resumeRunAs(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, agentIdentity string, mayUseSecretEnv bool) (runDTO, error) {
	return m.resumeRunInternal(ctx, tenant, runRef, actor, actorKind, agentIdentity, false,
		callerAsks{secretEnv: func() bool { return mayUseSecretEnv }, secretStepUp: func() error { return nil }})
}

// resumeRunInternal relaunches a stopped, failed or approved-queued run. asks are
// the caller's questions (an in-process resume has none, so it is never full and
// never gives secrets; a queued launch replaces them with its restored launcher's).
func (m *Module) resumeRunInternal(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, agentIdentity string, queued bool, asks callerAsks) (runDTO, error) {
	// serialize with stop/cleanup/delete on this run; a caller that is gone does not wait for it
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	defer release()
	return m.resumeRunLocked(ctx, tenant, runRef, actor, actorKind, agentIdentity, queued, asks, "")
}

// storedRunBaseParams builds the shared CreateRunParams baseline from a persisted run row
// for both resumeRunLocked and switchRun preflight checks.
func (m *Module) storedRunBaseParams(
	rec model.Record,
	actor, actorKind, agentIdentity string,
	standardsRefs, egressGrants []string,
	asks callerAsks,
) (CreateRunParams, []SecretEnvRef, error) {
	storedSecretEnv, err := decodeSecretEnv(rec.String(colRunSecretEnv))
	if err != nil {
		return CreateRunParams{}, nil, err
	}
	creds, err := decodeCredentialNames(rec.String(colRunCredentials))
	if err != nil {
		m.warnUnreadableNames(rec.String(colRunRef), err)
		return CreateRunParams{}, nil, err
	}
	p := CreateRunParams{
		CostCapMicroUSD:     rec.Int(colRunCostCap),
		costSpent:           rec.Int(colRunCostMicroUSD),
		WorktreeBranch:      rec.String(colRunWorktreeBranch),
		Transport:           Transport(rec.String(colTransport)),
		PermissionMode:      rec.String(colPermissionMode),
		Effort:              rec.String(colEffort),
		Model:               rec.String(colRunModelRef),
		FastMode:            runFastMode(rec),
		ServiceTier:         rec.String(colRunServiceTier),
		WorkspaceRef:        rec.String(colWorkspaceRef),
		RunOn:               rec.String(colRunOn),
		Isolation:           Isolation(rec.String(colIsolation)),
		Name:                rec.String(colRunName),
		Actor:               actor,
		ActorKind:           actorKind,
		AgentRef:            agentIdentity,
		TemplateID:          rec.String(colTemplateID),
		standardsRefs:       standardsRefs,
		egressGrants:        egressGrants,
		permissionModeNamed: true,
		resuming:            true,
		asks:                asks,
		SecretEnv:           slices.Clone(storedSecretEnv),
		GitRead:             rec.String(colRunGitRead),
		Credentials:         creds,
	}
	if raw := rec.String(colRunDeadline); raw != "" {
		deadline, derr := time.Parse(time.RFC3339Nano, raw)
		if derr != nil {
			return CreateRunParams{}, nil, badRequest("the run deadline is unreadable")
		}
		p.runDeadline = deadline
	}
	return p, storedSecretEnv, nil
}

// resumeRunLocked holds the run operation lock through process replacement.
func (m *Module) resumeRunLocked(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, agentIdentity string, queued bool, asks callerAsks, mode string) (runDTO, error) {
	// A stop that comes while this resume is still in setup, before it joins the start queue,
	// cancels it here rather than waiting behind the run's lock for its turn (start_admission.go).
	defer m.rt.starts.reserve(liveKey(tenant, runRef))()
	// A read the resume makes for its own start before it joins the queue ends with that
	// reservation (startsOwnRead).
	ctx = context.WithValue(ctx, reservedStartKey{}, liveKey(tenant, runRef))
	if err := m.rt.leads.pass(ctx); err != nil {
		return runDTO{}, err
	}
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	if rec.Int(colRunCostCap) > 0 && rec.String(colReason) == "run cost cap reached" {
		return runDTO{}, conflictErr("run cost cap reached")
	}
	if rec.Int(colRunCostCap) > 0 && rec.String(colReason) == "run cost unavailable" {
		return runDTO{}, conflictErr("the prior run cost is unknown; start a new bounded run instead")
	}
	if err := m.refuseLegacyControlUnderWork(ctx, tenant, rec); err != nil {
		return runDTO{}, err
	}
	var queuedLauncher auth.Principal
	// The engine's own resume asks what its restored launcher may do now, as a queued launch does.
	engineLauncher, engineResume := engineResumeFrom(ctx)
	restartResume := engineResume
	if engineResume {
		// The pass lists the engine's runs before it resumes them one by one: a run a person
		// resumed or stopped since is theirs now, whatever the listing said.
		if attempt, scheduled := ctx.Value(limitResumeKey{}).(limitResumeAttempt); scheduled {
			restartResume = false
			if rec.String(colRunResumeAt) != attempt.at || rec.String(colRunArchivedAt) != "" {
				return runDTO{}, conflictErr("scheduled resume canceled")
			}
		} else if reask, _ := ctx.Value(updateReaskKey{}).(bool); reask {
			// A launch the update made fail: still the same failure, in the update's window.
			if !m.failedByTheUpdate(rec) {
				return runDTO{}, conflictErr("run no longer waits for the engine's resume")
			}
		} else if stopped, err := m.heldStop(ctx, tenant, runRef); stopped {
			return runDTO{}, errors.Join(conflictErr("somebody stopped the session while it ended"), err)
		} else if rec.String(colState) != stateStopped || !endedByTheEngine(rec.String(colReason)) {
			return runDTO{}, conflictErr("run no longer waits for the engine's resume")
		}
		asks = m.principalAsks(ctx, tenant, engineLauncher)
	}
	switch rec.String(colState) {
	case stateWaitingApproval:
		if !queued {
			return runDTO{}, conflictErr("session is waiting for approval")
		}
		ctx = withQueuedLaunchUser(ctx, model.ID(rec.String(colRunQueuedUserID)))
		actor, actorKind, agentIdentity = rec.String(colRunQueuedActor), rec.String(colRunQueuedActorKind), rec.String(colRunAgentRef)
		if m.rt.QueuedLaunchAuthorization != nil {
			credential := auth.QueuedCredential{ID: model.ID(rec.String(colRunQueuedCredentialID)), Kind: auth.PrincipalKind(rec.String(colRunQueuedCredentialKind)), Version: rec.Int(colRunQueuedCredentialVersion), Seal: rec.String(colRunQueuedCredentialSeal), UserID: model.ID(rec.String(colRunQueuedUserID))}
			principal, err := m.rt.QueuedLaunchAuthorization(ctx, tenant, credential, rec.String(model.ColID), model.ID(rec.String(colRunAuthzWorkspaceID)))
			if err != nil {
				if errors.Is(err, auth.ErrUnauthenticated) || errors.Is(err, store.ErrNotFound) {
					return runDTO{}, forbiddenErr("initiating credential no longer authorizes this launch; sign in and create a new session")
				}
				return runDTO{}, denyClosedErr("initiating credential could not be revalidated", err)
			}
			if _, bound := principal.Ref(); !bound || principal.Actor() != actor || principal.UserID != credential.UserID {
				return runDTO{}, forbiddenErr("initiating credential no longer matches this launch")
			}
			queuedLauncher = principal
			// Full permissions for a queued launch are the restored
			// launcher's CURRENT run administration, not the authority it had when it
			// queued; a launcher demoted since then is refused below, before any spawn.
			// The approval says the launch may run; it never says the launcher may
			// still give vault secrets. That is asked of the launcher as restored
			// now, before any vault read or spawn below.
			asks = m.principalAsks(ctx, tenant, principal)
		} else if m.rt.CommunicationCredentialsEnabled {
			return runDTO{}, errors.New("queued launch authorization is unavailable")
		}
	case stateStopped, stateFailed:
		if queued {
			return runDTO{}, conflictErr("queued launch is no longer waiting")
		}
		// resumable
	default:
		return runDTO{}, conflictErr("session must be stopped/failed to resume (state=" + rec.String(colState) + ")")
	}
	// The secrets a grant gives this session are its launcher's, whoever resumes it.
	asks = m.launcherGrants(tenant, rec, asks)
	placementPrincipal, _ := api.RequestPrincipal(ctx)
	if engineResume {
		placementPrincipal = engineLauncher
	} else if wp, ok := wakeApprovedPrincipalFrom(ctx); ok {
		placementPrincipal = wp
	}
	if queued {
		placementPrincipal = queuedLauncher
	}
	if _, err := m.checkRunPlacement(ctx, tenant, rec.String(colRunOn), placementPrincipal); err != nil {
		return runDTO{}, err
	}
	if rec.String(colRunOn) != "" {
		names, err := decodeCredentialNames(rec.String(colRunCredentials))
		if err != nil {
			return runDTO{}, err
		}
		if err := m.refuseRemoteInputs(CreateRunParams{RunOn: rec.String(colRunOn), GitRead: rec.String(colRunGitRead), Credentials: names, WorkspaceRef: rec.String(colWorkspaceRef), WorktreeBranch: rec.String(colRunWorktreeBranch)}); err != nil {
			return runDTO{}, err
		}
	}
	if err := m.refuseUncollectedProcess(tenant, runRef, rec.String(colState), "resume"); err != nil {
		return runDTO{}, err
	}
	if err := m.refuseUnsupportedIsolation(ctx, Isolation(rec.String(colIsolation))); err != nil {
		return runDTO{}, err
	}
	transport := Transport(rec.String(colTransport))
	claudeID := rec.String(colClaudeSessionID)
	if isWakeFreshFallback(ctx) {
		claudeID = ""
	}
	// A session that ended before its first turn has no conversation to continue;
	// resuming it starts it again, in the same folder, with the same settings
	// (an empty resume id launches without --resume).
	// A run launched under a profile continues ONLY on the same proven home. The
	// stored snapshot is re-resolved against the profile row: a rename is fine, a
	// retired/disabled profile, a home that moved or vanished, or another execution
	// environment refuses here — before the reservation, before Runner, before any
	// credential is minted. A legacy run (no snapshot) is not assigned today's HOME.
	// The caller's assignment is asked of the profile first, read as a launch reads it
	// (revalidateResumeProfile): a person confined to a department holds no profile in their Scope.
	var pendingSw *pendingSwitchSpec
	if ov, ok := switchOverridesFrom(ctx); ok && ov.pending != nil {
		cp := *ov.pending
		pendingSw = &cp
	} else if storedSw, ok := decodePendingSwitch(rec.String(colRunPendingSwitch)); ok {
		if storedSw.ApprovalRef != "" && storedSw.ApprovalRef == rec.String(colRunResumeApprovalRef) {
			pendingSw = &storedSw
		}
	}
	storedSrc := storedProfileSnapshot(rec)
	var (
		profile              ProviderHomeSnapshot
		storedPolicy         sessionPolicy
		admittedProfile      model.ID
		switchProfileChanged bool
		switchSrcHome        ProviderHomeSnapshot
		switchDstHome        ProviderHomeSnapshot
		switchTargetOwner    string
		switchCarried        claudeStateCopy
	)
	if pendingSw != nil && pendingSw.ToProfile != "" && storedSrc.ProfileID != "" && pendingSw.ToProfile != storedSrc.ProfileID {
		// Leaving a profile (including a disabled, retired, or unassigned source profile)
		// proves the source home with provenSourceHome only — matching preflightTier2Switch
		// and session_move.go — and validates the target profile as a fresh launch.
		switchSrcHome = storedSrc
		if err := m.provenSourceHome(ctx, tenant, rec, switchSrcHome); err != nil {
			return runDTO{}, err
		}
		targetProf, err := m.GetProfile(launchConfig(ctx), tenant, pendingSw.ToProfile)
		if err != nil {
			return runDTO{}, err
		}
		if asks.profileAccess != nil {
			if err := asks.profileAccess(targetProf); err != nil {
				return runDTO{}, err
			}
		}
		resolvedDst, resolvedPolicy, err := m.resolveLaunchProfile(launchConfig(ctx), tenant, pendingSw.ToProfile)
		if err != nil {
			return runDTO{}, err
		}
		if resolvedDst.Driver != switchSrcHome.Driver {
			return runDTO{}, conflictErr("the target profile belongs to another tool; use a handoff to continue in it")
		}
		// Resolve target homes read-only until preflight/approval succeeds so a waiting or
		// refused approval never writes directories or conversation files to disk.
		resolvedDst, err = m.resolveSwitchTargetHomes(ctx, tenant, targetProf, resolvedDst, runHomeOwner(rec), true)
		if err != nil {
			return runDTO{}, err
		}
		if claudeID != "" {
			if err := m.refuseBoundScopedAlias(ctx, tenant, resolvedDst, claudeID, rec.String(colRunClaimSID)); err != nil {
				return runDTO{}, err
			}
		}
		profile = resolvedDst
		storedPolicy = resolvedPolicy
		admittedProfile = targetProf.ID
		switchProfileChanged = true
		switchDstHome = resolvedDst
		switchTargetOwner = targetProf.OwnerRef
	} else {
		var err error
		profile, storedPolicy, admittedProfile, err = m.revalidateResumeProfile(ctx, tenant, rec, asks.profileAccess)
		if err != nil {
			return runDTO{}, err
		}
	}
	// The templates it was given standards from: a record that cannot be read refuses the resume
	// before anything of its workspace is touched.
	standardsRefs, err := decodeStandardsRefs(rec.String(colRunStandardsRefs))
	if err != nil {
		return runDTO{}, m.errStandardsUnreadable(err)
	}
	// A grant that cannot be read is none: the session keeps the network it was launched with.
	egressGrants, grantsErr := decodeEgressGrants(rec.String(colRunEgressGrants))
	if grantsErr != nil {
		m.warnf("sessions: the run's approved destinations could not be read; none is applied", "run_ref", runRef)
	}
	// Re-resolve the workspace on resume (it may have been disabled/deregistered or
	// its root may be unavailable on this node — fail the resume deny-closed). Done
	// BEFORE the gates so the CRITICAL determination sees the workspace posture.
	// Asked for the access the session resumes with: an access change (mode) is the access the
	// run is launched again under, so a session started Read only on a folder its launcher may
	// only read is not resumed into changing it.
	resumeMode := rec.String(colPermissionMode)
	if mode != "" {
		resumeMode = mode
	}
	askedPreset := (LaunchIntent{PermissionMode: resumeMode}).Preset()
	if err := asks.refuseWorkspace(rec.String(colWorkspaceRef), askedPreset); err != nil {
		return runDTO{}, err
	}
	// The kill-switch first and alone: a stopped estate must not even reach the
	// admission plane, which writes, nor the folder's own ledger entry of a refusal.
	agentRef := agentIdentity
	if agentRef == "" && actorKind == model.ActorAgent {
		agentRef = actor
	}
	resumeOwner := model.ID(rec.String(colRunLauncherUserID))
	resumeHome := &ProviderHomeSnapshot{Driver: rec.String(colRunProfileDriver), ProfileID: rec.String(colRunProfileID), ProviderRecordRef: rec.String(colRunProviderRecordRef)}
	if switchProfileChanged {
		resumeHome = &ProviderHomeSnapshot{Driver: profile.Driver, ProfileID: profile.ProfileID, ProviderRecordRef: profile.ProviderRecordRef}
	}
	if err := m.preflightStop(ctx, tenant, stopDimsOf(runRef, agentRef, resumeOwner, asks.userGroups, rec.String(colRunOn), resumeHome)); err != nil {
		return runDTO{}, err
	}
	if err := m.refuseSuspendedResume(ctx, tenant, rec, agentRef); err != nil {
		return runDTO{}, err
	}
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, rec.String(colWorkspaceRef))
	if err != nil {
		return runDTO{}, err
	}
	defer ws.close()
	// A run with no registered workspace continues in the SAME directory of its own
	// it ran in, re-created if the release of another session (or an
	// operator) removed it. The path is derived from the run reference, so it is
	// deterministic — and that is what lets the stored value be COMPARED instead of
	// trusted: a stored directory that is not the one this node would compute means
	// the root moved, and a session does not silently continue somewhere else. It
	// is refused, exactly as a profiled run refuses a home that moved.
	resumeDir := ""
	if ws == nil {
		resumeDir, err = m.prepareRunWorkspaceDir(runRef)
		if err != nil {
			return runDTO{}, err
		}
		if stored := rec.String(colRunWorkspacePath); stored != "" && stored != resumeDir {
			return runDTO{}, conflictErr(
				"this session ran in a directory this node no longer resolves to; " +
					"resume is refused rather than continued somewhere else")
		}
	} else if rec.String(colRunWorktreeBranch) != "" {
		// A session that asked for a worktree continues in it (runtime_worktree.go).
		resumeDir, err = m.ensureRunWorktree(ctx, rec, runRef, ws)
		if err != nil {
			return runDTO{}, err
		}
	} else {
		resumeDir = ws.rootReal
	}
	p, storedSecretEnv, err := m.storedRunBaseParams(rec, actor, actorKind, agentIdentity, standardsRefs, egressGrants, asks)
	if err != nil {
		return runDTO{}, err
	}
	p.WorkspaceDir = resumeDir
	p.WorkspaceDirOwned = ws == nil
	p.Transport = transport
	if pendingSw != nil {
		if pendingSw.ToModel != "" {
			p.Model = pendingSw.ToModel
		}
		if pendingSw.ToEffort != "" {
			p.Effort = pendingSw.ToEffort
		}
	}
	if mode != "" {
		p.PermissionMode = mode
		p.TemplateID, err = m.accessTemplate(ctx, tenant, p.TemplateID, mode, asks)
		if err != nil {
			return runDTO{}, err
		}
	}
	if queued {
		p.RecordRequested = rec.Bool(colRecordIO)
		if raw := rec.String(colRunEnvAllow); raw != "" {
			if err := json.Unmarshal([]byte(raw), &p.EnvAllow); err != nil {
				return runDTO{}, err
			}
			if err := validateEnvAllow(p.EnvAllow); err != nil {
				return runDTO{}, err
			}
		}
	}
	if profile.ProfileID != "" {
		// The persisted profile, revalidated above (or the pending switch target).
		p.ProviderProfileRef = profile.ProfileID
		snap := profile
		p.ProviderHome = &snap
		p.orchestrationGrant = storedPolicy.workGrant
		p.admittedProfile = admittedProfile
	}
	// Both sources are current; stored terms are the previous merge's output.
	// Reapply them in the same order as create, preserving the real conflicts.
	tpl, tplConflicts, err := m.prepareLaunchTerms(ctx, tenant, &p, storedPolicy)
	if err != nil {
		return runDTO{}, err
	}
	if pendingSw != nil {
		if err := refuseTemplatePinnedSwitch(tpl, p.TemplateID, launchDriverKey(p), pendingSw.ToModel, pendingSw.ToEffort, p.Model, p.Effort); err != nil {
			return runDTO{}, err
		}
	}
	// A resume is decided on its launcher's bindings as they are now, in the session's own
	// department and folder, so a model or provider forbidden since the launch stops here.
	if err := m.refuseLaunchSources(ctx, tenant, &p, ws, rec); err != nil {
		return runDTO{}, err
	}
	if mode != "" && p.PermissionMode != mode {
		if permissionRank(mode) > permissionRank(p.PermissionMode) {
			return runDTO{}, forbiddenErr("the session template forbids this access")
		}
		p.PermissionMode = mode
	}
	if err := p.checkTemplateWorkspace(ws); err != nil {
		return runDTO{}, err
	}
	// What the row kept: the names an administrator gave, asked as they were, and the
	// bindings kept for a grant, settled again from what the launcher is granted now. A
	// grant removed since drops its binding, and the resume's entry says so; one made since
	// adds one; a resume with nobody to ask keeps them and delivers nothing
	// (session_secret_grants.go). None hands a value over.
	p.SecretEnv, p.grantedSecretEnv = ungrantedSecretEnv(storedSecretEnv), grantedSecretEnv(storedSecretEnv)
	if err := p.bindGrantedSecrets(ctx); err != nil {
		return runDTO{}, err
	}
	// A resume an agent asked for (a message to a stopped session) runs on the terms the
	// session ran under, within the sending session's own: never wider, never with a secret the
	// sender does not hold, never under a template edited since.
	if err := refuseBeyondAgentResume(ctx, rec, tpl, &p); err != nil {
		return runDTO{}, err
	}
	if err := validateSecretEnv(p.SecretEnv, p.EnvAllow); err != nil {
		return runDTO{}, err
	}
	// The engine's resume after a restart continues the session it stopped with the time it
	// had left; a person's resume, or the scheduled one after a usage reset, starts the
	// template's time again.
	if left, ok := ceilingLeft(rec); ok && engineResume && endedByTheEngine(rec.String(colReason)) {
		if left <= 0 {
			return runDTO{}, conflictErr("max session duration reached")
		}
		if p.MaxDuration <= 0 || left < p.MaxDuration {
			p.MaxDuration = left
		}
	}
	// The repository the run row names, asked again like its secrets; a fresh
	// token is minted for this launch (already populated by storedRunBaseParams).
	if err := m.refuseRemoteInputs(p); err != nil {
		return runDTO{}, err
	}
	p.askCallerQuestions()
	if err := m.refuseSecretEnv(ctx, tenant, &p, runRef); err != nil {
		return runDTO{}, err
	}
	if err := refuseEnvAllowFor(&p); err != nil {
		return runDTO{}, err
	}
	// The CURRENT value of each secret: a rotated secret reaches the resumed child.
	if p.secretEnvValues, err = m.resolveSecretEnv(ctx, tenant, p.SecretEnv, launchSecretUse(&p, runRef)); err != nil {
		return runDTO{}, err
	}
	if err := m.refuseGitReadFor(p); err != nil {
		return runDTO{}, err
	}
	if err := m.refuseCredentialsFor(p); err != nil {
		return runDTO{}, err
	}
	// The session continues in the home it ran in: its own, or one it shares only with
	// sessions handed the same values (shared_profile_home_session.go).
	var homePlace *homeHold
	if switchProfileChanged && p.ProviderHome != nil && p.RunOn == "" {
		homePlace, err = m.rt.homes.enter(*p.ProviderHome, runRef, handedOwnValues(p))
	} else {
		homePlace, err = m.enterStoredHome(tenant, rec, p)
	}
	if err != nil {
		return runDTO{}, err
	}
	defer homePlace.releaseUnkept()
	// A tool without an automatic mode asks instead, as it did when the run began.
	p.PermissionMode = launchPermissionMode(launchDriverKey(p), p.PermissionMode)
	// A legal hold on the session, its person, its agent or the organization covers its own
	// folder as it covers a registered one: the session continues read-only, and says so in
	// its launch intent and hook scope as well as to its tool. Keep the row's stored
	// permission_mode when the downgrade came only from a temporary legal hold, so releasing
	// the hold restores the session's original access on its next resume.
	if p.ownFolderHeld, err = m.runFolderHeld(ctx, tenant, rec, runRef); err != nil {
		return runDTO{}, err
	}
	storedPermissionMode := p.PermissionMode
	if ws != nil && ws.mountMode == mountRO && !ws.underHold {
		storedPermissionMode = "plan"
	}
	if heldOrReadOnly(ws, p.ownFolderHeld) {
		p.PermissionMode = "plan"
	}
	if err := m.refuseHeldRemote(ctx, tenant, rec.String(colRunOn), p.ownFolderHeld || (ws != nil && ws.underHold) || len(ws.heldGitDirs()) > 0); err != nil {
		return runDTO{}, err
	}
	// The folder was asked for Read only above; the session's terms (its template as it is
	// now) may have settled on more, which a reader of the folder is not given.
	if askedPreset == PresetReadOnly && launchPreset(p) != PresetReadOnly {
		if err := asks.refuseWorkspace(rec.String(colWorkspaceRef), launchPreset(p)); err != nil {
			return runDTO{}, err
		}
	}
	p.asks = m.launcherFolder(ctx, tenant, rec, p)
	if err := refuseNativeCustomPreset(p, launchDriverKey(p)); err != nil {
		return runDTO{}, err
	}
	if err := refuseGrokWithoutItsSandbox(p, launchDriverKey(p)); err != nil {
		return runDTO{}, err
	}
	// OpenCode and Gemini CLI have no mapping for template instructions or custom tool restrictions.
	// Create already refuses those after the
	// server resolves the driver. Resume re-resolves the CURRENT template above,
	// so the same refusal has to run here — before the kill-switch, reservation,
	// credentials or spawn — or a template tightened while the run was stopped
	// would relaunch with those terms silently discarded.
	if tool := nativeACPToolName(launchDriverKey(p)); tool != "" {
		if err := refuseACPUnsupportedControls(p, tool); err != nil {
			return runDTO{}, err
		}
	}
	// Full permissions are judged on the EFFECTIVE mode, after
	// today's template and profile policy above, not on the stored one. A template an
	// administrator widened to full since the last launch does not let a caller
	// without run administration resume into it.
	if err := refuseUnrestrictedFor(p.PermissionMode, p.MayRunUnrestricted); err != nil {
		return runDTO{}, err
	}
	// Repo-resident agent configuration is untrusted input, read again in the
	// directory this launch runs in before the reservation, a budget or an approval
	// is spent (see createRunInternal).
	projectConfig := m.checkProjectConfig(ctx, tenant, p, ws)
	if projectConfig.refusal != nil && !m.claudeHooksMayApply(p) {
		return runDTO{}, projectConfig.refusal
	}
	// Resuming starts a process too: a person at the cap cannot get around it by resuming.
	if err := m.refuseOverSessionCap(ctx, tenant, model.ID(rec.String(colRunLauncherUserID))); err != nil {
		return runDTO{}, err
	}
	if err := m.ensureRuntimeCredentialWiring(); err != nil {
		return runDTO{}, err
	}
	if err := m.ensureRuntimeCredentialReadiness(ctx); err != nil {
		return runDTO{}, err
	}
	// A previous process may have died while auth storage was unavailable. Retry
	// both durable handles before reserving a successor; successful revocations
	// clear only their own handles, while either failure keeps the run resumable
	// and denies this attempt.
	if err := m.revokeStoredRuntimeCredentials(ctx, tenant, rec); err != nil {
		return runDTO{}, err
	}
	previousState := rec.String(colState)
	// What the row says before this launch adds its own tokens. Check the stored
	// conversation id (not the cleared fresh-fallback local) so an earlier transcript
	// that may quote unheld registry tokens never bypasses the registry-token refusal.
	earlierValuesUnheld := rec.String(colClaudeSessionID) != "" && m.earlierLaunchValuesMayBeUnheld(ctx, tenant, rec)
	previousReason := rec.String(colReason)
	launchID := model.NewID()
	// Cross-node reservation BEFORE Claim rotation and every mint. The in-process
	// opLock is intentionally insufficient in HA: only this row transition is
	// shared by two Modules. Exactly one stopped/failed -> resuming transition can
	// commit; a loser returns 409 without acquiring (and therefore without
	// releasing) the winner's Claim generation.
	// The reservation re-reads the profile its assignment admitted, by id, in its own
	// transaction (accountOwnerUnchangedWithin, api.WithAdmittedRow), as a launch's save does.
	reservation, err := m.transition(api.WithAdmittedRow(ctx, providerProfileKind, p.admittedProfile), tenant, runRef, transitionInput{
		event: "resuming", toState: statePending,
		within: func(ctx context.Context, sc store.Scope, _ model.Record) error {
			return m.accountOwnerUnchangedWithin(ctx, sc, tenant, p)
		},
		actor: actor, actorKind: actorKind,
		mutate: func(record model.Record) {
			if _, scheduled := ctx.Value(limitResumeKey{}).(limitResumeAttempt); !scheduled {
				record[colRunResumeCancelled] = record.String(colRunResumeAt) != "" || record.Bool(colRunResumeAfterLimit)
				record[colRunResumeAfterLimit] = false
				record[colRunResumeDismissed] = true
			}
			record[colRunResumeAt] = nil
			record[colRuntimeLaunchID] = launchID.String()
			// The current declaration reaches this launch, so the row records its tokens
			// before the process can print one (the same order as arming the redactor).
			// A row that records nothing stays unknown unless this launch opens a token.
			if used := withRegistryTokens(record.String(colRunRegistrySecrets), p.profileRegistries); used != "" {
				record[colRunRegistrySecrets] = used
			}
			// The policy's note describes the stop it ended; a later stop by a
			// person must not read as one made to free memory.
			if isHibernatedReason(previousReason) {
				record[colReason] = ""
			}
		},
	})
	if err != nil {
		return runDTO{}, err
	}
	abortReservation := func(cause error, ownedLease Lease) (runDTO, error) {
		if err := m.assertRuntimeLaunchID(
			context.WithoutCancel(ctx), tenant, runRef, launchID,
		); err != nil {
			return runDTO{}, errors.Join(cause, err)
		}
		m.releaseLaunchClaim(ctx, tenant, ownedLease)
		_, transitionErr := m.transition(context.WithoutCancel(ctx), tenant, runRef, transitionInput{
			event: "resume_aborted", toState: previousState,
			detail: "resume refused before process launch", actor: actor, actorKind: actorKind,
			// Preserve engine-stop, update-failure, hibernation, and failed stop reasons across
			// an aborted resume reservation so hibernated and failed sessions retain their reason.
			keepReason: endedByTheEngine(previousReason) || launchFailedByUpdateReason(previousReason) || isHibernatedReason(previousReason) || previousState == stateFailed,
			guard:      guardRuntimeLaunch(launchID),
			mutate: func(record model.Record) {
				record[colRuntimeLaunchID] = nil
				if isHibernatedReason(previousReason) {
					record[colReason] = previousReason
				}
				// The reservation wrote the agent that asked; it ran nothing, so the run is
				// still of the agent, or the person, that ran it last.
				setOrNull(record, colRunAgentRef, rec.String(colRunAgentRef))
				if waiting, _, ok := waitingApprovalFrom(cause); ok && waiting.ref != "" {
					record[colRunResumeApprovalRef] = waiting.ref
					// Persist the pending switch descriptor without mutating the committed
					// profile/model/effort columns so a rejected or expired approval leaves
					// the session's original settings untouched, while a granted approval
					// applies the switch and seals sessions.run.switched atomically.
					if pendingSw != nil {
						toSave := *pendingSw
						toSave.ApprovalRef = waiting.ref
						record[colRunPendingSwitch] = encodePendingSwitch(toSave)
					}
				} else {
					var refusal *runErr
					if errors.As(cause, &refusal) && refusal.status < http.StatusInternalServerError {
						record[colRunResumeApprovalRef] = nil
						record[colRunPendingSwitch] = nil
					}
				}
				// No process ran with this launch's registry tokens, so the row says again
				// what it said before the reservation.
				if before := rec.String(colRunRegistrySecrets); before != "" {
					record[colRunRegistrySecrets] = before
				} else {
					record[colRunRegistrySecrets] = nil
				}
			},
		})
		return runDTO{}, errors.Join(cause, transitionErr)
	}
	ring, err := newResumedOutputRing(m.rt.ringFrames, m.rt.ringBytes, reservation.Int(colLastEventSeq))
	if err != nil {
		return abortReservation(conflictErr(err.Error()), Lease{})
	}
	// Acquire the claim on the EXISTING session. Unlike a create, this can
	// genuinely fail — another holder with a live lease refuses it — and that refusal
	// is the control. A lapsed or released claim is taken over here and the fence moves,
	// which is exactly what invalidates whatever the previous holder still carries.
	lease, err := m.admitResume(ctx, tenant, runRef, actor, rec.Int(colClaimFence))
	if err != nil {
		return abortReservation(err, Lease{})
	}
	if err := m.assertRuntimeLaunchID(ctx, tenant, runRef, launchID); err != nil {
		return runDTO{}, err // stale attempt: its Claim may be shared with a successor
	}
	if err := m.stampResumeClaimReservation(
		ctx, tenant, runRef, agentRef, lease, launchID,
	); err != nil {
		return abortReservation(err, lease)
	}
	// Governance pre-flight (budget/HITL/PEP), re-run on resume so a budget/policy
	// change since the last launch is honored. recordIO is re-derived from the run's
	// CRITICAL posture (permission_mode + workspace).
	action := LaunchActionResume
	if queued {
		action = LaunchActionCreate
	}
	intent := launchIntentFor(ctx, action, runRef, p, ws, lease)
	if queued {
		intent.LauncherPrincipal = queuedLauncher
		intent.ApprovalRef = rec.String(colApprovalRef)
		if intent.StartedOutside, err = startsElsewhereQueued(rec); err != nil {
			return abortReservation(err, lease)
		}
	} else if engineResume {
		intent.LauncherPrincipal = engineLauncher
	} else if wp, ok := wakeApprovedPrincipalFrom(ctx); ok {
		intent.LauncherPrincipal = wp
	}
	launchDims := stopDimsOf(runRef, intent.AgentRef, resumeOwner, intent.UserGroupRefs, p.RunOn, p.ProviderHome)
	pr, err := m.preflight(ctx, tenant, intent, launchDims, launchDriverKey(p))
	if err != nil {
		// A resume the launch gate sends to a human answers which approval to grant.
		// The run stays where it was and records resume_approval_ref so recovery and UI
		// track the pending request until approved, rejected, or stopped.
		var waiting *waitingApprovalError
		if errors.As(err, &waiting) {
			err = &resumeWaitingApprovalErr{
				codedRunErr: &codedRunErr{conflictErr("This session needs a human approval to resume. Approve " +
					approvalURL(waiting.ref) + ", then resume it again."), "approval_required"},
				waiting: waiting,
				intent:  intent,
			}
		}
		return abortReservation(err, lease)
	}
	if err := m.projectConfigStartError(ctx, tenant, p, ws, projectConfig, pr.injectEnv); err != nil {
		return abortReservation(err, lease)
	}
	cred, providerEnv, err := m.mintLaunchAuthority(ctx, tenant, runRef, p)
	if err != nil {
		return abortReservation(err, lease)
	}
	p.providerWithhold = cred.withheld()
	if err := m.settleGrantedSecrets(ctx, tenant, runRef, &p, cred); err != nil {
		return abortReservation(err, lease)
	}
	runtimeCreds, err := m.mintRuntimeCredentials(withOrchestrationLaunchProfile(ctx, p.ProviderHome, p.orchestrationGrant), tenant, runRef, intent.AgentRef, lease)
	if err != nil {
		return abortReservation(err, lease)
	}
	runtimeCreds.launchID = launchID
	wctx := context.WithoutCancel(ctx)
	// The LAST durable act before the process exists is a fenced write.
	// Without it the child would start and only a later transition could discover that
	// authority had moved — compensation after the effect, not admission before it. A
	// spawn cannot be enrolled in a transaction, so the window between this commit and
	// the exec is bounded, not closed; the same residual this repo already declares for
	// its evidence fence (core/store/evidenceops.go:444-449).
	if err := m.persistResumeRuntimeCredentials(
		ctx, tenant, runRef, intent.AgentRef, lease, runtimeCreds,
	); err != nil {
		revokeErr := m.revokeRuntimeCredentialSet(ctx, runtimeCreds, false).err
		return abortReservation(errors.Join(err, revokeErr), lease)
	}
	if switchProfileChanged {
		targetProf, err := m.GetProfile(launchConfig(ctx), tenant, switchDstHome.ProfileID)
		if err != nil {
			revokeErr := m.revokeRuntimeCredentialSet(wctx, runtimeCreds, true).err
			return abortReservation(errors.Join(err, revokeErr), lease)
		}
		switchDstHome, err = m.sessionHomes(ctx, tenant, targetProf, switchDstHome, runHomeOwner(rec))
		if err != nil {
			revokeErr := m.revokeRuntimeCredentialSet(wctx, runtimeCreds, true).err
			return abortReservation(errors.Join(err, revokeErr), lease)
		}
		snap := switchDstHome
		p.ProviderHome = &snap
		if claudeID != "" {
			switchCarried, err = copyClaudeSessionState(ctx, switchSrcHome.ConfigHome, switchDstHome.ConfigHome, claudeID)
			if err != nil {
				revokeErr := m.revokeRuntimeCredentialSet(wctx, runtimeCreds, true).err
				return abortReservation(errors.Join(err, revokeErr), lease)
			}
		}
	}
	cleanupSwitchCopy := func() {
		if len(switchCarried.created) > 0 {
			removeClaudeStateFiles(switchDstHome.ConfigHome, switchCarried.created)
			switchCarried.created = nil
		}
	}
	runCtx, cancel := context.WithCancel(context.Background())
	m.rt.toolMu.RLock()
	defer m.rt.toolMu.RUnlock()
	launchStart := time.Now()
	// The live run takes the lease as the queue renewed it while the start waited (claim:
	// p.launchLease below), not as it was before the wait.
	p.launchLease = lease
	p.startOwner = rec.String(colRunLauncherUserID)
	// A stop that canceled this start while it waited reads the run once it has ended here.
	defer m.rt.starts.ended(liveKey(tenant, runRef))
	var spec LaunchSpec
	var proc Process
	stage := leaderGateStage
	launchCtx, entered, lerr := m.rt.leads.enter(ctx, liveKey(tenant, runRef))
	defer entered()
	if lerr == nil {
		spec, proc, stage, lerr = m.launchChild(launchCtx, runCtx, tenant, runRef, &p, childDecision{
			cred: cred, work: runtimeCreds.work, communication: runtimeCreds.communication,
			resumeID: claudeID, ws: ws, gateEnv: pr.injectEnv, providerEnv: providerEnv,
			// A worktree run that has not started yet is a start: its setup has not run.
			setupRun: worktreeSetupPending(rec), setupCleanupFailed: rec.Bool(colRunSetupCleanupFailed),
		})
	}
	if lerr != nil || proc == nil {
		cleanupSwitchCopy()
		m.warnf("session resume launch failed", "run_ref", runRef, "reason", launchLogReason(stage, lerr))
		var compensationErr error
		if proc != nil {
			lr := &liveRun{
				tenant: tenant, runRef: runRef, runID: model.ID(rec.String(model.ColID)), transport: transport,
				costCapMicroUSD: p.CostCapMicroUSD, costSpent: p.costSpent, runTimeout: false,
				proc: proc, program: spec.Program, programIdentity: p.resolvedIdentity, ring: ring,
				redact: p.outputRedactor(), secretHold: p.secretHold(), folderHold: p.folderHold(), redactsEveryEarlierValue: !earlierValuesUnheld,
				cancel: cancel, context: runCtx, companion: companionSpec(spec), finalizedCh: make(chan struct{}),
				toolFiles: m.launchToolFiles(tenant, runRef, p, spec, launchStart),
				homeHold:  homePlace.keep(),
				recordIO:  pr.recordIO, agentRef: intent.AgentRef, stopDims: launchDims, claim: lease, profile: p.ProviderHome,
				workspaceRef:                    p.WorkspaceRef,
				idleCompactAfter:                time.Duration(p.profileIdleCompactMinutes) * time.Minute,
				launchID:                        launchID,
				workCredentialID:                runtimeCreds.work.ID,
				workCredentialNotAfter:          runtimeCreds.work.NotAfter,
				communicationWorkspaceID:        runtimeCreds.communication.WorkspaceID,
				communicationCredentialID:       runtimeCreds.communication.ID,
				communicationCredentialNotAfter: runtimeCreds.communication.NotAfter,
				restartResume:                   restartResume,
				stopRequested:                   true, stopReason: "launch_error", launchFailed: true,
				launchErr: lerr, failureDetail: launchFailedErr(stage, lerr).msg,
			}
			lr.setupProcess = stage == worktreeSetupStage
			m.rt.putLive(lr)
			go m.bridge(lr)
			stopConfirmed, stopErr := m.teardownLiveWithContext(wctx, lr)
			compensationErr = stopErr
			if !stopConfirmed {
				return runDTO{}, errors.Join(
					launchRefusal(stage, lerr),
					compensationErr,
				)
			}
			p.startTicket.release()
			m.awaitFinalize(lr)
			return runDTO{}, errors.Join(
				launchRefusal(stage, lerr),
				compensationErr,
			)
		}
		entered() // no process: what follows only asks the store
		cancel()
		compensationErr = m.revokeRuntimeCredentialSet(wctx, runtimeCreds, true).err
		m.releaseLaunchClaim(wctx, tenant, lease) // same reason as the create path
		m.forgetPendingResumeIntent(tenant, runRef)
		event, toState, detail := launchEndOf(stage, lerr)
		if restartResume && toState == stateFailed {
			detail = joinDetail(detail, engineResumeFailedDetail)
		}
		_, transitionErr := m.transition(wctx, tenant, runRef, transitionInput{
			event: event, toState: toState,
			detail: detail, actor: actor, actorKind: actorKind,
			guard: guardRuntimeLaunch(launchID),
			mutate: func(record model.Record) {
				record[colExitCode] = int64(-1)
				record[colRuntimeLaunchID] = nil
				record[colRunResumeApprovalRef] = nil
				record[colRunPendingSwitch] = nil
				markWorktreeSetupCleanupFailure(record, lerr)
				markWorktreeSetupCleanupOutcome(record, stage, proc)
			},
		})
		return runDTO{}, errors.Join(
			launchRefusal(stage, lerr),
			compensationErr, transitionErr,
		)
	}
	lr := &liveRun{
		tenant: tenant, runRef: runRef, runID: model.ID(rec.String(model.ColID)), transport: transport, startTicket: p.startTicket,
		costCapMicroUSD: p.CostCapMicroUSD, costSpent: p.costSpent, runTimeout: false,
		proc: proc, program: spec.Program, programIdentity: p.resolvedIdentity, ring: ring,
		redact: p.outputRedactor(), secretHold: p.secretHold(), folderHold: p.folderHold(), redactsEveryEarlierValue: !earlierValuesUnheld,
		cancel: cancel, context: runCtx, companion: companionSpec(spec), finalizedCh: make(chan struct{}),
		toolFiles: m.launchToolFiles(tenant, runRef, p, spec, launchStart),
		homeHold:  homePlace.keep(),
		toolHooks: claudeToolHooks{installed: spec.toolHooks},
		recordIO:  pr.recordIO, agentRef: intent.AgentRef, stopDims: launchDims, claim: p.launchLease, profile: p.ProviderHome,
		workspaceRef:                    p.WorkspaceRef,
		workspaceDir:                    resolvedPath(spec.Dir),
		launcherUserID:                  rec.String(colRunLauncherUserID),
		readOnly:                        launchPreset(p) == PresetReadOnly,
		heldEnforced:                    (ws != nil && ws.underHold) || p.ownFolderHeld,
		readOnlyFolders:                 wsReadOnlyFolders(ws),
		gitDirs:                         spec.gitDirs,
		heldFolders:                     slices.Clone(spec.HeldFolders),
		personWords:                     launchPersonWords(rec.String(colRunName), p.Instructions),
		hasStoredConversation:           true,
		idleCompactAfter:                time.Duration(p.profileIdleCompactMinutes) * time.Minute,
		launchID:                        launchID,
		workCredentialID:                runtimeCreds.work.ID,
		workCredentialNotAfter:          runtimeCreds.work.NotAfter,
		communicationWorkspaceID:        runtimeCreds.communication.WorkspaceID,
		communicationCredentialID:       runtimeCreds.communication.ID,
		communicationCredentialNotAfter: runtimeCreds.communication.NotAfter,
		resumedAtRest:                   engineResume,
		restartResume:                   restartResume,
		usage:                           resumeClaudeUsage(p, claudeID, rec),
		priorCredited:                   priorCreditedTotal(rec),
	}
	m.startAgentSpan(lr, p, cred)
	if err := m.registerLiveRun(wctx, tenant, lr, ws); err != nil {
		return runDTO{}, m.endUnregistered(wctx, lr, err)
	}
	m.rt.putLive(lr)
	m.askFolderAfterStart(lr)
	m.startRuntimeCredentialHeartbeat(lr)
	// The stored conversation is resumed through the owned PROTOCOL, not through an
	// argv flag: an app-server child continues a thread by asking it to, and the
	// correlated response is what proves it continued the one we asked for.
	m.attachDriverSession(lr, p, spec, claudeID)
	lr.resumedAtRest = engineResume || lr.session != nil
	// The window opens BEFORE the bridge starts: opened after, frames arriving in
	// between would be applied directly and race the reservation's CAS, the race it
	// closes. It is ALWAYS flushed on the way out, committed or failed: left queued,
	// the effects would never apply and `last_activity_at` would freeze at launch,
	// so a live run would look idle.
	lr.abreVentanaDeReserva()
	defer lr.cierraVentanaYVuelca()
	go m.bridge(lr)
	m.warmCheckpoint(lr) // the session is live: its folder is read off the message path
	m.openShipWindow(lr) // a session that keeps no turns: its window opens (run_ship_remote.go)
	m.armPipelineDeadline(lr, p)

	// A resume that the provider refuses is a REFUSAL, not an invitation to start a
	// different conversation under the same run.
	if herr := m.finishDriverLaunch(wctx, lr); herr != nil {
		cleanupSwitchCopy()
		herr = m.endHandshake(lr, herr, "driver_resume_refused")
		stopped, teardownErr := m.teardownLiveWithContext(wctx, lr)
		if !stopped {
			return runDTO{}, errors.Join(herr, teardownErr)
		}
		lr.startTicket.release()
		m.awaitFinalize(lr)
		return runDTO{}, errors.Join(herr, teardownErr)
	}
	lr.startTicket.release()

	accessDetail := ""
	if mode != "" {
		accessDetail = "access changed from " + rec.String(colPermissionMode) + " to " + mode
	}
	gf := govFactsFor(intent, pr)
	var switchAuditWithin func(context.Context, store.Scope, model.Record) error
	var switchMoveDetail, switchNote string
	if pendingSw != nil {
		ps := *pendingSw
		if switchProfileChanged {
			switchMoveDetail = moveDetail(switchSrcHome.ProfileID, switchDstHome.ProfileID, switchCarried)
		}
		switchNote = switchDetail(ps.Mode, ps.FromProfile, ps.ToProfile, ps.FromModel, p.Model, ps.FromEffort, p.Effort)
		switchAuditWithin = func(ctx context.Context, sc store.Scope, r model.Record) error {
			if switchProfileChanged {
				if err := retargetManagedLive(ctx, sc, runRef, switchDstHome.ProfileID); err != nil {
					return err
				}
			}
			return appendRunSwitchedAudit(ctx, sc, actor, actorKind, r, ps.Mode, ps.FromProfile, ps.ToProfile, ps.FromModel, p.Model, ps.FromEffort, p.Effort, "")
		}
	}
	updated, err := m.transition(wctx, tenant, runRef, transitionInput{
		event: "resumed", toState: stateRunning,
		detail: joinDetail(engineResumeNote(ctx, previousReason), approvalCutNote(previousReason), accessDetail, switchMoveDetail, switchNote, templateDetail(tpl, tplConflicts), m.confinementDetail(proc, runRef),
			secretEnvDetail(p.SecretEnv), grantedSecretDetail(p.grantedSecretEnv), endedSecretGrantDetail(p.endedSecretGrants), p.gitReadDetail, p.credentialDetail, p.registryDetail, p.egressDetail, codexSandboxDetail(p, spec)),
		actor: actor, actorKind: actorKind, lease: lease, guard: guardRuntimeLaunch(launchID),
		confinement: reportedConfinement(proc),
		within:      switchAuditWithin,
		mutate: func(rec model.Record) {
			rec[colRunResumeApprovalRef] = nil
			rec[colRunPendingSwitch] = nil
			if switchProfileChanged {
				setProfileSnapshot(rec, &switchDstHome)
				setOrNull(rec, colRunProfileOwnerRef, switchTargetOwner)
				rec[colRunUsageLimit] = nil
				rec[colRunTurnFailed] = nil
			}
			rec[colStartedAt] = model.NewTimestamp(m.now()).String()
			rec[colLastActivityAt] = model.NewTimestamp(m.now()).String()
			rec[colExitCode] = nil
			rec[colStoppedAt] = nil
			rec[colRunSetupPending] = false
			if pid := proc.PID(); pid > 0 {
				rec[colPID] = int64(pid)
			}
			rec[colRunProcessIdentity] = m.recordedProcessIdentity(rec, proc.PID())
			// The RE-MERGED launch parameters. The child was just spawned from `p`,
			// so leaving the row on the previous merge's values would make the panel
			// describe a configuration this process is not running under — and would feed
			// the NEXT resume a stale baseline.
			rec[colPermissionMode] = storedPermissionMode
			// The names an administrator gave are the row's own; the bindings kept for a
			// grant are this launch's.
			setOrNull(rec, colRunSecretEnv, encodeSecretEnv(p.rowSecretEnv()))
			if mode != "" {
				// The new process must report its own mode.
				rec[colRunToolMode] = nil
				setOrNull(rec, colTemplateID, p.TemplateID)
				if p.TemplateID == "" {
					rec[colTemplateVersion] = nil
				}
			}
			setOrNull(rec, colEffort, p.Effort)
			if p.FastMode != nil {
				rec[colRunFastMode] = *p.FastMode
			}
			setOrNull(rec, colRunServiceTier, p.ServiceTier)
			setOrNull(rec, colRunModelRef, p.Model)
			// The directory the child was just spawned in. A run that predates the
			// column adopts the one it is now running in; a run that already carried
			// one was compared against it above and refused if it differed, so this
			// write never MOVES a session — it only records what it could not before.
			setOrNull(rec, colRunWorkspacePath, p.WorkspaceDir)
			rec[colRunWorkspaceDirOwned] = p.WorkspaceDirOwned
			if p.TemplateID != "" {
				rec[colTemplateVersion] = p.TemplateVersion
			}
			if p.MaxDuration > 0 {
				rec[colTemplateCeiling] = int64(p.MaxDuration / time.Second)
			} else {
				rec[colTemplateCeiling] = nil
			}
			// Re-derived governance facts (a budget/policy/workspace change since the last
			// launch is reflected on resume — the panel always shows the current posture).
			setRunGovFacts(rec, gf)
		},
	})
	if err != nil {
		cleanupSwitchCopy()
		stopped, teardownErr := m.teardownLiveWithContext(wctx, lr)
		if isRunConflict(err) {
			return m.racedFinalizeDTO(wctx, tenant, runRef, lr, stopped, err, teardownErr)
		}
		return runDTO{}, errors.Join(err, teardownErr)
	}
	completion := runtimeLaunchCompletion(tenant, runRef, launchID, updated)
	m.forgetPendingResumeIntent(tenant, runRef)
	dto := m.toRunDTO(m.settleDriverLaunch(wctx, lr, updated))
	dto.Completion = completion
	m.publishLaunchReach(wctx, lr, spec, launchDriverKey(p), updated.String(colRunCoreSessionID), ws)
	m.observeRuntimeLaunch(wctx, completion)
	if _, scheduled := ctx.Value(limitResumeKey{}).(limitResumeAttempt); scheduled {
		if _, err := m.transition(wctx, tenant, runRef, transitionInput{event: "scheduled_message", actor: actor, actorKind: actorKind, keepReason: true, detail: limitResumeMessage}); err != nil {
			return dto, err
		}
		if _, err := m.sendTextInputLoaded(ctx, tenant, runRef, limitResumeMessage, nil, updated); err != nil {
			return dto, err
		}
	} else if !skipAutoContinueCutTurnFrom(ctx) && (engineResume || endedByTheEngine(previousReason) || isBootHibernatedCut(previousReason)) {
		contCtx := ctx
		if !engineResume {
			contCtx = withApprovalCut(ctx, previousReason)
		}
		if err := m.continueCutTurn(contCtx, wctx, tenant, runRef, actor, actorKind, updated); err != nil {
			return dto, err
		}
		if reloaded, loadErr := m.loadRun(wctx, tenant, runRef); loadErr == nil {
			dto = m.toRunDTO(reloaded)
			dto.Completion = completion
		}
	}
	if queued {
		// A launch that waited for its approval runs now: a message queued while it
		// waited goes (run_queue.go). The other resumes drain after their own lock.
		m.queueLaunched(lr)
	}
	return dto, nil
}

// stopRun signals a graceful stop and waits for the bridge to finalize the row.
func (m *Module) stopRun(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string) (runDTO, error) {
	// A start that waits for its turn holds the run's lock while it waits (resume) or has
	// not registered a process (create): the stop cancels the wait first, and the start ends
	// the run stopped before the stop reads it.
	done, waiting := m.rt.starts.cancel(liveKey(tenant, runRef))
	// A resume that this stop has canceled leaves the row as it was, and the engine would try it again.
	ctx, end := m.stopContext(ctx, tenant, runRef, waiting)
	defer end()
	if waiting {
		select {
		case <-done:
		case <-ctx.Done():
			return runDTO{}, context.Cause(ctx)
		}
	}
	// serialize with resume/cleanup/delete on this run; a caller that is gone does not wait for it,
	// unless the engine has stopped the run by itself (stopContext)
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, context.Cause(ctx)
	}
	defer release()
	// The engine also starts a run again whose handle is gone, for example after its own restart. Only the
	// row says so, and the stop of such a run does not end with its caller either (stopContext).
	hctx, cancelHold := m.holdStopContext(ctx)
	defer cancelHold()
	rec, err := m.loadRun(hctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	if rec.String(colState) == stateStopped && endedByTheEngine(rec.String(colReason)) {
		ctx = hctx
	} else if ctx.Err() != nil {
		return runDTO{}, context.Cause(ctx)
	}
	if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
		return runDTO{}, err
	}
	dto, _, err := m.stopRunLoaded(ctx, tenant, runRef, actor, actorKind, "", rec)
	return dto, err
}

// stopContext is what a stop of a run waits and works under. It ends with ctx, so a caller that leaves
// takes back a stop that has not been taken yet. It goes on without its caller, for as long as
// holdStopContext does, when the engine has stopped the session by itself: the engine would start the
// session again, and a page that closes before the answer does not take its stop back. The engine may
// also stop the session while this stop waits, so it is asked when the caller leaves. held says that
// this stop goes on without its caller in any case. What a stop is allowed to do is decided before it.
func (m *Module) stopContext(ctx context.Context, tenant model.TenantID, runRef string, held bool) (context.Context, context.CancelFunc) {
	engineStopped := func() bool {
		lr, ok := m.rt.getLive(tenant, runRef)
		return ok && lr.engineStopped()
	}
	held = held || engineStopped()
	sctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	left := func() {
		if !held && !engineStopped() {
			cancel(ctx.Err())
			return
		}
		timer := time.AfterFunc(m.holdStopTime(), func() { cancel(context.DeadlineExceeded) })
		context.AfterFunc(sctx, func() { timer.Stop() })
	}
	if ctx.Err() != nil {
		left() // before the first wait: a caller that is gone does not take a free lock
		return sctx, func() { cancel(nil) }
	}
	stay := context.AfterFunc(ctx, left)
	return sctx, func() { stay(); cancel(nil) }
}

// stopRunLoaded reports whether it crossed the external-effect boundary while
// its caller holds the per-run operation lock. Keeping authority checks outside
// this helper lets the legacy route retain its error taxonomy while StopForWork
// distinguishes a pre-effect refusal from an uncertain attempted stop.
func (m *Module) stopRunLoaded(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, detail string, rec model.Record) (runDTO, bool, error) {
	if rec.String(colRunResumeAt) != "" || storedRunLimit(rec) != nil {
		if err := m.cancelLimitResume(ctx, tenant, runRef, actor, actorKind); err != nil {
			return runDTO{}, false, err
		}
		var err error
		rec, err = m.loadRun(ctx, tenant, runRef)
		if err != nil {
			return runDTO{}, false, err
		}
	}
	dto, attempted, err := m.stopRunEffectLoaded(ctx, tenant, runRef, actor, actorKind, detail, rec)
	if err == nil || attempted {
		// Cover terminal/orphan retries and a stop that crossed the effect boundary
		// but failed while waiting. Keep the original stop error as well.
		err = errors.Join(err, m.cancelRunApprovals(ctx, tenant, rec, actor, actorKind))
	}
	return dto, attempted, err
}

func (m *Module) cancelRunApprovals(ctx context.Context, tenant model.TenantID, rec model.Record, actor, actorKind string) error {
	if m.rt.CancelSessionApprovals == nil {
		return nil
	}
	return m.rt.CancelSessionApprovals(ctx, tenant, runApprovalSessionRefs(rec), actor, actorKind)
}

// runApprovalSessionRefs names the session a run's approval requests are bound to.
// Engine requests use the canonical SID; older callers use the stored provider ID.
// A provider's output cannot claim another canonical engine identity.
func runApprovalSessionRefs(rec model.Record) []string {
	refs := []string{rec.String(colRunClaimSID)}
	if provider := rec.String(colClaudeSessionID); !validCanonicalSID(provider) {
		refs = append(refs, provider)
	}
	return refs
}

// cutRunApprovals closes the requests of a run whose process the engine lost, and
// reports whether a tool call was still waiting on a person's approval. The call that
// waited died with its engine, so its request can no longer be spent; closed here, it
// is not left answerable until it expires either. Best effort: a request that cannot be
// closed expires on its own, and the run is still recovered.
func (m *Module) cutRunApprovals(ctx context.Context, tenant model.TenantID, rec model.Record, actor, actorKind string) bool {
	if m.rt.CutSessionApprovals == nil {
		return false
	}
	waiting, err := m.rt.CutSessionApprovals(ctx, tenant, runApprovalSessionRefs(rec), actor, actorKind)
	if err != nil {
		m.warnf("sessions: the approval requests of a run whose process was lost could not be closed; they expire on their own",
			"run_ref", rec.String(colRunRef), "err", redactErr(err))
	}
	return waiting > 0
}

// stopRunEffectLoaded closes approvals after proving authority, before stopping
// the process, so a decision during shutdown cannot become a consumable grant.
func (m *Module) stopRunEffectLoaded(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, detail string, rec model.Record) (runDTO, bool, error) {
	if m.rt.CommunicationCredentialsEnabled && rec.String(colState) == statePending &&
		rec.String(colRuntimeLaunchID) != "" {
		// A pending row with a generation token is an in-flight create/resume on
		// this or another node, not evidence of an orphan. Moving it to stopped
		// would recycle the reservation while its issuers can still be in flight.
		// Promotion recovery is the only path allowed to evict it: that path first
		// fences the old leader and revokes both durable handles before serving.
		if _, locallySupervised := m.rt.getLive(tenant, runRef); !locallySupervised {
			return runDTO{}, false, conflictErr("session launch is being prepared; retry stop")
		}
		// A Runner that returned (Process, error), or a post-Launch transition
		// whose Stop failed, deliberately remains pending with a local handle.
		// Retrying Stop on that exact child is the only safe way to discharge its
		// custody; the launch-id guard on finalize still fences any successor.
	}
	// A terminal row does not prove its locally supervised process has exited.
	// Recovery can retire the launch without reaching this runtime's child; report
	// that mismatch rather than bypassing the operator's launch/Claim fence below.
	// A finalized handle may linger to keep the attach tail replayable.
	switch rec.String(colState) {
	case stateStopped, stateFailed, stateCleaned, stateDeclined, stateExpired:
		if err := m.revokeStoredRuntimeCredentials(ctx, tenant, rec); err != nil {
			return runDTO{}, false, err
		}
		if err := m.cancelEngineResume(ctx, tenant, runRef, actor, actorKind, detail, rec); err != nil {
			return runDTO{}, false, err
		}
		refreshed, err := m.loadRun(ctx, tenant, runRef)
		if err != nil {
			return runDTO{}, false, err
		}
		if err := m.refuseUncollectedProcess(tenant, runRef, rec.String(colState), "stop"); err != nil {
			return runDTO{}, false, err
		}
		return m.toRunDTO(refreshed), false, nil
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		if m.rt.CommunicationCredentialsEnabled && rec.String(colState) == stateRunning &&
			rec.String(colRuntimeLaunchID) != "" {
			// A row owned by another runtime is not proof of an orphan. Only the
			// leader-promotion recovery path may fence its dual authority and make
			// it terminal before the new leader starts serving lifecycle calls.
			return runDTO{}, false, conflictErr(
				"session is supervised by another runtime; leader recovery is required",
			)
		}
		// No live handle: the row is non-terminal but orphaned (process not tracked —
		// e.g. after a runtime restart). Reconcile honestly.
		dto, err := m.reconcileTerminal(ctx, tenant, runRef, rec, actor, actorKind, orphanedDetail)
		return dto, true, err
	}
	launch := model.ID(rec.String(colRuntimeLaunchID))
	if lr.endsByTheEngine(launch) {
		return m.stopEndedByTheEngine(ctx, lr, actor, actorKind, detail)
	}
	// The checks below may refuse the stop of a launch that the engine has stopped by itself: it gives the
	// claim back before the row says that the session ended, and the database may go away again meanwhile.
	// The engine would start the session again, so the stop is kept all the same.
	refused := func(err error) (runDTO, bool, error) {
		if lr.engineStoppedLaunch(launch) {
			return m.stopEndedByTheEngine(ctx, lr, actor, actorKind, detail)
		}
		return runDTO{}, false, err
	}
	// The operator's authority is re-proved before the process is touched. A stop is
	// terminal and irreversible, and it must not land from a launch whose durable
	// Claim has already moved to a successor. This asks the
	// store with the claim row in the write set, so a takeover that commits
	// concurrently refuses this stop instead of racing it.
	//
	// It runs BEFORE the 'stopping' ledger write and before Process.Stop, so a
	// refusal here is a clean pre-effect refusal: attempted stays false and the
	// work-fenced caller records a refusal rather than an ambiguity.
	//
	// This is the OPERATOR path only. stopAllRuns, the kill-switch sweep, the
	// duration ceiling and teardownLiveWithContext never pass through here: the
	// runtime reaping its own child is not an act of a holder, and fencing it would
	// strand a process exactly when its authority is gone.
	if err := m.assertRunAuthority(ctx, lr); err != nil {
		return refused(err)
	}
	if err := m.cancelRunApprovals(ctx, tenant, rec, actor, actorKind); err != nil {
		return refused(err)
	}
	// Record WHO requested the stop, then signal and wait for finalize.
	if _, err := m.transition(ctx, tenant, runRef, transitionInput{
		event: "stopping", actor: actor, actorKind: actorKind, detail: detail,
		lease: lr.claim, guard: guardRuntimeLaunch(lr.launchID),
	}); err != nil {
		return refused(err)
	}
	outcome, stopErr, revokeErr := m.stopLiveEffect(ctx, lr, detail, actor, actorKind, legacyRevocationPhase(ctx))
	if outcome == stopEffectCanceled {
		return runDTO{}, true, errors.Join(ctx.Err(), stopErr, revokeErr)
	}
	hctx, cancelHold := m.holdStopContext(ctx)
	defer cancelHold()
	holdErr := m.holdStop(hctx, lr)
	dto, err := m.getRun(ctx, tenant, runRef)
	return dto, true, errors.Join(err, stopErr, revokeErr, holdErr)
}

// stopEndedByTheEngine is the stop of a launch that the engine has stopped by itself
// (engineStoppedLaunch). It has no process left to stop: it becomes the reason of the session's end, so
// that the engine does not start the session again. The session's approvals are closed after it
// (stopRunLoaded): no process waits on them, and a failure there does not lose the stop. The caller
// holds the run's lock.
func (m *Module) stopEndedByTheEngine(ctx context.Context, lr *liveRun, actor, actorKind, detail string) (runDTO, bool, error) {
	ctx, cancel := m.holdStopContext(ctx)
	defer cancel()
	lr.takeStop(ctx, detail, actor, actorKind)
	m.awaitFinalized(lr)
	if err := m.holdStop(ctx, lr); err != nil {
		return runDTO{}, true, err
	}
	if err := m.refuseUncollectedProcess(lr.tenant, lr.runRef, stateStopped, "stop"); err != nil {
		return runDTO{}, true, err
	}
	dto, err := m.getRun(ctx, lr.tenant, lr.runRef)
	return dto, true, err
}

// holdStopContext is what a stop that replaces the engine's own is recorded under. It does not end
// with the caller: a page that closes before the answer does not take its stop back.
func (m *Module) holdStopContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), m.holdStopTime())
}

// holdStopTime is how long such a stop goes on without its caller: the engine's own stop of the process
// ends, finalize records the end, and the database takes the stop.
func (m *Module) holdStopTime() time.Duration { return 2*m.rt.waitDelay + 30*time.Second }

// awaitFinalized waits for finalize of lr as long as a stop does.
func (m *Module) awaitFinalized(lr *liveRun) {
	select {
	case <-lr.finalizedCh:
	case <-time.After(2 * m.rt.waitDelay):
	}
}

// holdStop makes a stop that replaced the engine's own stop of lr (takeStop) hold, and does nothing for
// any other stop. A stop that cannot be recorded now is answered with why, and is not lost: the
// settlement worker records it (settleDeferredStop), and the engine does not start the session before
// that (heldStop). The caller holds the run's lock.
func (m *Module) holdStop(ctx context.Context, lr *liveRun) error {
	stop, ok := lr.replacedStop()
	if !ok {
		return nil
	}
	if err := m.recordStop(withRevocation(ctx, stop.revoked), lr, stop); err != nil {
		m.deferSettlement(deferredSettlement{tenant: lr.tenant, runRef: lr.runRef, ended: lr})
		return err
	}
	if m.rt.awaitsSettlement(lr) {
		m.clearDeferredSettlement(lr.tenant, lr.runRef)
	}
	return nil
}

// recordStop is holdStop's write. finalize may have taken the engine's reason before the stop came, and
// that reason would start the session again. A row that has the end says who stopped it instead; one
// that does not have it yet gets the end from here. While finalize still runs nobody can say which of
// the two it writes.
func (m *Module) recordStop(ctx context.Context, lr *liveRun, stop askedStop) error {
	select {
	case <-lr.finalizedCh:
	default:
		return conflictErr("the session is still ending; the server keeps your stop and records it when the session has ended")
	}
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	if runMissing(err) {
		return nil // somebody deleted the session: nothing can start it again
	}
	if err != nil {
		return err
	}
	switch {
	case lr.ended(model.ID(rec.String(colRuntimeLaunchID))):
		reason := stop.reason
		if reason == "" {
			reason = stopReasonOf(rec.String(colRunLauncherUserID), stop.actor)
		}
		_, settleErr := m.reconcileTerminal(ctx, lr.tenant, lr.runRef, rec, stop.actor, stop.actorKind, reason)
		if settleErr == nil {
			m.stopAgentsBelow(ctx, lr.tenant, lr.runRef)
			return nil
		}
		// The settlement worker may have written it first.
		if rec, err = m.loadRun(ctx, lr.tenant, lr.runRef); err != nil || rec.String(colState) != stateStopped {
			return errors.Join(settleErr, err)
		}
	case activityRunState(rec.String(colState)):
		return conflictErr("this launch is no longer the runtime's registered owner of the session")
	}
	if rec.String(colState) != stateStopped || !endedByTheEngine(rec.String(colReason)) {
		return nil
	}
	return m.cancelEngineResume(ctx, lr.tenant, lr.runRef, stop.actor, stop.actorKind, stop.reason, rec)
}

// heldStop reports whether somebody stopped the run's last launch here after the engine had stopped it by
// itself, and records that stop when the row does not have it yet: the engine does not start such a run
// again, whatever its row says. The caller holds the run's lock.
func (m *Module) heldStop(ctx context.Context, tenant model.TenantID, runRef string) (bool, error) {
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return false, nil
	}
	if _, ok := lr.replacedStop(); !ok {
		return false, nil
	}
	return true, m.holdStop(ctx, lr)
}

// cancelEngineResume makes a stop of a run that waits for the engine's own resume (stopped
// with the engine's reason) hold: the stop is recorded and becomes the run's reason, so the
// resume after a restart (resumeEngineStoppedRuns), which reads the reason again under this
// run's lock, leaves the run stopped and starts no process with its secrets. Without it the
// stop changed nothing, and a Stop that came before that resume reached the run was undone
// by it. A run stopped for any other reason is left as it is.
//
// The process a crashed engine left behind (engineDiedDetail: its exit was never observed)
// may still run with the run's secrets in its environment, and no handle of this engine
// reaches it. So the stop first ends it and confirms it gone, as the engine's resume does
// (endLeftProcess, strictly: a run with no recorded identity of its launch, such as a
// container's, is never taken as gone), and reports success only then. When it cannot be confirmed, the stop
// still cancels the resume, with leftProcessUnconfirmedReason, and answers 409: a later Stop
// tries again, and so does the recovery of every later start (endUnconfirmedStops).
func (m *Module) cancelEngineResume(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind, detail string, rec model.Record) error {
	m.stopResumeApprovalWatcher(tenant, runRef)
	reason := rec.String(colReason)
	if rec.String(colState) != stateStopped || (!endedByTheEngine(reason) && reason != leftProcessUnconfirmedReason) {
		if rec.String(colState) == stateStopped && strings.HasPrefix(reason, endUnrecordedDetail) {
			// Nobody knew then what ended it, so nobody told the sessions its agent started. This is a stop.
			m.stopAgentsBelow(ctx, tenant, runRef)
		}
		if (rec.String(colState) == stateStopped || rec.String(colState) == stateFailed) && rec.String(colRunResumeApprovalRef) != "" {
			_, err := m.transition(ctx, tenant, runRef, transitionInput{
				event:      "resume_cancelled", //nolint:misspell // stored value, kept for compatibility
				actor:      actor,
				actorKind:  actorKind,
				detail:     reason,
				keepReason: rec.String(colState) == stateFailed,
				mutate: func(record model.Record) {
					record[colRunResumeApprovalRef] = nil
					record[colRunPendingSwitch] = nil
				},
			})
			return err
		}
		return nil
	}
	if detail == "" {
		detail = stopReasonOf(rec.String(colRunLauncherUserID), actor)
	}
	gone, err := m.endLeftProcess(ctx, tenant, runRef, true)
	if err == nil && gone {
		_, err = m.transition(ctx, tenant, runRef, transitionInput{
			event: "resume_cancelled", actor: actor, actorKind: actorKind, detail: detail, //nolint:misspell // stored value, kept for compatibility
			mutate: func(record model.Record) {
				record[colRunResumeApprovalRef] = nil
				record[colRunPendingSwitch] = nil
			},
		})
		if err == nil {
			m.stopAgentsBelow(ctx, tenant, runRef)
		}
		return err
	}
	if reason != leftProcessUnconfirmedReason {
		if _, cancelErr := m.transition(ctx, tenant, runRef, transitionInput{
			event: "resume_cancelled", actor: actor, actorKind: actorKind, detail: leftProcessUnconfirmedReason, //nolint:misspell // stored value, kept for compatibility
			mutate: func(record model.Record) {
				record[colRunResumeApprovalRef] = nil
				record[colRunPendingSwitch] = nil
			},
		}); cancelErr != nil {
			return errors.Join(err, cancelErr)
		}
		m.stopAgentsBelow(ctx, tenant, runRef)
	}
	if err != nil {
		return err
	}
	return conflictErr("session is stopped and will not resume, but the process the stopped engine left running could not be confirmed ended; stop again to retry")
}

// leftProcessUnconfirmedReason is the reason of a run a person stopped while the process a
// crashed engine left behind could not be confirmed ended: it is not the engine's, so the
// run never resumes by itself, and the recovery of every start lists it to end that process.
const leftProcessUnconfirmedReason = "stopped; the process the stopped engine left running is not yet confirmed ended"

// stopEffectOutcome says how the wait for the bridge's finalize ended. The three
// are kept apart because their callers answer differently: a canceled wait is
// the caller's own lifetime ending and is reported as such, a timed-out wait is
// an honest "the row has not settled yet", and a finalized one is the ordinary
// path.
type stopEffectOutcome uint8

const (
	stopEffectFinalized stopEffectOutcome = iota
	stopEffectCanceled
	stopEffectTimedOut
)

// stopLiveEffect is the EXTERNAL-EFFECT half of a terminal stop, extracted
// verbatim so the legacy operator route and the managed Stop cross the process
// boundary through the same code rather than through two that agree today.
//
// It performs no authority check of its own: every caller proves its authority
// BEFORE calling, and the split is what lets each keep its own taxonomy for a
// pre-effect refusal while sharing the effect itself.
//
// revoke creates the context the credential revocation runs under. The legacy
// path passes its own context back unchanged; the managed Stop passes a bounded
// phase (managed_stop_revocation.go).
func (m *Module) stopLiveEffect(
	ctx context.Context,
	lr *liveRun,
	reason, actor, actorKind string,
	revoke revocationPhase,
) (stopEffectOutcome, error, error) {
	callerGone := ctx.Done()
	if lr.takeStop(ctx, reason, actor, actorKind) {
		callerGone = nil // the engine would start the session again: the caller still has to hold the stop
	}
	callErr := m.endSessionCalls(lr, "")
	if lr.session != nil {
		// The BOUNDED graceful half of a terminal stop: cancel an in-flight provider
		// turn and release the conversation, then tear the process group down. It is
		// bounded on purpose — a provider that will not answer must not be able to
		// postpone a stop, and the teardown below does not depend on it.
		sctx, cancelShutdown := context.WithTimeout(context.WithoutCancel(ctx), m.rt.waitDelay)
		lr.session.Shutdown(sctx)
		cancelShutdown()
	}
	stopErr := errors.Join(callErr, secretSafeCredentialError("session process stop", lr.stopProcess(ctx)))
	rctx, cancelRevoke := revoke()
	revokeErr := m.revokeLiveRuntimeCredentials(rctx, lr)
	// The revocation phase ends HERE. The finalize wait below is a separate stage
	// with its own bound, and a bounded phase must not keep its deadline armed
	// across it.
	cancelRevoke()
	select {
	case <-lr.finalizedCh:
		return stopEffectFinalized, stopErr, revokeErr
	case <-callerGone:
		return stopEffectCanceled, stopErr, revokeErr
	case <-time.After(2 * m.rt.waitDelay):
		// finalize is taking too long; return the current state honestly.
		return stopEffectTimedOut, stopErr, revokeErr
	}
}

// interruptRun cancels the ACTIVE provider turn of a live driver-backed run and
// LEAVES THE PROCESS RUNNING.
//
// It is a different control from stop, not a softer one. Stop is terminal: it
// ends the turn, the process group and the run. Interrupt ends the turn the model
// is executing and hands the same owned child back, ready for the next input —
// which is the only way an operator can say "not that" without paying for a new
// process, a new conversation and a new claim generation.
//
// It carries the SAME controls as every other governed run control: the run must
// be this runtime's live handle (ownership), the ledger writes are guarded by the
// launch generation so a superseded incarnation cannot interrupt its successor
// (claim/fence), and both the request and the outcome are recorded (audit).
func (m *Module) interruptRun(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string) (runDTO, error) {
	// Serialize lifecycle controls under the supplied operation lifetime.
	markInterruptStage(ctx, "operation_lock")
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	defer release()
	markInterruptStage(ctx, "authorization")
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
		return runDTO{}, err
	}
	dto, _, err := m.interruptRunLoaded(ctx, tenant, runRef, actor, actorKind, rec)
	return dto, err
}

// interruptRunLoaded reports whether it crossed the external-effect boundary
// while its caller holds the per-run operation lock. It is the exact counterpart
// of stopRunLoaded and exists for the same reason: keeping the control-plane
// SELECTION outside this body lets the legacy route keep its error taxonomy while
// InterruptForWork tells a pre-effect refusal apart from an uncertain attempt.
//
// Everything before interruptDriverTurn is pre-effect, INCLUDING the 'interrupting'
// ledger write: it is a durable record of an intention, not a frame on the child's
// stdin, so a failure there leaves the provider turn exactly as it was.
func (m *Module) interruptRunLoaded(
	ctx context.Context,
	tenant model.TenantID,
	runRef, actor, actorKind string,
	rec model.Record,
) (runDTO, bool, error) {
	return m.interruptRunLoadedWithReason(ctx, tenant, runRef, actor, actorKind, "", rec)
}

func (m *Module) interruptRunLoadedWithReason(ctx context.Context, tenant model.TenantID,
	runRef, actor, actorKind, reason string, rec model.Record,
) (runDTO, bool, error) {
	if rec.String(colState) != stateRunning {
		return runDTO{}, false, conflictErr("session is not running (state=" + rec.String(colState) + ")")
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		// A row this runtime does not supervise is not a process it can interrupt.
		// Saying so is the answer; pretending otherwise would report a turn as
		// canceled while it continued somewhere else.
		return runDTO{}, false, conflictErr("session is not supervised by this runtime")
	}
	// Claude Code has no protocol driver session, but its stream-json stdin takes
	// control requests: a turn is interrupted the way the Agent SDK does it.
	// A run with no profile driver recorded is a Claude run (launchDriverKey).
	claudeTurn := claudeFrameRun(lr, rec)
	if lr.session == nil && !claudeTurn {
		// And it never becomes a stop. A provider with no turn interruption is
		// told so; ending the process instead would answer "cancel this turn" by
		// destroying the conversation, the child and the claim generation — the one
		// outcome an interrupt exists to avoid.
		return runDTO{}, false, conflictErr("this session's provider has no turn interruption; stop it instead")
	}
	// The ledger writes now carry the launch's own claim, so the audit of an
	// interrupt is itself fenced: a superseded launch cannot even record that it
	// asked. interruptDriverTurn re-proves the same authority immediately before
	// the frame crosses to the child.
	markInterruptStage(ctx, "transition")
	if _, err := m.transition(ctx, tenant, runRef, transitionInput{
		event: "interrupting", actor: actor, actorKind: actorKind,
		detail: interruptionDetail("provider turn interruption requested", reason),
		lease:  lr.claim, guard: guardRuntimeLaunch(lr.launchID),
	}); err != nil {
		return runDTO{}, false, err
	}
	interrupt := m.interruptDriverTurn
	if claudeTurn {
		interrupt = m.interruptClaudeTurn
	}
	attempted, err := interrupt(ctx, lr)
	if err != nil {
		return runDTO{}, attempted, err
	}
	markInterruptStage(ctx, "transition")
	if _, err := m.transition(ctx, tenant, runRef, transitionInput{
		event: "interrupted", actor: actor, actorKind: actorKind,
		detail: interruptionDetail("provider turn interrupted; the owned process stays live", reason),
		lease:  lr.claim, guard: guardRuntimeLaunch(lr.launchID),
	}); err != nil {
		return runDTO{}, true, err
	}
	if actorKind != "" && actorKind != model.ActorUser {
		msg := "Turn interrupted."
		switch actorKind {
		case model.ActorAgent:
			msg = "Turn interrupted by another session."
		case model.ActorSystem:
			msg = "Turn interrupted by the system."
		}
		notice, _ := json.Marshal(struct {
			Type      string `json:"type"`
			Code      string `json:"code"`
			ActorKind string `json:"actor_kind"`
			Actor     string `json:"actor,omitempty"`
			Message   string `json:"message"`
		}{"olivares_notice", "turn_interrupted", actorKind, actor, msg})
		m.publishRuntimeOutput(lr, streamStdout, lr.redact.apply(notice), m.now())
	}
	markInterruptStage(ctx, "read_state")
	dto, err := m.getRun(ctx, tenant, runRef)
	return dto, true, err
}

// sendTextInput routes one operator turn to a driver-backed run. The driver
// encodes it as that provider's own turn method: a start when the conversation is
// idle, a steer when a turn is already in flight.
//
// It takes the per-run operation lock, like every other control that reaches the
// child. Input used to be the exception, and the exception was the hole: a turn
// could be written into a process that stop was already tearing down, and neither
// side knew about the other.
func (m *Module) sendTextInput(ctx context.Context, tenant model.TenantID, runRef, text string) error {
	_, err := m.sendTextInputAttempt(ctx, tenant, runRef, text, true)
	return err
}

// sendTextInputAttempt is sendTextInput that also reports whether the input CROSSED to
// the child, the one fact a caller needs to decide whether a refused message may be put
// back (the message queue, run_queue.go).
func (m *Module) sendTextInputAttempt(ctx context.Context, tenant model.TenantID, runRef, text string, expandMentions bool) (bool, error) {
	if err := m.awaitLaunch(ctx, tenant, runRef); err != nil {
		return false, err
	}
	// serialize with stop/resume/interrupt; a caller that is gone does not wait for it
	release, err := m.rt.lockRunContext(ctx, liveKey(tenant, runRef))
	if err != nil {
		return false, err
	}
	defer release()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return false, err
	}
	if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
		return false, err
	}
	if rec.String(colState) == stateStopped {
		wokeRec, werr := m.wakeStoppedRunForInputLocked(ctx, tenant, runRef, rec, text, nil, nil)
		if werr != nil {
			return false, werr
		}
		rec = wokeRec
	}
	if expandMentions {
		text, err = m.expandDocumentMentions(ctx, tenant, rec, text)
		if err != nil {
			return false, err
		}
	}
	attempted, err := m.sendTextInputLoaded(ctx, tenant, runRef, text, nil, rec)
	if err != nil {
		return attempted, err
	}
	m.answerDenialBreach(tenant, runRef)
	return true, nil
}

// sendImageInput is sendTextInput for a message that carries images: the same lock,
// the same checks, and the images delivered natively by the run's tool.
func (m *Module) sendImageInput(ctx context.Context, tenant model.TenantID, runRef, text string, images []turnImage) error {
	_, err := m.sendImageInputAttempt(ctx, tenant, runRef, text, images)
	return err
}

// sendImageInputAttempt is sendImageInput that also reports whether the input CROSSED to
// the child, so a queued message refused before bytes cross is put back cleanly.
func (m *Module) sendImageInputAttempt(ctx context.Context, tenant model.TenantID, runRef, text string, images []turnImage) (bool, error) {
	if err := m.awaitLaunch(ctx, tenant, runRef); err != nil {
		return false, err
	}
	release, err := m.rt.lockRunContext(ctx, liveKey(tenant, runRef))
	if err != nil {
		return false, err
	}
	defer release()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return false, err
	}
	if why := imageRefusal(rec); why != "" {
		return false, &runErr{http.StatusUnprocessableEntity, why}
	}
	if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
		return false, err
	}
	if rec.String(colState) == stateStopped {
		wokeRec, werr := m.wakeStoppedRunForInputLocked(ctx, tenant, runRef, rec, text, images, nil)
		if werr != nil {
			return false, werr
		}
		rec = wokeRec
	}
	attempted, err := m.sendTextInputLoaded(ctx, tenant, runRef, text, images, rec)
	if err != nil {
		return attempted, err
	}
	m.answerDenialBreach(tenant, runRef)
	return true, nil
}

// sendTextInputLoaded is the shared body of the operator and work-fenced text
// routes. It reports whether the input CROSSED to the child, which is the only
// honest input to a durable ambiguity record: a refusal above the driver wrote
// nothing, a failure after the frame went out may have done anything.
//
// The caller holds the per-run operation lock.
func (m *Module) sendTextInputLoaded(
	ctx context.Context,
	tenant model.TenantID,
	runRef, text string,
	images []turnImage,
	rec model.Record,
) (bool, error) {
	if err := m.refuseInputInLostFolder(ctx, tenant, runRef, rec); err != nil {
		return false, err
	}
	if err := m.admitInstruction(ctx, tenant, runRef, rec); err != nil {
		return false, err
	}
	if _, scheduled := ctx.Value(limitResumeKey{}).(limitResumeAttempt); !scheduled {
		if err := m.cancelLimitResumeForInput(ctx, tenant, runRef); err != nil {
			return false, err
		}
	}
	// The id of this input: its turn's checkpoint and its message in the conversation
	// both carry it (run_checkpoints.go).
	inputID := model.NewID().String()
	if line, ok := claudeTextTurn(rec, text, images, inputID); ok {
		if lr, live := m.rt.getLive(tenant, runRef); live && lr.session == nil {
			// Compacted before the image echo is queued, so the echo meets this turn.
			m.compactIfIdle(ctx, tenant, runRef, rec)
			var echo *imageTurn
			if len(images) > 0 {
				echo = lr.imageEcho.queue(text, inputID, images)
			}
			attempted, err := m.sendInputNow(ctx, tenant, runRef, line, rec)
			if echo != nil && (!attempted || err != nil) {
				lr.imageEcho.drop(echo)
			}
			return attempted, err
		}
	}
	lr, err := m.textInputLive(tenant, runRef, rec)
	if err != nil {
		return false, err
	}
	// Raw Claude turns take their checkpoint in sendInputAdmitted; drivers take it here. The
	// checkpoint is always told whether the tool took the message, even on a panic: a
	// delayed one waits for that answer.
	keep := m.beginCheckpoint(ctx, tenant, runRef, text, inputID, rec)
	returned, delivered := false, false
	defer func() { keep(keepOutcomeOf(returned, delivered)) }()
	attempted, err := m.driverInputImages(ctx, lr, text, images, inputID)
	returned, delivered = true, attempted && err == nil
	return attempted, err
}

// claudeCompactCommand is Claude Code's own command that summarizes the conversation so
// far into a shorter context; sent as a user turn, the tool runs it as a command.
const claudeCompactCommand = "/compact"

// compactIfIdle sends Claude Code's own /compact as the turn before the next one when the
// session has been idle past its profile's window (idleCompactDue). A compaction that
// fails is logged and the person's turn still goes.
func (m *Module) compactIfIdle(ctx context.Context, tenant model.TenantID, runRef string, rec model.Record) {
	lr, live := m.rt.getLive(tenant, runRef)
	if !live || lr.session != nil || !m.idleCompactDue(lr) {
		return
	}
	compact, ok := claudeTextTurn(rec, claudeCompactCommand, nil, model.NewID().String())
	if !ok {
		return
	}
	if _, err := m.sendInputNow(ctx, tenant, runRef, compact, rec); err != nil {
		m.warnf("sessions: the idle session could not be compacted before its turn", "run_ref", runRef, "error", redactErr(err))
	}
}

// idleCompactTurn says a raw line is a person's turn, the turn the idle window acts on:
// a user message whose content is text or images, never a tool's result (the tool's own
// turn going on) and never the person's own /compact.
func idleCompactTurn(line []byte) bool {
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &frame) != nil || frame.Type != "user" {
		return false
	}
	var text string
	if json.Unmarshal(frame.Message.Content, &text) == nil {
		return strings.TrimSpace(text) != claudeCompactCommand
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(frame.Message.Content, &blocks) != nil || len(blocks) == 0 {
		return false
	}
	for _, b := range blocks {
		if b.Type == "tool_result" {
			return false
		}
	}
	return len(blocks) > 1 || blocks[0].Type != "text" || strings.TrimSpace(blocks[0].Text) != claudeCompactCommand
}

// idleCompactDue says the run's profile declared an idle window and the run has had no
// input or output for longer than it (lastIOAt, runtime_idle_policy.go). A run that has
// had no I/O yet is not idle: nothing has been said that a compaction could shorten.
func (m *Module) idleCompactDue(lr *liveRun) bool {
	lr.mu.Lock()
	last, window := lr.lastIOAt, lr.idleCompactAfter
	lr.mu.Unlock()
	return window > 0 && !last.IsZero() && m.now().Sub(last) > window
}

// claudeTextTurn is text as the one user-message line a Claude Code stream-json
// child reads. Claude Code has no protocol driver, so the frame is encoded here,
// never taken from the caller: JSON escapes every newline, so the text stays one
// turn. A run with no profile driver recorded is a Claude run (launchDriverKey).
//
// Images go in as image content blocks ahead of the text, the shape Claude Code
// passes on to the API unchanged (measured on 2.1.299 against a stub API).
//
// The input id goes in as the message's uuid, which Claude Code keeps in its replay of
// the message (stampReplayInput names it input_id there).
func claudeTextTurn(rec model.Record, text string, images []turnImage, inputID string) ([]byte, bool) {
	driver := rec.String(colRunProfileDriver)
	if Transport(rec.String(colTransport)) != TransportStreamJSON || (driver != "" && driver != providerDriverClaude) {
		return nil, false
	}
	var content any = text
	if len(images) > 0 {
		blocks := make([]map[string]any, 0, len(images)+1)
		for _, img := range images {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{
				"type": "base64", "media_type": img.MediaType, "data": base64.StdEncoding.EncodeToString(img.Data),
			}})
		}
		if strings.TrimSpace(text) != "" {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		content = blocks
	}
	frame := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}
	if inputID != "" {
		frame["uuid"] = inputID
	}
	line, err := json.Marshal(frame)
	return line, err == nil
}

// notLiveErr refuses input for a session whose record says that it runs and that this server does not
// hold. While a server that has just begun to lead still takes over, the record is the one of the
// server before it, and the session goes on here in a moment: the answer says when to ask again.
func (m *Module) notLiveErr(rec model.Record) error {
	if err := m.rt.leads.refusal(); err != nil {
		return err
	}
	return conflictErr("session is not live (state=" + rec.String(colState) + ")")
}

func (m *Module) textInputLive(tenant model.TenantID, runRef string, rec model.Record) (*liveRun, error) {
	if rec.String(colState) != stateRunning {
		return nil, conflictErr("session is not running (state=" + rec.String(colState) + ")")
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return nil, m.notLiveErr(rec)
	}
	if lr.session == nil {
		return nil, badRequest("this session is not driven by a provider protocol driver: send line or message")
	}
	return lr, nil
}

// cleanupRun releases a stopped session: it blocks resume (clears the Claude
// session id), REMOVES the session's own workspace directory when this plane
// created one, and marks the row cleaned.
//
// The PHYSICAL transcript purge in the provider's own configuration home
// (~/.claude) remains a documented best-effort gap: this plane does not own that
// directory. What it does own is the per-run directory it created under its own
// root, so release purges THAT and says which of the
// two happened in the ledger detail. A session that ran in a REGISTERED
// workspace keeps every byte, and the reason it does is the ROW, not the path:
// removeOwnRunWorkspaceDir reads the ownership fact this module recorded when it
// created the directory, and refuses everything it cannot prove is its own — and
// then refuses again when the tenant's registry claims that directory or
// anything inside it, because the removal is recursive and a directory this
// module created can have been registered as a workspace since, at its own path
// or at a project the operator made within it.
func (m *Module) cleanupRun(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string) (runDTO, error) {
	return m.cleanupRunWith(ctx, tenant, runRef, actor, actorKind, cleanupOptions{})
}

func releasedFolderHeldErr() error {
	return &codedRunErr{&runErr{http.StatusLocked, "this session's folder (or an overlapping folder) is under a legal hold; it cannot be released until the hold is released"}, "legal_hold"}
}

// guardReleasedPath refuses the release of a session whose directory dir ("" for none) a legal
// hold covers.
func (m *Module) guardReleasedPath(ctx context.Context, tenant model.TenantID, dir string) error {
	held, err := m.PathUnderLegalHold(ctx, tenant, dir)
	if err == nil && held {
		return releasedFolderHeldErr()
	}
	return err
}

// cleanupRunWith is cleanupRun with the choices a release can carry
// (runtime_worktree.go, cleanupOptions).
func (m *Module) cleanupRunWith(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string, opts cleanupOptions) (runDTO, error) {
	// serialize with resume/stop/delete on this run; a caller that is gone does not wait for it
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	defer release()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	state := rec.String(colState)
	if state != stateStopped && state != stateFailed && state != stateDeclined && state != stateExpired {
		return runDTO{}, conflictErr("session must be stopped/failed to clean up (state=" + state + ")")
	}
	if err := m.refuseUncollectedProcess(tenant, runRef, state, "cleanup"); err != nil {
		return runDTO{}, err
	}
	// A legal hold over the session, its launcher, its agent, its registered folder or the
	// tenant keeps its worktree, workspace directory, checkpoints and resume linkage. It is
	// asked under the store's disposition barrier before anything is revoked or removed.
	var updated model.Record
	err = m.underLegalHolds(ctx, tenant, "session-cleanup", func(ctx context.Context) error {
		if err := m.guardRunDestructionHold(ctx, tenant, runRef, "the session's stored material",
			"this session's stored material is under a legal hold; it cannot be released until the hold is released"); err != nil {
			return err
		}
		if wsRef := rec.String(colWorkspaceRef); wsRef != "" {
			if err := m.guardFolderHold(ctx, tenant, wsRef); err != nil {
				return err
			}
			ws, werr := m.resolveLaunchWorkspace(ctx, tenant, wsRef)
			if werr != nil {
				if isLegalHoldErr(werr) || isLegalHoldUnavailableErr(werr) {
					return werr
				}
				// The folder does not resolve for another reason (its root moved, a
				// read_only_folders path is away). What its registration says is still asked,
				// and a worktree whose folder cannot be told is never removed.
				folders, ferr := m.recordsFolders(ctx, tenant)
				if ferr != nil {
					return &codedRunErr{&runErr{http.StatusServiceUnavailable, "legal-hold check unavailable; the session's material is kept"}, "legal_hold_unavailable"}
				}
				var wsRoot string
				for _, f := range folders {
					if f.ref == wsRef {
						wsRoot = f.rootReal
						break
					}
				}
				if wsRoot == "" && rec.String(colRunWorktreeBranch) != "" && m.holdGate != nil {
					return &codedRunErr{&runErr{http.StatusServiceUnavailable, "could not verify legal holds for the session's folder; worktree cleanup refused"}, "legal_hold_unavailable"}
				}
				if err := m.guardReleasedPath(ctx, tenant, wsRoot); err != nil {
					return err
				}
			}
			if ws != nil {
				underHold := ws.underHold
				ws.close()
				if underHold {
					return releasedFolderHeldErr()
				}
			}
		}
		if err := m.guardReleasedPath(ctx, tenant, rec.String(colRunWorkspacePath)); err != nil {
			return err
		}
		holdWindow("session-cleanup", "destroy")
		// After collection is confirmed, decide the worktree before revocation:
		// refuse to destroy work until the caller confirms discarding it.
		worktreeDetail, err := m.releaseRunWorktree(ctx, tenant, rec, runRef, opts.DiscardWorktree)
		if err != nil {
			return err
		}
		if err := m.revokeStoredRuntimeCredentials(ctx, tenant, rec); err != nil {
			return err
		}
		m.rt.dropLive(tenant, runRef) // free the ring (the process is already gone)
		detail := "session released (on-disk transcript purge deferred)"
		// The ledger states WHICH of the outcomes happened. "Removed" used to be
		// reported for a directory that was already gone and for a link that was
		// unlinked while its target survived; a release is evidence, and evidence that
		// says the same thing about three different events is worth nothing.
		switch res := m.removeOwnRunWorkspaceDir(ctx, tenant, rec); res.outcome {
		case purgeRemoved:
			detail = "session released (its own workspace directory removed; provider transcript purge deferred)"
		case purgeNothingThere:
			detail = "session released (no directory of its own was there to remove; provider transcript purge deferred)"
		case purgeKept:
			// The bytes are somebody's registered workspace now — the directory itself
			// or something inside it — or this node could not prove it may remove them.
			// Naming the registration, and distinguishing "somebody owns this" from
			// "this node could not finish asking", is the difference between a ledger an
			// operator can act on and one that just stops mentioning the directory.
			switch res.kept {
			case keptRegisteredAtThePath:
				detail = "session released (its workspace directory kept: workspace " + res.heldBy +
					" is registered at that path; provider transcript purge deferred)"
			case keptRegisteredInside:
				detail = "session released (its workspace directory kept: workspace " + res.heldBy +
					" is registered inside it; provider transcript purge deferred)"
			case keptRegistryUnreadable:
				detail = "session released (nothing was removed: this node could not read the workspace " +
					"registry, so what is registered there is unknown; provider transcript purge deferred)"
			case keptRegistryUnbounded:
				detail = "session released (nothing was removed: this tenant has more registered " +
					"workspaces than a release reads, so none registered inside that directory could be " +
					"ruled out; provider transcript purge deferred)"
			default:
				detail = "session released (nothing was removed: this node could not prove the directory " +
					"is one it created; provider transcript purge deferred)"
			}
		}
		if worktreeDetail != "" {
			detail += "; " + worktreeDetail
		}
		updated, err = m.transition(ctx, tenant, runRef, transitionInput{
			event: "cleaned", toState: stateCleaned,
			detail: detail,
			actor:  actor, actorKind: actorKind,
			mutate: func(rec model.Record) { rec[colClaudeSessionID] = nil },
		})
		if err != nil {
			return err
		}
		// A released session leaves every pinned group and drops every snooze
		// and done mark. The release has committed, so a failure here must not
		// be reported as a failed release: the read paths refuse to mark a cleaned run
		// anyway (decorateRunPin, decorateRunMark), which makes a row left behind
		// invisible, not wrong.
		// Detached from the caller's cancellation, and bounded: the tenant's holds wait for this destruction.
		dropCtx, cancelDrop := context.WithTimeout(context.WithoutCancel(ctx), detachedStoreWriteBound)
		defer cancelDrop()
		if err := m.Data.Mutate(dropCtx, tenant, func(sc store.Scope) error {
			return dropPersonalRunState(dropCtx, sc, runRef)
		}); err != nil {
			m.warnf("sessions: the pins and marks of a released session were not removed", "run_ref", runRef, "error", err)
		}
		m.removeCheckpoints(tenant, runRef) // copies of its files (run_checkpoints.go)
		return nil
	})
	if err != nil {
		return runDTO{}, err
	}
	return m.toRunDTO(updated), nil
}

// deleteRun removes a cleaned session's row. The append-only run_event ledger is
// immutable and is intentionally NOT deleted — it remains as permanent evidence.
func (m *Module) deleteRun(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string) error {
	_, err := m.deleteRunLeaving(ctx, tenant, runRef, actor, actorKind)
	return err
}

// deleteRunLeaving is deleteRun, answering the home of its own the session's tool kept its files
// in when the deletion left it on disk (retireSessionHome), or nil.
func (m *Module) deleteRunLeaving(ctx context.Context, tenant model.TenantID, runRef, actor, actorKind string) (*SessionHomeLeft, error) {
	// serialize with resume/stop/cleanup on this run; a caller that is gone does not wait for it
	release, err := m.lockRunControl(ctx, tenant, runRef)
	if err != nil {
		return nil, err
	}
	defer release()
	// A legal hold over the session, the person who launched it or the agent it ran for
	// keeps its record. It is asked under the store's disposition barrier, before
	// anything is written: a hold answered active before the record's delete commits keeps it.
	var claimSID string
	var left *SessionHomeLeft
	err = m.underLegalHolds(ctx, tenant, "session-rm", func(ctx context.Context) error {
		if err := m.guardRunRecordHold(ctx, tenant, runRef); err != nil {
			return err
		}
		holdWindow("session-rm", "destroy")
		// Whose its conversation is stays recorded after the row is gone: the aliases bound for
		// this run that name nobody yet take its launcher first (provider_alias.go). They carry
		// no workspace lineage, which a workspace-confined caller's scope refuses, so the engine
		// writes them in a transaction of its own, as it removes the live rows below; the route
		// already proved the caller may remove this run, and a stamp without the removal that
		// follows changes nothing anyone reads differently.
		// Detached from the caller, and bounded: the tenant's holds wait for this destruction.
		keep, cancelKeep := context.WithTimeout(api.DetachRequestContext(context.WithoutCancel(ctx)), detachedStoreWriteBound)
		defer cancelKeep()
		var found model.Record
		if err := m.Data.Mutate(keep, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(keep, repo, runRef)
			if err != nil {
				return err
			}
			found = rec
			return keepAliasLaunchers(keep, sc, rec)
		}); err != nil {
			return err
		}
		// The home of its own its tool kept its files in goes before the row, when it had one
		// (shared_profile_home_session.go). A home that cannot be proven or removed is left: the
		// session is removed all the same, the answer says what was left and why, and the record of
		// the removal names it for the administrator, since nothing else finds it once the row is
		// gone. The sealed tool-files account is removed only when no unmasked files remain on disk
		// (its own home was retired cleanly and no live session holds it); when files remain on disk
		// (a shared home, or a left-behind session home), the account stays intact for backups,
		// finishPendingRuns, and crash recovery, and only an explicit tenant-admin give-up-mask can
		// give it up (tool_files_giveup.go). Asked only of a session the removal below accepts; the
		// run's control is held meanwhile.
		if m.refuseRunDelete(tenant, runRef, found) == nil {
			left = m.retireSessionHome(context.WithoutCancel(ctx), tenant, found)
			m.cleanDeletedRunMask(context.WithoutCancel(ctx), tenant, runRef, found, left)
		}
		err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			// Re-read and re-validate the precondition INSIDE the mutation (no TOCTOU).
			rec, err := findRunRec(ctx, repo, runRef)
			if err != nil {
				return err
			}
			if err := m.refuseRunDelete(tenant, runRef, rec); err != nil {
				return err
			}
			id, perr := model.ParseID(rec.String(model.ColID))
			if perr != nil {
				return badRequest("malformed run id")
			}
			if err := repo.Delete(ctx, id); err != nil {
				return err
			}
			claimSID = rec.String(colRunClaimSID)
			// The delete is in the ledger, in the same transaction: the record
			// goes, the act of removing it stays.
			meta := map[string]any{"run_ref": runRef}
			if left != nil {
				meta["home_left"], meta["home_left_reason"] = left.Path, left.Reason
			}
			if _, err := sc.Audit().Append(ctx, model.AuditDraft{
				Actor: actor, ActorKind: actorKind,
				Action: "sessions.run.deleted", TargetKind: runKind, TargetID: id,
				Meta: meta,
			}); err != nil {
				return err
			}
			// A deleted session leaves no pin or mark rows behind — same transaction as
			// the delete itself.
			if err := dropRunRows(ctx, sc, runTurnKind, runRef); err != nil {
				return err
			}
			// Which session started it goes with it (session_delegation.go).
			if err := dropRunRows(ctx, sc, runDelegationKind, runRef); err != nil {
				return err
			}
			return dropPersonalRunState(ctx, sc, runRef)
		})
		if err != nil {
			return err
		}
		// The images attached to its messages go with the session.
		m.removeRunAttachments(tenant, runRef)
		m.removeCheckpoints(tenant, runRef)
		return nil
	})
	if err != nil {
		return nil, err
	}
	// So do the live rows the plane kept for it. Its timelines and legacy rows
	// carry no workspace lineage, which a workspace-confined caller's scope refuses, so the engine removes
	// them in a transaction of its own; the confined lookup above already proved the
	// caller may delete this run. The request's confinement and cancellation end here:
	// the run is gone either way.
	engine := api.DetachRequestContext(context.WithoutCancel(ctx))
	if err := m.Data.Mutate(engine, tenant, func(sc store.Scope) error {
		return dropRunLive(engine, sc, runRef, claimSID)
	}); err != nil {
		if _, held := store.HeldDisposition(err); held {
			// A hold placed after the record's delete committed covers its live rows: the
			// store kept them, as it must.
			m.warnf("sessions: a deleted session's live rows are kept under a legal hold", "run_ref", runRef)
			return left, nil
		}
		m.warnf("sessions: a deleted session's live rows were not removed", "run_ref", runRef, "error", err)
		return left, refusalWithCause(&runErr{http.StatusInternalServerError, "the session was removed, but its live rows could not be; they remain in the live list"}, err)
	}
	return left, nil
}

// refuseRunDelete answers the removal of the stored run rec, of runRef, that may not be removed:
// one not cleaned, one whose process is not collected, one still holding runtime credentials.
func (m *Module) refuseRunDelete(tenant model.TenantID, runRef string, rec model.Record) error {
	if rec.String(colState) != stateCleaned {
		return conflictErr("session must be cleaned before delete (state=" + rec.String(colState) + ")")
	}
	if err := m.refuseUncollectedProcess(tenant, runRef, stateCleaned, "delete"); err != nil {
		return err
	}
	if rec.String(colWorkCredentialID) != "" ||
		rec.String(colCommunicationCredentialID) != "" {
		return conflictErr("session still has runtime credential handles; cleanup/revocation required")
	}
	return nil
}

// sendInput writes one NDJSON line to a live session's stdin.
//
// It takes the per-run operation lock, like every other control that reaches the
// child. Without it a line could be written into a process that stop was already
// tearing down, and neither side would know about the other. The frame is unchanged: this is still one NDJSON line on the Claude
// stream-json child's stdin, refused for a protocol-driven run below.
//
// The lock is taken at this outer entry and nowhere below it. sendInputLoaded is
// called by BOTH this route and InputForWork while each already holds the lock,
// so acquiring it there too would be a second acquisition of a NON-REENTRANT
// mutex on the same key: a self-deadlock in the process that owns the child, not
// a stronger guarantee.
func (m *Module) sendInput(ctx context.Context, tenant model.TenantID, runRef string, line []byte) error {
	// a first turn waits for the session's start (its worktree setup) outside the lock
	if err := m.awaitLaunch(ctx, tenant, runRef); err != nil {
		return err
	}
	// serialize with stop/resume/interrupt; a caller that is gone does not wait for it
	release, err := m.rt.lockRunContext(ctx, liveKey(tenant, runRef))
	if err != nil {
		return err
	}
	defer release()
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return err
	}
	if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
		return err
	}
	if rec.String(colState) == stateStopped {
		wokeRec, werr := m.wakeStoppedRunForInputLocked(ctx, tenant, runRef, rec, inputLineText(line), nil, line)
		if werr != nil {
			return werr
		}
		rec = wokeRec
	}
	if _, err = m.sendInputLoaded(ctx, tenant, runRef, line, rec); err != nil {
		return err
	}
	m.answerDenialBreach(tenant, runRef)
	return nil
}

// skipAutoContinueCutTurnKey suppresses resumeRunLocked's automatic continueCutTurn
// when the caller is immediately sending its own turn (wake-on-message or 1-click
// continue_cut_approval), preventing double-sends and ACP in-flight turn 409 collisions.
type skipAutoContinueCutTurnKey struct{}

func withSkipAutoContinueCutTurn(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipAutoContinueCutTurnKey{}, struct{}{})
}

func skipAutoContinueCutTurnFrom(ctx context.Context) bool {
	_, ok := ctx.Value(skipAutoContinueCutTurnKey{}).(struct{})
	return ok
}

// wakeApprovedPrincipalKey carries the revalidated launcher principal when an async
// wake/switch approval watcher resumes a non-engine-stopped session.
type wakeApprovedPrincipalKey struct{}

func withWakeApprovedPrincipal(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, wakeApprovedPrincipalKey{}, p)
}

func wakeApprovedPrincipalFrom(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(wakeApprovedPrincipalKey{}).(auth.Principal)
	return p, ok
}

// wakeCaller carries the authenticated caller's authority into POST /runs/{ref}/input so
// sending a message to a hibernated or stopped resumable session atomically resumes it
// under the same lockRunContext without weakening any launch, policy, budget, or approval gate.
type wakeCallerKey struct{}

type wakeCaller struct {
	actor           string
	actorKind       string
	agentIdentity   string
	asks            callerAsks
	credential      auth.QueuedCredential
	principalRef    auth.PrincipalRef
	hasPrincipalRef bool
	rawText         string
	attachments     []string
	commandID       string
	woke            *bool
}

func withWakeCaller(ctx context.Context, wc wakeCaller) context.Context {
	return context.WithValue(ctx, wakeCallerKey{}, wc)
}

func wakeCallerFrom(ctx context.Context) (wakeCaller, bool) {
	wc, ok := ctx.Value(wakeCallerKey{}).(wakeCaller)
	return wc, ok
}

// wakeFreshFallbackKey marks the one-shot fallback inside wakeStoppedRunForInputLocked when
// a hibernated session's vendor resume fails: starts a fresh process keeping history
// visible and emits one clear notice line.
type wakeFreshFallbackKey struct{}

func withWakeFreshFallback(ctx context.Context) context.Context {
	return context.WithValue(ctx, wakeFreshFallbackKey{}, struct{}{})
}

func isWakeFreshFallback(ctx context.Context) bool {
	_, ok := ctx.Value(wakeFreshFallbackKey{}).(struct{})
	return ok
}

// wakeApprovalRequiredErr reports that waking a stopped/hibernated session on message
// opened (or already awaits) a human launch approval and stashed the caller's message.
type wakeApprovalRequiredErr struct {
	approvalRef string
	stashed     bool
}

func (e *wakeApprovalRequiredErr) Error() string {
	return "waking this session requires human approval: " + e.approvalRef
}

func (m *Module) hasQueuedMessages(ctx context.Context, tenant model.TenantID, runRef string) bool {
	if m.Data == nil {
		return false
	}
	var has bool
	_ = m.Data.View(ctx, tenant, func(sc store.Scope) error {
		rows, err := queueRows(ctx, sc, runRef)
		has = err == nil && len(rows) > 0
		return err
	})
	return has
}

// wakeStoppedRunForInputLocked atomically resumes a resumable stopped/hibernated session
// under the caller's already-held lockRunContext before delivering their message.
func (m *Module) wakeStoppedRunForInputLocked(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	rec model.Record,
	text string,
	images []turnImage,
	rawLine []byte,
) (model.Record, error) {
	wc, ok := wakeCallerFrom(ctx)
	if !ok {
		return rec, nil
	}
	if Transport(rec.String(colTransport)) == TransportRemoteControl {
		return rec, nil
	}
	// If this stopped run is not resumable (e.g. cost cap reached), leave the existing
	// conflict error intact rather than trying to resume.
	if rec.Int(colRunCostCap) > 0 && (rec.String(colReason) == "run cost cap reached" || rec.String(colReason) == "run cost unavailable") {
		return rec, nil
	}
	// If raw input is invalid (embedded newline or forbidden control_request), reject it
	// BEFORE waking the session so malformed input never spawns a process.
	if len(rawLine) > 0 {
		if bytes.IndexByte(rawLine, '\n') >= 0 || bytes.IndexByte(rawLine, '\r') >= 0 {
			return rec, badRequest("input must be a single line (no embedded newlines)")
		}
		if controlFrame(rawLine) {
			return rec, badRequest(`a JSON input line must be a stream-json user message ({"type":"user",...}): the session's permission mode, model, tools and environment stay as launched`)
		}
	}
	// If a launch resume approval is recorded, inspect its current status instead of
	// blindly stashing forever: pending approvals stash, approved ones proceed straight
	// to resume, and terminal (rejected/canceled/expired) refs are cleared and re-evaluated.
	if pendingRef := rec.String(colRunResumeApprovalRef); pendingRef != "" {
		if reader, hasReader := m.rt.LaunchGate.(LaunchApprovalReader); hasReader {
			if intent, hasIntent := m.lookupPendingResumeIntent(tenant, runRef, pendingRef); hasIntent {
				status, serr := reader.ApprovalStatus(ctx, tenant, intent, pendingRef)
				if serr == nil {
					switch status {
					case "pending":
						if err := m.stashWakeInput(ctx, tenant, rec, wc, text, images); err != nil {
							return rec, err
						}
						m.waitForResumeApproval(ctx, tenant, rec, pendingRef, intent, wc.credential)
						return rec, &wakeApprovalRequiredErr{approvalRef: pendingRef, stashed: true}
					case "approved", "break_glass":
						// Fall through to resumeRunLocked, which honors colRunResumeApprovalRef.
					default:
						// Terminal non-approved status (rejected/canceled/expired/not_found):
						// clear the stale ref while preserving hibernation reason, then re-evaluate.
						updated, cerr := m.transition(ctx, tenant, runRef, transitionInput{
							event:      "resume_cancelled", //nolint:misspell // stored value, kept for compatibility
							actor:      wc.actor,
							actorKind:  wc.actorKind,
							detail:     "cleared terminal resume approval (" + status + ") before re-evaluating wake",
							keepReason: true,
							mutate: func(r model.Record) {
								r[colRunResumeApprovalRef] = nil
								r[colRunPendingSwitch] = nil
							},
						})
						if cerr != nil {
							return rec, cerr
						}
						m.forgetPendingResumeIntent(tenant, runRef)
						rec = updated
					}
				}
			}
		}
	}
	// Enforce full-permission administration check and turn budget BEFORE spawning a process.
	if needsRunAdministration(rec.String(colPermissionMode)) {
		if err := refuseUnrestrictedFor(rec.String(colPermissionMode), wc.asks.runUnrestricted != nil && wc.asks.runUnrestricted()); err != nil {
			return rec, err
		}
	}
	if err := m.refuseTurnOverBudget(ctx, tenant, runRef, rec); err != nil {
		return rec, err
	}
	wasHibernated := isHibernatedRecord(rec)
	// Skip automatic continueCutTurn because the caller's wake message IS the next turn
	// (preventing ACP in-flight turn 409 collisions on cut sessions).
	resumeCtx := withSkipAutoContinueCutTurn(ctx)
	_, err := m.resumeRunLocked(resumeCtx, tenant, runRef, wc.actor, wc.actorKind, wc.agentIdentity, false, wc.asks, "")
	if err != nil {
		if waiting, intent, isWaiting := waitingApprovalFrom(err); isWaiting && waiting.ref != "" {
			if stashErr := m.stashWakeInput(ctx, tenant, rec, wc, text, images); stashErr != nil {
				return rec, stashErr
			}
			m.waitForResumeApproval(ctx, tenant, rec, waiting.ref, intent, wc.credential)
			return rec, &wakeApprovalRequiredErr{approvalRef: waiting.ref, stashed: true}
		}
		// If a hibernated session's vendor resume fails, start a fresh process keeping
		// earlier history visible and emit a one-line notice. Never bypass auth, profile,
		// policy, confinement, secret, or approval refusals.
		if wasHibernated && rec.String(colClaudeSessionID) != "" && isVendorResumeRefusal(err) {
			if _, fallbackErr := m.resumeRunLocked(withWakeFreshFallback(resumeCtx), tenant, runRef, wc.actor, wc.actorKind, wc.agentIdentity, false, wc.asks, ""); fallbackErr != nil {
				return rec, fallbackErr
			}
			if lr, live := m.rt.getLive(tenant, runRef); live {
				notice, _ := json.Marshal(struct {
					Type    string `json:"type"`
					Code    string `json:"code"`
					Message string `json:"message"`
				}{"olivares_notice", "resume_fallback_fresh", "The tool could not resume its previous conversation ID; started a fresh process with the earlier history still visible."})
				m.publishRuntimeOutput(lr, streamStdout, lr.redact.apply(notice), m.now())
			}
			err = nil
		}
		if err != nil {
			return rec, err
		}
	}
	if wc.woke != nil {
		*wc.woke = true
	}
	return m.loadRun(ctx, tenant, runRef)
}

func isVendorResumeRefusal(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "could not resume the stored conversation") ||
		strings.Contains(msg, "does not advertise session") ||
		strings.Contains(msg, "resumed a different conversation")
}

// stashWakeInput persists the caller's message into the session's durable queue when waking
// requires human launch approval so it is delivered automatically once approved and resumed.
// It remembers the caller's PrincipalRef for authorizeQueuedDispatch, enforces command_id
// idempotency, keeps unexpanded raw text for document attachments to avoid double-expansion,
// and returns an honest error whenever stashing cannot succeed.
func (m *Module) stashWakeInput(ctx context.Context, tenant model.TenantID, rec model.Record, wc wakeCaller, text string, images []turnImage) error {
	runRef := rec.String(colRunRef)
	// Prefer the caller's unexpanded raw text when present (especially with attachments) so
	// sendQueued expands @mentions and document attachments exactly once at dispatch time.
	stashText := text
	if wc.rawText != "" || len(wc.attachments) > 0 {
		stashText = wc.rawText
	}
	if strings.TrimSpace(stashText) == "" && len(images) == 0 && len(wc.attachments) == 0 {
		return conflictErr("this session requires approval to wake and this input cannot be stashed")
	}
	var refs []attachmentRef
	if len(wc.attachments) > 0 {
		validated, err := m.validateQueuedAttachments(tenant, runRef, rec, wc.attachments)
		if err != nil {
			return err
		}
		refs = validated
	} else if len(images) > 0 {
		for _, img := range images {
			refs = append(refs, img.ref())
		}
	}
	cmd, hasCmd := runCommandFrom(ctx)
	rememberedID := ""
	err := m.runtimeData(ctx).Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runQueueKind)
		if err != nil {
			return err
		}
		if hasCmd {
			dupRows, _, err := repo.List(ctx, model.Query{
				Filters: []model.Filter{eq(colRunQueueRun, runRef), eq(colRunQueueCommand, cmd.key)},
				Limit:   1,
			})
			if err != nil {
				return err
			}
			if len(dupRows) > 0 {
				if dupRows[0].String(colRunQueueDigest) == cmd.digest {
					return nil
				}
				return errCommandReused
			}
		}
		existing, err := queueRows(ctx, sc, runRef)
		if err != nil {
			return err
		}
		if len(existing) >= maxQueuedMessages {
			return conflictErr("the session is awaiting wake approval and its message queue is full")
		}
		nextPos := int64(1)
		if len(existing) > 0 {
			nextPos = existing[len(existing)-1].Int(colRunQueuePos) + 1
		}
		row := model.Record{
			colRunQueueRun:  runRef,
			colRunQueueBy:   wc.actor,
			colRunQueueText: stashText,
			colRunQueuePos:  nextPos,
		}
		if ws := rec.String(colRunAuthzWorkspaceID); ws != "" {
			row[colRunAuthzWorkspaceID] = ws
		}
		if encoded := encodeQueuedAttachments(refs); encoded != "" {
			row[colRunQueueAttachments] = encoded
		}
		if hasCmd {
			row[colRunQueueCommand] = cmd.key
			row[colRunQueueDigest] = cmd.digest
		}
		created, err := repo.Create(ctx, row)
		if err == nil && wc.hasPrincipalRef {
			id := created.String(model.ColID)
			m.rememberQueuedPrincipal(id, wc.principalRef)
			rememberedID = id
		}
		return err
	})
	if err != nil && rememberedID != "" {
		m.forgetQueuedPrincipal(rememberedID)
	}
	return err
}

// sendInputLoaded reports whether Process.Send was invoked after the caller
// selected and authorized the control plane. InputForWork uses that fact to
// distinguish a pre-effect rejection from an uncertain attempted write; the
// legacy route deliberately discards it and preserves its existing taxonomy.
//
// The caller holds the per-run operation lock (both of them do).
func (m *Module) sendInputLoaded(ctx context.Context, tenant model.TenantID, runRef string, line []byte, rec model.Record) (bool, error) {
	if err := m.refuseInputInLostFolder(ctx, tenant, runRef, rec); err != nil {
		return false, err
	}
	if err := m.admitInstruction(ctx, tenant, runRef, rec); err != nil {
		return false, err
	}
	if _, scheduled := ctx.Value(limitResumeKey{}).(limitResumeAttempt); !scheduled {
		if err := m.cancelLimitResumeForInput(ctx, tenant, runRef); err != nil {
			return false, err
		}
	}
	// A person's turn, as the console sends it ({line}), compacts an idle session first.
	if idleCompactTurn(line) {
		m.compactIfIdle(ctx, tenant, runRef, rec)
	}
	return m.sendInputNow(ctx, tenant, runRef, line, rec)
}

// sendInputNow sends line as it is: the run is live, the line is one input, and the
// caller's authority is proved immediately before the I/O. Its callers have asked whether the
// session keeps its folder (refuseInputInLostFolder).
func (m *Module) sendInputNow(ctx context.Context, tenant model.TenantID, runRef string, line []byte, rec model.Record) (bool, error) {
	lr, err := m.rawInputLive(tenant, runRef, line, rec)
	if err != nil {
		return false, err
	}
	// Existing callers still prove durable authority immediately before I/O.
	if err := m.assertRunAuthority(ctx, lr); err != nil {
		return false, err
	}
	return m.sendInputAdmitted(ctx, lr, line, lr.launchID, lr.claim.SID, rec)
}

func (m *Module) rawInputLive(tenant model.TenantID, runRef string, line []byte, rec model.Record) (*liveRun, error) {
	if Transport(rec.String(colTransport)) == TransportRemoteControl {
		return nil, conflictErr("remote-control sessions do not bridge input (I/O is relayed to Anthropic cloud)")
	}
	if rec.String(colState) != stateRunning {
		return nil, conflictErr("session is not running (state=" + rec.String(colState) + ")")
	}
	// One POST = one NDJSON line. Reject embedded newlines so a single governed
	// input action cannot smuggle MULTIPLE stream-json messages onto the child stdin
	// (the {"message": …} path is already newline-free via json.Compact).
	if bytes.IndexByte(line, '\n') >= 0 || bytes.IndexByte(line, '\r') >= 0 {
		return nil, badRequest("input must be a single line (no embedded newlines)")
	}
	// The mode, model, tools and environment are the launch's. A raw line is input
	// to the session, never a control of it.
	if controlFrame(line) {
		return nil, badRequest(`a JSON input line must be a stream-json user message ({"type":"user",...}): the session's permission mode, model, tools and environment stay as launched`)
	}
	lr, ok := m.rt.getLive(tenant, runRef)
	if !ok {
		return nil, m.notLiveErr(rec)
	}
	if lr.session != nil {
		// A driver run never takes a raw line. The child is an owned JSON-RPC peer,
		// so an arbitrary line on its stdin is not "input": it is the whole method
		// surface, approvals included, handed to whoever can reach this route. A turn
		// is expressed as text and encoded by the driver.
		return nil, badRequest("this session is driven by an owned provider protocol: send text, not a raw protocol line")
	}
	return lr, nil
}

// sendInputAdmitted is only the I/O half, after a known successful authority
// transaction under the run lock. It does not authorize; a user message's turn row
// commits before the write: with a checked admission, or in a transaction of its own.
func (m *Module) sendInputAdmitted(ctx context.Context, lr *liveRun, line []byte, launch model.ID, sid string, rec model.Record) (bool, error) {
	if err := m.runtimeInputLiveCurrent(ctx, lr, launch, sid); err != nil {
		return false, err
	}
	delivered, attempted := false, false
	if frame, ok := parseStreamJSON(line); ok && frame.Type == "user" {
		keep := m.beginCheckpoint(ctx, lr.tenant, lr.runRef, inputLineText(line), lineInputID(line), rec)
		defer func() {
			// A panic leaves the delivery unknown: the turn is kept as failed, and the panic
			// goes on.
			if p := recover(); p != nil {
				keep(keepUnknown)
				panic(p)
			}
			keep(keepOutcomeOf(true, delivered))
		}()
		if err := lr.beginSessionTurn(ctx); err != nil {
			return false, err
		}
		var durableTurn model.ID
		defer func() {
			if !delivered {
				m.withdrawSessionInput(lr, attempted)
				// An undelivered frame leaves the queue: a successor admitted behind a
				// running turn must not take this one's result. The row stays open for
				// the process-end pass (a half-written frame breaks stdin).
				lr.forgetDurableTurn(durableTurn)
			}
		}()
		if err := m.runtimeInputLiveCurrent(ctx, lr, launch, sid); err != nil {
			return false, err
		}
		var err error
		if durableTurn, err = m.openRunTurn(ctx, lr, "", "stream-json"); err != nil {
			return false, err
		}
	}
	// From here a failed write is uncertain, so the row stays open, and the attempted
	// withdrawal keeps the turn gate shut (beginSessionTurn): no successor row opens
	// until the provider's result or the process end settles this one.
	attempted = true
	wasInterrupted := false
	if frame, ok := parseStreamJSON(line); ok && frame.Type == "user" {
		wasInterrupted = lr.setTurnInterrupted(false)
	}
	lr.noteIdleActivity(m.now())
	if err := lr.proc.Send(ctx, line); err != nil {
		// A refused input is not accepted input: the confirmed interruption stands,
		// as for a driver run (driverInputAdmitted).
		if wasInterrupted {
			lr.setTurnInterrupted(true)
		}
		// The process may echo launch credentials; only fixed diagnostics escape.
		m.warnf("session input rejected", "run_ref", lr.runRef)
		return true, badRequest("input rejected (the session is not accepting input)")
	}
	delivered = true
	return true, nil
}

// preflightResult carries the governance instructions a passing preflight produces
// for the launch: the PEP environment to inject into the child and whether to
// record the bridged I/O as governed ledger evidence, plus the non-sensitive
// context-policy summary to record in the lifecycle ledger. It also carries the
// non-sensitive governance FACTS the runtime persists on the run for the portal's
// per-session panel: whether PEP env was provisioned, the CRITICAL posture and
// the HITL approval ref.
type preflightResult struct {
	injectEnv            []EnvVar
	contextPolicySummary string
	recordIO             bool
	// pepProvisioned is derived: the gate injected PEP env, so the managed PreToolUse
	// hook can reach the governed PEP (its tool-calls are policed in line). Empty env ⇒
	// the hook is deny-closed per-tool.
	pepProvisioned bool
	critical       bool
	approvalRef    string
}

func pepEnvProvisioned(env []EnvVar) bool {
	for _, e := range env {
		if e.Name == envHookPEPURL {
			return true
		}
	}
	return false
}

// runGovFacts is the non-sensitive governance posture persisted on the run (the per-session panel).
type runGovFacts struct {
	agentRef       string
	pepProvisioned bool
	recordIO       bool
	approvalRef    string
	critical       bool
}

// govFactsFor gathers the run's persisted governance facts from the launch intent
// (agent dimension) and the preflight verdict (PEP/record/CRITICAL/approval).
func govFactsFor(intent LaunchIntent, pr preflightResult) runGovFacts {
	return runGovFacts{
		agentRef:       intent.AgentRef,
		pepProvisioned: pr.pepProvisioned,
		recordIO:       pr.recordIO,
		approvalRef:    pr.approvalRef,
		critical:       pr.critical,
	}
}

// setRunGovFacts writes the governance facts onto a run record. The text refs are set
// UNCONDITIONALLY (empty ⇒ NULL, not skipped) so a RESUME re-deriving the posture clears
// a stale ref — e.g. a run first launched CRITICAL (approval_ref set) then resumed under
// a now-non-critical posture must not keep a dangling approval_ref. Using setIf here
// would leave the old value; the panel must always show the CURRENT posture.
func setRunGovFacts(rec model.Record, gf runGovFacts) {
	setOrNull(rec, colRunAgentRef, gf.agentRef)
	setOrNull(rec, colApprovalRef, gf.approvalRef)
	rec[colPEPProvisioned] = gf.pepProvisioned
	rec[colRecordIO] = gf.recordIO
	rec[colCritical] = gf.critical
}

// setOrNull writes v, or clears the column to NULL when v is empty (so a re-derivation
// can erase a stale value, unlike setIf which leaves it untouched).
func setOrNull(rec model.Record, col, v string) {
	if v == "" {
		rec[col] = nil
		return
	}
	rec[col] = v
}

// preflight runs the deny-closed StopGate (kill-switch) FIRST and the LaunchGate
// (budget, CRITICAL-launch HITL and PEP provisioning) SECOND. The order is
// load-bearing: an emergency stop OUTRANKS every other control, including the
// HITL/break-glass the LaunchGate may open, so
// a stopped estate denies the launch before any approval is opened. Both gates are
// deny-closed when wired (the StopGate treats an unreadable state as stopped; a
// LaunchGate error or Allowed=false blocks). On success it returns the governance
// instructions the runtime applies to the launch.
func (m *Module) preflight(ctx context.Context, tenant model.TenantID, intent LaunchIntent, dims StopDims, driver string) (preflightResult, error) {
	if err := m.preflightStop(ctx, tenant, dims); err != nil {
		return preflightResult{}, err
	}
	dec, err := m.rt.LaunchGate.Authorize(ctx, tenant, intent)
	if err != nil {
		// A gate that ERRORED is not a gate that decided, and the two used to answer
		// the same 403. Deny-closed either way; the classification travels.
		return preflightResult{}, denyClosedErr("launch gate error", err)
	}
	if !dec.Allowed {
		if dec.DeniedStatus == http.StatusAccepted && (dec.ApprovalRef != "" || intent.DryRun) {
			return preflightResult{recordIO: dec.RecordIO || intent.RecordRequested, critical: dec.Critical, approvalRef: dec.ApprovalRef}, &waitingApprovalError{ref: dec.ApprovalRef}
		}
		reason := dec.Reason
		if reason == "" {
			reason = "denied by policy"
		}
		status := dec.DeniedStatus
		if status == 0 {
			status = http.StatusForbidden
		}
		return preflightResult{}, &runErr{status, "launch denied: " + reason}
	}
	if intent.StartedOutside != "" && dec.ApprovalRef == "" {
		// A gate that asked nobody does not decide this one.
		return preflightResult{}, &runErr{http.StatusServiceUnavailable, "launch denied: a session another session starts in a folder that is not its own needs a person's approval, and this server cannot ask for one"}
	}
	if err := validateGateEnv(dec.InjectEnv, driver); err != nil {
		return preflightResult{}, err
	}
	return preflightResult{
		injectEnv:            dec.InjectEnv,
		contextPolicySummary: dec.ContextPolicySummary,
		// The launch gate may only ADD recording, never remove a request for it.
		//
		// The composed gate already ORs its CRITICAL floor over intent.RecordRequested
		// (cmd/olivares/sessiongov.go), so in the product this changes nothing. It matters
		// for the MODULE's own contract: the unwired default gate returns a bare
		// {Allowed:true}, so without this line a template that mandates I/O recording
		// would be accepted on a standalone node and silently not honored.
		//
		// The direction is the whole argument. Turning evidence ON widens nothing, so
		// there is no posture in which a gate needs the power to switch it off; and if one
		// ever did, it would have to say so with a field of its own rather than by
		// omission.
		recordIO:       dec.RecordIO || intent.RecordRequested,
		pepProvisioned: pepEnvProvisioned(dec.InjectEnv),
		critical:       dec.Critical,
		approvalRef:    dec.ApprovalRef,
	}, nil
}

// preflightStop is the kill-switch half of the pre-flight, split out so a caller
// can run it BEFORE anything durable happens. It is deny-closed on both paths: an
// unreadable stop state is treated as stopped, and an active stop refuses.
//
// It is split from preflight because the admission preamble writes (it mints
// identity and takes a claim). A kill-switched estate must write nothing at all, so
// stop has to be consulted before the preamble, not merely before the launch gate.
func (m *Module) preflightStop(ctx context.Context, tenant model.TenantID, dims StopDims) error {
	sd, err := m.rt.StopGate.Check(ctx, tenant, dims)
	if err != nil {
		// Deny-closed is unchanged — an unreadable stop state still refuses. What the
		// caller is told is not: a kill-switch backend that is down is an outage, and
		// a 403 would tell an operator to stop retrying it.
		return denyClosedErr("kill-switch state unreadable; launch denied", err)
	}
	if sd.Stopped {
		return &emergencyStopRefusal{forbiddenErr("emergency stop active (" + sd.StopRef + "); launch denied until a dual-control re-enable")}
	}
	return nil
}

// emergencyStopRefusal is a launch refused because an emergency stop covers it.
type emergencyStopRefusal struct{ *runErr }

func (e *emergencyStopRefusal) Unwrap() error { return e.runErr }

// releaseLaunchClaim gives back a claim the admission preamble took for a launch
// that was then refused. Best-effort and loud on failure: a claim that could not be
// released holds the session until its lease lapses, which is recoverable, but it
// is not something to discover from an operator's complaint.
func (m *Module) releaseLaunchClaim(ctx context.Context, tenant model.TenantID, lease Lease) {
	if lease.SID == "" || lease.Holder == "" {
		return
	}
	if err := m.Release(context.WithoutCancel(ctx), tenant, lease.SID, lease.Holder, lease.Fence); err != nil {
		m.warnf("sessions: could not release the claim of a refused launch",
			"sid", lease.SID, "err", redactErr(err))
	}
}

// maybeMint mints the inference credential for a stream-json launch; for
// remote-control it returns an empty credential (operator-provided OAuth).
func (m *Module) maybeMint(ctx context.Context, tenant model.TenantID, runRef string, transport Transport) (Credential, error) {
	if transport != TransportStreamJSON {
		return Credential{}, nil
	}
	cred, err := m.rt.Creds.Mint(ctx, CredentialRequest{Tenant: tenant, RunRef: runRef, Transport: transport})
	if err != nil {
		// Same rule as the admission preamble: a minting backend that is merely
		// unreachable is not a decision about this launcher.
		return Credential{}, denyClosedErr("inference credential unavailable", err)
	}
	if cred.Expired(m.now()) {
		return Credential{}, forbiddenErr("minted inference credential is already expired (fail-closed)")
	}
	return cred, nil
}

func (m *Module) maybeMintWorkSession(
	ctx context.Context,
	tenant model.TenantID,
	runRef, agentRef string,
	lease Lease,
) (WorkSessionCredential, error) {
	if m.rt.WorkSessionCreds == nil || lease.SID == "" {
		if _, required := ctx.Value(orchestrationLaunchProfileKey{}).(orchestrationLaunchProfile); required {
			return WorkSessionCredential{}, forbiddenErr("orchestration credential issuer or live Claim is unavailable")
		}
		return WorkSessionCredential{}, nil
	}
	req := workSessionCredentialRequest(tenant, runRef, agentRef, lease)
	if snap, ok := ctx.Value(orchestrationLaunchProfileKey{}).(orchestrationLaunchProfile); ok && snap.SessionWorkGrant != "" {
		req.OrchestrationProfileRef, req.OrchestrationGrant = snap.ProfileID, snap.SessionWorkGrant
	}
	cred, err := m.rt.WorkSessionCreds.Mint(ctx, req)
	if err != nil {
		revokeErr := m.revokeWorkSessionCredential(ctx, cred.ID, req)
		return WorkSessionCredential{}, errors.Join(
			denyClosedErr("work-session credential unavailable",
				secretSafeCredentialError("work credential mint", err)),
			wrapCredentialCompensation("revoke work credential returned with mint error", revokeErr),
		)
	}
	if cred.ID.IsZero() || cred.Token == "" || cred.Expired(m.now()) ||
		cred.Tenant != tenant || cred.SessionRef != lease.SID || cred.RunRef != runRef ||
		cred.AgentRef != agentRef || cred.ClaimFence != lease.Fence {
		revokeErr := m.revokeWorkSessionCredential(ctx, cred.ID, req)
		return WorkSessionCredential{}, errors.Join(
			forbiddenErr("invalid work-session credential (fail-closed)"),
			wrapCredentialCompensation("revoke invalid work credential", revokeErr),
		)
	}
	return cred, nil
}

func workSessionCredentialRequest(
	tenant model.TenantID,
	runRef, agentRef string,
	lease Lease,
) WorkSessionCredentialRequest {
	return WorkSessionCredentialRequest{
		Tenant: tenant, SessionRef: lease.SID, RunRef: runRef, AgentRef: agentRef,
		ClaimFence: lease.Fence,
	}
}

func (m *Module) revokeWorkSessionCredential(
	ctx context.Context,
	id model.ID,
	expected WorkSessionCredentialRequest,
) error {
	if id.IsZero() {
		return nil
	}
	source := m.rt.WorkSessionCreds
	if runtimeCredentialRecovery(ctx) && m.RecoveryData != nil {
		source = m.rt.RecoveryWorkSessionCreds
	}
	if source == nil {
		return &runErr{http.StatusServiceUnavailable, "work-session credential issuer is not available"}
	}
	// A lost version CAS against the concurrent in-process revoker is retried
	// once; see retryOnceOnVersionConflict.
	rctx := revocationContext(ctx)
	if err := retryOnceOnVersionConflict(func() error {
		return source.Revoke(rctx, id, expected)
	}); err != nil {
		m.warnf("sessions: could not revoke work-session credential", "credential_id", id.String())
		return secretSafeCredentialError("work credential revoke", err)
	}
	return nil
}

func (m *Module) revokeLiveWorkSessionCredential(ctx context.Context, lr *liveRun) error {
	if lr == nil {
		return nil
	}
	lr.mu.Lock()
	id := lr.workCredentialID
	lr.mu.Unlock()
	if err := m.revokeWorkSessionCredential(ctx, id,
		workSessionCredentialRequest(lr.tenant, lr.runRef, lr.agentRef, lr.claim)); err != nil {
		return err
	}
	lr.mu.Lock()
	if lr.workCredentialID == id {
		lr.workCredentialID = ""
		lr.workCredentialNotAfter = time.Time{}
	}
	lr.mu.Unlock()
	return nil
}

// persistCreate inserts the pending row, seals the 'created' lifecycle event, and
// STAMPS the admission claim on the row — all conditioned on the launcher still
// holding that claim, inside one transaction.
//
// This is the last durable act before the process is spawned, which is why the
// fence belongs here: a takeover that commits between admission and this write
// turns the claim CAS into a version conflict and takes the whole row with it, so
// nothing is launched under authority that has already moved on.
func (m *Module) persistCreate(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	p CreateRunParams,
	credID, credScheme string,
	gf runGovFacts,
	lease Lease,
	runtimeCredentialSet ...runtimeCredentials,
) (model.ID, error) {
	return m.persistCreateWithWork(
		ctx, tenant, runRef, p, credID, credScheme, gf, lease, nil,
		runtimeCredentialSet...,
	)
}

func (m *Module) persistCreateWithWork(
	ctx context.Context,
	tenant model.TenantID,
	runRef string,
	p CreateRunParams,
	credID, credScheme string,
	gf runGovFacts,
	lease Lease,
	work *workLaunchReservation,
	runtimeCredentialSet ...runtimeCredentials,
) (model.ID, error) {
	return m.persistNewRun(ctx, tenant, runRef, p, credID, credScheme, gf, lease, work, statePending, runtimeCredentialSet...)
}

func (m *Module) persistWaitingRun(ctx context.Context, tenant model.TenantID, runRef string, p CreateRunParams, gf runGovFacts, lease Lease) (model.ID, error) {
	if gf.approvalRef == "" {
		return "", errors.New("waiting launch has no approval")
	}
	return m.persistNewRun(ctx, tenant, runRef, p, "", "", gf, lease, nil, stateWaitingApproval)
}

func (m *Module) persistNewRun(ctx context.Context, tenant model.TenantID, runRef string, p CreateRunParams, credID, credScheme string, gf runGovFacts, lease Lease, work *workLaunchReservation, phase string, runtimeCredentialSet ...runtimeCredentials) (model.ID, error) {
	releasePeers, err := m.rt.lockRunContext(ctx, idlePeerAdmissionKey(tenant))
	if err != nil {
		return "", err
	}
	defer releasePeers()
	if len(runtimeCredentialSet) > 1 ||
		(phase != stateWaitingApproval && m.rt.CommunicationCredentialsEnabled && len(runtimeCredentialSet) != 1) {
		return "", &runErr{
			http.StatusServiceUnavailable,
			"dual runtime credential stamp is required before launch",
		}
	}
	if phase != stateWaitingApproval && m.rt.CommunicationCredentialsEnabled &&
		!runtimeCredentialSet[0].complete(m.now()) {
		return "", &runErr{
			http.StatusServiceUnavailable,
			"complete dual runtime credentials are required before launch",
		}
	}
	var runID model.ID
	// The save's own transaction, and it alone, answers the profile the launch's assignment
	// admitted (api.WithAdmittedRow): its re-check below reads that row by id. So it does the
	// launch's own session records, whose K3 stamp check re-reads them by id
	// (launch_records.go).
	saveCtx := ctx
	if len(runtimeCredentialSet) > 0 && !runtimeCredentialSet[0].communication.ID.IsZero() {
		if saveCtx, err = m.withLaunchRecords(ctx, tenant, runRef, lease.SID); err != nil {
			return "", err
		}
	}
	saveCtx = api.WithAdmittedRow(saveCtx, providerProfileKind, p.admittedProfile)
	err = m.authorizedMutate(saveCtx, tenant, lease, func(sc store.Scope) error {
		if err := m.accountOwnerUnchangedWithin(saveCtx, sc, tenant, p); err != nil {
			return err
		}
		var credentials runtimeCredentials
		if len(runtimeCredentialSet) > 0 {
			credentials = runtimeCredentialSet[0]
			if err := validateRuntimeCredentialStampWithin(
				saveCtx, sc, tenant, runRef, gf.agentRef, lease, credentials,
			); err != nil {
				return err
			}
		}
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		// The held-name check again, under the run-name lock with the insert that
		// follows: the check createRunInternal already made cannot see a launch
		// racing this one between its read and this write. A work launch is exempt,
		// as it is there.
		if work == nil {
			if err := refuseHeldRunNameIn(ctx, sc, tenant, p.nameOwner(), p.Name, ""); err != nil {
				return err
			}
		}
		row := model.Record{
			colRunRef:         runRef,
			colTransport:      string(p.Transport),
			colPermissionMode: p.PermissionMode,
			colIsolation:      string(p.Isolation),
			colState:          phase,
			colLastEventSeq:   int64(0),
		}
		setIf(row, colRunName, p.Name)
		setIf(row, colClaudeSessionID, p.ImportConversationID)
		if launcher := p.queuedCredential.UserID; !launcher.IsZero() {
			row[colRunLauncherUserID] = launcher.String()
		}
		if c := p.queuedCredential; c.Seal != "" && !c.ID.IsZero() {
			row[colRunResumeCredentialID] = c.ID.String()
			row[colRunResumeCredentialKind] = string(c.Kind)
			row[colRunResumeCredentialVersion] = c.Version
			row[colRunResumeCredentialSeal] = c.Seal
		}
		if phase == stateWaitingApproval {
			setQueuedLaunchAuthority(row, p.Actor, p.ActorKind, p.queuedCredential, *p.queuedIntent)
		}
		// Every launch that forwards a variable keeps its names (never values), so the records say
		// what a session was forwarded (tool_files_forwarded.go); the approval path reads them back.
		if len(p.EnvAllow) > 0 {
			names, _ := json.Marshal(p.EnvAllow)
			row[colRunEnvAllow] = string(names)
		}
		setIf(row, colEffort, p.Effort)
		if p.FastMode != nil {
			row[colRunFastMode] = *p.FastMode
		}
		setIf(row, colRunServiceTier, p.ServiceTier)
		if p.CostCapMicroUSD > 0 {
			row[colRunCostCap] = p.CostCapMicroUSD
		}
		if !p.runDeadline.IsZero() {
			row[colRunDeadline] = model.NewTimestamp(p.runDeadline).String()
		}
		setIf(row, colRunModelRef, p.Model)
		setIf(row, colWorkspaceRef, p.WorkspaceRef)
		setIf(row, colRunOn, p.RunOn)
		setIf(row, colRunWorkspacePath, p.WorkspaceDir)
		setIf(row, colRunWorktreeBranch, p.WorktreeBranch)
		// A new worktree records whether its setup is still to run, including an
		// explicit false when this start skipped it. Legacy NULL is derived on resume.
		if p.Worktree {
			row[colRunSetupPending] = !p.NoSetup
		}
		setIf(row, colRunHandoffOf, p.HandoffOf)
		setIf(row, colRunSourceURL, p.SourceURL)
		if s := p.ownerSchedule; s != nil {
			setIf(row, colRunScheduleRef, s.ScheduleRef)
			setIf(row, colRunScheduleName, s.ScheduleName)
		}
		// Written in BOTH directions, never only when true: an explicit false is a
		// recorded "this directory is not mine", which is what the release purge
		// needs to read. Absent would be indistinguishable from a legacy row.
		row[colRunWorkspaceDirOwned] = p.WorkspaceDirOwned
		setIf(row, colTemplateID, p.TemplateID)
		setIf(row, colRunPeersRule, p.templatePeersRule)
		if p.TemplateID != "" {
			row[colTemplateVersion] = p.TemplateVersion
		}
		setIf(row, colRunStandardsRefs, encodeStandardsRefs(p.standardsRefs))
		setIf(row, colRunSecretEnv, encodeSecretEnv(p.rowSecretEnv()))
		setIf(row, colRunGitRead, p.GitRead)
		setIf(row, colRunCredentials, encodeCredentialNames(p.Credentials))
		// Recorded for every launch, "[]" when it opens none: a row without it
		// predates the column and is not known to be free of a registry token.
		row[colRunRegistrySecrets] = cmpOr(withRegistryTokens("", p.profileRegistries), "[]")
		if p.MaxDuration > 0 {
			row[colTemplateCeiling] = int64(p.MaxDuration / time.Second)
		}
		setIf(row, colCredentialID, credID)
		setRunGovFacts(row, gf)
		setClaimStamp(row, lease)
		// P2/W2: the run's authorization lineage, resolved from the identity this
		// launch is claimed under, in THIS transaction, from THIS transaction's
		// facts. It is the only place a new run acquires one. An unresolvable
		// identity fails the callback, so the transaction rolls back: there is no
		// pending row, no process, and no run carrying a workspace nobody proved.
		if err := setRunAuthzWorkspace(ctx, sc, row, lease.SID); err != nil {
			return err
		}
		setProfileSnapshot(row, p.ProviderHome)
		if p.ProviderHome != nil {
			// Whose own login this run starts on, as the launch's access check read it.
			setIf(row, colRunProfileOwnerRef, p.profileOwner)
		}
		if row.String(colRunProfileDriver) == providerDriverCodex {
			row[colRunCodexInputAttempted] = false
		}
		if work != nil {
			// A work-bound run is authorized in the workspace its lineage names, and
			// the work lease question is asked in the item's. At creation they must be
			// the same workspace, or the run would be born answering to two.
			if err := assertWorkItemSharesRunLineage(ctx, sc, row, work.itemID); err != nil {
				return err
			}
			row[colRunWorkItemID] = work.itemID.String()
			row[colRunWorkLeaseFence] = work.leaseFence
			row[colRunWorkDispatchKey] = append([]byte(nil), work.dispatchKey[:]...)
			row[colRunWorkOwnerEpoch] = work.ownerEpoch
			row[colRunWorkLaunchSpecHash] = append([]byte(nil), work.specHash[:]...)
		}
		if len(runtimeCredentialSet) > 0 {
			setRuntimeCredentialStamp(row, lease, credentials)
			if err := setRunWorkScope(row, credentials); err != nil {
				return err
			}
		}
		// Work owners are Identity IDs; core Sessions name Agent IDs. Attribute
		// only an unambiguous binding, never one arbitrary agent of a shared identity.
		var holder model.ID
		if work != nil {
			var err error
			holder, err = WorkOwnerAgentInScope(ctx, sc, model.ID(work.ownerRef))
			if err != nil {
				return err
			}
		}
		if err := openCoreSession(ctx, sc, row, holder, m.now()); err != nil {
			return err
		}
		created, err := repo.Create(ctx, row)
		if err != nil {
			return err
		}
		runID = model.ID(created.String(model.ColID))
		seq, err := appendRunEvent(ctx, sc, runEventInput{
			runID: runID, runRef: runRef, event: "created",
			toState: phase, actor: p.Actor, actorKind: p.ActorKind,
			detail: joinDetail(scheduledStartDetail(p.ownerSchedule), credScheme), at: m.now(),
			startedBy: p.ownerSchedule,
		})
		if err != nil {
			return err
		}
		created[colLastEventSeq] = seq
		_, err = repo.Update(ctx, created)
		return err
	})
	return runID, err
}

// setClaimStamp records WHICH claim a launch is operating under, on the run row. A
// zero lease clears it to NULL rather than leaving a stale pair behind: a run
// relaunched by a caller that named no holder is not still governed by the previous
// launcher's authority.
func setClaimStamp(rec model.Record, lease Lease) {
	setOrNull(rec, colClaimHolder, lease.Holder)
	if lease.Holder == "" {
		rec[colClaimFence] = nil
		return
	}
	rec[colClaimFence] = lease.Fence
}

// claimStampOf reads the admission stamp back off a run row.
func claimStampOf(rec model.Record) (holder string, fence int64) {
	return rec.String(colClaimHolder), rec.Int(colClaimFence)
}

// authorizedMutate runs fn in ONE transaction whose commit is conditioned on the
// caller still holding the claim it launched under.
//
// The shape, and why each part of it is there:
//
//   - fenceWithin and fn share the CALLER's Scope, so the check and the effect are
//     one transaction. A nested View/Mutate would also deadlock on SQLite's single
//     connection.
//   - the retry wraps the WHOLE attempt, not some inner helper's own transaction.
//     store.ErrConflict is ambiguous — it means a version mismatch OR a unique
//     violation (sqlstore/generic.go:409-412) — and re-reading is what resolves it:
//     the second attempt either succeeds (a benign self-conflict between two writes
//     of the same holder) or fails with ErrLeaseLost (authority really moved).
//   - a lapse the EARLY check observes is retired in THIS transaction, which then
//     commits (nothing governed has been written yet) and refuses afterwards. A lapse
//     the LATE check observes cannot be: the effect is already in the transaction and
//     must roll back, so that one record travels out and is committed before anybody
//     is answered, and neither shape may re-read the clock.
//   - a fresh clock re-check after fn catches a lease that ran out WHILE the
//     governed work was in flight; the CAS proves nobody else won the row, not that
//     time stood still.
func (m *Module) authorizedMutate(ctx context.Context, tenant model.TenantID, lease Lease, fn func(store.Scope) error) error {
	var obs lapseObservation
	var refusal error
	attempt := func(sc store.Scope) error {
		obs, refusal = lapseObservation{}, nil // a retry starts from no verdict
		if ferr := fenceWithin(ctx, sc, lease.SID, lease.Holder, lease.Fence, m.now()); ferr != nil {
			if errors.Is(ferr, errLeaseLapsed) {
				// The check wrote the retirement it owed into this transaction and fn has
				// not run, so committing here commits that and nothing else.
				refusal = ferr
				return nil
			}
			return ferr
		}
		if err := fn(sc); err != nil {
			return err
		}
		late, serr := stillLive(ctx, sc, lease.SID, m.now())
		obs = late
		return serr
	}
	// The captures are reset per INVOCATION and not only per callback, because a second
	// Mutate can fail before it ever calls the callback (leader gate, BeginTx, tenant
	// bind) and would leave the first attempt's verdict standing.
	//
	// Labeled honestly: removing this line leaves every assertion GREEN — it is a
	// SURVIVING mutant, and calling it anything else would be the overclaiming this
	// pass keeps being caught for. It survives because refusal is only consulted when
	// err is nil below, and err nil means the transaction committed, which means the
	// callback ran, which means it reset. Kept as defense in depth: the invariant holds
	// locally instead of by remote consequence of that ordering.
	run := func() error {
		obs, refusal = lapseObservation{}, nil
		return m.queuedLaunchMutate(ctx, tenant, attempt)
	}
	err := run()
	if errors.Is(err, store.ErrConflict) {
		err = run()
	}
	if obs.seen {
		// The late observation, recorded BEFORE this call answers: its transaction
		// rolled back and took the effect with it, so this is the only place left. A
		// follow-up that FAILED is not the declared crash window — it ran and did not
		// commit — so it is reported rather than warned about and swallowed.
		if rerr := m.retireObserved(context.WithoutCancel(ctx), tenant, lease.SID, obs); rerr != nil {
			m.warnf("sessions: could not record a lapsed lease", "sid", lease.SID, "err", redactErr(rerr))
			return lapseNotRecordedErr(rerr)
		}
	}
	if errors.Is(err, ErrLeaseLost) || errors.Is(err, ErrNoClaim) {
		// 403, not the 409 the run's state machine uses: this is a refusal of
		// AUTHORITY, and isRunConflict must not mistake it for a raced transition and
		// answer with the row as if nothing had happened.
		//
		// The message is this module's own. Depending on which check refused, the cause
		// can name the session, the expiry, the holders or the fences (claim.go's
		// fenceWithin/stillLive) — never all four, but always more than a refused
		// caller is owed. The detail belongs in the log.
		m.warnf("sessions: a governed write was refused by the admission plane",
			"sid", lease.SID, "err", redactErr(err))
		return forbiddenErr("the session authority is no longer valid")
	}
	if err != nil {
		return err // the transaction's verdict outranks the callback's
	}
	if refusal != nil {
		m.warnf("sessions: a governed write was refused by the admission plane",
			"sid", lease.SID, "err", redactErr(refusal))
		return forbiddenErr("the session authority is no longer valid")
	}
	return nil
}

// lapseNotRecordedErr reports that a governed write was refused because its lease had
// lapsed AND that the observation behind the refusal could not be persisted.
//
// It is deliberately NOT the 403 the refusal alone earns. A 403 says "authority moved
// and the store knows it", and half of that would be untrue here: answering it would
// present a retirement that never committed as durable state.
//
// It invents no status of its own either, which was the opposite mistake and cost a
// P1. Collapsing every cause into a 500 buried the one that matters most in exactly
// this window: a leadership loss between the rollback and the follow-up is
// store.ErrNotLeader, which the contract publishes as a RETRYABLE 503 so the caller
// goes to the current leader (core/store/errors.go, core/api/errors.go). Flattening
// it also meant copying the backend's own message into the response body. So the
// cause is WRAPPED — errors.Is keeps working all the way up, and the status is left
// to the store mapper, which is where that contract lives.
func lapseNotRecordedErr(err error) error {
	return fmt.Errorf("%w: %w", errLapseNotRecorded, err)
}

// errLapseNotRecorded marks lapseNotRecordedErr: the lease is known to have lapsed.
var errLapseNotRecorded = errors.New("sessions: the lease lapsed and the observation could not be recorded")

// transitionInput parameterizes a state transition on an existing run row.
type transitionInput struct {
	policyStop  bool           // the runtime idle policy, recorded distinctly in audit metadata
	confinement *confine.State // reported launch capability; no paths or credentials
	event       string
	toState     string // "" keeps the current state (e.g. an intermediate 'stopping')
	detail      string
	actor       string
	actorKind   string
	guard       func(rec model.Record) error // optional in-transaction generation precondition
	mutate      func(rec model.Record)       // optional extra field updates
	// within is an optional write of ANOTHER row that must commit or roll back with
	// this transition (the move retargets the managed live row). It runs after guard
	// and mutate and before the ledger append, so a failure leaves no event behind.
	within func(ctx context.Context, sc store.Scope, rec model.Record) error
	// keepReason leaves the row's `reason` alone. The detail still goes to the ledger;
	// only its mirror onto the row is skipped, for an event that is not a new
	// lifecycle outcome (a move or a handoff must not replace why a session failed).
	keepReason bool
	// lease is the claim the CALLER is acting under. When it is set, this
	// transition is conditioned on that claim still being the session's, in the same
	// transaction as the write. The zero value means "not an act of a holder" —
	// the bridge's finalize and the kill-switch sweep are acts of the RUNTIME upon a
	// session, and fencing those would leave a dead process unable to close its row.
	lease Lease
	// terminalObservation (P1) asks this transition to record WHAT WAS OBSERVED about
	// the process it is retiring. It is a request, not the evidence: the evidence is
	// completed inside the transaction, from the row as it stood before `mutate`
	// cleared the launch id. Only the bridge's finalize and reconcileTerminal set it.
	terminalObservation string
	accessStopCause     runtimeAccessStopCause // host-only cause for the terminal audit; contains no PII
}

// terminalLifecycle reports whether an event/state pair actually retires a run.
// An observation may only ride a transition that does, so a caller cannot attach
// process evidence to a `stopping` or a `resumed`.
func terminalLifecycle(event, state string) bool {
	switch event {
	case "stopped", "failed":
	default:
		return false
	}
	return state == stateStopped || state == stateFailed
}

// allowedFrom is the state-machine guard: the set of stored states each
// lifecycle event may legally transition FROM. It is the single enforcement point
// (transition() re-checks it INSIDE the transaction), so a late/racing writer —
// e.g. createRun's 'launched' losing to the bridge's finalize — cannot resurrect a
// terminal row. 'created' is sealed directly by persistCreate (not via transition)
// and is intentionally absent. An event with no entry is unconstrained.
var allowedFrom = map[string][]string{
	"launched":       {statePending},
	"resuming":       {stateStopped, stateFailed, stateWaitingApproval}, // the fenced write that precedes the spawn
	"resume_aborted": {statePending},
	"resumed":        {statePending},
	"moved":          {stateStopped, stateFailed}, // a move never touches a live process
	"interrupting":   {stateRunning},
	"interrupted":    {stateRunning},
	"stopping":       {statePending, stateRunning},
	"stopped":        {statePending, stateRunning, stateWaitingApproval},
	"restored":       {stateStopped, stateFailed}, // a restore retags an ended run so nothing resumes it by itself
	"failed":         {statePending, stateRunning},
	"declined":       {stateWaitingApproval},
	"expired":        {stateWaitingApproval},
	"cleaned":        {stateStopped, stateFailed, stateDeclined, stateExpired},
}

func transitionAllowed(event, from string) bool {
	allowed, ok := allowedFrom[event]
	if !ok {
		return true
	}
	for _, s := range allowed {
		if s == from {
			return true
		}
	}
	return false
}

// errIllegalTransition aborts the transaction when the guard rejects a transition.
var errIllegalTransition = errors.New("sessions: illegal state transition")

// transition reads the run row, ENFORCES the state-machine guard, applies the
// mutation + state change, seals the lifecycle event (both ledgers) in the SAME
// transaction, and persists — with one optimistic-concurrency retry against a
// racing writer (the bridge vs a handler). An illegal transition is rejected with
// a conflict (the racing/late writer loses instead of corrupting state).
func (m *Module) transition(ctx context.Context, tenant model.TenantID, runRef string, in transitionInput) (model.Record, error) {
	if in.event == "resuming" {
		release, err := m.rt.lockRunContext(ctx, idlePeerAdmissionKey(tenant))
		if err != nil {
			return nil, err
		}
		defer release()
	}
	var out model.Record
	var illegalFrom string
	var obs lapseObservation
	var refusal error
	attempt := func(sc store.Scope) error {
		illegalFrom = ""
		obs, refusal = lapseObservation{}, nil
		// When this transition is an act of the claim's holder, the authority check
		// joins THIS transaction's write set. A zero lease is a no-op.
		if ferr := fenceWithin(ctx, sc, in.lease.SID, in.lease.Holder, in.lease.Fence, m.now()); ferr != nil {
			if errors.Is(ferr, errLeaseLapsed) {
				// The retirement is in this transaction and the run row has not been
				// touched: commit the record, refuse after it.
				refusal = ferr
				return nil
			}
			return ferr
		}
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		from := rec.String(colState)
		if !transitionAllowed(in.event, from) {
			illegalFrom = from
			return errIllegalTransition // roll back; the row is left untouched
		}
		if in.guard != nil {
			if err := in.guard(rec); err != nil {
				return err
			}
		}
		// P1: THE CAPTURE HAPPENS HERE AND NOWHERE ELSE. `mutate` is three lines away
		// and both terminal writers null `runtime_launch_id` inside it, so a capture
		// after it records nothing. A capture BEFORE the transaction is equally wrong:
		// this closure is re-run on a Store conflict, and the retry must re-read the
		// row it actually won with rather than re-seal a value from a lost attempt.
		var evidence *runtimeTerminalEvidence
		if in.terminalObservation != "" {
			to := from
			if in.toState != "" {
				to = in.toState
			}
			if !terminalLifecycle(in.event, to) {
				return fmt.Errorf("%w: %s/%s does not retire a generation",
					errInvalidTerminalEvidence, in.event, to)
			}
			evidence = &runtimeTerminalEvidence{observation: in.terminalObservation}
			if raw := rec.String(colRuntimeLaunchID); raw != "" {
				id, perr := model.ParseID(raw)
				if perr != nil {
					// A stored id we cannot parse is not a legacy unbound row. Refusing
					// keeps malformed evidence out of an append-only ledger.
					return fmt.Errorf("%w: unparseable retired launch id: %w",
						errInvalidTerminalEvidence, perr)
				}
				evidence.launchID = id
			}
			if err := evidence.validate(); err != nil {
				return err
			}
		}
		if in.event == "moved" || in.event == "cleaned" {
			rec[colRunResumeCancelled] = rec.String(colRunResumeAt) != "" || rec.Bool(colRunResumeAfterLimit)
			rec[colRunResumeAt] = nil
			rec[colRunResumeAfterLimit] = false
			rec[colRunResumeDismissed] = true
		}
		waited := rec.String(colRunResumeApprovalRef)
		if in.mutate != nil {
			in.mutate(rec)
		}
		if in.within != nil {
			if err := in.within(ctx, sc, rec); err != nil {
				return err
			}
		}
		// What is kept of the person whose launch, or whose message to a stopped session, waits for an
		// approval lives exactly as long as that wait (keepResumeWait).
		stillWaits := waited != "" && rec.String(colRunResumeApprovalRef) == waited
		switch in.toState {
		case stateRunning, stateDeclined, stateExpired, stateCleaned:
			clearQueuedLaunchAuthority(rec)
		case stateStopped, stateFailed:
			if !stillWaits {
				clearQueuedLaunchAuthority(rec)
			}
		default:
			if waited != "" && !stillWaits {
				clearQueuedLaunchAuthority(rec)
			}
		}
		to := from
		if in.toState != "" {
			rec[colState] = in.toState
			to = in.toState
		}
		if to == stateStopped || to == stateFailed {
			if err := closeCoreSession(ctx, sc, rec, to, m.now()); err != nil {
				return err
			}
		}
		// reason mirrors the last transition's note onto the live row (the contract's
		// API-visible field); the full note also lives in the immutable event ledger.
		if in.detail != "" && !in.keepReason {
			rec[colReason] = in.detail
		}
		// A stop or an interrupt by a person (a login or an API token) not provably the
		// launcher names the launcher's account, so the audit shows whose session was
		// halted without a join to the launch entry (whose actor, for a token launch, is
		// the token). A run with no live process (a launch waiting for approval, an
		// orphan) is stopped straight to stopped. A token's actor carries no account, so
		// it is undetermined and names the launcher too. The runtime's own stops (system)
		// name nobody.
		var launcher string
		if (in.event == "stopping" || in.event == "interrupting" || in.event == "stopped") &&
			(in.actorKind == model.ActorUser || in.actorKind == string(auth.KindToken)) {
			l := runLauncher(rec)
			if other, _ := auth.TwoDistinctPeople(l, auth.PersonRefFromActor(in.actor), auth.AcceptWhenUndetermined); other {
				launcher = l.User
			}
		}
		runID := model.ID(rec.String(model.ColID))
		seq, err := appendRunEvent(ctx, sc, runEventInput{
			runID: runID, runRef: runRef, event: in.event,
			fromState: from, toState: to, detail: in.detail,
			actor: in.actor, actorKind: in.actorKind, at: m.now(),
			terminalEvidence: evidence,
			accessStopCause:  in.accessStopCause,
			policyStop:       in.policyStop,
			confinement:      in.confinement,
			launcher:         launcher,
		})
		if err != nil {
			return err
		}
		rec[colLastEventSeq] = seq
		updated, err := repo.Update(ctx, rec)
		if err != nil {
			return err
		}
		out = updated
		if to != from && (to == stateStopped || to == stateFailed) {
			if err := endManagedLive(ctx, sc, runRef, m.now()); err != nil {
				return err
			}
		}
		late, serr := stillLive(ctx, sc, in.lease.SID, m.now())
		obs = late
		return serr
	}
	// Per INVOCATION, for the same reason authorizedMutate does it, and with the same
	// honest label: defense in depth, and removing it leaves the suite green — a
	// surviving mutant, kept deliberately. illegalFrom is in here too; it has the
	// identical shape.
	run := func() error {
		obs, refusal, illegalFrom = lapseObservation{}, nil, ""
		return m.queuedLaunchMutate(ctx, tenant, attempt)
	}
	err := run()
	if errors.Is(err, store.ErrConflict) {
		err = run()
	}
	if obs.seen {
		// Recorded here, OUTSIDE the rolled-back transaction, or its durability goes
		// with the rollback — and recorded as OBSERVED, never re-judged against a clock
		// that may have moved since (retireObserved).
		if rerr := m.retireObserved(context.WithoutCancel(ctx), tenant, in.lease.SID, obs); rerr != nil {
			m.warnf("sessions: could not record a lapsed lease", "sid", in.lease.SID, "err", redactErr(rerr))
			return nil, lapseNotRecordedErr(rerr)
		}
	}
	if illegalFrom != "" && err != nil {
		return nil, conflictErr("illegal transition " + in.event + " from state " + illegalFrom)
	}
	if errors.Is(err, ErrLeaseLost) || errors.Is(err, ErrNoClaim) {
		// 403, deliberately not the 409 the state machine uses: isRunConflict maps a
		// 409 on the resume path back to "return the row as it is", which would turn a
		// refusal of AUTHORITY into a 200 nobody notices. The detail goes to the log
		// and not to the caller, for the same reason as in authorizedMutate.
		m.warnf("sessions: a transition was refused by the admission plane",
			"sid", in.lease.SID, "err", redactErr(err))
		return nil, forbiddenErr("the session authority is no longer valid")
	}
	if errors.Is(err, store.ErrConflict) {
		// A CAS loss that survives the retry above is the same event this function
		// reports as 409 when the state machine sees it (`illegal transition …`):
		// another actor wrote this row first. The raw store.ErrConflict would bypass
		// isRunConflict, which recognizes only *runErr, and with it the "raced
		// finalize: report the real state" compensation of createRun and resumeRun:
		// the launched process would be torn down and the caller would get a bare
		// "version conflict" instead of the row. The message does not say "illegal
		// transition": the transition was legal and lost the race.
		return nil, conflictErr("the run row was written by another actor during " + in.event)
	}
	if err != nil {
		return nil, err // the transaction's verdict outranks the callback's
	}
	if refusal != nil {
		m.warnf("sessions: a transition was refused by the admission plane",
			"sid", in.lease.SID, "err", redactErr(refusal))
		return nil, forbiddenErr("the session authority is no longer valid")
	}
	if in.toState == stateStopped || in.toState == stateFailed {
		m.publishEndedReach(context.WithoutCancel(ctx), tenant, out)
	}
	return out, nil
}

// racedFinalizeDTO answers a launch/resume whose LAST transition lost the row to another
// writer: the child is being torn down, and what the caller gets back is the run's real
// state. Both callers are the same compensation and it lives here so they cannot drift.
//
//  1. It honors stopConfirmed: when the process could not be stopped it answers
//     502, as the launch-failure path does. With a child still alive, "here is the
//     row's real state" is only half an answer.
//
//  2. It waits for the bridge to close the row. teardownLiveWithContext stops the
//     process and revokes the credentials but does not wait for the bridge's
//     finalize, which runs in its goroutine and is what moves the state. A row read
//     before it is mid-teardown (pending, reason exit, no PID), not the run's state.
//
// The wait is the one stopRun uses (finalizedCh, or ctx, or 2*waitDelay), with the
// same decision: if finalize takes too long, the current state is returned honestly
// instead of hanging the caller. Two different waits on one channel would drift.
func (m *Module) racedFinalizeDTO(
	ctx context.Context, tenant model.TenantID, runRef string,
	lr *liveRun, stopped bool, cause, teardownErr error,
) (runDTO, error) {
	if !stopped {
		// The child is still running: there is no "real state" to return yet.
		return runDTO{}, errors.Join(
			&runErr{http.StatusBadGateway, "the session runner could not stop the process after a raced transition"},
			cause, teardownErr,
		)
	}
	select {
	case <-lr.finalizedCh:
	case <-ctx.Done():
	case <-time.After(2 * m.rt.waitDelay):
		// finalize is taking too long; return the current state honestly.
	}
	dto, err := m.getRun(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, errors.Join(err, teardownErr)
	}
	if teardownErr != nil {
		return runDTO{}, errors.Join(&racedRunErr{dto: dto}, teardownErr)
	}
	return runDTO{}, &racedRunErr{dto: dto}
}

// racedRunErr is the 409 of a launch that LOST ITS ROW, and it carries the row.
//
// 409 and not 201: a 201 Created with a stopped row makes every client read the body
// to discover that nothing was created, and one that does not treats as created a run
// that does not exist. The 409 puts that check in the protocol.
//
// With the row and not a bare 409: the row exists (its run_ref, state and event
// chain), and an empty 409 would discard it and force a second request. The row
// travels INSIDE the error, not as the first return value: two sources for one fact
// drift.
type racedRunErr struct{ dto runDTO }

func (e *racedRunErr) Error() string {
	return "the launch lost its row to another writer; the body carries the run's real state"
}

// isRunConflict reports whether err is a 409 runErr (an illegal/raced transition).
func isRunConflict(err error) bool {
	var re *runErr
	return errors.As(err, &re) && re.status == http.StatusConflict
}

func (m *Module) teardownLiveWithContext(parent context.Context, lr *liveRun) (bool, error) {
	lr.stopDeadline()
	m.stopRuntimeCredentialHeartbeat(lr)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*m.rt.waitDelay+30*time.Second)
	defer cancel()
	callErr := m.endSessionCalls(lr, "")
	// The process has crossed the OS launch boundary. End it before withdrawing
	// either bearer, then attempt both revocations independently.
	stopErr := secretSafeCredentialError("session process teardown", lr.stopProcess(ctx))
	lr.cancel()
	revokeErr := m.revokeLiveRuntimeCredentials(ctx, lr)
	// The bool answers "is that process gone?", and a forced teardown that had to
	// abandon output DID collect it — the error still travels, so the loss is
	// reported, but it must not be read as an unstopped child: this caller keeps
	// the claim and the pending generation when the answer is no.
	reaped := childWasReaped(stopErr)
	if reaped {
		m.rt.dropLive(lr.tenant, lr.runRef)
	}
	return reaped, errors.Join(
		wrapCredentialCompensation("stop launched process", stopErr), revokeErr, callErr,
	)
}

// ---------------------------------------------------------------------------
// The template's session-duration ceiling, enforced by the runtime.
// ---------------------------------------------------------------------------

// armRunDeadline starts the wall-clock ceiling a template imposes on a session
// (policies.max_session_duration_minutes). 0 disarms — an ordinary launch keeps no
// timer at all, so a run without a template is untouched by it.
//
// The runtime is where this belongs and there is nowhere else it could go: it is the
// only layer that OWNS the child process, so it is the only one that can end a session
// rather than merely decline to start one. The launch gate can refuse a launch; it
// cannot un-launch it an hour later.
//
// It stops the process through the same graceful path an operator stop takes
// (stopRequested + proc.Stop), so the exit is recorded as STOPPED with its reason and
// not misfiled as FAILED — a session that reached its ceiling did what it was told.
func (m *Module) armRunDeadline(lr *liveRun, d time.Duration) {
	if d <= 0 {
		return
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	if lr.finalized {
		return // it already exited while we were persisting; nothing to bound
	}
	lr.deadline = m.rt.afterFunc(d, func() { m.expireRun(lr, d) })
}

// stopDeadline cancels a run's duration ceiling. Called from finalize and teardown so a
// session that ends early does not leave a timer holding a reference to its handle.
func (lr *liveRun) stopDeadline() {
	lr.mu.Lock()
	t := lr.deadline
	lr.deadline = nil
	lr.mu.Unlock()
	if t != nil {
		t.Stop()
	}
}

// expireRun ends a session that reached its template's duration ceiling.
//
// It does NOT take the per-run operation lock. stopRun holds that lock while it waits
// on the bridge's finalize, so a timer that queued behind an in-flight stop would block
// until that stop completed — and the only thing it would then do is stop an already
// stopping process.
//
// What makes that safe is the identity check and the stopRequested flag, not the
// state machine. A 'stopping' event
// does not change the stored state, so it stays legal FROM running and a racing operator
// stop does NOT "lose harmlessly" at the guard: both events would simply be appended.
// What actually prevents a duplicate is the flag below, read and set under the run's own
// lock.
//
// The ceiling is not durable: it lives only in this process's timer. A non-graceful restart loses it, and
// this runtime already says elsewhere that a native child can reparent and keep running
// (reconcileTerminal). So the ceiling bounds a session while the engine that launched it
// is alive, and nothing more. The applied duration is persisted (colTemplateCeiling), and
// the engine's own resume arms only what was left of it (ceilingLeft), so a restart never
// grants the template's time again.
func (m *Module) expireRun(lr *liveRun, d time.Duration) {
	// Identity, because Timer.Stop does not wait for a callback that has ALREADY started:
	// this can be in flight while the process finalizes and the run is RESUMED, at which
	// point the registry holds a NEW handle at the same key and this callback would write
	// a max-duration `stopping` onto the successor's ledger while stopping a process that
	// is already gone. The delayed reaper next door has always had this guard (reapClosed's
	// cur == lr).
	//
	// This registry identity check is the cheap in-process fast path. The durable
	// protection is the runtime_launch_id guard on the transition below: if this
	// callback pauses here while a successor is admitted, its ledger write loses
	// inside the transaction and the stale process callback cannot alter that
	// successor's row.
	if cur, ok := m.rt.getLive(lr.tenant, lr.runRef); !ok || cur != lr {
		return // a successor owns this run now; its own ceiling governs it
	}
	if lr.runTimeout {
		m.stopPipelineRun(lr, "run timeout reached")
		return
	}
	m.stopOwnedRun(lr, "max session duration reached ("+d.String()+", template policy)", "")
}

// stopOwnedRun is the runtime ending a session it owns for a policy reason: the duration
// ceiling, the denial budget. detail is the ledger's note of why; revoked is set when the
// policy takes the session from its launcher (session_revoked.go). It reports whether this
// call ended the run, false when somebody else already had.
//
// A stop that the engine makes of the session by itself is no such end, because the engine
// starts the session again. The policy's stop takes its place, as one that a person asks for
// does (takeStop): the engine ends the process, and this stop is the reason that stays.
func (m *Module) stopOwnedRun(lr *liveRun, detail string, revoked SessionRevocationCause) bool {
	lr.mu.Lock()
	byTheEngine, over := lr.ownStop() != "", lr.finalized
	if (over || lr.stopRequested) && !byTheEngine {
		lr.mu.Unlock()
		return false
	}
	lr.stopRequested = true
	lr.revoked = revoked
	if byTheEngine {
		lr.stopReason, lr.engineStopReplaced = detail, true
	}
	lr.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*m.rt.waitDelay+30*time.Second)
	defer cancel()
	if byTheEngine {
		// Module.Stop does not wait for this call, but it records what is on this list: the stop goes there first.
		m.deferSettlement(deferredSettlement{tenant: lr.tenant, runRef: lr.runRef, ended: lr})
		m.awaitFinalized(lr)
		m.settleDeferredStop(ctx, lr)
		if over {
			m.tellRevoked(lr, revoked) // finalize was done before it could tell
		}
		return true
	}
	// Record WHY before terminating: an operator finding a stopped session must be able
	// to read that a policy ended it, not guess from a timestamp. No lease travels with
	// it — this is an act of the RUNTIME upon a session, like finalize and the
	// kill-switch sweep, and fencing it would leave a session unable to be ended by the
	// ceiling its own template imposed.
	if _, err := m.transition(ctx, lr.tenant, lr.runRef, transitionInput{
		event:  "stopping",
		detail: detail,
		actor:  model.ActorSystem, actorKind: model.ActorSystem,
		guard: guardRuntimeLaunch(lr.launchID),
	}); err != nil {
		m.warnf("sessions: could not record the policy stop", "run_ref", lr.runRef, "err", redactErr(err))
	}
	if err := secretSafeCredentialError("session process duration stop", lr.stopProcess(ctx)); err != nil {
		m.warnf("sessions: a policy stop could not end the process gracefully; canceling its context",
			"run_ref", lr.runRef)
		lr.cancel() // SIGKILL the process group — a policy stop is not advisory
	}
	// Stop is only an attempt: a custom runner may return an error without closing
	// Output, so finalize might never observe exit. Withdraw both API authorities
	// synchronously after the attempt instead of relying on that callback.
	if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
		m.warnf("sessions: policy-stop runtime credential revocation incomplete",
			"run_ref", lr.runRef)
	}
	return true
}

// templateDetail is the non-sensitive, ledger-bound note a templated launch leaves: the
// template that governed it and how many of the caller's values it overrode. References
// and counts only — never the merged values, which can carry a model name, a prompt
// fragment or a tool spec (minimal data).
func templateDetail(tpl templateDTO, conflicts []mergeConflict) string {
	if tpl.ID == "" {
		return ""
	}
	d := "template " + tpl.ID + " applied"
	if n := len(conflicts); n > 0 {
		d += " (" + strconv.Itoa(n) + " overridden)"
	}
	return d
}

// joinDetail concatenates the non-empty ledger detail fragments of one transition.
func joinDetail(parts ...string) string {
	kept := parts[:0:0]
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "; ")
}

// warnf logs a non-secret warning if a logger is set.
func (m *Module) warnf(msg string, args ...any) {
	if m.log != nil {
		m.log.Warn(msg, args...)
	}
}

// closedRetention bounds how long a reaped run's handle (and its closed ring)
// is kept in the registry so a late attach can replay the buffered tail; after it
// the handle is reclaimed. Unverified collection retains process custody rather
// than letting tail expiry turn an unresolved stop into success.
const closedRetention = 5 * time.Minute

// reapClosed drops a reaped run's handle after closedRetention, UNLESS it was
// resumed in the meantime (a resume installs a NEW handle at the same key — the
// cur==lr guard ensures this timer never reaps a live successor). A handle whose row does
// not say yet that it ended stays until it does.
func (m *Module) reapClosed(lr *liveRun) {
	if !lr.collectionConfirmed() {
		return
	}
	timer := time.NewTimer(closedRetention)
	defer timer.Stop()
	<-timer.C
	for m.rt.awaitsSettlement(lr) {
		timer.Reset(closedRetention)
		<-timer.C
	}
	m.rt.dropLiveIf(lr)
}

// awaitsSettlement reports whether lr has ended and its row does not say so yet: a stop still has to
// find it.
func (rt *runtimeState) awaitsSettlement(lr *liveRun) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.deferredSettlements[liveKey(lr.tenant, lr.runRef)].ended == lr
}

// What a row stopped without its process says about why. Both keep saying the
// process is not confirmed terminated: a restarted engine cannot prove an old one
// exited.
const (
	orphanedDetail   = "orphaned: runtime handle lost; process not confirmed terminated"
	engineDiedDetail = engineDiedReason + " (runtime handle lost; process not confirmed terminated)"
)

// reconcileTerminal handles a stop request for a row with no live handle: if the
// row is still in a non-terminal state it is an orphan (the process is gone, e.g.
// after a runtime restart) and is honestly moved to stopped; otherwise it is
// already terminal and returned as-is. detail is what the stopped row says about
// why: orphanedDetail when only the handle is known to be gone, engineDiedDetail
// when the engine that held the process is known to have died.
func (m *Module) reconcileTerminal(ctx context.Context, tenant model.TenantID, runRef string, rec model.Record, actor, actorKind, detail string) (runDTO, error) {
	switch rec.String(colState) {
	case stateWaitingApproval:
		updated, err := m.transition(ctx, tenant, runRef, transitionInput{event: "stopped", toState: stateStopped, actor: actor, actorKind: actorKind, detail: "waiting launch canceled", mutate: func(r model.Record) { r[colReason] = "waiting launch canceled" }})
		return m.toRunDTO(updated), err
	case statePending, stateRunning:
		generation := runtimeRecoveryGenerationOf(rec)
		launchID := model.ID(rec.String(colRuntimeLaunchID))
		if !launchID.IsZero() {
			lease := Lease{
				SID: rec.String(colRunClaimSID), Holder: rec.String(colClaimHolder),
				Fence: rec.Int(colClaimFence),
			}
			claimEmpty := lease.SID == "" && lease.Holder == "" && lease.Fence == 0
			claimComplete := lease.SID != "" && lease.Holder != "" && lease.Fence > 0
			hasHandles := rec.String(colWorkCredentialID) != "" ||
				rec.String(colCommunicationCredentialID) != ""
			if !claimEmpty && !claimComplete && hasHandles {
				return runDTO{}, forbiddenErr(
					"orphaned runtime Claim binding is incomplete; recovery denied",
				)
			}
			if claimComplete {
				if err := m.Release(
					context.WithoutCancel(ctx), tenant, lease.SID, lease.Holder, lease.Fence,
				); err != nil && !errors.Is(err, ErrLeaseLost) && !errors.Is(err, ErrNoClaim) {
					return runDTO{}, err
				}
			}
		}
		// Release serializes with any already-admitted runtime writer through the
		// Claim row. Reload afterwards: the page/Stop snapshot may have contained
		// zero handles while that writer was waiting to persist both of them. Using
		// the stale record here would terminalize a row whose credentials recovery
		// never attempted to revoke.
		fresh, err := m.loadRun(ctx, tenant, runRef)
		if err != nil {
			return runDTO{}, err
		}
		if !sameRuntimeRecoveryGeneration(generation, fresh) {
			return runDTO{}, conflictErr("runtime recovery generation changed")
		}
		rec = fresh
		generation = runtimeRecoveryGenerationOf(fresh)
		// Release makes an unpersisted post-Mint bearer immediately fail its Claim
		// recheck; now independently revoke every durable handle. A failed handle
		// remains in the row and denies the terminal transition.
		if err := m.revokeStoredRuntimeCredentials(ctx, tenant, rec); err != nil {
			return runDTO{}, err
		}
		// Closing the turns is not authority for the terminal state: a broken turn
		// table must not leave the run orphaned after its credentials are revoked.
		if err := m.closeRunTurns(ctx, tenant, runRef, rec.String(colRuntimeLaunchID), "cut", "", true); err != nil {
			m.warnf("sessions: orphaned run's turns could not be closed", "run_ref", runRef, "err", redactErr(err))
		}
		if m.cutRunApprovals(ctx, tenant, rec, actor, actorKind) {
			detail = joinDetail(detail, approvalCutDetail)
		}
		// HONEST: we cannot confirm the underlying process actually terminated (the
		// handle is gone, e.g. after a non-graceful runtime restart — the process may
		// have reparented to init and kept running). We move to the terminal `stopped`
		// state (so the operator can resume/clean up) but the reason states the
		// uncertainty rather than asserting a clean termination that we did not perform.
		updated, err := m.transition(ctx, tenant, runRef, transitionInput{
			event: "stopped", toState: stateStopped,
			detail: detail,
			actor:  actor, actorKind: actorKind,
			// The detail has always said the process is not confirmed terminated. P1
			// records that as a value a reader can match on instead of prose.
			terminalObservation: obsHandleLostUnconfirmed,
			guard: guardRuntimeRecoveryTerminal(
				generation, rec.String(colCommunicationWorkspaceID),
			),
			mutate: func(rec model.Record) {
				rec[colStoppedAt] = model.NewTimestamp(m.now()).String()
				rec[colPID] = nil
				rec[colRuntimeLaunchID] = nil
			},
		})
		if err != nil {
			if errors.Is(err, store.ErrDispositionHeld) {
				return runDTO{}, &heldSettlementError{err: err}
			}
			return runDTO{}, err
		}
		return m.toRunDTO(updated), nil
	default:
		return m.toRunDTO(rec), nil
	}
}

// getRun returns the current run without the read-only lease projection.
// Mutation replies retain the unknown work posture set by toRunDTO.
func (m *Module) getRun(ctx context.Context, tenant model.TenantID, runRef string) (runDTO, error) {
	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return runDTO{}, err
	}
	return m.toRunDTO(rec), nil
}

// loadRun reads the run row by ref (typed not-found).
func (m *Module) loadRun(ctx context.Context, tenant model.TenantID, runRef string) (model.Record, error) {
	var rec model.Record
	err := m.runtimeData(ctx).View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		r, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		rec = r
		return nil
	})
	return rec, err
}

// findRunRec lists the run row by its unique ref within a scope (typed not-found).
func findRunRec(ctx context.Context, repo store.GenericRepo, runRef string) (model.Record, error) {
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colRunRef, runRef)}, Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, notFoundErr()
	}
	return recs[0], nil
}

// runAuditTarget is the sessions.run row id an audit entry about runRef names as its
// target: the audit list's tool: and folder: filters resolve a run through it, not
// through meta.run_ref. Every caller has already authorized an existing row.
func runAuditTarget(ctx context.Context, sc store.Scope, runRef string) (model.ID, error) {
	repo, err := sc.Ext(runKind)
	if err != nil {
		return "", err
	}
	rec, err := findRunRec(ctx, repo, runRef)
	if err != nil {
		return "", err
	}
	return model.ID(rec.String(model.ColID)), nil
}

// RunningSessions is how many supervised session processes run now and have not been
// asked to stop: the ones the engine's own stop ends (stopAllRuns), so a restart can
// say so before it is applied.
func (m *Module) RunningSessions() int {
	if m == nil || m.rt == nil {
		return 0
	}
	n := 0
	for _, lr := range m.rt.snapshotLive() {
		lr.mu.Lock()
		if !lr.finalized && !lr.stopRequested {
			n++
		}
		lr.mu.Unlock()
	}
	return n
}

// engineStoppedReason is the run's reason when the engine itself stopped it.
const engineStoppedReason = "the engine stopped; resume the session to continue"

// engineDiedReason opens the reason of a run a crashed engine left behind (the detail
// follows it); the crash recovery writes it. Like engineStoppedReason
// it says the engine ended the run, not a person, so the next start resumes both.
const engineDiedReason = "the engine died; resume the session to continue"

// engineStoppedApprovalCutReason is engineStoppedReason for a run that had a tool call
// waiting on a person's approval when the engine stopped (cutWaitingApprovals).
const engineStoppedApprovalCutReason = engineStoppedReason + "; " + approvalCutDetail

// engineResumeFailedDetail ends the reason of a run the engine started again after a restart
// and that failed before anything was sent to it. Without it the row reads as any other
// failure, and nothing says that the restart ended the session. The console reads it
// (restartFailedRun).
const engineResumeFailedDetail = "the server restarted and could not continue this session by itself"

// stoppedByTheEngine reports the reasons of a stop the engine made by itself: its clean stop, or an
// emergency stop it could not read (a detail may follow stopUnreadReason).
func stoppedByTheEngine(reason string) bool {
	return reason == engineStoppedReason || reason == engineStoppedApprovalCutReason || strings.HasPrefix(reason, stopUnreadReason)
}

// endedByTheEngine reports a stop reason the engine wrote: a stop of its own, or the
// crash it left the run behind in (a detail follows engineDiedReason).
func endedByTheEngine(reason string) bool {
	return stoppedByTheEngine(reason) || strings.HasPrefix(reason, engineDiedReason)
}

// stopAllRuns terminates every supervised process on module shutdown. Resume
// recovers the conversation.
//
// Each run is marked as stopped by the engine before its process is, so
// finalize records "stopped" with that reason. Without the mark the shutdown's
// SIGTERM exit read as the tool failing, and the session showed "Failed".
func (m *Module) stopAllRuns(ctx context.Context) error {
	m.rt.mu.Lock()
	runs := make([]*liveRun, 0, len(m.rt.live))
	for _, lr := range m.rt.live {
		runs = append(runs, lr)
	}
	m.rt.mu.Unlock()
	var shutdownErrs []error
	for _, lr := range runs {
		lr.mu.Lock()
		lr.markEngineStop()
		lr.mu.Unlock()
		if err := m.settleRunTurns(ctx, lr, "cut", "", true); err != nil {
			shutdownErrs = append(shutdownErrs, err)
		}
		lr.stopDeadline()
		m.stopRuntimeCredentialHeartbeat(lr)
		// Once a bearer has crossed LaunchSpec, process termination precedes both
		// independent revocations on every compensation path.
		if err := secretSafeCredentialError("session process shutdown stop", lr.stopProcess(ctx)); err != nil {
			shutdownErrs = append(shutdownErrs,
				fmt.Errorf("stop session process for run %s: %w", lr.runRef, err))
		}
		if lr.cancel != nil {
			lr.cancel()
		}
		if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
			shutdownErrs = append(shutdownErrs,
				fmt.Errorf("revoke runtime credentials for run %s: %w", lr.runRef, err))
		}
	}
	for _, lr := range runs {
		// Only the bridge of a process finalizes a run: without one there is no end to wait for.
		if lr.process() != nil {
			select {
			case <-lr.finalizedCh:
			case <-ctx.Done():
				shutdownErrs = append(shutdownErrs, ctx.Err())
			}
		}
		// The first synchronous revoke may have failed, and finalize is also
		// best-effort. Retry while auth storage is still open; a failure here is
		// an UNKNOWN shutdown outcome, never a successful Stop.
		if err := m.revokeLiveRuntimeCredentials(ctx, lr); err != nil {
			shutdownErrs = append(shutdownErrs,
				fmt.Errorf("retry runtime credential revocation for run %s: %w", lr.runRef, err))
		}
	}
	return errors.Join(shutdownErrs...)
}

// now is the runtime clock (injectable for tests via the module clock).
func (m *Module) now() time.Time { return m.clock.Now().Time() }

// validateCreate normalizes and validates launch parameters.
func validateCreate(p *CreateRunParams) error {
	if p.CostCapMicroUSD < 0 || math.IsNaN(p.TimeoutSeconds) || math.IsInf(p.TimeoutSeconds, 0) || p.TimeoutSeconds < 0 || p.TimeoutSeconds > 30*24*3600 {
		return badRequest("invalid run cost cap or timeout")
	}
	if p.RepositoryURL != "" {
		if p.WorkspaceRef != "" || p.Worktree {
			return badRequest("repository_url cannot be combined with a workspace or worktree")
		}
		if err := validateRepositorySource(p.RepositoryURL, p.RepositoryRef); err != nil {
			return err
		}
	} else if p.RepositoryRef != "" {
		return badRequest("repository_ref needs repository_url")
	}
	if p.Transport == "" {
		p.Transport = TransportStreamJSON
	}
	if !ValidTransport(p.Transport) {
		return badRequest("invalid transport (want stream-json|remote-control)")
	}
	if p.Isolation == "" {
		p.Isolation = IsolationNative
	}
	if !ValidIsolation(p.Isolation) {
		return badRequest("invalid isolation (want native|container|sandbox)")
	}
	if p.PermissionMode == "" {
		p.PermissionMode = engineDefaultPermissionMode
	}
	if !validPermissionModes[p.PermissionMode] {
		return badRequest("invalid permission_mode")
	}
	if p.Effort != "" {
		// validEffortLevels is Claude's set and must not reach another provider.
		// Codex advertises its own efforts per model (`ultra` among them, in the
		// installed model/list), and its schema types the field as an OPEN non-empty
		// string "advertised by the model". Holding it to Claude's GA enum would
		// refuse a value the provider itself offers — an invented common enum, arriving
		// as a validation rather than as a mapping.
		//
		// Validation precedes profile resolution. A request naming no profile keeps
		// the historical Claude error here; otherwise the resolved driver applies
		// its own effort set in resolveLaunchProfileInto.
		if p.ProviderProfileRef == "" {
			if !validEffortLevels[p.Effort] {
				return badRequest("invalid effort (want low|medium|high|xhigh|max)")
			}
		} else if !validOpenProviderTerm(p.Effort) {
			return badRequest("invalid effort")
		}
	}
	if err := validateEnvAllow(p.EnvAllow); err != nil {
		return err
	}
	if err := validateSecretEnv(p.SecretEnv, p.EnvAllow); err != nil {
		return err
	}
	p.Name = strings.TrimSpace(p.Name)
	if err := checkRunName(p.Name); err != nil {
		return err
	}
	p.Model = strings.TrimSpace(p.Model)
	p.WorkspaceRef = strings.TrimSpace(p.WorkspaceRef)
	return nil
}

// redactErr returns a short, non-sensitive error string for an API/ledger
// message (a launch/credential error can carry a path or arg; keep it terse).
func redactErr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return msg
}

// launchFailedErr is the refusal for a launch the runner could not start. The
// runner's own text is never shown (it saw the launch's bearers), but a missing
// or unrunnable program is classified, so the one sentence says what to do. That
// holds where the tool's program is started; what another stage could not find or
// open is another file, and the sentence would send an administrator to a tool
// that works. A refusal this module already wrote (a *runErr, such as the Codex sandbox
// check's) is kept as written: its fixed sentence carries no runner text, and
// replacing it would hide why the session did not start. So is a refusal because
// the host cannot give the session its confinement (confine.HostLimitError): its
// text names the cause and holds nothing the launch was given.
func launchFailedErr(what string, lerr error) *runErr {
	var own *runErr
	if errors.As(lerr, &own) {
		return own
	}
	var host *confine.HostLimitError
	if errors.As(lerr, &host) {
		return &runErr{http.StatusBadGateway, what + " refused: " + host.Error()}
	}
	switch what {
	case toolLaunchStage, remoteToolLaunchStage, codexSandboxStage:
		switch {
		case errors.Is(lerr, exec.ErrNotFound), errors.Is(lerr, fs.ErrNotExist):
			return &runErr{http.StatusBadGateway, what + ": the tool is not installed on this server; install it from AI tools, then start the session again"}
		case errors.Is(lerr, fs.ErrPermission):
			return &runErr{http.StatusBadGateway, what + ": this server cannot run the tool's program (permission denied); reinstall it from AI tools"}
		}
	}
	return &runErr{http.StatusBadGateway, what + " failed; the session was not started"}
}

// launchRefusal is launchFailedErr for the create and resume answer: a stage that refused
// with its own code (a license that does not cover managed credentials answers
// addon_requires_license) keeps it, so a client tells that refusal from a role refusal.
func launchRefusal(what string, lerr error) error {
	// Another server leads, or this one has not taken over yet: the start is asked again there, or soon.
	if gate := gateRefusal(lerr); gate != nil {
		return gate
	}
	var addon *addonRunErr
	if errors.As(lerr, &addon) {
		return addon
	}
	var coded *codedRunErr
	if errors.As(lerr, &coded) {
		return coded
	}
	return launchFailedErr(what, lerr)
}

// launchLogReason is the launch failure safe for the engine log. The API refusal
// keeps the setup's recorded output; the log does not need another copy of it. A
// refusal because the host cannot confine the session (confine.HostLimitError) is
// logged with its fixed sentence, which names the cause for the operator reading the
// journal; a runner's own text never is.
func launchLogReason(stage string, lerr error) string {
	msg := launchFailedErr(stage, lerr).msg
	if stage == worktreeSetupStage {
		if i := strings.Index(msg, worktreeSetupOutputMark); i >= 0 {
			msg = msg[:i]
		}
	}
	return msg
}
