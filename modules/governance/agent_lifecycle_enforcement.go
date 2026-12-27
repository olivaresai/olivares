// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/connectors/identitysource"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// nhilifecycle_sweep.go — the staleness/expiry enforcement sweep, the NHI posture
// surface, the PEP enforcement query and the event-driven lifecycle trigger.
//
// Like the approval sweep, expiry/staleness is materialized by an EXPLICIT,
// tenant-scoped sweep (operator- or cron-triggered) — a module cannot enumerate
// tenants for a background guarantee (docs/contracts). Safety never
// depends on the sweep running: the enforcement state it materializes is what the
// PEP consults; the sweep also ensures a lifecycle row exists for every roster NHI
// (posture coverage) and emits the alert/block findings the notify rail delivers.

// pendingNHIFinding is a finding collected inside the sweep transaction and emitted
// only AFTER it commits (so a rolled-back transition never signals).
type pendingNHIFinding struct {
	kind     string
	ref      string
	severity sdkmodel.Severity
	title    string
}

// --- enforcement query (the PEP risk-conditional deny) -----------------------

// NHIEnforcement reports whether the NHI with the given external_id is currently
// blocked (stale-escalated, CRITICAL-stale, quarantined or offboarded) and a non-secret reason.
// It is the seam the deny-closed PEP consults: a blocked NHI denies every governed
// action by that identity (the offboarding cascade). Deny is materialized state, but
// the verdict is read live — never a stale snapshot. A missing row is NOT blocked
// (default-open for an unmanaged NHI keeps day-1 operations working).
func (m *Module) NHIEnforcement(ctx context.Context, tenant model.TenantID, identityRef string) (blocked bool, reason string, err error) {
	if m.data == nil || strings.TrimSpace(identityRef) == "" {
		return false, "", nil
	}
	err = m.data.View(ctx, tenant, func(sc store.Scope) error {
		repo, e := sc.Ext(nhiLifecycleKind)
		if e != nil {
			return e
		}
		rec, ok, e := findOne(ctx, repo, eq(colNHIIdentityRef, identityRef))
		if e != nil || !ok {
			return e
		}
		blocked, reason = isBlocked(rec), blockReason(rec)
		return nil
	})
	return blocked, reason, err
}

// isBlocked and isRetired read a lifecycle row; a nil row says neither. A block may be the
// work of the staleness check. A retirement, soft or final, is a decision of people.
//
// A quarantine blocks whatever the enforcement column says: a server of an earlier release that
// shares the database writes that column and knows nothing of the quarantine.
func isBlocked(rec model.Record) bool {
	return rec != nil && (rec.String(colNHIEnforce) == enforceBlocked || quarantineOf(rec) != "")
}

func isRetired(rec model.Record) bool {
	return rec != nil && rec.String(colNHIOffboard) != offboardNone
}

// blockReason is why a row is blocked, "" when it is not. The quarantine of an identity that is
// not retired comes before what else blocks it: that is what a person has to lift.
func blockReason(rec model.Record) string {
	if !isBlocked(rec) {
		return ""
	}
	if why := quarantineOf(rec); why != "" && !isRetired(rec) {
		return why
	}
	if reason := rec.String(colNHIEnforceWhy); reason != "" {
		return reason
	}
	return "NHI blocked by lifecycle policy"
}

// NHIEnforcementForAgentRef resolves an agent (by its external ref) to the NHI it is
// bound to and reports that NHI's enforcement. It is the hooks-PEP join: a tool-call
// by an agent whose bound NHI is blocked is denied, and so is one by an agent that is
// itself a blocked identity of the lifecycle. Several agents may have the same ref;
// a block on the NHI of any of them holds. A firm attribution is the caller's
// responsibility (the agent ref hint is advisory until validated) — the method
// returns not-blocked when the agent or its binding cannot be resolved (default-open),
// so the PEP's own firm-identity gate remains the authority on attribution strength.
func (m *Module) NHIEnforcementForAgentRef(ctx context.Context, tenant model.TenantID, agentRef string) (blocked bool, reason string, err error) {
	if m.data == nil || strings.TrimSpace(agentRef) == "" {
		return false, "", nil
	}
	own, bound, err := m.agentLifecycle(ctx, tenant, agentRef)
	if err != nil {
		return false, "", err
	}
	for _, rec := range bound {
		if isBlocked(rec) {
			return true, blockReason(rec), nil
		}
	}
	if isBlocked(own) {
		return true, blockReason(own), nil
	}
	return false, "", nil
}

// AgentStopped is why nothing may act under the name agentRef any more, "" while it may. The
// agent, or an identity an agent record with that name is bound to, was retired or is
// quarantined, so it holds whatever a tenant chose about the blocks that the lifecycle sets
// by itself. It satisfies auth.AgentLifecycleChecker.
func (m *Module) AgentStopped(ctx context.Context, tenant model.TenantID, agentRef string) (why string, err error) {
	own, bound, err := m.agentLifecycle(ctx, tenant, agentRef)
	if err != nil {
		return "", err
	}
	return agentStop(own, bound), nil
}

// agentStop is AgentStopped for the rows that speak for an agent (lifecycleRowsOf). The words
// follow the agent's name. The retirement is named first: lifting the quarantine of a retired
// identity does not bring the agent back.
func agentStop(own model.Record, bound []model.Record) string {
	switch {
	case isRetired(own) || slices.ContainsFunc(bound, isRetired):
		return "is offboarded"
	case quarantineOf(own) != "" || slices.ContainsFunc(bound, func(rec model.Record) bool { return quarantineOf(rec) != "" }):
		return "is quarantined"
	}
	return ""
}

// agentLifecycle reads the lifecycle rows that speak for agentRef (lifecycleRowsOf). It reads
// with the engine's authority: the answer is about the agent, whoever's request it is asked in.
func (m *Module) agentLifecycle(ctx context.Context, tenant model.TenantID, agentRef string) (own model.Record, bound []model.Record, err error) {
	if m == nil || m.data == nil {
		return nil, nil, errAgentLifecycleUnavailable
	}
	if strings.TrimSpace(agentRef) == "" {
		return nil, nil, nil
	}
	err = engineAuthorityView{m.data}.View(ctx, tenant, func(sc store.Scope) error {
		own, bound, err = lifecycleRowsOf(ctx, sc, agentRef)
		return err
	})
	return own, bound, err
}

// lifecycleRowsOf reads the lifecycle rows that speak for agentRef: its own, which a
// registered agent has, and those of the identities that agents with the name agentRef
// are bound to. Missing rows are omitted (own is nil when absent).
func lifecycleRowsOf(ctx context.Context, sc store.Scope, agentRef string) (own model.Record, bound []model.Record, err error) {
	repo, err := sc.Ext(nhiLifecycleKind)
	if err != nil {
		return nil, nil, err
	}
	if own, _, err = findOne(ctx, repo, eq(colNHIIdentityRef, agentRef)); err != nil {
		return nil, nil, err
	}
	boundRefs, err := boundIdentityRefs(ctx, sc, agentRef)
	if err != nil {
		return own, nil, err
	}
	for _, ref := range boundRefs {
		if ref == "" || ref == agentRef {
			continue
		}
		rec, _, err := findOne(ctx, repo, eq(colNHIIdentityRef, ref))
		if err != nil {
			return own, nil, err
		}
		if rec != nil {
			bound = append(bound, rec)
		}
	}
	return own, bound, nil
}

// --- event-driven lifecycle trigger ------------------------------------------

// onLifecycleSignal reacts to an external identity-revocation finding (the CAEP
// session/credential-revoked signals the ssf connector emits, SubjectKind=identity,
// SubjectRef converging on the roster external_id). It is the event-driven half of
// lifecycle (deploy/pipeline/sunset is timer-only today; a hard external revoke is a
// real push signal): a revoked NHI is quarantined, and a revoked SPONSOR orphans the NHIs
// they sponsor. It ignores everything else — including the module's own nhi_* findings
// — so it never loops. Idempotent (state-change-guarded).
//
// The transmitter was answered 202 before this runs and does not send the event again: a write
// that fails is tried again (storeReaction), and the last error goes to the bus, which logs and
// counts it.
func (m *Module) onLifecycleSignal(ctx context.Context, e event.Event) error {
	if m.data == nil {
		return nil
	}
	f, ok := event.FindingOf(e)
	if !ok {
		return nil
	}
	if f.Kind != "caep_credential_revoked" && f.Kind != "caep_session_revoked" {
		return nil
	}
	tenant, ok := tenantOf(e.Tenant)
	if !ok {
		return nil
	}
	subject := strings.TrimSpace(f.SubjectRef)
	if subject == "" {
		return nil
	}
	if err := m.storeReaction(ctx, func() error { return m.applyLifecycleSignal(ctx, tenant, f.Kind, subject) }); err != nil {
		return fmt.Errorf("governance: %s of %q in tenant %s is not applied: %w", f.Kind, subject, tenant, err)
	}
	return nil
}

// applyLifecycleSignal makes one attempt, in one transaction, and reports what it stored. A row
// another writer changed or removed meanwhile does not hold the others back: they are stored,
// and the answer is store.ErrConflict, so that the next attempt reads that row again.
func (m *Module) applyLifecycleSignal(ctx context.Context, tenant model.TenantID, kind, subject string) error {
	var (
		emit  []pendingNHIFinding
		moved bool
	)
	err := m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
		emit, moved = nil, false // the store may run this twice
		repo, err := sc.Ext(nhiLifecycleKind)
		if err != nil {
			return err
		}
		// (a) the subject IS an NHI → external revoke ⇒ quarantine it.
		rec, found, err := revokedLifecycle(ctx, sc, repo, subject)
		if err != nil && !isConflict(err) {
			return err
		}
		moved = err != nil
		if found && rec.String(colNHIOffboard) != offboardFinal && quarantine(rec, quarantineRevokedOutside) {
			if _, err := repo.Update(ctx, rec); err != nil {
				if !isConflict(err) && !isNotFound(err) {
					return err
				}
				moved = true
			} else {
				_ = m.recordLifecycleEvent(ctx, sc, subject, "external_revoke", "connector:ssf", "", "CAEP "+kind)
				emit = append(emit, pendingNHIFinding{kind: "nhi_external_revoke_blocked", ref: subject, severity: sdkmodel.SeverityHigh,
					title: "NHI blocked on external credential/session revocation (CAEP)"})
			}
		}
		// (b) the subject is a SPONSOR of managed NHIs → orphan them.
		sponsored, err := listAll(ctx, repo, eq(colNHISponsorRef, subject))
		if err != nil {
			return err
		}
		for _, rec := range sponsored {
			if rec.Bool(colNHIOrphaned) {
				continue
			}
			ref := rec.String(colNHIIdentityRef)
			rec[colNHIOrphaned] = true
			if _, err := repo.Update(ctx, rec); err != nil {
				if isConflict(err) || isNotFound(err) {
					moved = true
					continue
				}
				return err
			}
			_ = m.recordLifecycleEvent(ctx, sc, ref, "orphaned", "connector:ssf", "", "sponsor "+subject+" revoked (CAEP)")
			emit = append(emit, pendingNHIFinding{kind: "nhi_orphaned", ref: ref, severity: sdkmodel.SeverityHigh,
				title: "NHI orphaned — its human sponsor's credential/session was revoked (CAEP)"})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range emit {
		m.emitNHIFinding(ctx, tenant, f.kind, f.ref, f.severity, f.title)
	}
	if moved {
		return store.ErrConflict
	}
	return nil
}

// revokedLifecycle is the lifecycle row of the NHI that an outside revocation names. An NHI that
// only the roster knows gets its row here: no check may have run since the roster brought it, and
// the revocation is not sent again. A person has no such row, and neither has an unknown subject.
// The answer is store.ErrConflict when another writer got in the way of that row.
func revokedLifecycle(ctx context.Context, sc store.Scope, repo store.GenericRepo, subject string) (model.Record, bool, error) {
	rec, found, err := findOne(ctx, repo, eq(colNHIIdentityRef, subject))
	if err != nil || found {
		return rec, found, err
	}
	id, known, err := identityByExternalID(ctx, sc, subject)
	if err != nil || !known {
		return nil, false, err
	}
	if kind, _ := id.Metadata["principal_type"].(string); kind != string(identitysource.PrincipalNHI) {
		return nil, false, nil
	}
	_, rec, err = foLifecycle(ctx, sc, subject)
	if isNotFound(err) || (err == nil && rec == nil) {
		err = store.ErrConflict // another writer has the row: the next attempt reads it
	}
	return rec, err == nil, err
}

// --- finding emission + small helpers ----------------------------------------

// emitNHIFinding publishes an NHI lifecycle finding on the bus (the notify module
// routes nhi_* kinds to the output connectors with zero new wiring). Minimal
// data: a fixed non-sensitive title, the identity ref on SubjectRef, a hashed detail.
func (m *Module) emitNHIFinding(ctx context.Context, tenant model.TenantID, kind, ref string, sev sdkmodel.Severity, title string) {
	if m.host == nil {
		return
	}
	sum := sha256.Sum256([]byte(kind + "|" + ref + "|" + title))
	finding := sdkmodel.FindingReport{
		Kind:        kind,
		Severity:    sev,
		SubjectKind: "identity",
		SubjectRef:  ref,
		Title:       title,
		DetailHash:  hex.EncodeToString(sum[:]),
		OccurredAt:  m.clock.Now().Time(),
	}
	if err := m.host.Publish(ctx, event.FromObservation(tenant.String(), Name, finding)); err != nil {
		m.debugf("governance: emit nhi finding failed", "err", err)
	}
}

// firstNonEmpty returns the first non-blank string.
func firstNonEmpty(a, b string) string { //nolint:unused // used by enterprise overlay source-overlay/modules/governance/nhilifecycle_handlers.go
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// parseFlexibleTimestamp parses either the canonical fixed-width form or plain
// RFC3339 (what an operator types), returning a normalized model.Timestamp.
func parseFlexibleTimestamp(s string) (model.Timestamp, bool) { //nolint:unused // used by enterprise overlay source-overlay/modules/governance/nhilifecycle_handlers.go
	if ts, err := model.ParseTimestamp(s); err == nil {
		return ts, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return model.NewTimestamp(t), true
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return model.NewTimestamp(t), true
	}
	return model.Timestamp{}, false
}
