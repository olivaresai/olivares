// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tracecontext

import "testing"

const p39ValidTP = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func TestTraceContextPresentP39(t *testing.T) {
	cases := []struct {
		name string
		tc   TraceContext
		want bool
	}{
		{"zero", TraceContext{}, false},
		{"tracestate only", TraceContext{TraceState: "k=v"}, false},
		{"baggage only", TraceContext{Baggage: "a=b"}, false},
		{"traceparent only", TraceContext{TraceParent: p39ValidTP}, true},
		{"all fields", TraceContext{TraceParent: p39ValidTP, TraceState: "k=v", Baggage: "a=b"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.tc.Present(); got != tc.want {
				t.Errorf("Present() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFromHeaderMapMixedCaseAndPrecedenceP39(t *testing.T) {
	if got := FromHeaderMap(map[string]string{}); got.Present() {
		t.Fatal("empty map should not be Present()")
	}

	got := FromHeaderMap(map[string]string{
		"TRACEPARENT": p39ValidTP,
		"TraceState":  "vendor=1",
		"BaGgAgE":     "env=prod",
	})
	if got.TraceParent != p39ValidTP || got.TraceState != "vendor=1" || got.Baggage != "env=prod" {
		t.Fatalf("mixed-case extraction = %+v", got)
	}

	// Exact lowercase fast path wins when present.
	gotLower := FromHeaderMap(map[string]string{
		"traceparent": p39ValidTP,
		"TRACEPARENT": "ignored",
	})
	if gotLower.TraceParent != p39ValidTP {
		t.Fatalf("lowercase fast path = %q, want %q", gotLower.TraceParent, p39ValidTP)
	}
}

func TestFromGetterAllMembersP39(t *testing.T) {
	if got := FromGetter(nil); got != (TraceContext{}) {
		t.Fatalf("FromGetter(nil) = %+v, want zero", got)
	}

	var requested []string
	got := FromGetter(func(name string) string {
		requested = append(requested, name)
		switch name {
		case HeaderTraceParent:
			return p39ValidTP
		case HeaderTraceState:
			return "congo=t61rcWkgMzE"
		case HeaderBaggage:
			return "user=alice"
		default:
			return ""
		}
	})

	if len(requested) != 3 {
		t.Fatalf("getter called %d times, want 3", len(requested))
	}
	if got.TraceParent != p39ValidTP || got.TraceState != "congo=t61rcWkgMzE" || got.Baggage != "user=alice" {
		t.Fatalf("FromGetter() = %+v", got)
	}
}

func TestFromMetaTypesAndMissingKeysP39(t *testing.T) {
	if got := FromMeta(nil); got != (TraceContext{}) {
		t.Fatalf("FromMeta(nil) = %+v, want zero", got)
	}
	if got := FromMeta(map[string]any{}); got != (TraceContext{}) {
		t.Fatalf("FromMeta(empty) = %+v, want zero", got)
	}

	got := FromMeta(map[string]any{
		HeaderTraceParent: p39ValidTP,
		HeaderTraceState:  "v=1",
		HeaderBaggage:     "k=v",
	})
	if got.TraceParent != p39ValidTP || got.TraceState != "v=1" || got.Baggage != "k=v" {
		t.Fatalf("FromMeta(valid) = %+v", got)
	}

	nonStrings := FromMeta(map[string]any{
		HeaderTraceParent: []byte(p39ValidTP),
		HeaderTraceState:  true,
		HeaderBaggage:     123,
	})
	if nonStrings != (TraceContext{}) {
		t.Fatalf("FromMeta(non-strings) = %+v, want zero", nonStrings)
	}
}

func TestValidTraceParentBoundariesP39(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"valid flags 00", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00", true},
		{"valid flags ff", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-ff", true},
		{"too many segments", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-extra", false},
		{"short version", "0-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", false},
		{"long version", "000-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", false},
		{"trace-id 31 chars", "00-4bf92f3577b34da6a3ce929d0e0e473-00f067aa0ba902b7-01", false},
		{"trace-id 33 chars", "00-4bf92f3577b34da6a3ce929d0e0e47360-00f067aa0ba902b7-01", false},
		{"parent-id 15 chars", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b-01", false},
		{"parent-id 17 chars", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b70-01", false},
		{"parent-id uppercase", "00-4bf92f3577b34da6a3ce929d0e0e4736-00F067AA0BA902B7-01", false},
		{"flags 1 char", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-1", false},
		{"flags 3 chars", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-010", false},
		{"flags uppercase", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-0A", false},
		{"flags non-hex", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-zz", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ValidTraceParent(tc.in); got != tc.want {
				t.Errorf("ValidTraceParent(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestIsHexAndIsAllZeroHelpersP39(t *testing.T) {
	hexCases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"0123456789abcdef", true},
		{"0123456789ABCDEF", false},
		{"abcg", false},
		{"/", false},
		{":", false},
	}
	for _, tc := range hexCases {
		if got := isHex(tc.in); got != tc.want {
			t.Errorf("isHex(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	zeroCases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"0", true},
		{"00000000", true},
		{"00000001", false},
		{"a", false},
	}
	for _, tc := range zeroCases {
		if got := isAllZero(tc.in); got != tc.want {
			t.Errorf("isAllZero(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestNopCorrelatorContractP39(t *testing.T) {
	var c Correlator = NopCorrelator{}
	c.Correlate("mesh->api.example.com", TraceContext{TraceParent: p39ValidTP})
}
