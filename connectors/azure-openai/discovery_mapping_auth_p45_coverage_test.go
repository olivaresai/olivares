// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureopenai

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

type roundTripFuncP45 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP45) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func jsonRespP45(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSubscriptionEnabledAndAccountKindFilterP45(t *testing.T) {
	t.Parallel()

	for _, st := range []string{"", "Enabled", " active ", "WARNED"} {
		if !subscriptionEnabled(st) {
			t.Fatalf("subscriptionEnabled(%q) = false, want true", st)
		}
	}
	for _, st := range []string{"Disabled", "Deleted", "PastDue"} {
		if subscriptionEnabled(st) {
			t.Fatalf("subscriptionEnabled(%q) = true, want false", st)
		}
	}

	src := &Source{cfg: config{accountKinds: []string{"openai", "aiservices"}}}
	if !src.accountKindEnabled(" OpenAI ") || !src.accountKindEnabled("AIServices") {
		t.Fatalf("expected OpenAI and AIServices to match")
	}
	if src.accountKindEnabled("ComputerVision") || src.accountKindEnabled("") {
		t.Fatalf("unexpected accountKindEnabled match")
	}
}

func TestDiscoveryPaginationSubscriptionsAccountsDeploymentsModelsP45(t *testing.T) {
	t.Parallel()

	src := &Source{
		cfg: config{
			tokens:             staticTokenSource{tok: "tok-p45"},
			accountKinds:       []string{"openai", "aiservices"},
			maxPages:           5,
			managementEndpoint: "https://arm.example.test",
			armAPIVersion:      defaultARMAPIVersion,
			subsAPIVersion:     defaultSubsAPIVersion,
		},
		client: &http.Client{
			Transport: roundTripFuncP45(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/subscriptions":
					return jsonRespP45(http.StatusOK,
						`{"value":[{"subscriptionId":"sub-1","state":"Enabled"},{"subscriptionId":"sub-off","state":"Disabled"}],"nextLink":"https://arm.example.test/subscriptions-p2"}`), nil
				case "/subscriptions-p2":
					return jsonRespP45(http.StatusOK,
						`{"value":[{"subscriptionId":"sub-2","state":""},{"subscriptionId":"","state":"Enabled"}]}`), nil
				case "/subscriptions/sub-1/providers/Microsoft.CognitiveServices/accounts":
					return jsonRespP45(http.StatusOK,
						`{"value":[{"id":"/subscriptions/sub-1/rg/oai-1","name":"oai-1","kind":"OpenAI"},{"id":"/subscriptions/sub-1/rg/cv-1","name":"cv-1","kind":"ComputerVision"}]}`), nil
				case "/subscriptions/sub-1/rg/oai-1/deployments":
					return jsonRespP45(http.StatusOK,
						`{"value":[{"name":"dep-1"}],"nextLink":"https://arm.example.test/dep-p2"}`), nil
				case "/dep-p2":
					return jsonRespP45(http.StatusOK, `{"value":[{"name":"dep-2"}]}`), nil
				case "/subscriptions/sub-1/rg/oai-1/models":
					return jsonRespP45(http.StatusOK, `{"value":[{"name":"gpt-5"}]}`), nil
				default:
					return jsonRespP45(http.StatusNotFound, `{}`), nil
				}
			}),
		},
	}

	subs, err := src.resolveSubscriptions(context.Background())
	if err != nil || len(subs) != 2 || subs[0] != "sub-1" || subs[1] != "sub-2" {
		t.Fatalf("resolveSubscriptions = (%v, %v)", subs, err)
	}

	accts, err := src.listAccounts(context.Background(), "sub-1")
	if err != nil || len(accts) != 1 || accts[0].Name != "oai-1" {
		t.Fatalf("listAccounts = (%+v, %v)", accts, err)
	}

	deps, err := src.listDeployments(context.Background(), "/subscriptions/sub-1/rg/oai-1")
	if err != nil || len(deps) != 2 || deps[0].Name != "dep-1" || deps[1].Name != "dep-2" {
		t.Fatalf("listDeployments = (%+v, %v)", deps, err)
	}

	models, err := src.listAccountModels(context.Background(), "/subscriptions/sub-1/rg/oai-1")
	if err != nil || len(models) != 1 || models[0].Name != "gpt-5" {
		t.Fatalf("listAccountModels = (%+v, %v)", models, err)
	}

	// Explicit subscription list bypasses HTTP discovery.
	src.cfg.subscriptions = []string{"explicit-sub"}
	explicit, err := src.resolveSubscriptions(context.Background())
	if err != nil || len(explicit) != 1 || explicit[0] != "explicit-sub" {
		t.Fatalf("explicit resolveSubscriptions = (%v, %v)", explicit, err)
	}
}

func TestCCTokenSourceCachingSkewAndErrorsP45(t *testing.T) {
	t.Parallel()

	// Default URL derivation from tenant when override is empty.
	defTS := newCCTokenSource("tenant-123", "cid", "csec", "", &http.Client{})
	if defTS.tokenURL != loginEndpoint+"/tenant-123/oauth2/v2.0/token" {
		t.Fatalf("default tokenURL = %q", defTS.tokenURL)
	}

	// Short TTL (< 2*tokenSkew) clamps cache lifetime to ttl/2 and caches until expiry.
	calls := 0
	now := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	ts := newCCTokenSource("t", "cid", "top-secret-value", "https://login.example.test/tok", &http.Client{
		Transport: roundTripFuncP45(func(req *http.Request) (*http.Response, error) {
			calls++
			return jsonRespP45(http.StatusOK, `{"access_token":"tok-1","expires_in":40}`), nil
		}),
	})
	ts.now = func() time.Time { return now }

	tok1, err := ts.token(context.Background())
	if err != nil || tok1 != "tok-1" || calls != 1 {
		t.Fatalf("first token = (%q, %v) calls=%d", tok1, err, calls)
	}
	// Within ttl/2 (20s), cached token is returned without another HTTP call.
	now = now.Add(15 * time.Second)
	tok2, err := ts.token(context.Background())
	if err != nil || tok2 != "tok-1" || calls != 1 {
		t.Fatalf("cached token = (%q, %v) calls=%d", tok2, err, calls)
	}
	// Past ttl/2 (20s), mint runs again.
	now = now.Add(10 * time.Second)
	if _, err := ts.token(context.Background()); err != nil || calls != 2 {
		t.Fatalf("refreshed token err=%v calls=%d", err, calls)
	}

	// Non-2xx error must not leak clientSecret.
	tsErr := newCCTokenSource("t", "cid", "ultra-secret-p45", "https://login.example.test/tok", &http.Client{
		Transport: roundTripFuncP45(func(*http.Request) (*http.Response, error) {
			return jsonRespP45(http.StatusUnauthorized, `{"error":"invalid_client"}`), nil
		}),
	})
	_, err = tsErr.token(context.Background())
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "ultra-secret-p45") {
		t.Fatalf("unexpected non-2xx error: %v", err)
	}

	// Missing access_token in 200 response returns error.
	tsEmpty := newCCTokenSource("t", "cid", "sec", "https://login.example.test/tok", &http.Client{
		Transport: roundTripFuncP45(func(*http.Request) (*http.Response, error) {
			return jsonRespP45(http.StatusOK, `{"expires_in":0}`), nil
		}),
	})
	if _, err := tsEmpty.token(context.Background()); err == nil {
		t.Fatalf("expected error for missing access_token")
	}
}

func TestHealthFindingRedactionAndFieldsP45(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	rawErr := errors.New("bearer eyJsecret-token")
	f := healthFinding(subjectCost, "tenant\nref", "Cost read failed", rawErr, at)
	if f.Kind != "health" || f.Severity != model.SeverityMedium || f.SubjectKind != subjectCost {
		t.Fatalf("unexpected healthFinding header: %+v", f)
	}
	if f.SubjectRef != redact.Clean("tenant\nref") || f.DetailHash != redact.Hash(rawErr.Error()) || !f.OccurredAt.Equal(at) {
		t.Fatalf("unexpected healthFinding fields: %+v", f)
	}
	if strings.Contains(f.Title, "eyJsecret-token") || strings.Contains(f.DetailHash, "eyJsecret-token") {
		t.Fatalf("secret leaked into healthFinding: %+v", f)
	}
}
