// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// TestTheEditionRouteGateAnswersEveryAuthenticatedCaller: a Business build's license gate
// for its write routes (editionPorts routeGate) sits inside the engine router, after
// authentication, and decides by the route the router matched:
//   - a path the router resolves to the same route by a dot segment meets it;
//   - a call made in-process through the router (the approval bridge proposing as its
//     service credential) meets the gate as a request from outside does;
//   - an anonymous request is not asked about: the route's own 401 answers it.
//
// Community fills no gate; the test installs one that refuses the approval write routes.
func TestTheEditionRouteGateAnswersEveryAuthenticatedCaller(t *testing.T) {
	const create, decide = "POST /v1/m/governance/approvals", "POST /v1/m/governance/approvals/{id}/decisions"
	saved := thisEdition.routeGate
	t.Cleanup(func() { thisEdition.routeGate = saved })
	var asked []string
	thisEdition.routeGate = func(method, pattern string) error {
		asked = append(asked, method+" "+pattern)
		if route := method + " " + pattern; route == create || route == decide {
			return license.AddonRequired("governance", "approvals")
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	dir := t.TempDir()
	eng, err := boot(ctx, bootConfig{
		Engine: "sqlite", DSN: filepath.Join(dir, "gate.db"), DataDir: dir,
		Version: "gate-test", Logger: discardLog(), NoIngest: true, ServeMode: true,
	})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	if _, err := eng.authr.BootstrapSuperadmin(ctx, "gate@example.invalid", "gate-fixture-1234"); err != nil {
		t.Fatal(err)
	}
	token, _, err := eng.authr.Login(ctx, "gate@example.invalid", "gate-fixture-1234", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, h: eng.api.Handler(), adminToken: token,
		tenantA: createOrganizationFixture(t, eng.store, "Gate", "gate").TenantID.String()}
	refused := func(what string, code int, raw []byte) {
		t.Helper()
		if code != http.StatusForbidden || !strings.Contains(string(raw), "addon_requires_license") {
			t.Fatalf("%s = %d %s; want the gate's 403 addon_requires_license", what, code, raw)
		}
	}

	approval := map[string]any{"action": "deploy.apply", "subject_kind": "deployment", "subject_ref": "svc/x"}
	if code, raw := h.req("POST", "/v1/m/governance/approvals", "", h.tenantA, approval); code != http.StatusUnauthorized || len(asked) != 0 {
		t.Fatalf("anonymous create = %d %s, gate asked %v; want the route's 401 before the gate", code, raw, asked)
	}
	code, raw := h.req("POST", "/v1/m/governance/approvals", h.adminToken, h.tenantA, approval)
	refused("create", code, raw)
	code, raw = h.req("POST", "/v1/m/governance/approvals/../decisions", h.adminToken, h.tenantA, map[string]any{"decision": "approve"})
	refused("decide through a dot segment", code, raw)

	bridge := newApprovalBridge(approvalBridgeConfig{
		Tenants: []approvalBridgeTenant{{Tenant: h.tenantA, Token: h.mintBoundToken(t, auth.RoleEditor)}},
	}, discardLog())
	if bridge == nil {
		t.Fatal("bridge should build")
	}
	bridge.UseHandler(h.h)
	asked = nil
	if _, _, _, err := bridge.Request(ctx, model.TenantID(h.tenantA), "deploy.apply", "deployment", "svc/x", "p", "", "user:svc"); err == nil {
		t.Fatal("the bridge opened an approval through a route the gate refuses")
	}
	if !slices.Contains(asked, create) {
		t.Fatalf("gate asked %v; want the bridge's in-process create", asked)
	}
}
