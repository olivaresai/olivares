// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// appearanceRoutes are the administrator's routes of the console's look, with what each asks of
// the edition's port.
var appearanceRoutes = []struct{ path, serves, edition, capability, title string }{
	{"/v1/console/styling", "styling", license.EditionEngineer, "console-styling", "Console styling"},
	{"/v1/console/branding", "branding", license.EditionBusiness, "console-branding", "Organization console branding"},
	{"/v1/console/branding/assets/logo-light", "branding asset", license.EditionBusiness, "console-branding", "Organization console branding"},
}

const publicBrandingAsset = "/v1/branding/assets/logo-light"

// Without an edition that carries it, how the console looks is not anyone's to change: every
// verb of its routes names the edition that does, the console's facts say nothing of a look, and
// its document is untouched. A person who is not an administrator is refused as on any other
// setting of the server, and learns nothing of the edition.
func TestTheConsoleKeepsItsLookWithoutAnEdition(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	h.onboardPassword(admin, tenant, "vic@acme.test", auth.RoleViewer, "vicpass12345")
	viewer := h.login("vic@acme.test", "vicpass12345")
	refusal := func(r resp) map[string]any {
		body, _ := r.body["error"].(map[string]any)
		return body
	}
	for _, route := range appearanceRoutes {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			r := h.do(method, route.path, admin, nil, nil)
			body := refusal(r)
			message, _ := body["message"].(string)
			if r.code != http.StatusForbidden || body["code"] != "edition_required" || body["edition"] != route.edition || body["capability"] != route.capability ||
				!strings.HasPrefix(message, api.NewEditionRequired(route.edition, "", route.title).Error()) {
				t.Errorf("%s %s = %d %s, want 403 edition_required naming %s and %s", method, route.path, r.code, r.raw, route.edition, route.capability)
			}
			if r := h.do(method, route.path, "", nil, nil); r.code != http.StatusUnauthorized {
				t.Errorf("%s %s with no sign-in = %d %s, want 401", method, route.path, r.code, r.raw)
			}
			if r := h.do(method, route.path, viewer, nil, nil); r.code != http.StatusForbidden || refusal(r)["code"] == "edition_required" {
				t.Errorf("%s %s as a viewer = %d %s, want the refusal of a setting that is not theirs", method, route.path, r.code, r.raw)
			}
		}
	}
	if r := h.do(http.MethodGet, publicBrandingAsset, "", nil, nil); r.code != http.StatusForbidden || refusal(r)["code"] != "edition_required" || refusal(r)["edition"] != license.EditionBusiness {
		t.Errorf("GET %s = %d %s, want 403 edition_required naming business", publicBrandingAsset, r.code, r.raw)
	}
	if r := h.do(http.MethodGet, "/v1/server-info", "", nil, nil); r.code != http.StatusOK || r.body["console_appearance"] != nil {
		t.Errorf("server-info = %d %s, want no console_appearance", r.code, r.raw)
	}
	const document = "<html lang=\"en\"><title>Olivares AI</title></html>"
	if got := h.srv.ConsolePage(context.Background(), []byte(document)); string(got) != document {
		t.Errorf("the console's document is %q, want it untouched", got)
	}
}

// namedAppearance answers each request with the name of what the router asked of it and of who
// asked.
type namedAppearance struct{ look any }

func (a namedAppearance) Look(context.Context) any { return a.look }

func (namedAppearance) Page(_ context.Context, document []byte) []byte {
	return append([]byte("with its look: "), document...)
}

func (namedAppearance) Styling(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	served("styling", w, r, mc)
}

func (namedAppearance) Branding(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	served("branding", w, r, mc)
}

func (namedAppearance) BrandingAsset(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	served("branding asset", w, r, mc)
}

func (namedAppearance) PublicBrandingAsset(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	served("public branding asset", w, r, mc)
}

func served(what string, w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	api.WriteJSON(w, http.StatusOK, map[string]any{"served": r.Method + " " + what, "administrator": mc.Principal.Superadmin})
}

// An edition that carries the look serves its routes to the administrator alone, and the images
// and the look itself to everyone, since the sign-in page shows them.
func TestTheEditionServesTheConsolesLook(t *testing.T) {
	look := map[string]any{"accent_color": "#1d4ed8"}
	h := newHarnessOpts(t, func(o *api.Options) { o.ConsoleAppearance = namedAppearance{look} })
	admin := h.adminLogin()
	for _, route := range appearanceRoutes {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			if r := h.do(method, route.path, admin, nil, nil); r.code != http.StatusOK || r.body["served"] != method+" "+route.serves || r.body["administrator"] != true {
				t.Errorf("%s %s = %d %s, want the edition's %s", method, route.path, r.code, r.raw, route.serves)
			}
			if r := h.do(method, route.path, "", nil, nil); r.code != http.StatusUnauthorized {
				t.Errorf("%s %s with no sign-in = %d %s, want 401", method, route.path, r.code, r.raw)
			}
		}
	}
	if r := h.do(http.MethodGet, publicBrandingAsset, "", nil, nil); r.code != http.StatusOK || r.body["served"] != "GET public branding asset" {
		t.Errorf("GET %s = %d %s, want the edition's image", publicBrandingAsset, r.code, r.raw)
	}
	info := h.do(http.MethodGet, "/v1/server-info", "", nil, nil)
	if shown, _ := info.body["console_appearance"].(map[string]any); shown["accent_color"] != look["accent_color"] {
		t.Errorf("server-info says %s, want the look", info.raw)
	}
	if got := string(h.srv.ConsolePage(context.Background(), []byte("document"))); got != "with its look: document" {
		t.Errorf("the console's document is %q", got)
	}
}
