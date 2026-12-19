// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tracecontext

import "testing"

func TestValidTraceParentCoverage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{
			name: "valid minimum non-zero ids",
			in:   "00-00000000000000000000000000000001-0000000000000001-00",
			want: true,
		},
		{
			name: "valid max hex digits",
			in:   "00-ffffffffffffffffffffffffffffffff-ffffffffffffffff-ff",
			want: true,
		},
		{
			name: "too many segments",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra",
			want: false,
		},
		{
			name: "long trace id",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e47360-00f067aa0ba902b7-01",
			want: false,
		},
		{
			name: "short parent id",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b-01",
			want: false,
		},
		{
			name: "long parent id",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b70-01",
			want: false,
		},
		{
			name: "uppercase parent id",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00F067AA0BA902B7-01",
			want: false,
		},
		{
			name: "short flags",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-1",
			want: false,
		},
		{
			name: "long flags",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-001",
			want: false,
		},
		{
			name: "uppercase flags",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-0A",
			want: false,
		},
		{
			name: "non-hex flags",
			in:   "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-zz",
			want: false,
		},
		{
			name: "whitespace around value",
			in:   " 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidTraceParent(tc.in); got != tc.want {
				t.Fatalf("ValidTraceParent(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestIsHexAndIsAllZeroCoverage(t *testing.T) {
	hexCases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"digits only", "0123456789", true},
		{"lowercase hex", "abcdef", true},
		{"mixed valid", "0a1b2c3d4e5f", true},
		{"uppercase rejected", "0A", false},
		{"letter g rejected", "0g", false},
		{"dash rejected", "00-11", false},
	}
	for _, tc := range hexCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isHex(tc.in); got != tc.want {
				t.Fatalf("isHex(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	zeroCases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty string", "", true},
		{"single zero", "0", true},
		{"many zeros", "00000000", true},
		{"trailing non-zero", "00000001", false},
		{"leading non-zero", "a0000000", false},
	}
	for _, tc := range zeroCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isAllZero(tc.in); got != tc.want {
				t.Fatalf("isAllZero(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestFromHeaderMapAndMetaCoverage(t *testing.T) {
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

	headerCases := []struct {
		name    string
		headers map[string]string
		want    TraceContext
		present bool
	}{
		{
			name:    "empty map",
			headers: map[string]string{},
			want:    TraceContext{},
			present: false,
		},
		{
			name: "all mixed case",
			headers: map[string]string{
				"TRACEPARENT": tp,
				"TraceState":  "vendor=1",
				"BAGGAGE":     "k=v",
			},
			want: TraceContext{
				TraceParent: tp,
				TraceState:  "vendor=1",
				Baggage:     "k=v",
			},
			present: true,
		},
		{
			name: "only tracestate and baggage without traceparent",
			headers: map[string]string{
				"tracestate": "vendor=1",
				"baggage":    "k=v",
			},
			want: TraceContext{
				TraceState: "vendor=1",
				Baggage:    "k=v",
			},
			present: false,
		},
	}
	for _, tc := range headerCases {
		t.Run("headers/"+tc.name, func(t *testing.T) {
			got := FromHeaderMap(tc.headers)
			if got != tc.want {
				t.Fatalf("FromHeaderMap() = %+v, want %+v", got, tc.want)
			}
			if got.Present() != tc.present {
				t.Fatalf("Present() = %v, want %v", got.Present(), tc.present)
			}
		})
	}

	metaCases := []struct {
		name    string
		meta    map[string]any
		want    TraceContext
		present bool
	}{
		{
			name:    "empty map",
			meta:    map[string]any{},
			want:    TraceContext{},
			present: false,
		},
		{
			name: "all string fields",
			meta: map[string]any{
				HeaderTraceParent: tp,
				HeaderTraceState:  "s=1",
				HeaderBaggage:     "b=2",
			},
			want: TraceContext{
				TraceParent: tp,
				TraceState:  "s=1",
				Baggage:     "b=2",
			},
			present: true,
		},
		{
			name: "non-string values ignored",
			meta: map[string]any{
				HeaderTraceParent: 123,
				HeaderTraceState:  true,
				HeaderBaggage:     []string{"a"},
			},
			want:    TraceContext{},
			present: false,
		},
	}
	for _, tc := range metaCases {
		t.Run("meta/"+tc.name, func(t *testing.T) {
			got := FromMeta(tc.meta)
			if got != tc.want {
				t.Fatalf("FromMeta() = %+v, want %+v", got, tc.want)
			}
			if got.Present() != tc.present {
				t.Fatalf("Present() = %v, want %v", got.Present(), tc.present)
			}
		})
	}
}
