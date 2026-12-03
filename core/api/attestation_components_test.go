// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The supply-chain read lists every component the installation runs, and the
// organization's MCP servers, each with the verifier's verdict. On an installation with no
// provisioned trust nothing is verified and nothing carries a count; a component with no
// evidence is not read. Reading it changes nothing. It takes the supply chain page's own
// permission: an organization's administrator, who opens the page, reads it; a viewer, who
// cannot, is refused.
func TestAttestationComponentsNeverCountsWhatWasNotVerified(t *testing.T) {
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "supply")
	hdr := tenantHdr(tenant)

	// Unwired, the read says it is unavailable, never an empty list.
	if r := h.do("GET", "/v1/attestation/components", admin, nil, hdr); r.code != http.StatusServiceUnavailable {
		t.Fatalf("unwired read = %d %s, want 503", r.code, r.raw)
	}

	dir := t.TempDir()
	engine := filepath.Join(dir, "olivares")
	if err := os.WriteFile(engine, []byte("engine bytes\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(dir, "evidence")
	if err := os.MkdirAll(filepath.Join(evidence, "olivares"), 0o755); err != nil {
		t.Fatal(err)
	}
	key, _, _ := ed25519.GenerateKey(nil)
	h.srv.SetComponentEvidence(api.ComponentEvidence{
		EvidenceRoot: evidence,
		TrustDir:     filepath.Join(dir, "no-trust"),
		Key:          key,
		Components: func(context.Context) []api.EvidenceComponent {
			return []api.EvidenceComponent{
				{ID: "olivares", Kind: api.ComponentEngine, Name: "Olivares AI", Version: "1.0-rc.1", Open: func() (*os.File, error) { return os.Open(engine) }},
				{ID: "claude", Kind: api.ComponentTool, Name: "Claude Code"},
			}
		},
	})
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		_, err := sc.MCPServers().Create(context.Background(), model.MCPServer{Name: "filesystem", Transport: "stdio", Endpoint: "npx server-filesystem", Version: "0.6.2", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	before := headSeq(t, h, admin, hdr)
	r := h.do("GET", "/v1/attestation/components", admin, nil, hdr)
	if r.code != http.StatusOK {
		t.Fatalf("components = %d %s", r.code, r.raw)
	}
	if after := headSeq(t, h, admin, hdr); after != before {
		t.Errorf("reading the components moved the ledger head from %v to %v", before, after)
	}
	trust, _ := r.body["trust"].(map[string]any)
	if trust["established"] != false || trust["status"] != "not_verifiable" || trust["reason"] != "trust_unavailable" || trust["release"] != nil {
		t.Errorf("trust without provisioning = %v", trust)
	}
	rows, _ := r.body["components"].([]any)
	if len(rows) != 3 {
		t.Fatalf("components = %v, want the engine, the tool and the MCP server", rows)
	}
	kinds := map[string]bool{}
	for _, raw := range rows {
		row := raw.(map[string]any)
		kinds[row["kind"].(string)] = true
		if row["status"] != "not_verifiable" || row["reason"] != "trust_unavailable" {
			t.Errorf("%v: want not_verifiable/trust_unavailable without provisioned trust", row)
		}
		if obs, has := row["observations"]; !has || obs != nil {
			t.Errorf("%v: an unverified component carries observations", row)
		}
	}
	for _, kind := range []string{"engine", "tool", "mcp_server"} {
		if !kinds[kind] {
			t.Errorf("no %s row in %v", kind, rows)
		}
	}

	orgAdmin := roleToken(t, h, admin, "admin@supply.example", auth.RoleAdmin, tenant)
	if !auth.RoleGrants(auth.RoleAdmin, "observability:attestation:read") {
		t.Fatal("an organization's administrator no longer holds the supply chain page's permission")
	}
	if r := h.do("GET", "/v1/attestation/components", orgAdmin, nil, hdr); r.code != http.StatusOK {
		t.Errorf("an organization's administrator, who opens the page, read = %d %s, want 200", r.code, r.raw)
	}
	viewer := roleToken(t, h, admin, "viewer@supply.example", auth.RoleViewer, tenant)
	if auth.RoleGrants(auth.RoleViewer, "observability:attestation:read") {
		t.Fatal("a viewer holds the supply chain page's permission: the refusal below proves nothing")
	}
	if r := h.do("GET", "/v1/attestation/components", viewer, nil, hdr); r.code != http.StatusForbidden {
		t.Errorf("viewer read = %d, want 403", r.code)
	}
}
