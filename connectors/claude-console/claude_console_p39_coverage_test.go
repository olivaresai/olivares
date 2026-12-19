// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeconsole

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p39FailSink struct {
	failOn int // 1-indexed emission on which to return err
	err    error
	obs    []model.Observation
}

func (s *p39FailSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	if s.failOn > 0 && len(s.obs) == s.failOn {
		return s.err
	}
	return nil
}

func TestDescriptorMetadataAndFieldsP39(t *testing.T) {
	s := New()
	d := s.Descriptor()

	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version != "0.1.0" {
		t.Fatalf("Descriptor.Version = %q, want 0.1.0", d.Version)
	}
	if d.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor.APIVersion = %q, want %q", d.APIVersion, sdk.APIVersion)
	}
	if d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor.Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor Title/Description must be non-empty: %+v", d)
	}

	wantFields := map[string]struct {
		typ    sdk.ConfigFieldType
		secret bool
		def    string
	}{
		"admin_key":         {typ: sdk.FieldString, secret: true, def: ""},
		"base_url":          {typ: sdk.FieldString, secret: false, def: defaultBaseURL},
		"anthropic_version": {typ: sdk.FieldString, secret: false, def: defaultAnthropicVersion},
		"org_ref":           {typ: sdk.FieldString, secret: false, def: defaultOrgRef},
		"max_pages":         {typ: sdk.FieldInt, secret: false, def: strconv.Itoa(defaultMaxPages)},
	}
	if len(d.ConfigFields) != len(wantFields) {
		t.Fatalf("len(ConfigFields) = %d, want %d", len(d.ConfigFields), len(wantFields))
	}
	for _, f := range d.ConfigFields {
		w, ok := wantFields[f.Key]
		if !ok {
			t.Errorf("unexpected ConfigField key %q", f.Key)
			continue
		}
		if f.Type != w.typ || f.Secret != w.secret || f.Default != w.def {
			t.Errorf("ConfigField %q = %+v, want type=%v secret=%v default=%q", f.Key, f, w.typ, w.secret, w.def)
		}
	}
}

func TestOpenConfigNormalizationAndClientsP39(t *testing.T) {
	cases := []struct {
		name        string
		settings    map[string]string
		wantBase    string
		wantVersion string
		wantOrgRef  string
		wantMax     int
		wantClients bool
	}{
		{
			name:        "empty config keeps defaults and nil clients",
			settings:    nil,
			wantBase:    defaultBaseURL,
			wantVersion: defaultAnthropicVersion,
			wantOrgRef:  defaultOrgRef,
			wantMax:     defaultMaxPages,
			wantClients: false,
		},
		{
			name: "trims base_url trailing slashes and org_ref whitespace",
			settings: map[string]string{
				"base_url":          "https://api.anthropic.test///",
				"anthropic_version": "2024-01-01",
				"org_ref":           "  acme-org  ",
				"max_pages":         "12",
				"admin_key":         "sk-" + "ant-" + "admin01-placeholder",
			},
			wantBase:    "https://api.anthropic.test",
			wantVersion: "2024-01-01",
			wantOrgRef:  "acme-org",
			wantMax:     12,
			wantClients: true,
		},
		{
			name: "non-positive max_pages falls back to default",
			settings: map[string]string{
				"max_pages": "0",
			},
			wantBase:    defaultBaseURL,
			wantVersion: defaultAnthropicVersion,
			wantOrgRef:  defaultOrgRef,
			wantMax:     defaultMaxPages,
			wantClients: false,
		},
		{
			name: "negative max_pages falls back to default",
			settings: map[string]string{
				"max_pages": "-7",
			},
			wantBase:    defaultBaseURL,
			wantVersion: defaultAnthropicVersion,
			wantOrgRef:  defaultOrgRef,
			wantMax:     defaultMaxPages,
			wantClients: false,
		},
		{
			name: "whitespace org_ref keeps default",
			settings: map[string]string{
				"org_ref": "   ",
			},
			wantBase:    defaultBaseURL,
			wantVersion: defaultAnthropicVersion,
			wantOrgRef:  defaultOrgRef,
			wantMax:     defaultMaxPages,
			wantClients: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: tc.settings}); err != nil {
				t.Fatalf("Open() unexpected error: %v", err)
			}
			if s.baseURL != tc.wantBase {
				t.Errorf("baseURL = %q, want %q", s.baseURL, tc.wantBase)
			}
			if s.version != tc.wantVersion {
				t.Errorf("version = %q, want %q", s.version, tc.wantVersion)
			}
			if s.orgRef != tc.wantOrgRef {
				t.Errorf("orgRef = %q, want %q", s.orgRef, tc.wantOrgRef)
			}
			if s.maxPages != tc.wantMax {
				t.Errorf("maxPages = %d, want %d", s.maxPages, tc.wantMax)
			}
			if tc.wantClients {
				if s.client == nil || s.betaClient == nil {
					t.Fatalf("expected non-nil client and betaClient, got client=%v betaClient=%v", s.client, s.betaClient)
				}
				if s.client == s.betaClient {
					t.Fatal("client and betaClient must be distinct instances")
				}
			} else if s.client != nil || s.betaClient != nil {
				t.Fatalf("expected nil clients without admin_key, got client=%v betaClient=%v", s.client, s.betaClient)
			}
		})
	}
}

func TestGatherFindingsDeterministicAndErrorPropagationP39(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	fixed := time.Date(2026, 7, 20, 14, 30, 0, 0, loc)

	s1 := New()
	s1.now = func() time.Time { return fixed }
	if err := s1.Open(context.Background(), sdk.Config{Settings: map[string]string{"org_ref": "org-alpha"}}); err != nil {
		t.Fatalf("Open(org-alpha): %v", err)
	}
	sink1 := &p39FailSink{}
	if err := s1.Gather(context.Background(), sink1); err != nil {
		t.Fatalf("Gather(org-alpha): %v", err)
	}
	if len(sink1.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2", len(sink1.obs))
	}

	f0 := sink1.obs[0].(model.FindingReport)
	f1 := sink1.obs[1].(model.FindingReport)
	if f0.SubjectRef != "org-alpha" || f1.SubjectRef != "org-alpha" {
		t.Errorf("SubjectRef mismatch: %q, %q", f0.SubjectRef, f1.SubjectRef)
	}
	if f0.Severity != model.SeverityMedium || f1.Severity != model.SeverityInfo {
		t.Errorf("severities = (%q, %q), want (%q, %q)", f0.Severity, f1.Severity, model.SeverityMedium, model.SeverityInfo)
	}
	if !f0.OccurredAt.Equal(fixed.UTC()) || f0.OccurredAt.Location() != time.UTC {
		t.Errorf("f0.OccurredAt = %v, want UTC %v", f0.OccurredAt, fixed.UTC())
	}
	if !f1.OccurredAt.Equal(fixed.UTC()) || f1.OccurredAt.Location() != time.UTC {
		t.Errorf("f1.OccurredAt = %v, want UTC %v", f1.OccurredAt, fixed.UTC())
	}
	if f0.DetailHash == "" || f1.DetailHash == "" || f0.DetailHash == f1.DetailHash {
		t.Errorf("DetailHashes should be distinct and non-empty: %q vs %q", f0.DetailHash, f1.DetailHash)
	}

	// Different org_ref produces different DetailHash values.
	s2 := New()
	s2.now = func() time.Time { return fixed }
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"org_ref": "org-beta"}}); err != nil {
		t.Fatalf("Open(org-beta): %v", err)
	}
	sink2 := &p39FailSink{}
	if err := s2.Gather(context.Background(), sink2); err != nil {
		t.Fatalf("Gather(org-beta): %v", err)
	}
	g0 := sink2.obs[0].(model.FindingReport)
	if g0.DetailHash == f0.DetailHash {
		t.Errorf("different org_ref must yield distinct DetailHash: both %q", g0.DetailHash)
	}

	// Sink error on first emission short-circuits before second emission.
	wantErr := errors.New("sink unavailable")
	failFirst := &p39FailSink{failOn: 1, err: wantErr}
	if err := s1.Gather(context.Background(), failFirst); !errors.Is(err, wantErr) {
		t.Fatalf("Gather(failFirst) error = %v, want %v", err, wantErr)
	}
	if len(failFirst.obs) != 1 {
		t.Fatalf("failFirst received %d emissions, want 1", len(failFirst.obs))
	}

	// Sink error on second emission returns error after 2 calls.
	failSecond := &p39FailSink{failOn: 2, err: wantErr}
	if err := s1.Gather(context.Background(), failSecond); !errors.Is(err, wantErr) {
		t.Fatalf("Gather(failSecond) error = %v, want %v", err, wantErr)
	}
	if len(failSecond.obs) != 2 {
		t.Fatalf("failSecond received %d emissions, want 2", len(failSecond.obs))
	}
}

func TestClockFallbackAndCloseP39(t *testing.T) {
	s := New()
	if got := s.clock(); got.IsZero() {
		t.Fatal("clock() with nil now returned zero time")
	}
	fixed := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if got := s.clock(); !got.Equal(fixed) {
		t.Fatalf("clock() = %v, want %v", got, fixed)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close() = %v, want nil", err)
	}
	if !strings.Contains(s.postureFinding().Title, "ce-user-management") {
		t.Fatalf("postureFinding title missing beta note: %q", s.postureFinding().Title)
	}
}
