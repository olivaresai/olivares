// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package approvalcore opens governed approvals for the module ApprovalGate seams.
// cmd/olivares wires it; see the comment below for the contract.
package approvalcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/olivaresai/olivares/cmd/olivares/internal/loopback"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// This file is the OUTBOUND HALF of the HITL round-trip and the common precondition
// of all of Phase K: the in-process adapter that implements the four ApprovalGate
// seams ({deploy,orchestration,voice,security}.ApprovalGate) by opening a GOVERNED
// approval against the governance approval engine. It is the bridge wire.go names as missing —
// "governance exposes no in-process Go approval API (only HTTP routes), so [the
// gates] stay deny-closed until a composition-root HTTP bridge ... is built". The
// INBOUND half (turning an approve/deny click into a decision) lives in hitl.go;
// this is its mirror image — it OPENS the approval the inbound half later resolves.
//
// It lives in the AGPL wiring (cmd/olivares), NEVER in a connector, for the same
// reason hitl.go does: it consumes the engine's governed API in-process, and a
// connector may not import /core. It uses loopback.Recorder to call the engine's
// own handler without opening a socket to itself.
//
// The contract is the 2026 governed-actuation research one — PROPOSE → CLASSIFY →
// GATE → (HITL queue) → ACTUATE → RECEIPT — mapped onto the Claude Agent SDK
// permission model (allow | deny | ask | defer):
//
//   - PROPOSE   The actuating module asks the gate (Request/Authorize). What a person asks
//               for is proposed as theirs, so governance's separation-of-duty knows them.
//               The rest is proposed as a SERVICE identity: an operator-provisioned,
//               editor-scoped API token (governance:approval:{read,write}, NOT admin)
//               — so the bridge can OPEN and READ approvals but can never DECIDE one.
//   - GATE      A new approval starts pending → the gate reports a DENY ("ask"); the
//               actuation blocks. The approval is bound to the EXACT PlanHash a human
//               will see (anti-TOCTOU): a re-plan changes the hash and voids it.
//   - ACTUATE   Only an effective "approved" status bound to the matching PlanHash
//               authorizes the mutation; the module re-checks at apply (phase 2).
//   - RECEIPT   governance self-audits the create and the decision to the append-only
//               action→human ledger; the bridge logs a non-secret receipt line.
//
// Safety posture (docs/SECURITY-HARDENING.md/§1). DENY-CLOSED at every edge:
//   - zero value           a zero GateDecision is StatusNoGate → Allowed()==false.
//   - any error            surfaced to the caller, which treats it as a denial.
//   - unconfigured tenant  no service credential → deny (mirrors the module denyGate
//                          exactly, "no-gate:<hash>"), warned once, never opened.
//   - handler not yet bound a boot race → deny (the gate refuses rather than guess).
//   - time-box             every opened approval carries an expiry, so a forgotten
//                          request lapses to "expired" (deny) rather than lingering.
//   - idempotency          a repeated Request for the same (tenant, action, subject,
//                          plan) reuses the open approval instead of spamming the
//                          queue — in-process memo + a durable pending-scan recovery.
//
// It NEVER decides and opens no path around governance: SoD, the duplicate-decider guard,
// the approval threshold and lazy expiry are all enforced by the engine on the
// inbound decision. This half only PROPOSES, time-boxed and bound to the plan.
//
// PROPOSER IDENTITY (operator responsibility, NOT enforced here). The bridge proposes
// as the configured token, except for a session, for the person who makes the request, or
// for the person behind a call outside a session, whose requests the engine proposes
// (createApproval). For the rest, governance stamps the approval's requested_by_user with
// that token's OWNER (a bound token inherits its minter's user id — core/auth/accounts.go).
// Governance's separation-of-duty then forbids that owner from DECIDING the approval. So the
// service token MUST be owned by a DEDICATED service account that is never in the
// approver pool — otherwise that human is locked out of approving the bridge's
// requests (a liveness failure, still fail-closed). The editor scope only guarantees
// the token cannot itself decide; it does NOT make the owner disjoint from approvers.
// This is the same operator-provisioning contract as the inbound approver tokens.

// --- configuration (operator-provisioned, secret-bearing, out of the store) -------

// Config is the operator's OUTBOUND-gate provisioning. Per-tenant
// service tokens (a business deployment is multi-tenant; each tenant's governance is
// its own), with global time-box defaults a tenant entry may override.
type Config struct {
	Tenants []Tenant `json:"tenants"`
	// ExpiresInSeconds / EscalateInSeconds are the global defaults for the approval
	// time-box (a tenant entry overrides them). A matching governance approval POLICY is
	// authoritative over both — these are the floor when no policy matches.
	ExpiresInSeconds  int64 `json:"expires_in_seconds,omitempty"`
	EscalateInSeconds int64 `json:"escalate_in_seconds,omitempty"`
}

// Tenant maps one business tenant to the SERVICE credential the bridge
// proposes approvals as. The token MUST be an API token issued to a DEDICATED non-human
// service account (one never granted an approver role — see the proposer-identity note
// in the file header) and scoped to governance:approval:{read,write} (the editor role)
// — never admin: it can open and read approvals but can never decide one. The bridge
// trusts this provisioning contract (it cannot introspect the token's scope/owner at
// boot); a too-privileged or approver-owned token is an operator misconfiguration, not
// a hole the bridge can close. It is a secret (operator config, never the store, never
// logged).
type Tenant struct {
	Tenant            string `json:"tenant"`
	Token             string `json:"token"`
	ExpiresInSeconds  int64  `json:"expires_in_seconds,omitempty"`
	EscalateInSeconds int64  `json:"escalate_in_seconds,omitempty"`
}

// time-box defaults / cap (the cap mirrors governance's maxSeconds = one year).
const (
	defaultApprovalExpirySeconds   = int64(24 * 3600) // a forgotten request lapses in 24h
	defaultApprovalEscalateSeconds = int64(0)         // no escalation unless configured
	maxApprovalWindowSeconds       = int64(365 * 24 * 3600)
)

// --- the bridge -------------------------------------------------------------------

// ServiceCred is the resolved per-tenant proposer credential plus its time-box.
type ServiceCred struct {
	Tenant     model.TenantID
	TenantStr  string
	Token      string `json:"-"` // a secret: never serialized or logged
	ExpiresIn  int64
	EscalateIn int64
}

// Bridge adapts module gates to governance approvals. Configured service
// credentials go through the authenticated handler; unconfigured installs use
// the local service. Boot binds both before any request.
type Bridge struct {
	creds         map[model.TenantID]ServiceCred
	credMu        sync.Mutex
	LocalProposer *governance.EngineApprovals
	localDefault  bool
	Log           *slog.Logger
	// parseTenant is the composition root's business-tenant parser (see New).
	parseTenant func(field, raw string) (model.TenantID, bool, error)
	// clock backs the approved-grant freshness window (tests inject a fixed clock).
	Clock func() time.Time

	// handler is the engine's API handler, late-bound after api.New (boot.go). Reads
	// before it is set fail closed.
	handlerMu sync.RWMutex
	handler   http.Handler

	// memo gives idempotency within a process lifetime: identity → approval id, so a
	// repeated Request reuses the open approval rather than opening a duplicate. It is
	// a cache, not the source of truth — a cold miss falls back to the durable scan.
	// It grows with distinct (tenant, action, subject, plan) identities; governance
	// approvals are low-frequency, so it stays small in practice.
	memoMu sync.Mutex
	memo   map[string]string

	// locks serializes find-or-create PER IDENTITY WITHIN THIS PROCESS, so two
	// concurrent Requests for the same plan cannot both open an approval. Governance has no
	// unique constraint to dedupe, so cross-PROCESS idempotency is best-effort: a
	// second control-plane writing the same plan concurrently could open a duplicate
	// pending approval (benign — the module persists one ref and the extra lapses at
	// its time-box). The control plane is single-writer by deployment (one process
	// owns the store), which the in-process lock+memo+pending-scan fully covers.
	locks keyedMutex

	// warned tracks the tenants for which the "no credential" warning has fired, so a
	// missing-config tenant is visible exactly once, not on every actuation.
	warned sync.Map // model.TenantID -> struct{}

	// BreakGlassConsume optionally authorizes one action under an active emergency
	// grant during an approval outage or undecided request. Community leaves both
	// hooks nil (deny-closed).
	BreakGlassConsume func(ctx context.Context, cred ServiceCred, action, subjectKind, encodedSubjectRef string) (string, bool)
	// BreakGlassActive optionally answers whether an existing break-glass reference
	// remains in effect. Community leaves it nil (deny-closed).
	BreakGlassActive func(ctx context.Context, cred ServiceCred, grantID string) bool
}

// LocalDefault reports whether the bridge was built without explicit tenant
// credentials and uses the in-process local proposer.
func (b *Bridge) LocalDefault() bool {
	return b != nil && b.localDefault
}

// New builds the bridge from the operator config. A tenant entry with an
// invalid tenant id or no token is skipped with a warning (a visible misconfiguration,
// never a silently-open gate). With no operator configuration, boot supplies an
// in-process local proposer for the same governed queue. Any explicit configuration,
// even one whose every entry is invalid, gives module gates only its listed tenants.
// parseTenant is the composition root's business-tenant parser: present is false for
// an empty value, and the unset or system tenant is an error.
func New(cfg Config, parseTenant func(field, raw string) (tid model.TenantID, present bool, err error), log *slog.Logger) *Bridge {
	creds := map[model.TenantID]ServiceCred{}
	for _, tc := range cfg.Tenants {
		tid, present, err := parseTenant("approval-bridge config: tenant", tc.Tenant)
		if err != nil || !present {
			log.Warn("approval-bridge: tenant entry has an invalid tenant id; skipped", "tenant", tc.Tenant)
			continue
		}
		if strings.TrimSpace(tc.Token) == "" {
			log.Warn("approval-bridge: tenant entry has no service token; skipped (cannot open governed approvals)", "tenant", tc.Tenant)
			continue
		}
		if _, dup := creds[tid]; dup {
			log.Warn("approval-bridge: duplicate tenant entry; later definition ignored", "tenant", tc.Tenant)
			continue
		}
		creds[tid] = ServiceCred{
			Tenant:     tid,
			TenantStr:  tid.String(),
			Token:      tc.Token,
			ExpiresIn:  resolveWindow(tc.ExpiresInSeconds, cfg.ExpiresInSeconds, defaultApprovalExpirySeconds),
			EscalateIn: resolveWindow(tc.EscalateInSeconds, cfg.EscalateInSeconds, defaultApprovalEscalateSeconds),
		}
	}
	log.Info("approval-bridge: OUTBOUND ApprovalGate wired", "tenants", len(creds))
	b := NewWithCreds(creds, time.Now, log)
	b.parseTenant = parseTenant
	b.localDefault = len(cfg.Tenants) == 0
	return b
}

// NewWithCreds builds the bridge over already-resolved service credentials: only the
// listed tenants have a gate, with exactly the windows given. New resolves the
// operator config into these; tests use it to pin a credential and a clock.
func NewWithCreds(creds map[model.TenantID]ServiceCred, clock func() time.Time, log *slog.Logger) *Bridge {
	return &Bridge{creds: creds, Log: log, Clock: clock, memo: map[string]string{}, parseTenant: refuseTenant}
}

// resolveWindow picks the tenant override, else the global default, else the built-in
// default, clamped to [0, one year]. A positive value wins at each tier; the built-in
// default applies only when neither override is set.
func resolveWindow(tenant, global, builtin int64) int64 {
	v := builtin
	if global > 0 {
		v = global
	}
	if tenant > 0 {
		v = tenant
	}
	if v < 0 {
		return 0
	}
	if v > maxApprovalWindowSeconds {
		return maxApprovalWindowSeconds
	}
	return v
}

// UseHandler late-binds the engine's API handler (boot.go, after api.New).
func (b *Bridge) UseHandler(h http.Handler) {
	b.handlerMu.Lock()
	b.handler = h
	b.handlerMu.Unlock()
}

// UseLocalProposer late-binds the in-process governance approval service (boot.go).
func (b *Bridge) UseLocalProposer(p *governance.EngineApprovals) {
	b.credMu.Lock()
	b.LocalProposer = p
	b.credMu.Unlock()
}

func (b *Bridge) currentHandler() http.Handler {
	b.handlerMu.RLock()
	defer b.handlerMu.RUnlock()
	return b.handler
}

// Cred returns the outbound credential module gates propose with. An explicit
// configuration never falls back to the local service for an unlisted tenant.
func (b *Bridge) Cred(tenant model.TenantID) (ServiceCred, bool) {
	if b.localDefault {
		return b.ProviderCred(tenant)
	}
	b.credMu.Lock()
	defer b.credMu.Unlock()
	c, ok := b.creds[tenant]
	return c, ok
}

// ReuseWindow is how long after its decision gateOnce reuses an approved grant of
// tenant (withinGrant over the tenant's ExpiresIn); zero when the tenant has no gate.
func (b *Bridge) ReuseWindow(tenant model.TenantID) time.Duration {
	cred, ok := b.Cred(tenant)
	if !ok || cred.ExpiresIn <= 0 {
		return 0
	}
	return time.Duration(cred.ExpiresIn) * time.Second
}

// ProviderCred returns the approval windows for a provider permission prompt. Those
// prompts propose as the session principal through the local service and never use
// a service token, so the outbound tenant list does not gate them.
func (b *Bridge) ProviderCred(tenant model.TenantID) (ServiceCred, bool) {
	b.credMu.Lock()
	defer b.credMu.Unlock()
	if b.LocalProposer == nil || tenant.IsZero() || tenant.IsSystem() {
		return ServiceCred{}, false
	}
	if c, ok := b.creds[tenant]; ok {
		return c, true
	}
	return ServiceCred{Tenant: tenant, TenantStr: tenant.String(), ExpiresIn: defaultApprovalExpirySeconds}, true
}

// warnUnconfigured emits the "no credential for this tenant" warning once per tenant.
func (b *Bridge) warnUnconfigured(tenant model.TenantID) {
	if _, loaded := b.warned.LoadOrStore(tenant, struct{}{}); loaded {
		return
	}
	b.Log.Warn("approval-bridge: no service credential configured for this tenant; governed actuation DENIED (deny-by-default) — add it to OLIVARES_APPROVAL_BRIDGE_CONFIG to enable governed actuation here", "tenant", tenant.String())
}

// --- the neutral lifecycle the bridge speaks --------------------------------------

// Neutral status strings. The first five are governance's own stored/effective status values
// (so they double as the list-filter values); NoGate is the bridge's deny-closed
// "no usable gate for this tenant"; BreakGlass is an authorization under an
// ACTIVE break-glass emergency grant — it maps to "approved" at every module seam, but
// the distinct status + the "breakglass:" reference keep it permanently distinguishable
// from a quorum approval in every receipt, log line and ledger event.
const (
	Pending    = "pending"
	Approved   = "approved"
	Rejected   = "rejected"
	Canceled   = "canceled"
	Expired    = "expired"
	NoGate     = "no_gate"
	BreakGlass = "break_glass"
)

// NoGateRefPrefix matches the module denyGate's reference format exactly, so an
// unconfigured tenant is indistinguishable from "no gate wired" to the module (it
// records the same kind of reference and reports the same ungoverned gap).
const NoGateRefPrefix = "no-gate:"

// BreakGlassRefPrefix marks a gate reference that was authorized under a break-glass
// emergency grant rather than an approval quorum: "breakglass:<grant-id>", plus
// the same "#plan=" binding suffix an approval subject carries when the actuation is
// plan-bound. The prefix is load-bearing evidence — it lands in the module's persisted
// operation record, so an actuation that proceeded under emergency access can never be
// mistaken for an approved one.
const BreakGlassRefPrefix = "breakglass:"

// PlanBindingMarker binds the exact plan hash into the approval's subject_ref (governance has
// no plan_hash column; the bridge owns this field end-to-end). It is not a credential
// pattern, so it passes the engine's inline-credential guard. A normal subject (a
// deployment label, agent/schedule id, guardrail class) never contains it; decoding
// takes the LAST occurrence and the appended hash is always last, so the round-trip is
// unambiguous.
const PlanBindingMarker = "#plan="

// SessionLaunchAction is the governed action a privileged session launch opens an
// approval for. Its approval reason is the sentence the launch gate wrote.
const SessionLaunchAction = "sessions.run.launch"

// maxReasonChars mirrors governance maxNoteLen (the bound on reason/subject_ref).
const maxReasonChars = 4096

var errBridgeUnavailable = errors.New("approval-bridge: governed approval API not available")

// Request opens (or idempotently finds) a governed approval for a two-phase actuation
// and returns its reference, effective status and the bound plan hash. An unconfigured
// tenant denies exactly like the module's own denyGate.
func (b *Bridge) Request(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy string) (ref, status, boundHash string, err error) {
	cred, ok := b.Cred(tenant)
	if !ok {
		b.warnUnconfigured(tenant)
		return NoGateRefPrefix + planHash, NoGate, planHash, nil
	}
	return b.ensureApproval(ctx, cred, action, subjectKind, subjectRef, planHash, reason, requestedBy, ReuseNone, Change{LaunchedBy: requestedBy})
}

// GateOnce is the ONE-SHOT, plan-bound gate the hooks PEP uses: it opens (or
// idempotently finds) a governed approval bound to the exact plan hash AND reuses an
// already-APPROVED grant within its time-box. Unlike request (the two-phase open the
// deploy/orchestration gates pair with a later status() at apply time), the hook PEP is
// re-issued on every agent retry of the same tool-call and holds no ref between calls, so
// it must re-derive the decision from the plan hash each time: a fresh call opens pending
// (→ ask), and once a human approves, the next identical call finds the approved grant
// (within its window) and allows. It mirrors the security posture gate's reuse-approved
// flow (securityApprovalAdapter), but binds the plan hash for anti-TOCTOU. An
// unconfigured tenant denies exactly like the module's own denyGate.
func (b *Bridge) GateOnce(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy string) (ref, status, boundHash string, err error) {
	return b.GateOnceForSession(ctx, tenant, action, subjectKind, subjectRef, planHash, reason, requestedBy, "")
}

// GateOnceForSession is GateOnce that also records sessionRef on an approval it opens.
func (b *Bridge) GateOnceForSession(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy, sessionRef string) (ref, status, boundHash string, err error) {
	return b.gateOnce(ctx, tenant, ReuseApproved, action, subjectKind, subjectRef, planHash, reason, requestedBy, Change{SessionRef: sessionRef, LaunchedBy: requestedBy})
}

// GateUnspentForSession is GateOnceForSession for a caller whose spend can never match an
// earlier one, because it spends under a fresh consumer each time. An approved grant some
// consumer already spent is no grant to that caller, so it is skipped and a fresh request
// opens instead of the caller being told the spent one is used up.
func (b *Bridge) GateUnspentForSession(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy, sessionRef string) (ref, status, boundHash string, err error) {
	return b.gateOnce(ctx, tenant, ReuseUnspent, action, subjectKind, subjectRef, planHash, reason, requestedBy, Change{SessionRef: sessionRef, LaunchedBy: requestedBy})
}

// Change is what an approval records besides its subject: the session it comes from, who launched
// that session, and, for a publication an approval policy decides by what it touches, the class of
// what it changes with the paths that decided it. Class is "" for any other request.
type Change struct {
	SessionRef, LaunchedBy string
	Class                  string
	Paths                  []string
}

// GateUnspentForChange is GateUnspentForSession for a publication an approval policy may decide
// by what it changes. The caller binds the class in planHash: an approval given for a change of
// one class is then never found for another.
func (b *Bridge) GateUnspentForChange(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy string, change Change) (ref, status, boundHash string, err error) {
	return b.gateOnce(ctx, tenant, ReuseUnspent, action, subjectKind, subjectRef, planHash, reason, requestedBy, change)
}

func (b *Bridge) gateOnce(ctx context.Context, tenant model.TenantID, mode Reuse, action, subjectKind, subjectRef, planHash, reason, requestedBy string, change Change) (ref, status, boundHash string, err error) {
	cred, ok := b.Cred(tenant)
	if !ok {
		b.warnUnconfigured(tenant)
		return NoGateRefPrefix + planHash, NoGate, planHash, nil
	}
	ref, status, boundHash, err = b.ensureApproval(ctx, cred, action, subjectKind, subjectRef, planHash, reason, requestedBy, mode, change)
	return b.withBreakGlass(ctx, cred, ApprovalView{
		Action: action, SubjectKind: subjectKind, SubjectRef: EncodeSubjectRef(subjectRef, planHash),
	}, ref, status, boundHash, err)
}

// errNotificationUnavailable reports that an approval notification could not be opened or
// deduplicated. The caller's original deny stands; nothing is authorized either way.
var errNotificationUnavailable = errors.New("approval-bridge: approval notification unavailable")

// Notify opens a REQUEST-ONLY approval notification for a call that was already denied and
// that nothing will resume: a human can see it and act on the underlying policy. It returns
// no status because no status authorizes anything — it never consults or consumes
// break-glass (unlike gateOnce) and never reuses an approval as a grant. It shares the exact
// subject/plan identity, the per-identity lock, the memo and the durable lookup of the
// actuation paths, with its own dedup policy (notificationCovered): a pending notification,
// or an approved/rejected/canceled one decided inside the positive configured window,
// suppresses a duplicate; anything else opens a fresh one. A lookup error opens nothing and
// reports errNotificationUnavailable; the caller's deny stands either way. An unconfigured
// tenant is a no-op, warned once.
func (b *Bridge) Notify(ctx context.Context, tenant model.TenantID, action, subjectKind, subjectRef, planHash, reason, requestedBy string) error {
	cred, ok := b.Cred(tenant)
	if !ok {
		b.warnUnconfigured(tenant)
		return nil
	}
	encoded := EncodeSubjectRef(subjectRef, planHash)
	key := idemKey(cred.Tenant, action, subjectKind, encoded)
	unlock := b.locks.lock(key)
	defer unlock()

	if memoRef := b.memoGet(key); memoRef != "" {
		v, err := b.ReadApproval(ctx, cred, memoRef)
		if err != nil {
			return fmt.Errorf("%w: %v", errNotificationUnavailable, err)
		}
		if b.notificationCovered(cred, v) {
			return nil
		}
		b.memoDel(key)
	}
	found, err := b.findNotification(ctx, cred, action, subjectKind, encoded)
	if err != nil {
		return fmt.Errorf("%w: %v", errNotificationUnavailable, err)
	}
	if found != "" {
		b.memoSet(key, found)
		return nil
	}
	ref, status, err := b.createApproval(ctx, cred, action, subjectKind, encoded,
		reason, requestedBy, Change{})
	if err != nil {
		return err
	}
	b.memoSet(key, ref)
	b.Log.Info("approval-bridge: opened approval notification (request-only; authorizes nothing)",
		"tenant", cred.TenantStr, "action", action, "subject_kind", subjectKind,
		"approval_ref", ref, "plan_bound", planHash != "", "status", status)
	return nil
}

// notificationCovered is the notification dedup policy: pending always; approved, rejected
// or canceled only when decided inside the positive configured window (withinGrant fails
// closed on a missing or unparseable time and on a non-positive window).
func (b *Bridge) notificationCovered(cred ServiceCred, v ApprovalView) bool {
	switch v.Status {
	case Pending:
		return true
	case Approved, Rejected, Canceled:
		return b.withinGrant(v.DecidedAt, cred.ExpiresIn)
	default:
		return false
	}
}

// findNotification is the durable half of the notification dedup policy: a pending row, or
// a decided row inside the positive window. With no positive window no decided row is
// scanned (a zero scan window would mean "any age").
func (b *Bridge) findNotification(ctx context.Context, cred ServiceCred, action, subjectKind, encodedSubjectRef string) (string, error) {
	statuses := []string{Pending}
	if cred.ExpiresIn > 0 {
		statuses = append(statuses, Approved, Rejected, Canceled)
	}
	for _, st := range statuses {
		window := int64(0)
		if st != Pending {
			window = cred.ExpiresIn
		}
		ref, found, _, err := b.ScanForApproval(ctx, cred, action, subjectKind, encodedSubjectRef, st, window, false)
		if err != nil {
			return "", err
		}
		if found {
			return ref, nil
		}
	}
	return "", nil
}

// Status reports the effective decision for a previously-opened approval, plus the plan
// hash it was BOUND to (read from storage, never echoed from the caller) so the module
// can enforce anti-TOCTOU. An unconfigured tenant or a denyGate-style reference denies.
//
// Break-glass, both directions:
//   - a "breakglass:" reference (handed out by gateOnce/status under an active grant)
//     keeps authorizing ONLY while its grant is still effectively active — revoke or
//     expiry turns it into a deny, and the bound plan hash is decoded from the
//     REFERENCE the module persisted, never echoed from the caller;
//   - an approval reference whose effective status is pending (quorum not reached) or
//     expired (lapsed undecided) may proceed under an active grant: the consume is
//     recorded engine-side against the approval's STORED action/subject/plan. An
//     explicit human rejection or cancel is NEVER overridden by break-glass.
func (b *Bridge) Status(ctx context.Context, tenant model.TenantID, ref, planHash string) (status, boundHash string, err error) {
	cred, ok := b.Cred(tenant)
	if !ok || strings.HasPrefix(ref, NoGateRefPrefix) {
		return NoGate, planHash, nil
	}
	if grantID, bound, isBG := DecodeBreakGlassRef(ref); isBG {
		if b.BreakGlassActive != nil && b.BreakGlassActive(ctx, cred, grantID) {
			return BreakGlass, bound, nil
		}
		return Expired, bound, nil
	}
	v, rerr := b.ReadApproval(ctx, cred, ref)
	if rerr != nil {
		return "", "", rerr
	}
	// The two-phase gates (deploy/orchestration/voice) re-open a FRESH pending
	// approval whenever they re-enter phase 1 without a ref — so a plan two humans
	// already rejected can reappear as a new pending row. The rejection guard keys
	// on the STORED action/subject (which carries the plan binding), so a prior
	// rejection of THIS exact identity still blocks break-glass even though it
	// lives on a different (terminal) approval row than the one being polled here.
	status, err = b.StillHolds(ctx, cred.Tenant, ref, v.Status)
	_, status, boundHash, err = b.withBreakGlass(ctx, cred, v, ref, status, v.BoundHash, err)
	return status, boundHash, err
}

// StatusScoped is status() PLUS the authorization-substitution guard:
// it verifies the approval (or break-glass grant) authorized THIS exact action +
// subject, not merely a matching plan hash. Without it, a governance writer can
// mint a low-risk approval whose subject_ref encodes the target plan hash and
// submit it to a privileged fire (Status returns the matching hash). A
// break-glass reference is refused here as in status(): see the branch below.
func (b *Bridge) StatusScoped(ctx context.Context, tenant model.TenantID, ref, planHash, wantAction, wantSubjectKind, wantSubjectRef string) (status, boundHash string, err error) {
	_, status, boundHash, err = b.ReleaseScoped(ctx, tenant, ref, planHash, wantAction, wantSubjectKind, wantSubjectRef)
	return status, boundHash, err
}

// ReleaseScoped is StatusScoped that also says which reference the answer stands on:
// ref itself, or, when an active emergency grant released a pending or expired
// approval, the break-glass reference of the grant that consumed (the one its use was
// recorded under). A gate's module records that one, so its record and the grant's use
// name the same grant.
func (b *Bridge) ReleaseScoped(ctx context.Context, tenant model.TenantID, ref, planHash, wantAction, wantSubjectKind, wantSubjectRef string) (releasedBy, status, boundHash string, err error) {
	cred, ok := b.Cred(tenant)
	if !ok || strings.HasPrefix(ref, NoGateRefPrefix) {
		return ref, NoGate, planHash, nil
	}
	encodedWant := EncodeSubjectRef(wantSubjectRef, planHash)
	if _, bound, isBG := DecodeBreakGlassRef(ref); isBG {
		// A break-glass reference releases nothing at a gate's status, scoped or not: it is the
		// request's approval_ref, written by the caller, and no consume answered for it here.
		// The two-phase emergency path is the approval reference of phase 1, which this
		// function decides below through withBreakGlass and the scoped, recorded consume. So
		// the deploy, orchestration and voice gates refuse it as the unscoped status does, and
		// asking about it records no use.
		return ref, Expired, bound, nil
	}
	v, rerr := b.ReadApproval(ctx, cred, ref)
	if rerr != nil {
		return ref, "", "", rerr
	}
	// Scope guard (DENY-CLOSED): the STORED approval must have authorized
	// THIS exact action + subject. A mismatch — OR an empty/incomplete stored
	// scope (a legacy/corrupt/not-found row) — is refused; the comparison is NEVER
	// skipped. Previously the guard only ran when v.Action != "", so a partial
	// approved row with an empty action but a valid subject/plan slipped through.
	if v.Action == "" || v.Action != wantAction || v.SubjectKind != wantSubjectKind || v.SubjectRef != encodedWant {
		b.Log.Warn("approval-bridge: DENIED — approval scope missing or does not match the requested actuation (substitution guard)",
			"tenant", cred.TenantStr, "want_action", wantAction, "stored_action", v.Action,
			"want_subject_kind", wantSubjectKind, "stored_subject_kind", v.SubjectKind)
		return ref, Expired, "", nil
	}
	status, err = b.StillHolds(ctx, cred.Tenant, ref, v.Status)
	return b.withBreakGlass(ctx, cred, v, ref, status, v.BoundHash, err)
}

// breakGlassRef encodes a break-glass authorization reference, binding the plan hash
// exactly like an approval subject does so a later status() read returns the hash the
// module's persisted reference carries (anti-TOCTOU: a re-plan changes the queried hash
// and the mismatch denies).
func BreakGlassRef(grantID, planHash string) string {
	if planHash == "" {
		return BreakGlassRefPrefix + grantID
	}
	return BreakGlassRefPrefix + grantID + PlanBindingMarker + planHash
}

// decodeBreakGlassRef parses a break-glass reference into its grant id and bound plan
// hash; isBG is false for any other reference shape.
func DecodeBreakGlassRef(ref string) (grantID, boundHash string, isBG bool) {
	if !strings.HasPrefix(ref, BreakGlassRefPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(ref, BreakGlassRefPrefix)
	if i := strings.LastIndex(rest, PlanBindingMarker); i >= 0 {
		return rest[:i], rest[i+len(PlanBindingMarker):], true
	}
	return rest, "", true
}

// ConsumeApproval SPENDS an approved approval exactly once. It is the
// single-use half the hooks PEP calls the instant an approval is found APPROVED:
// the human decision authorizes ONE execution, not a 24h-reusable pass. consumerID is
// the exact caller claiming the grant (the Claude Code tool_use_id), which lets the
// engine separate two things that were conflated:
//   - result-idempotency: the SAME consumerID re-consumes idempotently (granted, no
//     replay) — a legitimate transport retry re-obtains its grant, never re-authorizing;
//   - permission-reuse: a DIFFERENT consumerID on an already-consumed approval is a
//     would-replay (granted=false, replay=true) — the engine denies it and records the
//     attempt to the signed ledger + a finding.
//
// It denies on every edge — an unconfigured tenant, any
// transport error, a non-2xx or a malformed response is "not granted", and the caller's
// deny-closed path stands. A clean would-replay is NOT an error: it returns replay=true so
// the caller can render the honest would-replay deny.
func (b *Bridge) ConsumeApproval(ctx context.Context, tenant model.TenantID, ref, consumerID, policyVersion string) (granted, replay bool, err error) {
	cred, ok := b.Cred(tenant)
	if !ok {
		// No service credential for this tenant: the bridge made no governance call and cannot
		// spend a grant. Deny-closed (never a silent single-use bypass).
		return false, false, nil
	}
	body := map[string]any{"consumer_id": consumerID}
	if policyVersion != "" {
		body["policy_version"] = policyVersion
	}
	if b.engineHolds(ctx, tenant, ref) {
		out, err := b.LocalProposer.Consume(ctx, tenant, ref, consumerID, policyVersion)
		return out.Granted, out.Replay, err
	}
	code, raw := b.Do(ctx, cred, http.MethodPost, "/v1/m/governance/approvals/"+url.PathEscape(ref)+"/consume", body)
	if code == 0 {
		return false, false, errBridgeUnavailable
	}
	if code != http.StatusOK {
		return false, false, fmt.Errorf("approval-bridge: approval consume failed (%d)", code)
	}
	var dto struct {
		Granted bool `json:"granted"`
		Replay  bool `json:"replay"`
	}
	if jerr := json.Unmarshal(raw, &dto); jerr != nil {
		return false, false, fmt.Errorf("approval-bridge: malformed consume response: %w", jerr)
	}
	return dto.Granted, dto.Replay, nil
}

// reuse is which existing approvals may satisfy a repeated request for the same identity.
type Reuse uint8

const (
	ReuseNone     Reuse = iota // an open (pending) approval only
	ReuseApproved              // also an approved grant inside its time box
	ReuseUnspent               // also an approved grant inside its time box that no one has spent
)

// withBreakGlass gives an active emergency grant a say only while an approval is
// pending/expired or its change system cannot answer (503). Explicit rejection,
// cancellation, and every other refusal stand. A canceled approval of the exact
// identity also blocks a fresh pending request from laundering that human cancel
// into emergency access.
func (b *Bridge) withBreakGlass(ctx context.Context, cred ServiceCred, v ApprovalView, ref, status, boundHash string, err error) (string, string, string, error) {
	if err != nil && !isChangeSystemOutage(err) {
		return ref, status, boundHash, err
	}
	if err == nil && status != Pending && status != Expired {
		return ref, status, boundHash, nil
	}
	if b.BreakGlassConsume != nil && v.Action != "" {
		if _, canceled, _, scanErr := b.ScanForApproval(ctx, cred, v.Action, v.SubjectKind, v.SubjectRef, Canceled, 0, false); scanErr != nil || canceled {
			return ref, status, boundHash, err
		}
		bound := DecodePlanHash(v.SubjectRef)
		if grant, ok := b.BreakGlassConsume(ctx, cred, v.Action, v.SubjectKind, v.SubjectRef); ok {
			b.Log.Warn("approval-bridge: action authorized under BREAK-GLASS emergency access",
				"tenant", cred.TenantStr, "action", v.Action, "subject_kind", v.SubjectKind,
				"grant", grant, "approval_ref", ref, "plan_bound", bound != "")
			return BreakGlassRef(grant, bound), BreakGlass, bound, nil
		}
	}
	return ref, status, boundHash, err
}

func isChangeSystemOutage(err error) bool {
	var refusal interface{ HTTPStatusCode() int }
	return errors.As(err, &refusal) && refusal.HTTPStatusCode() == http.StatusServiceUnavailable
}

// ensureApproval is the idempotent open: reuse an open (and, for the one-shot security
// gate, an already-approved) approval for this identity, else open a fresh one bound to
// the exact plan hash. The returned boundHash is the plan hash this approval is bound
// to (equal to planHash by construction on every reuse/create path).
func (b *Bridge) ensureApproval(ctx context.Context, cred ServiceCred, action, subjectKind, subjectRef, planHash, reason, requestedBy string, mode Reuse, change Change) (ref, status, boundHash string, err error) {
	// What a person asks for outside a session is theirs, whichever module asks: their approval
	// policies govern it, and an approval opened for another person does not answer it.
	if caller, ok := api.RequestPrincipal(ctx); ok && change.SessionRef == "" && governance.RequestPerson(ctx) == "" {
		ctx = governance.WithRequestPerson(ctx, caller.Person())
	}
	encoded := EncodeSubjectRef(subjectRef, planHash)
	key := idemKey(cred.Tenant, action, subjectKind, encoded)
	unlock := b.locks.lock(key)
	defer unlock()

	// 1. In-process memo (fast idempotency within this process lifetime).
	if memoRef := b.memoGet(key); memoRef != "" {
		if v, rerr := b.ReadApproval(ctx, cred, memoRef); rerr == nil && b.Reusable(cred, v, mode) && v.answers(ctx, change) {
			status, herr := b.StillHolds(ctx, cred.Tenant, memoRef, v.Status)
			if herr != nil {
				return "", "", "", herr
			}
			return memoRef, status, v.BoundHash, nil
		}
		// Terminal/expired/stale/gone, or opened for another change: drop the memo and look
		// for one that answers this request, or open it.
		b.memoDel(key)
	}

	// 2. Durable lookup (idempotency across restarts; recover a still-valid approved
	//    posture for the one-shot security gate). Best-effort: a list error opens a
	//    fresh approval rather than blocking a legitimate actuation.
	if foundRef, v, ferr := b.FindReusable(ctx, cred, action, subjectKind, encoded, mode, change); ferr != nil {
		b.Log.Warn("approval-bridge: idempotency lookup failed; opening a fresh approval", "tenant", cred.TenantStr, "action", action, "err", ferr)
	} else if foundRef != "" {
		status, herr := b.StillHolds(ctx, cred.Tenant, foundRef, v.Status)
		if herr != nil {
			return "", "", "", herr
		}
		b.memoSet(key, foundRef)
		return foundRef, status, planHash, nil
	}

	// 3. PROPOSE: open a new governed approval, bound to the exact plan hash.
	// A session-launch approval is proposed by the session (separation of duty
	// compares people); the person who launched it rides beside it, display only.
	newRef, newStatus, cerr := b.createApproval(ctx, cred, action, subjectKind, encoded,
		reason, requestedBy, change)
	if cerr != nil {
		return "", "", "", cerr
	}
	b.memoSet(key, newRef)
	b.Log.Info("approval-bridge: opened governed approval",
		"tenant", cred.TenantStr, "action", action, "subject_kind", subjectKind,
		"approval_ref", newRef, "plan_bound", planHash != "", "status", newStatus)
	return newRef, newStatus, planHash, nil
}

// ApprovalView is the bridge's read of one governance approval: its effective status, the plan
// hash it was bound to (decoded from the stored subject_ref, never the queried one),
// when it was decided (backing the approved-grant freshness window), the stored
// action/subject identity (what a break-glass consume is recorded against), and the
// session, launcher, class and paths it was opened with.
type ApprovalView struct {
	Status      string
	Action      string
	SubjectKind string
	SubjectRef  string // the STORED, encoded subject (carries the "#plan=" binding)
	BoundHash   string
	DecidedAt   string
	Consumed    bool // a consumer already spent the approval's single use
	Change      Change
}

func viewOf(a governance.Approval) ApprovalView {
	return ApprovalView{
		Status: a.Status, Action: a.Action, SubjectKind: a.SubjectKind,
		SubjectRef: a.SubjectRef, BoundHash: DecodePlanHash(a.SubjectRef), DecidedAt: a.DecidedAt, Consumed: a.Consumed,
		Change: Change{SessionRef: a.SessionRef, LaunchedBy: a.LaunchedBy, Class: a.ChangeClass, Paths: a.ChangePaths},
	}
}

// answers reports whether v is the approval a request for change opens: the policy that governed
// it and the people it kept from deciding came from the session, the launcher, the class and the
// paths it says. The subject alone does not tell it apart: anyone who may file a request can name
// the same one, and what a caller files over the API says no class and no launcher. One outside a
// session that names a person (governance.WithRequestPerson) answers for them alone.
func (v ApprovalView) answers(ctx context.Context, change Change) bool {
	return v.Change.SessionRef == change.SessionRef && v.Change.Class == change.Class &&
		(change.Class == "" || slices.Equal(v.Change.Paths, change.Paths)) &&
		v.Change.LaunchedBy == governance.RecordedLauncher(change.SessionRef, change.Class, change.LaunchedBy, governance.RequestPerson(ctx))
}

// engineHolds reports whether the bridge reads and spends ref through the engine's approval
// service: always without a service credential, and otherwise for a tool request, whether a
// session asked it or a person outside one. Such a request is proposed through the same service
// (createApproval), and the approval routes show it only to whoever it is of and to whoever may
// decide it, which a service token is not.
func (b *Bridge) engineHolds(ctx context.Context, tenant model.TenantID, ref string) bool {
	if b.LocalProposer == nil || b.localDefault {
		return b.LocalProposer != nil
	}
	out, err := b.LocalProposer.Read(ctx, tenant, ref)
	return err == nil && governance.IsSessionToolRequest(out.Action, out.SubjectKind)
}

// ReadApproval GETs one approval as the service principal and returns its view. A
// missing/foreign approval is a lapsed terminal deny (never an authorization).
func (b *Bridge) ReadApproval(ctx context.Context, cred ServiceCred, ref string) (ApprovalView, error) {
	if b.engineHolds(ctx, cred.Tenant, ref) {
		out, err := b.LocalProposer.Read(ctx, cred.Tenant, ref)
		if errors.Is(err, store.ErrNotFound) {
			return ApprovalView{Status: Expired}, nil
		}
		if err != nil {
			return ApprovalView{}, err
		}
		return viewOf(out), nil
	}
	code, raw := b.Do(ctx, cred, http.MethodGet, "/v1/m/governance/approvals/"+url.PathEscape(ref), nil)
	switch {
	case code == 0:
		return ApprovalView{}, errBridgeUnavailable
	case code == http.StatusNotFound:
		// Unknown / foreign-tenant / swept approval: treat as expired (a clean deny),
		// with an empty bound hash so a two-phase plan match also fails.
		return ApprovalView{Status: Expired}, nil
	case code < 200 || code >= 300:
		return ApprovalView{}, fmt.Errorf("approval-bridge: governance status read failed (%d)", code)
	}
	var dto governance.Approval
	if jerr := json.Unmarshal(raw, &dto); jerr != nil {
		return ApprovalView{}, fmt.Errorf("approval-bridge: malformed status response: %w", jerr)
	}
	return viewOf(dto), nil
}

// stillHolds is asked wherever the bridge is about to tell a gate "approved" that the gate
// authorizes on, without spending: Status and StatusScoped (deploy, orchestration, voice, an
// MCP call without a round trip) and the reuse of an approved grant, spent or not (the
// one-shot gates). ObserveScoped and the FinOps backstop's ReadApproval only observe and do
// not ask. A grant decided under a change record stands only while that record allows the
// change, and only a spend reads the record by itself, so the engine reads it here and
// revokes an unspent grant when it no longer does. It returns the grant's status after the
// check ("canceled" for a revoked grant, which the next request for the same identity
// replaces); an error authorizes nothing: the change system cannot be asked, or it no
// longer allows a grant somebody already spent, which cannot be revoked. Any other status,
// and a bridge boot has not bound to the engine yet, is answered as it came.
func (b *Bridge) StillHolds(ctx context.Context, tenant model.TenantID, ref, status string) (string, error) {
	b.credMu.Lock()
	proposer := b.LocalProposer
	b.credMu.Unlock()
	if status != Approved || proposer == nil {
		return status, nil
	}
	return proposer.StillHolds(ctx, tenant, ref)
}

// reusable reports whether an existing approval may satisfy a repeated actuation
// request. A PENDING approval is always reusable (a pending past its expiry reads as
// "expired", not "pending", via the engine's effective status). An APPROVED approval is
// reusable ONLY for the one-shot security gate (ReuseApproved) AND only within the
// time-box of its decision — so a human-approved enforcement grant is NOT permanent:
// after the window a re-enable opens a fresh request and needs fresh approval, honoring
// the time-box doctrine. A caller that asks for an unspent grant (ReuseUnspent) is also
// refused one a consumer already spent. Everything else (rejected/canceled/expired/
// unknown) is not reusable → a fresh request is opened.
func (b *Bridge) Reusable(cred ServiceCred, v ApprovalView, mode Reuse) bool {
	switch v.Status {
	case Pending:
		return true
	case Approved:
		return mode != ReuseNone && (mode != ReuseUnspent || !v.Consumed) && b.withinGrant(v.DecidedAt, cred.ExpiresIn)
	default:
		return false
	}
}

// withinGrant reports whether an approval decided at decidedAt is still inside its
// reuse window (windowSecs after the decision). It fails closed: an unparseable or
// missing timestamp, or a non-positive window, is NOT within grant (do not reuse).
func (b *Bridge) withinGrant(decidedAt string, windowSecs int64) bool {
	if windowSecs <= 0 {
		return false
	}
	ts, err := model.ParseTimestamp(decidedAt)
	if err != nil {
		return false
	}
	return b.Clock().Before(ts.Time().Add(time.Duration(windowSecs) * time.Second))
}

// recordedAs reports whether the engine's record of caller, whose own request opens an approval,
// already names asker. When it cannot tell whether they are the same account, it does not: the
// request then says who asked.
func recordedAs(caller auth.Principal, asker string) bool {
	if caller.UserID.IsZero() {
		return false
	}
	distinct, verdict := auth.TwoDistinctPeople(auth.PersonRefOf(caller), auth.PersonRefFromActor(asker), auth.RefuseWhenUndetermined)
	return !distinct && verdict != auth.PersonUndetermined
}

// createApproval POSTs a new pending approval as the service principal (write-tier),
// time-boxed. Governance self-audits the create to the action→human ledger.
func (b *Bridge) createApproval(ctx context.Context, cred ServiceCred, action, subjectKind, encodedSubjectRef, words, asker string, change Change) (ref, status string, err error) {
	review := governance.ApprovalReviewFrom(ctx)
	// A service token cannot attest to a session, to the person who makes the request, or to the
	// one behind it (governance.WithRequestPerson): separation of duty and their policies would
	// not know them. Those proposals use the engine port. So does a classified change: the class
	// is the engine's finding, never what a token sends. While that port is not bound they are
	// refused: the token would open an approval that anyone, its requester too, may grant.
	caller, _ := api.RequestPrincipal(ctx)
	engine := change.SessionRef != "" || change.Class != "" || governance.RequestPerson(ctx) != "" || !caller.Person().IsZero()
	if (b.localDefault || engine) && b.LocalProposer != nil {
		said := asker
		// The engine records these itself: the session that asks, with who launched it, the
		// person whose own request opened the approval and the one it verified behind it.
		if change.SessionRef != "" || recordedAs(caller, asker) ||
			governance.RecordedLauncher(change.SessionRef, change.Class, change.LaunchedBy, governance.RequestPerson(ctx)) == asker {
			said = ""
		}
		out, err := b.LocalProposer.Request(ctx, cred.Tenant, auth.Principal{SessionIdentity: change.SessionRef}, governance.ApprovalRequest{SessionRef: change.SessionRef, Action: action, SubjectKind: subjectKind, SubjectRef: encodedSubjectRef, Reason: approvalWords(words, said), Review: review, ExpiresInSeconds: cred.ExpiresIn, EscalateInSeconds: cred.EscalateIn, LaunchedBy: change.LaunchedBy, ChangeClass: change.Class, ChangePaths: change.Paths})
		return out.ID, out.Status, err
	}
	if engine {
		return "", "", errBridgeUnavailable
	}
	body := map[string]any{
		"session_ref":  change.SessionRef,
		"subject_kind": subjectKind,
		"subject_ref":  encodedSubjectRef,
		"action":       action,
		// The service opens this one, so only its words can say who asked.
		"reason": approvalWords(words, asker),
	}
	if review != nil {
		body["review"] = review
	}
	if cred.ExpiresIn > 0 {
		body["expires_in_seconds"] = cred.ExpiresIn
	}
	if cred.EscalateIn > 0 {
		body["escalate_in_seconds"] = cred.EscalateIn
	}
	code, raw := b.Do(ctx, cred, http.MethodPost, "/v1/m/governance/approvals", body)
	if code == 0 {
		return "", "", errBridgeUnavailable
	}
	if code != http.StatusCreated {
		return "", "", fmt.Errorf("approval-bridge: governance approval create failed (%d)", code)
	}
	var dto struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if jerr := json.Unmarshal(raw, &dto); jerr != nil || dto.ID == "" {
		return "", "", fmt.Errorf("approval-bridge: malformed create response")
	}
	return dto.ID, dto.Status, nil
}

// findReusable scans for an existing approval that may satisfy this actuation. PENDING
// is always scanned (a small, bounded set of open requests). APPROVED is scanned only
// for the one-shot security gate (ReuseApproved) and only within the grant time-box, so
// a stale approved grant is skipped and a fresh approval is required. With ReuseUnspent a
// spent grant is skipped the same way, and so is, in every mode, an approval opened for
// another change or for another person: neither hides the one behind it.
func (b *Bridge) FindReusable(ctx context.Context, cred ServiceCred, action, subjectKind, encodedSubjectRef string, mode Reuse, change Change) (ref string, v ApprovalView, err error) {
	opened := func(v ApprovalView) bool { return v.answers(ctx, change) }
	if foundRef, found, view, serr := b.scan(ctx, cred, action, subjectKind, encodedSubjectRef, Pending, 0, false, opened); serr != nil {
		return "", ApprovalView{}, serr
	} else if found {
		return foundRef, view, nil
	}
	if mode != ReuseNone {
		if foundRef, found, view, serr := b.scan(ctx, cred, action, subjectKind, encodedSubjectRef, Approved, cred.ExpiresIn, mode == ReuseUnspent, opened); serr != nil {
			return "", ApprovalView{}, serr
		} else if found {
			return foundRef, view, nil
		}
	}
	return "", ApprovalView{}, nil
}

// scanForApproval pages the approvals list filtered by (status, action) and returns the
// FIRST one whose subject_kind and stored subject_ref match this identity (and, when
// freshWindowSecs > 0, was decided within that window). It re-checks the EFFECTIVE
// status equals what was asked, so a stored-pending request already past its expiry is
// never reused as if it were live. skipSpent also passes over an approval a consumer
// already spent. It sees everyone's approvals: break-glass asks it whether anyone canceled
// the same call. A tool request is looked up through the engine's approval service, as
// engineHolds reads it.
func (b *Bridge) ScanForApproval(ctx context.Context, cred ServiceCred, action, subjectKind, encodedSubjectRef, wantStatus string, freshWindowSecs int64, skipSpent bool) (ref string, found bool, v ApprovalView, err error) {
	return b.scan(ctx, cred, action, subjectKind, encodedSubjectRef, wantStatus, freshWindowSecs, skipSpent, nil)
}

// scan is ScanForApproval that passes over what accept refuses; nil accepts everything.
func (b *Bridge) scan(ctx context.Context, cred ServiceCred, action, subjectKind, encodedSubjectRef, wantStatus string, freshWindowSecs int64, skipSpent bool, accept func(ApprovalView) bool) (ref string, found bool, v ApprovalView, err error) {
	match := func(v ApprovalView) bool {
		return v.Status == wantStatus && v.SubjectKind == subjectKind && v.SubjectRef == encodedSubjectRef &&
			(freshWindowSecs <= 0 || b.withinGrant(v.DecidedAt, freshWindowSecs)) && // an approved grant outside its time-box is not reusable
			(!skipSpent || !v.Consumed) && (accept == nil || accept(v))
	}
	if b.LocalProposer != nil && (b.localDefault || governance.IsSessionToolRequest(action, subjectKind)) {
		cursor := ""
		for {
			items, page, err := b.LocalProposer.List(ctx, cred.Tenant, action, wantStatus, cursor)
			if err != nil {
				return "", false, ApprovalView{}, err
			}
			for _, it := range items {
				if v := viewOf(it); match(v) {
					return it.ID, true, v, nil
				}
			}
			if !page.HasMore || page.Cursor == "" {
				return "", false, ApprovalView{}, nil
			}
			if page.Cursor == cursor {
				return "", false, ApprovalView{}, errors.New("approval cursor did not advance")
			}
			cursor = page.Cursor
		}
	}
	cursor := ""
	for {
		path := "/v1/m/governance/approvals?status=" + url.QueryEscape(wantStatus) +
			"&action=" + url.QueryEscape(action) + "&limit=200"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		code, raw := b.Do(ctx, cred, http.MethodGet, path, nil)
		if code == 0 {
			return "", false, ApprovalView{}, errBridgeUnavailable
		}
		if code != http.StatusOK {
			return "", false, ApprovalView{}, fmt.Errorf("approval-bridge: governance list failed (%d)", code)
		}
		var resp struct {
			Items   []governance.Approval `json:"items"`
			Cursor  string                `json:"cursor"`
			HasMore bool                  `json:"has_more"`
		}
		if jerr := json.Unmarshal(raw, &resp); jerr != nil {
			return "", false, ApprovalView{}, fmt.Errorf("approval-bridge: malformed list response: %w", jerr)
		}
		for _, it := range resp.Items {
			if v := viewOf(it); match(v) {
				return it.ID, true, v, nil
			}
		}
		if !resp.HasMore || resp.Cursor == "" {
			return "", false, ApprovalView{}, nil
		}
		cursor = resp.Cursor
	}
}

// do performs one in-process governed API call as the tenant's SERVICE principal — the
// full authenticate → tenant → authorize → handler → audit chain, exactly as an
// external caller would, with zero new code path in governance (the OUTBOUND mirror of
// hitl.go's apiDecider). A nil handler (boot race) returns status 0, which every caller
// treats as unavailable → deny.
func (b *Bridge) Do(ctx context.Context, cred ServiceCred, method, path string, body any) (int, []byte) {
	h := b.currentHandler()
	if h == nil {
		return 0, nil
	}
	var rdr io.Reader = http.NoBody
	if body != nil {
		bs, err := json.Marshal(body)
		if err != nil {
			return 0, nil
		}
		rdr = bytes.NewReader(bs)
	}
	req, err := http.NewRequestWithContext(loopback.Context(ctx), method, path, rdr)
	if err != nil {
		return 0, nil
	}
	req.Header.Set("Authorization", "Bearer "+cred.Token)
	req.Header.Set("X-Olivares-Tenant", cred.TenantStr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := loopback.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Status, rec.Body.Bytes()
}

func (b *Bridge) memoGet(key string) string {
	b.memoMu.Lock()
	defer b.memoMu.Unlock()
	return b.memo[key]
}

func (b *Bridge) memoSet(key, ref string) {
	b.memoMu.Lock()
	b.memo[key] = ref
	b.memoMu.Unlock()
}

func (b *Bridge) memoDel(key string) {
	b.memoMu.Lock()
	delete(b.memo, key)
	b.memoMu.Unlock()
}

// --- encoding helpers -------------------------------------------------------------

// maxSubjectRefChars mirrors the engine's subject_ref bound (governance maxNoteLen): a
// longer subject_ref is rejected (400). The bridge clamps to it so a long subject can
// never turn a governed open into an unexpected deny.
const maxSubjectRefChars = 4096

// EncodeSubjectRef binds the plan hash into the subject reference. With no plan hash
// (the security posture gate) the subject is stored verbatim. The result is clamped to
// the engine's subject_ref bound, ALWAYS preserving the load-bearing plan-binding
// suffix (the raw subject is what gets truncated), so a long subject becomes a stored,
// plan-bound approval rather than a 400.
func EncodeSubjectRef(subjectRef, planHash string) string {
	if planHash == "" {
		return ClampStr(subjectRef, maxSubjectRefChars)
	}
	budget := maxSubjectRefChars - len(PlanBindingMarker) - len(planHash)
	if budget < 0 {
		budget = 0
	}
	return ClampStr(subjectRef, budget) + PlanBindingMarker + planHash
}

// decodePlanHash recovers the plan hash an approval was bound to (empty when the
// subject carries no binding). It reads the LAST marker, so the appended hash is
// unambiguous regardless of the subject's own content.
func DecodePlanHash(encoded string) string {
	if i := strings.LastIndex(encoded, PlanBindingMarker); i >= 0 {
		return encoded[i+len(PlanBindingMarker):]
	}
	return ""
}

// idemKey is the in-process idempotency identity for an actuation. The \x1f separators
// cannot appear in any of the parts (tenant id, action, kind, encoded subject), so the
// key is unambiguous.
func idemKey(tenant model.TenantID, action, subjectKind, encodedSubjectRef string) string {
	return tenant.String() + "\x1f" + action + "\x1f" + subjectKind + "\x1f" + encodedSubjectRef
}

// approvalWords is what the approver reads: the words of whoever asks. The action, the
// subject and the plan it is bound to are fields of the request, so they are not repeated
// here, and a request without words is named by its action. asker is who asked for the
// actuation, said on a last line of its own only when the request has no field for them.
// Bounded to the engine's note limit. No part is a secret.
func approvalWords(words, asker string) string {
	words = strings.TrimSpace(words)
	if asker == "" {
		return ClampStr(words, maxReasonChars)
	}
	line := ClampStr("Asked by "+asker, maxReasonChars)
	if words == "" || len(line)+1 >= maxReasonChars {
		return line
	}
	return ClampStr(words, maxReasonChars-len(line)-1) + "\n" + line
}

// ClampStr truncates s to at most maxLen bytes, backing off to a valid UTF-8 boundary.
func ClampStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	for maxLen > 0 && !utf8.RuneStart(s[maxLen]) {
		maxLen--
	}
	return s[:maxLen]
}

// --- status mapping (every non-approved value is a DENY) --------------------------

// BreakGlass maps to each module's StatusApproved: the actuation may proceed, and
// the "breakglass:" reference the module persists (plus the engine-side use trail,
// ledger event and finding) keeps the emergency authorization permanently
// distinguishable from a quorum approval. The module seams stay untouched. The
// licensed build maps the deploy, orchestration and security gates the same way
// (deploy_enterprise.go, orchestration_enterprise.go, security_enterprise.go).

// --- the ApprovalGate adapters ----------------------------------------------------
//
// Each module declares its OWN ApprovalGate/ApprovalRequest/GateDecision types (the
// decoupling convention); a single Go value cannot satisfy several distinct interfaces,
// so the bridge exposes one thin adapter per seam, all delegating to the shared core. The
// licensed build adds SecurityGate (security_enterprise.go), DeployGate (deploy_enterprise.go),
// OrchestrationGate (orchestration_enterprise.go) and VoiceGate (voice.go): the Community
// export withholds the security, deploy, orchestration and voice modules.

// --- keyedMutex -------------------------------------------------------------------

// keyedMutex serializes work per key while letting unrelated keys run concurrently. It
// never reclaims a key's mutex; the key space here is the (low-frequency) set of
// distinct actuation identities, so the map stays small.
type keyedMutex struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

func (k *keyedMutex) lock(key string) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[string]*sync.Mutex{}
	}
	mu, ok := k.m[key]
	if !ok {
		mu = &sync.Mutex{}
		k.m[key] = mu
	}
	k.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// ObserveScoped verifies the original question without spending any authority.
func (b *Bridge) ObserveScoped(ctx context.Context, tenant model.TenantID, ref, planHash, action, kind, subject string) (string, string, error) {
	cred, ok := b.Cred(tenant)
	if !ok {
		return NoGate, "", nil
	}
	v, err := b.ReadApproval(ctx, cred, ref)
	if err != nil {
		return "", "", err
	}
	if v.Action != action || v.SubjectKind != kind || v.SubjectRef != EncodeSubjectRef(subject, planHash) {
		return Expired, "", nil
	}
	return v.Status, v.BoundHash, nil
}

// refuseTenant is the tenant parser of a bridge built without one (NewWithCreds): it
// refuses every request tenant, so the admin and erase gates deny instead of guessing.
func refuseTenant(field, _ string) (model.TenantID, bool, error) {
	return "", false, fmt.Errorf("%s: no tenant parser configured", field)
}
