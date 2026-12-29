// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk"
)

// Decision is the outcome of an authorization check. Reason is a non-sensitive
// explanation suitable for the audit trail and a generic 403 body; it never
// leaks which other tenant or resource exists.
type Decision struct {
	// Allow reports whether the action is permitted.
	Allow bool
	// Reason is a short, non-sensitive explanation.
	Reason string
	// Class is the provenance of a DENY: ClassPolicy (an authored business-policy
	// forbid) or ClassInvariant (a platform invariant — identity, tenancy, integrity,
	// fail-closed). The zero value is ClassInvariant, so any deny that omits it is
	// non-shadowable by design (constrained-observe shadows ONLY ClassPolicy).
	Class DecisionClass
	// undecided marks a deny that is the closed answer to an evaluation that failed, not
	// a decision an engine reached. Authorize's callers read Allow as before; the history
	// of denials asks CallerLeft about it (abandoned.go).
	undecided bool
}

// Undecided reports whether d is the closed answer to an evaluation that failed rather
// than a decision an engine reached. A caller that must not read such a deny as "not held"
// (a one-time adoption of what people reach, governance access_adoption.go) asks it.
func (d Decision) Undecided() bool { return d.undecided }

// ReasonRBACNotPermitted is the Reason of a deny whose only cause is that the principal's
// roles and grants do not include the permission: no forbid, filter, ceiling or invariant
// refused it. The approval asks' member door (core/api/member_routes.go) admits exactly this
// deny as a member and closes on any other.
const ReasonRBACNotPermitted = "rbac: not permitted"

// DecisionClass is the provenance of an authorization DENY, consumed by the
// constrained-observe mode to decide what a hook-PEP may shadow (allow-but-record).
// The zero value is ClassInvariant, so an unclassified — or unknown-valued — deny is
// never shadowable (fail-safe, matching the deny-closed doctrine). Callers that test
// shadowability MUST compare == ClassPolicy, never != ClassInvariant.
type DecisionClass int

const (
	// ClassInvariant (zero value) is a platform invariant: identity, tenancy/workspace
	// confinement, integrity/tamper, kill-switch, anti-replay, evidence, or any
	// fail-closed error. NEVER shadowable — it must enforce even in observe mode.
	ClassInvariant DecisionClass = iota
	// ClassPolicy is an authored business-policy forbid (an ABAC/Cedar/OPA/scoped deny
	// rule, or a local hook policy disposition). Shadowable in constrained-observe.
	ClassPolicy
)

// ResourceAttrs are the attributes of the resource an action targets, passed to
// the ABAC PolicyEvaluator and the scoped-grant engine. The built-in RBAC
// does not read them; an OPA-style evaluator uses them for attribute/context rules
// (sensitivity, ownership, time); the Cedar grant engine additionally resolves the
// Scope tree (workspace → agent-group → resource/folder) from ID/WorkspaceID.
type ResourceAttrs struct {
	// Kind is the entity kind (e.g. "core.agent"), or "" if not entity-scoped.
	Kind string
	// ID is the entity id, or "" for collection-level actions. When set, the Cedar
	// grant engine resolves the entity's TRUE scope (workspace, folder ancestors,
	// agent-group membership) from the store, so a caller can never forge it.
	ID string
	// WorkspaceID is the workspace the action targets. Zero ⇒ the tenant's default
	// workspace (back-compat resolution).
	//
	// Whether it is CONSULTED depends on the resource kind, not on whether an entity id
	// is present, and the difference matters because this field is a trust boundary:
	//   - For a kind that lives in the tree (agent, session, resource, agent_group)
	//     an entity-level action IGNORES it — the engine walks the stored row instead,
	//     which the caller cannot lie about.
	//   - For any OTHER kind, including every module entity, the engine has no tree to
	//     walk, so this field IS what a workspace-conditioned grant matches on
	//     (modules/governance/grants.go declaredScope).
	//
	// The consequence for a caller: on a non-tree kind, whatever is put here IS the
	// authorization scope. It must therefore be read from the STORE and never from the
	// request — which is what core/api chiRegistrar.entityResource does for the routes
	// that declare an api.EntityRef. Seeding it from a caller-supplied value on such a
	// route would let the caller name its own scope, and the comment this replaced said
	// the field was ignored there, which would have made that look safe.
	WorkspaceID model.ID
	// Sensitivity is an operator-assigned label when known.
	Sensitivity string
	// Extra carries additional non-sensitive attributes for the evaluator.
	Extra map[string]string
}

// Request is one authorization question: may this Principal perform Permission in
// Tenant against Resource?
type Request struct {
	Principal  Principal
	Permission Permission
	Tenant     model.TenantID
	Resource   ResourceAttrs
	// EvidenceRedactor removes this run's secrets from persisted/logged inputs.
	// It never changes the request evaluated by the PDP. Nil uses the writer's
	// pattern redaction. The caller supplies a function safe for this request.
	EvidenceRedactor func(string) string `json:"-"`
	// Purpose labels history only; it never changes the authorization question or outcome.
	// The zero value records a live authorization; projections declare current what-if.
	Purpose sdk.DecisionPurpose
	// Route carries the SEALED per-route metadata the engine declares where the route
	// is registered (V269 / COCKPIT-02 §5). The zero value is every route that has not
	// opted in, and for it the decision is bit-for-bit what it was before this field
	// existed. See routemetadata.go — in particular why RequireScopedGrant removes the
	// RBAC term rather than narrowing a permit.
	Route RouteMetadata
}

// ResourceFor builds the request-path ResourceAttrs for a permission, seeding the
// resource Kind from the permission's resource segment (IDN-09). A caller that knows
// the specific entity id/sensitivity sets those fields on the returned value. The
// built-in RBAC ignores ResourceAttrs; an external PDP (Cedar/OPA) reads them.
func ResourceFor(perm Permission) ResourceAttrs {
	return ResourceAttrs{Kind: perm.Resource()}
}

// WithinConfinement returns the request asked inside the workspace its principal is
// confined to, when the request names no workspace of its own. A confined principal acts
// only in that workspace, so "is it an admin" is a question about that workspace: asked
// with none, the scoped engine cannot tell the target is the principal's own and refuses a
// non-read verb. An unconfined principal, or a request that already names a workspace, is
// returned unchanged.
func (r Request) WithinConfinement() Request {
	if r.Resource.WorkspaceID.IsZero() {
		if workspace, confined := r.Principal.ConfinedWorkspaceIn(r.Tenant); confined {
			r.Resource.WorkspaceID = workspace
		}
	}
	return r
}

// PolicyEvaluator is the ABAC seam. Ordinary Authorize runs it AFTER RBAC; the
// disclosure check also runs it when the base denies, to equalize policy work.
// It may only further restrict a base grant — it can never widen one (the
// Authorizer intersects the two). An OPA-backed evaluator slots in here without any other change. The
// default (DenyNothing) returns Allow=true, meaning "the RBAC decision stands".
type PolicyEvaluator interface {
	// Evaluate returns whether the request is permitted by attribute/context
	// policy. An error means the policy could not be evaluated and the Authorizer
	// fails closed (denies).
	Evaluate(ctx context.Context, req Request) (Decision, error)
}

// DenyNothing is the default evaluator: it imposes no additional restriction, so
// the RBAC decision stands. It is the identity over RBAC, NOT an independent
// "allow everything".
type DenyNothing struct{}

// Evaluate always allows (no further restriction).
func (DenyNothing) Evaluate(ctx context.Context, _ Request) (Decision, error) {
	CaptureAuthorizationInputs(ctx, false, "none-v1", struct{}{})
	return Decision{Allow: true, Reason: "no policy restriction"}, nil
}

// Effect is a ScopedAuthorizer's three-valued contribution to a decision. It is
// what lets authorization stop being FLAT (tenant-wide RBAC ∩ deny-overlay) and
// become a SCOPED tree: the engine can now positively GRANT within a scope,
// not only restrict.
type Effect int

const (
	// EffectAbstain is "no opinion": no grant and no restriction matched, so the
	// decision defers to RBAC and the deny-overlay. It is the zero value, so a
	// ScopedAuthorizer that does nothing reduces the Authorizer to its historical
	// RBAC ∩ deny-overlay behavior — the back-compat invariant.
	EffectAbstain Effect = iota
	// EffectGrant is a positive scoped grant: it authorizes a request the flat RBAC
	// layer would deny (e.g. an admin scoped to one workspace). It is still ANDed
	// with the deny-overlay, so a forbid can narrow it.
	EffectGrant
	// EffectForbid is an explicit scoped restriction. It OVERRIDES everything — a
	// tenant-wide RBAC grant and a positive scoped grant alike — preserving the
	// forbid-overrides-permit and deny-by-default guarantees Cedar is built on.
	EffectForbid
)

// ScopedDecision is a ScopedAuthorizer's result: the three-valued Effect plus a
// non-sensitive reason for the audit trail.
type ScopedDecision struct {
	// Effect is the grant/forbid/abstain contribution.
	Effect Effect
	// Reason is a short, non-sensitive explanation.
	Reason string
	// Class is the provenance of a FORBID (Effect == EffectForbid): ClassPolicy for an
	// authored scoped forbid rule, ClassInvariant for workspace confinement or a
	// fail-closed error. Ignored for grant/abstain. Zero value ClassInvariant keeps a
	// forbid non-shadowable unless a producer explicitly marks it business policy.
	Class DecisionClass
	// InheritanceFiltered says an inheritance filter sits on a container of the target for
	// the target's class (governance.inheritance_filter): the rights that reach the target
	// from ABOVE that node do not apply. The producer has already reduced Effect to what is
	// anchored at or below the node, and the Authorizer removes the RBAC term and the owner's
	// implicit grant, the way RouteMetadata.RequireScopedGrant removes the RBAC term. Like
	// that flag it only REMOVES a path to allow; a forbid is never narrowed by it.
	InheritanceFiltered bool
	// OutsideConfinement says this forbid is the principal's workspace confinement and
	// nothing else: the target lies in a workspace other than the one its membership is
	// confined to, and no authored rule was evaluated for it. The Authorizer applies it
	// like any forbid. A caller that asks about the workspace an assignment was written for
	// (the source-scoping resolver) reads it as «that assignment does not reach this
	// principal», never as a forbid of what the assignment names. A fail-closed forbid
	// never carries it.
	OutsideConfinement bool
}

// ScopedAuthorizer is the positive-grant seam: a hierarchy-aware engine
// (Cedar) that resolves the scope tree and answers GRANT / FORBID / ABSTAIN
// for a request. Unlike PolicyEvaluator — which may only RESTRICT — it may also
// GRANT, so it is wired BESIDE the deny-overlay (not into it) and the Authorizer
// combines them: Allow = (RBAC ∨ Grant) ∧ ¬Forbid ∧ ¬deny-overlay. An error fails
// the Authorizer closed (denies).
type ScopedAuthorizer interface {
	// Scoped resolves the request's scope and returns its grant/forbid contribution.
	// An error means the scope/policy could not be evaluated (the Authorizer denies).
	Scoped(ctx context.Context, req Request) (ScopedDecision, error)
}

// Authorizer makes authorization decisions. The base authorization is the
// tenant-wide RBAC grant OR a positive SCOPED grant; the result is then
// narrowed by the deny-overlay (the native ABAC engine + any external PDP, which
// may only restrict). It denies by default and is safe for concurrent use.
type Authorizer struct {
	eval   PolicyEvaluator  // deny-overlay: may only further-restrict (nil ⇒ none)
	scoped ScopedAuthorizer // positive scoped grants; nil ⇒ flat RBAC only
	now    func() time.Time // the present, for consuming a witness's window (nil ⇒ time.Now)
}

// Option configures an Authorizer at construction.
type Option func(*Authorizer)

// WithScopedGrants wires the positive scoped-grant engine (Cedar). Without
// it an Authorizer is purely RBAC ∩ deny-overlay — its historical behavior — so
// every existing call site keeps compiling and deciding identically.
func WithScopedGrants(s ScopedAuthorizer) Option {
	return func(a *Authorizer) { a.scoped = s }
}

// WithClock replaces the clock the authorizer reads when it consumes a witness's freshness
// window. Without it the authorizer reads time.Now, so every existing call site keeps working.
//
// ⛔ IT EXISTS BECAUSE A WINDOW THAT NOBODY CONSUMES IS NOT A WINDOW. AuthorizeRoute used to
// return success looking only at the evidence's outcome, so a decision whose window had already
// closed - or never contained the present at all, since a contribution is only required to end
// after it starts - was minted as an authorization. Consuming the window needs a clock, and a
// clock that cannot be replaced cannot be tested: the witness for this is a decision whose
// window sits entirely in the past, which is unwriteable against time.Now.
func WithClock(now func() time.Time) Option {
	return func(a *Authorizer) { a.now = now }
}

// clock is the authorizer's present. A nil clock means time.Now, which is what every call site
// that predates the window check gets without changing a line.
func (az *Authorizer) clock() time.Time {
	if az == nil || az.now == nil {
		return time.Now()
	}
	return az.now()
}

// NewAuthorizer returns an Authorizer using eval as the deny-overlay (ABAC) layer.
// A nil eval means "no further restriction". Pass WithScopedGrants to add positive
// scoped grants; without it the Authorizer is RBAC ∩ deny-overlay as before.
func NewAuthorizer(eval PolicyEvaluator, opts ...Option) *Authorizer {
	az := &Authorizer{eval: eval}
	for _, o := range opts {
		o(az)
	}
	return az
}

// Authorize decides one Request. It denies by default. The order encodes the
// algebra Allow = (RBAC ∨ Grant) ∧ ¬Forbid ∧ ¬deny-overlay:
//
//  0. An excluded principal, or a scoped session outside its tenant, is denied.
//  1. The scoped engine runs FIRST: a FORBID short-circuits to deny (it overrides
//     RBAC and any grant — forbid-overrides-permit), a GRANT records a positive
//     authorization, ABSTAIN does nothing. A nil scoped engine abstains.
//  2. Base authorization: a non-member / RBAC miss / system permission held by a
//     non-superadmin is denied UNLESS a scoped grant authorized it. Neither ⇒ deny
//     (no overlay needed — there is nothing to narrow).
//  3. The deny-overlay (ABAC + external PDP) may then further-restrict the base
//     grant. A faulty/unavailable overlay or scoped engine fails CLOSED.
func (az *Authorizer) Authorize(ctx context.Context, req Request) (decision Decision) {
	ctx, capture := beginAuthorizationCapture(ctx, req)
	at := az.clock()
	defer func() {
		finishDecisionCapture(ctx, req, capture, at, decision)
	}()
	return az.authorize(ctx, req)
}

func (az *Authorizer) authorize(ctx context.Context, req Request) Decision {
	return az.authorizeWithExplanation(ctx, req, nil)
}

// authorizeWithExplanation optionally retains provenance from the same scoped
// evaluation. A nil explanation pointer is the historical Authorize path.
func (az *Authorizer) authorizeWithExplanation(ctx context.Context, req Request, explanation *DecisionExplanation) Decision {
	// An account removed from the tenant, or a session confined to another one,
	// holds nothing there: no role, no scoped grant, no group subject. This is a
	// platform invariant, refused before any grant is evaluated.
	if req.Principal.ExcludedFrom(req.Tenant) {
		return Decision{Allow: false, Reason: "tenant: the principal is excluded from this tenant", Class: ClassInvariant}
	}
	if scope := req.Principal.SessionScope(); !scope.IsZero() && scope != req.Tenant {
		return Decision{Allow: false, Reason: "tenant: the session is scoped to another tenant", Class: ClassInvariant}
	}
	restricted, restrictionAllows := req.Principal.restrictedPermission(req.Tenant, req.Permission)
	if restricted && !restrictionAllows {
		return Decision{Allow: false, Reason: "credential ceiling: not permitted"}
	}
	scopedGrant, filtered := false, false
	scopedExplanation := DecisionExplanation{}
	if az.scoped != nil {
		var (
			sd  ScopedDecision
			err error
		)
		if explanation != nil {
			sd, scopedExplanation, err = az.scopedExplanation(ctx, req)
		} else {
			sd, err = az.scopedSafe(ctx, req)
		}
		if err != nil {
			return Decision{Allow: false, Reason: "scoped: evaluation error", undecided: true} // fail closed
		}
		switch sd.Effect {
		case EffectForbid:
			// E1b: propagate the scoped forbid's provenance. sd.Class is
			// ClassPolicy for a cleanly-evaluated authored scoped forbid and
			// ClassInvariant for confinement / errored / fail-closed (grants.go). It
			// MUST be propagated, never hardcoded — hardcoding ClassPolicy here would
			// make workspace confinement shadowable in constrained-observe.
			if explanation != nil {
				*explanation = scopedExplanation
			}
			return Decision{Allow: false, Reason: "scoped: " + sd.Reason, Class: sd.Class}
		case EffectGrant:
			// A positive scoped grant must never widen a purpose-specific
			// credential. The exact ceiling is the base authorization for that
			// principal; scoped forbids above still narrow it normally.
			scopedGrant = !restricted
		}
		filtered = sd.InheritanceFiltered
	}
	// An inheritance filter removes what reaches the target from above: the RBAC term and
	// the owner's implicit grant. The scoped grant that survives is the one at or below the
	// filtered node (the engine already dropped the rest), and a forbid returned above.
	ownerGrant := ownerImplicitScopedGrant(req) && !restricted && !filtered
	granted := ownerGrant || scopedGrant
	ownerGrantUsed := ownerGrant && !req.Route.rbacPermitted(req, az.rbacAllows(req))
	baseAllowed := restrictionAllows
	if !restricted {
		// Route metadata may only REMOVE the RBAC term (routemetadata.go): a route can
		// say "breadth of role is not enough here", never "this role now suffices". The
		// scoped grant is untouched by it, so a principal authorized by policy keeps its
		// path — which is what makes a governed terminal delegable at all.
		baseAllowed = (!filtered && req.Route.rbacPermitted(req, az.rbacAllows(req))) || granted
	}
	if !baseAllowed {
		if filtered {
			// The cause belongs in the audit trail: the role may well have allowed it.
			if explanation != nil {
				*explanation = scopedExplanation
			}
			return Decision{Allow: false, Reason: "rbac: not permitted (inheritance filter: no right at or below the filtered node)"}
		}
		return Decision{Allow: false, Reason: ReasonRBACNotPermitted}
	}
	if az.eval == nil {
		if explanation != nil {
			*explanation = scopedExplanation
		}
		return Decision{Allow: true, Reason: baseReason(granted, ownerGrantUsed)}
	}
	dec, err := az.evalSafe(ctx, req)
	if err != nil {
		// Fail closed: a policy that cannot be evaluated denies.
		return Decision{Allow: false, Reason: "policy: evaluation error", undecided: true}
	}
	if !dec.Allow {
		// E1b: propagate the deny-overlay's provenance. dec.Class is ClassPolicy
		// for an authored ABAC/OPA/Cedar deny and ClassInvariant for a tamper/undefined/
		// fail-closed deny (the producers tag it; a chain member that errors surfaces as
		// evalSafe error above, which already denies invariant). Propagate, never assume.
		return Decision{Allow: false, Reason: "policy: " + dec.Reason, Class: dec.Class}
	}
	if explanation != nil {
		*explanation = scopedExplanation
	}
	return Decision{Allow: true, Reason: baseReason(granted, ownerGrantUsed)}
}

// AuthorizeDisclosure makes the same authorization decision as Authorize, but
// evaluates the deny-overlay once even when tenant, credential, scoped or RBAC
// checks deny. A caller deciding whether to disclose a denied action must use
// this for both present and absent references: neither absence nor a row-level
// forbid may skip a remote read-policy request. This changes evaluation work,
// never authority; the action still needs its own independent authorization.
func (az *Authorizer) AuthorizeDisclosure(ctx context.Context, req Request) (decision Decision) {
	ctx, capture := beginAuthorizationCapture(ctx, req)
	at := az.clock()
	if capture != nil {
		capture.snapshot.Disclosure = true
	}
	defer func() {
		finishDecisionCapture(ctx, req, capture, at, decision)
	}()
	return az.authorizeDisclosure(ctx, req)
}

func (az *Authorizer) authorizeDisclosure(ctx context.Context, req Request) Decision {
	// Copy the immutable configuration, retaining every base restriction while
	// separating policy evaluation from Authorize's ordinary short circuit.
	base := *az
	base.eval = nil
	decision := base.authorize(ctx, req)
	if az.eval == nil {
		return decision
	}
	policy, err := az.evalSafe(ctx, req)
	if !decision.Allow {
		return decision
	}
	if err != nil {
		return Decision{Allow: false, Reason: "policy: evaluation error", undecided: true}
	}
	if !policy.Allow {
		return Decision{Allow: false, Reason: "policy: " + policy.Reason, Class: policy.Class}
	}
	return decision
}

// baseReason labels an allow by which base authorization carried it (a positive
// scoped grant vs. a tenant-wide RBAC grant) for the audit trail.
func baseReason(granted, ownerGrantUsed bool) string {
	if ownerGrantUsed {
		return "permitted (owner implicit scoped grant)"
	}
	if granted {
		return "permitted (scoped grant)"
	}
	return "permitted"
}

// Allowed is the boolean convenience over Authorize. It seeds Resource.Kind from the
// permission so an external PDP can match on resource kind (IDN-09).
func (az *Authorizer) Allowed(ctx context.Context, p Principal, perm Permission, tenant model.TenantID) bool {
	return az.Authorize(ctx, Request{Principal: p, Permission: perm, Tenant: tenant, Resource: ResourceFor(perm)}).Allow
}

// StillAdmits asks req again for something that was admitted and goes on, with the rights req's principal
// has now: the role, the scoped grants and the workspace it is confined to. It leaves out the policies that
// only narrow a request, which an external service may answer. decided is false when the scoped grants
// could not be evaluated, which says nothing about the rights.
func (az *Authorizer) StillAdmits(ctx context.Context, req Request) (admits, decided bool) {
	base := *az
	base.eval = nil
	d := base.authorize(ctx, req)
	return d.Allow, !d.undecided
}

// ownerImplicitScopedGrant is the tenant owner's built-in scoped grant. It
// replaces the need to publish a positive grant, never the scoped engine's
// confinement/forbid checks or a credential's exact permission ceiling.
func ownerImplicitScopedGrant(req Request) bool {
	if !req.Route.RequireScopedGrant || req.Tenant.IsZero() || req.Tenant == model.SystemTenantID || req.Permission == PermSystemAdmin {
		return false
	}
	role, member := req.Principal.RoleIn(req.Tenant)
	return member && role == RoleOwner
}

// rbacAllows applies the built-in role-based check.
func (az *Authorizer) rbacAllows(req Request) bool {
	// An account-wide superadmin holds the system role. Explicit tenant entry
	// retains that attribution but carries only the selected tenant's owner role.
	if req.Principal.Superadmin && req.Principal.SessionScope().IsZero() {
		return true
	}
	// The system permission is held only by a superadmin.
	if req.Permission == PermSystemAdmin {
		return false
	}
	// A tenant action requires a membership in that tenant (deny by default).
	role, ok := req.Principal.RoleIn(req.Tenant)
	if !ok {
		return false
	}
	return RoleGrants(role, req.Permission)
}

// OverlayRefusal asks only the deny overlay (ABAC, OPA, an external PDP) about req and
// reports its refusal, if any; it grants nothing. Authorize stops at a role miss before
// the overlay runs, so the approval asks' member door (core/api/member_routes.go), which
// admits a role miss as a member, asks the overlay here so an overlay rule on that one
// permission still closes the door. A faulty overlay refuses (fail closed). Only a refusal
// is retained in the authorization history, with the overlay inputs that refused.
func (az *Authorizer) OverlayRefusal(ctx context.Context, req Request) (Decision, bool) {
	if az.eval == nil {
		return Decision{}, false
	}
	ctx, capture := beginAuthorizationCapture(ctx, req)
	at := az.clock()
	dec, err := az.evalSafe(ctx, req)
	if err != nil && CallerLeft(ctx) {
		// Still closed, and not a refusal to retain: the caller went away during it.
		DecisionNotMade(ctx)
		return Decision{Allow: false, Reason: "policy: evaluation error", undecided: true}, true
	}
	decided(ctx)
	switch {
	case err != nil:
		dec = Decision{Allow: false, Reason: "policy: evaluation error"}
	case !dec.Allow:
		dec = Decision{Allow: false, Reason: "policy: " + dec.Reason, Class: dec.Class}
	default:
		return Decision{}, false
	}
	finishAuthorizationCapture(ctx, req, capture, at, EvidenceDeny)
	return dec, true
}

// evalSafe runs the ABAC evaluator, converting a panic into an error so a faulty
// policy denies rather than crashing the request.
func (az *Authorizer) evalSafe(ctx context.Context, req Request) (dec Decision, err error) {
	requireAuthorizationInputs(ctx, false)
	defer func() {
		if err != nil {
			IncompleteAuthorizationInputs(ctx)
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("auth: policy evaluator panicked: %v", r)
		}
	}()
	return az.eval.Evaluate(ctx, req)
}

// scopedSafe runs the scoped-grant engine, converting a panic into an error so a
// faulty engine fails the request CLOSED (denies) rather than crashing it.
func (az *Authorizer) scopedSafe(ctx context.Context, req Request) (sd ScopedDecision, err error) {
	requireAuthorizationInputs(ctx, true)
	defer func() {
		if err != nil {
			IncompleteAuthorizationInputs(ctx)
		}
	}()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("auth: scoped authorizer panicked: %v", r)
		}
	}()
	return az.scoped.Scoped(ctx, req)
}

// PolicyRefusal asks both parts of the composed authorizer for restrictions without
// repeating role/scoped admission or accepting a positive grant. It is for facts known
// only after an action was admitted, such as a prepared session's final network policy.
// OverlayRefusal retains its existing overlay-only contract for other callers.
func (az *Authorizer) PolicyRefusal(ctx context.Context, req Request) (Decision, bool) {
	if az.scoped != nil {
		scoped := *az
		scoped.eval = scopedPolicyOverlay{az}
		if decision, refused := scoped.OverlayRefusal(ctx, req); refused {
			return decision, true
		}
	}
	return az.OverlayRefusal(ctx, req)
}

// Governance's authored scoped engine exposes its existing deny-only Evaluate view,
// which handles conditional forbids without requiring a second resource admission.
// Other scoped engines retain forbid/error semantics; their grants never authorize here.
type scopedPolicyOverlay struct{ authorizer *Authorizer }

func (p scopedPolicyOverlay) Evaluate(ctx context.Context, req Request) (Decision, error) {
	if evaluator, ok := p.authorizer.scoped.(PolicyEvaluator); ok {
		return evaluator.Evaluate(ctx, req)
	}
	decision, err := p.authorizer.scopedSafe(ctx, req)
	if err != nil {
		return Decision{}, err
	}
	return Decision{Allow: decision.Effect != EffectForbid, Reason: decision.Reason, Class: decision.Class}, nil
}
