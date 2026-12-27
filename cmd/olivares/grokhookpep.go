// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/grok/session"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/hookpep"
	"github.com/olivaresai/olivares/sdk"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// grokhookpep.go is the governed decider behind the Grok Build hook PEP. It shares with Codex's the
// evidence CORE (`hookpepevidence.go`) and not its code: the hash domains, the action
// root and the provider go in the profile, one per engine, because sharing them would make
// the decisions of the two engines indistinguishable in the record.

// grokProfile is the profile of the Grok Build engine.
var grokProfile = hookGovernanceProfile{
	Provider:        sdkmodel.EngineGrok,
	Surface:         grokHookPEPSurface,
	Capability:      grokHookCapability,
	ActionRoot:      "grok.hook",
	OperationDomain: grokOperationDomain,
	EffectDomain:    grokHookEffectDomain,
	DecisionDomain:  grokHookDecisionDomain,
}

// grokHookCapability is the governance action that opens a gated call, and the root of the PDP
// verb. Deliberately NOT Codex's nor Claude's.
const grokHookCapability = "grok.tool.use"

// Hash domains. Each with its own literal: an entry WITHOUT a value in a `const` block repeats
// the previous expression silently, and here that would give two domains the same value and destroy
// exactly the separation this block exists to provide.
const (
	grokHookDecisionDomain = "olivares.grok.hook.decision.v1"
	grokOperationDomain    = "olivares.grok.hook.operation.v1"
	grokHookEffectDomain   = "olivares.grok.hook.effect.v1"
	grokHookPEPSurface     = "grok-hook-pep"
)

// Record roles. A role says what an entry IS —the decision of this call, or the
// compensating record of one that had to be downgraded— and never what the verdict WAS.
const (
	grokRoleDecision     = "decision"
	grokRoleCompensation = "compensating-downgrade"
)

const grokReanchorTimeout = 5 * time.Second

type grokSessionResolver interface {
	ResolveSession(ctx context.Context, tenant model.TenantID, b sessions.SessionBinding) (string, error)
}

// grokHookDecider governs a Grok hook call.
type grokHookDecider struct {
	// tenant is the ONLY tenant this point governs. The header hint is CHECKED
	// against it, never used to choose it: letting an incoming header pick the
	// tenant would allow a hook to file its decisions wherever it liked.
	tenant model.TenantID
	authr  principalAuthenticator
	eval   auth.PolicyEvaluator // nil ⇒ no external overlay
	// suspended is the circuit breaker's answer about the agent the credential proves; nil
	// suspends nobody.
	suspended sessions.TurnSuspended
	sessions  grokSessionResolver
	store     store.Store
	clock     func() time.Time
	log       *slog.Logger
}

var _ session.Decider = (*grokHookDecider)(nil)

// Decide governs a Grok hook call.
//
// The order matters and is deliberate: identity is resolved BEFORE the verdict, so that a
// denied call still lands in its session's timeline —a session that is denied
// everything is exactly the one an operator most needs to see— and anchoring runs LAST, on
// the terminal verdict, so that the record picks up what was actually answered.
func (d *grokHookDecider) Decide(ctx context.Context, req session.Request, bearer string) (session.Decision, error) {
	now := d.clock()

	principal, actor, tier := d.principalOf(ctx, bearer)

	// Authorization on EVERY request, with a hint or without one. The way to skip
	// authorization cannot be to send NOTHING.
	if tier != hookpep.TierFirm {
		return grokDeny("no authenticated principal on a governed hook call (deny-closed)", ""), nil
	}
	// staticcheck QF1001 proposes De Morgan here. It is NOT applied, and the reason is security, not
	// taste: this guard is deny-closed and the current form —a POSITIVE disjunction under a single
	// negation— literally mirrors the policy («you must be superadmin OR a member»). The form
	// `!A && !B` is equivalent today and loses that shape: whoever adds a third condition tomorrow
	// has to remember to negate it too. Zero behavior change in exchange for a real risk
	// in the membership check.
	//nolint:staticcheck // QF1001: the positive disjunction mirrors the policy; see above
	if !(principal.Superadmin || principal.IsMember(d.tenant)) {
		return grokDeny("principal is not a member of this endpoint's tenant (deny-closed)", ""), nil
	}
	// A hint can only CONFIRM the tenant this point governs; never select it.
	hintTID, hintPresent, hintErr := parseBusinessTenant("grok hook request: identity tenant", req.Identity.Tenant)
	if hintErr != nil || (hintPresent && hintTID != d.tenant) {
		return grokDeny("tenant hint does not match this endpoint's tenant", ""), nil
	}

	sid, ierr := d.resolveSID(ctx, req, now)
	if ierr != nil {
		// An identity failure is no license to carry on: without a sid the call cannot be
		// attributed, recorded or audited afterwards, and an unattributable governed action is
		// exactly what this plane exists to prevent.
		d.logw("grok-hook: could not resolve session identity", "err", ierr)
		return grokDeny("session identity could not be resolved (deny-closed)", ""), nil
	}

	dec := session.Decision{
		Verdict:    session.VerdictAllow,
		SessionSID: sid,
		// Enforced says only «this was produced by the GOVERNED decider», which here is true by
		// definition. Whether it also PREVENTS anything is another question, and the connector answers it with
		// `CanVeto`: a deny on `post_tool_use` is governed and arrives after the
		// tool has run. Merging the two here would make the distinction unrecoverable.
		Enforced: true,
	}
	// The circuit breaker before the policy: an agent it suspended calls no tool, not even one the
	// policy allows. This refusal names no agent, so the breaker never counts its own.
	suspended := ""
	if d.suspended != nil {
		suspended = d.suspended(ctx, d.tenant, principal.AgentIdentity, principal.SessionIdentity)
	}
	if suspended != "" {
		dec.Verdict = session.VerdictDeny
		dec.Reason = suspended
	} else if forbidden, reason, class := d.pdpForbidsGrok(ctx, principal, req); forbidden {
		dec.Verdict = session.VerdictDeny
		dec.Reason = reason
		if class == auth.ClassPolicy {
			dec.AgentRef = principal.AgentIdentity
		}
	}

	return d.anchorGrokDecision(ctx, req, dec, actor), nil
}

// resolveSID converts the Grok session id into the canonical sid. The provider is the constant
// «grok» — NEVER taken from the payload, because a provider the caller chooses is a provider
// the caller can impersonate, and the whole no-collision guarantee rests on the provider
// being part of the alias key.
func (d *grokHookDecider) resolveSID(ctx context.Context, req session.Request, now time.Time) (string, error) {
	if d.sessions == nil {
		return "", errors.New("grok-hook: no session identity plane is wired")
	}
	if strings.TrimSpace(req.ExternalSessionID) == "" {
		return "", sessions.ErrNoExternalID
	}
	return d.sessions.ResolveSession(ctx, d.tenant, sessions.SessionBinding{
		Provider:   grokProfile.Provider,
		ExternalID: req.ExternalSessionID,
		Origin:     sessions.OriginObserved,
		At:         now,
	})
}

func (d *grokHookDecider) principalOf(ctx context.Context, bearer string) (auth.Principal, actorRef, string) {
	if d.authr == nil || strings.TrimSpace(bearer) == "" {
		return auth.Principal{}, actorRef{}, hookpep.TierUnknown
	}
	p, err := d.authr.Authenticate(ctx, bearer)
	if err != nil || p.IsPurposeRestricted() || auth.RequireOwnPassword(p) != nil {
		return auth.Principal{}, actorRef{}, hookpep.TierUnknown
	}
	actor, kind := codexActorOf(p)
	return p, actorRef{name: actor, kind: kind}, hookpep.TierFirm
}

// pdpForbidsGrok queries the SAME composed PDP that the rest of the plane uses, under Grok's
// capability. The evaluator is restrict-only: it can never widen.
//
// ⛔ THE VERB IS NOT GUESSED. Codex maps the access mode to `read`/`write`; Grok **does not declare the
//
//	mode**, so here the verb is always `use`. Deriving it from the tool name
//	would turn a guess into the subject of a policy decision, which is worse than a
//	broad verb: a policy written against `grok.tool.use:read` would believe it was gating
//	reads and would be gating what our guesser classified as such.
func (d *grokHookDecider) pdpForbidsGrok(ctx context.Context, p auth.Principal, req session.Request) (bool, string, auth.DecisionClass) {
	if d.eval == nil {
		return false, "", auth.ClassInvariant
	}
	r := auth.Request{
		Principal:  p,
		Permission: auth.Permission(grokProfile.Capability + ":use"),
		Tenant:     d.tenant,
		Resource: auth.ResourceAttrs{
			Kind: "grok.tool",
			ID:   req.ResourceRef,
			Extra: map[string]string{
				"tool":            req.Tool,
				"engine":          grokProfile.Provider,
				"event":           req.Event,
				"permission_mode": req.PermissionMode,
			},
		},
	}
	dec, err := d.eval.Evaluate(ctx, r)
	if err != nil {
		return true, "policy evaluation error (deny-closed)", auth.ClassInvariant
	}
	if !dec.Allow {
		reason := dec.Reason
		if reason == "" {
			reason = "denied by policy"
		}
		return true, reason, dec.Class
	}
	return false, "", auth.ClassInvariant
}

// anchorGrokDecision records the terminal verdict and applies the rule that the precedent established
// and this one keeps: an ALLOW that could not be anchored is DOWNGRADED TO DENY, whereas a DENY that could not
// be anchored STANDS and shouts.
func (d *grokHookDecider) anchorGrokDecision(ctx context.Context, req session.Request, dec session.Decision, actor actorRef) session.Decision {
	receipt := d.anchorOnce(ctx, req, dec, actor, grokRoleDecision)
	binding := d.bindingFor(req, dec, actor, grokRoleDecision)
	if !receipt.MustRefuse(binding) {
		return dec
	}
	if dec.Verdict != session.VerdictAllow {
		// A deny without a receipt is still a deny. Losing the evidence is serious and is recorded
		// as a gap, but weakening the verdict because the record faltered would be exactly backwards.
		d.logw("grok-hook: DENY could not be anchored; the verdict stands and the evidence is missing",
			"event", req.Event, "tool", req.Tool, "session", dec.SessionSID)
		return dec
	}
	d.logw("grok-hook: ALLOW could not be anchored; downgrading to deny",
		"event", req.Event, "tool", req.Tool, "session", dec.SessionSID)
	downgraded := session.Decision{
		Verdict:    session.VerdictDeny,
		Reason:     "evidence unavailable (deny-closed)",
		SessionSID: dec.SessionSID,
		Enforced:   dec.Enforced,
	}
	// Compensating re-anchoring on a context that survives a canceled request: the
	// refusal itself is a governed act and has to leave a trace. The verdict is returned whether
	// it lands or not.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grokReanchorTimeout)
	defer cancel()
	_ = d.anchorOnce(rctx, req, downgraded, actor, grokRoleCompensation)
	return downgraded
}

// bindingFor translates the Grok call into the neutral fact of the shared core.
//
// ⛔ `CallID` is EMPTY and that is not an oversight: Grok's payload carries no per-call identifier
//
//	—I checked it in the source's envelope—, so the discriminator is ALWAYS the digest of the
//	payload. That it is the same value in both fields does not authorize merging them: in Codex they are
//	different, and the core belongs to both.
func (d *grokHookDecider) bindingFor(req session.Request, dec session.Decision, actor actorRef, role string) sdk.EvidenceBinding {
	return engineEvidenceBinding(grokProfile, d.tenant, engineFact{
		Event:             req.Event,
		Tool:              req.Tool,
		Discriminator:     req.PayloadDigest,
		CallID:            "",
		ExternalSessionID: req.ExternalSessionID,
		ResourceKind:      "grok.tool",
		ResourceRef:       req.ResourceRef,
		PermissionMode:    req.PermissionMode,
		PayloadDigest:     req.PayloadDigest,
		Verdict:           grokVerdictName(dec.Verdict),
		Reason:            dec.Reason,
	}, actor, role)
}

// anchorOnce makes the one-time claim and returns a receipt that the caller classifies.
func (d *grokHookDecider) anchorOnce(ctx context.Context, req session.Request, dec session.Decision, actor actorRef, role string) sdk.EvidenceReceipt {
	binding := d.bindingFor(req, dec, actor, role)
	if d.store == nil {
		return sdk.ClassifyAnchor(binding, "", false, sdk.EvidenceFaultLedgerUnwired)
	}
	if actor.name == "" {
		// An unattributed governed act still gets an entry: the surface itself is the
		// record's actor, which is more honest than an empty column.
		actor = actorRef{name: "grok-hook", kind: "system"}
	}
	var (
		evidenceRef string
		dropped     bool
	)
	txErr := d.store.Mutate(ctx, d.tenant, func(sc store.Scope) error {
		res, err := sc.EvidenceOperations().Claim(ctx, store.EvidenceClaim{
			OperationID:  string(binding.OperationID),
			EffectDigest: string(binding.EffectDigest),
			Surface:      grokProfile.Surface,
			Action:       engineLedgerAction(grokProfile, grokVerdictName(dec.Verdict), "deny"),
			Actor:        actor.name,
			ActorKind:    actor.kind,
		})
		if err != nil {
			return err
		}
		if res.Dropped {
			// The loss accounting is left prepared and nothing more. nil is returned
			// so that it COMMITS, and it is rejected afterwards: returning a sentinel from inside
			// the transaction is the historic failure this rule abolished.
			dropped = true
			return nil
		}
		evidenceRef = res.Op.ClaimEvidenceRef
		return nil
	})
	return sdk.ClassifyAnchor(binding, evidenceRef, dropped, engineClassifyStoreFault(txErr))
}

// grokVerdictName translates Grok's verdict —which is an integer, not a string like Codex's
// one— into the name that travels to the record. A value it does not recognize comes out «deny»: not knowing what
// was decided cannot be written as a permit.
func grokVerdictName(v session.Verdict) string {
	if v == session.VerdictAllow {
		return "allow"
	}
	return "deny"
}

func grokDeny(reason, sid string) session.Decision {
	return session.Decision{Verdict: session.VerdictDeny, Reason: reason, SessionSID: sid}
}

func (d *grokHookDecider) logw(msg string, args ...any) {
	if d.log != nil {
		d.log.Warn(msg, args...)
	}
}
