// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package nats

import (
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigDefaultsAndTLSSchemesCoverage(t *testing.T) {
	tests := []struct {
		name          string
		settings      map[string]string
		wantErr       bool
		wantStreamRef string
		wantBatch     int
		wantExpires   time.Duration
		wantTLSNonNil bool
	}{
		{
			name:     "missing servers fails",
			settings: map[string]string{"stream": "ORDERS", "consumer": "obs"},
			wantErr:  true,
		},
		{
			name:     "missing stream fails",
			settings: map[string]string{"servers": "nats://127.0.0.1:4222", "consumer": "obs"},
			wantErr:  true,
		},
		{
			name:     "missing consumer fails",
			settings: map[string]string{"servers": "nats://127.0.0.1:4222", "stream": "ORDERS"},
			wantErr:  true,
		},
		{
			name: "non-positive batch and expires clamp to defaults",
			settings: map[string]string{
				"servers":  "nats://127.0.0.1:4222",
				"stream":   "ORDERS",
				"consumer": "obs",
				"batch":    "0",
				"expires":  "-1s",
			},
			wantStreamRef: "ORDERS",
			wantBatch:     defaultBatch,
			wantExpires:   defaultExpires,
			wantTLSNonNil: false,
		},
		{
			name: "natss scheme forces TLS even with tls=false",
			settings: map[string]string{
				"servers":    "natss://broker.example.test:4222",
				"stream":     "EVENTS",
				"consumer":   "obs-1",
				"stream_ref": "prod-events",
				"batch":      "32",
				"expires":    "10s",
				"tls":        "false",
			},
			wantStreamRef: "prod-events",
			wantBatch:     32,
			wantExpires:   10 * time.Second,
			wantTLSNonNil: true,
		},
		{
			name: "tls scheme forces TLS",
			settings: map[string]string{
				"servers":  "TLS://broker.example.test:4222",
				"stream":   "EVENTS",
				"consumer": "obs-2",
			},
			wantStreamRef: "EVENTS",
			wantBatch:     defaultBatch,
			wantExpires:   defaultExpires,
			wantTLSNonNil: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr {
				if err == nil {
					t.Fatal("loadConfig() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("loadConfig() unexpected error: %v", err)
			}
			if got.streamRef != tc.wantStreamRef {
				t.Errorf("streamRef = %q, want %q", got.streamRef, tc.wantStreamRef)
			}
			if got.batch != tc.wantBatch {
				t.Errorf("batch = %d, want %d", got.batch, tc.wantBatch)
			}
			if got.expires != tc.wantExpires {
				t.Errorf("expires = %v, want %v", got.expires, tc.wantExpires)
			}
			if (got.tls != nil) != tc.wantTLSNonNil {
				t.Errorf("tls non-nil = %v, want %v", got.tls != nil, tc.wantTLSNonNil)
			}
		})
	}
}

func TestSplitCSVAndDescriptorFieldsCoverage(t *testing.T) {
	if got := splitCSV(" , "); len(got) != 0 {
		t.Errorf("splitCSV blanks = %v, want empty", got)
	}
	if got := splitCSV(""); got != nil {
		t.Errorf("splitCSV empty = %v, want nil", got)
	}
	got := splitCSV(" nats://a:4222 , , nats://b:4222 ")
	want := []string{"nats://a:4222", "nats://b:4222"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("splitCSV = %v, want %v", got, want)
	}

	fields := descriptorFields()
	req := map[string]bool{}
	sec := map[string]bool{}
	for _, f := range fields {
		if f.Required {
			req[f.Key] = true
		}
		if f.Secret {
			sec[f.Key] = true
		}
	}
	for _, k := range []string{"servers", "stream", "consumer"} {
		if !req[k] {
			t.Errorf("expected field %q to be Required", k)
		}
	}
	for _, k := range []string{"password", "token"} {
		if !sec[k] {
			t.Errorf("expected field %q to be Secret", k)
		}
	}
}

func TestObserveAttachAndMessageHelpersCoverage(t *testing.T) {
	at := time.Date(2026, 7, 2, 14, 0, 0, 0, time.UTC)
	obs := &observer{streamRef: "ORDERS", consumerRef: "olivares-obs"}

	attach := obs.observeAttach(at)
	if attach.OriginKind != kindConsumer || attach.OriginRef != "olivares-obs" ||
		attach.ResourceKind != kindStream || attach.ResourceRef != "ORDERS" ||
		attach.Mode != model.ModeRead {
		t.Errorf("observeAttach() = %+v", attach)
	}

	// Empty subject yields no edges.
	if edges := obs.observeMsg(Msg{Subject: ""}, at); len(edges) != 0 {
		t.Errorf("observeMsg(empty subject) = %d edges, want 0", len(edges))
	}

	// Binary CloudEvent headers emit stream->subject, parent->subject, and identity->subject WRITE edge.
	binMsg := Msg{
		Subject: "orders.eu.created",
		Header: map[string]string{
			"specversion":     "1.0",
			"id":              "evt-1",
			"source":          "/services/checkout",
			"type":            "order.created",
			"datacontenttype": "application/json",
		},
		Data: []byte(`{"ignored":"payload"}`),
	}
	edges := obs.observeMsg(binMsg, at)
	if len(edges) != 4 {
		t.Fatalf("observeMsg(binary CE) = %d edges, want 4", len(edges))
	}
	last := edges[len(edges)-1]
	if last.OriginKind != "identity" || last.OriginRef != "/services/checkout" ||
		last.Mode != model.ModeWrite || last.Confidence != model.ConfidenceApproximate ||
		last.ToolRef != "order.created" {
		t.Errorf("binary CE write edge = %+v", last)
	}

	t.Run("splitContentType", func(t *testing.T) {
		attrs, ct := splitContentType(map[string]string{
			"id":              "1",
			"DataContentType": "application/json",
			"source":          "/svc",
		})
		if ct != "application/json" {
			t.Errorf("contentType = %q, want application/json", ct)
		}
		if _, exists := attrs["DataContentType"]; exists {
			t.Errorf("DataContentType should be stripped from attrs")
		}
		if attrs["id"] != "1" || attrs["source"] != "/svc" {
			t.Errorf("attrs = %v", attrs)
		}
	})

	t.Run("looksStructuredCE", func(t *testing.T) {
		tests := []struct {
			data string
			want bool
		}{
			{data: `{"specversion":"1.0","id":"1"}`, want: true},
			{data: `  {"specversion":"1.0"}  `, want: true},
			{data: `{"hello":"world"}`, want: false},
			{data: `plain text`, want: false},
			{data: ``, want: false},
		}
		for _, tc := range tests {
			if got := looksStructuredCE([]byte(tc.data)); got != tc.want {
				t.Errorf("looksStructuredCE(%q) = %v, want %v", tc.data, got, tc.want)
			}
		}
	})
}
