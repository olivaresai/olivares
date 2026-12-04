// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

// tenantreaders_test.go is the per-site half: one test per reader of a
// configured or decision-carried tenant, demonstrating that each one REFUSES a present
// but invalid tenant. The inference proxy (the sixth reader, and the one that used to
// widen) has its own file, inferenceproxytenant_test.go, and the voice call receiver,
// which only the licensed build carries, voice_tenantreaders_enterprise_test.go.
//
// The system-tenant leg is asserted at every site because model.ParseTenantID returns
// it with a NIL error (core/model/ids.go:56-58) and it is non-zero by design, so it
// slips through any check built only from `err` and `IsZero`. Two of the six sites were
// built exactly that way.

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/mcpgateway"
	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions"
)

// ---- site 1: codexhookpepserver.go — the Codex hook PEP mount ----

// TestCodexPEPRefusesTheSystemTenant pins the reserved-tenant leg of site 1. The mount
// already refused it; this test exists so a future rewrite of that predicate through the
// shared helper cannot quietly drop the leg.
func TestCodexPEPRefusesTheSystemTenant(t *testing.T) {
	// CONTROL: a business tenant with the same inputs mounts. Asserting only "no error"
	// would leave the control green on a (nil, nil) return, which is NOT a mount — an
	// external contrast caught exactly that gap in the first version of this test.
	writeCodexPEPConfig(t, `{"tenant":"`+model.NewTenantID().String()+`"}`)
	srv, err := buildCodexHookPEPServer(&engine{}, sessions.New(), discardLog())
	if err != nil {
		t.Fatalf("control: a valid business tenant must mount; got %v", err)
	}
	if srv == nil {
		t.Fatal("control: a valid business tenant must produce a SERVER; a nil server is not a mount")
	}

	writeCodexPEPConfig(t, `{"tenant":"`+model.SystemTenantID.String()+`"}`)
	if _, err := buildCodexHookPEPServer(&engine{}, sessions.New(), discardLog()); err == nil {
		t.Error("the reserved system tenant must not back a governed Codex PEP surface")
	}
}

// ---- site 2: mcpgateway.go:217 — the MCP resource server's single tenant ----

// namesTheOffendingValue is how these tests tell a TENANT-VALIDITY refusal apart from
// every other mount-time refusal. Matching the word "tenant" is NOT enough: the
// kill-switch refusal ("a kill-switch mount with no tenant") contains it too, and an
// earlier draft of this file went green on exactly that. The configured value itself
// appears only in the message the shared helper builds.
func namesTheOffendingValue(err error, value string) bool {
	return err != nil && strings.Contains(err.Error(), value)
}

// TestMCPGatewayRefusesTheConfiguredSystemTenant is the second D2 closer, at a site the
// Brief listed but did not accuse: mcpgateway.go:217 checked ONLY the parse error,
// so the reserved system tenant was accepted as the resource server's enforcement
// anchor — the tenant the kill switch and the approval gate key on.
func TestMCPGatewayRefusesTheConfiguredSystemTenant(t *testing.T) {
	eng := &engine{killSwitch: noStopGuard{}}
	base := func() *mcpgateway.MCPConfig {
		return &mcpgateway.MCPConfig{
			Resource:             "https://mcp.example.com/mcp",
			AuthorizationServers: []string{"https://as.example.com"},
			UpstreamURL:          "https://upstream.example.com/mcp",
			Tools:                []mcpc.ToolPolicy{{Name: "search", RequiredScope: "tools:read"}},
		}
	}

	// Premise: the system tenant parses cleanly, so a parse-error-only check admits it.
	if _, err := model.ParseTenantID(model.SystemTenantID.String()); err != nil {
		t.Fatalf("premise: the system tenant must parse without error; got %v", err)
	}

	// CONTROL: a business tenant must not be refused FOR THE TENANT (other mount-time
	// refusals are allowed and are not what this test measures).
	ctrl := base()
	ctrl.Tenant = model.NewTenantID().String()
	if _, _, err := buildMCPResourceServer(eng, ctrl, discardLogger()); namesTheOffendingValue(err, ctrl.Tenant) {
		t.Fatalf("control: a valid business tenant must not be refused for its tenant; got %v", err)
	}

	sys := base()
	sys.Tenant = model.SystemTenantID.String()
	_, _, err := buildMCPResourceServer(eng, sys, discardLogger())
	if err == nil {
		t.Fatal("the reserved system tenant must not become the MCP resource server's enforcement anchor")
	}
	if !namesTheOffendingValue(err, sys.Tenant) {
		t.Errorf("the refusal must be the TENANT refusal naming %q; got %q", sys.Tenant, err)
	}
}

// TestMCPGatewayRefusesTheConfiguredNilUUID: the all-zero UUID parses cleanly too, and
// left rsTenant "zero", which silently disabled the approval gate instead of refusing.
func TestMCPGatewayRefusesTheConfiguredNilUUID(t *testing.T) {
	eng := &engine{killSwitch: noStopGuard{}}
	cfg := &mcpgateway.MCPConfig{
		Resource:             "https://mcp.example.com/mcp",
		AuthorizationServers: []string{"https://as.example.com"},
		UpstreamURL:          "https://upstream.example.com/mcp",
		Tools:                []mcpc.ToolPolicy{{Name: "search", RequiredScope: "tools:read"}},
		Tenant:               "00000000-0000-0000-0000-000000000000",
	}
	_, _, err := buildMCPResourceServer(eng, cfg, discardLogger())
	if err == nil {
		t.Fatal("a present but unset tenant must be refused, not treated as 'no tenant configured'")
	}
	// The message assertion is what keeps this honest: without it the test would be
	// green on the kill-switch refusal, which also says "tenant".
	if !namesTheOffendingValue(err, cfg.Tenant) {
		t.Errorf("the refusal must be the TENANT refusal naming %q; got %q", cfg.Tenant, err)
	}
}
