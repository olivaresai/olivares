// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

// TestAllSurfacesModeled proves the matrix covers exactly the six seeded gateways,
// in a stable order, so the compliance/deploy matrix and the contract enumerate
// every surface (ANT2-01: four AWS/Azure surfaces + direct + Vertex).
func TestAllSurfacesModeled(t *testing.T) {
	want := []model.Gateway{
		model.GatewayDirect, model.GatewayBedrockMantle, model.GatewayBedrockLegacy,
		model.GatewayVertex, model.GatewayFoundry, model.GatewayClaudePlatformAWS,
	}
	got := AllSurfaces()
	if len(got) != len(want) {
		t.Fatalf("AllSurfaces() = %d surfaces, want %d", len(got), len(want))
	}
	seen := map[model.Gateway]bool{}
	for _, s := range got {
		seen[s.Gateway] = true
		if s.AsOf == "" {
			t.Errorf("surface %q has no AsOf stamp", s.Gateway)
		}
		if !s.APIs.Messages {
			t.Errorf("surface %q must support the Messages (inference) API", s.Gateway)
		}
	}
	for _, g := range want {
		if !seen[g] {
			t.Errorf("surface %q not modeled", g)
		}
	}
}

// TestFoundryAPIMatrix pins the ANT2-01 fact that Microsoft Foundry exposes NO
// Admin/Compliance/Models/Batches API — only inference (and the MCP connector). A
// connector polling the Admin API there must degrade honestly, never report empty as
// "no findings".
func TestFoundryAPIMatrix(t *testing.T) {
	s, ok := SurfaceFor(model.GatewayFoundry)
	if !ok {
		t.Fatal("Foundry surface not modeled")
	}
	for _, api := range []string{"admin", "compliance", "models", "batches"} {
		if s.Supports(api) {
			t.Errorf("Foundry must NOT support the %q API (ANT2-01)", api)
		}
	}
	if !s.Supports("messages") {
		t.Error("Foundry must support the Messages API")
	}
	if s.WorkspaceHeader != "" {
		t.Errorf("Foundry scopes by deployment, not anthropic-workspace-id; got header %q", s.WorkspaceHeader)
	}
}

// TestClaudePlatformAWSDistinctFromBedrock pins the ANT2-01 facts that distinguish
// the four AWS/Azure surfaces: SigV4 service names differ, only Claude-Platform-on-AWS
// carries the anthropic-workspace-id header and the Admin API.
func TestClaudePlatformAWSDistinctFromBedrock(t *testing.T) {
	cpaws, _ := SurfaceFor(model.GatewayClaudePlatformAWS)
	mantle, _ := SurfaceFor(model.GatewayBedrockMantle)
	legacy, _ := SurfaceFor(model.GatewayBedrockLegacy)

	if cpaws.SigV4Service != "aws-external-anthropic" {
		t.Errorf("Claude Platform on AWS SigV4 service = %q, want aws-external-anthropic", cpaws.SigV4Service)
	}
	if mantle.SigV4Service != "bedrock-mantle" {
		t.Errorf("Bedrock Mantle SigV4 service = %q, want bedrock-mantle", mantle.SigV4Service)
	}
	if legacy.SigV4Service != "bedrock" {
		t.Errorf("Bedrock legacy SigV4 service = %q, want bedrock", legacy.SigV4Service)
	}
	if cpaws.WorkspaceHeader != "anthropic-workspace-id" {
		t.Errorf("Claude Platform on AWS must carry anthropic-workspace-id; got %q", cpaws.WorkspaceHeader)
	}
	// Anthropic-operated → full Admin API; partner-operated Bedrock → none.
	if !cpaws.Supports("admin") {
		t.Error("Claude Platform on AWS is Anthropic-operated and must support the Admin API")
	}
	if mantle.Supports("admin") {
		t.Error("Bedrock Mantle is AWS-governed and must NOT expose the Anthropic Admin API")
	}
}

// TestSurfaceFactsReadOn20261222 pins what changed on the providers' pages since the matrix
// was first recorded in June 2026.
func TestSurfaceFactsReadOn20261222(t *testing.T) {
	for _, g := range []model.Gateway{
		model.GatewayDirect, model.GatewayClaudePlatformAWS, model.GatewayFoundry,
		model.GatewayBedrockMantle, model.GatewayBedrockLegacy,
	} {
		if s, _ := SurfaceFor(g); s.HIPAA != "yes" || s.HIPAAStatus != statusConfirmed {
			t.Errorf("%s HIPAA = %q/%q, want yes/confirmed", g, s.HIPAA, s.HIPAAStatus)
		}
	}
	// Google's page does not answer it on the pages read, so it stays to confirm.
	if s, _ := SurfaceFor(model.GatewayVertex); s.HIPAAStatus != statusToConfirm {
		t.Errorf("vertex HIPAA status = %q, want to-confirm", s.HIPAAStatus)
	}
	// None of the partner-operated surfaces has Anthropic's Message Batches API.
	for _, g := range []model.Gateway{
		model.GatewayBedrockMantle, model.GatewayBedrockLegacy, model.GatewayVertex, model.GatewayFoundry,
	} {
		if s, _ := SurfaceFor(g); s.Supports("batches") {
			t.Errorf("%s must not support the Message Batches API", g)
		}
	}
	// bedrock-runtime serves current models, some of them alone: it is not deprecated.
	for _, s := range AllSurfaces() {
		if s.Deprecated {
			t.Errorf("%s is marked deprecated; no provider has deprecated it", s.Gateway)
		}
	}
}

// TestSurfaceModelIDKeepsItsGeography proves an inference-profile id is never re-regioned:
// each prefix pins where AWS runs the inference.
func TestSurfaceModelIDKeepsItsGeography(t *testing.T) {
	for _, geo := range []string{"global", "us", "eu", "jp", "au", "apac"} {
		id := geo + ".anthropic.claude-opus-5-6"
		if got, _ := SurfaceModelID(model.GatewayBedrockLegacy, id); got != id {
			t.Errorf("SurfaceModelID(%q) = %q, want it unchanged", id, got)
		}
	}
}

// TestSurfaceModelID checks per-surface model-id formation and that the bedrock-legacy
// global inference-profile id is to-confirm (not every model has one).
func TestSurfaceModelID(t *testing.T) {
	if id, st := SurfaceModelID(model.GatewayBedrockMantle, "claude-opus-4-8"); id != "anthropic.claude-opus-4-8" || st != statusConfirmed {
		t.Errorf("Mantle model id = %q/%q, want anthropic.claude-opus-4-8/confirmed", id, st)
	}
	// Re-prefixing must not double-prefix.
	if id, _ := SurfaceModelID(model.GatewayBedrockMantle, "anthropic.claude-opus-4-8"); id != "anthropic.claude-opus-4-8" {
		t.Errorf("Mantle already-prefixed id double-prefixed: %q", id)
	}
	if id, st := SurfaceModelID(model.GatewayBedrockLegacy, "claude-opus-4-8"); id != "global.anthropic.claude-opus-4-8" || st != statusToConfirm {
		t.Errorf("legacy Global-CRIS id = %q/%q, want global.anthropic.claude-opus-4-8/to-confirm", id, st)
	}
	if id, st := SurfaceModelID(model.GatewayDirect, "claude-opus-4-8"); id != "claude-opus-4-8" || st != statusConfirmed {
		t.Errorf("direct id = %q/%q, want bare/confirmed", id, st)
	}
}

// TestSurfaceTextReadsAsProse proves the texts the platforms screen shows are written for
// the person reading them: no specification id such as ANT2-01, no capitals for emphasis and
// none of the words this file's authors use among themselves.
func TestSurfaceTextReadsAsProse(t *testing.T) {
	builders := []string{
		"ANT2-", "OBSERVE-ONLY", "NOT ", "NO ", "VERIFIED", "DEPRECATED", "CURRENT", "to-confirm",
		"fabricated", "fake", "ingest", "build target", "first-party", "mirrors",
	}
	for _, s := range AllSurfaces() {
		for name, text := range map[string]string{
			"Notes": s.Notes, "Residency": s.Residency, "DisplayName": s.DisplayName,
			"ModelIDForm": s.ModelIDForm, "Billing": s.Billing, "AuthScheme": s.AuthScheme,
		} {
			for _, word := range builders {
				if strings.Contains(text, word) {
					t.Errorf("%s %s says %q: %q", s.Gateway, name, word, text)
				}
			}
		}
	}
}
