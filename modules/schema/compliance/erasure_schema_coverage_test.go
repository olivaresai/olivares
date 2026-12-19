// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

func TestErasureTargetsCopyAndIntegrityCoverage(t *testing.T) {
	targets := ErasureTargets()
	if len(targets) == 0 {
		t.Fatal("ErasureTargets() returned empty slice")
	}

	seenLabels := map[string]bool{}
	for _, tgt := range targets {
		if tgt.Label == "" || tgt.Kind == "" {
			t.Fatalf("target missing label or kind: %+v", tgt)
		}
		if seenLabels[tgt.Label] {
			t.Fatalf("duplicate target label %q", tgt.Label)
		}
		seenLabels[tgt.Label] = true
		if tgt.Mode != EraseModeDelete && tgt.Mode != EraseModeScrub {
			t.Fatalf("target %q has unexpected mode %q", tgt.Label, tgt.Mode)
		}
		if len(tgt.SubjectColumns) == 0 {
			t.Fatalf("target %q has empty SubjectColumns", tgt.Label)
		}
	}

	// Mutating the returned copy must not affect subsequent calls.
	origLabel := targets[0].Label
	targets[0].Label = "mutated"
	targets[0].SubjectColumns["mutated"] = []string{"col"}
	fresh := ErasureTargets()
	if fresh[0].Label != origLabel {
		t.Fatalf("registry label mutated: got %q, want %q", fresh[0].Label, origLabel)
	}
	if _, leaked := fresh[0].SubjectColumns["mutated"]; leaked {
		t.Fatal("registry SubjectColumns map mutated through returned copy")
	}
}

func TestAffectedClassesBySubjectKindCoverage(t *testing.T) {
	userClasses := AffectedClasses(ErasureSubjectUser)
	for _, want := range []string{ClassAgentMemory, ClassVoiceSession, ClassCostSample} {
		if !slices.Contains(userClasses, want) {
			t.Fatalf("AffectedClasses(user) = %v, missing %q", userClasses, want)
		}
	}

	agentClasses := AffectedClasses(ErasureSubjectAgent)
	for _, want := range []string{ClassAgentMemory, ClassSessionTimeline, ClassVoiceSession} {
		if !slices.Contains(agentClasses, want) {
			t.Fatalf("AffectedClasses(agent) = %v, missing %q", agentClasses, want)
		}
	}

	sessionClasses := AffectedClasses(ErasureSubjectSession)
	for _, want := range []string{ClassAgentMemory, ClassSessionTimeline, ClassVoiceSession} {
		if !slices.Contains(sessionClasses, want) {
			t.Fatalf("AffectedClasses(session) = %v, missing %q", sessionClasses, want)
		}
	}

	docClasses := AffectedClasses(ErasureSubjectDocument)
	if !slices.Contains(docClasses, ClassKnowledgeContent) {
		t.Fatalf("AffectedClasses(document) = %v, missing %q", docClasses, ClassKnowledgeContent)
	}

	if got := AffectedClasses(ErasureSubjectIdentity); len(got) != 0 {
		t.Fatalf("AffectedClasses(identity) = %v, want empty (unclassified target)", got)
	}
	if got := AffectedClasses("nonexistent"); len(got) != 0 {
		t.Fatalf("AffectedClasses(nonexistent) = %v, want empty", got)
	}
}

func TestComplianceWireShapesCoverage(t *testing.T) {
	shapes := WireShapes()
	wantNames := []string{
		"CapabilityEvidence",
		"riskSignals",
		"TargetOutcome",
		"retainedRecord",
		"incidentClassificationBody",
		"AIMSIssue",
		"nis2ClassificationBody",
		"CCMFrameworkSnapshot",
		"CCMSummary",
		"DepthIssue",
		"RegisterIssue",
	}
	if len(shapes) != len(wantNames) {
		t.Fatalf("WireShapes() len = %d, want %d", len(shapes), len(wantNames))
	}
	for _, name := range wantNames {
		typ, ok := shapes[name]
		if !ok || typ == nil {
			t.Fatalf("WireShapes() missing %q", name)
		}
		if typ.Kind() != reflect.Struct {
			t.Fatalf("WireShapes()[%q] kind = %v, want struct", name, typ.Kind())
		}
	}
}

func TestComplianceRetirementStepAndCoversCoverage(t *testing.T) {
	covers := RetirementCovers()
	wantCol := string(LegalHoldKind) + "." + ColSubjectRef
	if len(covers) != 1 || covers[0] != wantCol {
		t.Fatalf("RetirementCovers() = %v, want [%q]", covers, wantCol)
	}
	covers[0] = "mutated"
	if fresh := RetirementCovers(); fresh[0] != wantCol {
		t.Fatalf("RetirementCovers() did not return a defensive copy: %v", fresh)
	}

	step := RetirementStep(nil)
	if step.Module() != "compliance" {
		t.Fatalf("Module() = %q, want compliance", step.Module())
	}
	if _, err := step.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil {
		t.Fatal("expected error when retirement step has nil data provider")
	}

	stepNilData := RetirementStep(func() api.ModuleData { return nil })
	if _, err := stepNilData.RetireUser(context.Background(), auth.RetirementRequest{}); err == nil {
		t.Fatal("expected error when retirement step data provider returns nil")
	}
}
