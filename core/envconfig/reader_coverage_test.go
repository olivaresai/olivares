// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package envconfig

import (
	"testing"
	"time"
)

func TestGetDirectAndWhitespace(t *testing.T) {
	const key = "OLIVARES" + "_TEST_GET_DIRECT"
	cases := []struct {
		name string
		val  string
	}{
		{name: "empty", val: ""},
		{name: "plain", val: "enabled"},
		{name: "preserved whitespace", val: " \tvalue \n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(key, tc.val)
			if got := Get(key); got != tc.val {
				t.Fatalf("Get(%q) = %q, want %q", key, got, tc.val)
			}
		})
	}
}

func TestReaderGetPrecedenceMatrix(t *testing.T) {
	const key = "OLIVARES" + "_TEST_PRECEDENCE"
	cases := []struct {
		name     string
		envVal   string
		source   func(string) string
		fallback func(string) string
		want     string
	}{
		{
			name:   "nil source and nil fallback reads process env",
			envVal: "from-env",
			want:   "from-env",
		},
		{
			name:   "nil source and nil fallback returns empty when unset",
			envVal: "",
			want:   "",
		},
		{
			name:     "injected source empty falls back to fallback",
			source:   func(string) string { return "" },
			fallback: func(string) string { return "from-fallback" },
			want:     "from-fallback",
		},
		{
			name:     "injected source empty with nil fallback returns empty",
			source:   func(string) string { return "" },
			fallback: nil,
			want:     "",
		},
		{
			name:     "whitespace source is non-empty and does not fall back",
			source:   func(string) string { return "   " },
			fallback: func(string) string { return "from-fallback" },
			want:     "   ",
		},
		{
			name:     "injected source value overrides process env and fallback",
			envVal:   "from-env",
			source:   func(string) string { return "from-source" },
			fallback: func(string) string { return "from-fallback" },
			want:     "from-source",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(key, tc.envVal)
			r := Reader{Source: tc.source, Fallback: tc.fallback}
			if got := r.Get(key); got != tc.want {
				t.Fatalf("Get(%q) = %q, want %q", key, got, tc.want)
			}
		})
	}
}

func TestReaderIntEdgeCases(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		fallback int
		want     int
		wantErr  bool
	}{
		{name: "empty uses fallback", raw: "", fallback: 42, want: 42},
		{name: "whitespace uses fallback", raw: " \t\n ", fallback: -7, want: -7},
		{name: "zero", raw: "0", fallback: 5, want: 0},
		{name: "negative", raw: " -128 ", fallback: 5, want: -128},
		{name: "explicit plus", raw: "+99", fallback: 5, want: 99},
		{name: "float rejected", raw: "3.14", fallback: 5, wantErr: true},
		{name: "hex rejected", raw: "0x10", fallback: 5, wantErr: true},
		{name: "trailing garbage rejected", raw: "12ms", fallback: 5, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Reader{Source: func(string) string { return tc.raw }}
			got, err := r.Int("OLIVARES_TEST_INT", tc.fallback)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Int(%q) err = %v, wantErr=%v", tc.raw, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("Int(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

func TestReaderBoolSpellings(t *testing.T) {
	cases := []struct {
		raw      string
		fallback bool
		want     bool
		wantErr  bool
	}{
		{raw: "", fallback: true, want: true},
		{raw: " \t ", fallback: false, want: false},
		{raw: "1", fallback: false, want: true},
		{raw: "t", fallback: false, want: true},
		{raw: "T", fallback: false, want: true},
		{raw: "true", fallback: false, want: true},
		{raw: "TRUE", fallback: false, want: true},
		{raw: " True ", fallback: false, want: true},
		{raw: "0", fallback: true, want: false},
		{raw: "f", fallback: true, want: false},
		{raw: "F", fallback: true, want: false},
		{raw: "false", fallback: true, want: false},
		{raw: "FALSE", fallback: true, want: false},
		{raw: "\tFalse\n", fallback: true, want: false},
		{raw: "yes", fallback: false, wantErr: true},
		{raw: "no", fallback: true, wantErr: true},
		{raw: "on", fallback: false, wantErr: true},
		{raw: "off", fallback: true, wantErr: true},
		{raw: "2", fallback: false, wantErr: true},
	}
	for _, tc := range cases {
		t.Run("raw="+tc.raw, func(t *testing.T) {
			r := Reader{Source: func(string) string { return tc.raw }}
			got, err := r.Bool("OLIVARES_TEST_BOOL", tc.fallback)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Bool(%q) err = %v, wantErr=%v", tc.raw, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("Bool(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestReaderDurationEdgeCases(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		fallback time.Duration
		want     time.Duration
		wantErr  bool
	}{
		{name: "empty uses fallback", raw: "", fallback: 5 * time.Second, want: 5 * time.Second},
		{name: "whitespace uses fallback", raw: "  \n ", fallback: 2 * time.Minute, want: 2 * time.Minute},
		{name: "zero", raw: "0", fallback: time.Second, want: 0},
		{name: "negative duration", raw: " -5s ", fallback: time.Second, want: -5 * time.Second},
		{name: "compound duration", raw: "1h30m15s", fallback: time.Second, want: time.Hour + 30*time.Minute + 15*time.Second},
		{name: "microseconds", raw: "500us", fallback: time.Second, want: 500 * time.Microsecond},
		{name: "unsupported unit days", raw: "1d", fallback: time.Second, wantErr: true},
		{name: "missing unit", raw: "100", fallback: time.Second, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Reader{Source: func(string) string { return tc.raw }}
			got, err := r.Duration("OLIVARES_TEST_DUR", tc.fallback)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Duration(%q) err = %v, wantErr=%v", tc.raw, err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("Duration(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}
