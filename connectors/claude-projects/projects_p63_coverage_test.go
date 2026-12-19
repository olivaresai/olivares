// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeprojects

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p63ProjDoer func(*http.Request) (*http.Response, error)

func (f p63ProjDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type p63ProjSink struct {
	obs []model.Observation
	err error
}

func (s *p63ProjSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func p63ProjResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestClaudeProjectsDescriptorOpenAndSanitizeP63(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 7 {
		t.Fatalf("unexpected Descriptor: %+v", desc)
	}

	// Invalid policy JSON fails Open
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"policy": "{bad-json",
	}}); err == nil || !strings.Contains(err.Error(), "invalid policy config") {
		t.Fatalf("Open bad policy JSON = %v", err)
	}

	// Invalid regex pattern fails Open (deny-closed)
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"policy": `{"forbidden_name_patterns":["[unclosed"]}`,
	}}); err == nil || !strings.Contains(err.Error(), "invalid forbidden_name_pattern") {
		t.Fatalf("Open bad regex = %v", err)
	}

	// Valid Open trims base_url, org_id, org_ref and clamps non-positive max_pages
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"organization_id":   " org_123 ",
		"base_url":          "https://api.example.test///",
		"anthropic_version": "2024-06-01",
		"org_ref":           " acme-prod ",
		"max_pages":         "0",
	}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	if src.orgID != "org_123" || src.baseURL != "https://api.example.test" || src.version != "2024-06-01" || src.orgRef != "acme-prod" || src.maxPages != defaultMaxPages {
		t.Fatalf("unexpected parsed config: %+v", src)
	}

	// sanitizeName edge cases
	if got := sanitizeName("   "); got != "(unnamed)" {
		t.Fatalf("sanitizeName(blank) = %q, want (unnamed)", got)
	}
	if got := sanitizeName("  Short Name  "); got != "Short Name" {
		t.Fatalf("sanitizeName(short) = %q", got)
	}
	long := strings.Repeat("a", 95)
	gotLong := sanitizeName(long)
	if !strings.HasSuffix(gotLong, "…") || len([]rune(gotLong)) != 81 {
		t.Fatalf("sanitizeName(long) = %q (runes=%d)", gotLong, len([]rune(gotLong)))
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestClaudeProjectsArtifactClassificationAndLifecycleP63(t *testing.T) {
	cases := []struct {
		in   string
		want ArtifactState
	}{
		{"project.artifact_created", ArtifactCreated},
		{"ARTIFACT_UPDATED", ArtifactCreated},
		{"file_uploaded", ArtifactCreated},
		{"workspace.artifact_shared", ArtifactShared},
		{"file_shared", ArtifactShared},
		{"artifact_archived", ArtifactArchived},
		{"file_deleted", ArtifactArchived},
		{"user_login", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := ClassifyArtifactEvent(tc.in); got != tc.want {
			t.Errorf("ClassifyArtifactEvent(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	sink := &p63ProjSink{}
	ev := ArtifactEvent{
		ArtifactRef: "art_01",
		ProjectRef:  "proj_01",
		EventType:   "artifact_shared",
		State:       ArtifactShared,
	}
	ret := &ArtifactRetentionPolicy{RequireArchiveOnShare: true}
	if err := EmitArtifactLifecycleFinding(context.Background(), sink, ev, ret); err != nil {
		t.Fatalf("EmitArtifactLifecycleFinding: %v", err)
	}
	// Expect: 1 artifact_lifecycle finding + 1 EdgeObservation + 1 policy_violation finding = 3
	if len(sink.obs) != 3 {
		t.Fatalf("len(obs) = %d, want 3", len(sink.obs))
	}
	f0 := sink.obs[0].(model.FindingReport)
	e1 := sink.obs[1].(model.EdgeObservation)
	f2 := sink.obs[2].(model.FindingReport)
	if f0.Kind != "artifact_lifecycle" || e1.ResourceKind != resArtifact || f2.Kind != "policy_violation" || f2.Severity != model.SeverityMedium {
		t.Fatalf("unexpected observations: f0=%+v e1=%+v f2=%+v", f0, e1, f2)
	}

	// Sink error propagates
	wantErr := errors.New("emit failed")
	if err := EmitArtifactLifecycleFinding(context.Background(), &p63ProjSink{err: wantErr}, ev, nil); !errors.Is(err, wantErr) {
		t.Fatalf("EmitArtifactLifecycleFinding sink err = %v, want %v", err, wantErr)
	}
}

func TestClaudeProjectsPolicyParseAndEvaluationP63(t *testing.T) {
	if pol, err := parsePolicy("   "); err != nil || pol != nil {
		t.Fatalf("parsePolicy(blank) = (%v, %v), want (nil, nil)", pol, err)
	}

	pol, err := parsePolicy(`{"forbidden_name_patterns":["^secret-","temp$"],"require_archive_after_days":30}`)
	if err != nil {
		t.Fatalf("parsePolicy(valid): %v", err)
	}

	src := New()
	src.policy = pol
	now := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

	// Active project matching forbidden pattern and older than 30 days triggers 2 findings
	sink := &p63ProjSink{}
	pViol := project{
		ID:        "proj_1",
		Name:      "  Secret-Temp ",
		CreatedAt: "2026-05-01T00:00:00Z",
	}
	if err := src.evaluateProjectPolicy(context.Background(), sink, pViol, now); err != nil {
		t.Fatalf("evaluateProjectPolicy: %v", err)
	}
	// Matches both "^secret-" and "temp$" plus stale > 30d = 3 findings
	if len(sink.obs) != 3 {
		t.Fatalf("len(obs) = %d, want 3", len(sink.obs))
	}
	if sink.obs[0].(model.FindingReport).Severity != model.SeverityHigh || sink.obs[2].(model.FindingReport).Severity != model.SeverityMedium {
		t.Fatalf("unexpected severities: %+v", sink.obs)
	}

	// Archived project skips require_archive_after_days check
	sink2 := &p63ProjSink{}
	pArchived := project{
		ID:         "proj_2",
		Name:       "clean-project",
		CreatedAt:  "2025-01-01T00:00:00Z",
		ArchivedAt: "2026-01-01T00:00:00Z",
	}
	if err := src.evaluateProjectPolicy(context.Background(), sink2, pArchived, now); err != nil || len(sink2.obs) != 0 {
		t.Fatalf("archived project policy = (%v, %d obs), want nil and 0", err, len(sink2.obs))
	}
}

func TestClaudeProjectsOfflineAndMissingOrgIDP63(t *testing.T) {
	src := New()
	src.now = func() time.Time { return time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC) }

	// No api_key -> offline no-op
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	sink := &p63ProjSink{}
	if err := src.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("offline Gather = (%v, %d obs)", err, len(sink.obs))
	}

	// api_key without organization_id -> single Medium posture finding
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key": "sk-" + "ant-" + "admin01-test",
		"org_ref": "org-no-id",
	}}); err != nil {
		t.Fatalf("Open missing org_id: %v", err)
	}
	sink = &p63ProjSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather missing org_id: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("len(obs) = %d, want 1", len(sink.obs))
	}
	f := sink.obs[0].(model.FindingReport)
	if f.Kind != "posture" || f.Severity != model.SeverityMedium || f.SubjectRef != "org-no-id" {
		t.Fatalf("unexpected finding: %+v", f)
	}
}

func TestClaudeProjectsFullGatherPaginationAndRolesP63(t *testing.T) {
	src := New()
	projCalls := 0
	src.SetTestTransport(p63ProjDoer(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/projects"):
			projCalls++
			if projCalls == 1 {
				return p63ProjResp(http.StatusOK, `{"data":[{"id":"","name":"skip"},{"id":"p1","name":"Prod","created_at":"2026-06-20T00:00:00Z"}],"has_more":true,"last_id":"p1"}`), nil
			}
			return p63ProjResp(http.StatusOK, `{"data":[{"id":"p2","name":"Old","created_at":"2026-01-01T00:00:00Z","archived_at":"2026-06-01T00:00:00Z"}],"has_more":false,"last_id":"p2"}`), nil
		case strings.Contains(r.URL.Path, "/p1/members"):
			return p63ProjResp(http.StatusOK, `{"data":[{"user_id":"","role":"admin"},{"user_id":"u_admin","role":"admin"},{"user_id":"u_viewer","role":"viewer"}],"has_more":false}`), nil
		case strings.Contains(r.URL.Path, "/p1/api_keys"):
			return p63ProjResp(http.StatusOK, `{"data":[{"id":"k_active","name":"prod-key","status":"active"},{"id":"k_revoked","name":"old-key","status":"inactive"}],"has_more":false}`), nil
		case strings.Contains(r.URL.Path, "/p2/members"):
			return p63ProjResp(http.StatusOK, `{"data":[],"has_more":false}`), nil
		case strings.Contains(r.URL.Path, "/p2/api_keys"):
			return p63ProjResp(http.StatusOK, `{"data":[],"has_more":false}`), nil
		default:
			return p63ProjResp(http.StatusNotFound, `{}`), nil
		}
	}))

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":         "sk-" + "ant-" + "admin01-test",
		"organization_id": "org_acme",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p63ProjSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if projCalls != 2 {
		t.Fatalf("projCalls = %d, want 2", projCalls)
	}

	var edges []model.EdgeObservation
	var findings []model.FindingReport
	for _, o := range sink.obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			edges = append(edges, v)
		case model.FindingReport:
			findings = append(findings, v)
		}
	}
	// Edges: u_admin (rw), u_viewer (read), k_active (unknown), k_revoked (unknown) = 4
	if len(edges) != 4 {
		t.Fatalf("len(edges) = %d, want 4", len(edges))
	}
	if edges[0].Mode != model.ModeReadWrite || edges[1].Mode != model.ModeRead {
		t.Fatalf("unexpected member edge modes: %+v %+v", edges[0], edges[1])
	}
	// Findings: coverage gap (1) + p1 inventory (1) + k_active inventory (1) + p2 inventory (1) + p2 archived (1) = 5
	if len(findings) != 5 {
		t.Fatalf("len(findings) = %d, want 5", len(findings))
	}
}
