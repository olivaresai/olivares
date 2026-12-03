// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// grantsEveryone is a scoped engine that grants every request, as a tenant-scope admin
// grant would.
type grantsEveryone struct{}

func (grantsEveryone) Scoped(context.Context, auth.Request) (auth.ScopedDecision, error) {
	return auth.ScopedDecision{Effect: auth.EffectGrant}, nil
}

// deniesEveryone is a deny overlay that refuses every request it is asked about.
type deniesEveryone struct{}

func (deniesEveryone) Evaluate(context.Context, auth.Request) (auth.Decision, error) {
	return auth.Decision{Allow: false, Reason: "test deny", Class: auth.ClassPolicy}, nil
}

// Admits is the seam's in-handler question: true exactly when admit admits. It never
// answers from the rank of a role alone: a scoped grant admits a viewer, and a deny overlay
// refuses an owner.
func TestAdmitsAnswersTheSeamsQuestion(t *testing.T) {
	tenant := model.NewTenantID()
	viewer := auth.ScopedPrincipal(model.NewID(), "viewer", tenant, auth.RoleViewer)
	owner := auth.ScopedPrincipal(model.NewID(), "owner", tenant, auth.RoleOwner)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ask := func(p auth.Principal, perm auth.Permission) auth.Request {
		return auth.Request{Principal: p, Permission: perm, Tenant: tenant, Resource: auth.ResourceFor(perm)}
	}
	for _, c := range []struct {
		name string
		az   *auth.Authorizer
		req  auth.Request
		want bool
	}{
		{"a role that grants the permission", auth.NewAuthorizer(nil), ask(viewer, "agent:read"), true},
		{"a role that does not grant it", auth.NewAuthorizer(nil), ask(viewer, "agent:write"), false},
		{"a scoped grant admits a viewer", auth.NewAuthorizer(nil, auth.WithScopedGrants(grantsEveryone{})), ask(viewer, "agent:write"), true},
		{"a deny overlay refuses an owner", auth.NewAuthorizer(deniesEveryone{}), ask(owner, "agent:write"), false},
		{"another tenant's member holds nothing here", auth.NewAuthorizer(nil), ask(auth.ScopedPrincipal(model.NewID(), "x", model.NewTenantID(), auth.RoleOwner), "agent:read"), false},
	} {
		s := &Server{authz: c.az, log: log}
		if got := s.Admits(t.Context(), c.req); got != c.want {
			t.Errorf("%s: Admits = %v, want %v", c.name, got, c.want)
		}
	}
}

// A ModuleContext asks with its own principal and tenant, passes the permission and
// resource it was given, and refuses when it has no door.
func TestModuleContextAdmitsAsksForItsOwnPrincipalAndTenant(t *testing.T) {
	tenant := model.NewTenantID()
	p := auth.ScopedPrincipal(model.NewID(), "viewer", tenant, auth.RoleViewer)
	var got auth.Request
	mc := ModuleContext{Principal: p, Tenant: tenant, Admission: func(_ context.Context, req auth.Request) bool {
		got = req
		return true
	}}
	resource := auth.ResourceAttrs{Kind: "agent", ID: "a1"}
	if !mc.Admits(t.Context(), "agent:write", resource) {
		t.Fatal("Admits did not return the door's answer")
	}
	if got.Principal.UserID != p.UserID || got.Tenant != tenant || got.Permission != "agent:write" || !reflect.DeepEqual(got.Resource, resource) {
		t.Errorf("the door was asked %+v, want the context's principal and tenant with the given permission and resource", got)
	}
	if (ModuleContext{Principal: p, Tenant: tenant}).Admits(t.Context(), "agent:read", resource) {
		t.Error("a ModuleContext with no door must refuse")
	}
}

// readsUnderTheBoundary stands for the governance engine's own reads: they go through the
// boot ModuleData, which confines a read to the workspace marked on the context it is called
// with (moduleData.View), and a confined read of a kind with no workspace lineage (the
// inheritance filters) fails, which the authorizer turns into a deny.
type readsUnderTheBoundary struct{}

func (readsUnderTheBoundary) Scoped(ctx context.Context, req auth.Request) (auth.ScopedDecision, error) {
	if _, marked := moduleBoundaryFrom(ctx, req.Tenant); marked {
		return auth.ScopedDecision{}, errors.New("workspace lineage required: the kind carries no workspace lineage")
	}
	return auth.ScopedDecision{Effect: auth.EffectAbstain}, nil
}

// Admits answers with the engine's authority inside a confined request. A request carries
// its principal's workspace-confinement mark after its own authorization
// (withModuleRequestBoundary); the mark is for the module's data, not for the
// authorization machinery's reads, which route admission makes with engine authority. Asked
// under the mark, a confined administrator's in-handler question (the session owner rule's
// sessions:run:admin) was refused although its route admitted it there. The
// caller's own context keeps its mark.
func TestAdmitsAnswersWithTheEnginesAuthorityInsideAConfinedRequest(t *testing.T) {
	tenant, workspace := model.NewTenantID(), model.NewID()
	admin := auth.ScopedPrincipal(model.NewID(), "admin", tenant, auth.RoleAdmin)
	s := &Server{authz: auth.NewAuthorizer(nil, auth.WithScopedGrants(readsUnderTheBoundary{})), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx := context.WithValue(t.Context(), ctxKeyModuleBoundary, moduleRequestBoundary{tenant: tenant, workspace: workspace})
	req := auth.Request{Principal: admin, Permission: "sessions:run:admin", Tenant: tenant,
		Resource: auth.ResourceAttrs{Kind: "run", ID: model.NewID().String(), WorkspaceID: workspace}}
	if !s.Admits(ctx, req) {
		t.Error("an administrator asked inside a confined request was refused: the authorization read ran under the module boundary")
	}
	if _, marked := moduleBoundaryFrom(ctx, tenant); !marked {
		t.Error("Admits lifted the confinement mark from the caller's context")
	}
}

// errorsEveryone is a deny overlay that cannot evaluate any request, as a policy decision
// point that does not answer.
type errorsEveryone struct{}

func (errorsEveryone) Evaluate(context.Context, auth.Request) (auth.Decision, error) {
	return auth.Decision{}, errors.New("the policy decision point did not answer")
}

// RefusedForWantOfGrant is true only for the plain refusal: no role or grant holds the
// permission and nothing else refused it. An admission, a forbid, a fault and a door that
// leaves no decision are false, so a handler that widens access on "not granted" does not
// widen it on a fault.
func TestRefusedForWantOfGrantTellsThePlainRefusalFromAnyOther(t *testing.T) {
	tenant := model.NewTenantID()
	viewer := auth.ScopedPrincipal(model.NewID(), "viewer", tenant, auth.RoleViewer)
	owner := auth.ScopedPrincipal(model.NewID(), "owner", tenant, auth.RoleOwner)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ask := func(p auth.Principal, perm auth.Permission) auth.Request {
		return auth.Request{Principal: p, Permission: perm, Tenant: tenant, Resource: auth.ResourceFor(perm)}
	}
	for _, c := range []struct {
		name string
		az   *auth.Authorizer
		req  auth.Request
		want bool
	}{
		{"a role that does not grant it", auth.NewAuthorizer(nil), ask(viewer, "agent:write"), true},
		{"a role that grants it", auth.NewAuthorizer(nil), ask(viewer, "agent:read"), false},
		{"a deny overlay refuses it", auth.NewAuthorizer(deniesEveryone{}), ask(owner, "agent:write"), false},
		{"the overlay cannot evaluate it", auth.NewAuthorizer(errorsEveryone{}), ask(owner, "agent:write"), false},
	} {
		s := &Server{authz: c.az, log: log}
		mc := ModuleContext{Principal: c.req.Principal, Tenant: tenant, Admission: s.Admits}
		if got := mc.RefusedForWantOfGrant(t.Context(), c.req); got != c.want {
			t.Errorf("%s: RefusedForWantOfGrant = %v, want %v", c.name, got, c.want)
		}
	}
	refuses := ModuleContext{Admission: func(context.Context, auth.Request) bool { return false }}
	if refuses.RefusedForWantOfGrant(t.Context(), ask(viewer, "agent:write")) {
		t.Error("a door that is not the server's left no decision, and RefusedForWantOfGrant answered true")
	}
	if (ModuleContext{}).RefusedForWantOfGrant(t.Context(), ask(viewer, "agent:write")) {
		t.Error("a context with no door answered true")
	}
}
