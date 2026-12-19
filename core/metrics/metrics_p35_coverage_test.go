// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package metrics

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

type p35FailWriter struct {
	limit int
	wrote int
	err   error
}

func (w *p35FailWriter) Write(p []byte) (int, error) {
	if w.wrote+len(p) > w.limit {
		return 0, w.err
	}
	w.wrote += len(p)
	return len(p), nil
}

func TestEscapeAndFormatFloatP35(t *testing.T) {
	if got := escapeLabelValue(`plain`); got != "plain" {
		t.Errorf("escapeLabelValue plain = %q", got)
	}
	if got := escapeLabelValue("a\\b\"c\nd"); got != `a\\b\"c\nd` {
		t.Errorf("escapeLabelValue special = %q", got)
	}
	// HELP escapes backslash and newline, but leaves double quotes unescaped.
	if got := escapeHelp("say \"hi\" \\ \nnext"); got != `say "hi" \\ \nnext` {
		t.Errorf("escapeHelp special = %q", got)
	}

	floatCases := []struct {
		v    float64
		want string
	}{
		{0, "0"},
		{42, "42"},
		{-7, "-7"},
		{1.25, "1.25"},
		{math.Inf(1), "+Inf"},
		{math.Inf(-1), "-Inf"},
		{math.NaN(), "NaN"},
	}
	for _, tc := range floatCases {
		if got := formatFloat(tc.v); got != tc.want {
			t.Errorf("formatFloat(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestCounterAndGaugeLifecycleP35(t *testing.T) {
	r := New("1.0.3", time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC))

	// Labelless counter and gauge with zero observations emit explicit 0 sample.
	emptyC := r.Counter("p35_empty_total", "Empty counter")
	emptyG := r.Gauge("p35_empty_gauge", "Empty gauge")
	_ = emptyC
	_ = emptyG

	c := r.CounterVec("p35_requests_total", "Total requests", "method", "code")
	c.Inc("GET", "200")
	c.Add(2.5, "GET", "200")
	c.Add(-10, "GET", "200")        // negative delta ignored
	c.Add(math.NaN(), "GET", "200") // NaN ignored
	c.Inc("POST", "201")

	g := r.GaugeVec("p35_inflight", "Inflight work", "queue")
	g.Set(5, "alpha")
	g.Inc("alpha")
	g.Dec("alpha")
	g.Add(-2.5, "alpha")

	var buf bytes.Buffer
	if err := r.WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"# TYPE p35_empty_total counter\np35_empty_total 0\n",
		"# TYPE p35_empty_gauge gauge\np35_empty_gauge 0\n",
		`p35_requests_total{method="GET",code="200"} 3.5`,
		`p35_requests_total{method="POST",code="201"} 1`,
		`p35_inflight{queue="alpha"} 2.5`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("exposition missing %q", want)
		}
	}
}

func TestHistogramCumulativeBucketsP35(t *testing.T) {
	r := New("1.0.3", time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC))
	// Supply unsorted buckets to verify HistogramVec sorts them ascending.
	h := r.HistogramVec("p35_latency_seconds", "Request latency", []float64{1.0, 0.1, 0.5}, "route")
	h.Observe(0.05, "/health")
	h.Observe(0.5, "/health")
	h.Observe(2.5, "/health") // exceeds all finite bounds -> +Inf only

	var buf bytes.Buffer
	if err := r.WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()
	wantBlock := strings.Join([]string{
		"# HELP p35_latency_seconds Request latency",
		"# TYPE p35_latency_seconds histogram",
		`p35_latency_seconds_bucket{route="/health",le="0.1"} 1`,
		`p35_latency_seconds_bucket{route="/health",le="0.5"} 2`,
		`p35_latency_seconds_bucket{route="/health",le="1"} 2`,
		`p35_latency_seconds_bucket{route="/health",le="+Inf"} 3`,
		`p35_latency_seconds_sum{route="/health"} 3.05`,
		`p35_latency_seconds_count{route="/health"} 3`,
	}, "\n")
	if !strings.Contains(out, wantBlock) {
		t.Fatalf("histogram exposition mismatch;\nwant block:\n%s\ngot:\n%s", wantBlock, out)
	}
}

func TestRegistryIdempotencyAndDeterministicOrderP35(t *testing.T) {
	r := New(`1.0.3-"dev"`, time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC))

	c1 := r.Counter("p35_z_total", "Z counter")
	c2 := r.Counter("p35_z_total", "Different help ignored")
	if c1 != c2 {
		t.Fatalf("Counter registration should be idempotent")
	}
	g1 := r.Gauge("p35_a_gauge", "A gauge")
	g2 := r.Gauge("p35_a_gauge", "Ignored")
	if g1 != g2 {
		t.Fatalf("Gauge registration should be idempotent")
	}
	h1 := r.HistogramVec("p35_m_hist", "M hist", []float64{1})
	h2 := r.HistogramVec("p35_m_hist", "Ignored", []float64{2})
	if h1 != h2 {
		t.Fatalf("HistogramVec registration should be idempotent")
	}

	var buf bytes.Buffer
	if err := r.WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()
	idxA := strings.Index(out, "# TYPE p35_a_gauge")
	idxM := strings.Index(out, "# TYPE p35_m_hist")
	idxZ := strings.Index(out, "# TYPE p35_z_total")
	if idxA < 0 || idxM < 0 || idxZ < 0 || idxA >= idxM || idxM >= idxZ {
		t.Fatalf("families not sorted deterministically: a=%d m=%d z=%d", idxA, idxM, idxZ)
	}
	if !strings.Contains(out, `olivares_build_info{version="1.0.3-\"dev\""} 1`) {
		t.Errorf("build info version label not properly escaped")
	}
	if ContentType != "text/plain; version=0.0.4; charset=utf-8" {
		t.Errorf("unexpected ContentType: %q", ContentType)
	}
}

func TestExpoWriterStickyErrorAndFuncCollectorP35(t *testing.T) {
	r := New("1.0.3", time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC))
	calls := 0
	r.RegisterFunc("p35_live_status", func(w io.Writer) {
		calls++
		_, _ = io.WriteString(w, "# HELP p35_live_status Live gauge.\n# TYPE p35_live_status gauge\np35_live_status 1\n")
	})
	// Duplicate RegisterFunc keeps first.
	r.RegisterFunc("p35_live_status", func(w io.Writer) {
		calls += 100
	})

	var okBuf bytes.Buffer
	if err := r.WritePrometheus(&okBuf); err != nil {
		t.Fatalf("WritePrometheus ok: %v", err)
	}
	if calls != 1 || !strings.Contains(okBuf.String(), "p35_live_status 1\n") {
		t.Fatalf("RegisterFunc calls=%d, output missing p35_live_status", calls)
	}

	sentinel := errors.New("disk full")
	fw := &p35FailWriter{limit: 32, err: sentinel}
	if err := r.WritePrometheus(fw); !errors.Is(err, sentinel) {
		t.Fatalf("WritePrometheus with failing writer = %v, want %v", err, sentinel)
	}
}
