// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package glm

import (
	"context"
	"errors"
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

func TestPriceOnAndDatedSnapshotFamilyP43(t *testing.T) {
	p := priceOn("2026-09-27", 1.40, 4.40, 0.26)
	if p.Currency != "USD" || p.AsOf != "2026-09-27" || p.Source != modelprovider.PricingList {
		t.Fatalf("priceOn metadata = %#v", p)
	}
	if p.InputPerMTokUSD != 1.40 || p.OutputPerMTokUSD != 4.40 || p.CacheReadPerMTokUSD != 0.26 {
		t.Fatalf("priceOn values = %#v", p)
	}

	// Valid dated snapshot matches the longest datedSnapshotOnly prefix.
	f, ok, blocked := datedSnapshotFamily(glmFamilies, "glm-5.3-flash-20260927")
	if !ok || blocked || f.prefix != "glm-5.3-flash" {
		t.Fatalf("glm-5.3-flash-20260927 = (%q, ok=%v, blocked=%v)", f.prefix, ok, blocked)
	}
	fDash, ok, blocked := datedSnapshotFamily(glmFamilies, "glm-5.3-2026-09-27")
	if !ok || blocked || fDash.prefix != "glm-5.3" {
		t.Fatalf("glm-5.3-2026-09-27 = (%q, ok=%v, blocked=%v)", fDash.prefix, ok, blocked)
	}
	// Non-date suffix under a datedSnapshotOnly prefix sets blocked=true.
	_, ok, blocked = datedSnapshotFamily(glmFamilies, "glm-5.3-turbo")
	if ok || !blocked {
		t.Fatalf("glm-5.3-turbo = (ok=%v, blocked=%v), want (false, true)", ok, blocked)
	}
	// Non-datedSnapshotOnly prefix is ignored.
	_, ok, blocked = datedSnapshotFamily(glmFamilies, "glm-5.2-20260708")
	if ok || blocked {
		t.Fatalf("glm-5.2-20260708 = (ok=%v, blocked=%v), want (false, false)", ok, blocked)
	}
}

func TestDeclaredCatalogModelsP43(t *testing.T) {
	models := declaredCatalogModels()
	if len(models) != len(declaredModels) {
		t.Fatalf("declaredCatalogModels len = %d, want %d", len(models), len(declaredModels))
	}
	byRef := map[string]modelprovider.Model{}
	for _, m := range models {
		byRef[m.Ref] = m
		if m.ProviderRef != modelprovider.ProviderGLM || m.CapabilitySource != "declared" {
			t.Errorf("model %q metadata unexpected: %#v", m.Ref, m)
		}
	}
	if byRef["glm-4-plus"].Pricing != nil {
		t.Errorf("glm-4-plus must have nil Pricing (unverified USD price)")
	}
	if byRef["glm-4-flashx"].Pricing != nil {
		t.Errorf("glm-4-flashx must have nil Pricing (unverified USD price)")
	}
	if byRef["glm-5.3"].DefaultEffort != "max" || byRef["glm-5.3"].Pricing == nil {
		t.Errorf("glm-5.3 = %#v, want DefaultEffort=max and non-nil pricing", byRef["glm-5.3"])
	}
}

func TestSovereigntyAndEntitlementFindingsP43(t *testing.T) {
	fixed := time.Date(2026, 7, 8, 10, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	sov := s.sovereigntyCaveat()
	if sov.Severity != model.SeverityHigh || sov.SubjectKind != subjectSovereignty || sov.SubjectRef != "hosted_api" || !sov.OccurredAt.Equal(fixed) || sov.DetailHash == "" {
		t.Fatalf("sovereigntyCaveat = %#v", sov)
	}

	valid := s.entitlementValidFinding()
	if valid.Severity != model.SeverityInfo || valid.SubjectKind != subjectEntitlement || valid.SubjectRef != "models" || !valid.OccurredAt.Equal(fixed) {
		t.Fatalf("entitlementValidFinding = %#v", valid)
	}

	unverified := s.entitlementUnverifiedFinding()
	if unverified.Severity != model.SeverityMedium || unverified.SubjectKind != subjectEntitlement || !strings.Contains(unverified.Title, "unverified") {
		t.Fatalf("entitlementUnverifiedFinding = %#v", unverified)
	}

	failed := s.entitlementProbeFailedFinding()
	if failed.Severity != model.SeverityMedium || failed.SubjectKind != subjectEntitlement || !strings.Contains(failed.Title, "degraded") {
		t.Fatalf("entitlementProbeFailedFinding = %#v", failed)
	}
}

func TestGatherEntitlementPathsP43(t *testing.T) {
	fixed := time.Date(2026, 7, 8, 11, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		status    int
		doErr     error
		wantErr   error
		wantSev   model.Severity
		wantTitle string
	}{
		{name: "valid 200", status: http.StatusOK, wantSev: model.SeverityInfo, wantTitle: "valid"},
		{name: "unverified 401", status: http.StatusUnauthorized, wantSev: model.SeverityMedium, wantTitle: "unverified"},
		{name: "unverified 403", status: http.StatusForbidden, wantSev: model.SeverityMedium, wantTitle: "unverified"},
		{name: "degraded 500", status: http.StatusInternalServerError, wantSev: model.SeverityMedium, wantTitle: "degraded"},
		{name: "context canceled", doErr: context.Canceled, wantErr: context.Canceled},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.now = func() time.Time { return fixed }
			s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
				if tc.doErr != nil {
					return nil, tc.doErr
				}
				return jsonRespP43(tc.status, `{}`), nil
			})
			if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"api_key": "glm-key-p43"}}); err != nil {
				t.Fatalf("Open: %v", err)
			}
			sink := &sinkP43{}
			err := s.gatherEntitlement(context.Background(), sink)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if len(sink.obs) != 0 {
					t.Fatalf("emitted %d obs on cancel, want 0", len(sink.obs))
				}
				return
			}
			if err != nil {
				t.Fatalf("gatherEntitlement: %v", err)
			}
			if len(sink.obs) != 1 {
				t.Fatalf("emitted %d obs, want 1", len(sink.obs))
			}
			f := sink.obs[0].(model.FindingReport)
			if f.Severity != tc.wantSev || !strings.Contains(f.Title, tc.wantTitle) {
				t.Fatalf("finding = %#v, want sev=%v title containing %q", f, tc.wantSev, tc.wantTitle)
			}
		})
	}
}
