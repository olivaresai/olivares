// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package permcensus

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"

	"github.com/olivaresai/olivares/core/api"
)

// Business reports the compiled edition. It starts true and the !enterprise half
// (surface_community.go) clears it in init, so the Business build needs no tagged
// file. Read it at run time, never in a package-level initializer.
var Business = true

// editionRouteSurfaces starts as the Business table: these routes are live there.
// Community replaces them with its refusals in surface_community.go.
var editionRouteSurfaces = map[string]string{
	// Seat denominators are ingested by the enterprise collector over HTTP.
	"finops POST /seats": "api-only",
	// The Business bridge consumes grants; the console grants and revokes them.
	"governance POST /breakglass/consume": "api-only",
	// DORA live ICT provider concentration-risk view is served over API/CLI.
	"compliance GET /dora/concentration": "api-only",
	// NIS 2 live SLA countdown summary is served over API/CLI.
	"compliance GET /nis2/sla-status": "api-only",
	// GDPR Art. 30 RoPA, Art. 35 DPIA, and Art. 15/20 DSAR endpoints are served over API/CLI.
	"compliance DELETE /gdpr/dpia/{id}":     "api-only",
	"compliance DELETE /gdpr/dsar/{id}":     "api-only",
	"compliance DELETE /gdpr/ropa/{id}":     "api-only",
	"compliance GET /gdpr/dpia":             "api-only",
	"compliance GET /gdpr/dpia/{id}":        "api-only",
	"compliance GET /gdpr/dpia/{id}/export": "api-only",
	"compliance GET /gdpr/dsar":             "api-only",
	"compliance GET /gdpr/dsar/{id}":        "api-only",
	"compliance GET /gdpr/dsar/{id}/export": "api-only",
	"compliance GET /gdpr/ropa":             "api-only",
	"compliance GET /gdpr/ropa/{id}":        "api-only",
	"compliance GET /gdpr/ropa/{id}/export": "api-only",
	"compliance POST /gdpr/dpia":            "api-only",
	"compliance POST /gdpr/dsar":            "api-only",
	"compliance POST /gdpr/ropa":            "api-only",
	// EU AI Act Art. 4 literacy export, Art. 26/Annex IV bundles, and aggregate AI BOM are served over API/CLI.
	"compliance DELETE /eu-ai-act/annex-iv/{id}":     "api-only",
	"compliance GET /eu-ai-act/annex-iv":             "api-only",
	"compliance GET /eu-ai-act/annex-iv/{id}":        "api-only",
	"compliance GET /eu-ai-act/annex-iv/{id}/export": "api-only",
	"compliance GET /eu-ai-act/literacy/export":      "api-only",
	"compliance POST /eu-ai-act/annex-iv":            "api-only",
	"models GET /aibom/aggregate":                    "api-only",
	// Mission template schedule instantiation is API/CLI-only until the console view lands.
	"sessions POST /templates/{id}/instantiate-schedule": "api-only",
	// The label clearances of an identity are set over the API until their console panel lands.
	"knowledge GET /label-clearances": "api-only",
	"knowledge PUT /label-clearances": "api-only",
	// Governed skill and memory proposals are API, CLI and /session/mcp surfaces.
	"knowledge DELETE /memory/proposals/{id}":       "api-only",
	"knowledge GET /memory/proposals":               "api-only",
	"knowledge GET /memory/proposals/{id}":          "api-only",
	"knowledge POST /memory/proposals":              "api-only",
	"knowledge POST /memory/proposals/{id}/approve": "api-only",
	"knowledge POST /memory/proposals/{id}/reject":  "api-only",
	"skills DELETE /proposals/{id}":                 "api-only",
	"skills GET /proposals":                         "api-only",
	"skills GET /proposals/{id}":                    "api-only",
	"skills POST /proposals":                        "api-only",
	"skills POST /proposals/{id}/approve":           "api-only",
	"skills POST /proposals/{id}/reject":            "api-only",
	// Bidirectional thread bridges (K3 + R18/R19) are managed via CLI and API.
	"sessions DELETE /bridges/{id}":      "api-only",
	"sessions GET /bridges":              "api-only",
	"sessions GET /bridges/{id}":         "api-only",
	"sessions GET /bridges/{id}/events":  "api-only",
	"sessions PATCH /bridges/{id}":       "api-only",
	"sessions POST /bridges":             "api-only",
	"sessions POST /bridges/{id}/pause":  "api-only",
	"sessions POST /bridges/{id}/resume": "api-only",
}

// refusalHandlers are the handlers that answer every route of a module 501 where the
// module's implementation is not compiled in or not enabled: orchestration without IDS
// (base Business included), and the Community recording and deployment modules, whose
// console pages are Business source. Each is executed below, so a
// handler that stops refusing stops inventory production instead of hiding a route.
var refusalHandlers = map[string]bool{
	"github.com/olivaresai/olivares/modules/orchestration.unavailable":       true,
	"github.com/olivaresai/olivares/modules/recording.businessRequired":      true,
	"github.com/olivaresai/olivares/modules/deploy.(*Module).unavailable-fm": true,
}

// Surface describes a route's console obligation, not its authorization. Every
// route still contributes its permission and the engine's unchanged role grants.
// Unknown routes require a console surface. Only explicit edition seams and the
// retained portability/ingest contracts below are exempt from that obligation.
func routeSurface(namespace, method, pattern string, h api.ModuleHandler) string {
	surface := editionRouteSurfaces[namespace+" "+method+" "+pattern]
	// Cost ingest is a provider/API producer in both editions, not a console act.
	if namespace == "finops" && method == "POST" && pattern == "/cost" {
		surface = "api-only"
	}
	// These exact compiled handlers are edition seams: a module that keeps its published
	// routes where its implementation is absent mounts one of them on every route.
	if h != nil && refusalHandlers[runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name()] {
		surface = "edition-refusal"
	}
	if surface == "" {
		return "console"
	}
	if surface == "edition-refusal" {
		// Execute the registered seam. A renamed, newly live or broken handler must
		// stop inventory production rather than silently hide a real orphan route.
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(method, pattern, nil), api.ModuleContext{})
		if w.Code != http.StatusNotImplemented &&
			(w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"edition_required"`)) {
			panic(fmt.Sprintf("permission census: %s %s %s edition refusal returned %d, want 501 or 403 edition_required", namespace, method, pattern, w.Code))
		}
	}
	return surface
}
