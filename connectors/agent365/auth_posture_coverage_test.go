// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package agent365

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk/model"
)

type covAgent365Doer func(*http.Request) (*http.Response, error)

func (f covAgent365Doer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type covAgent365Sink struct {
	obs     []model.Observation
	emitErr error
}

func (s *covAgent365Sink) Emit(_ context.Context, o model.Observation) error {
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func covAgent365Resp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCoverage_Agent365TokenAndGraphClient(t *testing.T) {
	var seenURL, seenForm string
	s := New()
	s.tenantID = "tenant-abc"
	s.clientID = "client-1"
	s.clientSecret = "super-secret-value-999"
	s.doer = covAgent365Doer(func(r *http.Request) (*http.Response, error) {
		seenURL = r.URL.String()
		b, _ := io.ReadAll(r.Body)
		seenForm = string(b)
		return covAgent365Resp(http.StatusOK, `{"access_token":"minted-`+`tok-123"}`), nil
	})

	tok, err := s.token(context.Background())
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if tok != "minted-tok-123" {
		t.Errorf("tok = %q", tok)
	}
	if seenURL != "https://login.microsoftonline.com/tenant-abc/oauth2/v2.0/token" {
		t.Errorf("token URL = %q", seenURL)
	}
	if !strings.Contains(seenForm, "grant_type=client_credentials") || !strings.Contains(seenForm, "client_id=client-1") {
		t.Errorf("unexpected form body: %q", seenForm)
	}

	// Error response redacts clientSecret.
	s.oauthTokenURL = "https://auth.example.test/token"
	s.doer = covAgent365Doer(func(r *http.Request) (*http.Response, error) {
		return covAgent365Resp(http.StatusUnauthorized, `{"error":"invalid_client","detail":"super-secret-value-999"}`), nil
	})
	_, err = s.token(context.Background())
	if err == nil || strings.Contains(err.Error(), "super-secret-value-999") {
		t.Errorf("token error must be non-nil and redact clientSecret: %v", err)
	}

	// Empty token rejected by graphClientFromToken.
	if _, err := s.graphClientFromToken(""); err == nil {
		t.Error("empty token must fail graphClientFromToken")
	}

	// Delegated accessToken takes precedence over client credentials.
	s.accessToken = "delegated-tok"
	cl, err := s.graphClient(context.Background())
	if err != nil || cl == nil {
		t.Fatalf("graphClient with delegated token: cl=%v err=%v", cl, err)
	}
}

func TestCoverage_Agent365PostureHelpersAndGather(t *testing.T) {
	now := time.Date(2026, 7, 10, 16, 0, 0, 0, time.UTC)

	if got := packageLabel(copilotPackage{ID: "pkg-1", DisplayName: "Sales Bot"}); got != "Sales Bot" {
		t.Errorf("packageLabel with DisplayName = %q", got)
	}
	if got := packageLabel(copilotPackage{ID: "pkg-1"}); got != "pkg-1" {
		t.Errorf("packageLabel fallback = %q", got)
	}

	bf := blockedDeployedFinding(copilotPackage{ID: "pkg-1", DisplayName: "Blocked Bot"}, deploymentStatusAll, now)
	if bf.Kind != findingBlockedDeployed || bf.Severity != model.SeverityMedium || bf.SubjectRef != "pkg-1" {
		t.Errorf("unexpected blockedDeployedFinding: %+v", bf)
	}
	if bf.DetailHash != redact.Hash(findingBlockedDeployed+"|agent365|pkg-1|all") {
		t.Errorf("blocked DetailHash = %q", bf.DetailHash)
	}

	ef := externalBroadDeploymentFinding(copilotPackage{ID: "pkg-2"}, now)
	if ef.Kind != findingExternalBroadDeployment || ef.Severity != model.SeverityLow || ef.SubjectRef != "pkg-2" {
		t.Errorf("unexpected externalBroadDeploymentFinding: %+v", ef)
	}
	if ef.DetailHash != redact.Hash(findingExternalBroadDeployment+"|agent365|pkg-2") {
		t.Errorf("external DetailHash = %q", ef.DetailHash)
	}

	// Offline Gather is a clean no-op.
	offlineSrc := New()
	offlineSink := &covAgent365Sink{}
	if err := offlineSrc.Gather(context.Background(), offlineSink); err != nil || len(offlineSink.obs) != 0 {
		t.Fatalf("offline Gather: err=%v obs=%d", err, len(offlineSink.obs))
	}

	// Online Gather emits both blocked-deployed and external-broad findings, skipping empty IDs.
	s := New()
	s.accessToken = "delegated-tok"
	s.baseURL = "https://graph.example.test"
	s.now = func() time.Time { return now }
	s.doer = covAgent365Doer(func(r *http.Request) (*http.Response, error) {
		return covAgent365Resp(http.StatusOK, `{
			"value": [
				{"id": "", "isBlocked": true, "deployedTo": "all", "type": "external"},
				{"id": "pkg-blocked", "displayName": "Bad Agent", "isBlocked": true, "deployedTo": "Some", "type": "custom"},
				{"id": "pkg-ext", "displayName": "Shared Agent", "isBlocked": false, "deployedTo": "All", "type": "Shared"},
				{"id": "pkg-clean", "displayName": "Safe Agent", "isBlocked": false, "deployedTo": "none", "type": "external"}
			]
		}`), nil
	})
	sink := &covAgent365Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("expected 2 hygiene findings, got %d: %+v", len(sink.obs), sink.obs)
	}
	f0 := sink.obs[0].(model.FindingReport)
	f1 := sink.obs[1].(model.FindingReport)
	if f0.Kind != findingBlockedDeployed || f0.SubjectRef != "pkg-blocked" {
		t.Errorf("first finding = %+v", f0)
	}
	if f1.Kind != findingExternalBroadDeployment || f1.SubjectRef != "pkg-ext" {
		t.Errorf("second finding = %+v", f1)
	}

	// Sink error propagates from Gather.
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covAgent365Sink{emitErr: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}
}
