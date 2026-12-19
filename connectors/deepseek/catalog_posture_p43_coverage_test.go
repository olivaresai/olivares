// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package deepseek

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerFuncP43 func(*http.Request) (*http.Response, error)

func (f doerFuncP43) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type sinkP43 struct {
	obs []model.Observation
}

func (s *sinkP43) Emit(_ context.Context, obs model.Observation) error {
	s.obs = append(s.obs, obs)
	return nil
}

func jsonRespP43(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestExactTariffAndRetirementsP43(t *testing.T) {
	flash, ok := exactTariffFor("deepseek-flash")
	if !ok || flash.deprecated || flash.context != 1_000_000 || flash.maxOutput != 384_000 {
		t.Fatalf("deepseek-flash tariff = (%#v, %v)", flash, ok)
	}
	pro, ok := exactTariffFor("deepseek-v4-pro")
	if !ok || pro.deprecated || len(pro.capabilities) != len(v4Caps) {
		t.Fatalf("deepseek-v4-pro tariff = (%#v, %v)", pro, ok)
	}
	legacyFlash, ok := exactTariffFor("deepseek-v4-flash")
	if !ok || !legacyFlash.deprecated || len(legacyFlash.retirements) != 1 || legacyFlash.retirements[0].ReplacementRef != "deepseek-flash" {
		t.Fatalf("deepseek-v4-flash tariff = (%#v, %v)", legacyFlash, ok)
	}
	if _, ok := exactTariffFor("deepseek-v4-flash-20260701"); ok {
		t.Fatalf("dated snapshot should not match exactTariffFor")
	}

	served := deepseekServedByFlash()
	if len(served) != 1 || served[0].Surface != model.GatewayDirect || served[0].ReplacementRef != "deepseek-flash" {
		t.Fatalf("deepseekServedByFlash = %#v", served)
	}
	ret := deepseekLegacyRetirements()
	if len(ret) != 1 || ret[0].ReplacementRef != "deepseek-v4-flash" || ret[0].RetiresOn != "2026-07-24" {
		t.Fatalf("deepseekLegacyRetirements = %#v", ret)
	}
}

func TestHasPrefixAndDeclaredCatalogModelsP43(t *testing.T) {
	if !hasPrefix("deepseek-chat", "") {
		t.Errorf("empty prefix should match")
	}
	if !hasPrefix("deepseek-chat", "deepseek-chat") {
		t.Errorf("exact string should match")
	}
	if hasPrefix("deep", "deepseek") {
		t.Errorf("shorter string must not match longer prefix")
	}
	if hasPrefix("openai-gpt", "deepseek") {
		t.Errorf("mismatched prefix should not match")
	}

	models := declaredCatalogModels()
	if len(models) != len(declaredModels) {
		t.Fatalf("declaredCatalogModels len = %d, want %d", len(models), len(declaredModels))
	}
	byRef := map[string]modelprovider.Model{}
	for _, m := range models {
		byRef[m.Ref] = m
		if m.ProviderRef != modelprovider.ProviderDeepSeek || m.CapabilitySource != "declared" {
			t.Errorf("model %q metadata unexpected: %#v", m.Ref, m)
		}
	}
	if byRef["deepseek-flash"].Pricing != nil {
		t.Errorf("deepseek-flash exact tariff must leave Pricing nil")
	}
	if byRef["deepseek-chat"].Pricing == nil || !byRef["deepseek-chat"].Deprecated {
		t.Errorf("deepseek-chat should have declared pricing and Deprecated=true")
	}
}

func TestSovereigntyCaveatAndBalanceUnavailableFindingP43(t *testing.T) {
	fixed := time.Date(2026, 7, 4, 8, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	sov := s.sovereigntyCaveat()
	if sov.Kind != "posture" || sov.Severity != model.SeverityHigh || sov.SubjectKind != subjectSovereignty || sov.SubjectRef != "hosted_api" {
		t.Fatalf("sovereigntyCaveat = %#v", sov)
	}
	if !sov.OccurredAt.Equal(fixed) || sov.DetailHash == "" {
		t.Fatalf("sovereigntyCaveat timestamp/hash invalid: %#v", sov)
	}

	unavail := s.balanceUnavailableFinding()
	if unavail.Kind != "posture" || unavail.Severity != model.SeverityMedium || unavail.SubjectKind != subjectBalance || unavail.SubjectRef != "account" {
		t.Fatalf("balanceUnavailableFinding = %#v", unavail)
	}
	if !unavail.OccurredAt.Equal(fixed) || unavail.DetailHash == "" {
		t.Fatalf("balanceUnavailableFinding timestamp/hash invalid: %#v", unavail)
	}
}

func TestGatherBalanceAndFetchModelsP43(t *testing.T) {
	fixed := time.Date(2026, 7, 4, 9, 0, 0, 0, time.UTC)

	t.Run("gatherBalance available, exhausted, 403 unavailable, and 500 error", func(t *testing.T) {
		cases := []struct {
			name     string
			status   int
			body     string
			wantErr  bool
			wantSev  model.Severity
			wantSubj string
		}{
			{
				name:     "available",
				status:   http.StatusOK,
				body:     `{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"12.50","granted_balance":"2.50","topped_up_balance":"10.00"}]}`,
				wantSev:  model.SeverityInfo,
				wantSubj: subjectBalance,
			},
			{
				name:     "exhausted",
				status:   http.StatusOK,
				body:     `{"is_available":false,"balance_infos":[]}`,
				wantSev:  model.SeverityLow,
				wantSubj: subjectBalance,
			},
			{
				name:     "forbidden",
				status:   http.StatusForbidden,
				body:     `{"error":"forbidden"}`,
				wantSev:  model.SeverityMedium,
				wantSubj: subjectBalance,
			},
			{
				name:    "server-error",
				status:  http.StatusInternalServerError,
				body:    `{"error":"boom"}`,
				wantErr: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s := New()
				s.now = func() time.Time { return fixed }
				s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
					return jsonRespP43(tc.status, tc.body), nil
				})
				if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "ds-key-p43"}}); err != nil {
					t.Fatalf("Open: %v", err)
				}
				sink := &sinkP43{}
				err := s.gatherBalance(context.Background(), sink)
				if tc.wantErr {
					if err == nil {
						t.Fatalf("expected error, got nil")
					}
					return
				}
				if err != nil {
					t.Fatalf("gatherBalance: %v", err)
				}
				if len(sink.obs) != 1 {
					t.Fatalf("emitted %d obs, want 1", len(sink.obs))
				}
				f := sink.obs[0].(model.FindingReport)
				if f.Severity != tc.wantSev || f.SubjectKind != tc.wantSubj {
					t.Fatalf("finding = %#v, want sev=%v subj=%q", f, tc.wantSev, tc.wantSubj)
				}
			})
		}
	})

	t.Run("fetchModels skips empty id and enriches exact vs prefix vs unknown", func(t *testing.T) {
		s := New()
		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `{"object":"list","data":[{"id":""},{"id":"deepseek-flash","created":1700000000},{"id":"deepseek-chat-20260601","created":0},{"id":"deepseek-experimental","created":1700000001}]}`), nil
		})
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "ds-key-p43"}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		models, err := s.fetchModels(context.Background())
		if err != nil {
			t.Fatalf("fetchModels: %v", err)
		}
		if len(models) != 3 {
			t.Fatalf("got %d models, want 3", len(models))
		}
		if models[0].Ref != "deepseek-flash" || models[0].Pricing != nil || models[0].ContextWindow != 1_000_000 {
			t.Fatalf("models[0] = %#v", models[0])
		}
		if models[1].Ref != "deepseek-chat-20260601" || models[1].Pricing == nil || !models[1].Deprecated {
			t.Fatalf("models[1] = %#v", models[1])
		}
		if models[2].Ref != "deepseek-experimental" || models[2].Pricing != nil || len(models[2].Capabilities) != 0 {
			t.Fatalf("models[2] = %#v", models[2])
		}
	})
}
