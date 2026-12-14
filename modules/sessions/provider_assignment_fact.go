// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"maps"
	"sync"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The stored fact «providers are assigned here».
//
// Where the organization's providers are granted (Dependencies.ProvidersGranted), a provider
// no person owns reaches its administrators and the people it was assigned to, and nobody
// else. That is a restriction the organization stored, and it keeps holding in every license
// state and every build: the tenant's row of this table is written the first time the rule
// applies to it, and from then on the rule is read from the store (providersGranted), not
// from the license. A license that ends, is removed, or a build that does not carry the
// license does not lift it. An existing store gets the row at start (recordProviderAssignment):
// for a tenant that holds a provider grant, and for every tenant when the edition is in force.
//
// Below the edition an administrator may lift it for the tenant (LiftProviderAssignment): the
// row then carries lifted_at, and the providers are reached as below Business (a key an
// administrator shared is everyone's). Lifting is one-way below the edition:
// only the edition in force writes the fact again.
const (
	providerAssignmentKind  = model.Kind("sessions.provider_assignment")
	providerAssignmentTable = "sessions_provider_assignment"

	colPALiftedAt = "lifted_at"
)

// registerProviderAssignment declares the tenant's fact: at most one row per tenant.
func registerProviderAssignment(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  providerAssignmentKind,
		Table: providerAssignmentTable,
		Fields: []model.FieldSpec{
			// When an administrator lifted the fact below the edition; null while it holds.
			{Name: colPALiftedAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "sessions_provider_assignment_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	})
}

// providerAssignment is a tenant's stored state of the fact.
type providerAssignment int

const (
	// providersNotAssigned: the rule never applied to the tenant.
	providersNotAssigned providerAssignment = iota
	// providersAssigned: the rule applied, and holds in every license state.
	providersAssigned
	// providersLifted: an administrator lifted it below the edition.
	providersLifted
)

// errProvidersInEdition refuses a lift while the edition that assigns providers is in force.
var errProvidersInEdition error = providersInEditionError{}

type providersInEditionError struct{}

func (providersInEditionError) Error() string {
	return "sessions: provider assignment is the rule of the running edition"
}

// EditionInForce marks the refusal for the route (editionInForceError).
func (providersInEditionError) EditionInForce() bool { return true }

// providerAssignmentMemo remembers the tenants whose fact this process wrote or read as
// assigned while the edition was in force, so a decision under the edition writes nothing.
// It is forgotten whenever a decision finds the edition not in force: an administrator may
// lift a tenant then, on any node, and the edition's return must write the fact again.
type providerAssignmentMemo struct {
	mu   sync.Mutex
	seen map[model.TenantID]bool
}

func (p *providerAssignmentMemo) has(tenant model.TenantID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen[tenant]
}

func (p *providerAssignmentMemo) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seen = nil
}

func (p *providerAssignmentMemo) set(tenant model.TenantID, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[model.TenantID]bool{}
	}
	if on {
		p.seen[tenant] = true
	} else {
		delete(p.seen, tenant)
	}
}

// providersRuleOverride is a context key: a preview asks a decision with the stored rule
// taken as given (liftPreview), never on a request.
type providersRuleOverride struct{}

// providersEditionLive reports whether the edition that assigns providers is in force: the
// live license covers Business (Dependencies.ProvidersEdition). A composition that does not
// wire it (the module's own tests) takes the license rule (Dependencies.ProvidersGranted).
func (m *Module) providersEditionLive() bool {
	if m.rt.ProvidersEdition != nil {
		return m.rt.ProvidersEdition()
	}
	return m.rt.ProvidersGranted != nil && m.rt.ProvidersGranted()
}

// providersGranted reports whether tenant's organization providers are granted (the
// Business rule): the edition is in force, the license keeps the rule on (a license that
// lapsed, Dependencies.ProvidersGranted) and nobody lifted it, or the tenant stored the
// fact. Under the edition the fact is written, once. A store that cannot be read keeps the
// rule on: an unreadable restriction never opens.
func (m *Module) providersGranted(ctx context.Context, tenant model.TenantID) bool {
	if v, ok := ctx.Value(providersRuleOverride{}).(bool); ok {
		return v
	}
	if m.providersEditionLive() {
		m.markProviderAssignment(ctx, tenant)
		return true
	}
	m.providerFacts.reset()
	state, err := m.providerAssignmentState(ctx, tenant)
	if err != nil {
		// A read the caller abandoned is no fault to warn about; the request is answered 408.
		auth.DecisionNotMade(ctx)
		if !auth.CallerLeft(ctx) {
			m.warnf("sessions: the stored assignment of the organization's providers could not be read; they stay granted", "tenant", tenant.String(), "err", redactErr(err))
		}
		return true
	}
	switch state {
	case providersAssigned:
		return true
	case providersLifted:
		return false
	}
	return m.rt.ProvidersGranted != nil && m.rt.ProvidersGranted()
}

// providerAssignmentState reads tenant's stored state of the fact.
func (m *Module) providerAssignmentState(ctx context.Context, tenant model.TenantID) (providerAssignment, error) {
	if m.Data == nil || tenant.IsZero() {
		return providersNotAssigned, nil
	}
	ctx = api.EngineAuthority(api.DetachRequestContext(ctx))
	state := providersNotAssigned
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		row, found, err := providerAssignmentRow(ctx, sc)
		switch {
		case err != nil || !found:
			return err
		case row.String(colPALiftedAt) != "":
			state = providersLifted
		default:
			state = providersAssigned
		}
		return nil
	})
	return state, err
}

func providerAssignmentRow(ctx context.Context, sc store.Scope) (model.Record, bool, error) {
	repo, err := sc.Ext(providerAssignmentKind)
	if err != nil {
		return nil, false, err
	}
	rows, _, err := repo.List(ctx, model.Query{Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil, false, err
	}
	return rows[0], true, nil
}

// markProviderAssignment writes tenant's fact as assigned, over a lifted one too: only the
// edition in force calls it. A failure is logged and tried again at the next decision; the
// edition's own rule answers meanwhile.
func (m *Module) markProviderAssignment(ctx context.Context, tenant model.TenantID) {
	if m.Data == nil || tenant.IsZero() || tenant.IsSystem() || m.providerFacts.has(tenant) {
		return
	}
	if err := m.writeProviderAssignment(ctx, tenant, "edition"); err != nil {
		if auth.CallerLeft(ctx) {
			return
		}
		m.warnf("sessions: the assignment of the organization's providers could not be stored; the next decision tries again", "tenant", tenant.String(), "err", redactErr(err))
		return
	}
	m.providerFacts.set(tenant, true)
}

// writeProviderAssignment stores tenant's fact as assigned, recording why when it changes.
func (m *Module) writeProviderAssignment(ctx context.Context, tenant model.TenantID, why string) error {
	ctx = api.EngineAuthority(api.DetachRequestContext(ctx))
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerAssignmentKind)
		if err != nil {
			return err
		}
		row, found, err := providerAssignmentRow(ctx, sc)
		if err != nil {
			return err
		}
		var rec model.Record
		switch {
		case found && row.String(colPALiftedAt) == "":
			return nil
		case found:
			again := maps.Clone(row)
			again[colPALiftedAt] = nil
			rec, err = repo.Update(ctx, again)
		default:
			rec, err = repo.Create(ctx, model.Record{})
		}
		if err != nil {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: "sessions.providers.assigned",
			TargetKind: providerAssignmentKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: map[string]any{"why": why, "after_lift": found},
		})
		return err
	})
	if errors.Is(err, store.ErrConflict) {
		// Another engine wrote it first.
		return nil
	}
	return err
}

// recordProviderAssignment gives an existing store the fact, at start: every tenant when
// the edition is in force, and a tenant that holds a provider grant (Dependencies.
// ProviderGrantsStored) whatever the license. A tenant an administrator lifted keeps its
// lift below the edition. It is safe to meet twice and safe online: each tenant is one
// transaction that writes only a row that is not there. A tenant it cannot read is logged
// and tried again at the next start; its grants keep applying meanwhile wherever the rule
// is on.
func (m *Module) recordProviderAssignment(ctx context.Context) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: the tenants cannot be listed to record where providers are assigned; the next start tries again", "err", redactErr(err))
		return
	}
	edition := m.providersEditionLive()
	for _, tenant := range tenants {
		if tenant.IsZero() || tenant.IsSystem() {
			continue
		}
		if edition {
			m.markProviderAssignment(ctx, tenant)
			continue
		}
		if m.rt.ProviderGrantsStored == nil {
			continue
		}
		state, err := m.providerAssignmentState(ctx, tenant)
		if err != nil || state != providersNotAssigned {
			if err != nil {
				m.warnf("sessions: where providers are assigned could not be read for a tenant; the next start tries again", "tenant", tenant.String(), "err", redactErr(err))
			}
			continue
		}
		held, err := m.rt.ProviderGrantsStored(ctx, tenant)
		if err != nil {
			m.warnf("sessions: the provider grants of a tenant could not be read; the next start tries again", "tenant", tenant.String(), "err", redactErr(err))
			continue
		}
		if !held {
			continue
		}
		if err := m.writeProviderAssignment(ctx, tenant, "stored_grants"); err != nil {
			m.warnf("sessions: the assignment of a tenant's providers could not be stored; the next start tries again", "tenant", tenant.String(), "err", redactErr(err))
		}
	}
}

// LiftProviderAssignment removes tenant's stored fact below the edition and records it in
// the audit log under admin, with meta (what opened). It answers errProvidersInEdition while
// the edition is in force, and false when nothing was stored to lift.
func (m *Module) LiftProviderAssignment(ctx context.Context, tenant model.TenantID, admin auth.Principal, meta map[string]any) (bool, error) {
	if m.providersEditionLive() {
		return false, errProvidersInEdition
	}
	if m.Data == nil {
		return false, errors.New("sessions: the store is unavailable")
	}
	lapse := m.rt.ProvidersGranted != nil && m.rt.ProvidersGranted()
	// The lift is evidence: it names the administrator who asked, or it is not made.
	actor, err := admin.AttributableActor()
	if err != nil {
		return false, err
	}
	ctx = api.DetachRequestContext(ctx)
	lifted := false
	err = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerAssignmentKind)
		if err != nil {
			return err
		}
		row, found, err := providerAssignmentRow(ctx, sc)
		if err != nil {
			return err
		}
		now := model.NewTimestamp(m.clock.Now().Time()).String()
		var rec model.Record
		switch {
		case found && row.String(colPALiftedAt) != "":
			return nil
		case found:
			row[colPALiftedAt] = now
			rec, err = repo.Update(ctx, row)
		case lapse:
			// The license that lapsed keeps the rule on; the lift is stored against it.
			rec, err = repo.Create(ctx, model.Record{colPALiftedAt: now})
		default:
			return nil
		}
		if err != nil {
			return err
		}
		lifted = true
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: actor, ActorKind: admin.ActorKind(), Action: "sessions.providers.lifted",
			TargetKind: providerAssignmentKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: meta,
		})
		return err
	})
	if err != nil {
		return false, err
	}
	m.providerFacts.set(tenant, false)
	return lifted, nil
}
