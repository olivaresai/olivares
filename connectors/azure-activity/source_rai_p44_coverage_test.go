// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureactivity

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type roundTripFuncAzureP44 func(*http.Request) (*http.Response, error)

func (f roundTripFuncAzureP44) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type staticTokenAzureP44 string

func (t staticTokenAzureP44) token(context.Context) (string, error) { return string(t), nil }

type collectSinkAzureP44 struct {
	items []model.Observation
}

func (s *collectSinkAzureP44) Emit(_ context.Context, obs model.Observation) error {
	s.items = append(s.items, obs)
	return nil
}

func TestSubscriptionEnabledAndTenantRefP44(t *testing.T) {
	t.Parallel()

	for _, state := range []string{"", "  ", "Enabled", "ACTIVE", "warned"} {
		if !subscriptionEnabled(state) {
			t.Errorf("expected subscriptionEnabled(%q) = true", state)
		}
	}
	for _, state := range []string{"Disabled", "Deleted", "PastDue"} {
		if subscriptionEnabled(state) {
			t.Errorf("expected subscriptionEnabled(%q) = false", state)
		}
	}

	srcNoTenant := &Source{}
	if got := srcNoTenant.tenantRef(); got != "azure" {
		t.Fatalf("tenantRef empty = %q, want azure", got)
	}
	if hc := srcNoTenant.httpClient(); hc == nil || hc.Timeout != defaultTimeout {
		t.Fatalf("httpClient default fallback unexpected: %+v", hc)
	}

	srcWithTenant := &Source{cfg: config{tenantID: "tid-44"}}
	if got := srcWithTenant.tenantRef(); got != "tenants/tid-44" {
		t.Fatalf("tenantRef = %q, want tenants/tid-44", got)
	}
}

func TestResolveSubscriptionsAndHTTPDoP44(t *testing.T) {
	t.Parallel()

	// Explicit subscriptions short-circuit HTTP.
	srcExplicit := &Source{cfg: config{subscriptions: []string{"sub-1", "sub-2"}}}
	subs, err := srcExplicit.resolveSubscriptions(context.Background())
	if err != nil || !reflect.DeepEqual(subs, []string{"sub-1", "sub-2"}) {
		t.Fatalf("explicit resolveSubscriptions: got (%v, %v)", subs, err)
	}

	// Auto-list follows nextLink and filters disabled / blank IDs.
	hits := 0
	srcAuto := &Source{
		cfg: config{
			tokens:             staticTokenAzureP44("tok-44"),
			managementEndpoint: "https://management.local",
			maxPages:           5,
		},
		client: &http.Client{
			Transport: roundTripFuncAzureP44(func(r *http.Request) (*http.Response, error) {
				hits++
				body := `{"value":[{"subscriptionId":"sub-a","state":"Enabled"},{"subscriptionId":"sub-off","state":"Disabled"},{"subscriptionId":"","state":"Enabled"}],"nextLink":"https://management.local/subscriptions?page=2"}`
				if strings.Contains(r.URL.RawQuery, "page=2") {
					body = `{"value":[{"subscriptionId":"sub-b","state":""}]}`
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
	}
	subs, err = srcAuto.resolveSubscriptions(context.Background())
	if err != nil || hits != 2 || !reflect.DeepEqual(subs, []string{"sub-a", "sub-b"}) {
		t.Fatalf("auto resolveSubscriptions: subs=%v hits=%d err=%v", subs, hits, err)
	}

	// Canceled context returns immediately.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := srcAuto.resolveSubscriptions(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// do() redacts non-200 body and reports JSON decode errors.
	srcErr := &Source{
		client: &http.Client{
			Transport: roundTripFuncAzureP44(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "badjson") {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{not-json`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"secret":"never-leak"}`)),
				}, nil
			}),
		},
	}
	req403, _ := http.NewRequest(http.MethodGet, "https://management.local/subscriptions", nil)
	var out map[string]any
	if err := srcErr.do(req403, &out); err == nil || !strings.Contains(err.Error(), "status 403") || strings.Contains(err.Error(), "never-leak") {
		t.Fatalf("expected redacted 403 error, got %v", err)
	}
	reqBad, _ := http.NewRequest(http.MethodGet, "https://management.local/badjson", nil)
	if err := srcErr.do(reqBad, &out); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error, got %v", err)
	}
}

func TestRAIHelpersAndPolicyFindingsP44(t *testing.T) {
	t.Parallel()

	if !raiCapableKind("OpenAI") || !raiCapableKind(" aiservices ") || raiCapableKind("Speech") || raiCapableKind("") {
		t.Fatal("raiCapableKind check failed")
	}

	var pEmpty raiPolicy
	if got := policyType(pEmpty); got != "unknown" {
		t.Fatalf("policyType empty = %q, want unknown", got)
	}
	pEmpty.Properties.Type = "UserManaged"
	if got := policyType(pEmpty); got != "UserManaged" {
		t.Fatalf("policyType explicit = %q", got)
	}

	for _, name := range []string{"Hate", "SEXUAL", "violence", "Self-harm", "self_harm", "Self harm"} {
		if !isHarmCategory(name) {
			t.Errorf("expected isHarmCategory(%q) = true", name)
		}
	}
	for _, name := range []string{"Jailbreak", "Protected Material", "Profanity", ""} {
		if isHarmCategory(name) {
			t.Errorf("expected isHarmCategory(%q) = false", name)
		}
	}

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	acct := cognitiveAccount{ID: "/subscriptions/s1/resourceGroups/rg/providers/Microsoft.CognitiveServices/accounts/aoai1", Name: "aoai1", Kind: "OpenAI"}

	// Disabled harm category -> Medium.
	var pDisabled raiPolicy
	pDisabled.Name = "custom-weak"
	pDisabled.Properties.Type = "UserManaged"
	pDisabled.Properties.ContentFilters = []raiContentFilter{
		{Name: "Hate", Enabled: false, Blocking: false, Source: "Prompt"},
		{Name: "Jailbreak", Enabled: false, Blocking: false, Source: "Prompt"},
	}
	fDis := raiPolicyFinding(acct, pDisabled, at)
	if fDis.Severity != model.SeverityMedium || !strings.Contains(fDis.Title, "Hate/Prompt") || strings.Contains(fDis.Title, "Jailbreak") {
		t.Fatalf("unexpected disabled policy finding: %+v", fDis)
	}

	// Annotate-only harm category -> Low.
	var pAnnot raiPolicy
	pAnnot.Name = "custom-annot"
	pAnnot.Properties.ContentFilters = []raiContentFilter{
		{Name: "Self-harm", Enabled: true, Blocking: false, Source: "Completion"},
	}
	fAnnot := raiPolicyFinding(acct, pAnnot, at)
	if fAnnot.Severity != model.SeverityLow || !strings.Contains(fAnnot.Title, "annotate-only") {
		t.Fatalf("unexpected annotate-only finding: %+v", fAnnot)
	}

	// All blocking -> Info.
	var pStrong raiPolicy
	pStrong.Name = "custom-strong"
	pStrong.Properties.ContentFilters = []raiContentFilter{
		{Name: "Violence", Enabled: true, Blocking: true, Source: "Prompt"},
	}
	fStrong := raiPolicyFinding(acct, pStrong, at)
	if fStrong.Severity != model.SeverityInfo || !strings.Contains(fStrong.Title, "active") {
		t.Fatalf("unexpected strong policy finding: %+v", fStrong)
	}

	// Deployment findings: default vs explicit policy.
	fDefDep := deploymentFinding(acct, raiDeployment{Name: "gpt-4o"}, at)
	if fDefDep.Severity != model.SeverityInfo || !strings.Contains(fDefDep.Title, "Microsoft.Default") {
		t.Fatalf("unexpected default deployment finding: %+v", fDefDep)
	}
	var expDep raiDeployment
	expDep.Name = "gpt-5"
	expDep.Properties.RaiPolicyName = "custom-strong"
	fExpDep := deploymentFinding(acct, expDep, at)
	if fExpDep.Severity != model.SeverityInfo || !strings.Contains(fExpDep.Title, "custom-strong") {
		t.Fatalf("unexpected explicit deployment finding: %+v", fExpDep)
	}
}

func TestGatherAccountRAIErrorAndTruncationP44(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	acct := cognitiveAccount{ID: "/subscriptions/s1/resourceGroups/rg/providers/Microsoft.CognitiveServices/accounts/aoai1", Name: "aoai1", Kind: "OpenAI"}

	// Policy read failure degrades to Medium unreadable finding.
	srcFail := &Source{
		cfg: config{
			tokens:             staticTokenAzureP44("tok-44"),
			managementEndpoint: "https://management.local",
			raiAPIVersion:      defaultRAIAPIVersion,
			maxPages:           1,
		},
		client: &http.Client{
			Transport: roundTripFuncAzureP44(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{}`)),
				}, nil
			}),
		},
	}
	sinkFail := &collectSinkAzureP44{}
	trunc, err := srcFail.gatherAccountRAI(context.Background(), sinkFail, acct, at)
	if err != nil || trunc || len(sinkFail.items) != 1 {
		t.Fatalf("expected 1 unreadable finding, got trunc=%v err=%v count=%d", trunc, err, len(sinkFail.items))
	}
	if f, ok := sinkFail.items[0].(model.FindingReport); !ok || f.Severity != model.SeverityMedium || !strings.Contains(f.Title, "unreadable") {
		t.Fatalf("unexpected unreadable finding: %#v", sinkFail.items[0])
	}

	// Policies succeed with nextLink (truncated at maxPages=1), deployments fail (non-fatal).
	srcPartial := &Source{
		cfg: config{
			tokens:             staticTokenAzureP44("tok-44"),
			managementEndpoint: "https://management.local",
			raiAPIVersion:      defaultRAIAPIVersion,
			maxPages:           1,
		},
		client: &http.Client{
			Transport: roundTripFuncAzureP44(func(r *http.Request) (*http.Response, error) {
				if strings.Contains(r.URL.Path, "/raiPolicies") {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"value":[{"name":"p1","properties":{"type":"UserManaged"}}],"nextLink":"https://management.local/more"}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusInternalServerError,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{}`)),
				}, nil
			}),
		},
	}
	sinkPartial := &collectSinkAzureP44{}
	trunc, err = srcPartial.gatherAccountRAI(context.Background(), sinkPartial, acct, at)
	if err != nil || !trunc || len(sinkPartial.items) != 1 {
		t.Fatalf("expected trunc=true err=nil 1 policy finding, got trunc=%v err=%v count=%d", trunc, err, len(sinkPartial.items))
	}

	fHonest := srcPartial.contentFilterHonestyFinding(at)
	if fHonest.Severity != model.SeverityInfo || !strings.Contains(fHonest.Title, "inference-time annotations") {
		t.Fatalf("unexpected honesty finding: %+v", fHonest)
	}
}
