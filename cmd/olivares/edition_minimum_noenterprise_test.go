// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/store"
)

// The other tests of this package exercise each module at the edition that holds it, so
// the package runs them without the Community route gate (TestMain calls beforeTests after
// every init); TestCommunityRefusesEngineerAuthoringKeepsStoredReads installs the gate
// this build ships.
func init() { beforeTests = func() { thisEdition.routeGate = nil } }

// TestCommunityRefusesEngineerAuthoringKeepsStoredReads: knowledge is placed in Olivares AI
// Engineer (modules.json). In the Community build a new knowledge base is refused with
// 403 edition_required naming Engineer, while the one stored before stays readable.
// communityGateHarness boots a sqlite engine with an administrator and an organization
// behind the Community build's route gate, unarmed until arm is called, so a test can
// store data first as an upgraded server holds it.
func communityGateHarness(t *testing.T) (h *harness, arm func()) {
	t.Helper()
	communityRouteGate := editionPortsForBuild().routeGate
	if communityRouteGate == nil {
		t.Fatal("the Community build has no route gate: a capability placed above Community is served")
	}
	armed := false
	h = gatedHarness(t, func(method, pattern string) error {
		if !armed {
			return nil
		}
		return communityRouteGate(method, pattern)
	})
	return h, func() { armed = true }
}

// routeRefusal is the body of 403 edition_required.
type routeRefusal struct {
	Error struct {
		Code       string `json:"code"`
		Message    string `json:"message"`
		Edition    string `json:"edition"`
		Capability string `json:"capability"`
	} `json:"error"`
}

func TestCommunityRefusesEngineerAuthoringKeepsStoredReads(t *testing.T) {
	h, arm := communityGateHarness(t)

	// MCP servers managed for sessions are placed in Engineer (reads_below: yes):
	// a server configured before the placement stays readable in Community, while authoring a
	// new one or calling the withheld knowledge namespace answers 403 edition_required naming
	// Engineer.
	var gateway struct {
		Version any `json:"version"`
	}
	if code := h.reqInto("GET", "/v1/console/mcp-gateway", h.adminToken, h.tenantA, nil, &gateway); code != http.StatusOK {
		t.Fatalf("read the MCP gateway = %d", code)
	}
	if code, raw := h.req("POST", "/v1/console/mcp-gateway/servers", h.adminToken, h.tenantA, map[string]any{
		"version": gateway.Version, "server": map[string]any{"name": "stored-before", "command": "npx"},
	}); code != http.StatusCreated {
		t.Fatalf("create stored MCP server = %d %s", code, raw)
	}

	arm()
	for _, tc := range []struct {
		method, path, capability, message string
		body                              any
	}{
		{"POST", "/v1/m/knowledge/kbs", "knowledge", "Knowledge is part of Olivares AI Engineer.", map[string]any{"name": "new-one", "classification": "public"}},
		{"GET", "/v1/m/knowledge/kbs/stored-before", "knowledge", "Knowledge is part of Olivares AI Engineer.", nil},
		{"POST", "/v1/console/mcp-gateway/servers", "mcp-gateway", "MCP server management is part of Olivares AI Engineer.", map[string]any{"version": gateway.Version, "server": map[string]any{"name": "new-one", "command": "npx"}}},
	} {
		code, raw := h.req(tc.method, tc.path, h.adminToken, h.tenantA, tc.body)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
			refusal.Error.Capability != tc.capability || refusal.Error.Message != tc.message {
			t.Fatalf("%s %s in Community = %d %s; want 403 edition_required, edition engineer, capability %s", tc.method, tc.path, code, raw, tc.capability)
		}
	}
	if code, raw := h.req("GET", "/v1/console/mcp-gateway", h.adminToken, h.tenantA, nil); code != http.StatusOK || !strings.Contains(string(raw), "stored-before") {
		t.Fatalf("read of the stored MCP server = %d %s; want 200 containing stored-before", code, raw)
	}
}

// Adoption (who uses what across the organization) is usage per person and
// department, so it is Olivares AI Business, and authoring a budget is Business too
// (docs/editions.md). In the Community build every adoption read and every budget create
// or change answers 403 edition_required naming Business, and never data.
func TestCommunityRefusesAdoptionReadsAndBudgetAuthoring(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, c := range []struct {
		method, path, capability, message string
		body                              any
	}{
		{"GET", "/v1/m/adoption/summary", "adoption", "Claude adoption is part of Olivares AI Business.", nil},
		{"GET", "/v1/m/adoption/trend", "adoption", "Claude adoption is part of Olivares AI Business.", nil},
		{"GET", "/v1/m/adoption/teams", "adoption", "Claude adoption is part of Olivares AI Business.", nil},
		{"GET", "/v1/m/adoption/discrepancy", "adoption", "Claude adoption is part of Olivares AI Business.", nil},
		{"GET", "/v1/m/adoption/developers", "adoption", "Claude adoption is part of Olivares AI Business.", nil},
		{"POST", "/v1/m/finops/budgets", "budgets", "Budget management is part of Olivares AI Business.", map[string]any{"name": "team", "limit_usd": 10}},
		{"PUT", "/v1/m/finops/budgets/b1", "budgets", "Budget management is part of Olivares AI Business.", map[string]any{"limit_usd": 20}},
	} {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, c.body)
			var refusal routeRefusal
			_ = json.Unmarshal(raw, &refusal)
			if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
				refusal.Error.Capability != c.capability || refusal.Error.Message != c.message {
				t.Fatalf("%s %s in Community = %d %s; want 403 edition_required, edition business, capability %s", c.method, c.path, code, raw, c.capability)
			}
		})
	}
}

// Granting a folder to a person is Olivares AI Engineer and to a department Business
// (docs/editions.md). Behind the Community build's route gate each
// grant answers 403 edition_required naming the edition that has its shape: Engineer for a
// person, Business for a department; revoking a stored grant stays open.
func TestCommunityRefusesFolderGrants(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	// A folder granted to a person is Engineer; to a department, Business (T9).
	for kind, want := range map[string]struct{ subject, edition, capability, message string }{
		"person":          {"user", "engineer", "folder-grants", "Granting a folder to a person is part of Olivares AI Engineer."},
		"directory group": {"group", "business", "scoped-grants", "Granting a folder to a directory group is part of Olivares AI Business."},
	} {
		code, raw := h.req("POST", "/v1/m/governance/rbac/grants", h.adminToken, h.tenantA, map[string]any{
			"subject_kind": want.subject, "subject_ref": "s1", "role": "viewer", "scope_tree": "folder", "scope_ref": "f1",
		})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != want.edition ||
			refusal.Error.Capability != want.capability || refusal.Error.Message != want.message {
			t.Errorf("a folder grant to a %s in Community = %d %s; want 403 edition_required naming %s, %q", kind, code, raw, want.edition, want.message)
		}
	}
}

// The FOCUS spend export streams every cost row of the organization with the person who
// spent it (x_Actor): spend per person across the organization, which is Olivares AI
// Business (docs/editions.md). In the Community build it answers 403 edition_required
// naming Business and never a row.
func TestCommunityRefusesSpendExport(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	code, raw := h.req("GET", "/v1/m/finops/spend/export", h.adminToken, h.tenantA, nil)
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
		refusal.Error.Capability != "spend-export" || refusal.Error.Message != "Spend export is part of Olivares AI Business." {
		t.Fatalf("GET /v1/m/finops/spend/export in Community = %d %s; want 403 edition_required, edition business, capability spend-export", code, raw)
	}
}

// The usage page and a person's own limits are Olivares AI Engineer (key usage). The usage
// across sessions is a view computed from the runs: it stores
// nothing, so below Engineer it closes. In the Community build every spelling of its read,
// the one the usage page, Operations and `olivares session usage` make, answers 403
// edition_required naming Engineer, and never a total. What Community keeps is the cost of
// each session, in that session (U1): the Sessions list stays open.
func TestCommunityRefusesTheUsagePage(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, query := range []string{"", "?group_by=model", "?group_by=account", "?group_by=provider", "?group_by=tool", "?group_by=person", "?group_by=model&bucket=day"} {
		t.Run("GET /v1/m/sessions/usage"+query, func(t *testing.T) {
			code, raw := h.req("GET", "/v1/m/sessions/usage"+query, h.adminToken, h.tenantA, nil)
			var refusal routeRefusal
			_ = json.Unmarshal(raw, &refusal)
			if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
				refusal.Error.Capability != "usage" || refusal.Error.Message != "Usage and limit management is part of Olivares AI Engineer." {
				t.Fatalf("GET /v1/m/sessions/usage%s in Community = %d %s; want 403 edition_required, edition engineer, capability usage", query, code, raw)
			}
		})
	}
	if code, raw := h.req("GET", "/v1/m/sessions/runs", h.adminToken, h.tenantA, nil); code != http.StatusOK {
		t.Fatalf("GET /v1/m/sessions/runs in Community = %d %s; want 200, each session's own cost stays Community (U1)", code, raw)
	}
}

// What Community keeps of usage is the tokens and cost of each
// session, shown in that session and in the Sessions list. Both come from the run reads,
// not from the usage page's totals, so with the Community route gate armed a session the
// person launched still lists and reads with its own input and output tokens and cost,
// while GET /v1/m/sessions/usage is refused.
func TestCommunityKeepsEachSessionsCost(t *testing.T) {
	h, arm := communityGateHarness(t)
	ctx := context.Background()
	admin, err := h.authr.Authenticate(ctx, h.adminToken)
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := model.ParseTenantID(h.tenantA)
	if err != nil {
		t.Fatal(err)
	}
	runRef := model.NewID().String()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{
			"run_ref": runRef, "transport": "stream-json", "permission_mode": "default",
			"isolation": "native", "state": "stopped", "last_event_seq": int64(0),
			"launcher_user_id": admin.UserID.String(),
			"input_tokens":     int64(1200), "output_tokens": int64(345), "cost_micro_usd": int64(6789),
		})
		return err
	}); err != nil {
		t.Fatalf("seed the person's own session: %v", err)
	}
	arm()

	if code, raw := h.req("GET", "/v1/m/sessions/usage?group_by=model", h.adminToken, h.tenantA, nil); code != http.StatusForbidden {
		t.Fatalf("GET /v1/m/sessions/usage in Community = %d %s; want 403, the usage page is Engineer (U2)", code, raw)
	}
	type runCost struct {
		RunRef       string `json:"run_ref"`
		InputTokens  *int64 `json:"input_tokens"`
		OutputTokens *int64 `json:"output_tokens"`
		CostMicroUSD *int64 `json:"cost_micro_usd"`
	}
	hasItsCost := func(r runCost) bool {
		return r.InputTokens != nil && *r.InputTokens == 1200 && r.OutputTokens != nil && *r.OutputTokens == 345 &&
			r.CostMicroUSD != nil && *r.CostMicroUSD == 6789
	}

	// The Sessions list.
	var list struct {
		Items []runCost `json:"items"`
	}
	code, raw := h.req("GET", "/v1/m/sessions/runs", h.adminToken, h.tenantA, nil)
	if code != http.StatusOK || json.Unmarshal(raw, &list) != nil {
		t.Fatalf("GET /v1/m/sessions/runs in Community = %d %s; want 200", code, raw)
	}
	listed := false
	for _, it := range list.Items {
		if it.RunRef == runRef {
			listed = true
			if !hasItsCost(it) {
				t.Errorf("the Sessions list in Community carries %s as %s; want its tokens (1200 in, 345 out) and cost (6789)", runRef, raw)
			}
		}
	}
	if !listed {
		t.Errorf("the Sessions list in Community does not carry the person's own session %s: %s", runRef, raw)
	}

	// The session itself.
	var one runCost
	code, raw = h.req("GET", "/v1/m/sessions/runs/"+runRef, h.adminToken, h.tenantA, nil)
	if code != http.StatusOK || json.Unmarshal(raw, &one) != nil || !hasItsCost(one) {
		t.Errorf("GET /v1/m/sessions/runs/%s in Community = %d %s; want 200 with its tokens (1200 in, 345 out) and cost (6789)", runRef, code, raw)
	}
}

// FinOps spend analysis across teams and projects is Olivares AI Business (docs/editions.md):
// spend, forecasts, team summaries, seat utilization, outcome value, cost centers, model
// rates, comparisons and chargeback statements. In the Community build each of these routes
// answers 403 edition_required naming Business, the one refusal the console maps, never a
// row. The Community build does not carry the FinOps module: what it stored stays in the store
// and in `olivares dr backup`, and the same server reads it again with a license; a Community
// binary refuses a withheld module's reads too, since reads below hold only in the build that
// carries the module. So the
// stored budgets and the alert list answer the module's own refusal, as every other path of
// the namespace that no route-gate row places does.
func TestCommunityRefusesFinOpsSpendAnalysis(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, r := range [][2]string{
		{"GET", "/v1/m/finops/spend"}, {"GET", "/v1/m/finops/spend/summary"}, {"GET", "/v1/m/finops/spend/trend"},
		{"GET", "/v1/m/finops/spend/reconciliation"}, {"GET", "/v1/m/finops/spend/allocation"},
		{"GET", "/v1/m/finops/spend/changes"}, {"GET", "/v1/m/finops/spend/unified"},
		{"GET", "/v1/m/finops/spend/work-items/w1"}, {"GET", "/v1/m/finops/spend/work-items?ids=w1"},
		{"GET", "/v1/m/finops/forecast"}, {"GET", "/v1/m/finops/recommendations"},
		{"GET", "/v1/m/finops/analytics/team-summary"},
		{"POST", "/v1/m/finops/seats"}, {"GET", "/v1/m/finops/seats/utilization"},
		{"POST", "/v1/m/finops/outcomes"}, {"GET", "/v1/m/finops/outcomes"},
		{"GET", "/v1/m/finops/value"}, {"GET", "/v1/m/finops/value/summary"},
		{"GET", "/v1/m/finops/cost-centers"}, {"POST", "/v1/m/finops/cost-centers"},
		{"GET", "/v1/m/finops/cost-centers/c1"}, {"PUT", "/v1/m/finops/cost-centers/c1"},
		{"DELETE", "/v1/m/finops/cost-centers/c1"}, {"GET", "/v1/m/finops/cost-centers/c1/mappings"},
		{"POST", "/v1/m/finops/cost-centers/c1/mappings"}, {"DELETE", "/v1/m/finops/cost-centers/c1/mappings/m1"},
		{"GET", "/v1/m/finops/model-rates"}, {"POST", "/v1/m/finops/model-rates"},
		{"GET", "/v1/m/finops/model-rates/r1"}, {"PUT", "/v1/m/finops/model-rates/r1"},
		{"DELETE", "/v1/m/finops/model-rates/r1"}, {"GET", "/v1/m/finops/comparison"},
		{"POST", "/v1/m/finops/statements/generate"}, {"GET", "/v1/m/finops/statements"},
		{"GET", "/v1/m/finops/statements/s1"}, {"GET", "/v1/m/finops/statements/s1/export"},
	} {
		t.Run(r[0]+" "+r[1], func(t *testing.T) {
			var body any
			if r[0] == "POST" || r[0] == "PUT" {
				body = map[string]any{}
			}
			code, raw := h.req(r[0], r[1], h.adminToken, h.tenantA, body)
			var refusal routeRefusal
			_ = json.Unmarshal(raw, &refusal)
			if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
				refusal.Error.Capability != "finops" || refusal.Error.Message != "FinOps spend analysis is part of Olivares AI Business." {
				t.Fatalf("%s %s in Community = %d %s; want 403 edition_required, edition business, capability finops", r[0], r[1], code, raw)
			}
		})
	}
	// The withheld module's reads: its refusal, as clients know it from the module.
	const refusal = `{"error":{"code":"module_error","message":"FinOps is a Business feature: https://olivares.ai/pricing"}}`
	for _, path := range []string{"/v1/m/finops/budgets", "/v1/m/finops/alerts"} {
		if code, raw := h.req("GET", path, h.adminToken, h.tenantA, nil); code != http.StatusNotImplemented || strings.TrimSpace(string(raw)) != refusal {
			t.Errorf("GET %s in Community = %d %s; want 501 %s", path, code, raw, refusal)
		}
	}
}

// The lifecycle of non-human identities, workload identity federation, keys held in the
// customer's key service and data residency are Olivares AI Business. Each of their routes
// answers 403 edition_required naming Business below it, the one
// refusal the console maps, in place of the build's own answer; the SSO status read beside
// them is not placed, and neither is remediating a non-human identity
// (TestCommunityAnswersNHIRemediation).
func TestCommunityRefusesIdentityPosture(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, r := range []struct{ method, path, capability, message string }{
		{"GET", "/v1/m/governance/nhi", "nhi-lifecycle", "Non-human identity lifecycle is part of Olivares AI Business."},
		{"GET", "/v1/m/governance/nhi/posture", "nhi-lifecycle", "Non-human identity lifecycle is part of Olivares AI Business."},
		{"GET", "/v1/m/governance/nhi/n1/events", "nhi-lifecycle", "Non-human identity lifecycle is part of Olivares AI Business."},
		{"PUT", "/v1/m/governance/nhi/n1/ownership", "nhi-lifecycle", "Non-human identity lifecycle is part of Olivares AI Business."},
		{"POST", "/v1/m/governance/nhi/sweep", "nhi-lifecycle", "Non-human identity lifecycle is part of Olivares AI Business."},
		{"GET", "/v1/m/identity/wif", "workload-identity", "Workload identity federation is part of Olivares AI Business."},
		{"GET", "/v1/m/identity/external-keys", "external-keys", "Keys held in your key service are part of Olivares AI Business."},
		{"GET", "/v1/m/identity/residency", "residency", "Data residency is part of Olivares AI Business."},
	} {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			var body any
			if r.method == "POST" || r.method == "PUT" {
				body = map[string]any{}
			}
			code, raw := h.req(r.method, r.path, h.adminToken, h.tenantA, body)
			var refusal routeRefusal
			_ = json.Unmarshal(raw, &refusal)
			if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
				refusal.Error.Capability != r.capability || refusal.Error.Message != r.message {
				t.Fatalf("%s %s in Community = %d %s; want 403 edition_required, edition business, capability %s", r.method, r.path, code, raw, r.capability)
			}
		})
	}
	code, raw := h.req("GET", "/v1/m/identity/sso", h.adminToken, h.tenantA, nil)
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if refusal.Error.Code == "edition_required" {
		t.Errorf("GET /v1/m/identity/sso in Community = %d %s; the SSO status read is not placed", code, raw)
	}
}

// Remediating a non-human identity needs no license in the licensed build:
// rotating it, offboarding it and finalizing the offboarding pass the route gate. The Community
// build holds no such identity, so they reach its own answer, 501, and the Community API
// documents, web client and SDKs leave them out. Restoring an offboarded identity, a sibling
// route of the same lifecycle, stays placed at Business.
func TestCommunityAnswersNHIRemediation(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, path := range []string{
		"/v1/m/governance/nhi/n1/rotate",
		"/v1/m/governance/nhi/n1/offboard",
		"/v1/m/governance/nhi/n1/offboard/finalize",
	} {
		code, raw := h.req("POST", path, h.adminToken, h.tenantA, map[string]any{})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusNotImplemented || refusal.Error.Code == "edition_required" {
			t.Errorf("POST %s in Community = %d %s; want the build's own 501, not an edition refusal", path, code, raw)
		}
	}
	remediation := []string{"/v1/m/governance/nhi/{ref}/rotate", "/v1/m/governance/nhi/{ref}/offboard", "/v1/m/governance/nhi/{ref}/offboard/finalize"}
	for _, rel := range []string{"web/openapi/openapi.json", "web/openapi/openapi.beta.json"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if len(doc.Paths) == 0 {
			t.Fatalf("%s describes no path", rel)
		}
		for _, route := range remediation {
			if _, ok := doc.Paths[route]["post"]; ok {
				t.Errorf("%s describes POST %s, which the Community build answers only with 501", rel, route)
			}
		}
	}
	for _, rel := range []string{"web/src/lib/api/openapi.gen.ts", "clients/go/operations.gen.go", "clients/typescript/src/operations.gen.ts",
		"clients/python/src/olivares_client/_operations.py", "clients/java/src/main/java/ai/olivares/client/Client.java"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		for _, route := range remediation {
			if strings.Contains(string(raw), "'"+route+"'") || strings.Contains(string(raw), `"`+route+`"`) {
				t.Errorf("%s names %s, which the Community build answers only with 501", rel, route)
			}
		}
	}
	code, raw := h.req("POST", "/v1/m/governance/nhi/n1/restore", h.adminToken, h.tenantA, map[string]any{})
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
		refusal.Error.Capability != "nhi-lifecycle" {
		t.Errorf("POST /v1/m/governance/nhi/n1/restore in Community = %d %s; want 403 edition_required naming business", code, raw)
	}
}

// TestCommunityDescribesNoBusinessRefusalTwin: connections,
// break-glass (R22), shared vaults (X7), tool version rings (FL4) and the directory roster sync
// (I5) are Business capabilities the Community build holds nothing of. It answers each of their
// routes only with its refusal stub, through the gate unchanged, and its API documents, web
// client and SDKs describe none of them. Registering a managed agent identity, the joiner of the
// non-human identity lifecycle (M5), is refused by the gate naming Business; binding an agent to
// a stored identity is refused naming Engineer (identity-binding).
func TestCommunityDescribesNoBusinessRefusalTwin(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/m/sessions/connections"},
		{"PUT", "/v1/m/sessions/connections/c1"},
		{"GET", "/v1/m/governance/breakglass"},
		{"POST", "/v1/m/governance/vaults"},
		{"GET", "/v1/m/sessions/tool-rings"},
	} {
		code, raw := h.req(tc.method, tc.path, h.adminToken, h.tenantA, map[string]any{})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required naming business", tc.method, tc.path, code, raw)
		}
	}
	if code, raw := h.req("POST", "/v1/m/governance/roster/sync", h.adminToken, h.tenantA, map[string]any{}); code != http.StatusNotImplemented {
		t.Errorf("POST /v1/m/governance/roster/sync in Community = %d %s; want the build's own 501", code, raw)
	}
	code, raw := h.req("POST", "/v1/m/governance/agents", h.adminToken, h.tenantA, map[string]any{"identity_ref": "i1", "sponsor_ref": "s1"})
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
		refusal.Error.Capability != "nhi-lifecycle" || refusal.Error.Message != "Non-human identity lifecycle is part of Olivares AI Business." {
		t.Errorf("POST /v1/m/governance/agents in Community = %d %s; want 403 edition_required naming business, capability nhi-lifecycle", code, raw)
	}
	code, raw = h.req("POST", "/v1/m/governance/agents/a1/identity", h.adminToken, h.tenantA, map[string]any{})
	refusal = routeRefusal{}
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
		refusal.Error.Capability != "identity-binding" {
		t.Errorf("POST /v1/m/governance/agents/a1/identity in Community = %d %s; want 403 edition_required naming engineer, capability identity-binding (M4)", code, raw)
	}
	// Unbinding stays every edition's: a stored binding can always be removed.
	code, raw = h.req("DELETE", "/v1/m/governance/agents/a1/identity", h.adminToken, h.tenantA, nil)
	refusal = routeRefusal{}
	_ = json.Unmarshal(raw, &refusal)
	if refusal.Error.Code == "edition_required" {
		t.Errorf("DELETE /v1/m/governance/agents/a1/identity in Community = %d %s; unbinding is every edition's", code, raw)
	}

	gone := map[string][]string{
		"/v1/m/sessions/connections":                             {"get"},
		"/v1/m/sessions/connections/{name}":                      {"put", "delete"},
		"/v1/m/sessions/connections/{name}/test":                 {"post"},
		"/v1/m/sessions/connections/{name}/grants/{workspace}":   {"put", "delete"},
		"/v1/m/sessions/connections/{name}/subjects/{kind}/{id}": {"put", "delete"},
		"/v1/m/governance/breakglass":                            {"get", "post"},
		"/v1/m/governance/breakglass/consume":                    {"post"},
		"/v1/m/governance/breakglass/{id}":                       {"get"},
		"/v1/m/governance/breakglass/{id}/uses":                  {"get"},
		"/v1/m/governance/breakglass/{id}/revoke":                {"post"},
		"/v1/m/governance/breakglass/{id}/review":                {"post"},
		"/v1/m/governance/vaults":                                {"get", "post"},
		"/v1/m/governance/vaults/{id}/shares":                    {"get", "put", "delete"},
		"/v1/m/sessions/tool-rings":                              {"get"},
		"/v1/m/sessions/tool-rings/{driver}":                     {"put"},
		"/v1/m/sessions/tool-rings/{driver}/promote":             {"post"},
		"/v1/m/sessions/tool-rings/{driver}/rollback":            {"post"},
		"/v1/m/governance/roster/sync":                           {"post"},
		"/v1/m/governance/agents":                                {"post"},
	}
	for _, rel := range []string{"web/openapi/openapi.json", "web/openapi/openapi.beta.json"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if len(doc.Paths) == 0 {
			t.Fatalf("%s describes no path", rel)
		}
		for route, methods := range gone {
			for _, method := range methods {
				if _, ok := doc.Paths[route][method]; ok {
					t.Errorf("%s describes %s %s, which the Community build does not serve", rel, strings.ToUpper(method), route)
				}
			}
		}
	}
	for _, rel := range []string{"web/src/lib/api/openapi.gen.ts", "clients/go/operations.gen.go", "clients/typescript/src/operations.gen.ts",
		"clients/python/src/olivares_client/_operations.py", "clients/java/src/main/java/ai/olivares/client/Client.java"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		for route := range gone {
			if strings.Contains(string(raw), "'"+route+"'") || strings.Contains(string(raw), `"`+route+`"`) {
				t.Errorf("%s names %s, which the Community build does not serve", rel, route)
			}
		}
	}
}

// TestCommunityCarriesNoGuardianLoops: guardian loops (rules over findings that stop an agent,
// quarantine its identity or stop the estate on their own) are AI runtime security, Olivares AI
// Business, and live with the R27 add-on. A Community build serves none of them:
// each route answers as a withheld capability does, reads included, 403 edition_required naming
// Olivares AI Business under the capability the console names (guardian-rules). The answer is
// the engine's, after authentication: an anonymous request gets its route's 401. Before this,
// creating a rule answered 201 and reading rules and actions answered 200.
func TestCommunityCarriesNoGuardianLoops(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	// The build's own HTTP surface in front of the engine's router, as `olivares serve` mounts it.
	h.h = thisEdition.routes(h.h, nil, discardLog())
	if code, raw := h.req("GET", "/v1/m/governance/guardian/rules", "", h.tenantA, nil); code != http.StatusUnauthorized {
		t.Errorf("an anonymous GET /v1/m/governance/guardian/rules in Community = %d %.200s; want the route's 401", code, raw)
	}
	for _, tc := range []struct{ method, path string }{
		{"GET", "/v1/m/governance/guardian/rules"},
		{"POST", "/v1/m/governance/guardian/rules"},
		{"PUT", "/v1/m/governance/guardian/rules/01a1f548-803e-737e-8b20-0de37e6e0f72"},
		{"DELETE", "/v1/m/governance/guardian/rules/01a1f548-803e-737e-8b20-0de37e6e0f72"},
		{"GET", "/v1/m/governance/guardian/actions"},
	} {
		code, raw := h.req(tc.method, tc.path, h.adminToken, h.tenantA, map[string]any{
			"name": "stop on critical", "match_kinds": "secret_leak", "min_severity": "critical", "action": "stop_agent", "mode": "auto",
		})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
			refusal.Error.Capability != "guardian-rules" || refusal.Error.Message != "Guardian rule management is part of Olivares AI Business." {
			t.Errorf("%s %s in Community = %d %.200s; want 403 edition_required, edition business, capability guardian-rules", tc.method, tc.path, code, raw)
		}
	}
}

// TestCommunityDocumentsNoGuardianLoops: a route a build does not serve is absent from that
// build's API documents (owner, 2026-11-19). Guardian loops ride the R27 add-on, so the Community
// stable and beta documents, the console's types and the Community SDKs describe none of their
// five operations; the licensed build's documents carry them.
func TestCommunityDocumentsNoGuardianLoops(t *testing.T) {
	routes := []string{"/v1/m/governance/guardian/rules", "/v1/m/governance/guardian/rules/{id}", "/v1/m/governance/guardian/actions"}
	for _, rel := range []string{"web/openapi/openapi.json", "web/openapi/openapi.beta.json"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Paths map[string]map[string]json.RawMessage `json:"paths"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		if len(doc.Paths) == 0 {
			t.Fatalf("%s describes no path", rel)
		}
		for _, route := range routes {
			if ops, ok := doc.Paths[route]; ok {
				t.Errorf("%s describes %s (%d operation(s)), which the Community build does not serve", rel, route, len(ops))
			}
		}
	}
	for _, rel := range []string{"web/src/lib/api/openapi.gen.ts", "clients/go/operations.gen.go", "clients/typescript/src/operations.gen.ts",
		"clients/python/src/olivares_client/_operations.py", "clients/java/src/main/java/ai/olivares/client/Client.java"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "/v1/m/governance/guardian/") {
			t.Errorf("%s names a guardian route, which the Community build does not serve", rel)
		}
	}
}

// TestCommunityOpensNoStoredSharedVault: a shared vault (Business) that a licensed
// server stored, a folder `vault:` with an editor grant to a person, opens nothing in the
// Community build (rule 5: it does not carry the code; section 3.15: it refuses the module's
// reads too). Through the organization's secrets routes the person can neither write an item
// into it nor reveal one, each refused with 403 edition_required naming Olivares AI Business, and
// the list leaves it out (before this rule, the write and the reveal both answered 200).
func TestCommunityOpensNoStoredSharedVault(t *testing.T) {
	h, arm := communityGateHarness(t)
	ctx := context.Background()
	var person struct {
		ID string `json:"id"`
	}
	if code := h.reqInto("POST", "/v1/users", h.adminToken, "", map[string]any{
		"email": "ana@vault.test", "display_name": "Ana", "password": "ana-fixture-1234", "superadmin": false, "tenant": h.tenantA, "role": "viewer",
	}, &person); code != http.StatusCreated || person.ID == "" {
		t.Fatalf("create the person = %d", code)
	}
	var vault model.ID
	if err := h.st.Mutate(ctx, model.TenantID(h.tenantA), func(sc store.Scope) error {
		v, err := sc.Resources().Create(ctx, model.Resource{Name: "team", Kind: "folder", URI: auth.SharedVaultURIPrefix + "team"})
		vault = v.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The grant a licensed server stored at the vault's folder. The Community build carries no grant
	// authoring, so the fixture stores it as an upgrade finds it, under the directory authority
	// barrier a grant write takes (the person's authority pinned, as the consent fixtures seed
	// one), and moves the authorization epoch so the engine projects it.
	personID := model.ID(person.ID)
	var authority []store.UserAuthorityFactRef
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		reader, ok := as.(store.AuthUserAuthorityEvidenceScope)
		if !ok {
			t.Fatal("the auth scope exposes no authority reader")
		}
		ref, err := reader.ReadUserAuthorityFact(ctx, personID)
		authority = append(authority, ref)
		return err
	}); err != nil {
		t.Fatalf("read the person's authority: %v", err)
	}
	if err := h.st.Mutate(ctx, model.TenantID(h.tenantA), func(sc store.Scope) error {
		fact, err := directoryEpochFact(ctx, sc)
		if err != nil {
			return err
		}
		locker, ok := sc.(store.DirectoryAuthoritySnapshotLocker)
		if !ok {
			t.Fatal("the scope exposes no directory authority barrier")
		}
		if err := locker.LockDirectoryAuthoritySnapshot(ctx, store.AuthoritySnapshotBundle{
			Facts: []store.AuthorizationFactRef{fact}, UserAuthorities: authority,
		}); err != nil {
			return err
		}
		epochs := sc.(store.AuthorizationEpochStore)
		epoch, err := epochs.ReadAuthorizationEpoch(ctx)
		if err != nil {
			return err
		}
		if _, err := epochs.BumpAuthorizationEpoch(ctx, epoch); err != nil {
			return err
		}
		grants, err := sc.Ext("governance.scoped_grant")
		if err != nil {
			return err
		}
		_, err = grants.Create(ctx, model.Record{
			"subject_kind": "user", "subject_ref": person.ID, "grant_role": "editor", "role_custom": false,
			"scope_tree": "folder", "scope_ref": vault.String(), "scope_class": "", "created_by": "upgrade-fixture", "note": "",
		})
		return err
	}); err != nil {
		t.Fatalf("store the folder grant: %v", err)
	}
	arm()

	token, _, err := h.authr.Login(ctx, "ana@vault.test", "ana-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "shared-vault-fixture-0451"
	item := "vault/" + vault.String() + "/bank"
	for what, call := range map[string]struct {
		method, path string
		body         map[string]any
	}{
		"a write into the stored shared vault": {"PUT", "/v1/console/secrets?scope=tenant", map[string]any{"name": item, "value": `{"type":"note","note":"` + secret + `"}`}},
		"a reveal of its item":                 {"POST", "/v1/console/secrets/reveal?scope=tenant", map[string]any{"name": item}},
	} {
		code, raw := h.req(call.method, call.path, token, h.tenantA, call.body)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != license.EditionBusiness ||
			refusal.Error.Message != "A shared vault is part of Olivares AI Business." || strings.Contains(string(raw), secret) {
			t.Errorf("%s in Community = %d %s, want 403 edition_required naming Olivares AI Business, without the value", what, code, raw)
		}
	}
	if code, raw := h.req("GET", "/v1/console/secrets?scope=tenant", token, h.tenantA, nil); code != http.StatusOK || strings.Contains(string(raw), vault.String()) {
		t.Errorf("the list in Community = %d %s, want no item of the shared vault", code, raw)
	}
}

// TestCommunityRefusesTheRemovedStableWritesNamingTheirEdition: the fifteen stable operations
// the 0.9 Community documents described and the Community documents now leave out (CHANGELOG,
// Removed) answer a Community server's 403 edition_required, and the body names the edition
// that provides each one, so a 0.9 client learns where it went.
func TestCommunityRefusesTheRemovedStableWritesNamingTheirEdition(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, tc := range []struct{ method, path, edition string }{
		{"POST", "/v1/agent-groups", license.EditionBusiness},
		{"PATCH", "/v1/agent-groups/g1", license.EditionBusiness},
		{"PUT", "/v1/agent-groups/g1/members/a1", license.EditionBusiness},
		{"POST", "/v1/console/mcp-gateway/servers", license.EditionEngineer},
		{"PUT", "/v1/console/mcp-gateway/servers/s1", license.EditionEngineer},
		{"POST", "/v1/console/mcp-gateway/servers/s1/test", license.EditionEngineer},
		{"PUT", "/v1/console/mcp-gateway/session-tools", license.EditionEngineer},
		{"PUT", "/v1/console/sso", license.EditionBusiness},
		{"POST", "/v1/console/sso/test", license.EditionBusiness},
		{"PUT", "/v1/console/sso/idps/second", license.EditionBusiness},
		{"POST", "/v1/console/sso/idps/second/test", license.EditionBusiness},
		{"PUT", "/v1/console/sso/tenants/t1", license.EditionBusiness},
		{"POST", "/v1/console/sso/tenants/t1/test", license.EditionBusiness},
		{"PUT", "/v1/console/sso/tenants/t1/idps/second", license.EditionBusiness},
		{"POST", "/v1/console/sso/tenants/t1/idps/second/test", license.EditionBusiness},
	} {
		code, raw := h.req(tc.method, tc.path, h.adminToken, h.tenantA, map[string]any{})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != tc.edition {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required naming %s", tc.method, tc.path, code, raw, tc.edition)
		}
	}
}

// TestEveryModuleRouteMeetsItsPlacement walks every route the production module set mounts and
// asks the Community gate about it: a module placed above Community (modules.json: a title and a
// minimum edition) refuses it, except GET, HEAD and DELETE of a module that keeps stored data
// below its edition; every other module, and a module row without a title (it answers with
// its own refusal), is left open. A route whose namespace has no row in modules.json would be
// served ungated, so it is red too.
func TestEveryModuleRouteMeetsItsPlacement(t *testing.T) {
	rows := map[string]modulespec.Spec{}
	for _, spec := range modulespec.All() {
		rows[spec.Namespace] = spec
	}
	walked, refused := 0, 0
	for _, m := range liveModules(t).all {
		var routes []catalogRoute
		m.APIRoutes(catalogRecorder{ns: m.APINamespace(), out: &routes})
		spec, ok := rows[m.APINamespace()]
		if !ok && len(routes) > 0 {
			t.Errorf("module %q mounts routes and has no row in modules.json: its routes are served ungated", m.APINamespace())
			continue
		}
		for _, r := range routes {
			walked++
			pattern := strings.TrimSuffix("/v1/m/"+r.ns+r.pattern, "/")
			stored := r.method == http.MethodGet || r.method == http.MethodHead || r.method == http.MethodDelete
			wantRefused := spec.Title != "" && spec.Edition != license.EditionCommunity && (!spec.ReadsBelow || !stored)
			// One route of a module the table does not place whole (creating and changing a
			// budget) is placed by its own row in placedRoutes.
			if (pattern == "/v1/m/finops/budgets" || strings.HasPrefix(pattern, "/v1/m/finops/budgets/")) &&
				(r.method == http.MethodPost || r.method == http.MethodPut) {
				wantRefused = true
			}
			// The FOCUS spend export, one GET route of the same module, is placed by its own row.
			if pattern == "/v1/m/finops/spend/export" && (r.method == http.MethodGet || r.method == http.MethodHead) {
				wantRefused = true
			}
			// Creating a shared provider account, one POST route of a module the table does not place,
			// is Engineer's by its own row (ownerless accounts are the people's own in Community).
			if pattern == "/v1/m/sessions/provider-accounts" && r.method == http.MethodPost {
				wantRefused = true
			}
			// The proof of origin and supply-chain evidence of the running binary are in every edition,
			// though the observability module that serves them is Engineer's (openRoutes).
			if (pattern == "/v1/m/observability/attestation" || pattern == "/v1/m/observability/supply-chain") && (r.method == http.MethodGet || r.method == http.MethodHead) {
				wantRefused = false
			}
			// A person's folder grant, one POST route of the governance module, is placed at Engineer.
			if pattern == "/v1/m/governance/rbac/grants" && r.method == http.MethodPost {
				wantRefused = true
			}
			// Custom Cedar and OPA are absent from this build, including the stored history.
			if strings.HasPrefix(pattern, "/v1/m/governance/pdp/") {
				wantRefused = true
			}
			if strings.HasPrefix(pattern, "/v1/m/governance/agentcore-export/") && (r.method == http.MethodGet || r.method == http.MethodHead || r.method == http.MethodPost) {
				wantRefused = true
			}
			if pattern == "/v1/m/governance/rbac/inheritance-filters" || strings.HasPrefix(pattern, "/v1/m/governance/rbac/inheritance-filters/") {
				wantRefused = true
			}
			// The cockpit, one read of the sessions module, is placed at Engineer by its own row.
			if pattern == "/v1/m/sessions/cockpit" && (r.method == http.MethodGet || r.method == http.MethodHead) {
				wantRefused = true
			}
			// The usage across sessions and its computed subroutes are placed at Engineer
			// by their prefix row: they store nothing, so they close below.
			if (pattern == "/v1/m/sessions/usage" || strings.HasPrefix(pattern, "/v1/m/sessions/usage/")) && (r.method == http.MethodGet || r.method == http.MethodHead) {
				wantRefused = true
			}
			// Setting a person's limit is placed at Engineer, while reading (GET/HEAD) and
			// removing (DELETE) stored limits stay open below Engineer when a license lapses.
			if pattern == "/v1/m/sessions/usage/limits" || strings.HasPrefix(pattern, "/v1/m/sessions/usage/limits/") {
				switch r.method {
				case http.MethodGet, http.MethodHead, http.MethodDelete:
					wantRefused = false
				case http.MethodPut, http.MethodPost:
					wantRefused = true
				}
			}
			// Registering a secret that agents use and granting it, the two PUT routes of the
			// governance module under this prefix, are placed at Engineer by their own row; the
			// list, the read and the two removals stay open below it.
			if (pattern == "/v1/m/governance/session-secrets" || strings.HasPrefix(pattern, "/v1/m/governance/session-secrets/")) && r.method == http.MethodPut {
				wantRefused = true
			}
			// Binding an agent to an identity, one POST route of the governance module, is placed at
			// Engineer by its own row; the unbind and the inventory's reads
			// stay open below it.
			if pattern == "/v1/m/governance/agents/{agentID}/identity" && r.method == http.MethodPost {
				wantRefused = true
			}
			// The lifecycle of non-human identities, every verb of its routes, and the three
			// identity posture reads (workload identity federation, external keys, residency)
			// are placed at Business by their own rows.
			if pattern == "/v1/m/governance/nhi" || strings.HasPrefix(pattern, "/v1/m/governance/nhi/") {
				wantRefused = true
			}
			// Remediating a stored non-human identity, three POST routes of that lifecycle, passes the
			// gate in every build (openRoutes); Community answers it 501.
			if r.method == http.MethodPost && (pattern == "/v1/m/governance/nhi/{ref}/rotate" ||
				pattern == "/v1/m/governance/nhi/{ref}/offboard" || pattern == "/v1/m/governance/nhi/{ref}/offboard/finalize") {
				wantRefused = false
			}
			// Closing a stored self-service request is retained. The handler checks
			// the stored operation before it will reject an ordinary posture change.
			if pattern == "/v1/m/sourcescope/posture-requests/{id}/reject" && r.method == http.MethodPost {
				wantRefused = false
			}
			// A second person completing a stored removal is retained. The handler keeps
			// the module's edition for an approval that creates or changes a binding.
			if pattern == "/v1/m/sourcescope/posture-requests/{id}/approve" && r.method == http.MethodPost {
				wantRefused = false
			}
			// Rejecting a stored catalog instance request passes the gate in every build
			// (openRoutes); approving and activating it are refused by the catalog itself.
			if pattern == "/v1/m/catalog/instances/{id}/transition" && r.method == http.MethodPost {
				wantRefused = false
			}
			// Registering a managed agent identity, the joiner of that lifecycle, is placed at
			// Business by its own row; binding an agent to a stored identity stays open (M4).
			if pattern == "/v1/m/governance/agents" && r.method == http.MethodPost {
				wantRefused = true
			}
			for _, posture := range []string{"/v1/m/identity/wif", "/v1/m/identity/external-keys", "/v1/m/identity/residency"} {
				if pattern == posture && (r.method == http.MethodGet || r.method == http.MethodHead) {
					wantRefused = true
				}
			}
			// FinOps spend analysis, the module's other routes, is placed by its own rows: every
			// verb of these prefixes, while cost ingest, admission, budgets reads and alerts stay open.
			for _, analysis := range finopsAnalysisPlacements {
				if (pattern == analysis.prefix || strings.HasPrefix(pattern, analysis.prefix+"/")) && strings.Contains(" "+analysis.methods+" ", " "+r.method+" ") {
					wantRefused = true
				}
			}
			// Session templates, work items (K2), channels (K3) and routine policies (R6):
			// creating and changing is Engineer; reading and removing what is stored stays open
			// where the build carries them (reads below).
			for _, write := range []string{"/v1/m/sessions/templates", "/v1/m/sessions/work-items", "/v1/m/sessions/leases", "/v1/m/sessions/decisions",
				"/v1/m/sessions/work-events", "/v1/m/sessions/work-stream", "/v1/m/sessions/channels", "/v1/m/sessions/inbox", "/v1/m/sessions/messages",
				"/v1/m/sessions/deliveries", "/v1/m/sessions/handoffs", "/v1/m/sessions/decision-requests",
				"/v1/m/sessions/protocol-binding-specs", "/v1/m/sessions/protocol-bindings", "/v1/m/sessions/schedules", "/v1/m/sessions/bridges", "/v1/m/sessions/network-folders", "/v1/m/governance/routine-policies"} {
				if (pattern == write || strings.HasPrefix(pattern, write+"/")) &&
					(r.method == http.MethodPost || r.method == http.MethodPut || r.method == http.MethodPatch) {
					wantRefused = true
				}
			}
			// This build does not carry session templates, work items or channels (K2, K3):
			// their reads and removals are refused as well as their acts (RefuseReadsBelow).
			for _, work := range []string{"/v1/m/sessions/templates", "/v1/m/governance/routine-policies", "/v1/m/sessions/work-items", "/v1/m/sessions/leases", "/v1/m/sessions/decisions",
				"/v1/m/sessions/work-events", "/v1/m/sessions/work-stream", "/v1/m/sessions/channels", "/v1/m/sessions/inbox",
				"/v1/m/sessions/messages", "/v1/m/sessions/deliveries", "/v1/m/sessions/handoffs", "/v1/m/sessions/decision-requests",
				"/v1/m/sessions/protocol-binding-specs", "/v1/m/sessions/protocol-bindings", "/v1/m/sessions/schedules", "/v1/m/sessions/bridges"} {
				if (pattern == work || strings.HasPrefix(pattern, work+"/")) &&
					(r.method == http.MethodGet || r.method == http.MethodHead || r.method == http.MethodDelete) {
					wantRefused = true
				}
			}
			// The skills module's two views computed from other data (the native skills a host has,
			// the skills this binary embeds) store nothing, so they close below Engineer
			// (computedReads); its packs, selection and assignments stay readable.
			if (pattern == "/v1/m/skills/detected" || pattern == "/v1/m/skills/builtins") && (r.method == http.MethodGet || r.method == http.MethodHead) {
				wantRefused = true
			}
			// Pausing or retiring a stored health check and turning a stored inline-enforcement
			// policy off pass the gate in every build (handlerPlacedWrites);
			// the handler refuses the paid branch of the same PUT with the module's own placement.
			if r.method == http.MethodPut && (pattern == "/v1/m/health/checks/{id}" || pattern == "/v1/m/security/enforcement") {
				wantRefused = false
			}
			// Pausing a stored recurring schedule or thread bridge stops execution and stays open below Engineer (Rule 2.5).
			if r.method == http.MethodPost && (pattern == "/v1/m/sessions/schedules/{id}/pause" || pattern == "/v1/m/sessions/bridges/{id}/pause") {
				wantRefused = false
			}
			err := api.EditionRouteRefusal(license.EditionCommunity, r.method, pattern)
			if (err != nil) != wantRefused {
				t.Errorf("%s %s in Community: refusal = %v, want refused = %v", r.method, pattern, err, wantRefused)
			}
			if err != nil {
				refused++
			}
		}
	}
	if walked < 200 || refused == 0 {
		t.Fatalf("walked %d routes and %d were refused: the walk is partial and this test would pass vacuously", walked, refused)
	}
}

// finopsAnalysisPlacements are the placedRoutes rows of FinOps spend analysis (core/api/edition_routes.go).
var finopsAnalysisPlacements = []struct{ prefix, methods string }{
	{"/v1/m/finops/spend", "GET HEAD"},
	{"/v1/m/finops/forecast", "GET HEAD"},
	{"/v1/m/finops/recommendations", "GET HEAD"},
	{"/v1/m/finops/analytics", "GET HEAD"},
	{"/v1/m/finops/seats", "GET HEAD POST"},
	{"/v1/m/finops/outcomes", "GET HEAD POST"},
	{"/v1/m/finops/value", "GET HEAD"},
	{"/v1/m/finops/cost-centers", "GET HEAD POST PUT DELETE"},
	{"/v1/m/finops/model-rates", "GET HEAD POST PUT DELETE"},
	{"/v1/m/finops/comparison", "GET HEAD"},
	{"/v1/m/finops/statements", "GET HEAD POST"},
}

// The MCP gateway (`mcp-gateway`, reads below): an MCP server an administrator stored
// while a higher edition was active stays listed and removable on the Community build. A server
// that names a group (a target the Community build does not author) is stored here as an upgraded
// server holds it; then the route gate is armed. Reading the roster and removing the server answer;
// creating, changing and testing one answer 403 edition_required naming Engineer; and the row is
// gone from the store after the removal.
func TestCommunityListsAndRemovesAStoredMCPServer(t *testing.T) {
	h, arm := communityGateHarness(t)
	const base = "/v1/console/mcp-gateway"
	type roster struct {
		Version     int64 `json:"version"`
		TargetKinds []struct {
			Kind    string `json:"kind"`
			Offered bool   `json:"offered"`
			Edition string `json:"edition"`
		} `json:"target_kinds"`
		Servers []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Targets []struct {
				Kind string `json:"target_kind"`
			} `json:"targets"`
		} `json:"servers"`
	}
	read := func(step string) roster {
		t.Helper()
		var out roster
		if code := h.reqInto("GET", base, h.adminToken, h.tenantA, nil, &out); code != http.StatusOK {
			t.Fatalf("%s: GET %s in Community = %d, want 200", step, base, code)
		}
		return out
	}

	// Stored while Olivares AI Business was running.
	saved := thisEdition.grantEdition
	t.Cleanup(func() { thisEdition.grantEdition = saved })
	thisEdition.grantEdition = func() string { return license.EditionBusiness }
	stored := map[string]any{"name": "Stored by Business", "command": "npx",
		"targets": []map[string]any{{"target_kind": "group", "target_id": model.NewID().String()}}}
	var created roster
	if code := h.reqInto("POST", base+"/servers", h.adminToken, h.tenantA, map[string]any{"version": read("seed").Version, "server": stored}, &created); code != http.StatusCreated || len(created.Servers) != 1 {
		t.Fatalf("store the server while Business runs = %d %+v, want 201 with one server", code, created)
	}
	id := created.Servers[0].ID
	thisEdition.grantEdition = saved

	arm()

	// Listed, with its group target.
	listed := read("before removal")
	if len(listed.Servers) != 1 || listed.Servers[0].ID != id || len(listed.Servers[0].Targets) != 1 || listed.Servers[0].Targets[0].Kind != "group" {
		t.Fatalf("the stored server is not listed in Community: %+v", listed)
	}
	// No new target is offered in Community: each kind names the edition that authors it, a group
	// and an agent group Business, a person and every other node of a run's tree Engineer.
	wantEdition := map[string]string{"user": license.EditionEngineer, "group": license.EditionBusiness,
		"workspace": license.EditionEngineer, "folder": license.EditionEngineer, "template": license.EditionEngineer,
		"session": license.EditionEngineer, "agent": license.EditionEngineer, "agent_group": license.EditionBusiness}
	if len(listed.TargetKinds) != len(wantEdition) {
		t.Errorf("target_kinds in Community = %+v; want the %d accepted kinds", listed.TargetKinds, len(wantEdition))
	}
	for _, choice := range listed.TargetKinds {
		if choice.Offered || choice.Edition != wantEdition[choice.Kind] {
			t.Errorf("target kind %s in Community: offered %v, edition %q; want not offered, naming %s", choice.Kind, choice.Offered, choice.Edition, wantEdition[choice.Kind])
		}
	}

	// Writing and using it stay refused, and the refusal names the edition.
	for _, c := range []struct{ method, path string }{
		{"POST", base + "/servers"}, {"PUT", base + "/servers/" + id},
		{"POST", base + "/servers/" + id + "/test"}, {"PUT", base + "/session-tools"},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, map[string]any{"version": listed.Version})
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != license.EditionEngineer ||
			refusal.Error.Capability != "mcp-gateway" || refusal.Error.Message != "MCP server management is part of Olivares AI Engineer." {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required naming Engineer", c.method, c.path, code, raw)
		}
	}
	if after := read("after refused writes"); len(after.Servers) != 1 || after.Version != listed.Version {
		t.Fatalf("a refused write changed the roster: %+v", after)
	}

	// Removable: 200, and the row is gone from the store.
	code, raw := h.req("DELETE", base+"/servers/"+id, h.adminToken, h.tenantA, map[string]any{"version": listed.Version})
	if code != http.StatusOK {
		t.Fatalf("DELETE %s/servers/%s in Community = %d %s; want 200", base, id, code, raw)
	}
	if gone := read("after removal"); len(gone.Servers) != 0 {
		t.Fatalf("the removed server is still stored: %+v", gone)
	}
}

// A WITHHELD MODULE IS PUBLISHED AS IT ANSWERS. Reads below its edition are
// served by the build that carries the module. This build holds only the namespace of a
// module the Community export withholds (its registry placeholder), and that namespace
// refuses every verb, reads included, with 403 edition_required naming the edition. So
// server-info's placement publishes reads_below false for it; knowledge is one of them since
// the Community export withholds it whole. Voice, whose placeholder serves the
// stored voice sessions, publishes true (TestCommunityReadsStoredVoiceSessionsAndRefusesNewVoiceWork).
func TestCommunityPublishesWhatAWithheldModuleAnswers(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	code, raw := h.req("GET", "/v1/server-info", "", "", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /v1/server-info = %d %s", code, raw)
	}
	var info struct {
		Placement struct {
			Modules []struct {
				Namespace  string `json:"namespace"`
				Edition    string `json:"edition"`
				ReadsBelow bool   `json:"reads_below"`
			} `json:"modules"`
		} `json:"placement"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatalf("server-info: %v", err)
	}
	published := map[string]bool{}
	for _, m := range info.Placement.Modules {
		published[m.Namespace] = m.ReadsBelow
	}
	specs := map[string]modulespec.Spec{}
	for _, spec := range modulespec.All() {
		specs[spec.Namespace] = spec
	}
	for _, ns := range []string{"capabilities", "eventing", "health", "inventory", "knowledge", "notify", "sandbox", "skills"} {
		t.Run(ns, func(t *testing.T) {
			spec := specs[ns]
			if !spec.ReadsBelow || spec.Title == "" {
				t.Fatalf("module spec row %s: reads_below %v, title %q; this test needs a placed row that reads below in the licensed build", ns, spec.ReadsBelow, spec.Title)
			}
			readsBelow, ok := published[ns]
			if !ok {
				t.Fatalf("server-info placement has no row for %s", ns)
			}
			served := false
			for _, method := range []string{"GET", "DELETE"} {
				code, raw := h.req(method, "/v1/m/"+ns+"/x", h.adminToken, h.tenantA, nil)
				var refusal routeRefusal
				_ = json.Unmarshal(raw, &refusal)
				refused := code == http.StatusForbidden && refusal.Error.Code == "edition_required" && refusal.Error.Edition == spec.Edition
				if !refused {
					t.Errorf("%s /v1/m/%s/x in Community = %d %s; want 403 edition_required naming %s", method, ns, code, raw, spec.Edition)
				}
				served = served || !refused
			}
			if readsBelow != served {
				t.Errorf("server-info publishes %s with reads_below %v, and its placeholder serves reads = %v", ns, readsBelow, served)
			}
		})
	}
}
