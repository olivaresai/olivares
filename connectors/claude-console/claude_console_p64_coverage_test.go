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

type p64FailSink struct {
	failAt int
	calls  int
	err    error
}

func (s *p64FailSink) Emit(_ context.Context, _ model.Observation) error {
	s.calls++
	if s.calls == s.failAt {
		return s.err
	}
	return nil
}

func TestDescriptorMetadataAndConfigFieldsP64(t *testing.T) {
	d := New().Descriptor()
	if d.Name != Name {
		t.Fatalf("Name = %q, want %q", d.Name, Name)
	}
	if d.APIVersion != sdk.APIVersion {
		t.Fatalf("APIVersion = %q, want %q", d.APIVersion, sdk.APIVersion)
	}
	if d.Type != sdk.TypeSource {
		t.Fatalf("Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatal("Descriptor Title and Description must be non-empty")
	}

	fields := make(map[string]sdk.ConfigField, len(d.ConfigFields))
	for _, f := range d.ConfigFields {
		fields[f.Key] = f
	}
	for _, key := range []string{"admin_key", "base_url", "anthropic_version", "org_ref", "max_pages"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing ConfigField %q", key)
		}
	}
	if !fields["admin_key"].Secret {
		t.Error("admin_key field must be marked Secret")
	}
	if fields["base_url"].Default != defaultBaseURL {
		t.Errorf("base_url default = %q, want %q", fields["base_url"].Default, defaultBaseURL)
	}
	if fields["org_ref"].Default != defaultOrgRef {
		t.Errorf("org_ref default = %q, want %q", fields["org_ref"].Default, defaultOrgRef)
	}
}

func TestOpenConfigParsingAndClientInitP64(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"base_url":          "https://api.example.test///",
			"anthropic_version": "2024-01-01",
			"org_ref":           "  acme-org  ",
			"max_pages":         "0",
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://api.example.test" {
		t.Errorf("baseURL = %q, want trailing slashes trimmed", s.baseURL)
	}
	if s.version != "2024-01-01" {
		t.Errorf("version = %q, want 2024-01-01", s.version)
	}
	if s.orgRef != "acme-org" {
		t.Errorf("orgRef = %q, want acme-org", s.orgRef)
	}
	if s.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d when <= 0", s.maxPages, defaultMaxPages)
	}
	if s.client != nil || s.betaClient != nil {
		t.Error("offline Open (no admin_key) must not initialize HTTP clients")
	}

	s2 := New()
	err = s2.Open(context.Background(), sdk.Config{
		Settings: map[string]string{
			"admin_key": "test-" + "admin-key-placeholder",
			"max_pages": "12",
		},
	})
	if err != nil {
		t.Fatalf("Open with admin_key: %v", err)
	}
	if s2.maxPages != 12 {
		t.Errorf("maxPages = %d, want 12", s2.maxPages)
	}
	if s2.client == nil || s2.betaClient == nil {
		t.Error("Open with admin_key must initialize both client and betaClient")
	}
}

func TestGatherPropagatesSinkErrorsP64(t *testing.T) {
	sentinel := errors.New("sink failure")

	s := New()
	s.now = fixedClock
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatal(err)
	}

	sink1 := &p64FailSink{failAt: 1, err: sentinel}
	if err := s.Gather(context.Background(), sink1); !errors.Is(err, sentinel) {
		t.Fatalf("Gather error on first emit = %v, want sentinel", err)
	}
	if sink1.calls != 1 {
		t.Fatalf("sink1 calls = %d, want 1", sink1.calls)
	}

	sink2 := &p64FailSink{failAt: 2, err: sentinel}
	if err := s.Gather(context.Background(), sink2); !errors.Is(err, sentinel) {
		t.Fatalf("Gather error on second emit = %v, want sentinel", err)
	}
	if sink2.calls != 2 {
		t.Fatalf("sink2 calls = %d, want 2", sink2.calls)
	}
}

func TestPostureFindingDetailHashTracksOrgRefAndClockP64(t *testing.T) {
	tz := time.FixedZone("UTC+2", 2*3600)
	localTime := time.Date(2026, 8, 1, 14, 0, 0, 0, tz)

	s1 := New()
	s1.now = func() time.Time { return localTime }
	_ = s1.Open(context.Background(), sdk.Config{Settings: map[string]string{"org_ref": "org-alpha"}})

	s2 := New()
	s2.now = func() time.Time { return localTime }
	_ = s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"org_ref": "org-beta"}})

	p1 := s1.postureFinding()
	p2 := s2.postureFinding()
	if p1.SubjectRef != "org-alpha" || p2.SubjectRef != "org-beta" {
		t.Fatalf("SubjectRefs = %q / %q", p1.SubjectRef, p2.SubjectRef)
	}
	if p1.DetailHash == p2.DetailHash {
		t.Error("postureFinding DetailHash must differ for distinct org_ref values")
	}
	if p1.OccurredAt.Location() != time.UTC || !p1.OccurredAt.Equal(localTime.UTC()) {
		t.Errorf("OccurredAt = %v, want UTC %v", p1.OccurredAt, localTime.UTC())
	}

	g1 := s1.modelAccessGapFinding()
	g2 := s2.modelAccessGapFinding()
	if g1.Severity != model.SeverityInfo {
		t.Errorf("modelAccessGapFinding Severity = %q, want info", g1.Severity)
	}
	if g1.DetailHash == g2.DetailHash {
		t.Error("modelAccessGapFinding DetailHash must differ for distinct org_ref values")
	}
	if err := s1.Close(context.Background()); err != nil {
		t.Errorf("Close returned error: %v", err)
	}
	if New().clock().IsZero() {
		t.Error("default clock must return non-zero time")
	}
}
