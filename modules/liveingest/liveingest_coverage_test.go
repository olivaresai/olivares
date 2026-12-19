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

type recordingHost struct {
	logger    *slog.Logger
	published []event.Event
	pubErr    error
	subErr    error
	subCalls  int
	cancels   int
}

func (h *recordingHost) Publish(_ context.Context, e event.Event) error {
	if h.pubErr != nil {
		return h.pubErr
	}
	h.published = append(h.published, e)
	return nil
}

func (h *recordingHost) Subscribe(_ []event.Type, _ event.Handler) (func(), error) {
	h.subCalls++
	if h.subErr != nil {
		return nil, h.subErr
	}
	return func() { h.cancels++ }, nil
}

func (h *recordingHost) Logger() *slog.Logger { return h.logger }
func (h *recordingHost) Config() sdk.Config   { return sdk.Config{} }

func TestModuleMetadataAndLifecycle(t *testing.T) {
	m := New()
	desc := m.Descriptor()
	if desc.Name != Name || desc.Version != "0.1.0" || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if m.APINamespace() != Namespace {
		t.Fatalf("APINamespace() = %q, want %q", m.APINamespace(), Namespace)
	}
	if m.Permissions() != nil {
		t.Fatalf("Permissions() = %v, want nil", m.Permissions())
	}
	m.APIRoutes(nil)

	// Start with nil logger is a safe no-op.
	if err := m.Start(t.Context()); err != nil {
		t.Fatalf("Start() with nil logger error = %v", err)
	}

	// Subscribe error propagates when inspection is enabled.
	subBoom := errors.New("subscribe failed")
	mErr := New(WithObservedRefInspection(true))
	if err := mErr.Init(t.Context(), &recordingHost{subErr: subBoom}); !errors.Is(err, subBoom) {
		t.Fatalf("Init() error = %v, want %v", err, subBoom)
	}

	// Stop cancels subscription once even when called repeatedly.
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &recordingHost{logger: logger}
	mOn := New(WithObservedRefInspection(true))
	if err := mOn.Init(t.Context(), h); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if h.subCalls != 1 {
		t.Fatalf("Subscribe calls = %d, want 1", h.subCalls)
	}
	if err := mOn.Start(t.Context()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := mOn.Stop(t.Context()); err != nil {
		t.Fatalf("first Stop() error = %v", err)
	}
	if err := mOn.Stop(t.Context()); err != nil {
		t.Fatalf("second Stop() error = %v", err)
	}
	if h.cancels != 1 {
		t.Fatalf("cancel called %d times, want 1", h.cancels)
	}
}

func TestPublishCostSample(t *testing.T) {
	pubBoom := errors.New("bus unavailable")
	cases := []struct {
		name      string
		withHost  bool
		pubErr    error
		sample    sdkmodel.CostSample
		wantCount int
		wantErr   error
	}{
		{name: "nil host is fail-open", withHost: false, sample: sdkmodel.CostSample{ProviderRef: "anthropic", ModelRef: "claude"}},
		{name: "empty provider and model dropped", withHost: true, sample: sdkmodel.CostSample{}},
		{name: "provider only published", withHost: true, sample: sdkmodel.CostSample{ProviderRef: "anthropic"}, wantCount: 1},
		{name: "model only published", withHost: true, sample: sdkmodel.CostSample{ModelRef: "claude"}, wantCount: 1},
		{name: "both set published", withHost: true, sample: sdkmodel.CostSample{ProviderRef: "anthropic", ModelRef: "claude"}, wantCount: 1},
		{name: "publish error propagates", withHost: true, pubErr: pubBoom, sample: sdkmodel.CostSample{ProviderRef: "anthropic"}, wantErr: pubBoom},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			var h *recordingHost
			if tc.withHost {
				h = &recordingHost{pubErr: tc.pubErr}
				m.host = h
			}
			err := m.PublishCostSample(t.Context(), "tenant-1", tc.sample)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if h != nil && len(h.published) != tc.wantCount {
				t.Fatalf("published %d events, want %d", len(h.published), tc.wantCount)
			}
			if h != nil && tc.wantCount == 1 {
				ev := h.published[0]
				if ev.Tenant != "tenant-1" || ev.Source != "module:"+Namespace {
					t.Fatalf("event metadata = (tenant=%q, source=%q)", ev.Tenant, ev.Source)
				}
			}
		})
	}
}

func TestPublishFinding(t *testing.T) {
	pubBoom := errors.New("bus down")
	cases := []struct {
		name      string
		withHost  bool
		pubErr    error
		finding   sdkmodel.FindingReport
		wantCount int
		wantErr   error
	}{
		{name: "nil host is fail-open", withHost: false, finding: sdkmodel.FindingReport{Kind: "forensic"}},
		{name: "empty kind dropped", withHost: true, finding: sdkmodel.FindingReport{}},
		{name: "valid finding published", withHost: true, finding: sdkmodel.FindingReport{Kind: "forensic", Title: "advisor"}, wantCount: 1},
		{name: "publish error propagates", withHost: true, pubErr: pubBoom, finding: sdkmodel.FindingReport{Kind: "forensic"}, wantErr: pubBoom},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			var h *recordingHost
			if tc.withHost {
				h = &recordingHost{pubErr: tc.pubErr}
				m.host = h
			}
			err := m.PublishFinding(t.Context(), "tenant-2", tc.finding)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if h != nil && len(h.published) != tc.wantCount {
				t.Fatalf("published %d events, want %d", len(h.published), tc.wantCount)
			}
		})
	}
}

func TestPublishEdge(t *testing.T) {
	pubBoom := errors.New("bus down")
	cases := []struct {
		name      string
		withHost  bool
		pubErr    error
		edge      sdkmodel.EdgeObservation
		wantCount int
		wantErr   error
	}{
		{name: "nil host is fail-open", withHost: false, edge: sdkmodel.EdgeObservation{OriginRef: "agent-a", ResourceRef: "agent-b"}},
		{name: "empty origin and resource dropped", withHost: true, edge: sdkmodel.EdgeObservation{}},
		{name: "origin only published", withHost: true, edge: sdkmodel.EdgeObservation{OriginRef: "agent-a"}, wantCount: 1},
		{name: "resource only published", withHost: true, edge: sdkmodel.EdgeObservation{ResourceRef: "agent-b"}, wantCount: 1},
		{name: "publish error propagates", withHost: true, pubErr: pubBoom, edge: sdkmodel.EdgeObservation{OriginRef: "agent-a"}, wantErr: pubBoom},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New()
			var h *recordingHost
			if tc.withHost {
				h = &recordingHost{pubErr: tc.pubErr}
				m.host = h
			}
			err := m.PublishEdge(t.Context(), "tenant-3", tc.edge)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if h != nil && len(h.published) != tc.wantCount {
				t.Fatalf("published %d events, want %d", len(h.published), tc.wantCount)
			}
		})
	}
}

func TestObservedToolArgs(t *testing.T) {
	cases := []struct {
		name    string
		edge    sdkmodel.EdgeObservation
		wantRef string
		wantOK  bool
	}{
		{
			name:   "non-session origin skipped",
			edge:   sdkmodel.EdgeObservation{OriginKind: "agent", ResourceKind: resKindFile, ResourceRef: "/etc/hosts", ToolRef: "Read"},
			wantOK: false,
		},
		{
			name:   "disallowed resource kind skipped",
			edge:   sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: "genai.tool", ResourceRef: "search", ToolRef: "Tool"},
			wantOK: false,
		},
		{
			name:   "whitespace-only ref skipped",
			edge:   sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: "   ", ToolRef: "Read"},
			wantOK: false,
		},
		{
			name:   "ref equal to tool name skipped",
			edge:   sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindShell, ResourceRef: "Bash", ToolRef: "Bash"},
			wantOK: false,
		},
		{
			name:    "file ref trimmed and accepted",
			edge:    sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: " /tmp/a.txt ", ToolRef: "Read"},
			wantRef: "/tmp/a.txt",
			wantOK:  true,
		},
		{
			name:    "http url accepted",
			edge:    sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindHTTP, ResourceRef: "https://example.com/path", ToolRef: "WebFetch"},
			wantRef: "https://example.com/path",
			wantOK:  true,
		},
		{
			name:    "shell program accepted",
			edge:    sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindShell, ResourceRef: "git", ToolRef: "Bash"},
			wantRef: "git",
			wantOK:  true,
		},
		{
			name:    "mcp tool accepted",
			edge:    sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindMCPTool, ResourceRef: "github/list_prs", ToolRef: "mcp"},
			wantRef: "github/list_prs",
			wantOK:  true,
		},
		{
			name:    "agent task accepted",
			edge:    sdkmodel.EdgeObservation{OriginKind: "session", ResourceKind: resKindAgentTask, ResourceRef: "research", ToolRef: "Agent"},
			wantRef: "research",
			wantOK:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotRef, gotOK := observedToolArgs(tc.edge)
			if gotOK != tc.wantOK || gotRef != tc.wantRef {
				t.Fatalf("observedToolArgs() = (%q, %v), want (%q, %v)", gotRef, gotOK, tc.wantRef, tc.wantOK)
			}
		})
	}
}

func TestClamp(t *testing.T) {
	cases := []struct {
		name string
		s    string
		n    int
		want string
	}{
		{name: "shorter than limit", s: "hello", n: 10, want: "hello"},
		{name: "exact limit", s: "hello", n: 5, want: "hello"},
		{name: "ascii truncation", s: "abcdef", n: 3, want: "abc"},
		{name: "zero limit", s: "abc", n: 0, want: ""},
		{name: "two-byte rune boundary not split", s: "a\u00e9", n: 2, want: "a"},
		{name: "three-byte rune boundary not split", s: "a€b", n: 3, want: "a"},
		{name: "four-byte rune boundary not split", s: "a😀b", n: 4, want: "a"},
		{name: "four-byte rune fits completely", s: "a😀b", n: 5, want: "a😀"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := clamp(tc.s, tc.n)
			if got != tc.want {
				t.Fatalf("clamp(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
			}
			if !utf8.ValidString(got) || len(got) > tc.n {
				t.Fatalf("clamp(%q, %d) produced invalid or oversized output %q (len=%d)", tc.s, tc.n, got, len(got))
			}
		})
	}
}

func TestOnEdgeLeadershipAndBounds(t *testing.T) {
	longRef := strings.Repeat("x", maxObservedLen+100)
	validEdge := sdkmodel.EdgeObservation{
		OriginKind:   "session",
		OriginRef:    "sess-9",
		ResourceKind: resKindFile,
		ResourceRef:  longRef,
		ToolRef:      "Read",
	}
	edgeEv := event.FromObservation("tenant-ha", "connector:test", validEdge)

	// Standby node (leader returns false) must not publish.
	hStandby := &recordingHost{}
	mStandby := New(WithObservedRefInspection(true))
	mStandby.host = hStandby
	mStandby.UseLeadership(func() bool { return false })
	if err := mStandby.onEdge(t.Context(), edgeEv); err != nil {
		t.Fatalf("standby onEdge() error = %v", err)
	}
	if len(hStandby.published) != 0 {
		t.Fatalf("standby published %d events, want 0", len(hStandby.published))
	}

	// Leader node publishes clamped ObservedText.
	hLeader := &recordingHost{}
	mLeader := New(WithObservedRefInspection(true))
	mLeader.host = hLeader
	mLeader.UseLeadership(func() bool { return true })
	if err := mLeader.onEdge(t.Context(), edgeEv); err != nil {
		t.Fatalf("leader onEdge() error = %v", err)
	}
	if len(hLeader.published) != 1 {
		t.Fatalf("leader published %d events, want 1", len(hLeader.published))
	}
	ot, ok := event.ObservedTextOf(hLeader.published[0])
	if !ok {
		t.Fatal("published event is not ObservedText")
	}
	if ot.Surface != surfaceToolArgs || ot.SessionRef != "sess-9" || len(ot.Text) != maxObservedLen || ot.ResourceRef != ot.Text {
		t.Fatalf("ObservedText = %+v (len=%d)", ot, len(ot.Text))
	}

	// Non-edge event is ignored.
	nonEdge := event.FromObservation("tenant-ha", "connector:test", sdkmodel.CostSample{ProviderRef: "p"})
	if err := mLeader.onEdge(t.Context(), nonEdge); err != nil {
		t.Fatalf("non-edge onEdge() error = %v", err)
	}
	if len(hLeader.published) != 1 {
		t.Fatalf("non-edge event published extra events: got %d, want 1", len(hLeader.published))
	}

	// onObservedEdge with nil host is fail-open.
	mNil := New()
	if err := mNil.onObservedEdge(t.Context(), "tenant-ha", validEdge); err != nil {
		t.Fatalf("onObservedEdge() with nil host error = %v", err)
	}
}
