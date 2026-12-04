// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// Governed connections (a database, an SSH host or a service a session reaches through
// the engine, granted down the organization tree) are a Business capability. Community
// keeps the published routes and answers 501 business_required for each of them.
func TestCommunityConnectionsRequireBusiness(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	body := map[string]any{"kind": "database", "target": "db.internal:5432", "credential_ref": "store:connection/prod-db"}
	const workspace = "00000000-0000-4000-8000-000000000001"
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/m/sessions/connections"},
		{"PUT", "/v1/m/sessions/connections/prod-db"},
		{"DELETE", "/v1/m/sessions/connections/prod-db"},
		{"POST", "/v1/m/sessions/connections/prod-db/test"},
		{"PUT", "/v1/m/sessions/connections/prod-db/grants/" + workspace},
		{"DELETE", "/v1/m/sessions/connections/prod-db/grants/" + workspace},
	} {
		r := h.doJSON(c.method, c.path, admin, body, tenantHdr(tenant))
		if r.code != http.StatusForbidden {
			t.Fatalf("%s %s = %d %s, want 403", c.method, c.path, r.code, r.raw)
		}
		errBody, _ := r.body["error"].(map[string]any)
		if errBody["code"] != "edition_required" || errBody["edition"] != "business" {
			t.Fatalf("%s %s error = %s, want code edition_required naming business", c.method, c.path, r.raw)
		}
	}
}

// Below Business the sentence of every connection route names the product a person can
// buy, «Olivares AI Business», and never a name the product does not have. Every connection
// route answers the unified edition refusal (403 edition_required, with the edition and the
// capability). A person without the administration permission is refused by the permission
// on all eight, before any of them says which edition holds connections.
func TestConnectionRoutesBelowBusinessNameTheProduct(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	viewer := h.viewerToken(admin, tenant, "viewer@acme.io")
	const (
		workspace = "00000000-0000-4000-8000-000000000001"
		person    = "00000000-0000-4000-8000-000000000002"
		group     = "00000000-0000-4000-8000-000000000003"
	)
	type route struct {
		method, path string
		status       int
		code         string
		message      string
	}
	published := func(method, path string) route {
		return route{method, path, http.StatusForbidden, "edition_required", "Connections are part of Olivares AI Business."}
	}
	holder := func(method, path string) route {
		return route{method, path, http.StatusForbidden, "edition_required", "Granting a connection to a person or a group is part of Olivares AI Business."}
	}
	routes := []route{
		published("GET", "/v1/m/sessions/connections"),
		published("PUT", "/v1/m/sessions/connections/prod-db"),
		published("DELETE", "/v1/m/sessions/connections/prod-db"),
		published("POST", "/v1/m/sessions/connections/prod-db/test"),
		published("PUT", "/v1/m/sessions/connections/prod-db/grants/"+workspace),
		published("DELETE", "/v1/m/sessions/connections/prod-db/grants/"+workspace),
		holder("PUT", "/v1/m/sessions/connections/prod-db/subjects/user/"+person),
		holder("DELETE", "/v1/m/sessions/connections/prod-db/subjects/user/"+person),
		holder("PUT", "/v1/m/sessions/connections/prod-db/subjects/group/"+group),
		holder("DELETE", "/v1/m/sessions/connections/prod-db/subjects/group/"+group),
	}
	for _, c := range routes {
		t.Run(c.method+" "+strings.TrimPrefix(c.path, "/v1/m/sessions"), func(t *testing.T) {
			r := h.doJSON(c.method, c.path, admin, nil, tenantHdr(tenant))
			errBody, _ := r.body["error"].(map[string]any)
			if r.code != c.status || errBody["code"] != c.code {
				t.Fatalf("administrator = %d %s, want %d %s", r.code, r.raw, c.status, c.code)
			}
			if errBody["message"] != c.message {
				t.Errorf("message = %q, want %q", errBody["message"], c.message)
			}
			if c.code == "edition_required" && (errBody["edition"] != "business" || errBody["capability"] != "connections") {
				t.Errorf("edition refusal = %s, want edition business and capability connections", r.raw)
			}
			// The permission the route publishes is asked first: a person without it reads
			// the permission's refusal and nothing about connections.
			v := h.doJSON(c.method, c.path, viewer, nil, tenantHdr(tenant))
			vErr, _ := v.body["error"].(map[string]any)
			if v.code != http.StatusForbidden || vErr["code"] != "forbidden" {
				t.Errorf("a person without the permission = %d %s, want 403 forbidden", v.code, v.raw)
			}
		})
	}
}

// A session in Community is offered no connection tool and no call is taken for the
// brokered surface, so the session tool endpoint answers exactly as before.
func TestCommunityOffersNoConnectionTools(t *testing.T) {
	m := New()
	tenant := model.TenantID("acme")
	tools, err := m.ConnectionTools(context.Background(), auth.Principal{}, tenant)
	if err != nil || len(tools) != 0 {
		t.Fatalf("ConnectionTools = %v, %v; want none", tools, err)
	}
	for _, name := range []string{"connections_list", "connection_query", "connection_exec", "connection_request", "connection_check"} {
		out, handled, err := m.CallConnection(context.Background(), auth.Principal{}, tenant, name, nil)
		if handled || err != nil || out.Text != "" {
			t.Fatalf("CallConnection(%s) = %+v, handled=%v, err=%v; want not handled", name, out, handled, err)
		}
	}
}
