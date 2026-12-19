// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package teams

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/connectors/internal/delivery"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type teamsCoverageDoer struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (d teamsCoverageDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

func TestTeamsCoverageContainerStyle(t *testing.T) {
	cases := []struct {
		sev  model.Severity
		want string
	}{
		{model.SeverityCritical, "attention"},
		{model.SeverityHigh, "attention"},
		{model.SeverityMedium, "warning"},
		{model.SeverityLow, "good"},
		{model.SeverityInfo, "good"},
		{"", "good"},
	}
	for _, tc := range cases {
		if got := containerStyle(tc.sev); got != tc.want {
			t.Errorf("containerStyle(%q) = %q, want %q", tc.sev, got, tc.want)
		}
	}
}

func TestTeamsCoverageFactSetAndActions(t *testing.T) {
	n := sdk.Notification{
		Severity: model.SeverityHigh,
		Tenant:   "acme",
		Fields: map[string]string{
			"z_key":         "z",
			"a_key":         "a",
			fieldApproveURL: "https://console.example/approve",
			fieldDenyURL:    "https://console.example/deny",
			fieldURL:        "https://console.example/open",
		},
	}

	facts := factSet(n)
	if len(facts) != 4 {
		t.Fatalf("expected 4 facts (a_key, z_key, severity, tenant), got %+v", facts)
	}
	if facts[0]["title"] != "a_key" || facts[1]["title"] != "z_key" ||
		facts[2]["title"] != "severity" || facts[3]["title"] != "tenant" {
		t.Fatalf("unexpected fact ordering: %+v", facts)
	}

	acts := actions(n)
	if len(acts) != 3 || acts[0].Title != "Approve" || acts[1].Title != "Deny" || acts[2].Title != "Open" {
		t.Fatalf("unexpected actions: %+v", acts)
	}
}

func TestTeamsCoverageUniversalActionVersionAndParse(t *testing.T) {
	vCases := []struct {
		in   string
		want string
	}{
		{"", "1.4"},
		{"   ", "1.4"},
		{"1.0", "1.4"},
		{"1.3", "1.4"},
		{"bad", "1.4"},
		{"1.bad", "1.4"},
		{"1.4", "1.4"},
		{"1.5", "1.5"},
		{"1.10", "1.10"},
		{"2", "2"},
		{"2.0", "2.0"},
	}
	for _, tc := range vCases {
		if got := universalActionVersion(tc.in); got != tc.want {
			t.Errorf("universalActionVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	maj, min, ok := parseVersion(" 2 . 3 ")
	if !ok || maj != 2 || min != 3 {
		t.Fatalf("parseVersion(\" 2 . 3 \") = (%d, %d, %v)", maj, min, ok)
	}
	if _, _, ok := parseVersion("x.1"); ok {
		t.Fatal("expected invalid major to fail")
	}
	if _, _, ok := parseVersion("1.x"); ok {
		t.Fatal("expected invalid minor to fail")
	}
}

func TestTeamsCoverageDecisionDataActionVerbAndClampTitle(t *testing.T) {
	d1 := decisionData(sdk.NotificationAction{ID: "olivares_approve", Value: "olivares_deny:apr-99"})
	if d1["decision"] != "deny" || d1["approval_id"] != "apr-99" {
		t.Fatalf("unexpected packed decisionData: %+v", d1)
	}

	d2 := decisionData(sdk.NotificationAction{ID: "olivares_approve", Value: "apr-42"})
	if d2["decision"] != "approve" || d2["approval_id"] != "apr-42" {
		t.Fatalf("unexpected unpacked decisionData: %+v", d2)
	}

	if d3 := decisionData(sdk.NotificationAction{}); d3 != nil {
		t.Fatalf("expected nil decisionData for empty action, got %+v", d3)
	}

	if got := actionVerb(sdk.NotificationAction{ID: "  approve  "}); got != "approve" {
		t.Fatalf("actionVerb trimmed = %q", got)
	}
	if got := actionVerb(sdk.NotificationAction{}); got != "olivares_decision" {
		t.Fatalf("actionVerb fallback = %q", got)
	}

	long := strings.Repeat("\u00e9", maxActionTitleLen+5)
	if got := clampTitle(long); len([]rune(got)) != maxActionTitleLen {
		t.Fatalf("clampTitle rune len = %d, want %d", len([]rune(got)), maxActionTitleLen)
	}
	if got := clampTitle("short"); got != "short" {
		t.Fatalf("clampTitle short = %q", got)
	}
}

func TestTeamsCoverageExecuteActionsAndRenderActivity(t *testing.T) {
	n := sdk.Notification{
		Title: "Approval required",
		Body:  "Deploy change",
		Actions: []sdk.NotificationAction{
			{Label: "Ignored empty"},
			{Label: "Approve", ID: "olivares_approve", Value: "approve:apr-1"},
		},
	}
	raw, err := RenderActionExecuteActivity(n, "1.2")
	if err != nil {
		t.Fatalf("RenderActionExecuteActivity: %v", err)
	}
	var act botActivity
	if err := json.Unmarshal(raw, &act); err != nil {
		t.Fatalf("unmarshal activity: %v", err)
	}
	if act.Type != activityMessageType || len(act.Attachments) != 1 {
		t.Fatalf("unexpected activity envelope: %+v", act)
	}
	card := act.Attachments[0].Content
	if card.Version != "1.4" || len(card.Actions) != 1 || card.Actions[0].Type != "Action.Execute" {
		t.Fatalf("unexpected executeCard: %+v", card)
	}

	if got := executeActions(sdk.Notification{}); got != nil {
		t.Fatalf("expected nil executeActions for empty actions, got %+v", got)
	}
}

func TestTeamsCoverageVerifyHelpers(t *testing.T) {
	for _, okURL := range []string{
		"https://login.botframework.com/v1/.well-known/openidconfiguration",
		"http://localhost:3978/meta",
		"http://127.0.0.1:3978/meta",
		"http://[::1]:3978/meta",
	} {
		if err := requireSecureURL(okURL); err != nil {
			t.Errorf("requireSecureURL(%q) unexpectedly failed: %v", okURL, err)
		}
	}
	for _, badURL := range []string{
		"http://example.com/meta",
		"ftp://example.com/meta",
		"://bad-url",
	} {
		if err := requireSecureURL(badURL); err == nil {
			t.Errorf("requireSecureURL(%q) unexpectedly succeeded", badURL)
		}
	}

	if got := bearerToken("bearer abc.def"); got != "abc.def" {
		t.Fatalf("bearerToken lowercase = %q", got)
	}
	if got := bearerToken("Basic xyz"); got != "" {
		t.Fatalf("bearerToken Basic = %q, want empty", got)
	}
	if got := bearerToken("short"); got != "" {
		t.Fatalf("bearerToken short = %q, want empty", got)
	}

	extLower := map[string]json.RawMessage{"serviceurl": json.RawMessage(`"https://smba.trafficmanager.net/amer/"`)}
	if got := serviceURLClaim(extLower); got != "https://smba.trafficmanager.net/amer/" {
		t.Fatalf("serviceURLClaim lower = %q", got)
	}
	extCamel := map[string]json.RawMessage{"serviceUrl": json.RawMessage(`"https://smba.trafficmanager.net/emea/"`)}
	if got := serviceURLClaim(extCamel); got != "https://smba.trafficmanager.net/emea/" {
		t.Fatalf("serviceURLClaim camel = %q", got)
	}
	if got := serviceURLClaim(map[string]json.RawMessage{}); got != "" {
		t.Fatalf("serviceURLClaim empty = %q", got)
	}

	if got := activityServiceURL([]byte(`{"serviceUrl":" https://svc.example/ "}`)); got != "https://svc.example/" {
		t.Fatalf("activityServiceURL = %q", got)
	}
	if got := activityServiceURL([]byte("not-json")); got != "" {
		t.Fatalf("activityServiceURL invalid = %q", got)
	}

	if k := keyFromSet(nil, "k1"); k != nil {
		t.Fatalf("keyFromSet(nil) = %v, want nil", k)
	}
	single := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{KeyID: "only"}}}
	if k := keyFromSet(single, "other"); k == nil || k.KeyID != "only" {
		t.Fatalf("single-key fallback failed: %+v", k)
	}
	multi := &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{KeyID: "k1"}, {KeyID: "k2"}}}
	if k := keyFromSet(multi, "k2"); k == nil || k.KeyID != "k2" {
		t.Fatalf("kid match failed: %+v", k)
	}
	if k := keyFromSet(multi, "missing"); k != nil {
		t.Fatalf("expected nil for missing kid in multi-key set, got %+v", k)
	}

	if firstNonEmptyStr("", "b") != "b" || firstNonEmptyStr("a", "b") != "a" {
		t.Fatal("firstNonEmptyStr mismatch")
	}
}

func TestTeamsCoverageNewVerifierAndLifecycle(t *testing.T) {
	if _, err := NewVerifier(VerifierConfig{}); err == nil {
		t.Fatal("expected error for empty AppID")
	}
	if _, err := NewVerifier(VerifierConfig{AppID: "app-1", Issuers: []string{"  "}}); err == nil {
		t.Fatal("expected error for blank issuers")
	}
	if _, err := NewVerifier(VerifierConfig{AppID: "app-1", MetadataURL: "http://example.com/meta"}); err == nil {
		t.Fatal("expected error for insecure metadata URL")
	}
	reqSvc := false
	v, err := NewVerifier(VerifierConfig{AppID: "app-1", RequireServiceURL: &reqSvc})
	if err != nil {
		t.Fatalf("NewVerifier valid: %v", err)
	}
	if v.skew != DefaultClockSkew || v.requireServiceURL || v.doer == nil {
		t.Fatalf("unexpected verifier defaults: skew=%v reqSvc=%v doer=%v", v.skew, v.requireServiceURL, v.doer != nil)
	}

	// Output lifecycle and transport failure (status 0 -> no response from webhook).
	o := New().WithHTTPClient(teamsCoverageDoer{fn: func(_ *http.Request) (*http.Response, error) {
		return nil, errors.New("dial refused")
	}})
	o.opts = delivery.Options{
		MaxAttempts: 1,
	}
	if err := o.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgWebhookURL:  "https://hooks.example.test/secret-path",
		cfgCardVersion: "1.5",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	err = o.Notify(context.Background(), sdk.Notification{Title: "t"})
	if err == nil || !strings.Contains(err.Error(), "no response from webhook") || strings.Contains(err.Error(), "secret-path") {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if err := o.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
