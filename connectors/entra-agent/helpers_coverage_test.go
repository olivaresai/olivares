// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package entraagent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type errDoerCoverage struct {
	err    error
	status int
	body   string
	gotURL string
}

func (d *errDoerCoverage) Do(req *http.Request) (*http.Response, error) {
	d.gotURL = req.URL.String()
	if d.err != nil {
		return nil, d.err
	}
	return &http.Response{
		StatusCode: d.status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(d.body)),
		Request:    req,
	}, nil
}

func TestEntraAgentLifecycleOfflineAndTokenErrorsCoverage(t *testing.T) {
	s := New()
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close = %v", err)
	}
	if !s.offline() {
		t.Fatal("fresh source should be offline")
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero")
	}
	if s.transport() == nil {
		t.Fatal("default transport returned nil")
	}
	if _, err := s.graphClientFromToken("", nil); err == nil {
		t.Fatal("empty token must error")
	}
	if c, err := s.graphClientFromToken("tok-1", map[string]string{"Prefer": "x"}); err != nil || c == nil {
		t.Fatalf("valid token client = (%v, %v)", c, err)
	}

	// Partial credentials remain offline.
	for _, cfg := range []map[string]string{
		{"tenant_id": "t", "client_id": "c"},
		{"tenant_id": "t", "client_secret": "s"},
		{"client_id": "c", "client_secret": "s"},
	} {
		src := New()
		if err := src.Open(context.Background(), sdk.Config{Settings: cfg}); err != nil {
			t.Fatal(err)
		}
		if !src.offline() {
			t.Errorf("cfg %v should be offline", cfg)
		}
		if err := src.Gather(context.Background(), &collectSink{}); err != nil {
			t.Errorf("offline Gather = %v", err)
		}
	}

	// Default Microsoft login URL + decode error.
	doer := &errDoerCoverage{status: http.StatusOK, body: "{bad-json"}
	s = New()
	s.doer = doer
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id": "tenant-1", "client_id": "cid-1", "client_secret": "sec-1",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.token(context.Background()); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("decode error = %v", err)
	}
	if !strings.Contains(doer.gotURL, "login.microsoftonline.com/tenant-1/oauth2/v2.0/token") {
		t.Fatalf("unexpected default token URL: %q", doer.gotURL)
	}

	// Transport error.
	s.doer = &errDoerCoverage{err: errors.New("network down")}
	if _, err := s.token(context.Background()); err == nil || !strings.Contains(err.Error(), "network down") {
		t.Fatalf("transport error = %v", err)
	}
}

func TestEntraAgentCAPolicyTargetsAgentsCoverage(t *testing.T) {
	var disabled conditionalAccessPolicy
	disabled.State = "disabled"
	disabled.Conditions.Users.IncludeUsers = []string{caAllAgentIDUsers}
	if caPolicyTargetsAgents(disabled) {
		t.Error("disabled policy must not match")
	}

	var allUsers conditionalAccessPolicy
	allUsers.State = "enabled"
	allUsers.Conditions.Users.IncludeUsers = []string{"All"}
	if caPolicyTargetsAgents(allUsers) {
		t.Error("ordinary All users policy must not count as targeting agents")
	}

	var agentUsers conditionalAccessPolicy
	agentUsers.State = "enabled"
	agentUsers.Conditions.Users.IncludeUsers = []string{caAllAgentIDUsers}
	if !caPolicyTargetsAgents(agentUsers) {
		t.Error("AllAgentIdUsers must match")
	}

	var bySP conditionalAccessPolicy
	bySP.State = "enabled"
	bySP.Conditions.ClientApplications.IncludeAgentIDServicePrincipals = []string{"sp-1"}
	if !caPolicyTargetsAgents(bySP) {
		t.Error("IncludeAgentIDServicePrincipals must match")
	}

	var blankFilter conditionalAccessPolicy
	blankFilter.State = "enabled"
	blankFilter.Conditions.ClientApplications.AgentIDServicePrincipalFilter = &agentIDServicePrincipalFilter{Rule: "   "}
	if caPolicyTargetsAgents(blankFilter) {
		t.Error("whitespace-only filter rule must not match")
	}

	var validFilter conditionalAccessPolicy
	validFilter.State = "enabled"
	validFilter.Conditions.ClientApplications.AgentIDServicePrincipalFilter = &agentIDServicePrincipalFilter{Rule: "servicePrincipal.displayName -startsWith 'Agent'"}
	if !caPolicyTargetsAgents(validFilter) {
		t.Error("non-empty filter rule must match")
	}

	var byRisk conditionalAccessPolicy
	byRisk.State = "enabled"
	byRisk.Conditions.AgentIDRiskLevels = []string{"medium"}
	if !caPolicyTargetsAgents(byRisk) {
		t.Error("AgentIDRiskLevels must match")
	}
}

func TestEntraAgentSeverityConfidenceAndToleratedCoverage(t *testing.T) {
	for _, tc := range []struct {
		r    riskyAgent
		want model.Severity
	}{
		{riskyAgent{RiskState: riskyAgentStateConfirmedCompromised, RiskLevel: "low"}, model.SeverityHigh},
		{riskyAgent{RiskState: riskyAgentStateAtRisk, RiskLevel: "high"}, model.SeverityHigh},
		{riskyAgent{RiskState: riskyAgentStateAtRisk, RiskLevel: "medium"}, model.SeverityMedium},
		{riskyAgent{RiskState: riskyAgentStateAtRisk, RiskLevel: "low"}, model.SeverityLow},
		{riskyAgent{RiskState: riskyAgentStateAtRisk, RiskLevel: ""}, model.SeverityLow},
	} {
		if got := riskyAgentSeverity(tc.r); got != tc.want {
			t.Errorf("riskyAgentSeverity(%+v) = %v, want %v", tc.r, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in   string
		want model.Confidence
	}{
		{"agenticAppInstance", model.ConfidenceAttributed},
		{"  AgentIDUser ", model.ConfidenceAttributed},
		{"AgentIdentity", model.ConfidenceAttributed},
		{"unknownFutureValue", model.ConfidenceApproximate},
		{"", model.ConfidenceApproximate},
	} {
		if got := signInConfidence(tc.in); got != tc.want {
			t.Errorf("signInConfidence(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if !toleratedPostureStatus(&httpx.StatusError{Status: http.StatusForbidden}) {
		t.Error("403 must be tolerated")
	}
	if !toleratedPostureStatus(&httpx.StatusError{Status: http.StatusNotFound}) {
		t.Error("404 must be tolerated")
	}
	if toleratedPostureStatus(&httpx.StatusError{Status: http.StatusBadGateway}) {
		t.Error("502 must not be tolerated")
	}
	if toleratedPostureStatus(errors.New("plain")) {
		t.Error("non-StatusError must not be tolerated")
	}
}

func TestEntraAgentFirstUserRefPagingAndErrorsCoverage(t *testing.T) {
	d := newStub(t)
	d.on(http.MethodGet, "/v1.0/servicePrincipals/ag-1/microsoft.graph.agentIdentity/owners",
		`{"@odata.nextLink":"https://graph.microsoft.com/page2","value":[{"@odata.type":"#microsoft.graph.servicePrincipal","id":"sp-1"}]}`)
	d.on(http.MethodGet, "/page2",
		`{"value":[{"@odata.type":"#microsoft.graph.user","id":"user-42"}]}`)

	s := openSource(t, d, nil)
	client, err := s.graphClientFromToken("tok", nil)
	if err != nil {
		t.Fatal(err)
	}
	ref, denied, err := s.firstUserRef(context.Background(), client, "ag-1", "owners")
	if err != nil || denied || ref != "user-42" {
		t.Fatalf("firstUserRef paged = (%q, %v, %v), want (user-42, false, nil)", ref, denied, err)
	}

	// 403 returns denied=true, nil error.
	d2 := newStub(t)
	d2.onStatus(http.MethodGet, "/v1.0/servicePrincipals/ag-2/microsoft.graph.agentIdentity/sponsors", http.StatusForbidden, `{"error":"denied"}`)
	s2 := openSource(t, d2, nil)
	c2, _ := s2.graphClientFromToken("tok", nil)
	ref, denied, err = s2.firstUserRef(context.Background(), c2, "ag-2", "sponsors")
	if err != nil || !denied || ref != "" {
		t.Fatalf("firstUserRef 403 = (%q, %v, %v), want ('', true, nil)", ref, denied, err)
	}

	// 500 returns hard error.
	d3 := newStub(t)
	d3.onStatus(http.MethodGet, "/v1.0/servicePrincipals/ag-3/microsoft.graph.agentIdentity/owners", http.StatusInternalServerError, `{"error":"boom"}`)
	s3 := openSource(t, d3, nil)
	c3, _ := s3.graphClientFromToken("tok", nil)
	if _, _, err := s3.firstUserRef(context.Background(), c3, "ag-3", "owners"); err == nil {
		t.Fatal("firstUserRef 500 must return error")
	}

	// Canceled context returns context.Canceled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s3.firstUserRef(ctx, c3, "ag-3", "owners"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled firstUserRef err = %v", err)
	}
}
