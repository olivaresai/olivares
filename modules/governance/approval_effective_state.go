// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// approvalScanBatch is how many rows a page scans at once past the first: rows are skipped, so a
// one-item page must not read one row at a time. A decided_since scan continues by time, and one
// moment can hold a whole sweep's rows, so it takes the store's largest page.
const (
	approvalScanBatch        = 200
	approvalScanBatchDecided = 1000
)

// The native cursor is retained after the last matching row. Filling the page
// and looking ahead keep Limit/HasMore truthful even across skipped lazy expiry and
// across the requests keep refuses: what the caller may not read takes no place on the
// page and is not counted as more. keep is nil for the engine, which reads every row.
// Callers use the repository's default id ordering or decided_at, newest first, within
// one View. The second has no native cursor, so the scan continues from the last
// decision time read, and its page carries has_more without a cursor, as before.
func listEffectiveApprovals(ctx context.Context, repo store.GenericRepo, q model.Query, status string, now model.Timestamp, lookup func(model.Record) ([]model.Policy, error), keep func(model.Record, []model.Policy) (bool, error)) ([]model.Record, model.Page, error) {
	if status != "" && status != statusExpired {
		q.Filters = append(q.Filters, eq(colStatus, status))
	}
	if status == statusPending {
		q.Filters = append(q.Filters, model.Filter{Column: colExpiresAt, Op: model.OpUnsetOrGt, Value: now.String()})
	}
	derived := status == statusExpired || status == statusApproved
	rows, page, err := repo.List(ctx, q)
	if err != nil || !derived && keep == nil {
		return rows, page, err
	}
	byTime, filters := len(q.Sort) > 0, q.Filters
	limit := len(rows) // The repository has normalized the requested/default/max limit.
	out := make([]model.Record, 0, limit)
	cursor := ""
	seen := map[string]bool{} // rows already read (byTime): one decision time can span two batches
	for {
		fresh := false
		for i, rec := range rows {
			if byTime {
				if seen[rec.String(model.ColID)] {
					continue
				}
				seen[rec.String(model.ColID)], fresh = true, true
			}
			policies, err := lookup(rec)
			if err != nil {
				return nil, model.Page{}, err
			}
			if derived && approvalGrantStatus(rec, now, liveRiskTier(policies, rec)) != status {
				continue
			}
			if keep != nil {
				if ok, err := keep(rec, policies); err != nil {
					return nil, model.Page{}, err
				} else if !ok {
					continue
				}
			}
			if len(out) == limit {
				return out, model.Page{Cursor: cursor, HasMore: true}, nil
			}
			out = append(out, rec)
			if len(out) == limit && !byTime {
				if i == len(rows)-1 {
					cursor = page.Cursor
				} else {
					// Obtain a native cursor at the matching page boundary. A
					// fixed scan batch may contain more matches than this page.
					prefix := q
					prefix.Limit = i + 1
					_, boundary, err := repo.List(ctx, prefix)
					if err != nil {
						return nil, model.Page{}, err
					}
					cursor = boundary.Cursor
				}
			}
		}
		if !page.HasMore {
			return out, model.Page{}, nil
		}
		if byTime {
			if !fresh || limit == 0 {
				return nil, model.Page{}, errors.New("approval list has too many requests decided at one moment")
			}
			last := rows[len(rows)-1].String(colDecidedAt)
			q.Filters = append(filters[:len(filters):len(filters)], model.Filter{Column: colDecidedAt, Op: model.OpLte, Value: last})
			q.Limit = approvalScanBatchDecided
		} else {
			if page.Cursor == "" || limit == 0 {
				return nil, model.Page{}, errors.New("approval list has no keyset continuation")
			}
			q.Cursor = page.Cursor
			q.Limit = max(limit, approvalScanBatch) // Scan skipped rows in batches, even for a one-item page.
		}
		rows, page, err = repo.List(ctx, q)
		if err != nil {
			return nil, model.Page{}, err
		}
	}
}

// A wait deadline withdraws its still-pending request as expired, including when
// that deadline precedes the request TTL. Natural expiry uses the same transition.
// The terminal denial and its bounded reason commit with the row and audit. A
// racing human decision stays terminal, and its original review facts stay intact.
func (a *EngineApprovals) persistWaitExpiry(ctx context.Context, tenant model.TenantID, ref string, deadline bool) (Approval, error) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	data, mc, err := a.scope(tenant)
	if err != nil {
		return Approval{}, err
	}
	reason := "approval request expired without a decision"
	if deadline {
		reason = "approval wait deadline reached without a decision"
	}
	var out Approval
	changed := false
	transition := func(sc store.Scope) error {
		changed = false
		repo, err := sc.Ext(approvalKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(cleanup, model.ID(ref))
		if err != nil {
			return err
		}
		now := a.module.clock.Now()
		policies, err := a.module.approvalPolicies(cleanup, sc, approvalPolicySubject(rec))
		if err != nil {
			return err
		}
		out = toApprovalDTO(rec, now, liveRiskTier(policies, rec))
		if rec.String(colStatus) != statusPending || (!deadline && out.Status != statusExpired) {
			return nil
		}
		rec[colStatus], rec[colDecidedAt] = statusExpired, now.String()
		rec, err = repo.Update(cleanup, rec)
		if err != nil {
			return err
		}
		if err = auditEvent(cleanup, sc, mc, "governance.approval.expire", approvalKind, model.ID(ref), map[string]any{"decision": "deny", "reason": reason}); err != nil {
			return err
		}
		out = toApprovalDTO(rec, now, liveRiskTier(policies, rec))
		changed = true
		return nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		err = data.Mutate(cleanup, transition)
		if err == nil || cleanup.Err() != nil || errors.Is(err, store.ErrCommitOutcomeUnknown) {
			break
		}
		// A determinate rollback may recover within this same bounded expiry
		// budget. Re-read under the writer fence; never switch it to Cancel.
	}
	if err == nil && changed {
		a.module.emitApprovalResolved(cleanup, tenant, out)
		a.module.emitApprovalFinding(cleanup, tenant, pendingFinding{kind: findingExpired, approval: out.ID, action: out.Action, severity: sdkmodel.SeverityMedium})
	}
	return out, err
}
