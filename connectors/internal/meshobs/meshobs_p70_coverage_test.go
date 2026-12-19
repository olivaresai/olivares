// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package meshobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/tracecontext"
	"github.com/olivaresai/olivares/sdk/model"
)

type spyCorrelatorP70 struct {
	keys   []string
	traces []tracecontext.TraceContext
}

func (s *spyCorrelatorP70) Correlate(key string, tc tracecontext.TraceContext) {
	s.keys = append(s.keys, key)
	s.traces = append(s.traces, tc)
}

type spySinkP70 struct {
	obs []model.Observation
	err error
}

func (s *spySinkP70) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestMethodToModeCompleteTableP70(t *testing.T) {
	cases := []struct {
		method string
		want   model.AccessMode
	}{
		{method: "", want: model.ModeReadWrite},
		{method: "  ", want: model.ModeReadWrite},
		{method: "GET", want: model.ModeRead},
		{method: "head", want: model.ModeRead},
		{method: "OPTIONS", want: model.ModeRead},
		{method: "Trace", want: model.ModeRead},
		{method: "POST", want: model.ModeReadWrite},
		{method: "put", want: model.ModeReadWrite},
		{method: "PATCH", want: model.ModeReadWrite},
		{method: "CONNECT", want: model.ModeReadWrite},
		{method: "DELETE", want: model.ModeWrite},
		{method: "PROPFIND", want: model.ModeUnknown},
		{method: "MERGE", want: model.ModeUnknown},
	}

	for _, tc := range cases {
		if got := MethodToMode(tc.method); got != tc.want {
			t.Errorf("MethodToMode(%q) = %q, want %q", tc.method, got, tc.want)
		}
	}
}

func TestEdgeHTTPAndNonHTTPResourceFormattingP70(t *testing.T) {
	at := time.Date(2026, time.August, 1, 9, 0, 0, 0, time.UTC)

	httpRec := Record{
		OriginRef:      "  spiffe://cluster.local/ns/default/sa/agent  ",
		OriginVerified: true,
		FQDN:           "  API.OpenAI.COM ",
		Port:           443,
		Method:         "GET",
		Source:         model.SignalSource("envoy_als"),
		Tool:           "envoy.als",
		ObservedAt:     at,
	}
	httpEdge := httpRec.Edge()
	if httpEdge.OriginKind != OriginKindIdentity || httpEdge.OriginRef != "spiffe://cluster.local/ns/default/sa/agent" {
		t.Errorf("unexpected origin: %s/%s", httpEdge.OriginKind, httpEdge.OriginRef)
	}
	if httpEdge.ResourceKind != ResourceKindHTTPAPI || httpEdge.ResourceRef != "api.openai.com" {
		t.Errorf("unexpected http resource: %s/%s", httpEdge.ResourceKind, httpEdge.ResourceRef)
	}
	if httpEdge.Confidence != model.ConfidenceAttributed || httpEdge.Mode != model.ModeRead {
		t.Errorf("unexpected confidence/mode: %s/%s", httpEdge.Confidence, httpEdge.Mode)
	}

	ipv6Rec := Record{FQDN: "2001:db8::1", Port: 8443, ObservedAt: at}
	ipv6Edge := ipv6Rec.Edge()
	if ipv6Edge.ResourceKind != ResourceKindNetEndpoint || ipv6Edge.ResourceRef != "tcp://[2001:db8::1]:8443" {
		t.Errorf("unexpected ipv6 net.endpoint: %s/%s", ipv6Edge.ResourceKind, ipv6Edge.ResourceRef)
	}
	if ipv6Edge.OriginRef != "unknown" || ipv6Edge.Confidence != model.ConfidenceApproximate {
		t.Errorf("unexpected default origin/confidence: %s/%s", ipv6Edge.OriginRef, ipv6Edge.Confidence)
	}

	noPortRec := Record{FQDN: "db.internal", Port: 0}
	if got := noPortRec.Edge().ResourceRef; got != "tcp://db.internal" {
		t.Errorf("no-port ResourceRef = %q, want tcp://db.internal", got)
	}
}

func TestDenyFindingTaxonomyAndReasonRedactionP70(t *testing.T) {
	at := time.Date(2026, time.August, 2, 10, 0, 0, 0, time.UTC)
	rec := Record{
		OriginRef:    "svc.payments",
		FQDN:         "EVIL.EXAMPLE",
		Verdict:      VerdictDenied,
		DenySeverity: model.Severity("not-a-valid-severity"),
		DenyReason:   "  blocked by egress policy  ",
		OWASPLLM:     []string{"LLM06"},
		OWASPASI:     []string{"ASI02"},
		ATLAS:        []string{"AML.T0048"},
		ObservedAt:   at,
	}
	f := rec.DenyFinding()
	if f.Kind != DefaultDenyKind || f.Severity != model.SeverityMedium {
		t.Errorf("kind/severity = %s/%s, want %s/%s", f.Kind, f.Severity, DefaultDenyKind, model.SeverityMedium)
	}
	if f.SubjectKind != "net.egress" || f.SubjectRef != "evil.example" {
		t.Errorf("subject = %s/%s, want net.egress/evil.example", f.SubjectKind, f.SubjectRef)
	}
	if len(f.OWASPLLM) != 1 || len(f.OWASPASI) != 1 || len(f.ATLAS) != 1 {
		t.Errorf("taxonomy fields not preserved: %+v", f)
	}

	recTrimmed := rec
	recTrimmed.DenyReason = "blocked by egress policy"
	if f.DetailHash != recTrimmed.DenyFinding().DetailHash {
		t.Errorf("trimmed reason produced different DetailHash")
	}

	recEmptyReason := rec
	recEmptyReason.DenyReason = "   "
	if f.DetailHash == recEmptyReason.DenyFinding().DetailHash {
		t.Errorf("empty reason should produce distinct DetailHash from non-empty reason")
	}
}

func TestObservationsMalformedTraceSkipsCorrelatorP70(t *testing.T) {
	spy := &spyCorrelatorP70{}
	bad := Record{
		OriginRef:  "svc.a",
		FQDN:       "api.example.com",
		Method:     "POST",
		Trace:      tracecontext.TraceContext{TraceParent: "not-a-valid-traceparent"},
		Correlator: spy,
	}
	obs := bad.Observations()
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation, got %d", len(obs))
	}
	if len(spy.keys) != 0 {
		t.Errorf("malformed traceparent must not invoke correlator, got %v", spy.keys)
	}

	validTP := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	goodDenied := Record{
		OriginRef:  "svc.b",
		FQDN:       "blocked.example.com",
		Verdict:    VerdictDenied,
		Trace:      tracecontext.TraceContext{TraceParent: validTP, TraceState: "rojo=00f067aa0ba902b7"},
		Correlator: spy,
	}
	obsDenied := goodDenied.Observations()
	if len(obsDenied) != 1 {
		t.Fatalf("expected 1 denied observation, got %d", len(obsDenied))
	}
	if _, ok := obsDenied[0].(model.FindingReport); !ok {
		t.Fatalf("expected FindingReport for VerdictDenied, got %T", obsDenied[0])
	}
	if len(spy.keys) != 1 || spy.keys[0] != "svc.b->blocked.example.com" {
		t.Errorf("correlator keys = %v, want [svc.b->blocked.example.com]", spy.keys)
	}

	// Nil correlator with valid traceparent must default to NopCorrelator without panic.
	nilCorr := goodDenied
	nilCorr.Correlator = nil
	if got := nilCorr.Observations(); len(got) != 1 {
		t.Errorf("nil correlator observations len = %d, want 1", len(got))
	}
}

func TestEmitAllowedDeniedAndSinkErrorP70(t *testing.T) {
	sink := &spySinkP70{}
	ctx := context.Background()

	emptyFQDN := Record{OriginRef: "svc.a", FQDN: "   "}
	if err := emptyFQDN.Emit(ctx, sink); err != nil {
		t.Fatalf("empty FQDN Emit error = %v", err)
	}
	if len(sink.obs) != 0 {
		t.Fatalf("empty FQDN emitted %d observations, want 0", len(sink.obs))
	}

	allowed := Record{OriginRef: "svc.a", FQDN: "api.example.com", Method: "GET", Verdict: VerdictAllowed}
	denied := Record{OriginRef: "svc.a", FQDN: "deny.example.com", Verdict: VerdictDenied}
	if err := allowed.Emit(ctx, sink); err != nil {
		t.Fatalf("allowed Emit error = %v", err)
	}
	if err := denied.Emit(ctx, sink); err != nil {
		t.Fatalf("denied Emit error = %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("emitted %d observations, want 2", len(sink.obs))
	}
	if _, ok := sink.obs[0].(model.EdgeObservation); !ok {
		t.Errorf("first observation type = %T, want EdgeObservation", sink.obs[0])
	}
	if _, ok := sink.obs[1].(model.FindingReport); !ok {
		t.Errorf("second observation type = %T, want FindingReport", sink.obs[1])
	}

	wantErr := errors.New("sink unavailable")
	errSink := &spySinkP70{err: wantErr}
	if err := allowed.Emit(ctx, errSink); !errors.Is(err, wantErr) {
		t.Errorf("Emit with failing sink = %v, want %v", err, wantErr)
	}
}
