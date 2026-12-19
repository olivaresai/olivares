// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeconsole

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type errOnNthSink struct {
	failAt int
	calls  int
	err    error
}

func (s *errOnNthSink) Emit(_ context.Context, _ model.Observation) error {
	s.calls++
	if s.calls == s.failAt {
		return s.err
	}
	return nil
}

func TestDescriptorAndCloseCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Errorf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Type != sdk.TypeSource {
		t.Errorf("Descriptor.Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if SourceClaudeConsole != "claude-console" {
		t.Errorf("SourceClaudeConsole = %q, want claude-console", SourceClaudeConsole)
	}

	wantKeys := map[string]bool{
		"admin_key":         false,
		"base_url":          false,
		"anthropic_version": false,
		"org_ref":           false,
		"max_pages":         false,
	}
	for _, f := range d.ConfigFields {
		if _, ok := wantKeys[f.Key]; ok {
			wantKeys[f.Key] = true
		}
		if f.Key == "admin_key" && !f.Secret {
			t.Error("admin_key config field must be marked Secret")
		}
	}
	for k, seen := range wantKeys {
		if !seen {
			t.Errorf("Descriptor.ConfigFields missing %q", k)
		}
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenConfigurationTableCoverage(t *testing.T) {
	tests := []struct {
		name           string
		settings       map[string]string
		wantBaseURL    string
		wantVersion    string
		wantOrgRef     string
		wantMaxPages   int
		wantHasClients bool
	}{
		{
			name:           "defaults when empty",
			settings:       map[string]string{},
			wantBaseURL:    defaultBaseURL,
			wantVersion:    defaultAnthropicVersion,
			wantOrgRef:     defaultOrgRef,
			wantMaxPages:   defaultMaxPages,
			wantHasClients: false,
		},
		{
			name: "custom settings and trailing slash trimmed",
			settings: map[string]string{
				"admin_key":         "test-admin-key",
				"base_url":          "https://proxy.example.local///",
				"anthropic_version": "2026-01-01",
				"org_ref":           "  acme-org  ",
				"max_pages":         "12",
			},
			wantBaseURL:    "https://proxy.example.local",
			wantVersion:    "2026-01-01",
			wantOrgRef:     "acme-org",
			wantMaxPages:   12,
			wantHasClients: true,
		},
		{
			name: "zero max_pages falls back to default",
			settings: map[string]string{
				"max_pages": "0",
			},
			wantBaseURL:    defaultBaseURL,
			wantVersion:    defaultAnthropicVersion,
			wantOrgRef:     defaultOrgRef,
			wantMaxPages:   defaultMaxPages,
			wantHasClients: false,
		},
		{
			name: "negative max_pages falls back to default",
			settings: map[string]string{
				"max_pages": "-5",
			},
			wantBaseURL:    defaultBaseURL,
			wantVersion:    defaultAnthropicVersion,
			wantOrgRef:     defaultOrgRef,
			wantMaxPages:   defaultMaxPages,
			wantHasClients: false,
		},
		{
			name: "blank org_ref keeps default",
			settings: map[string]string{
				"org_ref": "   ",
			},
			wantBaseURL:    defaultBaseURL,
			wantVersion:    defaultAnthropicVersion,
			wantOrgRef:     defaultOrgRef,
			wantMaxPages:   defaultMaxPages,
			wantHasClients: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: tc.settings}); err != nil {
				t.Fatalf("Open: %v", err)
			}
			if s.baseURL != tc.wantBaseURL {
				t.Errorf("baseURL = %q, want %q", s.baseURL, tc.wantBaseURL)
			}
			if s.version != tc.wantVersion {
				t.Errorf("version = %q, want %q", s.version, tc.wantVersion)
			}
			if s.orgRef != tc.wantOrgRef {
				t.Errorf("orgRef = %q, want %q", s.orgRef, tc.wantOrgRef)
			}
			if s.maxPages != tc.wantMaxPages {
				t.Errorf("maxPages = %d, want %d", s.maxPages, tc.wantMaxPages)
			}
			hasClients := s.client != nil && s.betaClient != nil
			if hasClients != tc.wantHasClients {
				t.Errorf("hasClients = %v, want %v", hasClients, tc.wantHasClients)
			}
		})
	}
}

func TestGatherSinkErrorsAndTimestampsCoverage(t *testing.T) {
	wantErr := errors.New("sink failure")

	t.Run("first emit error aborts gather", func(t *testing.T) {
		s := New()
		s.now = fixedClock
		sink := &errOnNthSink{failAt: 1, err: wantErr}
		if err := s.Gather(context.Background(), sink); !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
		if sink.calls != 1 {
			t.Errorf("Emit calls = %d, want 1", sink.calls)
		}
	})

	t.Run("second emit error aborts gather", func(t *testing.T) {
		s := New()
		s.now = fixedClock
		sink := &errOnNthSink{failAt: 2, err: wantErr}
		if err := s.Gather(context.Background(), sink); !errors.Is(err, wantErr) {
			t.Fatalf("Gather err = %v, want %v", err, wantErr)
		}
		if sink.calls != 2 {
			t.Errorf("Emit calls = %d, want 2", sink.calls)
		}
	})

	t.Run("findings normalize non-UTC clock to UTC and vary hash by org_ref", func(t *testing.T) {
		loc := time.FixedZone("UTC+2", 2*3600)
		localTime := time.Date(2026, 7, 15, 14, 0, 0, 0, loc)

		s1 := New()
		s1.now = func() time.Time { return localTime }
		_ = s1.Open(context.Background(), sdk.Config{Settings: map[string]string{"org_ref": "org-a"}})
		sink1 := &captureSink{}
		if err := s1.Gather(context.Background(), sink1); err != nil {
			t.Fatal(err)
		}

		s2 := New()
		s2.now = func() time.Time { return localTime }
		_ = s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"org_ref": "org-b"}})
		sink2 := &captureSink{}
		if err := s2.Gather(context.Background(), sink2); err != nil {
			t.Fatal(err)
		}

		f1 := sink1.obs[0].(model.FindingReport)
		f2 := sink2.obs[0].(model.FindingReport)
		g1 := sink1.obs[1].(model.FindingReport)
		if f1.OccurredAt.Location() != time.UTC || !f1.OccurredAt.Equal(localTime.UTC()) {
			t.Errorf("OccurredAt = %v, want UTC %v", f1.OccurredAt, localTime.UTC())
		}
		if f1.SubjectRef != "org-a" || f2.SubjectRef != "org-b" {
			t.Errorf("SubjectRefs = (%q, %q), want (org-a, org-b)", f1.SubjectRef, f2.SubjectRef)
		}
		if f1.DetailHash == f2.DetailHash {
			t.Errorf("DetailHash must differ across org_ref values: both %q", f1.DetailHash)
		}
		if g1.Severity != model.SeverityInfo || g1.DetailHash == "" {
			t.Errorf("unexpected modelAccessGapFinding: %+v", g1)
		}
	})

	t.Run("default clock returns current time", func(t *testing.T) {
		s := New()
		if s.clock().IsZero() {
			t.Fatal("default clock returned zero time")
		}
	})
}
