// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Who may use which AI tool, account and model path.
//
// A provider profile is one tool on one account, and the provider record it names is the
// model path, so assigning the profile assigns all three. A tool (a driver key) can be
// assigned on its own. The assignments are source-scoping bindings (modules/sourcescope,
// source types "profile" and "tool"): a department, a group or a person, a department
// reaching its sub-departments, a forbid, and the inheritance filter. This module only asks
// and obeys. Under them sits the owner policy (ownerAccess): a person's own login is theirs
// alone, and a tool's login nobody owns (the organisation's, under <data>/tool-logins, or an
// account an administrator made) is, on a server of two or more people, for its
// administrators and the people it was assigned to only; with no assignment port wired it
// is assigned to nobody. A session that names no account runs on the caller's own
// (ownLoginForCaller). Provider keys and the Engineer's deliberately shared accounts keep the
// assignment rule: organization profiles nobody was assigned are administrator-only unless
// their organization provider key was marked shared = true (Engineer or Business) and has no
// allow binding on it. Assigning the key adds people to those its profiles were assigned to
// (keyAdmits): only a forbid on the key takes a profile on it from someone who was assigned
// that profile. Any stored allow or forbid binding on a profile, key (prv_...) or tool keeps
// applying in every edition and license state.

// ProfileAccess answers whether the authenticated caller may use a tool and, when
// profileRef is not empty, one profile of it (MayUse), and whether any assignment limits who
// may (Limited). An error is a refusal: the module never treats an unreadable assignment as
// open.
type ProfileAccess interface {
	MayUse(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, driver string) (bool, error)
	Limited(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, driver string) (bool, error)
	// Assigned reports whether an active allow assignment names the profile (a forbid alone
	// assigns nothing).
	Assigned(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error)
	// Forbidden reports whether a prohibition on the profile or provider key names the
	// caller. Not being on its allow list is no prohibition.
	Forbidden(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef string) (bool, error)
}

// ErrProfileNotAssigned is the refusal of a launch under a profile or tool the caller's
// department, groups and person were not assigned.
var ErrProfileNotAssigned = forbiddenErr("this provider profile or tool is not assigned to you; request access from a department admin or owner")

// notTheirs reports whether err refuses the profile or key itself: nobody gave it to the
// person asked about (ErrProfileNotAssigned), or it is an organization key nobody shared on a
// server whose edition shares none (ownerlessKeyRefusal, which names that edition). A read that
// asks about each of several leaves out what is refused this way. Any other error is a decision
// that was not made.
func notTheirs(err error) bool {
	var edition *api.EditionRequiredError
	return errors.Is(err, ErrProfileNotAssigned) || errors.As(err, &edition)
}

// profileAccessRefusal carries an edition-appropriate refusal sentence while matching
// errors.Is(err, ErrProfileNotAssigned) for every internal caller (lists hide it, reads
// conceal it as 404, reach omits it).
type profileAccessRefusal struct{ *runErr }

func (e profileAccessRefusal) Is(target error) bool { return target == ErrProfileNotAssigned }
func (e profileAccessRefusal) Unwrap() error        { return e.runErr }

// errProfileNotAssignedNoDepartments is the refusal below Business, where departments do not
// exist: it sends the caller to an administrator rather than a department admin.
var errProfileNotAssignedNoDepartments error = profileAccessRefusal{
	forbiddenErr("this provider profile or tool is not assigned to you; ask an administrator for access"),
}

// profileNotAssignedErr returns ErrProfileNotAssigned when Business (which has departments)
// is in force, and errProfileNotAssignedNoDepartments otherwise.
func (m *Module) profileNotAssignedErr() error {
	if m.providersEditionLive() {
		return ErrProfileNotAssigned
	}
	return errProfileNotAssignedNoDepartments
}

// errKeyLimited is the refusal to share a provider record some assignment limits.
var errKeyLimited = forbiddenErr("this provider key is limited to the departments its profiles were assigned to; only a profile administrator can use it for another profile")

// personalProfileUsesOwnKey reports whether a personal profile (prof.OwnerRef != "")
// runs on no provider record (a personal vendor login) or on a provider record owned by
// that same person. A personal profile pointing at an ownerless organization record or
// another person's record returns false so the full key access check still governs it.
func (m *Module) personalProfileUsesOwnKey(ctx context.Context, tenant model.TenantID, prof ProviderProfile) (bool, error) {
	if strings.TrimSpace(prof.ProviderRecordRef) == "" {
		return true, nil
	}
	owner, person, err := m.recordOwners(ctx, tenant, prof.ProviderRecordRef)
	if errors.Is(err, ErrProviderRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return owner == "" && person != "" && person == prof.OwnerRef, nil
}

// mayMaterializeOrgProfile reports whether mc may create a profile on a profileless
// organization key (used so readiness and tool-level checks never advertise a profileless
// organization key to department-confined callers or viewers who lack sessions:profile:write).
func (m *Module) mayMaterializeOrgProfile(ctx context.Context, mc api.ModuleContext) bool {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return false
	}
	if m.WorkAuthorizer == nil {
		return true
	}
	return m.mayWriteProfiles(ctx, mc)
}

// callerMayUse is the common use decision for profiles and tools. Personal
// accounts belong only to their owner. Deliberate shared providers retain P5;
// every other profile or tool requires an assignment or profile administration.
// An absent assignment port grants nothing.
func (m *Module) callerMayUse(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, driver string) error {
	var profile ProviderProfile
	if profileRef != "" {
		prof, err := m.GetProfile(ctx, tenant, profileRef)
		if err != nil {
			return err
		}
		if prof.OwnerRef != "" {
			if err := ownerRefuses(prof, principal); err != nil {
				return err
			}
			ownKey, err := m.personalProfileUsesOwnKey(ctx, tenant, prof)
			if err != nil {
				return err
			}
			if ownKey {
				return m.ownToolMayUse(ctx, tenant, principal, driver)
			}
			// Defense in depth: a stored personal profile bound to an organization key
			// is judged by the exact same organization-key rule as any other reach to it.
		}
		profile = prof
	} else {
		// Naming a tool also reaches the caller's own or deliberately shared
		// account of it. Check each candidate with this same decision.
		q := model.Query{Limit: 100, Filters: []model.Filter{eq(colPPDriver, driver)}}
		for {
			profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
			if errors.Is(err, store.ErrWorkspaceConfinement) || errors.Is(err, store.ErrWorkspaceLineageRequired) {
				// A caller confined to a workspace reads no account to reuse: the tool's own
				// assignment answers below, and the route its own refusal.
				break
			}
			if err != nil {
				return err
			}
			for _, prof := range profiles {
				if prof.State != ProfileActive {
					continue
				}
				err := m.callerMayUse(ctx, tenant, principal, prof.Ref, driver)
				if err == nil {
					return nil
				}
				if !errors.Is(err, ErrProfileNotAssigned) && !errors.Is(err, store.ErrWorkspaceConfinement) && !errors.Is(err, store.ErrWorkspaceLineageRequired) {
					return err
				}
			}
			if !page.HasMore || page.Cursor == "" {
				break
			}
			q.Cursor = page.Cursor
		}
		// A key the caller added themselves runs this tool even before a profile exists on it,
		// subject to the same tool-forbid check as an existing personal profile (ownToolMayUse).
		if _, hasOwnKey, err := m.ownKeyOf(ctx, api.ModuleContext{Tenant: tenant, Principal: principal}, driver); err != nil {
			if !errors.Is(err, store.ErrWorkspaceConfinement) && !errors.Is(err, store.ErrWorkspaceLineageRequired) {
				return err
			}
		} else if hasOwnKey {
			return m.ownToolMayUse(ctx, tenant, principal, driver)
		}
		// No profile of the tool reaches the caller yet. When a launch that names none runs
		// on a shared organization key it makes a profile there that is open unless bindings
		// restrict that key: the tool question is then that key's (checkProviderAssignment),
		// but only for callers who can actually materialize a profile on it.
		mc := api.ModuleContext{Tenant: tenant, Principal: principal}
		if m.mayMaterializeOrgProfile(ctx, mc) {
			if preview, err := m.PreviewProfileFor(ctx, mc, driver); err == nil && preview.Provider != nil && preview.Profile.Ref == "" {
				profile.ProviderRecordRef = preview.Provider.Ref
			}
		}
	}
	return m.checkProviderAssignment(ctx, tenant, principal, profile, driver)
}

// checkProviderAssignment judges the named source itself. A tool login with no
// profile reference has a separate assignment from accounts using the same driver.
func (m *Module) checkProviderAssignment(ctx context.Context, tenant model.TenantID, principal auth.Principal, profile ProviderProfile, driver string) error {
	profileRef := profile.Ref
	shared := m.soleOperatorLogin(ctx, tenant, principal, profile)
	if profile.ProviderRecordRef != "" {
		// One rule shared with ownerAccess: a profile or account backed by an
		// organization key is open iff the bound key itself is shared (on Engineer or
		// Business) and no allow/forbid binding restricts it. Stopping sharing on the
		// key closes every profile and account bound to it.
		recordShared, err := m.recordShared(ctx, tenant, profile.ProviderRecordRef)
		if err != nil {
			return err
		}
		shared = recordShared
	} else if profile.SharedProvider && m.sharedProvidersEdition() == nil {
		shared = true
	}
	mc := api.ModuleContext{Tenant: tenant, Principal: principal}
	if m.rt.ProfileAccess == nil {
		if shared || m.mayAdministerProfiles(ctx, mc) {
			return nil
		}
		return m.profileNotAssignedErr()
	}
	ok, err := m.rt.ProfileAccess.MayUse(ctx, tenant, principal, profileRef, driver)
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	if !ok {
		return m.profileNotAssignedErr()
	}
	// A provider key binding (source_type "profile", source_ref prv_...) holds in every
	// edition: if the key has allow bindings only its assignees and those of this profile
	// pass; if it has a forbid binding the forbidden person is refused; if it has no allow
	// binding it stays open when shared.
	if key := strings.TrimSpace(profile.ProviderRecordRef); key != "" {
		keyOK, kerr := m.keyAdmits(ctx, tenant, principal, profileRef, key)
		if kerr != nil {
			m.assignmentUnread(ctx, kerr)
			return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
		}
		if !keyOK {
			return m.profileNotAssignedErr()
		}
	}
	if shared {
		return nil
	}
	assigned := false
	if profileRef != "" {
		assigned, err = m.rt.ProfileAccess.Assigned(ctx, tenant, principal, profileRef)
		// A provider key assignment (source_ref prv_...) reaches every profile that runs on
		// that key, in every edition where the stored binding holds.
		if key := strings.TrimSpace(profile.ProviderRecordRef); err == nil && !assigned && key != "" {
			assigned, err = m.rt.ProfileAccess.Assigned(ctx, tenant, principal, key)
		}
	} else {
		if tools, ok := m.rt.ProfileAccess.(interface {
			AssignedTool(context.Context, model.TenantID, auth.Principal, string) (bool, error)
		}); ok {
			assigned, err = tools.AssignedTool(ctx, tenant, principal, driver)
		}
		// Assigning a provider key (prv_...) grants compatible tools that run on it unless a
		// tool assignment above (MayUse) refused this driver.
		if err == nil && !assigned && driver != "" {
			assigned, err = m.hasAssignedProviderRecordForDriver(ctx, tenant, principal, driver)
		}
	}
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	if assigned || m.mayAdministerProfiles(ctx, mc) {
		return nil
	}
	return m.profileNotAssignedErr()
}

// keyAdmits reports whether the assignments on key let principal use profileRef, which runs on
// it. An assignment on the key adds people: whoever was assigned the profile keeps it, and
// only a prohibition on the key takes it from them.
func (m *Module) keyAdmits(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, key string) (bool, error) {
	ok, err := m.rt.ProfileAccess.MayUse(ctx, tenant, principal, key, "")
	if err != nil || ok || profileRef == "" {
		return ok && err == nil, err
	}
	assigned, err := m.rt.ProfileAccess.Assigned(ctx, tenant, principal, profileRef)
	if err != nil || !assigned {
		return false, err
	}
	forbidden, err := m.rt.ProfileAccess.Forbidden(ctx, tenant, principal, key)
	return !forbidden && err == nil, err
}

// hasAssignedProviderRecordForDriver reports whether principal was directly assigned at least
// one active organization provider key (prv_...) that can serve driver.
func (m *Module) hasAssignedProviderRecordForDriver(ctx context.Context, tenant model.TenantID, principal auth.Principal, driver string) (bool, error) {
	if m.Data == nil || m.rt.ProfileAccess == nil {
		return false, nil
	}
	read := launchConfig(ctx)
	records, _, err := m.ListProviderRecords(read, tenant, ProviderRecordActive, "",
		model.Query{Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return false, err
	}
	mc := api.ModuleContext{Tenant: tenant, Principal: principal}
	for _, rec := range records {
		if rec.State != ProviderRecordActive || rec.OwnerAccountRef != "" || rec.OwnerRef != "" {
			continue
		}
		if !recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, driver) || resolveSkips(driver, rec.Kind) {
			continue
		}
		switch gerr := m.grantedKey(read, mc, rec.Ref); {
		case gerr == nil:
			return true, nil
		case errors.Is(gerr, ErrProfileNotAssigned):
			continue
		default:
			return false, gerr
		}
	}
	return false, nil
}

// A sole operator may use the installation login or a named, unclaimed vendor
// login (P1/P2/P4). AccountName identifies a provider account for claiming.
func (m *Module) soleOperatorLogin(ctx context.Context, tenant model.TenantID, principal auth.Principal, prof ProviderProfile) bool {
	if m.ActiveUserCount == nil || prof.OwnerRef != "" || prof.SharedProvider || prof.AuthSource != AuthSourceAccountHome || !auth.PersonRefOf(principal).Stable() {
		return false
	}
	if prof.AccountName == "" && !m.usesOwnToolLogin(tenant, prof.Driver, prof.AuthSource, prof.ConfigHome) {
		return false
	}
	if _, member := principal.RoleIn(tenant); !member && !principal.Superadmin {
		return false
	}
	if _, confined := principal.ConfinedWorkspaceIn(tenant); confined {
		return false
	}
	n, capped, err := m.ActiveUserCount(ctx, 1)
	return err == nil && !capped && n == 1
}

// MayUseModelAccount applies the session's owner and assignment rules to model
// observations from a configured account or from the installation's tool login.
func (m *Module) MayUseModelAccount(ctx context.Context, tenant model.TenantID, principal auth.Principal, ref, driver string) (bool, error) {
	var err error
	if ref == "" {
		err = m.checkProviderAssignment(ctx, tenant, principal, ProviderProfile{}, driver)
	} else {
		var prof ProviderProfile
		prof, err = m.GetProfile(ctx, tenant, ref)
		if err == nil {
			err = m.askProfileAccess(ctx, tenant, principal)(prof)
		}
	}
	if errors.Is(err, ErrProfileNotFound) || notTheirs(err) {
		return false, nil
	}
	return err == nil, err
}

// assignmentUnread is the one line for an assignment that could not be read. The caller
// refuses either way; a read that failed because the request's caller went away is not a
// fault to warn about (auth.CallerLeft), and the request is answered 408.
func (m *Module) assignmentUnread(ctx context.Context, err error) {
	auth.DecisionNotMade(ctx)
	if !auth.CallerLeft(ctx) {
		m.warnf("sessions: provider profile assignment could not be read", "err", redactErr(err))
	}
}

// askProfileAccess is the caller's launch question, bound to the authenticated principal: a
// login a person owns is theirs alone, a subscription seat runs for its one person
// (seatAccess), then the assignments.
func (m *Module) askProfileAccess(ctx context.Context, tenant model.TenantID, principal auth.Principal) func(ProviderProfile) error {
	// The profile row is the organization's launch configuration, read with the engine's
	// authority (launchConfig) as a person confined to a department holds no profile in
	// their own Scope; the owner and seat rules first (seatAccess), then the assignment rule of
	// profiles and tools, still decide for principal.
	read := launchConfig(ctx)
	allow := m.seatAccess(read, api.ModuleContext{Tenant: tenant, Principal: principal})
	return func(prof ProviderProfile) error {
		if err := allow(prof); err != nil {
			return err
		}
		return m.callerMayUse(read, tenant, principal, prof.Ref, prof.Driver)
	}
}

// ownerAccess is the shared owner policy for account/profile reads, lists and launches.
// A person's own account is theirs alone, in every edition, an administrator included: nobody
// else lists it, reads it or runs on it. A stored ownerless tool
// login stays usable on a one-person server. With more people, or an unreadable directory,
// only administrators can use it. A profile on a provider key nobody owns is the
// administrators' too, on a server of any size, until it is assigned (deny closed: a key
// nobody owns is never everyone's). Deliberately created Engineer shared accounts stay open,
// and a login or key an assignment names stays with its assignees. With adminMetadata (the
// account routes, accountMetadataAccess) a person's own vendor login is also an administrator
// of profiles' to see as metadata; a profile on a person's own key never is. A list reads the
// bounded person count at most once. The profile-administration question is asked only when
// its answer decides, at most once: its answer is retained as authorization evidence, so a
// call it decides nothing for must not leave one.
func (m *Module) ownerAccess(ctx context.Context, mc api.ModuleContext, adminMetadata bool) func(ProviderProfile) error {
	var adminOnce, countOnce sync.Once
	var admin, single bool
	isAdmin := func() bool {
		adminOnce.Do(func() { admin = m.mayAdministerProfiles(ctx, mc) })
		return admin
	}
	return func(prof ProviderProfile) error {
		if prof.OwnerRef != "" {
			err := ownerRefuses(prof, mc.Principal)
			if err != nil {
				if adminMetadata && prof.ProviderRecordRef == "" && prof.AuthSource != AuthSourceManagedInjection && isAdmin() {
					return nil
				}
				return err
			}
			ownKey, kerr := m.personalProfileUsesOwnKey(ctx, mc.Tenant, prof)
			if kerr != nil {
				return kerr
			}
			if ownKey {
				return nil
			}
			// Defense in depth: a personal profile pointing at an organization key falls
			// through to the ProviderRecordRef key rule below.
		}
		if prof.ProviderRecordRef != "" {
			// A key nobody owns: open when shared (Engineer/Business; MayUse still enforces
			// any per-key/profile/tool bindings), otherwise administrators and explicit assignees.
			if shared, err := m.recordShared(ctx, mc.Tenant, prof.ProviderRecordRef); err != nil {
				return err
			} else if shared {
				return nil
			}
			if isAdmin() {
				return nil
			}
			if err := m.assignedProfile(ctx, mc, prof); !errors.Is(err, ErrProfileNotAssigned) {
				return err // nil: assigned; anything else: the read failed, and says so
			}
			if m.rt.ProfileAccess != nil {
				if err := m.grantedKey(ctx, mc, prof.ProviderRecordRef); !errors.Is(err, ErrProfileNotAssigned) {
					return err
				}
			}
			return m.ownerlessKeyRefusal()
		}
		if prof.SharedProvider && prof.AuthSource != AuthSourceAccountHome {
			if m.sharedProvidersEdition() == nil || isAdmin() {
				return nil
			}
			if err := m.assignedProfile(ctx, mc, prof); !errors.Is(err, ErrProfileNotAssigned) {
				return err
			}
			return m.ownerlessKeyRefusal()
		}
		if prof.AuthSource != AuthSourceAccountHome {
			// Runs on no key and on nobody's login: open (MayUse still enforces any binding).
			return nil
		}
		countOnce.Do(func() {
			if m.ActiveUserCount != nil {
				n, capped, err := m.ActiveUserCount(ctx, 1)
				single = err == nil && !capped && n <= 1
			}
		})
		if single || isAdmin() {
			return nil
		}
		return m.assignedSeat(ctx, mc, prof)
	}
}

// assignedProfile is nil when an administrator assigned prof to the caller (a department, a
// group, the person): the assignment is the decision to share it, and the callers pair this
// with callerMayUse, which refuses everyone it was not assigned to. Asked for the profile
// alone: a tool's assignment does not share this account or key, and an assignment that
// cannot be read, or no assignments at all, shares nothing.
func (m *Module) assignedProfile(ctx context.Context, mc api.ModuleContext, prof ProviderProfile) error {
	if m.rt.ProfileAccess != nil {
		assigned, err := m.rt.ProfileAccess.Assigned(ctx, mc.Tenant, mc.Principal, prof.Ref)
		if err != nil {
			// An assignment that cannot be read shares nothing, and it is an internal
			// failure, said as one: never "not assigned", never another edition's refusal.
			m.assignmentUnread(ctx, err)
			return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
		}
		if assigned {
			return nil
		}
	}
	return m.profileNotAssignedErr()
}

// accountMetadataAccess is ownerAccess for the account routes: a person's own login (the
// tool's own sign-in, not a profile on a key) is also an administrator of profiles' to see
// as metadata (references and labels, never homes or transcripts) and to sign out or retire,
// as offboarding needs. It never runs a session for them (askProfileAccess asks ownerAccess),
// and a profile on a person's own key is never shown to anyone else, an administrator
// included.
func (m *Module) accountMetadataAccess(ctx context.Context, mc api.ModuleContext) func(ProviderProfile) error {
	return m.ownerAccess(ctx, mc, true)
}

// grantedKey checks that the caller was assigned key itself and that the key's own bindings do
// not refuse them. An unreadable assignment is a 503, never "not assigned".
func (m *Module) grantedKey(ctx context.Context, mc api.ModuleContext, key string) error {
	assigned, err := m.rt.ProfileAccess.Assigned(ctx, mc.Tenant, mc.Principal, key)
	if err == nil && assigned {
		assigned, err = m.rt.ProfileAccess.MayUse(ctx, mc.Tenant, mc.Principal, key, "")
	}
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	if !assigned {
		return m.profileNotAssignedErr()
	}
	return nil
}

// ownerRefuses refuses everyone but its owner a profile that is one person's own login (the
// vendors tie a subscription to one person). It sits under the assignments: an administrator
// or an assignment never hands one person's login to another.
func ownerRefuses(prof ProviderProfile, principal auth.Principal) error {
	if prof.OwnerRef == "" || auth.PersonRefOf(principal).User == prof.OwnerRef {
		return nil
	}
	return ErrProfileNotAssigned
}

// refuseAnotherPersonsRun is ownerRefuses for a session: one that runs on a person's own
// login is acted on by that person only, in every edition. A run with no profile runs on
// nobody's login.
func (m *Module) refuseAnotherPersonsRun(ctx context.Context, tenant model.TenantID, rec model.Record, principal auth.Principal) error {
	_, err := m.checkRunLoginOwner(ctx, tenant, rec, principal)
	return err
}

// checkRunLoginOwner uses the launch-time owner whenever the run recorded one.
// An ownerless login can later become personal. A decision based on its current
// profile returns the exact row version so a write can keep that decision stable.
func (m *Module) checkRunLoginOwner(ctx context.Context, tenant model.TenantID, rec model.Record, principal auth.Principal) (store.AuthorizationFactRef, error) {
	var fact store.AuthorizationFactRef
	if owner := rec.String(colRunProfileOwnerRef); owner != "" {
		return fact, ownerRefuses(ProviderProfile{OwnerRef: owner}, principal)
	}
	ref := storedProfileSnapshot(rec).ProfileID
	if ref == "" {
		return fact, nil
	}
	// The run's profile is its configuration, read with the engine's authority (launchConfig)
	// to tell whose login it runs on: a person confined to a department, whose Scope holds
	// no profile, acts on their own session too. The rule below is unchanged.
	profile, err := m.profileRecord(launchConfig(ctx), tenant, ref)
	if errors.Is(err, ErrProfileNotFound) {
		// Whose login its process holds cannot be told. Only the launcher acts.
		if launches(rec, principal) {
			return fact, nil
		}
		return fact, ErrProfileNotAssigned
	}
	if err != nil {
		return fact, err
	}
	fact = store.AuthorizationFactRef{Kind: providerProfileKind, ID: model.ID(profile.String(model.ColID)), Version: profile.Int(model.ColVersion)}
	return fact, ownerRefuses(ProviderProfile{OwnerRef: profile.String(colPPOwnerRef)}, principal)
}

// reachesRun is the owner rule of one session, whatever login it runs on and whichever door
// asks it (the run routes, the in-process ports, git publication): a session belongs to the
// person who started it, and another person reaches it only under oversight. admin answers
// whether caller is admitted for sessions:run:admin on the run, and is asked only when the
// caller did not launch it. It is readableRuns asked of one stored run, so the run list,
// every read, the streams and every act answer the same: who launched it reaches it
// (ownRunsOf), an administrator under Business oversight (Dependencies.SteerOthers)
// reaches every session, an administrator reaches the sessions no person's account is
// recorded on, and anyone else does not. A colleague who shares the folder and the
// organization's login is anyone else, and so is a credential with no account on a run it
// did not launch: an empty launcher is not its empty account.
func (m *Module) reachesRun(rec model.Record, caller auth.Principal, admin func() bool) bool {
	if readsRun(ownRunsOf(caller), rec) {
		return true
	}
	return admin() && (rec.String(colRunLauncherUserID) == "" || m.overseesOthers())
}

// overseesOthers reports whether the Business edition's oversight is on for this call.
func (m *Module) overseesOthers() bool {
	return m.rt.SteerOthers != nil && m.rt.SteerOthers() == nil
}

// launches reports whether principal is the person who launched rec: a run no person
// launched, and a credential with no account, launch nothing.
func launches(rec model.Record, principal auth.Principal) bool {
	launcher := rec.String(colRunLauncherUserID)
	return launcher != "" && launcher == principal.UserID.String()
}

// refuseUnreachedRun is reachesRun for a run route: the admin question goes to the
// admission seam on the resource the route authorized, and a run the caller does not reach
// is store.ErrNotFound, which the routes write as the same 404 an unknown run gets.
func (m *Module) refuseUnreachedRun(ctx context.Context, mc api.ModuleContext, rec model.Record) error {
	return m.refuseUnreachedRunAs(ctx, mc, rec, false)
}

// refuseUnreachedRunAs is refuseUnreachedRun for a route that reads what the session is or
// stops it (overseen): a caller who reads sessions for what they are under oversight
// (oversightReads) reaches it there as an administrator does. A caller who reaches it in
// no way gets the 404 an unknown run gets, the stop included.
func (m *Module) refuseUnreachedRunAs(ctx context.Context, mc api.ModuleContext, rec model.Record, overseen bool) error {
	admin := func() bool {
		return mc.Admits(ctx, permRunAdmin, mc.Resource) || overseen && m.oversightReads(ctx, mc, mc.Resource)
	}
	if !m.reachesRun(rec, mc.Principal, admin) {
		return store.ErrNotFound
	}
	return nil
}

// refuseUnreachedRunFor is reachesRun for a door outside the run routes: the in-process
// ports the Business session cockpit calls from its person routes (DeliverRuntimeInput*,
// InterruptRuntimeAttemptFor, StopManagedRun). The caller must carry a person: a principal
// with no account is refused, deny closed. The admin question goes to the engine's
// authorizer (WorkAuthorizer, boot.go) on the run's stored resource, the question the run
// routes ask the admission seam; with no authorizer wired the answer is no.
func (m *Module) refuseUnreachedRunFor(ctx context.Context, tenant model.TenantID, rec model.Record, principal auth.Principal) error {
	if principal.UserID.IsZero() {
		return errRunPersonRequired
	}
	admin := func() bool {
		return m.WorkAuthorizer != nil && m.WorkAuthorizer.Authorize(ctx, auth.Request{
			Principal: principal, Tenant: tenant, Permission: permRunAdmin, Resource: runResource(rec),
		}).Allow
	}
	if !m.reachesRun(rec, principal, admin) {
		return store.ErrNotFound
	}
	return nil
}

// disclosesRun is the run routes' read rule for telling a refused act or output read from
// an absent run (api.EntityRef.DeniedReadReaches): a role's sessions:run:read does not make
// another person's session readable, the owner rule does (reachesRun). Only a caller who
// reaches the run learns it exists from a 403; anyone else gets the 404 its read answers.
// It reads nothing: the route hands it the row it read (nil when absent). The administrator
// question is asked for an absent run too, so a present run costs the policy engine no
// more than an absent one. Like AuthorizeDisclosure alongside it in core/api, this is a
// denial-presentation probe invoked before route authorization even on allowed reads and
// must not emit authorization audit noise.
func (m *Module) disclosesRun(ctx context.Context, caller auth.Principal, tenant model.TenantID, res auth.ResourceAttrs, row model.Record) bool {
	admin := m.WorkAuthorizer != nil && m.WorkAuthorizer.Authorize(auth.WithAuthorizationRecording(ctx, nil), auth.Request{
		Principal: caller, Tenant: tenant, Permission: permRunAdmin, Resource: res,
	}).Allow
	return row != nil && m.reachesRun(row, caller, func() bool { return admin })
}

// errRunPersonRequired refuses a door that acts on a run for a caller with no account.
var errRunPersonRequired = errors.New("sessions: a person acts on a session; this caller carries none")

// launcherOnlyRoutes are the acts that take a session's conversation into another account:
// a handoff writes its transcript into the target profile's home and starts a new session
// the caller launches, and a move copies the tool's own conversation files into the target
// profile's home (which can be the caller's login, locking the launcher out). They are the
// launcher's only, an administrator under oversight included: oversight reads a session and
// acts on it, it never takes the conversation into someone else's account.
var launcherOnlyRoutes = map[string]bool{
	http.MethodPost + " /runs/{ref}/handoff": true,
	http.MethodPost + " /runs/{ref}/move":    true,
	http.MethodPost + " /runs/{ref}/switch":  true,
}

// notOverseenRoutes are the run routes under sessions:run:read that the read of what sessions
// are (sessions:oversight:read) does not reach: they show what runs inside a session, not what
// it is. The ports its tools listen on name its servers.
var notOverseenRoutes = map[string]bool{
	http.MethodGet + " /runs/{ref}/preview": true,
}

// contentRunRoutes are the run routes registered under a write permission that still read
// the session's conversation: they obey the same readsContent rule as sessions:output:read
// routes so oversight never reads or titles another person's transcript.
var contentRunRoutes = map[string]bool{
	http.MethodPost + " /runs/{ref}/title": true,
}

// ownedRunRoutes is the one owner gate of the run routes: every route on one run, a read or
// an act, asks refuseUnreachedRun before its handler runs, so a route added later is gated
// too and a session another person cannot read cannot be stopped, cut, moved, handed off,
// committed in or previewed by them either, whatever grant names the act: a run the caller
// does not reach answers every act with the 404 its read answers. Two routes narrow it:
// a handoff and a move are the launcher's only (launcherOnlyRoutes). A
// route that acts on the run (sessions:run:write, sessions:stop:write, sessions:git:write,
// sessions:run:admin) also asks refuseAnotherPersonsRun: a session on a person's own login
// is acted on by that person only, an administrator under oversight included. The engine
// has already answered an unknown or concealed run with its 404. A route that reaches the
// folder of the session also asks what the caller may do in it now (folderActs).
type ownedRunRoutes struct {
	api.RouteRegistrar
	m *Module
}

func (o ownedRunRoutes) HandleEntity(method, pattern string, perm auth.Permission, ref api.EntityRef, h api.ModuleHandler) {
	if ref.Kind == runKind {
		next, param := h, ref.IDParam
		acts := perm != permRunRead && perm != permRunOutput
		content := perm == permRunOutput || contentRunRoutes[method+" "+pattern]
		launcherOnly := launcherOnlyRoutes[method+" "+pattern] || perm == permTerminal
		// What a session is (its metadata) and its stop are reached under oversight by a
		// caller who reads sessions for what they are, as by an administrator; nothing else
		// is. The ports a session's tools listen on (GET /runs/{ref}/preview) are what runs
		// inside it, not what it is.
		overseen := perm == permRunRead && !notOverseenRoutes[method+" "+pattern] || perm == permRunStop
		changesFolder, reachesFolder := folderActs[method+" "+pattern]
		h = func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
			rec, err := o.m.loadRun(r.Context(), mc.Tenant, chi.URLParam(r, param))
			if err == nil {
				err = o.m.refuseUnreachedRunAs(r.Context(), mc, rec, overseen)
			}
			if err == nil && launcherOnly && !launches(rec, mc.Principal) {
				err = store.ErrNotFound
			}
			// A session's content is its launcher's: oversight reaches another person's run for
			// what it is, and a read of its words or output answers as for a run not reached.
			if err == nil && content && !readsContent(rec, mc.Principal) {
				err = store.ErrNotFound
			}
			// In the very envelope the engine answers an unknown run with (not this module's own
			// 404): another code would tell the caller that the session exists.
			if runMissing(err) {
				o.logRefused(w, r, method, pattern, param, err)
				status, body, _ := api.StoreErrorBodyForRequest(r.Context(), store.ErrNotFound)
				writeJSON(w, status, body)
				return
			}
			if err == nil && acts {
				err = o.m.refuseAnotherPersonsRun(r.Context(), mc.Tenant, rec, mc.Principal)
			}
			// A run another person started is reached here only under Business oversight: the
			// request is in the record before it is served, and is refused when it cannot be
			// (run_oversight_record.go).
			if err == nil && reachedByOversight(rec, mc.Principal) {
				action := auditRunOversightRead
				if acts {
					action = auditRunOversightAct
				}
				err = recordRunOversight(r.Context(), mc, action, method+" "+pattern, rec)
			}
			if err == nil && reachesFolder {
				err = o.m.refuseActInLostFolder(r.Context(), mc, rec, changesFolder)
			}
			if err != nil {
				o.logRefused(w, r, method, pattern, param, err)
				writeRunErr(w, r, err)
				return
			}
			// A person reads what their own session costs, in every edition: the money
			// permission governs only what other people's sessions cost (run_money.go).
			if ownsRun(rec, mc.Principal) {
				w = ownMoneyWriter{w}
			}
			next(w, r, mc)
		}
	}
	o.RouteRegistrar.HandleEntity(method, pattern, perm, ref, h)
}

// logRefused logs an interrupt that the gate refused; the other routes log nothing here.
func (o ownedRunRoutes) logRefused(w http.ResponseWriter, r *http.Request, method, pattern, param string, err error) {
	if method == http.MethodPost && pattern == "/runs/{ref}/interrupt" {
		o.m.logInterruptFailure(r.Context(), w, chi.URLParam(r, param), "authorization", err)
	}
}

// refuseAnotherPersonsInput is the owner gate of the input ports a channel or the Business
// session cockpit delivers a person's message through (DeliverRuntimeInput,
// DeliverRuntimeInputChecked): it is asked of the person the entry authorized, before the
// run is locked or touched. The session's owner rule first, as on the run routes: a run the
// person does not reach is the port's answer for a run it cannot read, and a caller with no
// person is refused. Then the owned-login rule.
func (m *Module) refuseAnotherPersonsInput(ctx context.Context, request RuntimeInputRequest) error {
	rec, err := m.loadRun(ctx, request.Target.Tenant, request.Target.RunRef)
	if err != nil {
		// The port's own answer for a run it cannot read.
		return errors.Join(ErrRuntimeInputTarget, err)
	}
	principal := request.Authority.Entry.Principal
	if err := m.refuseUnreachedRunFor(ctx, request.Target.Tenant, rec, principal); err != nil {
		if errors.Is(err, errRunPersonRequired) {
			return errors.Join(ErrRuntimeInputAuthority, err)
		}
		return errors.Join(ErrRuntimeInputTarget, err)
	}
	return m.refuseAnotherPersonsRun(ctx, request.Target.Tenant, rec, principal)
}

// requireProfileAccess answers the routes that act on one profile by its reference: a
// profile the caller is not assigned does not exist for it (the same 404 as an unknown
// reference). An unknown or malformed reference has nothing to hide, so it passes and the
// route gives the answer it always gave.
func (m *Module) requireProfileAccess(ctx context.Context, mc api.ModuleContext, ref string) error {
	_, _, err := m.authorizedProfile(ctx, mc, ref)
	return err
}

// readableProfile is requireProfileAccess for the routes that only read one profile (itself, its
// models, its launch readiness, the tool programs seen for it), and returns the context they read
// it with. A profile assigned to a person's department is the organization's, so the Scope of a
// person confined to that department holds no row of it: the read uses the engine's authority, as
// the preview and the launch that name the same profile do (launchConfig), after the owner and
// assignment rules above admit the person. What those rules refuse stays not found.
func (m *Module) readableProfile(ctx context.Context, mc api.ModuleContext, ref string) (context.Context, error) {
	ctx = launchConfig(ctx)
	return ctx, m.requireProfileAccess(ctx, mc, ref)
}

// authorizedProfile is requireProfileAccess returning the profile its decision read, so that
// a write can recheck in its own transaction that the owner it was admitted on still holds.
// found is false when the reference has nothing to hide and the route answers as it always did.
func (m *Module) authorizedProfile(ctx context.Context, mc api.ModuleContext, ref string) (ProviderProfile, bool, error) {
	prof, err := m.GetProfile(ctx, mc.Tenant, ref)
	if err != nil {
		if errors.Is(err, ErrProfileNotFound) {
			return ProviderProfile{}, false, nil
		}
		return ProviderProfile{}, false, err
	}
	// Another person's own login, an organization's login that is not the caller's, and a
	// key's profile nobody gave them do not exist for the caller (ownerAccess); then the
	// assignment rule. A read that failed is not a refusal: it answers as the failure it is.
	if err := m.ownerAccess(ctx, mc, false)(prof); err != nil {
		if notTheirs(err) {
			return ProviderProfile{}, false, ErrProfileNotFound
		}
		return ProviderProfile{}, false, err
	}
	err = m.callerMayUse(ctx, mc.Tenant, mc.Principal, prof.Ref, prof.Driver)
	if errors.Is(err, ErrProfileNotAssigned) {
		return ProviderProfile{}, false, ErrProfileNotFound
	}
	if err != nil {
		return ProviderProfile{}, false, err
	}
	return prof, true, nil
}

// RequireProfileAssigned is requireProfileAccess for the skills routes that pin, read or list
// the skills of one profile: a profile the principal is not assigned answers as a route the
// principal may not use, which those routes conceal as a missing target. An unknown reference
// passes and keeps the answer the target read gives it.
func (m *Module) RequireProfileAssigned(ctx context.Context, tenant model.TenantID, p auth.Principal, ref string) error {
	err := m.requireProfileAccess(ctx, api.ModuleContext{Tenant: tenant, Principal: p}, ref)
	if errors.Is(err, ErrProfileNotFound) {
		return auth.ErrRouteDenied
	}
	return err
}

// requireAccountAccess is requireProfileAccess for the account routes whose unknown
// reference answers "provider account not found": a profile the caller is not assigned
// answers the same.
func (m *Module) requireAccountAccess(ctx context.Context, mc api.ModuleContext, ref string) error {
	prof, err := m.GetProfile(ctx, mc.Tenant, ref)
	if err == nil && prof.OwnerRef != "" {
		// A person's own account: theirs, or an administrator's to see as metadata.
		if m.accountMetadataAccess(ctx, mc)(prof) != nil {
			return ErrAccountNotFound
		}
		return nil
	}
	err = m.requireProfileAccess(ctx, mc, ref)
	if errors.Is(err, ErrProfileNotFound) {
		return ErrAccountNotFound
	}
	return err
}

// mayListProfile is the listing rule of profiles and accounts: a person's own login is listed
// for that person alone; one nobody owns keeps the owner and assignment rules. It refuses
// with ErrProfileNotAssigned, which a listing hides.
func (m *Module) mayListProfile(ctx context.Context, mc api.ModuleContext) func(ProviderProfile) error {
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	return m.listProfilesBy(probeCtx, mc, m.ownerAccess(probeCtx, mc, false))
}

// mayListAccount is mayListProfile for the account routes: a person's own vendor login is also
// listed for an administrator of profiles, as metadata (accountMetadataAccess).
func (m *Module) mayListAccount(ctx context.Context, mc api.ModuleContext) func(ProviderProfile) error {
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	return m.listProfilesBy(probeCtx, mc, m.accountMetadataAccess(probeCtx, mc))
}

func (m *Module) listProfilesBy(ctx context.Context, mc api.ModuleContext, allow func(ProviderProfile) error) func(ProviderProfile) error {
	return func(p ProviderProfile) error {
		if err := allow(p); err != nil {
			var edition *api.EditionRequiredError
			if errors.As(err, &edition) {
				return ErrProfileNotAssigned
			}
			return err
		}
		if p.OwnerRef == "" {
			err := m.callerMayUse(ctx, mc.Tenant, mc.Principal, p.Ref, p.Driver)
			var edition *api.EditionRequiredError
			if errors.As(err, &edition) {
				return ErrProfileNotAssigned
			}
			return err
		}
		return nil
	}
}

// requireToolAccess refuses a tool the caller was not assigned.
func (m *Module) requireToolAccess(ctx context.Context, mc api.ModuleContext, driver string) error {
	return m.callerMayUse(ctx, mc.Tenant, mc.Principal, "", driver)
}

// ownToolMayUse is the tool question for the caller's own account of it, made or used: a
// person's own login is theirs, but the tool is still the organization's to assign, so one
// withdrawn from them (MayUse) is not reached through an account of their own. It asks no
// assignment of an organization login (checkProviderAssignment): the account is nobody
// else's.
func (m *Module) ownToolMayUse(ctx context.Context, tenant model.TenantID, principal auth.Principal, driver string) error {
	if m.rt.ProfileAccess == nil {
		return nil
	}
	ok, err := m.rt.ProfileAccess.MayUse(ctx, tenant, principal, "", driver)
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	if !ok {
		return m.profileNotAssignedErr()
	}
	return nil
}

// requireOwnTool is requireNamedTool for the route that makes the caller's own account of a
// tool (POST /provider-accounts/mine): the account does not exist yet, so the question is the
// one using it asks (ownToolMayUse), not the organization login's assignment.
func (m *Module) requireOwnTool(ctx context.Context, mc api.ModuleContext, driverIn string) error {
	driver, _, err := resolveDriver(driverIn)
	if err != nil {
		return nil
	}
	return m.ownToolMayUse(ctx, mc.Tenant, mc.Principal, driver)
}

// requireNamedTool refuses the tool a request names (a driver key, as the resolve and
// preview routes take it), before a profile of it is chosen or made. Only a session tool can
// be assigned (sourcescope refuses any other key), so a name that is none is not limited and
// keeps the answer the call that follows would give: a 400 from resolve and preview, a profile
// made as before from the create routes.
func (m *Module) requireNamedTool(ctx context.Context, mc api.ModuleContext, driverIn string) error {
	driver, _, err := resolveDriver(driverIn)
	if err != nil {
		return nil
	}
	return m.requireToolAccess(ctx, mc, driver)
}

// visibleOrOwnKey keeps the readiness of the tools the caller may use (visibleTo), and of a
// tool whose organization login they were not given but that runs on a key they added
// themselves and is not withdrawn from them (ownToolMayUse): that tool is theirs to start on,
// with their key (withOwnKeys fills it in), as its resolve answers. Before, such a tool was left
// out of the answer and New session said only «cannot start yet» until an account of the
// tool happened to exist. own is the caller's own context: their keys are read as theirs.
func (m *Module) visibleOrOwnKey(read, own context.Context, mc api.ModuleContext, tools []ToolReadiness) ([]ToolReadiness, error) {
	out := make([]ToolReadiness, 0, len(tools))
	for _, t := range tools {
		var err error
		if t.Reason == ResolveOwnLogin {
			// The server's default tool login is judged by the tool login's own assignment
			// (never by the caller holding an own API key): otherwise a non-admin with an
			// own API key would be handed the administrator's own_login readiness and usage
			// windows instead of their own key.
			err = m.checkProviderAssignment(read, mc.Tenant, mc.Principal, ProviderProfile{}, t.Driver)
		} else {
			err = m.callerMayUse(read, mc.Tenant, mc.Principal, "", t.Driver)
		}
		if err == nil {
			out = append(out, t)
			continue
		}
		if !errors.Is(err, ErrProfileNotAssigned) {
			return nil, err
		}
		_, ok, kerr := m.ownKeyOf(own, mc, t.Driver)
		if kerr != nil {
			return nil, kerr
		}
		if !ok {
			continue
		}
		if err := m.ownToolMayUse(read, mc.Tenant, mc.Principal, t.Driver); errors.Is(err, ErrProfileNotAssigned) {
			continue
		} else if err != nil {
			return nil, err
		}
		switch {
		case t.Code == resolveCodeToolNotInstalled:
			// Not installed is said as it is (it names nothing of the organization's).
			out = append(out, ToolReadiness{Driver: t.Driver, Code: t.Code, Message: t.Message})
		case t.Ready || t.Code == resolveCodeNothingToRunOn || t.Code == resolveCodeKeyRefused || t.Code == resolveCodeAtLimit:
			// Installed, and only the organization's login or key stood in the way (none, a key
			// its provider refused, accounts at their limit): the caller's key answers
			// (withOwnKeys), as their resolve does, never what the organization's runs on.
			out = append(out, ToolReadiness{Driver: t.Driver, Code: resolveCodeNothingToRunOn})
		}
		// Any other answer could name the organization's key: it stays the caller's to ask
		// the resolve for.
	}
	return out, nil
}

// visibleTo keeps the entries of a listing the caller may use. key reports the profile
// reference and driver of one entry. An unreadable assignment fails the listing rather
// than hiding or showing an entry by guess.
func visibleTo[T any](ctx context.Context, m *Module, mc api.ModuleContext, items []T, key func(T) (profileRef, driver string)) ([]T, error) {
	return visibleBy(items, mayUseEntry(ctx, m, mc, key))
}

// visibleBy keeps the entries allow does not refuse as somebody else's (notTheirs); any other error
// fails the listing.
func visibleBy[T any](items []T, allow func(T) error) ([]T, error) {
	out := make([]T, 0, len(items))
	for _, item := range items {
		err := allow(item)
		if err == nil {
			out = append(out, item)
		} else if !notTheirs(err) {
			return nil, err
		}
	}
	return out, nil
}

// mayUseEntry is allow for an entry that names a profile and a driver.
func mayUseEntry[T any](ctx context.Context, m *Module, mc api.ModuleContext, key func(T) (profileRef, driver string)) func(T) error {
	return func(item T) error {
		ref, driver := key(item)
		return m.callerMayUse(ctx, mc.Tenant, mc.Principal, ref, driver)
	}
}

// eachProfileOnRecord calls fn for the profiles that run on a provider record, until fn
// reports it is done. A retired profile runs nothing, so only a caller that wants the record's
// whole history asks for them.
func (m *Module) eachProfileOnRecord(ctx context.Context, tenant model.TenantID, recordRef string, withRetired bool, fn func(ProviderProfile) (done bool, err error)) error {
	q := model.Query{Limit: 100, Filters: []model.Filter{eq(colPPProviderRecordRef, recordRef)}}
	for {
		profiles, page, err := m.ListProfiles(ctx, tenant, "", q)
		if err != nil {
			return err
		}
		for _, p := range profiles {
			if p.State == ProfileRetired && !withRetired {
				continue
			}
			if done, err := fn(p); err != nil || done {
				return err
			}
		}
		if !page.HasMore {
			return nil
		}
		if page.Cursor == "" {
			// An unread rest is not an empty one: stopping here would read "no profile limits
			// this key" for profiles never looked at.
			return &runErr{http.StatusServiceUnavailable, "provider profile listing could not be read to its end"}
		}
		q.Cursor = page.Cursor
	}
}

// requireRecordAccess keeps the model path with the assignment. A provider record (the
// key a profile's managed launches run on) that a person added is theirs alone
// (ownedRecordRefuses). One nobody owns is its administrators' (sessions:provider:admin),
// deny closed: anyone else reaches it only through a live profile on it they may use, one an
// administrator assigned them or a deliberately shared one (ownerAccess, callerMayUse). A key
// no profile is given to is nobody else's, whether or not this deployment has assignments.
// A retired profile runs nothing, so it never makes a key usable.
//
// shortcut: each key asked costs one profile listing and two resolver reads per profile on it,
// also when nothing was assigned; fine at tens of keys. Short-circuit on "no profile or tool
// binding stored for this tenant" if a measurement ever shows the record lists slow.
func (m *Module) requireRecordAccess(ctx context.Context, mc api.ModuleContext, recordRef string) error {
	// A person's own record is theirs alone, assignments or not (provider_record_owner.go).
	if err := m.ownedRecordRefuses(ctx, mc.Tenant, mc.Principal, recordRef); err != nil {
		return err
	}
	if recordRef == "" {
		return nil
	}
	account, person, err := m.recordOwners(ctx, mc.Tenant, recordRef)
	if err != nil {
		return err
	}
	if account != "" || person != "" {
		// Its owner: ownedRecordRefuses let them through.
		return nil
	}
	// listed: the key's own assignments, when it has any, admit the caller. Someone they leave
	// out still reaches the key through a profile on it they were assigned (keyAdmits, below).
	listed := true
	if m.rt.ProfileAccess != nil {
		var kerr error
		listed, kerr = m.rt.ProfileAccess.MayUse(ctx, mc.Tenant, mc.Principal, recordRef, "")
		if kerr != nil {
			m.assignmentUnread(ctx, kerr)
			return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
		}
	}
	shared, err := m.recordShared(ctx, mc.Tenant, recordRef)
	if err != nil {
		return err
	}
	// Shared, and no binding on the key leaves the caller out: open. A binding on one tool
	// or profile limits that tool or profile, not the key.
	if shared && listed {
		return nil
	}
	// Otherwise: its assignees', whoever may use a live profile on it, and its administrators'.
	if m.rt.ProfileAccess != nil && listed {
		if err := m.grantedKey(ctx, mc, recordRef); err == nil {
			return nil
		} else if !errors.Is(err, ErrProfileNotAssigned) {
			return err
		}
	}
	allow := m.ownerAccess(ctx, mc, false)
	var usable, denied bool
	err = m.eachProfileOnRecord(ctx, mc.Tenant, recordRef, true, func(p ProviderProfile) (bool, error) {
		err := m.callerMayUse(ctx, mc.Tenant, mc.Principal, p.Ref, p.Driver)
		switch {
		case err == nil:
			usable = p.State != ProfileRetired && allow(p) == nil
			return usable, nil
		case errors.Is(err, ErrProfileNotAssigned):
			denied = true
			return false, nil
		default:
			return false, err
		}
	})
	switch {
	case err != nil:
		return err
	case usable:
		return nil
	case denied, !listed:
		return m.profileNotAssignedErr()
	case m.mayAdministerProviders(ctx, mc):
		return nil
	}
	return m.profileNotAssignedErr()
}

// mayAdministerProviders reports whether the caller holds the tenant-wide
// sessions:provider:admin, the administration of the keys nobody owns, and is not confined to
// one workspace. No authorizer wired is a no.
func (m *Module) mayAdministerProviders(ctx context.Context, mc api.ModuleContext) bool {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return false
	}
	q := auth.Request{
		Principal: mc.Principal, Tenant: mc.Tenant,
		Permission: permProviderAdmin, Resource: auth.ResourceFor(permProviderAdmin),
	}
	// A request asks its own admission; a caller outside one (the models list) the authorizer.
	if mc.Admission != nil {
		return mc.Admission(ctx, q)
	}
	return m.WorkAuthorizer != nil && m.WorkAuthorizer.Authorize(ctx, q).Allow
}

// addressedRecord is the record a route acts on for the caller. A record the caller may use no
// profile on is addressed as a reference nothing has, so every route answers it exactly as it
// answers an unknown record, whatever the body or the wiring: the same checks in the same order.
func (m *Module) addressedRecord(ctx context.Context, mc api.ModuleContext, ref string) (string, error) {
	err := m.requireRecordAccess(ctx, mc, ref)
	if errors.Is(err, ErrProfileNotAssigned) {
		return providerRecordRefPrefix + model.NewID().String(), nil
	}
	return ref, err
}

// MayUseProviderRecord reports whether principal may see the provider record ref, by the rule
// of the record's own routes. The models list asks it for the entries that are a record and
// nothing else. An unreadable assignment is an error, never a yes.
func (m *Module) MayUseProviderRecord(ctx context.Context, tenant model.TenantID, principal auth.Principal, ref string) (bool, error) {
	err := m.requireRecordAccess(ctx, api.ModuleContext{Tenant: tenant, Principal: principal}, ref)
	if errors.Is(err, ErrProfileNotAssigned) {
		return false, nil
	}
	return err == nil, err
}

// dropProfilelessOrgKeysForNonWriters clears readiness on profileless organization keys for
// callers who cannot create profiles (department-confined users whose sessions:profile:write
// is stripped, and viewers), so readiness never advertises a key they cannot launch on or
// discloses its name/ref. If the caller has an active prepared profile on the key for the
// driver, readiness stays intact; otherwise it falls back to nothing-to-run-on (so withOwnKeys
// can still offer the caller's own key, and withUsableKey omits it if none exists).
func (m *Module) dropProfilelessOrgKeysForNonWriters(read, callerCtx context.Context, mc api.ModuleContext, tools []ToolReadiness) ([]ToolReadiness, error) {
	if m.mayMaterializeOrgProfile(callerCtx, mc) {
		return tools, nil
	}
	allow := m.ownerAccess(read, mc, false)
	out := make([]ToolReadiness, len(tools))
	copy(out, tools)
	for i, t := range out {
		if !t.Ready || t.Provider == nil || t.Provider.OwnerRef != "" {
			continue
		}
		hasPrepared := false
		err := m.eachProfileOnRecord(read, mc.Tenant, t.Provider.Ref, false, func(p ProviderProfile) (bool, error) {
			if p.State != ProfileActive || p.Driver != t.Driver {
				return false, nil
			}
			if aerr := allow(p); aerr != nil {
				var edition *api.EditionRequiredError
				if errors.Is(aerr, ErrProfileNotAssigned) || errors.As(aerr, &edition) {
					return false, nil
				}
				return false, aerr
			}
			if cerr := m.callerMayUse(read, mc.Tenant, mc.Principal, p.Ref, p.Driver); cerr != nil {
				var edition *api.EditionRequiredError
				if errors.Is(cerr, ErrProfileNotAssigned) || errors.As(cerr, &edition) {
					return false, nil
				}
				return false, cerr
			}
			hasPrepared = true
			return true, nil
		})
		if err != nil {
			return nil, err
		}
		if !hasPrepared {
			out[i] = ToolReadiness{
				Driver:         t.Driver,
				Code:           resolveCodeNothingToRunOn,
				providerDenied: true,
			}
		}
	}
	return out, nil
}

// hasInaccessibleOrgKeyForDriver reports whether at least one active, driver-compatible
// ownerless organization provider key exists in the tenant that mc was refused access to.
func (m *Module) hasInaccessibleOrgKeyForDriver(ctx context.Context, mc api.ModuleContext, driverIn string) (bool, error) {
	if m.Data == nil {
		return false, nil
	}
	driver, _, err := resolveDriver(driverIn)
	if err != nil {
		return false, nil
	}
	records, _, err := m.ListProviderRecords(ctx, mc.Tenant, ProviderRecordActive, "",
		model.Query{Limit: 500, Sort: []model.Sort{{Column: model.ColCreatedAt}}})
	if err != nil {
		return false, err
	}
	for _, rec := range records {
		if rec.State != ProviderRecordActive || rec.OwnerAccountRef != "" || rec.OwnerRef != "" {
			continue
		}
		if !recordServesDriver(rec.Kind, rec.BaseURL, rec.Service, driver) || resolveSkips(driver, rec.Kind) {
			continue
		}
		rerr := m.requireRecordAccess(ctx, mc, rec.Ref)
		if rerr == nil {
			continue
		}
		var edition *api.EditionRequiredError
		if errors.Is(rerr, ErrProfileNotAssigned) || errors.As(rerr, &edition) {
			return true, nil
		}
		return false, rerr
	}
	return false, nil
}

// withUsableKey keeps the tools whose readiness the caller may be told. A tool that would run
// on a key (not on its own login) is shown to who may use a profile on that key, as the preview
// shows it: the answer names the key, its default model and its model list.
func (m *Module) withUsableKey(ctx context.Context, mc api.ModuleContext, tools []ToolReadiness) ([]ToolReadiness, error) {
	out := make([]ToolReadiness, 0, len(tools))
	for _, t := range tools {
		if t.providerDenied {
			continue
		}
		if t.Provider != nil {
			if err := m.requireRecordAccess(ctx, mc, t.Provider.Ref); errors.Is(err, ErrProfileNotAssigned) {
				continue
			} else if err != nil {
				return nil, err
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// withOwnKeys names the key the caller added wherever a start that names no profile runs on it,
// so what the readiness says and what the start does agree: the launch decision takes a key of
// the caller's before any of the organization's (decideLaunchAs). That is a tool the tenant's
// rule has nothing to run on, and one it would run on a key of the organization's, ready or
// refused by its provider. It is the caller's own readiness, never anyone else's (ownKeyOf).
func (m *Module) withOwnKeys(ctx context.Context, mc api.ModuleContext, tools []ToolReadiness) ([]ToolReadiness, error) {
	for i, t := range tools {
		if t.Reason != ResolveAPIKey && t.Code != resolveCodeNothingToRunOn {
			continue
		}
		own, ok, err := m.ownKeyOf(ctx, mc, t.Driver)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		terms, _ := m.LaunchTermsFor(t.Driver)
		tools[i] = ToolReadiness{Driver: t.Driver, Ready: true, Reason: ResolveAPIKey,
			Provider: own.Provider, ModelRequired: terms.BoundModelRequired}
		if own.Provider.ProbeState == ProbeRefused {
			tool, _ := resolveToolFor(t.Driver)
			label := own.Provider.DisplayName
			if label == "" {
				label = own.Provider.Kind
			}
			tools[i].Ready, tools[i].Code = false, resolveCodeKeyRefused
			tools[i].Message = tool.name + " would run on your API key " + label +
				", which its provider refused at the last test. Replace it in Providers, or add another key."
		}
	}
	return tools, nil
}

// requireRecordShare is requireRecordAccess for a profile made on a record or moved onto it.
// Such a profile is open to everyone who may run a session unless an assignment is written for
// it, so on a record some assignment limits (a profile of it, retired or not, was assigned) it
// widens who reaches the key, also when the caller may use the profile that runs on it now:
// only a profile administrator does that. current is the record the profile is on already.
// Both are compared as the store keeps them (CreateProfile and PatchProfile trim the reference
// they store), so padding a reference with spaces does not step around the check.
//
// profileOwner is the person the profile belongs to once it is on the record: a key a person
// added takes only that person's own profiles.
func (m *Module) requireRecordShare(ctx context.Context, mc api.ModuleContext, recordRef, current, profileOwner string) error {
	recordRef, current = strings.TrimSpace(recordRef), strings.TrimSpace(current)
	// No profile but its owner's own is put on a person's own record (provider_record_owner.go).
	if recordRef != "" && recordRef != current {
		if err := m.refuseOwnedRecordBinding(ctx, mc, recordRef, profileOwner); err != nil {
			return err
		}
		// A key nobody owns is its administrators': putting a profile on it gives it, and
		// only they give it (requireRecordAccess). Anyone else is told nothing of it.
		account, person, err := m.recordOwners(ctx, mc.Tenant, recordRef)
		if err != nil {
			return err
		}
		if account == "" && person == "" && !m.mayAdministerProviders(ctx, mc) {
			// Everyone's once shared (unless a key-level binding limits it below), or if
			// explicitly assigned at key level; otherwise administrators only.
			shared, err := m.recordShared(ctx, mc.Tenant, recordRef)
			if err != nil {
				return err
			}
			if !shared {
				if m.rt.ProfileAccess != nil {
					if gerr := m.grantedKey(ctx, mc, recordRef); gerr == nil {
						return nil
					} else if !errors.Is(gerr, ErrProfileNotAssigned) {
						return gerr
					}
				}
				return m.profileNotAssignedErr()
			}
		}
	}
	if m.rt.ProfileAccess == nil || recordRef == "" || recordRef == current {
		return nil
	}
	keyLimited, err := m.callerLimited(ctx, mc.Tenant, mc.Principal, recordRef, "")
	if err != nil {
		return err
	}
	if keyLimited {
		if m.mayAdministerProfiles(ctx, mc) {
			return nil
		}
		// If the caller holds a key-level grant, they may reuse/resolve on the key unless
		// they are trying to widen access; non-admins without a key-level grant are refused.
		if gerr := m.grantedKey(ctx, mc, recordRef); gerr == nil {
			return nil
		}
		return errKeyLimited
	}
	var limited bool
	err = m.eachProfileOnRecord(ctx, mc.Tenant, recordRef, true, func(p ProviderProfile) (bool, error) {
		var err error
		limited, err = m.callerLimited(ctx, mc.Tenant, mc.Principal, p.Ref, p.Driver)
		return limited, err
	})
	if err != nil || !limited {
		return err
	}
	if !m.mayAdministerProfiles(ctx, mc) {
		return errKeyLimited
	}
	return nil
}

// callerLimited is callerMayUse's sibling: whether any assignment limits who may use the
// profile or its tool, whoever asks. An unreadable assignment is a refusal.
func (m *Module) callerLimited(ctx context.Context, tenant model.TenantID, principal auth.Principal, profileRef, driver string) (bool, error) {
	limited, err := m.rt.ProfileAccess.Limited(ctx, tenant, principal, profileRef, driver)
	if err != nil {
		m.assignmentUnread(ctx, err)
		return false, &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	return limited, nil
}

// mayChangeUnownedProfiles reports whether the caller may change a profile nobody owns: who
// holds the tenant-wide sessions:profile:admin, asked of the request's own admission when it
// has one, as mayAdministerProviders asks.
func (m *Module) mayChangeUnownedProfiles(ctx context.Context, mc api.ModuleContext) bool {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return false
	}
	if mc.Admission != nil {
		return mc.Admission(ctx, auth.Request{
			Principal: mc.Principal, Tenant: mc.Tenant,
			Permission: permProfileAdmin, Resource: auth.ResourceFor(permProfileAdmin),
		})
	}
	return m.mayAdministerProfiles(ctx, mc)
}

// mayAdministerProfiles reports whether the authenticated caller holds the tenant-wide
// profile administration, which the assignments never limit, and is not confined to one
// workspace. No authorizer wired is a no.
func (m *Module) mayAdministerProfiles(ctx context.Context, mc api.ModuleContext) bool {
	if m.WorkAuthorizer == nil {
		return false
	}
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return false
	}
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{
		Principal: mc.Principal, Tenant: mc.Tenant,
		Permission: permProfileAdmin, Resource: auth.ResourceFor(permProfileAdmin),
	}).Allow
}

// launchMode is what one launch decision may write.
type launchMode int

const (
	// launchPreview writes nothing: the preview (GET /provider-profiles/resolve), which a
	// page and the quick start of a person who may not set accounts up ask.
	launchPreview launchMode = iota
	// launchResolve may make the profile its answer names: the resolve (POST
	// /provider-profiles/resolve) and a launch that names no profile, both of a caller who
	// holds sessions:profile:write, and the default launch of a work item's owner agent.
	launchResolve
	// launchOwnKey is the preview's decision for a launch that names no profile, by a caller
	// who may not set accounts up: it answers only a key of the caller's own, with their
	// profile on it, made on first use. Any other answer, refusal included, is no answer.
	launchOwnKey
)

// decideLaunch is THE answer to «what may this person launch a new session of the tool on,
// right now». The resolve, the preview and the launch that names no profile all ask it, and
// nothing else chooses a profile for a caller (TestEveryLaunchChoiceAsksTheOneDecision), so
// what a page shows, what the quick start starts and what a launch runs cannot disagree.
//
// The order, as it stands since the own accounts (B8 P4): the account the caller made on a key
// of their own (adoptedAccountOf); where the organization's login of the tool is not theirs,
// their own signed-in account of it (ownLoginForCaller); a key they added (ownKeyOf); and last
// what the organization's rule gives them, a department's or the organization's provider,
// assigned to them (the rule of provider_profile_resolve.go, scoped by grantedRecordsFor). The
// tool must be one the caller may use, the key the rule would run on one they may use, and a
// profile it reuses one assigned to them: all three are asked before anything is made. A rule
// that would make a profile on the key shares the key (a new profile is open to everyone who
// may run a session), so it is asked as sharing: no active profile reuses it when the person
// disabled the one assigned to them, and another tool of the key has none yet.
//
// launchPreview reads the organization's launch configuration with the engine's authority
// (launchConfig), as the launch does, and makes nothing: where the answer is a profile not made
// yet, its reference is empty. For a caller who may not set accounts up (no
// sessions:profile:write: a member, a viewer, a person confined to a department) the preview
// then answers only what they can start on now (callerWithoutSetUp): an answer with no profile
// other than on a key of their own, or none at all, is one refusal whatever anyone else holds.
//
// launchOwnKey is that preview when it names a key of the caller's own, with the caller's
// profile on it made when there is none yet (ownKeyForCaller): what a key of one's own needs
// to start. Any other answer is none, and the launch keeps its own refusal.
func (m *Module) decideLaunch(ctx context.Context, mc api.ModuleContext, driverIn string, mode launchMode) (ResolvedProfile, error) {
	if mode == launchResolve {
		return m.decideLaunchAs(ctx, ctx, mc, driverIn, mode)
	}
	got, err := m.decideLaunchAs(launchConfig(ctx), ctx, mc, driverIn, launchPreview)
	// Whether the caller may set accounts up is asked only where its answer changes the
	// reply: a decision completed after one the caller's leaving cut would answer that
	// cut read as the server's failure instead of 408.
	if narrowedWithoutSetUp(mc, got, err) && !m.mayWriteProfiles(ctx, mc) {
		got, err = m.callerWithoutSetUp(launchConfig(ctx), mc, driverIn, got, err, m.mayOwnAccount(ctx, mc))
	}
	if mode == launchPreview {
		return got, err
	}
	// launchOwnKey: only a key of the caller's own answers, with their profile on it.
	if err != nil || !ownedByCaller(mc, got) {
		return ResolvedProfile{}, nil
	}
	if got.Profile.Ref != "" {
		return got, nil
	}
	// Made with the engine's authority, as the launch reads its configuration (launchConfig):
	// a person placed in a department writes no profile through their own Scope, and this one
	// is theirs alone, on the key of theirs the decision named.
	made, ok, err := m.ownKeyForCaller(launchConfig(ctx), mc, driverIn)
	if err != nil || !ok || made.Provider == nil || made.Provider.Ref != got.Provider.Ref {
		// The key changed between the two reads (removed, or another added before it):
		// nothing is started on a key the decision did not name.
		return ResolvedProfile{}, err
	}
	return made, nil
}

// mayOwnAccount reports whether the caller may make and sign in an account of their own
// (sessions:own-account:write): only to them is «sign in to your own account» a remedy.
func (m *Module) mayOwnAccount(ctx context.Context, mc api.ModuleContext) bool {
	if m.WorkAuthorizer == nil {
		return false
	}
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{
		Principal: mc.Principal, Tenant: mc.Tenant,
		Permission: permAccountOwn, Resource: auth.ResourceFor(permAccountOwn),
	}).Allow
}

// decideLaunchAs is decideLaunch with its two contexts: ctx reads what the decision reads,
// callerCtx is the caller's own (their keys are read as theirs).
func (m *Module) decideLaunchAs(ctx, callerCtx context.Context, mc api.ModuleContext, driverIn string, mode launchMode) (ResolvedProfile, error) {
	ownKey := func() (ResolvedProfile, bool, error) {
		if mode == launchPreview {
			return m.ownKeyPreview(ctx, callerCtx, mc, driverIn)
		}
		return m.ownKeyForCaller(ctx, mc, driverIn)
	}
	// What the caller holds themselves, before anything of the organization's is refused to them:
	// their signed-in account of the tool, else a key they added (the tenant's rule never chooses
	// a person's key, pickRecord). signIn keeps «sign in to your own account» for when nothing
	// else answers.
	var signIn error
	ownDefault := func() (ResolvedProfile, bool, error) {
		own, ok, err := m.ownLoginForCaller(ctx, mc, driverIn)
		var coded *codedRunErr
		if ok && errors.As(err, &coded) && coded.code == resolveCodeSignInRequired {
			signIn, ok = err, false
		}
		if ok {
			return own, true, err
		}
		return ownKey()
	}
	// The engine's key a person adopted is their own choice for the tool: their default
	// launch runs there, and nobody else's resolution ever reaches it (pickRecord).
	if err := m.requireNamedTool(ctx, mc, driverIn); err != nil {
		if !errors.Is(err, ErrProfileNotAssigned) {
			return ResolvedProfile{}, err
		}
		// The organisation's login is not assigned to the caller. Unless the tool itself is
		// withdrawn from them (requireOwnTool), their own account of it answers, or 409
		// sign_in_required (ownLoginForCaller), as for any login not theirs; else the refusal.
		if ownErr := m.requireOwnTool(ctx, mc, driverIn); ownErr != nil {
			return ResolvedProfile{}, ownErr
		}
		// A rule that would run the tool on a key nobody owns and nobody shares says the
		// edition that shares it, and the way to one's own provider (ownerless keys): the
		// rule's choice is that key, not a login, so «sign in to your own account» would not
		// say why it is not theirs.
		if refusal := m.ownerlessDefaultRefusal(ctx, mc.Tenant, driverIn, err); refusal != err {
			return ResolvedProfile{}, refusal
		}
		if own, ok, ownErr := ownDefault(); ok || ownErr != nil {
			return own, ownErr
		}
		if denied, derr := m.hasInaccessibleOrgKeyForDriver(ctx, mc, driverIn); derr != nil {
			return ResolvedProfile{}, derr
		} else if denied {
			return ResolvedProfile{}, m.ownerlessDefaultRefusal(ctx, mc.Tenant, driverIn, err)
		}
		if signIn != nil {
			return ResolvedProfile{}, signIn
		}
		return ResolvedProfile{}, err
	}
	if prof, ok, err := m.adoptedAccountOf(ctx, mc, strings.ToLower(strings.TrimSpace(driverIn))); err != nil {
		return ResolvedProfile{}, err
	} else if ok {
		if err := m.askProfileAccess(ctx, mc.Tenant, mc.Principal)(prof); err != nil {
			return ResolvedProfile{}, err
		}
		return ResolvedProfile{Profile: prof, Reason: ResolveAccount}, nil
	}
	// refused is why nothing of the organization's is the caller's: said (403) only once their
	// own account and key have not answered.
	var refused error
	preview, err := m.PreviewProfileFor(ctx, mc, driverIn)
	var coded *codedRunErr
	switch {
	case errors.Is(err, ErrProfileNotAssigned):
		refused = err
	case errors.Is(err, ErrProfileNotFound), errors.As(err, &coded) && coded.code == resolveCodeNothingToRunOn:
		denied, derr := m.hasInaccessibleOrgKeyForDriver(ctx, mc, driverIn)
		if derr != nil {
			return ResolvedProfile{}, derr
		}
		if denied {
			refused = m.profileNotAssignedErr()
		}
	case err != nil:
		return ResolvedProfile{}, err
	case preview.Provider != nil:
		if preview.Profile.Ref == "" {
			// A new profile would be made on the key: only on one that is shared or assigned
			// to the caller, never on an unshared one of the administrators'.
			err = m.requireRecordShare(ctx, mc, preview.Provider.Ref, "", preview.Provider.OwnerRef)
		} else {
			err = m.requireRecordAccess(ctx, mc, preview.Provider.Ref)
		}
		if err != nil && !errors.Is(err, ErrProfileNotAssigned) && !errors.Is(err, errKeyLimited) {
			return ResolvedProfile{}, m.ownerlessDefaultRefusal(ctx, mc.Tenant, driverIn, err)
		}
		refused = err
	}
	if own, ok, err := ownDefault(); ok || err != nil {
		return own, err
	}
	if refused != nil {
		return ResolvedProfile{}, m.ownerlessDefaultRefusal(ctx, mc.Tenant, driverIn, refused)
	}
	if signIn != nil {
		// No account and no key of their own. Where the server's default would run on a key
		// nobody owns that nobody shared, and the edition holds no organization keys, the
		// answer is that key's (ownerlessKeyRefusal): it names the edition and the way to their
		// own provider. Otherwise: sign in, under Your accounts.
		if m.ruleTakesUnsharedKey(ctx, mc.Tenant, driverIn) {
			var edition *api.EditionRequiredError
			if refusal := m.ownerlessKeyRefusal(); errors.As(refusal, &edition) {
				return ResolvedProfile{}, refusal
			}
		}
		return ResolvedProfile{}, signIn
	}
	var got ResolvedProfile
	if mode == launchPreview {
		// The rule's answer as it stands: the profile it would reuse, or none yet.
		got, err = m.PreviewProfileFor(ctx, mc, driverIn)
	} else {
		got, err = m.resolveProfileFor(ctx, mc.Tenant, driverIn, m.grantedRecordsFor(ctx, mc))
	}
	if err != nil {
		return ResolvedProfile{}, err
	}
	if mode == launchResolve || got.Profile.Ref != "" {
		if err := m.askProfileAccess(ctx, mc.Tenant, mc.Principal)(got.Profile); err != nil {
			return ResolvedProfile{}, err
		}
	}
	return got, nil
}

// resolveCodeNothingToStartOn is resolveCodeSignInRequired as a person who may not set accounts
// up meets it: nothing of their own is signed in or ready, and nothing they were given is
// prepared for them.
const resolveCodeNothingToStartOn = resolveCodeSignInRequired

// nothingToStartOn is the one refusal a caller who may not set accounts up, but may sign in an
// account of their own, meets when the decision has nothing they can start the tool on now. It is the same sentence whatever the
// organization or anyone else holds (a key assigned to another department, another person's
// account, the organization's login), so the refusal tells them nothing of it: it says only what
// they can do.
func nothingToStartOn(driver string) error {
	tool, _ := resolveToolFor(driver)
	return &codedRunErr{conflictErr("Nothing is ready for you to start " + tool.name + " on. Sign in to your own " + tool.name +
		" account under Your accounts, or ask an administrator of this organization to give you a provider."), resolveCodeNothingToStartOn}
}

// callerWithoutSetUp is the preview's answer for a caller who may not set accounts up: they
// start only on a profile that exists and is theirs to use, since nothing is made for them.
// An answer with such a profile or with a key of their own, and a refusal about the caller themselves or this node (the
// tool withdrawn from them, not installed, a sign-in status that cannot be read, a key of
// theirs its provider refused, a request that is malformed), is kept as it is. Every other
// answer, a profile not made yet or a refusal that would follow from what others hold, is
// nothingToStartOn for a caller who may make an account of their own (ownsAccounts), and
// ErrProfileNotAssigned, the 403 such a caller was always given, for anyone else.
func (m *Module) callerWithoutSetUp(ctx context.Context, mc api.ModuleContext, driverIn string, got ResolvedProfile, err error, ownsAccounts bool) (ResolvedProfile, error) {
	driver, _, derr := resolveDriver(driverIn)
	if derr != nil {
		return got, err
	}
	if !narrowedWithoutSetUp(mc, got, err) {
		return got, err
	}
	if errors.Is(err, ErrProfileNotAssigned) {
		// The tool itself withdrawn from them is said as it is: it is about them alone.
		if own := m.requireOwnTool(ctx, mc, driver); own != nil {
			return ResolvedProfile{}, own
		}
	}
	if !ownsAccounts {
		// A caller who may not make an account of their own either (a viewer, a custom role
		// that reads profiles, a person an authored rule refuses it) is told the one refusal they
		// were always told: nothing here is theirs to start on, whatever anyone else holds.
		return ResolvedProfile{}, m.profileNotAssignedErr()
	}
	return ResolvedProfile{}, nothingToStartOn(driver)
}

// ownedByCaller reports whether the decision's answer is a key the caller added.
func ownedByCaller(mc api.ModuleContext, got ResolvedProfile) bool {
	return got.Provider != nil && got.Provider.OwnerRef != "" && got.Provider.OwnerRef == auth.PersonRefOf(mc.Principal).User
}

// narrowedWithoutSetUp reports whether callerWithoutSetUp may change the decision's answer:
// no profile to start on yet, or a refusal that could follow from what others hold. A key of
// the caller's own is about them alone, and is said as it is, profile or not.
func narrowedWithoutSetUp(mc api.ModuleContext, got ResolvedProfile, err error) bool {
	if err == nil {
		return got.Profile.Ref == "" && !ownedByCaller(mc, got)
	}
	var coded *codedRunErr
	var edition *api.EditionRequiredError
	return errors.As(err, &coded) && (coded.code == resolveCodeNothingToRunOn || coded.code == resolveCodeSignInRequired) ||
		errors.As(err, &edition) || errors.Is(err, ErrProfileNotFound) || errors.Is(err, errKeyLimited) ||
		errors.Is(err, ErrProfileNotAssigned)
}

// resolveCodeSignInRequired: the caller has no account of their own of the tool, signed in,
// and the organisation's login of it is not theirs.
const resolveCodeSignInRequired = "sign_in_required"

// ownLoginForCaller answers a session start that names no account for a caller the
// organisation's own login of the tool is not open to (ownerAccess: on a server of two or
// more people, anyone but its administrators and the people it was assigned to): the
// caller's own account of the tool, or 409 sign_in_required, and nothing is made for them;
// never the organisation's login, nor another person's (B1 2.2, B8 P4). ok is false when
// the rule's own answer stands: a key the rule chose, an organization login open to the
// caller, or a refusal the rule gives first.
func (m *Module) ownLoginForCaller(ctx context.Context, mc api.ModuleContext, driverIn string) (ResolvedProfile, bool, error) {
	preview, err := m.PreviewProfileFor(ctx, mc, driverIn)
	var coded *codedRunErr
	switch {
	case err == nil && preview.Reason == ResolveAPIKey:
		return ResolvedProfile{}, false, nil
	case errors.Is(err, ErrProfileNotFound), errors.Is(err, ErrProfileNotAssigned):
		// The organization's login or keys were refused to the caller: ask below for the
		// caller's own signed-in account.
		preview = ResolvedProfile{}
	case err != nil && (!errors.As(err, &coded) || coded.code != resolveCodeNothingToRunOn):
		return ResolvedProfile{}, false, nil
	}
	org := preview.Profile
	if org.Ref == "" {
		// Not made yet: a login nobody owns, under a reference nothing has, so nobody was
		// assigned it.
		org = ProviderProfile{Ref: profileRefPrefix + model.NewID().String(), AuthSource: AuthSourceAccountHome}
	}
	if m.seatAccess(ctx, mc)(org) == nil {
		return ResolvedProfile{}, false, nil
	}
	driver, tool, err := resolveDriver(driverIn)
	if err != nil {
		return ResolvedProfile{}, false, nil
	}
	env, err := m.localEnvironment()
	if err != nil {
		return ResolvedProfile{}, false, nil
	}
	signInFirst := &codedRunErr{conflictErr("Sign in to your own " + tool.name + " account first, under Your accounts: this server's own " +
		tool.name + " login is for its administrators."), resolveCodeSignInRequired}
	person := mc.Principal.UserID
	if person.IsZero() {
		return ResolvedProfile{}, true, signInFirst
	}
	accounts, _, err := m.ListProviderAccounts(ctx, mc.Tenant, ProviderAccountFilter{EnvironmentRef: env, Driver: driver, State: ProfileActive},
		model.Query{Filters: []model.Filter{eq(colPPOwnerRef, person.String())}, Limit: 1})
	if err != nil {
		return ResolvedProfile{}, true, err
	}
	if len(accounts) == 0 {
		return ResolvedProfile{}, true, signInFirst
	}
	got, err := m.resolveAccountProfile(ctx, mc.Tenant, driverIn, accounts[0].Ref, m.askProfileAccess(ctx, mc.Tenant, mc.Principal))
	if errors.As(err, &coded) && coded.code == resolveCodeNothingToRunOn {
		// Their own account is not signed in yet.
		return ResolvedProfile{}, true, signInFirst
	}
	return got, true, err
}

// listVisibleBy is listVisible for entries allow judges by itself (a provider record is
// judged by the profiles that run on it).
func listVisibleBy[T any](m *Module, q model.Query, fetch func(model.Query) ([]T, model.Page, error), allow func(T) error) ([]T, model.Page, error) {
	items, page, err := fetch(q)
	if err != nil {
		return items, page, err
	}
	out, err := visibleBy(items, allow)
	for err == nil && len(out) == 0 && page.HasMore && page.Cursor != "" {
		q.Cursor = page.Cursor
		if items, page, err = fetch(q); err != nil {
			break
		}
		out, err = visibleBy(items, allow)
	}
	return out, page, err
}

// refuseUnassignedTarget is the move check on the profile a session would continue in:
// the caller must be its owner and be assigned it, as for a launch.
func (m *Module) refuseUnassignedTarget(ctx context.Context, mc api.ModuleContext, ref string) error {
	prof, err := m.GetProfile(ctx, mc.Tenant, ref)
	if err != nil && m.rt.ProfileAccess == nil {
		// No assignment to ask: the move answers a target it cannot read itself, as before.
		return nil
	}
	if err != nil {
		return err
	}
	return m.askProfileAccess(ctx, mc.Tenant, mc.Principal)(prof)
}
