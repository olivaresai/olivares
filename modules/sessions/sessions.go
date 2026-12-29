// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stripe/smokescreen/pkg/smokescreen"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/skillset"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// Name is the module's globally unique identifier (the runtime registry key).
const Name = "olivares.sessions"

// Namespace is the module's store and API namespace.
const Namespace = "sessions"

// Recency windows for deriving the Claude Code state from last activity. They
// are display heuristics applied at read time, never stored, so the state is
// always accurate to the moment and the module never fabricates a lifecycle.
const (
	defaultActiveWindow = 2 * time.Minute  // events within → active
	defaultIdleWindow   = 30 * time.Minute // within → idle; beyond → ended
)

// Module is the live-operation/sessions module.
type Module struct {
	*Dependencies
	engineDependencies bool
	wikiSkills         func(context.Context, api.ModuleContext, skillset.Target) (skillset.Assignment, error)
	// folderGuard says which folders a stored grant guards (UseFolderGuard); nil guards none.
	folderGuard FolderGuard
	// holdSweepCancel ends the legal-hold sweep and waits for it (legal_hold_enforce.go).
	holdSweepCancel func()
	// controls are the stored controls the composition root registered (stored_controls.go).
	controls storedControls
	// ownerNames reads the names of the people who own folders (UseOwnerNames); nil names none.
	ownerNames OwnerNames
	// peopleWhoLeft reads which owners of folders left the organization (UsePeopleWhoLeft);
	// nil lists no other person's home.
	peopleWhoLeft PeopleWhoLeft
	// actorRoles reads the role labels of actors who configured an owned folder before
	// upgrade (UseActorRoles); nil falls back to "administrator".
	actorRoles ActorRoles

	// folderBackups are the server's backups (UseFolderBackups); nil restores no folder.
	folderBackups FolderBackups

	// savedCommandsMu makes one change of saved commands at a time (quick_commands.go).
	savedCommandsMu sync.Mutex

	// toolUpdates are the tools an update is replacing in place (HoldToolForUpdate).
	toolUpdates sync.Map

	// WorkspacePageView may decorate a page after authorization and pagination.
	WorkspacePageView func(context.Context, api.ModuleContext, WorkspacePage) (any, error)

	publishObservation func(context.Context, event.Event) error
	log                *slog.Logger

	// egressResolver is nil outside tests: it answers each session proxy's one lookup of its
	// destinations (egress.Policy.Resolver), so that no test's verdict depends on the host's DNS.
	// Every module this package's tests build gets one (testEgressResolverFor).
	egressResolver smokescreen.Resolver

	// engineKeyFault is nil outside tests: a test makes one step of the engine key
	// adoption fail ("bind", "audit") to prove what a failure leaves (engine_key_offer.go).
	engineKeyFault func(step string) error

	clock  model.Clock
	broker *broker

	// toolReleases are the versions the launches' probes read (tool_release.go).
	toolReleases toolReleaseCache

	activeWindow time.Duration
	idleWindow   time.Duration

	// workOutboxNudge is this module's outbox pump wake-up (communication_tx.go): each engine's
	// pump registers on its own module, so two engines in one process never wake each other.
	workOutboxNudge atomic.Value // func()
	// workOutboxInserts counts the work-outbox rows communication transactions insert. A mutation that
	// saw it move wakes the pump after it commits, never at the insert (communication_tx.go).
	workOutboxInserts atomic.Uint64 //nolint:unused // used by modules/sessions/communication_tx.go (//go:build enterprise)

	// rawWrites serializes the raw file writes of one path and keys their versions (workspace_precondition.go).
	rawWrites rawWriteLedger
	// useRefused paces the ledger entries of refused folder uses (workspace_use_refused.go).
	useRefused useRefusedLedger
	// runCreates remembers recent Idempotency-Key run launches for retry replay (run_idempotency.go).
	runCreates runIdempotencyLedger

	// rt is the OPERATE runtime (governed Claude Code session lifecycle):
	// the deny-closed launch seams and the in-memory registry of live processes.
	rt *runtimeState
	// previews are the open browser previews of session ports (preview.go).
	previews previewGrants
	// terminals are the open shells of the console's terminal (terminal.go).
	terminals terminalHub
	// processView ends the children that see the host's processes once a second person
	// joins (process_view_watch.go).
	processView     processViewWatch
	profileCatalogs profileCatalogCache
	// sftpCfg is the SFTP and SCP access to a folder, off unless WithSFTP named an address;
	// sftp is the running listener, nil while it is off or could not start (sftp.go).
	sftpCfg sftpConfig
	sftp    atomic.Pointer[sftpService]
	// protocolBindingSpecValidators are server-owned K5 capability witnesses,
	// keyed by protocol. Browser/CLI input is never trusted as validation.
	protocolBindingSpecValidators map[BindingProtocol][]ProtocolBindingSpecValidator //nolint:unused // used by modules/sessions/communication_binding_spec_validation.go (//go:build enterprise)
	// accountsRoot is the directory this node creates provider account homes
	// under, late-bound by the composition root (provider_account_home.go).
	// Empty is deny-closed: the home-creation verb refuses and names the missing
	// wiring, because a directory nobody configured is a directory nobody meant.
	accountsRoot string
	// persons is the roots of people's homes on this server (persons_cover.go).
	persons               *PersonsRoots
	homesFolders          []string // the homes folders named (nameHomesFolder), made by MakeHomesFolders
	accountHomeCheckpoint func(string) error
	// profileHomesRoot is where this node creates the HOME of a profile that signs
	// in with the tool's own login and names no home (provider_profile.go). Empty
	// refuses such a profile: the engine user's own home is never handed out.
	profileHomesRoot string
	// toolLoginsRoot is where the tools' own logins live on this node
	// (<data-dir>/tool-logins, ToolLoginHome). Empty refuses an own-login profile
	// that names no homes; the engine user's own home is never used.
	toolLoginsRoot string
	// managedToolRoot is where this server installs the official tools
	// (<data-dir>/tools, WithManagedToolRoot); "" offers none in a person's terminal.
	managedToolRoot string
	// managedStopAdmissionTimeout is the configured T
	// (WithManagedStopAdmissionTimeout); zero selects the module default.
	managedStopAdmissionTimeout time.Duration
	// holdGate is the legal-hold gate for folder edits (workspace_records.go); nil = no holds.
	holdGate HoldGate
	// holdDetachMu guards post-exit / retry hard-link detachment state per tenant across
	// EnforceLegalHoldsReport and the background legal-hold sweep.
	holdDetachMu      sync.Mutex
	holdDetachPending map[model.TenantID]bool
	holdSweptFolders  map[model.TenantID]string
	holdNotDetached   map[model.TenantID][]NotDetachedFile
	// scheduler drives K3 recurring session schedules (schedule_worker.go).
	scheduler *ScheduleWorker

	// netfolderHost is the optional host mount helper seam for network folders (netfolder_api.go).
	// When nil, POST refuses requests that need a host mount or carry smb_password and only
	// registers folders declared with host_already_mounted=true.
	netfolderHost NetfolderHost
	// netfolderStatus reads this host's network folders where no helper does (WithNetfolderStatus).
	netfolderStatus func(context.Context) (map[string]NetfolderHostStatus, error)
	// netfolderMountRoot overrides defaultNetfolderMountRoot when configured (e.g. in tests).
	netfolderMountRoot string

	mu     sync.Mutex
	cancel func()
	// follower is this server's part among servers that lead in turn (takeover.go), nil for a
	// server on its own.
	follower *follower
}

var (
	_ sdk.Module       = (*Module)(nil)
	_ api.Module       = (*Module)(nil)
	_ api.DataConsumer = (*Module)(nil)
)

// New returns a sessions module with default windows, a fresh stream broker, and
// a DENY-CLOSED operate runtime (no runner / no credential source ⇒ no session
// launches). The composition root wires the concrete runner + WIF credential
// source via Option late-binds the governance gates. Existing callers that
// pass no options keep the observe-only behavior.
func New(opts ...Option) *Module { return newModule(nil, false, opts...) }

// NewWithDependencies creates an engine-composed sessions module. Boot assembles d
// before runtime Init; recovery ports must be complete before leadership starts.
// Each port is read-only once its first consumer can run; the pointer stays stable.
// Constructor options describe node configuration and standalone test adapters;
// they write the same dependency record, never a second set of runtime ports.
func NewWithDependencies(d *Dependencies, opts ...Option) *Module {
	return newModule(d, true, opts...)
}

// testEgressResolverFor is nil outside tests. This package's tests set it before any module is
// built (egress_resolver_test.go), so that every module they build, whatever constructor or
// harness it comes from, resolves its session proxies' destinations without the host's DNS.
var testEgressResolverFor func() smokescreen.Resolver

func newModule(d *Dependencies, engineDependencies bool, opts ...Option) *Module {
	rt := newRuntimeState(d)
	d = rt.Dependencies
	m := &Module{Dependencies: d, engineDependencies: engineDependencies,
		clock: model.SystemClock{}, broker: newBroker(), activeWindow: defaultActiveWindow, idleWindow: defaultIdleWindow, rt: rt,
		persons: &PersonsRoots{}}
	m.persons.warn = m.warnf
	m.persons.toolExclusions = m.toolPathExclusions
	if testEgressResolverFor != nil {
		m.egressResolver = testEgressResolverFor()
	}
	for _, o := range opts {
		o(m)
	}
	d.normalize()
	return m
}

// Descriptor returns the module's self-description.
func (m *Module) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name:        Name,
		Version:     "0.1.0",
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeModule,
		Title:       "Live operation & sessions",
		Description: "Tracks the live operation of each agent session (current action, tokens/cost, state, timeline) and streams it to the API.",
	}
}

// UseData receives the tenant-scoped data handle from the engine boot.
func (m *Module) UseData(d api.ModuleData) { m.Data = d }

// Init subscribes to the observation stream. Sessions cares about all three
// observation types: edges (a session's actions), cost samples (its live spend)
// and findings (its anti-evasion/health signals).
func (m *Module) Init(_ context.Context, host sdk.Host) error {
	m.log = host.Logger()
	m.publishObservation = host.Publish
	cancel, err := host.Subscribe(
		[]event.Type{event.TypeEdgeObserved, event.TypeCostSampled, event.TypeFindingReported},
		m.onEvent,
	)
	if err != nil {
		return err
	}
	m.cancel = cancel
	return nil
}

// Start launches active lifecycle checks when composition binds owner-standing
// checks or an emergency-stop sweep. Idle runs lose access without needing a tool
// call. A standalone observe-only module starts no sweep; the SSE broker stays lazy.
//
// Engine-composed modules refuse missing required ports before lifecycle work.
// Once validated, the sweep starts before best-effort approval recovery: an emergency stop reaches
// running sessions even when the recovery of waiting launches cannot run. Start
// never fails over that recovery (RecoverWaitingLaunchesForAllTenants), nor over
// reading the runs a crashed engine left running as stopped (stopOrphanedRuns).
//
// All of it is takeOver, which a server that leads in turn with others runs when its turn comes
// (follow), and not because it started.
func (m *Module) Start(ctx context.Context) error {
	if err := m.checkDependencies(); err != nil {
		return err
	}
	m.reportOptionalDependencies()
	if m.Data == nil && m.log != nil {
		m.log.Warn("sessions: started without a data handle; live operation will not persist")
	}
	if m.follow(ctx) {
		return nil
	}
	m.rt.leads.set(nil, false)
	m.takeOver(ctx, m.sweepRunFiles, func() {})
	return nil
}

// RecoverWaitingLaunchesForAllTenants resumes watching launches awaiting approval,
// in every tenant the composition names (Dependencies.ApprovalRecoveryTenants), and
// resumes the runs the engine's own stop ended (resumeEngineStoppedRuns). It is best
// effort: a tenant list or a tenant it cannot read is logged, the other tenants
// still recover, and the next start or leader promotion tries again. Composition
// calls it on promotion only after the module has started; takeOver also calls it. While no
// session may start here (leaderGate) it does nothing: takeOver comes after.
func (m *Module) RecoverWaitingLaunchesForAllTenants(ctx context.Context) {
	if m.rt.ApprovalRecoveryTenants == nil || m.rt.leads.refusal() != nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: cannot list the tenants whose launches wait for an approval; they resume at the next start or leader promotion",
			"err", redactErr(err))
		return
	}
	for _, tenant := range tenants {
		if err := m.RecoverWaitingLaunches(ctx, tenant); err != nil {
			m.warnf("sessions: cannot recover this tenant's launches that wait for an approval; they resume at the next start or leader promotion",
				"tenant", tenant.String(), "err", redactErr(err))
		}
	}
	m.resumeEngineStoppedRuns(tenants, nil)
	m.startLimitResumeWorker(tenants)
	if m.Data != nil {
		_ = m.ScheduleWorker().Start(ctx)
	}
}

// Stop unsubscribes, terminates every supervised Claude Code process (their
// durable rows stay; a later op lazily reconciles an orphan, and resume recovers
// the conversation), and closes the broker, ending any live SSE streams.
func (m *Module) Stop(ctx context.Context) error {
	m.mu.Lock()
	turns := m.follower
	m.follower = nil
	m.mu.Unlock()
	turns.stop(ctx)
	if m.rt != nil {
		// First, before any context the waiting starts hang on ends: each start that waits for
		// its turn ends as the engine's own stop, and is resumed when the engine starts again.
		m.rt.starts.shutdown()
		m.BeginStop(ctx)
		m.endStartWork() // joined below, with the runs' follow-up work
	}
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	sched := m.scheduler
	m.mu.Unlock()
	if sched != nil {
		_ = sched.Stop(ctx)
	}
	if cancel != nil {
		cancel()
	}
	if m.rt != nil {
		m.stopDeferredSettlementWorker()
		m.stopLimitResumeWorker()
		m.stopApprovalWorkers(ctx)
		m.stopPush(ctx)
		m.stopStopSweep() // end the active kill-switch sweep before tearing down runs
		m.stopLegalHoldSweep()
		m.terminals.closeAll("shutdown")
		m.stopSFTP()
		stopErr := m.stopAllRuns(ctx)
		// The next start continues what its row says that this engine stopped, so a stop that somebody
		// asked for since, and that no row has yet, is recorded now (holdStop). Bounded: the database
		// may be away.
		sctx, cancelSettle := context.WithTimeout(ctx, m.rt.waitDelay)
		m.sweepDeferredSettlements(sctx)
		cancelSettle()
		stopErr = errors.Join(stopErr, m.awaitRunFollowUps(ctx))
		turns.finish()
		m.broker.close()
		return stopErr
	}
	m.broker.close()
	return nil
}

// startRunFollowUp runs fn off the caller's path while Stop has not begun joining follow-up work.
func (m *Module) startRunFollowUp(fn func()) {
	m.rt.mu.Lock()
	if m.rt.followStopped {
		m.rt.mu.Unlock()
		return
	}
	m.rt.followWG.Add(1)
	m.rt.mu.Unlock()
	go func() {
		defer m.rt.followWG.Done()
		fn()
	}()
}

// awaitRunFollowUps stops new tracked follow-up work and waits, within ctx, for work already in
// flight (followWG). It runs once every run is stopped: an engine stop settles a run without a
// report, and a stopped run's context ends the queue's send. Work still running when ctx ends
// reads a store that is about to close: that is an error, which the engine logs as it closes.
func (m *Module) awaitRunFollowUps(ctx context.Context) error {
	m.rt.mu.Lock()
	m.rt.followStopped = true
	m.rt.mu.Unlock()
	done := make(chan struct{})
	go func() { m.rt.followWG.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("sessions: background work was still running when the wait for it ended: %w", ctx.Err())
	}
}

// onEvent dispatches a delivered observation to the live-state updaters.
func (m *Module) onEvent(ctx context.Context, e event.Event) error {
	if m.Data == nil || e.SessionProjection {
		return nil
	}
	// B2: the HOST-stamped registration snapshot decides the row an observation
	// folds into (live_scope.go). It is read from the envelope the engine built,
	// never from the payload; a pushed collector envelope arrives with it nil.
	reg := e.SourceRegistration
	switch e.Type {
	case event.TypeEdgeObserved:
		if edge, ok := event.EdgeOf(e); ok {
			return m.foldEdge(ctx, e.Tenant, reg, edge)
		}
	case event.TypeCostSampled:
		if cost, ok := event.CostOf(e); ok {
			return m.foldCost(ctx, e.Tenant, reg, cost)
		}
	case event.TypeFindingReported:
		if f, ok := event.FindingOf(e); ok {
			return m.foldFinding(ctx, e.Tenant, reg, f)
		}
	}
	return nil
}

// tenantOf resolves an event's string tenant reference to a usable business
// TenantID, or false to skip (placeholder label or the system tenant).
func tenantOf(ref string) (model.TenantID, bool) {
	t, err := model.ParseTenantID(ref)
	if err != nil || t.IsZero() || t.IsSystem() {
		return "", false
	}
	return t, true
}
