// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The legacy tenant-wide fact «providers are assigned here» and the first-start upgrade
// audit of open shared organization providers.
//
// Provider access is decided per key, per profile, and per tool in every edition:
//   - a shared organization provider (shared = true, Engineer and Business) with no allow
//     binding on it is open to every person of the server;
//   - a provider, profile or tool with one or more allow bindings reaches only the people
//     those bindings reach (and administrators), in every edition and license state, because
//     stored sourcescope bindings keep applying directly from the store;
//   - a forbid binding is absolute; an unshared key (shared = false or NULL) stays closed
//     to non-administrators unless explicitly assigned.
//
// Earlier releases closed every organization provider of a tenant under Business, shared ones
// included, and kept that in a row of sessions_provider_assignment. No access check reads the
// row now. The first start on this version retires it (adoptPerKeySharing); the table and the
// /restrictions/providers(/lift) routes remain for the schema and the API contract.
const (
	providerAssignmentKind  = model.Kind("sessions.provider_assignment")
	providerAssignmentTable = "sessions_provider_assignment"

	colPALiftedAt = "lifted_at"

	// actionSharedProvidersOpenOnStart records, once per tenant whose providers the earlier rule
	// closed, the shared organization providers that are open to everyone from now on.
	actionSharedProvidersOpenOnStart = "sessions.providers.shared_open_on_start"
	// actionSharedAccountKeyMigrated records that an organization provider with no stored
	// sharing setting got the one its shared accounts had in effect.
	actionSharedAccountKeyMigrated = "sessions.providers.shared_account_key_migrated"
	// actionProfilesOpenedByUpgrade names the profiles that everyone may use from that start on
	// and could not use before it.
	actionProfilesOpenedByUpgrade = "sessions.providers.profiles_opened_by_upgrade"
)

// registerProviderAssignment declares the tenant's legacy fact table: at most one row per tenant.
func registerProviderAssignment(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind:  providerAssignmentKind,
		Table: providerAssignmentTable,
		Fields: []model.FieldSpec{
			// When an administrator lifted the legacy fact; null while unlifted.
			{Name: colPALiftedAt, Kind: model.KindTimestamp, Nullable: true},
		},
		Indexes: []model.IndexSpec{{
			Name:    "sessions_provider_assignment_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	})
}

// providerAssignment is a tenant's stored state of the legacy row.
type providerAssignment int

const (
	// providersNotAssigned: no legacy row exists for the tenant.
	providersNotAssigned providerAssignment = iota
	// providersAssigned: a legacy 1.0.x row exists with lifted_at NULL.
	providersAssigned
	// providersLifted: an administrator lifted the legacy row.
	providersLifted
)

// providersEditionLive reports whether the live license covers Olivares AI Business
// (Dependencies.ProvidersEdition). Used for presentation (refusal text and the
// edition_in_force view field), never to lift a stored binding.
func (m *Module) providersEditionLive() bool {
	if m.rt.ProvidersEdition != nil {
		return m.rt.ProvidersEdition()
	}
	return m.rt.ProvidersGranted != nil && m.rt.ProvidersGranted()
}

// providerAssignmentState reads tenant's stored state of the legacy row.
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

// LiftProviderAssignment marks a legacy 1.0.x sessions_provider_assignment row as lifted
// and records the action in the audit log under admin. Returns (false, nil) when no legacy
// unlifted row is present.
func (m *Module) LiftProviderAssignment(ctx context.Context, tenant model.TenantID, admin auth.Principal, meta map[string]any) (bool, error) {
	if m.Data == nil {
		return false, errors.New("sessions: the store is unavailable")
	}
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
		if !found || row.String(colPALiftedAt) != "" {
			return nil
		}
		now := model.NewTimestamp(m.clock.Now().Time()).String()
		row[colPALiftedAt] = now
		rec, err := repo.Update(ctx, row)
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
	return lifted, nil
}

// adoptPerKeySharingOnStart adopts the per-key rule in every tenant (adoptPerKeySharing). A
// tenant that fails is logged and tried again at the next start.
func (m *Module) adoptPerKeySharingOnStart(ctx context.Context) {
	if m.Data == nil || m.rt.ApprovalRecoveryTenants == nil || !m.servesAsWriter() {
		return
	}
	tenants, err := m.rt.ApprovalRecoveryTenants(ctx)
	if err != nil {
		m.warnf("sessions: could not list tenants to adopt per-key provider sharing; the next start tries again", "err", redactErr(err))
		return
	}
	for _, tenant := range tenants {
		if tenant.IsZero() || tenant.IsSystem() {
			continue
		}
		if err := m.adoptPerKeySharing(ctx, tenant); err != nil {
			m.warnf("sessions: could not adopt per-key provider sharing for tenant; the next start tries again",
				"tenant", tenant.String(), "err", redactErr(err))
		}
	}
}

// adoptPerKeySharing moves a tenant from the tenant-wide rule of earlier releases to the per-key
// one, without opening or closing a shared account on the way: a key whose sharing was never
// set, and that shared accounts run on, stores what was in effect: open below Business, closed
// where Business (or its stored row) held it. Where that rule held, the row is then retired and
// one audit entry names the shared providers that are open from now on. The retired row is what
// makes this happen once. Sharing is per key, so either step can open more profiles than the
// shared accounts: an audit entry and a log line name them (auditOpenedProfiles).
func (m *Module) adoptPerKeySharing(ctx context.Context, tenant model.TenantID) error {
	ctx = api.EngineAuthority(api.DetachRequestContext(ctx))
	state, err := m.providerAssignmentState(ctx, tenant)
	if err != nil {
		return err
	}
	closed := state == providersAssigned || m.providersEditionLive() ||
		(state == providersNotAssigned && m.rt.ProvidersGranted != nil && m.rt.ProvidersGranted())
	profiles, err := m.organizationProfilesByKey(ctx, tenant)
	if err != nil {
		return err
	}
	if err := m.storeSharedAccountKeys(ctx, tenant, profiles, !closed); err != nil {
		return err
	}
	if !closed || state == providersLifted {
		return nil
	}
	return m.retireProviderAssignment(ctx, tenant, profiles)
}

// organizationProfilesByKey is tenant's profiles that nobody owns and that are not retired, by
// the organization key they run on.
func (m *Module) organizationProfilesByKey(ctx context.Context, tenant model.TenantID) (map[string][]ProviderProfile, error) {
	byKey := map[string][]ProviderProfile{}
	q := model.Query{Limit: 200}
	for {
		profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
		if err != nil {
			return nil, err
		}
		for _, p := range profiles {
			if p.OwnerRef == "" && p.ProviderRecordRef != "" && p.State != ProfileRetired {
				byKey[p.ProviderRecordRef] = append(byKey[p.ProviderRecordRef], p)
			}
		}
		if !page.HasMore || page.Cursor == "" {
			return byKey, nil
		}
		q.Cursor = page.Cursor
	}
}

// openToEveryone keeps the active profiles that no assignment or refusal closes, on their own,
// their tool or key, to a person nobody named.
func (m *Module) openToEveryone(ctx context.Context, tenant model.TenantID, key string, profiles []ProviderProfile) ([]ProviderProfile, error) {
	if m.rt.ProfileAccess != nil {
		if yes, err := m.rt.ProfileAccess.MayUse(ctx, tenant, auth.Principal{}, key, ""); err != nil || !yes {
			return nil, err
		}
	}
	var open []ProviderProfile
	for _, p := range profiles {
		if p.State != ProfileActive {
			continue
		}
		if m.rt.ProfileAccess != nil {
			yes, err := m.rt.ProfileAccess.MayUse(ctx, tenant, auth.Principal{}, p.Ref, p.Driver)
			if err != nil {
				return nil, err
			}
			if !yes {
				continue
			}
		}
		open = append(open, p)
	}
	return open, nil
}

// auditOpenedProfiles records in sc the profiles that the upgrade opened (references and names,
// no key material).
func auditOpenedProfiles(ctx context.Context, sc store.Scope, opened []ProviderProfile) error {
	if len(opened) == 0 {
		return nil
	}
	refs, names := profileRefsAndNames(opened)
	_, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: actionProfilesOpenedByUpgrade,
		TargetKind: providerProfileKind,
		Meta:       map[string]any{"count": len(opened), "profile_refs": refs, "profile_names": names},
	})
	return err
}

// logOpenedProfiles is the log line of auditOpenedProfiles, once its transaction is stored.
func (m *Module) logOpenedProfiles(tenant model.TenantID, opened []ProviderProfile) {
	if len(opened) == 0 {
		return
	}
	refs, names := profileRefsAndNames(opened)
	m.warnf("sessions: the upgrade opened provider profiles to everyone, because they run on a shared provider; assign them or stop sharing the provider to limit them",
		"tenant", tenant.String(), "profile_refs", refs, "profile_names", names)
}

func profileRefsAndNames(profiles []ProviderProfile) (refs, names []string) {
	slices.SortFunc(profiles, func(a, b ProviderProfile) int { return strings.Compare(a.Ref, b.Ref) })
	for _, p := range profiles {
		refs, names = append(refs, p.Ref), append(names, p.DisplayName)
	}
	return refs, names
}

// storeSharedAccountKeys stores shared on each organization key of tenant whose sharing was
// never set (NULL) and that a shared account runs on. A stored choice is never changed.
func (m *Module) storeSharedAccountKeys(ctx context.Context, tenant model.TenantID, profiles map[string][]ProviderProfile, shared bool) error {
	for _, key := range slices.Sorted(maps.Keys(profiles)) {
		var accounts []string
		var others []ProviderProfile
		for _, p := range profiles[key] {
			if p.SharedProvider {
				accounts = append(accounts, p.Ref)
			} else {
				others = append(others, p)
			}
		}
		if len(accounts) == 0 {
			continue
		}
		slices.Sort(accounts)
		var opened []ProviderProfile
		if shared {
			var err error
			if opened, err = m.openToEveryone(ctx, tenant, key, others); err != nil {
				return err
			}
		}
		stored := false
		err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			rec, err := findProviderRecordRec(ctx, sc, key)
			if errors.Is(err, ErrProviderRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if rec[colPRShared] != nil || rec.String(colPROwnerPerson) != "" || rec.String(colPROwnerAccount) != "" {
				return nil
			}
			repo, err := sc.Ext(providerRecordKind)
			if err != nil {
				return err
			}
			rec[colPRShared] = shared
			if _, err := repo.Update(ctx, rec); err != nil {
				return err
			}
			_, err = sc.Audit().Append(ctx, model.AuditDraft{
				Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: actionSharedAccountKeyMigrated,
				TargetKind: providerRecordKind, TargetID: model.ID(rec.String(model.ColID)),
				Meta: map[string]any{"provider_ref": key, "account_refs": accounts, "shared": shared},
			})
			if err != nil {
				return err
			}
			stored = true
			return auditOpenedProfiles(ctx, sc, opened)
		})
		if err != nil {
			return err
		}
		if stored {
			m.logOpenedProfiles(tenant, opened)
		}
	}
	return nil
}

// retireProviderAssignment marks tenant's row lifted and, in the same transaction, records the
// shared organization providers that are open to everyone (references only, no key material).
func (m *Module) retireProviderAssignment(ctx context.Context, tenant model.TenantID, profiles map[string][]ProviderProfile) error {
	records, _, err := m.ListProviderRecords(ctx, tenant, ProviderRecordActive, "",
		model.Query{Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return err
	}
	var open []string
	var opened []ProviderProfile
	for _, rec := range records {
		yes, err := m.providerRecordOpenToEveryone(ctx, tenant, rec)
		if err != nil {
			return err
		}
		if !yes {
			continue
		}
		open = append(open, rec.Ref)
		more, err := m.openToEveryone(ctx, tenant, rec.Ref, profiles[rec.Ref])
		if err != nil {
			return err
		}
		opened = append(opened, more...)
	}
	slices.Sort(open)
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
		if found {
			row[colPALiftedAt] = now
			_, err = repo.Update(ctx, row)
		} else {
			_, err = repo.Create(ctx, model.Record{colPALiftedAt: now})
		}
		if err != nil || len(open) == 0 {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor: model.ActorSystem, ActorKind: model.ActorSystem, Action: actionSharedProvidersOpenOnStart,
			TargetKind: providerRecordKind,
			Meta:       map[string]any{"count": len(open), "provider_refs": open},
		})
		if err != nil {
			return err
		}
		return auditOpenedProfiles(ctx, sc, opened)
	})
	if err == nil {
		m.logOpenedProfiles(tenant, opened)
	}
	return err
}
