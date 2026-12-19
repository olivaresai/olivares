// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cfmcpportals

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCoverage_CFMCPPortalsDescriptorAndLoadConfig(t *testing.T) {
	d := descriptor()
	if d.Name != Name || d.Version != version || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	var tokenSecret bool
	for _, f := range d.ConfigFields {
		if f.Key == cfgAPIToken && f.Secret && f.Required {
			tokenSecret = true
		}
	}
	if !tokenSecret {
		t.Error("api_token field must be Required and Secret")
	}

	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAccountID: "acct-1"}}); err == nil {
		t.Error("missing api_token must fail")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAPIToken: "tok-1"}}); err == nil {
		t.Error("missing account_id must fail")
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAPIToken:        "tok-1",
		cfgAccountID:       "acct-1",
		cfgApprovedServers: "not-json",
	}}); err == nil {
		t.Error("invalid approved_servers JSON must fail")
	}

	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAPIToken:        "tok-1",
		cfgAccountID:       "acct-1",
		cfgAPIBase:         "https://cf.example.test///",
		cfgTimeout:         "-1s",
		cfgApprovedServers: `[" docs-mcp ", "", "api-mcp"]`,
	}})
	if err != nil {
		t.Fatalf("loadConfig valid: %v", err)
	}
	if c.apiBase != "https://cf.example.test" {
		t.Errorf("apiBase = %q, want trailing slashes trimmed", c.apiBase)
	}
	if c.timeout != defaultTimeout {
		t.Errorf("timeout = %v, want default %v", c.timeout, defaultTimeout)
	}
	if !c.shadowEnabled() || len(c.approvedServers) != 2 {
		t.Errorf("approvedServers = %v, want 2 trimmed entries", c.approvedServers)
	}
	if _, ok := c.approvedServers["docs-mcp"]; !ok {
		t.Error("expected trimmed docs-mcp in approvedServers")
	}

	def, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAPIToken:  "tok-1",
		cfgAccountID: "acct-1",
	}})
	if err != nil {
		t.Fatalf("loadConfig defaults: %v", err)
	}
	if def.apiBase != defaultAPIBase || def.shadowEnabled() {
		t.Errorf("unexpected defaults: base=%q shadow=%v", def.apiBase, def.shadowEnabled())
	}
}

func TestCoverage_CFMCPPortalsMappingAndAPIFault(t *testing.T) {
	at := time.Date(2026, 7, 1, 14, 0, 0, 0, time.UTC)
	edge := inventoryEdge(originAccount, "acct-1", resMCPServer, "docs-mcp", "https://docs.example/mcp", at)
	if edge.OriginKind != originAccount || edge.OriginRef != "acct-1" || edge.ResourceKind != resMCPServer || edge.ResourceRef != "docs-mcp" {
		t.Errorf("unexpected edge: %+v", edge)
	}
	if edge.Mode != model.ModeUnknown || edge.Source != signalCFMCPPortals || edge.Confidence != model.ConfidenceAttributed || !edge.ObservedAt.Equal(at) {
		t.Errorf("unexpected edge provenance: %+v", edge)
	}

	rawErr := errors.New("upstream 503 with secret-tok")
	hf := healthFinding(originAccount, "acct-1", "list failed", rawErr, at)
	if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.DetailHash != redact.Hash(rawErr.Error()) {
		t.Errorf("unexpected healthFinding: %+v", hf)
	}

	f1 := &apiFault{status: 403, errs: []apiError{{Code: 10000, Message: "Authentication error"}}}
	if !strings.Contains(f1.Error(), "10000: Authentication error") {
		t.Errorf("apiFault with errs = %q", f1.Error())
	}
	f2 := &apiFault{status: 502, msg: "bad gateway"}
	if !strings.Contains(f2.Error(), "bad gateway") {
		t.Errorf("apiFault with msg = %q", f2.Error())
	}
	f3 := &apiFault{status: 500}
	if f3.Error() != "cfmcpportals api error (status 500)" {
		t.Errorf("apiFault bare = %q", f3.Error())
	}
}

func TestCoverage_CFMCPPortalsDetectShadowMCPs(t *testing.T) {
	at := time.Date(2026, 7, 1, 14, 0, 0, 0, time.UTC)
	servers := []mcpServer{
		{ID: "1", Name: "zebra-mcp", URL: "https://z.example/mcp"},
		{ID: "2", Name: "docs-mcp", URL: "https://docs.example/mcp"},
		{ID: "3", Name: "   ", URL: "https://blank.example/mcp"},
		{ID: "4", Name: "alpha-mcp", URL: "https://a.example/mcp"},
	}

	// Empty approved set disables shadow detection.
	if got := detectShadowMCPs(servers, nil, "acct-1", at); got != nil {
		t.Fatalf("empty approved set must return nil, got %+v", got)
	}

	approved := map[string]struct{}{"docs-mcp": {}}
	got := detectShadowMCPs(servers, approved, "acct-1", at)
	if len(got) != 2 {
		t.Fatalf("expected 2 shadow findings, got %d: %+v", len(got), got)
	}
	// Output must be sorted deterministically by name.
	if got[0].SubjectRef != "alpha-mcp" || got[1].SubjectRef != "zebra-mcp" {
		t.Errorf("unexpected order: %q, %q", got[0].SubjectRef, got[1].SubjectRef)
	}
	if got[0].Kind != "shadow_mcp" || got[0].Severity != model.SeverityHigh || got[0].SubjectKind != resMCPServer {
		t.Errorf("unexpected finding metadata: %+v", got[0])
	}
	if got[0].DetailHash != redact.Hash("alpha-mcp|https://a.example/mcp") {
		t.Errorf("DetailHash = %q", got[0].DetailHash)
	}
}
