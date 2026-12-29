// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Module is implemented by a /modules module that exposes HTTP routes. The
// engine mounts the routes under /v1/m/<namespace>/ already wrapped with
// authentication, tenant resolution and authorization, so a module route never
// sees an unauthenticated or unscoped request and cannot escape its tenant. This
// is the route half of the contract that unblocks the module sessions (B/C/D).
type Module interface {
	// APINamespace is the module's namespace; for a module that owns store entities it
	// MUST equal the module's store namespace, and it must never collide with a
	// reserved API segment. A route-only console module (one that owns no entities and
	// reuses another module's tables) may use a hyphenated REST namespace the web
	// already calls (e.g. "claude-policy"). Routes mount under /v1/m/<namespace>/.
	APINamespace() string
	// APIRoutes mounts the module's routes on reg.
	APIRoutes(reg RouteRegistrar)
	// Permissions declares the permissions the module's routes require, so roles
	// can grant them. They must be namespaced ("<namespace>:<resource>:<verb>").
	Permissions() []auth.Permission
}

// ActionDeclarer is implemented by a module that mounts governed routes, so the engine can check
// that a route's Cedar action is one its OWN module declared.
//
// ⛔ IT IS NOT A METHOD ON Module, AND THAT IS NOT CONVENIENCE. Adding one there breaks all 33
// modules and every test double for a capability none of them wants today; the repository already
// documents this idiom for optional capabilities (Searcher, core/store's EpochFencer, the governed
// door itself). A module with no governed routes implements nothing and pays nothing.
//
// ⛔ AND OWNERSHIP IS REGISTERED RATHER THAN SPELLED, because an action cannot carry it. A
// permission is "<ns>:<resource>:<verb>", so "only its own" is a string check. An action is
// "<resource>:<verb>" — `session:stop`, `agent:read` — and a mandatory namespace prefix would
// rename every one of them and break the Cedar policies that already cite them by name.
type ActionDeclarer interface {
	// Actions declares the Cedar Action IDs this module's governed routes may name, and those
	// it asks about itself: a policy may name every one of them (auth.PolicyActions).
	Actions() []auth.CedarAction
}

// RouteRegistrar mounts a module's routes. Each route is mounted at
// /v1/m/<namespace>/<pattern> by construction — a module cannot mount outside its
// own subtree — and is wrapped so the handler runs only after tenant resolution
// and an authorization check for perm.
type RouteRegistrar interface {
	// Handle mounts handler for method and pattern, requiring perm before it runs.
	// The authorization is COLLECTION-level: no entity, no workspace, so a
	// scope-tree grant cannot match. Use HandleEntity for a route that acts on one
	// stored row.
	Handle(method, pattern string, perm auth.Permission, handler ModuleHandler)
	// HandleEntity mounts an ENTITY route: before the handler runs, the engine reads
	// the targeted row and authorizes against its STORED lineage, so a
	// workspace-scoped grant can reach it and a workspace-confined principal is held
	// to it. See EntityRef for what the module declares and why it is a declaration
	// rather than an inference.
	HandleEntity(method, pattern string, perm auth.Permission, ref EntityRef, handler ModuleHandler)
}

// CollectionScopeRef is a module's DECLARATION that ONE collection route is scoped to
// a single workspace named by a request selector. Scoped authority requires the engine
// to corroborate that selector against the stored workspace BEFORE authorization.
// Body selectors preserve legacy tenant admission for tenant-authorized callers.
//
// ⛔ WHY THE ENGINE AND NOT THE HANDLER, which is where this check has always lived.
// A collection route is authorized with auth.ResourceFor(perm) — no id, no workspace —
// and modules/governance/grants.go resolve() short-circuits on exactly that shape, so
// no `when { resource in Workspace::"…" }` can ever match. A workspace-scoped grant is
// therefore invisible to every collection route in the product, and the handler
// resolving the workspace AFTERWARDS cannot repair it: by then the decision is made.
// Seeding the CORROBORATED workspace into the authorization resource is what lets a
// scoped grant reach the exact collection it was granted for.
//
// ⛔ AND IT IS SAFE ONLY BECAUSE THE HANDLER STILL FILTERS TO THAT WORKSPACE. The value
// is caller-NAMED, so on a non-tree kind it IS the authorization scope (see
// auth.ResourceAttrs.WorkspaceID). Corroboration proves the workspace exists, is active,
// belongs to this tenant and does not cross the caller's confinement; what makes the
// grant honest is that the route then reads or mutates only that workspace. A route that
// does not bind its reads or mutations that way must not declare this.
type CollectionScopeRef struct {
	// memberClosedBy is set only when a member route and a corroborated workspace
	// selector are declared together. A plain collection still requires its permission.
	memberClosedBy auth.Permission
	// PrincipalWorkspace derives the collection workspace from the authenticated
	// membership, never request input. Unconfined callers retain tenant admission.
	// The handler must filter every returned row to the admitted principal's scope.
	PrincipalWorkspace bool
	// WorkspaceQueryParam is the query parameter carrying the workspace id. Exactly
	// one canonical occurrence is required when supplied. Absent is a client error
	// unless AllowTenantFallback is set; repeated/non-canonical is always an error.
	WorkspaceQueryParam string
	// AllowTenantFallback retains tenant admission only when the query selector is
	// absent. Confined callers still require explicit workspace admission.
	AllowTenantFallback bool
	// WorkspaceBodyField selects the mutation's workspace from its JSON body.
	// Empty or omitted values retain tenant admission, which refuses confined writes.
	// A supplied query selector must agree with the admitted body target.
	WorkspaceBodyField string
	// WorkspaceScopeField optionally selects the workspace branch of a scoped
	// command. Other scope trees retain their existing tenant admission.
	WorkspaceScopeField string
	// WorkspaceBySlug resolves the body reference as a tenant-unique workspace slug.
	WorkspaceBySlug bool
}

// CollectionScopeRouteRegistrar is the OPTIONAL capability a module asserts to declare
// a corroborated workspace scope for the COLLECTION routes it mounts next.
//
// ⛔ IT IS AN OPTIONAL CAPABILITY ON THE CONCRETE REGISTRARS, this repository's
// documented idiom (NoStoreRouteRegistrar, HandlePolicy, core/store's EpochFencer).
// Adding it to RouteRegistrar would break every implementer and test double for
// something three routes in one module want today.
//
// ⛔ AND A MODULE THAT FINDS IT ABSENT LOSES ONLY THE SCOPED GRANT, NEVER A GUARD. The
// returned registrar mounts the identical route with the identical admission; without
// the capability the route authorizes at collection level exactly as it always did,
// which is the direction that grants LESS. That is why falling back is safe here and
// is NOT safe for HandlePolicy, which would drop the AAL floor and the row lineage.
type CollectionScopeRouteRegistrar interface {
	// WithCollectionScope returns a registrar whose COLLECTION routes carry scope.
	// Entity routes mounted through it are unaffected: they resolve their workspace
	// from the stored row, and a caller-named selector must never compete with that.
	WithCollectionScope(scope CollectionScopeRef) RouteRegistrar
}

// EntityRef is a module's DECLARATION of how one route's entity maps onto the
// scope tree. Nothing here is inferred: a column called "workspace_ref" means a
// cost-attribution dimension in one module and the declaring principal's workspace in
// another, so deriving lineage from a column NAME would build an authorization axis out
// of whatever a schema author happened to call a field. The module says it explicitly or
// the route stays collection-level.
type EntityRef struct {
	// BodyKindField selects one declared entity reference by a top-level JSON
	// string. BodyKinds is a closed allowlist; unknown or duplicate selectors are
	// refused before any row is read. Selected references carry their own locator.
	BodyKindField string
	BodyKinds     map[string]EntityRef
	// Kind is the store entity kind the route acts on ("<ns>.<entity>").
	Kind model.Kind
	// CoreKind declares a CORE entity kind instead of Kind, for a route whose
	// authorization resource is an engine-owned row (V269 / COCKPIT-02 §3). It is
	// MUTUALLY EXCLUSIVE with Kind: a route authorizes against ONE row, and
	// declaring both is refused when the route is mounted, not when it is called.
	//
	// It exists because Scope.Ext refuses the `core` namespace on purpose — a module
	// holding a Scope must not read engine-owned entities generically — so a module
	// cannot reach a core row the way it reaches its own. With CoreKind set, the
	// ENGINE reads the row with its own typed accessor through
	// CoreEntityAuthorizationResolver and the module receives five facts: id, tenant,
	// workspace, agent and existence. No repository and no column choice cross the
	// seam. See coreentity.go.
	CoreKind CoreKind
	// IDParam is the URL path parameter carrying the entity id (e.g. "id"). Exactly
	// one of IDParam and BodyIDField must be set.
	IDParam string
	// BodyIDField is the top-level JSON string field carrying the entity id for a
	// collection-shaped command whose canonical route cannot put the target in the
	// path. The engine uses it only to locate the STORED row before authorization;
	// it restores the request body byte-for-byte for the module's own strict decoder.
	// Exactly one of IDParam and BodyIDField must be set.
	BodyIDField string
	// LookupColumn declares a tenant-unique stored reference when the route locator
	// is not the row's primary ID (for example sessions.run.run_ref). Blank retains
	// primary-key lookup. Only module Kind routes may use it. The resolved row's
	// primary ID and workspace, never the caller's selector, authorize the request.
	LookupColumn string
	// WorkspaceColumn is the column holding the RESOLVED workspace model.ID for this
	// entity. It must be the workspace the row BELONGS to — not the workspace of
	// whoever created it, and not a billing dimension. Blank means the entity carries
	// no lineage: the route is then authorized exactly as Handle would, which is the
	// safe direction (no tree, so no tree grant matches).
	WorkspaceColumn string
	// ResourceKind overrides the auth resource kind for the request. Blank uses the
	// permission's resource segment, which is what almost every route wants.
	ResourceKind string
	// ConcealDeniedAsNotFound is an opt-in for exact point reads whose existence is
	// itself protected information. After authentication and tenant resolution, an
	// absent row or a denied authorization decision is answered as the same 404.
	// Failures to obtain the stored row needed for that decision remain 503: an
	// unavailable authority fact must never be disguised as clean absence.
	//
	// The option requires Kind so the engine can establish whether the row exists.
	// It is deliberately per-route; ordinary entity routes retain their 403 denial.
	ConcealDeniedAsNotFound bool
	// DeniedReadPermission optionally permits disclosure of an existing row when
	// the action is denied. The engine evaluates this read permission against the
	// SAME stored resource through the ordinary HandleEntity authorizer. A reader
	// receives 403 for the denied action; an unreadable or absent row remains 404.
	// This changes only denial presentation and never grants the action. It requires
	// ConcealDeniedAsNotFound; blank preserves unconditional concealment.
	DeniedReadPermission auth.Permission
	// DeniedReadRoleOnly confines read-based disclosure to callers whose role
	// does not grant the action. This opt-in preserves concealment for policy or
	// scope denials on assignment targets; existing read-disclosure routes keep
	// their historical behavior when it is false. On body-kind routes, declare
	// it on the outer reference, with a read permission on a selected reference.
	DeniedReadRoleOnly bool
	// DeniedReadReaches narrows that disclosure to the callers the module's own read rule
	// lets read the stored row, for a module whose readers are not all the holders of
	// DeniedReadPermission (a session is read by the person who started it, whatever a
	// role grants). A denied action is told (403) only to a caller both admit; anyone
	// else, and an absent row, gets the same concealed 404 the read answers. It is asked
	// of absent rows too (row nil), as the read permission is, with the resource the
	// route authorizes and the row the route already read: it must not read the store
	// again, so a concealed request does no module read. It requires DeniedReadPermission
	// and a module Kind, never a body kind selector. Nil keeps the permission alone.
	DeniedReadReaches func(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs, row model.Record) bool
	// DeniedRoleDisclosed tells a denial as 403, whatever the row, to a caller whose role
	// grants the route's permission nowhere in the tenant: that refusal is the same for every
	// reference, an unknown one included, so it says nothing about any row. It keeps the 403
	// such a caller always had on a route that did not conceal before. It requires
	// ConcealDeniedAsNotFound.
	DeniedRoleDisclosed bool
	// RefusalDisclosedTo tells a refusal as 403, whatever the row, to the callers it names: a
	// denied row, a hidden one (HiddenFrom) and an absent one alike, so that the answer says
	// nothing about any row. A department's administrator is told that a folder of another
	// department is not theirs, and is told the same of a reference never issued. It is
	// asked about the caller alone, never a row. It requires ConcealDeniedAsNotFound.
	RefusalDisclosedTo func(caller auth.Principal, tenant model.TenantID) bool
	// HiddenFrom is the module's rule for a stored row that does not exist for this caller,
	// such as another person's own folder. The engine asks it once for every authenticated
	// request, after reading the row and before any authorization decision, and asks it of
	// an absent row too (row nil), so that a hidden row and an absent one cost the same to
	// tell apart. A hidden row is then answered exactly as an absent one: the decision is
	// asked about the same collection-level resource an unknown reference gets, it is
	// recorded the same way, and the answer is the same concealed 404. It never admits a
	// request: a row it does not hide is still authorized as before. An error is an
	// unavailable fact and answers 503, never 404, so a rule must fail alike for a row
	// and for an absent one: an error that depends on the row tells the row apart. It
	// requires ConcealDeniedAsNotFound, a module Kind and IDParam, never a body locator or
	// a body kind selector.
	HiddenFrom func(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs, row model.Record) (bool, error)
	// AlsoAdmits names another permission, and the resource it is asked on, whose holder the
	// route admits as well when its own permission refuses them: who reads the audit ledger of
	// a department lists the backups of its folders without reading the folders. The engine
	// then decides, and records, the request under that permission; ModuleContext.Resource
	// stays the row's, and the handler answers no more than that permission is for. It is
	// asked of an absent and of a hidden row too (row nil) and admits neither. It requires a
	// module Kind and IDParam, never a body locator or a body kind selector.
	AlsoAdmits func(ctx context.Context, caller auth.Principal, tenant model.TenantID, row model.Record) (auth.Permission, auth.ResourceAttrs, bool)
}

// ModuleHandler is a module route handler. It receives the authorized principal,
// the single resolved tenant, and a least-privilege data handle.
type ModuleHandler func(w http.ResponseWriter, r *http.Request, mc ModuleContext)

// ModuleContext is what a module route handler is given.
type ModuleContext struct {
	operation *moduleOperationScope
	// Principal is the authenticated, authorized caller.
	Principal auth.Principal
	// Tenant is the single canonical resolved tenant for the request.
	Tenant model.TenantID
	// RecordingSession is the exact active session ID returned by the recording
	// gate for this request. It is set only for a recorded module route and lets a
	// handler atomically bind governed state to the same session Gate reserved,
	// without re-resolving by credential across a concurrency window.
	RecordingSession model.ID
	// Resource is the exact resource against which the route wrapper authorized
	// this request. Collection routes carry the permission-derived kind with no ID;
	// entity routes additionally carry the target ID and its STORED workspace.
	Resource auth.ResourceAttrs
	// BodyEntityFields retains the canonical body selector/locator values used
	// for entity admission. Unlike Resource.ID, a locator remains the public
	// reference even when lookup resolves a different stored primary ID. Nil
	// on collection and path-only routes; handlers can corroborate their decode.
	BodyEntityFields map[string]string
	// Authorization is the witness that permitted THIS request, for a route registered
	// through the governed door. It is the zero value for the ungoverned doors.
	//
	// It retains the evaluated question, fact versions and time window. Consumers must
	// validate the complete witness and current authority where required; PolicyVersion
	// is only a legacy maximum of independent fact versions, not a shared policy epoch.
	Authorization auth.RouteAuthorizationWitness
	// Data is PINNED to Tenant: a route handler can only ever touch the single
	// tenant the request was authorized for — it cannot pass another tenant id.
	Data ScopedData
	// Standing is the port a fenced writer reads a referenced account's standing
	// through before it stores a reference that lets the account act in the tenant
	// or binds it to a duty there (auth.FencedWrite).
	Standing auth.StandingReader
	// Admission is the admission seam's in-handler door (Server.Admits), set on a module
	// route. Read it through Admits: a context built without it refuses.
	Admission func(context.Context, auth.Request) bool
}

// Admits asks the admission seam whether the request's principal holds perm over resource
// in the request's tenant. A handler uses it for a branch the route's own permission does
// not cover, instead of comparing the rank of the principal's role. A context with no
// Admission (an in-process call, a pump) refuses: deny closed.
func (mc ModuleContext) Admits(ctx context.Context, perm auth.Permission, resource auth.ResourceAttrs) bool {
	if mc.Admission == nil {
		return false
	}
	return mc.Admission(ctx, auth.Request{Principal: mc.Principal, Permission: perm, Tenant: mc.Tenant, Resource: resource})
}

// RefusedForWantOfGrant reports whether the admission seam refuses req only because no role
// or grant holds its permission: the engine's reason is auth.ReasonRBACNotPermitted, so no
// forbid, ceiling, filter or invariant refused it, and it was evaluated. It asks the same
// door as Admits. An admitted request, any other refusal (an evaluation error included), a
// refusal before the engine decided, and a context whose door is not the server's are all
// false: a handler that widens access on "not granted" must not widen it on a fault. The
// approval asks' member door makes the same distinction (member_routes.go memberRefused).
func (mc ModuleContext) RefusedForWantOfGrant(ctx context.Context, req auth.Request) bool {
	if mc.Admission == nil {
		return false
	}
	var dec auth.Decision
	if mc.Admission(context.WithValue(ctx, admitDecisionKey{}, &dec), req) {
		return false
	}
	return dec.Reason == auth.ReasonRBACNotPermitted
}

// ScopedData is the tenant-PINNED data handle a module ROUTE handler receives. It
// exposes View/Mutate with NO tenant parameter — every operation runs against the
// request's single authorized tenant. (Event-driven modules use the
// tenant-parameterized ModuleData via DataConsumer instead.)
type ScopedData interface {
	// View runs fn read-only against the pinned tenant.
	View(ctx context.Context, fn func(store.Scope) error) error
	// Mutate runs fn read-write against the pinned tenant.
	Mutate(ctx context.Context, fn func(store.Scope) error) error
	// Export runs fn over the pinned tenant's exportable data (its ledger and its
	// module records). It is the portability door: unlike View it survives a
	// withdrawal of service, and it is recorded on the tenant's chain when used
	// during one. A module route that is NOT giving the customer their own data
	// back must not call it.
	Export(ctx context.Context, fn func(store.ExportScope) error) error
}

// scopedData pins a store to one tenant (the request's resolved tenant).
type scopedData struct {
	st     store.Store
	tenant model.TenantID
}

func (d scopedData) View(ctx context.Context, fn func(store.Scope) error) error {
	return d.st.View(ctx, d.tenant, confineIfMarked(ctx, d.tenant, fn))
}

func (d scopedData) Export(ctx context.Context, fn func(store.ExportScope) error) error {
	return d.st.Export(ctx, d.tenant, fn)
}

func (d scopedData) Mutate(ctx context.Context, fn func(store.Scope) error) error {
	// Mutate is confined exactly like View, and for the same reason: after the
	// PDP has authorized a route on ONE target, the handler can still touch other
	// rows of the tenant. It is also the path several governed READS take, since
	// they self-audit in a committed transaction.
	return d.st.Mutate(ctx, d.tenant, confineIfMarked(ctx, d.tenant, fn))
}

// confineIfMarked wraps a unit-of-work callback so it receives a
// workspace-confined Scope whenever the request context carries a confinement
// for this tenant (B-03). Without the mark it returns fn unchanged, so
// every engine path — the four pumps, boot, the schedulers — keeps the raw
// tenant-pinned Scope it has always had.
//
// A confinement that cannot be RESOLVED (a membership pointing at a deleted
// workspace, a tenant whose default workspace was never seeded) fails the unit
// of work rather than running it unconfined.
func confineIfMarked(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) func(store.Scope) error {
	b, confined := moduleBoundaryFrom(ctx, tenant)
	if !confined {
		return fn
	}
	return func(sc store.Scope) error {
		confinedScope, err := store.ConfineWorkspaceWith(ctx, sc, b.workspace, b.owner, b.confinedReads(ctx))
		if err != nil {
			return err
		}
		return fn(confinedScope)
	}
}

// NewScopedData pins st to tenant. It is exported so the composition root can
// construct a ModuleContext for non-HTTP paths (e.g. the MCP retrieval upstream).
//
// It carries ENGINE authority: the returned handle confines only when the
// context it is used with was marked by an authorized HTTP request. The four
// in-process pumps call it with an unmarked context and are unaffected.
func NewScopedData(st store.Store, tenant model.TenantID) ScopedData {
	return scopedData{st: st, tenant: tenant}
}

// ModuleData is the least-privilege data seam a module receives. It exposes only
// tenant-scoped View/Mutate — never the cross-tenant System path, never the auth
// partition. A module can read/write within a tenant (as the engine does for
// ingest) but cannot provision, list across tenants, or reach credentials.
type ModuleData interface {
	// View runs fn in a read-only transaction pinned to tenant.
	View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
	// Mutate runs fn in a read-write transaction pinned to tenant.
	Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
}

// DataConsumer is the engine-side seam by which an in-process module receives its
// data handle at boot (before Start), analogous to SchemaProvider for schema. An
// out-of-process module cannot receive it (no store over the wire) and is a bus
// consumer only.
type DataConsumer interface {
	// UseData hands the module its tenant-scoped data accessor.
	UseData(ModuleData)
}

// moduleData adapts a store.Store to ModuleData, withholding System by construction.
type moduleData struct{ st store.Store }

// moduleDataWithBarrier preserves the optional store.DispositionBarrier
// capability when the underlying store provides it, applying the same
// request-scoped confinement to the barrier's read check.
type moduleDataWithBarrier struct{ moduleData }

var _ store.DispositionBarrier = moduleDataWithBarrier{}

// NewModuleData returns a least-privilege ModuleData over st (used by the engine
// boot to satisfy a module's DataConsumer seam).
func NewModuleData(st store.Store) ModuleData {
	if _, ok := st.(store.DispositionBarrier); ok {
		return moduleDataWithBarrier{moduleData: moduleData{st: st}}
	}
	return moduleData{st: st}
}

// View/Mutate honor the same request-scoped confinement as ScopedData. A module
// holds this handle from boot, so it has no principal of its own; the authority
// that applies is the one carried by the context it is called with. Called from
// a background pump (an unmarked context) it is engine-authoritative as before;
// called from inside an authorized request by a handler that reached for the
// boot handle instead of mc.Data, it is confined.
func (m moduleData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return m.st.View(ctx, tenant, confineIfMarked(ctx, tenant, fn))
}

func (m moduleData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return m.st.Mutate(ctx, tenant, confineIfMarked(ctx, tenant, fn))
}

func (m moduleDataWithBarrier) WithDispositionBarrier(
	ctx context.Context,
	tenant model.TenantID,
	check func(store.Scope) error,
	destroy func(context.Context) error,
) error {
	if check != nil {
		check = confineIfMarked(ctx, tenant, check)
	}
	return m.st.(store.DispositionBarrier).WithDispositionBarrier(ctx, tenant, check, destroy)
}

// DepartmentAuthority returns ctx for a handler whose route admitted the caller at
// one department (mc.Resource.WorkspaceID, by CollectionScopeRef): a caller confined
// to that department by its placement keeps its principal but not the store's
// confinement, which refuses the tenant-wide ledgers (budget policies, the folder
// registry) the department's administrator was admitted to act on. The admission is
// the authority, so the handler must read and write only that department's rows. A
// route that admitted no department, or an unconfined caller, gets ctx unchanged.
func DepartmentAuthority(ctx context.Context, mc ModuleContext) context.Context {
	if mc.Resource.WorkspaceID.IsZero() {
		return ctx
	}
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); !confined {
		return ctx
	}
	return context.WithValue(ctx, ctxKeyModuleBoundary, nil)
}

// EngineAuthority returns ctx without the request's workspace-confinement mark, so the
// module data reached with it runs with the engine's authority. It is for the POLICY a
// confined caller's answer is decided by — the assignments of who may use a tool, the
// approval policies, the stop posture — which carries no lineage because it belongs to
// the organization, not to a department, exactly as Admits asks the authorization
// engine. The principal stays on ctx. Rows read with it are never returned to the
// caller as read: the handler decides from them, or keeps only the rows that apply to
// the caller.
func EngineAuthority(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKeyModuleBoundary, nil)
}

// CallerAuthority returns ctx reading tenant's data as a request of p reads it: without the
// mark ctx carried, and with p's own workspace confinement. It is for a question about a
// person asked away from a request of theirs (whether the person of a running session still
// holds its folder), so the answer comes from the rows their request would see.
func CallerAuthority(ctx context.Context, tenant model.TenantID, p auth.Principal) context.Context {
	return withModuleRequestBoundary(EngineAuthority(ctx), tenant, p)
}

// reservedAPISegments are top-level path/namespace segments a module may not use.
var reservedAPISegments = map[string]bool{
	"v1": true, "m": true, "auth": true, "system": true, "setup": true,
	"audit": true, "agents": true, "access-edges": true, "users": true,
	"tokens": true, "memberships": true, "orgs": true, "server-info": true,
	"healthz": true, "openapi.json": true, "core": true, "scim": true,
}

// validateNamespace checks a module API namespace: a lowercase identifier, not a
// reserved segment, bounded in length (mirrors the store's module-namespace rule).
func validateNamespace(ns string) error {
	if !isModuleNamespace(ns) {
		return fmt.Errorf("api: invalid module namespace %q", ns)
	}
	if reservedAPISegments[ns] {
		return fmt.Errorf("api: module namespace %q is reserved", ns)
	}
	return nil
}

// isModuleNamespace reports whether s is a valid module API route namespace: it must
// start with a lowercase letter, contain only lowercase letters, digits, '_' or '-',
// be at most 32 chars, and not end in a separator. A '-' is permitted as an INTERNAL
// separator so a route-only console module can mount the hyphenated REST namespaces the
// web already calls (e.g. /v1/m/claude-policy, /v1/m/claude-agents —). A module
// that ALSO registers store entities keys them by a dotted Kind ("<ns>.<entity>") whose
// namespace must be a SQL-safe identifier, so such modules keep a hyphen-free namespace
// by convention (the store registry enforces its own rule); the route-only consoles own
// no entities and reuse the governance module's tables.
func isModuleNamespace(s string) bool {
	if len(s) == 0 || len(s) > 32 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	last := s[len(s)-1]
	if last == '-' || last == '_' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '_' && c != '-' && (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
