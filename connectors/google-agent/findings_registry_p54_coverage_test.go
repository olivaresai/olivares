// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package googleagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestRegistryAgentAttributesP54(t *testing.T) {
	agent := registryAgent{
		Name: "projects/demo-proj/locations/global/agents/agent-1",
		Attributes: map[string]json.RawMessage{
			registryAttrRuntimeIdentity: json.RawMessage(`{"principal":"spiffe://agents.global.project-1.system.id.goog/ns/default/sa/a1"}`),
			registryAttrRuntimeRef:      json.RawMessage(`{"uri":"projects/123/locations/us-central1/reasoningEngines/999"}`),
			registryAttrFramework:       json.RawMessage(`{"framework":"google-adk"}`),
		},
	}
	if got := agent.runtimePrincipal(); got != "spiffe://agents.global.project-1.system.id.goog/ns/default/sa/a1" {
		t.Fatalf("runtimePrincipal() = %q", got)
	}
	if got := agent.runtimeReferenceURI(); got != "projects/123/locations/us-central1/reasoningEngines/999" {
		t.Fatalf("runtimeReferenceURI() = %q", got)
	}
	if got := agent.framework(); got != "google-adk" {
		t.Fatalf("framework() = %q", got)
	}

	malformed := registryAgent{
		Attributes: map[string]json.RawMessage{
			registryAttrRuntimeIdentity: json.RawMessage(`not-json`),
			registryAttrRuntimeRef:      json.RawMessage(`{"uri":123}`),
		},
	}
	if got := malformed.runtimePrincipal(); got != "" {
		t.Fatalf("malformed runtimePrincipal() = %q, want empty", got)
	}
	if got := malformed.runtimeReferenceURI(); got != "" {
		t.Fatalf("non-string runtimeReferenceURI() = %q, want empty", got)
	}
	if got := malformed.framework(); got != "" {
		t.Fatalf("missing framework() = %q, want empty", got)
	}
}

func TestRegistryEmptyAndUnreadableFindingsP54(t *testing.T) {
	at := time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC)

	emptyF := registryEmptyFinding("demo-proj", 3, at)
	if emptyF.Kind != findingRegistryEmpty || emptyF.Severity != model.SeverityMedium {
		t.Fatalf("unexpected registryEmptyFinding: %+v", emptyF)
	}
	if emptyF.SubjectKind != "project" || emptyF.SubjectRef != "projects/demo-proj" || emptyF.DetailHash == "" {
		t.Fatalf("unexpected registryEmptyFinding subject/hash: %+v", emptyF)
	}

	unreadableF := registryUnreadableFinding("demo-proj", []string{"global", "us-central1"}, at)
	if unreadableF.Kind != findingRegistryUnreadable || unreadableF.Severity != model.SeverityMedium {
		t.Fatalf("unexpected registryUnreadableFinding: %+v", unreadableF)
	}
	if unreadableF.DetailHash == "" || !unreadableF.OccurredAt.Equal(at) {
		t.Fatalf("unexpected registryUnreadableFinding hash/time: %+v", unreadableF)
	}

	unattr := registryAgentUnattributedFinding(registryAgent{
		Name:        "projects/demo-proj/locations/global/agents/a-1",
		DisplayName: "Billing Agent",
	}, at)
	if unattr.Kind != findingRegistryAgentUnattributed || unattr.Severity != model.SeverityLow {
		t.Fatalf("unexpected unattributed finding: %+v", unattr)
	}
	if !strings.Contains(unattr.Title, "Billing Agent") {
		t.Fatalf("expected display name in title, got %q", unattr.Title)
	}

	var eng reasoningEngine
	eng.Name = "projects/demo-proj/locations/us-central1/reasoningEngines/re-1"
	eng.DisplayName = "Shadow Engine"
	eng.Spec.IdentityType = identityTypeAgent
	eng.Spec.EffectiveIdentity = "agents.global.project-1.system.id.goog/resources/aiplatform/projects/1/locations/us-central1/reasoningEngines/re-1"
	outside := agentOutsideRegistryFinding(eng, at)
	if outside.Kind != findingAgentOutsideRegistry || outside.Severity != model.SeverityMedium {
		t.Fatalf("unexpected outside-registry finding: %+v", outside)
	}
	if !strings.HasPrefix(outside.SubjectRef, scheme) {
		t.Fatalf("expected spiffe:// prefix on SubjectRef, got %q", outside.SubjectRef)
	}
}

func TestRegistryDestructiveToolsFindingP54(t *testing.T) {
	at := time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC)

	safeSrv := registryMCPServer{
		Name: "projects/demo/locations/global/mcpServers/read-only",
		Tools: []registryMCPTool{
			{Name: "list_items", Annotations: registryMCPToolAnnotations{ReadOnlyHint: true}},
		},
	}
	if _, ok := registryDestructiveToolsFinding(safeSrv, at); ok {
		t.Fatal("expected no finding for read-only MCP server")
	}

	riskySrv := registryMCPServer{
		Name: "projects/demo/locations/global/mcpServers/ops",
		Tools: []registryMCPTool{
			{Name: "web_fetch", Annotations: registryMCPToolAnnotations{OpenWorldHint: true}},
			{Name: "drop_table", Annotations: registryMCPToolAnnotations{DestructiveHint: true}},
			{Name: "read_status", Annotations: registryMCPToolAnnotations{ReadOnlyHint: true}},
		},
	}
	f, ok := registryDestructiveToolsFinding(riskySrv, at)
	if !ok {
		t.Fatal("expected finding for destructive/open-world MCP tools")
	}
	if f.Kind != findingRegistryToolDestructive || f.Severity != model.SeverityLow || f.SubjectKind != "mcp_server" {
		t.Fatalf("unexpected destructive tools finding: %+v", f)
	}
	if !strings.Contains(f.Title, "drop_table, web_fetch") {
		t.Fatalf("expected sorted tool names in title, got %q", f.Title)
	}
}

func TestEngineRosterRefAndTailP54(t *testing.T) {
	var e1 reasoningEngine
	e1.Name = "projects/p/locations/us-central1/reasoningEngines/1"
	e1.Spec.IdentityType = identityTypeAgent
	e1.Spec.EffectiveIdentity = "agents.global.project-1.system.id.goog/e/1"
	if got := engineRosterRef(e1); got != scheme+"agents.global.project-1.system.id.goog/e/1" {
		t.Fatalf("agent identity ref = %q", got)
	}

	var e2 reasoningEngine
	e2.Name = "projects/p/locations/us-central1/reasoningEngines/2"
	e2.Spec.IdentityType = identityTypeAgent
	if got := engineRosterRef(e2); got != e2.Name {
		t.Fatalf("agent without effective identity ref = %q, want %q", got, e2.Name)
	}

	var e3 reasoningEngine
	e3.Name = "projects/p/locations/us-central1/reasoningEngines/3"
	e3.Spec.ServiceAccount = "runner@demo.iam.gserviceaccount.com"
	if got := engineRosterRef(e3); got != "runner@demo.iam.gserviceaccount.com" {
		t.Fatalf("service account fallback ref = %q", got)
	}

	if got := reasoningEngineTail("projects/p/locations/us-central1/reasoningEngines/42"); got != "locations/us-central1/reasoningEngines/42" {
		t.Fatalf("reasoningEngineTail() = %q", got)
	}
	if got := reasoningEngineTail("projects/p/locations/us-central1/endpoints/42"); got != "" {
		t.Fatalf("reasoningEngineTail(non-engine) = %q, want empty", got)
	}
	if got := registryResourceLabel("", ""); got != "unknown" {
		t.Fatalf("registryResourceLabel(empty) = %q, want unknown", got)
	}
	if got := registryResourceLabel("projects/p/locations/global/agents/a9", ""); got != "a9" {
		t.Fatalf("registryResourceLabel(name only) = %q, want a9", got)
	}
}
