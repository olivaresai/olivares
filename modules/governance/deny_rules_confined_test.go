// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// pageModule is a module with one page, whose handler does what the test gives it.
type pageModule struct {
	h      *harness
	tenant model.TenantID
	legal  model.ID // a department
	bot    model.Agent
	kim    string // the session of an editor confined to Legal
	ola    string // the session of an editor in no department

	serve func(context.Context, api.ModuleContext)
}

func (*pageModule) APINamespace() string           { return "pages" }
func (*pageModule) Permissions() []auth.Permission { return []auth.Permission{"pages:page:read"} }
func (p *pageModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle(http.MethodGet, "/one", "pages:page:read", func(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute) // evidence wants a deadline
		defer cancel()
		p.serve(ctx, mc)
		w.WriteHeader(http.StatusNoContent)
	})
}

// newPage is the page in an organization created after the server started.
func newPage(t *testing.T) (*pageModule, string) {
	t.Helper()
	p := &pageModule{}
	p.h = newHarnessWith(t, harnessOpts{extraModules: []api.Module{p}})
	admin := p.h.adminLogin()
	p.tenant = p.h.createOrg(admin, "larkspur")
	p.legal = p.h.createWorkspace(p.tenant, "legal")
	p.bot = p.h.createAgentIn(p.tenant, "bot", p.legal)
	_, p.kim = p.h.confinedUser(admin, p.tenant, "kim@larkspur.example", auth.RoleEditor, p.legal)
	_, p.ola = p.h.roleUser(admin, p.tenant, "ola@larkspur.example", auth.RoleEditor)
	return p, admin
}

// open asks for the page with a session and has its handler do serve.
func (p *pageModule) open(t *testing.T, who, session string, serve func(context.Context, api.ModuleContext)) {
	t.Helper()
	p.serve = serve
	if r := p.h.do(http.MethodGet, "/v1/m/pages/one", session, nil, tenantHdr(p.tenant)); r.code != http.StatusNoContent {
		t.Errorf("%s: the page = %d %s, want it served", who, r.code, r.raw)
	}
}

// writeBot is whether the person a request is for may write the agent of Legal.
func (p *pageModule) writeBot(mc api.ModuleContext) auth.Request {
	return auth.Request{Principal: mc.Principal, Tenant: mc.Tenant, Permission: "agent:write",
		Resource: auth.ResourceAttrs{Kind: "agent", ID: p.bot.ID.String(), WorkspaceID: p.legal}}
}

// What a handler asks while it serves a request finds the deny rules in force then, those written
// since the request was admitted included, and its evidence says the same: for a person confined to
// a department, whose request reads that department alone, as for anybody else.
func TestDenyRulesHoldForWhatAHandlerAsksForAPersonInADepartment(t *testing.T) {
	p, admin := newPage(t)
	rules := p.h.gov.RequestEvaluator()
	authorizer := auth.NewAuthorizer(rules, auth.WithScopedGrants(p.h.gov.ScopedGrants()))

	for who, session := range map[string]string{"Kim, confined to Legal": p.kim, "Ola, in no department": p.ola} {
		p.open(t, who, session, func(ctx context.Context, mc api.ModuleContext) {
			expect := func(when string, allowed bool, evidence auth.CheckVerdict) {
				t.Helper()
				if d := authorizer.Authorize(ctx, p.writeBot(mc)); d.Allow != allowed {
					t.Errorf("%s, %s: allowed = %t (%s), want %t", who, when, d.Allow, d.Reason, allowed)
				}
				if d, err := rules.(auth.PolicyEvidenceEvaluator).EvaluateEvidence(ctx, p.writeBot(mc)); err != nil || d.ForbidAbsence.Verdict != evidence {
					t.Errorf("%s, %s: evidence = %+v, %v; want verdict %v", who, when, d.ForbidAbsence, err, evidence)
				}
			}
			expect("with no rule", true, auth.CheckClean)
			rule := p.h.authorPolicy(admin, p.tenant, "read only", map[string]any{"rules": []any{map[string]any{"deny": true, "permission": "agent:write"}}})
			expect("under a rule written since", false, auth.CheckBroken)
			if r := p.h.do(http.MethodDelete, "/v1/m/governance/policies/"+rule, admin, nil, tenantHdr(p.tenant)); r.code >= http.StatusBadRequest {
				t.Fatalf("lift the rule = %d %s", r.code, r.raw)
			}
			expect("once it is lifted", true, auth.CheckClean)
		})
	}
}

// The policies of an organization created while the server runs are read at the first question that
// asks for evidence. When a handler asks it for a person confined to a department they are read all
// the same, and everybody in the organization goes on being served.
func TestAnOrganizationIsServedAfterADepartmentAsksItsFirstEvidence(t *testing.T) {
	p, _ := newPage(t)
	p.open(t, "Kim, confined to Legal", p.kim, func(ctx context.Context, mc api.ModuleContext) {
		d, err := p.h.gov.ScopedGrants().(auth.ScopedEvidenceAuthorizer).ScopedEvidence(ctx, p.writeBot(mc))
		if err != nil || d.ForbidAbsence.Verdict != auth.CheckClean {
			t.Errorf("the first evidence of the organization = %+v, %v; want verdict %v", d.ForbidAbsence, err, auth.CheckClean)
		}
	})
	for who, session := range map[string]string{"Kim, after it": p.kim, "Ola, in no department": p.ola} {
		p.open(t, who, session, func(context.Context, api.ModuleContext) {})
	}
}
