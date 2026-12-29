// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"log/slog"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/cmd/olivares/internal/pepkit"
	"github.com/olivaresai/olivares/connectors/redact"
	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	ctxpolicy "github.com/olivaresai/olivares/modules/schema/knowledge"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/hookpep"
)

// sessiongov.go is the composition-root wiring that turns an OPERATED Claude
// Code session (the module II runtime) into a GOVERNED one: every launch passes
// the existing controls and every tool-call the session makes is policy-checked in
// line. It is the differentiator — Olivares does not merely run `claude`, it governs
// what `claude` executes (something a loose `claude` has no way to do).
//
// It bridges module II's deny-closed seams (sessions.LaunchGate / StopGate / Recorder)
// to the controls already in the engine — none of which module II may import:
//
//   - StopGate  → the estate kill-switch (sessionStopGate, the sibling of the
//     orch/voice/deploy adapters in killswitchgate.go). Checked FIRST in the module's
//     preflight (stop > break-glass) and again, continuously, by the module's active
//     termination sweep so a stop also PARA running sessions, not only IMPEDE new ones.
//   - LaunchGate → the circuit breaker (a suspended agent or session does not start) +
//     the budget admission (deny 402/429 at the cap) + the
//     CRITICAL-launch HITL (privileged launches need two-person approval) + the
//     PEP env provisioning (so the launched session's managed PreToolUse hook reaches
//     the governed PEP) + the per-run I/O-recording decision.
//   - Recorder  → governed I/O evidence: each bridged frame is folded into a
//     hash chain anchored to the SAME signed audit ledger the recordings use (PayloadHash;
//     minimal-data — commitments, never raw I/O; WalkCanonical + Verify proves it).
//
// MINIMAL DATA (docs/SECURITY-HARDENING.md): only references cross these seams; no tool arguments,
// payloads, prompts or I/O bytes. The per-session PEP bearer is held for the launch and
// never persisted; recorded I/O is a one-way digest, never the bytes.

// ---------------------------------------------------------------------------
// Constants.
// ---------------------------------------------------------------------------

const (
	// sessionLaunchAction is the governed action a privileged launch opens an approval
	// for — pre-classified CRITICAL in governance/risktier.go so the two-person
	// floor + AAL3 step-up apply. launchApproval says which launches open one.
	sessionLaunchAction      = approvalcore.SessionLaunchAction
	sessionLaunchSubjectKind = "sessions.run"

	// The managed PEP-hook env the launched `claude` carries so its PreToolUse hook
	// (`olivares claude-hook`) reaches the governed PEP (cmd_claudehook.go reads these).
	envHookPEPURL    = "OLIVARES_HOOK_PEP_URL"
	envHookPEPToken  = "OLIVARES_HOOK_PEP_TOKEN"
	envHookPEPTenant = "OLIVARES_HOOK_PEP_TENANT"
	envHookPEPAgent  = "OLIVARES_HOOK_PEP_AGENT"

	// Advisory managed-settings for the launched session's context/compaction policy.
	// These carry only the effective cap/strategy, never prompt or payload data.
	envContextMaxTokens = "OLIVARES_CONTEXT_MAX_TOKENS"
	envContextStrategy  = "OLIVARES_CONTEXT_STRATEGY"

	// sessionIOAnchorEvery is how many bridged frames fold into the chain before a
	// batch is anchored to the ledger (bounded ledger writes; the tail is flushed at
	// Finalize). Mirrors recording.anchorEvery's "tamper-evident before its seal".
	sessionIOAnchorEvery = 64
	// sessionIOAction is the audit verb each I/O evidence anchor carries.
	sessionIOAction = "sessions.io.recorded"
)

// The deployment fact "does session inference go through the Olivares inference
// proxy" (ARCH B4b). Routed, the proxy enforces model access, budget and DLP
// in-band; not routed, the tool talks to its provider directly and those apply at
// launch and through tool-call hooks only. It is stated once at boot and by doctor
// under this name, never per launch, and it never blocks one.
const (
	inferenceRoutingFact = "session_inference_routing"
	inferenceRouted      = "routed"
	inferenceNotRouted   = "not_routed"
)

// inferenceRoutingPosture reads the fact from the setting the session runtime
// itself uses to route inference (OLIVARES_SESSION_RUNTIME_BASE_URL).
func inferenceRoutingPosture(getenv func(string) string) string {
	if strings.TrimSpace(getenv(envSessionBaseURL)) != "" {
		return inferenceRouted
	}
	return inferenceNotRouted
}

// logInferenceRoutingPosture states the fact once, at boot. INFO, not WARN: an
// un-routed deployment is a supported configuration, not a fault.
func logInferenceRoutingPosture(log *slog.Logger, posture string) {
	if log == nil {
		return
	}
	if posture == inferenceRouted {
		log.Info("session inference goes through the Olivares inference proxy", inferenceRoutingFact, posture)
		return
	}
	log.Info("session inference does not go through the Olivares inference proxy: model access, budget and DLP apply at launch and through tool-call hooks, not in-band",
		inferenceRoutingFact, posture)
}

// sessionIOTargetKind is the audit target kind for an I/O evidence anchor.
const sessionIOTargetKind model.Kind = "sessions.run"

// sessionIOFrameDomain domain-separates the I/O frame chain hash (length-prefixed)
// so a frame hash can never collide with another hashed structure.
var sessionIOFrameDomain = []byte("olivares.sessions.io.frame.v1")

// Operator provisioning for OPERATE session governance (out of the store, env-driven,
// mirroring sessionruntime.go's OLIVARES_SESSION_RUNTIME_* keys).
const (
	// envSessionPEPURL is the governed PEP endpoint the operated session's managed
	// PreToolUse hook calls (the loopback the hooks-PEP server binds). UNSET ⇒ the
	// PEP provisioner is not wired ⇒ the managed hook is deny-closed and every tool-call
	// the session makes is denied: launch, deny per tool.
	envSessionPEPURL = "OLIVARES_SESSION_PEP_URL"
	// envSessionPEPTokenFile is a rotated per-session PEP bearer the operator's identity
	// broker writes (the engine authenticator resolves it to the session's principal).
	// UNSET ⇒ no bearer is injected (the hook authenticates with the agent hint only;
	// a require_firm_identity tenant then denies — deny-closed).
	envSessionPEPTokenFile = "OLIVARES_SESSION_PEP_TOKEN_FILE"
	// envSessionKillSwitchSweep is the active-termination sweep cadence (a Go duration;
	// "" ⇒ defaultStopSweepInterval; "0" ⇒ disabled — block-on-launch only).
	envSessionKillSwitchSweep = "OLIVARES_SESSION_KILLSWITCH_SWEEP"
	// envSessionBudgetAvailability controls whether an unreadable budget control
	// fails open or closed at the session launch gate.
	envSessionBudgetAvailability = "OLIVARES_SESSION_BUDGET_AVAILABILITY"
	// envSessionContextAvailability controls whether an unreadable context-policy
	// control fails open or closed at the session launch gate.
	envSessionContextAvailability = "OLIVARES_SESSION_CONTEXT_AVAILABILITY"
)

// availabilityPosture is how the launch gate treats a dependency it cannot READ (budget
// ledger, context policy). It is NOT about a definitive deny (a cap/forbid always denies);
// it is the fail-open vs fail-closed choice when the control is UNREADABLE.
type availabilityPosture int

// The zero value is fail-closed, so a gate built without a posture denies.
const (
	availabilityFailClosed availabilityPosture = iota // read error ⇒ deny (evidence over availability)
	availabilityFailOpen                              // read error ⇒ allow (availability over evidence)
)

func (p availabilityPosture) String() string {
	if p == availabilityFailClosed {
		return "fail-closed"
	}
	return "fail-open"
}

// resolveAvailabilityPosture picks the posture: an explicit env value wins; unset is
// fail-closed in every build, because a check that cannot decide does not let the action
// run (until 26.10.1 the Community build defaulted to fail-open, and an explicit
// fail-open keeps that behavior). An invalid value is fail-closed + LOUD (a typo must never
// silently weaken the gate — the same stance as the audit-spool mode loader).
//
// This is the posture of the session LAUNCH GATE over a control it cannot READ. It is not,
// and must never become, the posture FinOps admission answers with when it cannot reserve:
// that one is engineReserveUnreachable (budgetgate.go), deny for every in-process caller,
// because a hold the engine could not write is not headroom it may hand out.
func resolveAvailabilityPosture(raw string, log *slog.Logger) availabilityPosture {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fail-open":
		return availabilityFailOpen
	case "fail-closed", "":
		return availabilityFailClosed
	default:
		if log != nil {
			log.Error("session launch-gate: invalid availability posture; using fail-closed", "value", raw)
		}
		return availabilityFailClosed
	}
}

// defaultStopSweepInterval is the default active kill-switch sweep cadence: how soon a
// running session is reclaimed after an emergency stop (its tool-calls are denied by the
// inline PEP immediately; the process is terminated within this window).
const defaultStopSweepInterval = 15 * time.Second

// ---------------------------------------------------------------------------
// StopGate — the kill-switch over operated sessions.
// ---------------------------------------------------------------------------

// sessionStopGate adapts the kill-switch state to module II's launch/sweep StopGate.
// FAIL CLOSED: the module treats a returned error as stopped (an unreadable stop
// state never means "go"). It records the kill-switch launch denial to the
// tamper-evident ledger (throttled) — a denied launch creates no run row, so this is
// its only audit leg, matching the hooks-PEP / MCP-gateway deny evidence.
type sessionStopGate struct {
	guard killSwitchGuard
	rec   *stopDenyRecorder
}

var _ sessions.StopGate = sessionStopGate{}

// sessionStopSubject is a session's stop dimensions in the kill switch's terms.
func sessionStopSubject(dims sessions.StopDims) governance.StopSubject {
	return governance.StopSubject{AgentRef: dims.AgentRef, PersonRef: dims.OwnerRef, GroupRefs: dims.GroupRefs,
		ProviderRefs: dims.ProviderRefs, NodeRef: dims.NodeRef}
}

func (g sessionStopGate) Check(ctx context.Context, tenant model.TenantID, dims sessions.StopDims) (sessions.StopDecision, error) {
	// The kill switches are the organization's, read with the engine's authority as an
	// admission reads: a launch of a person confined to a department carries a Scope that
	// cannot see them, and refusing every such launch was the gate failing on its read, not
	// a stop.
	st, err := g.guard.KillSwitchState(api.DetachRequestContext(ctx), tenant)
	if err != nil {
		return sessions.StopDecision{}, err // module fails CLOSED on error
	}
	if id, scope, stopped := st.StoppedSubject(sessionStopSubject(dims)); stopped {
		subject := firstNonEmptyStr(strings.TrimSpace(dims.RunRef), firstNonEmptyStr(strings.TrimSpace(dims.AgentRef), strings.TrimSpace(dims.OwnerRef)))
		g.rec.record(ctx, tenant, id, "sessions-launch", subject, strings.TrimSpace(dims.AgentRef))
		return sessions.StopDecision{Stopped: true, StopRef: id.String(), Scope: scope}, nil
	}
	return sessions.StopDecision{}, nil
}

// ---------------------------------------------------------------------------
// LaunchGate — budget + CRITICAL HITL + PEP provisioning + record decision.
// ---------------------------------------------------------------------------

type sessionContextPolicyResolver interface {
	pepkit.ContextPolicyResolver
	HasContextPolicies(context.Context, model.TenantID) (bool, error)
}

// sessionLaunchGate composes the launch-time governance for an operated session.
// Order: circuit breaker → budget → CRITICAL determination → CRITICAL HITL (deny-closed) →
// PEP env provisioning → context policy → record decision. A CRITICAL launch that starts or
// waits for approval is flagged for recording, and wireSessionGovernance wires the
// recorder with this gate. Budget and
// context-policy read errors follow their explicit availability posture; definitive
// cap/forbid decisions always deny. The kill-switch is the SEPARATE StopGate, checked
// by the module BEFORE this gate (stop > break-glass), so a stopped estate denies
// before any approval is opened.
type sessionLaunchGate struct {
	fin            budgetChecker                // budget admission (nil ⇒ no budget gate)
	bridge         effectBridge                 // HITL (nil ⇒ a CRITICAL launch is denied)
	pep            *sessionPEPProvisioner       // default engine session credential environment
	contextPolicy  sessionContextPolicyResolver // context/compaction launch policy (nil ⇒ no context policy)
	stopDeny       *stopDenyRecorder            // shared stop-denial audit recorder
	suspended      sessions.TurnSuspended       // the circuit breaker's question (nil ⇒ it suspends nobody)
	budgetPosture  availabilityPosture          // read-error posture for the budget control
	contextPosture availabilityPosture          // read-error posture for the context-policy control
	// active says whether the module behind a control runs now (nil ⇒ every module runs),
	// so a module turned on or off after boot governs the next launch.
	active func(module string) bool
	// groupsOf answers the groups a session's person is in now, which the budgets of a turn
	// scope on, and whether their account is still active in the tenant: when it is not, the
	// session takes no turn (nil ⇒ their own limit and the organization's only).
	groupsOf func(ctx context.Context, tenant model.TenantID, user model.ID) (groups []string, active bool, err error)
	// personOf names who launched or last resumed a running session, whom its spend is
	// recorded for, so its turns are asked for them; not ok ⇒ the person its run row names
	// (nil ⇒ always).
	personOf func(tenant model.TenantID, runRef string) (person auth.PersonRef, ok bool)
	// departmentOf names the department that the spend of a session in no registered folder
	// counts for, as the ledger records it; "" for none (nil ⇒ none).
	departmentOf func(ctx context.Context, tenant model.TenantID, sid string) (string, error)
	clock        func() time.Time
	log          *slog.Logger
}

// runs reports whether module runs on this node now.
func (g *sessionLaunchGate) runs(module string) bool { return g.active == nil || g.active(module) }

var _ sessions.LaunchGate = (*sessionLaunchGate)(nil)

// launchAdmissionFailed is the class the launch record gives an admission error that is
// not a store fault: admission could not answer the request, and the ledger is not the
// reason.
const launchAdmissionFailed = "admission failed"

// recordBudgetFailure is the ONE record a launch leaves when the budget control did not
// answer: the ledger was unreachable (reason ReasonStoreUnreachable), or admission itself
// failed (reason launchAdmissionFailed). Both postures write it, at ERROR, because the
// interesting half is the quiet one: a fail-open launch starts a session with no cap
// enforcing anything, and nothing else in the engine says so.
//
// outcome is what the gate DID (launched / turn sent / refused); without it the two postures are
// indistinguishable in a log search, which is exactly the question an operator arrives
// with. cause is nil when admission answered with a refusal rather than an error: there is
// no error to report, and an empty err field would suggest one was lost.
func (g *sessionLaunchGate) recordBudgetFailure(outcome, reason string, cause error) {
	if g.log == nil {
		return
	}
	args := []any{"posture", g.budgetPosture.String(), "outcome", outcome, "reason", reason}
	if cause != nil {
		args = append(args, "err", cause)
	}
	g.log.Error("session launch-gate: budget check failed", args...)
}

// admissionUnreachable reports whether admission's answer is the ledger being unreachable:
// the deny-closed refusal it answers with, or an error that is a store fault. It is the
// one outcome the availability posture decides.
func admissionUnreachable(res coreadmission.Reservation, err error) bool {
	if err != nil {
		return errors.Is(err, store.ErrStoreUnavailable)
	}
	return !res.Allowed && res.Reason == coreadmission.ReasonStoreUnreachable
}

// budgetUnavailable answers a launch whose ledger admission could not reach, by the
// configured posture: fail-closed refuses it, fail-open launches it. Either way the launch
// is recorded. ok is false when the launch is refused.
// admissionTargetProber is an OPTIONAL budgetChecker capability (the same shape
// as RecordedHeadReader on AuditLog): whether the tenant has any admission
// target at all. finops.Module implements it; a checker without it — every test
// fake today — keeps the pre-B2 behavior of reserving on every launch.
type admissionTargetProber interface {
	HasAdmissionTargets(context.Context, model.TenantID) (bool, error)
}

// budgetAdmissionEngaged reports whether the launch must run the budget reserve:
// always when the checker cannot answer the question or answers it with an error
// (Reserve owns the unreachable postures), and exactly its answer when it can.
func (g *sessionLaunchGate) budgetAdmissionEngaged(ctx context.Context, tenant model.TenantID) bool {
	prober, ok := g.fin.(admissionTargetProber)
	if !ok {
		return true
	}
	has, err := prober.HasAdmissionTargets(ctx, tenant)
	if err != nil {
		return true
	}
	return has
}

func (g *sessionLaunchGate) budgetUnavailable(admitted string, cause error) (sessions.LaunchDecision, bool) {
	if g.budgetPosture == availabilityFailClosed {
		g.recordBudgetFailure("refused", coreadmission.ReasonStoreUnreachable, cause)
		return sessions.LaunchDecision{
			Allowed:      false,
			Reason:       "session budget control unavailable (deny-closed)",
			DeniedStatus: http.StatusServiceUnavailable,
		}, false
	}
	g.recordBudgetFailure(admitted, coreadmission.ReasonStoreUnreachable, cause)
	return sessions.LaunchDecision{}, true
}

// spendOf is intent as its budgets are asked: a session in no registered folder names its
// department, whose budgets its spend counts for. An approval keeps the intent as it was asked.
func (g *sessionLaunchGate) spendOf(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchIntent, error) {
	if intent.WorkspaceRef != "" || g.departmentOf == nil {
		return intent, nil
	}
	var err error
	intent.WorkspaceRef, err = g.departmentOf(ctx, tenant, intent.ClaimSID)
	return intent, err
}

// admitBudget asks budget admission for intent. ok is false when it refuses, with the
// refusal; admitted is what the record of an unreachable ledger says a fail-open posture did.
func (g *sessionLaunchGate) admitBudget(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent, admitted string) (sessions.LaunchDecision, bool) {
	intent, err := g.spendOf(ctx, tenant, intent)
	if err != nil {
		return g.budgetUnavailable(admitted, err)
	}
	chk, err := g.fin.Reserve(ctx, tenant, launchAdmission(intent))
	switch {
	case admissionUnreachable(chk, err):
		// Admission could not reach the ledger. It answers that with a refusal and a
		// nil error, so the record is written here; the outcome field tells the two
		// postures apart.
		return g.budgetUnavailable(admitted, err)
	case err != nil:
		// Admission could not answer the request at all. That is not a ledger it
		// could not reach, so the posture does not apply: it is refused.
		g.recordBudgetFailure("refused", launchAdmissionFailed, err)
		return sessions.LaunchDecision{
			Allowed:      false,
			Reason:       "session budget admission failed (deny-closed)",
			DeniedStatus: http.StatusServiceUnavailable,
		}, false
	case !chk.Allowed && chk.Reason == coreadmission.ReasonAdmissionIntegrity:
		// Admission refuses a key whose row failed its integrity check in every
		// posture: the ledger answered, so the posture has nothing to decide, and the
		// refusal is not a budget cap.
		return sessions.LaunchDecision{
			Allowed:      false,
			Reason:       coreadmission.ReasonAdmissionIntegrity,
			DeniedStatus: http.StatusServiceUnavailable,
		}, false
	case !chk.Allowed:
		return sessions.LaunchDecision{
			Allowed:      false,
			Reason:       launchBudgetRefusal(chk), // money-free (docs/SECURITY-HARDENING.md)
			DeniedStatus: budgetStatus(chk.Action),
		}, false
	}
	return sessions.LaunchDecision{}, true
}

// groupsOfPerson answers sessionLaunchGate.groupsOf from the stored account. The account is
// active in the tenant while its person can sign in and is a member there, which a suspension
// and a removal end. An administrator of the installation needs no membership: an API token of
// theirs starts sessions in every tenant, one that removed them included.
func groupsOfPerson(authr *auth.Authenticator) func(context.Context, model.TenantID, model.ID) ([]string, bool, error) {
	return func(ctx context.Context, tenant model.TenantID, user model.ID) ([]string, bool, error) {
		p, found, err := authr.PrincipalForUser(ctx, user.String(), auth.AAL1)
		return p.GroupsIn(tenant), found && (p.Superadmin || p.IsMember(tenant)), err
	}
}

// authorizeTurn is the budget step of Authorize for one more turn of a running session
// (sessions.TurnBudget): the question its launch or last resume asked, on the person who
// made it as they stand now and on the API token they made it with, whoever sends the turn.
// That person is the one its spend is recorded for: an administrator who resumed somebody
// else's session under Business oversight spends from their own limits, not from those of
// whoever started it.
func (g *sessionLaunchGate) authorizeTurn(ctx context.Context, tenant model.TenantID, turn sessions.TurnIntent) (sessions.LaunchDecision, error) {
	allowed := sessions.LaunchDecision{Allowed: true}
	if g.fin == nil || !admissionInForce(g.runs) || !g.budgetAdmissionEngaged(ctx, tenant) {
		return allowed, nil
	}
	const sent = "turn sent"
	intent := sessions.LaunchIntent{RunRef: turn.RunRef, ClaimSID: turn.SessionRef, ProviderRef: turn.ProviderRef,
		AgentRef: turn.AgentRef, Model: turn.Model, WorkspaceRef: turn.WorkspaceRef}
	person := turn.Launcher
	if g.personOf != nil {
		if ref, ok := g.personOf(tenant, turn.RunRef); ok {
			person = model.ID(ref.User)
		}
	}
	if !person.IsZero() {
		intent.Actor = "user:" + person.String()
		if g.groupsOf != nil {
			groups, active, err := g.groupsOf(ctx, tenant, person)
			if err != nil {
				if dec, ok := g.budgetUnavailable(sent, err); !ok {
					return dec, nil
				}
				return allowed, nil
			}
			if !active {
				// The runtime stops this session in its next pass over the owners' access. A turn
				// that comes before it, from a queue or from the tool itself, is refused in every
				// posture: an ended account has no groups, so their budgets would let it through.
				return denyLaunch("the person who started or resumed this session no longer has an active account in the organization"), nil
			}
			intent.UserGroupRefs = groups
		}
	}
	if turn.Token != "" {
		// Asked for a token, the ledger asks the limits set for it and those of its person.
		intent.Actor = turn.Token
	}
	if dec, ok := g.admitBudget(ctx, tenant, intent, sent); !ok {
		return dec, nil
	}
	return allowed, nil
}

// launchAdmissionDomain separates the digest of a launch's dimensions from every other
// digest the engine takes.
const launchAdmissionDomain = "olivares.session.launch.admission.v1"

// launchAdmission is the admission request of a launch. Its key is the run reference and a
// digest of the dimensions the request carries, so the resume of a run with the same
// dimensions asks the question its launch asked and is answered afresh, while a resume
// whose dimensions changed (another agent identity, another model) asks a new question
// under a key of its own rather than conflicting with the launch. A launch without a run
// reference gets a fresh key.
func launchAdmission(intent sessions.LaunchIntent) coreadmission.AdmissionRequest {
	groups := append([]string(nil), intent.UserGroupRefs...)
	sort.Strings(groups) // the admission payload and its key must not depend on the order
	dims := coreadmission.SpendDims{
		// The session and the provider as the ledger records their spend: a budget on either
		// matches nothing under the run's reference or none.
		AgentRef: intent.AgentRef, SessionRef: intent.ClaimSID, ProviderRef: intent.ProviderRef, ModelRef: intent.Model,
		UserGroupRefs: groups,
		// The session's workspace is its FinOps WorkspaceRef dimension, so a
		// workspace-scoped enforcing budget also caps the launch. Admission resolves the
		// firm identity itself from AgentRef when an identity budget exists.
		WorkspaceRef: intent.WorkspaceRef,
	}
	key := model.NewID().String()
	if run := strings.TrimSpace(intent.RunRef); run != "" {
		key = run + "/" + launchDimsDigest(dims, intent.Actor)
	}
	return coreadmission.AdmissionRequest{
		Scope:    coreadmission.AdmissionScopeSessionLaunch,
		Dims:     dims,
		ActorRef: intent.Actor,
		Groups:   groups,
		// A launch never learns what the session goes on to spend: that arrives later, per
		// request, on the bus. It has nothing to commit or release, so it holds nothing
		// (engineGateNoEstimate, budgetgate.go).
		EstimateMicroUSD: engineGateNoEstimate,
		IdempotencyKey:   "session_launch/" + key,
		// Admission's own rule, NOT this gate's posture: an unreachable ledger never yields
		// a hold. The posture decides what the LAUNCH does with the refusal.
		Unreachable: engineReserveUnreachable,
	}
}

// launchDimsDigest is the hex SHA-256 of every dimension launchAdmission sets, each
// length-prefixed so no two sets of dimensions share an encoding. The actor and the groups
// join only when a launch carries them, so a launch without either keeps its key.
func launchDimsDigest(dims coreadmission.SpendDims, actor string) string {
	h := sha256.New()
	writeLenPrefixed(h, []byte(launchAdmissionDomain))
	for _, v := range []string{dims.AgentRef, dims.SessionRef, dims.ProviderRef, dims.ModelRef, dims.WorkspaceRef} {
		writeLenPrefixed(h, []byte(v))
	}
	if actor != "" || len(dims.UserGroupRefs) > 0 {
		writeLenPrefixed(h, []byte(actor))
		for _, g := range dims.UserGroupRefs {
			writeLenPrefixed(h, []byte(g))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// suspendedBy is the question every session gate asks the circuit breaker: why it holds the agent
// that runs a session or, when no agent runs it, the session itself. Empty lets the session go
// on, which is always the answer without a breaker.
func suspendedBy(breaker circuitBreakerEngine) sessions.TurnSuspended {
	return func(ctx context.Context, tenant model.TenantID, agentRef, sessionRef string) string {
		_, reason := pepkit.CircuitBreakerGateCheck(ctx, breaker, tenant, auth.SuspensionSubject(agentRef, sessionRef))
		return reason
	}
}

func (g *sessionLaunchGate) Authorize(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) (sessions.LaunchDecision, error) {
	// 0. A scheduled run has no launcher: only the approval a second administrator
	//    granted for its period lets it start, so that approval is verified first.
	if intent.Schedule != nil && !g.scheduledLaunchApproved(ctx, tenant, intent) {
		return denyLaunch("a scheduled launch needs its approved period (deny-closed)"), nil
	}

	// 0b. The circuit breaker: an agent it suspended starts no session, and a session it
	//     suspended does not resume. It is asked before any money is held.
	if g.suspended != nil {
		if reason := g.suspended(ctx, tenant, intent.AgentRef, intent.ClaimSID); reason != "" {
			return denyLaunch(reason), nil
		}
	}

	// 1. Budget admission. A definitive cap always denies with 402 (block) / 429
	//    (throttle) so a session/identity at its limit does not start. A ledger that
	//    cannot be read answers deny, and the configured availability posture decides
	//    what the launch does with that; any other failure of admission refuses it.
	//
	// The reserve runs only when the tenant has at least one
	//    admission target (an enabled budget, a spend-limit policy, or the lifecycle
	//    activation frontier). With none there is nothing to reserve against, and
	//    skipping saves the target enumeration, the per-target spend aggregation and
	//    the zero-target writer-lock transaction on every launch. The probe is an
	//    OPTIONAL capability of the checker (finops.Module implements it); a checker
	//    without it keeps today's behavior, and a probe ERROR falls through to
	//    Reserve, which owns the unreachable postures. A budget created while a
	//    session runs does not see that session's reservation; it sees its settled
	//    spend, exactly as before. Admission is asked while FinOps runs (its pooled
	//    budgets) and wherever the edition holds the limits per person, whether FinOps
	//    runs or not (admissionInForce).
	if g.fin != nil && admissionInForce(g.runs) && g.budgetAdmissionEngaged(ctx, tenant) {
		if intent.DryRun {
			spend, err := g.spendOf(ctx, tenant, intent)
			adm := launchAdmission(spend)
			var chk coreadmission.BudgetCheck
			if err == nil {
				chk, err = g.fin.CheckBudget(ctx, tenant, adm.Dims)
			}
			if err != nil {
				if dec, ok := g.budgetUnavailable("dry-run", err); !ok {
					return dec, nil
				}
			} else if !chk.Allowed {
				return sessions.LaunchDecision{
					Allowed: false,
					Reason: launchBudgetRefusal(coreadmission.Reservation{
						Allowed: false, Action: chk.Action, BudgetID: chk.BudgetID, BudgetName: chk.BudgetName, Reason: chk.Reason,
					}),
					DeniedStatus: budgetStatus(chk.Action),
				}, nil
			}
			if strings.TrimSpace(adm.ActorRef) != "" {
				sl, err := g.fin.CheckSpendLimit(ctx, tenant, adm.ActorRef, adm.Groups)
				if err != nil {
					if dec, ok := g.budgetUnavailable("dry-run", err); !ok {
						return dec, nil
					}
				} else if !sl.Allowed {
					return sessions.LaunchDecision{
						Allowed:      false,
						Reason:       launchBudgetRefusal(coreadmission.Reservation{Allowed: false, Action: "block", SpendLimit: true}),
						DeniedStatus: http.StatusPaymentRequired,
					}, nil
				}
			}
		} else if dec, ok := g.admitBudget(ctx, tenant, intent, "launched"); !ok {
			return dec, nil
		}
	}

	// 2. CRITICAL determination: dontAsk without a built-in allowlist, or
	//    a read-write mount of a classified workspace (see isCriticalLaunch). A session
	//    another session starts outside its own folder waits for a person too.
	critical, why := isCriticalLaunch(intent)
	if intent.StartedOutside != "" {
		if critical {
			why += ", and "
		}
		why += "that another session starts in " + intent.StartedOutside + ", outside its own folder"
	}

	// 3. Such a launch requires a time-boxed human approval.
	// The run waits durably while pending. Governance applies the configured quorum
	// and, for a privileged launch, the deployment's shared administrative step-up policy.
	var approvalRef string
	if why != "" {
		if intent.DryRun {
			_, _, launch, privileged := launchApproval(intent)
			if g.bridge == nil {
				return denyLaunch(launch + " requires human approval but the HITL bridge is not wired (deny-closed)"), nil
			}
			return sessions.LaunchDecision{
				Allowed:      false,
				DeniedStatus: http.StatusAccepted,
				Reason:       "waiting for human approval",
				Critical:     privileged,
				RecordIO:     privileged,
			}, nil
		}
		ref, dec, ok := g.gateCriticalLaunch(ctx, tenant, intent, why)
		if !ok {
			return dec, nil
		}
		approvalRef = ref
	}

	// 4. Provision the shared bearer. Mint reads the stop history after admission,
	// budget and approval, so a stop committed during them refuses the launch here.
	// A stop engaged after that read leaves a bearer whose first use refuses it.
	// KeepLiveBearer (live_hot switch) and DryRun skip Mint so an already-running
	// session's active bearer is never revoked.
	var injectEnv []sessions.EnvVar
	if g.pep != nil && !intent.KeepLiveBearer && !intent.DryRun {
		env, err := g.pep.provisionLaunch(ctx, tenant, intent)
		if errors.Is(err, governance.ErrSessionStopActive) {
			return g.stopEngagedDuringLaunch(ctx, tenant, intent, err), nil
		}
		if err != nil {
			return sessions.LaunchDecision{}, err
		}
		injectEnv = env
	}

	var ctxSummary string
	if g.contextPolicy != nil && g.runs("knowledge") {
		configured, cperr := g.contextPolicy.HasContextPolicies(ctx, tenant)
		var ctxPol ctxpolicy.EffectivePolicy
		if cperr == nil && configured {
			ctxPol, cperr = g.contextPolicy.Apply(ctx, tenant, ctxpolicy.ContextPolicyQuery{
				AgentRef:     intent.AgentRef,
				WorkspaceRef: intent.WorkspaceRef,
				Model:        intent.Model,
			})
		}
		if cperr != nil {
			if g.log != nil {
				g.log.Error("session launch-gate: context policy check failed", "posture", g.contextPosture.String(), "err", cperr)
			}
			if g.contextPosture == availabilityFailClosed {
				return sessions.LaunchDecision{
					Allowed:      false,
					Reason:       "context policy control unavailable (deny-closed)",
					DeniedStatus: http.StatusServiceUnavailable,
				}, nil
			}
		} else if ctxPol.Deny {
			return sessions.LaunchDecision{
				Allowed:      false,
				Reason:       "context policy forbids this agent",
				DeniedStatus: http.StatusForbidden,
			}, nil
		} else if configured {
			maxTokens := strconv.FormatInt(ctxPol.MaxContextTokens, 10)
			injectEnv = append(injectEnv,
				sessions.EnvVar{Name: envContextMaxTokens, Value: maxTokens},
				sessions.EnvVar{Name: envContextStrategy, Value: ctxPol.Strategy},
			)
			ctxSummary = "ctx max=" + maxTokens + " strategy=" + ctxPol.Strategy + " scope=" + ctxPol.WinningScope
		}
	}

	return sessions.LaunchDecision{
		Allowed:              true,
		InjectEnv:            injectEnv,
		ContextPolicySummary: ctxSummary,
		RecordIO:             critical || intent.RecordRequested,
		Critical:             critical,
		ApprovalRef:          approvalRef,
	}, nil
}

// launchApproval is the approval a launch waits for: its governed action and subject kind,
// how a refusal names the launch, and whether it is privileged (recorded, and signed off by
// someone with approval rights). A start another session makes in a folder that is not its
// own, and that nothing else makes privileged, is the launching person's to answer, as they
// answer that session's tool calls.
func launchApproval(intent sessions.LaunchIntent) (action, subjectKind, launch string, privileged bool) {
	if critical, _ := isCriticalLaunch(intent); intent.StartedOutside != "" && !critical {
		return governance.ActionSessionStartElsewhere, governance.SubjectKindSessionStart, "start in another folder", false
	}
	return sessionLaunchAction, sessionLaunchSubjectKind, "privileged launch", true
}

// gateCriticalLaunch opens (or idempotently finds/reuses) the governed approval of a launch
// a person approves first and maps its status. ok=true ⇒ approved/break-glass (proceed);
// ok=false ⇒ the returned decision is the denial/pending verdict. Deny-closed: no
// bridge, an error, or any non-approved status denies.
// It returns the approval ref alongside the verdict so the gate can surface it on the
// LaunchDecision (the run persists it for the portal's HITL deep-link) — on approve,
// pending and reject alike (the ref is a non-sensitive reference, useful in every case).
func (g *sessionLaunchGate) gateCriticalLaunch(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent, why string) (string, sessions.LaunchDecision, bool) {
	action, subjectKind, launch, privileged := launchApproval(intent)
	if g.bridge == nil {
		return "", denyLaunch(launch + " requires human approval but the HITL bridge is not wired (deny-closed)"), false
	}
	// A human approval of a launch authorizes ONE launch. A launch has no
	// non-forgeable correlation id (unlike a tool_use_id), so it is strictly single
	// use: a re-launch within the window, a genuine retry included, needs a fresh
	// approval. A launch that names its approval reads that one, scope-checked.
	a, err := gateEffect(ctx, g.bridge, gatedEffect{
		Tenant: tenant, Action: action, SubjectKind: subjectKind, SubjectRef: launchSubjectRef(intent),
		PlanHash: sessionLaunchPlanHash(intent), Reason: "A new session " + why + ": " + describeLaunch(intent),
		Review: startReview(ctx, intent), RequestedBy: launchRequester(intent), SessionRef: intent.ClaimSID, Ref: intent.ApprovalRef,
	})
	switch {
	case a.Failed == stepSpend:
		return a.Ref, denyUnavailable("could not spend the governed launch approval (deny-closed)"), false
	case err != nil:
		// The bridge broke; it did not decide. Still denied — but as an outage the
		// caller may retry, not as a verdict about this launch.
		return "", denyUnavailable("could not open a governed approval for the " + launch + " (deny-closed)"), false
	}
	switch a.Outcome {
	case effectAllowed:
		return a.Ref, sessions.LaunchDecision{}, true
	case effectPending:
		return a.Ref, sessions.LaunchDecision{DeniedStatus: http.StatusAccepted, Reason: "waiting for human approval", ApprovalRef: a.Ref, Critical: privileged, RecordIO: privileged}, false
	case effectReplay:
		return a.Ref, denyLaunch(launch + " approval already consumed; a fresh human approval is required (" + a.Ref + ")"), false
	case effectUnspendable:
		return a.Ref, denyLaunch("governed launch approval is no longer valid to spend (deny-closed)"), false
	default:
		return a.Ref, denyLaunch("human review did not approve the " + launch + " (status=" + a.Status + ")"), false
	}
}

// startPromptShown is how much of a prompt the approval of a start shows, in bytes: all of a
// usual one, within what an approval keeps.
const startPromptShown = 48 << 10

// startReview is what the person reads of a session another session starts in a folder that is
// not its own: which session asks, where the new one works and the prompt it gets. Nil for any
// other launch.
func startReview(ctx context.Context, intent sessions.LaunchIntent) *governance.ApprovalReview {
	ask, ok := sessions.AgentStartAsked(ctx)
	if !ok || intent.StartedOutside == "" {
		return nil
	}
	// The prompt comes last, so none of its lines passes for one of these, and masked before it
	// is cut, so no part of a secret is left at the end.
	says, prompt := "prompt: ", redact.Clean(ask.Prompt)
	if cut := approvalcore.ClampStr(prompt, startPromptShown); cut != prompt {
		says, prompt = "prompt (its first part; all of it is in the new session's queue): ", cut
	}
	return &governance.ApprovalReview{Tool: ask.Tool, Text: strings.ToValidUTF8(
		"requested by session: "+firstNonEmptyStr(oneLineCut(ask.Title, 80), "untitled")+" ("+ask.RunRef+")\nfolder: "+oneLine(intent.StartedOutside)+"\n"+says+prompt, "\uFFFD")}
}

// launchRequester is who a launch's approval names. Governance selects the approval policy
// of that person and tells them from an approver by «user:<id>» alone, so a launch made with
// a person's API token, or by a session of theirs, names the person, not the credential, and
// one made with a token that acts for someone else names that person (hookpep.ApprovalPerson,
// as managedMCPLauncher does for a tool call). A launch no person is behind keeps its actor.
func launchRequester(intent sessions.LaunchIntent) string {
	return firstNonEmptyStr(hookpep.ApprovalPerson(intent.LauncherPrincipal), intent.Actor)
}

// denyLaunch is a 403 launch denial (DeniedStatus 0 ⇒ the module maps it to Forbidden).
func denyLaunch(reason string) sessions.LaunchDecision {
	return sessions.LaunchDecision{Allowed: false, Reason: reason}
}

// stopEngagedDuringLaunch refuses a launch whose mint found an active stop, with the
// stop the mint observed and the subject the stop gate gives the same launch.
func (g *sessionLaunchGate) stopEngagedDuringLaunch(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent, err error) sessions.LaunchDecision {
	var active *governance.SessionStopActiveError
	if !errors.As(err, &active) {
		return denyLaunch("emergency stop engaged during the launch")
	}
	subject := firstNonEmptyStr(strings.TrimSpace(intent.RunRef), strings.TrimSpace(intent.AgentRef))
	if intent.Action == sessions.LaunchActionCreate && intent.ApprovalRef == "" {
		// A first create's stop gate has no run row; retain its agent-only attribution.
		// A queued relaunch carries its approval and is checked with its run.
		subject = strings.TrimSpace(intent.AgentRef)
	}
	g.stopDeny.record(ctx, tenant, active.StopID, "sessions-launch", subject, strings.TrimSpace(intent.AgentRef))
	return denyLaunch("emergency stop active (" + active.StopID.String() + "); launch denied until a dual-control re-enable")
}

// denyUnavailable is the same DENIAL — Allowed stays false — published as an outage
// rather than as a verdict.
//
// It is for the bridge's ERROR channel, which is not where a human or a policy says
// no: a refusal arrives as a status or a flag, and every one of those keeps its 403
// below. The error channel carries a transport failure, ANY non-200, or a malformed
// body (internal/approvalbridge).
//
// DECLARED LIMIT of that taxonomy, rather than a claim it does not earn: a non-200 can
// be a 401 or a 403 from misconfiguration, and retrying that unchanged will fail
// again. 503 is still the right answer against 403, because none of these is a verdict
// about THIS launch — but it does not promise the retry will succeed. Splitting
// configuration from outage needs the bridge to stop folding every status into one
// error, which is its own change.
func denyUnavailable(reason string) sessions.LaunchDecision {
	return sessions.LaunchDecision{
		Allowed: false, Reason: reason, DeniedStatus: http.StatusServiceUnavailable,
	}
}

// isCriticalLaunch applies approval and recording requirements to unconfined
// dontAsk launches and read-write mounts of classified workspaces.
//
// dontAsk with an allowlist resolved server-side from one
// of the engine's built-in templates ("Edit files and run commands") runs only
// the tools that list names and refuses every other one. It keeps hook
// enforcement, policies, the kill switch, audit and recording, and is not a
// privileged launch. dontAsk under a custom template or with no allowlist stays
// critical. bypassPermissions ("full") and "auto" (the tool's own reviewed automatic
// mode) are an administrator's own decision, checked at start and resume
// (sessions.refuseUnrestrictedFor), with no separate approval: a critical launch always
// waits for a human, and these do not (hook policy, kill switch and audit still apply).
// A read-write mount of a classified workspace is critical in any mode.
func isCriticalLaunch(intent sessions.LaunchIntent) (bool, string) {
	switch strings.TrimSpace(intent.PermissionMode) {
	case "dontAsk":
		if !intent.TemplateBuiltin || len(intent.AllowedTools) <= 0 {
			return true, "that runs tools without asking"
		}
	}
	if intent.WorkspaceClassified && intent.WorkspaceReadWrite {
		return true, "that writes to a classified folder"
	}
	return false, ""
}

// sessionLaunchPlanHash binds the launch's governed parameters: a re-plan (different
// transport/mode/model/workspace/actor) voids any prior approval (anti-TOCTOU).
// References only — no secrets enter the hash.
func sessionLaunchPlanHash(intent sessions.LaunchIntent) string {
	h := sha256.New()
	fields := []string{
		string(intent.Action), intent.RunRef, string(intent.Transport), intent.PermissionMode,
		intent.Model, intent.WorkspaceRef, intent.Actor,
	}
	// The workspace template's identity, REVISION and merged tool allowlist join the
	// hash, because without them the anti-TOCTOU boundary this hash draws had a hole the
	// width of the template plane. A template is mutable and is re-read on every launch, so
	// an approval opened while it allowed only `Read` could be spent, unchanged in every
	// other field, on a revision that had since been widened to `Read, Bash` — the approver
	// having seen the narrow one. The version alone would close it; the allowlist is hashed
	// too so the binding survives any future path that reaches this gate without one.
	fields = append(fields, intent.TemplateRef, strconv.FormatInt(intent.TemplateVersion, 10))
	fields = append(fields, intent.AllowedTools...)
	fields = append(fields, "profile-tools", strconv.FormatBool(intent.ToolSurfaceDeclared))
	fields = append(fields, intent.ToolSurface...)
	// Vault secrets given to the session (modules/sessions session_secret_values.go): an
	// approval opened for these NAMES cannot be spent on a launch given more. Appended
	// only when present, so a launch without secrets keeps the hash it always had.
	if len(intent.SecretEnv) > 0 {
		fields = append(fields, "secret-env")
		fields = append(fields, secretEnvNames(intent.SecretEnv)...)
	}
	if intent.RunOn != "" {
		fields = append(fields, "run-on", intent.RunOn)
	}
	// The repository read credential (session_git_read.go), the same way.
	if intent.GitRead != "" {
		fields = append(fields, "git-read", intent.GitRead)
	}
	// The managed credentials (session_credentials.go): an approval opened for these names
	// cannot be spent on a launch given more.
	if len(intent.Credentials) > 0 {
		fields = append(fields, "credentials")
		fields = append(fields, intent.Credentials...)
	}
	if intent.CostCapMicroUSD > 0 {
		fields = append(fields, "cost-cap", strconv.FormatInt(intent.CostCapMicroUSD, 10))
	}
	if intent.RunDeadlineAt != "" {
		fields = append(fields, "run-deadline", intent.RunDeadlineAt)
	}
	if intent.StartedOutside != "" {
		fields = append(fields, "started-outside", intent.StartedOutside)
	}
	for _, s := range fields {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// launchSubjectRef is the approval subject (the plan hash is appended by the bridge).
func launchSubjectRef(intent sessions.LaunchIntent) string {
	if r := strings.TrimSpace(intent.WorkspaceRef); r != "" {
		return "workspace:" + r
	}
	return "session:no-workspace"
}

// describeLaunch is the money-free, secret-free human summary on the approval receipt.
func describeLaunch(intent sessions.LaunchIntent) string {
	// In an approver's words. The folder is on the queue row already, so the
	// workspace reference and the transport are not repeated.
	words := map[string]string{
		"default": "it asks before edits and commands", "acceptEdits": "it edits files and asks before commands",
		"plan": "it only reads", "dontAsk": "it runs its allowed tools without asking",
		"bypassPermissions": "it runs every tool without asking",
		"auto":              "the tool's automatic mode decides each call",
	}
	mode, ok := words[intent.PermissionMode]
	if !ok {
		mode = "permission mode " + intent.PermissionMode
	}
	parts := []string{mode}
	if intent.RunOn != "" {
		parts = append(parts, "run on "+intent.RunOn)
	}
	if intent.Model != "" {
		parts = append(parts, "model "+intent.Model)
	}
	// What the approver is actually approving. A privileged launch under a workspace
	// template is a launch under THAT REVISION's terms, and a receipt that named only the
	// mode and the workspace asked a human to approve a tool authority they could not see.
	if intent.TemplateRef != "" {
		parts = append(parts, "template "+intent.TemplateRef+" version "+strconv.FormatInt(intent.TemplateVersion, 10))
	}
	if len(intent.AllowedTools) > 0 {
		parts = append(parts, "tools "+strings.Join(intent.AllowedTools, ", "))
	}
	if len(intent.SecretEnv) > 0 {
		names := make([]string, 0, len(intent.SecretEnv))
		for _, ref := range intent.SecretEnv {
			names = append(names, ref.Env+" from "+ref.Secret)
		}
		parts = append(parts, "secrets "+strings.Join(names, ", "))
	}
	if intent.GitRead != "" {
		parts = append(parts, "reads GitHub repository "+intent.GitRead)
	}
	if len(intent.Credentials) > 0 {
		parts = append(parts, "uses managed credentials "+strings.Join(intent.Credentials, ", "))
	}
	return strings.Join(parts, "; ") + "."
}

// secretEnvNames renders a launch's vault secrets as "VARIABLE<-secret" names.
func secretEnvNames(refs []sessions.SecretEnvRef) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		out = append(out, ref.Env+"<-"+ref.Secret)
	}
	return out
}

// launchBudgetRefusal is what a person reads when a budget stops their session or its next turn:
// what stopped it and what to do next, without amounts. A throttle keeps its label.
func launchBudgetRefusal(chk coreadmission.Reservation) string {
	if chk.Action != "block" {
		return "session budget " + budgetActionLabel(chk.Action)
	}
	if chk.SpendLimit {
		return "the spend limit for this period is used up: raise it in Usage if you set it yourself, or ask an admin to raise it"
	}
	subject := "the budget"
	if name := strings.TrimSpace(chk.BudgetName); name != "" {
		subject += " " + strconv.Quote(name)
	}
	return subject + " for this period is used up: ask an admin to raise it or add an exception for you"
}

// budgetActionLabel maps a FinOps action to a money-free reason fragment.
func budgetActionLabel(action string) string {
	switch action {
	case "block":
		return "hard cap reached"
	case "throttle":
		return "throttled"
	default:
		return "exceeded"
	}
}

// budgetStatus maps a FinOps action to the HTTP status the launch denial carries.
func budgetStatus(action string) int {
	if action == "throttle" {
		return http.StatusTooManyRequests // 429
	}
	return http.StatusPaymentRequired // 402 (block / default)
}

// ---------------------------------------------------------------------------
// PEP provisioner — the OLIVARES_HOOK_PEP_* the managed hook reads.
// ---------------------------------------------------------------------------

// sessionPEPProvisioner builds the managed PEP-hook environment the launched session
// carries so its PreToolUse hook reaches the governed PEP. The bearer is minted per
// launch and held only in memory. The engine supplies its shared session issuer
// by default; the legacy operator provisioner is retained for standalone wiring.
type sessionPEPProvisioner struct {
	mintLaunch func(context.Context, model.TenantID, sessions.LaunchIntent) (string, error)
	endpoint   func() string // the engine's acquired listener, read at launch
	url        string
	mint       func(ctx context.Context, tenant model.TenantID, agentRef string) (string, error)
	log        *slog.Logger
}

func (p *sessionPEPProvisioner) provisionLaunch(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) ([]sessions.EnvVar, error) {
	if p.mintLaunch == nil {
		return p.provision(ctx, tenant, intent.AgentRef)
	}
	endpoint := p.url
	if p.endpoint != nil {
		endpoint = p.endpoint()
	}
	if endpoint == "" {
		return nil, errors.New("session hook listener is not ready")
	}
	token, err := p.mintLaunch(ctx, tenant, intent)
	if err != nil {
		return nil, err
	}
	return []sessions.EnvVar{
		{Name: envHookPEPURL, Value: endpoint},
		{Name: envHookPEPTenant, Value: tenant.String()},
		{Name: envHookPEPAgent, Value: intent.AgentRef},
		{Name: envHookPEPToken, Value: token},
	}, nil
}

func (p *sessionPEPProvisioner) provision(ctx context.Context, tenant model.TenantID, agentRef string) ([]sessions.EnvVar, error) {
	token := ""
	if p.mint != nil {
		t, err := p.mint(ctx, tenant, agentRef)
		if err != nil {
			return nil, err
		}
		token = t
	}
	env := []sessions.EnvVar{
		{Name: envHookPEPURL, Value: p.url},
		{Name: envHookPEPTenant, Value: tenant.String()},
	}
	if agentRef != "" {
		env = append(env, sessions.EnvVar{Name: envHookPEPAgent, Value: agentRef})
	}
	if token != "" {
		env = append(env, sessions.EnvVar{Name: envHookPEPToken, Value: token})
	}
	return env, nil
}

// ---------------------------------------------------------------------------
// I/O recorder — governed evidence anchored to the signed ledger.
// ---------------------------------------------------------------------------

// sessionIORecorder backs module II's Recorder seam with tamper-evident I/O evidence.
// It folds each bridged frame's REDACTED descriptor (a one-way content digest + length,
// never the bytes — minimal data) into a per-run hash chain and anchors the chain tip
// to the SAME signed, hash-chained audit ledger the recordings use (PayloadHash). Bounded ledger
// writes: a batch is anchored every sessionIOAnchorEvery frames and the tail is flushed
// + sealed at Finalize. Verification is the standard ledger WalkCanonical + Verify: the
// chain commits to every frame in order, so an auditor holding the I/O can prove it is
// the exact, unaltered stream, and the ledger proves the commitments were not tampered.
type sessionIORecorder struct {
	st  store.Store
	log *slog.Logger

	mu     sync.Mutex
	chains map[string]*sessionIOChain
}

// sessionIOChain is one run's rolling evidence chain. The runtime serializes
// each run's Record and Finalize calls under its output lock; the map is shared.
type sessionIOChain struct {
	tip         []byte // 32-byte rolling chain hash over every folded frame
	firstSeq    int64  // first frame seq in the current unanchored batch
	lastSeq     int64  // last frame seq folded
	batchCount  int    // frames in the current unanchored batch
	batchBytes  int64  // bytes in the current unanchored batch
	total       int64  // total frames folded over the run
	sealPending bool   // the previous incarnation ended; seal it before recording a resume
}

func newSessionIORecorder(st store.Store, log *slog.Logger) *sessionIORecorder {
	return &sessionIORecorder{st: st, log: log, chains: map[string]*sessionIOChain{}}
}

var _ sessions.Recorder = (*sessionIORecorder)(nil)

func (r *sessionIORecorder) chainFor(tenant model.TenantID, runRef string) *sessionIOChain {
	key := tenant.String() + "|" + runRef
	r.mu.Lock()
	defer r.mu.Unlock()
	ch := r.chains[key]
	if ch == nil {
		ch = &sessionIOChain{tip: make([]byte, sha256.Size)}
		r.chains[key] = ch
	}
	return ch
}

// Record folds one bridged frame into the run's chain and anchors a full batch.
func (r *sessionIORecorder) Record(ctx context.Context, tenant model.TenantID, runRef string, frame sessions.RecordedFrame) error {
	ch := r.chainFor(tenant, runRef)
	if ch.sealPending {
		// A resumed run reuses runRef. Its first frame must not fold into an
		// earlier incarnation's unsealed chain.
		if err := r.anchor(ctx, tenant, runRef, ch, true); err != nil {
			return err
		}
		*ch = sessionIOChain{tip: make([]byte, sha256.Size)}
	}
	contentSHA := sha256.Sum256(frame.Data) // a one-way digest, never the bytes
	ch.tip = sessionIOFrameHash(ch.tip, runRef, frame.Seq, frame.Stream, int64(len(frame.Data)), contentSHA[:])
	if ch.batchCount == 0 {
		ch.firstSeq = frame.Seq
	}
	ch.lastSeq = frame.Seq
	ch.batchCount++
	ch.batchBytes += int64(len(frame.Data))
	ch.total++
	if ch.batchCount >= sessionIOAnchorEvery {
		return r.anchor(ctx, tenant, runRef, ch, false)
	}
	return nil
}

// Finalize flushes the run's tail batch, seals the chain, and drops it from the map.
func (r *sessionIORecorder) Finalize(ctx context.Context, tenant model.TenantID, runRef string) error {
	key := tenant.String() + "|" + runRef
	r.mu.Lock()
	ch := r.chains[key]
	r.mu.Unlock()
	if ch == nil {
		return nil
	}
	ch.sealPending = true
	if ch.total != 0 {
		if err := r.anchor(ctx, tenant, runRef, ch, true); err != nil {
			return err
		}
	}
	r.mu.Lock()
	delete(r.chains, key)
	r.mu.Unlock()
	return nil
}

// anchor seals the current batch's chain tip into the ledger. The Meta is a money-free,
// content-free batch summary (the canonical meta the chain hash commits to via the
// ledger); the PayloadHash is the rolling tip. Failure leaves the batch intact
// and is returned to the runtime, which stops the recorded run.
//
// A seal whose batch is EMPTY (Finalize landing exactly on a periodic-anchor boundary —
// total a multiple of sessionIOAnchorEvery) is still emitted as the end-of-recording
// marker, but it carries NO from_seq/to_seq (frames=0): the prior periodic anchor
// already committed this exact tip, so an empty seal must not claim a stale frame range.
func (r *sessionIORecorder) anchor(ctx context.Context, tenant model.TenantID, runRef string, ch *sessionIOChain, sealed bool) error {
	if ch.batchCount == 0 && !sealed {
		return nil
	}
	tip := append([]byte(nil), ch.tip...)
	meta := map[string]any{
		"run_ref":      runRef,
		"frames":       ch.batchCount,
		"bytes":        ch.batchBytes,
		"total_frames": ch.total,
	}
	if ch.batchCount > 0 {
		meta["from_seq"] = ch.firstSeq
		meta["to_seq"] = ch.lastSeq
	}
	if sealed {
		meta["sealed"] = true
	}
	err := r.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		_, aerr := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem,
			Action: sessionIOAction, TargetKind: sessionIOTargetKind, TargetID: model.ID(runRef),
			PayloadHash: tip, Meta: meta,
		})
		return aerr
	})
	if err != nil {
		if r.log != nil {
			r.log.Error("session I/O recorder: ledger anchor failed", "run_ref", runRef)
		}
		return err
	}
	ch.batchCount = 0
	ch.batchBytes = 0
	ch.firstSeq = 0
	ch.lastSeq = 0
	return nil
}

// sessionIOFrameHash folds one redacted frame descriptor into the rolling chain hash
// (length-prefixed + domain-separated, an injective encoding). prev is the prior
// 32-byte tip (zero for the first frame); contentSHA is the frame's content digest.
func sessionIOFrameHash(prev []byte, runRef string, seq int64, stream string, byteLen int64, contentSHA []byte) []byte {
	h := sha256.New()
	writeLenPrefixed(h, sessionIOFrameDomain)
	writeLenPrefixed(h, []byte(runRef))
	h.Write(prev) // fixed 32 bytes
	writeInt64(h, seq)
	writeLenPrefixed(h, []byte(stream))
	writeInt64(h, byteLen)
	h.Write(contentSHA) // fixed 32 bytes
	return h.Sum(nil)
}

// writeLenPrefixed is the anchor encoding (pepkit owns it).
var writeLenPrefixed = pepkit.WriteLenPrefixed

func writeInt64(h hash.Hash, v int64) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(v))
	_, _ = h.Write(n[:])
}

// ---------------------------------------------------------------------------
// Composition-root wiring (called by boot() before rt.Start, after the store /
// bridge / FinOps are live — module II was constructed first, so its OPERATE
// governance gates late-bind here, like gov.UseLifecycleGate / evBudget.bind).
// ---------------------------------------------------------------------------

// wireSessionGovernance late-binds the OPERATE governance onto module II: the
// kill-switch StopGate + active-termination sweep, the budget/HITL/PEP
// LaunchGate, and the I/O Recorder. The StopGate and Recorder
// are ALWAYS wired (governance + the audit ledger are in-process); the HITL bridge and
// the default PEP provisioner is supplied by engine composition. stopDeny is the
// shared throttled deny recorder (reused
// from the engine so launch denials and hooks-PEP/MCP denials share one throttle).
func wireSessionGovernance(set moduleSet, st store.Store, stopDeny *stopDenyRecorder, bus pepkit.ObservationSink, getenv func(string) string, log *slog.Logger, defaultPEP ...*sessionPEPProvisioner) {
	if set.sessions == nil {
		return
	}
	if set.sessionDependencies == nil {
		set.sessionDependencies = set.sessions.Dependencies
	}
	if set.gov != nil {
		set.sessionDependencies.CancelSessionApprovals = set.gov.CancelSessionApprovals
		set.sessionDependencies.CutSessionApprovals = set.gov.CutSessionApprovals
		set.sessionDependencies.CutApproval = set.gov.CutApproval
	}
	// Kill-switch pre-flight (fail-closed) + the active-termination sweep.
	set.sessionDependencies.StopGate = sessionStopGate{guard: set.gov, rec: stopDeny}
	sessions.WithKillSwitchSweep(loadKillSwitchSweepInterval(getenv, log))(set.sessions)

	// Governed I/O evidence anchored to the signed ledger (always wired). The launch gate
	// below flags every CRITICAL launch for recording and relies on this recorder, so the
	// two are wired together, unconditionally.
	set.sessionDependencies.Recorder = newSessionIORecorder(st, log)

	// The launch gate. The bridge is typed-nil-safe (an untyped nil
	// interface keeps the deny-closed CRITICAL path; a typed nil *approvalBridge would
	// defeat it).
	var bridge effectBridge
	if set.approvalBridge != nil {
		bridge = set.approvalBridge
	}
	// The budget and context-policy gates exist only where their module runs. set is
	// the running view, so a module outside the node's profile is nil here; it must
	// stay an untyped nil in the gate, or the gate calls a nil module on every launch
	// (refresh 08: every session launch panicked with finops off).
	fin := budgetGateOf(set.finops)
	contextPolicy := contextPolicyOf(set.knowledge)
	// Whether session inference goes through the Olivares inference proxy is a fact of
	// this deployment, stated once below and in doctor, never per launch (ARCH B4b).
	routing := inferenceRoutingPosture(getenv)
	pep := loadSessionPEPProvisioner(getenv, log)
	if len(defaultPEP) > 0 {
		pep = defaultPEP[0]
	}
	// The boot lines below read the postures from the gate itself, so they state what
	// a launch will meet, not a copy of it.
	gate := &sessionLaunchGate{
		fin:            fin,
		bridge:         bridge,
		pep:            pep,
		contextPolicy:  contextPolicy,
		stopDeny:       stopDeny,
		suspended:      suspendedBy(set.circuitBreaker),
		budgetPosture:  resolveAvailabilityPosture(getenv(envSessionBudgetAvailability), log),
		contextPosture: resolveAvailabilityPosture(getenv(envSessionContextAvailability), log),
		active:         set.active,
		groupsOf:       set.groupsOf,
		personOf:       set.personOf,
		clock:          time.Now,
		log:            log,
	}
	if set.sessions != nil {
		gate.departmentOf = set.sessions.DepartmentOfSession
	}
	set.sessionDependencies.LaunchGate = buildSessionLaunchGate(set, gate)
	set.sessionDependencies.Suspended = gate.suspended
	set.sessionDependencies.TurnBudget = gate.authorizeTurn
	budgetOn, contextOn := fin != nil && admissionInForce(gate.runs), contextPolicy != nil && gate.runs("knowledge")
	if log != nil {
		log.Info("session governance wired",
			"stop_gate", true, "budget_gate", budgetOn,
			"budget_posture", gatePosture(budgetOn, gate.budgetPosture), "context_posture", gatePosture(contextOn, gate.contextPosture),
			"hitl_bridge", bridge != nil, "context_policy", contextOn, "io_recording", true,
			"inference_routed", routing == inferenceRouted, "claim_admission", true)
		logInferenceRoutingPosture(log, routing)
		// The gate IS composed, so the line above stays INFO. A fail-open posture, though,
		// ALLOWS a launch when this process cannot read the budget ledger or the context
		// policy; it is never the default, only an explicit setting
		// (resolveAvailabilityPosture). Each such control gets its own WARN line naming the
		// control, the consequence and the switch that changes it.
		for _, p := range []struct {
			control string
			wired   bool
			posture availabilityPosture
			env     string
			effect  string
		}{
			{"budget", budgetOn, gate.budgetPosture, envSessionBudgetAvailability, "a session launches even when its spend cannot be read"},
			{"context policy", contextOn, gate.contextPosture, envSessionContextAvailability, "a session launches even when its context policy cannot be read"},
		} {
			// A control whose module does not run has nothing to read: it is off, not
			// fail-open, and the line above says so.
			if p.wired && p.posture == availabilityFailOpen {
				log.Warn("session launch gate is FAIL-OPEN for an unreadable control",
					"control", p.control, "on_read_error", "allow", "effect", p.effect,
					"set_to_fail_closed_with", p.env+"=fail-closed")
			}
		}
	}
}

// buildSessionLaunchGate wraps the budget/HITL/PEP gate in SG-02-b's claim
// admission, and is the whole of what "the admission control is wired" means. It is
// a named constructor rather than an expression inside wireSessionGovernance so a
// test can assert the composition itself: replace this with `return inner` and the
// control is silently gone, which is precisely the failure the decorator's own
// shipped doc-comment recorded when it went out inert.
//
// Order: admission runs BEFORE the inner gate, so a launch that is not admissible
// never opens a HITL approval nor spends budget quota on its way to being denied.
//
// Honest about its reach. Over HTTP this decorator is a SECOND line, not the first:
// the runtime acquires the claim before building the intent, so a launch that gets
// this far already holds what the decorator checks, and a contended session was
// already refused by the acquisition (ErrClaimHeld). What it still does, and why it
// is composed rather than dropped:
//
//   - it refuses a launch whose intent carries no holder — reachable from any
//     in-process caller that builds CreateRunParams without an actor, and from any
//     future construction path that does not run the runtime's preamble;
//   - it is where a refusal becomes VISIBLE, through SignalUnclaimedActivity, rather
//     than merely being returned to whoever asked;
//   - it keeps the rule expressed at the gate seam, where a second gate composition
//     (a different deployment, a different inner gate) inherits it for free.
func buildSessionLaunchGate(set moduleSet, inner sessions.LaunchGate) sessions.LaunchGate {
	if thisEdition.sessionLaunchGate != nil {
		inner = thisEdition.sessionLaunchGate(set.all, inner)
	}
	return sessions.NewClaimAdmission(inner, set.sessions, sessions.ProviderOperated, sessions.IntentHolder)
}

// loadSessionPEPProvisioner builds the managed PEP-hook env provisioner from the
// environment, or nil when no PEP URL is configured (then operated sessions launch but
// their tool-calls are deny-closed per tool).
func loadSessionPEPProvisioner(getenv func(string) string, log *slog.Logger) *sessionPEPProvisioner {
	url := strings.TrimSpace(getenv(envSessionPEPURL))
	if url == "" {
		if log != nil {
			log.Info("session governance: no PEP URL configured; operated sessions' tool-calls are deny-closed per-tool until provisioned", "set", envSessionPEPURL)
		}
		return nil
	}
	prov := &sessionPEPProvisioner{url: url, log: log}
	if tf := strings.TrimSpace(getenv(envSessionPEPTokenFile)); tf != "" {
		prov.mint = func(_ context.Context, _ model.TenantID, _ string) (string, error) {
			b, err := os.ReadFile(tf)
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(b)), nil
		}
	} else if log != nil {
		log.Warn("session governance: PEP URL set but no bearer file; the session hook authenticates by hint only (a require_firm_identity tenant denies)", "set", envSessionPEPTokenFile)
	}
	return prov
}

// loadKillSwitchSweepInterval resolves the active-termination sweep cadence (invalid ⇒
// the default, never a boot failure; "0" disables — block-on-launch only).
func loadKillSwitchSweepInterval(getenv func(string) string, log *slog.Logger) time.Duration {
	raw := strings.TrimSpace(getenv(envSessionKillSwitchSweep))
	if raw == "" {
		return defaultStopSweepInterval
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		if log != nil {
			log.Warn("session governance: invalid kill-switch sweep interval; using the default",
				"env", envSessionKillSwitchSweep, "value", raw, "default", defaultStopSweepInterval.String())
		}
		return defaultStopSweepInterval
	}
	return d
}

// approvalObserver reads an approval against the question it was opened for.
type approvalObserver interface {
	ObserveScoped(context.Context, model.TenantID, string, string, string, string, string) (string, string, error)
}

// The approval a cron period opens: the schedule's fire, bound to its plan hash.
const (
	scheduleFireAction  = "orchestration.schedule.fire"
	scheduleSubjectKind = "schedule"
)

// scheduledLaunchApproved reports whether the launch's schedule period was approved:
// the exact approval it names, for that schedule's fire and plan. Pending, rejected,
// expired, another question, no approval service or a read error all refuse.
func (g *sessionLaunchGate) scheduledLaunchApproved(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent) bool {
	s := intent.Schedule
	reader, ok := g.bridge.(approvalObserver)
	if !ok || s.ScheduleRef == "" || s.ApprovalRef == "" || s.PlanHash == "" || intent.AgentRef == "" {
		return false
	}
	status, _, err := reader.ObserveScoped(ctx, tenant, s.ApprovalRef, s.PlanHash, scheduleFireAction, scheduleSubjectKind, s.ScheduleRef)
	if err != nil && g.log != nil {
		g.log.Warn("session launch-gate: scheduled launch approval unreadable", "approval", s.ApprovalRef, "err", err)
	}
	return err == nil && status == approvalcore.Approved
}

func (g *sessionLaunchGate) ApprovalStatus(ctx context.Context, tenant model.TenantID, intent sessions.LaunchIntent, ref string) (string, error) {
	reader, ok := g.bridge.(approvalObserver)
	if !ok {
		return "", errors.New("approval observer unavailable")
	}
	action, subjectKind, _, _ := launchApproval(intent)
	status, _, err := reader.ObserveScoped(ctx, tenant, ref, sessionLaunchPlanHash(intent), action, subjectKind, launchSubjectRef(intent))
	return status, err
}

// budgetGateOf is the launch gate's budget check: the finops module when it runs on
// this node, else an untyped nil (no budget gate). Never a typed nil.
func budgetGateOf(fin finopsModule) budgetChecker {
	if fin == nil {
		return nil
	}
	return fin
}

// gatePosture is how the boot line names a launch control: its read-error posture
// when its module runs, "off (module not enabled)" when it does not.
func gatePosture(wired bool, p availabilityPosture) string {
	if !wired {
		return "off (module not enabled)"
	}
	return p.String()
}

// personLimitsEdition answers whether this build and license hold the limits the server sets
// per person (Olivares AI Engineer), with the route gate this build binds, asked
// about their write PUT /v1/m/sessions/usage/limits: a Community build answers 403
// edition_required naming Engineer, and the licensed build reads the live license at every
// call. No gate (an engine that checks no edition) holds them.
func personLimitsEdition() error {
	if gate := thisEdition.routeGate; gate != nil {
		return gate(http.MethodPut, "/v1/m/sessions/usage/limits")
	}
	return nil
}

// admissionInForce reports whether a launch or a proxied call asks FinOps admission: while
// FinOps runs on this node (runs; nil means it runs), whose pooled budgets and group and
// organization limits are Business's, and wherever the edition holds the limits
// per person (U3), which admission enforces whether FinOps runs or not. FinOps leaves what is
// not in force as stored (finops.WithPooledBudgets).
func admissionInForce(runs func(module string) bool) bool {
	return runs == nil || runs("finops") || personLimitsEdition() == nil
}

// secretAttachEdition answers a launch or a resume that attaches secrets of the tenant's
// store at launch (Olivares AI Engineer; sessions Dependencies.SecretAttach)
// with the route gate this build binds, asked about the capability's write PUT
// /v1/m/governance/session-secrets: a Community build answers 403 edition_required naming
// Engineer, and the licensed build reads the live license at every call. No gate (an engine
// that checks no edition) attaches.
func secretAttachEdition() error {
	if gate := thisEdition.routeGate; gate != nil {
		return gate(http.MethodPut, "/v1/m/governance/session-secrets")
	}
	return nil
}

// organizationKeysEdition answers whether this build and license hold organization keys, the
// keys nobody owns that an administrator adds for the organization and shares with everyone on
// the server (Olivares AI Engineer; sessions Dependencies.OrganizationKeys), with
// the route gate this build binds, asked about the shared-providers write POST
// /v1/m/sessions/provider-accounts: a Community build answers 403 edition_required naming
// Engineer, and the licensed build reads the live license at every call. No gate (an engine
// that checks no edition) holds them.
func organizationKeysEdition() error {
	if gate := thisEdition.routeGate; gate != nil {
		return gate(http.MethodPost, "/v1/m/sessions/provider-accounts")
	}
	return nil
}

// limitResumeEditionCheck answers whether this build and live license hold continuing a
// session after its usage limit resets (row U3, Olivares AI Engineer).
func limitResumeEditionCheck() error {
	if gate := thisEdition.routeGate; gate != nil {
		return gate(http.MethodPut, "/v1/m/sessions/usage/limits/{id}")
	}
	return nil
}

// providerInferenceEdition answers whether this build and license hold a model call the engine
// makes on a provider record's key for a person: a routing policy run and an Ask Olivares turn
// (Olivares AI Engineer; sessions Dependencies.ProviderInference). It asks the
// route gate this build binds about the run's own route, POST
// /v1/m/models/routing-policies/{id}/execute: a Community build answers 403 edition_required
// naming Engineer, and the licensed build reads the live license at every call. No gate (an
// engine that checks no edition) holds it.
func providerInferenceEdition() error {
	if gate := thisEdition.routeGate; gate != nil {
		return gate(http.MethodPost, "/v1/m/models/routing-policies/{id}/execute")
	}
	return nil
}

// preparedAccountsEdition answers whether this build and license hold preparing a person's own
// provider sign-in on their behalf (Olivares AI Business; sessions
// Dependencies.PreparedAccounts). Below Business it answers 403 edition_required naming Business.
func preparedAccountsEdition() error {
	if grant := thisEdition.grantEdition; grant != nil {
		if !license.EditionCovers(grant(), license.EditionBusiness) {
			return api.NewEditionRequired(license.EditionBusiness, "prepared-providers", "Preparing a provider account for another person")
		}
		return nil
	}
	if thisEdition.routeGate != nil {
		return api.NewEditionRequired(license.EditionBusiness, "prepared-providers", "Preparing a provider account for another person")
	}
	return nil
}
