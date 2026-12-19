// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package siemsink

import (
	"testing"
	"time"
)

func TestKindValid(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		want bool
	}{
		{name: "https", kind: KindHTTPS, want: true},
		{name: "splunk_hec", kind: KindSplunkHEC, want: true},
		{name: "sentinel_dcr", kind: KindSentinelDCR, want: true},
		{name: "datadog", kind: KindDatadog, want: true},
		{name: "newrelic", kind: KindNewRelic, want: true},
		{name: "zero_value_denied", kind: "", want: false},
		{name: "unknown_kind", kind: Kind("elasticsearch"), want: false},
		{name: "uppercase_rejected", kind: Kind("HTTPS"), want: false},
		{name: "whitespace_rejected", kind: Kind(" https "), want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.kind.Valid(); got != tc.want {
				t.Fatalf("Kind(%q).Valid() = %v, want %v", tc.kind, got, tc.want)
			}
		})
	}
}

func TestKindConstantsDistinct(t *testing.T) {
	kinds := []Kind{
		KindHTTPS,
		KindSplunkHEC,
		KindSentinelDCR,
		KindDatadog,
		KindNewRelic,
	}
	seen := make(map[Kind]bool, len(kinds))
	for _, k := range kinds {
		if k == "" {
			t.Fatal("sink kind constant must not be empty")
		}
		if seen[k] {
			t.Fatalf("duplicate sink kind constant %q", k)
		}
		seen[k] = true
	}
}

func TestEventSinkRequestShapes(t *testing.T) {
	ts := time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)
	ev := Event{
		Body:       []byte(`{"event":"policy.allow"}`),
		BodyIsJSON: true,
		Message:    "policy allow",
		Time:       ts,
		Source:     "olivares",
		Tags:       map[string]string{"severity": "low"},
	}
	if !ev.BodyIsJSON || string(ev.Body) != `{"event":"policy.allow"}` {
		t.Fatalf("unexpected event body: %+v", ev)
	}
	if !ev.Time.Equal(ts) || ev.Tags["severity"] != "low" {
		t.Fatalf("unexpected event metadata: %+v", ev)
	}

	sink := Sink{
		Kind:     KindSplunkHEC,
		Endpoint: "https://splunk.example.invalid:8088",
		Cred:     "hec-fixture-token",
		Opts:     map[string]string{"index": "security", "sourcetype": "olivares:ocsf"},
	}
	if !sink.Kind.Valid() || sink.Opts["index"] != "security" {
		t.Fatalf("unexpected sink: %+v", sink)
	}

	req := Request{
		URL:    sink.Endpoint + "/services/collector/event",
		Header: map[string]string{"Content-Type": "application/json"},
		Body:   ev.Body,
	}
	if req.URL == "" || req.Header["Content-Type"] != "application/json" || len(req.Body) == 0 {
		t.Fatalf("unexpected request: %+v", req)
	}
}
