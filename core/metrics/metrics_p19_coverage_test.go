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

type p19FailWriter struct {
	err error
}

func (f p19FailWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestRegistryIdempotencyAndBuiltinFamiliesP19(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)
	reg := New(`1.0.3"test`, start)

	c1 := reg.Counter("p19_requests_total", "Total requests.")
	c2 := reg.Counter("p19_requests_total", "Ignored duplicate help.")
	if c1 != c2 {
		t.Fatal("Counter registration was not idempotent")
	}
	g1 := reg.Gauge("p19_depth", "Queue depth.")
	g2 := reg.Gauge("p19_depth", "Ignored.")
	if g1 != g2 {
		t.Fatal("Gauge registration was not idempotent")
	}
	h1 := reg.HistogramVec("p19_latency_seconds", "Latency.", []float64{0.5, 0.1}, "route")
	h2 := reg.HistogramVec("p19_latency_seconds", "Ignored.", []float64{1.0}, "route")
	if h1 != h2 {
		t.Fatal("HistogramVec registration was not idempotent")
	}

	customCalls := 0
	reg.RegisterFunc("p19_custom_gauge", func(w io.Writer) {
		customCalls++
		_, _ = io.WriteString(w, "# HELP p19_custom_gauge Custom.\n# TYPE p19_custom_gauge gauge\np19_custom_gauge 7\n")
	})
	// Duplicate RegisterFunc keeps first.
	reg.RegisterFunc("p19_custom_gauge", func(w io.Writer) {
		_, _ = io.WriteString(w, "p19_custom_gauge 999\n")
	})

	var buf bytes.Buffer
	if err := reg.WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()
	if customCalls != 1 {
		t.Fatalf("customCalls = %d, want 1", customCalls)
	}
	for _, want := range []string{
		`olivares_build_info{version="1.0.3\"test"} 1`,
		"olivares_process_start_time_seconds ",
		"olivares_uptime_seconds ",
		"go_goroutines ",
		"go_gc_cycles_total ",
		"p19_custom_gauge 7\n",
		"p19_requests_total 0\n",
		"p19_depth 0\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("exposition missing %q", want)
		}
	}
}

func TestCounterGaugeHistogramExpositionP19(t *testing.T) {
	t.Parallel()

	reg := New("1.0.3", time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC))

	c := reg.CounterVec("p19_events_total", "Events\nwith \\slash and \"quote\".", "kind")
	c.Inc("b")
	c.Add(2.5, "a")
	c.Add(-5, "a")         // ignored
	c.Add(math.NaN(), "a") // ignored

	// Labeled counter with no observations emits header only.
	_ = reg.CounterVec("p19_empty_labeled_total", "Empty labeled.", "kind")

	g := reg.GaugeVec("p19_temp", "Temperature.", "zone")
	g.Set(10, "west")
	g.Inc("west")
	g.Dec("west")
	g.Add(-2.5, "west")

	h := reg.HistogramVec("p19_dur_seconds", "Duration.", []float64{1.0, 0.2}, "op")
	h.Observe(0.1, "read")
	h.Observe(0.5, "read")
	h.Observe(2.0, "read")

	var buf bytes.Buffer
	if err := reg.WritePrometheus(&buf); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := buf.String()

	for _, want := range []string{
		`# HELP p19_events_total Events\nwith \\slash and "quote".`,
		`p19_events_total{kind="a"} 2.5`,
		`p19_events_total{kind="b"} 1`,
		`# TYPE p19_empty_labeled_total counter`,
		`p19_temp{zone="west"} 7.5`,
		`p19_dur_seconds_bucket{op="read",le="0.2"} 1`,
		`p19_dur_seconds_bucket{op="read",le="1"} 2`,
		`p19_dur_seconds_bucket{op="read",le="+Inf"} 3`,
		`p19_dur_seconds_sum{op="read"} 2.6`,
		`p19_dur_seconds_count{op="read"} 3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("exposition missing %q\nfull output:\n%s", want, out)
		}
	}
}

func TestEscapingAndFormatFloatP19(t *testing.T) {
	t.Parallel()

	if got := escapeLabelValue("plain"); got != "plain" {
		t.Fatalf("escapeLabelValue(plain) = %q", got)
	}
	if got := escapeLabelValue("a\\b\"c\nd"); got != `a\\b\"c\nd` {
		t.Fatalf("escapeLabelValue special = %q", got)
	}
	if got := escapeHelp("plain \"quote\""); got != `plain "quote"` {
		t.Fatalf("escapeHelp(plain) = %q", got)
	}
	if got := escapeHelp("line1\n\\slash\"q\""); got != `line1\n\\slash"q"` {
		t.Fatalf("escapeHelp special = %q", got)
	}

	floatCases := []struct {
		v    float64
		want string
	}{
		{math.Inf(1), "+Inf"},
		{math.Inf(-1), "-Inf"},
		{math.NaN(), "NaN"},
		{0, "0"},
		{42, "42"},
		{-7, "-7"},
		{1.25, "1.25"},
		{1e16, "1e+16"},
	}
	for _, tc := range floatCases {
		if got := formatFloat(tc.v); got != tc.want {
			t.Errorf("formatFloat(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}

	b := base{labelNames: []string{"a", "b"}}
	if got := b.labelString([]string{"only-a"}, [2]string{"le", "+Inf"}); got != `{a="only-a",le="+Inf"}` {
		t.Fatalf("labelString = %q", got)
	}
}

func TestWritePrometheusErrorPropagationP19(t *testing.T) {
	t.Parallel()

	reg := New("1.0.3", time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC))
	sentinel := errors.New("write boom")
	err := reg.WritePrometheus(p19FailWriter{err: sentinel})
	if !errors.Is(err, sentinel) {
		t.Fatalf("WritePrometheus err = %v, want %v", err, sentinel)
	}
}
