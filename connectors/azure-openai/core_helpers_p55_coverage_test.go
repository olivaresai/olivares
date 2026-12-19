// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureopenai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
)

type roundTripFuncP55 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP55) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type failingTokenSourceP55 struct{ err error }

func (f failingTokenSourceP55) token(context.Context) (string, error) { return "", f.err }

func TestSourceClockTenantRefAndARMURLP55(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	fixed := time.Date(2026, 7, 1, 14, 0, 0, 0, loc)
	src := &Source{
		cfg: config{
			tenantID:           "tenant-123",
			managementEndpoint: "https://management.azure.com///",
		},
		now: func() time.Time { return fixed },
	}
	if got := src.clock(); got.Location() != time.UTC || !got.Equal(fixed) {
		t.Fatalf("clock() = %v (%v), want UTC %v", got, got.Location(), fixed.UTC())
	}
	if got := (&Source{}).clock(); got.Location() != time.UTC {
		t.Fatalf("default clock() location = %v, want UTC", got.Location())
	}

	if got := src.tenantRef(); got != "tenants/tenant-123" {
		t.Fatalf("tenantRef() = %q, want tenants/tenant-123", got)
	}
	if got := (&Source{}).tenantRef(); got != "azure" {
		t.Fatalf("empty tenantRef() = %q, want azure", got)
	}

	if got := (&Source{}).httpClient(); got == nil || got.Timeout != defaultTimeout {
		t.Fatalf("default httpClient() = %+v", got)
	}

	q := url.Values{"api-version": {"2024-10-01"}}
	if got := src.armURL("/subscriptions", q); got != "https://management.azure.com/subscriptions?api-version=2024-10-01" {
		t.Fatalf("armURL with query = %q", got)
	}
	if got := src.armURL("/subscriptions", nil); got != "https://management.azure.com/subscriptions" {
		t.Fatalf("armURL without query = %q", got)
	}

	se := &statusError{method: http.MethodPost, path: "/query", status: http.StatusTooManyRequests}
	if got := se.Error(); got != "azure-openai: POST /query returned status 429" {
		t.Fatalf("statusError.Error() = %q", got)
	}
}

func TestResolveTokenSourceP55(t *testing.T) {
	client := &http.Client{Timeout: time.Second}

	// Empty config -> offline (nil).
	if ts := resolveTokenSource(sdk.Config{}, client); ts != nil {
		t.Fatalf("expected nil tokenSource for empty config, got %T", ts)
	}
	// Static access_token takes precedence over client credentials.
	tsStatic := resolveTokenSource(sdk.Config{Settings: map[string]string{
		cfgAccessToken:  "  tok-static  ",
		cfgTenantID:     "t1",
		cfgClientID:     "c1",
		cfgClientSecret: "s1",
	}}, client)
	st, ok := tsStatic.(staticTokenSource)
	if !ok || st.tok != "tok-static" {
		t.Fatalf("expected trimmed staticTokenSource, got %#v", tsStatic)
	}
	// Client credentials with tenant_id.
	tsCC := resolveTokenSource(sdk.Config{Settings: map[string]string{
		cfgTenantID:     "t1",
		cfgClientID:     "c1",
		cfgClientSecret: "s1",
	}}, client)
	if _, ok := tsCC.(*ccTokenSource); !ok {
		t.Fatalf("expected *ccTokenSource with tenant_id, got %T", tsCC)
	}
	// Client credentials with explicit oauth_token_url and no tenant_id.
	tsOverride := resolveTokenSource(sdk.Config{Settings: map[string]string{
		cfgClientID:      "c1",
		cfgClientSecret:  "s1",
		cfgOAuthTokenURL: "https://auth.example.com/token",
	}}, client)
	if _, ok := tsOverride.(*ccTokenSource); !ok {
		t.Fatalf("expected *ccTokenSource with oauth_token_url, got %T", tsOverride)
	}
	// Partial client credentials -> offline (nil).
	if ts := resolveTokenSource(sdk.Config{Settings: map[string]string{
		cfgTenantID: "t1",
		cfgClientID: "c1",
	}}, client); ts != nil {
		t.Fatalf("expected nil for partial credentials, got %T", ts)
	}
}

func TestAuthorizeAndDoStatusP55(t *testing.T) {
	ctx := context.Background()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://management.azure.com/subscriptions", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	// Offline (nil tokenSource) leaves Authorization unset.
	if err := (&Source{}).authorize(ctx, req); err != nil {
		t.Fatalf("nil authorize error = %v", err)
	}
	if req.Header.Get("Authorization") != "" {
		t.Fatal("expected empty Authorization header when offline")
	}

	// Failing tokenSource propagates error.
	boom := errors.New("token-boom")
	errSrc := &Source{cfg: config{tokens: failingTokenSourceP55{err: boom}}}
	if err := errSrc.authorize(ctx, req); !errors.Is(err, boom) {
		t.Fatalf("expected boom error, got %v", err)
	}

	// Static tokenSource attaches Bearer header.
	okSrc := &Source{cfg: config{tokens: staticTokenSource{tok: "abc123"}}}
	if err := okSrc.authorize(ctx, req); err != nil || req.Header.Get("Authorization") != "Bearer abc123" {
		t.Fatalf("authorize() err=%v header=%q", err, req.Header.Get("Authorization"))
	}

	// In-memory RoundTripper tests for doStatus and do (no sockets).
	makeClient := func(code int, body string) *http.Client {
		return &http.Client{Transport: roundTripFuncP55(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: code,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		})}
	}

	var decoded struct {
		OK bool `json:"ok"`
	}
	s200 := &Source{client: makeClient(http.StatusOK, `{"ok":true}`)}
	if err := s200.do(req, &decoded); err != nil || !decoded.OK {
		t.Fatalf("do(200) err=%v decoded=%+v", err, decoded)
	}

	sBadJSON := &Source{client: makeClient(http.StatusOK, `{bad`)}
	if err := sBadJSON.do(req, &decoded); err == nil {
		t.Fatal("expected decode error for malformed 200 JSON")
	}

	s204 := &Source{client: makeClient(http.StatusNoContent, "")}
	if code, err := s204.doStatus(req, &decoded); err != nil || code != http.StatusNoContent {
		t.Fatalf("doStatus(204) = (%d, %v), want (204, nil)", code, err)
	}
	if err := s204.do(req, &decoded); err == nil {
		t.Fatal("expected do(204) to return statusError because do requires 200")
	}

	s403 := &Source{client: makeClient(http.StatusForbidden, "secret-body-must-not-leak")}
	_, err = s403.doStatus(req, &decoded)
	var se *statusError
	if !errors.As(err, &se) || se.status != http.StatusForbidden || strings.Contains(err.Error(), "secret-body") {
		t.Fatalf("unexpected 403 error: %v", err)
	}
}

func TestCatalogPricingCapabilitiesAndWorkspaceP55(t *testing.T) {
	p := mp(1.25, 5.0, 0.25)
	if p.Currency != "USD" || p.AsOf != pricingAsOf || p.Source != modelprovider.PricingList {
		t.Fatalf("unexpected mp(): %+v", p)
	}

	// Longest-prefix match: gpt-4o-mini must not match gpt-4o.
	mini, ok := pricingFor("  GPT-4O-MINI-2024-07-18 ")
	if !ok || mini.InputPerMTokUSD != 0.15 {
		t.Fatalf("pricingFor(gpt-4o-mini) = (%+v, %v)", mini, ok)
	}
	full, ok := pricingFor("gpt-4o-2024-11-20")
	if !ok || full.InputPerMTokUSD != 2.50 {
		t.Fatalf("pricingFor(gpt-4o) = (%+v, %v)", full, ok)
	}
	if _, ok := pricingFor("unknown-custom-model"); ok {
		t.Fatal("expected false for unknown model")
	}

	// Capabilities routing + defensive copy.
	cAnthropic := capabilitiesFor("Anthropic", "claude-sonnet-4")
	if len(cAnthropic) != len(claudeCaps) {
		t.Fatalf("Anthropic caps len = %d, want %d", len(cAnthropic), len(claudeCaps))
	}
	cReasoning := capabilitiesFor("OpenAI", "o3-mini")
	if len(cReasoning) != len(openAIReasoningCaps) {
		t.Fatalf("reasoning caps len = %d, want %d", len(cReasoning), len(openAIReasoningCaps))
	}
	cChat := capabilitiesFor("OpenAI", "gpt-4o")
	if len(cChat) != len(openAIChatCaps) {
		t.Fatalf("chat caps len = %d, want %d", len(cChat), len(openAIChatCaps))
	}

	ws := workspaceFromAccount(account{ID: "/subs/1/accounts/a1", Name: "a1", Location: "eastus"})
	if ws.ID != "/subs/1/accounts/a1" || ws.Name != "a1" || ws.Geo != "eastus" {
		t.Fatalf("unexpected workspaceFromAccount: %+v", ws)
	}
}
