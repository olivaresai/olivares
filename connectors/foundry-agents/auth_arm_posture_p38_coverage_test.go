// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package foundryagents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p38FoundrySink struct {
	findings []model.FindingReport
	failAt   int
	err      error
}

func (s *p38FoundrySink) Emit(_ context.Context, o model.Observation) error {
	next := len(s.findings) + 1
	if s.failAt > 0 && next == s.failAt {
		return s.err
	}
	if f, ok := o.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func p38FoundryClock() time.Time {
	return time.Date(2026, 7, 21, 9, 0, 0, 0, time.UTC)
}

func TestFoundryAgentsOpenNormalizationAndOfflineP38(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id":                " tenant-1 ",
		"client_id":                " client-1 ",
		"client_secret":            "secret-val",
		"subscription_id":          " sub-1 ",
		"resource_group":           " rg-prod ",
		"management_endpoint":      "https://arm.example.test///",
		"data_plane":               "false",
		"data_plane_base":          "https://dp.example.test/",
		"projects_api_version":     "2025-07-01",
		"applications_api_version": "2026-06-01",
		"max_pages":                "-3",
		"timeout":                  "0s",
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.offline() {
		t.Fatal("expected online when all credentials and subscription are set")
	}
	if s.managementEndpoint != "https://arm.example.test" {
		t.Errorf("managementEndpoint = %q", s.managementEndpoint)
	}
	if s.dataPlaneEnabled {
		t.Error("expected dataPlaneEnabled=false")
	}
	if s.dataPlaneBase != "https://dp.example.test" {
		t.Errorf("dataPlaneBase = %q", s.dataPlaneBase)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d", s.maxPages, defaultMaxPages)
	}
	if s.timeout != defaultTimeout {
		t.Errorf("timeout = %v, want default %v", s.timeout, defaultTimeout)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}

	// Missing any required credential puts connector offline.
	offline := New()
	if err := offline.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id": "t1",
		"client_id": "c1",
	}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	if !offline.offline() {
		t.Fatal("expected offline when client_secret and subscription_id are missing")
	}
	sink := &p38FoundrySink{}
	if err := offline.Gather(context.Background(), sink); err != nil || len(sink.findings) != 0 {
		t.Fatalf("offline Gather: err=%v findings=%d", err, len(sink.findings))
	}
}

func TestFoundryAgentsTokenErrorsP38(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantSubstr string
	}{
		{
			name:       "non-2xx redacts client secret",
			status:     http.StatusUnauthorized,
			body:       `{"error":"invalid_client","echo":"super-secret-xyz"}`,
			wantSubstr: "token endpoint status 401",
		},
		{
			name:       "invalid json",
			status:     http.StatusOK,
			body:       `{bad-json`,
			wantSubstr: "decode token response",
		},
		{
			name:       "empty access token",
			status:     http.StatusOK,
			body:       `{"access_token":""}`,
			wantSubstr: "empty access token",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("token method = %s, want POST", r.Method)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"tenant_id":       "t1",
				"client_id":       "c1",
				"client_secret":   "super-secret-xyz",
				"subscription_id": "sub-1",
				"oauth_token_url": srv.URL,
			}}); err != nil {
				t.Fatalf("Open: %v", err)
			}
			_, err := s.token(context.Background(), managementScope)
			if err == nil {
				t.Fatal("expected token error")
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Errorf("err = %q, want substring %q", err.Error(), tc.wantSubstr)
			}
			if strings.Contains(err.Error(), "super-secret-xyz") {
				t.Errorf("error leaked client secret: %q", err.Error())
			}
		})
	}
}

func TestFoundryAgentsGatherARMPaginationAndPostureP38(t *testing.T) {
	var armSrv *httptest.Server
	armSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-arm-tok" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/providers/Microsoft.CognitiveServices/accounts") && r.URL.Query().Get("page") == "":
			_ = json.NewEncoder(w).Encode(armList[account]{
				Value: []account{
					{ID: "/subscriptions/sub-1/resourceGroups/rg-other/providers/Microsoft.CognitiveServices/accounts/acct-skip-rg", Name: "acct-skip-rg", Kind: "AIServices"},
					{ID: "/subscriptions/sub-1/resourceGroups/rg-prod/providers/Microsoft.CognitiveServices/accounts/acct-skip-kind", Name: "acct-skip-kind", Kind: "SpeechServices"},
				},
				NextLink: armSrv.URL + "/subscriptions/sub-1/providers/Microsoft.CognitiveServices/accounts?page=2",
			})
		case strings.HasSuffix(r.URL.Path, "/providers/Microsoft.CognitiveServices/accounts") && r.URL.Query().Get("page") == "2":
			_ = json.NewEncoder(w).Encode(armList[account]{
				Value: []account{
					{ID: "/subscriptions/sub-1/resourceGroups/rg-prod/providers/Microsoft.CognitiveServices/accounts/acct-1", Name: "acct-1", Kind: "OpenAI"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/acct-1/projects"):
			_ = json.NewEncoder(w).Encode(armList[project]{
				Value: []project{
					{ID: "/subscriptions/sub-1/resourceGroups/rg-prod/providers/Microsoft.CognitiveServices/accounts/acct-1/projects/proj-1", Name: "proj-1"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/proj-1/applications"):
			var appNoIdentityFailed, appHealthy application

			appNoIdentityFailed.ID = "/subscriptions/sub-1/resourceGroups/rg-prod/providers/Microsoft.CognitiveServices/accounts/acct-1/projects/proj-1/applications/app-1"
			appNoIdentityFailed.Name = "app-1"
			appNoIdentityFailed.Properties.DisplayName = "Risky App"
			appNoIdentityFailed.Properties.IsEnabled = true

			appHealthy.ID = "/subscriptions/sub-1/resourceGroups/rg-prod/providers/Microsoft.CognitiveServices/accounts/acct-1/projects/proj-1/applications/app-2"
			appHealthy.Name = "app-2"
			appHealthy.Properties.IsEnabled = false // disabled: failed deployment not flagged
			appHealthy.Properties.DefaultInstanceIdentity.PrincipalID = "pid-1"

			_ = json.NewEncoder(w).Encode(armList[application]{
				Value: []application{appNoIdentityFailed, appHealthy},
			})
		case strings.HasSuffix(r.URL.Path, "/app-1/agentDeployments"):
			var d agentDeployment
			d.Name = "dep-1"
			d.Properties.State = "failed"
			_ = json.NewEncoder(w).Encode(armList[agentDeployment]{Value: []agentDeployment{d}})
		case strings.HasSuffix(r.URL.Path, "/app-2/agentDeployments"):
			var d agentDeployment
			d.Name = "dep-2"
			d.Properties.State = "Failed"
			_ = json.NewEncoder(w).Encode(armList[agentDeployment]{Value: []agentDeployment{d}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer armSrv.Close()

	tokSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "test-arm-tok"})
	}))
	defer tokSrv.Close()

	s := New()
	s.now = p38FoundryClock
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id":           "t1",
		"client_id":           "c1",
		"client_secret":       "sec1",
		"subscription_id":     "sub-1",
		"resource_group":      "RG-PROD",
		"oauth_token_url":     tokSrv.URL,
		"management_endpoint": armSrv.URL,
	}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p38FoundrySink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.findings) != 2 {
		t.Fatalf("findings = %d, want 2 (%+v)", len(sink.findings), sink.findings)
	}
	if sink.findings[0].Kind != findingAppNoAgentIdentity || sink.findings[0].Severity != model.SeverityMedium {
		t.Errorf("finding[0] = %+v", sink.findings[0])
	}
	if !strings.Contains(sink.findings[0].Title, "Risky App") {
		t.Errorf("finding[0].Title = %q", sink.findings[0].Title)
	}
	if sink.findings[1].Kind != findingAppDeploymentFailed || sink.findings[1].Severity != model.SeverityLow {
		t.Errorf("finding[1] = %+v", sink.findings[1])
	}

	// Sink error propagation on second finding.
	wantErr := errors.New("sink boom")
	errSink := &p38FoundrySink{failAt: 2, err: wantErr}
	if err := s.Gather(context.Background(), errSink); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}
}

func TestFoundryAgentsHelperFunctionsP38(t *testing.T) {
	if got := resourceGroupFromID("/subscriptions/s/ResourceGroups/MyRG/providers/x"); got != "MyRG" {
		t.Errorf("resourceGroupFromID = %q, want MyRG", got)
	}
	if got := resourceGroupFromID("/subscriptions/s/other/x"); got != "" {
		t.Errorf("resourceGroupFromID(missing) = %q, want empty", got)
	}
	if got := resourceName("/a/b/c/"); got != "c" {
		t.Errorf("resourceName = %q, want c", got)
	}
	if got := resourceName("plain"); got != "plain" {
		t.Errorf("resourceName(plain) = %q, want plain", got)
	}

	var app application
	app.ID = "/a/b/app-from-id"
	if got := applicationLabel(app); got != "app-from-id" {
		t.Errorf("applicationLabel(id fallback) = %q, want app-from-id", got)
	}
	app.Name = "app-name"
	if got := applicationLabel(app); got != "app-name" {
		t.Errorf("applicationLabel(name) = %q, want app-name", got)
	}
	app.Properties.DisplayName = "App Display"
	if got := applicationLabel(app); got != "App Display" {
		t.Errorf("applicationLabel(display) = %q, want App Display", got)
	}
}
