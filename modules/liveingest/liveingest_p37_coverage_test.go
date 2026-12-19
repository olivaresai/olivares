// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package liveingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type p37StubHost struct {
	published  []event.Event
	pubErr     error
	subErr     error
	subTypes   []event.Type
	subHandler event.Handler
	canceled   int
	logger     *slog.Logger
}

func (h *p37StubHost) Publish(_ context.Context, e event.Event) error {
	if h.pubErr != nil {
		return h.pubErr
	}
	h.published = append(h.published, e)
	return nil
}

func (h *p37StubHost) Subscribe(types []event.Type, handler event.Handler) (func(), error) {
	if h.subErr != nil {
		return nil, h.subErr
	}
	h.subTypes = append([]event.Type(nil), types...)
	h.subHandler = handler
	return func() { h.canceled++ }, nil
}

func (h *p37StubHost) Logger() *slog.Logger { return h.logger }
func (h *p37StubHost) Config() sdk.Config   { return sdk.Config{} }

func TestModuleMetadataAndLifecycleP37(t *testing.T) {
	m := New()
	desc := m.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeModule || m.APINamespace() != Namespace {
		t.Fatalf("unexpected descriptor/namespace: %+v / %q", desc, m.APINamespace())
	}
	if perms := m.Permissions(); perms != nil {
		t.Errorf("Permissions() = %v, want nil", perms)
	}
	// Start before Init (nil logger) and Stop without cancel are safe no-ops.
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start(nil log): %v", err)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("Stop(no sub): %v", err)
	}

	// Default (inspectRefs=false): Init does NOT subscribe.
	h := &p37StubHost{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.Init(context.Background(), h); err != nil {
		t.Fatalf("Init(off): %v", err)
	}
	if h.subHandler != nil {
		t.Errorf("Init(off) subscribed unexpectedly")
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start(off): %v", err)
	}

	// Opt-in (inspectRefs=true): Init subscribes to edge.observed, Stop cancels once.
	mOn := New(WithObservedRefInspection(true))
	hOn := &p37StubHost{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := mOn.Init(context.Background(), hOn); err != nil {
		t.Fatalf("Init(on): %v", err)
	}
	if len(hOn.subTypes) != 1 || hOn.subTypes[0] != event.TypeEdgeObserved {
		t.Fatalf("Init(on) subscribed to %v, want [%s]", hOn.subTypes, event.TypeEdgeObserved)
	}
	if err := mOn.Start(context.Background()); err != nil {
		t.Fatalf("Start(on): %v", err)
	}
	if err := mOn.Stop(context.Background()); err != nil {
		t.Fatalf("Stop(1): %v", err)
	}
	if err := mOn.Stop(context.Background()); err != nil {
		t.Fatalf("Stop(2): %v", err)
	}
	if hOn.canceled != 1 {
		t.Errorf("cancel called %d times, want 1", hOn.canceled)
	}

	// Subscribe error is propagated by Init.
	mErr := New(WithObservedRefInspection(true))
	hErr := &p37StubHost{subErr: errors.New("bus closed")}
	if err := mErr.Init(context.Background(), hErr); err == nil {
		t.Errorf("Init with Subscribe error succeeded, want error")
	}
}

func TestPublishCostFindingAndEdgeFilteringP37(t *testing.T) {
	ctx := context.Background()

	// Before Init (nil host), all Publish* methods are nil-safe no-ops.
	uninit := New()
	if err := uninit.PublishCostSample(ctx, "t1", sdkmodel.CostSample{ProviderRef: "anthropic"}); err != nil {
		t.Fatalf("uninit PublishCostSample: %v", err)
	}
	if err := uninit.PublishFinding(ctx, "t1", sdkmodel.FindingReport{Kind: "forensic"}); err != nil {
		t.Fatalf("uninit PublishFinding: %v", err)
	}
	if err := uninit.PublishEdge(ctx, "t1", sdkmodel.EdgeObservation{OriginRef: "a1"}); err != nil {
		t.Fatalf("uninit PublishEdge: %v", err)
	}

	h := &p37StubHost{}
	m := New()
	if err := m.Init(ctx, h); err != nil {
		t.Fatalf("Init: %v", err)
	}

	// Empty attribution items are dropped without calling host.Publish.
	_ = m.PublishCostSample(ctx, "t1", sdkmodel.CostSample{})
	_ = m.PublishFinding(ctx, "t1", sdkmodel.FindingReport{})
	_ = m.PublishEdge(ctx, "t1", sdkmodel.EdgeObservation{})
	if len(h.published) != 0 {
		t.Fatalf("empty items published %d events, want 0", len(h.published))
	}

	// Valid items publish with tenant and module source.
	if err := m.PublishCostSample(ctx, "t1", sdkmodel.CostSample{ProviderRef: "anthropic", ModelRef: "claude-sonnet"}); err != nil {
		t.Fatalf("PublishCostSample: %v", err)
	}
	if err := m.PublishFinding(ctx, "t1", sdkmodel.FindingReport{Kind: "forensic", Title: "advisor ran"}); err != nil {
		t.Fatalf("PublishFinding: %v", err)
	}
	if err := m.PublishEdge(ctx, "t1", sdkmodel.EdgeObservation{OriginRef: "agent-1", ResourceRef: "agent-2"}); err != nil {
		t.Fatalf("PublishEdge: %v", err)
	}
	if len(h.published) != 3 {
		t.Fatalf("published %d events, want 3", len(h.published))
	}
	for i, ev := range h.published {
		if ev.Tenant != "t1" || ev.Source != "module:"+Namespace {
			t.Errorf("event[%d] tenant/source = (%q, %q)", i, ev.Tenant, ev.Source)
		}
	}
}

func TestObservedToolArgsClassificationP37(t *testing.T) {
	acceptCases := []sdkmodel.EdgeObservation{
		{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: " /etc/hosts ", ToolRef: "Read"},
		{OriginKind: "session", ResourceKind: resKindHTTP, ResourceRef: "https://example.com/api", ToolRef: "WebFetch"},
		{OriginKind: "session", ResourceKind: resKindShell, ResourceRef: "git", ToolRef: "Bash"},
		{OriginKind: "session", ResourceKind: resKindMCPTool, ResourceRef: "srv/query", ToolRef: "mcp"},
		{OriginKind: "session", ResourceKind: resKindAgentTask, ResourceRef: "research", ToolRef: "Agent"},
	}
	for _, e := range acceptCases {
		ref, ok := observedToolArgs(e)
		if !ok || ref != strings.TrimSpace(e.ResourceRef) {
			t.Errorf("observedToolArgs(%+v) = (%q, %v), want accepted", e, ref, ok)
		}
	}

	rejectCases := []sdkmodel.EdgeObservation{
		{OriginKind: "agent", ResourceKind: resKindFile, ResourceRef: "/etc/hosts", ToolRef: "Read"},
		{OriginKind: "session", ResourceKind: "mcp.server", ResourceRef: "srv", ToolRef: "mcp"},
		{OriginKind: "session", ResourceKind: "genai.tool", ResourceRef: "Read", ToolRef: "Read"},
		{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: "   ", ToolRef: "Read"},
		{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: "Read", ToolRef: "Read"},
	}
	for _, e := range rejectCases {
		if ref, ok := observedToolArgs(e); ok {
			t.Errorf("observedToolArgs(%+v) = (%q, true), want rejected", e, ref)
		}
	}
}

func TestOnEdgeLeadershipAndObservedRefPublishingP37(t *testing.T) {
	ctx := context.Background()
	h := &p37StubHost{}
	m := New(WithObservedRefInspection(true))
	if err := m.Init(ctx, h); err != nil {
		t.Fatalf("Init: %v", err)
	}

	edgeEv := event.FromObservation("t-lead", "connector:claude", sdkmodel.EdgeObservation{
		OriginKind:   "session",
		OriginRef:    "sess-1",
		ResourceKind: resKindFile,
		ResourceRef:  "/workspace/report.txt",
		ToolRef:      "Read",
	})

	// Standby node (leader=false) must NOT publish.
	isLeader := false
	m.UseLeadership(func() bool { return isLeader })
	if err := h.subHandler(ctx, edgeEv); err != nil {
		t.Fatalf("standby onEdge: %v", err)
	}
	if len(h.published) != 0 {
		t.Fatalf("standby published %d events, want 0", len(h.published))
	}

	// Non-edge event is ignored cleanly.
	isLeader = true
	if err := h.subHandler(ctx, event.Event{Type: event.TypeEdgeObserved, Tenant: "t-lead", Payload: "not-an-edge"}); err != nil {
		t.Fatalf("non-edge onEdge: %v", err)
	}
	if len(h.published) != 0 {
		t.Fatalf("non-edge published %d events, want 0", len(h.published))
	}

	// Leader publishes guardrail.observed with tool_args surface.
	if err := h.subHandler(ctx, edgeEv); err != nil {
		t.Fatalf("leader onEdge: %v", err)
	}
	if len(h.published) != 1 {
		t.Fatalf("leader published %d events, want 1", len(h.published))
	}
	ot, ok := event.ObservedTextOf(h.published[0])
	if !ok || ot.Surface != surfaceToolArgs || ot.SessionRef != "sess-1" || ot.Text != "/workspace/report.txt" {
		t.Errorf("unexpected ObservedText: ok=%v %+v", ok, ot)
	}
}

func TestClampUTF8BoundaryP37(t *testing.T) {
	if got := clamp("short", 10); got != "short" {
		t.Errorf("clamp(short) = %q", got)
	}
	// Multi-byte runes (3 bytes each for U+00E9 is 2 bytes, '€' is 3 bytes).
	s := "a€€€" // 1 + 3 + 3 + 3 = 10 bytes
	got := clamp(s, 5)
	if !utf8.ValidString(got) || len(got) > 5 || got != "a€" {
		t.Errorf("clamp(%q, 5) = %q (len=%d, valid=%v)", s, got, len(got), utf8.ValidString(got))
	}
	gotZero := clamp("€", 1)
	if gotZero != "" {
		t.Errorf("clamp(3-byte rune, 1) = %q, want empty", gotZero)
	}
}
