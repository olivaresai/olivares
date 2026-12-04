// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A profile's session work grant as every build carries it: the launch passes the grant it read
// to the runtime credential mint, a change of the profile serializes on the grant's lock, and
// every work route re-checks an orchestration session credential against its live grant, which a
// build without orchestration does not wire (OrchestrationScopes stays nil) and so refuses.
// Minting that credential and confining its work scope are Olivares AI Business (EDITIONS R31,
// orchestration_work.go).

// OrchestrationWorkScopeSource checks operator-owned authority using the raw
// tenant transaction, then supplies only a workspace-confined work scope. It
// never gives a request handler the profile or an unconstrained store handle.
type OrchestrationWorkScopeSource interface {
	WithScope(context.Context, auth.Principal, model.TenantID, bool, func(store.Scope) error) error
}

type orchestrationLaunchProfileKey struct{}

// This launch term stays outside ProviderHomeSnapshot and its historical digest.
type orchestrationLaunchProfile struct {
	ProfileID        string
	SessionWorkGrant string
}

func withOrchestrationLaunchProfile(ctx context.Context, snapshot *ProviderHomeSnapshot, grant string) context.Context {
	if snapshot == nil || grant == "" {
		return ctx
	}
	return context.WithValue(ctx, orchestrationLaunchProfileKey{}, orchestrationLaunchProfile{ProfileID: snapshot.ProfileID, SessionWorkGrant: grant})
}

func lockOrchestrationProfile(ctx context.Context, sc store.Scope, profile string) error {
	locker, ok := sc.(store.TransactionLocker)
	if !ok {
		return forbiddenErr("session work grant serialization is unavailable")
	}
	return locker.LockTransaction(ctx, "sessions-work-grant:"+profile)
}

// orchestrationWorkRegistrar re-checks an orchestration session credential against its live
// grant on every work route, the licensed work service's (work_api.go) and the Community
// work reads' (workitems_noenterprise.go): the request's data handle becomes the grant's
// workspace-confined scope (OrchestrationWorkScopeSource), and no scope source refuses.
type orchestrationWorkRegistrar struct {
	api.RouteRegistrar
	module *Module
}

func (r orchestrationWorkRegistrar) wrap(pattern string, handler api.ModuleHandler) api.ModuleHandler {
	return func(w http.ResponseWriter, req *http.Request, mc api.ModuleContext) {
		if mc.Principal.IsOrchestrationSessionCredential() {
			if pattern == "/work-events/{event_id}/replay" || r.module.OrchestrationScopes == nil {
				writeWorkError(w, req, broken(http.StatusForbidden, "forbidden"))
				return
			}
			mc.Data = orchestrationWorkData{ScopedData: mc.Data, source: r.module.OrchestrationScopes, principal: mc.Principal, tenant: mc.Tenant}
		}
		handler(w, req, mc)
	}
}

func (r orchestrationWorkRegistrar) Handle(method, pattern string, perm auth.Permission, handler api.ModuleHandler) {
	r.RouteRegistrar.Handle(method, pattern, perm, r.wrap(pattern, handler))
}

func (r orchestrationWorkRegistrar) HandleEntity(method, pattern string, perm auth.Permission, ref api.EntityRef, handler api.ModuleHandler) {
	r.RouteRegistrar.HandleEntity(method, pattern, perm, ref, r.wrap(pattern, handler))
}

// orchestrationWorkData is the request data handle of an orchestration session credential:
// every view and change runs in the scope its live grant allows.
type orchestrationWorkData struct {
	api.ScopedData
	source    OrchestrationWorkScopeSource
	principal auth.Principal
	tenant    model.TenantID
}

func (d orchestrationWorkData) View(ctx context.Context, fn func(store.Scope) error) error {
	return d.source.WithScope(ctx, d.principal, d.tenant, false, fn)
}

func (d orchestrationWorkData) Mutate(ctx context.Context, fn func(store.Scope) error) error {
	return d.source.WithScope(ctx, d.principal, d.tenant, true, fn)
}
