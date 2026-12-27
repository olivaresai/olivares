// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	obstrace "github.com/olivaresai/olivares/core/observability/trace"
	"github.com/olivaresai/olivares/core/store"
)

// Dependencies is the engine's single sessions dependency set. The engine owns
// its assembly before runtime Init, including the recovery ports needed before
// leadership acquisition. Ports are read-only after their first consumer starts;
// Start checks required ports without replacing or mutating this record.
// Optional ports retain their existing OFF, refusal, or default behavior.
type Dependencies struct {
	// ActiveUserCount reads the authentication directory, bounded at the requested count.
	// Missing or failed reads close legacy ownerless logins to everyone except administrators.
	ActiveUserCount func(context.Context, int) (int, bool, error)

	// GitAttribution reads only the effective commit mode. The engine owns the
	// org/template lookup so workspace-scoped callers keep their confinement.
	GitAttribution func(context.Context, model.TenantID, string) (string, error)
	// Data retains ordinary tenant service/standing guards. RecoveryData is the
	// distinct custody-only, residency-guarded handle used during promotion;
	// runtime mint/renew must never inherit its service-suspension bypass.
	Data                             api.ModuleData
	Standing                         auth.StandingReader
	RecoveryData                     api.ModuleData
	WorkspaceSnapshotAuthority       func(context.Context, model.TenantID, auth.Principal, string, model.ID) (string, error)
	WorkIdentity                     WorkIdentityResolver
	WorkContent                      WorkContentGuard
	WorkEventSink                    WorkEventSink
	WorkAuthorizer                   WorkAuthorizer
	LauncherStanding                 LauncherStanding
	OrchestrationScopes              OrchestrationWorkScopeSource
	WorkOutboxAuthority              WorkOutboxClaimPolicy
	ProtocolBindingReconciler        ProtocolBindingRemoteReconciler
	ProtocolLocalResourceResolver    ProtocolLocalResourceResolver
	ProviderSources                  ProviderSourceResolver
	ToolLogin                        ToolLoginStatus
	ProfileLogin                     ProfileLoginStatus
	AccountLogin                     AccountLoginFile
	ServerToolLogin                  ServerToolLoginHome
	ServerLoginOpen                  ServerLoginPolicy
	AccountSignIn                    AccountSignIn
	CommunicationSealer              CommunicationContentSealer
	CommunicationAuthority           *CommunicationRequestAuthority
	CommunicationDirectoryResolver   DirectorySnapshotResolver
	CommunicationAudienceAttestor    PublicationAudienceAttestor
	CommunicationGrantClosure        ChannelGrantSubjectClosureResolver
	CommunicationReadAuthorizer      CoreEntityReadAuthorizer
	CommunicationOperationAuthorizer CoreEntityOperationAuthorizer
	CommunicationGuardData           communicationGuardReconciliationData
	CommunicationStoreReadiness      CommunicationStoreReadinessWitness
	CommunicationPumpReadiness       CommunicationPumpReadinessWitness
	ManagedStopAuthority             *ManagedStopAuthority
	CursorKeyring                    *CursorTokenKeys
	Runner                           Runner
	RunPlacement                     RunPlacement
	SessionMCP                       SessionMCPLaunchSource
	SessionToolsChanged              SessionToolsNotifier
	SessionDecoys                    SessionDecoySource
	GitRead                          SessionGitReadSource
	GitReadDataDir                   string
	ApprovedRemotes                  SessionApprovedRemotes
	CredentialBroker                 SessionCredentialBroker
	Creds                            CredentialSource
	LaunchGate                       LaunchGate
	CancelSessionApprovals           func(context.Context, model.TenantID, []string, string, string) error
	StopGate                         StopGate
	PreviewGate                      PreviewGate
	Recorder                         Recorder
	Classifier                       Classifier
	CostSink                         SessionCostSink
	ListPricer                       ListPricer
	LimitResets                      LimitResetSource
	SessionFacts                     SessionFactsSource
	AccountUsage                     AccountUsageSource
	AccountPlan                      AccountPlanSource
	// RecordQuotaHeaders feeds vendor rate-limit/quota HTTP response headers observed by
	// a session's egress proxy back into the provider quota cache (U7 / G6).
	RecordQuotaHeaders func(driver, configDir string, headers http.Header, now time.Time)
	// OnRunEnded is called once a supervised session process exits and finalizes, before
	// finalizedCh closes, so ephemeral session resources (such as one-use request_secret
	// entries and 0400 files) are wiped immediately when the session ends.
	OnRunEnded func(ctx context.Context, tenant model.TenantID, runRef string)
	// OnSessionRevoked is told of each session that was taken from the person who started it,
	// once its process is gone (session_revoked.go). The run's finalizer waits for it, so it
	// must return at once. Nil tells nobody.
	OnSessionRevoked          func(SessionRevocation)
	WorkSessionCreds          WorkSessionCredentialSource
	CommunicationSessionCreds CommunicationSessionCredentialSource
	// The enabled bit distinguishes an intentional K3 OFF posture from a lost
	// issuer on a configured deployment; the latter remains deny-closed.
	CommunicationCredentialsEnabled   bool
	RecoveryWorkSessionCreds          WorkSessionCredentialSource
	RecoveryCommunicationSessionCreds CommunicationSessionCredentialSource
	ProgramResolver                   func(driver string) string
	VersionProgramResolver            func(context.Context, string, string) (string, error)
	InstalledVersions                 func(ctx context.Context, driver string) ([]string, error)
	// detectedPrograms lists the executables the engine itself detects for a tool, without
	// running any; probeProgram runs one exact path's bounded version probe, confined like
	// every tool probe (WithToolBinaries, provider_profile_launch_terms.go). Nil refuses a
	// profile's binary path, when it is chosen and when it would be used.
	detectedPrograms func(ctx context.Context, driver string) ([]string, error)
	probeProgram     func(ctx context.Context, driver, path string) (ProbedProgram, error)
	// ToolCompatibility answers, for a tool, the installer inventory's compatibility state and
	// sentence of the release a new session of it runs, and that release's version
	// (WithToolCompatibility). Nil reports none.
	ToolCompatibility func(ctx context.Context, driver string) (state, note, version string)
	ApprovalGate      ProviderApprovalGate
	// PushSender tells a person's browsers, tab closed, that a session needs them or has
	// ended (push.go). Nil is a server without Web Push: the routes answer 503, nothing is sent.
	PushSender PushSender
	// NotificationAllowed reads the launcher's event choices and quiet hours immediately before delivery.
	NotificationAllowed func(context.Context, model.TenantID, string, string) (bool, error)
	// Mailer mails a person at their own account address through the deployment's mail
	// (session_mail.go). Nil is a server without mail settings: GET /email answers 503 and
	// nothing is mailed.
	Mailer SessionMailer
	// EmailAllowed reads the launcher's Email column and quiet hours immediately before a
	// mail. Nil mails nothing: email is opt-in.
	EmailAllowed  func(context.Context, model.TenantID, string, string) (bool, error)
	ProviderVault ProviderSecretVault
	// MaskSealer is the secret store's sealer: a launch keeps the values it hands its session
	// sealed with it in its run's own account (tool_files_kept.go), so the mask of the tool's files
	// knows the very values the session was given, after a crash and in a backup. Nil: a launch keeps
	// none, and what it forwarded cannot be known again after a crash.
	MaskSealer auth.SecretSealer
	// FolderRemoteHook keeps the publication path in step with a registered folder's own
	// remote (workspace_remote.go). Nil: a remote is stored and nothing publishes to it.
	FolderRemoteHook FolderRemoteHook
	// SecretGrants answers which secrets that agents use a grant gives a launcher
	// (session_secret_grants.go). Nil gives nobody one.
	SecretGrants  SessionSecretGrants
	ProviderProbe ProviderProbe
	HostTools     HostToolObserver
	// SessionAccessCheck terminates runs whose current owner loses access.
	SessionAccessCheck      func(context.Context, model.TenantID, string) (auth.SessionScope, string, error)
	Tracer                  *obstrace.Provider
	ApprovalRecoveryTenants func(context.Context) ([]model.TenantID, error)
	// RestoredFromBackup reports whether a restore brought this estate back since the last
	// serving start (dr.RestoredSessionsMarker), and RestoredRunsStopped tells the composition
	// that every run the restore brought back is stopped (stopRestoredRuns). Nil: never restored.
	RestoredFromBackup  func() bool
	RestoredRunsStopped func()
	// RestoredHomes names the data subtrees a restore put at another path than they had on the
	// server that took the backup, each as where it lay there (From) and where it lies in this
	// data directory (To), and done, which the first serving start calls once it moved the homes
	// the store names under them (relocateRestoredHomes). A nil done: nothing was restored
	// elsewhere. Nil: never restored.
	RestoredHomes func() (trees []RestoredTree, done func(), err error)
	// TurnBegins and TurnEnds start and end what else the composition runs on this machine only while
	// this server leads in turn with others (follow): the first is called beside each takeover, the
	// second when another server leads. Nil: nothing.
	TurnBegins, TurnEnds func()
	// RegisteredFolderTenants are the tenants whose registered folders a folder may not
	// overlap (workspace_folder_overlap.go). Nil compares a folder with its own tenant's only.
	RegisteredFolderTenants func(context.Context) ([]model.TenantID, error)
	QueuedCredentialCapture func(context.Context, auth.QueuedCredential) (auth.QueuedCredential, error)
	// LaunchCredentialRelease withdraws, when a run ends, the launch credential the
	// composition minted for it alone (a recurring session schedule's start), so none
	// outlives its run. Nil: nothing is minted for one run, so nothing is withdrawn.
	LaunchCredentialRelease   func(context.Context, model.TenantID, string) error
	ProviderApprovalPolicy    ProviderApprovalPolicy
	ProviderApprovalPrincipal func(context.Context, model.TenantID, string) (auth.Principal, auth.SessionScope, error)
	QueuedLaunchAuthorization func(context.Context, model.TenantID, auth.QueuedCredential, string, model.ID) (auth.Principal, error)

	// SteerOthers is the Business edition's oversight: with it, a caller the admission seam
	// admits for sessions:run:admin on a session's folder reaches a session another person
	// started, to read it and to act on it (readableRuns, refuseUnreachedRun), asked on each
	// call. Nil, or an error (a license that does not cover it), keeps every person, an
	// administrator included, to the sessions they started: another person's session answers
	// 404 (edition_steering.go).
	SteerOthers func() error

	// WorkItems asks the current license whether the stored work items are read: the
	// answer of their GET routes, so a selection by work item follows those reads. A
	// missing port refuses the capability.
	WorkItems func() error

	// SecretAttach is the edition's answer to a launch or a resume that attaches secrets of
	// the tenant's store (secret_env, after the grants took theirs, Engineer),
	// asked on each such launch. An error refuses the launch with it: the composition root
	// binds the route gate's answer for the capability's writes, so a Community build
	// answers 403 edition_required naming Engineer. Nil asks nothing: the module attaches.
	SecretAttach func() error

	// OrganizationKeys is the edition's answer to a key nobody owns, added and shared by an
	// administrator or helpdesk for the organization (Olivares AI Engineer; assigned in
	// Business, P12), asked when one is added or shared. An error (a build or a license
	// that does not hold it) refuses both, and that refusal is the answer: Community has no
	// organization keys, and every key a person adds is their own (P1). Nil asks nothing.
	OrganizationKeys func() error

	// LimitResumeEdition is the edition's answer to continuing a session after its usage limit
	// resets (row U3, Olivares AI Engineer): scheduling at_reset, turning automatic
	// resume on, and the background auto-resume sweep. Nil falls back to the route gate when
	// served.
	LimitResumeEdition func() error

	// ProviderInference is the edition's answer to an engine-internal model call on a provider
	// record's key: a routing policy run and an Ask Olivares turn (Olivares AI
	// Engineer), asked each time a key is opened for one (OpenProviderKey). Unlike the other
	// edition answers, nil refuses: it would open a key, and a build that does not say it holds
	// the capability does not.
	ProviderInference func() error

	// PreparedAccounts is the edition's answer to preparing a person's own provider sign-in on
	// their behalf so its owner confirms it once in their private home (Olivares AI
	// Business). An error refuses POST /provider-accounts with owner_id; nil asks nothing.
	PreparedAccounts func() error

	// UsageOfOthers is the Engineer edition's, Business included: it lets GET /usage total the
	// runs of other people the caller may read, asked on each call. Nil, or an error (a license
	// that does not cover it), keeps the read to the caller's own runs
	// (runtime_usage_read.go).
	UsageOfOthers func() error

	// CostOfOthers is the Business edition's: with it, a total over other
	// people's runs carries their cost. Nil, or an error, leaves the cost out of every total
	// that holds other people's runs, the caller's own runs in it included: an Engineer
	// administrator sees each person's and the organization's runs and tokens and no cost. A
	// total of the caller's own runs keeps their cost.
	CostOfOthers func() error

	// SecretUsesOf lists what the store counted of the secrets opened for one person in one
	// scope: per secret and consumer, the uses, the first and the latest (core/auth
	// PersonUseCounts). GET /usage/secrets reads the caller's own through it,
	// never another person's and never a value. Nil is a node with no sealed store: that read
	// answers 503.
	SecretUsesOf func(ctx context.Context, scope model.TenantID, person model.ID) ([]auth.SecretUseCount, error)

	// PersonLimits is the store of the limits the server sets per person:
	// the spend limits of the apps gateway's admin API, read, set and removed on GET, PUT and
	// DELETE /usage/limits (usage_limits.go). Nil answers 503 there.
	PersonLimits PersonLimits

	// SpendLimitsForOthers is the Business edition's: setting a limit for
	// another person on PUT /usage/limits. Nil, or an error, refuses it with 403
	// edition_required naming Business; a person's own limit does not ask it.
	SpendLimitsForOthers func() error

	// Suspended is the circuit breaker's answer about a running session (turn_suspended.go);
	// nil suspends nobody.
	Suspended TurnSuspended

	// TurnBudget asks the spend limits and budgets before each turn of a running session
	// (turn_budget.go). Nil asks nothing.
	TurnBudget TurnBudget

	// ProfileAccess decides who may use which provider profile and AI tool
	// (provider_profile_access.go). The engine requires it (dependencyChecks); a module built
	// without one, as the sessions tests build it, leaves every profile and tool open to
	// whoever holds the route's permission.
	ProfileAccess ProfileAccess

	// SeatAssignments retires, at the upgrade, the assignments that shared a subscription seat
	// between people (provider_profile_seat.go retireSharedSeats). The engine requires it; a
	// module built without one, as the sessions tests build it, retires nothing.
	SeatAssignments SeatAssignmentRetirer

	// ProvidersGranted reports whether the license keeps the Business rule of earlier releases
	// on (every organization provider closed until assigned), also after it lapsed. Only the
	// upgrade asks it, so what that rule kept closed is stored as closed (adoptPerKeySharing).
	ProvidersGranted func() bool

	// ProvidersEdition reports whether the live license covers Business. It chooses the wording
	// of a refusal and keeps an upgrade from opening what Business held; it opens nothing. Nil
	// takes ProvidersGranted.
	ProvidersEdition func() bool

	// TenantPeople lists a tenant's people, so a lift of a stored restriction says before it
	// runs whom it opens to (restriction_lift.go). Nil: the preview names no one and the lift
	// is refused, 503.
	TenantPeople func(context.Context, model.TenantID) ([]auth.Person, error)

	// AssignedProviderRecords lists the organization provider key references (prv_...) in a
	// tenant that currently carry at least one enabled allow assignment, so startup
	// reconciliation and tool installation can prepare canonical profiles on those keys for
	// installed compatible tools. Optional: nil skips automatic profile preparation.
	AssignedProviderRecords func(context.Context, model.TenantID) ([]string, error)

	// ModelAccess decides who may run which model (provider_model_access.go). Optional: a
	// build without the models module launches on any model, exactly as before.
	ModelAccess ModelAccess

	// SourceAccess decides the organization's source bindings (Olivares AI Engineer) on the
	// model, provider and MCP servers a session uses (source_use.go): at launch, at resume and
	// at each request to its provider. Optional: a build without source bindings has none to
	// decide.
	SourceAccess SourceAccess

	// EgressContentPolicies resolves optional per-session DLP and prompt-injection
	// inspection hooks for the session's egress proxy (egress_dlp.go). Optional: nil
	// keeps Community sessions unchanged with zero inspection overhead.
	EgressContentPolicies EgressContentPolicySource

	// EgressContentEdition reports whether the active edition permits per-session egress
	// content inspection (Olivares AI Engineer and above). Returning a non-nil error keeps
	// inspection disabled so lower editions stay zero-overhead pass-through.
	EgressContentEdition func() error

	// Standards answers which department a caller belongs to and which session templates are
	// assigned to a department as its instructions and its default template
	// (department_standards.go). Optional: a build without it launches every session exactly
	// as before.
	Standards DepartmentAssignments
	// ConnectionSecrets opens one connection/<name> entry of the deployment's secret store
	// (cmd/olivares/connectionsecrets.go) and no other: the door the Business connections
	// broker reads a connection's credential through. nil leaves a credential unreadable.
	ConnectionSecrets func(context.Context, string) ([]byte, error)
	// CutSessionApprovals closes what CancelSessionApprovals closes, for a session whose
	// engine died, and reports how many requests were still waiting for a person: the
	// recovered run and its continuation then say that the request was cut. nil leaves
	// those requests to expire, as before.
	CutSessionApprovals func(context.Context, model.TenantID, []string, string, string) (int, error)
	// CutApproval closes one request the engine's stop took from the call that waited on it,
	// and reports whether it had no answer: a request its own call withdrew is then recorded
	// as closed by the restart. nil leaves it as it is.
	CutApproval func(context.Context, model.TenantID, string, string, string) (bool, error)

	// ScheduleLeader optionally gates recurring session schedules on cluster leadership.
	// Nil falls back to ManagedStopAuthority.elector when set, or single-node active.
	ScheduleLeader store.LeaderElector
	// ScheduleEdition optionally returns the live license edition for recurring schedules.
	// Below Engineer, the worker never fires schedules.
	ScheduleEdition func() string
	// ScheduleOwnerResolver optionally verifies live owner standing and reconstructs the
	// owner's current Principal before firing a recurring schedule.
	ScheduleOwnerResolver func(ctx context.Context, tenant model.TenantID, ownerUserID model.ID) (auth.Principal, bool, error)
	// ScheduleRunController optionally overrides active-run lookup, cancel, and launch for
	// recurring schedules (used by tests; production defaults to Module's standard run path).
	ScheduleRunController ScheduleRunController
	// SchedulePollInterval optionally overrides the recurring-schedule tick interval (default 15s).
	SchedulePollInterval time.Duration
	// ScheduleNodeID optionally sets the node label stamped on claimed schedule leases.
	ScheduleNodeID string
	// ScheduleBudgetChecker optionally checks pre-fire Engineer quota (U3) or Business
	// budget (U5) before launching a scheduled session. Errors fail closed.
	ScheduleBudgetChecker ScheduleBudgetChecker
	// ScheduleSecurityBreaker optionally consults the commercial runtime circuit breaker
	// (R27) before launching a scheduled session. Open or unreadable state fails closed.
	ScheduleSecurityBreaker ScheduleSecurityBreaker
	// ScheduleRules optionally holds recurring schedules to the rules the organization sets for
	// them, when one is saved or activated and at every start. Unreadable rules fail closed.
	ScheduleRules ScheduleRules
	// ScheduleMaxFiresPerDay optionally overrides the rolling 24h fire cap per schedule (default 24).
	ScheduleMaxFiresPerDay int
	// ScheduleMaxConcurrentOwner optionally overrides the per-owner concurrent scheduled run cap (default 3).
	ScheduleMaxConcurrentOwner int
	// ScheduleMaxConcurrentTenant optionally overrides the per-tenant concurrent scheduled run cap (default 16).
	ScheduleMaxConcurrentTenant int
	// ScheduleCompletionDeliverer optionally delivers minimal-data completion summaries for
	// scheduled runs to their configured K3 delivery_channel_id.
	ScheduleCompletionDeliverer ScheduleCompletionDeliverer
	// ScheduleConsoleBaseURL optionally sets the console base URL used in completion deep-links.
	ScheduleConsoleBaseURL string

	// BridgeEdition optionally returns the live license edition for bidirectional thread
	// bridges (K3 + R18/R19). Below Engineer, inbound delivery and mutating bridge writes
	// refuse fail-closed with 403 edition_required naming Olivares AI Engineer.
	BridgeEdition func() string
	// BridgeOwnerResolver optionally verifies live user standing and reconstructs the
	// mapped user's Principal for inbound thread bridge messages. Nil falls back to
	// ScheduleOwnerResolver when set, or fails closed.
	BridgeOwnerResolver func(ctx context.Context, tenant model.TenantID, userID model.ID) (auth.Principal, bool, error)
	// BridgeContentInspector optionally plugs in Business content-firewall inspection
	// (R27, enterprise/contentfirewall) on inbound thread messages.
	BridgeContentInspector BridgeContentInspector
	// BridgeSteeringGate optionally plugs in Business cross-user session-steering
	// authorization (O1, enterprise/sessionsteering) for shared thread bridges.
	BridgeSteeringGate BridgeSteeringGate
	// BridgeTurnInjector optionally overrides how accepted inbound thread messages are
	// delivered into the bound session run (tests inject a recorder).
	BridgeTurnInjector BridgeTurnInjector
	// BridgeOutboundClient optionally overrides the HTTP client used for outbound bridge
	// replies. Production defaults to core/egress.GuardedClient(false, 10*time.Second).
	BridgeOutboundClient *http.Client
}

// normalize canonicalizes absent interface ports, including typed nils. It does
// not inspect an adapter, call it, or expose any dependency value.
func (d *Dependencies) normalize() {
	fields := reflect.ValueOf(d).Elem()
	for i := 0; i < fields.NumField(); i++ {
		f := fields.Field(i)
		if f.Kind() == reflect.Interface && !communicationPortBound(f.Interface()) {
			f.SetZero()
		}
	}

	if d.Runner == nil {
		d.Runner = unwiredRunner{}
	}
	if d.Creds == nil {
		d.Creds = denyCredentialSource{}
	}
	if d.LaunchGate == nil {
		d.LaunchGate = allowLaunchGate{}
	}
	if d.StopGate == nil {
		d.StopGate = allowStopGate{}
	}
	if d.PreviewGate == nil {
		d.PreviewGate = allowPreviewGate{}
	}
	if d.Recorder == nil {
		d.Recorder = noopRecorder{}
	}
	if d.ApprovalGate == nil {
		d.ApprovalGate = denyProviderApprovalGate{}
	}
}

func (m *Module) checkDependencies() error {
	if !m.engineDependencies {
		return nil
	}
	var missing []string
	for _, check := range m.dependencyChecks() {
		if !communicationPortBound(check.port) && check.required {
			missing = append(missing, check.name+" ("+check.effect+")")
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("sessions: missing required dependencies: %s", strings.Join(missing, "; "))
	}
	return nil
}

type dependencyCheck struct {
	name     string
	port     any
	effect   string
	required bool
}

func configuredDependency(port any) any {
	switch port.(type) {
	case unwiredRunner, denyCredentialSource, allowLaunchGate, allowStopGate, noopRecorder, denyProviderApprovalGate:
		return nil
	default:
		return port
	}
}

func (m *Module) dependencyChecks() []dependencyCheck {
	d := m.Dependencies
	authority := d.CommunicationAuthority
	if !authority.bound() {
		authority = nil
	}
	cursor := d.CursorKeyring
	if !m.CommunicationCursorTokenKeyringBound() {
		cursor = nil
	}
	checks := []dependencyCheck{
		{"Data", d.Data, "persistent sessions and work", true},
		{"ActiveUserCount", d.ActiveUserCount, "one-person access to legacy provider logins", false},
		{"GitAttribution", d.GitAttribution, "commit provenance for workspace-scoped callers", false},
		{"Standing", d.Standing, "account-fenced writes", true},
		{"RecoveryData", d.RecoveryData, "residency-guarded credential recovery", true},
		{"WorkspaceSnapshotAuthority", d.WorkspaceSnapshotAuthority, "authorized workspace snapshots", true},
		{"WorkIdentity", d.WorkIdentity, "owner-bearing work commands", true},
		{"WorkContent", d.WorkContent, "durable content inspection", true},
		{"WorkEventSink", d.WorkEventSink, "work event publication", true},
		{"WorkAuthorizer", d.WorkAuthorizer, "shared work authorization", true},
		{"LauncherStanding", d.LauncherStanding, "ending a session whose person lost its folder", true},
		{"OrchestrationScopes", d.OrchestrationScopes, "orchestration work scope", true},
		{"WorkOutboxAuthority", d.WorkOutboxAuthority, "outbox claim authority", true},
		{"ProtocolBindingReconciler", d.ProtocolBindingReconciler, "authenticated remote protocol reconciliation", false},
		{"ProtocolLocalResourceResolver", d.ProtocolLocalResourceResolver, "local protocol resource authorization", true},
		{"ProviderSources", d.ProviderSources, "provider source bindings", true},
		{"ToolLogin", d.ToolLogin, "tool login resolution", true},
		{"ProfileLogin", d.ProfileLogin, "profile login checks", true},
		{"AccountLogin", d.AccountLogin, "whether an account's home holds its tool's own login", false},
		{"ServerToolLogin", d.ServerToolLogin, "sessions on the engine user's own tool login", false},
		{"ServerLoginOpen", d.ServerLoginOpen, "sessions on the engine user's own tool login", false},
		{"AccountSignIn", d.AccountSignIn, "the vendor sign-in of a person's own account", false},
		{"CommunicationSealer", d.CommunicationSealer, "communication payload sealing", false},
		{"CommunicationAuthority", authority, "authenticated communication authority", true},
		{"CommunicationDirectoryResolver", d.CommunicationDirectoryResolver, "communication audience resolution", false},
		{"CommunicationAudienceAttestor", d.CommunicationAudienceAttestor, "publication audience attestation", false},
		{"CommunicationGrantClosure", d.CommunicationGrantClosure, "communication subject closure", false},
		{"CommunicationReadAuthorizer", d.CommunicationReadAuthorizer, "external communication read authorization", false},
		{"CommunicationOperationAuthorizer", d.CommunicationOperationAuthorizer, "external communication write authorization", false},
		{"CommunicationGuardData", d.CommunicationGuardData, "communication guard repair", false},
		{"CommunicationStoreReadiness", d.CommunicationStoreReadiness, "communication store readiness", false},
		{"CommunicationPumpReadiness", d.CommunicationPumpReadiness, "communication effects", false},
		{"ManagedStopAuthority", d.ManagedStopAuthority, "fenced managed Stop", true},
		{"CursorKeyring", cursor, "signed communication cursors", false},
		{"Runner", configuredDependency(d.Runner), "session process launches", false},
		{"SessionMCP", d.SessionMCP, "session MCP configuration", true},
		{"SessionToolsChanged", d.SessionToolsChanged, "telling a live session its tool list changed", false},
		{"GitRead", d.GitRead, "session repository credentials", false},
		{"ApprovedRemotes", d.ApprovedRemotes, "approved push remotes of a confined session", false},
		{"CredentialBroker", d.CredentialBroker, "session managed credentials", false},
		{"Creds", configuredDependency(d.Creds), "legacy inference credential minting", false},
		{"LaunchGate", configuredDependency(d.LaunchGate), "governed session admission", true},
		{"StopGate", configuredDependency(d.StopGate), "emergency-stop admission", true},
		{"Recorder", configuredDependency(d.Recorder), "governed I/O evidence", true},
		{"Classifier", d.Classifier, "governed read classification", false},
		{"CostSink", d.CostSink, "session spend attribution", true},
		{"ListPricer", d.ListPricer, "token-only usage pricing", true},
		{"LimitResets", d.LimitResets, "reset times of a usage limit the tool did not name", false},
		{"AccountUsage", d.AccountUsage, "usage windows of a provider account", false},
		{"AccountPlan", d.AccountPlan, "plan of a provider account", false},
		{"WorkSessionCreds", d.WorkSessionCreds, "session work credentials", true},
		{"CommunicationSessionCreds", d.CommunicationSessionCreds, "communication session credentials", true},
		{"RecoveryWorkSessionCreds", d.RecoveryWorkSessionCreds, "work credential withdrawal during recovery", true},
		{"RecoveryCommunicationSessionCreds", d.RecoveryCommunicationSessionCreds, "communication credential withdrawal during recovery", true},
		{"ProgramResolver", d.ProgramResolver, "managed executable override", false},
		{"VersionProgramResolver", d.VersionProgramResolver, "pinned tool resolution", false},
		{"InstalledVersions", d.InstalledVersions, "the release a version ring leaves to everyone else", false},
		{"ApprovalGate", configuredDependency(d.ApprovalGate), "provider approvals", true},
		{"ProviderVault", d.ProviderVault, "provider credential custody", false},
		{"MaskSealer", d.MaskSealer, "finishing a tool file's mask after its session", false},
		{"FolderRemoteHook", d.FolderRemoteHook, "publication to a folder's own remote", false},
		{"SecretGrants", d.SecretGrants, "secrets granted to people, groups and departments", false},
		{"ProviderProbe", d.ProviderProbe, "provider connection probes", false},
		{"HostTools", d.HostTools, "host tool observation", false},
		{"SessionAccessCheck", d.SessionAccessCheck, "owner access termination", true},
		{"Tracer", d.Tracer, "session traces", false},
		{"ApprovalRecoveryTenants", d.ApprovalRecoveryTenants, "cross-tenant recovery of waiting launches and engine-stopped runs", false},
		{"RegisteredFolderTenants", d.RegisteredFolderTenants, "every organization's registered folders, which a folder may not overlap", false},
		{"QueuedCredentialCapture", d.QueuedCredentialCapture, "queued-launch credential capture", true},
		{"ProviderApprovalPolicy", d.ProviderApprovalPolicy, "provider approval policy", true},
		{"ProviderApprovalPrincipal", d.ProviderApprovalPrincipal, "provider approval identity", true},
		{"QueuedLaunchAuthorization", d.QueuedLaunchAuthorization, "queued-launch authorization", true},
		{"ProfileAccess", d.ProfileAccess, "provider profile and tool assignments", true},
		{"SeatAssignments", d.SeatAssignments, "the upgrade of a subscription seat shared between people", false},
		{"ModelAccess", d.ModelAccess, "model assignments", false},
		{"SourceAccess", d.SourceAccess, "source bindings on a session's model, provider and MCP servers", false},
		{"EgressContentPolicies", d.EgressContentPolicies, "per-session proxy DLP and prompt-injection inspection", false},
		{"Standards", d.Standards, "department instructions and default templates", false},
	}
	if d.ManagedStopAuthority != nil {
		checks = append(checks,
			dependencyCheck{"ManagedStopAuthority.resolver", d.ManagedStopAuthority.resolver, "managed Stop identity", true},
			dependencyCheck{"ManagedStopAuthority.authorizer", d.ManagedStopAuthority.authorizer, "managed Stop authorization", true},
			dependencyCheck{"ManagedStopAuthority.elector", d.ManagedStopAuthority.elector, "managed Stop fencing", true})
	}
	return checks
}

func (m *Module) reportOptionalDependencies() {
	if !m.engineDependencies || m.log == nil {
		return
	}
	var missing []string
	for _, check := range m.dependencyChecks() {
		if !check.required && !communicationPortBound(check.port) {
			missing = append(missing, check.name+" ("+check.effect+")")
		}
	}
	if len(missing) > 0 {
		m.log.Info("sessions: optional dependencies unavailable", "disabled", missing)
	}
}
