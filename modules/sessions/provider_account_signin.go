// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// AccountSignIn runs the vendor's own sign-in for a person's own account on this node:
// the tool's official login, unmodified, in that account's home (the composition root
// wires the agent tools module). The account routes below admit only the account's
// owner and name that person as owner; the flow is bound to them, so nobody else reads,
// completes or cancels it. Each method writes the whole answer.
type AccountSignIn interface {
	OwnSignInStatus(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, driver, accountRef, owner string)
	// OwnSignInStart is handed stillAssigned, which the login asks while it runs: a device
	// login needs no further request, so a withdrawal of the tool is seen only there.
	OwnSignInStart(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, driver, accountRef, owner string, stillAssigned func(context.Context) bool)
	OwnSignInGet(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, accountRef, owner, id string)
	OwnSignInCode(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, accountRef, owner, id string)
	OwnSignInCancel(w http.ResponseWriter, r *http.Request, mc api.ModuleContext, accountRef, owner, id string)
	// CancelAccountSignIns stops every login in progress for the account, whoever started
	// it: the account was retired, disabled or claimed, so it is no longer theirs to sign in.
	CancelAccountSignIns(tenant model.TenantID, accountRef string)
}

// stopAccountSignIns ends the logins in progress for an account whose state or owner changed.
func (m *Module) stopAccountSignIns(tenant model.TenantID, accountRef string) {
	if m.AccountSignIn != nil {
		m.AccountSignIn.CancelAccountSignIns(tenant, accountRef)
	}
}

// errAccountSignInUnavailable is the answer of a node that runs no tool sign-in.
var errAccountSignInUnavailable = &runErr{http.StatusServiceUnavailable, "signing in an account of your own is not available on this node"}

// providerAccountSignInRoutes mounts the sign-in of a person's own account. They take the
// own-account permission, as making the account does, and never system:admin: the
// person signs in their own account, and only they do. Every answer is no-store: it can
// carry the vendor's link and one-time code.
func (m *Module) providerAccountSignInRoutes(reg api.RouteRegistrar) {
	reg = communicationNoStoreRoutes(reg)
	reg.Handle("GET", "/provider-accounts/{ref}/sign-in", permAccountOwn, m.handleOwnSignInStatus)
	reg.Handle("POST", "/provider-accounts/{ref}/sign-in", permAccountOwn, m.handleOwnSignInStart)
	reg.Handle("GET", "/provider-accounts/{ref}/sign-in/{id}", permAccountOwn, m.handleOwnSignInGet)
	reg.Handle("POST", "/provider-accounts/{ref}/sign-in/{id}/code", permAccountOwn, m.handleOwnSignInCode)
	reg.Handle("DELETE", "/provider-accounts/{ref}/sign-in/{id}", permAccountOwn, m.handleOwnSignInCancel)
}

// ownSignInAccount admits the caller to the sign-in of the account the route names: only
// the person whose own account it is, and only while its tool is assigned to them
// («granted, or it does not exist»: the same 403 creating the account and launching on it
// give). Stopping a login already running stays open to the owner. A colleague gets the
// 404 of an unknown reference (the account does not exist for them); an administrator,
// who sees the account as metadata, is refused with 403; an account nobody owns is an
// administrator's to sign in from AI tools (409).
func (m *Module) ownSignInAccount(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) (ProviderAccount, string, bool) {
	ref := chi.URLParam(r, "ref")
	person := auth.PersonRefOf(mc.Principal).User
	if person == "" {
		writeRunErr(w, r, forbiddenErr("only a signed-in person signs in an account of their own"))
		return ProviderAccount{}, "", false
	}
	if err := m.requireAccountAccess(r.Context(), mc, ref); err != nil {
		writeRunErr(w, r, err)
		return ProviderAccount{}, "", false
	}
	account, err := m.GetProviderAccount(r.Context(), mc.Tenant, ref)
	if err != nil {
		writeRunErr(w, r, err)
		return ProviderAccount{}, "", false
	}
	switch {
	case account.OwnerRef == "":
		writeRunErr(w, r, conflictErr("this provider account is nobody's own; an administrator signs it in from AI tools"))
		return ProviderAccount{}, "", false
	case account.OwnerRef != person:
		writeRunErr(w, r, forbiddenErr("only its owner signs in a person's own account"))
		return ProviderAccount{}, "", false
	}
	if r.Method != http.MethodDelete {
		if err := m.requireToolAccess(r.Context(), mc, account.Driver); err != nil {
			writeRunErr(w, r, err)
			return ProviderAccount{}, "", false
		}
	}
	if m.AccountSignIn == nil {
		writeRunErr(w, r, errAccountSignInUnavailable)
		return ProviderAccount{}, "", false
	}
	return account, person, true
}

// handleOwnSignInStatus reports what the tool itself says of the login in the caller's own account, and the caller's sign-in of it still in progress, so a reloaded page continues it.
func (m *Module) handleOwnSignInStatus(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if account, owner, ok := m.ownSignInAccount(w, r, mc); ok {
		m.AccountSignIn.OwnSignInStatus(w, r, mc, account.Driver, account.Ref, owner)
	}
}

// handleOwnSignInStart starts the tool's own official login in the caller's own account and returns its sign-in link, plus the device code where the tool shows one. A new start replaces the caller's pending login of this account. A login expires after 15 minutes. The optional method names one of the tool's login methods; without it the default runs.
func (m *Module) handleOwnSignInStart(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if account, owner, ok := m.ownSignInAccount(w, r, mc); ok {
		// A read that fails is not a withdrawal: the login asks again.
		stillAssigned := func(ctx context.Context) bool {
			return !errors.Is(m.requireToolAccess(ctx, mc, account.Driver), ErrProfileNotAssigned)
		}
		m.AccountSignIn.OwnSignInStart(w, r, mc, account.Driver, account.Ref, owner, stillAssigned)
	}
}

// handleOwnSignInGet reads the caller's own login in progress: its state, link and device code.
func (m *Module) handleOwnSignInGet(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if account, owner, ok := m.ownSignInAccount(w, r, mc); ok {
		m.AccountSignIn.OwnSignInGet(w, r, mc, account.Ref, owner, chi.URLParam(r, "id"))
	}
}

// handleOwnSignInCode hands the code the vendor's sign-in page shows, or the API key the tool's login waits for, to the caller's own login in progress; it is never logged, stored or returned.
func (m *Module) handleOwnSignInCode(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if account, owner, ok := m.ownSignInAccount(w, r, mc); ok {
		m.AccountSignIn.OwnSignInCode(w, r, mc, account.Ref, owner, chi.URLParam(r, "id"))
	}
}

// handleOwnSignInCancel stops the caller's own login in progress; the tool's login process ends on this node.
func (m *Module) handleOwnSignInCancel(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if account, owner, ok := m.ownSignInAccount(w, r, mc); ok {
		m.AccountSignIn.OwnSignInCancel(w, r, mc, account.Ref, owner, chi.URLParam(r, "id"))
	}
}
