// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/modulespec"
)

// NO CONSOLE SOURCE THE COMMUNITY EXPORT SHIPS CALLS A ROUTE PLACED ABOVE COMMUNITY.
//
// The owner, 2026-11-13: nothing an internal design note (not shipped) places in Engineer or Business reaches the
// Community export. The Community gate refuses such a route (403 edition_required), or lets it
// through to a Community build that holds nothing behind it and answers only its refusal stub
// (the gate's communityUndescribed rows: 501, or 403 edition_required). Either way a shipped
// caller runs nothing paid, but it still carries the paid control and its client code. A paid caller lives in a folder the export withholds, reached through the edition
// seam (web/src/features/edition-slots.ts, edition-views.tsx); the shared screen keeps at most
// an edition note, which makes no call and so never appears here.
//
// Every input is derived, never retyped: the calls are the console census's own parse
// (parseConsoleClientCalls), the shipped sources are the exporter's own selection
// (consoleExportWithheld, which reads ci/edition-paths.tsv and ci/edition-export-debt.txt),
// and the placement is the route gate's (api.EditionRouteRefusal over placedRoutes,
// openRoutes and the titled rows of modules.json), its communityUndescribed rows
// (api.CommunityUndescribedRow, named by their prefix), plus the modules.json rows the gate
// leaves to their module (no title), at their edition and with their reads_below.
//
// consolePaidCallerDebt names, per shipped source, each placed capability it still calls and
// what removes it. It may only shrink: a call it does not name fails, and so does a name no
// call needs any more. #798 is done when it is empty.
var consolePaidCallerDebt = map[string]map[string]string{}

func TestShippedConsoleCallsNoRoutePlacedAboveCommunity(t *testing.T) {
	if carriesWithheldModules() {
		t.Skip("the licensed build ships every console folder; what the Community export ships is asked " +
			"in the development tree and in the exported tree")
	}
	assertConsolePlacementReadsTheGate(t)

	root := filepath.Join("..", "..", "web", "src")
	calls, _, rawFetches := parseConsoleClientCalls(t, root)
	if len(calls) == 0 {
		t.Fatal("parsed ZERO client calls: this census would pass vacuously")
	}
	// The exported tree holds no manifest and only what it ships: there every source counts.
	var withheld map[string]bool
	if !exportedTree() {
		withheld = consoleExportWithheld(t, consoleSources(t, root))
	}
	// A raw transport (fetch, an event stream, a download) carries no verb the parser reads;
	// each of them in the console reads, so it is placed as a GET.
	for _, f := range rawFetches {
		f.method = http.MethodGet
		calls = append(calls, f)
	}

	observed := map[string]map[string]bool{}
	var paidWithheld int
	var lines []string
	for _, c := range calls {
		file := filepath.ToSlash(c.file)
		edition, capability, placed := consoleRoutePlacement(c.method, c.path)
		if !placed {
			continue
		}
		if withheld[file] {
			paidWithheld++
			continue
		}
		if observed[file] == nil {
			observed[file] = map[string]bool{}
		}
		observed[file][capability] = true
		lines = append(lines, file+":"+strconv.Itoa(c.line)+"\t"+c.method+" "+c.path+"\t"+edition+"\t"+capability)
	}
	sort.Strings(lines)
	for _, line := range lines {
		t.Logf("shipped paid call: %s", line)
	}
	t.Logf("%d call(s) of a shipped console source reach a route placed above Community; "+
		"%d such call(s) sit in sources the export withholds", len(lines), paidWithheld)
	if withheld != nil && paidWithheld == 0 {
		t.Error("no withheld console source calls a placed route: the export's selection or the placement no longer reaches them")
	}

	for file, capabilities := range observed {
		for capability := range capabilities {
			if _, ok := consolePaidCallerDebt[file][capability]; !ok {
				t.Errorf("%s ships a call of %s, a capability placed above Community. Move the caller into a folder "+
					"the export withholds and reach it through the edition seam, or keep only an edition note "+
					"that makes no call", file, capability)
			}
		}
	}
	for file, capabilities := range consolePaidCallerDebt {
		for capability, reason := range capabilities {
			if !observed[file][capability] {
				t.Errorf("consolePaidCallerDebt names %s calling %s, and no shipped call does: remove the entry "+
					"(reason on file: %q)", file, capability, reason)
			}
		}
	}
}

// TestShippedConsoleCallsNoGuardianRoute: guardian loops ride the R27 add-on (EDITIONS R27,
// Business), so a Community build serves none of them (it answers each with the refusal), and no console source it ships
// calls one. The guardian screen is the licensed console's (the enterprise console overlay).
// The census reads the same parse and the same export selection as the paid-caller census;
// the guardian routes have no placement row (their add-on carries them), so they are named here.
func TestShippedConsoleCallsNoGuardianRoute(t *testing.T) {
	if carriesWithheldModules() {
		t.Skip("the licensed build ships the guardian screen with the R27 add-on")
	}
	root := filepath.Join("..", "..", "web", "src")
	calls, _, rawFetches := parseConsoleClientCalls(t, root)
	if len(calls) == 0 {
		t.Fatal("parsed ZERO client calls: this census would pass vacuously")
	}
	var withheld map[string]bool
	if !exportedTree() {
		withheld = consoleExportWithheld(t, consoleSources(t, root))
	}
	for _, c := range append(calls, rawFetches...) {
		file := filepath.ToSlash(c.file)
		if withheld[file] {
			continue
		}
		if strings.HasPrefix(c.path, "/v1/m/governance/guardian") {
			t.Errorf("%s:%d calls %s %s, a guardian route the Community build does not serve; the screen belongs to the R27 add-on's console",
				file, c.line, c.method, c.path)
		}
	}
}

// notInCommunity is the edition this census names for a communityUndescribed route: the row
// says only that the Community build holds nothing behind it, so its prefix is the capability.
const notInCommunity = "not-in-community"

// consoleRoutePlacement places one console call, written as the census writes it (every
// parameter {}): the edition and capability key of a route placed above Community, as the
// route gate answers it, of a route the Community build answers only with its refusal stub
// (communityUndescribed), or of a modules.json row the gate leaves to its module.
func consoleRoutePlacement(method, shape string) (edition, capability string, placed bool) {
	// The gate compares prefixes as the router registers them. An open or a placed route may
	// name a parameter ({agentID}); the console's shape writes it {}, so the shape takes the
	// router's spelling back where such a row covers it.
	pattern := shape
	prefixes := api.EditionOpenRoutePrefixes()
	for _, r := range api.EditionPlacedRoutes() {
		if strings.Contains(r.Prefix, "{") {
			prefixes = append(prefixes, r.Prefix)
		}
	}
	for _, prefix := range prefixes {
		if p := normalisePath(prefix); shape == p || strings.HasPrefix(shape, p+"/") {
			pattern = prefix + shape[len(p):]
		}
	}
	var refusal *api.EditionRequiredError
	if errors.As(api.EditionRouteRefusal(license.EditionCommunity, method, pattern), &refusal) {
		return refusal.Edition, refusal.Capability, true
	}
	if prefix, undescribed := api.CommunityUndescribedRow(method, pattern); undescribed {
		return notInCommunity, prefix, true
	}
	rest, ok := strings.CutPrefix(shape, "/v1/m/")
	if !ok {
		return "", "", false
	}
	namespace, _, _ := strings.Cut(rest, "/")
	for _, spec := range modulespec.All() {
		if spec.Namespace != namespace || spec.Title != "" || spec.Edition == license.EditionCommunity {
			continue
		}
		if spec.ReadsBelow && (method == http.MethodGet || method == http.MethodHead || method == http.MethodDelete) {
			return "", "", false
		}
		return spec.Edition, spec.Namespace, true
	}
	return "", "", false
}

// assertConsolePlacementReadsTheGate holds consoleRoutePlacement to the gate on known rows,
// so a change of the gate's tables or of the shape reading cannot empty this census.
func assertConsolePlacementReadsTheGate(t *testing.T) {
	t.Helper()
	for _, c := range []struct {
		method, shape, edition, capability string
	}{
		{"PUT", "/v1/console/sso/tenants/{}/idps/{}", "business", "sso"},
		// The Community build does not carry single sign-on: its reads are placed too.
		{"GET", "/v1/console/sso", "business", "sso"},
		{"POST", "/v1/m/sessions/provider-accounts", "engineer", "shared_providers"},
		{"POST", "/v1/m/sessions/provider-accounts/mine", "", ""},
		{"GET", "/v1/m/governance/nhi/{}", "business", "nhi-lifecycle"},
		// Open in every build, but the Community build holds no stored identity and answers 501.
		{"POST", "/v1/m/governance/nhi/{}/rotate", notInCommunity, "/v1/m/governance/nhi/{ref}/rotate"},
		{"POST", "/v1/m/governance/nhi/{}/offboard/finalize", notInCommunity, "/v1/m/governance/nhi/{ref}/offboard"},
		// Let through by the gate; the Community build answers break-glass 501 business_required.
		{"GET", "/v1/m/governance/breakglass", notInCommunity, "/v1/m/governance/breakglass"},
		{"POST", "/v1/m/governance/breakglass/{}/revoke", notInCommunity, "/v1/m/governance/breakglass"},
		// Outside /v1/m and outside the gate's tables: the inbound SCIM server (I7, Business),
		// which the Community build answers 501 naming Business.
		{"GET", "/v1/scim/v2/Users", notInCommunity, "/v1/scim/v2"},
		{"GET", "/v1/scim/v2/ServiceProviderConfig", notInCommunity, "/v1/scim/v2"},
		{"POST", "/v1/m/knowledge/kbs", "engineer", "knowledge"},
		{"GET", "/v1/m/knowledge/kbs", "", ""},
		{"GET", "/v1/m/observability/attestation", "", ""},
		{"GET", "/v1/m/sessions", "", ""},
		// A placed route that names a parameter (main's identity binding).
		{"POST", "/v1/m/governance/agents/{}/identity", "engineer", "identity-binding"},
		// Outside /v1/m and in no gate row; the Community build answers the inbound SCIM
		// server and the CAEP receiver 501 business_required.
		{"GET", "/v1/scim/v2/Users", notInCommunity, "/v1/scim/v2"},
		{"GET", "/v1/scim/v2/ServiceProviderConfig", notInCommunity, "/v1/scim/v2"},
		{"PATCH", "/v1/scim/v2/Groups/{}", notInCommunity, "/v1/scim/v2"},
		{"POST", "/v1/ssf/events", notInCommunity, "/v1/ssf/events"},
		// The SSO status read is every edition's.
		{"GET", "/v1/m/identity/sso", "", ""},
	} {
		edition, capability, placed := consoleRoutePlacement(c.method, c.shape)
		if edition != c.edition || capability != c.capability || placed != (c.edition != "") {
			t.Errorf("%s %s placed at %q %q (%v); the gate places it at %q %q", c.method, c.shape,
				edition, capability, placed, c.edition, c.capability)
		}
	}
}
