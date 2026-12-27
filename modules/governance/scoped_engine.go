// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	cedar "github.com/cedar-policy/cedar-go"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Cedar as a POSITIVE, SCOPED grant engine. This file elevates the embedded
// Cedar engine from a deny-only overlay (cedar.go: a forbid-overlay that can only
// narrow an RBAC grant) to an authorization engine that GRANTS along the axis
// (workspace → agent-group → agent → resource/folder), enforced through the new
// auth.ScopedAuthorizer seam.
//
// How a binary Cedar decision becomes three-valued. cedar-go's Authorize is
// deny-by-default and forbid-overrides-permit. Its Diagnostic.Reasons names the
// DETERMINING policies, which lets us recover the three-valued effect the Authorizer
// needs WITHOUT the cedar.go base-permit hack:
//
//	Allow                          → EffectGrant   (a permit matched, no forbid)
//	Deny  && len(Reasons) > 0      → EffectForbid  (a forbid matched — it determined the deny)
//	Deny  && len(Reasons) == 0     → EffectAbstain (default-deny: no permit and no forbid)
//
// This is why a permit can now GRANT (Allow→EffectGrant) while a forbid still
// RESTRICTS, and an empty/irrelevant policy ABSTAINS so the RBAC decision stands —
// the back-compat invariant. (Verified against cedar-go v1.8.0 authorize.go.)
//
// Scope resolution. A grant like `permit(principal, action, resource) when { resource
// in Workspace::"payments" }` needs the resource's lineage as a Cedar entity
// graph. The scopeResolver reads that lineage from the store for the request's TRUE
// resource (the caller passes an entity id; the resolver reads the stored row, so the
// workspace/path/group membership can never be forged) and materializes it as Cedar
// entities whose Parents encode containment, so Cedar's transitive `in` does the
// hierarchy walk.

// Cedar entity types for the scope graph (besides cedar.go's Principal/Action/
// Resource). Workspaces and agent-groups are referenced by their tenant-unique,
// stable SLUG so an authored policy reads `Workspace::"payments"`, not a UUID;
// folder ancestors are referenced by Resource id (a Resource has no slug). A
// principal's role and owning user are parents so a grant can target `Role::"admin"`
// or `User::"<id>"`.
const (
	cedarTypeWorkspace  = "Workspace"
	cedarTypeAgentGroup = "AgentGroup"
	cedarTypeUser       = "User"
	cedarTypeRole       = "Role"
	// cedarTypeGroup is a DIRECTORY group the principal is a (gated, possibly
	// nested) member of — distinct from cedarTypeAgentGroup, which groups agent
	// RESOURCES. A grant may target `Group::"<group-id>"` (S256, scopedadmin.go
	// subjectGroup); the principal carries one parent per group in
	// Principal.GroupsIn, so it is `in` every group it belongs to.
	cedarTypeGroup = "Group"
)

// grantSet is a tenant's compiled scoped-grant policy: a Cedar policy set of permit
// AND forbid rules (NO implicit base permit — unlike cedar.go's restrict-only
// overlay — so a permit genuinely grants). Immutable once compiled.
type grantSet struct {
	policies *cedar.PolicySet
	source   string
}

// compileGrantSet compiles operator Cedar source as a GRANT policy (no base permit).
// A syntactically invalid policy fails here so a broken policy never reaches the hot
// path (deny-closed: the caller keeps the prior compiling set).
func compileGrantSet(src string) (*grantSet, error) {
	ps, err := cedar.NewPolicySetFromBytes("governance.grants.cedar", []byte(src))
	if err != nil {
		return nil, err
	}
	return &grantSet{policies: ps, source: src}, nil
}

// scopeResolver reads the scope lineage of a request's resource from the store
// and builds the Cedar entity graph (the resource with its workspace/folder/agent-
// group parents, plus those container entities). It holds the module's tenant-scoped
// data handle; every read runs in ONE read-only View pinned to the request tenant.
type scopeResolver struct {
	data dataView
}

// dataView is the minimal read seam the resolver needs (satisfied by api.ModuleData).
// Narrowing it to View keeps the resolver from ever mutating on the authorization
// path and makes it trivial to fake in tests.
type dataView interface {
	View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error
}

// engineAuthorityView is the data handle of what decides, the deny rules (evaluator) and the
// resolver: every read of the authorization machinery runs with the engine's authority, whatever
// context the decision is asked with. A route's own authorization runs before the request boundary
// is installed and already reads so; a decision a handler asks later (a folder's right, a launch's
// admission) carries the boundary of a person confined to a department, through which neither the
// tenant's policy (its deny rules, its inheritance filters) nor the stored workspace of a target
// outside the department can be read. The confinement would take such a target for one in no
// workspace.
type engineAuthorityView struct{ data dataView }

func (v engineAuthorityView) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return v.data.View(api.DetachRequestContext(ctx), tenant, fn)
}

// resolve builds the Cedar request entities for req: the principal entity (with its
// role/user parents) and the resource entity (with its resolved scope parents).
// All store reads happen inside a single View; a store error fails the caller closed.
//
// The fourth result is the inheritance filter's mark (inheritance_filter_walk.go): the
// container nodes on the target's lineage that a filter row names for the target's class.
func (r *scopeResolver) resolve(ctx context.Context, req auth.Request) (cedar.EntityMap, cedar.EntityUID, cedar.EntityUID, []cedar.EntityUID, []auth.DecisionRemoval, error) {
	em := cedar.EntityMap{}
	pUID := buildPrincipalEntity(req, em)

	resUID := resourceUID(req)
	attrs := baseResourceAttrs(req)

	// Fast path: a collection-level action with no declared workspace has no scope to
	// resolve, so it never opens a store transaction (the eventing path's ScopedPrincipal
	// deliveries and any non-entity, non-workspace request land here). A scope-tree grant
	// simply will not match; an attribute grant still can off the request attributes.
	if !requestHasScope(req) {
		em[resUID] = cedar.Entity{UID: resUID, Attributes: cedar.NewRecord(attrs)}
		return em, resUID, pUID, nil, nil, nil
	}

	var marks []cedar.EntityUID
	var removals []auth.DecisionRemoval
	err := r.data.View(ctx, req.Tenant, func(sc store.Scope) error {
		parents, extra, e := r.readScope(ctx, sc, req, em)
		if e != nil {
			return e
		}
		for k, v := range extra {
			attrs[k] = v
		}
		em[resUID] = cedar.Entity{UID: resUID, Parents: cedar.NewEntityUIDSet(parents...), Attributes: cedar.NewRecord(attrs)}
		marks, removals, e = markFilteredNodesDetailed(ctx, sc, req, em, resUID)
		return e
	})
	if err != nil {
		return nil, cedar.EntityUID{}, cedar.EntityUID{}, nil, nil, err
	}
	return em, resUID, pUID, marks, removals, nil
}

// buildPrincipalEntity materializes the principal as a Cedar entity with its
// role-in-tenant, owning user and directory-group memberships as parents (so a
// grant/forbid may target `Role::"admin"`, `User::"<id>"` or `Group::"<group-id>"`)
// and its kind/AAL/delegation state as attributes (so a rule may gate on
// `context.aal`, principal kind or whether the credential is delegated). It adds
// the entity to em and returns its UID. It needs NO store access — everything is
// on req.Principal, including the GATED group closure loadGrants resolved
// (Principal.GroupsIn) — so BOTH the scope-resolved path (Scoped) and the
// store-free restrict-view (evalGrantBasic, the hooks PEP) build the IDENTICAL
// principal graph; otherwise a `forbid(principal in Role::…)` (or a group-subject
// grant) would match on one path and silently not fire on the other.
func buildPrincipalEntity(req auth.Request, em cedar.EntityMap) cedar.EntityUID {
	uid := cedar.NewEntityUID(cedarTypePrincipal, cedar.String(string(req.Principal.CredID)))
	var parents []cedar.EntityUID
	if !req.Principal.UserID.IsZero() {
		parents = append(parents, cedar.NewEntityUID(cedarTypeUser, cedar.String(req.Principal.UserID.String())))
	}
	if role, ok := req.Principal.RoleIn(req.Tenant); ok && role != "" {
		parents = append(parents, cedar.NewEntityUID(cedarTypeRole, cedar.String(role)))
	}
	// S256: one Group:: parent per directory group the principal is a gated member
	// of in this tenant (its direct groups AND every group they nest under). The
	// principal is `in` each, so a grant on a group — or a group it descends from —
	// matches. The set is empty for a token/synthetic principal (it carries none);
	// the groups that bind a token through its person are asked about beside this
	// graph, for what they restrict only (authorizeRestricted).
	for _, gid := range req.Principal.GroupsIn(req.Tenant) {
		parents = append(parents, cedar.NewEntityUID(cedarTypeGroup, cedar.String(gid)))
	}
	attributes := cedar.RecordMap{
		"kind":         cedar.String(string(req.Principal.Kind)),
		"aal":          cedar.Long(int64(req.Principal.AAL)),
		"is_delegated": cedar.Boolean(false),
		// The organization's owner, not one confined to a department: a role's denies
		// never apply to them (rbac_projection.go denyExemption).
		"organization_owner": cedar.Boolean(req.Principal.OrganizationOwnerIn(req.Tenant)),
	}
	if actAs, delegated := req.Principal.ActAs(); delegated {
		attributes["is_delegated"] = cedar.Boolean(true)
		attributes["act_as"] = cedar.String(actAs.String())
	}
	em[uid] = cedar.Entity{
		UID:        uid,
		Parents:    cedar.NewEntityUIDSet(parents...),
		Attributes: cedar.NewRecord(attributes),
	}
	return uid
}

// readScope resolves the resource's scope parents (and any store-authoritative
// extra attributes) for the request, adding container entities to em. For an entity-
// level action it reads the stored row's lineage (store.Ancestors: uncheatable
// workspace/path/group); for a collection-level action it uses only the caller-declared
// workspace.
func (r *scopeResolver) readScope(ctx context.Context, sc store.Scope, req auth.Request, em cedar.EntityMap) ([]cedar.EntityUID, cedar.RecordMap, error) {
	// A Session inherits its owning agent's groups — but ONLY when the route asks
	// for it, and ONLY for groups in the session's own workspace.
	//
	// ⛔ THE FIRST VERSION OF THIS DID IT UNCONDITIONALLY AND THAT WAS A REAL,
	// GLOBAL WIDENING. The adversarial contrast refuted the comment that used to
	// stand here ("a correction and not a widening") with a differential test, and
	// it was right on both counts:
	//
	//  1. this resolver is wired ONCE for the whole engine (cmd/olivares/boot.go),
	//     and is consumed by AuthZEN per row and by access-review as well as by
	//     request authorization. A parent added here is added for every caller,
	//     not for the cockpit;
	//  2. an AgentGroup hangs off its OWN workspace, and the membership API only
	//     checks that both ids exist — so an agent in workspace A can belong to a
	//     group in workspace B. Unconditionally, a permit scoped to workspace B
	//     then reached a Session that lives in A. Measured: Scoped=EffectGrant and
	//     Authorizer Allow=true for exactly that shape.
	//
	// Both halves are closed rather than documented:
	//
	//  · OPT-IN. Without Route.SessionInheritsAgentGroups the parents are exactly
	//    what they were before this change, so every existing route decides
	//    bit-for-bit as before and no deployment's authorization moves;
	//  · SAME WORKSPACE. Even opted in, a group outside the session's workspace is
	//    not a parent (store.AncestryOptions.SessionAgentGroups). A department that
	//    genuinely spans workspaces is a decision to raise, not one to inherit by
	//    accident from a membership row.
	//
	// What it still buys is what it was for: the department forbid-unless of
	// docs/contracts/COCKPIT-02-authz.md §6 reaches a session run by an agent in
	// that department. Without SOME form of this, that rule matches no session at
	// all and denies every principal, confined or not.
	//
	// The lineage still comes from the STORED row (s.AgentID), never from the
	// caller, so it cannot be forged — the property is untouched.
	anc, found, err := store.Ancestors(ctx, sc, req.Resource.Kind, model.ID(req.Resource.ID),
		store.AncestryOptions{SessionAgentGroups: req.Route.SessionInheritsAgentGroups})
	if err != nil {
		return nil, nil, err
	}
	if !found {
		// A collection-level action, a row that is gone, or not an entity
		// (model/provider/…): there is no workspace tree to walk, but the caller-declared
		// workspace (if any) still applies for an attribute grant, and the request's own
		// kind/sensitivity attributes do.
		return r.declaredScope(ctx, sc, req, em)
	}
	wsUID := workspaceUID(anc.Workspace, anc.WorkspaceAncestors, em)
	parents := []cedar.EntityUID{wsUID}
	var extra cedar.RecordMap
	switch req.Resource.Kind {
	case "session":
		// A Session has no stored Sensitivity field (model.Session), so — unlike the
		// resource case below — there is no store-authoritative sensitivity to override;
		// the base request sensitivity stands. If Session ever gains one, add it here.
		extra = cedar.RecordMap{}
		if !anc.Session.ModelID.IsZero() {
			extra["model"] = cedar.String(anc.Session.ModelID.String())
		}
		if !anc.Session.AgentID.IsZero() {
			extra["agent"] = cedar.String(anc.Session.AgentID.String())
		}
	case "resource":
		parents = resourceTreeParents(anc.Folders, wsUID, em)
		extra = cedar.RecordMap{"resource_kind": cedar.String(anc.Resource.Kind)}
		// The stored sensitivity is authoritative over a caller-supplied one (the
		// caller may not know it); it is always present so a forbid never silently
		// errors-and-skips on an absent attribute.
		extra["sensitivity"] = cedar.String(anc.Resource.Sensitivity)
	}
	// An agent's groups (the "fold by agent_id" that expands a per-group grant to
	// its agents), an opted-in session's same-workspace groups, or an agent_group's own
	// entity. F3: an entity action on a GROUP (e.g. list its members) must resolve the
	// group's TRUE workspace so a workspace-confined operator cannot read a cross-workspace
	// group. Without that case the caller's "agent"-kinded group id fell through to
	// declaredScope (no workspace tree), so the confinement never bound.
	for _, g := range anc.Groups {
		parents = append(parents, agentGroupUID(g, em))
	}
	return parents, extra, nil
}

// declaredScope is the scope for a collection-level action or an absent/non-tree
// entity: only the caller-DECLARED workspace (Resource.WorkspaceID), if any. It never
// reads an entity row, so a caller cannot widen a grant by naming a workspace whose
// resources they do not actually target — a workspace-scoped grant on a collection
// route is only safe where the handler itself filters to that workspace.
func (r *scopeResolver) declaredScope(ctx context.Context, sc store.Scope, req auth.Request, em cedar.EntityMap) ([]cedar.EntityUID, cedar.RecordMap, error) {
	if req.Resource.WorkspaceID.IsZero() {
		return nil, nil, nil
	}
	slug, above, err := store.WorkspaceLineage(ctx, sc, req.Resource.WorkspaceID)
	if err != nil {
		return nil, nil, err
	}
	return []cedar.EntityUID{workspaceUID(slug, above, em)}, nil, nil
}

// workspaceUID materializes the Workspace entity for a workspace slug and returns its
// UID. Workspaces are keyed by the SLUG store.WorkspaceLineage resolves (zero id ⇒ the
// reserved "default" slug; a dangling id ⇒ the raw id, which can never accidentally
// match a human-authored `Workspace::"<slug>"`).
//
// above are the slugs of the workspaces above it in the organization tree, root first
// (store.Ancestry.WorkspaceAncestors). Each Workspace entity is nested under its parent,
// so `resource in Workspace::"<department>"` reaches a node of every sub-department. With
// no ancestors the entity has no parents, exactly as before departments.
func workspaceUID(slug string, above []string, em cedar.EntityMap) cedar.EntityUID {
	var parent *cedar.EntityUID
	for _, s := range append(append([]string(nil), above...), slug) {
		uid := cedar.NewEntityUID(cedarTypeWorkspace, cedar.String(s))
		if _, ok := em[uid]; !ok || parent != nil {
			entity := cedar.Entity{UID: uid}
			if parent != nil {
				entity.Parents = cedar.NewEntityUIDSet(*parent)
			}
			em[uid] = entity
		}
		parent = &uid
	}
	return *parent
}

// targetWorkspace resolves the workspace an action targets, for the membership-
// confinement check. It returns the STORED workspace of an entity-level action (the
// uncheatable id the caller cannot forge — the same rows readScope trusts) or the caller-
// DECLARED workspace of a collection-level action. known=false means there is no
// workspace-scoped target (a tenant-level action with no declared workspace, or a non-tree
// entity) — the confinement does not restrict such an action. A store error is returned so
// the caller fails closed. Zero (the default workspace) is a REAL target: a principal confined
// to a non-default workspace is denied a default-workspace resource.
func (r *scopeResolver) targetWorkspace(ctx context.Context, req auth.Request) (model.ID, bool, error) {
	id := model.ID(req.Resource.ID)
	if id.IsZero() {
		if req.Resource.WorkspaceID.IsZero() {
			return model.ID(""), false, nil // tenant-level: no workspace target
		}
		return req.Resource.WorkspaceID, true, nil
	}
	var (
		ws    model.ID
		known bool
	)
	err := r.data.View(ctx, req.Tenant, func(sc store.Scope) error {
		switch req.Resource.Kind {
		case "agent":
			a, e := sc.Agents().Get(ctx, id)
			if errors.Is(e, store.ErrNotFound) {
				return nil // gone: no determinable workspace (the action 404s anyway)
			}
			if e != nil {
				return e
			}
			ws, known = a.WorkspaceID, true
		case "session":
			s, e := sc.Sessions().Get(ctx, id)
			if errors.Is(e, store.ErrNotFound) {
				return nil
			}
			if e != nil {
				return e
			}
			ws, known = s.WorkspaceID, true
		case "resource":
			res, e := sc.Resources().Get(ctx, id)
			if errors.Is(e, store.ErrNotFound) {
				return nil
			}
			if e != nil {
				return e
			}
			ws, known = res.WorkspaceID, true
		case "agent_group":
			// F3: a group action's target workspace is the GROUP's stored workspace, so a
			// workspace-confined operator is restricted to its own workspace's groups. Without
			// this the group fell through to default (known=false ⇒ unrestricted), allowing a
			// cross-workspace group read.
			g, e := sc.AgentGroups().Get(ctx, id)
			if errors.Is(e, store.ErrNotFound) {
				return nil
			}
			if e != nil {
				return e
			}
			ws, known = g.WorkspaceID, true
		default:
			// A non-tree entity (model/provider/…) has no workspace tree; a caller-declared
			// workspace, if any, is the only target.
			if !req.Resource.WorkspaceID.IsZero() {
				ws, known = req.Resource.WorkspaceID, true
			}
		}
		return nil
	})
	if err != nil {
		return model.ID(""), false, err
	}
	return ws, known, nil
}

// agentGroupUID materializes an AgentGroup parent (store.Ancestry.Groups) and returns
// its UID. Each group entity is nested under ITS workspace so a `resource in
// Workspace::X` grant also catches an agent whose group lives in X.
func agentGroupUID(g store.AncestorGroup, em cedar.EntityMap) cedar.EntityUID {
	gUID := cedar.NewEntityUID(cedarTypeAgentGroup, cedar.String(g.Slug))
	if _, seen := em[gUID]; !seen {
		em[gUID] = cedar.Entity{UID: gUID, Parents: cedar.NewEntityUIDSet(workspaceUID(g.Workspace, g.WorkspaceAncestors, em))}
	}
	return gUID
}

// resourceTreeParents builds the folder-ancestor chain for a resource from its proper
// folder ancestors (store.Ancestry.Folders, root first, read from its materialized path)
// and returns the resource's direct parents: its immediate parent folder and its own
// workspace (the workspace is also reachable transitively through the chain root, but
// naming it directly keeps `resource in Workspace::X` robust against a malformed path).
// Each proper ancestor is added to em as a Resource entity linked to the next, with the
// root nested under the workspace. A legacy resource with an empty path is a root: its
// only container is the workspace.
func resourceTreeParents(ids []model.ID, wsUID cedar.EntityUID, em cedar.EntityMap) []cedar.EntityUID {
	if len(ids) == 0 {
		return []cedar.EntityUID{wsUID}
	}
	var prev cedar.EntityUID
	for i, id := range ids {
		uid := cedar.NewEntityUID(cedarTypeResource, cedar.String(id.String()))
		var p []cedar.EntityUID
		if i == 0 {
			p = []cedar.EntityUID{wsUID}
		} else {
			p = []cedar.EntityUID{prev}
		}
		if _, seen := em[uid]; !seen {
			em[uid] = cedar.Entity{UID: uid, Parents: cedar.NewEntityUIDSet(p...)}
		}
		prev = uid
	}
	return []cedar.EntityUID{prev, wsUID}
}

// resourceUID is the Cedar resource entity UID for a request: the entity id, or "*"
// for a collection-level action (no specific resource), mirroring cedar.go.
func resourceUID(req auth.Request) cedar.EntityUID {
	id := req.Resource.ID
	if id == "" {
		id = "*"
	}
	return cedar.NewEntityUID(cedarTypeResource, cedar.String(id))
}

// baseResourceAttrs are the resource attributes ALWAYS present on the resource entity
// (kind + sensitivity), seeded from the request and from any caller Extra. They are
// unconditional for the same reason as cedar.go: an ABSENT attribute makes a
// forbid/permit condition ERROR and be silently skipped by Cedar, so a deny rule
// could be neutralized; a present-but-empty attribute simply evaluates the condition
// to false. The store-authoritative values (resolved sensitivity) override these.
func baseResourceAttrs(req auth.Request) cedar.RecordMap {
	attrs := cedar.RecordMap{}
	for k, v := range req.Resource.Extra {
		attrs[cedar.String(k)] = cedar.String(v)
	}
	attrs["kind"] = cedar.String(req.Resource.Kind)
	attrs["sensitivity"] = cedar.String(req.Resource.Sensitivity)
	return attrs
}

// scopedContext builds the Cedar request context: the same fields cedar.go exposes
// (tenant, principal_kind, permission, sensitivity, time) plus `aal` so a grant can
// require a step-up (`context.aal >= 3`).
func scopedContext(req auth.Request, now time.Time) cedar.Record {
	return cedar.NewRecord(cedar.RecordMap{
		"tenant":         cedar.String(string(req.Tenant)),
		"principal_kind": cedar.String(string(req.Principal.Kind)),
		"permission":     cedar.String(string(req.Permission)),
		"sensitivity":    cedar.String(req.Resource.Sensitivity),
		"aal":            cedar.Long(int64(req.Principal.AAL)),
		"time":           cedar.Long(now.Unix()),
	})
}

// actionUID is the Cedar action entity for a request.
//
// It is the route's REGISTERED Action ID when it declares one, and the permission
// otherwise (V269 / COCKPIT-02 §5). The indirection exists because the permission
// parser is a grammar whose last segment must be read, write or admin
// (core/auth/permission.go), so an action like `shell:open` cannot be spelled inside it
// without breaking that grammar for every other module. The route names its action;
// the module cannot, because the value is declared where the route is registered.
//
// Empty is the state of every route in the tree today, and for it this is byte-for-byte
// the previous behavior.
func actionUID(req auth.Request) cedar.EntityUID {
	if a := req.Route.CedarAction; a != "" {
		return cedar.NewEntityUID(cedarTypeAction, cedar.String(a))
	}
	return cedar.NewEntityUID(cedarTypeAction, cedar.String(string(req.Permission)))
}

// listLister is the read surface drainList needs (any typed repository's List).
type listLister[T any] interface {
	List(ctx context.Context, q model.Query) ([]T, model.Page, error)
}

// --- the live, per-tenant scoped-grant engine -------------------------------------

// scopedEngine is the live grant engine the Authorizer's ScopedAuthorizer seam calls.
// It is per-tenant and swappable (an admin publishes a tenant's grants over the C
// PDP authoring surface, pdp_authoring.go), resolving each request's scope through the
// shared scopeResolver. It is ALSO the restrict-view PolicyEvaluator the hooks PEP
// consults as a deny-overlay — the SAME authored policy, evaluated forbid-only
// without scope resolution (a tool-call has no entity to resolve). Safe for concurrent
// use; the hot path reads the per-tenant set under an RLock.
type scopedEngine struct {
	mu sync.RWMutex
	// tenants is the WHOLE live authority snapshot per tenant. It is deliberately
	// one value rather than independent set/selection/freshness maps: callers must
	// never observe a new Cedar set with an old generation, a new signed bound with
	// a process-clock stamp, or any other cross-snapshot mixture. Every replacement
	// is one mutex-protected assignment after a coherent durable View.
	tenants map[model.TenantID]scopedTenantState
	// maxStaleness is the deployment-wide offline-trust bound, wired ONCE at
	// boot from OLIVARES_POLICY_MAX_STALENESS. Zero ⇒ no bound: the connected-node default,
	// so a deployment that never opts into offline-trust behaves EXACTLY as before (a grant
	// never expires). It is set before the server serves — the same happens-before edge as
	// resolver/now/log — so the hot path reads it without a lock.
	maxStaleness time.Duration
	// resolver, now and log are wired ONCE during boot (UseData/Init) before the server
	// starts serving, exactly like the module's other data handles (m.eval.data). The
	// boot→serve goroutine start is the happens-before edge, so the hot path reads them
	// without a lock; tenant snapshots are swapped at runtime under mu.
	resolver *scopeResolver
	now      func() time.Time
	log      *slog.Logger // nil-safe; logs scoped grants/forbids and per-policy eval errors
	// loadTenant is the C3-L1 private, read-only durable load used by the typed
	// evidence paths when a tenant has no usable runtime state (a tenant created
	// after this process started). New binds it to Module.reloadTenantGrants before
	// serving, the same happens-before edge as resolver/now/log. It is deliberately
	// NOT reloadGrantsFn, whose purpose is to force the deferred-activation branch
	// for authoring tests, and never ReloadActivePDP, which can write freshness.
	// Nil ⇒ no lazy load: an engine built directly by a test keeps the exact
	// previous behavior.
	loadTenant func(context.Context, model.TenantID) error
	// admission owns operational bookkeeping for those loads only (exact in-flight
	// ownership plus the bounded completed-failure cooldown). It holds no authority
	// and its mutex is never held with mu. See evidence_runtime_load.go.
	admission *evidenceLoadAdmission
}

var (
	_ auth.ScopedAuthorizer = (*scopedEngine)(nil)
	_ auth.PolicyEvaluator  = (*scopedEngine)(nil)
)

// activationID identifies WHICH STORED SELECTION a loaded set came from: the
// selected revision number of each contributing surface (0 = none selected).
//
// ⛔ TEXT IS NOT IDENTITY, and assuming it was is how this field first shipped
// wrong. appendRevision never deduplicates content (revision.go), so publishing
// the SAME bytes twice creates a second revision — and if that second publish's
// swap FAILS, a digest of the loaded source still matches the store's union and
// reports "applied" for a swap that never happened. The revision numbers cannot
// collide that way.
type activationID struct {
	authored int64
	managed  int64
	adopted  int64
}

// scopedTenantState is an immutable snapshot installed as one unit. The individual
// surface digests preserve byte/provenance identity for authored, managed and adopted
// Cedar even where their normalized concatenation is identical. `unionDigest` binds
// the compiled set to the exact union source. Immutable revision numbers normally imply
// all four digests, but checking them makes a broken/malicious store decorator fail
// closed rather than silently treating two same-generation snapshots as interchangeable.
// Freshness carries the complete signed DDIL anchor tuple even though the hot path only
// needs RefreshedAt and MaxStaleness; equality must not erase that authority boundary.
type scopedTenantState struct {
	set            *grantSet
	selection      activationID
	generation     store.AuthorizationFactRef
	authoredDigest string
	managedDigest  string
	adoptedDigest  string
	unionDigest    string
	freshness      FreshnessRecord
	// identityIncomplete records a generation witness that was read before the
	// durable snapshot failed to read completely. It is deliberately explicit:
	// a complete Cedar policy with no selected surface has the same zero
	// selection/digest shape, but is a valid empty authority snapshot. An
	// incomplete identity is only a fail-closed high-water fence and can never
	// be compiled, reported applied, or compared as an empty policy.
	identityIncomplete bool
	// available means this process has one coherent compiled snapshot. False is an
	// operational unavailable sentinel installed only after reload/boot failure; it
	// carries no raw policy text and makes both Scoped and restrict-view Evaluate
	// fail closed until a coherent snapshot recovers it.
	available      bool
	freshnessValid bool
	// operation is an opaque, in-process CAS token. It is never serialized or
	// derived from authority data: every coherent install/replay and every
	// unavailable mark replaces it, so a stale failure cannot poison a snapshot
	// that was successfully revalidated at the same durable generation.
	operation *scopedStateOperation
}

// Non-zero sized on purpose: distinct allocations must have distinct identities.
type scopedStateOperation struct{ marker byte } //nolint:unused // used by enterprise overlay module-overlay/governance/approval_reviewquality_enterprise_test.go

func nextScopedStateOperation() *scopedStateOperation { return &scopedStateOperation{} }

type scopedInstallResult uint8

const (
	scopedInstallApplied scopedInstallResult = iota
	scopedInstallAlreadyCurrent
	scopedInstallOlder
)

var errScopedSnapshotSameGenerationMismatch = errors.New("governance: same authorization generation carries a different Cedar snapshot")

var errScopedSnapshotCompiledBinding = errors.New("governance: Cedar snapshot has no matching compiled grant set")

// errScopedSnapshotStaleOperation means a reload's durable View was coherent, but a
// later operation changed this process's state at that same generation before the
// candidate could install. Applying the old candidate could resurrect a snapshot that a
// newer reload intentionally made unavailable, so callers retain the newer state.
var errScopedSnapshotStaleOperation = errors.New("governance: Cedar reload observed a stale runtime operation")

// sameIdentity is intentionally stricter than activation identity. A generation is a
// durable authorization witness, not a best-effort cache key: equal generations may be
// replayed only when every durable authority fact read with them agrees. The transient
// freshnessValid safety bit is intentionally excluded so a failed bounded reload can be
// recovered by a later coherent read of the same durable generation.
func (s scopedTenantState) sameIdentity(other scopedTenantState) bool {
	if s.identityIncomplete || other.identityIncomplete {
		return false
	}
	return s.selection == other.selection &&
		s.authoredDigest == other.authoredDigest &&
		s.managedDigest == other.managedDigest &&
		s.adoptedDigest == other.adoptedDigest &&
		s.unionDigest == other.unionDigest &&
		s.freshness.RefreshedAt.Equal(other.freshness.RefreshedAt) &&
		s.freshness.MaxStaleness == other.freshness.MaxStaleness &&
		s.freshness.AdoptedRevision == other.freshness.AdoptedRevision &&
		s.freshness.AdoptedCreatedAt.Equal(other.freshness.AdoptedCreatedAt)
}

// hasCedarCompiledBinding proves that the in-memory evaluator is bound to the
// source digest in this state. The digest is deliberately part of durable
// identity while the pointer is not, but a status response may only say
// `applied` when the pointer actually represents those bytes. An explicitly
// selected empty union is valid only with no grantSet at all.
func hasCedarCompiledBinding(state scopedTenantState) bool {
	if state.identityIncomplete {
		return false
	}
	if state.unionDigest == "" {
		return state.set == nil
	}
	return state.set != nil && contentDigest(state.set.source) == state.unionDigest
}

// tenantState returns one self-consistent installed snapshot. Its bool distinguishes a
// never-loaded tenant from an explicitly installed empty union.
func (e *scopedEngine) tenantState(tenant model.TenantID) (scopedTenantState, bool) {
	if e == nil {
		return scopedTenantState{}, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	state, ok := e.tenants[tenant]
	return state, ok
}

// installIfNotOlder atomically installs a coherent durable snapshot. It is retained for
// callers that already own their runtime operation (including focused engine tests).
// Reload paths that read durable state outside the mutex must use
// installIfNotOlderFromObservedState so a same-G candidate cannot act after another
// operation has changed the cache token.
func (e *scopedEngine) installIfNotOlder(tenant model.TenantID, next scopedTenantState) (scopedInstallResult, error) {
	return e.installIfNotOlderObserved(tenant, nil, false, next)
}

// installIfNotOlderFromObservedState atomically installs a coherent durable snapshot
// whose View began with expected. G+1 may always replace an older runtime state, and G
// may never replace G+1. At an equal generation, a different durable identity is an
// unconditional fail-closed conflict; only an exact identity requires the operation
// token to match. Without that CAS, reload A can read G/T0, reload B can mark G
// unavailable/T1, and A can incorrectly resurrect G from T0.
func (e *scopedEngine) installIfNotOlderFromObservedState(
	tenant model.TenantID,
	expected scopedTenantState,
	expectedLoaded bool,
	next scopedTenantState,
) (scopedInstallResult, error) {
	return e.installIfNotOlderObserved(tenant, &expected, expectedLoaded, next)
}

func (e *scopedEngine) installIfNotOlderObserved(
	tenant model.TenantID,
	expected *scopedTenantState,
	expectedLoaded bool,
	next scopedTenantState,
) (scopedInstallResult, error) {
	if e == nil {
		return scopedInstallOlder, errors.New("governance: scoped grant engine unavailable")
	}
	if !validPolicyAuthorizationEpochFact(tenant, next.generation) {
		return scopedInstallOlder, policyAuthorizationEpochUnavailable("reload snapshot has no exact authorization epoch", nil)
	}
	if !hasCedarCompiledBinding(next) {
		return scopedInstallOlder, errScopedSnapshotCompiledBinding
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tenants == nil {
		e.tenants = map[model.TenantID]scopedTenantState{}
	}
	current, loaded := e.tenants[tenant]
	if expected != nil && expectedLoaded && !loaded {
		return scopedInstallOlder, errScopedSnapshotStaleOperation
	}
	if loaded {
		// A cold failure can install an unavailable sentinel with no durable
		// generation. It is not an authority snapshot, so a reload that *started
		// after that sentinel may recover it with a coherent G. A reload that
		// started before the sentinel, however, must not erase the later failure:
		// require the observed token just as for equal durable generations.
		if !current.available && !validPolicyAuthorizationEpochFact(tenant, current.generation) {
			if expected != nil && (!expectedLoaded || current.operation != expected.operation) {
				return scopedInstallOlder, errScopedSnapshotStaleOperation
			}
			next.operation = nextScopedStateOperation()
			e.tenants[tenant] = next
			return scopedInstallApplied, nil
		}
		switch {
		case next.generation.Version < current.generation.Version:
			return scopedInstallOlder, nil
		case next.generation.Version == current.generation.Version:
			// A generation-only high-water fence is not a zero/empty Cedar
			// identity. A complete candidate at exactly that generation may recover
			// it in one swap, but only when its View began after the fence's
			// operation; a candidate that started earlier is still stale.
			if current.identityIncomplete {
				if expected == nil || !expectedLoaded || current.operation != expected.operation {
					return scopedInstallOlder, errScopedSnapshotStaleOperation
				}
				next.operation = nextScopedStateOperation()
				e.tenants[tenant] = next
				return scopedInstallApplied, nil
			}
			if !next.sameIdentity(current) {
				// A same-G identity conflict is durable-authority evidence, not a
				// transient operation failure. In particular, reload A can read
				// bytes B at G while an older reload B finishes its A/T0 replay as
				// A/T1. Token-CAS must not leave A available merely because B
				// completed later. If current is available, install an
				// identity-shaped unavailable sentinel for the conflicting durable
				// candidate. If a prior conflict already made current unavailable,
				// however, a stale candidate must not rewrite that sentinel: only a
				// View that observed its exact operation may advance to a different
				// unavailable identity. A later exact reread of the retained identity
				// may recover it, but no old compiled set authorizes through conflict.
				if !current.available && (expected == nil || !expectedLoaded || current.operation != expected.operation) {
					return scopedInstallOlder, errScopedSnapshotStaleOperation
				}
				e.tenants[tenant] = unavailableScopedSnapshot(next)
				return scopedInstallOlder, errScopedSnapshotSameGenerationMismatch
			}
			// The durable candidate was captured before expected. Once its full
			// identity agrees, a same-G update must prove that no intervening
			// reload/replay/failure changed the operational token. A valid G+1
			// above remains monotonic without this constraint. An unversioned
			// cold sentinel is separately token-gated above, because an older read
			// could otherwise erase a later failure.
			if expected != nil && (!expectedLoaded || current.operation != expected.operation) {
				return scopedInstallOlder, errScopedSnapshotStaleOperation
			}
			// A coherent durable snapshot can itself prove that authority is
			// unavailable: a selected bounded policy without its required
			// freshness anchor must not leave an older same-G evaluator able to
			// return Allow through the restrict-view. This is not a stale failure
			// mark; it is the current durable result, installed atomically here.
			if current.available && !next.available {
				next.operation = nextScopedStateOperation()
				e.tenants[tenant] = next
				return scopedInstallApplied, nil
			}
			// A prior reload may have installed the exact durable snapshot with its
			// operational freshness bit forced false after a transient read failure.
			// A later coherent read of the SAME facts is the only legal recovery.
			// Never use this branch to downgrade a known-good same-G snapshot.
			if !hasCedarCompiledBinding(current) ||
				(!current.available && next.available) ||
				(!current.freshnessValid && next.freshnessValid) {
				next.operation = nextScopedStateOperation()
				e.tenants[tenant] = next
				return scopedInstallApplied, nil
			}
			// An exact durable replay is still an operation: advance the opaque token
			// so a failure that began before this successful validation cannot mark
			// the cache unavailable afterwards.
			current.operation = nextScopedStateOperation()
			e.tenants[tenant] = current
			return scopedInstallAlreadyCurrent, nil
		}
	}
	next.operation = nextScopedStateOperation()
	e.tenants[tenant] = next
	return scopedInstallApplied, nil
}

// unavailableScopedSnapshot retains only the exact durable authority identity of a
// failed reload. The compiled source is deliberately discarded: the snapshot's purpose
// is to fence every authorization seam until that exact selection/digest/freshness tuple
// can be read and compiled again, not to preserve policy text from a failed attempt.
// Its operation token is always new, so a reload that started before the failure cannot
// recover it merely by finishing later.
func unavailableScopedSnapshot(snapshot scopedTenantState) scopedTenantState {
	snapshot.set = nil
	snapshot.available = false
	snapshot.operation = nextScopedStateOperation()
	return snapshot
}

// unavailableScopedGenerationFence retains a witnessed authorization generation when
// the remainder of its durable Cedar snapshot could not be read. It must not use zero
// selection/digests as a proxy for "unknown": a complete empty union is legitimate.
// The explicit incomplete bit makes this a fail-closed high-water fence that a complete
// same-G reread can recover in one operation.
func unavailableScopedGenerationFence(generation store.AuthorizationFactRef) scopedTenantState {
	return scopedTenantState{
		generation:         generation,
		identityIncomplete: true,
		available:          false,
		operation:          nextScopedStateOperation(),
	}
}

// markUnavailableIfStillSame is the compatibility entry point for a transient reload or
// boot failure. With no coherent durable snapshot, it installs a fail-closed sentinel
// only if the runtime state is still the one observed before that operation. A durable
// snapshot failure must instead use markUnavailableForDurableReloadFailure, whose epoch
// and identity witnesses can safely dominate an older cache entry.
func (e *scopedEngine) markUnavailableIfStillSame(
	tenant model.TenantID,
	expected scopedTenantState,
	expectedLoaded bool,
) {
	e.markUnavailableForTransientReloadFailure(tenant, expected, expectedLoaded)
}

// markUnavailableForTransientReloadFailure handles a reload failure for which no
// coherent durable snapshot was obtained (for example, a View/port error). It has no
// generation or identity witness, so the operation token is its only safe ordering
// signal: a later successful replay or G+1 install must not be poisoned by an older
// transient failure.
func (e *scopedEngine) markUnavailableForTransientReloadFailure(
	tenant model.TenantID,
	expected scopedTenantState,
	expectedLoaded bool,
) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	state, loaded := e.tenants[tenant]
	if !expectedLoaded {
		if loaded {
			return
		}
		if e.tenants == nil {
			e.tenants = map[model.TenantID]scopedTenantState{}
		}
		e.tenants[tenant] = scopedTenantState{operation: nextScopedStateOperation()}
		return
	}
	if !loaded || state.operation != expected.operation {
		return
	}
	state.available = false
	state.freshnessValid = false
	state.operation = nextScopedStateOperation()
	e.tenants[tenant] = state
}

// markUnavailableForObservedGenerationFailure closes a reload error that happened
// AFTER it read an exact authorization epoch but BEFORE it obtained a complete Cedar
// identity. The witnessed generation is a high-water fence, not an empty policy:
//
//   - Gf > live G (and any cold/unversioned state) installs a generation-only
//     unavailable fence regardless of the operation token;
//   - Gf < live G is stale and cannot poison it;
//   - Gf == live G also installs that fence regardless of the operation token.
//
// Once an error follows the epoch read, the durable identity is *incomplete*: it may
// already have observed a changed authored/managed/adopted/freshness component before
// another component failed. Treating equal G as a token-only transient would let a
// delayed old replay rotate the token and continue authorizing from bytes that may no
// longer be the durable authority. The incomplete fence therefore dominates every
// current state at Gf or below. A coherent same-G reread that starts after the fence
// installs directly; it does not need a sacrificial first retry merely to replace an
// incomplete identity.
func (e *scopedEngine) markUnavailableForObservedGenerationFailure(
	tenant model.TenantID,
	expected scopedTenantState,
	expectedLoaded bool,
	generation store.AuthorizationFactRef,
) {
	if e == nil {
		return
	}
	if !validPolicyAuthorizationEpochFact(tenant, generation) {
		e.markUnavailableForTransientReloadFailure(tenant, expected, expectedLoaded)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tenants == nil {
		e.tenants = map[model.TenantID]scopedTenantState{}
	}
	current, loaded := e.tenants[tenant]
	if !loaded || !validPolicyAuthorizationEpochFact(tenant, current.generation) {
		e.tenants[tenant] = unavailableScopedGenerationFence(generation)
		return
	}
	switch {
	case generation.Version > current.generation.Version:
		e.tenants[tenant] = unavailableScopedGenerationFence(generation)
		return
	case generation.Version < current.generation.Version:
		return
	}
	// The error followed a durable epoch observation, so an equal G is not an
	// innocuous operation failure. It can carry a partially observed identity
	// (for example authored B followed by a managed-list error) that conflicts
	// with a delayed exact replay of authored A. Replace the full state with an
	// explicit incomplete fence even when that replay has already rotated the
	// operation token. Only a subsequent complete snapshot read can recover it.
	e.tenants[tenant] = unavailableScopedGenerationFence(generation)
}

// markUnavailableForDurableReloadFailure closes a reload failure after a coherent
// durable snapshot was captured but before it could become an available evaluator
// (typically Cedar compilation or a same-G install conflict). The observed generation
// and byte/provenance identity carry stronger ordering evidence than an in-process
// operation token:
//
//   - a failed G+1 dominates an older live G even if an old G replay rotated its token;
//   - a failed older G cannot poison a live G+1;
//   - at equal G, a different selection/digest/freshness identity is itself a
//     fail-closed conflict even if an old replay rotated the token;
//   - only an equal, exact durable identity falls back to token-CAS, because that is a
//     transient failure rather than new conflicting authority.
//
// The dominant case installs an unavailable identity-shaped snapshot rather than
// mutating the old one. A later coherent reread of that exact identity can therefore
// install its compiled set atomically; no raw policy source is retained here.
func (e *scopedEngine) markUnavailableForDurableReloadFailure(
	tenant model.TenantID,
	expected scopedTenantState,
	expectedLoaded bool,
	failed scopedTenantState,
) {
	if e == nil {
		return
	}
	if !validPolicyAuthorizationEpochFact(tenant, failed.generation) {
		e.markUnavailableForTransientReloadFailure(tenant, expected, expectedLoaded)
		return
	}
	if failed.identityIncomplete {
		e.markUnavailableForObservedGenerationFailure(tenant, expected, expectedLoaded, failed.generation)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tenants == nil {
		e.tenants = map[model.TenantID]scopedTenantState{}
	}
	current, loaded := e.tenants[tenant]
	if !loaded {
		// The durable failure is more informative than a cold sentinel: retain
		// its exact identity so a future exact reread can recover in one swap.
		e.tenants[tenant] = unavailableScopedSnapshot(failed)
		return
	}
	if !validPolicyAuthorizationEpochFact(tenant, current.generation) {
		// A cold sentinel proves only that a reload failed; it has no durable
		// generation or identity that can order it against this witnessed
		// failure. Let the latter dominate. Otherwise a candidate captured before
		// the cold mark can recover through its matching token despite the newer
		// durable snapshot already being known bad.
		e.tenants[tenant] = unavailableScopedSnapshot(failed)
		return
	}
	switch {
	case failed.generation.Version > current.generation.Version:
		e.tenants[tenant] = unavailableScopedSnapshot(failed)
		return
	case failed.generation.Version < current.generation.Version:
		return
	case !failed.sameIdentity(current):
		// The runtime may already be unavailable from a later same-G conflict.
		// A failure whose View began before that operation carries no ordering
		// privilege to overwrite the sentinel's identity; retaining it keeps a
		// subsequent exact reread able to recover in one pass. A View that saw
		// the current token may advance to the newly observed unavailable identity.
		if !current.available && (!expectedLoaded || current.operation != expected.operation) {
			return
		}
		e.tenants[tenant] = unavailableScopedSnapshot(failed)
		return
	}
	// At an equal exact durable identity, no durable fact orders the failure after
	// a later replay. Preserve the existing token-CAS behavior.
	if !expectedLoaded || current.operation != expected.operation {
		return
	}
	current.available = false
	current.freshnessValid = false
	current.operation = nextScopedStateOperation()
	e.tenants[tenant] = current
}

// grantExpired reports whether the tenant's POSITIVE scoped grants have expired under
// the offline-staleness bound: the deployment set a maxStaleness AND the
// active policy has not been re-established within it. It is the ONLY thing that turns a
// Cedar permit into a deny-closed abstain — forbid rules are NEVER expired (a stale
// restriction can only restrict, never escalate). With no bound (the connected-node
// default) it always returns false, so nothing changes for a normal deployment.
func (e *scopedEngine) grantExpired(tenant model.TenantID) bool {
	state, loaded := e.tenantState(tenant)
	return e.grantExpiredState(state, loaded, e.clock())
}

// grantExpiredState evaluates expiry from the SAME immutable state used for a Cedar
// decision. It is deliberately separate from grantExpired so Scoped can hold one read
// across policy evaluation; otherwise a reload between getSet and expiry would mix G
// with G+1's freshness/bound.
func (e *scopedEngine) grantExpiredState(state scopedTenantState, loaded bool, now time.Time) bool {
	// Expiry is meaningful only for a *loaded, available* set whose forbids remain
	// evaluated while its permits degrade to abstain. An absent runtime or an
	// unavailable sentinel has no such set: both authorization seams already fail
	// closed and GET reports live_activation=deferred, rather than inventing an
	// expired policy state that this process did not load.
	if !loaded || !state.available || state.selection == (activationID{}) {
		return false
	}
	bound := e.maxStaleness
	if loaded && state.freshness.MaxStaleness > 0 {
		bound = state.freshness.MaxStaleness
	}
	// Strict precedence is tenant override > deployment default > no bound.
	if bound <= 0 {
		return false
	}
	// A bounded selection with no valid durable anchor is not "fresh by absence".
	// Preserve forbids in the compiled set, but expire all permits until a coherent
	// reload can prove the anchor. This closes failed boot/backfill and partial-capability
	// paths without inventing a process-time stamp.
	if !state.freshnessValid || state.freshness.RefreshedAt.IsZero() {
		return true
	}
	return now.Sub(state.freshness.RefreshedAt) > bound
}

// clock returns the engine's time source (injectable for tests).
func (e *scopedEngine) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

// Scoped resolves the request's scope and evaluates the tenant's authored grant
// policy, returning the three-valued effect. A tenant with no authored grants ABSTAINS
// without reading any lineage; the one store read it pays, for a request that names an
// entity or a workspace, is the inheritance-filter table (scopedWithoutGrants), because a
// filter is a row of its own and bites without a grant policy. Resolution or evaluation
// that cannot complete fails CLOSED (a scope policy we cannot evaluate must not silently
// drop a forbid).
func (e *scopedEngine) Scoped(ctx context.Context, req auth.Request) (auth.ScopedDecision, error) {
	return e.scopedWithExplanation(ctx, req, nil)
}

// ScopedExplanation returns the decision and the determining policies from one
// evaluation, never a second policy read that could describe a different answer.
func (e *scopedEngine) ScopedExplanation(ctx context.Context, req auth.Request) (auth.ScopedDecision, auth.DecisionExplanation, error) {
	var explanation auth.DecisionExplanation
	decision, err := e.scopedWithExplanation(ctx, req, &explanation)
	return decision, explanation, err
}

func (e *scopedEngine) scopedWithExplanation(ctx context.Context, req auth.Request, explanation *auth.DecisionExplanation) (auth.ScopedDecision, error) {
	// WORKSPACE CONFINEMENT. A principal whose membership is confined to a workspace
	// (Membership.WorkspaceID) may act ONLY within it — any action targeting a DIFFERENT
	// workspace is FORBIDDEN, overriding its tenant-wide RBAC role (the forbid effect, which
	// the Authorizer applies before RBAC). Checked BEFORE the no-grants fast path so it holds
	// even for a tenant with no authored scoped grants. Additive/back-compat: a principal with
	// no workspace-scoped membership (ConfinedWorkspaceIn ok=false) skips this entirely — every
	// existing decision is byte-identical. A superadmin acting as the tenant owner
	// retains any stored workspace confinement like another tenant principal.
	if confinedWS, confined := req.Principal.ConfinedWorkspaceIn(req.Tenant); confined {
		if e.resolver == nil {
			return auth.ScopedDecision{}, errors.New("governance: scope resolver unavailable")
		}
		targetWS, known, err := e.resolver.targetWorkspace(ctx, req)
		if err != nil {
			return auth.ScopedDecision{}, err // deny-closed: cannot determine the target workspace
		}
		if !known || targetWS == confinedWS {
			// The rows the exception below reads, read for every other resource too and
			// discarded: a question about another department's or the organization's folder
			// takes as long as one about an id that names nothing, so its time does not tell
			// that the folder exists. It decides nothing.
			if _, err := e.confinedFolderGrantsNaming(ctx, req); err != nil {
				return auth.ScopedDecision{}, err
			}
		}
		switch {
		case known && targetWS != confinedWS:
			// The one exception: a folder of the organization that a live grant names
			// to the person or their department (confined_folder_grants.go).
			if granted, err := e.confinedFolderGrant(ctx, req, explanation); err != nil {
				return auth.ScopedDecision{}, err
			} else if granted != nil {
				e.logEffect(req, "workspace-confinement-folder-grant")
				return *granted, nil
			}
			// A resolved entity/workspace action on a DIFFERENT workspace: forbidden. Marked as
			// the confinement it is, so a resolver asking about another department's assignment
			// does not take it for a forbid of what that assignment names.
			e.logEffect(req, "workspace-confinement-forbid")
			return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "workspace confinement: action targets a workspace outside the principal's membership", OutsideConfinement: true}, nil
		case auth.IsOrganizationWideRead(req.Permission):
			// A READ of the whole organization (the access matrix, the audit record, the security
			// posture, the API tokens) has no department's part to filter to, so forbid it here
			// (covering every route that uses these perms in one place) rather than abstaining to a
			// tenant-wide read. Naming the principal's own workspace does not make one: a question
			// asked inside the confinement (Request.WithinConfinement) gets the same answer.
			e.logEffect(req, "workspace-confinement-forbid-organization-read")
			return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "workspace confinement: this read covers the whole organization and has no department view"}, nil
		case !known && req.Permission.Verb() != auth.VerbRead && !auth.ConfinementKeepsOwn(req.Permission):
			// An INDETERMINATE target for a WRITE/ADMIN action — a collection create (the body
			// workspace is not on the authz request), a tenant-level config/membership/token
			// write, a non-workspace-scoped resource, or a missing entity. A confined principal
			// carries no tenant-level authority, so it may not perform a mutation it cannot prove
			// targets its own workspace (that would be a cross-workspace or tenant-wide write —
			// the class of escape the adversarial review found). Deny-closed. A READ is left to
			// ABSTAIN so the principal still reaches tenant-level reads it is entitled to,
			// row-filtered to its workspace at the handler (e.g. the members roster). So is a
			// write that reaches only the person's own rows (ConfinementKeepsOwn: their own
			// provider account and key): the authored rules below still decide it.
			e.logEffect(req, "workspace-confinement-forbid-indeterminate-write")
			return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "workspace confinement: a confined principal cannot perform a tenant-level or cross-workspace write"}, nil
		}
	}
	return e.scopedPolicy(ctx, req, explanation)
}

// RoleDenies reports whether a forbid projected from a custom role's deny matches req
// (auth.RoleDenyExplainer). The projection writes each such forbid with its grant's id
// (rbac_projection.go, policytext.Rule.GrantID), which an operator's free-form forbid does
// not carry, so a match names a role the principal holds and not a rule of the policy.
//
// It asks the live snapshot the request's own question once more, on the refusal path
// only, to word the refusal: it decides nothing, writes nothing and captures nothing, and
// anything it cannot establish (no snapshot, an unavailable one, a lineage read that
// fails) is false, which keeps the refusal's plain sentence. The owner's exemption is the
// forbid's own `unless`, evaluated here as on the decision.
func (e *scopedEngine) RoleDenies(ctx context.Context, req auth.Request) bool {
	return slices.ContainsFunc(e.refusingForbids(ctx, req), func(policy *cedar.Policy) bool {
		return policyAnnotation(policy, grantIDAnnotation) != ""
	})
}

// maxRefusingRuleName bounds the rule's name a refusal carries: a longer one is no name.
const maxRefusingRuleName = 128

// RefusingRule is the name (its @id) of an authored forbid that matches req, the first that
// has one (auth.RuleExplainer). It is asked on the refusal path only, as RoleDenies is, and
// decides nothing.
func (e *scopedEngine) RefusingRule(ctx context.Context, req auth.Request) string {
	for _, policy := range e.refusingForbids(ctx, req) {
		if name := policyAnnotation(policy, "id"); name != "" && len(name) <= maxRefusingRuleName {
			return name
		}
	}
	return ""
}

// refusingForbids are the forbids of the live snapshot that match req, in Cedar's order; nil
// for anything it cannot establish.
func (e *scopedEngine) refusingForbids(ctx context.Context, req auth.Request) []*cedar.Policy {
	if e == nil || e.resolver == nil {
		return nil
	}
	state, loaded := e.tenantState(req.Tenant)
	if !loaded || !state.available || state.set == nil {
		return nil
	}
	em, resUID, pUID, _, _, err := e.resolver.resolve(ctx, req)
	if err != nil {
		return nil
	}
	creq := cedar.Request{Principal: pUID, Action: actionUID(req), Resource: resUID, Context: scopedContext(req, e.clock())}
	decision, diag := authorizeRestricted(state.set.policies, em, creq, restrictingGroups(req))
	if decision == cedar.Allow {
		return nil
	}
	var out []*cedar.Policy
	for _, id := range reasonPolicyIDs(diag.Reasons) {
		if policy := state.set.policies.Get(id); policy != nil && policy.Effect() == cedar.Forbid {
			out = append(out, policy)
		}
	}
	return out
}

var _ auth.RuleExplainer = (*scopedEngine)(nil)
var _ auth.RoleDenyExplainer = (*scopedEngine)(nil)

// ConfinementRefuses reports whether the principal's workspace confinement is what refuses
// req (auth.ConfinementExplainer), by the arms of scopedWithExplanation that forbid it
// before any authored rule is read. It is asked on the refusal path only, to word the
// refusal, and reports false for anything it cannot establish.
//
// A write to another department's object and a write whose target names nothing are the same
// answer here, so the sentence never tells one from the other. A read is named only when
// confinement refuses it whatever it targets (auth.ConfinementRemoves): which other reads it
// refuses would say that the object exists in another department.
func (e *scopedEngine) ConfinementRefuses(ctx context.Context, req auth.Request) bool {
	if e == nil || e.resolver == nil {
		return false
	}
	own, confined := req.Principal.ConfinedWorkspaceIn(req.Tenant)
	if !confined || req.Permission.Verb() == auth.VerbRead && !auth.ConfinementRemoves(req.Permission) {
		return false
	}
	target, known, err := e.resolver.targetWorkspace(ctx, req)
	if err != nil {
		return false
	}
	// Read whatever the target is, as the decision does, so the time does not tell either.
	named, err := e.confinedFolderGrantsNaming(ctx, req)
	return err == nil && (auth.IsOrganizationWideRead(req.Permission) ||
		!known && !auth.ConfinementKeepsOwn(req.Permission) || known && target != own && len(named) == 0)
}

var _ auth.ConfinementExplainer = (*scopedEngine)(nil)

// scopedPolicy is the scoped decision past the confinement check: the tenant's
// authored grants and forbids, evaluated on the request.
func (e *scopedEngine) scopedPolicy(ctx context.Context, req auth.Request, explanation *auth.DecisionExplanation) (auth.ScopedDecision, error) {
	state, loaded := e.tenantState(req.Tenant)
	if loaded && !state.available {
		return auth.ScopedDecision{}, errors.New("governance: scoped Cedar snapshot unavailable")
	}
	set := state.set
	if set == nil {
		return e.scopedWithoutGrants(ctx, req, state, explanation)
	}
	if e.resolver == nil {
		return auth.ScopedDecision{}, errors.New("governance: scope resolver unavailable")
	}
	em, resUID, pUID, marks, filters, err := e.resolver.resolve(ctx, req)
	if err != nil {
		return auth.ScopedDecision{}, err
	}
	// An inheritance filter on the target's lineage (inheritance_filter_walk.go): the
	// Authorizer drops the RBAC term, and a permit counts only when it is anchored at or
	// below the filtered node. A forbid below is decided on the full graph, untouched.
	filtered := len(marks) > 0
	now := e.clock()
	creq := cedar.Request{Principal: pUID, Action: actionUID(req), Resource: resUID, Context: scopedContext(req, now)}
	restricting := restrictingGroups(req)
	captureScopedCedar(ctx, state, em, creq, scopedGrantAboveFloor(req.Principal, req.Tenant, state.generation) && !e.grantExpiredState(state, loaded, now), marks, restricting)
	decision, diag := authorizeRestricted(set.policies, em, creq, restricting)
	e.logDiagErrors(diag)
	// F-06: a forbid rule that errored is a restriction Cedar dropped — fail
	// CLOSED (EffectForbid) rather than let a permit/grant stand. Selective: a permit
	// error would only have widened, so it stays dropped. This must precede the grant
	// case so a dropped restriction wins over a scoped grant.
	if hasErroredForbid(set.policies, diag) {
		e.logEffect(req, "forbid-error")
		return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "cedar: forbid rule evaluation error (fail-closed)"}, nil
	}
	// Every non-forbid answer carries the filter mark, so the Authorizer drops the inherited
	// terms even when nothing here granted.
	abstain := func(reason string) (auth.ScopedDecision, error) {
		if explanation != nil && filtered {
			explanation.RemovedBy = filters
		}
		return auth.ScopedDecision{Effect: auth.EffectAbstain, Reason: reason, InheritanceFiltered: filtered}, nil
	}
	switch {
	case decision == cedar.Allow:
		if !scopedGrantAboveFloor(req.Principal, req.Tenant, state.generation) {
			// The snapshot predates the tenant's last retirement of this account: a
			// grant it still names may be one the retirement removed. Abstain; RBAC
			// and the current membership decide.
			e.logEffect(req, "grant-below-retirement-floor")
			return abstain("cedar: scoped grant snapshot predates the account's re-admission")
		}
		if e.grantExpiredState(state, loaded, now) {
			// offline-policy staleness: offline, past policy_max_staleness, a positive grant expires
			// deny-closed. Return ABSTAIN (not a hard deny) so the request falls back to
			// RBAC and the deny-overlay — the expired GRANT stops authorizing, it does not
			// halt the node (that would be the rejected Q1-B mission-kill). The forbid/deny
			// cases below are unaffected: a stale restriction stays enforced.
			e.logEffect(req, "grant-expired")
			return abstain("cedar: scoped grant expired (policy staleness exceeded)")
		}
		grantIDs := reasonPolicyIDs(diag.Reasons)
		if filtered {
			grantIDs = grantPoliciesAtOrBelow(set.policies, em, creq, marks, restricting)
			if len(grantIDs) == 0 {
				// Every permit that matched is a right from above the filtered node.
				e.logEffect(req, "grant-above-inheritance-filter")
				return abstain("cedar: the matching grant is anchored above an inheritance filter")
			}
		}
		if explanation != nil {
			explanation.Because = decisionGrants(set.policies, grantIDs)
			for i := range explanation.Because {
				explanation.Because[i].Node = decisionNodeForResource(explanation.Because[i].Node, req.Resource)
				if explanation.Because[i].Subject.Ref == "" {
					explanation.Because[i].Subject = auth.DecisionSubject{Kind: string(req.Principal.Kind), Ref: req.Principal.CredID.String()}
				}
				if explanation.Because[i].Node == (auth.DecisionNode{}) {
					explanation.Because[i].Node = auth.DecisionNode{Kind: scopeTenant, Ref: string(req.Tenant)}
				}
			}
		}
		e.logEffect(req, "grant")
		return auth.ScopedDecision{Effect: auth.EffectGrant, Reason: "cedar: scoped grant", InheritanceFiltered: filtered}, nil
	case len(diag.Reasons) > 0:
		e.logEffect(req, "forbid")
		// A cleanly-evaluated authored scoped forbid: business policy (shadowable).
		// Confinement (above) and errored/fail-closed forbids stay ClassInvariant.
		if explanation != nil {
			explanation.RemovedBy = decisionForbids(set.policies, diag.Reasons)
			for i := range explanation.RemovedBy {
				explanation.RemovedBy[i].Node = decisionNodeForResource(explanation.RemovedBy[i].Node, req.Resource)
			}
		}
		return auth.ScopedDecision{Effect: auth.EffectForbid, Reason: "cedar: forbidden by policy", Class: auth.ClassPolicy}, nil
	default:
		return abstain("cedar: no grant matched")
	}
}

// scopedWithoutGrants is Scoped for a tenant whose Cedar union is empty. It abstains before
// any lineage read, as it always did, unless an inheritance filter names the request's
// class: a filter is a row of its own and bites without any grant policy, so then the
// lineage is read to see whether the target sits under it.
func (e *scopedEngine) scopedWithoutGrants(ctx context.Context, req auth.Request, state scopedTenantState, explanation *auth.DecisionExplanation) (auth.ScopedDecision, error) {
	if e.resolver == nil || e.resolver.data == nil {
		// The filters cannot be read, and an unreadable restriction must not read as none.
		return auth.ScopedDecision{}, errors.New("governance: scope resolver unavailable")
	}
	filtersExist, err := e.resolver.hasInheritanceFilter(ctx, req)
	if err != nil {
		return auth.ScopedDecision{}, err
	}
	if filtersExist {
		em, resUID, pUID, marks, filters, err := e.resolver.resolve(ctx, req)
		if err != nil {
			return auth.ScopedDecision{}, err
		}
		if len(marks) > 0 {
			creq := cedar.Request{Principal: pUID, Action: actionUID(req), Resource: resUID, Context: scopedContext(req, e.clock())}
			captureScopedCedar(ctx, state, em, creq, false, marks, nil)
			if explanation != nil {
				explanation.RemovedBy = filters
			}
			return auth.ScopedDecision{Effect: auth.EffectAbstain, Reason: "no scoped grants for tenant", InheritanceFiltered: true}, nil
		}
	}
	auth.CaptureAuthorizationInputs(ctx, true, "none-v1", struct{}{})
	return auth.ScopedDecision{Effect: auth.EffectAbstain, Reason: "no scoped grants for tenant"}, nil
}

// scopedGrantAboveFloor reports whether a positive grant from a snapshot at
// generation may authorize p in tenant: never when the tenant retired p's
// account at a later authorization epoch than the snapshot's.
func scopedGrantAboveFloor(p auth.Principal, tenant model.TenantID, generation store.AuthorizationFactRef) bool {
	floor, ok := p.RetirementFloor(tenant)
	return !ok || generation.Version >= floor
}

// Evaluate is the restrict-view of the SAME authored policy for the hooks PEP: a
// forbid-only deny-overlay over a BASIC resource entity (no scope resolution — a
// tool-call carries no entity to resolve). Scope-conditioned forbids that otherwise
// target the request fail closed; a grant/abstain imposes no restriction.
func (e *scopedEngine) Evaluate(_ context.Context, req auth.Request) (auth.Decision, error) {
	state, loaded := e.tenantState(req.Tenant)
	if loaded && !state.available {
		return auth.Decision{}, errors.New("governance: scoped Cedar snapshot unavailable")
	}
	set := state.set
	if set == nil {
		return auth.Decision{Allow: true, Reason: "no authored grant policy for tenant"}, nil
	}
	effect, diag, scopeFailClosed := evalGrantBasicDetailed(set, req, e.clock())
	e.logDiagErrors(diag)
	if scopeFailClosed {
		e.logEffect(req, "scope-forbid-fail-closed")
		return auth.Decision{Allow: false, Reason: "cedar: scope-conditioned forbid unresolvable in restrict-view (fail-closed)"}, nil
	}
	// F-06: evalGrantBasic already maps an errored forbid to EffectForbid, so
	// enforcement and the authoring dry-run fail closed on the SAME input.
	if effect == auth.EffectForbid {
		// Provenance: a forbid rule that ERRORED (fail-closed integrity) is
		// ClassInvariant; a cleanly-evaluated authored forbid is business policy. The
		// H-03 unresolvable-scope forbid already took the scopeFailClosed branch above.
		class := auth.ClassPolicy
		if hasErroredForbid(set.policies, diag) {
			class = auth.ClassInvariant
		}
		return auth.Decision{Allow: false, Reason: "cedar: forbidden by policy", Class: class}, nil
	}
	return auth.Decision{Allow: true, Reason: "cedar: no restriction"}, nil
}

// evalGrantBasic evaluates a grant set against req with a BASIC resource entity (no
// Scope resolution) and returns the three-valued effect plus the raw diagnostic.
// It is the store-free core shared by the restrict-view (hooks PEP) and the authoring
// dry-run, where no live scope tree is available — so a scope-tree condition (`resource
// in Workspace::…`) never consults the live hierarchy (which only Scoped resolves) and
// a targeted forbid is conservatively probed against the missing parent edge.
func evalGrantBasic(set *grantSet, req auth.Request, now time.Time) (auth.Effect, cedar.Diagnostic) {
	effect, diag, _ := evalGrantBasicDetailed(set, req, now)
	return effect, diag
}

// evalGrantBasicDetailed also reports whether EffectForbid came from the H-03
// conservative scope probe, so the hooks PEP can emit a distinct diagnostic.
func evalGrantBasicDetailed(set *grantSet, req auth.Request, now time.Time) (auth.Effect, cedar.Diagnostic, bool) {
	effect, diag, em, creq := evalGrantUnscoped(set, req, now)
	// Hierarchy `in` constraints in the head or conditions against
	// resource/principal can be a silent false in this parent-less BASIC graph.
	// Probe only forbids whose resolvable head parts target this request; if the
	// policy matches with the absent scope edge materialized, conservatively enforce
	// the restriction, whether it targets the principal itself or a group that binds it.
	restricting := restrictingGroups(req)
	probed := hasTargetedUnresolvableScopeForbid(set.policies, em, creq) ||
		len(restricting) > 0 && hasTargetedUnresolvableScopeForbid(set.policies, boundGraph(em, creq.Principal, restricting), creq)
	if probed && !hasErroredForbid(set.policies, diag) {
		return auth.EffectForbid, diag, true
	}
	return effect, diag, false
}

// evalGrantUnscoped decides req as Scoped decides a request whose target has no place in
// the scope tree, such as the administration of the policy itself: nothing is missing from
// its graph, so there is no edge to probe for. It also returns the graph and the question.
func evalGrantUnscoped(set *grantSet, req auth.Request, now time.Time) (auth.Effect, cedar.Diagnostic, cedar.EntityMap, cedar.Request) {
	em := cedar.EntityMap{}
	pUID := buildPrincipalEntity(req, em) // SAME principal graph as Scoped (role/user parents)
	resUID := resourceUID(req)
	em[resUID] = cedar.Entity{UID: resUID, Attributes: cedar.NewRecord(baseResourceAttrs(req))}
	creq := cedar.Request{Principal: pUID, Action: actionUID(req), Resource: resUID, Context: scopedContext(req, now)}
	decision, diag := authorizeRestricted(set.policies, em, creq, restrictingGroups(req))
	switch {
	// F-06: a forbid rule that ERRORED is a restriction Cedar silently dropped —
	// map it to EffectForbid so every caller (the hooks-PEP restrict-view Evaluate AND the
	// authoring dry-run) fails closed consistently. A permit that errors only widens, so
	// it stays dropped.
	case hasErroredForbid(set.policies, diag):
		return auth.EffectForbid, diag, em, creq
	case decision == cedar.Allow:
		return auth.EffectGrant, diag, em, creq
	case len(diag.Reasons) > 0:
		return auth.EffectForbid, diag, em, creq
	default:
		return auth.EffectAbstain, diag, em, creq
	}
}

// logEffect records a scoped grant or forbid on the audit trail (docs/SECURITY-HARDENING.md): a
// positive authorization beyond RBAC and an explicit restriction are both
// security-relevant. Non-sensitive fields only (never a secret/email).
//
// A grant is written at DEBUG: every request of a person who works through one is another
// line, and the writes it allows are in the authorization history. A restriction, and a
// grant that ended, stay at INFO.
func (e *scopedEngine) logEffect(req auth.Request, effect string) {
	if e.log == nil {
		return
	}
	level := slog.LevelInfo
	switch effect {
	case "grant", "workspace-confinement-folder-grant":
		level = slog.LevelDebug
	}
	e.log.Log(context.Background(), level, "cedar scoped "+effect,
		"tenant", redactPDPText(req.EvidenceRedactor, string(req.Tenant)),
		"principal_kind", redactPDPText(req.EvidenceRedactor, string(req.Principal.Kind)),
		"cred_id", redactPDPText(req.EvidenceRedactor, string(req.Principal.CredID)),
		"permission", redactPDPText(req.EvidenceRedactor, string(req.Permission)),
		"resource_kind", redactPDPText(req.EvidenceRedactor, req.Resource.Kind),
		"resource_id", redactPDPText(req.EvidenceRedactor, req.Resource.ID),
	)
}

// cedarScopedEvalErrorCode is the FIXED reason code carried by the single bounded
// warning logDiagErrors emits when Cedar reports evaluation errors on the SCOPED grant
// path (CD2). It is the stable, greppable operator signal — "this tenant's authored
// policy could not be evaluated on this request" — and it is content-free by
// construction: it never varies with the policy, the diagnostic or the request. It is
// deliberately distinct from cedar.go's cedarEvalErrorCode so an operator can tell the
// two engines apart without either code carrying policy-derived content.
const cedarScopedEvalErrorCode = "cedar_scoped_evaluation_error"

// logDiagErrors surfaces per-policy EVALUATION errors (a rule that touched an
// attribute Cedar could not resolve) — Cedar skips such a rule silently, which for a
// security control is dangerous to do without a signal (an author must guard attribute
// access with `has`). An errored FORBID additionally fails CLOSED at the call site
// (hasErroredForbid, F-06); an errored permit stays dropped (it could only have
// widened), so a single unpopulated attribute never denies the whole tenant.
//
// The signal is CONTAINED (CD2): at most ONE warning per call — one for a Scoped
// evaluation, one for a restrict-view Evaluate — carrying the unchanged fixed product
// message, the fixed reason code and the integer total of SDK evaluation errors.
// Nothing else: no PolicyID, no SDK message, no policy source, no mapped question
// value, and no hash of any of them.
//
// The SDK diagnostic is not safe to forward. cedar-go quotes the operator's own policy
// text and the offending entity, so an owner attribute this engine never populates
// yields a message of the form: Principal::"<cred-id>" does not have the attribute
// owner. That is an authored attribute name AND a request identifier in one string.
// Emitting it put both into whatever logger boot happened to inject, and injecting a
// logger is not a reviewed permission to disclose either.
//
// This is the DIAGNOSTIC channel, and it is deliberately narrower than the audit trail:
// logEffect above still records tenant/principal/permission/resource for a grant or a
// forbid, because an authorization DECISION is exactly what that trail exists to carry.
//
// The count is of SDK EVALUATION ERRORS. It is not a count of matched forbids and it
// says nothing about the effect the caller returns: an errored forbid is warned about
// and fails closed, an errored permit is warned about and stays dropped.
func (e *scopedEngine) logDiagErrors(diag cedar.Diagnostic) {
	if n := len(diag.Errors); n > 0 && e.log != nil {
		e.log.Warn("cedar scoped-grant evaluation error (guard attribute access with `has`)",
			"reason", cedarScopedEvalErrorCode, "errors", n)
	}
}

// hasErroredForbid reports whether any policy that ERRORED during Cedar evaluation is a
// forbid rule. Cedar silently drops an errored policy from the decision, so an errored
// forbid would otherwise fail OPEN (the restriction just disappears). A forbid we could
// not evaluate must be assumed to apply, so the caller fails CLOSED for that request. A
// permit that errors could only have widened, so dropping it stays safe and preserves
// availability — one broken attribute reference never denies the whole tenant, only the
// requests whose forbid genuinely could not be resolved (F-06).
func hasErroredForbid(policies *cedar.PolicySet, diag cedar.Diagnostic) bool {
	if policies == nil {
		return false
	}
	for _, de := range diag.Errors {
		if p := policies.Get(de.PolicyID); p != nil && p.Effect() == cedar.Forbid {
			return true
		}
	}
	return false
}
