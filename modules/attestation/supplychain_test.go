// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package attestation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

func TestSupplyChainCommunityBaseResponse(t *testing.T) {
	fixed := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	m := New(
		WithClock(func() time.Time { return fixed }),
		WithBuildInfo(BuildInfo{Version: "1.1.0", Commit: "abc1234", Date: "2026-12-15"}),
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/m/observability/supply-chain", nil)
	m.SupplyChain(rec, req, api.ModuleContext{})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw json: %v", err)
	}
	if _, present := raw["ai_supply_chain"]; present {
		t.Fatalf("ai_supply_chain must be omitted when no Business enricher is wired: %s", rec.Body.String())
	}

	var got SupplyChainDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode SupplyChainDTO: %v", err)
	}
	if got.Binary.Version != "1.1.0" || got.Binary.Commit != "abc1234" {
		t.Errorf("binary = %+v", got.Binary)
	}
	if got.Advisories.Status != "not_configured" {
		t.Errorf("advisories.status = %q, want not_configured", got.Advisories.Status)
	}
	if got.CapturedAt != fixed.Format(time.RFC3339Nano) {
		t.Errorf("captured_at = %q, want %q", got.CapturedAt, fixed.Format(time.RFC3339Nano))
	}
	if got.SBOM.Available && len(got.SBOM.DependencySHA256) != 64 {
		t.Errorf("sbom.dependency_sha256 = %q, want 64-hex sha256", got.SBOM.DependencySHA256)
	}
}

func TestSupplyChainBusinessEnrichmentAndGracefulOmission(t *testing.T) {
	fixed := time.Date(2026, 12, 15, 16, 5, 0, 0, time.UTC)
	tenant := model.NewTenantID()

	// Business active: enrichment is included alongside configured advisories.
	m := New(
		WithClock(func() time.Time { return fixed }),
		WithAdvisoryStatus(func(context.Context) AdvisorySummary {
			return AdvisorySummary{Status: "evaluated", Source: "osv-offline", AffectedCount: 0}
		}),
		WithSupplyChainEnricher(func(_ context.Context, gotTenant model.TenantID) (*AISupplyChainSummary, error) {
			if gotTenant != tenant {
				t.Errorf("tenant = %s, want %s", gotTenant, tenant)
			}
			return &AISupplyChainSummary{
				SealedModelAIBOMs: 4,
				SealedAgentAIBOMs: 2,
				GPAIPostures:      3,
				GPAIVerified:      2,
				MCPPinnedTools:    11,
				MCPDriftedTools:   1,
			}, nil
		}),
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/m/observability/supply-chain", nil)
	m.SupplyChain(rec, req, api.ModuleContext{Tenant: tenant})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var got SupplyChainDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Advisories.Status != "evaluated" || got.Advisories.Source != "osv-offline" {
		t.Errorf("advisories = %+v", got.Advisories)
	}
	if got.AISupplyChain == nil || got.AISupplyChain.SealedModelAIBOMs != 4 || got.AISupplyChain.MCPPinnedTools != 11 {
		t.Fatalf("ai_supply_chain = %+v, want Business counts", got.AISupplyChain)
	}

	// Enricher error or nil summary: degrades cleanly without failing the open V9 route.
	mErr := New(WithSupplyChainEnricher(func(context.Context, model.TenantID) (*AISupplyChainSummary, error) {
		return nil, errors.New("below business")
	}))
	rec2 := httptest.NewRecorder()
	mErr.SupplyChain(rec2, httptest.NewRequest(http.MethodGet, "/v1/m/observability/supply-chain", nil), api.ModuleContext{})
	if rec2.Code != http.StatusOK {
		t.Fatalf("degraded status = %d, want 200", rec2.Code)
	}
	var got2 SupplyChainDTO
	if err := json.Unmarshal(rec2.Body.Bytes(), &got2); err != nil {
		t.Fatal(err)
	}
	if got2.AISupplyChain != nil {
		t.Errorf("expected ai_supply_chain to be omitted on enricher error, got %+v", got2.AISupplyChain)
	}
}
