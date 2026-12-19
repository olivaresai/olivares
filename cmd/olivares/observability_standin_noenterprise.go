// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/modules/attestation"
	"github.com/olivaresai/olivares/sdk"
)

// observabilityStandIn holds the observability namespace in a Community build. The module
// is Engineer's and the Community export withholds it, while the proof of origin of the
// running binary is in every edition. So the stand-in mounts the
// module's routes under the module's permissions (modules/observability api.go): GET
// /attestation is the read itself, the code the licensed module mounts (modules/attestation),
// and every other route answers the edition refusal the route gate already gives there below
// Engineer. The namespace answers as the licensed module does below its edition. Its name is
// the module's, so the selection, the runtime and server-info find it as observability.
type observabilityStandIn struct {
	attestation *attestation.Module
	spec        modulespec.Spec
}

var (
	_ api.Module         = (*observabilityStandIn)(nil)
	_ api.EditionStandIn = (*observabilityStandIn)(nil)
	_ sdk.Module         = (*observabilityStandIn)(nil)
)

func newObservabilityStandIn() *observabilityStandIn {
	s := &observabilityStandIn{attestation: attestation.New(attestation.WithBuildInfo(attestation.BuildInfo{
		Version: version, Commit: commit, Date: date,
	}))}
	for _, spec := range modulespec.All() {
		if spec.Namespace == "observability" {
			s.spec = spec
		}
	}
	return s
}

func (s *observabilityStandIn) APINamespace() string { return "observability" }

func (*observabilityStandIn) IsEditionStandIn() bool { return true }

// The licensed module's permissions, so the built-in roles grant the same ones.
const (
	standInHealthRead auth.Permission = "observability:health:read"
	standInTracesRead auth.Permission = "observability:traces:read"
)

func (s *observabilityStandIn) Permissions() []auth.Permission {
	return []auth.Permission{standInHealthRead, standInTracesRead, attestation.Permission}
}

func (s *observabilityStandIn) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/ingestion-health", standInHealthRead, s.refuse)
	reg.Handle("GET", "/traces", standInHealthRead, s.refuse)
	reg.Handle("GET", "/traces/{id}", standInTracesRead, s.refuse)
	reg.Handle("GET", "/traces/{id}/export", standInTracesRead, s.refuse)
	reg.Handle("GET", "/attestation", attestation.Permission, s.handleAttestation)
	reg.Handle("GET", "/supply-chain", attestation.Permission, s.handleSupplyChain)
}

// refuse answers a route of local tracing, which this build does not carry, with the edition
// refusal of the module's placement.
func (s *observabilityStandIn) refuse(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	api.WriteJSON(w, http.StatusForbidden, api.EditionRefusalBody(api.NewEditionRequired(s.spec.Edition, s.spec.Namespace, s.spec.Title)))
}

func (s *observabilityStandIn) Descriptor() sdk.Descriptor {
	return sdk.Descriptor{
		Name: s.spec.Name, Version: "0.1.0", APIVersion: sdk.APIVersion, Type: sdk.TypeModule,
		Title: s.spec.Title,
		Description: "The proof of origin of the running binary, which every edition holds. " +
			api.NewEditionRequired(s.spec.Edition, s.spec.Namespace, s.spec.Title).Error(),
	}
}

func (*observabilityStandIn) Init(context.Context, sdk.Host) error { return nil }
func (*observabilityStandIn) Start(context.Context) error          { return nil }
func (*observabilityStandIn) Stop(context.Context) error           { return nil }

// handleAttestation returns the measured truth about the RUNNING binary.
// Everything in the binary block is measured in-process at request time
// (except the self-hash, computed once); the release block is MEASURED from
// this binary's own link-time facts; the pipeline block is declared. No store
// access.
func (s *observabilityStandIn) handleAttestation(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	s.attestation.Read(w, r, mc)
}

// handleSupplyChain returns binary provenance, build dependency SBOM digest, and
// security advisory posture (open in every edition), enriched with Olivares AI Business
// AI BOM and MCP tool-pin integrity counts when entitled.
func (s *observabilityStandIn) handleSupplyChain(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	s.attestation.SupplyChain(w, r, mc)
}
