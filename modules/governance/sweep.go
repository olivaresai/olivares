// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// Sweep bounds: a batch is one bounded transaction; the iteration cap keeps a
// single sweep call from running unboundedly. A sweep is the explicit, tenant-
// scoped materialization of lazy expiry/escalation — a module cannot enumerate
// tenants for a background guarantee (docs/contracts), so the composition
// root runs it for each tenant it serves (BackgroundSweepRunner) and an operator can
// ask for one.
const (
	maxSweepBatch      = 200
	maxSweepIterations = 50
)

// Finding kinds emitted by the sweep (delivered to outputs).
const (
	findingEscalated = "governance_approval_escalated"
	findingExpired   = "governance_approval_expired"
)

// sweepReport summarizes what a sweep materialized for the tenant.
type sweepReport struct {
	Scanned   int  `json:"scanned"`
	Escalated int  `json:"escalated"`
	Expired   int  `json:"expired"`
	More      bool `json:"more"` // true if pending requests remain unscanned (re-run the sweep)
	// break-glass grants whose lapsed expiry this sweep materialized.
	BreakGlassExpired int `json:"breakglass_expired"`
	GrantsExpired     int `json:"grants_expired"`
	GrantReminders    int `json:"grant_reminders"`
}

// ApprovalSweepReport is sweepReport for the engine's own runs of the sweep.
type ApprovalSweepReport = sweepReport

// pendingFinding is a finding collected during a sweep transaction and emitted
// only AFTER it commits (so a rolled-back transition never signals).
type pendingFinding struct {
	kind     string
	approval string
	action   string
	severity sdkmodel.Severity
	// title replaces the kind's own sentence.
	title string
}

// handleSweep materializes expiry and escalation for the tenant's pending
// approvals. Admin-tier and self-audited. Idempotent: escalation is gated on a
// persisted escalated_at marker, so a repeated sweep cannot double-emit the
// escalation finding; an already-expired request leaves the pending set and is not
// revisited. Findings and expiration resolutions are emitted only after each
// batch commits.
func (m *Module) handleSweep(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	report, err := m.sweepApprovals(r.Context(), mc)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// SweepTenant is the sweep of one tenant as the engine runs it by itself.
func (m *Module) SweepTenant(ctx context.Context, tenant model.TenantID) (ApprovalSweepReport, error) {
	if m == nil || m.data == nil {
		return ApprovalSweepReport{}, errors.New("governance: approval sweep requires module data")
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return ApprovalSweepReport{}, errors.New("governance: approval sweep requires a business tenant")
	}
	op, err := auth.NewSystemOperator("governance:approval-escalation-sweep", "scheduled approval sweep")
	if err != nil {
		return ApprovalSweepReport{}, err
	}
	return m.sweepApprovals(ctx, api.ModuleContext{Tenant: tenant, Principal: op, Data: tenantScopedData{data: m.data, tenant: tenant}})
}

// sweepApprovals is the one sweep of mc's tenant, asked for or scheduled.
func (m *Module) sweepApprovals(ctx context.Context, mc api.ModuleContext) (ApprovalSweepReport, error) {
	defer m.lockTenantSweep(mc.Tenant)()
	// An unanswered request that names a fallback group asks it first. Whatever comes of
	// that, the ordinary escalation below still runs.
	report := ApprovalSweepReport{Escalated: m.askFallbackGroups(ctx, mc)}
	cursor := ""
	for it := 0; it < maxSweepIterations; it++ {
		var (
			batch       []pendingFinding
			resolutions []approvalDTO
			nextCur     string
			more        bool
			batchN      int
			escN        int
			expN        int
		)
		err := mc.Data.Mutate(ctx, func(sc store.Scope) error {
			repo, err := sc.Ext(approvalKind)
			if err != nil {
				return err
			}
			q := model.Query{Filters: []model.Filter{eq(colStatus, statusPending)}, Limit: maxSweepBatch, Cursor: cursor}
			recs, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			now := m.clock.Now()
			pols, err := loadApprovalPolicies(ctx, sc)
			if err != nil {
				return err
			}
			for _, rec := range recs {
				pols, err := m.approvalPolicyLookup(ctx, sc, pols)(rec)
				if err != nil {
					return err
				}
				batchN++
				// Expiry strictly takes precedence over escalation.
				if exp, ok := tsValue(rec, colExpiresAt); ok && !now.Before(exp) {
					rec[colStatus] = statusExpired
					rec[colDecidedAt] = now.String()
					updated, err := repo.Update(ctx, rec)
					if err != nil {
						if isConflict(err) {
							continue // raced with a decision/cancel; a later sweep revisits it
						}
						return err
					}
					id := updated.String(model.ColID)
					action := updated.String(colAction)
					batch = append(batch, pendingFinding{kind: findingExpired, approval: id, action: action, severity: sdkmodel.SeverityMedium})
					resolutions = append(resolutions, toApprovalDTO(updated, now, liveRiskTier(pols, updated)))
					expN++
					continue
				}
				if esc, ok := tsValue(rec, colEscalateAt); ok && !now.Before(esc) && rec.String(colEscalatedAt) == "" {
					rec[colEscalatedAt] = now.String()
					updated, err := repo.Update(ctx, rec)
					if err != nil {
						if isConflict(err) {
							continue // raced with a decision/cancel; a later sweep revisits it
						}
						return err
					}
					id := updated.String(model.ColID)
					action := updated.String(colAction)
					batch = append(batch, pendingFinding{kind: findingEscalated, approval: id, action: action, severity: sdkmodel.SeverityHigh, title: m.escalationTitle(updated)})
					escN++
				}
			}
			nextCur, more = page.Cursor, page.HasMore
			if expN+escN > 0 { // a sweep that found nothing to do is not an event
				return auditEvent(ctx, sc, mc, "governance.approval.sweep", approvalKind, "", map[string]any{
					"scanned": batchN, "escalated": escN, "expired": expN,
				})
			}
			return nil
		})
		if err != nil {
			return report, err
		}
		for _, f := range batch { // emit AFTER the batch commit
			m.emitApprovalFinding(ctx, mc.Tenant, f)
		}
		for _, out := range resolutions { // emit AFTER the batch commit
			m.emitApprovalResolved(ctx, mc.Tenant, out)
		}
		report.Scanned += batchN
		report.Escalated += escN
		report.Expired += expN
		if !more || nextCur == "" {
			report.More = false
			break
		}
		cursor = nextCur
		if it == maxSweepIterations-1 {
			report.More = true // bounded this call; the operator re-runs to continue
		}
	}
	// materialize break-glass expiry too. The set of stored-active grants is
	// tiny (activation enforces one at a time), so a single bounded pass suffices.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/approvals/sweep", nil)
	if err != nil {
		return report, err
	}
	if report.BreakGlassExpired, err = m.sweepBreakGlass(&discardedResponse{}, req, mc); err != nil {
		return report, err
	}
	grants, err := m.SweepGrantExpiry(ctx, mc.Tenant)
	if err != nil {
		return report, err
	}
	report.GrantsExpired, report.GrantReminders = grants.Expired, grants.Reminders
	return report, nil
}

// lockTenantSweep makes the sweeps of one tenant take turns in this process.
func (m *Module) lockTenantSweep(tenant model.TenantID) func() {
	v, _ := m.sweepLocks.LoadOrStore(tenant, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// discardedResponse is the response sweepBreakGlass writes its error to; the sweep reads the
// error it returns, and answers once.
type discardedResponse struct{ header http.Header }

func (r *discardedResponse) Header() http.Header {
	if r.header == nil {
		r.header = http.Header{}
	}
	return r.header
}
func (*discardedResponse) Write(p []byte) (int, error) { return len(p), nil }
func (*discardedResponse) WriteHeader(int)             {}

// tenantScopedData is one tenant's view of the module's data, for the sweep the engine runs.
type tenantScopedData struct {
	data   api.ModuleData
	tenant model.TenantID
}

var _ api.ScopedData = tenantScopedData{}

func (d tenantScopedData) View(ctx context.Context, fn func(store.Scope) error) error {
	return d.data.View(ctx, d.tenant, fn)
}

func (d tenantScopedData) Mutate(ctx context.Context, fn func(store.Scope) error) error {
	return d.data.Mutate(ctx, d.tenant, fn)
}

func (d tenantScopedData) Export(context.Context, func(store.ExportScope) error) error {
	return errors.New("governance: export is not supported in tenant sweep scope")
}

// emitApprovalFinding publishes an approval escalation/expiry finding. The action
// is hashed into DetailHash (it is operator-supplied free-ish text); the title is a
// non-sensitive sentence, which names the fallback group when one was to be asked, and
// the approval id rides SubjectRef (docs/SECURITY-HARDENING.md).
func (m *Module) emitApprovalFinding(ctx context.Context, tenant model.TenantID, f pendingFinding) {
	if m.host == nil {
		return
	}
	title := "Approval request escalated — awaiting a decision past its escalation window"
	if f.kind == findingExpired {
		title = "Approval request expired without a decision"
	}
	detail := f.kind + "|" + f.approval + "|" + f.action
	if f.title != "" {
		title = f.title
		detail += "|" + f.title
	}
	sum := sha256.Sum256([]byte(detail))
	finding := sdkmodel.FindingReport{
		Kind:        f.kind,
		Severity:    f.severity,
		SubjectKind: "approval",
		SubjectRef:  f.approval,
		Title:       title,
		DetailHash:  hex.EncodeToString(sum[:]),
		OccurredAt:  m.clock.Now().Time(),
	}
	if err := m.host.Publish(ctx, event.FromObservation(tenant.String(), Name, finding)); err != nil {
		m.debugf("governance: emit approval finding failed", "err", err)
	}
}
