// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
)

// Name is the module's globally unique identifier (the runtime registry key).
const Name = "olivares.governance"

// Namespace is the module's store and API namespace: its entities are
// "governance.<entity>" and its routes mount under /v1/m/governance/.
const Namespace = "governance"

// The module's permissions, granted to the built-in roles by verb tier (viewer→
// read, editor→write, admin/owner→admin). Reading the identity roster and
// bindings is recon-relevant (docs/SECURITY-HARDENING.md) but read-tier and self-audited; binding
// agents, syncing the roster and authoring policy are admin-tier privileged
// mutations; requesting an approval is a write; deciding/sweeping is admin-tier.
const (
	permIdentityRead auth.Permission = "governance:identity:read"
	// permIdentityPostureRead gates the identity console's POSTURE surface (the WIF
	// object graph, the SSO connection state, the External Keys/CMEK inventory and
	// workspace residency). It is SEPARATE from permIdentityRead on purpose: the roster
	// reads above are deliberately viewer-tier (roster_identity_test.go:284 asserts it),
	// while the posture surface is NEGATIVE security posture — which workspaces have NO
	// customer-managed key, i.e. a map of where the weak link is — and is registered in
	// core/auth's privilegedReadPerms so it is granted from editor up and never to the
	// lowest viewer role. One permission for both would have had to choose between
	// breaking the roster's documented consumer and leaving the map viewer-readable.
	permIdentityPostureRead auth.Permission = "governance:idposture:read"
	permIdentityAdmin       auth.Permission = "governance:identity:admin"
	permPolicyRead          auth.Permission = "governance:policy:read"
	permPolicyAdmin         auth.Permission = "governance:policy:admin"
	permApprovalRead        auth.Permission = "governance:approval:read"
	permApprovalWrite       auth.Permission = "governance:approval:write"
	permApprovalAdmin       auth.Permission = "governance:approval:admin"
	// break-glass emergency access. Activation/revoke/review are admin-tier
	// privileged mutations; consume (recording a use under an active grant) is
	// write-tier so the bridge's editor-scoped service token can record uses;
	// reading grants and their use trail is read-tier.
	permBreakGlassRead  auth.Permission = "governance:breakglass:read"
	permBreakGlassUse   auth.Permission = "governance:breakglass:write"
	permBreakGlassAdmin auth.Permission = "governance:breakglass:admin"
	// Shared vaults (Business): the routes that make a vault and share it with users and
	// groups. Read lists vaults and their shares; write makes a vault and changes its shares
	// (share and revoke are mutations). Who may share one is also the grant at the vault
	// itself, which the handler asks.
	permVaultRead  auth.Permission = "governance:vault:read"
	permVaultWrite auth.Permission = "governance:vault:write"
	// the Claude Code managed-policy authoring tiers (the RBAC verbs the
	// console mirrors). read gates view/dry-run/validate/versions (and, the
	// signed-artifact pull + the distribution truth view); admin gates publish.
	// write gates the distribution agent's attested CHECK-IN — an editor-tier
	// machine token can report the observed config without holding publish rights.
	permClaudePolicyRead  auth.Permission = "governance:claude-policy:read"
	permClaudePolicyWrite auth.Permission = "governance:claude-policy:write"
	permClaudePolicyAdmin auth.Permission = "governance:claude-policy:admin"
	// NHI lifecycle. read gates the lifecycle list + posture; write gates the
	// owner/sponsor and rotation-policy authoring; admin gates the privileged
	// actuations (rotate, offboard, finalize, restore) and the staleness sweep.
	permNHIRead  auth.Permission = "governance:nhi:read"
	permNHIWrite auth.Permission = "governance:nhi:write"
	permNHIAdmin auth.Permission = "governance:nhi:admin"
	// the estate kill switch. read gates the stop state + evidence-free
	// views; admin gates engage/re-enable/review AND the evidence-pack export
	// (the pack reconstructs privileged incident history — docs/SECURITY-HARDENING.md treats
	// recon-grade reads as privileged and self-audited). Guardian rules are
	// admin-tier auto-containment authoring; reading them is read-tier.
	permKillSwitchRead  auth.Permission = "governance:killswitch:read"
	permKillSwitchAdmin auth.Permission = "governance:killswitch:admin"
	permGuardianRead    auth.Permission = "governance:guardian:read"
	permGuardianAdmin   auth.Permission = "governance:guardian:admin"
	// scoped administration + custom roles/permission-groups + delegation. read
	// gates the catalog and the listings; admin gates authoring roles/groups and
	// creating/revoking scoped grants. This is the COARSE RBAC gate on the endpoints;
	// the per-scope delegation ceiling (scopedadmin.go) confines WHAT a non-superadmin
	// may actually grant beneath it. A scoped-admin (not tenant-admin) reaches these
	// endpoints because the projection emits a tenant-wide rbac:read/admin permit for an
	// admin-capable subject — but its ceiling still bounds it to its own scope+role.
	permRBACRead  auth.Permission = "governance:rbac:read"
	permRBACAdmin auth.Permission = auth.PermRBACAdmin
	// per-agent risk tier. read=list/get profiles; write=classify (run the
	// heuristic); admin=set operator tier and review.
	permAgentRiskRead  auth.Permission = "governance:agent-risk:read"
	permAgentRiskWrite auth.Permission = "governance:agent-risk:write"
	permAgentRiskAdmin auth.Permission = "governance:agent-risk:admin"
	// routine governance policies. read=list/get policies and posture;
	// admin=create/update/delete policies.
	permRoutineRead  auth.Permission = "governance:routine:read"
	permRoutineAdmin auth.Permission = "governance:routine:admin"
	// AgentCore Cedar export. Planning reads remote policy metadata and
	// apply mutates the remote engine, so both are admin-tier privileged actions.
	permAgentCoreExportAdmin auth.Permission = "governance:agentcore-export:admin"
)

// RosterBinding pairs an identity GraphProvider (an connector that also
// implements identitysource.GraphProvider) with the tenant whose roster it feeds.
// The composition root constructs these from the deployment's configured identity
// connectors and hands them to the module via UseRosterProviders; the module
// never holds a Store or a connector registry of its own.
type RosterBinding struct {
	// Name and Kind are those of the source's entry in the configuration: what an answer or
	// a log line about the source calls it.
	Name, Kind string
	// Provider is the identity source to snapshot.
	Provider identitysource.GraphProvider
	// TenantRef is the business tenant the provider's roster belongs to.
	TenantRef string
}

// AgentAutonomySignal is the minimal-data autonomy view of an agent the
// risk-tier heuristic folds in: whether it runs on a schedule and whether
// it acts unattended. Mirrors compliance.AutonomySignal.
type AgentAutonomySignal struct {
	Scheduled  bool
	Autonomous bool
}

// AgentAutonomySource yields an agent's autonomy signal. Without it the
// heuristic uses only observed edges and findings — it never inflates a
// tier on a fabricated signal.
type AgentAutonomySource interface {
	Autonomy(ctx context.Context, tenant model.TenantID, agentRef string) (AgentAutonomySignal, error)
}

// Option configures a Module at construction.
type Option func(*Module)

// WithClock overrides the module clock (tests inject a deterministic clock to
// exercise approval expiry/escalation without sleeping).
func WithClock(c model.Clock) Option {
	return func(m *Module) { m.clock = c }
}

// WithOfflinePolicyStaleness sets the deployment-wide offline-trust bound.
// Past this staleness without the scoped-grant policy being re-established on this
// node, a tenant's POSITIVE grants expire deny-closed while its forbid/deny rules stay
// enforced. Zero (the default) means no bound — a connected deployment behaves exactly as
// before. An edge/DDIL deployment sets it (the ratified default is 72h) so a grant that
// can no longer be refreshed from the center cannot authorize forever.
func WithOfflinePolicyStaleness(d time.Duration) Option {
	return func(m *Module) {
		if d > 0 {
			m.offlineStaleness = d
		}
	}
}

// WithExternalPDP wires an external policy engine (IDN-09: embedded Cedar or
// OPA-over-HTTP, built via NewExternalPDP) behind the same PolicyEvaluator seam. It
// is composed with the native ABAC engine into a deny-only chain, so it can only
// further-restrict an RBAC grant, never widen it. nil leaves only the native engine.
func WithExternalPDP(pdp auth.PolicyEvaluator) Option {
	return func(m *Module) { m.pdp = pdp }
}

// WithBusinessApprovals wires the Business build's license gate for approval policies
// beyond the Community line (a tier or approval count different from the action's default,
// a change class, a change record): authoring or changing one asks it, including an inactive draft.
// Disabling a stored policy without changing it needs no license. Community refuses
// advanced authoring with 501 before consulting a commercial gate.
func WithBusinessApprovals(gate func() error) Option {
	return func(m *Module) { m.businessApprovals = gate }
}

// WithScopedStops wires the license gate for a kill-switch stop scoped to a person, a group,
// a provider or a node (ent row 9.2). Such a stop acts on sessions other people started,
// which is oversight of others (Business): the composition root passes the same
// gate that steering another person's session asks (editionPorts.steerOthers). nil, as in
// Community, refuses those scopes with 403 edition_required naming Business; the stop of every
// session (S7) and of one agent stay in every edition, and a stop already stored stays listed
// and can be re-enabled in every build.
func WithScopedStops(gate func() error) Option {
	return func(m *Module) { m.scopedStops = gate }
}

// WithGrantEdition wires the running edition that decides what POST /rbac/grants authors:
// Engineer grants a folder to a person, Business adds the rest. An approval with
// a chosen grant window asks it too (Business). nil is the Community build, which
// authors neither.
func WithGrantEdition(edition func() string) Option {
	return func(m *Module) { m.grantEdition = edition }
}

// WithMemberRole wires the server's gate for giving the member role (the authenticator's
// SetMemberRoleGate). A grant of that role, or a custom role based on it, is authored only
// when it answers nil, and is refused with its answer otherwise (501 role_unavailable
// without it), like every other path that gives the role.
func WithMemberRole(gate func() error) Option {
	return func(m *Module) { m.memberRole = gate }
}

// WithAgentAutonomySource wires a richer agent-autonomy signal for the
// risk-tier heuristic. Without it the classifier uses only observed
// access edges and findings.
func WithAgentAutonomySource(s AgentAutonomySource) Option {
	return func(m *Module) {
		if s != nil {
			m.autonomy = s
		}
	}
}

// Module is module VI — identity, permissions and governance. See doc.go for the
// five subsystems and the honest composition-root caveat.
type Module struct {
	policyResolver   store.PolicyResolver
	policyKinds      map[string]PolicyKindAuthoring
	approvalCapacity func(context.Context, model.TenantID) (int64, error)
	// grantReuseWindow is how long after its decision the ship gate reuses an approved
	// grant (UseGrantReuseWindow); nil or zero leaves spendable_until unset.
	grantReuseWindow func(model.TenantID) time.Duration
	log              *slog.Logger
	data             api.ModuleData
	host             sdk.Host
	clock            model.Clock
	// reactionWaits are the pauses of storeReaction (defaultReactionWaits outside the tests).
	reactionWaits []time.Duration
	// offlineStaleness is the deployment-wide offline-trust bound, wired
	// into the scoped-grant engine at construction. Zero ⇒ no bound (connected default).
	offlineStaleness time.Duration
	eval             *evaluator
	pdp              auth.PolicyEvaluator // optional external PDP (IDN-09: Cedar/OPA), composed deny-only
	// grants is the per-tenant SCOPED-GRANT engine (grants.go): the C
	// authored Cedar policy, now a positive grant engine. It is the auth.ScopedAuthorizer
	// the main request authorizer consults BESIDE the deny-overlay (a permit GRANTS
	// within the scope tree, a forbid RESTRICTS), AND the restrict-view
	// PolicyEvaluator the hooks PEP composes into its deny-overlay (the SAME policy,
	// evaluated forbid-only). It starts empty (abstains) and is recomposed when an admin
	// publishes a compiling Cedar policy (deny-closed: a policy that fails compilation
	// never swaps in; the prior one stands).
	grants *scopedEngine
	// reloadGrantsFn overrides the live grant-engine swap. Nil ⇒ reloadTenantGrants,
	// the real path. It exists so a test can force the DEFERRED activation outcome
	// (publish/rollback committed, evaluator NOT swapped): that branch is otherwise
	// only reachable through a store fault, so without this seam the honesty of
	// `live_activation: "deferred"` could not be pinned by any test.
	reloadGrantsFn func(context.Context, model.TenantID) error

	// folderGrantCheck answers whether a folder may be granted (UseFolderGrantCheck).
	folderGrantCheck FolderGrantCheck
	// sessionFolders answers whose folder a session works in (UseSessionFolders).
	sessionFolders SessionFolders
	// adminGrantCreated runs after an admin-capable scoped grant to a group or department commits (UseAdminGrantCreated).
	adminGrantCreated AdminGrantCreated
	// adminPolicyPublished ends the earlier ways in of who a policy raises (UseAdminPolicyPublished).
	adminPolicyPublished AdminPolicyPublished

	mu        sync.Mutex
	cancel    func(context.Context) // ends the reactions to findings and what they still publish
	providers []RosterBinding
	// NHI lifecycle: the governed HITL gate (deny-closed default) and the
	// per-(tenant,source) write-capable actuators the composition root wires.
	lifecycleGate LifecycleGate
	// otherApprovers counts the people who may decide an approval besides one
	// (UseOtherApprovers).
	otherApprovers func(ctx context.Context, tenant model.TenantID, person model.ID) (int64, error)
	// assignmentApprovers counts the people who may approve an assignment of a provider or a
	// tool (UseAssignmentApprovers).
	assignmentApprovers func(context.Context, model.TenantID) (int64, error)
	// businessApprovals is the license gate for approval policies beyond the Community line.
	businessApprovals func() error
	// scopedStops is the license gate for a stop scoped to a person, a group, a provider or a
	// node (WithScopedStops); nil refuses them, as in Community.
	scopedStops func() error
	// grantEdition is the running edition the grant route and an approval's chosen
	// grant window are authored at; nil is Community.
	grantEdition func() string
	// memberRole answers whether this server gives the member role; nil gives it nowhere.
	memberRole func() error
	// sessionSecretVariable says why a variable is not one a secret may set, and
	// sessionSecretRevoked runs after a grant on a secret that agents use is removed
	// (session_secrets.go). nil checks the name's shape only, and runs nothing.
	sessionSecretVariable func(env string) string
	sessionSecretAddress  func(ctx context.Context, address string) string
	sessionSecretStored   func(ctx context.Context, tenant model.TenantID, secret string) (bool, error)
	sessionSecretRevoked  func(ctx context.Context, tenant model.TenantID, secret string)
	// folderRightsChanged runs after a grant, a policy or an inheritance filter changed and
	// the live engine reads it (UseFolderRightsChanged); nil runs nothing.
	folderRightsChanged func(ctx context.Context, tenant model.TenantID)
	// sessionSecretGroup says whether a group id names a directory group of the tenant;
	// nil refuses every grant to a group (session_secrets.go).
	sessionSecretGroup func(ctx context.Context, tenant model.TenantID, group model.ID) (bool, error)
	// secretRequestCapture seals a secret submitted on a session.request_secret approval
	// directly into the engine's SecretStore before the decision commits; governance never
	// stores or audits the secret value.
	secretRequestCapture SecretRequestCapture
	actuators            map[model.TenantID]map[string]identitysource.LifecycleActuator
	// break-glass mandatory session recording (deny-closed default).
	recordingGate RecordingGate
	// per-agent autonomy signal for the risk-tier heuristic. Without it
	// the classifier uses only observed edges and findings — it never invents
	// an autonomy signal.
	autonomy AgentAutonomySource
	// optional AgentCore Cedar exporter. Nil/empty means the export route
	// is inert and returns an honest 501; cmd wires it only when the operator
	// provisions per-tenant write credentials and governance gates.
	agentCoreExportState //nolint:unused // used by modules/governance/agentcoreexport.go (//go:build enterprise)

	// standing is the standing port of the fenced writers that run outside a
	// request (fence.go). Nil refuses every such write that names an account.
	standing              auth.StandingReader
	approvalAuthenticator *auth.Authenticator
	approvalAuthorizer    *auth.Authorizer

	// changeRecords reads the record a change-record policy names. Nil in Community,
	// which cannot author such a policy: one that is stored anyway approves nothing.
	changeRecords ChangeRecordReader
	// workspaceDrift captures baseline workspace tree snapshots when workspace-bound
	// approvals open and verifies unchanged tree state fail-closed before consume.
	workspaceDrift WorkspaceDriftGuard
	// checkRefused is the last refusal a status check recorded for each approval (the
	// sentence), so a gate that polls does not write one ledger entry per poll.
	checkRefused sync.Map // model.ID -> string
	// changeRecordOutages tracks a tenant destination that is down and when it may be
	// read again (approval_changerecord.go). Cleared by the first answer.
	changeRecordOutages sync.Map // changeRecordEndpoint -> changeRecordOutage
	// fallback is what the Business build asks of a fallback group (approval_fallback.go);
	// empty in Community.
	fallback approvalFallback //nolint:unused // used by modules/governance/approval_fallback.go (//go:build enterprise)
	// sweepLocks serializes concurrent in-process approval sweeps per tenant.
	sweepLocks sync.Map // model.TenantID -> *sync.Mutex
	// remindMu makes the passes that send grant reminders take turns (remindGrants).
	remindMu sync.Mutex
}

// Compile-time proof the module satisfies the SDK lifecycle, the engine-side
// schema seam, the API route/permission seam and the data-consumer seam.
var (
	_ sdk.Module       = (*Module)(nil)
	_ api.Module       = (*Module)(nil)
	_ api.DataConsumer = (*Module)(nil)
)

// New returns a governance module with a system clock and a constructed (but
// data-less) ABAC evaluator; the engine wires the data handle via UseData before
// Start, which the evaluator shares.
func New(opts ...Option) *Module {
	m := &Module{clock: model.SystemClock{}, reactionWaits: defaultReactionWaits}
	m.eval = &evaluator{}
	m.grants = &scopedEngine{}
	for _, o := range opts {
		o(m)
	}
	// Wire the scoped-grant engine's time source to the (possibly test-injected) module
	// clock so its offline-staleness window is deterministic under WithClock, and hand it
	// the offline-trust bound. Both are read on the hot path AFTER boot completes, so
	// setting them here (before Init/serve) needs no lock. Unix()-based Cedar `context.time`
	// is timezone-independent, so a real SystemClock keeps identical behavior.
	clock := m.clock
	m.grants.now = func() time.Time { return clock.Now().Time() }
	m.grants.maxStaleness = m.offlineStaleness
	// C3-L1: bind the private, read-only durable loader the typed evidence paths use
	// when a tenant has no usable runtime state, and its operational admission state.
	// Both are wired here, before serving, on the same happens-before edge as the
	// fields above. The admission clock is time.Now DIRECTLY, not the module clock:
	// retry arithmetic needs monotonic readings, which model.Clock's UTC conversion
	// discards. Policy freshness and evidence keep their existing clocks.
	m.grants.loadTenant = m.reloadTenantGrants
	m.grants.admission = newEvidenceLoadAdmission(time.Now)
	return m
}

// Descriptor returns the module's self-description.
func (m *Module) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name:        Name,
		Version:     "0.1.0",
		APIVersion:  sdk.APIVersion,
		Type:        sdk.TypeModule,
		Title:       "Identity, permissions & governance",
		Description: "Governs who/what may do what: reconciles the identity roster, binds agents to their NHI identity (the access-map attribution bridge), authors RBAC/ABAC policy enforced through the engine's further-restrict-only seam, and runs the human-in-the-loop approval chain with an immutable action→human decision trail.",
	}
}

// UseData receives the least-privilege, tenant-parameterized data handle from the
// engine boot (the api.DataConsumer seam), before Start. The ABAC evaluator shares
// it so it can serve the authorization hot path off its per-tenant cache, loading
// a tenant's policies through this handle on a cache miss.
func (m *Module) UseData(d api.ModuleData) {
	m.data = d
	// What decides a request, the deny rules and the place of its resource in the scope tree,
	// is read through this same tenant-scoped handle: read-only, and with the engine's authority.
	decides := engineAuthorityView{d}
	m.eval.data = decides
	m.grants.resolver = &scopeResolver{data: decides}
}

// SecretRequestCapture seals a single-line secret submitted on a session.request_secret
// approval directly into the engine's encrypted SecretStore. The governance module clears
// the value immediately after capture and never stores, audits, or logs it.
type SecretRequestCapture func(ctx context.Context, tenant model.TenantID, decider auth.Principal, approvalID, value string) error

// UseSecretRequestCapture wires the composition-root handler that seals interactive
// session secret submissions into the encrypted SecretStore. Nil refuses approvals on
// session.request_secret requests with 503.
func (m *Module) UseSecretRequestCapture(fn SecretRequestCapture) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.secretRequestCapture = fn
}

// UseRosterProviders wires the identity GraphProviders the composition root built
// from the deployment's identity connectors. It is an ADDITIVE module-level
// injection method (parallel to UseData), not a reuse of an existing seam: there
// is no engine seam that hands a module live connectors today, so the composition
// root — which lives in /core and may hold both — calls this. Tests pass a fake
// GraphProvider here. It is safe to call before Start.
func (m *Module) UseRosterProviders(bindings []RosterBinding) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.providers = append([]RosterBinding(nil), bindings...)
}

// Evaluator returns the module's DENY-OVERLAY policy evaluator: the native ABAC engine,
// the optional external PDP (IDN-09 Cedar/OPA), and the restrict-view of the authored
// scoped-grant policy (its FORBID rules), composed into a deny-only chain (each can only
// further-restrict), with restrictions logged to the audit trail. It is the overlay the
// Hooks PEP consults for tool-call gating. The MAIN request authorizer instead uses
// RequestEvaluator() + ScopedGrants() (so the authored policy's grants AND forbids are
// evaluated ONCE through the scoped seam, not twice). Calling it before UseData is fine
// (a data-less chain imposes no restriction).
func (m *Module) Evaluator() auth.PolicyEvaluator {
	return composeEvaluators(m.auditDecision, m.eval, m.pdp, m.grants)
}

// RequestEvaluator returns the deny-overlay for the MAIN request authorizer: the native
// ABAC engine + the optional external PDP, but NOT the authored scoped-grant policy —
// that policy's grants AND forbids are handled by ScopedGrants() (the three-valued scoped
// seam), so including its restrict-view here too would double-evaluate it (and re-resolve
// the scope tree) on every request. Pairs with ScopedGrants() in
// auth.NewAuthorizer(gov.RequestEvaluator(), auth.WithScopedGrants(gov.ScopedGrants())).
func (m *Module) RequestEvaluator() auth.PolicyEvaluator {
	return composeEvaluators(m.auditDecision, m.eval, m.pdp)
}

// ScopedGrants returns the positive scoped-grant engine the composition root wires
// into the Authorizer via auth.WithScopedGrants. It resolves the scope tree and
// answers GRANT/FORBID/ABSTAIN per request; a tenant with no authored grant policy
// abstains before any store read (the hot path pays nothing until an operator opts in).
func (m *Module) ScopedGrants() auth.ScopedAuthorizer {
	return m.grants
}

// auditDecision records a policy restriction on the audit trail (docs/SECURITY-HARDENING.md). It is
// called only when the chain RESTRICTS (an allow imposes nothing to audit), so the
// hot path logs only the security-relevant denials. It is nil-safe before Init.
func (m *Module) auditDecision(req auth.Request, dec auth.Decision) {
	if m.log == nil {
		return
	}
	m.log.Info("abac policy restriction",
		"tenant", redactPDPText(req.EvidenceRedactor, string(req.Tenant)),
		"principal_kind", redactPDPText(req.EvidenceRedactor, string(req.Principal.Kind)),
		"cred_id", redactPDPText(req.EvidenceRedactor, string(req.Principal.CredID)),
		"permission", redactPDPText(req.EvidenceRedactor, string(req.Permission)),
		"resource_kind", redactPDPText(req.EvidenceRedactor, req.Resource.Kind),
		"resource_id", redactPDPText(req.EvidenceRedactor, req.Resource.ID),
		"sensitivity", redactPDPText(req.EvidenceRedactor, req.Resource.Sensitivity),
		"reason", redactPDPText(req.EvidenceRedactor, dec.Reason),
	)
}

// Init keeps the host for publishing governance findings (shared-identity,
// approval escalation/expiry, NHI lifecycle) and subscribes to finding.reported so
// the NHI lifecycle reacts to external identity-revocation signals (CAEP via
// the ssf connector) and the guardian loop evaluates its containment rules —
// the event-driven halves of lifecycle and guardian, beside the explicit sweeps.
// Both handlers are idempotent, and fast unless one cannot be stored (storeReaction).
func (m *Module) Init(_ context.Context, host sdk.Host) error {
	reactions := eventbus.NewReactionHost(host)
	m.log = host.Logger()
	m.host = reactions
	m.grants.log = m.log // scoped grants/forbids and per-rule eval errors hit the audit log
	unsubscribe, err := reactions.Subscribe([]event.Type{event.TypeFindingReported}, func(ctx context.Context, e event.Event) error {
		return errors.Join(m.onLifecycleSignal(ctx, e), m.onGuardianFinding(ctx, e))
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.cancel = func(ctx context.Context) {
		unsubscribe()
		reactions.Finish(ctx)
	}
	m.mu.Unlock()
	return nil
}

// Start has no background work (the cross-tenant approval sweep is explicit and
// tenant-scoped — a module cannot enumerate tenants). It only warns once if the
// data handle was never wired, so a silently-broken deployment is visible.
func (m *Module) Start(context.Context) error {
	if m.data == nil && m.log != nil {
		m.log.Warn("governance: started without a data handle; roster, bindings, policy and approvals will not persist")
	}
	return nil
}

// Stop ends the reactions to findings and waits, at most until ctx ends, for what they still
// publish. It is idempotent.
func (m *Module) Stop(ctx context.Context) error {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel(ctx)
	}
	return nil
}

// APINamespace returns the module's namespace; it roots routes at
// /v1/m/governance/.
func (m *Module) APINamespace() string { return Namespace }

// Permissions declares the permissions the module's routes require so the
// built-in roles grant them by verb tier.
func (m *Module) Permissions() []auth.Permission {
	return []auth.Permission{
		permIdentityRead, permIdentityAdmin, permIdentityPostureRead,
		permPolicyRead, permPolicyAdmin,
		permApprovalRead, permApprovalWrite, permApprovalAdmin,
		permBreakGlassRead, permBreakGlassUse, permBreakGlassAdmin,
		permVaultRead, permVaultWrite,
		permSessionSecretRead, permSessionSecretAdmin,
		permNHIRead, permNHIWrite, permNHIAdmin,
		permKillSwitchRead, permKillSwitchAdmin,
		permGuardianRead, permGuardianAdmin,
		permRBACRead, permRBACAdmin,
		permRoutineRead, permRoutineAdmin,
		permAgentCoreExportAdmin,
		// the five agent-risk routes (:521-525) were mounted requiring these three
		// permissions while Permissions() never declared them. Undeclared meant no role
		// could be granted them explicitly — they rode the module verb tier alone — and it
		// kept them out of the scope-grantable catalog, so the agent-risk surface would
		// have stayed undelegable even after the catalog widened. mountModules now rejects
		// an undeclared route permission at boot so this cannot recur silently.
		permAgentRiskRead, permAgentRiskWrite, permAgentRiskAdmin,
	}
}

// APIRoutes mounts the module's routes. The engine wraps each with authentication,
// tenant resolution and the declared permission check before the handler runs, and
// pins the data handle to the resolved tenant.
func (m *Module) APIRoutes(reg api.RouteRegistrar) {
	// Subsystem A — identity roster (reconciled from GraphProviders).
	reg.Handle("GET", "/identities", permIdentityRead, m.handleListIdentities)
	reg.Handle("GET", "/groups", permIdentityRead, m.handleListGroups)
	reg.Handle("GET", "/groups/{ref}/members", permIdentityRead, m.handleGroupMembers)
	reg.Handle("POST", "/roster/sync", permIdentityAdmin, m.handleRosterSync)

	// Subsystem B — agent↔identity binding (the NHI attribution bridge).
	// The binding topology carries `shared`/`agent_count` — an identity used by several
	// agents is lost attribution, and the product emits a FINDING for exactly that
	// (roster_identity_test.go:218). That is a posture attribute, so this route takes the
	// privileged permission while the rest of the roster stays viewer-readable. The field
	// is not gated on its own because handleListBindings returns EVERY binding and derives
	// the counts from that same set, so a caller holding the list can recompute it.
	reg.Handle("GET", "/bindings", permIdentityPostureRead, m.handleListBindings)
	reg.Handle("POST", "/agents/{agentID}/identity", permIdentityAdmin, m.handleBindAgent)
	reg.Handle("DELETE", "/agents/{agentID}/identity", permIdentityAdmin, m.handleUnbindAgent)

	// Subsystem C — policy authoring (the ABAC engine consumes these).
	reg.Handle("GET", "/policies", permPolicyRead, m.handleListPolicies)
	reg.Handle("POST", "/policies", permPolicyAdmin, m.handleCreatePolicy)
	reg.Handle("GET", "/policies/{id}", permPolicyRead, m.handleGetPolicy)
	reg.Handle("PUT", "/policies/{id}", permPolicyAdmin, m.handleUpdatePolicy)
	reg.Handle("DELETE", "/policies/{id}", permPolicyAdmin, m.handleDeletePolicy)

	// IDN-12 — emerging agent-identity standards, design-toward registry (read-only,
	// tracked-not-implemented). Reference data; identity-read tier.
	reg.Handle("GET", "/emerging-identity-standards", permIdentityRead, m.handleEmergingStandards)

	// C — Cedar/OPA policy-as-code authoring over the PDP. validate/explain/
	// dry-run are no-effect reads; publish is a privileged, deny-closed activation that
	// recomposes the live evaluator. Mounts under /v1/m/governance/pdp/. explain and
	// dry-run may test as a named person, which discloses that person's standing, so
	// the route declares the policy administration their handler enforces.
	reg.Handle("POST", "/pdp/validate", permPolicyRead, m.handlePdpValidate)
	reg.Handle("POST", "/pdp/explain", permPolicyAdmin, m.handlePdpExplain)
	reg.Handle("POST", "/pdp/dry-run", permPolicyAdmin, m.handlePdpDryRun)
	reg.Handle("GET", "/pdp/versions", permPolicyRead, m.handlePdpVersions)
	// One revision WITH its content (?engine=), and what the store currently selects.
	// Read tier: both only reflect what /pdp/versions already lists.
	reg.Handle("GET", "/pdp/versions/{revision}", permPolicyRead, m.handlePdpGetVersion)
	reg.Handle("GET", "/pdp/active", permPolicyRead, m.handlePdpActive)
	reg.Handle("DELETE", "/pdp/active", permPolicyAdmin, m.handlePdpDisable)
	reg.Handle("GET", "/pdp/tests", permPolicyRead, m.handlePdpTests)
	reg.Handle("POST", "/pdp/publish", permPolicyAdmin, m.handlePdpPublish)
	reg.Handle("POST", "/pdp/rollback", permPolicyAdmin, m.handlePdpRollback)

	// Historical reconstruction from the access-evidence ledger. Read
	// tier: it re-evaluates retained artifacts and never changes enforcement.
	// It is not a live PDP dry-run and does not consult the active revision.
	reg.Handle("POST", "/decisions/replay", permPolicyRead, m.handleReplayDecision)
	reg.Handle("GET", "/decisions/{id}/reconstruct", permPolicyRead, m.handleReconstructDecision)

	// Subsystem D — human-in-the-loop approvals + the immutable decision trail.
	// The person who launched a session reads and decides its asks without a governance
	// permission: the member door admits any role in the tenant, and
	// the handlers keep a caller without governance:approval:read to those asks. A forbid
	// on governance:approval:read closes the door for that person on all three routes
	// (ruling (b)); the decision route still publishes governance:approval:write.
	// The three member routes are written out with literal methods and patterns, so the
	// route census (scripts/openapi-op-descriptions) can enumerate them. The decision
	// handler admits governance:approval:admin, or the person who launched the session
	// that asks (launcherOwnDecision).
	if door, hasDoor := reg.(api.MemberRouteRegistrar); hasDoor {
		door.HandleMember("GET", "/approvals", permApprovalRead, permApprovalRead, m.handleListApprovals)
		door.HandleMember("GET", "/approvals/{id}", permApprovalRead, permApprovalRead, m.handleGetApproval)
		door.HandleMember("POST", "/approvals/{id}/decisions", permApprovalWrite, permApprovalRead, m.handleDecide)
	} else {
		reg.Handle("GET", "/approvals", permApprovalRead, m.handleListApprovals)
		reg.Handle("GET", "/approvals/{id}", permApprovalRead, m.handleGetApproval)
		reg.Handle("POST", "/approvals/{id}/decisions", permApprovalWrite, m.handleDecide)
	}
	reg.Handle("POST", "/approvals", permApprovalWrite, m.handleCreateApproval)
	reg.Handle("GET", "/approvals/{id}/decisions", permApprovalRead, m.handleListDecisions)
	reg.Handle("POST", "/approvals/{id}/cancel", permApprovalWrite, m.handleCancel)
	// (F-02): single-use SPEND of an approved request. Write-tier (the
	// bridge's editor service token) — like break-glass consume, it records a use,
	// it never DECIDES. Deny-closed: a non-approved request cannot be consumed.
	reg.Handle("POST", "/approvals/{id}/consume", permApprovalWrite, m.handleConsumeApproval)
	reg.Handle("POST", "/approvals/sweep", permApprovalAdmin, m.handleSweep)
	// Approval review quality: how meaningful the human decisions are. Business
	// implementation; Community keeps the published 501 route.
	m.registerApprovalReviewQualityRoutes(reg)

	// Subsystem E — break-glass emergency access: audited, notified,
	// time-boxed, forced post-review. Business implementation; Community keeps the published 501 routes.
	m.registerBreakGlassRoutes(reg)

	// Shared vaults: make a vault and share it with users and groups. Business
	// implementation; Community keeps the published 501 routes and keeps enforcing the
	// grants already stored (core/api vault_shared.go).
	m.registerVaultRoutes(reg)

	// Subsystem F — NHI lifecycle: rotation, expiry/staleness enforcement
	// and governed offboarding on top of the roster (nhilifecycle.go).
	reg.Handle("GET", "/nhi", permNHIRead, m.handleListNHI)
	reg.Handle("GET", "/nhi/posture", permNHIRead, m.handleNHIPosture)
	reg.Handle("GET", "/nhi/{ref}", permNHIRead, m.handleGetNHI)
	reg.Handle("GET", "/nhi/{ref}/events", permNHIRead, m.handleListNHIEvents)
	reg.Handle("PUT", "/nhi/{ref}/ownership", permNHIWrite, m.handleSetNHIOwnership)
	reg.Handle("PUT", "/nhi/{ref}/policy", permNHIWrite, m.handleSetNHIPolicy)
	reg.Handle("POST", "/nhi/{ref}/rotate", permNHIAdmin, m.handleRotateNHI)
	reg.Handle("POST", "/nhi/{ref}/offboard", permNHIAdmin, m.handleOffboardNHI)
	reg.Handle("POST", "/nhi/{ref}/offboard/finalize", permNHIAdmin, m.handleFinalizeNHI)
	reg.Handle("POST", "/nhi/{ref}/restore", permNHIAdmin, m.handleRestoreNHI)
	reg.Handle("POST", "/nhi/{ref}/quarantine/lift", permNHIAdmin, m.handleLiftNHIQuarantine)
	reg.Handle("POST", "/nhi/sweep", permNHIAdmin, m.handleNHISweep)

	// Agent identity: first-class specialization of NHI lifecycle with
	// mandatory human sponsor and JML (agentidentity.go). POST /agents is the
	// joiner; the mover uses the existing PUT /nhi/{ref}/ownership; the leaver
	// uses the existing POST /nhi/{ref}/offboard.
	reg.Handle("POST", "/agents", permNHIAdmin, m.handleRegisterAgent)

	// Subsystem G — the estate kill switch: one-click graduated emergency
	// stop, dual-control re-enable, forced post-review, incident evidence pack
	// (killswitch.go, killswitch_evidence.go). Engage is admin-tier and CHEAP by
	// design; re-enable/review carry the controls; the evidence export is a
	// privileged, self-audited read.
	reg.Handle("GET", "/killswitch", permKillSwitchRead, m.handleListKillSwitch)
	reg.Handle("GET", "/killswitch/state", permKillSwitchRead, m.handleKillSwitchState)
	reg.Handle("POST", "/killswitch", permKillSwitchAdmin, m.handleEngageKillSwitch)
	reg.Handle("GET", "/killswitch/{id}", permKillSwitchRead, m.handleGetKillSwitch)
	reg.Handle("POST", "/killswitch/{id}/reenable", permKillSwitchAdmin, m.handleReenableKillSwitch)
	reg.Handle("POST", "/killswitch/{id}/review", permKillSwitchAdmin, m.handleReviewKillSwitch)
	reg.Handle("GET", "/killswitch/{id}/evidence", permKillSwitchAdmin, m.handleKillSwitchEvidence)

	// Guardian-agent rules are AI runtime security (Business):
	// the R27 add-on mounts their five routes, in the licensed build that carries it
	// (guardianRoutes, guardian_store.go). Every other build mounts them with the refusal
	// (guardian_refusal.go).
	if guardianRoutes != nil {
		guardianRoutes(m, reg)
	} else {
		m.guardianRefusalRoutes(reg)
	}

	// Subsystem I — scoped administration: custom roles, permission-groups and
	// scoped-admin grants, projected to the engine with a per-scope delegation
	// ceiling (scopedadmin.go / scopedadmin_handlers.go). read=catalog+listings;
	// admin=authoring (definitions need tenant-admin; grants need delegation authority).
	reg.Handle("GET", "/rbac/catalog", permRBACRead, m.handleRBACCatalog)
	m.registerScopedGrantReads(reg)
	reg.Handle("GET", "/rbac/roles", permRBACRead, m.handleListCustomRoles)
	reg.Handle("POST", "/rbac/roles", permRBACAdmin, m.gateMemberBase(m.handleCreateCustomRole))
	reg.Handle("GET", "/rbac/roles/{name}", permRBACRead, m.handleGetCustomRole)
	reg.Handle("PUT", "/rbac/roles/{name}", permRBACAdmin, m.gateMemberBase(afterStepUp(m.handleUpdateCustomRole)))
	reg.Handle("DELETE", "/rbac/roles/{name}", permRBACAdmin, m.handleDeleteCustomRole)
	reg.Handle("GET", "/rbac/permission-groups", permRBACRead, m.handleListPermGroups)
	reg.Handle("POST", "/rbac/permission-groups", permRBACAdmin, m.handleCreatePermGroup)
	reg.Handle("GET", "/rbac/permission-groups/{name}", permRBACRead, m.handleGetPermGroup)
	reg.Handle("PUT", "/rbac/permission-groups/{name}", permRBACAdmin, afterStepUp(m.handleUpdatePermGroup))
	reg.Handle("DELETE", "/rbac/permission-groups/{name}", permRBACAdmin, m.handleDeletePermGroup)
	m.registerCreateScopedGrant(reg)
	reg.Handle("GET", "/rbac/grants/{id}", permRBACRead, m.handleGetScopedGrant)
	reg.Handle("DELETE", "/rbac/grants/{id}", permRBACAdmin, m.handleRevokeScopedGrant)
	reg.Handle("GET", "/rbac/inheritance-filters", permRBACRead, m.handleListInheritanceFilters)
	reg.Handle("POST", "/rbac/inheritance-filters", permRBACAdmin, m.handleCreateInheritanceFilter)
	reg.Handle("GET", "/rbac/inheritance-filters/{id}", permRBACRead, m.handleGetInheritanceFilter)
	reg.Handle("DELETE", "/rbac/inheritance-filters/{id}", permRBACAdmin, m.handleRemoveInheritanceFilter)

	// Secrets that agents use, granted to people, groups and departments: the
	// grant is a scoped grant anchored at the secret itself (session_secrets.go).
	m.registerSessionSecretRoutes(reg)

	// Subsystem J — per-agent risk/autonomy tier: heuristic classification
	// from observed signals, operator override, human review. The effective tier
	// scales controls across the governance layer (guardian floors, policy filters).
	reg.Handle("GET", "/agent-risk-profiles", permAgentRiskRead, m.handleListAgentRiskProfiles)
	reg.Handle("POST", "/agent-risk-profiles/classify", permAgentRiskWrite, m.handleClassifyAgentRisk)
	reg.Handle("GET", "/agent-risk-profiles/{id}", permAgentRiskRead, m.handleGetAgentRiskProfile)
	reg.Handle("PUT", "/agent-risk-profiles/{id}/tier", permAgentRiskAdmin, m.handleSetAgentRiskTier)
	reg.Handle("POST", "/agent-risk-profiles/{id}/review", permAgentRiskAdmin, m.handleReviewAgentRisk)

	// Subsystem K — routine governance policies: operator-authored cadence,
	// concurrency and approval controls for Claude Code Routines (routines.go). Only the
	// build that carries them registers their routes.
	m.registerRoutinePolicyRoutes(reg)

	// Subsystem L — governed AgentCore Cedar export. Admin-tier because it
	// projects local governance into a remote policy engine and apply is a
	// write-side governed actuation. Missing cmd binding returns 501, never a
	// silently empty or ungated exporter.
	reg.Handle("POST", "/agentcore-export/plan", permAgentCoreExportAdmin, m.handleAgentCoreExportPlan)
	reg.Handle("POST", "/agentcore-export/apply", permAgentCoreExportAdmin, m.handleAgentCoreExportApply)
}

// tenantOf resolves an event's string tenant reference to a usable business
// tenant, or false for a placeholder/system reference (the module never writes to
// the system partition).
func tenantOf(ref string) (model.TenantID, bool) {
	t, err := model.ParseTenantID(ref)
	if err != nil || t.IsZero() || t.IsSystem() {
		return "", false
	}
	return t, true
}

// debugf logs at debug level if a logger is set.
func (m *Module) debugf(msg string, args ...any) {
	if m.log != nil {
		m.log.Debug(msg, args...)
	}
}

// warnf logs at warn level if a logger is set, for a failure an operator should see
// by default (a debugf line is invisible in a normal run).
func (m *Module) warnf(msg string, args ...any) {
	if m.log != nil {
		m.log.Warn(msg, args...)
	}
}

// WithPolicyResolver supplies person-specific policy selection. Without it,
// the module uses the existing tenant-wide policies.
func WithPolicyResolver(r store.PolicyResolver) Option {
	return func(m *Module) { m.policyResolver = r }
}

// FolderGrantCheck answers why a grant on folder (a folder resource's id) may not be
// authored, or "" when it may. The composition root wires the sessions module's answer.
type FolderGrantCheck func(ctx context.Context, tenant model.TenantID, folder string) (string, error)

// UseFolderGrantCheck wires the folder check every folder grant asks before it is written.
// Safe to call before Start; nil asks nothing, as a composition without folders does.
func (m *Module) UseFolderGrantCheck(check FolderGrantCheck) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.folderGrantCheck = check
}

// AdminGrantCreated runs after an admin-capable scoped grant targeting a group or
// department commits, so the authenticator ends earlier local ways into existing members'
// accounts without waiting for their next identity-provider sign-in. priorAdminSubjects
// holds the group and department ids that already had an admin-capable grant before this
// grant was written.
type AdminGrantCreated func(ctx context.Context, tenant model.TenantID, subjectKind, subjectRef string, priorAdminSubjects map[string]bool) error

// UseAdminGrantCreated wires the hook called after an admin-capable scoped grant to a
// group or department commits. Safe to call before Start; nil runs nothing.
func (m *Module) UseAdminGrantCreated(fn AdminGrantCreated) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.adminGrantCreated = fn
}

// AdminPolicyPublished ends the earlier local ways into the account of every person of tenant
// that raised answers for, because the policy an owner puts in force lets them administer. raised
// is told the principals the person's requests can carry, the signed-in one first.
type AdminPolicyPublished func(ctx context.Context, tenant model.TenantID, raised func(person []auth.Principal) bool) error

// UseAdminPolicyPublished wires the hook called before a policy that lets people administer is
// saved, and again after it. Safe to call before Start; nil runs nothing.
func (m *Module) UseAdminPolicyPublished(fn AdminPolicyPublished) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.adminPolicyPublished = fn
}
