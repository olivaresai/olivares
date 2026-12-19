// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package attestation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

const (
	sbomLicenseNotice        = "embedded build dependency inventory from Go debug.ReadBuildInfo; full SPDX/CycloneDX release SBOM is published alongside tagged release artifacts"
	advisoryNotConfiguredMsg = "no offline or live security advisory feed is configured in this process; run `olivares security check` with a signed advisories bundle"
)

// SBOMSummary reports the in-process build dependency inventory measured from
// debug.ReadBuildInfo. Never fabricated: when build info is unavailable, available is false.
type SBOMSummary struct {
	Available          bool   `json:"available"`
	DependencyCount    int    `json:"dependency_count"`
	ExternalSummedDeps int    `json:"external_summed_deps"`
	DependencySHA256   string `json:"dependency_sha256,omitempty"`
	LicenseNotice      string `json:"license_notice"`
	Note               string `json:"note,omitempty"`
}

// AdvisorySummary reports the measured security-advisory evaluation posture. When no
// feed is wired in-process, Status is "not_configured" (never a fabricated "0 CVEs").
type AdvisorySummary struct {
	Status          string `json:"status"`
	Source          string `json:"source,omitempty"`
	FeedPublishedAt string `json:"feed_published_at,omitempty"`
	AffectedCount   int    `json:"affected_count"`
	Note            string `json:"note,omitempty"`
}

// AISupplyChainSummary holds optional Business-tier supply-chain governance metrics
// (sealed AI BOMs, GPAI supplier posture, and MCP tool-pin integrity). Omitted cleanly
// below Business and in Community builds.
type AISupplyChainSummary struct {
	SealedModelAIBOMs int64  `json:"sealed_model_aiboms"`
	SealedAgentAIBOMs int64  `json:"sealed_agent_aiboms"`
	GPAIPostures      int64  `json:"gpai_postures"`
	GPAIVerified      int64  `json:"gpai_verified"`
	MCPPinnedTools    int64  `json:"mcp_pinned_tools"`
	MCPDriftedTools   int64  `json:"mcp_drifted_tools"`
	Note              string `json:"note,omitempty"`
}

// SupplyChainDTO is the GET /v1/m/observability/supply-chain response.
// Binary provenance, build dependency SBOM digest, and advisory posture are open in every
// edition; ai_supply_chain is populated only when a Business enricher is wired and active.
type SupplyChainDTO struct {
	Binary        binaryDTO             `json:"binary"`
	Release       releaseDTO            `json:"release"`
	Pipeline      pipelineDTO           `json:"pipeline"`
	SBOM          SBOMSummary           `json:"sbom"`
	Advisories    AdvisorySummary       `json:"advisories"`
	AISupplyChain *AISupplyChainSummary `json:"ai_supply_chain,omitempty"`
	CapturedAt    string                `json:"captured_at"`
}

// WithAdvisoryStatus wires an optional in-process security-advisory status provider.
func WithAdvisoryStatus(fn func(context.Context) AdvisorySummary) Option {
	return func(m *Module) {
		m.advisoryStatus = fn
	}
}

// WithSupplyChainEnricher wires an optional Business-tier enricher that returns live
// sealed AI BOM, GPAI posture, and MCP tool-pin counts for the request tenant. Returning
// (nil, nil) omits ai_supply_chain cleanly (e.g. below Business).
func WithSupplyChainEnricher(fn func(context.Context, model.TenantID) (*AISupplyChainSummary, error)) Option {
	return func(m *Module) {
		m.supplyChainEnricher = fn
	}
}

// SupplyChain is the handler of GET /v1/m/observability/supply-chain (open route, V9).
func (m *Module) SupplyChain(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	out := SupplyChainDTO{
		Binary:     m.measureBinary(),
		Release:    measuredRelease(m.build.Version, releaseKeyOrigin()),
		Pipeline:   declaredPipeline(),
		SBOM:       m.measureSBOM(),
		Advisories: m.readAdvisories(r.Context()),
		CapturedAt: rfc3339(m.now()),
	}
	if m.supplyChainEnricher != nil {
		if summary, err := m.supplyChainEnricher(r.Context(), mc.Tenant); err == nil && summary != nil {
			out.AISupplyChain = summary
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) readAdvisories(ctx context.Context) AdvisorySummary {
	if m.advisoryStatus != nil {
		return m.advisoryStatus(ctx)
	}
	return AdvisorySummary{
		Status: "not_configured",
		Note:   advisoryNotConfiguredMsg,
	}
}

func (m *Module) measureSBOM() SBOMSummary {
	m.sbomOnce.Do(func() {
		bi, ok := debug.ReadBuildInfo()
		if !ok {
			m.sbomSummary = SBOMSummary{
				Available:     false,
				LicenseNotice: sbomLicenseNotice,
				Note:          buildInfoAbsentNote,
			}
			return
		}
		lines := make([]string, 0, len(bi.Deps))
		external := 0
		for _, dep := range bi.Deps {
			if dep == nil {
				continue
			}
			if dep.Sum != "" {
				external++
			}
			lines = append(lines, dep.Path+"@"+dep.Version+" "+dep.Sum)
		}
		sort.Strings(lines)
		sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
		m.sbomSummary = SBOMSummary{
			Available:          true,
			DependencyCount:    len(lines),
			ExternalSummedDeps: external,
			DependencySHA256:   hex.EncodeToString(sum[:]),
			LicenseNotice:      sbomLicenseNotice,
		}
	})
	return m.sbomSummary
}
