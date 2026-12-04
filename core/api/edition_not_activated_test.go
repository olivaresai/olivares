// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// A valid license that this server has not activated is not "no license": the edition route
// gate's refusal answers its own code, names the edition, and carries the one command that
// activates the license, never edition_required's "add a license".
func TestEditionRouteNotActivatedAnswersItsOwnCode(t *testing.T) {
	placed := api.EditionRouteRefusal(license.EditionCommunity, http.MethodPut, "/v1/console/sso")
	if placed == nil {
		t.Fatal("premise: PUT /v1/console/sso is placed above Community")
	}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(string, string) error { return fmt.Errorf("%w: %w", license.ErrNotActivated, placed) }
	})
	r := h.do(http.MethodGet, "/v1/console/license", h.adminLogin(), nil, nil)
	e, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || e["code"] != "license_not_activated" {
		t.Fatalf("refusal = %d %s; want 403 license_not_activated", r.code, r.raw)
	}
	if e["edition"] != license.EditionBusiness || e["capability"] != "sso" || e["action"] != license.ActivationCommand {
		t.Fatalf("refusal fields = %v; want edition business, capability sso and the activation command", e)
	}
	msg, _ := e["message"].(string)
	if !strings.HasPrefix(msg, "Single sign-on is part of Olivares AI Business. ") || !strings.Contains(msg, "not activated on this server") ||
		!strings.Contains(msg, license.ActivationCommand) {
		t.Fatalf("message = %q; want the edition line, then the activation line with its command", msg)
	}
}

// An activated license whose instance lease ended unrenewed is not "no license" either: the route
// gate answers license_not_renewed with the renewal sentence alone, never the edition line
// ("... is part of Olivares AI Business.") or "add a license". The edition and capability
// fields still name what was refused.
func TestEditionRouteNotRenewedAnswersItsOwnCode(t *testing.T) {
	placed := api.EditionRouteRefusal(license.EditionCommunity, http.MethodPut, "/v1/console/sso")
	if placed == nil {
		t.Fatal("premise: PUT /v1/console/sso is placed above Community")
	}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(string, string) error { return fmt.Errorf("%w: %w", license.ErrNotRenewed, placed) }
	})
	r := h.do(http.MethodGet, "/v1/console/license", h.adminLogin(), nil, nil)
	e, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || e["code"] != "license_not_renewed" {
		t.Fatalf("refusal = %d %s; want 403 license_not_renewed", r.code, r.raw)
	}
	if e["edition"] != license.EditionBusiness || e["capability"] != "sso" {
		t.Fatalf("refusal fields = %v; want edition business and capability sso", e)
	}
	msg, _ := e["message"].(string)
	if msg != license.NotRenewedSentence {
		t.Fatalf("message = %q; want %q alone", msg, license.NotRenewedSentence)
	}
}

// An activated license whose lease renewal the license service refused is not "not renewed": the
// server is connected, so the route gate answers license_renewal_refused with its own sentence
// alone, which does not tell the operator to connect the server. The edition and capability
// fields still name what was refused.
func TestEditionRouteRenewalRefusedAnswersItsOwnCode(t *testing.T) {
	placed := api.EditionRouteRefusal(license.EditionCommunity, http.MethodPut, "/v1/console/sso")
	if placed == nil {
		t.Fatal("premise: PUT /v1/console/sso is placed above Community")
	}
	h := newHarnessOpts(t, func(o *api.Options) {
		o.EditionRouteGate = func(string, string) error { return fmt.Errorf("%w: %w", license.ErrRenewalRefused, placed) }
	})
	r := h.do(http.MethodGet, "/v1/console/license", h.adminLogin(), nil, nil)
	e, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusForbidden || e["code"] != "license_renewal_refused" {
		t.Fatalf("refusal = %d %s; want 403 license_renewal_refused", r.code, r.raw)
	}
	if e["edition"] != license.EditionBusiness || e["capability"] != "sso" {
		t.Fatalf("refusal fields = %v; want edition business and capability sso", e)
	}
	msg, _ := e["message"].(string)
	if msg != license.RenewalRefusedSentence || strings.Contains(msg, "connect this server") {
		t.Fatalf("message = %q; want %q alone, without telling the operator to connect the server", msg, license.RenewalRefusedSentence)
	}
}

func TestRegisteredRoutePlacementIncludesPublicCredentialRoutes(t *testing.T) {
	const systemWrite = "/v1/m/system-scope-test/status"
	var matches []string
	h := newHarnessOpts(t, func(o *api.Options) {
		o.RegisteredRouteGate = func(method, route string) error {
			matches = append(matches, method+" "+route)
			if route == "/v1/auth/federation/callback" {
				return api.NewEditionRequired(license.EditionBusiness, "sso", "Federated sign-in")
			}
			if route == "/v1/auth/token" || route == "/v1/agents" || route == systemWrite || route == "/healthz" {
				return api.ErrUnclassifiedRoute
			}
			return nil
		}
	}, documentedSystemModule{})
	admin := h.adminLogin()
	for _, tc := range []struct{ path, code string }{
		{"/v1/auth/federation/callback", "edition_required"},
		{"/v1/auth/token", "unclassified_route"},
	} {
		matches = nil
		res := h.do(http.MethodPost, tc.path, "", nil, nil)
		errBody, _ := res.body["error"].(map[string]any)
		if res.code != http.StatusForbidden || errBody["code"] != tc.code || len(matches) != 1 || matches[0] != "POST "+tc.path {
			t.Fatalf("POST %s = %d %s, gate matches %v", tc.path, res.code, res.raw, matches)
		}
	}

	// The same guard refusal on a protected collection leaves its anonymous
	// authentication challenge intact.
	if res := h.do(http.MethodPost, "/v1/agents", "", nil, nil); res.code != http.StatusUnauthorized {
		t.Fatalf("protected collection without a credential: %d %s", res.code, res.raw)
	}
	if res := h.do(http.MethodPost, systemWrite, "", nil, nil); res.code != http.StatusUnauthorized {
		t.Fatalf("system write without a credential: %d", res.code)
	}
	res := h.do(http.MethodPost, systemWrite, admin, nil, nil)
	detail, _ := res.body["error"].(map[string]any)
	if res.code != http.StatusForbidden || detail["code"] != "unclassified_route" {
		t.Fatalf("unclassified system write: %d %v", res.code, detail["code"])
	}

	// Reads meet the same gate. A public read answers the refusal to anyone; a
	// protected read keeps its 401 for an anonymous caller and refuses a signed-in one.
	matches = nil
	res = h.do(http.MethodGet, "/healthz", "", nil, nil)
	detail, _ = res.body["error"].(map[string]any)
	if res.code != http.StatusForbidden || detail["code"] != "unclassified_route" || len(matches) != 1 || matches[0] != "GET /healthz" {
		t.Fatalf("unclassified public read: %d %s, gate matches %v", res.code, res.raw, matches)
	}
	if res := h.do(http.MethodGet, "/v1/agents", "", nil, nil); res.code != http.StatusUnauthorized {
		t.Fatalf("protected read without a credential: %d %s", res.code, res.raw)
	}
	res = h.do(http.MethodGet, "/v1/agents", admin, nil, nil)
	detail, _ = res.body["error"].(map[string]any)
	if res.code != http.StatusForbidden || detail["code"] != "unclassified_route" {
		t.Fatalf("unclassified protected read: %d %s", res.code, res.raw)
	}
	if res := h.do(http.MethodGet, "/v1/server-info", "", nil, nil); res.code != http.StatusOK {
		t.Fatalf("a placed public read: %d %s", res.code, res.raw)
	}
}
