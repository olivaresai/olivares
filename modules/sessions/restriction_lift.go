// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// Stored restrictions below their edition, and the administrator's way out.
//
// A restriction the organization stored keeps holding in every license state: folders
// reached only through a grant (Olivares AI Engineer) and the organization's providers
// reached only by the people they were assigned to (Olivares AI Business). Below the
// edition nobody can author a grant or an assignment, so a team whose license ended would
// stay closed with no way out but the license. These routes give an administrator of the
// tenant the other one: GET says what is in force and exactly what a lift opens, and to
// whom; POST, with an explicit confirmation, lifts it for the tenant and records it in the
// audit log under that administrator. Under the edition nothing changes: the lift is
// refused, and the restriction is changed grant by grant as before. Lifting is one-way
// below the edition: only the edition restores it.

const (
	restrictionFolders   = "folders"
	restrictionProviders = "providers"

	// codeEditionInForce refuses a lift while the edition that holds the restriction is in force.
	codeEditionInForce = "edition_in_force"
	// codeNothingToLift answers a lift when no stored restriction closes anything.
	codeNothingToLift = "nothing_to_lift"
	// codeConfirmationRequired refuses a lift whose body does not confirm it.
	codeConfirmationRequired = "confirmation_required"
)

// FolderAccessLifter is the folder guard's lift (modules/governance access_lift.go).
type FolderAccessLifter interface {
	AdoptsFolderAccess() bool
	FolderAccessLifted(ctx context.Context, tenant model.TenantID) (bool, error)
	LiftFolderAccess(ctx context.Context, tenant model.TenantID, admin auth.Principal, meta map[string]any) (bool, error)
}

// editionInForceError is how a lift says the edition is in force (the governance module's
// ErrFolderAccessInEdition, errProvidersInEdition): a module cannot import another's sentinel.
type editionInForceError interface {
	error
	EditionInForce() bool
}

// restrictionPerson is one person a lift opens something to.
type restrictionPerson struct {
	UserID string `json:"user_id"`
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
	// Access is what the person gets: work (read and change) or read in a folder, use on a provider.
	Access string `json:"access"`
}

// restrictionItem is one folder or provider a lift opens, with the people it opens to.
type restrictionItem struct {
	// Kind is folder, provider_profile or provider_key.
	Kind   string              `json:"kind"`
	Ref    string              `json:"ref"`
	Name   string              `json:"name,omitempty"`
	People []restrictionPerson `json:"people"`
}

// restrictionView is what GET answers and POST returns.
type restrictionView struct {
	Restriction string `json:"restriction"`
	// Edition is the edition whose rule the restriction is: engineer (folders), business (providers).
	Edition string `json:"edition"`
	// EditionInForce: the running license covers Edition; the restriction is its rule, and
	// nothing here applies.
	EditionInForce bool `json:"edition_in_force"`
	// InForce: a stored restriction closes something below the edition now.
	InForce bool `json:"in_force"`
	// Lifted: an administrator lifted it below the edition and the edition has not restored it.
	Lifted bool `json:"lifted"`
	// Opens is exactly what a lift opens and to whom; after a lift, what it opened.
	Opens []restrictionItem `json:"opens"`
	// Scope is organization, or deployment for a control the whole server stored (only a
	// superadmin lifts it). Set on the stored controls (stored_controls.go).
	Scope string `json:"scope,omitempty"`
	// Stored is what a stored control stored: a posture, a target, a pinned tool, an assignment.
	Stored []StoredItem `json:"stored,omitempty"`
	// Refusal is what this build answers while the stored control is in force: what is stored,
	// why this build cannot honor it, and the two ways out.
	Refusal string `json:"refusal,omitempty"`
}

type restrictionLiftRequest struct {
	// Confirm must be true: the lift opens what Opens says, and only the edition restores it.
	Confirm bool `json:"confirm"`
}

// restrictionRoutes mounts, under /v1/m/sessions/, the list of the stored restrictions and, for
// each, its read and its lift.
func (m *Module) restrictionRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/restrictions/folders", permWsAdmin, m.handleFolderRestriction)
	reg.Handle("POST", "/restrictions/folders/lift", permWsAdmin, m.handleLiftFolderRestriction)
	reg.Handle("GET", "/restrictions/providers", permProfileAdmin, m.handleProviderRestriction)
	reg.Handle("POST", "/restrictions/providers/lift", permProfileAdmin, m.handleLiftProviderRestriction)
	reg.Handle("GET", "/restrictions", permWsAdmin, m.handleListRestrictions)
	// Each stored control (auth.StoredControlKeys), written out so the published document reads
	// its operations; TestEveryStoredControlHasItsReadAndItsLift holds the two lists together.
	reg.Handle("GET", "/restrictions/login-posture", permWsAdmin, m.handleStoredControl(auth.ControlLoginPosture))
	reg.Handle("POST", "/restrictions/login-posture/lift", permWsAdmin, m.handleLiftStoredControl(auth.ControlLoginPosture))
	reg.Handle("GET", "/restrictions/managed-scim", permWsAdmin, m.handleStoredControl(auth.ControlManagedSCIM))
	reg.Handle("POST", "/restrictions/managed-scim/lift", permWsAdmin, m.handleLiftStoredControl(auth.ControlManagedSCIM))
	reg.Handle("GET", "/restrictions/tool-pins", permWsAdmin, m.handleStoredControl(auth.ControlToolPins))
	reg.Handle("POST", "/restrictions/tool-pins/lift", permWsAdmin, m.handleLiftStoredControl(auth.ControlToolPins))
	reg.Handle("GET", "/restrictions/department-policies", permWsAdmin, m.handleStoredControl(auth.ControlDepartmentPolicies))
	reg.Handle("POST", "/restrictions/department-policies/lift", permWsAdmin, m.handleLiftStoredControl(auth.ControlDepartmentPolicies))
	reg.Handle("GET", "/restrictions/recording", permWsAdmin, m.handleStoredControl(auth.ControlRecording))
	reg.Handle("POST", "/restrictions/recording/lift", permWsAdmin, m.handleLiftStoredControl(auth.ControlRecording))
	reg.Handle("GET", "/restrictions/decoys", permWsAdmin, m.handleStoredControl(auth.ControlDecoys))
	reg.Handle("POST", "/restrictions/decoys/lift", permWsAdmin, m.handleLiftStoredControl(auth.ControlDecoys))
}

// handleListRestrictions lists every stored restriction this administrator lifts, with what is
// in force: the folders, the providers and the stored controls. A deployment control is listed
// to a superadmin only.
func (m *Module) handleListRestrictions(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := restrictionAdmin(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	out := []restrictionView{}
	for _, view := range []func(context.Context, api.ModuleContext) (restrictionView, error){m.folderRestriction, m.providerRestriction} {
		v, err := view(r.Context(), mc)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		out = append(out, v)
	}
	for _, key := range auth.StoredControlKeys {
		c, ok := m.storedControl(key)
		if !ok || storedControlAdmin(mc, c) != nil {
			continue
		}
		v, err := m.storedControlView(r.Context(), mc, key)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"restrictions": out})
}

// handleStoredControl says what a stored control stored, whether this build enforces it, and
// whether it refuses now, with the refusal it answers.
func (m *Module) handleStoredControl(key string) api.ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		c, _ := m.storedControl(key)
		if err := storedControlAdmin(mc, c); err != nil {
			writeRunErr(w, r, err)
			return
		}
		view, err := m.storedControlView(r.Context(), mc, key)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	}
}

// handleLiftStoredControl lifts a stored control this build cannot enforce, on an explicit
// confirmation, and records it in the audit log under the administrator.
func (m *Module) handleLiftStoredControl(key string) api.ModuleHandler {
	return func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		c, _ := m.storedControl(key)
		if err := storedControlAdmin(mc, c); err != nil {
			writeRunErr(w, r, err)
			return
		}
		m.liftRestriction(w, r, mc, func(ctx context.Context, mc api.ModuleContext) (restrictionView, error) {
			return m.storedControlView(ctx, mc, key)
		}, func(ctx context.Context, meta map[string]any) (bool, error) {
			return m.LiftStoredControl(ctx, mc.Tenant, key, mc.Principal, meta)
		})
	}
}

// restrictionAdmin refuses everyone but an administrator or owner of the tenant: a custom role
// or a grant that carries the route's permission does not lift what the organization stored.
func restrictionAdmin(mc api.ModuleContext) error {
	if _, confined := mc.Principal.ConfinedWorkspaceIn(mc.Tenant); confined {
		return forbiddenErr("only an administrator of the organization lifts a stored restriction")
	}
	if mc.Principal.Superadmin && mc.Principal.SessionScope().IsZero() {
		return nil
	}
	role, _ := mc.Principal.RoleIn(mc.Tenant)
	if role != auth.RoleAdmin && role != auth.RoleOwner {
		return forbiddenErr("only an administrator of the organization lifts a stored restriction")
	}
	return nil
}

// handleFolderRestriction says whether folders stay reached only through their grants below Olivares AI Engineer, and exactly which folders a lift would open, and to whom.
func (m *Module) handleFolderRestriction(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := restrictionAdmin(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	view, err := m.folderRestriction(r.Context(), mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// handleProviderRestriction says whether the organization's providers stay reached only by the people they were assigned to below Olivares AI Business, and exactly what a lift would open, and to whom.
func (m *Module) handleProviderRestriction(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if err := restrictionAdmin(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	view, err := m.providerRestriction(r.Context(), mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// handleLiftFolderRestriction lifts the stored folder restriction below Olivares AI Engineer for the whole organization, on an explicit confirmation, and records it in the audit log under the administrator.
func (m *Module) handleLiftFolderRestriction(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.liftRestriction(w, r, mc, m.folderRestriction, func(ctx context.Context, meta map[string]any) (bool, error) {
		lifter, ok := m.folderGuard.(FolderAccessLifter)
		if !ok {
			return false, &runErr{http.StatusServiceUnavailable, "folder grants are unavailable"}
		}
		return lifter.LiftFolderAccess(ctx, mc.Tenant, mc.Principal, meta)
	})
}

// handleLiftProviderRestriction lifts the stored provider assignment below Olivares AI Business for the whole organization, on an explicit confirmation, and records it in the audit log under the administrator.
func (m *Module) handleLiftProviderRestriction(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	m.liftRestriction(w, r, mc, m.providerRestriction, func(ctx context.Context, meta map[string]any) (bool, error) {
		return m.LiftProviderAssignment(ctx, mc.Tenant, mc.Principal, meta)
	})
}

// liftRestriction is both lifts: the administrator, the confirmation, the edition, and what
// opens, measured right before the lift and recorded with it.
func (m *Module) liftRestriction(w http.ResponseWriter, r *http.Request, mc api.ModuleContext,
	view func(context.Context, api.ModuleContext) (restrictionView, error),
	lift func(context.Context, map[string]any) (bool, error),
) {
	if err := restrictionAdmin(mc); err != nil {
		writeRunErr(w, r, err)
		return
	}
	var req restrictionLiftRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if !req.Confirm {
		writeRunErr(w, r, &codedRunErr{badRequest("a lift must be confirmed: send {\"confirm\": true} once you have read what it opens (GET the same path without /lift)"), codeConfirmationRequired})
		return
	}
	before, err := view(r.Context(), mc)
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	if before.EditionInForce {
		writeRunErr(w, r, &codedRunErr{conflictErr(editionInForceMessage(before)), codeEditionInForce})
		return
	}
	if !before.InForce {
		writeRunErr(w, r, &codedRunErr{conflictErr("no stored restriction closes anything here"), codeNothingToLift})
		return
	}
	folders, people := 0, map[string]bool{}
	for _, item := range before.Opens {
		folders++
		for _, p := range item.People {
			people[p.UserID] = true
		}
	}
	meta := map[string]any{"restriction": before.Restriction, "edition": before.Edition, "items": folders, "people": len(people)}
	if len(before.Stored) > 0 {
		meta["stored"] = len(before.Stored)
	}
	lifted, err := lift(r.Context(), meta)
	if err != nil {
		var inEdition editionInForceError
		if errors.As(err, &inEdition) && inEdition.EditionInForce() {
			writeRunErr(w, r, &codedRunErr{conflictErr(editionInForceMessage(before)), codeEditionInForce})
			return
		}
		writeRunErr(w, r, err)
		return
	}
	if !lifted {
		writeRunErr(w, r, &codedRunErr{conflictErr("no stored restriction closes anything here"), codeNothingToLift})
		return
	}
	before.InForce, before.Lifted = false, true
	writeJSON(w, http.StatusOK, before)
}

// editionInForceMessage refuses a lift under the edition whose rule the restriction is.
func editionInForceMessage(v restrictionView) string {
	if v.Scope != "" {
		return "this build enforces Olivares AI " + editionTitle(v.Edition) + ": the stored " + v.Restriction + " is its rule and is changed where it is configured, not lifted"
	}
	return "the running license holds Olivares AI " + editionTitle(v.Edition) + ": the restriction is its rule and is changed grant by grant, not lifted"
}

func editionTitle(edition string) string {
	if edition == "" {
		return ""
	}
	return strings.ToUpper(edition[:1]) + edition[1:]
}

// restrictionPeople lists the tenant's people below an administrator, in a stable order.
func (m *Module) restrictionPeople(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
	if m.rt.TenantPeople == nil {
		return nil, &runErr{http.StatusServiceUnavailable, "the organization's people cannot be listed here"}
	}
	all, err := m.rt.TenantPeople(ctx, tenant)
	if err != nil {
		auth.DecisionNotMade(ctx)
		return nil, errors.Join(&runErr{http.StatusServiceUnavailable, "the organization's people cannot be listed"}, err)
	}
	var out []auth.Person
	for _, p := range all {
		if p.Principal.Superadmin {
			continue
		}
		if role, _ := p.Principal.RoleIn(tenant); auth.RoleRank(role) >= auth.RoleRank(auth.RoleAdmin) {
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b auth.Person) int {
		return strings.Compare(a.Principal.UserID.String(), b.Principal.UserID.String())
	})
	return out, nil
}

func restrictionPersonOf(p auth.Person, access string) restrictionPerson {
	return restrictionPerson{UserID: p.Principal.UserID.String(), Name: p.Principal.DisplayName, Email: p.Email, Access: access}
}

// folderGuardOff is a context key: a preview asks a folder decision as it will be once the
// tenant's folder restriction is lifted (CheckFolderRight), never on a request.
type folderGuardOff struct{}

// folderRestriction is GET /restrictions/folders.
func (m *Module) folderRestriction(ctx context.Context, mc api.ModuleContext) (restrictionView, error) {
	view := restrictionView{Restriction: restrictionFolders, Edition: license.EditionEngineer, Opens: []restrictionItem{}}
	lifter, ok := m.folderGuard.(FolderAccessLifter)
	if !ok || m.Data == nil {
		return view, nil
	}
	view.EditionInForce = lifter.AdoptsFolderAccess()
	lifted, err := lifter.FolderAccessLifted(ctx, mc.Tenant)
	if err != nil {
		auth.DecisionNotMade(ctx)
		return view, errors.Join(&runErr{http.StatusServiceUnavailable, "folder grants are unavailable"}, err)
	}
	view.Lifted = lifted
	if view.EditionInForce || lifted {
		return view, nil
	}
	people, err := m.restrictionPeople(ctx, mc.Tenant)
	if err != nil {
		return view, err
	}
	q := model.Query{Limit: 200, Sort: []model.Sort{{Column: model.ColID}}}
	for {
		page, err := m.listWorkspacePage(api.EngineAuthority(ctx), mc.Tenant, q)
		if err != nil {
			return view, err
		}
		for _, folder := range page.Items {
			if folder.Personal {
				continue
			}
			guarded, err := m.folderGuard.FolderGuarded(ctx, mc.Tenant, folder.ResourceID)
			if err != nil {
				auth.DecisionNotMade(ctx)
				return view, errors.Join(&runErr{http.StatusServiceUnavailable, "folder grants are unavailable"}, err)
			}
			if !guarded {
				continue
			}
			view.InForce = true
			item := restrictionItem{Kind: "folder", Ref: folder.WorkspaceRef, Name: folder.Name, People: []restrictionPerson{}}
			node := auth.ResourceAttrs{Kind: "resource", ID: folder.ResourceID.String()}
			for _, p := range people {
				access := ""
				for _, step := range []struct {
					perm   auth.Permission
					right  auth.TrusteeRight
					access string
				}{{permWsWrite, auth.TrusteeWrite, "work"}, {permWsRead, auth.TrusteeRead, "read"}} {
					now := m.previewFolderRight(ctx, mc, p.Principal, step.perm, step.right, node, false)
					after := m.previewFolderRight(ctx, mc, p.Principal, step.perm, step.right, node, true)
					if !now && after {
						access = step.access
						break
					}
					if now {
						break
					}
				}
				if access != "" {
					item.People = append(item.People, restrictionPersonOf(p, access))
				}
			}
			view.Opens = append(view.Opens, item)
		}
		if !page.HasMore || page.Cursor == "" {
			return view, nil
		}
		q.Cursor = page.Cursor
	}
}

// previewFolderRight asks whether p holds right in the folder, now or once lifted. A decision
// that cannot be made counts as not held: the preview never says a folder is open when it
// does not know.
func (m *Module) previewFolderRight(ctx context.Context, mc api.ModuleContext, p auth.Principal, perm auth.Permission, right auth.TrusteeRight, node auth.ResourceAttrs, lifted bool) bool {
	if lifted {
		ctx = context.WithValue(ctx, folderGuardOff{}, true)
	}
	err := m.CheckFolderRight(ctx, m.Data, auth.Request{Principal: p, Tenant: mc.Tenant, Permission: perm, Resource: node}, right, func(q auth.Request) error {
		if mc.Admission == nil || !mc.Admission(ctx, q) {
			return forbiddenErr("not held")
		}
		return nil
	})
	return err == nil
}

// providerRestriction is GET /restrictions/providers.
func (m *Module) providerRestriction(ctx context.Context, mc api.ModuleContext) (restrictionView, error) {
	view := restrictionView{Restriction: restrictionProviders, Edition: license.EditionBusiness, Opens: []restrictionItem{}}
	view.EditionInForce = m.providersEditionLive()
	if view.EditionInForce {
		return view, nil
	}
	state, err := m.providerAssignmentState(ctx, mc.Tenant)
	if err != nil {
		auth.DecisionNotMade(ctx)
		return view, errors.Join(&runErr{http.StatusServiceUnavailable, "the stored assignment of the organization's providers cannot be read"}, err)
	}
	view.Lifted = state == providersLifted
	if !m.providersGranted(ctx, mc.Tenant) {
		return view, nil
	}
	view.InForce = true
	people, err := m.restrictionPeople(ctx, mc.Tenant)
	if err != nil {
		return view, err
	}
	open := context.WithValue(ctx, providersRuleOverride{}, false)
	items := map[string]*restrictionItem{}
	var order []string
	add := func(kind, ref, name string, p auth.Person) {
		key := kind + "/" + ref
		item, ok := items[key]
		if !ok {
			item = &restrictionItem{Kind: kind, Ref: ref, Name: name, People: []restrictionPerson{}}
			items[key] = item
			order = append(order, key)
		}
		item.People = append(item.People, restrictionPersonOf(p, "use"))
	}
	for _, p := range people {
		nowProfiles, err := m.SharedProfilesUsableBy(ctx, mc.Tenant, p.Principal)
		if err != nil {
			return view, err
		}
		afterProfiles, err := m.SharedProfilesUsableBy(open, mc.Tenant, p.Principal)
		if err != nil {
			return view, err
		}
		for _, prof := range afterProfiles {
			if !slices.ContainsFunc(nowProfiles, func(n ProviderProfile) bool { return n.Ref == prof.Ref }) {
				add("provider_profile", prof.Ref, prof.DisplayName, p)
			}
		}
		nowKeys, err := m.SharedProviderRecordsUsableBy(ctx, mc.Tenant, p.Principal)
		if err != nil {
			return view, err
		}
		afterKeys, err := m.SharedProviderRecordsUsableBy(open, mc.Tenant, p.Principal)
		if err != nil {
			return view, err
		}
		for _, key := range afterKeys {
			if !slices.ContainsFunc(nowKeys, func(n SharedProviderRecordReach) bool { return n.Record.Ref == key.Record.Ref }) {
				add("provider_key", key.Record.Ref, key.Record.DisplayName, p)
			}
		}
	}
	for _, key := range order {
		view.Opens = append(view.Opens, *items[key])
	}
	return view, nil
}
