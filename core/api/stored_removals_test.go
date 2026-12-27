// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package api_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

func TestStoredRemovalsOnlyInTheBuildThatCarriesThem(t *testing.T) {
	// PublishedOpenAPI returns the whole document only in the licensed build.
	doc := map[string]any{"paths": map[string]any{"/v1/m/sessions/work-items": map[string]any{"post": map[string]any{}}}}
	paths := api.PublishedOpenAPI(doc)["paths"].(map[string]any)
	_, licensedBuild := paths["/v1/m/sessions/work-items"]
	for _, stored := range []struct{ method, path string }{
		{"GET", "/v1/m/sessions/work-items/{id}"}, {"DELETE", "/v1/m/sessions/work-items/{id}/dependencies/{dep_id}"},
		{"GET", "/v1/m/sessions/channels/{id}/grants"}, {"GET", "/v1/m/sessions/protocol-bindings/{id}"},
	} {
		if api.CommunityPublishes(stored.method, stored.path) {
			t.Errorf("Community describes %s %s", stored.method, stored.path)
		}
		if licensedBuild {
			if err := api.EditionRouteRefusal(license.EditionCommunity, stored.method, stored.path); err != nil {
				t.Errorf("stored %s %s after expiry: %v", stored.method, stored.path, err)
			}
		}
	}
	for _, pair := range []struct{ removal, write string }{
		{"/v1/m/sessions/work-items/{id}/lease/release", "/v1/m/sessions/work-items/{id}/lease/acquire"},
		{"/v1/m/sessions/work-items/{id}/lease/revoke", "/v1/m/sessions/work-items/{id}/lease/renew"},
		{"/v1/m/sessions/decisions/{id}/revoke", "/v1/m/sessions/decisions"},
		{"/v1/m/sessions/channels/{id}/grants/{grant_id}/revoke", "/v1/m/sessions/channels/{id}/grants"},
		{"/v1/m/sessions/protocol-binding-specs/{id}/disable", "/v1/m/sessions/protocol-binding-specs/{id}/activate"},
	} {
		path := pair.removal
		var writeRefusal *api.EditionRequiredError
		if err := api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, pair.write); !errors.As(err, &writeRefusal) || writeRefusal.Edition != license.EditionEngineer {
			t.Errorf("POST %s = %v, want Engineer refusal in either build", pair.write, err)
		}
		if api.CommunityPublishes("POST", path) {
			t.Errorf("Community document describes POST %s", path)
		}
		err := api.EditionRouteRefusal(license.EditionCommunity, http.MethodPost, path)
		if licensedBuild {
			if err != nil {
				t.Errorf("stored removal with a lapsed license: %s: %v", path, err)
			}
		} else {
			var refused *api.EditionRequiredError
			if !errors.As(err, &refused) || refused.Edition != license.EditionEngineer {
				t.Errorf("Community %s = %v, want Engineer refusal", path, err)
			}
		}
		if api.EditionRouteRefusal(license.EditionCommunity, "POST", path+"/new") == nil {
			t.Errorf("exception includes a descendant of %s", path)
		}
	}
}

// A rotation of a stored identity done by hand is recorded on the route that also sets its
// rotation policy. The build that stores identities leaves that choice to the handler; the
// Community build stores none and refuses the route.
func TestRotationPolicyRouteReachesTheHandlerOnlyWhereIdentitiesAreStored(t *testing.T) {
	const nhi = "/v1/m/governance/nhi/{ref}"
	doc := map[string]any{"paths": map[string]any{nhi + "/policy": map[string]any{"put": map[string]any{}}}}
	_, licensedBuild := api.PublishedOpenAPI(doc)["paths"].(map[string]any)[nhi+"/policy"]
	refusedAtBusiness := func(method, path string) bool {
		var refusal *api.EditionRequiredError
		return errors.As(api.EditionRouteRefusal(license.EditionCommunity, method, path), &refusal) && refusal.Edition == license.EditionBusiness
	}
	if got := refusedAtBusiness(http.MethodPut, nhi+"/policy"); got == licensedBuild {
		t.Errorf("licensed build %v: PUT policy refused by the placement = %v", licensedBuild, got)
	}
	for _, business := range []struct{ method, path string }{
		{http.MethodPut, nhi + "/ownership"}, {http.MethodGet, nhi + "/policy"}, {http.MethodPost, "/v1/m/governance/nhi/sweep"},
	} {
		if !refusedAtBusiness(business.method, business.path) {
			t.Errorf("%s %s is not refused below Business", business.method, business.path)
		}
	}
	if api.CommunityPublishes(http.MethodPut, nhi+"/policy") {
		t.Error("Community describes PUT policy")
	}
}
