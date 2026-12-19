// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeprojects

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type p34Sink struct {
	obs      []model.Observation
	failAt   int // 1-based emit index to fail on; 0 = never fail
	emitErr  error
	emitSeen int
}

func (s *p34Sink) Emit(_ context.Context, o model.Observation) error {
	s.emitSeen++
	if s.failAt > 0 && s.emitSeen == s.failAt {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestClassifyArtifactEventP34(t *testing.T) {
	t.Parallel()

	cases := []struct {
		activity string
		want     ArtifactState
	}{
		{activity: "artifact_created", want: ArtifactCreated},
		{activity: "project.ARTIFACT_SHARED.v1", want: ArtifactShared},
		{activity: "  artifact_archived  ", want: ArtifactArchived},
		{activity: "artifact_updated", want: ArtifactCreated},
		{activity: "project_file_uploaded", want: ArtifactCreated},
		{activity: "file_shared_externally", want: ArtifactShared},
		{activity: "file_deleted", want: ArtifactArchived},
		{activity: "member_invited", want: ""},
		{activity: "", want: ""},
	}

	for _, tc := range cases {
		if got := ClassifyArtifactEvent(tc.activity); got != tc.want {
			t.Errorf("ClassifyArtifactEvent(%q) = %q, want %q", tc.activity, got, tc.want)
		}
	}
}

func TestEmitArtifactLifecycleFindingP34(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)

	// Nil retention policy emits 1 FindingReport + 1 EdgeObservation.
	sink := &p34Sink{}
	ev := ArtifactEvent{
		ArtifactRef: "art-1",
		ProjectRef:  "proj-1",
		EventType:   "artifact_created",
		State:       ArtifactCreated,
		OccurredAt:  at,
	}
	if err := EmitArtifactLifecycleFinding(context.Background(), sink, ev, nil); err != nil {
		t.Fatalf("EmitArtifactLifecycleFinding(nil retention) error: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != "artifact_lifecycle" || f.SubjectKind != resArtifact || !f.OccurredAt.Equal(at) {
		t.Errorf("first observation = %#v", sink.obs[0])
	}
	edge, ok := sink.obs[1].(model.EdgeObservation)
	if !ok || edge.OriginKind != resProject || edge.ResourceKind != resArtifact || edge.ToolRef != string(ArtifactCreated) {
		t.Errorf("second observation = %#v", sink.obs[1])
	}

	// Zero OccurredAt defaults to non-zero UTC time; RequireArchiveOnShare triggers policy_violation on ArtifactShared.
	sink2 := &p34Sink{}
	sharedEv := ArtifactEvent{
		ArtifactRef: "art-2",
		ProjectRef:  "proj-2",
		EventType:   "artifact_shared",
		State:       ArtifactShared,
	}
	ret := &ArtifactRetentionPolicy{RequireArchiveOnShare: true}
	if err := EmitArtifactLifecycleFinding(context.Background(), sink2, sharedEv, ret); err != nil {
		t.Fatalf("EmitArtifactLifecycleFinding(shared) error: %v", err)
	}
	if len(sink2.obs) != 3 {
		t.Fatalf("len(obs) = %d, want 3", len(sink2.obs))
	}
	pv, ok := sink2.obs[2].(model.FindingReport)
	if !ok || pv.Kind != "policy_violation" || pv.Severity != model.SeverityMedium || pv.OccurredAt.IsZero() {
		t.Errorf("policy violation finding = %#v", sink2.obs[2])
	}

	// RequireArchiveOnShare does NOT fire for non-shared states.
	sink3 := &p34Sink{}
	if err := EmitArtifactLifecycleFinding(context.Background(), sink3, ev, ret); err != nil {
		t.Fatalf("EmitArtifactLifecycleFinding(created with ret) error: %v", err)
	}
	if len(sink3.obs) != 2 {
		t.Fatalf("len(obs) = %d, want 2", len(sink3.obs))
	}

	// Error propagation at emit 1, 2, and 3.
	wantErr := errors.New("sink unavailable")
	for _, step := range []int{1, 2, 3} {
		errSink := &p34Sink{failAt: step, emitErr: wantErr}
		if err := EmitArtifactLifecycleFinding(context.Background(), errSink, sharedEv, ret); !errors.Is(err, wantErr) {
			t.Errorf("step %d error = %v, want %v", step, err, wantErr)
		}
	}
}

func TestParsePolicyAndEvaluateP34(t *testing.T) {
	t.Parallel()

	// Empty policy -> nil, nil.
	if pc, err := parsePolicy("   "); err != nil || pc != nil {
		t.Fatalf("parsePolicy(empty) = (%+v, %v), want (nil, nil)", pc, err)
	}
	// Invalid JSON -> error.
	if _, err := parsePolicy("{bad"); err == nil || !strings.Contains(err.Error(), "invalid JSON") {
		t.Errorf("parsePolicy(invalid JSON) err = %v", err)
	}
	// Invalid regex -> error (deny-closed).
	if _, err := parsePolicy(`{"forbidden_name_patterns":["[unclosed"]}`); err == nil || !strings.Contains(err.Error(), "invalid forbidden_name_pattern") {
		t.Errorf("parsePolicy(invalid regex) err = %v", err)
	}

	// Valid policy.
	pc, err := parsePolicy(`{"forbidden_name_patterns":["^secret-","prod"],"require_archive_after_days":30}`)
	if err != nil || pc == nil || len(pc.compiledPatterns) != 2 {
		t.Fatalf("parsePolicy(valid) = (%+v, %v)", pc, err)
	}

	now := time.Date(2026, 7, 3, 0, 0, 0, 0, time.UTC)

	// Nil policy is a no-op.
	srcNil := New()
	sinkNil := &p34Sink{}
	if err := srcNil.evaluateProjectPolicy(context.Background(), sinkNil, project{ID: "p1", Name: "secret-prod"}, now); err != nil || len(sinkNil.obs) != 0 {
		t.Fatalf("nil policy evaluation = (%d obs, %v)", len(sinkNil.obs), err)
	}

	// Project matching both forbidden patterns AND exceeding archive age -> 3 findings.
	src := New()
	src.policy = pc
	sink := &p34Sink{}
	staleProj := project{
		ID:        "proj-stale",
		Name:      "  Secret-Prod-Workspace ",
		CreatedAt: now.Add(-45 * 24 * time.Hour).Format(time.RFC3339),
	}
	if err := src.evaluateProjectPolicy(context.Background(), sink, staleProj, now); err != nil {
		t.Fatalf("evaluateProjectPolicy(stale) error: %v", err)
	}
	if len(sink.obs) != 3 {
		t.Fatalf("len(obs) = %d, want 3", len(sink.obs))
	}

	// Already archived project does not trigger archive-after-days finding.
	sinkArchived := &p34Sink{}
	archivedProj := project{
		ID:         "proj-arch",
		Name:       "clean-workspace",
		CreatedAt:  now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
		ArchivedAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
	}
	if err := src.evaluateProjectPolicy(context.Background(), sinkArchived, archivedProj, now); err != nil {
		t.Fatalf("evaluateProjectPolicy(archived) error: %v", err)
	}
	if len(sinkArchived.obs) != 0 {
		t.Errorf("archived project emitted %d findings, want 0", len(sinkArchived.obs))
	}

	// Fresh project and unparseable CreatedAt emit 0 findings.
	sinkFresh := &p34Sink{}
	for _, p := range []project{
		{ID: "p-fresh", Name: "clean", CreatedAt: now.Add(-5 * 24 * time.Hour).Format(time.RFC3339)},
		{ID: "p-badtime", Name: "clean", CreatedAt: "not-a-timestamp"},
	} {
		if err := src.evaluateProjectPolicy(context.Background(), sinkFresh, p, now); err != nil {
			t.Fatalf("evaluateProjectPolicy(%s) error: %v", p.ID, err)
		}
	}
	if len(sinkFresh.obs) != 0 {
		t.Errorf("fresh/badtime emitted %d findings, want 0", len(sinkFresh.obs))
	}

	// Sink error propagation on pattern violation and stale violation.
	wantErr := errors.New("emit failed")
	if err := src.evaluateProjectPolicy(context.Background(), &p34Sink{failAt: 1, emitErr: wantErr}, staleProj, now); !errors.Is(err, wantErr) {
		t.Errorf("pattern emit error = %v, want %v", err, wantErr)
	}
	if err := src.evaluateProjectPolicy(context.Background(), &p34Sink{failAt: 1, emitErr: wantErr}, project{
		ID:        "p-stale-only",
		Name:      "clean",
		CreatedAt: now.Add(-60 * 24 * time.Hour).Format(time.RFC3339),
	}, now); !errors.Is(err, wantErr) {
		t.Errorf("stale emit error = %v, want %v", err, wantErr)
	}
}

func TestSanitizeNameAndWireDecodeP34(t *testing.T) {
	t.Parallel()

	if got := sanitizeName("   "); got != "(unnamed)" {
		t.Errorf("sanitizeName(blank) = %q, want (unnamed)", got)
	}
	if got := sanitizeName("  alpha  "); got != "alpha" {
		t.Errorf("sanitizeName(trimmed) = %q, want alpha", got)
	}
	longName := strings.Repeat("a", 90)
	gotLong := sanitizeName(longName)
	if !strings.HasPrefix(gotLong, strings.Repeat("a", 80)) || !strings.HasSuffix(gotLong, "…") {
		t.Errorf("sanitizeName(long) = %q", gotLong)
	}

	var pr projectsResponse
	if err := json.Unmarshal([]byte(`{"data":[{"id":"p1","name":"Demo","organization_id":"org1"}],"has_more":true,"first_id":"p1","last_id":"p1"}`), &pr); err != nil {
		t.Fatalf("unmarshal projectsResponse: %v", err)
	}
	if !pr.HasMore || len(pr.Data) != 1 || pr.Data[0].ID != "p1" {
		t.Errorf("projectsResponse = %+v", pr)
	}

	var mr membersResponse
	if err := json.Unmarshal([]byte(`{"data":[{"user_id":"u1","role":"admin"}],"has_more":false}`), &mr); err != nil {
		t.Fatalf("unmarshal membersResponse: %v", err)
	}
	if len(mr.Data) != 1 || mr.Data[0].Role != "admin" {
		t.Errorf("membersResponse = %+v", mr)
	}

	var kr apiKeysResponse
	if err := json.Unmarshal([]byte(`{"data":[{"id":"k1","name":"ci","status":"active"}],"has_more":false}`), &kr); err != nil {
		t.Fatalf("unmarshal apiKeysResponse: %v", err)
	}
	if len(kr.Data) != 1 || kr.Data[0].Status != "active" {
		t.Errorf("apiKeysResponse = %+v", kr)
	}
}
