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
// assignment rule: organization profiles nobody was assigned are administrator-only. In
// Business (Dependencies.ProvidersGranted) every provider nobody owns is granted or does not
// exist: it reaches its administrators and the people it was assigned to, on the profile or on
// the key it runs on (grantedProvider), and nobody else.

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
}

// ErrProfileNotAssigned is the refusal of a launch under a profile or tool the caller's
// department, groups and person were not assigned.
var ErrProfileNotAssigned = forbiddenErr("this provider profile or tool is not assigned to you; request access from a department admin or owner")

// errKeyLimited is the refusal to share a provider record some assignment limits.
var errKeyLimited = forbiddenErr("this provider key is limited to the departments its profiles were assigned to; only a profile administrator can use it for another profile")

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
			return m.ownToolMayUse(ctx, tenant, principal, driver)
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
		// No profile of the tool reaches the caller yet. Below Business, a launch that
		// names none runs where the tenant's rule puts it, and on a key nobody owns that
		// an administrator shared it makes a profile there that is everyone's:
		// the tool question is then that key's (checkProviderAssignment). Under Business,
		// shared never opens an unassigned key.
		if !m.providersGranted(ctx, tenant) {
			if preview, err := m.PreviewProfile(ctx, tenant, driver); err == nil && preview.Provider != nil && preview.Profile.Ref == "" {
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
	shared := profile.SharedProvider || m.soleOperatorLogin(ctx, tenant, principal, profile)
	if !shared && profile.ProviderRecordRef != "" && !m.providersGranted(ctx, tenant) {
		// A key nobody owns that an administrator shared on purpose is everyone's,
		// every profile on it included, as the profile's own shared flag is; an unshared one
		// stays its administrators' and its assignees' (the default-deny of what nobody was given).
		recordShared, err := m.recordShared(ctx, tenant, profile.ProviderRecordRef)
		if err != nil {
			return err
		}
		shared = recordShared
	}
	mc := api.ModuleContext{Tenant: tenant, Principal: principal}
	if m.rt.ProfileAccess == nil {
		if shared || m.mayAdministerProfiles(ctx, mc) {
			return nil
		}
		return ErrProfileNotAssigned
	}
	ok, err := m.rt.ProfileAccess.MayUse(ctx, tenant, principal, profileRef, driver)
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	if !ok {
		return ErrProfileNotAssigned
	}
	if shared {
		return nil
	}
	assigned := false
	if profileRef != "" {
		assigned, err = m.rt.ProfileAccess.Assigned(ctx, tenant, principal, profileRef)
		// In Business a provider key is assigned as a whole (a binding whose source_ref is the
		// key's prv_ reference): it reaches every profile that runs on the key, whichever tool,
		// as grantedProvider grants it. Below Business, or with the license lapsed, only the
		// profile's own assignment counts.
		if key := strings.TrimSpace(profile.ProviderRecordRef); err == nil && !assigned && key != "" && m.providersGranted(ctx, tenant) {
			assigned, err = m.rt.ProfileAccess.Assigned(ctx, tenant, principal, key)
		}
	} else {
		if tools, ok := m.rt.ProfileAccess.(interface {
			AssignedTool(context.Context, model.TenantID, auth.Principal, string) (bool, error)
		}); ok {
			assigned, err = tools.AssignedTool(ctx, tenant, principal, driver)
		}
		// Under Business, assigning a provider key (prv_...) grants every compatible tool
		// that runs on it unless a tool assignment above (MayUse) refused this driver.
		if err == nil && !assigned && driver != "" && m.providersGranted(ctx, tenant) {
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
	return ErrProfileNotAssigned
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
		switch gerr := m.grantedKey(read, mc, rec.Ref, false); {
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
	if errors.Is(err, ErrProfileNotFound) || errors.Is(err, ErrProfileNotAssigned) {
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
	var adminOnce, countOnce, grantedOnce sync.Once
	var admin, single, rule bool
	isAdmin := func() bool {
		adminOnce.Do(func() { admin = m.mayAdministerProfiles(ctx, mc) })
		return admin
	}
	granted := func() bool {
		grantedOnce.Do(func() { rule = m.providersGranted(ctx, mc.Tenant) })
		return rule
	}
	return func(prof ProviderProfile) error {
		if prof.OwnerRef != "" {
			err := ownerRefuses(prof, mc.Principal)
			if err != nil && adminMetadata && prof.ProviderRecordRef == "" && prof.AuthSource != AuthSourceManagedInjection && isAdmin() {
				return nil
			}
			return err
		}
		if prof.SharedProvider && prof.AuthSource != AuthSourceAccountHome {
			if !granted() || isAdmin() {
				return nil
			}
			return m.grantedProvider(ctx, mc, prof)
		}
		if prof.ProviderRecordRef != "" {
			if granted() {
				if isAdmin() {
					return nil
				}
				return m.grantedProvider(ctx, mc, prof)
			}
			// A key nobody owns: everyone's when it is shared, otherwise its
			// administrators' and its assignees' (P11, P12).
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
			return m.ownerlessKeyRefusal()
		}
		if prof.AuthSource != AuthSourceAccountHome {
			// Runs on no key and on nobody's login: nothing of anyone's to keep below Business.
			if !granted() || isAdmin() {
				return nil
			}
			return m.grantedProvider(ctx, mc, prof)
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
	return ErrProfileNotAssigned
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

// grantedProvider is the Business rule for a provider no person owns, asked of a caller who
// does not administer profiles: it was assigned to someone, on the profile or on the key the
// profile runs on, and the key's own assignment and forbids do not leave the caller out. The
// callers pair it with callerMayUse, which refuses everyone the profile's and the tool's
// assignments do not name. A provider nobody was assigned reaches nobody but its
// administrators, and an assignment that cannot be read grants nothing: it is an internal
// failure, said as one (503), never «not assigned».
func (m *Module) grantedProvider(ctx context.Context, mc api.ModuleContext, prof ProviderProfile) error {
	if m.rt.ProfileAccess == nil {
		return ErrProfileNotAssigned
	}
	assigned, err := m.rt.ProfileAccess.Assigned(ctx, mc.Tenant, mc.Principal, prof.Ref)
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	key := strings.TrimSpace(prof.ProviderRecordRef)
	if key == "" {
		if assigned {
			return nil
		}
		return ErrProfileNotAssigned
	}
	return m.grantedKey(ctx, mc, key, assigned)
}

// grantedKey is grantedProvider for the key: viaProfile reports that a profile on the key was
// assigned to someone; otherwise the key itself must have been. Either way the key's own
// assignment and forbids are asked of the caller. An assignment that cannot be read is the
// 503 it is, as in grantedProvider.
func (m *Module) grantedKey(ctx context.Context, mc api.ModuleContext, key string, viaProfile bool) error {
	if !viaProfile {
		assigned, err := m.rt.ProfileAccess.Assigned(ctx, mc.Tenant, mc.Principal, key)
		if err != nil {
			m.assignmentUnread(ctx, err)
			return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
		}
		if !assigned {
			return ErrProfileNotAssigned
		}
	}
	ok, err := m.rt.ProfileAccess.MayUse(ctx, mc.Tenant, mc.Principal, key, "")
	if err != nil {
		m.assignmentUnread(ctx, err)
		return &runErr{http.StatusServiceUnavailable, "provider profile assignment could not be read"}
	}
	if !ok {
		return ErrProfileNotAssigned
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
// has already answered an unknown or concealed run with its 404.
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
		h = func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
			rec, err := o.m.loadRun(r.Context(), mc.Tenant, chi.URLParam(r, param))
			if err == nil {
				err = o.m.refuseUnreachedRunAs(r.Context(), mc, rec, overseen)
			}
			if err == nil && launcherOnly && !launches(rec, mc.Principal) {
				err = store.ErrNotFound
			}
			// A session's content is its launcher's: oversight reaches another person's run for
			// what it is, and a read of its words or output answers as for a run not reached,
			// in the very envelope the engine conceals a run with (not this module's own 404).
			if err == nil && content && !readsContent(rec, mc.Principal) {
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
			if err != nil {
				if method == http.MethodPost && pattern == "/runs/{ref}/interrupt" {
					o.m.logInterruptFailure(r.Context(), w, chi.URLParam(r, param), "authorization", err)
				}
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
		var edition *api.EditionRequiredError
		if errors.Is(err, ErrProfileNotAssigned) || errors.As(err, &edition) {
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
			return err
		}
		if p.OwnerRef == "" {
			return m.callerMayUse(ctx, mc.Tenant, mc.Principal, p.Ref, p.Driver)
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
		return ErrProfileNotAssigned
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
		err := m.callerMayUse(read, mc.Tenant, mc.Principal, "", t.Driver)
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

// visibleBy keeps the entries allow does not refuse as unassigned; any other error fails the listing.
func visibleBy[T any](items []T, allow func(T) error) ([]T, error) {
	out := make([]T, 0, len(items))
	for _, item := range items {
		err := allow(item)
		if err == nil {
			out = append(out, item)
		} else if !errors.Is(err, ErrProfileNotAssigned) {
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
	if m.providersGranted(ctx, mc.Tenant) {
		return m.requireGrantedRecord(ctx, mc, recordRef)
	}
	shared, err := m.recordShared(ctx, mc.Tenant, recordRef)
	if err != nil {
		return err
	}
	// An organization key: a live profile on it the caller may use (an administrator's, an
	// assignee's, or any on a shared key) makes it theirs; an assignment that keeps every
	// profile on it from the caller keeps the key too, an administrator included; with
	// neither, it is everyone's once shared and its administrators' until then.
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
	case denied:
		return ErrProfileNotAssigned
	case shared || m.mayAdministerProviders(ctx, mc):
		return nil
	}
	return ErrProfileNotAssigned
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

// requireGrantedRecord is requireRecordAccess under the Business rule (providersGranted): a key
// no person owns is its profile administrators' and the people it was granted to, on the key
// itself (grantedKey) or through a live profile on it the caller may launch (askProfileAccess).
// A key nobody was assigned, with or without profiles, reaches nobody else.
func (m *Module) requireGrantedRecord(ctx context.Context, mc api.ModuleContext, recordRef string) error {
	account, person, err := m.recordOwners(ctx, mc.Tenant, recordRef)
	if err != nil {
		return err
	}
	// A person's own key is theirs (ownedRecordRefuses already refused everyone else).
	if account != "" || person != "" || m.mayAdministerProfiles(ctx, mc) {
		return nil
	}
	switch err := m.grantedKey(ctx, mc, recordRef, false); {
	case err == nil:
		return nil
	case !errors.Is(err, ErrProfileNotAssigned):
		// The key's assignment could not be read: the failure, never «not assigned».
		return err
	}
	ask := m.askProfileAccess(ctx, mc.Tenant, mc.Principal)
	var usable bool
	err = m.eachProfileOnRecord(ctx, mc.Tenant, recordRef, false, func(p ProviderProfile) (bool, error) {
		switch err := ask(p); {
		case err == nil:
			usable = true
			return true, nil
		case errors.Is(err, ErrProfileNotAssigned):
			return false, nil
		default:
			return false, err
		}
	})
	if err != nil {
		return err
	}
	if !usable {
		return ErrProfileNotAssigned
	}
	return nil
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

// withOwnKeys answers, for a tool the tenant's rule has nothing to run on, the key the caller
// added that runs it: the caller's own readiness, never anyone else's (ownKeyOf).
func (m *Module) withOwnKeys(ctx context.Context, mc api.ModuleContext, tools []ToolReadiness) ([]ToolReadiness, error) {
	for i, t := range tools {
		if t.Ready || t.Code != resolveCodeNothingToRunOn {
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
			if m.providersGranted(ctx, mc.Tenant) {
				// Under Business a new profile is open to nobody until assigned, so
				// binding it to a key granted to the caller widens nothing.
				return m.requireRecordAccess(ctx, mc, recordRef)
			}
			// Everyone's once shared; otherwise the administrators give it.
			shared, err := m.recordShared(ctx, mc.Tenant, recordRef)
			if err != nil {
				return err
			}
			if !shared {
				return ErrProfileNotAssigned
			}
		}
	}
	if m.rt.ProfileAccess == nil || recordRef == "" || recordRef == current {
		return nil
	}
	// Under the Business rule a new profile is open to nobody until it is assigned, so making
	// one on a key widens nothing: the caller has only to reach the key.
	if m.providersGranted(ctx, mc.Tenant) {
		return m.requireRecordAccess(ctx, mc, recordRef)
	}
	var limited bool
	err := m.eachProfileOnRecord(ctx, mc.Tenant, recordRef, true, func(p ProviderProfile) (bool, error) {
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
		own, ok, ownErr := m.ownLoginForCaller(ctx, mc, driverIn)
		var coded *codedRunErr
		if ok && (ownErr == nil || !errors.As(ownErr, &coded) || coded.code != resolveCodeSignInRequired) {
			return own, ownErr
		}
		// No account of their own: a key they added runs the tool, as where the organization's
		// login is theirs (below). Without this the person who added a working key was told to
		// sign in, and their key ran only once an account of the tool happened to exist.
		if key, keyOK, keyErr := ownKey(); keyOK || keyErr != nil {
			return key, keyErr
		}
		if ok {
			return own, ownErr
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
	{
		if err := m.requireNamedTool(ctx, mc, driverIn); err != nil {
			return ResolvedProfile{}, err
		}
		preview, err := m.PreviewProfileFor(ctx, mc, driverIn)
		var coded *codedRunErr
		switch {
		case errors.Is(err, ErrProfileNotFound), err != nil && errors.As(err, &coded) && coded.code == resolveCodeNothingToRunOn:
			// Nothing of the organisation's to ask a share of (its login is not the
			// caller's, or there is none): the caller's own login answers below
			// (ownLoginForCaller), or the rule's own refusal does.
		case errors.Is(err, ErrProfileNotAssigned):
			// Every compatible organization key was refused to this caller; the caller's own
			// key answers first, else the refusal.
			if key, keyOK, keyErr := ownKey(); keyOK || keyErr != nil {
				return key, keyErr
			}
			return ResolvedProfile{}, m.ownerlessDefaultRefusal(ctx, mc.Tenant, driverIn, err)
		case err != nil:
			return ResolvedProfile{}, err
		case preview.Provider != nil:
			if preview.Profile.Ref == "" {
				err = m.requireRecordShare(ctx, mc, preview.Provider.Ref, "", preview.Provider.OwnerRef)
			} else {
				err = m.requireRecordAccess(ctx, mc, preview.Provider.Ref)
			}
			if err != nil {
				return ResolvedProfile{}, m.ownerlessDefaultRefusal(ctx, mc.Tenant, driverIn, err)
			}
		}
	}
	own, ok, err := m.ownLoginForCaller(ctx, mc, driverIn)
	var coded *codedRunErr
	if ok && (err == nil || !errors.As(err, &coded) || coded.code != resolveCodeSignInRequired) {
		return own, err
	}
	// The keys the caller added are their own default where they have no signed-in account of
	// the tool: the tenant's rule never chooses a person's key (pickRecord).
	if key, keyOK, keyErr := ownKey(); keyOK || keyErr != nil {
		return key, keyErr
	}
	if ok {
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
		return own, err
	}
	// Below Business, the rule may pick an unshared key nobody owns, which is its
	// administrators': making a profile on it for anyone else would give it away, so only they
	// make one. Under Business, requireRecordShare above already verified the caller's grant.
	if !m.mayAdministerProviders(ctx, mc) && !m.providersGranted(ctx, mc.Tenant) {
		if preview, perr := m.PreviewProfileFor(ctx, mc, driverIn); perr == nil && preview.Provider != nil && preview.Profile.Ref == "" && !preview.Provider.Shared {
			return ResolvedProfile{}, m.ownerlessKeyRefusal()
		}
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
		// A caller who may not make an account of their own either (a viewer, a person placed
		// in a department, a custom role that reads profiles) is told the one refusal they
		// were always told: nothing here is theirs to start on, whatever anyone else holds.
		return ResolvedProfile{}, ErrProfileNotAssigned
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
	case errors.Is(err, ErrProfileNotFound):
		// The organisation's login of the tool exists and the preview refused it to the
		// caller (findChosenProfile): it is asked below as a login the caller was not given.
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
