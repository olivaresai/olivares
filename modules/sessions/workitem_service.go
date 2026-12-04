// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type workData interface {
	View(context.Context, func(store.Scope) error) error
	Mutate(context.Context, func(store.Scope) error) error
}

type tenantWorkData struct {
	data   api.ModuleData
	tenant model.TenantID
}

func (d tenantWorkData) View(ctx context.Context, fn func(store.Scope) error) error {
	if sc, ok := protocolReplayScopeFromContext(ctx, d.tenant); ok {
		return fn(sc)
	}
	if d.data == nil {
		return store.ErrStoreUnavailable
	}
	return d.data.View(ctx, d.tenant, fn)
}

func (d tenantWorkData) Mutate(ctx context.Context, fn func(store.Scope) error) error {
	if sc, ok := protocolReplayScopeFromContext(ctx, d.tenant); ok {
		return fn(sc)
	}
	if d.data == nil {
		return store.ErrStoreUnavailable
	}
	return d.data.Mutate(ctx, d.tenant, fn)
}

func (m *Module) workData(tenant model.TenantID) workData {
	return tenantWorkData{data: m.Data, tenant: tenant}
}

func classifyWorkStoreError(err error) error {
	switch {
	case err == nil:
		return nil
	case asWorkError(err) != nil:
		return err
	case errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrUnknownEntity):
		return broken(http.StatusNotFound, "not_found")
	case errors.Is(err, store.ErrConflict):
		return broken(http.StatusConflict, "state_conflict")
	case errors.Is(err, store.ErrWorkspaceConfinement), errors.Is(err, store.ErrWorkspaceLineageRequired):
		return broken(http.StatusForbidden, "workspace_confined")
	// THESE FOUR ARE BROKEN, NOT UNKNOWN, and the distinction is the whole reason they
	// are named here instead of being left to the shared status in writeWorkError.
	//
	// First centralized only the STATUS for them and left code="internal_error"
	// and VerdictUnknown, on the grounds that inventing work vocabulary was not that
	// session's to do. The external contrast showed that was incoherent rather than
	// merely incomplete: VerdictUnknown means the observation could not be completed,
	// and the console picks its "could not look" screen off exactly that verdict
	// (web/src/features/work/api.ts:97-108). A withdrawn tenant or a cross-region
	// refusal is a KNOWN, deterministic decision — the engine looked and said no.
	//
	// No vocabulary is invented: "forbidden" is what this file already answers for an
	// authority denial (:390,:401,:411) and "invalid_cursor" is what the read path
	// already answers for a cursor it rejects (work_read_stored.go:387, work_read.go:65). They
	// are coarser than the core codes, and saying so is better than a code that is
	// false: distinguishing suspension from authorization is a contract change to
	// coordinate with the console, not a side effect of centralizing a mapping.
	case errors.Is(err, store.ErrTenantSuspended), errors.Is(err, store.ErrTenantNotInService):
		return broken(http.StatusLocked, "forbidden")
	case errors.Is(err, store.ErrResidencyViolation):
		return broken(http.StatusForbidden, "forbidden")
	case errors.Is(err, store.ErrCursorWithSort):
		return broken(http.StatusBadRequest, "invalid_cursor")
	case errors.Is(err, store.ErrAuditSpoolFull):
		return unknown("evidence_unavailable", err)
	case errors.Is(err, store.ErrStoreUnavailable), errors.Is(err, store.ErrNotLeader):
		return unknown("observation_unavailable", err)
	default:
		return err
	}
}

func workCommandPermission(command string) string {
	if strings.HasPrefix(command, "lease.") {
		switch command {
		case "lease.takeover", "lease.revoke", "lease.clock_rebase":
			return "sessions:lease:admin"
		default:
			return "sessions:lease:write"
		}
	}
	if strings.HasPrefix(command, "decision.") {
		if command == "decision.revoke" {
			return "sessions:decision:admin"
		}
		return "sessions:decision:write"
	}
	if command == "item.assign" || command == "item.archive" {
		return "sessions:work:admin"
	}
	return "sessions:work:write"
}

func listAll(ctx context.Context, repo store.GenericRepo, filters ...model.Filter) ([]model.Record, error) {
	q := model.Query{Filters: filters, Limit: 200}
	var out []model.Record
	for {
		rows, page, err := repo.List(ctx, q)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if !page.HasMore || page.Cursor == "" {
			return out, nil
		}
		q.Cursor = page.Cursor
	}
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
