// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

// wantEditionRefusal fails unless the answer is 403 edition_required naming Engineer with the
// capability and the sentence of its row.
func wantEditionRefusal(t *testing.T, method, path string, code int, raw []byte, capability, message string) {
	t.Helper()
	var refusal routeRefusal
	_ = json.Unmarshal(raw, &refusal)
	if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "engineer" ||
		refusal.Error.Capability != capability || refusal.Error.Message != message {
		t.Errorf("%s %s in Community = %d %s; want 403 edition_required, edition engineer, capability %s, %q",
			method, path, code, raw, capability, message)
	}
}

// The session cockpit starts at Olivares AI Engineer. The Community
// build carries its slot and none of its engine, so no route matches under the namespace;
// every path there answers 403 edition_required naming Engineer instead of 404.
func TestCommunityRefusesTheSessionCockpit(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, r := range [][2]string{
		{"GET", "/v1/m/session-cockpit/sessions"},
		{"GET", "/v1/m/session-cockpit/availability"},
		{"POST", "/v1/m/session-cockpit/nodes"},
	} {
		var body any
		if r[0] == "POST" {
			body = map[string]any{}
		}
		code, raw := h.req(r[0], r[1], h.adminToken, h.tenantA, body)
		wantEditionRefusal(t, r[0], r[1], code, raw, "session-cockpit", "The session cockpit is part of Olivares AI Engineer.")
	}
}

// Five modules move from Community to Olivares AI Engineer (models, security, capabilities,
// health, observability). Below its edition a
// capability refuses new work with 403 edition_required and the edition's name, and what was
// stored stays readable, exportable and removable; a computed view (local traces) closes.
// The Community build does not carry models, security, capabilities and health: their
// namespaces refuse new work and reads alike («Reads below»), and the
// licensed binary serves what they stored. The two floor reads — binary proof of origin
// (/v1/m/observability/attestation, V9) and masked provider-key governance references
// (/v1/m/models/keys, P7) — stay open in every edition through their stand-ins.
func TestCommunityRefusesTheEngineerModulesKeepsWhatWasStored(t *testing.T) {
	h, arm := communityGateHarness(t)

	arm()
	for _, c := range []struct {
		method, path, capability, message string
		body                              any
	}{
		{"POST", "/v1/m/health/checks", "health", "Agent health is part of Olivares AI Engineer.", map[string]any{"subject_kind": "mcp", "subject_ref": "new"}},
		{"POST", "/v1/m/security/cases", "security", "Security monitoring is part of Olivares AI Engineer.", map[string]any{"title": "new"}},
		{"POST", "/v1/m/security/guardrails/inspect", "security", "Security monitoring is part of Olivares AI Engineer.", map[string]any{"text": "x"}},
		{"GET", "/v1/m/security/cases", "security", "Security monitoring is part of Olivares AI Engineer.", nil},
		{"POST", "/v1/m/capabilities/configs", "capabilities", "The capabilities page is part of Olivares AI Engineer.", map[string]any{"server_ref": "new"}},
		{"POST", "/v1/m/models/routing-policies", "models", "Model management is part of Olivares AI Engineer.", map[string]any{"name": "new"}},
		{"GET", "/v1/m/models/routing-policies", "models", "Model management is part of Olivares AI Engineer.", nil},
		{"POST", "/v1/m/models/keys", "models", "Model management is part of Olivares AI Engineer.", map[string]any{"ref_kind": "api_key", "provider_ref": "anthropic", "ext_id": "new"}},
		{"GET", "/v1/m/observability/traces", "observability", "Local tracing is part of Olivares AI Engineer.", nil},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, c.body)
		wantEditionRefusal(t, c.method, c.path, code, raw, c.capability, c.message)
	}

	// Masked provider-key governance references stay open in every edition (P7), though
	// the models module that owns the namespace is Engineer's.
	if code, raw := h.req("GET", "/v1/m/models/keys", h.adminToken, h.tenantA, nil); code != http.StatusOK {
		t.Errorf("GET /v1/m/models/keys in Community = %d %s; want 200: key references stay open", code, raw)
	}
	// The proof of origin of the running binary is in every edition (V9), though it is read
	// through the observability module.
	if code, raw := h.req("GET", "/v1/m/observability/attestation", h.adminToken, h.tenantA, nil); code == http.StatusForbidden {
		t.Errorf("GET /v1/m/observability/attestation in Community = %d %s; the proof of origin stays open", code, raw)
	}
}

// The Community build does not carry capabilities, evals, health, inventory, notify, the sandbox or voice: their
// namespaces hold placeholders. A read there answers 403 edition_required naming Engineer, as a
// write does, never 404: the licensed binary serves what they stored. Voice is the exception for
// reads: its placeholder serves the stored voice sessions
// (TestCommunityReadsStoredVoiceSessionsAndRefusesNewVoiceWork), and its writes are refused here.
func TestCommunityRefusesTheWithheldEngineerNamespacesForEveryVerb(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, c := range []struct{ method, path, capability, message string }{
		{"GET", "/v1/m/capabilities/servers", "capabilities", "The capabilities page is part of Olivares AI Engineer."},
		{"GET", "/v1/m/evals/suites", "evals", "Evaluation is part of Olivares AI Engineer."},
		{"POST", "/v1/m/evals/runs", "evals", "Evaluation is part of Olivares AI Engineer."},
		{"POST", "/v1/m/evals/monitor", "evals", "Evaluation is part of Olivares AI Engineer."},
		{"GET", "/v1/m/eventing/subscriptions", "eventing", "Webhook delivery is part of Olivares AI Engineer."},
		{"POST", "/v1/m/eventing/subscriptions", "eventing", "Webhook delivery is part of Olivares AI Engineer."},
		{"DELETE", "/v1/m/eventing/subscriptions/stored-before", "eventing", "Webhook delivery is part of Olivares AI Engineer."},
		{"GET", "/v1/m/health/status", "health", "Agent health is part of Olivares AI Engineer."},
		{"GET", "/v1/m/inventory/summary", "inventory", "The inventory is part of Olivares AI Engineer."},
		{"GET", "/v1/m/notify/routes", "notify", "Alerting is part of Olivares AI Engineer."},
		{"DELETE", "/v1/m/notify/routes/stored-before", "notify", "Alerting is part of Olivares AI Engineer."},
		{"GET", "/v1/m/sandbox/runs", "sandbox", "The sandbox is part of Olivares AI Engineer."},
		{"POST", "/v1/m/sandbox/scenarios", "sandbox", "The sandbox is part of Olivares AI Engineer."},
		{"POST", "/v1/m/sandbox/replay", "sandbox", "The sandbox is part of Olivares AI Engineer."},
		{"GET", "/v1/m/skills/packs", "skills", "The skill catalog is part of Olivares AI Engineer."},
		{"POST", "/v1/m/skills/assignments", "skills", "The skill catalog is part of Olivares AI Engineer."},
		{"DELETE", "/v1/m/skills/assignments/stored-before", "skills", "The skill catalog is part of Olivares AI Engineer."},
		{"PUT", "/v1/m/voice/policies", "voice", "Voice mode is part of Olivares AI Engineer."},
		{"POST", "/v1/m/voice/sessions/open", "voice", "Voice mode is part of Olivares AI Engineer."},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, nil)
		wantEditionRefusal(t, c.method, c.path, code, raw, c.capability, c.message)
	}
}

// The managed policy files of this server are Engineer's. Publishing one to an organization's
// workstations, and a workstation's check-in, are Business: the refusal names Business, so nobody
// gets the edition that does not have them.
func TestCommunityNamesBusinessForThePoliciesOfWorkstations(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	const policy = "/v1/m/claude-policy/managed-settings"
	body := map[string]any{"content": "{}"}
	for _, path := range []string{policy + "/publish", policy + "/checkin"} {
		code, raw := h.req("POST", path, h.adminToken, h.tenantA, body)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
			refusal.Error.Capability != "ent:fleet-settings" || refusal.Error.Message != "Workstation policy management is part of Olivares AI Business." {
			t.Errorf("POST %s in Community = %d %s; want 403 edition_required, edition business, capability ent:fleet-settings", path, code, raw)
		}
	}
	code, raw := h.req("POST", policy+"/apply", h.adminToken, h.tenantA, body)
	wantEditionRefusal(t, "POST", policy+"/apply", code, raw, "claude-policy", "Policy file management is part of Olivares AI Engineer.")
}

// The Community build does not carry the SIEM forwarder either: its
// namespace mounts no route in any edition, and its placeholder holds it for the route gate, so
// every verb there answers 403 edition_required naming Business, never 404.
func TestCommunityRefusesTheWithheldSIEMForwardNamespaceForEveryVerb(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
		path := "/v1/m/siemforward/cursor"
		code, raw := h.req(method, path, h.adminToken, h.tenantA, nil)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusForbidden || refusal.Error.Code != "edition_required" || refusal.Error.Edition != "business" ||
			refusal.Error.Capability != "siemforward" || refusal.Error.Message != "SIEM push is part of Olivares AI Business." {
			t.Errorf("%s %s in Community = %d %s; want 403 edition_required, edition business, capability siemforward", method, path, code, raw)
		}
	}
}

// The Community build does not carry privileged-session recording or reporting either. Their
// rows keep the refusal clients knew from the modules
// themselves: every verb a signed-in caller sends under either namespace
// answers 501 business_required, naming Business, never 404 and never edition_required.
func TestCommunityKeepsTheWithheldBusinessModulesOwnRefusalForEveryVerb(t *testing.T) {
	h, arm := communityGateHarness(t)
	arm()
	for _, c := range []struct{ method, path, message string }{
		{"GET", "/v1/m/recording/sessions", "Privileged-session recording requires Olivares AI Business."},
		{"GET", "/v1/m/recording/notice", "Privileged-session recording requires Olivares AI Business."},
		{"PUT", "/v1/m/recording/config", "Privileged-session recording requires Olivares AI Business."},
		{"POST", "/v1/m/recording/sessions/rs-1/seal", "Privileged-session recording requires Olivares AI Business."},
		{"GET", "/v1/m/reporting/reports", "Reporting requires Olivares AI Business."},
		{"POST", "/v1/m/reporting/schedules", "Reporting requires Olivares AI Business."},
		{"GET", "/v1/m/reporting/signing", "Reporting requires Olivares AI Business."},
		{"DELETE", "/v1/m/reporting/templates/audit-summary", "Reporting requires Olivares AI Business."},
	} {
		code, raw := h.req(c.method, c.path, h.adminToken, h.tenantA, nil)
		var refusal routeRefusal
		_ = json.Unmarshal(raw, &refusal)
		if code != http.StatusNotImplemented || refusal.Error.Code != "business_required" || refusal.Error.Edition != "business" ||
			refusal.Error.Message != c.message {
			t.Errorf("%s %s in Community = %d %s; want 501 business_required, edition business, %q",
				c.method, c.path, code, raw, c.message)
		}
	}
	// A caller who is not signed in is refused as the modules' own routes refused one.
	if code, raw := h.req("GET", "/v1/m/recording/sessions", "", h.tenantA, nil); code != http.StatusUnauthorized {
		t.Errorf("GET /v1/m/recording/sessions without a credential in Community = %d %s; want 401", code, raw)
	}
}
