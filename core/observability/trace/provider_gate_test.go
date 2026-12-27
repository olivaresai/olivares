// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// The exporter is built before the engine reads its license, so whether it delivers is asked
// for each span: a provider that may not deliver says it is off and records nothing, and says
// that a collector waits for nothing.
func TestAnExporterDeliversOnlyWhileItMay(t *testing.T) {
	spans := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	may := false
	p := &Provider{tracer: tp.Tracer("test"), enabled: true, allowed: func() bool { return may }, tp: tp}
	base, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	p.propagator = base.propagator
	serve := func() (sc oteltrace.SpanContext) {
		h := p.HTTPMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			sc = oteltrace.SpanContextFromContext(r.Context())
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil))
		return sc
	}
	run := func() { p.InvokeAgent("claude", "run-1").End() }

	run()
	if sc := serve(); sc.IsValid() || p.Enabled() || p.Settings().Enabled || !p.Withheld() {
		t.Fatal("a provider that may not deliver recorded a span or says it exports")
	}
	if n := len(spans.GetSpans()); n != 0 {
		t.Fatalf("%d spans were recorded for a collector that gets nothing", n)
	}
	may = true
	run()
	if sc := serve(); !sc.IsValid() || !p.Enabled() || !p.Settings().Enabled || p.Withheld() {
		t.Fatal("a provider that may deliver again did not start to")
	}
	if n := len(spans.GetSpans()); n != 2 {
		t.Fatalf("recorded %d spans, want the agent's and the request's", n)
	}
}

// A provider that exports nothing may still give a request a trace of its own; a request that
// came with one keeps it.
func TestARequestWithoutATraceGetsTheProvidersOwn(t *testing.T) {
	p, err := New(context.Background(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	p.ownContext = func(ctx context.Context) context.Context { asked++; return ctx }
	h := p.HTTPMiddleware(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil))
	if asked != 1 {
		t.Fatalf("the provider's own context was asked for %d times, want 1", asked)
	}
}
