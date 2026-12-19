// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"testing"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestCorrelatorBucketAndMatchingHelpersP52(t *testing.T) {
	k := bucketKey(toolSignal{sessionID: "sess-1", toolName: "Read"})
	if k != "st:sess-1\x00Read" {
		t.Fatalf("bucketKey = %q, want %q", k, "st:sess-1\x00Read")
	}

	if idsDiffer("", "a") || idsDiffer("a", "") || idsDiffer("a", "a") {
		t.Fatalf("idsDiffer returned true for empty or equal ids")
	}
	if !idsDiffer("a", "b") {
		t.Fatalf("idsDiffer(a, b) = false, want true")
	}

	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	list := []buffered{
		{sig: toolSignal{fromHook: false, toolUseID: "tu-1"}, at: now},
		{sig: toolSignal{fromHook: false, toolUseID: ""}, at: now},
		{sig: toolSignal{fromHook: false, toolUseID: "tu-2"}, at: now},
	}

	// Exact toolUseID match skips earlier entries.
	if idx := findMatch(list, toolSignal{fromHook: true, toolUseID: "tu-2"}); idx != 2 {
		t.Fatalf("findMatch(exact tu-2) = %d, want 2", idx)
	}
	// Id-less incoming signal prefers id-less buffered entry (index 1) over id-carrying entry (index 0).
	if idx := findMatch(list, toolSignal{fromHook: true, toolUseID: ""}); idx != 1 {
		t.Fatalf("findMatch(idless) = %d, want 1", idx)
	}
	// Same-side signal never matches.
	if idx := findMatch(list, toolSignal{fromHook: false, toolUseID: "tu-1"}); idx != -1 {
		t.Fatalf("findMatch(same side) = %d, want -1", idx)
	}
	// Asymmetric fallback: id-less incoming matches id-carrying buffered when no id-less buffered exists.
	idOnly := []buffered{{sig: toolSignal{fromHook: false, toolUseID: "tu-9"}, at: now}}
	if idx := fifoMatch(idOnly, toolSignal{fromHook: true}, true); idx != -1 {
		t.Fatalf("fifoMatch(idlessOnly=true) = %d, want -1", idx)
	}
	if idx := findMatch(idOnly, toolSignal{fromHook: true}); idx != 0 {
		t.Fatalf("findMatch(asymmetric fallback) = %d, want 0", idx)
	}
	// Conflicting promptID blocks matching even if toolUseID is empty.
	promptList := []buffered{{sig: toolSignal{fromHook: false, promptID: "p-1"}, at: now}}
	if idx := findMatch(promptList, toolSignal{fromHook: true, promptID: "p-2"}); idx != -1 {
		t.Fatalf("findMatch(conflicting promptID) = %d, want -1", idx)
	}
}

func TestCorrelatorEdgeSelectionP52(t *testing.T) {
	tOtel := time.Date(2026, 6, 15, 12, 0, 1, 0, time.UTC)
	tHook := time.Date(2026, 6, 15, 12, 0, 2, 0, time.UTC)

	if chosen, _ := chooseSignal(&pendingCall{}); chosen != nil {
		t.Fatalf("chooseSignal(empty) = %+v, want nil", chosen)
	}
	if obs := edgeFor(&pendingCall{}); obs != nil {
		t.Fatalf("edgeFor(empty) = %+v, want nil", obs)
	}

	otelSig := toolSignal{
		sessionID:   "sess-9",
		toolName:    "Read",
		at:          tOtel,
		fromHook:    false,
		resKind:     "file",
		resRef:      "/workspace/a.go",
		mode:        model.ModeRead,
		hasResource: true,
	}
	hookSig := toolSignal{
		sessionID:   "sess-9",
		toolName:    "Read",
		at:          tHook,
		fromHook:    true,
		resKind:     "file",
		resRef:      "/workspace/b.go",
		mode:        model.ModeRead,
		hasResource: true,
		project:     "/workspace",
	}

	// Hook wins tie when both have resource; OTEL timestamp wins.
	obs := edgeForPair(otelSig, hookSig)
	edge, ok := obs.(model.EdgeObservation)
	if !ok {
		t.Fatalf("edgeForPair returned %T, want model.EdgeObservation", obs)
	}
	if edge.ResourceRef != "/workspace/b.go" || !edge.ObservedAt.Equal(tOtel) || edge.Labels[model.LabelProjectFolder] != "/workspace" {
		t.Fatalf("unexpected paired edge: %+v", edge)
	}

	// OTEL wins when hook lacks a concrete resource, while hook project label still applies.
	hookNoRes := hookSig
	hookNoRes.hasResource = false
	obs2 := edgeForPair(otelSig, hookNoRes)
	edge2, ok := obs2.(model.EdgeObservation)
	if !ok || edge2.ResourceRef != "/workspace/a.go" || edge2.Labels[model.LabelProjectFolder] != "/workspace" {
		t.Fatalf("unexpected otel-wins edge: %+v", obs2)
	}

	// Single-side hook edge uses hook timestamp.
	single := edgeForSingle(hookSig)
	edgeSingle, ok := single.(model.EdgeObservation)
	if !ok || !edgeSingle.ObservedAt.Equal(tHook) || edgeSingle.ResourceRef != "/workspace/b.go" {
		t.Fatalf("unexpected single-side edge: %+v", single)
	}
}

func TestGenAIHelpersP52(t *testing.T) {
	if got := firstNonEmptyStr("", "", "third", "fourth"); got != "third" {
		t.Fatalf("firstNonEmptyStr = %q, want third", got)
	}
	if got := firstNonEmptyStr("", ""); got != "" {
		t.Fatalf("firstNonEmptyStr(empty) = %q, want empty", got)
	}

	if got := hexID(nil); got != "" {
		t.Fatalf("hexID(nil) = %q, want empty", got)
	}
	if got := hexID([]byte{0x0a, 0xbc, 0x01}); got != "0abc01" {
		t.Fatalf("hexID = %q, want 0abc01", got)
	}

	if got := (genAIEvent{conversationID: "conv-1", agentID: "ag-1"}).livenessKey(); got != "conv-1" {
		t.Fatalf("livenessKey(conv) = %q, want conv-1", got)
	}
	if got := (genAIEvent{workflowName: "wf-1"}).livenessKey(); got != "wf-1" {
		t.Fatalf("livenessKey(workflow) = %q, want wf-1", got)
	}
	if got := (genAIEvent{}).livenessKey(); got != "" {
		t.Fatalf("livenessKey(empty) = %q, want empty", got)
	}

	emptyAttrs := newAttrs()
	if isGenAISignal(emptyAttrs, "") {
		t.Fatalf("isGenAISignal(empty) = true, want false")
	}
	if !isGenAISignal(emptyAttrs, evtGenAIOpDetails) {
		t.Fatalf("isGenAISignal(evtGenAIOpDetails) = false, want true")
	}
	if !isGenAISignal(emptyAttrs, "gen_ai.user.message") {
		t.Fatalf("isGenAISignal(gen_ai.user.message) = false, want true")
	}
	withProvider := newAttrs([]*commonpb.KeyValue{
		{Key: attrGenAIProvider, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "openai"}}},
	})
	if !isGenAISignal(withProvider, "") {
		t.Fatalf("isGenAISignal(withProvider) = false, want true")
	}
}
