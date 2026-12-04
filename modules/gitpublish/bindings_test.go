// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// listingCustody is the harness custody that also lists its approved bindings.
type listingCustody struct {
	*fakeCustody
	asked []model.ID
	err   error
}

func (c *listingCustody) ListBindings(_ context.Context, tn model.TenantID, ws model.ID) ([]ApprovedBinding, error) {
	c.asked = append(c.asked, ws)
	if c.err != nil {
		return nil, c.err
	}
	if !c.inScope(tn, ws) {
		return nil, nil
	}
	return []ApprovedBinding{{ID: "cb1", Name: "forge", Host: "forgejo", Owner: "acme", Repositories: []ApprovedRepository{{ID: "cb1:acme/widgets", Repository: "acme/widgets"}}}}, nil
}

func getBindings(m *Module, c Caller, query string) *httptest.ResponseRecorder {
	var h api.ModuleHandler
	var routes []mounted
	m.APIRoutes(sealedRecorder{routes: &routes})
	for _, r := range routes {
		if r.method == http.MethodGet && r.pattern == "/bindings" {
			h = r.h
		}
	}
	rec := httptest.NewRecorder()
	if h == nil {
		rec.Code = http.StatusNotFound
		return rec
	}
	h(rec, httptest.NewRequest(http.MethodGet, "/x"+query, nil), api.ModuleContext{Principal: c.Principal, Tenant: c.Tenant})
	return rec
}

// The administrator who makes a workspace's targets reads the bindings approved
// for it, ids included, instead of typing them; the read is the target
// administration permission's, and a workspace outside it reads nothing.
func TestBindingsListTheApprovedIDsForATargetAdministrator(t *testing.T) {
	h := newHarness(t)
	lc := &listingCustody{fakeCustody: h.custody}
	h.m.opts.Custody = lc

	rec := getBindings(h.m, h.admin(), "?workspace_id="+h.ws.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Items []struct {
			ID, Name, Host, Owner string
			Repositories          []struct{ ID, Repository string }
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].ID != "cb1" || got.Items[0].Host != "forgejo" || got.Items[0].Name != "forge" ||
		len(got.Items[0].Repositories) != 1 || got.Items[0].Repositories[0].ID != "cb1:acme/widgets" {
		t.Fatalf("bindings = %s", rec.Body.String())
	}

	// Another workspace answers an empty list, never another workspace's rows.
	rec = getBindings(h.m, h.admin(), "?workspace_id="+model.NewID().String())
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"items":[]}` {
		t.Fatalf("other workspace = %d %q", rec.Code, rec.Body.String())
	}

	// A caller without target administration in the workspace reads nothing: the
	// route family conceals a denied workspace as not found.
	denied := model.NewID()
	h.authz.deny[denied] = auth.ErrRouteDenied
	before := len(lc.asked)
	if rec := getBindings(h.m, h.admin(), "?workspace_id="+denied.String()); rec.Code != http.StatusNotFound {
		t.Fatalf("denied = %d %s", rec.Code, rec.Body.String())
	}
	if len(lc.asked) != before {
		t.Fatal("a refused caller reached the roster")
	}

	if rec := getBindings(h.m, h.admin(), ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("no workspace = %d %s", rec.Code, rec.Body.String())
	}
	lc.err = errors.New("roster down")
	if rec := getBindings(h.m, h.admin(), "?workspace_id="+h.ws.String()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("roster failure = %d %s", rec.Code, rec.Body.String())
	}
}

// A custody that cannot list answers unavailable, never an empty list that reads
// as «nothing is approved».
func TestBindingsWithoutAListingCustodyIsUnavailable(t *testing.T) {
	h := newHarness(t)
	if rec := getBindings(h.m, h.admin(), "?workspace_id="+h.ws.String()); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
}
