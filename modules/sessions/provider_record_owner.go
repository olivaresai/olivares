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
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A PERSON'S OWN RECORD. Two kinds of record are a person's own, and nobody else of the
// tenant, an administrator included, lists it, reads it, tests it, binds a profile to it, is
// resolved onto it or launches on it:
//   - a key a person adds on a server that does not share providers (OwnerRef, the person):
//     their own profiles run on it, and only theirs;
//   - a record adopted from the engine's environment (engine_key_offer.go, OwnerAccountRef):
//     it names one provider account, the adopter's own, and only that account runs on it.
// A record nobody owns (a key an administrator or a token of the engine's own added, or one
// added where the edition shares keys) is its administrators' until they give it: deny closed,
// never everyone's (requireRecordAccess).

// errOwnedRecordBinding refuses a second profile on a person's own record.
var errOwnedRecordBinding = forbiddenErr("this key is a person's own: only their own account runs on it")

// recordOwnerAccount is the account a record belongs to ("" for a record nobody owns,
// and for a reference no record has, which its caller answers by its own rule).
func (m *Module) recordOwnerAccount(ctx context.Context, tenant model.TenantID, ref string) (string, error) {
	account, _, err := m.recordOwners(ctx, tenant, ref)
	return account, err
}

// recordOwners is the account and the person a record belongs to; both "" for a record
// nobody owns and for a reference no record has.
func (m *Module) recordOwners(ctx context.Context, tenant model.TenantID, ref string) (account, person string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !validProviderRecordRef(ref) {
		return "", "", nil
	}
	rec, err := m.GetProviderRecord(ctx, tenant, ref)
	if errors.Is(err, ErrProviderRecordNotFound) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return rec.OwnerAccountRef, rec.OwnerRef, nil
}

// ownedRecordRefuses is the owner rule for a principal: nil for a record nobody owns and
// for one owned by an account that is the principal's own; ErrProfileNotAssigned, which
// the record routes answer as an unknown reference, for anyone else's.
func (m *Module) ownedRecordRefuses(ctx context.Context, tenant model.TenantID, principal auth.Principal, ref string) error {
	owner, person, err := m.recordOwners(ctx, tenant, ref)
	if err != nil {
		return err
	}
	if person != "" && auth.PersonRefOf(principal).User != person {
		return ErrProfileNotAssigned
	}
	if owner == "" {
		return nil
	}
	account, err := m.GetProfile(ctx, tenant, owner)
	if errors.Is(err, ErrProfileNotFound) {
		return ErrProfileNotAssigned
	}
	if err != nil {
		return err
	}
	if account.OwnerRef == "" || principal.UserID.IsZero() || account.OwnerRef != principal.UserID.String() {
		return ErrProfileNotAssigned
	}
	return nil
}

// refuseOwnedRecordBinding refuses to put a profile on a person's own record that is not
// that person's own: nothing binds to an adopted record after its adoption (the adoption
// binds its one account in the record's own transaction), and only the owner's own profiles
// (profileOwner, who the profile belongs to once bound) bind to the key a person added.
func (m *Module) refuseOwnedRecordBinding(ctx context.Context, mc api.ModuleContext, ref, profileOwner string) error {
	if err := m.ownedRecordRefuses(ctx, mc.Tenant, mc.Principal, ref); err != nil {
		return err
	}
	owner, person, err := m.recordOwners(ctx, mc.Tenant, ref)
	if err != nil {
		return err
	}
	// Adopted records take no new bindings; personal records take only their owner's
	// profiles; and personal profiles (profileOwner != "") must never bind to an
	// organization record (person == "") because that would bypass organization key
	// unshare, edition lapse, and department/forbid controls.
	if owner != "" || (person != "" && profileOwner != person) || (profileOwner != "" && person == "") {
		return errOwnedRecordBinding
	}
	return nil
}

// refuseForeignOwnedLaunch refuses, before the key is opened, a launch that names a
// person's own record under any profile but the account it belongs to.
func (m *Module) refuseForeignOwnedLaunch(ctx context.Context, tenant model.TenantID, ref string, home *ProviderHomeSnapshot) error {
	owner, person, err := m.recordOwners(ctx, tenant, ref)
	if err != nil {
		return err
	}
	if person != "" {
		// A key a person added runs under that person's own profiles only.
		if home == nil || home.ProfileID == "" {
			return errOwnedRecordBinding
		}
		prof, err := m.GetProfile(ctx, tenant, home.ProfileID)
		if errors.Is(err, ErrProfileNotFound) || (err == nil && prof.OwnerRef != person) {
			return errOwnedRecordBinding
		}
		if err != nil {
			return err
		}
		if err := m.enforceOwnVendorKeyPolicy(ctx, tenant, auth.Principal{}, person); err != nil {
			return err
		}
	}
	if owner == "" {
		return nil
	}
	if home == nil || home.ProfileID != owner {
		return errOwnedRecordBinding
	}
	return nil
}

// addressedRecordForRevoke is addressedRecord with the one exception the owner rule makes:
// the revoke route, which only a provider administrator reaches, addresses a person's own
// record too. Revoking destroys the key and grants no use; every read, bind and launch of
// that record keeps the owner rule.
func (m *Module) addressedRecordForRevoke(ctx context.Context, mc api.ModuleContext, ref string) (string, error) {
	owner, err := m.recordOwnerAccount(ctx, mc.Tenant, ref)
	if err != nil {
		return "", err
	}
	if owner != "" {
		return strings.TrimSpace(ref), nil
	}
	return m.addressedRecord(ctx, mc, ref)
}

// adoptedAccountOf is the caller's own active account of driver that runs on an active
// record of their own (the engine's key they adopted), when they have one: their default
// launch of the tool runs there, before the tenant's rule.
func (m *Module) adoptedAccountOf(ctx context.Context, mc api.ModuleContext, driver string) (ProviderProfile, bool, error) {
	prof, rec, ok, err := m.adoptionOf(ctx, mc, driver)
	if err != nil || !ok || rec.State != ProviderRecordActive {
		return ProviderProfile{}, false, err
	}
	return prof, true, nil
}

// adoptionOf is the caller's own active account of driver and the record of their own it
// runs on, whatever that record's state (an administrator may have revoked it already).
func (m *Module) adoptionOf(ctx context.Context, mc api.ModuleContext, driver string) (ProviderProfile, ProviderRecord, bool, error) {
	if mc.Principal.UserID.IsZero() {
		return ProviderProfile{}, ProviderRecord{}, false, nil
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ProviderProfile{}, ProviderRecord{}, false, nil
	}
	accounts, _, err := m.ListProviderAccounts(ctx, mc.Tenant, ProviderAccountFilter{EnvironmentRef: env, Driver: driver, State: ProfileActive},
		model.Query{Filters: []model.Filter{eq(colPPOwnerRef, mc.Principal.UserID.String())}, Limit: accountNamePageSize})
	if err != nil {
		return ProviderProfile{}, ProviderRecord{}, false, err
	}
	for _, a := range accounts {
		if a.AuthSource != AuthSourceManagedInjection || a.ProviderRecordRef == "" {
			continue
		}
		rec, err := m.GetProviderRecord(ctx, mc.Tenant, a.ProviderRecordRef)
		if errors.Is(err, ErrProviderRecordNotFound) {
			continue
		}
		if err != nil {
			return ProviderProfile{}, ProviderRecord{}, false, err
		}
		if rec.OwnerAccountRef == a.Ref {
			return a.ProviderProfile, rec, true, nil
		}
	}
	return ProviderProfile{}, ProviderRecord{}, false, nil
}

// mutateNamingOwner runs fn in one tenant transaction. A write that names the person owner
// (a key they added, a profile on it) pins that person's authority first, as every writer of
// a reference to an account does (account_fence.go): a removal that runs meanwhile either
// sees the row or makes this write re-read the person's standing and refuse. owner "" is a
// plain transaction.
func (m *Module) mutateNamingOwner(ctx context.Context, tenant model.TenantID, owner string, fn func(store.Scope) error) error {
	if owner == "" {
		return m.Data.Mutate(ctx, tenant, fn)
	}
	id, err := model.ParseID(owner)
	if err != nil {
		return err
	}
	mutate := func(body func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, body) }
	return auth.FencedWrite(ctx, m.standingFor(ctx), tenant, []model.ID{id}, auth.FenceDirectory, mutate,
		func(sc store.Scope, _ bool) error { return fn(sc) })
}

// errKeyOwnerMoved refuses a profile whose key's owner read before its transaction is not
// the owner the transaction finds. A key's owner never changes, so only a key that was made
// in between, under the same reference, answers it.
var errKeyOwnerMoved = conflictErr("the key changed while the profile was being made; try again")

// mayAdministerRecord reports whether the caller may disable, enable or revoke the record ref:
// its owner may, for a key they added as their own (nobody else sees it); for any other key,
// who holds sessions:provider:admin. A reference that names no record answers as any other
// key: the route that follows answers it.
func (m *Module) mayAdministerRecord(ctx context.Context, mc api.ModuleContext, ref string) bool {
	if person, err := m.recordPerson(ctx, mc.Tenant, ref); err == nil && person != "" && person == auth.PersonRefOf(mc.Principal).User {
		return true
	}
	return mc.Admission != nil && mc.Admission(ctx, auth.Request{
		Principal: mc.Principal, Tenant: mc.Tenant,
		Permission: permProviderAdmin, Resource: auth.ResourceFor(permProviderAdmin),
	})
}

// errOwnKeyNotShared refuses to share a key a person added: it is theirs alone.
var errOwnKeyNotShared = conflictErr("a person's own key is never shared; an administrator adds an organization key to share one")

// errKeyNeedsAPerson refuses a key that is neither a person's own nor named an organization key.
var errKeyNeedsAPerson = forbiddenErr("a key is its adder's own, and this caller is no person: add it as an organization key (organization: true)")

// errOrganizationKeyAdministrators refuses an organization key to who does not administer keys.
var errOrganizationKeyAdministrators = forbiddenErr("adding or sharing an organization key needs " + string(permProviderAdmin))

// keyOwnerFor is who a key principal adds belongs to. A person adds a key for themselves: it
// is their own, in every edition, an administrator's included. An
// organization key is the explicit choice of an administrator of keys where the edition holds
// it (P5 from Engineer, assigned in Business): it belongs to nobody, and only the
// administrators reach it until it is shared or assigned (requireRecordAccess).
func (m *Module) keyOwnerFor(ctx context.Context, mc api.ModuleContext, organization bool) (string, error) {
	if organization {
		if err := m.mayHoldOrganizationKeys(ctx, mc); err != nil {
			return "", err
		}
		return "", nil
	}
	if mc.Principal.UserID.IsZero() {
		return "", errKeyNeedsAPerson
	}
	return mc.Principal.UserID.String(), nil
}

// sharedProvidersEdition enforces Olivares AI Engineer (row P5) for
// shared/organization provider records, accounts and profiles when the engine wires
// OrganizationKeys.
func (m *Module) sharedProvidersEdition() error {
	if m.rt.OrganizationKeys != nil {
		return m.rt.OrganizationKeys()
	}
	return nil
}

// isOrganizationRecord reports whether ref names an existing provider record
// nobody owns (neither a person's own key nor an adopted personal account key).
func (m *Module) isOrganizationRecord(ctx context.Context, tenant model.TenantID, ref string) (bool, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !validProviderRecordRef(ref) {
		return false, nil
	}
	rec, err := m.GetProviderRecord(ctx, tenant, ref)
	if errors.Is(err, ErrProviderRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rec.OwnerAccountRef == "" && rec.OwnerRef == "", nil
}

// businessEdition enforces Olivares AI Business for paid choices inside shared
// sessions routes, renaming the refusal to capability and title while preserving
// instance activation and renewal lease state.
func (m *Module) businessEdition(mc api.ModuleContext, capability, title string) error {
	err := mc.GatedRouteEdition(http.MethodPost, "/v1/agent-groups")
	if err == nil {
		return nil
	}
	return api.EditionRefusalNaming(err, capability, title)
}

// mayHoldOrganizationKeys answers whether the caller may add or share an organization key:
// the edition first (403 edition_required naming Olivares AI Engineer below it), then
// sessions:provider:admin.
func (m *Module) mayHoldOrganizationKeys(ctx context.Context, mc api.ModuleContext) error {
	if m.rt.OrganizationKeys != nil {
		if err := m.rt.OrganizationKeys(); err != nil {
			return err
		}
	}
	if !m.mayAdministerProviders(ctx, mc) {
		return errOrganizationKeyAdministrators
	}
	return nil
}

// ownerlessKeyRefusal is the answer to a person who is no administrator meeting a key nobody
// owns that nobody gave them. Where the edition holds no organization keys (Olivares AI
// Community), such a key is its administrators' and there is nothing to ask for: the refusal
// is the edition's, naming Olivares AI Engineer, which shares one key with everyone, and it
// says to add their own provider. Where it holds them, an administrator
// shares or assigns the key: ErrProfileNotAssigned.
func (m *Module) ownerlessKeyRefusal() error {
	if m.rt.OrganizationKeys == nil {
		return m.profileNotAssignedErr()
	}
	err := m.rt.OrganizationKeys()
	var edition *api.EditionRequiredError
	switch {
	case err == nil:
		return m.profileNotAssignedErr()
	case errors.As(err, &edition):
		return api.NewEditionRequired(edition.Edition, edition.Capability, "A provider key shared with everyone").
			WithNext("On this edition a provider key with no owner is used by administrators only: add your own provider in Providers.")
	default:
		return err
	}
}

// ownerlessDefaultRefusal is the answer to a default start that err refused as not assigned
// while the tenant's rule would run driverIn on a key nobody owns that nobody shared: where the
// edition holds no organization keys the refusal is that key's (ownerlessKeyRefusal), naming
// the edition and the way to the caller's own provider. Any other err is returned as it is.
func (m *Module) ownerlessDefaultRefusal(ctx context.Context, tenant model.TenantID, driverIn string, err error) error {
	if !errors.Is(err, ErrProfileNotAssigned) || !m.ruleTakesUnsharedKey(ctx, tenant, driverIn) {
		return err
	}
	var edition *api.EditionRequiredError
	if refusal := m.ownerlessKeyRefusal(); errors.As(refusal, &edition) {
		return refusal
	}
	return err
}

// ruleTakesUnsharedKey reports whether the tenant's resolve rule would run driver on a key
// nobody owns that is not shared with everyone. A list that cannot be read answers no: the
// caller then keeps its own answer.
func (m *Module) ruleTakesUnsharedKey(ctx context.Context, tenant model.TenantID, driverIn string) bool {
	driver, tool, err := resolveDriver(driverIn)
	if err != nil {
		return false
	}
	records, _, err := m.ListProviderRecords(ctx, tenant, ProviderRecordActive, "",
		model.Query{Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return false
	}
	rec := pickRecord(driver, tool, records)
	return rec != nil && !m.isRecordShared(*rec)
}

// isRecordShared reports whether rec is an organization key open to the people of the server:
// a person's own key or adopted account key is never shared; an ownerless key is shared only
// when its shared flag is true (set by default when an administrator adds an organization key
// through POST /v1/m/sessions/providers with organization=true, or via PATCH shared=true) AND
// the running edition holds shared providers (Olivares AI Engineer or Business). Below Engineer
// (Community or a lapsed license), stored organization keys stay readable, usable and revocable
// by administrators while non-administrators receive 403 edition_required naming Engineer.
// Ownerless keys added internally without shared=true stay administrators-only (deny closed).
func (m *Module) isRecordShared(rec ProviderRecord) bool {
	return rec.OwnerRef == "" && rec.OwnerAccountRef == "" && rec.Shared && m.sharedProvidersEdition() == nil
}

// ProviderRecordClosedByDefaultWithin reports, inside the caller's transaction sc, whether the
// provider record ref is closed by default when it holds no allow bindings (i.e. not a shared
// organization key). Returning closed=false for a shared=true organization key lets sourcescope
// classify removing or disabling its last allow binding as a relaxing change that opens the key
// to everyone on the server.
func ProviderRecordClosedByDefaultWithin(ctx context.Context, sc store.Scope, ref string) (closed bool, displayName string, err error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || !validProviderRecordRef(ref) {
		return true, "", nil
	}
	repo, err := sc.Ext(providerRecordKind)
	if errors.Is(err, store.ErrUnknownEntity) {
		return true, "", nil
	}
	if err != nil {
		return true, "", err
	}
	rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colPRRef, ref)}, Limit: 1})
	if err != nil {
		return true, "", err
	}
	if len(rows) == 0 {
		return true, "", nil
	}
	rec := providerRecordFromRecord(rows[0])
	if rec.OwnerRef != "" || rec.OwnerAccountRef != "" || !rec.Shared {
		return true, rec.DisplayName, nil
	}
	return false, rec.DisplayName, nil
}

// recordShared reports whether ref is an organization key shared with everyone; false for a
// reference no record has.
func (m *Module) recordShared(ctx context.Context, tenant model.TenantID, ref string) (bool, error) {
	if strings.TrimSpace(ref) == "" || !validProviderRecordRef(strings.TrimSpace(ref)) {
		return false, nil
	}
	rec, err := m.GetProviderRecord(ctx, tenant, strings.TrimSpace(ref))
	if errors.Is(err, ErrProviderRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return m.isRecordShared(rec), nil
}

// recordPerson is the person a record belongs to; "" for one nobody owns and for a reference
// no record has.
func (m *Module) recordPerson(ctx context.Context, tenant model.TenantID, ref string) (string, error) {
	_, person, err := m.recordOwners(ctx, tenant, ref)
	return person, err
}

// ownKeyOf is the key the caller added that runs driver, the first of theirs the fixed
// order takes (pickRecordOf), with their own active profile of the tool on it when they have
// one (Ref "" when the launch would make it). It writes nothing. ok is false when the caller
// added no key that runs the tool.
func (m *Module) ownKeyOf(ctx context.Context, mc api.ModuleContext, driverIn string) (ResolvedProfile, bool, error) {
	person := auth.PersonRefOf(mc.Principal).User
	if person == "" {
		return ResolvedProfile{}, false, nil
	}
	driver, tool, err := resolveDriver(driverIn)
	if err != nil {
		return ResolvedProfile{}, false, nil
	}
	records, _, err := m.ListProviderRecords(ctx, mc.Tenant, ProviderRecordActive, "",
		model.Query{Filters: []model.Filter{eq(colPROwnerPerson, person)}, Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return ResolvedProfile{}, false, err
	}
	rec := pickRecordOf(driver, tool, records, person)
	if rec == nil {
		return ResolvedProfile{}, false, nil
	}
	// Evaluate personal-key ban policy ONLY after confirming the caller actually has a
	// personal key (N6), and enforce explicit bans only so custom roles holding
	// sessions:provider:write without sessions:own-vendor-key:write keep their keys (N5).
	allowed, _, err := m.checkOwnVendorKeyPolicyFor(ctx, mc.Tenant, mc.Principal, person, nil, mc.Resource, false)
	if err != nil {
		return ResolvedProfile{}, false, err
	}
	if !allowed {
		return ResolvedProfile{}, false, nil
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ResolvedProfile{}, false, err
	}
	profiles, _, err := m.ListProfiles(ctx, mc.Tenant, ProfileActive, model.Query{Filters: []model.Filter{
		eq(colPPOwnerRef, person), eq(colPPProviderRecordRef, rec.Ref), eq(colPPDriver, driver), eq(colPPEnvRef, env)}, Limit: 1})
	if err != nil {
		return ResolvedProfile{}, false, err
	}
	out := ResolvedProfile{Reason: ResolveAPIKey, Provider: rec}
	if len(profiles) > 0 {
		out.Profile = profiles[0]
	}
	return out, true, nil
}

// ownKeyRunsHere is toolRunsHere for a launch on a key of the caller's: the tool must be
// installed on this node (and Grok Build have its sandbox), and its status readable, whatever
// the key.
func (m *Module) ownKeyRunsHere(ctx context.Context, mc api.ModuleContext, driverIn string) error {
	driver, tool, err := resolveDriver(driverIn)
	if err != nil {
		return err
	}
	_, err = m.toolRunsHere(ctx, mc.Tenant, driver, tool)
	return err
}

// ownKeyForCaller resolves the caller's launch of driver onto a key they added (ownKeyOf),
// making their own profile of the tool on it when they have none. ok is false when the
// caller added no key that runs the tool, and the tenant's rule answers.
func (m *Module) ownKeyForCaller(ctx context.Context, mc api.ModuleContext, driverIn string) (ResolvedProfile, bool, error) {
	out, ok, err := m.ownKeyOf(ctx, mc, driverIn)
	if err != nil || !ok {
		return out, ok, err
	}
	// A key runs only a tool this node can start: before, a key of the caller's answered 200 or
	// 201 for a tool nobody installed (ownKeyRunsHere).
	if err := m.ownKeyRunsHere(ctx, mc, driverIn); err != nil {
		return ResolvedProfile{}, false, err
	}
	if out.Profile.Ref != "" {
		return out, ok, err
	}
	driver, tool, _ := resolveDriver(driverIn)
	env, err := m.localEnvironment()
	if err != nil {
		return ResolvedProfile{}, false, err
	}
	label := out.Provider.DisplayName
	if label == "" {
		label = out.Provider.Kind
	}
	prof, err := m.CreateProfile(ctx, mc.Tenant, CreateProfileInput{
		Driver: driver, EnvironmentRef: env, AuthSource: AuthSourceManagedInjection,
		ProviderRecordRef: out.Provider.Ref, DisplayName: tool.name + " (" + label + ")", WorkGrantActor: mc.Principal,
	})
	if err != nil {
		return ResolvedProfile{}, false, err
	}
	out.Profile, out.Created = prof, true
	return out, true, nil
}

// ownKeyPreview is ownKeyForCaller without its write: the caller's key that runs driver and
// their profile on it when they have one (Ref "" when the launch would make it). read checks
// that the tool runs on this node; own reads the caller's keys as theirs.
func (m *Module) ownKeyPreview(read, own context.Context, mc api.ModuleContext, driverIn string) (ResolvedProfile, bool, error) {
	out, ok, err := m.ownKeyOf(own, mc, driverIn)
	if err != nil || !ok {
		return out, ok, err
	}
	if err := m.ownKeyRunsHere(read, mc, driverIn); err != nil {
		return ResolvedProfile{}, false, err
	}
	return out, true, nil
}
