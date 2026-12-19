// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type sliceSinkP47 struct {
	obs []model.Observation
	err error
}

func (s *sliceSinkP47) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func TestAssistantFindingsAndToolTypesP47(t *testing.T) {
	fixed := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	tools := assistantToolTypes([]assistantTool{{Type: "code_interpreter"}, {Type: ""}, {Type: "file_search"}})
	if strings.Join(tools, ",") != "code_interpreter,file_search" {
		t.Fatalf("assistantToolTypes = %v", tools)
	}

	af := src.assistantFinding(assistantEntry{
		ID:    "asst_1",
		Name:  "Customer Support Bot",
		Model: "gpt-4o",
		Tools: []assistantTool{{Type: "file_search"}},
	})
	if af.Kind != "inventory" || af.Severity != model.SeverityInfo || af.SubjectKind != subjectAssistant || af.SubjectRef != "asst_1" {
		t.Fatalf("unexpected assistantFinding: %+v", af)
	}
	if !strings.Contains(af.Title, "gpt-4o") || !strings.Contains(af.Title, "file_search") {
		t.Fatalf("assistantFinding title missing model/tools: %q", af.Title)
	}

	ff := src.fileFinding(fileEntry{
		ID:       "file_1",
		Filename: "report.pdf",
		Purpose:  "assistants",
		Bytes:    2048,
		Status:   "processed",
	})
	if ff.SubjectKind != subjectFile || ff.SubjectRef != "file_1" || !strings.Contains(ff.Title, "2048 bytes") {
		t.Fatalf("unexpected fileFinding: %+v", ff)
	}

	vsOK := src.vectorStoreFinding(vectorStoreEntry{
		ID:         "vs_ok",
		Name:       "Docs",
		Status:     "completed",
		UsageBytes: 1024,
		FileCounts: vsFileCounts{Total: 2, Completed: 2, Failed: 0},
	})
	if vsOK.Severity != model.SeverityInfo || vsOK.SubjectKind != subjectVectorStore {
		t.Fatalf("healthy vector store finding = %+v, want Info", vsOK)
	}

	vsFailed := src.vectorStoreFinding(vectorStoreEntry{
		ID:         "vs_bad",
		Name:       "Broken",
		Status:     "completed",
		FileCounts: vsFileCounts{Total: 3, Completed: 2, Failed: 1},
	})
	if vsFailed.Severity != model.SeverityLow {
		t.Fatalf("failed vector store finding severity = %v, want Low", vsFailed.Severity)
	}
}

func TestEnforceAssistantsPolicyModelsAndToolsP47(t *testing.T) {
	fixed := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	// Nil policy is a no-op.
	sink := &sliceSinkP47{}
	if err := src.enforceAssistantsPolicy(context.Background(), sink, []assistantEntry{{ID: "a1", Model: "gpt-3.5"}}); err != nil {
		t.Fatalf("nil policy returned error: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Fatalf("nil policy emitted %d observations, want 0", len(sink.obs))
	}

	src.asstPolicy = &assistantsPolicy{
		AllowedModels: []string{"gpt-4o", "gpt-5"},
		AllowedTools:  []string{"file_search"},
	}
	assistants := []assistantEntry{
		{ID: "ok_asst", Name: "Compliant", Model: "gpt-4o-mini", Tools: []assistantTool{{Type: "file_search"}, {Type: ""}}},
		{ID: "bad_asst", Name: "NonCompliant", Model: "gpt-3.5-turbo", Tools: []assistantTool{{Type: "code_interpreter"}}},
	}
	if err := src.enforceAssistantsPolicy(context.Background(), sink, assistants); err != nil {
		t.Fatalf("enforceAssistantsPolicy: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("got %d findings, want 2 (1 model + 1 tool violation)", len(sink.obs))
	}
	f0 := sink.obs[0].(model.FindingReport)
	f1 := sink.obs[1].(model.FindingReport)
	if f0.Kind != "policy_violation" || f0.Severity != model.SeverityHigh || !strings.Contains(f0.Title, "disallowed model") {
		t.Fatalf("unexpected model violation finding: %+v", f0)
	}
	if f1.Kind != "policy_violation" || f1.Severity != model.SeverityHigh || !strings.Contains(f1.Title, "disallowed tool") {
		t.Fatalf("unexpected tool violation finding: %+v", f1)
	}

	// Sink error propagates cleanly.
	boom := errors.New("sink failed")
	errSink := &sliceSinkP47{err: boom}
	if err := src.enforceAssistantsPolicy(context.Background(), errSink, assistants[1:]); !errors.Is(err, boom) {
		t.Fatalf("expected sink error %v, got %v", boom, err)
	}
}

func TestDatedSnapshotFamilyAndHasPrefixOpenAIP47(t *testing.T) {
	f, ok, blocked := datedSnapshotFamily(openAIFamilies, "gpt-6-astra-2026-09-27")
	if !ok || blocked || f.prefix != "gpt-6-astra" {
		t.Fatalf("gpt-6-astra dated snapshot = (%+v, ok=%v, blocked=%v)", f, ok, blocked)
	}
	f, ok, blocked = datedSnapshotFamily(openAIFamilies, "gpt-6-sol-20260927")
	if !ok || blocked || f.prefix != "gpt-6-sol" {
		t.Fatalf("gpt-6-sol dated snapshot = (%+v, ok=%v, blocked=%v)", f, ok, blocked)
	}
	_, ok, blocked = datedSnapshotFamily(openAIFamilies, "gpt-6-luna-preview")
	if ok || !blocked {
		t.Fatalf("gpt-6-luna-preview = (ok=%v, blocked=%v), want (false, true)", ok, blocked)
	}
	_, ok, blocked = datedSnapshotFamily(openAIFamilies, "gpt-4o-2024-08-06")
	if ok || blocked {
		t.Fatalf("non-datedSnapshotOnly family = (ok=%v, blocked=%v), want (false, false)", ok, blocked)
	}
	if !hasPrefix("gpt-4o-mini", "gpt-4o") || hasPrefix("gpt", "gpt-4o") {
		t.Fatal("hasPrefix produced unexpected result")
	}
}

func TestGovernanceDataRetentionAndEventCountSummaryP47(t *testing.T) {
	if got := eventCountSummary(map[string]int{}); got != "" {
		t.Fatalf("eventCountSummary(empty) = %q, want empty", got)
	}
	got := eventCountSummary(map[string]int{"user.added": 2, "api_key.created": 5, "project.updated": 1})
	if got != "api_key.created=5, project.updated=1, user.added=2" {
		t.Fatalf("eventCountSummary = %q", got)
	}

	orgZDR := dataRetentionResponse{Type: "zero_data_retention"}
	projDefault := dataRetentionResponse{Type: "organization_default"}
	projSame := dataRetentionResponse{Type: "zero_data_retention"}
	projNone := dataRetentionResponse{Type: "none"}

	if dataRetentionDiffers(projDefault, orgZDR) {
		t.Fatal("organization_default should never differ from org")
	}
	if dataRetentionDiffers(projSame, orgZDR) {
		t.Fatal("identical retention type should not differ")
	}
	if !dataRetentionDiffers(projNone, orgZDR) {
		t.Fatal("different retention type should differ")
	}

	orgLegacy := dataRetentionResponse{ZDR: true, RetentionDays: 0, AbuseMonitoring: "disabled"}
	projLegacySame := dataRetentionResponse{ZDR: true, RetentionDays: 0, AbuseMonitoring: "disabled"}
	projLegacyDiff := dataRetentionResponse{ZDR: false, RetentionDays: 30, AbuseMonitoring: "enabled"}
	if dataRetentionDiffers(projLegacySame, orgLegacy) {
		t.Fatal("identical legacy retention should not differ")
	}
	if !dataRetentionDiffers(projLegacyDiff, orgLegacy) {
		t.Fatal("differing legacy retention should differ")
	}
}
