// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package envconfig

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func p40MapLookup(values map[string]string) func(string) string {
	return func(k string) string {
		return values[k]
	}
}

func TestReaderGetPrecedenceAndNilHandlersP40(t *testing.T) {
	const key = "OLIVARES" + "_P40_ENVCONFIG_KEY"

	t.Setenv(key, "  from-process  ")
	if got := Get(key); got != "  from-process  " {
		t.Fatalf("Get(%q) = %q, want raw value with whitespace", key, got)
	}
	zero := Reader{}
	if got := zero.Get(key); got != "  from-process  " {
		t.Fatalf("zero Reader.Get(%q) = %q, want process env", key, got)
	}

	// Whitespace-only value from Source is non-empty, so Get returns it rather than calling Fallback.
	fallbackCalled := false
	r := Reader{
		Source: func(string) string { return "   " },
		Fallback: func(string) string {
			fallbackCalled = true
			return "fallback"
		},
	}
	if got := r.Get(key); got != "   " {
		t.Fatalf("Reader.Get with whitespace source = %q, want %q", got, "   ")
	}
	if fallbackCalled {
		t.Fatal("Fallback must not be called when Source returns a non-empty string")
	}

	// Empty Source falls through to Fallback; empty Fallback returns "".
	r.Source = func(string) string { return "" }
	if got := r.Get(key); got != "fallback" {
		t.Fatalf("Reader.Get with empty source = %q, want %q", got, "fallback")
	}
	if !fallbackCalled {
		t.Fatal("Fallback should have been called when Source returned empty string")
	}

	r.Fallback = nil
	if got := r.Get(key); got != "" {
		t.Fatalf("Reader.Get with empty source and nil fallback = %q, want empty", got)
	}
}

func TestReaderIntBoundariesAndErrorsP40(t *testing.T) {
	t.Parallel()

	const key = "OLIVARES" + "_P40_INT"
	valid := []struct {
		raw  string
		want int
	}{
		{"0", 0},
		{"-42", -42},
		{" \t-128\n ", -128},
		{strconv.Itoa(math.MaxInt32), math.MaxInt32},
		{strconv.Itoa(math.MinInt32), math.MinInt32},
	}
	for _, tc := range valid {
		r := Reader{Source: p40MapLookup(map[string]string{key: tc.raw})}
		got, err := r.Int(key, 99)
		if err != nil || got != tc.want {
			t.Errorf("Int(%q) = (%d, %v), want (%d, nil)", tc.raw, got, err, tc.want)
		}
	}

	// Empty and whitespace-only values return the caller's fallback.
	for _, raw := range []string{"", " ", "\t\r\n"} {
		r := Reader{Source: p40MapLookup(map[string]string{key: raw})}
		got, err := r.Int(key, 77)
		if err != nil || got != 77 {
			t.Errorf("Int(%q) = (%d, %v), want fallback (77, nil)", raw, got, err)
		}
	}

	// Invalid integers fail and never echo the raw value.
	for _, raw := range []string{"12.5", "12px", "--1", "9999999999999999999999999999"} {
		r := Reader{Source: p40MapLookup(map[string]string{key: raw})}
		got, err := r.Int(key, 77)
		if err == nil || got != 0 {
			t.Errorf("Int(%q) = (%d, %v), want (0, error)", raw, got, err)
			continue
		}
		if !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), raw) {
			t.Errorf("Int(%q) error = %q, want key without raw value", raw, err.Error())
		}
	}
}

func TestReaderBoolAllSpellingsAndRejectionsP40(t *testing.T) {
	t.Parallel()

	const key = "OLIVARES" + "_P40_BOOL"
	valid := []struct {
		raw  string
		want bool
	}{
		{"1", true},
		{"t", true},
		{"T", true},
		{"true", true},
		{"TRUE", true},
		{"True", true},
		{" 1\t", true},
		{"0", false},
		{"f", false},
		{"F", false},
		{"false", false},
		{"FALSE", false},
		{"False", false},
		{"\nfalse ", false},
	}
	for _, tc := range valid {
		r := Reader{Source: p40MapLookup(map[string]string{key: tc.raw})}
		got, err := r.Bool(key, !tc.want)
		if err != nil || got != tc.want {
			t.Errorf("Bool(%q) = (%v, %v), want (%v, nil)", tc.raw, got, err, tc.want)
		}
	}

	// Empty / whitespace returns fallback regardless of fallback truthiness.
	for _, fb := range []bool{true, false} {
		r := Reader{Source: p40MapLookup(map[string]string{key: " \t "})}
		got, err := r.Bool(key, fb)
		if err != nil || got != fb {
			t.Errorf("Bool(whitespace, %v) = (%v, %v), want (%v, nil)", fb, got, err, fb)
		}
	}

	// Legacy or malformed spellings must be rejected without leaking raw value.
	for _, raw := range []string{"yes", "no", "on", "off", "2", "y"} {
		r := Reader{Source: p40MapLookup(map[string]string{key: raw})}
		got, err := r.Bool(key, true)
		if err == nil || got {
			t.Errorf("Bool(%q) = (%v, %v), want (false, error)", raw, got, err)
			continue
		}
		if !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), raw) {
			t.Errorf("Bool(%q) error = %q, want key without raw value", raw, err.Error())
		}
	}
}

func TestReaderDurationValidNegativeCompoundAndErrorsP40(t *testing.T) {
	t.Parallel()

	const key = "OLIVARES" + "_P40_DUR"
	valid := []struct {
		raw  string
		want time.Duration
	}{
		{"0", 0},
		{"0s", 0},
		{"-5m30s", -(5*time.Minute + 30*time.Second)},
		{"1h2m3s4ms", time.Hour + 2*time.Minute + 3*time.Second + 4*time.Millisecond},
		{" 500us ", 500 * time.Microsecond},
	}
	for _, tc := range valid {
		r := Reader{Source: p40MapLookup(map[string]string{key: tc.raw})}
		got, err := r.Duration(key, time.Second)
		if err != nil || got != tc.want {
			t.Errorf("Duration(%q) = (%v, %v), want (%v, nil)", tc.raw, got, err, tc.want)
		}
	}

	rEmpty := Reader{Source: p40MapLookup(map[string]string{key: "   "})}
	if got, err := rEmpty.Duration(key, 42*time.Second); err != nil || got != 42*time.Second {
		t.Fatalf("Duration(whitespace) = (%v, %v), want (42s, nil)", got, err)
	}

	for _, raw := range []string{"5", "10d", "notaduration"} {
		r := Reader{Source: p40MapLookup(map[string]string{key: raw})}
		got, err := r.Duration(key, time.Second)
		if err == nil || got != 0 {
			t.Errorf("Duration(%q) = (%v, %v), want (0, error)", raw, got, err)
			continue
		}
		if !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), raw) {
			t.Errorf("Duration(%q) error = %q, want key without raw value", raw, err.Error())
		}
	}
}

func TestReaderConcurrentTypedReadsP40(t *testing.T) {
	t.Parallel()

	r := Reader{
		Source: p40MapLookup(map[string]string{
			"P40_INT":  "1024",
			"P40_BOOL": "true",
		}),
		Fallback: p40MapLookup(map[string]string{
			"P40_DUR": "750ms",
		}),
	}

	var wg sync.WaitGroup
	errs := make(chan string, 32)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if n, err := r.Int("P40_INT", 0); err != nil || n != 1024 {
				errs <- "unexpected Int"
				return
			}
			if b, err := r.Bool("P40_BOOL", false); err != nil || !b {
				errs <- "unexpected Bool"
				return
			}
			if d, err := r.Duration("P40_DUR", time.Second); err != nil || d != 750*time.Millisecond {
				errs <- "unexpected Duration"
			}
		}()
	}
	wg.Wait()
	close(errs)

	for msg := range errs {
		t.Fatal(msg)
	}
}
