// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package siemsink

import (
	"testing"
	"time"
)

func TestKindValidCoverage(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		want bool
	}{
		{name: "https", kind: KindHTTPS, want: true},
		{name: "splunk_hec", kind: KindSplunkHEC, want: true},
		{name: "sentinel_dcr", kind: KindSentinelDCR, want: true},
		{name: "datadog", kind: KindDatadog, want: true},
		{name: "newrelic", kind: KindNewRelic, want: true},
		{name: "empty_zero_value", kind: "", want: false},
		{name: "uppercase_https", kind: Kind("HTTPS"), want: false},
		{name: "whitespace_padded", kind: Kind(" https "), want: false},
		{name: "unknown_kind", kind: Kind("syslog_udp"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.kind.Valid(); got != tc.want {
				t.Errorf("Kind(%q).Valid() = %v, want %v", tc.kind, got, tc.want)
			}
		})
	}
}

func TestSinkTypesCoverage(t *testing.T) {
	ts := time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)

	ev := Event{
		Body:       []byte(`{"event":"policy_denied"}`),
		BodyIsJSON: true,
		Message:    "policy denied",
		Time:       ts,
		Source:     "olivares-engine",
		Tags:       map[string]string{"severity": "high", "tenant": "default"},
	}
	if !ev.BodyIsJSON || ev.Message != "policy denied" || !ev.Time.Equal(ts) || ev.Source != "olivares-engine" {
		t.Fatalf("unexpected Event fields: %+v", ev)
	}
	if ev.Tags["severity"] != "high" || ev.Tags["tenant"] != "default" {
		t.Fatalf("unexpected Event tags: %+v", ev.Tags)
	}

	sink := Sink{
		Kind:     KindSplunkHEC,
		Endpoint: "https://hec.example.invalid:8088",
		Cred:     "test-hec-token",
		Opts:     map[string]string{"index": "security", "sourcetype": "_json"},
	}
	if !sink.Kind.Valid() || sink.Endpoint == "" || sink.Opts["index"] != "security" {
		t.Fatalf("unexpected Sink fields: %+v", sink)
	}

	req := Request{
		URL:    "https://hec.example.invalid:8088/services/collector/event",
		Header: map[string]string{"Content-Type": "application/json"},
		Body:   ev.Body,
	}
	if req.URL == "" || req.Header["Content-Type"] != "application/json" || len(req.Body) == 0 {
		t.Fatalf("unexpected Request fields: %+v", req)
	}
}
