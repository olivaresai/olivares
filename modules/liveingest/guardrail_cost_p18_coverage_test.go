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
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
	"github.com/olivaresai/olivares/sdk/model"
)

type p18Host struct {
	mu         sync.Mutex
	published  []event.Event
	publishErr error
	subTypes   []event.Type
	subHandler event.Handler
	subErr     error
	canceled   bool
}

func (h *p18Host) Publish(_ context.Context, e event.Event) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.publishErr != nil {
		return h.publishErr
	}
	h.published = append(h.published, e)
	return nil
}

func (h *p18Host) Subscribe(types []event.Type, fn event.Handler) (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subErr != nil {
		return nil, h.subErr
	}
	h.subTypes = append([]event.Type(nil), types...)
	h.subHandler = fn
	return func() {
		h.mu.Lock()
		h.canceled = true
		h.mu.Unlock()
	}, nil
}

func (h *p18Host) Logger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func (h *p18Host) Config() sdk.Config { return sdk.Config{} }

func TestObservedToolArgsP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		edge   model.EdgeObservation
		want   string
		wantOK bool
	}{
		{
			name:   "session file edge with distinct ref",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: "  /repo/main.go  ", ToolRef: "Read"},
			want:   "/repo/main.go",
			wantOK: true,
		},
		{
			name:   "session http url edge",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindHTTP, ResourceRef: "https://example.invalid/docs", ToolRef: "WebFetch"},
			want:   "https://example.invalid/docs",
			wantOK: true,
		},
		{
			name:   "session shell edge",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindShell, ResourceRef: "git", ToolRef: "Bash"},
			want:   "git",
			wantOK: true,
		},
		{
			name:   "session mcp tool edge",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindMCPTool, ResourceRef: "github/list_issues", ToolRef: "mcp"},
			want:   "github/list_issues",
			wantOK: true,
		},
		{
			name:   "session agent task edge",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindAgentTask, ResourceRef: "research", ToolRef: "Agent"},
			want:   "research",
			wantOK: true,
		},
		{
			name:   "non-session origin skipped",
			edge:   model.EdgeObservation{OriginKind: "agent", ResourceKind: resKindFile, ResourceRef: "/repo/main.go", ToolRef: "Read"},
			wantOK: false,
		},
		{
			name:   "non-resource kind skipped",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: "mcp.server", ResourceRef: "github", ToolRef: "mcp"},
			wantOK: false,
		},
		{
			name:   "whitespace-only ref skipped",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: "   \t\n ", ToolRef: "Read"},
			wantOK: false,
		},
		{
			name:   "ref equal to tool name skipped",
			edge:   model.EdgeObservation{OriginKind: "session", ResourceKind: resKindFile, ResourceRef: "Read", ToolRef: "Read"},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := observedToolArgs(tc.edge)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("observedToolArgs(%+v) = (%q, %v), want (%q, %v)", tc.edge, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestClampP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{name: "shorter than bound", in: "hello", n: 10, want: "hello"},
		{name: "exact bound", in: "hello", n: 5, want: "hello"},
		{name: "ascii truncation", in: "abcdef", n: 3, want: "abc"},
		{name: "zero bound", in: "abcdef", n: 0, want: ""},
		{name: "drops partial 2-byte utf8 rune", in: "a\u00e9", n: 2, want: "a"},
		{name: "keeps full 2-byte utf8 rune", in: "a\u00e9", n: 3, want: "a\u00e9"},
		{name: "drops partial 4-byte utf8 rune", in: "x😀y", n: 3, want: "x"},
		{name: "keeps full 4-byte utf8 rune", in: "x😀y", n: 5, want: "x😀"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := clamp(tc.in, tc.n)
			if got != tc.want {
				t.Fatalf("clamp(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("clamp(%q, %d) produced invalid UTF-8: %x", tc.in, tc.n, got)
			}
			if len(got) > tc.n {
				t.Fatalf("clamp(%q, %d) length = %d, exceeds bound", tc.in, tc.n, len(got))
			}
		})
	}
}

func TestOnObservedEdgeAndLeaderGateP18(t *testing.T) {
	t.Parallel()

	t.Run("nil host is no-op", func(t *testing.T) {
		t.Parallel()
		m := New(WithObservedRefInspection(true))
		err := m.onObservedEdge(context.Background(), "tenant-a", model.EdgeObservation{
			OriginKind: "session", OriginRef: "sess-1", ResourceKind: resKindFile, ResourceRef: "/etc/hosts", ToolRef: "Read",
		})
		if err != nil {
			t.Fatalf("onObservedEdge with nil host returned error: %v", err)
		}
	})

	t.Run("publishes bounded guardrail observed event", func(t *testing.T) {
		t.Parallel()
		host := &p18Host{}
		m := New(WithObservedRefInspection(true))
		if err := m.Init(context.Background(), host); err != nil {
			t.Fatalf("Init: %v", err)
		}
		longRef := "/" + strings.Repeat("a", maxObservedLen+100)
		err := m.onObservedEdge(context.Background(), "tenant-a", model.EdgeObservation{
			OriginKind: "session", OriginRef: "sess-42", ResourceKind: resKindFile, ResourceRef: longRef, ToolRef: "Read",
		})
		if err != nil {
			t.Fatalf("onObservedEdge: %v", err)
		}
		if len(host.published) != 1 {
			t.Fatalf("published count = %d, want 1", len(host.published))
		}
		ev := host.published[0]
		if ev.Tenant != "tenant-a" || ev.Source != "module:"+Namespace {
			t.Fatalf("unexpected envelope metadata: tenant=%q source=%q", ev.Tenant, ev.Source)
		}
		ot, ok := event.ObservedTextOf(ev)
		if !ok {
			t.Fatalf("expected ObservedText payload, got %T", ev.Payload)
		}
		if ot.Surface != surfaceToolArgs || ot.SessionRef != "sess-42" || ot.AgentRef != "" {
			t.Fatalf("unexpected ObservedText: %+v", ot)
		}
		if len(ot.Text) != maxObservedLen || ot.ResourceRef != ot.Text {
			t.Fatalf("expected text clamped to %d and matching ResourceRef, got len=%d", maxObservedLen, len(ot.Text))
		}
	})

	t.Run("standby leader skips onEdge and wrong payload is ignored", func(t *testing.T) {
		t.Parallel()
		host := &p18Host{}
		m := New(WithObservedRefInspection(true))
		m.UseLeadership(func() bool { return false })
		if err := m.Init(context.Background(), host); err != nil {
			t.Fatalf("Init: %v", err)
		}
		edgeEv := event.FromObservation("tenant-a", "conn", model.EdgeObservation{
			OriginKind: "session", OriginRef: "sess-1", ResourceKind: resKindFile, ResourceRef: "/a/b", ToolRef: "Read",
		})
		if err := m.onEdge(context.Background(), edgeEv); err != nil {
			t.Fatalf("onEdge standby: %v", err)
		}
		if len(host.published) != 0 {
			t.Fatalf("standby should not publish, got %d", len(host.published))
		}
		m.UseLeadership(func() bool { return true })
		if err := m.onEdge(context.Background(), event.Event{Type: event.TypeCostSampled, Tenant: "tenant-a"}); err != nil {
			t.Fatalf("onEdge non-edge event: %v", err)
		}
		if len(host.published) != 0 {
			t.Fatalf("non-edge event should not publish, got %d", len(host.published))
		}
		if err := m.Stop(context.Background()); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		if !host.canceled {
			t.Fatalf("expected Stop to invoke subscription cancel")
		}
	})
}

func TestPublishCostFindingEdgeP18(t *testing.T) {
	t.Parallel()

	t.Run("nil host drops silently", func(t *testing.T) {
		t.Parallel()
		m := New()
		ctx := context.Background()
		if err := m.PublishCostSample(ctx, "t1", model.CostSample{ProviderRef: "anthropic"}); err != nil {
			t.Fatalf("PublishCostSample nil host: %v", err)
		}
		if err := m.PublishFinding(ctx, "t1", model.FindingReport{Kind: "forensic"}); err != nil {
			t.Fatalf("PublishFinding nil host: %v", err)
		}
		if err := m.PublishEdge(ctx, "t1", model.EdgeObservation{OriginRef: "a", ResourceRef: "b"}); err != nil {
			t.Fatalf("PublishEdge nil host: %v", err)
		}
	})

	t.Run("empty attribution dropped and valid payloads published", func(t *testing.T) {
		t.Parallel()
		host := &p18Host{}
		m := New()
		if err := m.Init(context.Background(), host); err != nil {
			t.Fatalf("Init: %v", err)
		}
		ctx := context.Background()

		// Dropped: neither ProviderRef nor ModelRef.
		if err := m.PublishCostSample(ctx, "t1", model.CostSample{CostMicroUSD: 100}); err != nil {
			t.Fatalf("PublishCostSample empty: %v", err)
		}
		// Dropped: empty Kind.
		if err := m.PublishFinding(ctx, "t1", model.FindingReport{Title: "no kind"}); err != nil {
			t.Fatalf("PublishFinding empty: %v", err)
		}
		// Dropped: neither OriginRef nor ResourceRef.
		if err := m.PublishEdge(ctx, "t1", model.EdgeObservation{OriginKind: "agent"}); err != nil {
			t.Fatalf("PublishEdge empty: %v", err)
		}
		if len(host.published) != 0 {
			t.Fatalf("expected 0 published events for dropped inputs, got %d", len(host.published))
		}

		if err := m.PublishCostSample(ctx, "t1", model.CostSample{ModelRef: "claude-sonnet", CostMicroUSD: 500}); err != nil {
			t.Fatalf("PublishCostSample valid: %v", err)
		}
		if err := m.PublishFinding(ctx, "t1", model.FindingReport{Kind: "forensic", Title: "advisor ran"}); err != nil {
			t.Fatalf("PublishFinding valid: %v", err)
		}
		if err := m.PublishEdge(ctx, "t1", model.EdgeObservation{OriginRef: "agent-a", ResourceRef: "agent-b"}); err != nil {
			t.Fatalf("PublishEdge valid: %v", err)
		}
		if len(host.published) != 3 {
			t.Fatalf("published count = %d, want 3", len(host.published))
		}
		if cs, ok := event.CostOf(host.published[0]); !ok || cs.ModelRef != "claude-sonnet" || cs.CostMicroUSD != 500 {
			t.Fatalf("unexpected cost event: %+v", host.published[0])
		}
		if fr, ok := event.FindingOf(host.published[1]); !ok || fr.Kind != "forensic" || fr.Title != "advisor ran" {
			t.Fatalf("unexpected finding event: %+v", host.published[1])
		}
		if eo, ok := event.EdgeOf(host.published[2]); !ok || eo.OriginRef != "agent-a" || eo.ResourceRef != "agent-b" {
			t.Fatalf("unexpected edge event: %+v", host.published[2])
		}
	})

	t.Run("propagates publish error", func(t *testing.T) {
		t.Parallel()
		wantErr := errors.New("bus closed")
		host := &p18Host{publishErr: wantErr}
		m := New()
		if err := m.Init(context.Background(), host); err != nil {
			t.Fatalf("Init: %v", err)
		}
		if err := m.PublishCostSample(context.Background(), "t1", model.CostSample{ProviderRef: "p"}); !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want %v", err, wantErr)
		}
		if err := m.PublishFinding(context.Background(), "t1", model.FindingReport{Kind: "k"}); !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want %v", err, wantErr)
		}
		if err := m.PublishEdge(context.Background(), "t1", model.EdgeObservation{OriginRef: "o"}); !errors.Is(err, wantErr) {
			t.Fatalf("got %v, want %v", err, wantErr)
		}
	})
}
