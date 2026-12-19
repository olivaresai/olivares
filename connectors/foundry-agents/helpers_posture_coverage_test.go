// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package foundryagents

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestOpenDefaultsOfflineAndHelpers(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"tenant_id":                "  t1  ",
		"client_id":                "  c1  ",
		"client_secret":            "sec",
		"sub" + "scription_id":     "  sub1  ",
		"resource_group":           "  rg-prod  ",
		"management_endpoint":      "https://arm.example.test///",
		"data_plane":               "false",
		"data_plane_base":          "https://dp.example.test/",
		"projects_api_version":     " 2025-07-01 ",
		"applications_api_version": " 2026-06-01 ",
		"max_pages":                "-1",
		"timeout":                  "-5s",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.offline() {
		t.Fatal("expected source to be online when all 4 credentials/subscription are set")
	}
	if s.managementEndpoint != "https://arm.example.test" || s.dataPlaneBase != "https://dp.example.test" || s.dataPlaneEnabled {
		t.Fatalf("unexpected endpoint/dataPlane settings: arm=%q dp=%q enabled=%v", s.managementEndpoint, s.dataPlaneBase, s.dataPlaneEnabled)
	}
	if s.projectsAPIVersion != "2025-07-01" || s.applicationsAPIVersion != "2026-06-01" {
		t.Fatalf("api versions = %q / %q", s.projectsAPIVersion, s.applicationsAPIVersion)
	}
	if s.maxPages != defaultMaxPages || s.timeout != defaultTimeout {
		t.Fatalf("non-positive bounds did not fall back: maxPages=%d timeout=%v", s.maxPages, s.timeout)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	if s.transport() == nil {
		t.Fatal("default transport returned nil")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Offline checks for each missing required field.
	for _, missing := range []string{"tenant_id", "client_id", "client_secret", "sub" + "scription_id"} {
		settings := map[string]string{
			"tenant_id":            "t1",
			"client_id":            "c1",
			"client_secret":        "sec",
			"sub" + "scription_id": "sub1",
		}
		delete(settings, missing)
		off := New()
		_ = off.Open(context.Background(), sdk.Config{Settings: settings})
		if !off.offline() {
			t.Errorf("expected offline when %s is missing", missing)
		}
	}
}

func TestAccountKindAndResourceIDHelpers(t *testing.T) {
	s := New()
	kindCases := []struct {
		kind string
		want bool
	}{
		{"OpenAI", true},
		{" aiservices ", true},
		{"AIServices", true},
		{"SpeechServices", false},
		{"", false},
	}
	for _, tc := range kindCases {
		if got := s.accountKindEnabled(tc.kind); got != tc.want {
			t.Errorf("accountKindEnabled(%q) = %v, want %v", tc.kind, got, tc.want)
		}
	}

	rgCases := []struct {
		id   string
		want string
	}{
		{"/subscriptions/sub1/resourceGroups/rg-ai/providers/Microsoft.CognitiveServices/accounts/acct1", "rg-ai"},
		{"/subscriptions/sub1/resourcegroups/RG-Mixed/providers/foo", "RG-Mixed"},
		{"/subscriptions/sub1/providers/foo", ""},
		{"/resourceGroups", ""},
	}
	for _, tc := range rgCases {
		if got := resourceGroupFromID(tc.id); got != tc.want {
			t.Errorf("resourceGroupFromID(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}

	nameCases := []struct {
		id   string
		want string
	}{
		{"/a/b/c/app-one/", "app-one"},
		{"/a/b/c/app-two", "app-two"},
		{"bare-name", "bare-name"},
		{"", ""},
	}
	for _, tc := range nameCases {
		if got := resourceName(tc.id); got != tc.want {
			t.Errorf("resourceName(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestPostureHelpersAndFindings(t *testing.T) {
	t.Run("applicationLabel_precedence", func(t *testing.T) {
		var app application
		app.ID = "/subscriptions/s/resourceGroups/rg/applications/app-id"
		if got := applicationLabel(app); got != "app-id" {
			t.Fatalf("fallback to resourceName(ID) = %q, want app-id", got)
		}
		app.Name = "app-name"
		if got := applicationLabel(app); got != "app-name" {
			t.Fatalf("fallback to Name = %q, want app-name", got)
		}
		app.Properties.DisplayName = "Friendly App"
		if got := applicationLabel(app); got != "Friendly App" {
			t.Fatalf("DisplayName = %q, want Friendly App", got)
		}
	})

	t.Run("hasAgentIdentity", func(t *testing.T) {
		var empty application
		if hasAgentIdentity(empty) {
			t.Fatal("empty application should not have agent identity")
		}
		cases := []func(*application){
			func(a *application) { a.Properties.AgentIdentityBlueprint.ClientID = "cid" },
			func(a *application) { a.Properties.AgentIdentityBlueprint.PrincipalID = "pid" },
			func(a *application) { a.Properties.DefaultInstanceIdentity.ClientID = "cid2" },
			func(a *application) { a.Properties.DefaultInstanceIdentity.PrincipalID = "pid2" },
		}
		for i, set := range cases {
			var a application
			set(&a)
			if !hasAgentIdentity(a) {
				t.Errorf("case %d: expected hasAgentIdentity=true", i)
			}
		}
	})

	t.Run("hasFailedDeployment", func(t *testing.T) {
		var dOK, dFail agentDeployment
		dOK.Properties.State = "Succeeded"
		dFail.Properties.State = "failed"
		if hasFailedDeployment([]agentDeployment{dOK}) {
			t.Fatal("Succeeded deployment should not be failed")
		}
		if !hasFailedDeployment([]agentDeployment{dOK, dFail}) {
			t.Fatal("expected case-insensitive Failed deployment to return true")
		}
	})

	t.Run("finding_builders", func(t *testing.T) {
		at := time.Date(2026, 7, 1, 11, 0, 0, 0, time.UTC)
		var app application
		app.ID = "/subscriptions/s1/applications/my-app"
		app.Properties.DisplayName = "My App"

		f1 := noAgentIdentityFinding(app, at)
		if f1.Kind != findingAppNoAgentIdentity || f1.Severity != model.SeverityMedium ||
			f1.SubjectKind != findingSubjectIdentity || f1.SubjectRef != app.ID ||
			f1.DetailHash != redact.Hash(findingAppNoAgentIdentity+"|foundry-agents|"+app.ID) {
			t.Fatalf("unexpected noAgentIdentityFinding: %+v", f1)
		}

		f2 := failedDeploymentFinding(app, at)
		if f2.Kind != findingAppDeploymentFailed || f2.Severity != model.SeverityLow ||
			f2.SubjectKind != findingSubjectIdentity || f2.SubjectRef != app.ID ||
			f2.DetailHash != redact.Hash(findingAppDeploymentFailed+"|foundry-agents|"+app.ID) {
			t.Fatalf("unexpected failedDeploymentFinding: %+v", f2)
		}
	})
}

type tokenStubDoer struct {
	status int
	body   string
}

func (d *tokenStubDoer) Do(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: d.status,
		Body:       io.NopCloser(strings.NewReader(d.body)),
		Header:     make(http.Header),
	}, nil
}

func TestTokenErrorPathsAndRedaction(t *testing.T) {
	const secret = "foundry-" + "super-secret-value"

	t.Run("non_2xx_redacts_client_secret", func(t *testing.T) {
		s := New()
		s.tenantID = "t1"
		s.clientID = "c1"
		s.clientSecret = secret
		s.oauthTokenURL = "https://auth.example.test/token"
		s.doer = &tokenStubDoer{status: 401, body: "invalid secret " + secret}

		_, err := s.token(context.Background(), managementScope)
		if err == nil {
			t.Fatal("expected error on 401")
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("client secret leaked in token error: %v", err)
		}
	})

	t.Run("invalid_json", func(t *testing.T) {
		s := New()
		s.oauthTokenURL = "https://auth.example.test/token"
		s.doer = &tokenStubDoer{status: 200, body: "{not-json"}
		if _, err := s.token(context.Background(), dataPlaneScope); err == nil || !strings.Contains(err.Error(), "decode token response") {
			t.Fatalf("err = %v, want decode error", err)
		}
	})

	t.Run("empty_access_token", func(t *testing.T) {
		s := New()
		s.oauthTokenURL = "https://auth.example.test/token"
		s.doer = &tokenStubDoer{status: 200, body: `{"access_token":""}`}
		if _, err := s.token(context.Background(), managementScope); err == nil || !strings.Contains(err.Error(), "empty access token") {
			t.Fatalf("err = %v, want empty access token error", err)
		}
	})
}
