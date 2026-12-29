// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package metrics

import (
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRegistryIdempotentRegistration(t *testing.T) {
	r := New("v1.0.0", time.Unix(1_700_000_000, 0))

	c1 := r.Counter("olivares_idemp_counter_total", "first")
	c2 := r.Counter("olivares_idemp_counter_total", "second")
	if c1 != c2 {
		t.Fatal("duplicate Counter registration returned a different instance")
	}

	cv1 := r.CounterVec("olivares_idemp_cvec_total", "first", "op")
	cv2 := r.CounterVec("olivares_idemp_cvec_total", "second", "op")
	if cv1 != cv2 {
		t.Fatal("duplicate CounterVec registration returned a different instance")
	}

	g1 := r.Gauge("olivares_idemp_gauge", "first")
	g2 := r.Gauge("olivares_idemp_gauge", "second")
	if g1 != g2 {
		t.Fatal("duplicate Gauge registration returned a different instance")
	}

	gv1 := r.GaugeVec("olivares_idemp_gvec", "first", "state")
	gv2 := r.GaugeVec("olivares_idemp_gvec", "second", "state")
	if gv1 != gv2 {
		t.Fatal("duplicate GaugeVec registration returned a different instance")
	}

	h1 := r.HistogramVec("olivares_idemp_hist", "first", []float64{1, 0.1}, "kind")
	h2 := r.HistogramVec("olivares_idemp_hist", "second", []float64{2}, "kind")
	if h1 != h2 {
		t.Fatal("duplicate HistogramVec registration returned a different instance")
	}

	calls := 0
	r.RegisterFunc("olivares_idemp_fn", func(w io.Writer) {
		calls++
		_, _ = w.Write([]byte("# TYPE olivares_idemp_fn gauge\nolivares_idemp_fn 1\n"))
	})
	r.RegisterFunc("olivares_idemp_fn", func(w io.Writer) {
		calls += 100
	})
	var sb strings.Builder
	if err := r.WritePrometheus(&sb); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	if calls != 1 {
		t.Fatalf("duplicate RegisterFunc invoked second handler: calls = %d, want 1", calls)
	}
}

func TestZeroSeriesAndNaNHandling(t *testing.T) {
	r := New("v1.0.0", time.Unix(0, 0))
	cUnlabeled := r.Counter("olivares_zero_unlabeled_total", "unlabeled counter")
	cUnlabeled.Add(math.NaN())
	cUnlabeled.Add(-1)
	r.CounterVec("olivares_zero_labeled_total", "labeled counter", "code")
	r.Gauge("olivares_zero_unlabeled_gauge", "unlabeled gauge")
	r.GaugeVec("olivares_zero_labeled_gauge", "labeled gauge", "state")

	var sb strings.Builder
	if err := r.WritePrometheus(&sb); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := sb.String()

	if !strings.Contains(out, "olivares_zero_unlabeled_total 0\n") {
		t.Errorf("missing 0 sample for unlabeled counter:\n%s", out)
	}
	if !strings.Contains(out, "# TYPE olivares_zero_labeled_total counter\n") {
		t.Errorf("missing header for labeled counter:\n%s", out)
	}
	if strings.Contains(out, "olivares_zero_labeled_total{") {
		t.Errorf("unobserved labeled counter emitted a sample:\n%s", out)
	}
	if !strings.Contains(out, "olivares_zero_unlabeled_gauge 0\n") {
		t.Errorf("missing 0 sample for unlabeled gauge:\n%s", out)
	}
	if strings.Contains(out, "olivares_zero_labeled_gauge{") {
		t.Errorf("unobserved labeled gauge emitted a sample:\n%s", out)
	}
}

func TestGaugeVecSetAndSortedSeries(t *testing.T) {
	r := New("v1.0.0", time.Unix(0, 0))
	g := r.GaugeVec("olivares_pool_size", "pool size", "pool")
	g.Set(10, "zeta")
	g.Add(-2.5, "zeta")
	g.Set(3, "alpha")
	g.Inc("alpha")
	g.Dec("alpha")

	var sb strings.Builder
	if err := r.WritePrometheus(&sb); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := sb.String()

	alphaIdx := strings.Index(out, `olivares_pool_size{pool="alpha"} 3`)
	zetaIdx := strings.Index(out, `olivares_pool_size{pool="zeta"} 7.5`)
	if alphaIdx < 0 || zetaIdx < 0 || alphaIdx > zetaIdx {
		t.Fatalf("gauge series missing or unsorted (alpha=%d, zeta=%d):\n%s", alphaIdx, zetaIdx, out)
	}
}

func TestHistogramUnsortedBucketsBoundaryAndLabelless(t *testing.T) {
	r := New("v1.0.0", time.Unix(0, 0))
	// Unsorted buckets must be sorted ascending without mutating caller slice.
	inBuckets := []float64{1.0, 0.25, 0.5}
	h := r.HistogramVec("olivares_latency_seconds", "latency", inBuckets)
	if inBuckets[0] != 1.0 {
		t.Fatal("HistogramVec mutated caller bucket slice")
	}
	h.Observe(0.25) // exact boundary <= 0.25
	h.Observe(0.5)  // exact boundary <= 0.5
	h.Observe(5.0)  // exceeds all finite bounds -> +Inf only

	var sb strings.Builder
	if err := r.WritePrometheus(&sb); err != nil {
		t.Fatalf("WritePrometheus: %v", err)
	}
	out := sb.String()

	for _, want := range []string{
		`olivares_latency_seconds_bucket{le="0.25"} 1`,
		`olivares_latency_seconds_bucket{le="0.5"} 2`,
		`olivares_latency_seconds_bucket{le="1"} 2`,
		`olivares_latency_seconds_bucket{le="+Inf"} 3`,
		`olivares_latency_seconds_sum 5.75`,
		`olivares_latency_seconds_count 3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("histogram exposition missing %q:\n%s", want, out)
		}
	}
}

func TestFormatFloatAndEscapingEdgeCases(t *testing.T) {
	floatCases := []struct {
		in   float64
		want string
	}{
		{math.Inf(1), "+Inf"},
		{math.Inf(-1), "-Inf"},
		{math.NaN(), "NaN"},
		{-42, "-42"},
		{1e16, "1e+16"},
		{0.125, "0.125"},
	}
	for _, tc := range floatCases {
		if got := formatFloat(tc.in); got != tc.want {
			t.Errorf("formatFloat(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := escapeHelp("plain text"); got != "plain text" {
		t.Errorf("escapeHelp fast path = %q", got)
	}
	if got := escapeHelp("line1\nline2\\end \"q\""); got != `line1\nline2\\end "q"` {
		t.Errorf("escapeHelp = %q", got)
	}
	if got := escapeLabelValue("plain"); got != "plain" {
		t.Errorf("escapeLabelValue fast path = %q", got)
	}
	if got := escapeLabelValue("a\\b\"c\nd"); got != `a\\b\"c\nd` {
		t.Errorf("escapeLabelValue = %q", got)
	}
}

func TestWritePrometheusPropagatesWriterError(t *testing.T) {
	r := New("v1.0.0", time.Unix(0, 0))
	r.Counter("olivares_err_total", "err test").Inc()
	r.RegisterFunc("olivares_fn_err", func(w io.Writer) {
		_, _ = w.Write([]byte("olivares_fn_err 1\n"))
	})

	wantErr := errors.New("broken pipe")
	err := r.WritePrometheus(&failingWriter{failAfter: 16, err: wantErr})
	if !errors.Is(err, wantErr) {
		t.Fatalf("WritePrometheus error = %v, want %v", err, wantErr)
	}
}

func TestRegistryConcurrentUpdatesAndScrapes(t *testing.T) {
	r := New("v1.0.0", time.Unix(1_700_000_000, 0))
	c := r.CounterVec("olivares_conc_total", "conc", "worker")
	g := r.GaugeVec("olivares_conc_gauge", "conc", "worker")
	h := r.HistogramVec("olivares_conc_hist", "conc", []float64{0.1, 1.0}, "worker")

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				c.Inc(id)
				g.Set(float64(j), id)
				h.Observe(0.05*float64(j), id)
			}
		}(string(rune('a' + i)))
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var sb strings.Builder
			if err := r.WritePrometheus(&sb); err != nil {
				t.Errorf("concurrent WritePrometheus: %v", err)
			}
		}()
	}
	wg.Wait()

	var sb strings.Builder
	if err := r.WritePrometheus(&sb); err != nil {
		t.Fatalf("final WritePrometheus: %v", err)
	}
	if !strings.Contains(sb.String(), `olivares_conc_total{worker="a"} 25`) {
		t.Fatalf("unexpected concurrent counter total:\n%s", sb.String())
	}
}

// A page written while requests are observed is of one moment: the buckets of a histogram never pass its count, and
// the +Inf bucket and _count are the same number. Run with -race, it also fails when a scrape reads what Observe changes.
func TestAScrapeDuringObserveAddsUp(t *testing.T) {
	r := New("v1.0.0", time.Unix(1_700_000_000, 0))
	h := r.HistogramVec("olivares_busy_hist", "busy", []float64{1, 2, 3, 4, 5, 6, 7, 8}, "worker")
	h.Observe(8, "a")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					h.Observe(8, "a") // the last bucket, written after the others
				}
			}
		})
	}
	defer wg.Wait()
	defer close(stop)

	for range 500 {
		var sb strings.Builder
		if err := r.WritePrometheus(&sb); err != nil {
			t.Fatal(err)
		}
		last, inf, count, sum := "", "", "", ""
		for line := range strings.Lines(sb.String()) {
			name, value, _ := strings.Cut(strings.TrimSpace(line), "} ")
			switch name {
			case `olivares_busy_hist_bucket{worker="a",le="8"`:
				last = value
			case `olivares_busy_hist_bucket{worker="a",le="+Inf"`:
				inf = value
			case `olivares_busy_hist_count{worker="a"`:
				count = value
			case `olivares_busy_hist_sum{worker="a"`:
				sum = value
			}
		}
		observed, err := strconv.ParseUint(count, 10, 64)
		if err != nil {
			t.Fatalf("no count in\n%s", sb.String())
		}
		if last != count || inf != count || sum != formatFloat(8*float64(observed)) {
			t.Fatalf("the scrape does not add up: le=8 %s, le=+Inf %s, count %s, sum %s", last, inf, count, sum)
		}
	}
}

type failingWriter struct {
	written   int
	failAfter int
	err       error
}

func (f *failingWriter) Write(p []byte) (int, error) {
	if f.written >= f.failAfter {
		return 0, f.err
	}
	rem := f.failAfter - f.written
	if len(p) <= rem {
		f.written += len(p)
		return len(p), nil
	}
	f.written += rem
	return rem, f.err
}
