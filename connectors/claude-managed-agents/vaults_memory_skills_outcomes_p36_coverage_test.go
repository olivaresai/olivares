// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func p36NewTestClient(baseURL string, maxPages int) *client {
	return newClient(config{
		apiKey:   "test-cma-key",
		baseURL:  baseURL,
		version:  defaultAnthropicVersion,
		beta:     defaultBetaHeader,
		maxPages: maxPages,
	}, nil)
}

func TestVaultsAndCredentialsP36(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

	vActive := Vault{ID: "vlt_01", WorkspaceID: "ws_1"}
	vArchived := Vault{ID: "vlt_02", ArchivedAt: "2026-07-01T00:00:00Z"}
	if vActive.archived() {
		t.Error("active vault reported archived")
	}
	if !vArchived.archived() {
		t.Error("archived vault reported active")
	}

	ve := vaultEdge(vActive, "", now)
	if ve.OriginKind != originWorkspace || ve.OriginRef != "workspace" || ve.ResourceKind != kindVault || ve.ResourceRef != "vlt_01" {
		t.Errorf("unexpected vaultEdge with empty workspace: %+v", ve)
	}
	veNamed := vaultEdge(vActive, "ws_prod", now)
	if veNamed.OriginRef != "ws_prod" {
		t.Errorf("vaultEdge OriginRef = %q, want ws_prod", veNamed.OriginRef)
	}

	vf := vaultLateralFinding(vActive, now)
	if vf.Kind != findingPosture || vf.Severity != model.SeverityMedium || vf.SubjectKind != kindVault || vf.SubjectRef != "vlt_01" {
		t.Errorf("unexpected vaultLateralFinding: %+v", vf)
	}

	// credentialEdge & credentialInventoryEdge
	var credEmpty VaultCredential
	if _, ok := credentialEdge("vlt_01", credEmpty, now); ok {
		t.Error("expected ok=false for empty credentialEdge")
	}
	if _, ok := credentialInventoryEdge("vlt_01", credEmpty, now); ok {
		t.Error("expected ok=false for empty credentialInventoryEdge")
	}

	var credOAuth VaultCredential
	credOAuth.ID = "vcrd_01"
	credOAuth.Auth.Type = "mcp_oauth"
	credOAuth.Auth.MCPServerURL = "https://mcp.example.com/sse?token=secret"
	credOAuth.Auth.ExpiresAt = now.Add(-1 * time.Hour).Format(time.RFC3339)

	ce, ok := credentialEdge("vlt_01", credOAuth, now)
	if !ok {
		t.Fatal("expected ok=true for credentialEdge")
	}
	if ce.OriginKind != "identity" || ce.OriginRef != "vcrd_01" || ce.ResourceKind != mcpServerResourceKind ||
		ce.Source != model.SignalPolicy || ce.Mode != model.ModeReadWrite || ce.ToolRef != "vlt_01" {
		t.Errorf("unexpected credentialEdge: %+v", ce)
	}
	if strings.Contains(ce.ResourceRef, "secret") {
		t.Errorf("credentialEdge leaked query secret: %q", ce.ResourceRef)
	}

	cie, ok := credentialInventoryEdge("vlt_01", credOAuth, now)
	if !ok || cie.OriginKind != kindVault || cie.ResourceKind != kindVaultCred || cie.Source != model.SignalCMA {
		t.Errorf("unexpected credentialInventoryEdge: ok=%v edge=%+v", ok, cie)
	}

	// credentialFindings: expired oauth, expiring soon oauth, comfortably valid oauth, static_bearer
	fExpired := credentialFindings("vlt_01", credOAuth, now, now)
	if len(fExpired) != 1 || fExpired[0].Severity != model.SeverityMedium || !strings.Contains(fExpired[0].Title, "is expired") {
		t.Errorf("unexpected expired oauth findings: %+v", fExpired)
	}

	credOAuth.Auth.ExpiresAt = now.Add(6 * time.Hour).Format(time.RFC3339)
	fSoon := credentialFindings("vlt_01", credOAuth, now, now)
	if len(fSoon) != 1 || fSoon[0].Severity != model.SeverityLow || !strings.Contains(fSoon[0].Title, "expires within 24h") {
		t.Errorf("unexpected expiring-soon findings: %+v", fSoon)
	}

	credOAuth.Auth.ExpiresAt = now.Add(48 * time.Hour).Format(time.RFC3339)
	if fValid := credentialFindings("vlt_01", credOAuth, now, now); len(fValid) != 0 {
		t.Errorf("expected no findings for valid oauth, got %+v", fValid)
	}

	var credStatic VaultCredential
	credStatic.ID = "vcrd_static"
	credStatic.Auth.Type = "static_bearer"
	credStatic.Auth.MCPServerURL = "https://mcp.example.com"
	fStatic := credentialFindings("vlt_01", credStatic, now, now)
	if len(fStatic) != 1 || fStatic[0].Severity != model.SeverityLow || fStatic[0].Kind != findingPosture {
		t.Errorf("unexpected static_bearer findings: %+v", fStatic)
	}
}

func TestFetchVaultsAndCredentialsPaginationP36(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		after := r.URL.Query().Get("after_id")
		switch r.URL.Path {
		case "/v1/vaults":
			if after == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"vlt_1"}],"has_more":true,"last_id":"vlt_1"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"vlt_2"}],"has_more":false,"last_id":"vlt_2"}`))
		case "/v1/vaults/vlt_1/credentials":
			if after == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"vcrd_1","auth":{"type":"static_bearer","mcp_server_url":"https://a.example"}}],"has_more":true,"last_id":"vcrd_1"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"vcrd_2","auth":{"type":"mcp_oauth","mcp_server_url":"https://b.example"}}],"has_more":false,"last_id":"vcrd_2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := p36NewTestClient(srv.URL, 5)
	vaults, err := c.fetchVaults(context.Background())
	if err != nil || len(vaults) != 2 {
		t.Fatalf("fetchVaults got (%d, %v), want (2, nil)", len(vaults), err)
	}
	creds, err := c.fetchCredentials(context.Background(), "vlt_1")
	if err != nil || len(creds) != 2 {
		t.Fatalf("fetchCredentials got (%d, %v), want (2, nil)", len(creds), err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.fetchVaults(ctx); err == nil {
		t.Error("expected error for canceled context in fetchVaults")
	}
	if _, err := c.fetchCredentials(ctx, "vlt_1"); err == nil {
		t.Error("expected error for canceled context in fetchCredentials")
	}
}

func TestMemoryStoreAndVersionMappingP36(t *testing.T) {
	fallback := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

	edge := memoryStoreEdge(MemoryStore{ID: "memstore_1"}, "", fallback)
	if edge.OriginRef != "workspace" || edge.ResourceKind != kindMemoryStore || edge.ResourceRef != "memstore_1" {
		t.Errorf("unexpected memoryStoreEdge: %+v", edge)
	}

	actorTests := []struct {
		v    MemoryVersion
		want string
	}{
		{MemoryVersion{Actor: "user-1", SessionID: "sess_1"}, "user-1"},
		{MemoryVersion{SessionID: "sess_1"}, "session:sess_1"},
		{memoryVersionBy(`{"type":"session_actor","session_id":"sesn_1"}`), "session:sesn_1"},
		{memoryVersionBy(`{"type":"api_actor","api_key_id":"apikey_1"}`), "api_key:apikey_1"},
		{memoryVersionBy(`{"type":"user_actor","user_id":"user_1"}`), "user:user_1"},
		{memoryVersionBy(`{"type":"service_account_actor","service_account_id":"svac_1"}`), "service_account:svac_1"},
		{memoryVersionBy(`null`), "unknown"},
		{MemoryVersion{}, "unknown"},
	}
	for _, tc := range actorTests {
		if got := tc.v.actorRef(); got != tc.want {
			t.Errorf("actorRef(%+v) = %q, want %q", tc.v, got, tc.want)
		}
	}

	// Redacted version (via RedactedAt) uses its own CreatedAt.
	vRedact := MemoryVersion{
		ID:         "memver_1",
		MemoryID:   "mem_1",
		Operation:  "update",
		RedactedAt: "2026-07-09T10:00:00Z",
		CreatedAt:  "2026-07-09T09:00:00Z",
	}
	f, ok := memoryVersionFinding("memstore_1", vRedact, fallback)
	if !ok || f.SubjectKind != kindMemoryVersion || !strings.Contains(f.Title, "redacted") || f.OccurredAt.Equal(fallback) {
		t.Errorf("unexpected redacted finding: ok=%v f=%+v", ok, f)
	}

	// Delete version with empty CreatedAt falls back to fallbackAt.
	vDel := MemoryVersion{ID: "memver_2", MemoryID: "mem_2", Operation: "delete"}
	fDel, ok := memoryVersionFinding("memstore_1", vDel, fallback)
	if !ok || !strings.Contains(fDel.Title, "deleted") || !fDel.OccurredAt.Equal(fallback) {
		t.Errorf("unexpected delete finding: ok=%v f=%+v", ok, fDel)
	}

	// The platform writes the operations as created, modified and deleted.
	if _, ok := memoryVersionFinding("memstore_1", memoryVersionBy(`null`), fallback); !ok {
		t.Error("a deleted version must be reported")
	}

	// Normal create emits no finding.
	if _, ok := memoryVersionFinding("memstore_1", MemoryVersion{ID: "memver_3", Operation: "create"}, fallback); ok {
		t.Error("expected ok=false for normal create memory version")
	}

	// Fetch memory stores & versions via httptest.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/memory_stores":
			_, _ = w.Write([]byte(`{"data":[{"id":"memstore_1","name":"notes"}],"has_more":false}`))
		case "/v1/memory_stores/memstore_1/memory_versions":
			_, _ = w.Write([]byte(`{"data":[{"id":"memver_1","operation":"delete"}],"has_more":false}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := p36NewTestClient(srv.URL, 5)
	stores, err := c.fetchMemoryStores(context.Background())
	if err != nil || len(stores) != 1 || stores[0].ID != "memstore_1" {
		t.Fatalf("fetchMemoryStores got (%+v, %v)", stores, err)
	}
	versions, err := c.fetchMemoryVersions(context.Background(), "memstore_1")
	if err != nil || len(versions) != 1 || versions[0].ID != "memver_1" {
		t.Fatalf("fetchMemoryVersions got (%+v, %v)", versions, err)
	}
}

// memoryVersionBy decodes a version with the documented created_by object.
func memoryVersionBy(createdBy string) MemoryVersion {
	var v MemoryVersion
	if err := json.Unmarshal([]byte(`{"id":"memver_1","operation":"deleted","created_by":`+createdBy+`}`), &v); err != nil {
		panic(err)
	}
	return v
}

func TestSkillsAndOutcomesP36(t *testing.T) {
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

	if _, ok := skillEdge("agent_1", SkillRef{SkillID: "  "}, now); ok {
		t.Error("expected ok=false for blank skill ID")
	}
	se, ok := skillEdge("agent_1", SkillRef{Type: skillTypeCustom, SkillID: "skill_1", Version: "latest"}, now)
	if !ok || se.OriginKind != originAgent || se.ResourceKind != kindSkill || se.Source != model.SignalPolicy {
		t.Errorf("unexpected skillEdge: ok=%v edge=%+v", ok, se)
	}

	skillFindingTests := []struct {
		name   string
		ref    SkillRef
		wantOK bool
	}{
		{"custom latest", SkillRef{Type: skillTypeCustom, SkillID: "s1", Version: skillVersionLatest}, true},
		{"custom unset version", SkillRef{Type: skillTypeCustom, SkillID: "s2", Version: ""}, true},
		{"custom pinned", SkillRef{Type: skillTypeCustom, SkillID: "s3", Version: "v1.2.0"}, false},
		{"anthropic built-in", SkillRef{Type: skillTypeAnthropic, SkillID: "xlsx", Version: "latest"}, false},
	}
	for _, tc := range skillFindingTests {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := skillFinding("agent_1", tc.ref, now)
			if ok != tc.wantOK {
				t.Fatalf("skillFinding ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && (f.Severity != model.SeverityLow || f.Kind != findingPosture) {
				t.Errorf("unexpected skillFinding: %+v", f)
			}
		})
	}

	// fetchAgents pagination
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/agents" {
			_, _ = w.Write([]byte(`{"data":[{"id":"agent_1","name":"helper","skills":[{"type":"custom","skill_id":"s1","version":"latest"}]}],"has_more":false}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c := p36NewTestClient(srv.URL, 5)
	agents, err := c.fetchAgents(context.Background())
	if err != nil || len(agents) != 1 || agents[0].ID != "agent_1" {
		t.Fatalf("fetchAgents got (%+v, %v)", agents, err)
	}

	// outcomeFinding & outcomeVerdict
	outcomeTests := []struct {
		name      string
		ev        OutcomeEvaluation
		wantOK    bool
		wantSev   model.Severity
		wantTitle string
	}{
		{
			name:   "non-terminal empty completed_at",
			ev:     OutcomeEvaluation{OutcomeID: "out_1", Result: "satisfied"},
			wantOK: false,
		},
		{
			name:   "non-terminal running with completed_at",
			ev:     OutcomeEvaluation{OutcomeID: "out_2", Result: "running", CompletedAt: "2026-07-10T11:00:00Z"},
			wantOK: false,
		},
		{
			name:      "failed",
			ev:        OutcomeEvaluation{OutcomeID: "out_3", Result: "failed", Iteration: 2, CompletedAt: "2026-07-10T11:00:00Z"},
			wantOK:    true,
			wantSev:   model.SeverityMedium,
			wantTitle: "failed (rubric does not match the task)",
		},
		{
			name:      "max_iterations_reached",
			ev:        OutcomeEvaluation{OutcomeID: "out_4", Result: "max_iterations_reached", CompletedAt: "bad-timestamp"},
			wantOK:    true,
			wantSev:   model.SeverityLow,
			wantTitle: "reached its iteration budget",
		},
		{
			name:      "interrupted",
			ev:        OutcomeEvaluation{OutcomeID: "", Result: "interrupted", CompletedAt: "2026-07-10T11:00:00Z"},
			wantOK:    true,
			wantSev:   model.SeverityInfo,
			wantTitle: "interrupted",
		},
		{
			name:      "satisfied",
			ev:        OutcomeEvaluation{OutcomeID: "out_5", Result: "satisfied", CompletedAt: "2026-07-10T11:00:00Z"},
			wantOK:    true,
			wantSev:   model.SeverityInfo,
			wantTitle: "satisfied",
		},
		{
			name:      "unknown terminal forward-tolerant",
			ev:        OutcomeEvaluation{OutcomeID: "out_6", Result: "deferred", CompletedAt: "2026-07-10T11:00:00Z"},
			wantOK:    true,
			wantSev:   model.SeverityInfo,
			wantTitle: "completed (deferred)",
		},
	}
	for _, tc := range outcomeTests {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := outcomeFinding("sess_1", tc.ev, now)
			if ok != tc.wantOK {
				t.Fatalf("outcomeFinding ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if f.Severity != tc.wantSev || !strings.Contains(f.Title, tc.wantTitle) {
				t.Errorf("unexpected finding: sev=%v title=%q", f.Severity, f.Title)
			}
			if tc.ev.OutcomeID == "" && f.SubjectRef != "outcome" {
				t.Errorf("blank OutcomeID should default SubjectRef to 'outcome', got %q", f.SubjectRef)
			}
			if tc.ev.CompletedAt == "bad-timestamp" && !f.OccurredAt.Equal(now) {
				t.Errorf("expected fallback timestamp, got %v", f.OccurredAt)
			}
		})
	}
}
