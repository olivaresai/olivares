// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/driverfacts"
	"github.com/olivaresai/olivares/core/model"
)

// A person's own account is signed in by its owner, through the vendor's own login run
// unmodified in that account's home, the same as an operator's sign-in. The sessions
// module's account routes (/v1/m/sessions/provider-accounts/{ref}/sign-in) admit only the
// account's owner and call these with that person (sessions.AccountSignIn). Each flow
// started here is bound to the organization, the account and the person: nobody else
// reads, completes or cancels it, and the system routes treat it as gone, as they refuse
// the account itself (refusePersonOwned).

// ownerKey binds a flow to one person's own account in one organization.
func ownerKey(tenant model.TenantID, accountRef, owner string) string {
	return tenant.String() + "/" + accountRef + "/" + owner
}

// ownReady answers false after the refusal when no person or account is named: the
// sessions routes always name both, so this is a wiring fault, never a request's.
func ownReady(w http.ResponseWriter, mc api.ModuleContext, accountRef, owner string) bool {
	w.Header().Set("Cache-Control", "no-store")
	if owner == "" || accountRef == "" || mc.Tenant.IsZero() || mc.Tenant.IsSystem() {
		fail(w, 503, "unavailable", "This node cannot sign in a person's own account.")
		return false
	}
	return true
}

// OwnSignInStatus is what the tool says of the login in the person's own account, and
// the person's own login still in progress for it.
func (m *Module) OwnSignInStatus(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, driver, accountRef, owner string) {
	if !ownReady(w, mc, accountRef, owner) {
		return
	}
	if !validSignInDriver(driver) {
		fail(w, 400, "bad_request", chooseSignInTool())
		return
	}
	st, err := m.readLoginStatus(r.Context(), mc.Tenant, driver, accountRef)
	if err != nil {
		loginHomeError(w, err)
		return
	}
	st.Pending = m.pendingSignIn(mc.Tenant, driver, accountRef, ownerKey(mc.Tenant, accountRef, owner))
	facts, _ := driverfacts.Lookup(driver)
	st.Methods = facts.LoginMethodList()
	write(w, 200, m.withSignedInAt(r.Context(), mc.Tenant, accountRef, st))
}

// OwnSignInStart starts the tool's own login in the person's own account. The body names
// at most a login method, as the operator's start does. The login asks stillAssigned while
// it runs and ends when the tool is no longer the person's (watchAssignment).
func (m *Module) OwnSignInStart(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, driver, accountRef, owner string, stillAssigned func(context.Context) bool) {
	if !ownReady(w, mc, accountRef, owner) {
		return
	}
	var in struct {
		// Method is one of the tool's login method ids; omitted, the default.
		Method      string `json:"method,omitempty"`
		GCPProject  string `json:"gcp_project,omitempty"`
		GCPLocation string `json:"gcp_location,omitempty"`
	}
	// The operator's strict decoder, except that no body at all is the default method.
	if err := api.DecodeRequestBody(w, r, &in, api.RequestBodySpec{MaxBytes: 4096, Optional: true}); err != nil {
		fail(w, 400, "bad_request", api.RequestBodyErrorMessage(err, "Provide a valid request with only the supported fields."))
		return
	}
	if !validSignInDriver(driver) {
		fail(w, 400, "bad_request", chooseSignInTool())
		return
	}
	facts, _ := driverfacts.Lookup(driver)
	args, known := facts.LoginArgsFor(in.Method)
	if !known {
		fail(w, 400, "bad_request", signInMethodRefusal(facts, in.Method))
		return
	}
	resolvedMethod, gcpProject, gcpLocation, optErr := validateAntigravitySignInOptions(driver, in.Method, in.GCPProject, in.GCPLocation)
	if optErr != nil {
		fail(w, 400, "bad_request", optErr.Error())
		return
	}
	m.startFlow(w, r, mc, signInTarget{
		tenant:        mc.Tenant,
		driver:        driver,
		accountRef:    accountRef,
		owner:         ownerKey(mc.Tenant, accountRef, owner),
		stillAssigned: stillAssigned,
		gcpProject:    gcpProject,
		gcpLocation:   gcpLocation,
	}, resolvedMethod, args)
}

// OwnSignInGet reads the person's own login in progress.
func (m *Module) OwnSignInGet(w http.ResponseWriter, _ *http.Request, mc api.ModuleContext, accountRef, owner, id string) {
	if !ownReady(w, mc, accountRef, owner) {
		return
	}
	m.readFlow(w, model.ID(id), ownerKey(mc.Tenant, accountRef, owner))
}

// OwnSignInCode hands the code or key the person pasted to their own login in progress.
func (m *Module) OwnSignInCode(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, accountRef, owner, id string) {
	if !ownReady(w, mc, accountRef, owner) {
		return
	}
	// Each act of a person's own sign-in is on the record; the code is not.
	if err := audit(r.Context(), mc, "signin.code", model.ID(id), map[string]any{"account_ref": accountRef, "tenant_id": mc.Tenant.String()}); err != nil {
		unavailable(w)
		return
	}
	m.submitCode(w, r, model.ID(id), ownerKey(mc.Tenant, accountRef, owner))
}

// OwnSignInCancel stops the person's own login in progress. Like the operator's, it
// answers the same for a login that already ended.
func (m *Module) OwnSignInCancel(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, accountRef, owner, id string) {
	if !ownReady(w, mc, accountRef, owner) {
		return
	}
	if err := audit(r.Context(), mc, "signin.cancel", model.ID(id), map[string]any{"account_ref": accountRef, "tenant_id": mc.Tenant.String()}); err != nil {
		unavailable(w)
		return
	}
	m.cancelSignInFor(model.ID(id), ownerKey(mc.Tenant, accountRef, owner))
	write(w, 200, map[string]any{"ok": true})
}
