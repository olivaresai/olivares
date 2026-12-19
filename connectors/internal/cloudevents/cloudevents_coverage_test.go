// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudevents

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestValidAttributeNameCoverage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"lowercase letters", "tenantref", true},
		{"digits only", "12345", true},
		{"alphanumeric", "ext1a2b", true},
		{"uppercase rejected", "TenantRef", false},
		{"dash rejected", "tenant-ref", false},
		{"underscore rejected", "tenant_ref", false},
		{"dot rejected", "tenant.ref", false},
		{"space rejected", "tenant ref", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validAttributeName(tc.in); got != tc.want {
				t.Fatalf("validAttributeName(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestValidateReservedAndInvalidExtensionsCoverage(t *testing.T) {
	cases := []struct {
		name    string
		ev      Event
		wantErr string
	}{
		{
			name:    "reserved specversion",
			ev:      Event{ID: "1", Source: "/s", Type: "t", Extensions: map[string]string{"specversion": "2.0"}},
			wantErr: "reserved",
		},
		{
			name:    "reserved data",
			ev:      Event{ID: "1", Source: "/s", Type: "t", Extensions: map[string]string{"data": "x"}},
			wantErr: "reserved",
		},
		{
			name:    "reserved data_base64",
			ev:      Event{ID: "1", Source: "/s", Type: "t", Extensions: map[string]string{"data_base64": "x"}},
			wantErr: "reserved",
		},
		{
			name:    "reserved datacontenttype",
			ev:      Event{ID: "1", Source: "/s", Type: "t", Extensions: map[string]string{"datacontenttype": "text/plain"}},
			wantErr: "reserved",
		},
		{
			name:    "empty extension key",
			ev:      Event{ID: "1", Source: "/s", Type: "t", Extensions: map[string]string{"": "x"}},
			wantErr: "lowercase alphanumeric",
		},
		{
			name: "valid with extensions",
			ev:   Event{ID: "1", Source: "/s", Type: "t", Extensions: map[string]string{"ext1": "v1"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.ev.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestStructuredAndBinaryHTTPOptionalFieldsCoverage(t *testing.T) {
	ev := Event{
		ID:              "evt-opt",
		Source:          "/olivares/test",
		Type:            "ai.olivares.test",
		Subject:         "subj-1",
		DataSchema:      "https://schemas.example/v1",
		DataContentType: "application/json",
		Data:            json.RawMessage(`{"ok":true}`),
		Extensions:      map[string]string{"alpha": "1", "beta": "2"},
	}

	ct, body, err := ev.StructuredHTTP()
	if err != nil {
		t.Fatalf("StructuredHTTP() error: %v", err)
	}
	if ct != ContentTypeStructured {
		t.Fatalf("content-type = %q, want %q", ct, ContentTypeStructured)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal structured: %v", err)
	}
	if m["subject"] != "subj-1" || m["dataschema"] != "https://schemas.example/v1" {
		t.Fatalf("optional structured attributes missing: %v", m)
	}
	if _, hasTime := m["time"]; hasTime {
		t.Fatalf("zero Time must be omitted from structured JSON: %v", m)
	}

	hdrs, binBody, err := ev.BinaryHTTP()
	if err != nil {
		t.Fatalf("BinaryHTTP() error: %v", err)
	}
	if hdrs["ce-subject"] != "subj-1" || hdrs["ce-dataschema"] != "https://schemas.example/v1" {
		t.Fatalf("optional binary headers missing: %v", hdrs)
	}
	if _, hasTime := hdrs["ce-time"]; hasTime {
		t.Fatalf("zero Time must be omitted from binary headers: %v", hdrs)
	}
	if string(binBody) != `{"ok":true}` {
		t.Fatalf("binary body = %q", binBody)
	}

	invalid := Event{Source: "/s", Type: "t"}
	if _, _, err := invalid.StructuredHTTP(); err == nil {
		t.Fatal("StructuredHTTP() must reject invalid event")
	}
	if _, _, err := invalid.BinaryHTTP(); err == nil {
		t.Fatal("BinaryHTTP() must reject invalid event")
	}
}

func TestBrokerBindingsErrorAndEdgeCasesCoverage(t *testing.T) {
	invalid := Event{ID: "1", Source: "/s"}
	if _, err := invalid.StructuredBytes(); err == nil {
		t.Fatal("StructuredBytes() must reject invalid event")
	}
	if _, _, _, err := invalid.KafkaBinary(); err == nil {
		t.Fatal("KafkaBinary() must reject invalid event")
	}
	if _, _, _, err := invalid.AMQPBinary(); err == nil {
		t.Fatal("AMQPBinary() must reject invalid event")
	}
	if _, _, _, err := invalid.MQTTBinary(); err == nil {
		t.Fatal("MQTTBinary() must reject invalid event")
	}

	minimal := Event{
		ID:         "evt-min",
		Source:     "/olivares",
		Type:       "ai.olivares.ping",
		DataSchema: "https://schemas.example/ping",
	}
	headers, key, body, err := minimal.KafkaBinary()
	if err != nil {
		t.Fatalf("KafkaBinary() error: %v", err)
	}
	if key != nil {
		t.Fatalf("expected nil key when partitionkey absent, got %q", key)
	}
	if _, hasCT := headers["content-type"]; hasCT {
		t.Fatalf("expected no content-type header when DataContentType empty, got %v", headers)
	}
	if string(headers["ce_dataschema"]) != "https://schemas.example/ping" {
		t.Fatalf("ce_dataschema = %q", headers["ce_dataschema"])
	}
	if len(body) != 0 {
		t.Fatalf("expected empty body, got %q", body)
	}
}

func TestParseAndFromBinaryEdgeCasesCoverage(t *testing.T) {
	parseCases := []struct {
		name    string
		doc     string
		wantErr bool
		check   func(t *testing.T, ev Event)
	}{
		{
			name:    "invalid json",
			doc:     `{not-json`,
			wantErr: true,
		},
		{
			name:    "missing required id",
			doc:     `{"specversion":"1.0","source":"/s","type":"t"}`,
			wantErr: true,
		},
		{
			name:    "data_base64 triggers reserved extension error on validate",
			doc:     `{"specversion":"1.0","id":"1","source":"/s","type":"t","data_base64":"YWJj"}`,
			wantErr: true,
		},
		{
			name: "valid with dataschema, bad time ignored, non-string extension ignored",
			doc:  `{"specversion":"1.0","id":"1","source":"/s","type":"t","dataschema":"https://ex/s","time":"not-a-time","numext":42,"validext":"ok"}`,
			check: func(t *testing.T, ev Event) {
				if ev.DataSchema != "https://ex/s" {
					t.Fatalf("DataSchema = %q", ev.DataSchema)
				}
				if !ev.Time.IsZero() {
					t.Fatalf("invalid time should be zero, got %v", ev.Time)
				}
				if ev.Extensions["validext"] != "ok" {
					t.Fatalf("validext = %q", ev.Extensions["validext"])
				}
				if _, ok := ev.Extensions["numext"]; ok {
					t.Fatalf("non-string extension should be ignored: %v", ev.Extensions)
				}
			},
		},
		{
			name: "no extensions sets nil map",
			doc:  `{"specversion":"1.0","id":"1","source":"/s","type":"t"}`,
			check: func(t *testing.T, ev Event) {
				if ev.Extensions != nil {
					t.Fatalf("expected nil Extensions, got %v", ev.Extensions)
				}
			},
		},
	}
	for _, tc := range parseCases {
		t.Run("Parse/"+tc.name, func(t *testing.T) {
			ev, err := Parse([]byte(tc.doc))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Parse() expected error for %s", tc.name)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse() unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, ev)
			}
		})
	}

	ts := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	ev, err := FromBinary(MQTTPrefix, map[string]string{
		"specversion": "1.0",
		"id":          "m-1",
		"source":      "/mqtt",
		"type":        "ai.olivares.telemetry",
		"subject":     "dev-1",
		"dataschema":  "https://ex/m",
		"time":        ts.Format(time.RFC3339),
	}, "application/json", []byte(`{"v":1}`))
	if err != nil {
		t.Fatalf("FromBinary(MQTT) error: %v", err)
	}
	if ev.Subject != "dev-1" || ev.DataSchema != "https://ex/m" || !ev.Time.Equal(ts) {
		t.Fatalf("FromBinary(MQTT) fields wrong: %+v", ev)
	}
	if ev.Extensions != nil {
		t.Fatalf("expected nil extensions, got %v", ev.Extensions)
	}

	if _, err := FromBinary(AMQPPrefix, map[string]string{
		"cloudEvents_id":     "a-1",
		"cloudEvents_source": "/amqp",
	}, "", nil); err == nil {
		t.Fatal("FromBinary() must fail when required type attribute is missing")
	}
}

func TestFromNotificationValidationAndMinimalCoverage(t *testing.T) {
	if _, err := FromNotification("", "/s", sdk.Notification{}); err == nil {
		t.Fatal("FromNotification() with empty id must fail validation")
	}
	if _, err := FromNotification("id-1", "", sdk.Notification{}); err == nil {
		t.Fatal("FromNotification() with empty source must fail validation")
	}

	ev, err := FromNotification("id-2", "/olivares", sdk.Notification{
		Type:     "policy.alert",
		Severity: model.SeverityLow,
	})
	if err != nil {
		t.Fatalf("FromNotification() error: %v", err)
	}
	if ev.Type != "ai.olivares.policy.alert" {
		t.Fatalf("Type = %q", ev.Type)
	}
	if ev.Extensions["severity"] != string(model.SeverityLow) {
		t.Fatalf("severity extension = %q", ev.Extensions["severity"])
	}
	if _, hasTenant := ev.Extensions["tenantref"]; hasTenant {
		t.Fatalf("empty tenant must not set tenantref extension: %v", ev.Extensions)
	}
}
